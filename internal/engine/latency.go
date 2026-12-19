package engine

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/nodes"
)

// rttTimeoutMs marks a failed attempt whose duration is reported as "at
// least the single timeout" — the sample value for timeout attempts.
const rttTimeoutMs = -1

// tcpPingItem performs fresh TCP dials followed by a minimal wire-level
// round-trip handshake through the node path (TLS ClientHello->ServerHello for
// https:// targets, or HTTP HEAD + first-byte read for http:// targets). Each
// attempt is one model.Sample; statistics are computed by the engine from the
// item's latency record, and the representative value is the P50 median over
// verified samples. Every attempt is bounded by the single timeout so a dial
// or handshake that hangs costs one attempt, not the whole item budget; such
// an attempt counts as a timeout, not a node failure.
func tcpPingItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	target := r.engine.target(PurposeLatency)
	if target == nil {
		return fail(r.base(item), model.OwnerBackend, "no latency target configured")
	}
	parsedURL, err := parseHTTPURL(target.URL)
	if err != nil {
		return fail(r.base(item), model.OwnerInput, err.Error())
	}
	addr, err := site(target.URL)
	if err != nil {
		return fail(r.base(item), model.OwnerInput, err.Error())
	}
	samples := r.engine.Config.LatencySamples
	single := r.engine.Config.SingleTimeout
	if single <= 0 {
		single = DefaultSingleTimeout
	}
	rec := r.record(item.ID)
	success, nodeFails, timeouts := 0, 0, 0
	var firstErr error
	for i := 0; i < samples; i++ {
		if ctx.Err() != nil {
			break
		}
		begin := r.engine.Config.Clock.Now()
		err, timedOut := probeTCPOnce(ctx, r.path, parsedURL, addr, single)
		elapsed := r.engine.Config.Clock.Now().Sub(begin)
		ms := float64(elapsed) / float64(time.Millisecond)
		offset := begin.Sub(r.start)
		if err != nil && !timedOut && ctx.Err() != nil {
			// The item budget ended mid-probe: not a node verdict.
			break
		}
		switch {
		case err == nil:
			rec.add(attempt{offset: offset, ms: ms, ok: true})
			success++
		case timedOut:
			// The dial or wire handshake did not finish within the single timeout.
			timeouts++
			if firstErr == nil {
				firstErr = err
			}
			rec.add(attempt{offset: offset, ms: rttTimeoutMs})
		default:
			// Any failure to establish and verify the TCP connection through
			// the node is a node failure (R2: 节点连接失败), never a direct
			// retry and never plain loss.
			nodeFails++
			if firstErr == nil {
				firstErr = err
			}
			rec.add(attempt{offset: offset, ms: ms, node: true})
		}
	}
	switch {
	case success > 0:
		attempts, _ := rec.snapshot()
		m := okValue(r.base(item), medianOK(attempts))
		switch {
		case nodeFails > 0 && timeouts > 0:
			m.Message = fmt.Sprintf("%d/%d TCP dials through the node failed and %d/%d timed out after %s; both count as RTT loss", nodeFails, samples, timeouts, samples, single)
		case nodeFails > 0:
			m.Message = fmt.Sprintf("%d/%d TCP dials through the node failed and count as RTT loss", nodeFails, samples)
		case timeouts > 0:
			m.Message = fmt.Sprintf("%d/%d TCP dials timed out after %s and count as RTT loss", timeouts, samples, single)
		}
		return m
	case nodeFails > 0:
		msg := fmt.Sprintf("%d/%d TCP dials through the node failed: %s", nodeFails, samples, errText(firstErr))
		if timeouts > 0 {
			msg += fmt.Sprintf(" (%d timed out after %s)", timeouts, single)
		}
		return fail(r.base(item), model.OwnerNode, msg)
	case timeouts > 0:
		m := fail(r.base(item), model.OwnerNode, fmt.Sprintf("%d/%d TCP dials through the node timed out after %s (handshake did not complete)", timeouts, samples, single))
		m.Status = model.StatusTimeout
		return m
	default:
		m := fail(r.base(item), model.OwnerBackend, fmt.Sprintf("all %d TCP dials timed out", samples))
		m.Status = model.StatusTimeout
		return m
	}
}

// probeTCPOnce performs one TCP dial through the node followed by a minimal
// wire handshake bounded by timeout. Both dial and handshake run in their own
// goroutine so a path or connection that ignores cancellation or deadlines
// still cannot hold the item past the single timeout; a late connection is
// closed. timedOut reports that the single-attempt deadline (not the caller's
// context) ended the attempt.
func probeTCPOnce(parent context.Context, path NodePath, target *url.URL, addr string, timeout time.Duration) (error, bool) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	deadline, _ := ctx.Deadline()

	type probeResult struct {
		err      error
		dialDone bool
	}
	done := make(chan probeResult, 1)
	go func() {
		conn, err := path.DialContext(ctx, "tcp", addr)
		if err != nil {
			done <- probeResult{err: err}
			return
		}
		defer conn.Close()
		if ctx.Err() != nil {
			done <- probeResult{err: ctx.Err(), dialDone: true}
			return
		}
		if !deadline.IsZero() {
			_ = conn.SetDeadline(deadline)
		}
		stopWatch := context.AfterFunc(ctx, func() {
			_ = conn.Close()
		})
		defer stopWatch()

		err = verifyTCPWire(ctx, conn, target, addr)
		done <- probeResult{err: err, dialDone: true}
	}()

	select {
	case res := <-done:
		if res.err == nil {
			return nil, false
		}
		if parent.Err() != nil {
			return parent.Err(), false
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || (res.dialDone && isProbeTimeout(res.err)) {
			return fmt.Errorf("tcp probe %s timed out after %s: %w", addr, timeout, res.err), true
		}
		return res.err, false
	case <-ctx.Done():
		if parent.Err() != nil {
			return parent.Err(), false
		}
		return fmt.Errorf("tcp probe %s timed out after %s: %w", addr, timeout, context.DeadlineExceeded), true
	}
}

// verifyTCPWire forces a real end-to-end wire round-trip over conn so pooled
// multiplexed adapters measure remote RTT and lazy early-data adapters flush
// proxy headers and surface authentication/reachability failures.
func verifyTCPWire(ctx context.Context, conn net.Conn, target *url.URL, addr string) error {
	if strings.EqualFold(target.Scheme, "https") {
		tlsConn := tls.Client(conn, &tls.Config{
			ServerName:         target.Hostname(),
			InsecureSkipVerify: true,
			NextProtos:         []string{"http/1.1"},
		})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return fmt.Errorf("tls handshake %s: %w", addr, err)
		}
		return nil
	}
	reqPath := target.RequestURI()
	if reqPath == "" {
		reqPath = "/"
	}
	req := fmt.Sprintf("HEAD %s HTTP/1.1\r\nHost: %s\r\nConnection: close\r\n\r\n", reqPath, target.Host)
	if _, err := io.WriteString(conn, req); err != nil {
		return fmt.Errorf("http probe write %s: %w", addr, err)
	}
	var first [1]byte
	if _, err := io.ReadFull(conn, first[:]); err != nil {
		return fmt.Errorf("http probe read %s: %w", addr, err)
	}
	return nil
}

func isProbeTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func medianOK(attempts []attempt) float64 {
	vals := make([]float64, 0, len(attempts))
	for _, a := range attempts {
		if a.ok {
			vals = append(vals, a.ms)
		}
	}
	if len(vals) == 0 {
		return 0
	}
	sort.Float64s(vals)
	mid := len(vals) / 2
	if len(vals)%2 == 1 {
		return vals[mid]
	}
	return (vals[mid-1] + vals[mid]) / 2
}

// httpLatencyItem issues fresh HTTP requests through the node and records
// their durations plus the final status/protocol text.
func httpLatencyItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	target := r.engine.target(PurposeLatency)
	if target == nil {
		return fail(r.base(item), model.OwnerBackend, "no latency target configured")
	}
	samples := r.engine.Config.LatencySamples
	rec := r.record(item.ID)
	success, nodeFails := 0, 0
	lastStatus, lastProto := 0, ""
	var firstErr error
	for i := 0; i < samples; i++ {
		begin := r.engine.Config.Clock.Now()
		requestCtx := ctx
		var finish func(FetchResult)
		if i == 0 && r.engine.Config.Diagnostic == "http_timing" {
			requestCtx, finish = traceHTTP(ctx, r)
		}
		result := r.fetch(requestCtx, FetchRequest{URL: target.URL, NoRedirect: finish != nil, MaxBytes: 64 << 10, Timeout: r.engine.Config.SingleTimeout})
		if finish != nil {
			finish(result)
		}
		ms := float64(result.Duration) / float64(time.Millisecond)
		offset := begin.Sub(r.start)
		switch {
		case result.Invalid:
			return fail(r.base(item), model.OwnerInput, result.Err.Error())
		case result.Err != nil && isNodeError(result.Err):
			nodeFails++
			if firstErr == nil {
				firstErr = result.Err
			}
			rec.add(attempt{offset: offset, ms: ms, node: true})
		case result.Err == nil:
			success++
			lastStatus, lastProto = result.StatusCode, result.Proto
			rec.add(attempt{offset: offset, ms: ms, ok: true})
		default:
			// Timeout or reset after a connection existed: counts as loss.
			rec.add(attempt{offset: offset, ms: rttTimeoutMs})
		}
	}
	text := fmt.Sprintf("%d %s", lastStatus, lastProto)
	_, totals := rec.snapshot()
	switch {
	case success > 0 && lastStatus >= 400:
		m := okValue(r.base(item), totals/float64(success))
		m.Status = model.StatusRestricted
		m.FailureOwner = model.OwnerTarget
		m.Text, m.HasText = text, true
		m.Message = "target responded with an error status"
		return m
	case success > 0:
		m := okValue(r.base(item), totals/float64(success))
		m.Text, m.HasText = text, true
		if !isOKStatus(lastStatus) {
			m.Message = "target answered with a non-2xx/3xx status"
		}
		return m
	case nodeFails == samples:
		return fail(r.base(item), model.OwnerNode, "all HTTP requests through the node failed: "+errText(firstErr))
	default:
		m := fail(r.base(item), model.OwnerBackend, fmt.Sprintf("all %d HTTP requests timed out", samples))
		m.Status = model.StatusTimeout
		return m
	}
}

// packetLossItem reports loss over the latency attempts of this run in
// selection order (TCP first, then HTTP). If no latency item ran it is
// decided unknown, not failed, so a zero is distinguishable.
func packetLossItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	_ = ctx
	st, allNode, ok, source := r.latencyEvidence()
	if !ok {
		m := r.base(item)
		m.Status = model.StatusUnknown
		m.Message = "no latency samples; select TCP latency or HTTP latency to obtain RTT loss"
		return m
	}
	if allNode {
		return fail(r.base(item), model.OwnerNode, "every latency attempt failed to connect through the node")
	}

	m := okValue(r.base(item), st.LossPercent)
	m.Message = "source=" + source
	return m
}

// latencyEvidence merges the latency attempts of this run and reports whether
// every attempt failed at the node (allNode). Packet loss uses allNode to
// attribute the loss to the node instead of presenting it as a loss value.
func (r *run) latencyEvidence() (model.Stats, bool, bool, string) {
	var merged latencyRecord
	source := ""
	// Keep the item ID next to its record so the source label names the real
	// provider: filtering out an absent record must not shift the label onto
	// the fixed position of another item.
	type latencySource struct {
		id  string
		rec *latencyRecord
	}
	r.mu.Lock()
	var recs []latencySource
	for _, id := range []string{ItemTCPPing, ItemHTTP} {
		if rec, ok := r.records[id]; ok {
			recs = append(recs, latencySource{id: id, rec: rec})
		}
	}
	r.mu.Unlock()
	for _, src := range recs {
		attempts, totals := src.rec.snapshot()
		if len(attempts) == 0 {
			continue
		}
		merged.attempts = append(merged.attempts, attempts...)
		merged.totals += totals
		if source == "" {
			source = src.id
		} else {
			source += "+" + src.id
		}
	}
	if len(merged.attempts) == 0 {
		return model.Stats{}, false, false, ""
	}
	allNode := true
	for _, a := range merged.attempts {
		if !a.node {
			allNode = false
			break
		}
	}
	return merged.stats(), allNode, true, source
}

// okValue stamps a successful measurement with a numeric value.
func okValue(m model.Measurement, value float64) model.Measurement {
	m.Status = model.StatusSuccess
	m.HasValue = true
	m.Value = value
	m.FailureOwner = model.OwnerNone
	return m
}

// okText stamps a successful textual measurement.
func okText(m model.Measurement, text string) model.Measurement {
	m.Status = model.StatusSuccess
	m.HasText = true
	m.Text = text
	return m
}

// isNodeError reports whether err came from the node dial path. Only these
// errors are attributed to the node; anything after a connection existed is
// loss or a target/check failure.
func isNodeError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrNodeUnavailable) {
		return true
	}
	var ne *nodes.Error
	if errors.As(err, &ne) {
		// An adapter that cannot carry UDP is a capability limit, not a node
		// connectivity failure; it is reported as unsupported.
		return ne.Kind != nodes.ErrorUDPUnsupported
	}
	return false
}

func isOKStatus(status int) bool { return status >= 200 && status < 400 }

func errText(err error) string {
	if err == nil {
		return "(none)"
	}
	return err.Error()
}
