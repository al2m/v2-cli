"""SQLite3-backed multi-subscription store for v2c."""
import platform
import socket
import ssl
import time
import urllib.parse
import urllib.request
import uuid
from pathlib import Path

from ..db import get_conn, get_hwid_settings, get_kv, init_db, insert_servers, set_kv
from ..paths import LOCAL_PROXY_HOST, LOCAL_PROXY_PORT
from .parsers import decode_profile_title, parse_sub_body, parse_userinfo

DEFAULT_UA = "v2rayN/7.15"


def _row_to_server(row) -> dict:
    d = dict(row)
    return {
        "remarks": d.get("remarks", ""),
        "is_header": bool(d.get("is_header")),
        "protocol": d.get("protocol", "vless"),
        "address": d.get("address", ""),
        "port": int(d.get("port") or 0),
        "uuid": d.get("uuid", ""),
        "encryption": d.get("encryption", "none"),
        "flow": d.get("flow", ""),
        "network": d.get("network", "tcp"),
        "security": d.get("security", "none"),
        "sni": d.get("sni", ""),
        "alpn": d.get("alpn", ""),
        "fp": d.get("fp", "chrome"),
        "pbk": d.get("pbk", ""),
        "sid": d.get("sid", ""),
        "spx": d.get("spx", ""),
        "path": d.get("path", ""),
        "host": d.get("host", ""),
        "mode": d.get("mode", ""),
        "service_name": d.get("service_name", ""),
        "authority": d.get("authority", ""),
        "extra": d.get("extra", ""),
        "allow_insecure": bool(d.get("allow_insecure")),
        "method": d.get("method", ""),
    }


def _port_open(host: str = LOCAL_PROXY_HOST, port: int = LOCAL_PROXY_PORT, timeout: float = 0.25) -> bool:
    try:
        with socket.create_connection((host, port), timeout=timeout):
            return True
    except OSError:
        return False


def _build_headers(sub: dict, db_path: Path | str | None = None) -> dict[str, str]:
    ua = (sub.get("user_agent") or DEFAULT_UA).strip() or DEFAULT_UA
    headers = {"User-Agent": ua}
    hw = get_hwid_settings(db_path=db_path)
    if hw.get("enabled"):
        hwid = (hw.get("hwid") or sub.get("hwid") or "").strip()
        if hwid:
            headers["x-hwid"] = hwid
            headers["x-device-os"] = "Linux"
            headers["x-ver-os"] = platform.release() or "6.0"
            headers["x-device-model"] = "PC"
    return headers


def _fetch_url(url: str, headers: dict[str, str], timeout: float = 8.0) -> tuple[str, dict]:
    ctx = ssl.create_default_context()
    req = urllib.request.Request(url, headers=headers)
    handlers = [urllib.request.HTTPSHandler(context=ctx)]
    try:
        opener = urllib.request.build_opener(*handlers)
        with opener.open(req, timeout=timeout) as resp:
            raw = resp.read().decode("utf-8", errors="replace")
            hdrs = {k.lower(): v for k, v in resp.headers.items()}
            return raw, hdrs
    except Exception as first_err:
        if not _port_open(LOCAL_PROXY_HOST, LOCAL_PROXY_PORT):
            raise first_err
        proxy_url = f"http://{LOCAL_PROXY_HOST}:{LOCAL_PROXY_PORT}"
        ph = urllib.request.ProxyHandler({"http": proxy_url, "https": proxy_url})
        opener = urllib.request.build_opener(ph, urllib.request.HTTPSHandler(context=ctx))
        with opener.open(req, timeout=timeout) as resp:
            raw = resp.read().decode("utf-8", errors="replace")
            hdrs = {k.lower(): v for k, v in resp.headers.items()}
            return raw, hdrs


def list_subscriptions(db_path: Path | str | None = None) -> list[dict]:
    init_db(db_path, migrate=db_path is None)
    with get_conn(db_path) as con:
        sub_rows = con.execute(
            "SELECT * FROM subscriptions ORDER BY sort_order, rowid"
        ).fetchall()
        srv_rows = con.execute(
            "SELECT * FROM servers ORDER BY sub_id, pos, id"
        ).fetchall()
    by_sub: dict[str, list[dict]] = {}
    for r in srv_rows:
        by_sub.setdefault(r["sub_id"], []).append(_row_to_server(r))
    out = []
    for r in sub_rows:
        d = dict(r)
        sid = str(d["id"])
        out.append({
            "id": sid,
            "name": d.get("name", ""),
            "url": d.get("url", ""),
            "user_agent": d.get("user_agent", DEFAULT_UA),
            "hwid": d.get("hwid", ""),
            "meta": {
                "title": d.get("title", ""),
                "upload": int(d.get("upload") or 0),
                "download": int(d.get("download") or 0),
                "total": int(d.get("total") or 0),
                "expire": int(d.get("expire") or 0),
                "updated_at": int(d.get("updated_at") or 0),
            },
            "servers": by_sub.get(sid, []),
        })
    return out


def get_active_sub_id(db_path: Path | str | None = None) -> str:
    val = get_kv("active_sub_id", "", db_path=db_path) or ""
    subs = list_subscriptions(db_path=db_path)
    if not subs:
        return ""
    if any(s["id"] == val for s in subs):
        return val
    return subs[0]["id"]


def set_active_sub_id(sub_id: str, db_path: Path | str | None = None):
    set_kv("active_sub_id", str(sub_id), db_path=db_path)


def _apply_fetched(con, sid: str, name_fallback: str, raw: str, hdrs: dict) -> int:
    servers = parse_sub_body(raw)
    info = parse_userinfo(hdrs.get("subscription-userinfo", ""))
    title = decode_profile_title(hdrs.get("profile-title", ""))
    now = int(time.time())
    con.execute(
        """UPDATE subscriptions
           SET title=?, upload=?, download=?, total=?, expire=?, updated_at=?,
               name=CASE WHEN name='' THEN ? ELSE name END
           WHERE id=?""",
        (
            title or name_fallback,
            info["upload"],
            info["download"],
            info["total"],
            info["expire"],
            now,
            title or name_fallback,
            sid,
        ),
    )
    if servers:
        insert_servers(con, sid, servers)
    return sum(1 for s in servers if not s.get("is_header"))


def update_subscription(
    sub_id: str | None = None, db_path: Path | str | None = None
) -> tuple[list[dict], int, list[str]]:
    subs = list_subscriptions(db_path=db_path)
    targets = [s for s in subs if (sub_id is None or s["id"] == sub_id)]
    errors: list[str] = []
    if sub_id is not None and not targets:
        return subs, 0, [f"Подписка не найдена: {sub_id}"]
    total_real = 0
    for sub in targets:
        url = (sub.get("url") or "").strip()
        if not url:
            if sub_id is not None:
                errors.append(f"{sub.get('name') or sub['id']}: пустой URL")
            continue
        try:
            headers = _build_headers(sub, db_path=db_path)
            raw, hdrs = _fetch_url(url, headers, timeout=8.0)
            with get_conn(db_path) as con:
                cnt = _apply_fetched(con, sub["id"], sub.get("name", ""), raw, hdrs)
            total_real += cnt
            if cnt == 0:
                errors.append(f"{sub.get('name') or sub['id']}: серверы не найдены")
        except Exception as exc:
            errors.append(f"{sub.get('name') or sub['id']}: {exc}")
    return list_subscriptions(db_path=db_path), total_real, errors


def add_subscription(
    url: str, name: str = "", db_path: Path | str | None = None
) -> tuple[dict, int]:
    clean_url = (url or "").strip()
    if not clean_url:
        raise ValueError("URL подписки пустой")
    parsed = urllib.parse.urlparse(clean_url)
    if parsed.scheme not in ("http", "https"):
        raise ValueError("Поддерживаются только http:// и https:// URL")
    init_db(db_path, migrate=db_path is None)
    hw = get_hwid_settings(db_path=db_path)
    sid = f"sub_{uuid.uuid4().hex[:8]}"
    fallback_name = name.strip() or parsed.netloc or "Подписка"
    tmp_sub = {"user_agent": DEFAULT_UA, "hwid": hw.get("hwid", "")}
    headers = _build_headers(tmp_sub, db_path=db_path)
    raw, hdrs = _fetch_url(clean_url, headers, timeout=8.0)
    servers = parse_sub_body(raw)
    info = parse_userinfo(hdrs.get("subscription-userinfo", ""))
    title = decode_profile_title(hdrs.get("profile-title", ""))
    final_name = name.strip() or title or fallback_name
    now = int(time.time())
    with get_conn(db_path) as con:
        max_ord = con.execute(
            "SELECT COALESCE(MAX(sort_order), -1) FROM subscriptions"
        ).fetchone()[0]
        con.execute(
            """INSERT INTO subscriptions
               (id, name, url, user_agent, hwid, title, upload, download, total, expire, updated_at, sort_order)
               VALUES (?,?,?,?,?,?,?,?,?,?,?,?)""",
            (
                sid, final_name, clean_url, DEFAULT_UA, hw.get("hwid", ""),
                title or final_name, info["upload"], info["download"],
                info["total"], info["expire"], now, int(max_ord) + 1,
            ),
        )
        insert_servers(con, sid, servers)
        con.execute(
            "INSERT OR REPLACE INTO kv (key, value) VALUES ('active_sub_id', ?)",
            (sid,),
        )
    real_cnt = sum(1 for s in servers if not s.get("is_header"))
    subs = list_subscriptions(db_path=db_path)
    created = next((s for s in subs if s["id"] == sid), subs[-1])
    return created, real_cnt


def delete_subscription(sub_id: str, db_path: Path | str | None = None):
    init_db(db_path, migrate=db_path is None)
    with get_conn(db_path) as con:
        con.execute("DELETE FROM servers WHERE sub_id = ?", (str(sub_id),))
        con.execute("DELETE FROM subscriptions WHERE id = ?", (str(sub_id),))
        cur = con.execute("SELECT value FROM kv WHERE key='active_sub_id'").fetchone()
        if cur and cur["value"] == str(sub_id):
            nxt = con.execute(
                "SELECT id FROM subscriptions ORDER BY sort_order, rowid LIMIT 1"
            ).fetchone()
            new_aid = str(nxt["id"]) if nxt else ""
            con.execute(
                "INSERT OR REPLACE INTO kv (key, value) VALUES ('active_sub_id', ?)",
                (new_aid,),
            )
