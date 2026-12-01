package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestDroppedStartResponseReplaysOriginalTransfer(t *testing.T) {
	var requests atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write(make([]byte, 1024))
	}))
	defer target.Close()
	proxy := newTestSocks5(t)
	targets := []engine.Target{{Purpose: engine.PurposeDownload, URL: target.URL, SizeBytes: 153}}
	backend := worker.NewLocalExecutor(worker.LocalOptions{BackendID: "b", StateDir: t.TempDir(), Targets: targets})
	defer backend.Close()
	handler := NewWorkerServer(backend, "secret")
	var drop atomic.Bool
	drop.Store(true)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" && drop.Swap(false) {
			// Run the real handler to durable admission, then discard its reply.
			capture := httptest.NewRecorder()
			handler.ServeHTTP(capture, r)
			if capture.Code != http.StatusAccepted {
				t.Errorf("admission: %d %s", capture.Code, capture.Body.String())
			}
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = conn.Close()
			return
		}
		handler.ServeHTTP(w, r)
	}))
	defer service.Close()
	remote := worker.NewRemoteExecutor(worker.RemoteOptions{Endpoint: service.URL, BackendID: "b", Token: "secret"})
	selection := engine.New(engine.Config{Targets: targets}, nil).BuildSelection([]string{engine.ItemDownload})
	req := worker.ExecRequest{TaskID: "dropped", BackendID: "b", Attempt: 1, Selection: selection,
		Nodes: []model.ProxyNode{{InstanceID: "n", Name: "n", Config: map[string]any{"name": "n", "type": "socks5", "server": "127.0.0.1", "port": proxy.Port()}}}}
	ctx := context.Background()
	if _, err := remote.Start(ctx, req); err == nil {
		t.Fatal("client observed a response to discarded admission")
	}
	if _, err := remote.Start(ctx, req); err != nil {
		t.Fatal(err)
	}
	result, err := remote.Run(ctx, req)
	if err != nil || result.Failure != nil || result.Usage.DownloadBytes != 153 || requests.Load() != 1 {
		t.Fatalf("replay receipt=%+v err=%v transfers=%d", result, err, requests.Load())
	}
}

func TestManagedWorkerHTTPReplayAndCapabilityNegotiation(t *testing.T) {
	ctx := context.Background()
	backend := worker.NewLocalExecutor(worker.LocalOptions{BackendID: "b", StateDir: t.TempDir()})
	defer backend.Close()
	service := httptest.NewServer(NewWorkerServer(backend, "secret"))
	defer service.Close()
	remote := worker.NewRemoteExecutor(worker.RemoteOptions{Endpoint: service.URL, BackendID: "b", Token: "secret"})
	caps, err := remote.Capabilities(ctx)
	if err != nil || !caps.Durable || !caps.Metered || !caps.Cancellation {
		t.Fatalf("capabilities %+v %v", caps, err)
	}
	denied := worker.NewRemoteExecutor(worker.RemoteOptions{Endpoint: service.URL, BackendID: "b"})
	if _, err = denied.Capabilities(ctx); err == nil {
		t.Fatal("unauthenticated capability discovery accepted")
	}
	if _, err = denied.Cancel(ctx, "t", "b", 1); err == nil {
		t.Fatal("unauthenticated cancellation accepted")
	}
	// Stop arrives while a dispatched request is still in flight. Replaying
	// start and calling the legacy run endpoint both yield the same receipt.
	first, err := remote.Cancel(ctx, "t", "b", 1)
	if err != nil || first.State != worker.ExecCanceled {
		t.Fatalf("cancel %+v %v", first, err)
	}
	req := worker.ExecRequest{TaskID: "t", Attempt: 1}
	replayed, err := remote.Start(ctx, req)
	if err != nil || replayed.State != worker.ExecCanceled || replayed.Result.Sequence != first.Result.Sequence {
		t.Fatalf("start %+v %v", replayed, err)
	}
	result, err := remote.Run(ctx, req)
	if err != nil || result.Failure == nil || result.Failure.Code != "execution_canceled" {
		t.Fatalf("legacy run %+v %v", result, err)
	}
	old := httptest.NewServer(http.NotFoundHandler())
	defer old.Close()
	legacy := worker.NewRemoteExecutor(worker.RemoteOptions{Endpoint: old.URL})
	caps, err = legacy.Capabilities(ctx)
	if err != nil || caps != (worker.Capabilities{}) {
		t.Fatalf("old backend advertised guarantees %+v %v", caps, err)
	}
}
