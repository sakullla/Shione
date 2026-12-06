package control

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

type multiThreadAwareExecutor struct{ fakeExecutor }

func (e *multiThreadAwareExecutor) Start(context.Context, worker.ExecRequest) (worker.ExecStatus, error) {
	return worker.ExecStatus{}, errors.New("not used")
}
func (e *multiThreadAwareExecutor) Cancel(context.Context, string, string, int) (worker.ExecStatus, error) {
	return worker.ExecStatus{}, errors.New("not used")
}
func (e *multiThreadAwareExecutor) Capabilities(context.Context) (worker.Capabilities, error) {
	return worker.Capabilities{MultiThreadSpeed: true}, nil
}

func TestSpeedThreadsGovernanceFreezeAndReject(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.executors["a"] = &multiThreadAwareExecutor{}
	env.executors["b"] = &multiThreadAwareExecutor{}
	env.registerBackend("a", model.BackendOnline)
	env.registerBackend("b", model.BackendOnline)
	setMaxBackends(t, env.ctrl, 2)

	// Validation: negative, > 32, default > max.
	for _, bad := range []SpeedLimits{
		{DefaultDownloadThreads: -1},
		{MaxUploadThreads: -1},
		{DefaultDownloadThreads: 33},
		{MaxDownloadThreads: 33},
		{DefaultDownloadThreads: 8, MaxDownloadThreads: 4},
		{DefaultUploadThreads: 6, MaxUploadThreads: 2},
	} {
		if err := bad.validate(); !IsCode(err, CodeInvalid) {
			t.Fatalf("SpeedLimits(%+v).validate() = %v, want CodeInvalid", bad, err)
		}
	}

	// Effective resolution & ClampThreads.
	eff := effectiveSpeed(
		SpeedLimits{DefaultDownloadThreads: 4, MaxDownloadThreads: 16, DefaultUploadThreads: 2, MaxUploadThreads: 8},
		SpeedLimits{MaxDownloadThreads: 8},
	)
	if eff.DefaultDownloadThreads != 4 || eff.MaxDownloadThreads != 8 || eff.DefaultUploadThreads != 2 || eff.MaxUploadThreads != 8 {
		t.Fatalf("effectiveSpeed = %+v", eff)
	}
	if dl, ul := eff.ClampThreads(12, 0); dl != 8 || ul != 2 {
		t.Fatalf("ClampThreads(12,0) = %d,%d, want 8,2", dl, ul)
	}
	if dl, ul := (SpeedEffective{DefaultDownloadThreads: 1, DefaultUploadThreads: 1}).ClampThreads(99, 0); dl != engine.MaxSpeedThreads || ul != 1 {
		t.Fatalf("ClampThreads(99,0) = %d,%d, want %d,1", dl, ul, engine.MaxSpeedThreads)
	}

	// Global default 4, max 16; backend a overrides max 8, default 4; backend b inherits global.
	if _, err := env.ctrl.SaveSpeed(ctx, "root", SpeedLimits{
		DefaultDownloadThreads: 4, MaxDownloadThreads: 16,
		DefaultUploadThreads: 2, MaxUploadThreads: 8,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "a", Name: "Alpha", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:9"},
			{Purpose: engine.PurposeDownload, URL: "http://127.0.0.1:9/dl", SizeBytes: 1024},
		},
		SpeedLimits: &SpeedLimits{DefaultDownloadThreads: 4, MaxDownloadThreads: 8, MaxUploadThreads: 4},
	}); err != nil {
		t.Fatal(err)
	}

	// ScopedSpeed combined picks smallest default and smallest limit.
	summary, err := env.ctrl.ScopedSpeed(ctx, "alice", "", []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if summary.Combined.DefaultDownloadThreads != 4 || summary.Combined.MaxDownloadThreads != 8 ||
		summary.Combined.DefaultUploadThreads != 2 || summary.Combined.MaxUploadThreads != 4 {
		t.Fatalf("ScopedSpeed.Combined = %+v", summary.Combined)
	}

	// Submitting 12 download threads against backend a (max 8) is rejected with structured details.
	_, err = speedPreview(t, env, "alice", []string{"a"}, &Params{DownloadThreads: 12})
	var re *RequestError
	if !errors.As(err, &re) || re.Code != CodeInvalid {
		t.Fatalf("over-limit threads preview err = %v", err)
	}
	detail, ok := re.Details.(SpeedLimitExceeded)
	if !ok || detail.Kind != "threads" || detail.BackendID != "a" || detail.BackendName != "Alpha" ||
		detail.Direction != "download" || detail.RequestedThreads != 12 || detail.MaxThreads != 8 {
		t.Fatalf("over-limit threads detail = %#v", re.Details)
	}
	if !strings.Contains(re.Message, "Alpha") || !strings.Contains(re.Message, "download") || !strings.Contains(re.Message, "8") {
		t.Fatalf("over-limit threads message = %q", re.Message)
	}

	// Preview with default (0) keeps Params.DownloadThreads=0 and freezes 4 threads on confirm.
	p, err := speedPreview(t, env, "alice", []string{"a", "b"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p.Params.DownloadThreads != 0 || p.Params.UploadThreads != 0 {
		t.Fatalf("preview params must preserve 0 threads: %+v", p.Params)
	}
	st, err := env.ctrl.confirm(ctx, "alice", p.DraftID, p.Revision, false, false)
	if err != nil {
		t.Fatal(err)
	}
	res, err := env.ctrl.Result(ctx, "alice", st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		if got := res.BackendSpeed[id]; got.DownloadThreads != 4 || got.UploadThreads != 2 {
			t.Fatalf("backend %s frozen threads = %+v, want 4/2", id, got)
		}
	}

	// Changing settings after confirmation does not affect frozen task dispatch.
	if _, err := env.ctrl.SaveSpeed(ctx, "root", SpeedLimits{DefaultDownloadThreads: 1, MaxDownloadThreads: 2}); err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, st.TaskID); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		exec := env.executors[id].(*multiThreadAwareExecutor)
		req, ok := exec.lastRequest()
		if !ok || req.Params.DownloadThreads != 4 || req.Params.UploadThreads != 2 {
			t.Fatalf("backend %s dispatched params = %+v, want frozen 4/2", id, req.Params)
		}
	}

	// HTTP round-trip: PUT /v1/admin/settings/speed, POST/GET /v1/admin/backends, and over-limit POST /v1/tasks.
	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()
	status, body := apiDo(t, api.URL, http.MethodPut, "/v1/admin/settings/speed", "root", SpeedLimits{
		DefaultDownloadThreads: 4, MaxDownloadThreads: 8,
	})
	if status != http.StatusOK {
		t.Fatalf("PUT speed status=%d body=%s", status, body)
	}
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/admin/backends", "root", map[string]any{
		"id": "b", "name": "Beta", "kind": "local", "state": "online",
		"default_download_threads": 2, "max_download_threads": 6,
	})
	if status != http.StatusOK {
		t.Fatalf("POST backend status=%d body=%s", status, body)
	}
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/admin/backends", "root", nil)
	if status != http.StatusOK || !strings.Contains(string(body), `"max_download_threads":6`) {
		t.Fatalf("GET admin backends status=%d body=%s", status, body)
	}
	status, body = apiDo(t, api.URL, http.MethodPost, "/v1/tasks", "alice", map[string]any{
		"input": yamlInput(), "items": []string{engine.ItemTCPPing}, "backends": []string{"b"},
		"params": map[string]int{"download_threads": 9},
	})
	if status != http.StatusBadRequest || !strings.Contains(string(body), "Beta") || !strings.Contains(string(body), `"kind":"threads"`) {
		t.Fatalf("over-limit HTTP submit status=%d body=%s", status, body)
	}
}

func TestMultiThreadUnsupportedDowngradeNotice(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	// "old" uses plain fakeExecutor (no MultiThreadSpeed capability);
	// "modern" advertises MultiThreadSpeed: true.
	env.registerBackend("old", model.BackendOnline)
	env.executors["modern"] = &multiThreadAwareExecutor{}
	env.registerBackend("modern", model.BackendOnline)
	setMaxBackends(t, env.ctrl, 2)

	preview, err := env.ctrl.Preview(ctx, "alice", PreviewRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing, engine.ItemDownload},
		Backends: []string{"old", "modern"},
		Params:   &Params{DownloadThreads: 4},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(preview.Warnings, multiThreadUnsupportedWarning("old")) {
		t.Fatalf("preview warnings = %v, want multi-thread downgrade warning for old", preview.Warnings)
	}
	if slices.Contains(preview.Warnings, multiThreadUnsupportedWarning("modern")) {
		t.Fatalf("modern backend must not be warned: %v", preview.Warnings)
	}

	st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{DraftID: preview.DraftID, Revision: preview.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, st.TaskID); err != nil {
		t.Fatal(err)
	}

	// Verify old was downgraded to 1 thread while modern kept 4 threads.
	oldReq, ok := env.executor("old").lastRequest()
	if !ok || oldReq.Params.DownloadThreads != 1 {
		t.Fatalf("old dispatched DownloadThreads = %d, want 1", oldReq.Params.DownloadThreads)
	}
	modernReq, ok := env.executors["modern"].(*multiThreadAwareExecutor).lastRequest()
	if !ok || modernReq.Params.DownloadThreads != 4 {
		t.Fatalf("modern dispatched DownloadThreads = %d, want 4", modernReq.Params.DownloadThreads)
	}

	res, err := env.ctrl.Result(ctx, "alice", st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	oldState := res.BackendStates["old"]
	if !strings.Contains(oldState.Notice, "多线程") || !strings.Contains(oldState.NoticeEN, "1 thread") {
		t.Fatalf("old backend state notice = %+v, want bilingual downgrade notice", oldState)
	}
	if modernState := res.BackendStates["modern"]; modernState.Notice != "" || modernState.NoticeEN != "" {
		t.Fatalf("modern backend state notice = %+v, want empty", modernState)
	}
	foundNoticeCode := false
	for _, run := range res.BackendRuns {
		if run.BackendID == "old" && slices.Contains(run.Notices, NoticeMultiThreadUnsupported) {
			foundNoticeCode = true
		}
	}
	if !foundNoticeCode {
		t.Fatalf("BackendRuns missing NoticeMultiThreadUnsupported: %+v", res.BackendRuns)
	}

	// Single-thread task on old backend produces no warning and no notice.
	singlePrev, err := env.ctrl.Preview(ctx, "alice", PreviewRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemDownload},
		Backends: []string{"old"},
		Params:   &Params{DownloadThreads: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(singlePrev.Warnings, multiThreadUnsupportedWarning("old")) {
		t.Fatalf("single-thread preview should not warn: %v", singlePrev.Warnings)
	}
}

func startLocalTestSTUNServer(t *testing.T) (string, func()) {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 1500)
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 20 || binary.BigEndian.Uint16(buf[0:2]) != 0x0001 || binary.BigEndian.Uint32(buf[4:8]) != 0x2112A442 {
				continue
			}
			udpAddr, ok := from.(*net.UDPAddr)
			if !ok {
				continue
			}
			ip4 := udpAddr.IP.To4()
			if ip4 == nil {
				continue
			}
			resp := make([]byte, 32)
			binary.BigEndian.PutUint16(resp[0:2], 0x0101) // Binding Success
			binary.BigEndian.PutUint16(resp[2:4], 12)     // XOR-MAPPED-ADDRESS TLV
			binary.BigEndian.PutUint32(resp[4:8], 0x2112A442)
			copy(resp[8:20], buf[8:20])
			binary.BigEndian.PutUint16(resp[20:22], 0x0020) // XOR-MAPPED-ADDRESS
			binary.BigEndian.PutUint16(resp[22:24], 8)
			resp[25] = 0x01 // IPv4
			binary.BigEndian.PutUint16(resp[26:28], uint16(udpAddr.Port)^0x2112)
			cookie := []byte{0x21, 0x12, 0xA4, 0x42}
			for i := 0; i < 4; i++ {
				resp[28+i] = ip4[i] ^ cookie[i]
			}
			_, _ = pc.WriteTo(resp, from)
		}
	}()
	return "stun://" + pc.LocalAddr().String(), func() {
		_ = pc.Close()
		<-done
	}
}

func TestQualityNATPresetAndSTUNTestTarget(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)

	// 1. quality_nat preset is present, opt-in, and validates cleanly.
	var preset *TargetPreset
	for _, p := range TargetPresets() {
		if p.ID == "quality_nat" {
			cp := p
			preset = &cp
			break
		}
	}
	if preset == nil {
		t.Fatalf("TargetPresets() missing quality_nat preset")
	}
	if len(preset.Targets) < 3 {
		t.Fatalf("quality_nat preset targets = %+v", preset.Targets)
	}
	var stunCount, riskCount int
	for _, tgt := range preset.Targets {
		if tgt.Purpose == "udp_echo" && strings.HasPrefix(tgt.URL, "stun://") {
			stunCount++
		}
		if tgt.Purpose == "ip_risk" && strings.HasPrefix(tgt.URL, "https://") {
			riskCount++
		}
	}
	if stunCount < 2 || riskCount < 1 {
		t.Fatalf("quality_nat targets = %+v, want >=2 stun and >=1 ip_risk", preset.Targets)
	}
	if _, err := toEngineTargets(preset.Targets); err != nil {
		t.Fatalf("quality_nat targets failed validation: %v", err)
	}

	// 2. TestTarget probes a real local STUN server via STUN Binding.
	stunURL, closeSrv := startLocalTestSTUNServer(t)
	defer closeSrv()

	res, err := env.ctrl.TestTarget(ctx, "root", TargetSpec{Purpose: "udp_echo", URL: stunURL})
	if err != nil {
		t.Fatalf("TestTarget(stun) err = %v", err)
	}
	if !res.OK || res.Error != "" {
		t.Fatalf("TestTarget(stun) = %+v, want OK=true", res)
	}

	// Also works when purpose is omitted in TestTarget.
	resNoPurpose, err := env.ctrl.TestTarget(ctx, "root", TargetSpec{URL: stunURL})
	if err != nil || !resNoPurpose.OK {
		t.Fatalf("TestTarget(stun, empty purpose) = %+v err=%v", resNoPurpose, err)
	}

	// Malformed STUN URL or wrong purpose is rejected with CodeInvalid.
	if _, err := env.ctrl.TestTarget(ctx, "root", TargetSpec{Purpose: "udp_echo", URL: "stun://:3478"}); !IsCode(err, CodeInvalid) {
		t.Fatalf("malformed stun err = %v, want CodeInvalid", err)
	}
	if _, err := env.ctrl.TestTarget(ctx, "root", TargetSpec{Purpose: "latency", URL: stunURL}); !IsCode(err, CodeInvalid) {
		t.Fatalf("stun with latency purpose err = %v, want CodeInvalid", err)
	}

	// Unresponsive UDP socket returns OK=false (not an error).
	silentPC, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silentPC.Close()
	shortCtx, cancel := context.WithTimeout(ctx, 180*time.Millisecond)
	defer cancel()
	timeoutRes, err := env.ctrl.TestTarget(shortCtx, "root", TargetSpec{Purpose: "udp_echo", URL: "stun://" + silentPC.LocalAddr().String()})
	if err != nil {
		t.Fatalf("unresponsive stun returned err = %v, want TargetTestResult{OK:false}", err)
	}
	if timeoutRes.OK || timeoutRes.Error == "" {
		t.Fatalf("unresponsive stun = %+v, want OK=false with error", timeoutRes)
	}
}

func TestPublicResultUnlockRegionCorrelation(t *testing.T) {
	env := newTestEnv(t, false)
	result := TaskResult{
		ResultSet: model.ResultSet{
			NodeNames: map[string]string{"n1": "Node 1", "n2": "Node 2"},
			Measurements: []model.Measurement{
				// Node 1 / Backend A: exit_ip=US beats exit_v4=JP; Netflix=JP (cross), YouTube=US (native), Disney=restricted, ChatGPT=partial GB (cross).
				{NodeID: "n1", BackendID: "b1", ItemID: engine.ItemExitV4, Kind: model.MetricTopology, Status: model.StatusSuccess, HasText: true, Text: "ExitIP: 198.51.100.10 Location: JP"},
				{NodeID: "n1", BackendID: "b1", ItemID: engine.ItemExitIP, Kind: model.MetricTopology, Status: model.StatusSuccess, HasText: true, Text: "ExitIP: 203.0.113.42 Location: US"},
				{NodeID: "n1", BackendID: "b1", ItemID: "service.netflix", Kind: model.MetricService, Status: model.StatusSuccess, Evidence: "http_probe_full", ServiceRegion: "JP", HasText: true, Text: "Unlocked · JP"},
				{NodeID: "n1", BackendID: "b1", ItemID: "service.youtube", Kind: model.MetricService, Status: model.StatusSuccess, Evidence: "http_probe_full", ServiceRegion: "US", HasText: true, Text: "Unlocked · US"},
				{NodeID: "n1", BackendID: "b1", ItemID: "service.disney", Kind: model.MetricService, Status: model.StatusRestricted, Evidence: "http_probe_restricted", ServiceRegion: "US", HasText: true, Text: "Restricted"},
				{NodeID: "n1", BackendID: "b1", ItemID: "service.chatgpt", Kind: model.MetricService, Status: model.StatusPartial, Evidence: "http_probe_partial", ServiceRegion: "UK", HasText: true, Text: "Partial · UK"},
				// Node 1 / Backend B: exit_v4=JP, Netflix=JP -> native (proving per-backend isolation).
				{NodeID: "n1", BackendID: "b2", ItemID: engine.ItemExitV4, Kind: model.MetricTopology, Status: model.StatusSuccess, HasText: true, Text: "ExitIP: 198.51.100.20 Location: JP"},
				{NodeID: "n1", BackendID: "b2", ItemID: "service.netflix", Kind: model.MetricService, Status: model.StatusSuccess, Evidence: "http_probe_full", ServiceRegion: "JP", HasText: true, Text: "Unlocked · JP"},
				// Node 2 / Backend A: no exit measurement -> no unlock_relation.
				{NodeID: "n2", BackendID: "b1", ItemID: "service.netflix", Kind: model.MetricService, Status: model.StatusSuccess, Evidence: "http_probe_full", ServiceRegion: "JP", HasText: true, Text: "Unlocked · JP"},
			},
		},
	}

	env.ctrl.publicResult(&result, nil)

	find := func(nodeID, backendID, itemID string) model.Measurement {
		t.Helper()
		for _, m := range result.Measurements {
			if m.NodeID == nodeID && m.BackendID == backendID && m.ItemID == itemID {
				return m
			}
		}
		t.Fatalf("measurement %s/%s/%s not found", nodeID, backendID, itemID)
		return model.Measurement{}
	}

	nfB1 := find("n1", "b1", "service.netflix")
	if nfB1.UnlockRelation != model.UnlockRelationCrossRegion || nfB1.ExitRegion != "US" || nfB1.UnlockLevel() != model.UnlockFull {
		t.Fatalf("n1/b1/netflix = %+v, want cross_region exit=US level=full", nfB1)
	}
	ytB1 := find("n1", "b1", "service.youtube")
	if ytB1.UnlockRelation != model.UnlockRelationNative || ytB1.ExitRegion != "US" {
		t.Fatalf("n1/b1/youtube = %+v, want native exit=US", ytB1)
	}
	dpB1 := find("n1", "b1", "service.disney")
	if dpB1.UnlockRelation != "" || dpB1.ExitRegion != "" {
		t.Fatalf("restricted service should not set unlock_relation: %+v", dpB1)
	}
	cgB1 := find("n1", "b1", "service.chatgpt")
	if cgB1.UnlockRelation != model.UnlockRelationCrossRegion || cgB1.ExitRegion != "US" || cgB1.UnlockLevel() != model.UnlockPartial {
		t.Fatalf("n1/b1/chatgpt = %+v, want cross_region exit=US level=partial", cgB1)
	}
	nfB2 := find("n1", "b2", "service.netflix")
	if nfB2.UnlockRelation != model.UnlockRelationNative || nfB2.ExitRegion != "JP" {
		t.Fatalf("n1/b2/netflix = %+v, want native exit=JP", nfB2)
	}
	nfN2 := find("n2", "b1", "service.netflix")
	if nfN2.UnlockRelation != "" || nfN2.ExitRegion != "" {
		t.Fatalf("missing exit should not set unlock_relation: %+v", nfN2)
	}

	// Ensure raw exit IP never leaks into ExitRegion or public JSON.
	raw, _ := json.Marshal(result)
	if strings.Contains(string(raw), "203.0.113.42") {
		t.Fatalf("raw exit IP leaked in public result: %s", string(raw))
	}
}

func TestResultEphemeralNonTerminalAndCanExportNodes(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.registerBackend("b1", model.BackendOnline)

	// Setup group with initiator "101", member "102", group admin "103", and instance admin "root".
	c := env.ctrl
	c.SetGroupMemberVerifier(func(_ context.Context, _ string, tg string) (GroupMembership, error) {
		return GroupMembership{Member: tg == "101" || tg == "102" || tg == "103", Admin: tg == "103"}, nil
	})
	const gid = "-4201"
	if _, err := c.AllocateGroup(ctx, "root", GroupAllocation{ID: gid, Name: "ExportGroup", Enabled: true, Backends: []string{"b1"}, Limits: GroupLimits{-1, -1, -1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ConfigureGroup(ctx, "103", gid, GroupPolicy{Enabled: true, Backends: []string{"b1"}, Limits: GroupLimits{-1, -1, -1}}); err != nil {
		t.Fatal(err)
	}

	// 1. Pending ephemeral task: Result & StatusView mark Ephemeral=true and CanExportNodes=false.
	eph, err := c.Submit(ctx, "101", SubmitRequest{
		GroupID:   gid,
		Input:     yamlInput(),
		Items:     []string{engine.ItemTCPPing},
		Backends:  []string{"b1"},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ephRes, err := c.Result(ctx, "101", eph.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if !ephRes.Ephemeral || ephRes.CanExportNodes {
		t.Fatalf("pending ephemeral Result = (Ephemeral:%v CanExportNodes:%v), want true/false", ephRes.Ephemeral, ephRes.CanExportNodes)
	}
	ephView, err := c.StatusView(ctx, "101", eph.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if !ephView.Ephemeral || ephView.CanExportNodes {
		t.Fatalf("pending ephemeral StatusView = (Ephemeral:%v CanExportNodes:%v), want true/false", ephView.Ephemeral, ephView.CanExportNodes)
	}

	// Finalize ephemeral task and re-verify.
	if err := c.DispatchTask(ctx, eph.TaskID); err != nil {
		t.Fatal(err)
	}
	ephResFinal, err := c.Result(ctx, "101", eph.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if !ephResFinal.Ephemeral || ephResFinal.CanExportNodes {
		t.Fatalf("finalized ephemeral Result = (Ephemeral:%v CanExportNodes:%v), want true/false", ephResFinal.Ephemeral, ephResFinal.CanExportNodes)
	}

	// 2. Retained group task: ONLY initiator "101" gets CanExportNodes=true.
	ret, err := c.Submit(ctx, "101", SubmitRequest{
		GroupID:  gid,
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		actor string
		want  bool
	}{
		{"101", true},
		{"102", false},
		{"103", false},
	} {
		res, err := c.Result(ctx, tc.actor, ret.TaskID)
		if err != nil {
			t.Fatalf("Result(%s): %v", tc.actor, err)
		}
		if res.CanExportNodes != tc.want {
			t.Fatalf("Result(%s).CanExportNodes = %v, want %v", tc.actor, res.CanExportNodes, tc.want)
		}
		sv, err := c.StatusView(ctx, tc.actor, ret.TaskID)
		if err != nil {
			t.Fatalf("StatusView(%s): %v", tc.actor, err)
		}
		if sv.CanExportNodes != tc.want {
			t.Fatalf("StatusView(%s).CanExportNodes = %v, want %v", tc.actor, sv.CanExportNodes, tc.want)
		}
	}

	// 3. Personal task initiated by alice: root (instance admin) sees CanExportNodes=false.
	env.setupUsers("alice")
	personal, err := c.Submit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	aliceRes, err := c.Result(ctx, "alice", personal.TaskID)
	if err != nil || !aliceRes.CanExportNodes {
		t.Fatalf("alice Result.CanExportNodes = %v err=%v, want true", aliceRes.CanExportNodes, err)
	}
	rootRes, err := c.Result(ctx, "root", personal.TaskID)
	if err != nil || rootRes.CanExportNodes {
		t.Fatalf("root Result.CanExportNodes = %v err=%v, want false", rootRes.CanExportNodes, err)
	}
}

type exportTestExecutor struct {
	fakeExecutor
}

func (e *exportTestExecutor) Start(ctx context.Context, req worker.ExecRequest) (worker.ExecStatus, error) {
	res, err := e.Run(ctx, req)
	if err != nil {
		return worker.ExecStatus{State: worker.ExecFailed, UpdatedAt: time.Now()}, err
	}
	return worker.ExecStatus{State: worker.ExecCompleted, Result: &res, UpdatedAt: time.Now()}, nil
}

func (e *exportTestExecutor) Cancel(context.Context, string, string, int) (worker.ExecStatus, error) {
	return worker.ExecStatus{State: worker.ExecCanceled, UpdatedAt: time.Now()}, nil
}

func (e *exportTestExecutor) Capabilities(context.Context) (worker.Capabilities, error) {
	return worker.Capabilities{Durable: true, Metered: true, Cancellation: true, MultiThreadSpeed: true}, nil
}

func TestExportNodesEndpointIsolationFiltersAndFormats(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")

	const exportYAML = `proxies:
  - name: "Fast VLESS"
    type: vless
    server: 198.51.100.1
    port: 443
    uuid: 11111111-1111-1111-1111-111111111111
    tls: true
    servername: fast.example.com
  - name: "Slow Trojan"
    type: trojan
    server: 198.51.100.2
    port: 443
    password: tr-password
    sni: slow.example.com
  - name: "Complex SS"
    type: ss
    server: 198.51.100.3
    port: 8388
    cipher: aes-128-gcm
    password: ss-password
    dialer-proxy: relay-hop
  - name: "Dead VMess"
    type: vmess
    server: 198.51.100.4
    port: 443
    uuid: 44444444-4444-4444-4444-444444444444
    alterId: 0
    cipher: auto
`

	// Configure deterministic measurements on b1 and b2.
	makeExec := func(bID string) worker.Executor {
		return &exportTestExecutor{fakeExecutor: fakeExecutor{
			runFn: func(req worker.ExecRequest) (worker.ExecResult, error) {
				out := worker.ExecResult{TaskID: req.TaskID, BackendID: req.BackendID, Attempt: req.Attempt}
				now := time.Now()
				for _, n := range req.Nodes {
					switch n.Name {
					case "Fast VLESS":
						lat := 45.0
						dl := 120.0
						if bID == "b2" {
							lat = 80.0
							dl = 95.0
						}
						out.Measurements = append(out.Measurements,
							model.Measurement{TaskID: req.TaskID, BackendID: bID, NodeID: n.InstanceID, ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: lat, TestedAt: now, Attempt: req.Attempt},
							model.Measurement{TaskID: req.TaskID, BackendID: bID, NodeID: n.InstanceID, ItemID: engine.ItemDownload, Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: dl, TestedAt: now, Attempt: req.Attempt},
							model.Measurement{TaskID: req.TaskID, BackendID: bID, NodeID: n.InstanceID, ItemID: engine.ItemExitIP, Kind: model.MetricTopology, Status: model.StatusSuccess, HasText: true, Text: "ExitIP: 203.0.113.10 Location: US", TestedAt: now, Attempt: req.Attempt},
							model.Measurement{TaskID: req.TaskID, BackendID: bID, NodeID: n.InstanceID, ItemID: "service.netflix", Kind: model.MetricService, Status: model.StatusSuccess, Evidence: "http_probe_full", ServiceRegion: "US", HasText: true, Text: "Unlocked · US", TestedAt: now, Attempt: req.Attempt},
						)
					case "Slow Trojan":
						lat := 280.0
						if bID == "b2" {
							lat = 120.0
						}
						out.Measurements = append(out.Measurements,
							model.Measurement{TaskID: req.TaskID, BackendID: bID, NodeID: n.InstanceID, ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: lat, TestedAt: now, Attempt: req.Attempt},
							model.Measurement{TaskID: req.TaskID, BackendID: bID, NodeID: n.InstanceID, ItemID: engine.ItemDownload, Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 40.0, TestedAt: now, Attempt: req.Attempt},
							model.Measurement{TaskID: req.TaskID, BackendID: bID, NodeID: n.InstanceID, ItemID: engine.ItemExitIP, Kind: model.MetricTopology, Status: model.StatusSuccess, HasText: true, Text: "ExitIP: 203.0.113.20 Location: JP", TestedAt: now, Attempt: req.Attempt},
							model.Measurement{TaskID: req.TaskID, BackendID: bID, NodeID: n.InstanceID, ItemID: "service.netflix", Kind: model.MetricService, Status: model.StatusSuccess, Evidence: "http_probe_full", ServiceRegion: "JP", HasText: true, Text: "Unlocked · JP", TestedAt: now, Attempt: req.Attempt},
						)
					case "Complex SS":
						out.Measurements = append(out.Measurements,
							model.Measurement{TaskID: req.TaskID, BackendID: bID, NodeID: n.InstanceID, ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 60.0, TestedAt: now, Attempt: req.Attempt},
							model.Measurement{TaskID: req.TaskID, BackendID: bID, NodeID: n.InstanceID, ItemID: engine.ItemDownload, Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 80.0, TestedAt: now, Attempt: req.Attempt},
							model.Measurement{TaskID: req.TaskID, BackendID: bID, NodeID: n.InstanceID, ItemID: engine.ItemExitIP, Kind: model.MetricTopology, Status: model.StatusSuccess, HasText: true, Text: "ExitIP: 203.0.113.30 Location: SG", TestedAt: now, Attempt: req.Attempt},
							model.Measurement{TaskID: req.TaskID, BackendID: bID, NodeID: n.InstanceID, ItemID: "service.netflix", Kind: model.MetricService, Status: model.StatusRestricted, Evidence: "http_probe_restricted", HasText: true, Text: "Restricted", TestedAt: now, Attempt: req.Attempt},
						)
					case "Dead VMess":
						out.Measurements = append(out.Measurements,
							model.Measurement{TaskID: req.TaskID, BackendID: bID, NodeID: n.InstanceID, ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusTimeout, Message: "timeout", TestedAt: now, Attempt: req.Attempt},
							model.Measurement{TaskID: req.TaskID, BackendID: bID, NodeID: n.InstanceID, ItemID: engine.ItemDownload, Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusFailed, Message: "failed", TestedAt: now, Attempt: req.Attempt},
							model.Measurement{TaskID: req.TaskID, BackendID: bID, NodeID: n.InstanceID, ItemID: engine.ItemExitIP, Kind: model.MetricTopology, Status: model.StatusFailed, Message: "failed", TestedAt: now, Attempt: req.Attempt},
							model.Measurement{TaskID: req.TaskID, BackendID: bID, NodeID: n.InstanceID, ItemID: "service.netflix", Kind: model.MetricService, Status: model.StatusFailed, Message: "failed", TestedAt: now, Attempt: req.Attempt},
						)
					}
				}
				return out, nil
			},
		}}
	}

	env.executors["b1"] = makeExec("b1")
	env.executors["b2"] = makeExec("b2")
	for _, bid := range []string{"b1", "b2"} {
		if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
			ID: bid, Name: bid, Kind: model.BackendLocal, State: model.BackendOnline,
			Targets: []engine.Target{
				{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:9"},
				{Purpose: engine.PurposeDownload, URL: "http://127.0.0.1:9/dl", SizeBytes: 1024},
				{Purpose: engine.PurposeExitEcho, URL: "http://127.0.0.1:9/exit"},
				{Purpose: engine.PurposeService, Service: "netflix", URL: "http://127.0.0.1:9/nf"},
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	setMaxBackends(t, env.ctrl, 2)

	// Setup group with initiator "101", member "102", group admin "103".
	c := env.ctrl
	c.SetGroupMemberVerifier(func(_ context.Context, _ string, tg string) (GroupMembership, error) {
		return GroupMembership{Member: tg == "101" || tg == "102" || tg == "103", Admin: tg == "103"}, nil
	})
	const gid = "-5201"
	if _, err := c.AllocateGroup(ctx, "root", GroupAllocation{ID: gid, Name: "ExpG", Enabled: true, Backends: []string{"b1", "b2"}, Limits: GroupLimits{-1, -1, -1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ConfigureGroup(ctx, "103", gid, GroupPolicy{Enabled: true, Backends: []string{"b1", "b2"}, Limits: GroupLimits{-1, -1, -1}}); err != nil {
		t.Fatal(err)
	}

	task, err := c.Submit(ctx, "101", SubmitRequest{
		GroupID:  gid,
		Input:    InputRequest{Kind: model.InputClashMeta, Value: exportYAML},
		Items:    []string{engine.ItemTCPPing, engine.ItemDownload, engine.ItemExitIP, "service.netflix"},
		Backends: []string{"b1", "b2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.DispatchTask(ctx, task.TaskID); err != nil {
		t.Fatal(err)
	}

	api := httptest.NewServer(NewServer(c, HeaderAuthenticator()).Handler())
	defer api.Close()
	endpoint := "/v1/tasks/" + task.TaskID + "/export-nodes"

	// 1. Unauthenticated -> 401; non-initiators (member, group admin, instance admin) -> 403.
	if status, _ := apiDo(t, api.URL, http.MethodPost, endpoint, "", ExportNodesRequest{}); status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated export status = %d, want 401", status)
	}
	for _, forbiddenActor := range []string{"102", "103", "root", "alice"} {
		status, body := apiDo(t, api.URL, http.MethodPost, endpoint, forbiddenActor, ExportNodesRequest{})
		if status != http.StatusForbidden {
			t.Fatalf("non-initiator %s export status = %d body=%s, want 403", forbiddenActor, status, body)
		}
		if strings.Contains(string(body), "198.51.100.") || strings.Contains(string(body), "tr-password") {
			t.Fatalf("forbidden export leaked node credentials: %s", body)
		}
	}

	// 2. Initiator export with latency + download + unlock filters and with_metrics naming (Mihomo YAML).
	status, body := apiDo(t, api.URL, http.MethodPost, endpoint, "101", ExportNodesRequest{
		Format:          ExportFormatMihomoYAML,
		Naming:          ExportNamingWithMetrics,
		BackendID:       "b1",
		Status:          "healthy",
		MaxLatencyMS:    200,
		MinDownloadMbps: 50,
		RequireUnlocks:  []string{"netflix"},
	})
	if status != http.StatusOK {
		t.Fatalf("initiator YAML export status = %d body=%s", status, body)
	}
	var yamlResp ExportNodesResponse
	if err := json.Unmarshal(body, &yamlResp); err != nil {
		t.Fatal(err)
	}
	if yamlResp.TotalNodes != 4 || yamlResp.MatchedCount != 1 || yamlResp.ExportedCount != 1 || yamlResp.SkippedCount != 0 {
		t.Fatalf("yaml export counts = %+v", yamlResp)
	}
	if strings.Contains(yamlResp.Content, "203.0.113.10") {
		t.Fatalf("export naming leaked raw exit IP: %s", yamlResp.Content)
	}
	rep := importer.New(importer.Options{}).Import(ctx, importer.Request{Kind: importer.KindClashMeta, Content: yamlResp.Content})
	if len(rep.Failures) > 0 || len(rep.Invalid) > 0 || len(rep.Nodes) != 1 {
		t.Fatalf("exported YAML re-import failed: nodes=%d failures=%+v invalid=%+v", len(rep.Nodes), rep.Failures, rep.Invalid)
	}
	if rep.Nodes[0].Name != "Fast VLESS [US · 45ms · 120.0Mbps]" {
		t.Fatalf("metric-tagged node name = %q", rep.Nodes[0].Name)
	}

	// 3. Multi-backend mode: max_latency_ms=200 matches Slow Trojan on "any" (b2=120ms) but NOT on "all" (b1=280ms).
	status, body = apiDo(t, api.URL, http.MethodPost, endpoint, "101", ExportNodesRequest{
		BackendMode:    ExportBackendModeAny,
		Status:         "healthy",
		MaxLatencyMS:   200,
		RequireUnlocks: []string{"service.netflix"},
	})
	if status != http.StatusOK {
		t.Fatalf("any-backend export status=%d body=%s", status, body)
	}
	var anyResp ExportNodesResponse
	_ = json.Unmarshal(body, &anyResp)
	if anyResp.MatchedCount != 2 {
		t.Fatalf("any-backend matched = %d, want 2 (Fast VLESS + Slow Trojan)", anyResp.MatchedCount)
	}
	status, body = apiDo(t, api.URL, http.MethodPost, endpoint, "101", ExportNodesRequest{
		BackendMode:    ExportBackendModeAll,
		Status:         "healthy",
		MaxLatencyMS:   200,
		RequireUnlocks: []string{"service.netflix"},
	})
	if status != http.StatusOK {
		t.Fatalf("all-backend export status=%d body=%s", status, body)
	}
	var allResp ExportNodesResponse
	_ = json.Unmarshal(body, &allResp)
	if allResp.MatchedCount != 1 {
		t.Fatalf("all-backend matched = %d, want 1 (Fast VLESS only)", allResp.MatchedCount)
	}

	// 4. Share links & Base64 export: Fast VLESS exported, Complex SS (dialer-proxy) explicitly skipped!
	status, body = apiDo(t, api.URL, http.MethodPost, endpoint, "101", ExportNodesRequest{
		Format:          ExportFormatShareLinks,
		BackendID:       "b1",
		MaxLatencyMS:    100,
		MinDownloadMbps: 50,
	})
	if status != http.StatusOK {
		t.Fatalf("share_links export status=%d body=%s", status, body)
	}
	var linkResp ExportNodesResponse
	_ = json.Unmarshal(body, &linkResp)
	if linkResp.MatchedCount != 2 || linkResp.ExportedCount != 1 || linkResp.SkippedCount != 1 || len(linkResp.Skipped) != 1 {
		t.Fatalf("share_links export = %+v, want matched=2 exported=1 skipped=1", linkResp)
	}
	if !strings.Contains(linkResp.Skipped[0].Reason, "dialer-proxy") {
		t.Fatalf("skipped reason = %+v", linkResp.Skipped[0])
	}

	status, body = apiDo(t, api.URL, http.MethodPost, endpoint, "101", ExportNodesRequest{
		Format:    ExportFormatBase64,
		Protocols: []string{"trojan"},
	})
	if status != http.StatusOK {
		t.Fatalf("base64 export status=%d body=%s", status, body)
	}
	var b64Resp ExportNodesResponse
	_ = json.Unmarshal(body, &b64Resp)
	if b64Resp.ExportedCount != 1 || b64Resp.SkippedCount != 0 {
		t.Fatalf("base64 trojan export = %+v", b64Resp)
	}
	decoded, err := base64.StdEncoding.DecodeString(b64Resp.Content)
	if err != nil || !strings.HasPrefix(string(decoded), "trojan://") {
		t.Fatalf("base64 content = %q decoded=%q err=%v", b64Resp.Content, string(decoded), err)
	}

	// 5. Zero matches blocked with 400 when preview_only=false, allowed with 200 when preview_only=true.
	if status, _ = apiDo(t, api.URL, http.MethodPost, endpoint, "101", ExportNodesRequest{MinDownloadMbps: 9999}); status != http.StatusBadRequest {
		t.Fatalf("zero match export status = %d, want 400", status)
	}
	status, body = apiDo(t, api.URL, http.MethodPost, endpoint, "101", ExportNodesRequest{MinDownloadMbps: 9999, PreviewOnly: true})
	if status != http.StatusOK {
		t.Fatalf("zero match preview_only status = %d body=%s, want 200", status, body)
	}

	// 6. Ephemeral task (pending and finalized): 409 for initiator, 403 for non-initiators.
	ephTask, err := c.Submit(ctx, "101", SubmitRequest{
		GroupID:   gid,
		Input:     InputRequest{Kind: model.InputClashMeta, Value: exportYAML},
		Items:     []string{engine.ItemTCPPing},
		Backends:  []string{"b1"},
		Ephemeral: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ephEndpoint := "/v1/tasks/" + ephTask.TaskID + "/export-nodes"
	if status, _ := apiDo(t, api.URL, http.MethodPost, ephEndpoint, "101", ExportNodesRequest{}); status != http.StatusConflict {
		t.Fatalf("pending ephemeral export (initiator) status = %d, want 409", status)
	}
	if status, _ := apiDo(t, api.URL, http.MethodPost, ephEndpoint, "103", ExportNodesRequest{}); status != http.StatusForbidden {
		t.Fatalf("pending ephemeral export (group admin) status = %d, want 403", status)
	}
	if err := c.DispatchTask(ctx, ephTask.TaskID); err != nil {
		t.Fatal(err)
	}
	if status, _ := apiDo(t, api.URL, http.MethodPost, ephEndpoint, "101", ExportNodesRequest{}); status != http.StatusConflict {
		t.Fatalf("finalized ephemeral export (initiator) status = %d, want 409", status)
	}
	if status, _ := apiDo(t, api.URL, http.MethodPost, ephEndpoint, "102", ExportNodesRequest{}); status != http.StatusForbidden {
		t.Fatalf("finalized ephemeral export (member) status = %d, want 403", status)
	}

	// 7. Unknown/purged task -> 404.
	if status, _ := apiDo(t, api.URL, http.MethodPost, "/v1/tasks/task_missing_999/export-nodes", "101", ExportNodesRequest{}); status != http.StatusNotFound {
		t.Fatalf("missing task export status = %d, want 404", status)
	}
}
