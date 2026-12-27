"""Unit tests for Bypass / routing profiles & exceptions (DB, parser, rules, sing-box)."""
import json
import subprocess
import tempfile
import unittest
from pathlib import Path

from v2c import db
from v2c.core.bypass import build_singbox_bypass_rules, parse_apps, parse_targets
from v2c.core.config_gen import build_singbox_config
from v2c.paths import find_singbox_bin


class TestBypass(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.db_path = Path(self._tmp.name) / "v2c.db"
        db.init_db(self.db_path)

    def tearDown(self):
        self._tmp.cleanup()

    def test_db_crud_cascade_and_active_clear(self):
        pid = db.create_bypass_profile("Основной", "tunnel", db_path=self.db_path)
        eid = db.create_bypass_exception(
            pid, "Игры", "direct", "steam, /usr/bin/cs2", "*.ru, 192.168.0.0/16", db_path=self.db_path
        )
        db.set_active_bypass_profile_id(pid, db_path=self.db_path)
        active = db.get_active_bypass_profile(db_path=self.db_path)
        self.assertIsNotNone(active)
        self.assertEqual(active["name"], "Основной")
        self.assertEqual(len(active["exceptions"]), 1)
        self.assertEqual(active["exceptions"][0]["id"], eid)

        db.update_bypass_profile(pid, name="Работа", mode="direct", db_path=self.db_path)
        db.update_bypass_exception(eid, name="Чат", action="proxy", apps="telegram", targets="t.me", db_path=self.db_path)
        prof = db.get_bypass_profile(pid, db_path=self.db_path)
        self.assertEqual((prof["name"], prof["mode"]), ("Работа", "direct"))
        self.assertEqual((prof["exceptions"][0]["name"], prof["exceptions"][0]["action"]), ("Чат", "proxy"))

        # Delete profile -> cascades exceptions and clears active_bypass_profile_id
        db.delete_bypass_profile(pid, db_path=self.db_path)
        self.assertIsNone(db.get_active_bypass_profile_id(db_path=self.db_path))
        self.assertEqual([p["id"] for p in db.list_bypass_profiles(db_path=self.db_path) if p["id"] == pid], [])
        with db.get_conn(self.db_path) as con:
            cnt = con.execute("SELECT COUNT(*) FROM bypass_exceptions").fetchone()[0]
        self.assertEqual(cnt, 0)

    def test_default_bypass_profiles_seeded_idempotently(self):
        profs = db.list_bypass_profiles(db_path=self.db_path)
        self.assertEqual(
            [(p["name"], p["mode"], len(p["exceptions"])) for p in profs],
            [("allVPN", "tunnel", 0), ("allDIRECT", "direct", 0)],
        )
        active = db.get_active_bypass_profile(db_path=self.db_path)
        self.assertIsNotNone(active)
        self.assertEqual(active["name"], "allVPN")
        # Force re-init bypassing _INIT_DONE cache -> no duplicates, custom edits preserved
        db.update_bypass_profile(profs[0]["id"], name="CustomVPN", db_path=self.db_path)
        db._INIT_DONE.discard(self.db_path.resolve())
        db.init_db(self.db_path)
        profs2 = db.list_bypass_profiles(db_path=self.db_path)
        self.assertEqual([(p["name"], p["mode"]) for p in profs2], [("CustomVPN", "tunnel"), ("allDIRECT", "direct")])

    def test_parse_apps_and_targets(self):
        names, paths = parse_apps("steam, /usr/bin/cs2; qbittorrent\nsteam\n/usr/bin/cs2")
        self.assertEqual(names, ["steam", "qbittorrent"])
        self.assertEqual(paths, ["/usr/bin/cs2"])

        sfx, exact, cidrs = parse_targets(
            "*.ru, *.su, *.рф, *.vk.com, full:auth.example.com, "
            "https://sub.yandex.ru:8443/path?a=1, .org, 192.168.0.0/16, 10.0.0.1, "
            "999.999.999.999, ***, bad!tok, foo..bar"
        )
        self.assertEqual(sfx, [".ru", ".su", ".xn--p1ai", "vk.com", "sub.yandex.ru", ".org"])
        self.assertEqual(exact, ["auth.example.com"])
        self.assertEqual(cidrs, ["192.168.0.0/16", "10.0.0.1/32"])

    def test_or_rule_separation_and_dns_rules(self):
        prof_tunnel = {
            "mode": "tunnel",
            "exceptions": [
                {
                    "action": "direct",
                    "apps": "steam, /usr/bin/cs2",
                    "targets": "*.ru, full:api.example.com, 192.168.0.0/16",
                }
            ],
        }
        rr, dr, rfin, dfin = build_singbox_bypass_rules(prof_tunnel)
        self.assertEqual((rfin, dfin), ("proxy", "remote-dns-1"))
        self.assertEqual(len(rr), 5)  # strictly separate OR rules!
        for rule in rr:
            keys = set(rule.keys()) - {"outbound"}
            self.assertEqual(len(keys), 1)
            self.assertEqual(rule["outbound"], "direct")
        self.assertEqual(len(dr), 4)
        self.assertTrue(all(r["server"] == "direct-dns-1" for r in dr))

        prof_direct = {
            "mode": "direct",
            "exceptions": [
                {
                    "action": "proxy",
                    "apps": "firefox",
                    "targets": "discord.com, full:a.b.com, 1.1.1.1",
                }
            ],
        }
        rr2, dr2, rfin2, dfin2 = build_singbox_bypass_rules(prof_direct)
        self.assertEqual((rfin2, dfin2), ("direct", "direct-dns-1"))
        self.assertEqual(len(rr2), 4)
        self.assertTrue(all(r["outbound"] == "proxy" for r in rr2))
        self.assertEqual(len(dr2), 3)
        self.assertTrue(all(r["server"] == "remote-dns-1" for r in dr2))

    def test_dns_rule_priority_matches_route_rules(self):
        # Tunnel mode: proxy exception #1 (sub.blocked.ru) MUST precede direct exception #2 (*.ru)
        prof_tunnel = {
            "mode": "tunnel",
            "exceptions": [
                {"action": "proxy", "targets": "sub.blocked.ru"},
                {"action": "direct", "targets": "*.ru"},
            ],
        }
        _, dr, _, _ = build_singbox_bypass_rules(prof_tunnel)
        self.assertEqual(
            dr,
            [
                {"domain_suffix": ["sub.blocked.ru"], "server": "remote-dns-1"},
                {"domain_suffix": [".ru"], "server": "direct-dns-1"},
            ],
        )

        # Direct mode: direct exception #1 (local.dev) MUST precede proxy exception #2 (*.dev)
        prof_direct = {
            "mode": "direct",
            "exceptions": [
                {"action": "direct", "targets": "local.dev"},
                {"action": "proxy", "targets": "*.dev"},
            ],
        }
        _, dr2, _, _ = build_singbox_bypass_rules(prof_direct)
        self.assertEqual(
            dr2,
            [
                {"domain_suffix": ["local.dev"], "server": "direct-dns-1"},
                {"domain_suffix": [".dev"], "server": "remote-dns-1"},
            ],
        )

    def test_singbox_check_all_modes(self):
        sb = find_singbox_bin()
        if not sb:
            self.skipTest("sing-box binary not found")
        cases = [
            None,
            {
                "mode": "tunnel",
                "exceptions": [{"action": "direct", "apps": "steam, /usr/bin/cs2", "targets": "*.ru, *.рф, full:a.b, 192.168.0.0/16"}],
            },
            {
                "mode": "direct",
                "exceptions": [{"action": "proxy", "apps": "firefox", "targets": "*.vk.com, full:x.y.z, 10.0.0.0/8"}],
            },
        ]
        with tempfile.TemporaryDirectory() as td:
            for i, prof in enumerate(cases):
                out = Path(td) / f"sb_{i}.json"
                build_singbox_config(out_path=out, bypass_profile=prof)
                res = subprocess.run([str(sb), "check", "-c", str(out)], capture_output=True, text=True)
                self.assertEqual(res.returncode, 0, msg=f"case {i} failed: {res.stderr}\n{out.read_text()}")


if __name__ == "__main__":
    unittest.main()
