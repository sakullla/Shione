package integration

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestBrowserOnlyStartupAndRevokeSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	cfg := Config{Role: RoleStandalone, DataDir: t.TempDir(), Control: Control{Listen: "127.0.0.1:0"}, Users: []User{{ID: "previously-authorized", Grant: true}}}
	if err := cfg.Normalize(); err != nil {
		t.Fatal(err)
	}
	if cfg.Control.APIAuth.Mode != "session" {
		t.Fatal(cfg.Control.APIAuth.Mode)
	}
	// Out-of-the-box startup succeeds even before any administrator exists,
	// entering browser first-run setup mode.
	app0, err := Start(ctx, cfg)
	if err != nil {
		t.Fatalf("expected zero-config startup to succeed: %v", err)
	}
	if needs, err := app0.Controller().NeedsSetup(ctx); err != nil || !needs {
		app0.Close()
		t.Fatalf("expected NeedsSetup=true, got %v %v", needs, err)
	}
	if err = app0.Close(); err != nil {
		t.Fatal(err)
	}
	ctrl, err := control.New(control.Config{Path: cfg.Control.DBPath, DisableGeoAutoUpdate: true})
	if err != nil {
		t.Fatal(err)
	}
	admin, err := ctrl.BootstrapAccount(ctx, "operator", "fixture-passphrase-129")
	if err != nil {
		t.Fatal(err)
	}
	if err = ctrl.Close(); err != nil {
		t.Fatal(err)
	}
	app, err := Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = app.Controller().Revoke(ctx, admin.ID, "previously-authorized"); err != nil {
		t.Fatal(err)
	}
	if err = app.Close(); err != nil {
		t.Fatal(err)
	}
	app, err = Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if _, err = app.Controller().Backends(ctx, "previously-authorized"); !control.IsCode(err, control.CodeForbidden) {
		t.Fatalf("revoked grant after restart: %v", err)
	}
	req, _ := http.NewRequest(http.MethodGet, app.ControlURL()+"/v1/tasks", nil)
	req.Header.Set(control.UserHeader, admin.ID)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatal(resp.Status)
	}
}

func TestBackendRoleAdvertisesDurableAttempts(t *testing.T) {
	ctx := context.Background()
	cfg := Config{Role: RoleBackend, DataDir: t.TempDir(), Backend: Worker{ID: "test-region", Listen: "127.0.0.1:0", Token: "fixture-worker"}}
	app, err := Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	remote := worker.NewRemoteExecutor(worker.RemoteOptions{BackendID: cfg.Backend.ID, Endpoint: app.WorkerURL(), Token: cfg.Backend.Token})
	caps, err := remote.Capabilities(ctx)
	if err != nil || !caps.Metered || !caps.Cancellation || !caps.Durable {
		t.Fatalf("capabilities = %+v, error = %v", caps, err)
	}
	if _, err = os.Stat(filepath.Join(cfg.DataDir, "worker-state", "attempts.sqlite")); err != nil {
		t.Fatal(err)
	}
}
