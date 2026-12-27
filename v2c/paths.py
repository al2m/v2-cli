"""XDG paths and binary discovery for v2c."""
import os
import shutil
from pathlib import Path

PROJECT_DIR = Path(__file__).resolve().parent.parent
BIN_DIR = PROJECT_DIR / "bin"

CONFIG_DIR = Path(os.environ.get("XDG_CONFIG_HOME") or Path.home() / ".config") / "v2c"
STATE_DIR = Path(os.environ.get("XDG_STATE_HOME") or Path.home() / ".local/state") / "v2c"
DATA_DIR = Path(os.environ.get("XDG_DATA_HOME") or Path.home() / ".local/share") / "v2c"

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
    local = BIN_DIR / name
    if local.is_file():
        return local
    found = shutil.which(name)
    if found:
        return Path(found)
    data_bin = DATA_DIR / "bin" / name
    if data_bin.is_file():
        return data_bin
    return None


def find_xray_bin() -> Path | None:
    return _find_bin("xray")


def find_singbox_bin() -> Path | None:
    return _find_bin("sing-box")
