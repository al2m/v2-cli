package core

import (
	"net/netip"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/net/idna"

	"github.com/al2m/v2-cli/internal/db"
)

var (
	domainLabelRe  = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	appsSplitRe    = regexp.MustCompile(`[,;\r\n]+`)
	targetsSplitRe = regexp.MustCompile(`[,;\s]+`)
	urlSchemeRe    = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*://`)
	urlStopRe      = regexp.MustCompile(`[/\?#]`)
)

func dedupStrings(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	var out []string
	for _, it := range items {
		if it == "" {
			continue
		}
		if _, ok := seen[it]; ok {
			continue
		}
		seen[it] = struct{}{}
		out = append(out, it)
	}
	return out
}

func isProcessPath(s string) bool {
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, `\\`) {
		return true
	}
	if len(s) >= 3 && ((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z')) && s[1] == ':' && (s[2] == '\\' || s[2] == '/') {
		return true
	}
	return false
}

// ParseApps splits an apps string into deduplicated (processNames, processPaths).
func ParseApps(raw string) ([]string, []string) {
	var names, paths []string
	for _, tok := range appsSplitRe.Split(raw, -1) {
		s := strings.TrimSpace(tok)
		if s == "" {
			continue
		}
		if isProcessPath(s) {
			paths = append(paths, s)
		} else {
			names = append(names, s)
		}
	}
	return dedupStrings(names), dedupStrings(paths)
}

func stripURL(tok string) string {
	s := strings.TrimSpace(tok)
	s = urlSchemeRe.ReplaceAllString(s, "")
	s = urlStopRe.Split(s, 2)[0]
	if strings.HasPrefix(s, "[") {
		if idx := strings.IndexByte(s, ']'); idx != -1 {
			return s[1:idx]
		}
	}
	if strings.Count(s, ":") == 1 {
		host, port, _ := strings.Cut(s, ":")
		allDigits := len(port) > 0
		for _, r := range port {
			if !unicode.IsDigit(r) {
				allDigits = false
				break
			}
		}
		if allDigits {
			s = host
		}
	}
	return strings.TrimRight(s, ".")
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func encodeDomain(dom string, allowSingle bool) string {
	s := strings.ToLower(strings.Trim(strings.TrimSpace(dom), "."))
	if s == "" || len(s) > 253 {
		return ""
	}
	enc, err := idna.Lookup.ToASCII(s)
	if err != nil {
		return ""
	}
	enc = strings.ToLower(enc)
	if enc == "" || len(enc) > 253 {
		return ""
	}
	labels := strings.Split(enc, ".")
	if !allowSingle && len(labels) < 2 {
		return ""
	}
	for _, lbl := range labels {
		if !domainLabelRe.MatchString(lbl) {
			return ""
		}
	}
	if isAllDigits(labels[len(labels)-1]) {
		return ""
	}
	return enc
}

func parseIPOrCIDR(s string) (string, bool) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked().String(), true
	}
	if a, err := netip.ParseAddr(s); err == nil {
		if a.Is4() {
			return a.String() + "/32", true
		}
		return a.String() + "/128", true
	}
	return "", false
}

// ParseTargets classifies targets into deduplicated (domainSuffixes, exactDomains, ipCIDRs).
func ParseTargets(raw string) ([]string, []string, []string) {
	var suffixes, exacts, cidrs []string
	for _, tok := range targetsSplitRe.Split(raw, -1) {
		s := strings.TrimSpace(tok)
		if s == "" {
			continue
		}
		if strings.HasPrefix(strings.ToLower(s), "full:") {
			if dom := encodeDomain(stripURL(s[5:]), true); dom != "" {
				exacts = append(exacts, dom)
			}
			continue
		}
		if c, ok := parseIPOrCIDR(s); ok {
			cidrs = append(cidrs, c)
			continue
		}
		cleaned := stripURL(s)
		if cleaned == "" {
			continue
		}
		if c, ok := parseIPOrCIDR(cleaned); ok {
			cidrs = append(cidrs, c)
			continue
		}
		switch {
		case strings.HasPrefix(cleaned, "*."):
			rest := cleaned[2:]
			for strings.HasPrefix(rest, "*.") {
				rest = rest[2:]
			}
			if dom := encodeDomain(rest, true); dom != "" {
				if !strings.Contains(dom, ".") {
					suffixes = append(suffixes, "."+dom)
				} else {
					suffixes = append(suffixes, dom)
				}
			}
		case strings.HasPrefix(cleaned, "."):
			if dom := encodeDomain(cleaned[1:], true); dom != "" {
				suffixes = append(suffixes, "."+dom)
			}
		default:
			if dom := encodeDomain(cleaned, false); dom != "" {
				suffixes = append(suffixes, dom)
			}
		}
	}
	return dedupStrings(suffixes), dedupStrings(exacts), dedupStrings(cidrs)
}

// BuildSingboxBypassRules builds strict OR-semantics route & DNS rules mirroring exception priority.
func BuildSingboxBypassRules(profile *db.BypassProfile) (routeRules []map[string]any, dnsRules []map[string]any, routeFinal, dnsFinal string) {
	if profile == nil || (profile.Mode != "tunnel" && profile.Mode != "direct") {
		return nil, nil, "proxy", "remote-dns-1"
	}
	if profile.Mode == "tunnel" {
		routeFinal = "proxy"
		dnsFinal = "remote-dns-1"
	} else {
		routeFinal = "direct"
		dnsFinal = "direct-dns-1"
	}
	for _, exc := range profile.Exceptions {
		out := "proxy"
		if strings.ToLower(exc.Action) == "direct" {
			out = "direct"
		}
		procNames, procPaths := ParseApps(exc.Apps)
		domSfx, domExact, ipCIDRs := ParseTargets(exc.Targets)

		if len(procNames) > 0 {
			routeRules = append(routeRules, map[string]any{"process_name": procNames, "outbound": out})
		}
		if len(procPaths) > 0 {
			routeRules = append(routeRules, map[string]any{"process_path": procPaths, "outbound": out})
		}
		if len(domSfx) > 0 {
			routeRules = append(routeRules, map[string]any{"domain_suffix": domSfx, "outbound": out})
		}
		if len(domExact) > 0 {
			routeRules = append(routeRules, map[string]any{"domain": domExact, "outbound": out})
		}
		if len(ipCIDRs) > 0 {
			routeRules = append(routeRules, map[string]any{"ip_cidr": ipCIDRs, "outbound": out})
		}

		targetDNS := "remote-dns-1"
		if out == "direct" {
			targetDNS = "direct-dns-1"
		}
		if len(domSfx) > 0 {
			dnsRules = append(dnsRules, map[string]any{"domain_suffix": domSfx, "server": targetDNS})
		}
		if len(domExact) > 0 {
			dnsRules = append(dnsRules, map[string]any{"domain": domExact, "server": targetDNS})
		}
		if len(procNames) > 0 {
			dnsRules = append(dnsRules, map[string]any{"process_name": procNames, "server": targetDNS})
		}
		if len(procPaths) > 0 {
			dnsRules = append(dnsRules, map[string]any{"process_path": procPaths, "server": targetDNS})
		}
	}
	return routeRules, dnsRules, routeFinal, dnsFinal
}
