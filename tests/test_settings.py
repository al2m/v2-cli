"""Unit tests for v2c settings, IPv6 config gen, core check/update, and real core validation."""
import json
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest import mock

from v2c.core.config_gen import build_singbox_config, build_xray_config
from v2c.core.downloader import check_core_update
from v2c.core.settings import DEFAULT_SETTINGS, fmt_hours_ru, get_settings, set_setting
from v2c.paths import find_singbox_bin, find_xray_bin

SAMPLE_SRV = {
    "protocol": "vless",
    "address": "vpn.example.com",
    "port": 443,
    "uuid": "11111111-2222-3333-4444-555555555555",
    "network": "tcp",
    "security": "tls",
}


class TestSettingsAndIPv6(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.db_path = Path(self._tmp.name) / "v2c.db"

    def tearDown(self):
        self._tmp.cleanup()

    def test_settings_persistence_and_coercion(self):
        self.assertEqual(get_settings(db_path=self.db_path), DEFAULT_SETTINGS)
        set_setting("vpn_dns", "https://dns.google/dns-query", db_path=self.db_path)
        set_setting("direct_dns", "77.88.8.8", db_path=self.db_path)
        set_setting("tun_stack", "gvisor", db_path=self.db_path)
        set_setting("strict_route", False, db_path=self.db_path)
        set_setting("ipv6_mode", "enabled", db_path=self.db_path)
        set_setting("auto_update_hours", 5, db_path=self.db_path)
        set_setting("log_level", "none", db_path=self.db_path)
        set_setting("run_in_background", False, db_path=self.db_path)
        s = get_settings(db_path=self.db_path)
        self.assertEqual(s["vpn_dns"], "https://dns.google/dns-query")
        self.assertEqual(s["direct_dns"], "77.88.8.8")
        self.assertEqual(s["tun_stack"], "gvisor")
        self.assertFalse(s["strict_route"])
        self.assertEqual(s["ipv6_mode"], "enabled")
        self.assertEqual(s["auto_update_hours"], 5)
        self.assertEqual(s["log_level"], "none")
        self.assertFalse(s["run_in_background"])

    def test_custom_dns_validation_and_confirm_del_escape(self):
        set_setting("vpn_dns", "bad dns!!", db_path=self.db_path)
        set_setting("direct_dns", "https://", db_path=self.db_path)
        s = get_settings(db_path=self.db_path)
        self.assertEqual(s["vpn_dns"], DEFAULT_SETTINGS["vpn_dns"])
        self.assertEqual(s["direct_dns"], DEFAULT_SETTINGS["direct_dns"])
        set_setting("vpn_dns", "2606:4700:4700::1111", db_path=self.db_path)
        self.assertEqual(get_settings(db_path=self.db_path)["vpn_dns"], "2606:4700:4700::1111")

        # confirm_del + Esc / q cancels delete instead of triggering full quit
        from collections import deque
        from v2c.tui.app import V2CTui
        ui = V2CTui.__new__(V2CTui)
        ui.view_mode = "main"
        ui.layout_map = {}
        ui.confirm_del = True
        ui.running = True
        ui.cfg_settings = dict(DEFAULT_SETTINGS)
        ui.events = deque(maxlen=10)
        ui._action_full_quit = mock.MagicMock()
        ui._handle_key("\x1b")
        self.assertFalse(ui.confirm_del)
        self.assertTrue(ui.running)
        ui._action_full_quit.assert_not_called()
        ui.confirm_del = True
        ui._handle_key("q")
        self.assertFalse(ui.confirm_del)
        self.assertTrue(ui.running)
        ui._action_full_quit.assert_not_called()

    def test_fmt_hours_ru(self):
        cases = {0: "Выключено", 1: "1 час", 2: "2 часа", 5: "5 часов", 11: "11 часов", 21: "21 час"}
        for n, exp in cases.items():
            self.assertEqual(fmt_hours_ru(n), exp)

    def test_ipv6_config_assertions(self):
        td = Path(self._tmp.name)
        # ipv4_only
        s1 = {**DEFAULT_SETTINGS, "ipv6_mode": "ipv4_only", "log_level": "error"}
        x1 = json.loads(build_xray_config(SAMPLE_SRV, td / "x1.json", settings=s1).read_text())
        sb1 = json.loads(build_singbox_config(td / "sb1.json", settings=s1).read_text())
        direct1 = next(ob for ob in x1["outbounds"] if ob["tag"] == "direct")
        self.assertEqual(direct1.get("settings", {}).get("domainStrategy"), "UseIPv4")
        self.assertEqual(x1["log"]["loglevel"], "error")
        self.assertEqual(sb1["dns"]["strategy"], "ipv4_only")
        self.assertEqual(len(sb1["inbounds"][0]["address"]), 1)
        self.assertIn({"action": "predefined", "rcode": "NOERROR", "query_type": ["AAAA"]}, sb1["dns"]["rules"])
        # prefer_ipv4
        s2 = {**DEFAULT_SETTINGS, "ipv6_mode": "prefer_ipv4"}
        sb2 = json.loads(build_singbox_config(td / "sb2.json", settings=s2).read_text())
        self.assertEqual(sb2["dns"]["strategy"], "prefer_ipv4")
        self.assertEqual(len(sb2["inbounds"][0]["address"]), 1)
        # enabled
        s3 = {**DEFAULT_SETTINGS, "ipv6_mode": "enabled", "log_level": "none"}
        x3 = json.loads(build_xray_config(SAMPLE_SRV, td / "x3.json", settings=s3).read_text())
        sb3 = json.loads(build_singbox_config(td / "sb3.json", settings=s3).read_text())
        direct3 = next(ob for ob in x3["outbounds"] if ob["tag"] == "direct")
        self.assertNotIn("settings", direct3)
        self.assertEqual(x3["log"]["loglevel"], "none")
        self.assertEqual(sb3["log"], {"disabled": True})
        self.assertEqual(sb3["dns"]["strategy"], "prefer_ipv6")
        self.assertIn("fdfe:dcba:9876::1/126", sb3["inbounds"][0]["address"])

    def test_check_core_update_semver(self):
        payload = json.dumps({"tag_name": "v26.10.0"}).encode("utf-8")
        with (
            mock.patch("v2c.core.downloader._resolve_latest_tag", side_effect=OSError("fallback")),
            mock.patch("v2c.core.downloader._http_get", return_value=payload),
            mock.patch("v2c.core.downloader.get_installed_version", return_value="v26.9.9"),
        ):
            res = check_core_update("xray")
            self.assertEqual(res, {"installed": "v26.9.9", "latest": "v26.10.0", "has_update": True})
        with (
            mock.patch("v2c.core.downloader._resolve_latest_tag", side_effect=OSError("fallback")),
            mock.patch("v2c.core.downloader._http_get", return_value=payload),
            mock.patch("v2c.core.downloader.get_installed_version", return_value="v26.10.0"),
        ):
            self.assertFalse(check_core_update("xray")["has_update"])
        with (
            mock.patch("v2c.core.downloader._resolve_latest_tag", side_effect=OSError("fallback")),
            mock.patch("v2c.core.downloader._http_get", return_value=payload),
            mock.patch("v2c.core.downloader.get_installed_version", return_value="не установлен"),
        ):
            self.assertTrue(check_core_update("xray")["has_update"])

    def test_singbox_check_matrix_and_ipv6_bypass(self):
        sb = find_singbox_bin()
        if not sb:
            self.skipTest("sing-box binary not found")
        td = Path(self._tmp.name)
        bypass_v6 = {
            "mode": "tunnel",
            "exceptions": [
                {"action": "direct", "targets": "2001:db8::/32, ::1, 2606:4700:4700::1111"},
            ],
        }
        cases = [
            ("ipv4_only", "system", True, "warning", "1.1.1.1", "1.1.1.1"),
            ("prefer_ipv4", "mixed", False, "error", "8.8.8.8", "77.88.8.8"),
            ("enabled", "gvisor", False, "none", "https://dns.google/dns-query", "https://cloudflare-dns.com/dns-query"),
            ("enabled", "system", True, "warning", "https://1.1.1.1/dns-query", "77.88.8.8"),
        ]
        for i, (ipv6, stack, strict, logl, vpn_dns, dir_dns) in enumerate(cases):
            s = {
                **DEFAULT_SETTINGS,
                "ipv6_mode": ipv6,
                "tun_stack": stack,
                "strict_route": strict,
                "log_level": logl,
                "vpn_dns": vpn_dns,
                "direct_dns": dir_dns,
            }
            out = td / f"sb_m{i}.json"
            build_singbox_config(out_path=out, bypass_profile=bypass_v6, settings=s)
            res = subprocess.run([str(sb), "check", "-c", str(out)], capture_output=True, text=True)
            self.assertEqual(res.returncode, 0, msg=f"case {i} {s} failed:\n{res.stderr}\n{out.read_text()}")

    def test_xray_run_test_ipv6_and_log_none(self):
        xb = find_xray_bin()
        if not xb:
            self.skipTest("xray binary not found")
        td = Path(self._tmp.name)
        for i, (ipv6, logl) in enumerate([("ipv4_only", "warning"), ("enabled", "none")]):
            out = td / f"x_m{i}.json"
            build_xray_config(SAMPLE_SRV, out_path=out, settings={**DEFAULT_SETTINGS, "ipv6_mode": ipv6, "log_level": logl})
            res = subprocess.run([str(xb), "run", "-test", "-c", str(out)], capture_output=True, text=True)
            self.assertEqual(res.returncode, 0, msg=f"xray case {i} failed:\n{res.stderr}\n{res.stdout}")

    def test_dns_resolve_mode_and_sub_hosts(self):
        td = Path(self._tmp.name)
        tunnel_prof = {
            "mode": "tunnel",
            "exceptions": [{"action": "proxy", "targets": "blocked.example.org"}],
        }
        # Default dns_resolve_mode == "direct" -> dns.final == "direct-dns-1",
        # explicit proxy bypass rule STILL routes DNS to "remote-dns-1"
        sb_def = json.loads(
            build_singbox_config(
                td / "sb_dir.json",
                bypass_profile=tunnel_prof,
                sub_hosts=["Sub.Example.com", "sub.example.com", "1.2.3.4"],
            ).read_text()
        )
        self.assertEqual(sb_def["dns"]["final"], "direct-dns-1")
        self.assertIn({"domain_suffix": ["blocked.example.org"], "server": "remote-dns-1"}, sb_def["dns"]["rules"])
        self.assertIn({"domain": ["sub.example.com"], "server": "direct-dns-1"}, sb_def["dns"]["rules"])
        rr = sb_def["route"]["rules"]
        sub_idx = rr.index({"outbound": "direct", "domain": ["sub.example.com"]})
        hijack_idx = next(i for i, r in enumerate(rr) if r.get("action") == "hijack-dns")
        self.assertGreater(sub_idx, hijack_idx)

        # dns_resolve_mode == "tunnel" -> dns.final == "remote-dns-1"
        sb_tun = json.loads(
            build_singbox_config(
                td / "sb_tun.json",
                bypass_profile=tunnel_prof,
                settings={**DEFAULT_SETTINGS, "dns_resolve_mode": "tunnel"},
            ).read_text()
        )
        self.assertEqual(sb_tun["dns"]["final"], "remote-dns-1")

        sb = find_singbox_bin()
        if sb:
            res = subprocess.run([str(sb), "check", "-c", str(td / "sb_dir.json")], capture_output=True, text=True)
            self.assertEqual(res.returncode, 0, msg=res.stderr)


if __name__ == "__main__":
    unittest.main()
