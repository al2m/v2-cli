package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/al2m/v2-cli/internal/core"
	"github.com/al2m/v2-cli/internal/db"
	"github.com/al2m/v2-cli/internal/subs"
)

func setupTestEnv(t *testing.T) {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(tmp, "data"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(tmp, "state"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(tmp, "run"))
	if err := db.InitDB(""); err != nil {
		t.Fatalf("InitDB failed: %v", err)
	}
}

func TestKeymapBuildAndNormalize(t *testing.T) {
	m := BuildLayoutMap([]string{"us", "ru"})
	if len(m) == 0 {
		t.Skip("XKB symbols not available on host")
	}
	cases := [][2]string{
		{"й", "q"},
		{"щ", "o"},
		{"ы", "s"},
		{"з", "p"},
		{"Й", "Q"},
		{"a", "a"},
	}
	for _, tc := range cases {
		if got := NormalizeKey(tc[0], m); got != tc[1] {
			t.Errorf("NormalizeKey(%q) = %q, want %q", tc[0], got, tc[1])
		}
	}
}

func TestWidgetsHelpers(t *testing.T) {
	if got := FmtBytes(0); got != "0B" {
		t.Errorf("FmtBytes(0) = %q", got)
	}
	if got := FmtBytes(2 * 1024 * 1024 * 1024); got != "2.0GB" {
		t.Errorf("FmtBytes(2GB) = %q", got)
	}
	if got := ClipText("abcdef", 4); got != "abc…" {
		t.Errorf("ClipText = %q, want abc…", got)
	}
	srvs := []db.Server{
		{Remarks: "Group", IsHeader: true},
		{Remarks: "A"},
		{Remarks: "B"},
	}
	if got := FirstSelectable(srvs); got != 1 {
		t.Errorf("FirstSelectable = %d, want 1", got)
	}
	if got := MoveSel(srvs, 1, 1); got != 2 {
		t.Errorf("MoveSel(1, +1) = %d, want 2", got)
	}
	if got := MoveSel(srvs, 1, -1); got != 1 {
		t.Errorf("MoveSel(1, -1) = %d, want 1", got)
	}
}

func TestRenderStatsView(t *testing.T) {
	st := DefaultStyles()
	rows := []db.AppTraffic{
		{AppName: "Firefox", UpBytes: 1000, DownBytes: 4000},
		{AppName: "Steam", UpBytes: 500, DownBytes: 2500},
	}
	subList := []subs.Subscription{{ID: "s1", Name: "Main", Meta: subs.Meta{Upload: 100, Download: 900, Total: 10000}}}
	out := RenderStatsView(80, 24, subList, rows, 1024, 2048, st, false)
	if !strings.Contains(out, "Firefox") || !strings.Contains(out, "Steam") {
		t.Errorf("expected app names in stats view:\n%s", out)
	}
	if !strings.Contains(out, "Статистика трафика") {
		t.Errorf("missing header in stats view")
	}
}

func TestSettingsStateEditAndView(t *testing.T) {
	setupTestEnv(t)
	s := NewSettingsState()
	s.Open()
	out := RenderSettingsView(80, 24, &s, DefaultStyles())
	if !strings.Contains(out, "1. VPN DNS:") || !strings.Contains(out, "12. sing-box:") {
		t.Errorf("settings view missing rows:\n%s", out)
	}
	exit, _ := s.HandleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}}, nil, nil)
	if !exit {
		t.Errorf("expected exit=true on q")
	}
}

func TestBypassInlineInputNoNormalize(t *testing.T) {
	setupTestEnv(t)
	b := NewBypassState()
	b.Open()
	// Create a fresh profile & enter editing name.
	b.HandleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}}, nil, nil)
	b.HandleKey(tea.KeyMsg{Type: tea.KeyEnter}, nil, nil)
	if !b.Editing {
		t.Fatalf("expected Editing=true")
	}
	lmap := map[string]string{"й": "q", "ы": "s"}
	b.HandleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("йы")}, lmap, nil)
	if b.EditBuf != "йы" {
		t.Errorf("inline edit normalized Cyrillic: got %q, want йы", b.EditBuf)
	}
	b.HandleKey(tea.KeyMsg{Type: tea.KeyEnter}, lmap, nil)
	if p := b.CurProfile(); p == nil || p.Name != "йы" {
		t.Errorf("saved profile name = %+v, want йы", p)
	}
}

func TestModelConfirmDelAndFooter(t *testing.T) {
	setupTestEnv(t)
	m := NewModel()
	m.width = 100
	m.height = 24
	m.subs = []subs.Subscription{{
		ID: "s1", Name: "Sub1",
		Servers: []db.Server{{Remarks: "Alpha", Address: "1.1.1.1", Port: 443}, {Remarks: "Beta", Address: "2.2.2.2", Port: 443}},
	}}
	m.sel = 0

	// Dev footer shows reload/debug hints.
	m.isProd = false
	f1, _ := m.renderFooter(120)
	if !strings.Contains(f1, "[r] Перезагрузить") || !strings.Contains(f1, "[d] Debug") {
		t.Errorf("dev footer missing hints: %q", f1)
	}
	// Prod footer hides them.
	m.isProd = true
	f1, _ = m.renderFooter(120)
	if strings.Contains(f1, "[r] Перезагрузить") || strings.Contains(f1, "[d] Debug") {
		t.Errorf("prod footer leaked dev hints: %q", f1)
	}

	// confirm_del + Esc cancels instead of quitting.
	m.confirmDel = true
	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	nm := next.(Model)
	if nm.confirmDel || nm.quitting || cmd != nil {
		t.Errorf("Esc during confirmDel should cancel delete, not quit (confirmDel=%v quitting=%v)", nm.confirmDel, nm.quitting)
	}
	// confirm_del + q also cancels delete instead of quitting.
	nm.confirmDel = true
	next, cmd = nm.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	nm = next.(Model)
	if nm.confirmDel || nm.quitting || cmd != nil {
		t.Errorf("q during confirmDel should cancel delete, not quit")
	}
}

func TestModelUpdatePreservesCursor(t *testing.T) {
	setupTestEnv(t)
	orig := updateSubFn
	defer func() { updateSubFn = orig }()
	updateSubFn = func(id string) ([]subs.Subscription, int, []string, error) {
		return []subs.Subscription{{
			ID: "s1", Name: "Sub1",
			Servers: []db.Server{
				{Remarks: "NewFirst", Address: "3.3.3.3", Port: 443},
				{Remarks: "Beta", Address: "2.2.2.2", Port: 443},
				{Remarks: "Alpha", Address: "1.1.1.1", Port: 443},
			},
		}}, 3, nil, nil
	}
	m := NewModel()
	m.subs = []subs.Subscription{{
		ID: "s1", Name: "Sub1",
		Servers: []db.Server{
			{Remarks: "Alpha", Address: "1.1.1.1", Port: 443},
			{Remarks: "Beta", Address: "2.2.2.2", Port: 443},
		},
	}}
	m.sel = 1 // Beta
	cmd := m.actionUpdate(false)
	if cmd == nil {
		t.Fatalf("expected non-nil update cmd")
	}
	msg := cmd()
	next, _ := m.Update(msg)
	nm := next.(Model)
	if nm.sel != 1 || nm.servers()[nm.sel].Remarks != "Beta" {
		t.Errorf("cursor not preserved: sel=%d remarks=%q", nm.sel, nm.servers()[nm.sel].Remarks)
	}
}

func TestModelMissingSudoSkipsModal(t *testing.T) {
	setupTestEnv(t)
	origHas := hasSudoAccessFn
	origLook := lookPathFn
	defer func() {
		hasSudoAccessFn = origHas
		lookPathFn = origLook
	}()
	hasSudoAccessFn = func() bool { return false }
	lookPathFn = func(name string) (string, error) { return "", os.ErrNotExist }

	m := NewModel()
	ok, cmd := m.ensureSudo(func(m *Model) tea.Cmd { return nil })
	if ok || cmd != nil || m.modal != "" {
		t.Errorf("expected missing sudo to skip modal, got ok=%v modal=%q", ok, m.modal)
	}
}

func TestAcquireReleaseTUILock(t *testing.T) {
	p := filepath.Join(t.TempDir(), "v2c.lock")
	fh1 := AcquireTUILock(p)
	if fh1 == nil {
		t.Fatalf("first AcquireTUILock failed")
	}
	defer ReleaseTUILock(fh1)
	if fh2 := AcquireTUILock(p); fh2 != nil {
		ReleaseTUILock(fh2)
		t.Fatalf("second AcquireTUILock should fail while locked")
	}
	ReleaseTUILock(fh1)
	fh3 := AcquireTUILock(p)
	if fh3 == nil {
		t.Fatalf("AcquireTUILock after release failed")
	}
	ReleaseTUILock(fh3)
}

func TestStaleSudoResultIgnored(t *testing.T) {
	setupTestEnv(t)
	m := NewModel()
	called := false
	m.modal = "sudo"
	m.sudoChecking = true
	m.sudoGen = 5
	m.sudoOnOK = func(m *Model) tea.Cmd {
		called = true
		return nil
	}
	next, _ := m.Update(sudoResultMsg{gen: 4, ok: true})
	nm := next.(Model)
	if called || !nm.sudoChecking || nm.modal != "sudo" {
		t.Fatalf("stale sudoResultMsg was not ignored (called=%v checking=%v modal=%q)", called, nm.sudoChecking, nm.modal)
	}
	next, _ = nm.Update(sudoResultMsg{gen: 5, ok: true})
	nm = next.(Model)
	if !called || nm.sudoChecking || nm.modal != "" {
		t.Fatalf("matching sudoResultMsg was not applied (called=%v checking=%v modal=%q)", called, nm.sudoChecking, nm.modal)
	}
}

var _ = core.Settings{}
