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
	sheetPaper = color.RGBA{245, 246, 251, 255}
	sheetInk   = color.RGBA{19, 26, 46, 255}
	sheetTeal  = color.RGBA{8, 145, 178, 255}
	sheetBlue  = color.RGBA{124, 58, 237, 255}
)

type sheetCanvas struct {
	img  *image.RGBA
	face *fontFace
}

func (c sheetCanvas) rect(x, y, w, h int, col color.RGBA) {
	if c.img != nil && w > 0 && h > 0 {
		draw.Draw(c.img, image.Rect(x, y, x+w, y+h), image.NewUniform(col), image.Point{}, draw.Src)
	}
}
func (c sheetCanvas) text(x, y, size int, s string, col color.RGBA) {
	if c.img == nil {
		return
	}
	c.face.drawText(c.img, float64(x), float64(y), s, size, col)
	c.face.drawText(c.img, float64(x+1), float64(y), s, size, col)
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
	if img != nil {
		c.rect(0, 0, pageWidth, img.Bounds().Dy(), sheetPaper)
	}
	n := v.Nodes[0]
	c.header(pageWidth, 144)
	c.text(x, 14, 17, v.Title, lavender)
	c.text(x, 44, 40, fit(face, printableName(n.Name), 40, w-200), canvasColor)
	site := ""
	if len(n.Metrics) > 0 {
		site = v.BackendNames[n.Metrics[0].BackendID]
	}
	px := x + c.pill(x, 102, 15, TaskStateLabel(v.State), stateTone(v.State), canvasColor) + 14
	c.text(px, 104, 16, fit(face, strings.TrimSpace(site+"   ·   "+n.Protocol), 16, w-260-(px-x)), headerMuted)
	if img != nil {
		draw.Draw(img, image.Rect(pageWidth-148, 13, pageWidth-36, 125), reportPortrait(), image.Point{}, draw.Over)
	}
	y := 164
	if n.Entrance != "" && !hasEntryMetric(n) {
		for _, line := range wrapText(face, "节点入口候选   "+n.Entrance, 17, w) {
			c.text(x, y, 17, line, mutedColor)
			y += 26
		}
		y += 8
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
	for _, m := range other {
		if m.ItemID == "latency.tcp" && m.FailureOwner == model.OwnerNode && m.Status == model.StatusFailed {
			c.roundRect(x, y, w, 58, 12, color.RGBA{254, 236, 235, 255})
			c.roundRect(x, y, 6, 58, 3, failureColor)
			c.text(x+22, y+12, 22, fit(face, reportReason(m), 22, w-40), failureColor)
			y += 74
			break
		}
	}
	if len(speed) > 0 {
		panels := min(2, len(speed))
		pw := (w - (panels-1)*16) / panels
		ph := 108
		for _, m := range speed {
			if m.Status == model.StatusSuccess && m.HasValue {
				ph = 198
			}
		}
		for i, m := range speed {
			panelX := x + (i%panels)*(pw+16)
			c.speedPanel(panelX, y, pw, ph, m)
			if i%panels == panels-1 || i == len(speed)-1 {
				y += ph + 16
			}
		}
	}
	type metricRow struct {
		label string
		lines []string
		tone  color.RGBA
		h     int
	}
	var rows []metricRow
	cardH := 0
	for _, m := range other {
		if m.ItemID == "node.kernel" {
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
				val = ip + "   ·   " + loc
				if loc == "未知" {
					val = ip + "   ·   地区未知"
				}
			}
		}
		if m.ItemID == "connectivity.http" && m.HasValue && m.Text != "" {
			val += "   ·   " + m.Text
		}
		tone := sheetInk
		if m.Status != model.StatusSuccess {
			tone = metricColor(m.Status)
		} else if m.Unit == model.UnitMillisecond && m.HasValue {
			tone = latencyColor(m.Value)
		}
		if m.ItemID == "latency.loss" && m.HasValue && m.Value >= 100 {
			tone = failureColor
		}
		lines := wrapText(face, val, 22, w-290)
		h := max(56, len(lines)*34+20)
		rows = append(rows, metricRow{m.Label, lines, tone, h})
		cardH += h
	}
	if len(rows) > 0 {
		c.roundRect(x, y, w, cardH+12, 14, canvasColor)
		y += 6
		for i, r := range rows {
			dot := r.tone
			if dot == sheetInk {
				dot = successColor
			}
			c.roundRect(x+22, y+r.h/2-5, 10, 10, 5, dot)
			c.text(x+44, y+15, 19, fit(face, r.label, 19, 210), mutedColor)
			for j, line := range r.lines {
				c.text(x+262, y+10+j*34, 22, line, r.tone)
			}
			if i < len(rows)-1 {
				c.rect(x+22, y+r.h-1, w-44, 1, ruleColor)
			}
			y += r.h
		}
		y += 6 + 14
	}
	// Keep unfamiliar failure messages available in the image. Known wire errors
	// have short Chinese descriptions; the result JSON always retains the original.
	for _, m := range n.Metrics {
		if m.Status == model.StatusSuccess || m.Reason == "" {
			continue
		}
		if m.ItemID == "latency.tcp" && m.FailureOwner == model.OwnerNode && m.Status == model.StatusFailed {
			continue
		}
		for _, line := range wrapText(face, m.Label+"  ·  "+reportReason(m), 17, w-32) {
			c.text(x+12, y+5, 17, line, mutedColor)
			y += 28
		}
	}
	if v.Failure != nil {
		for _, s := range wrapText(face, failureText(v.Failure), 17, w) {
			c.text(x, y+4, 17, s, failureColor)
			y += 28
		}
	}
	y += 12
	for _, m := range other {
		if m.ItemID == "node.kernel" {
			c.text(x, y, 15, fit(face, m.Label+"   "+m.DisplayValue, 15, w), mutedColor)
			y += 25
		}
	}
	c.rect(x, y, w, 1, ruleColor)
	c.text(pageWidth-275, y+10, 15, v.GeneratedAt.Format("2006-01-02 15:04:05 MST"), mutedColor)
	return y + 46
}

func latencyColor(ms float64) color.RGBA {
	switch {
	case ms < 200:
		return successColor
	case ms < 500:
		return warningColor
	default:
		return color.RGBA{0xea, 0x58, 0x0c, 0xff}
	}
}

func (c sheetCanvas) speedPanel(x, y, w, h int, m model.MetricView) {
	tone, tint := sheetTeal, color.RGBA{207, 250, 254, 255}
	if m.ItemID == "bandwidth.upload" {
		tone, tint = sheetBlue, color.RGBA{237, 233, 254, 255}
	}
	c.roundRect(x, y, w, h, 14, canvasColor)
	c.roundRect(x+20, y+14, 10, 10, 5, tone)
	c.text(x+38, y+8, 19, "平均"+m.Label, mutedColor)
	if m.Status != model.StatusSuccess || !m.HasValue {
		c.text(x+20, y+51, 32, StatusLabel(m.Status), metricColor(m.Status))
		return
	}
	number := fmt.Sprintf("%.2f", m.Value)
	c.text(x+19, y+37, 44, number, tone)
	c.text(x+30+int(c.face.measure(number, 44)), y+65, 18, string(m.Unit), mutedColor)
	if len(m.Samples) == 0 {
		c.text(x+20, y+130, 18, "未记录分段采样", mutedColor)
		return
	}
	end := m.Samples[len(m.Samples)-1].Offset
	peak := 0.0
	for _, s := range m.Samples {
		peak = math.Max(peak, s.Value)
	}
	plotX, plotY, plotW := x+20, y+104, w-40
	c.rect(plotX, plotY+38, plotW, 1, ruleColor)
	left := 0
	for i, s := range m.Samples {
		right := (i + 1) * plotW / len(m.Samples)
		if end > 0 {
			right = int(float64(s.Offset) / float64(end) * float64(plotW))
		}
		right = max(left, min(plotW, right))
		if s.Value > 0 && peak > 0 {
			height := max(3, int(38*s.Value/peak))
			colW := max(1, right-left-2)
			c.rect(plotX+left, plotY+38-height, colW, height, tone)
			bar := sea
			if m.ItemID == "bandwidth.upload" {
				bar = tone
			}
			c.rect(plotX+left, plotY+38-height, colW, 3, bar)
			c.rect(plotX+left, plotY+38-height+3, colW, max(0, height/4-3), tint)
		}
		left = right
	}
	c.text(x+20, y+153, 16, fmt.Sprintf("峰值 %.2f Mbps   ·   %d 段采样", peak, len(m.Samples)), tone)
	c.text(x+w-116, y+153, 16, fmt.Sprintf("%.2f 秒", end.Seconds()), mutedColor)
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
