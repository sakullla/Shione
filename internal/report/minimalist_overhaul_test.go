package report

import (
	"bytes"
	"fmt"
	"image/color"
	"image/png"
	"math"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

func wcagRelativeLuminance(c color.RGBA) float64 {
	linearize := func(v uint8) float64 {
		s := float64(v) / 255.0
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*linearize(c.R) + 0.7152*linearize(c.G) + 0.0722*linearize(c.B)
}

func wcagContrastRatio(fg, bg color.RGBA) float64 {
	l1 := wcagRelativeLuminance(fg)
	l2 := wcagRelativeLuminance(bg)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

func TestThemeSubtleAndMutedWCAGContrast(t *testing.T) {
	for _, theme := range model.ReportThemes() {
		pal := paletteFor(theme)
		surfaces := map[string]color.RGBA{
			"paper":         pal.paper,
			"surface":       pal.surface,
			"surfaceSubtle": pal.surfaceSubtle,
		}
		inks := map[string]color.RGBA{
			"ink":          pal.ink,
			"inkSecondary": pal.inkSecondary,
			"muted":        pal.muted,
			"subtle":       pal.subtle,
		}
		for inkName, fg := range inks {
			for surfName, bg := range surfaces {
				ratio := wcagContrastRatio(fg, bg)
				if ratio < 4.5 {
					t.Errorf("theme=%s %s(%#v) on %s(%#v) contrast = %.2f:1, want >= 4.5:1",
						theme, inkName, fg, surfName, bg, ratio)
				}
			}
		}
		// Neutral badge text on neutral badge background must also satisfy >= 4.5:1.
		if ratio := wcagContrastRatio(pal.badgeNeutral.fg, pal.badgeNeutral.bg); ratio < 4.5 {
			t.Errorf("theme=%s badgeNeutral contrast = %.2f:1, want >= 4.5:1", theme, ratio)
		}
	}
}

func TestTopologyDecouplingMatrixVsStandalone(t *testing.T) {
	at := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	entry := netinfo.Network{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "HK", ASN: 4515, Organization: "HKT"}
	exit := netinfo.Network{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "JP", ASN: 2914, Organization: "NTT"}

	makeView := func(metrics ...model.MetricView) model.ReportView {
		nodes := make([]model.NodeView, 3)
		for i := range nodes {
			nodes[i] = model.NodeView{
				NodeID:   fmt.Sprintf("n%d", i+1),
				Name:     fmt.Sprintf("🇭🇰 HK-%02d", i+1),
				Protocol: "vless",
				Entries:  []netinfo.Network{entry},
				Metrics:  metrics,
			}
		}
		return model.ReportView{
			Title: defaultReportTitle, State: model.TaskCompleted,
			BackendNames: map[string]string{"b1": "HK-1"},
			Page:         model.NewPage(0, 50, len(nodes)),
			GeneratedAt:  at,
			Nodes:        nodes,
		}
	}

	mTCP := model.MetricView{ItemID: "latency.tcp", BackendID: "b1", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 32, DisplayValue: "32.00 ms"}
	mHTTP := model.MetricView{ItemID: "connectivity.http", BackendID: "b1", Label: "HTTP 时延", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 95, DisplayValue: "95.00 ms"}
	mLoss := model.MetricView{ItemID: "latency.loss", BackendID: "b1", Label: "RTT 丢包率", Unit: model.UnitPercent, Status: model.StatusSuccess, HasValue: true, Value: 0, DisplayValue: "0%"}
	mDL := model.MetricView{ItemID: "bandwidth.download", BackendID: "b1", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 310, DisplayValue: "310.00 Mbps"}
	mNF := model.MetricView{ItemID: "service.netflix", BackendID: "b1", Label: "Netflix", Kind: model.MetricService, Status: model.StatusSuccess, Summary: "解锁 🇭🇰 HK", UnlockLevel: model.UnlockFull}
	mExitIP := model.MetricView{ItemID: "topology.exit_ip", BackendID: "b1", Label: "出口 IP 与地区", Unit: model.UnitIP, Status: model.StatusSuccess, HasText: true, Text: "🇯🇵 日本 · AS2914", Network: &exit}
	mNodeEntry := model.MetricView{ItemID: "topology.node_entry", BackendID: "b1", Label: "入口地区", Status: model.StatusSuccess, Entries: []netinfo.Network{entry}}
	mExitV4 := model.MetricView{ItemID: "topology.exit_v4", BackendID: "b1", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exit}
	mDNS := model.MetricView{ItemID: "network.dns", BackendID: "b1", Label: "DNS 地区", Status: model.StatusSuccess, HasText: true, Text: "🇯🇵 日本", DisplayValue: "🇯🇵 日本"}

	cases := []struct {
		name     string
		view     model.ReportView
		opts     Options
		wantTopo bool
	}{
		{"fast preset with exit_ip -> matrix", makeView(mTCP, mHTTP, mLoss, mExitIP), Options{}, false},
		{"unlock preset with exit_ip -> matrix", makeView(mTCP, mNF, mExitIP), Options{}, false},
		{"speed preset with exit_ip -> matrix", makeView(mTCP, mDL, mExitIP), Options{}, false},
		{"regular with node_entry + exit_ip -> matrix", makeView(mTCP, mNodeEntry, mExitIP), Options{}, false},
		{"pure topology (entry + exit_v4) -> topology", makeView(mNodeEntry, mExitV4), Options{}, true},
		{"pure topology preset (with dns) -> topology", makeView(mNodeEntry, mExitIP, mExitV4, mDNS), Options{}, true},
		{"explicit view=topology on fast preset -> topology", makeView(mTCP, mHTTP, mLoss, mExitIP), Options{ViewMode: model.ReportViewTopology}, true},
		{"explicit view=matrix on pure topology -> matrix", makeView(mNodeEntry, mExitV4), Options{ViewMode: model.ReportViewMatrix}, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldRenderTopology(tc.view, tc.opts); got != tc.wantTopo {
				t.Fatalf("shouldRenderTopology = %v, want %v", got, tc.wantTopo)
			}
			pngBytes, err := RenderViewWithOptions(tc.view, tc.opts)
			if err != nil {
				t.Fatalf("RenderViewWithOptions: %v", err)
			}
			if _, err := png.Decode(bytes.NewReader(pngBytes)); err != nil {
				t.Fatalf("decode PNG: %v", err)
			}
		})
	}

	// OptionsFromPreferences propagates ViewMode cleanly.
	opts := OptionsFromPreferences(model.ReportPreferences{ViewMode: model.ReportViewTopology, Theme: model.ReportThemeDark})
	if opts.ViewMode != model.ReportViewTopology {
		t.Fatalf("OptionsFromPreferences ViewMode = %q, want %q", opts.ViewMode, model.ReportViewTopology)
	}
}

func buildBenchResult(nodeCount int, backends []string, items []string) model.ResultSet {
	at := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	offered := []model.TestItem{
		{ID: "latency.tcp", Label: "TCP 延迟", Kind: model.MetricLatency, Unit: model.UnitMillisecond, Enabled: true},
		{ID: "connectivity.http", Label: "HTTP 时延", Kind: model.MetricHTTP, Unit: model.UnitMillisecond, Enabled: true},
		{ID: "latency.loss", Label: "RTT 丢包率", Kind: model.MetricPacketLoss, Unit: model.UnitPercent, Enabled: true},
		{ID: "bandwidth.download", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Enabled: true},
		{ID: "bandwidth.upload", Label: "上传速度", Kind: model.MetricUpload, Unit: model.UnitMegabit, Enabled: true},
		{ID: "service.netflix", Label: "Netflix", Kind: model.MetricService, Enabled: true},
		{ID: "service.youtube", Label: "YouTube", Kind: model.MetricService, Enabled: true},
		{ID: "service.chatgpt", Label: "ChatGPT", Kind: model.MetricService, Enabled: true},
		{ID: "topology.node_entry", Label: "入口地区", Kind: model.MetricTopology, Unit: model.UnitText, Enabled: true},
		{ID: "topology.exit_ip", Label: "出口 IP 与地区", Kind: model.MetricTopology, Unit: model.UnitIP, Enabled: true},
		{ID: "topology.exit_v4", Label: "IPv4 出口", Kind: model.MetricTopology, Unit: model.UnitIP, Enabled: true},
	}
	rs := model.ResultSet{
		TaskID:        fmt.Sprintf("bench-%d", nodeCount),
		State:         model.TaskCompleted,
		Backends:      backends,
		BackendNames:  map[string]string{},
		NodeNames:     map[string]string{},
		NodeProtocols: map[string]string{},
		NodeEntrances: map[string][]netinfo.Network{},
		SelectedItems: items,
		Selection:     model.ItemSelection{Selected: items, Offered: offered},
		GeneratedAt:   at,
	}
	for i, b := range backends {
		rs.BackendNames[b] = fmt.Sprintf("HK-%d", i+1)
	}
	countries := []string{"HK", "JP", "SG", "US", "GB", "DE"}
	protos := []string{"vless", "trojan", "ss", "hy2"}
	for i := 0; i < nodeCount; i++ {
		id := fmt.Sprintf("n%03d", i+1)
		cc := countries[i%len(countries)]
		rs.NodeOrder = append(rs.NodeOrder, id)
		rs.NodeNames[id] = fmt.Sprintf("Node-%03d %s", i+1, cc)
		rs.NodeProtocols[id] = protos[i%len(protos)]
		ent := netinfo.Network{Family: "IPv4", CIDR: fmt.Sprintf("203.0.%d.0/24", (i%3)+1), Country: "CN", ASN: uint32(4134 + i%3), Organization: "Chinanet"}
		ex := netinfo.Network{Family: "IPv4", CIDR: fmt.Sprintf("198.51.%d.0/24", (i%6)+1), Country: cc, ASN: uint32(2914 + i%6), Organization: "Transit"}
		rs.NodeEntrances[id] = []netinfo.Network{ent}
		for _, b := range backends {
			for _, itemID := range items {
				m := model.Measurement{TaskID: rs.TaskID, NodeID: id, BackendID: b, ItemID: itemID, Status: model.StatusSuccess}
				switch itemID {
				case "latency.tcp":
					m.Kind, m.Unit, m.HasValue, m.Value = model.MetricLatency, model.UnitMillisecond, true, float64(24+(i*13)%240)
				case "connectivity.http":
					m.Kind, m.Unit, m.HasValue, m.Value = model.MetricHTTP, model.UnitMillisecond, true, float64(65+(i*19)%300)
				case "latency.loss":
					m.Kind, m.Unit, m.HasValue, m.Value = model.MetricPacketLoss, model.UnitPercent, true, float64((i%4)*5)
				case "bandwidth.download":
					m.Kind, m.Unit, m.HasValue, m.Value = model.MetricDownload, model.UnitMegabit, true, float64(120+(i*37)%380)
					if nodeCount == 1 {
						m.Samples = []model.Sample{
							{Offset: time.Second, Value: 280},
							{Offset: 2 * time.Second, Value: 360},
							{Offset: 3 * time.Second, Value: 340},
						}
					}
				case "bandwidth.upload":
					m.Kind, m.Unit, m.HasValue, m.Value = model.MetricUpload, model.UnitMegabit, true, float64(60+(i*23)%180)
					if nodeCount == 1 {
						m.Samples = []model.Sample{
							{Offset: time.Second, Value: 110},
							{Offset: 2 * time.Second, Value: 145},
							{Offset: 3 * time.Second, Value: 132},
						}
					}
				case "service.netflix", "service.youtube", "service.chatgpt":
					m.Kind, m.ServiceRegion, m.Evidence = model.MetricService, cc, "http_probe_full"
				case "topology.node_entry":
					m.Kind, m.Unit, m.Entries = model.MetricTopology, model.UnitText, []netinfo.Network{ent}
				case "topology.exit_ip", "topology.exit_v4":
					m.Kind, m.Unit, m.HasText, m.Text, m.Network = model.MetricTopology, model.UnitIP, true, ex.String(), &ex
				}
				rs.Measurements = append(rs.Measurements, m)
			}
		}
	}
	return rs
}

func TestAutoPageSizeClarityFirstAcrossNodeCountsAndBackends(t *testing.T) {
	fastItems := []string{"latency.tcp", "connectivity.http", "latency.loss", "topology.exit_ip"}
	multiItems := []string{"latency.tcp", "bandwidth.download", "service.netflix", "service.youtube", "topology.exit_ip"}
	topoItems := []string{"topology.node_entry", "topology.exit_v4"}

	// Explicit PageSize > 0 is always respected by AutoPageSize.
	sampleView := BuildView(buildBenchResult(20, []string{"b1"}, fastItems), model.NewPage(0, 20, 20), Options{})
	if got := AutoPageSize(sampleView, Options{PageSize: 15}); got != 15 {
		t.Fatalf("AutoPageSize with explicit PageSize=15 returned %d", got)
	}

	scenarios := []struct {
		name           string
		nodes          int
		backends       []string
		items          []string
		themes         []string
		wantSinglePage bool
	}{
		{"1-node-single-sheet", 1, []string{"b1"}, []string{"latency.tcp", "bandwidth.download", "bandwidth.upload", "topology.exit_ip"}, []string{model.ReportThemeLight, model.ReportThemeDark}, true},
		{"10-nodes-fast", 10, []string{"b1"}, fastItems, []string{model.ReportThemeLight, model.ReportThemeDark}, true},
		{"30-nodes-fast", 30, []string{"b1"}, fastItems, []string{model.ReportThemeLight, model.ReportThemeDark}, true},
		{"80-nodes-fast-paginated", 80, []string{"b1"}, fastItems, []string{model.ReportThemeLight, model.ReportThemeDark}, false},
		{"80-nodes-multi-backend-paginated", 80, []string{"b1", "b2"}, multiItems, []string{model.ReportThemeLight, model.ReportThemeDark}, false},
		{"35-nodes-standalone-topology", 35, []string{"b1"}, topoItems, []string{model.ReportThemeLight, model.ReportThemeDark}, false},
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			rs := buildBenchResult(sc.nodes, sc.backends, sc.items)
			for _, theme := range sc.themes {
				opts := Options{Theme: theme, Scale: 2}
				probeView := BuildView(rs, model.NewPage(0, min(sc.nodes, 40), sc.nodes), opts)
				pageSize := AutoPageSize(probeView, opts)
				if pageSize <= 0 {
					t.Fatalf("theme=%s AutoPageSize = %d", theme, pageSize)
				}
				firstPage := model.NewPage(0, pageSize, sc.nodes)
				if sc.wantSinglePage && firstPage.TotalPages != 1 {
					t.Fatalf("theme=%s expected 1 sharp page for %d nodes, got pageSize=%d totalPages=%d",
						theme, sc.nodes, pageSize, firstPage.TotalPages)
				}
				if !sc.wantSinglePage && firstPage.TotalPages < 2 {
					t.Fatalf("theme=%s expected pagination (>=2 pages) for %d nodes, got pageSize=%d totalPages=%d",
						theme, sc.nodes, pageSize, firstPage.TotalPages)
				}
				// Render every page and verify Telegram lossless photo clarity bounds (W+H <= 6000, ratio <= 3.0).
				for pIdx := 0; pIdx < firstPage.TotalPages; pIdx++ {
					pg := model.NewPage(pIdx, pageSize, sc.nodes)
					out, err := RenderPage(rs, pg, opts)
					if err != nil {
						t.Fatalf("theme=%s page %d/%d render: %v", theme, pIdx+1, firstPage.TotalPages, err)
					}
					cfg, err := png.DecodeConfig(bytes.NewReader(out.PNG))
					if err != nil {
						t.Fatalf("theme=%s page %d decode: %v", theme, pIdx+1, err)
					}
					if cfg.Width+cfg.Height > 6000 {
						t.Fatalf("theme=%s page %d/%d dimensions %dx%d exceed W+H<=6000 (%d)",
							theme, pIdx+1, firstPage.TotalPages, cfg.Width, cfg.Height, cfg.Width+cfg.Height)
					}
					ratio := math.Max(float64(cfg.Width)/float64(cfg.Height), float64(cfg.Height)/float64(cfg.Width))
					if ratio > 3.0 {
						t.Fatalf("theme=%s page %d/%d dimensions %dx%d exceed aspect ratio 3.0 (%.2f)",
							theme, pIdx+1, firstPage.TotalPages, cfg.Width, cfg.Height, ratio)
					}
				}
			}
		})
	}
}

func TestContinuationPageMinimalTopBarAndLastPageFooter(t *testing.T) {
	rs := buildBenchResult(80, []string{"b1"}, []string{"latency.tcp", "connectivity.http", "latency.loss", "topology.exit_ip"})
	opts := Options{Scale: 1, Theme: model.ReportThemeLight, Brand: "Shione", Footer: "Custom Note"}
	probe := BuildView(rs, model.NewPage(0, 40, 80), opts)
	pageSize := AutoPageSize(probe, opts)
	firstMeta := model.NewPage(0, pageSize, 80)
	if firstMeta.TotalPages < 3 {
		t.Fatalf("expected >=3 pages for 80 nodes, got %d (pageSize=%d)", firstMeta.TotalPages, pageSize)
	}

	p0, err := RenderPage(rs, model.NewPage(0, pageSize, 80), opts)
	if err != nil {
		t.Fatal(err)
	}
	p1, err := RenderPage(rs, model.NewPage(1, pageSize, 80), opts)
	if err != nil {
		t.Fatal(err)
	}
	pLast, err := RenderPage(rs, model.NewPage(firstMeta.TotalPages-1, pageSize, 80), opts)
	if err != nil {
		t.Fatal(err)
	}

	img0, err := png.Decode(bytes.NewReader(p0.PNG))
	if err != nil {
		t.Fatal(err)
	}
	img1, err := png.Decode(bytes.NewReader(p1.PNG))
	if err != nil {
		t.Fatal(err)
	}
	imgLast, err := png.Decode(bytes.NewReader(pLast.PNG))
	if err != nil {
		t.Fatal(err)
	}

	pal := lightPalette()
	// Page 1 has 46pt top bar -> border at y = 45.
	if got := color.RGBAModel.Convert(img0.At(img0.Bounds().Dx()/2, matrixHeaderH-1)); got != pal.border {
		t.Fatalf("page 1 top bar border at y=%d = %v, want %v", matrixHeaderH-1, got, pal.border)
	}
	// Page 2 (continuation) has compact 28pt top bar -> border at y = 27.
	if got := color.RGBAModel.Convert(img1.At(img1.Bounds().Dx()/2, matrixContHeaderH-1)); got != pal.border {
		t.Fatalf("page 2 continuation top bar border at y=%d = %v, want %v", matrixContHeaderH-1, got, pal.border)
	}
	// Page 1 and Page 2 both have full pageSize rows, so Page 2 must be strictly shorter
	// (28pt vs 46pt top bar + tighter gap).
	if img1.Bounds().Dy() >= img0.Bounds().Dy() {
		t.Fatalf("continuation page height (%d) should be shorter than first page (%d)",
			img1.Bounds().Dy(), img0.Bounds().Dy())
	}
	// Final page has bottom footer ink below the card.
	footInk := 0
	for y := imgLast.Bounds().Dy() - reportFooterH - 4; y < imgLast.Bounds().Dy()-4; y++ {
		for x := matrixMargin; x < imgLast.Bounds().Dx()-matrixMargin; x++ {
			if color.RGBAModel.Convert(imgLast.At(x, y)) != pal.paper {
				footInk++
			}
		}
	}
	if footInk < 30 {
		t.Fatalf("final page expected bottom footer text ink, found only %d pixels", footInk)
	}
}

func TestSingleNodeSpeedAxisFontMinimum(t *testing.T) {
	if speedAxisFontSize < 11 {
		t.Fatalf("speedAxisFontSize = %d, want >= 11pt", speedAxisFontSize)
	}
	if speedAvgTagFontSize < 11 {
		t.Fatalf("speedAvgTagFontSize = %d, want >= 11pt", speedAvgTagFontSize)
	}
}
