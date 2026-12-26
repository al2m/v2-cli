"""URI parsers and subscription metadata helpers for v2c."""
import base64
import ipaddress
import json
import re
from urllib.parse import parse_qs, unquote, urlparse

_HOST_RE = re.compile(r"^[A-Za-z0-9.-]+$")


def _b64_decode(val: str) -> str:
    s = val.strip().replace("-", "+").replace("_", "/")
    pad = (-len(s)) % 4
    if pad:
        s += "=" * pad
    return base64.b64decode(s).decode("utf-8", errors="replace")


def is_dummy_node(host: str, port: int) -> bool:
    try:
        p = int(port or 0)
    except (ValueError, TypeError):
        return True
    if p <= 1 or p > 65535:
        return True
    h = (host or "").strip().lower()
    if not h:
        return True
    try:
        ip = ipaddress.ip_address(h)
        return ip.is_unspecified or ip.is_loopback
    except ValueError:
        pass
    if "." not in h or h.startswith(".") or h.endswith(".") or ".." in h:
        return True
    if not _HOST_RE.match(h):
        return True
    return any(not lbl or lbl.startswith("-") or lbl.endswith("-") for lbl in h.split("."))


def parse_userinfo(hdr: str) -> dict:
    out = {"upload": 0, "download": 0, "total": 0, "expire": 0}
    if not hdr:
        return out
    for part in str(hdr).split(";"):
        if "=" not in part:
            continue
        k, v = part.split("=", 1)
        k = k.strip().lower()
        if k in out:
            try:
                out[k] = int(float(v.strip()))
            except ValueError:
                pass
    return out


def decode_profile_title(raw: str) -> str:
    if not raw:
        return ""
    s = str(raw).strip()
    if s.lower().startswith("base64:"):
        try:
            s = _b64_decode(s[7:]).strip()
        except Exception:
            pass
    if "%" in s:
        try:
            s = unquote(s)
        except Exception:
            pass
    return s.strip()


def _base_server(protocol: str, host: str, port: int, remarks: str) -> dict:
    return {
        "remarks": (remarks or f"{host}:{port}").strip(),
        "is_header": is_dummy_node(host, port),
        "protocol": protocol,
        "address": host or "",
        "port": int(port or 0),
        "uuid": "",
        "encryption": "none",
        "flow": "",
        "network": "tcp",
        "security": "none",
        "sni": "",
        "alpn": "",
        "fp": "chrome",
        "pbk": "",
        "sid": "",
        "spx": "",
        "path": "",
        "host": "",
        "mode": "",
        "service_name": "",
        "authority": "",
        "extra": "",
        "allow_insecure": False,
        "method": "",
    }


def _q(params: dict[str, list[str]], key: str, default: str = "") -> str:
    vals = params.get(key)
    return vals[0] if vals else default


def _split_hostport(hostport: str) -> tuple[str, int]:
    hp = hostport.strip()
    if hp.startswith("["):
        end = hp.find("]")
        if end != -1:
            host = hp[1:end]
            rest = hp[end + 1 :]
            port = int(rest[1:]) if rest.startswith(":") and rest[1:].isdigit() else 0
            return host, port
    if ":" in hp:
        host, p = hp.rsplit(":", 1)
        return host, int(p) if p.isdigit() else 0
    return hp, 0


def parse_vless_uri(line: str) -> dict | None:
    s = line.strip()
    if not s.lower().startswith("vless://"):
        return None
    try:
        u = urlparse(s)
        host, port = u.hostname or "", u.port or 0
    except ValueError:
        return None
    if not host or port <= 0:
        hp = u.netloc.rsplit("@", 1)[-1]
        host, port = _split_hostport(hp)
    params = parse_qs(u.query)
    remarks = unquote(u.fragment or "").strip()
    srv = _base_server("vless", host, port, remarks)
    srv["uuid"] = unquote(u.username or "")
    srv["encryption"] = _q(params, "encryption", "none") or "none"
    srv["flow"] = _q(params, "flow")
    srv["network"] = (_q(params, "type", "tcp") or "tcp").lower()
    srv["security"] = (_q(params, "security", "none") or "none").lower()
    srv["sni"] = _q(params, "sni") or host
    srv["alpn"] = _q(params, "alpn")
    srv["fp"] = _q(params, "fp", "chrome") or "chrome"
    srv["pbk"] = _q(params, "pbk")
    srv["sid"] = _q(params, "sid")
    srv["spx"] = _q(params, "spx")
    srv["path"] = _q(params, "path")
    srv["host"] = _q(params, "host")
    srv["mode"] = _q(params, "mode")
    srv["service_name"] = _q(params, "serviceName") or _q(params, "service_name")
    srv["authority"] = _q(params, "authority")
    srv["extra"] = _q(params, "extra")
    srv["allow_insecure"] = _q(params, "allowInsecure", _q(params, "insecure")).lower() in (
        "1",
        "true",
    )
    return srv


def parse_trojan_uri(line: str) -> dict | None:
    s = line.strip()
    if not s.lower().startswith("trojan://"):
        return None
    try:
        u = urlparse(s)
        host, port = u.hostname or "", u.port or 0
    except ValueError:
        return None
    if not host or port <= 0:
        host, port = _split_hostport(u.netloc.rsplit("@", 1)[-1])
    params = parse_qs(u.query)
    remarks = unquote(u.fragment or "").strip()
    srv = _base_server("trojan", host, port, remarks)
    srv["uuid"] = unquote(u.username or "")
    srv["network"] = (_q(params, "type", "tcp") or "tcp").lower()
    srv["security"] = (_q(params, "security", "tls") or "tls").lower()
    srv["sni"] = _q(params, "sni") or _q(params, "peer") or host
    srv["alpn"] = _q(params, "alpn")
    srv["fp"] = _q(params, "fp", "chrome") or "chrome"
    srv["pbk"] = _q(params, "pbk")
    srv["sid"] = _q(params, "sid")
    srv["spx"] = _q(params, "spx")
    srv["path"] = _q(params, "path")
    srv["host"] = _q(params, "host")
    srv["mode"] = _q(params, "mode")
    srv["service_name"] = _q(params, "serviceName") or _q(params, "service_name")
    srv["authority"] = _q(params, "authority")
    srv["allow_insecure"] = _q(params, "allowInsecure", _q(params, "insecure")).lower() in (
        "1",
        "true",
    )
    return srv


def parse_ss_uri(line: str) -> dict | None:
    s = line.strip()
    if not s.lower().startswith("ss://"):
        return None
    rest = s[5:]
    remarks = ""
    if "#" in rest:
        rest, frag = rest.split("#", 1)
        remarks = unquote(frag).strip()
    if "?" in rest:
        rest, _query = rest.split("?", 1)
    method = ""
    password = ""
    host = ""
    port = 0
    if "@" in rest:
        userinfo, hostport = rest.rsplit("@", 1)
        host, port = _split_hostport(hostport)
        ui = unquote(userinfo)
        if ":" not in ui:
            try:
                ui = _b64_decode(ui)
            except Exception:
                return None
        if ":" in ui:
            method, password = ui.split(":", 1)
    else:
        try:
            decoded = _b64_decode(rest)
        except Exception:
            return None
        if "@" not in decoded:
            return None
        userinfo, hostport = decoded.rsplit("@", 1)
        host, port = _split_hostport(hostport)
        if ":" in userinfo:
            method, password = userinfo.split(":", 1)
    if not host or port <= 0:
        return None
    srv = _base_server("shadowsocks", host, port, remarks)
    srv["method"] = method.strip()
    srv["uuid"] = password
    return srv


def parse_vmess_uri(line: str) -> dict | None:
    s = line.strip()
    if not s.lower().startswith("vmess://"):
        return None
    try:
        data = json.loads(_b64_decode(s[8:]))
    except Exception:
        return None
    if not isinstance(data, dict):
        return None
    host = str(data.get("add") or "").strip()
    try:
        port = int(data.get("port") or 0)
    except (ValueError, TypeError):
        port = 0
    remarks = str(data.get("ps") or "").strip()
    srv = _base_server("vmess", host, port, remarks)
    srv["uuid"] = str(data.get("id") or "")
    srv["encryption"] = str(data.get("scy") or "auto")
    srv["network"] = str(data.get("net") or "tcp").lower()
    tls = str(data.get("tls") or "none").lower()
    srv["security"] = tls if tls else "none"
    srv["sni"] = str(data.get("sni") or data.get("host") or host)
    srv["alpn"] = str(data.get("alpn") or "")
    srv["fp"] = str(data.get("fp") or "chrome")
    srv["path"] = str(data.get("path") or "")
    srv["host"] = str(data.get("host") or "")
    srv["mode"] = str(data.get("type") or "")
    return srv


def parse_uri(line: str) -> dict | None:
    s = (line or "").strip()
    if not s or s.startswith("#"):
        return None
    low = s.lower()
    if low.startswith("vless://"):
        return parse_vless_uri(s)
    if low.startswith("trojan://"):
        return parse_trojan_uri(s)
    if low.startswith("ss://"):
        return parse_ss_uri(s)
    if low.startswith("vmess://"):
        return parse_vmess_uri(s)
    return None


def parse_sub_body(body: str) -> list[dict]:
    text = (body or "").strip()
    if not text:
        return []
    lines = [ln.strip() for ln in text.splitlines() if ln.strip()]
    if not any("://" in ln for ln in lines):
        try:
            decoded = _b64_decode("".join(lines))
            lines = [ln.strip() for ln in decoded.splitlines() if ln.strip()]
        except Exception:
            pass
    servers = []
    for ln in lines:
        srv = parse_uri(ln)
        if srv is not None:
            servers.append(srv)
    return servers
