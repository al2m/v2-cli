package core

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/al2m/v2-cli/internal/db"
	"github.com/al2m/v2-cli/internal/paths"
)

var userSuffixRe = regexp.MustCompile(`\s*\([^)]*\)$`)

// Counters holds (uplink, downlink) cumulative byte counts.
type Counters struct {
	Up   int64
	Down int64
}

// Connection mirrors a sing-box Clash API /connections item.
type Connection struct {
	ID       string `json:"id"`
	Upload   int64  `json:"upload"`
	Download int64  `json:"download"`
	Metadata struct {
		ProcessPath string `json:"processPath"`
		Process     string `json:"process"`
	} `json:"metadata"`
}

func stripProcName(processPath, processName string) string {
	rawPath := strings.TrimSpace(processPath)
	rawName := strings.TrimSpace(userSuffixRe.ReplaceAllString(strings.TrimSpace(processName), ""))
	base := rawName
	if rawPath != "" {
		base = path.Base(strings.ReplaceAll(rawPath, "\\", "/"))
	}
	base = strings.TrimSpace(userSuffixRe.ReplaceAllString(base, ""))
	if strings.HasSuffix(strings.ToLower(base), ".exe") {
		base = base[:len(base)-4]
	}
	return base
}

func sameFilePath(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// IsInternalCoreProcess returns true if a connection belongs to xray or sing-box itself.
func IsInternalCoreProcess(processPath, processName string) bool {
	base := strings.ToLower(stripProcName(processPath, processName))
	if base == "xray" || base == "sing-box" {
		return true
	}
	rawPath := strings.TrimSpace(processPath)
	if rawPath != "" {
		if resolved, err := filepath.EvalSymlinks(rawPath); err == nil {
			for _, getter := range []func() string{paths.FindXrayBin, paths.FindSingboxBin} {
				b := getter()
				if b == "" {
					continue
				}
				if br, err := filepath.EvalSymlinks(b); err == nil && sameFilePath(resolved, br) {
					return true
				}
			}
		}
	}
	return false
}

func toNonNegInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case float64:
		n := int64(x)
		if n < 0 {
			n = 0
		}
		return n, true
	case int64:
		if x < 0 {
			x = 0
		}
		return x, true
	case int:
		n := int64(x)
		if n < 0 {
			n = 0
		}
		return n, true
	case nil:
		return 0, true
	default:
		return 0, false
	}
}

// ParseXrayVars extracts (uplink, downlink) from Xray /debug/vars JSON payload.
func ParseXrayVars(payload map[string]any) *Counters {
	if payload == nil {
		return nil
	}
	stats, ok := payload["stats"].(map[string]any)
	if !ok {
		return nil
	}
	outbound, ok := stats["outbound"].(map[string]any)
	if !ok {
		return nil
	}
	proxy, ok := outbound["proxy"].(map[string]any)
	if !ok {
		return nil
	}
	rawUp, hasUp := proxy["uplink"]
	rawDown, hasDown := proxy["downlink"]
	if !hasUp && !hasDown {
		return nil
	}
	up, okUp := toNonNegInt64(rawUp)
	down, okDown := toNonNegInt64(rawDown)
	if !okUp || !okDown {
		return nil
	}
	return &Counters{Up: up, Down: down}
}

var localHTTPTransport = &http.Transport{Proxy: nil}

// FetchXrayCounters queries Xray /debug/vars without proxy.
func FetchXrayCounters(host string, port int, timeout time.Duration) *Counters {
	if host == "" {
		host = paths.LocalProxyHost
	}
	if port <= 0 {
		port = paths.LocalMetricsPort
	}
	if timeout <= 0 {
		timeout = 250 * time.Millisecond
	}
	u := fmt.Sprintf("http://%s:%d/debug/vars", host, port)
	client := &http.Client{Transport: localHTTPTransport, Timeout: timeout}
	resp, err := client.Get(u)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var payload map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil
	}
	return ParseXrayVars(payload)
}

// TrafficTracker tracks per-server byte deltas (handling xray restarts) and live speed.
type TrafficTracker struct {
	LastServerKey string
	hasBaseline   bool
	LastUp        int64
	LastDown      int64
	LastTS        float64
	UpBPS         float64
	DownBPS       float64
}

// Reset clears the baseline and speed.
func (t *TrafficTracker) Reset() {
	t.LastServerKey = ""
	t.hasBaseline = false
	t.LastUp = 0
	t.LastDown = 0
	t.LastTS = 0
	t.UpBPS = 0
	t.DownBPS = 0
}

func monoNow() float64 {
	return float64(time.Now().UnixNano()) / 1e9
}

// StartSession initializes a zero baseline for a freshly started Xray instance.
func (t *TrafficTracker) StartSession(serverKey string, now *float64) {
	t.LastServerKey = serverKey
	t.hasBaseline = true
	t.LastUp = 0
	t.LastDown = 0
	if now != nil {
		t.LastTS = *now
	} else {
		t.LastTS = monoNow()
	}
	t.UpBPS = 0
	t.DownBPS = 0
}

// Poll persists byte deltas to SQLite and returns (upBPS, downBPS).
func (t *TrafficTracker) Poll(serverKey, remarks, subID string, counters *Counters, dbPath string, now *float64) (float64, float64) {
	if serverKey == "" {
		t.Reset()
		return 0, 0
	}
	if counters == nil {
		counters = FetchXrayCounters("", 0, 0)
	}
	if counters == nil {
		return t.UpBPS, t.DownBPS
	}
	curUp := counters.Up
	if curUp < 0 {
		curUp = 0
	}
	curDown := counters.Down
	if curDown < 0 {
		curDown = 0
	}
	ts := monoNow()
	if now != nil {
		ts = *now
	}
	if t.LastServerKey != serverKey || !t.hasBaseline {
		t.LastServerKey = serverKey
		t.hasBaseline = true
		t.LastUp = curUp
		t.LastDown = curDown
		t.LastTS = ts
		t.UpBPS = 0
		t.DownBPS = 0
		return 0, 0
	}
	du := curUp - t.LastUp
	if curUp < t.LastUp {
		du = curUp
	}
	dd := curDown - t.LastDown
	if curDown < t.LastDown {
		dd = curDown
	}
	dt := ts - t.LastTS
	if dt < 0 {
		dt = 0
	}
	if du > 0 || dd > 0 {
		_ = db.AddTraffic(serverKey, remarks, subID, du, dd, dbPath)
	}
	if dt > 0 {
		t.UpBPS = float64(du) / dt
		t.DownBPS = float64(dd) / dt
	} else {
		t.UpBPS = 0
		t.DownBPS = 0
	}
	t.LastUp = curUp
	t.LastDown = curDown
	t.LastTS = ts
	return t.UpBPS, t.DownBPS
}

func containsAny(hay string, needles ...string) bool {
	for _, n := range needles {
		if strings.Contains(hay, n) {
			return true
		}
	}
	return false
}

// NormalizeAppName groups multi-process Linux apps into friendly display names.
func NormalizeAppName(processPath, processName string) string {
	rawPath := strings.TrimSpace(processPath)
	rawName := strings.TrimSpace(userSuffixRe.ReplaceAllString(strings.TrimSpace(processName), ""))
	lowPath := strings.ToLower(strings.ReplaceAll(rawPath, "\\", "/"))
	lowName := strings.ToLower(rawName)
	base := stripProcName(rawPath, rawName)
	lowBase := strings.ToLower(base)
	hay := strings.TrimSpace(lowPath + " " + lowName)
	if hay == "" {
		return "Другое"
	}
	switch {
	case containsAny(hay, "firefox", "web content", "isolated web co", "socket process"):
		return "Firefox"
	case strings.Contains(hay, "brave"):
		return "Brave"
	case containsAny(hay, "google-chrome", "chromium", "chrome"):
		return "Chromium"
	case containsAny(hay, "antigravity", "language_server"):
		return "Antigravity"
	case containsAny(hay, "telegram", "materialgram", "ayugram"):
		return "Telegram"
	case strings.Contains(hay, "steam"):
		return "Steam"
	case containsAny(hay, "discord", "vesktop"):
		return "Discord"
	case lowBase == "code" || lowBase == "code-oss" || lowBase == "vscodium" ||
		containsAny(hay, "visual-studio-code", "vscode", "vscodium", "code-oss"):
		return "VS Code"
	case lowBase == "cs2" || strings.Contains(lowPath, "/cs2"):
		return "CS2"
	case strings.Contains(hay, "factorio"):
		return "Factorio"
	}
	if base != "" {
		return base
	}
	return "Другое"
}

var getActiveClashPortFn = paths.GetActiveClashPort

// FetchSingboxConnections queries the active sing-box Clash API /connections endpoint.
func FetchSingboxConnections(host string, port int, timeout time.Duration) ([]Connection, bool) {
	if host == "" {
		host = paths.LocalProxyHost
	}
	if port <= 0 {
		port = getActiveClashPortFn()
	}
	if timeout <= 0 {
		timeout = 250 * time.Millisecond
	}
	u := fmt.Sprintf("http://%s:%d/connections", host, port)
	client := &http.Client{Transport: localHTTPTransport, Timeout: timeout}
	resp, err := client.Get(u)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	var payload struct {
		Connections []Connection `json:"connections"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, false
	}
	if payload.Connections == nil {
		return []Connection{}, true
	}
	return payload.Connections, true
}

// AppTrafficTracker tracks per-connection byte deltas aggregated by grouped app name.
type AppTrafficTracker struct {
	last map[string]Counters
}

// NewAppTrafficTracker constructs an empty AppTrafficTracker.
func NewAppTrafficTracker() *AppTrafficTracker {
	return &AppTrafficTracker{last: make(map[string]Counters)}
}

// Reset clears per-connection state.
func (a *AppTrafficTracker) Reset() {
	clear(a.last)
}

// Poll persists per-app byte deltas and returns deltas for this poll cycle.
func (a *AppTrafficTracker) Poll(connections []Connection, ok bool, dbPath string) map[string]Counters {
	if !ok {
		return map[string]Counters{}
	}
	if a.last == nil {
		a.last = make(map[string]Counters)
	}
	seen := make(map[string]Counters, len(connections))
	deltas := make(map[string]Counters)
	for _, conn := range connections {
		if conn.ID == "" {
			continue
		}
		up := conn.Upload
		if up < 0 {
			up = 0
		}
		down := conn.Download
		if down < 0 {
			down = 0
		}
		prev, existed := a.last[conn.ID]
		du := up
		if existed && up >= prev.Up {
			du = up - prev.Up
		}
		dd := down
		if existed && down >= prev.Down {
			dd = down - prev.Down
		}
		seen[conn.ID] = Counters{Up: up, Down: down}
		if du > 0 || dd > 0 {
			if IsInternalCoreProcess(conn.Metadata.ProcessPath, conn.Metadata.Process) {
				continue
			}
			app := NormalizeAppName(conn.Metadata.ProcessPath, conn.Metadata.Process)
			cur := deltas[app]
			cur.Up += du
			cur.Down += dd
			deltas[app] = cur
		}
	}
	a.last = seen
	for app, d := range deltas {
		_ = db.AddAppTraffic(app, d.Up, d.Down, dbPath)
	}
	return deltas
}
