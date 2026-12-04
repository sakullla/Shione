package report

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
)

// Use a detail sheet when a report describes a single node and execution site.
// Pages from larger jobs retain the comparison layout, even on the final page.
func singleSite(v model.ReportView) bool {
	if len(v.Nodes) != 1 || v.Page.Total != 1 {
		return false
	}
	metrics := v.Nodes[0].Metrics
	for _, m := range metrics {
		if m.BackendID != metrics[0].BackendID {
			return false
		}
	}
	return true
}

// nodeSheetWidth selects a compact single-node canvas width based on whether
// download and upload speed panels sit side-by-side.
func nodeSheetWidth(v model.ReportView) int {
	if len(v.Nodes) == 0 {
		return singleNarrowWidth
	}
	speedCount := 0
	for _, m := range v.Nodes[0].Metrics {
		if m.ItemID == "bandwidth.download" || m.ItemID == "bandwidth.upload" {
			speedCount++
		}
	}
	if speedCount >= 2 {
		return singleWideWidth
	}
	return singleNarrowWidth
}

func drawNodeSheet(img *image.RGBA, face *fontFace, v model.ReportView, width int, pal reportPalette, scale int, opts Options) int {
	c := sheetCanvas{img: img, face: face, pal: pal, scale: scale}
	const margin = 24
	w := width - 2*margin
	n := v.Nodes[0]
	brand := opts.effectiveBrand()
	customFooter := opts.effectiveFooter()
	maskIP := opts.maskIPEnabled()

	// 1. Crisp Themed Document Header
	const headerH = 104
	c.sheetHeader(width, headerH)
	c.textMidW(margin, 12, 18, 12, weightMedium, fitW(face, v.Title, 12, weightMedium, w-140), pal.muted)
	c.brandWordmark(width-margin, 12, 18, brand)
	c.textW(margin, 33, 24, weightBold, fitW(face, printableName(n.Name), 24, weightBold, w), pal.ink)

	site := ""
	if len(n.Metrics) > 0 {
		site = v.BackendNames[n.Metrics[0].BackendID]
	}
	pc := pal.statePill(v.State)
	metaY := 68
	pw := c.pill(margin, metaY, 24, 12, TaskStateLabel(v.State), pc.bg, pc.border, pc.fg, pc.dot)
	curX := margin + pw + 8
	if n.Protocol != "" {
		protoW := c.tag(curX, metaY+1, 22, 11, strings.ToUpper(n.Protocol), pal.surfaceSubtle, pal.border, pal.inkSecondary)
		curX += protoW + 10
	}
	if site != "" {
		c.textMidW(curX, metaY, 24, 13, weightMedium, fitW(face, site, 13, weightMedium, width-margin-curX), pal.inkSecondary)
	}

	y := headerH + 16

	// 2. Optional Entry Route Strip
	if n.Entrance != "" && !hasEntryMetric(n) {
		tagW := int(math.Ceil(face.measureW("入口候选", 11, weightMedium))) + 14
		entryX := margin + 12 + tagW + 10
		entryLines := wrapTextW(face, n.Entrance, 13, weightMedium, margin+w-14-entryX)
		stripH := max(38, len(entryLines)*20+16)
		c.card(margin, y, w, stripH, 10)
		c.tag(margin+12, y+(stripH-22)/2, 22, 11, "入口候选", pal.surfaceSubtle, pal.border, pal.inkSecondary)
		if len(entryLines) == 1 {
			c.textMidW(entryX, y, stripH, 13, weightMedium, entryLines[0], pal.inkSecondary)
		} else {
			startY := y + (stripH-len(entryLines)*20)/2
			for i, line := range entryLines {
				c.textMidW(entryX, startY+i*20, 20, 13, weightMedium, line, pal.inkSecondary)
			}
		}
		y += stripH + 14
	}

	var speed, other []model.MetricView
	for _, m := range n.Metrics {
		switch m.ItemID {
		case "bandwidth.download", "bandwidth.upload":
			speed = append(speed, m)
		default:
			other = append(other, m)
		}
	}

	// 3. Node-level TCP Failure Callout Banner
	var banneredTCP bool
	for _, m := range other {
		if m.ItemID == "latency.tcp" && m.FailureOwner == model.OwnerNode && m.Status == model.StatusFailed {
			reason := reportReason(m)
			lines := wrapTextW(face, reason, 14, weightSemiBold, w-44)
			bh := max(44, len(lines)*22+18)
			c.roundRectBorder(margin, y, w, bh, 10, pal.calloutErrorBg, pal.calloutErrorBorder)
			c.roundRect(margin+10, y+10, 3, bh-20, 2, pal.failure)
			if len(lines) == 1 {
				c.textMidW(margin+24, y, bh, 14, weightSemiBold, lines[0], pal.calloutErrorTitle)
			} else {
				startY := y + (bh-len(lines)*22)/2
				for i, line := range lines {
					c.textMidW(margin+24, startY+i*22, 22, 14, weightSemiBold, line, pal.calloutErrorTitle)
				}
			}
			y += bh + 14
			banneredTCP = true
			break
		}
	}

	// 4. Speed Test Panels (compact height when unsampled or failed)
	if len(speed) > 0 {
		panels := min(2, len(speed))
		const gap = 14
		pw := (w - (panels-1)*gap) / panels
		for rowStart := 0; rowStart < len(speed); rowStart += panels {
			rowEnd := min(len(speed), rowStart+panels)
			ph := 0
			for _, m := range speed[rowStart:rowEnd] {
				ph = max(ph, speedPanelHeight(m))
			}
			for j, m := range speed[rowStart:rowEnd] {
				panelX := margin + j*(pw+gap)
				c.speedPanel(panelX, y, pw, ph, m)
			}
			y += ph + 14
		}
	}

	// 5. Structured Metric Details Card
	type metricRow struct {
		label  string
		lines  []string
		status model.MeasurementStatus
		metric model.MetricView
		tone   color.RGBA
		h      int
	}
	var rows []metricRow
	var kernelText string
	bodyH := 0
	labelColW := 180
	valMaxW := max(220, w-labelColW-54)
	for _, m := range other {
		if m.ItemID == "node.kernel" {
			kernelText = m.Label + " " + m.DisplayValue
			continue
		}
		val := m.DisplayValue
		if m.Status != model.StatusSuccess || val == "" {
			val = StatusLabel(m.Status)
		}
		if strings.HasPrefix(m.ItemID, "service.") {
			if m.Summary != "" {
				val = m.Summary
			} else if m.HasText && m.Text != "" {
				val = m.Text
			} else if m.Status == model.StatusPartial {
				val = "仅自制"
			}
		}
		if m.ItemID == "topology.exit_ip" && m.HasText {
			val = maskExitIPDisplay(m.Text, m.Network, maskIP)
		}
		if m.ItemID == "connectivity.http" && m.HasValue && m.Text != "" {
			val += " · " + m.Text
		}
		tone := pal.ink
		if m.Status != model.StatusSuccess {
			tone = pal.metricTone(m.Status)
		} else if m.Unit == model.UnitMillisecond && m.HasValue {
			tone = pal.latencyTone(m.Value)
		} else if m.ItemID == "latency.loss" && m.HasValue {
			tone = pal.lossTone(m.Value)
		}
		lines := wrapTextW(face, val, 14, weightSemiBold, valMaxW)
		rh := max(40, len(lines)*20+18)
		rows = append(rows, metricRow{m.Label, lines, m.Status, m, tone, rh})
		bodyH += rh
	}
	if len(rows) > 0 {
		const headH = 34
		cardH := headH + bodyH
		c.card(margin, y, w, cardH, 10)
		c.roundRect(margin+1, y+1, w-2, headH, 9, pal.surfaceSubtle)
		c.rect(margin+1, y+headH-8, w-2, 8, pal.surfaceSubtle)
		c.rect(margin+1, y+headH, w-2, 1, pal.border)
		c.textMidW(margin+16, y, headH, 12, weightSemiBold, "检测项目", pal.muted)
		c.textRightMidW(margin+w-16, y, headH, 12, weightSemiBold, "观测结果", pal.muted)

		ry := y + headH
		for i, r := range rows {
			if i%2 == 1 {
				if i == len(rows)-1 {
					c.roundRect(margin+1, ry, w-2, r.h-1, 9, pal.rowStripe)
					c.rect(margin+1, ry, w-2, min(9, r.h-1), pal.rowStripe)
				} else {
					c.rect(margin+1, ry, w-2, r.h-1, pal.rowStripe)
				}
			}
			dot := r.tone
			if dot == pal.ink {
				dot = pal.success
			}
			c.circle(float64(margin+20), float64(ry)+float64(r.h)/2.0, 3.2, dot)
			c.textMidW(margin+32, ry, r.h, 14, weightMedium, fitW(face, r.label, 14, weightMedium, labelColW), pal.inkSecondary)

			if len(r.lines) == 1 && (r.status != model.StatusSuccess || r.metric.Unit == model.UnitMillisecond || r.metric.ItemID == "latency.loss" || strings.HasPrefix(r.metric.ItemID, "service.")) {
				bg, brd, fg := pal.metricBadge(r.metric)
				tw := int(math.Ceil(face.measureW(r.lines[0], 13, weightSemiBold)))
				bw := tw + 18
				bh := 24
				bx := margin + w - 16 - bw
				by := ry + (r.h-bh)/2
				c.roundRectBorder(bx, by, bw, bh, 6, bg, brd)
				c.textMidW(bx+9, by, bh, 13, weightSemiBold, r.lines[0], fg)
			} else if len(r.lines) == 1 {
				c.textRightMidW(margin+w-16, ry, r.h, 14, weightSemiBold, r.lines[0], r.tone)
			} else {
				startY := ry + (r.h-len(r.lines)*20)/2
				for j, line := range r.lines {
					c.textW(margin+labelColW+38, startY+j*20, 14, weightSemiBold, line, r.tone)
				}
			}
			if i < len(rows)-1 {
				c.rect(margin+16, ry+r.h-1, w-32, 1, pal.rule)
			}
			ry += r.h
		}
		y += cardH + 14
	}

	// 6. Consolidated Failure Diagnostics Box
	var diagLines [][]string
	for _, m := range n.Metrics {
		if m.Status == model.StatusSuccess || m.Reason == "" {
			continue
		}
		if strings.HasPrefix(m.ItemID, "service.") && m.Status == model.StatusPartial {
			continue
		}
		if banneredTCP && m.ItemID == "latency.tcp" && m.FailureOwner == model.OwnerNode && m.Status == model.StatusFailed {
			continue
		}
		diagLines = append(diagLines, wrapTextW(face, m.Label+" · "+reportReason(m), 13, weightMedium, w-40))
	}
	if v.Failure != nil {
		diagLines = append(diagLines, wrapTextW(face, failureText(v.Failure), 13, weightSemiBold, w-40))
	}
	if len(diagLines) > 0 {
		dh := 12
		for _, lines := range diagLines {
			dh += len(lines)*20 + 4
		}
		dh += 8
		c.roundRectBorder(margin, y, w, dh, 10, pal.calloutErrorBg, pal.calloutErrorBorder)
		dy := y + 10
		for idx, lines := range diagLines {
			isTaskFail := v.Failure != nil && idx == len(diagLines)-1
			col := pal.calloutErrorInk
			wt := weightMedium
			if isTaskFail {
				col = pal.calloutErrorTitle
				wt = weightSemiBold
			}
			c.circle(float64(margin+16), float64(dy)+10.0, 2.6, pal.failure)
			for j, line := range lines {
				c.textMidW(margin+26, dy+j*20, 20, 13, wt, line, col)
			}
			dy += len(lines)*20 + 4
		}
		y += dh + 14
	}

	// 7. Minimal Text-Only Footer
	c.rect(margin, y, w, 1, pal.border)
	footerY := y + 8
	leftFoot := brand
	if kernelText != "" {
		leftFoot = kernelText + " · " + brand
	}
	drawReportFooter(c, margin, footerY, w, leftFoot, customFooter, v.GeneratedAt.Format("2006-01-02 15:04:05 MST"))
	return footerY + 30
}

func speedPanelHeight(m model.MetricView) int {
	if m.Status != model.StatusSuccess || !m.HasValue {
		return 92
	}
	if len(m.Samples) == 0 {
		return 102
	}
	return 182
}

func (c sheetCanvas) speedPanel(x, y, w, h int, m model.MetricView) {
	pal := c.pal
	isUpload := m.ItemID == "bandwidth.upload"
	barCol := pal.speedDown
	if isUpload {
		barCol = pal.speedUp
	}

	c.card(x, y, w, h, 10)

	// Header row: indicator dot + direction label on left, duration/samples on right
	c.circle(float64(x+20), float64(y+23), 3.5, barCol)
	c.textMidW(x+30, y+13, 20, 13, weightSemiBold, m.Label, pal.inkSecondary)

	if m.Status != model.StatusSuccess || !m.HasValue {
		c.textW(x+16, y+44, 24, weightBold, StatusLabel(m.Status), pal.metricTone(m.Status))
		return
	}

	if len(m.Samples) == 0 {
		c.textRightMidW(x+w-16, y+13, 20, 11, weightMedium, "未记录分段采样", pal.subtle)
		number := fmt.Sprintf("%.2f", m.Value)
		numY := y + 42
		c.textW(x+16, numY, 32, weightBold, number, pal.ink)
		baseline := float64(numY) + c.face.ascentPixels(32)
		numW := c.face.measureW(number, 32, weightBold)
		c.textBaselineW(float64(x+16)+numW+6, baseline, 13, weightSemiBold, string(m.Unit), pal.muted)
		return
	}

	end := m.Samples[len(m.Samples)-1].Offset
	peak := 0.0
	for _, s := range m.Samples {
		peak = math.Max(peak, s.Value)
	}
	metaRight := fmt.Sprintf("%d 段采样", len(m.Samples))
	if end > 0 {
		metaRight = fmt.Sprintf("%.2f s · %d 段采样", end.Seconds(), len(m.Samples))
	}
	c.textRightMidW(x+w-16, y+13, 20, 12, weightMedium, metaRight, pal.muted)

	// Core readout row: big average speed + unit on left, peak value on right
	number := fmt.Sprintf("%.2f", m.Value)
	numY := y + 40
	c.textW(x+16, numY, 32, weightBold, number, pal.ink)
	baseline := float64(numY) + c.face.ascentPixels(32)
	numW := c.face.measureW(number, 32, weightBold)
	c.textBaselineW(float64(x+16)+numW+6, baseline, 13, weightSemiBold, string(m.Unit), pal.muted)

	peakVal := fmt.Sprintf("%.2f %s", peak, string(m.Unit))
	peakValW := c.face.measureW(peakVal, 14, weightSemiBold)
	c.textRightBaselineW(float64(x+w-16), baseline, 14, weightSemiBold, peakVal, barCol)
	c.textRightBaselineW(float64(x+w-16)-peakValW-5, baseline, 12, weightMedium, "峰值", pal.muted)

	// Sample plot container
	plotX, plotY, plotW, plotH := x+16, y+90, w-32, 76
	c.roundRectBorder(plotX, plotY, plotW, plotH, 8, pal.plotBg, pal.border)

	innerX, innerY, innerW, innerH := plotX+12, plotY+10, plotW-24, plotH-20
	// Subtle dashed horizontal gridlines at 25%, 50%, 75% and solid baseline
	for _, frac := range []float64{0.25, 0.50, 0.75} {
		gy := innerY + int(math.Round(float64(innerH)*frac))
		for dx := 0; dx < innerW; dx += 8 {
			c.rect(innerX+dx, gy, min(4, innerW-dx), 1, pal.rule)
		}
	}
	c.rect(innerX, innerY+innerH, innerW, 1, pal.borderStrong)

	// Compute sample positions first so area fill renders cleanly behind bars and trend line
	nSamples := len(m.Samples)
	slotW := float64(innerW) / float64(nSamples)
	gap := 6
	if slotW <= 12 {
		gap = 2
	}
	if slotW <= 5 {
		gap = 1
	}
	barW := min(32, max(2, int(math.Floor(slotW))-gap))
	if slotW < 3 {
		barW = max(1, int(math.Floor(slotW)))
	}

	type barSpec struct {
		bx, by, bw, bh int
		px, py         float64
	}
	bars := make([]barSpec, 0, nSamples)
	for i, s := range m.Samples {
		if s.Value <= 0 || peak <= 0 {
			continue
		}
		cx := float64(innerX) + (float64(i)+0.5)*slotW
		bx := int(math.Round(cx - float64(barW)/2.0))
		bx = max(innerX, min(innerX+innerW-barW, bx))
		bh := max(4, int(math.Round(float64(innerH-4)*s.Value/peak)))
		by := innerY + innerH - bh
		bars = append(bars, barSpec{
			bx: bx, by: by, bw: barW, bh: bh,
			px: float64(bx) + float64(barW)/2.0,
			py: float64(by),
		})
	}

	// Translucent vertical-gradient area fill under the sample curve
	baseLineY := float64(innerY + innerH)
	topAlpha, botAlpha := 0.16, 0.02
	if pal.dark {
		topAlpha, botAlpha = 0.24, 0.03
	}
	for i := 1; i < len(bars); i++ {
		c.fillAreaSegment(bars[i-1].px, bars[i-1].py, bars[i].px, bars[i].py, baseLineY, barCol, topAlpha, botAlpha)
	}

	// Bounded-width solid bars evenly distributed across the plot
	for _, b := range bars {
		c.roundRect(b.bx, b.by, b.bw, b.bh, min(3, b.bw/2), barCol)
	}

	// Crisp connecting trend line across sample tops
	for i := 1; i < len(bars); i++ {
		c.lineSegment(bars[i-1].px, bars[i-1].py, bars[i].px, bars[i].py, 1.6, barCol, 0.55)
	}
	if len(bars) >= 2 && slotW > 36 {
		for _, b := range bars {
			c.circle(b.px, b.py, 3.2, pal.surface)
			c.circle(b.px, b.py, 2.2, barCol)
		}
	}
}

func reportReason(m model.MetricView) string {
	s := m.Reason
	switch {
	case strings.Contains(s, "TCP dials through the node failed"):
		count, _, _ := strings.Cut(s, " ")
		detail := " 次经节点 TCP 连接失败"
		if strings.Contains(s, "failed to create session: EOF") {
			detail += "，建立会话时连接关闭"
		}
		return count + detail
	case strings.Contains(s, "failed to create session: EOF"):
		return "建立节点会话时连接关闭"
	case strings.Contains(s, "context deadline exceeded") || strings.Contains(s, "timed out"):
		return "请求超时"
	case strings.Contains(s, "target answered HTTP 403"):
		return "测速目标拒绝请求（HTTP 403）"
	case strings.Contains(s, "remote: invalid target addr"):
		return "远端拒绝目标地址"
	default:
		return s
	}
}
