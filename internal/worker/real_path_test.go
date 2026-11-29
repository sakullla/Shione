package worker

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

// This test exercises the production path end to end: importer-shaped node
// configuration -> real Mihomo socks5 outbound (KernelPathFactory) -> engine
// TCP detector. The local SOCKS5 server records that detection traffic left
// through the node rather than dialing the target directly.

type socks5Recorder struct {
	ln  net.Listener
	mu  sync.Mutex
	hit map[string]int
}

func newSocks5Recorder(t *testing.T) *socks5Recorder {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &socks5Recorder{ln: ln, hit: map[string]int{}}
	go s.serve()
	t.Cleanup(func() { _ = ln.Close() })
	return s
}

func (s *socks5Recorder) hits(address string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hit[address]
}

func (s *socks5Recorder) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *socks5Recorder) handle(conn net.Conn) {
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
	host, port, err := socksAddr(conn, req[3])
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
	s.hit[target]++
	s.mu.Unlock()
	_, _ = conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	_ = conn.SetDeadline(time.Time{})
	go io.Copy(dst, conn)
	_, _ = io.Copy(conn, dst)
}

func socksAddr(r io.Reader, atyp byte) (string, int, error) {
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
		host := make([]byte, int(one[0]))
		if _, err := io.ReadFull(r, host); err != nil {
			return "", 0, err
		}
		port := make([]byte, 2)
		if _, err := io.ReadFull(r, port); err != nil {
			return "", 0, err
		}
		return string(host), int(binary.BigEndian.Uint16(port)), nil
	default:
		return "", 0, fmt.Errorf("unsupported atyp %d", atyp)
	}
}

func TestLocalExecutorUsesRealMihomoNodePath(t *testing.T) {
	proxy := newSocks5Recorder(t)
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	go func() {
		for {
			conn, err := target.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()

	proxyHost, proxyPortText, err := net.SplitHostPort(proxy.ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	var proxyPort int
	_, _ = fmt.Sscanf(proxyPortText, "%d", &proxyPort)
	config := map[string]any{
		"name": "real-proxy", "type": "socks5", "server": proxyHost, "port": proxyPort, "udp": true,
	}
	node := model.ProxyNode{
		InstanceID: "real-0001", Name: "real-proxy", Protocol: "socks5",
		Server: proxyHost, Port: proxyPort, Config: config,
	}
	executor := NewLocalExecutor(LocalOptions{
		BackendID: "real-backend",
		Targets:   []engine.Target{{Purpose: "latency", URL: "http://" + target.Addr().String()}},
	})
	result, err := executor.Run(context.Background(), ExecRequest{
		TaskID: "task-real", BackendID: "real-backend", Attempt: 1,
		Nodes: []model.ProxyNode{node}, Selection: latencySelection(engine.ItemTCPPing),
		Params: Params{LatencySamples: 2, SingleTimeoutSeconds: 2, TimeoutSeconds: 5},
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Failure != nil || len(result.Measurements) != 1 {
		t.Fatalf("result = failure %+v measurements %d", result.Failure, len(result.Measurements))
	}
	m := result.Measurements[0]
	if m.Status != model.StatusSuccess || !m.HasValue {
		t.Fatalf("measurement = %+v", m)
	}
	if proxy.hits(target.Addr().String()) == 0 {
		t.Fatal("detection traffic did not traverse the socks5 node")
	}
}
