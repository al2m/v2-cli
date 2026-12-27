"""Persistent v2c settings stored in SQLite kv table."""
import ipaddress
from pathlib import Path
from urllib.parse import urlparse

from .. import db

DNS_RESOLVE_MODES = ("direct", "tunnel")
TUN_STACKS = ("system", "mixed", "gvisor")
IPV6_MODES = ("ipv4_only", "prefer_ipv4", "enabled")
LOG_LEVELS = ("warning", "error", "none")

DEFAULT_SETTINGS: dict = {
    "vpn_dns": "1.1.1.1",
    "direct_dns": "1.1.1.1",
    "dns_resolve_mode": "direct",
    "tun_stack": "system",
    "strict_route": True,
    "ipv6_mode": "prefer_ipv4",
    "auto_update_hours": 1,
    "log_level": "warning",
    "run_in_background": True,
}


def fmt_hours_ru(n: int) -> str:
    """Format auto-update interval in Russian with proper pluralization."""
    val = int(n or 0)
    if val <= 0:
        return "Выключено"
    m100 = val % 100
    m10 = val % 10
    if 11 <= m100 <= 14:
        word = "часов"
    elif m10 == 1:
        word = "час"
    elif 2 <= m10 <= 4:
        word = "часа"
    else:
        word = "часов"
    return f"{val} {word}"


def _coerce(key: str, raw) -> object:
    if key in ("strict_route", "run_in_background"):
        if isinstance(raw, bool):
            return raw
        return str(raw).strip().lower() in ("1", "true", "yes", "on")
    if key == "auto_update_hours":
        try:
            return max(0, int(raw))
        except (TypeError, ValueError):
            return DEFAULT_SETTINGS[key]
    if key == "dns_resolve_mode":
        v = str(raw or "").strip().lower()
        return v if v in DNS_RESOLVE_MODES else DEFAULT_SETTINGS[key]
    if key == "tun_stack":
        v = str(raw or "").strip().lower()
        return v if v in TUN_STACKS else DEFAULT_SETTINGS[key]
    if key == "ipv6_mode":
        v = str(raw or "").strip().lower()
        return v if v in IPV6_MODES else DEFAULT_SETTINGS[key]
    if key == "log_level":
        v = str(raw or "").strip().lower()
        return v if v in LOG_LEVELS else DEFAULT_SETTINGS[key]
    if key in ("vpn_dns", "direct_dns"):
        v = str(raw or "").strip()
        if not v or any(c.isspace() for c in v):
            return DEFAULT_SETTINGS[key]
        try:
            ipaddress.ip_address(v)
            return v
        except ValueError:
            pass
        if v.lower().startswith("https://"):
            u = urlparse(v)
            if u.hostname:
                return v
        return DEFAULT_SETTINGS[key]
    v = str(raw or "").strip()
    return v if v else DEFAULT_SETTINGS[key]


def get_settings(db_path: Path | str | None = None) -> dict:
    out = dict(DEFAULT_SETTINGS)
    for key in DEFAULT_SETTINGS:
        raw = db.get_kv(f"setting_{key}", None, db_path=db_path)
        if raw is not None:
            out[key] = _coerce(key, raw)
    return out


def set_setting(key: str, value, db_path: Path | str | None = None):
    if key not in DEFAULT_SETTINGS:
        raise ValueError(f"Unknown setting: {key}")
    coerced = _coerce(key, value)
    if isinstance(coerced, bool):
        stored = "1" if coerced else "0"
    else:
        stored = str(coerced)
    db.set_kv(f"setting_{key}", stored, db_path=db_path)
