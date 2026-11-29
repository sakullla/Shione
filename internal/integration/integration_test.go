package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/tideecho/tideecho/internal/compat"
	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/report"
	"github.com/tideecho/tideecho/internal/telegram"
)

// TestStandaloneFromCleanStartToReportAndAPI exercises the deployable path:
// a clean database and process start, API import/preview, a real engine run
// through a controlled SOCKS5 node, progress and result JSON, the PNG report
// served from the same record, and the distinction between a zero value,
// an unselected item and a failed node.
func TestStandaloneFromCleanStartToReportAndAPI(t *testing.T) {
	ctx := context.Background()
	proxy := newTestSocks5(t)
	target := newTestTarget(t)

	app, err := Start(ctx, Config{
		Role:    RoleStandalone,
		DataDir: t.TempDir(),
		Control: Control{
			Listen:       "127.0.0.1:0",
			Admins:       []string{"root"},
			AutoDispatch: boolPtr(true),
			APIAuth: APIAuth{
				Mode:   "bearer",
				Tokens: map[string]string{"alice-token": "alice"},
			},
		},
		Users:   []User{{ID: "alice", Grant: true}},
		Targets: latencyTargets(target),
	})
	if err != nil {
		t.Fatalf("start standalone: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	base := app.ControlURL()
	backendID := app.Config().Backend.ID
	client := &http.Client{Timeout: 30 * time.Second}
	input := control.InputRequest{Kind: model.InputNativeYAML, Value: nativeYAML(proxy.Port())}
	items := []string{engine.ItemTCPPing, engine.ItemPacketLoss, engine.ItemDownload, engine.ServiceNetflix}

	var preview control.Preview
	if code := postJSON(t, client, base+"/v1/preview", "alice-token", control.PreviewRequest{
		Input: input, Items: items, Backends: []string{backendID},
	}, &preview); code != http.StatusOK {
		t.Fatalf("preview status = %d", code)
	}
	if preview.Recognized != 2 || preview.Valid != 2 || preview.Filtered != 2 {
		t.Fatalf("preview counts = recognized %d valid %d filtered %d", preview.Recognized, preview.Valid, preview.Filtered)
	}
	if len(preview.Selection.Selected) != 4 {
		t.Fatalf("preview selection = %v", preview.Selection.Selected)
	}
	if len(preview.Nodes) != 2 {
		t.Fatalf("preview nodes = %d", len(preview.Nodes))
	}

	params := control.Params{LatencySamples: 2, DownloadSeconds: 1, TimeoutSeconds: 20, SingleTimeoutSeconds: 2}
	var created model.TaskStatus
	if code := postJSON(t, client, base+"/v1/tasks", "alice-token", control.SubmitRequest{
		Input: input, Items: items, Backends: []string{backendID}, Params: &params,
	}, &created); code != http.StatusCreated {
		t.Fatalf("create task status = %d", code)
	}
	taskID := created.TaskID
	if taskID == "" {
		t.Fatal("create task returned no id")
	}

	var final model.TaskStatus
	waitFor(t, 40*time.Second, "task terminal state", func() bool {
		if getJSON(t, client, base+"/v1/tasks/"+taskID, "alice-token", &final) != http.StatusOK {
			return false
		}
		return final.State.Terminal()
	})
	if final.State != model.TaskPartial {
		t.Fatalf("task state = %s failure=%+v", final.State, final.Failure)
	}
	if final.Progress.Total != 8 || final.Progress.Done != 4 || final.Progress.Failed != 4 {
		t.Fatalf("progress = %+v", final.Progress)
	}

	var result control.TaskResult
	if code := getJSON(t, client, base+"/v1/tasks/"+taskID+"/result", "alice-token", &result); code != http.StatusOK {
		t.Fatalf("result status = %d", code)
	}
	if len(result.Measurements) != 8 {
		t.Fatalf("measurements = %d, want 2 nodes x 4 items", len(result.Measurements))
	}
	workingID := nodeIDByName(result.ResultSet, "Working")
	deadID := nodeIDByName(result.ResultSet, "Dead")
	if workingID == "" || deadID == "" {
		t.Fatalf("node order = %v names = %v", result.NodeOrder, result.NodeNames)
	}
	find := func(nodeID, itemID string) model.Measurement {
		t.Helper()
		m, ok := result.Find(nodeID, itemID, backendID)
		if !ok {
			t.Fatalf("missing measurement %s/%s", nodeID, itemID)
		}
		return m
	}

	latency := find(workingID, engine.ItemTCPPing)
	if latency.Status != model.StatusSuccess || !latency.HasValue || latency.Value <= 0 {
		t.Fatalf("working latency = %+v", latency)
	}
	loss := find(workingID, engine.ItemPacketLoss)
	if loss.Status != model.StatusSuccess || !loss.HasValue || loss.Value != 0 {
		t.Fatalf("zero packet loss was not preserved: %+v", loss)
	}
	download := find(workingID, engine.ItemDownload)
	if download.Status != model.StatusSuccess || !download.HasValue || download.Value <= 0 || download.Stats == nil {
		t.Fatalf("download = %+v", download)
	}
	netflix := find(workingID, engine.ServiceNetflix)
	if netflix.Status != model.StatusSuccess || !netflix.HasText || !strings.Contains(netflix.Text, "available") {
		t.Fatalf("netflix = %+v", netflix)
	}
	deadLatency := find(deadID, engine.ItemTCPPing)
	if deadLatency.Status != model.StatusFailed || deadLatency.FailureOwner != model.OwnerNode {
		t.Fatalf("dead node latency attribution = %+v", deadLatency)
	}
	deadNetflix := find(deadID, engine.ServiceNetflix)
	if deadNetflix.Status != model.StatusFailed || deadNetflix.FailureOwner != model.OwnerNode {
		t.Fatalf("dead node service attribution = %+v", deadNetflix)
	}

	// An offered but unselected item must be distinguishable from a missing
	// result and from a selected item that failed. HTTP latency is available
	// (a latency target is configured) but was not selected.
	httpOffered, httpSelected := false, false
	for _, item := range result.Selection.Offered {
		if item.ID == engine.ItemHTTP {
			httpOffered = item.Enabled
		}
	}
	for _, id := range result.Selection.Selected {
		if id == engine.ItemHTTP {
			httpSelected = true
		}
	}
	if !httpOffered || httpSelected {
		t.Fatalf("http latency offered=%v selected=%v", httpOffered, httpSelected)
	}

	// The served PNG must be byte-identical to the render of the shared
	// ResultSet, and its text must carry the JSON values and states.
	req, _ := http.NewRequest(http.MethodGet, base+"/v1/tasks/"+taskID+"/report.png", nil)
	req.Header.Set("Authorization", "Bearer alice-token")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("get report: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("report status = %d", resp.StatusCode)
	}
	if contentType := resp.Header.Get("Content-Type"); contentType != "image/png" {
		t.Fatalf("report content type = %q", contentType)
	}
	pngBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read report: %v", err)
	}
	imageConfig, err := png.DecodeConfig(bytes.NewReader(pngBytes))
	if err != nil {
		t.Fatalf("decode report PNG: %v", err)
	}
	if imageConfig.Width != 1000 || imageConfig.Height <= 0 {
		t.Fatalf("report dimensions = %dx%d", imageConfig.Width, imageConfig.Height)
	}
	// The served image and the render of the API ResultSet share the same page
	// layout and text. The generated-at timestamp is produced per Result call,
	// so compare layout and text rather than raw bytes across two calls.
	pages, err := report.RenderPages(result.ResultSet, report.Options{})
	if err != nil {
		t.Fatalf("render pages: %v", err)
	}
	if len(pages) != 1 {
		t.Fatalf("report pages = %d, want 1", len(pages))
	}
	localConfig, err := png.DecodeConfig(bytes.NewReader(pages[0].PNG))
	if err != nil {
		t.Fatalf("decode local report PNG: %v", err)
	}
	if imageConfig.Width != localConfig.Width || imageConfig.Height != localConfig.Height {
		t.Fatalf("served report layout = %dx%d, API render = %dx%d",
			imageConfig.Width, imageConfig.Height, localConfig.Width, localConfig.Height)
	}
	var lines strings.Builder
	for _, line := range report.AllLines(result.ResultSet, report.Options{}) {
		lines.WriteString(line.Text)
		lines.WriteString("\n")
	}
	for _, want := range []string{
		"TCP 延迟：成功",
		"RTT 丢包率：成功 0.00%",
		"下载速度：成功",
		"Netflix：成功",
		"节点：Dead",
		"TCP 延迟：失败",
		"未选择：",
		"HTTP 时延",
	} {
		if !strings.Contains(lines.String(), want) {
			t.Fatalf("report lines missing %q:\n%s", want, lines.String())
		}
	}
	if proxy.hits(strings.TrimPrefix(target.URL, "http://")) == 0 {
		t.Fatal("detection traffic did not traverse the controlled SOCKS5 node")
	}

	// API authorization is enforced for both the JSON result and the report.
	if code := getJSON(t, client, base+"/v1/tasks/"+taskID, "", nil); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated result status = %d", code)
	}
	if code := getJSON(t, client, base+"/v1/tasks/"+taskID+"/report.png", "", nil); code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated report status = %d", code)
	}
}

// TestTelegramCommandFlowFromInputToReport drives the Bot session state machine
// against a fake Bot API and the real control service and engine, ending with
// the PNG report upload.
func TestTelegramCommandFlowFromInputToReport(t *testing.T) {
	ctx := context.Background()
	proxy := newTestSocks5(t)
	target := newTestTarget(t)
	fake := newFakeTelegram(t, "bot-token")

	app, err := Start(ctx, Config{
		Role:    RoleStandalone,
		DataDir: t.TempDir(),
		Control: Control{
			Listen:       "127.0.0.1:0",
			Admins:       []string{"1001"},
			AutoDispatch: boolPtr(true),
			APIAuth: APIAuth{
				Mode:   "bearer",
				Tokens: map[string]string{"bot-api-token": "1001"},
			},
		},
		Telegram: Telegram{
			Token:               "bot-token",
			BaseURL:             fake.server.URL,
			FileBaseURL:         fake.server.URL + "/file",
			PollTimeoutSeconds:  1,
			PollIntervalSeconds: 1,
			DisableAutoReport:   true,
		},
		Targets: []Target{{Purpose: "latency", URL: target.URL}},
	})
	if err != nil {
		t.Fatalf("start telegram standalone: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	bot := app.Bot()
	if bot == nil {
		t.Fatal("telegram bot was not started")
	}

	from := &telegram.User{ID: 1001}
	chat := telegram.Chat{ID: 1001}
	handle := func(id int64, text string) {
		t.Helper()
		if err := bot.HandleUpdate(ctx, telegram.Update{
			UpdateID: id,
			Message:  &telegram.Message{From: from, Chat: chat, Text: text},
		}); err != nil {
			t.Fatalf("handle update %q: %v", text, err)
		}
	}

	handle(1, workingOnlyYAML(proxy.Port()))
	waitFor(t, 5*time.Second, "preview reply", func() bool {
		for _, text := range fake.messageTexts() {
			if strings.Contains(text, "输入识别") && strings.Contains(text, "识别节点 1") {
				return true
			}
		}
		return false
	})

	handle(2, "/items 2")
	handle(3, "/params latency=2 timeout=10 single=2")
	handle(4, "/run")

	var taskID string
	waitFor(t, 5*time.Second, "task id reply", func() bool {
		for _, text := range fake.messageTexts() {
			if id := taskFromReply(text); id != "" {
				taskID = id
				return true
			}
		}
		return false
	})

	var final model.TaskStatus
	waitFor(t, 30*time.Second, "telegram task completion", func() bool {
		status, err := app.Controller().Status(ctx, "1001", taskID)
		if err != nil {
			return false
		}
		final = status
		return status.State.Terminal()
	})
	if final.State != model.TaskCompleted {
		t.Fatalf("telegram task state = %s failure=%+v", final.State, final.Failure)
	}

	handle(5, "/report "+taskID)
	waitFor(t, 10*time.Second, "report photo", func() bool {
		return len(fake.photosSnapshot()) > 0
	})
	photo := fake.photosSnapshot()[0]
	if _, err := png.DecodeConfig(bytes.NewReader(photo.Data)); err != nil {
		t.Fatalf("telegram report is not a PNG: %v", err)
	}
	if !strings.Contains(photo.Caption, taskID) {
		t.Fatalf("report caption %q does not name task %s", photo.Caption, taskID)
	}
}

func taskFromReply(text string) string {
	marker := "任务："
	index := strings.Index(text, marker)
	if index < 0 {
		return ""
	}
	rest := strings.TrimSpace(text[index+len(marker):])
	if newline := strings.IndexByte(rest, '\n'); newline >= 0 {
		rest = rest[:newline]
	}
	rest = strings.TrimSpace(rest)
	if strings.HasPrefix(rest, "task_") {
		return rest
	}
	return ""
}

// TestRemoteWorkerBackendExecution proves the backend role serves the worker
// HTTP contract with token authentication and that the control service
// dispatches a real task to it.
func TestRemoteWorkerBackendExecution(t *testing.T) {
	ctx := context.Background()
	proxy := newTestSocks5(t)
	target := newTestTarget(t)

	backendApp, err := Start(ctx, Config{
		Role:    RoleBackend,
		DataDir: t.TempDir(),
		Backend: Worker{
			ID:                 "remote-1",
			Listen:             "127.0.0.1:0",
			Token:              "worker-token",
			MaxConcurrentNodes: 2,
			Targets:            []Target{{Purpose: "latency", URL: target.URL}},
		},
	})
	if err != nil {
		t.Fatalf("start backend: %v", err)
	}
	t.Cleanup(func() { _ = backendApp.Close() })
	if backendApp.WorkerURL() == "" {
		t.Fatal("backend role did not expose a worker listener")
	}

	// The worker endpoint rejects an unauthenticated dispatch.
	unauthorized, err := http.Post(backendApp.WorkerURL()+"/run", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatalf("post worker: %v", err)
	}
	unauthorized.Body.Close()
	if unauthorized.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated worker status = %d", unauthorized.StatusCode)
	}

	controlApp, err := Start(ctx, Config{
		Role:    RoleControl,
		DataDir: t.TempDir(),
		Control: Control{
			Listen:       "127.0.0.1:0",
			Admins:       []string{"root"},
			AutoDispatch: boolPtr(true),
			APIAuth: APIAuth{
				Mode:   "bearer",
				Tokens: map[string]string{"alice-token": "alice"},
			},
		},
		Users: []User{{ID: "alice", Grant: true}},
		Backends: []Backend{{
			ID: "remote-1", Name: "remote", Kind: "remote",
			Address: backendApp.WorkerURL(), Token: "worker-token", State: "online",
		}},
	})
	if err != nil {
		t.Fatalf("start control: %v", err)
	}
	t.Cleanup(func() { _ = controlApp.Close() })

	base := controlApp.ControlURL()
	client := &http.Client{Timeout: 30 * time.Second}
	input := control.InputRequest{Kind: model.InputNativeYAML, Value: workingOnlyYAML(proxy.Port())}
	params := control.Params{LatencySamples: 2, TimeoutSeconds: 20, SingleTimeoutSeconds: 2}
	var created model.TaskStatus
	if code := postJSON(t, client, base+"/v1/tasks", "alice-token", control.SubmitRequest{
		Input: input, Items: []string{engine.ItemTCPPing}, Backends: []string{"remote-1"}, Params: &params,
	}, &created); code != http.StatusCreated {
		t.Fatalf("create remote task status = %d", code)
	}
	var final model.TaskStatus
	waitFor(t, 40*time.Second, "remote task completion", func() bool {
		if getJSON(t, client, base+"/v1/tasks/"+created.TaskID, "alice-token", &final) != http.StatusOK {
			return false
		}
		return final.State.Terminal()
	})
	if final.State != model.TaskCompleted {
		t.Fatalf("remote task state = %s failure=%+v", final.State, final.Failure)
	}
	var result control.TaskResult
	if code := getJSON(t, client, base+"/v1/tasks/"+created.TaskID+"/result", "alice-token", &result); code != http.StatusOK {
		t.Fatalf("remote result status = %d", code)
	}
	if len(result.Measurements) != 1 {
		t.Fatalf("remote measurements = %d", len(result.Measurements))
	}
	if result.Measurements[0].BackendID != "remote-1" {
		t.Fatalf("remote measurement backend = %q", result.Measurements[0].BackendID)
	}
	if result.Measurements[0].Status != model.StatusSuccess {
		t.Fatalf("remote measurement = %+v", result.Measurements[0])
	}
}

// TestCompatForwardWSSHandshakeProgressTerminal covers the forward WSS
// MiaoSpeed compatibility listener served by the deployable binary: health
// probe, signed handshake, per-node progress in request order and the terminal
// result, plus rejection of an invalid token.
func TestCompatForwardWSSHandshakeProgressTerminal(t *testing.T) {
	ctx := context.Background()
	proxy := newTestSocks5(t)
	target := newTestTarget(t)

	app, err := Start(ctx, Config{
		Role:    RoleBackend,
		DataDir: t.TempDir(),
		Backend: Worker{
			ID:     "compat-host",
			Listen: "127.0.0.1:0",
			Token:  "worker-token",
		},
		Compat: Compat{
			Enabled:       true,
			Listen:        "127.0.0.1:0",
			Token:         "compat-token",
			Path:          "/ws",
			UploadEnabled: true,
			BackendID:     "compat-host",
			Targets:       []Target{{Purpose: "latency", URL: target.URL}},
		},
	})
	if err != nil {
		t.Fatalf("start compat host: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	if app.CompatWSURL() == "" {
		t.Fatal("compat listener has no URL")
	}

	health, err := http.Get(app.CompatURL() + "/ws")
	if err != nil {
		t.Fatalf("compat health: %v", err)
	}
	healthBody, _ := io.ReadAll(health.Body)
	health.Body.Close()
	if health.StatusCode != http.StatusOK || !strings.Contains(string(healthBody), "miaospeed-forward-wss") {
		t.Fatalf("compat health = %d %s", health.StatusCode, healthBody)
	}

	request := compat.Request{
		Basics: compat.Basics{ID: "bot", Slave: "tideecho", SlaveName: "tideecho", Invoker: "tester", Version: "1.0"},
		Options: compat.Options{Matrices: []compat.MatrixEntry{
			{Type: compat.MatrixRTTPing},
		}},
		Configs: compat.Configs{
			ApiVersion:      3,
			PingAverageOver: 2,
			TaskTimeout:     2000,
			Scripts:         []compat.Script{},
		},
		Vendor: "tideecho-test",
		Nodes: []compat.Node{
			{Name: "Working", Payload: compatNodePayload(proxy.Port())},
			{Name: "Broken", Payload: "not: [valid"},
		},
	}
	signCompatRequest(t, &request, "compat-token")

	conn, _, err := websocket.Dial(ctx, app.CompatWSURL(), nil)
	if err != nil {
		t.Fatalf("dial compat: %v", err)
	}
	defer conn.CloseNow()
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("marshal compat request: %v", err)
	}
	if err := conn.Write(ctx, websocket.MessageText, encoded); err != nil {
		t.Fatalf("write compat request: %v", err)
	}

	read := func() compat.Response {
		t.Helper()
		readCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		_, data, err := conn.Read(readCtx)
		if err != nil {
			t.Fatalf("read compat response: %v", err)
		}
		var response compat.Response
		if err := json.Unmarshal(data, &response); err != nil {
			t.Fatalf("decode compat response: %v", err)
		}
		return response
	}

	initial := read()
	if initial.MiaoSpeedVersion == "" || initial.Progress == nil {
		t.Fatalf("initial compat response = %+v", initial)
	}
	if initial.Progress.Queuing != 2 {
		t.Fatalf("initial queuing = %d, want 2", initial.Progress.Queuing)
	}
	first := read()
	if first.Progress == nil || first.Progress.Index != 0 || first.Progress.Record.ProxyInfo.Name != "Working" {
		t.Fatalf("first progress = %+v", first.Progress)
	}
	if first.Progress.Queuing != 1 {
		t.Fatalf("first queuing = %d, want 1", first.Progress.Queuing)
	}
	second := read()
	if second.Progress == nil || second.Progress.Index != 1 || second.Progress.Record.ProxyInfo.Name != "Broken" {
		t.Fatalf("second progress = %+v", second.Progress)
	}
	if second.Progress.Queuing != 0 {
		t.Fatalf("second queuing = %d, want 0", second.Progress.Queuing)
	}
	terminal := read()
	if terminal.Result == nil {
		t.Fatalf("terminal compat response = %+v", terminal)
	}
	if terminal.Result.Request.Challenge != "" {
		t.Fatal("terminal response echoed the request challenge")
	}
	if len(terminal.Result.Results) != 2 {
		t.Fatalf("terminal results = %d, want 2", len(terminal.Result.Results))
	}
	if got := matrixValue(t, terminal.Result.Results[0], compat.MatrixRTTPing); got == 0 {
		t.Fatalf("working node RTT = %d, want > 0", got)
	}
	if got := matrixValue(t, terminal.Result.Results[1], compat.MatrixRTTPing); got != 0 {
		t.Fatalf("broken node RTT = %d, want 0", got)
	}

	// An invalid token is rejected before any node executes.
	bad := request
	bad.Challenge = "not-a-valid-signature"
	badConn, _, err := websocket.Dial(ctx, app.CompatWSURL(), nil)
	if err != nil {
		t.Fatalf("dial compat with bad token: %v", err)
	}
	defer badConn.CloseNow()
	badEncoded, _ := json.Marshal(bad)
	if err := badConn.Write(ctx, websocket.MessageText, badEncoded); err != nil {
		t.Fatalf("write bad request: %v", err)
	}
	badReadCtx, badCancel := context.WithTimeout(ctx, 10*time.Second)
	defer badCancel()
	_, badData, err := badConn.Read(badReadCtx)
	if err != nil {
		t.Fatalf("read bad response: %v", err)
	}
	var badResponse compat.Response
	if err := json.Unmarshal(badData, &badResponse); err != nil {
		t.Fatalf("decode bad response: %v", err)
	}
	if !strings.Contains(badResponse.Error, "cannot verify") {
		t.Fatalf("bad token error = %q", badResponse.Error)
	}
}

func matrixValue(t *testing.T, slot compat.EntrySlot, matrixType string) uint64 {
	t.Helper()
	for _, matrix := range slot.Matrices {
		if matrix.Type != matrixType {
			continue
		}
		var payload struct {
			Value uint64 `json:"Value"`
		}
		if err := json.Unmarshal([]byte(matrix.Payload), &payload); err != nil {
			t.Fatalf("decode matrix %s payload %q: %v", matrixType, matrix.Payload, err)
		}
		return payload.Value
	}
	t.Fatalf("matrix %s not found in %+v", matrixType, slot.Matrices)
	return 0
}

// TestTelegramFilterThenRunKeepsFilteredNodes drives /filter and /run against
// the real control service and engine: the final report must contain only the
// nodes that survived the filter (R1).
func TestTelegramFilterThenRunKeepsFilteredNodes(t *testing.T) {
	ctx := context.Background()
	proxy := newTestSocks5(t)
	target := newTestTarget(t)
	fake := newFakeTelegram(t, "bot-token")

	app, err := Start(ctx, Config{
		Role:    RoleStandalone,
		DataDir: t.TempDir(),
		Control: Control{
			Listen:       "127.0.0.1:0",
			Admins:       []string{"2002"},
			AutoDispatch: boolPtr(true),
			APIAuth: APIAuth{
				Mode:   "bearer",
				Tokens: map[string]string{"bot-api-token": "2002"},
			},
		},
		Telegram: Telegram{
			Token:              "bot-token",
			BaseURL:            fake.server.URL,
			FileBaseURL:        fake.server.URL + "/file",
			PollTimeoutSeconds: 1,
			DisableAutoReport:  true,
		},
		Targets: []Target{{Purpose: "latency", URL: target.URL}},
	})
	if err != nil {
		t.Fatalf("start telegram standalone: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	bot := app.Bot()
	if bot == nil {
		t.Fatal("telegram bot was not started")
	}

	from := &telegram.User{ID: 2002}
	chat := telegram.Chat{ID: 2002}
	handle := func(id int64, text string) {
		t.Helper()
		if err := bot.HandleUpdate(ctx, telegram.Update{
			UpdateID: id,
			Message:  &telegram.Message{From: from, Chat: chat, Text: text},
		}); err != nil {
			t.Fatalf("handle update %q: %v", text, err)
		}
	}
	last := func() string {
		texts := fake.messageTexts()
		if len(texts) == 0 {
			return ""
		}
		return texts[len(texts)-1]
	}

	handle(1, nativeYAML(proxy.Port()))
	handle(2, "/filter exclude Dead")
	if reply := last(); !strings.Contains(reply, "筛选后 1") {
		t.Fatalf("filter reply = %q", reply)
	}
	handle(3, "/items 2")
	handle(4, "/params latency=2 timeout=10 single=2")
	handle(5, "/run")
	if reply := last(); !strings.Contains(reply, "任务已创建") {
		t.Fatalf("run reply = %q", reply)
	}
	taskID := taskFromReply(last())
	if taskID == "" {
		t.Fatalf("run reply has no task id: %q", last())
	}

	waitFor(t, 30*time.Second, "filtered telegram task", func() bool {
		status, err := app.Controller().Status(ctx, "2002", taskID)
		if err != nil {
			return false
		}
		return status.State.Terminal()
	})
	result, err := app.Controller().Result(ctx, "2002", taskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.NodeOrder) != 1 || result.NodeNames[result.NodeOrder[0]] != "Working" {
		t.Fatalf("filtered task nodes = %v names = %v", result.NodeOrder, result.NodeNames)
	}
}
