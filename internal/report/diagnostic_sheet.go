package report

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/model"
)

const diagSummaryStripH = 74

type diagSummaryTile struct {
	label string
	value string
	sub   string
	color color.RGBA
}

type diagnosticSheet struct {
	mode        string
	title       string
	subtitle    string
	backends    []string
	tiles       []diagSummaryTile
	blocks      []diagnosticBlock
	nodeHeights []int
}

const modeItemPrefix = "diagnostics.mode."

// The selected test mode belongs to the whole task, independently of its
// visible measurement columns. Never copy an observation into an empty page.
func resultDiagnosticMode(result model.ResultSet) string {
	route := slices.Contains(selectedItems(result), routeItem)
	for i := range result.Measurements {
		m := &result.Measurements[i]
		if o := m.Diagnostic; o != nil && o.Mode != "" && diagnostics.Valid(o.Mode) {
			return o.Mode
		}
		route = route || m.ItemID == routeItem
	}
	if route {
		return routeItem
	}
	return ""
}

func diagnosticMode(v model.ReportView) string {
	route := false
	for _, item := range v.Items {
		if !item.Selected {
			continue
		}
		if mode, ok := strings.CutPrefix(item.ItemID, modeItemPrefix); ok && (mode == routeItem || mode != "" && diagnostics.Valid(mode)) {
			return mode
		}
		route = route || item.ItemID == routeItem
	}
	for _, n := range v.Nodes {
		for _, m := range n.Metrics {
			if o := m.Diagnostic; o != nil && o.Mode != "" && diagnostics.Valid(o.Mode) {
				return o.Mode
			}
			route = route || m.ItemID == routeItem
		}
	}
	if route {
		return routeItem
	}
	return ""
}

func (en diagnosticText) diagnosticTitle(mode string) string {
	switch {
	case strings.HasPrefix(mode, "trace_"):
		return en.pick("单次路由快照", "Traceroute Snapshot")
	case diagnostics.Route(mode):
		return en.pick("MTR 线路诊断", "MTR Route Diagnostics")
	case mode == diagnostics.Loaded:
		return en.pick("负载延迟诊断", "Loaded Latency")
	case mode == diagnostics.HTTP:
		return en.pick("代理请求分段耗时", "Proxy Request Timings")
	case mode == diagnostics.Stability:
		return en.pick("延迟稳定性诊断", "Latency Stability")
	}
	return en.pick("网络线路诊断", "Route Diagnostics")
}

func (en diagnosticText) diagnosticSubtitle(mode string) string {
	switch mode {
	case diagnostics.Entry:
		return en.pick("观测路径：执行后端 → 节点公网入口（多轮逐跳延迟与未响应观测）", "Path: Backend → Authorized node entry (multi-round hop latency & loss)")
	case diagnostics.Exit:
		return en.pick("观测路径：出口探针 → 预设诊断目标（多轮逐跳延迟与未响应观测）", "Path: Exit probe → Preset diagnostic target (multi-round hop latency & loss)")
	case diagnostics.Both:
		return en.pick("观测路径：入口段（后端→节点入口）与出口段（出口探针→预设目标）独立对照", "Path: Entry (backend → node entry) and exit (probe → preset target) observed independently")
	case "trace_entry":
		return en.pick("观测路径：执行后端 → 节点公网入口（单轮路径快照）", "Path: Backend → Authorized node entry (single-round path snapshot)")
	case "trace_exit":
		return en.pick("观测路径：出口探针 → 预设诊断目标（单轮路径快照）", "Path: Exit probe → Preset diagnostic target (single-round path snapshot)")
	case "trace_both":
		return en.pick("观测路径：入口段与出口段单轮路由快照独立对照", "Path: Independent single-round entry & exit traceroute snapshots")
	case diagnostics.HTTP:
		return en.pick("观测路径：执行后端 → 经代理节点 → 受控目标（首次 HTTP 请求各阶段耗时）", "Path: Backend → Proxy node → Controlled target (first HTTP request stage timings)")
	case diagnostics.Loaded:
		return en.pick("观测路径：执行后端 → 经代理节点 → 空闲与下载/上传负载下的握手延迟增量", "Path: Backend → Proxy node → Idle vs under-load TCP handshake latency delta")
	case diagnostics.Stability:
		return en.pick("观测路径：执行后端 → 经代理节点 → 多次 TCP 握手延迟分布与相邻波动", "Path: Backend → Proxy node → Repeated TCP handshake distribution & variation")
	}
	return en.pick("按实际观测路径呈现逐跳与阶段耗时", "Observed route and request diagnostics")
}

func prepareDiagnostics(v model.ReportView, opts Options) diagnosticSheet {
	return prepareDiagnosticMode(v, opts, diagnosticMode(v))
}

func prepareDiagnosticMode(v model.ReportView, opts Options, mode string) diagnosticSheet {
	if mode == "" {
		return diagnosticSheet{}
	}
	lang := opts.effectiveLang()
	en := diagnosticText(isEnglish(lang))
	sheet := diagnosticSheet{
		mode:     mode,
		title:    en.diagnosticTitle(mode),
		subtitle: en.diagnosticSubtitle(mode),
	}
	if len(v.Nodes) == 0 {
		empty := diagnosticBlock{
			en:            en,
			nodeName:      en.pick("本页没有节点", "No nodes on this page"),
			title:         en.pick("本页没有节点", "No nodes on this page"),
			context:       en.pick("未取得诊断数据", "No diagnostic data"),
			compactEmpty:  true,
			compactReason: en.pick("本页无可展示的诊断结果", "No diagnostic results available on this page"),
		}
		sheet.blocks = []diagnosticBlock{empty}
		sheet.nodeHeights = []int{empty.height() + reportTopGap}
		return sheet
	}

	var ids []string
	var backendLabels []string
	seenBackend := make(map[string]bool)

	for i, n := range v.Nodes {
		ordinal := n.Ordinal
		if ordinal <= 0 {
			ordinal = v.Page.Index*v.Page.Size + i + 1
			if raw, ok := strings.CutPrefix(n.Name, "#"); ok {
				if id, err := strconv.Atoi(raw); err == nil && id > 0 && id <= v.Page.Total {
					ordinal = id
				}
			}
		}
		before := len(sheet.blocks)
		hasLoad := make(map[string]bool)
		baseline := make(map[string]*diagnostics.Distribution)
		if mode == diagnostics.Loaded {
			for _, m := range n.Metrics {
				if isBandwidthMetric(m) {
					hasLoad[m.BackendID] = true
				} else if o := reportObservation(m.Diagnostic); o != nil && o.Mode == diagnostics.Loaded {
					baseline[m.BackendID] = o.Idle
				}
			}
		}
		for _, m := range n.Metrics {
			id := slices.Index(ids, m.BackendID)
			if id < 0 {
				id = len(ids)
				ids = append(ids, m.BackendID)
			}
			backendIdx := id + 1
			backendName := strings.TrimSpace(v.BackendNames[m.BackendID])
			if backendName == "" {
				backendName = displayBackendLabel(en, backendIdx, "")
			}
			if !seenBackend[backendName] {
				seenBackend[backendName] = true
				backendLabels = append(backendLabels, backendName)
			}

			switch m.Status {
			case model.StatusSuccess, model.StatusFailed, model.StatusTimeout, model.StatusRestricted, model.StatusUnsupported, model.StatusSkipped, model.StatusPartial, StatusUnselected, StatusMissing, StatusPending, StatusCanceled:
			default:
				m.Status = model.StatusUnknown
			}
			o := reportObservation(m.Diagnostic)
			if o != nil && diagnostics.Route(o.Mode) {
				dual := diagnostics.WantsEntry(o.Mode) && diagnostics.WantsExit(o.Mode)
				for _, side := range []string{"entry", "exit"} {
					if side == "entry" && !diagnostics.WantsEntry(o.Mode) || side == "exit" && !diagnostics.WantsExit(o.Mode) {
						continue
					}
					seg := diagnostics.Segment{Side: side}
					for _, s := range o.Segments {
						if s.Side == side {
							seg = s
							break
						}
					}
					sheet.blocks = append(sheet.blocks, en.routeBlocks(seg, strings.HasPrefix(o.Mode, "trace_"), dual, ordinal, n.Name, n.Protocol, backendIdx, backendName)...)
				}
				continue
			}
			if mode == diagnostics.Loaded && hasLoad[m.BackendID] {
				if m.ItemID == "latency.tcp" {
					continue
				}
				if isBandwidthMetric(m) && o == nil {
					o = &diagnostics.Observation{Mode: diagnostics.Loaded, Idle: baseline[m.BackendID]}
				}
			}
			if o != nil && (o.Mode == diagnostics.Stability || o.Mode == diagnostics.Loaded || o.Mode == diagnostics.HTTP) {
				if o.Mode == diagnostics.Loaded && !isBandwidthMetric(m) {
					o = &diagnostics.Observation{Mode: diagnostics.Stability, Idle: o.Idle}
				}
				b := en.appBlock(m, o, ordinal, n.Name, n.Protocol, backendIdx, backendName, opts.effectiveSpeedUnit())
				if b.outcome == "" {
					b.outcome = StatusLabelLang(m.Status, lang)
				}
				if len(b.facts) == 0 && b.compactReason == "" {
					b.compactEmpty = true
					b.compactReason = en.pick("未记录可用样本", "No samples recorded")
				}
				sheet.blocks = append(sheet.blocks, b)
				continue
			}
			// Fallback when a worker or canceled backend has no observation payload.
			itemName := en.pick("测试", "Test")
			switch m.ItemID {
			case routeItem:
				itemName = en.pick("线路诊断", "Route diagnostics")
			case "latency.tcp":
				itemName = en.pick("TCP 延迟", "TCP latency")
			case "connectivity.http":
				itemName = en.pick("代理请求", "Proxy request")
			case "bandwidth.download":
				itemName = en.pick("下载", "Download")
			case "bandwidth.upload":
				itemName = en.pick("上传", "Upload")
			}
			reasonText := en.pick("未取得诊断数据", "No diagnostic data")
			if m.Reason != "" {
				reasonText = reportReasonLang(m, lang)
			}
			nodeLabel := displayNodeLabel(en, ordinal, n.Name)
			sheet.blocks = append(sheet.blocks, diagnosticBlock{
				en:            en,
				ordinal:       ordinal,
				nodeName:      nodeLabel,
				protocol:      strings.ToUpper(strings.TrimSpace(n.Protocol)),
				backendName:   backendName,
				title:         fmt.Sprintf(en.pick("节点 #%d · %s · %s · %s", "Node #%d · %s · %s · %s"), ordinal, nodeLabel, backendName, itemName),
				outcome:       StatusLabelLang(m.Status, lang),
				tone:          m.Status,
				context:       reasonText,
				compactEmpty:  true,
				compactReason: reasonText,
				pathSteps: []pathStep{
					{tag: en.pick("起点", "From"), text: backendName},
					{tag: en.pick("经代理", "Via"), text: nodeLabel},
					{tag: en.pick("项目", "Check"), text: itemName},
				},
			})
		}
		if len(sheet.blocks) == before {
			nodeLabel := displayNodeLabel(en, ordinal, n.Name)
			sheet.blocks = append(sheet.blocks, diagnosticBlock{
				en:            en,
				ordinal:       ordinal,
				nodeName:      nodeLabel,
				protocol:      strings.ToUpper(strings.TrimSpace(n.Protocol)),
				title:         fmt.Sprintf(en.pick("节点 #%d · %s", "Node #%d · %s"), ordinal, nodeLabel),
				context:       en.pick("没有可显示的诊断指标，请检查报告列设置", "No visible diagnostic metrics. Check report columns."),
				compactEmpty:  true,
				compactReason: en.pick("诊断列已被隐藏或暂无观测记录", "Diagnostic column is hidden or has no observations"),
			})
		}
		h := 0
		for _, b := range sheet.blocks[before:] {
			h += b.height() + reportTopGap
		}
		sheet.nodeHeights = append(sheet.nodeHeights, h)
	}
	sheet.backends = backendLabels
	return sheet
}

func (p diagnosticSheet) buildSummaryTiles(pal reportPalette, v model.ReportView, en diagnosticText) []diagSummaryTile {
	totalNodes := len(v.Nodes)
	okCount, warnCount, failCount := 0, 0, 0
	var bestVal, worstVal, sumVal float64
	bestNode, worstNode := "", ""
	valCount := 0

	// Deduplicate chunked long-path blocks when aggregating KPIs.
	seenKey := make(map[string]bool)
	for _, b := range p.blocks {
		key := fmt.Sprintf("%d|%s|%s", b.ordinal, b.backendName, b.segmentKind)
		if seenKey[key] {
			continue
		}
		seenKey[key] = true
		switch b.tone {
		case model.StatusSuccess:
			okCount++
		case model.StatusPartial, model.StatusRestricted:
			warnCount++
		case model.StatusFailed, model.StatusTimeout:
			failCount++
		}
		if b.primaryVal != nil && validMeasurementValue(*b.primaryVal) {
			val := *b.primaryVal
			if valCount == 0 || val < bestVal {
				bestVal = val
				bestNode = b.nodeName
			}
			if valCount == 0 || val > worstVal {
				worstVal = val
				worstNode = b.nodeName
			}
			sumVal += val
			valCount++
		}
	}

	// Tile 1: Overview
	ovVal := fmt.Sprintf(en.pick("%d 节点", "%d Nodes"), totalNodes)
	if en && totalNodes == 1 {
		ovVal = "1 Node"
	}
	totalObs := len(seenKey)
	ovSub := fmt.Sprintf(en.pick("正常 %d · 异常 %d", "OK %d · Issues %d"), okCount, failCount+warnCount)
	if totalObs > totalNodes {
		ovSub = fmt.Sprintf(en.pick("%d 段观测 · 正常 %d · 异常 %d", "%d segments · OK %d · Issues %d"), totalObs, okCount, failCount+warnCount)
	}
	ovCol := pal.ink
	if failCount == 0 && warnCount == 0 && okCount > 0 {
		ovCol = pal.success
	} else if failCount > 0 && okCount == 0 {
		ovCol = pal.failure
	}

	// Tile 2 & 3: Best / Range
	bestLabel := en.pick("最佳观测", "Best")
	rangeLabel := en.pick("均值 / 最慢", "Avg / Slowest")
	switch {
	case p.mode == diagnostics.HTTP:
		bestLabel = en.pick("最快首字节", "Fastest TTFB")
		rangeLabel = en.pick("平均 / 最慢 TTFB", "Avg / Slowest TTFB")
	case p.mode == diagnostics.Loaded:
		bestLabel = en.pick("最小负载增量", "Smallest Delta")
		rangeLabel = en.pick("平均 / 最大增量", "Avg / Peak Delta")
	case p.mode == diagnostics.Stability:
		bestLabel = en.pick("最低中位延迟", "Lowest Median")
		rangeLabel = en.pick("平均 / 最高中位", "Avg / Highest Median")
	case diagnostics.Route(p.mode):
		bestLabel = en.pick("最低终点 RTT", "Lowest End RTT")
		rangeLabel = en.pick("平均 / 最高终点", "Avg / Peak End RTT")
	}

	bestStr, bestSub, bestCol := "—", en.pick("暂无有效样本", "No valid samples"), pal.muted
	rangeStr, rangeSub, rangeCol := "—", en.pick("等待完整观测", "Pending samples"), pal.muted
	if valCount > 0 {
		mean := sumVal / float64(valCount)
		if p.mode == diagnostics.Loaded {
			bestStr = fmt.Sprintf("%+.1f ms", bestVal)
			bestCol = loadedDeltaColor(pal, bestVal)
			rangeStr = fmt.Sprintf("%+.1f ms", mean)
			rangeCol = loadedDeltaColor(pal, mean)
			rangeSub = fmt.Sprintf(en.pick("最大 %+.1f ms (%s)", "Max %+.1f ms (%s)"), worstVal, worstNode)
		} else {
			bestStr = fmt.Sprintf("%.1f ms", bestVal)
			bestCol = pal.latencyTone(bestVal)
			rangeStr = fmt.Sprintf("%.1f ms", mean)
			rangeCol = pal.latencyTone(mean)
			rangeSub = fmt.Sprintf(en.pick("最慢 %.1f ms (%s)", "Max %.1f ms (%s)"), worstVal, worstNode)
		}
		bestSub = bestNode
	}

	// Tile 4: Backends
	beVal := "—"
	beSub := en.pick("执行位置", "Execution backend")
	if len(p.backends) == 1 {
		beVal = p.backends[0]
		beSub = en.pick("单后端执行", "Single backend")
	} else if len(p.backends) > 1 {
		beVal = fmt.Sprintf(en.pick("%d 个后端", "%d Backends"), len(p.backends))
		beSub = strings.Join(p.backends, " · ")
	}

	return []diagSummaryTile{
		{label: en.pick("本页概览", "Overview"), value: ovVal, sub: ovSub, color: ovCol},
		{label: bestLabel, value: bestStr, sub: bestSub, color: bestCol},
		{label: rangeLabel, value: rangeStr, sub: rangeSub, color: rangeCol},
		{label: en.pick("执行后端", "Backends"), value: beVal, sub: beSub, color: pal.accent},
	}
}

func loadedDeltaColor(pal reportPalette, delta float64) color.RGBA {
	switch {
	case delta <= 15:
		return pal.success
	case delta <= 80:
		return pal.partial
	default:
		return pal.failure
	}
}

func statusAccentColor(pal reportPalette, tone model.MeasurementStatus) color.RGBA {
	switch tone {
	case model.StatusSuccess:
		return pal.success
	case model.StatusFailed, model.StatusTimeout:
		return pal.failure
	case model.StatusPartial, model.StatusRestricted:
		return pal.partial
	default:
		return pal.accent
	}
}

func statusPillColors(pal reportPalette, tone model.MeasurementStatus) pillColors {
	switch tone {
	case model.StatusSuccess:
		return pillColors{bg: pal.badgeSuccess.bg, border: pal.badgeSuccess.border, fg: pal.badgeSuccess.fg, dot: pal.success}
	case model.StatusFailed, model.StatusTimeout:
		return pillColors{bg: pal.badgeFailure.bg, border: pal.badgeFailure.border, fg: pal.badgeFailure.fg, dot: pal.failure}
	case model.StatusPartial:
		return pillColors{bg: pal.badgePartial.bg, border: pal.badgePartial.border, fg: pal.badgePartial.fg, dot: pal.partial}
	case model.StatusRestricted:
		return pillColors{bg: pal.badgeRestricted.bg, border: pal.badgeRestricted.border, fg: pal.badgeRestricted.fg, dot: pal.restricted}
	default:
		return pillColors{bg: pal.badgeNeutral.bg, border: pal.badgeNeutral.border, fg: pal.badgeNeutral.fg, dot: pal.muted}
	}
}

// Pages still index nodes, as required by Web, share and Telegram endpoints.
// Use the tallest observed node so multi-backend paths fit the photo budget.
func (p diagnosticSheet) pageLayout(scale int) (int, int) {
	largest := max(1, slices.Max(p.nodeHeights))
	const fixed = matrixHeaderH + diagSummaryStripH + 3*reportTopGap + footerMinH
	if (largest+fixed+diagnosticWidth)*scale > autoPageMaxDimSum {
		scale = 1
	}
	maxH := min(autoPageMaxDimSum/scale-diagnosticWidth, int(math.Floor(float64(diagnosticWidth)*autoPageMaxAspect)))
	return max(1, (maxH-fixed)/largest), scale
}

func (p diagnosticSheet) draw(c sheetCanvas, v model.ReportView, opts Options) int {
	lang := opts.effectiveLang()
	en := diagnosticText(isEnglish(lang))
	loc := localeFor(lang)
	tag := ""
	if v.Page.TotalPages > 1 {
		tag = loc.pageOf(v.Page.Index+1, v.Page.TotalPages)
	}
	title := p.title
	if opts.hasCustomTitle() {
		title += " · " + opts.Title
	}
	y := drawReportTopBar(c, diagnosticWidth, topBarInfo{
		compact:   false,
		title:     title,
		state:     v.State,
		plainSub:  p.subtitle,
		lang:      lang,
		page:      v.Page,
		pageTag:   tag,
		timestamp: v.GeneratedAt.Format(reportTimestampFormat),
	}) + reportTopGap

	// Draw 4-tile Hero KPI Overview Strip
	tiles := p.buildSummaryTiles(c.pal, v, en)
	if len(tiles) == 4 {
		y = drawDiagnosticSummaryStrip(c, y, tiles) + reportTopGap
	}

	for _, b := range p.blocks {
		h := b.height()
		if c.img != nil && c.img.Bounds().Overlaps(image.Rect(0, (y-2)*c.s(), diagnosticWidth*c.s(), (y+h+6)*c.s())) {
			b.draw(c, y)
		}
		y += h + reportTopGap
	}
	safe := model.ReportView{Page: v.Page, GeneratedAt: v.GeneratedAt}
	footer := measureStructuredFooter(c.face, diagnosticWidth, buildFooterMeta(safe, opts, nil, "", ""))
	return y + drawStructuredFooter(c, diagnosticWidth, y, footer)
}

func drawDiagnosticSummaryStrip(c sheetCanvas, y int, tiles []diagSummaryTile) int {
	const x = matrixMargin
	const totalW = diagnosticWidth - 2*x
	const gap = 10
	tileW := (totalW - gap*3) / 4
	pal := c.pal

	for i, tile := range tiles {
		tx := x + i*(tileW+gap)
		tw := tileW
		if i == 3 {
			tw = x + totalW - tx
		}
		c.cardBordered(tx, y, tw, diagSummaryStripH, cardRadius(pal.style), cardBorderColor(pal))
		// Restrained top accent hairline on modern/classic KPI cards; omitted in minimal
		accent := tile.color
		if accent.A == 0 {
			accent = pal.accent
		}
		if pal.style == model.ReportStyleClassic {
			c.rect(tx+1, y+1, tw-2, 2, accent)
		} else if pal.style != model.ReportStyleMinimal {
			accentAlpha := 0.56
			if pal.dark {
				accentAlpha = 0.68
			}
			c.roundRectAlpha(tx+14, y+1, tw-28, 2, 1, accent, accentAlpha)
		}
		c.textMidW(tx+14, y+8, 17, 11, weightMedium, fitW(c.face, tile.label, 11, weightMedium, tw-28), pal.muted)
		valSize := 19
		if c.face.measureW(tile.value, valSize, weightBold) > float64(tw-28) {
			valSize = 15
		}
		c.textMidW(tx+14, y+25, 25, valSize, weightBold, fitW(c.face, tile.value, valSize, weightBold, tw-28), tile.color)
		c.textMidW(tx+14, y+51, 16, 11, weightRegular, fitW(c.face, tile.sub, 11, weightRegular, tw-28), pal.subtle)
	}
	return y + diagSummaryStripH
}

func (b diagnosticBlock) draw(c sheetCanvas, y int) {
	const x = matrixMargin
	const w = diagnosticWidth - 2*x
	pal := c.pal
	cardH := b.height()
	cardR := cardRadius(pal.style)
	pillR := 6
	if pal.style == model.ReportStyleClassic {
		pillR = 4
	}

	c.cardBordered(x, y, w, cardH, cardR, cardBorderColor(pal))
	// Crisp inset left status accent rail (restrained 3px in modern/classic, 2px in minimal)
	accentCol := statusAccentColor(pal, b.tone)
	if pal.style == model.ReportStyleMinimal {
		c.roundRectAlphaF(float64(x+2), float64(y+10), 2, float64(max(18, cardH-20)), 1, accentCol, 0.55)
	} else {
		c.roundRectAlphaF(float64(x+2), float64(y+10), 3, float64(max(18, cardH-20)), 1.5, accentCol, 0.78)
	}

	// --- Row 1: Header (Ordinal pill + Real Node Name + Protocol + Segment Badge + Status Capsule) ---
	statusW := 0
	if b.outcome != "" {
		statusW = measureStatusCapsuleWidth(c.face, b.outcome)
		drawStatusCapsule(c, x+w-16-statusW, y+14, b.outcome, statusPillColors(pal, b.tone))
	}

	curX := x + 16
	maxRight := x + w - 16 - statusW - 10

	// Ordinal pill (#1)
	if b.ordinal > 0 {
		ordText := "#" + strconv.Itoa(b.ordinal)
		ordW := int(math.Ceil(c.face.measureW(ordText, 11, weightBold))) + 14
		c.roundRectBorder(curX, y+14, ordW, 20, pillR, pal.surfaceSubtle, pal.border)
		c.textCenterMidW(curX, ordW, y+14, 20, 11, weightBold, ordText, pal.inkSecondary)
		curX += ordW + 8
	}

	// Segment direction pill for MTR/Trace (入口段 / 出口段)
	if b.segmentBadge != "" {
		segCol := pal.accent
		if b.segmentKind == "exit" {
			segCol = pal.accent2
		}
		segStyle := pal.tintedBadgeFor(segCol)
		segW := int(math.Ceil(c.face.measureW(b.segmentBadge, 11, weightSemiBold))) + 16
		if curX+segW < maxRight {
			c.roundRectBorder(curX, y+14, segW, 20, pillR, segStyle.bg, segStyle.border)
			c.textCenterMidW(curX, segW, y+14, 20, 11, weightSemiBold, b.segmentBadge, segStyle.fg)
			curX += segW + 8
		}
	}

	// Reserve width for trailing protocol & candidate pills so node name fits cleanly
	protoW := 0
	if b.protocol != "" {
		protoW = int(math.Ceil(c.face.measureW(b.protocol, 10, weightSemiBold))) + 14 + 6
	}
	candW := 0
	candLabel := b.en.pick("候选入口", "Candidate")
	if b.candidate {
		candW = int(math.Ceil(c.face.measureW(candLabel, 10, weightSemiBold))) + 14 + 6
	}

	nodeDisplay := b.nodeName
	if nodeDisplay == "" {
		nodeDisplay = b.title
	}
	nameMaxW := max(80, maxRight-curX-protoW-candW)
	fittedName := fitW(c.face, nodeDisplay, 16, weightBold, nameMaxW)
	c.textMidW(curX, y+10, 28, 16, weightBold, fittedName, pal.ink)
	curX += int(math.Ceil(c.face.measureW(fittedName, 16, weightBold))) + 8

	if b.protocol != "" && curX+protoW-6 <= maxRight {
		pw := protoW - 6
		c.roundRectBorder(curX, y+15, pw, 18, pillR, pal.badgeNeutral.bg, pal.badgeNeutral.border)
		c.textCenterMidW(curX, pw, y+15, 18, 10, weightSemiBold, b.protocol, pal.badgeNeutral.fg)
		curX += pw + 6
	}
	if b.candidate && curX+candW-6 <= maxRight {
		cw := candW - 6
		c.roundRectBorder(curX, y+15, cw, 18, pillR, pal.badgePartial.bg, pal.badgePartial.border)
		c.textCenterMidW(curX, cw, y+15, 18, 10, weightSemiBold, candLabel, pal.badgePartial.fg)
	}

	cy := y + 46

	// --- Row 2: Visual "From → Via → To" Path Flow Strip ---
	if b.hasPathFlow() {
		drawPathFlowStrip(c, x+16, cy, w-32, b.pathSteps, b.segmentKind)
		cy += 38
	}

	// --- Row 3: Clean Context Metadata ---
	if b.context != "" {
		c.textMidW(x+16, cy, 20, 12, weightMedium, fitW(c.face, b.context, 12, weightMedium, w-32), pal.muted)
		cy += 24
	}

	// --- Compact Failed / Empty Card ---
	if b.compactEmpty {
		if b.compactReason != "" {
			bg := pal.surfaceSubtle
			bd := pal.border
			fg := pal.muted
			dot := pal.muted
			if b.tone == model.StatusFailed || b.tone == model.StatusTimeout {
				bg = pal.calloutErrorBg
				bd = pal.calloutErrorBorder
				fg = pal.calloutErrorInk
				dot = pal.failure
			} else if b.tone == model.StatusPartial || b.tone == model.StatusRestricted {
				bg = pal.badgePartial.bg
				bd = pal.badgePartial.border
				fg = pal.badgePartial.fg
				dot = pal.partial
			}
			c.roundRectBorder(x+16, cy, w-32, 30, 8, bg, bd)
			c.circle(float64(x+28), float64(cy+15), 3.0, dot)
			c.textMidW(x+38, cy, 30, 12, weightMedium, fitW(c.face, b.compactReason, 12, weightMedium, w-62), fg)
		}
		return
	}

	// --- Application Charts ---
	if b.chart != nil {
		b.drawChart(c, cy)
		return
	}

	// --- Route Endpoint Summary Band (4 tiles) ---
	if b.endpoint != "" || len(b.facts) > 0 {
		cy = b.drawEndpointBand(c, x+16, cy, w-32) + 8
	}

	// --- Route Hop Table ---
	if len(b.rows) > 0 {
		cy = b.drawRoute(c, cy)
	}

	// --- Footer Note ---
	if b.note != "" {
		c.rect(x+16, cy, w-32, 1, pal.rule)
		c.textMidW(x+16, cy+2, 28, 11, weightRegular, fitW(c.face, b.note, 11, weightRegular, w-32), pal.muted)
	}
}

// drawPathFlowStrip draws an immediately scannable "[From] A  →  [Via] B  →  [To] C" bar.
func drawPathFlowStrip(c sheetCanvas, x, y, w int, steps []pathStep, segmentKind string) {
	pal := c.pal
	const h = 30
	stripR := min(8, cardRadius(pal.style))
	c.roundRectBorder(x, y, w, h, stripR, pal.surfaceSubtle, pal.rule)
	if len(steps) == 0 {
		return
	}
	arrowW := 24
	usableW := w - 16 - arrowW*(len(steps)-1)
	// Distribute widths: [From 28%] [Via/Probe 30%] [To 42%]
	weights := []float64{0.28, 0.30, 0.42}
	if len(steps) != 3 {
		weights = make([]float64, len(steps))
		for i := range weights {
			weights[i] = 1.0 / float64(len(steps))
		}
	}

	cx := x + 8
	for i, step := range steps {
		sw := int(math.Floor(float64(usableW) * weights[i]))
		if i == len(steps)-1 {
			sw = (x + w - 8) - cx
		}
		// Tag badge color per step role
		tagCol := pal.accent
		if i == 0 && segmentKind == "exit" {
			tagCol = pal.accent2
		} else if i == 1 {
			tagCol = pal.accent2
		} else if i == 2 {
			tagCol = pal.success
		}
		tb := pal.tintedBadgeFor(tagCol)
		tagW := int(math.Ceil(c.face.measureW(step.tag, 10, weightSemiBold))) + 12
		if tagW > sw/2 {
			tagW = max(24, sw/2)
		}
		c.roundRectBorder(cx, y+6, tagW, 18, 5, tb.bg, tb.border)
		c.textCenterMidW(cx, tagW, y+6, 18, 10, weightSemiBold, step.tag, tb.fg)

		textX := cx + tagW + 6
		textMaxW := max(20, sw-tagW-8)
		c.textMidW(textX, y, h, 12, weightSemiBold, fitW(c.face, step.text, 12, weightSemiBold, textMaxW), pal.ink)
		cx += sw

		if i < len(steps)-1 {
			c.textCenterMidW(cx, arrowW, y, h, 13, weightBold, "→", pal.muted)
			cx += arrowW
		}
	}
}

func (b diagnosticBlock) drawEndpointBand(c sheetCanvas, x, y, w int) int {
	pal := c.pal
	const h = 58
	const gap = 8

	endpointVal := b.endpoint
	if endpointVal == "" {
		endpointVal = b.en.pick("未收到终点响应", "No destination reply")
	}
	repliesVal := "—"
	if len(b.facts) >= 2 {
		repliesVal = b.facts[1].value + " / " + b.facts[0].value
	}
	rttVal := "—"
	if len(b.facts) > 0 {
		rttVal = b.facts[len(b.facts)-1].value
	}

	type epTile struct {
		label string
		value string
		col   color.RGBA
		wide  bool
	}
	tiles := []epTile{
		{label: b.en.pick("终点归属与 ASN", "Destination & ASN"), value: endpointVal, col: pal.ink, wide: true},
		{label: b.en.pick("终点收 / 发", "Rx / Tx"), value: repliesVal, col: pal.ink},
	}
	if !b.trace && len(b.facts) >= 3 {
		lossCol := pal.success
		if b.endpointLoss != nil && *b.endpointLoss > 0 {
			lossCol = pal.lossTone(*b.endpointLoss)
		} else if b.facts[2].value == "—" {
			lossCol = pal.muted
		}
		tiles = append(tiles, epTile{label: b.en.pick("终点未响应率", "Unanswered"), value: b.facts[2].value, col: lossCol})
	}
	rttLabel := b.en.pick("终点平均 RTT", "Avg RTT")
	if b.trace {
		rttLabel = b.en.pick("终点 RTT", "Endpoint RTT")
	}
	rttCol := pal.accent
	if b.endpointRTT != nil {
		rttCol = pal.latencyTone(*b.endpointRTT)
	} else if rttVal == "—" {
		rttCol = pal.muted
	}
	tiles = append(tiles, epTile{label: rttLabel, value: rttVal, col: rttCol})

	// Wide first tile (~38%), rest equal
	wideW := int(float64(w-gap*(len(tiles)-1)) * 0.38)
	otherW := (w - wideW - gap*(len(tiles)-1)) / max(1, len(tiles)-1)

	cx := x
	for i, tile := range tiles {
		tw := otherW
		if tile.wide {
			tw = wideW
		} else if i == len(tiles)-1 {
			tw = x + w - cx
		}
		bg := pal.surfaceSubtle
		bd := pal.rule
		if i == len(tiles)-1 && b.endpointRTT != nil {
			hc := pal.latencyHeatCell(*b.endpointRTT)
			tintA, bdA := 0.085, 0.30
			if pal.dark {
				tintA, bdA = 0.13, 0.36
			}
			bg = blendRGBA(pal.surface, hc.bar, tintA)
			bd = blendRGBA(pal.border, hc.bar, bdA)
		}
		c.roundRectBorder(cx, y, tw, h, min(8, cardRadius(pal.style)), bg, bd)
		c.textMidW(cx+12, y+6, 17, 11, weightMedium, fitW(c.face, tile.label, 11, weightMedium, tw-24), pal.muted)
		size := 17
		if i == len(tiles)-1 {
			size = 19
		}
		if c.face.measureW(tile.value, size, weightBold) > float64(tw-24) {
			size = 14
		}
		c.textMidW(cx+12, y+25, 26, size, weightBold, fitW(c.face, tile.value, size, weightBold, tw-24), tile.col)
		cx += tw + gap
	}
	return y + h
}

// drawChart renders redesigned HTTP Timing, Loaded Latency, and Latency Stability visualizations.
func (b diagnosticBlock) drawChart(c sheetCanvas, y int) {
	const left = matrixMargin + 16
	const right = diagnosticWidth - left
	const innerW = right - left
	chart, pal := b.chart, c.pal

	c.rect(left, y, innerW, 1, pal.rule)
	y += 10

	// --- 1. Latency Stability ---
	if chart.kind == "stability" {
		const tileH = 74
		const gap = 10
		tileW := (innerW - 2*gap) / 3
		idxs := []int{chart.primary, chart.bars[0], chart.bars[1]}
		subs := []string{
			b.en.pick("典型往返时延", "Typical RTT"),
			b.en.pick("95% 样本低于此值", "95th percentile"),
			b.en.pick("相邻有效握手差均值", "Mean adjacent RTT diff"),
		}
		for i, idx := range idxs {
			f := b.facts[idx]
			tx := left + i*(tileW+gap)
			tw := tileW
			if i == 2 {
				tw = right - tx
			}
			col := pal.ink
			bg := pal.surfaceSubtle
			bd := pal.rule
			if ms, ok := parseDiagMs(f.value); ok {
				tintA, bdA := 0.085, 0.28
				if pal.dark {
					tintA, bdA = 0.125, 0.34
				}
				if i < 2 {
					col = pal.latencyTone(ms)
					hc := pal.latencyHeatCell(ms)
					bg = blendRGBA(pal.surface, hc.bar, tintA)
					bd = blendRGBA(pal.border, hc.bar, bdA)
				} else {
					col = pal.accent
					bg = blendRGBA(pal.surface, pal.accent, tintA*0.9)
					bd = blendRGBA(pal.border, pal.accent, bdA*0.9)
				}
			} else if i == 2 {
				col = pal.muted
			}
			c.roundRectBorder(tx, y, tw, tileH, min(8, cardRadius(pal.style)), bg, bd)
			c.textMidW(tx+14, y+8, 16, 11, weightMedium, f.label, pal.muted)
			size := 23
			if c.face.measureW(f.value, size, weightBold) > float64(tw-28) {
				size = 17
			}
			c.textMidW(tx+14, y+25, 28, size, weightBold, fitW(c.face, f.value, size, weightBold, tw-28), col)
			c.textMidW(tx+14, y+53, 15, 10, weightRegular, fitW(c.face, subs[i], 10, weightRegular, tw-28), pal.subtle)
		}

		// Sample health proportional bar
		barY := y + tileH + 12
		validN, _ := strconv.Atoi(b.facts[0].value)
		timeoutN, _ := strconv.Atoi(b.facts[1].value)
		failN, _ := strconv.Atoi(b.facts[2].value)
		total := validN + timeoutN + failN
		c.roundRect(left, barY, innerW, 8, 4, pal.surfaceSubtle)
		if total > 0 {
			sx := left
			drawSeg := func(n int, col color.RGBA) {
				if n <= 0 {
					return
				}
				sw := max(3, int(math.Round(float64(innerW)*float64(n)/float64(total))))
				if sx+sw > right {
					sw = right - sx
				}
				if sw > 0 {
					c.roundRect(sx, barY, sw, 8, 4, col)
					sx += sw + 1
				}
			}
			drawSeg(validN, pal.success)
			drawSeg(timeoutN, pal.partial)
			drawSeg(failN, pal.failure)
		}
		summaryLine := fmt.Sprintf(
			b.en.pick("样本分布：有效 %d   ·   超时 %d   ·   失败 %d", "Samples: Valid %d   ·   Timeouts %d   ·   Failed %d"),
			validN, timeoutN, failN,
		)
		c.textMidW(left, barY+13, 18, 11, weightMedium, summaryLine, pal.muted)
		return
	}

	// --- 2. Loaded Latency ---
	if chart.kind == "loaded" {
		const heroW = 264
		const boxH = 98
		main := b.facts[chart.primary]
		heroCol := pal.muted
		heroBg := pal.surfaceSubtle
		heroBd := pal.border
		if b.deltaVal != nil {
			heroCol = loadedDeltaColor(pal, *b.deltaVal)
			tintA, bdA := 0.09, 0.30
			if pal.dark {
				tintA, bdA = 0.13, 0.36
			}
			heroBg = blendRGBA(pal.surface, heroCol, tintA)
			heroBd = blendRGBA(pal.border, heroCol, bdA)
		}
		c.roundRectBorder(left, y, heroW, boxH, min(8, cardRadius(pal.style)), heroBg, heroBd)
		c.textMidW(left+16, y+10, 18, 12, weightMedium, b.en.pick("负载延迟增量 (负载 − 空闲)", "Latency Delta (Load − Idle)"), pal.inkSecondary)
		size := 27
		if c.face.measureW(main.value, size, weightBold) > heroW-32 {
			size = 20
		}
		c.textMidW(left+16, y+32, 36, size, weightBold, fitW(c.face, main.value, size, weightBold, heroW-32), heroCol)
		c.textMidW(left+16, y+72, 18, 11, weightMedium, fitW(c.face, b.note, 11, weightMedium, heroW-32), pal.muted)

		// Right comparison bars
		chartX := left + heroW + 22
		labelW := 136
		valW := 96
		trackX := chartX + labelW + 10
		trackW := max(80, right-trackX-valW-10)

		peak := 0.0
		for _, idx := range chart.bars {
			if v, ok := parseDiagMs(b.facts[idx].value); ok {
				peak = max(peak, v)
			}
		}
		for i, idx := range chart.bars {
			f := b.facts[idx]
			countF := b.facts[chart.counts[i]]
			ry := y + 4 + i*48
			c.textMidW(chartX, ry, 22, 13, weightSemiBold, fitW(c.face, f.label, 13, weightSemiBold, labelW), pal.ink)
			c.textMidW(chartX, ry+22, 16, 10, weightRegular, fitW(c.face, countF.label+" "+countF.value, 10, weightRegular, labelW+trackW), pal.subtle)

			barColor := pal.accent
			valColor := pal.ink
			if v, ok := parseDiagMs(f.value); ok {
				hc := pal.latencyHeatCell(v)
				if i == 0 {
					barColor = pal.accent2
					valColor = pal.latencyTone(v)
				} else {
					barColor = hc.bar
					valColor = pal.latencyTone(v)
				}
				c.roundRect(trackX, ry+6, trackW, 10, 5, pal.surfaceSubtle)
				if v > 0 && peak > 0 {
					c.roundRect(trackX, ry+6, max(4, int(float64(trackW)*v/peak)), 10, 5, barColor)
				}
			} else {
				c.roundRect(trackX, ry+6, trackW, 10, 5, pal.surfaceSubtle)
				valColor = pal.muted
			}
			c.textRightMidW(right, ry, 22, 15, weightBold, fitW(c.face, f.value, 15, weightBold, valW), valColor)
		}
		return
	}

	// --- 3. HTTP Request Stage Timings ---
	const heroW = 264
	h := max(108, len(chart.bars)*29+14)
	main := b.facts[chart.primary]

	heroCol := pal.accent
	heroBg := blendRGBA(pal.surface, pal.accent, 0.08)
	heroBd := blendRGBA(pal.border, pal.accent, 0.28)
	if ms, ok := parseDiagMs(main.value); ok {
		heroCol = pal.latencyTone(ms)
		hc := pal.latencyHeatCell(ms)
		tintA, bdA := 0.09, 0.30
		if pal.dark {
			tintA, bdA = 0.13, 0.36
		}
		heroBg = blendRGBA(pal.surface, hc.bar, tintA)
		heroBd = blendRGBA(pal.border, hc.bar, bdA)
	} else {
		heroCol = pal.muted
		heroBg = pal.surfaceSubtle
		heroBd = pal.border
	}
	c.roundRectBorder(left, y, heroW, h, min(8, cardRadius(pal.style)), heroBg, heroBd)
	c.textMidW(left+16, y+12, 18, 12, weightMedium, main.label, pal.inkSecondary)
	size := 28
	if c.face.measureW(main.value, size, weightBold) > heroW-32 {
		size = 20
	}
	c.textMidW(left+16, y+36, 38, size, weightBold, fitW(c.face, main.value, size, weightBold, heroW-32), heroCol)
	subTag := b.en.pick("首次请求总首字节时间", "First request time-to-first-byte")
	if b.primaryVal == nil {
		subTag = b.en.pick("已观测最末阶段", "Last observed stage")
	}
	c.textMidW(left+16, y+h-26, 18, 11, weightRegular, fitW(c.face, subTag, 11, weightRegular, heroW-32), pal.muted)

	// Right stage breakdown bars (or explanatory callout when only 1 stage was observed)
	chartX := left + heroW + 22
	if len(chart.bars) == 0 {
		callW := right - chartX
		bg, bd, fg, dot := pal.surfaceSubtle, pal.border, pal.inkSecondary, pal.muted
		if b.tone == model.StatusFailed || b.tone == model.StatusTimeout {
			bg, bd, fg, dot = pal.calloutErrorBg, pal.calloutErrorBorder, pal.calloutErrorInk, pal.failure
		} else if b.tone == model.StatusPartial || b.tone == model.StatusRestricted {
			bg, bd, fg, dot = pal.badgePartial.bg, pal.badgePartial.border, pal.badgePartial.fg, pal.partial
		}
		c.roundRectBorder(chartX, y, callW, h, min(8, cardRadius(pal.style)), bg, bd)
		c.circle(float64(chartX+18), float64(y+26), 3.5, dot)
		c.textMidW(chartX+28, y+16, 20, 13, weightSemiBold, b.en.pick("未完成后续阶段观测", "Subsequent stages not recorded"), fg)
		detail := b.en.pick("首次请求在记录到首字节前中断，仅保留已观测到的最末阶段耗时。", "The first request ended before TTFB; only the last observed stage is shown.")
		if b.tone == model.StatusSuccess {
			detail = b.en.pick("本次请求未拆分出更多独立子阶段（常见于复用连接或代理端远端解析）。", "No additional sub-stages were exposed (common with reused connections or proxy-side resolution).")
		}
		c.textMidW(chartX+16, y+44, 22, 12, weightRegular, fitW(c.face, detail, 12, weightRegular, callW-32), pal.muted)
		if b.note != "" {
			ny := y + h + 8
			c.textMidW(left, ny, 20, 11, weightRegular, fitW(c.face, b.note, 11, weightRegular, innerW), pal.muted)
		}
		return
	}
	labelW := 112
	valW := 124
	trackX := chartX + labelW + 10
	trackW := max(100, right-trackX-valW-10)

	peak := 0.0
	if mainMs, ok := parseDiagMs(main.value); ok {
		peak = mainMs
	}
	for _, idx := range chart.bars {
		if v, ok := parseDiagMs(b.facts[idx].value); ok {
			peak = max(peak, v)
		}
	}
	stagePalette := []color.RGBA{pal.accent, pal.speedDown, pal.accent2, pal.success}
	for i, idx := range chart.bars {
		f := b.facts[idx]
		step := h / max(1, len(chart.bars))
		ry := y + i*step + (step-24)/2
		col := stagePalette[idx%len(stagePalette)]

		c.circle(float64(chartX+4), float64(ry+12), 3.0, col)
		c.textMidW(chartX+14, ry, 24, 13, weightMedium, fitW(c.face, f.label, 13, weightMedium, labelW-14), pal.inkSecondary)
		c.roundRect(trackX, ry+7, trackW, 10, 5, pal.surfaceSubtle)

		valText := f.value
		if v, ok := parseDiagMs(f.value); ok && peak > 0 {
			c.roundRect(trackX, ry+7, max(4, int(float64(trackW)*v/peak)), 10, 5, col)
			if b.primaryVal != nil && *b.primaryVal > 0 {
				pct := int(math.Round(v / *b.primaryVal * 100))
				valText = fmt.Sprintf("%s (%d%%)", f.value, pct)
			}
		}
		c.textRightMidW(right, ry, 24, 13, weightSemiBold, fitW(c.face, valText, 13, weightSemiBold, valW), pal.ink)
	}

	// Non-additive overlap explanation footer
	if b.note != "" {
		ny := y + h + 8
		c.textMidW(left, ny, 20, 11, weightRegular, fitW(c.face, b.note, 11, weightRegular, innerW), pal.muted)
	}
}

func parseDiagMs(s string) (float64, bool) {
	if s == "" || s == "—" || !strings.HasSuffix(s, " ms") {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.TrimSuffix(s, " ms"), 64)
	if err != nil || !validMeasurementValue(v) {
		return 0, false
	}
	return v, true
}

// drawRoute renders the high-craft MTR / Traceroute hop table across the 960px canvas.
func (b diagnosticBlock) drawRoute(c sheetCanvas, y int) int {
	const x = matrixMargin
	const w = diagnosticWidth - 2*x // 928px
	const rh = diagnosticRowH
	const hh = diagnosticHeaderH
	pal, en := c.pal, b.en

	// Header strip
	c.rect(x+1, y, w-2, hh, pal.headerBg)
	c.rect(x+1, y+hh-1, w-2, 1, pal.border)
	c.textCenterMidW(x+4, 44, y, hh, 11, weightSemiBold, en.pick("跳号", "Hop"), pal.inkSecondary)
	c.textMidW(x+52, y, hh, 11, weightSemiBold, en.pick("地区 / 网络归属", "Region / Network"), pal.inkSecondary)

	// Column right anchors (relative to x)
	repliesX, lossX, avgX := 336, 408, 480
	trackX, trackEnd := 496, 666
	statCols := []int{730, 792, 854, 914}
	if b.trace {
		repliesX, avgX = 390, 482
		trackX, trackEnd = 502, 910
	}

	hdrRight := func(rx int, label string) {
		c.textRightMidW(x+rx, y, hh, 11, weightSemiBold, label, pal.inkSecondary)
	}
	hdrRight(repliesX, en.pick("收 / 发", "Rx / Tx"))
	if b.trace {
		hdrRight(avgX, "RTT (ms)")
	} else {
		hdrRight(lossX, en.pick("未响应", "Loss"))
		hdrRight(avgX, en.pick("平均", "Avg"))
		hdrRight(statCols[0], en.pick("最近", "Last"))
		hdrRight(statCols[1], en.pick("最佳", "Best"))
		hdrRight(statCols[2], en.pick("最差", "Worst"))
		hdrRight(statCols[3], en.pick("标准差", "StdDev"))
	}
	trackHdr := en.pick("RTT 区间分布", "RTT Range")
	if b.peak > 0 {
		trackHdr = fmt.Sprintf("0 — %.1f ms", b.peak)
	}
	c.textCenterMidW(x+trackX, trackEnd-trackX, y, hh, 10, weightSemiBold, trackHdr, pal.muted)
	y += hh

	for i, r := range b.rows {
		h := r.hop
		dest := i+1 == b.destination
		noReply := h.Received == nil || *h.Received == 0

		// Subtle zebra striping; destination row gets a calm highlight wash
		if dest {
			destWash := 0.075
			if pal.dark {
				destWash = 0.11
			}
			c.rect(x+1, y, w-2, rh, blendRGBA(pal.surface, pal.accent, destWash))
			c.roundRectAlphaF(float64(x+5), float64(y+6), 3, float64(rh-12), 1.5, pal.accent, 1.0)
		} else if i%2 == 1 {
			c.rect(x+1, y, w-2, rh, pal.rowStripe)
		}
		if i > 0 {
			c.rect(x+12, y, w-24, 1, pal.rule)
		}

		// Hop number
		hopCol := pal.muted
		if dest {
			hopCol = pal.accent
		}
		c.textCenterMidW(x+4, 44, y, rh, 13, weightBold, strconv.Itoa(h.Number), hopCol)

		// Region / Network + ASN & alias subtitle
		label, sub := en.location(h), r.aliases
		if h.ASN > 0 {
			if sub != "" {
				sub = fmt.Sprintf("AS%d  ·  %s", h.ASN, sub)
			} else {
				sub = fmt.Sprintf("AS%d", h.ASN)
			}
		}
		if r.continuation {
			label, sub = sub, ""
		}
		ink := pal.ink
		if dest {
			ink = pal.accent
		} else if noReply {
			ink = pal.muted
		}
		locW := repliesX - 118
		if b.trace {
			locW = repliesX - 122
		}
		if sub != "" {
			c.textMidW(x+52, y+4, 20, 13, weightSemiBold, fitW(c.face, label, 13, weightSemiBold, locW), ink)
			c.textMidW(x+52, y+24, 15, 11, weightMedium, fitW(c.face, sub, 11, weightMedium, locW), pal.muted)
		} else {
			c.textMidW(x+52, y, rh, 13, weightSemiBold, fitW(c.face, label, 13, weightSemiBold, locW), ink)
		}

		if !r.continuation {
			c.textRightMidW(x+repliesX, y, rh, 12, weightMedium, replyCount(h)+" / "+strconv.Itoa(h.Sent), pal.inkSecondary)

			if !b.trace {
				lossCol := pal.muted
				if h.Loss != nil && validMeasurementValue(*h.Loss) {
					if *h.Loss == 0 {
						lossCol = pal.success
					} else if dest || *h.Loss >= 50 {
						lossCol = pal.lossTone(*h.Loss)
					} else {
						lossCol = pal.partial
					}
				}
				c.textRightMidW(x+lossX, y, rh, 12, weightSemiBold, missedPct(h), lossCol)
				if !noReply {
					for j, v := range []*float64{h.Last, h.Best, h.Worst, h.StdDev} {
						c.textRightMidW(x+statCols[j], y, rh, 12, weightMedium, fitW(c.face, diagNumber(v), 12, weightMedium, 58), pal.inkSecondary)
					}
				} else {
					for j := range statCols {
						c.textRightMidW(x+statCols[j], y, rh, 12, weightRegular, "—", pal.subtle)
					}
				}
			}

			// RTT numeric + Range Track (NEVER draw 0ms dot/bar on noReply hops!)
			if !noReply {
				if v := h.RTT(); v != nil && validMeasurementValue(*v) {
					rttCol := pal.latencyTone(*v)
					c.textRightMidW(x+avgX, y, rh, 13, weightBold, fitW(c.face, diagNumber(v), 13, weightBold, 66), rttCol)
					pos := func(ms float64) int {
						return x + trackX + int(float64(trackEnd-trackX)*min(1.0, max(0.0, ms/max(b.peak, 0.001))))
					}
					cy := y + rh/2
					c.roundRect(x+trackX, cy-2, trackEnd-trackX, 4, 2, pal.surfaceSubtle)
					if !b.trace && h.Best != nil && h.Worst != nil && *h.Worst > *h.Best {
						bx, wx := pos(*h.Best), pos(*h.Worst)
						c.roundRect(bx, cy-4, max(4, wx-bx), 8, 4, blendRGBA(pal.surface, pal.accent2, 0.45))
					}
					c.circle(float64(pos(*v)), float64(cy), 4.0, rttCol)
				}
			} else {
				c.textRightMidW(x+avgX, y, rh, 12, weightRegular, "—", pal.subtle)
				c.textCenterMidW(x+trackX, trackEnd-trackX, y, rh, 11, weightRegular, "—", pal.subtle)
			}
		}
		y += rh
	}
	return y + 6
}
