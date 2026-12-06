package control

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

func TestFreshDatabaseIsSchemaV7(t *testing.T) {
	env := newTestEnv(t, false)
	db := env.ctrl.store.db
	if v := schemaVersion(t, db); v != currentSchemaVersion || currentSchemaVersion != 10 {
		t.Fatalf("fresh schema version %d (current %d), want 10", v, currentSchemaVersion)
	}
	var tbl string
	if err := db.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name='user_preferences'").Scan(&tbl); err != nil || tbl != "user_preferences" {
		t.Fatalf("user_preferences table missing: %q err=%v", tbl, err)
	}
	for _, col := range []string{"is_default", "description", "sort_by"} {
		var count int
		if err := db.QueryRow("SELECT count(*) FROM pragma_table_info('rules') WHERE name=?", col).Scan(&count); err != nil || count != 1 {
			t.Fatalf("rules column %q missing: count=%d err=%v", col, count, err)
		}
	}
	var history int
	if err := db.QueryRow("SELECT count(*) FROM migration_history WHERE version=7").Scan(&history); err != nil || history != 1 {
		t.Fatalf("migration_history v7 count=%d err=%v", history, err)
	}
}

func TestMigrateV6FixtureToV7CreatesBackupAndPreservesRules(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)

	// Save a rule before simulating a v6 database layout.
	rule, err := env.ctrl.SaveRule(ctx, "alice", RuleInput{
		Name:     "legacy-rule",
		Backends: []string{"b1"},
		Items:    []string{engine.ItemTCPPing},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.Close(); err != nil {
		t.Fatal(err)
	}
	env.ctrl = nil

	// Recreate the exact schema v6 rules table (without v7 columns) and drop user_preferences.
	raw, err := sql.Open("sqlite", env.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`
PRAGMA foreign_keys = OFF;
DROP TABLE user_preferences;
CREATE TABLE rules_v6 (
	id TEXT PRIMARY KEY,
	owner_id TEXT NOT NULL,
	name TEXT NOT NULL,
	filter_json TEXT NOT NULL,
	items_json TEXT NOT NULL,
	backends_json TEXT NOT NULL,
	params_json TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL,
	per_node_limit TEXT NOT NULL DEFAULT 'null',
	group_id TEXT NOT NULL DEFAULT ''
);
INSERT INTO rules_v6(id,owner_id,name,filter_json,items_json,backends_json,params_json,created_at,updated_at,per_node_limit,group_id)
	SELECT id,owner_id,name,filter_json,items_json,backends_json,params_json,created_at,updated_at,per_node_limit,group_id FROM rules;
DROP TABLE rules;
ALTER TABLE rules_v6 RENAME TO rules;
CREATE INDEX rules_owner_idx ON rules(owner_id, created_at);
CREATE INDEX rules_group_time ON rules(group_id, created_at);
CREATE TRIGGER rules_link_insert AFTER INSERT ON rules BEGIN
	INSERT INTO rules_links(resource) VALUES(NEW.id);
END;
DELETE FROM migration_history WHERE version=7;
PRAGMA user_version=6;
PRAGMA foreign_keys = ON;
`); err != nil {
		t.Fatal(err)
	}
	if v := schemaVersion(t, raw); v != 6 {
		t.Fatalf("fixture version = %d, want 6", v)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	ctrl := env.reopen(false)
	db := ctrl.store.db
	if v := schemaVersion(t, db); v != 10 {
		t.Fatalf("upgraded schema version = %d, want 10", v)
	}

	// Verify a pre-upgrade backup snapshot was written alongside the DB file.
	entries, err := os.ReadDir(filepath.Dir(env.path))
	if err != nil {
		t.Fatal(err)
	}
	foundBackup := false
	base := filepath.Base(env.path) + ".pre-v1-"
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), base) && strings.HasSuffix(e.Name(), ".db") {
			foundBackup = true
			break
		}
	}
	if !foundBackup {
		t.Fatalf("expected pre-upgrade VACUUM INTO backup matching %s*.db", base)
	}

	// Existing rule survives with default v7 metadata and can still be submitted.
	loaded, err := ctrl.store.loadRule(rule.ID)
	if err != nil {
		t.Fatalf("load legacy rule: %v", err)
	}
	if loaded.Name != "legacy-rule" || loaded.IsDefault || loaded.Description != "" || loaded.SortBy != "" {
		t.Fatalf("unexpected migrated rule = %+v", loaded)
	}
	st, err := ctrl.SubmitRule(ctx, "alice", rule.ID, yamlInput())
	if err != nil || st.TaskID == "" {
		t.Fatalf("submit migrated rule failed: st=%+v err=%v", st, err)
	}

	// user_preferences works immediately after upgrade.
	savedPrefs, err := ctrl.SaveUserPreferences(ctx, "alice", UserPreferences{
		DefaultRuleID: rule.ID,
		LastBackends:  []string{"b1"},
		ReportPrefs:   model.ReportPreferences{Theme: model.ReportThemeDark, Scale: 2},
	})
	if err != nil {
		t.Fatalf("save prefs after migration: %v", err)
	}
	gotPrefs, err := ctrl.GetUserPreferences(ctx, "alice")
	if err != nil || gotPrefs.DefaultRuleID != savedPrefs.DefaultRuleID || gotPrefs.ReportPrefs.Theme != model.ReportThemeDark {
		t.Fatalf("got prefs = %+v err=%v", gotPrefs, err)
	}
}

func TestTelegramLinkTransfersUserPreferences(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.registerBackend("b1", model.BackendOnline)

	// Create a legacy Telegram user with saved preferences, then link to a Web account.
	if _, err := env.ctrl.CreateUser(ctx, "root", UserInput{ID: "9001", Name: "tg-user", Role: RoleUser}); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.Grant(ctx, "root", "9001"); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.SaveUserPreferences(ctx, "9001", UserPreferences{
		LastBackends: []string{"b1"},
		ReportPrefs:  model.ReportPreferences{Theme: model.ReportThemeDark, Scale: 1},
	}); err != nil {
		t.Fatal(err)
	}
	web, err := env.ctrl.CreateAccount(ctx, "root", AccountInput{Username: "linked-web", Password: "strong-password-1", Grant: true})
	if err != nil {
		t.Fatal(err)
	}
	challenge, err := env.ctrl.BeginTelegramLink(ctx, web.ID, "9001")
	if err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.ConfirmTelegramLink(ctx, "9001", challenge.Code); err != nil {
		t.Fatal(err)
	}
	if err := env.ctrl.FinishTelegramLink(ctx, web.ID, challenge.Code); err != nil {
		t.Fatal(err)
	}

	// Both Web ID and Telegram ID now read the same preferences.
	webPrefs, err := env.ctrl.GetUserPreferences(ctx, web.ID)
	if err != nil || webPrefs.ReportPrefs.Theme != model.ReportThemeDark || webPrefs.ReportPrefs.Scale != 1 {
		t.Fatalf("web prefs after link = %+v err=%v", webPrefs, err)
	}
	tgPrefs, err := env.ctrl.GetUserPreferences(ctx, "9001")
	if err != nil || tgPrefs.ReportPrefs.Theme != model.ReportThemeDark || tgPrefs.ReportPrefs.Scale != 1 {
		t.Fatalf("tg prefs after link = %+v err=%v", tgPrefs, err)
	}
}
