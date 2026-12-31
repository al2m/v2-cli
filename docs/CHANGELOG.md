# Changelog

## v1.0.6 (2026-12-31)

- [fix] Автоопределение `SSL_CERT_FILE` при старте (`ca-certificates.crt` / `ca-bundle.crt` / `cert.pem`) — исправлен `SSL: CERTIFICATE_VERIFY_FAILED` на Arch/Fedora при запуске Nuitka-бинарника, собранного на Ubuntu 22.04.

## v1.0.5 (2026-12-31)

- [feat] GitHub Actions workflow `.github/workflows/release.yml` для сборки `v2c-linux-amd64` на Ubuntu 22.04 (Python 3.11, Nuitka `--onefile`) с проверкой `GLIBC <= 2.35` по всем бинарникам и `.so` в payload, smoke-тестом `--help` и публикацией релиза с `.sha256`.
- [feat] Автовыбор порта Clash API: основной `9090`, резервный `9091` (если `9090` занят); `stats.py` читает активный порт из `singbox_tun.json`.
- [feat] Проверка минимальных версий ядер (`sing-box >= 1.12`, `xray >= 26.0`) перед запуском; при несовместимом системном бинарнике из `PATH` скачивается актуальный в `~/.local/share/v2c/bin/`.
- [feat] Определение XKB-раскладки для GNOME (`gsettings`), KDE Plasma (`~/.config/kxkbrc`) и X11 (`setxkbmap -query`) в дополнение к `XKB_DEFAULT_LAYOUT`, Niri и `localectl`.
- [feat] Резервный поиск PID через `/proc/[0-9]*/cmdline` при отсутствии `pgrep` (`procps`).
- [feat] Проверка TTY перед запуском `curses` и обработка `SIGTERM` в TUI с сохранением последнего сервера и восстановлением терминала.
- [edit] Получение последней версии и скачивание `xray`/`sing-box` переведены на HTTP-редирект `github.com/.../releases/latest` (обход лимита GitHub API 60 req/h) с fallback на `api.github.com`.
- [edit] Захардкоженный DNS `119.29.29.29` в конфигах `xray` и `sing-box` заменён на `1.1.1.1`.
- [edit] Удалена вставка через `Ctrl+V` и утилиты `wl-paste`/`xclip`/`xsel`; используется стандартная вставка терминала `Ctrl+Shift+V`, обновлены подсказки в TUI.
- [edit] Права доступа усилены до `0700` на `CONFIG_DIR`/`STATE_DIR` и `0600` на `v2c.db`/`xray.json`.
- [edit] `install.sh` создаёт временный файл в `~/.local/bin` для атомарного `mv` при обновлении.
- [edit] Обновлён `README.md`: порядок поиска бинарников (`<project>/bin/` → `~/.local/share/v2c/bin/` → `PATH`), дефолт автообновления (1 ч), установка из исходников через `venv`/`pipx` (PEP 668).
- [fix] Работа под `root` без вызова `sudo`, а также понятные ошибки при отсутствии `sudo` или прав в `sudoers` (в CLI и TUI до открытия окна ввода пароля).
- [fix] Остановка `xray` при ошибке `start_singbox()` в `connect()`, `apply_settings()` и `apply_bypass()` (исключён зависший процесс без TUN).
- [fix] Экранирование пути конфига (`re.escape`) при поиске PID `sing-box`.
- [fix] `start_singbox()` всегда передаёт путь к совместимому `xray` через `ensure_xray()`.
