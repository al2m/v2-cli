package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/al2m/v2-cli/internal/db"
	"github.com/al2m/v2-cli/internal/paths"
)

const (
	sudoPrompt        = "__V2C_SUDO__\n"
	sudoLockedMsg     = "Аккаунт временно заблокирован (pam_faillock), подождите"
	sudoBadMsg        = "Неверный пароль, попробуйте ещё раз"
	sudoMissingMsg    = "Команда sudo не установлена (запустите от root или установите sudo)"
	sudoNotAllowedMsg = "Пользователь не в списке sudoers"
)

var sudoMarker = []byte("__V2C_SUDO__")

// Status describes the live runtime state of xray and sing-box.
type Status struct {
	XrayPID       int
	SingboxPID    int
	External      bool
	ActiveRemarks string
}

// Package-level hooks for clean unit testing without root/sudo.
var (
	geteuidFn     = os.Geteuid
	lookPathFn    = exec.LookPath
	pgrepFn       = defaultPgrep
	killPIDFn     = defaultKillPID
	startXrayFn   = StartXray
	stopXrayFn    = StopXray
	startSingFn   = StartSingbox
	stopSingFn    = StopSingbox
	ensureXrayFn  = func() (string, error) { return EnsureXray("") }
	ensureSingFn  = func() (string, error) { return EnsureSingbox("") }
	getStatusFn   = GetStatus
	getSettingsFn = GetSettings
	resolveIPsFn  = ResolveServerIPs
	pickClashFn   = paths.PickClashPort
	buildSingFn   = BuildSingboxConfig
	getActiveBPF  = db.GetActiveBypassProfile
)

// PortOpen reports whether a TCP port accepts connections within timeout.
func PortOpen(host string, port int, timeout time.Duration) bool {
	if host == "" {
		host = paths.LocalProxyHost
	}
	if port <= 0 {
		port = paths.LocalProxyPort
	}
	if timeout <= 0 {
		timeout = 300 * time.Millisecond
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), timeout)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func isZombie(pid int) bool {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	s := string(data)
	idx := strings.LastIndexByte(s, ')')
	if idx < 0 || idx+1 >= len(s) {
		return false
	}
	fields := strings.Fields(s[idx+1:])
	return len(fields) > 0 && fields[0] == "Z"
}

func readPID(pidFile, needle string) int {
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		_ = os.Remove(pidFile)
		return 0
	}
	if isZombie(pid) {
		_ = os.Remove(pidFile)
		return 0
	}
	cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err == nil && strings.Contains(string(cmdline), needle) {
		return pid
	}
	_ = os.Remove(pidFile)
	return 0
}

func cmdPrefixRoot() []string {
	if geteuidFn() == 0 {
		return nil
	}
	return []string{"sudo", "-n"}
}

func pgrepProc(pattern string) []int {
	myPID := os.Getpid()
	rx, rxErr := regexp.Compile(pattern)
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var pids []int
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid == myPID || pid <= 0 {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err != nil || len(raw) == 0 {
			continue
		}
		cmdline := strings.TrimSpace(string(bytes.ReplaceAll(raw, []byte{0}, []byte{' '})))
		if cmdline == "" {
			continue
		}
		matched := false
		if rxErr == nil {
			matched = rx.MatchString(cmdline)
		} else {
			matched = strings.Contains(cmdline, pattern)
		}
		if matched {
			pids = append(pids, pid)
		}
	}
	return pids
}

func defaultPgrep(pattern string) []int {
	cmd := exec.Command("pgrep", "-f", pattern)
	out, err := cmd.Output()
	if err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return pgrepProc(pattern)
		}
		return nil
	}
	myPID := os.Getpid()
	var pids []int
	for _, tok := range strings.Fields(string(out)) {
		pid, err := strconv.Atoi(tok)
		if err == nil && pid > 0 && pid != myPID {
			pids = append(pids, pid)
		}
	}
	return pids
}

// HasSudoAccess returns true if running as root or sudo has a cached ticket / NOPASSWD.
func HasSudoAccess() bool {
	if geteuidFn() == 0 {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sudo", "-n", "true")
	return cmd.Run() == nil
}

// ValidateSudoPasswordDetail validates a sudo password once via stdin without exhausting PAM retries.
func ValidateSudoPasswordDetail(password string) (bool, string) {
	if geteuidFn() == 0 {
		return true, ""
	}
	if _, err := lookPathFn("sudo"); err != nil {
		return false, sudoMissingMsg
	}
	cmd := exec.Command("sudo", "-S", "-v", "-p", sudoPrompt)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return false, sudoBadMsg
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		return false, sudoBadMsg
	}
	cmd.Stderr = stderrW
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stderrW.Close()
		_ = stderrR.Close()
		return false, sudoBadMsg
	}
	_ = stderrW.Close()
	stdinClosed := false
	closeStdin := func() {
		if !stdinClosed {
			stdinClosed = true
			_ = stdin.Close()
		}
	}
	defer closeStdin()

	// Write password once and keep stdin OPEN so sudo does not see EOF and retry PAM.
	_, _ = io.WriteString(stdin, password+"\n")

	type readResult struct {
		data []byte
		eof  bool
	}
	ch := make(chan readResult, 16)
	go func() {
		defer stderrR.Close()
		buf := make([]byte, 4096)
		for {
			n, err := stderrR.Read(buf)
			if n > 0 {
				cp := make([]byte, n)
				copy(cp, buf[:n])
				ch <- readResult{data: cp}
			}
			if err != nil {
				ch <- readResult{eof: true}
				return
			}
		}
	}()

	var stderrBuf bytes.Buffer
	killed := false
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()

	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()

	killAndWait := func() error {
		if err := cmd.Process.Kill(); err != nil {
			closeStdin()
		}
		select {
		case err := <-done:
			return err
		case <-time.After(2 * time.Second):
			closeStdin()
			return errors.New("sudo wait timeout")
		}
	}

	eof := false
	var waitErr error
	exited := false
loop:
	for !exited || !eof {
		select {
		case res := <-ch:
			if len(res.data) > 0 {
				stderrBuf.Write(res.data)
				if bytes.Count(stderrBuf.Bytes(), sudoMarker) >= 2 {
					killed = true
					waitErr = killAndWait()
					exited = true
					break loop
				}
			}
			if res.eof {
				eof = true
			}
		case waitErr = <-done:
			exited = true
			// Drain brief trailing stderr chunks.
			drain := time.NewTimer(100 * time.Millisecond)
			for !eof {
				select {
				case res := <-ch:
					if len(res.data) > 0 {
						stderrBuf.Write(res.data)
					}
					if res.eof {
						eof = true
					}
				case <-drain.C:
					eof = true
				}
			}
			drain.Stop()
		case <-timer.C:
			killed = true
			waitErr = killAndWait()
			exited = true
			break loop
		}
	}

	if !killed && waitErr == nil {
		return true, ""
	}
	text := strings.ToLower(stderrBuf.String())
	if strings.Contains(text, "locked") {
		return false, sudoLockedMsg
	}
	for _, phrase := range []string{"not in the sudoers", "may not run sudo", "is not allowed"} {
		if strings.Contains(text, phrase) {
			return false, sudoNotAllowedMsg
		}
	}
	return false, sudoBadMsg
}

// ValidateSudoPassword validates a sudo password and caches the sudo ticket.
func ValidateSudoPassword(password string) bool {
	ok, _ := ValidateSudoPasswordDetail(password)
	return ok
}

func defaultKillPID(pid int, useSudo bool) {
	if pid <= 0 {
		return
	}
	_, sudoErr := lookPathFn("sudo")
	canSudo := useSudo && geteuidFn() != 0 && sudoErr == nil

	err := syscall.Kill(pid, syscall.SIGTERM)
	if errors.Is(err, syscall.EPERM) && canSudo {
		_ = exec.Command("sudo", "-n", "kill", "-TERM", strconv.Itoa(pid)).Run()
	} else if errors.Is(err, syscall.ESRCH) {
		return
	}
	for i := 0; i < 25; i++ {
		if _, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); err != nil || isZombie(pid) {
			return
		}
		time.Sleep(80 * time.Millisecond)
	}
	err = syscall.Kill(pid, syscall.SIGKILL)
	if errors.Is(err, syscall.EPERM) && canSudo {
		_ = exec.Command("sudo", "-n", "kill", "-KILL", strconv.Itoa(pid)).Run()
	}
}

// GetStatus returns PIDs, external process detection, and active server remarks.
func GetStatus(dbPath string) Status {
	xp := readPID(paths.XrayPID(), "xray")
	sp := readPID(paths.SingboxPID(), "sing-box")
	ext := false
	for _, p := range pgrepFn(`xray run -c`) {
		if p != xp {
			ext = true
			break
		}
	}
	if !ext {
		for _, p := range pgrepFn(`sing-box run -c`) {
			if p != sp {
				ext = true
				break
			}
		}
	}
	rem, _ := db.GetKV("active_remarks", "", dbPath)
	return Status{
		XrayPID:       xp,
		SingboxPID:    sp,
		External:      ext,
		ActiveRemarks: rem,
	}
}

func stopExternal() {
	for _, pat := range []string{`sing-box run -c`, `xray run -c`} {
		for _, pid := range pgrepFn(pat) {
			killPIDFn(pid, true)
		}
	}
}

// StopXray terminates the managed xray process and removes its PID file.
func StopXray() {
	if xp := readPID(paths.XrayPID(), "xray"); xp > 0 {
		killPIDFn(xp, true)
	}
	_ = os.Remove(paths.XrayPID())
}

// StopSingbox terminates the managed sing-box process and removes its PID file.
func StopSingbox() {
	if sp := readPID(paths.SingboxPID(), "sing-box"); sp > 0 {
		killPIDFn(sp, true)
	}
	_ = os.Remove(paths.SingboxPID())
}

func lastNonEmptyLine(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(lines[i]); s != "" {
			return s
		}
	}
	return ""
}

func spawnXrayExistingCfg() (int, error) {
	xrayBin, err := ensureXrayFn()
	if err != nil {
		return 0, err
	}
	logFile, err := os.OpenFile(paths.XrayLog(), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	cmd := exec.Command(xrayBin, "run", "-c", paths.XrayCfg())
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return 0, err
	}
	_ = logFile.Close()

	var exited sync.Once
	var isDone bool
	var mu sync.Mutex
	go func() {
		_ = cmd.Wait()
		exited.Do(func() {
			mu.Lock()
			isDone = true
			mu.Unlock()
		})
	}()

	pid := cmd.Process.Pid
	_ = os.WriteFile(paths.XrayPID(), []byte(strconv.Itoa(pid)), 0o600)

	for i := 0; i < 30; i++ {
		mu.Lock()
		done := isDone
		mu.Unlock()
		if done {
			_ = os.Remove(paths.XrayPID())
			msg := lastNonEmptyLine(paths.XrayLog())
			if msg == "" {
				msg = "xray завершился с ошибкой"
			}
			return 0, errors.New(msg)
		}
		if PortOpen(paths.LocalProxyHost, paths.LocalProxyPort, 150*time.Millisecond) {
			return pid, nil
		}
		time.Sleep(80 * time.Millisecond)
	}
	killPIDFn(pid, false)
	_ = os.Remove(paths.XrayPID())
	return 0, fmt.Errorf("xray не открыл порт %s:%d", paths.LocalProxyHost, paths.LocalProxyPort)
}

// StartXray writes xray.json and launches xray.
func StartXray(server db.Server, settings *Settings, dbPath string, serverIPs []string) (int, error) {
	if err := paths.EnsureDirs(); err != nil {
		return 0, err
	}
	if _, err := ensureXrayFn(); err != nil {
		return 0, err
	}
	cfgS := DefaultSettings()
	if settings != nil {
		cfgS = *settings
	} else {
		cfgS = getSettingsFn(dbPath)
	}
	if _, err := BuildXrayConfig(server, paths.XrayCfg(), &cfgS, serverIPs); err != nil {
		return 0, err
	}
	return spawnXrayExistingCfg()
}

func getXrayServerInfo() (string, []string) {
	data, err := os.ReadFile(paths.XrayCfg())
	if err != nil {
		return "", nil
	}
	var xcfg map[string]any
	if err := json.Unmarshal(data, &xcfg); err != nil {
		return "", nil
	}
	host := ""
	if obs, ok := xcfg["outbounds"].([]any); ok {
		for _, raw := range obs {
			ob, ok := raw.(map[string]any)
			if !ok || ob["tag"] != "proxy" {
				continue
			}
			s, _ := ob["settings"].(map[string]any)
			if a, ok := s["address"].(string); ok && strings.TrimSpace(a) != "" {
				host = strings.TrimSpace(a)
				break
			}
			for _, key := range []string{"vnext", "servers"} {
				if arr, ok := s[key].([]any); ok && len(arr) > 0 {
					if first, ok := arr[0].(map[string]any); ok {
						if a, ok := first["address"].(string); ok && strings.TrimSpace(a) != "" {
							host = strings.TrimSpace(a)
							break
						}
					}
				}
			}
		}
	}
	var ips []string
	if host != "" {
		if dnsObj, ok := xcfg["dns"].(map[string]any); ok {
			if hostsObj, ok := dnsObj["hosts"].(map[string]any); ok {
				if arr, ok := hostsObj[host].([]any); ok {
					for _, x := range arr {
						if s, ok := x.(string); ok {
							ips = append(ips, s)
						}
					}
				}
			}
		}
	}
	return host, ips
}

func existingRouteExcludes() map[string]struct{} {
	out := make(map[string]struct{})
	data, err := os.ReadFile(paths.SingboxCfg())
	if err != nil {
		return out
	}
	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		return out
	}
	ibs, _ := cfg["inbounds"].([]any)
	for _, raw := range ibs {
		ib, ok := raw.(map[string]any)
		if !ok || ib["type"] != "tun" {
			continue
		}
		if arr, ok := ib["route_exclude_address"].([]any); ok {
			for _, x := range arr {
				if s, ok := x.(string); ok {
					out[s] = struct{}{}
				}
			}
		}
	}
	return out
}

func isSubset(need []string, have map[string]struct{}) bool {
	for _, x := range need {
		if _, ok := have[x]; !ok {
			return false
		}
	}
	return true
}

func getSubHosts(dbPath string) []string {
	if err := db.InitDB(dbPath); err != nil {
		return nil
	}
	con, err := db.Open(dbPath)
	if err != nil {
		return nil
	}
	defer con.Close()
	rows, err := con.Query("SELECT url FROM subscriptions")
	if err != nil {
		return nil
	}
	defer rows.Close()
	seen := make(map[string]struct{})
	var out []string
	for rows.Next() {
		var rawURL string
		if err := rows.Scan(&rawURL); err != nil {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(rawURL))
		if err != nil {
			continue
		}
		h := strings.TrimRight(strings.ToLower(strings.TrimSpace(u.Hostname())), ".")
		if h == "" {
			continue
		}
		if _, ok := seen[h]; ok {
			continue
		}
		seen[h] = struct{}{}
		out = append(out, h)
	}
	return out
}

// NeedsSingboxRestart reports whether switching to server requires restarting sing-box (sudo).
func NeedsSingboxRestart(server db.Server, dbPath string) bool {
	st := getStatusFn(dbPath)
	if st.XrayPID == 0 || st.SingboxPID == 0 || st.External {
		return true
	}
	ips := resolveIPsFn(strings.TrimSpace(server.Address))
	if len(ips) == 0 {
		return false
	}
	return !isSubset(ipsToCIDRs(ips), existingRouteExcludes())
}

// StartSingbox generates singbox_tun.json and launches sing-box detached via setsid -f.
func StartSingbox(bypassProfile *db.BypassProfile, dbPath string, settings *Settings, serverHost string, serverIPs []string) (int, error) {
	if geteuidFn() != 0 {
		if _, err := lookPathFn("sudo"); err != nil {
			return 0, errors.New("Команда sudo не найдена; запустите от root или установите sudo")
		}
	}
	if err := paths.EnsureDirs(); err != nil {
		return 0, err
	}
	sbBin, err := ensureSingFn()
	if err != nil {
		return 0, err
	}
	xrayBin, err := ensureXrayFn()
	if err != nil {
		return 0, err
	}
	profile := bypassProfile
	if profile == nil {
		profile, _ = getActiveBPF(dbPath)
	}
	cfgS := DefaultSettings()
	if settings != nil {
		cfgS = *settings
	} else {
		cfgS = getSettingsFn(dbPath)
	}
	cfgHost, cfgIPs := getXrayServerInfo()
	host := serverHost
	if host == "" {
		host = cfgHost
	}
	ips := serverIPs
	if len(ips) == 0 {
		if len(cfgIPs) > 0 {
			ips = cfgIPs
		} else {
			ips = resolveIPsFn(host)
		}
	}
	clashPort := pickClashFn(paths.LocalProxyHost, paths.LocalClashPorts)
	if _, err := buildSingFn(SingboxConfigOptions{
		OutPath:       paths.SingboxCfg(),
		XrayBinPath:   xrayBin,
		BypassProfile: profile,
		Settings:      &cfgS,
		ServerHost:    host,
		ServerIPs:     ips,
		SubHosts:      getSubHosts(dbPath),
		ClashPort:     clashPort,
	}); err != nil {
		return 0, err
	}

	args := append([]string{}, cmdPrefixRoot()...)
	if setsidBin, err := lookPathFn("setsid"); err == nil {
		args = append(args, setsidBin, "-f", sbBin, "run", "-c", paths.SingboxCfg(), "--disable-color")
	} else {
		args = append(args, sbBin, "run", "-c", paths.SingboxCfg(), "--disable-color")
	}
	logFile, err := os.OpenFile(paths.SingboxLog(), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return 0, err
	}
	_ = logFile.Close()

	var mu sync.Mutex
	exited := false
	exitCode := 0
	go func() {
		err := cmd.Wait()
		mu.Lock()
		exited = true
		if err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				exitCode = ee.ExitCode()
			} else {
				exitCode = 1
			}
		}
		mu.Unlock()
	}()

	cfgPattern := regexp.QuoteMeta(paths.SingboxCfg())
	deadline := time.Now().Add(2500 * time.Millisecond)
	sbPID := 0
	for time.Now().Before(deadline) {
		for _, pid := range pgrepFn(cfgPattern) {
			commBytes, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
			if err != nil {
				continue
			}
			if strings.TrimSpace(string(commBytes)) == "sing-box" && !isZombie(pid) {
				sbPID = pid
				break
			}
		}
		mu.Lock()
		done, rc := exited, exitCode
		mu.Unlock()
		if sbPID > 0 || (done && rc != 0) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if sbPID == 0 {
		killPIDFn(cmd.Process.Pid, true)
		_ = os.Remove(paths.SingboxPID())
		msg := lastNonEmptyLine(paths.SingboxLog())
		if msg == "" {
			msg = "sing-box не запустился"
		}
		return 0, errors.New(msg)
	}
	_ = os.WriteFile(paths.SingboxPID(), []byte(strconv.Itoa(sbPID)), 0o600)
	return sbPID, nil
}

// Connect starts/restarts xray (and sing-box when needed) for server.
func Connect(server db.Server, dbPath string) error {
	st := getStatusFn(dbPath)
	sameTun := st.XrayPID > 0 && st.SingboxPID > 0 && !st.External
	cfgS := getSettingsFn(dbPath)
	serverHost := strings.TrimSpace(server.Address)
	serverIPs := resolveIPsFn(serverHost)
	if sameTun && len(serverIPs) > 0 && !isSubset(ipsToCIDRs(serverIPs), existingRouteExcludes()) {
		sameTun = false
	}
	if st.External {
		stopExternal()
	}
	stopXrayFn()
	if _, err := startXrayFn(server, &cfgS, dbPath, serverIPs); err != nil {
		if sameTun {
			stopSingFn()
		}
		return err
	}
	if !sameTun {
		stopSingFn()
		if _, err := startSingFn(nil, dbPath, &cfgS, serverHost, serverIPs); err != nil {
			stopXrayFn()
			return err
		}
	}
	return db.SetKV("active_remarks", server.Remarks, dbPath)
}

// ApplySettings reloads xray/sing-box configs in place if a managed TUN session is active.
func ApplySettings(dbPath string) (bool, error) {
	st := getStatusFn(dbPath)
	if st.XrayPID == 0 || st.SingboxPID == 0 || st.External {
		return false, nil
	}
	cfgS := getSettingsFn(dbPath)
	if data, err := os.ReadFile(paths.XrayCfg()); err == nil {
		var xcfg map[string]any
		if json.Unmarshal(data, &xcfg) == nil {
			logObj, _ := xcfg["log"].(map[string]any)
			if logObj == nil {
				logObj = map[string]any{}
				xcfg["log"] = logObj
			}
			ll := cfgS.LogLevel
			if ll == "" {
				ll = "warning"
			}
			logObj["loglevel"] = ll
			if obs, ok := xcfg["outbounds"].([]any); ok {
				for _, raw := range obs {
					ob, ok := raw.(map[string]any)
					if !ok || ob["tag"] != "direct" {
						continue
					}
					if cfgS.IPv6Mode == "ipv4_only" {
						ob["settings"] = map[string]any{"domainStrategy": "UseIPv4"}
					} else {
						delete(ob, "settings")
					}
				}
			}
			if err := writeJSONFile(paths.XrayCfg(), xcfg); err != nil {
				return false, err
			}
			stopXrayFn()
			if _, err := spawnXrayExistingCfg(); err != nil {
				stopSingFn()
				return false, err
			}
		}
	}
	stopSingFn()
	if _, err := startSingFn(nil, dbPath, &cfgS, "", nil); err != nil {
		stopXrayFn()
		return false, err
	}
	return true, nil
}

// ApplyBypass restarts sing-box to apply updated bypass profiles/exceptions.
func ApplyBypass(dbPath string) (bool, error) {
	st := getStatusFn(dbPath)
	if st.XrayPID == 0 || st.SingboxPID == 0 || st.External {
		return false, nil
	}
	stopSingFn()
	if _, err := startSingFn(nil, dbPath, nil, "", nil); err != nil {
		stopXrayFn()
		return false, err
	}
	return true, nil
}

// Disconnect stops both sing-box and xray.
func Disconnect() {
	stopSingFn()
	stopXrayFn()
}
