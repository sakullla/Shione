package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tideecho/tideecho/internal/diagnostics"
)

func TestDiagnosticDistribution(t *testing.T) {
	d := distribution([]attempt{{ok: true, ms: 20}, {ok: true, ms: 30}, {ok: true, ms: 25}, {}, {ok: true, ms: 0}})
	if *d.Variation != 7.5 || d.Count != 4 || *d.P95 != 30 || *d.Median != 22.5 || d.Failed != 1 {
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
