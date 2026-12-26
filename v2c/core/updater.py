"""Dev/prod build detection and SHA-256 + ELF verified self-updater."""
import hashlib
import json
import os
import sys
from pathlib import Path

from .downloader import _atomic_write_exec, _http_get, _norm_arch, _parse_semver

VERSION_JSON_URL = "https://raw.githubusercontent.com/al2m/v2-cli/main/version.json"


def is_prod_build() -> bool:
    """Return True for compiled/frozen production binaries, False for dev runs."""
    if os.environ.get("V2C_FORCE_PROD") == "1":
        return True
    if os.environ.get("V2C_FORCE_DEV") == "1":
        return False
    if getattr(sys, "frozen", False) or "__compiled__" in globals():
        return True
    pkg = sys.modules.get("v2c")
    return bool(pkg is not None and "__compiled__" in vars(pkg))


def get_app_version() -> str:
    import v2c

    return str(getattr(v2c, "__version__", "0.0.0"))


def check_app_update(
    url: str | None = None,
    current_version: str | None = None,
) -> dict | None:
    """Check version.json for a newer verified release for this architecture."""
    resolved = (
        url if url is not None else (os.environ.get("V2C_VERSION_URL") or VERSION_JSON_URL)
    ).strip()
    if not resolved:
        return None
    meta = json.loads(_http_get(resolved, timeout=10).decode("utf-8"))
    if not isinstance(meta, dict):
        return None
    remote_ver = str(meta.get("version") or "").strip().lstrip("vV")
    cur_ver = str(current_version or get_app_version()).strip().lstrip("vV")
    if not remote_ver or _parse_semver(remote_ver) <= _parse_semver(cur_ver):
        return None
    arch_key = f"linux_{_norm_arch()}"
    asset = meta.get(arch_key)
    if not isinstance(asset, dict):
        return None
    asset_url = str(asset.get("url") or "").strip()
    sha = str(asset.get("sha256") or "").strip().lower()
    if not asset_url.startswith(("https://", "http://")):
        return None
    if len(sha) != 64 or not all(c in "0123456789abcdef" for c in sha):
        return None
    return {
        "current": cur_ver,
        "latest": remote_ver,
        "url": asset_url,
        "sha256": sha,
    }


def download_and_install_update(info: dict, target_path: Path | None = None) -> Path:
    """Download, verify SHA-256 & ELF magic, and atomically replace binary."""
    target = Path(target_path or sys.executable).resolve()
    data = _http_get(str(info["url"]), timeout=120)
    expected = str(info.get("sha256") or "").strip().lower()
    actual = hashlib.sha256(data).hexdigest().lower()
    if not expected or actual != expected:
        raise RuntimeError("Контрольная сумма SHA-256 не совпала")
    if not data.startswith(b"\x7fELF"):
        raise RuntimeError("Скачанный файл не является ELF-бинарником")
    return _atomic_write_exec(target, data)
