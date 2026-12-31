package tui

import (
	"fmt"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/al2m/v2-cli/internal/db"
)

const bypassProfPlaceholder = "Основной"

var (
	bypassModeLabels = map[string]string{
		"":       "не выбран",
		"tunnel": "Всё через туннель",
		"direct": "Всё напрямую",
	}
	bypassExcPlaceholders = map[int]string{
		0: "Игры и РФ",
		2: "steam, cs2, qbittorrent",
		3: "*.ru, *.su, 192.168.0.0/16",
	}
)

// BypassState holds state for the 2-pane [b] Bypass view.
type BypassState struct {
	SubMode    string // "profiles" | "exceptions"
	Focus      string // "left" | "right"
	Profiles   []db.BypassProfile
	ActiveID   *int64
	ProfIdx    int
	ProfField  int // 0=name, 1=mode, 2=exceptions
	ExcIdx     int
	ExcField   int // 0=name, 1=action, 2=apps, 3=targets
	Editing    bool
	EditBuf    string
	ConfirmDel bool
}

// NewBypassState returns an initialized BypassState.
func NewBypassState() BypassState {
	return BypassState{SubMode: "profiles", Focus: "left"}
}

// Load reloads bypass profiles and active profile ID from SQLite.
func (b *BypassState) Load() {
	b.Profiles, _ = db.ListBypassProfiles("")
	b.ActiveID, _ = db.GetActiveBypassProfileID("")
	if b.ActiveID != nil {
		found := false
		for _, p := range b.Profiles {
			if p.ID == *b.ActiveID {
				found = true
				break
			}
		}
		if !found {
			_ = db.SetActiveBypassProfileID(nil, "")
			b.ActiveID = nil
		}
	}
	if b.ProfIdx >= len(b.Profiles) {
		b.ProfIdx = len(b.Profiles) - 1
	}
	if b.ProfIdx < 0 {
		b.ProfIdx = 0
	}
	excs := b.CurExceptions()
	if b.ExcIdx >= len(excs) {
		b.ExcIdx = len(excs) - 1
	}
	if b.ExcIdx < 0 {
		b.ExcIdx = 0
	}
}

// Open resets view focus and loads profiles.
func (b *BypassState) Open() {
	b.SubMode = "profiles"
	b.Focus = "left"
	b.Editing = false
	b.EditBuf = ""
	b.ConfirmDel = false
	b.Load()
}

// CurProfile returns the selected profile or nil.
func (b *BypassState) CurProfile() *db.BypassProfile {
	if b.ProfIdx >= 0 && b.ProfIdx < len(b.Profiles) {
		return &b.Profiles[b.ProfIdx]
	}
	return nil
}

// CurExceptions returns exceptions belonging to the selected profile.
func (b *BypassState) CurExceptions() []db.BypassException {
	p := b.CurProfile()
	if p == nil {
		return nil
	}
	return p.Exceptions
}

// CurException returns the selected exception or nil.
func (b *BypassState) CurException() *db.BypassException {
	excs := b.CurExceptions()
	if b.ExcIdx >= 0 && b.ExcIdx < len(excs) {
		return &excs[b.ExcIdx]
	}
	return nil
}

func (b *BypassState) isActiveProfile(p *db.BypassProfile) bool {
	return p != nil && b.ActiveID != nil && p.ID == *b.ActiveID
}

func (b *BypassState) ensureProfile() *db.BypassProfile {
	if p := b.CurProfile(); p != nil {
		return p
	}
	pid, _ := db.CreateBypassProfile("", "", "")
	b.Load()
	b.ProfIdx = 0
	for i, x := range b.Profiles {
		if x.ID == pid {
			b.ProfIdx = i
			break
		}
	}
	return b.CurProfile()
}

func (b *BypassState) ensureException() *db.BypassException {
	p := b.ensureProfile()
	if p == nil {
		return nil
	}
	if e := b.CurException(); e != nil {
		return e
	}
	defAct := "direct"
	if p.Mode == "direct" {
		defAct = "proxy"
	}
	eid, _ := db.CreateBypassException(p.ID, "", defAct, "", "", "")
	b.Load()
	excs := b.CurExceptions()
	b.ExcIdx = 0
	for i, x := range excs {
		if x.ID == eid {
			b.ExcIdx = i
			break
		}
	}
	return b.CurException()
}

func (b *BypassState) commitEdit(onApply func() tea.Cmd) tea.Cmd {
	val := strings.TrimSpace(b.EditBuf)
	b.Editing = false
	b.EditBuf = ""
	if b.SubMode == "profiles" {
		p := b.ensureProfile()
		if p == nil {
			return nil
		}
		_ = db.UpdateBypassProfile(p.ID, &val, nil, "")
		b.Load()
		if b.isActiveProfile(b.CurProfile()) && onApply != nil {
			return onApply()
		}
		return nil
	}
	e := b.ensureException()
	if e == nil {
		return nil
	}
	switch b.ExcField {
	case 0:
		_ = db.UpdateBypassException(e.ID, &val, nil, nil, nil, "")
	case 2:
		_ = db.UpdateBypassException(e.ID, nil, nil, &val, nil, "")
	case 3:
		_ = db.UpdateBypassException(e.ID, nil, nil, nil, &val, "")
	}
	b.Load()
	if b.isActiveProfile(b.CurProfile()) && onApply != nil {
		return onApply()
	}
	return nil
}

func (b *BypassState) toggleMode(onApply func() tea.Cmd) tea.Cmd {
	p := b.ensureProfile()
	if p == nil {
		return nil
	}
	nxt := "tunnel"
	if p.Mode == "tunnel" {
		nxt = "direct"
	}
	_ = db.UpdateBypassProfile(p.ID, nil, &nxt, "")
	b.Load()
	if b.isActiveProfile(b.CurProfile()) && onApply != nil {
		return onApply()
	}
	return nil
}

func (b *BypassState) toggleExcAction(onApply func() tea.Cmd) tea.Cmd {
	e := b.ensureException()
	if e == nil {
		return nil
	}
	nxt := "direct"
	if e.Action == "direct" {
		nxt = "proxy"
	}
	_ = db.UpdateBypassException(e.ID, nil, &nxt, nil, nil, "")
	b.Load()
	if b.isActiveProfile(b.CurProfile()) && onApply != nil {
		return onApply()
	}
	return nil
}

// HandleKey processes a Bubble Tea key message. Inline editing bypasses NormalizeKey.
func (b *BypassState) HandleKey(msg tea.KeyMsg, layoutMap map[string]string, onApply func() tea.Cmd) (bool, tea.Cmd) {
	if b.Editing {
		switch msg.Type {
		case tea.KeyEsc, tea.KeyCtrlC:
			b.Editing = false
			b.EditBuf = ""
			return false, nil
		case tea.KeyEnter:
			return false, b.commitEdit(onApply)
		case tea.KeyBackspace:
			runes := []rune(b.EditBuf)
			if len(runes) > 0 {
				b.EditBuf = string(runes[:len(runes)-1])
			}
			return false, nil
		case tea.KeySpace:
			b.EditBuf += " "
			return false, nil
		case tea.KeyRunes:
			for _, r := range msg.Runes {
				if unicode.IsPrint(r) {
					b.EditBuf += string(r)
				}
			}
			return false, nil
		}
		return false, nil
	}

	k := msg.String()
	if msg.Type == tea.KeyRunes && len(msg.Runes) == 1 {
		k = NormalizeKey(string(msg.Runes[0]), layoutMap)
	}

	if b.ConfirmDel {
		b.ConfirmDel = false
		if k == "x" || k == "X" {
			if b.SubMode == "profiles" {
				if p := b.CurProfile(); p != nil {
					wasActive := b.isActiveProfile(p)
					_ = db.DeleteBypassProfile(p.ID, "")
					b.Load()
					if wasActive && onApply != nil {
						return false, onApply()
					}
				}
			} else {
				if e := b.CurException(); e != nil {
					_ = db.DeleteBypassException(e.ID, "")
					b.Load()
					if b.isActiveProfile(b.CurProfile()) && onApply != nil {
						return false, onApply()
					}
				}
			}
		}
		return false, nil
	}

	if b.Focus == "left" {
		return b.handleLeft(msg, k, onApply)
	}
	return b.handleRight(msg, k, onApply)
}

func (b *BypassState) handleLeft(msg tea.KeyMsg, k string, onApply func() tea.Cmd) (bool, tea.Cmd) {
	if k == "q" || k == "Q" || msg.Type == tea.KeyEsc {
		if b.SubMode == "exceptions" {
			b.SubMode = "profiles"
			b.Focus = "right"
			b.ProfField = 2
			return false, nil
		}
		return true, nil
	}
	if (k == "b" || k == "B") && b.SubMode == "profiles" {
		return true, nil
	}
	if b.SubMode == "profiles" {
		n := len(b.Profiles)
		if n < 1 {
			n = 1
		}
		switch {
		case msg.Type == tea.KeyUp || k == "k":
			b.ProfIdx = modIdx(b.ProfIdx-1, n)
		case msg.Type == tea.KeyDown || k == "j":
			b.ProfIdx = modIdx(b.ProfIdx+1, n)
		case msg.Type == tea.KeyEnter:
			b.ensureProfile()
			b.Focus = "right"
			b.ProfField = 0
		case msg.Type == tea.KeySpace:
			if p := b.CurProfile(); p != nil {
				var nxt *int64
				if !b.isActiveProfile(p) {
					id := p.ID
					nxt = &id
				}
				_ = db.SetActiveBypassProfileID(nxt, "")
				b.Load()
				if onApply != nil {
					return false, onApply()
				}
			}
		case k == "a" || k == "A":
			pid, _ := db.CreateBypassProfile("", "", "")
			b.Load()
			b.ProfIdx = 0
			for i, x := range b.Profiles {
				if x.ID == pid {
					b.ProfIdx = i
					break
				}
			}
			b.Focus = "right"
			b.ProfField = 0
		case (k == "x" || k == "X") && b.CurProfile() != nil:
			b.ConfirmDel = true
		}
		return false, nil
	}

	excs := b.CurExceptions()
	n := len(excs)
	if n < 1 {
		n = 1
	}
	switch {
	case msg.Type == tea.KeyUp || k == "k":
		b.ExcIdx = modIdx(b.ExcIdx-1, n)
	case msg.Type == tea.KeyDown || k == "j":
		b.ExcIdx = modIdx(b.ExcIdx+1, n)
	case msg.Type == tea.KeyEnter:
		b.ensureException()
		b.Focus = "right"
		b.ExcField = 0
	case k == "a" || k == "A":
		p := b.ensureProfile()
		if p == nil {
			return false, nil
		}
		defAct := "direct"
		if p.Mode == "direct" {
			defAct = "proxy"
		}
		eid, _ := db.CreateBypassException(p.ID, "", defAct, "", "", "")
		b.Load()
		b.ExcIdx = 0
		for i, x := range b.CurExceptions() {
			if x.ID == eid {
				b.ExcIdx = i
				break
			}
		}
		b.Focus = "right"
		b.ExcField = 0
	case (k == "x" || k == "X") && b.CurException() != nil:
		b.ConfirmDel = true
	}
	return false, nil
}

func (b *BypassState) handleRight(msg tea.KeyMsg, k string, onApply func() tea.Cmd) (bool, tea.Cmd) {
	if k == "q" || k == "Q" || msg.Type == tea.KeyEsc {
		b.Focus = "left"
		return false, nil
	}
	isToggle := msg.Type == tea.KeyLeft || msg.Type == tea.KeyRight || k == "h" || k == "l" || msg.Type == tea.KeySpace || msg.Type == tea.KeyEnter
	if b.SubMode == "profiles" {
		p := b.CurProfile()
		switch {
		case msg.Type == tea.KeyUp || k == "k":
			b.ProfField = modIdx(b.ProfField-1, 3)
		case msg.Type == tea.KeyDown || k == "j":
			b.ProfField = modIdx(b.ProfField+1, 3)
		case b.ProfField == 1 && isToggle:
			return false, b.toggleMode(onApply)
		case b.ProfField == 0 && msg.Type == tea.KeyEnter:
			b.Editing = true
			if p != nil {
				b.EditBuf = p.Name
			} else {
				b.EditBuf = ""
			}
		case b.ProfField == 2 && msg.Type == tea.KeyEnter:
			if p != nil && (p.Mode == "tunnel" || p.Mode == "direct") {
				b.SubMode = "exceptions"
				b.Focus = "left"
				b.ExcIdx = 0
			}
		}
		return false, nil
	}

	e := b.CurException()
	switch {
	case msg.Type == tea.KeyUp || k == "k":
		b.ExcField = modIdx(b.ExcField-1, 4)
	case msg.Type == tea.KeyDown || k == "j":
		b.ExcField = modIdx(b.ExcField+1, 4)
	case b.ExcField == 1 && isToggle:
		return false, b.toggleExcAction(onApply)
	case (b.ExcField == 0 || b.ExcField == 2 || b.ExcField == 3) && msg.Type == tea.KeyEnter:
		b.Editing = true
		b.EditBuf = ""
		if e != nil {
			switch b.ExcField {
			case 0:
				b.EditBuf = e.Name
			case 2:
				b.EditBuf = e.Apps
			case 3:
				b.EditBuf = e.Targets
			}
		}
	}
	return false, nil
}

func renderBypassField(w int, label, value, placeholder string, selected, editing bool, editBuf string, st Styles) string {
	prefix := " " + label + " "
	pw := DispWidth(prefix)
	vw := w - pw - 1
	if vw < 1 {
		vw = 1
	}
	if editing {
		runes := []rune(editBuf)
		for DispWidth(string(runes)) > vw-2 && len(runes) > 1 {
			runes = runes[1:]
		}
		return st.Bold.Render(prefix) + st.Bold.Render(string(runes)+"▏")
	}
	txt := value
	isPH := false
	if txt == "" {
		txt = placeholder
		isPH = true
	}
	if selected {
		return st.Sel.Render(PadRight(prefix+txt, w))
	}
	if isPH {
		return st.Bold.Render(prefix) + st.Dim.Render(ClipText(txt, vw))
	}
	return st.Bold.Render(prefix) + ClipText(txt, vw)
}

// RenderBypassView renders the 30%/70% Bypass profiles or exceptions screen.
func RenderBypassView(w, h int, b *BypassState, st Styles) string {
	if h < 10 || w < 44 {
		return st.Warn.Render("Увеличьте окно терминала (>=44x10)")
	}
	var headerTxt string
	if b.SubMode == "exceptions" {
		pname := bypassProfPlaceholder
		if p := b.CurProfile(); p != nil && p.Name != "" {
			pname = p.Name
		}
		headerTxt = " " + st.Hdr.Render("v2c") + fmt.Sprintf("  │  Байпасс  ›  %s  ›  Исключения", pname)
	} else {
		headerTxt = " " + st.Hdr.Render("v2c") + "  │  Байпасс"
	}
	header := PadANSI(headerTxt, w)

	bodyH := h - 2
	listH := bodyH - 2
	if listH < 1 {
		listH = 1
	}
	leftW := int(float64(w) * 0.30)
	if leftW < 18 {
		leftW = 18
	}
	if leftW > w-30 {
		leftW = w - 30
	}
	rightW := w - leftW
	innerL := leftW - 2
	innerR := rightW - 2

	step := 1
	padTop := 0
	if bodyH >= 11 {
		step = 2
		padTop = 1
	}

	var leftBox, rightBox []string
	if b.SubMode == "profiles" {
		count := len(b.Profiles)
		if count == 0 {
			count = 1
		}
		scroll := b.ProfIdx - listH + 1
		if scroll > count-listH {
			scroll = count - listH
		}
		if scroll < 0 {
			scroll = 0
		}
		lLines := make([]string, 0, listH)
		for row := 0; row < listH && scroll+row < count; row++ {
			i := scroll + row
			var dot, nm string
			if i < len(b.Profiles) {
				p := b.Profiles[i]
				nm = p.Name
				if b.ActiveID != nil && *b.ActiveID == p.ID {
					dot = "● "
				}
			}
			txt := fmt.Sprintf(" %d. %s%s", i+1, dot, nm)
			isCur := i == b.ProfIdx
			switch {
			case isCur && b.Focus == "left":
				lLines = append(lLines, st.Sel.Render(PadRight(txt, innerL)))
			case dot != "":
				lLines = append(lLines, st.Ok.Render(ClipText(txt, innerL)))
			case isCur:
				lLines = append(lLines, st.Bold.Render(ClipText(txt, innerL)))
			default:
				lLines = append(lLines, ClipText(txt, innerL))
			}
		}
		leftBox = DrawBoxLines(leftW, bodyH, "Профили", lLines, st)

		p := b.CurProfile()
		pName, pMode := "", ""
		var excs []db.BypassException
		if p != nil {
			pName, pMode, excs = p.Name, p.Mode, p.Exceptions
		}
		mVal := ""
		if pMode != "" {
			mVal = bypassModeLabels[pMode]
		}
		excVal, excPH := "", ""
		if pMode != "tunnel" && pMode != "direct" {
			excPH = "для выбора сначала нужно выбрать пункт 2"
		} else if len(excs) > 0 {
			names := make([]string, len(excs))
			for j, e := range excs {
				if e.Name != "" {
					names[j] = e.Name
				} else {
					names[j] = fmt.Sprintf("#%d", j+1)
				}
			}
			excVal = fmt.Sprintf("%d (%s)", len(excs), strings.Join(names, ", "))
		} else {
			excVal = "0"
		}
		rLines := make([]string, 0, listH)
		for i := 0; i < padTop; i++ {
			rLines = append(rLines, "")
		}
		rLines = append(rLines, renderBypassField(innerR, "1. Имя:", pName, bypassProfPlaceholder, b.Focus == "right" && b.ProfField == 0, b.Editing && b.ProfField == 0, b.EditBuf, st))
		if step == 2 {
			rLines = append(rLines, "")
		}
		rLines = append(rLines, renderBypassField(innerR, "2. Режим:", mVal, "не выбран", b.Focus == "right" && b.ProfField == 1, false, "", st))
		if step == 2 {
			rLines = append(rLines, "")
		}
		rLines = append(rLines, renderBypassField(innerR, "3. Исключения:", excVal, excPH, b.Focus == "right" && b.ProfField == 2, false, "", st))
		rightBox = DrawBoxLines(rightW, bodyH, "Настройка профиля", rLines, st)
	} else {
		excs := b.CurExceptions()
		count := len(excs)
		if count == 0 {
			count = 1
		}
		scroll := b.ExcIdx - listH + 1
		if scroll > count-listH {
			scroll = count - listH
		}
		if scroll < 0 {
			scroll = 0
		}
		lLines := make([]string, 0, listH)
		for row := 0; row < listH && scroll+row < count; row++ {
			i := scroll + row
			nm := ""
			if i < len(excs) {
				nm = excs[i].Name
			}
			txt := fmt.Sprintf(" %d. %s", i+1, nm)
			isCur := i == b.ExcIdx
			switch {
			case isCur && b.Focus == "left":
				lLines = append(lLines, st.Sel.Render(PadRight(txt, innerL)))
			case isCur:
				lLines = append(lLines, st.Bold.Render(ClipText(txt, innerL)))
			default:
				lLines = append(lLines, ClipText(txt, innerL))
			}
		}
		leftBox = DrawBoxLines(leftW, bodyH, "Исключения", lLines, st)

		e := b.CurException()
		eName, eAct, eApps, eTargets := "", "direct", "", ""
		if e != nil {
			eName, eApps, eTargets = e.Name, e.Apps, e.Targets
			if e.Action != "" {
				eAct = e.Action
			}
		}
		rLines := make([]string, 0, listH)
		for i := 0; i < padTop; i++ {
			rLines = append(rLines, "")
		}
		rLines = append(rLines, renderBypassField(innerR, "1. Имя:", eName, bypassExcPlaceholders[0], b.Focus == "right" && b.ExcField == 0, b.Editing && b.ExcField == 0, b.EditBuf, st))
		if step == 2 {
			rLines = append(rLines, "")
		}
		actTxt := "DIRECT  [ TUNNEL ]"
		actStyle := st.Hdr
		if eAct == "direct" {
			actTxt = "[ DIRECT ]  TUNNEL"
			actStyle = st.Ok
		}
		if b.Focus == "right" && b.ExcField == 1 {
			rLines = append(rLines, st.Sel.Render(PadRight(" 2. Режим: "+actTxt, innerR)))
		} else {
			rLines = append(rLines, st.Bold.Render(" 2. Режим: ")+actStyle.Render(actTxt))
		}
		if step == 2 {
			rLines = append(rLines, "")
		}
		rLines = append(rLines, renderBypassField(innerR, "3. Приложения:", eApps, bypassExcPlaceholders[2], b.Focus == "right" && b.ExcField == 2, b.Editing && b.ExcField == 2, b.EditBuf, st))
		if step == 2 {
			rLines = append(rLines, "")
		}
		rLines = append(rLines, renderBypassField(innerR, "4. IP и домены:", eTargets, bypassExcPlaceholders[3], b.Focus == "right" && b.ExcField == 3, b.Editing && b.ExcField == 3, b.EditBuf, st))
		rightBox = DrawBoxLines(rightW, bodyH, "Настройка исключения", rLines, st)
	}

	body := JoinHorizontalLines(leftBox, rightBox)
	var foot string
	switch {
	case b.ConfirmDel:
		kind := "профиль"
		if b.SubMode == "exceptions" {
			kind = "исключение"
		}
		foot = st.Err.Render(ClipText(fmt.Sprintf(" Удалить %s? [x] Да  [Esc/любая] Нет", kind), w-1))
	case b.Editing:
		foot = st.Hint.Render(ClipText(" [Enter] Сохранить  [Esc] Отмена", w-1))
	case b.SubMode == "profiles" && b.Focus == "left":
		foot = st.Hint.Render(ClipText(" [Enter] Настроить  [Space] Включить/Выключить  [a] Добавить  [x] Удалить  [q/Esc] Назад", w-1))
	case b.SubMode == "exceptions" && b.Focus == "left":
		foot = st.Hint.Render(ClipText(" [Enter] Настроить  [a] Добавить  [x] Удалить  [q/Esc] Назад", w-1))
	default:
		foot = st.Hint.Render(ClipText(" [↑/↓] Поле  [Enter/Space/←/→] Изменить  [q/Esc] К списку", w-1))
	}

	out := make([]string, 0, h)
	out = append(out, header)
	out = append(out, body...)
	out = append(out, foot)
	return strings.Join(out, "\n")
}
