package cli

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/al2m/v2-cli/internal/core"
	"github.com/al2m/v2-cli/internal/db"
	"github.com/al2m/v2-cli/internal/subs"
)

func TestCLIHelpVersionStatusHWID(t *testing.T) {
	td := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(td, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(td, "state"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(td, "data"))

	oldStatus := getStatusFn
	defer func() { getStatusFn = oldStatus }()
	getStatusFn = func() core.Status { return core.Status{SingboxPID: 4242, ActiveRemarks: "DE-1"} }

	var out, errBuf bytes.Buffer
	if rc := Run([]string{"--help"}, &out, &errBuf, nil); rc != 0 || !strings.Contains(out.String(), "v2c --start") {
		t.Fatalf("help failed: rc=%d out=%q", rc, out.String())
	}

	out.Reset()
	if rc := Run([]string{"--version"}, &out, &errBuf, nil); rc != 0 || !strings.Contains(out.String(), "v2c v") {
		t.Fatalf("version failed: rc=%d out=%q", rc, out.String())
	}

	out.Reset()
	if rc := Run([]string{"status"}, &out, &errBuf, nil); rc != 0 ||
		!strings.Contains(out.String(), "ON (sing-box pid=4242)") ||
		!strings.Contains(out.String(), "DE-1") {
		t.Fatalf("status failed: rc=%d out=%q", rc, out.String())
	}

	out.Reset()
	if rc := Run([]string{"hwid", "set", "my-id-99"}, &out, &errBuf, nil); rc != 0 || !strings.Contains(out.String(), "my-id-99") {
		t.Fatalf("hwid set failed: rc=%d out=%q err=%q", rc, out.String(), errBuf.String())
	}

	out.Reset()
	if rc := Run([]string{"hwid", "toggle"}, &out, &errBuf, nil); rc != 0 || !strings.Contains(out.String(), "OFF") {
		t.Fatalf("hwid toggle failed: rc=%d out=%q", rc, out.String())
	}

	out.Reset()
	if rc := Run([]string{"hwid", "regen"}, &out, &errBuf, nil); rc != 0 || !strings.Contains(out.String(), "Новый HWID:") {
		t.Fatalf("hwid regen failed: rc=%d out=%q", rc, out.String())
	}

	out.Reset()
	errBuf.Reset()
	if rc := Run([]string{"unknowncmd"}, &out, &errBuf, nil); rc != 2 {
		t.Fatalf("unknown cmd rc=%d, want 2", rc)
	}
}

func TestEnsureSudoCLIMissingAndPickServer(t *testing.T) {
	oldHas := hasSudoAccessFn
	oldLook := lookPathFn
	defer func() {
		hasSudoAccessFn = oldHas
		lookPathFn = oldLook
	}()

	hasSudoAccessFn = func() bool { return false }
	lookPathFn = func(string) (string, error) { return "", errors.New("missing") }

	var errBuf bytes.Buffer
	if ensureSudoCLI(&errBuf) {
		t.Fatalf("expected false when sudo missing")
	}
	if !strings.Contains(errBuf.String(), "команда sudo не найдена") {
		t.Fatalf("unexpected msg: %q", errBuf.String())
	}

	list := []subs.Subscription{
		{ID: "s1", Servers: []db.Server{{Remarks: "Hdr", IsHeader: true}, {Remarks: "A1"}}},
		{ID: "s2", Servers: []db.Server{{Remarks: "B1"}, {Remarks: "B2"}}},
	}
	if srv := pickFirstServer(list, "s2", ""); srv == nil || srv.Remarks != "B1" {
		t.Fatalf("expected B1, got %+v", srv)
	}
	if srv := pickFirstServer(list, "s1", "B2"); srv == nil || srv.Remarks != "B2" {
		t.Fatalf("expected preferred B2, got %+v", srv)
	}
}
