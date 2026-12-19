package report

import (
	"fmt"
	"image"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/model"
)

type diagnosticSheet struct {
	title       string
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
		return en.pick("单次路由快照", "Traceroute snapshot")
	case diagnostics.Route(mode):
		return en.pick("MTR 线路诊断", "MTR route diagnostics")
	case mode == diagnostics.Loaded:
		return en.pick("负载延迟", "Loaded latency")
	case mode == diagnostics.HTTP:
		return en.pick("代理请求分段耗时", "Proxy request timings")
	case mode == diagnostics.Stability:
		return en.pick("延迟稳定性", "Latency stability")
	}
	return en.pick("线路诊断", "Route diagnostics")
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
	sheet := diagnosticSheet{title: en.diagnosticTitle(mode)}
	if len(v.Nodes) == 0 {
		empty := diagnosticBlock{title: en.pick("本页没有节点", "No nodes on this page"), context: en.pick("未取得诊断数据", "No diagnostic data")}
		sheet.blocks = []diagnosticBlock{empty}
		sheet.nodeHeights = []int{empty.height() + reportTopGap}
		return sheet
	}
	var ids []string
	for i, n := range v.Nodes {
		ordinal := v.Page.Index*v.Page.Size + i + 1
		if raw, ok := strings.CutPrefix(n.Name, "#"); ok {
			if id, err := strconv.Atoi(raw); err == nil && id > 0 && id <= v.Page.Total {
				ordinal = id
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
			backend := id + 1
			switch m.Status {
			case model.StatusSuccess, model.StatusFailed, model.StatusTimeout, model.StatusRestricted, model.StatusUnsupported, model.StatusSkipped, model.StatusPartial, StatusUnselected, StatusMissing, StatusPending, StatusCanceled:
			default:
				m.Status = model.StatusUnknown
			}
			o := reportObservation(m.Diagnostic)
			if o != nil && diagnostics.Route(o.Mode) {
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
					sheet.blocks = append(sheet.blocks, en.routeBlocks(seg, strings.HasPrefix(o.Mode, "trace_"), ordinal, backend)...)
				}
				continue
			}
			if mode == diagnostics.Loaded && hasLoad[m.BackendID] {
				if m.ItemID == "latency.tcp" {
					continue
				}
				// An interrupted direction may have no load observation.
				// Retain only its own backend's idle record, never a delta.
				if isBandwidthMetric(m) && o == nil {
					o = &diagnostics.Observation{Mode: diagnostics.Loaded, Idle: baseline[m.BackendID]}
				}
			}
			if o != nil && (o.Mode == diagnostics.Stability || o.Mode == diagnostics.Loaded || o.Mode == diagnostics.HTTP) {
				if o.Mode == diagnostics.Loaded && !isBandwidthMetric(m) {
					// An idle measurement alone is not an implicit download.
					o = &diagnostics.Observation{Mode: diagnostics.Stability, Idle: o.Idle}
				}
				b := en.appBlock(m, o, ordinal, backend, opts.effectiveSpeedUnit())
				if b.outcome == "" {
					b.outcome = StatusLabelLang(m.Status, lang)
				}
				if len(b.facts) == 0 {
					b.note = en.pick("未记录可用样本", "No samples recorded")
				}
				sheet.blocks = append(sheet.blocks, b)
				continue
			}
			// A canceled backend or legacy worker may have no observation at all.
			name := en.pick("测试", "Test")
			switch m.ItemID {
			case routeItem:
				name = en.pick("线路诊断", "Route diagnostics")
			case "latency.tcp":
				name = en.pick("TCP 延迟", "TCP latency")
			case "connectivity.http":
				name = en.pick("代理请求", "Proxy request")
			case "bandwidth.download":
				name = en.pick("下载", "Download")
			case "bandwidth.upload":
				name = en.pick("上传", "Upload")
			}
			text := en.pick("未取得诊断数据", "No diagnostic data")
			if m.Reason != "" {
				text = reportReasonLang(m, lang)
			}
			sheet.blocks = append(sheet.blocks, diagnosticBlock{
				title:   fmt.Sprintf(en.pick("节点 #%d   ·   后端 %d   ·   %s", "Node #%d   ·   Backend %d   ·   %s"), ordinal, backend, name),
				outcome: StatusLabelLang(m.Status, lang), tone: m.Status, context: text,
			})
		}
		if len(sheet.blocks) == before {
			sheet.blocks = append(sheet.blocks, diagnosticBlock{
				title:   fmt.Sprintf(en.pick("节点 #%d", "Node #%d"), ordinal),
				context: en.pick("没有可显示的诊断指标，请检查报告列设置", "No visible diagnostic metrics. Check report columns."),
			})
		}
		h := 0
		for _, b := range sheet.blocks[before:] {
			h += b.height() + reportTopGap
		}
		sheet.nodeHeights = append(sheet.nodeHeights, h)
	}
	return sheet
}

// Pages still index nodes, as required by Web, share and Telegram endpoints.
// Use the tallest observed node so multi-backend paths fit the photo budget.
// Long paths repeat their context inside a single node's PNG.
func (p diagnosticSheet) pageLayout(scale int) (int, int) {
	largest := max(1, slices.Max(p.nodeHeights))
	const fixed = matrixHeaderH + 2*reportTopGap + footerMinH
	if (largest+fixed+diagnosticWidth)*scale > autoPageMaxDimSum {
		scale = 1
	}
	maxH := min(autoPageMaxDimSum/scale-diagnosticWidth, int(math.Floor(float64(diagnosticWidth)*autoPageMaxAspect)))
	return max(1, (maxH-fixed)/largest), scale
}

func (p diagnosticSheet) draw(c sheetCanvas, v model.ReportView, opts Options) int {
	lang := opts.effectiveLang()
	loc := localeFor(lang)
	tag := ""
	if v.Page.TotalPages > 1 {
		tag = loc.pageOf(v.Page.Index+1, v.Page.TotalPages)
	}
	title := p.title
	if opts.hasCustomTitle() {
		title += "   ·   " + opts.Title
	}
	y := drawReportTopBar(c, diagnosticWidth, topBarInfo{compact: true, title: title, state: v.State, lang: lang, page: v.Page, pageTag: tag, timestamp: v.GeneratedAt.Format(reportTimestampFormat)}) + reportTopGap
	for _, b := range p.blocks {
		h := b.height()
		if c.img != nil && c.img.Bounds().Overlaps(image.Rect(0, (y-2)*c.s(), diagnosticWidth*c.s(), (y+h+6)*c.s())) {
			b.draw(c, y)
		}
		y += h + reportTopGap
	}
	// Keep the configured brand and protected watermark, not raw filter strings,
	// backend IDs or metadata that can contain the actual probe destination.
	safe := model.ReportView{Page: v.Page, GeneratedAt: v.GeneratedAt}
	footer := measureStructuredFooter(c.face, diagnosticWidth, buildFooterMeta(safe, opts, nil, "", ""))
	return y + drawStructuredFooter(c, diagnosticWidth, y, footer)
}

func (b diagnosticBlock) draw(c sheetCanvas, y int) {
	const x = matrixMargin
	const w = diagnosticWidth - 2*x
	pal := c.pal
	c.cardBordered(x, y, w, b.height(), cardRadius(pal.style), cardBorderColor(pal))
	fg := pal.inkSecondary
	switch b.tone {
	case model.StatusSuccess:
		fg = pal.badgeSuccess.fg
	case model.StatusFailed, model.StatusTimeout:
		fg = pal.badgeFailure.fg
	case model.StatusPartial, model.StatusRestricted:
		fg = pal.badgePartial.fg
	}
	statusW := int(c.face.measureW(b.outcome, 14, weightBold)) + 12
	c.textMidW(x+16, y+8, 26, 16, weightBold, fitW(c.face, b.title, 16, weightBold, w-statusW-32), pal.ink)
	c.textRightMidW(x+w-16, y+8, 26, 14, weightBold, b.outcome, fg)
	c.textMidW(x+16, y+37, 24, 12, weightMedium, fitW(c.face, b.context, 12, weightMedium, w-32), pal.muted)
	y += 62
	if b.chart != nil {
		b.drawChart(c, y)
		return
	}
	if b.endpoint != "" {
		c.rect(x+1, y, w-2, 1, pal.rule)
		data := []diagnosticFact{
			{b.en.pick("终点归属", "Destination"), b.endpoint},
			{b.en.pick("响应 / 发送", "Replies / sent"), b.facts[1].value + " / " + b.facts[0].value},
		}
		if !b.trace {
			data = append(data, diagnosticFact{b.en.pick("未响应", "No reply"), b.facts[2].value})
		}
		label := b.en.pick("平均延迟", "Average RTT")
		if b.trace {
			label = "RTT"
		}
		data = append(data, diagnosticFact{label, b.facts[len(b.facts)-1].value})
		for i, f := range data {
			cx, cw := x+16, 265
			if i > 0 {
				cw = (w - 297) / (len(data) - 1)
				cx += 265 + cw*(i-1)
			}
			col, size := pal.ink, 16
			if i == len(data)-1 {
				col, size = pal.accent, 19
			}
			if !b.trace && i == 2 && f.value != "0%" && f.value != "—" {
				col = pal.badgePartial.fg
			}
			c.textMidW(cx, y+6, 17, 12, weightMedium, f.label, pal.muted)
			c.textMidW(cx, y+22, 28, size, weightBold, fitW(c.face, f.value, size, weightBold, cw-6), col)
		}
		y += 58
	}
	if len(b.rows) > 0 {
		y = b.drawRoute(c, y)
	}
	if b.note != "" {
		c.rect(x+1, y, w-2, 1, pal.rule)
		c.textMidW(x+16, y+2, 31, 12, weightRegular, fitW(c.face, b.note, 12, weightRegular, w-32), pal.muted)
	}
}

// Each bar is an independent duration. HTTP phases may overlap.
func (b diagnosticBlock) drawChart(c sheetCanvas, y int) {
	const left = matrixMargin + 16
	const right = diagnosticWidth - left
	const chartX = left + 272
	const track = chartX + 146
	const trackW = right - track - 118
	chart, pal := b.chart, c.pal
	h := max(96, len(chart.bars)*27)
	main := b.facts[chart.primary]
	c.rect(left, y, right-left, 1, pal.rule)
	if len(chart.counts) == 3 {
		// Stability statistics have different meanings. Compare their numeric
		// values directly rather than treating variation as a latency percentile.
		for i, idx := range []int{chart.primary, chart.bars[0], chart.bars[1]} {
			f := b.facts[idx]
			x := left + i*(right-left)/3
			if i > 0 {
				c.rect(x-16, y+14, 1, 49, pal.rule)
			}
			c.textMidW(x, y+8, 20, 13, weightMedium, f.label, pal.muted)
			col := pal.ink
			if i == 0 {
				col = pal.accent
			}
			size := 24
			if c.face.measureW(f.value, size, weightBold) > 224 {
				size = 17
			}
			c.textMidW(x, y+27, 36, size, weightBold, fitW(c.face, f.value, size, weightBold, 224), col)
		}
		var parts []string
		for _, idx := range chart.counts {
			f := b.facts[idx]
			parts = append(parts, f.label+" "+f.value)
		}
		c.textMidW(left, y+70, 21, 12, weightMedium, strings.Join(parts, "   ·   "), pal.muted)
		return
	}
	if len(chart.bars) == 0 {
		if main.value == "—" {
			c.textMidW(left, y+8, 42, 16, weightMedium, b.en.pick("未记录阶段耗时", "No timing samples"), pal.muted)
		} else {
			c.textMidW(left, y+10, 24, 13, weightMedium, main.label, pal.inkSecondary)
			c.textMidW(left, y+34, 40, 26, weightBold, main.value, pal.ink)
		}
		c.textMidW(left, y+76, 18, 12, weightMedium, b.note, pal.muted)
		return
	}
	c.roundRect(left, y+9, 242, h-3, 9, blendRGBA(pal.surface, pal.accent, 0.065))
	c.textMidW(left+14, y+15, 21, 13, weightMedium, main.label, pal.inkSecondary)
	size := 26
	if c.face.measureW(main.value, size, weightBold) > 210 {
		size = 19
	}
	c.textMidW(left+14, y+35, 35, size, weightBold, fitW(c.face, main.value, size, weightBold, 210), pal.accent)
	c.textMidW(left+14, y+73, 19, 12, weightMedium, fitW(c.face, b.note, 12, weightMedium, 212), pal.muted)
	value := func(idx int) float64 {
		n, _ := strconv.ParseFloat(strings.TrimSuffix(b.facts[idx].value, " ms"), 64)
		return n
	}
	peak := 0.0
	if len(chart.counts) == 0 {
		peak = value(chart.primary)
	}
	for _, idx := range chart.bars {
		peak = max(peak, value(idx))
	}
	for i, idx := range chart.bars {
		f := b.facts[idx]
		step := h / len(chart.bars)
		cy := y + 6 + i*step + (step-26)/2
		if len(chart.counts) == 2 {
			cy = y + 4 + i*step
		}
		c.textMidW(chartX, cy, 26, 13, weightMedium, fitW(c.face, f.label, 13, weightMedium, 140), pal.inkSecondary)
		c.textRightMidW(right, cy, 26, 14, weightSemiBold, fitW(c.face, f.value, 14, weightSemiBold, 112), pal.ink)
		if f.value != "—" {
			c.roundRect(track, cy+9, trackW, 8, 4, pal.surfaceSubtle)
			if v := value(idx); v > 0 && peak > 0 {
				col := pal.accent
				if len(chart.counts) == 2 && i == 0 {
					col = pal.accent2
				}
				c.roundRect(track, cy+9, max(2, int(float64(trackW)*v/peak)), 8, 4, col)
			}
		}
		if len(chart.counts) == 2 {
			count := b.facts[chart.counts[i]]
			c.textMidW(chartX, cy+24, 17, 11, weightRegular, count.label+"   "+count.value, pal.muted)
		}
	}
}

// All continuations of one segment share a time scale. The range spans the
// best and worst samples. The dot marks the mean or the single observed RTT.
func (b diagnosticBlock) drawRoute(c sheetCanvas, y int) int {
	const x = matrixMargin
	const w = diagnosticWidth - 2*x
	const rh = diagnosticRowH
	const hh = diagnosticHeaderH
	pal, en := c.pal, b.en
	c.rect(x+1, y, w-2, hh, pal.headerBg)
	c.textCenterMidW(x, 46, y, hh, 12, weightSemiBold, en.pick("跳号", "Hop"), pal.inkSecondary)
	c.textMidW(x+50, y, hh, 12, weightSemiBold, en.pick("地区 / 网络", "Region / network"), pal.inkSecondary)
	replies, avg, track, end := 265, 397, 413, 507
	if b.trace {
		replies, avg, track, end = 334, 460, 490, 758
	}
	header := func(right int, text string) {
		c.textRightMidW(x+right, y, hh, 12, weightSemiBold, text, pal.inkSecondary)
	}
	header(replies, en.pick("收 / 发", "Rx / Tx"))
	if b.trace {
		header(avg, "RTT (ms)")
	} else {
		header(330, en.pick("未响应", "No reply"))
		header(avg, en.pick("平均", "Avg"))
		header(580, en.pick("最近", "Last"))
		header(642, en.pick("最佳", "Best"))
		header(704, en.pick("最差", "Worst"))
		header(772, en.pick("标准差", "Std dev"))
	}
	if !b.trace {
		c.textCenterMidW(x+track, end-track, y, hh, 12, weightSemiBold, en.pick("延迟 (ms)", "RTT (ms)"), pal.inkSecondary)
	}
	y += hh
	for i, r := range b.rows {
		h := r.hop
		dest := i+1 == b.destination
		ink := pal.ink
		if dest {
			c.rect(x+1, y, w-2, rh, blendRGBA(pal.surface, pal.accent, 0.075))
			ink = pal.accent
		}
		if i > 0 {
			c.rect(x+12, y, w-24, 1, pal.rule)
		}
		c.textCenterMidW(x, 46, y, rh, 13, weightSemiBold, strconv.Itoa(h.Number), pal.muted)
		label, sub := en.location(h), r.aliases
		if h.ASN > 0 {
			sub = fmt.Sprintf("AS%d   ·   %s", h.ASN, sub)
		}
		if r.continuation {
			label, sub = sub, ""
		}
		if h.Received == nil || *h.Received == 0 {
			ink = pal.muted
		}
		rowH := rh
		if sub != "" {
			rowH = 27
			c.textMidW(x+50, y+23, 17, 11, weightMedium, fitW(c.face, sub, 11, weightMedium, 146), pal.muted)
		}
		c.textMidW(x+50, y, rowH, 14, weightSemiBold, fitW(c.face, label, 14, weightSemiBold, 146), ink)
		if !r.continuation {
			c.textRightMidW(x+replies, y, rh, 13, weightMedium, replyCount(h)+" / "+strconv.Itoa(h.Sent), pal.inkSecondary)
			if !b.trace {
				col := pal.muted
				if dest && h.Loss != nil && *h.Loss > 0 {
					col = pal.badgePartial.fg
				}
				c.textRightMidW(x+330, y, rh, 13, weightSemiBold, missedPct(h), col)
				if h.Received != nil && *h.Received > 0 {
					for j, v := range []*float64{h.Last, h.Best, h.Worst, h.StdDev} {
						c.textRightMidW(x+[]int{580, 642, 704, 772}[j], y, rh, 13, weightMedium, fitW(c.face, diagNumber(v), 13, weightMedium, 59), pal.inkSecondary)
					}
				}
			}
			if v := h.RTT(); v != nil && validMeasurementValue(*v) {
				c.textRightMidW(x+avg, y, rh, 14, weightBold, fitW(c.face, diagNumber(v), 14, weightBold, 64), ink)
				pos := func(ms float64) int {
					return x + track + int(float64(end-track)*min(1.0, max(0.0, ms/max(b.peak, 0.001))))
				}
				cy := y + rh/2
				c.roundRect(x+track, cy-1, end-track, 2, 1, pal.border)
				if !b.trace && h.Best != nil && h.Worst != nil && *h.Worst > *h.Best {
					c.roundRect(pos(*h.Best), cy-3, max(2, pos(*h.Worst)-pos(*h.Best)), 6, 3, blendRGBA(pal.surface, pal.accent2, 0.62))
				}
				c.circle(float64(pos(*v)), float64(cy), 3.5, pal.accent)
			}
		}
		y += rh
	}
	return y
}
