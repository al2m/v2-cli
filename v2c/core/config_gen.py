"""Standalone Xray & sing-box config generators for v2c."""
import ipaddress
import json
import os
import socket
from pathlib import Path
from urllib.parse import urlparse

from ..paths import (
    LOCAL_CLASH_PORT,
    LOCAL_METRICS_PORT,
    LOCAL_PROXY_HOST,
    LOCAL_PROXY_PORT,
    SINGBOX_CFG,
    TUN_ADDR,
    TUN_IFACE,
    XRAY_CFG,
    ensure_dirs,
    find_xray_bin,
    get_bin_dir,
)
from .bypass import build_singbox_bypass_rules
from .settings import DEFAULT_SETTINGS

COMMON_HOSTS = {
    "dns.google": ["8.8.8.8", "8.8.4.4", "2001:4860:4860::8888", "2001:4860:4860::8844"],
    "cloudflare-dns.com": ["104.16.249.249", "104.16.248.249", "2606:4700::6810:f8f9", "2606:4700::6810:f9f9"],
    "dns.cloudflare.com": ["162.159.61.8", "172.64.41.8", "2a06:98c1:52::8", "2803:f800:53::8"],
}


def _is_ip(host: str) -> bool:
    try:
        ipaddress.ip_address(host)
        return True
    except ValueError:
        return False


def resolve_server_ips(host: str) -> list[str]:
    """Resolve VPN server hostname to unique non-loopback IPv4/IPv6 strings."""
    clean = str(host or "").strip()
    if not clean:
        return []
    try:
        ip = ipaddress.ip_address(clean)
        return [] if (ip.is_loopback or ip.is_unspecified) else [str(ip)]
    except ValueError:
        pass
    try:
        infos = socket.getaddrinfo(clean, None, type=socket.SOCK_STREAM)
    except OSError:
        return []
    v4: list[str] = []
    v6: list[str] = []
    seen: set[str] = set()
    for info in infos:
        raw_ip = info[4][0]
        try:
            ip = ipaddress.ip_address(raw_ip)
        except ValueError:
            continue
        if ip.is_loopback or ip.is_unspecified:
            continue
        s = str(ip)
        if s in seen:
            continue
        seen.add(s)
        (v4 if ip.version == 4 else v6).append(s)
    return v4 + v6


def _ips_to_cidrs(ips: list[str]) -> list[str]:
    out: list[str] = []
    seen: set[str] = set()
    for raw in ips or []:
        try:
            ip = ipaddress.ip_address(str(raw).strip())
        except ValueError:
            continue
        cidr = f"{ip}/32" if ip.version == 4 else f"{ip}/128"
        if cidr not in seen:
            seen.add(cidr)
            out.append(cidr)
    return out


def _parse_json_obj(val) -> dict:
    if isinstance(val, dict):
        return val
    if not val:
        return {}
    try:
        obj = json.loads(val)
        return obj if isinstance(obj, dict) else {}
    except Exception:
        return {}


def build_outbound(server: dict) -> dict:
    """Build an Xray 26.9.9 outbound dict from a normalized server dict."""
    proto = str(server.get("protocol") or "vless").lower()
    net = str(server.get("network") or "tcp").lower()
    if net == "raw":
        net = "tcp"
    sec = str(server.get("security") or "none").lower()
    address = str(server.get("address") or "")
    port = int(server.get("port") or 0)
    secret = str(server.get("uuid") if server.get("uuid") is not None else server.get("id", ""))

    if proto == "vless":
        settings: dict = {
            "address": address,
            "port": port,
            "id": secret,
            "encryption": str(server.get("encryption") or "none"),
        }
        if server.get("flow"):
            settings["flow"] = str(server["flow"])
    elif proto == "trojan":
        settings = {"servers": [{"address": address, "port": port, "password": secret}]}
    elif proto == "shadowsocks":
        settings = {"servers": [{"address": address, "port": port,
                                 "method": str(server.get("method") or "aes-256-gcm"), "password": secret}]}
    elif proto == "vmess":
        settings = {"vnext": [{"address": address, "port": port,
                               "users": [{"id": secret, "alterId": 0, "security": str(server.get("encryption") or "auto")}]}]}
    else:
        raise ValueError(f"Unsupported protocol: {proto}")

    ss: dict = {"network": net, "security": sec}
    if sec == "tls":
        tls_s: dict = {"serverName": str(server.get("sni") or address)}
        alpn_raw = server.get("alpn") or ""
        if isinstance(alpn_raw, str) and alpn_raw.strip():
            tls_s["alpn"] = [x.strip() for x in alpn_raw.split(",") if x.strip()]
        elif isinstance(alpn_raw, list) and alpn_raw:
            tls_s["alpn"] = [str(x).strip() for x in alpn_raw if str(x).strip()]
        if server.get("fp"):
            tls_s["fingerprint"] = str(server["fp"])
        if server.get("allow_insecure"):
            tls_s["allowInsecure"] = True
        ss["tlsSettings"] = tls_s
    elif sec == "reality":
        ss["realitySettings"] = {
            "serverName": str(server.get("sni") or address),
            "fingerprint": str(server.get("fp") or "chrome"),
            "publicKey": str(server.get("pbk") or ""),
            "shortId": str(server.get("sid") or ""),
            "spiderX": str(server.get("spx") or ""),
        }

    if net == "grpc":
        gs: dict = {
            "serviceName": str(server.get("service_name") or server.get("path") or ""),
            "multiMode": str(server.get("mode") or "").lower() == "multi",
            "idle_timeout": 60, "health_check_timeout": 20,
            "permit_without_stream": False, "user_agent": "chrome",
        }
        if server.get("authority"):
            gs["authority"] = str(server["authority"])
        ss["grpcSettings"] = gs
    elif net == "xhttp":
        xs: dict = {"path": str(server.get("path") or "/"), "mode": str(server.get("mode") or "auto")}
        if server.get("host"):
            xs["host"] = str(server["host"])
        ex = _parse_json_obj(server.get("extra"))
        if ex:
            xs["extra"] = ex
        ss["xhttpSettings"] = xs
    elif net == "ws":
        ws: dict = {"path": str(server.get("path") or "/")}
        if server.get("host"):
            ws["headers"] = {"Host": str(server["host"])}
        ss["wsSettings"] = ws

    return {"tag": "proxy", "protocol": proto, "settings": settings, "streamSettings": ss, "mux": {"enabled": False}}


def build_xray_config(
    server: dict,
    out_path: Path | str | None = None,
    settings: dict | None = None,
    server_ips: list[str] | None = None,
) -> Path:
    """Generate a minimal standalone xray.json for the given server."""
    cfg_s = {**DEFAULT_SETTINGS, **(settings or {})}
    target = Path(out_path) if out_path else XRAY_CFG
    if out_path is None:
        ensure_dirs()
    else:
        target.parent.mkdir(parents=True, exist_ok=True)

    server_host = str(server.get("address") or "").strip()
    hosts = dict(COMMON_HOSTS)
    if server_host and not _is_ip(server_host) and server_ips:
        hosts[server_host] = list(server_ips)
    dns_servers: list = [
        {"address": "1.1.1.1", "domains": ["full:cloudflare-dns.com"], "skipFallback": True},
    ]
    routing_rules: list = []
    if server_host and not _is_ip(server_host):
        dns_servers.append({
            "address": "1.1.1.1",
            "domains": [f"full:{server_host}"],
            "skipFallback": True,
            "tag": "direct-dns-1",
        })
        routing_rules.append({"type": "field", "inboundTag": ["direct-dns-1"], "outboundTag": "direct"})
    dns_servers.append("https://cloudflare-dns.com/dns-query")
    routing_rules.append({"type": "field", "inboundTag": ["dns-module"], "outboundTag": "proxy"})

    direct_ob: dict = {"tag": "direct", "protocol": "freedom"}
    if cfg_s.get("ipv6_mode") == "ipv4_only":
        direct_ob["settings"] = {"domainStrategy": "UseIPv4"}

    cfg = {
        "log": {"loglevel": str(cfg_s.get("log_level") or "warning")},
        "stats": {},
        "metrics": {"listen": f"{LOCAL_PROXY_HOST}:{LOCAL_METRICS_PORT}"},
        "dns": {"hosts": hosts, "servers": dns_servers, "tag": "dns-module"},
        "inbounds": [{
            "tag": "mixed-in",
            "port": LOCAL_PROXY_PORT,
            "listen": LOCAL_PROXY_HOST,
            "protocol": "mixed",
            "sniffing": {"enabled": True, "destOverride": ["http", "tls"], "routeOnly": False},
            "settings": {"auth": "noauth", "udp": True, "allowTransparent": False},
        }],
        "outbounds": [
            build_outbound(server),
            direct_ob,
            {"tag": "block", "protocol": "blackhole"},
        ],
        "routing": {"domainStrategy": "AsIs", "rules": routing_rules},
        "policy": {
            "levels": {"0": {"connIdle": 300, "uplinkOnly": 0, "downlinkOnly": 0}},
            "system": {"statsOutboundUplink": True, "statsOutboundDownlink": True},
        },
    }
    target.write_text(json.dumps(cfg, indent=2, ensure_ascii=False), encoding="utf-8")
    try:
        os.chmod(target, 0o600)
    except OSError:
        pass
    return target


def _build_singbox_dns_server(raw: str, tag: str, detour: str | None = None) -> dict:
    s = str(raw or "").strip() or "1.1.1.1"
    if s.lower().startswith("https://"):
        u = urlparse(s)
        host = u.hostname or "cloudflare-dns.com"
        path = u.path or "/dns-query"
        srv: dict = {"server": host, "path": path, "type": "https", "tag": tag}
        if not _is_ip(host):
            srv["domain_resolver"] = "hosts-dns" if host in COMMON_HOSTS else "local-local"
    else:
        srv = {"server": s, "type": "udp", "tag": tag}
        if not _is_ip(s):
            srv["domain_resolver"] = "local-local"
    if detour:
        srv["detour"] = detour
    return srv


def build_singbox_config(
    out_path: Path | str | None = None,
    xray_bin_path: str | None = None,
    bypass_profile: dict | None = None,
    settings: dict | None = None,
    server_host: str | None = None,
    server_ips: list[str] | None = None,
    sub_hosts: list[str] | None = None,
    clash_port: int = LOCAL_CLASH_PORT,
) -> Path:
    """Generate a minimal standalone sing-box 1.14.0 TUN config forwarding to local xray."""
    cfg_s = {**DEFAULT_SETTINGS, **(settings or {})}
    target = Path(out_path) if out_path else SINGBOX_CFG
    if out_path is None:
        ensure_dirs()
    else:
        target.parent.mkdir(parents=True, exist_ok=True)

    xray_bin = str(Path(xray_bin_path or find_xray_bin() or (get_bin_dir() / "xray")).resolve())
    tun_ip = TUN_ADDR.split("/", 1)[0]
    ipv6_mode = str(cfg_s.get("ipv6_mode") or "prefer_ipv4")
    log_level = str(cfg_s.get("log_level") or "warning")
    log_cfg = {"disabled": True} if log_level == "none" else {"level": log_level, "timestamp": True}
    if ipv6_mode == "ipv4_only":
        dns_strategy = "ipv4_only"
        tun_addrs = [TUN_ADDR]
        base_dns_rules = [
            {"action": "predefined", "rcode": "NOERROR", "query_type": ["AAAA"]},
            {"action": "predefined", "rcode": "NOERROR", "query_type": [64, 65]},
        ]
    elif ipv6_mode == "enabled":
        dns_strategy = "prefer_ipv6"
        tun_addrs = [TUN_ADDR, "fdfe:dcba:9876::1/126"]
        base_dns_rules = [{"action": "predefined", "rcode": "NOERROR", "query_type": [64, 65]}]
    else:
        dns_strategy = "prefer_ipv4"
        tun_addrs = [TUN_ADDR]
        base_dns_rules = [{"action": "predefined", "rcode": "NOERROR", "query_type": [64, 65]}]

    host_clean = str(server_host or "").strip()
    exclude_ips = list(server_ips) if server_ips else ([host_clean] if (host_clean and _is_ip(host_clean)) else [])
    exclude_cidrs = _ips_to_cidrs(exclude_ips)
    clean_sub_hosts: list[str] = []
    seen_sub: set[str] = set()
    for raw_h in sub_hosts or []:
        h = str(raw_h or "").strip().lower().rstrip(".")
        if h and h != "localhost" and not _is_ip(h) and h not in seen_sub:
            seen_sub.add(h)
            clean_sub_hosts.append(h)
    core_dns_rules: list[dict] = [
        {"process_name": ["xray"], "server": "direct-dns-1"},
        {"process_path": [xray_bin], "server": "direct-dns-1"},
    ]
    if host_clean and not _is_ip(host_clean):
        core_dns_rules.append({"domain": [host_clean], "server": "direct-dns-1"})
    if clean_sub_hosts:
        core_dns_rules.append({"domain": clean_sub_hosts, "server": "direct-dns-1"})
    bypass_route_rules, bypass_dns_rules, route_final, dns_final = build_singbox_bypass_rules(bypass_profile)
    if str(cfg_s.get("dns_resolve_mode") or "direct") == "direct":
        dns_final = "direct-dns-1"
    dns_rules = base_dns_rules + core_dns_rules + bypass_dns_rules
    route_rules = [
        {"ip_cidr": [f"{tun_ip}/32"], "action": "reject", "method": "drop"},
        {"outbound": "direct", "process_path": [xray_bin]},
        {"outbound": "direct", "process_name": ["xray"]},
    ]
    if exclude_cidrs:
        route_rules.append({"outbound": "direct", "ip_cidr": exclude_cidrs})
    route_rules += [
        {"action": "sniff"},
        {"type": "logical", "mode": "or", "rules": [{"port": [53]}, {"protocol": ["dns"]}], "action": "hijack-dns"},
        {"outbound": "direct", "ip_cidr": ["192.168.0.0/16", "10.0.0.0/8", "172.16.0.0/12"]},
    ]
    if clean_sub_hosts:
        route_rules.append({"outbound": "direct", "domain": clean_sub_hosts})
    route_rules += bypass_route_rules
    tun_inbound: dict = {
        "type": "tun",
        "tag": "tun",
        "interface_name": TUN_IFACE,
        "address": tun_addrs,
        "mtu": 1500,
        "auto_route": True,
        "strict_route": bool(cfg_s.get("strict_route", True)),
        "stack": str(cfg_s.get("tun_stack") or "system"),
    }
    if exclude_cidrs:
        tun_inbound["route_exclude_address"] = exclude_cidrs
    cfg = {
        "log": log_cfg,
        "dns": {
            "servers": [
                {"server": "1.1.1.1", "type": "udp", "tag": "local-local"},
                _build_singbox_dns_server(str(cfg_s.get("vpn_dns") or "1.1.1.1"), "remote-dns-1", detour="proxy"),
                _build_singbox_dns_server(str(cfg_s.get("direct_dns") or "1.1.1.1"), "direct-dns-1"),
                {"predefined": COMMON_HOSTS, "type": "hosts", "tag": "hosts-dns"},
            ],
            "final": dns_final,
            "strategy": dns_strategy,
            "rules": dns_rules,
        },
        "inbounds": [tun_inbound],
        "outbounds": [
            {"type": "socks", "tag": "proxy", "server": LOCAL_PROXY_HOST, "server_port": LOCAL_PROXY_PORT, "version": "5"},
            {"type": "direct", "tag": "direct"},
        ],
        "route": {
            "default_domain_resolver": {"server": "direct-dns-1"},
            "auto_detect_interface": True,
            "rules": route_rules,
            "final": route_final,
        },
        "experimental": {
            "clash_api": {
                "external_controller": f"{LOCAL_PROXY_HOST}:{int(clash_port)}",
            }
        },
    }
    target.write_text(json.dumps(cfg, indent=2, ensure_ascii=False), encoding="utf-8")
    try:
        os.chmod(target, 0o600)
    except OSError:
        pass
    return target
