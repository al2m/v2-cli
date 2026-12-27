"""Standalone core config generation and process engine for v2c."""
from .config_gen import build_outbound, build_singbox_config, build_xray_config
from .downloader import (
    check_core_update,
    ensure_singbox,
    ensure_xray,
    get_installed_version,
    update_core,
)
from .engine import (
    apply_bypass,
    apply_settings,
    connect,
    disconnect,
    get_status,
    has_sudo_access,
    needs_singbox_restart,
    port_open,
    validate_sudo_password,
    validate_sudo_password_detail,
)
from .settings import DEFAULT_SETTINGS, fmt_hours_ru, get_settings, set_setting
from .updater import (
    check_app_update,
    download_and_install_update,
    get_app_version,
    is_prod_build,
)

__all__ = [
    "DEFAULT_SETTINGS",
    "build_outbound",
    "build_xray_config",
    "build_singbox_config",
    "check_app_update",
    "check_core_update",
    "download_and_install_update",
    "ensure_xray",
    "ensure_singbox",
    "fmt_hours_ru",
    "get_app_version",
    "get_installed_version",
    "get_settings",
    "is_prod_build",
    "set_setting",
    "update_core",
    "apply_bypass",
    "apply_settings",
    "connect",
    "disconnect",
    "get_status",
    "has_sudo_access",
    "needs_singbox_restart",
    "port_open",
    "validate_sudo_password",
    "validate_sudo_password_detail",
]
