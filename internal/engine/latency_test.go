package engine

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"strings"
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
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			_ = c.Close()
		}
	}()
	var n atomic.Int32
	path := &fakePath{conns: func(network, address string) (net.Conn, error) {
		if n.Add(1) == 2 {
			time.Sleep(time.Second)
		}
		return net.Dial(network, ln.Addr().String())
	}}
	engine := New(Config{
		Targets:        []Target{{Purpose: PurposeLatency, URL: "http://" + ln.Addr().String() + "/"}},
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
