package tui

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/al2m/v2-cli/internal/db"
	"github.com/al2m/v2-cli/internal/subs"
)

const maxDonutSlices = 6

type donutSlice struct {
	label string
	val   int64
	style lipgloss.Style
}

func makeBar(ratio float64, width int) string {
	if width < 1 {
		width = 1
	}
	if ratio < 0 {
		ratio = 0
	}
	if ratio > 1 {
		ratio = 1
	}
	filled := int(math.Round(ratio * float64(width)))
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

func renderDonutLines(h, w int, slices []donutSlice, total int64, st Styles) []string {
	if h < 5 || w < 10 || total <= 0 {
		return nil
	}
	cy := float64(h-1) / 2.0
	cx := float64(w-1) / 2.0
	rOut := math.Min(float64(h-1)/2.0-0.5, float64(w-1)/4.0-0.5)
	if rOut < 2.2 {
		rOut = 2.2
	}
	rIn := rOut * 0.48

	type bound struct {
		lo, hi float64
		style  lipgloss.Style
	}
	bounds := make([]bound, 0, len(slices))
	acc := 0.0
	for _, sl := range slices {
		if sl.val <= 0 {
			continue
		}
		frac := float64(sl.val) / float64(total)
		bounds = append(bounds, bound{lo: acc, hi: acc + frac, style: sl.style})
		acc += frac
	}

	twoPi := 2.0 * math.Pi
	lbl := FmtBytes(total)
	lblW := DispWidth(lbl)
	showLbl := rIn >= 1.8 && lblW < int(rIn*4)
	lblRow := int(math.Round(cy))
	lblCol := int(math.Round(cx - float64(lblW)/2.0))

	lines := make([]string, h)
	for row := 0; row < h; row++ {
		dy := float64(row) - cy
		var b strings.Builder
		col := 0
		for col < w {
			if showLbl && row == lblRow && col == lblCol && col+lblW <= w {
				b.WriteString(st.Bold.Render(lbl))
				col += lblW
				continue
			}
			dx := (float64(col) - cx) / 2.0
			dist := math.Hypot(dx, dy)
			if dist >= rIn && dist <= rOut {
				ang := math.Mod(math.Atan2(dy, dx)+math.Pi/2.0, twoPi)
				if ang < 0 {
					ang += twoPi
				}
				frac := ang / twoPi
				style := st.Dim
				for _, bd := range bounds {
					if frac >= bd.lo && frac <= bd.hi {
						style = bd.style
						break
					}
				}
				b.WriteString(style.Render("█"))
			} else {
				b.WriteByte(' ')
			}
			col++
		}
		lines[row] = b.String()
	}
	return lines
}

// RenderStatsView renders the 2-pane traffic statistics overlay.
func RenderStatsView(w, h int, subList []subs.Subscription, appRows []db.AppTraffic, upBPS, downBPS float64, st Styles, confirmClear bool) string {
	if h < 10 || w < 40 {
		return st.Warn.Render("Увеличьте окно терминала (>=40x10)")
	}

	header := " " + st.Hdr.Render("v2c") + "  │  Статистика трафика"
	if upBPS > 0 || downBPS > 0 {
		spd := fmt.Sprintf("  │  ↑ %s/s  ↓ %s/s", FmtBytes(int64(upBPS)), FmtBytes(int64(downBPS)))
		header += st.Ok.Render(spd)
	}
	header = PadANSI(header, w)

	bodyH := h - 2
	leftW := int(float64(w) * 0.52)
	if leftW < 24 {
		leftW = 24
	}
	if leftW > w-22 {
		leftW = w - 22
	}
	rightW := w - leftW

	ordered := make([]db.AppTraffic, len(appRows))
	copy(ordered, appRows)
	sort.Slice(ordered, func(i, j int) bool {
		return ordered[i].UpBytes+ordered[i].DownBytes > ordered[j].UpBytes+ordered[j].DownBytes
	})
	var totalAll int64
	for _, r := range ordered {
		totalAll += r.UpBytes + r.DownBytes
	}

	// Left pane: app list
	innerL := leftW - 4
	if innerL < 4 {
		innerL = 4
	}
	leftLines := make([]string, 0, bodyH-2)
	if len(ordered) == 0 || totalAll <= 0 {
		leftLines = append(leftLines,
			"",
			" "+st.Dim.Render(ClipText("Включите TUN через v2c [o], чтобы", innerL)),
			" "+st.Dim.Render(ClipText("собирать трафик по приложениям.", innerL)),
		)
	} else {
		limit := bodyH - 2
		if limit < 1 {
			limit = 1
		}
		if len(ordered) < limit {
			limit = len(ordered)
		}
		for i := 0; i < limit; i++ {
			r := ordered[i]
			tot := r.UpBytes + r.DownBytes
			pct := 0.0
			if totalAll > 0 {
				pct = float64(tot) / float64(totalAll) * 100.0
			}
			sqStyle := st.Dim
			if i < maxDonutSlices && len(st.Slices) > 0 {
				sqStyle = st.Slices[i%len(st.Slices)]
			}
			rightTxt := fmt.Sprintf("%7s %5.1f%%", FmtBytes(tot), pct)
			nameW := innerL - len(rightTxt) - 3
			if nameW < 4 {
				nameW = 4
			}
			appName := r.AppName
			if appName == "" {
				appName = "Другое"
			}
			name := PadRight(appName, nameW)
			if i >= maxDonutSlices {
				rightTxt = st.Dim.Render(rightTxt)
			}
			line := " " + sqStyle.Render("■") + " " + name + " " + rightTxt
			leftLines = append(leftLines, line)
		}
	}
	leftBox := DrawBoxLines(leftW, bodyH, "Приложения", leftLines, st)

	// Right pane: donut + summary
	innerR := rightW - 4
	if innerR < 4 {
		innerR = 4
	}
	sumH := 4
	chartH := bodyH - 2 - sumH
	if chartH < 0 {
		chartH = 0
	}
	rightLines := make([]string, 0, bodyH-2)
	if len(ordered) > 0 && totalAll > 0 {
		n := maxDonutSlices
		if len(ordered) < n {
			n = len(ordered)
		}
		slices := make([]donutSlice, 0, n+1)
		for i := 0; i < n; i++ {
			r := ordered[i]
			sqStyle := st.Dim
			if len(st.Slices) > 0 {
				sqStyle = st.Slices[i%len(st.Slices)]
			}
			slices = append(slices, donutSlice{label: r.AppName, val: r.UpBytes + r.DownBytes, style: sqStyle})
		}
		var rest int64
		for i := n; i < len(ordered); i++ {
			rest += ordered[i].UpBytes + ordered[i].DownBytes
		}
		if rest > 0 {
			slices = append(slices, donutSlice{label: "Остальные", val: rest, style: st.Dim})
		}
		donut := renderDonutLines(chartH, innerR, slices, totalAll, st)
		for _, dl := range donut {
			rightLines = append(rightLines, " "+dl)
		}
	} else {
		for r := 0; r < chartH; r++ {
			if r == chartH/2 {
				rightLines = append(rightLines, " "+st.Dim.Render(ClipText("Нет данных для диаграммы", innerR)))
			} else {
				rightLines = append(rightLines, "")
			}
		}
	}

	for len(rightLines) < chartH {
		rightLines = append(rightLines, "")
	}
	rightLines = append(rightLines, " "+st.Dim.Render(strings.Repeat("─", innerR)))
	spdLbl := fmt.Sprintf("↑%s/s ↓%s/s", FmtBytes(int64(upBPS)), FmtBytes(int64(downBPS)))
	rightLines = append(rightLines, " "+ClipText(fmt.Sprintf("Всего: %s  %s", FmtBytes(totalAll), spdLbl), innerR))

	var chosen *subs.Subscription
	for i := range subList {
		if subList[i].Meta.Total > 0 {
			chosen = &subList[i]
			break
		}
	}
	if chosen == nil && len(subList) > 0 {
		chosen = &subList[0]
	}
	if chosen != nil {
		used := chosen.Meta.Upload + chosen.Meta.Download
		totQ := chosen.Meta.Total
		sname := chosen.Name
		if sname == "" {
			sname = chosen.ID
		}
		rightLines = append(rightLines, " "+st.Hdr.Render(ClipText(sname, innerR)))
		if totQ > 0 {
			ratio := float64(used) / float64(totQ)
			pctInt := int(math.Round(ratio * 100))
			if pctInt > 999 {
				pctInt = 999
			}
			tail := fmt.Sprintf(" %s/%s (%d%%)", FmtBytes(used), FmtBytes(totQ), pctInt)
			bw := innerR - DispWidth(tail) - 1
			if bw >= 4 {
				bStyle := st.Ok
				if ratio >= 0.9 {
					bStyle = st.Err
				} else if ratio >= 0.7 {
					bStyle = st.Warn
				}
				rightLines = append(rightLines, " "+bStyle.Render(makeBar(ratio, bw))+tail)
			} else {
				rightLines = append(rightLines, " "+ClipText(strings.TrimSpace(tail), innerR))
			}
		} else {
			rightLines = append(rightLines, " "+st.Dim.Render(ClipText(fmt.Sprintf("%s (без лимита)", FmtBytes(used)), innerR)))
		}
	}
	rightBox := DrawBoxLines(rightW, bodyH, "Диаграмма", rightLines, st)

	body := JoinHorizontalLines(leftBox, rightBox)

	var foot string
	if confirmClear {
		foot = st.Err.Render(ClipText(" Сбросить всю статистику? [c] Да  [Esc/любая] Нет", w-1))
	} else {
		foot = st.Hint.Render(ClipText(" [t/Esc/q] Назад   [r] Обновить   [c] Сбросить", w-1))
	}

	out := make([]string, 0, h)
	out = append(out, header)
	out = append(out, body...)
	out = append(out, foot)
	return strings.Join(out, "\n")
}

// PadANSI truncates if wider than width and pads an ANSI-styled string to width if shorter.
func PadANSI(s string, width int) string {
	if width <= 0 {
		return ""
	}
	vw := lipgloss.Width(s)
	if vw > width {
		s = ansi.Truncate(s, width, "…")
		vw = lipgloss.Width(s)
	}
	if vw < width {
		return s + strings.Repeat(" ", width-vw)
	}
	return s
}
