"""Single-pane Settings view ([s]) with live core version/update state machine."""
import curses
import threading

from .. import db
from ..core.downloader import check_core_update, get_installed_version, update_core
from ..core.settings import (
    DNS_RESOLVE_MODES,
    IPV6_MODES,
    LOG_LEVELS,
    TUN_STACKS,
    fmt_hours_ru,
    get_settings,
    set_setting,
)
from .widgets import clip_text, disp_width, draw_box, read_clipboard, safe_add

VPN_DNS_PRESETS = ("1.1.1.1", "8.8.8.8")
DIRECT_DNS_PRESETS = ("1.1.1.1", "77.88.8.8")
DNS_RESOLVE_LABELS = {
    "direct": "Вне туннеля (рекомендуется)",
    "tunnel": "Внутри туннеля",
}
IPV6_LABELS = {
    "ipv4_only": "Только IPv4",
    "prefer_ipv4": "Предпочитать IPv4",
    "enabled": "Включено",
}
NUM_ROWS = 12


class SettingsState:
    def __init__(self):
        self.sel = 0
        self.editing = False
        self.edit_buf = ""
        self.settings: dict = {}
        self.hwid = ""
        self.core_ver: dict[str, str] = {"xray": "…", "sing-box": "…"}
        # Single state per core: idle | checking | uptodate | available | updating | updated | error
        self.core_state: dict[str, str] = {"xray": "idle", "sing-box": "idle"}
        self.core_latest: dict[str, str] = {"xray": "", "sing-box": ""}
        self.core_err: dict[str, str] = {"xray": "", "sing-box": ""}

    def open(self):
        self.editing = False
        self.edit_buf = ""
        self.settings = get_settings()
        self.hwid = db.get_hwid_settings()["hwid"]
        self.core_ver["xray"] = get_installed_version("xray")
        self.core_ver["sing-box"] = get_installed_version("sing-box")
        for core in ("xray", "sing-box"):
            if self.core_state[core] not in ("checking", "updating", "available"):
                self.core_state[core] = "idle"
                self.core_err[core] = ""

    def _start_core_action(self, core: str, post_fn):
        state = self.core_state[core]
        if state in ("checking", "updating"):
            return
        if state == "available":
            self.core_state[core] = "updating"
            self.core_err[core] = ""

            def _do_update():
                try:
                    _, latest = update_core(core)
                    post_fn("settings_core", (core, "updated", latest, ""))
                except Exception as exc:
                    post_fn("settings_core", (core, "error", "", str(exc)[:40]))

            threading.Thread(target=_do_update, daemon=True).start()
        else:
            self.core_state[core] = "checking"
            self.core_err[core] = ""

            def _do_check():
                try:
                    info = check_core_update(core)
                    nxt = "available" if info["has_update"] else "uptodate"
                    post_fn("settings_core", (core, nxt, info["latest"], info["installed"]))
                except Exception as exc:
                    post_fn("settings_core", (core, "error", "", str(exc)[:40]))

            threading.Thread(target=_do_check, daemon=True).start()

    def apply_core_event(self, payload: tuple[str, str, str, str]):
        core, state, latest, extra = payload
        self.core_state[core] = state
        if latest:
            self.core_latest[core] = latest
        if state == "updated":
            self.core_ver[core] = get_installed_version(core)
            self.core_err[core] = ""
        elif state == "error":
            self.core_err[core] = extra
        elif extra:
            self.core_ver[core] = extra

    def _save(self, key: str, value, on_apply, reload_core: bool = True):
        set_setting(key, value)
        self.settings = get_settings()
        if reload_core:
            on_apply()

    def _commit_edit(self, on_apply):
        val = self.edit_buf.strip()
        self.editing = False
        self.edit_buf = ""
        if self.sel == 0 and val:
            self._save("vpn_dns", val, on_apply)
        elif self.sel == 1 and val:
            self._save("direct_dns", val, on_apply)
        elif self.sel == 6:
            digits = "".join(c for c in val if c.isdigit())
            if digits:
                self._save("auto_update_hours", max(1, int(digits)), on_apply, reload_core=False)
        elif self.sel == 9 and val:
            db.set_hwid(val)
            self.hwid = db.get_hwid_settings()["hwid"]

    def _handle_editing(self, ch, on_apply) -> str | None:
        if ch in ("\x1b", "\x03"):
            self.editing = False
            self.edit_buf = ""
            return None
        if ch in ("\n", "\r", curses.KEY_ENTER):
            self._commit_edit(on_apply)
            return None
        if ch in (curses.KEY_BACKSPACE, "\b", "\x7f"):
            self.edit_buf = self.edit_buf[:-1]
            return None
        if ch == "\x16":
            pasted = read_clipboard()
            if pasted:
                line = pasted.splitlines()[0].strip()
                if self.sel == 6:
                    line = "".join(c for c in line if c.isdigit())
                self.edit_buf += line
            return None
        if isinstance(ch, str) and ch.isprintable():
            if self.sel == 6 and not ch.isdigit():
                return None
            self.edit_buf += ch
        return None

    def _cycle_dns(self, key: str, presets: tuple[str, ...], delta: int, on_apply):
        cur = str(self.settings.get(key) or presets[0])
        opts = list(presets) + ["__custom__"]
        idx = opts.index(cur) if cur in presets else len(presets)
        nxt = opts[(idx + delta) % len(opts)]
        if nxt == "__custom__":
            self.editing = True
            self.edit_buf = cur if cur not in presets else ""
        else:
            self._save(key, nxt, on_apply)

    def handle_key(self, ch, normalize_fn, on_apply, post_fn) -> str | None:
        if self.editing:
            return self._handle_editing(ch, on_apply)
        ch = normalize_fn(ch)
        if ch in ("q", "Q", "s", "S", "\x1b"):
            return "exit"
        if ch in (curses.KEY_UP, "k"):
            self.sel = (self.sel - 1) % NUM_ROWS
        elif ch in (curses.KEY_DOWN, "j"):
            self.sel = (self.sel + 1) % NUM_ROWS
        elif ch in (curses.KEY_LEFT, "h", curses.KEY_RIGHT, "l", " ", "\n", "\r", curses.KEY_ENTER):
            delta = -1 if ch in (curses.KEY_LEFT, "h") else 1
            is_enter = ch in ("\n", "\r", curses.KEY_ENTER)
            if self.sel == 0:
                if is_enter and self.settings.get("vpn_dns") not in VPN_DNS_PRESETS:
                    self.editing = True
                    self.edit_buf = str(self.settings.get("vpn_dns") or "")
                else:
                    self._cycle_dns("vpn_dns", VPN_DNS_PRESETS, delta, on_apply)
            elif self.sel == 1:
                if is_enter and self.settings.get("direct_dns") not in DIRECT_DNS_PRESETS:
                    self.editing = True
                    self.edit_buf = str(self.settings.get("direct_dns") or "")
                else:
                    self._cycle_dns("direct_dns", DIRECT_DNS_PRESETS, delta, on_apply)
            elif self.sel == 2:
                cur = self.settings.get("dns_resolve_mode") or "direct"
                idx = DNS_RESOLVE_MODES.index(cur) if cur in DNS_RESOLVE_MODES else 0
                self._save("dns_resolve_mode", DNS_RESOLVE_MODES[(idx + delta) % len(DNS_RESOLVE_MODES)], on_apply)
            elif self.sel == 3:
                cur = self.settings.get("tun_stack") or "system"
                idx = TUN_STACKS.index(cur) if cur in TUN_STACKS else 0
                self._save("tun_stack", TUN_STACKS[(idx + delta) % len(TUN_STACKS)], on_apply)
            elif self.sel == 4:
                self._save("strict_route", not bool(self.settings.get("strict_route", True)), on_apply)
            elif self.sel == 5:
                cur = self.settings.get("ipv6_mode") or "prefer_ipv4"
                idx = IPV6_MODES.index(cur) if cur in IPV6_MODES else 1
                self._save("ipv6_mode", IPV6_MODES[(idx + delta) % len(IPV6_MODES)], on_apply)
            elif self.sel == 6:
                if is_enter:
                    self.editing = True
                    cur_h = int(self.settings.get("auto_update_hours") or 0)
                    self.edit_buf = str(cur_h if cur_h > 0 else 1)
                else:
                    cur_h = int(self.settings.get("auto_update_hours") or 0)
                    self._save("auto_update_hours", 0 if cur_h > 0 else 1, on_apply, reload_core=False)
            elif self.sel == 7:
                cur = self.settings.get("log_level") or "warning"
                idx = LOG_LEVELS.index(cur) if cur in LOG_LEVELS else 0
                self._save("log_level", LOG_LEVELS[(idx + delta) % len(LOG_LEVELS)], on_apply)
            elif self.sel == 8:
                self._save("run_in_background", not bool(self.settings.get("run_in_background", True)), on_apply, reload_core=False)
            elif self.sel == 9 and is_enter:
                self.editing = True
                self.edit_buf = self.hwid
            elif self.sel == 10 and is_enter:
                self._start_core_action("xray", post_fn)
            elif self.sel == 11 and is_enter:
                self._start_core_action("sing-box", post_fn)
        elif ch in ("g", "G") and self.sel == 9:
            self.hwid = db.regen_hwid()
        return None


def _fmt_choices(opts: list[tuple[str, str]], active_key: str) -> str:
    return " / ".join(f"[ {lbl} ]" if k == active_key else lbl for k, lbl in opts)


def _fmt_core_status(st: SettingsState, core: str) -> str:
    state = st.core_state[core]
    if state == "checking":
        return "Проверка…"
    if state == "uptodate":
        return "Нет обновлений"
    if state == "available":
        return f"[ Обновить до {st.core_latest[core]} ]"
    if state == "updating":
        return "Обновление…"
    if state == "updated":
        return "Обновлено"
    if state == "error":
        return f"Ошибка: {st.core_err[core] or 'не удалось'}"
    return "[ Проверить обновления ]"


def _fmt_dns_row(val: str, presets: tuple[str, ...]) -> str:
    if val in presets:
        return _fmt_choices([(p, p) for p in presets] + [("__c__", "Свой")], val)
    return _fmt_choices([(p, p) for p in presets] + [("__c__", f"Свой ({val})")], "__c__")


def _build_rows(st: SettingsState) -> list[tuple[str, str]]:
    s = st.settings
    hrs = int(s.get("auto_update_hours") or 0)
    auto_lbl = _fmt_choices([("on", fmt_hours_ru(hrs if hrs > 0 else 1)), ("off", "Выключено")], "on" if hrs > 0 else "off")
    return [
        ("1. VPN DNS:", _fmt_dns_row(str(s.get("vpn_dns") or "1.1.1.1"), VPN_DNS_PRESETS)),
        ("2. Direct DNS:", _fmt_dns_row(str(s.get("direct_dns") or "1.1.1.1"), DIRECT_DNS_PRESETS)),
        ("3. Резолв DNS:", _fmt_choices([(k, DNS_RESOLVE_LABELS[k]) for k in DNS_RESOLVE_MODES], str(s.get("dns_resolve_mode") or "direct"))),
        ("4. TUN Stack:", _fmt_choices([(k, k) for k in TUN_STACKS], str(s.get("tun_stack") or "system"))),
        ("5. Strict Route:", _fmt_choices([("on", "Включено"), ("off", "Выключено")], "on" if s.get("strict_route", True) else "off")),
        ("6. IPv6:", _fmt_choices([(k, IPV6_LABELS[k]) for k in IPV6_MODES], str(s.get("ipv6_mode") or "prefer_ipv4"))),
        ("7. Автообновление подписок:", auto_lbl),
        ("8. Уровень логов:", _fmt_choices([(k, k) for k in LOG_LEVELS], str(s.get("log_level") or "warning"))),
        ("9. Работать в фоне:", _fmt_choices([("on", "Включено"), ("off", "Выключено")], "on" if s.get("run_in_background", True) else "off")),
        ("10. HWID:", f"{st.hwid}   [g] Сгенерировать"),
        ("11. Xray:", f"{st.core_ver['xray']}    {_fmt_core_status(st, 'xray')}"),
        ("12. sing-box:", f"{st.core_ver['sing-box']}    {_fmt_core_status(st, 'sing-box')}"),
    ]


def render_settings_view(scr, h: int, w: int, st: SettingsState, colors: dict):
    c_warn = colors.get("warn", curses.A_BOLD)
    c_dim = colors.get("dim", curses.A_DIM)
    c_hint = colors.get("hint", curses.A_DIM)
    c_hdr = colors.get("hdr", curses.A_BOLD)
    c_sel = colors.get("sel", curses.A_REVERSE | curses.A_BOLD)
    c_box = colors.get("box", 0)

    scr.erase()
    if h < 10 or w < 44:
        safe_add(scr, 0, 0, "Увеличьте окно терминала (>=44x10)", c_warn)
        return

    safe_add(scr, 0, 0, " " * w, 0)
    safe_add(scr, 0, 1, "v2c", c_hdr)
    safe_add(scr, 0, 4, "  │  Настройки", 0, max(0, w - 5))

    body_y, body_h = 1, h - 2
    draw_box(scr, body_y, 0, body_h, w, "Настройки", c_box, c_hdr)
    inner_w = max(4, w - 4)
    list_h = max(1, body_h - 2)
    rows = _build_rows(st)
    scroll = max(0, min(st.sel - list_h + 1, max(0, len(rows) - list_h)))
    label_w = min(29, max(16, inner_w // 2))

    for vis_i, idx in enumerate(range(scroll, min(len(rows), scroll + list_h))):
        ry = body_y + 1 + vis_i
        label, val = rows[idx]
        is_cur = idx == st.sel
        is_edit = is_cur and st.editing
        if is_cur and not is_edit:
            safe_add(scr, ry, 2, " " * inner_w, c_sel, inner_w)
        safe_add(scr, ry, 2, f" {label}", c_sel if (is_cur and not is_edit) else curses.A_BOLD, label_w)
        vx = 2 + min(label_w, disp_width(label) + 2)
        vx = max(vx, 2 + label_w)
        vw = max(1, w - 2 - vx)
        if is_edit:
            view = st.edit_buf
            while disp_width(view) > max(1, vw - 2) and len(view) > 1:
                view = view[1:]
            safe_add(scr, ry, vx, view + "▏", curses.A_BOLD, vw)
        else:
            safe_add(scr, ry, vx, clip_text(val, vw), c_sel if is_cur else 0, vw)

    safe_add(scr, h - 1, 0, " " * (w - 1), 0)
    if st.editing:
        safe_add(scr, h - 1, 0, " [Enter] Сохранить  [Ctrl+V] Вставить  [Esc] Отмена", c_hint, w - 1)
    else:
        safe_add(scr, h - 1, 0, " [↑/↓] Выбор  [←/→/Space/Enter] Изменить  [g] Новый HWID  [s/Esc/q] Назад", c_hint, w - 1)
