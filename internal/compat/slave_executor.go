package compat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net/netip"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
	"github.com/tideecho/tideecho/internal/worker"
)

// SlaveOptionSupports reports whether a MiaoSpeed slave configured with opt
// can execute the given Shione engine item ID.
func SlaveOptionSupports(opt Configs, id string) bool {
	switch id {
	case engine.ItemDownload, engine.ItemSpeedHijack:
		return strings.TrimSpace(opt.DownloadURL) != ""
	case engine.ItemUpload:
		return opt.ApiVersion >= 3 && strings.TrimSpace(opt.UploadURL) != ""
	case engine.ItemTCPPing, engine.ItemHTTP, engine.ItemPacketLoss:
		return strings.TrimSpace(opt.PingAddress) != ""
	case engine.ItemNodeEntry, engine.ItemExitIP, engine.ItemExitV4, engine.ItemExitV6:
		return true
	case engine.ItemUDP:
		return strings.TrimSpace(opt.STUNURL) != ""
	case engine.ItemKernel, engine.ItemEntryIP, engine.ItemSpeedTLSVerify:
		return false
	}
	return isBridgedScriptItem(id)
}

func (c *SlaveClient) Supports(id string) bool {
	return SlaveOptionSupports(c.config.Option, id)
}

type slaveExecPlan struct {
	matrices      []MatrixEntry
	scripts       []Script
	scriptsByItem map[string]bridgedScriptPlan
	nodes         []Node
}

func (c *SlaveClient) buildExecPlan(req worker.ExecRequest) (slaveExecPlan, error) {
	plan := slaveExecPlan{
		scriptsByItem: make(map[string]bridgedScriptPlan),
	}
	seenMatrix := make(map[string]bool)
	addMatrix := func(typ, params string) {
		key := typ + "|" + params
		if seenMatrix[key] {
			return
		}
		seenMatrix[key] = true
		plan.matrices = append(plan.matrices, MatrixEntry{Type: typ, Params: params})
	}

	customProbes := make(map[string]model.CustomProbe, len(req.CustomProbes))
	for _, p := range req.CustomProbes {
		if id := p.ItemID(); id != "" {
			customProbes[id] = p
		}
	}
	userScripts := make(map[string]engine.ScriptSource, len(req.Scripts))
	for _, s := range req.Scripts {
		if s.Script.ItemID != "" {
			userScripts[s.Script.ItemID] = s
		}
	}
	defaultScriptTimeoutMS := uint64(10000)
	if req.Params.ScriptTimeoutSeconds > 0 {
		defaultScriptTimeoutMS = uint64(req.Params.ScriptTimeoutSeconds) * 1000
	}

	for _, id := range req.Selection.Selected {
		if !c.Supports(id) {
			continue
		}
		switch id {
		case engine.ItemDownload:
			addMatrix(MatrixPerSecondSpeed, "0")
		case engine.ItemUpload:
			addMatrix(MatrixPerSecondUpload, "0")
		case engine.ItemTCPPing:
			addMatrix(MatrixRTTPing, "")
			addMatrix(MatrixMaxRTTPing, "")
			addMatrix(MatrixSDRTT, "")
			addMatrix(MatrixTotalRTTPing, "")
		case engine.ItemHTTP:
			addMatrix(MatrixHTTPPing, "")
			addMatrix(MatrixHTTPCode, "")
			addMatrix(MatrixMaxHTTPPing, "")
			addMatrix(MatrixSDHTTP, "")
			addMatrix(MatrixTotalHTTPPing, "")
		case engine.ItemPacketLoss:
			addMatrix(MatrixPacketLoss, "")
		case engine.ItemNodeEntry:
			addMatrix(MatrixInboundGeoIP, "")
		case engine.ItemExitIP, engine.ItemExitV4, engine.ItemExitV6:
			addMatrix(MatrixOutboundGeoIP, "")
		case engine.ItemUDP:
			addMatrix(MatrixUDPType, "0")
		case engine.ItemSpeedHijack:
			addMatrix(MatrixHijack, "")
		default:
			if isBridgedScriptItem(id) {
				if _, exists := plan.scriptsByItem[id]; exists {
					continue
				}
				if bridged, ok := buildBridgedScript(id, customProbes, userScripts, defaultScriptTimeoutMS); ok {
					plan.scriptsByItem[id] = bridged
					plan.scripts = append(plan.scripts, bridged.Script)
					addMatrix(MatrixScriptTest, bridged.ScriptID)
				}
			}
		}
	}

	if len(plan.matrices) == 0 {
		return plan, nil
	}

	plan.nodes = make([]Node, 0, len(req.Nodes))
	for _, n := range req.Nodes {
		if len(n.Config) == 0 {
			return plan, errors.New("missing node payload")
		}
		fields := maps.Clone(n.Config)
		fields["name"] = n.InstanceID
		raw, err := yaml.Marshal(fields)
		if err != nil {
			return plan, errors.New("cannot encode node")
		}
		plan.nodes = append(plan.nodes, Node{Name: n.InstanceID, Payload: string(raw)})
	}
	return plan, nil
}

// Probe signs a normal request with no test matrices for forward slaves, or
// checks whether an authenticated msr-v1 session is connected for reverse
// slaves. No outbound measurement through any node is requested.
func (c *SlaveClient) Probe(ctx context.Context) error {
	if c.clientCtx.Err() != nil {
		return rejected("slave client closed")
	}
	if c.config.Reverse {
		if !c.ReverseConnected() {
			return rejected("no connected reverse slave session")
		}
		return nil
	}
	_, err := c.ProbeVersion(ctx)
	return err
}

// ProbeVersion sends a lightweight probe to a forward or connected reverse
// MiaoSpeed slave and returns the observed MiaoSpeedVersion. For reverse slaves
// whose sessions are currently busy, it falls back to the cached version from
// handshake or prior frames.
func (c *SlaveClient) ProbeVersion(ctx context.Context) (string, error) {
	if c.clientCtx.Err() != nil {
		return "", rejected("slave client closed")
	}
	n := Node{Name: "shione-check", Payload: "name: shione-check\ntype: socks5\nserver: 127.0.0.1\nport: 1\n"}
	r, err := c.buildRequest(newTaskID(), []Node{n}, []MatrixEntry{}, nil, nil, nil)
	if err != nil {
		return "", err
	}
	if c.config.Reverse {
		if !c.ReverseConnected() {
			return "", rejected("no connected reverse slave session")
		}
		probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		res, ver, err := c.reverseExchangeStreamWithWait(probeCtx, r, nil, 1500*time.Millisecond)
		if err != nil {
			if errors.Is(err, errReverseBusy) && c.ReverseConnected() {
				return c.Version(), nil
			}
			return "", err
		}
		if res.Request.Basics.ID != "" && res.Request.Basics.ID != r.Basics.ID {
			return "", errors.New("unexpected slave probe response")
		}
		if ver == "" {
			ver = c.Version()
		}
		return ver, nil
	}
	res, ver, err := c.exchangeStream(ctx, r, nil)
	if err != nil {
		return "", err
	}
	if res.Request.Basics.ID != r.Basics.ID || len(res.Results) != 1 {
		return "", errors.New("unexpected slave probe response")
	}
	if ver == "" {
		ver = c.Version()
	}
	return ver, nil
}

func (c *SlaveClient) Run(ctx context.Context, req worker.ExecRequest) (worker.ExecResult, error) {
	out := worker.ExecResult{TaskID: req.TaskID, BackendID: req.BackendID, Attempt: req.Attempt}
	plan, err := c.buildExecPlan(req)
	if err != nil {
		return out, err
	}
	if len(plan.matrices) == 0 {
		out.Failure = &model.Failure{Code: "unsupported", Message: "slave does not support the selected items", Owner: model.OwnerBackend}
		return out, nil
	}
	r, err := c.buildRequest(req.TaskID, plan.nodes, plan.matrices, plan.scripts, &req.Params, req.Resolver)
	if err != nil {
		var refusal rejected
		if errors.As(err, &refusal) {
			out.Failure = &model.Failure{Code: "slave_rejected", Owner: model.OwnerBackend, Message: refusal.Error()}
			return out, nil
		}
		return out, err
	}
	acc := newSlaveAccumulator(req, plan)
	result, _, err := c.exchangeStream(ctx, r, func(frame Response) {
		if frame.Progress != nil {
			acc.recordProgress(*frame.Progress)
		}
	})
	if err != nil {
		var refusal rejected
		if errors.As(err, &refusal) {
			out.Failure = &model.Failure{Code: "slave_rejected", Owner: model.OwnerBackend, Message: refusal.Error()}
			return out, nil
		}
		// Progress recovery: if the peer disconnected after delivering valid
		// progress frames for every submitted node (and caller did not cancel),
		// recover the full result instead of discarding completed work.
		if ctx.Err() == nil && c.clientCtx.Err() == nil && acc.complete() {
			out.Measurements, out.ScriptRuns = acc.snapshotAll()
			return out, nil
		}
		out.Measurements, out.ScriptRuns = acc.snapshotPartial()
		return out, err
	}
	if result.Request.Basics.ID != req.TaskID {
		return out, errors.New("unexpected slave task ID")
	}
	acc.applyTerminal(result.Results)
	out.Measurements, out.ScriptRuns = acc.snapshotAll()
	return out, nil
}

func decodeSlotMeasurements(
	req worker.ExecRequest,
	plan slaveExecPlan,
	node model.ProxyNode,
	matrices []MatrixResponse,
) ([]model.Measurement, []model.ScriptRun) {
	now := time.Now()
	out := make([]model.Measurement, 0, len(req.Selection.Selected))
	var runs []model.ScriptRun

	byType := make(map[string][]MatrixResponse, len(matrices))
	for _, mr := range matrices {
		byType[mr.Type] = append(byType[mr.Type], mr)
	}
	firstByType := func(typ string) (MatrixResponse, bool) {
		list := byType[typ]
		if len(list) == 0 {
			return MatrixResponse{}, false
		}
		return list[0], true
	}

	for _, id := range req.Selection.Selected {
		item, _ := req.Selection.Item(id)
		base := model.Measurement{
			TaskID:       req.TaskID,
			BackendID:    req.BackendID,
			NodeID:       node.InstanceID,
			ItemID:       id,
			Unit:         item.Unit,
			Kind:         item.Kind,
			Direction:    item.Direction,
			Status:       model.StatusFailed,
			FailureOwner: model.OwnerBackend,
			Message:      "slave returned no usable measurement",
			TestedAt:     now,
			Attempt:      req.Attempt,
		}

		// Handle items not requested (either unsupported by option or missing script/probe definition).
		if isBridgedScriptItem(id) {
			bp, planned := plan.scriptsByItem[id]
			if !planned {
				base.Status = model.StatusUnsupported
				base.Message = "unsupported slave matrix"
				out = append(out, base)
				continue
			}
			m, run, found := decodeScriptFromResponses(base, byType[MatrixScriptTest], bp)
			if found {
				out = append(out, m)
				runs = append(runs, run)
			} else {
				out = append(out, base)
			}
			continue
		}

		var m model.Measurement
		switch id {
		case engine.ItemDownload:
			if !planHasMatrix(plan.matrices, MatrixPerSecondSpeed) {
				base.Status = model.StatusUnsupported
				base.Message = "unsupported slave matrix"
				m = base
			} else {
				m = decodeSpeedMatrix(base, firstByType, MatrixPerSecondSpeed, MatrixAverageSpeed, MatrixMaxSpeed)
			}
		case engine.ItemUpload:
			if !planHasMatrix(plan.matrices, MatrixPerSecondUpload) {
				base.Status = model.StatusUnsupported
				base.Message = "unsupported slave matrix"
				m = base
			} else {
				m = decodeSpeedMatrix(base, firstByType, MatrixPerSecondUpload, MatrixAverageUpload, MatrixMaxUpload)
			}
		case engine.ItemTCPPing:
			if !planHasMatrix(plan.matrices, MatrixRTTPing) {
				base.Status = model.StatusUnsupported
				base.Message = "unsupported slave matrix"
				m = base
			} else {
				m = decodeLatencyMatrix(base, firstByType, MatrixRTTPing, MatrixMaxRTTPing, MatrixSDRTT, MatrixTotalRTTPing, "")
			}
		case engine.ItemHTTP:
			if !planHasMatrix(plan.matrices, MatrixHTTPPing) {
				base.Status = model.StatusUnsupported
				base.Message = "unsupported slave matrix"
				m = base
			} else {
				m = decodeLatencyMatrix(base, firstByType, MatrixHTTPPing, MatrixMaxHTTPPing, MatrixSDHTTP, MatrixTotalHTTPPing, MatrixHTTPCode)
			}
		case engine.ItemPacketLoss:
			if !planHasMatrix(plan.matrices, MatrixPacketLoss) {
				base.Status = model.StatusUnsupported
				base.Message = "unsupported slave matrix"
				m = base
			} else {
				m = decodePacketLossMatrix(base, firstByType)
			}
		case engine.ItemUDP:
			if !planHasMatrix(plan.matrices, MatrixUDPType) {
				base.Status = model.StatusUnsupported
				base.Message = "unsupported slave matrix"
				m = base
			} else {
				m = decodeUDPMatrix(base, firstByType)
			}
		case engine.ItemSpeedHijack:
			if !planHasMatrix(plan.matrices, MatrixHijack) {
				base.Status = model.StatusUnsupported
				base.Message = "unsupported slave matrix"
				m = base
			} else {
				m = decodeHijackMatrix(base, firstByType)
			}
		case engine.ItemNodeEntry:
			if !planHasMatrix(plan.matrices, MatrixInboundGeoIP) {
				base.Status = model.StatusUnsupported
				base.Message = "unsupported slave matrix"
				m = base
			} else {
				m = decodeInboundGeoMatrix(base, firstByType)
			}
		case engine.ItemExitIP, engine.ItemExitV4, engine.ItemExitV6:
			if !planHasMatrix(plan.matrices, MatrixOutboundGeoIP) {
				base.Status = model.StatusUnsupported
				base.Message = "unsupported slave matrix"
				m = base
			} else {
				m = decodeOutboundGeoMatrix(base, id, firstByType)
			}
		default:
			base.Status = model.StatusUnsupported
			base.Message = "unsupported slave matrix"
			m = base
		}
		out = append(out, m)
	}
	return out, runs
}

func planHasMatrix(matrices []MatrixEntry, typ string) bool {
	for _, m := range matrices {
		if m.Type == typ {
			return true
		}
	}
	return false
}

func decodeSpeedMatrix(
	base model.Measurement,
	first func(string) (MatrixResponse, bool),
	perSecType, avgType, maxType string,
) model.Measurement {
	m := base
	if v, ok := first(perSecType); ok {
		var data perSecondSpeed
		if json.Unmarshal([]byte(v.Payload), &data) == nil && data.Average > 0 {
			m.Value = float64(data.Average) * 8 / 1e6
			for i, s := range data.Speeds {
				m.Samples = append(m.Samples, model.Sample{Offset: time.Duration(i+1) * time.Second, Value: float64(s) * 8 / 1e6})
			}
			stats := engine.SampleStats(m.Samples)
			if data.Max > 0 {
				stats.Peak = float64(data.Max) * 8 / 1e6
			} else if stats.Peak == 0 {
				stats.Peak = m.Value
			}
			m.Stats = &stats
			m.HasValue = true
			m.Status = model.StatusSuccess
			m.FailureOwner = ""
			m.Message = ""
			return m
		}
	}
	if v, ok := first(avgType); ok {
		var data valueUint64
		if json.Unmarshal([]byte(v.Payload), &data) == nil && data.Value > 0 {
			m.Value = float64(data.Value) * 8 / 1e6
			stats := model.Stats{Count: 1, Mean: m.Value, Peak: m.Value, Max: m.Value, Min: m.Value}
			if mv, mok := first(maxType); mok {
				var mdata valueUint64
				if json.Unmarshal([]byte(mv.Payload), &mdata) == nil && mdata.Value > 0 {
					stats.Peak = float64(mdata.Value) * 8 / 1e6
					stats.Max = stats.Peak
				}
			}
			m.Stats = &stats
			m.HasValue = true
			m.Status = model.StatusSuccess
			m.FailureOwner = ""
			m.Message = ""
			return m
		}
	}
	return m
}

func decodeLatencyMatrix(
	base model.Measurement,
	first func(string) (MatrixResponse, bool),
	primaryType, maxType, sdType, totalType, httpCodeType string,
) model.Measurement {
	m := base
	v, ok := first(primaryType)
	if !ok {
		return m
	}
	var data valueUint16
	if json.Unmarshal([]byte(v.Payload), &data) != nil || data.Value == 0 || data.Value == 65535 {
		return m
	}
	m.Value = float64(data.Value)
	m.HasValue = true
	m.Status = model.StatusSuccess
	m.FailureOwner = ""
	m.Message = ""

	var (
		hasStats bool
		stats    model.Stats
	)
	if tv, tok := first(totalType); tok {
		var total totalValues
		if json.Unmarshal([]byte(tv.Payload), &total) == nil && len(total.Values) > 0 {
			for i, val := range total.Values {
				if val == 0 || val == 65535 {
					continue
				}
				m.Samples = append(m.Samples, model.Sample{
					Offset: time.Duration(i+1) * time.Second,
					Value:  float64(val),
				})
			}
			if len(m.Samples) > 0 {
				stats = engine.SampleStats(m.Samples)
				hasStats = true
			}
		}
	}
	if mv, mok := first(maxType); mok {
		var mx valueUint16
		if json.Unmarshal([]byte(mv.Payload), &mx) == nil && mx.Value > 0 && mx.Value < 65535 {
			if !hasStats {
				stats = model.Stats{Count: 1, Mean: m.Value, Min: m.Value}
				hasStats = true
			}
			stats.Max = float64(mx.Value)
			stats.Peak = float64(mx.Value)
		}
	}
	if sv, sok := first(sdType); sok {
		var sd valueFloat
		if json.Unmarshal([]byte(sv.Payload), &sd) == nil && sd.Value >= 0 && !math.IsNaN(sd.Value) && !math.IsInf(sd.Value, 0) {
			if !hasStats {
				stats = model.Stats{Count: 1, Mean: m.Value, Min: m.Value, Max: m.Value, Peak: m.Value}
				hasStats = true
			}
			stats.StdDev = sd.Value
		}
	}
	if hasStats {
		m.Stats = &stats
	}

	if httpCodeType != "" {
		if cv, cok := first(httpCodeType); cok {
			var codes statusCodes
			if json.Unmarshal([]byte(cv.Payload), &codes) == nil {
				lastCode := 0
				for _, code := range codes.Values {
					if code >= 100 && code < 600 {
						lastCode = code
					}
				}
				if lastCode > 0 {
					m.HasText = true
					m.Text = fmt.Sprintf("%d", lastCode)
					if lastCode >= 400 {
						m.Status = model.StatusRestricted
						m.FailureOwner = model.OwnerTarget
						m.Message = fmt.Sprintf("target responded with HTTP %d", lastCode)
					}
				}
			}
		}
	}
	return m
}

func decodePacketLossMatrix(base model.Measurement, first func(string) (MatrixResponse, bool)) model.Measurement {
	m := base
	v, ok := first(MatrixPacketLoss)
	if !ok {
		return m
	}
	var data struct {
		Value *float64 `json:"Value"`
	}
	if json.Unmarshal([]byte(v.Payload), &data) != nil || data.Value == nil || math.IsNaN(*data.Value) || math.IsInf(*data.Value, 0) || *data.Value < 0 {
		m.Status = model.StatusUnknown
		m.FailureOwner = ""
		m.Message = "packet loss returned no usable value"
		return m
	}
	val := *data.Value
	if val > 100 {
		val = 100
	}
	m.HasValue = true
	m.Value = val
	m.Status = model.StatusSuccess
	m.FailureOwner = ""
	m.Message = ""
	return m
}

func decodeUDPMatrix(base model.Measurement, first func(string) (MatrixResponse, bool)) model.Measurement {
	m := base
	v, ok := first(MatrixUDPType)
	if !ok {
		return m
	}
	var data valueString
	if json.Unmarshal([]byte(v.Payload), &data) != nil {
		m.Status = model.StatusUnknown
		m.FailureOwner = ""
		m.NATType = model.NATUnknown
		m.Message = "malformed UDP type payload"
		return m
	}
	raw := strings.TrimSpace(data.Value)
	norm := strings.ToLower(strings.NewReplacer(" ", "", "_", "", "-", "").Replace(raw))
	switch norm {
	case "", "unknown", "na", "n/a", "error", "fail", "failed", "timeout":
		m.Status = model.StatusUnknown
		m.FailureOwner = ""
		m.NATType = model.NATUnknown
		m.HasText = true
		m.Text = "Unknown"
		m.Message = raw
	case "fullcone", "openinternet", "symmetricudpfirewall":
		m.Status = model.StatusSuccess
		m.FailureOwner = ""
		m.NATType = model.NATFullCone
		m.HasText = true
		m.Text = "Full Cone"
		m.Message = ""
	case "restrictedcone", "addressrestrictedcone":
		m.Status = model.StatusSuccess
		m.FailureOwner = ""
		m.NATType = model.NATRestrictedCone
		m.HasText = true
		m.Text = "Restricted Cone"
		m.Message = ""
	case "portrestrictedcone":
		m.Status = model.StatusSuccess
		m.FailureOwner = ""
		m.NATType = model.NATPortRestrictedCone
		m.HasText = true
		m.Text = "Port Restricted Cone"
		m.Message = ""
	case "symmetric", "symmetricnat":
		m.Status = model.StatusSuccess
		m.FailureOwner = ""
		m.NATType = model.NATSymmetric
		m.HasText = true
		m.Text = "Symmetric"
		m.Message = ""
	case "udpblocked", "blocked", "block":
		m.Status = model.StatusRestricted
		m.FailureOwner = model.OwnerNode
		m.NATType = model.NATUDPBlocked
		m.HasText = true
		m.Text = "UDP Blocked"
		m.Message = "UDP blocked"
	case "unsupported", "notsupported":
		m.Status = model.StatusUnsupported
		m.FailureOwner = model.OwnerNode
		m.NATType = model.NATUnsupported
		m.HasText = true
		m.Text = "Unsupported"
		m.Message = "UDP unsupported"
	default:
		m.Status = model.StatusSuccess
		m.FailureOwner = ""
		m.NATType = model.NATUnknown
		m.HasText = true
		m.Text = raw
		m.Message = ""
	}
	return m
}

func decodeHijackMatrix(base model.Measurement, first func(string) (MatrixResponse, bool)) model.Measurement {
	m := base
	v, ok := first(MatrixHijack)
	if !ok {
		return m
	}
	var data hijackResult
	if json.Unmarshal([]byte(v.Payload), &data) != nil {
		m.Status = model.StatusUnknown
		m.FailureOwner = ""
		m.Message = "malformed hijack detection payload"
		return m
	}
	speedIP := strings.TrimSpace(data.SpeedIP)
	realIP := strings.TrimSpace(data.RealIP)
	if data.Hijacked != nil {
		val := 0.0
		if *data.Hijacked {
			val = 1
		}
		m.HasValue = true
		m.Value = val
		m.HasText = true
		m.Text = fmt.Sprintf("Hijacked=%d", int(val))
		m.Status = model.StatusSuccess
		m.FailureOwner = ""
		m.Message = formatHijackMessage(speedIP, realIP)
		return m
	}
	if speedIP != "" && realIP != "" {
		hijacked := speedIP != realIP
		val := 0.0
		if hijacked {
			val = 1
		}
		m.HasValue = true
		m.Value = val
		m.HasText = true
		m.Text = fmt.Sprintf("Hijacked=%d", int(val))
		m.Status = model.StatusSuccess
		m.FailureOwner = ""
		m.Message = formatHijackMessage(speedIP, realIP)
		return m
	}
	m.Status = model.StatusUnknown
	m.FailureOwner = ""
	m.Message = "hijack detection returned no IP data"
	return m
}

func formatHijackMessage(speedIP, realIP string) string {
	var parts []string
	if speedIP != "" {
		parts = append(parts, "speed_ip="+speedIP)
	}
	if realIP != "" {
		parts = append(parts, "real_ip="+realIP)
	}
	return strings.Join(parts, "; ")
}

func decodeInboundGeoMatrix(base model.Measurement, first func(string) (MatrixResponse, bool)) model.Measurement {
	m := base
	v, ok := first(MatrixInboundGeoIP)
	if !ok {
		return m
	}
	var geo geoResult
	if json.Unmarshal([]byte(v.Payload), &geo) != nil {
		m.Status = model.StatusUnknown
		m.FailureOwner = ""
		m.Message = "malformed inbound geoip payload"
		return m
	}
	infos := collectUniqueGeoInfos(geo)
	if len(infos) == 0 {
		m.Status = model.StatusUnknown
		m.FailureOwner = ""
		m.Message = "inbound geoip returned no IP"
		return m
	}
	ips := make([]string, 0, len(infos))
	entries := make([]netinfo.Network, 0, len(infos))
	for _, info := range infos {
		ips = append(ips, info.IP)
		entries = append(entries, geoInfoToNetinfo(info))
	}
	m.Status = model.StatusSuccess
	m.FailureOwner = ""
	m.HasText = true
	m.Text = strings.Join(ips, " ")
	m.Entries = entries
	primaryNet := entries[0]
	m.Network = &primaryNet
	m.Message = geoInfoToEchoNetwork(infos[0]).String()
	return m
}

func decodeOutboundGeoMatrix(base model.Measurement, itemID string, first func(string) (MatrixResponse, bool)) model.Measurement {
	m := base
	v, ok := first(MatrixOutboundGeoIP)
	if !ok {
		return m
	}
	var geo geoResult
	if json.Unmarshal([]byte(v.Payload), &geo) != nil {
		m.Status = model.StatusUnknown
		m.FailureOwner = ""
		m.Message = "malformed outbound geoip payload"
		return m
	}
	var chosen *geoInfo
	switch itemID {
	case engine.ItemExitV4:
		chosen = pickGeoByFamily(geo, false)
	case engine.ItemExitV6:
		chosen = pickGeoByFamily(geo, true)
	default:
		chosen = pickPrimaryGeo(geo)
	}
	if chosen == nil || strings.TrimSpace(chosen.IP) == "" {
		m.Status = model.StatusUnknown
		m.FailureOwner = ""
		m.Message = "outbound geoip returned no matching stack"
		return m
	}
	loc := geoLocationDisplay(chosen)
	if loc == "" {
		loc = "未知"
	}
	m.Status = model.StatusSuccess
	m.FailureOwner = ""
	m.HasText = true
	m.Text = fmt.Sprintf("ExitIP: %s Location: %s", chosen.IP, loc)
	netMeta := geoInfoToNetinfo(chosen)
	m.Network = &netMeta
	m.Message = geoInfoToEchoNetwork(chosen).String()
	return m
}

func collectUniqueGeoInfos(geo geoResult) []*geoInfo {
	var all []*geoInfo
	seen := map[string]bool{}
	add := func(info *geoInfo) {
		if info == nil {
			return
		}
		ip := strings.TrimSpace(info.IP)
		if ip == "" {
			return
		}
		addr, err := netip.ParseAddr(strings.Trim(ip, "[]"))
		if err != nil {
			return
		}
		canon := addr.Unmap().String()
		if seen[canon] {
			return
		}
		seen[canon] = true
		cp := *info
		cp.IP = canon
		if addr.Unmap().Is6() {
			cp.StackType = "IPv6"
		} else {
			cp.StackType = "IPv4"
		}
		all = append(all, &cp)
	}
	for _, info := range geo.IPv4Stack {
		add(info)
	}
	for _, info := range geo.IPv6Stack {
		add(info)
	}
	add(geo.MainStack)
	return all
}

func pickPrimaryGeo(geo geoResult) *geoInfo {
	if geo.MainStack != nil && strings.TrimSpace(geo.MainStack.IP) != "" {
		if addr, err := netip.ParseAddr(strings.Trim(strings.TrimSpace(geo.MainStack.IP), "[]")); err == nil {
			cp := *geo.MainStack
			cp.IP = addr.Unmap().String()
			return &cp
		}
	}
	if v4 := pickGeoByFamily(geo, false); v4 != nil {
		return v4
	}
	return pickGeoByFamily(geo, true)
}

func pickGeoByFamily(geo geoResult, wantV6 bool) *geoInfo {
	check := func(info *geoInfo) *geoInfo {
		if info == nil {
			return nil
		}
		addr, err := netip.ParseAddr(strings.Trim(strings.TrimSpace(info.IP), "[]"))
		if err != nil {
			return nil
		}
		u := addr.Unmap()
		if u.Is6() != wantV6 {
			return nil
		}
		cp := *info
		cp.IP = u.String()
		return &cp
	}
	if wantV6 {
		for _, info := range geo.IPv6Stack {
			if c := check(info); c != nil {
				return c
			}
		}
	} else {
		for _, info := range geo.IPv4Stack {
			if c := check(info); c != nil {
				return c
			}
		}
	}
	return check(geo.MainStack)
}

func geoLocationDisplay(info *geoInfo) string {
	if info == nil {
		return ""
	}
	if cc := netinfo.CanonicalCountry(info.CountryCode); cc != "" {
		return cc
	}
	if cc := netinfo.CountryCodeFromName(info.Country); cc != "" {
		return cc
	}
	country := strings.TrimSpace(info.Country)
	if strings.EqualFold(country, "unknown") || country == "未知" || strings.EqualFold(country, "n/a") {
		return ""
	}
	return country
}

func geoInfoToNetinfo(info *geoInfo) netinfo.Network {
	var n netinfo.Network
	if info == nil {
		return n
	}
	if addr, err := netip.ParseAddr(strings.Trim(strings.TrimSpace(info.IP), "[]")); err == nil {
		u := addr.Unmap()
		if u.Is6() {
			n.Family = "IPv6"
			n.CIDR = netip.PrefixFrom(u, 48).Masked().String()
		} else {
			n.Family = "IPv4"
			n.CIDR = netip.PrefixFrom(u, 24).Masked().String()
		}
	} else if strings.EqualFold(info.StackType, "IPv6") || strings.Contains(info.IP, ":") {
		n.Family = "IPv6"
	} else {
		n.Family = "IPv4"
	}
	if cc := netinfo.CanonicalCountry(info.CountryCode); cc != "" {
		n.Country = cc
	} else if cc := netinfo.CountryCodeFromName(info.Country); cc != "" {
		n.Country = cc
	}
	if info.ASN > 0 {
		n.ASN = uint32(info.ASN)
	}
	org := strings.TrimSpace(info.ASNOrg)
	if org == "" {
		org = strings.TrimSpace(info.Organization)
	}
	if org == "" {
		org = strings.TrimSpace(info.ISP)
	}
	n.Organization = org
	return n
}

func geoInfoToEchoNetwork(info *geoInfo) engine.EchoNetwork {
	if info == nil {
		return engine.EchoNetwork{}
	}
	var e engine.EchoNetwork
	if info.ASN > 0 {
		e.ASN = fmt.Sprintf("AS%d", info.ASN)
	}
	org := strings.TrimSpace(info.ASNOrg)
	if org == "" {
		org = strings.TrimSpace(info.Organization)
	}
	e.Organization = org
	e.ISP = strings.TrimSpace(info.ISP)
	return e
}

func decodeScriptFromResponses(base model.Measurement, responses []MatrixResponse, bp bridgedScriptPlan) (model.Measurement, model.ScriptRun, bool) {
	for _, mr := range responses {
		var sr scriptResult
		if json.Unmarshal([]byte(mr.Payload), &sr) != nil {
			continue
		}
		if sr.Key != bp.ScriptID {
			continue
		}
		m, run := decodeScriptMeasurement(base, sr, bp)
		return m, run, true
	}
	return base, model.ScriptRun{}, false
}
