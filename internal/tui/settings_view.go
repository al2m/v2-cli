package tui

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/al2m/v2-cli/internal/core"
	"github.com/al2m/v2-cli/internal/db"
)

const settingsNumRows = 12

var (
	vpnDNSPresets    = []string{"1.1.1.1", "8.8.8.8"}
	directDNSPresets = []string{"1.1.1.1", "77.88.8.8"}
	dnsResolveLabels = map[string]string{
		"direct": "Вне туннеля (рекомендуется)",
		"tunnel": "Внутри туннеля",
	}
	ipv6Labels = map[string]string{
		"ipv4_only":   "Только IPv4",
		"prefer_ipv4": "Предпочитать IPv4",
		"enabled":     "Включено",
	}
)

type settingsCoreMsg struct {
	core   string
	state  string
	latest string
	extra  string
}

// SettingsState holds state for the [s] Settings view.
type SettingsState struct {
	Sel        int
	Editing    bool
	EditBuf    string
	Settings   core.Settings
	HWID       string
	CoreVer    map[string]string
	CoreState  map[string]string
	CoreLatest map[string]string
	CoreErr    map[string]string
}

// NewSettingsState initializes a SettingsState with empty defaults.
func NewSettingsState() SettingsState {
	return SettingsState{
		CoreVer:    map[string]string{"xray": "…", "sing-box": "…"},
		CoreState:  map[string]string{"xray": "idle", "sing-box": "idle"},
		CoreLatest: map[string]string{"xray": "", "sing-box": ""},
		CoreErr:    map[string]string{"xray": "", "sing-box": ""},
	}
}

// Open refreshes settings, HWID, and installed core versions.
func (s *SettingsState) Open() {
	s.Editing = false
	s.EditBuf = ""
	s.Settings = core.GetSettings("")
	hw, _ := db.GetHWIDSettings("")
	s.HWID = hw.HWID
	s.CoreVer["xray"] = core.GetInstalledVersion("xray")
	s.CoreVer["sing-box"] = core.GetInstalledVersion("sing-box")
	for _, c := range []string{"xray", "sing-box"} {
		st := s.CoreState[c]
		if st != "checking" && st != "updating" && st != "available" {
			s.CoreState[c] = "idle"
			s.CoreErr[c] = ""
		}
	}
}

// ApplyCoreEvent updates the single-line core state machine from a background check/update message.
func (s *SettingsState) ApplyCoreEvent(msg settingsCoreMsg) {
	s.CoreState[msg.core] = msg.state
	if msg.latest != "" {
		s.CoreLatest[msg.core] = msg.latest
	}
	switch msg.state {
	case "updated":
		s.CoreVer[msg.core] = core.GetInstalledVersion(msg.core)
		s.CoreErr[msg.core] = ""
	case "error":
		s.CoreErr[msg.core] = msg.extra
	default:
		if msg.extra != "" {
			s.CoreVer[msg.core] = msg.extra
		}
	}
}

func (s *SettingsState) startCoreAction(coreName string) tea.Cmd {
	state := s.CoreState[coreName]
	if state == "checking" || state == "updating" {
		return nil
	}
	if state == "available" {
		s.CoreState[coreName] = "updating"
		s.CoreErr[coreName] = ""
		return func() tea.Msg {
			_, latest, err := core.UpdateCore(coreName, "")
			if err != nil {
				return settingsCoreMsg{core: coreName, state: "error", extra: ClipText(err.Error(), 40)}
			}
			return settingsCoreMsg{core: coreName, state: "updated", latest: latest}
		}
	}
	s.CoreState[coreName] = "checking"
	s.CoreErr[coreName] = ""
	return func() tea.Msg {
		info, err := core.CheckCoreUpdate(coreName)
		if err != nil {
			return settingsCoreMsg{core: coreName, state: "error", extra: ClipText(err.Error(), 40)}
		}
		nxt := "uptodate"
		if info.HasUpdate {
			nxt = "available"
		}
		return settingsCoreMsg{core: coreName, state: nxt, latest: info.Latest, extra: info.Installed}
	}
}

func (s *SettingsState) save(key string, val any, reload bool, onApply func() tea.Cmd) tea.Cmd {
	_ = core.SetSetting(key, val, "")
	s.Settings = core.GetSettings("")
	if reload && onApply != nil {
		return onApply()
	}
	return nil
}

func (s *SettingsState) commitEdit(onApply func() tea.Cmd) tea.Cmd {
	val := strings.TrimSpace(s.EditBuf)
	s.Editing = false
	s.EditBuf = ""
	switch s.Sel {
	case 0:
		if val != "" {
			return s.save("vpn_dns", val, true, onApply)
		}
	case 1:
		if val != "" {
			return s.save("direct_dns", val, true, onApply)
		}
	case 6:
		var digits strings.Builder
		for _, r := range val {
			if unicode.IsDigit(r) {
				digits.WriteRune(r)
			}
		}
		if digits.Len() > 0 {
			n, err := strconv.Atoi(digits.String())
			if err != nil || n > core.MaxAutoUpdateHours {
				n = core.MaxAutoUpdateHours
			}
			if n < 1 {
				n = 1
			}
			return s.save("auto_update_hours", n, false, onApply)
		}
	case 9:
		if val != "" {
			_ = db.SetHWID(val, "")
			hw, _ := db.GetHWIDSettings("")
			s.HWID = hw.HWID
		}
	}
	return nil
}

func indexOf(list []string, val string) int {
	for i, x := range list {
		if x == val {
			return i
		}
	}
	return -1
}

func modIdx(idx, n int) int {
	if n <= 0 {
		return 0
	}
	return ((idx % n) + n) % n
}

func (s *SettingsState) cycleDNS(key, cur string, presets []string, delta int, onApply func() tea.Cmd) tea.Cmd {
	opts := append(append([]string{}, presets...), "__custom__")
	idx := indexOf(presets, cur)
	if idx < 0 {
		idx = len(presets)
	}
	nxt := opts[modIdx(idx+delta, len(opts))]
	if nxt == "__custom__" {
		s.Editing = true
		if indexOf(presets, cur) >= 0 {
			s.EditBuf = ""
		} else {
			s.EditBuf = cur
		}
		return nil
	}
	return s.save(key, nxt, true, onApply)
}

// HandleKey processes a Bubble Tea key message. Returns (exitView, cmd).
func (s *SettingsState) HandleKey(msg tea.KeyMsg, layoutMap map[string]string, onApply func() tea.Cmd) (bool, tea.Cmd) {
	if s.Editing {
		switch msg.Type {
		case tea.KeyEsc, tea.KeyCtrlC:
			s.Editing = false
			s.EditBuf = ""
			return false, nil
		case tea.KeyEnter:
			return false, s.commitEdit(onApply)
		case tea.KeyBackspace:
			runes := []rune(s.EditBuf)
			if len(runes) > 0 {
				s.EditBuf = string(runes[:len(runes)-1])
			}
			return false, nil
		case tea.KeySpace:
			if s.Sel != 6 {
				s.EditBuf += " "
			}
			return false, nil
		case tea.KeyRunes:
			for _, r := range msg.Runes {
				if !unicode.IsPrint(r) {
					continue
				}
				if s.Sel == 6 && !unicode.IsDigit(r) {
					continue
				}
				s.EditBuf += string(r)
			}
			return false, nil
		}
		return false, nil
	}

	k := msg.String()
	if msg.Type == tea.KeyRunes && len(msg.Runes) == 1 {
		k = NormalizeKey(string(msg.Runes[0]), layoutMap)
	}

	switch {
	case k == "q" || k == "Q" || k == "s" || k == "S" || msg.Type == tea.KeyEsc:
		return true, nil
	case msg.Type == tea.KeyUp || k == "k":
		s.Sel = modIdx(s.Sel-1, settingsNumRows)
	case msg.Type == tea.KeyDown || k == "j":
		s.Sel = modIdx(s.Sel+1, settingsNumRows)
	case msg.Type == tea.KeyLeft || k == "h" || msg.Type == tea.KeyRight || k == "l" || msg.Type == tea.KeySpace || msg.Type == tea.KeyEnter:
		delta := 1
		if msg.Type == tea.KeyLeft || k == "h" {
			delta = -1
		}
		isEnter := msg.Type == tea.KeyEnter
		switch s.Sel {
		case 0:
			if isEnter && indexOf(vpnDNSPresets, s.Settings.VPNDNS) < 0 {
				s.Editing = true
				s.EditBuf = s.Settings.VPNDNS
				return false, nil
			}
			return false, s.cycleDNS("vpn_dns", s.Settings.VPNDNS, vpnDNSPresets, delta, onApply)
		case 1:
			if isEnter && indexOf(directDNSPresets, s.Settings.DirectDNS) < 0 {
				s.Editing = true
				s.EditBuf = s.Settings.DirectDNS
				return false, nil
			}
			return false, s.cycleDNS("direct_dns", s.Settings.DirectDNS, directDNSPresets, delta, onApply)
		case 2:
			idx := indexOf(core.DNSResolveModes, s.Settings.DNSResolveMode)
			if idx < 0 {
				idx = 0
			}
			return false, s.save("dns_resolve_mode", core.DNSResolveModes[modIdx(idx+delta, len(core.DNSResolveModes))], true, onApply)
		case 3:
			idx := indexOf(core.TunStacks, s.Settings.TunStack)
			if idx < 0 {
				idx = 0
			}
			return false, s.save("tun_stack", core.TunStacks[modIdx(idx+delta, len(core.TunStacks))], true, onApply)
		case 4:
			return false, s.save("strict_route", !s.Settings.StrictRoute, true, onApply)
		case 5:
			idx := indexOf(core.IPv6Modes, s.Settings.IPv6Mode)
			if idx < 0 {
				idx = 1
			}
			return false, s.save("ipv6_mode", core.IPv6Modes[modIdx(idx+delta, len(core.IPv6Modes))], true, onApply)
		case 6:
			if isEnter {
				s.Editing = true
				curH := s.Settings.AutoUpdateHours
				if curH <= 0 {
					curH = 1
				}
				s.EditBuf = strconv.Itoa(curH)
				return false, nil
			}
			nxt := 1
			if s.Settings.AutoUpdateHours > 0 {
				nxt = 0
			}
			return false, s.save("auto_update_hours", nxt, false, onApply)
		case 7:
			idx := indexOf(core.LogLevels, s.Settings.LogLevel)
			if idx < 0 {
				idx = 0
			}
			return false, s.save("log_level", core.LogLevels[modIdx(idx+delta, len(core.LogLevels))], true, onApply)
		case 8:
			return false, s.save("run_in_background", !s.Settings.RunInBackground, false, onApply)
		case 9:
			if isEnter {
				s.Editing = true
				s.EditBuf = s.HWID
			}
		case 10:
			if isEnter {
				return false, s.startCoreAction("xray")
			}
		case 11:
			if isEnter {
				return false, s.startCoreAction("sing-box")
			}
		}
	case (k == "g" || k == "G") && s.Sel == 9:
		if id, err := db.RegenHWID(""); err == nil {
			s.HWID = id
		}
	}
	return false, nil
}

func fmtChoices(opts [][2]string, active string) string {
	parts := make([]string, len(opts))
	for i, o := range opts {
		if o[0] == active {
			parts[i] = "[ " + o[1] + " ]"
		} else {
			parts[i] = o[1]
		}
	}
	return strings.Join(parts, " / ")
}

func fmtCoreStatus(s *SettingsState, coreName string) string {
	switch s.CoreState[coreName] {
	case "checking":
		return "Проверка…"
	case "uptodate":
		return "Нет обновлений"
	case "available":
		return fmt.Sprintf("[ Обновить до %s ]", s.CoreLatest[coreName])
	case "updating":
		return "Обновление…"
	case "updated":
		return "Обновлено"
	case "error":
		msg := s.CoreErr[coreName]
		if msg == "" {
			msg = "не удалось"
		}
		return "Ошибка: " + msg
	default:
		return "[ Проверить обновления ]"
	}
}

func fmtDNSRow(val string, presets []string) string {
	opts := make([][2]string, 0, len(presets)+1)
	matched := false
	for _, p := range presets {
		opts = append(opts, [2]string{p, p})
		if p == val {
			matched = true
		}
	}
	if matched {
		opts = append(opts, [2]string{"__c__", "Свой"})
		return fmtChoices(opts, val)
	}
	opts = append(opts, [2]string{"__c__", "Свой (" + val + ")"})
	return fmtChoices(opts, "__c__")
}

func buildSettingsRows(s *SettingsState) [][2]string {
	cfg := s.Settings
	hrs := cfg.AutoUpdateHours
	onHrs := hrs
	if onHrs <= 0 {
		onHrs = 1
	}
	autoActive := "off"
	if hrs > 0 {
		autoActive = "on"
	}
	strictActive := "off"
	if cfg.StrictRoute {
		strictActive = "on"
	}
	bgActive := "off"
	if cfg.RunInBackground {
		bgActive = "on"
	}
	return [][2]string{
		{"1. VPN DNS:", fmtDNSRow(cfg.VPNDNS, vpnDNSPresets)},
		{"2. Direct DNS:", fmtDNSRow(cfg.DirectDNS, directDNSPresets)},
		{"3. Резолв DNS:", fmtChoices([][2]string{{"direct", dnsResolveLabels["direct"]}, {"tunnel", dnsResolveLabels["tunnel"]}}, cfg.DNSResolveMode)},
		{"4. TUN Stack:", fmtChoices([][2]string{{"system", "system"}, {"mixed", "mixed"}, {"gvisor", "gvisor"}}, cfg.TunStack)},
		{"5. Strict Route:", fmtChoices([][2]string{{"on", "Включено"}, {"off", "Выключено"}}, strictActive)},
		{"6. IPv6:", fmtChoices([][2]string{{"ipv4_only", ipv6Labels["ipv4_only"]}, {"prefer_ipv4", ipv6Labels["prefer_ipv4"]}, {"enabled", ipv6Labels["enabled"]}}, cfg.IPv6Mode)},
		{"7. Автообновление подписок:", fmtChoices([][2]string{{"on", core.FmtHoursRU(onHrs)}, {"off", "Выключено"}}, autoActive)},
		{"8. Уровень логов:", fmtChoices([][2]string{{"warning", "warning"}, {"error", "error"}, {"none", "none"}}, cfg.LogLevel)},
		{"9. Работать в фоне:", fmtChoices([][2]string{{"on", "Включено"}, {"off", "Выключено"}}, bgActive)},
		{"10. HWID:", fmt.Sprintf("%s   [g] Сгенерировать", s.HWID)},
		{"11. Xray:", fmt.Sprintf("%s    %s", s.CoreVer["xray"], fmtCoreStatus(s, "xray"))},
		{"12. sing-box:", fmt.Sprintf("%s    %s", s.CoreVer["sing-box"], fmtCoreStatus(s, "sing-box"))},
	}
}

// RenderSettingsView renders the single-pane Settings screen.
func RenderSettingsView(w, h int, s *SettingsState, st Styles) string {
	if h < 10 || w < 44 {
		return st.Warn.Render("Увеличьте окно терминала (>=44x10)")
	}
	header := PadANSI(" "+st.Hdr.Render("v2c")+"  │  Настройки", w)
	bodyH := h - 2
	innerW := w - 4
	if innerW < 4 {
		innerW = 4
	}
	listH := bodyH - 2
	if listH < 1 {
		listH = 1
	}
	rows := buildSettingsRows(s)
	scroll := s.Sel - listH + 1
	if scroll > len(rows)-listH {
		scroll = len(rows) - listH
	}
	if scroll < 0 {
		scroll = 0
	}
	labelW := innerW / 2
	if labelW < 16 {
		labelW = 16
	}
	if labelW > 29 {
		labelW = 29
	}

	lines := make([]string, 0, listH)
	for vis := 0; vis < listH && scroll+vis < len(rows); vis++ {
		idx := scroll + vis
		lbl, val := rows[idx][0], rows[idx][1]
		isCur := idx == s.Sel
		isEdit := isCur && s.Editing
		vw := w - 4 - labelW
		if vw < 1 {
			vw = 1
		}
		if isEdit {
			view := s.EditBuf
			runes := []rune(view)
			for DispWidth(string(runes)) > vw-2 && len(runes) > 1 {
				runes = runes[1:]
			}
			line := " " + st.Bold.Render(PadRight(" "+lbl, labelW)) + st.Bold.Render(string(runes)+"▏")
			lines = append(lines, line)
		} else {
			plain := PadRight(" "+lbl, labelW) + ClipText(val, vw)
			if isCur {
				lines = append(lines, " "+st.Sel.Render(PadRight(plain, innerW)))
			} else {
				lines = append(lines, " "+st.Bold.Render(PadRight(" "+lbl, labelW))+ClipText(val, vw))
			}
		}
	}
	box := DrawBoxLines(w, bodyH, "Настройки", lines, st)

	var foot string
	if s.Editing {
		foot = st.Hint.Render(ClipText(" [Enter] Сохранить  [Esc] Отмена", w-1))
	} else {
		foot = st.Hint.Render(ClipText(" [↑/↓] Выбор  [←/→/Space/Enter] Изменить  [g] Новый HWID  [s/Esc/q] Назад", w-1))
	}
	out := make([]string, 0, h)
	out = append(out, header)
	out = append(out, box...)
	out = append(out, foot)
	return strings.Join(out, "\n")
}
