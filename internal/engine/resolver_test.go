package engine

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	D "github.com/miekg/dns"

	mresolver "github.com/metacubex/mihomo/component/resolver"

	"github.com/tideecho/tideecho/internal/model"
)

// fakeDNS answers A queries from a fixed table over UDP and records names.
type fakeDNS struct {
	addr    string
	answers map[string]string
	mu      sync.Mutex
	asked   []string
}

func (f *fakeDNS) reply(req *D.Msg) *D.Msg {
	resp := new(D.Msg)
	resp.SetReply(req)
	for _, q := range req.Question {
		name := strings.TrimSuffix(strings.ToLower(q.Name), ".")
		f.mu.Lock()
		f.asked = append(f.asked, name)
		f.mu.Unlock()
		ip, ok := f.answers[name]
		if !ok {
			resp.Rcode = D.RcodeNameError
			continue
		}
		if q.Qtype == D.TypeA {
			resp.Answer = append(resp.Answer, &D.A{
				Hdr: D.RR_Header{Name: q.Name, Rrtype: D.TypeA, Class: D.ClassINET, Ttl: 60},
				A:   net.ParseIP(ip).To4(),
			})
		}
	}
	return resp
}

func (f *fakeDNS) names() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.asked...)
}

func startFakeUDPDNS(t *testing.T, answers map[string]string) *fakeDNS {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeDNS{addr: pc.LocalAddr().String(), answers: answers}
	srv := &D.Server{PacketConn: pc, Handler: D.HandlerFunc(func(w D.ResponseWriter, req *D.Msg) {
		_ = w.WriteMsg(f.reply(req))
	})}
	go func() { _ = srv.ActivateAndServe() }()
	t.Cleanup(func() { _ = srv.Shutdown() })
	return f
}

// startFakeDoH serves RFC 8484 GET/POST queries over plain HTTP.
func startFakeDoH(t *testing.T, answers map[string]string) (*fakeDNS, *httptest.Server) {
	t.Helper()
	f := &fakeDNS{answers: answers}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var wire []byte
		if r.Method == http.MethodPost {
			wire, _ = io.ReadAll(r.Body)
		} else {
			wire, _ = base64.RawURLEncoding.DecodeString(r.URL.Query().Get("dns"))
		}
		req := new(D.Msg)
		if err := req.Unpack(wire); err != nil {
			http.Error(w, "bad query", http.StatusBadRequest)
			return
		}
		out, _ := f.reply(req).Pack()
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(out)
	}))
	t.Cleanup(srv.Close)
	f.addr = srv.Listener.Addr().String()
	return f, srv
}

// recordingSystem replaces both the Go and the Mihomo system resolvers and
// counts every use, proving that resolution never falls back to them.
type recordingSystem struct{ calls atomic.Int32 }

func (s *recordingSystem) LookupIP(context.Context, string) ([]netip.Addr, error) {
	s.calls.Add(1)
	return nil, errors.New("system resolver must not be used")
}
func (s *recordingSystem) LookupIPv4(ctx context.Context, h string) ([]netip.Addr, error) {
	return s.LookupIP(ctx, h)
}
func (s *recordingSystem) LookupIPv6(ctx context.Context, h string) ([]netip.Addr, error) {
	return s.LookupIP(ctx, h)
}
func (s *recordingSystem) ResolveECH(context.Context, string) ([]byte, error) {
	s.calls.Add(1)
	return nil, errors.New("system resolver must not be used")
}
func (s *recordingSystem) ExchangeContext(context.Context, *D.Msg) (*D.Msg, error) {
	s.calls.Add(1)
	return nil, errors.New("system resolver must not be used")
}
func (s *recordingSystem) Invalid() bool    { return true }
func (s *recordingSystem) ClearCache()      {}
func (s *recordingSystem) ResetConnection() {}

func trapSystemResolvers(t *testing.T) *recordingSystem {
	t.Helper()
	rec := &recordingSystem{}
	oldMihomo, oldGo := mresolver.SystemResolver, net.DefaultResolver
	mresolver.SystemResolver = rec
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		rec.calls.Add(1)
		return nil, errors.New("system resolver must not be used")
	}}
	t.Cleanup(func() { mresolver.SystemResolver, net.DefaultResolver = oldMihomo, oldGo })
	return rec
}

func TestServerResolverHostsChainThenConfiguredDoH(t *testing.T) {
	sys := trapSystemResolvers(t)
	// default-nameserver (UDP) bootstraps the DoH host name; the DoH server
	// answers the hosts-mapped target domain.
	doh, dohSrv := startFakeDoH(t, map[string]string{"edge.fixture.test": "198.51.100.77"})
	_, dohPort, _ := net.SplitHostPort(dohSrv.Listener.Addr().String())
	boot := startFakeUDPDNS(t, map[string]string{"doh.fixture.test": "127.0.0.1"})

	p := &model.ResolverProfile{
		Hosts:                 map[string][]string{"node-a.fixture.test": {"edge.fixture.test"}, "pinned.fixture.test": {"203.0.113.5"}},
		Nameserver:            []string{"http://doh.fixture.test:" + dohPort + "/dns-query"},
		DefaultNameserver:     []string{boot.addr},
		ProxyServerNameserver: nil, // the self-listen entry was normalized away
	}
	r, err := NewServerResolver(p)
	if err != nil || r == nil {
		t.Fatalf("NewServerResolver = %v, %v", r, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	res, err := r.Resolve(ctx, "Node-A.fixture.test")
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if res.Host != "edge.fixture.test" || len(res.IPs) != 1 || res.IPs[0].String() != "198.51.100.77" {
		t.Fatalf("resolution = %+v, want edge.fixture.test -> 198.51.100.77", res)
	}
	if got := doh.names(); len(got) == 0 || got[0] != "edge.fixture.test" {
		t.Fatalf("DoH asked %v, want the hosts target", got)
	}
	if got := boot.names(); len(got) == 0 || got[0] != "doh.fixture.test" {
		t.Fatalf("bootstrap asked %v, want only the DoH host", got)
	}

	res, err = r.Resolve(ctx, "pinned.fixture.test")
	if err != nil || len(res.IPs) != 1 || res.IPs[0].String() != "203.0.113.5" {
		t.Fatalf("hosts IP entry = %+v, %v", res, err)
	}
	if n := sys.calls.Load(); n != 0 {
		t.Fatalf("system resolver used %d times", n)
	}
}

func TestServerResolverProxyServerNameserverWins(t *testing.T) {
	sys := trapSystemResolvers(t)
	main := startFakeUDPDNS(t, map[string]string{"node.fixture.test": "192.0.2.1"})
	proxy := startFakeUDPDNS(t, map[string]string{"node.fixture.test": "192.0.2.2"})
	r, err := NewServerResolver(&model.ResolverProfile{
		Nameserver:            []string{"udp://" + main.addr},
		ProxyServerNameserver: []string{proxy.addr + "#DIRECT"},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := r.Resolve(context.Background(), "node.fixture.test")
	if err != nil || len(res.IPs) != 1 || res.IPs[0].String() != "192.0.2.2" {
		t.Fatalf("Resolve = %+v, %v; want the proxy-server-nameserver answer", res, err)
	}
	if len(main.names()) != 0 {
		t.Fatalf("nameserver was asked %v although proxy-server-nameserver is set", main.names())
	}
	if sys.calls.Load() != 0 {
		t.Fatal("system resolver used")
	}
}

func TestServerResolverFailuresDoNotFallBack(t *testing.T) {
	sys := trapSystemResolvers(t)
	// A UDP port with no listener: the configured nameserver is unreachable.
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := pc.LocalAddr().String()
	_ = pc.Close()
	r, err := NewServerResolver(&model.ResolverProfile{Nameserver: []string{dead}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err = r.Resolve(ctx, "node.fixture.test")
	var re *ResolveError
	if !errors.As(err, &re) {
		t.Fatalf("Resolve error = %v, want ResolveError", err)
	}
	if re.Cause != model.ResolveCauseTimeout && re.Cause != model.ResolveCauseUnreachable {
		t.Fatalf("cause = %q", re.Cause)
	}
	if !strings.HasPrefix(err.Error(), model.SubscriptionDNSFailurePrefix) || strings.Contains(err.Error(), dead) {
		t.Fatalf("message %q must be the address-free subscription DNS failure", err.Error())
	}

	// A name the configured server does not know.
	empty := startFakeUDPDNS(t, map[string]string{})
	r, _ = NewServerResolver(&model.ResolverProfile{Nameserver: []string{empty.addr}})
	_, err = r.Resolve(context.Background(), "missing.fixture.test")
	if !errors.As(err, &re) || re.Cause != model.ResolveCauseNoAddress {
		t.Fatalf("unknown name error = %v", err)
	}

	// A hosts loop is reported instead of spinning.
	r, _ = NewServerResolver(&model.ResolverProfile{Hosts: map[string][]string{"a.fixture.test": {"b.fixture.test"}, "b.fixture.test": {"a.fixture.test"}}})
	_, err = r.Resolve(context.Background(), "a.fixture.test")
	if !errors.As(err, &re) || re.Cause != model.ResolveCauseHostsLoop {
		t.Fatalf("loop error = %v", err)
	}
	if sys.calls.Load() != 0 {
		t.Fatal("system resolver used after a configured failure")
	}
}

func TestServerResolverProfileEdges(t *testing.T) {
	if r, err := NewServerResolver(nil); r != nil || err != nil {
		t.Fatalf("nil profile = %v, %v", r, err)
	}
	off := false
	if r, err := NewServerResolver(&model.ResolverProfile{Hosts: map[string][]string{"a.test": {"1.1.1.1"}}, UseHosts: &off}); r != nil || err != nil {
		t.Fatalf("use-hosts:false without nameservers must be inactive: %v, %v", r, err)
	}
	// Only unreachable non-system transports leave nothing to resolve with.
	if _, err := NewServerResolver(&model.ResolverProfile{Nameserver: []string{"rcode://refused"}}); err == nil {
		t.Fatal("a list without any usable nameserver must be rejected")
	}
	// Hosts only: an unmapped name is left to the kernel unchanged.
	r, err := NewServerResolver(&model.ResolverProfile{Hosts: map[string][]string{"+.cdn.test": {"192.0.2.9"}}})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := r.Resolve(context.Background(), "x.cdn.test"); err != nil || len(res.IPs) != 1 || res.IPs[0].String() != "192.0.2.9" {
		t.Fatalf("wildcard hosts = %+v, %v", res, err)
	}
	if res, err := r.Resolve(context.Background(), "other.test"); err != nil || len(res.IPs) != 0 || res.Host != "other.test" {
		t.Fatalf("unmapped = %+v, %v", res, err)
	}
	if res, _ := r.Resolve(context.Background(), "[2001:db8::1]"); len(res.IPs) != 1 || !res.IPs[0].Is6() {
		t.Fatalf("IP literal = %+v", res)
	}
}

// In Mihomo "system" and "dhcp://" mean the system resolver: such a list keeps
// the hosts table and leaves every other name to the kernel instead of failing.
func TestServerResolverSystemOnlyNameserversUseKernel(t *testing.T) {
	for _, servers := range [][]string{{"system"}, {"system://"}, {"dhcp://system"}, {"system", "dhcp://en0"}} {
		r, err := NewServerResolver(&model.ResolverProfile{Nameserver: servers})
		if err != nil || r != nil {
			t.Fatalf("%v without hosts = %v, %v; want no resolver (kernel resolves)", servers, r, err)
		}
		r, err = NewServerResolver(&model.ResolverProfile{
			Hosts:                 map[string][]string{"node.fixture.test": {"192.0.2.44"}, "alias.fixture.test": {"edge.fixture.test"}},
			ProxyServerNameserver: servers,
		})
		if err != nil || r == nil {
			t.Fatalf("%v with hosts = %v, %v", servers, r, err)
		}
		if res, err := r.Resolve(context.Background(), "node.fixture.test"); err != nil || len(res.IPs) != 1 || res.IPs[0].String() != "192.0.2.44" {
			t.Fatalf("hosts entry = %+v, %v", res, err)
		}
		if res, err := r.Resolve(context.Background(), "alias.fixture.test"); err != nil || len(res.IPs) != 0 || res.Host != "edge.fixture.test" {
			t.Fatalf("hosts domain mapping = %+v, %v", res, err)
		}
		if res, err := r.Resolve(context.Background(), "other.fixture.test"); err != nil || len(res.IPs) != 0 || res.Host != "other.fixture.test" {
			t.Fatalf("unmapped = %+v, %v; want the name left to the kernel", res, err)
		}
	}
	// A mixed list keeps using only the reachable servers.
	dnsSrv := startFakeUDPDNS(t, map[string]string{"node.fixture.test": "192.0.2.45"})
	sys := trapSystemResolvers(t)
	r, err := NewServerResolver(&model.ResolverProfile{Nameserver: []string{"system", dnsSrv.addr}})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := r.Resolve(context.Background(), "node.fixture.test"); err != nil || len(res.IPs) != 1 || res.IPs[0].String() != "192.0.2.45" {
		t.Fatalf("mixed list = %+v, %v", res, err)
	}
	if sys.calls.Load() != 0 {
		t.Fatal("system resolver used for a mixed list")
	}
}

func TestNodeEntryReusesResolvedServer(t *testing.T) {
	trapSystemResolvers(t)
	e := New(Config{}, nil)
	item := model.TestItem{ID: ItemNodeEntry, Kind: model.MetricTopology, Unit: model.UnitText, Enabled: true}
	r := newRun(e, nil, Batch{Server: "node.fixture.test", ServerIPs: []string{"198.51.100.8", "198.51.100.7"}})
	m := nodeEntryItem(context.Background(), r, item)
	if m.Status != model.StatusSuccess || m.Text != "198.51.100.7 198.51.100.8" {
		t.Fatalf("entry = %+v", m)
	}
}

func TestServerResolverNameserverPolicyMatchesPrivateDoH(t *testing.T) {
	sys := trapSystemResolvers(t)
	// Main nameserver does not know *.private.test; policy DoH resolves it.
	mainDNS := startFakeUDPDNS(t, map[string]string{"public.other.test": "192.0.2.10"})
	policyDoH, dohSrv := startFakeDoH(t, map[string]string{"hk02.speedtest.private.test": "198.51.100.214"})

	p := &model.ResolverProfile{
		Nameserver: []string{"udp://" + mainDNS.addr},
		NameserverPolicy: map[string][]string{
			"+.private.test": {dohSrv.URL + "/dns-query"},
			"geosite:cn":     {"223.5.5.5"}, // non-domain selector ignored gracefully
		},
	}
	r, err := NewServerResolver(p)
	if err != nil || r == nil {
		t.Fatalf("NewServerResolver = %v, %v", r, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Policy-matched domain resolves via policyDoH without touching mainDNS.
	res, err := r.Resolve(ctx, "hk02.speedtest.private.test")
	if err != nil {
		t.Fatalf("Resolve policy domain: %v", err)
	}
	if len(res.IPs) != 1 || res.IPs[0].String() != "198.51.100.214" {
		t.Fatalf("policy resolution = %+v, want 198.51.100.214", res)
	}
	if got := policyDoH.names(); len(got) == 0 || got[0] != "hk02.speedtest.private.test" {
		t.Fatalf("policy DoH asked %v", got)
	}
	if got := mainDNS.names(); len(got) != 0 {
		t.Fatalf("main DNS must not be queried for policy-matched domain, got %v", got)
	}

	// Unmatched domain falls through to mainDNS.
	res, err = r.Resolve(ctx, "public.other.test")
	if err != nil || len(res.IPs) != 1 || res.IPs[0].String() != "192.0.2.10" {
		t.Fatalf("unmatched domain resolution = %+v, %v", res, err)
	}
	if sys.calls.Load() != 0 {
		t.Fatal("system resolver used")
	}
}

func TestServerResolverProxyPolicyAndBootstrapAndSystemMix(t *testing.T) {
	sys := trapSystemResolvers(t)

	// 1. When proxy-server-nameserver is set, proxy-server-nameserver-policy wins
	// and nameserver-policy is not applied (matching Mihomo).
	proxyMain := startFakeUDPDNS(t, map[string]string{"other.private.test": "192.0.2.30"})
	proxyPolicy := startFakeUDPDNS(t, map[string]string{"node.edge.test": "198.51.100.31"})
	mainPolicy := startFakeUDPDNS(t, map[string]string{"other.private.test": "198.51.100.99"})

	r, err := NewServerResolver(&model.ResolverProfile{
		Nameserver:            []string{"udp://" + mainPolicy.addr},
		NameserverPolicy:      map[string][]string{"+.private.test": {"udp://" + mainPolicy.addr}},
		ProxyServerNameserver: []string{"udp://" + proxyMain.addr},
		ProxyServerNameserverPolicy: map[string][]string{
			"+.edge.test": {"udp://" + proxyPolicy.addr},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := r.Resolve(context.Background(), "node.edge.test")
	if err != nil || len(res.IPs) != 1 || res.IPs[0].String() != "198.51.100.31" {
		t.Fatalf("proxy policy = %+v, %v", res, err)
	}
	res, err = r.Resolve(context.Background(), "other.private.test")
	if err != nil || len(res.IPs) != 1 || res.IPs[0].String() != "192.0.2.30" {
		t.Fatalf("proxy main = %+v, %v (nameserver-policy must not apply when proxy-server-nameserver is set)", res, err)
	}

	// 2. Domain-named policy DoH server bootstraps via default-nameserver even
	// when main is pure IP.
	policyDoH, dohSrv := startFakeDoH(t, map[string]string{"node.boot.test": "198.51.100.40"})
	_, dohPort, _ := net.SplitHostPort(dohSrv.Listener.Addr().String())
	boot := startFakeUDPDNS(t, map[string]string{"doh.policy.test": "127.0.0.1"})
	r, err = NewServerResolver(&model.ResolverProfile{
		Nameserver:        []string{"udp://" + proxyMain.addr},
		DefaultNameserver: []string{boot.addr},
		NameserverPolicy: map[string][]string{
			"+.boot.test": {"http://doh.policy.test:" + dohPort + "/dns-query"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err = r.Resolve(context.Background(), "node.boot.test")
	if err != nil || len(res.IPs) != 1 || res.IPs[0].String() != "198.51.100.40" {
		t.Fatalf("bootstrapped policy DoH = %+v, %v", res, err)
	}
	if len(policyDoH.names()) == 0 || len(boot.names()) == 0 {
		t.Fatalf("expected policy DoH and bootstrap to be queried: doh=%v boot=%v", policyDoH.names(), boot.names())
	}

	// 3. system main + custom policy: matching domain uses policy, unmatched
	// domain is left to the kernel; system policy entry overrides custom main.
	r, err = NewServerResolver(&model.ResolverProfile{
		Nameserver:       []string{"system"},
		NameserverPolicy: map[string][]string{"+.edge.test": {"udp://" + proxyPolicy.addr}},
	})
	if err != nil || r == nil {
		t.Fatalf("system main + policy = %v, %v", r, err)
	}
	if res, err := r.Resolve(context.Background(), "node.edge.test"); err != nil || len(res.IPs) != 1 || res.IPs[0].String() != "198.51.100.31" {
		t.Fatalf("system main matched policy = %+v, %v", res, err)
	}
	if res, err := r.Resolve(context.Background(), "unmatched.test"); err != nil || len(res.IPs) != 0 || res.Host != "unmatched.test" {
		t.Fatalf("system main unmatched = %+v, %v", res, err)
	}

	r, err = NewServerResolver(&model.ResolverProfile{
		Nameserver: []string{"udp://" + proxyMain.addr},
		NameserverPolicy: map[string][]string{
			"+.edge.test":   {"udp://" + proxyPolicy.addr},
			"sys.edge.test": {"system"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res, err := r.Resolve(context.Background(), "sys.edge.test"); err != nil || len(res.IPs) != 0 || res.Host != "sys.edge.test" {
		t.Fatalf("system policy override = %+v, %v", res, err)
	}
	if sys.calls.Load() != 0 {
		t.Fatal("system resolver used")
	}
}

func TestMihomoDNSTokenEncodeParseAndResolve(t *testing.T) {
	// Nil / inactive profile encodes to empty string without error.
	if tok, err := EncodeMihomoDNSToken(nil); err != nil || tok != "" {
		t.Fatalf("nil encode = (%q, %v)", tok, err)
	}
	if tok, err := EncodeMihomoDNSToken(&model.ResolverProfile{}); err != nil || tok != "" {
		t.Fatalf("empty encode = (%q, %v)", tok, err)
	}

	useHosts := true
	orig := &model.ResolverProfile{
		Hosts: map[string][]string{
			"single.test": {"198.51.100.10"},
			"multi.test":  {"198.51.100.11", "2001:db8::11"},
		},
		UseHosts:              &useHosts,
		IPv6:                  true,
		Nameserver:            []string{"https://1.1.1.1/dns-query"},
		ProxyServerNameserver: []string{"223.5.5.5"},
		DefaultNameserver:     []string{"119.29.29.29"},
		NameserverPolicy: map[string][]string{
			"+.example.test": {"8.8.8.8"},
		},
		ProxyServerNameserverPolicy: map[string][]string{
			"+.proxy.test": {"1.0.0.1"},
		},
		FakeIPRanges: []string{"198.18.0.0/15", "fc00::/18"},
	}
	tok, err := EncodeMihomoDNSToken(orig)
	if err != nil {
		t.Fatalf("EncodeMihomoDNSToken: %v", err)
	}
	if !IsMihomoDNSToken(tok) {
		t.Fatalf("expected mihomo:// prefix, got %q", tok)
	}
	parsed, err := ParseMihomoDNSToken(tok)
	if err != nil {
		t.Fatalf("ParseMihomoDNSToken: %v", err)
	}
	if parsed == nil || !parsed.Active() || !parsed.IPv6 || !parsed.HostsEnabled() {
		t.Fatalf("parsed profile = %+v", parsed)
	}
	if got := parsed.Hosts["single.test"]; len(got) != 1 || got[0] != "198.51.100.10" {
		t.Fatalf("parsed single host = %v", got)
	}
	if got := parsed.Hosts["multi.test"]; len(got) != 2 || got[1] != "2001:db8::11" {
		t.Fatalf("parsed multi host = %v", got)
	}
	if len(parsed.ProxyServerNameserver) != 1 || parsed.ProxyServerNameserver[0] != "223.5.5.5" {
		t.Fatalf("parsed proxy-server-nameserver = %v", parsed.ProxyServerNameserver)
	}
	if len(parsed.ProxyServerNameserverPolicy["+.proxy.test"]) != 1 || parsed.ProxyServerNameserverPolicy["+.proxy.test"][0] != "1.0.0.1" {
		t.Fatalf("parsed policy = %v", parsed.ProxyServerNameserverPolicy)
	}
	if len(parsed.FakeIPRanges) != 2 {
		t.Fatalf("parsed fake-ip ranges = %v", parsed.FakeIPRanges)
	}

	// URL-safe unpadded base64 without explicit dns.enable still parses as enabled.
	rawYAML := "dns:\n  nameserver:\n    - 8.8.4.4\nhosts:\n  edge.test: 198.51.100.77\n"
	urlTok := "MIHOMO://" + base64.RawURLEncoding.EncodeToString([]byte(rawYAML))
	p2, err := ParseMihomoDNSToken(urlTok)
	if err != nil || p2 == nil || len(p2.Nameserver) != 1 || p2.Nameserver[0] != "8.8.4.4" || p2.Hosts["edge.test"][0] != "198.51.100.77" {
		t.Fatalf("ParseMihomoDNSToken(rawurl) = (%+v, %v)", p2, err)
	}

	// ResolverProfileFromDNSServers combines hosts-only mihomo token with plain DNS fallback.
	hostsOnlyTok, err := EncodeMihomoDNSToken(&model.ResolverProfile{
		Hosts: map[string][]string{"h.test": {"198.51.100.2"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	combined, err := ResolverProfileFromDNSServers([]string{hostsOnlyTok, "1.1.1.1"})
	if err != nil || combined == nil || len(combined.Hosts["h.test"]) != 1 || len(combined.Nameserver) != 1 || combined.Nameserver[0] != "1.1.1.1" {
		t.Fatalf("combined ResolverProfileFromDNSServers = (%+v, %v)", combined, err)
	}
	plainOnly, err := ResolverProfileFromDNSServers([]string{"1.1.1.1", "8.8.8.8"})
	if err != nil || plainOnly == nil || len(plainOnly.Nameserver) != 2 {
		t.Fatalf("plain ResolverProfileFromDNSServers = (%+v, %v)", plainOnly, err)
	}

	// Oversized token rejected on encode and decode.
	hugeHosts := map[string][]string{}
	for i := 0; i < 1500; i++ {
		hugeHosts["host-"+strings.Repeat("a", 20)+"-"+string(rune('a'+(i%26)))+string(rune('a'+((i/26)%26)))+string(rune('a'+((i/676)%26)))+".test"] = []string{"198.51.100.1"}
	}
	if _, err := EncodeMihomoDNSToken(&model.ResolverProfile{Hosts: hugeHosts}); err == nil {
		t.Fatal("expected oversized EncodeMihomoDNSToken to fail")
	}
	if _, err := ParseMihomoDNSToken("mihomo://" + strings.Repeat("A", MaxMihomoDNSTokenBytes+16)); err == nil {
		t.Fatal("expected oversized ParseMihomoDNSToken to fail")
	}
	if _, err := ParseMihomoDNSToken("https://1.1.1.1/dns-query"); err == nil {
		t.Fatal("expected non-mihomo token to fail")
	}
	if _, err := ParseMihomoDNSToken("mihomo://!!!not-base64!!!"); err == nil {
		t.Fatal("expected invalid base64 to fail")
	}
}
