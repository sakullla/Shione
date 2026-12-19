package diagnostics

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func policy() Policy {
	return Policy{Enabled: true, Entries: []string{"192.0.2.7"}, Probe: "west", Target: "service", Family: 4, Protocol: "icmp", Rounds: 10, Hops: 12, Timeout: 3, MaxNodes: 3, Parallel: 1}
}

func TestReport(t *testing.T) {
	p := policy()
	for _, loss := range []int{0, 20} {
		s := base(p, "entry", "backend", "node")
		data := `{"report":{"hubs":[{"count":1,"host":"???","Snt":10,"Loss%":100,"Avg":0},{"count":2,"host":"192.0.2.6","Snt":10,"Loss%":0,"Avg":0},{"count":2,"host":"192.0.2.7","Snt":10,"Loss%":LOSS,"Avg":52}]}}`
		if err := decodeReport([]byte(strings.Replace(data, "LOSS", map[int]string{0: "0", 20: "20"}[loss], 1)), netip.MustParseAddr(p.Entries[0]), &s, 12, nil); err != nil {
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
if [ "$1" = "--help" ]; then echo --json; exit 0; fi
for a do target=$a; done
printf '{"report":{"hubs":[{"count":1,"host":"10.0.0.1","Snt":1,"Rcv":1,"Last":1},{"count":2,"host":"%s","Snt":1,"Loss%%":0,"Last":4.2}]}}' "$target"
`), 0700); err != nil {
		t.Fatal(err)
	}
	if e := os.WriteFile(filepath.Join(dir, "mtr-packet"), []byte(`#!/bin/sh
while read id cmd key arg; do echo "$id feature-support support ok"; done
`), 0700); e != nil {
		t.Fatal(e)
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
	body := `{"version":"` + fingerprint("service", Endpoint{Address: "203.0.113.11", Protocol: "icmp"}) + `","target":"service","rounds":1,"hops":5,"family":4,"protocol":"icmp","timeout_seconds":3}`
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
	for _, version := range []string{"", "1"} {
		req := httptest.NewRequest("POST", "/", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set(hopGeoHeader, version)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 || strings.Contains(w.Body.String(), "10.0.0.1") || strings.Contains(w.Body.String(), "local_network") != (version == "1") {
			t.Fatal(version, w.Code, w.Body.String())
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
if [ "$1" = "--help" ]; then echo --json; exit 0; fi
for a do target=$a; done
case "$target" in
192.0.2.7) ms=11;;

*) exit 1;;
esac
printf '{"report":{"hubs":[{"count":1,"host":"%s","Snt":10,"Loss%%":0,"Avg":%s}]}}' "$target" "$ms"
`), 0700)
	if err != nil {
		t.Fatal(err)
	}
	if e := os.WriteFile(filepath.Join(dir, "mtr-packet"), []byte(`#!/bin/sh
while read id cmd key arg; do echo "$id feature-support support ok"; done
`), 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", dir)
	token := strings.Repeat("s", 32)
	// Run the TLS probe in an independent process with a different tool and
	// no access to the backend binding. Each executable refuses the other target.
	workerDir := t.TempDir()
	for _, name := range []string{"mtr", "mtr-packet"} {
		script, e := os.ReadFile(filepath.Join(dir, name))
		if e != nil {
			t.Fatal(e)
		}
		script = bytes.ReplaceAll(script, []byte("192.0.2.7) ms=11"), []byte("203.0.113.11) ms=43"))
		if name == "mtr" {
			script = append(script, []byte(`
if [ -f slow ]; then
 echo started > ready
 exec /bin/sleep 6
fi
`)...)
		}
		if e = os.WriteFile(filepath.Join(workerDir, name), script, 0700); e != nil {
			t.Fatal(e)
		}
	}
	bin, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, bin, "-test.run=^TestDiagnosticProbeProcess$")
	child.Env = []string{"PATH=" + workerDir, "TEST_PROBE_CHILD=yes"}
	child.Dir = workerDir
	child.Stderr = os.Stderr
	pipe, e := child.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	input, e := child.StdinPipe()
	if e != nil {
		t.Fatal(e)
	}
	if e = child.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() {
		input.Close()
		if e := child.Wait(); e != nil {
			t.Error(e)
		}
	}()
	var url string
	if e = json.NewDecoder(pipe).Decode(&url); e != nil {
		t.Fatal(e)
	}
	cfg, _ := json.Marshal(map[string]binding{"west": {URL: url, Token: token, CAFile: filepath.Join(workerDir, "fixture.pem")}})
	t.Setenv("SHIONE_DIAGNOSTIC_PROBES", string(cfg))
	p := policy()
	caps := Capabilities(context.Background())
	p.Frozen = &Snapshot{ProbeVersion: caps.Versions["west"], TargetVersion: caps.Services["west"]["service"].Version}
	if !p.Offer(caps).Exit {
		t.Fatal("missing bound probe")
	}
	bad := p
	bad.Protocol = "tcp"
	bad.Port = 443
	if bad.Offer(caps).Exit {
		t.Fatal("protocol mismatch")
	}
	result := Run(context.Background(), p, Both, p.Entries[0], nil)
	if e := os.WriteFile(filepath.Join(workerDir, "slow"), nil, 0600); e != nil {
		t.Fatal(e)
	}
	p.Timeout = 1
	timeoutResult := Run(context.Background(), p, Exit, p.Entries[0], nil).Segments[0]
	if timeoutResult.State != "timeout" || timeoutResult.Destination == nil {
		t.Fatal(timeoutResult)
	}
	if e := os.Remove(filepath.Join(workerDir, "ready")); e != nil {
		t.Fatal(e)
	}
	p.Timeout = 4
	interrupt, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		for interrupt.Err() == nil {
			if _, e := os.Stat(filepath.Join(workerDir, "ready")); e == nil {
				stop()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	partial := Run(interrupt, p, Exit, p.Entries[0], nil).Segments[0]
	if partial.State != "canceled" || partial.Destination == nil {
		t.Fatal(partial)
	}
	p.Frozen.TargetVersion = "changed"
	changed := Run(context.Background(), p, Both, p.Entries[0], nil)
	if changed.Segments[0].State != "reached" || changed.Segments[1].State != "probe_unavailable" {
		t.Fatal(changed)
	}
	if len(result.Segments) != 2 {
		t.Fatal(result)
	}
	for i, s := range result.Segments {
		if s.Destination == nil || s.Destination.Avg == nil || *s.Destination.Avg != []float64{11, 43}[i] || s.Origin != []string{"backend", "probe"}[i] {
			t.Fatalf("%+v", s)
		}
	}
}

func TestDiagnosticPartialAndInterrupted(t *testing.T) {
	p := policy()
	ip := netip.MustParseAddr(p.Entries[0])
	s := base(p, "entry", "backend", "node")
	data := `{"report":{"hubs":[{"count":1,"host":"192.0.2.7","Snt":2,"Rcv":1,"Loss%":50}]}}`
	for _, bad := range []string{strings.Replace(data, `"Snt":2,`, "", 1), strings.Replace(data, "50", "10", 1), strings.Replace(data, "Rcv\":1", "Rcv\":9", 1)} {
		copy := s
		if decodeReport([]byte(bad), ip, &copy, p.Hops, nil) == nil {
			t.Fatal(bad)
		}
	}
	if e := decodeReport([]byte(data), ip, &s, p.Hops, nil); e != nil || s.Rounds != 2 || !s.consistent(p.Hops) {
		t.Fatal(s, e)
	}
	s.Destination = nil
	if s.consistent(p.Hops) {
		t.Fatal("missing destination")
	}
	if runtime.GOOS == "windows" {
		return
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "mtr"), []byte("#!/bin/sh\nprintf '%s' '"+data+"'\necho ok > \"$0.ready\"\nexec /bin/sleep 4\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(dir, "mtr.ready")); err == nil {
				cancel()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	o := Run(ctx, p, Both, p.Entries[0], nil)
	if o.Segments[0].State != "canceled" || o.Segments[0].Rounds != 2 || o.Segments[1].State != "canceled" {
		t.Fatal(o)
	}
}

func TestDiagnosticProbeProcess(t *testing.T) {
	if os.Getenv("TEST_PROBE_CHILD") != "yes" {
		t.Skip("probe fixture")
	}
	h, err := Handler(strings.Repeat("s", 32), map[string]Endpoint{"service": {Address: "203.0.113.11", Protocol: "icmp"}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(h)
	defer srv.Close()
	if e := os.WriteFile("fixture.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0600); e != nil {
		t.Fatal(e)
	}
	if err := json.NewEncoder(os.Stdout).Encode(srv.URL); err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, os.Stdin)
}

func TestGeoPublicAndPrivateHops(t *testing.T) {
	one, zero := 1, 0
	h := Hop{Country: "uk", ASN: 64500, Detail: "City", Organization: "ISP", Received: &one, Responders: []string{"H1"}}
	if safe := h.public(); safe.Country != "GB" || safe.Detail != "" || safe.Organization != "" || safe.ASN != 64500 {
		t.Fatal(safe)
	}
	for _, addr := range []string{"fd00::a", "fe80::1", "100.64.0.1", "::ffff:192.168.0.1"} {
		var local Hop
		local.attribute(localGeo().Databases(), netip.MustParseAddr(addr))
		if !local.Private || local.Country != "" || local.ASN != 0 {
			t.Fatal(local)
		}
	}
	h.Country = "internal.example"
	if h.public().Country != "" {
		t.Fatal("invalid country exposed")
	}
	h.Country = "US"
	for _, other := range []Hop{{Received: &one, Private: true, Responders: h.Responders}, {Received: &zero, Responders: h.Responders}, {Received: &one, Responders: []string{"H1", "H2"}}} {
		other.Country, other.ASN = h.Country, h.ASN
		if out := other.public(); out.Country != "" || out.ASN != 0 {
			t.Fatal(out)
		}
	}
}
