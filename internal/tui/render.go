package tui

import (
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/al2m/v2-cli/internal/core"
)

func (m *Model) statusBadge() (string, lipgloss.Style) {
	if m.status.SingboxPID > 0 || m.status.XrayPID > 0 {
		return "● Включено", m.styles.Ok
	}
	if m.status.External {
		return "◐ Включено (внеш.)", m.styles.Warn
	}
	return "○ Выключено", m.styles.Err
}

func (m *Model) renderMain() string {
	w, h := m.width, m.height
	st := m.styles
	if h < 11 || w < 40 {
		return st.Warn.Render("Увеличьте окно терминала (>=40x11)")
	}
	activeRem := m.status.ActiveRemarks
	if activeRem == "" {
		activeRem = "—"
	}
	badge, bStyle := m.statusBadge()
	top := " " + st.Hdr.Render("v2c v"+core.GetAppVersion()) +
		st.Dim.Render("  │  ") + bStyle.Render(badge) +
		st.Dim.Render("  │  ") + activeRem
	top = PadANSI(top, w)

	bodyH := h - 3
	leftW := int(float64(w) * 0.56)
	if leftW < 24 {
		leftW = 24
	}
	if leftW > w-28 {
		leftW = w - 28
	}
	rightW := w - leftW

	leftBox := m.renderLeftPane(leftW, bodyH)
	rightBox := m.renderRightPane(rightW, bodyH)
	body := JoinHorizontalLines(leftBox, rightBox)

	foot1, foot2 := m.renderFooter(w)
	out := make([]string, 0, h)
	out = append(out, top)
	out = append(out, body...)
	out = append(out, foot1, foot2)
	return strings.Join(out, "\n")
}

func (m *Model) renderLeftPane(w, h int) []string {
	st := m.styles
	innerW := w - 2
	if innerW < 4 || h < 4 {
		return DrawBoxLines(w, h, "Серверы", nil, st)
	}

	// Subscription tabs scrolled so the active tab is always visible.
	var tabLine string
	if len(m.subs) > 0 {
		tabs := make([]string, len(m.subs))
		for i, s := range m.subs {
			nm := s.Name
			if nm == "" {
				nm = fmt.Sprintf("Sub %d", i+1)
			}
			tabs[i] = " " + ClipText(nm, 16) + " "
		}
		startI := 0
		for startI < m.subIdx {
			span := 0
			for j := startI; j <= m.subIdx; j++ {
				span += DispWidth(tabs[j]) + 1
			}
			if span <= innerW {
				break
			}
			startI++
		}
		var b strings.Builder
		usedW := 0
		for i := startI; i < len(tabs); i++ {
			tw := DispWidth(tabs[i])
			if usedW+tw >= innerW {
				break
			}
			if i == m.subIdx {
				b.WriteString(st.Sel.Render(tabs[i]))
			} else {
				b.WriteString(st.Dim.Render(tabs[i]))
			}
			b.WriteByte(' ')
			usedW += tw + 1
		}
		tabLine = b.String()
	} else {
		tabLine = st.Dim.Render(ClipText("Нет подписок ([a] добавить)", innerW))
	}

	lines := make([]string, 0, h-2)
	lines = append(lines, tabLine)
	lines = append(lines, st.Dim.Render(strings.Repeat("─", innerW)))

	srvs := m.servers()
	listH := h - 4
	if listH < 1 {
		listH = 1
	}
	scroll := m.scroll
	if m.sel < scroll {
		scroll = m.sel
	} else if m.sel >= scroll+listH {
		scroll = m.sel - listH + 1
	}
	if scroll < 0 {
		scroll = 0
	}

	isUp := m.status.XrayPID > 0 || m.status.SingboxPID > 0
	activeRem := ""
	if isUp {
		activeRem = m.status.ActiveRemarks
	}

	for row := 0; row < listH; row++ {
		idx := scroll + row
		if idx >= len(srvs) {
			break
		}
		srv := srvs[idx]
		rem := srv.Remarks
		if rem == "" {
			rem = srv.Address
		}
		if !IsSelectable(srv) {
			lines = append(lines, st.Dim.Render(ClipText(" ── "+rem+" ──", innerW)))
			continue
		}
		mark := "  "
		if activeRem != "" && rem == activeRem {
			mark = "● "
		}
		pingStr := ""
		pingStyle := st.Dim
		if ms, ok := m.pings[pingKey(srv.Address, srv.Port)]; ok {
			if ms == nil {
				pingStr = "timeout"
				pingStyle = st.Err
			} else {
				pingStr = fmt.Sprintf("%dms", *ms)
				if *ms < 100 {
					pingStyle = st.Ok
				} else if *ms < 250 {
					pingStyle = st.Warn
				} else {
					pingStyle = st.Err
				}
			}
		}
		proto := strings.ToUpper(srv.Protocol)
		if proto == "" {
			proto = "VL"
		}
		if len(proto) > 2 {
			proto = proto[:2]
		}
		rightW := 4
		if pingStr != "" {
			rightW += len(pingStr) + 2
		}
		nameW := innerW - rightW
		if nameW < 1 {
			nameW = 1
		}
		nameTxt := PadRight(mark+rem, nameW)
		gap := innerW - nameW - 3
		if pingStr != "" {
			gap -= len(pingStr) + 1
		}
		if gap < 0 {
			gap = 0
		}
		if idx == m.sel {
			plain := nameTxt + strings.Repeat(" ", gap)
			if pingStr != "" {
				plain += pingStr + " "
			}
			plain += proto + " "
			lines = append(lines, st.Sel.Render(PadRight(plain, innerW)))
		} else {
			leftPart := nameTxt
			if mark == "● " {
				leftPart = st.Ok.Render(nameTxt)
			}
			mid := strings.Repeat(" ", gap)
			if pingStr != "" {
				mid += pingStyle.Render(pingStr) + " "
			}
			lines = append(lines, leftPart+mid+st.Dim.Render(proto)+" ")
		}
	}
	return DrawBoxLines(w, h, "Серверы", lines, st)
}

func (m *Model) renderRightPane(w, h int) []string {
	st := m.styles
	innerW := w - 4
	if innerW < 2 {
		innerW = 2
	}
	stH := 4
	if m.activeBypassName != "" {
		stH = 5
	}
	if stH > h {
		stH = h
	}
	subH := 6
	if subH > h-stH {
		subH = h - stH
	}
	if subH < 3 {
		subH = 0
	}
	evH := h - stH - subH

	badge, bStyle := m.statusBadge()
	activeRem := m.status.ActiveRemarks
	if activeRem == "" {
		activeRem = "—"
	}
	stLines := []string{
		" " + bStyle.Render(ClipText("Состояние: "+badge, innerW)),
		" " + ClipText("Сервер:    "+activeRem, innerW),
	}
	if m.activeBypassName != "" {
		stLines = append(stLines, " "+st.Hdr.Render(ClipText("Байпасс:   "+m.activeBypassName, innerW)))
	}
	out := DrawBoxLines(w, stH, "Статус", stLines, st)

	if subH >= 3 {
		var subLines []string
		if sub := m.activeSub(); sub != nil {
			used := sub.Meta.Upload + sub.Meta.Download
			total := sub.Meta.Total
			nm := sub.Name
			if nm == "" {
				nm = sub.ID
			}
			subLines = append(subLines, " "+st.Bold.Render(ClipText(nm, innerW)))
			if total > 0 {
				pct := float64(used) / float64(total)
				if pct < 0 {
					pct = 0
				}
				if pct > 1 {
					pct = 1
				}
				bw := innerW - 22
				if bw > 20 {
					bw = 20
				}
				if bw < 6 {
					bw = 6
				}
				filled := int(math.Round(pct * float64(bw)))
				if filled < 0 {
					filled = 0
				}
				if filled > bw {
					filled = bw
				}
				bar := strings.Repeat("█", filled) + strings.Repeat("░", bw-filled)
				subLines = append(subLines, " "+ClipText(fmt.Sprintf("[%s] %s/%s", bar, FmtBytes(used), FmtBytes(total)), innerW))
			} else {
				subLines = append(subLines, " "+ClipText("Трафик: "+FmtBytes(used), innerW))
			}
			subLines = append(subLines, " "+ClipText("Истекает:  "+FmtDate(sub.Meta.Expire, false), innerW))
			subLines = append(subLines, " "+st.Dim.Render(ClipText("Обновлено: "+FmtDate(sub.Meta.UpdatedAt, true), innerW)))
		} else {
			subLines = []string{"", " " + st.Dim.Render(ClipText("Нет активной подписки", innerW))}
		}
		out = append(out, DrawBoxLines(w, subH, "Подписка", subLines, st)...)
	}

	if evH >= 3 {
		evLines := make([]string, 0, evH-2)
		for i := 0; i < evH-2 && i < len(m.events); i++ {
			if i == 0 {
				evLines = append(evLines, " "+ClipText(m.events[i], innerW))
			} else {
				evLines = append(evLines, " "+st.Dim.Render(ClipText(m.events[i], innerW)))
			}
		}
		out = append(out, DrawBoxLines(w, evH, "События", evLines, st)...)
	}
	return out
}

func (m *Model) renderFooter(w int) (string, string) {
	st := m.styles
	if m.busy {
		sp := SpinnerFrames[m.spinIdx%len(SpinnerFrames)]
		return st.Warn.Render(ClipText(fmt.Sprintf(" %s %s…", sp, m.busyLabel), w-1)), ""
	}
	if m.confirmDel {
		nm := ""
		if sub := m.activeSub(); sub != nil {
			nm = sub.Name
		}
		return st.Err.Render(ClipText(fmt.Sprintf(" Удалить подписку '%s'? [x] Да  [Esc/любая] Нет", nm), w-1)), ""
	}
	tail := ""
	if m.cfgSettings.RunInBackground {
		tail = "  [Ctrl+Q/Esc] Закрыть полностью"
	}
	reloadHint := ""
	if !m.isProd {
		reloadHint = "  [r] Перезагрузить  [d] Debug"
	}
	line1 := " [o/Enter] Включить/Выключить  [p] Пинг  [t] Трафик  [b] Байпасс  [s] Настройки" + reloadHint
	line2 := " [←/→] Подписки  [a] Добавить  [x] Удалить  [u] Обновить  [q] Выход" + tail
	return st.Hint.Render(ClipText(line1, w-1)), st.Hint.Render(ClipText(line2, w-1))
}
