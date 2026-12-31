// Package paths resolves XDG directories, binary locations, and runtime constants for v2c.
package paths

import (
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// AppVersion is the current v2c version string (matches version.json).
const AppVersion = "1.0.5"

// BuildProd is overridden to "1" at link time via -ldflags for production binaries.
var BuildProd = "0"

const (
	LocalProxyHost         = "127.0.0.1"
	LocalProxyPort         = 10808
	LocalMetricsPort       = 10812
	LocalClashPort         = 9090
	LocalClashFallbackPort = 9091
	TunIface               = "singbox_tun"
	TunAddr                = "172.18.0.1/30"
)

// LocalClashPorts is the default priority list of Clash API ports.
var LocalClashPorts = []int{LocalClashPort, LocalClashFallbackPort}

// Override vars allow tests to redirect paths cleanly without mutating global env.
var (
	overrideProjectDir string
	overrideDataDir    string
	overrideSingboxCfg string
)

func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return h
	}
	return os.Getenv("HOME")
}

func xdgDir(envKey, fallbackRel string) string {
	base := strings.TrimSpace(os.Getenv(envKey))
	if base == "" {
		base = filepath.Join(homeDir(), fallbackRel)
	}
	return filepath.Join(base, "v2c")
}

// ConfigDir returns $XDG_CONFIG_HOME/v2c (default ~/.config/v2c).
func ConfigDir() string { return xdgDir("XDG_CONFIG_HOME", ".config") }

// StateDir returns $XDG_STATE_HOME/v2c (default ~/.local/state/v2c).
func StateDir() string { return xdgDir("XDG_STATE_HOME", filepath.Join(".local", "state")) }

// DataDir returns $XDG_DATA_HOME/v2c (default ~/.local/share/v2c).
func DataDir() string {
	if overrideDataDir != "" {
		return overrideDataDir
	}
	return xdgDir("XDG_DATA_HOME", filepath.Join(".local", "share"))
}

// IsProdBuild returns true for release/frozen production binaries.
func IsProdBuild() bool {
	if os.Getenv("V2C_FORCE_PROD") == "1" {
		return true
	}
	if os.Getenv("V2C_FORCE_DEV") == "1" {
		return false
	}
	return BuildProd == "1"
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

func dirExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && info.IsDir()
}

func findRepoRoot(start string) string {
	cur := start
	for cur != "" {
		if fileExists(filepath.Join(cur, "go.mod")) || fileExists(filepath.Join(cur, "pyproject.toml")) {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return ""
}

// ProjectDir returns the repository root directory in dev runs.
func ProjectDir() string {
	if overrideProjectDir != "" {
		return overrideProjectDir
	}
	if exe, err := os.Executable(); err == nil {
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		if root := findRepoRoot(filepath.Dir(exe)); root != "" {
			return root
		}
	}
	if wd, err := os.Getwd(); err == nil {
		if root := findRepoRoot(wd); root != "" {
			return root
		}
		return wd
	}
	return "."
}

// BinDir returns persistent bin dir (DataDir/bin in prod, ProjectDir/bin in dev).
func BinDir() string {
	if IsProdBuild() {
		return filepath.Join(DataDir(), "bin")
	}
	return filepath.Join(ProjectDir(), "bin")
}

// SelfBinaryPath returns the real on-disk executable path.
func SelfBinaryPath() string {
	exe, err := os.Executable()
	if err != nil {
		if len(os.Args) > 0 && os.Args[0] != "" {
			if p, err := exec.LookPath(os.Args[0]); err == nil {
				if abs, err := filepath.Abs(p); err == nil {
					return abs
				}
				return p
			}
			if abs, err := filepath.Abs(os.Args[0]); err == nil {
				return abs
			}
		}
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved
	}
	if abs, err := filepath.Abs(exe); err == nil {
		return abs
	}
	return exe
}

// DBFile returns the SQLite database path.
func DBFile() string { return filepath.Join(StateDir(), "v2c.db") }

// LockFile returns the TUI flock file path.
func LockFile() string { return filepath.Join(StateDir(), "v2c.lock") }

// XrayCfg returns the generated xray config path.
func XrayCfg() string { return filepath.Join(StateDir(), "xray.json") }

// SingboxCfg returns the generated sing-box config path.
func SingboxCfg() string {
	if overrideSingboxCfg != "" {
		return overrideSingboxCfg
	}
	return filepath.Join(StateDir(), "singbox_tun.json")
}

// XrayPID returns the xray PID file path.
func XrayPID() string { return filepath.Join(StateDir(), "xray.pid") }

// SingboxPID returns the sing-box PID file path.
func SingboxPID() string { return filepath.Join(StateDir(), "singbox.pid") }

// XrayLog returns the xray log file path.
func XrayLog() string { return filepath.Join(StateDir(), "xray.log") }

// SingboxLog returns the sing-box log file path.
func SingboxLog() string { return filepath.Join(StateDir(), "singbox.log") }

// PickClashPort returns the first free TCP port from ports on host, or ports[0] (or LocalClashPort) as fallback.
func PickClashPort(host string, ports []int) int {
	if host == "" {
		host = LocalProxyHost
	}
	if len(ports) == 0 {
		ports = LocalClashPorts
	}
	for _, port := range ports {
		addr := net.JoinHostPort(host, strconv.Itoa(port))
		ln, err := net.Listen("tcp", addr)
		if err == nil {
			_ = ln.Close()
			return port
		}
	}
	return ports[0]
}

// GetActiveClashPort reads the Clash API port from SingboxCfg(), falling back to LocalClashPort.
func GetActiveClashPort() int {
	data, err := os.ReadFile(SingboxCfg())
	if err != nil {
		return LocalClashPort
	}
	var cfg struct {
		Experimental struct {
			ClashAPI struct {
				ExternalController string `json:"external_controller"`
			} `json:"clash_api"`
		} `json:"experimental"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return LocalClashPort
	}
	ctrl := strings.TrimSpace(cfg.Experimental.ClashAPI.ExternalController)
	if ctrl == "" {
		return LocalClashPort
	}
	idx := strings.LastIndex(ctrl, ":")
	if idx < 0 {
		return LocalClashPort
	}
	port, err := strconv.Atoi(ctrl[idx+1:])
	if err != nil || port < 1 || port > 65535 {
		return LocalClashPort
	}
	return port
}

// EnsureDirs creates ConfigDir, StateDir, and DataDir (chmod 0700 for ConfigDir and StateDir).
func EnsureDirs() error {
	for _, d := range []string{ConfigDir(), StateDir(), DataDir()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	for _, d := range []string{ConfigDir(), StateDir()} {
		_ = os.Chmod(d, 0o700)
	}
	return nil
}

// FindBin searches for a core binary using dev/prod priority:
// dev: ProjectDir/bin > DataDir/bin > PATH; prod: DataDir/bin > PATH.
func FindBin(name string) string {
	if !IsProdBuild() {
		local := filepath.Join(ProjectDir(), "bin", name)
		if fileExists(local) {
			return local
		}
	}
	dataBin := filepath.Join(DataDir(), "bin", name)
	if fileExists(dataBin) {
		return dataBin
	}
	if found, err := exec.LookPath(name); err == nil {
		return found
	}
	return ""
}

// FindXrayBin locates the xray executable.
func FindXrayBin() string { return FindBin("xray") }

// FindSingboxBin locates the sing-box executable.
func FindSingboxBin() string { return FindBin("sing-box") }
