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

// keepAliveClient returns an HTTP client derived from path.HTTPClient with
// HTTP keep-alive enabled so sustained bandwidth transfers reuse the dialed
// node connection across sequential requests while preserving all node-path
// dialing and proxy invariants.
func keepAliveClient(path NodePath, timeout time.Duration) *http.Client {
	client := path.HTTPClient(timeout)
	if tr, ok := client.Transport.(*http.Transport); ok && tr != nil {
		cp := tr.Clone()
		cp.DisableKeepAlives = false
		if cp.MaxIdleConns == 0 {
			cp.MaxIdleConns = 4
		}
		if cp.MaxIdleConnsPerHost == 0 {
			cp.MaxIdleConnsPerHost = 2
		}
		clientCopy := *client
		clientCopy.Transport = cp
		return &clientCopy
	}
	return client
}

// speedSampleInterval is the per-window sampling interval of both directions.
const speedSampleInterval = time.Second

// speedMeter accumulates bytes on the injected clock and emits one sample
// for every completed 1s window. Every sample is the Mbps of the bytes
// transferred during that window only (not a running cumulative), so Peak is
// the best second and StdDev describes second-to-second variation. Average is
// total bytes / transfer duration, which is independent of window boundaries.
type speedMeter struct {
	direction model.Direction
	clock     Clock
	onRead    func(model.Direction, int64)
	maxBytes  int64
	deadline  time.Duration
	start     time.Time

	samples    []model.Sample
	total      int64
	windowSize int64 // bytes in the current window
	next       time.Time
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

// add records n bytes. It flushes completed windows and returns false when
// the total-byte or duration cap is reached (the caller must stop).
func (m *speedMeter) add(n int) bool {
	now := m.clock.Now()
	m.total += int64(n)
	if m.onRead != nil {
		m.onRead(m.direction, int64(n))
	}
	m.windowSize += int64(n)
	for !now.Before(m.next) {
		m.samples = append(m.samples, model.Sample{Offset: m.next.Sub(m.start), Value: windowMbps(m.windowSize, speedSampleInterval)})
		m.windowSize = 0
		m.next = m.next.Add(speedSampleInterval)
		if m.next.Sub(m.start) > m.deadline {
			return false
		}
	}
	return m.total < m.maxBytes && now.Sub(m.start) < m.deadline
}

func windowMbps(bytes int64, window time.Duration) float64 {
	if window <= 0 {
		return 0
	}
	return 8 * float64(bytes) / window.Seconds() / 1e6
}

// finish flushes the trailing partial window and computes statistics.
func (m *speedMeter) finish(elapsed time.Duration) (float64, model.Stats) {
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

// downloadItem streams the download target through the node, looping keep-alive
// HTTP GET requests until the configured DownloadSeconds duration expires or an
// explicit byte/quota cap is reached. The measurement value is the average Mbps;
// Stats carries peak, min/max per-second samples and total bytes; Samples are
// the per-second observations.
func downloadItem(ctx context.Context, r *run, item model.TestItem) (measurement model.Measurement) {
	target := r.engine.target(PurposeDownload)
	if target == nil {
		return fail(r.base(item), model.OwnerBackend, "no download target configured")
	}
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
	duration := time.Duration(r.engine.Config.DownloadSeconds) * speedSampleInterval
	// Allow time for the node handshake and first response. Once headers
	// arrive, one sampling window covers the body and all subsequent GETs.
	setupTimeout := max(r.engine.Config.SingleTimeout, duration)
	reqCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timer := time.AfterFunc(setupTimeout, func() { cancel(context.DeadlineExceeded) })
	defer timer.Stop()
	headers := parseHeaderMap(target.HTTPHeader)
	client := keepAliveClient(r.path, setupTimeout+duration)
	defer client.CloseIdleConnections()
	meter := newSpeedMeter(r.engine.Config.Clock, model.DirectionDownload, maxBytes, r.engine.Config.DownloadSeconds)
	meter.onRead = r.engine.Config.PayloadRead
	// net/http reads short redirect bodies before following them. Meter all
	// response reads at the transport boundary so every hop shares the limit.
	transport := client.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	dlTransport := &downloadTransport{transport: transport, meter: meter, onFirstResponse: func() {
		if timer.Stop() {
			meter.start = meter.clock.Now()
			meter.next = meter.start.Add(speedSampleInterval)
			timer.Reset(duration)
		}
	}}
	meteredClient := *client
	meteredClient.Transport = dlTransport
	defer func() { measurement.PayloadBytes = meter.total }()

	reqURL := normalizeDownloadURL(target.URL)
	var durationCapped bool
	for {
		if ctx.Err() != nil {
			return transferError(r.base(item), ctx.Err(), model.DirectionDownload)
		}
		if meter.total >= maxBytes {
			break
		}
		if dlTransport.stopped || reqCtx.Err() != nil || r.engine.Config.Clock.Now().Sub(meter.start) >= duration {
			durationCapped = true
			break
		}
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, reqURL, nil)
		if err != nil {
			return fail(r.base(item), model.OwnerInput, err.Error())
		}
		req.Header.Set("User-Agent", defaultUserAgent)
		for name, value := range headers {
			req.Header.Set(name, value)
		}
		req.Header.Set("Accept-Encoding", "identity")

		before := meter.total
		resp, err := meteredClient.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return transferError(r.base(item), ctx.Err(), model.DirectionDownload)
			}
			if errors.Is(err, errRedirectLimitReached) {
				if before > 0 {
					if meter.total < maxBytes {
						durationCapped = true
					}
					break
				}
				return transferError(r.base(item), err, model.DirectionDownload)
			}
			if meter.total > 0 && errors.Is(context.Cause(reqCtx), context.DeadlineExceeded) {
				if meter.total < maxBytes {
					durationCapped = true
				}
				break
			}
			if dlTransport.onFirstResponse != nil && errors.Is(context.Cause(reqCtx), context.DeadlineExceeded) {
				m := transferError(r.base(item), context.DeadlineExceeded, model.DirectionDownload)
				m.Message = "download timed out waiting for response headers"
				return m
			}
			return transferError(r.base(item), err, model.DirectionDownload)
		}
		if resp.StatusCode >= 400 {
			_ = resp.Body.Close()
			m := fail(r.base(item), model.OwnerTarget, fmt.Sprintf("download target answered HTTP %d", resp.StatusCode))
			if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden {
				m.Status = model.StatusRestricted
			}
			return m
		}
		_, copyErr := io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if copyErr != nil {
			if ctx.Err() != nil {
				return transferError(r.base(item), ctx.Err(), model.DirectionDownload)
			}
			if meter.total > 0 && (dlTransport.stopped || errors.Is(context.Cause(reqCtx), context.DeadlineExceeded)) {
				if meter.total < maxBytes {
					durationCapped = true
				}
				break
			}
			if cause := context.Cause(reqCtx); cause != nil {
				copyErr = cause
			}
			return transferError(r.base(item), copyErr, model.DirectionDownload)
		}
		if meter.total == before {
			// Guard against tight infinite loops when a target returns an empty body.
			if meter.total == 0 {
				return fail(r.base(item), model.OwnerTarget, "download target returned no bytes")
			}
			break
		}
		if meter.total >= maxBytes {
			break
		}
		if dlTransport.stopped || reqCtx.Err() != nil || r.engine.Config.Clock.Now().Sub(meter.start) >= duration {
			durationCapped = true
			break
		}
	}
	if meter.total == 0 {
		if reqCtx.Err() != nil {
			return transferError(r.base(item), context.Cause(reqCtx), model.DirectionDownload)
		}
		return fail(r.base(item), model.OwnerTarget, "download target returned no bytes")
	}
	elapsed := r.engine.Config.Clock.Now().Sub(meter.start)
	avg, st := meter.finish(elapsed)
	m := okValue(r.base(item), avg)
	m.Samples = meter.samples
	m.Stats = &st
	m.Message = speedNote(model.DirectionDownload, meter.total, elapsed)
	if durationCapped {
		m.Message += "; stopped at the duration cap"
	}
	return m
}

var errRedirectLimitReached = errors.New("download limit reached while following a redirect")

type downloadTransport struct {
	transport       http.RoundTripper
	meter           *speedMeter
	stopped         bool
	onFirstResponse func()
}

func (t *downloadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.stopped {
		return nil, errRedirectLimitReached
	}
	resp, err := t.transport.RoundTrip(req)
	if err == nil && resp.Body != nil {
		if t.onFirstResponse != nil {
			t.onFirstResponse()
			t.onFirstResponse = nil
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
	if t.stopped {
		return 0, io.EOF
	}
	rem := t.meter.maxBytes - t.meter.total
	if rem <= 0 {
		t.stopped = true
		return 0, io.EOF
	}
	p = p[:min(int64(len(p)), rem)]
	n, err := b.ReadCloser.Read(p)
	if n > 0 && !t.meter.add(n) {
		t.stopped = true
	}
	return n, err
}

// uploadItem sends deterministic bytes to the upload target through the node,
// looping keep-alive chunked HTTP POST requests (up to uploadChunkBytes per
// request) until the configured UploadSeconds duration expires or an explicit
// byte/quota cap is reached.
func uploadItem(ctx context.Context, r *run, item model.TestItem) (measurement model.Measurement) {
	target := r.engine.target(PurposeUpload)
	if target == nil {
		return fail(r.base(item), model.OwnerBackend, "no upload target configured")
	}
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
	duration := time.Duration(r.engine.Config.UploadSeconds) * speedSampleInterval
	meter := newSpeedMeter(r.engine.Config.Clock, model.DirectionUpload, maxBytes, r.engine.Config.UploadSeconds)
	meter.onRead = r.engine.Config.PayloadRead
	defer func() { measurement.PayloadBytes = meter.total }()
	// The duration cap must interrupt a slow peer too, so it is enforced by
	// the request context and not only by the meter's byte counter.
	reqCtx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	headers := parseHeaderMap(target.HTTPHeader)
	client := keepAliveClient(r.path, transferTimeout(r.engine.Config.UploadSeconds))
	defer client.CloseIdleConnections()

	var (
		durationCapped bool
		lastErr        error
		lastStatus     int
	)
	for {
		if ctx.Err() != nil {
			lastErr = ctx.Err()
			break
		}
		remaining := maxBytes - meter.total
		if remaining <= 0 {
			break
		}
		if reqCtx.Err() != nil || r.engine.Config.Clock.Now().Sub(meter.start) >= duration {
			durationCapped = true
			break
		}
		chunk := min(remaining, uploadChunkBytes)
		req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, target.URL, nil)
		if err != nil {
			return fail(r.base(item), model.OwnerInput, err.Error())
		}
		body := &meteredReader{meter: meter, reader: &bodyGenerator{remaining: chunk, seed: uploadPattern}}
		req.Body = body
		req.ContentLength = chunk
		req.Header.Set("User-Agent", defaultUserAgent)
		req.Header.Set("Content-Type", "application/octet-stream")
		for name, value := range headers {
			req.Header.Set(name, value)
		}

		before := meter.total
		resp, err := client.Do(req)
		if err == nil {
			lastStatus = resp.StatusCode
			// Drain small response bodies so http.Transport can reuse the
			// keep-alive connection for subsequent upload chunks.
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			_ = resp.Body.Close()
		}
		// RoundTripper may close/read the request body after Do returns.
		// Seal the reader before inspecting meter.total or starting the next chunk.
		_ = body.Close()

		if lastStatus >= 400 {
			break
		}
		if ctx.Err() != nil {
			lastErr = ctx.Err()
			break
		}
		if body.capped {
			durationCapped = true
			break
		}
		if err != nil {
			if errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
				durationCapped = true
				break
			}
			lastErr = err
			break
		}
		if meter.total == before {
			// Guard against tight infinite loops when a target answers 2xx
			// without consuming any request body bytes.
			if meter.total == 0 {
				return fail(r.base(item), model.OwnerTarget, "upload transferred no bytes")
			}
			break
		}
		if meter.total >= maxBytes {
			break
		}
		if reqCtx.Err() != nil || r.engine.Config.Clock.Now().Sub(meter.start) >= duration {
			durationCapped = true
			break
		}
	}
	if lastStatus >= 400 {
		elapsed := r.engine.Config.Clock.Now().Sub(meter.start)
		_, st := meter.finish(elapsed)
		m := r.base(item)
		m.Status = model.StatusRestricted
		m.FailureOwner = model.OwnerTarget
		m.HasValue = false
		m.Value = 0
		m.Samples = meter.samples
		m.Stats = &st
		m.PayloadBytes = meter.total
		m.Message = speedNote(model.DirectionUpload, meter.total, elapsed) + fmt.Sprintf("; upload target answered HTTP %d", lastStatus)
		return m
	}
	if meter.total == 0 {
		if lastErr != nil {
			return transferError(r.base(item), lastErr, model.DirectionUpload)
		}
		if reqCtx.Err() != nil {
			return transferError(r.base(item), reqCtx.Err(), model.DirectionUpload)
		}
		return fail(r.base(item), model.OwnerTarget, "upload transferred no bytes")
	}
	elapsed := r.engine.Config.Clock.Now().Sub(meter.start)
	avg, st := meter.finish(elapsed)
	m := okValue(r.base(item), avg)
	m.Samples = meter.samples
	m.Stats = &st
	m.PayloadBytes = meter.total
	m.Message = speedNote(model.DirectionUpload, meter.total, elapsed)
	switch {
	case lastErr != nil && ctx.Err() != nil:
		// The task context (cancel or task deadline) ended the upload, not the
		// per-transfer duration cap.
		m = transferError(m, ctx.Err(), model.DirectionUpload)
	case durationCapped:
		m.Message += "; stopped at the duration cap"
	case lastErr != nil:
		m = transferError(m, lastErr, model.DirectionUpload)
	}
	return m
}

func speedNote(direction model.Direction, bytes int64, elapsed time.Duration) string {
	return fmt.Sprintf("direction=%s unit=Mbps total_bytes=%d elapsed=%s", direction, bytes, elapsed.Round(time.Millisecond))
}

// meteredReader counts sent bytes and ends the stream at the meter cap. The
// byte cap is reached exactly when the generated body is exhausted (normal
// EOF, so the target still answers); the duration cap ends the stream early
// with errTransferCapped so the transport stops instead of waiting.
type meteredReader struct {
	meter  *speedMeter
	reader *bodyGenerator
	capped bool
	mu     sync.Mutex
	closed bool
}

func (m *meteredReader) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	return nil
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
	if n > 0 && !m.meter.add(n) && m.reader.remaining > 0 {
		// The meter stopped before the body was exhausted: the duration cap
		// fired. Return this read's bytes, then abort the next read.
		m.capped = true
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
