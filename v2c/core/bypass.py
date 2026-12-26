"""Bypass / routing profile parsers and sing-box OR-rule builders."""
import ipaddress
import re

_LABEL_RE = re.compile(r"^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$")


def _dedup(items: list[str]) -> list[str]:
    seen: set[str] = set()
    out: list[str] = []
    for item in items:
        if item and item not in seen:
            seen.add(item)
            out.append(item)
    return out


def parse_apps(raw: str) -> tuple[list[str], list[str]]:
    """Split apps string into deduplicated (process_name, process_path) lists."""
    names: list[str] = []
    paths: list[str] = []
    for tok in re.split(r"[,;\r\n]+", str(raw or "")):
        s = tok.strip()
        if not s:
            continue
        if s.startswith("/"):
            paths.append(s)
        else:
            names.append(s)
    return _dedup(names), _dedup(paths)


def _strip_url(tok: str) -> str:
    s = tok.strip()
    s = re.sub(r"^[a-zA-Z][a-zA-Z0-9+.-]*://", "", s)
    s = re.split(r"[/\?#]", s, maxsplit=1)[0]
    if s.startswith("[") and "]" in s:
        return s[1 : s.index("]")]
    if s.count(":") == 1:
        host, port = s.rsplit(":", 1)
        if port.isdigit():
            s = host
    return s.rstrip(".")


def _encode_domain(dom: str, allow_single: bool = False) -> str | None:
    s = dom.strip().strip(".").lower()
    if not s or len(s) > 253:
        return None
    try:
        enc = s.encode("idna").decode("ascii").lower()
    except Exception:
        return None
    if len(enc) > 253:
        return None
    labels = enc.split(".")
    if not allow_single and len(labels) < 2:
        return None
    if not all(_LABEL_RE.match(lbl) for lbl in labels):
        return None
    if labels[-1].isdigit():
        return None
    return enc


def parse_targets(raw: str) -> tuple[list[str], list[str], list[str]]:
    """Classify targets into (domain_suffixes, exact_domains, ip_cidrs)."""
    suffixes: list[str] = []
    exacts: list[str] = []
    cidrs: list[str] = []
    for tok in re.split(r"[,;\s]+", str(raw or "")):
        s = tok.strip()
        if not s:
            continue
        if s.lower().startswith("full:"):
            dom = _encode_domain(_strip_url(s[5:]), allow_single=True)
            if dom:
                exacts.append(dom)
            continue
        try:
            net = ipaddress.ip_network(s, strict=False)
            cidrs.append(str(net))
            continue
        except ValueError:
            pass
        cleaned = _strip_url(s)
        if not cleaned:
            continue
        try:
            net = ipaddress.ip_network(cleaned, strict=False)
            cidrs.append(str(net))
            continue
        except ValueError:
            pass
        if cleaned.startswith("*."):
            rest = cleaned[2:]
            while rest.startswith("*."):
                rest = rest[2:]
            dom = _encode_domain(rest, allow_single=True)
            if dom:
                suffixes.append(f".{dom}" if "." not in dom else dom)
        elif cleaned.startswith("."):
            dom = _encode_domain(cleaned[1:], allow_single=True)
            if dom:
                suffixes.append(f".{dom}")
        else:
            dom = _encode_domain(cleaned, allow_single=False)
            if dom:
                suffixes.append(dom)
    return _dedup(suffixes), _dedup(exacts), _dedup(cidrs)


def build_singbox_bypass_rules(
    profile: dict | None,
) -> tuple[list[dict], list[dict], str, str]:
    """Build (route_rules, dns_rules, route_final, dns_final) with strict OR semantics."""
    if not profile or profile.get("mode") not in ("tunnel", "direct"):
        return [], [], "proxy", "remote-dns-1"

    mode = profile["mode"]
    route_final = "proxy" if mode == "tunnel" else "direct"
    dns_final = "remote-dns-1" if mode == "tunnel" else "direct-dns-1"
    route_rules: list[dict] = []
    dns_rules: list[dict] = []

    for exc in profile.get("exceptions") or []:
        action = str(exc.get("action") or "direct").lower()
        out = "direct" if action == "direct" else "proxy"
        proc_names, proc_paths = parse_apps(str(exc.get("apps") or ""))
        dom_sfx, dom_exact, ip_cidrs = parse_targets(str(exc.get("targets") or ""))

        if proc_names:
            route_rules.append({"process_name": proc_names, "outbound": out})
        if proc_paths:
            route_rules.append({"process_path": proc_paths, "outbound": out})
        if dom_sfx:
            route_rules.append({"domain_suffix": dom_sfx, "outbound": out})
        if dom_exact:
            route_rules.append({"domain": dom_exact, "outbound": out})
        if ip_cidrs:
            route_rules.append({"ip_cidr": ip_cidrs, "outbound": out})

        target_dns = "direct-dns-1" if out == "direct" else "remote-dns-1"
        if dom_sfx:
            dns_rules.append({"domain_suffix": dom_sfx, "server": target_dns})
        if dom_exact:
            dns_rules.append({"domain": dom_exact, "server": target_dns})
        if proc_names:
            dns_rules.append({"process_name": proc_names, "server": target_dns})
        if proc_paths:
            dns_rules.append({"process_path": proc_paths, "server": target_dns})

    return route_rules, dns_rules, route_final, dns_final
