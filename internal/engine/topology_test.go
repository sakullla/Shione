package engine

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/model"
)

func TestIPRiskConnectionClosed(t *testing.T) {
	const endpoint = "https://api.ipapi.is/"
	closed := &url.Error{Op: "Get", URL: endpoint, Err: errors.New("remote: closed")}
	for _, tc := range []struct {
		name       string
		first      FetchResult
		second     FetchResult
		wantCalls  int
		wantStatus model.MeasurementStatus
	}{
		{"recovers", FetchResult{Err: closed}, FetchResult{StatusCode: 200, Body: "15"}, 2, model.StatusSuccess},
		{"closes twice", FetchResult{Err: closed}, FetchResult{Err: closed}, 2, model.StatusUnknown},
		{"rate limited", FetchResult{StatusCode: 429}, FetchResult{}, 1, model.StatusRestricted},
		{"node dial failed", FetchResult{NodeErr: closed, Err: closed}, FetchResult{}, 1, model.StatusFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			prober := &fakeProber{handler: func(req FetchRequest) (FetchResult, error) {
				calls++
				if req.URL != endpoint || req.Header["X-Test"] != "risk" {
					t.Errorf("unexpected request: %+v", req)
				}
				if calls == 1 {
					return tc.first, nil
				}
				return tc.second, nil
			}}
			path := &fakePath{}
			eng := New(Config{Targets: []Target{{Purpose: PurposeIPRisk, URL: endpoint, HTTPHeader: "X-Test: risk"}}, Prober: prober}, nil)
			m := runOne(t, eng, path, ItemIPRisk)
			if calls != tc.wantCalls || m.Status != tc.wantStatus {
				t.Fatalf("%d requests, measurement %+v", calls, m)
			}
			for _, observed := range prober.pathSeen {
				if observed != path {
					t.Fatal("request used a different node")
				}
			}
			if m.Status == model.StatusUnknown && (m.HasValue || m.FailureOwner != model.OwnerNone || !strings.Contains(m.Message, "remote: closed")) {
				t.Fatalf("unexpected inconclusive result: %+v", m)
			}
			if m.Status == model.StatusSuccess && (!m.HasValue || m.Value != 15) {
				t.Fatalf("unexpected risk score: %+v", m)
			}
		})
	}
}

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

func TestIPRiskStructuredJSONAndPlainFallback(t *testing.T) {
	runIPRisk := func(t *testing.T, status int, body string) model.Measurement {
		t.Helper()
		prober := &fakeProber{handler: func(FetchRequest) (FetchResult, error) {
			return FetchResult{StatusCode: status, Body: body}, nil
		}}
		eng := New(Config{
			Targets: []Target{{Purpose: PurposeIPRisk, URL: "https://api.ipapi.is/"}},
			Prober:  prober,
		}, nil)
		return runOne(t, eng, &fakePath{}, ItemIPRisk)
	}

	t.Run("ipapi.is structured JSON", func(t *testing.T) {
		body := `{
			"ip": "1.2.3.4",
			"is_datacenter": true,
			"is_proxy": true,
			"is_vpn": false,
			"is_tor": false,
			"is_mobile": false,
			"is_abuser": false,
			"company": {"name": "Cloud Inc", "abuser_score": "0.0023 (Low)", "type": "hosting"},
			"asn": {"asn": 13335, "abuser_score": "0.001 (Very Low)", "type": "isp"}
		}`
		m := runIPRisk(t, 200, body)
		if m.Status != model.StatusSuccess || !m.HasValue || m.Value != 0.23 {
			t.Fatalf("ipapi.is measurement = %+v", m)
		}
		if m.IPQuality == nil || m.IPQuality.Score == nil || *m.IPQuality.Score != 0.23 {
			t.Fatalf("IPQuality score = %+v", m.IPQuality)
		}
		if m.IPQuality.RiskLevel != "low" || m.IPQuality.IPType != "hosting" {
			t.Fatalf("IPQuality level/type = %+v", m.IPQuality)
		}
		if m.IPQuality.Proxy == nil || !*m.IPQuality.Proxy || m.IPQuality.VPN == nil || *m.IPQuality.VPN || m.IPQuality.Tor == nil || *m.IPQuality.Tor {
			t.Fatalf("IPQuality flags = %+v", m.IPQuality)
		}
		if m.IPQuality.Native != nil {
			t.Fatalf("missing Native must stay nil, got %v", *m.IPQuality.Native)
		}
	})

	t.Run("custom structured JSON with all attributes", func(t *testing.T) {
		body := `{"score":68,"risk_level":"high","ip_type":"residential","native":true,"proxy":false,"vpn":true,"tor":false,"tags":["clean"]}`
		m := runIPRisk(t, 200, body)
		if m.Status != model.StatusSuccess || !m.HasValue || m.Value != 68 {
			t.Fatalf("custom JSON measurement = %+v", m)
		}
		q := m.IPQuality
		if q == nil || q.RiskLevel != "high" || q.IPType != "residential" ||
			q.Native == nil || !*q.Native || q.VPN == nil || !*q.VPN ||
			len(q.Tags) != 1 || q.Tags[0] != "clean" {
			t.Fatalf("custom IPQuality = %+v", q)
		}
	})

	t.Run("ratio score normalized to 0-100", func(t *testing.T) {
		m := runIPRisk(t, 200, `{"score":0.42,"usage_type":"Mobile","is_proxy":false}`)
		if m.Status != model.StatusSuccess || !m.HasValue || m.Value != 42 {
			t.Fatalf("ratio JSON = %+v", m)
		}
		if m.IPQuality == nil || m.IPQuality.RiskLevel != "medium" || m.IPQuality.IPType != "mobile" {
			t.Fatalf("ratio IPQuality = %+v", m.IPQuality)
		}
	})

	t.Run("JSON without score preserves structured attributes", func(t *testing.T) {
		m := runIPRisk(t, 200, `{"is_datacenter":true,"is_proxy":true}`)
		if m.Status != model.StatusSuccess || m.HasValue {
			t.Fatalf("scoreless JSON = %+v", m)
		}
		if m.IPQuality == nil || m.IPQuality.Score != nil || m.IPQuality.IPType != "hosting" || m.IPQuality.Proxy == nil || !*m.IPQuality.Proxy {
			t.Fatalf("scoreless IPQuality = %+v", m.IPQuality)
		}
	})

	t.Run("JSON without quality fields does not misparse IP or status code", func(t *testing.T) {
		for _, body := range []string{
			`{"error":"rate limit 50 exceeded"}`,
			`{"ip":"1.2.3.4","country":"US"}`,
			`{"status":"fail","code":40,"message":"invalid key"}`,
			`{}`,
		} {
			m := runIPRisk(t, 200, body)
			if m.Status != model.StatusUnknown || m.HasValue || m.IPQuality != nil {
				t.Fatalf("JSON %s => %+v, want StatusUnknown without value/IPQuality", body, m)
			}
		}
	})

	t.Run("plain numeric fallback preserves legacy behavior", func(t *testing.T) {
		m := runIPRisk(t, 200, "15")
		if m.Status != model.StatusSuccess || !m.HasValue || m.Value != 15 || m.Text != "15" || m.IPQuality != nil {
			t.Fatalf("plain fallback = %+v", m)
		}
	})

	t.Run("403 and 429 are restricted", func(t *testing.T) {
		for _, code := range []int{403, 429} {
			m := runIPRisk(t, code, `{"error":"denied"}`)
			if m.Status != model.StatusRestricted || m.FailureOwner != model.OwnerTarget {
				t.Fatalf("HTTP %d = %+v, want restricted/target", code, m)
			}
		}
	})
}
