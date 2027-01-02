package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/al2m/v2-cli/internal/db"
	"github.com/al2m/v2-cli/internal/paths"
)

// CommonHosts maps well-known DoH hostnames to static IPs to avoid bootstrap loops.
var CommonHosts = map[string][]string{
	"dns.google":         {"8.8.8.8", "8.8.4.4", "2001:4860:4860::8888", "2001:4860:4860::8844"},
	"cloudflare-dns.com": {"104.16.249.249", "104.16.248.249", "2606:4700::6810:f8f9", "2606:4700::6810:f9f9"},
	"dns.cloudflare.com": {"162.159.61.8", "172.64.41.8", "2a06:98c1:52::8", "2803:f800:53::8"},
}

func isIP(host string) bool {
	_, err := netip.ParseAddr(host)
	return err == nil
}

// ResolveServerIPs resolves a VPN server hostname to unique non-loopback IPv4 (first) and IPv6 strings.
func ResolveServerIPs(host string) []string {
	clean := strings.TrimSpace(host)
	if clean == "" {
		return nil
	}
	if addr, err := netip.ParseAddr(clean); err == nil {
		if addr.IsLoopback() || addr.IsUnspecified() {
			return nil
		}
		return []string{addr.String()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", clean)
	if err != nil {
		return nil
	}
	seen := make(map[string]struct{}, len(addrs))
	var v4, v6 []string
	for _, a := range addrs {
		if a.IsLoopback() || a.IsUnspecified() {
			continue
		}
		s := a.String()
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		if a.Is4() {
			v4 = append(v4, s)
		} else {
			v6 = append(v6, s)
		}
	}
	return append(v4, v6...)
}

func ipsToCIDRs(ips []string) []string {
	seen := make(map[string]struct{}, len(ips))
	var out []string
	for _, raw := range ips {
		a, err := netip.ParseAddr(strings.TrimSpace(raw))
		if err != nil {
			continue
		}
		var c string
		if a.Is4() {
			c = a.String() + "/32"
		} else {
			c = a.String() + "/128"
		}
		if _, ok := seen[c]; ok {
			continue
		}
		seen[c] = struct{}{}
		out = append(out, c)
	}
	return out
}

func parseJSONObj(raw string) map[string]any {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var obj map[string]any
	if err := json.Unmarshal([]byte(raw), &obj); err != nil {
		return nil
	}
	return obj
}

// BuildOutbound builds an Xray 26+ outbound config map from a normalized db.Server.
func BuildOutbound(server db.Server) (map[string]any, error) {
	proto := strings.ToLower(strings.TrimSpace(server.Protocol))
	if proto == "" {
		proto = "vless"
	}
	netType := strings.ToLower(strings.TrimSpace(server.Network))
	if netType == "" || netType == "raw" {
		netType = "tcp"
	}
	sec := strings.ToLower(strings.TrimSpace(server.Security))
	if sec == "" {
		sec = "none"
	}
	sni := server.SNI
	if sni == "" {
		sni = server.Address
	}

	var settings map[string]any
	switch proto {
	case "vless":
		enc := server.Encryption
		if enc == "" {
			enc = "none"
		}
		settings = map[string]any{
			"address":    server.Address,
			"port":       server.Port,
			"id":         server.UUID,
			"encryption": enc,
		}
		if server.Flow != "" {
			settings["flow"] = server.Flow
		}
	case "trojan":
		settings = map[string]any{
			"servers": []map[string]any{
				{"address": server.Address, "port": server.Port, "password": server.UUID},
			},
		}
	case "shadowsocks":
		method := server.Method
		if method == "" {
			method = "aes-256-gcm"
		}
		settings = map[string]any{
			"servers": []map[string]any{
				{"address": server.Address, "port": server.Port, "method": method, "password": server.UUID},
			},
		}
	case "vmess":
		enc := server.Encryption
		if enc == "" {
			enc = "auto"
		}
		settings = map[string]any{
			"vnext": []map[string]any{
				{
					"address": server.Address,
					"port":    server.Port,
					"users": []map[string]any{
						{"id": server.UUID, "alterId": 0, "security": enc},
					},
				},
			},
		}
	default:
		return nil, fmt.Errorf("Unsupported protocol: %s", proto)
	}

	ss := map[string]any{
		"network":  netType,
		"security": sec,
	}
	switch sec {
	case "tls":
		tlsS := map[string]any{"serverName": sni}
		if strings.TrimSpace(server.ALPN) != "" {
			var alpns []string
			for _, p := range strings.Split(server.ALPN, ",") {
				if t := strings.TrimSpace(p); t != "" {
					alpns = append(alpns, t)
				}
			}
			if len(alpns) > 0 {
				tlsS["alpn"] = alpns
			}
		}
		if server.FP != "" {
			tlsS["fingerprint"] = server.FP
		}
		if server.AllowInsecure {
			tlsS["allowInsecure"] = true
		}
		ss["tlsSettings"] = tlsS
	case "reality":
		fp := server.FP
		if fp == "" {
			fp = "chrome"
		}
		ss["realitySettings"] = map[string]any{
			"serverName":  sni,
			"fingerprint": fp,
			"publicKey":   server.PBK,
			"shortId":     server.SID,
			"spiderX":     server.SPX,
		}
	}

	switch netType {
	case "grpc":
		svc := server.ServiceName
		if svc == "" {
			svc = server.Path
		}
		gs := map[string]any{
			"serviceName":           svc,
			"multiMode":             strings.ToLower(server.Mode) == "multi",
			"idle_timeout":          60,
			"health_check_timeout":  20,
			"permit_without_stream": false,
			"user_agent":            "chrome",
		}
		if server.Authority != "" {
			gs["authority"] = server.Authority
		}
		ss["grpcSettings"] = gs
	case "xhttp":
		p := server.Path
		if p == "" {
			p = "/"
		}
		m := server.Mode
		if m == "" {
			m = "auto"
		}
		xs := map[string]any{"path": p, "mode": m}
		if server.Host != "" {
			xs["host"] = server.Host
		}
		if ex := parseJSONObj(server.Extra); len(ex) > 0 {
			xs["extra"] = ex
		}
		ss["xhttpSettings"] = xs
	case "ws":
		p := server.Path
		if p == "" {
			p = "/"
		}
		ws := map[string]any{"path": p}
		if server.Host != "" {
			ws["headers"] = map[string]string{"Host": server.Host}
		}
		ss["wsSettings"] = ws
	}

	return map[string]any{
		"tag":            "proxy",
		"protocol":       proto,
		"settings":       settings,
		"streamSettings": ss,
		"mux":            map[string]any{"enabled": false},
	}, nil
}

func cloneHosts() map[string][]string {
	out := make(map[string][]string, len(CommonHosts))
	for k, v := range CommonHosts {
		cp := make([]string, len(v))
		copy(cp, v)
		out[k] = cp
	}
	return out
}

func writeJSONFile(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	_ = os.Chmod(path, 0o600)
	return nil
}

// BuildXrayConfig writes a standalone xray.json for server.
func BuildXrayConfig(server db.Server, outPath string, settings *Settings, serverIPs []string) (string, error) {
	cfgS := DefaultSettings()
	if settings != nil {
		cfgS = *settings
	}
	target := outPath
	if target == "" {
		if err := paths.EnsureDirs(); err != nil {
			return "", err
		}
		target = paths.XrayCfg()
	} else if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", err
	}

	serverHost := strings.TrimSpace(server.Address)
	hosts := cloneHosts()
	if serverHost != "" && !isIP(serverHost) && len(serverIPs) > 0 {
		cp := make([]string, len(serverIPs))
		copy(cp, serverIPs)
		hosts[serverHost] = cp
	}

	dnsServers := []any{
		map[string]any{"address": "1.1.1.1", "domains": []string{"full:cloudflare-dns.com"}, "skipFallback": true},
	}
	var routingRules []any
	if serverHost != "" && !isIP(serverHost) {
		dnsServers = append(dnsServers, map[string]any{
			"address":      "1.1.1.1",
			"domains":      []string{"full:" + serverHost},
			"skipFallback": true,
			"tag":          "direct-dns-1",
		})
		routingRules = append(routingRules, map[string]any{
			"type":        "field",
			"inboundTag":  []string{"direct-dns-1"},
			"outboundTag": "direct",
		})
	}
	dnsServers = append(dnsServers, "https://cloudflare-dns.com/dns-query")
	routingRules = append(routingRules, map[string]any{
		"type":        "field",
		"inboundTag":  []string{"dns-module"},
		"outboundTag": "proxy",
	})

	directOB := map[string]any{"tag": "direct", "protocol": "freedom"}
	if cfgS.IPv6Mode == "ipv4_only" {
		directOB["settings"] = map[string]any{"domainStrategy": "UseIPv4"}
	}

	proxyOB, err := BuildOutbound(server)
	if err != nil {
		return "", err
	}
	logLevel := cfgS.LogLevel
	if logLevel == "" {
		logLevel = "warning"
	}

	cfg := map[string]any{
		"log":     map[string]any{"loglevel": logLevel},
		"stats":   map[string]any{},
		"metrics": map[string]any{"listen": fmt.Sprintf("%s:%d", paths.LocalProxyHost, paths.LocalMetricsPort)},
		"dns":     map[string]any{"hosts": hosts, "servers": dnsServers, "tag": "dns-module"},
		"inbounds": []map[string]any{{
			"tag":      "mixed-in",
			"port":     paths.LocalProxyPort,
			"listen":   paths.LocalProxyHost,
			"protocol": "mixed",
			"sniffing": map[string]any{"enabled": true, "destOverride": []string{"http", "tls"}, "routeOnly": false},
			"settings": map[string]any{"auth": "noauth", "udp": true, "allowTransparent": false},
		}},
		"outbounds": []map[string]any{
			proxyOB,
			directOB,
			{"tag": "block", "protocol": "blackhole"},
		},
		"routing": map[string]any{"domainStrategy": "AsIs", "rules": routingRules},
		"policy": map[string]any{
			"levels": map[string]any{
				"0": map[string]any{"connIdle": 300, "uplinkOnly": 0, "downlinkOnly": 0},
			},
			"system": map[string]any{"statsOutboundUplink": true, "statsOutboundDownlink": true},
		},
	}
	if err := writeJSONFile(target, cfg); err != nil {
		return "", err
	}
	return target, nil
}

func buildSingboxDNSServer(raw, tag, detour string) map[string]any {
	s := strings.TrimSpace(raw)
	if s == "" {
		s = "1.1.1.1"
	}
	var srv map[string]any
	if strings.HasPrefix(strings.ToLower(s), "https://") {
		u, err := url.Parse(s)
		host := "cloudflare-dns.com"
		path := "/dns-query"
		if err == nil {
			if u.Hostname() != "" {
				host = u.Hostname()
			}
			if u.Path != "" {
				path = u.Path
			}
		}
		srv = map[string]any{"server": host, "path": path, "type": "https", "tag": tag}
		if !isIP(host) {
			if _, ok := CommonHosts[host]; ok {
				srv["domain_resolver"] = "hosts-dns"
			} else {
				srv["domain_resolver"] = "local-local"
			}
		}
	} else {
		srv = map[string]any{"server": s, "type": "udp", "tag": tag}
		if !isIP(s) {
			srv["domain_resolver"] = "local-local"
		}
	}
	if detour != "" {
		srv["detour"] = detour
	}
	return srv
}

// SingboxConfigOptions configures BuildSingboxConfig.
type SingboxConfigOptions struct {
	OutPath       string
	XrayBinPath   string
	BypassProfile *db.BypassProfile
	Settings      *Settings
	ServerHost    string
	ServerIPs     []string
	SubHosts      []string
	ClashPort     int
}

func resolveCanonicalPath(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		if abs, err := filepath.Abs(resolved); err == nil {
			return abs
		}
		return resolved
	}
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return p
}

// BuildSingboxConfig writes a standalone sing-box 1.14+ TUN config forwarding to local xray.
func BuildSingboxConfig(opts SingboxConfigOptions) (string, error) {
	cfgS := DefaultSettings()
	if opts.Settings != nil {
		cfgS = *opts.Settings
	}
	target := opts.OutPath
	if target == "" {
		if err := paths.EnsureDirs(); err != nil {
			return "", err
		}
		target = paths.SingboxCfg()
	} else if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", err
	}

	rawXray := opts.XrayBinPath
	if rawXray == "" {
		rawXray = paths.FindXrayBin()
	}
	if rawXray == "" {
		rawXray = filepath.Join(paths.BinDir(), paths.XrayBinName())
	}
	xrayBin := resolveCanonicalPath(rawXray)

	tunIP := strings.SplitN(paths.TunAddr, "/", 2)[0]
	ipv6Mode := cfgS.IPv6Mode
	if ipv6Mode == "" {
		ipv6Mode = "prefer_ipv4"
	}
	logLevel := cfgS.LogLevel
	if logLevel == "" {
		logLevel = "warning"
	}
	var logCfg map[string]any
	if logLevel == "none" {
		logCfg = map[string]any{"disabled": true}
	} else {
		logCfg = map[string]any{"level": logLevel, "timestamp": true}
	}

	var dnsStrategy string
	var tunAddrs []string
	var baseDNSRules []map[string]any
	switch ipv6Mode {
	case "ipv4_only":
		dnsStrategy = "ipv4_only"
		tunAddrs = []string{paths.TunAddr}
		baseDNSRules = []map[string]any{
			{"action": "predefined", "rcode": "NOERROR", "query_type": []string{"AAAA"}},
			{"action": "predefined", "rcode": "NOERROR", "query_type": []int{64, 65}},
		}
	case "enabled":
		dnsStrategy = "prefer_ipv6"
		tunAddrs = []string{paths.TunAddr, "fdfe:dcba:9876::1/126"}
		baseDNSRules = []map[string]any{
			{"action": "predefined", "rcode": "NOERROR", "query_type": []int{64, 65}},
		}
	default:
		dnsStrategy = "prefer_ipv4"
		tunAddrs = []string{paths.TunAddr}
		baseDNSRules = []map[string]any{
			{"action": "predefined", "rcode": "NOERROR", "query_type": []int{64, 65}},
		}
	}

	hostClean := strings.TrimSpace(opts.ServerHost)
	excludeIPs := opts.ServerIPs
	if len(excludeIPs) == 0 && hostClean != "" && isIP(hostClean) {
		excludeIPs = []string{hostClean}
	}
	excludeCIDRs := ipsToCIDRs(excludeIPs)

	seenSub := make(map[string]struct{}, len(opts.SubHosts))
	var cleanSubHosts []string
	for _, rawH := range opts.SubHosts {
		h := strings.TrimRight(strings.ToLower(strings.TrimSpace(rawH)), ".")
		if h == "" || h == "localhost" || isIP(h) {
			continue
		}
		if _, ok := seenSub[h]; ok {
			continue
		}
		seenSub[h] = struct{}{}
		cleanSubHosts = append(cleanSubHosts, h)
	}

	xrayProcNames := []string{"xray"}
	if binName := paths.XrayBinName(); binName != "" && binName != "xray" {
		xrayProcNames = append(xrayProcNames, binName)
	}

	coreDNSRules := []map[string]any{
		{"process_name": xrayProcNames, "server": "direct-dns-1"},
		{"process_path": []string{xrayBin}, "server": "direct-dns-1"},
	}
	if hostClean != "" && !isIP(hostClean) {
		coreDNSRules = append(coreDNSRules, map[string]any{"domain": []string{hostClean}, "server": "direct-dns-1"})
	}
	if len(cleanSubHosts) > 0 {
		coreDNSRules = append(coreDNSRules, map[string]any{"domain": cleanSubHosts, "server": "direct-dns-1"})
	}

	bypassRouteRules, bypassDNSRules, routeFinal, dnsFinal := BuildSingboxBypassRules(opts.BypassProfile)
	if cfgS.DNSResolveMode == "" || cfgS.DNSResolveMode == "direct" {
		dnsFinal = "direct-dns-1"
	}

	dnsRules := make([]map[string]any, 0, len(baseDNSRules)+len(coreDNSRules)+len(bypassDNSRules))
	dnsRules = append(dnsRules, baseDNSRules...)
	dnsRules = append(dnsRules, coreDNSRules...)
	dnsRules = append(dnsRules, bypassDNSRules...)

	routeRules := []map[string]any{
		{"ip_cidr": []string{tunIP + "/32"}, "action": "reject", "method": "drop"},
		{"outbound": "direct", "process_path": []string{xrayBin}},
		{"outbound": "direct", "process_name": xrayProcNames},
	}
	if len(excludeCIDRs) > 0 {
		routeRules = append(routeRules, map[string]any{"outbound": "direct", "ip_cidr": excludeCIDRs})
	}
	routeRules = append(routeRules,
		map[string]any{"action": "sniff"},
		map[string]any{
			"type":   "logical",
			"mode":   "or",
			"rules":  []map[string]any{{"port": []int{53}}, {"protocol": []string{"dns"}}},
			"action": "hijack-dns",
		},
		map[string]any{"outbound": "direct", "ip_cidr": []string{"192.168.0.0/16", "10.0.0.0/8", "172.16.0.0/12"}},
	)
	if len(cleanSubHosts) > 0 {
		routeRules = append(routeRules, map[string]any{"outbound": "direct", "domain": cleanSubHosts})
	}
	routeRules = append(routeRules, bypassRouteRules...)

	tunStack := cfgS.TunStack
	if tunStack == "" {
		tunStack = "system"
	}
	tunInbound := map[string]any{
		"type":         "tun",
		"tag":          "tun",
		"address":      tunAddrs,
		"mtu":          1500,
		"auto_route":   true,
		"strict_route": cfgS.StrictRoute,
		"stack":        tunStack,
	}
	if paths.TunIface != "" {
		tunInbound["interface_name"] = paths.TunIface
	}
	if len(excludeCIDRs) > 0 {
		tunInbound["route_exclude_address"] = excludeCIDRs
	}

	clashPort := opts.ClashPort
	if clashPort <= 0 {
		clashPort = paths.LocalClashPort
	}

	cfg := map[string]any{
		"log": logCfg,
		"dns": map[string]any{
			"servers": []map[string]any{
				{"server": "1.1.1.1", "type": "udp", "tag": "local-local"},
				buildSingboxDNSServer(cfgS.VPNDNS, "remote-dns-1", "proxy"),
				buildSingboxDNSServer(cfgS.DirectDNS, "direct-dns-1", ""),
				{"predefined": CommonHosts, "type": "hosts", "tag": "hosts-dns"},
			},
			"final":    dnsFinal,
			"strategy": dnsStrategy,
			"rules":    dnsRules,
		},
		"inbounds": []map[string]any{tunInbound},
		"outbounds": []map[string]any{
			{"type": "socks", "tag": "proxy", "server": paths.LocalProxyHost, "server_port": paths.LocalProxyPort, "version": "5"},
			{"type": "direct", "tag": "direct"},
		},
		"route": map[string]any{
			"default_domain_resolver": map[string]any{"server": "direct-dns-1"},
			"auto_detect_interface":   true,
			"rules":                   routeRules,
			"final":                   routeFinal,
		},
		"experimental": map[string]any{
			"clash_api": map[string]any{
				"external_controller": fmt.Sprintf("%s:%d", paths.LocalProxyHost, clashPort),
			},
		},
	}
	if err := writeJSONFile(target, cfg); err != nil {
		return "", err
	}
	return target, nil
}
