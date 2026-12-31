# Карта проекта `v2rayN-cli` (`v2c`)

> Правило сопровождения: при добавлении, переименовании, удалении или заметном изменении файлов/модулей обновляйте `map.md` в той же задаче.

## Дерево файлов

```text
v2rayN-cli/
├── .gitignore                  # Игнорирование кэшей, логов, PID, *.db*, сгенерированных конфигов и bin/
├── LICENSE                     # Лицензия MIT
├── README.md                   # Документация, горячие клавиши, CLI и запуск тестов
├── map.md                      # Карта архитектуры, поток данных и шпаргалка по модулям
├── go.mod / go.sum             # Go-модуль github.com/al2m/v2-cli (pure-Go: modernc.org/sqlite, bubbletea, lipgloss)
├── cmd/v2c/
│   └── main.go                 # Точка входа Go-бинарника (cli.Run + tui.Run)
├── internal/
│   ├── paths/
│   │   ├── paths.go            # XDG-пути, BuildProd, порты, поиск ядер xray/sing-box
│   │   └── paths_test.go
│   ├── db/
│   │   ├── db.go               # SQLite3 (modernc.org/sqlite, WAL + FK, 100% совместимая схема v2c.db)
│   │   └── db_test.go
│   ├── subs/
│   │   ├── parsers.go          # Парсинг vless/trojan/vmess/ss URI, base64/plain, dummy-строк
│   │   ├── store.go            # CRUD подписок, HTTP-обновление с HWID и fallback на локальный прокси
│   │   └── subs_test.go
│   ├── core/
│   │   ├── settings.go         # Настройки в kv (DNS, stack, strict_route, IPv6, автообновление, фон)
│   │   ├── bypass.go           # IDNA ParseTargets, OR-правила и зеркальный приоритет DNS
│   │   ├── config_gen.go       # Генерация xray.json и singbox_tun.json
│   │   ├── downloader.go       # Загрузка и проверка обновлений xray / sing-box
│   │   ├── updater.go          # Самообновление с SHA-256 и проверкой ELF-магии
│   │   ├── stats.go            # Счётчики xray / Clash API, группировка приложений
│   │   ├── engine.go           # TUN lifecycle (setsid -f, /proc pgrep fallback, single-attempt sudo)
│   │   ├── core_config_test.go
│   │   └── core_runtime_test.go
│   ├── cli/
│   │   ├── cli.go              # Команды status, up/--start, down/--stop, update, add, hwid, --help, --version
│   │   └── cli_test.go
│   └── tui/
│       ├── types.go            # Model, tea.Msg типы, хуки, загрузка состояния
│       ├── actions.go          # Фоновые tea.Cmd (подключение, пинг, обновления, stats poll)
│       ├── modals.go           # Модалки sudo, add URL, app update, dev debug menu
│       ├── render.go           # Отрисовка главного экрана (вкладки, серверы, статус, подписка, события, футер)
│       ├── app.go              # Init/Update/View, flock и Run() с syscall.Exec
│       ├── bypass_view.go      # 2-панельный экран [b] Байпасс (inline-ввод без NormalizeKey)
│       ├── settings_view.go    # 12-строчный экран [s] Настройки и обновление ядер
│       ├── stats_view.go       # Экран [t] Трафик (donut chart, список приложений, квота)
│       ├── keymap.go           # Динамический XKB-маппер без CGO
│       ├── widgets.go          # DispWidth, ClipText, PadRight, Lipgloss Styles, Box/Overlay
│       └── tui_test.go
├── pyproject.toml              # Метаданные legacy Python-версии v2c
├── version.json                # Манифест релизов prod-самообновления (версия, URL, SHA-256)
├── docs/
│   └── screenshot.jpg          # Скриншот интерфейса для README
├── v2c/
│   ├── __init__.py             # Инициализация пакета v2c
│   ├── __main__.py             # Точка входа для `python -m v2c`
│   ├── cli.py                  # CLI: --start, --stop, status, up, down, update, add, hwid + sudo
│   ├── paths.py                # XDG-пути, is_frozen_build/get_bin_dir/get_self_binary_path, порты, ядра
│   ├── db.py                   # SQLite3 (WAL + FK): kv, subscriptions, servers, traffic_*, bypass_*
│   ├── core/
│   │   ├── __init__.py         # Публичный реэкспорт ядра (engine, config_gen, downloader, settings)
│   │   ├── bypass.py           # Парсеры apps/targets и генератор OR-правил route/dns для sing-box
│   │   ├── config_gen.py       # Генерация xray.json и singbox_tun.json (DNS, TUN, IPv6, bypass)
│   │   ├── downloader.py       # Автозагрузка, проверка и атомарное обновление xray / sing-box
│   │   ├── engine.py           # Жизненный цикл TUN (xray + sing-box), sudo-хелперы, live apply_*
│   │   ├── settings.py         # Настройки в kv (DNS, stack, strict_route, IPv6, автообновление, фон)
│   │   ├── stats.py            # Счётчики xray/sing-box, группировка приложений, фильтр xray/sing-box
│   │   └── updater.py          # Детект dev/prod и самообновление с проверкой SHA-256 и ELF-магии
│   ├── subs/
│   │   ├── __init__.py         # Публичный реэкспорт парсеров и хранилища подписок
│   │   ├── parsers.py          # Парсинг vless/trojan/vmess/ss URI, заголовков и dummy-строк
│   │   └── store.py            # CRUD подписок, загрузка по HTTP и обновление с HWID
│   └── tui/
│       ├── __init__.py         # Экспорт `run_tui()`
│       ├── app.py              # Главный цикл curses, вкладки, пинг, sudo-модал, фоновый режим
│       ├── bypass_view.py      # 2-панельный экран [b] Байпасс (профили и исключения, inline-редактор)
│       ├── keymap.py           # Динамическая нормализация раскладки через libxkbcommon.so.0 (ctypes)
│       ├── settings_view.py    # Экран [s] Настройки (12 пунктов + Резолв DNS + обновление ядер)
│       ├── stats_view.py       # 2-панельный экран [t] Трафик (список приложений + donut-диаграмма)
│       └── widgets.py          # Отрисовка рамок, безопасный вывод, буфер обмена, навигация
└── tests/
    ├── test_bypass.py          # Тесты CRUD байпасса, парсеров, OR/DNS-приоритетов, sing-box check
    ├── test_config_gen.py      # Тесты outbound, symlink xray, direct перед hijack-dns, ассетов
    ├── test_db.py              # Тесты схемы SQLite, kv, HWID, каскада и кэширования init_db
    ├── test_engine_sudo.py     # Mock-тесты has_sudo_access, validate_sudo_password и setsid -f
    ├── test_keymap.py          # Тесты динамического маппинга раскладки us/ru
    ├── test_live.py            # Опциональные live-тесты (V2C_LIVE_TEST=1, без sudo, эфемерные порты)
    ├── test_parsers.py         # Тесты URI-парсеров и заголовков подписок
    ├── test_settings.py        # Тесты настроек, валидации DNS, IPv6, матрица sing-box/xray check
    ├── test_stats.py           # Тесты traffic_stats, app_traffic, нормализации и фильтрации ядер
    ├── test_tui_sel.py         # Тесты сохранения курсора сервера при авто/ручном обновлении подписок
    └── test_updater.py         # Тесты dev/prod детекта, version.json, SHA-256/ELF и футера [r]
```

## Поток данных (runtime)

```text
  v2c (CLI / TUI)
        │
        ▼
  SQLite (v2c.db) ──────────────┐
  kv, subscriptions, servers,   │
  bypass_*, traffic_*, settings │
        │                       │
        ▼                       │
  config_gen.py (+ bypass.py)   │
    ├──► xray.json              │
    └──► singbox_tun.json       │
        │                       │
        ▼                       │
  sing-box TUN (sudo setsid -f) │
    │  ▲                        │
    │  │ SOCKS5 :10808          │
    │  ▼                        │
    │  xray-core ──► Internet   │
    │  (direct rule: no loop)   │
    │                           │
    ├── Clash API :9090 ────────┼──► stats.py (AppTrafficTracker, без xray/sing-box)
    └── Xray metrics :10812 ────┘    stats.py (TrafficTracker: скорость и байты)
```

## Шпаргалка по подсистемам

- **`v2c/core/`**
  - `bypass.py`: `parse_apps`, `parse_targets`, `build_singbox_bypass_rules` (строгие OR-правила + зеркальный приоритет DNS).
  - `config_gen.py`: `resolve_server_ips`, `build_outbound`, `build_xray_config`, `build_singbox_config` (`route_exclude_address`, IPv4/IPv6, DoH/UDP DNS, `log.disabled`).
  - `downloader.py`: `ensure_xray`, `ensure_singbox`, `get_installed_version`, `check_core_update`, `update_core`.
  - `engine.py`: `has_sudo_access`, `validate_sudo_password`, `needs_singbox_restart`, `connect`, `disconnect`, `apply_bypass`, `apply_settings`, `get_status`.
  - `settings.py`: `DEFAULT_SETTINGS`, `get_settings`, `set_setting` (валидация IP/DoH DNS, `dns_resolve_mode`), `fmt_hours_ru`.
  - `stats.py`: `parse_xray_vars`, `fetch_xray_counters`, `TrafficTracker`, `fetch_singbox_connections`, `normalize_app_name`, `is_internal_core_process`, `AppTrafficTracker`.
  - `updater.py`: `is_prod_build`, `get_app_version`, `check_app_update`, `download_and_install_update` (SHA-256 + ELF).
- **`v2c/subs/`**
  - `parsers.py`: `parse_uri`, `parse_sub_body`, `parse_vless_uri`, `parse_trojan_uri`, `parse_vmess_uri`, `parse_ss_uri`, `parse_userinfo`, `decode_profile_title`, `is_dummy_node`.
  - `store.py`: `list_subscriptions`, `add_subscription`, `update_subscription`, `delete_subscription`, `get_active_sub_id`, `set_active_sub_id`.
- **`v2c/tui/`**
  - `app.py`: `V2CTui`, `acquire_tui_lock`, `release_tui_lock`, `run_tui` (локфайл `v2c.lock`, отключение `IXON` для `Ctrl+Q`, `ESCDELAY=25`, `_modal_sudo_password`, 2-строчный футер).
  - `bypass_view.py`: `BypassState`, `render_bypass_view` (профили и исключения 30%/70%, inline-ввод без `normalize_key`).
  - `settings_view.py`: `SettingsState`, `render_settings_view` (12 строк, `Резолв DNS`, один динамический статус на строку ядра).
  - `stats_view.py`: `render_stats_view` (список приложений с `%` + круговая donut-диаграмма с коррекцией пропорций).
  - `keymap.py`: `detect_xkb_layouts` (env → niri → localectl), `build_layout_map`, `normalize_key`.
  - `widgets.py`: `safe_add`, `draw_box`, `clip_text`, `disp_width`, `fmt_bytes`, `fmt_date`, `read_clipboard`, `move_sel`.
- **`tests/`**
  - Offline (по умолчанию): `python3 -m unittest discover -s tests -v`.
  - Live (без `sudo`, эфемерные порты): `V2C_LIVE_TEST=1 python3 -m unittest tests/test_live.py -v`.
