package report

import (
	"fmt"
	"github.com/tideecho/tideecho/internal/regionflags"
	"image"
	"image/color"
	"slices"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
)

var (
	navy = color.RGBA{62, 71, 98, 255}
	pale = color.RGBA{240, 242, 248, 255}
	sea  = color.RGBA{6, 182, 212, 255}
)

type matrixLayout struct {
	width, name, entry int
	columns            []int
	backends           []string
}

func matrixValue(m model.MetricView) string {
	if m.ItemID == "topology.exit_ip" && m.HasText {
		return strings.Replace(strings.Replace(strings.TrimPrefix(m.Text, "ExitIP: "), " Location: 未知", " · 地区未知", 1), " Location: ", " · ", 1)
	}
	if m.Summary != "" {
		return m.Summary
	}
	if strings.HasPrefix(m.ItemID, "service.") && m.HasText {
		return m.Text
	}
	if m.Status != model.StatusSuccess {
		return StatusLabel(m.Status)
	}
	if m.DisplayValue != "" {
		return m.DisplayValue
	}
	return StatusLabel(m.Status)
}
func matrixTint(m model.MetricView) color.RGBA {
	switch m.Status {
	case model.StatusTimeout, model.StatusFailed:
		return color.RGBA{254, 226, 226, 255}
	case model.StatusRestricted:
		return color.RGBA{255, 237, 213, 255}
	case model.StatusUnknown:
		return color.RGBA{224, 242, 254, 255}
	case model.StatusSuccess:
		if m.Unit == model.UnitMillisecond && m.HasValue {
			switch {
			case m.Value < 200:
				return color.RGBA{220, 252, 231, 255}
			case m.Value < 500:
				return color.RGBA{254, 249, 195, 255}
			default:
				return color.RGBA{254, 215, 170, 255}
			}
		}
		if m.ItemID == "latency.loss" && m.Value > 0 {
			return color.RGBA{254, 243, 199, 255}
		}
		if m.ItemID == "network.ip_risk" {
			return color.RGBA{237, 233, 254, 255}
		}
		return color.RGBA{209, 250, 229, 255}
	default:
		return pale
	}
}

// matrixInk keeps failed cells readable in red and everything else in ink.
func matrixInk(m model.MetricView) color.RGBA {
	switch m.Status {
	case model.StatusTimeout, model.StatusFailed:
		return color.RGBA{185, 28, 28, 255}
	case model.StatusRestricted:
		return color.RGBA{194, 65, 12, 255}
	}
	return sheetInk
}

func rateColor(pct float64) color.RGBA {
	switch {
	case pct >= 80:
		return successColor
	case pct >= 50:
		return warningColor
	default:
		return failureColor
	}
}
func hasEntryMetric(n model.NodeView) bool {
	for _, m := range n.Metrics {
		if m.ItemID == "topology.node_entry" {
			return true
		}
	}
	return false
}
func sizeMatrix(face *fontFace, v model.ReportView) matrixLayout {
	l := matrixLayout{name: 178}
	for _, n := range v.Nodes {
		if n.Entrance != "" && !hasEntryMetric(n) {
			l.entry = max(l.entry, min(335, int(face.measure(n.Entrance, 15))+18))
		}
		l.name = max(l.name, min(400, int(face.measure(printableName(n.Name), 17))+24))
		for i, m := range n.Metrics {
			if len(l.columns) <= i {
				l.columns = append(l.columns, max(96, min(240, int(face.measure(m.Label, 16))+24)))
				if m.BackendID != "" && !slices.Contains(l.backends, m.BackendID) {
					l.backends = append(l.backends, m.BackendID)
				}
			}
			if m.ItemID == "topology.node_entry" {
				l.columns[i] = max(205, l.columns[i])
			}
			l.columns[i] = max(l.columns[i], min(280, int(face.measure(matrixValue(m), 16))+22))
		}
	}
	l.width = 40 + 50 + l.name + 92 + l.entry
	for _, w := range l.columns {
		l.width += w
	}
	if l.width < 690 {
		l.name += 690 - l.width
		l.width = 690
	}
	return l
}
func (l matrixLayout) draw(img *image.RGBA, face *fontFace, v model.ReportView) int {
	c := sheetCanvas{img, face}
	const left = 20
	if img != nil {
		c.rect(0, 0, l.width, img.Bounds().Dy(), canvasColor)
	}
	c.header(l.width, 92)
	c.brand(l.width-136, 20)
	c.text(left, 8, 28, v.Title, canvasColor)
	pw := c.pill(left, 54, 14, TaskStateLabel(v.State), stateTone(v.State), canvasColor)
	meta := fmt.Sprintf("%d 个节点   ·   第 %d/%d 页", v.Page.Total, v.Page.Index+1, max(1, v.Page.TotalPages))
	if len(l.backends) > 0 {
		names := make([]string, 0, len(l.backends))
		for _, id := range l.backends {
			names = append(names, v.BackendNames[id])
		}
		meta += "   ·   " + strings.Join(names, "、")
	}
	c.text(left+pw+12, 55, 15, fit(face, meta, 15, l.width-60-pw-150), headerMuted)
	y := 106
	headerH := 34
	if len(l.backends) > 1 {
		headerH = 54
	}
	c.roundRect(left, y, l.width-2*left, headerH, 8, pale)
	c.text(left+6, y+4, 16, "序号", navy)
	c.text(left+57, y+4, 16, "节点名称", navy)
	protoX := left + 50 + l.name
	c.text(protoX+5, y+4, 16, "协议", navy)
	if l.entry > 0 {
		c.text(protoX+98, y+4, 16, "入口地区 / ASN / CIDR", navy)
	}
	x := protoX + 92 + l.entry
	success := make([]int, len(l.columns))
	if len(v.Nodes) > 0 {
		for i, m := range v.Nodes[0].Metrics {
			label := m.Label
			if m.ItemID == "topology.node_entry" {
				label = "入口地区 / ASN / CIDR"
			}
			c.text(x+8, y+4, 16, fit(face, label, 16, l.columns[i]-16), navy)
			if len(l.backends) > 1 {
				c.text(x+8, y+28, 13, fit(face, v.BackendNames[m.BackendID], 13, l.columns[i]-16), mutedColor)
			}
			x += l.columns[i]
		}
	}
	y += headerH
	for r, n := range v.Nodes {
		row := canvasColor
		if r%2 == 1 {
			row = color.RGBA{250, 251, 254, 255}
		}
		names := wrapText(face, printableName(n.Name), 17, l.name-16)
		entries := []string{}
		if l.entry > 0 {
			entries = wrapText(face, n.Entrance, 15, l.entry-16)
		}
		h := max(32, max(len(names), len(entries))*24+6)
		cells := make([][]string, len(n.Metrics))
		for i, m := range n.Metrics {
			cells[i] = wrapText(face, matrixValue(m), 16, l.columns[i]-16)
			h = max(h, len(cells[i])*23+6)
		}
		c.rect(left, y, l.width-2*left, h-1, row)
		c.text(left+6, y+4, 16, fmt.Sprintf("%02d", v.Page.Index*v.Page.Size+r+1), mutedColor)
		for i, line := range names {
			c.text(left+57, y+3+i*24, 17, line, sheetInk)
		}
		proto := n.Protocol
		if proto == "" {
			proto = "—"
		}
		c.text(protoX+5, y+4, 15, fit(face, proto, 15, 82), mutedColor)
		for i, line := range entries {
			c.text(protoX+98, y+4+i*24, 15, line, sheetInk)
		}
		x = protoX + 92 + l.entry
		for i, m := range n.Metrics {
			w := l.columns[i]
			c.roundRect(x+2, y+2, w-4, h-4, 6, matrixTint(m))
			for j, line := range cells[i] {
				c.text(x+8, y+4+j*23, 16, line, matrixInk(m))
			}
			if m.Status == model.StatusSuccess {
				success[i]++
			}
			x += w
		}
		y += h
	}
	c.roundRect(left, y+4, l.width-2*left, 34, 8, pale)
	y += 4
	footer := "本页成功率"
	if v.Title == "汐音 · 服务解锁测试" {
		footer = "本页解锁率"
	}
	c.text(left+8, y+5, 16, footer, navy)
	x = protoX + 92 + l.entry
	for i, w := range l.columns {
		if len(v.Nodes) > 0 && (footer != "本页解锁率" || strings.HasPrefix(v.Nodes[0].Metrics[i].ItemID, "service.")) {
			pct := 100 * float64(success[i]) / float64(len(v.Nodes))
			c.text(x+8, y+5, 16, fmt.Sprintf("%.1f%%", pct), rateColor(pct))
		}
		x += w
	}
	y += 45
	if v.Failure != nil {
		for _, line := range wrapText(face, failureText(v.Failure), 15, l.width-2*left) {
			c.text(left, y, 15, line, failureColor)
			y += 22
		}
	}
	c.text(l.width-214, y, 14, v.GeneratedAt.Format("2006-01-02 15:04 MST"), mutedColor)
	return y + 34
}

func printableName(s string) string {
	return strings.TrimSpace(s)
}
func fit(face *fontFace, s string, size, width int) string {
	if face.measure(s, size) <= float64(width) {
		return s
	}
	room := float64(width) - face.measure("…", size)
	used := 0.0
	for i := 0; i < len(s); {
		token, _, _, _ := regionflags.Next(s[i:])
		used += face.measure(token, size)
		if used > room {
			return s[:i] + "…"
		}
		i += len(token)
	}
	return s
}
func metricColor(s model.MeasurementStatus) color.RGBA {
	switch s {
	case model.StatusSuccess:
		return successColor
	case model.StatusFailed, model.StatusTimeout:
		return failureColor
	case model.StatusPartial, model.StatusRestricted:
		return warningColor
	default:
		return mutedColor
	}
}
