package engine

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/nodes"
)

// ipv4Re extracts IPv4 addresses.
var ipv4Re = regexp.MustCompile(`(?:[0-9]{1,3}\.){3}[0-9]{1,3}`)

// kernelItem reports the compiled-in kernel identity (a backend fact).
func kernelItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	_ = ctx
	return okText(r.base(item), KernelVersion().String())
}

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
	ip, location := extractIPAndLocation(res.Body, res.StatusCode)
	if ip == "" {
		return fail(base, model.OwnerBackend, fmt.Sprintf("entry echo reply %d has no IP", res.StatusCode))
	}
	text := fmt.Sprintf("EntryIP: %s Location: %s", ip, orUnknown(location))
	// The IP is a textual observation; reporting HasValue=true with Value=0
	// would claim a numeric zero measurement.
	return okText(base, text)
}

// exitIPItem queries the exit echo through the node and reports the exit IP
// plus its decidable region (unknown stays unknown).
func exitIPItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	base := r.base(item)
	target := r.engine.target(PurposeExitEcho)
	if target == nil {
		return fail(base, model.OwnerBackend, "no exit echo target configured")
	}
	res := r.fetch(ctx, FetchRequest{URL: target.URL, MaxBytes: 8 << 10})
	switch {
	case res.NodeErr != nil:
		return fail(base, model.OwnerNode, "exit echo unreachable through node: "+res.NodeErr.Error())
	case res.Err != nil:
		return fail(base, model.OwnerTarget, "exit echo request failed: "+res.Err.Error())
	case res.StatusCode == 204:
		return unknownMeasurement(base, "exit echo deliberately hides the IP (204): exit unknown", "")
	case res.StatusCode == 429:
		return restricted(base, "exit echo replied 429 Too Many Requests", "")
	case res.StatusCode >= 400:
		return unknownMeasurement(base, fmt.Sprintf("exit echo replied %d; IP not returned", res.StatusCode), "")
	}
	ip, location := extractIPAndLocation(res.Body, res.StatusCode)
	if ip == "" {
		return fail(base, model.OwnerTarget, "exit echo response has no IP")
	}
	ip = localClashIP(ip, target)
	text := fmt.Sprintf("ExitIP: %s Location: %s", ip, orUnknown(location))
	// The IP is textual; HasValue stays false so a textual result is not
	// mistaken for a numeric zero.
	m := okText(base, text)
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

// extractIPAndLocation parses the two echo forms used by the deployed
// services: text ("IP: 1.2.3.4 Location: US") and JSON
// ({"ip":"1.2.3.4","location":"US"}). Location is empty when unknown.
func extractIPAndLocation(body string, status int) (string, string) {
	_ = status
	text := body
	if i := strings.Index(text, "IP:"); i >= 0 {
		rest := text[i+len("IP:"):]
		ip := firstToken(rest)
		if ipv4Re.MatchString(ip) {
			loc := ""
			if j := strings.Index(rest, "Location:"); j >= 0 {
				loc = strings.Trim(firstToken(rest[j+len("Location:"):]), `"',`)
			}
			return ip, loc
		}
	}
	if strings.Contains(body, `"ip"`) {
		ip := jsonString(body, "ip")
		if ipv4Re.MatchString(ip) {
			return ip, jsonString(body, "location")
		}
	}
	return "", ""
}

func jsonString(body, key string) string {
	re := regexp.MustCompile(`"` + key + `"\s*:\s*"([^"]*)"`)
	if m := re.FindStringSubmatch(body); len(m) == 2 {
		return m[1]
	}
	return ""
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

// dnsItem decides the node's DNS region from the configured DNS echo server:
// a DNS A query is sent over UDP through the node and the answer address is
// mapped to a region by the target's "region=XX:address" table. A missing
// target/table or an unmapped answer is unknown; a failed query keeps its
// owner.
func dnsItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	base := r.base(item)
	resolver, ok := r.engine.Config.Prober.(DNSProber)
	if !ok {
		return unknownMeasurement(base, "prober cannot query DNS through the node", "")
	}
	region, found, err := resolver.DNSServerRegion(ctx, r.path, r.engine.targets(PurposeDNS))
	switch {
	case err != nil && isNodeError(err):
		return fail(base, model.OwnerNode, "dns query through the node failed: "+err.Error())
	case err != nil:
		m := fail(base, model.OwnerTarget, "dns query failed: "+err.Error())
		if isDeadline(err) {
			m.Status = model.StatusTimeout
		}
		return m
	case !found || region == "":
		return unknownMeasurement(base, "dns region undecidable: no configured DNS echo table for the returned address", "")
	}
	// The region is a textual observation; no fabricated numeric encoding is
	// emitted for a two-letter region code.
	m := okText(base, region)
	m.Message = "DNSRegion"
	return m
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
