//go:build darwin

package paths

import (
	"os"
	"path/filepath"
	"strings"
)

const (
	// ExeSuffix is empty on macOS.
	ExeSuffix = ""
	// TunIface is empty on macOS so sing-box auto-assigns a utunN interface.
	TunIface = ""
)

func darwinAppSupportDir() string {
	if base, err := os.UserConfigDir(); err == nil && strings.TrimSpace(base) != "" {
		return filepath.Join(base, "v2c")
	}
	return filepath.Join(homeDir(), "Library", "Application Support", "v2c")
}

// ConfigDir returns ~/Library/Application Support/v2c.
func ConfigDir() string { return darwinAppSupportDir() }

// StateDir returns ~/Library/Application Support/v2c/state.
func StateDir() string { return filepath.Join(darwinAppSupportDir(), "state") }

// DataDir returns ~/Library/Application Support/v2c.
func DataDir() string {
	if overrideDataDir != "" {
		return overrideDataDir
	}
	return darwinAppSupportDir()
}

// EnsureDirs creates ConfigDir, StateDir, and DataDir (chmod 0700 for ConfigDir and StateDir).
func EnsureDirs() error {
	for _, d := range []string{ConfigDir(), DataDir(), StateDir()} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	for _, d := range []string{ConfigDir(), StateDir()} {
		_ = os.Chmod(d, 0o700)
	}
	return nil
}
