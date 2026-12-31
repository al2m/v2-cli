package core

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/al2m/v2-cli/internal/db"
	"github.com/al2m/v2-cli/internal/paths"
)

func makeXrayZip(t *testing.T, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("xray")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write(content)
	_ = zw.Close()
	return buf.Bytes()
}

func makeSingboxTgz(t *testing.T, content []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	_ = tw.WriteHeader(&tar.Header{
		Name:     "sing-box-1.14.0-linux-amd64/sing-box",
		Mode:     0o755,
		Size:     int64(len(content)),
		Typeflag: tar.TypeReg,
	})
	_, _ = tw.Write(content)
	_ = tw.Close()
	_ = gw.Close()
	return buf.Bytes()
}

func TestDownloaderAssetsAndCompat(t *testing.T) {
	xAssets := []Asset{{Name: "Xray-linux-64.zip"}, {Name: "Xray-linux-arm64-v8a.zip"}}
	if a, err := PickXrayAsset(xAssets, "x86_64"); err != nil || a.Name != "Xray-linux-64.zip" {
		t.Fatalf("PickXrayAsset x86_64: %+v %v", a, err)
	}
	if a, err := PickXrayAsset(xAssets, "aarch64"); err != nil || a.Name != "Xray-linux-arm64-v8a.zip" {
		t.Fatalf("PickXrayAsset aarch64: %+v %v", a, err)
	}
	sAssets := []Asset{
		{Name: "sing-box-1.14.0-linux-amd64-glibc.tar.gz"},
		{Name: "sing-box-1.14.0-linux-amd64.tar.gz"},
		{Name: "sing-box-1.14.0-linux-arm64.tar.gz"},
	}
	if a, err := PickSingboxAsset(sAssets, "x86_64"); err != nil || a.Name != "sing-box-1.14.0-linux-amd64.tar.gz" {
		t.Fatalf("PickSingboxAsset amd64: %+v %v", a, err)
	}

	oldVerFn := getBinVerFn
	defer func() { getBinVerFn = oldVerFn }()

	getBinVerFn = func(string) string { return "v1.12.0" }
	if ok, err := IsCoreCompatible("sing-box", "/bin/sb"); err != nil || !ok {
		t.Fatalf("1.12.0 should be compatible")
	}
	getBinVerFn = func(string) string { return "v1.11.9" }
	if ok, _ := IsCoreCompatible("sing-box", "/bin/sb"); ok {
		t.Fatalf("1.11.9 should be incompatible")
	}
	getBinVerFn = func(string) string { return "v26.0.0" }
	if ok, _ := IsCoreCompatible("xray", "/bin/xray"); !ok {
		t.Fatalf("26.0.0 should be compatible")
	}
	getBinVerFn = func(string) string { return "v25.12.31" }
	if ok, _ := IsCoreCompatible("xray", "/bin/xray"); ok {
		t.Fatalf("25.12.31 should be incompatible")
	}
}

func TestDownloaderEnsureRedirectAndExtract(t *testing.T) {
	oldFind := findSingboxBinFn
	oldTag := resolveLatestTagFn
	oldHTTP := httpGetFn
	defer func() {
		findSingboxBinFn = oldFind
		resolveLatestTagFn = oldTag
		httpGetFn = oldHTTP
	}()

	td := t.TempDir()
	tgz := makeSingboxTgz(t, []byte("redirect-singbox"))
	var seenURL string
	findSingboxBinFn = func() string { return "" }
	resolveLatestTagFn = func(string, time.Duration) (string, error) { return "v1.14.12", nil }
	httpGetFn = func(u string, _ time.Duration) ([]byte, error) {
		seenURL = u
		return tgz, nil
	}
	out, err := EnsureSingbox(td)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(out)
	if string(b) != "redirect-singbox" {
		t.Fatalf("extracted = %q", string(b))
	}
	if !strings.Contains(seenURL, "sing-box-1.14.12-linux-") || strings.Contains(seenURL, "api.github.com") {
		t.Fatalf("unexpected url: %s", seenURL)
	}

	// Xray extract check
	xz := makeXrayZip(t, []byte("fresh-xray"))
	xo, err := extractXray(xz, filepath.Join(td, "xray"))
	if err != nil {
		t.Fatal(err)
	}
	xb, _ := os.ReadFile(xo)
	if string(xb) != "fresh-xray" {
		t.Fatalf("xray = %q", string(xb))
	}
}

func TestCheckCoreUpdateSemver(t *testing.T) {
	oldTag := resolveLatestTagFn
	oldHTTP := httpGetFn
	oldInst := getInstalledVerFn
	defer func() {
		resolveLatestTagFn = oldTag
		httpGetFn = oldHTTP
		getInstalledVerFn = oldInst
	}()

	resolveLatestTagFn = func(string, time.Duration) (string, error) { return "", errors.New("fallback") }
	httpGetFn = func(string, time.Duration) ([]byte, error) { return []byte(`{"tag_name":"v26.10.0"}`), nil }

	getInstalledVerFn = func(string) string { return "v26.9.9" }
	info, err := CheckCoreUpdate("xray")
	if err != nil || !info.HasUpdate || info.Latest != "v26.10.0" {
		t.Fatalf("unexpected info: %+v %v", info, err)
	}
	getInstalledVerFn = func(string) string { return "v26.10.0" }
	if info, _ = CheckCoreUpdate("xray"); info.HasUpdate {
		t.Fatalf("expected no update")
	}
	getInstalledVerFn = func(string) string { return "не установлен" }
	if info, _ = CheckCoreUpdate("xray"); !info.HasUpdate {
		t.Fatalf("expected update when missing")
	}
}

func TestUpdaterVerifyAndAtomicInstall(t *testing.T) {
	oldHTTP := httpGetFn
	oldArch := normArchFn
	defer func() {
		httpGetFn = oldHTTP
		normArchFn = oldArch
	}()
	normArchFn = func(string) (string, error) { return "amd64", nil }

	goodELF := []byte("\x7fELF-new-binary-payload")
	sum := sha256.Sum256(goodELF)
	goodSHA := hex.EncodeToString(sum[:])

	manifest, _ := json.Marshal(map[string]any{
		"version":     "9.9.9",
		"linux_amd64": map[string]string{"url": "https://example.com/v2c", "sha256": goodSHA},
	})
	httpGetFn = func(string, time.Duration) ([]byte, error) { return manifest, nil }
	info, err := CheckAppUpdate("https://example.com/version.json", "1.0.5")
	if err != nil || info == nil || info.Latest != "9.9.9" || info.SHA256 != goodSHA {
		t.Fatalf("CheckAppUpdate = %+v %v", info, err)
	}
	if same, _ := CheckAppUpdate("https://example.com/version.json", "9.9.9"); same != nil {
		t.Fatalf("expected nil when already latest")
	}

	target := filepath.Join(t.TempDir(), "v2c")
	_ = os.WriteFile(target, []byte("\x7fELF-old"), 0o755)
	httpGetFn = func(string, time.Duration) ([]byte, error) { return goodELF, nil }
	if _, err := DownloadAndInstallUpdate(*info, target); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(target)
	if !bytes.Equal(got, goodELF) {
		t.Fatalf("target not updated")
	}
	if st, _ := os.Stat(target); st.Mode().Perm() != 0o755 {
		t.Fatalf("perm = %o, want 0755", st.Mode().Perm())
	}

	// Bad SHA rejected
	httpGetFn = func(string, time.Duration) ([]byte, error) { return []byte("\x7fELF-bad"), nil }
	if _, err := DownloadAndInstallUpdate(*info, target); err == nil || !strings.Contains(err.Error(), "SHA-256") {
		t.Fatalf("expected SHA error, got %v", err)
	}

	// Non-ELF rejected even with matching SHA
	notELF := []byte("<html>404</html>")
	nsum := sha256.Sum256(notELF)
	httpGetFn = func(string, time.Duration) ([]byte, error) { return notELF, nil }
	if _, err := DownloadAndInstallUpdate(AppUpdateInfo{URL: "https://x", SHA256: hex.EncodeToString(nsum[:])}, target); err == nil || !strings.Contains(err.Error(), "ELF") {
		t.Fatalf("expected ELF error, got %v", err)
	}
}

func TestStatsTrackersAndNormalize(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "v2c.db")
	c := ParseXrayVars(map[string]any{"stats": map[string]any{"outbound": map[string]any{"proxy": map[string]any{"uplink": float64(100), "downlink": float64(200)}}}})
	if c == nil || c.Up != 100 || c.Down != 200 {
		t.Fatalf("ParseXrayVars = %+v", c)
	}
	if ParseXrayVars(map[string]any{}) != nil {
		t.Fatalf("expected nil for empty payload")
	}

	tr := &TrafficTracker{}
	t0, t1, t2 := 10.0, 12.0, 14.0
	if up, down := tr.Poll("k1", "Node A", "s1", &Counters{1000, 2000}, dbPath, &t0); up != 0 || down != 0 {
		t.Fatalf("baseline should be 0")
	}
	if up, down := tr.Poll("k1", "Node A", "s1", &Counters{1400, 3000}, dbPath, &t1); up != 200 || down != 500 {
		t.Fatalf("speed = %v, %v", up, down)
	}
	// Counter reset simulates xray restart
	if up, down := tr.Poll("k1", "Node A", "s1", &Counters{100, 500}, dbPath, &t2); up != 50 || down != 250 {
		t.Fatalf("restart speed = %v, %v", up, down)
	}
	rows, _ := db.ListTrafficStats(10, dbPath)
	if len(rows) != 1 || rows[0].UpBytes != 500 || rows[0].DownBytes != 1500 {
		t.Fatalf("rows = %+v", rows)
	}

	if NormalizeAppName("/usr/lib/firefox/firefox", "") != "Firefox" ||
		NormalizeAppName("", "Isolated Web Co") != "Firefox" ||
		NormalizeAppName("/usr/bin/materialgram", "") != "Telegram" ||
		NormalizeAppName("/usr/bin/vesktop", "") != "Discord" ||
		NormalizeAppName("/usr/bin/code", "") != "VS Code" ||
		NormalizeAppName("", "python3.14 (al2m)") != "python3.14" ||
		NormalizeAppName("", "") != "Другое" {
		t.Fatalf("NormalizeAppName mismatch")
	}
	if !IsInternalCoreProcess("", "xray (al2m)") || !IsInternalCoreProcess("", "sing-box (root)") || IsInternalCoreProcess("", "python3 (al2m)") {
		t.Fatalf("IsInternalCoreProcess mismatch")
	}

	at := NewAppTrafficTracker()
	c1 := []Connection{
		{ID: "x1", Upload: 5000, Download: 9000},
		{ID: "c1", Upload: 100, Download: 400},
		{ID: "c2", Upload: 50, Download: 150},
	}
	c1[0].Metadata.Process = "xray (al2m)"
	c1[1].Metadata.ProcessPath = "/usr/lib/firefox/firefox"
	c1[2].Metadata.Process = "Web Content"
	d1 := at.Poll(c1, true, dbPath)
	if d1["Firefox"].Up != 150 || d1["Firefox"].Down != 550 || len(d1) != 1 {
		t.Fatalf("d1 = %+v", d1)
	}
	c2 := []Connection{
		{ID: "c1", Upload: 300, Download: 600},
		{ID: "c2", Upload: 20, Download: 80},
	}
	c2[0].Metadata.ProcessPath = "/usr/lib/firefox/firefox"
	c2[1].Metadata.ProcessPath = "/usr/bin/vesktop"
	d2 := at.Poll(c2, true, dbPath)
	if d2["Firefox"].Up != 200 || d2["Discord"].Down != 80 {
		t.Fatalf("d2 = %+v", d2)
	}

	// Test FetchSingboxConnections against httptest server.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"connections":[]}`))
	}))
	defer srv.Close()
	port := srv.Listener.Addr().(*net.TCPAddr).Port
	if conns, ok := FetchSingboxConnections("127.0.0.1", port, time.Second); !ok || len(conns) != 0 {
		t.Fatalf("FetchSingboxConnections failed: %v %v", conns, ok)
	}
}

func TestEngineConnectAndPgrepProc(t *testing.T) {
	// Test pgrepProc finds a real child process.
	marker := "v2c_go_pgrep_marker_" + t.Name()
	child := exec.Command("sh", "-c", "sleep 30; : "+marker)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	}()
	var pids []int
	found := false
	for attempt := 0; attempt < 25 && !found; attempt++ {
		pids = pgrepProc(marker)
		for _, p := range pids {
			if p == child.Process.Pid {
				found = true
				break
			}
		}
		if !found {
			time.Sleep(20 * time.Millisecond)
		}
	}
	if !found {
		t.Fatalf("pgrepProc did not find child pid %d in %v", child.Process.Pid, pids)
	}

	// Test Connect stops xray when StartSingbox fails.
	oldStatus := getStatusFn
	oldSettings := getSettingsFn
	oldResolve := resolveIPsFn
	oldStopX := stopXrayFn
	oldStopS := stopSingFn
	oldStartX := startXrayFn
	oldStartS := startSingFn
	defer func() {
		getStatusFn = oldStatus
		getSettingsFn = oldSettings
		resolveIPsFn = oldResolve
		stopXrayFn = oldStopX
		stopSingFn = oldStopS
		startXrayFn = oldStartX
		startSingFn = oldStartS
	}()
	stopXCount := 0
	getStatusFn = func(string) Status { return Status{} }
	getSettingsFn = func(string) Settings { return DefaultSettings() }
	resolveIPsFn = func(string) []string { return []string{"1.2.3.4"} }
	stopXrayFn = func() { stopXCount++ }
	stopSingFn = func() {}
	startXrayFn = func(db.Server, *Settings, string, []string) (int, error) { return 1111, nil }
	startSingFn = func(*db.BypassProfile, string, *Settings, string, []string) (int, error) { return 0, errors.New("boom") }

	if err := Connect(db.Server{Address: "1.2.3.4", Remarks: "Test"}, filepath.Join(t.TempDir(), "v2c.db")); err == nil || err.Error() != "boom" {
		t.Fatalf("expected boom, got %v", err)
	}
	if stopXCount != 2 {
		t.Fatalf("expected StopXray called twice, got %d", stopXCount)
	}

	// Root check shortcuts.
	oldEuid := geteuidFn
	defer func() { geteuidFn = oldEuid }()
	geteuidFn = func() int { return 0 }
	if !HasSudoAccess() {
		t.Fatalf("root should have sudo access")
	}
	if ok, msg := ValidateSudoPasswordDetail("any"); !ok || msg != "" {
		t.Fatalf("root validate should succeed")
	}
	_ = paths.LocalClashPort
}

func TestValidateSudoPasswordScenarios(t *testing.T) {
	oldEuid := geteuidFn
	oldLook := lookPathFn
	defer func() {
		geteuidFn = oldEuid
		lookPathFn = oldLook
	}()
	geteuidFn = func() int { return 1000 }

	// Missing sudo binary
	lookPathFn = func(string) (string, error) { return "", errors.New("not found") }
	if ok, msg := ValidateSudoPasswordDetail("pw"); ok || !strings.Contains(msg, "sudo") {
		t.Fatalf("missing sudo: ok=%v msg=%q", ok, msg)
	}

	// Fake sudo script in PATH
	fakeDir := t.TempDir()
	fakeSudo := filepath.Join(fakeDir, "sudo")
	lookPathFn = func(string) (string, error) { return fakeSudo, nil }
	t.Setenv("PATH", fakeDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	cases := []struct {
		name   string
		script string
		wantOK bool
		wantIn string
	}{
		{"ok", "#!/bin/sh\nread _\necho '__V2C_SUDO__' >&2\nexit 0\n", true, ""},
		{"wrong_double_prompt", "#!/bin/sh\nread _\necho '__V2C_SUDO__' >&2\necho 'Sorry, try again.' >&2\necho '__V2C_SUDO__' >&2\nsleep 10\n", false, "Неверный пароль"},
		{"locked", "#!/bin/sh\nread _\necho '__V2C_SUDO__' >&2\necho 'The account is locked due to 3 failed logins.' >&2\nexit 1\n", false, "pam_faillock"},
		{"sudoers", "#!/bin/sh\nread _\necho '__V2C_SUDO__' >&2\necho 'alice is not in the sudoers file.' >&2\nexit 1\n", false, "sudoers"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(fakeSudo, []byte(tc.script), 0o755); err != nil {
				t.Fatal(err)
			}
			ok, msg := ValidateSudoPasswordDetail("s3cr3t")
			if ok != tc.wantOK {
				t.Fatalf("ok = %v, want %v (msg=%q)", ok, tc.wantOK, msg)
			}
			if tc.wantIn != "" && !strings.Contains(msg, tc.wantIn) {
				t.Fatalf("msg = %q, want substring %q", msg, tc.wantIn)
			}
		})
	}
}
