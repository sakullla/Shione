package report

import (
	"fmt"
	"slices"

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
	maxBlockTotal := fixed
	for _, block := range blocks {
		bw := 0
		for _, col := range block {
			bw += col.width
		}
		maxBlockTotal = max(maxBlockTotal, fixed+bw)
	}
	low, high := maxBlockTotal, max(targetWidth, maxBlockTotal)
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
	// Distribute spare width gently across columns while capping per-column
	// stretch on wide unlock panels so compact service pills stay balanced.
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

func (l matrixLayout) backendName(v model.ReportView, id string) string {
	return reportBackendName(v, id, l.backends, l.lang)
}
