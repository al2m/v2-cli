package core

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/al2m/v2-cli/internal/db"
	"github.com/al2m/v2-cli/internal/paths"
)

var sampleServer = db.Server{
	Protocol: "vless",
	Address:  "vpn.example.com",
	Port:     443,
	UUID:     "11111111-2222-3333-4444-555555555555",
	Network:  "tcp",
	Security: "tls",
}

func readJSONMap(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSettingsAndValidation(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "v2c.db")
	if got := GetSettings(dbPath); got != DefaultSettings() {
		t.Fatalf("defaults mismatch: %+v", got)
	}
	_ = SetSetting("vpn_dns", "https://dns.google/dns-query", dbPath)
	_ = SetSetting("direct_dns", "77.88.8.8", dbPath)
	_ = SetSetting("dns_resolve_mode", "tunnel", dbPath)
	_ = SetSetting("tun_stack", "gvisor", dbPath)
	_ = SetSetting("strict_route", false, dbPath)
	_ = SetSetting("ipv6_mode", "enabled", dbPath)
	_ = SetSetting("auto_update_hours", 5, dbPath)
	_ = SetSetting("log_level", "none", dbPath)
	_ = SetSetting("run_in_background", false, dbPath)

	s := GetSettings(dbPath)
	if s.VPNDNS != "https://dns.google/dns-query" || s.DirectDNS != "77.88.8.8" ||
		s.DNSResolveMode != "tunnel" || s.TunStack != "gvisor" || s.StrictRoute ||
		s.IPv6Mode != "enabled" || s.AutoUpdateHours != 5 || s.LogLevel != "none" || s.RunInBackground {
		t.Fatalf("unexpected settings: %+v", s)
	}

	_ = SetSetting("vpn_dns", "bad dns!!", dbPath)
	_ = SetSetting("direct_dns", "https://", dbPath)
	s = GetSettings(dbPath)
	if s.VPNDNS != DefaultSettings().VPNDNS || s.DirectDNS != DefaultSettings().DirectDNS {
		t.Fatalf("invalid DNS not coerced: %+v", s)
	}
	_ = SetSetting("vpn_dns", "2606:4700:4700::1111", dbPath)
	if GetSettings(dbPath).VPNDNS != "2606:4700:4700::1111" {
		t.Fatalf("valid IPv6 DNS rejected")
	}

	for n, exp := range map[int]string{
		0: "Выключено", 1: "1 час", 2: "2 часа", 5: "5 часов", 11: "11 часов", 21: "21 час",
	} {
		if got := FmtHoursRU(n); got != exp {
			t.Fatalf("FmtHoursRU(%d) = %q, want %q", n, got, exp)
		}
	}
}

func TestBypassParseAndORRules(t *testing.T) {
	names, pathsList := ParseApps("steam, /usr/bin/cs2; qbittorrent\nsteam\n/usr/bin/cs2")
	if !reflect.DeepEqual(names, []string{"steam", "qbittorrent"}) || !reflect.DeepEqual(pathsList, []string{"/usr/bin/cs2"}) {
		t.Fatalf("ParseApps = %v, %v", names, pathsList)
	}

	sfx, exact, cidrs := ParseTargets(
		"*.ru, *.su, *.рф, *.vk.com, full:auth.example.com, " +
			"https://sub.yandex.ru:8443/path?a=1, .org, 192.168.0.0/16, 10.0.0.1, " +
			"999.999.999.999, ***, bad!tok, foo..bar",
	)
	wantSfx := []string{".ru", ".su", ".xn--p1ai", "vk.com", "sub.yandex.ru", ".org"}
	if !reflect.DeepEqual(sfx, wantSfx) {
		t.Fatalf("sfx = %v, want %v", sfx, wantSfx)
	}
	if !reflect.DeepEqual(exact, []string{"auth.example.com"}) {
		t.Fatalf("exact = %v", exact)
	}
	if !reflect.DeepEqual(cidrs, []string{"192.168.0.0/16", "10.0.0.1/32"}) {
		t.Fatalf("cidrs = %v", cidrs)
	}

	prof := &db.BypassProfile{
		Mode: "tunnel",
		Exceptions: []db.BypassException{
			{Action: "proxy", Targets: "sub.blocked.ru"},
			{Action: "direct", Apps: "steam, /usr/bin/cs2", Targets: "*.ru, full:api.example.com, 192.168.0.0/16"},
		},
	}
	rr, dr, rfin, dfin := BuildSingboxBypassRules(prof)
	if rfin != "proxy" || dfin != "remote-dns-1" {
		t.Fatalf("finals = %s, %s", rfin, dfin)
	}
	if len(rr) != 6 || len(dr) != 5 {
		t.Fatalf("expected 6 route rules and 5 dns rules, got %d, %d", len(rr), len(dr))
	}
	if dr[0]["server"] != "remote-dns-1" || dr[1]["server"] != "direct-dns-1" {
		t.Fatalf("DNS priority violated: %+v", dr)
	}
}

func TestBuildOutboundsAndConfigs(t *testing.T) {
	ob, err := BuildOutbound(db.Server{
		Protocol: "vless", Address: "vpn.example.com", Port: 443, UUID: "u1",
		Network: "grpc", Security: "reality", SNI: "cdn.example.org", FP: "chrome",
		PBK: "PUBKEY", SID: "ab12", ServiceName: "svc",
	})
	if err != nil {
		t.Fatal(err)
	}
	ss := ob["streamSettings"].(map[string]any)
	if ss["network"] != "grpc" || ss["security"] != "reality" {
		t.Fatalf("bad streamSettings: %+v", ss)
	}

	xob, err := BuildOutbound(db.Server{
		Protocol: "vless", Address: "x.example.com", Port: 443, UUID: "u2",
		Network: "xhttp", Security: "tls", Path: "/split", Host: "cdn.x.com",
		Mode: "auto", Extra: `{"noSSEHeader":true}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	xhttp := xob["streamSettings"].(map[string]any)["xhttpSettings"].(map[string]any)
	if xhttp["extra"].(map[string]any)["noSSEHeader"] != true {
		t.Fatalf("bad xhttp extra: %+v", xhttp)
	}

	td := t.TempDir()
	realBin := filepath.Join(td, "xray-real")
	linkBin := filepath.Join(td, "xray-link")
	_ = os.WriteFile(realBin, nil, 0o755)
	_ = os.Symlink(realBin, linkBin)
	resolvedReal, _ := filepath.EvalSymlinks(realBin)

	xPath := filepath.Join(td, "xray.json")
	sPath := filepath.Join(td, "singbox.json")
	ips := []string{"203.0.113.10", "2001:db8::10"}
	if _, err := BuildXrayConfig(sampleServer, xPath, nil, ips); err != nil {
		t.Fatal(err)
	}
	if _, err := BuildSingboxConfig(SingboxConfigOptions{
		OutPath: sPath, XrayBinPath: linkBin, ServerHost: "vpn.example.com", ServerIPs: ips,
		SubHosts: []string{"Sub.Example.com", "sub.example.com", "1.2.3.4"}, ClashPort: 9091,
	}); err != nil {
		t.Fatal(err)
	}

	scfg := readJSONMap(t, sPath)
	if scfg["dns"].(map[string]any)["final"] != "direct-dns-1" {
		t.Fatalf("expected direct-dns-1 final by default")
	}
	ctrl := scfg["experimental"].(map[string]any)["clash_api"].(map[string]any)["external_controller"]
	if ctrl != "127.0.0.1:9091" {
		t.Fatalf("external_controller = %v", ctrl)
	}
	rules := scfg["route"].(map[string]any)["rules"].([]any)
	var directIdx, hijackIdx int = -1, -1
	for i, raw := range rules {
		r := raw.(map[string]any)
		if r["action"] == "hijack-dns" {
			hijackIdx = i
		}
		if r["outbound"] == "direct" {
			if pp, ok := r["process_path"].([]any); ok && len(pp) == 1 && pp[0] == resolvedReal {
				directIdx = i
			}
		}
	}
	if directIdx < 0 || hijackIdx < 0 || directIdx >= hijackIdx {
		t.Fatalf("direct xray path must precede hijack-dns (direct=%d hijack=%d)", directIdx, hijackIdx)
	}
}

func TestSingboxAndXrayCheckMatrix(t *testing.T) {
	td := t.TempDir()
	sb := paths.FindSingboxBin()
	if sb != "" {
		bypassV6 := &db.BypassProfile{
			Mode: "tunnel",
			Exceptions: []db.BypassException{
				{Action: "direct", Apps: "steam, /usr/bin/cs2", Targets: "*.ru, *.рф, full:a.b, 2001:db8::/32, ::1, 2606:4700:4700::1111"},
			},
		}
		cases := []Settings{
			{IPv6Mode: "ipv4_only", TunStack: "system", StrictRoute: true, LogLevel: "warning", VPNDNS: "1.1.1.1", DirectDNS: "1.1.1.1", DNSResolveMode: "direct"},
			{IPv6Mode: "prefer_ipv4", TunStack: "mixed", StrictRoute: false, LogLevel: "error", VPNDNS: "8.8.8.8", DirectDNS: "77.88.8.8", DNSResolveMode: "tunnel"},
			{IPv6Mode: "enabled", TunStack: "gvisor", StrictRoute: false, LogLevel: "none", VPNDNS: "https://dns.google/dns-query", DirectDNS: "https://cloudflare-dns.com/dns-query", DNSResolveMode: "direct"},
		}
		for i, s := range cases {
			s := s
			out := filepath.Join(td, "sb_"+string(rune('0'+i))+".json")
			if _, err := BuildSingboxConfig(SingboxConfigOptions{OutPath: out, BypassProfile: bypassV6, Settings: &s}); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(sb, "check", "-c", out)
			if res, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("sing-box check case %d failed: %v\n%s", i, err, string(res))
			}
		}
	}

	xb := paths.FindXrayBin()
	if xb != "" {
		for i, s := range []Settings{
			{IPv6Mode: "ipv4_only", LogLevel: "warning"},
			{IPv6Mode: "enabled", LogLevel: "none"},
		} {
			s := s
			out := filepath.Join(td, "x_"+string(rune('0'+i))+".json")
			if _, err := BuildXrayConfig(sampleServer, out, &s, nil); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(xb, "run", "-test", "-c", out)
			if res, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("xray check case %d failed: %v\n%s", i, err, string(res))
			}
		}
	}
}
