package engine

import (
	"context"
	"crypto/tls"
	"math"
	"net/http/httptrace"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/model"
)

func distribution(attempts []attempt) *diagnostics.Distribution {
	d := &diagnostics.Distribution{}
	var values []float64
	var sum float64
	pairs := 0
	for i, a := range attempts {
		if !a.ok {
			if a.node {
				d.Failed++
			} else {
				d.Timeouts++
			}
			continue
		}
		values = append(values, a.ms)
		if i > 0 && attempts[i-1].ok {
			sum += math.Abs(a.ms - attempts[i-1].ms)
			pairs++
		}
	}
	d.Count = len(values)
	if d.Count > 0 {
		slices.Sort(values)
		mid := (values[(d.Count-1)/2] + values[d.Count/2]) / 2
		p95 := values[(95*d.Count-1)/100]
		d.Median = &mid
		d.P95 = &p95
	}
	if pairs > 0 {
		v := sum / float64(pairs)
		d.Variation = &v
	}
	return d
}

// Sample only while the meter is advancing. Keep the idle and loaded
// observations on exactly the same TCP/handshake target and node path.
func (r *run) watchLoad(ctx context.Context, meter *speedMeter) func() *diagnostics.Observation {
	if r.engine.Config.Diagnostic != diagnostics.Loaded {
		return nil
	}
	rec, ok := r.recordIfPresent(ItemTCPPing)
	if !ok {
		return nil
	}
	target := r.engine.target(PurposeLatency)
	if target == nil {
		return nil
	}
	endpoint, e := url.Parse(target.URL)
	if e != nil {
		return nil
	}
	addr, e := site(target.URL)
	if e != nil {
		return nil
	}
	attempts, _ := rec.snapshot()
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var loaded []attempt
	go func() {
		defer close(done)
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		var previous int64
		for len(loaded) < r.engine.Config.LatencySamples {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			n := meter.totalBytes()
			if n <= previous {
				continue
			}
			previous = n
			start := time.Now()
			err, timedOut := probeTCPOnce(ctx, r.path, endpoint, addr, r.engine.Config.SingleTimeout)
			if ctx.Err() != nil {
				return
			}
			loaded = append(loaded, attempt{ms: float64(time.Since(start)) / float64(time.Millisecond), ok: err == nil, node: err != nil && !timedOut})
		}
	}()
	return func() *diagnostics.Observation {
		cancel()
		<-done
		o := &diagnostics.Observation{Mode: diagnostics.Loaded, Idle: distribution(attempts), Load: distribution(loaded)}
		if o.Idle.Median != nil && o.Load.Median != nil && o.Load.Count >= 2 {
			v := *o.Load.Median - *o.Idle.Median
			o.Delta = &v
		}
		return o
	}
}

func traceHTTP(ctx context.Context, r *run) (context.Context, func(FetchResult)) {
	var mu sync.Mutex
	start := time.Now()
	times := map[string]time.Time{}
	phases := map[string]float64{}
	reused := false
	mark := func(k string) { mu.Lock(); defer mu.Unlock(); times[k] = time.Now() }
	end := func(k string) {
		mu.Lock()
		defer mu.Unlock()
		if t, ok := times[k]; ok {
			phases[k] = float64(time.Since(t)) / float64(time.Millisecond)
			delete(times, k)
		}
	}
	h := &httptrace.ClientTrace{
		DNSStart: func(httptrace.DNSStartInfo) { mark("dns") }, DNSDone: func(i httptrace.DNSDoneInfo) {
			if i.Err == nil {
				end("dns")
			}
		},
		GetConn: func(string) { mark("connection") }, GotConn: func(i httptrace.GotConnInfo) {
			mu.Lock()
			reused = i.Reused
			mu.Unlock()
			if !i.Reused {
				end("connection")
			}
		},
		TLSHandshakeStart: func() { mark("tls") }, TLSHandshakeDone: func(_ tls.ConnectionState, e error) {
			if e == nil {
				end("tls")
			}
		},
		WroteRequest: func(i httptrace.WroteRequestInfo) {
			if i.Err == nil {
				mark("wait")
			}
		},
		GotFirstResponseByte: func() {
			end("wait")
			mu.Lock()
			phases["ttfb"] = float64(time.Since(start)) / float64(time.Millisecond)
			mu.Unlock()
		},
	}
	return httptrace.WithClientTrace(ctx, h), func(result FetchResult) {
		mu.Lock()
		defer mu.Unlock()
		o := &diagnostics.Observation{Mode: diagnostics.HTTP, Reused: reused, Phases: map[string]float64{}}
		for k, v := range phases {
			o.Phases[k] = v
		}
		o.HTTPStatus = result.StatusCode
		switch {
		case result.Err != nil || result.Invalid:
			o.HTTPState = "failed"
		case result.StatusCode >= 400:
			o.HTTPState = "restricted"
		case result.StatusCode >= 300:
			o.HTTPState = "redirect"
		case len(phases) == 0:
			o.HTTPState = "unobservable"
		default:
			o.HTTPState = "complete"
		}
		r.httpObservation = o
	}
}

// ItemDiagnostic is only offered for an explicitly authorized route job.
// It does not depend on the unrelated topology echo configuration.
const ItemDiagnostic = "diagnostics.route"

func (r *run) routeDiagnostic(ctx context.Context, item model.TestItem) model.Measurement {
	cfg := r.engine.Config
	m := r.base(item)
	if !item.Enabled || !diagnostics.Route(cfg.Diagnostic) || cfg.DiagnosticPolicy == nil {
		return fail(m, model.OwnerInput, "diagnostic unavailable")
	}
	policy := *cfg.DiagnosticPolicy
	if policy.Frozen != nil {
		pin := policy.Frozen.Entries[r.batch.NodeID]
		if !slices.Contains(policy.Entries, pin) {
			return fail(m, model.OwnerInput, "diagnostic entry not authorized")
		}
		policy.Entries = []string{pin}
	}
	o := diagnostics.Run(ctx, policy, cfg.Diagnostic, r.batch.Server, r.batch.ServerIPs)
	completed := 0
	for _, s := range o.Segments {
		if (s.State == "reached" || s.State == "no_destination_reply") && s.Rounds == s.Requested {
			completed++
		}
	}
	if completed == 0 && !slices.ContainsFunc(o.Segments, func(s diagnostics.Segment) bool { return s.Rounds > 0 }) {
		m = fail(m, model.OwnerBackend, "route observation unavailable")
	} else {
		m = okText(m, item.Label)
		if completed < len(o.Segments) {
			m.Status = model.StatusPartial
		}
	}
	m.Diagnostic = o
	return m
}
