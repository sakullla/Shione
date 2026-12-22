package importer

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/model"
)

func TestExportSingBoxJSONAllSupportedProtocolsAndTransports(t *testing.T) {
	vlessCfg := map[string]any{
		"name":               "Original VLESS",
		"type":               "vless",
		"server":             "3.3.3.3",
		"port":               float64(443),
		"uuid":               "33333333-3333-3333-3333-333333333333",
		"encryption":         "none",
		"flow":               "xtls-rprx-vision",
		"packet-encoding":    "xudp",
		"tls":                true,
		"servername":         "www.example.com",
		"alpn":               []any{"h2", "http/1.1"},
		"client-fingerprint": "chrome",
		"reality-opts": map[string]any{
			"public-key": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
			"short-id":   "01234567",
		},
	}

	nodes := []model.ProxyNode{
		{
			InstanceID: "ss-obfs",
			Name:       "SS Obfs & Special <Tag>",
			Protocol:   "ss",
			Config: map[string]any{
				"type":         "ss",
				"server":       "1.1.1.1",
				"port":         float64(8388),
				"cipher":       "aes-256-gcm",
				"password":     "p&ss<w>rd",
				"udp":          false,
				"udp-over-tcp": true,
				"plugin":       "obfs",
				"plugin-opts": map[string]any{
					"mode": "tls",
					"host": "cdn.example.com",
				},
			},
		},
		{
			InstanceID: "ss-v2ray",
			Name:       "SS V2Ray Plugin",
			Protocol:   "shadowsocks",
			Config: map[string]any{
				"type":                 "shadowsocks",
				"server":               "1.1.1.2",
				"port":                 8388,
				"cipher":               "2022-blake3-aes-128-gcm",
				"password":             "secret-2022",
				"udp":                  true,
				"udp-over-tcp":         true,
				"udp-over-tcp-version": float64(2),
				"plugin":               "v2ray-plugin",
				"plugin-opts": map[string]any{
					"mode": "websocket",
					"host": "ws.example.com",
					"path": "/ss-ws",
					"tls":  true,
				},
			},
		},
		{
			InstanceID: "vmess-ws",
			Name:       "VMess WS TLS",
			Protocol:   "vmess",
			Config: map[string]any{
				"type":                 "vmess",
				"server":               "2.2.2.2",
				"port":                 float64(443),
				"uuid":                 "22222222-2222-2222-2222-222222222222",
				"alterId":              float64(0),
				"cipher":               "auto",
				"packet-encoding":      "packetaddr",
				"global-padding":       true,
				"authenticated-length": true,
				"tls":                  true,
				"servername":           "vmess.example.com",
				"skip-cert-verify":     true,
				"alpn":                 []string{"http/1.1"},
				"client-fingerprint":   "firefox",
				"network":              "ws",
				"ws-opts": map[string]any{
					"path":                   "/vmess?ed=2048&a=1",
					"max-early-data":         float64(2048),
					"early-data-header-name": "Sec-WebSocket-Protocol",
					"headers": map[string]any{
						"Host":     "vmess.example.com",
						"X-Custom": "keep-me",
					},
				},
			},
		},
		{
			InstanceID: "vmess-plain",
			Name:       "VMess NonTLS Airport",
			Protocol:   "vmess",
			Config: map[string]any{
				"type":             "vmess",
				"server":           "2.2.2.3",
				"port":             80,
				"uuid":             "22222222-2222-2222-2222-222222222223",
				"alterId":          0,
				"cipher":           "auto",
				"tls":              false,
				"skip-cert-verify": true,
				"servername":       "plain.example.com",
				"network":          "http",
				"http-opts": map[string]any{
					"method": "PUT",
					"path":   []any{"/http-path"},
					"headers": map[string]any{
						"Host":     []any{"a.example.com", "b.example.com"},
						"X-Header": []any{"val1"},
					},
				},
			},
		},
		{
			InstanceID: "vless-reality",
			Name:       "VLESS Reality",
			Protocol:   "vless",
			Config:     vlessCfg,
		},
		{
			InstanceID: "vless-httpupgrade-ws",
			Name:       "VLESS HTTPUpgrade via ws-opts",
			Protocol:   "vless",
			Config: map[string]any{
				"type":       "vless",
				"server":     "3.3.3.4",
				"port":       443,
				"uuid":       "33333333-3333-3333-3333-333333333334",
				"tls":        true,
				"servername": "hu.example.com",
				"network":    "ws",
				"ws-opts": map[string]any{
					"path":               "/upgrade",
					"v2ray-http-upgrade": true,
					"headers": map[string]any{
						"Host":    "hu.example.com",
						"X-Token": "abc",
					},
				},
			},
		},
		{
			InstanceID: "vless-httpupgrade-explicit",
			Name:       "VLESS HTTPUpgrade explicit",
			Protocol:   "vless",
			Config: map[string]any{
				"type":       "vless",
				"server":     "3.3.3.5",
				"port":       443,
				"uuid":       "33333333-3333-3333-3333-333333333335",
				"tls":        true,
				"servername": "hu2.example.com",
				"network":    "httpupgrade",
				"httpupgrade-opts": map[string]any{
					"host": "hu2.example.com",
					"path": "/hu2",
				},
			},
		},
		{
			InstanceID: "trojan-grpc",
			Name:       "Trojan gRPC",
			Protocol:   "trojan",
			Config: map[string]any{
				"type":               "trojan",
				"server":             "4.4.4.4",
				"port":               float64(443),
				"password":           "tr-password",
				"sni":                "tr.example.com",
				"alpn":               []any{"h2"},
				"client-fingerprint": "safari",
				"network":            "grpc",
				"grpc-opts": map[string]any{
					"grpc-service-name": "tun-svc",
				},
			},
		},
		{
			InstanceID: "trojan-h2",
			Name:       "Trojan H2",
			Protocol:   "trojan",
			Config: map[string]any{
				"type":     "trojan",
				"server":   "4.4.4.5",
				"port":     443,
				"password": "tr-h2-password",
				"sni":      "h2.example.com",
				"network":  "h2",
				"h2-opts": map[string]any{
					"path": "/h2-tun",
					"host": []any{"h2a.example.com", "h2b.example.com"},
				},
			},
		},
		{
			InstanceID: "hy2-1",
			Name:       "Hy2 Node",
			Protocol:   "hysteria2",
			Config: map[string]any{
				"type":             "hysteria2",
				"server":           "5.5.5.5",
				"port":             float64(443),
				"password":         "hy2-pass",
				"sni":              "hy2.example.com",
				"obfs":             "salamander",
				"obfs-password":    "obfs-secret",
				"up":               "100 Mbps",
				"down":             "1 Gbps",
				"alpn":             []string{"h3"},
				"skip-cert-verify": true,
			},
		},
		{
			InstanceID: "tuic-1",
			Name:       "TUIC v5 Node",
			Protocol:   "tuic",
			Config: map[string]any{
				"type":                  "tuic",
				"server":                "6.6.6.6",
				"port":                  float64(443),
				"uuid":                  "66666666-6666-6666-6666-666666666666",
				"password":              "tuic-pass",
				"sni":                   "tuic.example.com",
				"alpn":                  []string{"h3"},
				"congestion-controller": "bbr",
				"udp-relay-mode":        "native",
				"reduce-rtt":            true,
				"heartbeat-interval":    float64(10000),
				"disable-sni":           true,
			},
		},
		{
			InstanceID: "socks-1",
			Name:       "SOCKS5 Node",
			Protocol:   "socks5",
			Config: map[string]any{
				"type":     "socks5",
				"server":   "7.7.7.1",
				"port":     1080,
				"username": "alice",
				"password": "bob",
				"udp":      false,
			},
		},
		{
			InstanceID: "http-1",
			Name:       "HTTP Proxy",
			Protocol:   "http",
			Config: map[string]any{
				"type":     "http",
				"server":   "7.7.7.2",
				"port":     8080,
				"username": "u1",
				"password": "p1",
				"headers": map[string]any{
					"X-Proxy": "yes",
				},
			},
		},
		{
			InstanceID: "https-1",
			Name:       "HTTPS Proxy",
			Protocol:   "http",
			Config: map[string]any{
				"type":               "http",
				"server":             "7.7.7.3",
				"port":               8443,
				"username":           "u2",
				"password":           "p2",
				"tls":                true,
				"sni":                "proxy.example.com",
				"skip-cert-verify":   true,
				"client-fingerprint": "edge",
			},
		},
		{
			InstanceID: "anytls-1",
			Name:       "AnyTLS Node",
			Protocol:   "anytls",
			Config: map[string]any{
				"type":                        "anytls",
				"server":                      "8.8.8.8",
				"port":                        float64(443),
				"password":                    "anytls-pass",
				"sni":                         "anytls.example.com",
				"alpn":                        []string{"h2"},
				"client-fingerprint":          "chrome",
				"idle-session-check-interval": float64(30),
				"idle-session-timeout":        float64(60),
				"min-idle-session":            float64(2),
			},
		},
		{
			InstanceID: "dup-1",
			Name:       "Same Tag",
			Protocol:   "socks5",
			Config: map[string]any{
				"type":   "socks5",
				"server": "9.9.9.1",
				"port":   1080,
			},
		},
		{
			InstanceID: "dup-2",
			Name:       "Same Tag",
			Protocol:   "socks5",
			Config: map[string]any{
				"type":   "socks5",
				"server": "9.9.9.2",
				"port":   1080,
			},
		},
	}

	res, err := ExportSingBoxJSON(nodes)
	if err != nil {
		t.Fatalf("ExportSingBoxJSON: %v", err)
	}
	if len(res.Skipped) != 0 {
		t.Fatalf("unexpected skipped nodes: %+v", res.Skipped)
	}
	if len(res.Outbounds) != len(nodes) {
		t.Fatalf("outbounds count = %d, want %d", len(res.Outbounds), len(nodes))
	}
	if vlessCfg["name"] != "Original VLESS" {
		t.Fatalf("ExportSingBoxJSON mutated caller config: %v", vlessCfg["name"])
	}
	// Ensure HTML characters are NOT escaped as \u0026 / \u003c / \u003e.
	if strings.Contains(res.JSON, `\u0026`) || strings.Contains(res.JSON, `\u003c`) {
		t.Fatalf("sing-box JSON escaped HTML characters:\n%s", res.JSON)
	}

	// Verify output JSON parses cleanly into {"outbounds": [...]}.
	var parsed struct {
		Outbounds []map[string]any `json:"outbounds"`
	}
	if err := json.Unmarshal([]byte(res.JSON), &parsed); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, res.JSON)
	}
	if len(parsed.Outbounds) != len(nodes) {
		t.Fatalf("parsed outbounds count = %d, want %d", len(parsed.Outbounds), len(nodes))
	}

	byTag := make(map[string]map[string]any, len(parsed.Outbounds))
	for _, ob := range parsed.Outbounds {
		tag, _ := ob["tag"].(string)
		if tag == "" {
			t.Fatalf("outbound missing tag: %+v", ob)
		}
		if _, dup := byTag[tag]; dup {
			t.Fatalf("duplicate outbound tag %q", tag)
		}
		byTag[tag] = ob
	}

	// 1. Shadowsocks obfs
	ssObfs := byTag["SS Obfs & Special <Tag>"]
	if ssObfs["type"] != "shadowsocks" || ssObfs["method"] != "aes-256-gcm" || ssObfs["password"] != "p&ss<w>rd" ||
		ssObfs["network"] != "tcp" || ssObfs["udp_over_tcp"] != true ||
		ssObfs["plugin"] != "obfs-local" || ssObfs["plugin_opts"] != "obfs=tls;obfs-host=cdn.example.com" {
		t.Fatalf("ss-obfs mismatch: %+v", ssObfs)
	}

	// 2. Shadowsocks v2ray-plugin + udp_over_tcp v2
	ssV2 := byTag["SS V2Ray Plugin"]
	uot, _ := ssV2["udp_over_tcp"].(map[string]any)
	if ssV2["plugin"] != "v2ray-plugin" || ssV2["plugin_opts"] != "mode=websocket;host=ws.example.com;path=/ss-ws;tls" ||
		uot["enabled"] != true || uot["version"] != float64(2) {
		t.Fatalf("ss-v2ray mismatch: %+v", ssV2)
	}

	// 3. VMess WS TLS + custom headers + early data
	vmWS := byTag["VMess WS TLS"]
	vmTLS, _ := vmWS["tls"].(map[string]any)
	vmUTLS, _ := vmTLS["utls"].(map[string]any)
	vmTr, _ := vmWS["transport"].(map[string]any)
	vmHeaders, _ := vmTr["headers"].(map[string]any)
	if vmWS["type"] != "vmess" || vmWS["security"] != "auto" || vmWS["alter_id"] != float64(0) ||
		vmWS["packet_encoding"] != "packetaddr" || vmWS["global_padding"] != true || vmWS["authenticated_length"] != true ||
		vmTLS["enabled"] != true || vmTLS["server_name"] != "vmess.example.com" || vmTLS["insecure"] != true ||
		vmUTLS["enabled"] != true || vmUTLS["fingerprint"] != "firefox" ||
		vmTr["type"] != "ws" || vmTr["path"] != "/vmess?ed=2048&a=1" || vmTr["max_early_data"] != float64(2048) ||
		vmTr["early_data_header_name"] != "Sec-WebSocket-Protocol" || vmHeaders["X-Custom"] != "keep-me" {
		t.Fatalf("vmess-ws mismatch: %+v", vmWS)
	}

	// 4. VMess non-TLS + HTTP transport
	vmPlain := byTag["VMess NonTLS Airport"]
	if _, hasTLS := vmPlain["tls"]; hasTLS {
		t.Fatalf("non-TLS vmess should not emit tls block: %+v", vmPlain)
	}
	httpTr, _ := vmPlain["transport"].(map[string]any)
	httpTrHeaders, _ := httpTr["headers"].(map[string]any)
	if httpTr["type"] != "http" || httpTr["method"] != "PUT" || httpTr["path"] != "/http-path" ||
		!reflect.DeepEqual(httpTr["host"], []any{"a.example.com", "b.example.com"}) || httpTrHeaders["X-Header"] != "val1" {
		t.Fatalf("vmess-http transport mismatch: %+v", httpTr)
	}

	// 5. VLESS Reality
	vl := byTag["VLESS Reality"]
	vlTLS, _ := vl["tls"].(map[string]any)
	vlReal, _ := vlTLS["reality"].(map[string]any)
	vlUTLS, _ := vlTLS["utls"].(map[string]any)
	if vl["type"] != "vless" || vl["flow"] != "xtls-rprx-vision" || vl["packet_encoding"] != "xudp" ||
		vlTLS["enabled"] != true || vlTLS["server_name"] != "www.example.com" ||
		!reflect.DeepEqual(vlTLS["alpn"], []any{"h2", "http/1.1"}) ||
		vlUTLS["fingerprint"] != "chrome" ||
		vlReal["enabled"] != true || vlReal["public_key"] != "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA" || vlReal["short_id"] != "01234567" {
		t.Fatalf("vless-reality mismatch: %+v", vl)
	}

	// 6. VLESS HTTPUpgrade (via ws-opts v2ray-http-upgrade: true)
	vlHU := byTag["VLESS HTTPUpgrade via ws-opts"]
	huTr, _ := vlHU["transport"].(map[string]any)
	huHeaders, _ := huTr["headers"].(map[string]any)
	if huTr["type"] != "httpupgrade" || huTr["host"] != "hu.example.com" || huTr["path"] != "/upgrade" || huHeaders["X-Token"] != "abc" {
		t.Fatalf("vless-httpupgrade ws-opts mismatch: %+v", huTr)
	}
	if _, hasHostHeader := huHeaders["Host"]; hasHostHeader {
		t.Fatalf("httpupgrade headers should not duplicate Host: %+v", huHeaders)
	}

	// 7. VLESS HTTPUpgrade (explicit network: httpupgrade)
	vlHU2 := byTag["VLESS HTTPUpgrade explicit"]
	huTr2, _ := vlHU2["transport"].(map[string]any)
	if huTr2["type"] != "httpupgrade" || huTr2["host"] != "hu2.example.com" || huTr2["path"] != "/hu2" {
		t.Fatalf("vless-httpupgrade explicit mismatch: %+v", huTr2)
	}

	// 8. Trojan gRPC
	trGRPC := byTag["Trojan gRPC"]
	trTr, _ := trGRPC["transport"].(map[string]any)
	trTLS, _ := trGRPC["tls"].(map[string]any)
	if trGRPC["type"] != "trojan" || trGRPC["password"] != "tr-password" ||
		trTLS["enabled"] != true || trTLS["server_name"] != "tr.example.com" ||
		trTr["type"] != "grpc" || trTr["service_name"] != "tun-svc" {
		t.Fatalf("trojan-grpc mismatch: %+v", trGRPC)
	}

	// 9. Trojan H2 → sing-box http transport
	trH2 := byTag["Trojan H2"]
	h2Tr, _ := trH2["transport"].(map[string]any)
	if h2Tr["type"] != "http" || h2Tr["path"] != "/h2-tun" ||
		!reflect.DeepEqual(h2Tr["host"], []any{"h2a.example.com", "h2b.example.com"}) {
		t.Fatalf("trojan-h2 mismatch: %+v", h2Tr)
	}

	// 10. Hysteria2
	hy2 := byTag["Hy2 Node"]
	hy2Obfs, _ := hy2["obfs"].(map[string]any)
	hy2TLS, _ := hy2["tls"].(map[string]any)
	if hy2["type"] != "hysteria2" || hy2["password"] != "hy2-pass" ||
		hy2["up_mbps"] != float64(100) || hy2["down_mbps"] != float64(1000) ||
		hy2Obfs["type"] != "salamander" || hy2Obfs["password"] != "obfs-secret" ||
		hy2TLS["enabled"] != true || hy2TLS["server_name"] != "hy2.example.com" || hy2TLS["insecure"] != true {
		t.Fatalf("hy2 mismatch: %+v", hy2)
	}

	// 11. TUIC v5
	tuic := byTag["TUIC v5 Node"]
	tuicTLS, _ := tuic["tls"].(map[string]any)
	if tuic["type"] != "tuic" || tuic["uuid"] != "66666666-6666-6666-6666-666666666666" ||
		tuic["password"] != "tuic-pass" || tuic["congestion_control"] != "bbr" ||
		tuic["udp_relay_mode"] != "native" || tuic["zero_rtt_handshake"] != true ||
		tuic["heartbeat"] != "10s" || tuicTLS["enabled"] != true || tuicTLS["disable_sni"] != true {
		t.Fatalf("tuic mismatch: %+v", tuic)
	}

	// 12. SOCKS5
	socks := byTag["SOCKS5 Node"]
	if socks["type"] != "socks" || socks["version"] != "5" ||
		socks["username"] != "alice" || socks["password"] != "bob" || socks["network"] != "tcp" {
		t.Fatalf("socks5 mismatch: %+v", socks)
	}

	// 13. HTTP & HTTPS
	httpOb := byTag["HTTP Proxy"]
	httpHeaders, _ := httpOb["headers"].(map[string]any)
	if httpOb["type"] != "http" || httpOb["username"] != "u1" || httpHeaders["X-Proxy"] != "yes" {
		t.Fatalf("http mismatch: %+v", httpOb)
	}
	if _, hasTLS := httpOb["tls"]; hasTLS {
		t.Fatalf("plain http should not have tls: %+v", httpOb)
	}
	httpsOb := byTag["HTTPS Proxy"]
	httpsTLS, _ := httpsOb["tls"].(map[string]any)
	httpsUTLS, _ := httpsTLS["utls"].(map[string]any)
	if httpsOb["type"] != "http" || httpsTLS["enabled"] != true ||
		httpsTLS["server_name"] != "proxy.example.com" || httpsTLS["insecure"] != true ||
		httpsUTLS["fingerprint"] != "edge" {
		t.Fatalf("https mismatch: %+v", httpsOb)
	}

	// 14. AnyTLS
	anytls := byTag["AnyTLS Node"]
	anyTLSObj, _ := anytls["tls"].(map[string]any)
	anyUTLS, _ := anyTLSObj["utls"].(map[string]any)
	if anytls["type"] != "anytls" || anytls["password"] != "anytls-pass" ||
		anytls["idle_session_check_interval"] != "30s" || anytls["idle_session_timeout"] != "60s" ||
		anytls["min_idle_session"] != float64(2) ||
		anyTLSObj["enabled"] != true || anyTLSObj["server_name"] != "anytls.example.com" ||
		anyUTLS["fingerprint"] != "chrome" {
		t.Fatalf("anytls mismatch: %+v", anytls)
	}

	// 15. Duplicate tags disambiguated cleanly
	if _, ok := byTag["Same Tag"]; !ok {
		t.Fatalf("missing first duplicate tag")
	}
	if _, ok := byTag["Same Tag (2)"]; !ok {
		t.Fatalf("missing second disambiguated tag")
	}
}

func TestExportSingBoxJSONStrictSkipDiagnostics(t *testing.T) {
	cases := []struct {
		name       string
		node       model.ProxyNode
		wantSubstr string
	}{
		{
			name: "unsupported protocol wireguard",
			node: model.ProxyNode{
				InstanceID: "wg1",
				Name:       "WG Node",
				Protocol:   "wireguard",
				Config:     map[string]any{"type": "wireguard", "server": "1.2.3.4", "port": 51820},
			},
			wantSubstr: "wireguard",
		},
		{
			name: "unsupported protocol ssr",
			node: model.ProxyNode{
				InstanceID: "ssr1",
				Name:       "SSR Node",
				Protocol:   "ssr",
				Config:     map[string]any{"type": "ssr", "server": "1.2.3.4", "port": 8388},
			},
			wantSubstr: "ssr",
		},
		{
			name: "dialer-proxy and smux",
			node: model.ProxyNode{
				InstanceID: "chain1",
				Name:       "Chained VLESS",
				Protocol:   "vless",
				Config: map[string]any{
					"type":         "vless",
					"server":       "1.2.3.4",
					"port":         443,
					"uuid":         "11111111-1111-1111-1111-111111111111",
					"dialer-proxy": "relay",
					"smux":         map[string]any{"enabled": true},
				},
			},
			wantSubstr: "dialer-proxy",
		},
		{
			name: "vless xhttp transport",
			node: model.ProxyNode{
				InstanceID: "xhttp1",
				Name:       "VLESS XHTTP",
				Protocol:   "vless",
				Config: map[string]any{
					"type":    "vless",
					"server":  "1.2.3.4",
					"port":    443,
					"uuid":    "11111111-1111-1111-1111-111111111111",
					"network": "xhttp",
					"xhttp-opts": map[string]any{
						"path": "/xhttp",
					},
				},
			},
			wantSubstr: "network:xhttp",
		},
		{
			name: "vless non-none encryption",
			node: model.ProxyNode{
				InstanceID: "vless-enc",
				Name:       "VLESS Encrypted",
				Protocol:   "vless",
				Config: map[string]any{
					"type":       "vless",
					"server":     "1.2.3.4",
					"port":       443,
					"uuid":       "11111111-1111-1111-1111-111111111111",
					"encryption": "mlkem768x25519plus.native.0rtt.abc",
				},
			},
			wantSubstr: "encryption",
		},
		{
			name: "hysteria2 port hopping",
			node: model.ProxyNode{
				InstanceID: "hy2-ports",
				Name:       "Hy2 Port Hop",
				Protocol:   "hysteria2",
				Config: map[string]any{
					"type":     "hysteria2",
					"server":   "1.2.3.4",
					"port":     443,
					"ports":    "20000-30000",
					"password": "secret",
				},
			},
			wantSubstr: "ports",
		},
		{
			name: "hysteria2 cert pin fingerprint",
			node: model.ProxyNode{
				InstanceID: "hy2-fp",
				Name:       "Hy2 Pin",
				Protocol:   "hysteria2",
				Config: map[string]any{
					"type":        "hysteria2",
					"server":      "1.2.3.4",
					"port":        443,
					"password":    "secret",
					"fingerprint": "abcdef",
				},
			},
			wantSubstr: "fingerprint",
		},
		{
			name: "hysteria2 fractional bandwidth",
			node: model.ProxyNode{
				InstanceID: "hy2-bw",
				Name:       "Hy2 Fractional BW",
				Protocol:   "hysteria2",
				Config: map[string]any{
					"type":     "hysteria2",
					"server":   "1.2.3.4",
					"port":     443,
					"password": "secret",
					"up":       "1.5 Mbps",
				},
			},
			wantSubstr: "up",
		},
		{
			name: "hysteria2 non-integer KBps byte rate",
			node: model.ProxyNode{
				InstanceID: "hy2-bw-kbps",
				Name:       "Hy2 Non-Integer KBps",
				Protocol:   "hysteria2",
				Config: map[string]any{
					"type":     "hysteria2",
					"server":   "1.2.3.4",
					"port":     443,
					"password": "secret",
					"up":       "100 KBps",
				},
			},
			wantSubstr: "up",
		},
		{
			name: "hysteria2 non-integer Bps byte rate",
			node: model.ProxyNode{
				InstanceID: "hy2-bw-bps",
				Name:       "Hy2 Non-Integer Bps",
				Protocol:   "hysteria2",
				Config: map[string]any{
					"type":     "hysteria2",
					"server":   "1.2.3.4",
					"port":     443,
					"password": "secret",
					"down":     "100000 Bps",
				},
			},
			wantSubstr: "down",
		},
		{
			name: "vless reality missing client-fingerprint",
			node: model.ProxyNode{
				InstanceID: "vless-reality-nofp",
				Name:       "VLESS Reality No FP",
				Protocol:   "vless",
				Config: map[string]any{
					"type":       "vless",
					"server":     "1.2.3.4",
					"port":       443,
					"uuid":       "11111111-1111-1111-1111-111111111111",
					"tls":        true,
					"servername": "www.example.com",
					"reality-opts": map[string]any{
						"public-key": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
						"short-id":   "01234567",
					},
				},
			},
			wantSubstr: "client-fingerprint",
		},
		{
			name: "trojan reality missing client-fingerprint",
			node: model.ProxyNode{
				InstanceID: "trojan-reality-nofp",
				Name:       "Trojan Reality No FP",
				Protocol:   "trojan",
				Config: map[string]any{
					"type":     "trojan",
					"server":   "1.2.3.4",
					"port":     443,
					"password": "secret",
					"sni":      "www.example.com",
					"reality-opts": map[string]any{
						"public-key": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
					},
				},
			},
			wantSubstr: "client-fingerprint",
		},
		{
			name: "vmess unknown packet-encoding",
			node: model.ProxyNode{
				InstanceID: "vmess-bad-pe",
				Name:       "VMess Bad PacketEncoding",
				Protocol:   "vmess",
				Config: map[string]any{
					"type":            "vmess",
					"server":          "1.2.3.4",
					"port":            443,
					"uuid":            "11111111-1111-1111-1111-111111111111",
					"packet-encoding": "custom-udp",
				},
			},
			wantSubstr: "packet-encoding",
		},
		{
			name: "vless unknown packet-encoding",
			node: model.ProxyNode{
				InstanceID: "vless-bad-pe",
				Name:       "VLESS Bad PacketEncoding",
				Protocol:   "vless",
				Config: map[string]any{
					"type":            "vless",
					"server":          "1.2.3.4",
					"port":            443,
					"uuid":            "11111111-1111-1111-1111-111111111111",
					"packet-encoding": "raw",
				},
			},
			wantSubstr: "packet-encoding",
		},
		{
			name: "ss non-map plugin-opts with plugin",
			node: model.ProxyNode{
				InstanceID: "ss-bad-plugin-opts",
				Name:       "SS NonMap PluginOpts",
				Protocol:   "ss",
				Config: map[string]any{
					"type":        "ss",
					"server":      "1.2.3.4",
					"port":        8388,
					"cipher":      "aes-128-gcm",
					"password":    "secret",
					"plugin":      "obfs",
					"plugin-opts": "mode=tls",
				},
			},
			wantSubstr: "plugin-opts",
		},
		{
			name: "ss non-map plugin-opts without plugin",
			node: model.ProxyNode{
				InstanceID: "ss-stray-plugin-opts",
				Name:       "SS Stray NonMap PluginOpts",
				Protocol:   "ss",
				Config: map[string]any{
					"type":        "ss",
					"server":      "1.2.3.4",
					"port":        8388,
					"cipher":      "aes-128-gcm",
					"password":    "secret",
					"plugin-opts": "stray",
				},
			},
			wantSubstr: "plugin-opts",
		},
		{
			name: "http non-map headers",
			node: model.ProxyNode{
				InstanceID: "http-bad-headers",
				Name:       "HTTP NonMap Headers",
				Protocol:   "http",
				Config: map[string]any{
					"type":    "http",
					"server":  "1.2.3.4",
					"port":    8080,
					"headers": []string{"X-A: 1"},
				},
			},
			wantSubstr: "headers",
		},
		{
			name: "trojan non-map grpc-opts",
			node: model.ProxyNode{
				InstanceID: "trojan-bad-grpc",
				Name:       "Trojan NonMap gRPC",
				Protocol:   "trojan",
				Config: map[string]any{
					"type":      "trojan",
					"server":    "1.2.3.4",
					"port":      443,
					"password":  "secret",
					"network":   "grpc",
					"grpc-opts": "bad",
				},
			},
			wantSubstr: "grpc-opts",
		},
		{
			name: "trojan non-map h2-opts",
			node: model.ProxyNode{
				InstanceID: "trojan-bad-h2",
				Name:       "Trojan NonMap H2",
				Protocol:   "trojan",
				Config: map[string]any{
					"type":     "trojan",
					"server":   "1.2.3.4",
					"port":     443,
					"password": "secret",
					"network":  "h2",
					"h2-opts":  "bad",
				},
			},
			wantSubstr: "h2-opts",
		},
		{
			name: "vmess non-map http-opts",
			node: model.ProxyNode{
				InstanceID: "vmess-bad-http",
				Name:       "VMess NonMap HTTP",
				Protocol:   "vmess",
				Config: map[string]any{
					"type":      "vmess",
					"server":    "1.2.3.4",
					"port":      443,
					"uuid":      "11111111-1111-1111-1111-111111111111",
					"network":   "http",
					"http-opts": "bad",
				},
			},
			wantSubstr: "http-opts",
		},
		{
			name: "vless non-map httpupgrade-opts",
			node: model.ProxyNode{
				InstanceID: "vless-bad-hu",
				Name:       "VLESS NonMap HTTPUpgrade",
				Protocol:   "vless",
				Config: map[string]any{
					"type":             "vless",
					"server":           "1.2.3.4",
					"port":             443,
					"uuid":             "11111111-1111-1111-1111-111111111111",
					"network":          "httpupgrade",
					"httpupgrade-opts": "bad",
				},
			},
			wantSubstr: "httpupgrade-opts",
		},
		{
			name: "tuic v4 token unsupported",
			node: model.ProxyNode{
				InstanceID: "tuic-v4",
				Name:       "TUIC v4",
				Protocol:   "tuic",
				Config: map[string]any{
					"type":   "tuic",
					"server": "1.2.3.4",
					"port":   443,
					"token":  "legacy-token",
				},
			},
			wantSubstr: "token",
		},
		{
			name: "socks5 with tls unsupported",
			node: model.ProxyNode{
				InstanceID: "socks-tls",
				Name:       "SOCKS5 TLS",
				Protocol:   "socks5",
				Config: map[string]any{
					"type":   "socks5",
					"server": "1.2.3.4",
					"port":   1080,
					"tls":    true,
				},
			},
			wantSubstr: "tls",
		},
		{
			name: "http sni without tls",
			node: model.ProxyNode{
				InstanceID: "http-sni",
				Name:       "HTTP SNI",
				Protocol:   "http",
				Config: map[string]any{
					"type":   "http",
					"server": "1.2.3.4",
					"port":   8080,
					"sni":    "proxy.example.com",
				},
			},
			wantSubstr: "sni",
		},
		{
			name: "anytls client-metadata",
			node: model.ProxyNode{
				InstanceID: "anytls-meta",
				Name:       "AnyTLS Meta",
				Protocol:   "anytls",
				Config: map[string]any{
					"type":            "anytls",
					"server":          "1.2.3.4",
					"port":            443,
					"password":        "secret",
					"client-metadata": "custom",
				},
			},
			wantSubstr: "client-metadata",
		},
		{
			name: "trojan tls false",
			node: model.ProxyNode{
				InstanceID: "trojan-notls",
				Name:       "Trojan NoTLS",
				Protocol:   "trojan",
				Config: map[string]any{
					"type":     "trojan",
					"server":   "1.2.3.4",
					"port":     443,
					"password": "secret",
					"tls":      false,
				},
			},
			wantSubstr: "tls:false",
		},
		{
			name: "http transport multiple paths",
			node: model.ProxyNode{
				InstanceID: "vmess-multipath",
				Name:       "VMess MultiPath",
				Protocol:   "vmess",
				Config: map[string]any{
					"type":    "vmess",
					"server":  "1.2.3.4",
					"port":    443,
					"uuid":    "11111111-1111-1111-1111-111111111111",
					"network": "http",
					"http-opts": map[string]any{
						"path": []any{"/a", "/b"},
					},
				},
			},
			wantSubstr: "http-opts.path",
		},
		{
			name: "ss unsupported plugin",
			node: model.ProxyNode{
				InstanceID: "ss-shadowtls",
				Name:       "SS ShadowTLS",
				Protocol:   "ss",
				Config: map[string]any{
					"type":     "ss",
					"server":   "1.2.3.4",
					"port":     443,
					"cipher":   "aes-128-gcm",
					"password": "secret",
					"plugin":   "shadow-tls",
				},
			},
			wantSubstr: "plugin:shadow-tls",
		},
	}

	nodes := make([]model.ProxyNode, 0, len(cases))
	for _, tc := range cases {
		nodes = append(nodes, tc.node)
	}

	res, err := ExportSingBoxJSON(nodes)
	if err != nil {
		t.Fatalf("ExportSingBoxJSON: %v", err)
	}
	if len(res.Outbounds) != 0 {
		t.Fatalf("expected 0 outbounds for all-skipped batch, got %d: %+v", len(res.Outbounds), res.Outbounds)
	}
	if res.JSON != "" {
		t.Fatalf("expected empty JSON for all-skipped batch, got %q", res.JSON)
	}
	if len(res.Skipped) != len(cases) {
		t.Fatalf("skipped count = %d, want %d", len(res.Skipped), len(cases))
	}

	for i, tc := range cases {
		sk := res.Skipped[i]
		if sk.InstanceID != tc.node.InstanceID || sk.Name != tc.node.Name {
			t.Errorf("[%s] skipped identity = %+v", tc.name, sk)
		}
		if sk.Reason == "" || sk.ReasonEN == "" {
			t.Errorf("[%s] missing bilingual reason: %+v", tc.name, sk)
		}
		if !strings.Contains(sk.Reason, tc.wantSubstr) || !strings.Contains(sk.ReasonEN, tc.wantSubstr) {
			t.Errorf("[%s] reasons do not mention %q: zh=%q en=%q", tc.name, tc.wantSubstr, sk.Reason, sk.ReasonEN)
		}
	}
}

func TestExportSingBoxJSONFromMihomoImportedYAML(t *testing.T) {
	const doc = `proxies:
  - name: "HK VLESS"
    type: vless
    server: 198.51.100.1
    port: 443
    uuid: 11111111-1111-1111-1111-111111111111
    tls: true
    servername: hk.example.com
    flow: xtls-rprx-vision
    client-fingerprint: chrome
    reality-opts:
      public-key: AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
      short-id: 1234abcd
  - name: "JP Hy2"
    type: hysteria2
    server: 198.51.100.2
    port: 443
    password: secret
    sni: jp.example.com
    alpn:
      - h3
`
	rep := New(Options{}).Import(context.Background(), Request{
		Kind:    KindClashMeta,
		Content: doc,
	})
	if len(rep.Failures) > 0 || len(rep.Invalid) > 0 || len(rep.Nodes) != 2 {
		t.Fatalf("import failed: nodes=%d failures=%+v invalid=%+v", len(rep.Nodes), rep.Failures, rep.Invalid)
	}
	res, err := ExportSingBoxJSON(rep.Nodes)
	if err != nil {
		t.Fatalf("ExportSingBoxJSON: %v", err)
	}
	if len(res.Outbounds) != 2 || len(res.Skipped) != 0 {
		t.Fatalf("outbounds=%d skipped=%+v", len(res.Outbounds), res.Skipped)
	}
	if !strings.Contains(res.JSON, `"outbounds"`) || !strings.Contains(res.JSON, `"HK VLESS"`) || !strings.Contains(res.JSON, `"JP Hy2"`) {
		t.Fatalf("unexpected sing-box JSON:\n%s", res.JSON)
	}
}

func TestExportSingBoxJSONHysteria2BandwidthUnitsAndPacketEncodingAlias(t *testing.T) {
	// Verify exact Mihomo StringToBps semantics: uppercase Bps (Bytes/s = 8 bits/s)
	// vs lowercase bps (bits/s), across no-prefix, K, M, G, T and bare integers.
	bwCases := []struct {
		raw      any
		wantMbps int
		wantOK   bool
	}{
		{raw: "10 MBps", wantMbps: 80, wantOK: true},
		{raw: "10MBps", wantMbps: 80, wantOK: true},
		{raw: "10 Mbps", wantMbps: 10, wantOK: true},
		{raw: "10 mbps", wantMbps: 10, wantOK: true},
		{raw: "1 GBps", wantMbps: 8000, wantOK: true},
		{raw: "1 Gbps", wantMbps: 1000, wantOK: true},
		{raw: "1 gbps", wantMbps: 1000, wantOK: true},
		{raw: "1 TBps", wantMbps: 8_000_000, wantOK: true},
		{raw: "1 Tbps", wantMbps: 1_000_000, wantOK: true},
		{raw: "125 KBps", wantMbps: 1, wantOK: true},
		{raw: "250 KBps", wantMbps: 2, wantOK: true},
		{raw: "5000 Kbps", wantMbps: 5, wantOK: true},
		{raw: "5000 kbps", wantMbps: 5, wantOK: true},
		{raw: "125000 Bps", wantMbps: 1, wantOK: true},
		{raw: "2000000 bps", wantMbps: 2, wantOK: true},
		{raw: "50", wantMbps: 50, wantOK: true},
		{raw: 25, wantMbps: 25, wantOK: true},
		{raw: float64(40), wantMbps: 40, wantOK: true},
		{raw: "0 MBps", wantMbps: 0, wantOK: true},
		// Non-integer Mbps or malformed units must return false (trigger Skipped).
		{raw: "100 KBps", wantOK: false},
		{raw: "1500 Kbps", wantOK: false},
		{raw: "100000 Bps", wantOK: false},
		{raw: "1500000 bps", wantOK: false},
		{raw: "1.5 Mbps", wantOK: false},
		{raw: "10 mBps", wantOK: false},
		{raw: "10 MBPS", wantOK: false},
		{raw: "-10", wantOK: false},
	}
	for _, tc := range bwCases {
		got, ok := parseSingBoxBandwidthMbps(tc.raw)
		if ok != tc.wantOK || (tc.wantOK && got != tc.wantMbps) {
			t.Errorf("parseSingBoxBandwidthMbps(%#v) = (%d, %v), want (%d, %v)", tc.raw, got, ok, tc.wantMbps, tc.wantOK)
		}
	}

	nodes := []model.ProxyNode{
		{
			InstanceID: "hy2-byte-units",
			Name:       "Hy2 Byte Units",
			Protocol:   "hysteria2",
			Config: map[string]any{
				"type":     "hysteria2",
				"server":   "5.5.5.6",
				"port":     443,
				"password": "secret",
				"up":       "10 MBps",
				"down":     "1 GBps",
			},
		},
		{
			InstanceID: "hy2-kbps-units",
			Name:       "Hy2 KBps Units",
			Protocol:   "hysteria2",
			Config: map[string]any{
				"type":     "hysteria2",
				"server":   "5.5.5.7",
				"port":     443,
				"password": "secret",
				"up":       "250 KBps",
				"down":     "125000 Bps",
			},
		},
		{
			InstanceID: "vmess-packet-alias",
			Name:       "VMess Packet Alias",
			Protocol:   "vmess",
			Config: map[string]any{
				"type":            "vmess",
				"server":          "2.2.2.9",
				"port":            443,
				"uuid":            "22222222-2222-2222-2222-222222222229",
				"packet-encoding": "packet",
			},
		},
		{
			InstanceID: "vless-packet-alias",
			Name:       "VLESS Packet Alias",
			Protocol:   "vless",
			Config: map[string]any{
				"type":            "vless",
				"server":          "3.3.3.9",
				"port":            443,
				"uuid":            "33333333-3333-3333-3333-333333333339",
				"packet-encoding": "packet",
			},
		},
	}

	res, err := ExportSingBoxJSON(nodes)
	if err != nil {
		t.Fatalf("ExportSingBoxJSON: %v", err)
	}
	if len(res.Skipped) != 0 || len(res.Outbounds) != len(nodes) {
		t.Fatalf("outbounds=%d skipped=%+v", len(res.Outbounds), res.Skipped)
	}
	if res.Outbounds[0]["up_mbps"] != 80 || res.Outbounds[0]["down_mbps"] != 8000 {
		t.Fatalf("hy2-byte-units mismatch: %+v", res.Outbounds[0])
	}
	if res.Outbounds[1]["up_mbps"] != 2 || res.Outbounds[1]["down_mbps"] != 1 {
		t.Fatalf("hy2-kbps-units mismatch: %+v", res.Outbounds[1])
	}
	if res.Outbounds[2]["packet_encoding"] != "packetaddr" {
		t.Fatalf("vmess packet alias mismatch: %+v", res.Outbounds[2])
	}
	if res.Outbounds[3]["packet_encoding"] != "packetaddr" {
		t.Fatalf("vless packet alias mismatch: %+v", res.Outbounds[3])
	}
}
