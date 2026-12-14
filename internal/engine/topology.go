package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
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

// udpItem probes UDP through the node. When any PurposeUDPEcho target uses the
// stun:// scheme, it runs standard RFC 5780/3489 STUN NAT classification;
// otherwise it preserves the legacy TideEcho/1 UDP echo protocol.
func udpItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	base := r.base(item)
	targets := r.engine.targets(PurposeUDPEcho)
	if len(targets) == 0 {
		return fail(base, model.OwnerBackend, "no udp echo target configured")
	}
	var stunTargets []*Target
	for _, t := range targets {
		if isSTUNTarget(t) {
			stunTargets = append(stunTargets, t)
		}
	}
	if len(stunTargets) > 0 {
		return stunNATItem(ctx, r, base, stunTargets)
	}
	target := targets[0]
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

// ipRiskLookupIPv4 resolves IPv4 addresses for IPv4-preferred ip_risk dialing.
// Overridable in tests.
var ipRiskLookupIPv4 = func(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
}

// ipv4PreferredPath wraps a NodePath so HTTP clients prefer dialing an IPv4
// address through the node before falling back to the original hostname (which
// allows IPv6-only exits to keep working while avoiding IPv6-missing/blocked
// IP quality lookups on dual-stack exits). All traffic still traverses NodePath.
type ipv4PreferredPath struct {
	NodePath
	lookupIPv4 func(ctx context.Context, host string) ([]netip.Addr, error)
}

func (p *ipv4PreferredPath) HTTPClient(timeout time.Duration) *http.Client {
	client := p.NodePath.HTTPClient(timeout)
	tr, ok := client.Transport.(*http.Transport)
	if !ok || tr == nil {
		return client
	}
	cp := tr.Clone()
	baseDial := cp.DialContext
	if baseDial == nil {
		baseDial = p.NodePath.DialContext
	}
	lookup := p.lookupIPv4
	if lookup == nil {
		lookup = ipRiskLookupIPv4
	}
	cp.DialContext = func(dialCtx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err == nil && host != "" {
			if _, ipErr := netip.ParseAddr(strings.Trim(host, "[]")); ipErr != nil {
				rCtx, cancel := context.WithTimeout(dialCtx, 2*time.Second)
				ips, lErr := lookup(rCtx, host)
				cancel()
				if lErr == nil {
					for _, ip := range ips {
						v4 := ip.Unmap()
						if !v4.Is4() || IsFakeIP(v4, nil) {
							continue
						}
						conn, dErr := baseDial(dialCtx, "tcp4", net.JoinHostPort(v4.String(), port))
						if dErr == nil {
							return conn, nil
						}
						if dialCtx.Err() != nil {
							return nil, dErr
						}
						break
					}
				}
			}
		}
		return baseDial(dialCtx, network, address)
	}
	clientCopy := *client
	clientCopy.Transport = cp
	return &clientCopy
}

func (r *run) fetchWithPath(ctx context.Context, path NodePath, req FetchRequest) FetchResult {
	prober := r.engine.Config.Prober
	if req.Method == "" {
		req.Method = http.MethodGet
	}
	if req.Timeout <= 0 {
		req.Timeout = r.engine.Config.SingleTimeout
	}
	if req.MaxBytes <= 0 {
		req.MaxBytes = 1 << 20
	}
	if _, err := parseHTTPURL(req.URL); err != nil {
		return FetchResult{Err: err, Invalid: true}
	}
	ctx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()
	start := r.engine.Config.Clock.Now()
	result, err := prober.Fetch(ctx, path, req)
	result.Duration = r.engine.Config.Clock.Now().Sub(start)
	if result.Host == "" {
		result.Host = hostOf(req.URL)
	}
	if result.FinalURL == "" {
		result.FinalURL = req.URL
	}
	if err != nil && result.Err == nil {
		result.Err = err
	}
	return result
}

func isIPAPIHost(rawURL string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(rawURL)), "ipapi.is")
}

// ipRiskItem queries configured IP risk/quality endpoints sequentially through
// the node until one yields structured JSON IPQuality data or a 0-100 score.
// Native prober dials prefer IPv4 (with automatic fallback to hostname dialing)
// so dual-stack nodes report IPv4 IP quality reliably.
func ipRiskItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	base := r.base(item)
	targets := r.engine.targets(PurposeIPRisk)
	if len(targets) == 0 {
		return fail(base, model.OwnerBackend, "no ip risk target configured")
	}

	probePath := r.path
	if _, isNative := r.engine.Config.Prober.(*serviceProbe); isNative && r.path != nil {
		probePath = &ipv4PreferredPath{NodePath: r.path}
	}

	var lastOutcome *model.Measurement
	for idx, target := range targets {
		if ctx.Err() != nil {
			if lastOutcome != nil {
				return *lastOutcome
			}
			m := fail(base, model.OwnerTarget, "ip risk request timed out: "+ctx.Err().Error())
			m.Status = model.StatusTimeout
			return m
		}
		targetCtx, cancel := context.WithTimeout(ctx, r.engine.Config.SingleTimeout)
		req := FetchRequest{
			URL:      target.URL,
			MaxBytes: 1 << 16,
			Header:   parseHeaderMap(target.HTTPHeader),
			Timeout:  r.engine.Config.SingleTimeout,
		}
		res := r.fetchWithPath(targetCtx, probePath, req)
		if ipRiskConnectionClosed(res) && targetCtx.Err() == nil {
			res = r.fetchWithPath(targetCtx, probePath, req)
		}
		cancel()

		m, ok := evaluateIPRiskResponse(base, target.URL, res)
		if ok {
			return m
		}
		// Keep the last failure; if multiple targets are configured, fall back
		// to the next target whenever this source failed, was refused, or
		// returned no usable IP quality fields (e.g. api.ipapi.is free tier).
		outcome := m
		lastOutcome = &outcome
		if idx+1 < len(targets) {
			continue
		}
	}
	if lastOutcome != nil {
		return *lastOutcome
	}
	return unknownMeasurement(base, "ip risk endpoints returned no usable data", "")
}

func evaluateIPRiskResponse(base model.Measurement, targetURL string, res FetchResult) (model.Measurement, bool) {
	if ipRiskConnectionClosed(res) {
		return unknownMeasurement(base, "ip risk connection closed before HTTP response: "+res.Err.Error(), ""), false
	}
	switch {
	case res.NodeErr != nil:
		return fail(base, model.OwnerNode, "ip risk endpoint unreachable through node: "+res.NodeErr.Error()), false
	case res.Err != nil:
		return fail(base, model.OwnerTarget, "ip risk request failed: "+res.Err.Error()), false
	case res.StatusCode == 204 || res.StatusCode == 403 || res.StatusCode == 429:
		return restricted(base, fmt.Sprintf("ip risk endpoint refused (HTTP %d)", res.StatusCode), ""), false
	case res.StatusCode != 200:
		return unknownMeasurement(base, fmt.Sprintf("ip risk endpoint replied HTTP %d", res.StatusCode), ""), false
	}
	if q, ok, isJSON := parseIPQualityJSON(res.Body); ok {
		var m model.Measurement
		if q.Score != nil {
			m = okValue(base, *q.Score)
		} else {
			m = okText(base, formatIPQualityText(q))
		}
		m.IPQuality = q
		if txt := formatIPQualityText(q); txt != "" {
			m.Text, m.HasText = txt, true
		}
		m.Message = "IPRiskScore"
		return m, true
	} else if isJSON {
		if isIPAPIHost(targetURL) {
			return unknownMeasurement(base, "api.ipapi.is JSON response contains no IP quality/risk fields (free tier or quota-limited); configure a fallback ip_risk target such as https://my.ippure.com/v1/info", strings.TrimSpace(res.Body)), false
		}
		return unknownMeasurement(base, "ip risk JSON response contains no recognized IP quality fields", strings.TrimSpace(res.Body)), false
	}
	v, ok := firstFloat(res.Body)
	if !ok || v < 0 || v > 100 {
		return unknownMeasurement(base, "ip risk response could not be parsed as 0-100", res.Body), false
	}
	m := okValue(base, v)
	m.Text, m.HasText = strings.TrimSpace(res.Body), true
	m.Message = "IPRiskScore"
	return m, true
}

func ipRiskConnectionClosed(res FetchResult) bool {
	if res.Err == nil || res.StatusCode != 0 || res.NodeErr != nil || res.Invalid {
		return false
	}
	if errors.Is(res.Err, io.EOF) || errors.Is(res.Err, io.ErrUnexpectedEOF) {
		return true
	}
	// AnyTLS reports a remote stream close as a plain error, wrapped by net/http.
	for err := res.Err; err != nil; err = errors.Unwrap(err) {
		if err.Error() == "remote: closed" {
			return true
		}
	}
	return false
}

func parseIPQualityJSON(body string) (*model.IPQuality, bool, bool) {
	trimmed := strings.TrimSpace(body)
	if !strings.HasPrefix(trimmed, "{") {
		return nil, false, false
	}
	var obj map[string]any
	dec := json.NewDecoder(strings.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return nil, false, false
	}

	// Reject explicit error envelopes (e.g. ip-api.com {"status":"fail",...}).
	if strings.EqualFold(jsonString(obj, "status"), "fail") {
		return nil, false, true
	}

	// Unwrap common single-level envelopes (e.g. {"data":{...}} or {"result":{...}})
	// while keeping top-level fields searchable too.
	sources := []map[string]any{obj}
	for _, key := range []string{"data", "result", "ip_info", "ipinfo"} {
		if sub, ok := obj[key].(map[string]any); ok {
			sources = append(sources, sub)
		}
	}

	q := &model.IPQuality{}
	var hintedRiskLevel string

	// 1. Score parsing (0-100 direct scores, then ratio abuser_score fields).
	for _, src := range sources {
		if q.Score == nil {
			if score, ok := jsonScore0To100(src, "score", "risk_score", "riskScore", "fraud_score", "fraudScore", "abuse_score", "abuseScore", "ip_score", "ipScore"); ok {
				q.Score = &score
			} else if score, ok := jsonNumericScore0To100(src, "risk"); ok {
				q.Score = &score
			}
		}
		if q.Score == nil {
			for _, nestedKey := range []string{"company", "asn", "abuse", "risk", "security"} {
				sub, ok := src[nestedKey].(map[string]any)
				if !ok {
					continue
				}
				if score, level, ok := parseAbuserScore(sub["abuser_score"]); ok {
					q.Score = &score
					if hintedRiskLevel == "" && level != "" {
						hintedRiskLevel = level
					}
					break
				}
				if score, ok := jsonScore0To100(sub, "score", "risk_score", "riskScore", "fraud_score", "fraudScore", "abuse_score", "abuseScore"); ok {
					q.Score = &score
					break
				}
			}
		}
		if q.Score == nil {
			if score, level, ok := parseAbuserScore(src["abuser_score"]); ok {
				q.Score = &score
				if hintedRiskLevel == "" && level != "" {
					hintedRiskLevel = level
				}
			}
		}
	}

	// 2. Explicit risk level.
	for _, src := range sources {
		if q.RiskLevel == "" {
			if raw := jsonString(src, "risk_level", "riskLevel", "threat_level", "threatLevel"); raw != "" {
				q.RiskLevel = normalizeRiskLevel(raw)
			}
		}
		if q.RiskLevel == "" {
			if raw, ok := src["risk"].(string); ok {
				q.RiskLevel = normalizeRiskLevel(raw)
			}
		}
		if q.RiskLevel == "" {
			for _, nestedKey := range []string{"abuse", "risk", "security"} {
				if sub, ok := src[nestedKey].(map[string]any); ok {
					if raw := jsonString(sub, "level", "risk_level", "risk"); raw != "" {
						if lvl := normalizeRiskLevel(raw); lvl != "" {
							q.RiskLevel = lvl
							break
						}
					}
				}
			}
		}
	}
	if q.RiskLevel == "" && hintedRiskLevel != "" {
		q.RiskLevel = hintedRiskLevel
	}
	if q.RiskLevel == "" && q.Score != nil {
		q.RiskLevel = riskLevelFromScore(*q.Score)
	}

	// 3. Explicit boolean flags (leave nil when absent; never guess).
	var isDatacenter, isMobile, isResidential *bool
	for _, src := range sources {
		if q.Proxy == nil {
			q.Proxy = jsonBoolPtr(src, "is_proxy", "proxy", "isProxy")
		}
		if q.VPN == nil {
			q.VPN = jsonBoolPtr(src, "is_vpn", "vpn", "isVPN")
		}
		if q.Tor == nil {
			q.Tor = jsonBoolPtr(src, "is_tor", "tor", "isTor")
		}
		if q.Native == nil {
			q.Native = jsonBoolPtr(src, "native", "is_native", "isNative", "is_native_ip")
			if q.Native == nil {
				if b := jsonBoolPtr(src, "is_broadcast", "broadcast", "isBroadcast"); b != nil {
					v := !*b
					q.Native = &v
				}
			}
		}
		if isDatacenter == nil {
			isDatacenter = jsonBoolPtr(src, "is_datacenter", "datacenter", "is_hosting", "hosting", "isDatacenter")
		}
		if isMobile == nil {
			isMobile = jsonBoolPtr(src, "is_mobile", "mobile", "isMobile")
		}
		if isResidential == nil {
			isResidential = jsonBoolPtr(src, "is_residential", "residential", "isResidential")
		}
		for _, nestedKey := range []string{"security", "privacy", "traits"} {
			sub, ok := src[nestedKey].(map[string]any)
			if !ok {
				continue
			}
			if q.Proxy == nil {
				q.Proxy = jsonBoolPtr(sub, "proxy", "is_proxy", "is_anonymous_proxy")
			}
			if q.VPN == nil {
				q.VPN = jsonBoolPtr(sub, "vpn", "is_vpn")
			}
			if q.Tor == nil {
				q.Tor = jsonBoolPtr(sub, "tor", "is_tor", "is_tor_exit_node")
			}
			if isDatacenter == nil {
				isDatacenter = jsonBoolPtr(sub, "hosting", "is_hosting", "datacenter", "is_datacenter")
			}
			if isResidential == nil {
				isResidential = jsonBoolPtr(sub, "is_residential", "residential", "isResidential")
			}
		}
	}

	// 4. ISP / IP usage type.
	for _, src := range sources {
		if q.IPType == "" {
			if raw := jsonString(src, "ip_type", "ipType", "isp_type", "ispType", "usage_type", "usageType", "network_type", "connection_type"); raw != "" {
				q.IPType = normalizeIPType(raw)
			}
		}
	}
	if q.IPType == "" && isDatacenter != nil && *isDatacenter {
		q.IPType = "hosting"
	}
	if q.IPType == "" && isMobile != nil && *isMobile {
		q.IPType = "mobile"
	}
	if q.IPType == "" && isResidential != nil && *isResidential {
		q.IPType = "residential"
	}
	if q.IPType == "" {
		for _, src := range sources {
			for _, nestedKey := range []string{"company", "asn", "connection", "network"} {
				if sub, ok := src[nestedKey].(map[string]any); ok {
					if raw := jsonString(sub, "type", "usage_type", "ip_type"); raw != "" {
						if t := normalizeIPType(raw); t != "" {
							q.IPType = t
							break
						}
					}
				}
			}
			if q.IPType != "" {
				break
			}
			if raw := jsonString(src, "type"); raw != "" {
				if t := normalizeIPType(raw); t != "" {
					q.IPType = t
					break
				}
			}
		}
	}
	if q.IPType == "" && isResidential != nil && !*isResidential {
		q.IPType = "hosting"
	}
	if q.IPType == "" && isDatacenter != nil && !*isDatacenter && isMobile != nil && !*isMobile {
		q.IPType = "residential"
	}

	// 5. Optional tags.
	tagSet := map[string]bool{}
	addTag := func(tag string) {
		tag = strings.TrimSpace(tag)
		if tag == "" || tagSet[tag] {
			return
		}
		tagSet[tag] = true
		q.Tags = append(q.Tags, tag)
	}
	for _, src := range sources {
		if rawTags, ok := src["tags"].([]any); ok {
			for _, item := range rawTags {
				if s, ok := item.(string); ok {
					addTag(s)
				}
			}
		}
		for _, flag := range [][2]string{
			{"is_abuser", "abuser"},
			{"is_crawler", "crawler"},
			{"is_satellite", "satellite"},
			{"is_relay", "relay"},
		} {
			if b := jsonBoolPtr(src, flag[0]); b != nil && *b {
				addTag(flag[1])
			}
		}
	}

	hasStructured := q.Score != nil || q.RiskLevel != "" || q.IPType != "" ||
		q.Native != nil || q.Proxy != nil || q.VPN != nil || q.Tor != nil || len(q.Tags) > 0
	if hasStructured {
		return q, true, true
	}
	return nil, false, true
}

func jsonScore0To100(obj map[string]any, keys ...string) (float64, bool) {
	for _, k := range keys {
		v, ok := obj[k]
		if !ok || v == nil {
			continue
		}
		f, parsed := parseJSONFloat(v)
		if !parsed || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 || f > 100 {
			continue
		}
		if f > 0 && f < 1 {
			f = math.Round(f*10000) / 100
		}
		return f, true
	}
	return 0, false
}

func jsonNumericScore0To100(obj map[string]any, key string) (float64, bool) {
	v, ok := obj[key]
	if !ok || v == nil {
		return 0, false
	}
	switch v.(type) {
	case json.Number, float64, int, int64:
		return jsonScore0To100(obj, key)
	default:
		return 0, false
	}
}

func parseAbuserScore(raw any) (float64, string, bool) {
	if raw == nil {
		return 0, "", false
	}
	switch v := raw.(type) {
	case json.Number:
		f, err := v.Float64()
		if err != nil || f < 0 || f > 100 {
			return 0, "", false
		}
		if f <= 1 {
			f = math.Round(f*10000) / 100
		}
		return f, "", true
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 100 {
			return 0, "", false
		}
		if v <= 1 {
			v = math.Round(v*10000) / 100
		}
		return v, "", true
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return 0, "", false
		}
		f, ok := firstFloat(s)
		if !ok || f < 0 || f > 100 {
			return 0, "", false
		}
		if f <= 1 {
			f = math.Round(f*10000) / 100
		}
		var lvl string
		if open := strings.IndexByte(s, '('); open >= 0 {
			if close := strings.IndexByte(s[open+1:], ')'); close > 0 {
				lvl = normalizeRiskLevel(s[open+1 : open+1+close])
			}
		}
		return f, lvl, true
	default:
		return 0, "", false
	}
}

func parseJSONFloat(raw any) (float64, bool) {
	switch v := raw.(type) {
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	case float64:
		return v, true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func jsonBoolPtr(obj map[string]any, keys ...string) *bool {
	for _, k := range keys {
		raw, ok := obj[k]
		if !ok || raw == nil {
			continue
		}
		if b, ok := raw.(bool); ok {
			v := b
			return &v
		}
	}
	return nil
}

func normalizeRiskLevel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "very low", "low", "clean", "minimal", "none", "safe":
		return "low"
	case "medium", "moderate", "elevated", "warn", "warning", "suspicious":
		return "medium"
	case "high", "very high", "critical", "severe", "extreme", "malicious", "bad":
		return "high"
	default:
		return ""
	}
}

func riskLevelFromScore(score float64) string {
	switch {
	case score <= 15:
		return "low"
	case score <= 50:
		return "medium"
	default:
		return "high"
	}
}

func normalizeIPType(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	switch {
	case strings.Contains(s, "resid") || s == "isp" || strings.Contains(s, "fixed line") || strings.Contains(s, "home") || strings.Contains(s, "broadband") || strings.Contains(s, "consumer"):
		return "residential"
	case strings.Contains(s, "host") || strings.Contains(s, "datacenter") || strings.Contains(s, "data center") || strings.Contains(s, "cloud") || strings.Contains(s, "vps") || strings.Contains(s, "transit") || strings.Contains(s, "cdn") || strings.Contains(s, "server"):
		return "hosting"
	case strings.Contains(s, "mobile") || strings.Contains(s, "cellular") || strings.Contains(s, "wireless") || strings.Contains(s, "carrier"):
		return "mobile"
	case strings.Contains(s, "edu") || strings.Contains(s, "univ") || strings.Contains(s, "academic") || strings.Contains(s, "school"):
		return "education"
	case strings.Contains(s, "gov") || strings.Contains(s, "military"):
		return "government"
	case strings.Contains(s, "bus") || strings.Contains(s, "comm") || strings.Contains(s, "corp") || strings.Contains(s, "enterprise") || strings.Contains(s, "company") || strings.Contains(s, "org"):
		return "business"
	default:
		return ""
	}
}

func formatIPQualityText(q *model.IPQuality) string {
	if q == nil {
		return ""
	}
	var parts []string
	if q.Score != nil {
		parts = append(parts, strconv.FormatFloat(*q.Score, 'f', -1, 64))
	}
	if q.IPType != "" {
		parts = append(parts, q.IPType)
	}
	if q.Proxy != nil && *q.Proxy {
		parts = append(parts, "proxy")
	}
	if q.VPN != nil && *q.VPN {
		parts = append(parts, "vpn")
	}
	if q.Tor != nil && *q.Tor {
		parts = append(parts, "tor")
	}
	if len(parts) == 0 && q.Native != nil {
		if *q.Native {
			parts = append(parts, "native")
		} else {
			parts = append(parts, "broadcast")
		}
	}
	if len(parts) == 0 && q.RiskLevel != "" {
		parts = append(parts, q.RiskLevel)
	}
	if len(parts) == 0 && q.Proxy != nil && !*q.Proxy {
		parts = append(parts, "clean")
	}
	return strings.Join(parts, " · ")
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
		unmapped := ip.Unmap()
		if IsFakeIP(unmapped, nil) {
			return fail(base, model.OwnerInput, model.SubscriptionDNSFailure(model.ResolveCauseFakeIP))
		}
		return okText(base, unmapped.String())
	}
	if host == "" {
		return unknownMeasurement(base, "未记录入口主机", "")
	}
	if len(r.batch.ServerIPs) > 0 {
		var out []string
		fakeCount := 0
		for _, raw := range r.batch.ServerIPs {
			if ip, err := netip.ParseAddr(strings.Trim(strings.TrimSpace(raw), "[]")); err == nil {
				unmapped := ip.Unmap()
				if IsFakeIP(unmapped, nil) {
					fakeCount++
					continue
				}
				out = append(out, unmapped.String())
				continue
			}
			out = append(out, raw)
		}
		if len(out) == 0 && fakeCount > 0 {
			return fail(base, model.OwnerInput, model.SubscriptionDNSFailure(model.ResolveCauseFakeIP))
		}
		slices.Sort(out)
		return okText(base, strings.Join(slices.Compact(out), " "))
	}
	ctx, cancel := context.WithTimeout(ctx, r.engine.Config.SingleTimeout)
	defer cancel()
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addrs) == 0 {
		return unknownMeasurement(base, "入口主机解析无结果", "")
	}
	real, filtered := FilterFakeIPs(addrs, nil)
	if len(real) == 0 && filtered > 0 {
		return fail(base, model.OwnerInput, model.SubscriptionDNSFailure(model.ResolveCauseFakeIP))
	}
	var out []string
	for _, ip := range real {
		out = append(out, ip.String())
	}
	slices.Sort(out)
	return okText(base, strings.Join(slices.Compact(out), " "))
}
