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

func TestUKCanonicalizationAndConciseRegionNames(t *testing.T) {
	for _, code := range []string{"UK", "uk", "GB", "gb"} {
		if got := CanonicalCountry(code); got != "GB" {
			t.Fatalf("CanonicalCountry(%q) = %q, want GB", code, got)
		}
		if got := Flag(code); got != "🇬🇧" {
			t.Fatalf("Flag(%q) = %q, want 🇬🇧", code, got)
		}
		if got := Region(code); got != "🇬🇧 英国" {
			t.Fatalf("Region(%q) = %q, want 🇬🇧 英国", code, got)
		}
		if got := RegionEN(code); got != "🇬🇧 United Kingdom" {
			t.Fatalf("RegionEN(%q) = %q, want 🇬🇧 United Kingdom", code, got)
		}
	}
	if n := (Databases{}).Describe(netip.MustParseAddr("198.51.100.1"), "uk"); n.Country != "GB" || !strings.Contains(n.String(), "🇬🇧 英国") {
		t.Fatalf("Describe(uk) = %+v (%s)", n, n.String())
	}

	zhCases := map[string]string{
		"HK": "🇭🇰 香港",
		"MO": "🇲🇴 澳门",
		"TW": "🇹🇼 台湾",
		"KR": "🇰🇷 韩国",
		"GB": "🇬🇧 英国",
		"AE": "🇦🇪 阿联酋",
		"ID": "🇮🇩 印尼",
		"DE": "🇩🇪 德国",
	}
	for code, want := range zhCases {
		if got := Region(code); got != want {
			t.Fatalf("Region(%q) = %q, want %q", code, got, want)
		}
	}
	enCases := map[string]string{
		"HK": "🇭🇰 Hong Kong",
		"MO": "🇲🇴 Macau",
		"TW": "🇹🇼 Taiwan",
		"KR": "🇰🇷 South Korea",
		"AE": "🇦🇪 UAE",
		"DE": "🇩🇪 Germany",
	}
	for code, want := range enCases {
		if got := RegionEN(code); got != want {
			t.Fatalf("RegionEN(%q) = %q, want %q", code, got, want)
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

func TestCountryCodeFromName(t *testing.T) {
	cases := map[string]string{
		"DE":                                   "DE",
		"uk":                                   "GB",
		"Germany":                              "DE",
		"United States":                        "US",
		"San Jose, California, United States":  "US",
		"Frankfurt, Germany":                   "DE",
		"Hong Kong":                            "HK",
		"United Kingdom":                       "GB",
		"Japan":                                "JP",
		"Singapore":                            "SG",
		"Taiwan":                               "TW",
		"South Korea":                          "KR",
		"日本":                                   "JP",
		"NotARealPlace":                        "",
	}
	for in, want := range cases {
		if got := CountryCodeFromName(in); got != want {
			t.Fatalf("CountryCodeFromName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSteamCurrencyRegionDisplayAndStrictISO(t *testing.T) {
	// Strict 2-letter ISO validation must NOT accept 3-letter currency codes.
	for _, curr := range []string{"USD", "JPY", "HKD", "TWD", "GBP", "EUR", "SGD", "KRW", "TRY", "ARS", "UAH"} {
		if got := CanonicalCountry(curr); got != "" {
			t.Fatalf("CanonicalCountry(%q) = %q, want empty (strict 2-letter ISO)", curr, got)
		}
		if got := Flag(curr); got != "" {
			t.Fatalf("Flag(%q) = %q, want empty (strict 2-letter ISO)", curr, got)
		}
		if got := CanonicalCurrency(strings.ToLower(curr)); got != curr {
			t.Fatalf("CanonicalCurrency(%q) = %q, want %q", strings.ToLower(curr), got, curr)
		}
	}

	cases := []struct {
		code      string
		country   string
		badge     string
		regionZH  string
		regionEN  string
	}{
		{"USD", "US", "🇺🇸 USD", "🇺🇸 美国 (USD)", "🇺🇸 United States (USD)"},
		{"jpy", "JP", "🇯🇵 JPY", "🇯🇵 日本 (JPY)", "🇯🇵 Japan (JPY)"},
		{"HKD", "HK", "🇭🇰 HKD", "🇭🇰 香港 (HKD)", "🇭🇰 Hong Kong (HKD)"},
		{"TWD", "TW", "🇹🇼 TWD", "🇹🇼 台湾 (TWD)", "🇹🇼 Taiwan (TWD)"},
		{"GBP", "GB", "🇬🇧 GBP", "🇬🇧 英国 (GBP)", "🇬🇧 United Kingdom (GBP)"},
		{"EUR", "", "🇪🇺 EUR", "🇪🇺 欧元区 (EUR)", "🇪🇺 Eurozone (EUR)"},
		{"SGD", "SG", "🇸🇬 SGD", "🇸🇬 新加坡 (SGD)", "🇸🇬 Singapore (SGD)"},
		{"KRW", "KR", "🇰🇷 KRW", "🇰🇷 韩国 (KRW)", "🇰🇷 South Korea (KRW)"},
		{"TRY", "TR", "🇹🇷 TRY", "🇹🇷 土耳其 (TRY)", "🇹🇷 Turkey (TRY)"},
		{"ARS", "AR", "🇦🇷 ARS", "🇦🇷 阿根廷 (ARS)", "🇦🇷 Argentina (ARS)"},
		{"UAH", "UA", "🇺🇦 UAH", "🇺🇦 乌克兰 (UAH)", "🇺🇦 Ukraine (UAH)"},
	}
	for _, tc := range cases {
		if got := CurrencyCountry(tc.code); got != tc.country {
			t.Fatalf("CurrencyCountry(%q) = %q, want %q", tc.code, got, tc.country)
		}
		if got := CurrencyBadge(tc.code); got != tc.badge {
			t.Fatalf("CurrencyBadge(%q) = %q, want %q", tc.code, got, tc.badge)
		}
		if got := Region(tc.code); got != tc.regionZH {
			t.Fatalf("Region(%q) = %q, want %q", tc.code, got, tc.regionZH)
		}
		if got := RegionEN(tc.code); got != tc.regionEN {
			t.Fatalf("RegionEN(%q) = %q, want %q", tc.code, got, tc.regionEN)
		}
	}

	// Unknown 3-letter codes stay untouched and return empty for currency helpers.
	if CanonicalCurrency("ZZZ") != "" || CurrencyBadge("ZZZ") != "" || CurrencyRegion("ZZZ") != "" {
		t.Fatalf("unexpected match for unknown currency ZZZ")
	}
	if Region("ZZZ") != "ZZZ" || RegionEN("ZZZ") != "ZZZ" {
		t.Fatalf("Region(ZZZ) = %q / %q", Region("ZZZ"), RegionEN("ZZZ"))
	}
}
