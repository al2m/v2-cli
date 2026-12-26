"""Unit tests for dynamic XKB layout normalization (v2c.tui.keymap)."""
import ctypes
import unittest

from v2c.tui.keymap import build_layout_map, normalize_key


def _has_xkbcommon() -> bool:
    try:
        ctypes.CDLL("libxkbcommon.so.0")
        return True
    except OSError:
        return False


class TestKeymap(unittest.TestCase):
    def test_build_layout_map_us_ru(self):
        if not _has_xkbcommon():
            self.skipTest("libxkbcommon.so.0 not available")
        lm = build_layout_map(["us", "ru"])
        self.assertTrue(lm)
        self.assertEqual(normalize_key("й", lm), "q")
        self.assertEqual(normalize_key("щ", lm), "o")
        self.assertEqual(normalize_key("ы", lm), "s")
        self.assertEqual(normalize_key("з", lm), "p")
        self.assertEqual(normalize_key("Й", lm), "Q")
        # ASCII letters remain untouched
        for ch in ("q", "o", "s", "p", "Q", "Enter"):
            self.assertEqual(normalize_key(ch, lm), ch)

    def test_single_layout_returns_empty_map(self):
        self.assertEqual(build_layout_map(["us"]), {})


if __name__ == "__main__":
    unittest.main()
