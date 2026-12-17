package compat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestCompatServerConcurrentExecutionPreservesOrder(t *testing.T) {
	var (
		inFlight    atomic.Int32
		maxInFlight atomic.Int32
	)
	exec := &fakeExecutor{
		run: func(task TaskNode) NodeResult {
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			// Make earlier nodes sleep longer so later nodes finish first!
			switch task.Node.Name {
			case "n0":
				time.Sleep(120 * time.Millisecond)
			case "n1":
				time.Sleep(80 * time.Millisecond)
			case "n2":
				time.Sleep(40 * time.Millisecond)
			default:
				time.Sleep(10 * time.Millisecond)
			}
			inFlight.Add(-1)
			return defaultNodeOutcome(task)
		},
	}

	server := testServer(t, Config{Executor: exec, MaxConcurrentNodes: 3})
	ts := httptest.NewServer(server)
	defer ts.Close()
	conn := dialServer(t, ts, "/miaospeed", nil)

	req := Request{
		Basics:  Basics{ID: "conc-1", Slave: "local", SlaveName: "local", Invoker: "1", Version: "1.0"},
		Options: Options{Matrices: []MatrixEntry{{Type: MatrixRTTPing}}},
		Configs: Configs{ApiVersion: 3, TaskTimeout: 2500},
		Vendor:  "Clash",
		Nodes: []Node{
			{Name: "0", Payload: "name: n0\ntype: ss\nserver: 127.0.0.1\nport: 1080\n"},
			{Name: "1", Payload: "name: n1\ntype: ss\nserver: 127.0.0.2\nport: 1080\n"},
			{Name: "2", Payload: "name: n2\ntype: ss\nserver: 127.0.0.3\nport: 1080\n"},
			{Name: "3", Payload: "name: n3\ntype: ss\nserver: 127.0.0.4\nport: 1080\n"},
		},
		RandomSequence: "seq",
	}
	if err := conn.Write(context.Background(), websocket.MessageText, signedPayload(t, req)); err != nil {
		t.Fatalf("write request: %v", err)
	}

	first := readMessage(t, conn)
	if first.Progress == nil || first.Progress.Queuing != 4 {
		t.Fatalf("handshake progress = %+v, want queuing=4", first.Progress)
	}

	var queuingSeen []int
	for range 4 {
		msg := readMessage(t, conn)
		if msg.Progress == nil {
			t.Fatalf("expected progress frame, got %+v", msg)
		}
		queuingSeen = append(queuingSeen, msg.Progress.Queuing)
	}
	if queuingSeen[0] != 3 || queuingSeen[1] != 2 || queuingSeen[2] != 1 || queuingSeen[3] != 0 {
		t.Fatalf("queuing progression = %v, want [3 2 1 0]", queuingSeen)
	}

	final := readMessage(t, conn)
	if final.Result == nil || len(final.Result.Results) != 4 {
		t.Fatalf("terminal result = %+v", final)
	}
	for i, want := range []string{"n0", "n1", "n2", "n3"} {
		if final.Result.Results[i].ProxyInfo.Name != want {
			t.Fatalf("terminal result[%d] = %q, want %q", i, final.Result.Results[i].ProxyInfo.Name, want)
		}
	}
	if maxInFlight.Load() < 2 {
		t.Fatalf("max concurrent in-flight = %d, expected >= 2 with MaxConcurrentNodes=3", maxInFlight.Load())
	}
}

func TestCompatServerMihomoDNSDualStackGeoAndScriptColors(t *testing.T) {
	var (
		mu          sync.Mutex
		builtServer string
	)
	paths := &recordingPaths{
		inner: &stubPath{},
		onBuild: func(node model.ProxyNode) {
			mu.Lock()
			if s, ok := node.Config["server"].(string); ok {
				builtServer = s
			}
			mu.Unlock()
		},
	}
	prober := &stubProber{
		handler: func(req engine.FetchRequest) (engine.FetchResult, error) {
			switch {
			case strings.Contains(req.URL, "exit-main"):
				return engine.FetchResult{StatusCode: 200, Body: `{"ip":"203.0.113.7","country_code":"US","asn":15169,"asn_organization":"Google LLC","isp":"Google"}`}, nil
			case strings.Contains(req.URL, "exit-v4"):
				return engine.FetchResult{StatusCode: 200, Body: `{"ip":"203.0.113.7","country_code":"US","asn":15169,"asn_organization":"Google LLC","isp":"Google"}`}, nil
			case strings.Contains(req.URL, "exit-v6"):
				return engine.FetchResult{StatusCode: 200, Body: `{"ip":"2001:db8::7","country_code":"JP","asn":2497,"asn_organization":"IIJ","isp":"IIJ"}`}, nil
			default:
				return engine.FetchResult{StatusCode: 404}, nil
			}
		},
	}
	exec := NewEngineExecutor(EngineExecutorOptions{
		BackendID: "backend-geo",
		Paths:     paths,
		Prober:    prober,
		Targets: []engine.Target{
			{Purpose: engine.PurposeExitEcho, URL: "http://exit-main.test/ip"},
			{Purpose: engine.PurposeExitV4, URL: "http://exit-v4.test/ip"},
			{Purpose: engine.PurposeExitV6, URL: "http://exit-v6.test/ip"},
		},
	})
	server := testServer(t, Config{Executor: exec, MaxConcurrentNodes: 2})
	ts := httptest.NewServer(server)
	defer ts.Close()
	conn := dialServer(t, ts, "/miaospeed", nil)

	dnsToken, err := engine.EncodeMihomoDNSToken(&model.ResolverProfile{
		Hosts: map[string][]string{"edge.example.test": {"198.51.100.42"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	req := Request{
		Basics: Basics{ID: "geo-1", Slave: "local", SlaveName: "local", Invoker: "1", Version: "1.0"},
		Options: Options{Matrices: []MatrixEntry{
			{Type: MatrixInboundGeoIP},
			{Type: MatrixOutboundGeoIP},
			{Type: MatrixScriptTest, Params: "color_check"},
		}},
		Configs: Configs{
			ApiVersion:  3,
			TaskTimeout: 2500,
			DNSServers:  []string{dnsToken},
			Scripts: []Script{{
				ID:            "color_check",
				Type:          "media",
				Content:       `function handler() { return { text: "解锁 US", color: "#ffffff", background: "#22c55e" }; }`,
				TimeoutMillis: 3000,
			}},
		},
		Vendor:         "Clash",
		Nodes:          []Node{{Name: "0", Payload: "name: edge-node\ntype: ss\nserver: edge.example.test\nport: 443\ncipher: aes-128-gcm\npassword: p\n"}},
		RandomSequence: "seq",
	}
	if err := conn.Write(context.Background(), websocket.MessageText, signedPayload(t, req)); err != nil {
		t.Fatal(err)
	}
	readMessage(t, conn) // handshake
	readMessage(t, conn) // node 0 progress
	final := readMessage(t, conn)
	if final.Result == nil || len(final.Result.Results) != 1 {
		t.Fatalf("final = %+v", final)
	}
	mats := final.Result.Results[0].Matrices
	if len(mats) != 3 {
		t.Fatalf("matrices len = %d, want 3", len(mats))
	}

	// Verify mihomo:// hosts pinned the node server to 198.51.100.42!
	mu.Lock()
	gotPinned := builtServer
	mu.Unlock()
	if gotPinned != "198.51.100.42" {
		t.Fatalf("node server was not pinned via mihomo:// DNS: got %q, want 198.51.100.42", gotPinned)
	}

	// Verify GEOIP_INBOUND mapped to topology.node_entry with domain + resolved IP.
	var inGeo geoResult
	if err := json.Unmarshal([]byte(mats[0].Payload), &inGeo); err != nil {
		t.Fatal(err)
	}
	if inGeo.Domain != "edge.example.test" || len(inGeo.IPv4Stack) != 1 || inGeo.IPv4Stack[0].IP != "198.51.100.42" {
		t.Fatalf("inbound geo = %+v", inGeo)
	}

	// Verify GEOIP_OUTBOUND carries dual-stack IPv4 + IPv6 with ASN/Org/CountryCode.
	var outGeo geoResult
	if err := json.Unmarshal([]byte(mats[1].Payload), &outGeo); err != nil {
		t.Fatal(err)
	}
	if outGeo.MainStack == nil || outGeo.MainStack.IP != "203.0.113.7" || outGeo.MainStack.ASN != 15169 || outGeo.MainStack.CountryCode != "US" || outGeo.MainStack.ASNOrg != "Google LLC" {
		t.Fatalf("outbound main geo = %+v", outGeo.MainStack)
	}
	if len(outGeo.IPv4Stack) != 1 || len(outGeo.IPv6Stack) != 1 || outGeo.IPv6Stack[0].IP != "2001:db8::7" || outGeo.IPv6Stack[0].ASN != 2497 || outGeo.IPv6Stack[0].CountryCode != "JP" {
		t.Fatalf("outbound dual-stack geo = v4:%+v v6:%+v", outGeo.IPv4Stack, outGeo.IPv6Stack)
	}

	// Verify script Color/Background propagated from handler().
	var sr scriptResult
	if err := json.Unmarshal([]byte(mats[2].Payload), &sr); err != nil {
		t.Fatal(err)
	}
	if sr.Text != "解锁 US" || sr.Color != "#ffffff" || sr.Background != "#22c55e" {
		t.Fatalf("scriptResult = %+v", sr)
	}
}

type recordingPaths struct {
	inner   engine.NodePath
	onBuild func(model.ProxyNode)
}

func (p *recordingPaths) Build(node model.ProxyNode) (engine.NodePath, func() error, error) {
	if p.onBuild != nil {
		p.onBuild(node)
	}
	return p.inner, nil, nil
}

func TestReverseHandlerAndReverseClientBidirectionalLoopback(t *testing.T) {
	slave, err := NewSlaveClient(Slave{
		ID:       "rev-loop",
		Reverse:  true,
		Path:     "/v1/compat/reverse/rev-loop",
		Token:    fixtureToken,
		PoolSize: 1,
		Option: Configs{
			ApiVersion:  3,
			PingAddress: "https://www.gstatic.com/generate_204",
			DownloadURL: "https://example.test/10mb",
			UploadURL:   "https://example.test/up",
		},
	}, "bot-1")
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()
	slave.reverseHeartbeatOverride = 200 * time.Millisecond

	life, stopLife := context.WithCancel(context.Background())
	defer stopLife()
	srv := httptest.NewServer(slave.ReverseHandler(life))
	defer srv.Close()

	wsURL := "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/v1/compat/reverse/rev-loop?secret=dont-expose"
	rc, err := NewReverseClient(ReverseClientConfig{
		ID:                 "agent-rev-1",
		URL:                wsURL,
		Token:              fixtureToken,
		UploadEnabled:      true,
		MaxConcurrentNodes: 2,
		Version:            "4.8.0-shione-rev",
		BackendID:          "rev-backend",
		PoolSize:           1,
		Executor:           &fakeExecutor{},
		HeartbeatInterval:  200 * time.Millisecond,
		MinBackoff:         50 * time.Millisecond,
		MaxBackoff:         200 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewReverseClient: %v", err)
	}
	rc.Start(context.Background())
	defer rc.Close()

	// Wait for control + 1 session to connect.
	waitUntil(t, 3*time.Second, func() bool {
		return slave.ControlConnected() && slave.ActiveSessions() >= 1 && rc.Status().ControlConnected && rc.Status().ActiveSessions >= 1
	}, "initial control+session connection")

	// Status must be sanitized (no query secret).
	st := rc.Status()
	if strings.Contains(st.URL, "dont-expose") || strings.Contains(st.URL, "?") {
		t.Fatalf("ReverseClientStatus.URL leaked query params: %q", st.URL)
	}
	if !st.Connected || !st.ControlConnected || st.ActiveSessions != 1 || st.PoolTarget != 1 {
		t.Fatalf("unexpected initial ReverseClientStatus: %+v", st)
	}

	// Scale up pool from 1 -> 3 over the control channel!
	if err := slave.ScaleReversePool(3); err != nil {
		t.Fatalf("ScaleReversePool(3): %v", err)
	}
	waitUntil(t, 3*time.Second, func() bool {
		return slave.ActiveSessions() == 3 && rc.Status().ActiveSessions == 3 && rc.Status().PoolTarget == 3
	}, "scale up to 3 sessions")

	// ProbeVersion over active reverse session returns real MiaoSpeedVersion!
	ver, err := slave.ProbeVersion(context.Background())
	if err != nil || ver != "4.8.0-shione-rev" {
		t.Fatalf("reverse ProbeVersion = (%q, %v), want 4.8.0-shione-rev", ver, err)
	}

	// Run 2 concurrent tasks over the scaled reverse session pool!
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for idx := range 2 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req := worker.ExecRequest{
				TaskID:    fmt.Sprintf("rev-task-%d", i),
				BackendID: "koipy-rev",
				Attempt:   1,
				Nodes: []model.ProxyNode{
					{InstanceID: "n0", Config: map[string]any{"name": "n0", "type": "ss", "server": "127.0.0.1", "port": 1080}},
					{InstanceID: "n1", Config: map[string]any{"name": "n1", "type": "ss", "server": "127.0.0.2", "port": 1080}},
				},
				Selection: selectionForIDs(engine.ItemTCPPing, engine.ItemDownload, engine.ItemUpload),
			}
			res, err := slave.Run(context.Background(), req)
			if err != nil {
				errs <- err
				return
			}
			if res.Failure != nil || len(res.Measurements) != 6 {
				errs <- fmt.Errorf("task %d unexpected result: failure=%+v count=%d", i, res.Failure, len(res.Measurements))
				return
			}
		}(idx)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	// Sessions replenish back to 3 after serving tasks, then scale down to 1!
	waitUntil(t, 3*time.Second, func() bool {
		return slave.ActiveSessions() == 3
	}, "session replenishment to 3")

	if err := slave.ScaleReversePool(1); err != nil {
		t.Fatalf("ScaleReversePool(1): %v", err)
	}
	waitUntil(t, 3*time.Second, func() bool {
		return slave.ActiveSessions() == 1 && rc.Status().PoolTarget == 1
	}, "scale down to 1")

	// Close cleanly.
	if err := rc.Close(); err != nil {
		t.Fatalf("rc.Close: %v", err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		return !slave.ControlConnected() && slave.ActiveSessions() == 0
	}, "disconnect after rc.Close")
}

func TestReverseHandlerStringTimestampRolesAndKeepalive(t *testing.T) {
	slave, err := NewSlaveClient(Slave{
		ID:      "rev-proto",
		Reverse: true,
		Path:    "/rev",
		Token:   fixtureToken,
		Option:  Configs{ApiVersion: 3},
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()

	srv := httptest.NewServer(slave.ReverseHandler(context.Background()))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	// 1. Invalid role must be rejected.
	badConn := dialServer(t, srv, "/rev", nil)
	now := time.Now().Unix()
	_ = wsjson.Write(ctx, badConn, map[string]any{
		"Type":      "hello",
		"Protocol":  "msr-v1",
		"Nonce":     "bad-role-nonce",
		"Timestamp": strconv.FormatInt(now, 10),
		"Role":      "bogus",
		"Sign":      signRequest(fixtureToken, "", fmt.Sprintf("reverse-hello|bad-role-nonce|%d", now)),
	})
	var badAck ReverseAck
	if err := wsjson.Read(ctx, badConn, &badAck); err == nil {
		t.Fatal("expected bogus role to be rejected")
	}
	badConn.CloseNow()

	// 2. String Timestamp + Role "session" succeeds with full ReverseAck and survives JSON ping keepalive!
	conn := dialServer(t, srv, "/rev", nil)
	defer conn.CloseNow()
	if err := wsjson.Write(ctx, conn, map[string]any{
		"Type":      "hello",
		"Protocol":  "msr-v1",
		"Nonce":     "str-ts-nonce",
		"Timestamp": strconv.FormatInt(now, 10),
		"Role":      "session",
		"Sign":      signRequest(fixtureToken, "", fmt.Sprintf("reverse-hello|str-ts-nonce|%d", now)),
	}); err != nil {
		t.Fatal(err)
	}
	var ack ReverseAck
	if err := wsjson.Read(ctx, conn, &ack); err != nil {
		t.Fatalf("string timestamp ack failed: %v", err)
	}
	if ack.Type != "ack" || ack.Protocol != "msr-v1" || !ack.Control || ack.Heartbeat <= 0 || ack.Pool < 1 {
		t.Fatalf("incomplete ReverseAck: %+v", ack)
	}

	// Send JSON ping keepalive on idle session -> must reply pong and stay connected!
	if err := wsjson.Write(ctx, conn, ReverseControlMsg{Type: "ping", Timestamp: now}); err != nil {
		t.Fatal(err)
	}
	var pong ReverseControlMsg
	if err := wsjson.Read(ctx, conn, &pong); err != nil || pong.Type != "pong" {
		t.Fatalf("idle session keepalive pong = (%+v, %v)", pong, err)
	}
	if !slave.ReverseConnected() {
		t.Fatal("idle session dropped after JSON keepalive frame")
	}
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, label string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", label)
}

func TestReverseClientSessionSurvivesHeartbeatDuringLongTaskAndDetectsCancel(t *testing.T) {
	slave, err := NewSlaveClient(Slave{
		ID:      "rev-hb",
		Reverse: true,
		Path:    "/rev-hb",
		Token:   fixtureToken,
		Option:  Configs{ApiVersion: 3, PingAddress: "https://www.gstatic.com/generate_204"},
	}, "bot-hb")
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()
	slave.reverseHeartbeatOverride = 60 * time.Millisecond

	var (
		mode           atomic.Int32 // 0 = slow complete, 1 = block until canceled
		cancelObserved = make(chan struct{}, 1)
		taskStarted    = make(chan struct{}, 1)
	)
	exec := &ctxExecutor{
		run: func(ctx context.Context, task TaskNode) NodeResult {
			if mode.Load() == 0 {
				// Sleep across multiple 60ms heartbeat ping/pong cycles while
				// runCompatTask is running; must NOT abort on ping timeout.
				select {
				case <-time.After(320 * time.Millisecond):
					return defaultNodeOutcome(task)
				case <-ctx.Done():
					return failedNodeResult(task, model.OwnerBackend, "canceled unexpectedly")
				}
			}
			select {
			case taskStarted <- struct{}{}:
			default:
			}
			<-ctx.Done()
			select {
			case cancelObserved <- struct{}{}:
			default:
			}
			return failedNodeResult(task, model.OwnerBackend, "canceled")
		},
	}

	srv := httptest.NewServer(slave.ReverseHandler(context.Background()))
	defer srv.Close()

	rc, err := NewReverseClient(ReverseClientConfig{
		ID:                "agent-hb",
		URL:               "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/rev-hb",
		Token:             fixtureToken,
		Version:           "4.8.0-hb",
		PoolSize:          1,
		Executor:          exec,
		HeartbeatInterval: 60 * time.Millisecond,
		MinBackoff:        30 * time.Millisecond,
		MaxBackoff:        100 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	rc.Start(context.Background())
	defer rc.Close()

	waitUntil(t, 3*time.Second, func() bool {
		return slave.ActiveSessions() >= 1
	}, "session ready")

	// 1. Long task surviving multiple concurrent WebSocket Ping/Pong cycles.
	req := worker.ExecRequest{
		TaskID:    "hb-long-1",
		BackendID: "koipy-hb",
		Attempt:   1,
		Nodes:     []model.ProxyNode{{InstanceID: "n0", Config: map[string]any{"name": "n0", "type": "ss", "server": "127.0.0.1", "port": 1080}}},
		Selection: selectionForIDs(engine.ItemTCPPing),
	}
	res, err := slave.Run(context.Background(), req)
	if err != nil || res.Failure != nil || len(res.Measurements) != 1 || res.Measurements[0].Status != model.StatusSuccess {
		t.Fatalf("long task across heartbeats failed: res=%+v err=%v", res, err)
	}

	// Wait for session replenishment.
	waitUntil(t, 3*time.Second, func() bool {
		return slave.ActiveSessions() >= 1
	}, "session replenished")

	// 2. Peer-initiated cancel via SlaveClient.Cancel must cancel Executor.RunNode ctx promptly.
	mode.Store(1)
	req.TaskID = "hb-cancel-2"
	if _, err := slave.Start(context.Background(), req); err != nil {
		t.Fatalf("Start: %v", err)
	}
	select {
	case <-taskStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("reverse task did not start")
	}
	if st, err := slave.Cancel(context.Background(), req.TaskID, req.BackendID, req.Attempt); err != nil || st.State != worker.ExecCanceled {
		t.Fatalf("Cancel = (%+v, %v)", st, err)
	}
	select {
	case <-cancelObserved:
	case <-time.After(2 * time.Second):
		t.Fatal("ReverseClient did not observe peer disconnect/cancel during runCompatTask")
	}
}

type ctxExecutor struct {
	run func(context.Context, TaskNode) NodeResult
}

func (e *ctxExecutor) RunNode(ctx context.Context, task TaskNode) NodeResult {
	return e.run(ctx, task)
}

func TestReverseClientSanitizesDialErrorURLSecrets(t *testing.T) {
	rc, err := NewReverseClient(ReverseClientConfig{
		ID:         "secret-check",
		URL:        "ws://alice:supersecretpass@127.0.0.1:1/rev?token=querysecret123",
		Token:      "sharedtoksecret",
		Executor:   &fakeExecutor{},
		MinBackoff: 50 * time.Millisecond,
		MaxBackoff: 100 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewReverseClient: %v", err)
	}
	rc.Start(context.Background())
	defer rc.Close()

	waitUntil(t, 3*time.Second, func() bool {
		return rc.Status().LastError != ""
	}, "dial error recorded")

	st := rc.Status()
	for _, secret := range []string{"alice", "supersecretpass", "querysecret123", "sharedtoksecret", "token="} {
		if strings.Contains(st.LastError, secret) {
			t.Errorf("LastError leaked secret %q: %q", secret, st.LastError)
		}
		if strings.Contains(st.URL, secret) {
			t.Errorf("Status.URL leaked secret %q: %q", secret, st.URL)
		}
	}
	// Also test direct http(s):// rewrite scrubbing in sanitizeReverseError.
	raw := `Get "https://alice:supersecretpass@127.0.0.1:1/rev?token=querysecret123": dial tcp: connection refused`
	scrubbed := sanitizeReverseError(raw, "sharedtoksecret", DefaultBuildToken, "wss://alice:supersecretpass@127.0.0.1:1/rev?token=querysecret123", "wss://127.0.0.1:1/rev")
	for _, secret := range []string{"alice", "supersecretpass", "querysecret123", "token="} {
		if strings.Contains(scrubbed, secret) {
			t.Errorf("sanitizeReverseError leaked %q in %q", secret, scrubbed)
		}
	}
}

func TestReverseConnectedStaysOnlineAndCapabilitiesDoesNotConsumePoolOneSession(t *testing.T) {
	slave, err := NewSlaveClient(Slave{
		ID:       "rev-pool1",
		Reverse:  true,
		Path:     "/rev-pool1",
		Token:    fixtureToken,
		PoolSize: 1,
		Option:   Configs{ApiVersion: 3, PingAddress: "https://www.gstatic.com/generate_204"},
	}, "bot-p1")
	if err != nil {
		t.Fatal(err)
	}
	defer slave.Close()

	var (
		hookMu sync.Mutex
		events []bool
	)
	slave.SetReverseStateHook(func(connected bool) {
		hookMu.Lock()
		events = append(events, connected)
		hookMu.Unlock()
	})

	srv := httptest.NewServer(slave.ReverseHandler(context.Background()))
	defer srv.Close()

	rc, err := NewReverseClient(ReverseClientConfig{
		ID:         "agent-p1",
		URL:        "ws://" + strings.TrimPrefix(srv.URL, "http://") + "/rev-pool1",
		Token:      fixtureToken,
		Version:    "4.8.2-pool1",
		PoolSize:   1,
		Executor:   &fakeExecutor{},
		MinBackoff: 30 * time.Millisecond,
		MaxBackoff: 100 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	rc.Start(context.Background())
	defer rc.Close()

	waitUntil(t, 3*time.Second, func() bool {
		return slave.ControlConnected() && slave.ActiveSessions() == 1 && slave.ReverseConnected()
	}, "control and pool-1 session connected")

	// Capabilities() must return static ManagedExecutor flags + cached version
	// WITHOUT consuming the sole reverse session or triggering any offline flip.
	for range 3 {
		caps, err := slave.Capabilities(context.Background())
		if err != nil {
			t.Fatalf("Capabilities: %v", err)
		}
		if !caps.Cancellation || caps.Metered || !caps.SubscriptionDNS || !caps.MultiThreadSpeed {
			t.Fatalf("unexpected Capabilities: %+v", caps)
		}
		if caps.Version != "4.8.2-pool1" {
			t.Fatalf("Capabilities.Version = %q, want 4.8.2-pool1", caps.Version)
		}
		if slave.ActiveSessions() != 1 {
			t.Fatalf("Capabilities consumed reverse session: active=%d, want 1", slave.ActiveSessions())
		}
	}

	// ProbeVersion consumes the sole session, yet ReverseConnected must remain
	// true and NO offline hook may fire while the control channel stays connected.
	ver, err := slave.ProbeVersion(context.Background())
	if err != nil || ver != "4.8.2-pool1" {
		t.Fatalf("ProbeVersion = (%q, %v), want 4.8.2-pool1", ver, err)
	}
	if !slave.ReverseConnected() || !slave.ControlConnected() {
		t.Fatalf("reverse flipped offline after ProbeVersion: connected=%v control=%v", slave.ReverseConnected(), slave.ControlConnected())
	}

	// Immediately running a task after ProbeVersion must also succeed without
	// flapping offline while the PoolSize=1 session replenishes.
	req := worker.ExecRequest{
		TaskID:    "pool1-task",
		BackendID: "koipy-p1",
		Attempt:   1,
		Nodes:     []model.ProxyNode{{InstanceID: "n0", Config: map[string]any{"name": "n0", "type": "ss", "server": "127.0.0.1", "port": 1080}}},
		Selection: selectionForIDs(engine.ItemTCPPing),
	}
	res, err := slave.Run(context.Background(), req)
	if err != nil || res.Failure != nil || len(res.Measurements) != 1 || res.Measurements[0].Status != model.StatusSuccess {
		t.Fatalf("Run after ProbeVersion failed: res=%+v err=%v", res, err)
	}

	hookMu.Lock()
	midEvents := append([]bool(nil), events...)
	hookMu.Unlock()
	if len(midEvents) != 1 || !midEvents[0] {
		t.Fatalf("expected exactly one [true] state transition while control stayed connected, got %v", midEvents)
	}

	// Closing ReverseClient disconnects both control and session, firing a single
	// false transition.
	if err := rc.Close(); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, 2*time.Second, func() bool {
		return !slave.ReverseConnected() && !slave.ControlConnected() && slave.ActiveSessions() == 0
	}, "full disconnect after Close")

	hookMu.Lock()
	finalEvents := append([]bool(nil), events...)
	hookMu.Unlock()
	if len(finalEvents) != 2 || !finalEvents[0] || finalEvents[1] {
		t.Fatalf("expected [true false] state transitions across lifecycle, got %v", finalEvents)
	}
}
