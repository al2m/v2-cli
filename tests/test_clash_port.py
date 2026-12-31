"""Unit tests for dynamic Clash API port selection and config/stats integration."""
import io
import json
import socket
import tempfile
import unittest
from pathlib import Path
from unittest import mock

from v2c import paths
from v2c.core.config_gen import build_singbox_config
from v2c.core.stats import fetch_singbox_connections


class _FakeHTTPResp(io.BytesIO):
    def __enter__(self):
        return self

    def __exit__(self, *args):
        self.close()
        return False


class TestClashPort(unittest.TestCase):
    def test_pick_clash_port_free_and_occupied(self):
        # Grab two adjacent ephemeral-like free ports to avoid colliding with system services.
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s1:
            s1.bind(("127.0.0.1", 0))
            p1 = s1.getsockname()[1]
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s2:
            s2.bind(("127.0.0.1", 0))
            p2 = s2.getsockname()[1]
            if p2 == p1:
                self.skipTest("OS reused same ephemeral port")

        # Both free -> picks first.
        self.assertEqual(paths.pick_clash_port("127.0.0.1", (p1, p2)), p1)

        # Occupy p1 -> falls back to p2.
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as holder:
            holder.bind(("127.0.0.1", p1))
            holder.listen(1)
            self.assertEqual(paths.pick_clash_port("127.0.0.1", (p1, p2)), p2)

            # Occupy both -> falls back to ports[0].
            with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as holder2:
                holder2.bind(("127.0.0.1", p2))
                holder2.listen(1)
                self.assertEqual(paths.pick_clash_port("127.0.0.1", (p1, p2)), p1)

    def test_pick_clash_port_defaults_use_9090_and_9091(self):
        self.assertEqual(paths.LOCAL_CLASH_PORT, 9090)
        self.assertEqual(paths.LOCAL_CLASH_FALLBACK_PORT, 9091)
        self.assertEqual(paths.LOCAL_CLASH_PORTS, (9090, 9091))

    def test_get_active_clash_port(self):
        with tempfile.TemporaryDirectory() as td:
            cfg_path = Path(td) / "singbox_tun.json"
            with mock.patch.object(paths, "SINGBOX_CFG", cfg_path):
                # Missing file -> default 9090
                self.assertEqual(paths.get_active_clash_port(), paths.LOCAL_CLASH_PORT)

                # Valid config with fallback port
                cfg_path.write_text(
                    json.dumps({"experimental": {"clash_api": {"external_controller": "127.0.0.1:9091"}}}),
                    encoding="utf-8",
                )
                self.assertEqual(paths.get_active_clash_port(), 9091)

                # Malformed JSON -> default 9090
                cfg_path.write_text("{not-json", encoding="utf-8")
                self.assertEqual(paths.get_active_clash_port(), paths.LOCAL_CLASH_PORT)

                # Invalid port -> default 9090
                cfg_path.write_text(
                    json.dumps({"experimental": {"clash_api": {"external_controller": "127.0.0.1:abc"}}}),
                    encoding="utf-8",
                )
                self.assertEqual(paths.get_active_clash_port(), paths.LOCAL_CLASH_PORT)

    def test_build_singbox_config_clash_port(self):
        with tempfile.TemporaryDirectory() as td:
            out = Path(td) / "sb.json"
            build_singbox_config(out_path=out, xray_bin_path="/usr/bin/xray", clash_port=9091)
            cfg = json.loads(out.read_text(encoding="utf-8"))
            self.assertEqual(cfg["experimental"]["clash_api"]["external_controller"], "127.0.0.1:9091")

    def test_fetch_singbox_connections_uses_active_port_or_explicit(self):
        seen_urls: list[str] = []

        class _FakeOpener:
            def open(self, url, timeout=0.25):
                seen_urls.append(url)
                return _FakeHTTPResp(b'{"connections": []}')

        with (
            mock.patch("v2c.core.stats.get_active_clash_port", return_value=9091),
            mock.patch("urllib.request.build_opener", return_value=_FakeOpener()),
        ):
            self.assertEqual(fetch_singbox_connections(timeout=0.1), [])
            self.assertEqual(fetch_singbox_connections(port=9095, timeout=0.1), [])

        self.assertEqual(seen_urls, ["http://127.0.0.1:9091/connections", "http://127.0.0.1:9095/connections"])


if __name__ == "__main__":
    unittest.main()
