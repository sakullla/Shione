package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

// Default byte caps when a target does not set SizeBytes.
const (
	DefaultDownloadBytes = 512 << 20
	DefaultUploadBytes   = 256 << 20
	// defaultUploadChunkBytes bounds each individual upload POST body so public
	// speed endpoints do not reject sustained transfers with 413 Payload Too Large.
	defaultUploadChunkBytes = 16 << 20
	// cloudflareMaxDownloadQueryBytes is Cloudflare speedtest's strict single-request
	// limit on https://speed.cloudflare.com/__down?bytes=... (values >= 100,000,000
	// return HTTP 403 Forbidden).
	cloudflareMaxDownloadQueryBytes = int64(100000000)
	// cloudflareSafeDownloadChunkBytes is the per-request chunk size used when
	// clamping oversized speed.cloudflare.com/__down queries during keep-alive looping.
	cloudflareSafeDownloadChunkBytes = int64(50 << 20)
)

// downloadRetryDelays bounds backoff retries for HTTP 429 and transient 403
// responses on shared egress IPs. Overridable in tests.
var downloadRetryDelays = []time.Duration{
	250 * time.Millisecond,
	600 * time.Millisecond,
}

func downloadRetryDelay(status int, retryAfterHeader string, attempt int, maxWait time.Duration) (time.Duration, bool) {
	maxAttempts := 0
	switch status {
	case http.StatusTooManyRequests:
		maxAttempts = len(downloadRetryDelays)
	case http.StatusForbidden:
		if len(downloadRetryDelays) > 0 {
			maxAttempts = 1
		}
	default:
		return 0, false
	}
	if attempt >= maxAttempts || maxWait <= 0 {
		return 0, false
	}
	delay := downloadRetryDelays[attempt]
	if status == http.StatusTooManyRequests && strings.TrimSpace(retryAfterHeader) != "" {
		if sec, err := strconv.Atoi(strings.TrimSpace(retryAfterHeader)); err == nil && sec > 0 {
			ra := time.Duration(sec) * time.Second
			if ra > delay {
				delay = ra
			}
		}
	}
	if delay > 2*time.Second {
		delay = 2 * time.Second
	}
	if delay >= maxWait {
		return 0, false
	}
	return delay, true
}

// normalizeDownloadURL clamps oversized speed.cloudflare.com/__down bytes
// queries (>= 100,000,000) down to 50 MiB so sustained keep-alive download
// tests succeed even with legacy or manually configured 100 MiB Cloudflare URLs.
func normalizeDownloadURL(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(u.Hostname(), "speed.cloudflare.com") {
		return rawURL
	}
	if strings.TrimRight(u.Path, "/") != "/__down" {
		return rawURL
	}
	q := u.Query()
	rawBytes := strings.TrimSpace(q.Get("bytes"))
	if rawBytes == "" {
		return rawURL
	}
	n, err := strconv.ParseInt(rawBytes, 10, 64)
	if err != nil || n < cloudflareMaxDownloadQueryBytes {
		return rawURL
	}
	q.Set("bytes", strconv.FormatInt(cloudflareSafeDownloadChunkBytes, 10))
	u.RawQuery = q.Encode()
	return u.String()
}

// uploadChunkBytes is the per-POST chunk size used by uploadItem; tests may
// lower it temporarily to verify multi-request chunked looping without
// transferring tens of megabytes.
var uploadChunkBytes int64 = defaultUploadChunkBytes

func clampSpeedThreads(n, fallback int) int {
	if n <= 0 {
		n = fallback
	}
	if n <= 0 {
		n = 1
	}
	if n > MaxSpeedThreads {
		n = MaxSpeedThreads
	}
	return n
}

// keepAliveClient returns an HTTP client derived from path.HTTPClient with
// HTTP keep-alive enabled and connection pool sized for the configured thread
// count so sustained bandwidth transfers reuse dialed node connections across
// sequential and concurrent requests while preserving all node-path invariants.
func keepAliveClient(path NodePath, timeout time.Duration, threads int) *http.Client {
	client := path.HTTPClient(timeout)
	if tr, ok := client.Transport.(*http.Transport); ok && tr != nil {
		cp := tr.Clone()
		cp.DisableKeepAlives = false
		pool := max(4, threads*2)
		if cp.MaxIdleConns < pool {
			cp.MaxIdleConns = pool
		}
		if cp.MaxIdleConnsPerHost < pool {
			cp.MaxIdleConnsPerHost = pool
		}
		if cp.MaxConnsPerHost == 0 || cp.MaxConnsPerHost < pool {
			cp.MaxConnsPerHost = pool
		}
		clientCopy := *client
		clientCopy.Transport = cp
		return &clientCopy
	}
	return client
}

// speedSampleInterval is the per-window sampling interval of both directions.
const speedSampleInterval = time.Second

// speedMeter accumulates bytes across one or more concurrent transfer
// goroutines on the injected clock and emits one aggregate sample for every
// completed 1s window. Every sample is the aggregate Mbps of the bytes
// transferred during that window only (not a running cumulative), so Peak is
// the best second and StdDev describes second-to-second variation. Average is
// total bytes / transfer duration, which is independent of window boundaries.
type speedMeter struct {
	mu        sync.Mutex
	direction model.Direction
	clock     Clock
	onRead    func(model.Direction, int64)
	maxBytes  int64
	deadline  time.Duration
	start     time.Time

	samples        []model.Sample
	total          int64
	reserved       int64
	windowSize     int64 // bytes in the current window
	next           time.Time
	lastRead       time.Time
	stopped        bool
	durationCapped bool
}

func newSpeedMeter(clock Clock, direction model.Direction, maxBytes int64, seconds int) *speedMeter {
	now := clock.Now()
	m := &speedMeter{
		direction: direction,
		clock:     clock,
		maxBytes:  maxBytes,
		deadline:  time.Duration(seconds) * speedSampleInterval,
		start:     now,
	}
	m.next = now.Add(speedSampleInterval)
	return m
}

func (m *speedMeter) resetStart() {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.clock.Now()
	m.start = now
	m.next = now.Add(speedSampleInterval)
	m.lastRead = time.Time{}
}

func (m *speedMeter) startTime() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.start
}

func (m *speedMeter) lastReadTime() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastRead
}

func (m *speedMeter) totalBytes() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.total
}

func (m *speedMeter) remainingReserved() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped || m.reserved >= m.maxBytes {
		return 0
	}
	return m.maxBytes - m.reserved
}

func (m *speedMeter) isStopped() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stopped
}

func (m *speedMeter) wasDurationCapped() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.durationCapped
}

// reserve atomically claims up to want bytes from the shared per-node byte cap.
func (m *speedMeter) reserve(want int64) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped || want <= 0 {
		return 0
	}
	rem := m.maxBytes - m.reserved
	if rem <= 0 {
		return 0
	}
	grant := min(want, rem)
	m.reserved += grant
	return grant
}

// release returns unused reserved bytes back to the shared cap.
func (m *speedMeter) release(unused int64) {
	if unused <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reserved -= unused
	if m.reserved < m.total {
		m.reserved = m.total
	}
}

// commit settles a prior reserve(reserved) with actual bytes transferred.
func (m *speedMeter) commit(reserved, actual int64) bool {
	m.mu.Lock()
	if reserved > actual {
		m.reserved -= (reserved - actual)
	} else if actual > reserved {
		m.reserved += (actual - reserved)
	}
	if m.reserved < m.total {
		m.reserved = m.total
	}
	var ok bool
	if actual > 0 {
		ok = m.addLocked(actual)
	} else {
		now := m.clock.Now()
		if now.Sub(m.start) >= m.deadline {
			m.durationCapped = true
			m.stopped = true
		}
		ok = !m.stopped && m.total < m.maxBytes
	}
	onRead := m.onRead
	dir := m.direction
	m.mu.Unlock()
	if onRead != nil && actual > 0 {
		onRead(dir, actual)
	}
	return ok
}

// addReserved records n bytes that were already accounted for in m.reserved
// (used by upload meteredReader).
func (m *speedMeter) addReserved(n int) bool {
	m.mu.Lock()
	ok := m.addLocked(int64(n))
	onRead := m.onRead
	dir := m.direction
	m.mu.Unlock()
	if onRead != nil && n > 0 {
		onRead(dir, int64(n))
	}
	return ok
}

// add records n bytes directly. It flushes completed windows and returns false
// when the total-byte or duration cap is reached (the caller must stop).
func (m *speedMeter) add(n int) bool {
	m.mu.Lock()
	ok := m.addLocked(int64(n))
	onRead := m.onRead
	dir := m.direction
	m.mu.Unlock()
	if onRead != nil && n > 0 {
		onRead(dir, int64(n))
	}
	return ok
}

func (m *speedMeter) addLocked(n int64) bool {
	now := m.clock.Now()
	m.total += n
	if n > 0 {
		m.lastRead = now
	}
	if m.reserved < m.total {
		m.reserved = m.total
	}
	m.windowSize += n
	for !now.Before(m.next) {
		m.samples = append(m.samples, model.Sample{Offset: m.next.Sub(m.start), Value: windowMbps(m.windowSize, speedSampleInterval)})
		m.windowSize = 0
		m.next = m.next.Add(speedSampleInterval)
		if m.next.Sub(m.start) > m.deadline {
			m.durationCapped = true
			m.stopped = true
			return false
		}
	}
	if m.total >= m.maxBytes {
		m.stopped = true
		return false
	}
	if now.Sub(m.start) >= m.deadline {
		m.durationCapped = true
		m.stopped = true
		return false
	}
	return true
}

func windowMbps(bytes int64, window time.Duration) float64 {
	if window <= 0 {
		return 0
	}
	return 8 * float64(bytes) / window.Seconds() / 1e6
}

// finish flushes the trailing partial window and computes statistics.
func (m *speedMeter) finish(elapsed time.Duration) (float64, model.Stats) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.clock.Now()
	if rem := now.Sub(m.start) - time.Duration(len(m.samples))*speedSampleInterval; rem > 0 && m.windowSize > 0 {
		m.samples = append(m.samples, model.Sample{Offset: now.Sub(m.start), Value: windowMbps(m.windowSize, rem)})
		m.windowSize = 0
	}
	if elapsed <= 0 {
		elapsed = time.Nanosecond
	}
	avg := 8 * float64(m.total) / elapsed.Seconds() / 1e6
	st := SampleStats(m.samples)
	st.Total = float64(m.total)
	return avg, st
}

func (m *speedMeter) samplesCopy() []model.Sample {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.samples) == 0 {
		return nil
	}
	out := make([]model.Sample, len(m.samples))
	copy(out, m.samples)
	return out
}

// SampleStats computes min/max/peak/mean/stddev over window samples.
func SampleStats(samples []model.Sample) model.Stats {
	var st model.Stats
	if len(samples) == 0 {
		return st
	}
	st.Count = len(samples)
	st.Min, st.Max = samples[0].Value, samples[0].Value
	var sum float64
	for _, s := range samples {
		if s.Value < st.Min {
			st.Min = s.Value
		}
		if s.Value > st.Max {
			st.Max = s.Value
		}
		sum += s.Value
	}
	st.Peak = st.Max
	st.Mean = sum / float64(len(samples))
	var sq float64
	for _, s := range samples {
		sq += (s.Value - st.Mean) * (s.Value - st.Mean)
	}
	st.StdDev = math.Sqrt(sq / float64(len(samples)))
	return st
}

var (
	errRedirectLimitReached = errors.New("download limit reached while following a redirect")
	errTransferByteCapped   = errors.New("transfer byte cap reached")
)

type workerOutcome struct {
	err            error
	httpStatus     int
	clean          bool
	durationCapped bool
}

// downloadItem streams the download target through the node across N concurrent
// goroutines sharing a single byte cap, duration cap and mutex-safe speedMeter.
// When multiple valid download targets are configured, invocations rotate across
// the pool and fail over to the next candidate if a target fails before any
// bytes are transferred.
// The measurement value is the aggregate average Mbps; Stats carries peak,
// min/max per-second samples and total bytes; Samples are the aggregate
// per-second observations.
func downloadItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	candidates := r.engine.speedTargets(PurposeDownload)
	if len(candidates) == 0 {
		return fail(r.base(item), model.OwnerBackend, "no download target configured")
	}
	if len(candidates) == 1 {
		return downloadWithTarget(ctx, r, item, candidates[0])
	}
	var last model.Measurement
	for _, target := range candidates {
		last = downloadWithTarget(ctx, r, item, target)
		if last.Status == model.StatusSuccess || last.PayloadBytes > 0 || last.FailureOwner != model.OwnerTarget || ctx.Err() != nil {
			return last
		}
	}
	return last
}

func downloadWithTarget(ctx context.Context, r *run, item model.TestItem, target *Target) (measurement model.Measurement) {
	maxBytes := target.SizeBytes
	if maxBytes <= 0 {
		maxBytes = DefaultDownloadBytes
	}
	if limits := r.engine.Config.PayloadLimit; limits != nil {
		maxBytes = min(maxBytes, limits.DownloadBytes)
	}
	if maxBytes <= 0 {
		return fail(r.base(item), model.OwnerInput, "download payload limit exhausted")
	}
	threads := clampSpeedThreads(r.engine.Config.DownloadThreads, DefaultDownloadThreads)
	duration := time.Duration(r.engine.Config.DownloadSeconds) * speedSampleInterval
	// Allow time for the node handshake and first response. Once headers
	// arrive on any thread, one sampling window covers all concurrent streams.
	setupTimeout := max(r.engine.Config.SingleTimeout, duration)
	reqCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timer := time.AfterFunc(setupTimeout, func() { cancel(context.DeadlineExceeded) })
	defer timer.Stop()
	headers := parseHeaderMap(target.HTTPHeader)
	client := keepAliveClient(r.path, setupTimeout+duration, threads)
	defer client.CloseIdleConnections()
	meter := newSpeedMeter(r.engine.Config.Clock, model.DirectionDownload, maxBytes, r.engine.Config.DownloadSeconds)
	meter.onRead = r.engine.Config.PayloadRead
	// net/http reads short redirect bodies before following them. Meter all
	// response reads at the transport boundary so every hop shares the limit.
	transport := client.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	dlTransport := &downloadTransport{
		transport: transport,
		meter:     meter,
		onFirstResponse: func() {
			if timer.Stop() {
				meter.resetStart()
				timer.Reset(duration)
			}
		},
		onCapReached: func(durationCap bool) {
			if durationCap {
				cancel(context.DeadlineExceeded)
			} else {
				cancel(errTransferByteCapped)
			}
		},
	}
	meteredClient := *client
	meteredClient.Transport = dlTransport
	defer func() {
		measurement.PayloadBytes = meter.totalBytes()
		measurement.Threads = threads
	}()

	reqURL := normalizeDownloadURL(target.URL)
	outcomes := make([]workerOutcome, threads)
	var wg sync.WaitGroup
	for i := 0; i < threads; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			outcomes[idx] = runDownloadWorker(ctx, reqCtx, r, &meteredClient, dlTransport, meter, reqURL, headers, maxBytes, duration, threads)
		}(i)
	}
	stopObservation := r.watchLoad(reqCtx, meter)
	wg.Wait()
	if stopObservation != nil {
		observation := stopObservation()
		defer func() { measurement.Diagnostic = observation }()
	}

	if ctx.Err() != nil {
		return transferError(r.base(item), ctx.Err(), model.DirectionDownload)
	}

	var (
		cleanWorkers   int
		durationCapped = meter.wasDurationCapped()
		firstErr       error
		firstStatus    int
	)
	for _, out := range outcomes {
		if out.clean {
			cleanWorkers++
		}
		if out.durationCapped {
			durationCapped = true
		}
		if out.httpStatus >= 400 && firstStatus == 0 {
			firstStatus = out.httpStatus
		}
		if out.err != nil && firstErr == nil {
			firstErr = out.err
		}
	}

	total := meter.totalBytes()
	if total >= maxBytes {
		durationCapped = false
	}

	// Single-thread parity: any non-retried 4xx/5xx or error aborts, EXCEPT when
	// valid transfer bytes were already observed before a subsequent chunk hit
	// HTTP 429/403 rate limiting on a shared exit.
	rateLimitedAfterData := false
	if threads == 1 {
		if firstStatus >= 400 {
			if total > 0 && (firstStatus == http.StatusTooManyRequests || firstStatus == http.StatusForbidden) {
				rateLimitedAfterData = true
			} else {
				m := fail(r.base(item), model.OwnerTarget, fmt.Sprintf("download target answered HTTP %d", firstStatus))
				if firstStatus == http.StatusTooManyRequests || firstStatus == http.StatusForbidden {
					m.Status = model.StatusRestricted
				}
				return m
			}
		}
		if firstErr != nil {
			return transferError(r.base(item), firstErr, model.DirectionDownload)
		}
	}

	if total == 0 {
		if firstStatus >= 400 {
			m := fail(r.base(item), model.OwnerTarget, fmt.Sprintf("download target answered HTTP %d", firstStatus))
			if firstStatus == http.StatusTooManyRequests || firstStatus == http.StatusForbidden {
				m.Status = model.StatusRestricted
			}
			return m
		}
		if !dlTransport.firstRespSeen.Load() && errors.Is(context.Cause(reqCtx), context.DeadlineExceeded) {
			m := transferError(r.base(item), context.DeadlineExceeded, model.DirectionDownload)
			m.Message = "download timed out waiting for response headers"
			return m
		}
		if firstErr != nil {
			return transferError(r.base(item), firstErr, model.DirectionDownload)
		}
		if reqCtx.Err() != nil {
			return transferError(r.base(item), context.Cause(reqCtx), model.DirectionDownload)
		}
		return fail(r.base(item), model.OwnerTarget, "download target returned no bytes")
	}

	// Multi-thread convergence: if at least one thread succeeded cleanly, hit
	// the byte/duration cap, or read valid bytes before subsequent HTTP 429/403
	// rate limiting, retain aggregate valid samples and bytes.
	if threads > 1 {
		if firstStatus == http.StatusTooManyRequests || firstStatus == http.StatusForbidden {
			if !durationCapped && total < maxBytes {
				rateLimitedAfterData = true
			}
		} else if cleanWorkers == 0 && !durationCapped && total < maxBytes {
			if firstStatus >= 400 {
				return fail(r.base(item), model.OwnerTarget, fmt.Sprintf("download target answered HTTP %d", firstStatus))
			}
			if firstErr != nil {
				return transferError(r.base(item), firstErr, model.DirectionDownload)
			}
		}
	}

	elapsed := r.engine.Config.Clock.Now().Sub(meter.startTime())
	if rateLimitedAfterData && !durationCapped {
		if lr := meter.lastReadTime(); !lr.IsZero() {
			if d := lr.Sub(meter.startTime()); d > 0 && d < elapsed {
				elapsed = d
			}
		}
	}
	avg, st := meter.finish(elapsed)
	m := okValue(r.base(item), avg)
	m.Samples = meter.samplesCopy()
	m.Stats = &st
	m.Message = speedNote(model.DirectionDownload, total, elapsed, threads)
	if durationCapped {
		m.Message += "; stopped at the duration cap"
	} else if rateLimitedAfterData {
		m.Message += fmt.Sprintf("; stopped after HTTP %d on subsequent request", firstStatus)
	}
	return m
}

func runDownloadWorker(
	ctx, reqCtx context.Context,
	r *run,
	meteredClient *http.Client,
	dlTransport *downloadTransport,
	meter *speedMeter,
	reqURL string,
	headers map[string]string,
	maxBytes int64,
	duration time.Duration,
	threads int,
) workerOutcome {
	var out workerOutcome
	setupBudget := max(r.engine.Config.SingleTimeout, duration)
	rateLimitRetries := 0
	lastRateLimitStatus := 0
	for {
		if ctx.Err() != nil {
			out.err = ctx.Err()
			return out
		}
		if meter.totalBytes() >= maxBytes || meter.remainingReserved() <= 0 {
			if meter.totalBytes() >= maxBytes {
				out.clean = true
			}
			return out
		}
		durationReached := dlTransport.firstRespSeen.Load() && r.engine.Config.Clock.Now().Sub(meter.startTime()) >= duration
		if dlTransport.stopped.Load() || reqCtx.Err() != nil || durationReached {
			if meter.totalBytes() > 0 {
				if !errors.Is(context.Cause(reqCtx), errTransferByteCapped) && meter.totalBytes() < maxBytes {
					out.durationCapped = true
				}
				out.clean = true
			} else if lastRateLimitStatus != 0 {
				out.httpStatus = lastRateLimitStatus
			} else if reqCtx.Err() != nil {
				out.err = context.Cause(reqCtx)
			}
			return out
		}
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, reqURL, nil)
		if err != nil {
			out.err = err
			return out
		}
		req.Header.Set("User-Agent", defaultUserAgent)
		for name, value := range headers {
			req.Header.Set(name, value)
		}
		req.Header.Set("Accept-Encoding", "identity")

		before := meter.totalBytes()
		resp, err := meteredClient.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				out.err = ctx.Err()
				return out
			}
			if errors.Is(err, errRedirectLimitReached) {
				if before > 0 {
					if meter.totalBytes() < maxBytes {
						out.durationCapped = true
					}
					out.clean = true
					return out
				}
				out.err = err
				return out
			}
			if errors.Is(context.Cause(reqCtx), errTransferByteCapped) {
				out.clean = true
				return out
			}
			if meter.totalBytes() > 0 && errors.Is(context.Cause(reqCtx), context.DeadlineExceeded) {
				if meter.totalBytes() < maxBytes {
					out.durationCapped = true
				}
				out.clean = true
				return out
			}
			if !dlTransport.firstRespSeen.Load() && errors.Is(context.Cause(reqCtx), context.DeadlineExceeded) {
				if lastRateLimitStatus != 0 {
					out.httpStatus = lastRateLimitStatus
					return out
				}
				out.err = context.DeadlineExceeded
				return out
			}
			out.err = err
			return out
		}
		if resp.StatusCode >= 400 {
			retryAfter := resp.Header.Get("Retry-After")
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden {
				lastRateLimitStatus = resp.StatusCode
				var maxWait time.Duration
				if dlTransport.firstRespSeen.Load() {
					rem := duration - r.engine.Config.Clock.Now().Sub(meter.startTime())
					if rateLimitRetries == 0 && rem > 200*time.Millisecond {
						maxWait = rem / 2
					}
				} else {
					maxWait = setupBudget / 2
					if dl, ok := ctx.Deadline(); ok {
						if rem := time.Until(dl) / 2; rem < maxWait {
							maxWait = rem
						}
					}
				}
				if delay, ok := downloadRetryDelay(resp.StatusCode, retryAfter, rateLimitRetries, maxWait); ok {
					rateLimitRetries++
					timer := time.NewTimer(delay)
					select {
					case <-ctx.Done():
						timer.Stop()
						out.err = ctx.Err()
						return out
					case <-reqCtx.Done():
						timer.Stop()
						if meter.totalBytes() > 0 {
							if !errors.Is(context.Cause(reqCtx), errTransferByteCapped) && meter.totalBytes() < maxBytes {
								out.durationCapped = true
							}
							out.clean = true
						} else {
							out.httpStatus = resp.StatusCode
						}
						return out
					case <-timer.C:
					}
					continue
				}
			}
			out.httpStatus = resp.StatusCode
			return out
		}
		bodyBytes, copyErr := io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if copyErr != nil {
			if ctx.Err() != nil {
				out.err = ctx.Err()
				return out
			}
			if errors.Is(context.Cause(reqCtx), errTransferByteCapped) {
				out.clean = true
				return out
			}
			if meter.totalBytes() > 0 && (dlTransport.stopped.Load() || errors.Is(context.Cause(reqCtx), context.DeadlineExceeded)) {
				if meter.totalBytes() < maxBytes {
					out.durationCapped = true
				}
				out.clean = true
				return out
			}
			if cause := context.Cause(reqCtx); cause != nil {
				copyErr = cause
			}
			out.err = copyErr
			return out
		}
		if bodyBytes == 0 {
			// Guard against tight infinite loops when a target returns an empty body.
			if meter.totalBytes() > 0 && (out.clean || threads > 1) {
				return out
			}
			return out
		}
		rateLimitRetries = 0
		out.clean = true
		if meter.totalBytes() >= maxBytes || meter.remainingReserved() <= 0 {
			return out
		}
		if dlTransport.stopped.Load() || reqCtx.Err() != nil || r.engine.Config.Clock.Now().Sub(meter.startTime()) >= duration {
			if meter.totalBytes() < maxBytes {
				out.durationCapped = true
			}
			return out
		}
	}
}

type downloadTransport struct {
	transport       http.RoundTripper
	meter           *speedMeter
	stopped         atomic.Bool
	firstRespOnce   sync.Once
	firstRespSeen   atomic.Bool
	onFirstResponse func()
	onCapReached    func(durationCap bool)
}

func (t *downloadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.stopped.Load() {
		return nil, errRedirectLimitReached
	}
	resp, err := t.transport.RoundTrip(req)
	if err == nil && resp.Body != nil && resp.StatusCode < 400 {
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if t.onFirstResponse != nil {
				t.firstRespOnce.Do(func() {
					t.firstRespSeen.Store(true)
					t.onFirstResponse()
				})
			} else {
				t.firstRespSeen.Store(true)
			}
		}
		resp.Body = &downloadBody{ReadCloser: resp.Body, chain: t}
	}
	return resp, err
}

type downloadBody struct {
	io.ReadCloser
	chain *downloadTransport
}

func (b *downloadBody) Read(p []byte) (int, error) {
	t := b.chain
	if t.stopped.Load() {
		return 0, io.EOF
	}
	grant := t.meter.reserve(int64(len(p)))
	if grant <= 0 {
		if t.meter.totalBytes() >= t.meter.maxBytes || t.meter.isStopped() {
			t.stopped.Store(true)
			if t.onCapReached != nil {
				t.onCapReached(t.meter.wasDurationCapped())
			}
		}
		return 0, io.EOF
	}
	n, err := b.ReadCloser.Read(p[:grant])
	if !t.meter.commit(grant, int64(n)) {
		t.stopped.Store(true)
		if t.onCapReached != nil {
			t.onCapReached(t.meter.wasDurationCapped())
		}
	}
	return n, err
}

// uploadItem sends deterministic bytes to the upload target through the node
// across N concurrent goroutines looping keep-alive chunked HTTP POST requests
// (up to uploadChunkBytes per request) until the configured UploadSeconds
// duration expires or the shared per-node byte/quota cap is reached.
// When multiple valid upload targets are configured, invocations rotate across
// the pool and fail over to the next candidate if a target fails before any
// bytes are transferred.
func uploadItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	candidates := r.engine.speedTargets(PurposeUpload)
	if len(candidates) == 0 {
		return fail(r.base(item), model.OwnerBackend, "no upload target configured")
	}
	if len(candidates) == 1 {
		return uploadWithTarget(ctx, r, item, candidates[0])
	}
	var last model.Measurement
	for _, target := range candidates {
		last = uploadWithTarget(ctx, r, item, target)
		if last.Status == model.StatusSuccess || last.PayloadBytes > 0 || last.FailureOwner != model.OwnerTarget || ctx.Err() != nil {
			return last
		}
	}
	return last
}

func uploadWithTarget(ctx context.Context, r *run, item model.TestItem, target *Target) (measurement model.Measurement) {
	maxBytes := target.SizeBytes
	if maxBytes <= 0 {
		maxBytes = DefaultUploadBytes
	}
	if limits := r.engine.Config.PayloadLimit; limits != nil {
		maxBytes = min(maxBytes, limits.UploadBytes)
	}
	if maxBytes <= 0 {
		return fail(r.base(item), model.OwnerInput, "upload payload limit exhausted")
	}
	threads := clampSpeedThreads(r.engine.Config.UploadThreads, DefaultUploadThreads)
	duration := time.Duration(r.engine.Config.UploadSeconds) * speedSampleInterval
	meter := newSpeedMeter(r.engine.Config.Clock, model.DirectionUpload, maxBytes, r.engine.Config.UploadSeconds)
	meter.onRead = r.engine.Config.PayloadRead
	defer func() {
		measurement.PayloadBytes = meter.totalBytes()
		measurement.Threads = threads
	}()
	// The duration cap must interrupt a slow peer too, so it is enforced by
	// the request context and not only by the meter's byte counter.
	reqCtx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	headers := parseHeaderMap(target.HTTPHeader)
	client := keepAliveClient(r.path, transferTimeout(r.engine.Config.UploadSeconds), threads)
	defer client.CloseIdleConnections()

	reqChunk := uploadChunkBytes
	if threads > 1 {
		reqChunk = min(uploadChunkBytes, max(int64(1), maxBytes/int64(threads)))
	}

	outcomes := make([]workerOutcome, threads)
	var wg sync.WaitGroup
	for i := 0; i < threads; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			outcomes[idx] = runUploadWorker(ctx, reqCtx, r, client, meter, target.URL, headers, duration, reqChunk)
		}(i)
	}
	stopObservation := r.watchLoad(reqCtx, meter)
	wg.Wait()
	if stopObservation != nil {
		observation := stopObservation()
		defer func() { measurement.Diagnostic = observation }()
	}

	var (
		cleanWorkers   int
		durationCapped = meter.wasDurationCapped()
		firstErr       error
		firstStatus    int
	)
	for _, out := range outcomes {
		if out.clean {
			cleanWorkers++
		}
		if out.durationCapped {
			durationCapped = true
		}
		if out.httpStatus >= 400 && firstStatus == 0 {
			firstStatus = out.httpStatus
		}
		if out.err != nil && firstErr == nil {
			firstErr = out.err
		}
	}

	total := meter.totalBytes()
	if total >= maxBytes {
		durationCapped = false
	}

	if threads == 1 && firstStatus >= 400 {
		elapsed := r.engine.Config.Clock.Now().Sub(meter.startTime())
		_, st := meter.finish(elapsed)
		m := r.base(item)
		m.Status = model.StatusRestricted
		m.FailureOwner = model.OwnerTarget
		m.HasValue = false
		m.Value = 0
		m.Samples = meter.samplesCopy()
		m.Stats = &st
		m.PayloadBytes = total
		m.Message = speedNote(model.DirectionUpload, total, elapsed, threads) + fmt.Sprintf("; upload target answered HTTP %d", firstStatus)
		return m
	}

	if total == 0 {
		if firstStatus >= 400 {
			elapsed := r.engine.Config.Clock.Now().Sub(meter.startTime())
			_, st := meter.finish(elapsed)
			m := r.base(item)
			m.Status = model.StatusRestricted
			m.FailureOwner = model.OwnerTarget
			m.HasValue = false
			m.Value = 0
			m.Samples = meter.samplesCopy()
			m.Stats = &st
			m.PayloadBytes = 0
			m.Message = speedNote(model.DirectionUpload, 0, elapsed, threads) + fmt.Sprintf("; upload target answered HTTP %d", firstStatus)
			return m
		}
		if firstErr != nil {
			return transferError(r.base(item), firstErr, model.DirectionUpload)
		}
		if reqCtx.Err() != nil {
			return transferError(r.base(item), reqCtx.Err(), model.DirectionUpload)
		}
		return fail(r.base(item), model.OwnerTarget, "upload transferred no bytes")
	}

	elapsed := r.engine.Config.Clock.Now().Sub(meter.startTime())
	avg, st := meter.finish(elapsed)
	m := okValue(r.base(item), avg)
	m.Samples = meter.samplesCopy()
	m.Stats = &st
	m.PayloadBytes = total
	m.Message = speedNote(model.DirectionUpload, total, elapsed, threads)

	switch {
	case ctx.Err() != nil:
		// The task context (cancel or task deadline) ended the upload, not the
		// per-transfer duration cap.
		m = transferError(m, ctx.Err(), model.DirectionUpload)
	case threads > 1 && cleanWorkers == 0 && firstStatus >= 400:
		m.Status = model.StatusRestricted
		m.FailureOwner = model.OwnerTarget
		m.HasValue = false
		m.Value = 0
		m.Message = speedNote(model.DirectionUpload, total, elapsed, threads) + fmt.Sprintf("; upload target answered HTTP %d", firstStatus)
	case durationCapped:
		m.Message += "; stopped at the duration cap"
	case threads == 1 && firstErr != nil:
		m = transferError(m, firstErr, model.DirectionUpload)
	case threads > 1 && cleanWorkers == 0 && firstErr != nil:
		m = transferError(m, firstErr, model.DirectionUpload)
	}
	return m
}

func runUploadWorker(
	ctx, reqCtx context.Context,
	r *run,
	client *http.Client,
	meter *speedMeter,
	targetURL string,
	headers map[string]string,
	duration time.Duration,
	reqChunk int64,
) workerOutcome {
	var out workerOutcome
	for {
		if ctx.Err() != nil {
			out.err = ctx.Err()
			return out
		}
		if reqCtx.Err() != nil || meter.wasDurationCapped() || r.engine.Config.Clock.Now().Sub(meter.startTime()) >= duration {
			out.durationCapped = true
			out.clean = true
			return out
		}
		chunk := meter.reserve(reqChunk)
		if chunk <= 0 {
			return out
		}
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, targetURL, nil)
		if err != nil {
			meter.release(chunk)
			out.err = err
			return out
		}
		body := &meteredReader{meter: meter, reader: &bodyGenerator{remaining: chunk, seed: uploadPattern}}
		req.Body = body
		req.ContentLength = chunk
		req.Header.Set("User-Agent", defaultUserAgent)
		req.Header.Set("Content-Type", "application/octet-stream")
		for name, value := range headers {
			req.Header.Set(name, value)
		}

		var statusCode int
		resp, err := client.Do(req)
		if err == nil {
			statusCode = resp.StatusCode
			// Drain small response bodies so http.Transport can reuse the
			// keep-alive connection for subsequent upload chunks.
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
		}
		// RoundTripper may close/read the request body after Do returns.
		// Seal the reader and release any unconsumed reservation before
		// inspecting meter state or starting the next chunk.
		_ = body.Close()

		if statusCode >= 400 {
			out.httpStatus = statusCode
			return out
		}
		if ctx.Err() != nil {
			out.err = ctx.Err()
			return out
		}
		if body.isCapped() {
			out.durationCapped = true
			out.clean = true
			return out
		}
		if err != nil {
			if errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
				out.durationCapped = true
				out.clean = true
				return out
			}
			out.err = err
			return out
		}
		if body.sentBytes() == 0 {
			// Guard against tight infinite loops when a target answers 2xx
			// without consuming any request body bytes.
			return out
		}
		out.clean = true
		if meter.remainingReserved() <= 0 {
			return out
		}
		if reqCtx.Err() != nil || meter.wasDurationCapped() || r.engine.Config.Clock.Now().Sub(meter.startTime()) >= duration {
			out.durationCapped = true
			return out
		}
	}
}

func speedNote(direction model.Direction, bytes int64, elapsed time.Duration, threads int) string {
	note := fmt.Sprintf("direction=%s unit=Mbps total_bytes=%d elapsed=%s", direction, bytes, elapsed.Round(time.Millisecond))
	if threads > 1 {
		note += fmt.Sprintf(" threads=%d", threads)
	}
	return note
}

// meteredReader counts sent bytes and ends the stream at the meter cap. The
// byte cap is reached exactly when the generated body is exhausted (normal
// EOF, so the target still answers); the duration cap ends the stream early
// with errTransferCapped so the transport stops instead of waiting.
type meteredReader struct {
	meter  *speedMeter
	reader *bodyGenerator
	capped bool
	sent   int64
	mu     sync.Mutex
	closed bool
}

func (m *meteredReader) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	unused := m.reader.remaining
	m.reader.remaining = 0
	m.mu.Unlock()
	if unused > 0 {
		m.meter.release(unused)
	}
	return nil
}

func (m *meteredReader) isCapped() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.capped
}

func (m *meteredReader) sentBytes() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sent
}

func (m *meteredReader) Read(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return 0, io.ErrClosedPipe
	}
	if m.capped {
		return 0, errTransferCapped
	}
	n, err := m.reader.Read(p)
	if n > 0 {
		m.sent += int64(n)
		if !m.meter.addReserved(n) && m.reader.remaining > 0 {
			// The meter stopped before the body was exhausted: the duration cap
			// fired. Return this read's bytes, then abort the next read.
			m.capped = true
		}
	}
	return n, err
}

// errTransferCapped ends an upload body at the duration cap; the measurement
// still keeps the bytes already transferred.
var errTransferCapped = errors.New("transfer duration cap reached")

func transferError(base model.Measurement, err error, direction model.Direction) model.Measurement {
	switch {
	case isNodeError(err):
		return fail(base, model.OwnerNode, string(direction)+" failed to dial through the node: "+err.Error())
	case isDeadline(err):
		m := fail(base, model.OwnerBackend, string(direction)+" did not finish before its deadline: "+err.Error())
		m.Status = model.StatusTimeout
		return m
	default:
		m := fail(base, model.OwnerTarget, string(direction)+" transfer failed after connecting: "+err.Error())
		m.Status = model.StatusFailed
		return m
	}
}

func isDeadline(err error) bool {
	if err == nil {
		return false
	}
	if t, ok := err.(interface{ Timeout() bool }); ok && t.Timeout() {
		return true
	}
	text := err.Error()
	return strings.Contains(text, "deadline exceeded") || strings.Contains(text, "timeout")
}

func transferTimeout(seconds int) time.Duration {
	return time.Duration(seconds+1)*time.Second + 10*time.Second
}

func parseHeaderMap(raw string) map[string]string {
	out := map[string]string{}
	for _, pair := range parseHeaders(raw) {
		out[pair[0]] = pair[1]
	}
	return out
}
