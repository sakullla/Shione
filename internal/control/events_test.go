package control

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

type sseFrame struct {
	event string
	data  string
	ping  bool
}

func readSSEFrames(t *testing.T, r io.Reader, stop func(sseFrame) bool) []sseFrame {
	t.Helper()
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var (
		frames []sseFrame
		cur    sseFrame
	)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if cur.event != "" || cur.data != "" {
				frames = append(frames, cur)
				if stop != nil && stop(cur) {
					return frames
				}
				cur = sseFrame{}
			}
			continue
		}
		if strings.HasPrefix(line, ": ping") {
			f := sseFrame{ping: true}
			frames = append(frames, f)
			if stop != nil && stop(f) {
				return frames
			}
			continue
		}
		if strings.HasPrefix(line, "event:") {
			cur.event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		} else if strings.HasPrefix(line, "data:") {
			cur.data = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		}
	}
	return frames
}

func TestTaskEventsSSEStreamAuthIncrementalAndCleanup(t *testing.T) {
	origPing := ssePingInterval
	ssePingInterval = 50 * time.Millisecond
	t.Cleanup(func() { ssePingInterval = origPing })

	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice", "bob")
	env.registerBackend("b1", model.BackendOnline)

	st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}

	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	// Unauthenticated -> 401.
	resp401, err := http.Get(api.URL + "/v1/tasks/" + st.TaskID + "/events")
	if err != nil {
		t.Fatal(err)
	}
	resp401.Body.Close()
	if resp401.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauth SSE status=%d, want 401", resp401.StatusCode)
	}

	// Another user (bob) -> 403.
	req403, _ := http.NewRequest(http.MethodGet, api.URL+"/v1/tasks/"+st.TaskID+"/events", nil)
	req403.Header.Set(UserHeader, "bob")
	resp403, err := http.DefaultClient.Do(req403)
	if err != nil {
		t.Fatal(err)
	}
	resp403.Body.Close()
	if resp403.StatusCode != http.StatusForbidden {
		t.Fatalf("other-user SSE status=%d, want 403", resp403.StatusCode)
	}

	// Authorized SSE stream (explicitly sending Accept-Encoding: gzip to verify SSE is never compressed).
	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(reqCtx, http.MethodGet, api.URL+"/v1/tasks/"+st.TaskID+"/events", nil)
	req.Header.Set(UserHeader, "alice")
	req.Header.Set("Accept-Encoding", "gzip")
	client := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status=%d, want 200", resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type=%q, want text/event-stream", ct)
	}
	if resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("X-Accel-Buffering=%q, want no", resp.Header.Get("X-Accel-Buffering"))
	}
	if resp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("SSE response must not be gzipped: Content-Encoding=%q", resp.Header.Get("Content-Encoding"))
	}

	// Trigger incremental receipt + final receipt in background after ping arrives.
	rec, err := env.ctrl.store.loadTask(st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		time.Sleep(80 * time.Millisecond)
		_, _ = env.ctrl.ApplyReceipt(context.Background(), Receipt{
			TaskID:    st.TaskID,
			BackendID: "b1",
			Attempt:   1,
			Measurements: []model.Measurement{{
				NodeID:    rec.Nodes[0].InstanceID,
				BackendID: "b1",
				ItemID:    engine.ItemTCPPing,
				Status:    model.StatusSuccess,
				Value:     42,
				HasValue:  true,
				Text:      "ExitIP: 1.2.3.4",
				HasText:   true,
			}},
		})
		time.Sleep(30 * time.Millisecond)
		_, _ = env.ctrl.ApplyReceipt(context.Background(), Receipt{
			TaskID:    st.TaskID,
			BackendID: "b1",
			Attempt:   1,
			Final:     true,
			Measurements: []model.Measurement{{
				NodeID:    rec.Nodes[1].InstanceID,
				BackendID: "b1",
				ItemID:    engine.ItemTCPPing,
				Status:    model.StatusSuccess,
				Value:     55,
				HasValue:  true,
			}},
		})
	}()

	frames := readSSEFrames(t, resp.Body, func(f sseFrame) bool { return f.event == EventTypeDone })
	var sawStatus, sawMeasurements, sawDone, sawPing bool
	for _, f := range frames {
		if f.ping {
			sawPing = true
			continue
		}
		switch f.event {
		case EventTypeStatus:
			sawStatus = true
		case EventTypeMeasurements:
			sawMeasurements = true
			if strings.Contains(f.data, "1.2.3.4") {
				t.Fatalf("SSE measurements leaked raw IP: %s", f.data)
			}
			var ev TaskMeasurementsEvent
			if err := json.Unmarshal([]byte(f.data), &ev); err != nil || len(ev.Measurements) == 0 {
				t.Fatalf("invalid measurements event: %s err=%v", f.data, err)
			}
		case EventTypeDone:
			sawDone = true
		}
	}
	if !sawStatus || !sawMeasurements || !sawDone || !sawPing {
		t.Fatalf("SSE missing expected events: status=%v measurements=%v done=%v ping=%v", sawStatus, sawMeasurements, sawDone, sawPing)
	}

	// Verify subscriber was cleaned up with zero leak.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && env.ctrl.events.subscriberCount(st.TaskID) > 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if n := env.ctrl.events.subscriberCount(st.TaskID); n != 0 {
		t.Fatalf("SSE subscriber leaked: count=%d", n)
	}
}

func TestTaskEventHubBackpressureMarksNeedSnapshotWithoutBlocking(t *testing.T) {
	hub := newTaskEventHub()
	sub, unsub := hub.subscribe("t1")
	defer unsub()

	// Publish more than buffer capacity (32) without draining.
	for i := 0; i < taskEventBufferSize+10; i++ {
		hub.publish("t1", TaskEvent{Type: EventTypeStatus})
	}
	if !sub.needSnapshot.Load() {
		t.Fatal("expected needSnapshot=true after buffer overflow")
	}
}

func TestGzipMiddlewareCompressesLargeJSONAndSkipsSmallAndBinary(t *testing.T) {
	largeJSON := `{"data":"` + strings.Repeat("abcdefghij", 200) + `"}`
	mux := http.NewServeMux()
	mux.HandleFunc("GET /large", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(largeJSON))
	})
	mux.HandleFunc("GET /small", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("GET /img", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(make([]byte, 2048))
	})
	h := GzipMiddleware(mux)

	// Large JSON with Accept-Encoding: gzip -> compressed + Vary.
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/large", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	h.ServeHTTP(rec, req)
	if rec.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("large JSON not gzipped: header=%v", rec.Header())
	}
	if !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") {
		t.Fatalf("missing Vary: Accept-Encoding: %v", rec.Header())
	}
	zr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatalf("gzip reader: %v", err)
	}
	plain, err := io.ReadAll(zr)
	_ = zr.Close()
	if err != nil || string(plain) != largeJSON {
		t.Fatalf("gunzipped mismatch: len=%d err=%v", len(plain), err)
	}

	// Small JSON (< 1024B) -> uncompressed.
	recSmall := httptest.NewRecorder()
	reqSmall := httptest.NewRequest(http.MethodGet, "/small", nil)
	reqSmall.Header.Set("Accept-Encoding", "gzip")
	h.ServeHTTP(recSmall, reqSmall)
	if recSmall.Header().Get("Content-Encoding") != "" || recSmall.Body.String() != `{"ok":true}` {
		t.Fatalf("small JSON should not be gzipped: ce=%q body=%q", recSmall.Header().Get("Content-Encoding"), recSmall.Body.String())
	}

	// Image -> never gzipped.
	recImg := httptest.NewRecorder()
	reqImg := httptest.NewRequest(http.MethodGet, "/img", nil)
	reqImg.Header.Set("Accept-Encoding", "gzip")
	h.ServeHTTP(recImg, reqImg)
	if recImg.Header().Get("Content-Encoding") != "" || recImg.Body.Len() != 2048 {
		t.Fatalf("image should not be gzipped: ce=%q len=%d", recImg.Header().Get("Content-Encoding"), recImg.Body.Len())
	}

	// Explicit q=0.0 disables gzip compression.
	recQ0 := httptest.NewRecorder()
	reqQ0 := httptest.NewRequest(http.MethodGet, "/large", nil)
	reqQ0.Header.Set("Accept-Encoding", "gzip;q=0.0")
	h.ServeHTTP(recQ0, reqQ0)
	if recQ0.Header().Get("Content-Encoding") != "" || recQ0.Body.String() != largeJSON {
		t.Fatalf("gzip;q=0.0 must not compress: ce=%q len=%d", recQ0.Header().Get("Content-Encoding"), recQ0.Body.Len())
	}
}

func TestAcceptsGzipQValues(t *testing.T) {
	cases := []struct {
		header string
		want   bool
	}{
		{"", false},
		{"gzip", true},
		{"deflate, gzip", true},
		{"gzip;q=0", false},
		{"gzip;q=0.0", false},
		{"gzip;q=0.000", false},
		{"br;q=1.0, gzip; q=0.0", false},
		{"gzip;q=-0.5", false},
		{"gzip;q=invalid", false},
		{"gzip;q=0.5", true},
		{"br;q=1.0, gzip; q=0.5", true},
		{"gzip;q=1.0", true},
	}
	for _, tc := range cases {
		if got := acceptsGzip(tc.header); got != tc.want {
			t.Errorf("acceptsGzip(%q) = %v, want %v", tc.header, got, tc.want)
		}
	}
}

func TestTaskEventsSSERevokedGroupAccessDisconnectsWithoutLeaking(t *testing.T) {
	origPing := ssePingInterval
	ssePingInterval = 40 * time.Millisecond
	t.Cleanup(func() { ssePingInterval = origPing })

	ctx := context.Background()
	env := newTestEnv(t, false)
	env.registerBackend("b1", model.BackendOnline)

	var memberActive atomic.Bool
	memberActive.Store(true)
	env.ctrl.SetGroupMemberVerifier(func(ctx context.Context, groupID, telegramID string) (GroupMembership, error) {
		if telegramID == "501" {
			return GroupMembership{Member: memberActive.Load()}, nil
		}
		return GroupMembership{}, nil
	})
	if _, err := env.ctrl.AllocateGroup(ctx, "root", GroupAllocation{
		ID: "-10088", Name: "SSEGroup", Enabled: true, Backends: []string{"b1"}, Limits: GroupLimits{-1, -1, -1},
	}); err != nil {
		t.Fatal(err)
	}
	st, err := env.ctrl.Submit(ctx, "501", SubmitRequest{
		GroupID:  "-10088",
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := env.ctrl.store.loadTask(st.TaskID)
	if err != nil {
		t.Fatal(err)
	}

	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	reqCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(reqCtx, http.MethodGet, api.URL+"/v1/tasks/"+st.TaskID+"/events", nil)
	req.Header.Set(UserHeader, "501")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE status=%d, want 200", resp.StatusCode)
	}

	// Read frames in a goroutine; once initial status arrives, revoke membership
	// and publish a measurement — stream must close immediately without leaking it.
	gotInitial := make(chan struct{})
	doneCh := make(chan []sseFrame, 1)
	go func() {
		var once bool
		frames := readSSEFrames(t, resp.Body, func(f sseFrame) bool {
			if !once && f.event == EventTypeStatus {
				once = true
				close(gotInitial)
			}
			return false
		})
		doneCh <- frames
	}()

	select {
	case <-gotInitial:
	case <-time.After(2 * time.Second):
		t.Fatal("did not receive initial SSE status event")
	}

	// Revoke group membership mid-stream, then emit a measurement.
	memberActive.Store(false)
	_, err = env.ctrl.ApplyReceipt(ctx, Receipt{
		TaskID:    st.TaskID,
		BackendID: "b1",
		Attempt:   1,
		Measurements: []model.Measurement{{
			NodeID:    rec.Nodes[0].InstanceID,
			BackendID: "b1",
			ItemID:    engine.ItemTCPPing,
			Status:    model.StatusSuccess,
			Value:     9876543,
			HasValue:  true,
			Message:   "post_revocation_secret_measurement",
		}},
	})
	if err != nil {
		t.Fatal(err)
	}

	var frames []sseFrame
	select {
	case frames = <-doneCh:
	case <-time.After(2 * time.Second):
		t.Fatal("SSE stream did not close after group membership revocation")
	}
	if len(frames) != 1 || frames[0].event != EventTypeStatus {
		t.Fatalf("expected only initial status frame before revocation, got %+v", frames)
	}
	for _, f := range frames {
		if f.event == EventTypeMeasurements || strings.Contains(f.data, "9876543") || strings.Contains(f.data, "post_revocation_secret_measurement") {
			t.Fatalf("SSE leaked post-revocation measurement: %+v", f)
		}
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && env.ctrl.events.subscriberCount(st.TaskID) > 0 {
		time.Sleep(10 * time.Millisecond)
	}
	if n := env.ctrl.events.subscriberCount(st.TaskID); n != 0 {
		t.Fatalf("SSE subscriber leaked after revocation: count=%d", n)
	}
}
