"""Unit tests for v2c sudo helpers and TTY-safe start_singbox()."""
import os
import subprocess
import tempfile
import threading
import unittest
from pathlib import Path
from unittest import mock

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
                mock.patch.object(engine, "find_xray_bin", return_value=Path("/usr/bin/xray")),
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


if __name__ == "__main__":
    unittest.main()
