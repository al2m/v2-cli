package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/mattn/go-runewidth"

	"github.com/al2m/v2-cli/internal/db"
)

// SpinnerFrames matches the Python curses spinner characters.
var SpinnerFrames = []string{"|", "/", "-", "\\"}

// Styles defines the Lipgloss styles with transparent terminal background (matching curses default colors).
type Styles struct {
	Ok     lipgloss.Style
	Err    lipgloss.Style
	Warn   lipgloss.Style
	Hdr    lipgloss.Style
	Mag    lipgloss.Style
	Blu    lipgloss.Style
	Dim    lipgloss.Style
	Hint   lipgloss.Style
	Bold   lipgloss.Style
	Sel    lipgloss.Style
	Box    lipgloss.Style
	Slices []lipgloss.Style
}

// DefaultStyles builds the terminal color palette without setting an opaque canvas background.
func DefaultStyles() Styles {
	ok := lipgloss.NewStyle().Foreground(lipgloss.Color("2")).Bold(true)
	errS := lipgloss.NewStyle().Foreground(lipgloss.Color("1")).Bold(true)
	warn := lipgloss.NewStyle().Foreground(lipgloss.Color("3")).Bold(true)
	hdr := lipgloss.NewStyle().Foreground(lipgloss.Color("6")).Bold(true)
	mag := lipgloss.NewStyle().Foreground(lipgloss.Color("5")).Bold(true)
	blu := lipgloss.NewStyle().Foreground(lipgloss.Color("4")).Bold(true)
	dim := lipgloss.NewStyle().Faint(true)
	sel := lipgloss.NewStyle().Reverse(true).Bold(true)
	return Styles{
		Ok:     ok,
		Err:    errS,
		Warn:   warn,
		Hdr:    hdr,
		Mag:    mag,
		Blu:    blu,
		Dim:    dim,
		Hint:   dim,
		Bold:   lipgloss.NewStyle().Bold(true),
		Sel:    sel,
		Box:    lipgloss.NewStyle(),
		Slices: []lipgloss.Style{ok, hdr, warn, mag, blu, errS},
	}
}

func charWidth(r rune) int {
	if r == 0xfe0f || r == 0xfe0e || r == 0x200d {
		return 0
	}
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	if r >= 0x1F1E6 && r <= 0x1F1FF {
		return 1
	}
	if (r >= 0x1F300 && r <= 0x1FAFF) || (r >= 0x2600 && r <= 0x27BF) {
		return 2
	}
	return runewidth.RuneWidth(r)
}

// DispWidth returns terminal display width in cells.
func DispWidth(text string) int {
	w := 0
	for _, r := range text {
		w += charWidth(r)
	}
	return w
}

// ClipText trims text to fit within maxW terminal columns, appending "…" when truncated.
func ClipText(text string, maxW int) string {
	s := strings.ReplaceAll(strings.ReplaceAll(text, "\r", ""), "\n", " ")
	if maxW <= 0 {
		return ""
	}
	if DispWidth(s) <= maxW {
		return s
	}
	limit := maxW
	if maxW > 1 {
		limit = maxW - 1
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		cw := charWidth(r)
		if w+cw > limit {
			break
		}
		b.WriteRune(r)
		w += cw
	}
	if maxW > 1 {
		b.WriteRune('…')
	}
	return b.String()
}

// PadRight pads text with spaces to exactly width display cells (clipping if wider).
func PadRight(text string, width int) string {
	if width <= 0 {
		return ""
	}
	clipped := ClipText(text, width)
	pad := width - DispWidth(clipped)
	if pad > 0 {
		return clipped + strings.Repeat(" ", pad)
	}
	return clipped
}

// FmtBytes formats byte counts identically to Python widgets.fmt_bytes.
func FmtBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	val := float64(n)
	units := []string{"B", "KB", "MB", "GB", "TB"}
	for _, unit := range units {
		if val < 1024.0 || unit == "TB" {
			if unit == "GB" || unit == "TB" {
				return fmt.Sprintf("%.1f%s", val, unit)
			}
			return fmt.Sprintf("%.0f%s", val, unit)
		}
		val /= 1024.0
	}
	return "0B"
}

// FmtDate formats a Unix timestamp as YYYY-MM-DD (or YYYY-MM-DD HH:MM).
func FmtDate(ts int64, withTime bool) string {
	if ts <= 0 {
		return "—"
	}
	t := time.Unix(ts, 0)
	if withTime {
		return t.Format("2006-01-02 15:04")
	}
	return t.Format("2006-01-02")
}

// IsSelectable reports whether a server row is selectable (not a header).
func IsSelectable(s db.Server) bool {
	return !s.IsHeader
}

// FirstSelectable returns the index of the first non-header server, or 0.
func FirstSelectable(servers []db.Server) int {
	for i, s := range servers {
		if IsSelectable(s) {
			return i
		}
	}
	return 0
}

// MoveSel moves selection by delta steps skipping header rows.
func MoveSel(servers []db.Server, cur, delta int) int {
	if len(servers) == 0 {
		return 0
	}
	step := 1
	count := delta
	if delta < 0 {
		step = -1
		count = -delta
	}
	if count == 0 {
		count = 1
	}
	idx := cur
	if idx < 0 {
		idx = 0
	}
	if idx >= len(servers) {
		idx = len(servers) - 1
	}
	lastGood := idx
	if !IsSelectable(servers[idx]) {
		lastGood = FirstSelectable(servers)
	}
	for i := 0; i < count; i++ {
		nxt := idx + step
		found := -1
		for nxt >= 0 && nxt < len(servers) {
			if IsSelectable(servers[nxt]) {
				found = nxt
				break
			}
			nxt += step
		}
		if found < 0 {
			break
		}
		idx = found
		lastGood = found
	}
	return lastGood
}

// DrawBoxLines renders a bordered box with title and exact inner height/width as slice of strings.
func DrawBoxLines(w, h int, title string, lines []string, st Styles) []string {
	if h < 2 || w < 2 {
		return nil
	}
	innerW := w - 2
	top := "┌" + strings.Repeat("─", innerW) + "┐"
	if title != "" && innerW >= 3 {
		t := ClipText(" "+title+" ", innerW-1)
		tw := DispWidth(t)
		rem := innerW - tw - 1
		if rem < 0 {
			rem = 0
		}
		top = st.Box.Render("┌─") + st.Hdr.Render(t) + st.Box.Render(strings.Repeat("─", rem)+"┐")
	} else {
		top = st.Box.Render(top)
	}

	out := make([]string, 0, h)
	out = append(out, top)
	vBar := st.Box.Render("│")
	for row := 0; row < h-2; row++ {
		content := ""
		if row < len(lines) {
			content = lines[row]
		}
		vw := lipgloss.Width(content)
		if vw > innerW {
			content = ansi.Truncate(content, innerW, "")
			vw = lipgloss.Width(content)
		}
		if vw < innerW {
			content += strings.Repeat(" ", innerW-vw)
		}
		out = append(out, vBar+content+vBar)
	}
	out = append(out, st.Box.Render("└"+strings.Repeat("─", innerW)+"┘"))
	return out
}

// JoinHorizontalLines joins two equal-height line slices side by side.
func JoinHorizontalLines(left, right []string) []string {
	n := len(left)
	if len(right) > n {
		n = len(right)
	}
	out := make([]string, n)
	for i := 0; i < n; i++ {
		var l, r string
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		out[i] = l + r
	}
	return out
}

// OverlayBox replaces a centered region of baseLines with boxLines.
func OverlayBox(baseLines []string, totalW, totalH int, boxLines []string, boxW int) string {
	bh := len(boxLines)
	if bh == 0 || len(baseLines) == 0 {
		return strings.Join(baseLines, "\n")
	}
	by := (totalH - bh) / 2
	if by < 1 {
		by = 1
	}
	bx := (totalW - boxW) / 2
	if bx < 1 {
		bx = 1
	}
	out := make([]string, len(baseLines))
	copy(out, baseLines)
	for i, bl := range boxLines {
		row := by + i
		if row >= len(out) {
			break
		}
		leftPad := strings.Repeat(" ", bx)
		// Strip trailing area cleanly by replacing row with padded box line centered visually.
		// Using lipgloss.PlaceHorizontal avoids broken ANSI slices when overlaying.
		_ = leftPad
		out[row] = lipgloss.PlaceHorizontal(totalW, lipgloss.Center, bl)
	}
	return strings.Join(out, "\n")
}
