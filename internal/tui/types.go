package tui

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/al2m/v2-cli/internal/core"
	"github.com/al2m/v2-cli/internal/db"
	"github.com/al2m/v2-cli/internal/subs"
)

const (
	autoUpdateRetrySec = 300
	maxEvents          = 60
	tickInterval       = 150 * time.Millisecond
)

// Hooks for unit testing without root/sudo or real network.
var (
	hasSudoAccessFn        = core.HasSudoAccess
	lookPathFn             = exec.LookPath
	validateSudoPasswordFn = core.ValidateSudoPasswordDetail
	getStatusFn            = func() core.Status { return core.GetStatus("") }
	connectFn              = func(s db.Server) error { return core.Connect(s, "") }
	disconnectFn           = core.Disconnect
	applySettingsFn        = func() (bool, error) { return core.ApplySettings("") }
	applyBypassFn          = func() (bool, error) { return core.ApplyBypass("") }
	needsSingboxRestartFn  = func(s db.Server) bool { return core.NeedsSingboxRestart(s, "") }
	checkAppUpdateFn       = func() (*core.AppUpdateInfo, error) { return core.CheckAppUpdate("", "") }
	installAppUpdateFn     = func(info core.AppUpdateInfo) (string, error) { return core.DownloadAndInstallUpdate(info, "") }
	checkCoreUpdateFn      = core.CheckCoreUpdate
	listSubsFn             = func() ([]subs.Subscription, error) { return subs.ListSubscriptions("") }
	addSubFn               = func(u string) (subs.Subscription, int, error) { return subs.AddSubscription(u, "", "") }
	updateSubFn            = func(id string) ([]subs.Subscription, int, []string, error) { return subs.UpdateSubscription(id, "") }
	deleteSubFn            = func(id string) error { return subs.DeleteSubscription(id, "") }
)

// Tea message types.
type tickMsg time.Time

type workerDoneMsg struct {
	label string
	fn    func(*Model) tea.Cmd
	err   error
}

type statsPollMsg struct {
	key      string
	rem      string
	subID    string
	counters *core.Counters
	conns    []core.Connection
	connsOK  bool
}

type startupCoreUpdateMsg struct {
	core string
	info core.CoreUpdateInfo
}

type appUpdateAvailMsg struct {
	info core.AppUpdateInfo
}

type sudoResultMsg struct {
	gen    uint64
	ok     bool
	errMsg string
}

// Model is the root Bubble Tea model for v2c.
type Model struct {
	width  int
	height int
	styles Styles

	subs         []subs.Subscription
	subIdx       int
	sel          int
	scroll       int
	status       core.Status
	events       []string
	pings        map[string]*int
	confirmDel   bool
	busy         bool
	busyLabel    string
	spinIdx      int
	lastStatusTS time.Time
	nextAutoUpd  time.Time

	viewMode          string // "main" | "stats" | "bypass" | "settings"
	confirmClearStats bool
	tracker           *core.TrafficTracker
	appTracker        *core.AppTrafficTracker
	connectedInfo     [3]string // key, remarks, subID
	hasConnectedInfo  bool
	upBPS             float64
	downBPS           float64
	lastStatsTS       time.Time
	statsPolling      bool
	statsRows         []db.TrafficStat
	appRows           []db.AppTraffic

	bypass           BypassState
	activeBypassName string
	bypassDirty      bool

	settingsState SettingsState
	cfgSettings   core.Settings
	settingsDirty bool

	isProd           bool
	restartRequested bool
	pendingUpdate    *core.AppUpdateInfo
	layoutMap        map[string]string

	// Modal state: "" | "sudo" | "add" | "update" | "debug"
	modal         string
	sudoBuf       string
	sudoErr       string
	sudoChecking  bool
	sudoGen       uint64
	sudoOnOK      func(*Model) tea.Cmd
	sudoCancelMsg string
	addBuf        string
	updateInfo    *core.AppUpdateInfo
	updateSel     int
	debugSel      int

	quitting bool
}

// NewModel creates and initializes a Model from SQLite and runtime status.
func NewModel() Model {
	m := Model{
		styles:        DefaultStyles(),
		pings:         make(map[string]*int),
		viewMode:      "main",
		tracker:       &core.TrafficTracker{},
		appTracker:    core.NewAppTrafficTracker(),
		bypass:        NewBypassState(),
		settingsState: NewSettingsState(),
		cfgSettings:   core.GetSettings(""),
		isProd:        core.IsProdBuild(),
		layoutMap:     BuildLayoutMap(nil),
	}
	m.loadData()
	m.refreshStatus()
	m.recomputeAutoUpdate()
	m.log("Запуск v2c")
	return m
}

func (m *Model) log(msg string) {
	ts := time.Now().Format("15:04:05")
	line := fmt.Sprintf("[%s] %s", ts, msg)
	m.events = append([]string{line}, m.events...)
	if len(m.events) > maxEvents {
		m.events = m.events[:maxEvents]
	}
}

func (m *Model) activeSub() *subs.Subscription {
	if len(m.subs) == 0 {
		return nil
	}
	if m.subIdx < 0 {
		m.subIdx = 0
	}
	if m.subIdx >= len(m.subs) {
		m.subIdx = len(m.subs) - 1
	}
	return &m.subs[m.subIdx]
}

func (m *Model) servers() []db.Server {
	sub := m.activeSub()
	if sub == nil {
		return nil
	}
	return sub.Servers
}

func pingKey(host string, port int) string {
	return fmt.Sprintf("%s:%d", host, port)
}

func (m *Model) saveLastServer() {
	srvs := m.servers()
	if m.sel >= 0 && m.sel < len(srvs) && IsSelectable(srvs[m.sel]) {
		if rem := strings.TrimSpace(srvs[m.sel].Remarks); rem != "" {
			_ = db.SetKV("last_server_remarks", rem, "")
		}
	}
}

func (m *Model) adjustScroll() {
	listH := m.height - 7 // bodyH = height-3, listH = bodyH-4
	if listH < 1 {
		listH = 1
	}
	if m.sel < m.scroll {
		m.scroll = m.sel
	} else if m.sel >= m.scroll+listH {
		m.scroll = m.sel - listH + 1
	}
	if m.scroll < 0 {
		m.scroll = 0
	}
}

func (m *Model) restoreSel(preferredRem string) {
	srvs := m.servers()
	if len(srvs) == 0 {
		m.sel = 0
		m.scroll = 0
		return
	}
	m.sel = FirstSelectable(srvs)
	target := preferredRem
	if target == "" {
		target, _ = db.GetKV("last_server_remarks", "", "")
	}
	if target == "" {
		target, _ = db.GetKV("active_remarks", "", "")
	}
	if target != "" {
		for i, srv := range srvs {
			if IsSelectable(srv) && srv.Remarks == target {
				m.sel = i
				break
			}
		}
	}
	m.adjustScroll()
}

func (m *Model) loadData() {
	m.subs, _ = listSubsFn()
	aid, _ := subs.GetActiveSubID("")
	m.subIdx = 0
	for i, s := range m.subs {
		if s.ID == aid {
			m.subIdx = i
			break
		}
	}
	m.restoreSel("")
	m.scroll = 0
}

func (m *Model) recomputeAutoUpdate() {
	hours := m.cfgSettings.AutoUpdateHours
	if hours <= 0 {
		m.nextAutoUpd = time.Time{}
		return
	}
	if hours > core.MaxAutoUpdateHours {
		hours = core.MaxAutoUpdateHours
	}
	interval := time.Duration(hours) * time.Hour
	now := time.Now()
	if len(m.subs) == 0 {
		m.nextAutoUpd = now.Add(interval)
		return
	}
	oldest := m.subs[0].Meta.UpdatedAt
	for _, s := range m.subs[1:] {
		if s.Meta.UpdatedAt < oldest {
			oldest = s.Meta.UpdatedAt
		}
	}
	due := time.Unix(oldest, 0).Add(interval)
	if due.After(now) {
		m.nextAutoUpd = due
	} else {
		m.nextAutoUpd = now
	}
}

func (m *Model) refreshStatus() {
	m.status = getStatusFn()
	if prof, _ := db.GetActiveBypassProfile(""); prof != nil {
		nm := prof.Name
		if nm == "" {
			nm = "Без имени"
		}
		m.activeBypassName = nm
	} else {
		m.activeBypassName = ""
	}
	m.lastStatusTS = time.Now()
	if m.status.XrayPID == 0 {
		m.hasConnectedInfo = false
	}
}

func (m *Model) serverInfoFor(srv db.Server, sub *subs.Subscription) [3]string {
	rem := strings.TrimSpace(srv.Remarks)
	if rem == "" {
		rem = strings.TrimSpace(srv.Address)
	}
	sid := ""
	if sub != nil {
		sid = sub.ID
	}
	return [3]string{fmt.Sprintf("%s:%s:%d:%s", sid, srv.Address, srv.Port, rem), rem, sid}
}

func (m *Model) activeServerInfo() [3]string {
	if m.hasConnectedInfo {
		return m.connectedInfo
	}
	rem := strings.TrimSpace(m.status.ActiveRemarks)
	if rem == "" {
		return [3]string{}
	}
	savedKey, _ := db.GetKV("connected_server_key", "", "")
	savedSID, _ := db.GetKV("connected_sub_id", "", "")
	if savedKey != "" && strings.HasSuffix(savedKey, ":"+rem) {
		return [3]string{savedKey, rem, savedSID}
	}
	for i := range m.subs {
		sub := &m.subs[i]
		for _, srv := range sub.Servers {
			if IsSelectable(srv) && strings.TrimSpace(srv.Remarks) == rem {
				return m.serverInfoFor(srv, sub)
			}
		}
	}
	return [3]string{":" + rem, rem, ""}
}

func init() {
	_ = os.Getenv("TERM")
}
