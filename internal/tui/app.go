package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/al2m/v2-cli/internal/core"
	"github.com/al2m/v2-cli/internal/db"
	"github.com/al2m/v2-cli/internal/paths"
)

func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{tickCmd()}
	if m.isProd {
		cmds = append(cmds, func() tea.Msg {
			info, err := checkAppUpdateFn()
			if err != nil || info == nil {
				return nil
			}
			return appUpdateAvailMsg{info: *info}
		})
	}
	for _, coreName := range []string{"xray", "sing-box"} {
		name := coreName
		cmds = append(cmds, func() tea.Msg {
			info, err := checkCoreUpdateFn(name)
			if err != nil || !info.HasUpdate {
				return nil
			}
			return startupCoreUpdateMsg{core: name, info: info}
		})
	}
	return tea.Batch(cmds...)
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.adjustScroll()
		return m, nil

	case tickMsg:
		now := time.Time(msg)
		var cmds []tea.Cmd
		if now.Sub(m.lastStatusTS) >= 1500*time.Millisecond {
			m.refreshStatus()
		}
		if cmd := m.pollTraffic(false); cmd != nil {
			cmds = append(cmds, cmd)
		}
		if !m.busy && m.modal == "" && !m.nextAutoUpd.IsZero() && !now.Before(m.nextAutoUpd) && len(m.subs) > 0 {
			if cmd := m.actionUpdate(true); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		if m.busy {
			m.spinIdx++
		}
		if m.pendingUpdate != nil && m.viewMode == "main" && !m.busy && m.modal == "" {
			m.updateInfo = m.pendingUpdate
			m.pendingUpdate = nil
			m.updateSel = 0
			m.modal = "update"
		}
		cmds = append(cmds, tickCmd())
		return m, tea.Batch(cmds...)

	case startupCoreUpdateMsg:
		m.settingsState.ApplyCoreEvent(settingsCoreMsg{
			core: msg.core, state: "available", latest: msg.info.Latest, extra: msg.info.Installed,
		})
		lbl := "sing-box"
		if msg.core == "xray" {
			lbl = "Xray"
		}
		m.log(fmt.Sprintf("Доступно обновление %s: %s → %s ([s] Настройки)", lbl, msg.info.Installed, msg.info.Latest))
		return m, nil

	case appUpdateAvailMsg:
		info := msg.info
		m.pendingUpdate = &info
		if m.viewMode == "main" && !m.busy && m.modal == "" {
			m.updateInfo = m.pendingUpdate
			m.pendingUpdate = nil
			m.updateSel = 0
			m.modal = "update"
		}
		return m, nil

	case settingsCoreMsg:
		m.settingsState.ApplyCoreEvent(msg)
		if msg.state == "updated" {
			m.log(fmt.Sprintf("Обновлено %s: %s", msg.core, msg.latest))
		} else if msg.state == "error" {
			m.log(fmt.Sprintf("Ошибка обновления %s", msg.core))
		}
		return m, nil

	case statsPollMsg:
		m.statsPolling = false
		if msg.key != "" && msg.counters != nil {
			m.upBPS, m.downBPS = m.tracker.Poll(msg.key, msg.rem, msg.subID, msg.counters, "", nil)
		}
		if msg.connsOK {
			m.appTracker.Poll(msg.conns, true, "")
		}
		if m.viewMode == "stats" {
			m.statsRows, _ = db.ListTrafficStats(50, "")
			m.appRows, _ = db.ListAppTraffic(50, "")
		}
		return m, nil

	case sudoResultMsg:
		if m.modal != "sudo" || !m.sudoChecking || msg.gen != m.sudoGen {
			return m, nil
		}
		m.sudoChecking = false
		if msg.ok {
			cb := m.sudoOnOK
			m.sudoOnOK = nil
			m.sudoErr = ""
			m.modal = ""
			if cb != nil {
				cmd := cb(&m)
				return m, cmd
			}
			return m, nil
		}
		errMsg := msg.errMsg
		if errMsg == "" {
			errMsg = "Неверный пароль, попробуйте ещё раз"
		}
		m.sudoErr = errMsg
		return m, nil

	case workerDoneMsg:
		m.busy = false
		m.busyLabel = ""
		var cmds []tea.Cmd
		if msg.err != nil {
			m.log(fmt.Sprintf("Ошибка (%s): %s", msg.label, msg.err.Error()))
		} else if msg.fn != nil {
			if cmd := msg.fn(&m); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		if !m.quitting && !m.busy && m.bypassDirty {
			m.bypassDirty = false
			if cmd := m.actionApplyBypass(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		} else if !m.quitting && !m.busy && m.settingsDirty {
			m.settingsDirty = false
			if cmd := m.actionApplySettings(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		return m, tea.Batch(cmds...)

	case tea.KeyMsg:
		cmd := m.handleKey(msg)
		return m, cmd
	}
	return m, nil
}

func (m *Model) handleKey(msg tea.KeyMsg) tea.Cmd {
	if m.modal != "" {
		return m.handleModalKey(msg)
	}
	if m.viewMode == "settings" {
		if !m.settingsState.Editing && msg.Type == tea.KeyCtrlC {
			m.quitting = true
			return tea.Quit
		}
		exit, cmd := m.settingsState.HandleKey(msg, m.layoutMap, m.actionApplySettings)
		if exit {
			m.cfgSettings = core.GetSettings("")
			m.recomputeAutoUpdate()
			m.viewMode = "main"
		}
		return cmd
	}
	if m.viewMode == "bypass" {
		if !m.bypass.Editing && msg.Type == tea.KeyCtrlC {
			m.quitting = true
			return tea.Quit
		}
		exit, cmd := m.bypass.HandleKey(msg, m.layoutMap, m.actionApplyBypass)
		if exit {
			m.viewMode = "main"
			if prof, _ := db.GetActiveBypassProfile(""); prof != nil {
				nm := prof.Name
				if nm == "" {
					nm = "Без имени"
				}
				m.activeBypassName = nm
			} else {
				m.activeBypassName = ""
			}
		}
		return cmd
	}

	k := msg.String()
	if msg.Type == tea.KeyRunes && len(msg.Runes) == 1 {
		k = NormalizeKey(string(msg.Runes[0]), m.layoutMap)
	}

	if m.viewMode == "stats" {
		switch {
		case msg.Type == tea.KeyCtrlC:
			m.quitting = true
			return tea.Quit
		case m.confirmClearStats:
			m.confirmClearStats = false
			if k == "c" || k == "C" {
				_ = db.ClearTrafficStats("")
				_ = db.ClearAppTraffic("")
				m.statsRows = nil
				m.appRows = nil
				m.log("Статистика сброшена")
			}
		case k == "t" || k == "T" || msg.Type == tea.KeyEsc || k == "q" || k == "Q":
			m.confirmClearStats = false
			m.viewMode = "main"
		case k == "r" || k == "R":
			m.statsRows, _ = db.ListTrafficStats(50, "")
			m.appRows, _ = db.ListAppTraffic(50, "")
			m.log("Статистика обновлена")
			return m.pollTraffic(true)
		case k == "c" || k == "C":
			m.confirmClearStats = true
		}
		return nil
	}

	if msg.Type == tea.KeyCtrlC {
		m.quitting = true
		return tea.Quit
	}
	if m.confirmDel {
		if k == "x" || k == "X" {
			m.actionDelete()
		} else {
			m.confirmDel = false
			m.log("Удаление отменено")
		}
		return nil
	}
	bg := m.cfgSettings.RunInBackground
	if k == "q" || k == "Q" {
		if bg {
			m.quitting = true
			return tea.Quit
		}
		return m.actionFullQuit()
	}
	if bg && (msg.Type == tea.KeyCtrlQ || msg.Type == tea.KeyEsc) {
		return m.actionFullQuit()
	}

	srvs := m.servers()
	switch {
	case msg.Type == tea.KeyUp || k == "k":
		m.sel = MoveSel(srvs, m.sel, -1)
		m.adjustScroll()
	case msg.Type == tea.KeyDown || k == "j":
		m.sel = MoveSel(srvs, m.sel, 1)
		m.adjustScroll()
	case msg.Type == tea.KeyPgUp:
		m.sel = MoveSel(srvs, m.sel, -10)
		m.adjustScroll()
	case msg.Type == tea.KeyPgDown:
		m.sel = MoveSel(srvs, m.sel, 10)
		m.adjustScroll()
	case k == "g":
		m.sel = FirstSelectable(srvs)
		m.adjustScroll()
	case k == "G":
		if len(srvs) > 0 {
			m.sel = MoveSel(srvs, 0, len(srvs))
			m.adjustScroll()
		}
	case msg.Type == tea.KeyLeft || k == "h":
		m.switchSub(-1)
	case msg.Type == tea.KeyRight || k == "l":
		m.switchSub(1)
	case msg.Type == tea.KeyEnter:
		return m.actionConnect()
	case k == "o" || k == "O":
		return m.actionToggleVPN()
	case k == "d" || k == "D":
		if !m.isProd {
			m.debugSel = 0
			m.modal = "debug"
			return nil
		}
		return m.actionDisconnect()
	case k == "p" || k == "P":
		return m.actionPing()
	case k == "t" || k == "T":
		m.confirmClearStats = false
		m.statsRows, _ = db.ListTrafficStats(50, "")
		m.appRows, _ = db.ListAppTraffic(50, "")
		m.viewMode = "stats"
		return m.pollTraffic(true)
	case k == "b" || k == "B":
		m.bypass.Open()
		m.viewMode = "bypass"
	case k == "s" || k == "S":
		m.settingsState.Open()
		m.viewMode = "settings"
	case (k == "r" || k == "R") && !m.isProd:
		return m.actionDevReload()
	case k == "u" || k == "U":
		return m.actionUpdate(false)
	case k == "a" || k == "A":
		m.addBuf = ""
		m.modal = "add"
	case k == "x" || k == "X":
		m.actionDelete()
	}
	return nil
}

func (m Model) View() string {
	if m.width <= 0 || m.height <= 0 {
		return ""
	}
	var base string
	switch m.viewMode {
	case "settings":
		base = RenderSettingsView(m.width, m.height, &m.settingsState, m.styles)
	case "bypass":
		base = RenderBypassView(m.width, m.height, &m.bypass, m.styles)
	case "stats":
		base = RenderStatsView(m.width, m.height, m.subs, m.appRows, m.upBPS, m.downBPS, m.styles, m.confirmClearStats)
	default:
		base = m.renderMain()
	}
	if m.modal != "" {
		return m.renderModal(base)
	}
	return base
}

// AcquireTUILock acquires a non-blocking exclusive flock for the interactive TUI.
func AcquireTUILock(lockPath string) *os.File {
	if lockPath == "" {
		lockPath = paths.LockFile()
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil
	}
	fh, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil
	}
	if err := unix.Flock(int(fh.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = fh.Close()
		return nil
	}
	_ = fh.Truncate(0)
	_, _ = fh.Seek(0, 0)
	_, _ = fmt.Fprintf(fh, "%d\n", os.Getpid())
	return fh
}

// ReleaseTUILock releases and closes the flock file handle.
func ReleaseTUILock(fh *os.File) {
	if fh == nil {
		return
	}
	_ = unix.Flock(int(fh.Fd()), unix.LOCK_UN)
	_ = fh.Close()
}

// Run launches the interactive Bubble Tea TUI.
func Run() int {
	if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Fprintln(os.Stderr, "Ошибка: интерактивный терминал (TTY) недоступен")
		return 1
	}
	lockFH := AcquireTUILock("")
	if lockFH == nil {
		fmt.Fprintln(os.Stderr, "v2c уже запущен в другом окне.")
		return 1
	}
	defer ReleaseTUILock(lockFH)

	m := NewModel()
	p := tea.NewProgram(m, tea.WithAltScreen())
	finalModel, err := p.Run()
	if fm, ok := finalModel.(Model); ok {
		fm.saveLastServer()
		if fm.restartRequested {
			ReleaseTUILock(lockFH)
			exe := paths.SelfBinaryPath()
			if execErr := syscall.Exec(exe, os.Args, os.Environ()); execErr != nil {
				fmt.Fprintf(os.Stderr, "Ошибка перезапуска %s: %v\n", exe, execErr)
				return 1
			}
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "Ошибка TUI: %v\n", err)
		return 1
	}
	return 0
}
