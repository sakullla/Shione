package telegram

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

// Public cards and captions share one projection. Limit highlights to one
// node/backend pair and leave the full observations to authorized report pages.
func diagnosticSummaryLines(l lang, r model.ResultSet) []string {
	var lines []string
	var node, backend string
	var idle *diagnostics.Distribution
	for _, m := range r.Measurements {
		if m.Diagnostic == nil {
			continue
		}
		o := m.Diagnostic.Public()
		if o == nil || o.Mode == "" {
			continue
		}
		if len(lines) == 0 {
			node, backend = m.NodeID, m.BackendID
			label := tr(l, diagnosticLabels[o.Mode])
			if len(r.NodeOrder) > 1 || len(r.Backends) > 1 {
				label += " · " + trf(l, "节点 #%d · 后端 #%d · 其余见原图", slices.Index(r.NodeOrder, node)+1, slices.Index(r.Backends, backend)+1)
			}
			lines = append(lines, hb(label))
		}
		if node != m.NodeID || backend != m.BackendID {
			continue
		}
		switch o.Mode {
		case diagnostics.Stability:
			if d := o.Idle; d != nil {
				lines = append(lines, trf(l, "有效 %d · 超时 %d · 中位数 %s · P95 %s · 相邻波动 %s", d.Count, d.Timeouts, diagnosticMS(l, d.Median), diagnosticMS(l, d.P95), diagnosticMS(l, d.Variation)))
			}
		case diagnostics.Loaded:
			if o.Idle != nil {
				idle = o.Idle
			}
			if o.Idle != nil && o.Load != nil {
				dir := "↓"
				if m.Direction == model.DirectionUpload {
					dir = "↑"
				}
				lines = append(lines, dir+" "+trf(l, "空闲 %s → 负载 %s · 增量 %s", diagnosticMS(l, o.Idle.Median), diagnosticMS(l, o.Load.Median), diagnosticMS(l, o.Delta)))
			}
		case diagnostics.HTTP:
			state := tr(l, "首个请求")
			if o.HTTPStatus > 0 {
				state += fmt.Sprintf(" · HTTP %d", o.HTTPStatus)
			}
			switch o.HTTPState {
			case "redirect":
				state += " · " + tr(l, "重定向")
			case "restricted":
				state += " · " + tr(l, "访问受限")
			case "failed":
				state += " · " + tr(l, "请求失败，保留已测阶段")
			case "unobservable":
				state += " · " + tr(l, "不可见")
			case "complete":
				state += " · " + tr(l, "已完成")
			}
			lines = append(lines, state)
			var phases []string
			for _, phase := range []struct{ key, label string }{{"ttfb", "总首字节"}, {"connection", "连接"}, {"dns", "DNS"}, {"tls", "TLS"}, {"wait", "等待"}} {
				if v, ok := o.Phases[phase.key]; ok {
					phases = append(phases, tr(l, phase.label)+" "+diagnosticMS(l, &v))
				}
			}
			if len(phases) > 0 {
				lines = append(lines, strings.Join(phases, " · "))
			}
			if o.Reused {
				lines = append(lines, tr(l, "复用连接"))
			}

		default:
			for _, s := range o.Segments {
				lines = append(lines, segmentSummary(l, s, strings.HasPrefix(o.Mode, "trace_")))
			}
		}
	}
	if len(lines) == 0 {
		return nil
	}
	if len(lines) == 1 && idle != nil {
		lines = append(lines, trf(l, "空闲中位数 %s · 负载样本不足", diagnosticMS(l, idle.Median)))
	} else if len(lines) == 1 {
		lines = append(lines, tr(l, "样本不足"))
	}
	return lines
}

func diagnosticSummary(l lang, r model.ResultSet) string {
	lines := diagnosticSummaryLines(l, r)
	if len(lines) == 0 {
		return ""
	}
	return "\n" + strings.Join(lines, "\n")
}
func diagnosticMS(l lang, v *float64) string {
	if v == nil {
		return tr(l, "样本不足")
	}
	return fmt.Sprintf("%.1f ms", *v)
}
func segmentSummary(l lang, s diagnostics.Segment, snapshot bool) string {
	label := tr(l, "执行后端 → 授权入口")
	if s.Side == "exit" {
		label = tr(l, "出口探针 → 预设目标")
	} else if s.Candidate {
		label += " · " + tr(l, "候选入口")
	}
	h := s.Destination
	if h != nil {
		if h.Country != "" {
			region := netinfo.Region(h.Country)
			if l == langEN {
				region = netinfo.RegionEN(h.Country)
			}
			label += " · " + region
		}
		if h.ASN != 0 {
			label += fmt.Sprintf(" AS%d", h.ASN)
		}
	}
	label = hb(label) + "\n"
	if h == nil || h.Received == nil || h.Sent <= 0 {
		return label + diagnosticReason(l, s.State)
	}
	text := label + trf(l, "终点回复 %d/%d", *h.Received, h.Sent)
	if !snapshot {
		text += " · " + trf(l, "未响应 %.1f%%", 100*float64(h.Sent-*h.Received)/float64(h.Sent))
	}
	if rtt := h.RTT(); rtt != nil {
		text += fmt.Sprintf(" · RTT %.1f ms", *rtt)
	} else {
		text += " · RTT ?"
	}
	if s.State != "reached" {
		text += " · " + diagnosticReason(l, s.State)
	}
	if *h.Received == h.Sent && slices.ContainsFunc(s.Hops, func(mid diagnostics.Hop) bool {
		return mid.Number < h.Number && mid.Received != nil && *mid.Received < mid.Sent
	}) {
		text += "\n" + tr(l, "中间跳可能限制回复，终点本次未见丢失。")
	}
	return text
}
func (b *Bot) diagnosticNoteLines(ctx context.Context, l lang, actor, id string) []string {
	r, err := b.ctrl.Result(ctx, actor, id)
	if err != nil {
		return nil
	}
	return diagnosticSummaryLines(l, r.ResultSet)
}

func (b *Bot) diagnosticNote(ctx context.Context, l lang, actor, id string) string {
	lines := b.diagnosticNoteLines(ctx, l, actor, id)
	if len(lines) == 0 {
		return ""
	}
	return "\n<blockquote>" + strings.Join(lines, "\n") + "</blockquote>"
}
