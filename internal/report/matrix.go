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
	hideProto          bool
	maskIP             bool
	columns            []int
	backends           []string
}

func matrixValue(m model.MetricView, maskIP bool) string {
	if m.ItemID == "topology.exit_ip" && m.HasText {
		return maskExitIPDisplay(m.Text, m.Network, maskIP)
	}
	if m.Summary != "" {
		return m.Summary
	}
	if strings.HasPrefix(m.ItemID, "service.") && m.HasText {
		return m.Text
	}
	if m.Status == model.StatusPartial && strings.HasPrefix(m.ItemID, "service.") {
		return "仅自制"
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

func hasEntryMetric(n model.NodeView) bool {
	for _, m := range n.Metrics {
		if m.ItemID == "topology.node_entry" {
			return true
		}
	}
	return false
}

func entryColTitle(maskIP bool) string {
	if maskIP {
		return "入口地区 / ASN"
	}
	return "入口地区 / ASN / CIDR"
}

func sizeMatrix(face *fontFace, v model.ReportView, opts Options) matrixLayout {
	maskIP := opts.maskIPEnabled()
	l := matrixLayout{
		name:      188,
		hideProto: opts.hidesColumn("protocol"),
		maskIP:    maskIP,
	}
	for _, n := range v.Nodes {
		if n.Entrance != "" && !hasEntryMetric(n) {
			l.entry = max(l.entry, min(296, int(math.Ceil(face.measureW(n.Entrance, 12, weightRegular)))+24))
		}
		l.name = max(l.name, min(360, int(math.Ceil(face.measureW(printableName(n.Name), 14, weightSemiBold)))+28))
		for i, m := range n.Metrics {
			if len(l.columns) <= i {
				label := m.Label
				if m.ItemID == "topology.node_entry" {
					label = entryColTitle(maskIP)
				}
				l.columns = append(l.columns, max(106, min(230, int(math.Ceil(face.measureW(label, 12, weightSemiBold)))+28)))
				if m.BackendID != "" && !slices.Contains(l.backends, m.BackendID) {
					l.backends = append(l.backends, m.BackendID)
				}
			}
			if m.ItemID == "topology.node_entry" {
				l.columns[i] = max(180, l.columns[i])
			}
			valW := int(math.Ceil(face.measureW(matrixValue(m, maskIP), 13, weightSemiBold))) + 30
			l.columns[i] = max(l.columns[i], min(250, valW))
		}
	}
	if l.entry > 0 {
		headerW := int(math.Ceil(face.measureW(entryColTitle(maskIP), 12, weightSemiBold))) + 24
		l.entry = max(l.entry, headerW)
	}
	protoW := 82
	if l.hideProto {
		protoW = 0
	}
	// Outer horizontal margins (24 * 2) + inner card columns: idx(48) + name + proto + entry + metrics + rightPad(10)
	l.width = 48 + 48 + l.name + protoW + l.entry + 10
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

type matrixSummaryStats struct {
	okNodes         int
	issueNodes      int
	hasBestLatency  bool
	bestLatency     float64
	hasPeakDownload bool
	peakDownload    float64
	serviceCells    int
	fullUnlocks     int
	partialUnlocks  int
}

type preparedMatrix struct {
	layout     matrixLayout
	headerRowH int
	rows       []measuredMatrixRow
	bodyH      int
	success    []int
	isUnlock   bool
	showFooter bool
	stats      matrixSummaryStats
}

func (l matrixLayout) prepare(face *fontFace, v model.ReportView, isUnlock, showFooter bool, opts Options) preparedMatrix {
	headerRowH := 36
	if len(l.backends) > 1 {
		headerRowH = 50
	}
	mRows := make([]measuredMatrixRow, len(v.Nodes))
	success := make([]int, len(l.columns))
	bodyH := 0
	var stats matrixSummaryStats
	for r, n := range v.Nodes {
		if n.State == model.StatusSuccess {
			stats.okNodes++
		} else if n.State == model.StatusFailed || n.State == model.StatusPartial {
			stats.issueNodes++
		} else {
			// When a ReportView is constructed directly without State, infer from metrics.
			hasSuccess, hasFail := false, false
			for _, m := range n.Metrics {
				if m.Status == model.StatusSuccess || (strings.HasPrefix(m.ItemID, "service.") && m.Status == model.StatusPartial) {
					hasSuccess = true
				} else if m.Status == model.StatusFailed || m.Status == model.StatusTimeout || m.Status == model.StatusRestricted {
					hasFail = true
				}
			}
			if hasSuccess && !hasFail {
				stats.okNodes++
			} else if hasFail {
				stats.issueNodes++
			}
		}

		names := wrapTextW(face, printableName(n.Name), 14, weightSemiBold, l.name-18)
		var entries []string
		if l.entry > 0 {
			entries = wrapTextW(face, n.Entrance, 12, weightRegular, l.entry-18)
		}
		rh := max(38, max(len(names)*20+16, len(entries)*18+16))
		cells := make([][]string, len(n.Metrics))
		for i, m := range n.Metrics {
			cells[i] = wrapTextW(face, matrixValue(m, l.maskIP), 13, weightSemiBold, l.columns[i]-24)
			rh = max(rh, len(cells[i])*18+18)
			if i < len(success) && m.Status == model.StatusSuccess {
				success[i]++
			}
			if m.Status == model.StatusSuccess && m.HasValue {
				if m.Unit == model.UnitMillisecond && (!stats.hasBestLatency || m.Value < stats.bestLatency) {
					stats.hasBestLatency = true
					stats.bestLatency = m.Value
				}
				if (m.ItemID == "bandwidth.download" || m.Kind == model.MetricDownload) && m.Unit == model.UnitMegabit && (!stats.hasPeakDownload || m.Value > stats.peakDownload) {
					stats.hasPeakDownload = true
					stats.peakDownload = m.Value
				}
			}
			if strings.HasPrefix(m.ItemID, "service.") {
				stats.serviceCells++
				switch m.Status {
				case model.StatusSuccess:
					stats.fullUnlocks++
				case model.StatusPartial:
					stats.partialUnlocks++
				}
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
		isUnlock:   isUnlock,
		showFooter: showFooter,
		stats:      stats,
	}
}

func (p preparedMatrix) draw(img *image.RGBA, face *fontFace, v model.ReportView, pal reportPalette, scale int, opts Options) int {
	l := p.layout
	c := sheetCanvas{img: img, face: face, pal: pal, scale: scale}
	s := c.s()
	const margin = 24
	cardW := l.width - 2*margin
	brand := opts.effectiveBrand()
	customFooter := opts.effectiveFooter()

	// 1. Crisp Themed Header
	const headerH = 78
	c.sheetHeader(l.width, headerH)
	c.textW(margin, 13, 22, weightBold, fitW(face, v.Title, 22, weightBold, l.width-margin*2-140), pal.ink)
	c.brandWordmark(l.width-margin, 14, 24, brand)

	pc := pal.statePill(v.State)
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
	c.textMidW(margin+pw+10, metaY, 22, 12, weightMedium, fitW(face, meta, 12, weightMedium, l.width-margin*2-pw-12), pal.muted)

	y := headerH + 14

	// Empty node set fallback card (e.g., task failed before producing nodes)
	if len(v.Nodes) == 0 {
		msg := "暂无节点观测记录"
		if v.Failure != nil {
			msg = failureText(v.Failure)
		}
		lines := wrapTextW(face, msg, 14, weightMedium, cardW-48)
		eh := max(76, len(lines)*22+40)
		c.card(margin, y, cardW, eh, 10)
		col := pal.muted
		if v.Failure != nil {
			col = pal.failure
		}
		startY := y + (eh-len(lines)*22)/2
		for i, line := range lines {
			c.textMidW(margin+20, startY+i*22, 22, 14, weightSemiBold, line, col)
		}
		y += eh + 14
		if !p.showFooter {
			return y
		}
		drawReportFooter(c, margin, y, cardW, brand, customFooter, v.GeneratedAt.Format("2006-01-02 15:04 MST"))
		return y + 30
	}

	// 1.5 Compact Top Summary Strip
	const summaryH = 40
	var bandMinY, bandMaxY int
	if img != nil {
		bandMinY, bandMaxY = img.Bounds().Min.Y, img.Bounds().Max.Y
	}
	c.card(margin, y, cardW, summaryH, 10)
	if img != nil && (y+summaryH)*s > bandMinY && y*s < bandMaxY {
		p.drawSummaryStrip(c, margin, y, cardW, summaryH, v, opts)
	}
	y += summaryH + 12

	const colIdxW = 48
	colProtoW := 82
	if l.hideProto {
		colProtoW = 0
	}
	const footerRowH = 46
	headerRowH := p.headerRowH
	totalCardH := headerRowH + p.bodyH + footerRowH
	c.card(margin, y, cardW, totalCardH, 10)

	// 2. Table Header inside Card
	colX := margin
	nameX := colX + colIdxW
	protoX := nameX + l.name
	entryX := protoX + colProtoW
	if img == nil || ((y+headerRowH)*s > bandMinY && y*s < bandMaxY) {
		c.roundRect(margin+1, y+1, cardW-2, headerRowH, 9, pal.surfaceSubtle)
		c.rect(margin+1, y+headerRowH-8, cardW-2, 8, pal.surfaceSubtle)
		c.rect(margin+1, y+headerRowH, cardW-2, 1, pal.border)
		c.textCenterMidW(colX, colIdxW, y, headerRowH, 12, weightSemiBold, "#", pal.muted)
		c.textMidW(nameX+8, y, headerRowH, 12, weightSemiBold, "节点名称", pal.muted)
		if !l.hideProto {
			c.textMidW(protoX+8, y, headerRowH, 12, weightSemiBold, "协议", pal.muted)
		}
		if l.entry > 0 {
			c.textMidW(entryX+8, y, headerRowH, 12, weightSemiBold, fitW(face, entryColTitle(l.maskIP), 12, weightSemiBold, l.entry-16), pal.muted)
		}
		x := entryX + l.entry
		for i, m := range v.Nodes[0].Metrics {
			label := m.Label
			if m.ItemID == "topology.node_entry" {
				label = entryColTitle(l.maskIP)
			}
			if len(l.backends) > 1 {
				c.textCenterMidW(x, l.columns[i], y+5, 20, 12, weightSemiBold, fitW(face, label, 12, weightSemiBold, l.columns[i]-14), pal.muted)
				c.textCenterMidW(x, l.columns[i], y+25, 18, 11, weightMedium, fitW(face, v.BackendNames[m.BackendID], 11, weightMedium, l.columns[i]-14), pal.subtle)
			} else {
				c.textCenterMidW(x, l.columns[i], y, headerRowH, 12, weightSemiBold, fitW(face, label, 12, weightSemiBold, l.columns[i]-14), pal.muted)
			}
			x += l.columns[i]
		}
	}

	// 3. Draw only rows intersecting the current band.
	bodyY := y + headerRowH
	first := len(p.rows)
	if img != nil {
		first = sort.Search(len(p.rows), func(i int) bool {
			row := &p.rows[i]
			return (bodyY+row.offset+row.h)*s > bandMinY
		})
	}
	for r := first; r < len(p.rows); r++ {
		mr := p.rows[r]
		ry := bodyY + mr.offset
		if ry*s >= bandMaxY {
			break
		}
		n := v.Nodes[r]
		if r%2 == 1 {
			c.rect(margin+1, ry, cardW-2, mr.h-1, pal.rowStripe)
		}

		c.textCenterMidW(colX, colIdxW, ry, mr.h, 12, weightMedium, fmt.Sprintf("%02d", v.Page.Index*v.Page.Size+r+1), pal.subtle)

		if len(mr.names) == 1 {
			c.textMidW(nameX+8, ry, mr.h, 14, weightSemiBold, mr.names[0], pal.ink)
		} else {
			startY := ry + (mr.h-len(mr.names)*20)/2
			for i, line := range mr.names {
				c.textW(nameX+8, startY+i*20, 14, weightSemiBold, line, pal.ink)
			}
		}

		if !l.hideProto {
			proto := strings.ToUpper(strings.TrimSpace(n.Protocol))
			if proto == "" {
				c.textMidW(protoX+8, ry, mr.h, 12, weightRegular, "—", pal.subtle)
			} else {
				pText := fitW(face, proto, 11, weightMedium, colProtoW-22)
				c.tag(protoX+8, ry+(mr.h-20)/2, 20, 11, pText, pal.surfaceSubtle, pal.border, pal.inkSecondary)
			}
		}

		if l.entry > 0 {
			if len(mr.entries) == 1 {
				c.textMidW(entryX+8, ry, mr.h, 12, weightRegular, mr.entries[0], pal.muted)
			} else {
				startY := ry + (mr.h-len(mr.entries)*18)/2
				for i, line := range mr.entries {
					c.textW(entryX+8, startY+i*18, 12, weightRegular, line, pal.muted)
				}
			}
		}

		x := entryX + l.entry
		for i, m := range n.Metrics {
			cw := l.columns[i]
			if useMatrixBadge(m) {
				bg, brd, fg := pal.metricBadge(m)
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
				fg := pal.ink
				if m.Unit == model.UnitMegabit && m.HasValue {
					if m.ItemID == "bandwidth.upload" || m.Kind == model.MetricUpload {
						fg = pal.speedUp
					} else {
						fg = pal.speedDown
					}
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

		c.rect(margin+1, ry+mr.h-1, cardW-2, 1, pal.rule)
	}

	// 4. Summary Footer Row inside Card (clean rate + 4pt progress bar)
	ry := bodyY + p.bodyH
	if img != nil && (ry+footerRowH)*s > bandMinY && ry*s < bandMaxY {
		c.roundRect(margin+1, ry, cardW-2, footerRowH-1, 9, pal.surfaceSubtle)
		c.rect(margin+1, ry, cardW-2, 10, pal.surfaceSubtle)
		c.rect(margin+1, ry, cardW-2, 1, pal.border)
		footerLabel := "成功率"
		if v.Page.TotalPages > 1 {
			footerLabel = "本页成功率"
		}
		if p.isUnlock {
			footerLabel = "解锁率"
			if v.Page.TotalPages > 1 {
				footerLabel = "本页解锁率"
			}
		}
		c.textMidW(margin+14, ry, footerRowH, 13, weightSemiBold, footerLabel, pal.inkSecondary)

		x := entryX + l.entry
		for i, cw := range l.columns {
			if len(v.Nodes) > 0 && i < len(v.Nodes[0].Metrics) && (!p.isUnlock || strings.HasPrefix(v.Nodes[0].Metrics[i].ItemID, "service.")) {
				pct := 100 * float64(p.success[i]) / float64(len(v.Nodes))
				rc := pal.rateTone(pct)
				c.textCenterMidW(x, cw, ry+5, 22, 13, weightBold, fmt.Sprintf("%.1f%%", pct), rc)
				barW := min(cw-28, 72)
				barX := x + (cw-barW)/2
				barY := ry + 31
				c.roundRect(barX, barY, barW, 4, 2, pal.border)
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
		c.roundRectBorder(margin, y, cardW, fh, 8, pal.calloutErrorBg, pal.calloutErrorBorder)
		for i, line := range fLines {
			c.textW(margin+14, y+9+i*20, 13, weightSemiBold, line, pal.calloutErrorTitle)
		}
		y += fh + 10
	}

	// 5. Minimal Footer Bar (skipped when stacked above a topology section so only the final bottom footer renders)
	if !p.showFooter {
		return y
	}
	drawReportFooter(c, margin, y, cardW, brand, customFooter, v.GeneratedAt.Format("2006-01-02 15:04 MST"))
	return y + 30
}

func (p preparedMatrix) drawSummaryStrip(c sheetCanvas, x, y, w, h int, v model.ReportView, opts Options) {
	pal := c.pal
	sortTag := sortByLabel(opts.effectiveSortBy())
	rightLimit := x + w - 14
	if sortTag != "" {
		tw := int(math.Ceil(c.face.measureW(sortTag, 11, weightMedium))) + 14
		c.tag(rightLimit-tw, y+(h-22)/2, 22, 11, sortTag, pal.surfaceSubtle, pal.border, pal.inkSecondary)
		rightLimit -= tw + 12
	}

	type statItem struct {
		dot   color.RGBA
		label string
		val   string
		col   color.RGBA
	}
	items := []statItem{
		{
			dot:   pal.success,
			label: "正常",
			val:   fmt.Sprintf("%d/%d", p.stats.okNodes, len(v.Nodes)),
			col:   pal.ink,
		},
	}
	if p.stats.issueNodes > 0 {
		items = append(items, statItem{
			dot:   pal.failure,
			label: "异常",
			val:   fmt.Sprintf("%d", p.stats.issueNodes),
			col:   pal.failure,
		})
	}
	if p.stats.hasBestLatency {
		items = append(items, statItem{
			dot:   pal.latencyTone(p.stats.bestLatency),
			label: "最低延迟",
			val:   fmt.Sprintf("%.1f ms", p.stats.bestLatency),
			col:   pal.ink,
		})
	}
	if p.stats.hasPeakDownload {
		items = append(items, statItem{
			dot:   pal.speedDown,
			label: "最高下载",
			val:   fmt.Sprintf("%.1f Mbps", p.stats.peakDownload),
			col:   pal.speedDown,
		})
	}
	if p.stats.serviceCells > 0 {
		items = append(items, statItem{
			dot:   pal.success,
			label: "完整解锁",
			val:   fmt.Sprintf("%d", p.stats.fullUnlocks),
			col:   pal.success,
		})
		if p.stats.partialUnlocks > 0 {
			items = append(items, statItem{
				dot:   pal.partial,
				label: "仅自制",
				val:   fmt.Sprintf("%d", p.stats.partialUnlocks),
				col:   pal.partial,
			})
		}
	}

	cx := x + 16
	for idx, it := range items {
		lw := int(math.Ceil(c.face.measureW(it.label, 12, weightMedium)))
		vw := int(math.Ceil(c.face.measureW(it.val, 12, weightBold)))
		need := 12 + lw + 6 + vw
		if idx > 0 {
			need += 18
		}
		if cx+need > rightLimit {
			break
		}
		if idx > 0 {
			c.rect(cx, y+12, 1, h-24, pal.rule)
			cx += 14
		}
		c.circle(float64(cx+4), float64(y)+float64(h)/2.0, 3.0, it.dot)
		cx += 12
		c.textMidW(cx, y, h, 12, weightMedium, it.label, pal.muted)
		cx += lw + 6
		c.textMidW(cx, y, h, 12, weightBold, it.val, it.col)
		cx += vw + 14
	}
}

func drawReportFooter(c sheetCanvas, x, y, w int, brand, customFooter, timestamp string) {
	left := brand
	if customFooter != "" {
		if left != "" {
			left += " · " + customFooter
		} else {
			left = customFooter
		}
	}
	tsW := int(math.Ceil(c.face.measureW(timestamp, 12, weightRegular)))
	maxLeftW := max(120, w-tsW-16)
	c.textMidW(x, y, 22, 12, weightMedium, fitW(c.face, left, 12, weightMedium, maxLeftW), c.pal.subtle)
	c.textRightMidW(x+w, y, 22, 12, weightRegular, timestamp, c.pal.subtle)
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
