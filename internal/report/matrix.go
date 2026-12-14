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
)

const (
	matrixMargin      = 16
	matrixHeaderH     = 46
	matrixContHeaderH = 28
	matrixRowMinH     = 32
	matrixBadgeRowH   = 34
	matrixSummaryRowH = 28
	reportFooterH     = 24
	matrixColIdxW     = 38
	matrixColProtoW   = 68
)

type matrixLayout struct {
	width, name, entry int
	hideProto          bool
	maskIP             bool
	lang               string
	columns            []int
	backends           []string
}

func matrixColumnLabel(itemID, rawLabel, lang string, maskIP bool) string {
	switch itemID {
	case "topology.exit_ip":
		if isEnglish(lang) {
			if maskIP {
				return "Exit"
			}
			return "Exit IP"
		}
		if maskIP {
			return "出口"
		}
		return "出口 IP"
	case "topology.node_entry":
		if isEnglish(lang) {
			if maskIP {
				return "Entry"
			}
			return "Entry IP"
		}
		if maskIP {
			return "入口"
		}
		return "入口 IP"
	}
	return localizeItemLabel(itemID, rawLabel, lang, maskIP)
}

func matrixValue(m model.MetricView, maskIP bool) string {
	return matrixValueLang(m, maskIP, model.ReportLangZH)
}

func matrixValueLang(m model.MetricView, maskIP bool, lang string) string {
	if awaiting(m.Status) || m.Status == StatusMissing || m.Status == StatusUnselected {
		return StatusLabelLang(m.Status, lang)
	}
	if m.ItemID == "topology.exit_ip" && (m.HasText || m.Network != nil) {
		return maskExitIPDisplayLang(m.Text, m.Network, maskIP, lang)
	}
	if (m.ItemID == "topology.exit_v4" || m.ItemID == "topology.exit_v6") && m.Status == model.StatusSuccess {
		if m.Network != nil && (m.Network.Country != "" || m.Network.ASN > 0 || (!maskIP && m.Network.CIDR != "")) {
			return formatNetworkLang(*m.Network, maskIP, lang)
		}
	}
	if strings.HasPrefix(m.ItemID, "service.") {
		return formatServiceSummaryLang(m, lang, true)
	}
	if hasSTUNNATType(m) {
		if lbl := formatNATTypeLabelLang(m.NATType, lang, true); lbl != "" {
			return lbl
		}
	}
	if m.ItemID == "network.ip_risk" && m.Status == model.StatusSuccess && m.IPQuality != nil {
		if formatted := formatIPQualityLang(m.IPQuality, lang, true); formatted != "" {
			return formatted
		}
	}
	if m.Summary != "" {
		return m.Summary
	}
	if m.Status != model.StatusSuccess {
		return StatusLabelLang(m.Status, lang)
	}
	if m.DisplayValue != "" {
		val := m.DisplayValue
		if isEnglish(lang) {
			if val == "是" {
				return "Yes"
			}
			if val == "否" {
				return "No"
			}
		}
		if isBandwidthMetric(m) && m.Threads > 1 {
			return appendBandwidthThreads(val, m.Threads)
		}
		return val
	}
	if isBandwidthMetric(m) && m.HasValue {
		return appendBandwidthThreads(formatFloat(m.Value, 2)+" Mbps", m.Threads)
	}
	return StatusLabelLang(m.Status, lang)
}

// useMatrixBadge limits cell badges to high-signal semantic states (failures,
// timeouts, warnings, service unlocks, STUN NAT types, and IP risk) so numeric
// latency/loss/bandwidth and exit region cells stay ultra-clean and scannable.
func useMatrixBadge(m model.MetricView) bool {
	if m.Status != model.StatusSuccess {
		return true
	}
	if strings.HasPrefix(m.ItemID, "service.") || m.ItemID == "network.ip_risk" || hasSTUNNATType(m) {
		return true
	}
	return false
}

func isBandwidthMetric(m model.MetricView) bool {
	return m.Unit == model.UnitMegabit || m.ItemID == "bandwidth.download" || m.ItemID == "bandwidth.upload" ||
		m.Kind == model.MetricDownload || m.Kind == model.MetricUpload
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
	return entryColTitleLang(maskIP, model.ReportLangZH)
}

func sizeMatrix(face *fontFace, v model.ReportView, opts Options) matrixLayout {
	maskIP := opts.maskIPEnabled()
	lang := opts.effectiveLang()
	l := matrixLayout{
		name:      176,
		hideProto: opts.hidesColumn("protocol"),
		maskIP:    maskIP,
		lang:      lang,
	}
	colCount := 0
	if len(v.Nodes) > 0 {
		colCount = len(v.Nodes[0].Metrics)
	}
	wide := colCount >= 6
	minColW := 92
	maxColW := 220
	maxNameW := 300
	maxEntryW := 240
	colPad := 22
	if wide {
		minColW = 80
		maxColW = 148
		maxNameW = 240
		maxEntryW = 196
		colPad = 16
	}

	for _, n := range v.Nodes {
		if n.Entrance != "" && !hasEntryMetric(n) {
			l.entry = max(l.entry, min(maxEntryW, int(math.Ceil(face.measureW(n.Entrance, 12, weightRegular)))+18))
		}
		l.name = max(l.name, min(maxNameW, int(math.Ceil(face.measureW(printableName(n.Name), 13, weightSemiBold)))+20))
		for i, m := range n.Metrics {
			if len(l.columns) <= i {
				label := matrixColumnLabel(m.ItemID, m.Label, lang, maskIP)
				headerMin := minColW
				headerMax := min(maxColW, 200)
				if wide && strings.HasPrefix(m.ItemID, "service.") {
					headerMin = 78
					headerMax = 140
				}
				l.columns = append(l.columns, max(headerMin, min(headerMax, int(math.Ceil(face.measureW(label, 12, weightSemiBold)))+colPad)))
				if m.BackendID != "" && !slices.Contains(l.backends, m.BackendID) {
					l.backends = append(l.backends, m.BackendID)
				}
			}
			if m.ItemID == "topology.node_entry" {
				l.columns[i] = max(148, l.columns[i])
			}
			if isBandwidthMetric(m) && !wide {
				l.columns[i] = max(108, l.columns[i])
			}
			valCap := maxColW
			if wide && strings.HasPrefix(m.ItemID, "service.") {
				valCap = 148
			}
			extraCellPad := colPad
			if useMatrixBadge(m) {
				extraCellPad += 12
			}
			valW := int(math.Ceil(face.measureW(matrixValueLang(m, maskIP, lang), 12, weightSemiBold))) + extraCellPad
			l.columns[i] = max(l.columns[i], min(valCap, valW))
		}
	}
	if l.entry > 0 {
		headerW := int(math.Ceil(face.measureW(entryColTitleLang(maskIP, lang), 12, weightSemiBold))) + 24
		l.entry = max(l.entry, headerW)
	}
	protoW := matrixColProtoW
	if l.hideProto {
		protoW = 0
	}
	// Outer horizontal margins (matrixMargin * 2) + inner table columns: idx + name + proto + entry + metrics + rightPad(8)
	fixedW := matrixMargin*2 + matrixColIdxW + protoW + 8
	l.width = fixedW + l.name + l.entry
	for _, w := range l.columns {
		l.width += w
	}

	// Gently compact very wide matrices so 2x HiDPI stays within maxRenderWidth/2 (4096 logical px).
	const maxLogical2x = maxRenderWidth / 2
	if l.width > maxLogical2x && len(l.columns) > 0 {
		targetCols := maxLogical2x - fixedW
		if l.name > 170 {
			l.name = 170
		}
		if l.entry > 144 {
			l.entry = 144
		}
		avail := targetCols - l.name - l.entry
		sumCols := 0
		for _, w := range l.columns {
			sumCols += w
		}
		if avail > 0 && sumCols > avail {
			for i, w := range l.columns {
				scaled := w * avail / sumCols
				l.columns[i] = max(74, scaled)
			}
		}
		l.width = fixedW + l.name + l.entry
		for _, w := range l.columns {
			l.width += w
		}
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
	offset  int
}

type matrixSummaryStats struct {
	okNodes         int
	issueNodes      int
	hasBestLatency  bool
	bestLatency     float64
	hasPeakDownload bool
	peakDownload    float64
	hasPeakUpload   bool
	peakUpload      float64
	completedNodes  int
	totalNodes      int
	pendingNodes    int
	canceledNodes   int
	serviceCells    int
	fullUnlocks     int
	partialUnlocks  int
}

type summaryItem struct {
	label string
	val   string
	col   color.RGBA
}

type preparedMatrix struct {
	layout       matrixLayout
	headerRowH   int
	rows         []measuredMatrixRow
	bodyH        int
	success      []int
	rated        []int
	colMaxBW     []float64
	colBWCount   []int
	pureUnlock   bool
	stats        matrixSummaryStats
	summaryItems []summaryItem
	sortTag      string
}

func (l matrixLayout) prepare(face *fontFace, v model.ReportView, pureUnlock bool, opts Options) preparedMatrix {
	lang := opts.effectiveLang()

	headerRowH := 32
	if len(l.backends) > 1 {
		headerRowH = 42
	}

	mRows := make([]measuredMatrixRow, len(v.Nodes))
	success := make([]int, len(l.columns))
	rated := make([]int, len(l.columns))
	colMaxBW := make([]float64, len(l.columns))
	colBWCount := make([]int, len(l.columns))
	bodyH := 0

	var stats matrixSummaryStats
	ns := nodeStats(v.Nodes)
	stats.okNodes, stats.issueNodes = ns.Healthy, ns.Issues
	stats.completedNodes, stats.pendingNodes, stats.canceledNodes = ns.Completed, ns.Pending, ns.Canceled
	stats.totalNodes = len(v.Nodes)

	for r, n := range v.Nodes {
		names := wrapTextW(face, printableName(n.Name), 13, weightSemiBold, l.name-14)
		var entries []string
		if l.entry > 0 {
			entries = wrapTextW(face, n.Entrance, 12, weightRegular, l.entry-14)
		}
		rh := max(matrixRowMinH, max(len(names)*18+14, len(entries)*17+14))
		cells := make([][]string, len(n.Metrics))
		hasBadge := false
		for i, m := range n.Metrics {
			if useMatrixBadge(m) {
				hasBadge = true
			}
			cells[i] = wrapTextW(face, matrixValueLang(m, l.maskIP, lang), 12, weightSemiBold, l.columns[i]-14)
			lineH := 17
			pad := 14
			if useMatrixBadge(m) {
				pad = 16
			}
			rh = max(rh, len(cells[i])*lineH+pad)
			if i < len(success) && m.Status == model.StatusSuccess {
				success[i]++
			}
			if i < len(rated) && !awaiting(m.Status) {
				rated[i]++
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
				if (m.ItemID == "bandwidth.upload" || m.Kind == model.MetricUpload) && m.Unit == model.UnitMegabit && (!stats.hasPeakUpload || m.Value > stats.peakUpload) {
					stats.hasPeakUpload = true
					stats.peakUpload = m.Value
				}
				if i < len(colMaxBW) && isBandwidthMetric(m) {
					if m.Value > 0 {
						colBWCount[i]++
					}
					if m.Value > colMaxBW[i] {
						colMaxBW[i] = m.Value
					}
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
		if hasBadge && rh < matrixBadgeRowH {
			rh = matrixBadgeRowH
		}
		mRows[r] = measuredMatrixRow{names: names, entries: entries, cells: cells, h: rh, offset: bodyH}
		bodyH += rh
	}

	pm := preparedMatrix{
		layout:     l,
		headerRowH: headerRowH,
		rows:       mRows,
		bodyH:      bodyH,
		success:    success,
		rated:      rated,
		colMaxBW:   colMaxBW,
		colBWCount: colBWCount,
		pureUnlock: pureUnlock,
		stats:      stats,
		sortTag:    sortByLabelLang(opts.effectiveSortBy(), lang),
	}
	pm.buildSummaryItems(v, opts)
	return pm
}

func (p *preparedMatrix) buildSummaryItems(v model.ReportView, opts Options) {
	if len(v.Nodes) == 0 {
		return
	}
	lang := opts.effectiveLang()
	loc := localeFor(lang)
	pal := paletteForOptions(opts)

	var items []summaryItem
	if p.stats.pendingNodes > 0 || p.stats.canceledNodes > 0 {
		items = append(items, summaryItem{label: loc.kpiCompleted, val: fmt.Sprintf("%d/%d", p.stats.completedNodes, p.stats.totalNodes), col: pal.ink})
	}
	healthyCol := pal.ink
	if p.stats.completedNodes > 0 {
		pct := 100 * float64(p.stats.okNodes) / float64(p.stats.completedNodes)
		healthyCol = pal.rateTone(pct)
	}
	items = append(items, summaryItem{label: loc.kpiHealthy, val: fmt.Sprintf("%d/%d", p.stats.okNodes, p.stats.completedNodes), col: healthyCol})
	if p.stats.issueNodes > 0 {
		items = append(items, summaryItem{label: loc.kpiIssues, val: fmt.Sprintf("%d", p.stats.issueNodes), col: pal.failure})
	}
	if p.stats.pendingNodes > 0 {
		items = append(items, summaryItem{label: loc.kpiPending, val: fmt.Sprintf("%d", p.stats.pendingNodes), col: pal.muted})
	}
	if p.stats.canceledNodes > 0 {
		items = append(items, summaryItem{label: loc.kpiCanceled, val: fmt.Sprintf("%d", p.stats.canceledNodes), col: pal.muted})
	}
	if p.stats.hasBestLatency {
		items = append(items, summaryItem{label: loc.kpiBestLatency, val: fmt.Sprintf("%.1f ms", p.stats.bestLatency), col: pal.latencyTone(p.stats.bestLatency)})
	}
	if p.stats.hasPeakDownload {
		items = append(items, summaryItem{label: loc.kpiPeakDown, val: fmt.Sprintf("%.1f Mbps", p.stats.peakDownload), col: pal.speedTone(p.stats.peakDownload, false)})
	} else if p.stats.hasPeakUpload {
		items = append(items, summaryItem{label: loc.kpiPeakUp, val: fmt.Sprintf("%.1f Mbps", p.stats.peakUpload), col: pal.speedTone(p.stats.peakUpload, true)})
	}
	if p.stats.serviceCells > 0 {
		items = append(items, summaryItem{label: loc.kpiFullUnlock, val: fmt.Sprintf("%d", p.stats.fullUnlocks), col: pal.success})
		if p.stats.partialUnlocks > 0 {
			items = append(items, summaryItem{label: loc.kpiOriginals, val: fmt.Sprintf("%d", p.stats.partialUnlocks), col: pal.partial})
		}
	}
	p.summaryItems = items
}

func formatSummaryLine(items []summaryItem, extra []string) string {
	parts := make([]string, 0, len(items)+len(extra))
	for _, it := range items {
		parts = append(parts, it.label+" "+it.val)
	}
	for _, ex := range extra {
		if strings.TrimSpace(ex) != "" {
			parts = append(parts, ex)
		}
	}
	return strings.Join(parts, " · ")
}

func isContinuationPage(page model.Page) bool {
	return page.Index > 0
}

func showBottomFooter(page model.Page) bool {
	return page.TotalPages <= 1 || page.Index >= page.TotalPages-1
}

// drawMinimalTopBar renders either the 46pt first-page bar (title + timestamp +
// single-line summary) or the 28pt continuation-page bar (title · page X/Y).
func drawMinimalTopBar(c sheetCanvas, width int, title string, state model.TaskState, timestamp string, summaryLine string, contRight string, page model.Page, lang string) int {
	pal := c.pal
	loc := localeFor(lang)
	const padX = matrixMargin
	innerW := width - 2*padX

	if isContinuationPage(page) {
		c.rect(0, 0, width, matrixContHeaderH, pal.surface)
		c.rect(0, matrixContHeaderH-1, width, 1, pal.border)

		rightW := 0
		if contRight != "" {
			rightText := fitW(c.face, contRight, 11, weightRegular, max(60, innerW/3))
			rightW = int(math.Ceil(c.face.measureW(rightText, 11, weightRegular))) + 12
			c.textRightMidW(width-padX, 0, matrixContHeaderH-1, 11, weightRegular, rightText, pal.subtle)
		}
		leftText := title + " · " + loc.pageOf(page.Index+1, max(1, page.TotalPages))
		c.textMidW(padX, 0, matrixContHeaderH-1, 13, weightSemiBold, fitW(c.face, leftText, 13, weightSemiBold, max(80, innerW-rightW)), pal.ink)
		return matrixContHeaderH
	}

	c.rect(0, 0, width, matrixHeaderH, pal.surface)
	c.rect(0, matrixHeaderH-1, width, 1, pal.border)

	// Row 1: 16pt bold title on left (+ compact non-completed state text), 11pt timestamp on right.
	tsW := int(math.Ceil(c.face.measureW(timestamp, 11, weightRegular)))
	c.textRightMidW(width-padX, 3, 21, 11, weightRegular, timestamp, pal.subtle)

	titleMaxW := max(80, innerW-tsW-14)
	stateBadgeW := 0
	stateLabel := ""
	if state != "" && state != model.TaskCompleted {
		stateLabel = TaskStateLabelLang(state, lang)
		stateBadgeW = int(math.Ceil(c.face.measureW(stateLabel, 11, weightSemiBold))) + 18
		titleMaxW = max(80, titleMaxW-stateBadgeW-8)
	}
	fittedTitle := fitW(c.face, title, 16, weightBold, titleMaxW)
	c.textMidW(padX, 3, 21, 16, weightBold, fittedTitle, pal.ink)
	if stateLabel != "" {
		tw := int(math.Ceil(c.face.measureW(fittedTitle, 16, weightBold)))
		pc := pal.statePill(state)
		bx := padX + tw + 8
		bw := stateBadgeW - 4
		c.roundRect(bx, 5, bw, 18, 4, pc.bg)
		c.textCenterMidW(bx, bw, 5, 18, 11, weightSemiBold, stateLabel, pc.fg)
	}

	// Row 2: 12pt compact single-line summary.
	if summaryLine != "" {
		c.textMidW(padX, 24, 19, 12, weightMedium, fitW(c.face, summaryLine, 12, weightMedium, innerW), pal.muted)
	}
	return matrixHeaderH
}

func (p preparedMatrix) draw(img *image.RGBA, face *fontFace, v model.ReportView, pal reportPalette, scale int, opts Options) int {
	l := p.layout
	c := sheetCanvas{img: img, face: face, pal: pal, scale: scale}
	s := c.s()
	lang := opts.effectiveLang()
	loc := localeFor(lang)
	const margin = matrixMargin
	cardW := l.width - 2*margin
	brand := opts.effectiveBrand()
	customFooter := opts.effectiveFooter()

	var backendNames []string
	for _, id := range l.backends {
		if name := loc.localizeBackendName(v.BackendNames[id]); name != "" {
			backendNames = append(backendNames, name)
		}
	}

	var extraSummary []string
	if v.Page.TotalPages > 1 {
		extraSummary = append(extraSummary, loc.pageOf(v.Page.Index+1, v.Page.TotalPages))
	}
	if len(backendNames) > 0 {
		extraSummary = append(extraSummary, loc.backendLabel(backendNames))
	}
	if p.sortTag != "" {
		extraSummary = append(extraSummary, p.sortTag)
	}
	summaryLine := formatSummaryLine(p.summaryItems, extraSummary)
	if len(v.Nodes) == 0 {
		summaryLine = loc.nodeCount(0)
	}
	totalNodes := max(v.Page.Total, len(v.Nodes))
	contRight := loc.backendLabel(backendNames)
	if contRight == "" {
		contRight = loc.totalNodesFooter(totalNodes)
	}

	// 1. Minimalist Top Bar (46pt first page, 28pt continuation pages)
	headerH := drawMinimalTopBar(c, l.width, v.Title, v.State, v.GeneratedAt.Format(reportTimestampFormat), summaryLine, contRight, v.Page, lang)
	topGap := 10
	if isContinuationPage(v.Page) {
		topGap = 8
	}
	y := headerH + topGap

	// Empty node set fallback card
	if len(v.Nodes) == 0 {
		msg := loc.emptyNotice
		if v.Failure != nil {
			msg = failureTextLang(v.Failure, lang)
		}
		lines := wrapTextW(face, msg, 13, weightMedium, cardW-32)
		eh := max(60, len(lines)*20+28)
		c.card(margin, y, cardW, eh, 8)
		col := pal.muted
		if v.Failure != nil {
			col = pal.failure
		}
		startY := y + (eh-len(lines)*20)/2
		for i, line := range lines {
			c.textMidW(margin+16, startY+i*20, 20, 13, weightSemiBold, line, col)
		}
		y += eh + 10
		if showBottomFooter(v.Page) {
			drawReportFooter(c, margin, y, cardW, brand, customFooter, loc.totalNodesFooter(totalNodes))
			return y + reportFooterH + 6
		}
		return y
	}

	var bandMinY, bandMaxY int
	if img != nil {
		bandMinY, bandMaxY = img.Bounds().Min.Y, img.Bounds().Max.Y
	}

	colProtoW := matrixColProtoW
	if l.hideProto {
		colProtoW = 0
	}
	totalCardH := p.headerRowH + p.bodyH + matrixSummaryRowH
	c.card(margin, y, cardW, totalCardH, 8)

	// 2. Clean Table Header (no column-group band)
	colX := margin
	nameX := colX + matrixColIdxW
	protoX := nameX + l.name
	entryX := protoX + colProtoW
	if img == nil || ((y+p.headerRowH)*s > bandMinY && y*s < bandMaxY) {
		c.roundRect(margin+1, y+1, cardW-2, p.headerRowH-1, 7, pal.surfaceSubtle)
		c.rect(margin+1, y+p.headerRowH-8, cardW-2, 8, pal.surfaceSubtle)
		c.rect(margin+1, y+p.headerRowH-1, cardW-2, 1, pal.border)

		c.textCenterMidW(colX, matrixColIdxW, y, p.headerRowH, 12, weightSemiBold, "#", pal.subtle)
		c.textMidW(nameX+6, y, p.headerRowH, 12, weightSemiBold, loc.colNode, pal.inkSecondary)
		if !l.hideProto {
			c.textMidW(protoX+6, y, p.headerRowH, 12, weightSemiBold, loc.colProto, pal.inkSecondary)
		}
		if l.entry > 0 {
			c.textMidW(entryX+6, y, p.headerRowH, 12, weightSemiBold, fitW(face, entryColTitleLang(l.maskIP, lang), 12, weightSemiBold, l.entry-12), pal.inkSecondary)
		}
		x := entryX + l.entry
		for i, m := range v.Nodes[0].Metrics {
			label := matrixColumnLabel(m.ItemID, m.Label, lang, l.maskIP)
			if len(l.backends) > 1 {
				c.textCenterMidW(x, l.columns[i], y+3, 18, 12, weightSemiBold, fitW(face, label, 12, weightSemiBold, l.columns[i]-8), pal.inkSecondary)
				c.textCenterMidW(x, l.columns[i], y+21, 17, 11, weightMedium, fitW(face, loc.localizeBackendName(v.BackendNames[m.BackendID]), 11, weightMedium, l.columns[i]-8), pal.muted)
			} else {
				c.textCenterMidW(x, l.columns[i], y, p.headerRowH, 12, weightSemiBold, fitW(face, label, 12, weightSemiBold, l.columns[i]-8), pal.inkSecondary)
			}
			x += l.columns[i]
		}
	}

	// 3. Table Body Rows (band-culled, 32-34pt compact height, zero cell progress bars)
	bodyY := y + p.headerRowH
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

		c.textCenterMidW(colX, matrixColIdxW, ry, mr.h, 12, weightMedium, fmt.Sprintf("%02d", v.Page.Index*v.Page.Size+r+1), pal.subtle)

		if len(mr.names) == 1 {
			c.textMidW(nameX+6, ry, mr.h, 13, weightSemiBold, mr.names[0], pal.ink)
		} else {
			startY := ry + (mr.h-len(mr.names)*18)/2
			for i, line := range mr.names {
				c.textW(nameX+6, startY+i*18, 13, weightSemiBold, line, pal.ink)
			}
		}

		if !l.hideProto {
			proto := strings.ToUpper(strings.TrimSpace(n.Protocol))
			if proto == "" {
				c.textMidW(protoX+6, ry, mr.h, 12, weightRegular, "—", pal.subtle)
			} else {
				pText := fitW(face, proto, 11, weightMedium, colProtoW-10)
				c.textMidW(protoX+6, ry, mr.h, 11, weightMedium, pText, pal.muted)
			}
		}

		if l.entry > 0 {
			if len(mr.entries) == 1 {
				c.textMidW(entryX+6, ry, mr.h, 12, weightRegular, mr.entries[0], pal.inkSecondary)
			} else {
				startY := ry + (mr.h-len(mr.entries)*17)/2
				for i, line := range mr.entries {
					c.textW(entryX+6, startY+i*17, 12, weightRegular, line, pal.inkSecondary)
				}
			}
		}

		x := entryX + l.entry
		for i, m := range n.Metrics {
			cw := l.columns[i]
			if useMatrixBadge(m) {
				bg, _, fg := pal.metricBadge(m)
				if len(mr.cells[i]) == 1 {
					txt := mr.cells[i][0]
					tw := int(math.Ceil(face.measureW(txt, 12, weightSemiBold)))
					maxBW := cw - 8
					bw := min(maxBW, max(40, tw+14))
					bh := 22
					bx := x + (cw-bw)/2
					by := ry + (mr.h-bh)/2
					c.roundRect(bx, by, bw, bh, 5, bg)
					c.textCenterMidW(bx, bw, by, bh, 12, weightSemiBold, txt, fg)
				} else {
					padX, padY := 5, 4
					c.roundRect(x+padX, ry+padY, cw-padX*2, mr.h-padY*2, 5, bg)
					startY := ry + (mr.h-len(mr.cells[i])*17)/2
					for j, line := range mr.cells[i] {
						tw := face.measureW(line, 12, weightSemiBold)
						c.textW(x+int((float64(cw)-tw)/2.0), startY+j*17, 12, weightSemiBold, line, fg)
					}
				}
			} else if isBandwidthMetric(m) && m.HasValue && m.Status == model.StatusSuccess {
				isUpload := m.ItemID == "bandwidth.upload" || m.Kind == model.MetricUpload
				fg := pal.speedTone(m.Value, isUpload)
				maxBW := 0.0
				bwCount := 0
				if i < len(p.colMaxBW) {
					maxBW = p.colMaxBW[i]
				}
				if i < len(p.colBWCount) {
					bwCount = p.colBWCount[i]
				}
				isPeak := maxBW > 0 && bwCount >= 2 && m.Value >= maxBW*0.999
				valWt := weightSemiBold
				if isPeak {
					valWt = weightBold
					peakAlpha := 0.08
					if pal.dark {
						peakAlpha = 0.14
					}
					if pal.grading.tintCells {
						peakAlpha += 0.06
					}
					c.roundRectAlpha(x+4, ry+4, cw-8, mr.h-9, 5, fg, peakAlpha)
				} else if pal.grading.tintCells {
					tintAlpha := 0.08
					if pal.dark {
						tintAlpha = 0.14
					}
					c.roundRectAlpha(x+4, ry+4, cw-8, mr.h-9, 5, fg, tintAlpha)
				}
				if len(mr.cells[i]) == 1 {
					c.textCenterMidW(x, cw, ry, mr.h, 12, valWt, mr.cells[i][0], fg)
				} else {
					startY := ry + (mr.h-len(mr.cells[i])*17)/2
					for j, line := range mr.cells[i] {
						tw := face.measureW(line, 12, valWt)
						c.textW(x+int((float64(cw)-tw)/2.0), startY+j*17, 12, valWt, line, fg)
					}
				}
			} else if m.Status == model.StatusSuccess && m.HasValue && (m.Unit == model.UnitMillisecond || m.ItemID == "latency.loss") {
				fg := pal.ink
				if m.Unit == model.UnitMillisecond {
					fg = pal.latencyTone(m.Value)
					if pal.grading.tintCells {
						tintAlpha := 0.08
						if pal.dark {
							tintAlpha = 0.14
						}
						c.roundRectAlpha(x+4, ry+4, cw-8, mr.h-9, 5, fg, tintAlpha)
					}
				} else if m.ItemID == "latency.loss" {
					fg = pal.lossTone(m.Value)
				}
				if len(mr.cells[i]) == 1 {
					c.textCenterMidW(x, cw, ry, mr.h, 12, weightSemiBold, mr.cells[i][0], fg)
				} else {
					startY := ry + (mr.h-len(mr.cells[i])*17)/2
					for j, line := range mr.cells[i] {
						tw := face.measureW(line, 12, weightSemiBold)
						c.textW(x+int((float64(cw)-tw)/2.0), startY+j*17, 12, weightSemiBold, line, fg)
					}
				}
			} else {
				fg := pal.inkSecondary
				if len(mr.cells[i]) == 1 {
					c.textCenterMidW(x, cw, ry, mr.h, 12, weightMedium, mr.cells[i][0], fg)
				} else {
					startY := ry + (mr.h-len(mr.cells[i])*17)/2
					for j, line := range mr.cells[i] {
						tw := face.measureW(line, 12, weightMedium)
						c.textW(x+int((float64(cw)-tw)/2.0), startY+j*17, 12, weightMedium, line, fg)
					}
				}
			}
			x += cw
		}

		c.rect(margin+1, ry+mr.h-1, cardW-2, 1, pal.rule)
	}

	// 4. Compact Text-Only Availability Summary Row (28pt, zero progress bars)
	ry := bodyY + p.bodyH
	if img != nil && (ry+matrixSummaryRowH)*s > bandMinY && ry*s < bandMaxY {
		c.roundRect(margin+1, ry, cardW-2, matrixSummaryRowH-1, 7, pal.surfaceSubtle)
		c.rect(margin+1, ry, cardW-2, 8, pal.surfaceSubtle)
		c.rect(margin+1, ry, cardW-2, 1, pal.border)
		footerLabel := loc.rateAvail
		if v.Page.TotalPages > 1 {
			footerLabel = loc.rateAvailPage
		}
		if p.pureUnlock {
			footerLabel = loc.rateUnlock
			if v.Page.TotalPages > 1 {
				footerLabel = loc.rateUnlockPage
			}
		}
		c.textMidW(margin+12, ry, matrixSummaryRowH, 12, weightSemiBold, footerLabel, pal.inkSecondary)

		x := entryX + l.entry
		for i, cw := range l.columns {
			if i < len(p.rated) && p.rated[i] == 0 && len(v.Nodes) > 0 {
				c.textCenterMidW(x, cw, ry, matrixSummaryRowH, 12, weightSemiBold, loc.noRate, pal.subtle)
			} else if len(v.Nodes) > 0 && i < len(v.Nodes[0].Metrics) {
				pct := 100 * float64(p.success[i]) / float64(p.rated[i])
				rc := pal.rateTone(pct)
				c.textCenterMidW(x, cw, ry, matrixSummaryRowH, 12, weightBold, fmt.Sprintf("%.1f%%", pct), rc)
			}
			x += cw
		}
	}

	y += totalCardH + 10

	// Optional task-level failure banner
	if v.Failure != nil {
		fLines := wrapTextW(face, failureTextLang(v.Failure, lang), 12, weightSemiBold, cardW-28)
		fh := len(fLines)*18 + 16
		c.roundRectBorder(margin, y, cardW, fh, 6, pal.calloutErrorBg, pal.calloutErrorBorder)
		for i, line := range fLines {
			c.textW(margin+12, y+8+i*18, 12, weightSemiBold, line, pal.calloutErrorTitle)
		}
		y += fh + 8
	}

	// 5. Single-Line Bottom Footer (24pt, single-page or last page only; never duplicates timestamp)
	if !showBottomFooter(v.Page) {
		return y
	}
	drawReportFooter(c, margin, y, cardW, brand, customFooter, loc.totalNodesFooter(totalNodes))
	return y + reportFooterH + 6
}

func drawReportFooter(c sheetCanvas, x, y, w int, brand, customFooter, rightText string) {
	left := brand
	if customFooter != "" {
		if left != "" {
			left += " · " + customFooter
		} else {
			left = customFooter
		}
	}
	rightW := 0
	if rightText != "" {
		rightW = int(math.Ceil(c.face.measureW(rightText, 12, weightRegular))) + 14
		c.textRightMidW(x+w, y, reportFooterH, 12, weightRegular, rightText, c.pal.subtle)
	}
	maxLeftW := max(100, w-rightW)
	c.textMidW(x, y, reportFooterH, 12, weightMedium, fitW(c.face, left, 12, weightMedium, maxLeftW), c.pal.subtle)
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
		token, _, _, _ := nextTextToken(s[i:])
		used += face.measureW(token, size, weight)
		if used > room {
			return s[:i] + "…"
		}
		i += len(token)
	}
	return s
}
