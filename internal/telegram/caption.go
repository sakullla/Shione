package telegram

import (
	"fmt"
	"math"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
)

// Captions travel with photos, including forwarded pages. Summarize only
// numerical results and categories. Never copy node names, hosts or errors.
func reportOverview(l lang, r model.ResultSet, unit string) (string, string) {
	var dl, ul captionSpeed
	var lowest float64
	var latency, hasLatency, topology, speed bool
	var unlocked, services, failed int
	for _, m := range r.Measurements {
		if m.Status == model.StatusFailed || m.Status == model.StatusTimeout {
			failed++
		}
		switch {
		case m.Kind == model.MetricDownload || m.ItemID == "bandwidth.download":
			speed = true
			dl.observe(m)
		case m.Kind == model.MetricUpload || m.ItemID == "bandwidth.upload":
			speed = true
			ul.observe(m)
		case m.Kind == model.MetricLatency || m.Kind == model.MetricHTTP || m.Unit == model.UnitMillisecond:
			latency = true
			if m.Status == model.StatusSuccess && m.HasValue && validCaptionNumber(m.Value) && (!hasLatency || m.Value < lowest) {
				lowest, hasLatency = m.Value, true
			}
		case strings.HasPrefix(m.ItemID, "service."):
			services++
			if m.UnlockLevel() == model.UnlockFull {
				unlocked++
			}
		case m.Kind == model.MetricTopology || strings.HasPrefix(m.ItemID, "topology."):
			topology = true
		}
	}
	title := tr(l, "节点测试")
	switch {
	case speed:
		title = tr(l, "带宽测速")
	case services > 0:
		title = tr(l, "服务解锁")
	case latency:
		title = tr(l, "延迟测试")
	case topology:
		title = tr(l, "网络拓扑")
	}
	var parts []string
	if hasLatency {
		parts = append(parts, trf(l, "最低延迟 %.1f ms", lowest))
	}
	for _, direction := range []struct {
		icon  string
		speed captionSpeed
	}{{"↓", dl}, {"↑", ul}} {
		if s := direction.speed.label(l, unit); s != "" {
			parts = append(parts, direction.icon+" "+s)
		}
	}
	if services > 0 {
		parts = append(parts, trf(l, "完整解锁 %d/%d 项", unlocked, services))
	}
	if failed > 0 {
		parts = append(parts, trf(l, "失败或超时 %d 项", failed))
	}
	return title, strings.Join(parts, " · ")
}

type captionSpeed struct {
	maxAvg, maxPeak float64
	hasAvg, hasPeak bool
}

func validCaptionNumber(v float64) bool {
	return v >= 0 && !math.IsNaN(v) && !math.IsInf(v, 0)
}

func (s *captionSpeed) observe(m model.Measurement) {
	if m.Status != model.StatusSuccess {
		return
	}
	if m.HasValue && validCaptionNumber(m.Value) {
		s.maxAvg, s.hasAvg = max(s.maxAvg, m.Value), true
	}
	// A legacy average alone is not a sampled peak.
	if m.Stats != nil {
		for _, value := range []float64{m.Stats.Peak, m.Stats.Max} {
			if value > 0 && validCaptionNumber(value) {
				s.maxPeak, s.hasPeak = max(s.maxPeak, value), true
				return
			}
		}
	}
	for _, sample := range m.Samples {
		if validCaptionNumber(sample.Value) {
			s.maxPeak, s.hasPeak = max(s.maxPeak, sample.Value), true
		}
	}
}

func (s captionSpeed) label(l lang, unit string) string {
	value := func(mbps float64) string {
		if unit == model.SpeedUnitMBs {
			mbps /= 8
		}
		// Keep even unusual values bounded by Telegram's caption limit.
		if mbps >= 1e6 {
			return fmt.Sprintf("%.4g", mbps)
		}
		return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", mbps), "0"), ".")
	}
	var labels []string
	if s.hasAvg {
		labels = append(labels, trf(l, "最高均速 %s", value(s.maxAvg)))
	}
	if s.hasPeak {
		labels = append(labels, trf(l, "采样峰值 %s", value(s.maxPeak)))
	}
	if len(labels) == 0 {
		return ""
	}
	return strings.Join(labels, " / ") + " " + unit
}
