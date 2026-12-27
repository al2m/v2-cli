"""Unit tests for v2c.core.config_gen."""
import json
import tempfile
import unittest
from pathlib import Path

from v2c.core.config_gen import (
    build_outbound,
    build_singbox_config,
    build_xray_config,
)
from v2c.core.downloader import pick_singbox_asset, pick_xray_asset


class TestConfigGen(unittest.TestCase):
    def test_build_outbound_vless_grpc_reality(self):
        srv = {
            "protocol": "vless",
            "address": "vpn.example.com",
            "port": 443,
            "uuid": "11111111-2222-3333-4444-555555555555",
            "encryption": "none",
            "network": "grpc",
            "security": "reality",
            "sni": "cdn.example.org",
            "fp": "chrome",
            "pbk": "PUBKEY",
            "sid": "ab12",
            "service_name": "svc",
        }
        ob = build_outbound(srv)
        self.assertEqual(ob["protocol"], "vless")
        self.assertEqual(ob["streamSettings"]["network"], "grpc")
        self.assertEqual(ob["streamSettings"]["security"], "reality")
        self.assertEqual(ob["streamSettings"]["realitySettings"]["publicKey"], "PUBKEY")
        self.assertEqual(ob["streamSettings"]["grpcSettings"]["serviceName"], "svc")

    def test_build_outbound_vless_xhttp(self):
        srv = {
            "protocol": "vless",
            "address": "x.example.com",
            "port": 443,
            "uuid": "uuid-xhttp",
            "network": "xhttp",
            "security": "tls",
            "sni": "x.example.com",
            "path": "/split",
            "host": "cdn.x.com",
            "mode": "auto",
            "extra": json.dumps({"noSSEHeader": True}),
        }
        ob = build_outbound(srv)
        self.assertEqual(ob["streamSettings"]["network"], "xhttp")
        xhttp = ob["streamSettings"]["xhttpSettings"]
        self.assertEqual(xhttp["path"], "/split")
        self.assertEqual(xhttp["extra"]["noSSEHeader"], True)

    def test_build_outbound_trojan_ss_vmess(self):
        tr = build_outbound(
            {
                "protocol": "trojan",
                "address": "tr.example.com",
                "port": 443,
                "uuid": "trpass",
                "security": "tls",
                "sni": "tr.example.com",
            }
        )
        self.assertEqual(tr["protocol"], "trojan")
        self.assertEqual(tr["settings"]["servers"][0]["password"], "trpass")

        ss = build_outbound(
            {
                "protocol": "shadowsocks",
                "address": "ss.example.com",
                "port": 8388,
                "method": "aes-256-gcm",
                "uuid": "sspass",
            }
        )
        self.assertEqual(ss["protocol"], "shadowsocks")
        self.assertEqual(ss["settings"]["servers"][0]["method"], "aes-256-gcm")

        vm = build_outbound(
            {
                "protocol": "vmess",
                "address": "vm.example.com",
                "port": 443,
                "uuid": "vm-uuid",
                "encryption": "chacha20-poly1305",
                "network": "ws",
                "security": "tls",
            }
        )
        self.assertEqual(vm["protocol"], "vmess")
        self.assertEqual(vm["settings"]["vnext"][0]["users"][0]["id"], "vm-uuid")
        self.assertEqual(vm["settings"]["vnext"][0]["users"][0]["security"], "chacha20-poly1305")

    def test_build_singbox_config_resolves_symlinked_xray(self):
        with tempfile.TemporaryDirectory() as tmp:
            real_bin = Path(tmp) / "xray-real"
            real_bin.write_bytes(b"")
            link_bin = Path(tmp) / "xray-link"
            link_bin.symlink_to(real_bin)
            s_path = Path(tmp) / "singbox.json"
            build_singbox_config(out_path=s_path, xray_bin_path=str(link_bin))
            scfg = json.loads(s_path.read_text(encoding="utf-8"))
        paths = [
            p
            for rule in scfg["route"]["rules"]
            for p in rule.get("process_path", [])
        ]
        self.assertTrue(paths)
        self.assertTrue(all(p == str(real_bin.resolve()) for p in paths))

    def test_singbox_xray_direct_before_hijack_dns(self):
        with tempfile.TemporaryDirectory() as tmp:
            real_bin = Path(tmp) / "xray"
            real_bin.write_bytes(b"")
            canonical = str(real_bin.resolve())
            s_path = Path(tmp) / "singbox.json"
            build_singbox_config(out_path=s_path, xray_bin_path=str(real_bin))
            scfg = json.loads(s_path.read_text(encoding="utf-8"))
        rules = scfg["route"]["rules"]
        direct_idx = next(
            i for i, r in enumerate(rules)
            if r.get("outbound") == "direct" and r.get("process_path") == [canonical]
        )
        hijack_indices = [i for i, r in enumerate(rules) if r.get("action") == "hijack-dns"]
        self.assertTrue(hijack_indices)
        self.assertTrue(all(direct_idx < hi for hi in hijack_indices))
        self.assertFalse(
            any(r.get("action") == "hijack-dns" and canonical in r.get("process_path", []) for r in rules)
        )
        self.assertIn(
            {"action": "predefined", "rcode": "NOERROR", "query_type": [64, 65]},
            scfg["dns"].get("rules", []),
        )

    def test_singbox_no_bypass_has_lan_xray_name_and_direct_dns(self):
        with tempfile.TemporaryDirectory() as tmp:
            real_bin = Path(tmp) / "xray"
            real_bin.write_bytes(b"")
            canonical = str(real_bin.resolve())
            s_path = Path(tmp) / "singbox.json"
            build_singbox_config(
                out_path=s_path,
                xray_bin_path=str(real_bin),
                bypass_profile=None,
                server_host="edge.example.com",
            )
            scfg = json.loads(s_path.read_text(encoding="utf-8"))
        rr = scfg["route"]["rules"]
        dr = scfg["dns"]["rules"]
        self.assertIn({"outbound": "direct", "process_name": ["xray"]}, rr)
        self.assertIn(
            {"outbound": "direct", "ip_cidr": ["192.168.0.0/16", "10.0.0.0/8", "172.16.0.0/12"]},
            rr,
        )
        self.assertIn({"process_name": ["xray"], "server": "direct-dns-1"}, dr)
        self.assertIn({"process_path": [canonical], "server": "direct-dns-1"}, dr)
        self.assertIn({"domain": ["edge.example.com"], "server": "direct-dns-1"}, dr)
        # Ensure xray direct rules sit before hijack-dns, and LAN direct sits after hijack-dns
        hijack_idx = next(i for i, r in enumerate(rr) if r.get("action") == "hijack-dns")
        lan_idx = rr.index({"outbound": "direct", "ip_cidr": ["192.168.0.0/16", "10.0.0.0/8", "172.16.0.0/12"]})
        name_idx = rr.index({"outbound": "direct", "process_name": ["xray"]})
        self.assertGreater(lan_idx, hijack_idx)
        self.assertLess(name_idx, hijack_idx)
        # IP server_host should not emit domain rule
        with tempfile.TemporaryDirectory() as tmp:
            s_path = Path(tmp) / "singbox_ip.json"
            build_singbox_config(out_path=s_path, server_host="1.2.3.4")
            scfg_ip = json.loads(s_path.read_text(encoding="utf-8"))
        self.assertFalse(any("domain" in r for r in scfg_ip["dns"]["rules"]))
        self.assertEqual(scfg_ip["inbounds"][0].get("route_exclude_address"), ["1.2.3.4/32"])
        self.assertIn({"outbound": "direct", "ip_cidr": ["1.2.3.4/32"]}, scfg_ip["route"]["rules"])

    def test_server_ips_exclude_and_xray_hosts(self):
        srv = {
            "protocol": "vless",
            "address": "nl.example.com",
            "port": 443,
            "uuid": "u-1",
            "network": "tcp",
            "security": "tls",
        }
        ips = ["203.0.113.10", "2001:db8::10"]
        with tempfile.TemporaryDirectory() as tmp:
            x_path = Path(tmp) / "xray.json"
            s_path = Path(tmp) / "singbox.json"
            build_xray_config(srv, out_path=x_path, server_ips=ips)
            build_singbox_config(out_path=s_path, server_host="nl.example.com", server_ips=ips)
            xcfg = json.loads(x_path.read_text(encoding="utf-8"))
            scfg = json.loads(s_path.read_text(encoding="utf-8"))
        self.assertEqual(xcfg["dns"]["hosts"]["nl.example.com"], ips)
        expected_cidrs = ["203.0.113.10/32", "2001:db8::10/128"]
        self.assertEqual(scfg["inbounds"][0]["route_exclude_address"], expected_cidrs)
        rr = scfg["route"]["rules"]
        direct_ip_idx = rr.index({"outbound": "direct", "ip_cidr": expected_cidrs})
        hijack_idx = next(i for i, r in enumerate(rr) if r.get("action") == "hijack-dns")
        self.assertLess(direct_ip_idx, hijack_idx)

    def test_build_xray_and_singbox_configs(self):
        srv = {
            "protocol": "vless",
            "address": "vpn.example.com",
            "port": 443,
            "uuid": "u-1",
            "network": "tcp",
            "security": "tls",
        }
        with tempfile.TemporaryDirectory() as tmp:
            x_path = Path(tmp) / "xray.json"
            s_path = Path(tmp) / "singbox.json"
            ret_x = build_xray_config(srv, out_path=x_path)
            ret_s = build_singbox_config(out_path=s_path)
            self.assertEqual(ret_x, x_path)
            self.assertEqual(ret_s, s_path)
            self.assertTrue(x_path.is_file())
            self.assertTrue(s_path.is_file())
            xcfg = json.loads(x_path.read_text(encoding="utf-8"))
            scfg = json.loads(s_path.read_text(encoding="utf-8"))

        mixed = next(ib for ib in xcfg["inbounds"] if ib.get("tag") == "mixed-in")
        self.assertEqual(mixed["listen"], "127.0.0.1")
        self.assertEqual(mixed["port"], 10808)
        self.assertEqual(xcfg["policy"]["levels"]["0"]["connIdle"], 300)

        tun = next(ib for ib in scfg["inbounds"] if ib.get("interface_name") == "singbox_tun")
        self.assertEqual(tun["type"], "tun")
        socks = next(ob for ob in scfg["outbounds"] if ob.get("type") == "socks")
        self.assertEqual(socks["server"], "127.0.0.1")
        self.assertEqual(socks["server_port"], 10808)

    def test_downloader_asset_selection(self):
        x_assets = [
            {"name": "Xray-linux-64.zip"},
            {"name": "Xray-linux-arm64-v8a.zip"},
        ]
        self.assertEqual(pick_xray_asset(x_assets, "x86_64")["name"], "Xray-linux-64.zip")
        self.assertEqual(pick_xray_asset(x_assets, "aarch64")["name"], "Xray-linux-arm64-v8a.zip")

        s_assets = [
            {"name": "sing-box-1.14.0-linux-amd64-glibc.tar.gz"},
            {"name": "sing-box-1.14.0-linux-amd64.tar.gz"},
            {"name": "sing-box-1.14.0-linux-arm64.tar.gz"},
        ]
        self.assertEqual(pick_singbox_asset(s_assets, "x86_64")["name"], "sing-box-1.14.0-linux-amd64.tar.gz")
        self.assertEqual(pick_singbox_asset(s_assets, "arm64")["name"], "sing-box-1.14.0-linux-arm64.tar.gz")


if __name__ == "__main__":
    unittest.main()
