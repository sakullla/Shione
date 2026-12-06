package engine

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/nodes"
)

const (
	stunHeaderSize = 20

	stunBindingRequest uint16 = 0x0001
	stunBindingSuccess uint16 = 0x0101
	stunBindingError   uint16 = 0x0111

	stunMagicCookie uint32 = 0x2112A442

	stunAttrMappedAddress    uint16 = 0x0001
	stunAttrChangeRequest    uint16 = 0x0003
	stunAttrChangedAddress   uint16 = 0x0005
	stunAttrXORMappedAddress uint16 = 0x0020
	stunAttrXORMappedAlt     uint16 = 0x8020
	stunAttrOtherAddress     uint16 = 0x802C

	stunFamilyIPv4 byte = 0x01
	stunFamilyIPv6 byte = 0x02

	stunChangeIPFlag   byte = 0x04
	stunChangePortFlag byte = 0x02
)

var (
	errSTUNTxMismatch    = errors.New("stun transaction id mismatch")
	errSTUNTimeout       = errors.New("stun request timed out")
	errSTUNBindingError  = errors.New("stun server returned binding error response")
	errSTUNMalformed     = errors.New("malformed stun response")
	errSTUNChangeIgnored = errors.New("stun server ignored CHANGE-REQUEST and replied from primary address")
)

type stunResponse struct {
	Mapped netip.AddrPort
	Other  netip.AddrPort
}

// isSTUNTarget reports whether target uses the stun:// scheme.
func isSTUNTarget(t *Target) bool {
	if t == nil {
		return false
	}
	u, err := url.Parse(strings.TrimSpace(t.URL))
	return err == nil && strings.EqualFold(u.Scheme, "stun")
}

// parseSTUNURL validates a stun://host[:port] URL and returns host:port with
// default port 3478.
func parseSTUNURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(u.Scheme, "stun") || u.Host == "" {
		return "", fmt.Errorf("target %q must be a stun://host[:port] URL", raw)
	}
	host := u.Hostname()
	if host == "" {
		return "", fmt.Errorf("target %q has empty stun host", raw)
	}
	port := u.Port()
	if port == "" {
		port = "3478"
	} else {
		p, err := strconv.ParseUint(port, 10, 16)
		if err != nil || p == 0 {
			return "", fmt.Errorf("target %q has invalid stun port %q", raw, port)
		}
	}
	return net.JoinHostPort(host, port), nil
}

// buildSTUNBindingRequest encodes an RFC 5389/5780/3489 STUN Binding Request
// with an optional CHANGE-REQUEST attribute.
func buildSTUNBindingRequest(changeIP, changePort bool) ([]byte, [12]byte, error) {
	var txID [12]byte
	if _, err := rand.Read(txID[:]); err != nil {
		return nil, txID, fmt.Errorf("generate stun transaction id: %w", err)
	}
	var attrLen uint16
	if changeIP || changePort {
		attrLen = 8 // 4-byte TLV header + 4-byte value
	}
	pkt := make([]byte, stunHeaderSize+int(attrLen))
	binary.BigEndian.PutUint16(pkt[0:2], stunBindingRequest)
	binary.BigEndian.PutUint16(pkt[2:4], attrLen)
	binary.BigEndian.PutUint32(pkt[4:8], stunMagicCookie)
	copy(pkt[8:20], txID[:])
	if attrLen > 0 {
		var flags byte
		if changeIP {
			flags |= stunChangeIPFlag
		}
		if changePort {
			flags |= stunChangePortFlag
		}
		binary.BigEndian.PutUint16(pkt[20:22], stunAttrChangeRequest)
		binary.BigEndian.PutUint16(pkt[22:24], 4)
		pkt[27] = flags
	}
	return pkt, txID, nil
}

// parseSTUNResponse decodes a STUN Binding Response and validates the magic
// cookie and transaction ID.
func parseSTUNResponse(pkt []byte, expectTxID [12]byte) (stunResponse, error) {
	if len(pkt) < stunHeaderSize {
		return stunResponse{}, errSTUNMalformed
	}
	msgType := binary.BigEndian.Uint16(pkt[0:2])
	msgLen := int(binary.BigEndian.Uint16(pkt[2:4]))
	cookie := binary.BigEndian.Uint32(pkt[4:8])
	if cookie != stunMagicCookie {
		return stunResponse{}, errSTUNMalformed
	}
	if stunHeaderSize+msgLen > len(pkt) {
		return stunResponse{}, errSTUNMalformed
	}
	var gotTx [12]byte
	copy(gotTx[:], pkt[8:20])
	if gotTx != expectTxID {
		return stunResponse{}, errSTUNTxMismatch
	}
	if msgType == stunBindingError {
		return stunResponse{}, errSTUNBindingError
	}
	if msgType != stunBindingSuccess {
		return stunResponse{}, errSTUNMalformed
	}

	var xorMapped, xorMappedAlt, mapped, other, changed netip.AddrPort
	off := stunHeaderSize
	end := stunHeaderSize + msgLen
	for off+4 <= end {
		attrType := binary.BigEndian.Uint16(pkt[off : off+2])
		attrLen := int(binary.BigEndian.Uint16(pkt[off+2 : off+4]))
		valStart := off + 4
		valEnd := valStart + attrLen
		if valEnd > end {
			return stunResponse{}, errSTUNMalformed
		}
		val := pkt[valStart:valEnd]
		switch attrType {
		case stunAttrXORMappedAddress:
			if ap, ok := decodeSTUNAddress(val, true, expectTxID); ok {
				xorMapped = ap
			}
		case stunAttrXORMappedAlt:
			if ap, ok := decodeSTUNAddress(val, true, expectTxID); ok {
				xorMappedAlt = ap
			}
		case stunAttrMappedAddress:
			if ap, ok := decodeSTUNAddress(val, false, expectTxID); ok {
				mapped = ap
			}
		case stunAttrOtherAddress:
			if ap, ok := decodeSTUNAddress(val, false, expectTxID); ok {
				other = ap
			}
		case stunAttrChangedAddress:
			if ap, ok := decodeSTUNAddress(val, false, expectTxID); ok {
				changed = ap
			}
		}
		padded := (attrLen + 3) &^ 3
		off = valStart + padded
	}

	var resp stunResponse
	switch {
	case xorMapped.IsValid():
		resp.Mapped = xorMapped
	case xorMappedAlt.IsValid():
		resp.Mapped = xorMappedAlt
	case mapped.IsValid():
		resp.Mapped = mapped
	default:
		return stunResponse{}, errSTUNMalformed
	}
	if other.IsValid() {
		resp.Other = other
	} else if changed.IsValid() {
		resp.Other = changed
	}
	return resp, nil
}

func decodeSTUNAddress(val []byte, xor bool, txID [12]byte) (netip.AddrPort, bool) {
	if len(val) < 4 {
		return netip.AddrPort{}, false
	}
	family := val[1]
	port := binary.BigEndian.Uint16(val[2:4])
	if xor {
		port ^= uint16(stunMagicCookie >> 16)
	}
	switch family {
	case stunFamilyIPv4:
		if len(val) < 8 {
			return netip.AddrPort{}, false
		}
		var b [4]byte
		copy(b[:], val[4:8])
		if xor {
			var cookieBytes [4]byte
			binary.BigEndian.PutUint32(cookieBytes[:], stunMagicCookie)
			for i := 0; i < 4; i++ {
				b[i] ^= cookieBytes[i]
			}
		}
		return netip.AddrPortFrom(netip.AddrFrom4(b), port), true
	case stunFamilyIPv6:
		if len(val) < 20 {
			return netip.AddrPort{}, false
		}
		var b [16]byte
		copy(b[:], val[4:20])
		if xor {
			var mask [16]byte
			binary.BigEndian.PutUint32(mask[0:4], stunMagicCookie)
			copy(mask[4:16], txID[:])
			for i := 0; i < 16; i++ {
				b[i] ^= mask[i]
			}
		}
		return netip.AddrPortFrom(netip.AddrFrom16(b).Unmap(), port), true
	default:
		return netip.AddrPort{}, false
	}
}

func resolveSTUNUDPAddr(ctx context.Context, hostPort string, timeout time.Duration) (*net.UDPAddr, error) {
	if ap, err := netip.ParseAddrPort(hostPort); err == nil {
		return addrPortToUDPAddr(ap), nil
	}
	host, portStr, err := net.SplitHostPort(hostPort)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return nil, fmt.Errorf("invalid port %q", portStr)
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return &net.UDPAddr{IP: ip.Unmap().AsSlice(), Port: port}, nil
	}
	rCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(rCtx, "ip4", host)
	if err != nil || len(ips) == 0 {
		ips, err = net.DefaultResolver.LookupNetIP(rCtx, "ip", host)
	}
	if err != nil || len(ips) == 0 {
		if err == nil {
			err = errors.New("no addresses returned")
		}
		return nil, err
	}
	return &net.UDPAddr{IP: ips[0].Unmap().AsSlice(), Port: port}, nil
}

// addrPortToUDPAddr converts a netip.AddrPort into a *net.UDPAddr.
func addrPortToUDPAddr(ap netip.AddrPort) *net.UDPAddr {
	addr := ap.Addr().Unmap()
	return &net.UDPAddr{IP: addr.AsSlice(), Port: int(ap.Port())}
}

func udpAddrToAddrPort(a *net.UDPAddr) netip.AddrPort {
	if a == nil {
		return netip.AddrPort{}
	}
	addr, ok := netip.AddrFromSlice(a.IP)
	if !ok {
		return netip.AddrPort{}
	}
	return netip.AddrPortFrom(addr.Unmap(), uint16(a.Port))
}

func addrToAddrPort(a net.Addr) netip.AddrPort {
	if a == nil {
		return netip.AddrPort{}
	}
	if u, ok := a.(*net.UDPAddr); ok {
		return udpAddrToAddrPort(u)
	}
	if ap, err := netip.ParseAddrPort(a.String()); err == nil {
		return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
	}
	return netip.AddrPort{}
}

func usableOtherAddress(primary *net.UDPAddr, other netip.AddrPort) bool {
	if !other.IsValid() || other.Port() == 0 || other.Addr().IsUnspecified() {
		return false
	}
	p := udpAddrToAddrPort(primary)
	if !p.IsValid() {
		return false
	}
	return other.Addr().Unmap() != p.Addr().Unmap() && other.Port() != p.Port()
}

// stunExchange sends one STUN Binding Request over pc to dst and waits for the
// matching Binding Success Response, retransmitting once on UDP timeout.
func stunExchange(ctx context.Context, pc net.PacketConn, dst *net.UDPAddr, changeIP, changePort bool, timeout time.Duration) (stunResponse, error) {
	if timeout <= 0 {
		timeout = time.Second
	}
	pkt, txID, err := buildSTUNBindingRequest(changeIP, changePort)
	if err != nil {
		return stunResponse{}, err
	}
	attempts := 2
	perAttempt := timeout / time.Duration(attempts)
	if perAttempt < 25*time.Millisecond {
		attempts = 1
		perAttempt = timeout
	}
	buf := make([]byte, 1500)
	var sawMalformed bool
	for attempt := 0; attempt < attempts; attempt++ {
		if ctx.Err() != nil {
			return stunResponse{}, ctx.Err()
		}
		deadline := time.Now().Add(perAttempt)
		if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
			deadline = ctxDeadline
		}
		_ = pc.SetDeadline(deadline)
		if _, err := pc.WriteTo(pkt, dst); err != nil {
			return stunResponse{}, fmt.Errorf("stun write failed: %w", err)
		}
		for {
			n, from, err := pc.ReadFrom(buf)
			if err != nil {
				if ctx.Err() != nil {
					return stunResponse{}, ctx.Err()
				}
				if isDeadline(err) {
					break
				}
				return stunResponse{}, fmt.Errorf("stun read failed: %w", err)
			}
			resp, parseErr := parseSTUNResponse(buf[:n], txID)
			if parseErr == nil {
				if changeIP || changePort {
					fromAP := addrToAddrPort(from)
					dstAP := udpAddrToAddrPort(dst)
					if !fromAP.IsValid() || !dstAP.IsValid() {
						return stunResponse{}, errSTUNChangeIgnored
					}
					if changeIP && fromAP.Addr().Unmap() == dstAP.Addr().Unmap() {
						return stunResponse{}, errSTUNChangeIgnored
					}
					if changePort && fromAP.Port() == dstAP.Port() {
						return stunResponse{}, errSTUNChangeIgnored
					}
				}
				return resp, nil
			}
			if errors.Is(parseErr, errSTUNBindingError) {
				return stunResponse{}, parseErr
			}
			if errors.Is(parseErr, errSTUNTxMismatch) {
				continue
			}
			sawMalformed = true
		}
	}
	if sawMalformed {
		return stunResponse{}, errSTUNMalformed
	}
	return stunResponse{}, errSTUNTimeout
}

// ProbeSTUNDirect performs a direct (non-proxied) STUN Binding Request against
// a stun://host[:port] URL. It is intended for administrator target validation
// (control.TestTarget), never for node detection traffic.
func ProbeSTUNDirect(ctx context.Context, rawURL string, timeout time.Duration) (string, bool, error) {
	hostPort, err := parseSTUNURL(rawURL)
	if err != nil {
		return "", false, err
	}
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	dst, err := resolveSTUNUDPAddr(ctx, hostPort, timeout)
	if err != nil {
		return "", false, fmt.Errorf("resolve stun target %s: %w", hostPort, err)
	}
	network := "udp4"
	if dst.IP.To4() == nil {
		network = "udp6"
	}
	pc, err := net.ListenPacket(network, "")
	if err != nil {
		return "", false, fmt.Errorf("open udp socket: %w", err)
	}
	defer pc.Close()
	resp, err := stunExchange(ctx, pc, dst, false, false, timeout)
	if err != nil {
		return "", false, err
	}
	return resp.Mapped.String(), usableOtherAddress(dst, resp.Other), nil
}

type resolvedSTUN struct {
	rawURL   string
	hostPort string
	addr     *net.UDPAddr
}

func stunStepTimeout(single time.Duration) time.Duration {
	if single <= 0 {
		return 1500 * time.Millisecond
	}
	step := single / 2
	if step > 1500*time.Millisecond {
		step = 1500 * time.Millisecond
	}
	if step < 100*time.Millisecond {
		step = min(single, 100*time.Millisecond)
	}
	return step
}

// stunNATItem classifies the node's UDP NAT type over a shared Mihomo
// PacketConn using RFC 5780 / RFC 3489 STUN Binding tests.
func stunNATItem(ctx context.Context, r *run, base model.Measurement, targets []*Target) model.Measurement {
	if !r.path.SupportsUDP() {
		return stunUnsupported(base, "udp not supported by node or adapter")
	}

	stepTimeout := stunStepTimeout(r.engine.Config.SingleTimeout)
	var resolved []resolvedSTUN
	var resolveErr error
	for _, t := range targets {
		hostPort, err := parseSTUNURL(t.URL)
		if err != nil {
			if resolveErr == nil {
				resolveErr = err
			}
			continue
		}
		addr, err := resolveSTUNUDPAddr(ctx, hostPort, max(stepTimeout, time.Second))
		if err != nil {
			if resolveErr == nil {
				resolveErr = err
			}
			continue
		}
		resolved = append(resolved, resolvedSTUN{rawURL: t.URL, hostPort: hostPort, addr: addr})
	}
	if len(resolved) == 0 {
		if resolveErr == nil {
			resolveErr = errors.New("no valid stun target configured")
		}
		return fail(base, model.OwnerTarget, "stun server unreachable: "+resolveErr.Error())
	}

	listener, ok := r.path.(PacketListener)
	if !ok {
		return stunFallbackConnected(ctx, r, base, resolved[0], stepTimeout)
	}
	pc, err := listener.ListenPacket(ctx, "udp", resolved[0].addr.String())
	if err != nil {
		if errors.Is(err, nodes.ErrUDPUnsupported) {
			return stunUnsupported(base, "udp not supported by node or adapter: "+err.Error())
		}
		if isNodeError(err) {
			return fail(base, model.OwnerNode, "udp session through node failed: "+err.Error())
		}
		return stunUnsupported(base, "udp not supported by node or adapter: "+err.Error())
	}
	defer pc.Close()

	// Test I: try configured STUN servers until one yields a valid Binding Success.
	primaryIdx := -1
	var resp1 stunResponse
	var firstProtocolErr error
	var writeFailed bool
	var lastErr error
	for i, srv := range resolved {
		resp, err := stunExchange(ctx, pc, srv.addr, false, false, stepTimeout)
		if err == nil {
			primaryIdx = i
			resp1 = resp
			break
		}
		lastErr = err
		if ctx.Err() != nil {
			m := fail(base, model.OwnerBackend, "stun detection canceled: "+ctx.Err().Error())
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				m.Status = model.StatusTimeout
			}
			return m
		}
		if errors.Is(err, errSTUNMalformed) || errors.Is(err, errSTUNBindingError) {
			if firstProtocolErr == nil {
				firstProtocolErr = err
			}
			continue
		}
		if !errors.Is(err, errSTUNTimeout) {
			writeFailed = true
		}
	}
	if primaryIdx < 0 {
		if firstProtocolErr != nil {
			return fail(base, model.OwnerTarget, "stun server returned invalid response: "+firstProtocolErr.Error())
		}
		reason := "network blocks udp: no stun binding reply"
		if writeFailed && lastErr != nil {
			reason = "network blocks udp: " + lastErr.Error()
		}
		return stunBlocked(base, reason)
	}

	primary := resolved[primaryIdx]
	mapped1 := resp1.Mapped

	// Path A: Primary server returned usable OTHER-ADDRESS / CHANGED-ADDRESS.
	if usableOtherAddress(primary.addr, resp1.Other) {
		if m, decided := classifyWithChangeRequest(ctx, pc, base, primary, mapped1, resp1.Other, stepTimeout); decided {
			return m
		}
	}

	// Path B: Primary lacked usable OTHER-ADDRESS (or Test IB to OTHER-ADDRESS
	// failed). If another STUN server with a distinct address is configured,
	// probe it on the SAME PacketConn to detect Symmetric NAT or obtain an
	// OTHER-ADDRESS capable server.
	for i, secondary := range resolved {
		if i == primaryIdx {
			continue
		}
		if udpAddrToAddrPort(secondary.addr) == udpAddrToAddrPort(primary.addr) {
			continue
		}
		resp2, err := stunExchange(ctx, pc, secondary.addr, false, false, stepTimeout)
		if err != nil {
			if ctx.Err() != nil {
				return stunCanceled(base, ctx.Err())
			}
			continue
		}
		if resp2.Mapped != mapped1 {
			return stunSuccess(base, model.NATSymmetric, "Symmetric",
				fmt.Sprintf("stun=%s+%s nat=%s mapped1=%s mapped2=%s", primary.rawURL, secondary.rawURL, model.NATSymmetric, mapped1, resp2.Mapped))
		}
		// Endpoint-independent mapping confirmed across two servers. If the
		// second server advertises OTHER-ADDRESS, run Test II + Test III to
		// distinguish Full Cone / Restricted Cone / Port Restricted Cone.
		if usableOtherAddress(secondary.addr, resp2.Other) {
			if m, decided := classifyConeFiltering(ctx, pc, base, secondary, resp2.Mapped, stepTimeout, true); decided {
				return m
			}
		}
		return stunUnknown(base,
			fmt.Sprintf("stun=%s+%s nat=%s mapped=%s; endpoint-independent mapping observed but cone filtering could not be verified", primary.rawURL, secondary.rawURL, model.NATUnknown, mapped1))
	}

	// Honest unknown: UDP works, but without verified OTHER-ADDRESS/CHANGE-REQUEST
	// support we cannot determine the NAT classification without guessing.
	return stunUnknown(base,
		fmt.Sprintf("stun=%s nat=%s mapped=%s; server did not support full NAT filtering classification", primary.rawURL, model.NATUnknown, mapped1))
}

func stunCanceled(base model.Measurement, err error) model.Measurement {
	m := fail(base, model.OwnerBackend, "stun detection canceled: "+err.Error())
	if errors.Is(err, context.DeadlineExceeded) {
		m.Status = model.StatusTimeout
	}
	return m
}

func classifyWithChangeRequest(ctx context.Context, pc net.PacketConn, base model.Measurement, srv resolvedSTUN, mapped1, other netip.AddrPort, stepTimeout time.Duration) (model.Measurement, bool) {
	// Test II: ask server to reply from a different IP and port.
	_, err := stunExchange(ctx, pc, srv.addr, true, true, stepTimeout)
	if err == nil {
		return stunSuccess(base, model.NATFullCone, "Full Cone",
			fmt.Sprintf("stun=%s nat=%s mapped=%s", srv.rawURL, model.NATFullCone, mapped1)), true
	}
	if ctx.Err() != nil {
		return stunCanceled(base, ctx.Err()), true
	}
	// Only an actual UDP timeout proves the NAT filtered Test II; a Binding
	// Error (e.g. 420 Unknown Attribute) or ignored CHANGE-REQUEST means this
	// server cannot verify cone filtering, though Test IB can still detect
	// Symmetric NAT.
	testIIFiltered := errors.Is(err, errSTUNTimeout)

	// Test IB: send plain Binding Request directly to OTHER-ADDRESS to test
	// whether mapping changes per destination (Symmetric vs Cone).
	respOther, err := stunExchange(ctx, pc, addrPortToUDPAddr(other), false, false, stepTimeout)
	if err != nil {
		if ctx.Err() != nil {
			return stunCanceled(base, ctx.Err()), true
		}
		return model.Measurement{}, false
	}
	if respOther.Mapped != mapped1 {
		return stunSuccess(base, model.NATSymmetric, "Symmetric",
			fmt.Sprintf("stun=%s nat=%s mapped1=%s mapped2=%s", srv.rawURL, model.NATSymmetric, mapped1, respOther.Mapped)), true
	}
	if !testIIFiltered {
		return model.Measurement{}, false
	}

	// Mapping is endpoint-independent and Test II genuinely timed out, so run
	// Test III to distinguish Restricted vs Port Restricted Cone.
	return classifyConeFiltering(ctx, pc, base, srv, mapped1, stepTimeout, false)
}

func classifyConeFiltering(ctx context.Context, pc net.PacketConn, base model.Measurement, srv resolvedSTUN, mapped netip.AddrPort, stepTimeout time.Duration, checkFullCone bool) (model.Measurement, bool) {
	if checkFullCone {
		_, err := stunExchange(ctx, pc, srv.addr, true, true, stepTimeout)
		if err == nil {
			return stunSuccess(base, model.NATFullCone, "Full Cone",
				fmt.Sprintf("stun=%s nat=%s mapped=%s", srv.rawURL, model.NATFullCone, mapped)), true
		}
		if ctx.Err() != nil {
			return stunCanceled(base, ctx.Err()), true
		}
		if !errors.Is(err, errSTUNTimeout) {
			return model.Measurement{}, false
		}
	}
	// Test III: ask server to reply from the same IP but a different port.
	_, err := stunExchange(ctx, pc, srv.addr, false, true, stepTimeout)
	if err == nil {
		return stunSuccess(base, model.NATRestrictedCone, "Restricted Cone",
			fmt.Sprintf("stun=%s nat=%s mapped=%s", srv.rawURL, model.NATRestrictedCone, mapped)), true
	}
	if ctx.Err() != nil {
		return stunCanceled(base, ctx.Err()), true
	}
	if errors.Is(err, errSTUNTimeout) {
		return stunSuccess(base, model.NATPortRestrictedCone, "Port Restricted Cone",
			fmt.Sprintf("stun=%s nat=%s mapped=%s", srv.rawURL, model.NATPortRestrictedCone, mapped)), true
	}
	return model.Measurement{}, false
}

func stunFallbackConnected(ctx context.Context, r *run, base model.Measurement, srv resolvedSTUN, stepTimeout time.Duration) model.Measurement {
	conn, err := r.path.DialPacket(ctx, "udp", srv.addr.String())
	if err != nil {
		if errors.Is(err, nodes.ErrUDPUnsupported) {
			return stunUnsupported(base, "udp not supported by node or adapter: "+err.Error())
		}
		if isNodeError(err) {
			return fail(base, model.OwnerNode, "udp session through node failed: "+err.Error())
		}
		return stunUnsupported(base, "udp not supported by node or adapter: "+err.Error())
	}
	defer conn.Close()
	pkt, txID, err := buildSTUNBindingRequest(false, false)
	if err != nil {
		return fail(base, model.OwnerBackend, err.Error())
	}
	_ = conn.SetDeadline(time.Now().Add(stepTimeout))
	if _, err := conn.Write(pkt); err != nil {
		return stunBlocked(base, "network blocks udp: "+err.Error())
	}
	buf := make([]byte, 1500)
	n, err := conn.Read(buf)
	if err != nil {
		return stunBlocked(base, "network blocks udp: no stun binding reply")
	}
	resp, err := parseSTUNResponse(buf[:n], txID)
	if err != nil {
		return fail(base, model.OwnerTarget, "stun server returned invalid response: "+err.Error())
	}
	return stunUnknown(base, fmt.Sprintf("stun=%s nat=%s mapped=%s; connected udp path cannot probe alternate peers", srv.rawURL, model.NATUnknown, resp.Mapped))
}

func stunSuccess(base model.Measurement, natType, label, msg string) model.Measurement {
	m := okText(base, label)
	m.NATType = natType
	m.Message = msg
	return m
}

func stunBlocked(base model.Measurement, msg string) model.Measurement {
	m := restricted(base, msg, "UDP Blocked")
	m.NATType = model.NATUDPBlocked
	return m
}

func stunUnsupported(base model.Measurement, msg string) model.Measurement {
	m := unsupported(base, msg)
	m.NATType = model.NATUnsupported
	m.Text = "Unsupported"
	m.HasText = true
	return m
}

func stunUnknown(base model.Measurement, msg string) model.Measurement {
	m := unknownMeasurement(base, msg, "UDP 可通（NAT 类型未知）")
	m.NATType = model.NATUnknown
	return m
}
