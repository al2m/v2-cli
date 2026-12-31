"""Dynamic XKB layout normalization via libxkbcommon (zero hardcoded tables)."""
import ctypes
import os
import re
import subprocess
from pathlib import Path


class _XkbRuleNames(ctypes.Structure):
    _fields_ = [
        ("rules", ctypes.c_char_p),
        ("model", ctypes.c_char_p),
        ("layout", ctypes.c_char_p),
        ("variant", ctypes.c_char_p),
        ("options", ctypes.c_char_p),
    ]


def _parse_layout_csv(raw: str) -> list[str]:
    out: list[str] = []
    for part in (raw or "").split(","):
        code = part.strip()
        if code and code not in out:
            out.append(code)
    return out


def _parse_gnome_sources(raw: str) -> list[str]:
    out: list[str] = []
    for m in re.finditer(r"""\(\s*['"]xkb['"]\s*,\s*['"]([^'"]+)['"]\s*\)""", raw or ""):
        code = m.group(1).split("+", 1)[0].strip()
        if code and code not in out:
            out.append(code)
    return out


def _parse_kde_kxkbrc(raw: str) -> list[str]:
    m = re.search(r"^\s*LayoutList\s*=\s*([^\n]+)", raw or "", re.MULTILINE)
    return _parse_layout_csv(m.group(1)) if m else []


def _parse_setxkbmap_query(raw: str) -> list[str]:
    m = re.search(r"^\s*layout:\s*([^\n]+)", raw or "", re.MULTILINE | re.IGNORECASE)
    return _parse_layout_csv(m.group(1)) if m else []


def detect_xkb_layouts() -> list[str]:
    """Detect active XKB layouts across env, niri, GNOME, KDE, X11, or localectl."""
    found_single: list[str] | None = None

    def _consider(ls: list[str]) -> list[str] | None:
        nonlocal found_single
        if len(ls) >= 2:
            return ls
        if ls and not found_single:
            found_single = ls
        return None

    env = os.environ.get("XKB_DEFAULT_LAYOUT", "").strip()
    if env:
        multi = _consider(_parse_layout_csv(env))
        if multi:
            return multi

    home = Path.home()

    niri_cfg = home / ".config/niri/config.kdl"
    try:
        if niri_cfg.is_file():
            m = re.search(r'layout\s+"([^"]+)"', niri_cfg.read_text(encoding="utf-8", errors="ignore"))
            if m:
                multi = _consider(_parse_layout_csv(m.group(1)))
                if multi:
                    return multi
    except Exception:
        pass

    try:
        res = subprocess.run(
            ["gsettings", "get", "org.gnome.desktop.input-sources", "sources"],
            capture_output=True,
            text=True,
            timeout=1.0,
            check=False,
        )
        if res.returncode == 0:
            multi = _consider(_parse_gnome_sources(res.stdout))
            if multi:
                return multi
    except Exception:
        pass

    kde_cfg = home / ".config/kxkbrc"
    try:
        if kde_cfg.is_file():
            multi = _consider(_parse_kde_kxkbrc(kde_cfg.read_text(encoding="utf-8", errors="ignore")))
            if multi:
                return multi
    except Exception:
        pass

    try:
        res = subprocess.run(
            ["setxkbmap", "-query"],
            capture_output=True,
            text=True,
            timeout=1.0,
            check=False,
        )
        if res.returncode == 0:
            multi = _consider(_parse_setxkbmap_query(res.stdout))
            if multi:
                return multi
    except Exception:
        pass

    try:
        res = subprocess.run(
            ["localectl", "status"],
            capture_output=True,
            text=True,
            timeout=1.0,
            check=False,
        )
        if res.returncode == 0:
            m = re.search(r"X11 Layout:\s*([^\n]+)", res.stdout)
            if m:
                multi = _consider(_parse_layout_csv(m.group(1)))
                if multi:
                    return multi
    except Exception:
        pass

    return found_single or ["us"]


def build_layout_map(layouts: list[str] | None = None) -> dict[str, str]:
    """Map secondary-layout Unicode chars back to ASCII base layout chars via libxkbcommon."""
    ls = _parse_layout_csv(",".join(layouts)) if layouts is not None else detect_xkb_layouts()
    if len(ls) < 2:
        return {}
    try:
        lib = ctypes.CDLL("libxkbcommon.so.0")
    except OSError:
        return {}

    lib.xkb_context_new.argtypes = [ctypes.c_int]
    lib.xkb_context_new.restype = ctypes.c_void_p
    lib.xkb_context_unref.argtypes = [ctypes.c_void_p]
    lib.xkb_context_unref.restype = None
    lib.xkb_keymap_new_from_names.argtypes = [ctypes.c_void_p, ctypes.POINTER(_XkbRuleNames), ctypes.c_int]
    lib.xkb_keymap_new_from_names.restype = ctypes.c_void_p
    lib.xkb_keymap_unref.argtypes = [ctypes.c_void_p]
    lib.xkb_keymap_unref.restype = None
    lib.xkb_keymap_num_layouts_for_key.argtypes = [ctypes.c_void_p, ctypes.c_uint32]
    lib.xkb_keymap_num_layouts_for_key.restype = ctypes.c_uint32
    lib.xkb_keymap_key_get_syms_by_level.argtypes = [
        ctypes.c_void_p,
        ctypes.c_uint32,
        ctypes.c_uint32,
        ctypes.c_uint32,
        ctypes.POINTER(ctypes.POINTER(ctypes.c_uint32)),
    ]
    lib.xkb_keymap_key_get_syms_by_level.restype = ctypes.c_int
    lib.xkb_keysym_to_utf32.argtypes = [ctypes.c_uint32]
    lib.xkb_keysym_to_utf32.restype = ctypes.c_uint32

    ctx = lib.xkb_context_new(0)
    if not ctx:
        return {}
    km = None
    try:
        names = _XkbRuleNames(None, None, ",".join(ls).encode("utf-8"), None, None)
        km = lib.xkb_keymap_new_from_names(ctx, ctypes.byref(names), 0)
        if not km:
            return {}
        base_group = ls.index("us") if "us" in ls else 0
        syms_ptr = ctypes.POINTER(ctypes.c_uint32)()
        mapping: dict[str, str] = {}
        for kc in range(8, 256):
            n_layouts = int(lib.xkb_keymap_num_layouts_for_key(km, kc))
            if n_layouts <= 1 or base_group >= n_layouts:
                continue
            for level in (0, 1):
                cnt = int(lib.xkb_keymap_key_get_syms_by_level(km, kc, base_group, level, ctypes.byref(syms_ptr)))
                if cnt < 1 or not syms_ptr:
                    continue
                u_base = int(lib.xkb_keysym_to_utf32(syms_ptr[0]))
                if not (0x20 <= u_base < 128):
                    continue
                for group in range(n_layouts):
                    if group == base_group:
                        continue
                    gcnt = int(lib.xkb_keymap_key_get_syms_by_level(km, kc, group, level, ctypes.byref(syms_ptr)))
                    if gcnt < 1 or not syms_ptr:
                        continue
                    u_other = int(lib.xkb_keysym_to_utf32(syms_ptr[0]))
                    if u_other >= 128:
                        mapping.setdefault(chr(u_other), chr(u_base))
        return mapping
    except Exception:
        return {}
    finally:
        if km:
            lib.xkb_keymap_unref(km)
        lib.xkb_context_unref(ctx)


def normalize_key(ch, layout_map: dict[str, str]):
    """Normalize a single-character hotkey press using the dynamic XKB layout map."""
    if isinstance(ch, str) and len(ch) == 1:
        return layout_map.get(ch, ch)
    return ch
