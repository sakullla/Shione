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
