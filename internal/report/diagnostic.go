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
	"github.com/tideecho/tideecho/internal/netinfo"
)

const (
	routeItem         = "diagnostics.route"
	diagnosticWidth   = 960
	hopChunk          = 24
	diagnosticRowH    = 44
	diagnosticHeaderH = 34
)

// Render the public projection even for a direct owner export. Never leak
// raw entry IP addresses, internal probe tokens/URLs, condition fingerprints,
// or operator-supplied private target aliases onto the PNG.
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

type pathStep struct {
	tag  string
	text string
}

type diagnosticChart struct {
	kind    string // "http" | "loaded" | "stability"
	primary int
	bars    []int
	counts  []int
}

type diagnosticBlock struct {
	chart *diagnosticChart

	ordinal      int
	nodeName     string
	protocol     string
	backendName  string
	segmentKind  string // "entry" | "exit" | ""
	segmentBadge string
	candidate    bool
	dualSegment  bool
	pathSteps    []pathStep

	title, context, outcome, note string
	compactReason                 string
	compactEmpty                  bool
	facts                         []diagnosticFact
	en                            diagnosticText
	trace                         bool
	peak                          float64
	endpoint                      string
	endpointLoss                  *float64
	endpointRTT                   *float64
	primaryVal                    *float64
	deltaVal                      *float64
	rows                          []routeRow
	destination                   int
	tone                          model.MeasurementStatus
}

func (b diagnosticBlock) hasPathFlow() bool {
	return len(b.pathSteps) > 0
}

func (b diagnosticBlock) height() int {
	// Header row (42) + optional path flow strip (34) + top/bottom padding
	h := 50
	if b.hasPathFlow() {
		h += 38
	}
	if b.context != "" {
		h += 24
	}
	if b.compactEmpty {
		if b.compactReason != "" {
			h += 38
		} else {
			h += 12
		}
		return h
	}
	if b.chart != nil {
		switch b.chart.kind {
		case "stability":
			h += 136
		case "loaded":
			h += 122
		default: // "http"
			barsH := max(108, len(b.chart.bars)*29+14)
			h += barsH + 10
			if b.note != "" {
				h += 28
			}
		}
		return h
	}
	if b.endpoint != "" || len(b.facts) > 0 {
		h += 70
	}
	if len(b.rows) > 0 {
		h += len(b.rows)*diagnosticRowH + diagnosticHeaderH + 8
	}
	if b.note != "" {
		h += 32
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
		return en.pick("本次未收到终点响应", "No destination reply")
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

type routeRow struct {
	hop          diagnostics.Hop
	aliases      string
	continuation bool
}

func (en diagnosticText) location(h diagnostics.Hop) string {
	if h.Received != nil && *h.Received == 0 {
		return en.pick("未响应", "No reply")
	}
	if h.Private {
		return en.pick("私有网络", "Private network")
	}
	if h.Country == "" {
		return en.pick("地区未知", "Unknown region")
	}
	if en {
		return netinfo.RegionEN(h.Country)
	}
	return netinfo.Region(h.Country)
}

func displayNodeLabel(en diagnosticText, ordinal int, nodeName string) string {
	clean := strings.TrimSpace(nodeName)
	if clean == "" || clean == "#"+strconv.Itoa(ordinal) {
		return fmt.Sprintf(en.pick("节点 #%d", "Node #%d"), ordinal)
	}
	return clean
}

func displayBackendLabel(en diagnosticText, backendIdx int, backendName string) string {
	clean := strings.TrimSpace(backendName)
	if clean == "" {
		return fmt.Sprintf(en.pick("后端 %d", "Backend %d"), backendIdx)
	}
	return clean
}

func (en diagnosticText) routeBlocks(s diagnostics.Segment, trace, dualSegment bool, ordinal int, nodeName, protocol string, backendIdx int, backendName string) []diagnosticBlock {
	nodeLabel := displayNodeLabel(en, ordinal, nodeName)
	backendLabel := displayBackendLabel(en, backendIdx, backendName)

	protocolStr := strings.ToUpper(s.Protocol)
	if protocolStr != "" && s.Protocol != "icmp" && s.Port > 0 {
		protocolStr += fmt.Sprintf("/%d", s.Port)
	}
	var specParts []string
	if s.Family == 4 || s.Family == 6 {
		specParts = append(specParts, fmt.Sprintf("IPv%d", s.Family))
	}
	if protocolStr != "" {
		specParts = append(specParts, protocolStr)
	}
	roundsShort := ""
	rounds := "—"
	if s.Requested > 0 {
		rounds = strconv.Itoa(s.Requested)
	}
	if s.Requested > 0 && s.Rounds == s.Requested {
		roundsShort = fmt.Sprintf(en.pick("%d 轮", "%d rounds"), s.Rounds)
	} else if s.Requested > 0 || s.Rounds > 0 {
		roundsShort = fmt.Sprintf(en.pick("实际/计划 %d/%s 轮", "%d/%s rounds"), s.Rounds, rounds)
	} else {
		roundsShort = en.pick("未记录轮次", "No round data")
	}
	if roundsShort != "" {
		specParts = append(specParts, roundsShort)
	}
	probeSpec := strings.Join(specParts, " · ")

	var conditions []string
	if s.Family == 4 || s.Family == 6 {
		conditions = append(conditions, fmt.Sprintf("IPv%d", s.Family))
	}
	if protocolStr != "" {
		conditions = append(conditions, protocolStr)
	}
	if s.Started > 0 {
		conditions = append(conditions, time.Unix(s.Started, 0).UTC().Format("2006-01-02 15:04:05 UTC"))
	}
	if s.Requested > 0 && s.Rounds == s.Requested {
		conditions = append(conditions, fmt.Sprintf(en.pick("%d 轮", "%d rounds"), s.Rounds))
	} else if s.Requested > 0 || s.Rounds > 0 {
		conditions = append(conditions, fmt.Sprintf(en.pick("实际 / 计划 %d / %s 轮", "Observed / planned %d / %s rounds"), s.Rounds, rounds))
	} else {
		conditions = append(conditions, en.pick("未记录探测轮次", "No round data"))
	}

	destEndpoint := ""
	if d := s.Destination; d != nil && d.Received != nil && *d.Received > 0 {
		destEndpoint = en.location(*d)
		if d.ASN > 0 {
			destEndpoint += fmt.Sprintf("  AS%d", d.ASN)
		}
	}

	var segBadge string
	var steps []pathStep
	var sourceTitle string
	if s.Side == "exit" {
		segBadge = en.pick("出口段", "Exit segment")
		destText := en.pick("预设诊断目标", "Preset diagnostic target")
		if destEndpoint != "" {
			destText += " · " + destEndpoint
		}
		steps = []pathStep{
			{tag: en.pick("起点", "From"), text: fmt.Sprintf(en.pick("出口探针 (%s)", "Exit probe (%s)"), backendLabel)},
			{tag: en.pick("探测", "Probe"), text: probeSpec},
			{tag: en.pick("终点", "To"), text: destText},
		}
		sourceTitle = fmt.Sprintf(en.pick("节点 #%d · %s · 出口探针 (%s) → 预设目标", "Node #%d · %s · Exit probe (%s) → Preset target"), ordinal, nodeLabel, backendLabel)
	} else {
		segBadge = en.pick("入口段", "Entry segment")
		destText := en.pick("节点公网入口", "Node entry")
		if s.Candidate {
			destText = en.pick("候选节点入口", "Candidate entry")
		}
		if destEndpoint != "" {
			destText += " · " + destEndpoint
		}
		steps = []pathStep{
			{tag: en.pick("起点", "From"), text: backendLabel},
			{tag: en.pick("探测", "Probe"), text: probeSpec},
			{tag: en.pick("终点", "To"), text: destText},
		}
		sourceTitle = fmt.Sprintf(en.pick("节点 #%d · %s · %s → 授权入口", "Node #%d · %s · %s → Authorized entry"), ordinal, nodeLabel, backendLabel)
		if s.Candidate {
			sourceTitle += en.pick("（候选）", " (candidate)")
		}
	}

	b := diagnosticBlock{
		en:           en,
		trace:        trace,
		ordinal:      ordinal,
		nodeName:     nodeLabel,
		protocol:     strings.ToUpper(strings.TrimSpace(protocol)),
		backendName:  backendLabel,
		segmentKind:  s.Side,
		segmentBadge: segBadge,
		candidate:    s.Candidate,
		dualSegment:  dualSegment,
		pathSteps:    steps,
		title:        sourceTitle,
		context:      strings.Join(conditions, "   ·   "),
		outcome:      en.segmentState(s),
		tone:         model.StatusUnknown,
	}

	d := s.Destination
	if s.State == "reached" && d != nil {
		b.tone = model.StatusSuccess
		if d.Received != nil && *d.Received < d.Sent {
			b.tone = model.StatusPartial
			b.outcome = en.pick("终点部分响应", "Partial replies")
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
			if d.Loss != nil && validMeasurementValue(*d.Loss) {
				lv := *d.Loss
				b.endpointLoss = &lv
			}
			if d.Received != nil && *d.Received > 0 {
				if rtt := d.RTT(); rtt != nil && validMeasurementValue(*rtt) {
					rv := *rtt
					b.endpointRTT = &rv
					b.primaryVal = &rv
				}
				avg = diagTime(d.RTT())
				b.endpoint = destEndpoint
			}
			if s.State != "reached" {
				b.outcome += " · " + en.pick("终点已响应", "Replied")
			}
			b.outcome += fmt.Sprintf(en.pick(" · 第 %d 跳", " · Hop %d"), d.Number)
		} else if s.State == "timeout" || s.State == "canceled" {
			b.outcome += " · " + en.pick("未记录终点响应", "No destination reply")
		}
		b.facts = []diagnosticFact{
			{en.pick("终点发送", "Sent"), sent},
			{en.pick("终点响应", "Replies"), received},
		}
		if !trace {
			b.facts = append(b.facts, diagnosticFact{en.pick("终点未响应", "Unanswered"), loss})
		}
		b.facts = append(b.facts, diagnosticFact{en.pick("终点平均 RTT", "Avg RTT"), avg})
	}

	if len(s.Hops) == 0 {
		b.compactEmpty = true
		b.compactReason = b.outcome
		if s.State == "probe_unavailable" {
			b.compactReason = en.pick("出口探针离线或未绑定，该段未产生逐跳观测；入口段与代理应用测试不受影响。", "Exit probe offline or unbound; no hops recorded for this segment.")
		} else if s.State == "unauthorized_entry" {
			b.compactReason = en.pick("节点入口未命中管理员授权白名单，已跳过发包探测。", "Node entry is not in the authorized allowlist; probing skipped.")
		}
		return []diagnosticBlock{b}
	}

	var rows []routeRow
	hasIntermediateLimit := false
	for _, h := range s.Hops {
		if d != nil && h.Number == d.Number && slices.Equal(h.Responders, d.Responders) {
			b.destination = len(rows) + 1
		}
		for _, v := range []*float64{h.Worst, h.RTT()} {
			if v != nil && validMeasurementValue(*v) {
				b.peak = max(b.peak, *v)
			}
		}
		// Wrap responder aliases without counting a shared observation twice.
		for i := 0; i < max(1, len(h.Responders)); i += 2 {
			aliases := strings.Join(h.Responders[i:min(i+2, len(h.Responders))], " / ")
			rows = append(rows, routeRow{hop: h, aliases: aliases, continuation: i > 0})
		}
		if d != nil && h.Number < d.Number && h.Received != nil && *h.Received < h.Sent {
			hasIntermediateLimit = true
		}
	}

	var noteParts []string
	if hasIntermediateLimit {
		noteParts = append(noteParts, en.pick("中间跳可能限制回复，未响应不代表转发失败", "Intermediate hops may rate-limit replies; unanswered hops do not imply forwarding loss"))
	}
	if dualSegment {
		noteParts = append(noteParts, en.pick("入口段与出口段独立观测，时延与跳数不相加", "Entry and exit segments are independent; latencies and hops are not summed"))
	}
	b.note = strings.Join(noteParts, "   ·   ")

	var blocks []diagnosticBlock
	for start := 0; start < len(rows); start += hopChunk {
		part := b
		part.rows = rows[start:min(start+hopChunk, len(rows))]
		part.destination = b.destination - start
		if len(rows) > hopChunk {
			part.context += fmt.Sprintf(en.pick("   ·   分表 %d/%d", "   ·   Table %d/%d"), 1+start/hopChunk, (len(rows)+hopChunk-1)/hopChunk)
		}
		blocks = append(blocks, part)
	}
	return blocks
}

func (en diagnosticText) appBlock(m model.MetricView, o *diagnostics.Observation, ordinal int, nodeName, protocol string, backendIdx int, backendName, unit string) diagnosticBlock {
	nodeLabel := displayNodeLabel(en, ordinal, nodeName)
	backendLabel := displayBackendLabel(en, backendIdx, backendName)
	title := fmt.Sprintf(en.pick("节点 #%d · %s · %s", "Node #%d · %s · %s"), ordinal, nodeLabel, backendLabel)
	b := diagnosticBlock{
		ordinal:     ordinal,
		nodeName:    nodeLabel,
		protocol:    strings.ToUpper(strings.TrimSpace(protocol)),
		backendName: backendLabel,
		title:       title,
		tone:        m.Status,
		en:          en,
	}

	switch o.Mode {
	case diagnostics.Stability:
		b.pathSteps = []pathStep{
			{tag: en.pick("起点", "From"), text: backendLabel},
			{tag: en.pick("经代理", "Via"), text: nodeLabel},
			{tag: en.pick("探测", "Target"), text: en.pick("多次 TCP 握手延迟与波动", "Repeated TCP handshake stability")},
		}
		b.context = en.pick("TCP 握手稳定性采样", "TCP handshake stability sampling")
		if d := o.Idle; d != nil {
			variation := diagTime(d.Variation)
			if d.Variation == nil || d.Count < 2 {
				variation = en.pick("样本不足", "Insufficient data")
			}
			if d.Median != nil && validMeasurementValue(*d.Median) {
				mv := *d.Median
				b.primaryVal = &mv
			}
			b.chart = &diagnosticChart{kind: "stability", primary: 3, bars: []int{4, 5}, counts: []int{0, 1, 2}}
			b.facts = []diagnosticFact{
				{en.pick("有效", "Valid"), strconv.Itoa(d.Count)},
				{en.pick("超时", "Timeouts"), strconv.Itoa(d.Timeouts)},
				{en.pick("失败", "Failed"), strconv.Itoa(d.Failed)},
				{en.pick("中位数", "Median"), diagTime(d.Median)},
				{"P95", diagTime(d.P95)},
				{en.pick("相邻波动", "Variation"), variation},
			}
			if d.Count == 0 {
				b.compactEmpty = true
				b.compactReason = fmt.Sprintf(en.pick("未获得有效 TCP 握手样本（超时 %d · 失败 %d）", "No valid TCP handshake samples (timeouts %d · failed %d)"), d.Timeouts, d.Failed)
			}
		} else {
			b.compactEmpty = true
			b.compactReason = en.pick("未记录到 TCP 握手稳定性样本", "No TCP handshake stability samples recorded")
		}

	case diagnostics.Loaded:
		direction := en.pick("下载中", "Downloading")
		dirTarget := en.pick("空闲 vs 下载负载延迟", "Idle vs download latency")
		if m.ItemID == "bandwidth.upload" {
			direction = en.pick("上传中", "Uploading")
			dirTarget = en.pick("空闲 vs 上传负载延迟", "Idle vs upload latency")
		}
		speedNote := ""
		if m.HasValue && validMeasurementValue(m.Value) && m.Status == model.StatusSuccess {
			speedNote = en.pick("均速 ", "Avg ") + formatSpeed(m.Value, unit)
			if pk, ok := extractPeakSpeedMbps(m); ok {
				speedNote += " · " + en.pick("峰值 ", "Peak ") + formatSpeed(pk, unit)
			}
		}
		b.pathSteps = []pathStep{
			{tag: en.pick("起点", "From"), text: backendLabel},
			{tag: en.pick("经代理", "Via"), text: nodeLabel},
			{tag: en.pick("对比", "Test"), text: dirTarget},
		}
		b.context = direction + "   ·   " + en.pick("同节点 TCP 握手", "Same-node TCP handshake")
		if speedNote != "" {
			b.context += "   ·   " + speedNote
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
		b.note = en.pick("样本不足，无法比较", "Insufficient samples")
		if o.Idle != nil && o.Load != nil && o.Idle.Count > 0 && o.Load.Count >= 2 && o.Idle.Median != nil && o.Load.Median != nil && o.Delta != nil && !math.IsNaN(*o.Delta) && !math.IsInf(*o.Delta, 0) {
			dv := *o.Delta
			b.deltaVal = &dv
			b.primaryVal = &dv
			delta = fmt.Sprintf("%+.1f ms", dv)
			b.note = ""
			if *o.Idle.Median > 0 {
				b.note = fmt.Sprintf(en.pick("相对空闲 %+.1f%%", "vs idle %+.1f%%"), dv / *o.Idle.Median * 100)
			}
		}
		counts := en.pick("有效 / 超时 / 失败", "Valid / timeout / fail")
		b.chart = &diagnosticChart{kind: "loaded", primary: 4, bars: []int{0, 2}, counts: []int{1, 3}}
		b.facts = []diagnosticFact{
			{en.pick("空闲中位数", "Idle median"), idle},
			{counts, baseCounts},
			{direction + en.pick("中位数", " median"), load},
			{counts, loadCounts},
			{en.pick("延迟增量", "Delta"), delta},
		}
		if idle == "—" && load == "—" {
			b.compactEmpty = true
			idleCounts := "0 / 0 / 0"
			if o.Idle != nil {
				idleCounts = fmt.Sprintf(en.pick("空闲 有效 %d / 超时 %d / 失败 %d", "Idle valid %d / timeout %d / fail %d"), o.Idle.Count, o.Idle.Timeouts, o.Idle.Failed)
			}
			b.compactReason = fmt.Sprintf(en.pick("未取得有效基线或负载采样（%s）", "No valid idle or loaded samples (%s)"), idleCounts)
		}

	case diagnostics.HTTP:
		reqTarget := en.pick("受控 HTTP 目标（首次请求）", "Controlled HTTP target (first req)")
		if o.HTTPStatus >= 100 && o.HTTPStatus < 600 {
			reqTarget = fmt.Sprintf(en.pick("受控 HTTP 目标 · HTTP %d", "Controlled HTTP target · HTTP %d"), o.HTTPStatus)
		}
		b.pathSteps = []pathStep{
			{tag: en.pick("起点", "From"), text: backendLabel},
			{tag: en.pick("经代理", "Via"), text: nodeLabel},
			{tag: en.pick("目标", "To"), text: reqTarget},
		}
		b.context = en.pick("首次请求", "First request")
		if o.HTTPStatus >= 100 && o.HTTPStatus < 600 {
			b.context += fmt.Sprintf(" HTTP %d", o.HTTPStatus)
		}
		b.context += en.pick("   ·   整组结果 ", "   ·   Overall ") + StatusLabelLang(m.Status, en.pick("zh", "en"))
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
		b.chart = &diagnosticChart{kind: "http", primary: 4}
		keys := []string{"dns", "connection", "tls", "wait", "ttfb"}
		names := []string{
			en.pick("DNS 解析", "DNS lookup"),
			en.pick("获取连接", "Connection"),
			en.pick("TLS 握手", "TLS handshake"),
			en.pick("响应等待", "Response wait"),
			en.pick("首字节总耗时", "Total TTFB"),
		}
		for i, key := range keys {
			value := "—"
			if v, ok := o.Phases[key]; ok {
				value = diagTime(&v)
				if key == "ttfb" && validMeasurementValue(v) {
					tv := v
					b.primaryVal = &tv
				}
				if key != "ttfb" && value != "—" {
					b.chart.bars = append(b.chart.bars, i)
				}
			}
			b.facts = append(b.facts, diagnosticFact{names[i], value})
		}
		if b.facts[4].value == "—" && len(b.chart.bars) > 0 {
			last := len(b.chart.bars) - 1
			b.chart.primary = b.chart.bars[last]
			b.chart.bars = b.chart.bars[:last]
			b.note = en.pick("未记录首字节 · 仅显示已观测阶段", "No first byte recorded · observed stages only")
		} else if len(b.chart.bars) > 0 {
			b.note = en.pick("注：首字节总耗时包含获取连接、TLS 与响应等待等重叠阶段，各分项不直接相加", "Note: Total TTFB encompasses overlapping stages (connection, TLS, wait); stages are not additive")
		}
		if o.Reused {
			if b.note != "" {
				b.note = en.pick("已复用连接   ·   ", "Connection reused   ·   ") + b.note
			} else {
				b.note = en.pick("连接复用", "Connection reused")
			}
		}
		if b.facts[b.chart.primary].value == "—" && len(b.chart.bars) == 0 {
			b.compactEmpty = true
			b.compactReason = fmt.Sprintf(en.pick("整组结果：%s · 未记录到首字节或子阶段耗时", "Overall: %s · No HTTP timing stages recorded"), StatusLabelLang(m.Status, en.pick("zh", "en")))
		}
	}
	return b
}
