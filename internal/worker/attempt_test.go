package worker

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

func transferSelection(ids ...string) model.ItemSelection {
	all := engine.New(engine.Config{Targets: []engine.Target{
		{Purpose: engine.PurposeDownload, URL: "http://localhost/down"},
		{Purpose: engine.PurposeUpload, URL: "http://localhost/up"},
	}}, nil)
	return all.BuildSelection(ids)
}

func TestAttemptReplayByteCapsAndRestart(t *testing.T) {
	var requests atomic.Int32
	var uploaded atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method == "POST" {
			n, _ := io.Copy(io.Discard, r.Body)
			uploaded.Add(n)
		} else {
			_, _ = w.Write(make([]byte, 65536))
		}
	}))
	defer target.Close()
	opts := LocalOptions{BackendID: "b", Paths: &testPathFactory{}, StateDir: t.TempDir(), MaxConcurrentNodes: 2, Targets: []engine.Target{
		{Purpose: engine.PurposeDownload, URL: target.URL, SizeBytes: 50001},
		{Purpose: engine.PurposeUpload, URL: target.URL, SizeBytes: 19003},
	}}
	exec := NewLocalExecutor(opts)
	ctx := context.Background()
	caps, err := exec.Capabilities(ctx)
	if err != nil || !caps.Durable || !caps.Metered || !caps.Cancellation {
		t.Fatalf("capabilities %+v, %v", caps, err)
	}
	req := ExecRequest{TaskID: "t", BackendID: "b", Attempt: 1, Selection: transferSelection(engine.ItemDownload, engine.ItemUpload),
		Nodes: []model.ProxyNode{{InstanceID: "n1"}, {InstanceID: "n2"}}, PerNodeLimit: &model.PayloadBytes{DownloadBytes: 107, UploadBytes: 113}}
	var group sync.WaitGroup
	for i := 0; i < 4; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			r, err := exec.Run(ctx, req)
			if err != nil || r.Usage.DownloadBytes != 214 || r.Usage.UploadBytes != 226 {
				t.Errorf("replay usage=%+v failure=%+v err=%v", r.Usage, r.Failure, err)
			}
		}()
	}
	group.Wait()
	if n := requests.Load(); n != 4 || uploaded.Load() != 226 {
		t.Fatalf("requests=%d, target upload=%d", n, uploaded.Load())
	}
	if err = exec.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := NewLocalExecutor(opts)
	defer reopened.Close()
	again, err := reopened.Run(ctx, req)
	if err != nil || len(again.Measurements) != 4 || again.Usage.DownloadBytes != 214 || requests.Load() != 4 {
		t.Fatalf("reopened %+v, %v, requests=%d", again, err, requests.Load())
	}
	for _, m := range again.Measurements {
		if m.PayloadBytes != 107 && m.PayloadBytes != 113 {
			t.Fatalf("missing payload count: %+v", m)
		}
	}
}

func TestDurableAdmissionSurvivesClientLossAndCancelKeepsBytes(t *testing.T) {
	first := make(chan struct{})
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(make([]byte, 271))
		w.(http.Flusher).Flush()
		close(first)
		<-r.Context().Done()
	}))
	defer target.Close()
	opts := LocalOptions{BackendID: "b", Paths: &testPathFactory{}, StateDir: t.TempDir(),
		Targets: []engine.Target{{Purpose: engine.PurposeDownload, URL: target.URL}}}
	exec := NewLocalExecutor(opts)
	defer exec.Close()
	// A second handle observes the persisted live receipt and can request a stop.
	observer := NewLocalExecutor(opts)
	defer observer.Close()
	ctx := context.Background()
	req := ExecRequest{TaskID: "t", BackendID: "b", Attempt: 1, Nodes: []model.ProxyNode{{InstanceID: "n"}}, Selection: transferSelection(engine.ItemDownload)}
	client, disconnect := context.WithCancel(ctx)
	if _, err := exec.Start(client, req); err != nil {
		t.Fatal(err)
	}
	disconnect()
	select {
	case <-first:
	case <-time.After(3 * time.Second):
		t.Fatal("request not executed")
	}
	var status ExecStatus
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var err error
		status, err = observer.Status(ctx, "t", "b", 1)
		if err != nil {
			t.Fatal(err)
		}
		if status.State == ExecRunning && status.Result != nil && status.Result.Usage.DownloadBytes == 271 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if status.State != ExecRunning || status.Result == nil || status.Result.Usage.DownloadBytes != 271 {
		t.Fatalf("persisted running status %+v", status)
	}
	seq := status.Result.Sequence
	if _, err := observer.Cancel(ctx, "t", "b", 1); err != nil {
		t.Fatal(err)
	}
	result, err := exec.Run(ctx, req)
	if err != nil || result.Failure == nil || result.Failure.Code != "execution_canceled" || result.Usage.DownloadBytes != 271 || result.Sequence <= seq {
		t.Fatalf("cancellation receipt %+v, %v", result, err)
	}
	if len(result.Measurements) != 1 || result.Measurements[0].PayloadBytes != 271 || result.Measurements[0].Status == model.StatusSuccess {
		t.Fatalf("interrupted measurement %+v", result.Measurements)
	}
	observed, err := observer.Status(ctx, "t", "b", 1)
	if err != nil || observed.State != ExecCanceled || observed.Result.Usage != result.Usage {
		t.Fatalf("terminal status %+v %v", observed, err)
	}
}

func TestInterruptedClaimNeverStartsAnotherExecution(t *testing.T) {
	exec := NewLocalExecutor(LocalOptions{StateDir: t.TempDir(), BackendID: "b"})
	defer exec.Close()
	id := attemptID{"t", "b", 1}
	state := initialAttempt(id, ExecRunning)
	state.Result.Sequence = 3
	state.Result.Usage.UploadBytes = 108
	ctx := context.Background()
	if ok, err := exec.journal.claim(ctx, id, state); err != nil || !ok {
		t.Fatalf("claim %t %v", ok, err)
	}
	// A process died after admission and checkpointing, before final receipt.
	if _, err := exec.journal.db.Exec("UPDATE attempts SET heartbeat=0"); err != nil {
		t.Fatal(err)
	}
	got, err := exec.Start(ctx, ExecRequest{TaskID: "t", BackendID: "b", Attempt: 1})
	if err != nil || got.State != ExecInterrupted || got.Result.Usage.UploadBytes != 108 {
		t.Fatalf("interrupted status %+v %v", got, err)
	}
	tombstone, err := exec.Cancel(ctx, "other", "b", 1)
	if err != nil || tombstone.State != ExecCanceled {
		t.Fatalf("cancel-first %+v %v", tombstone, err)
	}
	late, err := exec.Start(ctx, ExecRequest{TaskID: "other", BackendID: "b", Attempt: 1})
	if err != nil || late.State != ExecCanceled || late.Result.Usage != (model.PayloadBytes{}) {
		t.Fatalf("late start %+v %v", late, err)
	}
}

type brokenBody struct{ bytes int }

func (b *brokenBody) Read(p []byte) (int, error) {
	n := min(len(p), b.bytes)
	b.bytes -= n
	return n, errors.New("broken transfer")
}
func (*brokenBody) Close() error { return nil }

type failedTransferPath struct{ directPath }
type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func (failedTransferPath) HTTPClient(time.Duration) *http.Client {
	return &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.Method == "POST" {
			_, _ = io.CopyN(io.Discard, r.Body, 17)
			r.Body.Close()
			return nil, errors.New("broken transfer")
		}
		return &http.Response{StatusCode: 200, Body: &brokenBody{bytes: 23}, Header: make(http.Header)}, nil
	})}
}

type failedTransferFactory struct{}

func (failedTransferFactory) Build(model.ProxyNode) (engine.NodePath, func() error, error) {
	return failedTransferPath{}, nil, nil
}

func TestPartialReadFailuresKeepStructuredBytes(t *testing.T) {
	opts := LocalOptions{BackendID: "b", Paths: failedTransferFactory{}, Targets: []engine.Target{
		{Purpose: engine.PurposeDownload, URL: "http://test.invalid"},
		{Purpose: engine.PurposeUpload, URL: "http://test.invalid"},
	}}
	exec := NewLocalExecutor(opts)
	defer exec.Close()
	r, err := exec.Run(context.Background(), ExecRequest{TaskID: "t", Attempt: 1, Selection: transferSelection(engine.ItemDownload, engine.ItemUpload), Nodes: []model.ProxyNode{{InstanceID: "n"}}})
	if err != nil || r.Usage.DownloadBytes != 23 || r.Usage.UploadBytes != 17 || len(r.Measurements) != 2 {
		t.Fatalf("failed measurement receipt %+v %v", r, err)
	}
	for _, m := range r.Measurements {
		if m.Status != model.StatusFailed || m.PayloadBytes == 0 {
			t.Fatalf("partial failure %+v", m)
		}
	}
}

type observedBody struct {
	io.ReadCloser
	read *int64
}

func (b observedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	*b.read += int64(n)
	return n, err
}

type redirectPath struct {
	directPath
	target *httptest.Server
	read   *int64
}

func (p redirectPath) HTTPClient(time.Duration) *http.Client {
	transport := p.target.Client().Transport
	return &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		resp, err := transport.RoundTrip(r)
		if err == nil {
			resp.Body = observedBody{resp.Body, p.read}
		}
		return resp, err
	})}
}

type redirectFactory struct{ path redirectPath }

func (f redirectFactory) Build(model.ProxyNode) (engine.NodePath, func() error, error) {
	return f.path, nil, nil
}

func TestRedirectDownloadUsesOnePayloadBudget(t *testing.T) {
	var finalHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			w.Header().Set("Location", "/file")
			w.WriteHeader(302)
			_, _ = w.Write(make([]byte, 512))
			return
		}
		finalHits.Add(1)
		_, _ = w.Write(make([]byte, 128))
	}))
	defer srv.Close()
	for _, limit := range []int64{1, 530} {
		var read int64
		before := finalHits.Load()
		exec := NewLocalExecutor(LocalOptions{BackendID: "b", Paths: redirectFactory{redirectPath{target: srv, read: &read}},
			Targets: []engine.Target{{Purpose: engine.PurposeDownload, URL: srv.URL + "/redirect"}}})
		result, err := exec.Run(context.Background(), ExecRequest{TaskID: "redirect", Attempt: 1, Nodes: []model.ProxyNode{{InstanceID: "n"}},
			Selection: transferSelection(engine.ItemDownload), PerNodeLimit: &model.PayloadBytes{DownloadBytes: limit}})
		exec.Close()
		if err != nil || len(result.Measurements) != 1 || read != limit || result.Usage.DownloadBytes != read || result.Measurements[0].PayloadBytes != read {
			t.Fatalf("limit=%d actual body bytes=%d result=%+v err=%v", limit, read, result, err)
		}
		m := result.Measurements[0]
		if limit < 512 && (finalHits.Load() != before || m.Status != model.StatusFailed) {
			t.Fatalf("followed exhausted redirect: %+v", m)
		}
		if limit > 512 && (finalHits.Load() != before+1 || m.Status != model.StatusSuccess) {
			t.Fatalf("final file unavailable: %+v", m)
		}
	}
}

func TestExecutionDeadlineAndExplicitStop(t *testing.T) {
	for _, mode := range []string{"request_deadline", "caller_deadline", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			started := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("sample"))
				w.(http.Flusher).Flush()
				close(started)
				<-r.Context().Done()
			}))
			defer srv.Close()
			exec := NewLocalExecutor(LocalOptions{BackendID: "b", StateDir: t.TempDir(), Paths: &testPathFactory{},
				Targets: []engine.Target{{Purpose: engine.PurposeDownload, URL: srv.URL}}})
			defer exec.Close()
			ctx := context.Background()
			req := ExecRequest{TaskID: "stop", Attempt: 1, Nodes: []model.ProxyNode{{InstanceID: "n"}}, Selection: transferSelection(engine.ItemDownload)}
			deadline := time.Now().Add(400 * time.Millisecond)
			if mode == "request_deadline" {
				req.Deadline = deadline
			}
			if mode == "caller_deadline" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithDeadline(ctx, deadline)
				defer cancel()
			}
			finished := make(chan error, 1)
			go func() { _, err := exec.Run(ctx, req); finished <- err }()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("transfer never started")
			}
			if mode == "cancel" {
				end := time.Now().Add(time.Second)
				for {
					s, err := exec.Status(ctx, "stop", "b", 1)
					if err != nil {
						t.Fatal(err)
					}
					if s.Result != nil && s.Result.Usage.DownloadBytes == 6 {
						break
					}
					if time.Now().After(end) {
						t.Fatal("missing partial transfer")
					}
					time.Sleep(time.Millisecond)
				}
				if _, err := exec.Cancel(ctx, "stop", "b", 1); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case err := <-finished:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("transfer never stopped")
			}
			status, err := exec.Status(context.Background(), "stop", "b", 1)
			wantState, wantCode := ExecFailed, "execution_timeout"
			if mode == "cancel" {
				wantState, wantCode = ExecCanceled, "execution_canceled"
			}
			if err != nil || status.State != wantState || status.Failure == nil || status.Failure.Code != wantCode || status.Result.Usage.DownloadBytes != 6 {
				t.Fatalf("status=%+v failure=%+v err=%v", status, status.Failure, err)
			}
		})
	}
}

func TestCapabilitiesAdvertisesMultiThreadSpeed(t *testing.T) {
	exec := NewLocalExecutor(LocalOptions{BackendID: "local"})
	defer exec.Close()
	caps, err := exec.Capabilities(context.Background())
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}
	if !caps.MultiThreadSpeed || !caps.SubscriptionDNS || !caps.Metered || !caps.Cancellation {
		t.Fatalf("unexpected LocalExecutor capabilities: %+v", caps)
	}
}

func TestParamsThreadsValidationAndEngineConfig(t *testing.T) {
	// Zero defaults to 1; above MaxSpeedThreads clamps to 32 in Normalized/EngineConfig.
	norm := (Params{}).Normalized()
	if norm.DownloadThreads != engine.DefaultDownloadThreads || norm.UploadThreads != engine.DefaultUploadThreads {
		t.Fatalf("default normalized threads = %d/%d", norm.DownloadThreads, norm.UploadThreads)
	}
	clamped := (Params{DownloadThreads: 99, UploadThreads: 64}).Normalized()
	if clamped.DownloadThreads != engine.MaxSpeedThreads || clamped.UploadThreads != engine.MaxSpeedThreads {
		t.Fatalf("clamped threads = %d/%d, want %d", clamped.DownloadThreads, clamped.UploadThreads, engine.MaxSpeedThreads)
	}
	cfg := (Params{DownloadThreads: 4, UploadThreads: 8}).EngineConfig(engine.Config{})
	if cfg.DownloadThreads != 4 || cfg.UploadThreads != 8 {
		t.Fatalf("EngineConfig threads = %d/%d, want 4/8", cfg.DownloadThreads, cfg.UploadThreads)
	}
	if err := (Params{DownloadThreads: 4, UploadThreads: 8}).Validate(); err != nil {
		t.Fatalf("valid threads rejected: %v", err)
	}
	for _, bad := range []Params{
		{DownloadThreads: -1},
		{UploadThreads: -2},
		{DownloadThreads: engine.MaxSpeedThreads + 1},
		{UploadThreads: engine.MaxSpeedThreads + 1},
	} {
		if err := bad.Validate(); err == nil {
			t.Fatalf("expected error for invalid threads %+v", bad)
		}
	}
}
