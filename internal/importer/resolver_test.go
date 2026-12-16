package importer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

// sssShapedConfig mirrors the shape of a real full client configuration
// (redacted): node servers depend on hosts and a private DoH nameserver, and
// proxy-server-nameserver points back at the client's own dns.listen.
const sssShapedConfig = `
mixed-port: 7890
mode: rule
hosts:
  node-a.fixture.test: edge-a.fixture.test
  node-b.fixture.test: [192.0.2.10, 192.0.2.11]
  "+.lan.fixture.test": lan
dns:
  enable: true
  listen: 0.0.0.0:1053
  ipv6: false
  use-hosts: true
  enhanced-mode: fake-ip
  fake-ip-range: 198.18.0.1/16
  default-nameserver:
    - 223.5.5.5
  nameserver:
    - https://doh.private.fixture.test/dns-query/secret-path
    - udp://127.0.0.1:1053
  proxy-server-nameserver:
    - udp://127.0.0.1:1053
  nameserver-policy:
    "geosite:cn": 223.5.5.5
proxies:
  - name: A
    type: trojan
    server: node-a.fixture.test
    port: 443
    password: secret
  - name: B
    type: ss
    server: node-b.fixture.test
    port: 8388
    cipher: aes-128-gcm
    password: secret
rules:
  - MATCH,DIRECT
`

func TestImportExtractsResolverProfile(t *testing.T) {
	rep := New(Options{}).Import(context.Background(), Request{Kind: KindNativeYAML, Content: sssShapedConfig})
	if rep.Failed() || len(rep.Nodes) != 2 {
		t.Fatalf("import failed: %+v", rep.Failures)
	}
	p := rep.Resolver
	if p == nil || !p.Active() {
		t.Fatalf("resolver profile missing: %+v", p)
	}
	wantHosts := map[string][]string{
		"node-a.fixture.test": {"edge-a.fixture.test"},
		"node-b.fixture.test": {"192.0.2.10", "192.0.2.11"},
	}
	if !reflect.DeepEqual(p.Hosts, wantHosts) {
		t.Fatalf("hosts = %v, want %v (\"lan\" entries are dropped)", p.Hosts, wantHosts)
	}
	if !reflect.DeepEqual(p.Nameserver, []string{"https://doh.private.fixture.test/dns-query/secret-path"}) {
		t.Fatalf("nameserver = %v; the self dns.listen entry must be removed", p.Nameserver)
	}
	if len(p.ProxyServerNameserver) != 0 {
		t.Fatalf("proxy-server-nameserver = %v; pointing at dns.listen means use nameserver", p.ProxyServerNameserver)
	}
	if got := p.ServerNameservers(); !reflect.DeepEqual(got, p.Nameserver) {
		t.Fatalf("server nameservers = %v", got)
	}
	if !reflect.DeepEqual(p.DefaultNameserver, []string{"223.5.5.5"}) || p.Listen != "0.0.0.0:1053" || p.IPv6 {
		t.Fatalf("profile = %+v", p)
	}
	if p.UseHosts == nil || !*p.UseHosts {
		t.Fatalf("use-hosts = %v", p.UseHosts)
	}
	if !reflect.DeepEqual(p.FakeIPRanges, []string{"198.18.0.0/16"}) {
		t.Fatalf("fake_ip_ranges = %v, want [198.18.0.0/16]", p.FakeIPRanges)
	}

	// The report is serialized to clients; the profile must never be part of it.
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"doh.private.fixture.test", "secret-path", "edge-a.fixture.test", "nameserver", "resolver"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("report JSON leaks %q: %s", secret, raw)
		}
	}
}

func TestImportResolverProfileVariants(t *testing.T) {
	// A plain proxy list has no profile.
	rep := New(Options{}).Import(context.Background(), Request{Kind: KindAuto, Content: "proxies:\n  - {name: a, type: ss, server: 1.2.3.4, port: 1, cipher: aes-128-gcm, password: x}\n"})
	if len(rep.Nodes) != 1 || rep.Resolver != nil {
		t.Fatalf("plain list nodes=%d profile = %+v", len(rep.Nodes), rep.Resolver)
	}

	// dns.enable false: Mihomo resolves with the system resolver, only hosts apply.
	disabled := strings.Replace(sssShapedConfig, "enable: true", "enable: false", 1)
	rep = New(Options{}).Import(context.Background(), Request{Kind: KindAuto, Content: disabled})
	if p := rep.Resolver; p == nil || len(p.Nameserver)+len(p.ProxyServerNameserver)+len(p.DefaultNameserver) != 0 || len(p.Hosts) != 2 {
		t.Fatalf("disabled dns profile = %+v", rep.Resolver)
	}

	// A real proxy-server-nameserver and a LAN nameserver are kept.
	custom := strings.Replace(sssShapedConfig, "  proxy-server-nameserver:\n    - udp://127.0.0.1:1053\n",
		"  proxy-server-nameserver:\n    - tls://1.1.1.1\n    - 192.168.1.1:1053\n", 1)
	rep = New(Options{}).Import(context.Background(), Request{Kind: KindAuto, Content: custom})
	if p := rep.Resolver; p == nil || !reflect.DeepEqual(p.ProxyServerNameserver, []string{"tls://1.1.1.1", "192.168.1.1:1053"}) {
		t.Fatalf("custom proxy-server-nameserver = %+v", rep.Resolver)
	}

	// The same document delivered as a base64 subscription body.
	rep = New(Options{}).Import(context.Background(), Request{Kind: KindAuto, Content: base64.StdEncoding.EncodeToString([]byte(sssShapedConfig))})
	if rep.Resolver == nil || len(rep.Resolver.Hosts) != 2 {
		t.Fatalf("base64 profile = %+v (failures %+v)", rep.Resolver, rep.Failures)
	}
}

func TestDropSelfListen(t *testing.T) {
	cases := []struct {
		listen string
		in     []string
		want   []string
	}{
		{"0.0.0.0:53", []string{"127.0.0.1", "udp://0.0.0.0:53", "tcp://localhost:53", "192.168.1.1", "8.8.8.8"}, []string{"192.168.1.1", "8.8.8.8"}},
		{":1053", []string{"127.0.0.1:1053", "[::1]:1053", "127.0.0.1:53", "tls://127.0.0.1:1053"}, []string{"127.0.0.1:53", "tls://127.0.0.1:1053"}},
		{"", []string{"127.0.0.1"}, []string{"127.0.0.1"}},
	}
	for _, tc := range cases {
		got := dropSelfListen(tc.in, tc.listen)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("dropSelfListen(%v, %q) = %v, want %v", tc.in, tc.listen, got, tc.want)
		}
	}
}

// Sub-Store returns only proxies; the hosts/dns settings are read from the
// original subscription document instead of being dropped silently.
func TestSubStoreURLKeepsOriginalResolverProfile(t *testing.T) {
	var originUA string
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		originUA = r.UserAgent()
		_, _ = w.Write([]byte(sssShapedConfig))
	}))
	defer origin.Close()
	subStore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("proxies:\n  - {name: A, type: trojan, server: node-a.fixture.test, port: 443, password: secret}\n"))
	}))
	defer subStore.Close()

	rep := New(Options{SubStore: NewSubStoreConfig(subStore.URL)}).Import(context.Background(), Request{Kind: KindSubscriptionURL, URL: origin.URL + "/sub"})
	if rep.Failed() || len(rep.Nodes) != 1 {
		t.Fatalf("import: %+v", rep.Failures)
	}
	if originUA != "clash.meta" {
		t.Fatalf("original subscription read with User-Agent %q, want a Mihomo-style agent", originUA)
	}
	if rep.Resolver == nil || len(rep.Resolver.Hosts) == 0 || len(rep.Resolver.Nameserver) == 0 {
		t.Fatalf("resolver = %+v, want the original document's hosts/dns", rep.Resolver)
	}
	if len(rep.Warnings) != 0 {
		t.Fatalf("warnings = %v", rep.Warnings)
	}

	// A base64-encoded original document works the same way.
	encoded := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString([]byte(sssShapedConfig))))
	}))
	defer encoded.Close()
	rep = New(Options{SubStore: NewSubStoreConfig(subStore.URL)}).Import(context.Background(), Request{Kind: KindSubscriptionURL, URL: encoded.URL})
	if rep.Resolver == nil || len(rep.Resolver.Hosts) == 0 {
		t.Fatalf("base64 original: resolver = %+v", rep.Resolver)
	}
}

func TestSubStoreURLWarnsWhenOriginalUnreadable(t *testing.T) {
	subStore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("proxies:\n  - {name: A, type: trojan, server: node-a.fixture.test, port: 443, password: secret}\n"))
	}))
	defer subStore.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer origin.Close()

	rep := New(Options{SubStore: NewSubStoreConfig(subStore.URL)}).Import(context.Background(), Request{Kind: KindSubscriptionURL, URL: origin.URL + "/sub?token=secret"})
	if rep.Failed() || len(rep.Nodes) != 1 {
		t.Fatalf("the Sub-Store import itself must succeed: %+v", rep.Failures)
	}
	if rep.Resolver != nil {
		t.Fatalf("resolver = %+v", rep.Resolver)
	}
	if len(rep.Warnings) != 1 || rep.Warnings[0] != SubStoreResolverUnknownWarning {
		t.Fatalf("warnings = %v, want one bilingual notice", rep.Warnings)
	}
	if strings.Contains(rep.Warnings[0], "secret") || !strings.Contains(rep.Warnings[0], "hosts/DNS") {
		t.Fatalf("warning = %q", rep.Warnings[0])
	}

	// A share-link original (no hosts/dns to lose) adds no warning.
	links := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("trojan://secret@node-a.fixture.test:443#A\n"))
	}))
	defer links.Close()
	rep = New(Options{SubStore: NewSubStoreConfig(subStore.URL)}).Import(context.Background(), Request{Kind: KindSubscriptionURL, URL: links.URL})
	if rep.Resolver != nil || len(rep.Warnings) != 0 {
		t.Fatalf("share-link original: resolver=%+v warnings=%v", rep.Resolver, rep.Warnings)
	}
}

// A slow original subscription does not hold the import for the full fetch
// timeout: the extra read is bounded and only costs the warning.
func TestSubStoreURLOriginalReadIsBounded(t *testing.T) {
	saved := resolverOriginTimeout
	resolverOriginTimeout = 200 * time.Millisecond
	defer func() { resolverOriginTimeout = saved }()

	release := make(chan struct{})
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer origin.Close()
	defer close(release)
	subStore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("proxies:\n  - {name: A, type: trojan, server: node-a.fixture.test, port: 443, password: secret}\n"))
	}))
	defer subStore.Close()

	start := time.Now()
	// The configured download timeout is longer than the bound.
	rep := New(Options{SubStore: NewSubStoreConfig(subStore.URL), Fetch: FetchConfig{Timeout: time.Minute}}).Import(context.Background(), Request{Kind: KindSubscriptionURL, URL: origin.URL + "/sub"})
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("import waited %v for the original subscription", elapsed)
	}
	if rep.Failed() || len(rep.Nodes) != 1 {
		t.Fatalf("import: %+v", rep.Failures)
	}
	if rep.Resolver != nil || len(rep.Warnings) != 1 || rep.Warnings[0] != SubStoreResolverUnknownWarning {
		t.Fatalf("resolver=%+v warnings=%v", rep.Resolver, rep.Warnings)
	}
}

// Content converted by Sub-Store keeps the hosts/dns of the submitted document.
func TestSubStoreContentKeepsResolverProfile(t *testing.T) {
	subStore := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","data":{"processed":[{"name":"A","type":"trojan","server":"node-a.fixture.test","port":443,"password":"x"}]}}`))
	}))
	defer subStore.Close()
	encoded := base64.StdEncoding.EncodeToString([]byte(sssShapedConfig))
	rep := New(Options{SubStore: NewSubStoreConfig(subStore.URL)}).Import(context.Background(), Request{Kind: KindBase64File, Content: encoded})
	if rep.Failed() || rep.Resolver == nil || len(rep.Resolver.Hosts) == 0 {
		t.Fatalf("failures=%+v resolver=%+v", rep.Failures, rep.Resolver)
	}
}

func TestImportExtractsFakeIPRangesOnlyProfile(t *testing.T) {
	doc := `
dns:
  enable: true
  fake-ip-range: 100.64.0.1/10
  fake-ip-range6: fd00:1234::1/48
proxies:
  - {name: A, type: ss, server: 1.2.3.4, port: 8388, cipher: aes-128-gcm, password: x}
`
	rep := New(Options{}).Import(context.Background(), Request{Kind: KindNativeYAML, Content: doc})
	if rep.Failed() || rep.Resolver == nil {
		t.Fatalf("import failed or resolver nil: failures=%+v resolver=%+v", rep.Failures, rep.Resolver)
	}
	want := []string{"100.64.0.0/10", "fd00:1234::/48"}
	if !reflect.DeepEqual(rep.Resolver.FakeIPRanges, want) {
		t.Fatalf("FakeIPRanges = %v, want %v", rep.Resolver.FakeIPRanges, want)
	}
	// Fake-IP ranges alone do not activate custom DNS nameserver resolution.
	if rep.Resolver.Active() {
		t.Fatal("FakeIPRanges-only profile must not mark Active()=true")
	}
}

func TestImportExtractsNameserverPolicyAndProxyPolicy(t *testing.T) {
	doc := `
dns:
  enable: true
  listen: 127.0.0.1:1053
  default-nameserver: [119.29.29.29, 114.114.114.114]
  nameserver: ['https://doh.pub/dns-query']
  nameserver-policy:
    "+.Provider.Example, +.Alt.Example": ['https://198.51.100.10:8080/dns-query', '127.0.0.1:1053']
    "single.example": 'https://198.51.100.11:8080/dns-query'
    "selfonly.example": ['udp://127.0.0.1:1053']
    "geosite:cn": 223.5.5.5
    "rule-set:direct,private": 119.29.29.29
  proxy-server-nameserver-policy:
    "+.edge.example": ['https://198.51.100.12:8080/dns-query']
proxies:
  - {name: A, type: anytls, server: hk01.provider.example, port: 443, password: secret, sni: cdn.example, skip-cert-verify: true}
`
	rep := New(Options{}).Import(context.Background(), Request{Kind: KindNativeYAML, Content: doc})
	if rep.Failed() || len(rep.Nodes) != 1 || rep.Resolver == nil {
		t.Fatalf("import failed: failures=%+v resolver=%+v", rep.Failures, rep.Resolver)
	}
	wantPolicy := map[string][]string{
		"+.provider.example": {"https://198.51.100.10:8080/dns-query"},
		"+.alt.example":      {"https://198.51.100.10:8080/dns-query"},
		"single.example":     {"https://198.51.100.11:8080/dns-query"},
	}
	if !reflect.DeepEqual(rep.Resolver.NameserverPolicy, wantPolicy) {
		t.Fatalf("NameserverPolicy = %v, want %v", rep.Resolver.NameserverPolicy, wantPolicy)
	}
	wantProxyPolicy := map[string][]string{
		"+.edge.example": {"https://198.51.100.12:8080/dns-query"},
	}
	if !reflect.DeepEqual(rep.Resolver.ProxyServerNameserverPolicy, wantProxyPolicy) {
		t.Fatalf("ProxyServerNameserverPolicy = %v, want %v", rep.Resolver.ProxyServerNameserverPolicy, wantProxyPolicy)
	}

	// Report JSON must never leak private DoH endpoints from nameserver-policy.
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"198.51.100.10", "198.51.100.11", "198.51.100.12", "nameserver"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("report JSON leaks %q: %s", secret, raw)
		}
	}

	// dns.enable: false drops policy entries just like nameserver entries.
	disabled := strings.Replace(doc, "enable: true", "enable: false", 1)
	rep = New(Options{}).Import(context.Background(), Request{Kind: KindNativeYAML, Content: disabled})
	if rep.Resolver != nil {
		t.Fatalf("disabled dns profile = %+v, want nil", rep.Resolver)
	}
}

func TestDirectSubscriptionFetchSendsMihomoUserAgent(t *testing.T) {
	var seenUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenUA = r.UserAgent()
		if strings.Contains(strings.ToLower(seenUA), "clash") {
			_, _ = w.Write([]byte(`
dns:
  enable: true
  nameserver: ['https://doh.pub/dns-query']
  nameserver-policy:
    "+.provider.example": ['https://198.51.100.10:8080/dns-query']
proxies:
  - {name: HK, type: anytls, server: hk.provider.example, port: 443, password: secret, sni: cdn.example, skip-cert-verify: true}
`))
			return
		}
		_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString([]byte("anytls://secret@hk.provider.example:443/?sni=cdn.example&insecure=1#HK"))))
	}))
	defer srv.Close()

	// Default FetchConfig sends clash.meta so providers return full Mihomo YAML with dns.
	rep := New(Options{}).Import(context.Background(), Request{Kind: KindSubscriptionURL, URL: srv.URL + "/sub"})
	if rep.Failed() || len(rep.Nodes) != 1 {
		t.Fatalf("import failed: failures=%+v nodes=%d", rep.Failures, len(rep.Nodes))
	}
	if seenUA != "clash.meta" {
		t.Fatalf("direct fetch User-Agent = %q, want clash.meta", seenUA)
	}
	if rep.Resolver == nil || len(rep.Resolver.NameserverPolicy["+.provider.example"]) != 1 {
		t.Fatalf("resolver policy missing on direct fetch: %+v", rep.Resolver)
	}

	// Explicit FetchConfig.UserAgent override is still honored.
	rep = New(Options{Fetch: FetchConfig{UserAgent: "CustomAgent/1.0"}}).Import(context.Background(), Request{Kind: KindSubscriptionURL, URL: srv.URL + "/sub"})
	if rep.Failed() || len(rep.Nodes) != 1 {
		t.Fatalf("custom UA import failed: failures=%+v", rep.Failures)
	}
	if seenUA != "CustomAgent/1.0" {
		t.Fatalf("custom User-Agent = %q, want CustomAgent/1.0", seenUA)
	}
}
