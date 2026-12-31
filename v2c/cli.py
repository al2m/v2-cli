"""CLI entry point for v2rayN-cli (v2c)."""
import os
import shutil
import subprocess
import sys

from . import db
from .core import engine
from .subs import (
    add_subscription,
    get_active_sub_id,
    list_subscriptions,
    update_subscription,
)
from .tui import run_tui


def _fmt_status_line(st: dict) -> str:
    if st.get("singbox_pid"):
        return f"ON (sing-box pid={st['singbox_pid']})"
    if st.get("xray_pid"):
        return f"ON (xray pid={st['xray_pid']})"
    if st.get("external"):
        return "EXT"
    return "OFF"


def _cmd_status() -> int:
    st = engine.get_status()
    hw = db.get_hwid_settings()
    print(f"Статус:  {_fmt_status_line(st)}")
    print(f"Сервер:  {st.get('active_remarks') or '—'}")
    print(f"HWID:    {'ON' if hw['enabled'] else 'OFF'} ({hw['hwid']})")
    return 0


def _pick_first_server(subs: list[dict], preferred_remarks: str = "") -> dict | None:
    aid = get_active_sub_id()
    ordered = sorted(subs, key=lambda s: 0 if s["id"] == aid else 1)
    if preferred_remarks:
        for sub in ordered:
            for srv in sub.get("servers") or []:
                if not srv.get("is_header") and (srv.get("remarks") or "") == preferred_remarks:
                    return srv
    for sub in ordered:
        for srv in sub.get("servers") or []:
            if not srv.get("is_header"):
                return srv
    return None


def _ensure_sudo_cli() -> bool:
    if engine.has_sudo_access():
        return True
    if shutil.which("sudo") is None:
        print("Ошибка: команда sudo не найдена (установите sudo или запустите от root)", file=sys.stderr)
        return False
    res = subprocess.run(["sudo", "-v"], check=False)
    if res.returncode != 0:
        print("Ошибка: требуются права sudo", file=sys.stderr)
        return False
    return True


def _cmd_up() -> int:
    subs = list_subscriptions()
    preferred = db.get_kv("last_server_remarks", "") or db.get_kv("active_remarks", "") or ""
    srv = _pick_first_server(subs, preferred_remarks=preferred)
    if not srv:
        print("Нет доступных серверов. Добавьте подписку: v2c add <url>", file=sys.stderr)
        return 1
    if not _ensure_sudo_cli():
        return 1
    engine.connect(srv)
    print(f"Подключено: {srv.get('remarks') or srv.get('address')}")
    return 0


def _cmd_down() -> int:
    if not _ensure_sudo_cli():
        return 1
    engine.disconnect()
    print("Отключено")
    return 0


def _cmd_update() -> int:
    subs, total, errs = update_subscription(None)
    print(f"Обновлено подписок: {len(subs)}, серверов: {total}")
    for e in errs:
        print(f"Ошибка: {e}", file=sys.stderr)
    return 0 if (not errs or total > 0) else 1


def _cmd_add(args: list[str]) -> int:
    if not args:
        print("Использование: v2c add <url> [name]", file=sys.stderr)
        return 2
    url = args[0]
    name = " ".join(args[1:]).strip()
    sub, cnt = add_subscription(url, name=name)
    print(f"Добавлена подписка '{sub['name']}' (серверов: {cnt})")
    return 0


def _cmd_hwid(args: list[str]) -> int:
    subcmd = args[0] if args else "show"
    if subcmd == "show":
        hw = db.get_hwid_settings()
        print(f"HWID: {hw['hwid']}")
        print(f"Отправка: {'ON' if hw['enabled'] else 'OFF'}")
        return 0
    if subcmd == "set":
        if len(args) < 2 or not args[1].strip():
            print("Использование: v2c hwid set <val>", file=sys.stderr)
            return 2
        db.set_hwid(args[1].strip())
        print(f"HWID установлен: {args[1].strip()}")
        return 0
    if subcmd == "regen":
        new_id = db.regen_hwid()
        print(f"Новый HWID: {new_id}")
        return 0
    if subcmd == "toggle":
        enabled = db.toggle_hwid()
        print(f"Отправка HWID: {'ON' if enabled else 'OFF'}")
        return 0
    print(f"Неизвестная подкоманда hwid: {subcmd}", file=sys.stderr)
    return 2


def _ensure_ssl_cert_file() -> None:
    if os.environ.get("SSL_CERT_FILE"):
        return
    for cand in (
        "/etc/ssl/certs/ca-certificates.crt",
        "/etc/pki/tls/certs/ca-bundle.crt",
        "/etc/ssl/cert.pem",
        "/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem",
    ):
        if os.path.isfile(cand):
            os.environ["SSL_CERT_FILE"] = cand
            return


def main(argv: list[str] | None = None) -> int:
    _ensure_ssl_cert_file()
    args = list(sys.argv[1:] if argv is None else argv)
    if not args:
        return run_tui()
    cmd, rest = args[0], args[1:]
    try:
        if cmd == "status":
            return _cmd_status()
        if cmd in ("up", "--start"):
            return _cmd_up()
        if cmd in ("down", "--stop"):
            return _cmd_down()
        if cmd == "update":
            return _cmd_update()
        if cmd == "add":
            return _cmd_add(rest)
        if cmd == "hwid":
            return _cmd_hwid(rest)
        if cmd in ("-h", "--help", "help"):
            print(
                "v2c — TUI/CLI для Xray и sing-box\n"
                "  v2c                        запустить TUI\n"
                "  v2c --start | --stop       подключить / отключить TUN\n"
                "  v2c status | up | down | update | add <url> [name]\n"
                "  v2c hwid [show|set <val>|regen|toggle]"
            )
            return 0
        print(f"Неизвестная команда: {cmd}", file=sys.stderr)
        return 2
    except Exception as exc:
        print(f"Ошибка: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
