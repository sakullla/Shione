package control

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func newClockController(t *testing.T, clock *time.Time, mu *sync.Mutex) *Controller {
	t.Helper()
	dir := t.TempDir()
	ctrl, err := New(Config{
		Path:                 filepath.Join(dir, "control.db"),
		DisableGeoAutoUpdate: true,
		Now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return *clock
		},
		ExecutorFor: func(b Backend) (worker.Executor, error) {
			return worker.NewLocalExecutor(worker.LocalOptions{
				BackendID: b.ID,
				Targets:   b.Targets,
				StateDir:  filepath.Join(dir, "worker"),
			}), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ctrl.Close() })
	return ctrl
}

func TestSetupWizardAndLockout(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	ctrl := newClockController(t, &now, &mu)
	if _, err := ctrl.SeedConfiguredBackend(ctx, BackendInput{
		ID: "local-1", Name: "local", Kind: model.BackendLocal, State: model.BackendOnline,
	}); err != nil {
		t.Fatal(err)
	}

	st, err := ctrl.SetupStatusInfo(ctx)
	if err != nil || !st.NeedsSetup || st.RetentionDays != DefaultRetentionDays || len(st.TargetPresets) == 0 {
		t.Fatalf("unexpected setup status: %+v, err=%v", st, err)
	}

	days := 14
	acc, session, err := ctrl.CompleteSetup(ctx, SetupRequest{
		Username:      "alice",
		Name:          "Alice Admin",
		Password:      "strong-pass-123",
		PresetIDs:     []string{"basic"},
		RetentionDays: &days,
	})
	if err != nil {
		t.Fatalf("CompleteSetup: %v", err)
	}
	if acc.Role != RoleAdmin || acc.Username != "alice" || session.Token == "" || session.CSRF == "" {
		t.Fatalf("unexpected setup result: acc=%+v session=%+v", acc, session)
	}
	if got := ctrl.RetentionDays(ctx); got != 14 {
		t.Fatalf("retention days = %d, want 14", got)
	}
	// Verify local backend received preset targets immediately.
	backends, err := ctrl.AdminBackends(ctx, acc.ID)
	if err != nil || len(backends) != 1 || len(backends[0].Targets) == 0 {
		t.Fatalf("expected local backend to receive preset targets, got %+v err=%v", backends, err)
	}

	// Setup must be permanently locked now.
	st2, err := ctrl.SetupStatusInfo(ctx)
	if err != nil || st2.NeedsSetup || len(st2.TargetPresets) != 0 {
		t.Fatalf("setup should be locked without exposing presets: %+v err=%v", st2, err)
	}
	if _, _, err := ctrl.CompleteSetup(ctx, SetupRequest{
		Username: "mallory", Password: "another-password-1",
	}); !IsCode(err, CodeConflict) {
		t.Fatalf("expected conflict on second setup, got %v", err)
	}

	// Profile update & self-service password change.
	updated, err := ctrl.UpdateProfile(ctx, acc.ID, "Alice Ops")
	if err != nil || updated.Name != "Alice Ops" {
		t.Fatalf("UpdateProfile: %+v err=%v", updated, err)
	}
	if _, err := ctrl.ChangePassword(ctx, acc.ID, "wrong-old-pass", "new-strong-pass-9"); !IsCode(err, CodeUnauthorized) {
		t.Fatalf("expected unauthorized on wrong current password, got %v", err)
	}
	newSess, err := ctrl.ChangePassword(ctx, acc.ID, "strong-pass-123", "new-strong-pass-9")
	if err != nil || newSess.Token == "" || newSess.Token == session.Token {
		t.Fatalf("ChangePassword: %+v err=%v", newSess, err)
	}
	if _, err := ctrl.Login(ctx, "alice", "strong-pass-123"); !IsCode(err, CodeUnauthorized) {
		t.Fatalf("old password should fail, got %v", err)
	}
	if _, err := ctrl.Login(ctx, "alice", "new-strong-pass-9"); err != nil {
		t.Fatalf("new password login failed: %v", err)
	}
}

func TestRetentionTimedPurgeAndUsagePreservation(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	ctrl := newClockController(t, &now, &mu)
	admin, err := ctrl.BootstrapAccount(ctx, "admin", "secret-pass-123")
	if err != nil {
		t.Fatal(err)
	}
	pingSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer pingSrv.Close()
	if _, err := ctrl.RegisterBackend(ctx, admin.ID, BackendInput{
		ID: "local-1", Name: "Local", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{{Purpose: engine.PurposeLatency, URL: pingSrv.URL}},
	}); err != nil {
		t.Fatal(err)
	}

	submitAndRun := func(ephemeral bool) model.TaskStatus {
		t.Helper()
		st, err := ctrl.Submit(ctx, admin.ID, SubmitRequest{
			Input: InputRequest{
				Kind:  model.InputNativeYAML,
				Value: "proxies:\n  - {name: n1, type: socks5, server: 127.0.0.1, port: 1}\n",
			},
			Items:     []string{engine.ItemKernel},
			Backends:  []string{"local-1"},
			Ephemeral: ephemeral,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := ctrl.DispatchTask(ctx, st.TaskID); err != nil {
			t.Fatal(err)
		}
		return st
	}

	// Default retention must be 7 days.
	if got := ctrl.RetentionDays(ctx); got != 7 {
		t.Fatalf("default retention = %d, want 7", got)
	}

	// Create old task at Dec 1.
	oldTask := submitAndRun(false)

	// Advance 6 days to Dec 7 and create recent task.
	mu.Lock()
	now = now.Add(6 * 24 * time.Hour)
	mu.Unlock()
	recentTask := submitAndRun(false)

	// Advance 2 more days to Dec 9 (oldTask is 8 days old, recentTask is 2 days old).
	mu.Lock()
	now = now.Add(2 * 24 * time.Hour)
	mu.Unlock()

	purged, err := ctrl.PurgeExpiredTasks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if purged != 1 {
		t.Fatalf("purged = %d, want 1", purged)
	}
	tasks, err := ctrl.Tasks(ctx, admin.ID)
	if err != nil || len(tasks) != 1 || tasks[0].TaskID != recentTask.TaskID {
		t.Fatalf("expected only recentTask to remain, got %+v err=%v", tasks, err)
	}
	if _, err := ctrl.Status(ctx, admin.ID, oldTask.TaskID); !IsCode(err, CodeNotFound) {
		t.Fatalf("expected oldTask gone, got %v", err)
	}
	// Monthly usage counter must still count BOTH tasks (1 archived + 1 stored = 2).
	usage, err := ctrl.Usage(ctx, admin.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if usage.Used.Tasks != 2 {
		t.Fatalf("usage.Used.Tasks = %d, want 2 (preserved via usage_archive)", usage.Used.Tasks)
	}
}

func TestZeroRetentionEphemeralTasks(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	ctrl := newClockController(t, &now, &mu)
	admin, err := ctrl.BootstrapAccount(ctx, "admin", "secret-pass-123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.RegisterBackend(ctx, admin.ID, BackendInput{
		ID: "local-1", Name: "Local", Kind: model.BackendLocal, State: model.BackendOnline,
	}); err != nil {
		t.Fatal(err)
	}

	// Switch global retention to 0 (zero-retention).
	st, _, err := ctrl.SetRetentionDays(ctx, admin.ID, 0)
	if err != nil || st.Days != 0 {
		t.Fatalf("SetRetentionDays(0): %+v err=%v", st, err)
	}

	submitted, err := ctrl.Submit(ctx, admin.ID, SubmitRequest{
		Input: InputRequest{
			Kind:  model.InputNativeYAML,
			Value: "proxies:\n  - {name: secret-node, type: socks5, server: 127.0.0.1, port: 1}\n",
		},
		Items:    []string{engine.ItemKernel},
		Backends: []string{"local-1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !submitted.Ephemeral {
		t.Fatal("expected submitted task to be marked ephemeral")
	}
	if err := ctrl.DispatchTask(ctx, submitted.TaskID); err != nil {
		t.Fatal(err)
	}

	// SQLite must have ZERO rows in tasks, task_inputs, task_nodes, measurements!
	for _, table := range []string{"tasks", "task_inputs", "task_nodes", "measurements"} {
		var count int
		if err := ctrl.Store().db.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			t.Fatalf("table %s has %d rows in zero-retention mode, want 0", table, count)
		}
	}

	// Still readable in-memory during 15-minute viewing window!
	status, err := ctrl.Status(ctx, admin.ID, submitted.TaskID)
	if err != nil || !status.Ephemeral || status.ExpiresAt == nil || status.State != model.TaskCompleted {
		t.Fatalf("unexpected ephemeral status: %+v err=%v", status, err)
	}
	res, err := ctrl.Result(ctx, admin.ID, submitted.TaskID)
	if err != nil || !res.Ephemeral || len(res.Measurements) == 0 {
		t.Fatalf("unexpected ephemeral result: %+v err=%v", res, err)
	}
	// Usage counter still tracked via usage_archive!
	usage, err := ctrl.Usage(ctx, admin.ID, "")
	if err != nil || usage.Used.Tasks != 1 {
		t.Fatalf("usage = %+v err=%v, want 1 task", usage, err)
	}

	// Explicit destroy wipes it immediately.
	if err := ctrl.DeleteTask(ctx, admin.ID, submitted.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.Status(ctx, admin.ID, submitted.TaskID); !IsCode(err, CodeNotFound) {
		t.Fatalf("expected 404 after destroy, got %v", err)
	}
}

func TestQualityNATPresetUsesKeylessIPQualitySourcesWithFallback(t *testing.T) {
	var preset *TargetPreset
	for _, p := range TargetPresets() {
		if p.ID == "quality_nat" {
			cp := p
			preset = &cp
			break
		}
	}
	if preset == nil {
		t.Fatal("quality_nat preset missing")
	}
	var ipRiskURLs []string
	var stunCount int
	for _, tgt := range preset.Targets {
		switch tgt.Purpose {
		case "ip_risk":
			ipRiskURLs = append(ipRiskURLs, tgt.URL)
		case "udp_echo":
			stunCount++
		}
	}
	if stunCount < 2 {
		t.Fatalf("quality_nat stun targets = %d, want >= 2", stunCount)
	}
	want := []string{
		"https://my.ippure.com/v1/info",
		"http://ip-api.com/json/?fields=status,countryCode,isp,org,as,mobile,proxy,hosting",
	}
	if len(ipRiskURLs) != len(want) || ipRiskURLs[0] != want[0] || ipRiskURLs[1] != want[1] {
		t.Fatalf("quality_nat ip_risk URLs = %v, want %v", ipRiskURLs, want)
	}
	if _, err := toEngineTargets(preset.Targets); err != nil {
		t.Fatalf("toEngineTargets(quality_nat) failed: %v", err)
	}
}
