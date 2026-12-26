"""Opt-in live integration tests for v2c (run with V2C_LIVE_TEST=1)."""
import json
import os
import shutil
import socket
import subprocess
import tempfile
import time
import unittest
import urllib.request
from pathlib import Path

from v2c.core.config_gen import build_singbox_config, build_xray_config
from v2c.paths import DB_FILE, find_singbox_bin, find_xray_bin
from v2c.subs import list_subscriptions


def _free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return int(s.getsockname()[1])


def _wait_port(port: int, timeout: float = 8.0) -> bool:
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        try:
            with socket.create_connection(("127.0.0.1", port), timeout=0.25):
                return True
        except OSError:
            time.sleep(0.08)
    return False


def _stop_proc(proc: subprocess.Popen | None):
    if not proc or proc.poll() is not None:
        return
    try:
        proc.terminate()
        proc.wait(timeout=3.0)
    except Exception:
        try:
            proc.kill()
            proc.wait(timeout=2.0)
        except Exception:
            pass


def _pick_fastest_server(db_path: Path) -> tuple[dict, int] | None:
    subs = list_subscriptions(db_path=db_path)
    candidates = [
        s for sub in subs for s in (sub.get("servers") or [])
        if not s.get("is_header") and s.get("address") and int(s.get("port") or 0) > 0
    ]
    best: tuple[dict, int] | None = None
    for srv in candidates:
        host, port = str(srv["address"]), int(srv["port"])
        t0 = time.monotonic()
        try:
            with socket.create_connection((host, port), timeout=3.0):
                ms = int((time.monotonic() - t0) * 1000)
            if best is None or ms < best[1]:
                best = (srv, ms)
        except OSError:
            continue
    return best


def _proxy_get(url: str, port: int, timeout: float = 15.0, retries: int = 1) -> tuple[int, bytes, int]:
    proxy = f"http://127.0.0.1:{port}"
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({"http": proxy, "https": proxy}))
    last_err: Exception | None = None
    for attempt in range(retries + 1):
        req = urllib.request.Request(url, headers={"User-Agent": "v2c-live-test/1.0", "Connection": "close"})
        t0 = time.monotonic()
        try:
            with opener.open(req, timeout=timeout) as resp:
                body = resp.read()
                ms = int((time.monotonic() - t0) * 1000)
                return int(resp.status), body, ms
        except urllib.error.URLError as exc:
            last_err = exc
            if attempt < retries and isinstance(exc.reason, (BrokenPipeError, ConnectionResetError)):
                time.sleep(0.3)
                continue
            raise
    raise last_err  # pragma: no cover


@unittest.skipUnless(os.environ.get("V2C_LIVE_TEST") == "1", "Set V2C_LIVE_TEST=1 to run live network tests")
class TestLive(unittest.TestCase):
    _tmp: tempfile.TemporaryDirectory | None = None
    _xray_proc: subprocess.Popen | None = None
    _xray_port: int = 0
    _metrics_port: int = 0
    _tcp_ms: int = 0
    _server: dict = {}

    @classmethod
    def setUpClass(cls):
        db_path = Path(os.environ.get("V2C_LIVE_DB") or DB_FILE)
        if not db_path.is_file():
            raise unittest.SkipTest(f"DB not found: {db_path}")
        xray_bin = find_xray_bin()
        if not xray_bin:
            raise unittest.SkipTest("xray binary not found")
        picked = _pick_fastest_server(db_path)
        if not picked:
            raise unittest.SkipTest("No TCP-reachable server found in DB")
        cls._server, cls._tcp_ms = picked
        cls._tmp = tempfile.TemporaryDirectory(prefix="v2c_live_")
        td = Path(cls._tmp.name)
        cls._xray_port = _free_port()
        cls._metrics_port = _free_port()
        cfg_path = build_xray_config(cls._server, out_path=td / "xray.json")
        cfg = json.loads(cfg_path.read_text(encoding="utf-8"))
        cfg["inbounds"][0]["port"] = cls._xray_port
        cfg["metrics"]["listen"] = f"127.0.0.1:{cls._metrics_port}"
        cfg_path.write_text(json.dumps(cfg, indent=2), encoding="utf-8")
        cls._log_path = td / "xray.log"
        cls._log_fh = open(cls._log_path, "w", encoding="utf-8")
        cls._xray_proc = subprocess.Popen(
            [str(xray_bin), "run", "-c", str(cfg_path)],
            stdout=cls._log_fh, stderr=cls._log_fh,
        )
        if not _wait_port(cls._xray_port, timeout=8.0):
            err = cls._log_path.read_text(errors="ignore")
            cls.tearDownClass()
            raise RuntimeError(f"Isolated xray did not open port {cls._xray_port}: {err}")

    @classmethod
    def tearDownClass(cls):
        _stop_proc(cls._xray_proc)
        cls._xray_proc = None
        if getattr(cls, "_log_fh", None):
            try:
                cls._log_fh.close()
            except Exception:
                pass
        if cls._tmp:
            cls._tmp.cleanup()
            cls._tmp = None

    def test_tcp_and_http_204_ping(self):
        status, _, http_ms = _proxy_get("https://www.gstatic.com/generate_204", self._xray_port)
        self.assertEqual(status, 204)
        print(f"\n  [LIVE] server={self._server.get('remarks') or self._server.get('address')} | TCP={self._tcp_ms}ms | HTTP204={http_ms}ms")

    def test_https_sites_via_xray(self):
        status, body, ms = _proxy_get("https://www.google.com", self._xray_port)
        self.assertEqual(status, 200)
        self.assertIn(b"google", body.lower())
        print(f"\n  [LIVE] google.com HTTP={status} bytes={len(body)} time={ms}ms")

    def test_headless_firefox_via_xray(self):
        ff = shutil.which("firefox")
        if not ff:
            self.skipTest("firefox binary not found")
        td = Path(self._tmp.name)
        prof = td / "ff_profile"
        prof.mkdir(parents=True, exist_ok=True)
        shot = td / "google.png"
        user_js = (
            'user_pref("network.proxy.type", 1);\n'
            f'user_pref("network.proxy.http", "127.0.0.1");\n'
            f'user_pref("network.proxy.http_port", {self._xray_port});\n'
            f'user_pref("network.proxy.ssl", "127.0.0.1");\n'
            f'user_pref("network.proxy.ssl_port", {self._xray_port});\n'
            'user_pref("network.proxy.no_proxies_on", "");\n'
            'user_pref("network.http.http3.enable", false);\n'
            'user_pref("network.trr.mode", 5);\n'
            'user_pref("network.captive-portal-service.enabled", false);\n'
            'user_pref("network.connectivity-service.enabled", false);\n'
            'user_pref("datareporting.healthreport.uploadEnabled", false);\n'
            'user_pref("toolkit.telemetry.enabled", false);\n'
            'user_pref("browser.shell.checkDefaultBrowser", false);\n'
        )
        (prof / "user.js").write_text(user_js, encoding="utf-8")
        env = os.environ.copy()
        env["MOZ_HEADLESS"] = "1"
        t0 = time.monotonic()
        res = subprocess.run(
            [ff, "--headless", "--no-remote", "--profile", str(prof), "--screenshot", str(shot), "https://www.google.com"],
            env=env, capture_output=True, text=True, timeout=30, check=False,
        )
        elapsed_ms = int((time.monotonic() - t0) * 1000)
        self.assertEqual(res.returncode, 0, msg=f"firefox stderr: {res.stderr[-500:]}")
        self.assertTrue(shot.is_file(), msg="screenshot file not created")
        data = shot.read_bytes()
        self.assertTrue(data.startswith(b"\x89PNG"), msg="screenshot is not a valid PNG")
        self.assertGreater(len(data), 4096, msg=f"screenshot too small: {len(data)} bytes")
        print(f"\n  [LIVE] firefox screenshot={len(data)}B time={elapsed_ms}ms")

    def test_live_singbox_bypass_routing(self):
        sb_bin = find_singbox_bin()
        if not sb_bin:
            self.skipTest("sing-box binary not found")
        td = Path(self._tmp.name)
        sb_port = _free_port()
        clash_port = _free_port()
        profile = {
            "mode": "tunnel",
            "exceptions": [{"name": "gstatic-direct", "action": "direct", "targets": "www.gstatic.com"}],
        }
        sb_cfg_path = build_singbox_config(out_path=td / "sb_live.json", bypass_profile=profile)
        cfg = json.loads(sb_cfg_path.read_text(encoding="utf-8"))
        cfg["log"]["level"] = "info"
        cfg["inbounds"] = [{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": sb_port}]
        for ob in cfg["outbounds"]:
            if ob.get("tag") == "proxy":
                ob["server"] = "127.0.0.1"
                ob["server_port"] = self._xray_port
        cfg["route"].pop("auto_detect_interface", None)
        cfg["experimental"]["clash_api"]["external_controller"] = f"127.0.0.1:{clash_port}"
        sb_cfg_path.write_text(json.dumps(cfg, indent=2), encoding="utf-8")

        chk = subprocess.run([str(sb_bin), "check", "-c", str(sb_cfg_path)], capture_output=True, text=True)
        self.assertEqual(chk.returncode, 0, msg=chk.stderr)

        sb_log = td / "sb_live.log"
        sb_proc = None
        with open(sb_log, "w", encoding="utf-8") as log_fh:
            try:
                sb_proc = subprocess.Popen([str(sb_bin), "run", "-c", str(sb_cfg_path), "--disable-color"], stdout=log_fh, stderr=log_fh)
                self.assertTrue(_wait_port(sb_port, timeout=6.0), msg=f"sing-box failed to open {sb_port}")
                st_direct, _, ms_direct = _proxy_get("https://www.gstatic.com/generate_204", sb_port)
                st_proxy, body_proxy, ms_proxy = _proxy_get("https://www.google.com", sb_port)
                self.assertEqual(st_direct, 204)
                self.assertEqual(st_proxy, 200)
                self.assertIn(b"google", body_proxy.lower())
                # Verify Clash API responds
                opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
                with opener.open(f"http://127.0.0.1:{clash_port}/connections", timeout=2.0) as resp:
                    clash_data = json.loads(resp.read().decode("utf-8"))
                self.assertIsInstance(clash_data, dict)
            finally:
                _stop_proc(sb_proc)
        log_txt = sb_log.read_text(errors="ignore")
        self.assertIn("outbound/direct[direct]", log_txt, msg=f"direct route not observed:\n{log_txt[-1000:]}")
        self.assertIn("outbound/socks[proxy]", log_txt, msg=f"proxy route not observed:\n{log_txt[-1000:]}")
        print(f"\n  [LIVE] sing-box bypass: gstatic(direct)={ms_direct}ms | google(proxy)={ms_proxy}ms")

    def test_ipv6_via_xray(self):
        import ipaddress
        status, body, ms = _proxy_get("https://api64.ipify.org", self._xray_port)
        self.assertEqual(status, 200)
        ip_str = body.decode("utf-8", errors="ignore").strip()
        ip_obj = ipaddress.ip_address(ip_str)
        print(f"\n  [LIVE] api64.ipify.org={ip_obj} (v{ip_obj.version}) time={ms}ms")


if __name__ == "__main__":
    unittest.main()
