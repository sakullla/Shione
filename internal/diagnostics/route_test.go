package diagnostics

import (
	"bytes"
	"context"
	"encoding/json"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func policy() Policy {
	return Policy{
		Enabled:     true,
		Entries:     []string{"192.0.2.7"},
		Probe:       "agent-exit",
		Target:      "service",
		ExitAddress: "203.0.113.11",
		Family:      4,
		Protocol:    "icmp",
		Rounds:      10,
		Hops:        12,
		Timeout:     3,
		MaxNodes:    3,
		Parallel:    1,
	}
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

func TestBoundedProbeAndMeasureExit(t *testing.T) {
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
	o := Run(context.Background(), p, "trace_entry", "192.0.2.7", nil)
	if len(o.Segments) != 1 || o.Segments[0].State != "reached" || o.Segments[0].Rounds != 1 {
		t.Fatalf("%+v", o)
	}
	o = Run(context.Background(), p, Entry, "example.invalid", []string{"127.0.0.1"})
	if o.Segments[0].State != "unauthorized_entry" {
		t.Fatal(o)
	}

	// MeasureExit runs directly on the bound Shione agent and redacts the literal IP.
	seg := MeasureExit(context.Background(), ProbeRequest{
		Address:  "203.0.113.11",
		Target:   "service",
		Revision: "rev-1",
		Family:   4,
		Protocol: "icmp",
		Rounds:   1,
		Hops:     5,
		Timeout:  3,
	}, nil)
	raw, _ := json.Marshal(seg)
	if seg.Side != "exit" || seg.Origin != "probe" || seg.State != "reached" || seg.Address != "" || strings.Contains(string(raw), "203.0.113") || !strings.Contains(string(raw), `"local_network":true`) {
		t.Fatalf("MeasureExit=%+v raw=%s", seg, raw)
	}

	// Non-public destinations are rejected cleanly.
	for _, bad := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "::1", "example.com"} {
		badSeg := MeasureExit(context.Background(), ProbeRequest{
			Address:  bad,
			Target:   "service",
			Family:   4,
			Protocol: "icmp",
			Rounds:   1,
			Hops:     5,
			Timeout:  3,
		}, nil)
		if badSeg.State != "unauthorized_target" {
			t.Fatalf("bad=%q got state %q", bad, badSeg.State)
		}
	}
}

func TestInvalidPolicyAndOfferWithExit(t *testing.T) {
	p := policy()
	for _, v := range []string{"127.0.0.1", "169.254.169.254", "10.0.0.1", "192.168.0.1", "::1", "-x", "example.org", "100.64.0.1"} {
		p.Entries = []string{v}
		if p.Validate() == nil {
			t.Fatal(v)
		}
	}
	p = policy()
	p.ExitAddress = "10.0.0.1"
	if p.Validate() == nil {
		t.Fatal("private exit address accepted")
	}
	p = policy()
	p.ExitAddress = ""
	if p.Validate() == nil {
		t.Fatal("probe without exit address accepted")
	}
	p = policy()
	p.Probe = ""
	if p.Validate() == nil {
		t.Fatal("exit address without probe accepted")
	}

	// Exit offer works independently of entry whitelist when exit agent is online and supports protocol.
	p = policy()
	p.Entries = nil
	entryCap := Capability{Available: true, MTR: true, Features: []string{"ip-4", "icmp"}}
	exitCap := Capability{Available: true, MTR: true, Features: []string{"ip-4", "icmp"}}
	offer := p.OfferWithExit(entryCap, &exitCap, true)
	if offer.Entry || offer.EntryReason != "no_authorized_entry" || !offer.Exit || offer.Target != "service" {
		t.Fatalf("unexpected offer: %+v", offer)
	}
	// Protocol mismatch disables exit offer.
	p.Protocol = "tcp"
	p.Port = 443
	if p.OfferWithExit(entryCap, &exitCap, true).Exit {
		t.Fatal("protocol mismatch accepted")
	}
	// Offline exit agent disables exit offer.
	p.Protocol = "icmp"
	p.Port = 0
	if p.OfferWithExit(entryCap, &exitCap, false).Exit {
		t.Fatal("offline exit agent accepted")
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
	o := Run(ctx, p, Entry, p.Entries[0], nil)
	if o.Segments[0].State != "canceled" || o.Segments[0].Rounds != 2 {
		t.Fatal(o)
	}
}

func TestGeoPublicAndPrivateHops(t *testing.T) {
	one, zero := 1, 0
	h := Hop{Country: "uk", ASN: 64500, Detail: "City", Organization: "ISP", Received: &one, Responders: []string{"H1"}}
	if safe := h.public(); safe.Country != "GB" || safe.Detail != "" || safe.Organization != "" || safe.ASN != 64500 {
		t.Fatalf("%+v", safe)
	}
	h.Private = true
	if safe := h.public(); !safe.Private || safe.Country != "" || safe.ASN != 0 {
		t.Fatalf("%+v", safe)
	}
	h.Received = &zero
	if safe := h.public(); safe.Private || safe.Country != "" || safe.ASN != 0 {
		t.Fatalf("%+v", safe)
	}
	if geoLabel("ISP\n192.0.2.1") != "" || geoLabel("192.0.2.1") != "" || geoLabel("Tokyo") != "Tokyo" {
		t.Fatal("geoLabel failed")
	}
}
