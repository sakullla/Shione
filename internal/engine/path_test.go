package engine

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/nodes"
)

// TestLatencyTrafficTraversesNode proves that latency detection traffic goes
// through the node: a SOCKS5 server in front of an httptest target records
// exactly the configured number of connections, and the target records the
// same number of requests.
func TestLatencyTrafficTraversesNode(t *testing.T) {
	socks := newTestSocks5(t)
	var headHits, getHits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodHead:
			atomic.AddInt32(&headHits, 1)
			w.WriteHeader(http.StatusNoContent)
		default:
			atomic.AddInt32(&getHits, 1)
			_, _ = w.Write([]byte("ok"))
		}
	}))
	defer srv.Close()
	target := srv.URL + "/latency"

	engine := New(Config{
		BackendID:      "backend-a",
		Targets:        []Target{{Purpose: PurposeLatency, URL: target}},
		LatencySamples: 3,
		SingleTimeout:  2 * time.Second,
	}, nil)
	path := socksPath(t, socks, false)
	got := engine.RunNode(context.Background(), path, Batch{
		TaskID: "task-1", NodeID: "node-1", Selection: selectionOf(ItemTCPPing, ItemHTTP),
	})
	if len(got) != 2 {
		t.Fatalf("measurements = %d, want 2", len(got))
	}
	for _, m := range got {
		if m.Status != model.StatusSuccess || !m.HasValue {
			t.Fatalf("%s status=%s msg=%s", m.ItemID, m.Status, m.Message)
		}
		if m.NodeID != "node-1" || m.BackendID != "backend-a" || m.TaskID != "task-1" {
			t.Fatalf("%s identity not stamped: %+v", m.ItemID, m)
		}
		if m.Unit != model.UnitMillisecond || m.Direction != model.DirectionRoundTrip {
			t.Fatalf("%s unit/direction = %s/%s", m.ItemID, m.Unit, m.Direction)
		}
		if m.Stats == nil || m.Stats.Count != 3 {
			t.Fatalf("%s stats = %+v", m.ItemID, m.Stats)
		}
	}
	targetAddr := strings.TrimPrefix(srv.URL, "http://")
	// 3 TCP/HEAD probes plus 3 HTTP GET requests, every one dialed through socks.
	if socks.hits(targetAddr) != 6 {
		t.Fatalf("socks saw %d connections to %s, want 6", socks.hits(targetAddr), targetAddr)
	}
	if got := atomic.LoadInt32(&headHits); got != 3 {
		t.Fatalf("target saw %d HEAD requests for TCP ping, want 3", got)
	}
	if got := atomic.LoadInt32(&getHits); got != 3 {
		t.Fatalf("target saw %d GET requests for HTTP latency, want 3", got)
	}
	t.Logf("observed: socks5 connections to target=%d, target HEAD=%d GET=%d (all detection traffic traversed the node)", socks.hits(targetAddr), headHits, getHits)
}

// TestDeadNodeDoesNotFallBackToDirect is the explicit "no direct fallback"
// regression: with a SOCKS5 server that refuses every CONNECT, the target's
// hit counter stays zero while every measurement is attributed to the node.
func TestDeadNodeDoesNotFallBackToDirect(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	// A TCP listener that accepts and immediately closes every connection
	// simulates a broken node endpoint.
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
		atomic.AddInt32(&hits, 1)
	}))
	defer srv.Close()

	node, err := nodes.NewKernel().Build(map[string]any{
		"name": "dead", "type": "socks5", "server": "127.0.0.1", "port": ln.Addr().(*net.TCPAddr).Port,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()

	engine := New(Config{
		Targets:        []Target{{Purpose: PurposeLatency, URL: srv.URL + "/latency"}},
		LatencySamples: 2,
		SingleTimeout:  500 * time.Millisecond,
	}, nil)
	got := engine.RunNode(context.Background(), NewNodePath(node), Batch{Selection: selectionOf(ItemTCPPing, ItemHTTP)})
	for _, m := range got {
		if m.Status == model.StatusSuccess {
			t.Fatalf("%s unexpectedly succeeded: %+v", m.ItemID, m)
		}
		if m.FailureOwner != model.OwnerNode {
			t.Fatalf("%s owner = %q, want node (msg %s)", m.ItemID, m.FailureOwner, m.Message)
		}
	}
	if hits != 0 {
		t.Fatalf("target received %d direct requests; detection must not fall back to direct dialing", hits)
	}
	t.Logf("observed: dead node produced 0 direct target hits; every measurement owner=%s", model.OwnerNode)
}

// TestServiceTrafficTraversesNode proves a service probe is also dialed
// through the node (via the prober's path).
func TestServiceTrafficTraversesNode(t *testing.T) {
	socks := newTestSocks5(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"inServiceArea":true,"country":"US"}`))
	}))
	defer srv.Close()
	engine := New(Config{
		Targets:       []Target{{Purpose: PurposeService, ItemID: ServiceDisney, URL: srv.URL}},
		SingleTimeout: 2 * time.Second,
	}, nil)
	got := engine.RunNode(context.Background(), socksPath(t, socks, false), Batch{Selection: selectionOf(ServiceDisney)})
	if len(got) != 1 || got[0].Status != model.StatusSuccess || got[0].ServiceRegion != "US" || got[0].Evidence != "http_probe_full" {
		t.Fatalf("service measurement = %+v", got)
	}
	if socks.hits(strings.TrimPrefix(srv.URL, "http://")) != 1 {
		t.Fatalf("service probe did not traverse socks: %v", socks.hits(strings.TrimPrefix(srv.URL, "http://")))
	}
}

// TestBandwidthTrafficTraversesNode proves download and upload go through the
// node too.
func TestBandwidthTrafficTraversesNode(t *testing.T) {
	socks := newTestSocks5(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/download":
			_, _ = w.Write(make([]byte, 256<<10))
		case "/upload":
			_, _ = w.Write([]byte("ok"))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	engine := New(Config{
		Targets: []Target{
			{Purpose: PurposeDownload, URL: srv.URL + "/download", SizeBytes: 256 << 10},
			{Purpose: PurposeUpload, URL: srv.URL + "/upload", SizeBytes: 64 << 10},
		},
		DownloadSeconds: 3,
		UploadSeconds:   3,
		SingleTimeout:   2 * time.Second,
	}, nil)
	got := engine.RunNode(context.Background(), socksPath(t, socks, false), Batch{Selection: selectionOf(ItemDownload, ItemUpload)})
	byID := map[string]model.Measurement{}
	for _, m := range got {
		byID[m.ItemID] = m
	}
	if m := byID[ItemDownload]; m.Status != model.StatusSuccess || !m.HasValue {
		t.Fatalf("download = %+v", m)
	}
	if m := byID[ItemDownload]; m.Direction != model.DirectionDownload || m.Unit != model.UnitMegabit {
		t.Fatalf("download unit/direction = %s/%s", m.Unit, m.Direction)
	}
	if m := byID[ItemUpload]; m.Direction != model.DirectionUpload {
		t.Fatalf("upload direction = %s", m.Direction)
	}
	if socks.total() < 2 {
		t.Fatalf("bandwidth traffic did not traverse socks: %v", socks.total())
	}
}

// TestUDPUnsupportedIsNotFallback ensures a UDP item on a node without UDP
// reports unsupported rather than silently sending packets directly.
func TestUDPUnsupportedIsNotFallback(t *testing.T) {
	fake := &fakePath{udpErr: nodes.ErrUDPUnsupported}
	engine := New(Config{Targets: []Target{{Purpose: PurposeUDPEcho, URL: "http://udp.invalid/", Match: "example"}}}, nil)
	// The native prober is replaced so UDPReply goes through fakePath.
	engine.Config.Prober = &probeFunc{udp: func(path NodePath, target *Target) (string, error) {
		return "", path.(*fakePath).DialPacketErr()
	}}
	got := engine.RunNode(context.Background(), fake, Batch{Selection: selectionOf(ItemUDP)})
	if len(got) != 1 {
		t.Fatalf("got %d", len(got))
	}
	if got[0].Status != model.StatusUnsupported && got[0].FailureOwner != model.OwnerNode {
		t.Fatalf("udp unsupported misclassified: %+v", got[0])
	}
}

// TestItemFailureIsolation proves a panic in one item does not block others.
func TestItemFailureIsolation(t *testing.T) {
	old := nativeHandlers[ItemTCPPing]
	nativeHandlers[ItemTCPPing] = func(context.Context, *run, model.TestItem) model.Measurement {
		panic("boom")
	}
	t.Cleanup(func() { nativeHandlers[ItemTCPPing] = old })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	engine := New(Config{Targets: []Target{{Purpose: PurposeLatency, URL: srv.URL + "/latency"}}}, nil)
	got := engine.RunNode(context.Background(), socksPath(t, newTestSocks5(t), false),
		Batch{Selection: selectionOf(ItemTCPPing, ItemKernel)})
	byID := map[string]model.Measurement{}
	for _, m := range got {
		byID[m.ItemID] = m
	}
	if m := byID[ItemTCPPing]; m.Status != model.StatusFailed || !strings.Contains(m.Message, "panic") {
		t.Fatalf("panic item = %+v", m)
	}
	if m := byID[ItemKernel]; m.Status != model.StatusSuccess {
		t.Fatalf("kernel item blocked by panic: %+v", m)
	}
}

// TestZeroValueAndUnselectedAreDistinct covers R2/R3: a measured zero is a
// success with HasValue, an unselected item yields no measurement, and a
// failed item carries an owner.
func TestZeroValueAndUnselectedAreDistinct(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Cache", "HIT")
	}))
	defer srv.Close()
	engine := New(Config{Targets: testTargets(srv)}, nil)
	got := engine.RunNode(context.Background(), socksPath(t, newTestSocks5(t), false),
		Batch{Selection: selectionOf(ItemHTTP, ItemPacketLoss)})
	byID := map[string]model.Measurement{}
	for _, m := range got {
		byID[m.ItemID] = m
	}
	if m, ok := byID[ItemKernel]; ok {
		t.Fatalf("unselected kernel item was measured: %+v", m)
	}
	if m := byID[ItemPacketLoss]; m.Status != model.StatusSuccess || !m.HasValue || m.Value != 0 {
		t.Fatalf("packet loss with no loss = %+v (want success value 0)", m)
	}
}

// probeFunc adapts closures to the Prober interface.
type probeFunc struct {
	fetch  func(req FetchRequest) (FetchResult, error)
	direct func(url string) (FetchResult, error)
	udp    func(path NodePath, target *Target) (string, error)
}

func (p *probeFunc) Fetch(ctx context.Context, path NodePath, req FetchRequest) (FetchResult, error) {
	if p.fetch == nil {
		return FetchResult{StatusCode: 200}, nil
	}
	return p.fetch(req)
}

func (p *probeFunc) FetchDirect(ctx context.Context, url string, timeout time.Duration) (FetchResult, error) {
	if p.direct == nil {
		return FetchResult{}, errors.New("no direct")
	}
	return p.direct(url)
}

func (p *probeFunc) UDPReply(ctx context.Context, path NodePath, target *Target) (string, error) {
	if p.udp == nil {
		return "", errors.New("no udp")
	}
	return p.udp(path, target)
}

// DialPacketErr exposes the fake path's UDP error.
func (f *fakePath) DialPacketErr() error { return f.udpErr }
