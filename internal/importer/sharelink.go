package importer

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"
)

// UnsupportedError means the link scheme is valid but TideEcho has no native
// converter for it. Callers report protocol_unsupported and keep other nodes.
type UnsupportedError struct {
	Scheme string
}

func (e *UnsupportedError) Error() string {
	return "unsupported share link protocol: " + e.Scheme
}

func unsupported(scheme string) error { return &UnsupportedError{Scheme: scheme} }

// ErrUnsupportedLink is kept for errors.Is checks.
var ErrUnsupportedLink = errors.New("unsupported share link")

func (e *UnsupportedError) Is(target error) bool { return target == ErrUnsupportedLink }

type linkParts struct {
	scheme string
	name   string
	server string
	port   int
	user   *url.Userinfo
	query  url.Values
}

func parseShareLink(raw string) (map[string]any, error) {
	line := strings.TrimSpace(raw)
	if line == "" {
		return nil, errors.New("empty share link")
	}
	idx := strings.Index(line, "://")
	if idx <= 0 {
		return nil, errors.New("not a share link")
	}
	scheme := strings.ToLower(line[:idx])
	switch scheme {
	case "vmess":
		return parseVMessLink(line)
	case "vless", "trojan", "hysteria", "hysteria2", "hy2", "tuic", "anytls", "http", "https":
		parts, err := parseLinkParts(line, scheme)
		if err != nil {
			return nil, err
		}
		switch scheme {
		case "http", "https":
			node := map[string]any{"type": "http", "name": parts.name, "server": parts.server, "port": parts.port}
			if parts.user != nil {
				node["username"] = parts.user.Username()
				if password, set := parts.user.Password(); set {
					node["password"] = password
				}
			}
			if scheme == "https" {
				node["tls"] = true
				if sni := parts.query.Get("sni"); sni != "" {
					node["sni"] = sni
				}
			}
			return node, nil
		case "vless":
			return buildVless(parts)
		case "trojan":
			return buildTrojan(parts)
		case "hysteria":
			return buildHysteria(parts)
		case "hysteria2", "hy2":
			return buildHysteria2(parts)
		case "tuic":
			return buildTUIC(parts)
		case "anytls":
			return buildAnyTLS(parts)
		}
	case "ss":
		return parseSSLink(line)
	case "ssr":
		return parseSSRLink(line)
	case "socks5", "socks":
		return parseSocks5Link(line, scheme)
	default:
		return nil, unsupported(scheme)
	}
	return nil, unsupported(scheme)
}

func parseLinkParts(raw, scheme string) (linkParts, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return linkParts{}, fmt.Errorf("parse %s link: %w", scheme, err)
	}
	if u.Hostname() == "" {
		return linkParts{}, fmt.Errorf("%s link has no server", scheme)
	}
	if (scheme == "http" || scheme == "https") && u.Path != "" && u.Path != "/" {
		return linkParts{}, errors.New("HTTP proxy link contains a resource path; import a subscription URL instead")
	}
	server := u.Hostname()
	rawPort := u.Port()
	if rawPort == "" && !strings.HasSuffix(u.Host, ":") {
		switch scheme {
		case "http":
			rawPort = "80"
		case "https":
			rawPort = "443"
		}
	}
	port, err := strconv.Atoi(rawPort)
	if err != nil || port <= 0 || port > 65535 {
		return linkParts{}, fmt.Errorf("%s link has invalid port %q", scheme, u.Port())
	}
	name := u.Fragment
	if name == "" {
		name = scheme + "-" + net.JoinHostPort(server, strconv.Itoa(port))
	}
	return linkParts{scheme: scheme, name: name, server: server, port: port, user: u.User, query: u.Query()}, nil
}

func parseVMessLink(raw string) (map[string]any, error) {
	payload := strings.TrimSpace(stripScheme(raw))
	if i := strings.IndexByte(payload, '#'); i >= 0 {
		payload = payload[:i]
	}
	decoded, err := decodeBase64(payload)
	if err != nil {
		return nil, fmt.Errorf("decode vmess payload: %w", err)
	}
	var obj map[string]any
	if err := json.Unmarshal(decoded, &obj); err != nil {
		return nil, fmt.Errorf("parse vmess json: %w", err)
	}
	server := mapString(obj, "add")
	port := mapInt(obj, "port")
	if server == "" || port <= 0 {
		return nil, errors.New("vmess link missing server or port")
	}
	name := mapString(obj, "ps")
	if name == "" {
		name = "vmess-" + net.JoinHostPort(server, strconv.Itoa(port))
	}
	uuid := mapString(obj, "id")
	if uuid == "" {
		return nil, errors.New("vmess link missing uuid")
	}
	m := map[string]any{
		"name":    name,
		"type":    "vmess",
		"server":  server,
		"port":    port,
		"uuid":    uuid,
		"alterId": mapInt(obj, "aid"),
		"cipher":  defaultString(mapString(obj, "scy"), "auto"),
		"udp":     true,
	}
	network := strings.ToLower(defaultString(mapString(obj, "net"), "tcp"))
	if network != "" && network != "tcp" {
		m["network"] = network
	}
	tlsMode := strings.ToLower(mapString(obj, "tls"))
	if tlsMode == "tls" || tlsMode == "reality" || tlsMode == "true" {
		m["tls"] = true
	}
	if mapBool(obj, "allowInsecure") || mapBool(obj, "skip-cert-verify") || mapBool(obj, "allowinsecure") {
		m["skip-cert-verify"] = true
	}
	sni := mapString(obj, "sni")
	if sni == "" {
		sni = mapString(obj, "host")
	}
	if sni != "" {
		m["servername"] = sni
	}
	if fp := mapString(obj, "fp"); fp != "" {
		m["client-fingerprint"] = fp
	}
	if alpn := mapString(obj, "alpn"); alpn != "" {
		m["alpn"] = splitList(alpn)
	}
	if pe := mapString(obj, "packetEncoding"); pe != "" {
		m["packet-encoding"] = pe
	}
	if mapBool(obj, "globalPadding") {
		m["global-padding"] = true
	}
	if mapBool(obj, "authenticatedLength") {
		m["authenticated-length"] = true
	}
	host := mapString(obj, "host")
	path := mapString(obj, "path")
	headerType := strings.ToLower(defaultString(mapString(obj, "type"), "none"))
	switch network {
	case "ws":
		opts := map[string]any{"path": defaultString(path, "/")}
		if host != "" {
			opts["headers"] = map[string]any{"Host": host}
		}
		if ed := mapInt(obj, "ed"); ed > 0 {
			opts["max-early-data"] = ed
		}
		m["ws-opts"] = opts
	case "grpc":
		if path != "" {
			m["grpc-opts"] = map[string]any{"grpc-service-name": path}
		}
	case "h2", "http":
		opts := map[string]any{"path": defaultString(path, "/")}
		if host != "" {
			opts["host"] = splitList(host)
		}
		if network == "h2" {
			m["h2-opts"] = opts
		} else {
			m["http-opts"] = map[string]any{"path": []any{defaultString(path, "/")}, "headers": map[string]any{"Host": []any{host}}}
		}
	case "xhttp":
		m["network"] = "xhttp"
		opts := map[string]any{}
		if path != "" {
			opts["path"] = path
		}
		if host != "" {
			opts["host"] = host
		}
		if mode := mapString(obj, "mode"); mode != "" {
			opts["mode"] = mode
		}
		if len(opts) > 0 {
			m["xhttp-opts"] = opts
		}
	}
	if network == "tcp" && headerType == "http" {
		m["network"] = "http"
		m["http-opts"] = map[string]any{"path": []any{defaultString(path, "/")}, "headers": map[string]any{"Host": []any{host}}}
	}
	return m, nil
}

func buildVless(p linkParts) (map[string]any, error) {
	uuid := ""
	if p.user != nil {
		uuid = p.user.Username()
	}
	if uuid == "" {
		return nil, errors.New("vless link missing uuid")
	}
	m := map[string]any{
		"name":       p.name,
		"type":       "vless",
		"server":     p.server,
		"port":       p.port,
		"uuid":       uuid,
		"udp":        true,
		"encryption": defaultString(p.query.Get("encryption"), "none"),
	}
	if flow := p.query.Get("flow"); flow != "" {
		m["flow"] = flow
	}
	applyCommonTLS(m, p.query, "servername")
	applyCommonTransport(m, p.query)
	return m, nil
}

func buildTrojan(p linkParts) (map[string]any, error) {
	password := ""
	if p.user != nil {
		password = p.user.Username()
	}
	if password == "" {
		password = p.query.Get("password")
	}
	if password == "" {
		return nil, errors.New("trojan link missing password")
	}
	m := map[string]any{
		"name":     p.name,
		"type":     "trojan",
		"server":   p.server,
		"port":     p.port,
		"password": password,
		"udp":      true,
	}
	applyCommonTLS(m, p.query, "sni")
	applyCommonTransport(m, p.query)
	return m, nil
}

func buildHysteria2(p linkParts) (map[string]any, error) {
	password := ""
	if p.user != nil {
		password = p.user.Username()
	}
	if password == "" {
		password = p.query.Get("password")
	}
	if password == "" {
		return nil, errors.New("hysteria2 link missing password")
	}
	m := map[string]any{
		"name":     p.name,
		"type":     "hysteria2",
		"server":   p.server,
		"port":     p.port,
		"password": password,
		"udp":      true,
	}
	if sni := firstNonEmpty(p.query.Get("sni"), p.query.Get("peer")); sni != "" {
		m["sni"] = sni
	}
	if obfs := p.query.Get("obfs"); obfs != "" {
		m["obfs"] = obfs
	}
	if obfsPass := p.query.Get("obfs-password"); obfsPass != "" {
		m["obfs-password"] = obfsPass
	}
	if up := p.query.Get("up"); up != "" {
		m["up"] = up
	}
	if down := p.query.Get("down"); down != "" {
		m["down"] = down
	}
	if alpn := p.query.Get("alpn"); alpn != "" {
		m["alpn"] = splitList(alpn)
	}
	if insecure(p.query) {
		m["skip-cert-verify"] = true
	}
	if fp := firstNonEmpty(p.query.Get("fingerprint"), p.query.Get("pinSHA256")); fp != "" {
		m["fingerprint"] = fp
	}
	return m, nil
}

func buildHysteria(p linkParts) (map[string]any, error) {
	auth := ""
	if p.user != nil {
		auth = p.user.Username()
	}
	auth = firstNonEmpty(auth, p.query.Get("auth"), p.query.Get("auth-str"))
	m := map[string]any{
		"name":   p.name,
		"type":   "hysteria",
		"server": p.server,
		"port":   p.port,
		"up":     defaultString(speedValue(p.query.Get("upmbps")), "10 Mbps"),
		"down":   defaultString(speedValue(p.query.Get("downmbps")), "50 Mbps"),
		"udp":    true,
	}
	if auth != "" {
		m["auth-str"] = auth
	}
	if sni := firstNonEmpty(p.query.Get("peer"), p.query.Get("sni")); sni != "" {
		m["sni"] = sni
	}
	if obfs := p.query.Get("obfs"); obfs != "" {
		m["obfs"] = obfs
	}
	if protocol := p.query.Get("protocol"); protocol != "" {
		m["protocol"] = protocol
	}
	if alpn := p.query.Get("alpn"); alpn != "" {
		m["alpn"] = splitList(alpn)
	}
	if insecure(p.query) {
		m["skip-cert-verify"] = true
	}
	return m, nil
}

func buildTUIC(p linkParts) (map[string]any, error) {
	uuid, password := "", ""
	if p.user != nil {
		uuid = p.user.Username()
		password, _ = p.user.Password()
	}
	if uuid == "" {
		uuid = p.query.Get("uuid")
	}
	if password == "" {
		password = p.query.Get("password")
	}
	token := p.query.Get("token")
	if uuid == "" && token == "" {
		return nil, errors.New("tuic link missing uuid or token")
	}
	m := map[string]any{
		"name":   p.name,
		"type":   "tuic",
		"server": p.server,
		"port":   p.port,
		"udp":    true,
	}
	if token != "" {
		m["token"] = token
	}
	if uuid != "" {
		m["uuid"] = uuid
	}
	if password != "" {
		m["password"] = password
	}
	if sni := firstNonEmpty(p.query.Get("sni"), p.query.Get("peer")); sni != "" {
		m["sni"] = sni
	}
	if alpn := p.query.Get("alpn"); alpn != "" {
		m["alpn"] = splitList(alpn)
	}
	if mode := p.query.Get("udp-relay-mode"); mode != "" {
		m["udp-relay-mode"] = mode
	}
	if cc := p.query.Get("congestion-controller"); cc != "" {
		m["congestion-controller"] = cc
	}
	if insecure(p.query) {
		m["skip-cert-verify"] = true
	}
	return m, nil
}

func buildAnyTLS(p linkParts) (map[string]any, error) {
	password := ""
	if p.user != nil {
		password = p.user.Username()
	}
	password = firstNonEmpty(password, p.query.Get("password"))
	if password == "" {
		return nil, errors.New("anytls link missing password")
	}
	m := map[string]any{
		"name":     p.name,
		"type":     "anytls",
		"server":   p.server,
		"port":     p.port,
		"password": password,
		"udp":      true,
	}
	if sni := p.query.Get("sni"); sni != "" {
		m["sni"] = sni
	}
	if insecure(p.query) {
		m["skip-cert-verify"] = true
	}
	if alpn := p.query.Get("alpn"); alpn != "" {
		m["alpn"] = splitList(alpn)
	}
	if fp := p.query.Get("fp"); fp != "" {
		m["client-fingerprint"] = fp
	}
	if pin := firstNonEmpty(p.query.Get("fingerprint"), p.query.Get("pcs"), p.query.Get("tls_fingerprint")); pin != "" {
		m["fingerprint"] = pin
	}
	if metadata := p.query.Get("client_metadata"); metadata != "" {
		m["client-metadata"] = metadata
	}
	for _, key := range []string{"idle_session_check_interval", "idle_session_timeout", "min_idle_session"} {
		if raw := p.query.Get(key); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 0 {
				return nil, fmt.Errorf("anytls: invalid %s", key)
			}
			m[strings.ReplaceAll(key, "_", "-")] = n
		}
	}
	if raw := p.query.Get("udp"); raw != "" {
		if value, err := strconv.ParseBool(raw); err == nil {
			m["udp"] = value
		}
	}
	return m, nil
}

// parseSSLink handles SIP002 (ss://userinfo@host:port?plugin=...#name) and the
// legacy fully base64 encoded form.
func parseSSLink(raw string) (map[string]any, error) {
	body := stripScheme(raw)
	name := ""
	if i := strings.IndexByte(body, '#'); i >= 0 {
		name = decodePercent(body[i+1:])
		body = body[:i]
	}
	queryText := ""
	if i := strings.IndexByte(body, '?'); i >= 0 {
		queryText = body[i+1:]
		body = body[:i]
	}
	var method, password, hostport string
	if at := strings.LastIndexByte(body, '@'); at >= 0 {
		userinfo, host := body[:at], body[at+1:]
		decoded, err := decodeBase64(userinfo)
		if err == nil && strings.Contains(string(decoded), ":") {
			method, password = splitUserInfo(string(decoded))
		} else {
			plain := decodePercent(userinfo)
			method, password = splitUserInfo(plain)
		}
		hostport = host
	} else {
		decoded, err := decodeBase64(body)
		if err != nil {
			return nil, fmt.Errorf("decode ss payload: %w", err)
		}
		text := string(decoded)
		at := strings.LastIndexByte(text, '@')
		if at < 0 {
			return nil, errors.New("ss link missing server")
		}
		method, password = splitUserInfo(text[:at])
		hostport = text[at+1:]
	}
	if method == "" || password == "" {
		return nil, errors.New("ss link missing cipher or password")
	}
	// SIP002 allows a trailing slash before the query, e.g.
	// ss://userinfo@host:port/?plugin=...#name.
	hostport = strings.TrimSuffix(hostport, "/")
	if i := strings.LastIndexByte(hostport, '/'); i >= 0 {
		hostport = hostport[:i]
	}
	host, portText, err := net.SplitHostPort(hostport)
	if err != nil {
		return nil, fmt.Errorf("ss link invalid server: %w", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port <= 0 {
		return nil, errors.New("ss link invalid port")
	}
	if name == "" {
		name = "ss-" + net.JoinHostPort(host, portText)
	}
	m := map[string]any{
		"name":     name,
		"type":     "ss",
		"server":   host,
		"port":     port,
		"cipher":   method,
		"password": password,
		"udp":      true,
	}
	if queryText != "" {
		q, err := url.ParseQuery(queryText)
		if err == nil {
			if plugin := q.Get("plugin"); plugin != "" {
				applySSPlugin(m, plugin)
			}
		}
	}
	return m, nil
}

// parseSocks5Link handles socks5:// and socks:// share links in standard URI
// form (user:pass@host:port), Base64-userinfo form (base64(user:pass)@host:port),
// and full-Base64 payload form (base64(user:pass@host:port)).
func parseSocks5Link(raw, scheme string) (map[string]any, error) {
	body := strings.TrimSpace(stripScheme(raw))
	name := ""
	if i := strings.IndexByte(body, '#'); i >= 0 {
		name = decodePercent(body[i+1:])
		body = body[:i]
	}
	queryText := ""
	if i := strings.IndexByte(body, '?'); i >= 0 {
		queryText = body[i+1:]
		body = body[:i]
	}
	if body == "" {
		return nil, fmt.Errorf("%s link missing server", scheme)
	}

	var username, password, hostport string
	if at := strings.LastIndexByte(body, '@'); at >= 0 {
		userinfo, host := body[:at], body[at+1:]
		hostport = host
		if strings.Contains(userinfo, ":") {
			u, p := splitUserInfo(userinfo)
			username, password = decodePercent(u), decodePercent(p)
		} else if plain := decodePercent(userinfo); strings.Contains(plain, ":") {
			username, password = splitUserInfo(plain)
		} else if decoded, err := decodeBase64(userinfo); err == nil && isPrintableUTF8(decoded) && strings.Contains(string(decoded), ":") {
			username, password = splitUserInfo(string(decoded))
		} else {
			username = plain
		}
	} else {
		candidate := strings.TrimSuffix(body, "/")
		if _, _, err := net.SplitHostPort(candidate); err == nil {
			hostport = candidate
		} else if decoded, err := decodeBase64(candidate); err == nil && isPrintableUTF8(decoded) {
			text := strings.TrimSpace(string(decoded))
			if at := strings.LastIndexByte(text, '@'); at >= 0 {
				username, password = splitUserInfo(text[:at])
				hostport = text[at+1:]
			} else {
				hostport = text
			}
		} else {
			hostport = candidate
		}
	}

	hostport = strings.TrimSuffix(hostport, "/")
	if i := strings.IndexByte(hostport, '/'); i >= 0 {
		hostport = hostport[:i]
	}
	host, portText, err := net.SplitHostPort(hostport)
	if err != nil {
		return nil, fmt.Errorf("%s link invalid server: %w", scheme, err)
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return nil, fmt.Errorf("%s link has no server", scheme)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port <= 0 || port > 65535 {
		return nil, fmt.Errorf("%s link has invalid port %q", scheme, portText)
	}
	if name == "" {
		name = "socks5-" + net.JoinHostPort(host, strconv.Itoa(port))
	}

	m := map[string]any{
		"name":   name,
		"type":   "socks5",
		"server": host,
		"port":   port,
		"udp":    true,
	}
	if username != "" {
		m["username"] = username
	}
	if password != "" {
		m["password"] = password
	}
	if queryText != "" {
		if q, err := url.ParseQuery(queryText); err == nil {
			tlsFlag := strings.ToLower(q.Get("tls"))
			security := strings.ToLower(q.Get("security"))
			if tlsFlag == "1" || tlsFlag == "true" || security == "tls" {
				m["tls"] = true
			}
			if insecure(q) || strings.EqualFold(q.Get("skip-cert-verify"), "true") || q.Get("skip-cert-verify") == "1" {
				m["skip-cert-verify"] = true
			}
			if fp := strings.TrimSpace(q.Get("fingerprint")); fp != "" {
				m["fingerprint"] = fp
			}
			if rawUDP := strings.TrimSpace(q.Get("udp")); rawUDP != "" {
				if v, err := strconv.ParseBool(rawUDP); err == nil {
					m["udp"] = v
				}
			}
		}
	}
	return m, nil
}

// parseSSRLink decodes standard ssr://<base64> links into Mihomo's native
// type: "ssr" proxy map.
func parseSSRLink(raw string) (map[string]any, error) {
	body := strings.TrimSpace(stripScheme(raw))
	fallbackName := ""
	if i := strings.IndexByte(body, '#'); i >= 0 {
		fallbackName = decodePercent(body[i+1:])
		body = body[:i]
	}
	decoded, err := decodeBase64(body)
	if err != nil {
		return nil, fmt.Errorf("decode ssr payload: %w", err)
	}
	text := strings.TrimSpace(string(decoded))
	if text == "" {
		return nil, errors.New("ssr link has empty payload")
	}

	core := text
	queryText := ""
	if idx := strings.Index(text, "/?"); idx >= 0 {
		core = text[:idx]
		queryText = text[idx+2:]
	} else if idx := strings.IndexByte(text, '?'); idx >= 0 {
		core = text[:idx]
		queryText = text[idx+1:]
	}
	core = strings.TrimSuffix(core, "/")

	// Split the 6 colon-separated fields from the right so IPv6 hosts
	// (bracketed or unbracketed) stay intact.
	fields := make([]string, 6)
	rest := core
	for i := 5; i >= 1; i-- {
		sep := strings.LastIndexByte(rest, ':')
		if sep < 0 {
			return nil, errors.New("ssr link missing required fields")
		}
		fields[i] = rest[sep+1:]
		rest = rest[:sep]
	}
	fields[0] = rest

	server := strings.Trim(strings.TrimSpace(fields[0]), "[]")
	portStr := strings.TrimSpace(fields[1])
	protocol := strings.TrimSpace(fields[2])
	cipher := strings.TrimSpace(fields[3])
	obfs := strings.TrimSpace(fields[4])
	passB64 := strings.TrimSpace(fields[5])

	if server == "" {
		return nil, errors.New("ssr link missing server")
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return nil, fmt.Errorf("ssr link invalid port %q", portStr)
	}
	if protocol == "" || cipher == "" || obfs == "" {
		return nil, errors.New("ssr link missing protocol, cipher or obfs")
	}
	if passB64 == "" {
		return nil, errors.New("ssr link missing password")
	}
	passBytes, err := decodeBase64(passB64)
	if err != nil {
		return nil, fmt.Errorf("decode ssr password: %w", err)
	}
	password := string(passBytes)

	name := fallbackName
	var obfsParam, protoParam string
	udp := true
	if queryText != "" {
		q := parseSSRQuery(queryText)
		if rawRemarks := q["remarks"]; rawRemarks != "" {
			if b, err := decodeBase64(rawRemarks); err == nil && len(b) > 0 {
				name = string(b)
			}
		}
		if rawObfs := q["obfsparam"]; rawObfs != "" {
			b, err := decodeBase64(rawObfs)
			if err != nil {
				return nil, fmt.Errorf("decode ssr obfsparam: %w", err)
			}
			obfsParam = string(b)
		}
		if rawProto := q["protoparam"]; rawProto != "" {
			b, err := decodeBase64(rawProto)
			if err != nil {
				return nil, fmt.Errorf("decode ssr protoparam: %w", err)
			}
			protoParam = string(b)
		}
		if rawUDP := q["udp"]; rawUDP != "" {
			if v, err := strconv.ParseBool(rawUDP); err == nil {
				udp = v
			}
		}
	}
	if name == "" {
		name = "ssr-" + net.JoinHostPort(server, strconv.Itoa(port))
	}

	m := map[string]any{
		"name":     name,
		"type":     "ssr",
		"server":   server,
		"port":     port,
		"cipher":   cipher,
		"password": password,
		"protocol": protocol,
		"obfs":     obfs,
		"udp":      udp,
	}
	if obfsParam != "" {
		m["obfs-param"] = obfsParam
	}
	if protoParam != "" {
		m["protocol-param"] = protoParam
	}
	return m, nil
}

func parseSSRQuery(queryText string) map[string]string {
	params := make(map[string]string)
	for _, part := range strings.Split(queryText, "&") {
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		if key == "" {
			continue
		}
		// Keep literal '+' intact for standard Base64 payloads (url.ParseQuery
		// would turn '+' into a space and corrupt StdEncoding values).
		if strings.Contains(v, "%") {
			if unescaped, err := url.PathUnescape(v); err == nil {
				v = unescaped
			}
		}
		params[key] = strings.TrimSpace(v)
	}
	return params
}

func isPrintableUTF8(b []byte) bool {
	if !utf8.Valid(b) {
		return false
	}
	for _, r := range string(b) {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func applySSPlugin(m map[string]any, raw string) {
	parts := strings.Split(raw, ";")
	if len(parts) == 0 {
		return
	}
	name := parts[0]
	opts := map[string]any{}
	switch name {
	case "obfs-local", "simple-obfs":
		m["plugin"] = "obfs"
		for _, item := range parts[1:] {
			k, v, ok := strings.Cut(item, "=")
			if !ok {
				continue
			}
			switch k {
			case "obfs":
				opts["mode"] = v
			case "obfs-host":
				opts["host"] = v
			}
		}
	case "v2ray-plugin":
		m["plugin"] = "v2ray-plugin"
		for _, item := range parts[1:] {
			k, v, ok := strings.Cut(item, "=")
			if !ok {
				if item == "tls" {
					opts["tls"] = true
				}
				continue
			}
			switch k {
			case "mode":
				opts["mode"] = v
			case "host":
				opts["host"] = v
			case "path":
				opts["path"] = v
			}
		}
	default:
		m["plugin"] = name
		for _, item := range parts[1:] {
			if k, v, ok := strings.Cut(item, "="); ok {
				opts[k] = v
			}
		}
	}
	if len(opts) > 0 {
		m["plugin-opts"] = opts
	}
}

func applyCommonTLS(m map[string]any, q url.Values, serverNameKey string) {
	security := strings.ToLower(q.Get("security"))
	tls := security == "tls" || security == "reality" || security == "xtls" || q.Get("tls") == "1" || q.Get("tls") == "true"
	if tls {
		m["tls"] = true
	}
	sni := firstNonEmpty(q.Get("sni"), q.Get("peer"))
	if sni != "" {
		m[serverNameKey] = sni
	}
	if alpn := q.Get("alpn"); alpn != "" {
		m["alpn"] = splitList(alpn)
	}
	if insecure(q) {
		m["skip-cert-verify"] = true
	}
	if fp := q.Get("fp"); fp != "" {
		m["client-fingerprint"] = fp
	}
	if security == "reality" {
		reality := map[string]any{}
		if pbk := q.Get("pbk"); pbk != "" {
			reality["public-key"] = pbk
		}
		if sid := q.Get("sid"); sid != "" {
			reality["short-id"] = sid
		}
		if len(reality) > 0 {
			m["reality-opts"] = reality
		}
	}
}

func applyCommonTransport(m map[string]any, q url.Values) {
	network := strings.ToLower(firstNonEmpty(q.Get("type"), q.Get("net")))
	switch network {
	case "", "tcp":
		return
	case "ws":
		m["network"] = "ws"
		opts := map[string]any{"path": defaultString(q.Get("path"), "/")}
		if host := q.Get("host"); host != "" {
			opts["headers"] = map[string]any{"Host": host}
		}
		if ed := q.Get("ed"); ed != "" {
			if n, err := strconv.Atoi(ed); err == nil {
				opts["max-early-data"] = n
			}
		}
		m["ws-opts"] = opts
	case "grpc":
		m["network"] = "grpc"
		if service := firstNonEmpty(q.Get("serviceName"), q.Get("service")); service != "" {
			m["grpc-opts"] = map[string]any{"grpc-service-name": service}
		}
	case "h2":
		m["network"] = "h2"
		opts := map[string]any{"path": defaultString(q.Get("path"), "/")}
		if host := q.Get("host"); host != "" {
			opts["host"] = splitList(host)
		}
		m["h2-opts"] = opts
	case "http":
		m["network"] = "http"
		host := q.Get("host")
		opts := map[string]any{"path": []any{defaultString(q.Get("path"), "/")}}
		if host != "" {
			opts["headers"] = map[string]any{"Host": []any{host}}
		}
		m["http-opts"] = opts
	case "xhttp":
		m["network"] = "xhttp"
		opts := map[string]any{}
		if path := q.Get("path"); path != "" {
			opts["path"] = path
		}
		if host := q.Get("host"); host != "" {
			opts["host"] = host
		}
		if mode := q.Get("mode"); mode != "" {
			opts["mode"] = mode
		}
		if len(opts) > 0 {
			m["xhttp-opts"] = opts
		}
	default:
		m["network"] = network
	}
}

func splitUserInfo(s string) (string, string) {
	method, password, ok := strings.Cut(s, ":")
	if !ok {
		return "", ""
	}
	return method, password
}

func decodeBase64(s string) ([]byte, error) {
	clean := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n':
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if clean == "" {
		return nil, errors.New("empty base64")
	}
	encodings := []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding}
	var lastErr error
	for _, enc := range encodings {
		if b, err := enc.DecodeString(clean); err == nil {
			return b, nil
		} else {
			lastErr = err
		}
	}
	return nil, lastErr
}

func stripScheme(raw string) string {
	if i := strings.Index(raw, "://"); i >= 0 {
		return raw[i+3:]
	}
	return raw
}

func decodePercent(s string) string {
	if decoded, err := url.PathUnescape(s); err == nil {
		return decoded
	}
	return s
}

func splitList(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func insecure(q url.Values) bool {
	switch strings.ToLower(q.Get("insecure")) {
	case "1", "true", "yes":
		return true
	}
	switch strings.ToLower(q.Get("allowInsecure")) {
	case "1", "true", "yes":
		return true
	}
	return false
}

func speedValue(v string) string {
	if v == "" {
		return ""
	}
	if strings.Contains(strings.ToLower(v), "mbps") {
		return v
	}
	return v + " Mbps"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func defaultString(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}

func mapString(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	switch value := v.(type) {
	case string:
		return value
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64)
	case int:
		return strconv.Itoa(value)
	case json.Number:
		return value.String()
	default:
		return fmt.Sprint(value)
	}
}

func mapBool(m map[string]any, key string) bool {
	v, ok := m[key]
	if !ok || v == nil {
		return false
	}
	switch value := v.(type) {
	case bool:
		return value
	case float64:
		return value != 0
	case int:
		return value != 0
	case string:
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "1", "true", "yes", "on":
			return true
		}
	}
	return false
}

func mapInt(m map[string]any, key string) int {
	v, ok := m[key]
	if !ok || v == nil {
		return 0
	}
	switch value := v.(type) {
	case float64:
		return int(value)
	case int:
		return value
	case json.Number:
		n, _ := value.Int64()
		return int(n)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(value))
		return n
	default:
		return 0
	}
}
