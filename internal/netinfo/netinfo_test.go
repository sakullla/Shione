package netinfo

import (
	"net/netip"
	"strings"
	"testing"
)

func TestMaskAddressForms(t *testing.T) {
	for _, s := range []string{"dial tcp 192.0.2.81:443: timeout", "https://[2001:db8:aaaa::1]:8443", "[fe80::1%eth0]:443", "::ffff:192.0.2.81", "IP:192.0.2.81", "node:2001:db8:aaaa::1", "edge192.0.2.81:8080"} {
		got := Mask(s)
		if got == s || strings.Contains(got, "192.0.2.") || strings.Contains(got, "db8") || strings.Contains(got, "fe80") {
			t.Fatal(got)
		}
	}
	if got := Mask("AS123 · 32.5 Mbps"); got != "AS123 · 32.5 Mbps" {
		t.Fatal(got)
	}
}
func TestNetworkPrefixAndFlag(t *testing.T) {
	for ip, cidr := range map[string]string{"192.0.2.81": "192.0.2.0/24", "::ffff:192.0.2.83": "192.0.2.0/24", "2001:db8:12:1212::9": "2001:db8:12::/48"} {
		n := (Databases{}).Describe(netip.MustParseAddr(ip), "JP")
		if n.CIDR != cidr || !strings.Contains(n.String(), "🇯🇵 日本") || strings.Contains(n.String(), ip) {
			t.Fatal(n)
		}
	}
}

// meta-rules-dat ships country.mmdb in the MaxMind layout (sometimes with
// lower-case codes) and geoip.metadb in the meta-geoip0 layout, whose values
// are a code string or an array of list tags.
func TestMetaRulesCountryFormats(t *testing.T) {
	dir := t.TempDir()
	maxmind := writeFile(t, dir+"/country.mmdb", buildMMDB(t, "GeoLite2-Country", 1, []mmdbRange{
		{"1.1.1.0/24", map[string]any{"country": map[string]any{"iso_code": "au"}}},
		{"8.8.8.0/24", map[string]any{"registered_country": map[string]any{"iso_code": "US"}}},
		{"10.0.0.0/8", map[string]any{"country": map[string]any{"iso_code": "PRIVATE"}}},
		// Real releases tag anycast ranges with list names instead of a country.
		{"104.16.0.0/13", map[string]any{"country": map[string]any{"iso_code": "CLOUDFLARE"}}},
	}))
	d, err := Open(maxmind, "")
	if err != nil {
		t.Fatal(err)
	}
	for ip, want := range map[string]string{"1.1.1.1": "AU", "8.8.8.8": "US", "10.1.2.3": "", "104.16.0.1": "", "9.9.9.9": ""} {
		if got := d.Describe(netip.MustParseAddr(ip), "").Country; got != want {
			t.Fatalf("%s: country %q, want %q", ip, got, want)
		}
	}
	// A country already reported by the echo service is kept.
	if got := d.Describe(netip.MustParseAddr("1.1.1.1"), "JP").Country; got != "JP" {
		t.Fatalf("echo country overridden: %q", got)
	}

	metadb := writeFile(t, dir+"/geoip.metadb", buildMMDB(t, "Meta-geoip0", 1, []mmdbRange{
		{"1.1.1.0/24", "cn"},
		{"8.8.8.0/24", []any{"google", "us"}},
		{"10.0.0.0/8", []any{"private"}},
	}))
	d, err = Open(metadb, "")
	if err != nil {
		t.Fatal(err)
	}
	for ip, want := range map[string]string{"1.1.1.1": "CN", "8.8.8.8": "US", "10.1.2.3": ""} {
		n := d.Describe(netip.MustParseAddr(ip), "")
		if n.Country != want {
			t.Fatalf("meta-geoip0 %s: country %q, want %q", ip, n.Country, want)
		}
		if want != "" && !strings.Contains(n.String(), Flag(want)) {
			t.Fatalf("meta-geoip0 %s: %s", ip, n)
		}
	}
}
