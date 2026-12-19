package report

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

// TestRenderSamples writes representative report images for visual review.
// Opt in with TIDEECHO_REPORT_SAMPLES=<dir>.
func TestRenderSamples(t *testing.T) {
	dir := os.Getenv("TIDEECHO_REPORT_SAMPLES")
	if dir == "" {
		t.Skip("set TIDEECHO_REPORT_SAMPLES to a directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 2, 10, 30, 0, 0, time.FixedZone("CST", 8*3600))
	ms := func(id, label string, v float64) model.MetricView {
		return model.MetricView{ItemID: id, BackendID: "sh", Label: label, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: v, DisplayValue: fmt.Sprintf("%.2f ms", v)}
	}
	fail := func(id, label, reason string) model.MetricView {
		return model.MetricView{ItemID: id, BackendID: "sh", Label: label, Status: model.StatusFailed, FailureOwner: model.OwnerNode, Reason: reason}
	}
	speed := func(id, label string, v float64, n int) model.MetricView {
		m := model.MetricView{ItemID: id, BackendID: "sh", Label: label, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: v, DisplayValue: fmt.Sprintf("%.2f Mbps", v)}
		for i := 1; i <= n; i++ {
			m.Samples = append(m.Samples, model.Sample{Offset: time.Duration(i) * time.Second, Value: v * (0.7 + 0.5*float64((i*37)%10)/10)})
		}
		return m
	}
	text := func(id, label, s string, st model.MeasurementStatus) model.MetricView {
		return model.MetricView{ItemID: id, BackendID: "sh", Label: label, Status: st, HasText: true, Text: s, Summary: s}
	}
	backends := map[string]string{"sh": "上海 · 本机执行点", "tk": "东京 · 远端"}
	views := map[string]model.ReportView{
		"single-speed": {Title: "汐音测试报告", State: model.TaskCompleted, BackendNames: backends, Page: model.NewPage(0, 50, 1), GeneratedAt: at,
			Nodes: []model.NodeView{{NodeID: "n1", Name: "🇭🇰 香港 01 · IPLC", Protocol: "vless", Entrance: "香港 · AS4515 · 203.0.113.0/24", Metrics: []model.MetricView{
				func() model.MetricView {
					m := speed("bandwidth.download", "下载速度", 286.42, 15)
					m.Stats = &model.Stats{Count: 15, Min: 204.5, Max: 342.8, Peak: 342.8, Mean: 286.42, StdDev: 31.4, Total: 537 << 20}
					return m
				}(),
				func() model.MetricView {
					m := speed("bandwidth.upload", "上传速度", 94.18, 15)
					m.Stats = &model.Stats{Count: 15, Min: 68.2, Max: 118.6, Peak: 118.6, Mean: 94.18, StdDev: 14.2, Total: 176 << 20}
					return m
				}(),
				ms("latency.tcp", "TCP 延迟", 38.4), ms("latency.http", "HTTP 时延", 121.7),
				{ItemID: "latency.loss", BackendID: "sh", Label: "RTT 丢包率", Unit: model.UnitPercent, Status: model.StatusSuccess, HasValue: true, Value: 0, DisplayValue: "0%"},
				text("topology.exit_ip", "出口 IP 与地区", "ExitIP: 203.0.113.8 Location: 🇭🇰 香港", model.StatusSuccess),
				{ItemID: "node.kernel", BackendID: "sh", Label: "内核版本", Status: model.StatusSuccess, DisplayValue: "mihomo v1.19.0"},
			}}}},
		"single-dmit": {Title: "汐音测试报告", State: model.TaskCompleted, BackendNames: map[string]string{"home": "my-home"}, Page: model.NewPage(0, 50, 1), GeneratedAt: at,
			Nodes: []model.NodeView{{NodeID: "n1", Name: "dmit", Protocol: "anytls", Entrance: "入口为域名，未选择入口解析", Metrics: []model.MetricView{
				{
					ItemID: "bandwidth.download", BackendID: "home", Label: "下载速度", Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 88.21, DisplayValue: "88.21 Mbps",
					Stats: &model.Stats{Count: 15, Min: 6.4, Max: 114.06, Peak: 114.06, Mean: 88.21, StdDev: 24.8, Total: 165 << 20},
					Samples: []model.Sample{
						{Offset: 1 * time.Second, Value: 6.4}, {Offset: 2 * time.Second, Value: 68.0}, {Offset: 3 * time.Second, Value: 88.5},
						{Offset: 4 * time.Second, Value: 97.2}, {Offset: 5 * time.Second, Value: 114.06}, {Offset: 6 * time.Second, Value: 66.8},
						{Offset: 7 * time.Second, Value: 98.4}, {Offset: 8 * time.Second, Value: 106.2}, {Offset: 9 * time.Second, Value: 101.5},
						{Offset: 10 * time.Second, Value: 94.0}, {Offset: 11 * time.Second, Value: 75.3}, {Offset: 12 * time.Second, Value: 113.4},
						{Offset: 13 * time.Second, Value: 109.1}, {Offset: 14 * time.Second, Value: 110.2}, {Offset: 15 * time.Second, Value: 78.6},
					},
				},
				{
					ItemID: "bandwidth.upload", BackendID: "home", Label: "上传速度", Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 35.79, DisplayValue: "35.79 Mbps",
					Stats: &model.Stats{Count: 15, Min: 0, Max: 134.22, Peak: 134.22, Mean: 35.79, StdDev: 52.1, Total: 67 << 20},
					Samples: []model.Sample{
						{Offset: 1 * time.Second, Value: 5.2}, {Offset: 2 * time.Second, Value: 128.4}, {Offset: 3 * time.Second, Value: 0},
						{Offset: 4 * time.Second, Value: 0}, {Offset: 5 * time.Second, Value: 0}, {Offset: 6 * time.Second, Value: 134.22},
						{Offset: 7 * time.Second, Value: 0}, {Offset: 8 * time.Second, Value: 0}, {Offset: 9 * time.Second, Value: 0},
						{Offset: 10 * time.Second, Value: 0}, {Offset: 11 * time.Second, Value: 131.8}, {Offset: 12 * time.Second, Value: 0},
						{Offset: 13 * time.Second, Value: 0}, {Offset: 14 * time.Second, Value: 0}, {Offset: 15 * time.Second, Value: 28.4},
					},
				},
				{ItemID: "latency.tcp", BackendID: "home", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 30.44, DisplayValue: "30.44 ms"},
				{ItemID: "topology.exit_ip", BackendID: "home", Label: "出口 IP 与地区", Status: model.StatusSuccess, HasText: true, Text: "🇺🇸 美国 · AS906", DisplayValue: "🇺🇸 美国 · AS906"},
			}}}},
		"single-fail": {Title: "汐音测试报告", State: model.TaskFailed, BackendNames: backends, Page: model.NewPage(0, 50, 1), GeneratedAt: at,
			Failure: &model.Failure{Code: "task_failed", Message: "本次检测没有成功项"},
			Nodes: []model.NodeView{{NodeID: "n1", Name: "🇺🇸 洛杉矶 04", Protocol: "trojan", Metrics: []model.MetricView{
				fail("latency.tcp", "TCP 延迟", "10/10 TCP dials through the node failed"),
				fail("latency.http", "HTTP 时延", "context deadline exceeded"),
			}}}},
	}
	matrix := model.ReportView{Title: "汐音测试报告", State: model.TaskPartial, BackendNames: backends, GeneratedAt: at}
	names := []string{"🇭🇰 香港 01 · IPLC", "🇭🇰 香港 02", "🇯🇵 东京 01", "🇯🇵 大阪 02", "🇸🇬 新加坡 01", "🇺🇸 洛杉矶 01", "🇩🇪 法兰克福 01", "🇬🇧 伦敦 01"}
	for i, name := range names {
		tcp := ms("latency.tcp", "TCP 延迟", float64(30+i*70))
		http := ms("latency.http", "HTTP 时延", float64(90+i*95))
		if i == 5 {
			tcp, http = fail("latency.tcp", "TCP 延迟", "refused"), fail("latency.http", "HTTP 时延", "refused")
		}
		loss := model.MetricView{ItemID: "latency.loss", BackendID: "sh", Label: "RTT 丢包率", Unit: model.UnitPercent, Status: model.StatusSuccess, HasValue: true, Value: float64(i % 3 * 10), DisplayValue: fmt.Sprintf("%d%%", i%3*10)}
		matrix.Nodes = append(matrix.Nodes, model.NodeView{NodeID: fmt.Sprint(i), Name: name, Protocol: []string{"vless", "trojan", "ss", "vmess"}[i%4], Entrance: "地区未知 · 198.51.100.0/24", Metrics: []model.MetricView{tcp, http, loss}})
	}
	matrix.Page = model.NewPage(0, 50, len(matrix.Nodes))
	views["matrix-latency"] = matrix
	unlock := model.ReportView{Title: "汐音测试报告", State: model.TaskCompleted, BackendNames: backends, GeneratedAt: at}
	for i, name := range names[:6] {
		st := model.StatusSuccess
		nf := "解锁 🇭🇰 HK"
		switch i % 4 {
		case 1:
			st, nf = model.StatusPartial, "仅自制 🇭🇰 HK"
		case 2:
			st, nf = model.StatusRestricted, "地区受限"
		case 3:
			st, nf = model.StatusFailed, "失败"
		}
		unlock.Nodes = append(unlock.Nodes, model.NodeView{NodeID: fmt.Sprint(i), Name: name, Protocol: "vless", Metrics: []model.MetricView{
			ms("latency.tcp", "TCP 延迟", float64(40+i*30)),
			text("service.netflix", "Netflix", nf, st),
			text("service.youtube", "YouTube", "解锁 🇯🇵 JP", model.StatusSuccess),
			text("service.chatgpt", "ChatGPT", map[bool]string{true: "限流", false: "解锁 🇺🇸 US"}[i == 1], map[bool]model.MeasurementStatus{true: model.StatusUnknown, false: model.StatusSuccess}[i == 1]),
		}})
	}
	unlock.Page = model.NewPage(0, 50, len(unlock.Nodes))
	views["matrix-unlock"] = unlock

	// Rich bandwidth + latency + per-second timeseries + STUN + IP risk + unlock comparison matrix
	bwMatrix := model.ReportView{
		Title: "汐音测速报告", State: model.TaskPartial, BackendNames: backends, GeneratedAt: at,
		Meta: &model.ReportMeta{
			AppVersion:        "v2.4.0",
			BackendVersions:   map[string]string{"sh": "4.8.0-shione"},
			ElapsedSeconds:    18.4,
			HasElapsed:        true,
			TotalTrafficBytes: 1840 * 1000 * 1000,
			DownloadThreads:   4,
			UploadThreads:     4,
			PingCount:         3,
			FilterSummary:     "包含=HK|JP|SG|US 排除=过期",
			SortBy:            model.SortOriginal,
		},
	}
	bwSpecs := []struct {
		name, proto string
		tcp, dl, ul float64
		dlPeak      float64
		ulPeak      float64
		dlSamples   []float64
		ulSamples   []float64
		nat         string
		risk        *model.IPQuality
		nf          string
		nfSt        model.MeasurementStatus
		gpt         string
		gptSt       model.MeasurementStatus
		fail        bool
	}{
		{
			"🇭🇰 香港 01 · IPLC 满速", "vless", 18.4, 986.4, 512.0, 1048.0, 560.0,
			[]float64{860, 960, 990, 1020, 1048, 1010, 980, 995, 1005, 975, 990, 1030, 985, 970, 980},
			[]float64{450, 505, 520, 540, 560, 515, 510, 530, 500, 525, 510, 495, 520, 505, 515},
			model.NATFullCone, &model.IPQuality{Score: floatPtr(6), RiskLevel: "low", IPType: "residential"}, "解锁 🇭🇰 HK", model.StatusSuccess, "地区受限", model.StatusRestricted, false,
		},
		{
			"🇯🇵 东京 01 · 慢启动爬坡", "trojan", 58.5, 342.6, 156.3, 520.0, 210.0,
			[]float64{18, 42, 85, 140, 210, 290, 360, 410, 455, 480, 502, 520, 510, 495, 508},
			[]float64{25, 48, 82, 110, 145, 168, 185, 198, 204, 210, 200, 195, 188, 192, 196},
			model.NATRestrictedCone, &model.IPQuality{Score: floatPtr(14), RiskLevel: "low", IPType: "business"}, "解锁 🇯🇵 JP", model.StatusSuccess, "解锁 🇯🇵 JP", model.StatusSuccess, false,
		},
		{
			"🇸🇬 新加坡 01 · 中途限速跌零", "hysteria2", 95.1, 215.0, 88.4, 420.0, 165.0,
			[]float64{380, 420, 395, 340, 0, 0, 180, 260, 290, 0, 240, 275, 210, 190, 185},
			[]float64{140, 165, 150, 0, 0, 95, 120, 110, 85, 0, 105, 92, 88, 95, 90},
			model.NATPortRestrictedCone, &model.IPQuality{Score: floatPtr(32), RiskLevel: "medium", IPType: "hosting"}, "仅自制 🇸🇬 SG", model.StatusPartial, "解锁 🇸🇬 SG", model.StatusSuccess, false,
		},
		{
			"🇺🇸 洛杉矶 01 · 突刺抖动", "vless", 158.8, 148.4, 62.5, 340.0, 128.0,
			[]float64{45, 340, 62, 195, 38, 280, 92, 310, 54, 165, 220, 48, 295, 76, 118},
			[]float64{22, 128, 35, 78, 18, 112, 42, 95, 28, 65, 88, 24, 104, 38, 52},
			model.NATFullCone, &model.IPQuality{Score: floatPtr(8), RiskLevel: "low", IPType: "residential"}, "解锁 🇺🇸 US", model.StatusSuccess, "解锁 🇺🇸 US", model.StatusSuccess, false,
		},
		{
			"🇩🇪 法兰克福 01 · 单样本记录", "ss", 234.6, 112.8, 48.2, 112.8, 48.2,
			[]float64{112.8},
			nil,
			model.NATSymmetric, &model.IPQuality{Score: floatPtr(68), RiskLevel: "high", IPType: "hosting", Proxy: boolPtr(true)}, "仅自制 🇩🇪 DE", model.StatusPartial, "限流", model.StatusUnknown, false,
		},
		{
			"🇬🇧 伦敦 01 · 全零速降级", "vmess", 518.2, 0, 22.9, 0, 28.4,
			[]float64{0, 0, 0, 0, 0},
			[]float64{18, 24, 28.4, 22, 21},
			model.NATUDPBlocked, &model.IPQuality{Score: floatPtr(44), RiskLevel: "medium", IPType: "hosting"}, "解锁 🇬🇧 GB", model.StatusSuccess, "解锁 🇬🇧 GB", model.StatusSuccess, false,
		},
		{
			"🇰🇷 首尔 02 · 超时失败", "trojan", 0, 0, 0, 0, 0,
			nil, nil,
			model.NATUnknown, nil, "超时", model.StatusTimeout, "超时", model.StatusTimeout, true,
		},
	}
	toSamples := func(vals []float64) []model.Sample {
		out := make([]model.Sample, len(vals))
		for i, v := range vals {
			out[i] = model.Sample{Offset: time.Duration(i+1) * time.Second, Value: v}
		}
		return out
	}
	for i, sp := range bwSpecs {
		tcpM := ms("latency.tcp", "TCP 延迟", sp.tcp)
		dlM := model.MetricView{
			ItemID: "bandwidth.download", BackendID: "sh", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit,
			Status: model.StatusSuccess, HasValue: true, Value: sp.dl, DisplayValue: fmt.Sprintf("%.1f Mbps", sp.dl), Threads: 4,
			Samples: toSamples(sp.dlSamples),
			Stats:   &model.Stats{Count: len(sp.dlSamples), Peak: sp.dlPeak, Max: sp.dlPeak, Mean: sp.dl},
		}
		ulM := model.MetricView{
			ItemID: "bandwidth.upload", BackendID: "sh", Label: "上传速度", Kind: model.MetricUpload, Unit: model.UnitMegabit,
			Status: model.StatusSuccess, HasValue: true, Value: sp.ul, DisplayValue: fmt.Sprintf("%.1f Mbps", sp.ul), Threads: 4,
			Samples: toSamples(sp.ulSamples),
			Stats:   &model.Stats{Count: len(sp.ulSamples), Peak: sp.ulPeak, Max: sp.ulPeak, Mean: sp.ul},
		}
		natSt := model.StatusSuccess
		if sp.nat == model.NATUDPBlocked {
			natSt = model.StatusRestricted
		} else if sp.nat == model.NATUnknown {
			natSt = model.StatusUnknown
		}
		udpM := model.MetricView{ItemID: "network.udp", BackendID: "sh", Label: "UDP 类型", Status: natSt, NATType: sp.nat}
		riskM := model.MetricView{ItemID: "network.ip_risk", BackendID: "sh", Label: "IP 风险", Status: model.StatusSuccess, IPQuality: sp.risk}
		if sp.fail {
			tcpM = model.MetricView{ItemID: "latency.tcp", BackendID: "sh", Label: "TCP 延迟", Status: model.StatusTimeout}
			dlM = model.MetricView{ItemID: "bandwidth.download", BackendID: "sh", Label: "下载速度", Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusTimeout}
			ulM = model.MetricView{ItemID: "bandwidth.upload", BackendID: "sh", Label: "上传速度", Kind: model.MetricUpload, Unit: model.UnitMegabit, Status: model.StatusTimeout}
			riskM = model.MetricView{ItemID: "network.ip_risk", BackendID: "sh", Label: "IP 风险", Status: model.StatusTimeout}
		}
		bwMatrix.Nodes = append(bwMatrix.Nodes, model.NodeView{
			NodeID: fmt.Sprintf("bw%d", i), Name: sp.name, Protocol: sp.proto,
			Metrics: []model.MetricView{
				tcpM, dlM, ulM, udpM, riskM,
				text("service.netflix", "Netflix", sp.nf, sp.nfSt),
				text("service.chatgpt", "ChatGPT", sp.gpt, sp.gptSt),
			},
		})
	}
	bwMatrix.Page = model.NewPage(0, 50, len(bwMatrix.Nodes))
	views["matrix-bandwidth"] = bwMatrix

	topo := model.ReportView{Title: "汐音测试报告", State: model.TaskCompleted, BackendNames: backends, GeneratedAt: at}
	topoEntries := []netinfo.Network{
		{Family: "IPv4", CIDR: "113.108.10.0/24", Country: "CN", ASN: 4134, Organization: "Chinanet"},
		{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "HK", ASN: 4515, Organization: "HKT Limited"},
		{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "SG", ASN: 4657, Organization: "StarHub"},
	}
	topoExits := []netinfo.Network{
		{Family: "IPv4", CIDR: "198.51.101.0/24", Country: "JP", ASN: 2914, Organization: "NTT Communications"},
		{Family: "IPv4", CIDR: "198.51.102.0/24", Country: "SG", ASN: 7473, Organization: "Singtel"},
		{Family: "IPv4", CIDR: "198.51.103.0/24", Country: "US", ASN: 13335, Organization: "Cloudflare Inc."},
		{Family: "IPv4", CIDR: "198.51.104.0/24", Country: "GB", ASN: 2856, Organization: "BT Group"},
		{Family: "IPv4", CIDR: "198.51.105.0/24", Country: "TW", ASN: 3462, Organization: "Chunghwa Telecom"},
	}
	for i, name := range names {
		entry := topoEntries[i%len(topoEntries)]
		exit := topoExits[i%len(topoExits)]
		topo.Nodes = append(topo.Nodes, model.NodeView{NodeID: fmt.Sprint(i), Name: name, Entries: []netinfo.Network{entry}, Metrics: []model.MetricView{
			{ItemID: "topology.exit_v4", BackendID: "sh", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exit},
		}})
	}
	topo.Page = model.NewPage(0, 50, len(topo.Nodes))
	views["topology"] = topo

	// Topology sheet with multiple inbound groups, mixed resolved + unknown/missing-stack exits,
	// and 18 probe anomalies (exercising 12-item cap + omitted strip + count badge + single-line stack).
	topoErr := model.ReportView{
		Title: "汐音拓扑分析", State: model.TaskPartial, BackendNames: map[string]string{"hn": "河南联通"}, GeneratedAt: at,
		Meta: &model.ReportMeta{
			AppVersion:      "v0.21.0",
			BackendVersions: map[string]string{"hn": "4.8.1"},
			ElapsedSeconds:  24.1,
			HasElapsed:      true,
			PingCount:       20,
			SortBy:          model.SortOriginal,
		},
	}
	errEntries := []netinfo.Network{
		{Family: "IPv4", CIDR: "113.108.10.0/24", Country: "CN", ASN: 4134, Organization: "Chinanet"},
		{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "HK", ASN: 4515, Organization: "HKT Limited"},
		{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "SG", ASN: 4657, Organization: "StarHub"},
	}
	errExitHK := netinfo.Network{Family: "IPv4", CIDR: "198.51.110.0/24", Country: "HK", ASN: 3491, Organization: "PCCW Global"}
	errExitJP := netinfo.Network{Family: "IPv4", CIDR: "198.51.111.0/24", Country: "JP", ASN: 2914, Organization: "NTT Communications"}
	errExitJPv6 := netinfo.Network{Family: "IPv6", CIDR: "2001:db8:2914::/48", Country: "JP", ASN: 2914, Organization: "NTT Communications"}
	errExitSG := netinfo.Network{Family: "IPv4", CIDR: "198.51.112.0/24", Country: "SG", ASN: 7473, Organization: "Singtel"}
	errExitUS := netinfo.Network{Family: "IPv4", CIDR: "198.51.113.0/24", Country: "US", ASN: 13335, Organization: "Cloudflare Inc."}
	topoErrNodes := []struct {
		name     string
		entryIdx int // -1 for unassigned
		v4       *netinfo.Network
		v6       *netinfo.Network
		v4Err    string
		v6Err    string
	}{
		{"🇭🇰 香港 01 · IPLC", 0, &errExitHK, nil, "", "dial tcp6: network is unreachable"},
		{"🇭🇰 香港 02 · IPLC", 0, &errExitHK, nil, "", "dial tcp6: network is unreachable"},
		{"🇯🇵 东京 01 · BGP", 0, &errExitJP, &errExitJPv6, "", ""},
		{"🇯🇵 东京 02 · 失效", 0, nil, nil, "proxy handshake EOF: remote closed connection", "context deadline exceeded after 8s"},
		{"🇺🇸 洛杉矶 01 · 失效", 0, nil, nil, "i/o timeout connecting to exit probe", "context deadline exceeded after 8s"},
		{"🇸🇬 新加坡 01 · 直连", 1, &errExitSG, nil, "", "ipv6 probe unsupported on upstream"},
		{"🇸🇬 新加坡 02 · 失效", 1, nil, nil, "socks5 dial refused by peer", "context deadline exceeded after 8s"},
		{"🇬🇧 伦敦 01 · 失效", 1, nil, nil, "tls handshake timeout (10.0s)", "no route to host"},
		{"🇩🇪 法兰克福 01 · 失效", 1, nil, nil, "connection reset by peer", "context deadline exceeded after 8s"},
		{"🇺🇸 圣何塞 01 · CN2", 2, &errExitUS, nil, "", "ipv6 disabled on egress"},
		{"🇰🇷 首尔 01 · 失效", 2, nil, nil, "dial tcp: lookup upstream failed: i/o timeout", "dial tcp6: network is unreachable"},
		{"🇹🇼 台北 01 · 失效", 2, nil, nil, "tls: oversized record received", "context deadline exceeded after 8s"},
		{"🇳🇱 阿姆斯特丹 · 无入口", -1, nil, nil, "proxy connect refused: bad gateway", "dial tcp6: network is unreachable"},
	}
	for i, tn := range topoErrNodes {
		var entries []netinfo.Network
		if tn.entryIdx >= 0 {
			entries = []netinfo.Network{errEntries[tn.entryIdx]}
		}
		var msList []model.MetricView
		if tn.v4 != nil {
			msList = append(msList, model.MetricView{ItemID: "topology.exit_v4", BackendID: "hn", Label: "IPv4 出口", Status: model.StatusSuccess, Network: tn.v4})
		} else {
			msList = append(msList, model.MetricView{ItemID: "topology.exit_v4", BackendID: "hn", Label: "IPv4 出口", Status: model.StatusFailed, FailureOwner: model.OwnerNode, Reason: tn.v4Err})
		}
		if tn.v6 != nil {
			msList = append(msList, model.MetricView{ItemID: "topology.exit_v6", BackendID: "hn", Label: "IPv6 出口", Status: model.StatusSuccess, Network: tn.v6})
		} else {
			msList = append(msList, model.MetricView{ItemID: "topology.exit_v6", BackendID: "hn", Label: "IPv6 出口", Status: model.StatusTimeout, FailureOwner: model.OwnerNode, Reason: tn.v6Err})
		}
		topoErr.Nodes = append(topoErr.Nodes, model.NodeView{
			NodeID:  fmt.Sprintf("te%02d", i+1),
			Name:    tn.name,
			Entries: entries,
			Metrics: msList,
		})
	}
	topoErr.Page = model.NewPage(0, 50, len(topoErr.Nodes))
	views["topology-errors"] = topoErr

	// Wide streaming unlock matrix (13 streaming services + latency + exit) covering native unlocks,
	// cross-region DNS? unlocks (badgeDNSUnlock), partial, restricted, rate-limited, timeout, failed, unknown.
	wideUnlock := model.ReportView{
		Title: "汐音流媒体解锁报告", State: model.TaskPartial, BackendNames: map[string]string{"hn": "河南联通"}, GeneratedAt: at,
		Meta: &model.ReportMeta{
			AppVersion:      "v0.21.0",
			BackendVersions: map[string]string{"hn": "4.8.1"},
			ElapsedSeconds:  31.8,
			HasElapsed:      true,
			PingCount:       10,
			SortBy:          model.SortOriginal,
		},
	}
	wideServices := []struct {
		id, label string
	}{
		{"service.netflix", "Netflix"},
		{"service.youtube", "YouTube"},
		{"service.disney", "Disney+"},
		{"service.chatgpt", "ChatGPT"},
		{"service.claude", "Claude"},
		{"service.gemini", "Gemini"},
		{"service.tiktok", "TikTok"},
		{"service.spotify", "Spotify"},
		{"service.primevideo", "Prime Video"},
		{"service.hbomax", "HBO Max"},
		{"service.twitch", "Twitch"},
		{"service.reddit", "Reddit"},
		{"service.bilibili", "Bilibili"},
	}
	wideNodes := []struct {
		name, proto, cc, exitText string
		tcp                       float64
		dead                      bool
	}{
		{"🇭🇰 香港 01 · IPLC", "vless", "HK", "🇭🇰 香港 · AS3491", 26.4, false},
		{"🇭🇰 香港 02 · 家宽 DNS", "trojan", "HK", "🇭🇰 香港 · AS4515", 34.2, false},
		{"🇯🇵 东京 01 · 原生", "vless", "JP", "🇯🇵 日本 · AS2914", 62.8, false},
		{"🇯🇵 大阪 02 · BGP", "hysteria2", "JP", "🇯🇵 日本 · AS2516", 74.5, false},
		{"🇸🇬 新加坡 01 · 狮城", "vless", "SG", "🇸🇬 新加坡 · AS49304", 88.1, false},
		{"🇺🇸 洛杉矶 01 · 原生", "trojan", "US", "🇺🇸 美国 · AS13335", 164.3, false},
		{"🇺🇸 圣何塞 02 · CN2", "vless", "US", "🇺🇸 美国 · AS4134", 152.9, false},
		{"🇹🇼 台北 01 · Hinet", "vmess", "TW", "🇹🇼 台湾 · AS3462", 45.7, false},
		{"🇬🇧 伦敦 01 · 欧洲", "ss", "GB", "🇬🇧 英国 · AS2856", 228.4, false},
		{"🇩🇪 法兰克福 01 · 超时", "trojan", "DE", "—", 0, true},
	}
	mkSvc := func(id, label, cc string, rowIdx, colIdx int, dead bool) model.MetricView {
		if dead {
			if colIdx%3 == 0 {
				return model.MetricView{ItemID: id, BackendID: "hn", Label: label, Status: model.StatusFailed, UnlockLevel: model.UnlockFailed, HasText: true, Text: "失败", Summary: "失败"}
			}
			return model.MetricView{ItemID: id, BackendID: "hn", Label: label, Status: model.StatusTimeout, UnlockLevel: model.UnlockTimeout, HasText: true, Text: "超时", Summary: "超时"}
		}
		flag := netinfo.Flag(cc)
		// Mix native full, DNS? cross-region full, partial, restricted, rate-limited, timeout, failed, unknown
		switch (rowIdx*5 + colIdx*3) % 11 {
		case 0, 1, 2, 3:
			txt := fmt.Sprintf("解锁 %s %s", flag, cc)
			return model.MetricView{
				ItemID: id, BackendID: "hn", Label: label, Status: model.StatusSuccess,
				UnlockLevel: model.UnlockFull, UnlockRelation: model.UnlockRelationNative,
				ServiceRegion: cc, ExitRegion: cc, HasText: true, Text: txt, Summary: txt,
			}
		case 4, 5:
			// Cross-region DNS-assisted unlock -> routes to distinct badgeDNSUnlock
			targetCC := "US"
			if cc == "US" {
				targetCC = "JP"
			}
			txt := fmt.Sprintf("解锁 %s %s · DNS?", netinfo.Flag(targetCC), targetCC)
			return model.MetricView{
				ItemID: id, BackendID: "hn", Label: label, Status: model.StatusSuccess,
				UnlockLevel: model.UnlockFull, UnlockRelation: model.UnlockRelationCrossRegion,
				ServiceRegion: targetCC, ExitRegion: cc, HasText: true, Text: txt, Summary: txt,
			}
		case 6:
			txt := fmt.Sprintf("仅自制 %s %s", flag, cc)
			return model.MetricView{
				ItemID: id, BackendID: "hn", Label: label, Status: model.StatusPartial,
				UnlockLevel:   model.UnlockPartial,
				ServiceRegion: cc, ExitRegion: cc, HasText: true, Text: txt, Summary: txt,
			}
		case 7:
			return model.MetricView{
				ItemID: id, BackendID: "hn", Label: label, Status: model.StatusRestricted,
				UnlockLevel: model.UnlockRestricted, HasText: true, Text: "地区受限", Summary: "地区受限",
			}
		case 8:
			return model.MetricView{
				ItemID: id, BackendID: "hn", Label: label, Status: model.StatusUnknown,
				UnlockLevel: model.UnlockRateLimited, HasText: true, Text: "限流", Summary: "限流",
			}
		case 9:
			if rowIdx >= 6 {
				if colIdx%2 == 0 {
					return model.MetricView{ItemID: id, BackendID: "hn", Label: label, Status: model.StatusTimeout, UnlockLevel: model.UnlockTimeout, HasText: true, Text: "超时", Summary: "超时"}
				}
				return model.MetricView{ItemID: id, BackendID: "hn", Label: label, Status: model.StatusFailed, UnlockLevel: model.UnlockFailed, HasText: true, Text: "失败", Summary: "失败"}
			}
			txt := fmt.Sprintf("解锁 %s %s", flag, cc)
			return model.MetricView{
				ItemID: id, BackendID: "hn", Label: label, Status: model.StatusSuccess,
				UnlockLevel: model.UnlockFull, UnlockRelation: model.UnlockRelationNative,
				ServiceRegion: cc, ExitRegion: cc, HasText: true, Text: txt, Summary: txt,
			}
		default:
			return model.MetricView{ItemID: id, BackendID: "hn", Label: label, Status: model.StatusUnknown, HasText: true, Text: "未知", Summary: "未知"}
		}
	}
	for rIdx, wn := range wideNodes {
		var rowMetrics []model.MetricView
		if wn.dead {
			rowMetrics = append(rowMetrics,
				model.MetricView{ItemID: "latency.tcp", BackendID: "hn", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusTimeout},
				model.MetricView{ItemID: "topology.exit_ip", BackendID: "hn", Label: "出口 IP 与地区", Status: model.StatusTimeout},
			)
		} else {
			rowMetrics = append(rowMetrics,
				model.MetricView{ItemID: "latency.tcp", BackendID: "hn", Label: "TCP 延迟", Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: wn.tcp, DisplayValue: fmt.Sprintf("%.1f ms", wn.tcp)},
				model.MetricView{ItemID: "topology.exit_ip", BackendID: "hn", Label: "出口 IP 与地区", Status: model.StatusSuccess, HasText: true, Text: wn.exitText, DisplayValue: wn.exitText},
			)
		}
		for cIdx, svc := range wideServices {
			rowMetrics = append(rowMetrics, mkSvc(svc.id, svc.label, wn.cc, rIdx, cIdx, wn.dead))
		}
		wideUnlock.Nodes = append(wideUnlock.Nodes, model.NodeView{
			NodeID: fmt.Sprintf("wu%02d", rIdx+1), Name: wn.name, Protocol: wn.proto, Metrics: rowMetrics,
		})
	}
	wideUnlock.Page = model.NewPage(0, 50, len(wideUnlock.Nodes))
	views["matrix-unlock-wide"] = wideUnlock

	// 45-node realistic full report with GB/UK, KR, HK, JP, US, SG, TW + timeouts/failures + grouped topology
	full45 := model.ReportView{Title: "汐音测试报告", State: model.TaskPartial, BackendNames: backends, GeneratedAt: at}
	entryPools := []netinfo.Network{
		{Family: "IPv4", CIDR: "113.108.10.0/24", Country: "CN", ASN: 4134, Organization: "Chinanet"},
		{Family: "IPv4", CIDR: "203.0.113.0/24", Country: "HK", ASN: 4515, Organization: "HKT Limited"},
		{Family: "IPv4", CIDR: "198.51.100.0/24", Country: "SG", ASN: 4657, Organization: "StarHub"},
	}
	exitPools := []struct {
		code, label, org string
		asn              uint32
	}{
		{"HK", "香港", "PCCW Global", 3491},
		{"JP", "日本", "NTT Communications", 2914},
		{"KR", "韩国", "Korea Telecom", 4766},
		{"SG", "新加坡", "Singtel", 7473},
		{"US", "美国", "Cloudflare Inc.", 13335},
		{"UK", "英国", "BT Group", 2856},
		{"TW", "台湾", "Chunghwa Telecom", 3462},
	}
	for i := 0; i < 45; i++ {
		ep := exitPools[i%len(exitPools)]
		entry := entryPools[0]
		if i >= 30 && i < 40 {
			entry = entryPools[1]
		} else if i >= 40 {
			entry = entryPools[2]
		}
		exit := netinfo.Network{Family: "IPv4", CIDR: fmt.Sprintf("198.51.%d.0/24", 10+i%10), Country: netinfo.CanonicalCountry(ep.code), ASN: ep.asn, Organization: ep.org}
		nodeName := fmt.Sprintf("%s %s %02d · IEPL", netinfo.Flag(ep.code), ep.label, i+1)
		tcp := ms("latency.tcp", "TCP 延迟", float64(28+(i*23)%480))
		http := ms("latency.http", "HTTP 时延", float64(85+(i*41)%620))
		loss := model.MetricView{ItemID: "latency.loss", BackendID: "sh", Label: "丢包率", Unit: model.UnitPercent, Status: model.StatusSuccess, HasValue: true, Value: 0, DisplayValue: "0%"}
		dns := text("network.dns", "DNS 地区", netinfo.Region(ep.code), model.StatusSuccess)
		nf := text("service.netflix", "Netflix", "解锁 "+netinfo.Flag(ep.code)+" "+netinfo.CanonicalCountry(ep.code), model.StatusSuccess)
		gpt := text("service.chatgpt", "ChatGPT", "解锁 "+netinfo.Flag(ep.code)+" "+netinfo.CanonicalCountry(ep.code), model.StatusSuccess)
		exitM := model.MetricView{ItemID: "topology.exit_v4", BackendID: "sh", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exit}
		if i == 11 || i == 27 {
			tcp = model.MetricView{ItemID: "latency.tcp", BackendID: "sh", Label: "TCP 延迟", Status: model.StatusTimeout, Reason: "请求超时"}
			http = model.MetricView{ItemID: "latency.http", BackendID: "sh", Label: "HTTP 时延", Status: model.StatusTimeout, Reason: "请求超时"}
			loss = model.MetricView{ItemID: "latency.loss", BackendID: "sh", Label: "丢包率", Unit: model.UnitPercent, Status: model.StatusSuccess, HasValue: true, Value: 100, DisplayValue: "100%"}
			nf = text("service.netflix", "Netflix", "超时", model.StatusTimeout)
			gpt = text("service.chatgpt", "ChatGPT", "超时", model.StatusTimeout)
			exitM = model.MetricView{ItemID: "topology.exit_v4", BackendID: "sh", Label: "IPv4 出口", Status: model.StatusTimeout, Reason: "请求超时"}
		} else if i%7 == 2 {
			nf = text("service.netflix", "Netflix", "仅自制 "+netinfo.Flag(ep.code)+" "+netinfo.CanonicalCountry(ep.code), model.StatusPartial)
		} else if i%9 == 4 {
			gpt = text("service.chatgpt", "ChatGPT", "地区受限", model.StatusRestricted)
		}
		full45.Nodes = append(full45.Nodes, model.NodeView{
			NodeID:   fmt.Sprintf("n%02d", i+1),
			Name:     nodeName,
			Protocol: []string{"vless", "trojan", "ss", "hysteria2"}[i%4],
			Entrance: netinfo.Region(entry.Country) + fmt.Sprintf(" · AS%d", entry.ASN),
			Entries:  []netinfo.Network{entry},
			Metrics:  []model.MetricView{tcp, http, loss, dns, nf, gpt, exitM},
		})
	}
	full45.Page = model.NewPage(0, 50, len(full45.Nodes))
	views["matrix-45-topo"] = full45

	for _, theme := range model.ReportThemes() {
		for name, v := range views {
			data, err := RenderViewWithOptions(v, Options{Theme: theme, Footer: "2x HiDPI 预览样例"})
			if err != nil {
				t.Fatal(theme, name, err)
			}
			filename := fmt.Sprintf("png-%s-%s.png", theme, name)
			if err := os.WriteFile(filepath.Join(dir, filename), data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	// Additional style, speed unit, single-node table view, and watermark showcase PNGs.
	type showcaseSpec struct {
		name string
		view model.ReportView
		opts Options
	}
	singleWithMeta := views["single-speed"]
	singleWithMeta.Meta = &model.ReportMeta{
		AppVersion:        "v2.4.0",
		BackendVersions:   map[string]string{"sh": "4.8.0-shione"},
		ElapsedSeconds:    15.2,
		HasElapsed:        true,
		TotalTrafficBytes: 713 << 20,
		DownloadThreads:   4,
		UploadThreads:     4,
		PingCount:         3,
	}
	comparison := comparisonView()
	comparison.GeneratedAt = at
	sparse := model.ReportView{Title: defaultReportTitleZH, State: model.TaskCompleted, Page: model.NewPage(0, 50, 1), GeneratedAt: at,
		BackendNames: backends, Nodes: []model.NodeView{{Name: "香港 · 样本缺段", Protocol: "vless", Metrics: []model.MetricView{
			{ItemID: "bandwidth.download", BackendID: "sh", Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 80,
				Samples: []model.Sample{{Offset: time.Second, Value: 40}, {Offset: 2 * time.Second, Value: 80}, {Offset: 7 * time.Second, Value: 120}}},
			{ItemID: "bandwidth.upload", BackendID: "sh", Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 0,
				Samples: []model.Sample{{Offset: time.Second, Value: 0}}},
		}}}}
	failed := views["single-fail"]
	failed.Nodes = []model.NodeView{{Name: "东京 · 节点超时", Protocol: "vless", Metrics: []model.MetricView{
		fail("latency.tcp", "TCP 延迟", "context deadline exceeded"),
		fail("latency.http", "HTTP 时延", "context deadline exceeded"),
		fail("bandwidth.download", "下载速度", "target answered HTTP 403"),
	}}}
	partialWindow := sparse
	partialWindow.Nodes = []model.NodeView{{Name: "香港 · 末段 0.1s", Protocol: "vless", Metrics: []model.MetricView{
		{ItemID: "bandwidth.download", BackendID: "sh", Status: model.StatusSuccess, Unit: model.UnitMegabit, HasValue: true, Value: 32, Samples: []model.Sample{{Offset: time.Second, Value: 24}, {Offset: 1100 * time.Millisecond, Value: 112}}},
		{ItemID: "bandwidth.upload", BackendID: "sh", Status: model.StatusSuccess, Unit: model.UnitMegabit, HasValue: true, Value: 40, Samples: []model.Sample{{Offset: time.Second, Value: 40}, {Offset: 2 * time.Second, Value: 40}}, Stats: &model.Stats{Count: 2, Min: 40, Mean: 40, Peak: 40, Max: 40}},
	}}}
	singleComparison := comparison
	singleComparison.Page = model.NewPage(0, 1, 1)
	singleComparison.Nodes = []model.NodeView{{Name: "首尔 · 同名后端", Metrics: []model.MetricView{
		{ItemID: "latency.tcp", BackendID: "a", Status: model.StatusSuccess, Unit: model.UnitMillisecond, HasValue: true, Value: 12},
		{ItemID: "latency.tcp", BackendID: "b", Status: model.StatusFailed, Reason: "password: example-secret"},
	}}}
	topoPage := topoErr
	topoPage.Page = model.NewPage(1, len(topoPage.Nodes), len(topoPage.Nodes)*3)
	topoPage.Failure = &model.Failure{Message: "请求超时"}
	matrixPage := bwMatrix
	matrixPage.Page = model.NewPage(1, len(matrixPage.Nodes), len(matrixPage.Nodes)*3)
	classified := classifiedFailureResult()
	classifiedPage := model.NewPage(0, 10, len(classified.NodeOrder))
	showcases := []showcaseSpec{
		{"showcase-known-exit-causes", BuildView(classified, classifiedPage, Options{}), Options{ViewMode: model.ReportViewTopology}},
		{"showcase-known-download-en", BuildView(classified, classifiedPage, Options{Lang: "en"}), Options{Lang: "en", ViewMode: model.ReportViewMatrix}},
		{"showcase-partial-window", partialWindow, Options{Theme: model.ReportThemeLight}},
		{"showcase-single-backends", singleComparison, Options{Theme: model.ReportThemeDark}},
		{"showcase-topology-continuation", topoPage, Options{Theme: model.ReportThemeLight}},
		{"showcase-matrix-continuation", matrixPage, Options{Theme: model.ReportThemeLight}},
		{"showcase-comparison", comparison, Options{Theme: model.ReportThemeLight}},
		{"showcase-speed-sparse", sparse, Options{Theme: model.ReportThemeDark, ScaleTiers: model.ScaleTiersFine}},
		{"showcase-failure-grouped", failed, Options{Theme: model.ReportThemeLight}},
		{"showcase-bw-light-modern-mbs", bwMatrix, Options{Theme: model.ReportThemeLight, Style: model.ReportStyleModern, SpeedUnit: model.SpeedUnitMBs}},
		{"showcase-bw-light-classic-mbs", bwMatrix, Options{Theme: model.ReportThemeLight, Style: model.ReportStyleClassic, SpeedUnit: model.SpeedUnitMBs, WatermarkEnabled: boolPtr(true), WatermarkText: "Shione UID:1024", WatermarkOpacity: 12}},
		{"showcase-bw-light-minimal-mbs", bwMatrix, Options{Theme: model.ReportThemeLight, Style: model.ReportStyleMinimal, SpeedUnit: model.SpeedUnitMBs}},
		{"showcase-bw-dark-modern-mbps", bwMatrix, Options{Theme: model.ReportThemeDark, Style: model.ReportStyleModern, SpeedUnit: model.SpeedUnitMbps}},
		{"showcase-bw-dark-classic-mbs", bwMatrix, Options{Theme: model.ReportThemeDark, Style: model.ReportStyleClassic, SpeedUnit: model.SpeedUnitMBs}},
		{"showcase-bw-ocean-modern-mbs", bwMatrix, Options{Theme: model.ReportThemeOcean, Style: model.ReportStyleModern, SpeedUnit: model.SpeedUnitMBs}},
		{"showcase-bw-paper-classic-mbs", bwMatrix, Options{Theme: model.ReportThemePaper, Style: model.ReportStyleClassic, SpeedUnit: model.SpeedUnitMBs}},
		{"showcase-single-card-light", singleWithMeta, Options{Theme: model.ReportThemeLight, Style: model.ReportStyleModern, SpeedUnit: model.SpeedUnitMBs, SingleNodeView: model.SingleNodeViewCard}},
		{"showcase-single-card-dark", singleWithMeta, Options{Theme: model.ReportThemeDark, Style: model.ReportStyleModern, SpeedUnit: model.SpeedUnitMBs, SingleNodeView: model.SingleNodeViewCard}},
		{"showcase-single-table-classic", singleWithMeta, Options{Theme: model.ReportThemeLight, Style: model.ReportStyleClassic, SpeedUnit: model.SpeedUnitMBs, SingleNodeView: model.SingleNodeViewTable}},
		{"showcase-single-table-modern-en", singleWithMeta, Options{Theme: model.ReportThemeDark, Style: model.ReportStyleModern, SpeedUnit: model.SpeedUnitMbps, SingleNodeView: model.SingleNodeViewTable, Lang: model.ReportLangEN}},
		{"showcase-topology-light-modern", topo, Options{Theme: model.ReportThemeLight, Style: model.ReportStyleModern}},
		{"showcase-topology-dark-modern", topo, Options{Theme: model.ReportThemeDark, Style: model.ReportStyleModern}},
		{"png-light-single-speed-rose", singleWithMeta, Options{Theme: model.ReportThemeLight, Style: model.ReportStyleModern, SpeedUnit: model.SpeedUnitMBs, LatencyColor: model.MonoColorEmerald, SpeedColor: model.MonoColorRose, SingleNodeView: model.SingleNodeViewCard}},
		{"showcase-topology-errors-classic", topoErr, Options{Theme: model.ReportThemeLight, Style: model.ReportStyleClassic}},
		{"showcase-topology-errors-minimal", topoErr, Options{Theme: model.ReportThemeLight, Style: model.ReportStyleMinimal}},
		{"showcase-unlock-wide-classic", wideUnlock, Options{Theme: model.ReportThemeLight, Style: model.ReportStyleClassic}},
		{"showcase-unlock-wide-minimal", wideUnlock, Options{Theme: model.ReportThemeLight, Style: model.ReportStyleMinimal}},
	}
	for _, sc := range showcases {
		data, err := RenderViewWithOptions(sc.view, sc.opts)
		if err != nil {
			t.Fatalf("%s: %v", sc.name, err)
		}
		if err := os.WriteFile(filepath.Join(dir, sc.name+".png"), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
