// Package core implements v2c settings, bypass rules, config generation, core download/update, stats, and engine lifecycle.
package core

import (
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/al2m/v2-cli/internal/db"
)

// Valid option lists for enum settings.
var (
	DNSResolveModes = []string{"direct", "tunnel"}
	TunStacks       = []string{"system", "mixed", "gvisor"}
	IPv6Modes       = []string{"ipv4_only", "prefer_ipv4", "enabled"}
	LogLevels       = []string{"warning", "error", "none"}
)

// Settings holds persistent v2c settings stored in the kv table.
type Settings struct {
	VPNDNS          string
	DirectDNS       string
	DNSResolveMode  string
	TunStack        string
	StrictRoute     bool
	IPv6Mode        string
	AutoUpdateHours int
	LogLevel        string
	RunInBackground bool
}

// DefaultSettings returns the default settings struct matching Python DEFAULT_SETTINGS.
func DefaultSettings() Settings {
	return Settings{
		VPNDNS:          "1.1.1.1",
		DirectDNS:       "1.1.1.1",
		DNSResolveMode:  "direct",
		TunStack:        "system",
		StrictRoute:     true,
		IPv6Mode:        "prefer_ipv4",
		AutoUpdateHours: 1,
		LogLevel:        "warning",
		RunInBackground: true,
	}
}

// FmtHoursRU formats an auto-update hour interval in Russian with proper pluralization.
func FmtHoursRU(n int) string {
	if n <= 0 {
		return "Выключено"
	}
	m100 := n % 100
	m10 := n % 10
	var word string
	switch {
	case m100 >= 11 && m100 <= 14:
		word = "часов"
	case m10 == 1:
		word = "час"
	case m10 >= 2 && m10 <= 4:
		word = "часа"
	default:
		word = "часов"
	}
	return fmt.Sprintf("%d %s", n, word)
}

func containsStr(list []string, val string) bool {
	for _, s := range list {
		if s == val {
			return true
		}
	}
	return false
}

func parseBool(raw string, def bool) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return def
	}
}

func coerceDNS(raw, def string) string {
	v := strings.TrimSpace(raw)
	if v == "" || strings.ContainsAny(v, " \t\r\n") {
		return def
	}
	if _, err := netip.ParseAddr(v); err == nil {
		return v
	}
	if strings.HasPrefix(strings.ToLower(v), "https://") {
		if u, err := url.Parse(v); err == nil && u.Hostname() != "" {
			return v
		}
	}
	return def
}

// GetSettings reads all settings from SQLite kv table, applying defaults and validation.
func GetSettings(dbPath string) Settings {
	def := DefaultSettings()
	out := def

	if v, ok, err := db.GetKVLookup("setting_vpn_dns", dbPath); err == nil && ok {
		out.VPNDNS = coerceDNS(v, def.VPNDNS)
	}
	if v, ok, err := db.GetKVLookup("setting_direct_dns", dbPath); err == nil && ok {
		out.DirectDNS = coerceDNS(v, def.DirectDNS)
	}
	if v, ok, err := db.GetKVLookup("setting_dns_resolve_mode", dbPath); err == nil && ok {
		lv := strings.ToLower(strings.TrimSpace(v))
		if containsStr(DNSResolveModes, lv) {
			out.DNSResolveMode = lv
		}
	}
	if v, ok, err := db.GetKVLookup("setting_tun_stack", dbPath); err == nil && ok {
		lv := strings.ToLower(strings.TrimSpace(v))
		if containsStr(TunStacks, lv) {
			out.TunStack = lv
		}
	}
	if v, ok, err := db.GetKVLookup("setting_strict_route", dbPath); err == nil && ok {
		out.StrictRoute = parseBool(v, def.StrictRoute)
	}
	if v, ok, err := db.GetKVLookup("setting_ipv6_mode", dbPath); err == nil && ok {
		lv := strings.ToLower(strings.TrimSpace(v))
		if containsStr(IPv6Modes, lv) {
			out.IPv6Mode = lv
		}
	}
	if v, ok, err := db.GetKVLookup("setting_auto_update_hours", dbPath); err == nil && ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			if n < 0 {
				n = 0
			}
			if n > MaxAutoUpdateHours {
				n = MaxAutoUpdateHours
			}
			out.AutoUpdateHours = n
		}
	}
	if v, ok, err := db.GetKVLookup("setting_log_level", dbPath); err == nil && ok {
		lv := strings.ToLower(strings.TrimSpace(v))
		if containsStr(LogLevels, lv) {
			out.LogLevel = lv
		}
	}
	if v, ok, err := db.GetKVLookup("setting_run_in_background", dbPath); err == nil && ok {
		out.RunInBackground = parseBool(v, def.RunInBackground)
	}
	return out
}

// MaxAutoUpdateHours caps auto_update_hours to 1 year to avoid time.Duration overflow.
const MaxAutoUpdateHours = 8760

// SetSetting validates and persists a single setting key.
func SetSetting(key string, value any, dbPath string) error {
	def := DefaultSettings()
	var stored string
	switch key {
	case "vpn_dns":
		stored = coerceDNS(fmt.Sprint(value), def.VPNDNS)
	case "direct_dns":
		stored = coerceDNS(fmt.Sprint(value), def.DirectDNS)
	case "dns_resolve_mode":
		lv := strings.ToLower(strings.TrimSpace(fmt.Sprint(value)))
		if !containsStr(DNSResolveModes, lv) {
			lv = def.DNSResolveMode
		}
		stored = lv
	case "tun_stack":
		lv := strings.ToLower(strings.TrimSpace(fmt.Sprint(value)))
		if !containsStr(TunStacks, lv) {
			lv = def.TunStack
		}
		stored = lv
	case "ipv6_mode":
		lv := strings.ToLower(strings.TrimSpace(fmt.Sprint(value)))
		if !containsStr(IPv6Modes, lv) {
			lv = def.IPv6Mode
		}
		stored = lv
	case "log_level":
		lv := strings.ToLower(strings.TrimSpace(fmt.Sprint(value)))
		if !containsStr(LogLevels, lv) {
			lv = def.LogLevel
		}
		stored = lv
	case "strict_route", "run_in_background":
		var b bool
		switch x := value.(type) {
		case bool:
			b = x
		default:
			b = parseBool(fmt.Sprint(x), true)
		}
		if b {
			stored = "1"
		} else {
			stored = "0"
		}
	case "auto_update_hours":
		n := def.AutoUpdateHours
		switch x := value.(type) {
		case int:
			n = x
		case int64:
			n = int(x)
		default:
			if parsed, err := strconv.Atoi(strings.TrimSpace(fmt.Sprint(x))); err == nil {
				n = parsed
			}
		}
		if n < 0 {
			n = 0
		}
		if n > MaxAutoUpdateHours {
			n = MaxAutoUpdateHours
		}
		stored = strconv.Itoa(n)
	default:
		return fmt.Errorf("Unknown setting: %s", key)
	}
	return db.SetKV("setting_"+key, stored, dbPath)
}
