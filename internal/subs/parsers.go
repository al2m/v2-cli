// Package subs implements proxy URI parsers and SQLite-backed subscription storage.
package subs

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/al2m/v2-cli/internal/db"
)

var hostRe = regexp.MustCompile(`^[A-Za-z0-9.-]+$`)

func b64Decode(val string) (string, error) {
	s := strings.TrimSpace(val)
	s = strings.ReplaceAll(s, "-", "+")
	s = strings.ReplaceAll(s, "_", "/")
	if rem := len(s) % 4; rem != 0 {
		s += strings.Repeat("=", 4-rem)
	}
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// IsDummyNode returns true for informational header rows (invalid host/port, loopback, etc.).
func IsDummyNode(host string, port int) bool {
	if port <= 1 || port > 65535 {
		return true
	}
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" {
		return true
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		return addr.IsUnspecified() || addr.IsLoopback()
	}
	if !strings.Contains(h, ".") || strings.HasPrefix(h, ".") || strings.HasSuffix(h, ".") || strings.Contains(h, "..") {
		return true
	}
	if !hostRe.MatchString(h) {
		return true
	}
	for _, lbl := range strings.Split(h, ".") {
		if lbl == "" || strings.HasPrefix(lbl, "-") || strings.HasSuffix(lbl, "-") {
			return true
		}
	}
	return false
}

// Userinfo holds parsed subscription-userinfo header counters.
type Userinfo struct {
	Upload   int64
	Download int64
	Total    int64
	Expire   int64
}

// ParseUserinfo parses a subscription-userinfo HTTP header.
func ParseUserinfo(hdr string) Userinfo {
	var out Userinfo
	if hdr == "" {
		return out
	}
	for _, part := range strings.Split(hdr, ";") {
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			continue
		}
		n := int64(f)
		if n < 0 {
			n = 0
		}
		switch k {
		case "upload":
			out.Upload = n
		case "download":
			out.Download = n
		case "total":
			out.Total = n
		case "expire":
			out.Expire = n
		}
	}
	return out
}

// DecodeProfileTitle decodes base64:-prefixed and/or percent-encoded profile-title headers.
func DecodeProfileTitle(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(strings.ToLower(s), "base64:") {
		if dec, err := b64Decode(s[7:]); err == nil {
			s = strings.TrimSpace(dec)
		}
	}
	if strings.Contains(s, "%") {
		if dec, err := url.PathUnescape(s); err == nil {
			s = dec
		}
	}
	return strings.TrimSpace(s)
}

func baseServer(protocol, host string, port int, remarks string) db.Server {
	rem := strings.TrimSpace(remarks)
	if rem == "" {
		rem = fmt.Sprintf("%s:%d", host, port)
	}
	return db.Server{
		Remarks:       rem,
		IsHeader:      IsDummyNode(host, port),
		Protocol:      protocol,
		Address:       host,
		Port:          port,
		Encryption:    "none",
		Network:       "tcp",
		Security:      "none",
		FP:            "chrome",
		AllowInsecure: false,
	}
}

func queryFirst(params url.Values, key, def string) string {
	if vals, ok := params[key]; ok && len(vals) > 0 {
		return vals[0]
	}
	return def
}

func splitHostPortLoose(hostport string) (string, int) {
	hp := strings.TrimSpace(hostport)
	if strings.HasPrefix(hp, "[") {
		if end := strings.IndexByte(hp, ']'); end != -1 {
			host := hp[1:end]
			rest := hp[end+1:]
			port := 0
			if strings.HasPrefix(rest, ":") {
				if p, err := strconv.Atoi(rest[1:]); err == nil && p >= 0 {
					port = p
				}
			}
			return host, port
		}
	}
	if idx := strings.LastIndexByte(hp, ':'); idx != -1 {
		host := hp[:idx]
		if p, err := strconv.Atoi(hp[idx+1:]); err == nil && p >= 0 {
			return host, p
		}
		return host, 0
	}
	return hp, 0
}

func unescapePath(s string) string {
	if u, err := url.PathUnescape(s); err == nil {
		return u
	}
	return s
}

func parseAllowInsecure(params url.Values) bool {
	v := strings.ToLower(queryFirst(params, "allowInsecure", queryFirst(params, "insecure", "")))
	return v == "1" || v == "true"
}

func parseHostPortAndUser(u *url.URL) (host string, port int, user string) {
	host = u.Hostname()
	if ps := u.Port(); ps != "" {
		if p, err := strconv.Atoi(ps); err == nil {
			port = p
		}
	}
	if host == "" || port <= 0 {
		hp := u.Host
		if idx := strings.LastIndexByte(hp, '@'); idx != -1 {
			hp = hp[idx+1:]
		}
		host, port = splitHostPortLoose(hp)
	}
	if u.User != nil {
		user = u.User.Username()
	}
	return host, port, user
}

// ParseVLESSURI parses a vless:// URI into a normalized db.Server.
func ParseVLESSURI(line string) *db.Server {
	s := strings.TrimSpace(line)
	if !strings.HasPrefix(strings.ToLower(s), "vless://") {
		return nil
	}
	rawMain, rawFrag, _ := strings.Cut(s, "#")
	u, err := url.Parse(rawMain)
	if err != nil {
		return nil
	}
	host, port, user := parseHostPortAndUser(u)
	params, _ := url.ParseQuery(u.RawQuery)
	remarks := strings.TrimSpace(unescapePath(rawFrag))
	srv := baseServer("vless", host, port, remarks)
	srv.UUID = user
	enc := queryFirst(params, "encryption", "none")
	if enc == "" {
		enc = "none"
	}
	srv.Encryption = enc
	srv.Flow = queryFirst(params, "flow", "")
	netType := strings.ToLower(queryFirst(params, "type", "tcp"))
	if netType == "" {
		netType = "tcp"
	}
	srv.Network = netType
	sec := strings.ToLower(queryFirst(params, "security", "none"))
	if sec == "" {
		sec = "none"
	}
	srv.Security = sec
	sni := queryFirst(params, "sni", "")
	if sni == "" {
		sni = host
	}
	srv.SNI = sni
	srv.ALPN = queryFirst(params, "alpn", "")
	fp := queryFirst(params, "fp", "chrome")
	if fp == "" {
		fp = "chrome"
	}
	srv.FP = fp
	srv.PBK = queryFirst(params, "pbk", "")
	srv.SID = queryFirst(params, "sid", "")
	srv.SPX = queryFirst(params, "spx", "")
	srv.Path = queryFirst(params, "path", "")
	srv.Host = queryFirst(params, "host", "")
	srv.Mode = queryFirst(params, "mode", "")
	sn := queryFirst(params, "serviceName", "")
	if sn == "" {
		sn = queryFirst(params, "service_name", "")
	}
	srv.ServiceName = sn
	srv.Authority = queryFirst(params, "authority", "")
	srv.Extra = queryFirst(params, "extra", "")
	srv.AllowInsecure = parseAllowInsecure(params)
	return &srv
}

// ParseTrojanURI parses a trojan:// URI into a normalized db.Server.
func ParseTrojanURI(line string) *db.Server {
	s := strings.TrimSpace(line)
	if !strings.HasPrefix(strings.ToLower(s), "trojan://") {
		return nil
	}
	rawMain, rawFrag, _ := strings.Cut(s, "#")
	u, err := url.Parse(rawMain)
	if err != nil {
		return nil
	}
	host, port, user := parseHostPortAndUser(u)
	params, _ := url.ParseQuery(u.RawQuery)
	remarks := strings.TrimSpace(unescapePath(rawFrag))
	srv := baseServer("trojan", host, port, remarks)
	srv.UUID = user
	netType := strings.ToLower(queryFirst(params, "type", "tcp"))
	if netType == "" {
		netType = "tcp"
	}
	srv.Network = netType
	sec := strings.ToLower(queryFirst(params, "security", "tls"))
	if sec == "" {
		sec = "tls"
	}
	srv.Security = sec
	sni := queryFirst(params, "sni", "")
	if sni == "" {
		sni = queryFirst(params, "peer", "")
	}
	if sni == "" {
		sni = host
	}
	srv.SNI = sni
	srv.ALPN = queryFirst(params, "alpn", "")
	fp := queryFirst(params, "fp", "chrome")
	if fp == "" {
		fp = "chrome"
	}
	srv.FP = fp
	srv.PBK = queryFirst(params, "pbk", "")
	srv.SID = queryFirst(params, "sid", "")
	srv.SPX = queryFirst(params, "spx", "")
	srv.Path = queryFirst(params, "path", "")
	srv.Host = queryFirst(params, "host", "")
	srv.Mode = queryFirst(params, "mode", "")
	sn := queryFirst(params, "serviceName", "")
	if sn == "" {
		sn = queryFirst(params, "service_name", "")
	}
	srv.ServiceName = sn
	srv.Authority = queryFirst(params, "authority", "")
	srv.AllowInsecure = parseAllowInsecure(params)
	return &srv
}

// ParseSSURI parses a ss:// URI (both SIP002 and legacy base64 formats).
func ParseSSURI(line string) *db.Server {
	s := strings.TrimSpace(line)
	if !strings.HasPrefix(strings.ToLower(s), "ss://") {
		return nil
	}
	rest := s[5:]
	remarks := ""
	if idx := strings.IndexByte(rest, '#'); idx != -1 {
		remarks = strings.TrimSpace(unescapePath(rest[idx+1:]))
		rest = rest[:idx]
	}
	if idx := strings.IndexByte(rest, '?'); idx != -1 {
		rest = rest[:idx]
	}
	var method, password, host string
	var port int
	if idx := strings.LastIndexByte(rest, '@'); idx != -1 {
		userinfo, hostport := rest[:idx], rest[idx+1:]
		host, port = splitHostPortLoose(hostport)
		ui := unescapePath(userinfo)
		if !strings.Contains(ui, ":") {
			dec, err := b64Decode(ui)
			if err != nil {
				return nil
			}
			ui = dec
		}
		if m, p, ok := strings.Cut(ui, ":"); ok {
			method, password = m, p
		}
	} else {
		dec, err := b64Decode(rest)
		if err != nil {
			return nil
		}
		at := strings.LastIndexByte(dec, '@')
		if at == -1 {
			return nil
		}
		userinfo, hostport := dec[:at], dec[at+1:]
		host, port = splitHostPortLoose(hostport)
		if m, p, ok := strings.Cut(userinfo, ":"); ok {
			method, password = m, p
		}
	}
	if host == "" || port <= 0 {
		return nil
	}
	srv := baseServer("shadowsocks", host, port, remarks)
	srv.Method = strings.TrimSpace(method)
	srv.UUID = password
	return &srv
}

func jsonString(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(x)
	default:
		return fmt.Sprint(x)
	}
}

// ParseVMessURI parses a base64-encoded JSON vmess:// URI.
func ParseVMessURI(line string) *db.Server {
	s := strings.TrimSpace(line)
	if !strings.HasPrefix(strings.ToLower(s), "vmess://") {
		return nil
	}
	dec, err := b64Decode(s[8:])
	if err != nil {
		return nil
	}
	var data map[string]any
	if err := json.Unmarshal([]byte(dec), &data); err != nil || data == nil {
		return nil
	}
	host := strings.TrimSpace(jsonString(data["add"]))
	port := 0
	if ps := strings.TrimSpace(jsonString(data["port"])); ps != "" {
		if p, err := strconv.Atoi(ps); err == nil {
			port = p
		}
	}
	remarks := strings.TrimSpace(jsonString(data["ps"]))
	srv := baseServer("vmess", host, port, remarks)
	srv.UUID = jsonString(data["id"])
	enc := jsonString(data["scy"])
	if enc == "" {
		enc = "auto"
	}
	srv.Encryption = enc
	netType := strings.ToLower(jsonString(data["net"]))
	if netType == "" {
		netType = "tcp"
	}
	srv.Network = netType
	tls := strings.ToLower(jsonString(data["tls"]))
	if tls == "" {
		tls = "none"
	}
	srv.Security = tls
	sni := jsonString(data["sni"])
	if sni == "" {
		sni = jsonString(data["host"])
	}
	if sni == "" {
		sni = host
	}
	srv.SNI = sni
	srv.ALPN = jsonString(data["alpn"])
	fp := jsonString(data["fp"])
	if fp == "" {
		fp = "chrome"
	}
	srv.FP = fp
	srv.Path = jsonString(data["path"])
	srv.Host = jsonString(data["host"])
	srv.Mode = jsonString(data["type"])
	return &srv
}

// ParseURI dispatches a single proxy URI line to the matching protocol parser.
func ParseURI(line string) *db.Server {
	s := strings.TrimSpace(line)
	if s == "" || strings.HasPrefix(s, "#") {
		return nil
	}
	low := strings.ToLower(s)
	switch {
	case strings.HasPrefix(low, "vless://"):
		return ParseVLESSURI(s)
	case strings.HasPrefix(low, "trojan://"):
		return ParseTrojanURI(s)
	case strings.HasPrefix(low, "ss://"):
		return ParseSSURI(s)
	case strings.HasPrefix(low, "vmess://"):
		return ParseVMessURI(s)
	default:
		return nil
	}
}

// ParseSubBody parses a subscription response body (plain URI list or base64-encoded).
func ParseSubBody(body string) []db.Server {
	text := strings.TrimSpace(body)
	if text == "" {
		return nil
	}
	lines := nonEmptyTrimmedLines(text)
	hasScheme := false
	for _, ln := range lines {
		if strings.Contains(ln, "://") {
			hasScheme = true
			break
		}
	}
	if !hasScheme {
		if dec, err := b64Decode(strings.Join(lines, "")); err == nil {
			lines = nonEmptyTrimmedLines(dec)
		}
	}
	var servers []db.Server
	for _, ln := range lines {
		if srv := ParseURI(ln); srv != nil {
			servers = append(servers, *srv)
		}
	}
	return servers
}

func nonEmptyTrimmedLines(s string) []string {
	var out []string
	for _, raw := range strings.Split(s, "\n") {
		ln := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if ln != "" {
			out = append(out, ln)
		}
	}
	return out
}
