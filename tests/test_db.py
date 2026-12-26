"""Unit tests for v2c.db (SQLite3 storage, schema, HWID, cascade delete)."""
import tempfile
import unittest
from pathlib import Path

from v2c import db


class TestDB(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.db_path = Path(self._tmp.name) / "v2c.db"
        db.init_db(self.db_path, migrate=False)

    def tearDown(self):
        self._tmp.cleanup()

    def test_schema_init_and_defaults(self):
        with db.get_conn(self.db_path) as con:
            tables = {
                r[0]
                for r in con.execute(
                    "SELECT name FROM sqlite_master WHERE type='table'"
                ).fetchall()
            }
        for expected in ("kv", "subscriptions", "servers"):
            self.assertIn(expected, tables)

        self.assertEqual(db.get_kv("mode", db_path=self.db_path), "tun")
        self.assertEqual(db.get_kv("hwid_enabled", db_path=self.db_path), "1")
        self.assertTrue(bool(db.get_kv("hwid", db_path=self.db_path)))

    def test_kv_roundtrip(self):
        self.assertIsNone(db.get_kv("missing_key", db_path=self.db_path))
        self.assertEqual(
            db.get_kv("missing_key", default="fallback", db_path=self.db_path),
            "fallback",
        )
        db.set_kv("theme", "nord", db_path=self.db_path)
        self.assertEqual(db.get_kv("theme", db_path=self.db_path), "nord")
        db.set_kv("theme", "gruvbox", db_path=self.db_path)
        self.assertEqual(db.get_kv("theme", db_path=self.db_path), "gruvbox")

    def test_hwid_set_regen_toggle(self):
        initial = db.get_hwid_settings(db_path=self.db_path)
        self.assertTrue(initial["enabled"])
        self.assertTrue(bool(initial["hwid"]))

        db.set_hwid("  custom-hwid-123  ", db_path=self.db_path)
        self.assertEqual(
            db.get_hwid_settings(db_path=self.db_path)["hwid"],
            "custom-hwid-123",
        )

        new_hwid = db.regen_hwid(db_path=self.db_path)
        self.assertNotEqual(new_hwid, "custom-hwid-123")
        self.assertEqual(db.get_hwid_settings(db_path=self.db_path)["hwid"], new_hwid)

        state1 = db.toggle_hwid(db_path=self.db_path)
        self.assertFalse(state1)
        self.assertFalse(db.get_hwid_settings(db_path=self.db_path)["enabled"])

        state2 = db.toggle_hwid(db_path=self.db_path)
        self.assertTrue(state2)
        self.assertTrue(db.get_hwid_settings(db_path=self.db_path)["enabled"])

    def test_subscription_cascade_delete(self):
        with db.get_conn(self.db_path) as con:
            con.execute(
                "INSERT INTO subscriptions (id, name, url) VALUES (?, ?, ?)",
                ("sub-1", "Main", "https://example.com/sub"),
            )
            db.insert_servers(
                con,
                "sub-1",
                [
                    {"remarks": "Node A", "address": "1.2.3.4", "port": 443, "uuid": "u1"},
                    {"remarks": "Node B", "address": "5.6.7.8", "port": 443, "uuid": "u2"},
                ],
            )
            before = con.execute("SELECT COUNT(*) FROM servers WHERE sub_id='sub-1'").fetchone()[0]
            self.assertEqual(before, 2)
            con.execute("DELETE FROM subscriptions WHERE id='sub-1'")
            after = con.execute("SELECT COUNT(*) FROM servers WHERE sub_id='sub-1'").fetchone()[0]
            self.assertEqual(after, 0)

    def test_init_db_caches_and_recreates_when_deleted(self):
        resolved = self.db_path.resolve()
        self.assertIn(resolved, db._INIT_DONE)
        self.db_path.unlink()
        db.init_db(self.db_path)
        self.assertTrue(self.db_path.exists())
        self.assertEqual(db.get_kv("mode", db_path=self.db_path), "tun")


if __name__ == "__main__":
    unittest.main()
