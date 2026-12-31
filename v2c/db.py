"""Unified SQLite3 storage for v2c (kv, subscriptions, servers)."""
import os
import sqlite3
import time
import uuid
from contextlib import contextmanager
from pathlib import Path

from .paths import DB_FILE, ensure_dirs

SCHEMA_SQL = """
CREATE TABLE IF NOT EXISTS kv (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS subscriptions (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL DEFAULT '',
    url TEXT NOT NULL DEFAULT '',
    user_agent TEXT NOT NULL DEFAULT 'v2rayN/7.15',
    hwid TEXT NOT NULL DEFAULT '',
    title TEXT NOT NULL DEFAULT '',
    upload INTEGER NOT NULL DEFAULT 0,
    download INTEGER NOT NULL DEFAULT 0,
    total INTEGER NOT NULL DEFAULT 0,
    expire INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0,
    sort_order INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS servers (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    sub_id TEXT NOT NULL REFERENCES subscriptions(id) ON DELETE CASCADE,
    pos INTEGER NOT NULL DEFAULT 0,
    remarks TEXT NOT NULL DEFAULT '',
    is_header INTEGER NOT NULL DEFAULT 0,
    protocol TEXT NOT NULL DEFAULT 'vless',
    address TEXT NOT NULL DEFAULT '',
    port INTEGER NOT NULL DEFAULT 0,
    uuid TEXT NOT NULL DEFAULT '',
    encryption TEXT NOT NULL DEFAULT 'none',
    flow TEXT NOT NULL DEFAULT '',
    network TEXT NOT NULL DEFAULT 'tcp',
    security TEXT NOT NULL DEFAULT 'none',
    sni TEXT NOT NULL DEFAULT '',
    alpn TEXT NOT NULL DEFAULT '',
    fp TEXT NOT NULL DEFAULT 'chrome',
    pbk TEXT NOT NULL DEFAULT '',
    sid TEXT NOT NULL DEFAULT '',
    spx TEXT NOT NULL DEFAULT '',
    path TEXT NOT NULL DEFAULT '',
    host TEXT NOT NULL DEFAULT '',
    mode TEXT NOT NULL DEFAULT '',
    service_name TEXT NOT NULL DEFAULT '',
    authority TEXT NOT NULL DEFAULT '',
    extra TEXT NOT NULL DEFAULT '',
    allow_insecure INTEGER NOT NULL DEFAULT 0,
    method TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS traffic_stats (
    server_key TEXT PRIMARY KEY,
    remarks TEXT NOT NULL DEFAULT '',
    sub_id TEXT NOT NULL DEFAULT '',
    up_bytes INTEGER NOT NULL DEFAULT 0,
    down_bytes INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS app_traffic (
    app_name TEXT PRIMARY KEY,
    up_bytes INTEGER NOT NULL DEFAULT 0,
    down_bytes INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS bypass_profiles (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL DEFAULT '',
    mode TEXT NOT NULL DEFAULT '',
    sort_order INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS bypass_exceptions (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    profile_id INTEGER NOT NULL REFERENCES bypass_profiles(id) ON DELETE CASCADE,
    pos INTEGER NOT NULL DEFAULT 0,
    name TEXT NOT NULL DEFAULT '',
    action TEXT NOT NULL DEFAULT 'direct',
    apps TEXT NOT NULL DEFAULT '',
    targets TEXT NOT NULL DEFAULT '',
    updated_at INTEGER NOT NULL DEFAULT 0
);
"""

_INIT_DONE: set[Path] = set()

SERVER_COLS = (
    "sub_id", "pos", "remarks", "is_header", "protocol", "address", "port",
    "uuid", "encryption", "flow", "network", "security", "sni", "alpn", "fp",
    "pbk", "sid", "spx", "path", "host", "mode", "service_name", "authority",
    "extra", "allow_insecure", "method",
)


def _resolve_db(db_path: Path | str | None = None) -> Path:
    if db_path is not None:
        p = Path(db_path)
        p.parent.mkdir(parents=True, exist_ok=True)
        return p
    ensure_dirs()
    return DB_FILE


@contextmanager
def get_conn(db_path: Path | str | None = None):
    p = _resolve_db(db_path)
    con = sqlite3.connect(str(p), timeout=10)
    con.row_factory = sqlite3.Row
    con.execute("PRAGMA journal_mode=WAL")
    con.execute("PRAGMA foreign_keys=ON")
    try:
        yield con
        con.commit()
    except Exception:
        con.rollback()
        raise
    finally:
        con.close()


def insert_servers(con: sqlite3.Connection, sub_id: str, servers: list[dict]):
    con.execute("DELETE FROM servers WHERE sub_id = ?", (sub_id,))
    sql = f"INSERT INTO servers ({', '.join(SERVER_COLS)}) VALUES ({', '.join('?' for _ in SERVER_COLS)})"
    rows = []
    for pos, s in enumerate(servers):
        uid = s.get("uuid") if s.get("uuid") is not None else s.get("id", "")
        rows.append((
            sub_id, pos, str(s.get("remarks", "")), int(bool(s.get("is_header"))),
            str(s.get("protocol", "vless")), str(s.get("address", "")), int(s.get("port") or 0),
            str(uid), str(s.get("encryption", "none")), str(s.get("flow", "")),
            str(s.get("network", "tcp")), str(s.get("security", "none")),
            str(s.get("sni", "")), str(s.get("alpn", "")), str(s.get("fp", "chrome")),
            str(s.get("pbk", "")), str(s.get("sid", "")), str(s.get("spx", "")),
            str(s.get("path", "")), str(s.get("host", "")), str(s.get("mode", "")),
            str(s.get("service_name", "")), str(s.get("authority", "")),
            str(s.get("extra", "")), int(bool(s.get("allow_insecure"))), str(s.get("method", "")),
        ))
    if rows:
        con.executemany(sql, rows)


def init_db(db_path: Path | str | None = None, migrate: bool = False):
    del migrate  # kept unused for signature compatibility
    resolved = _resolve_db(db_path).resolve()
    if resolved in _INIT_DONE and resolved.exists():
        return
    with get_conn(resolved) as con:
        con.executescript(SCHEMA_SQL)
        for k, v in (("mode", "tun"), ("hwid_enabled", "1")):
            con.execute("INSERT OR IGNORE INTO kv (key, value) VALUES (?, ?)", (k, v))
        row = con.execute("SELECT value FROM kv WHERE key='hwid'").fetchone()
        if not row or not row["value"]:
            con.execute("INSERT OR REPLACE INTO kv (key, value) VALUES ('hwid', ?)", (str(uuid.uuid4()),))
        bp_cnt = con.execute("SELECT COUNT(*) FROM bypass_profiles").fetchone()[0]
        if bp_cnt == 0:
            now = int(time.time())
            cur = con.execute(
                "INSERT INTO bypass_profiles (name, mode, sort_order, updated_at) VALUES (?, ?, ?, ?)",
                ("allVPN", "tunnel", 0, now),
            )
            vpn_id = int(cur.lastrowid)
            con.execute(
                "INSERT INTO bypass_profiles (name, mode, sort_order, updated_at) VALUES (?, ?, ?, ?)",
                ("allDIRECT", "direct", 1, now),
            )
            arow = con.execute("SELECT value FROM kv WHERE key='active_bypass_profile_id'").fetchone()
            if not arow or not arow["value"]:
                con.execute(
                    "INSERT OR REPLACE INTO kv (key, value) VALUES ('active_bypass_profile_id', ?)",
                    (str(vpn_id),),
                )
    try:
        os.chmod(resolved, 0o600)
    except OSError:
        pass
    _INIT_DONE.add(resolved)


def get_kv(key: str, default: str | None = None, db_path: Path | str | None = None) -> str | None:
    init_db(db_path)
    with get_conn(db_path) as con:
        row = con.execute("SELECT value FROM kv WHERE key=?", (key,)).fetchone()
        return row["value"] if row else default


def set_kv(key: str, value: str, db_path: Path | str | None = None):
    init_db(db_path)
    with get_conn(db_path) as con:
        con.execute("INSERT OR REPLACE INTO kv (key, value) VALUES (?, ?)", (key, str(value)))


def get_hwid_settings(db_path: Path | str | None = None) -> dict:
    init_db(db_path)
    with get_conn(db_path) as con:
        rows = dict(con.execute("SELECT key, value FROM kv WHERE key IN ('hwid','hwid_enabled')").fetchall())
    return {
        "hwid": rows.get("hwid", ""),
        "enabled": rows.get("hwid_enabled", "1") == "1",
    }


def set_hwid(val: str, db_path: Path | str | None = None):
    set_kv("hwid", val.strip(), db_path=db_path)


def regen_hwid(db_path: Path | str | None = None) -> str:
    new_id = str(uuid.uuid4())
    set_kv("hwid", new_id, db_path=db_path)
    return new_id


def toggle_hwid(db_path: Path | str | None = None) -> bool:
    cur = get_hwid_settings(db_path=db_path)["enabled"]
    set_kv("hwid_enabled", "0" if cur else "1", db_path=db_path)
    return not cur


def add_traffic(
    server_key: str,
    remarks: str,
    sub_id: str,
    up_delta: int,
    down_delta: int,
    db_path: Path | str | None = None,
):
    if not server_key:
        return
    du = max(0, int(up_delta or 0))
    dd = max(0, int(down_delta or 0))
    if du == 0 and dd == 0:
        return
    init_db(db_path)
    now = int(time.time())
    with get_conn(db_path) as con:
        con.execute(
            """
            INSERT INTO traffic_stats (server_key, remarks, sub_id, up_bytes, down_bytes, updated_at)
            VALUES (?, ?, ?, ?, ?, ?)
            ON CONFLICT(server_key) DO UPDATE SET
                remarks = excluded.remarks,
                sub_id = excluded.sub_id,
                up_bytes = traffic_stats.up_bytes + excluded.up_bytes,
                down_bytes = traffic_stats.down_bytes + excluded.down_bytes,
                updated_at = excluded.updated_at
            """,
            (str(server_key), str(remarks or ""), str(sub_id or ""), du, dd, now),
        )


def list_traffic_stats(limit: int = 15, db_path: Path | str | None = None) -> list[dict]:
    init_db(db_path)
    with get_conn(db_path) as con:
        rows = con.execute(
            """
            SELECT server_key, remarks, sub_id, up_bytes, down_bytes, updated_at
            FROM traffic_stats
            ORDER BY (up_bytes + down_bytes) DESC, updated_at DESC
            LIMIT ?
            """,
            (max(1, int(limit)),),
        ).fetchall()
    return [dict(r) for r in rows]


def clear_traffic_stats(db_path: Path | str | None = None):
    init_db(db_path)
    with get_conn(db_path) as con:
        con.execute("DELETE FROM traffic_stats")


def add_app_traffic(
    app_name: str,
    up_delta: int,
    down_delta: int,
    db_path: Path | str | None = None,
):
    if not app_name:
        return
    du = max(0, int(up_delta or 0))
    dd = max(0, int(down_delta or 0))
    if du == 0 and dd == 0:
        return
    init_db(db_path)
    now = int(time.time())
    with get_conn(db_path) as con:
        con.execute(
            """
            INSERT INTO app_traffic (app_name, up_bytes, down_bytes, updated_at)
            VALUES (?, ?, ?, ?)
            ON CONFLICT(app_name) DO UPDATE SET
                up_bytes = app_traffic.up_bytes + excluded.up_bytes,
                down_bytes = app_traffic.down_bytes + excluded.down_bytes,
                updated_at = excluded.updated_at
            """,
            (str(app_name), du, dd, now),
        )


def list_app_traffic(limit: int = 50, db_path: Path | str | None = None) -> list[dict]:
    init_db(db_path)
    with get_conn(db_path) as con:
        rows = con.execute(
            """
            SELECT app_name, up_bytes, down_bytes, updated_at
            FROM app_traffic
            ORDER BY (up_bytes + down_bytes) DESC, updated_at DESC
            LIMIT ?
            """,
            (max(1, int(limit)),),
        ).fetchall()
    return [dict(r) for r in rows]


def clear_app_traffic(db_path: Path | str | None = None):
    init_db(db_path)
    with get_conn(db_path) as con:
        con.execute("DELETE FROM app_traffic")


def _load_exceptions(con: sqlite3.Connection, profile_id: int) -> list[dict]:
    rows = con.execute(
        "SELECT id, profile_id, pos, name, action, apps, targets, updated_at "
        "FROM bypass_exceptions WHERE profile_id=? ORDER BY pos ASC, id ASC",
        (int(profile_id),),
    ).fetchall()
    return [dict(r) for r in rows]


def list_bypass_profiles(db_path: Path | str | None = None) -> list[dict]:
    init_db(db_path)
    with get_conn(db_path) as con:
        rows = con.execute(
            "SELECT id, name, mode, sort_order, updated_at "
            "FROM bypass_profiles ORDER BY sort_order ASC, id ASC"
        ).fetchall()
        out = []
        for r in rows:
            d = dict(r)
            d["exceptions"] = _load_exceptions(con, d["id"])
            out.append(d)
        return out


def get_bypass_profile(pid: int, db_path: Path | str | None = None) -> dict | None:
    init_db(db_path)
    with get_conn(db_path) as con:
        r = con.execute(
            "SELECT id, name, mode, sort_order, updated_at FROM bypass_profiles WHERE id=?",
            (int(pid),),
        ).fetchone()
        if not r:
            return None
        d = dict(r)
        d["exceptions"] = _load_exceptions(con, d["id"])
        return d


def create_bypass_profile(name: str = "", mode: str = "", db_path: Path | str | None = None) -> int:
    init_db(db_path)
    m = mode if mode in ("", "tunnel", "direct") else ""
    now = int(time.time())
    with get_conn(db_path) as con:
        order = con.execute("SELECT COALESCE(MAX(sort_order), -1) + 1 FROM bypass_profiles").fetchone()[0]
        cur = con.execute(
            "INSERT INTO bypass_profiles (name, mode, sort_order, updated_at) VALUES (?, ?, ?, ?)",
            (str(name or ""), m, int(order), now),
        )
        return int(cur.lastrowid)


def update_bypass_profile(
    pid: int,
    name: str | None = None,
    mode: str | None = None,
    db_path: Path | str | None = None,
):
    init_db(db_path)
    sets, vals = [], []
    if name is not None:
        sets.append("name=?")
        vals.append(str(name))
    if mode is not None:
        sets.append("mode=?")
        vals.append(mode if mode in ("", "tunnel", "direct") else "")
    if not sets:
        return
    sets.append("updated_at=?")
    vals.extend([int(time.time()), int(pid)])
    with get_conn(db_path) as con:
        con.execute(f"UPDATE bypass_profiles SET {', '.join(sets)} WHERE id=?", vals)


def delete_bypass_profile(pid: int, db_path: Path | str | None = None):
    init_db(db_path)
    with get_conn(db_path) as con:
        con.execute("DELETE FROM bypass_profiles WHERE id=?", (int(pid),))
        row = con.execute("SELECT value FROM kv WHERE key='active_bypass_profile_id'").fetchone()
        if row and row["value"] == str(int(pid)):
            con.execute("INSERT OR REPLACE INTO kv (key, value) VALUES ('active_bypass_profile_id', '')")


def get_active_bypass_profile_id(db_path: Path | str | None = None) -> int | None:
    raw = (get_kv("active_bypass_profile_id", "", db_path=db_path) or "").strip()
    if raw.isdigit():
        return int(raw)
    return None


def set_active_bypass_profile_id(pid: int | None, db_path: Path | str | None = None):
    set_kv("active_bypass_profile_id", "" if pid is None else str(int(pid)), db_path=db_path)


def get_active_bypass_profile(db_path: Path | str | None = None) -> dict | None:
    pid = get_active_bypass_profile_id(db_path=db_path)
    if pid is None:
        return None
    prof = get_bypass_profile(pid, db_path=db_path)
    if prof is None:
        set_active_bypass_profile_id(None, db_path=db_path)
    return prof


def create_bypass_exception(
    profile_id: int,
    name: str = "",
    action: str = "direct",
    apps: str = "",
    targets: str = "",
    db_path: Path | str | None = None,
) -> int:
    init_db(db_path)
    act = action if action in ("direct", "proxy") else "direct"
    now = int(time.time())
    with get_conn(db_path) as con:
        pos = con.execute(
            "SELECT COALESCE(MAX(pos), -1) + 1 FROM bypass_exceptions WHERE profile_id=?",
            (int(profile_id),),
        ).fetchone()[0]
        cur = con.execute(
            "INSERT INTO bypass_exceptions (profile_id, pos, name, action, apps, targets, updated_at) "
            "VALUES (?, ?, ?, ?, ?, ?, ?)",
            (int(profile_id), int(pos), str(name or ""), act, str(apps or ""), str(targets or ""), now),
        )
        return int(cur.lastrowid)


def update_bypass_exception(
    eid: int,
    name: str | None = None,
    action: str | None = None,
    apps: str | None = None,
    targets: str | None = None,
    db_path: Path | str | None = None,
):
    init_db(db_path)
    sets, vals = [], []
    if name is not None:
        sets.append("name=?")
        vals.append(str(name))
    if action is not None:
        sets.append("action=?")
        vals.append(action if action in ("direct", "proxy") else "direct")
    if apps is not None:
        sets.append("apps=?")
        vals.append(str(apps))
    if targets is not None:
        sets.append("targets=?")
        vals.append(str(targets))
    if not sets:
        return
    sets.append("updated_at=?")
    vals.extend([int(time.time()), int(eid)])
    with get_conn(db_path) as con:
        con.execute(f"UPDATE bypass_exceptions SET {', '.join(sets)} WHERE id=?", vals)


def delete_bypass_exception(eid: int, db_path: Path | str | None = None):
    init_db(db_path)
    with get_conn(db_path) as con:
        con.execute("DELETE FROM bypass_exceptions WHERE id=?", (int(eid),))
