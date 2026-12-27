"""XDG paths and binary discovery for v2c."""
import os
import shutil
import sys
from pathlib import Path

PROJECT_DIR = Path(__file__).resolve().parent.parent

CONFIG_DIR = Path(os.environ.get("XDG_CONFIG_HOME") or Path.home() / ".config") / "v2c"
STATE_DIR = Path(os.environ.get("XDG_STATE_HOME") or Path.home() / ".local/state") / "v2c"
DATA_DIR = Path(os.environ.get("XDG_DATA_HOME") or Path.home() / ".local/share") / "v2c"


def is_frozen_build() -> bool:
    """Return True for compiled/frozen production binaries (Nuitka / PyInstaller)."""
    if os.environ.get("V2C_FORCE_PROD") == "1":
        return True
    if os.environ.get("V2C_FORCE_DEV") == "1":
        return False
    if getattr(sys, "frozen", False) or "__compiled__" in globals():
        return True
    pkg = sys.modules.get("v2c")
    return bool(pkg is not None and "__compiled__" in vars(pkg))


def get_bin_dir() -> Path:
    """Return persistent bin dir (DATA_DIR / 'bin' in prod, PROJECT_DIR / 'bin' in dev)."""
    if is_frozen_build():
        return DATA_DIR / "bin"
    return PROJECT_DIR / "bin"


def get_self_binary_path() -> Path:
    """Return real on-disk executable path (safe for Nuitka --onefile)."""
    onefile_bin = (os.environ.get("NUITKA_ONEFILE_BINARY") or "").strip()
    if onefile_bin:
        return Path(onefile_bin).resolve()
    if is_frozen_build() and sys.argv and sys.argv[0]:
        argv0 = sys.argv[0]
        cand = argv0 if os.sep in argv0 else (shutil.which(argv0) or "")
        if cand:
            p = Path(cand)
            if p.exists():
                return p.resolve()
    return Path(sys.executable).resolve()


BIN_DIR = get_bin_dir()

DB_FILE = STATE_DIR / "v2c.db"
LOCK_FILE = STATE_DIR / "v2c.lock"
XRAY_CFG = STATE_DIR / "xray.json"
SINGBOX_CFG = STATE_DIR / "singbox_tun.json"
XRAY_PID = STATE_DIR / "xray.pid"
SINGBOX_PID = STATE_DIR / "singbox.pid"
XRAY_LOG = STATE_DIR / "xray.log"
SINGBOX_LOG = STATE_DIR / "singbox.log"

LOCAL_PROXY_HOST = "127.0.0.1"
LOCAL_PROXY_PORT = 10808
LOCAL_METRICS_PORT = 10812
LOCAL_CLASH_PORT = 9090
TUN_IFACE = "singbox_tun"
TUN_ADDR = "172.18.0.1/30"


def ensure_dirs():
    CONFIG_DIR.mkdir(parents=True, exist_ok=True)
    STATE_DIR.mkdir(parents=True, exist_ok=True)
    DATA_DIR.mkdir(parents=True, exist_ok=True)


def _find_bin(name: str) -> Path | None:
    if not is_frozen_build():
        local = PROJECT_DIR / "bin" / name
        if local.is_file():
            return local
    data_bin = DATA_DIR / "bin" / name
    if data_bin.is_file():
        return data_bin
    found = shutil.which(name)
    if found:
        return Path(found)
    return None


def find_xray_bin() -> Path | None:
    return _find_bin("xray")


def find_singbox_bin() -> Path | None:
    return _find_bin("sing-box")
