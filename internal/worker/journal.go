package worker

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

type attemptID struct {
	task, backend string
	attempt       int
}

// A separate journal on each backend stores receipts only. Node configs,
// scripts and subscription credentials never enter it. Admission commits
// before the first network operation.
type attemptJournal struct {
	db *sql.DB
	id string
}

func openJournal(dir string) (*attemptJournal, error) {
	if dir == "" {
		return nil, nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "attempts.sqlite")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = file.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if _, err = db.Exec(`PRAGMA busy_timeout=5000;
		CREATE TABLE IF NOT EXISTS attempts (
			task TEXT NOT NULL, backend TEXT NOT NULL, attempt INTEGER NOT NULL,
			status BLOB NOT NULL, heartbeat INTEGER NOT NULL, stop INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (task,backend,attempt));
        CREATE TABLE IF NOT EXISTS journal_identity (singleton INTEGER PRIMARY KEY CHECK(singleton=1),id TEXT NOT NULL);
        INSERT OR IGNORE INTO journal_identity VALUES(1,lower(hex(randomblob(16))))`); err != nil {
		db.Close()
		return nil, err
	}
	j := &attemptJournal{db: db}
	if err = db.QueryRow("SELECT id FROM journal_identity WHERE singleton=1").Scan(&j.id); err != nil {
		db.Close()
		return nil, err
	}
	return j, nil
}

func (j *attemptJournal) claim(ctx context.Context, id attemptID, status ExecStatus) (bool, error) {
	b, err := json.Marshal(status)
	if err != nil {
		return false, err
	}
	res, err := j.db.ExecContext(ctx, `INSERT INTO attempts(task,backend,attempt,status,heartbeat)
		VALUES(?,?,?,?,?) ON CONFLICT(task,backend,attempt) DO NOTHING`, id.task, id.backend, id.attempt, b, time.Now().UnixMilli())
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

func (j *attemptJournal) load(ctx context.Context, id attemptID) (ExecStatus, error) {
	var raw []byte
	var heartbeat int64
	err := j.db.QueryRowContext(ctx, `SELECT status,heartbeat FROM attempts WHERE task=? AND backend=? AND attempt=?`, id.task, id.backend, id.attempt).Scan(&raw, &heartbeat)
	if errors.Is(err, sql.ErrNoRows) {
		return ExecStatus{State: ExecUnknown}, nil
	}
	if err != nil {
		return ExecStatus{}, err
	}
	var status ExecStatus
	if err = json.Unmarshal(raw, &status); err != nil {
		return ExecStatus{}, err
	}
	if status.State == ExecRunning && time.Since(time.UnixMilli(heartbeat)) > attemptLease {
		// A stale heartbeat cannot prove whether unreported bytes were used.
		// Preserve the last receipt and the durable claim. A late live owner
		// may still provide the final receipt, but a replay can never run.
		status.State = ExecInterrupted
	}
	return status, nil
}

// checkpoint updates the lease, persists a changed receipt if supplied, and
// observes a stop request from any worker process sharing this journal.
func (j *attemptJournal) checkpoint(id attemptID, status *ExecStatus) (bool, error) {
	var raw []byte
	if status != nil {
		var err error
		raw, err = json.Marshal(status)
		if err != nil {
			return false, err
		}
	}
	var stop bool
	err := j.db.QueryRow(`UPDATE attempts SET status=COALESCE(?,status), heartbeat=?
		WHERE task=? AND backend=? AND attempt=? RETURNING stop`, raw, time.Now().UnixMilli(), id.task, id.backend, id.attempt).Scan(&stop)
	return stop, err
}

func (j *attemptJournal) stop(ctx context.Context, id attemptID) error {
	_, err := j.db.ExecContext(ctx, `UPDATE attempts SET stop=1 WHERE task=? AND backend=? AND attempt=?`, id.task, id.backend, id.attempt)
	return err
}
