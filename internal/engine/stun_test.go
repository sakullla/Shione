package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/nodes"
)

type fakeNATBehavior int

const (
	simFullCone fakeNATBehavior = iota
	simRestrictedCone
	simPortRestrictedCone
	simSymmetric
	simUDPBlocked
	simNoOtherAddr
	simMalformed
	simBindingError
)

type fakeSTUNServerCfg struct {
	addr              netip.AddrPort
	otherAddr         netip.AddrPort // invalid => server omits OTHER-ADDRESS
	malformed         bool
	errResp           bool
	changeReqErr      bool // return 420-style Binding Error on CHANGE-REQUEST
	ignoreChangeReq   bool // reply from primary IP:port even when CHANGE-REQUEST set
	onChangePortDelay func()
}

// fakeNATPacketConn simulates an unconnected proxy PacketConn behind a
// configurable NAT speaking real RFC 5389/5780/3489 STUN packets.
type fakeNATPacketConn struct {
	mu          sync.Mutex
	behavior    fakeNATBehavior
	servers     map[netip.AddrPort]fakeSTUNServerCfg
	mappedByDst map[netip.AddrPort]netip.AddrPort
	nextPort    uint16
	inbox       chan fakeUDPPacket
	deadline    time.Time
	closed      bool
	closedCh    chan struct{}
}

type fakeUDPPacket struct {
	data []byte
	from *net.UDPAddr
}

func newFakeNATPacketConn(behavior fakeNATBehavior, servers ...fakeSTUNServerCfg) *fakeNATPacketConn {
	m := make(map[netip.AddrPort]fakeSTUNServerCfg, len(servers))
	for _, s := range servers {
		m[s.addr] = s
	}
	return &fakeNATPacketConn{
		behavior:    behavior,
		servers:     m,
		mappedByDst: map[netip.AddrPort]netip.AddrPort{},
		nextPort:    40000,
		inbox:       make(chan fakeUDPPacket, 16),
		closedCh:    make(chan struct{}),
	}
}

func (c *fakeNATPacketConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return 0, net.ErrClosed
	}
	behavior := c.behavior
	udpAddr, ok := addr.(*net.UDPAddr)
	if !ok {
		c.mu.Unlock()
		return 0, errors.New("expected *net.UDPAddr")
	}
	dst := udpAddrToAddrPort(udpAddr)
	srv, exists := c.servers[dst]
	if !exists {
		// Also match when client sends Test IB directly to a server's OTHER-ADDRESS.
		for _, candidate := range c.servers {
			if candidate.otherAddr == dst {
				srv = fakeSTUNServerCfg{addr: dst, otherAddr: candidate.addr}
				exists = true
				break
			}
		}
	}
	if !exists || behavior == simUDPBlocked {
		c.mu.Unlock()
		return len(p), nil
	}

	if behavior == simMalformed || srv.malformed {
		c.mu.Unlock()
		c.enqueue([]byte("not-a-stun-packet"), udpAddr)
		return len(p), nil
	}

	if len(p) < stunHeaderSize || binary.BigEndian.Uint32(p[4:8]) != stunMagicCookie {
		c.mu.Unlock()
		return len(p), nil
	}
	var txID [12]byte
	copy(txID[:], p[8:20])

	if behavior == simBindingError || srv.errResp {
		c.mu.Unlock()
		resp := make([]byte, stunHeaderSize)
		binary.BigEndian.PutUint16(resp[0:2], stunBindingError)
		binary.BigEndian.PutUint32(resp[4:8], stunMagicCookie)
		copy(resp[8:20], txID[:])
		c.enqueue(resp, udpAddr)
		return len(p), nil
	}

	// Parse CHANGE-REQUEST attribute if present.
	var changeIP, changePort bool
	msgLen := int(binary.BigEndian.Uint16(p[2:4]))
	for off := stunHeaderSize; off+4 <= stunHeaderSize+msgLen && off+4 <= len(p); {
		at := binary.BigEndian.Uint16(p[off : off+2])
		al := int(binary.BigEndian.Uint16(p[off+2 : off+4]))
		if at == stunAttrChangeRequest && al == 4 && off+8 <= len(p) {
			flags := p[off+7]
			changeIP = flags&stunChangeIPFlag != 0
			changePort = flags&stunChangePortFlag != 0
		}
		off += 4 + ((al + 3) &^ 3)
	}

	// Apply server CHANGE-REQUEST quirks and NAT filtering rules.
	replyFrom := udpAddr
	if changeIP || changePort {
		if srv.changeReqErr {
			c.mu.Unlock()
			resp := make([]byte, stunHeaderSize)
			binary.BigEndian.PutUint16(resp[0:2], stunBindingError)
			binary.BigEndian.PutUint32(resp[4:8], stunMagicCookie)
			copy(resp[8:20], txID[:])
			c.enqueue(resp, udpAddr)
			return len(p), nil
		}
		if !srv.ignoreChangeReq {
			if changeIP && changePort {
				if behavior != simFullCone {
					c.mu.Unlock()
					return len(p), nil // Filtered out by NAT
				}
				if srv.otherAddr.IsValid() {
					replyFrom = addrPortToUDPAddr(srv.otherAddr)
				}
			} else if changePort {
				if srv.onChangePortDelay != nil {
					cb := srv.onChangePortDelay
					c.mu.Unlock()
					cb()
					return len(p), nil
				}
				if behavior != simFullCone && behavior != simRestrictedCone {
					c.mu.Unlock()
					return len(p), nil // Filtered out by Port Restricted / Symmetric NAT
				}
				if srv.otherAddr.IsValid() {
					replyFrom = &net.UDPAddr{IP: udpAddr.IP, Port: int(srv.otherAddr.Port())}
				}
			}
		}
	}

	// Compute mapped external address per NAT mapping behavior.
	var mapped netip.AddrPort
	if behavior == simSymmetric {
		if existing, ok := c.mappedByDst[dst]; ok {
			mapped = existing
		} else {
			c.nextPort++
			mapped = netip.AddrPortFrom(netip.MustParseAddr("198.51.100.42"), c.nextPort)
			c.mappedByDst[dst] = mapped
		}
	} else {
		mapped = netip.AddrPortFrom(netip.MustParseAddr("198.51.100.42"), 45000)
	}

	other := srv.otherAddr
	if behavior == simNoOtherAddr {
		other = netip.AddrPort{}
	}
	c.mu.Unlock()

	reply := encodeTestSTUNSuccess(txID, mapped, other)
	c.enqueue(reply, replyFrom)
	return len(p), nil
}

func (c *fakeNATPacketConn) enqueue(data []byte, from *net.UDPAddr) {
	select {
	case c.inbox <- fakeUDPPacket{data: data, from: from}:
	default:
	}
}

func (c *fakeNATPacketConn) ReadFrom(p []byte) (int, net.Addr, error) {
	c.mu.Lock()
	dl := c.deadline
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return 0, nil, net.ErrClosed
	}
	var timer <-chan time.Time
	if !dl.IsZero() {
		wait := time.Until(dl)
		if wait <= 0 {
			return 0, nil, timeoutError{}
		}
		t := time.NewTimer(wait)
		defer t.Stop()
		timer = t.C
	}
	select {
	case pkt := <-c.inbox:
		n := copy(p, pkt.data)
		return n, pkt.from, nil
	case <-timer:
		return 0, nil, timeoutError{}
	case <-c.closedCh:
		return 0, nil, net.ErrClosed
	}
}

func (c *fakeNATPacketConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		c.closed = true
		close(c.closedCh)
	}
	return nil
}

func (c *fakeNATPacketConn) LocalAddr() net.Addr {
	return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 50000}
}

func (c *fakeNATPacketConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	c.deadline = t
	c.mu.Unlock()
	return nil
}

func (c *fakeNATPacketConn) SetReadDeadline(t time.Time) error  { return c.SetDeadline(t) }
func (c *fakeNATPacketConn) SetWriteDeadline(t time.Time) error { return nil }

type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

type stunFakePath struct {
	fakePath
	listenFn func(ctx context.Context, network, initialAddr string) (net.PacketConn, error)
}

func (p *stunFakePath) ListenPacket(ctx context.Context, network, initialAddr string) (net.PacketConn, error) {
	return p.listenFn(ctx, network, initialAddr)
}

func encodeTestSTUNSuccess(txID [12]byte, mapped, other netip.AddrPort) []byte {
	var attrs []byte
	attrs = append(attrs, encodeTestXORAddr(stunAttrXORMappedAddress, mapped, txID)...)
	if other.IsValid() {
		attrs = append(attrs, encodeTestPlainAddr(stunAttrOtherAddress, other)...)
	}
	pkt := make([]byte, stunHeaderSize+len(attrs))
	binary.BigEndian.PutUint16(pkt[0:2], stunBindingSuccess)
	binary.BigEndian.PutUint16(pkt[2:4], uint16(len(attrs)))
	binary.BigEndian.PutUint32(pkt[4:8], stunMagicCookie)
	copy(pkt[8:20], txID[:])
	copy(pkt[20:], attrs)
	return pkt
}

func encodeTestXORAddr(attrType uint16, ap netip.AddrPort, txID [12]byte) []byte {
	ip4 := ap.Addr().Unmap().As4()
	var cookie [4]byte
	binary.BigEndian.PutUint32(cookie[:], stunMagicCookie)
	out := make([]byte, 12)
	binary.BigEndian.PutUint16(out[0:2], attrType)
	binary.BigEndian.PutUint16(out[2:4], 8)
	out[5] = stunFamilyIPv4
	binary.BigEndian.PutUint16(out[6:8], ap.Port()^uint16(stunMagicCookie>>16))
	for i := 0; i < 4; i++ {
		out[8+i] = ip4[i] ^ cookie[i]
	}
	return out
}

func encodeTestPlainAddr(attrType uint16, ap netip.AddrPort) []byte {
	ip4 := ap.Addr().Unmap().As4()
	out := make([]byte, 12)
	binary.BigEndian.PutUint16(out[0:2], attrType)
	binary.BigEndian.PutUint16(out[2:4], 8)
	out[5] = stunFamilyIPv4
	binary.BigEndian.PutUint16(out[6:8], ap.Port())
	copy(out[8:12], ip4[:])
	return out
}

func TestSTUNNATClassificationStateMachine(t *testing.T) {
	srv1Addr := netip.MustParseAddrPort("203.0.113.10:3478")
	srv1Other := netip.MustParseAddrPort("203.0.113.11:3479")
	srv2Addr := netip.MustParseAddrPort("203.0.113.20:3478")
	srv2Other := netip.MustParseAddrPort("203.0.113.21:3479")

	cases := []struct {
		name       string
		behavior   fakeNATBehavior
		targets    []Target
		servers    []fakeSTUNServerCfg
		wantStatus model.MeasurementStatus
		wantNAT    string
		wantText   string
		wantOwner  model.FailureOwner
	}{
		{
			name:       "Full Cone",
			behavior:   simFullCone,
			targets:    []Target{{Purpose: PurposeUDPEcho, URL: "stun://203.0.113.10:3478"}},
			servers:    []fakeSTUNServerCfg{{addr: srv1Addr, otherAddr: srv1Other}},
			wantStatus: model.StatusSuccess,
			wantNAT:    model.NATFullCone,
			wantText:   "Full Cone",
		},
		{
			name:       "Restricted Cone",
			behavior:   simRestrictedCone,
			targets:    []Target{{Purpose: PurposeUDPEcho, URL: "stun://203.0.113.10:3478"}},
			servers:    []fakeSTUNServerCfg{{addr: srv1Addr, otherAddr: srv1Other}},
			wantStatus: model.StatusSuccess,
			wantNAT:    model.NATRestrictedCone,
			wantText:   "Restricted Cone",
		},
		{
			name:       "Port Restricted Cone",
			behavior:   simPortRestrictedCone,
			targets:    []Target{{Purpose: PurposeUDPEcho, URL: "stun://203.0.113.10:3478"}},
			servers:    []fakeSTUNServerCfg{{addr: srv1Addr, otherAddr: srv1Other}},
			wantStatus: model.StatusSuccess,
			wantNAT:    model.NATPortRestrictedCone,
			wantText:   "Port Restricted Cone",
		},
		{
			name:       "Symmetric via OTHER-ADDRESS",
			behavior:   simSymmetric,
			targets:    []Target{{Purpose: PurposeUDPEcho, URL: "stun://203.0.113.10:3478"}},
			servers:    []fakeSTUNServerCfg{{addr: srv1Addr, otherAddr: srv1Other}},
			wantStatus: model.StatusSuccess,
			wantNAT:    model.NATSymmetric,
			wantText:   "Symmetric",
		},
		{
			name:     "Symmetric via second STUN when primary omits OTHER-ADDRESS",
			behavior: simSymmetric,
			targets: []Target{
				{Purpose: PurposeUDPEcho, URL: "stun://203.0.113.10:3478"},
				{Purpose: PurposeUDPEcho, URL: "stun://203.0.113.20:3478"},
			},
			servers: []fakeSTUNServerCfg{
				{addr: srv1Addr}, // no OTHER-ADDRESS
				{addr: srv2Addr}, // no OTHER-ADDRESS
			},
			wantStatus: model.StatusSuccess,
			wantNAT:    model.NATSymmetric,
			wantText:   "Symmetric",
		},
		{
			name:     "Full Cone via second STUN advertising OTHER-ADDRESS",
			behavior: simFullCone,
			targets: []Target{
				{Purpose: PurposeUDPEcho, URL: "stun://203.0.113.10:3478"},
				{Purpose: PurposeUDPEcho, URL: "stun://203.0.113.20:3478"},
			},
			servers: []fakeSTUNServerCfg{
				{addr: srv1Addr}, // omits OTHER-ADDRESS
				{addr: srv2Addr, otherAddr: srv2Other},
			},
			wantStatus: model.StatusSuccess,
			wantNAT:    model.NATFullCone,
			wantText:   "Full Cone",
		},
		{
			name:       "Honest Unknown single STUN without OTHER-ADDRESS",
			behavior:   simNoOtherAddr,
			targets:    []Target{{Purpose: PurposeUDPEcho, URL: "stun://203.0.113.10:3478"}},
			servers:    []fakeSTUNServerCfg{{addr: srv1Addr}},
			wantStatus: model.StatusUnknown,
			wantNAT:    model.NATUnknown,
			wantText:   "UDP 可通（NAT 类型未知）",
		},
		{
			name:     "Honest Unknown dual STUN without OTHER-ADDRESS same mapping",
			behavior: simNoOtherAddr,
			targets: []Target{
				{Purpose: PurposeUDPEcho, URL: "stun://203.0.113.10:3478"},
				{Purpose: PurposeUDPEcho, URL: "stun://203.0.113.20:3478"},
			},
			servers: []fakeSTUNServerCfg{
				{addr: srv1Addr},
				{addr: srv2Addr},
			},
			wantStatus: model.StatusUnknown,
			wantNAT:    model.NATUnknown,
			wantText:   "UDP 可通（NAT 类型未知）",
		},
		{
			name:       "UDP Blocked",
			behavior:   simUDPBlocked,
			targets:    []Target{{Purpose: PurposeUDPEcho, URL: "stun://203.0.113.10:3478"}},
			servers:    []fakeSTUNServerCfg{{addr: srv1Addr, otherAddr: srv1Other}},
			wantStatus: model.StatusRestricted,
			wantNAT:    model.NATUDPBlocked,
			wantText:   "UDP Blocked",
		},
		{
			name:       "Malformed STUN response fails honestly",
			behavior:   simMalformed,
			targets:    []Target{{Purpose: PurposeUDPEcho, URL: "stun://203.0.113.10:3478"}},
			servers:    []fakeSTUNServerCfg{{addr: srv1Addr, malformed: true}},
			wantStatus: model.StatusFailed,
			wantOwner:  model.OwnerTarget,
		},
		{
			name:       "STUN Binding Error fails honestly",
			behavior:   simBindingError,
			targets:    []Target{{Purpose: PurposeUDPEcho, URL: "stun://203.0.113.10:3478"}},
			servers:    []fakeSTUNServerCfg{{addr: srv1Addr, errResp: true}},
			wantStatus: model.StatusFailed,
			wantOwner:  model.OwnerTarget,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := &stunFakePath{
				fakePath: fakePath{supports: true},
				listenFn: func(ctx context.Context, network, initialAddr string) (net.PacketConn, error) {
					return newFakeNATPacketConn(tc.behavior, tc.servers...), nil
				},
			}
			eng := New(Config{
				Targets:       tc.targets,
				SingleTimeout: 200 * time.Millisecond,
			}, nil)
			m := runOne(t, eng, path, ItemUDP)
			if m.Status != tc.wantStatus {
				t.Fatalf("status = %s, want %s (nat=%q text=%q msg=%q)", m.Status, tc.wantStatus, m.NATType, m.Text, m.Message)
			}
			if m.NATType != tc.wantNAT {
				t.Fatalf("NATType = %q, want %q", m.NATType, tc.wantNAT)
			}
			if tc.wantText != "" && m.Text != tc.wantText {
				t.Fatalf("Text = %q, want %q", m.Text, tc.wantText)
			}
			if tc.wantOwner != "" && m.FailureOwner != tc.wantOwner {
				t.Fatalf("FailureOwner = %q, want %q", m.FailureOwner, tc.wantOwner)
			}
		})
	}
}

func TestSTUNNodeUnsupportedUDP(t *testing.T) {
	eng := New(Config{
		Targets:       []Target{{Purpose: PurposeUDPEcho, URL: "stun://203.0.113.10:3478"}},
		SingleTimeout: 200 * time.Millisecond,
	}, nil)

	// SupportsUDP == false
	m := runOne(t, eng, &fakePath{supports: false}, ItemUDP)
	if m.Status != model.StatusUnsupported || m.FailureOwner != model.OwnerNode || m.NATType != model.NATUnsupported {
		t.Fatalf("SupportsUDP=false => %+v", m)
	}

	// ListenPacket returns ErrUDPUnsupported
	path := &stunFakePath{
		fakePath: fakePath{supports: true},
		listenFn: func(ctx context.Context, network, initialAddr string) (net.PacketConn, error) {
			return nil, nodes.ErrUDPUnsupported
		},
	}
	m2 := runOne(t, eng, path, ItemUDP)
	if m2.Status != model.StatusUnsupported || m2.FailureOwner != model.OwnerNode || m2.NATType != model.NATUnsupported {
		t.Fatalf("ErrUDPUnsupported => %+v", m2)
	}
}

func TestProbeSTUNDirectLoopback(t *testing.T) {
	srvPC, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen loopback stun: %v", err)
	}
	defer srvPC.Close()
	otherAP := netip.MustParseAddrPort("198.51.100.99:3479")
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := srvPC.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < stunHeaderSize || binary.BigEndian.Uint32(buf[4:8]) != stunMagicCookie {
				continue
			}
			var txID [12]byte
			copy(txID[:], buf[8:20])
			mapped := udpAddrToAddrPort(from.(*net.UDPAddr))
			_, _ = srvPC.WriteTo(encodeTestSTUNSuccess(txID, mapped, otherAP), from)
		}
	}()

	rawURL := "stun://" + srvPC.LocalAddr().String()
	mapped, hasOther, err := ProbeSTUNDirect(context.Background(), rawURL, 2*time.Second)
	if err != nil {
		t.Fatalf("ProbeSTUNDirect: %v", err)
	}
	if !strings.HasPrefix(mapped, "127.0.0.1:") || !hasOther {
		t.Fatalf("ProbeSTUNDirect = mapped=%q hasOther=%v", mapped, hasOther)
	}
}

func TestTargetValidURLAcceptsSTUNOnlyForUDPEcho(t *testing.T) {
	for _, tc := range []struct {
		target Target
		want   bool
	}{
		{Target{Purpose: PurposeUDPEcho, URL: "stun://stun.miwifi.com:3478"}, true},
		{Target{Purpose: PurposeUDPEcho, URL: "stun://stun.syncthing.net"}, true},
		{Target{Purpose: PurposeUDPEcho, URL: "http://udp.example.test:4000"}, true},
		{Target{Purpose: PurposeUDPEcho, URL: "stun://:3478"}, false},
		{Target{Purpose: PurposeUDPEcho, URL: "stun://stun.example.com:99999"}, false},
		{Target{Purpose: PurposeLatency, URL: "stun://stun.miwifi.com:3478"}, false},
	} {
		if got := tc.target.ValidURL(); got != tc.want {
			t.Errorf("Target(%s, %q).ValidURL() = %v, want %v", tc.target.Purpose, tc.target.URL, got, tc.want)
		}
	}
	if probs := ValidateTargets([]Target{
		{Purpose: PurposeUDPEcho, URL: "stun://stun.miwifi.com:3478"},
		{Purpose: PurposeUDPEcho, URL: "stun://stun.syncthing.net"},
	}); len(probs) != 0 {
		t.Fatalf("valid stun targets rejected: %v", probs)
	}
}

func TestSTUNChangeRequestErrorsAndIgnoredReplies(t *testing.T) {
	srvAddr := netip.MustParseAddrPort("203.0.113.10:3478")
	srvOther := netip.MustParseAddrPort("203.0.113.11:3479")

	for _, tc := range []struct {
		name       string
		behavior   fakeNATBehavior
		srvCfg     fakeSTUNServerCfg
		wantStatus model.MeasurementStatus
		wantNAT    string
	}{
		{
			name:       "420 Binding Error on CHANGE-REQUEST under Cone NAT yields honest Unknown",
			behavior:   simFullCone,
			srvCfg:     fakeSTUNServerCfg{addr: srvAddr, otherAddr: srvOther, changeReqErr: true},
			wantStatus: model.StatusUnknown,
			wantNAT:    model.NATUnknown,
		},
		{
			name:       "420 Binding Error on CHANGE-REQUEST still detects Symmetric via Test IB",
			behavior:   simSymmetric,
			srvCfg:     fakeSTUNServerCfg{addr: srvAddr, otherAddr: srvOther, changeReqErr: true},
			wantStatus: model.StatusSuccess,
			wantNAT:    model.NATSymmetric,
		},
		{
			name:       "Server ignoring CHANGE-REQUEST under Cone NAT yields honest Unknown not Full Cone",
			behavior:   simPortRestrictedCone,
			srvCfg:     fakeSTUNServerCfg{addr: srvAddr, otherAddr: srvOther, ignoreChangeReq: true},
			wantStatus: model.StatusUnknown,
			wantNAT:    model.NATUnknown,
		},
		{
			name:       "Server ignoring CHANGE-REQUEST under Symmetric NAT still detects Symmetric not Full Cone",
			behavior:   simSymmetric,
			srvCfg:     fakeSTUNServerCfg{addr: srvAddr, otherAddr: srvOther, ignoreChangeReq: true},
			wantStatus: model.StatusSuccess,
			wantNAT:    model.NATSymmetric,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := &stunFakePath{
				fakePath: fakePath{supports: true},
				listenFn: func(ctx context.Context, network, initialAddr string) (net.PacketConn, error) {
					return newFakeNATPacketConn(tc.behavior, tc.srvCfg), nil
				},
			}
			eng := New(Config{
				Targets:       []Target{{Purpose: PurposeUDPEcho, URL: "stun://203.0.113.10:3478"}},
				SingleTimeout: 200 * time.Millisecond,
			}, nil)
			m := runOne(t, eng, path, ItemUDP)
			if m.Status != tc.wantStatus || m.NATType != tc.wantNAT {
				t.Fatalf("got status=%s nat=%q (msg=%q), want status=%s nat=%q",
					m.Status, m.NATType, m.Message, tc.wantStatus, tc.wantNAT)
			}
		})
	}
}

func TestSTUNCancellationDuringTestIIIDoesNotClaimPortRestricted(t *testing.T) {
	srvAddr := netip.MustParseAddrPort("203.0.113.10:3478")
	srvOther := netip.MustParseAddrPort("203.0.113.11:3479")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	path := &stunFakePath{
		fakePath: fakePath{supports: true},
		listenFn: func(ctx context.Context, network, initialAddr string) (net.PacketConn, error) {
			return newFakeNATPacketConn(simPortRestrictedCone, fakeSTUNServerCfg{
				addr:              srvAddr,
				otherAddr:         srvOther,
				onChangePortDelay: cancel,
			}), nil
		},
	}
	eng := New(Config{
		Targets:       []Target{{Purpose: PurposeUDPEcho, URL: "stun://203.0.113.10:3478"}},
		SingleTimeout: 200 * time.Millisecond,
	}, nil)
	got := eng.RunNode(ctx, path, Batch{TaskID: "t", NodeID: "n", BackendID: "b", Selection: selectionOf(ItemUDP)})
	if len(got) != 1 {
		t.Fatalf("expected 1 measurement, got %d", len(got))
	}
	m := got[0]
	if m.Status == model.StatusSuccess || m.NATType == model.NATPortRestrictedCone {
		t.Fatalf("canceled Test III must not claim Port Restricted Cone: %+v", m)
	}
}

func TestSTUNPassesResolvedIPToListenPacket(t *testing.T) {
	var seenInitialAddr string
	path := &stunFakePath{
		fakePath: fakePath{supports: true},
		listenFn: func(ctx context.Context, network, initialAddr string) (net.PacketConn, error) {
			seenInitialAddr = initialAddr
			ap, err := netip.ParseAddrPort(initialAddr)
			if err != nil {
				t.Errorf("ListenPacket initialAddr %q is not a resolved ip:port: %v", initialAddr, err)
				return nil, err
			}
			other := netip.AddrPortFrom(netip.MustParseAddr("203.0.113.11"), 3479)
			return newFakeNATPacketConn(simFullCone, fakeSTUNServerCfg{addr: ap, otherAddr: other}), nil
		},
	}
	eng := New(Config{
		Targets:       []Target{{Purpose: PurposeUDPEcho, URL: "stun://localhost:3478"}},
		SingleTimeout: 200 * time.Millisecond,
	}, nil)
	m := runOne(t, eng, path, ItemUDP)
	if m.Status != model.StatusSuccess || m.NATType != model.NATFullCone {
		t.Fatalf("localhost stun measurement = %+v", m)
	}
	if strings.Contains(seenInitialAddr, "localhost") {
		t.Fatalf("ListenPacket received unresolved hostname %q", seenInitialAddr)
	}
}
