package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/diagnostics"
)

func TestDiagnosticDistribution(t *testing.T) {
	d := distribution([]attempt{{ok: true, ms: 20}, {ok: true, ms: 30}, {ok: true, ms: 25}, {}, {ok: true, ms: 0}})
	if *d.Variation != 7.5 || d.Count != 4 || *d.P95 != 30 || *d.Median != 22.5 || d.Timeouts != 1 || d.Failed != 0 {
		t.Fatal(d)
	}
	if d := distribution([]attempt{{ok: true, ms: 5}, {}, {ok: true, ms: 9}}); d.Variation != nil {
		t.Fatal(d)
	}
}

func TestDiagnosticThroughPath(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer s.Close()
	for _, m := range []string{diagnostics.HTTP, diagnostics.Stability} {
		path := &fakePath{}
		e := New(Config{Diagnostic: m, Node: path, LatencySamples: 2, Targets: []Target{{Purpose: PurposeLatency, URL: s.URL}}}, nil)
		id := ItemHTTP
		if m == diagnostics.Stability {
			id = ItemTCPPing
		}
		got := e.Run(context.Background(), Batch{Selected: []string{id}})
		if len(got) != 1 || got[0].Diagnostic == nil || path.attempts.Load() == 0 {
			t.Fatal(got)
		}
		d := got[0].Diagnostic
		if m == diagnostics.HTTP {
			if _, ok := d.Phases["ttfb"]; !ok {
				t.Fatal(d)
			}
		} else if d.Idle.Count != 2 {
			t.Fatal(d)
		}
	}
}

func TestDiagnosticLoadAndRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/next", 302)
			return
		}
		w.WriteHeader(204)
	}))
	defer srv.Close()
	path := &fakePath{}
	e := New(Config{Node: path, Diagnostic: diagnostics.HTTP, LatencySamples: 2, Targets: []Target{{Purpose: PurposeLatency, URL: srv.URL}}}, nil)
	got := e.Run(context.Background(), Batch{Selected: []string{ItemHTTP}})
	if o := got[0].Diagnostic; o == nil || o.HTTPState != "redirect" || o.HTTPStatus != 302 {
		t.Fatal(got)
	}
	e.Config.Diagnostic = diagnostics.Loaded
	for _, active := range []bool{false, true} {
		r := newRun(e, path, Batch{})
		r.record(ItemTCPPing).add(attempt{ok: true, ms: 30})
		meter := newSpeedMeter(e.Config.Clock, "download", 0, 5)
		stop := r.watchLoad(context.Background(), meter)
		meter.add(1024)
		time.Sleep(330 * time.Millisecond)
		if active {
			meter.add(1024)
		}
		time.Sleep(340 * time.Millisecond)
		obs := stop()
		if (obs.Delta != nil) != active || active && (*obs.Delta != *obs.Load.Median-30 || obs.Load.Count != 2) {
			t.Fatalf("%+v %+v", obs, obs.Load)
		}
	}
}
