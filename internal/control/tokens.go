package control

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"
)

const (
	apiTokenPrefix      = "shn_pat_"
	maxActiveAPITokens  = 50
	maxAPITokenExpDays  = 3650
	apiTokenTouchWindow = time.Minute
)

// CreateAPITokenRequest creates a new personal API token for the caller.
type CreateAPITokenRequest struct {
	Name          string `json:"name"`
	ExpiresInDays int    `json:"expires_in_days,omitempty"`
}

// APITokenView is the public metadata of a stored personal API token. The
// secret plaintext is never persisted or returned here.
type APITokenView struct {
	ID         string     `json:"id"`
	UserID     string     `json:"user_id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"token_prefix"`
	CreatedBy  string     `json:"created_by"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  *time.Time `json:"expires_at,omitempty"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	Active     bool       `json:"active"`
	Expired    bool       `json:"expired,omitempty"`
}

// APITokenCreated is returned once when a personal API token is created.
type APITokenCreated struct {
	APITokenView
	Token string `json:"token"`
}

// CreateAPIToken generates a new personal API token for actor. The plaintext
// token is returned once and only its SHA-256 hash is persisted.
func (c *Controller) CreateAPIToken(ctx context.Context, actor string, req CreateAPITokenRequest) (APITokenCreated, error) {
	userID, _, err := c.resolvePreferenceActor(ctx, actor)
	if err != nil {
		return APITokenCreated{}, err
	}
	if _, err := c.requireUser(userID); err != nil {
		return APITokenCreated{}, err
	}
	name := clipText(req.Name, 64)
	if name == "" {
		return APITokenCreated{}, requestError(CodeInvalid, "token name is required")
	}
	if req.ExpiresInDays < 0 || req.ExpiresInDays > maxAPITokenExpDays {
		return APITokenCreated{}, requestError(CodeInvalid, "expires_in_days must be 0 (never) or between 1 and %d", maxAPITokenExpDays)
	}
	now := c.now()
	var activeCount int
	if err := c.store.reader().QueryRowContext(ctx, `SELECT count(*) FROM user_api_tokens
		WHERE user_id=? AND revoked_at=0 AND (expires_at=0 OR expires_at>?)`, userID, now.UnixNano()).Scan(&activeCount); err != nil {
		return APITokenCreated{}, err
	}
	if activeCount >= maxActiveAPITokens {
		return APITokenCreated{}, requestError(CodeConflict, "maximum number of active API tokens reached")
	}

	secret, err := randomSecret()
	if err != nil {
		return APITokenCreated{}, err
	}
	plaintext := apiTokenPrefix + secret
	prefix := plaintext
	if len(prefix) > 16 {
		prefix = prefix[:16]
	}
	var expiresAt *time.Time
	var expiresNano int64
	if req.ExpiresInDays > 0 {
		t := now.Add(time.Duration(req.ExpiresInDays) * 24 * time.Hour)
		expiresAt = &t
		expiresNano = t.UnixNano()
	}

	view := APITokenView{
		ID:        newID("tok"),
		UserID:    userID,
		Name:      name,
		Prefix:    prefix,
		CreatedBy: userID,
		CreatedAt: now,
		ExpiresAt: expiresAt,
		Active:    true,
	}

	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return APITokenCreated{}, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO user_api_tokens(id,user_id,name,token_hash,token_prefix,created_by,created_at,expires_at,last_used_at,revoked_at)
		VALUES(?,?,?,?,?,?,?,?,0,0)`,
		view.ID, view.UserID, view.Name, secretHash(plaintext), view.Prefix, view.CreatedBy, now.UnixNano(), expiresNano); err != nil {
		return APITokenCreated{}, err
	}
	if err = auditIdentity(tx, now.UnixNano(), userID, "", "api_token.create", view.ID); err != nil {
		return APITokenCreated{}, err
	}
	if err = tx.Commit(); err != nil {
		return APITokenCreated{}, err
	}
	return APITokenCreated{APITokenView: view, Token: plaintext}, nil
}

func (c *Controller) listUserAPITokens(ctx context.Context, userID string) ([]APITokenView, error) {
	rows, err := c.store.reader().QueryContext(ctx, `SELECT id,user_id,name,token_prefix,created_by,created_at,expires_at,last_used_at,revoked_at
		FROM user_api_tokens WHERE user_id=? ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	now := c.now()
	out := []APITokenView{}
	for rows.Next() {
		var (
			v                         APITokenView
			created, exp, used, revok int64
		)
		if err := rows.Scan(&v.ID, &v.UserID, &v.Name, &v.Prefix, &v.CreatedBy, &created, &exp, &used, &revok); err != nil {
			return nil, err
		}
		v.CreatedAt = time.Unix(0, created)
		if exp > 0 {
			t := time.Unix(0, exp)
			v.ExpiresAt = &t
			v.Expired = !now.Before(t)
		}
		if used > 0 {
			t := time.Unix(0, used)
			v.LastUsedAt = &t
		}
		if revok > 0 {
			t := time.Unix(0, revok)
			v.RevokedAt = &t
		}
		v.Active = revok == 0 && !v.Expired
		out = append(out, v)
	}
	return out, rows.Err()
}

// ListOwnAPITokens lists all personal API tokens belonging to actor.
func (c *Controller) ListOwnAPITokens(ctx context.Context, actor string) ([]APITokenView, error) {
	userID, _, err := c.resolvePreferenceActor(ctx, actor)
	if err != nil {
		return nil, err
	}
	if _, err := c.requireUser(userID); err != nil {
		return nil, err
	}
	return c.listUserAPITokens(ctx, userID)
}

// RevokeOwnAPIToken revokes a personal API token owned by actor.
func (c *Controller) RevokeOwnAPIToken(ctx context.Context, actor, tokenID string) error {
	userID, _, err := c.resolvePreferenceActor(ctx, actor)
	if err != nil {
		return err
	}
	if _, err := c.requireUser(userID); err != nil {
		return err
	}
	return c.revokeAPIToken(ctx, userID, userID, tokenID, "api_token.revoke")
}

// AdminListUserAPITokens lists personal API tokens of targetUserID (admin only).
func (c *Controller) AdminListUserAPITokens(ctx context.Context, actor, targetUserID string) ([]APITokenView, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return nil, err
	}
	targetUserID = strings.TrimSpace(targetUserID)
	if _, err := c.store.loadUser(targetUserID); err != nil {
		return nil, err
	}
	return c.listUserAPITokens(ctx, targetUserID)
}

// AdminRevokeUserAPIToken revokes targetUserID's API token (admin only).
func (c *Controller) AdminRevokeUserAPIToken(ctx context.Context, actor, targetUserID, tokenID string) error {
	adminUser, err := c.requireAdmin(actor)
	if err != nil {
		return err
	}
	targetUserID = strings.TrimSpace(targetUserID)
	if _, err := c.store.loadUser(targetUserID); err != nil {
		return err
	}
	return c.revokeAPIToken(ctx, adminUser.ID, targetUserID, tokenID, "api_token.admin_revoke")
}

func (c *Controller) revokeAPIToken(ctx context.Context, actorID, ownerID, tokenID, auditAction string) error {
	tokenID = strings.TrimSpace(tokenID)
	if tokenID == "" {
		return requestError(CodeInvalid, "token id is required")
	}
	now := c.now()
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var revoked int64
	err = tx.QueryRowContext(ctx, `SELECT revoked_at FROM user_api_tokens WHERE id=? AND user_id=?`, tokenID, ownerID).Scan(&revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound("API token")
	}
	if err != nil {
		return err
	}
	if revoked == 0 {
		if _, err = tx.ExecContext(ctx, `UPDATE user_api_tokens SET revoked_at=? WHERE id=? AND user_id=?`, now.UnixNano(), tokenID, ownerID); err != nil {
			return err
		}
		if err = auditIdentity(tx, now.UnixNano(), actorID, "", auditAction, tokenID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// AuthenticateAPIToken validates a personal API token from Authorization: Bearer.
// It returns (userID, true) for active, non-expired, non-revoked tokens whose
// owning user exists, throttling last_used_at updates to once per minute.
func (c *Controller) AuthenticateAPIToken(ctx context.Context, rawToken string) (string, bool) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return "", false
	}
	var (
		tokenID, userID     string
		exp, used, revoked  int64
	)
	err := c.store.reader().QueryRowContext(ctx, `SELECT t.id, t.user_id, t.expires_at, t.last_used_at, t.revoked_at
		FROM user_api_tokens t
		JOIN users u ON u.id = t.user_id
		WHERE t.token_hash = ?`, secretHash(rawToken)).Scan(&tokenID, &userID, &exp, &used, &revoked)
	if err != nil {
		return "", false
	}
	now := c.now()
	if revoked > 0 {
		return "", false
	}
	if exp > 0 && !now.Before(time.Unix(0, exp)) {
		return "", false
	}
	if used == 0 || now.UnixNano()-used >= int64(apiTokenTouchWindow) {
		_, _ = c.store.db.ExecContext(ctx, `UPDATE user_api_tokens SET last_used_at=? WHERE id=?`, now.UnixNano(), tokenID)
	}
	return userID, true
}

func extractBearerToken(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if len(auth) > 7 && strings.EqualFold(auth[:7], "bearer ") {
		return strings.TrimSpace(auth[7:])
	}
	return ""
}

func (s *Server) tokenRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/account/tokens", s.listOwnAPITokens)
	mux.HandleFunc("POST /v1/account/tokens", s.createOwnAPIToken)
	mux.HandleFunc("DELETE /v1/account/tokens/{id}", s.revokeOwnAPIToken)
	mux.HandleFunc("GET /v1/admin/users/{id}/tokens", s.adminListUserAPITokens)
	mux.HandleFunc("DELETE /v1/admin/users/{id}/tokens/{tokenID}", s.adminRevokeUserAPIToken)
}

func (s *Server) listOwnAPITokens(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, requestError(CodeUnauthorized, "authentication required"))
		return
	}
	tokens, err := s.ctrl.ListOwnAPITokens(r.Context(), actor)
	identityResponse(w, map[string]any{"tokens": tokens}, err)
}

func (s *Server) createOwnAPIToken(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, requestError(CodeUnauthorized, "authentication required"))
		return
	}
	var req CreateAPITokenRequest
	if !decode(w, r, &req) {
		return
	}
	created, err := s.ctrl.CreateAPIToken(r.Context(), actor, req)
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) revokeOwnAPIToken(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, requestError(CodeUnauthorized, "authentication required"))
		return
	}
	err := s.ctrl.RevokeOwnAPIToken(r.Context(), actor, r.PathValue("id"))
	identityResponse(w, map[string]bool{"revoked": err == nil}, err)
}

func (s *Server) adminListUserAPITokens(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, requestError(CodeUnauthorized, "authentication required"))
		return
	}
	tokens, err := s.ctrl.AdminListUserAPITokens(r.Context(), actor, r.PathValue("id"))
	identityResponse(w, map[string]any{"tokens": tokens}, err)
}

func (s *Server) adminRevokeUserAPIToken(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, requestError(CodeUnauthorized, "authentication required"))
		return
	}
	err := s.ctrl.AdminRevokeUserAPIToken(r.Context(), actor, r.PathValue("id"), r.PathValue("tokenID"))
	identityResponse(w, map[string]bool{"revoked": err == nil}, err)
}
