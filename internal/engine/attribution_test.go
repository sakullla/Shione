package engine

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/nodes"
)

// deadNodePath is a NodePath whose TCP and UDP dials always fail with the
// production node marker. It reproduces "the node itself cannot dial" without
// needing a broken SOCKS endpoint.
type deadNodePath struct {
	// underlying mirrors the real nodePath: a net.OpError-shaped cause wrapped
	// in the node marker.
	cause error
}

func (d *deadNodePath) DialContext(context.Context, string, string) (net.Conn, error) {
	return nil, nodeUnavailable(d.cause)
}

func (d *deadNodePath) DialPacket(context.Context, string, string) (net.Conn, error) {
	return nil, nodeUnavailable(d.cause)
}

func (d *deadNodePath) HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: d.DialContext, Proxy: nil, DisableKeepAlives: true}, Timeout: timeout}
}

func (d *deadNodePath) TLSClient(timeout time.Duration, cfg *tls.Config) *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: d.DialContext, TLSClientConfig: cfg, Proxy: nil}, Timeout: timeout}
}

func (d *deadNodePath) Describe() string  { return "dead://" }
func (d *deadNodePath) SupportsUDP() bool { return false }

// TestNodeDialFailureOwnedByNode is the P1 regression for node attribution:
// with the real native prober and a node that cannot dial, exit IP, IP risk,
// speed hijack and a script request are all owner=node, while an ordinary
// target HTTP error (connection accepted, error status) stays owner=target.
func TestNodeDialFailureOwnedByNode(t *testing.T) {
	// A node-side cause shaped like a real adapter failure.
	cause := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("proxy connect refused")}
	dead := &deadNodePath{cause: cause}

	// Target server: never reached through the dead node, but reachable for the
	// direct reference download of the hijack item.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/speedtest":
			_, _ = w.Write([]byte("reference body"))
		default:
			_, _ = w.Write([]byte("IP: 203.0.113.9 Location: US"))
		}
	}))
	defer srv.Close()

	src := testScript("deadnode", true, 2*time.Second, `
		function Export(){
			var r = __request("`+srv.URL+`/exit", "GET", {}, "", 0);
			if (r && r.error) { return { success:false, text: r.error }; }
			return { success:true, text:"unexpected" };
		}`)
	engine := NewWithScripts(Config{Targets: testTargets(srv), SingleTimeout: 2 * time.Second}, []ScriptSource{src})

	got := engine.RunNode(context.Background(), dead, Batch{
		TaskID: "t", NodeID: "n", BackendID: "b",
		Selection: selectionOf(ItemExitIP, ItemIPRisk, ItemSpeedHijack, ItemSSH22, "script.deadnode"),
	})
	byID := map[string]model.Measurement{}
	for _, m := range got {
		byID[m.ItemID] = m
	}
	for _, id := range []string{ItemExitIP, ItemIPRisk, ItemSpeedHijack, ItemSSH22, "script.deadnode"} {
		m, ok := byID[id]
		if !ok {
			t.Fatalf("%s produced no measurement", id)
		}
		if m.FailureOwner != model.OwnerNode {
			t.Fatalf("%s owner = %q, want node (status=%s msg=%s)", id, m.FailureOwner, m.Status, m.Message)
		}
		t.Logf("observed: %s owner=%s status=%s msg=%s", id, m.FailureOwner, m.Status, m.Message)
	}

	// A target that answers through a healthy node with a refusal status is a
	// target restriction, not a node failure.
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer live.Close()
	engine2 := New(Config{Targets: []Target{{Purpose: PurposeIPRisk, URL: live.URL + "/risk"}}, SingleTimeout: 2 * time.Second}, nil)
	m := runOne(t, engine2, socksPath(t, newTestSocks5(t), false), ItemIPRisk)
	if m.Status != model.StatusRestricted || m.FailureOwner != model.OwnerTarget {
		t.Fatalf("target HTTP refusal misattributed: status=%s owner=%q msg=%s", m.Status, m.FailureOwner, m.Message)
	}
	t.Logf("observed: target HTTP refusal owner=%q status=%s", m.FailureOwner, m.Status)
}

// TestRealNodePathHTTPFailureOwnedByNode drives the production nodePath (a
// real core node whose SOCKS endpoint accepts then closes) through the HTTP
// prober, proving NodeErr survives net/http's *url.Error wrapping.
func TestRealNodePathHTTPFailureOwnedByNode(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
	}))
	defer srv.Close()

	node, err := nodes.NewKernel().Build(map[string]any{
		"name": "dead-http", "type": "socks5", "server": "127.0.0.1", "port": ln.Addr().(*net.TCPAddr).Port,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()

	engine := New(Config{
		Targets: []Target{
			{Purpose: PurposeExitEcho, URL: srv.URL + "/exit"},
			{Purpose: PurposeIPRisk, URL: srv.URL + "/risk"},
		},
		SingleTimeout: 500 * time.Millisecond,
	}, nil)
	got := engine.RunNode(context.Background(), NewNodePath(node),
		Batch{Selection: selectionOf(ItemExitIP, ItemIPRisk)})
	for _, m := range got {
		if m.FailureOwner != model.OwnerNode {
			t.Fatalf("%s owner = %q, want node (msg=%s)", m.ItemID, m.FailureOwner, m.Message)
		}
		t.Logf("observed: real dead node %s owner=%s msg=%s", m.ItemID, m.FailureOwner, m.Message)
	}
	if hits != 0 {
		t.Fatalf("target saw %d direct requests; no fallback allowed", hits)
	}
}

// TestFetchMarksNodeErr verifies the native prober itself sets NodeErr when
// the dial through the node fails, regardless of the error's concrete shape.
func TestFetchMarksNodeErr(t *testing.T) {
	prober := &serviceProbe{}
	dead := &deadNodePath{cause: fmt.Errorf("connect: connection refused")}
	res, err := prober.Fetch(context.Background(), dead, FetchRequest{
		URL: "http://example.test/", Method: http.MethodGet, Timeout: time.Second,
	})
	if err == nil {
		t.Fatal("expected a fetch error")
	}
	if res.NodeErr == nil {
		t.Fatalf("NodeErr is nil for a node dial failure: %v", err)
	}
	if !isNodeError(res.NodeErr) {
		t.Fatalf("NodeErr does not carry the node marker: %v", res.NodeErr)
	}

	// A plain HTTP-level failure after a connection existed must not be a node
	// failure.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	res, err = prober.Fetch(context.Background(), socksPath(t, newTestSocks5(t), false), FetchRequest{
		URL: srv.URL, Method: http.MethodGet, Timeout: time.Second,
	})
	if err != nil || res.NodeErr != nil {
		t.Fatalf("healthy fetch = err %v NodeErr %v", err, res.NodeErr)
	}
}

// TestHijackLargeIdenticalBody is the P1 regression for the hijack false
// positive: a body larger than the node-side cap must compare equal when both
// sides read the same prefix.
func TestHijackLargeIdenticalBody(t *testing.T) {
	body := make([]byte, 300<<10)
	for i := range body {
		body[i] = byte(i % 251)
	}
	sum := sha256.Sum256(body[:hijackPrefixBytes])
	wantHash := hex.EncodeToString(sum[:8])

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	// The node side and the direct side both use the real native prober, so
	// the caps are exercised for real.
	engine := New(Config{Targets: []Target{{Purpose: PurposeSpeedtest, URL: srv.URL + "/speedtest"}}, SingleTimeout: 3 * time.Second}, nil)
	m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemSpeedHijack)
	if m.Status != model.StatusSuccess || !m.HasValue || m.Value != 0 {
		t.Fatalf(">128KiB identical body judged hijacked: %+v", m)
	}
	if m.Text != "Hijacked=0" {
		t.Fatalf("hijack text = %q", m.Text)
	}
	t.Logf("observed: 300KiB identical body -> status=%s value=%v text=%s (prefix hash %s)", m.Status, m.Value, m.Text, wantHash)

	// A differing prefix is still a hijack. Node and direct sides are faked so
	// each can return a different body of the same capped length.
	altered := append([]byte(nil), body...)
	altered[0] ^= 0xFF
	tamperedHash := sha256.Sum256(altered[:hijackPrefixBytes])
	prober := &fakeProber{
		handler: func(FetchRequest) (FetchResult, error) {
			return FetchResult{StatusCode: 200, Hash: hex.EncodeToString(tamperedHash[:8]), Length: hijackPrefixBytes}, nil
		},
		direct: func(string) (FetchResult, error) {
			return FetchResult{StatusCode: 200, Hash: wantHash, Length: hijackPrefixBytes}, nil
		},
	}
	engine2 := New(Config{Targets: []Target{{Purpose: PurposeSpeedtest, URL: srv.URL}}, Prober: prober}, nil)
	m = runOne(t, engine2, socksPath(t, newTestSocks5(t), false), ItemSpeedHijack)
	if m.Status != model.StatusSuccess || m.Value != 1 {
		t.Fatalf("differing prefix not judged hijacked: %+v", m)
	}
}

// TestSSHNodeFailureVersusTargetRefused is the regression for SSH 22
// attribution: a dial failure through the production node path is owner=node,
// never a decided target refusal. The proxied path cannot prove whether a
// refusal came from the node or from the target port, so the item never
// claims "decided 0" for a failed dial; the decided zero is reserved for an
// established connection that answers without speaking SSH.
func TestSSHNodeFailureVersusTargetRefused(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	engine := New(Config{Targets: []Target{{Purpose: PurposeSSH, URL: srv.URL}}, SingleTimeout: 2 * time.Second}, nil)

	// Node failure: the adapter cause mentions "connection refused", which the
	// old text-substring check mistook for a target refusal.
	dead := &deadNodePath{cause: errors.New("connect: connection refused")}
	m := runOne(t, engine, dead, ItemSSH22)
	if m.FailureOwner != model.OwnerNode {
		t.Fatalf("dead node ssh owner = %q (status=%s msg=%s)", m.FailureOwner, m.Status, m.Message)
	}
	if m.Status == model.StatusSuccess {
		t.Fatalf("dead node ssh reported success: %+v", m)
	}
	t.Logf("observed: dead node ssh owner=%s status=%s msg=%s", m.FailureOwner, m.Status, m.Message)

	// A real target port that refuses through a real SOCKS5 node. The pinned
	// adapter does not surface the SOCKS REP failure at dial time, so the dial
	// returns and the handshake reads EOF: recorded honestly as failed with
	// target owner, never as success/0.
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedAddr := closed.Addr().String()
	_ = closed.Close()
	engine = New(Config{Targets: []Target{{Purpose: PurposeSSH, URL: "http://" + closedAddr + "/"}}, SingleTimeout: 2 * time.Second}, nil)
	m = runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemSSH22)
	if m.Status != model.StatusFailed || m.FailureOwner != model.OwnerTarget {
		t.Fatalf("proxied target refusal = %+v (want failed/owner=target)", m)
	}
	t.Logf("observed: proxied target-port refusal owner=%s status=%s msg=%s", m.FailureOwner, m.Status, m.Message)
}

// TestNewScriptsNeverPanic is the P1 regression for New: every script
// registered through the public entry (enabled, disabled, and without a
// resolvable source) yields an attributed measurement instead of a panic.
func TestNewScriptsNeverPanic(t *testing.T) {
	enabled := model.Script{ID: "enabled", Name: "enabled", Version: "1", Kind: model.ScriptCustom,
		Enabled: true, ItemID: "script.enabled", Source: "builtin:" + ExampleExportScriptID}
	disabled := model.Script{ID: "disabled", Name: "disabled", Version: "1", Kind: model.ScriptCustom,
		Enabled: false, ItemID: "script.disabled"}
	sourceless := model.Script{ID: "sourceless", Name: "sourceless", Version: "2", Kind: model.ScriptCustom,
		Enabled: true, ItemID: "script.sourceless", Source: "file:not-readable.js"}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	engine := New(Config{BaseURL: srv.URL}, []model.Script{enabled, disabled, sourceless})
	path := socksPath(t, newTestSocks5(t), false)

	// Enabled builtin source: executes and succeeds.
	m := runOne(t, engine, path, "script.enabled")
	if m.Status != model.StatusSuccess {
		t.Fatalf("enabled builtin script = %+v", m)
	}

	// Disabled: reported as disabled, never executed, no panic.
	m = runOne(t, engine, path, "script.disabled")
	if m.Status != model.StatusFailed || m.FailureOwner != model.OwnerScript || !strings.Contains(m.Message, "disabled") {
		t.Fatalf("disabled script = %+v", m)
	}
	disabledMsg := m.Message

	// Unresolvable source: reported as a load failure, no panic.
	m = runOne(t, engine, path, "script.sourceless")
	if m.Status != model.StatusFailed || m.FailureOwner != model.OwnerScript || !strings.Contains(m.Message, "load failed") {
		t.Fatalf("sourceless script = %+v", m)
	}
	sourcelessMsg := m.Message
	t.Logf("observed: enabled script success; disabled script message=%q; sourceless script message=%q",
		disabledMsg, sourcelessMsg)
}

// TestScriptRequestHonorsScriptDeadline is the P2 regression for the script
// request context: a __request blocked on a slow target is cancelled when the
// script timeout fires, instead of waiting for the target's own latency.
func TestScriptRequestHonorsScriptDeadline(t *testing.T) {
	blocked := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-blocked:
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	}))
	defer srv.Close()
	defer close(blocked)

	src := testScript("slowreq", true, 200*time.Millisecond, `
		function Export(){
			var r = __request("`+srv.URL+`/slow", "GET", {}, "", 0);
			if (r && r.error) { return { success:false, text: r.error }; }
			return { success:true, text:"completed" };
		}`)
	engine := NewWithScripts(Config{}, []ScriptSource{src})
	start := time.Now()
	m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), "script.slowreq")
	elapsed := time.Since(start)
	if elapsed > 3*time.Second {
		t.Fatalf("blocked request outlived the script deadline: %s", elapsed)
	}
	if m.Status != model.StatusTimeout || m.FailureOwner != model.OwnerScript {
		t.Fatalf("blocked script = %+v", m)
	}
	t.Logf("observed: blocked __request ended after %s with status=%s owner=%s", elapsed.Round(time.Millisecond), m.Status, m.FailureOwner)
}

// TestDuplicateSelectionCollapsed is the P2 regression for repeated selection:
// a duplicated item runs once, so its samples are not doubled by a shared
// record.
func TestDuplicateSelectionCollapsed(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
	}))
	defer srv.Close()
	engine := New(Config{Targets: []Target{{Purpose: PurposeLatency, URL: srv.URL}}, LatencySamples: 2}, nil)

	sel := selectionOf(ItemHTTP)
	sel.Selected = []string{ItemHTTP, ItemHTTP, ItemHTTP}
	got := engine.RunNode(context.Background(), socksPath(t, newTestSocks5(t), false), Batch{Selection: sel})
	if len(got) != 1 {
		t.Fatalf("duplicate selection produced %d measurements", len(got))
	}
	if got[0].Stats == nil || got[0].Stats.Count != 2 {
		t.Fatalf("duplicate selection contaminated samples: %+v", got[0].Stats)
	}
	if hits != 2 {
		t.Fatalf("target hits = %d, want 2 (one run of two samples)", hits)
	}
	t.Logf("observed: triple selection -> %d measurement(s), samples=%d, target hits=%d", len(got), got[0].Stats.Count, hits)

	// BuildSelection also deduplicates a requested list.
	eng2 := New(Config{}, nil)
	built := eng2.BuildSelection([]string{ItemKernel, ItemKernel})
	if len(built.Selected) != 1 {
		t.Fatalf("BuildSelection kept duplicates: %v", built.Selected)
	}
}

// TestUploadDurationCapStopsTransfer is the P2 regression for UploadSeconds: a
// target that never finishes reading must not keep the upload alive past the
// duration cap.
func TestUploadDurationCapStopsTransfer(t *testing.T) {
	// The byte cap is far above what a 1s transfer can send, so only the
	// duration cap can end the transfer.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	engine := New(Config{
		Targets:       []Target{{Purpose: PurposeUpload, URL: srv.URL, SizeBytes: 4 << 30}},
		UploadSeconds: 1,
		SingleTimeout: 2 * time.Second,
	}, nil)
	start := time.Now()
	// A plain dialing path keeps this focused on the cap: the test SOCKS
	// server does not propagate a mid-body abort, which would hang teardown.
	m := runOne(t, engine, &fakePath{}, ItemUpload)
	elapsed := time.Since(start)
	if elapsed > 4*time.Second {
		t.Fatalf("upload ran %s with a 1s cap", elapsed)
	}
	if m.Status != model.StatusSuccess {
		t.Fatalf("upload status = %s (%s)", m.Status, m.Message)
	}
	if !strings.Contains(m.Message, "cap") {
		t.Fatalf("upload message does not record the cap: %s", m.Message)
	}
	t.Logf("observed: 1s upload cap ended transfer after %s; %s", elapsed.Round(time.Millisecond), m.Message)
}

// TestFetchDirectIgnoresProxyEnv is the P2 regression for the direct reference:
// the backend-side fetch must not follow HTTP_PROXY.
func TestFetchDirectIgnoresProxyEnv(t *testing.T) {
	var proxied int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied++
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer proxy.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("http_proxy", proxy.URL)

	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("direct body"))
	}))
	defer target.Close()

	prober := &serviceProbe{}
	res, err := prober.FetchDirect(context.Background(), target.URL, 2*time.Second)
	if err != nil {
		t.Fatalf("direct fetch: %v", err)
	}
	if res.StatusCode != http.StatusOK || res.Body != "direct body" {
		t.Fatalf("direct fetch went through the proxy: %+v", res)
	}
	if proxied != 0 {
		t.Fatalf("direct fetch used HTTP_PROXY (%d hits)", proxied)
	}
}

// TestUploadMeteredReaderCaps proves the reader itself reports the cap, so a
// transport that keeps reading stops instead of streaming the whole body.
func TestUploadMeteredReaderCaps(t *testing.T) {
	clock := newFakeClock()
	meter := newSpeedMeter(clock, model.DirectionUpload, 1<<30, 1)
	reader := &meteredReader{meter: meter, reader: &bodyGenerator{remaining: 8 << 20, seed: uploadPattern}}
	buf := make([]byte, 32<<10)
	var reads int
	var lastErr error
	for {
		n, err := reader.Read(buf)
		reads++
		if err != nil {
			lastErr = err
			break
		}
		clock.advance(200 * time.Millisecond)
		if reads > 1000 {
			t.Fatal("metered reader never capped")
		}
		_ = n
	}
	if !errors.Is(lastErr, errTransferCapped) {
		t.Fatalf("reader ended with %v, want the cap error", lastErr)
	}
	t.Logf("observed: upload reader capped after %d reads and %d bytes", reads, meter.total)
}

// TestNodeUnavailableErrorPreservesCause checks the node marker does not
// flatten the adapter cause.
func TestNodeUnavailableErrorPreservesCause(t *testing.T) {
	cause := &nodes.Error{Kind: nodes.ErrorDial, Message: "dial failed"}
	err := nodeUnavailable(cause)
	if !errors.Is(err, ErrNodeUnavailable) {
		t.Fatal("marker lost")
	}
	var ne *nodes.Error
	if !errors.As(err, &ne) || ne.Kind != nodes.ErrorDial {
		t.Fatalf("cause lost: %v", err)
	}
	if !strings.Contains(err.Error(), "node unavailable") || !strings.Contains(err.Error(), "dial failed") {
		t.Fatalf("message = %q", err.Error())
	}
}

// TestDNSNodeUnreachableWithUDPUnsupportedOwnedByNode is the regression for DNS
// attribution: when the UDP attempt fails only because the adapter cannot
// carry UDP and the TCP fallback cannot dial the node, the node error must win
// and the item is owner=node, not the target that was never reached.
func TestDNSNodeUnreachableWithUDPUnsupportedOwnedByNode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	engine := New(Config{Targets: []Target{{
		Purpose: PurposeDNS,
		URL:     "http://dns.example.test/dns",
		Match:   "region=JP:203.0.113.1",
	}}}, nil)
	path := &fakePath{
		udpErr: nodes.ErrUDPUnsupported,
		tcpErr: nodeUnavailable(errors.New("proxy connect refused")),
	}
	m := runOne(t, engine, path, ItemDNSRegion)
	if m.Status != model.StatusFailed || m.FailureOwner != model.OwnerNode {
		t.Fatalf("dns node failure = %+v (want failed/owner=node)", m)
	}
	if !strings.Contains(m.Message, "node") {
		t.Fatalf("dns failure message loses the node cause: %s", m.Message)
	}
	t.Logf("observed: udp unsupported + dead tcp fallback -> owner=%s status=%s msg=%s", m.FailureOwner, m.Status, m.Message)

	// The same masking through the real node path: a node that cannot carry UDP
	// and whose SOCKS endpoint is down. The UDP attempt reports only the
	// capability limit; the TCP fallback dial failure must supply the node
	// error.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	deadPort := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	node, err := nodes.NewKernel().Build(map[string]any{
		"name": "dns-dead", "type": "socks5", "server": "127.0.0.1", "port": deadPort,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	got := engine.RunNode(context.Background(), NewNodePath(node), Batch{Selection: selectionOf(ItemDNSRegion)})
	if len(got) != 1 {
		t.Fatalf("dns measurements = %d", len(got))
	}
	if got[0].Status != model.StatusFailed || got[0].FailureOwner != model.OwnerNode {
		t.Fatalf("real dead node dns = %+v (want failed/owner=node)", got[0])
	}
	t.Logf("observed: real node without UDP + dead endpoint -> owner=%s status=%s msg=%s",
		got[0].FailureOwner, got[0].Status, got[0].Message)
}

// TestPacketLossSourceLabelMatchesSelectedItem is the regression for the RTT
// loss source label: it must name the item that actually contributed samples,
// not a fixed position in the item list. Selecting only HTTP latency must not
// report source=latency.tcp.
func TestPacketLossSourceLabelMatchesSelectedItem(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()
	runLoss := func(ids ...string) model.Measurement {
		engine := New(Config{
			Targets:        []Target{{Purpose: PurposeLatency, URL: srv.URL + "/latency"}},
			LatencySamples: 2,
			SingleTimeout:  2 * time.Second,
		}, nil)
		got := engine.RunNode(context.Background(), socksPath(t, newTestSocks5(t), false), Batch{Selection: selectionOf(ids...)})
		for _, m := range got {
			if m.ItemID == ItemPacketLoss {
				return m
			}
		}
		t.Fatalf("no packet loss measurement for %v", ids)
		return model.Measurement{}
	}

	for _, tc := range []struct {
		name string
		ids  []string
		want string
	}{
		{"http only", []string{ItemHTTP, ItemPacketLoss}, "source=" + ItemHTTP},
		{"tcp only", []string{ItemTCPPing, ItemPacketLoss}, "source=" + ItemTCPPing},
		{"both", []string{ItemTCPPing, ItemHTTP, ItemPacketLoss}, "source=" + ItemTCPPing + "+" + ItemHTTP},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := runLoss(tc.ids...)
			if m.Status != model.StatusSuccess || !m.HasValue || m.Value != 0 {
				t.Fatalf("loss = %+v", m)
			}
			if m.Message != tc.want {
				t.Fatalf("loss source = %q, want %q", m.Message, tc.want)
			}
			t.Logf("observed: %v -> %s", tc.ids, m.Message)
		})
	}
}
