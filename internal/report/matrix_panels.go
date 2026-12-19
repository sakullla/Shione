package report

import (
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/tideecho/tideecho/internal/model"
)

// Split at metric boundaries, never between a speed value, its peak and its
// trace. Keep one PNG, one page number and one set of page-wide KPIs.
func (l matrixLayout) panels() []matrixLayout {
	const targetWidth = 1320
	if l.width <= 1480 || len(l.cols) < 2 {
		return []matrixLayout{l}
	}
	fixed := l.width
	for _, col := range l.cols {
		fixed -= col.width
	}

	// Put each backend's measurements together. A metric index still points
	// into the original row even when the input interleaves backends.
	cols := slices.Clone(l.cols)
	rank := make(map[string]int)
	for i, id := range l.backends {
		rank[id] = i + 1
	}
	slices.SortStableFunc(cols, func(a, b matrixColumn) int { return rank[a.backendID] - rank[b.backendID] })
	// Prefer a whole backend per section if all its columns can fit.
	backendWidths := make(map[string]int)
	for _, col := range cols {
		backendWidths[col.backendID] += col.width
	}
	var blocks [][]matrixColumn
	for i := 0; i < len(cols); {
		j := i + 1
		whole := fixed+backendWidths[cols[i].backendID] <= targetWidth
		for j < len(cols) && cols[j].backendID == cols[i].backendID && (whole || cols[j].metricIdx == cols[i].metricIdx) {
			j++
		}
		blocks = append(blocks, cols[i:j])
		i = j
	}

	// Balance the sections, avoiding a last panel with a lone stretched
	// column. Minimize the widest section for the required panel count.
	partition := func(limit int) []matrixLayout {
		var groups []matrixLayout
		for _, block := range blocks {
			bw := 0
			for _, col := range block {
				bw += col.width
			}
			if len(groups) == 0 || groups[len(groups)-1].width+bw > limit {
				part := l
				part.cols, part.columns = nil, nil
				part.width, part.hasSeriesCol = fixed, false
				groups = append(groups, part)
			}
			p := &groups[len(groups)-1]
			p.width += bw
			p.cols = append(p.cols, block...)
			for _, col := range block {
				p.hasSeriesCol = p.hasSeriesCol || col.kind == colKindSpeedSeries
			}
		}
		return groups
	}
	low, high := fixed, targetWidth
	num := len(partition(high))
	for low < high {
		mid := (low + high) / 2
		if len(partition(mid)) > num {
			low = mid + 1
		} else {
			high = mid
		}
	}
	groups := partition(high)
	width := 780
	for _, g := range groups {
		width = max(width, g.width)
	}
	for i := range groups {
		g := &groups[i]
		extra := width - g.width
		for j := range g.cols {
			add := extra / (len(g.cols) - j)
			extra -= add
			g.cols[j].width += add
			g.columns = append(g.columns, g.cols[j].width)
		}
		g.width = width
	}
	return groups
}

func preparePanels(face *fontFace, v model.ReportView, pureUnlock bool, opts Options) preparedMatrix {
	layouts := sizeMatrix(face, v, opts).panels()
	first := layouts[0].prepare(face, v, pureUnlock, opts)
	for _, l := range layouts[1:] {
		first.more = append(first.more, l.prepare(face, v, pureUnlock, opts))
	}
	for i, n := range v.Nodes {
		for _, m := range n.Metrics {
			if m.Status != model.StatusTimeout && m.Status != model.StatusFailed {
				continue
			}
			prefix := fmt.Sprintf("#%d ", v.Page.Index*v.Page.Size+i+1)
			if len(first.layout.backends) > 1 {
				prefix += "[" + first.layout.backendName(v, m.BackendID) + "] "
			}
			first.issues.add(m, prefix, first.layout.lang, first.layout.maskIP)
		}
	}
	return first
}

// One set of keys per logical page, placed under the table. Values are
// inclusive lower bounds, exactly as used by SpeedBucket and LatencyBucket.
func drawScaleLegend(c sheetCanvas, v model.ReportView, sheetWidth, y int, lang, unit string) int {
	if len(v.Nodes) == 0 {
		return y
	}
	latencies := 0
	speed := false
	for _, n := range v.Nodes {
		for _, m := range n.Metrics {
			if m.Status != model.StatusSuccess || !m.HasValue || !validMeasurementValue(m.Value) {
				continue
			}
			if m.Unit == model.UnitMillisecond {
				latencies++
			}
			speed = speed || isBandwidthMetric(m)
		}
	}
	// A single standalone latency value already carries its unit and does
	// not need a seven-key comparison scale underneath an otherwise short card.
	latency := latencies > 0 && (len(v.Nodes) > 1 || speed || latencies > 1)
	if !latency && !speed {
		return y
	}
	g := c.pal.grading
	x := matrixMargin
	width := sheetWidth - 2*matrixMargin
	draw := func(title string, bounds []string, cells []heatCell) {
		rowW := int(math.Ceil(c.face.measureW(title, 11, weightSemiBold))) + 12
		for _, b := range bounds {
			rowW += int(math.Ceil(c.face.measureW(b, 11, weightMedium))) + 18
		}
		if x > matrixMargin && x+rowW > matrixMargin+width {
			y += 22
			x = matrixMargin
		}
		c.textMidW(x, y, 18, 11, weightSemiBold, title, c.pal.inkSecondary)
		x += int(math.Ceil(c.face.measureW(title, 11, weightSemiBold))) + 12
		for i, b := range bounds {
			bw := int(math.Ceil(c.face.measureW(b, 11, weightMedium))) + 18
			if x+bw > matrixMargin+width {
				y += 22
				x = matrixMargin
			}
			c.roundRect(x, y+6, 9, 6, 2, cells[i].bar)
			c.textMidW(x+12, y, 18, 11, weightMedium, b, c.pal.muted)
			x += bw
		}
		x += 6
	}
	if latency {
		label := "延迟 ms ↓"
		if isEnglish(lang) {
			label = "Latency ms ↓"
		}
		bounds := []string{"<" + strconv.Itoa(g.latencyThresholds[0])}
		for _, v := range g.latencyThresholds {
			bounds = append(bounds, "≥"+strconv.Itoa(v))
		}
		draw(label, bounds, g.latencyCells)
	}
	if speed {
		_, unitLabel := formatSpeedParts(0, unit)
		label := "速度 " + unitLabel + " ↑"
		if isEnglish(lang) {
			label = "Speed " + unitLabel + " ↑"
		}
		format := func(v float64) string {
			return strconv.FormatFloat(speedDisplayValue(v, unit), 'g', -1, 64)
		}
		bounds := []string{"<" + format(g.speedThresholds[0])}
		for _, v := range g.speedThresholds {
			bounds = append(bounds, "≥"+format(v))
		}
		draw(label, bounds, g.speedCells)
	}
	return y + 24
}

func (l matrixLayout) backendName(v model.ReportView, id string) string {
	return reportBackendName(v, id, l.backends, l.lang)
}
