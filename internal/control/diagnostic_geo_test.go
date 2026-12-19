package control

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/netinfo"
)

func TestDiagnosticGeoAtCollection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	dir := t.TempDir()
	country := writeTestMMDB(t, filepath.Join(dir, "country.mmdb"), "GeoLite2-City", []geoRange{
		{"192.0.2.0/24", map[string]any{"country": map[string]any{"iso_code": "jp"}, "city": map[string]any{"names": map[string]any{"en": "Tokyo"}}}},
		{"10.0.0.0/8", map[string]any{"country": map[string]any{"iso_code": "US"}}},
	})
	asn := writeTestMMDB(t, filepath.Join(dir, "asn.mmdb"), "GeoLite2-ASN", []geoRange{
		{"192.0.2.0/24", map[string]any{"autonomous_system_number": uint32(64500), "autonomous_system_organization": "Test Org"}},
	})
	geo := netinfo.NewManager(netinfo.GeoConfig{CountryPath: country, ASNPath: asn, Logf: t.Logf})
	const script = `#!/bin/sh
echo '{"report":{"hubs":[{"count":1,"host":"10.0.0.1","Snt":1,"Rcv":1},{"count":2,"host":"???","Snt":1,"Rcv":0},{"count":3,"host":"192.0.2.9","Snt":1,"Rcv":1,"Last":4},{"count":3,"host":"198.51.100.7","Snt":1,"Rcv":1},{"count":4,"host":"192.0.2.7","Snt":1,"Rcv":1,"Last":7}]}}'
`
	if err := os.WriteFile(filepath.Join(dir, "mtr"), []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	p := diagnostics.Policy{Enabled: true, Entries: []string{"192.0.2.7"}, Family: 4, Protocol: "icmp", Rounds: 1, Hops: 12, MaxNodes: 1, Parallel: 1, Timeout: 3, Geo: geo}
	o := diagnostics.Run(context.Background(), p, "trace_entry", p.Entries[0], nil)
	s := o.Segments[0]
	if s.State != "reached" || len(s.Hops) != 5 || s.Destination == nil {
		t.Fatalf("route %+v", s)
	}
	h := s.Hops
	if !h[0].Private || h[0].Country != "" || h[1].Private || h[1].RTT() != nil || h[2].Country != "JP" || h[2].ASN != 64500 || h[3].Country != "" || h[3].ASN != 0 || s.Destination.RTT() == nil || *s.Destination.RTT() != 7 {
		t.Fatalf("hops %+v", h)
	}
	raw, _ := json.Marshal(o)
	if strings.Contains(string(raw), "192.0.2.9") || strings.Contains(string(raw), "198.51.100.") || strings.Contains(string(raw), "10.0.0.") || strings.Contains(string(raw), "/24") {
		t.Fatalf("leak %s", raw)
	}
	public := o.Public()
	safe, _ := json.Marshal(public)
	if public == nil || public.Segments[0].Destination.Country != "JP" || public.Segments[0].Hops[2].ASN != 64500 || strings.Contains(string(safe), "Test Org") || strings.Contains(string(safe), "Tokyo") || strings.Contains(string(safe), "192.0.2.") {
		t.Fatalf("public %s", safe)
	}
	if s.Destination.Detail != "Tokyo" || h[2].Organization != "Test Org" {
		t.Fatal("missing or mutated private data")
	}
}
