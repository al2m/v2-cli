//go:build windows

package paths

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	// ExeSuffix is ".exe" on Windows.
	ExeSuffix = ".exe"
	// TunIface is the TUN interface name on Windows.
	TunIface = "singbox_tun"
)

func winAppDataDir() string {
	if base, err := os.UserConfigDir(); err == nil && strings.TrimSpace(base) != "" {
		return filepath.Join(base, "v2c")
	}
	if base := strings.TrimSpace(os.Getenv("APPDATA")); base != "" {
		return filepath.Join(base, "v2c")
	}
	return filepath.Join(homeDir(), "AppData", "Roaming", "v2c")
}

func winLocalAppDataDir() string {
	if base := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); base != "" {
		return filepath.Join(base, "v2c")
	}
	if base, err := os.UserConfigDir(); err == nil && strings.TrimSpace(base) != "" {
		return filepath.Join(base, "v2c")
	}
	return filepath.Join(homeDir(), "AppData", "Local", "v2c")
}

// ConfigDir returns %APPDATA%\v2c.
func ConfigDir() string { return winAppDataDir() }

// StateDir returns %LOCALAPPDATA%\v2c.
func StateDir() string { return winLocalAppDataDir() }

// DataDir returns %LOCALAPPDATA%\v2c.
func DataDir() string {
	if overrideDataDir != "" {
		return overrideDataDir
	}
	return winLocalAppDataDir()
}

// EnsureDirs creates ConfigDir, StateDir, and DataDir.
func EnsureDirs() error {
	for _, d := range []string{ConfigDir(), StateDir(), DataDir()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	return nil
}
