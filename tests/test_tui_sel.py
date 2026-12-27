"""Unit tests for preserving server cursor selection across subscription updates."""
import tempfile
import unittest
from collections import deque
from pathlib import Path
from unittest import mock

from v2c.tui.app import V2CTui, acquire_tui_lock, release_tui_lock


def _make_ui(subs: list[dict], sel: int) -> V2CTui:
    ui = V2CTui.__new__(V2CTui)
    ui.subs = subs
    ui.sub_idx = 0
    ui.sel = sel
    ui.scroll = 0
    ui.events = deque(maxlen=10)
    ui.next_auto_update = 0.0
    ui._recompute_auto_update = mock.MagicMock()
    return ui


class TestTuiSelection(unittest.TestCase):
    def _run_update(self, ui: V2CTui, new_subs: list[dict], auto: bool):
        def _sync_worker(_label, fn, on_done):
            on_done(fn())

        ui._run_worker = _sync_worker
        with mock.patch("v2c.tui.app.update_subscription", return_value=(new_subs, 3, [])):
            ui._action_update(auto=auto)

    def test_update_preserves_selected_server_auto_and_manual(self):
        orig = [
            {
                "id": "sub1",
                "servers": [
                    {"remarks": "Header", "is_header": True},
                    {"remarks": "Server A", "is_header": False},
                    {"remarks": "Server B", "is_header": False},
                    {"remarks": "Server C", "is_header": False},
                ],
            }
        ]
        # Reordered list after update: Server B moved from index 2 to index 3
        updated = [
            {
                "id": "sub1",
                "servers": [
                    {"remarks": "Header", "is_header": True},
                    {"remarks": "Server C", "is_header": False},
                    {"remarks": "Server A", "is_header": False},
                    {"remarks": "Server B", "is_header": False},
                ],
            }
        ]
        for auto in (False, True):
            ui = _make_ui(orig, sel=2)  # Server B
            self._run_update(ui, updated, auto=auto)
            self.assertEqual(ui.sel, 3, f"auto={auto} should keep cursor on Server B")
            self.assertEqual(ui._servers()[ui.sel]["remarks"], "Server B")

    def test_update_falls_back_to_first_selectable_when_removed(self):
        orig = [
            {
                "id": "sub1",
                "servers": [
                    {"remarks": "Header", "is_header": True},
                    {"remarks": "Server A", "is_header": False},
                    {"remarks": "Server B", "is_header": False},
                ],
            }
        ]
        updated = [
            {
                "id": "sub1",
                "servers": [
                    {"remarks": "Header", "is_header": True},
                    {"remarks": "Server A", "is_header": False},
                    {"remarks": "Server C", "is_header": False},
                ],
            }
        ]
        for auto in (False, True):
            ui = _make_ui(orig, sel=2)  # Server B (will be removed)
            self._run_update(ui, updated, auto=auto)
            self.assertEqual(ui.sel, 1, f"auto={auto} should fall back to first selectable")
            self.assertEqual(ui._servers()[ui.sel]["remarks"], "Server A")

    def test_tui_lock_prevents_duplicate_and_releases(self):
        with tempfile.TemporaryDirectory() as td:
            lock_path = Path(td) / "v2c.lock"
            fh1 = acquire_tui_lock(lock_path)
            self.assertIsNotNone(fh1)
            try:
                fh2 = acquire_tui_lock(lock_path)
                self.assertIsNone(fh2)
            finally:
                release_tui_lock(fh1)
            fh3 = acquire_tui_lock(lock_path)
            self.assertIsNotNone(fh3)
            release_tui_lock(fh3)


if __name__ == "__main__":
    unittest.main()
