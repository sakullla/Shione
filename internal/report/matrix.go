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

type matrixLayout struct {
	width, name, entry int
	hideProto          bool
	maskIP             bool
	lang               string
	columns            []int
	backends           []string
}

type colGroupKind int

const (
	colGroupConnectivity colGroupKind = iota + 1
	colGroupBandwidth
	colGroupNetwork
	colGroupUnlock
	colGroupOther
)

type colGroupSpan struct {
	label    string
	startCol int // index into metric columns (-1 for base columns)
	endCol   int // exclusive
	x, w     int
}

func metricGroupKind(m model.MetricView) colGroupKind {
	switch {
	case strings.HasPrefix(m.ItemID, "service.") || m.Kind == model.MetricService:
		return colGroupUnlock
	case strings.HasPrefix(m.ItemID, "bandwidth.") || m.Kind == model.MetricDownload || m.Kind == model.MetricUpload:
		return colGroupBandwidth
	case strings.HasPrefix(m.ItemID, "latency.") || strings.HasPrefix(m.ItemID, "connectivity.") ||
		m.Kind == model.MetricLatency || m.Kind == model.MetricHTTP || m.Kind == model.MetricPacketLoss:
		return colGroupConnectivity
	case strings.HasPrefix(m.ItemID, "topology.") || strings.HasPrefix(m.ItemID, "network.") ||
		strings.HasPrefix(m.ItemID, "node.") || m.Kind == model.MetricTopology:
		return colGroupNetwork
	default:
		return colGroupOther
	}
}

func (g colGroupKind) label(loc reportLocale) string {
	switch g {
	case colGroupConnectivity:
		return loc.groupConnectivity
	case colGroupBandwidth:
		return loc.groupBandwidth
	case colGroupNetwork:
		return loc.groupNetwork
	case colGroupUnlock:
		return loc.groupUnlock
	default:
		return loc.groupOther
	}
}

func matrixValue(m model.MetricView, maskIP bool) string {
	return matrixValueLang(m, maskIP, model.ReportLangZH)
}

func matrixValueLang(m model.MetricView, maskIP bool, lang string) string {
	if awaiting(m.Status) || m.Status == StatusMissing || m.Status == StatusUnselected {
		return StatusLabelLang(m.Status, lang)
	}
	if m.ItemID == "topology.exit_ip" && m.HasText {
		return maskExitIPDisplayLang(m.Text, m.Network, maskIP, lang)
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
// timeouts, warnings, service unlocks, STUN NAT types, and IP risk) so normal
// latency/loss numbers stay airy, clean, and fast to scan without box clutter.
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
		name:      188,
		hideProto: opts.hidesColumn("protocol"),
		maskIP:    maskIP,
		lang:      lang,
	}
	colCount := 0
	if len(v.Nodes) > 0 {
		colCount = len(v.Nodes[0].Metrics)
	}
	wide := colCount >= 6
	minColW := 102
	maxColW := 240
	maxNameW := 340
	maxEntryW := 280
	colPad := 28
	if wide {
		minColW = 86
		maxColW = 156
		maxNameW = 260
		maxEntryW = 216
		colPad = 20
	}

	for _, n := range v.Nodes {
		if n.Entrance != "" && !hasEntryMetric(n) {
			l.entry = max(l.entry, min(maxEntryW, int(math.Ceil(face.measureW(n.Entrance, 12, weightRegular)))+22))
		}
		l.name = max(l.name, min(maxNameW, int(math.Ceil(face.measureW(printableName(n.Name), 14, weightSemiBold)))+26))
		for i, m := range n.Metrics {
			if len(l.columns) <= i {
				label := localizeItemLabel(m.ItemID, m.Label, lang, maskIP)
				headerMin := minColW
				headerMax := min(maxColW, 220)
				if wide && strings.HasPrefix(m.ItemID, "service.") {
					headerMin = 82
					headerMax = 148
				}
				l.columns = append(l.columns, max(headerMin, min(headerMax, int(math.Ceil(face.measureW(label, 12, weightSemiBold)))+colPad)))
				if m.BackendID != "" && !slices.Contains(l.backends, m.BackendID) {
					l.backends = append(l.backends, m.BackendID)
				}
			}
			if m.ItemID == "topology.node_entry" {
				l.columns[i] = max(172, l.columns[i])
			}
			if isBandwidthMetric(m) && !wide {
				l.columns[i] = max(116, l.columns[i])
			}
			valCap := maxColW
			if wide && strings.HasPrefix(m.ItemID, "service.") {
				valCap = 156
			}
			extraCellPad := colPad
			if useMatrixBadge(m) {
				extraCellPad += 18
			}
			valW := int(math.Ceil(face.measureW(matrixValueLang(m, maskIP, lang), 13, weightSemiBold))) + extraCellPad
			l.columns[i] = max(l.columns[i], min(valCap, valW))
		}
	}
	if l.entry > 0 {
		headerW := int(math.Ceil(face.measureW(entryColTitleLang(maskIP, lang), 12, weightSemiBold))) + 24
		l.entry = max(l.entry, headerW)
	}
	protoW := 82
	if l.hideProto {
		protoW = 0
	}
	// Outer horizontal margins (24 * 2) + inner card columns: idx(48) + name + proto + entry + metrics + rightPad(10)
	fixedW := 48 + 48 + protoW + 10
	l.width = fixedW + l.name + l.entry
	for _, w := range l.columns {
		l.width += w
	}

	// Compact wide matrices gently to avoid needlessly exceeding 2x maxRenderWidth (4096 logical px).
	const maxLogical2x = maxRenderWidth / 2
	if l.width > maxLogical2x && len(l.columns) > 0 {
		targetCols := maxLogical2x - fixedW
		if l.name > 180 {
			l.name = 180
		}
		if l.entry > 156 {
			l.entry = 156
		}
		avail := targetCols - l.name - l.entry
		sumCols := 0
		for _, w := range l.columns {
			sumCols += w
		}
		if avail > 0 && sumCols > avail {
			for i, w := range l.columns {
				scaled := w * avail / sumCols
				l.columns[i] = max(78, scaled)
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
	offset  int // distance from the top of the table body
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

const (
	matrixHeaderH    = 88
	kpiCardH         = 68
	kpiCardGap       = 12
	matrixFooterRowH = 52
)

type summaryKPI struct {
	dot      color.RGBA
	label    string
	val      string
	sub      string
	subCol   color.RGBA
	col      color.RGBA
	hasGauge bool
	gaugePct float64
	gaugeCol color.RGBA
	gaugeEnd color.RGBA
	lw       int
	vw       int
	need     int
}

type preparedMatrix struct {
	layout       matrixLayout
	groupHeaderH int
	headerRowH   int
	groups       []colGroupSpan
	groupBounds  map[int]bool // metric column indices that start a new visual group
	rows         []measuredMatrixRow
	bodyH        int
	success      []int
	rated        []int
	colMaxBW     []float64
	colBWCount   []int
	pureUnlock   bool
	showFooter   bool
	stats        matrixSummaryStats
	summaryRows  [][]summaryKPI
	summaryH     int
	sortTag      string
	sortTagW     int
	sortOnRow0   bool
}

func (l matrixLayout) prepare(face *fontFace, v model.ReportView, pureUnlock, showFooter bool, opts Options) preparedMatrix {
	lang := opts.effectiveLang()
	loc := localeFor(lang)

	headerRowH := 36
	if len(l.backends) > 1 {
		headerRowH = 50
	}

	// Detect column groups for wide / mixed matrices.
	groupHeaderH := 0
	var groups []colGroupSpan
	groupBounds := map[int]bool{}
	if len(v.Nodes) > 0 && len(v.Nodes[0].Metrics) > 0 {
		distinct := map[colGroupKind]bool{}
		kinds := make([]colGroupKind, len(v.Nodes[0].Metrics))
		for i, m := range v.Nodes[0].Metrics {
			k := metricGroupKind(m)
			kinds[i] = k
			distinct[k] = true
		}
		if len(distinct) >= 2 || len(kinds) >= 4 {
			groupHeaderH = 24
			const margin = 24
			const colIdxW = 48
			colProtoW := 82
			if l.hideProto {
				colProtoW = 0
			}
			baseW := colIdxW + l.name + colProtoW + l.entry
			groups = append(groups, colGroupSpan{
				label:    loc.groupBase,
				startCol: -1,
				endCol:   0,
				x:        margin,
				w:        baseW,
			})
			cx := margin + baseW
			for i := 0; i < len(kinds); {
				j := i + 1
				for j < len(kinds) && kinds[j] == kinds[i] {
					j++
				}
				spanW := 0
				for k := i; k < j; k++ {
					spanW += l.columns[k]
				}
				groupBounds[i] = true
				groups = append(groups, colGroupSpan{
					label:    kinds[i].label(loc),
					startCol: i,
					endCol:   j,
					x:        cx,
					w:        spanW,
				})
				cx += spanW
				i = j
			}
		}
	}

	mRows := make([]measuredMatrixRow, len(v.Nodes))
	success := make([]int, len(l.columns))
	colMaxBW := make([]float64, len(l.columns))
	colBWCount := make([]int, len(l.columns))
	bodyH := 0
	var stats matrixSummaryStats
	ns := nodeStats(v.Nodes)
	stats.okNodes, stats.issueNodes = ns.Healthy, ns.Issues
	stats.completedNodes, stats.pendingNodes, stats.canceledNodes = ns.Completed, ns.Pending, ns.Canceled
	stats.totalNodes = len(v.Nodes)
	rated := make([]int, len(l.columns))
	for r, n := range v.Nodes {

		names := wrapTextW(face, printableName(n.Name), 14, weightSemiBold, l.name-18)
		var entries []string
		if l.entry > 0 {
			entries = wrapTextW(face, n.Entrance, 12, weightRegular, l.entry-18)
		}
		rh := max(44, max(len(names)*20+16, len(entries)*18+16))
		cells := make([][]string, len(n.Metrics))
		for i, m := range n.Metrics {
			cells[i] = wrapTextW(face, matrixValueLang(m, l.maskIP, lang), 13, weightSemiBold, l.columns[i]-20)
			rh = max(rh, len(cells[i])*18+22)
			if i < len(success) && m.Status == model.StatusSuccess {
				success[i]++
			}
			// Availability counts only cells that already have a result.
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
		mRows[r] = measuredMatrixRow{names: names, entries: entries, cells: cells, h: rh, offset: bodyH}
		bodyH += rh
	}

	pm := preparedMatrix{
		layout:       l,
		groupHeaderH: groupHeaderH,
		headerRowH:   headerRowH,
		groups:       groups,
		groupBounds:  groupBounds,
		rows:         mRows,
		bodyH:        bodyH,
		success:      success,
		rated:        rated,
		colMaxBW:     colMaxBW,
		colBWCount:   colBWCount,
		pureUnlock:   pureUnlock,
		showFooter:   showFooter,
		stats:        stats,
	}
	pm.layoutSummary(face, v, opts)
	return pm
}

func (p *preparedMatrix) layoutSummary(face *fontFace, v model.ReportView, opts Options) {
	if len(v.Nodes) == 0 {
		return
	}
	lang := opts.effectiveLang()
	loc := localeFor(lang)
	pal := paletteFor(opts.effectiveTheme())
	cardW := p.layout.width - 48

	p.sortTag = sortByLabelLang(opts.effectiveSortBy(), lang)
	if p.sortTag != "" {
		p.sortTagW = int(math.Ceil(face.measureW(p.sortTag, 11, weightMedium))) + 14
	}

	// "Healthy x/y": y counts nodes that already have every result, so a
	// running task does not read as a list of failures.
	var items []summaryKPI
	// While nodes are still pending (or were canceled), lead with
	// "Completed x/total" so the healthy denominator is not read as the
	// page's node count.
	if p.stats.pendingNodes > 0 || p.stats.canceledNodes > 0 {
		items = append(items, summaryKPI{dot: pal.accent, label: loc.kpiCompleted, val: fmt.Sprintf("%d/%d", p.stats.completedNodes, p.stats.totalNodes), col: pal.ink})
	}
	healthyKPI := summaryKPI{dot: pal.success, label: loc.kpiHealthy, val: fmt.Sprintf("%d/%d", p.stats.okNodes, p.stats.completedNodes), col: pal.ink}
	if p.stats.completedNodes > 0 {
		pct := 100 * float64(p.stats.okNodes) / float64(p.stats.completedNodes)
		tone := pal.rateTone(pct)
		healthyKPI.sub = fmt.Sprintf("%.0f%%", pct)
		healthyKPI.subCol = tone
		healthyKPI.hasGauge = true
		healthyKPI.gaugePct = pct / 100.0
		healthyKPI.gaugeCol = tone
		if pct >= 80 {
			healthyKPI.gaugeEnd = pal.accent3
		} else {
			healthyKPI.gaugeEnd = tone
		}
	}
	items = append(items, healthyKPI)
	if p.stats.issueNodes > 0 {
		items = append(items, summaryKPI{dot: pal.failure, label: loc.kpiIssues, val: fmt.Sprintf("%d", p.stats.issueNodes), col: pal.failure})
	}
	if p.stats.pendingNodes > 0 {
		items = append(items, summaryKPI{dot: pal.muted, label: loc.kpiPending, val: fmt.Sprintf("%d", p.stats.pendingNodes), col: pal.inkSecondary})
	}
	if p.stats.canceledNodes > 0 {
		items = append(items, summaryKPI{dot: pal.muted, label: loc.kpiCanceled, val: fmt.Sprintf("%d", p.stats.canceledNodes), col: pal.inkSecondary})
	}
	if p.stats.hasBestLatency {
		items = append(items, summaryKPI{dot: pal.latencyTone(p.stats.bestLatency), label: loc.kpiBestLatency, val: fmt.Sprintf("%.1f ms", p.stats.bestLatency), col: pal.latencyTone(p.stats.bestLatency)})
	}
	if p.stats.hasPeakDownload {
		items = append(items, summaryKPI{dot: pal.speedDown, label: loc.kpiPeakDown, val: fmt.Sprintf("%.1f Mbps", p.stats.peakDownload), col: pal.speedDown})
	} else if p.stats.hasPeakUpload {
		items = append(items, summaryKPI{dot: pal.speedUp, label: loc.kpiPeakUp, val: fmt.Sprintf("%.1f Mbps", p.stats.peakUpload), col: pal.speedUp})
	}
	if p.stats.serviceCells > 0 {
		items = append(items, summaryKPI{dot: pal.success, label: loc.kpiFullUnlock, val: fmt.Sprintf("%d", p.stats.fullUnlocks), col: pal.success})
		if p.stats.partialUnlocks > 0 {
			items = append(items, summaryKPI{dot: pal.partial, label: loc.kpiOriginals, val: fmt.Sprintf("%d", p.stats.partialUnlocks), col: pal.partial})
		}
	}

	p.summaryRows, p.summaryH = layoutKPICardRows(face, items, cardW)
	p.sortOnRow0 = true
}

func layoutKPICardRows(face *fontFace, items []summaryKPI, totalW int) ([][]summaryKPI, int) {
	if len(items) == 0 {
		return nil, 0
	}
	maxNeed := 136
	for i := range items {
		items[i].lw = int(math.Ceil(face.measureW(items[i].label, 11, weightMedium)))
		items[i].vw = int(math.Ceil(face.measureW(items[i].val, 19, weightBold)))
		subW := 0
		if items[i].sub != "" && !items[i].hasGauge {
			subW = int(math.Ceil(face.measureW(items[i].sub, 11, weightSemiBold))) + 10
		}
		gaugeExtra := 0
		if items[i].hasGauge {
			gaugeExtra = 52
		}
		need := max(136, max(items[i].lw+34+subW+gaugeExtra, items[i].vw+30+gaugeExtra))
		items[i].need = need
		if need > maxNeed {
			maxNeed = need
		}
	}
	perRow := max(1, (totalW+kpiCardGap)/(maxNeed+kpiCardGap))
	if perRow > len(items) {
		perRow = len(items)
	}
	// Balance items across rows evenly (e.g. 6 items -> 3+3 instead of 5+1).
	rowCount := (len(items) + perRow - 1) / perRow
	rows := make([][]summaryKPI, 0, rowCount)
	start := 0
	for r := 0; r < rowCount; r++ {
		remItems := len(items) - start
		remRows := rowCount - r
		take := (remItems + remRows - 1) / remRows
		rows = append(rows, items[start:start+take])
		start += take
	}
	h := len(rows)*kpiCardH + max(0, len(rows)-1)*kpiCardGap
	return rows, h
}

func (p preparedMatrix) draw(img *image.RGBA, face *fontFace, v model.ReportView, pal reportPalette, scale int, opts Options) int {
	l := p.layout
	c := sheetCanvas{img: img, face: face, pal: pal, scale: scale}
	s := c.s()
	lang := opts.effectiveLang()
	loc := localeFor(lang)
	const margin = 24
	cardW := l.width - 2*margin
	brand := opts.effectiveBrand()
	customFooter := opts.effectiveFooter()

	// 1. Modern Hero Header with 5pt Brand Gradient Ribbon
	c.sheetHeader(l.width, matrixHeaderH)
	brandW := c.brandWordmark(l.width-margin, 17, 26, brand)
	c.textW(margin, 18, 22, weightBold, fitW(face, v.Title, 22, weightBold, max(80, cardW-brandW-14)), pal.ink)

	pc := pal.statePill(v.State)
	metaY := 52
	pw := c.pill(margin, metaY, 22, 11, TaskStateLabelLang(v.State, lang), pc.bg, pc.border, pc.fg, pc.dot)
	meta := loc.nodeCount(v.Page.Total)
	if v.Page.TotalPages > 1 {
		meta += " · " + loc.pageOf(v.Page.Index+1, v.Page.TotalPages)
	}
	if len(l.backends) > 0 {
		names := make([]string, 0, len(l.backends))
		for _, id := range l.backends {
			names = append(names, loc.localizeBackendName(v.BackendNames[id]))
		}
		meta += " · " + strings.Join(names, loc.listSep)
	}
	rightEdge := l.width - margin
	tsText := v.GeneratedAt.Format(reportTimestampFormat)
	tsW := int(math.Ceil(face.measureW(tsText, 11, weightRegular)))
	rightUsed := tsW + 8
	c.textRightMidW(rightEdge, metaY, 22, 11, weightRegular, tsText, pal.subtle)
	if p.sortTag != "" {
		tagX := rightEdge - tsW - 12 - p.sortTagW
		if tagX > margin+pw+140 {
			c.tag(tagX, metaY, 22, 11, p.sortTag, pal.surfaceSubtle, pal.border, pal.inkSecondary)
			rightUsed += p.sortTagW + 16
		}
	}
	c.textMidW(margin+pw+10, metaY, 22, 12, weightMedium, fitW(face, meta, 12, weightMedium, max(80, l.width-margin*2-pw-12-rightUsed)), pal.muted)

	y := matrixHeaderH + 14

	// Empty node set fallback card (e.g., task failed before producing nodes)
	if len(v.Nodes) == 0 {
		msg := loc.emptyNotice
		if v.Failure != nil {
			msg = failureTextLang(v.Failure, lang)
		}
		lines := wrapTextW(face, msg, 14, weightMedium, cardW-48)
		eh := max(76, len(lines)*22+40)
		c.softShadowCard(margin, y, cardW, eh, 12)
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
		drawReportFooter(c, margin, y, cardW, brand, customFooter, v.GeneratedAt.Format(reportTimestampFormat))
		return y + 30
	}

	// 1.5 Distinct Hero KPI Stat Cards (adaptive grid, zero silent truncation)
	summaryH := p.summaryH
	if summaryH <= 0 {
		summaryH = kpiCardH
	}
	var bandMinY, bandMaxY int
	if img != nil {
		bandMinY, bandMaxY = img.Bounds().Min.Y, img.Bounds().Max.Y
	}
	if img != nil && (y+summaryH+5)*s > bandMinY && (y-1)*s < bandMaxY {
		drawKPICardGrid(c, margin, y, cardW, p.summaryRows)
	}
	y += summaryH + 14

	const colIdxW = 48
	colProtoW := 82
	if l.hideProto {
		colProtoW = 0
	}
	footerRowH := matrixFooterRowH
	totalHeaderH := p.groupHeaderH + p.headerRowH
	totalCardH := totalHeaderH + p.bodyH + footerRowH
	c.softShadowCard(margin, y, cardW, totalCardH, 12)

	// 2. Table Header inside Card (optional group band + column labels)
	colX := margin
	nameX := colX + colIdxW
	protoX := nameX + l.name
	entryX := protoX + colProtoW
	if img == nil || ((y+totalHeaderH)*s > bandMinY && y*s < bandMaxY) {
		if p.groupHeaderH > 0 {
			groupBg := lerpRGBA(pal.surface, pal.surfaceSubtle, 0.52)
			c.roundRect(margin+1, y+1, cardW-2, p.groupHeaderH+8, 11, groupBg)
			c.rect(margin+1, y+p.groupHeaderH, cardW-2, p.headerRowH, pal.surfaceSubtle)
		} else {
			c.roundRect(margin+1, y+1, cardW-2, totalHeaderH, 11, pal.surfaceSubtle)
			c.rect(margin+1, y+totalHeaderH-10, cardW-2, 10, pal.surfaceSubtle)
		}
		c.rect(margin+1, y+totalHeaderH, cardW-2, 1, pal.border)

		if p.groupHeaderH > 0 {
			gy := y
			c.rect(margin+1, gy+p.groupHeaderH, cardW-2, 1, pal.rule)
			for idx, grp := range p.groups {
				if idx > 0 {
					c.rect(grp.x, gy+5, 1, totalHeaderH-10, pal.rule)
				}
				c.textCenterMidW(grp.x, grp.w, gy+1, p.groupHeaderH-1, 10, weightSemiBold, fitW(face, grp.label, 10, weightSemiBold, grp.w-10), pal.muted)
			}
		}

		hy := y + p.groupHeaderH
		c.textCenterMidW(colX, colIdxW, hy, p.headerRowH, 11, weightSemiBold, "#", pal.subtle)
		c.textMidW(nameX+8, hy, p.headerRowH, 12, weightSemiBold, loc.colNode, pal.inkSecondary)
		if !l.hideProto {
			c.textMidW(protoX+8, hy, p.headerRowH, 12, weightSemiBold, loc.colProto, pal.inkSecondary)
		}
		if l.entry > 0 {
			c.textMidW(entryX+8, hy, p.headerRowH, 12, weightSemiBold, fitW(face, entryColTitleLang(l.maskIP, lang), 12, weightSemiBold, l.entry-16), pal.inkSecondary)
		}
		x := entryX + l.entry
		for i, m := range v.Nodes[0].Metrics {
			label := localizeItemLabel(m.ItemID, m.Label, lang, l.maskIP)
			if len(l.backends) > 1 {
				c.textCenterMidW(x, l.columns[i], hy+5, 20, 12, weightSemiBold, fitW(face, label, 12, weightSemiBold, l.columns[i]-12), pal.inkSecondary)
				c.textCenterMidW(x, l.columns[i], hy+25, 18, 10, weightMedium, fitW(face, loc.localizeBackendName(v.BackendNames[m.BackendID]), 10, weightMedium, l.columns[i]-12), pal.subtle)
			} else {
				c.textCenterMidW(x, l.columns[i], hy, p.headerRowH, 12, weightSemiBold, fitW(face, label, 12, weightSemiBold, l.columns[i]-12), pal.inkSecondary)
			}
			x += l.columns[i]
		}
	}

	// 3. Draw only rows intersecting the current band.
	bodyY := y + totalHeaderH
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
				pText := fitW(face, proto, 10, weightSemiBold, colProtoW-24)
				ptw := int(math.Ceil(face.measureW(pText, 10, weightSemiBold)))
				chipW := min(colProtoW-12, ptw+12)
				chipY := ry + (mr.h-20)/2
				c.roundRect(protoX+6, chipY, chipW, 20, 5, pal.surfaceSubtle)
				c.textCenterMidW(protoX+6, chipW, chipY, 20, 10, weightSemiBold, pText, pal.muted)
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
			if p.groupBounds[i] {
				c.rect(x, ry, 1, mr.h-1, pal.rule)
			}
			if useMatrixBadge(m) {
				// De-noised borderless soft semantic micro-block with crisp leading accent dot.
				bg, _, fg := pal.metricBadge(m)
				dotCol := pal.metricDotColor(m)
				if len(mr.cells[i]) == 1 {
					txt := mr.cells[i][0]
					tw := int(math.Ceil(face.measureW(txt, 13, weightSemiBold)))
					maxBW := cw - 10
					showDot := dotCol.A > 0 && tw+24 <= maxBW
					bw := min(maxBW, max(46, tw+16))
					if showDot {
						bw = min(maxBW, max(52, tw+24))
					}
					bh := 24
					bx := x + (cw-bw)/2
					by := ry + (mr.h-bh)/2
					c.roundRect(bx, by, bw, bh, 6, bg)
					if showDot {
						c.circle(float64(bx+9), float64(by)+float64(bh)/2.0, 2.5, dotCol)
						c.textMidW(bx+16, by, bh, 13, weightSemiBold, txt, fg)
					} else {
						c.textCenterMidW(bx, bw, by, bh, 13, weightSemiBold, txt, fg)
					}
				} else {
					padX, padY := 6, 5
					c.roundRect(x+padX, ry+padY, cw-padX*2, mr.h-padY*2, 6, bg)
					startY := ry + (mr.h-len(mr.cells[i])*18)/2
					for j, line := range mr.cells[i] {
						tw := face.measureW(line, 13, weightSemiBold)
						c.textW(x+int((float64(cw)-tw)/2.0), startY+j*18, 13, weightSemiBold, line, fg)
					}
				}
			} else if isBandwidthMetric(m) && m.HasValue && m.Status == model.StatusSuccess {
				fg := pal.speedDown
				fgEnd := pal.speedDownEnd
				if m.ItemID == "bandwidth.upload" || m.Kind == model.MetricUpload {
					fg = pal.speedUp
					fgEnd = pal.speedUpEnd
				}
				maxBW := 0.0
				bwCount := 0
				if i < len(p.colMaxBW) {
					maxBW = p.colMaxBW[i]
				}
				if i < len(p.colBWCount) {
					bwCount = p.colBWCount[i]
				}
				isPeak := maxBW > 0 && bwCount >= 2 && m.Value >= maxBW*0.999
				if isPeak {
					peakAlpha := 0.06
					if pal.dark {
						peakAlpha = 0.11
					}
					c.roundRectAlpha(x+5, ry+4, cw-10, mr.h-9, 6, fg, peakAlpha)
				}
				barTrackW := max(28, cw-24)
				barX := x + (cw-barTrackW)/2
				barY := ry + mr.h - 11
				if maxBW > 0 && m.Value > 0 {
					ratio := math.Min(1.0, math.Max(0.08, m.Value/maxBW))
					c.progressCapsule(barX, barY, barTrackW, 4, ratio, pal.gaugeTrack, fg, fgEnd)
				} else {
					c.progressCapsule(barX, barY, barTrackW, 4, 0, pal.gaugeTrack, fg, fgEnd)
				}
				valWt := weightSemiBold
				if isPeak {
					valWt = weightBold
				}
				if len(mr.cells[i]) == 1 {
					if isPeak {
						tw := face.measureW(mr.cells[i][0], 13, valWt)
						textX := x + int((float64(cw)-tw)/2.0) + 4
						if textX-9 > x+4 {
							c.circle(float64(textX-7), float64(ry+2)+float64(mr.h-13)/2.0, 2.4, fg)
							c.textMidW(textX, ry+2, mr.h-13, 13, valWt, mr.cells[i][0], fg)
						} else {
							c.textCenterMidW(x, cw, ry+2, mr.h-13, 13, valWt, mr.cells[i][0], fg)
						}
					} else {
						c.textCenterMidW(x, cw, ry+2, mr.h-13, 13, valWt, mr.cells[i][0], fg)
					}
				} else {
					startY := ry + (mr.h-12-len(mr.cells[i])*18)/2
					for j, line := range mr.cells[i] {
						tw := face.measureW(line, 13, valWt)
						c.textW(x+int((float64(cw)-tw)/2.0), startY+j*18, 13, valWt, line, fg)
					}
				}
			} else if m.Status == model.StatusSuccess && m.HasValue && (m.Unit == model.UnitMillisecond || m.ItemID == "latency.loss") {
				// Clean semantic numeral + crisp 4pt color-scaled capsule indicator
				fg := pal.ink
				ratio := 0.25
				if m.Unit == model.UnitMillisecond {
					fg = pal.latencyTone(m.Value)
					ratio = math.Max(0.14, math.Min(1.0, m.Value/500.0))
				} else if m.ItemID == "latency.loss" {
					fg = pal.lossTone(m.Value)
					if m.Value <= 0 {
						ratio = 1.0
					} else {
						ratio = math.Max(0.16, math.Min(1.0, m.Value/100.0))
					}
				}
				if len(mr.cells[i]) == 1 {
					c.textCenterMidW(x, cw, ry+2, mr.h-13, 13, weightSemiBold, mr.cells[i][0], fg)
					barW := min(46, max(20, cw-32))
					c.progressCapsule(x+(cw-barW)/2, ry+mr.h-11, barW, 4, ratio, pal.gaugeTrack, fg, fg)
				} else {
					startY := ry + (mr.h-len(mr.cells[i])*18)/2
					for j, line := range mr.cells[i] {
						tw := face.measureW(line, 13, weightSemiBold)
						c.textW(x+int((float64(cw)-tw)/2.0), startY+j*18, 13, weightSemiBold, line, fg)
					}
				}
			} else {
				fg := pal.ink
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

	// 4. Summary Footer Row inside Card (clean availability rate + 5pt progress bar for ALL columns)
	ry := bodyY + p.bodyH
	if img != nil && (ry+footerRowH)*s > bandMinY && ry*s < bandMaxY {
		c.roundRect(margin+1, ry, cardW-2, footerRowH-1, 11, pal.surfaceSubtle)
		c.rect(margin+1, ry, cardW-2, 12, pal.surfaceSubtle)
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
		c.textMidW(margin+14, ry, footerRowH, 13, weightSemiBold, footerLabel, pal.inkSecondary)

		x := entryX + l.entry
		for i, cw := range l.columns {
			if p.groupBounds[i] {
				c.rect(x, ry+6, 1, footerRowH-12, pal.rule)
			}
			if i < len(p.rated) && p.rated[i] == 0 && len(v.Nodes) > 0 {
				c.textCenterMidW(x, cw, ry+6, 22, 13, weightBold, loc.noRate, pal.subtle)
			} else if len(v.Nodes) > 0 && i < len(v.Nodes[0].Metrics) {
				pct := 100 * float64(p.success[i]) / float64(p.rated[i])
				rc := pal.rateTone(pct)
				c.textCenterMidW(x, cw, ry+7, 22, 13, weightBold, fmt.Sprintf("%.1f%%", pct), rc)
				barW := min(cw-24, 74)
				barX := x + (cw-barW)/2
				barY := ry + 34
				c.progressCapsule(barX, barY, barW, 6, pct/100.0, pal.gaugeTrack, rc, rc)
			}
			x += cw
		}
	}

	y += totalCardH + 12

	// Optional task-level failure banner
	if v.Failure != nil {
		fLines := wrapTextW(face, failureTextLang(v.Failure, lang), 13, weightSemiBold, cardW-36)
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
	drawReportFooter(c, margin, y, cardW, brand, customFooter, v.GeneratedAt.Format(reportTimestampFormat))
	return y + 30
}

func drawKPICardGrid(c sheetCanvas, x, y, totalW int, rows [][]summaryKPI) {
	pal := c.pal
	haloA := uint8(34)
	if pal.dark {
		haloA = 48
	}
	cy := y
	for _, row := range rows {
		n := len(row)
		if n == 0 {
			continue
		}
		avail := totalW - (n-1)*kpiCardGap
		cx := x
		for i, it := range row {
			cw := avail / n
			if i == n-1 {
				cw = x + totalW - cx
			}
			c.softShadowCard(cx, cy, cw, kpiCardH, 12)

			if it.hasGauge && cw >= 132 {
				// Health rate Bento card with embedded anti-aliased ring gauge
				const ringR = 19.0
				const ringT = 4.4
				gx := float64(cx+cw) - 32.0
				gy := float64(cy) + float64(kpiCardH)/2.0
				c.ringGauge(gx, gy, ringR, ringT, it.gaugePct, pal.gaugeTrack, it.gaugeCol, it.gaugeEnd)
				if it.sub != "" {
					c.textCenterMidW(int(math.Round(gx-ringR)), int(ringR*2), int(math.Round(gy-8)), 16, 10, weightBold, it.sub, it.subCol)
				}
				textMaxW := max(44, cw-74)
				c.circle(float64(cx+16), float64(cy+19), 4.6, color.RGBA{it.dot.R, it.dot.G, it.dot.B, haloA})
				c.circle(float64(cx+16), float64(cy+19), 2.5, it.dot)
				c.textMidW(cx+26, cy+11, 16, 11, weightMedium, fitW(c.face, it.label, 11, weightMedium, textMaxW-12), pal.muted)
				c.textMidW(cx+14, cy+31, 26, 20, weightBold, fitW(c.face, it.val, 20, weightBold, textMaxW), it.col)
			} else {
				// Standard elevated Bento KPI tile (clean single semantic status indicator)
				c.circle(float64(cx+16), float64(cy+19), 4.6, color.RGBA{it.dot.R, it.dot.G, it.dot.B, haloA})
				c.circle(float64(cx+16), float64(cy+19), 2.5, it.dot)
				subW := 0
				if it.sub != "" {
					subW = int(math.Ceil(c.face.measureW(it.sub, 11, weightSemiBold))) + 10
					c.textRightMidW(cx+cw-14, cy+11, 16, 11, weightSemiBold, it.sub, it.subCol)
				}
				c.textMidW(cx+26, cy+11, 16, 11, weightMedium, fitW(c.face, it.label, 11, weightMedium, max(36, cw-40-subW)), pal.muted)
				c.textMidW(cx+14, cy+31, 26, 20, weightBold, fitW(c.face, it.val, 20, weightBold, max(44, cw-28)), it.col)
			}
			cx += cw + kpiCardGap
		}
		cy += kpiCardH + kpiCardGap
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
		token, _, _, _ := nextTextToken(s[i:])
		used += face.measureW(token, size, weight)
		if used > room {
			return s[:i] + "…"
		}
		i += len(token)
	}
	return s
}
