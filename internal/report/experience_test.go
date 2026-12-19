package report

import (
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

// Interleave backend results as BuildView does, including colliding names and
// a timeout on the final row and backend.
func comparisonView() model.ReportView {
	v := model.ReportView{Title: defaultReportTitleZH, State: model.TaskPartial, Page: model.NewPage(0, 50, 4),
		BackendNames: map[string]string{"a": "上海", "b": "上海", "c": "Tokyo • International"}}
	for i := 0; i < 4; i++ {
		n := model.NodeView{Name: "🇭🇰 香港 · Premium", NodeID: fmt.Sprint(i), Protocol: "vless"}
		for _, item := range []string{"bandwidth.download", "bandwidth.upload"} {
			for j, backend := range []string{"a", "b", "c"} {
				avg := float64(8 * (i + j + 1))
				m := model.MetricView{ItemID: item, BackendID: backend, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: avg,
					Samples: []model.Sample{{Offset: time.Second, Value: 0}, {Offset: 2 * time.Second, Value: avg * 2}}}
				if i == 3 && backend == "c" {
					m.Status, m.HasValue, m.Samples, m.Reason = model.StatusTimeout, false, nil, "context deadline exceeded"
				}
				n.Metrics = append(n.Metrics, m)
			}
		}
		v.Nodes = append(v.Nodes, n)
	}
	return v
}

func TestWidePanelsPreserveEveryMeasurement(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	v := comparisonView()
	opts := Options{Lang: "en"}
	raw := sizeMatrix(face, v, opts)
	orig := slices.Clone(raw.cols)
	layouts := raw.panels()
	if len(layouts) != 3 || !slices.Equal(raw.cols, orig) {
		t.Fatalf("panels=%d, input mutated=%t", len(layouts), !slices.Equal(raw.cols, orig))
	}
	pm := preparePanels(face, v, false, opts)
	if pm.stats.okNodes != 3 || pm.stats.totalNodes != 4 || pm.stats.issueNodes != 1 || pm.issues.count != 2 || len(pm.issues.reasons) != 1 {
		t.Fatalf("page counts inflated by panels: %+v / %+v", pm.stats, pm.issues)
	}
	seen := map[int]bool{}
	for _, panel := range append([]preparedMatrix{pm}, pm.more...) {
		l := panel.layout
		if l.width != pm.layout.width || l.width > 1320 || l.name != raw.name || len(panel.rows) != len(v.Nodes) {
			t.Fatalf("panel too wide or lost node identity: %+v", l)
		}
		for _, col := range l.cols {
			if col.backendID != l.cols[0].backendID {
				t.Fatal("split a backend that would fit in its own section")
			}
		}
		if l.backendName(v, "a") == l.backendName(v, "b") {
			t.Fatal("duplicate backends indistinguishable")
		}
		for i := 0; i < len(l.cols); i += 3 {
			col := l.cols[i]
			if i+2 >= len(l.cols) || seen[col.metricIdx] {
				t.Fatalf("split or duplicated: %+v", col)
			}
			seen[col.metricIdx] = true
			for j, kind := range []matrixColKind{colKindSpeedAvg, colKindSpeedMax, colKindSpeedSeries} {
				c := l.cols[i+j]
				if c.kind != kind || c.metricIdx != col.metricIdx || c.backendID != v.Nodes[0].Metrics[c.metricIdx].BackendID {
					t.Fatalf("wrong source column: %+v", c)
				}
				want := 4
				if c.backendID == "c" {
					want = 3
				}
				if panel.success[i+j] != want || panel.rated[i+j] != 4 {
					t.Errorf("column counts %d/%d, want %d/4", panel.success[i+j], panel.rated[i+j], want)
				}
			}
		}
	}
	if len(seen)*3 != len(orig) {
		t.Fatalf("retained %d of %d source columns", 3*len(seen), len(orig))
	}
}

func TestMeasuredPeaksAreIndependentOfMeans(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	v := model.ReportView{Page: model.NewPage(0, 10, 2)}
	for i, avg := range []float64{80, 160} {
		m := model.MetricView{ItemID: "bandwidth.download", Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: avg,
			Samples: []model.Sample{{Value: []float64{240, 200}[i]}}}
		v.Nodes = append(v.Nodes, model.NodeView{Metrics: []model.MetricView{m}})
	}
	pm := preparePanels(face, v, false, Options{SpeedUnit: model.SpeedUnitMBs})
	summary := map[string]string{}
	for _, it := range pm.summaryItems {
		summary[it.label] = it.val
	}
	if summary["最高下载均速"] != "20.00 MB/s" || summary["下载峰值"] != "30.00 MB/s" {
		t.Fatalf("summary=%v", summary)
	}
	m := v.Nodes[0].Metrics[0]
	m.Samples = nil
	if _, ok := extractPeakSpeedMbps(m); ok {
		t.Fatal("average substituted for absent peak")
	}
	m.Value = 0
	m.Samples = []model.Sample{{Value: 0}, {Value: math.NaN()}, {Value: math.Inf(1)}, {Value: -1}}
	if peak, ok := extractPeakSpeedMbps(m); !ok || peak != 0 || validSamples(m.Samples) != 1 {
		t.Fatal("valid zero discarded or invalid values counted")
	}
	m.Status = model.StatusFailed
	if _, ok := extractPeakSpeedMbps(m); ok {
		t.Fatal("failed observation counted as peak")
	}
}

func TestSparseSpeedTraceLeavesTimeGaps(t *testing.T) {
	for _, tc := range []struct {
		name    string
		samples []model.Sample
		xs      []int
	}{
		{"one", []model.Sample{{Offset: time.Second, Value: 0}}, []int{103}},
		{"missing seconds", []model.Sample{{Offset: time.Second, Value: 0}, {Offset: 4 * time.Second, Value: 16}}, []int{28, 103}},
		{"invalid middle", []model.Sample{{Value: 1}, {Offset: time.Second, Value: math.NaN()}, {Offset: 2 * time.Second, Value: 5}}, []int{3, 103}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			img := image.NewRGBA(image.Rect(0, 0, 106, 24))
			if !sparseTrace(tc.samples) {
				t.Fatal("would produce an interpolated curve")
			}
			drawSparseTrace(sheetCanvas{img: img, pal: paletteForOptions(Options{})}, tc.samples, 0, 106, func(float64) float64 { return 12 })
			for _, x := range tc.xs {
				if img.RGBAAt(x, 12).A == 0 {
					t.Errorf("missing point at %d", x)
				}
			}
			for x := 0; x < 106; x++ {
				if img.RGBAAt(x, 12).A > 0 && !slices.ContainsFunc(tc.xs, func(px int) bool { return px-3 <= x && x <= px+3 }) {
					t.Fatalf("spurious point or interpolated gap at %d", x)
				}
			}
		})
	}
}

func TestGroupedDiagnosticsPreserveAffectedNodesAndOmissions(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	v := model.ReportView{Page: model.NewPage(0, 50, 16)}
	for i := 0; i < 16; i++ {
		m := model.MetricView{ItemID: "topology.exit_v4", Status: model.StatusFailed, Reason: fmt.Sprintf("problem %d", min(i, 12))}
		if i < 3 {
			m.Reason = "context deadline exceeded"
		}
		n := model.NodeView{Name: "同名节点", NodeID: fmt.Sprint(i), Metrics: []model.MetricView{m}}
		if i == 0 {
			m.ItemID = "topology.exit_v6"
			m.Reason = "no route to host"
			n.Metrics = append(n.Metrics, m)
		}
		v.Nodes = append(v.Nodes, n)
	}
	pt := prepareTopology(face, v, Options{})
	if pt.affected != 16 || len(pt.diagnostics) != 17 || len(pt.diagRows) != 12 || pt.diagOmitted != 0 {
		t.Fatalf("affected=%d, raw=%d, rows=%d, omitted=%d", pt.affected, len(pt.diagnostics), len(pt.diagRows), pt.diagOmitted)
	}
	if label := pt.diagRows[0].nodeLabel; !strings.Contains(label, "×3") || !strings.Contains(label, "3. 同名节点") {
		t.Fatalf("joined node identities=%q", label)
	}
	v.Nodes[11].Metrics = append(v.Nodes[11].Metrics, model.MetricView{ItemID: "topology.exit_v6", Status: model.StatusFailed, Reason: "different issue"})
	pt = prepareTopology(face, v, Options{})
	if pt.diagOmitted != 4 || len(pt.diagRows) != 12 {
		t.Fatalf("omitted=%d, expected 4 raw items, rows=%d", pt.diagOmitted, len(pt.diagRows))
	}
}

func TestReportFailurePrivacyAndTimeoutPrecedence(t *testing.T) {
	v := model.ReportView{Failure: &model.Failure{Message: "dial 203.0.113.15 failed"}}
	masked := applyViewOptions(v, Options{})
	if strings.Contains(masked.Failure.Message, "203.0.113.15") || !strings.Contains(v.Failure.Message, "203.0.113.15") {
		t.Fatal("failure IP leaked or original mutated")
	}
	var issues nodeIssues
	for _, item := range []string{"latency.tcp", "latency.http"} {
		issues.add(model.MetricView{ItemID: item, Status: model.StatusFailed, FailureOwner: model.OwnerNode, Reason: "https://private.example/sub?token=secret"}, "", "zh", true)
	}
	if len(issues.reasons) != 1 || len(issues.labels[issues.reasons[0]]) != 2 || strings.Contains(issues.reasons[0], "secret") || !issues.retry {
		t.Fatalf("unsafe or duplicate issue: %+v", issues)
	}
	m := model.MetricView{ItemID: "network.udp", Status: model.StatusTimeout, NATType: model.NATUnknown}
	if got := matrixCellValue(m, colKindMetric, true, "zh", model.SpeedUnitMBs); got != "超时" {
		t.Fatalf("NAT label overrode timeout: %s", got)
	}
}

func TestRenderedLegendFollowsResolvedThresholds(t *testing.T) {
	face, err := loadedFont()
	if err != nil {
		t.Fatal(err)
	}
	v := comparisonView()
	for _, opts := range []Options{
		{Theme: model.ReportThemeLight, ScaleTiers: model.ScaleTiersStandard},
		{Theme: model.ReportThemeDark, ScaleTiers: model.ScaleTiersFine, SpeedUnit: model.SpeedUnitMbps},
		{Theme: model.ReportThemeOcean, SpeedThresholds: []float64{0.25, 0.75, 1, 2, 3, 8.25, 62.5, 750}},
	} {
		pal := paletteForOptions(opts)
		img := image.NewRGBA(image.Rect(0, 0, 720, 160))
		c := sheetCanvas{img: img, face: face, pal: pal}
		h := drawScaleLegend(c, v, 720, 0, "zh", opts.effectiveSpeedUnit())
		if h < 24 || h > img.Bounds().Dy() {
			t.Fatalf("legend height %d", h)
		}
		if cr := wcagContrastRatio(pal.muted, pal.paper); cr < 4.5 {
			t.Fatalf("legend on %s contrast %.2f", opts.Theme, cr)
		}
		for i, cell := range pal.grading.speedCells {
			value := 0.0
			if i > 0 {
				value = pal.grading.speedThresholds[i-1]
			}
			if got := pal.speedHeatCell(value); got.bar != cell.bar {
				t.Errorf("value %.6f uses wrong swatch", value)
			}
			found := false
			for y := 9; y < h; y += 22 {
				for x := matrixMargin; x < 720-matrixMargin; x++ {
					if img.RGBAAt(x, y) == cell.bar {
						found = true
						break
					}
				}
			}
			if !found {
				t.Errorf("theme=%s missing legend swatch %d", opts.Theme, i)
			}
		}
	}
}
