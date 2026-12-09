package control

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestSpaceDefaultPreferencesAndGroupPolicyValidation(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOnline)
	hiddenTrue := true
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b_hidden", Name: "Hidden", Kind: model.BackendLocal, State: model.BackendOnline, Hidden: &hiddenTrue,
		Targets: []engine.Target{{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:1/lat"}},
	}); err != nil {
		t.Fatal(err)
	}

	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	// 1. PUT /v1/preferences validates default_items and default_backends.
	status, body := apiDo(t, api.URL, http.MethodPut, "/v1/preferences", "alice", UserPreferences{
		DefaultItems: []string{"nonexistent.item"},
	})
	if status != http.StatusBadRequest {
		t.Fatalf("unknown default_items status=%d body=%s, want 400", status, body)
	}
	status, body = apiDo(t, api.URL, http.MethodPut, "/v1/preferences", "alice", UserPreferences{
		DefaultBackends: []string{"unknown_backend"},
	})
	if status != http.StatusBadRequest {
		t.Fatalf("unknown default_backends status=%d body=%s, want 400", status, body)
	}
	status, body = apiDo(t, api.URL, http.MethodPut, "/v1/preferences", "alice", UserPreferences{
		DefaultBackends: []string{"b_hidden"},
	})
	if status != http.StatusForbidden {
		t.Fatalf("hidden default_backends status=%d body=%s, want 403", status, body)
	}
	status, body = apiDo(t, api.URL, http.MethodPut, "/v1/preferences", "alice", UserPreferences{
		DefaultBackends: []string{"b1", "b2"}, // MaxBackends == 1
	})
	if status != http.StatusBadRequest || !strings.Contains(string(body), "max_backends") {
		t.Fatalf("too many default_backends status=%d body=%s, want 400", status, body)
	}

	// Valid personal default_items & default_backends persist via PUT /v1/preferences.
	status, body = apiDo(t, api.URL, http.MethodPut, "/v1/preferences", "alice", UserPreferences{
		DefaultItems:    []string{engine.ItemTCPPing, engine.ItemHTTP},
		DefaultBackends: []string{"b2"},
	})
	if status != http.StatusOK {
		t.Fatalf("save valid preferences status=%d body=%s", status, body)
	}
	gotPrefs, err := env.ctrl.GetUserPreferences(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(gotPrefs.DefaultItems, []string{engine.ItemTCPPing, engine.ItemHTTP}) || !slices.Equal(gotPrefs.DefaultBackends, []string{"b2"}) {
		t.Fatalf("persisted prefs = %+v", gotPrefs)
	}

	// Clearing default_backends to empty slice persists cleanly.
	status, body = apiDo(t, api.URL, http.MethodPut, "/v1/preferences", "alice", UserPreferences{
		DefaultItems:    []string{engine.ItemTCPPing},
		DefaultBackends: []string{},
	})
	if status != http.StatusOK {
		t.Fatalf("clear default_backends status=%d body=%s", status, body)
	}
	gotPrefs, err = env.ctrl.GetUserPreferences(ctx, "alice")
	if err != nil || len(gotPrefs.DefaultBackends) != 0 {
		t.Fatalf("cleared prefs = %+v err=%v", gotPrefs, err)
	}

	// 2. Group policy PUT /v1/groups/{id}/policy validates default_items and default_backends.
	groupID := "-100991"
	if err := env.ctrl.SeedConfiguredUser(ctx, UserInput{ID: "7001", Name: "grp-admin", Role: RoleUser}, true); err != nil {
		t.Fatal(err)
	}
	env.ctrl.SetGroupMemberVerifier(func(ctx context.Context, gid, tgID string) (GroupMembership, error) {
		return GroupMembership{Member: true, Admin: tgID == "7001"}, nil
	})
	if _, err := env.ctrl.AllocateGroup(ctx, "root", GroupAllocation{
		ID: groupID, Name: "Test Group", Enabled: true,
		Backends: []string{"b1", "b2"},
		Limits:   GroupLimits{Tasks: -1, UploadBytes: -1, DownloadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}

	// Reject unknown default_items in group policy.
	status, body = apiDo(t, api.URL, http.MethodPut, "/v1/groups/"+groupID+"/policy", "7001", GroupPolicy{
		Enabled:      true,
		Backends:     []string{"b1", "b2"},
		Limits:       GroupLimits{Tasks: -1, UploadBytes: -1, DownloadBytes: -1},
		DefaultItems: []string{"unknown.metric"},
	})
	if status != http.StatusBadRequest {
		t.Fatalf("group unknown default_items status=%d body=%s, want 400", status, body)
	}

	// Reject default_backend not enabled in group policy.
	status, body = apiDo(t, api.URL, http.MethodPut, "/v1/groups/"+groupID+"/policy", "7001", GroupPolicy{
		Enabled:         true,
		Backends:        []string{"b1"},
		Limits:          GroupLimits{Tasks: -1, UploadBytes: -1, DownloadBytes: -1},
		DefaultBackends: []string{"b2"},
	})
	if status != http.StatusBadRequest {
		t.Fatalf("group unenabled default_backend status=%d body=%s, want 400", status, body)
	}

	// Reject default_backends exceeding MaxBackends (1).
	status, body = apiDo(t, api.URL, http.MethodPut, "/v1/groups/"+groupID+"/policy", "7001", GroupPolicy{
		Enabled:         true,
		Backends:        []string{"b1", "b2"},
		Limits:          GroupLimits{Tasks: -1, UploadBytes: -1, DownloadBytes: -1},
		DefaultBackends: []string{"b1", "b2"},
	})
	if status != http.StatusBadRequest {
		t.Fatalf("group too many default_backends status=%d body=%s, want 400", status, body)
	}

	// Valid group policy persists default_items & default_backends.
	status, body = apiDo(t, api.URL, http.MethodPut, "/v1/groups/"+groupID+"/policy", "7001", GroupPolicy{
		Enabled:         true,
		Backends:        []string{"b1", "b2"},
		Limits:          GroupLimits{Tasks: -1, UploadBytes: -1, DownloadBytes: -1},
		DefaultItems:    []string{engine.ItemTCPPing, engine.ItemPacketLoss},
		DefaultBackends: []string{"b2"},
	})
	if status != http.StatusOK {
		t.Fatalf("valid group policy status=%d body=%s", status, body)
	}
	grp, err := env.ctrl.Group(ctx, groupID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(grp.Policy.DefaultItems, []string{engine.ItemTCPPing, engine.ItemPacketLoss}) || !slices.Equal(grp.Policy.DefaultBackends, []string{"b2"}) {
		t.Fatalf("persisted group policy = %+v", grp.Policy)
	}

	// 3. AllocateGroup shrinking allocation prunes removed backend from Policy.DefaultBackends.
	updated, err := env.ctrl.AllocateGroup(ctx, "root", GroupAllocation{
		ID: groupID, Name: "Test Group", Enabled: true,
		Backends: []string{"b1"},
		Limits:   GroupLimits{Tasks: -1, UploadBytes: -1, DownloadBytes: -1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(updated.Policy.DefaultBackends) != 0 {
		t.Fatalf("shrunk allocation should prune DefaultBackends, got %v", updated.Policy.DefaultBackends)
	}

	// 4. Deleting a backend prunes it from group Policy.DefaultBackends.
	if _, err := env.ctrl.ConfigureGroup(ctx, "7001", groupID, GroupPolicy{
		Enabled: true, Backends: []string{"b1"}, Limits: GroupLimits{Tasks: -1, UploadBytes: -1, DownloadBytes: -1},
		DefaultBackends: []string{"b1"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.deleteBackendRecord(ctx, "root", "b1"); err != nil {
		t.Fatal(err)
	}
	grpAfterDel, err := env.ctrl.Group(ctx, groupID)
	if err != nil {
		t.Fatal(err)
	}
	if len(grpAfterDel.Policy.DefaultBackends) != 0 {
		t.Fatalf("deleted backend should be pruned from DefaultBackends, got %v", grpAfterDel.Policy.DefaultBackends)
	}

	// 5. Legacy JSON rows without default_items / default_backends decode cleanly.
	if _, err := env.ctrl.store.db.ExecContext(ctx, `INSERT INTO user_preferences(user_id, prefs_json, updated_at) VALUES(?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET prefs_json=excluded.prefs_json, updated_at=excluded.updated_at`,
		"alice", `{"last_backends":["b2"],"last_items":["`+engine.ItemTCPPing+`"]}`, time.Now().UnixNano()); err != nil {
		t.Fatal(err)
	}
	legacyPrefs, err := env.ctrl.GetUserPreferences(ctx, "alice")
	if err != nil {
		t.Fatalf("legacy prefs load failed: %v", err)
	}
	if !slices.Equal(legacyPrefs.LastItems, []string{engine.ItemTCPPing}) || len(legacyPrefs.DefaultItems) != 0 || len(legacyPrefs.DefaultBackends) != 0 {
		t.Fatalf("unexpected legacy prefs = %+v", legacyPrefs)
	}
}

func TestResolveDefaultBackendsAndDirectSubmitPolicy(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	items := []string{engine.ItemTCPPing}

	// 0 online backends -> mode "none", DirectSubmit -> CodeBackendOffline.
	env.registerBackend("b1", model.BackendOffline)
	cat, err := env.ctrl.Catalog(ctx, "alice", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if cat.BackendSelectionMode != BackendSelectionNone || len(cat.DefaultBackends) != 0 || cat.BackendState != CatalogBackendsOffline {
		t.Fatalf("0 online: mode=%q defaults=%v state=%q", cat.BackendSelectionMode, cat.DefaultBackends, cat.BackendState)
	}
	if _, err := env.ctrl.DirectSubmit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: items}); !IsCode(err, CodeBackendOffline) {
		t.Fatalf("0 online DirectSubmit err = %v, want %s", err, CodeBackendOffline)
	}

	// 1 online backend (b1 online, b2 offline) -> mode "auto_single", auto-selects b1.
	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOffline)
	cat, err = env.ctrl.Catalog(ctx, "alice", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if cat.BackendSelectionMode != BackendSelectionAutoSingle || !slices.Equal(cat.DefaultBackends, []string{"b1"}) || cat.BackendState != CatalogBackendsOK {
		t.Fatalf("1 online: mode=%q defaults=%v state=%q", cat.BackendSelectionMode, cat.DefaultBackends, cat.BackendState)
	}
	st, err := env.ctrl.DirectSubmit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: items})
	if err != nil || !slices.Equal(st.Backends, []string{"b1"}) {
		t.Fatalf("1 online DirectSubmit st=%+v err=%v", st, err)
	}

	// 2 online backends, unpinned -> mode "manual_required", DefaultBackends=[], BackendState=ok, DirectSubmit rejected with CodeInvalid.
	env.registerBackend("b2", model.BackendOnline)
	cat, err = env.ctrl.Catalog(ctx, "alice", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if cat.BackendSelectionMode != BackendSelectionManualRequired || len(cat.DefaultBackends) != 0 || cat.BackendState != CatalogBackendsOK {
		t.Fatalf("2 online unpinned: mode=%q defaults=%v state=%q", cat.BackendSelectionMode, cat.DefaultBackends, cat.BackendState)
	}
	if len(cat.Items) == 0 {
		t.Fatalf("2 online unpinned: expected items from union of online backends, got empty")
	}
	if _, err := env.ctrl.DirectSubmit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: items}); !IsCode(err, CodeInvalid) {
		t.Fatalf("2 online unpinned DirectSubmit err = %v, want %s", err, CodeInvalid)
	}

	// 2 online backends with LastBackends set -> STILL manual_required.
	if _, err := env.ctrl.SaveUserPreferences(ctx, "alice", UserPreferences{LastBackends: []string{"b2"}}); err != nil {
		t.Fatal(err)
	}
	cat, err = env.ctrl.Catalog(ctx, "alice", "", nil)
	if err != nil || cat.BackendSelectionMode != BackendSelectionManualRequired || len(cat.DefaultBackends) != 0 {
		t.Fatalf("2 online last_backends only: mode=%q defaults=%v err=%v", cat.BackendSelectionMode, cat.DefaultBackends, err)
	}

	// 2 online backends with explicit DefaultBackends pinned to b2 -> mode "pinned", DirectSubmit succeeds on b2.
	if _, err := env.ctrl.SaveUserPreferences(ctx, "alice", UserPreferences{DefaultBackends: []string{"b2"}}); err != nil {
		t.Fatal(err)
	}
	cat, err = env.ctrl.Catalog(ctx, "alice", "", nil)
	if err != nil || cat.BackendSelectionMode != BackendSelectionPinned || !slices.Equal(cat.DefaultBackends, []string{"b2"}) || !slices.Equal(cat.DefaultBackendsPinned, []string{"b2"}) {
		t.Fatalf("2 online pinned: mode=%q defaults=%v pinned=%v err=%v", cat.BackendSelectionMode, cat.DefaultBackends, cat.DefaultBackendsPinned, err)
	}
	st, err = env.ctrl.DirectSubmit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: items})
	if err != nil || !slices.Equal(st.Backends, []string{"b2"}) {
		t.Fatalf("2 online pinned DirectSubmit st=%+v err=%v", st, err)
	}

	// 3 backends where pinned b2 goes offline and b1+b3 remain online -> manual_required with DefaultBackendsPinned=[b2].
	env.registerBackend("b3", model.BackendOnline)
	env.registerBackend("b2", model.BackendOffline)
	cat, err = env.ctrl.Catalog(ctx, "alice", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if cat.BackendSelectionMode != BackendSelectionManualRequired || len(cat.DefaultBackends) != 0 || !slices.Equal(cat.DefaultBackendsPinned, []string{"b2"}) {
		t.Fatalf("pinned offline: mode=%q defaults=%v pinned=%v", cat.BackendSelectionMode, cat.DefaultBackends, cat.DefaultBackendsPinned)
	}
	if _, err := env.ctrl.DirectSubmit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: items}); !IsCode(err, CodeInvalid) {
		t.Fatalf("pinned offline DirectSubmit err = %v, want %s", err, CodeInvalid)
	}
}

func TestDefaultItemsResolutionPrecedenceAndIsolation(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOnline)

	// 1. Personal fallback to built-in fast preset.
	cat, err := env.ctrl.LightCatalog(ctx, "alice", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if cat.DefaultItemsSource != DefaultItemsSourcePreset || len(cat.DefaultItems) == 0 {
		t.Fatalf("initial personal default_items=%v source=%q", cat.DefaultItems, cat.DefaultItemsSource)
	}

	// 2. Personal LastItems fallback when no custom DefaultItems or default rule exists.
	if _, err := env.ctrl.SaveUserPreferences(ctx, "alice", UserPreferences{
		LastItems: []string{engine.ItemHTTP},
	}); err != nil {
		t.Fatal(err)
	}
	cat, err = env.ctrl.LightCatalog(ctx, "alice", "", nil)
	if err != nil || cat.DefaultItemsSource != DefaultItemsSourceCustom || !slices.Equal(cat.DefaultItems, []string{engine.ItemHTTP}) {
		t.Fatalf("personal last_items fallback: items=%v source=%q err=%v", cat.DefaultItems, cat.DefaultItemsSource, err)
	}

	// 3. Personal is_default rule overrides LastItems.
	rDefault, err := env.ctrl.SaveRule(ctx, "alice", RuleInput{
		Name: "Personal Default Rule", IsDefault: true, Backends: []string{"b1"},
		Items: []string{engine.ItemTCPPing, engine.ItemPacketLoss},
	})
	if err != nil {
		t.Fatal(err)
	}
	cat, err = env.ctrl.LightCatalog(ctx, "alice", "", nil)
	if err != nil || cat.DefaultItemsSource != DefaultItemsSourceRule || !slices.Equal(cat.DefaultItems, []string{engine.ItemTCPPing, engine.ItemPacketLoss}) {
		t.Fatalf("personal is_default rule: items=%v source=%q err=%v", cat.DefaultItems, cat.DefaultItemsSource, err)
	}

	// 4. Personal DefaultRuleID overrides is_default rule.
	rExplicit, err := env.ctrl.SaveRule(ctx, "alice", RuleInput{
		Name: "Explicit Rule", Backends: []string{"b1"},
		Items: []string{engine.ItemTCPPing},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.SaveUserPreferences(ctx, "alice", UserPreferences{
		DefaultRuleID: rExplicit.ID,
		LastItems:     []string{engine.ItemHTTP},
	}); err != nil {
		t.Fatal(err)
	}
	cat, err = env.ctrl.LightCatalog(ctx, "alice", "", nil)
	if err != nil || cat.DefaultItemsSource != DefaultItemsSourceRule || !slices.Equal(cat.DefaultItems, []string{engine.ItemTCPPing}) {
		t.Fatalf("personal DefaultRuleID: items=%v source=%q err=%v", cat.DefaultItems, cat.DefaultItemsSource, err)
	}

	// 5. Personal DefaultItems overrides DefaultRuleID, is_default rule and LastItems.
	if _, err := env.ctrl.SaveUserPreferences(ctx, "alice", UserPreferences{
		DefaultRuleID:   rDefault.ID,
		DefaultItems:    []string{engine.ItemHTTP, engine.ItemPacketLoss},
		DefaultBackends: []string{"b1"},
		LastItems:       []string{engine.ItemTCPPing},
	}); err != nil {
		t.Fatal(err)
	}
	cat, err = env.ctrl.LightCatalog(ctx, "alice", "", nil)
	if err != nil || cat.DefaultItemsSource != DefaultItemsSourceCustom || !slices.Equal(cat.DefaultItems, []string{engine.ItemHTTP, engine.ItemPacketLoss}) {
		t.Fatalf("personal DefaultItems: items=%v source=%q err=%v", cat.DefaultItems, cat.DefaultItemsSource, err)
	}

	// 6. Group space strict isolation: personal DefaultItems/DefaultBackends/DefaultRuleID NEVER leak into group!
	groupID := "-100992"
	if err := env.ctrl.SeedConfiguredUser(ctx, UserInput{ID: "7002", Name: "member", Role: RoleUser}, true); err != nil {
		t.Fatal(err)
	}
	// Save rich personal prefs on 7002.
	if _, err := env.ctrl.SaveUserPreferences(ctx, "7002", UserPreferences{
		DefaultItems:    []string{engine.ItemPacketLoss},
		DefaultBackends: []string{"b1"},
		LastItems:       []string{engine.ItemHTTP},
	}); err != nil {
		t.Fatal(err)
	}
	env.ctrl.SetGroupMemberVerifier(func(ctx context.Context, gid, tgID string) (GroupMembership, error) {
		return GroupMembership{Member: true, Admin: true}, nil
	})
	if _, err := env.ctrl.AllocateGroup(ctx, "root", GroupAllocation{
		ID: groupID, Name: "Iso Group", Enabled: true,
		Backends: []string{"b1", "b2"},
		Limits:   GroupLimits{Tasks: -1, UploadBytes: -1, DownloadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}

	// Group has no DefaultItems/DefaultBackends/rules -> must fall back to preset & manual_required (NOT 7002's personal prefs!).
	gCat, err := env.ctrl.LightCatalog(ctx, "7002", groupID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if gCat.DefaultItemsSource != DefaultItemsSourcePreset || gCat.BackendSelectionMode != BackendSelectionManualRequired || len(gCat.DefaultBackends) != 0 {
		t.Fatalf("group must not inherit personal prefs: items=%v source=%q mode=%q defaults=%v", gCat.DefaultItems, gCat.DefaultItemsSource, gCat.BackendSelectionMode, gCat.DefaultBackends)
	}

	// Group is_default rule overrides preset.
	if _, err := env.ctrl.SaveRule(ctx, "7002", RuleInput{
		GroupID: groupID, Name: "Group Rule", IsDefault: true, Backends: []string{"b2"},
		Items: []string{engine.ItemTCPPing},
	}); err != nil {
		t.Fatal(err)
	}
	gCat, err = env.ctrl.LightCatalog(ctx, "7002", groupID, nil)
	if err != nil || gCat.DefaultItemsSource != DefaultItemsSourceRule || !slices.Equal(gCat.DefaultItems, []string{engine.ItemTCPPing}) {
		t.Fatalf("group is_default rule: items=%v source=%q err=%v", gCat.DefaultItems, gCat.DefaultItemsSource, err)
	}

	// Group Policy.DefaultItems & Policy.DefaultBackends override group rule.
	if _, err := env.ctrl.ConfigureGroup(ctx, "7002", groupID, GroupPolicy{
		Enabled: true, Backends: []string{"b1", "b2"}, Limits: GroupLimits{Tasks: -1, UploadBytes: -1, DownloadBytes: -1},
		DefaultItems:    []string{engine.ItemTCPPing, engine.ItemHTTP},
		DefaultBackends: []string{"b2"},
	}); err != nil {
		t.Fatal(err)
	}
	gCat, err = env.ctrl.LightCatalog(ctx, "7002", groupID, nil)
	if err != nil || gCat.DefaultItemsSource != DefaultItemsSourceCustom ||
		!slices.Equal(gCat.DefaultItems, []string{engine.ItemTCPPing, engine.ItemHTTP}) ||
		gCat.BackendSelectionMode != BackendSelectionPinned || !slices.Equal(gCat.DefaultBackends, []string{"b2"}) {
		t.Fatalf("group policy defaults: items=%v source=%q mode=%q defaults=%v err=%v",
			gCat.DefaultItems, gCat.DefaultItemsSource, gCat.BackendSelectionMode, gCat.DefaultBackends, err)
	}
}

func TestSQLiteWALAndReadPool(t *testing.T) {
	// 1. File-backed database enables WAL, synchronous=NORMAL, temp_store=MEMORY and separate readDB pool.
	dbPath := filepath.Join(t.TempDir(), "wal-test.db")
	store, err := OpenStore(dbPath)
	if err != nil {
		t.Fatalf("OpenStore file failed: %v", err)
	}
	defer store.Close()

	if store.readDB == nil || store.readDB == store.db {
		t.Fatalf("expected distinct readDB pool for file-backed SQLite")
	}

	var journalMode string
	if err := store.db.QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(journalMode, "wal") {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}
	var syncMode int
	if err := store.db.QueryRow("PRAGMA synchronous").Scan(&syncMode); err != nil {
		t.Fatal(err)
	}
	if syncMode != 1 { // 1 == NORMAL
		t.Fatalf("synchronous = %d, want 1 (NORMAL)", syncMode)
	}
	var tempStore int
	if err := store.db.QueryRow("PRAGMA temp_store").Scan(&tempStore); err != nil {
		t.Fatal(err)
	}
	if tempStore != 2 { // 2 == MEMORY
		t.Fatalf("temp_store = %d, want 2 (MEMORY)", tempStore)
	}

	// Write via write DB and read concurrently via read pool.
	if err := store.putUser("", "u1", "Alice", RoleAdmin, time.Now()); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			u, uErr := store.loadUser("u1")
			if uErr != nil || u.ID != "u1" {
				errs <- uErr
			}
		}()
	}
	wg.Wait()
	close(errs)
	for rErr := range errs {
		if rErr != nil {
			t.Fatalf("concurrent read pool error: %v", rErr)
		}
	}

	// readDB must reject writes (mode=ro / query_only=ON).
	if _, err := store.readDB.Exec("INSERT INTO users(id, name, role, created_at) VALUES('u2','Bob','user',1)"); err == nil {
		t.Fatalf("expected readDB to reject write statement")
	}

	// 2. In-memory database shares single connection (readDB == db).
	memStore, err := OpenStore(":memory:")
	if err != nil {
		t.Fatalf("OpenStore :memory: failed: %v", err)
	}
	defer memStore.Close()
	if memStore.readDB != memStore.db {
		t.Fatalf("expected :memory: store to reuse primary db as readDB")
	}
}

func TestLightCatalogSingleAuthAndAvailabilityCacheInvalidation(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b1", Name: "b1", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:1/lat"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.SeedConfiguredUser(ctx, UserInput{ID: "7003", Name: "grp-user", Role: RoleUser}, true); err != nil {
		t.Fatal(err)
	}
	groupID := "-100993"
	var verifyCalls atomic.Int32
	env.ctrl.SetGroupMemberVerifier(func(ctx context.Context, gid, tgID string) (GroupMembership, error) {
		verifyCalls.Add(1)
		return GroupMembership{Member: true, Admin: false}, nil
	})
	if _, err := env.ctrl.AllocateGroup(ctx, "root", GroupAllocation{
		ID: groupID, Name: "Perf Group", Enabled: true,
		Backends: []string{"b1"},
		Limits:   GroupLimits{Tasks: 100, UploadBytes: -1, DownloadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}

	// LightCatalog invokes memberVerifier at most once and skips Usage().
	verifyCalls.Store(0)
	light, err := env.ctrl.LightCatalog(ctx, "7003", groupID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := verifyCalls.Load(); got != 1 {
		t.Fatalf("LightCatalog memberVerifier calls = %d, want 1", got)
	}
	if light.Usage.Period != "" {
		t.Fatalf("LightCatalog should skip Usage scan, got period=%q", light.Usage.Period)
	}

	// Full Catalog also invokes memberVerifier at most once and includes Usage().
	verifyCalls.Store(0)
	full, err := env.ctrl.Catalog(ctx, "7003", groupID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := verifyCalls.Load(); got != 1 {
		t.Fatalf("Catalog memberVerifier calls = %d, want 1", got)
	}
	if full.Usage.Period == "" {
		t.Fatalf("Catalog should include Usage period")
	}

	// Verify availability cache invalidates immediately when backend targets change.
	if got := light.BackendItems["b1"][engine.ItemDownload]; got != "unavailable" {
		t.Fatalf("initial b1 download = %q, want unavailable", got)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b1", Name: "b1", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:1/lat"},
			{Purpose: engine.PurposeDownload, URL: "http://127.0.0.1:1/dl", SizeBytes: 1 << 20},
		},
	}); err != nil {
		t.Fatal(err)
	}
	light2, err := env.ctrl.LightCatalog(ctx, "7003", groupID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := light2.BackendItems["b1"][engine.ItemDownload]; got != "available" {
		t.Fatalf("after target update b1 download = %q, want available", got)
	}
}

type countingCapsExecutor struct {
	meteredStub
	calls atomic.Int32
}

func (e *countingCapsExecutor) Capabilities(context.Context) (worker.Capabilities, error) {
	e.calls.Add(1)
	return worker.Capabilities{Durable: true, Metered: true, Cancellation: true, MultiThreadSpeed: true}, nil
}

func TestCapabilitiesCacheTTLAndInvalidation(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	fakeNow := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	env.ctrl.now = func() time.Time { return fakeNow }
	env.setupUsers("alice")
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b1", Name: "Remote1", Kind: model.BackendRemote, Address: "http://127.0.0.1:19991", State: model.BackendOnline,
	}); err != nil {
		t.Fatal(err)
	}
	stub := &countingCapsExecutor{}
	env.executors["b1"] = stub

	req := PreviewRequest{Input: yamlInput(), Items: []string{engine.ItemDownload}, Backends: []string{"b1"}}
	// 1st Preview triggers 1 live Capabilities() RPC.
	if _, err := env.ctrl.Preview(ctx, "alice", req); err != nil {
		t.Fatal(err)
	}
	if got := stub.calls.Load(); got != 1 {
		t.Fatalf("after 1st preview Capabilities calls = %d, want 1", got)
	}

	// 2nd Preview within 30s hits cache (0 extra RPCs).
	fakeNow = fakeNow.Add(10 * time.Second)
	if _, err := env.ctrl.Preview(ctx, "alice", req); err != nil {
		t.Fatal(err)
	}
	if got := stub.calls.Load(); got != 1 {
		t.Fatalf("after 2nd preview within 30s Capabilities calls = %d, want 1", got)
	}

	// Advance clock past 30s TTL -> refreshes with a 2nd RPC.
	fakeNow = fakeNow.Add(25 * time.Second)
	if _, err := env.ctrl.Preview(ctx, "alice", req); err != nil {
		t.Fatal(err)
	}
	if got := stub.calls.Load(); got != 2 {
		t.Fatalf("after TTL expiry Capabilities calls = %d, want 2", got)
	}

	// Backend update invalidates cache immediately even within 30s.
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b1", Name: "Remote1-Updated", Kind: model.BackendRemote, Address: "http://127.0.0.1:19991", State: model.BackendOnline,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.Preview(ctx, "alice", req); err != nil {
		t.Fatal(err)
	}
	if got := stub.calls.Load(); got != 3 {
		t.Fatalf("after backend update Capabilities calls = %d, want 3", got)
	}

	// Agent reconnect/detach also invalidates capabilities cache immediately.
	s := &agentSession{backendID: "b1", done: make(chan struct{})}
	if _, ok := env.ctrl.agents.attach(s); !ok {
		t.Fatal("attach failed")
	}
	if _, err := env.ctrl.Preview(ctx, "alice", req); err != nil {
		t.Fatal(err)
	}
	if got := stub.calls.Load(); got != 4 {
		t.Fatalf("after agent attach Capabilities calls = %d, want 4", got)
	}
	env.ctrl.agents.detach(s)
	env.ctrl.agents.active.Done()
	if _, err := env.ctrl.Preview(ctx, "alice", req); err != nil {
		t.Fatal(err)
	}
	if got := stub.calls.Load(); got != 5 {
		t.Fatalf("after agent detach Capabilities calls = %d, want 5", got)
	}
}

func TestReportPreferencesViewModeAndHTTPQuery(t *testing.T) {
	// 1. model.ReportPreferences ViewMode JSON, IsEmpty, Validate, Normalized, Merge.
	var p model.ReportPreferences
	if !p.IsEmpty() {
		t.Fatalf("zero ReportPreferences should be empty")
	}
	p.ViewMode = " TOPOLOGY "
	if p.IsEmpty() {
		t.Fatalf("ReportPreferences with ViewMode should not be empty")
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("valid ViewMode failed validation: %v", err)
	}
	if norm := p.Normalized(); norm.ViewMode != model.ReportViewTopology {
		t.Fatalf("Normalized ViewMode = %q, want %q", norm.ViewMode, model.ReportViewTopology)
	}
	raw, err := json.Marshal(p.Normalized())
	if err != nil {
		t.Fatal(err)
	}
	var decoded model.ReportPreferences
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.ViewMode != model.ReportViewTopology {
		t.Fatalf("decoded ViewMode = %q, want %q", decoded.ViewMode, model.ReportViewTopology)
	}
	merged := model.DefaultReportPreferences().Merge(model.ReportPreferences{ViewMode: model.ReportViewTopology})
	if merged.ViewMode != model.ReportViewTopology {
		t.Fatalf("merged ViewMode = %q, want %q", merged.ViewMode, model.ReportViewTopology)
	}
	if err := (model.ReportPreferences{ViewMode: "bogus"}).Validate(); err == nil {
		t.Fatalf("expected invalid ViewMode to fail validation")
	}

	// 2. HTTP GET /v1/tasks/{id}/report.png parses ?view=topology / ?view=matrix and rejects ?view=bad.
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)

	st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, st.TaskID); err != nil {
		t.Fatal(err)
	}

	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	// Verify ResolveTaskReportPreferences carries ViewMode through precedence.
	resolved, err := env.ctrl.ResolveTaskReportPreferences(ctx, "alice", "", model.ReportPreferences{ViewMode: model.ReportViewTopology})
	if err != nil || resolved.ViewMode != model.ReportViewTopology {
		t.Fatalf("ResolveTaskReportPreferences = %+v err=%v", resolved, err)
	}

	status, body := apiDo(t, api.URL, http.MethodGet, "/v1/tasks/"+st.TaskID+"/report.png?view=topology", "alice", nil)
	if status != http.StatusOK || len(body) < 8 {
		t.Fatalf("GET report.png?view=topology status=%d len=%d", status, len(body))
	}
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/tasks/"+st.TaskID+"/report.png?view=matrix", "alice", nil)
	if status != http.StatusOK || len(body) < 8 {
		t.Fatalf("GET report.png?view=matrix status=%d len=%d", status, len(body))
	}
	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/tasks/"+st.TaskID+"/report.png?view=invalid", "alice", nil)
	if status != http.StatusBadRequest {
		t.Fatalf("GET report.png?view=invalid status=%d body=%s, want 400", status, body)
	}
}

func TestDeleteBackendPrunesUserPreferencesDefaultBackends(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOnline)
	env.registerBackend("b3", model.BackendOnline)

	// Allow up to 2 backends so LastBackends retains both b1 and b2.
	if _, err := env.ctrl.SaveTaskSettings(ctx, "root", TaskSettings{MaxBackends: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.SaveUserPreferences(ctx, "alice", UserPreferences{
		DefaultBackends: []string{"b1"},
		LastBackends:    []string{"b1", "b2"},
		DefaultItems:    []string{engine.ItemTCPPing},
	}); err != nil {
		t.Fatal(err)
	}

	// Admin deletes b1.
	if err := env.ctrl.DeleteBackend(ctx, "root", "b1"); err != nil {
		t.Fatal(err)
	}

	// b1 must be pruned from both DefaultBackends and LastBackends while keeping b2 and DefaultItems.
	prefs, err := env.ctrl.GetUserPreferences(ctx, "alice")
	if err != nil {
		t.Fatal(err)
	}
	if len(prefs.DefaultBackends) != 0 {
		t.Fatalf("DefaultBackends after delete = %v, want empty", prefs.DefaultBackends)
	}
	if !slices.Equal(prefs.LastBackends, []string{"b2"}) {
		t.Fatalf("LastBackends after delete = %v, want [b2]", prefs.LastBackends)
	}
	if !slices.Equal(prefs.DefaultItems, []string{engine.ItemTCPPing}) {
		t.Fatalf("DefaultItems unexpectedly modified: %v", prefs.DefaultItems)
	}

	// Round-trip PUT /v1/preferences updating unrelated ReportPrefs must succeed (HTTP 200).
	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()
	prefs.ReportPrefs.Theme = model.ReportThemeDark
	status, body := apiDo(t, api.URL, http.MethodPut, "/v1/preferences", "alice", prefs)
	if status != http.StatusOK {
		t.Fatalf("round-trip PUT /v1/preferences after backend delete status=%d body=%s, want 200", status, body)
	}

	// Catalog gracefully falls back to manual_required with remaining 2 online backends.
	cat, err := env.ctrl.LightCatalog(ctx, "alice", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if cat.BackendSelectionMode != BackendSelectionManualRequired || len(cat.DefaultBackends) != 0 || len(cat.DefaultBackendsPinned) != 0 {
		t.Fatalf("catalog after delete: mode=%q defaults=%v pinned=%v", cat.BackendSelectionMode, cat.DefaultBackends, cat.DefaultBackendsPinned)
	}
}

func TestAvailabilityCacheInvalidatesOnEnrollAgentAndUpdateBackend(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")

	// Persist shared detection targets (including download) BEFORE registering latency-only b1,
	// so newly enrolled agents inherit download while b1 starts latency-only.
	if _, err := env.ctrl.SaveTargets(ctx, "root", []TargetSpec{
		{Purpose: string(engine.PurposeLatency), URL: "http://127.0.0.1:1/lat"},
		{Purpose: string(engine.PurposeDownload), URL: "http://127.0.0.1:1/dl", SizeBytes: 1 << 20},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b1", Name: "b1", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:1/lat"}},
	}); err != nil {
		t.Fatal(err)
	}

	// Prime both wildcard "*" and specific ["b1"] entries in Controller.availCache.
	allAvail, known := env.ctrl.backendItemAvailability(nil)
	if !known || allAvail[engine.ItemDownload].Enabled {
		t.Fatalf("initial wildcard availability known=%v download=%v, want known=true download=false", known, allAvail[engine.ItemDownload].Enabled)
	}
	cat, err := env.ctrl.LightCatalog(ctx, "alice", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := cat.BackendItems["b1"][engine.ItemDownload]; got != "unavailable" {
		t.Fatalf("initial b1 download = %q, want unavailable", got)
	}

	// 1. EnrollAgent inserts directly into backends -> must bump catalogVersion and invalidate availCache.
	enroll, err := env.ctrl.CreateAgentEnrollment(ctx, "root", AgentEnrollmentInput{Name: "edge-agent"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.EnrollAgent(ctx, enroll.Code, AgentEnrollRequest{
		Hostname: "edge-1", Version: "1.0.0", Platform: "linux/amd64",
	}); err != nil {
		t.Fatal(err)
	}
	allAvailAfterEnroll, known := env.ctrl.backendItemAvailability(nil)
	if !known || !allAvailAfterEnroll[engine.ItemDownload].Enabled {
		t.Fatalf("after EnrollAgent wildcard availability known=%v download=%v, want known=true download=true", known, allAvailAfterEnroll[engine.ItemDownload].Enabled)
	}

	// 2. updateBackend mutates backends directly -> must bump catalogVersion and invalidate availCache.
	if err := env.ctrl.updateBackend(ctx, "b1", func(b *Backend) {
		b.Targets = append(b.Targets, engine.Target{
			Purpose: engine.PurposeDownload, URL: "http://127.0.0.1:1/dl", SizeBytes: 1 << 20,
		})
	}); err != nil {
		t.Fatal(err)
	}
	catAfterUpdate, err := env.ctrl.LightCatalog(ctx, "alice", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := catAfterUpdate.BackendItems["b1"][engine.ItemDownload]; got != "available" {
		t.Fatalf("after updateBackend b1 download = %q, want available", got)
	}
}

func TestReportPNGAutoPaginationHeadersAndExplicitZeroOverride(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)

	// Build an 80-node task so auto-pagination produces > 1 page.
	var sb strings.Builder
	sb.WriteString("proxies:\n")
	for i := 1; i <= 80; i++ {
		fmt.Fprintf(&sb, "  - name: \"Node-%02d\"\n    type: socks5\n    server: 127.0.0.1\n    port: %d\n", i, 20000+i)
	}
	st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    InputRequest{Kind: model.InputNativeYAML, Value: sb.String()},
		Items:    []string{engine.ItemTCPPing, engine.ItemHTTP},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.DispatchTask(ctx, st.TaskID); err != nil {
		t.Fatal(err)
	}
	rec, err := env.ctrl.store.loadTask(st.TaskID)
	if err != nil {
		t.Fatal(err)
	}

	// Store instance report_defaults page_size=10 and user report_prefs page_size=12.
	if _, err := env.ctrl.SaveReportDefaults(ctx, "root", model.ReportPreferences{PageSize: 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.SaveUserPreferences(ctx, "alice", UserPreferences{
		ReportPrefs: model.ReportPreferences{PageSize: 12},
	}); err != nil {
		t.Fatal(err)
	}

	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	fetch := func(path string) (int, http.Header, []byte) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, api.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-TideEcho-User", "alice")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, resp.Header, body
	}

	// 1. Without page_size query, inherits stored user page_size=12 (80/12 -> 7 pages).
	code, hdr, body := fetch("/v1/tasks/" + st.TaskID + "/report.png")
	if code != http.StatusOK || len(body) < 8 {
		t.Fatalf("default report.png status=%d len=%d", code, len(body))
	}
	if hdr.Get("X-Report-Page-Size") != "12" || hdr.Get("X-Report-Total-Pages") != "7" || hdr.Get("X-Report-Page") != "1" {
		t.Fatalf("inherited headers = page_size=%q total=%q page=%q, want 12/7/1",
			hdr.Get("X-Report-Page-Size"), hdr.Get("X-Report-Total-Pages"), hdr.Get("X-Report-Page"))
	}

	// 2. Explicit ?page_size=0 overrides stored user page_size=12 (and instance page_size=10)
	// and uses AutoPageLayout for 80 nodes -> TotalPages > 1 and auto page size != 12, != 10.
	code, hdrAuto1, pngAuto1 := fetch("/v1/tasks/" + st.TaskID + "/report.png?page_size=0")
	if code != http.StatusOK || len(pngAuto1) < 8 {
		t.Fatalf("auto report.png?page_size=0 status=%d len=%d", code, len(pngAuto1))
	}
	autoTotal, err := strconv.Atoi(hdrAuto1.Get("X-Report-Total-Pages"))
	if err != nil || autoTotal <= 1 {
		t.Fatalf("X-Report-Total-Pages = %q, want > 1", hdrAuto1.Get("X-Report-Total-Pages"))
	}
	autoSize, err := strconv.Atoi(hdrAuto1.Get("X-Report-Page-Size"))
	if err != nil || autoSize <= 0 || autoSize == 12 || autoSize == 10 {
		t.Fatalf("X-Report-Page-Size = %q, want auto-computed > 0 (overriding 12/10)", hdrAuto1.Get("X-Report-Page-Size"))
	}
	if hdrAuto1.Get("X-Report-Page") != "1" {
		t.Fatalf("X-Report-Page = %q, want 1", hdrAuto1.Get("X-Report-Page"))
	}

	// 3. Requesting ?page_size=0&page=2 returns Page 2 PNG with X-Report-Page: 2.
	code, hdrAuto2, pngAuto2 := fetch("/v1/tasks/" + st.TaskID + "/report.png?page_size=0&page=2")
	if code != http.StatusOK || len(pngAuto2) < 8 {
		t.Fatalf("auto report.png?page_size=0&page=2 status=%d len=%d", code, len(pngAuto2))
	}
	if hdrAuto2.Get("X-Report-Page") != "2" ||
		hdrAuto2.Get("X-Report-Total-Pages") != strconv.Itoa(autoTotal) ||
		hdrAuto2.Get("X-Report-Page-Size") != strconv.Itoa(autoSize) {
		t.Fatalf("page 2 headers = page=%q total=%q size=%q, want 2/%d/%d",
			hdrAuto2.Get("X-Report-Page"), hdrAuto2.Get("X-Report-Total-Pages"), hdrAuto2.Get("X-Report-Page-Size"), autoTotal, autoSize)
	}
	if bytes.Equal(pngAuto1, pngAuto2) {
		t.Fatalf("expected page 2 PNG to differ from page 1 PNG")
	}

	// 4. /v1/reports/{n}/image.png emits identical pagination headers.
	code, hdrNum, pngNum := fetch(fmt.Sprintf("/v1/reports/%d/image.png?page_size=0&page=2", rec.ReportNumber))
	if code != http.StatusOK || len(pngNum) < 8 {
		t.Fatalf("image.png?page_size=0&page=2 status=%d len=%d", code, len(pngNum))
	}
	if hdrNum.Get("X-Report-Page") != "2" ||
		hdrNum.Get("X-Report-Total-Pages") != strconv.Itoa(autoTotal) ||
		hdrNum.Get("X-Report-Page-Size") != strconv.Itoa(autoSize) {
		t.Fatalf("image.png headers = page=%q total=%q size=%q, want 2/%d/%d",
			hdrNum.Get("X-Report-Page"), hdrNum.Get("X-Report-Total-Pages"), hdrNum.Get("X-Report-Page-Size"), autoTotal, autoSize)
	}

	// 5. Clear user page_size -> inherits instance default (10 -> 8 pages), while ?page_size=0 overrides instance default too.
	if _, err := env.ctrl.SaveUserPreferences(ctx, "alice", UserPreferences{}); err != nil {
		t.Fatal(err)
	}
	code, hdrInst, _ := fetch("/v1/tasks/" + st.TaskID + "/report.png")
	if code != http.StatusOK || hdrInst.Get("X-Report-Page-Size") != "10" || hdrInst.Get("X-Report-Total-Pages") != "8" {
		t.Fatalf("instance default headers status=%d size=%q total=%q, want 200 10/8",
			code, hdrInst.Get("X-Report-Page-Size"), hdrInst.Get("X-Report-Total-Pages"))
	}
	code, hdrInstAuto, _ := fetch("/v1/tasks/" + st.TaskID + "/report.png?page_size=0")
	if code != http.StatusOK || hdrInstAuto.Get("X-Report-Page-Size") != strconv.Itoa(autoSize) || hdrInstAuto.Get("X-Report-Total-Pages") != strconv.Itoa(autoTotal) {
		t.Fatalf("?page_size=0 over instance default status=%d size=%q total=%q, want 200 %d/%d",
			code, hdrInstAuto.Get("X-Report-Page-Size"), hdrInstAuto.Get("X-Report-Total-Pages"), autoSize, autoTotal)
	}

	// 6. Out-of-range page returns 400; ?view=topology&page_size=0 does not auto-paginate.
	code, _, _ = fetch("/v1/tasks/" + st.TaskID + "/report.png?page_size=0&page=99")
	if code != http.StatusBadRequest {
		t.Fatalf("out-of-range page status=%d, want 400", code)
	}
	code, hdrTopo, _ := fetch("/v1/tasks/" + st.TaskID + "/report.png?view=topology&page_size=0")
	if code != http.StatusOK || hdrTopo.Get("X-Report-Total-Pages") != "1" || hdrTopo.Get("X-Report-Page-Size") != "0" || hdrTopo.Get("X-Report-Page") != "1" {
		t.Fatalf("topology headers status=%d total=%q size=%q page=%q, want 200 1/0/1",
			code, hdrTopo.Get("X-Report-Total-Pages"), hdrTopo.Get("X-Report-Page-Size"), hdrTopo.Get("X-Report-Page"))
	}
}
