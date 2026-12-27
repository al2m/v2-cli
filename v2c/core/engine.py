"""Process lifecycle for TUN-only xray + sing-box."""
import json
import os
import shutil
import signal
import socket
import subprocess
import threading
import time
from pathlib import Path

from ..db import get_active_bypass_profile, get_kv, set_kv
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
    find_xray_bin,
)
from .config_gen import build_singbox_config, build_xray_config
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


def _pgrep(pattern: str) -> list[int]:
    try:
        out = subprocess.check_output(["pgrep", "-f", pattern], text=True, stderr=subprocess.DEVNULL)
        return [int(x) for x in out.split() if x.isdigit() and int(x) != os.getpid()]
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


def validate_sudo_password(password: str) -> bool:
    """Validate sudo password via stdin and cache the TTY ticket (never stored/logged)."""
    try:
        res = subprocess.run(
            ["sudo", "-S", "-v", "-p", ""],
            input=password + "\n",
            text=True,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            timeout=10,
            check=False,
        )
        return res.returncode == 0
    except Exception:
        return False


def _kill_pid(pid: int, use_sudo: bool = False):
    try:
        os.kill(pid, signal.SIGTERM)
    except PermissionError:
        if use_sudo:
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
        if use_sudo:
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


def start_xray(server: dict, settings: dict | None = None, db_path: Path | str | None = None) -> int:
    ensure_dirs()
    ensure_xray()
    cfg_s = settings if settings is not None else get_settings(db_path=db_path)
    build_xray_config(server, out_path=XRAY_CFG, settings=cfg_s)
    return _spawn_xray_existing_cfg()


def _get_xray_server_host() -> str:
    if not XRAY_CFG.is_file():
        return ""
    try:
        xcfg = json.loads(XRAY_CFG.read_text(encoding="utf-8"))
        for ob in xcfg.get("outbounds") or []:
            if ob.get("tag") != "proxy":
                continue
            s = ob.get("settings") or {}
            if s.get("address"):
                return str(s["address"]).strip()
            for key in ("vnext", "servers"):
                arr = s.get(key) or []
                if arr and isinstance(arr[0], dict) and arr[0].get("address"):
                    return str(arr[0]["address"]).strip()
    except Exception:
        pass
    return ""


def start_singbox(
    bypass_profile: dict | None = None,
    db_path: Path | str | None = None,
    settings: dict | None = None,
    server_host: str | None = None,
) -> int:
    ensure_dirs()
    sb_bin = ensure_singbox()
    profile = bypass_profile if bypass_profile is not None else get_active_bypass_profile(db_path=db_path)
    cfg_s = settings if settings is not None else get_settings(db_path=db_path)
    host = server_host if server_host is not None else _get_xray_server_host()
    build_singbox_config(
        out_path=SINGBOX_CFG,
        xray_bin_path=str(find_xray_bin() or ensure_xray()),
        bypass_profile=profile,
        settings=cfg_s,
        server_host=host,
    )
    setsid_bin = shutil.which("setsid")
    if setsid_bin:
        cmd = ["sudo", "-n", setsid_bin, "-f", str(sb_bin), "run", "-c", str(SINGBOX_CFG), "--disable-color"]
    else:
        cmd = ["sudo", "-n", str(sb_bin), "run", "-c", str(SINGBOX_CFG), "--disable-color"]
    with open(SINGBOX_LOG, "w", encoding="utf-8") as log:
        proc = subprocess.Popen(cmd, stdin=subprocess.DEVNULL, stdout=log, stderr=log)
    _reap(proc)
    cfg_needle = str(SINGBOX_CFG)
    deadline = time.monotonic() + 2.5
    sb_pid: int | None = None
    while time.monotonic() < deadline:
        for pid in _pgrep(cfg_needle):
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
    if st["external"]:
        _stop_external()
    stop_xray()
    try:
        start_xray(server, settings=cfg_s, db_path=db_path)
    except Exception:
        if same_tun:
            stop_singbox()
        raise
    if not same_tun:
        stop_singbox()
        start_singbox(db_path=db_path, settings=cfg_s, server_host=str(server.get("address") or ""))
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
    start_singbox(db_path=db_path, settings=cfg_s)
    return True


def apply_bypass(db_path: Path | str | None = None) -> bool:
    st = get_status(db_path=db_path)
    if not (st["xray_pid"] and st["singbox_pid"] and not st["external"]):
        return False
    stop_singbox()
    start_singbox(db_path=db_path)
    return True


def disconnect():
    stop_singbox()
    stop_xray()
