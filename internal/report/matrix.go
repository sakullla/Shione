package report

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/regionflags"
)

type matrixLayout struct {
	width, name, entry int
	columns            []int
	backends           []string
}

func matrixValue(m model.MetricView) string {
	if m.ItemID == "topology.exit_ip" && m.HasText {
		return strings.Replace(strings.Replace(strings.TrimPrefix(m.Text, "ExitIP: "), " Location: 未知", " · 地区未知", 1), " Location: ", " · ", 1)
	}
	if m.Summary != "" {
		return m.Summary
	}
	if strings.HasPrefix(m.ItemID, "service.") && m.HasText {
		return m.Text
	}
	if m.Status != model.StatusSuccess {
		return StatusLabel(m.Status)
	}
	if m.DisplayValue != "" {
		return m.DisplayValue
	}
	return StatusLabel(m.Status)
}

// useMatrixBadge limits cell badges to high-signal semantic metrics so large
// comparison tables stay airy and fast to scan.
func useMatrixBadge(m model.MetricView) bool {
	if m.Status != model.StatusSuccess {
		return true
	}
	if m.Unit == model.UnitMillisecond && m.HasValue {
		return true
	}
	if m.ItemID == "latency.loss" && m.HasValue {
		return true
	}
	if strings.HasPrefix(m.ItemID, "service.") || m.ItemID == "network.ip_risk" {
		return true
	}
	return false
}

// metricBadgeColors returns crisp light-surface (fill, border, ink) colors for
// semantic metric badges in both the comparison matrix and single-node sheet.
func metricBadgeColors(m model.MetricView) (bg, border, fg color.RGBA) {
	switch m.Status {
	case model.StatusTimeout, model.StatusFailed:
		return color.RGBA{0xfe, 0xf2, 0xf2, 0xff}, color.RGBA{0xfe, 0xca, 0xca, 0xff}, color.RGBA{0xb9, 0x1c, 0x1c, 0xff}
	case model.StatusRestricted:
		return color.RGBA{0xff, 0xf7, 0xed, 0xff}, color.RGBA{0xfe, 0xd7, 0xaa, 0xff}, orangeColor
	case model.StatusUnknown:
		return color.RGBA{0xf0, 0xf9, 0xff, 0xff}, color.RGBA{0xba, 0xe6, 0xfd, 0xff}, color.RGBA{0x03, 0x69, 0xa1, 0xff}
	case model.StatusSuccess:
		if m.Unit == model.UnitMillisecond && m.HasValue {
			switch {
			case m.Value < 200:
				return color.RGBA{0xec, 0xfd, 0xf5, 0xff}, color.RGBA{0xa7, 0xf3, 0xd0, 0xff}, color.RGBA{0x04, 0x78, 0x57, 0xff}
			case m.Value < 500:
				return color.RGBA{0xff, 0xfb, 0xeb, 0xff}, color.RGBA{0xfd, 0xe6, 0x8a, 0xff}, warningColor
			default:
				return color.RGBA{0xff, 0xf7, 0xed, 0xff}, color.RGBA{0xfe, 0xd7, 0xaa, 0xff}, orangeColor
			}
		}
		if m.ItemID == "latency.loss" && m.HasValue {
			switch lossColor(m.Value) {
			case failureColor:
				return color.RGBA{0xfe, 0xf2, 0xf2, 0xff}, color.RGBA{0xfe, 0xca, 0xca, 0xff}, color.RGBA{0xb9, 0x1c, 0x1c, 0xff}
			case warningColor:
				return color.RGBA{0xff, 0xfb, 0xeb, 0xff}, color.RGBA{0xfd, 0xe6, 0x8a, 0xff}, warningColor
			default:
				return color.RGBA{0xec, 0xfd, 0xf5, 0xff}, color.RGBA{0xa7, 0xf3, 0xd0, 0xff}, color.RGBA{0x04, 0x78, 0x57, 0xff}
			}
		}
		if m.ItemID == "network.ip_risk" {
			return color.RGBA{0xee, 0xf2, 0xff, 0xff}, color.RGBA{0xc7, 0xd2, 0xfe, 0xff}, color.RGBA{0x43, 0x38, 0xca, 0xff}
		}
		if m.Unit == model.UnitMegabit && m.HasValue {
			return color.RGBA{0xf0, 0xf9, 0xff, 0xff}, color.RGBA{0xba, 0xe6, 0xfd, 0xff}, color.RGBA{0x03, 0x69, 0xa1, 0xff}
		}
		return color.RGBA{0xec, 0xfd, 0xf5, 0xff}, color.RGBA{0xa7, 0xf3, 0xd0, 0xff}, color.RGBA{0x04, 0x78, 0x57, 0xff}
	default:
		return tableHeadBg, cardBorder, mutedColor
	}
}

func rateColor(pct float64) color.RGBA {
	switch {
	case pct >= 80:
		return successColor
	case pct >= 50:
		return warningColor
	default:
		return failureColor
	}
}

func hasEntryMetric(n model.NodeView) bool {
	for _, m := range n.Metrics {
		if m.ItemID == "topology.node_entry" {
			return true
		}
	}
	return false
}

func sizeMatrix(face *fontFace, v model.ReportView) matrixLayout {
	l := matrixLayout{name: 188}
	for _, n := range v.Nodes {
		if n.Entrance != "" && !hasEntryMetric(n) {
			l.entry = max(l.entry, min(296, int(math.Ceil(face.measureW(n.Entrance, 12, weightRegular)))+24))
		}
		l.name = max(l.name, min(360, int(math.Ceil(face.measureW(printableName(n.Name), 14, weightSemiBold)))+28))
		for i, m := range n.Metrics {
			if len(l.columns) <= i {
				label := m.Label
				if m.ItemID == "topology.node_entry" {
					label = "入口地区 / ASN / CIDR"
				}
				l.columns = append(l.columns, max(106, min(230, int(math.Ceil(face.measureW(label, 12, weightSemiBold)))+28)))
				if m.BackendID != "" && !slices.Contains(l.backends, m.BackendID) {
					l.backends = append(l.backends, m.BackendID)
				}
			}
			if m.ItemID == "topology.node_entry" {
				l.columns[i] = max(204, l.columns[i])
			}
			valW := int(math.Ceil(face.measureW(matrixValue(m), 13, weightSemiBold))) + 30
			l.columns[i] = max(l.columns[i], min(250, valW))
		}
	}
	// Outer horizontal margins (24 * 2) + inner card columns: idx(48) + name + proto(82) + entry + metrics + rightPad(10)
	l.width = 48 + 48 + l.name + 82 + l.entry + 10
	for _, w := range l.columns {
		l.width += w
	}
	if l.width < 780 {
		l.name += 780 - l.width
		l.width = 780
	}
	return l
}

type measuredMatrixRow struct {
	names   []string
	entries []string
	cells   [][]string
	h       int
	offset  int // distance from the top of the table body
}

type preparedMatrix struct {
	layout     matrixLayout
	headerRowH int
	rows       []measuredMatrixRow
	bodyH      int
	success    []int
}

func (l matrixLayout) prepare(face *fontFace, v model.ReportView) preparedMatrix {
	headerRowH := 36
	if len(l.backends) > 1 {
		headerRowH = 50
	}
	mRows := make([]measuredMatrixRow, len(v.Nodes))
	success := make([]int, len(l.columns))
	bodyH := 0
	for r, n := range v.Nodes {
		names := wrapTextW(face, printableName(n.Name), 14, weightSemiBold, l.name-18)
		var entries []string
		if l.entry > 0 {
			entries = wrapTextW(face, n.Entrance, 12, weightRegular, l.entry-18)
		}
		rh := max(38, max(len(names)*20+16, len(entries)*18+16))
		cells := make([][]string, len(n.Metrics))
		for i, m := range n.Metrics {
			cells[i] = wrapTextW(face, matrixValue(m), 13, weightSemiBold, l.columns[i]-24)
			rh = max(rh, len(cells[i])*18+18)
			if i < len(success) && m.Status == model.StatusSuccess {
				success[i]++
			}
		}
		mRows[r] = measuredMatrixRow{names: names, entries: entries, cells: cells, h: rh, offset: bodyH}
		bodyH += rh
	}
	return preparedMatrix{
		layout:     l,
		headerRowH: headerRowH,
		rows:       mRows,
		bodyH:      bodyH,
		success:    success,
	}
}

func (p preparedMatrix) draw(img *image.RGBA, face *fontFace, v model.ReportView) int {
	l := p.layout
	c := sheetCanvas{img, face}
	const margin = 24
	cardW := l.width - 2*margin

	// 1. Crisp Light Compact Header
	const headerH = 78
	c.sheetHeader(l.width, headerH)
	c.textW(margin, 13, 22, weightBold, fitW(face, v.Title, 22, weightBold, l.width-margin*2-76), sheetInk)
	c.brandWordmark(l.width-margin, 14, 24)

	pc := lightStatePillColors(v.State)
	metaY := 44
	pw := c.pill(margin, metaY, 22, 11, TaskStateLabel(v.State), pc.bg, pc.border, pc.fg, pc.dot)
	meta := fmt.Sprintf("%d 个节点", v.Page.Total)
	if v.Page.TotalPages > 1 {
		meta += fmt.Sprintf(" · 第 %d/%d 页", v.Page.Index+1, v.Page.TotalPages)
	}
	if len(l.backends) > 0 {
		names := make([]string, 0, len(l.backends))
		for _, id := range l.backends {
			names = append(names, v.BackendNames[id])
		}
		meta += " · " + strings.Join(names, "、")
	}
	c.textMidW(margin+pw+10, metaY, 22, 12, weightMedium, fitW(face, meta, 12, weightMedium, l.width-margin*2-pw-12), mutedColor)

	y := headerH + 16

	// Empty node set fallback card (e.g., task failed before producing nodes)
	if len(v.Nodes) == 0 {
		msg := "暂无节点观测记录"
		if v.Failure != nil {
			msg = failureText(v.Failure)
		}
		lines := wrapTextW(face, msg, 14, weightMedium, cardW-48)
		eh := max(76, len(lines)*22+40)
		c.card(margin, y, cardW, eh, 10)
		col := mutedColor
		if v.Failure != nil {
			col = failureColor
		}
		startY := y + (eh-len(lines)*22)/2
		for i, line := range lines {
			c.textMidW(margin+20, startY+i*22, 22, 14, weightSemiBold, line, col)
		}
		y += eh + 14
		c.textMidW(margin, y, 22, 12, weightMedium, "Shione", subtleMuted)
		c.textRightMidW(l.width-margin, y, 22, 12, weightRegular, v.GeneratedAt.Format("2006-01-02 15:04 MST"), subtleMuted)
		return y + 30
	}

	const colIdxW = 48
	const colProtoW = 82
	const footerRowH = 46
	headerRowH := p.headerRowH
	totalCardH := headerRowH + p.bodyH + footerRowH
	c.card(margin, y, cardW, totalCardH, 10)

	// 2. Table Header inside Card
	colX := margin
	nameX := colX + colIdxW
	protoX := nameX + l.name
	entryX := protoX + colProtoW
	if img == nil || (y+headerRowH > img.Bounds().Min.Y && y < img.Bounds().Max.Y) {
		c.roundRect(margin+1, y+1, cardW-2, headerRowH, 9, tableHeadBg)
		c.rect(margin+1, y+headerRowH-8, cardW-2, 8, tableHeadBg)
		c.rect(margin+1, y+headerRowH, cardW-2, 1, cardBorder)
		c.textCenterMidW(colX, colIdxW, y, headerRowH, 12, weightSemiBold, "#", mutedColor)
		c.textMidW(nameX+8, y, headerRowH, 12, weightSemiBold, "节点名称", mutedColor)
		c.textMidW(protoX+8, y, headerRowH, 12, weightSemiBold, "协议", mutedColor)
		if l.entry > 0 {
			c.textMidW(entryX+8, y, headerRowH, 12, weightSemiBold, "入口地区 / ASN / CIDR", mutedColor)
		}
		x := entryX + l.entry
		for i, m := range v.Nodes[0].Metrics {
			label := m.Label
			if m.ItemID == "topology.node_entry" {
				label = "入口地区 / ASN / CIDR"
			}
			if len(l.backends) > 1 {
				c.textCenterMidW(x, l.columns[i], y+5, 20, 12, weightSemiBold, fitW(face, label, 12, weightSemiBold, l.columns[i]-14), mutedColor)
				c.textCenterMidW(x, l.columns[i], y+25, 18, 11, weightMedium, fitW(face, v.BackendNames[m.BackendID], 11, weightMedium, l.columns[i]-14), subtleMuted)
			} else {
				c.textCenterMidW(x, l.columns[i], y, headerRowH, 12, weightSemiBold, fitW(face, label, 12, weightSemiBold, l.columns[i]-14), mutedColor)
			}
			x += l.columns[i]
		}
	}

	// 3. Draw only rows intersecting the current band.
	bodyY := y + headerRowH
	var bandMinY, bandMaxY int
	first := len(p.rows)
	if img != nil {
		bandMinY, bandMaxY = img.Bounds().Min.Y, img.Bounds().Max.Y
		first = sort.Search(len(p.rows), func(i int) bool {
			row := &p.rows[i]
			return bodyY+row.offset+row.h > bandMinY
		})
	}
	for r := first; r < len(p.rows); r++ {
		mr := p.rows[r]
		ry := bodyY + mr.offset
		if ry >= bandMaxY {
			break
		}
		n := v.Nodes[r]
		if r%2 == 1 {
			c.rect(margin+1, ry, cardW-2, mr.h-1, rowStripeBg)
		}

		c.textCenterMidW(colX, colIdxW, ry, mr.h, 12, weightMedium, fmt.Sprintf("%02d", v.Page.Index*v.Page.Size+r+1), subtleMuted)

		if len(mr.names) == 1 {
			c.textMidW(nameX+8, ry, mr.h, 14, weightSemiBold, mr.names[0], sheetInk)
		} else {
			startY := ry + (mr.h-len(mr.names)*20)/2
			for i, line := range mr.names {
				c.textW(nameX+8, startY+i*20, 14, weightSemiBold, line, sheetInk)
			}
		}

		proto := strings.ToUpper(strings.TrimSpace(n.Protocol))
		if proto == "" {
			c.textMidW(protoX+8, ry, mr.h, 12, weightRegular, "—", subtleMuted)
		} else {
			pText := fitW(face, proto, 11, weightMedium, colProtoW-22)
			c.tag(protoX+8, ry+(mr.h-20)/2, 20, 11, pText, tableHeadBg, cardBorder, inkSecondary)
		}

		if l.entry > 0 {
			if len(mr.entries) == 1 {
				c.textMidW(entryX+8, ry, mr.h, 12, weightRegular, mr.entries[0], mutedColor)
			} else {
				startY := ry + (mr.h-len(mr.entries)*18)/2
				for i, line := range mr.entries {
					c.textW(entryX+8, startY+i*18, 12, weightRegular, line, mutedColor)
				}
			}
		}

		x := entryX + l.entry
		for i, m := range n.Metrics {
			cw := l.columns[i]
			if useMatrixBadge(m) {
				bg, brd, fg := metricBadgeColors(m)
				if len(mr.cells[i]) == 1 {
					tw := int(math.Ceil(face.measureW(mr.cells[i][0], 13, weightSemiBold)))
					bw := min(cw-12, max(44, tw+18))
					bh := 24
					bx := x + (cw-bw)/2
					by := ry + (mr.h-bh)/2
					c.roundRectBorder(bx, by, bw, bh, 6, bg, brd)
					c.textCenterMidW(bx, bw, by, bh, 13, weightSemiBold, mr.cells[i][0], fg)
				} else {
					padX, padY := 6, 5
					c.roundRectBorder(x+padX, ry+padY, cw-padX*2, mr.h-padY*2, 6, bg, brd)
					startY := ry + (mr.h-len(mr.cells[i])*18)/2
					for j, line := range mr.cells[i] {
						tw := face.measureW(line, 13, weightSemiBold)
						c.textW(x+int((float64(cw)-tw)/2.0), startY+j*18, 13, weightSemiBold, line, fg)
					}
				}
			} else {
				fg := sheetInk
				if m.Unit == model.UnitMegabit && m.HasValue {
					fg = infoColor
				}
				if len(mr.cells[i]) == 1 {
					c.textCenterMidW(x, cw, ry, mr.h, 13, weightSemiBold, mr.cells[i][0], fg)
				} else {
					startY := ry + (mr.h-len(mr.cells[i])*18)/2
					for j, line := range mr.cells[i] {
						tw := face.measureW(line, 13, weightSemiBold)
						c.textW(x+int((float64(cw)-tw)/2.0), startY+j*18, 13, weightSemiBold, line, fg)
					}
				}
			}
			x += cw
		}

		c.rect(margin+1, ry+mr.h-1, cardW-2, 1, ruleColor)
	}

	// 4. Summary Footer Row inside Card (clean rate + 4px progress bar)
	ry := bodyY + p.bodyH
	if img != nil && ry+footerRowH > bandMinY && ry < bandMaxY {
		c.roundRect(margin+1, ry, cardW-2, footerRowH-1, 9, tableHeadBg)
		c.rect(margin+1, ry, cardW-2, 10, tableHeadBg)
		c.rect(margin+1, ry, cardW-2, 1, cardBorder)
		footerLabel := "成功率"
		if v.Page.TotalPages > 1 {
			footerLabel = "本页成功率"
		}
		if v.Title == "汐音 · 服务解锁测试" {
			footerLabel = "解锁率"
			if v.Page.TotalPages > 1 {
				footerLabel = "本页解锁率"
			}
		}
		c.textMidW(margin+14, ry, footerRowH, 13, weightSemiBold, footerLabel, inkSecondary)

		x := entryX + l.entry
		isUnlock := v.Title == "汐音 · 服务解锁测试"
		for i, cw := range l.columns {
			if len(v.Nodes) > 0 && (!isUnlock || strings.HasPrefix(v.Nodes[0].Metrics[i].ItemID, "service.")) {
				pct := 100 * float64(p.success[i]) / float64(len(v.Nodes))
				rc := rateColor(pct)
				c.textCenterMidW(x, cw, ry+5, 22, 13, weightBold, fmt.Sprintf("%.1f%%", pct), rc)
				barW := min(cw-28, 72)
				barX := x + (cw-barW)/2
				barY := ry + 31
				c.roundRect(barX, barY, barW, 4, 2, cardBorder)
				fillW := int(math.Round(float64(barW) * pct / 100.0))
				if fillW > 0 {
					c.roundRect(barX, barY, max(4, fillW), 4, 2, rc)
				}
			}
			x += cw
		}
	}

	y += totalCardH + 12

	// Optional task-level failure banner
	if v.Failure != nil {
		fLines := wrapTextW(face, failureText(v.Failure), 13, weightSemiBold, cardW-36)
		fh := len(fLines)*20 + 18
		c.roundRectBorder(margin, y, cardW, fh, 8, color.RGBA{0xfe, 0xf2, 0xf2, 0xff}, color.RGBA{0xfe, 0xca, 0xca, 0xff})
		for i, line := range fLines {
			c.textW(margin+14, y+9+i*20, 13, weightSemiBold, line, color.RGBA{0xb9, 0x1c, 0x1c, 0xff})
		}
		y += fh + 10
	}

	// 5. Minimal Text-Only Footer Bar
	c.textMidW(margin, y, 22, 12, weightMedium, "Shione", subtleMuted)
	c.textRightMidW(l.width-margin, y, 22, 12, weightRegular, v.GeneratedAt.Format("2006-01-02 15:04 MST"), subtleMuted)
	return y + 30
}

func printableName(s string) string {
	return strings.TrimSpace(s)
}

func fit(face *fontFace, s string, size, width int) string {
	return fitW(face, s, size, weightRegular, width)
}

func fitW(face *fontFace, s string, size, weight, width int) string {
	if width <= 0 {
		return ""
	}
	if face.measureW(s, size, weight) <= float64(width) {
		return s
	}
	room := float64(width) - face.measureW("…", size, weight)
	used := 0.0
	for i := 0; i < len(s); {
		token, _, _, _ := regionflags.Next(s[i:])
		used += face.measureW(token, size, weight)
		if used > room {
			return s[:i] + "…"
		}
		i += len(token)
	}
	return s
}

func metricColor(s model.MeasurementStatus) color.RGBA {
	switch s {
	case model.StatusSuccess:
		return successColor
	case model.StatusFailed, model.StatusTimeout:
		return failureColor
	case model.StatusPartial, model.StatusRestricted:
		return warningColor
	default:
		return mutedColor
	}
}
