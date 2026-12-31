"""Unit tests for core minimum version checks and auto-download fallback."""
import io
import json
import subprocess
import tarfile
import tempfile
import unittest
import zipfile
from pathlib import Path
from unittest import mock

from v2c.core import downloader


def _make_xray_zip(content: bytes = b"new-xray") -> bytes:
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w") as zf:
        zf.writestr("xray", content)
    return buf.getvalue()


def _make_singbox_tgz(content: bytes = b"new-singbox") -> bytes:
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w:gz") as tf:
        info = tarfile.TarInfo("sing-box-1.14.0-linux-amd64/sing-box")
        info.size = len(content)
        tf.addfile(info, io.BytesIO(content))
    return buf.getvalue()


class TestDownloaderCompat(unittest.TestCase):
    def test_is_core_compatible_thresholds_and_errors(self):
        with mock.patch("subprocess.run", return_value=subprocess.CompletedProcess([], 0, "sing-box version 1.12.0\n", "")):
            self.assertTrue(downloader.is_core_compatible("sing-box", Path("/usr/bin/sing-box")))
        with mock.patch("subprocess.run", return_value=subprocess.CompletedProcess([], 0, "sing-box version 1.11.9\n", "")):
            self.assertFalse(downloader.is_core_compatible("sing-box", Path("/usr/bin/sing-box")))

        with mock.patch("subprocess.run", return_value=subprocess.CompletedProcess([], 0, "Xray 26.0.0 (go1.26)\n", "")):
            self.assertTrue(downloader.is_core_compatible("xray", Path("/usr/bin/xray")))
        with mock.patch("subprocess.run", return_value=subprocess.CompletedProcess([], 0, "Xray 25.12.31 (go1.25)\n", "")):
            self.assertFalse(downloader.is_core_compatible("xray", Path("/usr/bin/xray")))

        # Non-zero exit code, unparseable output, and OSError -> False
        with mock.patch("subprocess.run", return_value=subprocess.CompletedProcess([], 1, "sing-box version 1.14.0\n", "")):
            self.assertFalse(downloader.is_core_compatible("sing-box", Path("/usr/bin/sing-box")))
        with mock.patch("subprocess.run", return_value=subprocess.CompletedProcess([], 0, "garbage output\n", "")):
            self.assertFalse(downloader.is_core_compatible("xray", Path("/usr/bin/xray")))
        with mock.patch("subprocess.run", side_effect=OSError("exec format error")):
            self.assertFalse(downloader.is_core_compatible("sing-box", Path("/usr/bin/sing-box")))

    def test_ensure_singbox_old_version_triggers_download(self):
        with tempfile.TemporaryDirectory() as td:
            dest_dir = Path(td)
            meta = json.dumps(
                {
                    "tag_name": "v1.14.0",
                    "assets": [
                        {
                            "name": "sing-box-1.14.0-linux-amd64.tar.gz",
                            "browser_download_url": "https://example.invalid/sb.tar.gz",
                        }
                    ],
                }
            ).encode("utf-8")
            tgz = _make_singbox_tgz(b"fresh-singbox")

            with (
                mock.patch.object(downloader, "find_singbox_bin", return_value=Path("/usr/bin/sing-box")),
                mock.patch.object(downloader, "_norm_arch", return_value="amd64"),
                mock.patch.object(downloader, "_resolve_latest_tag", side_effect=OSError("skip redirect")),
                mock.patch(
                    "subprocess.run",
                    return_value=subprocess.CompletedProcess([], 0, "sing-box version 1.10.0\n", ""),
                ),
                mock.patch.object(downloader, "_http_get", side_effect=[meta, tgz]) as m_get,
            ):
                out = downloader.ensure_singbox(bin_dir=dest_dir)

            self.assertEqual(out, dest_dir / "sing-box")
            self.assertEqual(out.read_bytes(), b"fresh-singbox")
            self.assertEqual(m_get.call_count, 2)

    def test_ensure_xray_old_version_triggers_download(self):
        with tempfile.TemporaryDirectory() as td:
            dest_dir = Path(td)
            meta = json.dumps(
                {
                    "tag_name": "v26.9.9",
                    "assets": [
                        {
                            "name": "Xray-linux-64.zip",
                            "browser_download_url": "https://example.invalid/xray.zip",
                        }
                    ],
                }
            ).encode("utf-8")
            zdata = _make_xray_zip(b"fresh-xray")

            with (
                mock.patch.object(downloader, "find_xray_bin", return_value=Path("/usr/bin/xray")),
                mock.patch.object(downloader, "_norm_arch", return_value="amd64"),
                mock.patch.object(downloader, "_resolve_latest_tag", side_effect=OSError("skip redirect")),
                mock.patch(
                    "subprocess.run",
                    return_value=subprocess.CompletedProcess([], 0, "Xray 1.8.24 (Xray)\n", ""),
                ),
                mock.patch.object(downloader, "_http_get", side_effect=[meta, zdata]) as m_get,
            ):
                out = downloader.ensure_xray(bin_dir=dest_dir)

            self.assertEqual(out, dest_dir / "xray")
            self.assertEqual(out.read_bytes(), b"fresh-xray")
            self.assertEqual(m_get.call_count, 2)

    def test_ensure_compatible_cores_skip_download(self):
        sb_path = Path("/usr/bin/sing-box")
        xr_path = Path("/usr/bin/xray")
        with (
            mock.patch.object(downloader, "find_singbox_bin", return_value=sb_path),
            mock.patch(
                "subprocess.run",
                return_value=subprocess.CompletedProcess([], 0, "sing-box version 1.12.0\n", ""),
            ),
            mock.patch.object(downloader, "_http_get") as m_get,
        ):
            self.assertEqual(downloader.ensure_singbox(), sb_path)
            m_get.assert_not_called()

        with (
            mock.patch.object(downloader, "find_xray_bin", return_value=xr_path),
            mock.patch(
                "subprocess.run",
                return_value=subprocess.CompletedProcess([], 0, "Xray 26.0.0 (Xray)\n", ""),
            ),
            mock.patch.object(downloader, "_http_get") as m_get,
        ):
            self.assertEqual(downloader.ensure_xray(), xr_path)
            m_get.assert_not_called()

    def test_ensure_old_core_download_failure_reports_versions(self):
        with (
            mock.patch.object(downloader, "find_singbox_bin", return_value=Path("/usr/bin/sing-box")),
            mock.patch.object(downloader, "_resolve_latest_tag", side_effect=OSError("skip redirect")),
            mock.patch(
                "subprocess.run",
                return_value=subprocess.CompletedProcess([], 0, "sing-box version 1.10.0\n", ""),
            ),
            mock.patch.object(downloader, "_http_get", side_effect=OSError("network down")),
        ):
            with self.assertRaises(RuntimeError) as ctx:
                downloader.ensure_singbox()
        msg = str(ctx.exception)
        self.assertIn("v1.10.0", msg)
        self.assertIn("sing-box >= 1.12", msg)
        self.assertIn("network down", msg)

        with (
            mock.patch.object(downloader, "find_xray_bin", return_value=Path("/usr/bin/xray")),
            mock.patch.object(downloader, "_resolve_latest_tag", side_effect=OSError("skip redirect")),
            mock.patch(
                "subprocess.run",
                return_value=subprocess.CompletedProcess([], 0, "Xray 1.8.24 (Xray)\n", ""),
            ),
            mock.patch.object(downloader, "_http_get", side_effect=OSError("offline")),
        ):
            with self.assertRaises(RuntimeError) as ctx2:
                downloader.ensure_xray()
        msg2 = str(ctx2.exception)
        self.assertIn("v1.8.24", msg2)
        self.assertIn("xray >= 26.0", msg2)
        self.assertIn("offline", msg2)

    def test_ensure_unparseable_old_core_download_failure_reports_unknown(self):
        with (
            mock.patch.object(downloader, "find_xray_bin", return_value=Path("/usr/bin/xray")),
            mock.patch.object(downloader, "_resolve_latest_tag", side_effect=OSError("skip redirect")),
            mock.patch(
                "subprocess.run",
                return_value=subprocess.CompletedProcess([], 0, "broken\n", ""),
            ),
            mock.patch.object(downloader, "_http_get", side_effect=OSError("timeout")),
        ):
            with self.assertRaises(RuntimeError) as ctx:
                downloader.ensure_xray()
        msg = str(ctx.exception)
        self.assertIn("неизвестная версия", msg)
        self.assertIn("xray >= 26.0", msg)
        self.assertIn("timeout", msg)

    def test_resolve_latest_tag_parses_redirect_url(self):
        class _FakeResp:
            def __enter__(self):
                return self

            def __exit__(self, *args):
                return False

            def geturl(self):
                return "https://github.com/SagerNet/sing-box/releases/tag/v1.14.12"

        with mock.patch("urllib.request.urlopen", return_value=_FakeResp()) as m_open:
            tag = downloader._resolve_latest_tag("SagerNet/sing-box", timeout=5)
        self.assertEqual(tag, "v1.14.12")
        req = m_open.call_args.args[0]
        self.assertEqual(req.full_url, "https://github.com/SagerNet/sing-box/releases/latest")
        self.assertEqual(req.get_method(), "HEAD")

    def test_ensure_core_downloads_via_redirect_without_api(self):
        with tempfile.TemporaryDirectory() as td:
            dest_dir = Path(td)
            tgz = _make_singbox_tgz(b"redirect-singbox")
            with (
                mock.patch.object(downloader, "find_singbox_bin", return_value=None),
                mock.patch.object(downloader, "_norm_arch", return_value="amd64"),
                mock.patch.object(downloader, "_resolve_latest_tag", return_value="v1.14.12"),
                mock.patch.object(downloader, "_http_get", return_value=tgz) as m_get,
            ):
                out = downloader.ensure_singbox(bin_dir=dest_dir)
            self.assertEqual(out.read_bytes(), b"redirect-singbox")
            self.assertEqual(m_get.call_count, 1)
            dl_url = m_get.call_args.args[0]
            self.assertEqual(
                dl_url,
                "https://github.com/SagerNet/sing-box/releases/download/v1.14.12/sing-box-1.14.12-linux-amd64.tar.gz",
            )
            self.assertNotIn("api.github.com", dl_url)


if __name__ == "__main__":
    unittest.main()
