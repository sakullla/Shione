package compat

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestSlaveOptionSupportsFullMatrixCoverage(t *testing.T) {
	empty := Configs{}
	full := Configs{
		ApiVersion:  3,
		PingAddress: "https://www.gstatic.com/generate_204",
		DownloadURL: "https://example.org/10mb",
		UploadURL:   "https://example.org/__up",
		STUNURL:     "udp://stun.l.google.com:19302",
	}
	v2 := full
	v2.ApiVersion = 2

	// Always supported regardless of option fields.
	always := []string{
		engine.ItemNodeEntry, engine.ItemExitIP, engine.ItemExitV4, engine.ItemExitV6,
		engine.ServiceNetflix, engine.ServiceYouTube, engine.ServiceDisney,
		engine.ServiceChatGPT, engine.ServiceOpenAI, engine.ServiceClaude,
		engine.ServiceCopilot, engine.ServiceSpotify, engine.ServiceTikTok,
		engine.ServiceViu, engine.ServiceBilibili, engine.ServiceWiki,
		engine.ItemIPRisk, engine.ItemSSH22, engine.ItemDNSRegion,
		model.CustomProbeItemPrefix + "my_probe",
		"script.custom_js",
	}
	for _, id := range always {
		if !SlaveOptionSupports(empty, id) {
			t.Errorf("SlaveOptionSupports(empty, %q) = false, want true", id)
		}
		if !SlaveOptionSupports(full, id) {
			t.Errorf("SlaveOptionSupports(full, %q) = false, want true", id)
		}
	}

	// Explicitly unsupported on MiaoSpeed slaves.
	never := []string{engine.ItemKernel, engine.ItemEntryIP, engine.ItemSpeedTLSVerify, "unknown.item"}
	for _, id := range never {
		if SlaveOptionSupports(full, id) {
			t.Errorf("SlaveOptionSupports(full, %q) = true, want false", id)
		}
	}

	// Option-gated matrices.
	gated := []struct {
		id   string
		opt  Configs
		want bool
	}{
		{engine.ItemTCPPing, empty, false},
		{engine.ItemTCPPing, full, true},
		{engine.ItemHTTP, empty, false},
		{engine.ItemHTTP, full, true},
		{engine.ItemPacketLoss, empty, false},
		{engine.ItemPacketLoss, full, true},
		{engine.ItemDownload, empty, false},
		{engine.ItemDownload, full, true},
		{engine.ItemSpeedHijack, empty, false},
		{engine.ItemSpeedHijack, full, true},
		{engine.ItemUpload, empty, false},
		{engine.ItemUpload, v2, false},
		{engine.ItemUpload, full, true},
		{engine.ItemUDP, empty, false},
		{engine.ItemUDP, full, true},
	}
	for _, tc := range gated {
		if got := SlaveOptionSupports(tc.opt, tc.id); got != tc.want {
			t.Errorf("SlaveOptionSupports(%q) = %v, want %v", tc.id, got, tc.want)
		}
	}
}

func TestSlaveClientNativeMatricesAndKoipyParams(t *testing.T) {
	var (
		mu     sync.Mutex
		gotReq Request
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		var req Request
		if err := wsjson.Read(r.Context(), conn, &req); err != nil {
			return
		}
		mu.Lock()
		gotReq = req
		mu.Unlock()

		hijacked := true
		slot := EntrySlot{
			ProxyInfo: ProxyInfo{Name: req.Nodes[0].Name, Type: "ss"},
			Matrices: []MatrixResponse{
				{Type: MatrixPerSecondSpeed, Payload: mustJSON(perSecondSpeed{Average: 12_500_000, Max: 15_000_000, Speeds: []uint64{10_000_000, 15_000_000}})},
				{Type: MatrixPerSecondUpload, Payload: mustJSON(perSecondSpeed{Average: 6_250_000, Max: 7_500_000, Speeds: []uint64{6_250_000}})},
				{Type: MatrixRTTPing, Payload: mustJSON(valueUint16{Value: 45})},
				{Type: MatrixMaxRTTPing, Payload: mustJSON(valueUint16{Value: 62})},
				{Type: MatrixSDRTT, Payload: mustJSON(valueFloat{Value: 4.5})},
				{Type: MatrixTotalRTTPing, Payload: mustJSON(totalValues{Values: []uint16{40, 45, 62}})},
				{Type: MatrixHTTPPing, Payload: mustJSON(valueUint16{Value: 88})},
				{Type: MatrixHTTPCode, Payload: mustJSON(statusCodes{Values: []int{204}})},
				{Type: MatrixMaxHTTPPing, Payload: mustJSON(valueUint16{Value: 95})},
				{Type: MatrixSDHTTP, Payload: mustJSON(valueFloat{Value: 3.1})},
				{Type: MatrixTotalHTTPPing, Payload: mustJSON(totalValues{Values: []uint16{81, 88, 95}})},
				{Type: MatrixPacketLoss, Payload: mustJSON(valueFloat{Value: 12.5})},
				{Type: MatrixUDPType, Payload: mustJSON(valueString{Value: "FullCone"})},
				{Type: MatrixHijack, Payload: mustJSON(hijackResult{SpeedIP: "203.0.113.10", RealIP: "198.51.100.5", Hijacked: &hijacked})},
				{Type: MatrixInboundGeoIP, Payload: mustJSON(geoResult{
					Domain:    "edge.example.com",
					MainStack: &geoInfo{IP: "198.51.100.9", CountryCode: "SG", ASN: 13335, ASNOrg: "Cloudflare", StackType: "IPv4"},
					IPv4Stack: []*geoInfo{{IP: "198.51.100.9", CountryCode: "SG", ASN: 13335, ASNOrg: "Cloudflare", StackType: "IPv4"}},
					IPv6Stack: []*geoInfo{{IP: "2001:db8::9", CountryCode: "SG", ASN: 13335, ASNOrg: "Cloudflare", StackType: "IPv6"}},
				})},
				{Type: MatrixOutboundGeoIP, Payload: mustJSON(geoResult{
					MainStack: &geoInfo{IP: "203.0.113.7", Country: "United States", CountryCode: "US", ASN: 15169, ASNOrg: "Google LLC", ISP: "Google", StackType: "IPv4"},
					IPv4Stack: []*geoInfo{{IP: "203.0.113.7", Country: "United States", CountryCode: "US", ASN: 15169, ASNOrg: "Google LLC", ISP: "Google", StackType: "IPv4"}},
					IPv6Stack: []*geoInfo{{IP: "2001:db8:1::7", Country: "Japan", CountryCode: "JP", ASN: 2497, ASNOrg: "IIJ", ISP: "IIJ", StackType: "IPv6"}},
				})},
			},
		}
		_ = wsjson.Write(r.Context(), conn, Response{
			ID:               req.Basics.ID,
			MiaoSpeedVersion: "4.8.0-upstream",
			Result:           &TaskResult{Request: req, Results: []EntrySlot{slot}},
		})
	}))
	defer srv.Close()

	client, err := NewSlaveClient(Slave{
		ID:      "ms-r1",
		Address: strings.TrimPrefix(srv.URL, "http://"),
		Path:    "/ws",
		Token:   fixtureToken,
		Option: Configs{
			ApiVersion:  3,
			PingAddress: "https://www.gstatic.com/generate_204",
			DownloadURL: "https://example.org/dl",
			UploadURL:   "https://example.org/ul",
			STUNURL:     "udp://stun.l.google.com:19302",
		},
	}, "123")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	selected := []string{
		engine.ItemDownload, engine.ItemUpload, engine.ItemTCPPing, engine.ItemHTTP,
		engine.ItemPacketLoss, engine.ItemUDP, engine.ItemSpeedHijack,
		engine.ItemNodeEntry, engine.ItemExitIP, engine.ItemExitV4, engine.ItemExitV6,
		engine.ItemKernel, // unsupported -> StatusUnsupported
	}
	req := worker.ExecRequest{
		TaskID:    "task-r1",
		BackendID: "koipy-r1",
		Attempt:   1,
		Nodes:     []model.ProxyNode{{InstanceID: "n1", Config: map[string]any{"name": "n1", "type": "ss", "server": "1.1.1.1", "port": 443}}},
		Selection: selectionForIDs(selected...),
	}
	res, err := client.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run failed: %v", err)
	}

	// Verify koipy-aligned MatrixEntry.Params and deduplicated GEOIP_OUTBOUND.
	mu.Lock()
	matrices := gotReq.Options.Matrices
	mu.Unlock()
	paramsByType := map[string]string{}
	countByType := map[string]int{}
	for _, m := range matrices {
		paramsByType[m.Type] = m.Params
		countByType[m.Type]++
	}
	for _, wantZero := range []string{MatrixPerSecondSpeed, MatrixPerSecondUpload, MatrixUDPType} {
		if paramsByType[wantZero] != "0" {
			t.Errorf("matrix %s Params = %q, want \"0\"", wantZero, paramsByType[wantZero])
		}
	}
	if countByType[MatrixOutboundGeoIP] != 1 {
		t.Errorf("GEOIP_OUTBOUND count = %d, want 1 (deduplicated across exit_ip/v4/v6)", countByType[MatrixOutboundGeoIP])
	}
	for _, comp := range []string{MatrixHTTPCode, MatrixMaxRTTPing, MatrixSDRTT, MatrixTotalRTTPing, MatrixMaxHTTPPing, MatrixSDHTTP, MatrixTotalHTTPPing} {
		if countByType[comp] != 1 {
			t.Errorf("missing companion matrix %s", comp)
		}
	}

	byItem := map[string]model.Measurement{}
	for _, m := range res.Measurements {
		byItem[m.ItemID] = m
	}

	if m := byItem[engine.ItemTCPPing]; m.Status != model.StatusSuccess || m.Value != 45 || m.Stats == nil || m.Stats.Max != 62 || m.Stats.StdDev != 4.5 || len(m.Samples) != 3 {
		t.Errorf("TCP ping measurement = %+v", m)
	}
	if m := byItem[engine.ItemHTTP]; m.Status != model.StatusSuccess || m.Value != 88 || m.Text != "204" || m.Stats == nil || m.Stats.Max != 95 {
		t.Errorf("HTTP measurement = %+v", m)
	}
	if m := byItem[engine.ItemPacketLoss]; m.Status != model.StatusSuccess || m.Value != 12.5 {
		t.Errorf("Packet loss measurement = %+v", m)
	}
	if m := byItem[engine.ItemUDP]; m.Status != model.StatusSuccess || m.NATType != model.NATFullCone || m.Text != "Full Cone" {
		t.Errorf("UDP measurement = %+v", m)
	}
	if m := byItem[engine.ItemSpeedHijack]; m.Status != model.StatusSuccess || m.Value != 1 || !strings.Contains(m.Message, "203.0.113.10") {
		t.Errorf("Hijack measurement = %+v", m)
	}
	if m := byItem[engine.ItemNodeEntry]; m.Status != model.StatusSuccess || m.Text != "198.51.100.9 2001:db8::9" || len(m.Entries) != 2 || m.Network == nil || m.Network.ASN != 13335 {
		t.Errorf("NodeEntry measurement = %+v", m)
	}
	if m := byItem[engine.ItemExitIP]; m.Status != model.StatusSuccess || m.Text != "ExitIP: 203.0.113.7 Location: US" || m.Network == nil || m.Network.ASN != 15169 || !strings.Contains(m.Message, "asn=AS15169") {
		t.Errorf("ExitIP measurement = %+v", m)
	}
	if m := byItem[engine.ItemExitV4]; m.Status != model.StatusSuccess || m.Text != "ExitIP: 203.0.113.7 Location: US" {
		t.Errorf("ExitV4 measurement = %+v", m)
	}
	if m := byItem[engine.ItemExitV6]; m.Status != model.StatusSuccess || m.Text != "ExitIP: 2001:db8:1::7 Location: JP" || m.Network == nil || m.Network.ASN != 2497 {
		t.Errorf("ExitV6 measurement = %+v", m)
	}
	if m := byItem[engine.ItemKernel]; m.Status != model.StatusUnsupported {
		t.Errorf("Kernel status = %q, want unsupported", m.Status)
	}
	if client.Version() != "4.8.0-upstream" {
		t.Errorf("client.Version() = %q, want 4.8.0-upstream", client.Version())
	}
}

type sshBannerPath struct {
	stubPath
}

func (p *sshBannerPath) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if strings.HasSuffix(address, ":22") {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			var buf [128]byte
			_, _ = server.Read(buf[:])
			_, _ = server.Write([]byte("SSH-2.0-OpenSSH_9.6\r\n"))
		}()
		return client, nil
	}
	return p.stubPath.DialContext(ctx, network, address)
}

func TestScriptBridgeEndToEndThroughCompatServer(t *testing.T) {
	t.Setenv("SHIONE_OPENAI_PROBE_KEY", "sk-super-secret-host-key-do-not-leak")

	prober := &stubProber{
		handler: func(req engine.FetchRequest) (engine.FetchResult, error) {
			u := req.URL
			switch {
			case strings.Contains(u, "netflix.com/title/81280792"):
				return engine.FetchResult{StatusCode: 200, Body: `{"countryCode":"JP"}`, FinalURL: u}, nil
			case strings.Contains(u, "youtube.com/premium"):
				return engine.FetchResult{StatusCode: 200, Body: `YouTube Premium "GL":"US"`, FinalURL: u}, nil
			case strings.Contains(u, "disneyplus.com"):
				return engine.FetchResult{StatusCode: 200, Body: `Disney+`, FinalURL: "https://www.disneyplus.com/en-sg"}, nil
			case strings.Contains(u, "chatgpt.com/cdn-cgi/trace"):
				return engine.FetchResult{StatusCode: 200, Body: "ip=1.2.3.4\nloc=US\n", FinalURL: u}, nil
			case strings.Contains(u, "chatgpt.com"):
				return engine.FetchResult{StatusCode: 200, Body: "ChatGPT", FinalURL: u}, nil
			case strings.Contains(u, "api.openai.com/cdn-cgi/trace"):
				return engine.FetchResult{StatusCode: 200, Body: "loc=JP\n", FinalURL: u}, nil
			case strings.Contains(u, "api.openai.com/v1/models"):
				return engine.FetchResult{StatusCode: 401, Body: `{"error":{"code":"invalid_api_key"}}`, FinalURL: u}, nil
			case strings.Contains(u, "claude.ai/cdn-cgi/trace"):
				return engine.FetchResult{StatusCode: 200, Body: "loc=GB\n", FinalURL: u}, nil
			case strings.Contains(u, "claude.ai/login"):
				return engine.FetchResult{StatusCode: 200, Body: "Claude", FinalURL: u}, nil
			case strings.Contains(u, "copilot.microsoft.com"):
				return engine.FetchResult{StatusCode: 200, Body: `RevIpCC="US"`, FinalURL: u}, nil
			case strings.Contains(u, "spotify.com"):
				return engine.FetchResult{StatusCode: 200, Body: `{"geoCountry":"DE"}`, FinalURL: "https://www.spotify.com/de-en/"}, nil
			case strings.Contains(u, "tiktok.com"):
				return engine.FetchResult{StatusCode: 200, Body: `"region":"TW"`, FinalURL: u}, nil
			case strings.Contains(u, "viu.com"):
				return engine.FetchResult{StatusCode: 200, Body: "Viu", FinalURL: "https://www.viu.com/ott/hk/en"}, nil
			case strings.Contains(u, "api.bilibili.com"):
				return engine.FetchResult{StatusCode: 200, Body: `{"code":0}`, FinalURL: u}, nil
			case strings.Contains(u, "wikipedia.org"):
				return engine.FetchResult{StatusCode: 200, Body: `{"extract":"Go is a statically typed language."}`, FinalURL: u}, nil
			case strings.Contains(u, "my.ippure.com"):
				return engine.FetchResult{StatusCode: 200, Body: `{"fraudScore":15,"isResidential":true,"isBroadcast":false}`, FinalURL: u}, nil
			case strings.Contains(u, "edns.ip-api.com"):
				return engine.FetchResult{StatusCode: 200, Body: `{"dns":{"ip":"1.1.1.1","geo":"United States - Cloudflare"}}`, FinalURL: u}, nil
			case strings.Contains(u, "custom.example.test/check"):
				return engine.FetchResult{StatusCode: 200, Body: `{"unlocked":true,"cc":"KR"}`, Header: map[string]string{"X-Region": "KR"}, FinalURL: u}, nil
			case strings.Contains(u, "export.example.test/ping"):
				return engine.FetchResult{StatusCode: 200, Body: "pong", FinalURL: u}, nil
			default:
				return engine.FetchResult{StatusCode: 404, Body: "not found", FinalURL: u}, nil
			}
		},
	}

	exec := NewEngineExecutor(EngineExecutorOptions{
		BackendID: "compat-bridge",
		Paths:     &stubPaths{path: &sshBannerPath{}},
		Prober:    prober,
	})
	srv := httptest.NewServer(testServer(t, Config{Executor: exec, MaxConcurrentNodes: 2}))
	defer srv.Close()

	client, err := NewSlaveClient(Slave{
		ID:      "bridge-ms",
		Address: strings.TrimPrefix(srv.URL, "http://"),
		Path:    "/miaospeed",
		Token:   fixtureToken,
		Option:  Configs{ApiVersion: 3},
	}, "123")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	customProbe := model.CustomProbe{
		ID:          "my_stream",
		Name:        "My Stream",
		Enabled:     true,
		URL:         "https://custom.example.test/check",
		Full:        model.ProbeMatch{StatusCodes: []int{200}, BodyRegex: `(?i)"unlocked"\s*:\s*true`},
		RegionRegex: `"cc":"([A-Z]{2})"`,
	}
	msScript := engine.ScriptSource{
		Script: model.Script{
			ID: "ms1", Name: "MiaoSpeed JS", Version: "1", Kind: model.ScriptCustom,
			Format: model.ScriptFormatMiaoSpeed, Enabled: true, ItemID: "script.ms_demo",
		},
		Source: `function handler() { return { text: "解锁 JP", color: "#ffffff", background: "#22c55e" }; }`,
	}
	shioneScript := engine.ScriptSource{
		Script: model.Script{
			ID: "sh1", Name: "Shione Export JS", Version: "1", Kind: model.ScriptCustom,
			Format: model.ScriptFormatShione, Enabled: true, ItemID: "script.shione_demo",
		},
		Source: `
function fetch(url, opts) { return __request(url, (opts && opts.method) || "GET", (opts && opts.headers) || {}, "", 0); }
function Export(ctx) {
  var r = fetch("https://export.example.test/ping", { method: "GET" });
  if (!r || r.status !== 200) return { success: false, text: "bad" };
  return { success: true, text: "export-ok:" + r.body, value: 42 };
}`,
	}

	// Ensure OpenAI bridge script never leaks host env secrets.
	if strings.Contains(builtinServiceBridgeJS(engine.ServiceOpenAI), "sk-super-secret") {
		t.Fatal("OpenAI bridge script leaked SHIONE_OPENAI_PROBE_KEY!")
	}

	items := []string{
		engine.ServiceNetflix, engine.ServiceYouTube, engine.ServiceDisney,
		engine.ServiceChatGPT, engine.ServiceOpenAI, engine.ServiceClaude,
		engine.ServiceCopilot, engine.ServiceSpotify, engine.ServiceTikTok,
		engine.ServiceViu, engine.ServiceBilibili, engine.ServiceWiki,
		engine.ItemIPRisk, engine.ItemSSH22, engine.ItemDNSRegion,
		customProbe.ItemID(), msScript.Script.ItemID, shioneScript.Script.ItemID,
	}
	sel := selectionForIDs(items...)
	req := worker.ExecRequest{
		TaskID:       "task-bridge",
		BackendID:    "koipy-bridge",
		Attempt:      1,
		Nodes:        []model.ProxyNode{{InstanceID: "node-a", Config: map[string]any{"name": "node-a", "type": "ss", "server": "127.0.0.1", "port": 1080}}},
		Selection:    sel,
		CustomProbes: []model.CustomProbe{customProbe},
		Scripts:      []engine.ScriptSource{msScript, shioneScript},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := client.Run(ctx, req)
	if err != nil {
		t.Fatalf("bridge Run failed: %v", err)
	}
	if res.Failure != nil {
		t.Fatalf("unexpected backend failure: %+v", res.Failure)
	}

	byItem := map[string]model.Measurement{}
	for _, m := range res.Measurements {
		byItem[m.ItemID] = m
	}

	// Verify all 12 service.* items succeeded and pass model.ReviewServiceEvidence!
	for _, svc := range []string{
		engine.ServiceNetflix, engine.ServiceYouTube, engine.ServiceDisney,
		engine.ServiceChatGPT, engine.ServiceOpenAI, engine.ServiceClaude,
		engine.ServiceCopilot, engine.ServiceSpotify, engine.ServiceTikTok,
		engine.ServiceViu, engine.ServiceBilibili, engine.ServiceWiki,
	} {
		m := byItem[svc]
		if m.Status != model.StatusSuccess {
			t.Errorf("%s: status = %q, text = %q, msg = %q, want success", svc, m.Status, m.Text, m.Message)
			continue
		}
		reviewed := m
		model.ReviewServiceEvidence(&reviewed)
		if reviewed.Status != model.StatusSuccess {
			t.Errorf("%s failed ReviewServiceEvidence (evidence=%q): %+v", svc, m.Evidence, reviewed)
		}
	}
	if got := byItem[engine.ServiceNetflix].ServiceRegion; got != "JP" {
		t.Errorf("Netflix region = %q, want JP", got)
	}

	// Verify auxiliary network items.
	if m := byItem[engine.ItemIPRisk]; m.Status != model.StatusSuccess || !m.HasValue || m.Value != 15 || m.IPQuality == nil || m.IPQuality.IPType != "residential" {
		t.Errorf("IPRisk measurement = %+v", m)
	}
	if m := byItem[engine.ItemSSH22]; m.Status != model.StatusSuccess || !m.HasValue || m.Value != 1 {
		t.Errorf("SSH22 measurement = %+v", m)
	}
	if m := byItem[engine.ItemDNSRegion]; m.Status != model.StatusSuccess || !strings.Contains(m.Text, "Cloudflare") {
		t.Errorf("DNSRegion measurement = %+v", m)
	}

	// Verify custom.* probe.
	if m := byItem[customProbe.ItemID()]; m.Status != model.StatusSuccess || m.ServiceRegion != "KR" || m.Evidence != "http_probe_custom" {
		t.Errorf("CustomProbe measurement = %+v", m)
	} else {
		reviewed := m
		model.ReviewServiceEvidence(&reviewed)
		if reviewed.Status != model.StatusSuccess {
			t.Errorf("CustomProbe failed ReviewServiceEvidence: %+v", reviewed)
		}
	}

	// Verify user script.* (both MiaoSpeed handler() and Shione Export() formats).
	if m := byItem[msScript.Script.ItemID]; m.Status != model.StatusSuccess || m.Text != "解锁 JP" || m.ScriptColor != "#ffffff" || m.ScriptBackground != "#22c55e" {
		t.Errorf("MiaoSpeed user script measurement = %+v", m)
	}
	if m := byItem[shioneScript.Script.ItemID]; m.Status != model.StatusSuccess || m.Text != "export-ok:pong" || !m.HasValue || m.Value != 42 {
		t.Errorf("Shione Export user script measurement = %+v", m)
	}
	if len(res.ScriptRuns) != len(items) {
		t.Errorf("ScriptRuns count = %d, want %d", len(res.ScriptRuns), len(items))
	}
}

func TestPacketLossEmptyJSONIsUnknownAndBridgeScriptIDsAreCollisionFree(t *testing.T) {
	base := model.Measurement{ItemID: engine.ItemPacketLoss, Status: model.StatusFailed}

	// Empty JSON object '{}' must decode as StatusUnknown, NOT 0% loss.
	emptyRes := decodePacketLossMatrix(base, func(typ string) (MatrixResponse, bool) {
		return MatrixResponse{Type: MatrixPacketLoss, Payload: `{}`}, true
	})
	if emptyRes.Status != model.StatusUnknown || emptyRes.HasValue {
		t.Fatalf("empty packet loss JSON = %+v, want StatusUnknown with HasValue=false", emptyRes)
	}

	// Explicit {"Value":0} must decode as 0% packet loss (StatusSuccess).
	zeroRes := decodePacketLossMatrix(base, func(typ string) (MatrixResponse, bool) {
		return MatrixResponse{Type: MatrixPacketLoss, Payload: `{"Value":0}`}, true
	})
	if zeroRes.Status != model.StatusSuccess || !zeroRes.HasValue || zeroRes.Value != 0 {
		t.Fatalf("zero packet loss JSON = %+v, want StatusSuccess with Value=0", zeroRes)
	}

	// Distinct item IDs differing only by '-' vs '_' must produce distinct script IDs.
	idA := bridgeScriptID(model.CustomProbeItemPrefix + "my-probe")
	idB := bridgeScriptID(model.CustomProbeItemPrefix + "my_probe")
	if idA == idB {
		t.Fatalf("bridgeScriptID collided for '-' vs '_': %q == %q", idA, idB)
	}
}

func TestCustomProbeBridgeSteamCurrencyBahamutAndUpgradedPresetsParity(t *testing.T) {
	presetByID := map[string]model.CustomProbe{}
	for _, pack := range engine.ProbePresetPacks() {
		for _, p := range pack.Probes {
			presetByID[p.ID] = p.Normalized()
		}
	}

	runBridgeScenario := func(t *testing.T, probes []model.CustomProbe, handler func(req engine.FetchRequest) (engine.FetchResult, error)) map[string]model.Measurement {
		t.Helper()
		exec := NewEngineExecutor(EngineExecutorOptions{
			BackendID: "compat-bridge-parity",
			Paths:     &stubPaths{path: &stubPath{}},
			Prober:    &stubProber{handler: handler},
		})
		srv := httptest.NewServer(testServer(t, Config{Executor: exec, MaxConcurrentNodes: 2}))
		defer srv.Close()

		client, err := NewSlaveClient(Slave{
			ID:      "bridge-ms-parity",
			Address: strings.TrimPrefix(srv.URL, "http://"),
			Path:    "/miaospeed",
			Token:   fixtureToken,
			Option:  Configs{ApiVersion: 3},
		}, "123")
		if err != nil {
			t.Fatal(err)
		}
		defer client.Close()

		items := make([]string, 0, len(probes))
		for _, p := range probes {
			items = append(items, p.ItemID())
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := client.Run(ctx, worker.ExecRequest{
			TaskID:       "task-bridge-parity",
			BackendID:    "koipy-parity",
			Attempt:      1,
			Nodes:        []model.ProxyNode{{InstanceID: "n1", Config: map[string]any{"name": "n1", "type": "ss", "server": "127.0.0.1", "port": 1080}}},
			Selection:    selectionForIDs(items...),
			CustomProbes: probes,
		})
		if err != nil {
			t.Fatalf("bridge Run failed: %v", err)
		}
		if res.Failure != nil {
			t.Fatalf("unexpected backend failure: %+v", res.Failure)
		}
		byItem := make(map[string]model.Measurement, len(res.Measurements))
		for _, m := range res.Measurements {
			byItem[m.ItemID] = m
		}
		return byItem
	}

	// Scenario 1: steam_currency <meta> EUR + bahamut_anime unlocked + multi-group custom probe
	multiGroupProbe := model.CustomProbe{
		ID:          "multi_group_region",
		Name:        "Multi Group",
		Enabled:     true,
		URL:         "https://multi.example.test/check",
		Full:        model.ProbeMatch{StatusCodes: []int{200}, BodyRegex: `ok`},
		RegionRegex: `(?:"cc":"([A-Z]{2})"|content="([A-Z]{2})")`,
	}
	probes1 := []model.CustomProbe{presetByID["steam_currency"], presetByID["bahamut_anime"], multiGroupProbe}
	got1 := runBridgeScenario(t, probes1, func(req engine.FetchRequest) (engine.FetchResult, error) {
		switch {
		case strings.Contains(req.URL, "store.steampowered.com"):
			return engine.FetchResult{StatusCode: 200, FinalURL: req.URL, Body: `<meta itemprop="priceCurrency" content="EUR">`}, nil
		case strings.Contains(req.URL, "ani.gamer.com.tw"):
			return engine.FetchResult{StatusCode: 200, FinalURL: req.URL, Body: `{"animeSn":38832}`}, nil
		case strings.Contains(req.URL, "multi.example.test"):
			return engine.FetchResult{StatusCode: 200, FinalURL: req.URL, Body: `ok <meta content="SG">`}, nil
		default:
			return engine.FetchResult{StatusCode: 404, FinalURL: req.URL}, nil
		}
	})

	steamMeta := got1[presetByID["steam_currency"].ItemID()]
	if steamMeta.Status != model.StatusSuccess || steamMeta.ServiceRegion != "EUR" || steamMeta.RegionSource != "商店货币" {
		t.Fatalf("steam_currency <meta> via bridge = %+v, want success/EUR/商店货币", steamMeta)
	}
	if !strings.Contains(steamMeta.Text, "欧元区 (EUR)") || steamMeta.UnlockSummaryLang(model.ReportLangEN) != "Unlocked 🇪🇺 EUR" {
		t.Fatalf("steam_currency <meta> formatting text=%q en=%q", steamMeta.Text, steamMeta.UnlockSummaryLang(model.ReportLangEN))
	}

	bahaOK := got1[presetByID["bahamut_anime"].ItemID()]
	if bahaOK.Status != model.StatusSuccess || bahaOK.ServiceRegion != "TW" || bahaOK.RegionSource != "自定义探测" {
		t.Fatalf("bahamut_anime unlocked via bridge = %+v, want success/TW/自定义探测", bahaOK)
	}

	multi := got1[multiGroupProbe.ItemID()]
	if multi.Status != model.StatusSuccess || multi.ServiceRegion != "SG" {
		t.Fatalf("multi_group_region capture group 2 via bridge = %+v, want success/SG", multi)
	}

	// Scenario 2: bahamut_anime geo-blocked must NOT stamp TW region; adversarial presets must NOT report Full
	probes2 := []model.CustomProbe{
		presetByID["bahamut_anime"],
		presetByID["hbo_max"],
		presetByID["perplexity"],
		presetByID["sora"],
		presetByID["google_gemini"],
	}
	got2 := runBridgeScenario(t, probes2, func(req engine.FetchRequest) (engine.FetchResult, error) {
		switch {
		case strings.Contains(req.URL, "ani.gamer.com.tw"):
			return engine.FetchResult{StatusCode: 200, FinalURL: req.URL, Body: `{"error":{"code":1001,"message":"此影片僅限台灣地區觀看"}}`}, nil
		case strings.Contains(req.URL, "max.com"):
			return engine.FetchResult{StatusCode: 200, FinalURL: req.URL, Body: `<html><link rel="canonical" href="https://www.max.com/"><p>Max isn’t available in your region yet</p></html>`}, nil
		case strings.Contains(req.URL, "perplexity.ai"):
			return engine.FetchResult{StatusCode: 200, FinalURL: req.URL, Body: "fl=1\nh=www.perplexity.ai\nloc=XX\n"}, nil
		case strings.Contains(req.URL, "sora.com"):
			return engine.FetchResult{StatusCode: 200, FinalURL: "https://sora.chatgpt.com/", Body: `<html><title>Sora</title><p>Sora isn't available in your country</p></html>`}, nil
		case strings.Contains(req.URL, "gemini.google.com"):
			return engine.FetchResult{StatusCode: 200, FinalURL: req.URL, Body: `[["wrb.fr","K4WWud","[[\"Hong Kong SAR China\",\"SWML_DESCRIPTION_FROM_YOUR_INTERNET_ADDRESS\"]]"]]`}, nil
		default:
			return engine.FetchResult{StatusCode: 404, FinalURL: req.URL}, nil
		}
	})

	bahaBlocked := got2[presetByID["bahamut_anime"].ItemID()]
	if bahaBlocked.Status != model.StatusRestricted || bahaBlocked.ServiceRegion != "" {
		t.Fatalf("bahamut_anime blocked via bridge = %+v, want restricted with empty region", bahaBlocked)
	}
	if m := got2[presetByID["hbo_max"].ItemID()]; m.Status != model.StatusRestricted {
		t.Fatalf("hbo_max curly apostrophe via bridge = %+v, want restricted", m)
	}
	if m := got2[presetByID["perplexity"].ItemID()]; m.Status != model.StatusUnknown || m.ServiceRegion != "" {
		t.Fatalf("perplexity loc=XX via bridge = %+v, want unknown with empty region", m)
	}
	if m := got2[presetByID["sora"].ItemID()]; m.Status != model.StatusRestricted {
		t.Fatalf("sora isn't available via bridge = %+v, want restricted", m)
	}
	if m := got2[presetByID["google_gemini"].ItemID()]; m.Status != model.StatusRestricted || m.ServiceRegion != "HK" {
		t.Fatalf("google_gemini Hong Kong SAR China via bridge = %+v, want restricted/HK", m)
	}

	// Scenario 3: bahamut_anime 429 rate-limit must also suppress static TW region
	got3 := runBridgeScenario(t, []model.CustomProbe{presetByID["bahamut_anime"]}, func(req engine.FetchRequest) (engine.FetchResult, error) {
		return engine.FetchResult{StatusCode: 429, FinalURL: req.URL, Body: "Too Many Requests"}, nil
	})
	if m := got3[presetByID["bahamut_anime"].ItemID()]; m.Status != model.StatusUnknown || m.ServiceRegion != "" {
		t.Fatalf("bahamut_anime 429 via bridge = %+v, want unknown with empty region", m)
	}
}
