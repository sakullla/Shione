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

var (
	navy = color.RGBA{0x47, 0x55, 0x69, 0xff}
	pale = color.RGBA{0xf1, 0xf5, 0xf9, 0xff}
	sea  = color.RGBA{0x06, 0xb6, 0xd4, 0xff}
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

// metricBadgeColors returns refined (fill, border, ink) colors for metric cells
// in both the multi-node matrix and single-node detail sheet.
func metricBadgeColors(m model.MetricView) (bg, border, fg color.RGBA) {
	switch m.Status {
	case model.StatusTimeout, model.StatusFailed:
		return color.RGBA{0xfe, 0xf2, 0xf2, 0xff}, color.RGBA{0xfe, 0xca, 0xca, 0xff}, color.RGBA{0xb9, 0x1c, 0x1c, 0xff}
	case model.StatusRestricted:
		return color.RGBA{0xff, 0xf7, 0xed, 0xff}, color.RGBA{0xfe, 0xd7, 0xaa, 0xff}, color.RGBA{0xc2, 0x41, 0x0c, 0xff}
	case model.StatusUnknown:
		return color.RGBA{0xf0, 0xf9, 0xff, 0xff}, color.RGBA{0xba, 0xe6, 0xfd, 0xff}, color.RGBA{0x03, 0x69, 0xa1, 0xff}
	case model.StatusSuccess:
		if m.Unit == model.UnitMillisecond && m.HasValue {
			switch {
			case m.Value < 200:
				return color.RGBA{0xec, 0xfd, 0xf5, 0xff}, color.RGBA{0xa7, 0xf3, 0xd0, 0xff}, color.RGBA{0x04, 0x78, 0x57, 0xff}
			case m.Value < 500:
				return color.RGBA{0xff, 0xfb, 0xeb, 0xff}, color.RGBA{0xfd, 0xe6, 0x8a, 0xff}, color.RGBA{0xb4, 0x53, 0x09, 0xff}
			default:
				return color.RGBA{0xff, 0xf7, 0xed, 0xff}, color.RGBA{0xfe, 0xd7, 0xaa, 0xff}, color.RGBA{0xc2, 0x41, 0x0c, 0xff}
			}
		}
		if m.ItemID == "latency.loss" && m.HasValue {
			if m.Value >= 50 {
				return color.RGBA{0xfe, 0xf2, 0xf2, 0xff}, color.RGBA{0xfe, 0xca, 0xca, 0xff}, color.RGBA{0xb9, 0x1c, 0x1c, 0xff}
			}
			if m.Value > 0 {
				return color.RGBA{0xff, 0xfb, 0xeb, 0xff}, color.RGBA{0xfd, 0xe6, 0x8a, 0xff}, color.RGBA{0xb4, 0x53, 0x09, 0xff}
			}
			return color.RGBA{0xec, 0xfd, 0xf5, 0xff}, color.RGBA{0xa7, 0xf3, 0xd0, 0xff}, color.RGBA{0x04, 0x78, 0x57, 0xff}
		}
		if m.ItemID == "network.ip_risk" {
			return color.RGBA{0xf5, 0xf3, 0xff, 0xff}, color.RGBA{0xdd, 0xd6, 0xfe, 0xff}, color.RGBA{0x6d, 0x28, 0xd9, 0xff}
		}
		if m.Unit == model.UnitMegabit && m.HasValue {
			return color.RGBA{0xec, 0xfe, 0xff, 0xff}, color.RGBA{0xa5, 0xf3, 0xfc, 0xff}, color.RGBA{0x0e, 0x74, 0x90, 0xff}
		}
		return color.RGBA{0xec, 0xfd, 0xf5, 0xff}, color.RGBA{0xa7, 0xf3, 0xd0, 0xff}, color.RGBA{0x06, 0x5f, 0x46, 0xff}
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
	l := matrixLayout{name: 196}
	for _, n := range v.Nodes {
		if n.Entrance != "" && !hasEntryMetric(n) {
			l.entry = max(l.entry, min(310, int(math.Ceil(face.measureW(n.Entrance, 13, weightRegular)))+28))
		}
		l.name = max(l.name, min(380, int(math.Ceil(face.measureW(printableName(n.Name), 15, weightSemiBold)))+32))
		for i, m := range n.Metrics {
			if len(l.columns) <= i {
				label := m.Label
				if m.ItemID == "topology.node_entry" {
					label = "入口地区 / ASN / CIDR"
				}
				l.columns = append(l.columns, max(112, min(240, int(math.Ceil(face.measureW(label, 13, weightSemiBold)))+30)))
				if m.BackendID != "" && !slices.Contains(l.backends, m.BackendID) {
					l.backends = append(l.backends, m.BackendID)
				}
			}
			if m.ItemID == "topology.node_entry" {
				l.columns[i] = max(210, l.columns[i])
			}
			valW := int(math.Ceil(face.measureW(matrixValue(m), 14, weightSemiBold))) + 32
			l.columns[i] = max(l.columns[i], min(260, valW))
		}
	}
	// Outer horizontal margins (28 * 2) + inner card columns: idx(54) + name + proto(88) + entry + metrics + rightPad(12)
	l.width = 56 + 54 + l.name + 88 + l.entry + 12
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
	headerRowH := 40
	if len(l.backends) > 1 {
		headerRowH = 56
	}
	mRows := make([]measuredMatrixRow, len(v.Nodes))
	success := make([]int, len(l.columns))
	bodyH := 0
	for r, n := range v.Nodes {
		names := wrapTextW(face, printableName(n.Name), 15, weightSemiBold, l.name-20)
		var entries []string
		if l.entry > 0 {
			entries = wrapTextW(face, n.Entrance, 13, weightRegular, l.entry-20)
		}
		rh := max(44, max(len(names)*22+20, len(entries)*20+20))
		cells := make([][]string, len(n.Metrics))
		for i, m := range n.Metrics {
			cells[i] = wrapTextW(face, matrixValue(m), 14, weightSemiBold, l.columns[i]-28)
			rh = max(rh, len(cells[i])*20+22)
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
	const margin = 28
	cardW := l.width - 2*margin

	// 1. Signature Ambient Night Header
	const headerH = 104
	c.header(l.width, headerH)
	c.brand(l.width-margin, 28)
	c.textW(margin, 15, 25, weightBold, fitW(face, v.Title, 25, weightBold, l.width-220), canvasColor)

	pc := statePillColors(v.State)
	metaY := 58
	pw := c.pill(margin, metaY, 26, 12, TaskStateLabel(v.State), pc.bg, pc.border, pc.fg, pc.dot)
	meta := fmt.Sprintf("%d 个节点", v.Page.Total)
	if v.Page.TotalPages > 1 {
		meta += fmt.Sprintf("  ·  第 %d/%d 页", v.Page.Index+1, v.Page.TotalPages)
	}
	if len(l.backends) > 0 {
		names := make([]string, 0, len(l.backends))
		for _, id := range l.backends {
			names = append(names, v.BackendNames[id])
		}
		meta += "  ·  " + strings.Join(names, "、")
	}
	c.textMidW(margin+pw+12, metaY, 26, 13, weightMedium, fitW(face, meta, 13, weightMedium, l.width-margin*2-pw-185), headerMuted)

	y := headerH + 22

	// Empty node set fallback card (e.g., task failed before producing nodes)
	if len(v.Nodes) == 0 {
		msg := "暂无节点观测记录"
		if v.Failure != nil {
			msg = failureText(v.Failure)
		}
		lines := wrapTextW(face, msg, 15, weightMedium, cardW-64)
		eh := max(86, len(lines)*24+48)
		c.card(margin, y, cardW, eh, 14)
		col := mutedColor
		if v.Failure != nil {
			col = failureColor
		}
		for i, line := range lines {
			c.textMidW(margin+28, y+18+i*24, 24, 15, weightSemiBold, line, col)
		}
		y += eh + 16
		c.textMidW(margin+2, y, 22, 12, weightMedium, "Shione · 汐音测试报告", subtleMuted)
		c.textRightMidW(l.width-margin-2, y, 22, 12, weightRegular, v.GeneratedAt.Format("2006-01-02 15:04 MST"), subtleMuted)
		return y + 34
	}

	const colIdxW = 54
	const colProtoW = 88
	const footerRowH = 52
	headerRowH := p.headerRowH
	totalCardH := headerRowH + p.bodyH + footerRowH
	c.card(margin, y, cardW, totalCardH, 14)

	// 2. Table Header inside Card
	colX := margin
	nameX := colX + colIdxW
	protoX := nameX + l.name
	entryX := protoX + colProtoW
	if img == nil || (y+headerRowH > img.Bounds().Min.Y && y < img.Bounds().Max.Y) {
		c.roundRect(margin+1, y+1, cardW-2, headerRowH, 13, tableHeadBg)
		c.rect(margin+1, y+headerRowH-10, cardW-2, 10, tableHeadBg)
		c.rect(margin+1, y+headerRowH, cardW-2, 1, cardBorder)
		c.textCenterMidW(colX, colIdxW, y, headerRowH, 13, weightSemiBold, "#", mutedColor)
		c.textMidW(nameX+8, y, headerRowH, 13, weightSemiBold, "节点名称", mutedColor)
		c.textMidW(protoX+8, y, headerRowH, 13, weightSemiBold, "协议", mutedColor)
		if l.entry > 0 {
			c.textMidW(entryX+8, y, headerRowH, 13, weightSemiBold, "入口地区 / ASN / CIDR", mutedColor)
		}
		x := entryX + l.entry
		for i, m := range v.Nodes[0].Metrics {
			label := m.Label
			if m.ItemID == "topology.node_entry" {
				label = "入口地区 / ASN / CIDR"
			}
			if len(l.backends) > 1 {
				c.textCenterMidW(x, l.columns[i], y+6, 22, 13, weightSemiBold, fitW(face, label, 13, weightSemiBold, l.columns[i]-16), mutedColor)
				c.textCenterMidW(x, l.columns[i], y+28, 20, 11, weightMedium, fitW(face, v.BackendNames[m.BackendID], 11, weightMedium, l.columns[i]-16), subtleMuted)
			} else {
				c.textCenterMidW(x, l.columns[i], y, headerRowH, 13, weightSemiBold, fitW(face, label, 13, weightSemiBold, l.columns[i]-16), mutedColor)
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

		c.textCenterMidW(colX, colIdxW, ry, mr.h, 13, weightMedium, fmt.Sprintf("%02d", v.Page.Index*v.Page.Size+r+1), subtleMuted)

		if len(mr.names) == 1 {
			c.textMidW(nameX+8, ry, mr.h, 15, weightSemiBold, mr.names[0], sheetInk)
		} else {
			startY := ry + (mr.h-len(mr.names)*22)/2
			for i, line := range mr.names {
				c.textW(nameX+8, startY+i*22, 15, weightSemiBold, line, sheetInk)
			}
		}

		proto := strings.ToUpper(strings.TrimSpace(n.Protocol))
		if proto == "" {
			c.textMidW(protoX+8, ry, mr.h, 13, weightRegular, "—", subtleMuted)
		} else {
			pText := fitW(face, proto, 11, weightSemiBold, colProtoW-26)
			c.tag(protoX+8, ry+(mr.h-22)/2, 22, 11, pText, tableHeadBg, cardBorder, inkSecondary)
		}

		if l.entry > 0 {
			if len(mr.entries) == 1 {
				c.textMidW(entryX+8, ry, mr.h, 13, weightRegular, mr.entries[0], mutedColor)
			} else {
				startY := ry + (mr.h-len(mr.entries)*20)/2
				for i, line := range mr.entries {
					c.textW(entryX+8, startY+i*20, 13, weightRegular, line, mutedColor)
				}
			}
		}

		x := entryX + l.entry
		for i, m := range n.Metrics {
			cw := l.columns[i]
			bg, brd, fg := metricBadgeColors(m)
			pillPadX, pillPadY := 5, 6
			c.roundRectBorder(x+pillPadX, ry+pillPadY, cw-pillPadX*2, mr.h-pillPadY*2, 8, bg, brd)
			if len(mr.cells[i]) == 1 {
				c.textCenterMidW(x+pillPadX, cw-pillPadX*2, ry+pillPadY, mr.h-pillPadY*2, 14, weightSemiBold, mr.cells[i][0], fg)
			} else {
				startY := ry + (mr.h-len(mr.cells[i])*20)/2
				for j, line := range mr.cells[i] {
					tw := face.measureW(line, 14, weightSemiBold)
					c.textW(x+int((float64(cw)-tw)/2.0), startY+j*20, 14, weightSemiBold, line, fg)
				}
			}
			x += cw
		}

		c.rect(margin+1, ry+mr.h-1, cardW-2, 1, ruleColor)
	}

	// 4. Summary Footer Row inside Card (with mini progress bars!)
	ry := bodyY + p.bodyH
	if img != nil && ry+footerRowH > bandMinY && ry < bandMaxY {
		c.roundRect(margin+1, ry, cardW-2, footerRowH-1, 13, tableHeadBg)
		c.rect(margin+1, ry, cardW-2, 12, tableHeadBg)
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
		c.textMidW(margin+16, ry, footerRowH, 14, weightSemiBold, footerLabel, inkSecondary)

		x := entryX + l.entry
		isUnlock := v.Title == "汐音 · 服务解锁测试"
		for i, cw := range l.columns {
			if len(v.Nodes) > 0 && (!isUnlock || strings.HasPrefix(v.Nodes[0].Metrics[i].ItemID, "service.")) {
				pct := 100 * float64(p.success[i]) / float64(len(v.Nodes))
				rc := rateColor(pct)
				c.textCenterMidW(x, cw, ry+5, 24, 14, weightBold, fmt.Sprintf("%.1f%%", pct), rc)
				barW := min(cw-28, 76)
				barX := x + (cw-barW)/2
				barY := ry + 34
				c.roundRect(barX, barY, barW, 5, 3, color.RGBA{0xe2, 0xe8, 0xf0, 0xff})
				fillW := int(math.Round(float64(barW) * pct / 100.0))
				if fillW > 0 {
					c.roundRect(barX, barY, max(5, fillW), 5, 3, rc)
				}
			}
			x += cw
		}
	}

	y += totalCardH + 14

	// Optional task-level failure banner
	if v.Failure != nil {
		fLines := wrapTextW(face, failureText(v.Failure), 14, weightSemiBold, cardW-44)
		fh := len(fLines)*22 + 20
		c.roundRectBorder(margin, y, cardW, fh, 10, color.RGBA{0xfe, 0xf2, 0xf2, 0xff}, color.RGBA{0xfe, 0xca, 0xca, 0xff})
		for i, line := range fLines {
			c.textW(margin+16, y+10+i*22, 14, weightSemiBold, line, color.RGBA{0xb9, 0x1c, 0x1c, 0xff})
		}
		y += fh + 12
	}

	// 5. Clean Bottom Footer Bar (perfectly flush with card edges)
	c.textMidW(margin+2, y, 22, 12, weightMedium, "Shione · 汐音测试报告", subtleMuted)
	c.textRightMidW(l.width-margin-2, y, 22, 12, weightRegular, v.GeneratedAt.Format("2006-01-02 15:04 MST"), subtleMuted)
	return y + 34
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
