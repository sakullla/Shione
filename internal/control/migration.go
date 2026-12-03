package control

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
)

const identitySchemaVersion = 1

// migrate keeps the original input, task and rule IDs in place. Before upgrading
// an existing file SQLite itself takes a consistent snapshot including its WAL.
func (s *Store) migrate() error {
	var version, hasUsers int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version > 5 {
		return fmt.Errorf("control: unsupported database version %d", version)
	}
	if version == 5 {
		return nil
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
	return err
}
