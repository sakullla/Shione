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
	caption := diagnosticText(loc.en).pick("仅显示观测结果   ·   地址与目标已脱敏", "Observed results only   ·   Addresses and targets masked")
	y := drawReportTopBar(c, diagnosticWidth, topBarInfo{title: title, state: v.State, lang: lang, page: v.Page, pageTag: tag, timestamp: v.GeneratedAt.Format(reportTimestampFormat),
		kpis: []summaryItem{{label: loc.kpiNodes, val: strconv.Itoa(len(v.Nodes)), col: c.pal.ink}, {label: caption}},
	}) + reportTopGap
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
	y += 70
	for i, f := range b.facts {
		cw := (w - 28) / len(b.facts)
		cx := x + 14 + i*cw
		if i > 0 {
			c.rect(cx-7, y, 1, 40, pal.rule)
		}
		c.textMidW(cx, y, 16, 11, weightMedium, fitW(c.face, f.label, 11, weightMedium, cw-12), pal.muted)
		c.textMidW(cx, y+17, 26, 16, weightBold, fitW(c.face, f.value, 16, weightBold, cw-12), pal.ink)
	}
	if len(b.facts) > 0 {
		y += 54
	}
	if len(b.columns) > 0 {
		const rh = diagnosticRowH
		cell := func(row []string, head, dest bool) {
			if head {
				c.rect(x+1, y, w-2, rh, pal.headerBg)
			} else {
				c.rect(x+1, y, w-2, 1, pal.rule)
			}
			if dest {
				c.rect(x+1, y+3, 3, rh-6, pal.accent)
			}
			cx := x + 8
			for i, t := range row {
				cw := (w - 16 - 54 - 136) / (len(row) - 2)
				if i == 0 {
					cw = 54
				} else if i == 1 {
					cw = 136
				}
				wt, col := weightMedium, pal.ink
				if head {
					wt, col = weightSemiBold, pal.inkSecondary
				} else if t == "—" {
					col = pal.subtle
				} else if dest {
					wt, col = weightBold, pal.accent
				}
				label := fitW(c.face, t, 12, wt, cw-8)
				if i < 2 {
					c.textMidW(cx+6, y, rh, 12, wt, label, col)
				} else {
					c.textRightMidW(cx+cw-6, y, rh, 12, wt, label, col)
				}
				cx += cw
			}
			y += rh
		}
		cell(b.columns, true, false)
		for i, row := range b.rows {
			cell(row, false, i+1 == b.destination)
		}
	}
	if b.note != "" {
		c.rect(x+1, y, w-2, 1, pal.rule)
		c.textMidW(x+16, y+2, 31, 12, weightRegular, fitW(c.face, b.note, 12, weightRegular, w-32), pal.muted)
	}
}
