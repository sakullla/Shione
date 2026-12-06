package control

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/model"
)

// v5UsageArchiveDDL is the usage_archive layout shipped with schema version 5.
const v5UsageArchiveDDL = `CREATE TABLE usage_archive (
	period TEXT NOT NULL,
	group_id TEXT NOT NULL,
	user_id TEXT NOT NULL,
	tasks INTEGER NOT NULL DEFAULT 0,
	up INTEGER NOT NULL DEFAULT 0,
	down INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (period, group_id, user_id)
)`

var v6Tables = []string{"agent_enrollments", "agent_credentials", "backend_quota", "usage_archive"}

func schemaVersion(t *testing.T, db *sql.DB) int {
	t.Helper()
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	return version
}

func tableSQL(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, name := range v6Tables {
		var ddl string
		if err := db.QueryRow("SELECT sql FROM sqlite_master WHERE type='table' AND name=?", name).Scan(&ddl); err != nil {
			t.Fatalf("table %s: %v", name, err)
		}
		out[name] = ddl
	}
	return out
}

func primaryKey(t *testing.T, db *sql.DB, table string) []string {
	t.Helper()
	rows, err := db.Query("SELECT name FROM pragma_table_info(?) WHERE pk>0 ORDER BY pk", table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		cols = append(cols, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return cols
}

func TestFreshDatabaseIsSchemaV6(t *testing.T) {
	env := newTestEnv(t, false)
	db := env.ctrl.store.db
	if v := schemaVersion(t, db); v != currentSchemaVersion || currentSchemaVersion != 10 {
		t.Fatalf("fresh schema version %d (current %d), want 10", v, currentSchemaVersion)
	}
	tableSQL(t, db)
	if pk := strings.Join(primaryKey(t, db, "usage_archive"), ","); pk != "period,group_id,user_id,backend_id" {
		t.Fatalf("usage_archive primary key %q", pk)
	}
	if pk := strings.Join(primaryKey(t, db, "backend_quota"), ","); pk != "scope,backend_id" {
		t.Fatalf("backend_quota primary key %q", pk)
	}
	// Reopening a current database is a no-op.
	env.reopen(false)
	if v := schemaVersion(t, env.ctrl.store.db); v != 10 {
		t.Fatalf("reopened schema version %d", v)
	}
}

func TestMigrateV5FixtureToV6PreservesData(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	task := mustSubmit(t, env, "alice", []string{"b1"})
	if err := env.ctrl.SetPersonalLimits(ctx, "root", "alice", GroupLimits{Tasks: 7, UploadBytes: 100, DownloadBytes: 200}); err != nil {
		t.Fatal(err)
	}
	fresh := tableSQL(t, env.ctrl.store.db)
	if err := env.ctrl.Close(); err != nil {
		t.Fatal(err)
	}
	env.ctrl = nil

	// Rewrite the file into the exact version 5 layout with archived usage.
	raw, err := sql.Open("sqlite", env.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = raw.Exec(`
DROP TABLE agent_enrollments;
DROP TABLE agent_credentials;
DROP TABLE backend_quota;
DROP TABLE usage_archive;
` + v5UsageArchiveDDL + `;
INSERT INTO usage_archive VALUES('2026-11','','alice',3,10,20),('2026-11','g1','alice',1,5,6);
INSERT INTO group_grants VALUES('g1','{"tasks":9}','{"tasks":4}');
DELETE FROM migration_history WHERE version>=6;
PRAGMA user_version=5;`); err != nil {
		t.Fatal(err)
	}
	if v := schemaVersion(t, raw); v != 5 {
		t.Fatalf("fixture version %d", v)
	}
	if err = raw.Close(); err != nil {
		t.Fatal(err)
	}

	ctrl := env.reopen(false)
	db := ctrl.store.db
	if v := schemaVersion(t, db); v != 10 {
		t.Fatalf("upgraded schema version %d, want 10", v)
	}
	if upgraded := tableSQL(t, db); !equalStringMaps(upgraded, fresh) {
		t.Fatalf("upgraded tables differ from fresh layout:\nupgraded %v\nfresh %v", upgraded, fresh)
	}
	if pk := strings.Join(primaryKey(t, db, "usage_archive"), ","); pk != "period,group_id,user_id,backend_id" {
		t.Fatalf("usage_archive primary key %q", pk)
	}
	var history int
	if err = db.QueryRow("SELECT count(*) FROM migration_history WHERE version=6").Scan(&history); err != nil || history != 1 {
		t.Fatalf("migration history v6 rows %d err %v", history, err)
	}

	rows, err := db.Query("SELECT group_id,backend_id,tasks,up,down FROM usage_archive WHERE period='2026-11' AND user_id='alice' ORDER BY group_id")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var group, backend string
		var tasks, up, down int64
		if err = rows.Scan(&group, &backend, &tasks, &up, &down); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%s/[%s]/%d/%d/%d", group, backend, tasks, up, down))
	}
	rows.Close()
	if strings.Join(got, " ") != "/[]/3/10/20 g1/[]/1/5/6" {
		t.Fatalf("archived usage after upgrade %v", got)
	}

	if b, err := ctrl.store.loadBackend("b1"); err != nil || b.ID != "b1" || b.Kind != model.BackendLocal {
		t.Fatalf("backend after upgrade %+v %v", b, err)
	}
	if st, err := ctrl.Status(ctx, "alice", task.TaskID); err != nil || st.TaskID != task.TaskID {
		t.Fatalf("task after upgrade %+v %v", st, err)
	}
	if limits, err := personalLimits(ctx, db, "alice"); err != nil || limits != (GroupLimits{Tasks: 7, UploadBytes: 100, DownloadBytes: 200}) {
		t.Fatalf("personal limits after upgrade %+v %v", limits, err)
	}
	var allocation, policy string
	if err = db.QueryRow("SELECT allocation,policy FROM group_grants WHERE group_id='g1'").Scan(&allocation, &policy); err != nil ||
		allocation != `{"tasks":9}` || policy != `{"tasks":4}` {
		t.Fatalf("group quota after upgrade %q %q %v", allocation, policy, err)
	}

	// Archive rollup keeps working against the widened primary key.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = rollupAndDeleteTaskTx(ctx, tx, task.TaskID); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestNewerSchemaIsRejected(t *testing.T) {
	env := newTestEnv(t, false)
	if err := env.ctrl.Close(); err != nil {
		t.Fatal(err)
	}
	env.ctrl = nil
	raw, err := sql.Open("sqlite", env.path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = raw.Exec("PRAGMA user_version=11"); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	if s, err := OpenStore(env.path); err == nil {
		s.Close()
		t.Fatal("opened a database newer than this build")
	}
}

func TestAgentBackendKindIsNotManuallyRegistrable(t *testing.T) {
	if model.BackendAgent != "agent" {
		t.Fatalf("BackendAgent = %q", model.BackendAgent)
	}
	env := newTestEnv(t, false)
	_, err := env.ctrl.RegisterBackend(context.Background(), "root", BackendInput{
		ID: "a1", Name: "a1", Kind: model.BackendAgent, Address: "http://127.0.0.1:9",
	})
	if !IsCode(err, CodeInvalid) {
		t.Fatalf("manual agent registration err %v, want %s", err, CodeInvalid)
	}
}

func equalStringMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
