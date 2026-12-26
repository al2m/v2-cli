"""Unit tests for v2c sudo helpers and TTY-safe start_singbox()."""
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest import mock

from v2c.core import engine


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

    def test_validate_sudo_password(self):
        with mock.patch("subprocess.run", return_value=subprocess.CompletedProcess([], 0)) as m_run:
            self.assertTrue(engine.validate_sudo_password("s3cr3t"))
            args, kw = m_run.call_args
            self.assertEqual(args[0], ["sudo", "-S", "-v", "-p", ""])
            self.assertNotIn("s3cr3t", args[0])
            self.assertEqual(kw["input"], "s3cr3t\n")
            self.assertFalse(kw.get("start_new_session", False))
        with mock.patch("subprocess.run", return_value=subprocess.CompletedProcess([], 1)):
            self.assertFalse(engine.validate_sudo_password("wrong"))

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
