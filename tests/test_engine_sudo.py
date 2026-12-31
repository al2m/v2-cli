"""Unit tests for v2c sudo helpers and TTY-safe start_singbox()."""
import os
import subprocess
import tempfile
import threading
import unittest
from pathlib import Path
from unittest import mock

from v2c import cli
from v2c.core import engine


class _FakeSudoProc:
    def __init__(self, chunks: list[bytes], returncode: int | None):
        in_r, in_w = os.pipe()
        err_r, err_w = os.pipe()
        self._in_r = in_r
        self.stdin = os.fdopen(in_w, "wb")
        self.stderr = os.fdopen(err_r, "rb", buffering=0)
        self._err_w = err_w
        self._target_rc = returncode
        self.returncode: int | None = None
        self.killed = False
        self.stdin_closed_before_kill = False
        self._chunks = chunks
        self._writer = threading.Thread(target=self._emit, daemon=True)
        self._writer.start()

    def _emit(self):
        try:
            for chunk in self._chunks:
                os.write(self._err_w, chunk)
        except OSError:
            pass
        finally:
            try:
                os.close(self._err_w)
            except OSError:
                pass
            if not self.killed and self._target_rc is not None:
                self.returncode = self._target_rc

    def poll(self):
        return self.returncode

    def kill(self):
        self.stdin_closed_before_kill = self.stdin.closed
        self.killed = True
        self.returncode = -9

    def wait(self, timeout=None):
        self._writer.join(timeout=timeout or 1.0)
        try:
            os.close(self._in_r)
        except OSError:
            pass
        return self.returncode


class TestEngineSudo(unittest.TestCase):
    def test_has_sudo_access_root(self):
        with mock.patch("os.geteuid", return_value=0), mock.patch("subprocess.run") as m_run:
            self.assertTrue(engine.has_sudo_access())
            m_run.assert_not_called()

    def test_has_sudo_access_sudo_n_true(self):
        with mock.patch("os.geteuid", return_value=1000):
            with mock.patch("subprocess.run", return_value=subprocess.CompletedProcess([], 0)) as m_run:
                self.assertTrue(engine.has_sudo_access())
                args, kw = m_run.call_args
                self.assertEqual(args[0], ["sudo", "-n", "true"])
                self.assertEqual(kw["stdin"], subprocess.DEVNULL)
            with mock.patch("subprocess.run", return_value=subprocess.CompletedProcess([], 1)):
                self.assertFalse(engine.has_sudo_access())

    def test_validate_sudo_password_success(self):
        proc = _FakeSudoProc([b"__V2C_SUDO__\n"], returncode=0)
        with mock.patch("subprocess.Popen", return_value=proc) as m_popen:
            ok, msg = engine.validate_sudo_password_detail("s3cr3t")
        self.assertTrue(ok)
        self.assertEqual(msg, "")
        self.assertFalse(proc.killed)
        args, kw = m_popen.call_args
        self.assertEqual(args[0], ["sudo", "-S", "-v", "-p", "__V2C_SUDO__\n"])
        self.assertNotIn("s3cr3t", args[0])
        self.assertEqual(kw["env"]["LC_ALL"], "C")
        self.assertFalse(kw.get("start_new_session", False))
        self.assertTrue(proc.stdin.closed)
        self.assertTrue(proc.stderr.closed)

    def test_validate_sudo_password_wrong_kills_on_second_prompt(self):
        proc = _FakeSudoProc(
            [b"__V2C_SUDO__\n", b"Sorry, try again.\n__V2C_SUDO__\n"],
            returncode=None,
        )
        with mock.patch("subprocess.Popen", return_value=proc):
            ok, msg = engine.validate_sudo_password_detail("wrong")
        self.assertFalse(ok)
        self.assertEqual(msg, "Неверный пароль, попробуйте ещё раз")
        self.assertTrue(proc.killed)
        self.assertFalse(proc.stdin_closed_before_kill)
        self.assertTrue(proc.stdin.closed)
        self.assertTrue(proc.stderr.closed)

    def test_validate_sudo_password_pam_faillock(self):
        proc = _FakeSudoProc(
            [b"__V2C_SUDO__\n", b"The account is locked due to 3 failed logins.\n"],
            returncode=1,
        )
        with mock.patch("subprocess.Popen", return_value=proc):
            self.assertFalse(engine.validate_sudo_password("wrong"))
        proc2 = _FakeSudoProc(
            [b"__V2C_SUDO__\n", b"The account is locked due to 3 failed logins.\n"],
            returncode=1,
        )
        with mock.patch("subprocess.Popen", return_value=proc2):
            ok, msg = engine.validate_sudo_password_detail("wrong")
        self.assertFalse(ok)
        self.assertIn("pam_faillock", msg)
        self.assertIn("заблокирован", msg)

    def test_start_singbox_uses_setsid_and_handles_sudo_fail(self):
        with tempfile.TemporaryDirectory() as td:
            td = Path(td)
            log_file = td / "sb.log"
            pid_file = td / "sb.pid"
            cfg_file = td / "sb.json"
            fake_proc = mock.MagicMock()
            fake_proc.pid = 99999
            fake_proc.poll.return_value = 1
            fake_proc.wait.return_value = 1

            with (
                mock.patch.object(engine, "ensure_dirs"),
                mock.patch.object(engine, "ensure_singbox", return_value=Path("/usr/bin/sing-box")),
                mock.patch.object(engine, "ensure_xray", return_value=Path("/usr/bin/xray")),
                mock.patch.object(engine, "get_active_bypass_profile", return_value=None),
                mock.patch.object(engine, "build_singbox_config"),
                mock.patch.object(engine, "SINGBOX_LOG", log_file),
                mock.patch.object(engine, "SINGBOX_PID", pid_file),
                mock.patch.object(engine, "SINGBOX_CFG", cfg_file),
                mock.patch.object(engine, "_pgrep", return_value=[]),
                mock.patch.object(engine, "_kill_pid"),
                mock.patch("shutil.which", return_value="/usr/bin/setsid"),
                mock.patch("subprocess.Popen", return_value=fake_proc) as m_popen,
            ):
                with self.assertRaises(RuntimeError):
                    engine.start_singbox()
                args, kw = m_popen.call_args
                self.assertEqual(
                    args[0],
                    ["sudo", "-n", "/usr/bin/setsid", "-f", "/usr/bin/sing-box", "run", "-c", str(cfg_file), "--disable-color"],
                )
                self.assertFalse(kw.get("start_new_session", False))
                self.assertEqual(kw["stdin"], subprocess.DEVNULL)
                self.assertFalse(pid_file.exists())

    def test_cmd_prefix_root(self):
        with mock.patch("os.geteuid", return_value=0):
            self.assertEqual(engine._cmd_prefix_root(), [])
        with mock.patch("os.geteuid", return_value=1000):
            self.assertEqual(engine._cmd_prefix_root(), ["sudo", "-n"])

    def test_start_singbox_as_root_skips_sudo(self):
        with tempfile.TemporaryDirectory() as td:
            td = Path(td)
            log_file = td / "sb.log"
            pid_file = td / "sb.pid"
            cfg_file = td / "sb.json"
            fake_proc = mock.MagicMock()
            fake_proc.pid = 99999
            fake_proc.poll.return_value = 1
            fake_proc.wait.return_value = 1

            with (
                mock.patch("os.geteuid", return_value=0),
                mock.patch.object(engine, "ensure_dirs"),
                mock.patch.object(engine, "ensure_singbox", return_value=Path("/usr/bin/sing-box")),
                mock.patch.object(engine, "ensure_xray", return_value=Path("/usr/bin/xray")),
                mock.patch.object(engine, "get_active_bypass_profile", return_value=None),
                mock.patch.object(engine, "build_singbox_config") as m_build,
                mock.patch.object(engine, "pick_clash_port", return_value=9091),
                mock.patch.object(engine, "SINGBOX_LOG", log_file),
                mock.patch.object(engine, "SINGBOX_PID", pid_file),
                mock.patch.object(engine, "SINGBOX_CFG", cfg_file),
                mock.patch.object(engine, "_pgrep", return_value=[]),
                mock.patch.object(engine, "_kill_pid"),
                mock.patch("shutil.which", side_effect=lambda name: "/usr/bin/setsid" if name == "setsid" else None),
                mock.patch("subprocess.Popen", return_value=fake_proc) as m_popen,
            ):
                with self.assertRaises(RuntimeError):
                    engine.start_singbox()
                args, _ = m_popen.call_args
                self.assertEqual(
                    args[0],
                    ["/usr/bin/setsid", "-f", "/usr/bin/sing-box", "run", "-c", str(cfg_file), "--disable-color"],
                )
                self.assertNotIn("sudo", args[0])
                self.assertEqual(m_build.call_args.kwargs["clash_port"], 9091)

    def test_start_singbox_missing_sudo_non_root_raises(self):
        with (
            mock.patch("os.geteuid", return_value=1000),
            mock.patch("shutil.which", return_value=None),
        ):
            with self.assertRaises(RuntimeError) as ctx:
                engine.start_singbox()
        self.assertIn("sudo", str(ctx.exception))

    def test_kill_pid_root_and_missing_sudo_do_not_call_sudo(self):
        with (
            mock.patch("os.geteuid", return_value=0),
            mock.patch("os.kill", side_effect=PermissionError),
            mock.patch.object(engine, "_is_zombie", return_value=True),
            mock.patch("subprocess.run") as m_run,
        ):
            engine._kill_pid(12345, use_sudo=True)
            m_run.assert_not_called()

        with (
            mock.patch("os.geteuid", return_value=1000),
            mock.patch("shutil.which", return_value=None),
            mock.patch("os.kill", side_effect=PermissionError),
            mock.patch.object(engine, "_is_zombie", return_value=True),
            mock.patch("subprocess.run") as m_run,
        ):
            engine._kill_pid(12345, use_sudo=True)
            m_run.assert_not_called()

    def test_validate_sudo_password_detail_root_and_missing_sudo(self):
        with mock.patch("os.geteuid", return_value=0), mock.patch("subprocess.Popen") as m_popen:
            ok, msg = engine.validate_sudo_password_detail("anything")
        self.assertEqual((ok, msg), (True, ""))
        m_popen.assert_not_called()

        with (
            mock.patch("os.geteuid", return_value=1000),
            mock.patch("shutil.which", return_value=None),
            mock.patch("subprocess.Popen") as m_popen,
        ):
            ok, msg = engine.validate_sudo_password_detail("anything")
        self.assertFalse(ok)
        self.assertIn("sudo", msg)
        m_popen.assert_not_called()

    def test_validate_sudo_password_detail_not_in_sudoers(self):
        for err_line in (
            b"alice is not in the sudoers file.  This incident will be reported.\n",
            b"Sorry, user alice may not run sudo on host.\n",
            b"Sorry, user alice is not allowed to execute '/usr/bin/true'.\n",
        ):
            proc = _FakeSudoProc([b"__V2C_SUDO__\n", err_line], returncode=1)
            with (
                mock.patch("os.geteuid", return_value=1000),
                mock.patch("shutil.which", return_value="/usr/bin/sudo"),
                mock.patch("subprocess.Popen", return_value=proc),
            ):
                ok, msg = engine.validate_sudo_password_detail("pw")
            self.assertFalse(ok)
            self.assertEqual(msg, "Пользователь не в списке sudoers")

    def test_ensure_sudo_cli_missing_sudo(self):
        stderr = mock.MagicMock()
        with (
            mock.patch.object(engine, "has_sudo_access", return_value=False),
            mock.patch("shutil.which", return_value=None),
            mock.patch("subprocess.run") as m_run,
            mock.patch("sys.stderr", stderr),
        ):
            self.assertFalse(cli._ensure_sudo_cli())
            m_run.assert_not_called()
        printed = "".join(c.args[0] for c in stderr.write.call_args_list)
        self.assertIn("команда sudo не найдена", printed)

    def test_connect_stops_xray_when_start_singbox_fails(self):
        server = {"address": "1.2.3.4", "remarks": "Test"}
        with (
            mock.patch.object(engine, "get_status", return_value={"xray_pid": None, "singbox_pid": None, "external": False}),
            mock.patch.object(engine, "get_settings", return_value={}),
            mock.patch.object(engine, "resolve_server_ips", return_value=["1.2.3.4"]),
            mock.patch.object(engine, "stop_xray") as m_stop_xray,
            mock.patch.object(engine, "stop_singbox"),
            mock.patch.object(engine, "start_xray", return_value=1111),
            mock.patch.object(engine, "start_singbox", side_effect=RuntimeError("boom")),
        ):
            with self.assertRaisesRegex(RuntimeError, "boom"):
                engine.connect(server)
        # Once before start_xray(), once during cleanup after start_singbox() fails.
        self.assertEqual(m_stop_xray.call_count, 2)

    def test_pgrep_proc_fallback_on_missing_pgrep(self):
        marker = f"v2c_pgrep_fallback_marker_{os.getpid()}"
        import sys

        child = subprocess.Popen([sys.executable, "-c", "import time; time.sleep(30)", marker])
        try:
            with mock.patch("subprocess.check_output", side_effect=FileNotFoundError):
                pids = engine._pgrep(marker)
            self.assertIn(child.pid, pids)
            self.assertNotIn(os.getpid(), pids)
        finally:
            child.terminate()
            child.wait(timeout=5)

    def test_start_singbox_escapes_cfg_needle_for_pgrep(self):
        with tempfile.TemporaryDirectory(prefix="v2c[1]+(test).") as td:
            td = Path(td)
            log_file = td / "sb.log"
            pid_file = td / "sb.pid"
            cfg_file = td / "singbox.json"
            fake_proc = mock.MagicMock()
            fake_proc.pid = 99999
            fake_proc.poll.return_value = 1
            fake_proc.wait.return_value = 1
            import re

            with (
                mock.patch("os.geteuid", return_value=0),
                mock.patch.object(engine, "ensure_dirs"),
                mock.patch.object(engine, "ensure_singbox", return_value=Path("/usr/bin/sing-box")),
                mock.patch.object(engine, "ensure_xray", return_value=Path("/usr/bin/xray")),
                mock.patch.object(engine, "get_active_bypass_profile", return_value=None),
                mock.patch.object(engine, "build_singbox_config"),
                mock.patch.object(engine, "pick_clash_port", return_value=9090),
                mock.patch.object(engine, "SINGBOX_LOG", log_file),
                mock.patch.object(engine, "SINGBOX_PID", pid_file),
                mock.patch.object(engine, "SINGBOX_CFG", cfg_file),
                mock.patch.object(engine, "_pgrep", return_value=[]) as m_pgrep,
                mock.patch.object(engine, "_kill_pid"),
                mock.patch("shutil.which", return_value="/usr/bin/setsid"),
                mock.patch("subprocess.Popen", return_value=fake_proc),
            ):
                with self.assertRaises(RuntimeError):
                    engine.start_singbox()
            m_pgrep.assert_called_with(re.escape(str(cfg_file)))

    def test_apply_settings_and_bypass_stop_xray_on_start_singbox_fail(self):
        st = {"xray_pid": 100, "singbox_pid": 200, "external": False}
        with tempfile.TemporaryDirectory() as td:
            fake_cfg = Path(td) / "missing.json"
            with (
                mock.patch.object(engine, "get_status", return_value=st),
                mock.patch.object(engine, "get_settings", return_value={}),
                mock.patch.object(engine, "XRAY_CFG", fake_cfg),
                mock.patch.object(engine, "stop_singbox"),
                mock.patch.object(engine, "stop_xray") as m_stop_xray,
                mock.patch.object(engine, "start_singbox", side_effect=RuntimeError("sb-fail")),
            ):
                with self.assertRaisesRegex(RuntimeError, "sb-fail"):
                    engine.apply_settings()
                m_stop_xray.assert_called_once()

            with (
                mock.patch.object(engine, "get_status", return_value=st),
                mock.patch.object(engine, "stop_singbox"),
                mock.patch.object(engine, "stop_xray") as m_stop_xray2,
                mock.patch.object(engine, "start_singbox", side_effect=RuntimeError("bp-fail")),
            ):
                with self.assertRaisesRegex(RuntimeError, "bp-fail"):
                    engine.apply_bypass()
                m_stop_xray2.assert_called_once()

    def test_tui_ensure_sudo_missing_sudo_skips_modal(self):
        from v2c.tui.app import V2CTui

        tui = object.__new__(V2CTui)
        logged: list[str] = []
        tui.log = logged.append
        tui._modal_sudo_password = mock.MagicMock(return_value=True)
        with (
            mock.patch.object(engine, "has_sudo_access", return_value=False),
            mock.patch("v2c.tui.app.shutil.which", return_value=None),
        ):
            self.assertFalse(tui._ensure_sudo())
        tui._modal_sudo_password.assert_not_called()
        self.assertTrue(any("sudo не найден" in msg for msg in logged))


if __name__ == "__main__":
    unittest.main()
