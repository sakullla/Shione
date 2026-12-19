package worker

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	mresolver "github.com/metacubex/mihomo/component/resolver"
	D "github.com/miekg/dns"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
)

// recordingPathFactory records the configuration each node is built with.
type recordingPathFactory struct {
	mu    sync.Mutex
	built map[string]model.ProxyNode
}

func (f *recordingPathFactory) Build(node model.ProxyNode) (engine.NodePath, func() error, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.built == nil {
		f.built = map[string]model.ProxyNode{}
	}
	f.built[node.Name] = node
	return directPath{}, func() error { return nil }, nil
}

func (f *recordingPathFactory) node(name string) (model.ProxyNode, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, ok := f.built[name]
	return n, ok
}

// startUDPDNS answers A queries from answers and counts queries per name.
func startUDPDNS(t *testing.T, answers map[string]string) (string, func(string) int) {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	asked := map[string]int{}
	srv := &D.Server{PacketConn: pc, Handler: D.HandlerFunc(func(w D.ResponseWriter, req *D.Msg) {
		resp := new(D.Msg)
		resp.SetReply(req)
		for _, q := range req.Question {
			name := strings.TrimSuffix(strings.ToLower(q.Name), ".")
			mu.Lock()
			asked[name]++
			mu.Unlock()
			if ip, ok := answers[name]; ok && q.Qtype == D.TypeA {
				resp.Answer = append(resp.Answer, &D.A{Hdr: D.RR_Header{Name: q.Name, Rrtype: D.TypeA, Class: D.ClassINET, Ttl: 60}, A: net.ParseIP(ip).To4()})
			}
		}
		_ = w.WriteMsg(resp)
	})}
	go func() { _ = srv.ActivateAndServe() }()
	t.Cleanup(func() { _ = srv.Shutdown() })
	return pc.LocalAddr().String(), func(name string) int {
		mu.Lock()
		defer mu.Unlock()
		return asked[name]
	}
}

type trappedSystem struct{ calls atomic.Int32 }

func (s *trappedSystem) fail() error { s.calls.Add(1); return errors.New("system resolver used") }
func (s *trappedSystem) LookupIP(context.Context, string) ([]netip.Addr, error) {
	return nil, s.fail()
}
func (s *trappedSystem) LookupIPv4(context.Context, string) ([]netip.Addr, error) {
	return nil, s.fail()
}
func (s *trappedSystem) LookupIPv6(context.Context, string) ([]netip.Addr, error) {
	return nil, s.fail()
}
func (s *trappedSystem) ResolveECH(context.Context, string) ([]byte, error) { return nil, s.fail() }
func (s *trappedSystem) ExchangeContext(context.Context, *D.Msg) (*D.Msg, error) {
	return nil, s.fail()
}
func (s *trappedSystem) Invalid() bool    { return true }
func (s *trappedSystem) ClearCache()      {}
func (s *trappedSystem) ResetConnection() {}

func trapSystem(t *testing.T) *trappedSystem {
	t.Helper()
	s := &trappedSystem{}
	oldMihomo, oldGo := mresolver.SystemResolver, net.DefaultResolver
	mresolver.SystemResolver = s
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		return nil, s.fail()
	}}
	t.Cleanup(func() { mresolver.SystemResolver, net.DefaultResolver = oldMihomo, oldGo })
	return s
}

func entrySelection() model.ItemSelection {
	return model.ItemSelection{
		Offered:  []model.TestItem{{ID: engine.ItemNodeEntry, Label: "节点入口", Kind: model.MetricTopology, Unit: model.UnitText, Enabled: true}},
		Selected: []string{engine.ItemNodeEntry},
	}
}

// sssFixture is a redacted full client configuration of the shape that
// motivated R16: hosts maps the node domain to another domain, nameserver is
// a private resolver, proxy-server-nameserver points at the client's own
// dns.listen.
const sssFixture = `
hosts:
  node-a.fixture.test: edge-a.fixture.test
dns:
  enable: true
  listen: 0.0.0.0:1053
  ipv6: false
  nameserver:
    - udp://NAMESERVER
  proxy-server-nameserver:
    - udp://127.0.0.1:1053
proxies:
  - {name: A, type: trojan, server: node-a.fixture.test, port: 443, password: secret}
  - {name: B, type: ss, server: 192.0.2.44, port: 8388, cipher: aes-128-gcm, password: secret}
`

func importFixture(t *testing.T, nameserver string) *importer.Report {
	t.Helper()
	rep := importer.New(importer.Options{}).Import(context.Background(), importer.Request{
		Kind: importer.KindAuto, Content: strings.Replace(sssFixture, "NAMESERVER", nameserver, 1),
	})
	if rep.Failed() || len(rep.Nodes) != 2 || rep.Resolver == nil {
		t.Fatalf("fixture import: failures=%+v nodes=%d resolver=%v", rep.Failures, len(rep.Nodes), rep.Resolver)
	}
	return rep
}

func measurementFor(t *testing.T, res ExecResult, node string) model.Measurement {
	t.Helper()
	for _, m := range res.Measurements {
		if m.NodeID == node {
			return m
		}
	}
	t.Fatalf("no measurement for %s in %+v", node, res.Measurements)
	return model.Measurement{}
}

func TestLocalExecutorResolvesWithSubscriptionDNS(t *testing.T) {
	sys := trapSystem(t)
	ns, asked := startUDPDNS(t, map[string]string{"edge-a.fixture.test": "198.51.100.21"})
	rep := importFixture(t, ns)
	paths := &recordingPathFactory{}
	exec := NewLocalExecutor(LocalOptions{BackendID: "local", Paths: paths})
	res, err := exec.Run(context.Background(), ExecRequest{
		TaskID: "task-dns", BackendID: "local", Attempt: 1, Nodes: rep.Nodes,
		Selection: entrySelection(), Resolver: rep.Resolver,
	})
	if err != nil {
		t.Fatal(err)
	}
	a, ok := paths.node("A")
	if !ok {
		t.Fatalf("node A was not built: %+v", res.Measurements)
	}
	if a.Config["server"] != "198.51.100.21" || a.Config["sni"] != "node-a.fixture.test" {
		t.Fatalf("node A config server=%v sni=%v; want the configured-DNS address and the original domain as SNI", a.Config["server"], a.Config["sni"])
	}
	if a.Server != "node-a.fixture.test" {
		t.Fatalf("node identity server = %q, must stay the subscription domain", a.Server)
	}
	if asked("edge-a.fixture.test") == 0 || asked("node-a.fixture.test") != 0 {
		t.Fatal("the nameserver must be asked for the hosts target, not the original name")
	}
	if b, _ := paths.node("B"); b.Config["server"] != "192.0.2.44" || b.Config["sni"] != nil {
		t.Fatalf("IP node B changed: %v", b.Config)
	}
	entry := measurementFor(t, res, rep.Nodes[0].InstanceID)
	if entry.Status != model.StatusSuccess || entry.Text != "198.51.100.21" {
		t.Fatalf("entry item must reuse the configured resolution: %+v", entry)
	}
	if n := sys.calls.Load(); n != 0 {
		t.Fatalf("system resolver used %d times", n)
	}
	// The imported snapshot itself is never rewritten.
	if rep.Nodes[0].Config["server"] != "node-a.fixture.test" {
		t.Fatal("ExecRequest nodes were mutated")
	}
}

// These tests exercise ordinary system resolution. Do not depend on the
// host's DNS, which may synthesize Fake-IP answers even for reserved .test names.
func fixtureSystemDNS(t *testing.T) {
	t.Helper()
	address, _ := startUDPDNS(t, map[string]string{"node-a.fixture.test": "198.51.100.21"})
	old := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}}
	t.Cleanup(func() { net.DefaultResolver = old })
}

func TestLocalExecutorWithoutResolverIsUnchanged(t *testing.T) {
	fixtureSystemDNS(t)
	ns, _ := startUDPDNS(t, map[string]string{"edge-a.fixture.test": "198.51.100.21"})
	rep := importFixture(t, ns)
	paths := &recordingPathFactory{}
	exec := NewLocalExecutor(LocalOptions{BackendID: "local", Paths: paths})
	// An old control service sends no resolver field.
	if _, err := exec.Run(context.Background(), ExecRequest{
		TaskID: "task-old", BackendID: "local", Attempt: 1, Nodes: rep.Nodes, Selection: entrySelection(),
	}); err != nil {
		t.Fatal(err)
	}
	a, _ := paths.node("A")
	if a.Config["server"] != "node-a.fixture.test" || a.Config["sni"] != nil {
		t.Fatalf("without a resolver the config must stay as imported: %v", a.Config)
	}
}

func TestLocalExecutorConfiguredDNSFailureDoesNotFallBack(t *testing.T) {
	sys := trapSystem(t)
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dead := pc.LocalAddr().String()
	_ = pc.Close()
	rep := importFixture(t, dead)
	paths := &recordingPathFactory{}
	exec := NewLocalExecutor(LocalOptions{BackendID: "local", Paths: paths})
	res, err := exec.Run(context.Background(), ExecRequest{
		TaskID: "task-dead", BackendID: "local", Attempt: 1, Nodes: rep.Nodes,
		Selection: entrySelection(), Resolver: rep.Resolver, Params: Params{SingleTimeoutSeconds: 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, built := paths.node("A"); built {
		t.Fatal("node A must not be built with an unresolved server")
	}
	m := measurementFor(t, res, rep.Nodes[0].InstanceID)
	if m.Status != model.StatusFailed || !strings.HasPrefix(m.Message, model.SubscriptionDNSFailurePrefix) {
		t.Fatalf("measurement = %+v, want the subscription DNS failure", m)
	}
	if strings.Contains(m.Message, dead) || strings.Contains(m.Message, "127.0.0.1") {
		t.Fatalf("failure message leaks the nameserver: %q", m.Message)
	}
	if zh, en, ok := model.FriendlyReason(m.Message); !ok || !strings.HasPrefix(zh, model.SubscriptionDNSFailurePrefix) || !strings.Contains(en, "subscription DNS") {
		t.Fatalf("friendly reason = %q / %q / %v", zh, en, ok)
	}
	// The IP node is unaffected.
	if _, built := paths.node("B"); !built {
		t.Fatal("IP node B must still run")
	}
	if sys.calls.Load() != 0 {
		t.Fatal("system resolver used as a fallback")
	}
}

// Hosts maps the node domain to another domain and the subscription has no
// nameserver (dns disabled): the kernel dials the mapped domain through the
// system resolver, so the entry item must resolve that same mapped domain.
func TestLocalExecutorHostsOnlyDomainMappingEntryUsesMappedHost(t *testing.T) {
	ns, asked := startUDPDNS(t, map[string]string{"edge-a.fixture.test": "198.51.100.31", "node-a.fixture.test": "203.0.113.99"})
	oldGo := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "udp", ns)
	}}
	t.Cleanup(func() { net.DefaultResolver = oldGo })

	rep := importer.New(importer.Options{}).Import(context.Background(), importer.Request{Kind: importer.KindAuto, Content: `
hosts:
  node-a.fixture.test: edge-a.fixture.test
dns:
  enable: false
proxies:
  - {name: A, type: trojan, server: node-a.fixture.test, port: 443, password: secret}
`})
	if rep.Failed() || len(rep.Nodes) != 1 || rep.Resolver == nil {
		t.Fatalf("import: %+v resolver=%v", rep.Failures, rep.Resolver)
	}
	paths := &recordingPathFactory{}
	exec := NewLocalExecutor(LocalOptions{BackendID: "local", Paths: paths})
	res, err := exec.Run(context.Background(), ExecRequest{
		TaskID: "task-hosts", BackendID: "local", Attempt: 1, Nodes: rep.Nodes,
		Selection: entrySelection(), Resolver: rep.Resolver,
	})
	if err != nil {
		t.Fatal(err)
	}
	a, ok := paths.node("A")
	if !ok || a.Config["server"] != "edge-a.fixture.test" || a.Config["sni"] != "node-a.fixture.test" {
		t.Fatalf("node A config = %v; want the mapped domain dialed with the original SNI", a.Config)
	}
	entry := measurementFor(t, res, rep.Nodes[0].InstanceID)
	if entry.Status != model.StatusSuccess || entry.Text != "198.51.100.31" {
		t.Fatalf("entry = %+v; want the address of the mapped domain", entry)
	}
	if asked("node-a.fixture.test") != 0 {
		t.Fatal("the original domain was resolved for the entry item")
	}
}

// A dns section whose nameservers are only "system" resolves like Mihomo: the
// kernel resolves the node domain itself; nothing fails.
func TestLocalExecutorSystemOnlyNameserverDoesNotFail(t *testing.T) {
	fixtureSystemDNS(t)
	rep := importer.New(importer.Options{}).Import(context.Background(), importer.Request{Kind: importer.KindAuto, Content: `
dns:
  enable: true
  nameserver: [system, "dhcp://system"]
proxies:
  - {name: A, type: trojan, server: node-a.fixture.test, port: 443, password: secret}
`})
	if rep.Failed() || len(rep.Nodes) != 1 {
		t.Fatalf("import: %+v", rep.Failures)
	}
	paths := &recordingPathFactory{}
	exec := NewLocalExecutor(LocalOptions{BackendID: "local", Paths: paths})
	res, err := exec.Run(context.Background(), ExecRequest{
		TaskID: "task-system", BackendID: "local", Attempt: 1, Nodes: rep.Nodes,
		Selection: entrySelection(), Resolver: rep.Resolver,
	})
	if err != nil {
		t.Fatal(err)
	}
	a, ok := paths.node("A")
	if !ok || a.Config["server"] != "node-a.fixture.test" || a.Config["sni"] != nil {
		t.Fatalf("node A must be built unchanged: %v (%+v)", a.Config, res.Measurements)
	}
	for _, m := range res.Measurements {
		if strings.HasPrefix(m.Message, model.SubscriptionDNSFailurePrefix) {
			t.Fatalf("system-only nameservers must not fail: %+v", m)
		}
	}
}

func TestResolveTimeoutHasFloor(t *testing.T) {
	if got := resolveTimeout(Params{SingleTimeoutSeconds: 1}); got != minResolveTimeout {
		t.Fatalf("floor = %v", got)
	}
	if got := resolveTimeout(Params{SingleTimeoutSeconds: 20}); got != 20*time.Second {
		t.Fatalf("timeout = %v", got)
	}
	ips := []netip.Addr{netip.MustParseAddr("2001:db8::1"), netip.MustParseAddr("192.0.2.1")}
	if chooseServerIP(ips, "").String() != "192.0.2.1" || chooseServerIP(ips, "ipv6-prefer").String() != "2001:db8::1" {
		t.Fatal("ip-version preference not applied")
	}
}

func TestLocalExecutorFakeIPGuardWithoutSubscriptionResolver(t *testing.T) {
	oldLookup := systemLookupNetIP
	t.Cleanup(func() { systemLookupNetIP = oldLookup })

	systemLookupNetIP = func(_ context.Context, host string) ([]netip.Addr, error) {
		switch host {
		case "fake-only.fixture.test":
			return []netip.Addr{netip.MustParseAddr("198.18.0.5"), netip.MustParseAddr("fc00::5")}, nil
		case "mixed.fixture.test":
			return []netip.Addr{netip.MustParseAddr("198.18.0.6"), netip.MustParseAddr("198.51.100.42")}, nil
		case "custom-fake.fixture.test":
			return []netip.Addr{netip.MustParseAddr("100.64.0.8")}, nil
		default:
			return nil, errors.New("nxdomain")
		}
	}

	nodes := []model.ProxyNode{
		{InstanceID: "n-fake", Name: "FakeDomain", Protocol: "trojan", Server: "fake-only.fixture.test", Port: 443,
			Config: map[string]any{"name": "FakeDomain", "type": "trojan", "server": "fake-only.fixture.test", "port": 443, "password": "secret"}},
		{InstanceID: "n-mixed", Name: "MixedDomain", Protocol: "trojan", Server: "mixed.fixture.test", Port: 443,
			Config: map[string]any{"name": "MixedDomain", "type": "trojan", "server": "mixed.fixture.test", "port": 443, "password": "secret"}},
		{InstanceID: "n-literal", Name: "LiteralFake", Protocol: "ss", Server: "198.18.0.9", Port: 8388,
			Config: map[string]any{"name": "LiteralFake", "type": "ss", "server": "198.18.0.9", "port": 8388, "cipher": "aes-128-gcm", "password": "secret"}},
		{InstanceID: "n-custom", Name: "CustomFake", Protocol: "trojan", Server: "custom-fake.fixture.test", Port: 443,
			Config: map[string]any{"name": "CustomFake", "type": "trojan", "server": "custom-fake.fixture.test", "port": 443, "password": "secret"}},
	}

	paths := &recordingPathFactory{}
	exec := NewLocalExecutor(LocalOptions{BackendID: "local", Paths: paths})
	res, err := exec.Run(context.Background(), ExecRequest{
		TaskID:    "task-fakeip",
		BackendID: "local",
		Attempt:   1,
		Nodes:     nodes,
		Selection: entrySelection(),
		// Only FakeIPRanges set (no hosts/nameserver => !Resolver.Active()).
		Resolver: &model.ResolverProfile{FakeIPRanges: []string{"100.64.0.0/10"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// FakeDomain, LiteralFake, CustomFake must never be built and must fail with Fake-IP diagnostic.
	for _, tc := range []struct {
		name string
		id   string
	}{
		{"FakeDomain", "n-fake"},
		{"LiteralFake", "n-literal"},
		{"CustomFake", "n-custom"},
	} {
		if _, built := paths.node(tc.name); built {
			t.Fatalf("%s must not be built when resolved only to Fake-IP", tc.name)
		}
		m := measurementFor(t, res, tc.id)
		if m.Status != model.StatusFailed {
			t.Fatalf("%s status = %q, want failed", tc.name, m.Status)
		}
		if zh, en, ok := model.FriendlyReason(m.Message); !ok || !strings.Contains(zh, "Fake-IP") || !strings.Contains(en, "Fake-IP") {
			t.Fatalf("%s FriendlyReason(%q) = (%q, %q, %v)", tc.name, m.Message, zh, en, ok)
		}
	}

	// MixedDomain filters out 198.18.0.6 and pins the real IP 198.51.100.42 with original SNI.
	mixed, ok := paths.node("MixedDomain")
	if !ok {
		t.Fatal("MixedDomain was not built")
	}
	if mixed.Config["server"] != "198.51.100.42" || mixed.Config["sni"] != "mixed.fixture.test" {
		t.Fatalf("MixedDomain config = %v", mixed.Config)
	}
	entry := measurementFor(t, res, "n-mixed")
	if entry.Status != model.StatusSuccess || entry.Text != "198.51.100.42" {
		t.Fatalf("MixedDomain entry = %+v", entry)
	}
}

func TestLocalExecutorResolvesWithNameserverPolicy(t *testing.T) {
	sys := trapSystem(t)
	mainNS, askedMain := startUDPDNS(t, map[string]string{})
	policyNS, askedPolicy := startUDPDNS(t, map[string]string{"hk02.speedtest.provider.test": "198.51.100.88"})

	doc := `
dns:
  enable: true
  listen: 127.0.0.1:1053
  nameserver:
    - udp://` + mainNS + `
  nameserver-policy:
    "+.provider.test":
      - udp://` + policyNS + `
proxies:
  - { name: HK-ANYTLS, type: anytls, server: hk02.speedtest.provider.test, port: 25001, password: secret, sni: cdn.example, skip-cert-verify: true }
`
	rep := importer.New(importer.Options{}).Import(context.Background(), importer.Request{Kind: importer.KindNativeYAML, Content: doc})
	if rep.Failed() || len(rep.Nodes) != 1 || rep.Resolver == nil {
		t.Fatalf("import failed: failures=%+v resolver=%+v", rep.Failures, rep.Resolver)
	}

	paths := &recordingPathFactory{}
	exec := NewLocalExecutor(LocalOptions{BackendID: "local", Paths: paths})
	res, err := exec.Run(context.Background(), ExecRequest{
		TaskID: "task-policy", BackendID: "local", Attempt: 1, Nodes: rep.Nodes,
		Selection: entrySelection(), Resolver: rep.Resolver,
	})
	if err != nil {
		t.Fatal(err)
	}
	node, ok := paths.node("HK-ANYTLS")
	if !ok {
		t.Fatalf("HK-ANYTLS not built: %+v", res.Measurements)
	}
	if node.Config["server"] != "198.51.100.88" || node.Config["sni"] != "cdn.example" {
		t.Fatalf("HK-ANYTLS config = %v, want server=198.51.100.88 sni=cdn.example", node.Config)
	}
	if askedPolicy("hk02.speedtest.provider.test") == 0 || askedMain("hk02.speedtest.provider.test") != 0 {
		t.Fatalf("expected policy NS queried and main NS untouched: policy=%d main=%d",
			askedPolicy("hk02.speedtest.provider.test"), askedMain("hk02.speedtest.provider.test"))
	}
	entry := measurementFor(t, res, rep.Nodes[0].InstanceID)
	if entry.Status != model.StatusSuccess || entry.Text != "198.51.100.88" {
		t.Fatalf("entry = %+v, want 198.51.100.88", entry)
	}
	if sys.calls.Load() != 0 {
		t.Fatal("system resolver used")
	}
}

func TestParamsValidateBackendModePipelineAndPinNodeServerExport(t *testing.T) {
	for _, mode := range []string{"", model.BackendModeParallel, model.BackendModePipeline, model.BackendModeSerial} {
		if err := (Params{BackendMode: mode}).Validate(); err != nil {
			t.Fatalf("Params{BackendMode: %q}.Validate() = %v, want nil", mode, err)
		}
	}
	if err := (Params{BackendMode: "invalid"}).Validate(); err == nil {
		t.Fatal("expected invalid backend_mode to fail validation")
	}

	// Verify exported PinNodeServer + ServerEntry.BatchServer with a mihomo:// token.
	sys := trapSystem(t)
	ns, asked := startUDPDNS(t, map[string]string{"compat-node.test": "198.51.100.66"})
	tok, err := engine.EncodeMihomoDNSToken(&model.ResolverProfile{
		Nameserver: []string{"udp://" + ns},
	})
	if err != nil {
		t.Fatal(err)
	}
	prof, err := engine.ParseMihomoDNSToken(tok)
	if err != nil {
		t.Fatal(err)
	}
	resolver, err := engine.NewServerResolver(prof)
	if err != nil {
		t.Fatal(err)
	}
	node := model.ProxyNode{
		InstanceID: "n1",
		Name:       "CompatNode",
		Protocol:   "trojan",
		Server:     "compat-node.test",
		Port:       443,
		Config: map[string]any{
			"name":   "CompatNode",
			"type":   "trojan",
			"server": "compat-node.test",
			"port":   443,
		},
	}
	pinned, entry, err := PinNodeServer(context.Background(), resolver, nil, node, 0)
	if err != nil {
		t.Fatalf("PinNodeServer: %v", err)
	}
	if pinned.Config["server"] != "198.51.100.66" || pinned.Config["sni"] != "compat-node.test" {
		t.Fatalf("pinned config = %v", pinned.Config)
	}
	srv, ips := entry.BatchServer(node.Server)
	if srv != "compat-node.test" || len(ips) != 1 || ips[0] != "198.51.100.66" {
		t.Fatalf("BatchServer = (%q, %v)", srv, ips)
	}
	if asked("compat-node.test") == 0 {
		t.Fatal("expected DNS server to be queried")
	}
	if sys.calls.Load() != 0 {
		t.Fatal("system resolver used")
	}
}
