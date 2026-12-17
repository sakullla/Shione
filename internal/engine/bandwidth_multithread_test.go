package engine

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

func TestEngineConfigThreadDefaultsAndHardCap(t *testing.T) {
	engDefault := New(Config{}, nil)
	if engDefault.Config.DownloadThreads != DefaultDownloadThreads || engDefault.Config.UploadThreads != DefaultUploadThreads {
		t.Fatalf("default threads = %d/%d, want %d/%d",
			engDefault.Config.DownloadThreads, engDefault.Config.UploadThreads,
			DefaultDownloadThreads, DefaultUploadThreads)
	}
	engClamped := New(Config{DownloadThreads: 99, UploadThreads: 128}, nil)
	if engClamped.Config.DownloadThreads != MaxSpeedThreads || engClamped.Config.UploadThreads != MaxSpeedThreads {
		t.Fatalf("clamped threads = %d/%d, want %d/%d",
			engClamped.Config.DownloadThreads, engClamped.Config.UploadThreads,
			MaxSpeedThreads, MaxSpeedThreads)
	}
	engNeg := New(Config{DownloadThreads: -3, UploadThreads: -1}, nil)
	if engNeg.Config.DownloadThreads != 1 || engNeg.Config.UploadThreads != 1 {
		t.Fatalf("negative threads = %d/%d, want 1/1",
			engNeg.Config.DownloadThreads, engNeg.Config.UploadThreads)
	}
}

func TestDownloadMultiThreadConcurrencyAndSharedByteCap(t *testing.T) {
	var active atomic.Int32
	var maxActive atomic.Int32
	chunk := make([]byte, 32<<10)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := active.Add(1)
		for {
			prev := maxActive.Load()
			if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer active.Add(-1)
		w.WriteHeader(http.StatusOK)
		flusher, _ := w.(http.Flusher)
		for i := 0; i < 4; i++ {
			select {
			case <-r.Context().Done():
				return
			default:
			}
			if _, err := w.Write(chunk); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
			time.Sleep(25 * time.Millisecond)
		}
	}))
	defer srv.Close()

	const capBytes int64 = 384 << 10
	var metered atomic.Int64
	eng := New(Config{
		Targets:         []Target{{Purpose: PurposeDownload, URL: srv.URL, SizeBytes: capBytes}},
		DownloadSeconds: 5,
		DownloadThreads: 4,
		PayloadRead: func(dir model.Direction, n int64) {
			if dir == model.DirectionDownload {
				metered.Add(n)
			}
		},
	}, nil)

	m := runOne(t, eng, &fakePath{}, ItemDownload)
	if m.Status != model.StatusSuccess || !m.HasValue || m.Value <= 0 {
		t.Fatalf("multi-thread download = %+v", m)
	}
	if m.Threads != 4 {
		t.Fatalf("Threads = %d, want 4", m.Threads)
	}
	if m.PayloadBytes != capBytes {
		t.Fatalf("PayloadBytes = %d, want exact cap %d", m.PayloadBytes, capBytes)
	}
	if metered.Load() != capBytes {
		t.Fatalf("PayloadRead sum = %d, want exact cap %d", metered.Load(), capBytes)
	}
	if m.Stats == nil || int64(m.Stats.Total) != capBytes {
		t.Fatalf("Stats.Total = %+v, want %d", m.Stats, capBytes)
	}
	if got := maxActive.Load(); got < 2 {
		t.Fatalf("expected concurrent download streams (>=2 active), got max %d", got)
	}
	if !strings.Contains(m.Message, "threads=4") {
		t.Fatalf("expected threads=4 note in message: %q", m.Message)
	}
}

func TestDownloadMultiThreadPartialFailureConverges(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n == 1 {
			// Drop the first connection immediately to simulate transient jitter on one thread.
			if hj, ok := w.(http.Hijacker); ok {
				conn, _, err := hj.Hijack()
				if err == nil {
					_ = conn.Close()
					return
				}
			}
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(make([]byte, 32<<10))
		time.Sleep(20 * time.Millisecond)
	}))
	defer srv.Close()

	const capBytes int64 = 128 << 10
	eng := New(Config{
		Targets:         []Target{{Purpose: PurposeDownload, URL: srv.URL, SizeBytes: capBytes}},
		DownloadSeconds: 3,
		DownloadThreads: 4,
	}, nil)
	m := runOne(t, eng, &fakePath{}, ItemDownload)
	if m.Status != model.StatusSuccess || !m.HasValue || m.PayloadBytes != capBytes || m.Threads != 4 {
		t.Fatalf("partial-failure multi-thread download = %+v", m)
	}
}

func TestDownloadMultiThreadAllRestrictedAndNodeFailure(t *testing.T) {
	srv429 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv429.Close()

	eng := New(Config{
		Targets:         []Target{{Purpose: PurposeDownload, URL: srv429.URL}},
		DownloadSeconds: 2,
		DownloadThreads: 4,
	}, nil)
	m := runOne(t, eng, &fakePath{}, ItemDownload)
	if m.Status != model.StatusRestricted || m.FailureOwner != model.OwnerTarget || m.PayloadBytes != 0 {
		t.Fatalf("all-429 multi-thread download = %+v", m)
	}

	dead := &fakePath{tcpErr: nodeUnavailable(errors.New("node dial refused"))}
	mDead := runOne(t, eng, dead, ItemDownload)
	if mDead.Status != model.StatusFailed || mDead.FailureOwner != model.OwnerNode || mDead.PayloadBytes != 0 {
		t.Fatalf("dead-node multi-thread download = %+v", mDead)
	}
}

func TestUploadMultiThreadConcurrencyAndSharedByteCap(t *testing.T) {
	oldChunk := uploadChunkBytes
	uploadChunkBytes = 32 << 10
	t.Cleanup(func() { uploadChunkBytes = oldChunk })

	var active atomic.Int32
	var maxActive atomic.Int32
	var received atomic.Int64

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := active.Add(1)
		for {
			prev := maxActive.Load()
			if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer active.Add(-1)
		n, _ := io.Copy(io.Discard, r.Body)
		received.Add(n)
		time.Sleep(30 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	const capBytes int64 = 256 << 10
	var metered atomic.Int64
	eng := New(Config{
		Targets:       []Target{{Purpose: PurposeUpload, URL: srv.URL}},
		UploadSeconds: 5,
		UploadThreads: 4,
		PayloadLimit:  &model.PayloadBytes{UploadBytes: capBytes},
		PayloadRead: func(dir model.Direction, n int64) {
			if dir == model.DirectionUpload {
				metered.Add(n)
			}
		},
	}, nil)

	m := runOne(t, eng, &fakePath{}, ItemUpload)
	if m.Status != model.StatusSuccess || !m.HasValue || m.Value <= 0 {
		t.Fatalf("multi-thread upload = %+v", m)
	}
	if m.Threads != 4 {
		t.Fatalf("Threads = %d, want 4", m.Threads)
	}
	if m.PayloadBytes != capBytes || received.Load() != capBytes || metered.Load() != capBytes {
		t.Fatalf("upload bytes mismatch: payload=%d received=%d metered=%d want=%d",
			m.PayloadBytes, received.Load(), metered.Load(), capBytes)
	}
	if got := maxActive.Load(); got < 2 {
		t.Fatalf("expected concurrent upload streams (>=2 active), got max %d", got)
	}
	if !strings.Contains(m.Message, "threads=4") {
		t.Fatalf("expected threads=4 note in message: %q", m.Message)
	}
}

func TestUploadMultiThreadPartialFailureConverges(t *testing.T) {
	oldChunk := uploadChunkBytes
	uploadChunkBytes = 32 << 10
	t.Cleanup(func() { uploadChunkBytes = oldChunk })

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n == 1 {
			if hj, ok := w.(http.Hijacker); ok {
				conn, _, err := hj.Hijack()
				if err == nil {
					_ = conn.Close()
					return
				}
			}
		}
		_, _ = io.Copy(io.Discard, r.Body)
		time.Sleep(15 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	const capBytes int64 = 160 << 10
	eng := New(Config{
		Targets:       []Target{{Purpose: PurposeUpload, URL: srv.URL, SizeBytes: capBytes}},
		UploadSeconds: 4,
		UploadThreads: 4,
	}, nil)
	m := runOne(t, eng, &fakePath{}, ItemUpload)
	if m.Status != model.StatusSuccess || !m.HasValue || m.PayloadBytes == 0 || m.PayloadBytes > capBytes || m.Threads != 4 {
		t.Fatalf("partial-failure multi-thread upload = %+v", m)
	}
}

func TestSpeedMeterConcurrentMutexSafety(t *testing.T) {
	clock := newFakeClock()
	const capBytes int64 = 1 << 20
	meter := newSpeedMeter(clock, model.DirectionDownload, capBytes, 5)
	var reported atomic.Int64
	meter.onRead = func(_ model.Direction, n int64) { reported.Add(n) }

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				grant := meter.reserve(16 << 10)
				if grant == 0 {
					return
				}
				actual := grant
				if grant > 8<<10 {
					actual = grant - 1024
				}
				if !meter.commit(grant, actual) {
					return
				}
			}
		}()
	}
	wg.Wait()
	if got := meter.totalBytes(); got != capBytes {
		t.Fatalf("concurrent totalBytes = %d, want %d", got, capBytes)
	}
	if got := reported.Load(); got != capBytes {
		t.Fatalf("concurrent onRead sum = %d, want %d", got, capBytes)
	}
}

func TestUploadMultiThreadProductionChunkSizeSmallByteCap(t *testing.T) {
	// Do NOT lower uploadChunkBytes: verify production 16 MiB default splits
	// across all threads when maxBytes <= 16 MiB.
	if uploadChunkBytes != defaultUploadChunkBytes {
		t.Fatalf("uploadChunkBytes = %d, want production %d", uploadChunkBytes, defaultUploadChunkBytes)
	}
	var active atomic.Int32
	var maxActive atomic.Int32
	var received atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cur := active.Add(1)
		for {
			prev := maxActive.Load()
			if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
				break
			}
		}
		defer active.Add(-1)
		n, _ := io.Copy(io.Discard, r.Body)
		received.Add(n)
		time.Sleep(40 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	const capBytes int64 = 512 << 10 // well below 16 MiB defaultUploadChunkBytes
	eng := New(Config{
		Targets:       []Target{{Purpose: PurposeUpload, URL: srv.URL}},
		UploadSeconds: 5,
		UploadThreads: 4,
		PayloadLimit:  &model.PayloadBytes{UploadBytes: capBytes},
	}, nil)
	m := runOne(t, eng, &fakePath{}, ItemUpload)
	if m.Status != model.StatusSuccess || !m.HasValue || m.Threads != 4 {
		t.Fatalf("small-cap production-chunk upload = %+v", m)
	}
	if m.PayloadBytes != capBytes || received.Load() != capBytes {
		t.Fatalf("bytes mismatch: payload=%d received=%d want=%d", m.PayloadBytes, received.Load(), capBytes)
	}
	if got := maxActive.Load(); got < 2 {
		t.Fatalf("expected concurrent upload connections (>=2) with production 16 MiB chunk and 512 KiB cap, got %d", got)
	}
}

func TestUploadMultiThreadAllWorkersResetAtCapFails(t *testing.T) {
	// Every worker writes its full chunk into the TCP buffer (reaching maxBytes),
	// then the server reads the body and drops the connection without any 2xx
	// HTTP response. With cleanWorkers == 0 and !durationCapped, uploadItem must
	// report StatusFailed, never StatusSuccess.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if hj, ok := w.(http.Hijacker); ok {
			conn, _, err := hj.Hijack()
			if err == nil {
				_ = conn.Close()
				return
			}
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	const capBytes int64 = 256 << 10
	eng := New(Config{
		Targets:       []Target{{Purpose: PurposeUpload, URL: srv.URL, SizeBytes: capBytes}},
		UploadSeconds: 5,
		UploadThreads: 4,
	}, nil)
	m := runOne(t, eng, &fakePath{}, ItemUpload)
	if m.Status != model.StatusFailed || m.HasValue {
		t.Fatalf("all-workers-reset upload must fail, got %+v", m)
	}
}

func TestDownloadTransient429And403BackoffRecovery(t *testing.T) {
	oldDelays := downloadRetryDelays
	downloadRetryDelays = []time.Duration{20 * time.Millisecond, 40 * time.Millisecond}
	t.Cleanup(func() { downloadRetryDelays = oldDelays })

	for _, tc := range []struct {
		name       string
		failStatus int
		failCount  int32
	}{
		{"recovers_after_two_429s", http.StatusTooManyRequests, 2},
		{"recovers_after_one_403", http.StatusForbidden, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if hits.Add(1) <= tc.failCount {
					w.WriteHeader(tc.failStatus)
					return
				}
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(make([]byte, 64<<10))
			}))
			defer srv.Close()

			const capBytes int64 = 64 << 10
			eng := New(Config{
				Targets:         []Target{{Purpose: PurposeDownload, URL: srv.URL, SizeBytes: capBytes}},
				DownloadSeconds: 3,
				DownloadThreads: 1,
			}, nil)
			m := runOne(t, eng, &fakePath{}, ItemDownload)
			if m.Status != model.StatusSuccess || !m.HasValue || m.Value <= 0 || m.PayloadBytes != capBytes {
				t.Fatalf("%s download = %+v", tc.name, m)
			}
		})
	}
}

func TestDownloadRetainsMeasuredSamplesWhenSubsequentChunkHits429Or403(t *testing.T) {
	oldDelays := downloadRetryDelays
	downloadRetryDelays = []time.Duration{15 * time.Millisecond, 30 * time.Millisecond}
	t.Cleanup(func() { downloadRetryDelays = oldDelays })

	for _, threads := range []int{1, 4} {
		for _, code := range []int{http.StatusTooManyRequests, http.StatusForbidden} {
			name := "single"
			if threads > 1 {
				name = "multi"
			}
			t.Run(name+"_"+http.StatusText(code), func(t *testing.T) {
				var hits atomic.Int32
				const chunkBytes = 64 << 10
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if hits.Add(1) == 1 {
						w.WriteHeader(http.StatusOK)
						_, _ = w.Write(make([]byte, chunkBytes))
						time.Sleep(25 * time.Millisecond)
						return
					}
					w.WriteHeader(code)
				}))
				defer srv.Close()

				eng := New(Config{
					Targets:         []Target{{Purpose: PurposeDownload, URL: srv.URL, SizeBytes: 4 << 20}},
					DownloadSeconds: 3,
					DownloadThreads: threads,
				}, nil)
				m := runOne(t, eng, &fakePath{}, ItemDownload)
				if m.Status != model.StatusSuccess || !m.HasValue || m.Value <= 0 {
					t.Fatalf("threads=%d code=%d discarded valid bytes: %+v", threads, code, m)
				}
				if m.PayloadBytes != chunkBytes {
					t.Fatalf("PayloadBytes = %d, want %d", m.PayloadBytes, chunkBytes)
				}
				if !strings.Contains(m.Message, "stopped after HTTP") {
					t.Fatalf("expected subsequent HTTP note in message: %q", m.Message)
				}
			})
		}
	}
}

func TestDownload429BackoffHonorsContextCancel(t *testing.T) {
	oldDelays := downloadRetryDelays
	downloadRetryDelays = []time.Duration{5 * time.Second}
	t.Cleanup(func() { downloadRetryDelays = oldDelays })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()

	eng := New(Config{
		Targets:         []Target{{Purpose: PurposeDownload, URL: srv.URL}},
		SingleTimeout:   15 * time.Second,
		DownloadSeconds: 15,
		DownloadThreads: 1,
	}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	start := time.Now()
	got := eng.RunNode(ctx, &fakePath{}, Batch{TaskID: "t", NodeID: "n", BackendID: "b", Selection: selectionOf(ItemDownload)})
	if time.Since(start) > 2*time.Second {
		t.Fatalf("backoff did not abort on ctx cancel: took %s", time.Since(start))
	}
	if len(got) != 1 || got[0].Status == model.StatusSuccess {
		t.Fatalf("unexpected measurement on canceled backoff: %+v", got)
	}
}

func TestDownloadInitial429BackoffBeyondDownloadSecondsUsesSetupTimeout(t *testing.T) {
	oldDelays := downloadRetryDelays
	downloadRetryDelays = []time.Duration{1200 * time.Millisecond}
	t.Cleanup(func() { downloadRetryDelays = oldDelays })

	t.Run("retries_and_succeeds_when_backoff_exceeds_download_seconds_within_single_timeout", func(t *testing.T) {
		var hits atomic.Int32
		const capBytes int64 = 64 << 10
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hits.Add(1) == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(make([]byte, capBytes))
		}))
		defer srv.Close()

		eng := New(Config{
			Targets:         []Target{{Purpose: PurposeDownload, URL: srv.URL, SizeBytes: capBytes}},
			SingleTimeout:   4 * time.Second,
			DownloadSeconds: 1, // shorter than 1.2s backoff before first 2xx
			DownloadThreads: 1,
		}, nil)
		m := runOne(t, eng, &fakePath{}, ItemDownload)
		if m.Status != model.StatusSuccess || !m.HasValue || m.PayloadBytes != capBytes {
			t.Fatalf("initial 429 backoff > DownloadSeconds should still retry & succeed, got %+v", m)
		}
		if hits.Load() != 2 {
			t.Fatalf("expected 2 requests (429 then 200), got %d", hits.Load())
		}
	})

	t.Run("preserves_429_as_restricted_when_setup_timeout_expires_with_zero_bytes", func(t *testing.T) {
		downloadRetryDelays = []time.Duration{100 * time.Millisecond}
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if hits.Add(1) == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			// Stall retry until setupTimeout expires with 0 bytes transferred.
			select {
			case <-r.Context().Done():
			case <-time.After(3 * time.Second):
			}
		}))
		defer srv.Close()

		eng := New(Config{
			Targets:         []Target{{Purpose: PurposeDownload, URL: srv.URL, SizeBytes: 64 << 10}},
			SingleTimeout:   1 * time.Second,
			DownloadSeconds: 1,
			DownloadThreads: 1,
		}, nil)
		m := runOne(t, eng, &fakePath{}, ItemDownload)
		if m.Status != model.StatusRestricted || m.FailureOwner != model.OwnerTarget || m.PayloadBytes != 0 {
			t.Fatalf("expected StatusRestricted after 429 + 0-byte setup timeout, got %+v", m)
		}
	})
}

func TestSpeedMultiTargetPoolRotationAndFailover(t *testing.T) {
	if !IsDynamicSpeedURL("DYNAMIC:ALL") || !IsDynamicSpeedURL(" dynamic:all ") || IsDynamicSpeedURL("https://example.com") {
		t.Fatal("IsDynamicSpeedURL mismatch")
	}

	const capBytes int64 = 64 << 10
	var dlHits1, dlHits2 atomic.Int32
	dlSrv1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dlHits1.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(make([]byte, capBytes))
	}))
	defer dlSrv1.Close()
	dlSrv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		dlHits2.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(make([]byte, capBytes))
	}))
	defer dlSrv2.Close()

	eng := New(Config{
		Targets: []Target{
			{Purpose: PurposeDownload, URL: dlSrv1.URL, SizeBytes: capBytes},
			{Purpose: PurposeDownload, URL: dlSrv2.URL, SizeBytes: capBytes},
		},
		DownloadSeconds: 3,
		DownloadThreads: 1,
	}, nil)

	m1 := runOne(t, eng, &fakePath{}, ItemDownload)
	m2 := runOne(t, eng, &fakePath{}, ItemDownload)
	if m1.Status != model.StatusSuccess || m2.Status != model.StatusSuccess {
		t.Fatalf("pool download statuses = %+v / %+v", m1, m2)
	}
	if dlHits1.Load() != 1 || dlHits2.Load() != 1 {
		t.Fatalf("expected round-robin across 2 download targets, got hits=%d/%d", dlHits1.Load(), dlHits2.Load())
	}

	// Target failover: first target returns 503 with 0 bytes, second succeeds.
	var deadHits, goodHits atomic.Int32
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		deadHits.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer badSrv.Close()
	goodSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		goodHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(make([]byte, capBytes))
	}))
	defer goodSrv.Close()

	engFailover := New(Config{
		Targets: []Target{
			{Purpose: PurposeDownload, URL: badSrv.URL, SizeBytes: capBytes},
			{Purpose: PurposeDownload, URL: goodSrv.URL, SizeBytes: capBytes},
		},
		DownloadSeconds: 3,
		DownloadThreads: 1,
	}, nil)
	mf := runOne(t, engFailover, &fakePath{}, ItemDownload)
	if mf.Status != model.StatusSuccess || mf.PayloadBytes != capBytes {
		t.Fatalf("download failover = %+v", mf)
	}
	if deadHits.Load() != 1 || goodHits.Load() != 1 {
		t.Fatalf("expected failover from bad target to good target, hits=%d/%d", deadHits.Load(), goodHits.Load())
	}

	// Node failure must NOT retry other targets in the pool.
	deadNode := &fakePath{tcpErr: nodeUnavailable(errors.New("node unreachable"))}
	mNodeFail := runOne(t, engFailover, deadNode, ItemDownload)
	if mNodeFail.Status != model.StatusFailed || mNodeFail.FailureOwner != model.OwnerNode {
		t.Fatalf("node failure = %+v", mNodeFail)
	}

	// Upload pool rotation + failover.
	oldChunk := uploadChunkBytes
	uploadChunkBytes = 32 << 10
	t.Cleanup(func() { uploadChunkBytes = oldChunk })

	var ulHits1, ulHits2 atomic.Int32
	ulSrv1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ulHits1.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer ulSrv1.Close()
	ulSrv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ulHits2.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
	}))
	defer ulSrv2.Close()

	engUL := New(Config{
		Targets: []Target{
			{Purpose: PurposeUpload, URL: ulSrv1.URL, SizeBytes: 32 << 10},
			{Purpose: PurposeUpload, URL: ulSrv2.URL, SizeBytes: 32 << 10},
		},
		UploadSeconds: 3,
		UploadThreads: 1,
	}, nil)
	u1 := runOne(t, engUL, &fakePath{}, ItemUpload)
	u2 := runOne(t, engUL, &fakePath{}, ItemUpload)
	if u1.Status != model.StatusSuccess || u2.Status != model.StatusSuccess {
		t.Fatalf("pool upload statuses = %+v / %+v", u1, u2)
	}
	if ulHits1.Load() != 1 || ulHits2.Load() != 1 {
		t.Fatalf("expected round-robin across 2 upload targets, got hits=%d/%d", ulHits1.Load(), ulHits2.Load())
	}
}
