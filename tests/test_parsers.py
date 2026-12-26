"""Unit tests for v2c.subs.parsers."""
import base64
import json
import unittest
from urllib.parse import quote

from v2c.subs.parsers import (
    decode_profile_title,
    is_dummy_node,
    parse_sub_body,
    parse_uri,
    parse_userinfo,
)


def _b64(text: str) -> str:
    return base64.b64encode(text.encode("utf-8")).decode("ascii")


class TestParsers(unittest.TestCase):
    def test_vless_grpc_reality(self):
        uri = (
            "vless://11111111-2222-3333-4444-555555555555@vpn.example.com:443"
            "?type=grpc&security=reality&sni=cdn.example.org&fp=chrome"
            "&pbk=PUBKEY123&sid=a1b2&spx=%2F&serviceName=grpc.svc&authority=auth.ex&mode=gun"
            "#DE%20gRPC"
        )
        node = parse_uri(uri)
        self.assertIsNotNone(node)
        self.assertEqual(node["protocol"], "vless")
        self.assertEqual(node["uuid"], "11111111-2222-3333-4444-555555555555")
        self.assertEqual(node["address"], "vpn.example.com")
        self.assertEqual(node["port"], 443)
        self.assertEqual(node["network"], "grpc")
        self.assertEqual(node["security"], "reality")
        self.assertEqual(node["sni"], "cdn.example.org")
        self.assertEqual(node["pbk"], "PUBKEY123")
        self.assertEqual(node["sid"], "a1b2")
        self.assertEqual(node["service_name"], "grpc.svc")
        self.assertEqual(node["authority"], "auth.ex")
        self.assertEqual(node["remarks"], "DE gRPC")

    def test_vless_xhttp_with_extra_json(self):
        extra = json.dumps({"scMaxEachPostBytes": 1000000, "noSSEHeader": True})
        uri = (
            "vless://aaaa-bbbb@x.example.com:8443"
            f"?type=xhttp&security=tls&sni=x.example.com&path=%2Fapi&host=cdn.x.com"
            f"&mode=auto&extra={quote(extra)}#NL%20xhttp"
        )
        node = parse_uri(uri)
        self.assertIsNotNone(node)
        self.assertEqual(node["network"], "xhttp")
        self.assertEqual(node["security"], "tls")
        self.assertEqual(node["path"], "/api")
        self.assertEqual(node["host"], "cdn.x.com")
        self.assertEqual(node["mode"], "auto")
        self.assertIn("scMaxEachPostBytes", node["extra"])

    def test_trojan_uri(self):
        uri = "trojan://secretpass@tr.example.com:443?security=tls&sni=tr.example.com#FI%20Trojan"
        node = parse_uri(uri)
        self.assertIsNotNone(node)
        self.assertEqual(node["protocol"], "trojan")
        self.assertEqual(node["uuid"], "secretpass")
        self.assertEqual(node["address"], "tr.example.com")
        self.assertEqual(node["port"], 443)
        self.assertEqual(node["remarks"], "FI Trojan")

    def test_vmess_uri(self):
        payload = {
            "v": "2",
            "ps": "US VMess",
            "add": "vm.example.com",
            "port": "443",
            "id": "vmess-uuid-001",
            "net": "ws",
            "host": "ws.example.com",
            "path": "/ws",
            "tls": "tls",
            "sni": "vm.example.com",
        }
        node = parse_uri("vmess://" + _b64(json.dumps(payload)))
        self.assertIsNotNone(node)
        self.assertEqual(node["protocol"], "vmess")
        self.assertEqual(node["uuid"], "vmess-uuid-001")
        self.assertEqual(node["address"], "vm.example.com")
        self.assertEqual(node["port"], 443)
        self.assertEqual(node["network"], "ws")
        self.assertEqual(node["remarks"], "US VMess")

    def test_ss_uri(self):
        creds = _b64("aes-256-gcm:my-ss-pass")
        node = parse_uri(f"ss://{creds}@ss.example.com:8388#SS%20Node")
        self.assertIsNotNone(node)
        self.assertEqual(node["protocol"], "shadowsocks")
        self.assertEqual(node["method"], "aes-256-gcm")
        self.assertEqual(node["uuid"], "my-ss-pass")
        self.assertEqual(node["address"], "ss.example.com")
        self.assertEqual(node["port"], 8388)
        self.assertEqual(node["remarks"], "SS Node")

    def test_dummy_node_and_headers(self):
        self.assertTrue(is_dummy_node("hi", 1))
        self.assertTrue(is_dummy_node("info", 443))
        self.assertTrue(is_dummy_node("0.0.0.0", 443))
        self.assertTrue(is_dummy_node("127.0.0.1", 443))
        self.assertTrue(is_dummy_node("", 443))
        self.assertTrue(is_dummy_node("vpn.example.com", 70000))
        self.assertFalse(is_dummy_node("vpn.example.com", 443))
        self.assertFalse(is_dummy_node("188.72.112.1", 443))

        # Malformed port should be skipped instead of crashing parse_sub_body
        body = "\n".join([
            "vless://bad@host.example.com:notaport#Bad",
            "vless://good@vpn.example.com:443?type=tcp&security=tls#Good",
        ])
        parsed = parse_sub_body(body)
        self.assertEqual(len(parsed), 1)
        self.assertEqual(parsed[0]["remarks"], "Good")

        info = parse_userinfo("upload=100; download=250; total=1000; expire=1799999999")
        self.assertEqual(info["upload"], 100)
        self.assertEqual(info["download"], 250)
        self.assertEqual(info["total"], 1000)
        self.assertEqual(info["expire"], 1799999999)

        self.assertEqual(decode_profile_title("base64:" + _b64("Мой VPN")), "Мой VPN")
        self.assertEqual(decode_profile_title("Plain Title"), "Plain Title")


if __name__ == "__main__":
    unittest.main()
