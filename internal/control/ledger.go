package control

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

// ContinuationBinder verifies a private callback or Mini App launch and records
// the original delivery destination in the same transaction as task admission.
type ContinuationBinder func(ctx context.Context, tx *sql.Tx, actor, groupID, continuationID, taskID string) error

func (c *Controller) SetContinuationBinder(f ContinuationBinder) {
	c.store.policyMu.Lock()
	defer c.store.policyMu.Unlock()
	c.continuationBinder = f
}

// TelegramDB is for the in-process Bot adapter's private tg_ tables.
func (c *Controller) TelegramDB() *sql.DB { return c.store.db }

// TelegramReadDB returns the read-only pool on file-backed databases (or the
// primary DB for in-memory stores) for read-only Bot queries.
func (c *Controller) TelegramReadDB() *sql.DB { return c.store.reader() }

func taskSchema(tx *sql.Tx) error {
	_, err := tx.Exec(`
ALTER TABLE tasks ADD COLUMN group_id TEXT NOT NULL DEFAULT '';
ALTER TABLE rules ADD COLUMN per_node_limit TEXT NOT NULL DEFAULT 'null';
ALTER TABLE rules ADD COLUMN group_id TEXT NOT NULL DEFAULT '';
CREATE INDEX tasks_group_time ON tasks(group_id,created_at);
CREATE INDEX rules_group_time ON rules(group_id,created_at);
CREATE TABLE drafts(id TEXT PRIMARY KEY, actor TEXT NOT NULL, revision INTEGER NOT NULL, snapshot TEXT NOT NULL, expires INTEGER NOT NULL, task_id TEXT NOT NULL DEFAULT '');
CREATE INDEX drafts_expiry ON drafts(expires);
CREATE TABLE personal_limits(actor TEXT PRIMARY KEY, tasks INTEGER NOT NULL, up INTEGER NOT NULL, down INTEGER NOT NULL);
CREATE TABLE task_budget(task_id TEXT PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE, period TEXT NOT NULL,
 cap_tasks INTEGER NOT NULL, cap_up INTEGER NOT NULL, cap_down INTEGER NOT NULL, started INTEGER NOT NULL DEFAULT 0,
 closed INTEGER NOT NULL DEFAULT 0, unmetered INTEGER NOT NULL DEFAULT 0, uncertain INTEGER NOT NULL DEFAULT 0, strict INTEGER NOT NULL, caps TEXT NOT NULL,requested_limit TEXT NOT NULL DEFAULT 'null');
CREATE INDEX task_budget_period ON task_budget(period);
CREATE TABLE attempt_usage(task_id TEXT NOT NULL,backend TEXT NOT NULL,attempt INTEGER NOT NULL,seq INTEGER NOT NULL,up INTEGER NOT NULL,down INTEGER NOT NULL,
 PRIMARY KEY(task_id,backend,attempt),FOREIGN KEY(task_id) REFERENCES tasks(id) ON DELETE CASCADE);
CREATE TABLE control_secrets(id INTEGER PRIMARY KEY, node_key BLOB NOT NULL);
INSERT INTO control_secrets VALUES(1,randomblob(32));
INSERT INTO migration_history VALUES(2,unixepoch(),EXISTS(SELECT 1 FROM tasks));
PRAGMA user_version=2;
`)
	if err != nil {
		return err
	}
	return replaySchema(tx)
}
func replaySchema(tx *sql.Tx) error {
	_, err := tx.Exec(`CREATE TABLE attempt_dispatch(task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,backend TEXT NOT NULL,attempt INTEGER NOT NULL,
        journal TEXT NOT NULL,request BLOB,PRIMARY KEY(task_id,backend,attempt));
        CREATE INDEX drafts_continuation ON drafts(actor,json_extract(snapshot,'$.Request.continuation_id'),expires) WHERE task_id='';
        INSERT INTO migration_history VALUES(3,unixepoch(),0);
        PRAGMA user_version=3;`)
	if err != nil {
		return err
	}
	return workspaceLinksSchema(tx)
}

func (s *Store) upgradeTaskSchema(apply func(*sql.Tx) error) error {
	if err := s.backupLegacy(); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := apply(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func transferTaskHistory(ctx context.Context, tx *sql.Tx, oldID, newID string) error {
	// Submitted ownership follows tasks.user_id in the identity transaction.
	// Pending user interactions require a new preview after a principal changes.
	if _, err := tx.ExecContext(ctx, "DELETE FROM drafts WHERE actor IN (?,?) AND task_id=''", oldID, newID); err != nil {
		return err
	}
	if err := moveBackendQuotas(ctx, tx, oldID, newID); err != nil {
		return err
	}
	// Transfer personal subscriptions, schedules and trend metrics ownership.
	if _, err := tx.ExecContext(ctx, "UPDATE subscriptions SET user_id=? WHERE user_id=? AND group_id=''", newID, oldID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE schedules SET user_id=? WHERE user_id=? AND group_id=''", newID, oldID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE subscription_metrics SET user_id=? WHERE user_id=? AND group_id=''", newID, oldID); err != nil {
		return err
	}
	// Preserve user preferences when linking a Telegram identity to a Web
	// account if the destination account does not yet have saved preferences.
	var oldPrefs string
	var oldPrefsAt int64
	if err := tx.QueryRowContext(ctx, "SELECT prefs_json,updated_at FROM user_preferences WHERE user_id=?", oldID).Scan(&oldPrefs, &oldPrefsAt); err == nil {
		if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO user_preferences(user_id,prefs_json,updated_at) VALUES(?,?,?)", newID, oldPrefs, oldPrefsAt); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM user_preferences WHERE user_id=?", oldID); err != nil {
			return err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	// Explicit per-person limits follow the identity; on overlap keep the stricter grant.
	var old GroupLimits
	err := tx.QueryRowContext(ctx, "SELECT tasks,up,down FROM personal_limits WHERE actor=?", oldID).Scan(&old.Tasks, &old.UploadBytes, &old.DownloadBytes)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	other, err := personalLimits(ctx, tx, newID)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO personal_limits VALUES(?,?,?,?)", newID, limited(old.Tasks, other.Tasks), limited(old.UploadBytes, other.UploadBytes), limited(old.DownloadBytes, other.DownloadBytes)); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM personal_limits WHERE actor=?", oldID)
	return err
}

type usageReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}
type UsageView struct {
	MemberNames           map[string]string      `json:"member_names,omitempty"`
	Period                string                 `json:"period"`
	Limits                GroupLimits            `json:"limits"`
	Used                  GroupLimits            `json:"used"`
	Reserved              GroupLimits            `json:"reserved"`
	Remaining             GroupLimits            `json:"remaining"`
	PendingReconciliation int                    `json:"pending_reconciliation"`
	LegacyUnknown         bool                   `json:"legacy_unknown"`
	Members               map[string]GroupLimits `json:"members,omitempty"`
	// Backends lists the space's per-backend usage. Usage() covers every
	// backend the space may use; a preview covers the selected backends.
	Backends []BackendQuotaView `json:"backends,omitempty"`
	// Editable is true when the caller may change these quotas.
	Editable bool `json:"editable"`
}

func personalLimits(ctx context.Context, db usageReader, actor string) (GroupLimits, error) {
	var v GroupLimits
	err := db.QueryRowContext(ctx, "SELECT tasks,up,down FROM personal_limits WHERE actor=?", actor).Scan(&v.Tasks, &v.UploadBytes, &v.DownloadBytes)
	if errors.Is(err, sql.ErrNoRows) {
		return GroupLimits{-1, -1, -1}, nil
	}
	return v, err
}
func (c *Controller) SetPersonalLimits(ctx context.Context, admin, actor string, v GroupLimits) error {
	if _, err := c.requireAdmin(admin); err != nil {
		return err
	}
	user, err := c.requireUser(actor)
	if err != nil {
		return err
	}
	if !validLimits(v) {
		return requestError(CodeInvalid, "invalid personal limits")
	}
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO personal_limits VALUES(?,?,?,?)", user.ID, v.Tasks, v.UploadBytes, v.DownloadBytes); err != nil {
		return err
	}
	if err = auditIdentity(tx, c.now().UnixNano(), admin, "", "limits.set", user.ID); err != nil {
		return err
	}
	return tx.Commit()
}
func available(limit, used, reserved int64) int64 {
	if limit < 0 {
		return -1
	}
	return max(0, limit-used-reserved)
}
func addUsed(a, b GroupLimits) GroupLimits {
	return GroupLimits{a.Tasks + b.Tasks, a.UploadBytes + b.UploadBytes, a.DownloadBytes + b.DownloadBytes}
}
func readUsage(ctx context.Context, db usageReader, at time.Time, actor, group string, limits GroupLimits, members bool) (UsageView, error) {
	v := UsageView{Period: at.UTC().Format("2006-01"), Limits: limits}
	if members {
		v.Members = make(map[string]GroupLimits)
		v.MemberNames = make(map[string]string)
	}
	displayName := "''"
	if members {
		displayName = "coalesce((SELECT name FROM users WHERE id=t.user_id AND name<>t.user_id),'')"
	}
	query := `SELECT t.user_id,` + displayName + `,b.started,coalesce(sum(a.up),0),coalesce(sum(a.down),0),
 b.cap_tasks,b.cap_up,b.cap_down,b.closed,(b.uncertain OR b.unmetered)
 FROM task_budget b JOIN tasks t ON t.id=b.task_id LEFT JOIN attempt_usage a ON a.task_id=t.id
 WHERE b.period=? AND t.group_id=?`
	args := []any{v.Period, group}
	if group == "" {
		query += " AND t.user_id=?"
		args = append(args, actor)
	}
	rows, err := db.QueryContext(ctx, query+" GROUP BY b.task_id", args...)
	if err != nil {
		return v, err
	}
	for rows.Next() {
		var owner, name string
		var used, cap GroupLimits
		var closed, pending bool
		if err = rows.Scan(&owner, &name, &used.Tasks, &used.UploadBytes, &used.DownloadBytes, &cap.Tasks, &cap.UploadBytes, &cap.DownloadBytes, &closed, &pending); err != nil {
			rows.Close()
			return v, err
		}
		v.Used = addUsed(v.Used, used)
		if !closed {
			v.Reserved = addUsed(v.Reserved, GroupLimits{max(0, cap.Tasks-used.Tasks), max(0, cap.UploadBytes-used.UploadBytes), max(0, cap.DownloadBytes-used.DownloadBytes)})
		}
		if pending {
			v.PendingReconciliation++
		}
		if members {
			v.MemberNames[owner] = name
			v.Members[owner] = addUsed(v.Members[owner], used)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return v, err
	}
	// Include sanitized archived usage from expired, deleted, or zero-retention tasks.
	archQuery := `SELECT a.user_id,`
	if members {
		archQuery += `coalesce((SELECT name FROM users WHERE id=a.user_id AND name<>a.user_id),''),`
	} else {
		archQuery += `'',`
	}
	// Rows with a backend_id are the per-backend split of the same tasks; the
	// space total lives in the backend_id='' row.
	archQuery += `a.tasks,a.up,a.down FROM usage_archive a WHERE a.period=? AND a.group_id=? AND a.backend_id=''`
	archArgs := []any{v.Period, group}
	if group == "" {
		archQuery += ` AND a.user_id=?`
		archArgs = append(archArgs, actor)
	}
	archRows, err := db.QueryContext(ctx, archQuery, archArgs...)
	if err != nil {
		return v, err
	}
	for archRows.Next() {
		var owner, name string
		var used GroupLimits
		if err = archRows.Scan(&owner, &name, &used.Tasks, &used.UploadBytes, &used.DownloadBytes); err != nil {
			archRows.Close()
			return v, err
		}
		v.Used = addUsed(v.Used, used)
		if members {
			if _, ok := v.MemberNames[owner]; !ok {
				v.MemberNames[owner] = name
			}
			v.Members[owner] = addUsed(v.Members[owner], used)
		}
	}
	err = archRows.Err()
	archRows.Close()
	if err != nil {
		return v, err
	}
	v.Remaining = GroupLimits{available(limits.Tasks, v.Used.Tasks, v.Reserved.Tasks), available(limits.UploadBytes, v.Used.UploadBytes, v.Reserved.UploadBytes), available(limits.DownloadBytes, v.Used.DownloadBytes, v.Reserved.DownloadBytes)}
	if group == "" {
		err = db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tasks t LEFT JOIN task_budget b ON t.id=b.task_id WHERE t.user_id=? AND t.group_id='' AND b.task_id IS NULL)`, actor).Scan(&v.LegacyUnknown)
	}
	return v, err
}
func (c *Controller) scopeActor(ctx context.Context, actor, group string, manage bool) (string, Group, error) {
	canonical, g, _, err := c.scopeActorWithRole(ctx, actor, group, manage)
	return canonical, g, err
}

func (c *Controller) scopeActorWithRole(ctx context.Context, actor, group string, manage bool) (string, Group, bool, error) {
	if group != "" {
		if validTelegramID(actor) {
			var err error
			actor, err = c.ResolveTelegram(ctx, actor)
			if err != nil {
				return "", Group{}, false, err
			}
		}
		g, isAdmin, err := c.requireGroupWithRole(ctx, actor, group, manage)
		return actor, g, isAdmin, err
	}
	u, err := c.requireAuthorized(actor)
	return u.ID, Group{}, u.Role == RoleAdmin, err
}

func (c *Controller) Usage(ctx context.Context, actor, group string) (UsageView, error) {
	actor, g, groupAdmin, err := c.scopeActorWithRole(ctx, actor, group, false)
	if err != nil {
		return UsageView{}, err
	}
	return c.usageFor(ctx, actor, group, g, groupAdmin)
}

func (c *Controller) usageFor(ctx context.Context, actor, group string, g Group, groupAdmin bool) (UsageView, error) {
	limits := g.Policy.Limits
	members := false
	var err error
	if group == "" {
		limits, err = personalLimits(ctx, c.store.reader(), actor)
	} else {
		members = groupAdmin
	}
	if err != nil {
		return UsageView{}, err
	}
	v, err := readUsage(ctx, c.store.reader(), c.now(), actor, group, limits, members)
	if err != nil {
		return v, err
	}
	v.Backends, v.Editable, err = c.usageBackends(ctx, actor, group, g)
	return v, err
}

// ScopedBackends lists the backends the actor may see in one space. Hidden
// backends are only listed for administrators, also inside a group.
func (c *Controller) ScopedBackends(ctx context.Context, actor, group string) ([]BackendView, error) {
	canonical, g, err := c.scopeActor(ctx, actor, group, false)
	if err != nil {
		return nil, err
	}
	return c.scopedBackendsFor(ctx, group, g, c.actorIsAdmin(ctx, canonical))
}

func (c *Controller) scopedBackendsFor(ctx context.Context, group string, g Group, admin bool) ([]BackendView, error) {
	if group == "" {
		views, err := c.backendViewsFor(ctx, nil)
		if err != nil {
			return nil, err
		}
		return visibleViews(views, admin), nil
	}
	if len(g.Policy.Backends) == 0 {
		return []BackendView{}, nil
	}
	views, err := c.backendViewsFor(ctx, g.Policy.Backends)
	if err != nil {
		return nil, err
	}
	return visibleViews(views, admin), nil
}
func checkBackends(g Group, ids []string) error {
	if g.ID != "" {
		for _, id := range ids {
			if !slices.Contains(g.Policy.Backends, id) {
				return requestError(CodeForbidden, "backend is outside group allocation")
			}
		}
	}
	return nil
}
func (c *Controller) nodeKeys(ctx context.Context, rec *taskRecord) (map[string]string, error) {
	var salt []byte
	if err := c.store.db.QueryRowContext(ctx, "SELECT node_key FROM control_secrets WHERE id=1").Scan(&salt); err != nil {
		return nil, err
	}
	keys := make(map[string]string, len(rec.Nodes))
	scope := rec.GroupID
	if scope == "" {
		scope = "personal:" + rec.Task.UserID
	} else {
		scope = "group:" + scope
	}
	for _, n := range rec.Nodes {
		h := hmac.New(sha256.New, salt)
		fmt.Fprintln(h, scope)
		conf := make(map[string]any, len(n.Config))
		for k, v := range n.Config {
			if k != "name" {
				conf[k] = v
			}
		}
		if err := json.NewEncoder(h).Encode(conf); err != nil {
			return nil, err
		}
		keys[n.InstanceID] = hex.EncodeToString(h.Sum(nil))
	}
	return keys, nil
}
