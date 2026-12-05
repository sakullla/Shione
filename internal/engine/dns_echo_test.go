package engine

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/nodes"
)

// ipAPIEchoBody is a reply of edns.ip-api.com/json.
const ipAPIEchoBody = `{"dns":{"geo":"United States - Google","ip":"172.253.226.36"},"edns":{"geo":"Japan - NTT","ip":"203.0.113.0"}}`

func TestParseDNSEcho(t *testing.T) {
	for _, tc := range []struct {
		name, body          string
		ok                  bool
		ip, region, isp, ec string
	}{
		{"ip-api", ipAPIEchoBody, true, "172.253.226.36", "US", "Google", "203.0.113.0"},
		{"hong kong alias", `{"dns":{"geo":"Hong Kong - HKT","ip":"203.0.113.9"}}`, true, "203.0.113.9", "HK", "HKT", ""},
		{"resolver object with code", `{"resolver":{"ip":"2001:db8::1","country_code":"jp","org":"IIJ"}}`, true, "2001:db8::1", "JP", "IIJ", ""},
		{"uk uppercase code canonicalizes to GB", `{"resolver":{"ip":"203.0.113.2","country_code":"UK","org":"Cloudflare"}}`, true, "203.0.113.2", "GB", "Cloudflare", ""},
		{"uk lowercase code canonicalizes to GB", `{"resolver":{"ip":"203.0.113.3","countryCode":"uk","isp":"BT"}}`, true, "203.0.113.3", "GB", "BT", ""},
		{"uk geo prefix canonicalizes to GB", `{"dns":{"geo":"UK - Cloudflare","ip":"203.0.113.4"}}`, true, "203.0.113.4", "GB", "Cloudflare", ""},
		{"united kingdom geo canonicalizes to GB", `{"dns":{"geo":"United Kingdom - Google","ip":"203.0.113.5"}}`, true, "203.0.113.5", "GB", "Google", ""},
		{"unknown country name kept", `{"dns":{"geo":"Atlantis - Sea","ip":"198.51.100.1"}}`, true, "198.51.100.1", "Atlantis", "Sea", ""},
		{"no resolver", `{"edns":{"ip":"1.2.3.0"}}`, false, "", "", "", ""},
		{"trace text", "fl=1\nip=1.1.1.1\nloc=US\n", false, "", "", "", ""},
		{"bad ip", `{"dns":{"ip":"nope"}}`, false, "", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseDNSEcho(tc.body)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v (%+v)", ok, tc.ok, got)
			}
			if !ok {
				return
			}
			if got.ResolverIP != tc.ip || got.Region != tc.region || got.ISP != tc.isp || got.ClientSubnet != tc.ec {
				t.Fatalf("echo = %+v", got)
			}
		})
	}
}

// dnsEchoEngine runs the DNS item against one target with a canned HTTP
// prober, recording the requested URLs.
func dnsEchoEngine(t *testing.T, target Target, handler func(req FetchRequest) (FetchResult, error)) (*Engine, *fakeProber) {
	t.Helper()
	prober := &fakeProber{handler: handler}
	return New(Config{Targets: []Target{target}, Prober: prober}, nil), prober
}

// TestDNSEchoModeResolvesRegion: the default EDNS echo target is fetched
// through the node with a fresh random label and its resolver region decides
// the item.
func TestDNSEchoModeResolvesRegion(t *testing.T) {
	engine, prober := dnsEchoEngine(t, Target{Purpose: PurposeDNS, URL: DefaultDNSEchoURL}, func(req FetchRequest) (FetchResult, error) {
		return FetchResult{StatusCode: 200, Body: ipAPIEchoBody}, nil
	})
	path := &fakePath{}
	m := runOne(t, engine, path, ItemDNSRegion)
	if m.Status != model.StatusSuccess || m.Text != "US" || m.HasValue {
		t.Fatalf("dns echo = %+v", m)
	}
	for _, want := range []string{"DNSRegion", "resolver=172.253.226.36", "isp=Google", "ecs=203.0.113.0 (Japan - NTT)"} {
		if !strings.Contains(m.Message, want) {
			t.Fatalf("message %q lacks %q", m.Message, want)
		}
	}
	m2 := runOne(t, engine, path, ItemDNSRegion)
	if m2.Status != model.StatusSuccess {
		t.Fatalf("second dns echo = %+v", m2)
	}
	prober.mu.Lock()
	defer prober.mu.Unlock()
	if len(prober.requests) != 2 {
		t.Fatalf("requests = %d", len(prober.requests))
	}
	hosts := map[string]bool{}
	for i, req := range prober.requests {
		u, err := url.Parse(req.URL)
		if err != nil {
			t.Fatal(err)
		}
		label, rest, _ := strings.Cut(u.Hostname(), ".")
		if strings.Contains(req.URL, DNSEchoPlaceholder) || rest != "edns.ip-api.com" || len(label) != 32 {
			t.Fatalf("request URL = %q, want a random label under edns.ip-api.com", req.URL)
		}
		if prober.pathSeen[i] != NodePath(path) {
			t.Fatalf("dns echo did not go through the node path")
		}
		hosts[u.Hostname()] = true
	}
	if len(hosts) != 2 {
		t.Fatalf("random label reused across queries: %v", hosts)
	}
	if path.attempts.Load() != 0 {
		t.Fatalf("echo mode sent raw DNS packets through the node (%d dials)", path.attempts.Load())
	}
}

// TestDNSEchoModeFailureClasses covers the echo-mode outcomes: an
// unreachable echo is failed with a readable cause, a reply without a
// resolver is unknown.
func TestDNSEchoModeFailureClasses(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result FetchResult
		err    error
		status model.MeasurementStatus
		owner  model.FailureOwner
		msg    string
	}{
		{"node unreachable", FetchResult{NodeErr: errors.New("proxy refused")}, errors.New("proxy refused"), model.StatusFailed, model.OwnerNode, "DNS 回显目标不可达"},
		{"target unreachable", FetchResult{}, errors.New("connection reset by peer"), model.StatusFailed, model.OwnerTarget, "DNS 回显目标不可达"},
		{"no echo", FetchResult{StatusCode: 200, Body: `{"status":"fail"}`}, nil, model.StatusUnknown, model.OwnerNone, "DNS 回显无结果"},
		{"http error", FetchResult{StatusCode: 503}, nil, model.StatusUnknown, model.OwnerNone, "HTTP 503"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine, _ := dnsEchoEngine(t, Target{Purpose: PurposeDNS, URL: DefaultDNSEchoURL}, func(FetchRequest) (FetchResult, error) {
				return tc.result, tc.err
			})
			m := runOne(t, engine, &fakePath{}, ItemDNSRegion)
			if m.Status != tc.status || m.FailureOwner != tc.owner || !strings.Contains(m.Message, tc.msg) {
				t.Fatalf("dns echo %s = %+v", tc.name, m)
			}
		})
	}
}

// TestDNSLegacyHTTPSTargetNeverGetsDNSPackets: the old default
// https://1.1.1.1/cdn-cgi/trace target without a region table is treated as
// an echo URL (HTTP), never as a DNS server on port 443.
func TestDNSLegacyHTTPSTargetNeverGetsDNSPackets(t *testing.T) {
	engine, _ := dnsEchoEngine(t, Target{Purpose: PurposeDNS, URL: "https://1.1.1.1/cdn-cgi/trace"}, func(FetchRequest) (FetchResult, error) {
		return FetchResult{StatusCode: 200, Body: "fl=1\nip=203.0.113.7\nloc=US\n"}, nil
	})
	path := &fakePath{}
	m := runOne(t, engine, path, ItemDNSRegion)
	if m.Status != model.StatusUnknown || strings.Contains(m.Message, "invalid dns tcp packet size") {
		t.Fatalf("legacy target = %+v", m)
	}
	if path.attempts.Load() != 0 {
		t.Fatalf("legacy target produced %d raw dials", path.attempts.Load())
	}
}

// dnsRecordingPath records raw DNS dials (TCP and UDP) and fails them with
// scripted errors.
type dnsRecordingPath struct {
	fakePath
	mu     sync.Mutex
	dialed []string
}

func (p *dnsRecordingPath) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	p.mu.Lock()
	p.dialed = append(p.dialed, network+"/"+address)
	p.mu.Unlock()
	return p.fakePath.DialContext(ctx, network, address)
}

func (p *dnsRecordingPath) DialPacket(ctx context.Context, network, address string) (net.Conn, error) {
	p.mu.Lock()
	p.dialed = append(p.dialed, network+"/"+address)
	p.mu.Unlock()
	return p.fakePath.DialPacket(ctx, network, address)
}

// TestDNSTableModeClassification covers the region-table mode through the
// native prober: DNS goes to port 53 (never 443 of an https URL), an
// adapter without UDP is unsupported, an unreachable resolver is failed and a
// misconfigured target names the fix.
func TestDNSTableModeClassification(t *testing.T) {
	for _, tc := range []struct {
		name   string
		target Target
		path   *dnsRecordingPath
		status model.MeasurementStatus
		owner  model.FailureOwner
		msg    string
		dial   string
	}{
		{
			name:   "udp unsupported",
			target: Target{Purpose: PurposeDNS, URL: "https://dns-echo.example.test/", Match: "region=JP:203.0.113.1"},
			path:   &dnsRecordingPath{fakePath: fakePath{udpErr: &nodes.Error{Kind: nodes.ErrorUDPUnsupported, Message: "udp not supported", Err: nodes.ErrUDPUnsupported}, tcpErr: errors.New("connection reset by peer")}},
			status: model.StatusUnsupported, owner: model.OwnerNode, msg: "节点不支持 UDP", dial: "dns-echo.example.test:53",
		},
		{
			name:   "target unreachable",
			target: Target{Purpose: PurposeDNS, URL: "https://dns-echo.example.test/", Match: "region=JP:203.0.113.1"},
			path:   &dnsRecordingPath{fakePath: fakePath{udpErr: errors.New("i/o timeout"), tcpErr: errors.New("connection refused")}},
			status: model.StatusTimeout, owner: model.OwnerTarget, msg: "DNS 查询超时", dial: "dns-echo.example.test:53",
		},
		{
			name:   "explicit port",
			target: Target{Purpose: PurposeDNS, URL: "http://dns-echo.example.test:5353/", Match: "region=JP:203.0.113.1"},
			path:   &dnsRecordingPath{fakePath: fakePath{udpErr: errors.New("network unreachable"), tcpErr: errors.New("connection refused")}},
			status: model.StatusFailed, owner: model.OwnerTarget, msg: "DNS 回显目标不可达", dial: "dns-echo.example.test:5353",
		},
		{
			name:   "ip host without name",
			target: Target{Purpose: PurposeDNS, URL: "https://1.1.1.1/", Match: "region=US:1.1.1.1"},
			path:   &dnsRecordingPath{},
			status: model.StatusFailed, owner: model.OwnerBackend, msg: "name=",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := New(Config{Targets: []Target{tc.target}}, nil)
			m := runOne(t, engine, tc.path, ItemDNSRegion)
			if m.Status != tc.status || m.FailureOwner != tc.owner || !strings.Contains(m.Message, tc.msg) {
				t.Fatalf("%s = %+v", tc.name, m)
			}
			tc.path.mu.Lock()
			defer tc.path.mu.Unlock()
			for _, d := range tc.path.dialed {
				if strings.HasSuffix(d, ":443") {
					t.Fatalf("DNS packet sent to the https port: %v", tc.path.dialed)
				}
			}
			if tc.dial != "" && (len(tc.path.dialed) == 0 || !strings.HasSuffix(tc.path.dialed[0], tc.dial)) {
				t.Fatalf("dialed = %v, want %s", tc.path.dialed, tc.dial)
			}
		})
	}
}

// TestDNSTableQueryName: name= wins (with placeholder expansion); a domain
// host gets a random label; an IP host without name= is a config error.
func TestDNSTableQueryName(t *testing.T) {
	name, err := dnsTableQueryName(&Target{URL: "http://8.8.8.8/", Match: "region=US:1.1.1.1,name=" + DNSEchoPlaceholder + ".whoami.example."})
	if err != nil || !strings.HasSuffix(name, ".whoami.example") || strings.Contains(name, DNSEchoPlaceholder) {
		t.Fatalf("name= query = %q, %v", name, err)
	}
	name, err = dnsTableQueryName(&Target{URL: "https://echo.example.test/", Match: "region=US:1.1.1.1"})
	if err != nil || !strings.HasSuffix(name, ".echo.example.test") || name == "echo.example.test" {
		t.Fatalf("domain query = %q, %v", name, err)
	}
	if _, err := dnsTableQueryName(&Target{URL: "https://1.1.1.1/", Match: "region=US:1.1.1.1"}); !errors.Is(err, errDNSConfig) {
		t.Fatalf("ip host err = %v", err)
	}
}
