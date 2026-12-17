package compat

import (
	"fmt"
	"math"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

// ExecParams are the per-task limits derived from the original request. They
// are backend defaults when the request leaves a field at zero.
type ExecParams struct {
	LatencySamples  int
	DownloadSeconds int
	UploadSeconds   int
	DownloadThreads int
	UploadThreads   int
	Timeout         time.Duration
	SingleTimeout   time.Duration
	ScriptTimeout   time.Duration
}

func paramsFromRequest(req Request) ExecParams {
	p := ExecParams{
		LatencySamples:  req.Configs.PingAverageOver,
		DownloadSeconds: int(req.Configs.DownloadDuration),
		UploadSeconds:   int(req.Configs.UploadDuration),
		DownloadThreads: req.Configs.DownloadThreading,
		UploadThreads:   req.Configs.UploadThreading,
	}
	if req.Configs.TaskTimeout > 0 {
		// The reference TaskTimeout is expressed in milliseconds and bounds one
		// network attempt. The engine's overall item budget is set to four such
		// attempts so a multi-sample latency item still has room.
		p.SingleTimeout = time.Duration(req.Configs.TaskTimeout) * time.Millisecond
		p.Timeout = 4 * p.SingleTimeout
	}
	return p
}

// matrixPlan ties one requested protocol matrix to the engine item that
// produces it. ItemID is empty when the matrix cannot be executed (an
// unsupported identifier or a script that the request did not supply).
type matrixPlan struct {
	Entry  MatrixEntry
	ItemID string
	Script *scriptMeta
}

type scriptMeta struct {
	Params    string
	ItemID    string
	ScriptID  string
	SourceRef string
}

// preparedNode is one parsed request node.
type preparedNode struct {
	Index    int
	NodeID   string
	Name     string
	Address  string
	Protocol string
	Proxy    model.ProxyNode
	Failure  *model.Failure
}

// preparedTask is the immutable request mapping shared by every node. It is
// built once, before execution, so all nodes see the same selection order and
// script set. TaskID and BackendID are the execution identity stamped on
// failure outcomes so they match the engine's successful measurements.
type preparedTask struct {
	Request     Request
	TaskID      string
	BackendID   string
	Nodes       []preparedNode
	Plans       []matrixPlan
	Selection   model.ItemSelection
	Scripts     []engine.ScriptSource
	Params      ExecParams
	Resolver    *model.ResolverProfile
	ResolverErr error
	Upload      bool
}

// uploadRequested reports whether the request asks for an upload matrix.
func uploadRequested(matrices []MatrixEntry) bool {
	for _, entry := range matrices {
		switch entry.Type {
		case MatrixAverageUpload, MatrixMaxUpload, MatrixPerSecondUpload:
			return true
		}
	}
	return false
}

// prepareTask maps the request nodes, matrices and scripts onto the engine
// catalog. Node payload parse errors are recorded per node so one broken node
// does not remove the others.
func prepareTask(req Request, uploadEnabled bool) *preparedTask {
	task := &preparedTask{
		Request: req,
		Params:  paramsFromRequest(req),
		Upload:  uploadEnabled && uploadRequested(req.Options.Matrices),
	}
	for i, node := range req.Nodes {
		task.Nodes = append(task.Nodes, parseNode(i, node))
	}
	task.Plans, task.Scripts = buildPlans(req)
	task.Selection = buildSelection(task.Plans)
	if len(req.Configs.DNSServers) > 0 {
		resolver, err := engine.ResolverProfileFromDNSServers(req.Configs.DNSServers)
		if err != nil {
			task.ResolverErr = err
		} else {
			task.Resolver = resolver
		}
	}
	return task
}

// parseNode turns one YAML proxy payload into the model.ProxyNode the real
// engine consumes. The raw mapping is preserved verbatim.
func parseNode(index int, node Node) preparedNode {
	out := preparedNode{Index: index}
	out.NodeID = fmt.Sprintf("%s#%d", strings.TrimSpace(node.Name), index)
	out.Name = strings.TrimSpace(node.Name)
	raw, err := decodeProxyPayload(node.Payload)
	if err != nil {
		out.Failure = &model.Failure{
			Code: "compat_node_payload", Owner: model.OwnerInput,
			Message: "node payload cannot be parsed: " + err.Error(),
			NodeID:  out.NodeID,
		}
		out.Protocol = "Invalid"
		return out
	}
	if name, ok := raw["name"].(string); ok && strings.TrimSpace(name) != "" {
		out.Name = name
	}
	if out.Name == "" {
		out.Name = fmt.Sprintf("node-%d", index)
	}
	if server, ok := raw["server"].(string); ok {
		out.Proxy.Server = server
	}
	if port, ok := toInt(raw["port"]); ok {
		out.Proxy.Port = port
	}
	if proto, ok := raw["type"].(string); ok {
		out.Proxy.Protocol = proto
	}
	if out.Proxy.Protocol == "" {
		out.Proxy.Protocol = "Invalid"
	}
	out.Protocol = out.Proxy.Protocol
	out.Address = out.Proxy.Address()
	out.Proxy.InstanceID = out.NodeID
	out.Proxy.Name = out.Name
	out.Proxy.Config = raw
	out.Proxy.Source = model.NodeSource{Kind: model.SourceUnknown, Reference: "compat", Index: index}
	return out
}

// decodeProxyPayload accepts either a single proxy mapping or a document with
// a proxies list (the first entry is used).
func decodeProxyPayload(payload string) (map[string]any, error) {
	if strings.TrimSpace(payload) == "" {
		return nil, fmt.Errorf("empty payload")
	}
	var raw map[string]any
	if err := yaml.Unmarshal([]byte(payload), &raw); err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, fmt.Errorf("payload is not a mapping")
	}
	if proxies, ok := raw["proxies"].([]any); ok && len(proxies) > 0 {
		if first, ok := proxies[0].(map[string]any); ok {
			return normalizeMap(first), nil
		}
	}
	return normalizeMap(raw), nil
}

func normalizeMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = normalizeValue(v)
	}
	return out
}

func normalizeValue(v any) any {
	switch value := v.(type) {
	case map[string]any:
		return normalizeMap(value)
	case map[any]any:
		out := make(map[string]any, len(value))
		for k, item := range value {
			out[fmt.Sprint(k)] = normalizeValue(item)
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = normalizeValue(item)
		}
		return out
	default:
		return v
	}
}

func toInt(v any) (int, bool) {
	switch value := v.(type) {
	case int:
		return value, true
	case int64:
		return int(value), true
	case uint64:
		return int(value), true
	case float64:
		return int(value), true
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(value))
		return n, err == nil
	default:
		return 0, false
	}
}

// itemForMatrix maps a protocol matrix identifier to the stable TideEcho
// engine item that implements it.
func itemForMatrix(matrixType string) string {
	switch matrixType {
	case MatrixRTTPing, MatrixMaxRTTPing, MatrixTotalRTTPing, MatrixSDRTT:
		return engine.ItemTCPPing
	case MatrixHTTPPing, MatrixMaxHTTPPing, MatrixTotalHTTPPing, MatrixSDHTTP, MatrixHTTPCode:
		return engine.ItemHTTP
	case MatrixPacketLoss:
		return engine.ItemPacketLoss
	case MatrixAverageSpeed, MatrixMaxSpeed, MatrixPerSecondSpeed:
		return engine.ItemDownload
	case MatrixAverageUpload, MatrixMaxUpload, MatrixPerSecondUpload:
		return engine.ItemUpload
	case MatrixUDPType:
		return engine.ItemUDP
	case MatrixInboundGeoIP:
		return engine.ItemNodeEntry
	case MatrixOutboundGeoIP:
		return engine.ItemExitIP
	case MatrixHijack:
		return engine.ItemSpeedHijack
	default:
		return ""
	}
}

// buildPlans resolves every requested matrix, including duplicates, in request
// order. TEST_SCRIPT resolves the request-supplied script with the same Params
// id; a missing script stays unexecutable but is still reported.
func buildPlans(req Request) ([]matrixPlan, []engine.ScriptSource) {
	plans := make([]matrixPlan, 0, len(req.Options.Matrices))
	scriptByID := map[string]scriptMeta{}
	var sources []engine.ScriptSource
	for _, script := range req.Configs.Scripts {
		if script.ID == "" {
			continue
		}
		if _, ok := scriptByID[script.ID]; ok {
			continue
		}
		meta := scriptMeta{
			Params:    script.ID,
			ItemID:    "compat.script:" + script.ID,
			ScriptID:  "compat:" + script.ID,
			SourceRef: script.Content,
		}
		scriptByID[script.ID] = meta
		descriptor := model.Script{
			ID: meta.ScriptID, Name: script.ID, Version: "compat", Kind: model.ScriptCompat,
			Enabled: true, ItemID: meta.ItemID, Source: "compat-request",
		}
		if script.TimeoutMillis > 0 {
			descriptor.Timeout = time.Duration(script.TimeoutMillis) * time.Millisecond
		}
		if strings.TrimSpace(script.Content) == "" {
			// Keep the descriptor registered so a selection reports the empty
			// source against this script instead of silently dropping it.
			descriptor.Description = "request script has no content"
		}
		sources = append(sources, engine.ScriptSource{Script: descriptor, Source: script.Content})
	}
	for _, entry := range req.Options.Matrices {
		plan := matrixPlan{Entry: entry}
		if entry.Type == MatrixScriptTest {
			if meta, ok := scriptByID[entry.Params]; ok {
				copy := meta
				plan.ItemID = meta.ItemID
				plan.Script = &copy
			}
			plans = append(plans, plan)
			continue
		}
		plan.ItemID = itemForMatrix(entry.Type)
		plans = append(plans, plan)
	}
	return plans, sources
}

// buildSelection snapshots the offered items and the selection derived from
// the requested matrices. Every selected item is offered exactly once.
func buildSelection(plans []matrixPlan) model.ItemSelection {
	native := map[string]model.TestItem{}
	for _, spec := range engine.StaticSpecs() {
		native[spec.TestItem.ID] = spec.TestItem
	}
	selection := model.ItemSelection{}
	seen := map[string]bool{}
	for _, plan := range plans {
		if plan.ItemID == "" || seen[plan.ItemID] {
			continue
		}
		seen[plan.ItemID] = true
		if plan.Script != nil {
			selection.Offered = append(selection.Offered, model.TestItem{
				ID: plan.ItemID, Label: plan.Script.Params, Kind: model.MetricScript,
				Unit: model.UnitText, Version: "compat", Category: engine.CategoryScript,
				ScriptID: plan.Script.ScriptID, Enabled: true,
				Description: "original request script executed by the restricted host",
			})
			selection.Selected = append(selection.Selected, plan.ItemID)
			continue
		}
		item, ok := native[plan.ItemID]
		if !ok {
			item = model.TestItem{ID: plan.ItemID, Label: plan.ItemID, Category: engine.CategoryScript}
		}
		selection.Offered = append(selection.Offered, item)
		selection.Selected = append(selection.Selected, plan.ItemID)
	}
	// A hijack verdict alone does not identify the compared addresses. The
	// original client reports the IP the speed test observed and the backend's
	// own IP; the engine exposes those as topology.exit_ip (through the node)
	// and topology.entry_ip (backend direct). Request both alongside the
	// comparison so the payload carries real measurements instead of empty
	// strings. Already-selected geo items are not duplicated.
	if requestsHijack(plans) {
		for _, id := range []string{engine.ItemExitIP, engine.ItemEntryIP} {
			if seen[id] {
				continue
			}
			item, ok := native[id]
			if !ok {
				continue
			}
			seen[id] = true
			selection.Offered = append(selection.Offered, item)
			selection.Selected = append(selection.Selected, id)
		}
	}
	// Request dual-stack IPv4/IPv6 companions alongside GEOIP_OUTBOUND so
	// IPv4Stack and IPv6Stack carry complete dual-stack GeoIP when configured.
	if requestsOutboundGeoIP(plans) {
		for _, id := range []string{engine.ItemExitV4, engine.ItemExitV6} {
			if seen[id] {
				continue
			}
			item, ok := native[id]
			if !ok {
				continue
			}
			seen[id] = true
			selection.Offered = append(selection.Offered, item)
			selection.Selected = append(selection.Selected, id)
		}
	}
	return selection
}

func requestsOutboundGeoIP(plans []matrixPlan) bool {
	for _, plan := range plans {
		if plan.ItemID != "" && plan.Entry.Type == MatrixOutboundGeoIP {
			return true
		}
	}
	return false
}

// requestsHijack reports whether any executable plan asks for the speed-test
// hijack comparison.
func requestsHijack(plans []matrixPlan) bool {
	for _, plan := range plans {
		if plan.ItemID != "" && plan.Entry.Type == MatrixHijack {
			return true
		}
	}
	return false
}

// failureOutcome builds the per-item failure measurements for a node that
// could not be prepared at all (for example a malformed proxy payload).
func failureOutcome(task *preparedTask, node preparedNode) NodeResult {
	out := NodeResult{NodeID: node.NodeID}
	message := ""
	if node.Failure != nil {
		failure := *node.Failure
		failure.TaskID = task.TaskID
		failure.BackendID = task.BackendID
		out.Failure = &failure
		message = failure.Message
	}
	for _, id := range task.Selection.Selected {
		item, _ := task.Selection.Item(id)
		out.Measurements = append(out.Measurements, model.Measurement{
			TaskID: task.TaskID, NodeID: node.NodeID, BackendID: task.BackendID,
			ItemID: id, Kind: item.Kind, Unit: item.Unit,
			Direction: item.Direction, Status: model.StatusFailed,
			FailureOwner: model.OwnerInput, Message: message,
			TestedAt: time.Now(),
		})
	}
	return out
}

// buildEntrySlot converts one node's internal measurements into the fixed
// protocol entry slot. Failure owner information is preserved internally (for
// attribution and logs) while the wire values stay in the reference shape.
func buildEntrySlot(task *preparedTask, node preparedNode, outcome NodeResult) EntrySlot {
	slot := EntrySlot{
		ProxyInfo: ProxyInfo{Name: node.Name, Address: node.Address, Type: node.Protocol},
		Matrices:  make([]MatrixResponse, 0, len(task.Plans)),
	}
	measurements := map[string]model.Measurement{}
	for _, m := range outcome.Measurements {
		measurements[m.ItemID] = m
	}
	for _, plan := range task.Plans {
		slot.Matrices = append(slot.Matrices, matrixResponse(node, plan, measurements, outcome))
	}
	return slot
}

func matrixResponse(node preparedNode, plan matrixPlan, measurements map[string]model.Measurement, outcome NodeResult) MatrixResponse {
	if plan.Entry.Type == MatrixScriptTest {
		return scriptMatrixResponse(plan, measurements, outcome)
	}
	m, ok := measurements[plan.ItemID]
	if !ok {
		m = model.Measurement{ItemID: plan.ItemID}
		if outcome.Failure != nil {
			m.Message = outcome.Failure.Message
			m.FailureOwner = outcome.Failure.Owner
		}
	}
	switch plan.Entry.Type {
	case MatrixRTTPing:
		return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(valueUint16{Value: latencyMS(m, false)})}
	case MatrixMaxRTTPing:
		return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(valueUint16{Value: latencyMS(m, true)})}
	case MatrixTotalRTTPing, MatrixTotalHTTPPing:
		return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(totalValues{Values: sampleValues(m)})}
	case MatrixSDRTT, MatrixSDHTTP:
		return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(valueFloat{Value: stdDev(m)})}
	case MatrixHTTPPing:
		return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(valueUint16{Value: latencyMS(m, false)})}
	case MatrixMaxHTTPPing:
		return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(valueUint16{Value: latencyMS(m, true)})}
	case MatrixHTTPCode:
		return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(statusCodes{Values: httpCodes(m)})}
	case MatrixPacketLoss:
		return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(valueFloat{Value: numeric(m)})}
	case MatrixAverageSpeed:
		return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(valueUint64{Value: mbpsToBytes(numeric(m))})}
	case MatrixMaxSpeed:
		return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(valueUint64{Value: mbpsToBytes(peak(m))})}
	case MatrixPerSecondSpeed:
		return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(perSecondSpeed{
			Max: mbpsToBytes(peak(m)), Average: mbpsToBytes(numeric(m)), Speeds: sampleSpeeds(m),
		})}
	case MatrixAverageUpload:
		return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(valueUint64{Value: mbpsToBytes(numeric(m))})}
	case MatrixMaxUpload:
		return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(valueUint64{Value: mbpsToBytes(peak(m))})}
	case MatrixPerSecondUpload:
		return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(perSecondSpeed{
			Max: mbpsToBytes(peak(m)), Average: mbpsToBytes(numeric(m)), Speeds: sampleSpeeds(m),
		})}
	case MatrixUDPType:
		text := m.Text
		if text == "" {
			text = "Unknown"
		}
		return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(valueString{Value: text})}
	case MatrixInboundGeoIP:
		return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(inboundGeoFromMeasurements(node, measurements))}
	case MatrixOutboundGeoIP:
		return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(outboundGeoFromMeasurements(measurements))}
	case MatrixHijack:
		// The speed-test-side address is the exit IP observed through the node;
		// the real address is the backend's own (entry) IP. Both come from real
		// engine measurements requested alongside the hijack comparison. A
		// missing measurement leaves the field empty rather than inventing one.
		hijack := hijackResult{
			SpeedIP: observedIP(measurements[engine.ItemExitIP], "ExitIP"),
			RealIP:  observedIP(measurements[engine.ItemEntryIP], "EntryIP"),
		}
		if verdict, ok := measurements[plan.ItemID]; ok && verdict.HasValue {
			hijacked := verdict.Value != 0
			hijack.Hijacked = &hijacked
		}
		return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(hijack)}
	default:
		return MatrixResponse{Type: MatrixInvalid, Payload: "{}"}
	}
}

func scriptMatrixResponse(plan matrixPlan, measurements map[string]model.Measurement, outcome NodeResult) MatrixResponse {
	payload := scriptResult{Key: plan.Entry.Params}
	if plan.ItemID == "" || plan.Script == nil {
		payload.Text = "script not supplied with the request"
		return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(payload)}
	}
	m, ok := measurements[plan.ItemID]
	if ok {
		payload.Text = scriptText(m)
		payload.Color = m.ScriptColor
		payload.Background = m.ScriptBackground
		for _, run := range outcome.ScriptRuns {
			if run.ScriptID == plan.Script.ScriptID {
				payload.TimeElapsed = run.Duration.Milliseconds()
				break
			}
		}
	}
	if payload.Text == "" {
		if outcome.Failure != nil {
			payload.Text = outcome.Failure.Message
		} else {
			payload.Text = "no result"
		}
	}
	return MatrixResponse{Type: plan.Entry.Type, Payload: mustJSON(payload)}
}

func scriptText(m model.Measurement) string {
	if m.HasText && strings.TrimSpace(m.Text) != "" {
		return m.Text
	}
	if strings.TrimSpace(m.Message) != "" {
		return m.Message
	}
	if m.Status == "" {
		return ""
	}
	return string(m.Status)
}

func numeric(m model.Measurement) float64 {
	if !m.HasValue || math.IsNaN(m.Value) || math.IsInf(m.Value, 0) {
		return 0
	}
	return m.Value
}

func peak(m model.Measurement) float64 {
	if m.Stats != nil && m.Stats.Peak > 0 {
		return m.Stats.Peak
	}
	return numeric(m)
}

func stdDev(m model.Measurement) float64 {
	if m.Stats != nil {
		return m.Stats.StdDev
	}
	return 0
}

func latencyMS(m model.Measurement, max bool) uint16 {
	var value float64
	if max && m.Stats != nil && m.Stats.Max > 0 {
		value = m.Stats.Max
	} else if m.HasValue {
		value = m.Value
	}
	if value <= 0 {
		return 0
	}
	if value > math.MaxUint16 {
		return math.MaxUint16
	}
	rounded := math.Round(value)
	if rounded < 1 && m.Status == model.StatusSuccess && m.HasValue {
		// The reference reports a successful sub-millisecond probe as 1ms so a
		// real success is never confused with a missing value.
		return 1
	}
	return uint16(rounded)
}

func mbpsToBytes(mbps float64) uint64 {
	if mbps <= 0 {
		return 0
	}
	bytesPerSecond := mbps * 1e6 / 8
	if bytesPerSecond > math.MaxUint64 {
		return math.MaxUint64
	}
	return uint64(math.Round(bytesPerSecond))
}

func sampleValues(m model.Measurement) []uint16 {
	out := make([]uint16, 0, len(m.Samples))
	for _, sample := range m.Samples {
		if sample.Value < 0 {
			continue
		}
		value := sample.Value
		if value > math.MaxUint16 {
			value = math.MaxUint16
		}
		out = append(out, uint16(math.Round(value)))
	}
	return out
}

func sampleSpeeds(m model.Measurement) []uint64 {
	out := make([]uint64, 0, len(m.Samples))
	for _, sample := range m.Samples {
		out = append(out, mbpsToBytes(sample.Value))
	}
	return out
}

func httpCodes(m model.Measurement) []int {
	out := make([]int, 0, 1)
	if !m.HasText {
		return out
	}
	fields := strings.Fields(m.Text)
	if len(fields) == 0 {
		return out
	}
	if code, err := strconv.Atoi(fields[0]); err == nil {
		out = append(out, code)
	}
	return out
}

// geoFromMeasurement converts one exit/entry measurement into a MultiStacks
// payload. Location text without a decidable region stays empty rather than
// being invented.
func geoFromMeasurement(m model.Measurement) geoResult {
	out := geoResult{MainStack: &geoInfo{}, IPv4Stack: []*geoInfo{}, IPv6Stack: []*geoInfo{}}
	info := geoInfoFromMeasurement(m)
	if info == nil {
		return out
	}
	out.MainStack = info
	if info.StackType == "IPv6" {
		out.IPv6Stack = append(out.IPv6Stack, info)
	} else {
		out.IPv4Stack = append(out.IPv4Stack, info)
	}
	return out
}

func outboundGeoFromMeasurements(measurements map[string]model.Measurement) geoResult {
	out := geoResult{MainStack: &geoInfo{}, IPv4Stack: []*geoInfo{}, IPv6Stack: []*geoInfo{}}
	mainInfo := geoInfoFromMeasurement(measurements[engine.ItemExitIP])
	v4Info := geoInfoFromMeasurement(measurements[engine.ItemExitV4])
	v6Info := geoInfoFromMeasurement(measurements[engine.ItemExitV6])

	seenV4 := map[string]bool{}
	seenV6 := map[string]bool{}
	addStack := func(info *geoInfo) {
		if info == nil || info.IP == "" {
			return
		}
		if info.StackType == "IPv6" {
			if !seenV6[info.IP] {
				seenV6[info.IP] = true
				out.IPv6Stack = append(out.IPv6Stack, info)
			}
		} else {
			if !seenV4[info.IP] {
				seenV4[info.IP] = true
				out.IPv4Stack = append(out.IPv4Stack, info)
			}
		}
	}

	if v4Info != nil && v4Info.StackType == "IPv4" {
		addStack(v4Info)
	}
	if v6Info != nil && v6Info.StackType == "IPv6" {
		addStack(v6Info)
	}
	if mainInfo != nil {
		// Enrich mainInfo from matching stack entry when missing metadata.
		for _, peer := range []*geoInfo{v4Info, v6Info} {
			if peer != nil && peer.IP == mainInfo.IP {
				mergeGeoInfo(mainInfo, peer)
			}
		}
		addStack(mainInfo)
		out.MainStack = mainInfo
	} else if len(out.IPv4Stack) > 0 {
		out.MainStack = out.IPv4Stack[0]
	} else if len(out.IPv6Stack) > 0 {
		out.MainStack = out.IPv6Stack[0]
	}
	return out
}

func inboundGeoFromMeasurements(node preparedNode, measurements map[string]model.Measurement) geoResult {
	out := geoResult{MainStack: &geoInfo{}, IPv4Stack: []*geoInfo{}, IPv6Stack: []*geoInfo{}}
	if host := strings.Trim(strings.TrimSpace(node.Proxy.Server), "[]"); host != "" {
		if _, err := netip.ParseAddr(host); err != nil {
			out.Domain = host
		}
	}
	m, ok := measurements[engine.ItemNodeEntry]
	if !ok || !m.HasText {
		return out
	}
	// Support labeled format ("EntryIP: x Location: y" / "IP: x Location: y")
	// as well as nodeEntryItem's native space-separated IP list ("1.2.3.4 2001:db8::1").
	if _, hasLabeled := parseKeyValue(m.Text, "EntryIP"); hasLabeled {
		res := geoFromMeasurement(m)
		res.Domain = out.Domain
		return res
	}
	if _, hasLabeled := parseKeyValue(m.Text, "IP"); hasLabeled {
		res := geoFromMeasurement(m)
		res.Domain = out.Domain
		return res
	}

	echoNet := engine.ParseEchoNetwork(m.Message)
	seen := map[string]bool{}
	for idx, field := range strings.Fields(m.Text) {
		addr, err := netip.ParseAddr(strings.Trim(field, "[]"))
		if err != nil {
			continue
		}
		ipStr := addr.Unmap().String()
		if seen[ipStr] {
			continue
		}
		seen[ipStr] = true
		info := &geoInfo{IP: ipStr, StackType: "IPv4"}
		if addr.Unmap().Is6() {
			info.StackType = "IPv6"
		}
		// Enrich from structured entry metadata when available.
		var netMeta *netinfo.Network
		if idx < len(m.Entries) {
			entry := m.Entries[idx]
			netMeta = &entry
		} else if len(m.Entries) > 0 {
			for i := range m.Entries {
				if m.Entries[i].Family == info.StackType {
					entry := m.Entries[i]
					netMeta = &entry
					break
				}
			}
		} else if m.Network != nil {
			netMeta = m.Network
		}
		enrichGeoInfo(info, "", echoNet, netMeta)
		if info.StackType == "IPv6" {
			out.IPv6Stack = append(out.IPv6Stack, info)
		} else {
			out.IPv4Stack = append(out.IPv4Stack, info)
		}
	}
	if len(out.IPv4Stack) > 0 {
		out.MainStack = out.IPv4Stack[0]
	} else if len(out.IPv6Stack) > 0 {
		out.MainStack = out.IPv6Stack[0]
	}
	return out
}

func geoInfoFromMeasurement(m model.Measurement) *geoInfo {
	if !m.HasText {
		return nil
	}
	ip, _ := parseKeyValue(m.Text, "ExitIP")
	if ip == "" {
		ip, _ = parseKeyValue(m.Text, "EntryIP")
	}
	if ip == "" {
		ip, _ = parseKeyValue(m.Text, "IP")
	}
	if ip == "" {
		if addr, err := netip.ParseAddr(strings.Trim(strings.TrimSpace(m.Text), "[]")); err == nil {
			ip = addr.Unmap().String()
		}
	}
	if ip == "" {
		return nil
	}
	location, _ := parseKeyValue(m.Text, "Location")
	if location == "未知" || location == "unknown" || location == "Unknown" {
		location = ""
	}
	info := &geoInfo{IP: ip, StackType: "IPv4"}
	if addr, err := netip.ParseAddr(strings.Trim(ip, "[]")); err == nil {
		ip = addr.Unmap().String()
		info.IP = ip
		if addr.Unmap().Is6() {
			info.StackType = "IPv6"
		}
	} else if strings.Contains(ip, ":") {
		info.StackType = "IPv6"
	}
	enrichGeoInfo(info, location, engine.ParseEchoNetwork(m.Message), m.Network)
	return info
}

func enrichGeoInfo(info *geoInfo, location string, echoNet engine.EchoNetwork, netMeta *netinfo.Network) {
	if info == nil {
		return
	}
	cc := normalizeCountryCode(location)
	if cc == "" && location != "" {
		cc = netinfo.CountryCodeFromName(location)
	}
	if cc == "" && netMeta != nil {
		cc = netinfo.CanonicalCountry(netMeta.Country)
	}
	info.CountryCode = cc
	if location != "" {
		info.Country = location
	} else if cc != "" {
		info.Country = cc
	}
	if echoNet.ASN != "" {
		raw := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(echoNet.ASN), "AS"), "as")
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			info.ASN = n
		}
	}
	if info.ASN == 0 && netMeta != nil && netMeta.ASN > 0 {
		info.ASN = int(netMeta.ASN)
	}
	org := strings.TrimSpace(echoNet.Organization)
	if org == "" && netMeta != nil {
		org = strings.TrimSpace(netMeta.Organization)
	}
	isp := strings.TrimSpace(echoNet.ISP)
	if isp == "" {
		isp = org
	}
	info.Organization = org
	info.ASNOrg = org
	info.ISP = isp
}

func mergeGeoInfo(dst, src *geoInfo) {
	if dst == nil || src == nil {
		return
	}
	if dst.CountryCode == "" {
		dst.CountryCode = src.CountryCode
	}
	if dst.Country == "" {
		dst.Country = src.Country
	}
	if dst.ASN == 0 {
		dst.ASN = src.ASN
	}
	if dst.Organization == "" {
		dst.Organization = src.Organization
	}
	if dst.ASNOrg == "" {
		dst.ASNOrg = src.ASNOrg
	}
	if dst.ISP == "" {
		dst.ISP = src.ISP
	}
}

func normalizeCountryCode(location string) string {
	if len(location) == 2 {
		upper := strings.ToUpper(location)
		if upper[0] >= 'A' && upper[0] <= 'Z' && upper[1] >= 'A' && upper[1] <= 'Z' {
			return upper
		}
	}
	return ""
}

// observedIP returns the address a textual engine observation reported under
// key. Missing text or a failed measurement yields "", never a placeholder.
func observedIP(m model.Measurement, key string) string {
	if !m.HasText {
		return ""
	}
	value, _ := parseKeyValue(m.Text, key)
	return value
}

// parseKeyValue extracts "Key: value" from the engine's textual observations.
func parseKeyValue(text, key string) (string, bool) {
	marker := key + ":"
	index := strings.Index(text, marker)
	if index < 0 {
		return "", false
	}
	rest := strings.TrimSpace(text[index+len(marker):])
	if rest == "" {
		return "", false
	}
	if space := strings.IndexAny(rest, " \t\r\n"); space >= 0 {
		rest = rest[:space]
	}
	rest = strings.Trim(rest, "\"',")
	return rest, rest != ""
}
