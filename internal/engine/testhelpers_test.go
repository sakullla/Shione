package engine

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/nodes"
)

// testSocks5 is a minimal RFC 1928 SOCKS5 server (CONNECT only) that counts
// every target it connects to. Tests use it to prove detection traffic
// traversed the node instead of dialing directly.
type testSocks5 struct {
	ln net.Listener

	mu    sync.Mutex
	tcpTo map[string]int
}

func newTestSocks5(t *testing.T) *testSocks5 {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen socks5: %v", err)
	}
	s := &testSocks5{ln: ln, tcpTo: map[string]int{}}
	go s.serve()
	t.Cleanup(func() { _ = ln.Close() })
	return s
}

func (s *testSocks5) Addr() string { return s.ln.Addr().String() }

func (s *testSocks5) hits(target string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tcpTo[target]
}

func (s *testSocks5) total() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	total := 0
	for _, n := range s.tcpTo {
		total += n
	}
	return total
}

func (s *testSocks5) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *testSocks5) handle(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	head := make([]byte, 2)
	if _, err := io.ReadFull(conn, head); err != nil || head[0] != 5 {
		return
	}
	methods := make([]byte, int(head[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}
	_, _ = conn.Write([]byte{5, 0})
	req := make([]byte, 4)
	if _, err := io.ReadFull(conn, req); err != nil || req[0] != 5 || req[1] != 1 {
		return
	}
	host, port, err := readSocksAddr(conn, req[3])
	if err != nil {
		return
	}
	target := net.JoinHostPort(host, fmt.Sprint(port))
	dst, err := net.Dial("tcp", target)
	if err != nil {
		_, _ = conn.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer dst.Close()
	s.mu.Lock()
	s.tcpTo[target]++
	s.mu.Unlock()
	_, _ = conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	_ = conn.SetDeadline(time.Time{})
	go io.Copy(dst, conn)
	_, _ = io.Copy(conn, dst)
}

func readSocksAddr(r io.Reader, atyp byte) (string, int, error) {
	switch atyp {
	case 1:
		buf := make([]byte, 6)
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", 0, err
		}
		return net.IP(buf[:4]).String(), int(binary.BigEndian.Uint16(buf[4:])), nil
	case 3:
		one := make([]byte, 1)
		if _, err := io.ReadFull(r, one); err != nil {
			return "", 0, err
		}
		buf := make([]byte, int(one[0])+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", 0, err
		}
		return string(buf[:len(buf)-2]), int(binary.BigEndian.Uint16(buf[len(buf)-2:])), nil
	default:
		return "", 0, fmt.Errorf("unsupported atyp %d", atyp)
	}
}

// socksPath builds the production nodePath through a real core node backed by
// the test SOCKS5 server. This exercises the actual Mihomo adapter dial path.
func socksPath(t *testing.T, socks *testSocks5, udp bool) NodePath {
	t.Helper()
	host, portText, _ := net.SplitHostPort(socks.Addr())
	var port int
	_, _ = fmt.Sscanf(portText, "%d", &port)
	node, err := nodes.NewKernel().Build(map[string]any{
		"name": "engine-test", "type": "socks5", "server": host, "port": port, "udp": udp,
	})
	if err != nil {
		t.Fatalf("build socks node: %v", err)
	}
	t.Cleanup(func() { _ = node.Close() })
	return NewNodePath(node)
}

// fakePath is a NodePath used when a test only needs a deterministic dialer
// (e.g. unit-testing a decision function). DialContext returns a scripted
// error or a socketpair to the target.
type fakePath struct {
	tcpErr    error
	udpErr    error
	supports  bool
	attempts  atomic.Int32
	dialedTo  sync.Map
	udpReply  string
	udpClosed bool
	// conns, when set, supplies the connection for a successful TCP dial
	// (e.g. a scripted SSH or HTTP endpoint) instead of dialing address.
	conns func(network, address string) (net.Conn, error)
}

func (f *fakePath) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	f.attempts.Add(1)
	f.dialedTo.Store(address, true)
	if f.tcpErr != nil {
		return nil, f.tcpErr
	}
	if f.conns != nil {
		return f.conns(network, address)
	}
	return net.Dial(network, address)
}

func (f *fakePath) DialPacket(ctx context.Context, network, address string) (net.Conn, error) {
	f.attempts.Add(1)
	if f.udpErr != nil {
		return nil, f.udpErr
	}
	return nil, fmt.Errorf("fake udp")
}

func (f *fakePath) HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: f.DialContext, Proxy: nil, DisableKeepAlives: true}, Timeout: timeout}
}

func (f *fakePath) TLSClient(timeout time.Duration, cfg *tls.Config) *http.Client {
	return &http.Client{Transport: &http.Transport{DialContext: f.DialContext, TLSClientConfig: cfg, Proxy: nil, DisableKeepAlives: true}, Timeout: timeout}
}

func (f *fakePath) Describe() string  { return "fake://" }
func (f *fakePath) SupportsUDP() bool { return f.supports }

// fakeProber returns canned responses keyed by URL substring. It records
// every request so tests can assert the exact URL and that traffic went
// through the passed path.
type fakeProber struct {
	mu       sync.Mutex
	requests []FetchRequest
	handler  func(req FetchRequest) (FetchResult, error)
	direct   func(url string) (FetchResult, error)
	udp      func(target *Target) (string, error)
	pathSeen []NodePath
}

func (p *fakeProber) Fetch(ctx context.Context, path NodePath, req FetchRequest) (FetchResult, error) {
	p.mu.Lock()
	p.requests = append(p.requests, req)
	p.pathSeen = append(p.pathSeen, path)
	p.mu.Unlock()
	if p.handler == nil {
		return FetchResult{StatusCode: 200}, nil
	}
	return p.handler(req)
}

func (p *fakeProber) FetchDirect(ctx context.Context, url string, timeout time.Duration) (FetchResult, error) {
	if p.direct == nil {
		return FetchResult{}, fmt.Errorf("no direct fetch configured")
	}
	return p.direct(url)
}

func (p *fakeProber) UDPReply(ctx context.Context, path NodePath, target *Target) (string, error) {
	if p.udp == nil {
		return "", fmt.Errorf("no udp configured")
	}
	return p.udp(target)
}

func (p *fakeProber) lastRequest() (FetchRequest, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.requests) == 0 {
		return FetchRequest{}, false
	}
	return p.requests[len(p.requests)-1], true
}

func (p *fakeProber) requestCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.requests)
}

// fakeClock is a deterministic Clock for the speed meter.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Unix(1700000000, 0)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// testTargets returns a target list pointing every purpose at srv.
func testTargets(srv *httptest.Server, itemIDs ...string) []Target {
	base := srv.URL
	targets := []Target{
		{Purpose: PurposeLatency, URL: base + "/latency"},
		{Purpose: PurposeDownload, URL: base + "/download", SizeBytes: 1 << 20},
		{Purpose: PurposeUpload, URL: base + "/upload"},
		{Purpose: PurposeEntryEcho, URL: base + "/entry"},
		{Purpose: PurposeExitEcho, URL: base + "/exit"},
		{Purpose: PurposeUDPEcho, URL: base + "/udp", Match: "ExampleNet"},
		{Purpose: PurposeDNS, URL: base + "/dns"},
		{Purpose: PurposeIPRisk, URL: base + "/risk"},
		{Purpose: PurposeSpeedtest, URL: base + "/speedtest"},
		{Purpose: PurposeSSH, URL: base + "/ssh"},
	}
	for _, id := range itemIDs {
		targets = append(targets, Target{Purpose: PurposeService, ItemID: id, URL: base + "/" + strings.TrimPrefix(id, "service.")})
	}
	return targets
}

// selectionOf builds an offered+selected snapshot for the given item IDs,
// pulling the static spec so kind/unit/direction match the catalog.
func selectionOf(ids ...string) *model.ItemSelection {
	specs := map[string]ItemSpec{}
	for _, spec := range nativeSpecs() {
		specs[spec.TestItem.ID] = spec
	}
	sel := &model.ItemSelection{Selected: append([]string(nil), ids...)}
	for _, id := range ids {
		item := specs[id].TestItem
		if item.ID == "" {
			item = model.TestItem{ID: id, Enabled: true}
		}
		item.Enabled = true
		sel.Offered = append(sel.Offered, item)
	}
	return sel
}
