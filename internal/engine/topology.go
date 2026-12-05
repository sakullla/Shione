package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/nodes"
)

// ipv4Re extracts IPv4 addresses.
var ipv4Re = regexp.MustCompile(`(?:[0-9]{1,3}\.){3}[0-9]{1,3}`)

// entryIPItem queries the entry (backend-side) echo target WITHOUT the node,
// giving the backend's own network IP so operators can verify which location
// observed the entry. This is the only direct connection in the package; it
// never carries exit, service or speed-test traffic.
func entryIPItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	base := r.base(item)
	target := r.engine.target(PurposeEntryEcho)
	if target == nil {
		return fail(base, model.OwnerBackend, "no entry echo target configured")
	}
	direct, ok := r.engine.Config.Prober.(DirectProber)
	if !ok {
		return fail(base, model.OwnerBackend, "prober does not support backend-side entry queries")
	}
	res, err := direct.FetchDirect(ctx, target.URL, r.engine.Config.SingleTimeout)
	if err != nil {
		return fail(base, model.OwnerBackend, "entry echo query failed: "+err.Error())
	}
	echo := parseEchoReply(res.Body)
	if echo.IP == "" {
		return fail(base, model.OwnerBackend, fmt.Sprintf("entry echo reply %d has no IP", res.StatusCode))
	}
	text := fmt.Sprintf("EntryIP: %s Location: %s", echo.IP, orUnknown(echo.Location))
	// The IP is a textual observation; reporting HasValue=true with Value=0
	// would claim a numeric zero measurement. ASN/organization reported by the
	// echo ride in Message (ParseEchoNetwork).
	m := okText(base, text)
	m.Message = echo.Network.String()
	return m
}

// exitIPItem queries the exit echo through the node and reports the exit IP
// plus its decidable region (unknown stays unknown).
func exitIPItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	base := r.base(item)
	purpose := PurposeExitEcho
	switch item.ID {
	case ItemExitV4:
		purpose = PurposeExitV4
	case ItemExitV6:
		purpose = PurposeExitV6
	}
	target := r.engine.target(purpose)
	if target == nil {
		return fail(base, model.OwnerBackend, "no exit echo target configured")
	}
	res := r.fetch(ctx, FetchRequest{URL: target.URL, MaxBytes: 8 << 10})
	switch {
	case res.NodeErr != nil && isDeadline(res.NodeErr):
		m := fail(base, model.OwnerNode, "exit echo through node timed out: "+res.NodeErr.Error())
		m.Status = model.StatusTimeout
		return m
	case res.NodeErr != nil:
		return fail(base, model.OwnerNode, "exit echo unreachable through node: "+res.NodeErr.Error())
	case res.Err != nil && isDeadline(res.Err):
		m := fail(base, model.OwnerTarget, "exit echo request timed out: "+res.Err.Error())
		m.Status = model.StatusTimeout
		return m
	case res.Err != nil:
		return fail(base, model.OwnerTarget, "exit echo request failed: "+res.Err.Error())
	case res.StatusCode == 204:
		return unknownMeasurement(base, "exit echo deliberately hides the IP (204): exit unknown", "")
	case res.StatusCode == 429:
		return restricted(base, "exit echo replied 429 Too Many Requests", "")
	case res.StatusCode >= 400:
		return unknownMeasurement(base, fmt.Sprintf("exit echo replied %d; IP not returned", res.StatusCode), "")
	}
	echo := parseEchoReply(res.Body)
	ip, location := echo.IP, echo.Location
	if ip == "" {
		return fail(base, model.OwnerTarget, "exit echo response has no IP")
	}
	addr, _ := netip.ParseAddr(ip)
	if item.ID == ItemExitV4 && !addr.Unmap().Is4() || item.ID == ItemExitV6 && !addr.Unmap().Is6() {
		return unknownMeasurement(base, "回显地址族与检测目标不符", "")
	}
	ip = localClashIP(ip, target)
	text := fmt.Sprintf("ExitIP: %s Location: %s", ip, orUnknown(location))
	// The IP is textual; HasValue stays false so a textual result is not
	// mistaken for a numeric zero.
	m := okText(base, text)
	m.Message = echo.Network.String()
	if r.engine.Config.ExposeIPMapped && ipInList(ip, target.Match) {
		m.Status = model.StatusRestricted
		m.FailureOwner = model.OwnerTarget
		m.Message = "exit IP belongs to the echo provider address range"
	}
	return m
}

func restricted(base model.Measurement, msg, text string) model.Measurement {
	base.Status = model.StatusRestricted
	base.FailureOwner = model.OwnerTarget
	base.Message = msg
	if text != "" {
		base.Text, base.HasText = text, true
	}
	return base
}

func unsupported(base model.Measurement, msg string) model.Measurement {
	base.Status = model.StatusUnsupported
	base.FailureOwner = model.OwnerNode
	base.Message = msg
	return base
}

func unknownMeasurement(base model.Measurement, msg, text string) model.Measurement {
	base.Status = model.StatusUnknown
	base.Message = msg
	if text != "" {
		base.Text, base.HasText = text, true
	}
	return base
}

func orUnknown(location string) string {
	if strings.TrimSpace(location) == "" {
		return "未知"
	}
	return location
}

// localClashIP maps loopback echo replies to the administrator's deploy label
// (Match "label=..." form), matching local echo deployments.
func localClashIP(ip string, target *Target) string {
	if strings.HasPrefix(ip, "127.") {
		for _, part := range strings.Split(target.Match, ",") {
			part = strings.TrimSpace(part)
			if strings.HasPrefix(part, "label=") {
				return strings.TrimPrefix(part, "label=")
			}
		}
	}
	return ip
}

// ipInList reports whether ip is a plain entry of the comma separated match
// list (label= and other keyed entries are ignored).
func ipInList(ip, match string) bool {
	for _, candidate := range strings.Split(match, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" || strings.Contains(candidate, "=") {
			continue
		}
		if candidate == ip || candidate+":127.0.0.1" == ip {
			return true
		}
	}
	return false
}

// EchoNetwork is the network attribution an IP echo reply carries besides the
// address and location (ASN, organization and ISP).
type EchoNetwork struct {
	ASN          string
	Organization string
	ISP          string
}

// Empty reports whether no attribution field was found.
func (n EchoNetwork) Empty() bool { return n.ASN == "" && n.Organization == "" && n.ISP == "" }

// String renders the attribution as "asn=AS13335; org=Cloudflare, Inc.;
// isp=Cloudflare" (empty fields omitted). ParseEchoNetwork reverses it.
func (n EchoNetwork) String() string {
	var parts []string
	if n.ASN != "" {
		parts = append(parts, "asn="+n.ASN)
	}
	if n.Organization != "" {
		parts = append(parts, "org="+n.Organization)
	}
	if n.ISP != "" {
		parts = append(parts, "isp="+n.ISP)
	}
	return strings.Join(parts, "; ")
}

// ParseEchoNetwork extracts the attribution written by EchoNetwork.String
// from a measurement message (other "; " separated parts are ignored).
func ParseEchoNetwork(msg string) EchoNetwork {
	var n EchoNetwork
	for _, part := range strings.Split(msg, "; ") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch key {
		case "asn":
			n.ASN = value
		case "org":
			n.Organization = value
		case "isp":
			n.ISP = value
		}
	}
	return n
}

// echoReply is one decoded IP echo reply.
type echoReply struct {
	IP       string
	Location string
	Network  EchoNetwork
}

// asnRe matches an "AS13335" prefix (ipinfo/ip-api "as"/"org" fields).
var asnRe = regexp.MustCompile(`^(?i)AS(\d+)\b\s*(.*)$`)

// normalizeASN returns "AS<n>" and any organization text following it.
func normalizeASN(raw string) (string, string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	if m := asnRe.FindStringSubmatch(raw); m != nil {
		return "AS" + m[1], strings.TrimSpace(m[2])
	}
	if _, err := strconv.ParseUint(raw, 10, 32); err == nil && raw != "0" {
		return "AS" + raw, ""
	}
	return "", ""
}

// echoNetworkFromJSON collects ASN/organization/ISP from the common echo
// layouts: flat (ip.sb: asn, asn_organization, organization, isp), ip-api
// (as, org, isp), ipinfo (org "AS13335 Name") and nested connection/asn
// objects (ipwho.is, ipapi.is).
func echoNetworkFromJSON(obj map[string]any) EchoNetwork {
	var n EchoNetwork
	setASN := func(raw string) {
		if n.ASN != "" {
			return
		}
		asn, org := normalizeASN(raw)
		n.ASN = asn
		if org != "" && n.Organization == "" {
			n.Organization = org
		}
	}
	setASN(jsonString(obj, "asn", "as", "as_number"))
	if n.Organization == "" {
		n.Organization = jsonString(obj, "asn_organization", "as_org", "asn_org", "organization", "as_name", "asname")
	}
	if org := jsonString(obj, "org"); org != "" {
		asn, rest := normalizeASN(org)
		if asn != "" {
			setASN(org)
			org = rest
		}
		if org != "" && n.Organization == "" {
			n.Organization = org
		}
	}
	n.ISP = jsonString(obj, "isp")
	for _, key := range []string{"connection", "asn"} {
		nested, ok := obj[key].(map[string]any)
		if !ok {
			continue
		}
		setASN(jsonString(nested, "asn", "number"))
		if n.Organization == "" {
			n.Organization = jsonString(nested, "org", "organization", "name")
		}
		if n.ISP == "" {
			n.ISP = jsonString(nested, "isp")
		}
	}
	return n
}

// Echo providers return plain IPs, labeled text or a JSON ip/location pair.
func extractIPAndLocation(body string, status int) (string, string) {
	_ = status
	e := parseEchoReply(body)
	return e.IP, e.Location
}

// parseEchoReply decodes plain-IP, JSON, Cloudflare trace and "IP: x
// Location: y" echo replies, including JSON ASN/organization/ISP fields.
func parseEchoReply(body string) echoReply {
	text := strings.TrimSpace(body)
	if ip, err := netip.ParseAddr(text); err == nil {
		return echoReply{IP: ip.String()}
	}
	if strings.HasPrefix(text, "{") {
		var obj map[string]any
		dec := json.NewDecoder(strings.NewReader(text))
		dec.UseNumber()
		if err := dec.Decode(&obj); err != nil {
			return echoReply{}
		}
		field := func(k string) string { v, _ := obj[k].(string); return strings.TrimSpace(v) }
		raw := field("ip")
		if raw == "" {
			raw = field("query")
		}
		ip, err := netip.ParseAddr(raw)
		if err != nil {
			return echoReply{}
		}
		out := echoReply{IP: ip.String(), Network: echoNetworkFromJSON(obj)}
		for _, key := range []string{"location", "country_name", "country", "country_code", "region"} {
			if loc := field(key); loc != "" {
				out.Location = loc
				break
			}
		}
		return out
	}
	// Cloudflare trace uses loc for the visitor's country. colo is the edge PoP.
	var traceIP, loc string
	for _, line := range strings.Split(text, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch key {
		case "ip":
			traceIP = value
		case "loc":
			loc = value
		}
	}
	if ip, err := netip.ParseAddr(traceIP); err == nil {
		if len(loc) != 2 || loc[0] < 'A' || loc[0] > 'Z' || loc[1] < 'A' || loc[1] > 'Z' || loc == "XX" {
			loc = ""
		}
		return echoReply{IP: ip.String(), Location: loc}
	}
	if i := strings.Index(text, "IP:"); i >= 0 {
		rest := text[i+len("IP:"):]
		ip := firstToken(rest)
		if _, err := netip.ParseAddr(ip); err == nil {
			loc := ""
			if j := strings.Index(rest, "Location:"); j >= 0 {
				loc = strings.Trim(firstToken(rest[j+len("Location:"):]), `"',`)
			}
			return echoReply{IP: ip, Location: loc}
		}
	}
	return echoReply{}
}

func firstToken(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, " \t\r\n,\"'"); i >= 0 {
		s = s[:i]
	}
	return strings.Trim(s, `"',`)
}

// udpItem sends one datagram through the node to the UDP echo target and
// classifies the reply against the configured signer names.
func udpItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	base := r.base(item)
	target := r.engine.target(PurposeUDPEcho)
	if target == nil {
		return fail(base, model.OwnerBackend, "no udp echo target configured")
	}
	addr, err := site(target.URL)
	if err != nil {
		return fail(base, model.OwnerInput, err.Error())
	}
	if echoer, ok := r.engine.Config.Prober.(echoProber); ok {
		return udpItemWithEcho(ctx, r, item, echoer, target)
	}
	pc, err := r.path.DialPacket(ctx, "udp", addr)
	if err != nil {
		if isNodeError(err) {
			return fail(base, model.OwnerNode, "udp session through node failed: "+err.Error())
		}
		return unsupported(base, "udp not supported by node or adapter: "+err.Error())
	}
	defer pc.Close()
	_ = pc.SetDeadline(time.Now().Add(r.engine.Config.SingleTimeout))
	if _, err := pc.Write([]byte("TideEcho/1 UDP check\n")); err != nil {
		return restricted(base, "network blocks udp: write through node failed: "+err.Error(), "org")
	}
	buf := make([]byte, 1500)
	_, err = pc.Read(buf)
	if err != nil {
		return restricted(base, "network blocks udp: no reply from udp echo: "+err.Error(), "org")
	}
	return evaluateUDPReply(base, string(buf), target)
}

// udpItemWithEcho lets the prober supply the UDP reply (tests) while the
// evaluation stays shared with the real dialer path.
func udpItemWithEcho(ctx context.Context, r *run, item model.TestItem, echoer echoProber, target *Target) model.Measurement {
	reply, err := echoer.UDPReply(ctx, r.path, target)
	base := r.base(item)
	switch {
	case err != nil && errors.Is(err, nodes.ErrUDPUnsupported):
		return unsupported(base, "udp not supported by node or adapter: "+errText(err))
	case isNodeError(err):
		return fail(base, model.OwnerNode, "udp session through node failed: "+errText(err))
	case err != nil:
		return restricted(base, "network blocks udp: no reply from udp echo: "+errText(err), "org")
	}
	return evaluateUDPReply(base, reply, target)
}

// evaluateUDPReply decides the UDP type from the echo payload. Payload is
// the reply of a UDP echo provider whose first line carries the signer name
// or country (see UDPReply). A known signer in target.Match is success; an IP:port before
// the signer means the provider masked its address and is restricted;
// anything unrecognised is unknown.
func evaluateUDPReply(base model.Measurement, payload string, target *Target) model.Measurement {
	lines := strings.FieldsFunc(payload, func(c rune) bool { return c == '\r' || c == '\n' })
	if len(lines) == 0 {
		return unknownMeasurement(base, "empty udp reply", "")
	}
	line := lines[0]
	for _, name := range strings.Split(target.Match, ",") {
		name = strings.TrimSpace(name)
		if name == "" || strings.Contains(name, "=") {
			continue
		}
		if !strings.Contains(strings.ToLower(line), strings.ToLower(name)) {
			continue
		}
		if ipv4Re.MatchString(line) {
			return restricted(base, "udp provider masks its address (IP:port reply): "+line, name)
		}
		m := okText(base, name+" ("+line+")")
		m.HasValue = true
		return m
	}
	return unknownMeasurement(base, "udp reply does not name a configured signer: "+line, "")
}

// ipRiskItem queries the IP risk endpoint through the node for a 0-100 score.
func ipRiskItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	base := r.base(item)
	target := r.engine.target(PurposeIPRisk)
	if target == nil {
		return fail(base, model.OwnerBackend, "no ip risk target configured")
	}
	res := r.fetch(ctx, FetchRequest{URL: target.URL, MaxBytes: 1 << 16, Header: parseHeaderMap(target.HTTPHeader)})
	switch {
	case res.NodeErr != nil:
		return fail(base, model.OwnerNode, "ip risk endpoint unreachable through node: "+res.NodeErr.Error())
	case res.Err != nil:
		return fail(base, model.OwnerTarget, "ip risk request failed: "+res.Err.Error())
	case res.StatusCode == 204 || res.StatusCode == 403 || res.StatusCode == 429:
		return restricted(base, fmt.Sprintf("ip risk endpoint refused (HTTP %d)", res.StatusCode), "")
	case res.StatusCode != 200:
		return unknownMeasurement(base, fmt.Sprintf("ip risk endpoint replied HTTP %d", res.StatusCode), "")
	}
	v, ok := firstFloat(res.Body)
	if !ok || v < 0 || v > 100 {
		return unknownMeasurement(base, "ip risk response could not be parsed as 0-100", res.Body)
	}
	m := okValue(base, v)
	m.Text, m.HasText = strings.TrimSpace(res.Body), true
	m.Message = "IPRiskScore"
	return m
}

// hijackItem downloads the speedtest target through the node and directly
// (backend side), comparing a bounded prefix. Same status with different
// content is a hijack (1); identical content is 0; no backend-side reference
// or differing status is unknown.
func hijackItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	base := r.base(item)
	target := r.engine.target(PurposeSpeedtest)
	if target == nil {
		return fail(base, model.OwnerBackend, "no speedtest target configured")
	}
	viaNode := r.fetch(ctx, FetchRequest{URL: target.URL, MaxBytes: hijackPrefixBytes})
	switch {
	case viaNode.NodeErr != nil:
		return fail(base, model.OwnerNode, "speedtest target unreachable through node: "+viaNode.NodeErr.Error())
	case viaNode.Err != nil:
		return fail(base, model.OwnerTarget, "speedtest target through node failed: "+viaNode.Err.Error()+" (content was still compared where available)")
	}
	direct, ok := r.engine.Config.Prober.(DirectProber)
	if !ok {
		return unknownMeasurement(base, "backend direct download unavailable; hijack undecidable", "")
	}
	ref, err := direct.FetchDirect(ctx, target.URL, r.engine.Config.SingleTimeout)
	if err != nil {
		return unknownMeasurement(base, "backend direct download failed; hijack undecidable: "+err.Error(), "")
	}
	switch {
	case viaNode.StatusCode != ref.StatusCode:
		return unknownMeasurement(base, fmt.Sprintf("status differs (node %d, direct %d)", viaNode.StatusCode, ref.StatusCode), "")
	case ref.Length == 0:
		return unknownMeasurement(base, "backend direct response has no body", "")
	case viaNode.Hash == ref.Hash:
		m := okValue(base, 0)
		m.Text, m.HasText = "Hijacked=0", true
		return m
	default:
		m := okValue(base, 1)
		m.Text, m.HasText = "Hijacked=1", true
		return m
	}
}

// sshItem connects through the node to the SSH target and performs an SSH
// handshake: send the client identification, read the server KEXINIT and look
// for the sftp subsystem. A complete handshake means reachable (1); a readable
// server banner without KEXINIT is a non-SSH answer (0); a timeout is
// StatusTimeout.
//
// A dial failure marked with ErrNodeUnavailable is attributed to the node: the
// production NodePath wraps every DialContext failure, so a proxied target-port
// refusal is not distinguishable from a node failure there and is reported
// honestly as a node failure. An adapter that returns a connection instead
// (e.g. one that ignores the SOCKS reply) surfaces the refusal as an EOF during
// the handshake, which stays a target-side failure. Neither path claims a
// decided "0"; the decided zero is reserved for an established connection that
// answers without speaking SSH.
func sshItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	base := r.base(item)
	target := r.engine.target(PurposeSSH)
	if target == nil {
		return fail(base, model.OwnerBackend, "no ssh target configured")
	}
	addr, err := site(target.URL)
	if err != nil {
		return fail(base, model.OwnerInput, err.Error())
	}
	conn, err := r.path.DialContext(ctx, "tcp", addr)
	if err != nil {
		switch {
		case isNodeError(err):
			// The node could not carry the connection. Its own error text may
			// mention "refused"; attribution stays with the node because the
			// proxied path cannot prove where the refusal came from.
			m := fail(base, model.OwnerNode, "ssh dial through node failed: "+err.Error())
			if isDeadline(err) {
				m.Status = model.StatusTimeout
			}
			return m
		case isDeadline(err):
			m := fail(base, model.OwnerTarget, "ssh dial timed out: "+err.Error())
			m.Status = model.StatusTimeout
			return m
		default:
			// Out-of-contract path: production node paths mark every failure
			// with ErrNodeUnavailable, so an unmarked failure is recorded as a
			// target-side failure rather than claimed as a decided refusal.
			return fail(base, model.OwnerTarget, "ssh dial failed: "+err.Error())
		}
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(maxSSHWait))
	reach, err := sshHandshake(conn)
	switch {
	case err == nil && reach:
		m := okValue(base, 1)
		m.Text, m.HasText = "ssh22: reachable (sftp subsystem)", true
		return m
	case err == nil:
		m := okValue(base, 0)
		m.Text, m.HasText = "ssh22: answered but not an ssh server", true
		return m
	case isDeadline(err):
		m := fail(base, model.OwnerTarget, "ssh handshake timed out: "+err.Error())
		m.Status = model.StatusTimeout
		return m
	default:
		return fail(base, model.OwnerTarget, "ssh handshake failed: "+err.Error())
	}
}

const maxSSHWait = 60 * time.Second

func nodeEntryItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	base := r.base(item)
	host := strings.Trim(r.batch.Server, "[]")
	if ip, err := netip.ParseAddr(host); err == nil {
		return okText(base, ip.Unmap().String())
	}
	if host == "" {
		return unknownMeasurement(base, "未记录入口主机", "")
	}
	if len(r.batch.ServerIPs) > 0 {
		out := slices.Clone(r.batch.ServerIPs)
		slices.Sort(out)
		return okText(base, strings.Join(slices.Compact(out), " "))
	}
	ctx, cancel := context.WithTimeout(ctx, r.engine.Config.SingleTimeout)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addrs) == 0 {
		return unknownMeasurement(base, "入口主机解析无结果", "")
	}
	var out []string
	for _, ip := range addrs {
		out = append(out, ip.Unmap().String())
	}
	slices.Sort(out)
	return okText(base, strings.Join(slices.Compact(out), " "))
}
