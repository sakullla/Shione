package engine

import (
	"net/netip"
	"strings"
)

var defaultFakeIPPrefixes = []netip.Prefix{
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("fc00::/18"),
}

// DefaultFakeIPPrefixes returns a copy of the built-in Fake-IP CIDR ranges
// (RFC 2544 benchmark 198.18.0.0/15 used by Clash/Mihomo/sing-box and the
// fc00::/18 IPv6 Fake-IP block).
func DefaultFakeIPPrefixes() []netip.Prefix {
	out := make([]netip.Prefix, len(defaultFakeIPPrefixes))
	copy(out, defaultFakeIPPrefixes)
	return out
}

// ParseFakeIPPrefixes parses subscription-declared fake-ip-range /
// fake-ip-range6 CIDR strings (tolerating non-canonical host bits such as
// "198.18.0.1/16") into masked netip.Prefix values. Invalid entries are
// ignored.
func ParseFakeIPPrefixes(ranges []string) []netip.Prefix {
	if len(ranges) == 0 {
		return nil
	}
	out := make([]netip.Prefix, 0, len(ranges))
	seen := make(map[netip.Prefix]struct{}, len(ranges))
	for _, raw := range ranges {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(s)
		if err != nil {
			continue
		}
		prefix = prefix.Masked()
		if _, dup := seen[prefix]; dup {
			continue
		}
		seen[prefix] = struct{}{}
		out = append(out, prefix)
	}
	return out
}

// IsFakeIP reports whether addr belongs to the built-in Fake-IP ranges
// (198.18.0.0/15, fc00::/18) or any extra subscription-declared prefix.
func IsFakeIP(addr netip.Addr, extra []netip.Prefix) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	for _, p := range defaultFakeIPPrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	for _, p := range extra {
		if p.IsValid() && p.Contains(addr) {
			return true
		}
	}
	return false
}

// FilterFakeIPs returns the unmapped addresses from addrs that are not
// Fake-IPs, together with the count of addresses removed.
func FilterFakeIPs(addrs []netip.Addr, extra []netip.Prefix) (real []netip.Addr, filtered int) {
	if len(addrs) == 0 {
		return nil, 0
	}
	real = make([]netip.Addr, 0, len(addrs))
	for _, addr := range addrs {
		ip := addr.Unmap()
		if !ip.IsValid() {
			continue
		}
		if IsFakeIP(ip, extra) {
			filtered++
			continue
		}
		real = append(real, ip)
	}
	return real, filtered
}
