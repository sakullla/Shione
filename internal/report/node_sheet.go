package report

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
)

var (
	sheetPaper = color.RGBA{0xf2, 0xf4, 0xf8, 0xff}
	sheetInk   = color.RGBA{0x0f, 0x17, 0x2a, 0xff}
	sheetTeal  = color.RGBA{0x08, 0x91, 0xb2, 0xff}
	sheetBlue  = color.RGBA{0x7c, 0x3a, 0xed, 0xff}
)

type sheetCanvas struct {
	img  *image.RGBA
	face *fontFace
}

func (c sheetCanvas) rect(x, y, w, h int, col color.RGBA) {
	if c.img == nil || w <= 0 || h <= 0 {
		return
	}
	b := c.img.Bounds()
	if y+h <= b.Min.Y || y >= b.Max.Y {
		return
	}
	draw.Draw(c.img, image.Rect(x, y, x+w, y+h), image.NewUniform(col), image.Point{}, draw.Src)
}

func (c sheetCanvas) text(x, y, size int, s string, col color.RGBA) {
	c.textW(x, y, size, weightRegular, s, col)
}

func (c sheetCanvas) textW(x, y, size, weight int, s string, col color.RGBA) {
	if c.img == nil || s == "" {
		return
	}
	c.face.drawTextW(c.img, float64(x), float64(y), s, size, weight, col)
}

func (c sheetCanvas) textMidW(x, boxY, boxH, size, weight int, s string, col color.RGBA) {
	if c.img == nil || s == "" {
		return
	}
	top := c.face.centerTop(boxY, boxH, size)
	c.face.drawTextW(c.img, float64(x), top, s, size, weight, col)
}

func (c sheetCanvas) textRightMidW(rightX, boxY, boxH, size, weight int, s string, col color.RGBA) {
	if c.img == nil || s == "" {
		return
	}
	tw := c.face.measureW(s, size, weight)
	top := c.face.centerTop(boxY, boxH, size)
	c.face.drawTextW(c.img, float64(rightX)-tw, top, s, size, weight, col)
}

func (c sheetCanvas) textCenterMidW(x, w, boxY, boxH, size, weight int, s string, col color.RGBA) {
	if c.img == nil || s == "" {
		return
	}
	tw := c.face.measureW(s, size, weight)
	top := c.face.centerTop(boxY, boxH, size)
	c.face.drawTextW(c.img, float64(x)+(float64(w)-tw)/2.0, top, s, size, weight, col)
}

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

func drawNodeSheet(img *image.RGBA, face *fontFace, v model.ReportView) int {
	c := sheetCanvas{img, face}
	const x = 36
	const w = pageWidth - 2*x
	n := v.Nodes[0]

	// 1. Signature Ambient Night Header
	const headerH = 144
	c.header(pageWidth, headerH)
	c.textW(x, 16, 13, weightSemiBold, v.Title, lavender)
	c.textW(x, 38, 34, weightBold, fitW(face, printableName(n.Name), 34, weightBold, w-146), canvasColor)

	site := ""
	if len(n.Metrics) > 0 {
		site = v.BackendNames[n.Metrics[0].BackendID]
	}
	pc := statePillColors(v.State)
	metaY := 94
	pw := c.pill(x, metaY, 28, 13, TaskStateLabel(v.State), pc.bg, pc.border, pc.fg, pc.dot)
	curX := x + pw + 12
	if n.Protocol != "" {
		protoW := c.tag(curX, metaY+1, 26, 12, strings.ToUpper(n.Protocol),
			color.RGBA{0xff, 0xff, 0xff, 0x1c}, color.RGBA{0xff, 0xff, 0xff, 0x38}, headerMuted)
		curX += protoW + 12
	}
	if site != "" {
		c.textMidW(curX, metaY, 28, 14, weightMedium, fitW(face, site, 14, weightMedium, pageWidth-160-curX), headerMuted)
	}
	if img != nil {
		p := reportPortrait()
		pwImg, phImg := p.Bounds().Dx(), p.Bounds().Dy()
		draw.Draw(img, image.Rect(pageWidth-x-pwImg, (headerH-3-phImg)/2, pageWidth-x, (headerH-3-phImg)/2+phImg), p, image.Point{}, draw.Over)
	}

	y := headerH + 22

	// 2. Optional Entry Route Strip
	if n.Entrance != "" && !hasEntryMetric(n) {
		tagW := int(math.Ceil(face.measureW("入口候选", 12, weightMedium))) + 16
		entryX := x + 14 + tagW + 12
		entryLines := wrapTextW(face, n.Entrance, 14, weightMedium, x+w-20-entryX)
		stripH := max(44, len(entryLines)*22+20)
		c.card(x, y, w, stripH, 12)
		c.tag(x+14, y+(stripH-24)/2, 24, 12, "入口候选",
			color.RGBA{0xee, 0xf2, 0xff, 0xff}, color.RGBA{0xc7, 0xd2, 0xfe, 0xff}, color.RGBA{0x43, 0x38, 0xca, 0xff})
		if len(entryLines) == 1 {
			c.textMidW(entryX, y, stripH, 14, weightMedium, entryLines[0], inkSecondary)
		} else {
			startY := y + (stripH-len(entryLines)*22)/2
			for i, line := range entryLines {
				c.textMidW(entryX, startY+i*22, 22, 14, weightMedium, line, inkSecondary)
			}
		}
		y += stripH + 16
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
			lines := wrapTextW(face, reason, 16, weightSemiBold, w-62)
			bh := max(54, len(lines)*24+24)
			c.roundRectBorder(x, y, w, bh, 12, color.RGBA{0xfe, 0xf2, 0xf2, 0xff}, color.RGBA{0xfe, 0xca, 0xca, 0xff})
			c.roundRect(x+12, y+12, 4, bh-24, 2, failureColor)
			c.circle(float64(x+28), float64(y)+float64(bh)/2.0, 4.5, failureColor)
			if len(lines) == 1 {
				c.textMidW(x+42, y, bh, 16, weightSemiBold, lines[0], color.RGBA{0xb9, 0x1c, 0x1c, 0xff})
			} else {
				startY := y + (bh-len(lines)*24)/2
				for i, line := range lines {
					c.textMidW(x+42, startY+i*24, 24, 16, weightSemiBold, line, color.RGBA{0xb9, 0x1c, 0x1c, 0xff})
				}
			}
			y += bh + 16
			banneredTCP = true
			break
		}
	}

	// 4. Speed Test Panels
	if len(speed) > 0 {
		panels := min(2, len(speed))
		const gap = 16
		pw := (w - (panels-1)*gap) / panels
		ph := 116
		for _, m := range speed {
			if m.Status == model.StatusSuccess && m.HasValue {
				ph = 204
			}
		}
		for i, m := range speed {
			panelX := x + (i%panels)*(pw+gap)
			c.speedPanel(panelX, y, pw, ph, m)
			if i%panels == panels-1 || i == len(speed)-1 {
				y += ph + 18
			}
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
	for _, m := range other {
		if m.ItemID == "node.kernel" {
			kernelText = m.Label + "  " + m.DisplayValue
			continue
		}
		val := m.DisplayValue
		if m.Status != model.StatusSuccess || val == "" {
			val = StatusLabel(m.Status)
		}
		if strings.HasPrefix(m.ItemID, "service.") && m.HasText {
			val = m.Text
		}
		if m.ItemID == "topology.exit_ip" && m.HasText {
			if ip, loc, ok := strings.Cut(strings.TrimPrefix(m.Text, "ExitIP: "), " Location: "); ok {
				val = ip + "  ·  " + loc
				if loc == "未知" {
					val = ip + "  ·  地区未知"
				}
			}
		}
		if m.ItemID == "connectivity.http" && m.HasValue && m.Text != "" {
			val += "  ·  " + m.Text
		}
		tone := sheetInk
		if m.Status != model.StatusSuccess {
			tone = metricColor(m.Status)
		} else if m.Unit == model.UnitMillisecond && m.HasValue {
			tone = latencyColor(m.Value)
		} else if m.ItemID == "latency.loss" && m.HasValue {
			if m.Value >= 100 {
				tone = failureColor
			} else if m.Value > 0 {
				tone = warningColor
			} else {
				tone = successColor
			}
		}
		lines := wrapTextW(face, val, 16, weightSemiBold, w-290)
		rh := max(52, len(lines)*24+24)
		rows = append(rows, metricRow{m.Label, lines, m.Status, m, tone, rh})
		bodyH += rh
	}
	if len(rows) > 0 {
		const headH = 38
		cardH := headH + bodyH
		c.card(x, y, w, cardH, 14)
		// Subtle card header strip
		c.roundRect(x+1, y+1, w-2, headH, 13, tableHeadBg)
		c.rect(x+1, y+headH-10, w-2, 10, tableHeadBg)
		c.rect(x+1, y+headH, w-2, 1, ruleColor)
		c.textMidW(x+22, y, headH, 13, weightSemiBold, "检测项目", mutedColor)
		c.textRightMidW(x+w-24, y, headH, 13, weightSemiBold, "观测结果", mutedColor)

		ry := y + headH
		for i, r := range rows {
			if i%2 == 1 {
				c.rect(x+1, ry, w-2, r.h-1, rowStripeBg)
			}
			dot := r.tone
			if dot == sheetInk {
				dot = successColor
			}
			c.circle(float64(x+26), float64(ry)+float64(r.h)/2.0, 4.0, dot)
			c.textMidW(x+42, ry, r.h, 15, weightMedium, fitW(face, r.label, 15, weightMedium, 210), inkSecondary)

			if len(r.lines) == 1 && (r.status != model.StatusSuccess || r.metric.Unit == model.UnitMillisecond || r.metric.ItemID == "latency.loss" || strings.HasPrefix(r.metric.ItemID, "service.")) {
				bg, brd, fg := metricBadgeColors(r.metric)
				tw := int(math.Ceil(face.measureW(r.lines[0], 15, weightSemiBold)))
				bw := tw + 24
				bh := 30
				bx := x + w - 24 - bw
				by := ry + (r.h-bh)/2
				c.roundRectBorder(bx, by, bw, bh, 8, bg, brd)
				c.textMidW(bx+12, by, bh, 15, weightSemiBold, r.lines[0], fg)
			} else if len(r.lines) == 1 {
				c.textRightMidW(x+w-24, ry, r.h, 16, weightSemiBold, r.lines[0], r.tone)
			} else {
				for j, line := range r.lines {
					c.textW(x+258, ry+12+j*24, 15, weightSemiBold, line, r.tone)
				}
			}
			if i < len(rows)-1 {
				c.rect(x+22, ry+r.h-1, w-44, 1, ruleColor)
			}
			ry += r.h
		}
		y += cardH + 18
	}

	// 6. Consolidated Failure Diagnostics Box (neatly aligned, never floating!)
	var diagLines [][]string
	for _, m := range n.Metrics {
		if m.Status == model.StatusSuccess || m.Reason == "" {
			continue
		}
		if banneredTCP && m.ItemID == "latency.tcp" && m.FailureOwner == model.OwnerNode && m.Status == model.StatusFailed {
			continue
		}
		diagLines = append(diagLines, wrapTextW(face, m.Label+" · "+reportReason(m), 14, weightMedium, w-52))
	}
	if v.Failure != nil {
		diagLines = append(diagLines, wrapTextW(face, failureText(v.Failure), 14, weightSemiBold, w-52))
	}
	if len(diagLines) > 0 {
		dh := 16
		for _, lines := range diagLines {
			dh += len(lines)*22 + 6
		}
		dh += 8
		c.roundRectBorder(x, y, w, dh, 12, color.RGBA{0xfe, 0xf2, 0xf2, 0xff}, color.RGBA{0xfe, 0xca, 0xca, 0xff})
		dy := y + 12
		for idx, lines := range diagLines {
			isTaskFail := v.Failure != nil && idx == len(diagLines)-1
			col := color.RGBA{0x99, 0x1b, 0x1b, 0xff}
			wt := weightMedium
			if isTaskFail {
				col = failureColor
				wt = weightSemiBold
			}
			c.circle(float64(x+20), float64(dy)+11.0, 3.0, failureColor)
			for j, line := range lines {
				c.textMidW(x+32, dy+j*22, 22, 14, wt, line, col)
			}
			dy += len(lines)*22 + 6
		}
		y += dh + 18
	}

	// 7. Clean Unified Footer
	c.rect(x, y, w, 1, cardBorder)
	footerY := y + 10
	leftFoot := "Shione · 汐音测试报告"
	if kernelText != "" {
		leftFoot = kernelText + "   ·   Shione"
	}
	c.textMidW(x, footerY, 24, 13, weightMedium, fitW(face, leftFoot, 13, weightMedium, w-240), subtleMuted)
	c.textRightMidW(x+w, footerY, 24, 13, weightRegular, v.GeneratedAt.Format("2006-01-02 15:04:05 MST"), subtleMuted)
	return footerY + 38
}

func latencyColor(ms float64) color.RGBA {
	switch {
	case ms < 200:
		return successColor
	case ms < 500:
		return warningColor
	default:
		return orangeColor
	}
}

func (c sheetCanvas) speedPanel(x, y, w, h int, m model.MetricView) {
	isUpload := m.ItemID == "bandwidth.upload"
	tone := sheetTeal
	capCol := sea // exact sea color on download cap for visual consistency & tests
	softTop := color.RGBA{0x22, 0xd3, 0xee, 0xff}
	softBot := color.RGBA{0xec, 0xfe, 0xff, 0xff}
	badgeBg := color.RGBA{0xec, 0xfe, 0xff, 0xff}
	badgeBrd := color.RGBA{0xa5, 0xf3, 0xfc, 0xff}
	if isUpload {
		tone = sheetBlue
		capCol = color.RGBA{0x8b, 0x5c, 0xf6, 0xff}
		softTop = color.RGBA{0xa7, 0x8b, 0xfa, 0xff}
		softBot = color.RGBA{0xf5, 0xf3, 0xff, 0xff}
		badgeBg = color.RGBA{0xf5, 0xf3, 0xff, 0xff}
		badgeBrd = color.RGBA{0xdd, 0xd6, 0xfe, 0xff}
	}

	c.card(x, y, w, h, 14)

	// Top accent pill + label
	c.roundRectBorder(x+20, y+16, 26, 26, 8, badgeBg, badgeBrd)
	c.circle(float64(x+33), float64(y+29), 4.5, tone)
	c.textMidW(x+54, y+16, 26, 15, weightSemiBold, "平均"+m.Label, inkSecondary)

	if m.Status != model.StatusSuccess || !m.HasValue {
		c.textW(x+22, y+56, 28, weightBold, StatusLabel(m.Status), metricColor(m.Status))
		return
	}

	// Duration badge on top-right when samples exist
	var endSeconds float64
	if len(m.Samples) > 0 {
		endSeconds = m.Samples[len(m.Samples)-1].Offset.Seconds()
		durLabel := fmt.Sprintf("%.2f s", endSeconds)
		tw := int(math.Ceil(c.face.measureW(durLabel, 12, weightMedium))) + 16
		c.tag(x+w-20-tw, y+17, 24, 12, durLabel, tableHeadBg, cardBorder, mutedColor)
	}

	// Big Bold Speed Readout
	number := fmt.Sprintf("%.2f", m.Value)
	c.textW(x+20, y+46, 38, weightBold, number, tone)
	numW := int(math.Ceil(c.face.measureW(number, 38, weightBold)))
	c.textW(x+28+numW, y+69, 15, weightSemiBold, string(m.Unit), mutedColor)

	if len(m.Samples) == 0 {
		c.textW(x+22, y+132, 14, weightMedium, "未记录分段采样", subtleMuted)
		return
	}

	end := m.Samples[len(m.Samples)-1].Offset
	peak := 0.0
	for _, s := range m.Samples {
		peak = math.Max(peak, s.Value)
	}

	// Clean Gradient Bar Chart (plotY = y+100, plotH = 44)
	plotX, plotY, plotW, plotH := x+20, y+100, w-40, 44
	// Subtle dashed mid-line & solid baseline
	for dx := 0; dx < plotW; dx += 8 {
		c.rect(plotX+dx, plotY+plotH/2, min(4, plotW-dx), 1, ruleColor)
	}
	c.rect(plotX, plotY+plotH, plotW, 1, cardBorder)

	left := 0
	for i, s := range m.Samples {
		right := (i + 1) * plotW / len(m.Samples)
		if end > 0 {
			right = int(float64(s.Offset) / float64(end) * float64(plotW))
		}
		right = max(left, min(plotW, right))
		if s.Value > 0 && peak > 0 {
			bh := max(5, int(float64(plotH-2)*s.Value/peak))
			gap := 3
			if right-left <= 6 {
				gap = 1
			}
			colW := max(2, right-left-gap)
			bx := plotX + left
			by := plotY + plotH - bh
			// Smooth vertical gradient body (no glitchy horizontal stripe!)
			if bh > 3 {
				c.gradRectV(bx, by+3, colW, bh-3, softTop, softBot)
			}
			// Crisp 3px solid colored cap on top of each sample bar
			c.rect(bx, by, colW, min(3, bh), capCol)
		}
		left = right
	}

	// Bottom stat strip
	c.rect(x+20, y+156, w-40, 1, ruleColor)
	c.textMidW(x+20, y+162, 28, 13, weightMedium, "峰值", mutedColor)
	peakLabelX := x + 20 + int(math.Ceil(c.face.measureW("峰值", 13, weightMedium))) + 8
	c.textMidW(peakLabelX, y+162, 28, 14, weightSemiBold, fmt.Sprintf("%.2f Mbps", peak), tone)
	c.textRightMidW(x+w-20, y+162, 28, 13, weightMedium, fmt.Sprintf("%d 段采样", len(m.Samples)), mutedColor)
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
