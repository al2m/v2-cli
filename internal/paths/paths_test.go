package paths

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
)

func TestPickClashPort(t *testing.T) {
	ln1, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p1 := ln1.Addr().(*net.TCPAddr).Port
	_ = ln1.Close()

	ln2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p2 := ln2.Addr().(*net.TCPAddr).Port
	_ = ln2.Close()

	if p1 == p2 {
		t.Skip("OS reused ephemeral port")
	}

	if got := PickClashPort("127.0.0.1", []int{p1, p2}); got != p1 {
		t.Fatalf("expected %d, got %d", p1, got)
	}

	h1, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p1)))
	if err != nil {
		t.Fatal(err)
	}
	defer h1.Close()

	if got := PickClashPort("127.0.0.1", []int{p1, p2}); got != p2 {
		t.Fatalf("expected fallback %d, got %d", p2, got)
	}

	h2, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p2)))
	if err != nil {
		t.Fatal(err)
	}
	defer h2.Close()

	if got := PickClashPort("127.0.0.1", []int{p1, p2}); got != p1 {
		t.Fatalf("expected default first port %d when both occupied, got %d", p1, got)
	}
}

func TestGetActiveClashPort(t *testing.T) {
	td := t.TempDir()
	cfgPath := filepath.Join(td, "singbox_tun.json")
	old := overrideSingboxCfg
	overrideSingboxCfg = cfgPath
	defer func() { overrideSingboxCfg = old }()

	if got := GetActiveClashPort(); got != LocalClashPort {
		t.Fatalf("missing file: expected %d, got %d", LocalClashPort, got)
	}

	raw, _ := json.Marshal(map[string]any{
		"experimental": map[string]any{
			"clash_api": map[string]any{"external_controller": "127.0.0.1:9091"},
		},
	})
	_ = os.WriteFile(cfgPath, raw, 0o600)
	if got := GetActiveClashPort(); got != 9091 {
		t.Fatalf("expected 9091, got %d", got)
	}

	_ = os.WriteFile(cfgPath, []byte("{bad-json"), 0o600)
	if got := GetActiveClashPort(); got != LocalClashPort {
		t.Fatalf("malformed json: expected %d, got %d", LocalClashPort, got)
	}

	rawBad, _ := json.Marshal(map[string]any{
		"experimental": map[string]any{
			"clash_api": map[string]any{"external_controller": "127.0.0.1:abc"},
		},
	})
	_ = os.WriteFile(cfgPath, rawBad, 0o600)
	if got := GetActiveClashPort(); got != LocalClashPort {
		t.Fatalf("bad port: expected %d, got %d", LocalClashPort, got)
	}
}

func TestProdDevBinPriority(t *testing.T) {
	td := t.TempDir()
	fakeData := filepath.Join(td, "data")
	fakeProj := filepath.Join(td, "proj")
	fakePathDir := filepath.Join(td, "path")
	for _, d := range []string{filepath.Join(fakeProj, "bin"), filepath.Join(fakeData, "bin"), fakePathDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	projBin := filepath.Join(fakeProj, "bin", XrayBinName())
	dataBin := filepath.Join(fakeData, "bin", XrayBinName())
	pathBin := filepath.Join(fakePathDir, XrayBinName())
	sbProjBin := filepath.Join(fakeProj, "bin", SingboxBinName())
	_ = os.WriteFile(projBin, []byte("proj"), 0o755)
	_ = os.WriteFile(pathBin, []byte("path"), 0o755)
	_ = os.WriteFile(sbProjBin, []byte("sb-proj"), 0o755)

	oldProj, oldData := overrideProjectDir, overrideDataDir
	overrideProjectDir, overrideDataDir = fakeProj, fakeData
	defer func() {
		overrideProjectDir, overrideDataDir = oldProj, oldData
	}()
	t.Setenv("PATH", fakePathDir)

	// Prod mode: ignore project/bin, use PATH when data/bin empty.
	t.Setenv("V2C_FORCE_PROD", "1")
	t.Setenv("V2C_FORCE_DEV", "")
	if got := BinDir(); got != filepath.Join(fakeData, "bin") {
		t.Fatalf("prod BinDir = %s", got)
	}
	if got := FindBin("xray"); got != pathBin {
		t.Fatalf("prod FindBin empty data = %s, want %s", got, pathBin)
	}
	_ = os.WriteFile(dataBin, []byte("data"), 0o755)
	if got := FindBin("xray"); got != dataBin {
		t.Fatalf("prod FindBin with data = %s, want %s", got, dataBin)
	}

	// Dev mode: project/bin > data/bin > PATH.
	t.Setenv("V2C_FORCE_PROD", "")
	t.Setenv("V2C_FORCE_DEV", "1")
	if got := BinDir(); got != filepath.Join(fakeProj, "bin") {
		t.Fatalf("dev BinDir = %s", got)
	}
	if got := FindBin("xray"); got != projBin {
		t.Fatalf("dev FindBin = %s, want %s", got, projBin)
	}
	if got := FindXrayBin(); got != projBin {
		t.Fatalf("dev FindXrayBin = %s, want %s", got, projBin)
	}
	if got := FindSingboxBin(); got != sbProjBin {
		t.Fatalf("dev FindSingboxBin = %s, want %s", got, sbProjBin)
	}
	if got := FindBin(""); got != "" {
		t.Fatalf("FindBin(\"\") = %q, want empty", got)
	}
	_ = os.Remove(projBin)
	if got := FindBin("xray"); got != dataBin {
		t.Fatalf("dev FindBin no proj = %s, want %s", got, dataBin)
	}
	_ = os.Remove(dataBin)
	if got := FindBin("xray"); got != pathBin {
		t.Fatalf("dev FindBin path = %s, want %s", got, pathBin)
	}
}

func TestEnsureDirs(t *testing.T) {
	td := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(td, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(td, "state"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(td, "data"))

	if err := EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "linux" {
		if got, want := ConfigDir(), filepath.Join(td, "cfg", "v2c"); got != want {
			t.Fatalf("ConfigDir = %q, want %q", got, want)
		}
		if got, want := StateDir(), filepath.Join(td, "state", "v2c"); got != want {
			t.Fatalf("StateDir = %q, want %q", got, want)
		}
		if got, want := DataDir(), filepath.Join(td, "data", "v2c"); got != want {
			t.Fatalf("DataDir = %q, want %q", got, want)
		}
	}
	for _, d := range []string{ConfigDir(), StateDir()} {
		info, err := os.Stat(d)
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
			t.Fatalf("%s perm = %o, want 0700", d, info.Mode().Perm())
		}
	}
}

func TestPlatformConstantsAndBinNames(t *testing.T) {
	switch runtime.GOOS {
	case "linux":
		if ExeSuffix != "" {
			t.Fatalf("linux ExeSuffix = %q, want empty", ExeSuffix)
		}
		if TunIface != "singbox_tun" {
			t.Fatalf("linux TunIface = %q, want singbox_tun", TunIface)
		}
	case "darwin":
		if ExeSuffix != "" {
			t.Fatalf("darwin ExeSuffix = %q, want empty", ExeSuffix)
		}
		if TunIface != "" {
			t.Fatalf("darwin TunIface = %q, want empty", TunIface)
		}
	case "windows":
		if ExeSuffix != ".exe" {
			t.Fatalf("windows ExeSuffix = %q, want .exe", ExeSuffix)
		}
		if TunIface != "singbox_tun" {
			t.Fatalf("windows TunIface = %q, want singbox_tun", TunIface)
		}
	}
	if got, want := XrayBinName(), "xray"+ExeSuffix; got != want {
		t.Fatalf("XrayBinName() = %q, want %q", got, want)
	}
	if got, want := SingboxBinName(), "sing-box"+ExeSuffix; got != want {
		t.Fatalf("SingboxBinName() = %q, want %q", got, want)
	}
}
