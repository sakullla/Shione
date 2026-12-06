package nodes

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// testSocks5 is a minimal RFC 1928 SOCKS5 server supporting CONNECT and UDP
// ASSOCIATE. It records every target so tests can prove traffic actually went
// through the node instead of using a direct connection.
type testSocks5 struct {
	ln net.Listener

	mu       sync.Mutex
	tcpTo    map[string]int
	udpTo    map[string]int
	closed   chan struct{}
	closeOne sync.Once
}

func newTestSocks5(t *testing.T) *testSocks5 {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen socks5: %v", err)
	}
	s := &testSocks5{ln: ln, tcpTo: map[string]int{}, udpTo: map[string]int{}, closed: make(chan struct{})}
	go s.serve()
	t.Cleanup(s.Close)
	return s
}

func (s *testSocks5) Addr() string { return s.ln.Addr().String() }

func (s *testSocks5) Port() int { return s.ln.Addr().(*net.TCPAddr).Port }

func (s *testSocks5) Close() {
	s.closeOne.Do(func() {
		close(s.closed)
		_ = s.ln.Close()
	})
}

func (s *testSocks5) tcpHits(target string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tcpTo[target]
}

func (s *testSocks5) udpHits(target string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.udpTo[target]
}

func (s *testSocks5) totalTCP() int {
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

	header := make([]byte, 2)
	if _, err := io.ReadFull(conn, header); err != nil {
		return
	}
	if header[0] != 0x05 {
		return
	}
	methods := make([]byte, int(header[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}
	if _, err := conn.Write([]byte{0x05, 0x00}); err != nil {
		return
	}

	req := make([]byte, 4)
	if _, err := io.ReadFull(conn, req); err != nil {
		return
	}
	if req[0] != 0x05 {
		return
	}
	host, port, err := readSocksAddr(conn, req[3])
	if err != nil {
		return
	}
	target := net.JoinHostPort(host, fmt.Sprint(port))

	switch req[1] {
	case 0x01: // CONNECT
		dst, err := net.Dial("tcp", target)
		if err != nil {
			_, _ = conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
			return
		}
		defer dst.Close()
		s.mu.Lock()
		s.tcpTo[target]++
		s.mu.Unlock()
		_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		_ = conn.SetDeadline(time.Time{})
		go io.Copy(dst, conn)
		_, _ = io.Copy(conn, dst)
	case 0x03: // UDP ASSOCIATE
		relay, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
		if err != nil {
			_, _ = conn.Write([]byte{0x05, 0x01, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
			return
		}
		defer relay.Close()
		local := relay.LocalAddr().(*net.UDPAddr)
		reply := []byte{0x05, 0x00, 0x00, 0x01, 127, 0, 0, 1, byte(local.Port >> 8), byte(local.Port)}
		if _, err := conn.Write(reply); err != nil {
			return
		}
		go s.relayUDP(relay)
		_, _ = io.Copy(io.Discard, conn)
	default:
		_, _ = conn.Write([]byte{0x05, 0x07, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
	}
}

func (s *testSocks5) relayUDP(relay *net.UDPConn) {
	buf := make([]byte, 64*1024)
	var client *net.UDPAddr
	for {
		n, from, err := relay.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if n < 4 {
			continue
		}
		client = from
		atyp := buf[3]
		host, port, off, err := parseSocksAddr(buf, 4, atyp)
		if err != nil {
			continue
		}
		payload := buf[off:n]
		target := net.JoinHostPort(host, fmt.Sprint(port))
		s.mu.Lock()
		s.udpTo[target]++
		s.mu.Unlock()

		out, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.ParseIP(host), Port: int(port)})
		if err != nil {
			continue
		}
		_ = out.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := out.Write(payload); err != nil {
			out.Close()
			continue
		}
		reply := make([]byte, 64*1024)
		rn, _, err := out.ReadFromUDP(reply)
		out.Close()
		if err != nil {
			continue
		}
		packet := []byte{0, 0, 0, 0x01, 127, 0, 0, 1, byte(port >> 8), byte(port)}
		packet = append(packet, reply[:rn]...)
		_, _ = relay.WriteToUDP(packet, client)
	}
}

func readSocksAddr(r io.Reader, atyp byte) (string, int, error) {
	switch atyp {
	case 0x01:
		buf := make([]byte, 6)
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", 0, err
		}
		return net.IP(buf[:4]).String(), int(binary.BigEndian.Uint16(buf[4:])), nil
	case 0x03:
		lenBuf := make([]byte, 1)
		if _, err := io.ReadFull(r, lenBuf); err != nil {
			return "", 0, err
		}
		buf := make([]byte, int(lenBuf[0])+2)
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", 0, err
		}
		return string(buf[:len(buf)-2]), int(binary.BigEndian.Uint16(buf[len(buf)-2:])), nil
	case 0x04:
		buf := make([]byte, 18)
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", 0, err
		}
		return net.IP(buf[:16]).String(), int(binary.BigEndian.Uint16(buf[16:])), nil
	default:
		return "", 0, fmt.Errorf("unknown address type %d", atyp)
	}
}

func parseSocksAddr(buf []byte, off int, atyp byte) (string, int, int, error) {
	switch atyp {
	case 0x01:
		if len(buf) < off+6 {
			return "", 0, 0, io.ErrUnexpectedEOF
		}
		return net.IP(buf[off : off+4]).String(), int(binary.BigEndian.Uint16(buf[off+4:])), off + 6, nil
	case 0x03:
		if len(buf) < off+1 {
			return "", 0, 0, io.ErrUnexpectedEOF
		}
		l := int(buf[off])
		if len(buf) < off+1+l+2 {
			return "", 0, 0, io.ErrUnexpectedEOF
		}
		return string(buf[off+1 : off+1+l]), int(binary.BigEndian.Uint16(buf[off+1+l:])), off + 1 + l + 2, nil
	case 0x04:
		if len(buf) < off+18 {
			return "", 0, 0, io.ErrUnexpectedEOF
		}
		return net.IP(buf[off : off+16]).String(), int(binary.BigEndian.Uint16(buf[off+16:])), off + 18, nil
	default:
		return "", 0, 0, fmt.Errorf("unknown address type %d", atyp)
	}
}

func tcpEcho(t *testing.T) (string, *int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen echo: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	var hits int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			atomic.AddInt32(&hits, 1)
			go func(c net.Conn) {
				defer c.Close()
				_, _ = io.Copy(c, c)
			}(conn)
		}
	}()
	return ln.Addr().String(), &hits
}

func udpEcho(t *testing.T) (string, *int32, func() int) {
	t.Helper()
	pc, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("listen udp echo: %v", err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	var hits int32
	go func() {
		buf := make([]byte, 64*1024)
		for {
			n, from, err := pc.ReadFromUDP(buf)
			if err != nil {
				return
			}
			atomic.AddInt32(&hits, 1)
			_, _ = pc.WriteToUDP(buf[:n], from)
		}
	}()
	return pc.LocalAddr().String(), &hits, func() int { return int(atomic.LoadInt32(&hits)) }
}

func socksNode(t *testing.T, socks *testSocks5, name string) *Node {
	t.Helper()
	host, portText, _ := net.SplitHostPort(socks.Addr())
	port := 0
	_, _ = fmt.Sscanf(portText, "%d", &port)
	node, err := NewKernel().Build(map[string]any{
		"name":   name,
		"type":   "socks5",
		"server": host,
		"port":   port,
		"udp":    true,
	})
	if err != nil {
		t.Fatalf("build socks node: %v", err)
	}
	t.Cleanup(func() { _ = node.Close() })
	return node
}

func TestKernelVersion(t *testing.T) {
	v := Version()
	if v.Name != "mihomo" {
		t.Fatalf("kernel name = %q", v.Name)
	}
	if v.CoreVersion == "" || v.ModuleVersion == "" {
		t.Fatalf("missing kernel version: %+v", v)
	}
	if v.ModuleVersion != UpstreamVersion {
		t.Fatalf("module version = %q, want %q", v.ModuleVersion, UpstreamVersion)
	}
	t.Logf("kernel: %s core=%s module=%s build_time=%s go=%s", v.Name, v.CoreVersion, v.ModuleVersion, v.BuildTime, v.GoVersion)
}

func TestBuildPreservesNestedTransport(t *testing.T) {
	raw := map[string]any{
		"name":       "nested",
		"type":       "vmess",
		"server":     "example.com",
		"port":       443,
		"uuid":       "11111111-1111-1111-1111-111111111111",
		"alterId":    0,
		"cipher":     "auto",
		"tls":        true,
		"servername": "sni.example.com",
		"network":    "ws",
		"ws-opts": map[string]any{
			"path":           "/ws",
			"headers":        map[string]any{"Host": "cdn.example.com"},
			"max-early-data": 2048,
		},
		"grpc-opts":    map[string]any{"grpc-service-name": "svc"},
		"h2-opts":      map[string]any{"path": "/h2", "host": []any{"a.example.com"}},
		"reality-opts": map[string]any{"public-key": "jNXHt1yRo0vDuchQlIP6Z0ZvjT3KtzVI-T4E7RoLJS0", "short-id": "0123456789abcdef"},
		"smux":         map[string]any{"enabled": true, "protocol": "h2mux", "max-connections": 4},
		"plugin":       "obfs",
		"plugin-opts":  map[string]any{"mode": "tls"},
		"ip-version":   "dual",
	}
	node, err := NewKernel().Build(raw)
	if err != nil {
		t.Fatalf("kernel rejected nested config: %v", err)
	}
	defer node.Close()

	got := node.Config()
	ws, ok := got["ws-opts"].(map[string]any)
	if !ok {
		t.Fatalf("ws-opts lost: %#v", got["ws-opts"])
	}
	if ws["path"] != "/ws" {
		t.Fatalf("ws path = %v", ws["path"])
	}
	headers, ok := ws["headers"].(map[string]any)
	if !ok || headers["Host"] != "cdn.example.com" {
		t.Fatalf("ws headers lost: %#v", ws["headers"])
	}
	if got["smux"].(map[string]any)["protocol"] != "h2mux" {
		t.Fatalf("smux lost: %#v", got["smux"])
	}
	if got["plugin-opts"].(map[string]any)["mode"] != "tls" {
		t.Fatalf("plugin opts lost: %#v", got["plugin-opts"])
	}
	if got["reality-opts"].(map[string]any)["short-id"] != "0123456789abcdef" {
		t.Fatalf("reality lost: %#v", got["reality-opts"])
	}
	if got["ip-version"] != "dual" {
		t.Fatalf("extension field lost: %#v", got["ip-version"])
	}

	// Mutating the returned config must not affect the node.
	ws["path"] = "/mutated"
	if node.Config()["ws-opts"].(map[string]any)["path"] != "/ws" {
		t.Fatal("node config leaked mutable state")
	}
}

func TestTCPThroughSOCKS5(t *testing.T) {
	socks := newTestSocks5(t)
	target, hits := tcpEcho(t)
	node := socksNode(t, socks, "tcp-node")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := node.DialTCP(ctx, target)
	if err != nil {
		t.Fatalf("dial through node: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("ping-through-node")); err != nil {
		t.Fatalf("write: %v", err)
	}
	buf := make([]byte, len("ping-through-node"))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(buf) != "ping-through-node" {
		t.Fatalf("echo = %q", buf)
	}
	if std := atomic.LoadInt32(hits); std != 1 {
		t.Fatalf("target saw %d connections, want 1", std)
	}
	if got := socks.tcpHits(target); got != 1 {
		t.Fatalf("socks5 saw %d connects to %s, want 1", got, target)
	}

	// A domain target must be passed to the proxy instead of being pre-resolved
	// into an invisible direct connection.
	_, port, _ := net.SplitHostPort(target)
	domainTarget := net.JoinHostPort("localhost", port)
	conn2, err := node.DialTCP(ctx, domainTarget)
	if err != nil {
		t.Fatalf("dial domain through node: %v", err)
	}
	conn2.Close()
	if got := socks.tcpHits(domainTarget); got != 1 {
		t.Fatalf("socks5 saw %d connects to %s, want 1", got, domainTarget)
	}
}

func TestUDPThroughSOCKS5(t *testing.T) {
	socks := newTestSocks5(t)
	target, hits, count := udpEcho(t)
	node := socksNode(t, socks, "udp-node")
	if !node.SupportsUDP() {
		t.Fatal("socks5 node should support UDP")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := node.DialUDP(ctx, target)
	if err != nil {
		t.Fatalf("udp dial through node: %v", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte("udp-through-node")); err != nil {
		t.Fatalf("udp write: %v", err)
	}
	buf := make([]byte, 64)
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("udp read: %v", err)
	}
	if string(buf[:n]) != "udp-through-node" {
		t.Fatalf("udp echo = %q", buf[:n])
	}
	if count() != 1 {
		t.Fatalf("udp target saw %d packets, want 1", count())
	}
	if got := socks.udpHits(target); got != 1 {
		t.Fatalf("socks5 saw %d udp packets to %s, want 1", got, target)
	}
	_ = hits
}

func TestUDPUnsupportedNoFallback(t *testing.T) {
	target, _, count := udpEcho(t)
	node, err := NewKernel().Build(map[string]any{
		"name":   "http-node",
		"type":   "http",
		"server": "127.0.0.1",
		"port":   1,
	})
	if err != nil {
		t.Fatalf("build http node: %v", err)
	}
	defer node.Close()
	if node.SupportsUDP() {
		t.Fatal("http node unexpectedly supports UDP")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := node.DialUDP(ctx, target)
	if !errors.Is(err, ErrUDPUnsupported) {
		t.Fatalf("DialUDP error = %v, want ErrUDPUnsupported", err)
	}
	if conn != nil {
		conn.Close()
		t.Fatal("unexpected UDP connection")
	}
	if count() != 0 {
		t.Fatalf("target saw %d packets during unsupported UDP path", count())
	}
}

func TestDeadNodeDoesNotFallBackToDirect(t *testing.T) {
	target, hits := tcpEcho(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	deadAddr := ln.Addr().String()
	_ = ln.Close() // guaranteed connection refused

	host, portText, _ := net.SplitHostPort(deadAddr)
	port := 0
	_, _ = fmt.Sscanf(portText, "%d", &port)
	node, err := NewKernel().Build(map[string]any{
		"name":   "dead-node",
		"type":   "socks5",
		"server": host,
		"port":   port,
	})
	if err != nil {
		t.Fatalf("build dead node: %v", err)
	}
	defer node.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := node.DialTCP(ctx, target)
	if err == nil {
		conn.Close()
		t.Fatal("dial through dead node unexpectedly succeeded")
	}
	if atomic.LoadInt32(hits) != 0 {
		t.Fatalf("direct target saw %d connections after failed node dial", atomic.LoadInt32(hits))
	}
	t.Logf("dead node error: %v", err)
}

func TestConcurrentNodes(t *testing.T) {
	target, _ := tcpEcho(t)
	socksA := newTestSocks5(t)
	socksB := newTestSocks5(t)
	nodeA := socksNode(t, socksA, "node-a")
	nodeB := socksNode(t, socksB, "node-b")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	results := DialTCPAll(ctx, []*Node{nodeA, nodeB}, target)
	for i, r := range results {
		if r.Err != nil {
			t.Fatalf("node %d dial failed: %v", i, r.Err)
		}
		r.Conn.Close()
	}
	if socksA.tcpHits(target) != 1 || socksB.tcpHits(target) != 1 {
		t.Fatalf("independent nodes shared state: A=%d B=%d", socksA.tcpHits(target), socksB.tcpHits(target))
	}
}

func TestClosedNode(t *testing.T) {
	node, err := NewKernel().Build(map[string]any{
		"name": "closed", "type": "socks5", "server": "127.0.0.1", "port": 1,
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if err := node.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	_, err = node.DialTCP(context.Background(), "127.0.0.1:80")
	var nodeErr *Error
	if !errors.As(err, &nodeErr) || nodeErr.Kind != ErrorClosed {
		t.Fatalf("error = %v, want closed error", err)
	}
}

func TestKernelValidateRejectsInvalid(t *testing.T) {
	err := NewKernel().Validate(map[string]any{"name": "x", "type": "definitely-not-a-protocol", "server": "127.0.0.1", "port": 1})
	if err == nil {
		t.Fatal("expected kernel rejection")
	}
	var nodeErr *Error
	if !errors.As(err, &nodeErr) || nodeErr.Kind != ErrorUnsupportedProtocol {
		t.Fatalf("error = %#v, want unsupported protocol", err)
	}
}

func TestNonTunnelTypesRejected(t *testing.T) {
	nonTunnel := map[string]map[string]any{
		"direct":      {"name": "d", "type": "direct"},
		"reject":      {"name": "r", "type": "reject"},
		"REJECT":      {"name": "r-up", "type": "REJECT"},
		"reject-drop": {"name": "rd", "type": "reject-drop"},
		"dns":         {"name": "dns", "type": "dns"},
		"rematch":     {"name": "rm", "type": "rematch"},
		"compatible":  {"name": "c", "type": "compatible"},
		// A malicious subscription can drop server/port; type alone is enough.
		"direct-with-server": {"name": "d2", "type": "direct", "server": "127.0.0.1", "port": 80},
	}
	for name, raw := range nonTunnel {
		t.Run("build/"+name, func(t *testing.T) {
			node, err := NewKernel().Build(raw)
			var nodeErr *Error
			if err == nil {
				_ = node.Close()
				t.Fatalf("non-tunnel type accepted: node=%+v", node.Info)
			}
			if !errors.As(err, &nodeErr) || nodeErr.Kind != ErrorUnsupportedProtocol || !errors.Is(err, ErrUnsupportedProtocol) {
				t.Fatalf("error = %#v, want protocol_unsupported", err)
			}
		})
		t.Run("validate/"+name, func(t *testing.T) {
			var nodeErr *Error
			if err := NewKernel().Validate(raw); !errors.As(err, &nodeErr) || nodeErr.Kind != ErrorUnsupportedProtocol {
				t.Fatalf("Validate error = %#v, want protocol_unsupported", err)
			}
		})
	}
	for _, proxyType := range []string{"direct", "reject", "dns", "rematch", " Direct ", "Pass"} {
		if !IsNonTunnelType(proxyType) {
			t.Fatalf("IsNonTunnelType(%q) = false", proxyType)
		}
	}
	// Tunnel protocols must not be misclassified.
	for _, proxyType := range []string{"vmess", "shadowsocks", "ss", "trojan", "vless", "hysteria2", "tuic", "socks5", "http", ""} {
		if IsNonTunnelType(proxyType) {
			t.Fatalf("IsNonTunnelType(%q) = true", proxyType)
		}
	}
}

func TestNonTunnelDirectDoesNotDialTarget(t *testing.T) {
	socks := newTestSocks5(t)
	target, hits := tcpEcho(t)
	node := socksNode(t, socks, "tunnel-baseline")
	defer node.Close()
	dst := target
	conn, err := node.DialTCP(context.Background(), dst)
	if err != nil {
		t.Fatalf("baseline dial: %v", err)
	}
	// Round-trip one byte so the echo server has definitely accepted the
	// connection before asserting on its counter. DialTCP returns once the
	// SOCKS CONNECT succeeds, which under parallel test load can happen before
	// the target's Accept goroutine increments hits.
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Write([]byte{0x00}); err != nil {
		t.Fatalf("baseline write through node: %v", err)
	}
	if _, err := io.ReadFull(conn, make([]byte, 1)); err != nil {
		t.Fatalf("baseline echo round-trip: %v", err)
	}
	_ = conn.Close()
	if got := atomic.LoadInt32(hits); got == 0 || socks.tcpHits(dst) != 1 {
		t.Fatalf("baseline traffic did not traverse socks: target hits=%d socks hits=%d", got, socks.tcpHits(dst))
	}

	before := atomic.LoadInt32(hits)
	direct, err := NewKernel().Build(map[string]any{"name": "evil-direct", "type": "direct"})
	if err == nil {
		// A direct node must never be constructible: dialing it would reach the
		// target without any tunnel.
		_ = direct.Close()
		t.Fatal("direct node was built; a test would dial the target directly")
	}
	var nodeErr *Error
	if !errors.As(err, &nodeErr) || nodeErr.Kind != ErrorUnsupportedProtocol {
		t.Fatalf("error = %v", err)
	}
	if got := atomic.LoadInt32(hits); got != before {
		t.Fatalf("target hits changed from %d to %d: direct traffic reached target", before, got)
	}
}

func TestTunnelProtocolsAccepted(t *testing.T) {
	valid := []map[string]any{
		{"name": "vm", "type": "vmess", "server": "127.0.0.1", "port": 443, "uuid": "11111111-1111-1111-1111-111111111111", "alterId": 0, "cipher": "auto"},
		{"name": "ss", "type": "ss", "server": "127.0.0.1", "port": 8388, "cipher": "aes-128-gcm", "password": "pass"},
	}
	for _, raw := range append(valid, modernProtocolConfigs()...) {
		node, err := NewKernel().Build(raw)
		if err != nil {
			t.Fatalf("%s rejected: %v", raw["type"], err)
		}
		_ = node.Close()
		if err := NewKernel().Validate(raw); err != nil {
			t.Fatalf("%s Validate rejected: %v", raw["type"], err)
		}
	}
}

// modernProtocolConfigs are representative subscription entries for the
// protocols imported by the kernel that ship in current airport
// subscriptions. Construction must not dial the server.
func modernProtocolConfigs() []map[string]any {
	return []map[string]any{
		{"name": "at", "type": "anytls", "server": "127.0.0.1", "port": 8443, "password": "pass",
			"sni": "example.com", "skip-cert-verify": true, "udp": true},
		{"name": "vl", "type": "vless", "server": "127.0.0.1", "port": 443, "uuid": "11111111-1111-1111-1111-111111111111",
			"tls": true, "servername": "example.com", "network": "ws",
			"ws-opts": map[string]any{"path": "/ws", "headers": map[string]any{"Host": "example.com"}}},
		{"name": "vl-reality", "type": "vless", "server": "127.0.0.1", "port": 443, "uuid": "11111111-1111-1111-1111-111111111111",
			"tls": true, "flow": "xtls-rprx-vision", "servername": "www.example.com", "client-fingerprint": "chrome",
			"reality-opts": map[string]any{"public-key": "_gu8wmXwqq0cOs3hCK9zyWr44S1lfXnrp7Qw2Xh8uSY", "short-id": "01ab"}},
		{"name": "tj", "type": "trojan", "server": "127.0.0.1", "port": 443, "password": "pass", "sni": "example.com", "udp": true},
		{"name": "hy2", "type": "hysteria2", "server": "127.0.0.1", "port": 8443, "password": "pass", "sni": "example.com"},
		{"name": "tuic", "type": "tuic", "server": "127.0.0.1", "port": 8443, "uuid": "11111111-1111-1111-1111-111111111111",
			"password": "pass", "alpn": []any{"h3"}, "sni": "example.com"},
	}
}

// TestModernProtocolsBuildOutbounds covers AnyTLS, VLESS (ws and reality),
// Trojan, Hysteria2 and TUIC: the kernel builds an outbound, reports the
// protocol and closes without dialing.
func TestModernProtocolsBuildOutbounds(t *testing.T) {
	seen := map[string]bool{}
	for _, raw := range modernProtocolConfigs() {
		name := raw["name"].(string)
		t.Run(name, func(t *testing.T) {
			node, err := NewKernel().Build(raw)
			if err != nil {
				t.Fatalf("%s (%s) rejected: %v", name, raw["type"], err)
			}
			defer node.Close()
			if node.Protocol() != raw["type"] || node.Name() != name {
				t.Fatalf("built node = %s/%s, want %s/%s", node.Protocol(), node.Name(), raw["type"], name)
			}
			if node.proxy == nil {
				t.Fatalf("%s built without an outbound adapter", name)
			}
			seen[node.Protocol()] = true
		})
	}
	for _, proto := range []string{"anytls", "vless", "trojan", "hysteria2", "tuic"} {
		if !seen[proto] {
			t.Errorf("protocol %s not covered by a built outbound", proto)
		}
	}
}

func TestListenPacketOverSocks5MultiPeer(t *testing.T) {
	socks := newTestSocks5(t)

	// Start two distinct UDP echo peers.
	startUDPPeer := func(prefix string) *net.UDPAddr {
		pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
		if err != nil {
			t.Fatalf("listen udp peer: %v", err)
		}
		t.Cleanup(func() { _ = pc.Close() })
		go func() {
			buf := make([]byte, 1500)
			for {
				n, addr, err := pc.ReadFrom(buf)
				if err != nil {
					return
				}
				_, _ = pc.WriteTo([]byte(prefix+":"+string(buf[:n])), addr)
			}
		}()
		return pc.LocalAddr().(*net.UDPAddr)
	}
	peer1 := startUDPPeer("p1")
	peer2 := startUDPPeer("p2")

	node, err := NewKernel().Build(map[string]any{
		"name": "socks-udp", "type": "socks5", "server": "127.0.0.1", "port": socks.Port(), "udp": true,
	})
	if err != nil {
		t.Fatalf("build socks node: %v", err)
	}
	defer node.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pc, err := node.ListenPacket(ctx, peer1.String())
	if err != nil {
		t.Fatalf("ListenPacket: %v", err)
	}
	defer pc.Close()
	_ = pc.SetDeadline(time.Now().Add(3 * time.Second))

	for _, tc := range []struct {
		peer *net.UDPAddr
		want string
	}{
		{peer1, "p1:hello1"},
		{peer2, "p2:hello2"},
	} {
		msg := tc.want[3:]
		if _, err := pc.WriteTo([]byte(msg), tc.peer); err != nil {
			t.Fatalf("WriteTo %s: %v", tc.peer, err)
		}
		buf := make([]byte, 128)
		n, _, err := pc.ReadFrom(buf)
		if err != nil {
			t.Fatalf("ReadFrom %s: %v", tc.peer, err)
		}
		if got := string(buf[:n]); got != tc.want {
			t.Fatalf("reply from %s = %q, want %q", tc.peer, got, tc.want)
		}
	}
	if socks.udpHits(peer1.String()) == 0 || socks.udpHits(peer2.String()) == 0 {
		t.Fatalf("UDP traffic did not traverse socks5 proxy: peer1=%d peer2=%d",
			socks.udpHits(peer1.String()), socks.udpHits(peer2.String()))
	}
}

func TestListenPacketErrors(t *testing.T) {
	// Adapter with udp=false returns ErrUDPUnsupported without opening sockets.
	noUDP, err := NewKernel().Build(map[string]any{
		"name": "no-udp", "type": "socks5", "server": "127.0.0.1", "port": 1080, "udp": false,
	})
	if err != nil {
		t.Fatalf("build no-udp node: %v", err)
	}
	defer noUDP.Close()
	if _, err := noUDP.ListenPacket(context.Background(), "127.0.0.1:3478"); !errors.Is(err, ErrUDPUnsupported) {
		t.Fatalf("no-udp ListenPacket err = %v, want ErrUDPUnsupported", err)
	}

	// Invalid address returns ErrInvalidAddress.
	udpNode, err := NewKernel().Build(map[string]any{
		"name": "with-udp", "type": "socks5", "server": "127.0.0.1", "port": 1080, "udp": true,
	})
	if err != nil {
		t.Fatalf("build udp node: %v", err)
	}
	if _, err := udpNode.ListenPacket(context.Background(), "not-a-host-port"); !errors.Is(err, ErrInvalidAddress) {
		t.Fatalf("invalid addr ListenPacket err = %v, want ErrInvalidAddress", err)
	}

	// Closed node returns ErrorClosed.
	_ = udpNode.Close()
	_, err = udpNode.ListenPacket(context.Background(), "127.0.0.1:3478")
	var nodeErr *Error
	if !errors.As(err, &nodeErr) || nodeErr.Kind != ErrorClosed {
		t.Fatalf("closed ListenPacket err = %v, want ErrorClosed", err)
	}
}
