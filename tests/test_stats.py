"""Unit tests for v2c traffic stats DB helpers, Xray vars parser, and TrafficTracker."""
import tempfile
import unittest
from pathlib import Path

from v2c import db
from v2c.core.stats import (
    AppTrafficTracker,
    TrafficTracker,
    is_internal_core_process,
    normalize_app_name,
    parse_xray_vars,
)
from v2c.tui.stats_view import render_stats_view


class TestStats(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.db_path = Path(self._tmp.name) / "v2c.db"
        db.init_db(self.db_path)

    def tearDown(self):
        self._tmp.cleanup()

    def test_db_traffic_add_list_clear(self):
        db.add_traffic("k1", "Node A", "s1", 100, 500, db_path=self.db_path)
        db.add_traffic("k2", "Node B", "s1", 1000, 2000, db_path=self.db_path)
        db.add_traffic("k1", "Node A", "s1", 200, 300, db_path=self.db_path)
        db.add_traffic("k1", "Node A", "s1", -50, 0, db_path=self.db_path)

        rows = db.list_traffic_stats(limit=10, db_path=self.db_path)
        self.assertEqual(len(rows), 2)
        self.assertEqual(rows[0]["server_key"], "k2")
        self.assertEqual(rows[0]["up_bytes"], 1000)
        self.assertEqual(rows[0]["down_bytes"], 2000)
        self.assertEqual(rows[1]["server_key"], "k1")
        self.assertEqual(rows[1]["up_bytes"], 300)
        self.assertEqual(rows[1]["down_bytes"], 800)

        db.clear_traffic_stats(db_path=self.db_path)
        self.assertEqual(db.list_traffic_stats(db_path=self.db_path), [])

    def test_parse_xray_vars(self):
        valid = {"stats": {"outbound": {"proxy": {"uplink": 1234, "downlink": 5678}}}}
        self.assertEqual(parse_xray_vars(valid), (1234, 5678))
        only_down = {"stats": {"outbound": {"proxy": {"downlink": 42}}}}
        self.assertEqual(parse_xray_vars(only_down), (0, 42))
        self.assertIsNone(parse_xray_vars({}))
        self.assertIsNone(parse_xray_vars({"stats": {"outbound": {}}}))
        self.assertIsNone(parse_xray_vars({"stats": {"outbound": {"proxy": {}}}}))
        self.assertIsNone(parse_xray_vars({"stats": {"outbound": {"proxy": "bad"}}}))

    def test_traffic_tracker_deltas_speed_and_restart(self):
        tr = TrafficTracker()
        # Initial baseline sample -> no delta persisted, speed 0
        s0 = tr.poll("k1", "Node A", "s1", counters=(1000, 2000), db_path=self.db_path, now=10.0)
        self.assertEqual(s0, (0.0, 0.0))
        self.assertEqual(db.list_traffic_stats(db_path=self.db_path), [])

        # Positive delta over 2.0s
        s1 = tr.poll("k1", "Node A", "s1", counters=(1400, 3000), db_path=self.db_path, now=12.0)
        self.assertAlmostEqual(s1[0], 200.0)
        self.assertAlmostEqual(s1[1], 500.0)
        rows = db.list_traffic_stats(db_path=self.db_path)
        self.assertEqual((rows[0]["up_bytes"], rows[0]["down_bytes"]), (400, 1000))

        # Xray restart (counter dropped below previous) -> delta equals current counter
        s2 = tr.poll("k1", "Node A", "s1", counters=(100, 500), db_path=self.db_path, now=14.0)
        self.assertAlmostEqual(s2[0], 50.0)
        self.assertAlmostEqual(s2[1], 250.0)
        rows = db.list_traffic_stats(db_path=self.db_path)
        self.assertEqual((rows[0]["up_bytes"], rows[0]["down_bytes"]), (500, 1500))

        # Reset clears baseline cleanly
        tr.reset()
        s3 = tr.poll("k1", "Node A", "s1", counters=(200, 600), db_path=self.db_path, now=20.0)
        self.assertEqual(s3, (0.0, 0.0))
        rows = db.list_traffic_stats(db_path=self.db_path)
        self.assertEqual((rows[0]["up_bytes"], rows[0]["down_bytes"]), (500, 1500))

    def test_traffic_tracker_start_session(self):
        tr = TrafficTracker()
        tr.start_session("k-new", now=100.0)
        speed = tr.poll("k-new", "New Node", "s1", counters=(250, 750), db_path=self.db_path, now=102.5)
        self.assertAlmostEqual(speed[0], 100.0)
        self.assertAlmostEqual(speed[1], 300.0)
        rows = db.list_traffic_stats(db_path=self.db_path)
        self.assertEqual(len(rows), 1)
        self.assertEqual((rows[0]["up_bytes"], rows[0]["down_bytes"]), (250, 750))

    def test_db_app_traffic_add_list_clear(self):
        db.add_app_traffic("Firefox", 100, 900, db_path=self.db_path)
        db.add_app_traffic("Telegram", 50, 150, db_path=self.db_path)
        db.add_app_traffic("Firefox", 200, 300, db_path=self.db_path)
        db.add_app_traffic("Firefox", -10, 0, db_path=self.db_path)
        rows = db.list_app_traffic(limit=10, db_path=self.db_path)
        self.assertEqual(len(rows), 2)
        self.assertEqual((rows[0]["app_name"], rows[0]["up_bytes"], rows[0]["down_bytes"]), ("Firefox", 300, 1200))
        self.assertEqual((rows[1]["app_name"], rows[1]["up_bytes"], rows[1]["down_bytes"]), ("Telegram", 50, 150))
        db.clear_app_traffic(db_path=self.db_path)
        self.assertEqual(db.list_app_traffic(db_path=self.db_path), [])

    def test_normalize_app_name(self):
        self.assertEqual(normalize_app_name("/usr/lib/firefox/firefox"), "Firefox")
        self.assertEqual(normalize_app_name("", "Isolated Web Co"), "Firefox")
        self.assertEqual(normalize_app_name("/usr/bin/google-chrome"), "Chromium")
        self.assertEqual(normalize_app_name("/usr/bin/brave-browser"), "Brave")
        self.assertEqual(normalize_app_name("/opt/antigravity/language_server"), "Antigravity")
        self.assertEqual(normalize_app_name("/usr/bin/materialgram"), "Telegram")
        self.assertEqual(normalize_app_name("/usr/bin/steamwebhelper"), "Steam")
        self.assertEqual(normalize_app_name("/usr/bin/vesktop"), "Discord")
        self.assertEqual(normalize_app_name("/usr/bin/code"), "VS Code")
        self.assertEqual(normalize_app_name("/games/cs2"), "CS2")
        self.assertEqual(normalize_app_name("/games/factorio"), "Factorio")
        self.assertEqual(normalize_app_name("/usr/bin/curl.exe"), "curl")
        self.assertEqual(normalize_app_name("", "python3.14 (al2m)"), "python3.14")
        self.assertEqual(normalize_app_name("", "xray (al2m)"), "xray")
        self.assertEqual(normalize_app_name("", ""), "Другое")

    def test_app_traffic_tracker_skips_internal_core_processes(self):
        self.assertTrue(is_internal_core_process("", "xray (al2m)"))
        self.assertTrue(is_internal_core_process("/opt/bin/xray", ""))
        self.assertTrue(is_internal_core_process("", "sing-box (root)"))
        self.assertFalse(is_internal_core_process("", "python3.14 (al2m)"))

        tr = AppTrafficTracker()
        conns = [
            {"id": "x1", "upload": 5000, "download": 9000, "metadata": {"process": "xray (al2m)"}},
            {"id": "x2", "upload": 1000, "download": 2000, "metadata": {"processPath": "/some/path/xray"}},
            {"id": "s1", "upload": 100, "download": 200, "metadata": {"process": "sing-box (root)"}},
            {"id": "a1", "upload": 300, "download": 700, "metadata": {"process": "telegram-desktop (al2m)"}},
            {"id": "a2", "upload": 400, "download": 600, "metadata": {"processPath": "/usr/lib/firefox/firefox"}},
        ]
        deltas = tr.poll(conns, db_path=self.db_path)
        self.assertEqual(set(deltas.keys()), {"Telegram", "Firefox"})
        rows = {r["app_name"]: (r["up_bytes"], r["down_bytes"]) for r in db.list_app_traffic(db_path=self.db_path)}
        self.assertEqual(rows, {"Telegram": (300, 700), "Firefox": (400, 600)})

    def test_app_traffic_tracker_grouping_and_pruning(self):
        tr = AppTrafficTracker()
        conns1 = [
            {"id": "c1", "upload": 100, "download": 400, "metadata": {"processPath": "/usr/lib/firefox/firefox"}},
            {"id": "c2", "upload": 50, "download": 150, "metadata": {"process": "Web Content"}},
            {"id": "c3", "upload": 10, "download": 90, "metadata": {"processPath": "/usr/bin/telegram-desktop"}},
        ]
        d1 = tr.poll(conns1, db_path=self.db_path)
        self.assertEqual(d1["Firefox"], (150, 550))
        self.assertEqual(d1["Telegram"], (10, 90))
        # c2 closed, c1 grew, c3 unchanged, c4 opened with same id c2 reused
        conns2 = [
            {"id": "c1", "upload": 300, "download": 600, "metadata": {"processPath": "/usr/lib/firefox/firefox"}},
            {"id": "c3", "upload": 10, "download": 90, "metadata": {"processPath": "/usr/bin/telegram-desktop"}},
            {"id": "c2", "upload": 20, "download": 80, "metadata": {"processPath": "/usr/bin/vesktop"}},
        ]
        d2 = tr.poll(conns2, db_path=self.db_path)
        self.assertEqual(d2["Firefox"], (200, 200))
        self.assertEqual(d2["Discord"], (20, 80))
        self.assertNotIn("Telegram", d2)
        rows = {r["app_name"]: (r["up_bytes"], r["down_bytes"]) for r in db.list_app_traffic(db_path=self.db_path)}
        self.assertEqual(rows["Firefox"], (350, 750))
        self.assertEqual(rows["Telegram"], (10, 90))
        self.assertEqual(rows["Discord"], (20, 80))

    def test_render_stats_view_with_app_rows(self):
        class FakeWin:
            def __init__(self, h, w):
                self.h, self.w, self.lines = h, w, []
            def getmaxyx(self):
                return (self.h, self.w)
            def erase(self):
                self.lines.clear()
            def addstr(self, y, x, s, attr=0):
                self.lines.append((y, x, s))

        subs = [{"id": "s1", "name": "Main", "meta": {"upload": 1024, "download": 2048, "total": 8192}}]
        rows = [
            {"app_name": "Firefox", "up_bytes": 1024 * 1024, "down_bytes": 4 * 1024 * 1024},
            {"app_name": "Telegram", "up_bytes": 512 * 1024, "down_bytes": 1536 * 1024},
        ]
        win = FakeWin(24, 90)
        render_stats_view(win, 24, 90, subs, rows, (1024.0, 4096.0), {})
        text = "\n".join(s for _, _, s in win.lines)
        self.assertIn("Приложения", text)
        self.assertIn("Диаграмма", text)
        self.assertIn("Firefox", text)
        self.assertIn("Telegram", text)
        self.assertIn("■", text)
        self.assertIn("█", text)


if __name__ == "__main__":
    unittest.main()
