"""Process lifecycle for TUN-only xray + sing-box."""
import json
import os
import re
import select
import shutil
import signal
import socket
import subprocess
import threading
import time
from pathlib import Path
from urllib.parse import urlparse

from ..db import get_active_bypass_profile, get_conn, get_kv, init_db, set_kv
from ..paths import (
    LOCAL_PROXY_HOST,
    LOCAL_PROXY_PORT,
    SINGBOX_CFG,
    SINGBOX_LOG,
    SINGBOX_PID,
    XRAY_CFG,
    XRAY_LOG,
    XRAY_PID,
    ensure_dirs,
    pick_clash_port,
)
from .config_gen import _ips_to_cidrs, build_singbox_config, build_xray_config, resolve_server_ips
from .downloader import ensure_singbox, ensure_xray
from .settings import get_settings

def port_open(port: int = LOCAL_PROXY_PORT, host: str = LOCAL_PROXY_HOST, timeout: float = 0.3) -> bool:
    try:
        with socket.create_connection((host, port), timeout=timeout):
            return True
    except OSError:
        return False


def _is_zombie(pid: int) -> bool:
    try:
        stat = Path(f"/proc/{pid}/stat").read_text(encoding="utf-8", errors="ignore")
        after = stat[stat.rfind(")") + 1 :].split()
        return bool(after and after[0] == "Z")
    except OSError:
        return False


def _reap(proc: subprocess.Popen):
    threading.Thread(target=proc.wait, daemon=True).start()


def _read_pid(pid_file: Path, needle: str) -> int | None:
    if not pid_file.exists():
        return None
    try:
        pid = int(pid_file.read_text(encoding="utf-8").strip())
        if _is_zombie(pid):
            pid_file.unlink(missing_ok=True)
            return None
        cmdline = Path(f"/proc/{pid}/cmdline").read_text(errors="ignore")
        if needle in cmdline:
            return pid
    except Exception:
        pass
    pid_file.unlink(missing_ok=True)
    return None


def _cmd_prefix_root() -> list[str]:
    return [] if os.geteuid() == 0 else ["sudo", "-n"]


def _pgrep_proc(pattern: str) -> list[int]:
    my_pid = os.getpid()
    try:
        rx = re.compile(pattern)
    except re.error:
        rx = None
    pids: list[int] = []
    proc_dir = Path("/proc")
    try:
        entries = list(proc_dir.iterdir())
    except OSError:
        return []
    for entry in entries:
        name = entry.name
        if not name.isdigit():
            continue
        pid = int(name)
        if pid == my_pid:
            continue
        try:
            raw = (entry / "cmdline").read_bytes()
        except OSError:
            continue
        if not raw:
            continue
        cmdline = raw.replace(b"\x00", b" ").decode("utf-8", errors="ignore").strip()
        if not cmdline:
            continue
        matched = rx.search(cmdline) is not None if rx is not None else (pattern in cmdline)
        if matched:
            pids.append(pid)
    return pids


def _pgrep(pattern: str) -> list[int]:
    try:
        out = subprocess.check_output(["pgrep", "-f", pattern], text=True, stderr=subprocess.DEVNULL)
        return [int(x) for x in out.split() if x.isdigit() and int(x) != os.getpid()]
    except FileNotFoundError:
        return _pgrep_proc(pattern)
    except Exception:
        return []


def has_sudo_access() -> bool:
    """Return True if running as root or sudo has a cached ticket / NOPASSWD."""
    if os.geteuid() == 0:
        return True
    try:
        res = subprocess.run(
            ["sudo", "-n", "true"],
            stdin=subprocess.DEVNULL,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            timeout=5,
            check=False,
        )
        return res.returncode == 0
    except Exception:
        return False


_SUDO_PROMPT = "__V2C_SUDO__\n"
_SUDO_MARKER = b"__V2C_SUDO__"
_SUDO_LOCKED_MSG = "Аккаунт временно заблокирован (pam_faillock), подождите"
_SUDO_BAD_MSG = "Неверный пароль, попробуйте ещё раз"
_SUDO_MISSING_MSG = "Команда sudo не установлена (запустите от root или установите sudo)"
_SUDO_NOT_ALLOWED_MSG = "Пользователь не в списке sudoers"


def validate_sudo_password_detail(password: str) -> tuple[bool, str]:
    """Validate sudo password once via stdin without triggering multiple PAM retries."""
    if os.geteuid() == 0:
        return True, ""
    if shutil.which("sudo") is None:
        return False, _SUDO_MISSING_MSG
    proc: subprocess.Popen | None = None
    stderr_buf = bytearray()
    killed = False
    try:
        proc = subprocess.Popen(
            ["sudo", "-S", "-v", "-p", _SUDO_PROMPT],
            stdin=subprocess.PIPE,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.PIPE,
            env={**os.environ, "LC_ALL": "C"},
        )
        if proc.stdin is not None:
            try:
                proc.stdin.write((password + "\n").encode("utf-8"))
                proc.stdin.flush()
            except OSError:
                pass
        # Keep stdin open so sudo does not see EOF and retry through all PAM attempts.
        deadline = time.monotonic() + 10.0
        stderr_fd = proc.stderr.fileno() if proc.stderr is not None else -1
        eof = stderr_fd < 0
        while True:
            if not eof:
                rem = deadline - time.monotonic()
                if rem <= 0:
                    proc.kill()
                    proc.wait(timeout=2)
                    killed = True
                    break
                ready, _, _ = select.select([stderr_fd], [], [], min(rem, 0.2))
                if ready:
                    chunk = os.read(stderr_fd, 4096)
                    if not chunk:
                        eof = True
                    else:
                        stderr_buf.extend(chunk)
                        if stderr_buf.count(_SUDO_MARKER) >= 2:
                            proc.kill()
                            proc.wait(timeout=2)
                            killed = True
                            break
                        continue
            if proc.poll() is not None:
                if not eof:
                    while True:
                        ready, _, _ = select.select([stderr_fd], [], [], 0.05)
                        if not ready:
                            break
                        chunk = os.read(stderr_fd, 4096)
                        if not chunk:
                            eof = True
                            break
                        stderr_buf.extend(chunk)
                break
        if not killed and proc.poll() is None:
            rem = max(0.0, deadline - time.monotonic())
            try:
                proc.wait(timeout=rem)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait(timeout=2)
                killed = True
        stderr_text = stderr_buf.decode("utf-8", errors="replace").lower()
        if not killed and proc.returncode == 0:
            return True, ""
        if "locked" in stderr_text:
            return False, _SUDO_LOCKED_MSG
        if any(
            phrase in stderr_text
            for phrase in ("not in the sudoers", "may not run sudo", "is not allowed")
        ):
            return False, _SUDO_NOT_ALLOWED_MSG
        return False, _SUDO_BAD_MSG
    except Exception:
        return False, _SUDO_BAD_MSG
    finally:
        if proc is not None:
            if proc.poll() is None:
                try:
                    proc.kill()
                    proc.wait(timeout=2)
                except Exception:
                    pass
            for stream in (proc.stdin, proc.stderr):
                if stream is not None:
                    try:
                        stream.close()
                    except Exception:
                        pass


def validate_sudo_password(password: str) -> bool:
    """Validate sudo password via stdin and cache the TTY ticket (never stored/logged)."""
    ok, _ = validate_sudo_password_detail(password)
    return ok


def _kill_pid(pid: int, use_sudo: bool = False):
    can_sudo = bool(use_sudo and os.geteuid() != 0 and shutil.which("sudo"))
    try:
        os.kill(pid, signal.SIGTERM)
    except PermissionError:
        if can_sudo:
            subprocess.run(
                ["sudo", "-n", "kill", "-TERM", str(pid)],
                stdin=subprocess.DEVNULL,
                check=False,
                stderr=subprocess.DEVNULL,
            )
    except ProcessLookupError:
        return
    for _ in range(25):
        if not Path(f"/proc/{pid}").exists() or _is_zombie(pid):
            return
        time.sleep(0.08)
    try:
        os.kill(pid, signal.SIGKILL)
    except PermissionError:
        if can_sudo:
            subprocess.run(
                ["sudo", "-n", "kill", "-KILL", str(pid)],
                stdin=subprocess.DEVNULL,
                check=False,
                stderr=subprocess.DEVNULL,
            )
    except ProcessLookupError:
        pass


def get_status(db_path: Path | str | None = None) -> dict:
    xp = _read_pid(XRAY_PID, "xray")
    sp = _read_pid(SINGBOX_PID, "sing-box")
    ext_x = [p for p in _pgrep(r"xray run -c") if p != xp]
    ext_s = [p for p in _pgrep(r"sing-box run -c") if p != sp]
    return {
        "xray_pid": xp,
        "singbox_pid": sp,
        "external": bool(ext_x or ext_s),
        "active_remarks": get_kv("active_remarks", "", db_path=db_path) or "",
    }


def _stop_external():
    for pat in (r"sing-box run -c", r"xray run -c"):
        for pid in _pgrep(pat):
            _kill_pid(pid, use_sudo=True)


def stop_xray():
    xp = _read_pid(XRAY_PID, "xray")
    if xp:
        _kill_pid(xp, use_sudo=True)
    XRAY_PID.unlink(missing_ok=True)


def stop_singbox():
    sp = _read_pid(SINGBOX_PID, "sing-box")
    if sp:
        _kill_pid(sp, use_sudo=True)
    SINGBOX_PID.unlink(missing_ok=True)


def _spawn_xray_existing_cfg() -> int:
    xray_bin = ensure_xray()
    with open(XRAY_LOG, "w", encoding="utf-8") as log:
        proc = subprocess.Popen(
            [str(xray_bin), "run", "-c", str(XRAY_CFG)],
            stdout=log, stderr=log, start_new_session=True,
        )
    _reap(proc)
    XRAY_PID.write_text(str(proc.pid), encoding="utf-8")
    for _ in range(30):
        if proc.poll() is not None:
            err = XRAY_LOG.read_text(errors="ignore").strip().splitlines()
            XRAY_PID.unlink(missing_ok=True)
            raise RuntimeError(err[-1] if err else "xray завершился с ошибкой")
        if port_open(LOCAL_PROXY_PORT, timeout=0.15):
            return proc.pid
        time.sleep(0.08)
    _kill_pid(proc.pid, use_sudo=False)
    XRAY_PID.unlink(missing_ok=True)
    raise RuntimeError(f"xray не открыл порт {LOCAL_PROXY_HOST}:{LOCAL_PROXY_PORT}")


def start_xray(
    server: dict,
    settings: dict | None = None,
    db_path: Path | str | None = None,
    server_ips: list[str] | None = None,
) -> int:
    ensure_dirs()
    ensure_xray()
    cfg_s = settings if settings is not None else get_settings(db_path=db_path)
    build_xray_config(server, out_path=XRAY_CFG, settings=cfg_s, server_ips=server_ips)
    return _spawn_xray_existing_cfg()


def _get_xray_server_info() -> tuple[str, list[str]]:
    if not XRAY_CFG.is_file():
        return "", []
    try:
        xcfg = json.loads(XRAY_CFG.read_text(encoding="utf-8"))
        host = ""
        for ob in xcfg.get("outbounds") or []:
            if ob.get("tag") != "proxy":
                continue
            s = ob.get("settings") or {}
            if s.get("address"):
                host = str(s["address"]).strip()
                break
            for key in ("vnext", "servers"):
                arr = s.get(key) or []
                if arr and isinstance(arr[0], dict) and arr[0].get("address"):
                    host = str(arr[0]["address"]).strip()
                    break
        cached = (xcfg.get("dns") or {}).get("hosts") or {}
        ips = cached.get(host) if host and isinstance(cached.get(host), list) else []
        return host, [str(x) for x in ips]
    except Exception:
        return "", []


def _existing_route_excludes() -> set[str]:
    if not SINGBOX_CFG.is_file():
        return set()
    try:
        cfg = json.loads(SINGBOX_CFG.read_text(encoding="utf-8"))
        for ib in cfg.get("inbounds") or []:
            if ib.get("type") == "tun":
                return set(str(x) for x in (ib.get("route_exclude_address") or []))
    except Exception:
        pass
    return set()


def _get_sub_hosts(db_path: Path | str | None = None) -> list[str]:
    try:
        init_db(db_path)
        with get_conn(db_path) as con:
            rows = con.execute("SELECT url FROM subscriptions").fetchall()
    except Exception:
        return []
    hosts: list[str] = []
    seen: set[str] = set()
    for r in rows:
        url = str(r["url"] or "").strip()
        if not url:
            continue
        h = (urlparse(url).hostname or "").strip().lower().rstrip(".")
        if h and h not in seen:
            seen.add(h)
            hosts.append(h)
    return hosts


def needs_singbox_restart(server: dict, db_path: Path | str | None = None) -> bool:
    """Return True if switching to server requires restarting sing-box (sudo)."""
    st = get_status(db_path=db_path)
    if not (st["xray_pid"] and st["singbox_pid"] and not st["external"]):
        return True
    host = str(server.get("address") or "").strip()
    ips = resolve_server_ips(host)
    if not ips:
        return False
    return not set(_ips_to_cidrs(ips)).issubset(_existing_route_excludes())


def start_singbox(
    bypass_profile: dict | None = None,
    db_path: Path | str | None = None,
    settings: dict | None = None,
    server_host: str | None = None,
    server_ips: list[str] | None = None,
) -> int:
    if os.geteuid() != 0 and shutil.which("sudo") is None:
        raise RuntimeError("Команда sudo не найдена; запустите от root или установите sudo")
    ensure_dirs()
    sb_bin = ensure_singbox()
    profile = bypass_profile if bypass_profile is not None else get_active_bypass_profile(db_path=db_path)
    cfg_s = settings if settings is not None else get_settings(db_path=db_path)
    cfg_host, cfg_ips = _get_xray_server_info()
    host = server_host if server_host is not None else cfg_host
    ips = server_ips if server_ips is not None else (cfg_ips or resolve_server_ips(host))
    clash_port = pick_clash_port()
    build_singbox_config(
        out_path=SINGBOX_CFG,
        xray_bin_path=str(ensure_xray()),
        bypass_profile=profile,
        settings=cfg_s,
        server_host=host,
        server_ips=ips,
        sub_hosts=_get_sub_hosts(db_path=db_path),
        clash_port=clash_port,
    )
    prefix = _cmd_prefix_root()
    setsid_bin = shutil.which("setsid")
    if setsid_bin:
        cmd = [*prefix, setsid_bin, "-f", str(sb_bin), "run", "-c", str(SINGBOX_CFG), "--disable-color"]
    else:
        cmd = [*prefix, str(sb_bin), "run", "-c", str(SINGBOX_CFG), "--disable-color"]
    with open(SINGBOX_LOG, "w", encoding="utf-8") as log:
        proc = subprocess.Popen(cmd, stdin=subprocess.DEVNULL, stdout=log, stderr=log)
    _reap(proc)
    cfg_needle = str(SINGBOX_CFG)
    cfg_pattern = re.escape(cfg_needle)
    deadline = time.monotonic() + 2.5
    sb_pid: int | None = None
    while time.monotonic() < deadline:
        for pid in _pgrep(cfg_pattern):
            try:
                comm = Path(f"/proc/{pid}/comm").read_text(encoding="utf-8", errors="ignore").strip()
                if comm == "sing-box" and not _is_zombie(pid):
                    sb_pid = pid
                    break
            except OSError:
                continue
        if sb_pid or proc.poll() not in (None, 0):
            break
        time.sleep(0.1)
    if not sb_pid:
        _kill_pid(proc.pid, use_sudo=True)
        SINGBOX_PID.unlink(missing_ok=True)
        err = SINGBOX_LOG.read_text(errors="ignore").strip().splitlines()
        raise RuntimeError(err[-1] if err else "sing-box не запустился")
    SINGBOX_PID.write_text(str(sb_pid), encoding="utf-8")
    return sb_pid


def connect(server: dict, db_path: Path | str | None = None):
    st = get_status(db_path=db_path)
    same_tun = bool(st["xray_pid"] and st["singbox_pid"] and not st["external"])
    cfg_s = get_settings(db_path=db_path)
    server_host = str(server.get("address") or "").strip()
    server_ips = resolve_server_ips(server_host)
    if same_tun and server_ips:
        needed = set(_ips_to_cidrs(server_ips))
        if not needed.issubset(_existing_route_excludes()):
            same_tun = False
    if st["external"]:
        _stop_external()
    stop_xray()
    try:
        start_xray(server, settings=cfg_s, db_path=db_path, server_ips=server_ips)
    except Exception:
        if same_tun:
            stop_singbox()
        raise
    if not same_tun:
        stop_singbox()
        try:
            start_singbox(db_path=db_path, settings=cfg_s, server_host=server_host, server_ips=server_ips)
        except Exception:
            stop_xray()
            raise
    set_kv("active_remarks", str(server.get("remarks") or ""), db_path=db_path)


def apply_settings(db_path: Path | str | None = None) -> bool:
    st = get_status(db_path=db_path)
    if not (st["xray_pid"] and st["singbox_pid"] and not st["external"]):
        return False
    cfg_s = get_settings(db_path=db_path)
    if XRAY_CFG.is_file():
        xcfg = json.loads(XRAY_CFG.read_text(encoding="utf-8"))
        xcfg.setdefault("log", {})["loglevel"] = str(cfg_s.get("log_level") or "warning")
        for ob in xcfg.get("outbounds") or []:
            if ob.get("tag") == "direct":
                if cfg_s.get("ipv6_mode") == "ipv4_only":
                    ob["settings"] = {"domainStrategy": "UseIPv4"}
                else:
                    ob.pop("settings", None)
        XRAY_CFG.write_text(json.dumps(xcfg, indent=2, ensure_ascii=False), encoding="utf-8")
        stop_xray()
        try:
            _spawn_xray_existing_cfg()
        except Exception:
            stop_singbox()
            raise
    stop_singbox()
    try:
        start_singbox(db_path=db_path, settings=cfg_s)
    except Exception:
        stop_xray()
        raise
    return True


def apply_bypass(db_path: Path | str | None = None) -> bool:
    st = get_status(db_path=db_path)
    if not (st["xray_pid"] and st["singbox_pid"] and not st["external"]):
        return False
    stop_singbox()
    try:
        start_singbox(db_path=db_path)
    except Exception:
        stop_xray()
        raise
    return True


def disconnect():
    stop_singbox()
    stop_xray()
