"""Unit tests for dev/prod detection, version.json self-updater, and dev/prod footer."""
import hashlib
import json
import os
import stat
import tempfile
import unittest
from pathlib import Path
from unittest import mock

import v2c
from v2c.core import updater
from v2c.core.settings import DEFAULT_SETTINGS
from v2c.tui.app import V2CTui


class TestUpdater(unittest.TestCase):
    def test_is_prod_build_flags(self):
        with mock.patch.dict(os.environ, {"V2C_FORCE_PROD": "1"}, clear=False):
            self.assertTrue(updater.is_prod_build())
        with mock.patch.dict(os.environ, {"V2C_FORCE_PROD": "", "V2C_FORCE_DEV": "1"}, clear=False):
            self.assertFalse(updater.is_prod_build())
        with mock.patch.dict(os.environ, {"V2C_FORCE_PROD": "", "V2C_FORCE_DEV": ""}, clear=False):
            self.assertFalse(updater.is_prod_build())
        self.assertEqual(updater.get_app_version(), v2c.__version__)
        self.assertRegex(v2c.__version__, r"^\d+\.\d+\.\d+$")

    def test_check_app_update_cases(self):
        self.assertIsNone(updater.check_app_update(url=""))

        valid_sha = "a" * 64
        newer = json.dumps({
            "version": "0.3.0",
            "linux_amd64": {"url": "https://example.com/v2c", "sha256": valid_sha},
        }).encode("utf-8")
        same = json.dumps({
            "version": "0.2.0",
            "linux_amd64": {"url": "https://example.com/v2c", "sha256": valid_sha},
        }).encode("utf-8")
        missing_arch = json.dumps({"version": "0.3.0"}).encode("utf-8")

        with (
            mock.patch.object(updater, "_http_get", return_value=newer),
            mock.patch.object(updater, "_norm_arch", return_value="amd64"),
        ):
            info = updater.check_app_update(url="https://example.com/version.json", current_version="0.2.0")
            self.assertEqual(info, {"current": "0.2.0", "latest": "0.3.0", "url": "https://example.com/v2c", "sha256": valid_sha})

        with (
            mock.patch.object(updater, "_http_get", return_value=same),
            mock.patch.object(updater, "_norm_arch", return_value="amd64"),
        ):
            self.assertIsNone(updater.check_app_update(url="https://example.com/version.json", current_version="0.2.0"))

        with (
            mock.patch.object(updater, "_http_get", return_value=missing_arch),
            mock.patch.object(updater, "_norm_arch", return_value="amd64"),
        ):
            self.assertIsNone(updater.check_app_update(url="https://example.com/version.json", current_version="0.2.0"))

    def test_download_and_install_update_verification(self):
        with tempfile.TemporaryDirectory() as td:
            target = Path(td) / "v2c"
            original = b"\x7fELF-old"
            target.write_bytes(original)

            good_elf = b"\x7fELF-new-binary-payload"
            good_sha = hashlib.sha256(good_elf).hexdigest()
            with mock.patch.object(updater, "_http_get", return_value=good_elf):
                updater.download_and_install_update({"url": "https://x/v2c", "sha256": good_sha}, target_path=target)
            self.assertEqual(target.read_bytes(), good_elf)
            mode = stat.S_IMODE(target.stat().st_mode)
            self.assertEqual(mode, 0o755)

            # Bad SHA-256 rejected and original untouched
            with mock.patch.object(updater, "_http_get", return_value=b"\x7fELF-tampered"):
                with self.assertRaises(RuntimeError) as ctx:
                    updater.download_and_install_update({"url": "https://x/v2c", "sha256": good_sha}, target_path=target)
                self.assertIn("SHA-256", str(ctx.exception))
            self.assertEqual(target.read_bytes(), good_elf)

            # Non-ELF rejected even with matching SHA-256
            not_elf = b"<html>404</html>"
            not_elf_sha = hashlib.sha256(not_elf).hexdigest()
            with mock.patch.object(updater, "_http_get", return_value=not_elf):
                with self.assertRaises(RuntimeError) as ctx:
                    updater.download_and_install_update({"url": "https://x/v2c", "sha256": not_elf_sha}, target_path=target)
                self.assertIn("ELF", str(ctx.exception))
            self.assertEqual(target.read_bytes(), good_elf)

    def test_footer_reload_hint_dev_vs_prod(self):
        class FakeScr:
            def __init__(self):
                self.lines = []
            def getmaxyx(self):
                return (24, 140)
            def addstr(self, y, x, s, attr=0):
                self.lines.append((y, x, s))

        for is_prod, expect in ((False, True), (True, False)):
            ui = V2CTui.__new__(V2CTui)
            ui.scr = FakeScr()
            ui.busy = False
            ui.confirm_del = False
            ui.cfg_settings = dict(DEFAULT_SETTINGS)
            ui.c_hint = 0
            ui.is_prod = is_prod
            ui._render_bottom(24, 140)
            txt = "\n".join(s for _, _, s in ui.scr.lines)
            self.assertEqual("[r] Перезагрузить" in txt, expect)

    def test_frozen_bin_dir_and_find_bin_priority(self):
        from v2c import paths
        from v2c.core import downloader

        with tempfile.TemporaryDirectory() as td:
            fake_data = Path(td) / "data"
            fake_proj = Path(td) / "proj"
            (fake_proj / "bin").mkdir(parents=True)
            proj_xray = fake_proj / "bin" / "xray"
            proj_xray.write_bytes(b"proj")

            with (
                mock.patch.dict(os.environ, {"V2C_FORCE_PROD": "1", "V2C_FORCE_DEV": ""}, clear=False),
                mock.patch.object(paths, "DATA_DIR", fake_data),
                mock.patch.object(paths, "PROJECT_DIR", fake_proj),
                mock.patch.object(downloader, "DATA_DIR", fake_data),
            ):
                self.assertEqual(paths.get_bin_dir(), fake_data / "bin")
                dest = downloader._resolve_dest_dir(None)
                self.assertEqual(dest, fake_data / "bin")
                self.assertTrue(dest.is_dir())

                # In prod mode, ignore PROJECT_DIR/bin and fall back to PATH if DATA_DIR/bin empty
                with mock.patch("shutil.which", return_value="/usr/bin/xray"):
                    self.assertEqual(paths._find_bin("xray"), Path("/usr/bin/xray"))

                # Once DATA_DIR/bin has xray, it MUST win over PATH and PROJECT_DIR/bin
                data_xray = fake_data / "bin" / "xray"
                data_xray.write_bytes(b"data")
                with mock.patch("shutil.which", return_value="/usr/bin/xray"):
                    self.assertEqual(paths._find_bin("xray"), data_xray)

            with (
                mock.patch.dict(os.environ, {"V2C_FORCE_PROD": "", "V2C_FORCE_DEV": "1"}, clear=False),
                mock.patch.object(paths, "DATA_DIR", fake_data),
                mock.patch.object(paths, "PROJECT_DIR", fake_proj),
            ):
                self.assertEqual(paths.get_bin_dir(), fake_proj / "bin")
                # In dev mode: PROJECT_DIR/bin > DATA_DIR/bin > PATH
                with mock.patch("shutil.which", return_value="/usr/bin/xray"):
                    self.assertEqual(paths._find_bin("xray"), proj_xray)
                proj_xray.unlink()
                with mock.patch("shutil.which", return_value="/usr/bin/xray"):
                    self.assertEqual(paths._find_bin("xray"), fake_data / "bin" / "xray")
                (fake_data / "bin" / "xray").unlink()
                with mock.patch("shutil.which", return_value="/usr/bin/xray"):
                    self.assertEqual(paths._find_bin("xray"), Path("/usr/bin/xray"))

    def test_get_self_binary_path_and_onefile_update(self):
        import sys
        from v2c import paths

        with tempfile.TemporaryDirectory() as td:
            real_bin = Path(td) / "v2c-real"
            real_bin.write_bytes(b"\x7fELF-old")
            argv_bin = Path(td) / "v2c-argv"
            argv_bin.write_bytes(b"\x7fELF-argv")
            tmp_exe = Path(td) / "tmp_onefile_exe"
            tmp_exe.write_bytes(b"\x7fELF-tmp")

            # 1. NUITKA_ONEFILE_BINARY wins over sys.executable and sys.argv[0]
            with (
                mock.patch.dict(os.environ, {"NUITKA_ONEFILE_BINARY": str(real_bin), "V2C_FORCE_PROD": "1"}, clear=False),
                mock.patch.object(sys, "executable", str(tmp_exe)),
                mock.patch.object(sys, "argv", [str(argv_bin)]),
            ):
                self.assertEqual(paths.get_self_binary_path(), real_bin.resolve())
                # download_and_install_update(target_path=None) writes to NUITKA_ONEFILE_BINARY
                new_elf = b"\x7fELF-v104-payload"
                new_sha = hashlib.sha256(new_elf).hexdigest()
                with mock.patch.object(updater, "_http_get", return_value=new_elf):
                    out = updater.download_and_install_update({"url": "https://x/v2c", "sha256": new_sha}, target_path=None)
                self.assertEqual(out, real_bin.resolve())
                self.assertEqual(real_bin.read_bytes(), new_elf)
                self.assertEqual(tmp_exe.read_bytes(), b"\x7fELF-tmp")

            # 2. V2C_FORCE_PROD=1 without NUITKA_ONEFILE_BINARY falls back to sys.argv[0]
            with (
                mock.patch.dict(os.environ, {"NUITKA_ONEFILE_BINARY": "", "V2C_FORCE_PROD": "1", "V2C_FORCE_DEV": ""}, clear=False),
                mock.patch.object(sys, "executable", str(tmp_exe)),
                mock.patch.object(sys, "argv", [str(argv_bin)]),
            ):
                self.assertEqual(paths.get_self_binary_path(), argv_bin.resolve())


if __name__ == "__main__":
    unittest.main()
