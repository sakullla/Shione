package engine

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

// hangingPath is a NodePath whose TCP dial hangs like a stalled proxy
// handshake. When ignoreCtx is set the dial ignores its context entirely and
// only returns after release is closed, like an adapter that does not honor
// cancellation.
type hangingPath struct {
	ignoreCtx bool
	release   chan struct{}
	dials     atomic.Int32
}

func (h *hangingPath) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	h.dials.Add(1)
	if h.ignoreCtx {
		<-h.release
		return nil, context.Canceled
	}
	<-ctx.Done()
	return nil, nodeUnavailable(ctx.Err())
}

func (h *hangingPath) DialPacket(ctx context.Context, network, address string) (net.Conn, error) {
	return h.DialContext(ctx, network, address)
}

func (h *hangingPath) HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: h.DialContext, DisableKeepAlives: true}, Timeout: timeout}
}

func (h *hangingPath) TLSClient(timeout time.Duration, cfg *tls.Config) *http.Client {
	return h.HTTPClient(timeout)
}

func (h *hangingPath) Describe() string  { return "hanging://" }
func (h *hangingPath) SupportsUDP() bool { return false }

// TestTCPPingDialBoundedBySingleTimeout: a dial that hangs is cut at the
// single timeout per attempt and the item ends as a timeout well within the
// item budget instead of consuming it.
func TestTCPPingDialBoundedBySingleTimeout(t *testing.T) {
	for _, tc := range []struct {
		name      string
		ignoreCtx bool
	}{
		{"honors context", false},
		{"ignores context", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := &hangingPath{ignoreCtx: tc.ignoreCtx, release: make(chan struct{})}
			defer close(path.release)
			engine := New(Config{
				Targets:        []Target{{Purpose: PurposeLatency, URL: "https://latency.example.test/"}},
				SingleTimeout:  150 * time.Millisecond,
				LatencySamples: 3,
				Timeout:        90 * time.Second,
			}, nil)
			start := time.Now()
			m := runOne(t, engine, path, ItemTCPPing)
			elapsed := time.Since(start)
			if elapsed > 3*time.Second {
				t.Fatalf("tcp ping took %s; the single timeout did not bound each dial", elapsed)
			}
			if m.Status != model.StatusTimeout {
				t.Fatalf("status = %s, want timeout (%s)", m.Status, m.Message)
			}
			if !strings.Contains(m.Message, "timed out after 150ms") {
				t.Fatalf("message = %q, want the single timeout named", m.Message)
			}
			if got := path.dials.Load(); got != 3 {
				t.Fatalf("dials = %d, want one per sample (3)", got)
			}
		})
	}
}

// TestTCPPingMixedTimeoutStillMeasures: one hanging dial among working ones
// becomes RTT loss, not an item failure.
func TestTCPPingMixedTimeoutStillMeasures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	var n atomic.Int32
	path := &fakePath{conns: func(network, address string) (net.Conn, error) {
		if n.Add(1) == 2 {
			time.Sleep(time.Second)
		}
		return net.Dial(network, addr)
	}}
	engine := New(Config{
		Targets:        []Target{{Purpose: PurposeLatency, URL: srv.URL + "/"}},
		SingleTimeout:  200 * time.Millisecond,
		LatencySamples: 3,
	}, nil)
	m := runOne(t, engine, path, ItemTCPPing)
	if m.Status != model.StatusSuccess || !m.HasValue {
		t.Fatalf("mixed tcp ping = %+v", m)
	}
	if !strings.Contains(m.Message, "1/3 TCP dials timed out") {
		t.Fatalf("message = %q", m.Message)
	}
}

// delayedWireConn wraps a net.Conn and injects a simulated remote wire
// round-trip delay on the first Read after the client sends data (simulating a
// pooled proxy stream whose DialContext is 0ms locally while actual remote
// traffic still incurs real RTT).
type delayedWireConn struct {
	net.Conn
	delay   time.Duration
	once    sync.Once
	onRead  func()
}

func (c *delayedWireConn) Read(p []byte) (int, error) {
	c.once.Do(func() {
		if c.onRead != nil {
			c.onRead()
		}
		if c.delay > 0 {
			time.Sleep(c.delay)
		}
	})
	return c.Conn.Read(p)
}

// failingWireConn simulates a lazy early-data proxy adapter whose DialContext
// returns (conn, nil) immediately before any proxy header is sent, then fails
// on Write or Read when the remote proxy rejects credentials or drops the link.
type failingWireConn struct {
	net.Conn
	writeErr error
	readErr  error
}

func (c *failingWireConn) Write(p []byte) (int, error) {
	if c.writeErr != nil {
		return 0, c.writeErr
	}
	return len(p), nil
}

func (c *failingWireConn) Read(p []byte) (int, error) {
	if c.readErr != nil {
		return 0, c.readErr
	}
	return 0, io.EOF
}

// TestTCPPingPooledZeroDialMeasuresRealWireRTTAndReportsP50 verifies that
// multiplexed/pooled adapters (e.g. AnyTLS/Hysteria2/TUIC) whose 2nd..Nth
// DialContext returns in 0ms still measure the real wire round-trip and report
// the P50 median rather than being dragged down to near-0ms or skewed by a
// cold-start 1st dial.
func TestTCPPingPooledZeroDialMeasuresRealWireRTTAndReportsP50(t *testing.T) {
	for _, tc := range []struct {
		name   string
		useTLS bool
	}{
		{"https target", true},
		{"http target", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var srv *httptest.Server
			if tc.useTLS {
				srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusNoContent)
				}))
			} else {
				srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusNoContent)
				}))
			}
			defer srv.Close()
			addr := srv.Listener.Addr().String()

			var dialNum atomic.Int32
			path := &fakePath{conns: func(network, address string) (net.Conn, error) {
				if dialNum.Add(1) == 1 {
					// Cold session establishment on first sample only.
					time.Sleep(150 * time.Millisecond)
				}
				conn, err := net.Dial(network, addr)
				if err != nil {
					return nil, err
				}
				return &delayedWireConn{Conn: conn, delay: 80 * time.Millisecond}, nil
			}}

			eng := New(Config{
				Targets:        []Target{{Purpose: PurposeLatency, URL: srv.URL + "/generate_204"}},
				LatencySamples: 5,
				SingleTimeout:  2 * time.Second,
			}, nil)
			m := runOne(t, eng, path, ItemTCPPing)
			if m.Status != model.StatusSuccess || !m.HasValue {
				t.Fatalf("tcp ping = %+v", m)
			}
			// Real wire RTT is >= 80ms; 0ms pooled dials must not deflate it.
			if m.Value < 75 {
				t.Fatalf("median latency = %.2fms, want >= 75ms (real wire RTT)", m.Value)
			}
			// P50 median should resist the 1st sample's 150ms cold-start spike.
			if m.Stats == nil || m.Stats.Count != 5 || len(m.Samples) != 5 {
				t.Fatalf("samples=%d stats=%+v", len(m.Samples), m.Stats)
			}
			if m.Stats.LossPercent != 0 {
				t.Fatalf("loss = %.2f, want 0", m.Stats.LossPercent)
			}
			if m.Stats.Min < 75 || m.Stats.Max < 220 {
				t.Fatalf("stats min/max = %.2f/%.2f, want min>=75 max>=220", m.Stats.Min, m.Stats.Max)
			}
			if !(m.Value < m.Stats.Mean && m.Stats.Mean < m.Stats.Max) {
				t.Fatalf("expected P50 (%.2f) < Mean (%.2f) < Max (%.2f)", m.Value, m.Stats.Mean, m.Stats.Max)
			}
			if m.Stats.StdDev <= 0 {
				t.Fatalf("stddev = %v, want > 0", m.Stats.StdDev)
			}
		})
	}
}

// TestTCPPingReportsP50MedianDeterministic verifies exact P50 median calculation
// (both odd and even verified sample counts) while preserving full Samples and
// Stats (Min/Max/Mean/StdDev/LossPercent).
func TestTCPPingReportsP50MedianDeterministic(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	addr := srv.Listener.Addr().String()

	for _, tc := range []struct {
		name       string
		advancesMs []int
		wantMedian float64
		wantMean   float64
		wantMin    float64
		wantMax    float64
	}{
		{
			name:       "odd samples",
			advancesMs: []int{300, 50, 70},
			wantMedian: 70,
			wantMean:   140,
			wantMin:    50,
			wantMax:    300,
		},
		{
			name:       "even samples",
			advancesMs: []int{300, 50, 70, 90},
			wantMedian: 80,
			wantMean:   127.5,
			wantMin:    50,
			wantMax:    300,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock := newFakeClock()
			var idx atomic.Int32
			path := &fakePath{conns: func(network, address string) (net.Conn, error) {
				i := int(idx.Add(1)) - 1
				conn, err := net.Dial(network, addr)
				if err != nil {
					return nil, err
				}
				return &delayedWireConn{
					Conn: conn,
					onRead: func() {
						clock.advance(time.Duration(tc.advancesMs[i]) * time.Millisecond)
					},
				}, nil
			}}
			eng := New(Config{
				Targets:        []Target{{Purpose: PurposeLatency, URL: srv.URL + "/"}},
				LatencySamples: len(tc.advancesMs),
				SingleTimeout:  2 * time.Second,
				Clock:          clock,
			}, nil)
			m := runOne(t, eng, path, ItemTCPPing)
			if m.Status != model.StatusSuccess || !m.HasValue {
				t.Fatalf("tcp ping = %+v", m)
			}
			if math.Abs(m.Value-tc.wantMedian) > 1e-6 {
				t.Fatalf("P50 value = %v, want %v", m.Value, tc.wantMedian)
			}
			if m.Stats == nil || m.Stats.Count != len(tc.advancesMs) || len(m.Samples) != len(tc.advancesMs) {
				t.Fatalf("stats=%+v samples=%d", m.Stats, len(m.Samples))
			}
			if math.Abs(m.Stats.Mean-tc.wantMean) > 1e-6 || m.Stats.Min != tc.wantMin || m.Stats.Max != tc.wantMax {
				t.Fatalf("stats = %+v, want min=%v max=%v mean=%v", m.Stats, tc.wantMin, tc.wantMax, tc.wantMean)
			}
		})
	}
}

// TestTCPPingLazyEarlyDataFailuresOwnedByNode verifies that lazy early-data
// adapters whose DialContext succeeds locally but whose wire handshake hits
// 0-byte EOF or proxy authentication errors fail as OwnerNode (and RTT packet
// loss attributes the failure to OwnerNode as well).
func TestTCPPingLazyEarlyDataFailuresOwnedByNode(t *testing.T) {
	// Dumb TCP listener that accepts and immediately closes with 0 bytes.
	eofLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer eofLn.Close()
	go func() {
		for {
			c, err := eofLn.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()

	for _, tc := range []struct {
		name   string
		target string
		conns  func(network, address string) (net.Conn, error)
	}{
		{
			name:   "http 0-byte EOF",
			target: "http://" + eofLn.Addr().String() + "/generate_204",
			conns: func(network, address string) (net.Conn, error) {
				return net.Dial(network, eofLn.Addr().String())
			},
		},
		{
			name:   "https 0-byte EOF",
			target: "https://" + eofLn.Addr().String() + "/generate_204",
			conns: func(network, address string) (net.Conn, error) {
				return net.Dial(network, eofLn.Addr().String())
			},
		},
		{
			name:   "https lazy early-data write auth error",
			target: "https://www.gstatic.com/generate_204",
			conns: func(network, address string) (net.Conn, error) {
				a, b := net.Pipe()
				_ = b.Close()
				return &failingWireConn{Conn: a, writeErr: errors.New("shadowsocks auth failed")}, nil
			},
		},
		{
			name:   "http lazy early-data read auth error",
			target: "http://latency.example.test/generate_204",
			conns: func(network, address string) (net.Conn, error) {
				a, b := net.Pipe()
				_ = b.Close()
				return &failingWireConn{Conn: a, readErr: errors.New("trojan password rejected")}, nil
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			eng := New(Config{
				Targets:        []Target{{Purpose: PurposeLatency, URL: tc.target}},
				LatencySamples: 2,
				SingleTimeout:  500 * time.Millisecond,
			}, nil)
			got := eng.RunNode(context.Background(), &fakePath{conns: tc.conns}, Batch{
				TaskID: "t", NodeID: "n", BackendID: "b",
				Selection: selectionOf(ItemTCPPing, ItemPacketLoss),
			})
			byID := map[string]model.Measurement{}
			for _, m := range got {
				byID[m.ItemID] = m
			}
			tcp := byID[ItemTCPPing]
			if tcp.Status != model.StatusFailed || tcp.FailureOwner != model.OwnerNode {
				t.Fatalf("tcp ping = %+v, want failed/OwnerNode", tcp)
			}
			loss := byID[ItemPacketLoss]
			if loss.Status != model.StatusFailed || loss.FailureOwner != model.OwnerNode {
				t.Fatalf("packet loss = %+v, want failed/OwnerNode", loss)
			}
		})
	}
}

// TestTCPPingHandshakeHangBoundedBySingleTimeout verifies that when DialContext
// succeeds immediately but the wire handshake stalls (silent remote/proxy),
// each sample is cut at SingleTimeout and counted as StatusTimeout / RTT loss.
func TestTCPPingHandshakeHangBoundedBySingleTimeout(t *testing.T) {
	silentLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer silentLn.Close()
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			c, err := silentLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				<-stop
			}(c)
		}
	}()

	for _, scheme := range []string{"https", "http"} {
		t.Run(scheme, func(t *testing.T) {
			eng := New(Config{
				Targets:        []Target{{Purpose: PurposeLatency, URL: scheme + "://" + silentLn.Addr().String() + "/"}},
				SingleTimeout:  150 * time.Millisecond,
				LatencySamples: 2,
				Timeout:        30 * time.Second,
			}, nil)
			start := time.Now()
			got := eng.RunNode(context.Background(), &fakePath{}, Batch{
				TaskID: "t", NodeID: "n", BackendID: "b",
				Selection: selectionOf(ItemTCPPing, ItemPacketLoss),
			})
			elapsed := time.Since(start)
			if elapsed > 3*time.Second {
				t.Fatalf("stalled handshake took %s; single timeout did not bound handshake", elapsed)
			}
			byID := map[string]model.Measurement{}
			for _, m := range got {
				byID[m.ItemID] = m
			}
			tcp := byID[ItemTCPPing]
			if tcp.Status != model.StatusTimeout || tcp.FailureOwner != model.OwnerNode {
				t.Fatalf("tcp ping = %+v, want timeout/OwnerNode", tcp)
			}
			if !strings.Contains(tcp.Message, "timed out after 150ms") {
				t.Fatalf("message = %q, want single timeout named", tcp.Message)
			}
			loss := byID[ItemPacketLoss]
			if loss.Status != model.StatusSuccess || !loss.HasValue || loss.Value != 100 {
				t.Fatalf("packet loss = %+v, want 100%% loss", loss)
			}
		})
	}
}

// TestExitEchoFetchBoundedBySingleTimeout: the exit echo request through a
// hanging node ends within the single timeout and is reported as a timeout.
func TestExitEchoFetchBoundedBySingleTimeout(t *testing.T) {
	path := &hangingPath{release: make(chan struct{})}
	defer close(path.release)
	engine := New(Config{
		Targets:       []Target{{Purpose: PurposeExitEcho, URL: "http://echo.example.test/"}},
		SingleTimeout: 150 * time.Millisecond,
	}, nil)
	start := time.Now()
	m := runOne(t, engine, path, ItemExitIP)
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("exit echo took %s", elapsed)
	}
	if m.Status != model.StatusTimeout {
		t.Fatalf("exit echo through hanging node = %+v", m)
	}
}
