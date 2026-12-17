package compat

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

func decodePayload[T any](t *testing.T, matrix MatrixResponse) T {
	t.Helper()
	var out T
	if err := json.Unmarshal([]byte(matrix.Payload), &out); err != nil {
		t.Fatalf("decode %s payload %q: %v", matrix.Type, matrix.Payload, err)
	}
	return out
}

func TestBuildEntrySlotMapsMatricesToReferencePayloads(t *testing.T) {
	req := Request{
		Options: Options{Matrices: []MatrixEntry{
			{Type: MatrixRTTPing},
			{Type: MatrixMaxRTTPing},
			{Type: MatrixTotalRTTPing},
			{Type: MatrixSDRTT},
			{Type: MatrixAverageSpeed},
			{Type: MatrixMaxSpeed},
			{Type: MatrixPerSecondSpeed},
			{Type: MatrixAverageUpload},
			{Type: MatrixUDPType},
			{Type: MatrixOutboundGeoIP},
			{Type: MatrixInboundGeoIP},
			{Type: MatrixScriptTest, Params: "s1"},
			{Type: "WEIRD_MATRIX"},
		}},
		Configs: Configs{Scripts: []Script{{
			ID: "s1", Type: "media", Content: "function Export(){return {success:true,text:'ok'}}",
		}}},
	}
	plans, scripts := buildPlans(req)
	task := &preparedTask{Request: req, Plans: plans, Scripts: scripts, Selection: buildSelection(plans)}
	if len(scripts) != 1 {
		t.Fatalf("scripts mapped = %d, want 1", len(scripts))
	}
	scriptID := scripts[0].Script.ID
	scriptItem := scripts[0].Script.ItemID

	node := preparedNode{Name: "n0", Address: "1.2.3.4:443", Protocol: "ss", NodeID: "n0#0"}
	outcome := NodeResult{
		Measurements: []model.Measurement{
			{
				ItemID: engine.ItemTCPPing, Status: model.StatusSuccess, HasValue: true, Value: 42.4,
				Stats:   &model.Stats{Count: 3, Max: 55, StdDev: 3.2, Peak: 55},
				Samples: []model.Sample{{Offset: time.Second, Value: 10}, {Offset: 2 * time.Second, Value: 20}, {Offset: 3 * time.Second, Value: -1}},
			},
			{
				ItemID: engine.ItemDownload, Status: model.StatusSuccess, HasValue: true, Value: 100,
				Stats:   &model.Stats{Count: 2, Max: 120, Peak: 120},
				Samples: []model.Sample{{Offset: time.Second, Value: 90}, {Offset: 2 * time.Second, Value: 110}},
			},
			{ItemID: engine.ItemUpload, Status: model.StatusSuccess, HasValue: true, Value: 50},
			{ItemID: engine.ItemUDP, Status: model.StatusSuccess, HasText: true, Text: "org"},
			{ItemID: engine.ItemExitIP, Status: model.StatusSuccess, HasText: true, Text: "ExitIP: 1.2.3.4 Location: US"},
			{ItemID: engine.ItemNodeEntry, Status: model.StatusSuccess, HasText: true, Text: "5.6.7.8"},
			{ItemID: scriptItem, Status: model.StatusSuccess, HasText: true, Text: "ok", ScriptColor: "#ffffff", ScriptBackground: "#22c55e"},
		},
		ScriptRuns: []model.ScriptRun{{
			ScriptID: scriptID, Status: model.StatusSuccess, Duration: 5 * time.Millisecond,
		}},
	}
	slot := buildEntrySlot(task, node, outcome)
	if len(slot.Matrices) != len(plans) {
		t.Fatalf("matrices = %d, want %d", len(slot.Matrices), len(plans))
	}
	if slot.ProxyInfo.Name != "n0" || slot.ProxyInfo.Address != "1.2.3.4:443" || slot.ProxyInfo.Type != "ss" {
		t.Fatalf("proxy info = %+v", slot.ProxyInfo)
	}

	if got := decodePayload[valueUint16](t, slot.Matrices[0]).Value; got != 42 {
		t.Fatalf("RTT = %d, want 42", got)
	}
	if got := decodePayload[valueUint16](t, slot.Matrices[1]).Value; got != 55 {
		t.Fatalf("max RTT = %d, want 55", got)
	}
	if got := decodePayload[totalValues](t, slot.Matrices[2]).Values; len(got) != 2 || got[0] != 10 || got[1] != 20 {
		t.Fatalf("total RTT = %v", got)
	}
	if got := decodePayload[valueFloat](t, slot.Matrices[3]).Value; got != 3.2 {
		t.Fatalf("SD RTT = %v", got)
	}
	if got := decodePayload[valueUint64](t, slot.Matrices[4]).Value; got != 12_500_000 {
		t.Fatalf("average speed = %d bytes/s", got)
	}
	if got := decodePayload[valueUint64](t, slot.Matrices[5]).Value; got != 15_000_000 {
		t.Fatalf("max speed = %d bytes/s", got)
	}
	perSecond := decodePayload[perSecondSpeed](t, slot.Matrices[6])
	if perSecond.Average != 12_500_000 || perSecond.Max != 15_000_000 ||
		len(perSecond.Speeds) != 2 || perSecond.Speeds[0] != 11_250_000 || perSecond.Speeds[1] != 13_750_000 {
		t.Fatalf("per-second speed = %+v", perSecond)
	}
	if got := decodePayload[valueUint64](t, slot.Matrices[7]).Value; got != 6_250_000 {
		t.Fatalf("average upload = %d bytes/s", got)
	}
	if got := decodePayload[valueString](t, slot.Matrices[8]).Value; got != "org" {
		t.Fatalf("UDP type = %q", got)
	}
	geo := decodePayload[geoResult](t, slot.Matrices[9])
	if geo.MainStack == nil || geo.MainStack.IP != "1.2.3.4" || len(geo.IPv4Stack) != 1 || geo.IPv4Stack[0].IP != "1.2.3.4" ||
		geo.IPv4Stack[0].Country != "US" || geo.IPv4Stack[0].CountryCode != "US" {
		t.Fatalf("outbound geo = %+v", geo)
	}
	if geo.IPv4Stack[0].ContinentCode != "" {
		t.Fatalf("country code was reported as a continent code: %+v", geo.IPv4Stack[0])
	}
	// An unmapped continent must be omitted, not emitted as an empty string or
	// a country code.
	if strings.Contains(slot.Matrices[9].Payload, `"continent_code"`) {
		t.Fatalf("continent_code should be omitted when unmapped: %s", slot.Matrices[9].Payload)
	}
	inbound := decodePayload[geoResult](t, slot.Matrices[10])
	if len(inbound.IPv4Stack) != 1 || inbound.IPv4Stack[0].IP != "5.6.7.8" ||
		inbound.IPv4Stack[0].Country != "" {
		t.Fatalf("inbound geo = %+v", inbound)
	}
	script := decodePayload[scriptResult](t, slot.Matrices[11])
	if script.Key != "s1" || script.Text != "ok" || script.TimeElapsed != 5 {
		t.Fatalf("script payload = %+v", script)
	}
	invalid := slot.Matrices[12]
	if invalid.Type != MatrixInvalid || invalid.Payload != "{}" {
		t.Fatalf("unknown matrix = %+v", invalid)
	}
}

func TestBuildEntrySlotMapsHijackFromEngineIPMeasurements(t *testing.T) {
	req := Request{Options: Options{Matrices: []MatrixEntry{{Type: MatrixHijack}}}}
	plans, scripts := buildPlans(req)
	task := &preparedTask{Request: req, Plans: plans, Scripts: scripts, Selection: buildSelection(plans)}
	// The hijack payload needs real addresses, so selection must request the
	// engine's exit and entry IP items alongside the comparison.
	for _, id := range []string{engine.ItemSpeedHijack, engine.ItemExitIP, engine.ItemEntryIP} {
		if !task.Selection.IsSelected(id) {
			t.Fatalf("hijack selection is missing %s: %+v", id, task.Selection.Selected)
		}
		if _, ok := task.Selection.Item(id); !ok {
			t.Fatalf("hijack selection does not offer %s", id)
		}
	}
	node := preparedNode{Name: "n0", Address: "1.2.3.4:443", Protocol: "ss", NodeID: "n0#0"}
	outcome := NodeResult{Measurements: []model.Measurement{
		{ItemID: engine.ItemSpeedHijack, Status: model.StatusSuccess, HasValue: true, Value: 1, HasText: true, Text: "Hijacked=1"},
		{ItemID: engine.ItemExitIP, Status: model.StatusSuccess, HasText: true, Text: "ExitIP: 203.0.113.7 Location: US"},
		{ItemID: engine.ItemEntryIP, Status: model.StatusSuccess, HasText: true, Text: "EntryIP: 198.51.100.9 Location: SG"},
	}}
	slot := buildEntrySlot(task, node, outcome)
	if len(slot.Matrices) != 1 || slot.Matrices[0].Type != MatrixHijack {
		t.Fatalf("hijack matrices = %+v", slot.Matrices)
	}
	hijack := decodePayload[hijackResult](t, slot.Matrices[0])
	if hijack.SpeedIP != "203.0.113.7" {
		t.Fatalf("SpeedIP = %q, want the engine exit IP", hijack.SpeedIP)
	}
	if hijack.RealIP != "198.51.100.9" {
		t.Fatalf("RealIP = %q, want the engine entry IP", hijack.RealIP)
	}
	if hijack.Hijacked == nil || !*hijack.Hijacked {
		t.Fatalf("Hijacked = %v, want the engine's decision", hijack.Hijacked)
	}
}

func TestBuildEntrySlotHijackLeavesUnavailableIPsEmpty(t *testing.T) {
	req := Request{Options: Options{Matrices: []MatrixEntry{{Type: MatrixHijack}}}}
	plans, scripts := buildPlans(req)
	task := &preparedTask{Request: req, Plans: plans, Scripts: scripts, Selection: buildSelection(plans)}
	node := preparedNode{Name: "n0", Protocol: "ss", NodeID: "n0#0"}
	outcome := NodeResult{Measurements: []model.Measurement{
		{ItemID: engine.ItemSpeedHijack, Status: model.StatusUnknown, HasText: false},
	}}
	hijack := decodePayload[hijackResult](t, buildEntrySlot(task, node, outcome).Matrices[0])
	if hijack.SpeedIP != "" || hijack.RealIP != "" {
		t.Fatalf("unavailable IPs were fabricated: %+v", hijack)
	}
	if hijack.Hijacked != nil {
		t.Fatalf("undecidable verdict was reported: %v", *hijack.Hijacked)
	}
}

func TestBuildEntrySlotKeepsFailedValuesDistinct(t *testing.T) {
	req := Request{Options: Options{Matrices: []MatrixEntry{
		{Type: MatrixRTTPing},
		{Type: MatrixAverageSpeed},
	}}}
	plans, scripts := buildPlans(req)
	task := &preparedTask{Request: req, Plans: plans, Scripts: scripts, Selection: buildSelection(plans)}
	node := preparedNode{Name: "n0", Protocol: "ss", NodeID: "n0#0"}
	outcome := NodeResult{
		Failure: &model.Failure{Code: "node_setup", Owner: model.OwnerKernel, Message: "bad config"},
		Measurements: []model.Measurement{
			{ItemID: engine.ItemTCPPing, Status: model.StatusFailed, FailureOwner: model.OwnerNode, Message: "dial failed"},
			{ItemID: engine.ItemDownload, Status: model.StatusFailed, FailureOwner: model.OwnerTarget, Message: "target 403"},
		},
	}
	slot := buildEntrySlot(task, node, outcome)
	if got := decodePayload[valueUint16](t, slot.Matrices[0]).Value; got != 0 {
		t.Fatalf("failed RTT = %d, want 0", got)
	}
	if got := decodePayload[valueUint64](t, slot.Matrices[1]).Value; got != 0 {
		t.Fatalf("failed speed = %d, want 0", got)
	}
	// The internal attribution stays on the measurements, not invented on the
	// wire: node failure and target failure are distinguishable to the backend.
	if outcome.Measurements[0].FailureOwner != model.OwnerNode ||
		outcome.Measurements[1].FailureOwner != model.OwnerTarget {
		t.Fatalf("failure owners were not preserved: %+v", outcome.Measurements)
	}
}

func TestFailureOutcomeAttributesMalformedPayloadToInput(t *testing.T) {
	node := parseNode(0, Node{Name: "0", Payload: "not: [valid"})
	if node.Failure == nil || node.Failure.Owner != model.OwnerInput {
		t.Fatalf("malformed payload failure = %+v, want input owner", node.Failure)
	}
	task := &preparedTask{
		TaskID: "task-1", BackendID: "backend-1",
		Selection: selectionForIDs(engine.ItemTCPPing),
	}
	outcome := failureOutcome(task, node)
	if len(outcome.Measurements) != 1 || outcome.Measurements[0].FailureOwner != model.OwnerInput {
		t.Fatalf("failure outcome = %+v", outcome)
	}
	if got := outcome.Measurements[0]; got.TaskID != "task-1" || got.BackendID != "backend-1" {
		t.Fatalf("failure measurement identity = %+v", got)
	}
	if outcome.Failure == nil || outcome.Failure.TaskID != "task-1" || outcome.Failure.BackendID != "backend-1" {
		t.Fatalf("failure identity = %+v", outcome.Failure)
	}
}

func TestParseNodeAcceptsPublishedClientDictPayload(t *testing.T) {
	// The published client serialises each Clash proxy with Python's str(dict),
	// which YAML can read as a flow mapping with single-quoted scalars.
	payload := "{'name': 'py-node', 'type': 'ss', 'server': '1.2.3.4', 'port': 8388, 'cipher': 'aes-128-gcm', 'password': 'p', 'udp': True}"
	node := parseNode(0, Node{Name: "0", Payload: payload})
	if node.Failure != nil {
		t.Fatalf("python dict payload was rejected: %v", node.Failure)
	}
	if node.Name != "py-node" || node.Protocol != "ss" || node.Address != "1.2.3.4:8388" {
		t.Fatalf("parsed node = %+v", node)
	}
	if !node.Proxy.SupportsUDP() {
		t.Fatal("udp flag was not retained")
	}
}

func TestParseNodePreservesNestedConfig(t *testing.T) {
	payload := `name: nested
type: vmess
server: example.com
port: 443
udp: true
ws-opts:
  path: /ws
  headers:
    Host: cdn.example.com
`
	node := parseNode(0, Node{Name: "0", Payload: payload})
	if node.Failure != nil {
		t.Fatalf("parse failure: %v", node.Failure)
	}
	if node.Name != "nested" || node.Protocol != "vmess" || node.Address != "example.com:443" {
		t.Fatalf("parsed node = %+v", node)
	}
	opts, ok := node.Proxy.Config["ws-opts"].(map[string]any)
	if !ok || opts["path"] != "/ws" {
		t.Fatalf("nested transport config was flattened: %+v", node.Proxy.Config)
	}
	if !node.Proxy.SupportsUDP() {
		t.Fatal("udp option was not retained")
	}
}
