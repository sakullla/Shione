package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"

	_ "modernc.org/sqlite"
)

// Store is the SQLite persistence layer. It is the only place that touches the
// database; callers never see the restricted input and node configuration
// tables through public types.
type Store struct {
	db              *sql.DB
	readDB          *sql.DB
	catalogGen      atomic.Uint64
	policyMu        sync.RWMutex
	memberVerifier  GroupMemberVerifier
	transferHistory IdentityHistoryTransfer
}

func isMemorySQLitePath(path string) bool {
	trimmed := strings.TrimSpace(path)
	lower := strings.ToLower(trimmed)
	return trimmed == ":memory:" ||
		strings.HasPrefix(lower, "file::memory:") ||
		strings.Contains(lower, "mode=memory")
}

func sqliteReadOnlyDSN(mainFile string) (string, error) {
	abs, err := filepath.Abs(mainFile)
	if err != nil {
		return "", err
	}
	u := &url.URL{
		Scheme:   "file",
		Path:     filepath.ToSlash(abs),
		RawQuery: "mode=ro&_pragma=busy_timeout(5000)&_pragma=query_only(ON)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-16000)",
	}
	return u.String(), nil
}

// reader returns the read-only pool on file-backed databases (sharing the
// single write connection for in-memory databases).
func (s *Store) reader() *sql.DB {
	if s == nil {
		return nil
	}
	if s.readDB != nil {
		return s.readDB
	}
	return s.db
}

func (s *Store) bumpCatalogVersion() {
	if s != nil {
		s.catalogGen.Add(1)
	}
}

func (s *Store) catalogVersion() uint64 {
	if s == nil {
		return 0
	}
	return s.catalogGen.Load()
}

// OpenStore opens (creating if needed) the SQLite database at path and applies
// the schema. A single write connection serializes writes and preserves quota
// admission atomicity, while file-backed databases enable WAL and attach a
// small read-only pool for concurrent high-frequency reads.
func OpenStore(path string) (*Store, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("control: empty database path")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("control: open database: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if _, err := db.Exec("PRAGMA busy_timeout = 5000"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("control: set busy timeout: %w", err)
	}
	if _, err := db.Exec("PRAGMA foreign_keys = ON"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("control: enable foreign keys: %w", err)
	}
	if !isMemorySQLitePath(path) {
		if _, err := db.Exec("PRAGMA journal_mode = WAL"); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("control: enable WAL mode: %w", err)
		}
	}
	if _, err := db.Exec("PRAGMA synchronous = NORMAL"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("control: set synchronous mode: %w", err)
	}
	if _, err := db.Exec("PRAGMA temp_store = MEMORY"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("control: set temp_store: %w", err)
	}
	if _, err := db.Exec("PRAGMA cache_size = -16000"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("control: set cache_size: %w", err)
	}
	s := &Store{db: db, readDB: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, err
	}
	var mainFile string
	if err := db.QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&mainFile); err == nil && strings.TrimSpace(mainFile) != "" {
		dsn, dsnErr := sqliteReadOnlyDSN(mainFile)
		if dsnErr != nil {
			_ = db.Close()
			return nil, fmt.Errorf("control: build read-only dsn: %w", dsnErr)
		}
		readDB, openErr := sql.Open("sqlite", dsn)
		if openErr != nil {
			_ = db.Close()
			return nil, fmt.Errorf("control: open read-only pool: %w", openErr)
		}
		readDB.SetMaxOpenConns(4)
		readDB.SetMaxIdleConns(4)
		if pingErr := readDB.Ping(); pingErr != nil {
			_ = readDB.Close()
			_ = db.Close()
			return nil, fmt.Errorf("control: ping read-only pool: %w", pingErr)
		}
		s.readDB = readDB
	}
	return s, nil
}

// Close releases the database.
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	var readErr error
	if s.readDB != nil && s.readDB != s.db {
		readErr = s.readDB.Close()
	}
	var writeErr error
	if s.db != nil {
		writeErr = s.db.Close()
	}
	if writeErr != nil {
		return writeErr
	}
	return readErr
}

func legacySchema(tx *sql.Tx) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS users (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			role TEXT NOT NULL,
			created_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS grants (
			user_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
			granted_by TEXT NOT NULL,
			created_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS backends (
			id TEXT PRIMARY KEY,
			data TEXT NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS scripts (
			id TEXT PRIMARY KEY,
			data TEXT NOT NULL,
			source TEXT NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS rules (
			id TEXT PRIMARY KEY,
			owner_id TEXT NOT NULL,
			name TEXT NOT NULL,
			filter_json TEXT NOT NULL,
			items_json TEXT NOT NULL,
			backends_json TEXT NOT NULL,
			params_json TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS rules_owner_idx ON rules(owner_id, created_at)`,
		`CREATE TABLE IF NOT EXISTS tasks (
			id TEXT PRIMARY KEY,
			user_id TEXT NOT NULL,
			rule_id TEXT NOT NULL DEFAULT '',
			retry_of TEXT NOT NULL DEFAULT '',
			state TEXT NOT NULL,
			input_kind TEXT NOT NULL,
			input_ref TEXT NOT NULL DEFAULT '',
			input_file TEXT NOT NULL DEFAULT '',
			filter_json TEXT NOT NULL,
			items_json TEXT NOT NULL,
			backends_json TEXT NOT NULL,
			selection_json TEXT NOT NULL,
			params_json TEXT NOT NULL,
			progress_json TEXT NOT NULL,
			failure_json TEXT NOT NULL DEFAULT '',
			recognized INTEGER NOT NULL DEFAULT 0,
			valid INTEGER NOT NULL DEFAULT 0,
			filtered INTEGER NOT NULL DEFAULT 0,
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS tasks_user_idx ON tasks(user_id, created_at)`,
		`CREATE INDEX IF NOT EXISTS tasks_state_idx ON tasks(state)`,
		`CREATE TABLE IF NOT EXISTS task_inputs (
			task_id TEXT PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
			kind TEXT NOT NULL,
			value TEXT NOT NULL,
			file_name TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS task_nodes (
			task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
			seq INTEGER NOT NULL,
			instance_id TEXT NOT NULL,
			name TEXT NOT NULL,
			protocol TEXT NOT NULL,
			server TEXT NOT NULL DEFAULT '',
			port INTEGER NOT NULL DEFAULT 0,
			source_json TEXT NOT NULL,
			config_json TEXT NOT NULL,
			PRIMARY KEY (task_id, instance_id)
		)`,
		`CREATE INDEX IF NOT EXISTS task_nodes_order_idx ON task_nodes(task_id, seq)`,
		`CREATE TABLE IF NOT EXISTS task_scripts (
			task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
			script_id TEXT NOT NULL,
			item_id TEXT NOT NULL,
			descriptor_json TEXT NOT NULL,
			source TEXT NOT NULL,
			PRIMARY KEY (task_id, script_id)
		)`,
		`CREATE TABLE IF NOT EXISTS task_backends (
			task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
			backend_id TEXT NOT NULL,
			state TEXT NOT NULL,
			attempt INTEGER NOT NULL DEFAULT 0,
			failure_json TEXT NOT NULL DEFAULT '',
			updated_at INTEGER NOT NULL,
			PRIMARY KEY (task_id, backend_id)
		)`,
		`CREATE TABLE IF NOT EXISTS receipts (
			task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
			backend_id TEXT NOT NULL,
			attempt INTEGER NOT NULL,
			received_at INTEGER NOT NULL,
			final INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (task_id, backend_id, attempt)
		)`,
		`CREATE TABLE IF NOT EXISTS measurements (
			task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
			backend_id TEXT NOT NULL,
			node_id TEXT NOT NULL,
			item_id TEXT NOT NULL,
			attempt INTEGER NOT NULL,
			tested_at INTEGER NOT NULL,
			data_json TEXT NOT NULL,
			PRIMARY KEY (task_id, backend_id, node_id, item_id)
		)`,
		`CREATE TABLE IF NOT EXISTS script_runs (
			task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
			backend_id TEXT NOT NULL,
			node_id TEXT NOT NULL,
			script_id TEXT NOT NULL,
			attempt INTEGER NOT NULL,
			data_json TEXT NOT NULL,
			PRIMARY KEY (task_id, backend_id, node_id, script_id, attempt)
		)`,
	}
	for _, statement := range statements {
		if _, err := tx.Exec(statement); err != nil {
			return fmt.Errorf("control: migrate: %w", err)
		}
	}
	// Databases created before progress/final receipts were distinguished do
	// not have the final marker; add it so an earlier progress receipt can be
	// upgraded by the terminal receipt of the same attempt.
	var count int
	if err := tx.QueryRow("SELECT count(*) FROM pragma_table_info('receipts') WHERE name='final'").Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		_, err := tx.Exec("ALTER TABLE receipts ADD COLUMN final INTEGER NOT NULL DEFAULT 0")
		return err
	}
	return nil
}

// ---------------------------------------------------------------------------
// users and grants

// Resolve an authenticated legacy identity inside the same SQLite statement as
// the protected read or write. Both placeholders take the external identity.
const canonicalUserSQL = "COALESCE((SELECT user_id FROM telegram_bindings WHERE telegram_id = ?), ?)"

func (s *Store) putUser(actor, id, name, role string, at time.Time) error {
	if role == "" {
		role = RoleUser
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`INSERT INTO users(id, name, role, created_at) VALUES(`+canonicalUserSQL+`, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, role = excluded.role`, id, id, name, role, at.UnixNano())
	if err != nil {
		return err
	}
	if role == RoleUser {
		// The original administrator retains its independently granted role on
		// unlink unless demoted while the two identities are bound. Apply that
		// revocation to both rows even if the Web account is promoted later.
		if _, err = tx.Exec(`UPDATE users SET role=? WHERE role=? AND id=(
			SELECT telegram_id FROM telegram_bindings WHERE user_id=`+canonicalUserSQL+`)`,
			RoleUser, RoleAdmin, id, id); err != nil {
			return err
		}
	}
	if err := auditIdentity(tx, at.UnixNano(), actor, "", "user.role."+role, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) loadUser(id string) (User, error) {
	var (
		user      User
		createdAt int64
		granted   bool
	)
	err := s.reader().QueryRow(`SELECT u.id, u.name, u.role, u.created_at,
		EXISTS(SELECT 1 FROM grants g WHERE g.user_id = u.id) FROM users u WHERE u.id = `+canonicalUserSQL, id, id).
		Scan(&user.ID, &user.Name, &user.Role, &createdAt, &granted)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, notFound("user " + id)
	}
	if err != nil {
		return User{}, err
	}
	user.CreatedAt = time.Unix(0, createdAt)
	user.Authorized = user.Role == RoleAdmin || granted
	return user, nil
}

func (s *Store) authorized(id string) (bool, error) {
	user, err := s.loadUser(id)
	if err != nil {
		return false, err
	}
	return user.Authorized, nil
}

// execAdminChange commits the audit entry and its protected write together.
func (s *Store) execAdminChange(at time.Time, actor, action, subject, query string, args ...any) error {
	if actor == "" {
		_, err := s.db.Exec(query, args...)
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(query, args...); err != nil {
		return err
	}
	if err = auditIdentity(tx, at.UnixNano(), actor, "", action, subject); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) grant(userID, grantedBy string, at time.Time) error {
	return s.execAdminChange(at, grantedBy, "user.grant", userID, `INSERT INTO grants(user_id, granted_by, created_at) VALUES(`+canonicalUserSQL+`, ?, ?)
        ON CONFLICT(user_id) DO UPDATE SET granted_by = excluded.granted_by, created_at = excluded.created_at`,
		userID, userID, grantedBy, at.UnixNano())
}

func (s *Store) revoke(userID, actor string, at time.Time) error {
	return s.execAdminChange(at, actor, "user.revoke", userID, `DELETE FROM grants WHERE user_id = `+canonicalUserSQL, userID, userID)
}

// ---------------------------------------------------------------------------
// backends and scripts

func (s *Store) putBackend(backend Backend, at time.Time, actor string) error {
	data, err := json.Marshal(backend)
	if err != nil {
		return err
	}
	err = s.execAdminChange(at, actor, "backend.configure", backend.ID, `INSERT INTO backends(id, data, updated_at) VALUES(?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data = excluded.data, updated_at = excluded.updated_at`,
		backend.ID, string(data), at.UnixNano())
	if err == nil {
		s.bumpCatalogVersion()
	}
	return err
}

func (s *Store) loadBackend(id string) (Backend, error) {
	var data string
	err := s.reader().QueryRow(`SELECT data FROM backends WHERE id = ?`, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return Backend{}, notFound("backend " + id)
	}
	if err != nil {
		return Backend{}, err
	}
	var backend Backend
	if err := json.Unmarshal([]byte(data), &backend); err != nil {
		return Backend{}, err
	}
	return backend, nil
}

func (s *Store) listBackends() ([]Backend, error) {
	rows, err := s.reader().Query(`SELECT data FROM backends ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Backend
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var backend Backend
		if err := json.Unmarshal([]byte(data), &backend); err != nil {
			return nil, err
		}
		out = append(out, backend)
	}
	return out, rows.Err()
}

func (s *Store) putScript(script Script, at time.Time, actor, action string) error {
	data, err := json.Marshal(script.Script)
	if err != nil {
		return err
	}
	err = s.execAdminChange(at, actor, action, script.ID, `INSERT INTO scripts(id, data, source, updated_at) VALUES(?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET data = excluded.data, source = excluded.source, updated_at = excluded.updated_at`,
		script.ID, string(data), script.Source, at.UnixNano())
	if err == nil {
		s.bumpCatalogVersion()
	}
	return err
}

func (s *Store) deleteScript(id string, at time.Time, actor string) error {
	err := s.execAdminChange(at, actor, "script.delete", id, `DELETE FROM scripts WHERE id = ?`, id)
	if err == nil {
		s.bumpCatalogVersion()
	}
	return err
}

func (s *Store) loadScript(id string) (Script, error) {
	var (
		data   string
		source string
	)
	err := s.reader().QueryRow(`SELECT data, source FROM scripts WHERE id = ?`, id).Scan(&data, &source)
	if errors.Is(err, sql.ErrNoRows) {
		return Script{}, notFound("script " + id)
	}
	if err != nil {
		return Script{}, err
	}
	var script Script
	if err := json.Unmarshal([]byte(data), &script.Script); err != nil {
		return Script{}, err
	}
	script.Source = source
	return script, nil
}

func (s *Store) listScripts() ([]Script, error) {
	rows, err := s.reader().Query(`SELECT data, source FROM scripts ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Script
	for rows.Next() {
		var (
			data   string
			source string
		)
		if err := rows.Scan(&data, &source); err != nil {
			return nil, err
		}
		var script Script
		if err := json.Unmarshal([]byte(data), &script.Script); err != nil {
			return nil, err
		}
		script.Source = source
		out = append(out, script)
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------------------
// tasks

// taskRecord is the internal, fully materialized task snapshot. Restricted
// fields (raw input, node configs) never leave this package.
type taskRecord struct {
	ReportNumber   int64
	Task           model.Task
	RuleID         string
	RetryOf        string
	SubscriptionID string
	ScheduleID     string
	Input          InputRequest
	Nodes          []model.ProxyNode
	// Resolver is the subscription's hosts/dns settings frozen with Nodes.
	Resolver     *model.ResolverProfile
	Scripts      []Script
	Params       Params
	GroupID      string
	PerNodeLimit *model.PayloadBytes
}

func (s *Store) insertTask(tx *sql.Tx, rec *taskRecord, at time.Time) error {
	task := rec.Task
	filter, items, backends, selection, params, progress, failure, err := marshalTaskParts(task, rec.Params)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO tasks(id, group_id, user_id, rule_id, retry_of, subscription_id, schedule_id, state, input_kind, input_ref, input_file,
			filter_json, items_json, backends_json, selection_json, params_json, progress_json, failure_json,
			recognized, valid, filtered, created_at, updated_at)
		VALUES(?, ?, `+canonicalUserSQL+`, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		task.ID, rec.GroupID, task.UserID, task.UserID, rec.RuleID, rec.RetryOf, rec.SubscriptionID, rec.ScheduleID, string(task.State), string(task.Input.Kind), task.Input.Value,
		task.Input.FileName, filter, items, backends, selection, params, progress, failure,
		task.RecognizedNodes, task.ValidNodes, task.FilteredNodes, task.CreatedAt.UnixNano(), at.UnixNano())
	if err != nil {
		return err
	}
	if err = tx.QueryRow("SELECT number FROM tasks_links WHERE resource=?", task.ID).Scan(&rec.ReportNumber); err != nil {
		return err
	}
	kind := rec.Input.Kind
	value := rec.Input.Value
	fileName := rec.Input.FileName
	if kind == "" {
		kind = task.Input.Kind
	}
	if value == "" {
		value = task.Input.Value
	}
	if fileName == "" {
		fileName = task.Input.FileName
	}
	if _, err := tx.Exec(`INSERT INTO task_inputs(task_id, kind, value, file_name) VALUES(?, ?, ?, ?)`,
		task.ID, string(kind), value, fileName); err != nil {
		return err
	}
	for i, node := range rec.Nodes {
		source, err := json.Marshal(node.Source)
		if err != nil {
			return err
		}
		config, err := json.Marshal(node.Config)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO task_nodes(task_id, seq, instance_id, name, protocol, server, port, source_json, config_json)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			task.ID, i, node.InstanceID, node.Name, node.Protocol, node.Server, node.Port, string(source), string(config)); err != nil {
			return err
		}
	}
	if rec.Resolver.Persistable() {
		profile, err := json.Marshal(rec.Resolver)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO task_resolvers(task_id, profile_json) VALUES(?, ?)
			ON CONFLICT(task_id) DO UPDATE SET profile_json = excluded.profile_json`, task.ID, string(profile)); err != nil {
			return err
		}
	}
	for _, script := range rec.Scripts {
		descriptor, err := json.Marshal(script.Script)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO task_scripts(task_id, script_id, item_id, descriptor_json, source)
			VALUES(?, ?, ?, ?, ?) ON CONFLICT(task_id, script_id) DO UPDATE SET
			item_id = excluded.item_id, descriptor_json = excluded.descriptor_json, source = excluded.source`,
			task.ID, script.ID, script.ItemID, string(descriptor), script.Source); err != nil {
			return err
		}
	}
	for _, backendID := range task.Backends {
		if _, err := tx.Exec(`INSERT INTO task_backends(task_id, backend_id, state, attempt, failure_json, updated_at)
			VALUES(?, ?, ?, 0, '', ?) ON CONFLICT(task_id, backend_id) DO NOTHING`,
			task.ID, backendID, string(RunPending), at.UnixNano()); err != nil {
			return err
		}
	}
	return nil
}

func marshalTaskParts(task model.Task, params Params) (filter, items, backends, selection, paramsJSON, progress, failure string, err error) {
	rawFilter, err := json.Marshal(task.Filter)
	if err != nil {
		return
	}
	rawItems, err := json.Marshal(nonNilStrings(task.Items))
	if err != nil {
		return
	}
	rawBackends, err := json.Marshal(nonNilStrings(task.Backends))
	if err != nil {
		return
	}
	rawSelection, err := json.Marshal(task.Selection)
	if err != nil {
		return
	}
	rawParams, err := json.Marshal(params)
	if err != nil {
		return
	}
	rawProgress, err := json.Marshal(task.Progress)
	if err != nil {
		return
	}
	var rawFailure string
	if task.Failure != nil {
		data, mErr := json.Marshal(task.Failure)
		if mErr != nil {
			err = mErr
			return
		}
		rawFailure = string(data)
	}
	return string(rawFilter), string(rawItems), string(rawBackends), string(rawSelection),
		string(rawParams), string(rawProgress), rawFailure, nil
}

func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

func (s *Store) loadTask(id string) (*taskRecord, error) {
	row := s.reader().QueryRow(`SELECT (SELECT number FROM tasks_links WHERE resource=tasks.id),id, group_id, user_id, rule_id, retry_of, subscription_id, schedule_id, state, input_kind, input_ref, input_file,
		filter_json, items_json, backends_json, selection_json, params_json, progress_json, failure_json,
		recognized, valid, filtered, created_at, updated_at
		FROM tasks WHERE id = ?`, id)
	rec := &taskRecord{}
	var (
		state, failureJSON                      string
		filterJSON, itemsJSON, backendsJSON     string
		selectionJSON, paramsJSON, progressJSON string
		createdAt, updatedAt                    int64
	)
	task := model.Task{}
	err := row.Scan(&rec.ReportNumber, &task.ID, &rec.GroupID, &task.UserID, &rec.RuleID, &rec.RetryOf, &rec.SubscriptionID, &rec.ScheduleID, &state, &task.Input.Kind,
		&task.Input.Value, &task.Input.FileName, &filterJSON, &itemsJSON, &backendsJSON, &selectionJSON,
		&paramsJSON, &progressJSON, &failureJSON, &task.RecognizedNodes, &task.ValidNodes, &task.FilteredNodes,
		&createdAt, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, notFound("task " + id)
	}
	if err != nil {
		return nil, err
	}
	task.State = model.TaskState(state)
	task.CreatedAt = time.Unix(0, createdAt)
	task.UpdatedAt = time.Unix(0, updatedAt)
	if err := json.Unmarshal([]byte(filterJSON), &task.Filter); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(itemsJSON), &task.Items); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(backendsJSON), &task.Backends); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(selectionJSON), &task.Selection); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(paramsJSON), &rec.Params); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(progressJSON), &task.Progress); err != nil {
		return nil, err
	}
	if failureJSON != "" {
		var failure model.Failure
		if err := json.Unmarshal([]byte(failureJSON), &failure); err != nil {
			return nil, err
		}
		task.Failure = &failure
	}
	var requested string
	err = s.reader().QueryRow("SELECT requested_limit FROM task_budget WHERE task_id=?", id).Scan(&requested)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if requested != "" {
		if err = json.Unmarshal([]byte(requested), &rec.PerNodeLimit); err != nil {
			return nil, err
		}
	}
	rec.Task = task
	if err := s.loadTaskInput(rec); err != nil {
		return nil, err
	}
	if err := s.loadTaskNodes(rec); err != nil {
		return nil, err
	}
	if err := s.loadTaskResolver(rec); err != nil {
		return nil, err
	}
	if err := s.loadTaskScripts(rec); err != nil {
		return nil, err
	}
	return rec, nil
}

func (s *Store) loadTaskInput(rec *taskRecord) error {
	var kind string
	err := s.reader().QueryRow(`SELECT kind, value, file_name FROM task_inputs WHERE task_id = ?`, rec.Task.ID).
		Scan(&kind, &rec.Input.Value, &rec.Input.FileName)
	if errors.Is(err, sql.ErrNoRows) {
		rec.Input.Kind = rec.Task.Input.Kind
		return nil
	}
	if err != nil {
		return err
	}
	rec.Input.Kind = model.InputKind(kind)
	return nil
}

func (s *Store) loadTaskNodes(rec *taskRecord) error {
	rows, err := s.reader().Query(`SELECT instance_id, name, protocol, server, port, source_json, config_json
		FROM task_nodes WHERE task_id = ? ORDER BY seq`, rec.Task.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			node       model.ProxyNode
			sourceJSON string
			configJSON string
		)
		if err := rows.Scan(&node.InstanceID, &node.Name, &node.Protocol, &node.Server, &node.Port,
			&sourceJSON, &configJSON); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(sourceJSON), &node.Source); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(configJSON), &node.Config); err != nil {
			return err
		}
		rec.Nodes = append(rec.Nodes, node)
	}
	return rows.Err()
}

func (s *Store) loadTaskResolver(rec *taskRecord) error {
	var profile string
	err := s.reader().QueryRow(`SELECT profile_json FROM task_resolvers WHERE task_id = ?`, rec.Task.ID).Scan(&profile)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var p model.ResolverProfile
	if err := json.Unmarshal([]byte(profile), &p); err != nil {
		return err
	}
	rec.Resolver = &p
	return nil
}

func (s *Store) loadTaskScripts(rec *taskRecord) error {
	rows, err := s.reader().Query(`SELECT descriptor_json, source FROM task_scripts WHERE task_id = ? ORDER BY script_id`, rec.Task.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			descriptorJSON string
			source         string
		)
		if err := rows.Scan(&descriptorJSON, &source); err != nil {
			return err
		}
		var script Script
		if err := json.Unmarshal([]byte(descriptorJSON), &script.Script); err != nil {
			return err
		}
		script.Source = source
		rec.Scripts = append(rec.Scripts, script)
	}
	return rows.Err()
}

func (s *Store) updateTask(rec *taskRecord, at time.Time) error {
	filter, items, backends, selection, params, progress, failure, err := marshalTaskParts(rec.Task, rec.Params)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`UPDATE tasks SET state = ?, input_kind = ?, input_ref = ?, input_file = ?,
		filter_json = ?, items_json = ?, backends_json = ?, selection_json = ?, params_json = ?,
		progress_json = ?, failure_json = ?, recognized = ?, valid = ?, filtered = ?, updated_at = ?
		WHERE id = ?`,
		string(rec.Task.State), string(rec.Task.Input.Kind), rec.Task.Input.Value, rec.Task.Input.FileName,
		filter, items, backends, selection, params, progress, failure, rec.Task.RecognizedNodes,
		rec.Task.ValidNodes, rec.Task.FilteredNodes, at.UnixNano(), rec.Task.ID)
	if err != nil {
		return err
	}
	if rec.Task.State.Terminal() {
		if _, err = tx.Exec("UPDATE task_budget SET closed=1,uncertain=0 WHERE task_id=?", rec.Task.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) listTaskStatuses(userID string, admin bool, group string) ([]TaskStatusView, error) {
	query := `SELECT id, state, progress_json, failure_json, updated_at, user_id,created_at,group_id,selection_json,filtered,(SELECT number FROM tasks_links WHERE resource=tasks.id),
		coalesce(json_extract(params_json,'$.diagnostic'),''), subscription_id, schedule_id FROM tasks WHERE group_id=?`
	args := []any{group}
	if !admin {
		query += ` AND user_id = ?`
		args = append(args, userID)
	}
	query += ` ORDER BY created_at DESC`
	rows, err := s.reader().Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TaskStatusView
	for rows.Next() {
		var (
			status    TaskStatusView
			state     string
			progress  string
			failure   string
			updatedAt int64
			createdAt int64
			selection string
			filtered  int
		)
		if err := rows.Scan(&status.TaskID, &state, &progress, &failure, &updatedAt, &status.ActorID, &createdAt, &status.GroupID, &selection, &filtered, &status.ReportNumber, &status.DiagnosticMode, &status.SubscriptionID, &status.ScheduleID); err != nil {
			return nil, err
		}
		status.CreatedAt = time.Unix(0, createdAt)
		status.State = model.TaskState(state)
		if err := json.Unmarshal([]byte(progress), &status.Progress); err != nil {
			return nil, err
		}
		status.SplitBackendProgress()
		var items model.ItemSelection
		if err := json.Unmarshal([]byte(selection), &items); err != nil {
			return nil, err
		}
		status.Title = testTitle(items)
		status.ItemLabels = selectedLabels(items)
		if status.Progress.NodesTotal == 0 {
			status.Progress.NodesTotal = filtered
		}
		if failure != "" {
			var f model.Failure
			if err := json.Unmarshal([]byte(failure), &f); err != nil {
				return nil, err
			}
			status.Failure = publicFailure(&f)
		}
		status.UpdatedAt = time.Unix(0, updatedAt)
		out = append(out, status)
	}
	return out, rows.Err()
}

func (s *Store) listNonTerminalTasks() ([]string, error) {
	rows, err := s.reader().Query(`SELECT id FROM tasks WHERE state IN (?, ?, ?) ORDER BY created_at`,
		string(model.TaskPending), string(model.TaskRunning), string(model.TaskCanceling))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Store) loadBackendRuns(taskID string) (map[string]BackendRun, error) {
	rows, err := s.reader().Query(`SELECT backend_id, state, attempt, failure_json, updated_at
		FROM task_backends WHERE task_id = ?`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]BackendRun{}
	for rows.Next() {
		var (
			run       BackendRun
			state     string
			failure   string
			updatedAt int64
		)
		if err := rows.Scan(&run.BackendID, &state, &run.Attempt, &failure, &updatedAt); err != nil {
			return nil, err
		}
		run.State = BackendRunState(state)
		run.UpdatedAt = time.Unix(0, updatedAt)
		if failure != "" {
			var f model.Failure
			if err := json.Unmarshal([]byte(failure), &f); err != nil {
				return nil, err
			}
			run.Failure = &f
		}
		out[run.BackendID] = run
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	notices, err := s.reader().Query(`SELECT backend_id, code FROM task_backend_notices WHERE task_id = ? ORDER BY backend_id, code`, taskID)
	if err != nil {
		return nil, err
	}
	defer notices.Close()
	for notices.Next() {
		var backendID, code string
		if err := notices.Scan(&backendID, &code); err != nil {
			return nil, err
		}
		if run, ok := out[backendID]; ok {
			run.Notices = append(run.Notices, code)
			out[backendID] = run
		}
	}
	return out, notices.Err()
}

// addBackendNotice records an execution notice for one backend of a task.
func (s *Store) addBackendNotice(taskID, backendID, code string) error {
	_, err := s.db.Exec(`INSERT OR IGNORE INTO task_backend_notices(task_id, backend_id, code) VALUES(?, ?, ?)`, taskID, backendID, code)
	return err
}

func addBackendNoticeTx(tx *sql.Tx, taskID, backendID, code string) error {
	if code == "" {
		return nil
	}
	_, err := tx.Exec(`INSERT OR IGNORE INTO task_backend_notices(task_id, backend_id, code) VALUES(?, ?, ?)`, taskID, backendID, code)
	return err
}

func (s *Store) setBackendRun(taskID, backendID string, state BackendRunState, attempt int, failure *model.Failure, at time.Time) error {
	failureJSON, err := marshalFailure(failure)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO task_backends(task_id, backend_id, state, attempt, failure_json, updated_at)
		VALUES(?, ?, ?, ?, ?, ?)
		ON CONFLICT(task_id, backend_id) DO UPDATE SET state = excluded.state, attempt = excluded.attempt,
		failure_json = excluded.failure_json, updated_at = excluded.updated_at`,
		taskID, backendID, string(state), attempt, failureJSON, at.UnixNano())
	return err
}

func marshalFailure(failure *model.Failure) (string, error) {
	if failure == nil {
		return "", nil
	}
	data, err := json.Marshal(failure)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// loadMeasurements returns the measurements of each backend's current attempt.
// task_backends.attempt is the attempt currently in effect per backend (and is
// raised by newer receipts), so a retest only reports its own attempt: rows
// retained from an earlier attempt, including values the retest no longer
// reported, are excluded. Rows of a backend without a task_backends record are
// ignored for the same reason.
func (s *Store) loadMeasurements(taskID string) ([]model.Measurement, error) {
	// Attempt zero records a direction skipped at confirmation. All worker
	// receipts have positive attempt numbers and only the current one is visible.
	rows, err := s.reader().Query(`SELECT m.data_json FROM measurements m
		JOIN task_backends tb ON tb.task_id = m.task_id AND tb.backend_id = m.backend_id
		WHERE m.task_id = ? AND (m.attempt = tb.attempt OR m.attempt = 0)
		ORDER BY m.backend_id, m.node_id, m.item_id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Measurement
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var m model.Measurement
		if err := json.Unmarshal([]byte(data), &m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) loadScriptRuns(taskID string) ([]model.ScriptRun, error) {
	// Only the current attempt of each backend is part of the result; rows
	// retained from an earlier attempt must not be mixed into a retest's report.
	rows, err := s.reader().Query(`SELECT sr.data_json FROM script_runs sr
		JOIN task_backends tb ON tb.task_id = sr.task_id AND tb.backend_id = sr.backend_id
		WHERE sr.task_id = ? AND sr.attempt = tb.attempt
		ORDER BY sr.backend_id, sr.node_id, sr.script_id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.ScriptRun
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var run model.ScriptRun
		if err := json.Unmarshal([]byte(data), &run); err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, rows.Err()
}

// applyMeasurements stores measurements with an attempt guard. An older attempt
// can never overwrite a newer one, while a same-attempt update is allowed so
// the terminal receipt of an attempt can replace the values first reported by
// its progress receipt.
func applyMeasurements(tx *sql.Tx, receipt Receipt, at time.Time) error {
	for _, in := range receipt.Measurements {
		m := in
		m.TaskID = receipt.TaskID
		m.BackendID = receipt.BackendID
		m.Attempt = receipt.Attempt
		m.Message = importer.Redact(m.Message)
		if m.TestedAt.IsZero() {
			m.TestedAt = at
		}
		data, err := json.Marshal(m)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO measurements(task_id, backend_id, node_id, item_id, attempt, tested_at, data_json)
			VALUES(?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(task_id, backend_id, node_id, item_id) DO UPDATE SET
			attempt = excluded.attempt, tested_at = excluded.tested_at, data_json = excluded.data_json
			WHERE excluded.attempt >= measurements.attempt`,
			m.TaskID, m.BackendID, m.NodeID, m.ItemID, m.Attempt, m.TestedAt.UnixNano(), string(data)); err != nil {
			return err
		}
	}
	for _, in := range receipt.ScriptRuns {
		run := in
		run.TaskID = receipt.TaskID
		run.BackendID = receipt.BackendID
		run.Message = importer.Redact(run.Message)
		data, err := json.Marshal(run)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO script_runs(task_id, backend_id, node_id, script_id, attempt, data_json)
			VALUES(?, ?, ?, ?, ?, ?)
			ON CONFLICT(task_id, backend_id, node_id, script_id, attempt) DO UPDATE SET data_json = excluded.data_json`,
			run.TaskID, run.BackendID, run.NodeID, run.ScriptID, receipt.Attempt, string(data)); err != nil {
			return err
		}
	}
	return nil
}

// insertReceipt records one receipt and reports whether its payload should be
// applied. Progress (Final=false) and terminal (Final=true) receipts of the
// same attempt share one row so a terminal receipt can upgrade an earlier
// progress receipt; a repeated terminal receipt, or any receipt arriving after
// the attempt's terminal one, is a duplicate and is rejected. Repeated progress
// receipts are applied again because they may carry additional observations for
// the same attempt.
func insertReceipt(tx *sql.Tx, receipt Receipt, at time.Time) (bool, error) {
	final := 0
	if receipt.Final {
		final = 1
	}
	var existingFinal int
	err := tx.QueryRow(`SELECT final FROM receipts WHERE task_id = ? AND backend_id = ? AND attempt = ?`,
		receipt.TaskID, receipt.BackendID, receipt.Attempt).Scan(&existingFinal)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if _, err := tx.Exec(`INSERT INTO receipts(task_id, backend_id, attempt, received_at, final) VALUES(?, ?, ?, ?, ?)`,
			receipt.TaskID, receipt.BackendID, receipt.Attempt, at.UnixNano(), final); err != nil {
			return false, err
		}
		return true, nil
	case err != nil:
		return false, err
	}
	if existingFinal != 0 || !receipt.Final {
		// A terminal receipt already landed, or this is another progress
		// receipt whose payload may still be upserted.
		if existingFinal != 0 {
			return false, nil
		}
		return true, nil
	}
	if _, err := tx.Exec(`UPDATE receipts SET final = 1, received_at = ? WHERE task_id = ? AND backend_id = ? AND attempt = ?`,
		at.UnixNano(), receipt.TaskID, receipt.BackendID, receipt.Attempt); err != nil {
		return false, err
	}
	return true, nil
}

// ---------------------------------------------------------------------------
// rules

func (s *Store) putRule(ctx context.Context, actor, action string, rule Rule, group Group, at time.Time) error {
	filter, err := json.Marshal(rule.Filter)
	if err != nil {
		return err
	}
	items, err := json.Marshal(nonNilStrings(rule.Items))
	if err != nil {
		return err
	}
	backends, err := json.Marshal(nonNilStrings(rule.Backends))
	if err != nil {
		return err
	}
	params, err := json.Marshal(rule.Params)
	if err != nil {
		return err
	}
	cap, err := json.Marshal(rule.PerNodeLimit)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = recheckScope(ctx, tx, actor, group); err != nil {
		return err
	}
	if rule.IsDefault {
		if rule.GroupID != "" {
			if _, err = tx.ExecContext(ctx, `UPDATE rules SET is_default = 0 WHERE group_id = ? AND id != ?`, rule.GroupID, rule.ID); err != nil {
				return err
			}
		} else {
			if _, err = tx.ExecContext(ctx, `UPDATE rules SET is_default = 0 WHERE group_id = '' AND owner_id = `+canonicalUserSQL+` AND id != ?`, rule.OwnerID, rule.OwnerID, rule.ID); err != nil {
				return err
			}
		}
	}
	isDefaultInt := 0
	if rule.IsDefault {
		isDefaultInt = 1
	}
	_, err = tx.Exec(`INSERT INTO rules(id, group_id, per_node_limit, owner_id, name, description, is_default, sort_by, filter_json, items_json, backends_json, params_json, created_at, updated_at)
		VALUES(?, ?, ?, `+canonicalUserSQL+`, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, description = excluded.description, is_default = excluded.is_default, sort_by = excluded.sort_by,
		per_node_limit=excluded.per_node_limit, filter_json = excluded.filter_json,
		items_json = excluded.items_json, backends_json = excluded.backends_json,
		params_json = excluded.params_json, updated_at = excluded.updated_at`,
		rule.ID, rule.GroupID, string(cap), rule.OwnerID, rule.OwnerID, rule.Name, rule.Description, isDefaultInt, rule.SortBy, string(filter), string(items), string(backends), string(params),
		rule.CreatedAt.UnixNano(), at.UnixNano())
	if err != nil {
		return err
	}
	if group.ID != "" {
		if err = auditIdentity(tx, at.UnixNano(), actor, group.ID, action, rule.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const ruleSelect = `SELECT id, group_id, per_node_limit, owner_id, name, description, is_default, sort_by, filter_json, items_json, backends_json, params_json,
		created_at, updated_at,(SELECT number FROM rules_links WHERE resource=rules.id) FROM rules`

func (s *Store) loadRule(id string) (Rule, error) {
	rule, err := scanRule(s.reader().QueryRow(ruleSelect+" WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Rule{}, notFound("rule " + id)
	}
	return rule, err
}

func scanRule(row interface{ Scan(...any) error }) (Rule, error) {
	var (
		rule                            Rule
		filter, items, backends, params string
		createdAt, updatedAt            int64
		isDefault                       int
	)
	var cap string
	err := row.Scan(&rule.ID, &rule.GroupID, &cap, &rule.OwnerID, &rule.Name, &rule.Description, &isDefault, &rule.SortBy, &filter, &items, &backends, &params, &createdAt, &updatedAt, &rule.Number)
	if err != nil {
		return Rule{}, err
	}
	rule.IsDefault = isDefault != 0
	if err = json.Unmarshal([]byte(cap), &rule.PerNodeLimit); err != nil {
		return Rule{}, err
	}
	rule.CreatedAt = time.Unix(0, createdAt)
	rule.UpdatedAt = time.Unix(0, updatedAt)
	if err := json.Unmarshal([]byte(filter), &rule.Filter); err != nil {
		return Rule{}, err
	}
	if err := json.Unmarshal([]byte(items), &rule.Items); err != nil {
		return Rule{}, err
	}
	if err := json.Unmarshal([]byte(backends), &rule.Backends); err != nil {
		return Rule{}, err
	}
	if err := json.Unmarshal([]byte(params), &rule.Params); err != nil {
		return Rule{}, err
	}
	return rule, nil
}

func (s *Store) listRules(ownerID string, admin bool, group string) ([]Rule, error) {
	query := ruleSelect + ` WHERE group_id=?`
	args := []any{group}
	if !admin {
		query += ` AND owner_id = ?`
		args = append(args, ownerID)
	}
	query += ` ORDER BY is_default DESC, created_at DESC`
	rows, err := s.reader().Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Rule{}
	for rows.Next() {
		rule, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rule)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func setBackendRunTx(tx *sql.Tx, taskID, backendID string, state BackendRunState, attempt int, failure *model.Failure, at time.Time) error {
	failureJSON, err := marshalFailure(failure)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO task_backends(task_id, backend_id, state, attempt, failure_json, updated_at)
		VALUES(?, ?, ?, ?, ?, ?)
		ON CONFLICT(task_id, backend_id) DO UPDATE SET state = excluded.state, attempt = excluded.attempt,
		failure_json = excluded.failure_json, updated_at = excluded.updated_at`,
		taskID, backendID, string(state), attempt, failureJSON, at.UnixNano())
	return err
}
