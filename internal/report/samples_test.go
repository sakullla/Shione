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
				speed("bandwidth.download", "下载速度", 286.42, 10), speed("bandwidth.upload", "上传速度", 94.18, 10),
				ms("latency.tcp", "TCP 延迟", 38.4), ms("latency.http", "HTTP 时延", 121.7),
				{ItemID: "latency.loss", BackendID: "sh", Label: "RTT 丢包率", Unit: model.UnitPercent, Status: model.StatusSuccess, HasValue: true, Value: 0, DisplayValue: "0%"},
				text("topology.exit_ip", "出口 IP 与地区", "ExitIP: 203.0.113.8 Location: 🇭🇰 香港", model.StatusSuccess),
				{ItemID: "node.kernel", BackendID: "sh", Label: "内核版本", Status: model.StatusSuccess, DisplayValue: "mihomo v1.19.0"},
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
	topo := model.ReportView{Title: "汐音测试报告", State: model.TaskCompleted, BackendNames: backends, GeneratedAt: at}
	for i, name := range names[:5] {
		entry := netinfo.Network{Family: "IPv4", CIDR: fmt.Sprintf("203.0.%d.0/24", 110+i%2), Country: "HK", ASN: 4515, Organization: "HKT Limited"}
		exit := netinfo.Network{Family: "IPv4", CIDR: fmt.Sprintf("198.51.%d.0/24", 100+i), Country: []string{"JP", "SG", "US"}[i%3], ASN: 2914 + uint32(i), Organization: "NTT America"}
		topo.Nodes = append(topo.Nodes, model.NodeView{NodeID: fmt.Sprint(i), Name: name, Entries: []netinfo.Network{entry}, Metrics: []model.MetricView{
			{ItemID: "topology.exit_v4", BackendID: "sh", Label: "IPv4 出口", Status: model.StatusSuccess, Network: &exit},
		}})
	}
	topo.Page = model.NewPage(0, 50, len(topo.Nodes))
	views["topology"] = topo
	for _, theme := range []string{model.ReportThemeLight, model.ReportThemeDark} {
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
}
