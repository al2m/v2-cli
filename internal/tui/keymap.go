// Package tui implements the Bubble Tea + Lipgloss terminal interface for v2c.
package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	gnomeSourceRe  = regexp.MustCompile(`\(\s*['"]xkb['"]\s*,\s*['"]([^'"]+)['"]\s*\)`)
	kdeLayoutRe    = regexp.MustCompile(`(?m)^\s*LayoutList\s*=\s*([^\n]+)`)
	setxkbLayoutRe = regexp.MustCompile(`(?im)^\s*layout:\s*([^\n]+)`)
	niriLayoutRe   = regexp.MustCompile(`layout\s+"([^"]+)"`)
	localectlRe    = regexp.MustCompile(`X11 Layout:\s*([^\n]+)`)

	xkbSectionRe = regexp.MustCompile(`(?s)((?:default\s+|hidden\s+|partial\s+|alphanumeric_keys\s+|modifier_keys\s+|keypad_keys\s+|function_keys\s+|alternate_group\s+)*xkb_symbols\s+"([^"]+)"\s*\{)`)
	xkbIncludeRe = regexp.MustCompile(`include\s+"([^"]+)"`)
	xkbKeyRe     = regexp.MustCompile(`key\s+<([A-Za-z0-9_]+)>\s*\{\s*\[([^\]]+)\]`)
	keysymDefRe  = regexp.MustCompile(`(?m)^#define\s+XK_([A-Za-z0-9_]+)\s+(0x[0-9a-fA-F]+)\s*(?:/\*\s*U\+([0-9a-fA-F]{4,6})\b)?`)
)

// Hooks for tests.
var (
	userHomeDirFn = os.UserHomeDir
	runCmdOutFn   = defaultRunCmdOut
	xkbBaseDir    = "/usr/share/X11/xkb/symbols"
	keysymDefPath = "/usr/include/X11/keysymdef.h"
)

func defaultRunCmdOut(name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	return string(out), err
}

func parseLayoutCSV(raw string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, part := range strings.Split(raw, ",") {
		code := strings.TrimSpace(part)
		if code == "" {
			continue
		}
		if _, ok := seen[code]; ok {
			continue
		}
		seen[code] = struct{}{}
		out = append(out, code)
	}
	return out
}

func parseGnomeSources(raw string) []string {
	seen := make(map[string]struct{})
	var out []string
	for _, m := range gnomeSourceRe.FindAllStringSubmatch(raw, -1) {
		code, _, _ := strings.Cut(m[1], "+")
		code = strings.TrimSpace(code)
		if code == "" {
			continue
		}
		if _, ok := seen[code]; ok {
			continue
		}
		seen[code] = struct{}{}
		out = append(out, code)
	}
	return out
}

func parseKDEKxkbrc(raw string) []string {
	m := kdeLayoutRe.FindStringSubmatch(raw)
	if len(m) < 2 {
		return nil
	}
	return parseLayoutCSV(m[1])
}

func parseSetxkbmapQuery(raw string) []string {
	m := setxkbLayoutRe.FindStringSubmatch(raw)
	if len(m) < 2 {
		return nil
	}
	return parseLayoutCSV(m[1])
}

// DetectXKBLayouts detects active XKB layouts across env, niri, GNOME, KDE, X11, or localectl.
func DetectXKBLayouts() []string {
	var foundSingle []string
	consider := func(ls []string) []string {
		if len(ls) >= 2 {
			return ls
		}
		if len(ls) > 0 && len(foundSingle) == 0 {
			foundSingle = ls
		}
		return nil
	}

	if env := strings.TrimSpace(os.Getenv("XKB_DEFAULT_LAYOUT")); env != "" {
		if multi := consider(parseLayoutCSV(env)); multi != nil {
			return multi
		}
	}

	home, _ := userHomeDirFn()
	if home != "" {
		if b, err := os.ReadFile(filepath.Join(home, ".config/niri/config.kdl")); err == nil {
			if m := niriLayoutRe.FindStringSubmatch(string(b)); len(m) >= 2 {
				if multi := consider(parseLayoutCSV(m[1])); multi != nil {
					return multi
				}
			}
		}
	}

	if out, err := runCmdOutFn("gsettings", "get", "org.gnome.desktop.input-sources", "sources"); err == nil {
		if multi := consider(parseGnomeSources(out)); multi != nil {
			return multi
		}
	}

	if home != "" {
		if b, err := os.ReadFile(filepath.Join(home, ".config/kxkbrc")); err == nil {
			if multi := consider(parseKDEKxkbrc(string(b))); multi != nil {
				return multi
			}
		}
	}

	if out, err := runCmdOutFn("setxkbmap", "-query"); err == nil {
		if multi := consider(parseSetxkbmapQuery(out)); multi != nil {
			return multi
		}
	}

	if out, err := runCmdOutFn("localectl", "status"); err == nil {
		if m := localectlRe.FindStringSubmatch(out); len(m) >= 2 {
			if multi := consider(parseLayoutCSV(m[1])); multi != nil {
				return multi
			}
		}
	}

	if len(foundSingle) > 0 {
		return foundSingle
	}
	return []string{"us"}
}

var (
	keysymMu    sync.Mutex
	keysymCache map[string]rune
	keysymTried bool
)

var builtinKeysyms = map[string]rune{
	// Common ASCII punctuation keysyms used in XKB symbols files
	"grave": '`', "asciitilde": '~', "minus": '-', "underscore": '_',
	"equal": '=', "plus": '+', "bracketleft": '[', "braceleft": '{',
	"bracketright": ']', "braceright": '}', "backslash": '\\', "bar": '|',
	"semicolon": ';', "colon": ':', "apostrophe": '\'', "quotedbl": '"',
	"comma": ',', "less": '<', "period": '.', "greater": '>',
	"slash": '/', "question": '?', "exclam": '!', "at": '@',
	"numbersign": '#', "dollar": '$', "percent": '%', "asciicircum": '^',
	"ampersand": '&', "asterisk": '*', "parenleft": '(', "parenright": ')',
	// Cyrillic keysyms (Russian / Ukrainian / Belarusian layouts)
	"Cyrillic_a": 'а', "Cyrillic_be": 'б', "Cyrillic_ve": 'в', "Cyrillic_ghe": 'г',
	"Cyrillic_de": 'д', "Cyrillic_ie": 'е', "Cyrillic_io": 'ё', "Cyrillic_zhe": 'ж',
	"Cyrillic_ze": 'з', "Cyrillic_i": 'и', "Cyrillic_shorti": 'й', "Cyrillic_ka": 'к',
	"Cyrillic_el": 'л', "Cyrillic_em": 'м', "Cyrillic_en": 'н', "Cyrillic_o": 'о',
	"Cyrillic_pe": 'п', "Cyrillic_er": 'р', "Cyrillic_es": 'с', "Cyrillic_te": 'т',
	"Cyrillic_u": 'у', "Cyrillic_ef": 'ф', "Cyrillic_ha": 'х', "Cyrillic_tse": 'ц',
	"Cyrillic_che": 'ч', "Cyrillic_sha": 'ш', "Cyrillic_shcha": 'щ', "Cyrillic_hardsign": 'ъ',
	"Cyrillic_yeru": 'ы', "Cyrillic_softsign": 'ь', "Cyrillic_e": 'э', "Cyrillic_yu": 'ю',
	"Cyrillic_ya": 'я',
	"Cyrillic_A": 'А', "Cyrillic_BE": 'Б', "Cyrillic_VE": 'В', "Cyrillic_GHE": 'Г',
	"Cyrillic_DE": 'Д', "Cyrillic_IE": 'Е', "Cyrillic_IO": 'Ё', "Cyrillic_ZHE": 'Ж',
	"Cyrillic_ZE": 'З', "Cyrillic_I": 'И', "Cyrillic_SHORTI": 'Й', "Cyrillic_KA": 'К',
	"Cyrillic_EL": 'Л', "Cyrillic_EM": 'М', "Cyrillic_EN": 'Н', "Cyrillic_O": 'О',
	"Cyrillic_PE": 'П', "Cyrillic_ER": 'Р', "Cyrillic_ES": 'С', "Cyrillic_TE": 'Т',
	"Cyrillic_U": 'У', "Cyrillic_EF": 'Ф', "Cyrillic_HA": 'Х', "Cyrillic_TSE": 'Ц',
	"Cyrillic_CHE": 'Ч', "Cyrillic_SHA": 'Ш', "Cyrillic_SHCHA": 'Щ', "Cyrillic_HARDSIGN": 'Ъ',
	"Cyrillic_YERU": 'Ы', "Cyrillic_SOFTSIGN": 'Ь', "Cyrillic_E": 'Э', "Cyrillic_YU": 'Ю',
	"Cyrillic_YA": 'Я',
	"Ukrainian_i": 'і', "Ukrainian_I": 'І', "Ukrainian_yi": 'ї', "Ukrainian_YI": 'Ї',
	"Ukrainian_ie": 'є', "Ukrainian_IE": 'Є', "Ukrainian_ghe_with_upturn": 'ґ', "Ukrainian_GHE_WITH_UPTURN": 'Ґ',
	"Byelorussian_shortu": 'ў', "Byelorussian_SHORTU": 'Ў',
}

func loadKeysymTable() map[string]rune {
	keysymMu.Lock()
	defer keysymMu.Unlock()
	if keysymTried {
		return keysymCache
	}
	keysymTried = true
	table := make(map[string]rune, len(builtinKeysyms)+2048)
	for k, v := range builtinKeysyms {
		table[k] = v
	}
	data, err := os.ReadFile(keysymDefPath)
	if err == nil {
		for _, m := range keysymDefRe.FindAllStringSubmatch(string(data), -1) {
			name := m[1]
			if m[3] != "" {
				if cp, err := strconv.ParseUint(m[3], 16, 32); err == nil {
					table[name] = rune(cp)
					continue
				}
			}
			if strings.HasPrefix(strings.ToLower(m[2]), "0x") {
				if val, err := strconv.ParseUint(m[2][2:], 16, 32); err == nil {
					if (val >= 0x20 && val <= 0x7e) || (val >= 0xa0 && val <= 0xff) {
						table[name] = rune(val)
					} else if val >= 0x01000000 && val <= 0x0110ffff {
						table[name] = rune(val - 0x01000000)
					}
				}
			}
		}
	}
	keysymCache = table
	return table
}

func keysymToRune(sym string, table map[string]rune) (rune, bool) {
	s := strings.TrimSpace(sym)
	if s == "" || s == "NoSymbol" || s == "VoidSymbol" {
		return 0, false
	}
	if len(s) == 1 {
		r := rune(s[0])
		if r >= 0x20 && r < 0x7f {
			return r, true
		}
	}
	if strings.HasPrefix(s, "U") && len(s) >= 5 && len(s) <= 7 {
		if cp, err := strconv.ParseUint(s[1:], 16, 32); err == nil {
			return rune(cp), true
		}
	}
	if table != nil {
		if r, ok := table[s]; ok {
			return r, true
		}
	}
	return 0, false
}

type xkbSection struct {
	isDefault bool
	body      string
}

func parseXKBFile(path string) map[string]xkbSection {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	// Strip // comments line by line so braces inside comments do not confuse parsing.
	lines := strings.Split(string(data), "\n")
	for i, ln := range lines {
		if idx := strings.Index(ln, "//"); idx >= 0 {
			lines[i] = ln[:idx]
		}
	}
	src := strings.Join(lines, "\n")
	locs := xkbSectionRe.FindAllStringSubmatchIndex(src, -1)
	out := make(map[string]xkbSection, len(locs))
	for _, loc := range locs {
		header := src[loc[2]:loc[3]]
		name := src[loc[4]:loc[5]]
		openBrace := loc[1] - 1
		depth := 0
		end := -1
		for i := openBrace; i < len(src); i++ {
			switch src[i] {
			case '{':
				depth++
			case '}':
				depth--
				if depth == 0 {
					end = i
				}
			}
			if end >= 0 {
				break
			}
		}
		if end > openBrace {
			out[name] = xkbSection{
				isDefault: strings.Contains(header, "default"),
				body:      src[openBrace+1 : end],
			}
		}
	}
	return out
}

func resolveXKBSymbols(spec string, visited map[string]bool, out map[string][2]string) {
	if visited[spec] {
		return
	}
	visited[spec] = true

	layout := spec
	variant := ""
	if l, rest, ok := strings.Cut(spec, "("); ok {
		layout = strings.TrimSpace(l)
		variant = strings.TrimSuffix(strings.TrimSpace(rest), ")")
	}
	layout = strings.TrimSpace(layout)
	if layout == "" || strings.ContainsAny(layout, "/\\.") {
		return
	}
	sections := parseXKBFile(filepath.Join(xkbBaseDir, layout))
	if len(sections) == 0 {
		return
	}
	var sec xkbSection
	var found bool
	if variant != "" {
		sec, found = sections[variant]
	} else {
		for _, s := range sections {
			if s.isDefault {
				sec = s
				found = true
				break
			}
		}
		if !found {
			sec, found = sections["basic"]
		}
		if !found {
			for _, s := range sections {
				sec = s
				found = true
				break
			}
		}
	}
	if !found {
		return
	}

	for _, m := range xkbIncludeRe.FindAllStringSubmatch(sec.body, -1) {
		resolveXKBSymbols(strings.TrimSpace(m[1]), visited, out)
	}
	for _, m := range xkbKeyRe.FindAllStringSubmatch(sec.body, -1) {
		kc := m[1]
		parts := strings.Split(m[2], ",")
		var syms [2]string
		if len(parts) >= 1 {
			syms[0] = strings.TrimSpace(parts[0])
		}
		if len(parts) >= 2 {
			syms[1] = strings.TrimSpace(parts[1])
		}
		if prev, exists := out[kc]; exists {
			if syms[0] == "" || syms[0] == "NoSymbol" {
				syms[0] = prev[0]
			}
			if syms[1] == "" || syms[1] == "NoSymbol" {
				syms[1] = prev[1]
			}
		}
		out[kc] = syms
	}
}

// BuildLayoutMap maps secondary-layout Unicode characters back to ASCII base-layout chars
// dynamically using system XKB symbol files and keysymdef.h (zero CGO, zero hardcoded tables).
func BuildLayoutMap(layouts []string) map[string]string {
	var ls []string
	if layouts != nil {
		ls = parseLayoutCSV(strings.Join(layouts, ","))
	} else {
		ls = DetectXKBLayouts()
	}
	if len(ls) < 2 {
		return map[string]string{}
	}
	table := loadKeysymTable()
	if len(table) == 0 {
		return map[string]string{}
	}

	baseIdx := 0
	for i, code := range ls {
		if code == "us" {
			baseIdx = i
			break
		}
	}

	baseKeys := make(map[string][2]string)
	resolveXKBSymbols(ls[baseIdx], map[string]bool{}, baseKeys)
	if len(baseKeys) == 0 {
		return map[string]string{}
	}

	mapping := make(map[string]string)
	for i, code := range ls {
		if i == baseIdx {
			continue
		}
		otherKeys := make(map[string][2]string)
		resolveXKBSymbols(code, map[string]bool{}, otherKeys)
		for kc, bSyms := range baseKeys {
			oSyms, ok := otherKeys[kc]
			if !ok {
				continue
			}
			for lvl := 0; lvl < 2; lvl++ {
				bRune, bOK := keysymToRune(bSyms[lvl], table)
				if !bOK || bRune < 0x20 || bRune >= 0x80 {
					continue
				}
				oRune, oOK := keysymToRune(oSyms[lvl], table)
				if !oOK || oRune < 0x80 {
					continue
				}
				k := string(oRune)
				if _, exists := mapping[k]; !exists {
					mapping[k] = string(bRune)
				}
			}
		}
	}
	return mapping
}

// NormalizeKey maps a single-character hotkey press back to the ASCII base layout.
func NormalizeKey(ch string, layoutMap map[string]string) string {
	runes := []rune(ch)
	if len(runes) != 1 || len(layoutMap) == 0 {
		return ch
	}
	if mapped, ok := layoutMap[ch]; ok {
		return mapped
	}
	return ch
}
