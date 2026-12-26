"""Terminal drawing, formatting, clipboard, and selection helpers for v2c TUI."""
import curses
import datetime
import shutil
import subprocess
import unicodedata

SPINNER = ("|", "/", "-", "\\")


def read_clipboard() -> str:
    cmds = (
        ["wl-paste", "-n"],
        ["xclip", "-o", "-selection", "clipboard"],
        ["xsel", "-ob"],
    )
    for cmd in cmds:
        if not shutil.which(cmd[0]):
            continue
        try:
            res = subprocess.run(
                cmd, capture_output=True, text=True, timeout=1.5, check=False
            )
            if res.returncode == 0 and res.stdout.strip():
                return res.stdout.strip()
        except Exception:
            continue
    return ""


def _char_width(ch: str) -> int:
    if unicodedata.combining(ch) or unicodedata.category(ch) in ("Cf", "Mn", "Me"):
        return 0
    if ch in ("\ufe0f", "\ufe0e", "\u200d"):
        return 0
    code = ord(ch)
    if 0x1F1E6 <= code <= 0x1F1FF:
        return 1
    if unicodedata.east_asian_width(ch) in ("W", "F"):
        return 2
    if 0x1F300 <= code <= 0x1FAFF or 0x2600 <= code <= 0x27BF:
        return 2
    return 1


def disp_width(text: str) -> int:
    return sum(_char_width(ch) for ch in str(text or ""))


def clip_text(text: str, max_w: int) -> str:
    s = str(text or "").replace("\r", "").replace("\n", " ")
    if max_w <= 0:
        return ""
    if disp_width(s) <= max_w:
        return s
    out = []
    w = 0
    for ch in s:
        cw = _char_width(ch)
        if w + cw > max_w - (1 if max_w > 1 else 0):
            break
        out.append(ch)
        w += cw
    return "".join(out) + ("…" if max_w > 1 else "")


def fmt_bytes(n: int) -> str:
    val = float(max(0, int(n or 0)))
    for unit in ("B", "KB", "MB", "GB", "TB"):
        if val < 1024.0 or unit == "TB":
            return f"{val:.1f}{unit}" if unit in ("GB", "TB") else f"{val:.0f}{unit}"
        val /= 1024.0
    return "0B"


def fmt_date(ts: int, with_time: bool = False) -> str:
    t = int(ts or 0)
    if t <= 0:
        return "—"
    dt = datetime.datetime.fromtimestamp(t)
    return dt.strftime("%Y-%m-%d %H:%M" if with_time else "%Y-%m-%d")


def safe_add(win, y: int, x: int, text: str, attr: int = 0, max_w: int | None = None):
    h, w = win.getmaxyx()
    if y < 0 or y >= h or x < 0 or x >= w:
        return
    avail = w - x
    if max_w is not None:
        avail = min(avail, max_w)
    if avail <= 0:
        return
    if y == h - 1:
        avail = min(avail, w - x - 1)
    if avail <= 0:
        return
    s = clip_text(text, avail)
    try:
        win.addstr(y, x, s, attr)
    except curses.error:
        pass


def draw_box(win, y: int, x: int, h: int, w: int, title: str = "", attr: int = 0, title_attr: int = 0):
    if h < 2 or w < 2:
        return
    inner = w - 2
    safe_add(win, y, x, "┌" + "─" * inner + "┐", attr)
    for row in range(1, h - 1):
        safe_add(win, y + row, x, "│", attr)
        safe_add(win, y + row, x + w - 1, "│", attr)
    safe_add(win, y + h - 1, x, "└" + "─" * inner + "┘", attr)
    if title and inner >= 3:
        t = clip_text(f" {title} ", inner - 1)
        safe_add(win, y, x + 1, t, title_attr or attr)


def is_selectable(server: dict) -> bool:
    return not bool(server.get("is_header"))


def first_selectable(servers: list[dict]) -> int:
    for i, s in enumerate(servers):
        if is_selectable(s):
            return i
    return 0


def move_sel(servers: list[dict], cur: int, delta: int) -> int:
    if not servers:
        return 0
    step = 1 if delta >= 0 else -1
    count = abs(delta) or 1
    idx = max(0, min(cur, len(servers) - 1))
    last_good = idx if is_selectable(servers[idx]) else first_selectable(servers)
    for _ in range(count):
        nxt = idx + step
        found = None
        while 0 <= nxt < len(servers):
            if is_selectable(servers[nxt]):
                found = nxt
                break
            nxt += step
        if found is None:
            break
        idx = found
        last_good = found
    return last_good
