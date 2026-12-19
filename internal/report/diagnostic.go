package report

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/model"
)

const (
	routeItem       = "diagnostics.route"
	diagnosticWidth = 924
	hopChunk        = 24
	diagnosticRowH  = 27
)

// Render the public projection even for a direct owner export. Never use
// operator-supplied aliases or addresses as report labels.
func reportObservation(raw *diagnostics.Observation) *diagnostics.Observation {
	if raw == nil {
		return nil
	}
	if safe := raw.Public(); safe != nil {
		return safe
	}
	// Keep independently valid segments if one upstream report is malformed.
	if !diagnostics.Route(raw.Mode) {
		return nil
	}
	out := &diagnostics.Observation{Mode: raw.Mode}
	for _, s := range raw.Segments {
		single := diagnostics.Observation{Mode: raw.Mode, Segments: []diagnostics.Segment{s}}
		if clean := single.Public(); clean != nil {
			out.Segments = append(out.Segments, clean.Segments[0])
		}
	}
	return out
}

type diagnosticText bool

func (en diagnosticText) pick(zh, english string) string {
	if en {
		return english
	}
	return zh
}

func diagNumber(value *float64) string {
	if value == nil || !validMeasurementValue(*value) {
		return "—"
	}
	return strconv.FormatFloat(*value, 'f', 1, 64)
}

func diagTime(value *float64) string {
	n := diagNumber(value)
	if n == "—" {
		return n
	}
	return n + " ms"
}

type diagnosticFact struct{ label, value string }
type diagnosticBlock struct {
	title, context, outcome, note string
	facts                         []diagnosticFact
	columns                       []string
	rows                          [][]string
	destination                   int
	tone                          model.MeasurementStatus
}

func (b diagnosticBlock) height() int {
	h := 74
	if len(b.facts) > 0 {
		h += 54
	}
	if len(b.columns) > 0 {
		h += (len(b.rows) + 1) * diagnosticRowH
	}
	if b.note != "" {
		h += 33
	}
	return h
}

func (en diagnosticText) segmentState(s diagnostics.Segment) string {
	switch s.State {
	case "timeout":
		return en.pick("探测超时", "Timed out")
	case "canceled":
		return en.pick("探测已取消", "Canceled")
	case "unauthorized_entry":
		return en.pick("入口未获授权", "Entry not authorized")
	case "unauthorized_target":
		return en.pick("目标未获授权", "Target not authorized")
	case "probe_unavailable":
		return en.pick("出口探针不可用", "Exit probe unavailable")
	case "mtr_unavailable":
		return en.pick("未安装 MTR 或不可用", "MTR unavailable")
	case "mtr_failed":
		return en.pick("MTR 执行失败", "MTR failed")
	case "permission_denied":
		return en.pick("探测权限不足", "Insufficient permissions")
	case "json_unavailable":
		return en.pick("工具不支持 JSON 报告", "JSON output unsupported")
	case "invalid_report":
		return en.pick("观测格式无效", "Invalid observation")
	case "no_destination_reply":
		return en.pick("本次未收到终点响应", "No destination reply observed")
	case "reached":
		if s.Destination != nil {
			return en.pick("终点已响应", "Destination replied")
		}
	}
	return en.pick("未取得该段观测", "Segment unavailable")
}

func replyCount(h diagnostics.Hop) string {
	if h.Received == nil {
		return "—"
	}
	return strconv.Itoa(*h.Received)
}

func missedPct(h diagnostics.Hop) string {
	if h.Loss == nil || !validMeasurementValue(*h.Loss) || *h.Loss > 100 {
		return "—"
	}
	return strconv.FormatFloat(math.Round(*h.Loss*10)/10, 'f', -1, 64) + "%"
}

func (en diagnosticText) routeBlocks(s diagnostics.Segment, trace bool, node, backend int) []diagnosticBlock {
	// The ordinal identifies the reporting backend within the page.
	source := fmt.Sprintf(en.pick("节点 #%d   ·   入口段   后端 %d → 授权入口", "Node #%d   ·   Entry   Backend %d → Authorized entry"), node, backend)
	scope := en.pick("仅观测后端至入口的路径", "Backend to entry only")
	if s.Candidate {
		source += en.pick("（候选）", " (candidate)")
		scope = en.pick("候选入口可能与业务连接使用的地址不同", "The candidate may differ from the entry used by the proxy connection")
	}
	if s.Side == "exit" {
		source = fmt.Sprintf(en.pick("节点 #%d   ·   出口段   出口探针 %d → 预设目标 %d", "Node #%d   ·   Exit   Probe %d → Preset target %d"), node, backend, backend)
		scope = en.pick("仅代表探针所在网络，不代表隧道内部或回程", "Probe network only, excluding the tunnel and return path")
	}
	protocol := strings.ToUpper(s.Protocol)
	if protocol != "" && s.Protocol != "icmp" && s.Port > 0 {
		protocol += fmt.Sprintf(" / %d", s.Port)
	}
	conditions := []string{}
	if s.Family == 4 || s.Family == 6 {
		conditions = append(conditions, fmt.Sprintf("IPv%d", s.Family))
	}
	if protocol != "" {
		conditions = append(conditions, protocol)
	}
	if s.Started > 0 {
		conditions = append(conditions, time.Unix(s.Started, 0).UTC().Format("2006-01-02 15:04:05 UTC"))
	}
	rounds := "—"
	if s.Requested > 0 {
		rounds = strconv.Itoa(s.Requested)
	}
	if trace {
		conditions = append(conditions, en.pick("单次快照", "Single snapshot"))
	}
	if s.Requested > 0 || s.Rounds > 0 {
		conditions = append(conditions, fmt.Sprintf(en.pick("实际 / 计划 %d / %s 轮", "Observed / planned %d / %s rounds"), s.Rounds, rounds))
	} else {
		conditions = append(conditions, en.pick("未记录探测轮次", "No round data"))
	}
	b := diagnosticBlock{title: source, context: strings.Join(conditions, "    ·    "), outcome: en.segmentState(s), note: scope, tone: model.StatusUnknown}
	d := s.Destination
	if s.State == "reached" && d != nil {
		b.tone = model.StatusSuccess
		if d.Received != nil && *d.Received < d.Sent {
			b.tone = model.StatusPartial
			b.outcome = en.pick("终点部分响应", "Partial destination replies")
		}
	} else if s.State != "no_destination_reply" && s.State != "canceled" {
		b.tone = model.StatusFailed
	}
	if s.Rounds < s.Requested && s.Rounds > 0 {
		b.tone = model.StatusPartial
	}
	if d != nil || len(s.Hops) > 0 {
		sent, received, loss, avg := "—", "—", "—", "—"
		if d != nil {
			sent = strconv.Itoa(d.Sent)
			received = replyCount(*d)
			loss = missedPct(*d)
			if d.Received != nil && *d.Received > 0 {
				avg = diagTime(d.Avg)
			}
			if s.State != "reached" {
				b.outcome += " · " + en.pick("终点已响应", "Destination replied")
			}
			b.outcome += fmt.Sprintf(en.pick(" · 第 %d 跳", " · Hop %d"), d.Number)
		} else if s.State == "timeout" || s.State == "canceled" {
			b.outcome += " · " + en.pick("未记录终点响应", "No recorded destination reply")
		}
		b.facts = []diagnosticFact{{en.pick("终点发送", "Sent to destination"), sent}, {en.pick("终点响应", "Destination replies"), received}}
		if !trace {
			b.facts = append(b.facts, diagnosticFact{en.pick("终点未响应", "Unanswered"), loss})
		}
		b.facts = append(b.facts, diagnosticFact{en.pick("终点平均 RTT", "Destination avg RTT"), avg})
	}
	if len(s.Hops) == 0 {
		return []diagnosticBlock{b}
	}
	b.columns = []string{en.pick("跳号", "Hop"), en.pick("应答标识", "Responder"), en.pick("发送", "Sent"), en.pick("响应", "Replies")}
	if !trace {
		b.columns = append(b.columns, en.pick("未响应", "No reply"))
	}
	b.columns = append(b.columns, en.pick("最近 ms", "Last ms"), en.pick("平均 ms", "Avg ms"), en.pick("最佳 ms", "Best ms"), en.pick("最差 ms", "Worst ms"), en.pick("标准差 ms", "Std dev ms"))
	var rows [][]string
	for _, h := range s.Hops {
		row := []string{strconv.Itoa(h.Number), "—", strconv.Itoa(h.Sent), replyCount(h)}
		if len(h.Responders) > 0 {
			row[1] = strings.Join(h.Responders[:min(len(h.Responders), 2)], " / ")
		}
		if !trace {
			row = append(row, missedPct(h))
		}
		for _, v := range []*float64{h.Last, h.Avg, h.Best, h.Worst, h.StdDev} {
			value := "—"
			if h.Received != nil && *h.Received > 0 {
				value = diagNumber(v)
			}
			row = append(row, value)
		}
		rows = append(rows, row)
		if d != nil && h.Number == d.Number && slices.Equal(h.Responders, d.Responders) {
			b.destination = len(rows)
		}
		// More than two responder aliases may not fit. Keep the same TTL
		// without repeating a shared sample as independent measurements.
		for i := 2; i < len(h.Responders); i += 2 {
			extra := make([]string, len(row))
			extra[0] = row[0]
			extra[1] = strings.Join(h.Responders[i:min(i+2, len(h.Responders))], " / ")
			rows = append(rows, extra)
		}
		if d != nil && h.Number < d.Number && h.Received != nil && *h.Received < h.Sent {
			b.note = scope + en.pick("。中间跳可能限制回复，不能据此认定链路丢包。", " · Intermediate replies may be rate limited.")
		}
	}
	var blocks []diagnosticBlock
	for start := 0; start < len(rows); start += hopChunk {
		part := b
		part.rows = rows[start:min(start+hopChunk, len(rows))]
		part.destination = b.destination - start
		if len(rows) > hopChunk {
			part.context += fmt.Sprintf(en.pick("    ·    分表 %d/%d", "    ·    Table %d/%d"), 1+start/hopChunk, (len(rows)+hopChunk-1)/hopChunk)
		}
		blocks = append(blocks, part)
	}
	return blocks
}

func (en diagnosticText) appBlock(m model.MetricView, o *diagnostics.Observation, node, backend int, unit string) diagnosticBlock {
	title := fmt.Sprintf(en.pick("节点 #%d   ·   后端 %d 经节点 → 受控服务", "Node #%d   ·   Backend %d via proxy → Controlled service"), node, backend)
	b := diagnosticBlock{title: title, tone: m.Status}
	switch o.Mode {
	case diagnostics.Stability:
		b.context = en.pick("TCP 握手稳定性   ·   相邻有效 RTT 绝对差均值，超时前后不跨段计算", "TCP stability   ·   Mean absolute RTT change between adjacent successful samples")
		if d := o.Idle; d != nil {
			variation := diagTime(d.Variation)
			if d.Variation == nil || d.Count < 2 {
				variation = en.pick("样本不足", "Insufficient data")
			}
			b.facts = []diagnosticFact{{en.pick("有效", "Valid"), strconv.Itoa(d.Count)}, {en.pick("超时", "Timeouts"), strconv.Itoa(d.Timeouts)}, {en.pick("失败", "Failed"), strconv.Itoa(d.Failed)}, {en.pick("中位数", "Median"), diagTime(d.Median)}, {"P95", diagTime(d.P95)}, {en.pick("相邻波动", "Variation"), variation}}
		}
	case diagnostics.Loaded:
		direction := en.pick("下载中", "Downloading")
		if m.ItemID == "bandwidth.upload" {
			direction = en.pick("上传中", "Uploading")
		}
		b.context = direction + "   ·   " + en.pick("同节点、同目标 TCP 握手", "Same node and TCP target")
		if m.HasValue && validMeasurementValue(m.Value) && m.Status == model.StatusSuccess {
			b.context += "   ·   " + en.pick("均速 ", "Mean speed ") + formatSpeed(m.Value, unit)
			if pk, ok := extractPeakSpeedMbps(m); ok {
				b.context += "   ·   " + en.pick("峰值 ", "Peak ") + formatSpeed(pk, unit)
			}
		}
		record := func(d *diagnostics.Distribution) (string, string) {
			if d == nil {
				return "—", "—"
			}
			return diagTime(d.Median), fmt.Sprintf("%d / %d / %d", d.Count, d.Timeouts, d.Failed)
		}
		idle, baseCounts := record(o.Idle)
		load, loadCounts := record(o.Load)
		delta := "—"
		b.note = en.pick("缺少可比基线或负载样本不足，不计算增量", "No comparable baseline or insufficient load samples for a delta")
		if o.Idle != nil && o.Load != nil && o.Idle.Count > 0 && o.Load.Count >= 2 && o.Idle.Median != nil && o.Load.Median != nil && o.Delta != nil && !math.IsNaN(*o.Delta) && !math.IsInf(*o.Delta, 0) {
			delta = fmt.Sprintf("%+.1f ms", *o.Delta)
			b.note = ""
		}
		counts := en.pick("有效 / 超时 / 失败", "Valid / timeout / fail")
		b.facts = []diagnosticFact{{en.pick("空闲中位数", "Idle median"), idle}, {counts, baseCounts}, {direction + en.pick("中位数", " median"), load}, {counts, loadCounts}, {en.pick("延迟增量", "Change"), delta}}
	case diagnostics.HTTP:
		b.context = en.pick("首次请求", "First request")
		if o.HTTPStatus >= 100 && o.HTTPStatus < 600 {
			b.context += fmt.Sprintf(" HTTP %d", o.HTTPStatus)
		}
		b.context += en.pick("   ·   整组结果 ", "   ·   Overall ") + StatusLabelLang(m.Status, en.pick("zh", "en"))
		b.context += en.pick("   ·   获取连接可能包含 DNS 和 TLS，各阶段不累加", "   ·   Connection may include DNS and TLS. Phases are not additive.")
		// Only the first request is traced. Its result and color must not
		// inherit the aggregate status of subsequent attempts.
		switch o.HTTPState {
		case "complete":
			b.outcome, b.tone = en.pick("请求完成", "Completed"), model.StatusSuccess
		case "redirect":
			b.outcome, b.tone = en.pick("重定向", "Redirect"), model.StatusPartial
		case "restricted":
			b.outcome, b.tone = en.pick("请求受限", "Restricted"), model.StatusRestricted
		case "failed":
			b.outcome, b.tone = en.pick("请求失败", "Failed"), model.StatusFailed
		default:
			b.outcome, b.tone = en.pick("阶段不可见", "Not observable"), model.StatusUnknown
		}
		keys := []string{"dns", "connection", "tls", "wait", "ttfb"}
		names := []string{"DNS", en.pick("经节点获取连接", "Connection"), "TLS", en.pick("发完至首字节", "Response wait"), en.pick("首字节总耗时", "Total TTFB")}
		for i, key := range keys {
			value := "—"
			if v, ok := o.Phases[key]; ok {
				value = diagTime(&v)
			}
			b.facts = append(b.facts, diagnosticFact{names[i], value})
		}
		b.note = en.pick("— 表示该阶段不可见或未完成。代理端解析可能没有独立 DNS 耗时。", "— Unobserved or unfinished phase. Proxy-side DNS may not be separately visible.")
		if o.Reused {
			b.note = en.pick("连接复用   ·   ", "Connection reused   ·   ") + b.note
		}
	}
	return b
}
