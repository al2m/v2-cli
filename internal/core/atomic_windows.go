//go:build windows

package core

import (
	"os"
	"path/filepath"
)

func atomicWriteExec(dest string, content []byte) (string, error) {
	dir := filepath.Dir(dest)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".v2c-tmp-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}

	oldPath := dest + ".old"
	_, statErr := os.Stat(dest)
	hadExisting := statErr == nil
	if hadExisting {
		_ = os.Remove(oldPath)
		if err := os.Rename(dest, oldPath); err != nil {
			return "", err
		}
	}
	if err := os.Rename(tmpPath, dest); err != nil {
		if hadExisting {
			_ = os.Rename(oldPath, dest)
		}
		return "", err
	}
	cleanup = false
	return dest, nil
}

// CleanupOldBinary removes leftover .old binaries after a Windows self-update.
func CleanupOldBinary(path string) {
	if path == "" {
		return
	}
	_ = os.Remove(path + ".old")
}
