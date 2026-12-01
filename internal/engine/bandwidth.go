package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

// Default byte caps when a target does not set SizeBytes.
const (
	DefaultDownloadBytes = 200 << 20
	DefaultUploadBytes   = 50 << 20
)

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
	st := statsOfSamples(m.samples)
	st.Total = float64(m.total)
	return avg, st
}

// statsOfSamples computes min/max/peak/mean/stddev over window samples.
func statsOfSamples(samples []model.Sample) model.Stats {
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

// downloadItem streams the download target through the node. The measurement
// value is the average Mbps; Stats carries peak, min/max per-second samples
// and the total bytes; Samples are the per-second observations.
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.URL, nil)
	if err != nil {
		return fail(r.base(item), model.OwnerInput, err.Error())
	}
	for name, value := range parseHeaderMap(target.HTTPHeader) {
		req.Header.Set(name, value)
	}
	client := r.path.HTTPClient(transferTimeout(r.engine.Config.DownloadSeconds))
	defer client.CloseIdleConnections()
	meter := newSpeedMeter(r.engine.Config.Clock, model.DirectionDownload, maxBytes, r.engine.Config.DownloadSeconds)
	meter.onRead = r.engine.Config.PayloadRead
	req.Header.Set("Accept-Encoding", "identity")
	// net/http reads short redirect bodies before following them. Meter all
	// response reads at the transport boundary so every hop shares the limit.
	transport := client.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	meteredClient := *client
	meteredClient.Transport = &downloadTransport{transport: transport, meter: meter}
	defer func() { measurement.PayloadBytes = meter.total }()
	resp, err := meteredClient.Do(req)
	if err != nil {
		return transferError(r.base(item), err, model.DirectionDownload)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		m := fail(r.base(item), model.OwnerTarget, fmt.Sprintf("download target answered HTTP %d", resp.StatusCode))
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden {
			m.Status = model.StatusRestricted
		}
		return m
	}
	before := meter.total
	if _, err = io.Copy(io.Discard, resp.Body); err != nil {
		return transferError(r.base(item), err, model.DirectionDownload)
	}
	elapsed := r.engine.Config.Clock.Now().Sub(meter.start)
	avg, st := meter.finish(elapsed)
	if meter.total == before {
		return fail(r.base(item), model.OwnerTarget, "download target returned no bytes")
	}
	m := okValue(r.base(item), avg)
	m.Samples = meter.samples
	m.Stats = &st
	m.Message = speedNote(model.DirectionDownload, meter.total, elapsed)
	return m
}

type downloadTransport struct {
	transport http.RoundTripper
	meter     *speedMeter
	stopped   bool
}

func (t *downloadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.stopped {
		return nil, errors.New("download limit reached while following a redirect")
	}
	resp, err := t.transport.RoundTrip(req)
	if err == nil && resp.Body != nil {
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
	p = p[:min(int64(len(p)), t.meter.maxBytes-t.meter.total)]
	n, err := b.ReadCloser.Read(p)
	if n > 0 && !t.meter.add(n) {
		t.stopped = true
	}
	return n, err
}

// uploadItem sends deterministic bytes to the upload target through the node.
// The transfer is bounded by both the byte cap and the duration cap: the
// request context carries UploadSeconds and meteredReader ends the stream as
// soon as the meter reports the cap.
func uploadItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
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
	meter := newSpeedMeter(r.engine.Config.Clock, model.DirectionUpload, maxBytes, r.engine.Config.UploadSeconds)
	meter.onRead = r.engine.Config.PayloadRead
	// The duration cap must interrupt a slow peer too, so it is enforced by
	// the request context and not only by the meter's byte counter.
	reqCtx, cancel := context.WithTimeout(ctx, time.Duration(r.engine.Config.UploadSeconds)*speedSampleInterval)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, target.URL, nil)
	if err != nil {
		return fail(r.base(item), model.OwnerInput, err.Error())
	}
	body := &meteredReader{meter: meter, reader: &bodyGenerator{remaining: maxBytes, seed: uploadPattern}}
	req.Body = body
	req.ContentLength = maxBytes
	req.Header.Set("Content-Type", "application/octet-stream")
	for name, value := range parseHeaderMap(target.HTTPHeader) {
		req.Header.Set(name, value)
	}
	client := r.path.HTTPClient(transferTimeout(r.engine.Config.UploadSeconds))
	defer client.CloseIdleConnections()
	var status int
	resp, err := client.Do(req)
	if err == nil {
		status = resp.StatusCode
		_ = resp.Body.Close()
	}
	// RoundTripper may close/read the request body after Do returns.
	// Seal the reader before taking the final accounting snapshot.
	_ = body.Close()
	if err != nil && meter.total == 0 {
		return transferError(r.base(item), err, model.DirectionUpload)
	}
	elapsed := r.engine.Config.Clock.Now().Sub(meter.start)
	avg, st := meter.finish(elapsed)
	m := okValue(r.base(item), avg)
	m.Samples = meter.samples
	m.Stats = &st
	m.PayloadBytes = meter.total
	m.Message = speedNote(model.DirectionUpload, meter.total, elapsed)
	switch {
	case body.capped:
		// meteredReader only sets capped when the duration cap fires before the
		// generated body was exhausted.
		m.Message += "; stopped at the duration cap"
	case err != nil && ctx.Err() != nil:
		// The task context (cancel or task deadline) ended the upload, not the
		// per-transfer duration cap.
		m = transferError(m, ctx.Err(), model.DirectionUpload)
	case err != nil && errors.Is(reqCtx.Err(), context.DeadlineExceeded):
		m.Message += "; stopped at the duration cap"
	case err != nil && isNodeError(err):
		m = transferError(m, err, model.DirectionUpload)
	case err != nil:
		m = transferError(m, err, model.DirectionUpload)
	}
	if status >= 400 {
		m.Status = model.StatusRestricted
		m.FailureOwner = model.OwnerTarget
		m.Message += fmt.Sprintf("; upload target answered HTTP %d", status)
		m.HasValue = false
		m.Value = 0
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
