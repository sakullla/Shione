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
	matrixMargin        = 20
	matrixHeaderH       = 70
	matrixContHeaderH   = 56
	matrixRowMinH       = 34
	matrixSeriesRowMinH = 36
	matrixBadgeRowH     = 34
	matrixSummaryRowH   = 44
	reportFooterH       = footerMinH
	matrixColIdxW       = 36
	matrixColProtoW     = 74
)

type matrixColKind uint8

const (
	colKindMetric matrixColKind = iota
	colKindSpeedAvg
	colKindSpeedMax
	colKindSpeedSeries
)

type matrixColumn struct {
	metricIdx int
	itemID    string
	backendID string
	label     string
	kind      matrixColKind
	isUpload  bool
	width     int
}

type matrixLayout struct {
	width, name, entry int
	hideProto          bool
	maskIP             bool
	lang               string
	speedUnit          string
	style              string
	cols               []matrixColumn
	columns            []int
	backends           []string
	hasSeriesCol       bool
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

func speedSubColLabel(kind matrixColKind, isUpload bool, loc reportLocale) string {
	if isUpload {
		switch kind {
		case colKindSpeedMax:
			return loc.colMaxUp
		case colKindSpeedSeries:
			return loc.colSeriesUp
		default:
			return loc.colAvgUp
		}
	}
	switch kind {
	case colKindSpeedMax:
		return loc.colMaxDown
	case colKindSpeedSeries:
		return loc.colSeriesDown
	default:
		return loc.colAvgDown
	}
}

func buildMatrixColumns(v model.ReportView, opts Options) ([]matrixColumn, []string, bool) {
	if len(v.Nodes) == 0 {
		return nil, nil, false
	}
	lang := opts.effectiveLang()
	loc := localeFor(lang)
	maskIP := opts.maskIPEnabled()
	hideMax := opts.hidesColumn("speed_max")
	hideSeries := opts.hidesColumn("speed_series")

	var cols []matrixColumn
	var backends []string
	hasSeries := false

	for i, m := range v.Nodes[0].Metrics {
		if m.BackendID != "" && !slices.Contains(backends, m.BackendID) {
			backends = append(backends, m.BackendID)
		}
		if isBandwidthMetric(m) {
			isUpload := m.ItemID == "bandwidth.upload" || m.Kind == model.MetricUpload
			cols = append(cols, matrixColumn{
				metricIdx: i,
				itemID:    m.ItemID,
				backendID: m.BackendID,
				label:     speedSubColLabel(colKindSpeedAvg, isUpload, loc),
				kind:      colKindSpeedAvg,
				isUpload:  isUpload,
			})
			if !hideMax {
				cols = append(cols, matrixColumn{
					metricIdx: i,
					itemID:    m.ItemID,
					backendID: m.BackendID,
					label:     speedSubColLabel(colKindSpeedMax, isUpload, loc),
					kind:      colKindSpeedMax,
					isUpload:  isUpload,
				})
			}
			if !hideSeries {
				cols = append(cols, matrixColumn{
					metricIdx: i,
					itemID:    m.ItemID,
					backendID: m.BackendID,
					label:     speedSubColLabel(colKindSpeedSeries, isUpload, loc),
					kind:      colKindSpeedSeries,
					isUpload:  isUpload,
				})
				hasSeries = true
			}
			continue
		}
		cols = append(cols, matrixColumn{
			metricIdx: i,
			itemID:    m.ItemID,
			backendID: m.BackendID,
			label:     matrixColumnLabel(m.ItemID, m.Label, lang, maskIP),
			kind:      colKindMetric,
		})
	}
	return cols, backends, hasSeries
}

func matrixValue(m model.MetricView, maskIP bool) string {
	return matrixValueLang(m, maskIP, model.ReportLangZH)
}

func matrixValueLang(m model.MetricView, maskIP bool, lang string) string {
	return matrixCellValue(m, colKindMetric, maskIP, lang, model.SpeedUnitMBs)
}

func matrixCellValue(m model.MetricView, kind matrixColKind, maskIP bool, lang, speedUnit string) string {
	if m.Status == model.StatusFailed || m.Status == model.StatusTimeout || awaiting(m.Status) || m.Status == StatusMissing || m.Status == StatusUnselected {
		return StatusLabelLang(m.Status, lang)
	}
	if kind == colKindSpeedSeries {
		if m.Status != model.StatusSuccess {
			return StatusLabelLang(m.Status, lang)
		}
		return ""
	}
	if kind == colKindSpeedMax {
		if peak, ok := extractPeakSpeedMbps(m); ok {
			return formatSpeed(peak, speedUnit)
		}
		if m.Status == model.StatusSuccess {
			return "—"
		}
		return StatusLabelLang(m.Status, lang)
	}
	if kind == colKindSpeedAvg || (isBandwidthMetric(m) && m.Status == model.StatusSuccess && m.HasValue) {
		if m.Status != model.StatusSuccess {
			return StatusLabelLang(m.Status, lang)
		}
		if m.HasValue && validMeasurementValue(m.Value) {
			return formatSpeed(m.Value, speedUnit)
		}
		return "—"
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
	if m.Unit == model.UnitMillisecond && m.HasValue {
		if !validMeasurementValue(m.Value) {
			return "—"
		}
		return formatLatencyCompact(m.Value)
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
		return val
	}
	return StatusLabelLang(m.Status, lang)
}

// useMatrixBadge reports whether a metric cell carries a semantic fill
// (failures, timeouts, warnings, service unlocks, STUN NAT types, IP risk).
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
	speedUnit := opts.effectiveSpeedUnit()
	style := opts.effectiveStyle()

	cols, backends, hasSeries := buildMatrixColumns(v, opts)
	l := matrixLayout{
		name:         168,
		hideProto:    opts.hidesColumn("protocol"),
		maskIP:       maskIP,
		lang:         lang,
		speedUnit:    speedUnit,
		style:        style,
		cols:         cols,
		backends:     backends,
		hasSeriesCol: hasSeries,
	}

	colCount := len(cols)
	serviceCount := 0
	for _, col := range cols {
		if strings.HasPrefix(col.itemID, "service.") {
			serviceCount++
		}
	}
	wide := colCount >= 6
	ultraWide := colCount >= 12
	denseUnlock := serviceCount >= 8

	minColW := 88
	maxColW := 210
	maxNameW := 284
	maxEntryW := 228
	colPad := 20
	seriesDefaultW := 120
	speedMinW := 94

	if colCount >= 24 {
		minColW = 74
		maxColW = 144
		maxNameW = 196
		maxEntryW = 160
		colPad = 14
		seriesDefaultW = 90
		speedMinW = 82
	} else if ultraWide || denseUnlock {
		minColW = 76
		maxColW = 146
		maxNameW = 204
		maxEntryW = 168
		colPad = 15
		seriesDefaultW = 96
		speedMinW = 86
	} else if wide {
		minColW = 82
		maxColW = 156
		maxNameW = 240
		maxEntryW = 192
		colPad = 18
		seriesDefaultW = 108
		speedMinW = 90
	}

	l.columns = make([]int, len(cols))
	for i, col := range cols {
		switch col.kind {
		case colKindSpeedSeries:
			hdrW := int(math.Ceil(face.measureW(col.label, 12, weightSemiBold))) + 14
			l.columns[i] = max(seriesDefaultW, hdrW)
		case colKindSpeedAvg, colKindSpeedMax:
			hdrW := int(math.Ceil(face.measureW(col.label, 12, weightSemiBold))) + colPad
			l.columns[i] = max(speedMinW, min(maxColW, hdrW))
		default:
			headerMin := minColW
			headerMax := min(maxColW, 196)
			pad := colPad
			if (wide || denseUnlock) && strings.HasPrefix(col.itemID, "service.") {
				headerMin = 72
				headerMax = 132
				if denseUnlock {
					pad = 13
				}
			}
			l.columns[i] = max(headerMin, min(headerMax, int(math.Ceil(face.measureW(col.label, 12, weightSemiBold)))+pad))
			if col.itemID == "topology.node_entry" {
				l.columns[i] = max(144, l.columns[i])
			}
		}
	}

	for _, n := range v.Nodes {
		if n.Entrance != "" && !isPassiveEntranceNote(n.Entrance) && !hasEntryMetric(n) {
			l.entry = max(l.entry, min(maxEntryW, int(math.Ceil(face.measureW(n.Entrance, 12, weightRegular)))+18))
		}
		l.name = max(l.name, min(maxNameW, int(math.Ceil(face.measureW(printableName(n.Name), 13, weightSemiBold)))+20))
		for i, col := range cols {
			if col.metricIdx >= len(n.Metrics) {
				continue
			}
			m := n.Metrics[col.metricIdx]
			if col.kind == colKindSpeedSeries {
				continue
			}
			valCap := maxColW
			pad := colPad
			if (wide || denseUnlock) && strings.HasPrefix(col.itemID, "service.") {
				valCap = 148
				if denseUnlock {
					valCap = 138
					pad = 14
				}
			} else if col.itemID == "topology.exit_ip" || col.itemID == "topology.node_entry" {
				valCap = max(maxColW, 172)
			}
			valStr := matrixCellValue(m, col.kind, maskIP, lang, speedUnit)
			valW := int(math.Ceil(face.measureW(valStr, 12, weightSemiBold))) + pad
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
	fixedW := matrixMargin*2 + matrixColIdxW + protoW
	l.width = fixedW + l.name + l.entry
	for _, w := range l.columns {
		l.width += w
	}

	if l.width < 780 {
		l.name += 780 - l.width
		l.width = 780
	}
	for i := range l.cols {
		l.cols[i].width = l.columns[i]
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
	hasAvgDownload, hasAvgUpload bool
	avgDownload, avgUpload       float64
	okNodes                      int
	issueNodes                   int
	hasBestLatency               bool
	bestLatency                  float64
	hasPeakDownload              bool
	peakDownload                 float64
	hasPeakUpload                bool
	peakUpload                   float64
	completedNodes               int
	totalNodes                   int
	pendingNodes                 int
	canceledNodes                int
	serviceCells                 int
	fullUnlocks                  int
	partialUnlocks               int
}

type summaryItem struct {
	label string
	val   string
	col   color.RGBA
}

type preparedMatrix struct {
	issues        nodeIssues
	more          []preparedMatrix
	layout        matrixLayout
	headerRowH    int
	rows          []measuredMatrixRow
	bodyH         int
	success       []int
	rated         []int
	colMaxBW      []float64
	colBWCount    []int
	colMaxSamples []int
	pureUnlock    bool
	stats         matrixSummaryStats
	summaryItems  []summaryItem
	sortTag       string
	footer        footerLayout
}

func (l matrixLayout) prepare(face *fontFace, v model.ReportView, pureUnlock bool, opts Options) preparedMatrix {
	lang := opts.effectiveLang()

	headerRowH := 36
	if len(l.backends) > 1 {
		headerRowH = 48
	}

	colN := len(l.cols)
	mRows := make([]measuredMatrixRow, len(v.Nodes))
	success := make([]int, colN)
	rated := make([]int, colN)
	colMaxBW := make([]float64, colN)
	colBWCount := make([]int, colN)
	colMaxSamples := make([]int, colN)
	bodyH := 0

	var stats matrixSummaryStats
	ns := nodeStats(v.Nodes)
	stats.okNodes, stats.issueNodes = ns.Healthy, ns.Issues
	stats.completedNodes, stats.pendingNodes, stats.canceledNodes = ns.Completed, ns.Pending, ns.Canceled
	stats.totalNodes = len(v.Nodes)

	rowFloor := matrixRowMinH
	if l.hasSeriesCol {
		rowFloor = matrixSeriesRowMinH
	}

	for r, n := range v.Nodes {
		names := wrapTextW(face, printableName(n.Name), 13, weightSemiBold, l.name-14)
		var entries []string
		if l.entry > 0 {
			entryText := n.Entrance
			if isPassiveEntranceNote(entryText) || strings.TrimSpace(entryText) == "" {
				entryText = "—"
			}
			entries = wrapTextW(face, entryText, 12, weightRegular, l.entry-14)
		}
		rh := max(rowFloor, max(len(names)*18+14, len(entries)*17+14))
		cells := make([][]string, colN)
		hasBadge := false

		// Aggregate node-level summary metrics once per raw metric (not triplicated by tri-cols).
		for _, m := range n.Metrics {
			if m.Status == model.StatusSuccess && m.HasValue {
				if m.Unit == model.UnitMillisecond && validMeasurementValue(m.Value) && (!stats.hasBestLatency || m.Value < stats.bestLatency) {
					stats.hasBestLatency = true
					stats.bestLatency = m.Value
				}
				if isBandwidthMetric(m) && m.Unit == model.UnitMegabit && validMeasurementValue(m.Value) {
					upload := m.ItemID == "bandwidth.upload" || m.Kind == model.MetricUpload
					if upload {
						stats.hasAvgUpload = true
						stats.avgUpload = max(stats.avgUpload, m.Value)
					} else {
						stats.hasAvgDownload = true
						stats.avgDownload = max(stats.avgDownload, m.Value)
					}
					if peak, ok := extractPeakSpeedMbps(m); ok {
						if upload {
							stats.hasPeakUpload = true
							stats.peakUpload = max(stats.peakUpload, peak)
						} else {
							stats.hasPeakDownload = true
							stats.peakDownload = max(stats.peakDownload, peak)
						}
					}
				}
			}
			if strings.HasPrefix(m.ItemID, "service.") && !awaiting(m.Status) {
				stats.serviceCells++
				switch m.Status {
				case model.StatusSuccess:
					stats.fullUnlocks++
				case model.StatusPartial:
					stats.partialUnlocks++
				}
			}
		}

		for i, col := range l.cols {
			if col.metricIdx >= len(n.Metrics) {
				continue
			}
			m := n.Metrics[col.metricIdx]
			if useMatrixBadge(m) {
				hasBadge = true
			}
			if col.kind != colKindSpeedSeries {
				valStr := matrixCellValue(m, col.kind, l.maskIP, lang, l.speedUnit)
				cells[i] = wrapTextW(face, valStr, 12, weightSemiBold, col.width-12)
				rh = max(rh, len(cells[i])*17+14)
			}
			if m.Status == model.StatusSuccess {
				success[i]++
			}
			if !awaiting(m.Status) {
				rated[i]++
			}
			if m.Status == model.StatusSuccess {
				switch col.kind {
				case colKindSpeedAvg:
					if m.HasValue && validMeasurementValue(m.Value) {
						colBWCount[i]++
						if m.Value > colMaxBW[i] {
							colMaxBW[i] = m.Value
						}
					}
				case colKindSpeedMax:
					if pk, ok := extractPeakSpeedMbps(m); ok {
						colBWCount[i]++
						if pk > colMaxBW[i] {
							colMaxBW[i] = pk
						}
					}
				case colKindSpeedSeries:
					if count := validSamples(m.Samples); count > colMaxSamples[i] {
						colMaxSamples[i] = count
					}
					if pk, ok := extractPeakSpeedMbps(m); ok && pk > colMaxBW[i] {
						colMaxBW[i] = pk
					}
					if m.HasValue && m.Value > colMaxBW[i] {
						colMaxBW[i] = m.Value
					}
				}
			}
		}
		if hasBadge && rh < matrixBadgeRowH {
			rh = matrixBadgeRowH
		}
		mRows[r] = measuredMatrixRow{names: names, entries: entries, cells: cells, h: rh, offset: bodyH}
		bodyH += rh
	}

	fm := buildFooterMeta(v, opts, l.backends, "", "")
	fl := measureStructuredFooter(face, l.width, fm)

	pm := preparedMatrix{
		layout:        l,
		headerRowH:    headerRowH,
		rows:          mRows,
		bodyH:         bodyH,
		success:       success,
		rated:         rated,
		colMaxBW:      colMaxBW,
		colBWCount:    colBWCount,
		colMaxSamples: colMaxSamples,
		pureUnlock:    pureUnlock,
		stats:         stats,
		sortTag:       sortByLabelLang(opts.effectiveSortBy(), lang),
		footer:        fl,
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
	unit := opts.effectiveSpeedUnit()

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
		items = append(items, summaryItem{label: loc.kpiIssues, val: fmt.Sprintf("%d", p.stats.issueNodes), col: pal.badgeFailure.fg})
	}
	if p.stats.pendingNodes > 0 {
		items = append(items, summaryItem{label: loc.kpiPending, val: fmt.Sprintf("%d", p.stats.pendingNodes), col: pal.muted})
	}
	if p.stats.canceledNodes > 0 {
		items = append(items, summaryItem{label: loc.kpiCanceled, val: fmt.Sprintf("%d", p.stats.canceledNodes), col: pal.muted})
	}
	if p.stats.hasBestLatency {
		items = append(items, summaryItem{label: loc.kpiBestLatency, val: formatLatencyCompact(p.stats.bestLatency), col: pal.latencyTone(p.stats.bestLatency)})
	}
	if p.stats.hasAvgDownload || p.stats.hasAvgUpload {
		title, value := "最高下载均速", p.stats.avgDownload
		if isEnglish(lang) {
			title = "Best avg down"
		}
		if !p.stats.hasAvgDownload {
			title, value = "最高上传均速", p.stats.avgUpload
			if isEnglish(lang) {
				title = "Best avg up"
			}
		}
		items = append(items, summaryItem{label: title, val: formatSpeed(value, unit), col: pal.speedTone(value, !p.stats.hasAvgDownload)})
	}
	if p.stats.hasPeakDownload {
		items = append(items, summaryItem{label: loc.kpiPeakDown, val: formatSpeed(p.stats.peakDownload, unit), col: pal.speedTone(p.stats.peakDownload, false)})
	} else if p.stats.hasPeakUpload {
		items = append(items, summaryItem{label: loc.kpiPeakUp, val: formatSpeed(p.stats.peakUpload, unit), col: pal.speedTone(p.stats.peakUpload, true)})
	}
	if p.stats.serviceCells > 0 {
		items = append(items, summaryItem{label: loc.kpiFullUnlock, val: fmt.Sprintf("%d/%d", p.stats.fullUnlocks, p.stats.serviceCells), col: pal.badgeSuccess.fg})
		if p.stats.partialUnlocks > 0 {
			items = append(items, summaryItem{label: loc.kpiOriginals, val: fmt.Sprintf("%d", p.stats.partialUnlocks), col: pal.badgePartial.fg})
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

func (p preparedMatrix) draw(img *image.RGBA, face *fontFace, v model.ReportView, pal reportPalette, scale int, opts Options) int {
	l := p.layout
	c := sheetCanvas{img: img, face: face, pal: pal, scale: scale}
	lang := opts.effectiveLang()
	loc := localeFor(lang)
	const margin = matrixMargin
	cardW := l.width - 2*margin

	var backendNames []string
	for _, id := range l.backends {
		if name := l.backendName(v, id); name != "" {
			backendNames = append(backendNames, name)
		}
	}

	pageTag := ""
	if v.Page.TotalPages > 1 {
		pageTag = loc.pageOf(v.Page.Index+1, v.Page.TotalPages)
	}
	plainSub := ""
	if len(v.Nodes) == 0 {
		plainSub = loc.nodeCount(0)
	}

	// 1. Unified Top Bar (70pt first page, 56pt continuation pages)
	headerH := drawReportTopBar(c, l.width, topBarInfo{
		title:     v.Title,
		state:     v.State,
		timestamp: v.GeneratedAt.Format(reportTimestampFormat),
		kpis:      p.summaryItems,
		backends:  backendNames,
		sortTag:   p.sortTag,
		pageTag:   pageTag,
		plainSub:  plainSub,
		page:      v.Page,
		lang:      lang,
	})
	topGap := reportTopGap
	if isContinuationPage(v.Page) {
		topGap = reportContTopGap
	}
	y := headerH + topGap

	cardR := cardRadius(pal.style)
	cardBorder := cardBorderColor(pal)

	// Empty node set fallback card
	if len(v.Nodes) == 0 {
		msg := loc.emptyNotice
		if v.Failure != nil {
			msg = failureTextLang(v.Failure, lang)
		}
		lines := wrapTextW(face, msg, 13, weightMedium, cardW-32)
		eh := max(60, len(lines)*20+28)
		c.cardBordered(margin, y, cardW, eh, cardR, cardBorder)
		col := pal.muted
		if v.Failure != nil {
			col = pal.failure
		}
		startY := y + (eh-len(lines)*20)/2
		for i, line := range lines {
			c.textMidW(margin+16, startY+i*20, 20, 13, weightSemiBold, line, col)
		}
		y += eh + reportTopGap
		if showBottomFooter(v.Page) {
			return y + drawStructuredFooter(c, l.width, y, p.footer)
		}
		return y
	}

	y = p.drawTable(c, v, y, opts)
	for _, panel := range p.more {
		y = panel.drawTable(c, v, y, opts)
	}
	y = p.issues.draw(c, v, l.width, y, lang)

	// 5. Structured 2-Line Metadata Footer (single-page or last page only)
	if !showBottomFooter(v.Page) {
		return y
	}
	return y + drawStructuredFooter(c, l.width, y, p.footer)
}

func (p preparedMatrix) drawTable(c sheetCanvas, v model.ReportView, y int, opts Options) int {
	img, face, pal, s := c.img, c.face, c.pal, c.s()
	l := p.layout
	lang := opts.effectiveLang()
	loc := localeFor(lang)
	const margin = matrixMargin
	cardW := l.width - 2*margin
	cardR := cardRadius(pal.style)
	cardBorder := cardBorderColor(pal)
	var bandMinY, bandMaxY int
	if img != nil {
		bandMinY, bandMaxY = img.Bounds().Min.Y, img.Bounds().Max.Y
	}

	colProtoW := matrixColProtoW
	if l.hideProto {
		colProtoW = 0
	}
	totalCardH := p.headerRowH + p.bodyH + matrixSummaryRowH
	c.cardBordered(margin, y, cardW, totalCardH, cardR, cardBorder)

	colX := margin
	nameX := colX + matrixColIdxW
	protoX := nameX + l.name
	entryX := protoX + colProtoW
	metricsStartX := entryX + l.entry
	cardRightInner := margin + cardW - 1

	rowDividerCol := pal.rule
	if pal.style == model.ReportStyleClassic {
		rowDividerCol = pal.gridH
	}

	// Helper to draw vertical column gridlines across a horizontal band [topY, topY+h).
	// Classic keeps full 1px column cage gridlines; modern & minimal retain subtle
	// 1px separators only between logical column groups:
	//   (a) after fixed left columns (# / node / protocol / entry) before metrics,
	//   (b) between node-info metrics and streaming unlock service columns, and
	//   (c) between distinct backends in multi-backend mode.
	drawVertGrid := func(topY, h int) {
		if h <= 0 {
			return
		}
		if pal.style == model.ReportStyleClassic {
			c.rect(nameX, topY, 1, h, pal.gridV)
			if !l.hideProto {
				c.rect(protoX, topY, 1, h, pal.gridV)
			}
			if l.entry > 0 {
				c.rect(entryX, topY, 1, h, pal.gridV)
			}
			gx := metricsStartX
			for i, col := range l.cols {
				vc := pal.gridV
				if len(l.backends) > 1 && i > 0 && col.backendID != l.cols[i-1].backendID {
					vc = pal.borderStrong
				}
				c.rect(gx, topY, 1, h, vc)
				gx += col.width
			}
			return
		}
		gx := metricsStartX
		sepQuiet := blendRGBA(pal.surface, pal.rule, 0.88)
		sepGroup := blendRGBA(pal.surface, pal.border, 0.78)
		for i, col := range l.cols {
			if i == 0 {
				// (a) Separator between fixed left columns and metrics
				c.rect(gx, topY, 1, h, sepQuiet)
			} else if len(l.backends) > 1 && col.backendID != l.cols[i-1].backendID {
				// (c) Separator between distinct backends
				c.rect(gx, topY, 1, h, sepGroup)
			} else if strings.HasPrefix(col.itemID, "service.") != strings.HasPrefix(l.cols[i-1].itemID, "service.") {
				// (b) Separator between node-info/speed metrics and streaming unlock services
				c.rect(gx, topY, 1, h, sepQuiet)
			}
			gx += col.width
		}
	}

	// 2. Crisp Table Header with restrained column separators
	if img == nil || ((y+p.headerRowH)*s > bandMinY && y*s < bandMaxY) {
		hdrR := max(0, cardR-1)
		c.roundRect(margin+1, y+1, cardW-2, p.headerRowH-1, hdrR, pal.headerBg)
		if hdrR > 0 {
			c.rect(margin+1, y+p.headerRowH-hdrR-1, cardW-2, hdrR+1, pal.headerBg)
		}
		drawVertGrid(y+1, p.headerRowH-2)
		c.rect(margin+1, y+p.headerRowH-1, cardW-2, 1, cardBorder)

		c.textCenterMidW(colX, matrixColIdxW, y, p.headerRowH, 12, weightSemiBold, "#", pal.subtle)
		c.textMidW(nameX+8, y, p.headerRowH, 12, weightSemiBold, loc.colNode, pal.inkSecondary)
		if !l.hideProto {
			c.textCenterMidW(protoX, colProtoW, y, p.headerRowH, 12, weightSemiBold, loc.colProto, pal.inkSecondary)
		}
		if l.entry > 0 {
			c.textMidW(entryX+8, y, p.headerRowH, 12, weightSemiBold, fitW(face, entryColTitleLang(l.maskIP, lang), 12, weightSemiBold, l.entry-14), pal.inkSecondary)
		}
		x := metricsStartX
		for i, col := range l.cols {
			cw := col.width
			if len(l.backends) > 1 {
				c.textCenterMidW(x, cw, y+6, 19, 12, weightSemiBold, fitW(face, col.label, 12, weightSemiBold, cw-10), pal.ink)
				if i == 0 || l.cols[i-1].backendID != col.backendID {
					span := cw
					for j := i + 1; j < len(l.cols) && l.cols[j].backendID == col.backendID; j++ {
						span += l.cols[j].width
					}
					// Clear internal column dividers under the shared backend heading.
					if span > cw {
						c.rect(x+1, y+26, span-1, 17, pal.headerBg)
					}
					bName := l.backendName(v, col.backendID)
					c.textCenterMidW(x, span, y+26, 17, 11, weightMedium, fitW(face, bName, 11, weightMedium, span-10), pal.muted)
				}
			} else {
				c.textCenterMidW(x, cw, y, p.headerRowH, 12, weightSemiBold, fitW(face, col.label, 12, weightSemiBold, cw-10), pal.ink)
			}
			x += cw
		}
	}

	// 3. Table Body Rows (band-culled, full-cell heatmap grading + crisp 1px gridlines)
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
		rowFillH := mr.h - 1
		if r%2 == 1 {
			c.rect(margin+1, ry, cardW-2, rowFillH, pal.rowStripe)
		}

		// Fixed left columns: #, Node Name, Protocol, Entry
		c.textCenterMidW(colX, matrixColIdxW, ry, mr.h, 12, weightMedium, fmt.Sprintf("%d", v.Page.Index*v.Page.Size+r+1), pal.subtle)

		if len(mr.names) == 1 {
			c.textMidW(nameX+8, ry, mr.h, 13, weightSemiBold, mr.names[0], pal.ink)
		} else {
			startY := ry + (mr.h-len(mr.names)*18)/2
			for i, line := range mr.names {
				c.textW(nameX+8, startY+i*18, 13, weightSemiBold, line, pal.ink)
			}
		}

		if !l.hideProto {
			proto := strings.ToUpper(strings.TrimSpace(n.Protocol))
			if proto == "" {
				c.textCenterMidW(protoX, colProtoW, ry, mr.h, 12, weightRegular, "—", pal.subtle)
			} else {
				pText := fitW(face, proto, 11, weightSemiBold, colProtoW-10)
				c.textCenterMidW(protoX, colProtoW, ry, mr.h, 11, weightSemiBold, pText, pal.muted)
			}
		}

		if l.entry > 0 {
			if len(mr.entries) == 1 {
				c.textMidW(entryX+8, ry, mr.h, 12, weightRegular, mr.entries[0], pal.inkSecondary)
			} else {
				startY := ry + (mr.h-len(mr.entries)*17)/2
				for i, line := range mr.entries {
					c.textW(entryX+8, startY+i*17, 12, weightRegular, line, pal.inkSecondary)
				}
			}
		}

		// Metric & bandwidth tri-columns
		x := metricsStartX
		for i, col := range l.cols {
			cw := col.width
			cellX := x + 1
			cellW := min(cw-1, cardRightInner-cellX)
			if col.metricIdx >= len(n.Metrics) {
				x += cw
				continue
			}
			m := n.Metrics[col.metricIdx]

			// One status for the whole measurement instead of three identical alerts.
			if m.Status != model.StatusSuccess && col.kind != colKindMetric && pal.style != model.ReportStyleClassic {
				if col.kind == colKindSpeedAvg {
					for j := i + 1; j < len(l.cols) && l.cols[j].metricIdx == col.metricIdx; j++ {
						cellW += l.cols[j].width
					}
					drawMatrixStatusCell(c, face, pal, cellX, ry, cellW, rowFillH, mr.h, m, mr.cells[i])
				}
				x += cw
				continue
			}
			switch col.kind {
			case colKindSpeedSeries:
				colScaleMax := 0.0
				if i < len(p.colMaxBW) {
					colScaleMax = p.colMaxBW[i]
				}
				drawSpeedSeriesCell(c, cellX, ry, cellW, rowFillH, m, colScaleMax, opts)

			case colKindSpeedAvg, colKindSpeedMax:
				if m.Status == model.StatusSuccess {
					var valMbps float64
					var ok bool
					if col.kind == colKindSpeedAvg {
						valMbps, ok = m.Value, m.HasValue && validMeasurementValue(m.Value)
					} else {
						valMbps, ok = extractPeakSpeedMbps(m)
					}
					if ok {
						hc := pal.speedHeatCell(valMbps)
						wt := weightSemiBold
						if i < len(p.colMaxBW) && p.colBWCount[i] >= 2 && p.colMaxBW[i] > 0 && valMbps >= p.colMaxBW[i]*0.999 {
							wt = weightBold
						}
						drawMatrixGradedCell(c, face, pal, cellX, ry, cellW, rowFillH, mr.h, hc, mr.cells[i], wt)
					} else {
						drawMatrixCellLines(c, face, cellX, cellW, ry, mr.h, mr.cells[i], 12, weightMedium, pal.muted)
					}
				} else {
					drawMatrixStatusCell(c, face, pal, cellX, ry, cellW, rowFillH, mr.h, m, mr.cells[i])
				}

			default: // colKindMetric
				if useMatrixBadge(m) {
					if m.Status == model.StatusUnknown || m.Status == StatusMissing || m.Status == StatusUnselected {
						// Quiet neutral states stay on clean row surface without box or dot.
						drawMatrixCellLines(c, face, cellX, cellW, ry, mr.h, mr.cells[i], 12, weightRegular, pal.subtle)
					} else {
						drawMatrixStatusCell(c, face, pal, cellX, ry, cellW, rowFillH, mr.h, m, mr.cells[i])
					}
				} else if m.Status == model.StatusSuccess && m.HasValue && validMeasurementValue(m.Value) && m.Unit == model.UnitMillisecond {
					hc := pal.latencyHeatCell(m.Value)
					drawMatrixGradedCell(c, face, pal, cellX, ry, cellW, rowFillH, mr.h, hc, mr.cells[i], weightSemiBold)
				} else if m.Status == model.StatusSuccess && m.HasValue && m.ItemID == "latency.loss" {
					hc := pal.lossHeatCell(m.Value)
					drawMatrixGradedCell(c, face, pal, cellX, ry, cellW, rowFillH, mr.h, hc, mr.cells[i], weightSemiBold)
				} else {
					drawMatrixCellLines(c, face, cellX, cellW, ry, mr.h, mr.cells[i], 12, weightMedium, pal.inkSecondary)
				}
			}
			x += cw
		}

		// Restrained vertical group separators & crisp 1px horizontal row divider
		drawVertGrid(ry, rowFillH)
		c.rect(margin+1, ry+rowFillH, cardW-2, 1, rowDividerCol)
	}

	// 4. Availability, denominators and peak summary
	ry := bodyY + p.bodyH
	if img != nil && (ry+matrixSummaryRowH)*s > bandMinY && ry*s < bandMaxY {
		botR := max(0, cardR-1)
		c.roundRect(margin+1, ry, cardW-2, matrixSummaryRowH-1, botR, pal.headerBg)
		if botR > 0 {
			c.rect(margin+1, ry, cardW-2, botR+1, pal.headerBg)
		}
		c.rect(margin+1, ry, cardW-2, 1, cardBorder)
		drawVertGrid(ry+1, matrixSummaryRowH-2)

		hasMixedSummary := false
		for _, col := range l.cols {
			if col.kind == colKindSpeedMax || col.kind == colKindSpeedSeries {
				hasMixedSummary = true
				break
			}
		}
		footerLabel := loc.rateAvail
		if v.Page.TotalPages > 1 {
			footerLabel = loc.rateAvailPage
		}
		if hasMixedSummary {
			footerLabel = loc.rateSummary
			if v.Page.TotalPages > 1 {
				footerLabel = loc.rateSummaryPage
			}
		} else if p.pureUnlock {
			footerLabel = loc.rateUnlock
			if v.Page.TotalPages > 1 {
				footerLabel = loc.rateUnlockPage
			}
		}
		c.textCenterMidW(colX, matrixColIdxW, ry, matrixSummaryRowH, 11, weightMedium, "Σ", pal.subtle)
		c.textMidW(nameX+8, ry, matrixSummaryRowH, 12, weightSemiBold, fitW(face, footerLabel, 12, weightSemiBold, max(24, l.name-14)), pal.inkSecondary)

		x := metricsStartX
		for i, col := range l.cols {
			cw := col.width
			value, caption, tone := loc.noRate, "", pal.subtle
			switch col.kind {
			case colKindSpeedMax:
				if p.colBWCount[i] > 0 {
					value, caption, tone = formatSpeed(p.colMaxBW[i], l.speedUnit), loc.peakLabel, pal.inkSecondary
				}
			case colKindSpeedSeries:
				if p.colMaxSamples[i] > 0 {
					value, caption = fmt.Sprintf("%d", p.colMaxSamples[i]), "最多采样数"
					if isEnglish(lang) {
						caption = "Max samples"
					}
				}
			default:
				if p.rated[i] > 0 {
					pct := 100 * float64(p.success[i]) / float64(p.rated[i])
					value, tone = fmt.Sprintf("%.1f%%", pct), pal.rateTone(pct)
					caption = fmt.Sprintf("%d / %d", p.success[i], p.rated[i])
				}
			}
			if caption != "" {
				c.textCenterMidW(x, cw, ry+23, 16, 11, weightMedium, fitW(face, caption, 11, weightMedium, cw-6), pal.muted)
				c.textCenterMidW(x, cw, ry+4, 18, 12, weightBold, fitW(face, value, 12, weightBold, cw-6), tone)
			} else {
				c.textCenterMidW(x, cw, ry, matrixSummaryRowH, 12, weightSemiBold, value, tone)
			}
			x += cw
		}
	}

	y += totalCardH + reportTopGap

	return y
}

// drawMatrixGradedCell renders a calibrated numeric heat cell (latency, packet
// loss, avg/max speed) according to the active visual style:
//   - modern: rounded precision heat pill with subtle translucent hairline
//   - classic: full-bleed cell fill with crisp high-contrast text
//   - minimal: clean row surface + 2.5px tier indicator dot + crisp text
func drawMatrixGradedCell(c sheetCanvas, face *fontFace, pal reportPalette, cellX, ry, cellW, rowFillH, rowH int, hc heatCell, lines []string, wt int) {
	switch pal.style {
	case model.ReportStyleClassic:
		if hc.bg != pal.surface && pal.grading.tintCells {
			c.rect(cellX, ry, cellW, rowFillH, hc.bg)
		}
		drawMatrixCellLines(c, face, cellX, cellW, ry, rowH, lines, 12, wt, hc.fg)
	case model.ReportStyleMinimal:
		drawMatrixMinimalDotLines(c, face, cellX, cellW, ry, rowFillH, lines, 12, wt, hc.bar, hc.fg)
	default: // modern
		if hc.bg != pal.surface && pal.grading.tintCells {
			insetX := 3
			if cellW < 76 {
				insetX = 2
			}
			borderAlpha := 0.16
			if pal.dark {
				borderAlpha = 0.22
			}
			pillBorder := blendRGBA(hc.bg, hc.bar, borderAlpha)
			c.roundRectBorder(cellX+insetX, ry+3, max(2, cellW-2*insetX), max(2, rowFillH-6), 6, hc.bg, pillBorder)
		}
		drawMatrixCellLines(c, face, cellX, cellW, ry, rowH, lines, 12, wt, hc.fg)
	}
}

// drawMatrixStatusCell renders a non-unknown unlock/status/NAT/IP-risk badge
// cell according to the active visual style:
//   - modern: crisp rounded semantic pill with restrained translucent hairline
//   - classic: full-bleed semantic fill
//   - minimal: clean surface + 2.5px semantic status dot + colored text
func drawMatrixStatusCell(c sheetCanvas, face *fontFace, pal reportPalette, cellX, ry, cellW, rowFillH, rowH int, m model.MetricView, lines []string) {
	bg, border, fg := pal.metricBadge(m)
	switch pal.style {
	case model.ReportStyleClassic:
		c.rect(cellX, ry, cellW, rowFillH, bg)
		drawMatrixCellLines(c, face, cellX, cellW, ry, rowH, lines, 12, weightSemiBold, fg)
	case model.ReportStyleMinimal:
		drawMatrixMinimalDotLines(c, face, cellX, cellW, ry, rowFillH, lines, 12, weightSemiBold, pal.metricDotColor(m), fg)
	default: // modern
		insetX := 3
		if cellW < 76 {
			insetX = 2
		}
		borderAlpha := 0.56
		if pal.dark {
			borderAlpha = 0.62
		}
		pillBorder := blendRGBA(bg, border, borderAlpha)
		c.roundRectBorder(cellX+insetX, ry+3, max(2, cellW-2*insetX), max(2, rowFillH-6), 6, bg, pillBorder)
		drawMatrixCellLines(c, face, cellX, cellW, ry, rowH, lines, 12, weightSemiBold, fg)
	}
}

// drawMatrixMinimalDotLines draws centered cell text prefixed by a crisp 2.5px
// semantic/tier indicator dot on the clean row surface for minimal style.
func drawMatrixMinimalDotLines(c sheetCanvas, face *fontFace, x, w, y, h int, lines []string, size, weight int, dotCol, fg color.RGBA) {
	if len(lines) == 0 {
		return
	}
	const dotR = 2.5
	const dotGap = 5.0
	if len(lines) == 1 {
		tw := face.measureW(lines[0], size, weight)
		totalW := 2*dotR + dotGap + tw
		if totalW <= float64(w-4) {
			startX := float64(x) + (float64(w)-totalW)/2.0
			c.circle(startX+dotR, float64(y)+float64(h)/2.0, dotR, dotCol)
			c.textMidW(int(math.Round(startX+2*dotR+dotGap)), y, h, size, weight, lines[0], fg)
			return
		}
		drawMatrixCellLines(c, face, x, w, y, h, lines, size, weight, fg)
		return
	}
	maxTW := 0.0
	for _, line := range lines {
		if tw := face.measureW(line, size, weight); tw > maxTW {
			maxTW = tw
		}
	}
	totalW := 2*dotR + dotGap + maxTW
	if totalW <= float64(w-4) {
		startX := float64(x) + (float64(w)-totalW)/2.0
		textBoxX := int(math.Round(startX + 2*dotR + dotGap))
		textBoxW := int(math.Ceil(maxTW))
		c.circle(startX+dotR, float64(y)+float64(h)/2.0, dotR, dotCol)
		startY := y + (h-len(lines)*17)/2
		for j, line := range lines {
			tw := face.measureW(line, size, weight)
			c.textW(textBoxX+int((float64(textBoxW)-tw)/2.0), startY+j*17, size, weight, line, fg)
		}
		return
	}
	drawMatrixCellLines(c, face, x, w, y, h, lines, size, weight, fg)
}

func drawMatrixCellLines(c sheetCanvas, face *fontFace, x, w, y, h int, lines []string, size, weight int, col color.RGBA) {
	if len(lines) == 0 {
		return
	}
	if len(lines) == 1 {
		c.textCenterMidW(x, w, y, h, size, weight, lines[0], col)
		return
	}
	startY := y + (h-len(lines)*17)/2
	for j, line := range lines {
		tw := face.measureW(line, size, weight)
		c.textW(x+int((float64(w)-tw)/2.0), startY+j*17, size, weight, line, col)
	}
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
