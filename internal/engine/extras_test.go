package engine

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

// TestTLSVerify covers the http target shortcut and a successful TLS
// handshake against an httptest TLS server (whose certificate is not publicly
// trusted, so the verification is expected to report restricted).
func TestTLSVerify(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer plain.Close()
	engine := New(Config{Targets: []Target{
		{Purpose: PurposeDownload, URL: plain.URL + "/download"},
		{Purpose: PurposeSpeedtest, URL: plain.URL + "/speedtest"},
	}}, nil)
	m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemSpeedTLSVerify)
	if m.Status != model.StatusSuccess || !m.HasValue {
		t.Fatalf("http tls verify = %+v", m)
	}

	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer tlsSrv.Close()
	engine = New(Config{Targets: []Target{{Purpose: PurposeSpeedtest, URL: tlsSrv.URL + "/speedtest"}}}, nil)
	m = runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemSpeedTLSVerify)
	if m.Status != model.StatusRestricted {
		t.Fatalf("untrusted certificate should be restricted, got %s (%s)", m.Status, m.Message)
	}
}

// TestDownloadRestrictedStatus: a 403/429 target is a target restriction, not
// a node failure.
func TestDownloadRestrictedStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	engine := New(Config{Targets: []Target{{Purpose: PurposeDownload, URL: srv.URL}}}, nil)
	m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemDownload)
	if m.Status != model.StatusRestricted || m.FailureOwner != model.OwnerTarget {
		t.Fatalf("download 429 = %+v", m)
	}
}

// TestUploadTargetRefuses: a 4xx upload target keeps its bytes but marks the
// measurement restricted.
func TestUploadTargetRefuses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	engine := New(Config{Targets: []Target{{Purpose: PurposeUpload, URL: srv.URL, SizeBytes: 4096}}}, nil)
	m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemUpload)
	if m.Status != model.StatusRestricted || m.FailureOwner != model.OwnerTarget {
		t.Fatalf("upload 403 = %+v", m)
	}
	if m.Message == "" || m.HasValue {
		t.Fatalf("upload 403 value/message = %v/%q", m.HasValue, m.Message)
	}
}

// TestDNSAnswerParsing checks the DNS wire parser and region table used by the
// DNS region item without contacting any resolver.
func TestDNSAnswerParsing(t *testing.T) {
	query := buildDNSQuery("us1.dns.example")
	// Build a response: the query with QR set and one A answer 1.1.1.1.
	resp := append([]byte(nil), query...)
	resp[2] = 0x81 // QR + RD
	resp[7] = 1    // ANCOUNT=1
	resp = append(resp, 0xC0, 0x0C, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, 1, 1, 1, 1)
	answers := parseDNSAnswers(resp)
	if len(answers) != 1 || answers[0] != "1.1.1.1" {
		t.Fatalf("answers = %v", answers)
	}
	table := addressRegions("region=JP:1.1.1.1,region=US:2.2.2.2")
	if got := regionFromAddress("1.1.1.1", table); got != "JP" {
		t.Fatalf("regionFromAddress = %q", got)
	}
}

// TestValidateTargets checks administrator target validation reports problems
// without rejecting valid entries, including '\n'-delimited multiline headers.
func TestValidateTargets(t *testing.T) {
	problems := ValidateTargets([]Target{
		{Purpose: PurposeLatency, URL: "not-a-url"},
		{Purpose: PurposeDownload, URL: "https://example.test/file", SizeBytes: 1024},
		{Purpose: PurposeService, URL: "https://example.test/", HTTPHeader: "Accept-Language: en-US\nX-Probe-Token: abc123\n\nUser-Agent: Shione/1.0\n"},
		{Purpose: PurposeService, URL: "https://example.test/", HTTPHeader: "X: y\r\nInjected: 1"},
		{Purpose: PurposeLatency, URL: "https://example.test/", HTTPHeader: "MalformedLineWithoutColon"},
		{Purpose: PurposeLatency, URL: "https://example.test/", HTTPHeader: "Bad Name: value"},
		{Purpose: PurposeLatency, URL: "https://example.test/", HTTPHeader: "X-Ctrl: bad\x00value"},
	})
	if len(problems) != 5 {
		t.Fatalf("problems (%d) = %v, want 5", len(problems), problems)
	}
	if valid := ValidateTargets([]Target{
		{Purpose: PurposeService, URL: "https://example.test/", HTTPHeader: "Accept: */*\nX-Empty:\nX-Second: two"},
	}); len(valid) != 0 {
		t.Fatalf("valid multiline headers rejected: %v", valid)
	}
}

// TestBuildSelectionExplicitRequested covers the control-side contract: a
// requested but unavailable item is marked disabled, never silently dropped.
func TestBuildSelectionExplicitRequested(t *testing.T) {
	engine := New(Config{}, nil)
	sel := engine.BuildSelection([]string{ItemKernel, ItemDownload, "script.unknown"})
	if !sel.IsSelected(ItemKernel) {
		t.Fatalf("kernel not selected")
	}
	if sel.IsSelected(ItemDownload) {
		t.Fatalf("unavailable download selected")
	}
	item, ok := sel.Item("script.unknown")
	if !ok || item.Enabled {
		t.Fatalf("unknown requested item = %+v, offered=%v", item, ok)
	}
}

// TestRunWithoutNodePath: the engine refuses to run without a path rather than
// dialing anything.
func TestRunWithoutNodePath(t *testing.T) {
	engine := New(Config{}, nil)
	got := engine.Run(context.Background(), Batch{Selection: selectionOf(ItemKernel)})
	if len(got) != 1 || got[0].FailureOwner != model.OwnerBackend {
		t.Fatalf("no-path run = %+v", got)
	}
}

// TestSpeedDefaultsAre15SecondsAndRaisedCaps verifies R10 engine default
// durations and safety byte caps.
func TestSpeedDefaultsAre15SecondsAndRaisedCaps(t *testing.T) {
	if DefaultDownloadSeconds != 15 || DefaultUploadSeconds != 15 {
		t.Fatalf("default seconds = down:%d up:%d, want 15/15", DefaultDownloadSeconds, DefaultUploadSeconds)
	}
	if DefaultDownloadBytes != 512<<20 || DefaultUploadBytes != 256<<20 {
		t.Fatalf("default bytes = down:%d up:%d, want 512MiB/256MiB", DefaultDownloadBytes, DefaultUploadBytes)
	}
	if defaultUploadChunkBytes != 16<<20 {
		t.Fatalf("defaultUploadChunkBytes = %d, want 16MiB", defaultUploadChunkBytes)
	}
	eng := New(Config{}, nil)
	if eng.Config.DownloadSeconds != 15 || eng.Config.UploadSeconds != 15 {
		t.Fatalf("New() default seconds = down:%d up:%d, want 15/15", eng.Config.DownloadSeconds, eng.Config.UploadSeconds)
	}
}

// TestDownloadSustainedDurationLoop verifies that downloadItem loops keep-alive
// GET requests until the configured DownloadSeconds expires (or an explicit cap
// is reached) and returns full per-second samples without treating the duration
// deadline as a failure when bytes > 0.
func TestDownloadSustainedDurationLoop(t *testing.T) {
	clock := newFakeClock()
	chunk := make([]byte, 64<<10)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		clock.advance(400 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(chunk)
	}))
	defer srv.Close()

	path := &fakePath{}
	eng := New(Config{
		Targets:         []Target{{Purpose: PurposeDownload, URL: srv.URL, SizeBytes: 0}},
		DownloadSeconds: 2,
		Clock:           clock,
	}, nil)
	m := runOne(t, eng, path, ItemDownload)
	if m.Status != model.StatusSuccess || !m.HasValue || m.Value <= 0 {
		t.Fatalf("sustained download = %+v", m)
	}
	if gotHits := hits.Load(); gotHits < 5 {
		t.Fatalf("expected multi-request sustained download loop (>=5 GETs), got %d", gotHits)
	}
	if dials := path.attempts.Load(); dials != 1 {
		t.Fatalf("expected keep-alive reuse (1 dial), got %d dials across %d GETs", dials, hits.Load())
	}
	if len(m.Samples) < 2 {
		t.Fatalf("expected >=2 per-second samples for 2s run, got %d (%+v)", len(m.Samples), m.Samples)
	}
	if m.PayloadBytes <= int64(4*len(chunk)) {
		t.Fatalf("payload bytes = %d, want > %d (multiple GET rounds)", m.PayloadBytes, 4*len(chunk))
	}
	if !strings.Contains(m.Message, "duration cap") {
		t.Fatalf("expected duration cap note in message: %q", m.Message)
	}

	// Explicit byte cap stops early without looping for the full duration.
	hits.Store(0)
	capEng := New(Config{
		Targets:         []Target{{Purpose: PurposeDownload, URL: srv.URL, SizeBytes: 128 << 10}},
		DownloadSeconds: 15,
		Clock:           newFakeClock(),
	}, nil)
	mCap := runOne(t, capEng, &fakePath{}, ItemDownload)
	if mCap.Status != model.StatusSuccess || mCap.PayloadBytes != 128<<10 {
		t.Fatalf("byte-capped download = %+v", mCap)
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("byte-capped download hits = %d, want 2", got)
	}

	// Real wall-clock deadline on a slow stream succeeds with collected bytes > 0.
	dripSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		flusher, _ := w.(http.Flusher)
		w.WriteHeader(http.StatusOK)
		buf := make([]byte, 16<<10)
		for i := 0; i < 40; i++ {
			select {
			case <-r.Context().Done():
				return
			default:
			}
			_, err := w.Write(buf)
			if err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
			time.Sleep(80 * time.Millisecond)
		}
	}))
	defer dripSrv.Close()
	dripEng := New(Config{
		Targets:         []Target{{Purpose: PurposeDownload, URL: dripSrv.URL}},
		DownloadSeconds: 1,
	}, nil)
	start := time.Now()
	mDrip := runOne(t, dripEng, &fakePath{}, ItemDownload)
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("1s drip download ran %s", elapsed)
	}
	if mDrip.Status != model.StatusSuccess || !mDrip.HasValue || mDrip.PayloadBytes <= 0 || len(mDrip.Samples) == 0 {
		t.Fatalf("1s drip download = %+v", mDrip)
	}

	// 0-byte stall hitting deadline must report timeout, not success.
	stallSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer stallSrv.Close()
	stallEng := New(Config{
		Targets:         []Target{{Purpose: PurposeDownload, URL: stallSrv.URL}},
		DownloadSeconds: 1,
	}, nil)
	mStall := runOne(t, stallEng, &fakePath{}, ItemDownload)
	if mStall.Status != model.StatusTimeout || mStall.HasValue || mStall.PayloadBytes != 0 {
		t.Fatalf("0-byte stall download = %+v, want timeout", mStall)
	}

	// HTTP 500 on second round aborts immediately without looping.
	var errHits atomic.Int32
	failSecond := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if errHits.Add(1) == 1 {
			_, _ = w.Write(chunk)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failSecond.Close()
	failEng := New(Config{
		Targets:         []Target{{Purpose: PurposeDownload, URL: failSecond.URL}},
		DownloadSeconds: 5,
	}, nil)
	mFail := runOne(t, failEng, &fakePath{}, ItemDownload)
	if mFail.Status != model.StatusFailed || mFail.FailureOwner != model.OwnerTarget || errHits.Load() != 2 {
		t.Fatalf("second-round 500 = %+v hits=%d", mFail, errHits.Load())
	}
}

func TestDownloadWaitsForResponseBeforeSampling(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(1200 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		_, _ = io.WriteString(w, "sample")
	}))
	defer srv.Close()
	eng := New(Config{
		Targets:         []Target{{Purpose: PurposeDownload, URL: srv.URL, SizeBytes: 6}},
		DownloadSeconds: 1, SingleTimeout: 3 * time.Second,
	}, nil)
	m := runOne(t, eng, &fakePath{}, ItemDownload)
	if m.Status != model.StatusSuccess || m.PayloadBytes != 6 || !m.HasValue {
		t.Fatalf("slow response = %+v", m)
	}
}

// TestUploadSustainedDurationLoop verifies that uploadItem sends chunked
// keep-alive POST requests until UploadSeconds expires or a byte/quota cap is
// reached, and aborts immediately on target errors or parent cancellation.
func TestUploadSustainedDurationLoop(t *testing.T) {
	oldChunk := uploadChunkBytes
	uploadChunkBytes = 64 << 10
	t.Cleanup(func() { uploadChunkBytes = oldChunk })

	clock := newFakeClock()
	var posts atomic.Int32
	var received atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		received.Add(n)
		posts.Add(1)
		clock.advance(400 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	path := &fakePath{}
	eng := New(Config{
		Targets:       []Target{{Purpose: PurposeUpload, URL: srv.URL, SizeBytes: 0}},
		UploadSeconds: 2,
		Clock:         clock,
	}, nil)
	m := runOne(t, eng, path, ItemUpload)
	if m.Status != model.StatusSuccess || !m.HasValue || m.Value <= 0 {
		t.Fatalf("sustained upload = %+v", m)
	}
	if gotPosts := posts.Load(); gotPosts < 5 {
		t.Fatalf("expected multi-POST chunked upload loop (>=5 POSTs), got %d", gotPosts)
	}
	if dials := path.attempts.Load(); dials != 1 {
		t.Fatalf("expected keep-alive reuse (1 dial), got %d dials across %d POSTs", dials, posts.Load())
	}
	if len(m.Samples) < 2 {
		t.Fatalf("expected >=2 per-second upload samples for 2s run, got %d (%+v)", len(m.Samples), m.Samples)
	}
	if m.PayloadBytes != received.Load() || m.PayloadBytes < int64(5*(64<<10)) {
		t.Fatalf("upload payload = %d received=%d", m.PayloadBytes, received.Load())
	}
	if !strings.Contains(m.Message, "duration cap") {
		t.Fatalf("expected duration cap note in upload message: %q", m.Message)
	}

	// Explicit PayloadLimit caps total uploaded bytes cleanly.
	posts.Store(0)
	received.Store(0)
	capEng := New(Config{
		Targets:       []Target{{Purpose: PurposeUpload, URL: srv.URL}},
		UploadSeconds: 15,
		PayloadLimit:  &model.PayloadBytes{UploadBytes: 150 << 10},
		Clock:         newFakeClock(),
	}, nil)
	mCap := runOne(t, capEng, &fakePath{}, ItemUpload)
	if mCap.Status != model.StatusSuccess || mCap.PayloadBytes != 150<<10 || received.Load() != 150<<10 {
		t.Fatalf("payload-limited upload = %+v received=%d", mCap, received.Load())
	}
	if got := posts.Load(); got != 3 { // 64KiB + 64KiB + 22KiB
		t.Fatalf("payload-limited upload POSTs = %d, want 3", got)
	}

	// HTTP 500 on second chunk aborts immediately as restricted/target.
	var errPosts atomic.Int32
	failSecond := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if errPosts.Add(1) == 1 {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer failSecond.Close()
	failEng := New(Config{
		Targets:       []Target{{Purpose: PurposeUpload, URL: failSecond.URL}},
		UploadSeconds: 5,
	}, nil)
	mFail := runOne(t, failEng, &fakePath{}, ItemUpload)
	if mFail.Status != model.StatusRestricted || mFail.FailureOwner != model.OwnerTarget || mFail.HasValue || errPosts.Load() != 2 {
		t.Fatalf("second-chunk upload 500 = %+v posts=%d", mFail, errPosts.Load())
	}

	// Parent cancellation stops upload immediately and does not report success.
	cancelCtx, cancel := context.WithCancel(context.Background())
	var cancelPosts atomic.Int32
	cancelSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if cancelPosts.Add(1) == 1 {
			cancel()
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer cancelSrv.Close()
	cancelEng := New(Config{
		Targets:       []Target{{Purpose: PurposeUpload, URL: cancelSrv.URL}},
		UploadSeconds: 10,
	}, nil)
	got := cancelEng.RunNode(cancelCtx, &fakePath{}, Batch{TaskID: "t", NodeID: "n", BackendID: "b", Selection: selectionOf(ItemUpload)})
	if len(got) != 1 || got[0].Status == model.StatusSuccess {
		t.Fatalf("cancelled upload should not succeed: %+v", got)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type customHTTPPath struct {
	fakePath
	rt http.RoundTripper
}

func (p *customHTTPPath) HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: p.rt, Timeout: timeout}
}

// TestUploadZeroProgressGuard verifies uploadItem aborts immediately when a
// target returns 2xx without reading request body bytes instead of spinning for
// the full UploadSeconds duration.
func TestUploadZeroProgressGuard(t *testing.T) {
	oldChunk := uploadChunkBytes
	uploadChunkBytes = 64 << 10
	t.Cleanup(func() { uploadChunkBytes = oldChunk })

	// Round 1 returns 200 without reading req.Body -> immediate failure, 1 POST.
	var posts atomic.Int32
	zeroPath := &customHTTPPath{
		rt: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			posts.Add(1)
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader("ok")),
				Header:     make(http.Header),
				Request:    req,
			}, nil
		}),
	}
	eng := New(Config{
		Targets:       []Target{{Purpose: PurposeUpload, URL: "http://upload.example.test/up"}},
		UploadSeconds: 10,
	}, nil)
	start := time.Now()
	m := runOne(t, eng, zeroPath, ItemUpload)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("zero-progress upload spun for %s", elapsed)
	}
	if posts.Load() != 1 {
		t.Fatalf("zero-progress upload sent %d POSTs, want 1", posts.Load())
	}
	if m.Status != model.StatusFailed || m.FailureOwner != model.OwnerTarget || m.HasValue || !strings.Contains(m.Message, "upload transferred no bytes") {
		t.Fatalf("zero-progress upload = %+v", m)
	}

	// Round 1 consumes body (64 KiB), round 2 returns 200 without reading -> stops
	// after 2 POSTs with collected bytes intact.
	var posts2 atomic.Int32
	partialPath := &customHTTPPath{
		rt: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if posts2.Add(1) == 1 {
				_, _ = io.Copy(io.Discard, req.Body)
			}
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader("ok")),
				Header:     make(http.Header),
				Request:    req,
			}, nil
		}),
	}
	start = time.Now()
	m2 := runOne(t, eng, partialPath, ItemUpload)
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("second-round zero-progress upload spun for %s", elapsed)
	}
	if posts2.Load() != 2 {
		t.Fatalf("second-round zero-progress upload sent %d POSTs, want 2", posts2.Load())
	}
	if m2.Status != model.StatusSuccess || !m2.HasValue || m2.PayloadBytes != 64<<10 {
		t.Fatalf("second-round zero-progress upload = %+v", m2)
	}
}

// TestDownloadRedirectCapPreservesPriorRounds verifies that hitting a byte or
// duration cap during a 3xx redirect body on round 2+ preserves previously
// transferred bytes/samples as StatusSuccess, while round-1 redirect exhaustion
// still fails.
func TestDownloadRedirectCapPreservesPriorRounds(t *testing.T) {
	// Case 1: byte cap triggered inside round 2's redirect body.
	var fileHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			w.Header().Set("Location", "/file")
			w.WriteHeader(http.StatusFound)
			_, _ = w.Write(make([]byte, 1<<10))
			return
		}
		fileHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(make([]byte, 64<<10))
	}))
	defer srv.Close()

	// Round 1 transfers 1 KiB (redirect) + 64 KiB (file) = 65 KiB.
	// Round 2 hits the remaining 512 bytes inside /redirect's 1 KiB body -> errRedirectLimitReached with before > 0.
	wantBytes := int64((65 << 10) + 512)
	eng := New(Config{
		Targets:         []Target{{Purpose: PurposeDownload, URL: srv.URL + "/redirect", SizeBytes: wantBytes}},
		DownloadSeconds: 5,
		Clock:           newFakeClock(),
	}, nil)
	m := runOne(t, eng, &fakePath{}, ItemDownload)
	if m.Status != model.StatusSuccess || !m.HasValue || m.PayloadBytes != wantBytes {
		t.Fatalf("round-2 redirect byte-cap download = %+v", m)
	}
	if fileHits.Load() != 1 {
		t.Fatalf("expected /file to be hit once (not after round-2 redirect cap), got %d", fileHits.Load())
	}

	// Case 2: duration cap triggered inside round 2's redirect body.
	clock := newFakeClock()
	var redirHits atomic.Int32
	var durFileHits atomic.Int32
	durSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			if redirHits.Add(1) == 2 {
				clock.advance(2500 * time.Millisecond)
			}
			w.Header().Set("Location", "/file")
			w.WriteHeader(http.StatusFound)
			_, _ = w.Write(make([]byte, 1<<10))
			return
		}
		durFileHits.Add(1)
		clock.advance(500 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(make([]byte, 64<<10))
	}))
	defer durSrv.Close()

	durEng := New(Config{
		Targets:         []Target{{Purpose: PurposeDownload, URL: durSrv.URL + "/redirect"}},
		DownloadSeconds: 2,
		Clock:           clock,
	}, nil)
	mDur := runOne(t, durEng, &fakePath{}, ItemDownload)
	if mDur.Status != model.StatusSuccess || !mDur.HasValue || mDur.PayloadBytes < 65<<10 || len(mDur.Samples) < 2 {
		t.Fatalf("round-2 redirect duration-cap download = %+v", mDur)
	}
	if !strings.Contains(mDur.Message, "duration cap") {
		t.Fatalf("expected duration cap note in message: %q", mDur.Message)
	}
	if durFileHits.Load() != 1 {
		t.Fatalf("expected /file hit once before round-2 redirect duration cap, got %d", durFileHits.Load())
	}
}

func TestNormalizeDownloadURLCloudflareClamp(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{
			in:   "https://speed.cloudflare.com/__down?bytes=104857600",
			want: "https://speed.cloudflare.com/__down?bytes=52428800",
		},
		{
			in:   "https://speed.cloudflare.com/__down?bytes=100000000",
			want: "https://speed.cloudflare.com/__down?bytes=52428800",
		},
		{
			in:   "https://speed.cloudflare.com/__down?bytes=52428800",
			want: "https://speed.cloudflare.com/__down?bytes=52428800",
		},
		{
			in:   "https://speed.cloudflare.com/__down?bytes=26214400",
			want: "https://speed.cloudflare.com/__down?bytes=26214400",
		},
		{
			in:   "https://example.com/__down?bytes=104857600",
			want: "https://example.com/__down?bytes=104857600",
		},
	}
	for _, tc := range cases {
		if got := normalizeDownloadURL(tc.in); got != tc.want {
			t.Fatalf("normalizeDownloadURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestBandwidthSendsDefaultUserAgentAndHonorsOverride(t *testing.T) {
	var seenUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenUA = r.Header.Get("User-Agent")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(make([]byte, 16<<10))
	}))
	defer srv.Close()

	eng := New(Config{
		Targets:         []Target{{Purpose: PurposeDownload, URL: srv.URL + "/dl", SizeBytes: 16 << 10}},
		DownloadSeconds: 2,
		Clock:           newFakeClock(),
	}, nil)
	if m := runOne(t, eng, &fakePath{}, ItemDownload); m.Status != model.StatusSuccess {
		t.Fatalf("default UA download = %+v", m)
	}
	if seenUA != defaultUserAgent {
		t.Fatalf("default User-Agent = %q, want %q", seenUA, defaultUserAgent)
	}

	engCustom := New(Config{
		Targets:         []Target{{Purpose: PurposeDownload, URL: srv.URL + "/dl", SizeBytes: 16 << 10, HTTPHeader: "User-Agent: CustomBench/1.0"}},
		DownloadSeconds: 2,
		Clock:           newFakeClock(),
	}, nil)
	if m := runOne(t, engCustom, &fakePath{}, ItemDownload); m.Status != model.StatusSuccess {
		t.Fatalf("custom UA download = %+v", m)
	}
	if seenUA != "CustomBench/1.0" {
		t.Fatalf("custom User-Agent = %q, want CustomBench/1.0", seenUA)
	}
}
