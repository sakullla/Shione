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

	"github.com/tideecho/tideecho/internal/model"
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
	// DirectImage controls whether completed group tests (both group-quota and
	// personal-quota tasks/invites) automatically post report images directly
	// in the group chat. Nil preserves legacy defaults (group-quota follows
	// global DisableAutoReport; personal-quota stays DM-only). When true (and
	// PrivateDetails is false), overrides global DisableAutoReport. When false,
	// suppresses automatic group report images.
	DirectImage *bool `json:"direct_image,omitempty"`
	// DefaultItems specifies the group space's default test item IDs.
	// Empty falls back to the group's default rule or built-in fast preset.
	DefaultItems []string `json:"default_items,omitempty"`
	// DefaultBackends pins one or more enabled group backends as the default
	// selection. Empty means users choose explicitly whenever >= 2 backends are online.
	DefaultBackends []string `json:"default_backends,omitempty"`
	// AllowPublicShare controls whether task initiators and instance admins may
	// create anonymous read-only masked share links for tasks in this group.
	AllowPublicShare bool `json:"allow_public_share"`
	// ReportPrefs optionally overrides instance-level report appearance defaults
	// for tasks, PNG exports, shares and Telegram images belonging to this group.
	// Nil inherits instance defaults without change.
	ReportPrefs *model.ReportPreferences `json:"report_prefs,omitempty"`
	// SchedulesEnabled controls whether scheduled inspections are permitted in
	// this group. Nil inherits the instance setting (enabled by default).
	SchedulesEnabled *bool `json:"schedules_enabled,omitempty"`
	// MaxSchedules optionally caps the number of scheduled inspections in this
	// group (0 inherits the instance default).
	MaxSchedules int `json:"max_schedules,omitempty"`
}

// DirectImageEnabled reports whether the policy explicitly enables direct
// in-group report image delivery (always false when PrivateDetails is enabled).
func (p GroupPolicy) DirectImageEnabled() bool {
	return !p.PrivateDetails && p.DirectImage != nil && *p.DirectImage
}

// DirectImageDisabled reports whether the policy explicitly disables direct
// in-group report image delivery.
func (p GroupPolicy) DirectImageDisabled() bool {
	return p.DirectImage != nil && !*p.DirectImage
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

// TelegramIDForActor returns the verified Telegram user ID for actor.
func (c *Controller) TelegramIDForActor(ctx context.Context, actor string) (string, error) {
	return c.telegramForActor(ctx, actor)
}

func (c *Controller) telegramForActor(ctx context.Context, actor string) (string, error) {
	var id string
	err := c.store.reader().QueryRowContext(ctx, "SELECT telegram_id FROM telegram_bindings WHERE user_id=?", actor).Scan(&id)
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
	if len(p.DefaultBackends) > 0 {
		p.DefaultBackends = slices.DeleteFunc(slices.Clone(p.DefaultBackends), func(id string) bool { return !slices.Contains(p.Backends, id) })
		if len(p.DefaultBackends) == 0 {
			p.DefaultBackends = nil
		}
	}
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
	if g.Policy.ReportPrefs != nil {
		clean := sanitizeStoredReportPrefs(*g.Policy.ReportPrefs)
		if clean.IsEmpty() {
			g.Policy.ReportPrefs = nil
		} else {
			g.Policy.ReportPrefs = &clean
		}
	}
	return g, nil
}

func (c *Controller) Group(ctx context.Context, id string) (Group, error) {
	return readGroup(c.store.reader().QueryRowContext(ctx, "SELECT allocation,policy FROM group_grants WHERE group_id=?", id))
}

// AllocateGroup is the instance-admin boundary. Per limit field, a policy value
// the group admin did not narrow follows the new allocation (so raising a
// grant takes effect), while a narrowed value is kept and capped by the new
// allocation. Backends removed from the grant are dropped from the policy;
// newly granted backends (absent from the previous grant) are enabled in the
// group by default, while previously granted backends the group admin turned
// off stay off.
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
		policy.Backends = slices.Clone(policy.Backends)
		for _, id := range in.Backends {
			if !slices.Contains(old.Backends, id) && !slices.Contains(policy.Backends, id) {
				policy.Backends = append(policy.Backends, id)
			}
		}
		policy.Backends = canonicalIDs(policy.Backends)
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
	g, _, err := c.requireGroupWithRole(ctx, actor, id, manage)
	return g, err
}

func (c *Controller) requireGroupWithRole(ctx context.Context, actor, id string, manage bool) (Group, bool, error) {
	g, err := c.Group(ctx, id)
	if err != nil {
		return Group{}, false, err
	}
	u, uErr := c.store.loadUser(actor)
	if uErr != nil && !IsCode(uErr, CodeNotFound) {
		return Group{}, false, uErr
	}
	isInstanceAdmin := uErr == nil && u.Role == RoleAdmin
	if manage && isInstanceAdmin {
		return g, true, nil
	}
	if !g.Enabled || (!manage && !g.Policy.Enabled) {
		return Group{}, false, requestError(CodeForbidden, "group is disabled")
	}
	tg, m, err := c.requireGroupMembership(ctx, actor, id)
	if err != nil {
		return Group{}, false, err
	}
	if manage && !m.Admin {
		return Group{}, false, requestError(CodeForbidden, "group administrator required")
	}
	if !manage && !m.Admin && g.Policy.ListedOnly && !slices.Contains(g.Policy.TelegramUsers, tg) {
		return Group{}, false, requestError(CodeForbidden, "group policy does not grant access")
	}
	return g, isInstanceAdmin || m.Admin, nil
}

// AllocatedBackend is one backend of the instance allocation as shown to a
// group administrator: its display name, state and whether the group policy
// enables it. A hidden backend carries neither name nor state for anyone but an
// instance administrator; a backend that no longer exists carries only its ID.
type AllocatedBackend struct {
	ID      string             `json:"id"`
	Name    string             `json:"name,omitempty"`
	State   model.BackendState `json:"state,omitempty"`
	Enabled bool               `json:"enabled"`
	Hidden  bool               `json:"hidden,omitempty"`
}

// GroupManageView is the read-only group space management view. The
// allocated_backends list lets a group administrator without personal testing
// rights name the allocated backends that are not enabled in the group.
type GroupManageView struct {
	Group
	AllocatedBackends []AllocatedBackend `json:"allocated_backends"`
	// DefaultDirectImage reports whether group-quota tests default to automatic
	// image delivery when policy.direct_image is unset (i.e. !global DisableAutoReport).
	DefaultDirectImage bool `json:"default_direct_image"`
}

// GroupManage returns the group for its administrators (group or instance)
// together with the allocated backends. Other actors are refused like
// RequireGroup(manage=true).
func (c *Controller) GroupManage(ctx context.Context, actor, id string) (GroupManageView, error) {
	g, err := c.RequireGroup(ctx, actor, id, true)
	if err != nil {
		return GroupManageView{}, err
	}
	admin := c.actorIsAdmin(ctx, actor)
	out := make([]AllocatedBackend, 0, len(g.Backends))
	for _, bid := range g.Backends {
		row := AllocatedBackend{ID: bid, Enabled: slices.Contains(g.Policy.Backends, bid)}
		b, err := c.store.loadBackend(bid)
		switch {
		case IsCode(err, CodeNotFound):
		case err != nil:
			return GroupManageView{}, err
		case b.Hidden && !admin:
			row.Hidden = true
		default:
			row.Name, row.State, row.Hidden = b.Name, b.State, b.Hidden
		}
		out = append(out, row)
	}
	var tg TelegramSettings
	if ok, tErr := c.loadSettingJSON(ctx, "telegram", &tg); tErr == nil && !ok {
		c.settingsMu.RLock()
		applier := c.applier
		c.settingsMu.RUnlock()
		if applier != nil {
			tg = applier.DefaultTelegram()
		}
	}
	return GroupManageView{
		Group:              g,
		AllocatedBackends:  out,
		DefaultDirectImage: !tg.DisableAutoReport,
	}, nil
}

func (c *Controller) ConfigureGroup(ctx context.Context, actor, id string, in GroupPolicy) (Group, error) {
	if _, err := c.RequireGroup(ctx, actor, id, true); err != nil {
		return Group{}, err
	}
	if !validLimits(in.Limits) || in.MaxConcurrency < 0 || in.MaxSchedules < 0 {
		return Group{}, requestError(CodeInvalid, "invalid group limits")
	}
	if in.ReportPrefs != nil {
		if err := in.ReportPrefs.Validate(); err != nil {
			return Group{}, requestError(CodeInvalid, "invalid group report preferences: %s", err.Error())
		}
		norm := in.ReportPrefs.Normalized()
		if norm.IsEmpty() {
			in.ReportPrefs = nil
		} else {
			in.ReportPrefs = &norm
		}
	}
	in.TelegramUsers = canonicalIDs(in.TelegramUsers)
	for _, user := range in.TelegramUsers {
		if !validTelegramID(user) {
			return Group{}, requestError(CodeInvalid, "invalid group member")
		}
	}
	in.Backends = canonicalIDs(in.Backends)
	defaultItems, err := c.validateDefaultItems(ctx, in.DefaultItems)
	if err != nil {
		return Group{}, err
	}
	in.DefaultItems = defaultItems
	in.DefaultBackends = cleanStringList(in.DefaultBackends)
	if len(in.DefaultBackends) > 0 {
		taskSettings, tsErr := loadTaskSettings(ctx, c.store.reader())
		if tsErr != nil {
			return Group{}, tsErr
		}
		if len(in.DefaultBackends) > taskSettings.MaxBackends {
			return Group{}, &RequestError{
				Code:    CodeInvalid,
				Message: "too many default backends for group policy",
				Details: TooManyBackends{MaxBackends: taskSettings.MaxBackends, Requested: len(in.DefaultBackends)},
			}
		}
		isAdmin := c.actorIsAdmin(ctx, actor)
		for _, bid := range in.DefaultBackends {
			if !slices.Contains(in.Backends, bid) {
				return Group{}, requestError(CodeInvalid, "default backend %q is not enabled in this group", bid)
			}
			b, bErr := c.store.loadBackend(bid)
			if bErr != nil {
				if IsCode(bErr, CodeNotFound) {
					return Group{}, requestError(CodeInvalid, "unknown backend %q", bid)
				}
				return Group{}, bErr
			}
			if b.Hidden && !isAdmin {
				return Group{}, requestError(CodeForbidden, "backend is not available")
			}
		}
	}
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
	// PrivateDetails is fail-closed and mutually exclusive with DirectImage.
	if in.PrivateDetails && in.DirectImage != nil && *in.DirectImage {
		f := false
		in.DirectImage = &f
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

const (
	DefaultAuditLimit = 200
	MaxAuditLimit     = 500
)

type AuditEntry struct {
	At        time.Time `json:"at"`
	Actor     string    `json:"actor"`
	ActorName string    `json:"actor_name,omitempty"`
	GroupID   string    `json:"group_id,omitempty"`
	Action    string    `json:"action"`
	Subject   string    `json:"subject"`
}

type AuditQuery struct {
	Q      string
	Action string
	Actor  string
	Limit  int
	Offset int
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func (c *Controller) Audit(ctx context.Context, actor, group string) ([]AuditEntry, error) {
	return c.AuditFiltered(ctx, actor, group, AuditQuery{})
}

func (c *Controller) AuditFiltered(ctx context.Context, actor, group string, query AuditQuery) ([]AuditEntry, error) {
	if group == "" {
		if _, err := c.requireAdmin(actor); err != nil {
			return nil, err
		}
	} else {
		if _, err := c.RequireGroup(ctx, actor, group, true); err != nil {
			return nil, err
		}
	}
	limit := query.Limit
	if limit <= 0 {
		limit = DefaultAuditLimit
	}
	if limit > MaxAuditLimit {
		limit = MaxAuditLimit
	}
	offset := query.Offset
	if offset < 0 {
		offset = 0
	}

	var (
		where []string
		args  []any
	)
	if group != "" {
		where = append(where, "group_id = ?")
		args = append(args, group)
	}
	if act := strings.TrimSpace(query.Action); act != "" {
		switch {
		case strings.HasSuffix(act, "."):
			where = append(where, `action LIKE ? ESCAPE '\'`)
			args = append(args, escapeLike(act)+"%")
		case !strings.Contains(act, "."):
			where = append(where, `(action = ? OR action LIKE ? ESCAPE '\')`)
			args = append(args, act, escapeLike(act)+".%")
		default:
			where = append(where, "action = ?")
			args = append(args, act)
		}
	}
	if af := strings.TrimSpace(query.Actor); af != "" {
		where = append(where, "(actor = ? OR lower(actor_name) = lower(?) OR lower(actor_username) = lower(?))")
		args = append(args, af, af, af)
	}
	if q := strings.TrimSpace(query.Q); q != "" {
		pat := "%" + escapeLike(strings.ToLower(q)) + "%"
		where = append(where, `(lower(actor) LIKE ? ESCAPE '\' OR lower(actor_name) LIKE ? ESCAPE '\' OR lower(actor_username) LIKE ? ESCAPE '\' OR lower(action) LIKE ? ESCAPE '\' OR lower(subject) LIKE ? ESCAPE '\' OR lower(group_id) LIKE ? ESCAPE '\')`)
		args = append(args, pat, pat, pat, pat, pat, pat)
	}

	sqlQuery := `SELECT at, actor, actor_name, group_id, action, subject FROM (
		SELECT a.id, a.at, a.actor,
			COALESCE(
				NULLIF(CASE WHEN tb.user_id IS NULL OR (u.name != '' AND u.name != a.actor) THEN u.name ELSE '' END, ''),
				NULLIF(c.username, ''),
				NULLIF(bu.name, ''),
				NULLIF(bc.username, ''),
				NULLIF(u.name, ''),
				a.actor
			) AS actor_name,
			COALESCE(c.username, bc.username, '') AS actor_username,
			a.group_id, a.action, a.subject
		FROM identity_audit a
		LEFT JOIN users u ON u.id = a.actor
		LEFT JOIN credentials c ON c.user_id = a.actor
		LEFT JOIN telegram_bindings tb ON tb.telegram_id = a.actor
		LEFT JOIN users bu ON bu.id = tb.user_id
		LEFT JOIN credentials bc ON bc.user_id = tb.user_id
	)`
	if len(where) > 0 {
		sqlQuery += " WHERE " + strings.Join(where, " AND ")
	}
	sqlQuery += " ORDER BY id DESC LIMIT ? OFFSET ?"
	args = append(args, limit, offset)

	rows, err := c.store.reader().QueryContext(ctx, sqlQuery, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []AuditEntry{}
	for rows.Next() {
		var e AuditEntry
		var at int64
		if err = rows.Scan(&at, &e.Actor, &e.ActorName, &e.GroupID, &e.Action, &e.Subject); err != nil {
			return nil, err
		}
		e.At = time.Unix(0, at)
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

func (c *Controller) Groups(ctx context.Context, actor string) ([]Group, error) {
	rows, err := c.store.reader().QueryContext(ctx, "SELECT group_id FROM group_grants ORDER BY group_id")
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
