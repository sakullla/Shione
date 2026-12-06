package worker

import (
	"context"
	"fmt"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

type schedulingPath struct {
	directPath
	slow bool
}

func (p schedulingPath) DialContext(context.Context, string, string) (net.Conn, error) {
	a, b := net.Pipe()
	go func() {
		defer b.Close()
		var buf [512]byte
		_, _ = b.Read(buf[:])
		_, _ = b.Write([]byte("HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n"))
	}()
	return a, nil
}

type schedulingFactory struct{}

type waitingFactory struct {
	started chan string
	resume  chan struct{}
	built   atomic.Int32
}

func (f *waitingFactory) Build(node model.ProxyNode) (engine.NodePath, func() error, error) {
	f.built.Add(1)
	f.started <- node.InstanceID
	<-f.resume
	return schedulingPath{}, nil, nil
}

func TestSchedulerCancellationLeavesQueuedPathsUnopened(t *testing.T) {
	f := &waitingFactory{started: make(chan string, 100), resume: make(chan struct{})}
	e := NewLocalExecutor(LocalOptions{Paths: f})
	req := ExecRequest{MaxConcurrentNodes: 8, Params: Params{Concurrency: 2},
		Nodes: make([]model.ProxyNode, 100), Selection: latencySelection(engine.ItemTCPPing)}
	for i := range req.Nodes {
		req.Nodes[i].InstanceID = fmt.Sprint(i)
	}
	a := &localAttempt{status: initialAttempt(attemptID{}, ExecRunning)}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan ExecResult, 1)
	go func() { done <- e.execute(ctx, req, a) }()
	started := map[string]bool{}
	for range 2 {
		select {
		case id := <-f.started:
			started[id] = true
		case <-time.After(3 * time.Second):
			close(f.resume)
			t.Fatal("workers failed to start")
		}
	}
	cancel()
	close(f.resume)
	result := <-done
	if !started["0"] || !started["1"] || f.built.Load() != 2 ||
		result.Failure == nil || result.Failure.Code != "execution_canceled" || len(result.Measurements) != len(req.Nodes) {
		t.Fatalf("started=%v built=%d failure=%v measurements=%d", started, f.built.Load(), result.Failure, len(result.Measurements))
	}
}

func (schedulingFactory) Build(node model.ProxyNode) (engine.NodePath, func() error, error) {
	return schedulingPath{slow: node.Name == "slow"}, nil, nil
}

type schedulingProbe struct{}

func (schedulingProbe) Fetch(ctx context.Context, path engine.NodePath, req engine.FetchRequest) (engine.FetchResult, error) {
	delay := 2 * time.Millisecond
	if req.URL != "http://latency.test/" {
		delay *= 10
	}
	slow := path.(schedulingPath).slow
	if slow {
		delay *= 4
	}
	select {
	case <-ctx.Done():
		return engine.FetchResult{}, ctx.Err()
	case <-time.After(delay):
	}
	if slow {
		return engine.FetchResult{}, context.DeadlineExceeded
	}
	return engine.FetchResult{StatusCode: 200, Body: `{"ip":"192.0.2.1","dns":{"ip":"192.0.2.2","geo":"United States - Example"}}`}, nil
}

func BenchmarkScheduleNodes(b *testing.B) {
	targets := []engine.Target{
		{Purpose: engine.PurposeLatency, URL: "http://latency.test/"},
		{Purpose: engine.PurposeDNS, URL: "https://dns.test/"},
		{Purpose: engine.PurposeExitEcho, URL: "https://exit.test/"},
	}
	catalog := engine.New(engine.Config{Targets: targets}, nil)
	for _, size := range []int{45, 30000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			ids := []string{engine.ItemTCPPing, engine.ItemHTTP, engine.ItemDNSRegion, engine.ItemExitIP}
			if size == 30000 {
				ids = []string{engine.ItemKernel}
			}
			req := ExecRequest{TaskID: "scale", BackendID: "test", Attempt: 1, MaxConcurrentNodes: 4,
				Selection: catalog.BuildSelection(ids), Nodes: make([]model.ProxyNode, size)}
			for i := range req.Nodes {
				req.Nodes[i].InstanceID = fmt.Sprint(i)
				if i%15 == 0 {
					req.Nodes[i].Name = "slow"
				}
			}
			e := NewLocalExecutor(LocalOptions{Paths: schedulingFactory{}, Prober: schedulingProbe{}})
			b.ReportAllocs()
			for b.Loop() {
				a := &localAttempt{status: initialAttempt(attemptID{}, ExecRunning), targets: targets}
				result := e.execute(b.Context(), req, a)
				if len(result.Measurements) != size*len(ids) || result.Failure != nil {
					b.Fatalf("measurements=%d failure=%v", len(result.Measurements), result.Failure)
				}
				for i, m := range result.Measurements {
					node := req.Nodes[i/len(ids)]
					wantSuccess := size == 30000 || node.Name != "slow" || m.ItemID == engine.ItemTCPPing
					if m.NodeID != node.InstanceID || m.ItemID != ids[i%len(ids)] || (m.Status == model.StatusSuccess) != wantSuccess {
						b.Fatalf("unexpected result %s/%s: %s (%s)", m.NodeID, m.ItemID, m.Status, m.Message)
					}
				}
			}
		})
	}
}
