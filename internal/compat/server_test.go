package compat

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

type fakeExecutor struct {
	mu    sync.Mutex
	calls []TaskNode
	run   func(TaskNode) NodeResult
}

func (e *fakeExecutor) RunNode(ctx context.Context, task TaskNode) NodeResult {
	e.mu.Lock()
	e.calls = append(e.calls, task)
	e.mu.Unlock()
	if e.run != nil {
		return e.run(task)
	}
	return defaultNodeOutcome(task)
}

func (e *fakeExecutor) called() []TaskNode {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]TaskNode, len(e.calls))
	copy(out, e.calls)
	return out
}

func defaultNodeOutcome(task TaskNode) NodeResult {
	out := NodeResult{NodeID: task.NodeID}
	for _, id := range task.Selection.Selected {
		item, _ := task.Selection.Item(id)
		m := model.Measurement{
			NodeID: task.NodeID, ItemID: id, Kind: item.Kind, Unit: item.Unit,
			Direction: item.Direction, Status: model.StatusSuccess, TestedAt: time.Now(),
		}
		switch id {
		case engine.ItemTCPPing:
			m.HasValue, m.Value = true, 12.5
		case engine.ItemDownload:
			m.HasValue, m.Value = true, 100
			m.Samples = []model.Sample{{Offset: time.Second, Value: 90}, {Offset: 2 * time.Second, Value: 110}}
			m.Stats = &model.Stats{Count: 2, Max: 110, Peak: 110}
		case engine.ItemUpload:
			m.HasValue, m.Value = true, 50
			m.Samples = []model.Sample{{Offset: time.Second, Value: 50}}
			m.Stats = &model.Stats{Count: 1, Max: 50, Peak: 50}
		case engine.ItemUDP:
			m.HasText, m.Text = true, "org"
		case engine.ItemExitIP:
			m.HasText, m.Text = true, "ExitIP: 1.2.3.4 Location: US"
		case engine.ItemEntryIP:
			m.HasText, m.Text = true, "EntryIP: 5.6.7.8 Location: SG"
		default:
			if item.Kind == model.MetricScript {
				m.HasText, m.Text = true, "script-ok"
			} else {
				m.HasValue, m.Value = true, 1
			}
		}
		out.Measurements = append(out.Measurements, m)
	}
	for _, item := range task.Selection.Offered {
		if item.ScriptID != "" {
			out.ScriptRuns = append(out.ScriptRuns, model.ScriptRun{
				NodeID: task.NodeID, ScriptID: item.ScriptID, Version: "compat",
				Status: model.StatusSuccess, Duration: 5 * time.Millisecond,
			})
		}
	}
	return out
}

func testServer(t *testing.T, cfg Config) *Server {
	t.Helper()
	if cfg.Token == "" {
		cfg.Token = fixtureToken
	}
	if cfg.BuildToken == "" {
		cfg.BuildToken = DefaultBuildToken
	}
	if cfg.Path == "" {
		cfg.Path = "/miaospeed"
	}
	if cfg.IDGenerator == nil {
		cfg.IDGenerator = func() string { return "task-fixed" }
	}
	server, err := NewServer(cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return server
}

func dialServer(t *testing.T, ts *httptest.Server, path string, client *http.Client) *websocket.Conn {
	t.Helper()
	base := ts.URL
	switch {
	case strings.HasPrefix(base, "https://"):
		base = "wss://" + strings.TrimPrefix(base, "https://")
	default:
		base = "ws://" + strings.TrimPrefix(base, "http://")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	opts := &websocket.DialOptions{}
	if client != nil {
		opts.HTTPClient = client
	}
	conn, _, err := websocket.Dial(ctx, base+path, opts)
	if err != nil {
		t.Fatalf("dial %s: %v", base+path, err)
	}
	t.Cleanup(func() { _ = conn.Close(websocket.StatusNormalClosure, "") })
	return conn
}

func clientCanonicalBody(req Request) string {
	req.Challenge = ""
	var value any
	switch {
	case req.Configs.ApiVersion <= 1:
		v1 := canonicalRequestV1{
			Basics: req.Basics, Options: req.Options, Configs: req.Configs.v1(),
			Vendor: "", Nodes: req.Nodes, RandomSequence: req.RandomSequence, Challenge: "",
		}
		if req.RandomSequence == "" {
			v1.Nodes = []Node{}
			v1.Configs.Scripts = []Script{}
		}
		value = v1
	case req.Configs.ApiVersion == 2:
		cfg := req.Configs.v2()
		cfg.Scripts = nonNilScripts(cfg.Scripts)
		value = canonicalRequestV2{
			Basics: req.Basics, Options: req.Options, Configs: cfg,
			Vendor: req.Vendor, Nodes: nonNilNodes(req.Nodes),
			RandomSequence: req.RandomSequence, Challenge: "",
		}
	default:
		cfg := req.Configs.v3()
		cfg.Scripts = nonNilScripts(cfg.Scripts)
		value = canonicalRequestV3{
			Basics: req.Basics, Options: req.Options, Configs: cfg,
			Vendor: req.Vendor, Nodes: nonNilNodes(req.Nodes),
			RandomSequence: req.RandomSequence, Challenge: "",
		}
	}
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return string(data)
}

func signedPayload(t *testing.T, req Request) []byte {
	t.Helper()
	body := clientCanonicalBody(req)
	req.Challenge = signRequest(fixtureToken, DefaultBuildToken, body)
	data, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	return data
}

func readMessage(t *testing.T, conn *websocket.Conn) Response {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	messageType, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read message: %v", err)
	}
	if messageType != websocket.MessageText {
		t.Fatalf("message type = %v, want text", messageType)
	}
	var resp Response
	if err := json.Unmarshal(data, &resp); err != nil {
		t.Fatalf("decode response %q: %v", data, err)
	}
	return resp
}

const twoNodeRequestNodesYAML = `name: n0
type: ss
server: 127.0.0.1
port: 1080
cipher: aes-128-gcm
password: p0
udp: true
`

func baseRequest(matrices ...MatrixEntry) Request {
	return Request{
		Basics:  Basics{ID: "114514", Slave: "local", SlaveName: "local", Invoker: "114514", Version: "1.0"},
		Options: Options{Matrices: matrices},
		Configs: Configs{
			PingAverageOver: 1, DownloadDuration: 1, UploadDuration: 1,
			TaskTimeout: 2500, ApiVersion: 3,
		},
		Vendor: "Clash",
		Nodes: []Node{
			{Name: "0", Payload: twoNodeRequestNodesYAML},
			{Name: "1", Payload: "name: n1\ntype: vmess\nserver: 127.0.0.2\nport: 443\n"},
		},
		RandomSequence: "seq",
	}
}

func TestServerValidRequestProgressAndTerminal(t *testing.T) {
	executor := &fakeExecutor{}
	server := testServer(t, Config{Executor: executor, UploadEnabled: true, BackendID: "backend-1"})
	ts := httptest.NewServer(server)
	defer ts.Close()
	conn := dialServer(t, ts, "/miaospeed", nil)

	req := baseRequest(
		MatrixEntry{Type: MatrixRTTPing},
		MatrixEntry{Type: MatrixAverageSpeed},
	)
	if err := conn.Write(context.Background(), websocket.MessageText, signedPayload(t, req)); err != nil {
		t.Fatalf("write request: %v", err)
	}

	first := readMessage(t, conn)
	if first.ID != "task-fixed" || first.Progress == nil {
		t.Fatalf("first message is not the handshake progress: %+v", first)
	}
	if first.Progress.Queuing != 2 || len(first.Progress.Record.Matrices) != 0 {
		t.Fatalf("handshake progress = %+v, want queue 2 and an empty record", first.Progress)
	}

	second := readMessage(t, conn)
	if second.Progress == nil || second.Progress.Index != 0 {
		t.Fatalf("second message = %+v, want node 0 progress", second)
	}
	if second.Progress.Queuing != 1 {
		t.Fatalf("node 0 queueing = %d, want 1", second.Progress.Queuing)
	}
	if second.Progress.Record.ProxyInfo.Name != "n0" {
		t.Fatalf("node 0 name = %q", second.Progress.Record.ProxyInfo.Name)
	}
	if len(second.Progress.Record.Matrices) != 2 {
		t.Fatalf("node 0 matrices = %d, want 2", len(second.Progress.Record.Matrices))
	}
	assertPayload(t, second.Progress.Record.Matrices[0], valueUint16{Value: 13})
	assertPayload(t, second.Progress.Record.Matrices[1], valueUint64{Value: 12_500_000})

	third := readMessage(t, conn)
	if third.Progress == nil || third.Progress.Index != 1 || third.Progress.Queuing != 0 {
		t.Fatalf("third message = %+v, want final node progress", third)
	}
	if third.Progress.Record.ProxyInfo.Name != "n1" {
		t.Fatalf("node 1 name = %q", third.Progress.Record.ProxyInfo.Name)
	}

	final := readMessage(t, conn)
	if final.Result == nil || final.Progress != nil || final.Error != "" {
		t.Fatalf("terminal message = %+v", final)
	}
	if len(final.Result.Results) != 2 {
		t.Fatalf("terminal results = %d, want 2", len(final.Result.Results))
	}
	if final.Result.Results[0].ProxyInfo.Name != "n0" || final.Result.Results[1].ProxyInfo.Name != "n1" {
		t.Fatalf("terminal order not preserved: %+v", final.Result.Results)
	}
	if final.Result.Request.Basics.Slave != "local" {
		t.Fatalf("terminal request not echoed: %+v", final.Result.Request)
	}
	if final.Result.Request.Challenge != "" {
		t.Fatal("challenge must not be echoed in the terminal message")
	}

	calls := executor.called()
	if len(calls) != 2 {
		t.Fatalf("executor calls = %d, want 2", len(calls))
	}
	if server, _ := calls[0].Node.Config["server"].(string); server != "127.0.0.1" {
		t.Fatalf("node payload was not preserved into the executor: %+v", calls[0].Node.Config)
	}
	if calls[0].BackendID != "backend-1" || calls[0].TaskID != "task-fixed" {
		t.Fatalf("dispatched identity = %+v", calls[0])
	}

	assertNoMoreMessages(t, conn)
}

func TestServerRejectsInvalidTokenWithoutExecuting(t *testing.T) {
	executor := &fakeExecutor{}
	server := testServer(t, Config{Executor: executor})
	ts := httptest.NewServer(server)
	defer ts.Close()
	conn := dialServer(t, ts, "/miaospeed", nil)

	req := baseRequest(MatrixEntry{Type: MatrixRTTPing})
	req.Challenge = signRequest("wrong-token", DefaultBuildToken, clientCanonicalBody(req))
	data, _ := json.Marshal(req)
	if err := conn.Write(context.Background(), websocket.MessageText, data); err != nil {
		t.Fatalf("write request: %v", err)
	}
	resp := readMessage(t, conn)
	if !strings.Contains(resp.Error, "cannot verify") {
		t.Fatalf("error = %q, want token rejection", resp.Error)
	}
	if calls := executor.called(); len(calls) != 0 {
		t.Fatalf("invalid credentials executed %d nodes", len(calls))
	}
}

func TestServerHealthCheckWithEmptyNodes(t *testing.T) {
	executor := &fakeExecutor{}
	server := testServer(t, Config{Executor: executor})
	ts := httptest.NewServer(server)
	defer ts.Close()
	conn := dialServer(t, ts, "/miaospeed", nil)

	req := baseRequest(MatrixEntry{Type: MatrixRTTPing})
	req.Nodes = nil
	req.Configs.ApiVersion = 1 // older health checks wait for the first text
	if err := conn.Write(context.Background(), websocket.MessageText, signedPayload(t, req)); err != nil {
		t.Fatalf("write request: %v", err)
	}
	resp := readMessage(t, conn)
	if resp.Error != "" || resp.Result == nil {
		t.Fatalf("health check message = %+v, want terminal result", resp)
	}
	if len(resp.Result.Results) != 0 {
		t.Fatalf("health check results = %d, want 0", len(resp.Result.Results))
	}
	if len(executor.called()) != 0 {
		t.Fatal("health check executed a node")
	}
}

func TestServerInvalidTokenClosesConnection(t *testing.T) {
	server := testServer(t, Config{Executor: &fakeExecutor{}})
	ts := httptest.NewServer(server)
	defer ts.Close()
	conn := dialServer(t, ts, "/miaospeed", nil)
	req := baseRequest(MatrixEntry{Type: MatrixRTTPing})
	req.Challenge = "not-a-valid-signature"
	data, _ := json.Marshal(req)
	if err := conn.Write(context.Background(), websocket.MessageText, data); err != nil {
		t.Fatalf("write request: %v", err)
	}
	resp := readMessage(t, conn)
	if resp.Error == "" {
		t.Fatalf("expected an error before close, got %+v", resp)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, _, err := conn.Read(ctx); err == nil {
		t.Fatal("connection stayed open after an auth failure")
	}
}

func TestServerRejectsWrongPath(t *testing.T) {
	server := testServer(t, Config{Executor: &fakeExecutor{}})
	ts := httptest.NewServer(server)
	defer ts.Close()
	conn := dialServer(t, ts, "/wrong-path", nil)
	resp := readMessage(t, conn)
	if resp.Error != errInvalidPath {
		t.Fatalf("error = %q, want %q", resp.Error, errInvalidPath)
	}
}

func TestServerUploadDisabledAndEnabled(t *testing.T) {
	t.Run("disabled", func(t *testing.T) {
		executor := &fakeExecutor{}
		server := testServer(t, Config{Executor: executor, UploadEnabled: false})
		ts := httptest.NewServer(server)
		defer ts.Close()
		conn := dialServer(t, ts, "/miaospeed", nil)
		req := baseRequest(MatrixEntry{Type: MatrixAverageUpload})
		if err := conn.Write(context.Background(), websocket.MessageText, signedPayload(t, req)); err != nil {
			t.Fatalf("write request: %v", err)
		}
		resp := readMessage(t, conn)
		if resp.Error != errUploadDisabled {
			t.Fatalf("error = %q, want %q", resp.Error, errUploadDisabled)
		}
		if len(executor.called()) != 0 {
			t.Fatal("upload-disabled request executed nodes")
		}
	})

	t.Run("enabled", func(t *testing.T) {
		executor := &fakeExecutor{}
		server := testServer(t, Config{Executor: executor, UploadEnabled: true})
		ts := httptest.NewServer(server)
		defer ts.Close()
		conn := dialServer(t, ts, "/miaospeed", nil)
		req := baseRequest(MatrixEntry{Type: MatrixAverageUpload})
		if err := conn.Write(context.Background(), websocket.MessageText, signedPayload(t, req)); err != nil {
			t.Fatalf("write request: %v", err)
		}
		readMessage(t, conn) // handshake progress
		readMessage(t, conn) // node 0 progress
		readMessage(t, conn) // node 1 progress
		final := readMessage(t, conn)
		if final.Result == nil || len(final.Result.Results) != 2 {
			t.Fatalf("terminal message = %+v", final)
		}
		assertPayload(t, final.Result.Results[0].Matrices[0], valueUint64{Value: 6_250_000})
	})
}

func TestServerOverTLS(t *testing.T) {
	executor := &fakeExecutor{}
	server := testServer(t, Config{Executor: executor})
	ts := httptest.NewTLSServer(server)
	defer ts.Close()
	conn := dialServer(t, ts, "/miaospeed", ts.Client())
	req := baseRequest(MatrixEntry{Type: MatrixRTTPing})
	req.Nodes = req.Nodes[:1]
	if err := conn.Write(context.Background(), websocket.MessageText, signedPayload(t, req)); err != nil {
		t.Fatalf("write request: %v", err)
	}
	readMessage(t, conn) // handshake
	readMessage(t, conn) // node progress
	final := readMessage(t, conn)
	if final.Result == nil || len(final.Result.Results) != 1 {
		t.Fatalf("wss terminal message = %+v", final)
	}
}

func TestServerHealthEndpoint(t *testing.T) {
	server := testServer(t, Config{Executor: &fakeExecutor{}, UploadEnabled: true})
	ts := httptest.NewServer(server)
	defer ts.Close()
	resp, err := http.Get(ts.URL + "/miaospeed")
	if err != nil {
		t.Fatalf("health request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d", resp.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if body["status"] != "ok" || body["upload"] != true {
		t.Fatalf("health body = %+v", body)
	}
}

func TestServerMalformedNodeDoesNotStopOtherNodes(t *testing.T) {
	executor := &fakeExecutor{}
	server := testServer(t, Config{Executor: executor})
	ts := httptest.NewServer(server)
	defer ts.Close()
	conn := dialServer(t, ts, "/miaospeed", nil)
	req := baseRequest(MatrixEntry{Type: MatrixRTTPing})
	req.Nodes[1].Payload = "not: [valid"
	if err := conn.Write(context.Background(), websocket.MessageText, signedPayload(t, req)); err != nil {
		t.Fatalf("write request: %v", err)
	}
	readMessage(t, conn) // handshake
	readMessage(t, conn) // node 0 progress
	badProgress := readMessage(t, conn)
	assertPayload(t, badProgress.Progress.Record.Matrices[0], valueUint16{Value: 0})
	final := readMessage(t, conn)
	if final.Result == nil || len(final.Result.Results) != 2 {
		t.Fatalf("terminal message = %+v", final)
	}
	if calls := executor.called(); len(calls) != 1 {
		t.Fatalf("executor calls = %d, want only the valid node", len(calls))
	}
}

type slowPath struct {
	stubPath
	delay time.Duration
}

func (p *slowPath) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	select {
	case <-time.After(p.delay):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return p.stubPath.DialContext(ctx, network, address)
}

func TestServerMapsRequestToRealEngine(t *testing.T) {
	executor := NewEngineExecutor(EngineExecutorOptions{
		BackendID: "backend-1",
		Paths:     &stubPaths{path: &slowPath{delay: 2 * time.Millisecond}},
		Targets: []engine.Target{{
			Purpose: "latency", URL: "http://example.test/generate_204",
		}},
	})
	server := testServer(t, Config{Executor: executor})
	ts := httptest.NewServer(server)
	defer ts.Close()
	conn := dialServer(t, ts, "/miaospeed", nil)
	req := baseRequest(MatrixEntry{Type: MatrixRTTPing})
	req.Nodes = req.Nodes[:1]
	req.Configs.PingAverageOver = 1
	if err := conn.Write(context.Background(), websocket.MessageText, signedPayload(t, req)); err != nil {
		t.Fatalf("write request: %v", err)
	}
	readMessage(t, conn) // handshake
	progress := readMessage(t, conn)
	if progress.Progress == nil || progress.Progress.Record.ProxyInfo.Name != "n0" {
		t.Fatalf("progress = %+v", progress)
	}
	var measured valueUint16
	if err := json.Unmarshal([]byte(progress.Progress.Record.Matrices[0].Payload), &measured); err != nil {
		t.Fatalf("decode matrix: %v", err)
	}
	if measured.Value == 0 {
		t.Fatalf("real engine latency was not observed: %s", progress.Progress.Record.Matrices[0].Payload)
	}
	final := readMessage(t, conn)
	if final.Result == nil || len(final.Result.Results) != 1 {
		t.Fatalf("terminal message = %+v", final)
	}
}

func assertPayload(t *testing.T, matrix MatrixResponse, want any) {
	t.Helper()
	wantJSON, err := json.Marshal(want)
	if err != nil {
		t.Fatalf("marshal expected payload: %v", err)
	}
	var got, expected map[string]any
	if err := json.Unmarshal([]byte(matrix.Payload), &got); err != nil {
		t.Fatalf("decode payload %q: %v", matrix.Payload, err)
	}
	if err := json.Unmarshal(wantJSON, &expected); err != nil {
		t.Fatalf("decode expected payload: %v", err)
	}
	gotJSON, _ := json.Marshal(got)
	expectedJSON, _ := json.Marshal(expected)
	if string(gotJSON) != string(expectedJSON) {
		t.Fatalf("payload = %s, want %s", matrix.Payload, wantJSON)
	}
}

func assertNoMoreMessages(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, _, err := conn.Read(ctx); err == nil {
		t.Fatal("unexpected extra message after terminal result")
	}
}
