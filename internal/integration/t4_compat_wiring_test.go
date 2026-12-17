package integration

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/tideecho/tideecho/internal/compat"
	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestSlaveExecutorManagedProbeVersionAndReverseStatus(t *testing.T) {
	ctx := context.Background()

	// Mock forward MiaoSpeed server reporting a specific MiaoSpeedVersion.
	const fwdToken = "managed-fwd-token"
	compatSrv, err := compat.NewServer(compat.Config{
		Token:     fwdToken,
		Path:      "/ws",
		Version:   "4.9.1-managed-test",
		BackendID: "ms-managed",
		Executor:  fakeKoipyCompatExecutor{},
	})
	if err != nil {
		t.Fatal(err)
	}
	fwdMock := httptest.NewServer(compatSrv.Handler())
	defer fwdMock.Close()

	cfg := DefaultConfig()
	cfg.Role = RoleControl
	cfg.DataDir = t.TempDir()
	cfg.Control.Listen = "127.0.0.1:0"
	cfg.Control.Admins = []string{"root"}
	cfg.Control.APIAuth = APIAuth{Mode: "header"}

	app, err := Start(ctx, cfg)
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer app.Close()

	// Save a forward Koipy slave and verify executorFor returns ManagedExecutor + ProbeVersion without Close.
	if _, err := app.Controller().SaveKoipySlave(ctx, "root", control.KoipySlaveSpec{
		ID:         "ms-managed",
		Name:       "Managed Forward",
		Mode:       control.KoipyModeForward,
		Address:    strings.TrimPrefix(fwdMock.URL, "http://"),
		Path:       "/ws",
		Token:      fwdToken,
		APIVersion: 3,
		Option: compat.Configs{
			PingAddress: "https://www.gstatic.com/generate_204",
			DownloadURL: "DYNAMIC:ALL",
		},
	}); err != nil {
		t.Fatalf("SaveKoipySlave failed: %v", err)
	}

	exec, err := app.executorFor(control.Backend{ID: "ms-managed", Kind: model.BackendMiaoSpeed})
	if err != nil {
		t.Fatalf("executorFor failed: %v", err)
	}
	if _, hasClose := any(exec).(io.Closer); hasClose {
		t.Fatal("slaveExecutor must NOT expose Close()")
	}
	managed, ok := exec.(worker.ManagedExecutor)
	if !ok {
		t.Fatalf("slaveExecutor does not implement worker.ManagedExecutor: %T", exec)
	}
	caps, err := managed.Capabilities(ctx)
	if err != nil || !caps.Cancellation {
		t.Fatalf("Capabilities = (%+v, %v), want Cancellation=true", caps, err)
	}
	prober, ok := exec.(interface{ ProbeVersion(context.Context) (string, error) })
	if !ok {
		t.Fatalf("slaveExecutor does not implement ProbeVersion: %T", exec)
	}
	ver, err := prober.ProbeVersion(ctx)
	if err != nil || ver != "4.9.1-managed-test" {
		t.Fatalf("ProbeVersion = (%q, %v), want 4.9.1-managed-test", ver, err)
	}

	// Verify KoipyReverseStatus reports live control_connected and active_sessions.
	const revToken = "managed-rev-token"
	if _, err := app.Controller().SaveKoipySlave(ctx, "root", control.KoipySlaveSpec{
		ID:         "ms-rev-pool",
		Name:       "Reverse Pool",
		Mode:       control.KoipyModeReverse,
		Path:       "/pool",
		Token:      revToken,
		PoolSize:   2,
		APIVersion: 3,
		Option:     compat.Configs{PingAddress: "https://www.gstatic.com/generate_204"},
	}); err != nil {
		t.Fatalf("SaveKoipySlave reverse failed: %v", err)
	}

	revClient, err := compat.NewReverseClient(compat.ReverseClientConfig{
		ID:       "upstream-edge",
		URL:      strings.Replace(app.ControlURL(), "http://", "ws://", 1) + "/v1/compat/reverse/ms-rev-pool/pool",
		Token:    revToken,
		PoolSize: 2,
		Version:  "4.9.2-rev-edge",
		Executor: fakeKoipyCompatExecutor{},
	})
	if err != nil {
		t.Fatal(err)
	}
	revClient.Start(ctx)
	defer revClient.Close()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st := app.KoipyReverseStatus("ms-rev-pool")
		if st.Connected && st.ControlConnected && st.ActiveSessions >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	st := app.KoipyReverseStatus("ms-rev-pool")
	if !st.Connected || !st.ControlConnected || st.ActiveSessions < 2 {
		t.Fatalf("KoipyReverseStatus = %+v, want connected/control_connected with >=2 active sessions", st)
	}
	backends, err := app.Controller().AdminBackends(ctx, "root")
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, b := range backends {
		if b.ID == "ms-rev-pool" && b.Koipy != nil {
			found = true
			if !b.Koipy.ControlConnected || b.Koipy.ActiveSessions < 2 {
				t.Fatalf("AdminBackends Koipy view = %+v, want control_connected=true and active_sessions>=2", b.Koipy)
			}
		}
	}
	if !found {
		t.Fatal("ms-rev-pool not found in AdminBackends")
	}
}

func TestTelegramHotReloadPreservesExplicitPerSlaveInvoker(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()

	const fwdToken = "invoker-preserve-token"
	invokers := make(chan string, 8)
	fwdSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		var req compat.Request
		if err := wsjson.Read(r.Context(), conn, &req); err != nil {
			return
		}
		invokers <- req.Basics.Invoker
		slots := make([]compat.EntrySlot, 0, len(req.Nodes))
		for _, n := range req.Nodes {
			slots = append(slots, compat.EntrySlot{ProxyInfo: compat.ProxyInfo{Name: n.Name, Type: "socks5"}})
		}
		_ = wsjson.Write(r.Context(), conn, compat.Response{
			ID:               req.Basics.ID,
			MiaoSpeedVersion: "4.9.0-invoker",
			Result:           &compat.TaskResult{Request: req, Results: slots},
		})
	}))
	defer fwdSrv.Close()

	tgMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/getMe") {
			_, _ = w.Write([]byte(`{"ok":true,"result":{"id":555666,"is_bot":true,"first_name":"Shione","username":"shione_bot"}}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/getUpdates") {
			select {
			case <-r.Context().Done():
				return
			case <-time.After(100 * time.Millisecond):
				_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
				return
			}
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer tgMock.Close()

	cfg := DefaultConfig()
	cfg.Role = RoleControl
	cfg.DataDir = dataDir
	cfg.Control.Listen = "127.0.0.1:0"
	cfg.Control.Admins = []string{"root"}
	cfg.Control.APIAuth = APIAuth{Mode: "header"}

	app, err := Start(ctx, cfg)
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer app.Close()

	addr := strings.TrimPrefix(fwdSrv.URL, "http://")
	if _, err := app.Controller().SaveKoipySlave(ctx, "root", control.KoipySlaveSpec{
		ID:         "inv-default",
		Name:       "Implicit Invoker",
		Mode:       control.KoipyModeForward,
		Address:    addr,
		Path:       "/ws",
		Token:      fwdToken,
		APIVersion: 1,
		Option:     compat.Configs{PingAddress: "https://www.gstatic.com/generate_204"},
	}); err != nil {
		t.Fatalf("SaveKoipySlave inv-default failed: %v", err)
	}
	if _, err := app.Controller().SaveKoipySlave(ctx, "root", control.KoipySlaveSpec{
		ID:         "inv-explicit",
		Name:       "Explicit Invoker",
		Mode:       control.KoipyModeForward,
		Address:    addr,
		Path:       "/ws",
		Token:      fwdToken,
		Invoker:    "explicit-999",
		APIVersion: 1,
		Option:     compat.Configs{PingAddress: "https://www.gstatic.com/generate_204"},
	}); err != nil {
		t.Fatalf("SaveKoipySlave inv-explicit failed: %v", err)
	}

	// Update Telegram token -> implicit slave updates to "555666", explicit slave keeps "explicit-999"!
	if _, err := app.Controller().SaveTelegram(ctx, "root", control.TelegramSettings{
		Token:   "555666:XYZ-secret-token",
		BaseURL: tgMock.URL,
	}); err != nil {
		t.Fatalf("SaveTelegram failed: %v", err)
	}

	if res, err := app.Controller().ProbeBackend(ctx, "root", "inv-default"); err != nil || res.Error != "" {
		t.Fatalf("probe inv-default failed: %+v err=%v", res, err)
	}
	if got := <-invokers; got != "555666" {
		t.Fatalf("inv-default invoker = %q, want 555666", got)
	}

	if res, err := app.Controller().ProbeBackend(ctx, "root", "inv-explicit"); err != nil || res.Error != "" {
		t.Fatalf("probe inv-explicit failed: %+v err=%v", res, err)
	}
	if got := <-invokers; got != "explicit-999" {
		t.Fatalf("inv-explicit invoker = %q, want explicit-999 (clobbered by Telegram reload!)", got)
	}

	// Restart on same DataDir -> explicit invoker still preserved after stored-settings bootstrap.
	if err := app.Close(); err != nil {
		t.Fatalf("app.Close failed: %v", err)
	}
	app2, err := Start(ctx, cfg)
	if err != nil {
		t.Fatalf("app2 restart failed: %v", err)
	}
	defer app2.Close()

	if res, err := app2.Controller().ProbeBackend(ctx, "root", "inv-explicit"); err != nil || res.Error != "" {
		t.Fatalf("post-restart probe inv-explicit failed: %+v err=%v", res, err)
	}
	if got := <-invokers; got != "explicit-999" {
		t.Fatalf("post-restart inv-explicit invoker = %q, want explicit-999", got)
	}
}

func TestApplyCompatHotManagesForwardAndOutboundReverseTargets(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()

	// Set up an upstream koipy/Shione reverse listener.
	const (
		fwdToken = "fwd-compat-secret-111"
		revToken = "rev-outbound-secret-222"
	)
	upstream, err := compat.NewSlaveClient(compat.Slave{
		ID:       "upstream-koipy",
		Reverse:  true,
		Path:     "/rev",
		Token:    revToken,
		PoolSize: 2,
		Option:   compat.Configs{ApiVersion: 3, PingAddress: "https://www.gstatic.com/generate_204"},
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	upstreamSrv := httptest.NewServer(upstream.ReverseHandler(ctx))
	defer upstreamSrv.Close()
	upstreamWS := strings.Replace(upstreamSrv.URL, "http://", "ws://", 1) + "/rev?token=hide-me"

	cfg := DefaultConfig()
	cfg.Role = RoleStandalone
	cfg.DataDir = dataDir
	cfg.Control.Listen = "127.0.0.1:0"
	cfg.Control.Admins = []string{"root"}
	cfg.Control.APIAuth = APIAuth{Mode: "header"}

	app, err := Start(ctx, cfg)
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer app.Close()

	// 1. Hot-enable BOTH forward server (with MaxConcurrentNodes=3) and outbound reverse target.
	saved, err := app.Controller().SaveCompat(ctx, "root", control.CompatSettings{
		Enabled:            true,
		Listen:             "127.0.0.1:0",
		Path:               "/ws",
		Token:              fwdToken,
		UploadEnabled:      true,
		MaxConcurrentNodes: 3,
		Version:            "4.9.0-shione-compat",
		ReverseTargets: []control.CompatReverseTarget{
			{
				ID:                 "koipy-main",
				URL:                upstreamWS,
				Token:              revToken,
				UploadEnabled:      true,
				MaxConcurrentNodes: 2,
				PoolSize:           2,
				Version:            "4.9.0-shione-rev",
				Enabled:            true,
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveCompat failed: %v", err)
	}
	if !saved.HasToken || saved.Token != "" || len(saved.ReverseTargets) != 1 || !saved.ReverseTargets[0].HasToken || saved.ReverseTargets[0].Token != "" {
		t.Fatalf("SaveCompat did not sanitize secrets: %+v", saved)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if upstream.ReverseConnected() && upstream.ControlConnected() && upstream.ActiveSessions() >= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !upstream.ReverseConnected() || !upstream.ControlConnected() {
		t.Fatalf("outbound reverse target did not connect: status=%+v", app.RuntimeStatus())
	}

	rt := app.RuntimeStatus()
	if !rt.CompatRunning || rt.CompatURL == "" {
		t.Fatalf("expected forward compat running, got %+v", rt)
	}
	if len(rt.CompatReverse) != 1 || !rt.CompatReverse[0].Connected || !rt.CompatReverse[0].ControlConnected || rt.CompatReverse[0].ActiveSessions < 1 {
		t.Fatalf("unexpected RuntimeStatus.CompatReverse: %+v", rt.CompatReverse)
	}
	if strings.Contains(rt.CompatReverse[0].URL, "hide-me") {
		t.Fatalf("CompatReverse URL leaked query string: %q", rt.CompatReverse[0].URL)
	}

	// Verify AdminSettings JSON leaks neither token nor query secret.
	settingsView, err := app.Controller().AdminSettings(ctx, "root")
	if err != nil {
		t.Fatal(err)
	}
	rawSettings, _ := json.Marshal(settingsView)
	if strings.Contains(string(rawSettings), fwdToken) || strings.Contains(string(rawSettings), revToken) {
		t.Fatalf("AdminSettings leaked compat secret: %s", rawSettings)
	}

	// Probe outbound reverse connection from upstream SlaveClient!
	ver, err := upstream.ProbeVersion(ctx)
	if err != nil || ver != "4.9.0-shione-rev" {
		t.Fatalf("upstream.ProbeVersion = (%q, %v), want 4.9.0-shione-rev", ver, err)
	}

	// 2. Disable forward listener while keeping outbound reverse target enabled.
	if _, err := app.Controller().SaveCompat(ctx, "root", control.CompatSettings{
		Enabled: false,
		Listen:  "127.0.0.1:0",
		Path:    "/ws",
		ReverseTargets: []control.CompatReverseTarget{
			{
				ID:      "koipy-main",
				URL:     upstreamWS,
				Version: "4.9.0-shione-rev",
				Enabled: true,
			},
		},
	}); err != nil {
		t.Fatalf("SaveCompat reverse-only failed: %v", err)
	}
	rt = app.RuntimeStatus()
	if rt.CompatRunning || app.CompatURL() != "" {
		t.Fatalf("expected forward listener stopped, got %+v", rt)
	}
	if len(rt.CompatReverse) != 1 {
		t.Fatalf("expected reverse target still active, got %+v", rt.CompatReverse)
	}

	// 3. Restart App on same DataDir -> reverse-only persisted CompatSettings auto-starts!
	if err := app.Close(); err != nil {
		t.Fatalf("app.Close failed: %v", err)
	}
	app2, err := Start(ctx, cfg)
	if err != nil {
		t.Fatalf("app2 restart failed: %v", err)
	}
	defer app2.Close()

	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if st := app2.RuntimeStatus(); len(st.CompatReverse) == 1 && st.CompatReverse[0].Connected {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if st := app2.RuntimeStatus(); st.CompatRunning || len(st.CompatReverse) != 1 || !st.CompatReverse[0].Connected {
		t.Fatalf("restarted reverse-only compat status = %+v", st)
	}

	// 4. Disable all -> stops reverse clients cleanly.
	if _, err := app2.Controller().SaveCompat(ctx, "root", control.CompatSettings{
		Enabled: false,
	}); err != nil {
		t.Fatalf("SaveCompat disable all failed: %v", err)
	}
	if st := app2.RuntimeStatus(); st.CompatRunning || len(st.CompatReverse) != 0 {
		t.Fatalf("expected all compat stopped, got %+v", st)
	}
}

func TestRoleBackendSolelyWithOutboundReverseTargets(t *testing.T) {
	ctx := context.Background()

	const revToken = "backend-only-rev-secret"
	upstream, err := compat.NewSlaveClient(compat.Slave{
		ID:       "upstream-backend-only",
		Reverse:  true,
		Path:     "/rev",
		Token:    revToken,
		PoolSize: 1,
		Option:   compat.Configs{ApiVersion: 3, PingAddress: "https://www.gstatic.com/generate_204"},
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	upstreamSrv := httptest.NewServer(upstream.ReverseHandler(ctx))
	defer upstreamSrv.Close()
	upstreamWS := strings.Replace(upstreamSrv.URL, "http://", "ws://", 1) + "/rev"

	enabled := true
	cfg := Config{
		Role:    RoleBackend,
		DataDir: t.TempDir(),
		Backend: Worker{
			ID:                 "rev-only-edge",
			MaxConcurrentNodes: 2,
		},
		Compat: Compat{
			Enabled:            false,
			MaxConcurrentNodes: 2,
			Version:            "4.9.0-backend-rev-only",
			ReverseTargets: []CompatReverseTarget{
				{
					ID:            "koipy-edge",
					URL:           upstreamWS,
					Token:         revToken,
					UploadEnabled: true,
					PoolSize:      1,
					Enabled:       &enabled,
				},
			},
		},
	}

	app, err := Start(ctx, cfg)
	if err != nil {
		t.Fatalf("RoleBackend reverse-only Start failed: %v", err)
	}
	defer app.Close()

	if app.WorkerURL() != "" || app.CompatURL() != "" {
		t.Fatalf("expected zero inbound listeners, got worker=%q compat=%q", app.WorkerURL(), app.CompatURL())
	}
	summary := app.Config().Summary()
	if !strings.Contains(summary, "compat_reverse=1") || strings.Contains(summary, "worker=") || strings.Contains(summary, revToken) {
		t.Fatalf("unexpected Summary: %q", summary)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && (!upstream.ReverseConnected() || !upstream.ControlConnected()) {
		time.Sleep(20 * time.Millisecond)
	}
	if !upstream.ReverseConnected() || !upstream.ControlConnected() {
		t.Fatalf("RoleBackend outbound reverse did not connect: statuses=%+v", app.CompatReverseStatuses())
	}
	ver, err := upstream.ProbeVersion(ctx)
	if err != nil || ver != "4.9.0-backend-rev-only" {
		t.Fatalf("upstream.ProbeVersion = (%q, %v), want 4.9.0-backend-rev-only", ver, err)
	}

	statuses := app.CompatReverseStatuses()
	if len(statuses) != 1 || !statuses[0].Connected || statuses[0].ID != "koipy-edge" {
		t.Fatalf("CompatReverseStatuses = %+v", statuses)
	}

	if err := app.Close(); err != nil {
		t.Fatalf("app.Close failed: %v", err)
	}
}

func TestConfigValidationForCompatReverseTargets(t *testing.T) {
	disabled := false
	// RoleBackend with empty listen, disabled compat, and only disabled reverse target -> fails Validate.
	cfg := Config{
		Role:    RoleBackend,
		DataDir: t.TempDir(),
		Backend: Worker{ID: "b1"},
		Compat: Compat{
			ReverseTargets: []CompatReverseTarget{
				{ID: "r1", URL: "wss://example.test/rev", Token: "tok", Enabled: &disabled},
			},
		},
	}
	// Manually clear Listen after Normalize wouldn't run, or verify Validate directly.
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected Validate error when RoleBackend has no listener or enabled reverse targets")
	}

	// Missing token on enabled reverse target -> fails Normalize/Validate.
	badToken := Config{
		Role:    RoleBackend,
		DataDir: t.TempDir(),
		Compat: Compat{
			ReverseTargets: []CompatReverseTarget{
				{ID: "r1", URL: "wss://example.test/rev"},
			},
		},
	}
	if err := badToken.Normalize(); err == nil {
		t.Fatal("expected error for missing reverse target token")
	}

	// Duplicate reverse target IDs -> fails Normalize/Validate.
	dup := Config{
		Role:    RoleBackend,
		DataDir: t.TempDir(),
		Compat: Compat{
			ReverseTargets: []CompatReverseTarget{
				{ID: "same", URL: "wss://a.example.test/rev", Token: "t1"},
				{ID: "same", URL: "wss://b.example.test/rev", Token: "t2"},
			},
		},
	}
	if err := dup.Normalize(); err == nil {
		t.Fatal("expected error for duplicate reverse target IDs")
	}

	// Invalid URL scheme -> fails Normalize/Validate.
	badURL := Config{
		Role:    RoleBackend,
		DataDir: t.TempDir(),
		Compat: Compat{
			ReverseTargets: []CompatReverseTarget{
				{ID: "r1", URL: "https://example.test/rev", Token: "t1"},
			},
		},
	}
	if err := badURL.Normalize(); err == nil {
		t.Fatal("expected error for non-ws/wss reverse target URL")
	}

	// PoolSize out of range -> fails Normalize/Validate.
	badPool := Config{
		Role:    RoleBackend,
		DataDir: t.TempDir(),
		Compat: Compat{
			ReverseTargets: []CompatReverseTarget{
				{ID: "r1", URL: "wss://example.test/rev", Token: "t1", PoolSize: 99},
			},
		},
	}
	if err := badPool.Normalize(); err == nil {
		t.Fatal("expected error for pool_size > 16")
	}

	// Verify syncSlaveFallbackSpeedURLs resolves DYNAMIC:ALL from shared targets.
	gotDownloadURL := make(chan string, 2)
	mockFwd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		var req compat.Request
		if err := wsjson.Read(r.Context(), conn, &req); err != nil {
			return
		}
		gotDownloadURL <- req.Configs.DownloadURL
		slots := make([]compat.EntrySlot, 0, len(req.Nodes))
		for _, n := range req.Nodes {
			slots = append(slots, compat.EntrySlot{
				ProxyInfo: compat.ProxyInfo{Name: n.Name, Type: "socks5"},
				Matrices:  []compat.MatrixResponse{{Type: compat.MatrixAverageSpeed, Payload: `{"Value":1048576}`}},
			})
		}
		_ = wsjson.Write(r.Context(), conn, compat.Response{
			ID:               req.Basics.ID,
			MiaoSpeedVersion: "4.9.0-dyn",
			Result:           &compat.TaskResult{Request: req, Results: slots},
		})
	}))
	defer mockFwd.Close()

	appCfg := DefaultConfig()
	appCfg.Role = RoleControl
	appCfg.DataDir = t.TempDir()
	appCfg.Control.Listen = "127.0.0.1:0"
	appCfg.Control.Admins = []string{"root"}
	appCfg.Control.APIAuth = APIAuth{Mode: "header"}
	appCfg.Targets = []Target{{Purpose: "download", URL: "https://dl.example.test/10mb"}}
	app, err := Start(context.Background(), appCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	if _, err := app.Controller().SaveKoipySlave(context.Background(), "root", control.KoipySlaveSpec{
		ID:         "dyn-slave",
		Name:       "Dynamic Speed Slave",
		Mode:       control.KoipyModeForward,
		Address:    strings.TrimPrefix(mockFwd.URL, "http://"),
		Path:       "/ws",
		Token:      "dyn-secret",
		APIVersion: 3,
		Option:     compat.Configs{DownloadURL: "DYNAMIC:ALL"},
	}); err != nil {
		t.Fatalf("SaveKoipySlave dyn-slave failed: %v", err)
	}
	exec, err := app.executorFor(control.Backend{ID: "dyn-slave", Kind: model.BackendMiaoSpeed})
	if err != nil {
		t.Fatalf("executorFor dyn-slave failed: %v", err)
	}
	res, err := exec.Run(context.Background(), worker.ExecRequest{
		TaskID:    "t-dyn",
		BackendID: "dyn-slave",
		Attempt:   1,
		Selection: model.ItemSelection{
			Selected: []string{engine.ItemDownload},
			Offered:  []model.TestItem{{ID: engine.ItemDownload, Kind: model.MetricDownload, Direction: model.DirectionDownload, Enabled: true}},
		},
		Nodes: []model.ProxyNode{{InstanceID: "n1", Name: "n1", Protocol: "socks5", Server: "127.0.0.1", Port: 1080, Config: map[string]any{"name": "n1", "type": "socks5", "server": "127.0.0.1", "port": 1080}}},
	})
	if err != nil || res.Failure != nil {
		t.Fatalf("dyn-slave Run failed: res=%+v err=%v", res, err)
	}
	if got := <-gotDownloadURL; got != "https://dl.example.test/10mb" {
		t.Fatalf("resolved DownloadURL = %q, want https://dl.example.test/10mb", got)
	}
}

func TestDynamicAllFallbackSpeedURLsRefreshAfterSaveTargets(t *testing.T) {
	ctx := context.Background()

	gotDownloadURL := make(chan string, 8)
	mockFwd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		var req compat.Request
		if err := wsjson.Read(r.Context(), conn, &req); err != nil {
			return
		}
		if len(req.Options.Matrices) > 0 {
			gotDownloadURL <- req.Configs.DownloadURL
		}
		slots := make([]compat.EntrySlot, 0, len(req.Nodes))
		for _, n := range req.Nodes {
			var matrices []compat.MatrixResponse
			for _, m := range req.Options.Matrices {
				switch m.Type {
				case compat.MatrixAverageSpeed:
					matrices = append(matrices, compat.MatrixResponse{Type: compat.MatrixAverageSpeed, Payload: `{"Value":2097152}`})
				case compat.MatrixPerSecondSpeed:
					matrices = append(matrices, compat.MatrixResponse{Type: compat.MatrixPerSecondSpeed, Payload: `{"Average":2097152,"Max":3145728,"Speeds":[2097152]}`})
				}
			}
			slots = append(slots, compat.EntrySlot{
				ProxyInfo: compat.ProxyInfo{Name: n.Name, Type: "socks5"},
				Matrices:  matrices,
			})
		}
		_ = wsjson.Write(r.Context(), conn, compat.Response{
			ID:               req.Basics.ID,
			MiaoSpeedVersion: "4.9.0-dyn-refresh",
			Result:           &compat.TaskResult{Request: req, Results: slots},
		})
	}))
	defer mockFwd.Close()

	cfg := DefaultConfig()
	cfg.Role = RoleControl
	cfg.DataDir = t.TempDir()
	cfg.Control.Listen = "127.0.0.1:0"
	cfg.Control.Admins = []string{"root"}
	cfg.Control.APIAuth = APIAuth{Mode: "header"}

	app, err := Start(ctx, cfg)
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer app.Close()

	// 1. Register DYNAMIC:ALL slave while NO download targets exist, then ProbeBackend
	// so Controller.acquire caches slaveExecutor in c.executors["dyn-cached"].
	if _, err := app.Controller().SaveKoipySlave(ctx, "root", control.KoipySlaveSpec{
		ID:         "dyn-cached",
		Name:       "Cached Dynamic Slave",
		Mode:       control.KoipyModeForward,
		Address:    strings.TrimPrefix(mockFwd.URL, "http://"),
		Path:       "/ws",
		Token:      "dyn-cached-secret",
		APIVersion: 3,
		Option: compat.Configs{
			PingAddress: "https://www.gstatic.com/generate_204",
			DownloadURL: "DYNAMIC:ALL",
		},
	}); err != nil {
		t.Fatalf("SaveKoipySlave failed: %v", err)
	}
	if probeRes, err := app.Controller().ProbeBackend(ctx, "root", "dyn-cached"); err != nil || probeRes.Error != "" {
		t.Fatalf("initial ProbeBackend failed: %+v err=%v", probeRes, err)
	}

	submitAndWait := func(wantCompleted bool) model.TaskState {
		t.Helper()
		sub, err := app.Controller().Submit(ctx, "root", control.SubmitRequest{
			Input: control.InputRequest{
				Kind:  model.InputNativeYAML,
				Value: "proxies:\n  - {name: HK-1, type: socks5, server: 127.0.0.1, port: 1080}\n",
			},
			Items:    []string{engine.ItemDownload},
			Backends: []string{"dyn-cached"},
		})
		if err != nil {
			t.Fatalf("Submit failed: %v", err)
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			st, err := app.Controller().Status(ctx, "root", sub.TaskID)
			if err != nil {
				t.Fatalf("Status failed: %v", err)
			}
			if st.State.Terminal() {
				if wantCompleted && st.State != model.TaskCompleted {
					res, _ := app.Controller().Result(ctx, "root", sub.TaskID)
					t.Fatalf("task %s ended with state=%s, want completed (backends=%+v measurements=%+v)", sub.TaskID, st.State, st.Backends, res.Measurements)
				}
				return st.State
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("task %s did not finish before deadline", sub.TaskID)
		return ""
	}

	// 2. Add shared download target v1 via Controller.SaveTargets (without restarting or re-saving slave).
	if _, err := app.Controller().SaveTargets(ctx, "root", []control.TargetSpec{
		{Purpose: "download", URL: "https://dl-v1.example.test/10mb"},
	}); err != nil {
		t.Fatalf("SaveTargets v1 failed: %v", err)
	}
	submitAndWait(true)
	if got := <-gotDownloadURL; got != "https://dl-v1.example.test/10mb" {
		t.Fatalf("task 1 DownloadURL = %q, want https://dl-v1.example.test/10mb", got)
	}

	// 3. Hot-update shared download target to v2 via Controller.SaveTargets -> cached slaveExecutor refreshes immediately!
	if _, err := app.Controller().SaveTargets(ctx, "root", []control.TargetSpec{
		{Purpose: "download", URL: "https://dl-v2.example.test/50mb"},
	}); err != nil {
		t.Fatalf("SaveTargets v2 failed: %v", err)
	}
	submitAndWait(true)
	if got := <-gotDownloadURL; got != "https://dl-v2.example.test/50mb" {
		t.Fatalf("task 2 DownloadURL = %q, want https://dl-v2.example.test/50mb", got)
	}

	// 4. Remove all download targets via Controller.SaveTargets -> cached slaveExecutor clears stale fallback URLs!
	if _, err := app.Controller().SaveTargets(ctx, "root", []control.TargetSpec{
		{Purpose: "latency", URL: "https://ping.example.test/204"},
	}); err != nil {
		t.Fatalf("SaveTargets clear download failed: %v", err)
	}
	state := submitAndWait(false)
	if state == model.TaskCompleted {
		t.Fatalf("expected download task to fail after removing all download targets, got state=%s", state)
	}
	select {
	case stale := <-gotDownloadURL:
		t.Fatalf("cached slaveExecutor sent stale deleted DownloadURL %q", stale)
	default:
	}
}
