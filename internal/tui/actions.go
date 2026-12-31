package tui

import (
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/al2m/v2-cli/internal/core"
	"github.com/al2m/v2-cli/internal/db"
	"github.com/al2m/v2-cli/internal/subs"
)

func tickCmd() tea.Cmd {
	return tea.Tick(tickInterval, func(t time.Time) tea.Msg {
		return tickMsg(t)
	})
}

func (m *Model) runWorker(label string, fn func() (func(*Model) tea.Cmd, error)) tea.Cmd {
	if m.busy {
		m.log("Занят, подождите…")
		return nil
	}
	m.busy = true
	m.busyLabel = label
	return func() tea.Msg {
		cb, err := fn()
		return workerDoneMsg{label: label, fn: cb, err: err}
	}
}

func (m *Model) ensureSudo(onOK func(*Model) tea.Cmd) (bool, tea.Cmd) {
	if hasSudoAccessFn() {
		return true, onOK(m)
	}
	if _, err := lookPathFn("sudo"); err != nil {
		m.log("Ошибка: sudo не найден (запустите от root или установите sudo)")
		return false, nil
	}
	m.modal = "sudo"
	m.sudoBuf = ""
	m.sudoErr = ""
	m.sudoChecking = false
	m.sudoGen++
	m.sudoOnOK = onOK
	m.sudoCancelMsg = "Отменено: нужны права sudo"
	return false, nil
}

func (m *Model) pollTraffic(force bool) tea.Cmd {
	hasXray := m.status.XrayPID > 0
	hasSB := m.status.SingboxPID > 0
	if !hasXray && !hasSB {
		m.upBPS, m.downBPS = 0, 0
		return nil
	}
	if m.statsPolling || (m.busy && !force) {
		return nil
	}
	now := time.Now()
	if !force && now.Sub(m.lastStatsTS) < 2500*time.Millisecond {
		return nil
	}
	info := m.activeServerInfo()
	if hasXray && info[0] == "" && !hasSB {
		return nil
	}
	m.lastStatsTS = now
	m.statsPolling = true
	return func() tea.Msg {
		var counters *core.Counters
		var conns []core.Connection
		connsOK := false
		if hasXray && info[0] != "" {
			counters = core.FetchXrayCounters("", 0, 250*time.Millisecond)
		}
		if hasSB {
			conns, connsOK = core.FetchSingboxConnections("", 0, 250*time.Millisecond)
		}
		return statsPollMsg{
			key: info[0], rem: info[1], subID: info[2],
			counters: counters, conns: conns, connsOK: connsOK,
		}
	}
}

func (m *Model) switchSub(delta int) {
	if len(m.subs) == 0 {
		return
	}
	m.confirmDel = false
	m.subIdx = modIdx(m.subIdx+delta, len(m.subs))
	sub := m.subs[m.subIdx]
	_ = subs.SetActiveSubID(sub.ID, "")
	srvs := m.servers()
	m.sel = FirstSelectable(srvs)
	m.scroll = 0
	nm := sub.Name
	if nm == "" {
		nm = sub.ID
	}
	m.log("Подписка: " + nm)
}

func (m *Model) actionApplyBypass() tea.Cmd {
	if prof, _ := db.GetActiveBypassProfile(""); prof != nil {
		nm := prof.Name
		if nm == "" {
			nm = "Без имени"
		}
		m.activeBypassName = nm
	} else {
		m.activeBypassName = ""
	}
	if m.status.XrayPID == 0 || m.status.SingboxPID == 0 {
		return nil
	}
	if m.busy {
		m.bypassDirty = true
		return nil
	}
	_, cmd := m.ensureSudo(func(m *Model) tea.Cmd {
		return m.runWorker("Применение байпасса", func() (func(*Model) tea.Cmd, error) {
			reloaded, err := applyBypassFn()
			if err != nil {
				return nil, err
			}
			return func(m *Model) tea.Cmd {
				if reloaded {
					m.appTracker.Reset()
				}
				m.refreshStatus()
				if reloaded {
					nm := m.activeBypassName
					if nm == "" {
						nm = "выкл"
					}
					m.log("Байпасс применён: " + nm)
				}
				return nil
			}, nil
		})
	})
	return cmd
}

func (m *Model) actionApplySettings() tea.Cmd {
	m.cfgSettings = core.GetSettings("")
	m.recomputeAutoUpdate()
	if m.status.XrayPID == 0 || m.status.SingboxPID == 0 {
		return nil
	}
	if m.busy {
		m.settingsDirty = true
		return nil
	}
	_, cmd := m.ensureSudo(func(m *Model) tea.Cmd {
		return m.runWorker("Применение настроек", func() (func(*Model) tea.Cmd, error) {
			reloaded, err := applySettingsFn()
			if err != nil {
				return nil, err
			}
			return func(m *Model) tea.Cmd {
				if reloaded {
					m.appTracker.Reset()
					if key := m.activeServerInfo()[0]; key != "" {
						m.tracker.StartSession(key, nil)
					}
				}
				m.refreshStatus()
				if reloaded {
					m.log("Настройки применены")
				}
				return nil
			}, nil
		})
	})
	return cmd
}

func (m *Model) actionConnect() tea.Cmd {
	srvs := m.servers()
	if len(srvs) == 0 || m.sel < 0 || m.sel >= len(srvs) || !IsSelectable(srvs[m.sel]) {
		return nil
	}
	srv := srvs[m.sel]
	isUp := m.status.XrayPID > 0 || m.status.SingboxPID > 0
	if isUp && m.status.ActiveRemarks != "" && srv.Remarks == m.status.ActiveRemarks {
		return m.actionDisconnect()
	}
	startConnect := func(m *Model) tea.Cmd {
		newInfo := m.serverInfoFor(srv, m.activeSub())
		var prevInfo [3]string
		hasXray := m.status.XrayPID > 0
		hasSB := m.status.SingboxPID > 0
		if hasXray {
			prevInfo = m.activeServerInfo()
		}
		label := srv.Remarks
		if label == "" {
			label = srv.Address
		}
		return m.runWorker("Подкл "+label, func() (func(*Model) tea.Cmd, error) {
			var counters *core.Counters
			var conns []core.Connection
			connsOK := false
			if hasXray && prevInfo[0] != "" {
				counters = core.FetchXrayCounters("", 0, 250*time.Millisecond)
			}
			if hasSB {
				conns, connsOK = core.FetchSingboxConnections("", 0, 250*time.Millisecond)
			}
			if err := connectFn(srv); err != nil {
				return nil, err
			}
			return func(m *Model) tea.Cmd {
				if prevInfo[0] != "" && counters != nil {
					m.tracker.Poll(prevInfo[0], prevInfo[1], prevInfo[2], counters, "", nil)
				}
				if connsOK {
					m.appTracker.Poll(conns, true, "")
				}
				m.connectedInfo = newInfo
				m.hasConnectedInfo = true
				_ = db.SetKV("connected_server_key", newInfo[0], "")
				_ = db.SetKV("connected_sub_id", newInfo[2], "")
				if newInfo[1] != "" {
					_ = db.SetKV("last_server_remarks", newInfo[1], "")
				}
				m.tracker.StartSession(newInfo[0], nil)
				m.upBPS, m.downBPS = 0, 0
				m.lastStatsTS = time.Now()
				m.refreshStatus()
				m.log("Подключено: " + label)
				return nil
			}, nil
		})
	}
	if needsSingboxRestartFn(srv) {
		_, cmd := m.ensureSudo(startConnect)
		return cmd
	}
	return startConnect(m)
}

func (m *Model) actionToggleVPN() tea.Cmd {
	if m.status.XrayPID > 0 || m.status.SingboxPID > 0 {
		return m.actionDisconnect()
	}
	srvs := m.servers()
	if len(srvs) == 0 {
		m.log("Нет доступных серверов")
		return nil
	}
	if m.sel < 0 || m.sel >= len(srvs) || !IsSelectable(srvs[m.sel]) {
		m.sel = FirstSelectable(srvs)
	}
	return m.actionConnect()
}

func (m *Model) actionDisconnect() tea.Cmd {
	doDisconnect := func(m *Model) tea.Cmd {
		var prevInfo [3]string
		hasXray := m.status.XrayPID > 0
		hasSB := m.status.SingboxPID > 0
		if hasXray {
			prevInfo = m.activeServerInfo()
		}
		return m.runWorker("Отключение", func() (func(*Model) tea.Cmd, error) {
			var counters *core.Counters
			var conns []core.Connection
			connsOK := false
			if hasXray && prevInfo[0] != "" {
				counters = core.FetchXrayCounters("", 0, 250*time.Millisecond)
			}
			if hasSB {
				conns, connsOK = core.FetchSingboxConnections("", 0, 250*time.Millisecond)
			}
			disconnectFn()
			return func(m *Model) tea.Cmd {
				if prevInfo[0] != "" && counters != nil {
					m.tracker.Poll(prevInfo[0], prevInfo[1], prevInfo[2], counters, "", nil)
				}
				if connsOK {
					m.appTracker.Poll(conns, true, "")
				}
				m.hasConnectedInfo = false
				_ = db.SetKV("connected_server_key", "", "")
				_ = db.SetKV("connected_sub_id", "", "")
				m.tracker.Reset()
				m.appTracker.Reset()
				m.upBPS, m.downBPS = 0, 0
				m.lastStatsTS = time.Time{}
				m.refreshStatus()
				m.log("Отключено")
				return nil
			}, nil
		})
	}
	if m.status.SingboxPID > 0 || m.status.External {
		_, cmd := m.ensureSudo(doDisconnect)
		return cmd
	}
	return doDisconnect(m)
}

func (m *Model) actionUpdate(auto bool) tea.Cmd {
	sid := ""
	if !auto {
		if sub := m.activeSub(); sub != nil {
			sid = sub.ID
		}
	}
	lbl := "Обновление"
	if auto {
		lbl = "Автообновление"
	}
	return m.runWorker(lbl, func() (func(*Model) tea.Cmd, error) {
		list, cnt, errs, err := updateSubFn(sid)
		if err != nil {
			return nil, err
		}
		return func(m *Model) tea.Cmd {
			curRem := ""
			if srvs := m.servers(); m.sel >= 0 && m.sel < len(srvs) && IsSelectable(srvs[m.sel]) {
				curRem = srvs[m.sel].Remarks
			}
			m.subs = list
			m.restoreSel(curRem)
			if len(errs) > 0 {
				m.nextAutoUpd = time.Now().Add(autoUpdateRetrySec * time.Second)
				m.log(fmt.Sprintf("Обновлено (%d серв.), ошибки: %s", cnt, errs[0]))
			} else {
				m.recomputeAutoUpdate()
				m.log(fmt.Sprintf("Обновлено: %d серв.", cnt))
			}
			return nil
		}, nil
	})
}

func (m *Model) actionPing() tea.Cmd {
	type hp struct {
		host string
		port int
	}
	seen := make(map[hp]bool)
	var targets []hp
	for _, s := range m.servers() {
		if IsSelectable(s) && s.Address != "" && s.Port > 0 {
			k := hp{s.Address, s.Port}
			if !seen[k] {
				seen[k] = true
				targets = append(targets, k)
			}
		}
	}
	if len(targets) == 0 {
		m.log("Нет серверов для пинга")
		return nil
	}
	return m.runWorker(fmt.Sprintf("Пинг (%d)", len(targets)), func() (func(*Model) tea.Cmd, error) {
		out := make(map[string]*int, len(targets))
		var mu sync.Mutex
		sem := make(chan struct{}, 16)
		var wg sync.WaitGroup
		for _, t := range targets {
			wg.Add(1)
			go func(t hp) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				start := time.Now()
				conn, err := net.DialTimeout("tcp", net.JoinHostPort(t.host, strconv.Itoa(t.port)), 2500*time.Millisecond)
				var ms *int
				if err == nil {
					_ = conn.Close()
					v := int(time.Since(start).Milliseconds())
					ms = &v
				}
				mu.Lock()
				out[pingKey(t.host, t.port)] = ms
				mu.Unlock()
			}(t)
		}
		wg.Wait()
		return func(m *Model) tea.Cmd {
			ok := 0
			for k, v := range out {
				m.pings[k] = v
				if v != nil {
					ok++
				}
			}
			m.log(fmt.Sprintf("Пинг: %d/%d доступно", ok, len(out)))
			return nil
		}, nil
	})
}

func (m *Model) actionAddURL(rawURL string) tea.Cmd {
	clean := rawURL
	if clean == "" {
		m.log("URL пустой")
		return nil
	}
	return m.runWorker("Добавление подписки", func() (func(*Model) tea.Cmd, error) {
		sub, cnt, err := addSubFn(clean)
		if err != nil {
			return nil, err
		}
		return func(m *Model) tea.Cmd {
			m.loadData()
			m.log(fmt.Sprintf("Добавлена '%s' (%d серв.)", sub.Name, cnt))
			return nil
		}, nil
	})
}

func (m *Model) actionDelete() {
	sub := m.activeSub()
	if sub == nil {
		return
	}
	if !m.confirmDel {
		m.confirmDel = true
		m.log(fmt.Sprintf("Удалить '%s'? [x] да, любая др. отмена", sub.Name))
		return
	}
	m.confirmDel = false
	name := sub.Name
	if name == "" {
		name = sub.ID
	}
	_ = deleteSubFn(sub.ID)
	m.loadData()
	m.log("Удалена подписка: " + name)
}

func (m *Model) actionDevReload() tea.Cmd {
	if m.status.XrayPID > 0 && m.status.SingboxPID > 0 && !m.status.External {
		_, cmd := m.ensureSudo(func(m *Model) tea.Cmd {
			return m.runWorker("Перезагрузка ядер", func() (func(*Model) tea.Cmd, error) {
				_, err := applySettingsFn()
				if err != nil {
					return nil, err
				}
				return func(m *Model) tea.Cmd {
					m.restartRequested = true
					m.quitting = true
					return tea.Quit
				}, nil
			})
		})
		return cmd
	}
	m.restartRequested = true
	m.quitting = true
	return tea.Quit
}

func (m *Model) actionFullQuit() tea.Cmd {
	st := getStatusFn()
	if st.XrayPID > 0 || st.SingboxPID > 0 {
		doQuit := func(m *Model) tea.Cmd {
			return m.runWorker("Отключение", func() (func(*Model) tea.Cmd, error) {
				disconnectFn()
				return func(m *Model) tea.Cmd {
					m.quitting = true
					return tea.Quit
				}, nil
			})
		}
		if st.SingboxPID > 0 {
			_, cmd := m.ensureSudo(doQuit)
			return cmd
		}
		return doQuit(m)
	}
	m.quitting = true
	return tea.Quit
}
