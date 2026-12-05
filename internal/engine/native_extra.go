package engine

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/nodes"
)

// hijackPrefixBytes is the body prefix both sides of the hijack comparison
// read. Node-side and backend-side downloads must use the same cap, otherwise
// any response longer than the smaller cap would compare unequal prefixes and
// be reported as a hijack.
const hijackPrefixBytes = 128 << 10

// FetchDirect queries a URL from the backend's own network side. It is used
// only by the entry-IP item and the hijack reference download. It uses an
// explicit Transport with Proxy nil so the backend reference never follows
// HTTP_PROXY/HTTPS_PROXY environment variables (matching NodePath.HTTPClient).
func (p *serviceProbe) FetchDirect(ctx context.Context, url string, timeout time.Duration) (FetchResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return FetchResult{}, err
	}
	req.Header.Set("User-Agent", defaultUserAgent)
	transport := directTransport()
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: timeout}
	resp, err := client.Do(req)
	if err != nil {
		return FetchResult{}, err
	}
	defer resp.Body.Close()
	buf, err := io.ReadAll(io.LimitReader(resp.Body, hijackPrefixBytes))
	if err != nil {
		return FetchResult{}, err
	}
	finalURL := url
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	headers := make(map[string]string, len(resp.Header))
	for name, values := range resp.Header {
		headers[http.CanonicalHeaderKey(name)] = strings.Join(values, "\n")
	}
	return FetchResult{
		StatusCode: resp.StatusCode, Proto: resp.Proto, FinalURL: finalURL,
		Length: len(buf), Hash: hashBytes(buf), Body: string(buf),
		Host: hostOf(finalURL), Header: headers,
	}, nil
}

// fetchDirectRequest runs a full FetchRequest directly from the backend side
// without a proxy node. It is used solely by TestCustomProbe when an
// administrator explicitly tests a probe rule directly.
func fetchDirectRequest(ctx context.Context, req FetchRequest) (FetchResult, error) {
	if req.Timeout <= 0 {
		req.Timeout = DefaultServiceTimeout
	}
	transport := directTransport()
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: req.Timeout}
	return doFetchWithClient(ctx, client, req)
}

// directTransport returns the backend-side transport used by FetchDirect. It
// never consults proxy environment variables, so the direct reference cannot
// silently travel through an operator proxy.
func directTransport() *http.Transport {
	return &http.Transport{Proxy: nil, DisableKeepAlives: true}
}

// UDPReply sends one datagram through the node to the UDP echo target and
// returns the reply payload.
func (p *serviceProbe) UDPReply(ctx context.Context, path NodePath, target *Target) (string, error) {
	addr, err := site(target.URL)
	if err != nil {
		return "", err
	}
	pc, err := path.DialPacket(ctx, "udp", addr)
	if err != nil {
		return "", err
	}
	defer pc.Close()
	_ = pc.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := pc.Write([]byte("TideEcho/1 UDP check")); err != nil {
		return "", err
	}
	buf := make([]byte, 1500)
	if _, err := pc.Read(buf); err != nil {
		return "", err
	}
	return string(buf), nil
}

// DNSServerRegion queries a region-table DNS echo server through the node.
// The URL host (and explicit port, default 53) names the DNS server; Match
// carries the answer-address table and optionally the query name (name=...).
func (p *serviceProbe) DNSServerRegion(ctx context.Context, path NodePath, targets []*Target) (string, bool, error) {
	var firstErr error
	for _, target := range targets {
		if target == nil || !target.ValidURL() {
			continue
		}
		// Match carries the server's region->address table
		// ("region=US:1.1.1.1,region=JP:2.2.2.2").
		table := addressRegions(target.Match)
		addr, err := dnsServerAddr(target.URL)
		if err == nil {
			var name string
			name, err = dnsTableQueryName(target)
			if err == nil {
				var region string
				region, err = dnsQueryRegion(ctx, path, addr, name, 2*time.Second, table)
				if err == nil && region != "" {
					return region, true, nil
				}
			}
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return "", false, firstErr
}

// addressRegions builds a fresh address->region table from a Match string of
// "region=XX:1.2.3.4" entries (comma separated). A fresh table per call keeps
// concurrent node runs from sharing mutable state.
func addressRegions(match string) map[string]string {
	m := map[string]string{}
	for _, entry := range strings.Split(match, ",") {
		entry = strings.TrimSpace(entry)
		if !strings.HasPrefix(entry, "region=") {
			continue
		}
		region, address, ok := strings.Cut(strings.TrimPrefix(entry, "region="), ":")
		if !ok || region == "" || address == "" {
			continue
		}
		m[address] = strings.ToUpper(region)
	}
	return m
}

// dnsQueryRegion sends one A query (UDP, then TCP) and returns the region of the
// first answer address (encoded on the resolver server side), if any.
func dnsQueryRegion(parent context.Context, path NodePath, addr, name string, timeout time.Duration, table map[string]string) (string, error) {
	region, err := dnsQueryUDP(parent, path, addr, name, timeout, table)
	if err == nil {
		return region, nil
	}
	region, tcpErr := dnsQueryTCP(parent, path, addr, name, timeout, table, err)
	if tcpErr != nil && errors.Is(err, nodes.ErrUDPUnsupported) && !isNodeError(tcpErr) && !errors.Is(tcpErr, nodes.ErrUDPUnsupported) {
		// The node cannot carry UDP and the TCP fallback did not answer
		// either: the capability limit is the primary cause.
		return "", fmt.Errorf("%w; tcp fallback: %v", err, tcpErr)
	}
	return region, tcpErr
}

// dnsQueryTCP is the TCP fallback of dnsQueryRegion; udpErr is returned when
// the fallback dial fails for a reason other than the node.
func dnsQueryTCP(parent context.Context, path NodePath, addr, name string, timeout time.Duration, table map[string]string, udpErr error) (string, error) {
	err := udpErr
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	conn, dialErr := path.DialContext(ctx, "tcp", addr)
	if dialErr != nil {
		// The TCP fallback is dialed through the node as well. When that dial
		// fails because the node is unavailable, the node error is the real
		// cause: the UDP attempt may only have reported the adapter's UDP
		// capability limit (ErrUDPUnsupported), which must not mask an
		// unreachable node. Reporting the dial error keeps the DNS item
		// attributed to the node instead of the target.
		if isNodeError(dialErr) {
			return "", dialErr
		}
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	query := buildDNSQuery(name)
	if _, err := conn.Write(append([]byte{byte(len(query) >> 8), byte(len(query))}, query...)); err != nil {
		return "", err
	}
	header := make([]byte, 2)
	if _, err := io.ReadFull(conn, header); err != nil {
		return "", err
	}
	size := int(binary.BigEndian.Uint16(header))
	if size <= 0 || size > 4096 {
		return "", errors.New("invalid dns tcp packet size")
	}
	msg := make([]byte, size)
	if _, err := io.ReadFull(conn, msg); err != nil {
		return "", err
	}
	for _, ans := range parseDNSAnswers(msg) {
		if r := regionFromAddress(ans, table); r != "" {
			return r, nil
		}
	}
	return "", nil
}

// dnsQueryUDP sends one DNS A query over UDP through the node and maps the
// first answer address to a region using the target's table.
func dnsQueryUDP(parent context.Context, path NodePath, addr, name string, timeout time.Duration, table map[string]string) (string, error) {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	conn, err := path.DialPacket(ctx, "udp", addr)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	if _, err := conn.Write(buildDNSQuery(name)); err != nil {
		return "", err
	}
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		return "", err
	}
	if n < 12 {
		return "", errors.New("short dns reply")
	}
	for _, ans := range parseDNSAnswers(buf[:n]) {
		if r := regionFromAddress(ans, table); r != "" {
			return r, nil
		}
	}
	return "", nil
}

func buildDNSQuery(name string) []byte {
	msg := []byte{0, 1, 1, 0, 0, 1, 0, 0, 0, 0, 0, 0}
	for _, label := range strings.Split(name, ".") {
		msg = append(msg, byte(len(label)))
		msg = append(msg, label...)
	}
	return append(msg, 0, 0, 1, 0, 1)
}

func parseDNSAnswers(msg []byte) []string {
	if len(msg) < 12 {
		return nil
	}
	qd := int(binary.BigEndian.Uint16(msg[4:]))
	an := int(binary.BigEndian.Uint16(msg[6:]))
	off := 12
	for i := 0; i < qd; i++ {
		off = skipName(msg, off)
		if off < 0 || off+4 > len(msg) {
			return nil
		}
		off += 4
	}
	var out []string
	for i := 0; i < an && off > 0 && off+10 <= len(msg); i++ {
		off = skipName(msg, off)
		if off < 0 || off+10 > len(msg) {
			break
		}
		typ := binary.BigEndian.Uint16(msg[off:])
		rdlen := int(binary.BigEndian.Uint16(msg[off+8:]))
		rdata := off + 10
		if rdata+rdlen > len(msg) {
			break
		}
		if typ == 1 && rdlen == 4 {
			out = append(out, netip.AddrFrom4([4]byte{msg[rdata], msg[rdata+1], msg[rdata+2], msg[rdata+3]}).String())
		}
		off = rdata + rdlen
	}
	return out
}

func skipName(msg []byte, off int) int {
	for off < len(msg) {
		b := msg[off]
		if b == 0 {
			return off + 1
		}
		if b&0xC0 == 0xC0 {
			return off + 2
		}
		off += 1 + int(b&0x3F)
	}
	return -1
}

// regionFromAddress maps an answer address to a region using the target's
// configured table. Unknown answers stay unknown.
func regionFromAddress(address string, table map[string]string) string {
	return table[address]
}
