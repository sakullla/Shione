package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestExportNodesSingBoxFormatNodeIDsPermissionsAndZeroQuota(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")

	const singBoxYAML = `proxies:
  - name: "Fast VLESS"
    type: vless
    server: 198.51.100.11
    port: 443
    uuid: 11111111-1111-1111-1111-111111111111
    tls: true
    servername: fast.example.com
    flow: xtls-rprx-vision
    client-fingerprint: chrome
    reality-opts:
      public-key: AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
      short-id: 01234567
  - name: "Trojan WS"
    type: trojan
    server: 198.51.100.12
    port: 443
    password: tr-secret-password
    sni: ws.example.com
    network: ws
    ws-opts:
      path: /ws
      headers:
        Host: ws.example.com
        X-Custom: keep-me
  - name: "Complex SS"
    type: ss
    server: 198.51.100.13
    port: 8388
    cipher: aes-128-gcm
    password: ss-secret-password
    dialer-proxy: relay-hop
  - name: "Legacy SSR"
    type: ssr
    server: 198.51.100.14
    port: 8388
    cipher: aes-128-cfb
    password: ssr-secret-password
    protocol: origin
    obfs: plain
`

	env.executors["b1"] = &exportTestExecutor{fakeExecutor: fakeExecutor{
		runFn: func(req worker.ExecRequest) (worker.ExecResult, error) {
			out := worker.ExecResult{TaskID: req.TaskID, BackendID: req.BackendID, Attempt: req.Attempt}
			now := time.Now()
			for _, n := range req.Nodes {
				switch n.Name {
				case "Fast VLESS":
					out.Measurements = append(out.Measurements,
						model.Measurement{TaskID: req.TaskID, BackendID: "b1", NodeID: n.InstanceID, ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 38.0, TestedAt: now, Attempt: req.Attempt},
						model.Measurement{TaskID: req.TaskID, BackendID: "b1", NodeID: n.InstanceID, ItemID: engine.ItemDownload, Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 150.0, TestedAt: now, Attempt: req.Attempt},
						model.Measurement{TaskID: req.TaskID, BackendID: "b1", NodeID: n.InstanceID, ItemID: engine.ItemExitIP, Kind: model.MetricTopology, Status: model.StatusSuccess, HasText: true, Text: "ExitIP: 203.0.113.11 Location: US", TestedAt: now, Attempt: req.Attempt},
					)
				case "Trojan WS":
					out.Measurements = append(out.Measurements,
						model.Measurement{TaskID: req.TaskID, BackendID: "b1", NodeID: n.InstanceID, ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 72.0, TestedAt: now, Attempt: req.Attempt},
						model.Measurement{TaskID: req.TaskID, BackendID: "b1", NodeID: n.InstanceID, ItemID: engine.ItemDownload, Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 85.0, TestedAt: now, Attempt: req.Attempt},
						model.Measurement{TaskID: req.TaskID, BackendID: "b1", NodeID: n.InstanceID, ItemID: engine.ItemExitIP, Kind: model.MetricTopology, Status: model.StatusSuccess, HasText: true, Text: "ExitIP: 203.0.113.12 Location: JP", TestedAt: now, Attempt: req.Attempt},
					)
				case "Complex SS":
					out.Measurements = append(out.Measurements,
						model.Measurement{TaskID: req.TaskID, BackendID: "b1", NodeID: n.InstanceID, ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 55.0, TestedAt: now, Attempt: req.Attempt},
						model.Measurement{TaskID: req.TaskID, BackendID: "b1", NodeID: n.InstanceID, ItemID: engine.ItemDownload, Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 60.0, TestedAt: now, Attempt: req.Attempt},
					)
				case "Legacy SSR":
					out.Measurements = append(out.Measurements,
						model.Measurement{TaskID: req.TaskID, BackendID: "b1", NodeID: n.InstanceID, ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 90.0, TestedAt: now, Attempt: req.Attempt},
						model.Measurement{TaskID: req.TaskID, BackendID: "b1", NodeID: n.InstanceID, ItemID: engine.ItemDownload, Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 20.0, TestedAt: now, Attempt: req.Attempt},
					)
				}
			}
			return out, nil
		},
	}}

	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b1", Name: "b1", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:9"},
			{Purpose: engine.PurposeDownload, URL: "http://127.0.0.1:9/dl", SizeBytes: 1024},
			{Purpose: engine.PurposeExitEcho, URL: "http://127.0.0.1:9/exit"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	c := env.ctrl
	c.SetGroupMemberVerifier(func(_ context.Context, _ string, tg string) (GroupMembership, error) {
		return GroupMembership{Member: tg == "101" || tg == "102" || tg == "103", Admin: tg == "103"}, nil
	})
	const gid = "-5202"
	if _, err := c.AllocateGroup(ctx, "root", GroupAllocation{
		ID: gid, Name: "SingBoxG", Enabled: true, Backends: []string{"b1"},
		Limits: GroupLimits{Tasks: 10, UploadBytes: 1 << 30, DownloadBytes: 1 << 30},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ConfigureGroup(ctx, "103", gid, GroupPolicy{
		Enabled: true, Backends: []string{"b1"},
		Limits: GroupLimits{Tasks: 10, UploadBytes: 1 << 30, DownloadBytes: 1 << 30},
	}); err != nil {
		t.Fatal(err)
	}

	task, err := c.Submit(ctx, "101", SubmitRequest{
		GroupID:  gid,
		Input:    InputRequest{Kind: model.InputClashMeta, Value: singBoxYAML},
		Items:    []string{engine.ItemTCPPing, engine.ItemDownload, engine.ItemExitIP},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.DispatchTask(ctx, task.TaskID); err != nil {
		t.Fatal(err)
	}

	// Capture node IDs from the task record for node_ids subset testing.
	rec, err := c.actionTask(ctx, "101", task.TaskID, false)
	if err != nil {
		t.Fatal(err)
	}
	nodeIDByName := make(map[string]string, len(rec.Nodes))
	for _, n := range rec.Nodes {
		nodeIDByName[n.Name] = n.InstanceID
	}

	usageBefore, err := c.Usage(ctx, "101", gid)
	if err != nil {
		t.Fatal(err)
	}

	api := httptest.NewServer(NewServer(c, HeaderAuthenticator()).Handler())
	defer api.Close()
	endpoint := "/v1/tasks/" + task.TaskID + "/export-nodes"

	// 1. Strict permission boundaries: unauthenticated 401, non-initiators 403.
	if status, _ := apiDo(t, api.URL, http.MethodPost, endpoint, "", ExportNodesRequest{Format: ExportFormatSingBox}); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated singbox export status = %d, want 401", status)
	}
	for _, forbiddenActor := range []string{"102", "103", "root", "alice"} {
		status, body := apiDo(t, api.URL, http.MethodPost, endpoint, forbiddenActor, ExportNodesRequest{Format: ExportFormatSingBox})
		if status != http.StatusForbidden {
			t.Fatalf("non-initiator %s singbox export status = %d body=%s, want 403", forbiddenActor, status, body)
		}
		if strings.Contains(string(body), "198.51.100.") || strings.Contains(string(body), "tr-secret-password") {
			t.Fatalf("forbidden export leaked credentials: %s", body)
		}
	}

	// 2. Preview-only count with mixed exportable & skipped nodes (no content emitted).
	status, body := apiDo(t, api.URL, http.MethodPost, endpoint, "101", ExportNodesRequest{
		Format:      ExportFormatSingBox,
		PreviewOnly: true,
	})
	if status != http.StatusOK {
		t.Fatalf("singbox preview status = %d body=%s", status, body)
	}
	var previewResp ExportNodesResponse
	if err := json.Unmarshal(body, &previewResp); err != nil {
		t.Fatal(err)
	}
	if previewResp.Format != ExportFormatSingBox ||
		previewResp.TotalNodes != 4 || previewResp.MatchedCount != 4 ||
		previewResp.ExportedCount != 2 || previewResp.SkippedCount != 2 ||
		len(previewResp.Skipped) != 2 || previewResp.Content != "" {
		t.Fatalf("singbox preview = %+v, want total=4 matched=4 exported=2 skipped=2 empty content", previewResp)
	}
	if !strings.Contains(previewResp.Skipped[0].Reason, "dialer-proxy") || !strings.Contains(previewResp.Skipped[0].ReasonEN, "dialer-proxy") {
		t.Fatalf("skip[0] = %+v", previewResp.Skipped[0])
	}
	if !strings.Contains(previewResp.Skipped[1].Reason, "ssr") || !strings.Contains(previewResp.Skipped[1].ReasonEN, "ssr") {
		t.Fatalf("skip[1] = %+v", previewResp.Skipped[1])
	}

	// 3. Full sing-box JSON export with with_metrics naming (and format alias "singbox").
	status, body = apiDo(t, api.URL, http.MethodPost, endpoint, "101", ExportNodesRequest{
		Format: "singbox",
		Naming: ExportNamingWithMetrics,
	})
	if status != http.StatusOK {
		t.Fatalf("singbox full export status = %d body=%s", status, body)
	}
	var fullResp ExportNodesResponse
	if err := json.Unmarshal(body, &fullResp); err != nil {
		t.Fatal(err)
	}
	if fullResp.Format != ExportFormatSingBox ||
		fullResp.ContentType != "application/json; charset=utf-8" ||
		!strings.HasSuffix(fullResp.Filename, "-singbox.json") ||
		fullResp.ExportedCount != 2 || fullResp.SkippedCount != 2 {
		t.Fatalf("singbox full response meta = %+v", fullResp)
	}
	if strings.Contains(fullResp.Content, "203.0.113.") {
		t.Fatalf("singbox export leaked raw exit IP: %s", fullResp.Content)
	}
	var sbDoc struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal([]byte(fullResp.Content), &sbDoc); err != nil {
		t.Fatalf("invalid singbox JSON: %v\n%s", err, fullResp.Content)
	}
	if len(sbDoc.Outbounds) != 2 {
		t.Fatalf("outbounds len = %d, want 2", len(sbDoc.Outbounds))
	}
	if sbDoc.Outbounds[0]["tag"] != "Fast VLESS [US · 38ms · 150.0Mbps]" {
		t.Fatalf("outbound[0] tag = %v", sbDoc.Outbounds[0]["tag"])
	}
	if sbDoc.Outbounds[1]["tag"] != "Trojan WS [JP · 72ms · 85.0Mbps]" {
		t.Fatalf("outbound[1] tag = %v", sbDoc.Outbounds[1]["tag"])
	}
	// Verify Trojan WS preserved custom header in sing-box transport (unlike share links).
	trTransport, _ := sbDoc.Outbounds[1]["transport"].(map[string]any)
	trHeaders, _ := trTransport["headers"].(map[string]any)
	if trTransport["type"] != "ws" || trHeaders["X-Custom"] != "keep-me" {
		t.Fatalf("trojan ws transport lost custom header: %+v", trTransport)
	}

	// 4. node_ids subset filtering (original naming) exports only requested node(s).
	status, body = apiDo(t, api.URL, http.MethodPost, endpoint, "101", ExportNodesRequest{
		Format:  ExportFormatSingBox,
		Naming:  ExportNamingOriginal,
		NodeIDs: []string{nodeIDByName["Trojan WS"]},
	})
	if status != http.StatusOK {
		t.Fatalf("node_ids subset export status = %d body=%s", status, body)
	}
	var subResp ExportNodesResponse
	if err := json.Unmarshal(body, &subResp); err != nil {
		t.Fatal(err)
	}
	if subResp.MatchedCount != 1 || subResp.ExportedCount != 1 || subResp.SkippedCount != 0 {
		t.Fatalf("node_ids subset counts = %+v", subResp)
	}
	var subDoc struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal([]byte(subResp.Content), &subDoc); err != nil {
		t.Fatal(err)
	}
	if len(subDoc.Outbounds) != 1 || subDoc.Outbounds[0]["tag"] != "Trojan WS" {
		t.Fatalf("node_ids subset outbounds = %+v", subDoc.Outbounds)
	}

	// 5. Non-existent node_id -> 400 for export, 200 with matched=0 for preview_only.
	if status, _ = apiDo(t, api.URL, http.MethodPost, endpoint, "101", ExportNodesRequest{
		Format:  ExportFormatSingBox,
		NodeIDs: []string{"non-existent-node-id"},
	}); status != http.StatusBadRequest {
		t.Fatalf("non-existent node_id status = %d, want 400", status)
	}
	status, body = apiDo(t, api.URL, http.MethodPost, endpoint, "101", ExportNodesRequest{
		Format:      ExportFormatSingBox,
		NodeIDs:     []string{"non-existent-node-id"},
		PreviewOnly: true,
	})
	if status != http.StatusOK {
		t.Fatalf("non-existent node_id preview status = %d body=%s, want 200", status, body)
	}
	var zeroResp ExportNodesResponse
	_ = json.Unmarshal(body, &zeroResp)
	if zeroResp.MatchedCount != 0 || zeroResp.ExportedCount != 0 {
		t.Fatalf("zero preview = %+v", zeroResp)
	}

	// 6. All-skipped subset via node_ids -> 200 with exported=0, skipped=1, empty content.
	status, body = apiDo(t, api.URL, http.MethodPost, endpoint, "101", ExportNodesRequest{
		Format:  ExportFormatSingBox,
		NodeIDs: []string{nodeIDByName["Complex SS"]},
	})
	if status != http.StatusOK {
		t.Fatalf("all-skipped subset status = %d body=%s", status, body)
	}
	var allSkippedResp ExportNodesResponse
	_ = json.Unmarshal(body, &allSkippedResp)
	if allSkippedResp.MatchedCount != 1 || allSkippedResp.ExportedCount != 0 || allSkippedResp.SkippedCount != 1 || allSkippedResp.Content != "" {
		t.Fatalf("all-skipped subset resp = %+v", allSkippedResp)
	}

	// 7. Verify zero monthly quota consumption across all export operations.
	usageAfter, err := c.Usage(ctx, "101", gid)
	if err != nil {
		t.Fatal(err)
	}
	if usageAfter.Used != usageBefore.Used || usageAfter.Reserved != usageBefore.Reserved {
		t.Fatalf("sing-box export consumed quota: before=%+v after=%+v", usageBefore.Used, usageAfter.Used)
	}

	// 8. Zero-retention (ephemeral) task strictly refused with 409 (initiator) / 403 (others).
	ephTask, err := c.Submit(ctx, "101", SubmitRequest{
		GroupID:   gid,
		Input:     InputRequest{Kind: model.InputClashMeta, Value: singBoxYAML},
		Items:     []string{engine.ItemTCPPing},
		Backends:  []string{"b1"},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ephEndpoint := "/v1/tasks/" + ephTask.TaskID + "/export-nodes"
	if status, _ := apiDo(t, api.URL, http.MethodPost, ephEndpoint, "101", ExportNodesRequest{Format: ExportFormatSingBox}); status != http.StatusConflict {
		t.Fatalf("pending ephemeral singbox export (initiator) status = %d, want 409", status)
	}
	if status, _ := apiDo(t, api.URL, http.MethodPost, ephEndpoint, "103", ExportNodesRequest{Format: ExportFormatSingBox}); status != http.StatusForbidden {
		t.Fatalf("pending ephemeral singbox export (group admin) status = %d, want 403", status)
	}
	if err := c.DispatchTask(ctx, ephTask.TaskID); err != nil {
		t.Fatal(err)
	}
	if status, _ := apiDo(t, api.URL, http.MethodPost, ephEndpoint, "101", ExportNodesRequest{Format: ExportFormatSingBox}); status != http.StatusConflict {
		t.Fatalf("finalized ephemeral singbox export (initiator) status = %d, want 409", status)
	}
	if status, _ := apiDo(t, api.URL, http.MethodPost, ephEndpoint, "102", ExportNodesRequest{Format: ExportFormatSingBox}); status != http.StatusForbidden {
		t.Fatalf("finalized ephemeral singbox export (member) status = %d, want 403", status)
	}
}

func TestExportNodesProtectedGroupSubscriptionBoundary(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)

	const protectedYAML = `proxies:
  - name: "Group Secret VLESS"
    type: vless
    server: 198.51.100.77
    port: 443
    uuid: 22222222-2222-2222-2222-222222222222
    tls: true
    servername: secret.group.example
  - name: "Group Secret Trojan"
    type: trojan
    server: 198.51.100.78
    port: 443
    password: ultra-secret-group-password
    sni: trojan.group.example
`
	const adhocYAML = `proxies:
  - name: "Member Own SS"
    type: ss
    server: 198.51.100.88
    port: 8388
    cipher: aes-128-gcm
    password: member-own-password
`

	env.executors["b1"] = &exportTestExecutor{fakeExecutor: fakeExecutor{
		runFn: func(req worker.ExecRequest) (worker.ExecResult, error) {
			out := worker.ExecResult{TaskID: req.TaskID, BackendID: req.BackendID, Attempt: req.Attempt}
			now := time.Now()
			for _, n := range req.Nodes {
				out.Measurements = append(out.Measurements, model.Measurement{
					TaskID: req.TaskID, BackendID: "b1", NodeID: n.InstanceID,
					ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond,
					Status: model.StatusSuccess, HasValue: true, Value: 42.0, TestedAt: now, Attempt: req.Attempt,
				})
			}
			return out, nil
		},
	}}

	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b1", Name: "b1", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:9"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	c := env.ctrl
	// 201 = regular group member, 202 = group admin.
	c.SetGroupMemberVerifier(func(_ context.Context, _ string, tg string) (GroupMembership, error) {
		return GroupMembership{Member: tg == "201" || tg == "202", Admin: tg == "202"}, nil
	})
	const gid = "-5209"
	if _, err := c.AllocateGroup(ctx, "root", GroupAllocation{
		ID: gid, Name: "ProtectedSubG", Enabled: true, Backends: []string{"b1"},
		Limits: GroupLimits{Tasks: 20, UploadBytes: 1 << 30, DownloadBytes: 1 << 30},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ConfigureGroup(ctx, "202", gid, GroupPolicy{
		Enabled: true, Backends: []string{"b1"},
		Limits: GroupLimits{Tasks: 20, UploadBytes: 1 << 30, DownloadBytes: 1 << 30},
	}); err != nil {
		t.Fatal(err)
	}

	// Group admin creates a protected group subscription.
	sub, err := c.CreateSubscription(ctx, "202", SubscriptionInput{
		GroupID:    gid,
		Name:       "Protected Group Pool",
		SourceKind: SubSourceNativeYAML,
		Source:     protectedYAML,
	})
	if err != nil {
		t.Fatal(err)
	}

	api := httptest.NewServer(NewServer(c, HeaderAuthenticator()).Handler())
	defer api.Close()

	// (a) Non-admin group member runs protected group subscription via HTTP /run.
	status, body := apiDo(t, api.URL, http.MethodPost, "/v1/subscriptions/"+sub.ID+"/run", "201", SubscriptionRunRequest{
		Backends: []string{"b1"},
		Items:    []string{engine.ItemTCPPing},
	})
	if status != http.StatusCreated {
		t.Fatalf("member run protected group subscription status=%d body=%s, want 201", status, body)
	}
	var memberTask model.TaskStatus
	if err := json.Unmarshal(body, &memberTask); err != nil {
		t.Fatal(err)
	}
	if err := c.DispatchTask(ctx, memberTask.TaskID); err != nil {
		t.Fatal(err)
	}

	memberView, err := c.StatusView(ctx, "201", memberTask.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if memberView.CanExportNodes {
		t.Fatalf("member StatusView.CanExportNodes = true, want false")
	}
	memberRes, err := c.Result(ctx, "201", memberTask.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if memberRes.CanExportNodes {
		t.Fatalf("member Result.CanExportNodes = true, want false")
	}

	// Direct controller ExportNodes and HTTP /export-nodes must return 403 CodeForbidden
	// across every export format (including preview_only) without leaking credentials.
	for _, req := range []ExportNodesRequest{
		{Format: ExportFormatSingBox},
		{Format: ExportFormatMihomoYAML},
		{Format: ExportFormatShareLinks},
		{Format: ExportFormatBase64},
		{Format: ExportFormatSingBox, PreviewOnly: true},
	} {
		if _, err := c.ExportNodes(ctx, "201", memberTask.TaskID, req); !IsCode(err, CodeForbidden) {
			t.Fatalf("member ExportNodes(%+v) err = %v, want CodeForbidden", req, err)
		}
		code, respBody := apiDo(t, api.URL, http.MethodPost, "/v1/tasks/"+memberTask.TaskID+"/export-nodes", "201", req)
		if code != http.StatusForbidden {
			t.Fatalf("member HTTP export-nodes(%+v) status = %d body=%s, want 403", req, code, respBody)
		}
		if strings.Contains(string(respBody), "198.51.100.77") || strings.Contains(string(respBody), "ultra-secret-group-password") || strings.Contains(string(respBody), "22222222-2222-2222-2222-222222222222") {
			t.Fatalf("forbidden export leaked protected group credentials: %s", respBody)
		}
	}

	// Group admin is also not the initiator of member's task -> 403.
	if code, _ := apiDo(t, api.URL, http.MethodPost, "/v1/tasks/"+memberTask.TaskID+"/export-nodes", "202", ExportNodesRequest{
		Format: ExportFormatSingBox,
	}); code != http.StatusForbidden {
		t.Fatalf("group admin export of member task status = %d, want 403", code)
	}

	// (b) Non-admin group member retests the task (full retest + NodeIDs subset retest):
	// SubscriptionID must be preserved, CanExportNodes == false, and ExportNodes still 403.
	memberRec, err := c.store.loadTask(memberTask.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	retestCases := []struct {
		name string
		req  RetestRequest
	}{
		{name: "full", req: RetestRequest{}},
		{name: "subset", req: RetestRequest{NodeIDs: []string{memberRec.Nodes[0].InstanceID}}},
	}
	for _, tc := range retestCases {
		retestSt, err := c.RetestWithOptions(ctx, "201", memberTask.TaskID, tc.req)
		if err != nil {
			t.Fatalf("member %s retest failed: %v", tc.name, err)
		}
		if err := c.DispatchTask(ctx, retestSt.TaskID); err != nil {
			t.Fatal(err)
		}
		retestRec, err := c.store.loadTask(retestSt.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if retestRec.SubscriptionID != sub.ID || retestRec.GroupID != gid {
			t.Fatalf("member %s retest lost provenance: sub=%q group=%q, want sub=%q group=%q", tc.name, retestRec.SubscriptionID, retestRec.GroupID, sub.ID, gid)
		}
		retestView, err := c.StatusView(ctx, "201", retestSt.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if retestView.CanExportNodes {
			t.Fatalf("member %s retest StatusView.CanExportNodes = true, want false", tc.name)
		}
		if _, err := c.ExportNodes(ctx, "201", retestSt.TaskID, ExportNodesRequest{Format: ExportFormatSingBox}); !IsCode(err, CodeForbidden) {
			t.Fatalf("member %s retest ExportNodes err = %v, want CodeForbidden", tc.name, err)
		}
		code, respBody := apiDo(t, api.URL, http.MethodPost, "/v1/tasks/"+retestSt.TaskID+"/export-nodes", "201", ExportNodesRequest{
			Format: ExportFormatSingBox,
		})
		if code != http.StatusForbidden {
			t.Fatalf("member %s retest HTTP export-nodes status = %d body=%s, want 403", tc.name, code, respBody)
		}
		if strings.Contains(string(respBody), "198.51.100.77") || strings.Contains(string(respBody), "ultra-secret-group-password") {
			t.Fatalf("forbidden retest export leaked protected group credentials: %s", respBody)
		}
	}

	// (c) Group admin runs the same protected group subscription -> CanExportNodes == true and ExportNodes succeeds.
	adminTask, err := c.RunSubscription(ctx, "202", sub.ID, SubscriptionRunRequest{
		Backends: []string{"b1"},
		Items:    []string{engine.ItemTCPPing},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.DispatchTask(ctx, adminTask.TaskID); err != nil {
		t.Fatal(err)
	}
	adminView, err := c.StatusView(ctx, "202", adminTask.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if !adminView.CanExportNodes {
		t.Fatalf("group admin StatusView.CanExportNodes = false, want true")
	}
	code, respBody := apiDo(t, api.URL, http.MethodPost, "/v1/tasks/"+adminTask.TaskID+"/export-nodes", "202", ExportNodesRequest{
		Format: ExportFormatSingBox,
	})
	if code != http.StatusOK {
		t.Fatalf("group admin export-nodes status = %d body=%s, want 200", code, respBody)
	}
	var adminExport ExportNodesResponse
	if err := json.Unmarshal(respBody, &adminExport); err != nil {
		t.Fatal(err)
	}
	if adminExport.ExportedCount != 2 || !strings.Contains(adminExport.Content, "198.51.100.77") {
		t.Fatalf("group admin singbox export = %+v, want 2 exported nodes", adminExport)
	}

	// (d) Non-admin group member submits their own ad-hoc group task (no SubscriptionID) -> ExportNodes succeeds.
	adhocTask, err := c.Submit(ctx, "201", SubmitRequest{
		GroupID:  gid,
		Input:    InputRequest{Kind: model.InputClashMeta, Value: adhocYAML},
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.DispatchTask(ctx, adhocTask.TaskID); err != nil {
		t.Fatal(err)
	}
	adhocView, err := c.StatusView(ctx, "201", adhocTask.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if !adhocView.CanExportNodes {
		t.Fatalf("member ad-hoc group task StatusView.CanExportNodes = false, want true")
	}
	code, respBody = apiDo(t, api.URL, http.MethodPost, "/v1/tasks/"+adhocTask.TaskID+"/export-nodes", "201", ExportNodesRequest{
		Format: ExportFormatSingBox,
	})
	if code != http.StatusOK {
		t.Fatalf("member ad-hoc group task export-nodes status = %d body=%s, want 200", code, respBody)
	}
	var adhocExport ExportNodesResponse
	if err := json.Unmarshal(respBody, &adhocExport); err != nil {
		t.Fatal(err)
	}
	if adhocExport.ExportedCount != 1 || !strings.Contains(adhocExport.Content, "Member Own SS") {
		t.Fatalf("member ad-hoc singbox export = %+v, want 1 exported node", adhocExport)
	}
}
