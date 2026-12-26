# v2rayN-cli (`v2c`)

*Minimal standalone nchat-style curses TUI for Xray and sing-box on Linux.*

![v2c TUI](docs/screenshot.jpg)

Лёгкий терминальный клиент для **Xray-core** и **sing-box** в стиле **nchat** с хранением данных в **SQLite3**, мультиподписками и нулевыми внешними зависимостями (только Python 3.11+ stdlib).

## Возможности

- **nchat-style curses TUI** — двухпанельный интерфейс с живым статусом, трафиком, вкладками подписок и логом событий.
- **Standalone Xray + sing-box** — автопоиск бинарников (`<project>/bin/` → `PATH` → `~/.local/share/v2c/bin/`), а если не найдены — автоматическое скачивание свежих релизов с GitHub прямо в `<project>/bin/`.
- **SQLite3 хранилище** — единая база `~/.local/state/v2c/v2c.db` (`WAL` + `foreign_keys` с каскадным удалением): таблицы `kv`, `subscriptions`, `servers`, `traffic_stats`, `app_traffic`, `bypass_profiles`, `bypass_exceptions`.
- **Мультиподписки** — переключение вкладок стрелками `←/→`, вставка URL из буфера по `Ctrl+V`, парсинг `vless://` (`grpc`, `xhttp` + JSON `extra`, `reality`), `trojan://`, `vmess://`, `ss://`.
- **HWID-заголовки** — генерация, ручная установка и переключение `x-hwid` при обновлении подписок.
- **Ежечасное автообновление** — выполняется внутри TUI (интервал настраивается в `[s] Настройки`, `0` выключает); при необходимости `v2c update` можно запускать по расписанию через свой systemd user timer.

## Архитектура

```text
v2rayN-cli/
├── pyproject.toml
├── v2c/
│   ├── __init__.py
│   ├── __main__.py        # python -m v2c
│   ├── cli.py             # CLI: status, up/down, update, add, hwid
│   ├── paths.py           # XDG-пути и поиск бинарников xray / sing-box
│   ├── db.py              # SQLite3 схема (kv, subscriptions, servers, traffic_stats, app_traffic, bypass_*)
│   ├── subs/              # загрузка подписок и парсеры URI / заголовков
│   ├── core/              # генерация конфигов и управление процессами
│   └── tui/               # nchat-style curses интерфейс
├── tests/                 # unittest: db, parsers, config_gen, stats, keymap, bypass, settings, engine_sudo, updater
└── docs/screenshot.jpg
```

## Установка

Требования: Linux, Python `>= 3.11`. Бинарники `xray` и (для TUN) `sing-box` ищутся в порядке `<project>/bin/` → `PATH` → `~/.local/share/v2c/bin/`, а при отсутствии автоматически скачиваются с GitHub Releases.

```bash
git clone https://github.com/al2m/v2rayN-cli.git
cd v2rayN-cli
pip install -e .
# или: uv tool install -e .
```

## Горячие клавиши TUI

| Клавиша | Действие |
| --- | --- |
| `↑` / `↓`, `j` / `k` | Выбор сервера |
| `PgUp` / `PgDn`, `g` / `G` | Прокрутка списком, переход к началу / концу |
| `←` / `→`, `h` / `l` | Переключение вкладок подписок |
| `o` | Включить / выключить VPN |
| `Enter` | Подключиться к выбранному серверу (повторно — отключиться) |
| `d` | Отключиться |
| `p` | TCP-пинг серверов (`42ms` / `timeout`) |
| `t` | Трафик по приложениям (`%`) и круговая диаграмма |
| `b` | Профили байпасса и исключения маршрутизации |
| `s` | Настройки (DNS, TUN Stack, Strict Route, IPv6, автообновление, логи, фон, HWID, обновление ядер) |
| `r` | Перезагрузить `v2c` и ядра (только в dev-режиме; в prod работает автопроверка `version.json`) |
| `a` | Добавить подписку (`Ctrl+V` вставляет URL из буфера) |
| `Ctrl+V` | Добавить подписку напрямую из буфера обмена |
| `x` | Удалить активную подписку (с подтверждением) |
| `u` | Обновить текущую подписку |
| `q` / `Ctrl+C` | Выход (в фоновом режиме VPN продолжает работать) |
| `Ctrl+Q` / `Esc` | Полный выход с остановкой VPN (в фоновом режиме) |

## CLI-команды

```bash
v2c                                # Запустить curses TUI
v2c --start | --stop               # Подключиться / отключиться (TUN, последний сервер)
v2c status                         # Статус, активный сервер, HWID
v2c up                             # Подключиться (TUN)
v2c down                           # Остановить процессы
v2c update                         # Обновить все подписки
v2c add <url> [name]               # Добавить новую подписку
v2c hwid [show|set <val>|regen|toggle]
```

## Тесты

```bash
python3 -m unittest discover -s tests -v
V2C_LIVE_TEST=1 python3 -m unittest tests/test_live.py -v  # опциональные live-тесты (без sudo)
```

## Лицензия

[MIT](LICENSE) © 2026 al2m
