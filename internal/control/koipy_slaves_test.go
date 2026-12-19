package control

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/compat"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

type fakeKoipyApplier struct {
	mu          sync.Mutex
	applied     map[string]KoipySlaveRecord
	applyCount  int
	staticRecs  map[string]KoipySlaveRecord
	reverseConn map[string]bool
	reverseH    map[string]http.Handler
}

func (f *fakeKoipyApplier) ApplyTelegram(context.Context, TelegramSettings) error { return nil }
func (f *fakeKoipyApplier) ApplyCompat(context.Context, CompatSettings) error     { return nil }
func (f *fakeKoipyApplier) ApplyRemoteTokens(map[string]string)                   {}
func (f *fakeKoipyApplier) RuntimeStatus() RuntimeStatus                          { return RuntimeStatus{} }
func (f *fakeKoipyApplier) DefaultTelegram() TelegramSettings                     { return TelegramSettings{} }
func (f *fakeKoipyApplier) DefaultCompat() CompatSettings                         { return CompatSettings{} }

func (f *fakeKoipyApplier) ApplyKoipySlaves(slaves map[string]KoipySlaveRecord) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.applyCount++
	f.applied = make(map[string]KoipySlaveRecord, len(slaves))
	for k, v := range slaves {
		f.applied[k] = v
	}
	return nil
}

func (f *fakeKoipyApplier) KoipyReverseHandler(id string) http.Handler {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reverseH[id]
}

func (f *fakeKoipyApplier) KoipyReverseConnected(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reverseConn[id]
}

func (f *fakeKoipyApplier) StaticKoipySlaves() map[string]KoipySlaveRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make(map[string]KoipySlaveRecord, len(f.staticRecs))
	for k, v := range f.staticRecs {
		out[k] = v
	}
	return out
}

type stubCompatExecutor struct{}

func (stubCompatExecutor) RunNode(_ context.Context, task compat.TaskNode) compat.NodeResult {
	var measurements []model.Measurement
	for _, itemID := range task.Selection.Selected {
		measurements = append(measurements, model.Measurement{
			NodeID:   task.Node.InstanceID,
			ItemID:   itemID,
			Status:   model.StatusSuccess,
			HasValue: true,
			Value:    42,
		})
	}
	return compat.NodeResult{Measurements: measurements}
}

func TestKoipySlavesParseSaveMaskAndHotReload(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("local-1", model.BackendOnline)

	applier := &fakeKoipyApplier{
		staticRecs: map[string]KoipySlaveRecord{
			"koipy-static": {
				ID:         "koipy-static",
				Name:       "Static Config Slave",
				Mode:       KoipyModeForward,
				Address:    "127.0.0.1:9999",
				Path:       "/ws",
				Token:      "static-super-secret-token",
				BuildToken: "static-build-secret",
				APIVersion: 1,
				Source:     KoipySourceConfig,
			},
		},
		reverseConn: map[string]bool{},
		reverseH:    map[string]http.Handler{},
	}
	env.ctrl.SetSettingsApplier(applier)
	env.ctrl.cfg.SlaveSupports = map[string]func(string) bool{
		"koipy-static": func(id string) bool { return id == engine.ItemTCPPing },
	}
	if _, err := env.ctrl.RegisterBackend(context.Background(), "root", BackendInput{
		ID: "koipy-static", Name: "Static Config Slave", Kind: model.BackendMiaoSpeed, State: model.BackendUnknown,
	}); err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer srv.Close()

	doReq := func(user, method, path string, body any) (int, http.Header, []byte) {
		t.Helper()
		var r io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			r = bytes.NewReader(b)
		}
		req, err := http.NewRequest(method, srv.URL+path, r)
		if err != nil {
			t.Fatal(err)
		}
		if user != "" {
			req.Header.Set(UserHeader, user)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, resp.Header, b
	}

	// 1. Non-admin cannot parse or save Koipy slaves.
	code, _, _ := doReq("alice", http.MethodPost, "/v1/admin/backends/koipy/parse", KoipyParseRequest{YAML: "id: a\naddress: 1.2.3.4:80\ntoken: t"})
	if code != http.StatusForbidden {
		t.Fatalf("non-admin parse status = %d, want 403", code)
	}
	code, _, _ = doReq("alice", http.MethodPost, "/v1/admin/backends/koipy", KoipySlaveSpec{
		ID: "hk1", Mode: KoipyModeForward, Address: "1.2.3.4:80", Token: "t",
	})
	if code != http.StatusForbidden {
		t.Fatalf("non-admin save status = %d, want 403", code)
	}

	// 2. Parse single-slave and multi-slave YAML snippets with Cache-Control: no-store.
	code, hdr, body := doReq("root", http.MethodPost, "/v1/admin/backends/koipy/parse", KoipyParseRequest{
		YAML: `
id: hk-edge
comment: HK Edge
address: "10.1.2.3:8765"
path: /miaospeed
token: plain-paste-token-1234
buildtoken: plain-paste-build-5678
tls: true
skipCertVerify: true
option:
  apiVersion: 3
  downloadURL: https://example.org/10mb
  uploadURL: https://example.org/up
  pingAddress: https://www.gstatic.com/generate_204
`,
	})
	if code != http.StatusOK {
		t.Fatalf("parse status = %d %s", code, body)
	}
	if hdr.Get("Cache-Control") != "no-store" {
		t.Fatalf("parse Cache-Control = %q, want no-store", hdr.Get("Cache-Control"))
	}
	var parsed KoipyParseResult
	if err := json.Unmarshal(body, &parsed); err != nil || len(parsed.Slaves) != 1 {
		t.Fatalf("parsed = %+v err=%v", parsed, err)
	}
	if parsed.Slaves[0].ID != "hk-edge" || parsed.Slaves[0].Mode != KoipyModeForward || parsed.Slaves[0].APIVersion != 3 {
		t.Fatalf("unexpected parsed slave: %+v", parsed.Slaves[0])
	}

	// 2b. Parse pasted sequence item missing leading spaces on the first line.
	code, _, body = doReq("root", http.MethodPost, "/v1/admin/backends/koipy/parse", KoipyParseRequest{
		YAML: "- address: 10.1.2.4:6366\r\n" +
			"    comment: Pasted Node\r\n" +
			"    id: pasted-1\r\n" +
			"    path: customPath\r\n" +
			"    skipCertVerify: true\r\n" +
			"    tls: true\r\n" +
			"    token: pasted-token-1\r\n" +
			"    type: miaospeed\r\n" +
			"    option:\r\n" +
			"      apiVersion: 1\r\n" +
			"      dnsServer: []\r\n",
	})
	if code != http.StatusOK {
		t.Fatalf("parse unaligned pasted snippet status = %d: %s", code, body)
	}
	var pastedParsed KoipyParseResult
	if err := json.Unmarshal(body, &pastedParsed); err != nil || len(pastedParsed.Slaves) != 1 ||
		pastedParsed.Slaves[0].ID != "pasted-1" || pastedParsed.Slaves[0].Path != "/customPath" ||
		pastedParsed.Slaves[0].APIVersion != 1 {
		t.Fatalf("unexpected pasted parse result: %+v err=%v", pastedParsed, err)
	}

	// 3. Invalid YAML fails with 400.
	code, _, _ = doReq("root", http.MethodPost, "/v1/admin/backends/koipy/parse", KoipyParseRequest{YAML: "id: [broken"})
	if code != http.StatusBadRequest {
		t.Fatalf("broken yaml status = %d, want 400", code)
	}

	// 4. Create forward Koipy slave via POST /v1/admin/backends/koipy.
	secretTok := "forward-super-secret-token-9999"
	secretBuild := "forward-build-secret-8888"
	code, _, body = doReq("root", http.MethodPost, "/v1/admin/backends/koipy", KoipySlaveSpec{
		ID:         "hk-edge",
		Name:       "HK Edge",
		Mode:       KoipyModeForward,
		Address:    "10.1.2.3:8765",
		Path:       "/miaospeed",
		Token:      secretTok,
		BuildToken: secretBuild,
		TLS:        true,
		APIVersion: 3,
		Option: compat.Configs{
			DownloadURL: "https://example.org/10mb",
			UploadURL:   "https://example.org/up",
			PingAddress: "https://www.gstatic.com/generate_204",
		},
		CreateOnly: true,
	})
	if code != http.StatusOK {
		t.Fatalf("create forward koipy status = %d %s", code, body)
	}
	if strings.Contains(string(body), secretTok) || strings.Contains(string(body), secretBuild) {
		t.Fatalf("create response leaked secret: %s", body)
	}
	var created AdminBackendDetail
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	if created.Koipy == nil || !created.HasToken || !created.HasBuildToken || !created.Koipy.HasToken || !created.Koipy.HasBuildToken || created.Koipy.Source != KoipySourceWeb {
		t.Fatalf("unexpected created detail: %+v", created)
	}

	// Duplicate ID with create_only=true returns 409 Conflict.
	code, _, _ = doReq("root", http.MethodPost, "/v1/admin/backends/koipy", KoipySlaveSpec{
		ID: "hk-edge", Mode: KoipyModeForward, Address: "10.1.2.3:8765", Token: "other", CreateOnly: true,
	})
	if code != http.StatusConflict {
		t.Fatalf("duplicate create_only status = %d, want 409", code)
	}

	// Colliding with non-Koipy backend returns 409 Conflict.
	code, _, _ = doReq("root", http.MethodPost, "/v1/admin/backends/koipy", KoipySlaveSpec{
		ID: "local-1", Mode: KoipyModeForward, Address: "10.1.2.3:8765", Token: "other",
	})
	if code != http.StatusConflict {
		t.Fatalf("collision with local-1 status = %d, want 409", code)
	}

	// Editing or deleting static koipy_config slave is rejected (409 Conflict).
	code, _, _ = doReq("root", http.MethodPost, "/v1/admin/backends/koipy", KoipySlaveSpec{
		ID: "koipy-static", Mode: KoipyModeForward, Address: "10.1.2.3:8765", Token: "override",
	})
	if code != http.StatusConflict {
		t.Fatalf("edit static koipy_config status = %d, want 409", code)
	}
	code, _, _ = doReq("root", http.MethodDelete, "/v1/admin/backends/koipy-static", nil)
	if code != http.StatusConflict {
		t.Fatalf("delete static koipy_config status = %d, want 409", code)
	}

	// RegisterBackend rejects changing kind on a Koipy backend and changing address on static koipy_config,
	// while allowing hidden/name updates on a static koipy_config slave.
	if _, err := env.ctrl.RegisterBackend(context.Background(), "root", BackendInput{
		ID: "hk-edge", Name: "Hijack", Kind: model.BackendLocal,
	}); !IsCode(err, CodeInvalid) {
		t.Fatalf("RegisterBackend kind change on web koipy err = %v, want %s", err, CodeInvalid)
	}
	if _, err := env.ctrl.RegisterBackend(context.Background(), "root", BackendInput{
		ID: "koipy-static", Name: "Hijack", Kind: model.BackendRemote, Address: "http://127.0.0.1:19",
	}); !IsCode(err, CodeInvalid) {
		t.Fatalf("RegisterBackend kind change on static koipy err = %v, want %s", err, CodeInvalid)
	}
	if _, err := env.ctrl.RegisterBackend(context.Background(), "root", BackendInput{
		ID: "koipy-static", Name: "Static Config Slave", Kind: model.BackendMiaoSpeed, Address: "10.9.9.9:8765",
	}); !IsCode(err, CodeConflict) {
		t.Fatalf("RegisterBackend address change on static koipy err = %v, want %s", err, CodeConflict)
	}
	hideStatic := true
	updatedStatic, err := env.ctrl.RegisterBackend(context.Background(), "root", BackendInput{
		ID: "koipy-static", Name: "Static Renamed", Kind: model.BackendMiaoSpeed, Hidden: &hideStatic,
	})
	if err != nil || !updatedStatic.Hidden || updatedStatic.Name != "Static Renamed" {
		t.Fatalf("RegisterBackend hidden/name update on static koipy failed: %+v err=%v", updatedStatic, err)
	}

	// AdminBackends prioritizes staticKoipy metadata over any colliding webKoipy record.
	if err := env.ctrl.saveKoipySlavesSetting(context.Background(), "", "", map[string]KoipySlaveRecord{
		"hk-edge": {
			ID: "hk-edge", Name: "HK Edge", Mode: KoipyModeForward, Address: "10.1.2.3:8765",
			Path: "/miaospeed", Token: secretTok, BuildToken: secretBuild, TLS: true, APIVersion: 3,
			Option: compat.Configs{DownloadURL: "https://example.org/10mb", UploadURL: "https://example.org/up", PingAddress: "https://www.gstatic.com/generate_204"},
			Source: KoipySourceWeb,
		},
		"koipy-static": {
			ID: "koipy-static", Name: "Stale Web Override", Mode: KoipyModeForward, Address: "1.1.1.1:80",
			Token: "stale-web-token", Source: KoipySourceWeb,
		},
	}); err != nil {
		t.Fatal(err)
	}
	adminList, err := env.ctrl.AdminBackends(context.Background(), "root")
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range adminList {
		if item.ID == "koipy-static" {
			if item.Koipy == nil || item.Koipy.Source != KoipySourceConfig {
				t.Fatalf("expected staticKoipy precedence for koipy-static, got %+v", item.Koipy)
			}
		}
	}

	// 5. Update omitting token and build_token preserves both stored secrets.
	code, _, body = doReq("root", http.MethodPost, "/v1/admin/backends/koipy", KoipySlaveSpec{
		ID:         "hk-edge",
		Name:       "HK Edge Renamed",
		Mode:       KoipyModeForward,
		Address:    "10.1.2.4:8765",
		Path:       "/ws",
		APIVersion: 2,
		Option: compat.Configs{
			PingAddress: "https://www.gstatic.com/generate_204",
		},
	})
	if code != http.StatusOK {
		t.Fatalf("update koipy status = %d %s", code, body)
	}
	stored, err := env.ctrl.LoadStoredKoipySlaves(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if stored["hk-edge"].Token != secretTok || stored["hk-edge"].BuildToken != secretBuild {
		t.Fatalf("update lost preserved secrets: %+v", stored["hk-edge"])
	}
	// Dynamic SlaveSupports updated immediately: download is now false, tcp ping is true.
	if env.ctrl.slaveSupportsFor("hk-edge")(engine.ItemDownload) || !env.ctrl.slaveSupportsFor("hk-edge")(engine.ItemTCPPing) {
		t.Fatal("dynamic SlaveSupports did not reflect updated option immediately")
	}

	// 6. Create reverse Koipy slave and verify computed reverse_url & reverse_path.
	revSecret := "reverse-secret-token-7777"
	code, _, body = doReq("root", http.MethodPost, "/v1/admin/backends/koipy", KoipySlaveSpec{
		ID:         "jp-rev",
		Name:       "JP Reverse",
		Mode:       KoipyModeReverse,
		Path:       "/edge",
		Token:      revSecret,
		APIVersion: 3,
		Option: compat.Configs{
			PingAddress: "https://www.gstatic.com/generate_204",
			DownloadURL: "https://example.org/dl",
		},
	})
	if code != http.StatusOK {
		t.Fatalf("create reverse koipy status = %d %s", code, body)
	}
	var revDetail AdminBackendDetail
	if err := json.Unmarshal(body, &revDetail); err != nil {
		t.Fatal(err)
	}
	if revDetail.Koipy == nil || revDetail.Koipy.ReversePath != "/v1/compat/reverse/jp-rev/edge" || !strings.HasPrefix(revDetail.Koipy.ReverseURL, "ws://") || !strings.HasSuffix(revDetail.Koipy.ReverseURL, "/v1/compat/reverse/jp-rev/edge") {
		t.Fatalf("unexpected reverse detail: %+v", revDetail.Koipy)
	}

	// 7. Verify secret masking across GET /v1/admin/backends, GET /v1/backends, GET /v1/admin/settings, and SQLite audit logs.
	code, _, body = doReq("root", http.MethodGet, "/v1/admin/backends", nil)
	if code != http.StatusOK {
		t.Fatalf("admin backends status = %d %s", code, body)
	}
	for _, secret := range []string{secretTok, secretBuild, revSecret, "static-super-secret-token", "static-build-secret"} {
		if strings.Contains(string(body), secret) {
			t.Fatalf("GET /v1/admin/backends leaked secret %q", secret)
		}
	}
	// Static slave is tagged source=config, Web slaves source=web.
	if !strings.Contains(string(body), `"source":"config"`) || !strings.Contains(string(body), `"source":"web"`) {
		t.Fatalf("expected source web and config in admin backends: %s", body)
	}

	// Check CompatSettings.BuildToken masking in GET /v1/admin/settings.
	compatBuildSecret := "compat-server-build-secret-4242"
	code, _, body = doReq("root", http.MethodPut, "/v1/admin/settings/compat", map[string]any{
		"enabled":     false,
		"listen":      "127.0.0.1:0",
		"path":        "/ws",
		"token":       "compat-server-token-1212",
		"build_token": compatBuildSecret,
	})
	if code != http.StatusOK || strings.Contains(string(body), compatBuildSecret) || !strings.Contains(string(body), `"has_build_token":true`) {
		t.Fatalf("SaveCompat response leaked build_token or failed: %d %s", code, body)
	}
	code, _, body = doReq("root", http.MethodGet, "/v1/admin/settings", nil)
	if code != http.StatusOK || strings.Contains(string(body), compatBuildSecret) || !strings.Contains(string(body), `"has_build_token":true`) {
		t.Fatalf("AdminSettings leaked build_token or failed: %d %s", code, body)
	}

	// Verify audit tables contain NO secrets.
	rows, err := env.ctrl.store.db.Query(`SELECT action, subject FROM identity_audit`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var action, subject string
		if err := rows.Scan(&action, &subject); err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{secretTok, secretBuild, revSecret, compatBuildSecret} {
			if strings.Contains(action, secret) || strings.Contains(subject, secret) {
				t.Fatalf("identity_audit leaked secret: %s %s", action, subject)
			}
		}
	}

	// 8. Reopen controller: Web Koipy slaves & dynamic SlaveSupports survive restart.
	env.reopen(false)
	if env.ctrl.slaveSupportsFor("jp-rev") == nil || !env.ctrl.slaveSupportsFor("jp-rev")(engine.ItemDownload) {
		t.Fatal("dynamic SlaveSupports not restored after restart")
	}
}

func TestKoipyProbeForwardAndDeleteSettlesActiveTask(t *testing.T) {
	ctx := context.Background()
	const token = "probe-fixture-token"
	compatSrv, err := compat.NewServer(compat.Config{
		Token: token, Path: "/ws", Version: "test", BackendID: "ms", Executor: stubCompatExecutor{},
	})
	if err != nil {
		t.Fatal(err)
	}
	ms := httptest.NewServer(compatSrv.Handler())
	defer ms.Close()

	// Controller with nil ExecutorFor uses built-in compat.SlaveClient builder!
	ctrl, err := New(Config{
		Path:                 t.TempDir() + "/ctrl.db",
		Admins:               []string{"root"},
		AutoDispatch:         false,
		DisableGeoAutoUpdate: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ctrl.Close()

	// Save forward Koipy slave pointing to live mock MiaoSpeed server.
	addr := strings.TrimPrefix(ms.URL, "http://")
	if _, err := ctrl.SaveKoipySlave(ctx, "root", KoipySlaveSpec{
		ID:         "ms-live",
		Name:       "Live MiaoSpeed",
		Mode:       KoipyModeForward,
		Address:    addr,
		Path:       "/ws",
		Token:      token,
		APIVersion: 1,
		Option:     compat.Configs{PingAddress: "https://www.gstatic.com/generate_204"},
	}); err != nil {
		t.Fatalf("SaveKoipySlave failed: %v", err)
	}

	// Probe succeeds and marks backend online.
	probeRes, err := ctrl.ProbeBackend(ctx, "root", "ms-live")
	if err != nil {
		t.Fatalf("ProbeBackend error: %v", err)
	}
	if probeRes.Error != "" || probeRes.State != model.BackendOnline {
		t.Fatalf("expected online probe, got %+v", probeRes)
	}

	// Updating with wrong token makes ProbeBackend report offline!
	if _, err := ctrl.SaveKoipySlave(ctx, "root", KoipySlaveSpec{
		ID:         "ms-live",
		Name:       "Live MiaoSpeed",
		Mode:       KoipyModeForward,
		Address:    addr,
		Path:       "/ws",
		Token:      "wrong-token",
		APIVersion: 1,
		Option:     compat.Configs{PingAddress: "https://www.gstatic.com/generate_204"},
	}); err != nil {
		t.Fatal(err)
	}
	probeRes, err = ctrl.ProbeBackend(ctx, "root", "ms-live")
	if err != nil {
		t.Fatalf("ProbeBackend error: %v", err)
	}
	if probeRes.Error == "" || probeRes.State != model.BackendOffline {
		t.Fatalf("expected offline probe with wrong token, got %+v", probeRes)
	}

	// Delete settles an active task immediately and unloads dynamic supports.
	if _, err := ctrl.Heartbeat(ctx, "root", "ms-live", model.BackendOnline, nil); err != nil {
		t.Fatal(err)
	}
	status, err := ctrl.Submit(ctx, "root", SubmitRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"ms-live"},
	})
	if err != nil {
		t.Fatalf("Submit to koipy slave failed: %v", err)
	}
	if err := ctrl.DeleteBackend(ctx, "root", "ms-live"); err != nil {
		t.Fatalf("DeleteBackend failed: %v", err)
	}
	if ctrl.slaveSupportsFor("ms-live") != nil {
		t.Fatal("expected dynamic SlaveSupports removed after DeleteBackend")
	}
	stored, err := ctrl.LoadStoredKoipySlaves(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := stored["ms-live"]; ok {
		t.Fatal("expected koipy_slaves entry removed after DeleteBackend")
	}

	settled, err := ctrl.Status(ctx, "root", status.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if !settled.State.Terminal() {
		t.Fatalf("expected task settled immediately after Koipy backend deletion, got state=%s", settled.State)
	}
}

func TestKoipyValidationErrors(t *testing.T) {
	env := newTestEnv(t, false)
	ctx := context.Background()

	cases := []struct {
		name string
		spec KoipySlaveSpec
		code string
	}{
		{"empty id", KoipySlaveSpec{Mode: KoipyModeForward, Address: "1.2.3.4:80", Token: "t"}, CodeInvalid},
		{"bad id slash", KoipySlaveSpec{ID: "a/b", Mode: KoipyModeForward, Address: "1.2.3.4:80", Token: "t"}, CodeInvalid},
		{"bad id dots", KoipySlaveSpec{ID: "a..b", Mode: KoipyModeForward, Address: "1.2.3.4:80", Token: "t"}, CodeInvalid},
		{"bad mode", KoipySlaveSpec{ID: "k1", Mode: "mesh", Address: "1.2.3.4:80", Token: "t"}, CodeInvalid},
		{"missing token", KoipySlaveSpec{ID: "k1", Mode: KoipyModeForward, Address: "1.2.3.4:80"}, CodeInvalid},
		{"bad api version high", KoipySlaveSpec{ID: "k1", Mode: KoipyModeForward, Address: "1.2.3.4:80", Token: "t", APIVersion: 4}, CodeInvalid},
		{"bad api version low", KoipySlaveSpec{ID: "k1", Mode: KoipyModeForward, Address: "1.2.3.4:80", Token: "t", APIVersion: -1}, CodeInvalid},
		{"missing forward address", KoipySlaveSpec{ID: "k1", Mode: KoipyModeForward, Token: "t"}, CodeInvalid},
		{"bad forward address scheme", KoipySlaveSpec{ID: "k1", Mode: KoipyModeForward, Address: "ws://1.2.3.4:80", Token: "t"}, CodeInvalid},
		{"bad path traversal", KoipySlaveSpec{ID: "k1", Mode: KoipyModeReverse, Path: "/../secret", Token: "t"}, CodeInvalid},
		{"bad path query", KoipySlaveSpec{ID: "k1", Mode: KoipyModeReverse, Path: "/ws?a=1", Token: "t"}, CodeInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := env.ctrl.SaveKoipySlave(ctx, "root", tc.spec); !IsCode(err, tc.code) {
				t.Fatalf("SaveKoipySlave(%s) err = %v, want code %s", tc.name, err, tc.code)
			}
		})
	}
}

func TestKoipyReverseHandlerRouteDispatch(t *testing.T) {
	env := newTestEnv(t, false)
	hit := make(chan string, 2)
	applier := &fakeKoipyApplier{
		reverseH: map[string]http.Handler{
			"rev-a": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hit <- r.URL.Path
				w.WriteHeader(http.StatusSwitchingProtocols)
			}),
		},
	}
	env.ctrl.SetSettingsApplier(applier)

	srv := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer srv.Close()

	// Unknown ID returns 404.
	resp, err := http.Get(srv.URL + "/v1/compat/reverse/missing")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown reverse id status = %d, want 404", resp.StatusCode)
	}

	// Root reverse path and nested custom path both dispatch to handler.
	for _, p := range []string{"/v1/compat/reverse/rev-a", "/v1/compat/reverse/rev-a/custom/ws"} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+p, nil)
		c := &http.Client{Timeout: 2 * time.Second}
		res, err := c.Do(req)
		if err == nil {
			res.Body.Close()
		}
		select {
		case got := <-hit:
			if got != p {
				t.Fatalf("dispatched path = %q, want %q", got, p)
			}
		case <-time.After(time.Second):
			t.Fatalf("handler not invoked for %s", p)
		}
	}
}

// Verify worker.Executor interface compliance for stub checks.
var _ worker.Executor = (*compat.SlaveClient)(nil)

func TestKoipyRegistrationPreview(t *testing.T) {
	e := newTestEnv(t, false)
	e.setupUsers("alice")
	ctx := context.Background()
	link := "miaospeed://" + base64.StdEncoding.EncodeToString([]byte(`{"Binder":"example.org:443","Token":"key","Path":"/api"}`))
	if _, err := e.ctrl.ParseKoipySlavesYAML(ctx, "alice", link); err == nil {
		t.Fatal("non-admin preview")
	}
	a, err := e.ctrl.ParseKoipySlavesYAML(ctx, "root", link)
	if err != nil || len(a) != 1 || a[0].Mode != KoipyModeForward || !a[0].TLS || a[0].SkipCertVerify || a[0].Address != "example.org:443" || a[0].APIVersion != 3 {
		t.Fatal("bad preview", err)
	}
	if rows, err := e.ctrl.LoadStoredKoipySlaves(ctx); err != nil || len(rows) != 0 {
		t.Fatal("preview persisted", err)
	}
}
