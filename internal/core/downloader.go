package core

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/al2m/v2-cli/internal/paths"
)

const (
	XrayRepo          = "XTLS/Xray-core"
	SingboxRepo       = "SagerNet/sing-box"
	XrayReleaseAPI    = "https://api.github.com/repos/" + XrayRepo + "/releases/latest"
	SingboxReleaseAPI = "https://api.github.com/repos/" + SingboxRepo + "/releases/latest"
)

// Semver represents a major.minor.patch version tuple.
type Semver [3]int

// Min core versions required for generated configs.
var (
	MinSingboxVersion = Semver{1, 12, 0}
	MinXrayVersion    = Semver{26, 0, 0}
)

var (
	coreRepos = map[string]string{
		"xray":     XrayRepo,
		"sing-box": SingboxRepo,
	}
	minCoreVersions = map[string]Semver{
		"xray":     MinXrayVersion,
		"sing-box": MinSingboxVersion,
	}
	tagRe      = regexp.MustCompile(`/releases/tag/([^/?#]+)`)
	semverRe   = regexp.MustCompile(`(\d+)\.(\d+)(?:\.(\d+))?`)
	binVerRe   = regexp.MustCompile(`(?i)(?:Xray|sing-box\s+version)\s+v?(\d+\.\d+(?:\.\d+)?)`)
	binVerFbRe = regexp.MustCompile(`\bv?(\d+\.\d+(?:\.\d+)?)\b`)
)

// Asset represents a GitHub Release asset.
type Asset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// CoreUpdateInfo describes installed vs latest core binary versions.
type CoreUpdateInfo struct {
	Installed string
	Latest    string
	HasUpdate bool
}

// Package-level hooks for unit testing.
var (
	httpGetFn          = defaultHTTPGet
	resolveLatestTagFn = defaultResolveLatestTag
	normArchFn         = defaultNormArch
	findXrayBinFn      = paths.FindXrayBin
	findSingboxBinFn   = paths.FindSingboxBin
	getBinVerFn        = defaultGetBinaryVersion
	getInstalledVerFn  = defaultGetInstalledVersion
)

func proxyAvailable() bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort(paths.LocalProxyHost, strconv.Itoa(paths.LocalProxyPort)), 250*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func makeHTTPClient(timeout time.Duration, viaProxy bool) *http.Client {
	tr := &http.Transport{Proxy: nil, DisableKeepAlives: true}
	if viaProxy {
		pu, _ := url.Parse(fmt.Sprintf("http://%s:%d", paths.LocalProxyHost, paths.LocalProxyPort))
		tr.Proxy = http.ProxyURL(pu)
	}
	return &http.Client{Transport: tr, Timeout: timeout}
}

func defaultHTTPGet(rawURL string, timeout time.Duration) ([]byte, error) {
	fetch := func(viaProxy bool) ([]byte, error) {
		req, err := http.NewRequest(http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "v2c/"+paths.AppVersion)
		resp, err := makeHTTPClient(timeout, viaProxy).Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode >= 400 {
			return nil, fmt.Errorf("HTTP %d %s", resp.StatusCode, resp.Status)
		}
		return io.ReadAll(resp.Body)
	}
	data, err := fetch(false)
	if err == nil {
		return data, nil
	}
	if proxyAvailable() {
		return fetch(true)
	}
	return nil, err
}

func defaultNormArch(arch string) (string, error) {
	m := strings.ToLower(strings.TrimSpace(arch))
	if m == "" {
		m = strings.ToLower(runtime.GOARCH)
	}
	switch m {
	case "x86_64", "amd64":
		return "amd64", nil
	case "aarch64", "arm64":
		return "arm64", nil
	default:
		return "", fmt.Errorf("Неподдерживаемая архитектура: %s", m)
	}
}

func normOS(goos string) string {
	o := strings.ToLower(strings.TrimSpace(goos))
	if o == "" {
		return runtime.GOOS
	}
	return o
}

func xrayAssetFileName(goos, arch string) (string, error) {
	o := normOS(goos)
	switch o {
	case "linux":
		if arch == "arm64" {
			return "Xray-linux-arm64-v8a.zip", nil
		}
		return "Xray-linux-64.zip", nil
	case "darwin":
		if arch == "arm64" {
			return "Xray-macos-arm64-v8a.zip", nil
		}
		return "Xray-macos-64.zip", nil
	case "windows":
		if arch == "arm64" {
			return "Xray-windows-arm64-v8a.zip", nil
		}
		return "Xray-windows-64.zip", nil
	default:
		return "", fmt.Errorf("Неподдерживаемая ОС: %s", o)
	}
}

func singboxAssetSuffix(goos, arch string) (string, error) {
	o := normOS(goos)
	switch o {
	case "linux":
		return fmt.Sprintf("-linux-%s.tar.gz", arch), nil
	case "darwin":
		return fmt.Sprintf("-darwin-%s.tar.gz", arch), nil
	case "windows":
		return fmt.Sprintf("-windows-%s.zip", arch), nil
	default:
		return "", fmt.Errorf("Неподдерживаемая ОС: %s", o)
	}
}

// PickXrayAssetForOS selects the Xray release zip matching goos and arch.
func PickXrayAssetForOS(assets []Asset, goos, arch string) (Asset, error) {
	a, err := normArchFn(arch)
	if err != nil {
		return Asset{}, err
	}
	target, err := xrayAssetFileName(goos, a)
	if err != nil {
		return Asset{}, err
	}
	for _, asset := range assets {
		if asset.Name == target {
			return asset, nil
		}
	}
	return Asset{}, fmt.Errorf("Ассет %s не найден в релизе Xray-core", target)
}

// PickXrayAsset selects the Xray release zip matching runtime.GOOS and arch.
func PickXrayAsset(assets []Asset, arch string) (Asset, error) {
	return PickXrayAssetForOS(assets, runtime.GOOS, arch)
}

// PickSingboxAssetForOS selects the sing-box release asset matching goos and arch (excluding glibc on Linux).
func PickSingboxAssetForOS(assets []Asset, goos, arch string) (Asset, error) {
	a, err := normArchFn(arch)
	if err != nil {
		return Asset{}, err
	}
	suffix, err := singboxAssetSuffix(goos, a)
	if err != nil {
		return Asset{}, err
	}
	for _, asset := range assets {
		if strings.HasPrefix(asset.Name, "sing-box-") && strings.HasSuffix(asset.Name, suffix) && !strings.Contains(asset.Name, "glibc") {
			return asset, nil
		}
	}
	return Asset{}, fmt.Errorf("Ассет sing-box *%s не найден в релизе", suffix)
}

// PickSingboxAsset selects the sing-box release asset matching runtime.GOOS and arch.
func PickSingboxAsset(assets []Asset, arch string) (Asset, error) {
	return PickSingboxAssetForOS(assets, runtime.GOOS, arch)
}

func isDirWritable(p string) bool {
	check := p
	for {
		if st, err := os.Stat(check); err == nil {
			if !st.IsDir() {
				return false
			}
			tmp, err := os.CreateTemp(check, ".v2c-write-test-*")
			if err != nil {
				return false
			}
			name := tmp.Name()
			_ = tmp.Close()
			_ = os.Remove(name)
			return true
		}
		parent := filepath.Dir(check)
		if parent == check {
			return false
		}
		check = parent
	}
}

func resolveDestDir(binDir string) string {
	if binDir == "" && paths.IsProdBuild() {
		dest := filepath.Join(paths.DataDir(), "bin")
		_ = os.MkdirAll(dest, 0o755)
		return dest
	}
	primary := binDir
	if primary == "" {
		primary = paths.BinDir()
	}
	if isDirWritable(primary) {
		return primary
	}
	return filepath.Join(paths.DataDir(), "bin")
}

func archiveBaseName(name string) string {
	return path.Base(strings.ReplaceAll(name, "\\", "/"))
}

func extractBinaryFromZip(data []byte, dest string, match func(base string) bool, notFoundMsg string) (string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", err
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || !match(archiveBaseName(f.Name)) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		content, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			return "", err
		}
		return atomicWriteExec(dest, content)
	}
	return "", errors.New(notFoundMsg)
}

func extractBinaryFromTarGz(data []byte, dest string, match func(base string) bool, notFoundMsg string) (string, error) {
	gr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	defer gr.Close()
	tr := tar.NewReader(gr)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		if hdr.Typeflag == tar.TypeReg && match(archiveBaseName(hdr.Name)) {
			content, err := io.ReadAll(tr)
			if err != nil {
				return "", err
			}
			return atomicWriteExec(dest, content)
		}
	}
	return "", errors.New(notFoundMsg)
}

func isXrayBinaryName(base string) bool {
	return strings.EqualFold(base, "xray") || strings.EqualFold(base, "xray.exe")
}

func isSingboxBinaryName(base string) bool {
	return strings.EqualFold(base, "sing-box") || strings.EqualFold(base, "sing-box.exe")
}

func extractXray(data []byte, dest string) (string, error) {
	return extractBinaryFromZip(data, dest, isXrayBinaryName, "Бинарник xray не найден в архиве")
}

func extractSingbox(data []byte, dest string) (string, error) {
	if bytes.HasPrefix(data, []byte{'P', 'K', 0x03, 0x04}) {
		return extractBinaryFromZip(data, dest, isSingboxBinaryName, "Бинарник sing-box не найден в архиве")
	}
	if bytes.HasPrefix(data, []byte{0x1f, 0x8b}) {
		return extractBinaryFromTarGz(data, dest, isSingboxBinaryName, "Бинарник sing-box не найден в архиве")
	}
	return "", errors.New("Неизвестный формат архива sing-box")
}

func fmtMinVersion(v Semver) string {
	if v[2] == 0 {
		return fmt.Sprintf("%d.%d", v[0], v[1])
	}
	return fmt.Sprintf("%d.%d.%d", v[0], v[1], v[2])
}

// ParseSemver extracts a (major, minor, patch) tuple from a version string.
func ParseSemver(ver string) Semver {
	m := semverRe.FindStringSubmatch(ver)
	if len(m) < 3 {
		return Semver{}
	}
	maj, _ := strconv.Atoi(m[1])
	min, _ := strconv.Atoi(m[2])
	pat := 0
	if len(m) >= 4 && m[3] != "" {
		pat, _ = strconv.Atoi(m[3])
	}
	return Semver{maj, min, pat}
}

func (a Semver) cmp(b Semver) int {
	for i := 0; i < 3; i++ {
		if a[i] < b[i] {
			return -1
		}
		if a[i] > b[i] {
			return 1
		}
	}
	return 0
}

func defaultResolveLatestTag(repo string, timeout time.Duration) (string, error) {
	u := fmt.Sprintf("https://github.com/%s/releases/latest", repo)
	fetch := func(viaProxy bool) (string, error) {
		req, err := http.NewRequest(http.MethodHead, u, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", "v2c/"+paths.AppVersion)
		resp, err := makeHTTPClient(timeout, viaProxy).Do(req)
		if err != nil {
			return "", err
		}
		_ = resp.Body.Close()
		return resp.Request.URL.String(), nil
	}
	finalURL, err := fetch(false)
	if err != nil {
		if !proxyAvailable() {
			return "", err
		}
		finalURL, err = fetch(true)
		if err != nil {
			return "", err
		}
	}
	m := tagRe.FindStringSubmatch(finalURL)
	if len(m) < 2 {
		return "", fmt.Errorf("Не удалось определить тег релиза из URL: %s", finalURL)
	}
	tag := strings.TrimSpace(m[1])
	if !strings.HasPrefix(tag, "v") {
		tag = "v" + tag
	}
	return tag, nil
}

func directReleaseURLForOS(core, tag, goos, arch string) (string, error) {
	a, err := normArchFn(arch)
	if err != nil {
		return "", err
	}
	ver := strings.TrimLeft(tag, "vV")
	switch core {
	case "xray":
		fname, err := xrayAssetFileName(goos, a)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", XrayRepo, tag, fname), nil
	case "sing-box":
		suffix, err := singboxAssetSuffix(goos, a)
		if err != nil {
			return "", err
		}
		fname := "sing-box-" + ver + suffix
		return fmt.Sprintf("https://github.com/%s/releases/download/%s/%s", SingboxRepo, tag, fname), nil
	default:
		return "", fmt.Errorf("Unknown core: %s", core)
	}
}

func directReleaseURL(core, tag, arch string) (string, error) {
	return directReleaseURLForOS(core, tag, runtime.GOOS, arch)
}

func defaultGetBinaryVersion(binPath string) string {
	if binPath == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binPath, "version")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return ""
	}
	text := string(out)
	if m := binVerRe.FindStringSubmatch(text); len(m) >= 2 {
		return "v" + m[1]
	}
	if m := binVerFbRe.FindStringSubmatch(text); len(m) >= 2 {
		return "v" + m[1]
	}
	return ""
}

// GetBinaryVersion runs "<bin> version" and returns normalized "vX.Y.Z" or "".
func GetBinaryVersion(binPath string) string { return getBinVerFn(binPath) }

// IsCoreCompatible reports whether binPath satisfies the minimum version for core.
func IsCoreCompatible(coreName, binPath string) (bool, error) {
	minVer, ok := minCoreVersions[coreName]
	if !ok {
		return false, fmt.Errorf("Unknown core: %s", coreName)
	}
	ver := getBinVerFn(binPath)
	if ver == "" {
		return false, nil
	}
	return ParseSemver(ver).cmp(minVer) >= 0, nil
}

func defaultGetInstalledVersion(coreName string) string {
	var binPath string
	if coreName == "xray" {
		binPath = findXrayBinFn()
	} else {
		binPath = findSingboxBinFn()
	}
	if binPath == "" {
		return "не установлен"
	}
	if v := getBinVerFn(binPath); v != "" {
		return v
	}
	return "не установлен"
}

// GetInstalledVersion returns the installed version string or "не установлен".
func GetInstalledVersion(coreName string) string { return getInstalledVerFn(coreName) }

func coreDestPath(coreName, binDir string) string {
	binName := paths.SingboxBinName()
	if coreName == "xray" {
		binName = paths.XrayBinName()
	}
	return filepath.Join(resolveDestDir(binDir), binName)
}

func extractCore(coreName string, raw []byte, dest string) (string, error) {
	if coreName == "xray" {
		return extractXray(raw, dest)
	}
	return extractSingbox(raw, dest)
}

func ensureCore(coreName, binDir string) (string, error) {
	minVer, ok := minCoreVersions[coreName]
	if !ok {
		return "", fmt.Errorf("Unknown core: %s", coreName)
	}
	existing := findSingboxBinFn()
	if coreName == "xray" {
		existing = findXrayBinFn()
	}
	oldVer := ""
	if existing != "" {
		compat, err := IsCoreCompatible(coreName, existing)
		if err != nil {
			return "", err
		}
		if compat {
			return existing, nil
		}
		oldVer = getBinVerFn(existing)
	}

	downloadViaRedirect := func() (string, error) {
		tag, err := resolveLatestTagFn(coreRepos[coreName], 15*time.Second)
		if err != nil {
			return "", err
		}
		dlURL, err := directReleaseURL(coreName, tag, "")
		if err != nil {
			return "", err
		}
		raw, err := httpGetFn(dlURL, 120*time.Second)
		if err != nil {
			return "", err
		}
		dest := coreDestPath(coreName, binDir)
		return extractCore(coreName, raw, dest)
	}

	downloadViaAPI := func() (string, error) {
		apiURL := SingboxReleaseAPI
		if coreName == "xray" {
			apiURL = XrayReleaseAPI
		}
		metaBytes, err := httpGetFn(apiURL, 15*time.Second)
		if err != nil {
			return "", err
		}
		var meta struct {
			Assets []Asset `json:"assets"`
		}
		if err := json.Unmarshal(metaBytes, &meta); err != nil {
			return "", err
		}
		var asset Asset
		if coreName == "xray" {
			asset, err = PickXrayAsset(meta.Assets, "")
		} else {
			asset, err = PickSingboxAsset(meta.Assets, "")
		}
		if err != nil {
			return "", err
		}
		raw, err := httpGetFn(asset.BrowserDownloadURL, 120*time.Second)
		if err != nil {
			return "", err
		}
		dest := coreDestPath(coreName, binDir)
		return extractCore(coreName, raw, dest)
	}

	out, err := downloadViaRedirect()
	if err == nil {
		return out, nil
	}
	out, err = downloadViaAPI()
	if err == nil {
		return out, nil
	}
	if existing != "" {
		foundStr := oldVer
		if foundStr == "" {
			foundStr = "неизвестная версия"
		}
		return "", fmt.Errorf(
			"Найден несовместимый %s (%s), требуется %s >= %s, но не удалось скачать обновление: %w",
			coreName, foundStr, coreName, fmtMinVersion(minVer), err,
		)
	}
	return "", err
}

// EnsureXray returns a compatible xray binary path, downloading if needed.
func EnsureXray(binDir string) (string, error) { return ensureCore("xray", binDir) }

// EnsureSingbox returns a compatible sing-box binary path, downloading if needed.
func EnsureSingbox(binDir string) (string, error) { return ensureCore("sing-box", binDir) }

// CheckCoreUpdate queries GitHub Releases for the latest version and compares with installed.
func CheckCoreUpdate(coreName string) (CoreUpdateInfo, error) {
	repo, ok := coreRepos[coreName]
	if !ok {
		return CoreUpdateInfo{}, fmt.Errorf("Unknown core: %s", coreName)
	}
	latest, err := resolveLatestTagFn(repo, 10*time.Second)
	if err != nil {
		apiURL := SingboxReleaseAPI
		if coreName == "xray" {
			apiURL = XrayReleaseAPI
		}
		raw, err2 := httpGetFn(apiURL, 10*time.Second)
		if err2 != nil {
			return CoreUpdateInfo{}, err2
		}
		var meta struct {
			TagName string `json:"tag_name"`
		}
		if err2 := json.Unmarshal(raw, &meta); err2 != nil {
			return CoreUpdateInfo{}, err2
		}
		tag := strings.TrimSpace(meta.TagName)
		if tag != "" && !strings.HasPrefix(tag, "v") {
			tag = "v" + tag
		}
		latest = tag
	}
	installed := getInstalledVerFn(coreName)
	hasUpdate := latest != "" && (installed == "не установлен" || ParseSemver(latest).cmp(ParseSemver(installed)) > 0)
	return CoreUpdateInfo{
		Installed: installed,
		Latest:    latest,
		HasUpdate: hasUpdate,
	}, nil
}

// UpdateCore downloads and atomically installs the latest release of xray or sing-box.
func UpdateCore(coreName, binDir string) (string, string, error) {
	if coreName != "xray" && coreName != "sing-box" {
		return "", "", fmt.Errorf("Unknown core: %s", coreName)
	}
	apiURL := SingboxReleaseAPI
	if coreName == "xray" {
		apiURL = XrayReleaseAPI
	}
	metaBytes, err := httpGetFn(apiURL, 15*time.Second)
	if err != nil {
		return "", "", err
	}
	var meta struct {
		TagName string  `json:"tag_name"`
		Assets  []Asset `json:"assets"`
	}
	if err := json.Unmarshal(metaBytes, &meta); err != nil {
		return "", "", err
	}
	latest := strings.TrimSpace(meta.TagName)
	if latest != "" && !strings.HasPrefix(latest, "v") {
		latest = "v" + latest
	}
	var asset Asset
	if coreName == "xray" {
		asset, err = PickXrayAsset(meta.Assets, "")
	} else {
		asset, err = PickSingboxAsset(meta.Assets, "")
	}
	if err != nil {
		return "", "", err
	}
	raw, err := httpGetFn(asset.BrowserDownloadURL, 120*time.Second)
	if err != nil {
		return "", "", err
	}
	dest := coreDestPath(coreName, binDir)
	out, err := extractCore(coreName, raw, dest)
	return out, latest, err
}
