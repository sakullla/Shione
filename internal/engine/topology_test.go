package engine

import (
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/model"
)

// TestParseEchoReplyNetwork covers the ASN/organization/ISP layouts of the
// common IP echo services.
func TestParseEchoReplyNetwork(t *testing.T) {
	for _, tc := range []struct {
		name, body   string
		ip, location string
		want         EchoNetwork
	}{
		{"ip.sb", `{"ip":"104.28.1.1","country":"Japan","asn":13335,"asn_organization":"Cloudflare, Inc.","organization":"Cloudflare","isp":"Cloudflare"}`,
			"104.28.1.1", "Japan", EchoNetwork{ASN: "AS13335", Organization: "Cloudflare, Inc.", ISP: "Cloudflare"}},
		{"ip-api", `{"status":"success","query":"203.0.113.5","countryCode":"US","country":"United States","isp":"Example ISP","org":"Example Org","as":"AS64500 Example Networks"}`,
			"203.0.113.5", "United States", EchoNetwork{ASN: "AS64500", Organization: "Example Networks", ISP: "Example ISP"}},
		{"ipinfo", `{"ip":"198.51.100.7","country":"SG","org":"AS64501 Sample Hosting Pte"}`,
			"198.51.100.7", "SG", EchoNetwork{ASN: "AS64501", Organization: "Sample Hosting Pte"}},
		{"ipwho.is nested", `{"ip":"192.0.2.10","country_code":"DE","connection":{"asn":64502,"org":"Nested Org","isp":"Nested ISP"}}`,
			"192.0.2.10", "DE", EchoNetwork{ASN: "AS64502", Organization: "Nested Org", ISP: "Nested ISP"}},
		{"string asn", `{"ip":"192.0.2.11","asn":"AS64503","asn_organization":"Org B"}`,
			"192.0.2.11", "", EchoNetwork{ASN: "AS64503", Organization: "Org B"}},
		{"plain ip", "192.0.2.12", "192.0.2.12", "", EchoNetwork{}},
		{"trace", "fl=1\nip=192.0.2.13\nloc=HK\n", "192.0.2.13", "HK", EchoNetwork{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := parseEchoReply(tc.body)
			if got.IP != tc.ip || got.Location != tc.location || got.Network != tc.want {
				t.Fatalf("parseEchoReply = %+v, want ip=%s loc=%s net=%+v", got, tc.ip, tc.location, tc.want)
			}
			ip, loc := extractIPAndLocation(tc.body, 200)
			if ip != tc.ip || loc != tc.location {
				t.Fatalf("extractIPAndLocation = %s/%s", ip, loc)
			}
			if back := ParseEchoNetwork(got.Network.String()); back != tc.want {
				t.Fatalf("round trip = %+v, want %+v", back, tc.want)
			}
		})
	}
}

// TestExitIPItemCarriesEchoNetwork: the exit item keeps its "ExitIP: x
// Location: y" text and carries ASN/organization in Message.
func TestExitIPItemCarriesEchoNetwork(t *testing.T) {
	prober := &fakeProber{handler: func(FetchRequest) (FetchResult, error) {
		return FetchResult{StatusCode: 200, Body: `{"ip":"104.28.1.1","country":"JP","asn":13335,"asn_organization":"Cloudflare, Inc."}`}, nil
	}}
	engine := New(Config{Targets: []Target{{Purpose: PurposeExitEcho, URL: "https://api.ip.sb/geoip"}}, Prober: prober}, nil)
	m := runOne(t, engine, &fakePath{}, ItemExitIP)
	if m.Status != model.StatusSuccess || m.Text != "ExitIP: 104.28.1.1 Location: JP" {
		t.Fatalf("exit item = %+v", m)
	}
	n := ParseEchoNetwork(m.Message)
	if n.ASN != "AS13335" || n.Organization != "Cloudflare, Inc." {
		t.Fatalf("exit network = %+v (message %q)", n, m.Message)
	}
	if !strings.Contains(m.Message, "asn=AS13335") {
		t.Fatalf("message = %q", m.Message)
	}
}
