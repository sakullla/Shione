package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Backend quotas live in backend_quota(scope, backend_id). scope is "*" for a
// backend's instance-wide total, "u:<user>" for a personal space and
// "g:<group>" for a group space. A missing row means unlimited; values follow
// GroupLimits (-1 unlimited, 0 none). Each task counts once on every backend it
// selects; bytes come from attempt_usage of that backend; reservations are the
// per-backend estimate frozen in task_budget.caps at confirmation.

// Quota limit kinds and resources reported in quota_exceeded details.
const (
	QuotaLimitScope        = "scope"
	QuotaLimitBackend      = "backend"
	QuotaLimitScopeBackend = "scope_backend"

	QuotaResourceTasks    = "tasks"
	QuotaResourceDownload = "download"
	QuotaResourceUpload   = "upload"

	quotaScopeTotal = "*"
)

// QuotaExceeded is the Details value of a quota_exceeded error.
type QuotaExceeded struct {
	LimitKind   string `json:"limit_kind"`
	BackendID   string `json:"backend_id,omitempty"`
	BackendName string `json:"backend_name,omitempty"`
	Resource    string `json:"resource"`
	Remaining   int64  `json:"remaining"`
}

// BackendQuotaView is one backend's usage within the viewed space. total_* is
// the backend's instance-wide quota and is only returned to administrators.
// Remaining is the effective remaining capacity after both limits apply.
type BackendQuotaView struct {
	ID             string       `json:"id"`
	Name           string       `json:"name"`
	ScopeLimits    GroupLimits  `json:"scope_limits"`
	ScopeUsed      GroupLimits  `json:"scope_used"`
	ScopeReserved  GroupLimits  `json:"scope_reserved"`
	ScopeRemaining GroupLimits  `json:"scope_remaining"`
	TotalLimits    *GroupLimits `json:"total_limits,omitempty"`
	TotalUsed      *GroupLimits `json:"total_used,omitempty"`
	TotalReserved  *GroupLimits `json:"total_reserved,omitempty"`
	TotalRemaining *GroupLimits `json:"total_remaining,omitempty"`
	Remaining      GroupLimits  `json:"remaining"`
}

// QuotaInput writes one quota. Without BackendID it replaces a space's
// overall quota ("u:<user>" or "g:<group>"); with BackendID it writes a
// backend total ("*") or a space-by-backend quota.
type QuotaInput struct {
	Scope     string      `json:"scope"`
	BackendID string      `json:"backend_id,omitempty"`
	Limits    GroupLimits `json:"limits"`
}

type backendLimitPair struct {
	Total GroupLimits `json:"total"`
	Scope GroupLimits `json:"scope"`
}

type backendUsage struct {
	Used     GroupLimits
	Reserved GroupLimits
}

var unlimitedQuota = GroupLimits{-1, -1, -1}

func quotaScopeKey(actor, group string) string {
	if group != "" {
		return "g:" + group
	}
	return "u:" + actor
}

func backendQuota(ctx context.Context, db usageReader, scope, backend string) (GroupLimits, error) {
	var v GroupLimits
	err := db.QueryRowContext(ctx, "SELECT tasks,up,down FROM backend_quota WHERE scope=? AND backend_id=?", scope, backend).Scan(&v.Tasks, &v.UploadBytes, &v.DownloadBytes)
	if errors.Is(err, sql.ErrNoRows) {
		return unlimitedQuota, nil
	}
	return v, err
}

func loadBackendLimits(ctx context.Context, db usageReader, scope string, ids []string) (map[string]backendLimitPair, error) {
	out := make(map[string]backendLimitPair, len(ids))
	for _, id := range ids {
		total, err := backendQuota(ctx, db, quotaScopeTotal, id)
		if err != nil {
			return nil, err
		}
		own, err := backendQuota(ctx, db, scope, id)
		if err != nil {
			return nil, err
		}
		out[id] = backendLimitPair{Total: total, Scope: own}
	}
	return out, nil
}

func finiteLimits(l GroupLimits) bool {
	return l.Tasks >= 0 || l.UploadBytes >= 0 || l.DownloadBytes >= 0
}

// readBackendUsage sums per-backend usage and reservations for the period.
// all ignores the space and counts every task (backend totals).
func readBackendUsage(ctx context.Context, db usageReader, at time.Time, actor, group string, all bool, ids []string) (map[string]backendUsage, error) {
	period := at.UTC().Format("2006-01")
	want := make(map[string]bool, len(ids))
	out := make(map[string]backendUsage, len(ids))
	for _, id := range ids {
		want[id] = true
		out[id] = backendUsage{}
	}
	if len(ids) == 0 {
		return out, nil
	}
	query := `SELECT j.key,b.started,b.closed,j.value,
 coalesce((SELECT sum(a.up) FROM attempt_usage a WHERE a.task_id=b.task_id AND a.backend=j.key),0),
 coalesce((SELECT sum(a.down) FROM attempt_usage a WHERE a.task_id=b.task_id AND a.backend=j.key),0)
 FROM task_budget b JOIN tasks t ON t.id=b.task_id JOIN json_each(CASE WHEN json_valid(b.caps) THEN b.caps ELSE '{}' END) j
 WHERE b.period=?`
	args := []any{period}
	archive := `SELECT backend_id,coalesce(sum(tasks),0),coalesce(sum(up),0),coalesce(sum(down),0) FROM usage_archive WHERE period=? AND backend_id<>''`
	archArgs := []any{period}
	if !all {
		query += " AND t.group_id=?"
		archive += " AND group_id=?"
		args = append(args, group)
		archArgs = append(archArgs, group)
		if group == "" {
			query += " AND t.user_id=?"
			archive += " AND user_id=?"
			args = append(args, actor)
			archArgs = append(archArgs, actor)
		}
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id, raw string
		var started, closed bool
		var up, down int64
		if err = rows.Scan(&id, &started, &closed, &raw, &up, &down); err != nil {
			rows.Close()
			return nil, err
		}
		if !want[id] {
			continue
		}
		used := GroupLimits{UploadBytes: up, DownloadBytes: down}
		if started {
			used.Tasks = 1
		}
		u := out[id]
		u.Used = addUsed(u.Used, used)
		if !closed {
			var budget backendBudget
			if json.Unmarshal([]byte(raw), &budget) == nil && budget.Estimate != nil {
				est := *budget.Estimate
				u.Reserved = addUsed(u.Reserved, GroupLimits{max(0, est.Tasks-used.Tasks), max(0, est.UploadBytes-used.UploadBytes), max(0, est.DownloadBytes-used.DownloadBytes)})
			}
		}
		out[id] = u
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	arch, err := db.QueryContext(ctx, archive+" GROUP BY backend_id", archArgs...)
	if err != nil {
		return nil, err
	}
	defer arch.Close()
	for arch.Next() {
		var id string
		var used GroupLimits
		if err = arch.Scan(&id, &used.Tasks, &used.UploadBytes, &used.DownloadBytes); err != nil {
			return nil, err
		}
		if want[id] {
			u := out[id]
			u.Used = addUsed(u.Used, used)
			out[id] = u
		}
	}
	return out, arch.Err()
}

func remainingOf(limits GroupLimits, u backendUsage) GroupLimits {
	return GroupLimits{available(limits.Tasks, u.Used.Tasks, u.Reserved.Tasks), available(limits.UploadBytes, u.Used.UploadBytes, u.Reserved.UploadBytes), available(limits.DownloadBytes, u.Used.DownloadBytes, u.Reserved.DownloadBytes)}
}

func tighter(a, b int64) int64 {
	if a < 0 {
		return b
	}
	if b < 0 {
		return a
	}
	return min(a, b)
}

func tighterLimits(a, b GroupLimits) GroupLimits {
	return GroupLimits{tighter(a.Tasks, b.Tasks), tighter(a.UploadBytes, b.UploadBytes), tighter(a.DownloadBytes, b.DownloadBytes)}
}

// exceededResource returns the first resource whose need exceeds remaining.
func exceededResource(need, remaining GroupLimits) (string, int64, bool) {
	switch {
	case remaining.Tasks >= 0 && need.Tasks > remaining.Tasks:
		return QuotaResourceTasks, remaining.Tasks, true
	case remaining.DownloadBytes >= 0 && need.DownloadBytes > remaining.DownloadBytes:
		return QuotaResourceDownload, remaining.DownloadBytes, true
	case remaining.UploadBytes >= 0 && need.UploadBytes > remaining.UploadBytes:
		return QuotaResourceUpload, remaining.UploadBytes, true
	}
	return "", 0, false
}

func quotaExceeded(message string, d QuotaExceeded) error {
	return &RequestError{Code: CodeQuotaExceeded, Message: message, Details: d}
}

// backendQuotaViews reports per-backend usage for one space. Totals are read
// whenever they constrain the effective remaining capacity, but are only
// exposed to administrators.
func backendQuotaViews(ctx context.Context, db usageReader, at time.Time, actor, group string, backends []BackendView, limits map[string]backendLimitPair, admin bool) ([]BackendQuotaView, error) {
	ids := make([]string, 0, len(backends))
	needTotal := admin
	for _, b := range backends {
		ids = append(ids, b.ID)
		if finiteLimits(limits[b.ID].Total) {
			needTotal = true
		}
	}
	scoped, err := readBackendUsage(ctx, db, at, actor, group, false, ids)
	if err != nil {
		return nil, err
	}
	var totals map[string]backendUsage
	if needTotal {
		if totals, err = readBackendUsage(ctx, db, at, "", "", true, ids); err != nil {
			return nil, err
		}
	}
	out := make([]BackendQuotaView, 0, len(backends))
	for _, b := range backends {
		l := limits[b.ID]
		s := scoped[b.ID]
		v := BackendQuotaView{ID: b.ID, Name: b.Name, ScopeLimits: l.Scope, ScopeUsed: s.Used, ScopeReserved: s.Reserved, ScopeRemaining: remainingOf(l.Scope, s)}
		v.Remaining = v.ScopeRemaining
		if totals != nil {
			t := totals[b.ID]
			left := remainingOf(l.Total, t)
			v.Remaining = tighterLimits(v.Remaining, left)
			if admin {
				total, used, reserved := l.Total, t.Used, t.Reserved
				v.TotalLimits, v.TotalUsed, v.TotalReserved, v.TotalRemaining = &total, &used, &reserved, &left
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// admitBackendQuotas runs inside the confirmation transaction after the space
// quota. The connection pool is serialized, so concurrent confirmations cannot
// both reserve the last capacity of a backend.
func admitBackendQuotas(ctx context.Context, tx *sql.Tx, at time.Time, actor, group string, d *draftSnapshot, names map[string]string) error {
	ids := d.Request.Backends
	current, err := loadBackendLimits(ctx, tx, quotaScopeKey(actor, group), ids)
	if err != nil {
		return err
	}
	needTotal, needScope := false, false
	for _, id := range ids {
		if current[id] != d.BackendLimits[id] {
			return requestError(CodeConflict, "budget policy changed; refresh preview")
		}
		needTotal = needTotal || finiteLimits(current[id].Total)
		needScope = needScope || finiteLimits(current[id].Scope)
	}
	if !needTotal && !needScope {
		return nil
	}
	var totals, scoped map[string]backendUsage
	if needTotal {
		if totals, err = readBackendUsage(ctx, tx, at, "", "", true, ids); err != nil {
			return err
		}
	}
	if needScope {
		if scoped, err = readBackendUsage(ctx, tx, at, actor, group, false, ids); err != nil {
			return err
		}
	}
	for _, id := range ids {
		cap := d.Caps[id]
		if cap.Estimate == nil {
			continue
		}
		need := *cap.Estimate
		l := current[id]
		if finiteLimits(l.Total) {
			if res, left, over := exceededResource(need, remainingOf(l.Total, totals[id])); over {
				return quotaExceeded("insufficient remaining backend quota", QuotaExceeded{LimitKind: QuotaLimitBackend, BackendID: id, BackendName: names[id], Resource: res, Remaining: left})
			}
		}
		if finiteLimits(l.Scope) {
			if res, left, over := exceededResource(need, remainingOf(l.Scope, scoped[id])); over {
				return quotaExceeded("insufficient remaining quota for this scope on the backend", QuotaExceeded{LimitKind: QuotaLimitScopeBackend, BackendID: id, BackendName: names[id], Resource: res, Remaining: left})
			}
		}
	}
	return nil
}

// UsageWithBackends adds per-backend details for the space to the usage view.
func (c *Controller) usageBackends(ctx context.Context, actor, group string, g Group) ([]BackendQuotaView, bool, error) {
	_, adminErr := c.requireAdmin(actor)
	admin := adminErr == nil
	var backends []BackendView
	var err error
	if group == "" {
		backends, err = c.backendViewsFor(ctx, nil)
	} else if len(g.Policy.Backends) > 0 {
		// Older rows may still name a backend deleted before deletion pruned
		// group grants; it has no quota to show, so skip it.
		var live []string
		if live, err = c.existingBackendIDs(g.Policy.Backends); err == nil && len(live) > 0 {
			backends, err = c.backendViewsFor(ctx, live)
		}
	}
	if err != nil {
		return nil, admin, err
	}
	backends = visibleViews(backends, admin)
	ids := make([]string, 0, len(backends))
	for _, b := range backends {
		ids = append(ids, b.ID)
	}
	limits, err := loadBackendLimits(ctx, c.store.reader(), quotaScopeKey(actor, group), ids)
	if err != nil {
		return nil, admin, err
	}
	views, err := backendQuotaViews(ctx, c.store.reader(), c.now(), actor, group, backends, limits, admin)
	return views, admin, err
}

// PersonalLimits returns a user's overall personal quota (admin only).
func (c *Controller) PersonalLimits(ctx context.Context, admin, actor string) (GroupLimits, error) {
	if _, err := c.requireAdmin(admin); err != nil {
		return GroupLimits{}, err
	}
	user, err := c.store.loadUser(strings.TrimSpace(actor))
	if err != nil {
		return GroupLimits{}, err
	}
	return personalLimits(ctx, c.store.db, user.ID)
}

// SetQuota writes a space quota, a backend total or a space-by-backend quota
// (admin only). A backend quota of all -1 removes the row.
func (c *Controller) SetQuota(ctx context.Context, admin string, in QuotaInput) (QuotaInput, error) {
	if _, err := c.requireAdmin(admin); err != nil {
		return QuotaInput{}, err
	}
	in.Scope = strings.TrimSpace(in.Scope)
	in.BackendID = strings.TrimSpace(in.BackendID)
	if !validLimits(in.Limits) {
		return QuotaInput{}, requestError(CodeInvalid, "quota values must be -1 (unlimited) or non-negative integers")
	}
	kind, subject, _ := strings.Cut(in.Scope, ":")
	group := ""
	switch {
	case in.Scope == quotaScopeTotal:
		if in.BackendID == "" {
			return QuotaInput{}, requestError(CodeInvalid, "backend_id is required for a backend total quota")
		}
	case kind == "u" && subject != "":
		user, err := c.store.loadUser(subject)
		if err != nil {
			if IsCode(err, CodeNotFound) {
				return QuotaInput{}, requestError(CodeInvalid, "unknown user")
			}
			return QuotaInput{}, err
		}
		in.Scope = "u:" + user.ID
		if in.BackendID == "" {
			if err = c.SetPersonalLimits(ctx, admin, user.ID, in.Limits); err != nil {
				return QuotaInput{}, err
			}
			return in, nil
		}
	case kind == "g" && validGroupID(subject):
		group = subject
		if _, err := c.Group(ctx, subject); err != nil {
			if IsCode(err, CodeNotFound) {
				return QuotaInput{}, requestError(CodeInvalid, "unknown group")
			}
			return QuotaInput{}, err
		}
	default:
		return QuotaInput{}, requestError(CodeInvalid, "scope must be *, u:<user> or g:<group>")
	}
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return QuotaInput{}, err
	}
	defer tx.Rollback()
	if in.BackendID == "" {
		// Group overall quota: the instance admin updates the allocation and the
		// group policy together so the policy never exceeds the allocation.
		g, err := readGroup(tx.QueryRowContext(ctx, "SELECT allocation,policy FROM group_grants WHERE group_id=?", group))
		if err != nil {
			return QuotaInput{}, err
		}
		// Per field, a policy value the group admin did not narrow (equal to
		// the old allocation) follows the new allocation, so raising a limit
		// takes effect; a stricter value chosen by the group admin is kept,
		// capped by the new allocation.
		old := g.GroupAllocation.Limits
		g.GroupAllocation.Limits = in.Limits
		g.Policy.Limits = GroupLimits{
			Tasks:         followAllocation(old.Tasks, g.Policy.Limits.Tasks, in.Limits.Tasks),
			UploadBytes:   followAllocation(old.UploadBytes, g.Policy.Limits.UploadBytes, in.Limits.UploadBytes),
			DownloadBytes: followAllocation(old.DownloadBytes, g.Policy.Limits.DownloadBytes, in.Limits.DownloadBytes),
		}
		g.Policy = constrained(g.Policy, g.GroupAllocation)
		a, err := json.Marshal(g.GroupAllocation)
		if err != nil {
			return QuotaInput{}, err
		}
		p, err := json.Marshal(g.Policy)
		if err != nil {
			return QuotaInput{}, err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE group_grants SET allocation=?,policy=? WHERE group_id=?", string(a), string(p), group); err != nil {
			return QuotaInput{}, err
		}
	} else {
		var exists bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM backends WHERE id=?)", in.BackendID).Scan(&exists); err != nil {
			return QuotaInput{}, err
		}
		if !exists {
			return QuotaInput{}, requestError(CodeInvalid, "unknown backend %q", in.BackendID)
		}
		if in.Limits == unlimitedQuota {
			_, err = tx.ExecContext(ctx, "DELETE FROM backend_quota WHERE scope=? AND backend_id=?", in.Scope, in.BackendID)
		} else {
			_, err = tx.ExecContext(ctx, "INSERT INTO backend_quota(scope,backend_id,tasks,up,down) VALUES(?,?,?,?,?) ON CONFLICT(scope,backend_id) DO UPDATE SET tasks=excluded.tasks,up=excluded.up,down=excluded.down",
				in.Scope, in.BackendID, in.Limits.Tasks, in.Limits.UploadBytes, in.Limits.DownloadBytes)
		}
		if err != nil {
			return QuotaInput{}, err
		}
	}
	subjectRef := in.Scope
	if in.BackendID != "" {
		subjectRef += "@" + in.BackendID
	}
	if err = auditIdentity(tx, c.now().UnixNano(), admin, group, "quota.set", subjectRef); err != nil {
		return QuotaInput{}, err
	}
	return in, tx.Commit()
}

// followAllocation returns the group policy value after the allocation changes
// from oldAllocation to newAllocation (-1 means unlimited). A value the group
// admin narrowed (stricter than the old allocation) is kept, capped by the new
// allocation; any other value follows the new allocation.
func followAllocation(oldAllocation, policy, newAllocation int64) int64 {
	narrowed := policy >= 0 && (oldAllocation < 0 || policy < oldAllocation)
	if !narrowed {
		return newAllocation
	}
	if newAllocation < 0 {
		return policy
	}
	return min(policy, newAllocation)
}

// existingBackendIDs returns the ids that still name a stored backend, in
// their original order.
func (c *Controller) existingBackendIDs(ids []string) ([]string, error) {
	list, err := c.store.listBackends()
	if err != nil {
		return nil, err
	}
	known := make(map[string]bool, len(list))
	for _, b := range list {
		known[b.ID] = true
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if known[id] {
			out = append(out, id)
		}
	}
	return out, nil
}

// pruneGroupBackendTx removes a deleted backend from every group allocation
// and policy so group views and submissions never reference it.
func pruneGroupBackendTx(ctx context.Context, tx *sql.Tx, id string) error {
	rows, err := tx.QueryContext(ctx, "SELECT group_id,allocation,policy FROM group_grants")
	if err != nil {
		return err
	}
	type grant struct{ id, allocation, policy string }
	var grants []grant
	for rows.Next() {
		var g grant
		if err = rows.Scan(&g.id, &g.allocation, &g.policy); err != nil {
			rows.Close()
			return err
		}
		grants = append(grants, g)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	drop := func(list []string) ([]string, bool) {
		out := make([]string, 0, len(list))
		for _, b := range list {
			if b != id {
				out = append(out, b)
			}
		}
		return out, len(out) != len(list)
	}
	for _, g := range grants {
		var a GroupAllocation
		var p GroupPolicy
		if err = json.Unmarshal([]byte(g.allocation), &a); err != nil {
			return err
		}
		if err = json.Unmarshal([]byte(g.policy), &p); err != nil {
			return err
		}
		var changedA, changedP, changedD bool
		a.Backends, changedA = drop(a.Backends)
		p.Backends, changedP = drop(p.Backends)
		p.DefaultBackends, changedD = drop(p.DefaultBackends)
		if len(p.DefaultBackends) == 0 {
			p.DefaultBackends = nil
		}
		if !changedA && !changedP && !changedD {
			continue
		}
		rawA, err := json.Marshal(a)
		if err != nil {
			return err
		}
		rawP, err := json.Marshal(p)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE group_grants SET allocation=?,policy=? WHERE group_id=?", string(rawA), string(rawP), g.id); err != nil {
			return err
		}
	}
	return nil
}

// moveBackendQuotas carries a merged identity's per-backend quotas to the
// surviving account; on overlap the stricter grant is kept.
func moveBackendQuotas(ctx context.Context, tx *sql.Tx, oldID, newID string) error {
	rows, err := tx.QueryContext(ctx, "SELECT backend_id,tasks,up,down FROM backend_quota WHERE scope=?", "u:"+oldID)
	if err != nil {
		return err
	}
	moved := map[string]GroupLimits{}
	for rows.Next() {
		var id string
		var v GroupLimits
		if err = rows.Scan(&id, &v.Tasks, &v.UploadBytes, &v.DownloadBytes); err != nil {
			rows.Close()
			return err
		}
		moved[id] = v
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for id, old := range moved {
		other, err := backendQuota(ctx, tx, "u:"+newID, id)
		if err != nil {
			return err
		}
		v := GroupLimits{limited(old.Tasks, other.Tasks), limited(old.UploadBytes, other.UploadBytes), limited(old.DownloadBytes, other.DownloadBytes)}
		if _, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO backend_quota(scope,backend_id,tasks,up,down) VALUES(?,?,?,?,?)", "u:"+newID, id, v.Tasks, v.UploadBytes, v.DownloadBytes); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM backend_quota WHERE scope=?", "u:"+oldID)
	return err
}

// taskEstimate sums the per-backend estimates frozen in task_budget.caps at
// confirmation. It is a read-only view of what the task reserved and never
// feeds quota accounting. Tasks without a budget (zero-retention, or confirmed
// before backend quotas existed) return nil.
func (c *Controller) taskEstimate(ctx context.Context, taskID string) (*GroupLimits, error) {
	var capsJSON string
	err := c.store.db.QueryRowContext(ctx, "SELECT caps FROM task_budget WHERE task_id=?", taskID).Scan(&capsJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	caps := map[string]backendBudget{}
	if strings.TrimSpace(capsJSON) == "" || json.Unmarshal([]byte(capsJSON), &caps) != nil {
		return nil, nil
	}
	var sum *GroupLimits
	for _, budget := range caps {
		if budget.Estimate == nil {
			continue
		}
		if sum == nil {
			sum = &GroupLimits{}
		}
		sum.Tasks += budget.Estimate.Tasks
		sum.UploadBytes += budget.Estimate.UploadBytes
		sum.DownloadBytes += budget.Estimate.DownloadBytes
	}
	return sum, nil
}
