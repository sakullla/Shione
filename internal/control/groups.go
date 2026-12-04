package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

// -1 is unlimited, 0 grants no capacity. Each limit applies per UTC calendar month.
type GroupLimits struct {
	Tasks         int64 `json:"tasks"`
	UploadBytes   int64 `json:"upload_bytes"`
	DownloadBytes int64 `json:"download_bytes"`
}

type GroupAllocation struct {
	ID             string      `json:"id"`
	Name           string      `json:"name"`
	Enabled        bool        `json:"enabled"`
	Backends       []string    `json:"backends"`
	Limits         GroupLimits `json:"limits"`
	MaxConcurrency int         `json:"max_concurrency,omitempty"`
}

type GroupPolicy struct {
	Enabled        bool        `json:"enabled"`
	Backends       []string    `json:"backends"`
	Limits         GroupLimits `json:"limits"`
	MaxConcurrency int         `json:"max_concurrency,omitempty"`
	// ListedOnly distinguishes an empty allowlist from unrestricted membership.
	ListedOnly    bool     `json:"listed_only"`
	TelegramUsers []string `json:"telegram_users,omitempty"`
	// When enabled, only the initiating member and authorized administrators may read details.
	PrivateDetails bool `json:"private_details"`
}

type Group struct {
	GroupAllocation
	Policy GroupPolicy `json:"policy"`
}

// Verifier is supplied by the Bot integration and returns fresh platform truth.
// Network failure and unknown membership both fail closed.
type GroupMembership struct {
	Member bool
	Admin  bool
}
type GroupMemberVerifier func(ctx context.Context, groupID, telegramID string) (GroupMembership, error)

func (c *Controller) SetGroupMemberVerifier(f GroupMemberVerifier) {
	c.store.policyMu.Lock()
	defer c.store.policyMu.Unlock()
	c.store.memberVerifier = f
}

func validGroupID(id string) bool {
	n, err := strconv.ParseInt(id, 10, 64)
	return err == nil && n < 0 && strconv.FormatInt(n, 10) == id
}

func (c *Controller) telegramForActor(ctx context.Context, actor string) (string, error) {
	var id string
	err := c.store.db.QueryRowContext(ctx, "SELECT telegram_id FROM telegram_bindings WHERE user_id=?", actor).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if validTelegramID(actor) {
		// A raw legacy API identity must not inherit a bound account's group access.
		resolved, err := c.ResolveTelegram(ctx, actor)
		if err != nil {
			return "", err
		}
		if resolved == actor {
			return actor, nil
		}
	}
	return "", requestError(CodeForbidden, "a verified Telegram membership is required")
}

func canonicalIDs(ids []string) []string {
	out := slices.Clone(ids)
	slices.Sort(out)
	return slices.Compact(out)
}

func validLimits(l GroupLimits) bool {
	return l.Tasks >= -1 && l.UploadBytes >= -1 && l.DownloadBytes >= -1
}
func limited(max, value int64) int64 {
	if max < 0 {
		return value
	}
	if value < 0 || value > max {
		return max
	}
	return value
}

func effectiveGroupMaxConcurrency(g Group) int {
	limit := g.MaxConcurrency
	if g.Policy.MaxConcurrency > 0 && (limit <= 0 || g.Policy.MaxConcurrency < limit) {
		limit = g.Policy.MaxConcurrency
	}
	return limit
}

func constrained(p GroupPolicy, a GroupAllocation) GroupPolicy {
	p.Backends = slices.DeleteFunc(slices.Clone(p.Backends), func(id string) bool { return !slices.Contains(a.Backends, id) })
	p.Limits = GroupLimits{Tasks: limited(a.Limits.Tasks, p.Limits.Tasks), UploadBytes: limited(a.Limits.UploadBytes, p.Limits.UploadBytes), DownloadBytes: limited(a.Limits.DownloadBytes, p.Limits.DownloadBytes)}
	if a.MaxConcurrency > 0 && (p.MaxConcurrency <= 0 || p.MaxConcurrency > a.MaxConcurrency) {
		p.MaxConcurrency = a.MaxConcurrency
	}
	return p
}

func readGroup(row *sql.Row) (Group, error) {
	var g Group
	var allocation, policy string
	err := row.Scan(&allocation, &policy)
	if errors.Is(err, sql.ErrNoRows) {
		return g, notFound("group")
	}
	if err != nil {
		return g, err
	}
	if err = json.Unmarshal([]byte(allocation), &g.GroupAllocation); err != nil {
		return g, err
	}
	if err = json.Unmarshal([]byte(policy), &g.Policy); err != nil {
		return g, err
	}
	return g, nil
}

func (c *Controller) Group(ctx context.Context, id string) (Group, error) {
	return readGroup(c.store.db.QueryRowContext(ctx, "SELECT allocation,policy FROM group_grants WHERE group_id=?", id))
}

// AllocateGroup is the instance-admin boundary. Per limit field, a policy value
// the group admin did not narrow follows the new allocation (so raising a
// grant takes effect), while a narrowed value is kept and capped by the new
// allocation. Backends removed from the grant are dropped from the policy;
// newly granted backends stay opt-in for the group admin.
func (c *Controller) AllocateGroup(ctx context.Context, actor string, in GroupAllocation) (Group, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return Group{}, err
	}
	if !validGroupID(in.ID) || strings.TrimSpace(in.Name) == "" || !validLimits(in.Limits) || in.MaxConcurrency < 0 {
		return Group{}, requestError(CodeInvalid, "invalid group allocation")
	}
	in.Backends = canonicalIDs(in.Backends)
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Group{}, err
	}
	defer tx.Rollback()
	for _, id := range in.Backends {
		var exists bool
		if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM backends WHERE id=?)", id).Scan(&exists); err != nil {
			return Group{}, err
		}
		if !exists {
			return Group{}, requestError(CodeInvalid, "unknown allocated backend")
		}
	}
	old, err := readGroup(tx.QueryRow("SELECT allocation,policy FROM group_grants WHERE group_id=?", in.ID))
	policy := GroupPolicy{Enabled: true, Backends: in.Backends, Limits: in.Limits, MaxConcurrency: in.MaxConcurrency}
	if err == nil {
		policy = old.Policy
		policy.Limits = GroupLimits{
			Tasks:         followAllocation(old.Limits.Tasks, old.Policy.Limits.Tasks, in.Limits.Tasks),
			UploadBytes:   followAllocation(old.Limits.UploadBytes, old.Policy.Limits.UploadBytes, in.Limits.UploadBytes),
			DownloadBytes: followAllocation(old.Limits.DownloadBytes, old.Policy.Limits.DownloadBytes, in.Limits.DownloadBytes),
		}
		if old.Policy.MaxConcurrency == old.MaxConcurrency {
			policy.MaxConcurrency = in.MaxConcurrency
		}
		policy = constrained(policy, in)
	} else if !IsCode(err, CodeNotFound) {
		return Group{}, err
	}
	a, err := json.Marshal(in)
	if err != nil {
		return Group{}, err
	}
	p, err := json.Marshal(policy)
	if err != nil {
		return Group{}, err
	}
	if _, err = tx.Exec("INSERT INTO group_grants VALUES(?,?,?) ON CONFLICT(group_id) DO UPDATE SET allocation=excluded.allocation,policy=excluded.policy", in.ID, string(a), string(p)); err != nil {
		return Group{}, err
	}
	if err = auditIdentity(tx, c.now().UnixNano(), actor, in.ID, "group.allocate", in.ID); err != nil {
		return Group{}, err
	}
	return Group{GroupAllocation: in, Policy: policy}, tx.Commit()
}

// ErrMembershipUnavailable marks a temporary verification failure.
var ErrMembershipUnavailable = errors.New("group membership cannot currently be verified")

func (c *Controller) requireGroupMembership(ctx context.Context, actor, group string) (string, GroupMembership, error) {
	tgID, err := c.telegramForActor(ctx, actor)
	if err != nil {
		return "", GroupMembership{}, err
	}
	c.store.policyMu.RLock()
	verify := c.store.memberVerifier
	c.store.policyMu.RUnlock()
	if verify == nil {
		return "", GroupMembership{}, &RequestError{Code: CodeForbidden, Err: ErrMembershipUnavailable}
	}
	m, err := verify(ctx, group, tgID)
	if err != nil {
		return "", GroupMembership{}, &RequestError{Code: CodeForbidden, Err: ErrMembershipUnavailable}
	}
	if !m.Member {
		return "", GroupMembership{}, requestError(CodeForbidden, "current group membership required")
	}
	return tgID, m, nil
}

func (c *Controller) RequireGroup(ctx context.Context, actor, id string, manage bool) (Group, error) {
	g, err := c.Group(ctx, id)
	if err != nil {
		return Group{}, err
	}
	if manage {
		u, err := c.store.loadUser(actor)
		if err != nil && !IsCode(err, CodeNotFound) {
			return Group{}, err
		}
		if u.Role == RoleAdmin {
			return g, nil
		}
	}
	if !g.Enabled || (!manage && !g.Policy.Enabled) {
		return Group{}, requestError(CodeForbidden, "group is disabled")
	}
	tg, m, err := c.requireGroupMembership(ctx, actor, id)
	if err != nil {
		return Group{}, err
	}
	if manage && !m.Admin {
		return Group{}, requestError(CodeForbidden, "group administrator required")
	}
	if !manage && !m.Admin && g.Policy.ListedOnly && !slices.Contains(g.Policy.TelegramUsers, tg) {
		return Group{}, requestError(CodeForbidden, "group policy does not grant access")
	}
	return g, nil
}

func (c *Controller) ConfigureGroup(ctx context.Context, actor, id string, in GroupPolicy) (Group, error) {
	if _, err := c.RequireGroup(ctx, actor, id, true); err != nil {
		return Group{}, err
	}
	if !validLimits(in.Limits) || in.MaxConcurrency < 0 {
		return Group{}, requestError(CodeInvalid, "invalid group limits")
	}
	in.TelegramUsers = canonicalIDs(in.TelegramUsers)
	for _, user := range in.TelegramUsers {
		if !validTelegramID(user) {
			return Group{}, requestError(CodeInvalid, "invalid group member")
		}
	}
	in.Backends = canonicalIDs(in.Backends)
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Group{}, err
	}
	defer tx.Rollback()
	g, err := readGroup(tx.QueryRow("SELECT allocation,policy FROM group_grants WHERE group_id=?", id))
	if err != nil {
		return Group{}, err
	}
	if !g.Enabled {
		return Group{}, requestError(CodeForbidden, "instance group grant is disabled")
	}
	// An omitted or zero max_concurrency inherits the instance allocation ceiling
	// so existing callers that omit the field stay backward-compatible.
	if in.MaxConcurrency == 0 && g.MaxConcurrency > 0 {
		in.MaxConcurrency = g.MaxConcurrency
	}
	allowed := constrained(in, g.GroupAllocation)
	if in.Limits != allowed.Limits || !slices.Equal(allowed.Backends, in.Backends) || in.MaxConcurrency != allowed.MaxConcurrency {
		return Group{}, requestError(CodeForbidden, "group policy exceeds instance allocation")
	}
	p, err := json.Marshal(in)
	if err != nil {
		return Group{}, err
	}
	if _, err = tx.Exec("UPDATE group_grants SET policy=? WHERE group_id=?", string(p), id); err != nil {
		return Group{}, err
	}
	if err = auditIdentity(tx, c.now().UnixNano(), actor, id, "group.configure", id); err != nil {
		return Group{}, err
	}
	g.Policy = in
	return g, tx.Commit()
}

type AuditEntry struct {
	At      time.Time `json:"at"`
	Actor   string    `json:"actor"`
	GroupID string    `json:"group_id,omitempty"`
	Action  string    `json:"action"`
	Subject string    `json:"subject"`
}

func (c *Controller) Audit(ctx context.Context, actor, group string) ([]AuditEntry, error) {
	q := "SELECT at,actor,group_id,action,subject FROM identity_audit"
	var args []any
	if group == "" {
		if _, err := c.requireAdmin(actor); err != nil {
			return nil, err
		}
	} else {
		if _, err := c.RequireGroup(ctx, actor, group, true); err != nil {
			return nil, err
		}
		q += " WHERE group_id=?"
		args = append(args, group)
	}
	rows, err := c.store.db.QueryContext(ctx, q+" ORDER BY id DESC LIMIT 200", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		var at int64
		if err = rows.Scan(&at, &e.Actor, &e.GroupID, &e.Action, &e.Subject); err != nil {
			return nil, err
		}
		e.At = time.Unix(0, at)
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

func (c *Controller) Groups(ctx context.Context, actor string) ([]Group, error) {
	rows, err := c.store.db.QueryContext(ctx, "SELECT group_id FROM group_grants ORDER BY group_id")
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	admin, err := c.store.loadUser(actor)
	if err != nil && !IsCode(err, CodeNotFound) {
		return nil, err
	}
	out := []Group{}
	for _, id := range ids {
		g, err := c.RequireGroup(ctx, actor, id, admin.Role == RoleAdmin)
		if IsCode(err, CodeForbidden) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if admin.Role != RoleAdmin {
			g.Policy.TelegramUsers = nil
		}
		out = append(out, g)
	}
	return out, nil
}
