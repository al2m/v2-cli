"""Auto-download xray and sing-box binaries from GitHub Releases."""
import io
import json
import os
import platform
import re
import socket
import subprocess
import tarfile
import tempfile
import urllib.request
import zipfile
from pathlib import Path

from ..paths import (
    DATA_DIR,
    LOCAL_PROXY_HOST,
    LOCAL_PROXY_PORT,
    find_singbox_bin,
    find_xray_bin,
    get_bin_dir,
    is_frozen_build,
)

XRAY_REPO = "XTLS/Xray-core"
SINGBOX_REPO = "SagerNet/sing-box"
_CORE_REPOS = {
    "xray": XRAY_REPO,
    "sing-box": SINGBOX_REPO,
}
XRAY_RELEASE_API = f"https://api.github.com/repos/{XRAY_REPO}/releases/latest"
SINGBOX_RELEASE_API = f"https://api.github.com/repos/{SINGBOX_REPO}/releases/latest"
MIN_SINGBOX_VERSION = (1, 12, 0)
MIN_XRAY_VERSION = (26, 0, 0)
_MIN_CORE_VERSIONS = {
    "sing-box": MIN_SINGBOX_VERSION,
    "xray": MIN_XRAY_VERSION,
}


def _proxy_available() -> bool:
    try:
        with socket.create_connection((LOCAL_PROXY_HOST, LOCAL_PROXY_PORT), timeout=0.25):
            return True
    except OSError:
        return False


def _http_get(url: str, timeout: int = 20) -> bytes:
    headers = {"User-Agent": "v2c/0.1"}

    def fetch(via_proxy: bool) -> bytes:
        req = urllib.request.Request(url, headers=headers)
        if via_proxy:
            proxy = f"http://{LOCAL_PROXY_HOST}:{LOCAL_PROXY_PORT}"
            opener = urllib.request.build_opener(urllib.request.ProxyHandler({"http": proxy, "https": proxy}))
            with opener.open(req, timeout=timeout) as resp:
                return resp.read()
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return resp.read()

    try:
        return fetch(False)
    except Exception:
        if _proxy_available():
            return fetch(True)
        raise


def _norm_arch(machine: str | None = None) -> str:
    m = (machine or platform.machine()).lower()
    if m in ("x86_64", "amd64"):
        return "amd64"
    if m in ("aarch64", "arm64"):
        return "arm64"
    raise RuntimeError(f"Неподдерживаемая архитектура: {m}")


def pick_xray_asset(assets: list[dict], machine: str | None = None) -> dict:
    arch = _norm_arch(machine)
    target = "Xray-linux-64.zip" if arch == "amd64" else "Xray-linux-arm64-v8a.zip"
    for a in assets:
        if a.get("name") == target:
            return a
    raise RuntimeError(f"Ассет {target} не найден в релизе Xray-core")


def pick_singbox_asset(assets: list[dict], machine: str | None = None) -> dict:
    arch = _norm_arch(machine)
    suffix = f"-linux-{arch}.tar.gz"
    for a in assets:
        name = str(a.get("name") or "")
        if name.startswith("sing-box-") and name.endswith(suffix) and "glibc" not in name:
            return a
    raise RuntimeError(f"Ассет sing-box *{suffix} не найден в релизе")


def _resolve_dest_dir(bin_dir: Path | None) -> Path:
    if bin_dir is None and is_frozen_build():
        dest = DATA_DIR / "bin"
        dest.mkdir(parents=True, exist_ok=True)
        return dest
    primary = bin_dir or get_bin_dir()
    check = primary
    while not check.exists() and check != check.parent:
        check = check.parent
    if os.access(check, os.W_OK | os.X_OK):
        return primary
    return DATA_DIR / "bin"


def _atomic_write_exec(dest: Path, content: bytes) -> Path:
    dest.parent.mkdir(parents=True, exist_ok=True)
    tmp_path: str | None = None
    try:
        with tempfile.NamedTemporaryFile(dir=dest.parent, delete=False) as tf:
            tmp_path = tf.name
            tf.write(content)
        os.chmod(tmp_path, 0o755)
        os.replace(tmp_path, dest)
        tmp_path = None
        return dest
    finally:
        if tmp_path and os.path.exists(tmp_path):
            try:
                os.unlink(tmp_path)
            except OSError:
                pass


def _extract_xray(data: bytes, dest: Path) -> Path:
    with zipfile.ZipFile(io.BytesIO(data)) as zf:
        member = next((n for n in zf.namelist() if Path(n).name == "xray"), None)
        if not member:
            raise RuntimeError("Бинарник xray не найден в архиве")
        return _atomic_write_exec(dest, zf.read(member))


def _extract_singbox(data: bytes, dest: Path) -> Path:
    with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as tf:
        member = next((m for m in tf.getmembers() if m.isfile() and Path(m.name).name == "sing-box"), None)
        if not member:
            raise RuntimeError("Бинарник sing-box не найден в архиве")
        f = tf.extractfile(member)
        if f is None:
            raise RuntimeError("Не удалось извлечь sing-box")
        return _atomic_write_exec(dest, f.read())


def _fmt_min_version(ver: tuple[int, ...]) -> str:
    if len(ver) >= 3 and ver[2] == 0:
        return f"{ver[0]}.{ver[1]}"
    return ".".join(str(x) for x in ver)


def _resolve_latest_tag(repo: str, timeout: int = 15) -> str:
    """Resolve latest release tag via GitHub HTML redirect without consuming API quota."""
    url = f"https://github.com/{repo}/releases/latest"
    headers = {"User-Agent": "v2c/0.1"}

    def fetch_url(via_proxy: bool) -> str:
        req = urllib.request.Request(url, headers=headers, method="HEAD")
        if via_proxy:
            proxy = f"http://{LOCAL_PROXY_HOST}:{LOCAL_PROXY_PORT}"
            opener = urllib.request.build_opener(urllib.request.ProxyHandler({"http": proxy, "https": proxy}))
            with opener.open(req, timeout=timeout) as resp:
                return str(resp.geturl() or "")
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return str(resp.geturl() or "")

    try:
        final_url = fetch_url(False)
    except Exception:
        if _proxy_available():
            final_url = fetch_url(True)
        else:
            raise
    m = re.search(r"/releases/tag/([^/?#]+)", final_url)
    if not m:
        raise RuntimeError(f"Не удалось определить тег релиза из URL: {final_url}")
    tag = m.group(1).strip()
    return tag if tag.startswith("v") else f"v{tag}"


def _direct_release_url(core: str, tag: str, machine: str | None = None) -> str:
    arch = _norm_arch(machine)
    ver = tag.lstrip("vV")
    if core == "xray":
        fname = "Xray-linux-64.zip" if arch == "amd64" else "Xray-linux-arm64-v8a.zip"
        return f"https://github.com/{XRAY_REPO}/releases/download/{tag}/{fname}"
    if core == "sing-box":
        fname = f"sing-box-{ver}-linux-{arch}.tar.gz"
        return f"https://github.com/{SINGBOX_REPO}/releases/download/{tag}/{fname}"
    raise ValueError(f"Unknown core: {core}")


def _ensure_core(core: str, bin_dir: Path | None = None) -> Path:
    if core not in _MIN_CORE_VERSIONS:
        raise ValueError(f"Unknown core: {core}")
    existing = find_xray_bin() if core == "xray" else find_singbox_bin()
    old_ver: str | None = None
    if existing:
        if is_core_compatible(core, existing):
            return existing
        old_ver = get_binary_version(existing)

    def _download_via_redirect() -> Path:
        tag = _resolve_latest_tag(_CORE_REPOS[core], timeout=15)
        dl_url = _direct_release_url(core, tag)
        raw = _http_get(dl_url, timeout=120)
        dest = _resolve_dest_dir(bin_dir) / core
        return _extract_xray(raw, dest) if core == "xray" else _extract_singbox(raw, dest)

    def _download_via_api() -> Path:
        api_url = XRAY_RELEASE_API if core == "xray" else SINGBOX_RELEASE_API
        meta = json.loads(_http_get(api_url, timeout=15).decode("utf-8"))
        assets = meta.get("assets") or []
        asset = pick_xray_asset(assets) if core == "xray" else pick_singbox_asset(assets)
        raw = _http_get(asset["browser_download_url"], timeout=120)
        dest = _resolve_dest_dir(bin_dir) / core
        return _extract_xray(raw, dest) if core == "xray" else _extract_singbox(raw, dest)

    try:
        try:
            return _download_via_redirect()
        except Exception:
            return _download_via_api()
    except Exception as exc:
        if existing:
            min_str = _fmt_min_version(_MIN_CORE_VERSIONS[core])
            found_str = old_ver or "неизвестная версия"
            raise RuntimeError(
                f"Найден несовместимый {core} ({found_str}), требуется {core} >= {min_str}, "
                f"но не удалось скачать обновление: {exc}"
            ) from exc
        raise


def ensure_xray(bin_dir: Path | None = None) -> Path:
    return _ensure_core("xray", bin_dir=bin_dir)


def ensure_singbox(bin_dir: Path | None = None) -> Path:
    return _ensure_core("sing-box", bin_dir=bin_dir)


def _parse_semver(ver: str) -> tuple[int, ...]:
    m = re.search(r"(\d+)\.(\d+)(?:\.(\d+))?", str(ver or ""))
    if not m:
        return (0, 0, 0)
    return (int(m.group(1)), int(m.group(2)), int(m.group(3) or 0))


def get_binary_version(bin_path: Path) -> str | None:
    """Run '<bin> version' and return normalized version string ('v26.9.9' / 'v1.14.0') or None."""
    if not bin_path:
        return None
    try:
        res = subprocess.run(
            [str(bin_path), "version"],
            stdin=subprocess.DEVNULL,
            capture_output=True,
            text=True,
            timeout=3,
            check=False,
        )
        if res.returncode != 0:
            return None
        out = (res.stdout or "") + "\n" + (res.stderr or "")
        m = re.search(r"(?:Xray|sing-box\s+version)\s+v?(\d+\.\d+(?:\.\d+)?)", out, re.I)
        if not m:
            m = re.search(r"\bv?(\d+\.\d+(?:\.\d+)?)\b", out)
        return f"v{m.group(1)}" if m else None
    except Exception:
        return None


def is_core_compatible(core: str, bin_path: Path) -> bool:
    """Return True if bin_path reports a version meeting the minimum for core."""
    if core not in _MIN_CORE_VERSIONS:
        raise ValueError(f"Unknown core: {core}")
    ver = get_binary_version(bin_path)
    if not ver:
        return False
    return _parse_semver(ver) >= _MIN_CORE_VERSIONS[core]


def get_installed_version(core: str) -> str:
    """Return installed version string ('v26.9.9' / 'v1.14.0') or 'не установлен'."""
    bin_path = find_xray_bin() if core == "xray" else find_singbox_bin()
    if not bin_path:
        return "не установлен"
    return get_binary_version(bin_path) or "не установлен"


def check_core_update(core: str) -> dict:
    """Query GitHub Releases for latest version and compare against installed."""
    if core not in _CORE_REPOS:
        raise ValueError(f"Unknown core: {core}")
    try:
        latest = _resolve_latest_tag(_CORE_REPOS[core], timeout=10)
    except Exception:
        api_url = XRAY_RELEASE_API if core == "xray" else SINGBOX_RELEASE_API
        meta = json.loads(_http_get(api_url, timeout=10).decode("utf-8"))
        tag = str(meta.get("tag_name") or "").strip()
        latest = tag if (not tag or tag.startswith("v")) else f"v{tag}"
    installed = get_installed_version(core)
    has_update = (
        bool(latest)
        and (installed == "не установлен" or _parse_semver(latest) > _parse_semver(installed))
    )
    return {"installed": installed, "latest": latest, "has_update": has_update}


def update_core(core: str, bin_dir: Path | None = None) -> tuple[Path, str]:
    """Download latest release for 'xray' or 'sing-box' atomically."""
    if core not in ("xray", "sing-box"):
        raise ValueError(f"Unknown core: {core}")
    api_url = XRAY_RELEASE_API if core == "xray" else SINGBOX_RELEASE_API
    meta = json.loads(_http_get(api_url, timeout=15).decode("utf-8"))
    tag = str(meta.get("tag_name") or "").strip()
    latest = tag if (not tag or tag.startswith("v")) else f"v{tag}"
    assets = meta.get("assets") or []
    asset = pick_xray_asset(assets) if core == "xray" else pick_singbox_asset(assets)
    raw = _http_get(asset["browser_download_url"], timeout=120)
    dest = _resolve_dest_dir(bin_dir) / core
    path = _extract_xray(raw, dest) if core == "xray" else _extract_singbox(raw, dest)
    return path, latest
