//go:build linux

package paths

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	// ExeSuffix is empty on Linux.
	ExeSuffix = ""
	// TunIface is the TUN interface name on Linux.
	TunIface = "singbox_tun"
)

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
