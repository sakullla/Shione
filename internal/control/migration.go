package control

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tideecho/tideecho/internal/engine"
)

const identitySchemaVersion = 1

// currentSchemaVersion is the newest layout this build writes. Older builds
// refuse to open a newer file, so upgrades are one-way without a backup.
const currentSchemaVersion = 12

// Built-in Cloudflare bandwidth preset endpoints (legacy fixed-size / 100 MiB
// chunk vs. 50 MiB duration-driven sustained testing under Cloudflare's
// 100,000,000-byte single-request HTTP 403 cap).
const (
	legacyCloudflareDownloadURL       = "https://speed.cloudflare.com/__down?bytes=26214400"
	legacyCloudflareDownloadBytes     = int64(26214400)
	legacyCloudflare100MiBDownloadURL = "https://speed.cloudflare.com/__down?bytes=104857600"
	legacyCloudflareUploadURL         = "https://speed.cloudflare.com/__up"
	legacyCloudflareUploadBytes       = int64(10485760)
	cloudflareDownloadURL             = "https://speed.cloudflare.com/__down?bytes=52428800"
	cloudflareUploadURL               = "https://speed.cloudflare.com/__up"
)

// migrate keeps the original input, task and rule IDs in place. Before upgrading
// an existing file SQLite itself takes a consistent snapshot including its WAL.
func (s *Store) migrate() error {
	var version, hasUsers int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > currentSchemaVersion {
		return fmt.Errorf("control: unsupported database version %d", version)
	}
	if version == currentSchemaVersion {
		return nil
	}
	if version == 11 {
		return s.upgradeTaskSchema(v12SubscriptionsAndSchedulesSchema)
	}
	if version == 10 {
		return s.upgradeTaskSchema(v11ShareAndAPITokensSchema)
	}
	if version == 9 {
		return s.upgradeTaskSchema(groupBackendsEnabledV10Schema)
	}
	if version == 8 {
		return s.upgradeTaskSchema(subscriptionResolverV9Schema)
	}
	if version == 7 {
		return s.upgradeTaskSchema(bandwidthPresetV8Schema)
	}
	if version == 6 {
		return s.upgradeTaskSchema(preferencesAndRulesV7Schema)
	}
	if version == 5 {
		return s.upgradeTaskSchema(agentAndBackendQuotaSchema)
	}
	if version == 4 {
		return s.upgradeTaskSchema(retentionAndSettingsSchema)
	}
	if version == 3 {
		return s.upgradeTaskSchema(workspaceLinksSchema)
	}
	if version == 2 {
		return s.upgradeTaskSchema(replaySchema)
	}
	if version == identitySchemaVersion {
		return s.upgradeTaskSchema(taskSchema)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name='users'").Scan(&hasUsers); err != nil {
		return err
	}
	if hasUsers > 0 {
		if err := s.backupLegacy(); err != nil {
			return fmt.Errorf("control: pre-upgrade backup: %w", err)
		}
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := legacySchema(tx); err != nil {
		return err
	}
	const ddl = `
CREATE TABLE credentials (
	user_id TEXT PRIMARY KEY REFERENCES users(id), username TEXT NOT NULL COLLATE NOCASE UNIQUE,
	salt BLOB NOT NULL, hash BLOB NOT NULL, generation INTEGER NOT NULL DEFAULT 1
);
CREATE TABLE web_sessions (
	token_hash BLOB PRIMARY KEY, user_id TEXT NOT NULL REFERENCES users(id),
	csrf TEXT NOT NULL, source TEXT NOT NULL, expires INTEGER NOT NULL
);
CREATE INDEX web_sessions_user ON web_sessions(user_id);
CREATE TABLE telegram_bindings (telegram_id TEXT PRIMARY KEY, user_id TEXT NOT NULL UNIQUE REFERENCES users(id));
CREATE TABLE link_challenges (
	code_hash BLOB PRIMARY KEY, user_id TEXT NOT NULL UNIQUE REFERENCES credentials(user_id), telegram_id TEXT NOT NULL,
	proved INTEGER NOT NULL DEFAULT 0, expires INTEGER NOT NULL
);
CREATE TABLE group_grants (
	group_id TEXT PRIMARY KEY, allocation TEXT NOT NULL, policy TEXT NOT NULL
);
CREATE TABLE identity_audit (
	id INTEGER PRIMARY KEY, at INTEGER NOT NULL, actor TEXT NOT NULL, group_id TEXT NOT NULL,
	action TEXT NOT NULL, subject TEXT NOT NULL
);
CREATE TABLE migration_history (version INTEGER PRIMARY KEY, upgraded_at INTEGER NOT NULL, legacy_usage_unknown INTEGER NOT NULL);
`
	if _, err := tx.Exec(ddl); err != nil {
		return fmt.Errorf("control: identity migration: %w", err)
	}
	if _, err := tx.Exec("INSERT INTO migration_history VALUES(1,unixepoch(),?)", hasUsers > 0); err != nil {
		return err
	}
	if _, err := tx.Exec("PRAGMA user_version=1"); err != nil {
		return err
	}
	if err := taskSchema(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) backupLegacy() error {
	var path string
	if err := s.db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path); err != nil {
		return err
	}
	if path == "" {
		return nil
	} // in-memory fixture
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".pre-v1-*.partial")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Close(); err != nil {
		return err
	}
	if _, err = s.db.Exec("VACUUM INTO ?", name); err != nil {
		return err
	}
	return os.Rename(name, name[:len(name)-len(".partial")]+".db")
}

func auditIdentity(tx *sql.Tx, at int64, actor, group, action, subject string) error {
	_, err := tx.Exec("INSERT INTO identity_audit(at,actor,group_id,action,subject) VALUES(?,?,?,?,?)", at, actor, group, action, subject)
	return err
}

// Printed and bookmarked workspace URLs keep their number when records are deleted or SQLite is vacuumed.
func workspaceLinksSchema(tx *sql.Tx) error {
	for _, table := range []string{"tasks", "drafts", "rules"} {
		_, err := tx.Exec(fmt.Sprintf(`
            CREATE TABLE %[1]s_links(number INTEGER PRIMARY KEY AUTOINCREMENT,resource TEXT UNIQUE NOT NULL REFERENCES %[1]s(id) ON DELETE CASCADE);
            INSERT INTO %[1]s_links(resource) SELECT id FROM %[1]s ORDER BY rowid;
            CREATE TRIGGER %[1]s_link_insert AFTER INSERT ON %[1]s BEGIN
              INSERT INTO %[1]s_links(resource) VALUES(NEW.id);
            END;`, table))
		if err != nil {
			return err
		}
	}
	if _, err := tx.Exec("INSERT INTO migration_history VALUES(4,unixepoch(),0); PRAGMA user_version=4"); err != nil {
		return err
	}
	return retentionAndSettingsSchema(tx)
}

func retentionAndSettingsSchema(tx *sql.Tx) error {
	_, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS system_settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS usage_archive (
	period TEXT NOT NULL,
	group_id TEXT NOT NULL,
	user_id TEXT NOT NULL,
	tasks INTEGER NOT NULL DEFAULT 0,
	up INTEGER NOT NULL DEFAULT 0,
	down INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (period, group_id, user_id)
);
INSERT INTO migration_history VALUES(5,unixepoch(),0);
PRAGMA user_version=5;
`)
	if err != nil {
		return err
	}
	return agentAndBackendQuotaSchema(tx)
}

// agentAndBackendQuotaSchema (v6) adds reverse-connected backend enrollment,
// their long-lived credentials (hashes only) and per-backend quotas, and
// splits archived usage by backend. Rows archived before v6 keep an empty
// backend_id: they still count toward space totals but toward no backend.
func agentAndBackendQuotaSchema(tx *sql.Tx) error {
	_, err := tx.Exec(`
CREATE TABLE agent_enrollments (
	id TEXT PRIMARY KEY,
	code_hash BLOB NOT NULL UNIQUE,
	name TEXT NOT NULL,
	created_by TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL,
	used_at INTEGER NOT NULL DEFAULT 0,
	used_by_backend TEXT NOT NULL DEFAULT '',
	revoked_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX agent_enrollments_expiry ON agent_enrollments(expires_at);
CREATE TABLE agent_credentials (
	backend_id TEXT PRIMARY KEY,
	secret_hash BLOB NOT NULL,
	created_at INTEGER NOT NULL
);
CREATE TABLE backend_quota (
	scope TEXT NOT NULL,
	backend_id TEXT NOT NULL,
	tasks INTEGER NOT NULL,
	up INTEGER NOT NULL,
	down INTEGER NOT NULL,
	PRIMARY KEY (scope, backend_id)
);
CREATE INDEX backend_quota_backend ON backend_quota(backend_id);
CREATE TABLE usage_archive_v6 (
	period TEXT NOT NULL,
	group_id TEXT NOT NULL,
	user_id TEXT NOT NULL,
	backend_id TEXT NOT NULL DEFAULT '',
	tasks INTEGER NOT NULL DEFAULT 0,
	up INTEGER NOT NULL DEFAULT 0,
	down INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (period, group_id, user_id, backend_id)
);
INSERT INTO usage_archive_v6(period, group_id, user_id, backend_id, tasks, up, down)
	SELECT period, group_id, user_id, '', tasks, up, down FROM usage_archive;
DROP TABLE usage_archive;
ALTER TABLE usage_archive_v6 RENAME TO usage_archive;
INSERT INTO migration_history VALUES(6,unixepoch(),0);
PRAGMA user_version=6;
`)
	if err != nil {
		return err
	}
	return preferencesAndRulesV7Schema(tx)
}

// preferencesAndRulesV7Schema (v7) adds cross-client user preferences and
// incremental rule metadata (is_default, description, sort_by) while preserving
// existing rules with safe defaults.
func preferencesAndRulesV7Schema(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS user_preferences (
	user_id TEXT PRIMARY KEY,
	prefs_json TEXT NOT NULL,
	updated_at INTEGER NOT NULL
);`); err != nil {
		return err
	}
	for _, col := range []struct {
		name string
		ddl  string
	}{
		{"is_default", "ALTER TABLE rules ADD COLUMN is_default INTEGER NOT NULL DEFAULT 0"},
		{"description", "ALTER TABLE rules ADD COLUMN description TEXT NOT NULL DEFAULT ''"},
		{"sort_by", "ALTER TABLE rules ADD COLUMN sort_by TEXT NOT NULL DEFAULT ''"},
	} {
		var count int
		if err := tx.QueryRow("SELECT count(*) FROM pragma_table_info('rules') WHERE name=?", col.name).Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			if _, err := tx.Exec(col.ddl); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(`
INSERT OR REPLACE INTO migration_history VALUES(7,unixepoch(),0);
PRAGMA user_version=7;
`); err != nil {
		return err
	}
	return bandwidthPresetV8Schema(tx)
}

func upgradeLegacyCloudflareTargetSpec(t *TargetSpec) bool {
	if strings.TrimSpace(t.Match) != "" || strings.TrimSpace(t.Service) != "" || strings.TrimSpace(t.ItemID) != "" || t.HTTPHeader != "" {
		return false
	}
	purpose := strings.ToLower(strings.TrimSpace(t.Purpose))
	rawURL := strings.TrimSpace(t.URL)
	switch {
	case purpose == "download" && rawURL == legacyCloudflareDownloadURL && t.SizeBytes == legacyCloudflareDownloadBytes:
		t.URL = cloudflareDownloadURL
		t.SizeBytes = 0
		return true
	case purpose == "upload" && rawURL == legacyCloudflareUploadURL && t.SizeBytes == legacyCloudflareUploadBytes:
		t.URL = cloudflareUploadURL
		t.SizeBytes = 0
		return true
	default:
		return false
	}
}

func upgradeLegacyCloudflareEngineTarget(t *engine.Target) bool {
	if strings.TrimSpace(t.Match) != "" || strings.TrimSpace(t.Service) != "" || strings.TrimSpace(t.ItemID) != "" || t.HTTPHeader != "" {
		return false
	}
	rawURL := strings.TrimSpace(t.URL)
	switch {
	case t.Purpose == engine.PurposeDownload && rawURL == legacyCloudflareDownloadURL && t.SizeBytes == legacyCloudflareDownloadBytes:
		t.URL = cloudflareDownloadURL
		t.SizeBytes = 0
		return true
	case t.Purpose == engine.PurposeUpload && rawURL == legacyCloudflareUploadURL && t.SizeBytes == legacyCloudflareUploadBytes:
		t.URL = cloudflareUploadURL
		t.SizeBytes = 0
		return true
	default:
		return false
	}
}

// bandwidthPresetV8Schema (v8) upgrades untouched legacy built-in Cloudflare
// bandwidth targets (25 MiB download / 10 MiB upload) in system_settings and
// backends to the duration-driven configuration (100 MiB download chunk /
// SizeBytes: 0) without altering custom user targets or explicit byte caps.
func bandwidthPresetV8Schema(tx *sql.Tx) error {
	var rawTargets string
	err := tx.QueryRow("SELECT value FROM system_settings WHERE key='targets'").Scan(&rawTargets)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && strings.TrimSpace(rawTargets) != "" {
		var specs []TargetSpec
		if err := json.Unmarshal([]byte(rawTargets), &specs); err != nil {
			return fmt.Errorf("control: migrate v8 system_settings targets: %w", err)
		}
		changed := false
		for i := range specs {
			if upgradeLegacyCloudflareTargetSpec(&specs[i]) {
				changed = true
			}
		}
		if changed {
			updated, err := json.Marshal(specs)
			if err != nil {
				return err
			}
			if _, err := tx.Exec("UPDATE system_settings SET value=? WHERE key='targets'", string(updated)); err != nil {
				return err
			}
		}
	}

	type backendRow struct {
		id   string
		data string
	}
	rows, err := tx.Query("SELECT id, data FROM backends ORDER BY id")
	if err != nil {
		return err
	}
	var backendRows []backendRow
	for rows.Next() {
		var row backendRow
		if err := rows.Scan(&row.id, &row.data); err != nil {
			rows.Close()
			return err
		}
		backendRows = append(backendRows, row)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, row := range backendRows {
		if strings.TrimSpace(row.data) == "" {
			continue
		}
		var b Backend
		if err := json.Unmarshal([]byte(row.data), &b); err != nil {
			return fmt.Errorf("control: migrate v8 backend %s: %w", row.id, err)
		}
		changed := false
		for i := range b.Targets {
			if upgradeLegacyCloudflareEngineTarget(&b.Targets[i]) {
				changed = true
			}
		}
		if changed {
			updated, err := json.Marshal(b)
			if err != nil {
				return err
			}
			if _, err := tx.Exec("UPDATE backends SET data=? WHERE id=?", string(updated), row.id); err != nil {
				return err
			}
		}
	}

	_, err = tx.Exec(`
INSERT OR REPLACE INTO migration_history VALUES(8,unixepoch(),0);
PRAGMA user_version=8;
`)
	if err != nil {
		return err
	}
	return subscriptionResolverV9Schema(tx)
}

// subscriptionResolverV9Schema (v9) adds the per-task subscription hosts/dns
// profile saved with the node snapshot (execution input only: never part of a
// report or public view) and per-backend execution notices (stable codes, no
// addresses), for example a backend that ignored the subscription DNS
// settings. Tasks created before v9 have no profile and resolve as before.
func subscriptionResolverV9Schema(tx *sql.Tx) error {
	_, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS task_resolvers (
	task_id TEXT PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
	profile_json TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS task_backend_notices (
	task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
	backend_id TEXT NOT NULL,
	code TEXT NOT NULL,
	PRIMARY KEY (task_id, backend_id, code)
);
INSERT OR REPLACE INTO migration_history VALUES(9,unixepoch(),0);
PRAGMA user_version=9;
`)
	if err != nil {
		return err
	}
	return groupBackendsEnabledV10Schema(tx)
}

// groupBackendsEnabledV10Schema (v10) repairs groups whose instance grant has
// backends but whose group policy enables none of them. Before v10 a backend
// newly added to an existing grant stayed opt-in and no client exposed the
// group-level switch, so replacing a grant left such groups with no usable
// backend. Those groups now enable every granted backend; every other group
// policy is left untouched.
func groupBackendsEnabledV10Schema(tx *sql.Tx) error {
	type grantRow struct {
		id, allocation, policy string
	}
	rows, err := tx.Query("SELECT group_id, allocation, policy FROM group_grants ORDER BY group_id")
	if err != nil {
		return err
	}
	var grants []grantRow
	for rows.Next() {
		var row grantRow
		if err := rows.Scan(&row.id, &row.allocation, &row.policy); err != nil {
			rows.Close()
			return err
		}
		grants = append(grants, row)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, row := range grants {
		var a GroupAllocation
		if err := json.Unmarshal([]byte(row.allocation), &a); err != nil {
			return fmt.Errorf("control: migrate v10 group %s allocation: %w", row.id, err)
		}
		if len(a.Backends) == 0 {
			continue
		}
		// Decode into a generic map as well so unknown policy fields survive.
		var raw map[string]json.RawMessage
		if err := json.Unmarshal([]byte(row.policy), &raw); err != nil {
			return fmt.Errorf("control: migrate v10 group %s policy: %w", row.id, err)
		}
		var p GroupPolicy
		if err := json.Unmarshal([]byte(row.policy), &p); err != nil {
			return fmt.Errorf("control: migrate v10 group %s policy: %w", row.id, err)
		}
		if len(p.Backends) != 0 {
			continue
		}
		backends, err := json.Marshal(canonicalIDs(a.Backends))
		if err != nil {
			return err
		}
		if raw == nil {
			raw = map[string]json.RawMessage{}
		}
		raw["backends"] = backends
		updated, err := json.Marshal(raw)
		if err != nil {
			return err
		}
		if _, err := tx.Exec("UPDATE group_grants SET policy=? WHERE group_id=?", string(updated), row.id); err != nil {
			return err
		}
	}
	_, err = tx.Exec(`
INSERT OR REPLACE INTO migration_history VALUES(10,unixepoch(),0);
PRAGMA user_version=10;
`)
	if err != nil {
		return err
	}
	return v11ShareAndAPITokensSchema(tx)
}

// v11ShareAndAPITokensSchema (v11) adds read-only sanitized task share links
// (task_shares) and self-service personal API tokens (user_api_tokens), both
// cascading cleanly when their owning task or user is removed.
func v11ShareAndAPITokensSchema(tx *sql.Tx) error {
	_, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS task_shares (
	id TEXT PRIMARY KEY,
	task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
	token TEXT NOT NULL UNIQUE,
	created_by TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL,
	revoked_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS task_shares_task_idx ON task_shares(task_id, created_at);
CREATE INDEX IF NOT EXISTS task_shares_expires_idx ON task_shares(expires_at);
CREATE TABLE IF NOT EXISTS user_api_tokens (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	token_hash BLOB NOT NULL UNIQUE,
	token_prefix TEXT NOT NULL,
	created_by TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL DEFAULT 0,
	last_used_at INTEGER NOT NULL DEFAULT 0,
	revoked_at INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS user_api_tokens_user_idx ON user_api_tokens(user_id, created_at);
INSERT OR REPLACE INTO migration_history VALUES(11,unixepoch(),0);
PRAGMA user_version=11;
`)
	if err != nil {
		return err
	}
	return v12SubscriptionsAndSchedulesSchema(tx)
}

// v12SubscriptionsAndSchedulesSchema (v12) adds the AES-256-GCM encrypted
// subscription library, cron-driven inspection schedules, subscription trend
// metrics, and optional subscription/schedule foreign references on tasks.
func v12SubscriptionsAndSchedulesSchema(tx *sql.Tx) error {
	if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS subscriptions (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL,
	group_id TEXT NOT NULL DEFAULT '',
	name TEXT NOT NULL,
	note TEXT NOT NULL DEFAULT '',
	tags_json TEXT NOT NULL DEFAULT '[]',
	source_kind TEXT NOT NULL,
	source_cipher BLOB NOT NULL,
	source_preview TEXT NOT NULL DEFAULT '',
	default_rule_id TEXT NOT NULL DEFAULT '',
	default_preset_id TEXT NOT NULL DEFAULT '',
	default_items_json TEXT NOT NULL DEFAULT '[]',
	default_backends_json TEXT NOT NULL DEFAULT '[]',
	sub_info_json TEXT NOT NULL DEFAULT '',
	sub_info_updated_at INTEGER NOT NULL DEFAULT 0,
	last_task_id TEXT NOT NULL DEFAULT '',
	last_run_at INTEGER NOT NULL DEFAULT 0,
	last_summary_json TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS subscriptions_scope_idx ON subscriptions(user_id, group_id, updated_at);
CREATE INDEX IF NOT EXISTS subscriptions_group_idx ON subscriptions(group_id, updated_at);

CREATE TABLE IF NOT EXISTS schedules (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL,
	group_id TEXT NOT NULL DEFAULT '',
	subscription_id TEXT NOT NULL REFERENCES subscriptions(id) ON DELETE CASCADE,
	name TEXT NOT NULL,
	cron_expr TEXT NOT NULL,
	enabled INTEGER NOT NULL DEFAULT 1,
	backends_json TEXT NOT NULL DEFAULT '[]',
	items_json TEXT NOT NULL DEFAULT '[]',
	rule_id TEXT NOT NULL DEFAULT '',
	filter_json TEXT NOT NULL DEFAULT '{}',
	params_json TEXT NOT NULL DEFAULT '{}',
	alert_config_json TEXT NOT NULL DEFAULT '{}',
	consecutive_failures INTEGER NOT NULL DEFAULT 0,
	paused_reason TEXT NOT NULL DEFAULT '',
	last_run_at INTEGER NOT NULL DEFAULT 0,
	last_task_id TEXT NOT NULL DEFAULT '',
	last_status TEXT NOT NULL DEFAULT '',
	next_run_at INTEGER NOT NULL DEFAULT 0,
	created_at INTEGER NOT NULL,
	updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS schedules_due_idx ON schedules(enabled, next_run_at);
CREATE INDEX IF NOT EXISTS schedules_sub_idx ON schedules(subscription_id);
CREATE INDEX IF NOT EXISTS schedules_scope_idx ON schedules(group_id, user_id, updated_at);

CREATE TABLE IF NOT EXISTS subscription_metrics (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	subscription_id TEXT NOT NULL REFERENCES subscriptions(id) ON DELETE CASCADE,
	schedule_id TEXT NOT NULL DEFAULT '',
	task_id TEXT NOT NULL DEFAULT '',
	group_id TEXT NOT NULL DEFAULT '',
	user_id TEXT NOT NULL DEFAULT '',
	recorded_at INTEGER NOT NULL,
	state TEXT NOT NULL,
	nodes_total INTEGER NOT NULL DEFAULT 0,
	nodes_healthy INTEGER NOT NULL DEFAULT 0,
	nodes_failed INTEGER NOT NULL DEFAULT 0,
	pass_rate REAL NOT NULL DEFAULT 0,
	avg_latency_ms REAL NOT NULL DEFAULT 0,
	min_latency_ms REAL NOT NULL DEFAULT 0,
	avg_download_mbps REAL NOT NULL DEFAULT 0,
	peak_download_mbps REAL NOT NULL DEFAULT 0,
	avg_upload_mbps REAL NOT NULL DEFAULT 0,
	peak_upload_mbps REAL NOT NULL DEFAULT 0,
	unlock_hits INTEGER NOT NULL DEFAULT 0,
	unlock_summary_json TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX IF NOT EXISTS subscription_metrics_sub_time_idx ON subscription_metrics(subscription_id, recorded_at);
CREATE INDEX IF NOT EXISTS subscription_metrics_recorded_idx ON subscription_metrics(recorded_at);
`); err != nil {
		return err
	}
	for _, col := range []struct {
		name string
		ddl  string
	}{
		{"subscription_id", "ALTER TABLE tasks ADD COLUMN subscription_id TEXT NOT NULL DEFAULT ''"},
		{"schedule_id", "ALTER TABLE tasks ADD COLUMN schedule_id TEXT NOT NULL DEFAULT ''"},
	} {
		var count int
		if err := tx.QueryRow("SELECT count(*) FROM pragma_table_info('tasks') WHERE name=?", col.name).Scan(&count); err != nil {
			return err
		}
		if count == 0 {
			if _, err := tx.Exec(col.ddl); err != nil {
				return err
			}
		}
	}
	_, err := tx.Exec(`
CREATE INDEX IF NOT EXISTS tasks_subscription_idx ON tasks(subscription_id, created_at);
CREATE INDEX IF NOT EXISTS tasks_schedule_idx ON tasks(schedule_id, created_at);
INSERT OR REPLACE INTO migration_history VALUES(12,unixepoch(),0);
PRAGMA user_version=12;
`)
	return err
}
