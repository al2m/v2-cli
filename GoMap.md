# Карта Go-версии `v2rayN-cli` (`v2c`, ветка `GoBuild`)

> Статический бинарник `CGO_ENABLED=0` без зависимости от glibc. SQLite через `modernc.org/sqlite` со 100% совместимой схемой `v2c.db`. TUI на Bubble Tea (`charmbracelet/bubbletea` + `lipgloss`).

## Дерево файлов

```text
v2rayN-cli/
├── go.mod / go.sum             # Модуль github.com/al2m/v2-cli (pure-Go зависимости)
├── GoMap.md                    # Эта карта Go-архитектуры
├── map.md                      # Карта legacy Python-версии
├── cmd/
│   └── v2c/
│       └── main.go             # Точка входа (cli.Run + tui.Run)
├── dist/
│   └── v2c                     # Статический prod-бинарник (gitignored, 13M, stripped)
└── internal/
    ├── paths/
    │   ├── paths.go            # XDG-пути, BuildProd, порты, поиск ядер xray/sing-box
    │   └── paths_test.go
    ├── db/
    │   ├── db.go               # SQLite (WAL, busy_timeout=10000, foreign_keys=ON, chmod 0600)
    │   └── db_test.go          # Включая проверку совместимости с копией живой v2c.db
    ├── subs/
    │   ├── parsers.go          # VLESS/Trojan/VMess/SS URI, base64/plain, dummy-строки
    │   ├── store.go            # CRUD подписок, HTTP-загрузка с HWID и local proxy fallback
    │   └── subs_test.go
    ├── core/
    │   ├── settings.go         # Настройки в kv (DNS, stack, strict_route, IPv6, автообновление, фон)
    │   ├── bypass.go           # IDNA ParseTargets, OR-правила route/dns и приоритеты sing-box
    │   ├── config_gen.go       # Генерация xray.json и singbox_tun.json
    │   ├── downloader.go       # Загрузка и проверка обновлений xray / sing-box
    │   ├── updater.go          # Самообновление v2c (SHA-256 + ELF-магия)
    │   ├── stats.go            # Счётчики xray / Clash API, группировка приложений
    │   ├── engine.go           # TUN lifecycle (setsid -f, /proc pgrep fallback, single-attempt sudo)
    │   ├── core_config_test.go # Проверка конфигов реальными xray/sing-box
    │   └── core_runtime_test.go
    ├── cli/
    │   ├── cli.go              # status, up/--start, down/--stop, update, add, hwid, --help, --version
    │   └── cli_test.go
    └── tui/
        ├── types.go            # Model, tea.Msg, хуки, загрузка состояния
        ├── actions.go          # Фоновые tea.Cmd (подключение, пинг, обновления, stats poll)
        ├── modals.go           # Модалки: sudo, add URL, app update, dev debug menu
        ├── render.go           # Главный экран (вкладки, серверы, статус, подписка, события, футер)
        ├── app.go              # Init/Update/View, flock (v2c.lock) и Run() с syscall.Exec
        ├── bypass_view.go      # 2-панельный экран [b] Байпасс (inline-ввод без NormalizeKey)
        ├── settings_view.go    # 12-строчный экран [s] Настройки и обновление ядер
        ├── stats_view.go       # 2-панельный экран [t] Трафик (donut chart, приложения, квота)
        ├── keymap.go           # Динамический XKB-маппер (без CGO)
        ├── widgets.go          # DispWidth, ClipText, PadRight, FmtBytes, Lipgloss Styles, Box/Overlay
        └── tui_test.go
```

## Тесты и сборка

```bash
# Все тесты без CGO
CGO_ENABLED=0 go test -count=1 ./...

# Статический prod-бинарник (без зависимости от glibc)
CGO_ENABLED=0 go build -trimpath \
  -ldflags="-s -w -X github.com/al2m/v2-cli/internal/paths.BuildProd=1" \
  -o dist/v2c ./cmd/v2c

file dist/v2c
ldd dist/v2c
```
