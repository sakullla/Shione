package engine

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"
	"time"

	D "github.com/miekg/dns"

	"github.com/tideecho/tideecho/internal/model"
)

func TestIsFakeIPAndFilterFakeIPs(t *testing.T) {
	extra := ParseFakeIPPrefixes([]string{"198.18.0.1/16", "100.64.0.0/10", "not-a-cidr", ""})
	if len(extra) != 2 {
		t.Fatalf("ParseFakeIPPrefixes len = %d, want 2 (%v)", len(extra), extra)
	}

	fakeAddrs := []string{
		"198.18.0.1",
		"198.19.255.254",
		"::ffff:198.18.12.34",
		"fc00::1",
		"fc00:3fff:ffff::1",
		"100.64.1.2",
	}
	for _, s := range fakeAddrs {
		ip := netip.MustParseAddr(s)
		if !IsFakeIP(ip, extra) {
			t.Errorf("IsFakeIP(%s) = false, want true", s)
		}
	}

	realAddrs := []string{
		"198.17.255.255",
		"198.20.0.1",
		"fc00:4000::1",
		"93.184.216.34",
		"2001:db8::1",
	}
	for _, s := range realAddrs {
		ip := netip.MustParseAddr(s)
		if IsFakeIP(ip, extra) {
			t.Errorf("IsFakeIP(%s) = true, want false", s)
		}
	}

	mixed := []netip.Addr{
		netip.MustParseAddr("198.18.0.5"),
		netip.MustParseAddr("93.184.216.34"),
		netip.MustParseAddr("fc00::5"),
		netip.MustParseAddr("100.64.0.9"),
	}
	real, filtered := FilterFakeIPs(mixed, extra)
	if filtered != 3 || len(real) != 1 || real[0].String() != "93.184.216.34" {
		t.Fatalf("FilterFakeIPs = (%v, %d), want ([93.184.216.34], 3)", real, filtered)
	}
}

func startMultiAnswerUDPDNS(t *testing.T, answers map[string][]string) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &D.Server{PacketConn: pc, Handler: D.HandlerFunc(func(w D.ResponseWriter, req *D.Msg) {
		resp := new(D.Msg)
		resp.SetReply(req)
		for _, q := range req.Question {
			name := q.Name
			key := name
			if len(key) > 0 && key[len(key)-1] == '.' {
				key = key[:len(key)-1]
			}
			for _, rawIP := range answers[key] {
				ip := net.ParseIP(rawIP)
				if ip4 := ip.To4(); ip4 != nil && q.Qtype == D.TypeA {
					resp.Answer = append(resp.Answer, &D.A{
						Hdr: D.RR_Header{Name: name, Rrtype: D.TypeA, Class: D.ClassINET, Ttl: 60},
						A:   ip4,
					})
				} else if ip4 == nil && q.Qtype == D.TypeAAAA {
					resp.Answer = append(resp.Answer, &D.AAAA{
						Hdr:  D.RR_Header{Name: name, Rrtype: D.TypeAAAA, Class: D.ClassINET, Ttl: 60},
						AAAA: ip,
					})
				}
			}
		}
		_ = w.WriteMsg(resp)
	})}
	go func() { _ = srv.ActivateAndServe() }()
	t.Cleanup(func() { _ = srv.Shutdown() })
	return pc.LocalAddr().String()
}

func TestServerResolverRejectsAndFiltersFakeIP(t *testing.T) {
	ns := startMultiAnswerUDPDNS(t, map[string][]string{
		"only-fake.fixture.test":   {"198.18.0.7"},
		"custom-fake.fixture.test": {"100.64.10.20"},
		"mixed.fixture.test":       {"198.18.0.8", "198.51.100.44"},
		"v6-fake.fixture.test":     {"fc00::9"},
	})
	p := &model.ResolverProfile{
		Hosts: map[string][]string{
			"host-fake.fixture.test":  {"198.18.0.99"},
			"host-mixed.fixture.test": {"198.18.0.100", "203.0.113.10"},
		},
		Nameserver:   []string{"udp://" + ns},
		IPv6:         true,
		FakeIPRanges: []string{"100.64.0.0/10"},
	}
	r, err := NewServerResolver(p)
	if err != nil || r == nil {
		t.Fatalf("NewServerResolver: %v, %v", r, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Literal, hosts-mapped, default-range, IPv6-range and custom-range Fake-IPs must be rejected.
	for _, target := range []string{
		"198.18.0.10",
		"fc00::123",
		"100.64.1.1",
		"host-fake.fixture.test",
		"only-fake.fixture.test",
		"custom-fake.fixture.test",
		"v6-fake.fixture.test",
	} {
		_, err := r.Resolve(ctx, target)
		var re *ResolveError
		if !errors.As(err, &re) || re.Cause != model.ResolveCauseFakeIP {
			t.Fatalf("Resolve(%q) err = %v, want ResolveCauseFakeIP", target, err)
		}
	}

	// Mixed Fake-IP + real IP keeps only real IPs.
	for _, tc := range []struct {
		host string
		want string
	}{
		{"host-mixed.fixture.test", "203.0.113.10"},
		{"mixed.fixture.test", "198.51.100.44"},
	} {
		res, err := r.Resolve(ctx, tc.host)
		if err != nil {
			t.Fatalf("Resolve(%q) unexpected err: %v", tc.host, err)
		}
		if len(res.IPs) != 1 || res.IPs[0].String() != tc.want {
			t.Fatalf("Resolve(%q) IPs = %v, want [%s]", tc.host, res.IPs, tc.want)
		}
	}
}

func TestTopologyNodeEntryAndIPv4PreferredFilterFakeIP(t *testing.T) {
	// 1. ipv4PreferredPath skips Fake-IPv4 and falls back to dialing original hostname through NodePath.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer srv.Close()

	var (
		mu       sync.Mutex
		dialedTo []string
	)
	base := &fakeIPDialPath{
		targetAddr: srv.Listener.Addr().String(),
		onDial: func(addr string) {
			mu.Lock()
			dialedTo = append(dialedTo, addr)
			mu.Unlock()
		},
	}
	wrapped := &ipv4PreferredPath{
		NodePath: base,
		lookupIPv4: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("198.18.0.55")}, nil
		},
	}
	client := wrapped.HTTPClient(2 * time.Second)
	resp, err := client.Get("http://api.example.test/check")
	if err != nil {
		t.Fatalf("HTTP GET via ipv4PreferredPath: %v", err)
	}
	_ = resp.Body.Close()
	mu.Lock()
	defer mu.Unlock()
	if len(dialedTo) != 1 || dialedTo[0] != "api.example.test:80" {
		t.Fatalf("dialed addresses = %v, want [api.example.test:80] (must skip 198.18.0.55)", dialedTo)
	}

	// 2. nodeEntryItem rejects literal Fake-IP.
	eng := New(Config{BackendID: "b1"}, nil)
	sel := model.ItemSelection{
		Offered:  []model.TestItem{{ID: ItemNodeEntry, Label: "节点入口", Kind: model.MetricTopology, Unit: model.UnitText, Enabled: true}},
		Selected: []string{ItemNodeEntry},
	}
	ms := eng.RunNode(context.Background(), base, Batch{
		TaskID: "t1", NodeID: "n1", BackendID: "b1", Attempt: 1,
		Server: "198.18.0.22", Selection: &sel, Selected: sel.Selected,
	})
	if len(ms) != 1 || ms[0].Status != model.StatusFailed {
		t.Fatalf("nodeEntryItem for literal Fake-IP = %+v, want failed", ms)
	}
	if zh, en, ok := model.FriendlyReason(ms[0].Message); !ok || zh == "" || en == "" {
		t.Fatalf("nodeEntryItem Fake-IP reason not friendly: %q", ms[0].Message)
	}
}

type fakeIPDialPath struct {
	targetAddr string
	onDial     func(addr string)
}

func (p *fakeIPDialPath) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if p.onDial != nil {
		p.onDial(address)
	}
	var d net.Dialer
	return d.DialContext(ctx, "tcp", p.targetAddr)
}

func (p *fakeIPDialPath) DialPacket(context.Context, string, string) (net.Conn, error) {
	return nil, errors.New("udp not supported")
}

func (p *fakeIPDialPath) HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: &http.Transport{DialContext: p.DialContext},
	}
}

func (p *fakeIPDialPath) TLSClient(timeout time.Duration, cfg *tls.Config) *http.Client {
	return &http.Client{
		Timeout:   timeout,
		Transport: &http.Transport{DialContext: p.DialContext, TLSClientConfig: cfg},
	}
}

func (p *fakeIPDialPath) Describe() string { return "fakeip-test" }

func (p *fakeIPDialPath) SupportsUDP() bool { return false }
