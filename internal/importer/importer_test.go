package importer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/nodes"
)

func kernelImporter(opts Options) *Importer {
	opts.Validator = nodes.NewKernel()
	return New(opts)
}

const nativeYAML = `
proxies:
  - name: US-WS
    type: vmess
    server: 127.0.0.1
    port: 443
    uuid: 11111111-1111-1111-1111-111111111111
    alterId: 0
    cipher: auto
    udp: true
    tls: true
    servername: sni.example.com
    network: ws
    ws-opts:
      path: /ws
      headers:
        Host: cdn.example.com
      max-early-data: 2048
    smux:
      enabled: true
      protocol: h2mux
  - name: US-Reality
    type: vless
    server: 127.0.0.1
    port: 443
    uuid: 22222222-2222-2222-2222-222222222222
    udp: true
    tls: true
    servername: reality.example.com
    network: grpc
    reality-opts:
      public-key: jNXHt1yRo0vDuchQlIP6Z0ZvjT3KtzVI-T4E7RoLJS0
      short-id: "0123456789abcdef"
    grpc-opts:
      grpc-service-name: svc
  - name: Dup
    type: trojan
    server: 127.0.0.1
    port: 443
    password: secret
    udp: true
  - name: Dup
    type: ss
    server: 127.0.0.1
    port: 8388
    cipher: aes-128-gcm
    password: pass
    udp: true
    plugin: obfs
    plugin-opts:
      mode: http
      host: example.com
`

func TestImportNativeYAMLPreservesNestedFields(t *testing.T) {
	rep := kernelImporter(Options{}).Import(context.Background(), Request{Kind: KindNativeYAML, Content: nativeYAML})
	if rep.Valid != 4 || rep.Filtered != 4 || len(rep.Nodes) != 4 {
		t.Fatalf("counts valid=%d filtered=%d nodes=%d failures=%+v invalid=%+v", rep.Valid, rep.Filtered, len(rep.Nodes), rep.Failures, rep.Invalid)
	}
	if len(rep.Failures) != 0 {
		t.Fatalf("unexpected failures: %+v", rep.Failures)
	}
	ws := rep.Nodes[0].Config["ws-opts"].(map[string]any)
	if ws["path"] != "/ws" {
		t.Fatalf("ws path lost: %#v", ws)
	}
	headers := ws["headers"].(map[string]any)
	if headers["Host"] != "cdn.example.com" {
		t.Fatalf("ws header lost: %#v", headers)
	}
	if ws["max-early-data"] != 2048 {
		t.Fatalf("ws extension lost: %#v", ws)
	}
	if rep.Nodes[0].Config["smux"].(map[string]any)["protocol"] != "h2mux" {
		t.Fatalf("smux lost: %#v", rep.Nodes[0].Config["smux"])
	}
	reality := rep.Nodes[1].Config["reality-opts"].(map[string]any)
	if reality["public-key"] == "" || reality["short-id"] != "0123456789abcdef" {
		t.Fatalf("reality lost: %#v", reality)
	}
	if rep.Nodes[1].Config["grpc-opts"].(map[string]any)["grpc-service-name"] != "svc" {
		t.Fatalf("grpc lost: %#v", rep.Nodes[1].Config["grpc-opts"])
	}
	plugin := rep.Nodes[3].Config["plugin-opts"].(map[string]any)
	if plugin["mode"] != "http" || plugin["host"] != "example.com" {
		t.Fatalf("plugin opts lost: %#v", plugin)
	}

	if len(rep.Duplicates) != 1 || rep.Duplicates[0] != "Dup" {
		t.Fatalf("duplicates = %#v", rep.Duplicates)
	}
	if rep.Nodes[2].InstanceID == rep.Nodes[3].InstanceID {
		t.Fatalf("duplicate names share instance id %q", rep.Nodes[2].InstanceID)
	}
	if rep.Nodes[2].Name != "Dup" || rep.Nodes[3].Name != "Dup" {
		t.Fatalf("duplicate names not kept: %q %q", rep.Nodes[2].Name, rep.Nodes[3].Name)
	}
}

func TestImportFilterCounts(t *testing.T) {
	content := `
proxies:
  - {name: US-Alpha, type: trojan, server: 127.0.0.1, port: 443, password: a}
  - {name: US-Expire, type: trojan, server: 127.0.0.1, port: 443, password: b}
  - {name: JP-Beta, type: trojan, server: 127.0.0.1, port: 443, password: c}
`
	rep := kernelImporter(Options{Filter: model.Filter{Include: []string{"us"}, Exclude: []string{"expire"}}}).
		Import(context.Background(), Request{Kind: KindNativeYAML, Content: content})
	if rep.Valid != 3 {
		t.Fatalf("valid = %d", rep.Valid)
	}
	if rep.Filtered != 1 || len(rep.Nodes) != 1 || rep.Nodes[0].Name != "US-Alpha" {
		t.Fatalf("filtered = %d nodes=%+v", rep.Filtered, rep.Nodes)
	}
}

func TestImportFilteredEmpty(t *testing.T) {
	rep := kernelImporter(Options{Filter: model.Filter{Exclude: []string{"US", "Dup"}}}).
		Import(context.Background(), Request{Kind: KindNativeYAML, Content: nativeYAML})
	if !rep.HasCode(CodeFilteredEmpty) {
		t.Fatalf("missing filtered_empty: %+v", rep.Failures)
	}
	if rep.Filtered != 0 || len(rep.Nodes) != 0 {
		t.Fatalf("expected empty output")
	}
	if rep.Valid == 0 {
		t.Fatal("valid count should remain observable")
	}
}

func TestImportMixedInvalidEntries(t *testing.T) {
	content := `
proxies:
  - {name: Good-1, type: trojan, server: 127.0.0.1, port: 443, password: a}
  - {name: Bad-Proto, type: definitely-not-a-protocol, server: 127.0.0.1, port: 443}
  - {name: Good-2, type: ss, server: 127.0.0.1, port: 8388, cipher: aes-128-gcm, password: b}
  - {name: Bad-Missing, type: vmess, server: 127.0.0.1, port: 443, alterId: 0}
`
	rep := kernelImporter(Options{}).Import(context.Background(), Request{Kind: KindNativeYAML, Content: content})
	if rep.Valid != 2 || len(rep.Nodes) != 2 {
		t.Fatalf("valid=%d nodes=%d invalid=%+v", rep.Valid, len(rep.Nodes), rep.Invalid)
	}
	if len(rep.Invalid) != 2 {
		t.Fatalf("invalid = %+v", rep.Invalid)
	}
	codes := map[string]int{}
	for _, e := range rep.Invalid {
		codes[e.Code]++
		if e.Message == "" {
			t.Fatalf("invalid entry lacks message: %+v", e)
		}
	}
	if codes[CodeProtocolUnsupported] != 1 {
		t.Fatalf("protocol code missing: %+v", rep.Invalid)
	}
	if codes[CodeKernelRejected] != 1 {
		t.Fatalf("kernel rejected code missing: %+v", rep.Invalid)
	}
	if rep.Nodes[0].Name != "Good-1" || rep.Nodes[1].Name != "Good-2" {
		t.Fatalf("valid nodes not kept in order: %+v", rep.Nodes)
	}
}

func TestImportEmptyNodeSet(t *testing.T) {
	rep := kernelImporter(Options{}).Import(context.Background(), Request{Kind: KindNativeYAML, Content: "proxies: []\n"})
	if !rep.HasCode(CodeEmptyNodeSet) {
		t.Fatalf("failures = %+v", rep.Failures)
	}
	if rep.Recognized != 0 || rep.Valid != 0 {
		t.Fatalf("counts recognized=%d valid=%d", rep.Recognized, rep.Valid)
	}
}

func TestImportUnparsableContent(t *testing.T) {
	rep := kernelImporter(Options{}).Import(context.Background(), Request{Kind: KindNativeYAML, Content: "this is not a proxy document"})
	if !rep.HasCode(CodeContentUnparsable) {
		t.Fatalf("failures = %+v", rep.Failures)
	}
}

func vmessLink(name, host, path, sni string) string {
	obj := map[string]any{
		"v": "2", "ps": name, "add": "127.0.0.1", "port": "443",
		"id": "11111111-1111-1111-1111-111111111111", "aid": "0", "scy": "auto",
		"net": "ws", "type": "none", "host": host, "path": path, "tls": "tls", "sni": sni,
	}
	raw, _ := json.Marshal(obj)
	return "vmess://" + base64.StdEncoding.EncodeToString(raw)
}

func TestImportShareLinks(t *testing.T) {
	ssUser := base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:secret"))
	ssrPass := base64.RawURLEncoding.EncodeToString([]byte("ssr-pass"))
	ssrObfs := base64.RawURLEncoding.EncodeToString([]byte("cdn.example.com"))
	ssrProto := base64.RawURLEncoding.EncodeToString([]byte("12345:token"))
	ssrRemark := base64.RawURLEncoding.EncodeToString([]byte("SSR-1"))
	ssrLink := "ssr://" + base64.RawURLEncoding.EncodeToString([]byte(
		"127.0.0.1:8388:auth_aes128_md5:aes-128-cfb:tls1.2_ticket_auth:"+ssrPass+"/?obfsparam="+ssrObfs+"&protoparam="+ssrProto+"&remarks="+ssrRemark,
	))
	content := strings.Join([]string{
		vmessLink("VM-WS", "cdn.example.com", "/ws", "sni.example.com"),
		"vless://22222222-2222-2222-2222-222222222222@127.0.0.1:443?encryption=none&security=tls&sni=sni.example.com&type=ws&host=cdn.example.com&path=%2Fws&fp=chrome#VL-WS",
		"trojan://p%40ss@127.0.0.1:443?security=tls&sni=sni.example.com&type=grpc&serviceName=svc#TR-GRPC",
		"ss://" + ssUser + "@127.0.0.1:8388#SS-1",
		"ss://" + ssUser + "@127.0.0.1:8389?plugin=obfs-local%3Bobfs%3Dhttp%3Bobfs-host%3Dexample.com#SS-OBFS",
		"hysteria2://password@127.0.0.1:443?sni=example.com&insecure=1#HY2",
		"socks5://alice:s3cr3t@127.0.0.1:1080#SOCKS-1",
		ssrLink,
		"wireguard://not-supported",
	}, "\n")

	rep := kernelImporter(Options{}).Import(context.Background(), Request{Kind: KindShareLinks, Content: content})
	if rep.Valid != 8 || rep.Filtered != 8 {
		t.Fatalf("valid=%d filtered=%d invalid=%+v failures=%+v", rep.Valid, rep.Filtered, rep.Invalid, rep.Failures)
	}
	if len(rep.Invalid) != 1 || rep.Invalid[0].Code != CodeProtocolUnsupported || rep.Invalid[0].Protocol != "wireguard" {
		t.Fatalf("invalid = %+v", rep.Invalid)
	}
	byName := map[string]model.ProxyNode{}
	for _, n := range rep.Nodes {
		byName[n.Name] = n
	}
	vm := byName["VM-WS"]
	if vm.Protocol != "vmess" || vm.Config["tls"] != true {
		t.Fatalf("vmess = %+v", vm)
	}
	if vm.Config["ws-opts"].(map[string]any)["path"] != "/ws" {
		t.Fatalf("vmess ws lost: %#v", vm.Config["ws-opts"])
	}
	if vm.Config["servername"] != "sni.example.com" {
		t.Fatalf("vmess sni lost: %q", vm.Config["servername"])
	}
	vl := byName["VL-WS"]
	if vl.Config["reality-opts"] != nil {
		t.Logf("vless reality not expected: %#v", vl.Config)
	}
	if vl.Config["ws-opts"].(map[string]any)["headers"].(map[string]any)["Host"] != "cdn.example.com" {
		t.Fatalf("vless ws host lost: %#v", vl.Config["ws-opts"])
	}
	if vl.Config["client-fingerprint"] != "chrome" {
		t.Fatalf("vless fp lost: %#v", vl.Config)
	}
	tr := byName["TR-GRPC"]
	if tr.Config["password"] != "p@ss" || tr.Config["grpc-opts"].(map[string]any)["grpc-service-name"] != "svc" {
		t.Fatalf("trojan = %#v", tr.Config)
	}
	ss := byName["SS-1"]
	if ss.Config["cipher"] != "aes-128-gcm" || ss.Config["password"] != "secret" {
		t.Fatalf("ss = %#v", ss.Config)
	}
	obfs := byName["SS-OBFS"]
	if obfs.Config["plugin"] != "obfs" || obfs.Config["plugin-opts"].(map[string]any)["mode"] != "http" {
		t.Fatalf("ss plugin = %#v", obfs.Config)
	}
	hy := byName["HY2"]
	if hy.Protocol != "hysteria2" || hy.Config["skip-cert-verify"] != true {
		t.Fatalf("hysteria2 = %#v", hy.Config)
	}
	s5 := byName["SOCKS-1"]
	if s5.Protocol != "socks5" || s5.Config["username"] != "alice" || s5.Config["password"] != "s3cr3t" {
		t.Fatalf("socks5 = %#v", s5.Config)
	}
	ssr := byName["SSR-1"]
	if ssr.Protocol != "ssr" || ssr.Config["cipher"] != "aes-128-cfb" || ssr.Config["obfs-param"] != "cdn.example.com" || ssr.Config["protocol-param"] != "12345:token" {
		t.Fatalf("ssr = %#v", ssr.Config)
	}
	if rep.Invalid[0].Line != 9 {
		t.Fatalf("invalid line = %d", rep.Invalid[0].Line)
	}
}

func TestImportBase64File(t *testing.T) {
	text := vmessLink("VM-B64", "cdn.example.com", "/ws", "sni.example.com")
	content := base64.StdEncoding.EncodeToString([]byte(text))
	rep := kernelImporter(Options{}).Import(context.Background(), Request{Kind: KindBase64File, Content: content, FileName: "nodes.txt"})
	if rep.Valid != 1 || rep.Nodes[0].Name != "VM-B64" {
		t.Fatalf("valid=%d nodes=%+v failures=%+v", rep.Valid, rep.Nodes, rep.Failures)
	}
	if rep.Source != "nodes.txt" {
		t.Fatalf("source = %q", rep.Source)
	}
}

func TestImportAutoDetects(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    Kind
	}{
		{"yaml", nativeYAML, KindNativeYAML},
		{"links", "trojan://secret@127.0.0.1:443#T\n", KindShareLinks},
		{"base64", base64.StdEncoding.EncodeToString([]byte("trojan://secret@127.0.0.1:443#T\n")), KindBase64File},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rep := kernelImporter(Options{}).Import(context.Background(), Request{Kind: KindAuto, Content: tc.content})
			if rep.Kind != tc.want {
				t.Fatalf("kind = %q, want %q", rep.Kind, tc.want)
			}
		})
	}
}

func TestSubscriptionURLFetch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Error("missing user agent")
		}
		_, _ = w.Write([]byte(nativeYAML))
	}))
	defer srv.Close()

	rep := kernelImporter(Options{}).Import(context.Background(), Request{Kind: KindSubscriptionURL, URL: srv.URL + "/sub?token=secret"})
	if len(rep.Nodes) != 4 || rep.Filtered != 4 {
		t.Fatalf("nodes=%d failures=%+v", len(rep.Nodes), rep.Failures)
	}
	if strings.Contains(rep.Source, "token") || strings.Contains(rep.Source, "secret") {
		t.Fatalf("source leaks credentials: %q", rep.Source)
	}
	if rep.Source != srv.URL {
		t.Fatalf("source = %q, want %q", rep.Source, srv.URL)
	}
}

func TestAutoSubscriptionPath(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/share/col/example" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(nativeYAML))
	}))
	defer origin.Close()
	rep := kernelImporter(Options{}).Import(context.Background(), Request{
		Kind: KindAuto, Content: "\ufeff" + origin.URL + "/share/col/example\n", FileName: "sub.txt",
	})
	if rep.Kind != KindSubscriptionURL || len(rep.Nodes) != 4 || rep.Source != origin.URL {
		t.Fatalf("kind=%s nodes=%d source=%q failures=%v", rep.Kind, len(rep.Nodes), rep.Source, rep.Failures)
	}
	converter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("proxies:\n  - {type: http, name: incorrect, server: sub.example/share/col/example, port: 443}\n"))
	}))
	defer converter.Close()
	rep = kernelImporter(Options{SubStore: NewSubStoreConfig(converter.URL)}).Import(context.Background(), Request{
		Kind: KindSubscriptionURL, URL: origin.URL + "/share/col/example",
	})
	if rep.Kind != KindSubscriptionURL || len(rep.Nodes) != 4 || rep.Nodes[0].Name != "US-WS" {
		t.Fatalf("converted subscription nodes=%v failures=%v", rep.Nodes, rep.Failures)
	}
}

func TestSubscriptionFetchFailures(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusBadGateway)
	}))
	defer srv.Close()
	rep := kernelImporter(Options{}).Import(context.Background(), Request{Kind: KindSubscriptionURL, URL: srv.URL})
	if !rep.HasCode(CodeSubscriptionFetch) {
		t.Fatalf("failures = %+v", rep.Failures)
	}

	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := closed.URL
	closed.Close()
	rep = kernelImporter(Options{}).Import(context.Background(), Request{Kind: KindSubscriptionURL, URL: deadURL})
	if !rep.HasCode(CodeSubscriptionFetch) {
		t.Fatalf("failures = %+v", rep.Failures)
	}
}

func TestSubStoreDownloadModeEncodedURL(t *testing.T) {
	var gotURL, gotTarget string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/download/tideecho" {
			t.Errorf("path = %q", r.URL.Path)
		}
		gotURL = r.URL.Query().Get("url")
		gotTarget = r.URL.Query().Get("target")
		_, _ = w.Write([]byte(nativeYAML))
	}))
	defer srv.Close()

	cfg := NewSubStoreConfig(srv.URL)
	cfg.SubscriptionName = "tideecho"
	rep := kernelImporter(Options{SubStore: cfg}).Import(context.Background(), Request{
		Kind: KindSubscriptionURL,
		URL:  "https://airport.example/sub?token=abc",
	})
	if gotURL != "https://airport.example/sub?token=abc" {
		t.Fatalf("encoded url query = %q", gotURL)
	}
	if gotTarget != "ClashMeta" {
		t.Fatalf("target = %q", gotTarget)
	}
	if rep.SubStore == nil || !rep.SubStore.OK || rep.SubStore.Mode != "download" {
		t.Fatalf("trace = %+v", rep.SubStore)
	}
	if len(rep.Nodes) != 4 {
		t.Fatalf("nodes=%d failures=%+v", len(rep.Nodes), rep.Failures)
	}
}

func TestSubStorePreviewMode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/preview/sub" || r.Method != http.MethodPost {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if r.URL.Query().Get("target") != "ClashMeta" {
			t.Errorf("target = %q", r.URL.Query().Get("target"))
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["url"] != "https://airport.example/sub" {
			t.Errorf("body url = %v", body["url"])
		}
		processed := []map[string]any{
			{"name": "Sub-1", "type": "trojan", "server": "127.0.0.1", "port": 443, "password": "x", "ws-opts": map[string]any{"path": "/ws"}},
			{"name": "Sub-2", "type": "ss", "server": "127.0.0.1", "port": 8388, "cipher": "aes-128-gcm", "password": "y"},
		}
		out, _ := json.Marshal(map[string]any{"status": "success", "data": map[string]any{"processed": processed}})
		_, _ = w.Write(out)
	}))
	defer srv.Close()

	rep := kernelImporter(Options{SubStore: NewSubStoreConfig(srv.URL)}).Import(context.Background(), Request{
		Kind: KindSubscriptionURL,
		URL:  "https://airport.example/sub",
	})
	if rep.SubStore == nil || rep.SubStore.Mode != "preview" || !rep.SubStore.OK {
		t.Fatalf("trace = %+v", rep.SubStore)
	}
	if rep.Valid != 2 {
		t.Fatalf("valid=%d invalid=%+v failures=%+v", rep.Valid, rep.Invalid, rep.Failures)
	}
	if rep.Nodes[0].Config["ws-opts"].(map[string]any)["path"] != "/ws" {
		t.Fatalf("nested field lost: %#v", rep.Nodes[0].Config)
	}
}

func TestSubStoreContentConversion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["source"] != "local" || !strings.Contains(body["content"].(string), "trojan://") {
			t.Errorf("body = %#v", body)
		}
		processed := []map[string]any{{"name": "Converted", "type": "trojan", "server": "127.0.0.1", "port": 443, "password": "x"}}
		out, _ := json.Marshal(map[string]any{"status": "success", "data": map[string]any{"processed": processed}})
		_, _ = w.Write(out)
	}))
	defer srv.Close()

	rep := kernelImporter(Options{SubStore: NewSubStoreConfig(srv.URL)}).Import(context.Background(), Request{
		Kind:    KindShareLinks,
		Content: "trojan://secret@127.0.0.1:443#T\n",
	})
	if rep.Valid != 1 || rep.Nodes[0].Name != "Converted" {
		t.Fatalf("nodes=%+v failures=%+v", rep.Nodes, rep.Failures)
	}
}

func TestSubStoreFailures(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"status":"failed","error":{"code":"X","message":"upstream exploded"}}`))
	}))
	defer bad.Close()
	rep := kernelImporter(Options{SubStore: NewSubStoreConfig(bad.URL)}).Import(context.Background(), Request{
		Kind: KindSubscriptionURL, URL: "https://airport.example/sub",
	})
	if !rep.HasCode(CodeSubStoreResponse) {
		t.Fatalf("failures = %+v", rep.Failures)
	}
	if rep.SubStore == nil || rep.SubStore.OK {
		t.Fatalf("trace = %+v", rep.SubStore)
	}

	closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := closed.URL
	closed.Close()
	rep = kernelImporter(Options{SubStore: NewSubStoreConfig(deadURL)}).Import(context.Background(), Request{
		Kind: KindSubscriptionURL, URL: "https://airport.example/sub",
	})
	if !rep.HasCode(CodeSubStoreUnreachable) {
		t.Fatalf("failures = %+v", rep.Failures)
	}
}

func TestSubStoreOutputFormatMismatch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>not a proxy config</html>"))
	}))
	defer srv.Close()
	rep := kernelImporter(Options{SubStore: NewSubStoreConfig(srv.URL)}).Import(context.Background(), Request{
		Kind: KindSubscriptionURL, URL: "https://airport.example/sub",
	})
	if !rep.HasCode(CodeOutputFormat) {
		t.Fatalf("failures = %+v", rep.Failures)
	}
}

func TestSubStoreEmptyOutput(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","data":{"processed":[]}}`))
	}))
	defer srv.Close()
	rep := kernelImporter(Options{SubStore: NewSubStoreConfig(srv.URL)}).Import(context.Background(), Request{
		Kind: KindSubscriptionURL, URL: "https://airport.example/sub",
	})
	if !rep.HasCode(CodeEmptyNodeSet) {
		t.Fatalf("failures = %+v", rep.Failures)
	}
}

func TestRedaction(t *testing.T) {
	inputs := []string{
		"trojan://secret@example.com:443",
		"https://user:pass@example.com/sub?token=abc&password=pw",
		`{"password":"secret","uuid":"abc","name":"x"}`,
		"password=hunter2&uuid=1111",
	}
	for _, in := range inputs {
		out := Redact(in)
		for _, secret := range []string{"secret", "hunter2", "password=pw", "pass@"} {
			if strings.Contains(out, secret) {
				t.Fatalf("Redact(%q) = %q leaks %q", in, out, secret)
			}
		}
	}
	if got := Redact("trojan://secret@example.com:443"); got != "trojan://***@example.com:443" {
		t.Fatalf("redact result = %q", got)
	}
	if got := HostRef("https://user:pass@example.com/sub?token=x"); got != "https://example.com" {
		t.Fatalf("host ref = %q", got)
	}
	if got := Redact("fetch https://example.com/sub/token123 failed"); strings.Contains(got, "token123") {
		t.Fatalf("redact leaks subscription path: %q", got)
	}
}

func TestAnyTLSLinkPreservesTLSAndSessionOptions(t *testing.T) {
	node, err := parseShareLink("anytls://pass@node.invalid:443?sni=edge.invalid&fp=chrome&pcs=abc&client_metadata=custom&idle_session_timeout=60&udp=0#demo")
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]any{"sni": "edge.invalid", "client-fingerprint": "chrome", "fingerprint": "abc", "client-metadata": "custom", "idle-session-timeout": 60, "udp": false} {
		if node[key] != want {
			t.Errorf("%s = %v, want %v", key, node[key], want)
		}
	}
}

func TestParseShareLinkUnsupportedScheme(t *testing.T) {
	for _, line := range []string{"wireguard://x", "snell://example.com:443", "mieru://example.com:443"} {
		_, err := parseShareLink(line)
		var ue *UnsupportedError
		if err == nil || !errors.As(err, &ue) {
			t.Fatalf("%s => %v", line, err)
		}
	}
}

func TestParseAndValidateSocks5AndSSRLinks(t *testing.T) {
	b64User := base64.StdEncoding.EncodeToString([]byte("b64user:b64:pass"))
	b64Full := base64.RawURLEncoding.EncodeToString([]byte("fulluser:fullpass@198.51.100.12:1081"))
	ssrPass := base64.RawURLEncoding.EncodeToString([]byte("p@ss/word"))
	ssrObfs := base64.RawURLEncoding.EncodeToString([]byte("bing.com"))
	ssrProto := base64.RawURLEncoding.EncodeToString([]byte("42:param"))
	ssrRemarks := base64.RawURLEncoding.EncodeToString([]byte("日本 SSR"))
	ssrIPv6 := "ssr://" + base64.RawURLEncoding.EncodeToString([]byte(
		"[2001:db8::1]:8388:origin:aes-256-cfb:http_simple:"+ssrPass+"/?obfsparam="+ssrObfs+"&protoparam="+ssrProto+"&remarks="+ssrRemarks,
	))

	links := strings.Join([]string{
		"socks5://user:p%40ss@198.51.100.10:1080?tls=1&insecure=1&udp=false#Socks-TLS",
		"socks://" + b64User + "@198.51.100.11:1080#Socks-B64User",
		"socks://" + b64Full + "#Socks-B64Full",
		"socks5://[::1]:1082#Socks-V6",
		ssrIPv6,
	}, "\n")

	rep := kernelImporter(Options{}).Import(context.Background(), Request{Kind: KindShareLinks, Content: links})
	if rep.Failed() || rep.Valid != 5 || len(rep.Invalid) != 0 {
		t.Fatalf("import socks5/ssr failed: valid=%d invalid=%+v failures=%+v", rep.Valid, rep.Invalid, rep.Failures)
	}

	byName := map[string]model.ProxyNode{}
	for _, n := range rep.Nodes {
		byName[n.Name] = n
	}

	sTLS := byName["Socks-TLS"]
	if sTLS.Protocol != "socks5" || sTLS.Config["username"] != "user" || sTLS.Config["password"] != "p@ss" || sTLS.Config["tls"] != true || sTLS.Config["skip-cert-verify"] != true || sTLS.Config["udp"] != false {
		t.Fatalf("Socks-TLS = %+v", sTLS.Config)
	}
	sB64User := byName["Socks-B64User"]
	if sB64User.Config["username"] != "b64user" || sB64User.Config["password"] != "b64:pass" {
		t.Fatalf("Socks-B64User = %+v", sB64User.Config)
	}
	sB64Full := byName["Socks-B64Full"]
	if sB64Full.Server != "198.51.100.12" || sB64Full.Port != 1081 || sB64Full.Config["username"] != "fulluser" || sB64Full.Config["password"] != "fullpass" {
		t.Fatalf("Socks-B64Full = %+v", sB64Full)
	}
	sV6 := byName["Socks-V6"]
	if sV6.Server != "::1" || sV6.Port != 1082 {
		t.Fatalf("Socks-V6 = %+v", sV6)
	}
	ssr := byName["日本 SSR"]
	if ssr.Protocol != "ssr" || ssr.Server != "2001:db8::1" || ssr.Port != 8388 ||
		ssr.Config["cipher"] != "aes-256-cfb" || ssr.Config["password"] != "p@ss/word" ||
		ssr.Config["protocol"] != "origin" || ssr.Config["obfs"] != "http_simple" ||
		ssr.Config["obfs-param"] != "bing.com" || ssr.Config["protocol-param"] != "42:param" {
		t.Fatalf("SSR = %+v", ssr.Config)
	}

	// Standard Base64 values containing '+' in SSR query params must not be corrupted into spaces.
	stdObfs := base64.StdEncoding.EncodeToString([]byte(">>>cdn.example.com"))
	stdProto := base64.StdEncoding.EncodeToString([]byte(">>>123:tok"))
	stdRemark := base64.StdEncoding.EncodeToString([]byte(">>>SSR+Plus"))
	if !strings.Contains(stdObfs, "+") || !strings.Contains(stdProto, "+") || !strings.Contains(stdRemark, "+") {
		t.Fatalf("test fixture did not produce '+' in StdEncoding: %q %q %q", stdObfs, stdProto, stdRemark)
	}
	ssrStdPlus := "ssr://" + base64.StdEncoding.EncodeToString([]byte(
		"198.51.100.20:8388:auth_aes128_md5:aes-128-cfb:tls1.2_ticket_auth:"+base64.StdEncoding.EncodeToString([]byte(">>>pass"))+
			"/?obfsparam="+stdObfs+"&protoparam="+stdProto+"&remarks="+stdRemark,
	))
	repPlus := kernelImporter(Options{}).Import(context.Background(), Request{Kind: KindShareLinks, Content: ssrStdPlus})
	if repPlus.Failed() || len(repPlus.Nodes) != 1 {
		t.Fatalf("SSR standard base64 '+' import failed: invalid=%+v failures=%+v", repPlus.Invalid, repPlus.Failures)
	}
	nPlus := repPlus.Nodes[0]
	if nPlus.Name != ">>>SSR+Plus" || nPlus.Config["obfs-param"] != ">>>cdn.example.com" || nPlus.Config["protocol-param"] != ">>>123:tok" || nPlus.Config["password"] != ">>>pass" {
		t.Fatalf("SSR '+' decoded = name=%q cfg=%+v", nPlus.Name, nPlus.Config)
	}

	// Invalid links fail cleanly without panicking or returning UnsupportedError.
	for _, bad := range []string{
		"socks5://missing-port",
		"socks5://127.0.0.1:99999",
		"ssr://not-valid-base64!!!",
		"ssr://" + base64.RawURLEncoding.EncodeToString([]byte("too:few:fields")),
	} {
		if _, err := parseShareLink(bad); err == nil || errors.Is(err, ErrUnsupportedLink) {
			t.Fatalf("bad link %q => %v, want parse error", bad, err)
		}
	}
}

func TestHTTPProxyShareLinks(t *testing.T) {
	for _, tc := range []struct {
		raw, server, name, user, password, sni string
		port                                   int
		tls                                    bool
	}{
		{"http://user:pass%40word@127.0.0.1:8080#office", "127.0.0.1", "office", "user", "pass@word", "", 8080, false},
		{"https://[::1]?sni=proxy.example#secure", "::1", "secure", "", "", "proxy.example", 443, true},
		{"http://example.org", "example.org", "http-example.org:80", "", "", "", 80, false},
	} {
		node, err := parseShareLink(tc.raw)
		if err != nil {
			t.Fatal(err)
		}
		username, _ := node["username"].(string)
		password, _ := node["password"].(string)
		sni, _ := node["sni"].(string)
		tls, _ := node["tls"].(bool)
		if node["type"] != "http" || node["server"] != tc.server || node["name"] != tc.name || node["port"] != tc.port || username != tc.user || password != tc.password || sni != tc.sni || tls != tc.tls {
			t.Fatalf("unexpected mapping for %s", tc.name)
		}
		report := kernelImporter(Options{}).Import(context.Background(), Request{Kind: KindShareLinks, Content: tc.raw})
		if report.Valid != 1 || len(report.Nodes) != 1 {
			t.Fatalf("kernel rejected share link %s: %v", tc.name, report.Invalid)
		}
	}
	for _, raw := range []string{"http://:8080", "http://host:", "https://host:65536"} {
		if _, err := parseShareLink(raw); err == nil {
			t.Fatalf("accepted malformed proxy %s", raw)
		}
	}
}

// coresA2: P1-B YAML robustness. A null/scalar/mixed proxies list must report
// the bad entries per item without panicking and without dropping siblings.
func TestImportYAMLNullAndScalarEntries(t *testing.T) {
	good := func(name string) string {
		return "  - {name: " + name + ", type: trojan, server: 127.0.0.1, port: 443, password: p}\n"
	}
	cases := []struct {
		name      string
		content   string
		valid     int
		invalid   int
		wantNames []string
		// wantKinds maps invalid index -> expected line (0 = unchecked).
		kindChecks []func(t *testing.T, e InvalidEntry)
	}{
		{
			name:      "null entry",
			content:   "proxies:\n" + good("Good-Null") + "  -\n  - ~\n" + good("Good-After-Null"),
			valid:     2,
			invalid:   2,
			wantNames: []string{"Good-Null", "Good-After-Null"},
		},
		{
			name:      "scalar entries",
			content:   "proxies:\n" + good("Good-Scalar") + "  - just-a-string\n  - 12345\n" + good("Good-After-Scalar"),
			valid:     2,
			invalid:   2,
			wantNames: []string{"Good-Scalar", "Good-After-Scalar"},
		},
		{
			name: "explicit null with typed items mixed",
			content: "proxies:\n" +
				good("A") +
				"  - null\n" +
				"  - scalar-value\n" +
				"  - {name: Bad-Proto, type: definitely-not-a-protocol, server: 127.0.0.1, port: 443}\n" +
				good("B") +
				"  - {name: Bad-Direct, type: direct}\n" +
				good("C"),
			valid:     3,
			invalid:   4,
			wantNames: []string{"A", "B", "C"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("import panicked on %s: %v", tc.name, r)
				}
			}()
			rep := kernelImporter(Options{}).Import(context.Background(), Request{Kind: KindNativeYAML, Content: tc.content})
			if rep.Valid != tc.valid || len(rep.Nodes) != tc.valid {
				t.Fatalf("valid=%d nodes=%+v invalid=%+v failures=%+v", rep.Valid, rep.Nodes, rep.Invalid, rep.Failures)
			}
			if len(rep.Invalid) != tc.invalid {
				t.Fatalf("invalid=%+v want %d", rep.Invalid, tc.invalid)
			}
			if rep.Recognized != tc.valid+tc.invalid {
				t.Fatalf("recognized=%d want %d", rep.Recognized, tc.valid+tc.invalid)
			}
			for _, e := range rep.Invalid {
				if e.Message == "" {
					t.Fatalf("invalid entry lacks redacted message: %+v", e)
				}
			}
			names := make([]string, 0, len(rep.Nodes))
			for _, n := range rep.Nodes {
				names = append(names, n.Name)
			}
			if strings.Join(names, ",") != strings.Join(tc.wantNames, ",") {
				t.Fatalf("sibling nodes = %v, want %v", names, tc.wantNames)
			}
			// Instance ids stay unique so later test results cannot collide.
			ids := map[string]bool{}
			for _, n := range rep.Nodes {
				if ids[n.InstanceID] {
					t.Fatalf("duplicate instance id %q", n.InstanceID)
				}
				ids[n.InstanceID] = true
			}
		})
	}
}

func TestImportYAMLNullEntryLineAndMessage(t *testing.T) {
	content := "proxies:\n  - null\n"
	rep := kernelImporter(Options{}).Import(context.Background(), Request{Kind: KindNativeYAML, Content: content})
	if len(rep.Invalid) != 1 || rep.Invalid[0].Code != CodeContentUnparsable {
		t.Fatalf("invalid = %+v", rep.Invalid)
	}
	if rep.Invalid[0].Line != 2 || !strings.Contains(rep.Invalid[0].Message, "null") {
		t.Fatalf("null entry detail = %+v", rep.Invalid[0])
	}
	if !rep.Failed() || !rep.HasCode(CodeEmptyNodeSet) {
		t.Fatalf("all-invalid report failures = %+v", rep.Failures)
	}
}

// coresA2: P1-C. Redact must remove credentials carried inside base64 payloads,
// userinfo and nested/percent encoded URLs.
func TestRedactionPayloads(t *testing.T) {
	vmessPayload := base64.StdEncoding.EncodeToString([]byte(`{"v":"2","ps":"x","add":"a","port":"443","id":"uuid-secret-0001"}`))
	ssPayload := base64.StdEncoding.EncodeToString([]byte("aes-128-gcm:ss-pass-secret-0002"))
	nested := "url=https%3A%2F%2Fhost%2Fsub%3Ftoken%3Dsecret-value"
	double := "url=https%253A%252F%252Fhost%252Fsub%253Ftoken%253Dsecret-value"
	cases := []struct {
		in      string
		mustNot []string
	}{
		{"fetch vmess://" + vmessPayload + " failed", []string{vmessPayload, "uuid-secret-0001"}},
		{"legacy ss://" + ssPayload + "#SS", []string{ssPayload, "ss-pass-secret-0002"}},
		{"ssr://" + ssPayload, []string{ssPayload}},
		{nested, []string{"secret-value", "token%3Dsecret-value", "token=secret-value"}},
		{"upstream error: " + double + " after 3 retries", []string{"secret-value"}},
		{"trojan://pa%40ss-word@example.com:443", []string{"pa%40ss-word", "pa@ss-word"}},
		{`{"error":{"details":"` + nested + `"}}`, []string{"secret-value"}},
	}
	for _, tc := range cases {
		out := Redact(tc.in)
		for _, s := range tc.mustNot {
			if strings.Contains(out, s) {
				t.Fatalf("Redact(%q) = %q leaks %q", tc.in, out, s)
			}
		}
	}
	t.Logf("Redact(vmess payload) = %s", Redact("fetch vmess://"+vmessPayload+" failed"))
	t.Logf("Redact(nested url) = %s", Redact(nested))
	t.Logf("Redact(double encoded) = %s", Redact(double))
}

func TestSubStoreErrorDetailsRedacted(t *testing.T) {
	vmessPayload := base64.StdEncoding.EncodeToString([]byte(`{"v":"2","id":"uuid-secret-0001","add":"h"}`))
	details := "fetch failed for vmess://" + vmessPayload + " via url=https%3A%2F%2Fhost%2Fsub%3Ftoken%3Dsecret-value"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		out, _ := json.Marshal(map[string]any{
			"status": "failed",
			"error":  map[string]any{"code": "UPSTREAM", "message": "upstream exploded", "details": details},
		})
		_, _ = w.Write(out)
	}))
	defer srv.Close()

	rep := kernelImporter(Options{SubStore: NewSubStoreConfig(srv.URL)}).Import(context.Background(), Request{
		Kind: KindSubscriptionURL, URL: "https://airport.example/sub",
	})
	if !rep.HasCode(CodeSubStoreResponse) || len(rep.Failures) == 0 {
		t.Fatalf("failures = %+v", rep.Failures)
	}
	msg := rep.Failures[0].Message
	for _, secret := range []string{vmessPayload, "uuid-secret-0001", "secret-value", "token%3D", "token="} {
		if strings.Contains(msg, secret) {
			t.Fatalf("Failure.Message leaks %q: %q", secret, msg)
		}
	}
	if !strings.Contains(msg, "upstream exploded") || !strings.Contains(msg, "HTTP 502") {
		t.Fatalf("diagnostic lost: %q", msg)
	}
	t.Logf("Failure.Message = %q", msg)

	// The "status: failed" envelope on a 200 response reaches the same field.
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out, _ := json.Marshal(map[string]any{
			"status": "failed",
			"error":  map[string]any{"code": "X", "message": "bad", "details": details},
		})
		_, _ = w.Write(out)
	}))
	defer ok.Close()
	rep = kernelImporter(Options{SubStore: NewSubStoreConfig(ok.URL)}).Import(context.Background(), Request{
		Kind: KindSubscriptionURL, URL: "https://airport.example/sub",
	})
	if !rep.HasCode(CodeSubStoreResponse) {
		t.Fatalf("failures = %+v", rep.Failures)
	}
	for _, f := range rep.Failures {
		if strings.Contains(f.Message, "secret-value") || strings.Contains(f.Message, vmessPayload) {
			t.Fatalf("envelope failure leaks: %q", f.Message)
		}
	}
}

// coresA2: P2 SIP002 trailing slash and vmess transport fields in native
// share-link fallback.
func TestShareLinkSIP002TrailingSlash(t *testing.T) {
	user := base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:secret"))
	content := "ss://" + user + "@127.0.0.1:8388/?plugin=obfs-local%3Bobfs%3Dhttp%3Bobfs-host%3Dexample.com#SS-SIP002\n"
	rep := kernelImporter(Options{}).Import(context.Background(), Request{Kind: KindShareLinks, Content: content})
	if rep.Valid != 1 || len(rep.Invalid) != 0 {
		t.Fatalf("valid=%d invalid=%+v failures=%+v", rep.Valid, rep.Invalid, rep.Failures)
	}
	n := rep.Nodes[0]
	if n.Name != "SS-SIP002" || n.Port != 8388 || n.Protocol != "ss" {
		t.Fatalf("node = %+v", n)
	}
	if n.Config["plugin"] != "obfs" || n.Config["plugin-opts"].(map[string]any)["mode"] != "http" {
		t.Fatalf("plugin = %#v", n.Config)
	}
}

func TestVMessLinkTransportFields(t *testing.T) {
	obj := map[string]any{
		"v": "2", "ps": "VM-X", "add": "127.0.0.1", "port": "443",
		"id": "11111111-1111-1111-1111-111111111111", "aid": "0", "scy": "auto",
		"net": "ws", "type": "none", "host": "cdn.example.com", "path": "/ws", "tls": "tls",
		"allowInsecure": true, "ed": 2048, "packetEncoding": "packet",
	}
	raw, _ := json.Marshal(obj)
	link := "vmess://" + base64.StdEncoding.EncodeToString(raw)
	cfg, err := parseShareLink(link)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg["skip-cert-verify"] != true {
		t.Fatalf("allowInsecure lost: %#v", cfg)
	}
	if cfg["packet-encoding"] != "packet" {
		t.Fatalf("packetEncoding lost: %#v", cfg)
	}
	ws := cfg["ws-opts"].(map[string]any)
	if ws["max-early-data"] != 2048 || ws["path"] != "/ws" {
		t.Fatalf("ed/ws lost: %#v", ws)
	}

	_, err = parseShareLink("wireguard://peer@127.0.0.1:51820#WG")
	var ue *UnsupportedError
	if err == nil || !errors.As(err, &ue) {
		t.Fatalf("wireguard => %v", err)
	}
	t.Logf("unsupported scheme = %q", Redact(err.Error()))
}

func TestImportUnsupportedOnlyReportsUserInput(t *testing.T) {
	content := "wireguard://peer@127.0.0.1:51820#WG\n"
	rep := kernelImporter(Options{}).Import(context.Background(), Request{Kind: KindShareLinks, Content: content})
	if !rep.HasCode(CodeProtocolUnsupported) || !rep.HasCode(CodeEmptyNodeSet) {
		t.Fatalf("failures = %+v", rep.Failures)
	}
	for _, f := range rep.Failures {
		if f.Owner != model.OwnerInput {
			t.Fatalf("failure owner = %q (%s)", f.Owner, f.Code)
		}
	}
}

func TestImportExtendedFilterRegexAndProtocol(t *testing.T) {
	yamlDoc := `proxies:
  - {name: "JP-01", type: trojan, server: 127.0.0.1, port: 443, password: x}
  - {name: "JP-02", type: ss, server: 127.0.0.1, port: 8388, cipher: aes-128-gcm, password: y}
  - {name: "SG-01", type: trojan, server: 127.0.0.1, port: 443, password: z}
  - {name: "US-01", type: trojan, server: 127.0.0.1, port: 443, password: w}
`
	rep := kernelImporter(Options{
		Filter: model.Filter{
			IncludeRegex: `^(JP|SG)-\d+$`,
			ExcludeRegex: `^SG-`,
			Protocols:    []string{"trojan"},
		},
	}).Import(context.Background(), Request{Kind: KindNativeYAML, Content: yamlDoc})
	if rep.Failed() || rep.Valid != 4 || rep.Filtered != 1 || rep.Nodes[0].Name != "JP-01" {
		t.Fatalf("extended filter rep = valid:%d filtered:%d nodes:%+v failures:%+v", rep.Valid, rep.Filtered, rep.Nodes, rep.Failures)
	}

	// Invalid regex is rejected immediately with CodeInvalidFilter.
	bad := kernelImporter(Options{
		Filter: model.Filter{IncludeRegex: "[unclosed"},
	}).Import(context.Background(), Request{Kind: KindNativeYAML, Content: yamlDoc})
	if !bad.Failed() || !bad.HasCode(CodeInvalidFilter) || bad.Recognized != 0 {
		t.Fatalf("invalid regex rep = %+v", bad)
	}
}
