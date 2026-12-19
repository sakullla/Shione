package diagnostics

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func policy() Policy {
	return Policy{Enabled: true, Entries: []string{"192.0.2.7"}, Probe: "west", Target: "service", Family: 4, Protocol: "icmp", Rounds: 10, Hops: 12, Timeout: 3, MaxNodes: 3, Parallel: 1}
}

func TestReport(t *testing.T) {
	p := policy()
	for _, loss := range []int{0, 20} {
		s := base(p, "entry", "backend", "node")
		data := `{"report":{"hubs":[{"count":1,"host":"???","Snt":10,"Loss%":100,"Avg":0},{"count":2,"host":"192.0.2.6","Snt":10,"Loss%":0,"Avg":0},{"count":2,"host":"192.0.2.7","Snt":10,"Loss%":LOSS,"Avg":52}]}}`
		if err := decodeReport([]byte(strings.Replace(data, "LOSS", map[int]string{0: "0", 20: "20"}[loss], 1)), netip.MustParseAddr(p.Entries[0]), &s, 12); err != nil {
			t.Fatal(err)
		}
		if s.State != "reached" || len(s.Hops) != 3 || s.Hops[0].Avg != nil || s.Hops[1].Avg == nil || *s.Destination.Received != 10-loss/10 {
			t.Fatalf("%+v", s)
		}
		b, _ := json.Marshal(s)
		if bytes.Contains(b, []byte("192.0.")) {
			t.Fatal(string(b))
		}
	}
}

func TestBoundedProbe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	dir := t.TempDir()
	// Stand-in writes only fixed data, never sends packets.
	if err := os.WriteFile(filepath.Join(dir, "mtr"), []byte(`#!/bin/sh
for a do target=$a; done
printf '{"report":{"hubs":[{"count":1,"host":"%s","Snt":1,"Loss%%":0,"Last":4.2}]}}' "$target"
`), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	p := policy()
	o := Run(context.Background(), p, "trace_both", "192.0.2.7", nil)
	if len(o.Segments) != 2 || o.Segments[0].State != "reached" || o.Segments[0].Rounds != 1 || o.Segments[1].State != "probe_unavailable" {
		t.Fatalf("%+v", o)
	}
	o = Run(context.Background(), p, Both, "example.invalid", []string{"127.0.0.1"})
	if o.Segments[0].State != "unauthorized_entry" || o.Segments[1].State != "unauthorized_entry" {
		t.Fatal(o)
	}
	token := strings.Repeat("t", 32)
	h, err := Handler(token, map[string]Endpoint{"service": {Address: "203.0.113.11", Protocol: "icmp"}})
	if err != nil {
		t.Fatal(err)
	}
	body := `{"target":"service","rounds":1,"hops":5,"family":4,"protocol":"icmp","timeout_seconds":3}`
	for _, tc := range []struct {
		auth, payload string
		code          int
	}{{"", body, 403}, {token, strings.Replace(body, "service", "notAllowed", 1), 403}, {token, body, 200}} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/", strings.NewReader(tc.payload))
		req.Header.Set("Authorization", "Bearer "+tc.auth)
		h.ServeHTTP(w, req)
		if w.Code != tc.code || tc.code == 200 && (!strings.Contains(w.Body.String(), `"side":"exit"`) || strings.Contains(w.Body.String(), "203.0.113")) {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

func TestInvalidPolicy(t *testing.T) {
	p := policy()
	for _, v := range []string{"127.0.0.1", "169.254.169.254", "10.0.0.1", "192.168.0.1", "::1", "-x", "example.org", "100.64.0.1"} {
		p.Entries = []string{v}
		if p.Validate() == nil {
			t.Fatal(v)
		}
	}
}

func TestDiagnosticBothSegmentsTLS(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	dir := t.TempDir()
	err := os.WriteFile(filepath.Join(dir, "mtr"), []byte(`#!/bin/sh
for a do target=$a; done
case "$target" in
192.0.2.7) ms=11;;
203.0.113.11) ms=43;;
*) exit 1;;
esac
printf '{"report":{"hubs":[{"count":1,"host":"%s","Snt":10,"Loss%%":0,"Avg":%s}]}}' "$target" "$ms"
`), 0700)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	token := strings.Repeat("s", 32)
	h, err := Handler(token, map[string]Endpoint{"service": {Address: "203.0.113.11", Protocol: "icmp"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(h)
	defer srv.Close()
	ca := filepath.Join(dir, "fixture.pem")
	if e := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600); e != nil {
		t.Fatal(e)
	}
	cfg, _ := json.Marshal(map[string]binding{"west": {URL: srv.URL, Token: token, CAFile: ca}})
	t.Setenv("SHIONE_DIAGNOSTIC_PROBES", string(cfg))
	p := policy()
	if !p.Offer(Capabilities(context.Background())).Exit {
		t.Fatal("missing bound probe")
	}
	result := Run(context.Background(), p, Both, p.Entries[0], nil)
	if len(result.Segments) != 2 {
		t.Fatal(result)
	}
	for i, s := range result.Segments {
		if s.Destination == nil || s.Destination.Avg == nil || *s.Destination.Avg != []float64{11, 43}[i] || s.Origin != []string{"backend", "probe"}[i] {
			t.Fatalf("%+v", s)
		}
	}
}
