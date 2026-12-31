package tui

import (
	"fmt"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/al2m/v2-cli/internal/core"
	"github.com/al2m/v2-cli/internal/db"
)

var updateModalOpts = []string{
	"Обновить и перезагрузить v2c",
	"Обновить, но перезагрузить позже",
	"Позже",
}

var debugMenuItems = []string{
	"Модалка ввода пароля sudo",
	"Модалка обновления v2c (тест)",
	"Модалка добавления подписки",
	"Подтверждение удаления подписки",
	"Экран трафика",
	"Экран байпасса",
	"Экран настроек",
	"Тест уведомления об обновлении ядер",
	"Перезагрузить v2c",
	"Закрыть",
}

func (m *Model) handleModalKey(msg tea.KeyMsg) tea.Cmd {
	switch m.modal {
	case "sudo":
		return m.handleSudoKey(msg)
	case "add":
		return m.handleAddKey(msg)
	case "update":
		return m.handleUpdateKey(msg)
	case "debug":
		return m.handleDebugKey(msg)
	}
	return nil
}

func (m *Model) handleSudoKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		m.sudoBuf = ""
		m.sudoErr = ""
		m.sudoChecking = false
		m.sudoGen++
		m.modal = ""
		m.sudoOnOK = nil
		if m.sudoCancelMsg != "" {
			m.log(m.sudoCancelMsg)
		}
		return nil
	case tea.KeyEnter:
		if m.sudoChecking {
			return nil
		}
		pw := m.sudoBuf
		m.sudoBuf = ""
		if pw == "" {
			m.sudoErr = "Введите пароль"
			return nil
		}
		m.sudoChecking = true
		m.sudoErr = ""
		m.sudoGen++
		gen := m.sudoGen
		return func() tea.Msg {
			ok, errMsg := validateSudoPasswordFn(pw)
			return sudoResultMsg{gen: gen, ok: ok, errMsg: errMsg}
		}
	case tea.KeyBackspace:
		if m.sudoChecking {
			return nil
		}
		runes := []rune(m.sudoBuf)
		if len(runes) > 0 {
			m.sudoBuf = string(runes[:len(runes)-1])
		}
	case tea.KeySpace:
		if !m.sudoChecking {
			m.sudoBuf += " "
		}
	case tea.KeyRunes:
		if m.sudoChecking {
			return nil
		}
		for _, r := range msg.Runes {
			if unicode.IsPrint(r) {
				m.sudoBuf += string(r)
			}
		}
	}
	return nil
}

func (m *Model) handleAddKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.Type {
	case tea.KeyEsc, tea.KeyCtrlC:
		m.addBuf = ""
		m.modal = ""
		return nil
	case tea.KeyEnter:
		u := strings.TrimSpace(m.addBuf)
		m.addBuf = ""
		m.modal = ""
		return m.actionAddURL(u)
	case tea.KeyBackspace:
		runes := []rune(m.addBuf)
		if len(runes) > 0 {
			m.addBuf = string(runes[:len(runes)-1])
		}
	case tea.KeySpace:
		m.addBuf += " "
	case tea.KeyRunes:
		for _, r := range msg.Runes {
			if unicode.IsPrint(r) {
				m.addBuf += string(r)
			}
		}
	}
	return nil
}

func (m *Model) handleUpdateKey(msg tea.KeyMsg) tea.Cmd {
	k := msg.String()
	if msg.Type == tea.KeyRunes && len(msg.Runes) == 1 {
		k = NormalizeKey(string(msg.Runes[0]), m.layoutMap)
	}
	switch {
	case msg.Type == tea.KeyEsc || msg.Type == tea.KeyCtrlC:
		m.modal = ""
		m.updateInfo = nil
	case msg.Type == tea.KeyUp || k == "k":
		m.updateSel = modIdx(m.updateSel-1, len(updateModalOpts))
	case msg.Type == tea.KeyDown || k == "j":
		m.updateSel = modIdx(m.updateSel+1, len(updateModalOpts))
	case msg.Type == tea.KeyEnter:
		info := m.updateInfo
		sel := m.updateSel
		m.modal = ""
		m.updateInfo = nil
		if info == nil || sel == 2 {
			return nil
		}
		restartAfter := sel == 0
		latest := info.Latest
		return m.runWorker("Обновление v2c до v"+latest, func() (func(*Model) tea.Cmd, error) {
			if _, err := installAppUpdateFn(*info); err != nil {
				return nil, err
			}
			return func(m *Model) tea.Cmd {
				if restartAfter {
					m.restartRequested = true
					m.quitting = true
					return tea.Quit
				}
				m.log(fmt.Sprintf("v2c обновлён до v%s (перезапустится позже)", latest))
				return nil
			}, nil
		})
	}
	return nil
}

func (m *Model) handleDebugKey(msg tea.KeyMsg) tea.Cmd {
	k := msg.String()
	if msg.Type == tea.KeyRunes && len(msg.Runes) == 1 {
		k = NormalizeKey(string(msg.Runes[0]), m.layoutMap)
	}
	switch {
	case msg.Type == tea.KeyEsc || msg.Type == tea.KeyCtrlC || k == "q" || k == "Q" || k == "d" || k == "D":
		m.modal = ""
		return nil
	case msg.Type == tea.KeyUp || k == "k":
		m.debugSel = modIdx(m.debugSel-1, len(debugMenuItems))
		return nil
	case msg.Type == tea.KeyDown || k == "j":
		m.debugSel = modIdx(m.debugSel+1, len(debugMenuItems))
		return nil
	case msg.Type == tea.KeyEnter:
		sel := m.debugSel
		m.modal = ""
		switch sel {
		case 0:
			m.modal = "sudo"
			m.sudoBuf = ""
			m.sudoErr = ""
			m.sudoChecking = false
			m.sudoGen++
			m.sudoCancelMsg = "[debug] sudo modal -> false"
			m.sudoOnOK = func(m *Model) tea.Cmd {
				m.log("[debug] sudo modal -> true")
				return nil
			}
		case 1:
			m.modal = "update"
			m.updateSel = 0
			m.updateInfo = &core.AppUpdateInfo{
				Current: core.GetAppVersion(),
				Latest:  "9.9.9",
				URL:     "https://example.com/v2c-test",
				SHA256:  strings.Repeat("0", 64),
			}
		case 2:
			m.modal = "add"
			m.addBuf = ""
		case 3:
			m.confirmDel = true
		case 4:
			m.confirmClearStats = false
			m.statsRows, _ = db.ListTrafficStats(50, "")
			m.appRows, _ = db.ListAppTraffic(50, "")
			m.viewMode = "stats"
			return m.pollTraffic(true)
		case 5:
			m.bypass.Open()
			m.viewMode = "bypass"
		case 6:
			m.settingsState.Open()
			m.viewMode = "settings"
		case 7:
			m.settingsState.ApplyCoreEvent(settingsCoreMsg{core: "xray", state: "available", latest: "v99.0.0", extra: "v26.9.9"})
			m.settingsState.ApplyCoreEvent(settingsCoreMsg{core: "sing-box", state: "available", latest: "v9.9.9", extra: "v1.14.0"})
			m.log("[debug] Тестовые обновления Xray и sing-box добавлены")
		case 8:
			return m.actionDevReload()
		}
	}
	return nil
}

func (m *Model) renderModal(base string) string {
	baseLines := strings.Split(base, "\n")
	st := m.styles
	w, h := m.width, m.height
	switch m.modal {
	case "sudo":
		bw := w - 6
		if bw > 62 {
			bw = 62
		}
		if bw < 34 {
			bw = 34
		}
		inner := bw - 4
		maxIn := inner - 2
		if maxIn < 4 {
			maxIn = 4
		}
		n := len([]rune(m.sudoBuf))
		if n > maxIn {
			n = maxIn
		}
		masked := strings.Repeat("*", n)
		lines := []string{
			" " + st.Dim.Render(ClipText("Введите пароль sudo (Enter — подтвердить, Esc — отмена):", inner)),
			" " + st.Bold.Render(masked+"▏"),
		}
		bh := 5
		if m.sudoChecking {
			lines = append(lines, " "+st.Warn.Render(ClipText("Проверка пароля…", inner)))
			bh = 6
		} else if m.sudoErr != "" {
			lines = append(lines, " "+st.Err.Render(ClipText(m.sudoErr, inner)))
			bh = 6
		}
		lines = append(lines, "")
		return OverlayBox(baseLines, w, h, DrawBoxLines(bw, bh, "Права администратора (sudo)", lines, st), bw)

	case "add":
		bw := w - 6
		if bw > 72 {
			bw = 72
		}
		if bw < 30 {
			bw = 30
		}
		inner := bw - 4
		runes := []rune(m.addBuf)
		for DispWidth(string(runes)) > inner-2 && len(runes) > 1 {
			runes = runes[1:]
		}
		lines := []string{
			" " + st.Dim.Render(ClipText("URL подписки (Enter — добавить, Esc — отмена):", inner)),
			" " + st.Bold.Render(string(runes)+"▏"),
			"",
		}
		return OverlayBox(baseLines, w, h, DrawBoxLines(bw, 5, "Добавить подписку (Ctrl+Shift+V)", lines, st), bw)

	case "update":
		if m.updateInfo == nil {
			return base
		}
		bw := w - 6
		if bw > 60 {
			bw = 60
		}
		if bw < 42 {
			bw = 42
		}
		if bw > w-2 {
			bw = w - 2
		}
		if bw < 10 {
			bw = 10
		}
		inner := bw - 4
		lines := []string{
			" " + st.Ok.Render(ClipText(fmt.Sprintf("Доступна версия v%s (текущая v%s)", m.updateInfo.Latest, m.updateInfo.Current), inner)),
			"",
		}
		for i, lbl := range updateModalOpts {
			if i == m.updateSel {
				lines = append(lines, " "+st.Sel.Render(PadRight(" "+lbl, inner)))
			} else {
				lines = append(lines, "  "+ClipText(lbl, inner-1))
			}
		}
		lines = append(lines, " "+st.Dim.Render(ClipText("[↑/↓] Выбор  [Enter] Подтвердить  [Esc] Позже", inner)))
		return OverlayBox(baseLines, w, h, DrawBoxLines(bw, 8, "Найдено новое обновление", lines, st), bw)

	case "debug":
		bw := w - 6
		if bw > 56 {
			bw = 56
		}
		if bw < 42 {
			bw = 42
		}
		if bw > w-2 {
			bw = w - 2
		}
		if bw < 10 {
			bw = 10
		}
		inner := bw - 4
		bh := len(debugMenuItems) + 4
		if bh > h-2 {
			bh = h - 2
		}
		lines := []string{""}
		for i := 0; i < len(debugMenuItems) && i < bh-4; i++ {
			txt := fmt.Sprintf("%d. %s", i+1, debugMenuItems[i])
			if i == m.debugSel {
				lines = append(lines, " "+st.Sel.Render(PadRight(txt, inner)))
			} else {
				lines = append(lines, " "+ClipText(txt, inner))
			}
		}
		return OverlayBox(baseLines, w, h, DrawBoxLines(bw, bh, "Debug меню (только dev)", lines, st), bw)
	}
	return base
}
