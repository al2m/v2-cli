package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/al2m/v2-cli/internal/paths"
)

// VersionJSONURL is the default release manifest URL for self-updates.
const VersionJSONURL = "https://raw.githubusercontent.com/al2m/v2-cli/main/version.json"

// AppUpdateInfo describes an available verified self-update.
type AppUpdateInfo struct {
	Current string
	Latest  string
	URL     string
	SHA256  string
}

// IsProdBuild returns true for release/frozen production binaries.
func IsProdBuild() bool { return paths.IsProdBuild() }

// GetAppVersion returns the current v2c semantic version string.
func GetAppVersion() string { return paths.AppVersion }

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < 64; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// CheckAppUpdate fetches version.json and returns an AppUpdateInfo if a newer verified release exists.
func CheckAppUpdate(manifestURL, currentVersion string) (*AppUpdateInfo, error) {
	resolved := strings.TrimSpace(manifestURL)
	if manifestURL == "" {
		if env := strings.TrimSpace(os.Getenv("V2C_VERSION_URL")); env != "" {
			resolved = env
		} else {
			resolved = VersionJSONURL
		}
	}
	if resolved == "" {
		return nil, nil
	}
	raw, err := httpGetFn(resolved, 10*time.Second)
	if err != nil {
		return nil, err
	}
	var meta map[string]any
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil, err
	}
	remoteVer, _ := meta["version"].(string)
	remoteVer = strings.TrimLeft(strings.TrimSpace(remoteVer), "vV")
	curVer := currentVersion
	if curVer == "" {
		curVer = GetAppVersion()
	}
	curVer = strings.TrimLeft(strings.TrimSpace(curVer), "vV")
	if remoteVer == "" || ParseSemver(remoteVer).cmp(ParseSemver(curVer)) <= 0 {
		return nil, nil
	}
	arch, err := normArchFn("")
	if err != nil {
		return nil, err
	}
	assetRaw, ok := meta[runtime.GOOS+"_"+arch].(map[string]any)
	if !ok {
		return nil, nil
	}
	assetURL, _ := assetRaw["url"].(string)
	assetURL = strings.TrimSpace(assetURL)
	sha, _ := assetRaw["sha256"].(string)
	sha = strings.ToLower(strings.TrimSpace(sha))
	if !strings.HasPrefix(assetURL, "https://") && !strings.HasPrefix(assetURL, "http://") {
		return nil, nil
	}
	if !isHex64(sha) {
		return nil, nil
	}
	return &AppUpdateInfo{
		Current: curVer,
		Latest:  remoteVer,
		URL:     assetURL,
		SHA256:  sha,
	}, nil
}

func validateBinaryForOS(goos string, data []byte) error {
	switch goos {
	case "linux":
		if !bytes.HasPrefix(data, []byte{0x7f, 'E', 'L', 'F'}) {
			return errors.New("Скачанный файл не является ELF-бинарником")
		}
		return nil
	case "darwin":
		if len(data) >= 4 {
			switch binary.BigEndian.Uint32(data[:4]) {
			case 0xfeedface, 0xfeedfacf, 0xcefaedfe, 0xcffaedfe, 0xcafebabe, 0xbebafeca:
				return nil
			}
		}
		return errors.New("Скачанный файл не является Mach-O-бинарником")
	case "windows":
		if !bytes.HasPrefix(data, []byte{'M', 'Z'}) {
			return errors.New("Скачанный файл не является PE-бинарником")
		}
		return nil
	default:
		return fmt.Errorf("Неподдерживаемая ОС для проверки бинарника: %s", goos)
	}
}

// DownloadAndInstallUpdate downloads, verifies SHA-256 & executable magic, and atomically replaces the binary.
func DownloadAndInstallUpdate(info AppUpdateInfo, targetPath string) (string, error) {
	target := targetPath
	if target == "" {
		target = paths.SelfBinaryPath()
	}
	if resolved, err := filepath.EvalSymlinks(target); err == nil {
		target = resolved
	}
	if abs, err := filepath.Abs(target); err == nil {
		target = abs
	}
	data, err := httpGetFn(info.URL, 120*time.Second)
	if err != nil {
		return "", err
	}
	expected := strings.ToLower(strings.TrimSpace(info.SHA256))
	sum := sha256.Sum256(data)
	actual := hex.EncodeToString(sum[:])
	if expected == "" || actual != expected {
		return "", errors.New("Контрольная сумма SHA-256 не совпала")
	}
	if err := validateAppBinary(data); err != nil {
		return "", err
	}
	return atomicWriteExec(target, data)
}
