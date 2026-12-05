package control

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
)

// SetupStatus reports whether the instance needs initial administrator setup.
type SetupStatus struct {
	NeedsSetup       bool                    `json:"needs_setup"`
	RetentionDays    int                     `json:"retention_days,omitempty"`
	HasTargets       bool                    `json:"has_targets,omitempty"`
	TargetPresets    []TargetPreset          `json:"target_presets,omitempty"`
	ProbePresetPacks []model.ProbePresetPack `json:"probe_preset_packs,omitempty"`
}

// SetupRequest completes first-run browser onboarding in one atomic step.
type SetupRequest struct {
	Username       string            `json:"username"`
	Name           string            `json:"name,omitempty"`
	Password       string            `json:"password"`
	PresetIDs      []string          `json:"preset_ids,omitempty"`
	ProbePresetIDs []string          `json:"probe_preset_ids,omitempty"`
	Targets        []TargetSpec      `json:"targets,omitempty"`
	RetentionDays  *int              `json:"retention_days,omitempty"`
	SubStore       *SubStoreSettings `json:"substore,omitempty"`
	Telegram       *TelegramSettings `json:"telegram,omitempty"`
}

// NeedsSetup reports true only when the control database has zero admin users.
func (c *Controller) NeedsSetup(ctx context.Context) (bool, error) {
	var count int
	err := c.store.db.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE role=?", RoleAdmin).Scan(&count)
	return count == 0, err
}

// SetupStatusInfo returns the public setup state. When setup is already complete,
// no internal presets or configuration details are exposed.
func (c *Controller) SetupStatusInfo(ctx context.Context) (SetupStatus, error) {
	needs, err := c.NeedsSetup(ctx)
	if err != nil {
		return SetupStatus{}, err
	}
	if !needs {
		return SetupStatus{NeedsSetup: false}, nil
	}
	return SetupStatus{
		NeedsSetup:       true,
		RetentionDays:    c.RetentionDays(ctx),
		HasTargets:       c.hasAnyTargets(),
		TargetPresets:    TargetPresets(),
		ProbePresetPacks: c.ProbePresetPacks(),
	}, nil
}

// CompleteSetup creates the first browser administrator, applies optional
// initial settings (targets, retention, Sub-Store, Telegram), and issues an
// authenticated browser session so the user lands directly in the workspace.
func (c *Controller) CompleteSetup(ctx context.Context, req SetupRequest) (Account, Session, error) {
	username := strings.ToLower(strings.TrimSpace(req.Username))
	if username == "" || len(username) > 128 || strings.ContainsAny(username, "\x00\r\n\t") {
		return Account{}, Session{}, requestError(CodeInvalid, "invalid login name")
	}
	if err := validatePassword(req.Password); err != nil {
		return Account{}, Session{}, err
	}
	if req.RetentionDays != nil {
		if err := validateRetentionDays(*req.RetentionDays); err != nil {
			return Account{}, Session{}, err
		}
	}
	mergedTargets, err := mergePresetAndCustomTargets(req.PresetIDs, req.Targets)
	if err != nil {
		return Account{}, Session{}, err
	}
	if len(mergedTargets) > 0 {
		if _, err := toEngineTargets(mergedTargets); err != nil {
			return Account{}, Session{}, err
		}
	}
	if len(req.ProbePresetIDs) > 0 {
		if _, err := validateAndCollectProbePresets(req.ProbePresetIDs, false); err != nil {
			return Account{}, Session{}, err
		}
	}

	salt := randBytes(16)
	hash, err := passwordHash(ctx, req.Password, salt)
	if err != nil {
		return Account{}, Session{}, err
	}

	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Account{}, Session{}, err
	}
	defer tx.Rollback()

	var admins int
	if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE role=?", RoleAdmin).Scan(&admins); err != nil {
		return Account{}, Session{}, err
	}
	if admins > 0 {
		return Account{}, Session{}, requestError(CodeConflict, "instance is already initialized")
	}

	var exists bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM credentials WHERE username=?)", username).Scan(&exists); err != nil {
		return Account{}, Session{}, err
	}
	if exists {
		return Account{}, Session{}, requestError(CodeConflict, "login name already in use")
	}

	id := newID("account")
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = username
	}
	now := c.now().UnixNano()
	if _, err = tx.ExecContext(ctx, "INSERT INTO users(id,name,role,created_at) VALUES(?,?,?,?)", id, name, RoleAdmin, now); err != nil {
		return Account{}, Session{}, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO credentials(user_id,username,salt,hash) VALUES(?,?,?,?)", id, username, salt, hash); err != nil {
		return Account{}, Session{}, err
	}
	if err = auditIdentity(tx, now, id, "", "account.create", id); err != nil {
		return Account{}, Session{}, err
	}
	session, err := c.issueSession(tx, id, "password")
	if err != nil {
		return Account{}, Session{}, err
	}
	if err = tx.Commit(); err != nil {
		return Account{}, Session{}, err
	}

	// Apply optional initial configuration best-effort after admin creation.
	if req.RetentionDays != nil {
		_ = c.saveRetentionSetting(ctx, id, *req.RetentionDays)
	}
	if len(mergedTargets) > 0 {
		_, _ = c.SaveTargets(ctx, id, mergedTargets)
	}
	if len(req.ProbePresetIDs) > 0 {
		_, _, _ = c.ApplyProbePresetPacks(ctx, id, req.ProbePresetIDs, false)
	}
	if req.SubStore != nil && strings.TrimSpace(req.SubStore.BaseURL) != "" {
		_, _ = c.SaveSubStore(ctx, id, *req.SubStore)
	}
	if req.Telegram != nil && strings.TrimSpace(req.Telegram.Token) != "" {
		_, _ = c.SaveTelegram(ctx, id, *req.Telegram)
	}

	acc, err := c.Account(ctx, id)
	return acc, session, err
}

// UpdateProfile updates the caller's own display name.
func (c *Controller) UpdateProfile(ctx context.Context, actor, name string) (Account, error) {
	u, err := c.requireUser(actor)
	if err != nil {
		return Account{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 128 {
		return Account{}, requestError(CodeInvalid, "display name must be between 1 and 128 characters")
	}
	if _, err = c.store.db.ExecContext(ctx, "UPDATE users SET name=? WHERE id=?", name, u.ID); err != nil {
		return Account{}, err
	}
	return c.Account(ctx, u.ID)
}

// ChangePassword lets a password-authenticated user rotate their own password,
// revokes older sessions, and issues a fresh session for the current browser.
func (c *Controller) ChangePassword(ctx context.Context, actor, currentPassword, newPassword string) (Session, error) {
	u, err := c.requireUser(actor)
	if err != nil {
		return Session{}, err
	}
	if err := validatePassword(newPassword); err != nil {
		return Session{}, err
	}
	var salt, hash []byte
	var gen int64
	err = c.store.db.QueryRowContext(ctx, "SELECT salt,hash,generation FROM credentials WHERE user_id=?", u.ID).Scan(&salt, &hash, &gen)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, requestError(CodeForbidden, "this account does not have a local password")
	}
	if err != nil {
		return Session{}, err
	}
	check, err := passwordHash(ctx, currentPassword, salt)
	if err != nil {
		return Session{}, err
	}
	if subtle.ConstantTimeCompare(check, hash) != 1 {
		return Session{}, requestError(CodeUnauthorized, "current password is incorrect")
	}
	newSalt := randBytes(16)
	newHash, err := passwordHash(ctx, newPassword, newSalt)
	if err != nil {
		return Session{}, err
	}
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, "UPDATE credentials SET salt=?,hash=?,generation=generation+1 WHERE user_id=? AND generation=?", newSalt, newHash, u.ID, gen)
	if err != nil {
		return Session{}, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return Session{}, requestError(CodeConflict, "credentials changed concurrently; try again")
	}
	if err = clearIdentitySessions(tx, u.ID); err != nil {
		return Session{}, err
	}
	if err = auditIdentity(tx, c.now().UnixNano(), u.ID, "", "password.change", u.ID); err != nil {
		return Session{}, err
	}
	session, err := c.issueSession(tx, u.ID, "password")
	if err != nil {
		return Session{}, err
	}
	if err = tx.Commit(); err != nil {
		return Session{}, err
	}
	return session, nil
}

// SetUserRole promotes or demotes an account (admin only). Prevents removing the last admin.
func (c *Controller) SetUserRole(ctx context.Context, actor, targetID, role string) (Account, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return Account{}, err
	}
	if role != RoleAdmin && role != RoleUser {
		return Account{}, requestError(CodeInvalid, "unknown role %q", role)
	}
	target, err := c.store.loadUser(targetID)
	if err != nil {
		return Account{}, err
	}
	if target.Role == RoleAdmin && role == RoleUser {
		var admins int
		if err := c.store.db.QueryRowContext(ctx, "SELECT count(*) FROM users WHERE role=?", RoleAdmin).Scan(&admins); err != nil {
			return Account{}, err
		}
		if admins <= 1 {
			return Account{}, requestError(CodeConflict, "cannot demote the last instance administrator")
		}
	}
	if err := c.store.putUser(actor, target.ID, target.Name, role, c.now()); err != nil {
		return Account{}, err
	}
	return c.Account(ctx, target.ID)
}

// SeedConfiguredBackend registers a startup-configured backend without requiring
// an interactive administrator actor, allowing zero-config startup prior to Web setup.
func (c *Controller) SeedConfiguredBackend(ctx context.Context, in BackendInput) (Backend, error) {
	id := strings.TrimSpace(in.ID)
	if id == "" {
		return Backend{}, requestError(CodeInvalid, "backend id is required")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = id
	}
	kind := in.Kind
	if kind == "" {
		kind = model.BackendLocal
	}
	state := in.State
	if state == "" {
		state = model.BackendOnline
	}
	var speed SpeedLimits
	hidden := false
	if existing, err := c.store.loadBackend(id); err == nil {
		// Visibility is managed via Web; startup config never resets it.
		hidden = existing.Hidden
		// Preserve Web-managed targets if startup config has none.
		if len(in.Targets) == 0 && len(existing.Targets) > 0 {
			in.Targets = existing.Targets
		}
		// Speed durations are only managed via Web.
		speed = existing.SpeedLimits
	}
	now := c.now()
	backend := Backend{
		Backend: model.Backend{
			ID:       id,
			Name:     name,
			Kind:     kind,
			Address:  strings.TrimSpace(in.Address),
			State:    state,
			Kernel:   in.Kernel,
			Capacity: in.Capacity,
			LastSeen: now,
		},
		Targets:            in.Targets,
		BaseURL:            strings.TrimSpace(in.BaseURL),
		MaxConcurrentNodes: in.MaxConcurrentNodes,
		SpeedLimits:        speed,
		Hidden:             hidden,
	}
	if in.Hidden != nil {
		backend.Hidden = *in.Hidden
	}
	if backend.MaxConcurrentNodes <= 0 {
		backend.MaxConcurrentNodes = 1
	}
	if err := c.store.putBackend(backend, now, ""); err != nil {
		return Backend{}, err
	}
	c.retireExecutor(id)
	return backend, nil
}
