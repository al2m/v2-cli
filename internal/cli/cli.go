// Package cli implements the non-interactive CLI commands for v2c.
package cli

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/al2m/v2-cli/internal/core"
	"github.com/al2m/v2-cli/internal/db"
	"github.com/al2m/v2-cli/internal/paths"
	"github.com/al2m/v2-cli/internal/subs"
)

// Hooks allow unit tests to intercept sudo checks and engine calls cleanly.
var (
	hasSudoAccessFn = core.HasSudoAccess
	lookPathFn      = exec.LookPath
	getStatusFn     = func() core.Status { return core.GetStatus("") }
	connectFn       = func(s db.Server) error { return core.Connect(s, "") }
	disconnectFn    = core.Disconnect
	runSudoVFn      = func() error {
		cmd := exec.Command("sudo", "-v")
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		return cmd.Run()
	}
)

func fmtStatusLine(st core.Status) string {
	if st.SingboxPID > 0 {
		return fmt.Sprintf("ON (sing-box pid=%d)", st.SingboxPID)
	}
	if st.XrayPID > 0 {
		return fmt.Sprintf("ON (xray pid=%d)", st.XrayPID)
	}
	if st.External {
		return "EXT"
	}
	return "OFF"
}

func cmdStatus(stdout io.Writer) int {
	st := getStatusFn()
	hw, _ := db.GetHWIDSettings("")
	rem := st.ActiveRemarks
	if rem == "" {
		rem = "—"
	}
	hwState := "OFF"
	if hw.Enabled {
		hwState = "ON"
	}
	fmt.Fprintf(stdout, "Статус:  %s\n", fmtStatusLine(st))
	fmt.Fprintf(stdout, "Сервер:  %s\n", rem)
	fmt.Fprintf(stdout, "HWID:    %s (%s)\n", hwState, hw.HWID)
	return 0
}

func pickFirstServer(list []subs.Subscription, activeID, preferredRemarks string) *db.Server {
	ordered := make([]subs.Subscription, 0, len(list))
	for _, s := range list {
		if s.ID == activeID {
			ordered = append(ordered, s)
		}
	}
	for _, s := range list {
		if s.ID != activeID {
			ordered = append(ordered, s)
		}
	}
	if preferredRemarks != "" {
		for _, sub := range ordered {
			for i := range sub.Servers {
				srv := &sub.Servers[i]
				if !srv.IsHeader && srv.Remarks == preferredRemarks {
					return srv
				}
			}
		}
	}
	for _, sub := range ordered {
		for i := range sub.Servers {
			srv := &sub.Servers[i]
			if !srv.IsHeader {
				return srv
			}
		}
	}
	return nil
}

func ensureSudoCLI(stderr io.Writer) bool {
	if hasSudoAccessFn() {
		return true
	}
	if _, err := lookPathFn("sudo"); err != nil {
		fmt.Fprintln(stderr, "Ошибка: команда sudo не найдена (установите sudo или запустите от root)")
		return false
	}
	if err := runSudoVFn(); err != nil {
		fmt.Fprintln(stderr, "Ошибка: требуются права sudo")
		return false
	}
	return true
}

func cmdUp(stdout, stderr io.Writer) int {
	list, err := subs.ListSubscriptions("")
	if err != nil {
		fmt.Fprintf(stderr, "Ошибка: %v\n", err)
		return 1
	}
	preferred, _ := db.GetKV("last_server_remarks", "", "")
	if preferred == "" {
		preferred, _ = db.GetKV("active_remarks", "", "")
	}
	aid, _ := subs.GetActiveSubID("")
	srv := pickFirstServer(list, aid, preferred)
	if srv == nil {
		fmt.Fprintln(stderr, "Нет доступных серверов. Добавьте подписку: v2c add <url>")
		return 1
	}
	if !ensureSudoCLI(stderr) {
		return 1
	}
	if err := connectFn(*srv); err != nil {
		fmt.Fprintf(stderr, "Ошибка: %v\n", err)
		return 1
	}
	label := srv.Remarks
	if label == "" {
		label = srv.Address
	}
	fmt.Fprintf(stdout, "Подключено: %s\n", label)
	return 0
}

func cmdDown(stdout, stderr io.Writer) int {
	if !ensureSudoCLI(stderr) {
		return 1
	}
	disconnectFn()
	fmt.Fprintln(stdout, "Отключено")
	return 0
}

func cmdUpdate(stdout, stderr io.Writer) int {
	list, total, errs, err := subs.UpdateSubscription("", "")
	if err != nil {
		fmt.Fprintf(stderr, "Ошибка: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "Обновлено подписок: %d, серверов: %d\n", len(list), total)
	for _, e := range errs {
		fmt.Fprintf(stderr, "Ошибка: %s\n", e)
	}
	if len(errs) == 0 || total > 0 {
		return 0
	}
	return 1
}

func cmdAdd(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "Использование: v2c add <url> [name]")
		return 2
	}
	url := args[0]
	name := strings.TrimSpace(strings.Join(args[1:], " "))
	sub, cnt, err := subs.AddSubscription(url, name, "")
	if err != nil {
		fmt.Fprintf(stderr, "Ошибка: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "Добавлена подписка '%s' (серверов: %d)\n", sub.Name, cnt)
	return 0
}

func cmdHWID(args []string, stdout, stderr io.Writer) int {
	subcmd := "show"
	if len(args) > 0 {
		subcmd = args[0]
	}
	switch subcmd {
	case "show":
		hw, err := db.GetHWIDSettings("")
		if err != nil {
			fmt.Fprintf(stderr, "Ошибка: %v\n", err)
			return 1
		}
		state := "OFF"
		if hw.Enabled {
			state = "ON"
		}
		fmt.Fprintf(stdout, "HWID: %s\n", hw.HWID)
		fmt.Fprintf(stdout, "Отправка: %s\n", state)
		return 0
	case "set":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			fmt.Fprintln(stderr, "Использование: v2c hwid set <val>")
			return 2
		}
		val := strings.TrimSpace(args[1])
		if err := db.SetHWID(val, ""); err != nil {
			fmt.Fprintf(stderr, "Ошибка: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "HWID установлен: %s\n", val)
		return 0
	case "regen":
		newID, err := db.RegenHWID("")
		if err != nil {
			fmt.Fprintf(stderr, "Ошибка: %v\n", err)
			return 1
		}
		fmt.Fprintf(stdout, "Новый HWID: %s\n", newID)
		return 0
	case "toggle":
		enabled, err := db.ToggleHWID("")
		if err != nil {
			fmt.Fprintf(stderr, "Ошибка: %v\n", err)
			return 1
		}
		state := "OFF"
		if enabled {
			state = "ON"
		}
		fmt.Fprintf(stdout, "Отправка HWID: %s\n", state)
		return 0
	default:
		fmt.Fprintf(stderr, "Неизвестная подкоманда hwid: %s\n", subcmd)
		return 2
	}
}

func printHelp(stdout io.Writer) {
	fmt.Fprintln(stdout, "v2c — TUI/CLI для Xray и sing-box")
	fmt.Fprintln(stdout, "  v2c                        запустить TUI")
	fmt.Fprintln(stdout, "  v2c --start | --stop       подключить / отключить TUN")
	fmt.Fprintln(stdout, "  v2c status | up | down | update | add <url> [name]")
	fmt.Fprintln(stdout, "  v2c hwid [show|set <val>|regen|toggle]")
	fmt.Fprintln(stdout, "  v2c --version              показать версию")
}

// Run executes CLI dispatch with args and invokes runTUI when args is empty.
func Run(args []string, stdout, stderr io.Writer, runTUI func() int) int {
	if len(args) == 0 {
		return runTUI()
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "status":
		return cmdStatus(stdout)
	case "up", "--start":
		return cmdUp(stdout, stderr)
	case "down", "--stop":
		return cmdDown(stdout, stderr)
	case "update":
		return cmdUpdate(stdout, stderr)
	case "add":
		return cmdAdd(rest, stdout, stderr)
	case "hwid":
		return cmdHWID(rest, stdout, stderr)
	case "-v", "--version", "version":
		fmt.Fprintf(stdout, "v2c v%s\n", paths.AppVersion)
		return 0
	case "-h", "--help", "help":
		printHelp(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "Неизвестная команда: %s\n", cmd)
		return 2
	}
}
