"""Xray outbound traffic counters & live speed tracker."""
import json
import re
import time
import urllib.request
from pathlib import Path

from .. import db
from ..paths import (
    LOCAL_METRICS_PORT,
    LOCAL_PROXY_HOST,
    find_singbox_bin,
    find_xray_bin,
    get_active_clash_port,
)

_USER_SUFFIX_RE = re.compile(r"\s*\([^)]*\)$")


def _strip_proc_name(process_path: str, process_name: str = "") -> str:
    raw_path = (process_path or "").strip()
    raw_name = _USER_SUFFIX_RE.sub("", (process_name or "").strip()).strip()
    base = Path(raw_path).name if raw_path else raw_name
    base = _USER_SUFFIX_RE.sub("", base).strip()
    if base.lower().endswith(".exe"):
        base = base[:-4]
    return base


def is_internal_core_process(process_path: str, process_name: str = "") -> bool:
    """Return True if connection belongs to xray or sing-box itself."""
    base = _strip_proc_name(process_path, process_name).lower()
    if base in ("xray", "sing-box"):
        return True
    raw_path = (process_path or "").strip()
    if raw_path:
        try:
            resolved = str(Path(raw_path).resolve())
            for getter in (find_xray_bin, find_singbox_bin):
                b = getter()
                if b and resolved == str(Path(b).resolve()):
                    return True
        except OSError:
            pass
    return False


def parse_xray_vars(payload: dict) -> tuple[int, int] | None:
    """Safely read (uplink, downlink) from Xray /debug/vars JSON payload."""
    if not isinstance(payload, dict):
        return None
    stats = payload.get("stats")
    if not isinstance(stats, dict):
        return None
    outbound = stats.get("outbound")
    if not isinstance(outbound, dict):
        return None
    proxy = outbound.get("proxy")
    if not isinstance(proxy, dict):
        return None
    if "uplink" not in proxy and "downlink" not in proxy:
        return None
    try:
        up = max(0, int(proxy.get("uplink") or 0))
        down = max(0, int(proxy.get("downlink") or 0))
        return (up, down)
    except (TypeError, ValueError):
        return None


def fetch_xray_counters(
    host: str = LOCAL_PROXY_HOST,
    port: int = LOCAL_METRICS_PORT,
    timeout: float = 0.25,
) -> tuple[int, int] | None:
    """Fetch outbound proxy counters from Xray metrics endpoint."""
    url = f"http://{host}:{port}/debug/vars"
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    try:
        with opener.open(url, timeout=timeout) as resp:
            payload = json.loads(resp.read().decode("utf-8"))
        return parse_xray_vars(payload)
    except Exception:
        return None


class TrafficTracker:
    """Tracks per-server byte deltas (handling xray restarts) and live speed."""

    def __init__(self):
        self.last_server_key: str = ""
        self.last_up: int | None = None
        self.last_down: int | None = None
        self.last_ts: float | None = None
        self.up_bps: float = 0.0
        self.down_bps: float = 0.0

    def reset(self):
        self.last_server_key = ""
        self.last_up = None
        self.last_down = None
        self.last_ts = None
        self.up_bps = 0.0
        self.down_bps = 0.0

    def start_session(self, server_key: str, now: float | None = None):
        """Initialize baseline at (0, 0) for a freshly started Xray instance."""
        self.last_server_key = server_key
        self.last_up = 0
        self.last_down = 0
        self.last_ts = time.monotonic() if now is None else float(now)
        self.up_bps = 0.0
        self.down_bps = 0.0

    def poll(
        self,
        server_key: str,
        remarks: str,
        sub_id: str,
        counters: tuple[int, int] | None = None,
        db_path: Path | str | None = None,
        now: float | None = None,
    ) -> tuple[float, float]:
        if not server_key:
            self.reset()
            return (0.0, 0.0)
        if counters is None:
            counters = fetch_xray_counters()
        if counters is None:
            return (self.up_bps, self.down_bps)
        cur_up = max(0, int(counters[0] or 0))
        cur_down = max(0, int(counters[1] or 0))
        ts = time.monotonic() if now is None else float(now)

        if (
            self.last_server_key != server_key
            or self.last_up is None
            or self.last_down is None
            or self.last_ts is None
        ):
            self.last_server_key = server_key
            self.last_up = cur_up
            self.last_down = cur_down
            self.last_ts = ts
            self.up_bps = 0.0
            self.down_bps = 0.0
            return (0.0, 0.0)

        du = cur_up - self.last_up if cur_up >= self.last_up else cur_up
        dd = cur_down - self.last_down if cur_down >= self.last_down else cur_down
        dt = max(0.0, ts - self.last_ts)

        if du > 0 or dd > 0:
            db.add_traffic(server_key, remarks, sub_id, du, dd, db_path=db_path)

        if dt > 0:
            self.up_bps = du / dt
            self.down_bps = dd / dt
        else:
            self.up_bps = 0.0
            self.down_bps = 0.0

        self.last_up = cur_up
        self.last_down = cur_down
        self.last_ts = ts
        return (self.up_bps, self.down_bps)


def normalize_app_name(process_path: str, process_name: str = "") -> str:
    """Group multi-process Linux apps into friendly display names."""
    raw_path = (process_path or "").strip()
    raw_name = _USER_SUFFIX_RE.sub("", (process_name or "").strip()).strip()
    low_path = raw_path.lower()
    low_name = raw_name.lower()
    base = _strip_proc_name(raw_path, raw_name)
    low_base = base.lower()
    hay = f"{low_path} {low_name}".strip()
    if not hay:
        return "Другое"
    if any(k in hay for k in ("firefox", "web content", "isolated web co", "socket process")):
        return "Firefox"
    if "brave" in hay:
        return "Brave"
    if any(k in hay for k in ("google-chrome", "chromium", "chrome")):
        return "Chromium"
    if any(k in hay for k in ("antigravity", "language_server")):
        return "Antigravity"
    if any(k in hay for k in ("telegram", "materialgram", "ayugram")):
        return "Telegram"
    if "steam" in hay:
        return "Steam"
    if any(k in hay for k in ("discord", "vesktop")):
        return "Discord"
    if low_base in ("code", "code-oss", "vscodium") or any(k in hay for k in ("visual-studio-code", "vscode", "vscodium", "code-oss")):
        return "VS Code"
    if low_base == "cs2" or "/cs2" in low_path:
        return "CS2"
    if "factorio" in hay:
        return "Factorio"
    return base or "Другое"


def fetch_singbox_connections(
    host: str = LOCAL_PROXY_HOST,
    port: int | None = None,
    timeout: float = 0.25,
) -> list[dict] | None:
    """Fetch active sing-box connections from Clash API /connections."""
    actual_port = get_active_clash_port() if port is None else int(port)
    url = f"http://{host}:{actual_port}/connections"
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    try:
        with opener.open(url, timeout=timeout) as resp:
            payload = json.loads(resp.read().decode("utf-8"))
        if not isinstance(payload, dict):
            return None
        conns = payload.get("connections")
        if conns is None:
            return []
        return conns if isinstance(conns, list) else None
    except Exception:
        return None


class AppTrafficTracker:
    """Tracks per-connection byte deltas and aggregates them by grouped app name."""

    def __init__(self):
        self._last: dict[str, tuple[int, int]] = {}

    def reset(self):
        self._last.clear()

    def poll(
        self,
        connections: list[dict] | None,
        db_path: Path | str | None = None,
    ) -> dict[str, tuple[int, int]]:
        if connections is None:
            return {}
        seen: dict[str, tuple[int, int]] = {}
        deltas: dict[str, list[int]] = {}
        for conn in connections:
            if not isinstance(conn, dict):
                continue
            cid = str(conn.get("id") or "")
            if not cid:
                continue
            up = max(0, int(conn.get("upload") or 0))
            down = max(0, int(conn.get("download") or 0))
            prev = self._last.get(cid)
            du = (up - prev[0]) if (prev is not None and up >= prev[0]) else up
            dd = (down - prev[1]) if (prev is not None and down >= prev[1]) else down
            seen[cid] = (up, down)
            if du > 0 or dd > 0:
                meta = conn.get("metadata") if isinstance(conn.get("metadata"), dict) else {}
                p_path = str(meta.get("processPath") or "")
                p_name = str(meta.get("process") or "")
                if is_internal_core_process(p_path, p_name):
                    continue
                app = normalize_app_name(p_path, p_name)
                acc = deltas.get(app)
                if acc is None:
                    deltas[app] = [du, dd]
                else:
                    acc[0] += du
                    acc[1] += dd
        self._last = seen
        for app, (du, dd) in deltas.items():
            db.add_app_traffic(app, du, dd, db_path=db_path)
        return {app: (v[0], v[1]) for app, v in deltas.items()}
