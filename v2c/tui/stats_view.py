"""2-pane traffic statistics view with per-app list & colored donut chart."""
import curses
import math

from .widgets import clip_text, disp_width, draw_box, fmt_bytes, safe_add

MAX_SLICES = 6


def _make_bar(ratio: float, width: int) -> str:
    w = max(1, width)
    filled = int(round(max(0.0, min(1.0, ratio)) * w))
    return "█" * filled + "░" * (w - filled)


def _draw_donut(scr, y: int, x: int, h: int, w: int, slices: list[tuple[str, int, int]], total: int, c_dim: int):
    if h < 5 or w < 10 or total <= 0:
        return
    cy = y + (h - 1) / 2.0
    cx = x + (w - 1) / 2.0
    r_out = max(2.2, min((h - 1) / 2.0 - 0.5, (w - 1) / 4.0 - 0.5))
    r_in = r_out * 0.48
    bounds: list[tuple[float, float, int]] = []
    acc = 0.0
    for _, val, attr in slices:
        if val <= 0:
            continue
        frac = val / total
        bounds.append((acc, acc + frac, attr))
        acc += frac
    two_pi = 2.0 * math.pi
    for row in range(y, y + h):
        dy = row - cy
        for col in range(x, x + w):
            dx = (col - cx) / 2.0
            dist = math.hypot(dx, dy)
            if r_in <= dist <= r_out:
                ang = (math.atan2(dy, dx) + math.pi / 2.0) % two_pi
                frac = ang / two_pi
                attr = c_dim
                for lo, hi, a in bounds:
                    if lo <= frac <= hi:
                        attr = a
                        break
                safe_add(scr, row, col, "█", attr, 1)
    lbl = fmt_bytes(total)
    if r_in >= 1.8 and disp_width(lbl) < int(r_in * 4):
        safe_add(scr, int(round(cy)), int(round(cx - disp_width(lbl) / 2.0)), lbl, curses.A_BOLD, disp_width(lbl))


def render_stats_view(
    scr,
    h: int,
    w: int,
    subs: list[dict],
    app_rows: list[dict],
    speed: tuple[float, float],
    colors: dict,
    confirm_clear: bool = False,
):
    """Render 2-pane stats overlay: per-app list on left, colored donut chart on right."""
    c_ok = colors.get("ok", curses.A_BOLD)
    c_warn = colors.get("warn", curses.A_BOLD)
    c_err = colors.get("err", curses.A_BOLD)
    c_dim = colors.get("dim", curses.A_DIM)
    c_hint = colors.get("hint", curses.A_DIM)
    c_hdr = colors.get("hdr", curses.A_BOLD)
    c_box = colors.get("box", 0)
    palette = colors.get("slices") or [c_ok, c_hdr, c_warn, c_err, c_dim, c_ok]

    scr.erase()
    if h < 10 or w < 40:
        safe_add(scr, 0, 0, "Увеличьте окно терминала (>=40x10)", c_warn)
        return

    # Transparent header bar (no A_REVERSE fill)
    safe_add(scr, 0, 0, " " * w, 0)
    up_bps, down_bps = speed or (0.0, 0.0)
    safe_add(scr, 0, 1, "v2c", c_hdr)
    safe_add(scr, 0, 4, "  │  Статистика трафика", 0)
    if up_bps > 0 or down_bps > 0:
        spd = f"  │  ↑ {fmt_bytes(int(up_bps))}/s  ↓ {fmt_bytes(int(down_bps))}/s"
        safe_add(scr, 0, 27, spd, c_ok, max(0, w - 28))

    body_y, body_h = 1, h - 2
    left_w = max(24, min(w - 22, int(w * 0.52)))
    right_x, right_w = left_w, w - left_w

    ordered = sorted(
        app_rows or [],
        key=lambda r: int(r.get("up_bytes") or 0) + int(r.get("down_bytes") or 0),
        reverse=True,
    )
    total_all = sum(int(r.get("up_bytes") or 0) + int(r.get("down_bytes") or 0) for r in ordered)

    # Left pane: Applications list
    draw_box(scr, body_y, 0, body_h, left_w, "Приложения", c_box, c_hdr)
    inner_l = max(4, left_w - 4)
    if not ordered or total_all <= 0:
        safe_add(scr, body_y + 2, 2, "Включите TUN через v2c [o], чтобы", c_dim, inner_l)
        safe_add(scr, body_y + 3, 2, "собирать трафик по приложениям.", c_dim, inner_l)
    else:
        for i, r in enumerate(ordered[: max(1, body_h - 2)]):
            ry = body_y + 1 + i
            tot = int(r.get("up_bytes") or 0) + int(r.get("down_bytes") or 0)
            pct = (tot / total_all * 100.0) if total_all > 0 else 0.0
            attr = palette[i % len(palette)] if i < MAX_SLICES else c_dim
            b_str = fmt_bytes(tot)
            p_str = f"{pct:5.1f}%"
            right_txt = f"{b_str:>7} {p_str}"
            name_w = max(4, inner_l - len(right_txt) - 3)
            name = clip_text(r.get("app_name") or "Другое", name_w)
            safe_add(scr, ry, 2, "■", attr, 1)
            safe_add(scr, ry, 4, name, 0, name_w)
            rx = left_w - 2 - len(right_txt)
            safe_add(scr, ry, max(4, rx), right_txt, c_dim if i >= MAX_SLICES else 0, len(right_txt))

    # Right pane: Donut chart + summary
    draw_box(scr, body_y, right_x, body_h, right_w, "Диаграмма", c_box, c_hdr)
    inner_r = max(4, right_w - 4)
    sum_h = 4
    chart_h = max(0, body_h - 2 - sum_h)
    slices: list[tuple[str, int, int]] = []
    if ordered and total_all > 0:
        for i, r in enumerate(ordered[:MAX_SLICES]):
            val = int(r.get("up_bytes") or 0) + int(r.get("down_bytes") or 0)
            slices.append((str(r.get("app_name") or "Другое"), val, palette[i % len(palette)]))
        rest = sum(int(r.get("up_bytes") or 0) + int(r.get("down_bytes") or 0) for r in ordered[MAX_SLICES:])
        if rest > 0:
            slices.append(("Остальные", rest, c_dim))
        _draw_donut(scr, body_y + 1, right_x + 2, chart_h, inner_r, slices, total_all, c_dim)
    else:
        safe_add(scr, body_y + max(1, chart_h // 2), right_x + 2, "Нет данных для диаграммы", c_dim, inner_r)

    sy = body_y + body_h - 1 - sum_h
    safe_add(scr, sy, right_x + 2, "─" * inner_r, c_dim, inner_r)
    spd_lbl = f"↑{fmt_bytes(int(up_bps))}/s ↓{fmt_bytes(int(down_bps))}/s"
    safe_add(scr, sy + 1, right_x + 2, f"Всего: {fmt_bytes(total_all)}  {spd_lbl}", 0, inner_r)
    sub = next((s for s in subs if int((s.get("meta") or {}).get("total") or 0) > 0), subs[0] if subs else None)
    if sub:
        m = sub.get("meta") or {}
        used = int(m.get("upload") or 0) + int(m.get("download") or 0)
        tot_q = int(m.get("total") or 0)
        sname = clip_text(sub.get("name") or sub.get("id") or "Подписка", inner_r)
        safe_add(scr, sy + 2, right_x + 2, sname, c_hdr, inner_r)
        if tot_q > 0:
            ratio = used / tot_q
            tail = f" {fmt_bytes(used)}/{fmt_bytes(tot_q)} ({min(999, int(round(ratio * 100)))}%)"
            bw = inner_r - disp_width(tail) - 1
            if bw >= 4:
                battr = c_ok if ratio < 0.7 else (c_warn if ratio < 0.9 else c_err)
                safe_add(scr, sy + 3, right_x + 2, _make_bar(ratio, bw), battr, bw)
                safe_add(scr, sy + 3, right_x + 2 + bw, tail, 0, max(0, inner_r - bw))
            else:
                safe_add(scr, sy + 3, right_x + 2, tail.strip(), 0, inner_r)
        else:
            safe_add(scr, sy + 3, right_x + 2, f"{fmt_bytes(used)} (без лимита)", c_dim, inner_r)

    # Bottom bar
    safe_add(scr, h - 1, 0, " " * (w - 1), 0)
    if confirm_clear:
        foot, fattr = " Сбросить всю статистику? [c] Да  [Esc/любая] Нет", c_err
    else:
        foot, fattr = " [t/Esc/q] Назад   [r] Обновить   [c] Сбросить", c_hint
    safe_add(scr, h - 1, 0, foot, fattr, w - 1)
