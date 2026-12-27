"""Curses TUI for v2-cli (v2c)."""
import concurrent.futures
import curses
import fcntl
import os
import signal
import socket
import sys
import termios
import threading
import time
from collections import deque
from pathlib import Path

from .. import __version__, db
from ..core import engine
from ..paths import LOCK_FILE, get_self_binary_path
from ..core.downloader import check_core_update
from ..core.settings import get_settings
from ..core.updater import check_app_update, download_and_install_update, get_app_version, is_prod_build
from ..core.stats import (
    AppTrafficTracker,
    TrafficTracker,
    fetch_singbox_connections,
    fetch_xray_counters,
)
from ..subs import (
    add_subscription,
    delete_subscription,
    get_active_sub_id,
    list_subscriptions,
    set_active_sub_id,
    update_subscription,
)
from .bypass_view import BypassState, render_bypass_view
from .keymap import build_layout_map, normalize_key
from .settings_view import SettingsState, render_settings_view
from .stats_view import render_stats_view
from .widgets import (
    SPINNER,
    clip_text,
    disp_width,
    draw_box,
    first_selectable,
    fmt_bytes,
    fmt_date,
    is_selectable,
    move_sel,
    read_clipboard,
    safe_add,
)

AUTO_UPDATE_SEC = 3600
AUTO_UPDATE_RETRY_SEC = 300


class V2CTui:
    def __init__(self, stdscr):
        self.scr = stdscr
        self.running = True
        self.subs: list[dict] = []
        self.sub_idx = 0
        self.sel = 0
        self.scroll = 0
        self.status: dict = {}
        self.events: deque[str] = deque(maxlen=60)
        self.pings: dict[tuple[str, int], int | None] = {}
        self.confirm_del = False
        self.busy = False
        self.busy_label = ""
        self.spin_idx = 0
        self.last_status_ts = 0.0
        self.next_auto_update = 0.0
        self.view_mode = "main"
        self.confirm_clear_stats = False
        self._force_clear = False
        self.tracker = TrafficTracker()
        self.app_tracker = AppTrafficTracker()
        self.connected_info: tuple[str, str, str] | None = None
        self.live_speed: tuple[float, float] = (0.0, 0.0)
        self.last_stats_ts = 0.0
        self._stats_polling = False
        self.stats_rows: list[dict] = []
        self.app_rows: list[dict] = []
        self.bypass = BypassState()
        self.active_bypass_name = ""
        self._bypass_dirty = False
        self.settings_state = SettingsState()
        self.cfg_settings = get_settings()
        self._settings_dirty = False
        self.is_prod = is_prod_build()
        self.restart_requested = False
        self._pending_update: dict | None = None
        self.layout_map = build_layout_map()
        self._lock = threading.Lock()
        self._pending: list[tuple[str, object]] = []
        self._init_colors()
        self._load_data()
        self._refresh_status()
        self._recompute_auto_update()
        self.log("Запуск v2c")

    def _recompute_auto_update(self):
        hours = int(self.cfg_settings.get("auto_update_hours") or 0)
        if hours <= 0:
            self.next_auto_update = float("inf")
            return
        interval = hours * 3600
        if not self.subs:
            self.next_auto_update = time.time() + interval
            return
        oldest = min(int((s.get("meta") or {}).get("updated_at") or 0) for s in self.subs)
        due = oldest + interval
        self.next_auto_update = due if due > time.time() else time.time()

    def _init_colors(self):
        curses.start_color()
        curses.use_default_colors()
        self.c_bar = curses.A_BOLD
        self.c_hint = curses.A_DIM
        self.c_ok = curses.A_BOLD
        self.c_err = curses.A_BOLD
        self.c_warn = curses.A_BOLD
        self.c_mag = curses.A_BOLD
        self.c_blu = curses.A_BOLD
        self.c_dim = curses.A_DIM
        self.c_sel = curses.A_REVERSE | curses.A_BOLD
        self.c_hdr = curses.A_BOLD
        self.c_box = 0
        try:
            curses.init_pair(1, curses.COLOR_GREEN, -1)
            curses.init_pair(2, curses.COLOR_RED, -1)
            curses.init_pair(3, curses.COLOR_YELLOW, -1)
            curses.init_pair(4, curses.COLOR_CYAN, -1)
            curses.init_pair(5, curses.COLOR_MAGENTA, -1)
            curses.init_pair(6, curses.COLOR_BLUE, -1)
            self.c_ok = curses.color_pair(1) | curses.A_BOLD
            self.c_err = curses.color_pair(2) | curses.A_BOLD
            self.c_warn = curses.color_pair(3) | curses.A_BOLD
            self.c_hdr = curses.color_pair(4) | curses.A_BOLD
            self.c_mag = curses.color_pair(5) | curses.A_BOLD
            self.c_blu = curses.color_pair(6) | curses.A_BOLD
        except curses.error:
            pass

    def log(self, msg: str):
        ts = time.strftime("%H:%M:%S")
        self.events.appendleft(f"[{ts}] {msg}")

    def _post(self, kind: str, payload):
        with self._lock:
            self._pending.append((kind, payload))

    def _active_sub(self) -> dict | None:
        if not self.subs:
            return None
        self.sub_idx = max(0, min(self.sub_idx, len(self.subs) - 1))
        return self.subs[self.sub_idx]

    def _servers(self) -> list[dict]:
        sub = self._active_sub()
        return (sub.get("servers") or []) if sub else []


    def _save_last_server(self):
        srvs = self._servers()
        if srvs and 0 <= self.sel < len(srvs) and is_selectable(srvs[self.sel]):
            rem = str(srvs[self.sel].get("remarks") or "")
            if rem:
                db.set_kv("last_server_remarks", rem)

    def _restore_sel(self, preferred_rem: str = ""):
        srvs = self._servers()
        self.sel = first_selectable(srvs) if srvs else 0
        target = preferred_rem or db.get_kv("last_server_remarks", "") or db.get_kv("active_remarks", "") or ""
        if target:
            for i, srv in enumerate(srvs):
                if is_selectable(srv) and (srv.get("remarks") or "") == target:
                    self.sel = i
                    break

    def _load_data(self):
        self.subs = list_subscriptions()
        aid = get_active_sub_id()
        self.sub_idx = 0
        for i, s in enumerate(self.subs):
            if s["id"] == aid:
                self.sub_idx = i
                break
        self._restore_sel()
        self.scroll = 0

    def _colors(self) -> dict:
        return {
            "bar": self.c_bar,
            "hint": self.c_hint,
            "ok": self.c_ok,
            "err": self.c_err,
            "warn": self.c_warn,
            "dim": self.c_dim,
            "sel": self.c_sel,
            "hdr": self.c_hdr,
            "box": self.c_box,
            "slices": [self.c_ok, self.c_hdr, self.c_warn, self.c_mag, self.c_blu, self.c_err],
        }

    def _server_info_for(self, srv: dict, sub: dict | None) -> tuple[str, str, str]:
        rem = (srv.get("remarks") or srv.get("address") or "").strip()
        addr = srv.get("address") or ""
        port = int(srv.get("port") or 0)
        sid = str((sub or {}).get("id") or "")
        return (f"{sid}:{addr}:{port}:{rem}", rem, sid)

    def _active_server_info(self) -> tuple[str, str, str]:
        if self.connected_info is not None:
            return self.connected_info
        rem = (self.status.get("active_remarks") or "").strip()
        if not rem:
            return ("", "", "")
        saved_key = db.get_kv("connected_server_key", "") or ""
        saved_sid = db.get_kv("connected_sub_id", "") or ""
        if saved_key and saved_key.endswith(f":{rem}"):
            return (saved_key, rem, saved_sid)
        for sub in self.subs:
            for srv in sub.get("servers") or []:
                if is_selectable(srv) and (srv.get("remarks") or "").strip() == rem:
                    return self._server_info_for(srv, sub)
        return (f":{rem}", rem, "")

    def _poll_traffic(self, force: bool = False):
        has_xray = bool(self.status.get("xray_pid"))
        has_sb = bool(self.status.get("singbox_pid"))
        if not has_xray and not has_sb:
            self.live_speed = (0.0, 0.0)
            return
        if self._stats_polling or (self.busy and not force):
            return
        now = time.time()
        if not force and now - self.last_stats_ts < 2.5:
            return
        info = self._active_server_info()
        if has_xray and not info[0] and not has_sb:
            return
        self.last_stats_ts = now
        self._stats_polling = True

        def _fetch():
            counters = None
            conns = None
            try:
                if has_xray and info[0]:
                    counters = fetch_xray_counters(timeout=0.25)
                if has_sb:
                    conns = fetch_singbox_connections(timeout=0.25)
            finally:
                self._post("stats_poll", (info, counters, conns))

        threading.Thread(target=_fetch, daemon=True).start()

    def _refresh_status(self):
        self.status = engine.get_status()
        prof = db.get_active_bypass_profile()
        self.active_bypass_name = ((prof.get("name") or "Без имени") if prof else "")
        self.last_status_ts = time.time()
        if not self.status.get("xray_pid"):
            self.connected_info = None

    def _action_apply_bypass(self):
        prof = db.get_active_bypass_profile()
        self.active_bypass_name = ((prof.get("name") or "Без имени") if prof else "")
        if not (self.status.get("xray_pid") and self.status.get("singbox_pid")):
            return
        if self.busy:
            self._bypass_dirty = True
            return
        if not self._ensure_sudo():
            return

        def _done(reloaded: bool):
            if reloaded:
                self.app_tracker.reset()
            self._refresh_status()
            if reloaded:
                self.log(f"Байпасс применён: {self.active_bypass_name or 'выкл'}")

        self._run_worker("Применение байпасса", engine.apply_bypass, _done)

    def _action_apply_settings(self):
        self.cfg_settings = get_settings()
        self._recompute_auto_update()
        if not (self.status.get("xray_pid") and self.status.get("singbox_pid")):
            return
        if self.busy:
            self._settings_dirty = True
            return
        if not self._ensure_sudo():
            return

        def _done(reloaded: bool):
            if reloaded:
                self.app_tracker.reset()
                key = self._active_server_info()[0]
                if key:
                    self.tracker.start_session(key)
            self._refresh_status()
            if reloaded:
                self.log("Настройки применены")

        self._run_worker("Применение настроек", engine.apply_settings, _done)

    def _run_worker(self, label: str, fn, on_done):
        if self.busy:
            self.log("Занят, подождите…")
            return
        self.busy = True
        self.busy_label = label

        def _target():
            try:
                res = fn()
                self._post("ok", (on_done, res))
            except Exception as exc:
                self._post("err", (label, str(exc)))

        threading.Thread(target=_target, daemon=True).start()

    def _drain_pending(self):
        with self._lock:
            items = self._pending[:]
            self._pending.clear()
        for kind, payload in items:
            if kind == "startup_core_update":
                core, info = payload
                self.settings_state.apply_core_event((core, "available", info["latest"], info["installed"]))
                lbl = "Xray" if core == "xray" else "sing-box"
                self.log(f"Доступно обновление {lbl}: {info['installed']} → {info['latest']} ([s] Настройки)")
                continue
            if kind == "app_update_avail":
                self._pending_update = payload
                continue
            if kind == "settings_core":
                self.settings_state.apply_core_event(payload)
                core, state, latest, _ = payload
                if state == "updated":
                    self.log(f"Обновлено {core}: {latest}")
                elif state == "error":
                    self.log(f"Ошибка обновления {core}")
                continue
            if kind == "stats_poll":
                self._stats_polling = False
                info, counters, conns = payload
                key, rem, sid = info
                if key and counters is not None:
                    self.live_speed = self.tracker.poll(key, rem, sid, counters=counters)
                if conns is not None:
                    self.app_tracker.poll(conns)
                if self.view_mode == "stats":
                    self.stats_rows = db.list_traffic_stats(limit=50)
                    self.app_rows = db.list_app_traffic(limit=50)
                continue
            self.busy = False
            self.busy_label = ""
            if kind == "ok":
                cb, res = payload
                cb(res)
            else:
                label, err = payload
                self.log(f"Ошибка ({label}): {err}")
        if not self.busy and self._bypass_dirty:
            self._bypass_dirty = False
            self._action_apply_bypass()
        elif not self.busy and self._settings_dirty:
            self._settings_dirty = False
            self._action_apply_settings()
        if self._pending_update and self.view_mode == "main" and not self.busy:
            info = self._pending_update
            self._pending_update = None
            self._modal_app_update(info)

    def _switch_sub(self, delta: int):
        if not self.subs:
            return
        self.confirm_del = False
        self.sub_idx = (self.sub_idx + delta) % len(self.subs)
        sub = self.subs[self.sub_idx]
        set_active_sub_id(sub["id"])
        srvs = self._servers()
        self.sel = first_selectable(srvs) if srvs else 0
        self.scroll = 0
        self.log(f"Подписка: {sub.get('name') or sub['id']}")

    def _action_connect(self):
        srvs = self._servers()
        if not srvs or not (0 <= self.sel < len(srvs)) or not is_selectable(srvs[self.sel]):
            return
        srv = srvs[self.sel]
        is_up = bool(self.status.get("xray_pid") or self.status.get("singbox_pid"))
        active_rem = self.status.get("active_remarks") or ""
        if is_up and active_rem and (srv.get("remarks") or "") == active_rem:
            self._action_disconnect()
            return
        if engine.needs_singbox_restart(srv) and not self._ensure_sudo():
            return
        sub = self._active_sub()
        new_info = self._server_info_for(srv, sub)
        prev_info = self._active_server_info() if self.status.get("xray_pid") else None
        label = srv.get("remarks") or srv.get("address")

        def _work():
            counters = fetch_xray_counters(timeout=0.25) if (prev_info and prev_info[0]) else None
            conns = fetch_singbox_connections(timeout=0.25) if self.status.get("singbox_pid") else None
            if counters is not None or conns is not None:
                self._post("stats_poll", (prev_info or ("", "", ""), counters, conns))
            engine.connect(srv)

        def _done(_):
            self.connected_info = new_info
            db.set_kv("connected_server_key", new_info[0])
            db.set_kv("connected_sub_id", new_info[2])
            if new_info[1]:
                db.set_kv("last_server_remarks", new_info[1])
            self.tracker.start_session(new_info[0])
            self.live_speed = (0.0, 0.0)
            self.last_stats_ts = time.time()
            self._refresh_status()
            self.log(f"Подключено: {label}")

        self._run_worker(f"Подкл {label}", _work, _done)

    def _action_toggle_vpn(self):
        if self.status.get("xray_pid") or self.status.get("singbox_pid"):
            self._action_disconnect()
            return
        srvs = self._servers()
        if not srvs:
            self.log("Нет доступных серверов")
            return
        if not (0 <= self.sel < len(srvs)) or not is_selectable(srvs[self.sel]):
            self.sel = first_selectable(srvs)
        self._action_connect()

    def _action_disconnect(self):
        if (self.status.get("singbox_pid") or self.status.get("external")) and not self._ensure_sudo():
            return
        prev_info = self._active_server_info() if self.status.get("xray_pid") else None
        had_sb = bool(self.status.get("singbox_pid"))

        def _work():
            counters = fetch_xray_counters(timeout=0.25) if (prev_info and prev_info[0]) else None
            conns = fetch_singbox_connections(timeout=0.25) if had_sb else None
            if counters is not None or conns is not None:
                self._post("stats_poll", (prev_info or ("", "", ""), counters, conns))
            engine.disconnect()

        def _done(_):
            self.connected_info = None
            db.set_kv("connected_server_key", "")
            db.set_kv("connected_sub_id", "")
            self.tracker.reset()
            self.app_tracker.reset()
            self.live_speed = (0.0, 0.0)
            self.last_stats_ts = 0.0
            self._refresh_status()
            self.log("Отключено")

        self._run_worker("Отключение", _work, _done)

    def _action_update(self, auto: bool = False):
        sub = self._active_sub()
        sid = sub["id"] if sub else None
        if auto:
            sid = None

        def _done(res):
            subs, cnt, errs = res
            cur_srvs = self._servers()
            cur_rem = ""
            if cur_srvs and 0 <= self.sel < len(cur_srvs) and is_selectable(cur_srvs[self.sel]):
                cur_rem = cur_srvs[self.sel].get("remarks") or ""
            self.subs = subs
            self._restore_sel(cur_rem)
            if errs:
                self.next_auto_update = time.time() + AUTO_UPDATE_RETRY_SEC
                self.log(f"Обновлено ({cnt} серв.), ошибки: {errs[0]}")
            else:
                self._recompute_auto_update()
                self.log(f"Обновлено: {cnt} серв.")

        lbl = "Автообновление" if auto else "Обновление"
        self._run_worker(lbl, lambda: update_subscription(sid), _done)

    def _action_ping(self):
        srvs = [s for s in self._servers() if is_selectable(s)]
        if not srvs:
            self.log("Нет серверов для пинга")
            return
        targets = sorted({(str(s.get("address") or ""), int(s.get("port") or 0)) for s in srvs if s.get("address") and int(s.get("port") or 0) > 0})
        if not targets:
            return

        def _probe(hp: tuple[str, int]) -> tuple[tuple[str, int], int | None]:
            host, port = hp
            t0 = time.monotonic()
            try:
                with socket.create_connection((host, port), timeout=2.5):
                    return hp, int((time.monotonic() - t0) * 1000)
            except OSError:
                return hp, None

        def _run():
            out: dict[tuple[str, int], int | None] = {}
            with concurrent.futures.ThreadPoolExecutor(max_workers=min(16, len(targets))) as ex:
                for hp, ms in ex.map(_probe, targets):
                    out[hp] = ms
            return out

        def _done(res: dict[tuple[str, int], int | None]):
            self.pings.update(res)
            ok = sum(1 for v in res.values() if v is not None)
            self.log(f"Пинг: {ok}/{len(res)} доступно")

        self._run_worker(f"Пинг ({len(targets)})", _run, _done)


    def _action_add_url(self, url: str):
        clean = (url or "").strip()
        if not clean:
            self.log("URL пустой")
            return

        def _done(res):
            sub, cnt = res
            self._load_data()
            self.log(f"Добавлена '{sub.get('name')}' ({cnt} серв.)")

        self._run_worker("Добавление подписки", lambda: add_subscription(clean), _done)

    def _action_delete(self):
        sub = self._active_sub()
        if not sub:
            return
        if not self.confirm_del:
            self.confirm_del = True
            self.log(f"Удалить '{sub.get('name')}'? [x] да, любая др. отмена")
            return
        self.confirm_del = False
        name = sub.get("name") or sub["id"]
        delete_subscription(sub["id"])
        self._load_data()
        self.log(f"Удалена подписка: {name}")

    def _ensure_sudo(self) -> bool:
        if engine.has_sudo_access():
            return True
        if self._modal_sudo_password():
            return True
        self.log("Отменено: нужны права sudo")
        return False

    def _modal_sudo_password(self) -> bool:
        buf = ""
        err_msg = ""
        self.scr.timeout(-1)
        try:
            curses.curs_set(1)
        except curses.error:
            pass
        try:
            while True:
                h, w = self.scr.getmaxyx()
                bw = max(34, min(w - 6, 62))
                bh = 6 if err_msg else 5
                by, bx = max(1, (h - bh) // 2), max(1, (w - bw) // 2)
                self._render()
                draw_box(self.scr, by, bx, bh, bw, "Права администратора (sudo)", self.c_hdr, self.c_hdr)
                safe_add(self.scr, by + 1, bx + 2, "Введите пароль sudo (Enter — подтвердить, Esc — отмена):", self.c_dim, bw - 4)
                safe_add(self.scr, by + 2, bx + 2, " " * (bw - 4), 0, bw - 4)
                max_in = max(4, bw - 6)
                masked = "*" * min(len(buf), max_in)
                safe_add(self.scr, by + 2, bx + 2, masked, curses.A_BOLD, bw - 4)
                if err_msg:
                    safe_add(self.scr, by + 3, bx + 2, " " * (bw - 4), 0, bw - 4)
                    safe_add(self.scr, by + 3, bx + 2, err_msg, self.c_err, bw - 4)
                    safe_add(self.scr, by + 4, bx + 2, " " * (bw - 4), 0, bw - 4)
                else:
                    safe_add(self.scr, by + 3, bx + 2, " " * (bw - 4), 0, bw - 4)
                try:
                    self.scr.move(by + 2, min(bx + bw - 3, bx + 2 + len(masked)))
                except curses.error:
                    pass
                self.scr.refresh()
                try:
                    ch = self.scr.get_wch()
                except KeyboardInterrupt:
                    buf = ""
                    return False
                except curses.error:
                    continue
                if ch == curses.KEY_RESIZE:
                    self._force_clear = True
                    continue
                if ch in ("\x1b", "\x03"):
                    buf = ""
                    return False
                if ch in ("\n", "\r", curses.KEY_ENTER):
                    pw = buf
                    buf = ""
                    if not pw:
                        err_msg = "Введите пароль"
                        continue
                    ok, msg = engine.validate_sudo_password_detail(pw)
                    if ok:
                        return True
                    err_msg = msg or "Неверный пароль, попробуйте ещё раз"
                    continue
                if ch in (curses.KEY_BACKSPACE, "\b", "\x7f"):
                    buf = buf[:-1]
                    continue
                if isinstance(ch, str) and ch.isprintable():
                    buf += ch
        finally:
            buf = ""
            try:
                curses.curs_set(0)
            except curses.error:
                pass
            self.scr.timeout(150)
            self._force_clear = True

    def _modal_add(self):
        buf = ""
        self.scr.timeout(-1)
        try:
            curses.curs_set(1)
        except curses.error:
            pass
        try:
            while True:
                h, w = self.scr.getmaxyx()
                bw = max(30, min(w - 6, 72))
                bh = 5
                by, bx = max(1, (h - bh) // 2), max(1, (w - bw) // 2)
                self._render()
                draw_box(self.scr, by, bx, bh, bw, "Добавить подписку (Ctrl+V вставка)", self.c_hdr, self.c_hdr)
                safe_add(self.scr, by + 1, bx + 2, "URL подписки (Enter — добавить, Esc — отмена):", self.c_dim, bw - 4)
                safe_add(self.scr, by + 2, bx + 2, " " * (bw - 4), 0, bw - 4)
                max_in = max(4, bw - 6)
                view = buf
                while disp_width(view) > max_in and len(view) > 1:
                    view = view[1:]
                safe_add(self.scr, by + 2, bx + 2, view, curses.A_BOLD, bw - 4)
                safe_add(self.scr, by + 3, bx + 2, " " * (bw - 4), 0, bw - 4)
                try:
                    self.scr.move(by + 2, min(bx + bw - 3, bx + 2 + disp_width(view)))
                except curses.error:
                    pass
                self.scr.refresh()
                try:
                    ch = self.scr.get_wch()
                except KeyboardInterrupt:
                    buf = ""
                    return False
                except curses.error:
                    continue
                if ch == curses.KEY_RESIZE:
                    continue
                if ch in ("\x1b", "\x03"):
                    return
                if ch in ("\n", "\r", curses.KEY_ENTER):
                    self._action_add_url(buf)
                    return
                if ch == "\x16":  # Ctrl+V
                    pasted = read_clipboard()
                    if pasted:
                        buf = pasted.splitlines()[0].strip()
                    continue
                if ch in (curses.KEY_BACKSPACE, "\b", "\x7f"):
                    buf = buf[:-1]
                    continue
                if isinstance(ch, str) and ch.isprintable():
                    buf += ch
        finally:
            try:
                curses.curs_set(0)
            except curses.error:
                pass
            self.scr.timeout(150)

    def _status_badge(self) -> tuple[str, int]:
        st = self.status
        if st.get("singbox_pid") or st.get("xray_pid"):
            return "● Включено", self.c_ok
        if st.get("external"):
            return "◐ Включено (внеш.)", self.c_warn
        return "○ Выключено", self.c_err

    def _render_top(self, w: int):
        safe_add(self.scr, 0, 0, " " * w, 0)
        badge, battr = self._status_badge()
        active = self.status.get("active_remarks") or "—"
        x = 1
        for seg, attr in (
            (f"v2c v{__version__}", self.c_hdr),
            ("  │  ", self.c_dim),
            (badge, battr),
            ("  │  ", self.c_dim),
            (active, 0),
        ):
            if x >= w:
                break
            safe_add(self.scr, 0, x, seg, attr, w - x)
            x += disp_width(seg)

    def _action_dev_reload(self):
        if self.status.get("xray_pid") and self.status.get("singbox_pid") and not self.status.get("external"):
            if not self._ensure_sudo():
                return

            def _done(_):
                self.restart_requested = True
                self.running = False

            self._run_worker("Перезагрузка ядер", engine.apply_settings, _done)
            return
        self.restart_requested = True
        self.running = False

    def _modal_app_update(self, info: dict):
        latest = str(info.get("latest") or "")
        current = str(info.get("current") or "")
        opts = (
            "Обновить и перезагрузить v2c",
            "Обновить, но перезагрузить позже",
            "Позже",
        )
        sel = 0
        self.scr.timeout(-1)
        try:
            while True:
                h, w = self.scr.getmaxyx()
                bw = max(42, min(w - 6, 60))
                bh = 8
                by, bx = max(1, (h - bh) // 2), max(1, (w - bw) // 2)
                self._render()
                draw_box(self.scr, by, bx, bh, bw, "Найдено новое обновление", self.c_hdr, self.c_hdr)
                sub = f"Доступна версия v{latest} (текущая v{current})"
                safe_add(self.scr, by + 1, bx + 2, sub, self.c_ok, bw - 4)
                safe_add(self.scr, by + 2, bx + 2, " " * (bw - 4), 0, bw - 4)
                for i, lbl in enumerate(opts):
                    ry = by + 3 + i
                    attr = self.c_sel if i == sel else 0
                    if i == sel:
                        safe_add(self.scr, ry, bx + 2, " " * (bw - 4), attr, bw - 4)
                    safe_add(self.scr, ry, bx + 3, lbl, attr, bw - 6)
                safe_add(self.scr, by + 6, bx + 2, " [↑/↓] Выбор  [Enter] Подтвердить  [Esc] Позже", self.c_dim, bw - 4)
                self.scr.refresh()
                try:
                    ch = self.scr.get_wch()
                except KeyboardInterrupt:
                    return
                except curses.error:
                    continue
                if ch == curses.KEY_RESIZE:
                    self._force_clear = True
                    continue
                if ch in ("\x1b", "\x03"):
                    return
                if ch in (curses.KEY_UP, "k"):
                    sel = (sel - 1) % len(opts)
                elif ch in (curses.KEY_DOWN, "j"):
                    sel = (sel + 1) % len(opts)
                elif ch in ("\n", "\r", curses.KEY_ENTER):
                    if sel == 2:
                        return
                    restart_after = sel == 0

                    def _done(_):
                        if restart_after:
                            self.restart_requested = True
                            self.running = False
                        else:
                            self.log(f"v2c обновлён до v{latest} (перезапустится позже)")

                    self._run_worker(
                        f"Обновление v2c до v{latest}",
                        lambda: download_and_install_update(info),
                        _done,
                    )
                    return
        finally:
            self.scr.timeout(150)
            self._force_clear = True

    def _modal_debug_menu(self):
        items = [
            "Модалка ввода пароля sudo",
            "Модалка обновления v2c (тест)",
            "Модалка добавления подписки",
            "Подтверждение удаления подписки",
            "Экран трафика",
            "Экран байпасса",
            "Экран настроек",
            "Тест уведомления об обновлении ядер",
            "Перезагрузить v2c",
            "Закрыть",
        ]
        sel = 0
        self.scr.timeout(-1)
        try:
            while True:
                h, w = self.scr.getmaxyx()
                bw = max(42, min(w - 6, 56))
                bh = min(h - 2, len(items) + 4)
                by, bx = max(1, (h - bh) // 2), max(1, (w - bw) // 2)
                for r in range(by, by + bh):
                    safe_add(self.scr, r, bx, " " * bw, 0, bw)
                draw_box(self.scr, by, bx, bh, bw, "Debug меню (только dev)", self.c_warn, self.c_warn)
                for i, label in enumerate(items[: bh - 4]):
                    attr = self.c_sel if i == sel else 0
                    safe_add(self.scr, by + 2 + i, bx + 2, f"{i + 1}. {label}".ljust(bw - 4), attr, bw - 4)
                self.scr.refresh()
                try:
                    ch = self.scr.get_wch()
                except KeyboardInterrupt:
                    return
                if ch in ("\x1b", "\x03", "q", "Q", "d", "D"):
                    return
                if ch in (curses.KEY_UP, "k"):
                    sel = (sel - 1) % len(items)
                elif ch in (curses.KEY_DOWN, "j"):
                    sel = (sel + 1) % len(items)
                elif ch in ("\n", "\r", curses.KEY_ENTER):
                    break
        finally:
            self.scr.timeout(150)
            self._force_clear = True

        if sel == 0:
            ok = self._modal_sudo_password()
            self.log(f"[debug] sudo modal -> {ok}")
        elif sel == 1:
            self._modal_app_update({
                "current": get_app_version(),
                "latest": "9.9.9",
                "url": "https://example.com/v2c-test",
                "sha256": "0" * 64,
            })
        elif sel == 2:
            self._modal_add()
        elif sel == 3:
            self.confirm_del = True
        elif sel == 4:
            self.confirm_clear_stats = False
            self._poll_traffic(force=True)
            self.stats_rows = db.list_traffic_stats(limit=50)
            self.app_rows = db.list_app_traffic(limit=50)
            self.view_mode = "stats"
        elif sel == 5:
            self.bypass.open()
            self.view_mode = "bypass"
        elif sel == 6:
            self.settings_state.open()
            self.view_mode = "settings"
        elif sel == 7:
            self.settings_state.apply_core_event(("xray", "available", "v99.0.0", "v26.9.9"))
            self.settings_state.apply_core_event(("sing-box", "available", "v9.9.9", "v1.14.0"))
            self.log("[debug] Тестовые обновления Xray и sing-box добавлены")
        elif sel == 8:
            self._action_dev_reload()

    def _action_full_quit(self):
        st = engine.get_status()
        has_own = bool(st.get("xray_pid") or st.get("singbox_pid"))
        if has_own:
            if st.get("singbox_pid") and not self._ensure_sudo():
                return
            try:
                engine.disconnect()
            except Exception as exc:
                self.log(f"Ошибка остановки: {exc}")
                return
        self.running = False

    def _render_bottom(self, h: int, w: int):
        safe_add(self.scr, h - 2, 0, " " * (w - 1), 0)
        safe_add(self.scr, h - 1, 0, " " * (w - 1), 0)
        if self.busy:
            sp = SPINNER[self.spin_idx % len(SPINNER)]
            safe_add(self.scr, h - 2, 0, f" {sp} {self.busy_label}…", self.c_warn, w - 1)
        elif self.confirm_del:
            sub = self._active_sub()
            nm = (sub.get("name") or "") if sub else ""
            safe_add(self.scr, h - 2, 0, f" Удалить подписку '{nm}'? [x] Да  [Esc/любая] Нет", self.c_err, w - 1)
        else:
            bg = bool(self.cfg_settings.get("run_in_background", True))
            tail = "  [Ctrl+Q/Esc] Закрыть полностью" if bg else ""
            reload_hint = "" if self.is_prod else "  [r] Перезагрузить  [d] Debug"
            line1 = f" [o/Enter] Включить/Выключить  [p] Пинг  [t] Трафик  [b] Байпасс  [s] Настройки{reload_hint}"
            line2 = f" [←/→] Подписки  [a] Добавить  [x] Удалить  [u] Обновить  [q] Выход{tail}"
            safe_add(self.scr, h - 2, 0, line1, self.c_hint, w - 1)
            safe_add(self.scr, h - 1, 0, line2, self.c_hint, w - 1)


    def _render_left(self, y: int, x: int, h: int, w: int):
        draw_box(self.scr, y, x, h, w, "Серверы", self.c_box, self.c_hdr)
        inner_w = w - 2
        if inner_w < 4 or h < 4:
            return
        # Subscription tabs (scrolled so active tab is always visible)
        tx = x + 1
        if self.subs:
            tab_items = [(i, f" {clip_text(s.get('name') or f'Sub {i+1}', 16)} ") for i, s in enumerate(self.subs)]
            start_i = 0
            while start_i < self.sub_idx:
                span = sum(disp_width(t) + 1 for _, t in tab_items[start_i : self.sub_idx + 1])
                if span <= inner_w:
                    break
                start_i += 1
            for i, tab in tab_items[start_i:]:
                attr = self.c_sel if i == self.sub_idx else self.c_dim
                tab_w = disp_width(tab)
                if tx + tab_w >= x + w - 1:
                    break
                safe_add(self.scr, y + 1, tx, tab, attr, x + w - 1 - tx)
                tx += tab_w + 1
        else:
            safe_add(self.scr, y + 1, tx, "Нет подписок ([a] добавить)", self.c_dim, inner_w)
        safe_add(self.scr, y + 2, x + 1, "─" * inner_w, self.c_dim, inner_w)

        srvs = self._servers()
        list_h = max(1, h - 4)
        if self.sel < self.scroll:
            self.scroll = self.sel
        elif self.sel >= self.scroll + list_h:
            self.scroll = self.sel - list_h + 1
        is_up = bool(self.status.get("xray_pid") or self.status.get("singbox_pid"))
        active_rem = (self.status.get("active_remarks") or "") if is_up else ""
        for row in range(list_h):
            idx = self.scroll + row
            if idx >= len(srvs):
                break
            srv = srvs[idx]
            rem = srv.get("remarks") or srv.get("address") or ""
            ry = y + 3 + row
            if not is_selectable(srv):
                safe_add(self.scr, ry, x + 1, f" ── {rem} ──", self.c_dim, inner_w)
                continue
            mark = "● " if active_rem and rem == active_rem else "  "
            hp = (str(srv.get("address") or ""), int(srv.get("port") or 0))
            ping_str = ""
            ping_attr = self.c_dim
            if hp in self.pings:
                ms = self.pings[hp]
                if ms is None:
                    ping_str, ping_attr = "timeout", self.c_err
                else:
                    ping_str = f"{ms}ms"
                    ping_attr = self.c_ok if ms < 100 else (self.c_warn if ms < 250 else self.c_err)
            proto = (srv.get("protocol") or "vless")[:2].upper()
            right_w = (len(ping_str) + 2 if ping_str else 0) + 4
            line = f"{mark}{rem}"
            attr = self.c_sel if idx == self.sel else (self.c_ok if mark == "● " else 0)
            if attr == self.c_sel:
                safe_add(self.scr, ry, x + 1, " " * inner_w, attr, inner_w)
            safe_add(self.scr, ry, x + 1, line, attr, max(1, inner_w - right_w))
            if ping_str:
                px = x + w - 5 - len(ping_str)
                safe_add(self.scr, ry, px, ping_str, attr if attr == self.c_sel else ping_attr, len(ping_str))
            safe_add(self.scr, ry, x + w - 4, proto, attr if attr == self.c_sel else self.c_dim, 3)

    def _render_right(self, y: int, x: int, h: int, w: int):
        inner_w = max(4, w - 2)
        st_h = 5 if self.active_bypass_name else 4
        sub_h = 6
        ev_h = h - st_h - sub_h

        # Status box
        draw_box(self.scr, y, x, st_h, w, "Статус", self.c_box, self.c_hdr)
        badge, battr = self._status_badge()
        safe_add(self.scr, y + 1, x + 2, f"Состояние: {badge}", battr, inner_w - 2)
        safe_add(self.scr, y + 2, x + 2, f"Сервер:    {self.status.get('active_remarks') or '—'}", 0, inner_w - 2)
        if self.active_bypass_name:
            safe_add(self.scr, y + 3, x + 2, f"Байпасс:   {self.active_bypass_name}", self.c_hdr, inner_w - 2)

        # Subscription box
        sy = y + st_h
        draw_box(self.scr, sy, x, sub_h, w, "Подписка", self.c_box, self.c_hdr)
        sub = self._active_sub()
        if sub:
            m = sub.get("meta") or {}
            used = int(m.get("upload") or 0) + int(m.get("download") or 0)
            total = int(m.get("total") or 0)
            safe_add(self.scr, sy + 1, x + 2, sub.get("name") or sub["id"], curses.A_BOLD, inner_w - 2)
            if total > 0:
                pct = min(1.0, used / total)
                bw = max(6, min(20, inner_w - 22))
                filled = int(round(pct * bw))
                bar = "█" * filled + "░" * (bw - filled)
                safe_add(self.scr, sy + 2, x + 2, f"[{bar}] {fmt_bytes(used)}/{fmt_bytes(total)}", 0, inner_w - 2)
            else:
                safe_add(self.scr, sy + 2, x + 2, f"Трафик: {fmt_bytes(used)}", 0, inner_w - 2)
            safe_add(self.scr, sy + 3, x + 2, f"Истекает:  {fmt_date(m.get('expire', 0))}", 0, inner_w - 2)
            safe_add(self.scr, sy + 4, x + 2, f"Обновлено: {fmt_date(m.get('updated_at', 0), True)}", self.c_dim, inner_w - 2)
        else:
            safe_add(self.scr, sy + 2, x + 2, "Нет активной подписки", self.c_dim, inner_w - 2)

        # Events box
        ey = sy + sub_h
        if ev_h >= 3:
            draw_box(self.scr, ey, x, ev_h, w, "События", self.c_box, self.c_hdr)
            for i in range(ev_h - 2):
                if i >= len(self.events):
                    break
                safe_add(self.scr, ey + 1 + i, x + 2, self.events[i], self.c_dim if i > 0 else 0, inner_w - 2)


    def _render(self):
        h, w = self.scr.getmaxyx()
        if self._force_clear:
            self.scr.clear()
            self._force_clear = False
        if self.view_mode == "settings":
            render_settings_view(self.scr, h, w, self.settings_state, self._colors())
            self.scr.refresh()
            return
        if self.view_mode == "bypass":
            render_bypass_view(self.scr, h, w, self.bypass, self._colors())
            self.scr.refresh()
            return
        if self.view_mode == "stats":
            render_stats_view(
                self.scr,
                h,
                w,
                self.subs,
                self.app_rows,
                self.live_speed,
                self._colors(),
                confirm_clear=self.confirm_clear_stats,
            )
            self.scr.refresh()
            return
        self.scr.erase()
        if h < 11 or w < 40:
            safe_add(self.scr, 0, 0, "Увеличьте окно терминала (>=40x11)", self.c_warn)
            self.scr.refresh()
            return
        self._render_top(w)
        body_y = 1
        body_h = h - 3
        left_w = max(24, min(w - 28, int(w * 0.56)))
        right_x = left_w
        right_w = w - left_w
        self._render_left(body_y, 0, body_h, left_w)
        self._render_right(body_y, right_x, body_h, right_w)
        self._render_bottom(h, w)
        self.scr.refresh()

    def _handle_key(self, ch):
        if ch == curses.KEY_RESIZE:
            self._force_clear = True
            return
        if self.view_mode == "settings":
            if not self.settings_state.editing and ch == "\x03":
                self.running = False
                return
            action = self.settings_state.handle_key(
                ch,
                lambda k: normalize_key(k, self.layout_map),
                self._action_apply_settings,
                self._post,
            )
            if action == "exit":
                self.cfg_settings = get_settings()
                self._recompute_auto_update()
                self.view_mode = "main"
                self._force_clear = True
            return
        if self.view_mode == "bypass":
            if not self.bypass.editing and ch == "\x03":
                self.running = False
                return
            prev_sub = self.bypass.sub_mode
            action = self.bypass.handle_key(
                ch,
                lambda k: normalize_key(k, self.layout_map),
                self._action_apply_bypass,
            )
            if self.bypass.sub_mode != prev_sub:
                self._force_clear = True
            if action == "exit":
                self.view_mode = "main"
                self._force_clear = True
                prof = db.get_active_bypass_profile()
                self.active_bypass_name = ((prof.get("name") or "Без имени") if prof else "")
            return
        ch = normalize_key(ch, self.layout_map)
        if self.view_mode == "stats":
            if ch == "\x03":
                self.running = False
            elif self.confirm_clear_stats:
                self.confirm_clear_stats = False
                if ch in ("c", "C"):
                    db.clear_traffic_stats()
                    db.clear_app_traffic()
                    self.stats_rows = []
                    self.app_rows = []
                    self.log("Статистика сброшена")
            elif ch in ("t", "T", "\x1b", "q", "Q"):
                self.confirm_clear_stats = False
                self.view_mode = "main"
                self._force_clear = True
            elif ch in ("r", "R"):
                self._poll_traffic(force=True)
                self.stats_rows = db.list_traffic_stats(limit=50)
                self.app_rows = db.list_app_traffic(limit=50)
                self.log("Статистика обновлена")
            elif ch in ("c", "C"):
                self.confirm_clear_stats = True
            return
        if ch == "\x03":
            self.running = False
            return
        if self.confirm_del:
            if ch in ("x", "X"):
                self._action_delete()
            else:
                self.confirm_del = False
                self.log("Удаление отменено")
            return
        bg = bool(self.cfg_settings.get("run_in_background", True))
        if ch in ("q", "Q"):
            if bg:
                self.running = False
            else:
                self._action_full_quit()
            return
        if bg and ch in ("\x11", "\x1b"):  # Ctrl+Q or Esc full quit
            self._action_full_quit()
            return
        srvs = self._servers()
        if ch in (curses.KEY_UP, "k"):
            self.sel = move_sel(srvs, self.sel, -1)
        elif ch in (curses.KEY_DOWN, "j"):
            self.sel = move_sel(srvs, self.sel, 1)
        elif ch == curses.KEY_PPAGE:
            self.sel = move_sel(srvs, self.sel, -10)
        elif ch == curses.KEY_NPAGE:
            self.sel = move_sel(srvs, self.sel, 10)
        elif ch == "g":
            self.sel = first_selectable(srvs) if srvs else 0
        elif ch == "G":
            if srvs:
                self.sel = move_sel(srvs, 0, len(srvs))
        elif ch in (curses.KEY_LEFT, "h"):
            self._switch_sub(-1)
        elif ch in (curses.KEY_RIGHT, "l"):
            self._switch_sub(1)
        elif ch in ("\n", "\r", curses.KEY_ENTER):
            self._action_connect()
        elif ch in ("o", "O"):
            self._action_toggle_vpn()
        elif ch in ("d", "D"):
            if not self.is_prod:
                self._modal_debug_menu()
            else:
                self._action_disconnect()
        elif ch in ("p", "P"):
            self._action_ping()
        elif ch in ("t", "T"):
            self.confirm_clear_stats = False
            self._poll_traffic(force=True)
            self.stats_rows = db.list_traffic_stats(limit=50)
            self.app_rows = db.list_app_traffic(limit=50)
            self.view_mode = "stats"
            self._force_clear = True
        elif ch in ("b", "B"):
            self.bypass.open()
            self.view_mode = "bypass"
            self._force_clear = True
        elif ch in ("s", "S"):
            self.settings_state.open()
            self.view_mode = "settings"
            self._force_clear = True
        elif ch in ("r", "R") and not self.is_prod:
            self._action_dev_reload()
        elif ch in ("u", "U"):
            self._action_update(auto=False)
        elif ch in ("a", "A"):
            self._modal_add()
            self._force_clear = True
        elif ch == "\x16":  # Ctrl+V direct clipboard add
            raw_clip = read_clipboard()
            clip = raw_clip.splitlines()[0].strip() if raw_clip else ""
            if clip.startswith(("http://", "https://")):
                self._action_add_url(clip)
            else:
                self.log("В буфере нет URL подписки")
        elif ch in ("x", "X"):
            self._action_delete()

    def run(self):
        if hasattr(curses, "set_escdelay"):
            try:
                curses.set_escdelay(25)
            except curses.error:
                pass
        try:
            curses.curs_set(0)
        except curses.error:
            pass
        self.scr.keypad(True)
        self.scr.timeout(150)
        if self.is_prod:
            def _bg_check():
                try:
                    info = check_app_update()
                    if info:
                        self._post("app_update_avail", info)
                except Exception:
                    pass

            threading.Thread(target=_bg_check, daemon=True).start()

        def _bg_check_cores():
            for core in ("xray", "sing-box"):
                try:
                    info = check_core_update(core)
                    if info and info.get("has_update"):
                        self._post("startup_core_update", (core, info))
                except Exception:
                    pass

        threading.Thread(target=_bg_check_cores, daemon=True).start()
        try:
            while self.running:
                self._drain_pending()
                now = time.time()
                if now - self.last_status_ts >= 1.5:
                    self._refresh_status()
                self._poll_traffic()
                if not self.busy and now >= self.next_auto_update and self.subs:
                    self._action_update(auto=True)
                if self.busy:
                    self.spin_idx += 1
                self._render()
                try:
                    ch = self.scr.get_wch()
                except curses.error:
                    continue
                self._handle_key(ch)
        finally:
            self._save_last_server()


def acquire_tui_lock(lock_path: Path | None = None):
    """Acquire non-blocking exclusive flock for interactive TUI."""
    path = Path(lock_path) if lock_path is not None else LOCK_FILE
    path.parent.mkdir(parents=True, exist_ok=True)
    fh = open(path, "a+", encoding="utf-8")
    try:
        fcntl.flock(fh.fileno(), fcntl.LOCK_EX | fcntl.LOCK_NB)
        fh.seek(0)
        fh.truncate()
        fh.write(f"{os.getpid()}\n")
        fh.flush()
        return fh
    except OSError:
        fh.close()
        return None


def release_tui_lock(fh):
    if fh is None:
        return
    try:
        fcntl.flock(fh.fileno(), fcntl.LOCK_UN)
    except OSError:
        pass
    try:
        fh.close()
    except OSError:
        pass


def run_tui() -> int:
    lock_fh = acquire_tui_lock()
    if lock_fh is None:
        print("v2c уже запущен в другом окне.", file=sys.stderr)
        return 1

    os.environ.setdefault("ESCDELAY", "25")

    def _sigint(_signum, _frame):
        raise KeyboardInterrupt

    fd = None
    saved_term = None
    holder: dict = {}

    def _entry(stdscr):
        ui = V2CTui(stdscr)
        holder["ui"] = ui
        ui.run()

    prev = signal.signal(signal.SIGINT, _sigint)
    try:
        if sys.stdin.isatty():
            try:
                fd = sys.stdin.fileno()
                saved_term = termios.tcgetattr(fd)
                attrs = termios.tcgetattr(fd)
                attrs[0] &= ~termios.IXON  # allow Ctrl+Q (\x11) through to curses
                termios.tcsetattr(fd, termios.TCSADRAIN, attrs)
            except Exception:
                fd, saved_term = None, None
        curses.wrapper(_entry)
    except KeyboardInterrupt:
        pass
    finally:
        signal.signal(signal.SIGINT, prev)
        if fd is not None and saved_term is not None:
            try:
                termios.tcsetattr(fd, termios.TCSADRAIN, saved_term)
            except Exception:
                pass
        release_tui_lock(lock_fh)
    ui = holder.get("ui")
    if ui is not None and ui.restart_requested:
        if ui.is_prod:
            exe = str(get_self_binary_path())
            os.execv(exe, [exe, *sys.argv[1:]])
        elif sys.argv and Path(sys.argv[0]).name == "__main__.py":
            os.execv(sys.executable, [sys.executable, "-m", "v2c", *sys.argv[1:]])
        else:
            os.execv(sys.executable, [sys.executable, *sys.argv])
    return 0
