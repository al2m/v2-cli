"""Bypass / routing profiles & exceptions 2-pane TUI view (30% left / 70% right)."""
import curses

from .. import db
from .widgets import clip_text, disp_width, draw_box, read_clipboard, safe_add

MODE_LABELS = {"": "не выбран", "tunnel": "Всё через туннель", "direct": "Всё напрямую"}
PROF_PLACEHOLDER_NAME = "Основной"
EXC_PLACEHOLDERS = {
    0: "Игры и РФ",
    2: "steam, cs2, qbittorrent",
    3: "*.ru, *.su, 192.168.0.0/16",
}


class BypassState:
    def __init__(self):
        self.sub_mode = "profiles"  # "profiles" | "exceptions"
        self.focus = "left"         # "left" | "right"
        self.profiles: list[dict] = []
        self.active_id: int | None = None
        self.prof_idx = 0
        self.prof_field = 0         # 0=name, 1=mode, 2=exceptions
        self.exc_idx = 0
        self.exc_field = 0          # 0=name, 1=action, 2=apps, 3=targets
        self.editing = False
        self.edit_buf = ""
        self.confirm_del = False

    def load(self):
        self.profiles = db.list_bypass_profiles()
        self.active_id = db.get_active_bypass_profile_id()
        if self.active_id is not None and not any(p["id"] == self.active_id for p in self.profiles):
            db.set_active_bypass_profile_id(None)
            self.active_id = None
        self.prof_idx = max(0, min(self.prof_idx, max(0, len(self.profiles) - 1)))
        prof = self.cur_profile()
        excs = (prof.get("exceptions") or []) if prof else []
        self.exc_idx = max(0, min(self.exc_idx, max(0, len(excs) - 1)))

    def open(self):
        self.sub_mode = "profiles"
        self.focus = "left"
        self.editing = False
        self.edit_buf = ""
        self.confirm_del = False
        self.load()

    def cur_profile(self) -> dict | None:
        if 0 <= self.prof_idx < len(self.profiles):
            return self.profiles[self.prof_idx]
        return None

    def cur_exceptions(self) -> list[dict]:
        p = self.cur_profile()
        return (p.get("exceptions") or []) if p else []

    def cur_exception(self) -> dict | None:
        excs = self.cur_exceptions()
        if 0 <= self.exc_idx < len(excs):
            return excs[self.exc_idx]
        return None

    def _ensure_profile(self) -> dict:
        p = self.cur_profile()
        if p is not None:
            return p
        pid = db.create_bypass_profile("", "")
        self.load()
        self.prof_idx = next((i for i, x in enumerate(self.profiles) if x["id"] == pid), 0)
        return self.profiles[self.prof_idx]

    def _ensure_exception(self) -> dict:
        p = self._ensure_profile()
        e = self.cur_exception()
        if e is not None:
            return e
        default_act = "proxy" if p.get("mode") == "direct" else "direct"
        eid = db.create_bypass_exception(p["id"], "", default_act, "", "")
        self.load()
        excs = self.cur_exceptions()
        self.exc_idx = next((i for i, x in enumerate(excs) if x["id"] == eid), 0)
        return excs[self.exc_idx]

    def _is_active_profile(self, p: dict | None) -> bool:
        return bool(p and self.active_id is not None and p["id"] == self.active_id)

    def _commit_edit(self, on_apply):
        val = self.edit_buf.strip()
        self.editing = False
        self.edit_buf = ""
        if self.sub_mode == "profiles":
            p = self._ensure_profile()
            db.update_bypass_profile(p["id"], name=val)
            self.load()
            if self._is_active_profile(self.cur_profile()):
                on_apply()
        else:
            e = self._ensure_exception()
            if self.exc_field == 0:
                db.update_bypass_exception(e["id"], name=val)
            elif self.exc_field == 2:
                db.update_bypass_exception(e["id"], apps=val)
            elif self.exc_field == 3:
                db.update_bypass_exception(e["id"], targets=val)
            self.load()
            if self._is_active_profile(self.cur_profile()):
                on_apply()

    def _toggle_mode(self, on_apply):
        p = self._ensure_profile()
        nxt = "direct" if p.get("mode") == "tunnel" else "tunnel"
        db.update_bypass_profile(p["id"], mode=nxt)
        self.load()
        if self._is_active_profile(self.cur_profile()):
            on_apply()

    def _toggle_exc_action(self, on_apply):
        e = self._ensure_exception()
        nxt = "proxy" if e.get("action") == "direct" else "direct"
        db.update_bypass_exception(e["id"], action=nxt)
        self.load()
        if self._is_active_profile(self.cur_profile()):
            on_apply()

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
        if ch == "\x16":  # Ctrl+V paste
            pasted = read_clipboard()
            if pasted:
                lines = [ln.strip() for ln in pasted.splitlines() if ln.strip()]
                self.edit_buf += ", ".join(lines) if len(lines) > 1 else (lines[0] if lines else "")
            return None
        if isinstance(ch, str) and ch.isprintable():
            self.edit_buf += ch
        return None

    def handle_key(self, ch, normalize_fn, on_apply) -> str | None:
        """Handle a keypress. Returns 'exit' to leave bypass view, else None."""
        if self.editing:
            return self._handle_editing(ch, on_apply)
        ch = normalize_fn(ch)
        if self.confirm_del:
            self.confirm_del = False
            if ch in ("x", "X"):
                if self.sub_mode == "profiles":
                    p = self.cur_profile()
                    if p:
                        was_active = self._is_active_profile(p)
                        db.delete_bypass_profile(p["id"])
                        self.load()
                        if was_active:
                            on_apply()
                else:
                    e = self.cur_exception()
                    if e:
                        db.delete_bypass_exception(e["id"])
                        self.load()
                        if self._is_active_profile(self.cur_profile()):
                            on_apply()
            return None

        if self.focus == "left":
            return self._handle_left(ch, on_apply)
        return self._handle_right(ch, on_apply)

    def _handle_left(self, ch, on_apply) -> str | None:
        if ch in ("q", "Q", "\x1b"):
            if self.sub_mode == "exceptions":
                self.sub_mode = "profiles"
                self.focus = "right"
                self.prof_field = 2
                return None
            return "exit"
        if ch in ("b", "B") and self.sub_mode == "profiles":
            return "exit"
        if self.sub_mode == "profiles":
            n = max(1, len(self.profiles))
            if ch in (curses.KEY_UP, "k"):
                self.prof_idx = (self.prof_idx - 1) % n
            elif ch in (curses.KEY_DOWN, "j"):
                self.prof_idx = (self.prof_idx + 1) % n
            elif ch in ("\n", "\r", curses.KEY_ENTER):
                self._ensure_profile()
                self.focus = "right"
                self.prof_field = 0
            elif ch == " ":
                p = self.cur_profile()
                if p:
                    new_id = None if self._is_active_profile(p) else p["id"]
                    db.set_active_bypass_profile_id(new_id)
                    self.load()
                    on_apply()
            elif ch in ("a", "A"):
                pid = db.create_bypass_profile("", "")
                self.load()
                self.prof_idx = next((i for i, x in enumerate(self.profiles) if x["id"] == pid), 0)
                self.focus = "right"
                self.prof_field = 0
            elif ch in ("x", "X") and self.cur_profile():
                self.confirm_del = True
        else:
            excs = self.cur_exceptions()
            n = max(1, len(excs))
            if ch in (curses.KEY_UP, "k"):
                self.exc_idx = (self.exc_idx - 1) % n
            elif ch in (curses.KEY_DOWN, "j"):
                self.exc_idx = (self.exc_idx + 1) % n
            elif ch in ("\n", "\r", curses.KEY_ENTER):
                self._ensure_exception()
                self.focus = "right"
                self.exc_field = 0
            elif ch in ("a", "A"):
                p = self._ensure_profile()
                default_act = "proxy" if p.get("mode") == "direct" else "direct"
                eid = db.create_bypass_exception(p["id"], "", default_act, "", "")
                self.load()
                excs = self.cur_exceptions()
                self.exc_idx = next((i for i, x in enumerate(excs) if x["id"] == eid), 0)
                self.focus = "right"
                self.exc_field = 0
            elif ch in ("x", "X") and self.cur_exception():
                self.confirm_del = True
        return None

    def _handle_right(self, ch, on_apply) -> str | None:
        if ch in ("q", "Q", "\x1b"):
            self.focus = "left"
            return None
        if self.sub_mode == "profiles":
            p = self.cur_profile()
            if ch in (curses.KEY_UP, "k"):
                self.prof_field = (self.prof_field - 1) % 3
            elif ch in (curses.KEY_DOWN, "j"):
                self.prof_field = (self.prof_field + 1) % 3
            elif self.prof_field == 1 and ch in (curses.KEY_LEFT, curses.KEY_RIGHT, "h", "l", " ", "\n", "\r", curses.KEY_ENTER):
                self._toggle_mode(on_apply)
            elif self.prof_field == 0 and ch in ("\n", "\r", curses.KEY_ENTER):
                self.editing = True
                self.edit_buf = str((p or {}).get("name") or "")
            elif self.prof_field == 2 and ch in ("\n", "\r", curses.KEY_ENTER):
                if p and p.get("mode") in ("tunnel", "direct"):
                    self.sub_mode = "exceptions"
                    self.focus = "left"
                    self.exc_idx = 0
        else:
            e = self.cur_exception()
            if ch in (curses.KEY_UP, "k"):
                self.exc_field = (self.exc_field - 1) % 4
            elif ch in (curses.KEY_DOWN, "j"):
                self.exc_field = (self.exc_field + 1) % 4
            elif self.exc_field == 1 and ch in (curses.KEY_LEFT, curses.KEY_RIGHT, "h", "l", " ", "\n", "\r", curses.KEY_ENTER):
                self._toggle_exc_action(on_apply)
            elif self.exc_field in (0, 2, 3) and ch in ("\n", "\r", curses.KEY_ENTER):
                field_key = {0: "name", 2: "apps", 3: "targets"}[self.exc_field]
                self.editing = True
                self.edit_buf = str((e or {}).get(field_key) or "")
        return None


def _draw_field_line(scr, y: int, x: int, w: int, label: str, value: str, placeholder: str, selected: bool, editing: bool, edit_buf: str, c_sel: int, c_dim: int):
    prefix = f" {label} "
    if selected and not editing:
        safe_add(scr, y, x, " " * w, c_sel, w)
    safe_add(scr, y, x, prefix, c_sel if (selected and not editing) else curses.A_BOLD, w)
    vx = x + disp_width(prefix)
    vw = max(1, w - disp_width(prefix) - 1)
    if editing:
        view = edit_buf
        while disp_width(view) > max(1, vw - 2) and len(view) > 1:
            view = view[1:]
        safe_add(scr, y, vx, view + "▏", curses.A_BOLD, vw)
    elif value:
        safe_add(scr, y, vx, value, c_sel if selected else 0, vw)
    else:
        safe_add(scr, y, vx, placeholder, c_sel if selected else c_dim, vw)


def render_bypass_view(scr, h: int, w: int, st: BypassState, colors: dict):
    """Render 30%/70% Bypass profiles or exceptions view."""
    c_ok = colors.get("ok", curses.A_BOLD)
    c_err = colors.get("err", curses.A_BOLD)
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

    # Transparent header bar
    safe_add(scr, 0, 0, " " * w, 0)
    safe_add(scr, 0, 1, "v2c", c_hdr)
    if st.sub_mode == "exceptions":
        pname = (st.cur_profile() or {}).get("name") or PROF_PLACEHOLDER_NAME
        safe_add(scr, 0, 4, f"  │  Байпасс  ›  {pname}  ›  Исключения", 0, max(0, w - 5))
    else:
        safe_add(scr, 0, 4, "  │  Байпасс", 0, max(0, w - 5))

    body_y, body_h = 1, h - 2
    max_ry = body_y + body_h - 1
    list_h = max(1, body_h - 2)
    step = 2 if body_h >= 11 else 1
    f_start = body_y + (2 if body_h >= 11 else 1)
    left_w = max(18, min(w - 30, int(w * 0.30)))
    right_x, right_w = left_w, w - left_w
    inner_l, inner_r = max(4, left_w - 2), max(4, right_w - 2)

    if st.sub_mode == "profiles":
        draw_box(scr, body_y, 0, body_h, left_w, "Профили", c_box, c_hdr)
        items = st.profiles if st.profiles else [None]
        scroll = max(0, min(st.prof_idx - list_h + 1, max(0, len(items) - list_h)))
        for row, i in enumerate(range(scroll, min(len(items), scroll + list_h))):
            p = items[i]
            ry = body_y + 1 + row
            dot = "● " if (p and st.active_id == p["id"]) else ""
            nm = (p.get("name") or "") if p else ""
            txt = f" {i + 1}. {dot}{nm}"
            is_cur = i == st.prof_idx
            attr = c_sel if (is_cur and st.focus == "left") else (c_ok if dot else (curses.A_BOLD if is_cur else 0))
            if is_cur and st.focus == "left":
                safe_add(scr, ry, 1, " " * inner_l, c_sel, inner_l)
            safe_add(scr, ry, 1, clip_text(txt, inner_l), attr, inner_l)

        draw_box(scr, body_y, right_x, body_h, right_w, "Настройка профиля", c_box, c_hdr)
        p = st.cur_profile()
        p_name = (p.get("name") or "") if p else ""
        p_mode = (p.get("mode") or "") if p else ""
        excs = (p.get("exceptions") or []) if p else []
        y0, y1, y2 = f_start, f_start + step, f_start + step * 2
        if y0 < max_ry:
            _draw_field_line(
                scr, y0, right_x + 1, inner_r, "1. Имя:", p_name, PROF_PLACEHOLDER_NAME,
                st.focus == "right" and st.prof_field == 0,
                st.editing and st.prof_field == 0, st.edit_buf, c_sel, c_dim,
            )
        m_lbl = MODE_LABELS.get(p_mode, "не выбран")
        if y1 < max_ry:
            _draw_field_line(
                scr, y1, right_x + 1, inner_r, "2. Режим:", m_lbl if p_mode else "", "не выбран",
                st.focus == "right" and st.prof_field == 1, False, "", c_sel, c_dim,
            )
        if p_mode not in ("tunnel", "direct"):
            exc_val, exc_ph = "", "для выбора сначала нужно выбрать пункт 2"
        elif excs:
            names = ", ".join((e.get("name") or f"#{j + 1}") for j, e in enumerate(excs))
            exc_val, exc_ph = f"{len(excs)} ({names})", ""
        else:
            exc_val, exc_ph = "0", ""
        if y2 < max_ry:
            _draw_field_line(
                scr, y2, right_x + 1, inner_r, "3. Исключения:", exc_val, exc_ph,
                st.focus == "right" and st.prof_field == 2, False, "", c_sel, c_dim,
            )
    else:
        draw_box(scr, body_y, 0, body_h, left_w, "Исключения", c_box, c_hdr)
        excs = st.cur_exceptions()
        items = excs if excs else [None]
        scroll = max(0, min(st.exc_idx - list_h + 1, max(0, len(items) - list_h)))
        for row, i in enumerate(range(scroll, min(len(items), scroll + list_h))):
            e = items[i]
            ry = body_y + 1 + row
            nm = (e.get("name") or "") if e else ""
            txt = f" {i + 1}. {nm}"
            is_cur = i == st.exc_idx
            attr = c_sel if (is_cur and st.focus == "left") else (curses.A_BOLD if is_cur else 0)
            if is_cur and st.focus == "left":
                safe_add(scr, ry, 1, " " * inner_l, c_sel, inner_l)
            safe_add(scr, ry, 1, clip_text(txt, inner_l), attr, inner_l)

        draw_box(scr, body_y, right_x, body_h, right_w, "Настройка исключения", c_box, c_hdr)
        e = st.cur_exception()
        y0, y1, y2, y3 = f_start, f_start + step, f_start + step * 2, f_start + step * 3
        if y0 < max_ry:
            _draw_field_line(
                scr, y0, right_x + 1, inner_r, "1. Имя:", (e or {}).get("name") or "", EXC_PLACEHOLDERS[0],
                st.focus == "right" and st.exc_field == 0,
                st.editing and st.exc_field == 0, st.edit_buf, c_sel, c_dim,
            )
        if y1 < max_ry:
            act = (e or {}).get("action") or "direct"
            act_sel = st.focus == "right" and st.exc_field == 1
            if act_sel:
                safe_add(scr, y1, right_x + 1, " " * inner_r, c_sel, inner_r)
            safe_add(scr, y1, right_x + 1, " 2. Режим: ", c_sel if act_sel else curses.A_BOLD, inner_r)
            act_txt = "[ DIRECT ]  TUNNEL" if act == "direct" else "DIRECT  [ TUNNEL ]"
            safe_add(scr, y1, right_x + 12, act_txt, c_sel if act_sel else (c_ok if act == "direct" else c_hdr), max(1, inner_r - 12))
        if y2 < max_ry:
            _draw_field_line(
                scr, y2, right_x + 1, inner_r, "3. Приложения:", (e or {}).get("apps") or "", EXC_PLACEHOLDERS[2],
                st.focus == "right" and st.exc_field == 2,
                st.editing and st.exc_field == 2, st.edit_buf, c_sel, c_dim,
            )
        if y3 < max_ry:
            _draw_field_line(
                scr, y3, right_x + 1, inner_r, "4. IP и домены:", (e or {}).get("targets") or "", EXC_PLACEHOLDERS[3],
                st.focus == "right" and st.exc_field == 3,
                st.editing and st.exc_field == 3, st.edit_buf, c_sel, c_dim,
            )

    # Bottom bar (minimal, no extra hint paragraphs)
    safe_add(scr, h - 1, 0, " " * (w - 1), 0)
    if st.confirm_del:
        kind = "профиль" if st.sub_mode == "profiles" else "исключение"
        safe_add(scr, h - 1, 0, f" Удалить {kind}? [x] Да  [Esc/любая] Нет", c_err, w - 1)
    elif st.editing:
        safe_add(scr, h - 1, 0, " [Enter] Сохранить  [Ctrl+V] Вставить  [Esc] Отмена", c_hint, w - 1)
    elif st.sub_mode == "profiles" and st.focus == "left":
        safe_add(scr, h - 1, 0, " [Enter] Настроить  [Space] Включить/Выключить  [a] Добавить  [x] Удалить  [q/Esc] Назад", c_hint, w - 1)
    elif st.sub_mode == "exceptions" and st.focus == "left":
        safe_add(scr, h - 1, 0, " [Enter] Настроить  [a] Добавить  [x] Удалить  [q/Esc] Назад", c_hint, w - 1)
    else:
        safe_add(scr, h - 1, 0, " [↑/↓] Поле  [Enter/Space/←/→] Изменить  [q/Esc] К списку", c_hint, w - 1)
