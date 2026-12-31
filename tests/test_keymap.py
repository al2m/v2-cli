"""Unit tests for dynamic XKB layout normalization (v2c.tui.keymap)."""
import ctypes
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest import mock

from v2c.tui import keymap
from v2c.tui.keymap import (
    _parse_gnome_sources,
    _parse_kde_kxkbrc,
    _parse_setxkbmap_query,
    build_layout_map,
    detect_xkb_layouts,
    normalize_key,
)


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

    def test_parse_gnome_sources_strips_variant_and_dedups(self):
        raw = "[('xkb', 'us'), ('ibus', 'anthy'), ('xkb', 'ru+phonetic'), ('xkb', 'us+intl')]"
        self.assertEqual(_parse_gnome_sources(raw), ["us", "ru"])
        self.assertEqual(_parse_gnome_sources("[]"), [])

    def test_parse_kde_kxkbrc(self):
        cfg = "[Layout]\nDisplayNames=,\nLayoutList=us,ru,de\nUse=true\n"
        self.assertEqual(_parse_kde_kxkbrc(cfg), ["us", "ru", "de"])
        self.assertEqual(_parse_kde_kxkbrc("[Layout]\nUse=false\n"), [])

    def test_parse_setxkbmap_query(self):
        out = "rules:      evdev\nmodel:      pc105\nlayout:     us,ru\nvariant:    ,\n"
        self.assertEqual(_parse_setxkbmap_query(out), ["us", "ru"])
        self.assertEqual(_parse_setxkbmap_query("rules: evdev\n"), [])

    def test_detect_xkb_layouts_gnome_kde_setxkbmap_priority(self):
        with tempfile.TemporaryDirectory() as td:
            home = Path(td)
            kde_cfg = home / ".config/kxkbrc"
            kde_cfg.parent.mkdir(parents=True, exist_ok=True)
            kde_cfg.write_text("[Layout]\nLayoutList=us,de\n", encoding="utf-8")

            def _run_gnome(cmd, **kw):
                if cmd[0] == "gsettings":
                    return subprocess.CompletedProcess(cmd, 0, "[('xkb', 'us'), ('xkb', 'ru+typewriter')]\n", "")
                return subprocess.CompletedProcess(cmd, 1, "", "")

            with (
                mock.patch.dict("os.environ", {"XKB_DEFAULT_LAYOUT": "us"}, clear=False),
                mock.patch.object(keymap.Path, "home", return_value=home),
                mock.patch("subprocess.run", side_effect=_run_gnome),
            ):
                # Single env layout should NOT block multi-layout from GNOME.
                self.assertEqual(detect_xkb_layouts(), ["us", "ru"])

            def _run_kde_fallback(cmd, **kw):
                if cmd[0] == "gsettings":
                    raise FileNotFoundError
                return subprocess.CompletedProcess(cmd, 1, "", "")

            with (
                mock.patch.dict("os.environ", {}, clear=True),
                mock.patch.object(keymap.Path, "home", return_value=home),
                mock.patch("subprocess.run", side_effect=_run_kde_fallback),
            ):
                self.assertEqual(detect_xkb_layouts(), ["us", "de"])

            kde_cfg.unlink()

            def _run_setxkbmap(cmd, **kw):
                if cmd[0] == "setxkbmap":
                    return subprocess.CompletedProcess(cmd, 0, "rules: evdev\nlayout: us,fr\n", "")
                return subprocess.CompletedProcess(cmd, 1, "", "")

            with (
                mock.patch.dict("os.environ", {}, clear=True),
                mock.patch.object(keymap.Path, "home", return_value=home),
                mock.patch("subprocess.run", side_effect=_run_setxkbmap),
            ):
                self.assertEqual(detect_xkb_layouts(), ["us", "fr"])


if __name__ == "__main__":
    unittest.main()
