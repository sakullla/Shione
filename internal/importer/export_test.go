package importer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/model"
)

func TestExportMihomoYAMLLosslessAndMihomoValidated(t *testing.T) {
	// Simulate JSON-decoded config (port as float64) with complex Mihomo fields.
	var vlessCfg map[string]any
	if err := json.Unmarshal([]byte(`{
		"name": "Original Name",
		"type": "vless",
		"server": "1.2.3.4",
		"port": 443,
		"uuid": "11111111-1111-1111-1111-111111111111",
		"tls": true,
		"servername": "example.com",
		"flow": "xtls-rprx-vision",
		"client-fingerprint": "chrome",
		"reality-opts": {
			"public-key": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
			"short-id": "abcdef01"
		},
		"dialer-proxy": "relay-node",
		"smux": {"enabled": true}
	}`), &vlessCfg); err != nil {
		t.Fatal(err)
	}

	nodes := []model.ProxyNode{
		{
			InstanceID: "n1",
			Name:       "Node Alpha [US · 42ms]",
			Protocol:   "vless",
			Server:     "1.2.3.4",
			Port:       443,
			Config:     vlessCfg,
		},
		{
			InstanceID: "n2",
			Name:       "Dup",
			Protocol:   "ss",
			Server:     "2.3.4.5",
			Port:       8388,
			Config: map[string]any{
				"name":     "Dup",
				"type":     "ss",
				"server":   "2.3.4.5",
				"port":     float64(8388),
				"cipher":   "aes-128-gcm",
				"password": "secret-password",
				"udp":      true,
			},
		},
		{
			InstanceID: "n3",
			Name:       "Dup",
			Protocol:   "trojan",
			Server:     "3.4.5.6",
			Port:       443,
			Config: map[string]any{
				"name":     "Dup",
				"type":     "trojan",
				"server":   "3.4.5.6",
				"port":     float64(443),
				"password": "trojan-secret",
				"sni":      "trojan.example.com",
				"network":  "ws",
				"ws-opts": map[string]any{
					"path": "/ws",
					"headers": map[string]any{
						"Host":     "trojan.example.com",
						"X-Custom": "keep-me",
					},
				},
			},
		},
	}

	yamlBytes, err := ExportMihomoYAML(nodes)
	if err != nil {
		t.Fatalf("ExportMihomoYAML: %v", err)
	}
	text := string(yamlBytes)
	if !strings.Contains(text, "proxies:") {
		t.Fatalf("exported YAML missing proxies root:\n%s", text)
	}
	if !strings.Contains(text, "dialer-proxy: relay-node") || !strings.Contains(text, "X-Custom: keep-me") {
		t.Fatalf("exported YAML lost nested/complex fields:\n%s", text)
	}
	// Ensure original config map was not mutated.
	if vlessCfg["name"] != "Original Name" {
		t.Fatalf("ExportMihomoYAML mutated caller config name to %v", vlessCfg["name"])
	}

	// Round-trip through real Mihomo validator in Importer.
	rep := New(Options{}).Import(context.Background(), Request{
		Kind:    KindClashMeta,
		Content: text,
	})
	if len(rep.Failures) > 0 || len(rep.Invalid) > 0 {
		t.Fatalf("re-import exported YAML failed: failures=%+v invalid=%+v\nyaml:\n%s", rep.Failures, rep.Invalid, text)
	}
	if len(rep.Nodes) != 3 {
		t.Fatalf("re-imported node count = %d, want 3", len(rep.Nodes))
	}
	if rep.Nodes[0].Name != "Node Alpha [US · 42ms]" {
		t.Fatalf("node[0] name = %q", rep.Nodes[0].Name)
	}
	if rep.Nodes[1].Name != "Dup" || rep.Nodes[2].Name != "Dup (2)" {
		t.Fatalf("duplicate disambiguation = %q, %q", rep.Nodes[1].Name, rep.Nodes[2].Name)
	}
	if rep.Nodes[0].Config["dialer-proxy"] != "relay-node" {
		t.Fatalf("re-imported node[0] lost dialer-proxy: %+v", rep.Nodes[0].Config)
	}
	wsOpts, _ := rep.Nodes[2].Config["ws-opts"].(map[string]any)
	headers, _ := wsOpts["headers"].(map[string]any)
	if headers["X-Custom"] != "keep-me" {
		t.Fatalf("re-imported node[2] lost custom ws header: %+v", rep.Nodes[2].Config)
	}
}

func TestExportShareLinksRoundTripAndStrictSkip(t *testing.T) {
	supported := []model.ProxyNode{
		{
			InstanceID: "ss1",
			Name:       "SS Obfs 香港",
			Protocol:   "ss",
			Config: map[string]any{
				"type":     "ss",
				"server":   "1.1.1.1",
				"port":     float64(8388),
				"cipher":   "aes-256-gcm",
				"password": "ss-pass:word",
				"udp":      true,
				"plugin":   "obfs",
				"plugin-opts": map[string]any{
					"mode": "tls",
					"host": "cdn.example.com",
				},
			},
		},
		{
			InstanceID: "socks1",
			Name:       "SOCKS5 专线",
			Protocol:   "socks5",
			Config: map[string]any{
				"type":             "socks5",
				"server":           "1.1.1.2",
				"port":             float64(1080),
				"username":         "alice",
				"password":         "p@ss",
				"tls":              true,
				"skip-cert-verify": true,
				"udp":              false,
			},
		},
		{
			InstanceID: "ssr1",
			Name:       "SSR 日本",
			Protocol:   "ssr",
			Config: map[string]any{
				"type":           "ssr",
				"server":         "1.1.1.3",
				"port":           float64(8388),
				"cipher":         "aes-128-cfb",
				"password":       "ssr-secret",
				"protocol":       "auth_aes128_md5",
				"protocol-param": "100:abc",
				"obfs":           "tls1.2_ticket_auth",
				"obfs-param":     "cdn.example.com",
				"udp":            true,
			},
		},
		{
			InstanceID: "vmess1",
			Name:       "VMess WS",
			Protocol:   "vmess",
			Config: map[string]any{
				"type":               "vmess",
				"server":             "2.2.2.2",
				"port":               float64(443),
				"uuid":               "22222222-2222-2222-2222-222222222222",
				"alterId":            float64(0),
				"cipher":             "auto",
				"tls":                true,
				"servername":         "vmess.example.com",
				"client-fingerprint": "chrome",
				"network":            "ws",
				"ws-opts": map[string]any{
					"path": "/vmess",
					"headers": map[string]any{
						"Host": "vmess.example.com",
					},
				},
			},
		},
		{
			InstanceID: "vless1",
			Name:       "VLESS Reality",
			Protocol:   "vless",
			Config: map[string]any{
				"type":               "vless",
				"server":             "3.3.3.3",
				"port":               float64(443),
				"uuid":               "33333333-3333-3333-3333-333333333333",
				"encryption":         "none",
				"flow":               "xtls-rprx-vision",
				"tls":                true,
				"servername":         "www.example.com",
				"client-fingerprint": "chrome",
				"reality-opts": map[string]any{
					"public-key": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA",
					"short-id":   "01234567",
				},
			},
		},
		{
			InstanceID: "trojan1",
			Name:       "Trojan gRPC",
			Protocol:   "trojan",
			Config: map[string]any{
				"type":     "trojan",
				"server":   "4.4.4.4",
				"port":     float64(443),
				"password": "tr-password",
				"sni":      "tr.example.com",
				"alpn":     []any{"h2"},
				"network":  "grpc",
				"grpc-opts": map[string]any{
					"grpc-service-name": "tun",
				},
			},
		},
		{
			InstanceID: "hy2-1",
			Name:       "Hy2 Node",
			Protocol:   "hysteria2",
			Config: map[string]any{
				"type":          "hysteria2",
				"server":        "5.5.5.5",
				"port":          float64(443),
				"password":      "hy2-pass",
				"sni":           "hy2.example.com",
				"obfs":          "salamander",
				"obfs-password": "obfs-secret",
				"alpn":          []string{"h3"},
			},
		},
		{
			InstanceID: "tuic1",
			Name:       "TUIC Node",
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
			},
		},
		{
			InstanceID: "anytls1",
			Name:       "AnyTLS Node",
			Protocol:   "anytls",
			Config: map[string]any{
				"type":                        "anytls",
				"server":                      "7.7.7.7",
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
			InstanceID: "https1",
			Name:       "HTTPS Proxy",
			Protocol:   "http",
			Config: map[string]any{
				"type":     "http",
				"server":   "8.8.8.8",
				"port":     float64(8443),
				"username": "alice",
				"password": "bob",
				"tls":      true,
				"sni":      "proxy.example.com",
			},
		},
	}

	complexSkipped := []model.ProxyNode{
		{
			InstanceID: "skip-dialer",
			Name:       "Chained Node",
			Protocol:   "vless",
			Config: map[string]any{
				"type":         "vless",
				"server":       "9.9.9.9",
				"port":         443,
				"uuid":         "99999999-9999-9999-9999-999999999999",
				"dialer-proxy": "relay",
				"smux":         map[string]any{"enabled": true},
			},
		},
		{
			InstanceID: "skip-header",
			Name:       "Custom WS Header",
			Protocol:   "trojan",
			Config: map[string]any{
				"type":     "trojan",
				"server":   "9.9.9.10",
				"port":     443,
				"password": "secret",
				"network":  "ws",
				"ws-opts": map[string]any{
					"path": "/ws",
					"headers": map[string]any{
						"Host":       "a.example.com",
						"User-Agent": "CustomUA",
					},
				},
			},
		},
		{
			InstanceID: "skip-hy2-ports",
			Name:       "Hy2 Port Hop",
			Protocol:   "hysteria2",
			Config: map[string]any{
				"type":     "hysteria2",
				"server":   "9.9.9.11",
				"port":     443,
				"ports":    "20000-30000",
				"password": "secret",
			},
		},
		{
			InstanceID: "skip-wg",
			Name:       "WireGuard Node",
			Protocol:   "wireguard",
			Config: map[string]any{
				"type":   "wireguard",
				"server": "9.9.9.12",
				"port":   51820,
			},
		},
	}

	all := append(append([]model.ProxyNode{}, supported...), complexSkipped...)
	res, err := ExportShareLinks(all)
	if err != nil {
		t.Fatalf("ExportShareLinks: %v", err)
	}
	if len(res.Links) != len(supported) {
		t.Fatalf("links count = %d, want %d; skipped = %+v", len(res.Links), len(supported), res.Skipped)
	}
	if len(res.Skipped) != len(complexSkipped) {
		t.Fatalf("skipped count = %d, want %d; skipped = %+v", len(res.Skipped), len(complexSkipped), res.Skipped)
	}
	if decoded, err := base64.StdEncoding.DecodeString(res.Base64); err != nil || string(decoded) != res.Text {
		t.Fatalf("base64 round-trip mismatch: err=%v decoded=%q text=%q", err, string(decoded), res.Text)
	}

	// Verify skipped diagnostics explicitly name fields/protocols in ZH & EN.
	if !strings.Contains(res.Skipped[0].Reason, "dialer-proxy") || !strings.Contains(res.Skipped[0].ReasonEN, "smux") {
		t.Fatalf("skip[0] reason = %+v", res.Skipped[0])
	}
	if !strings.Contains(res.Skipped[1].Reason, "ws-opts.headers.User-Agent") {
		t.Fatalf("skip[1] reason = %+v", res.Skipped[1])
	}
	if !strings.Contains(res.Skipped[2].Reason, "ports") {
		t.Fatalf("skip[2] reason = %+v", res.Skipped[2])
	}
	if !strings.Contains(res.Skipped[3].Reason, "wireguard") || !strings.Contains(res.Skipped[3].ReasonEN, "wireguard") {
		t.Fatalf("skip[3] reason = %+v", res.Skipped[3])
	}

	// Re-import the Base64 subscription through the real Mihomo-validating Importer!
	rep := New(Options{}).Import(context.Background(), Request{
		Kind:    KindBase64File,
		Content: res.Base64,
	})
	if len(rep.Failures) > 0 || len(rep.Invalid) > 0 {
		t.Fatalf("re-import exported base64 share links failed: failures=%+v invalid=%+v\nlinks:\n%s", rep.Failures, rep.Invalid, res.Text)
	}
	if len(rep.Nodes) != len(supported) {
		t.Fatalf("re-imported link count = %d, want %d\nlinks:\n%s", len(rep.Nodes), len(supported), res.Text)
	}
	for i, want := range supported {
		if rep.Nodes[i].Name != want.Name {
			t.Errorf("node[%d] name = %q, want %q", i, rep.Nodes[i].Name, want.Name)
		}
	}
}
