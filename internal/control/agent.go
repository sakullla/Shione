package control

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tideecho/tideecho/internal/buildinfo"
	"github.com/tideecho/tideecho/internal/model"
)

// Enrollment codes carry a recognizable prefix so they can be found and
// redacted in free text; the random part is 32 bytes of base64url.
const agentCodePrefix = "shn_"

// AgentEnrollmentInput asks for a one-time enrollment code. TTLHours accepts
// 1, 24 or 168; zero selects 24.
type AgentEnrollmentInput struct {
	Name     string `json:"name"`
	TTLHours int    `json:"ttl_hours"`
}

// AgentEnrollment is an issued enrollment code without its secret value.
type AgentEnrollment struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// AgentEnrollmentIssued is returned once, when the code is created. Code is
// never stored or shown again.
type AgentEnrollmentIssued struct {
	AgentEnrollment
	Code string `json:"code"`
	// Version is the control build, used to pin the agent image or release.
	Version string `json:"version"`
	// Commands are the join commands for the lightweight agent (image and
	// installer). The control address is taken from the request when known.
	Commands AgentCommands `json:"commands"`
}

// AgentEnrollRequest is what an agent reports when it redeems a code.
type AgentEnrollRequest struct {
	Hostname string `json:"hostname"`
	Version  string `json:"version"`
	Platform string `json:"platform"`
	// Build is the agent build variant (workerhttp.AgentBuildHeader); the
	// HTTP handler takes it from the request header.
	Build string `json:"build,omitempty"`
}

// AgentEnrollResult carries the long-lived credential. It is returned once and
// only its hash is stored.
type AgentEnrollResult struct {
	BackendID  string `json:"backend_id"`
	Credential string `json:"credential"`
}

func randomSecret() (string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf[:]), nil
}

func secretHash(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}

// clipText bounds agent-reported free text before it is stored or shown.
func clipText(s string, max int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s))
	for len(s) > max {
		_, size := utf8.DecodeLastRuneInString(s)
		s = s[:len(s)-size]
	}
	return s
}

// CreateAgentEnrollment issues a one-time enrollment code (administrator only).
func (c *Controller) CreateAgentEnrollment(ctx context.Context, actor string, in AgentEnrollmentInput) (AgentEnrollmentIssued, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return AgentEnrollmentIssued{}, err
	}
	ttl := in.TTLHours
	if ttl == 0 {
		ttl = 24
	}
	if ttl != 1 && ttl != 24 && ttl != 168 {
		return AgentEnrollmentIssued{}, requestError(CodeInvalid, "ttl_hours must be 1, 24 or 168")
	}
	name := clipText(in.Name, 64)
	secret, err := randomSecret()
	if err != nil {
		return AgentEnrollmentIssued{}, err
	}
	code := agentCodePrefix + secret
	now := c.now()
	issued := AgentEnrollmentIssued{
		AgentEnrollment: AgentEnrollment{
			ID: newID("enr"), Name: name, CreatedBy: actor,
			CreatedAt: now, ExpiresAt: now.Add(time.Duration(ttl) * time.Hour),
		},
		Code:    code,
		Version: buildinfo.Version,
	}
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return AgentEnrollmentIssued{}, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO agent_enrollments(id,code_hash,name,created_by,created_at,expires_at) VALUES(?,?,?,?,?,?)`,
		issued.ID, secretHash(code), name, actor, now.UnixNano(), issued.ExpiresAt.UnixNano()); err != nil {
		return AgentEnrollmentIssued{}, err
	}
	if err = auditIdentity(tx, now.UnixNano(), actor, "", "agent.enrollment.create", issued.ID); err != nil {
		return AgentEnrollmentIssued{}, err
	}
	if err = tx.Commit(); err != nil {
		return AgentEnrollmentIssued{}, err
	}
	return issued, nil
}

// AgentEnrollments lists enrollment codes that can still be redeemed
// (administrator only). Codes themselves are never listed.
func (c *Controller) AgentEnrollments(ctx context.Context, actor string) ([]AgentEnrollment, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return nil, err
	}
	rows, err := c.store.db.QueryContext(ctx, `SELECT id,name,created_by,created_at,expires_at FROM agent_enrollments
		WHERE used_at=0 AND revoked_at=0 AND expires_at>? ORDER BY created_at DESC`, c.now().UnixNano())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentEnrollment{}
	for rows.Next() {
		var e AgentEnrollment
		var created, expires int64
		if err := rows.Scan(&e.ID, &e.Name, &e.CreatedBy, &created, &expires); err != nil {
			return nil, err
		}
		e.CreatedAt, e.ExpiresAt = time.Unix(0, created), time.Unix(0, expires)
		out = append(out, e)
	}
	return out, rows.Err()
}

// RevokeAgentEnrollment withdraws an unused enrollment code (administrator only).
func (c *Controller) RevokeAgentEnrollment(ctx context.Context, actor, id string) error {
	if _, err := c.requireAdmin(actor); err != nil {
		return err
	}
	now := c.now()
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var used, revoked int64
	err = tx.QueryRowContext(ctx, "SELECT used_at,revoked_at FROM agent_enrollments WHERE id=?", id).Scan(&used, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound("enrollment " + id)
	}
	if err != nil {
		return err
	}
	if used != 0 {
		return requestError(CodeConflict, "enrollment code has already been used")
	}
	if revoked == 0 {
		if _, err = tx.ExecContext(ctx, "UPDATE agent_enrollments SET revoked_at=? WHERE id=?", now.UnixNano(), id); err != nil {
			return err
		}
		if err = auditIdentity(tx, now.UnixNano(), actor, "", "agent.enrollment.revoke", id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// EnrollAgent redeems a one-time code. In one transaction it marks the code
// used, creates the agent backend (offline until it connects) and stores the
// hash of a new credential. Refusals are distinguishable so the operator knows
// whether to generate a new code.
func (c *Controller) EnrollAgent(ctx context.Context, code string, in AgentEnrollRequest) (AgentEnrollResult, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return AgentEnrollResult{}, requestError(CodeEnrollmentUnknown, "enrollment code is not recognized")
	}
	credential, err := randomSecret()
	if err != nil {
		return AgentEnrollResult{}, err
	}
	// Shared detection targets saved by the administrator are the agent's
	// starting point; an empty list is flagged as targets_missing.
	targets, _, _ := c.LoadStoredTargets(ctx)
	c.configMu.Lock()
	defer c.configMu.Unlock()
	now := c.now()
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return AgentEnrollResult{}, err
	}
	defer tx.Rollback()
	var (
		id, name, createdBy    string
		expires, used, revoked int64
	)
	err = tx.QueryRowContext(ctx, "SELECT id,name,created_by,expires_at,used_at,revoked_at FROM agent_enrollments WHERE code_hash=?", secretHash(code)).
		Scan(&id, &name, &createdBy, &expires, &used, &revoked)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return AgentEnrollResult{}, requestError(CodeEnrollmentUnknown, "enrollment code is not recognized")
	case err != nil:
		return AgentEnrollResult{}, err
	case revoked != 0:
		return AgentEnrollResult{}, requestError(CodeEnrollmentRevoked, "enrollment code has been revoked")
	case used != 0:
		return AgentEnrollResult{}, requestError(CodeEnrollmentUsed, "enrollment code has already been used")
	case expires <= now.UnixNano():
		return AgentEnrollResult{}, requestError(CodeEnrollmentExpired, "enrollment code has expired")
	}
	backendID := ""
	for i := 0; i < 8 && backendID == ""; i++ {
		var buf [4]byte
		if _, err = rand.Read(buf[:]); err != nil {
			return AgentEnrollResult{}, err
		}
		candidate := "agent-" + hex.EncodeToString(buf[:])
		var exists bool
		if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM backends WHERE id=?)", candidate).Scan(&exists); err != nil {
			return AgentEnrollResult{}, err
		}
		if !exists {
			backendID = candidate
		}
	}
	if backendID == "" {
		return AgentEnrollResult{}, errors.New("control: cannot allocate agent backend id")
	}
	hostname := clipText(in.Hostname, 64)
	displayName := firstNonEmpty(name, hostname, backendID)
	backend := Backend{
		Backend: model.Backend{
			ID: backendID, Name: displayName, Kind: model.BackendAgent,
			State: model.BackendOffline, Registered: now,
		},
		Targets:            targets,
		MaxConcurrentNodes: 1,
		Version:            clipText(in.Version, 64),
		Platform:           clipText(in.Platform, 64),
		Hostname:           hostname,
		AgentBuild:         clipText(in.Build, 16),
	}
	data, err := json.Marshal(backend)
	if err != nil {
		return AgentEnrollResult{}, err
	}
	res, err := tx.ExecContext(ctx, "UPDATE agent_enrollments SET used_at=?,used_by_backend=? WHERE id=? AND used_at=0 AND revoked_at=0", now.UnixNano(), backendID, id)
	if err != nil {
		return AgentEnrollResult{}, err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return AgentEnrollResult{}, requestError(CodeEnrollmentUsed, "enrollment code has already been used")
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO backends(id,data,updated_at) VALUES(?,?,?)", backendID, string(data), now.UnixNano()); err != nil {
		return AgentEnrollResult{}, err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO agent_credentials(backend_id,secret_hash,created_at) VALUES(?,?,?)", backendID, secretHash(credential), now.UnixNano()); err != nil {
		return AgentEnrollResult{}, err
	}
	if err = auditIdentity(tx, now.UnixNano(), createdBy, "", "agent.enroll", backendID); err != nil {
		return AgentEnrollResult{}, err
	}
	if err = tx.Commit(); err != nil {
		return AgentEnrollResult{}, err
	}
	c.store.bumpCatalogVersion()
	return AgentEnrollResult{BackendID: backendID, Credential: credential}, nil
}

// authenticateAgent verifies a connecting agent's credential in constant time.
// Unknown backends, deleted backends and wrong credentials are reported alike.
func (c *Controller) authenticateAgent(ctx context.Context, backendID, credential string) (Backend, error) {
	revoked := requestError(CodeCredentialRevoked, "agent credential is not valid; enroll this backend again")
	backendID, credential = strings.TrimSpace(backendID), strings.TrimSpace(credential)
	if backendID == "" || credential == "" {
		return Backend{}, revoked
	}
	var stored []byte
	err := c.store.db.QueryRowContext(ctx, "SELECT secret_hash FROM agent_credentials WHERE backend_id=?", backendID).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) {
		// Spend the same comparison so a missing row is not distinguishable by timing.
		subtle.ConstantTimeCompare(secretHash(credential), make([]byte, sha256.Size))
		return Backend{}, revoked
	}
	if err != nil {
		return Backend{}, err
	}
	if subtle.ConstantTimeCompare(secretHash(credential), stored) != 1 {
		return Backend{}, revoked
	}
	backend, err := c.store.loadBackend(backendID)
	if IsCode(err, CodeNotFound) || err == nil && backend.Kind != model.BackendAgent {
		return Backend{}, revoked
	}
	return backend, err
}

// updateAgentBackendLocked applies the administrator-editable fields of an
// agent backend. Kind, address, state and the agent-reported fields stay as
// they are; new targets are pushed to a connected agent. configMu is held.
func (c *Controller) updateAgentBackendLocked(ctx context.Context, actor string, existing Backend, name string, in BackendInput) (Backend, error) {
	if problems := validateBackendTargets(in.Targets); len(problems) > 0 {
		return Backend{}, &RequestError{Code: CodeInvalid, Message: "invalid backend targets", Details: problems}
	}
	existing.Name = name
	existing.Targets = in.Targets
	if in.MaxConcurrentNodes > 0 {
		existing.MaxConcurrentNodes = in.MaxConcurrentNodes
	}
	if existing.MaxConcurrentNodes <= 0 {
		existing.MaxConcurrentNodes = 1
	}
	if err := c.store.putBackend(existing, c.now(), actor); err != nil {
		return Backend{}, err
	}
	go func(id string) {
		pushCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = c.pushAgentConfig(pushCtx, id)
	}(existing.ID)
	return existing, nil
}

// updateBackend rewrites one stored backend in a single transaction. It never
// recreates a backend deleted concurrently.
func (c *Controller) updateBackend(ctx context.Context, id string, change func(*Backend)) error {
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw string
	err = tx.QueryRowContext(ctx, "SELECT data FROM backends WHERE id=?", id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return notFound("backend " + id)
	}
	if err != nil {
		return err
	}
	var backend Backend
	if err = json.Unmarshal([]byte(raw), &backend); err != nil {
		return err
	}
	change(&backend)
	data, err := json.Marshal(backend)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE backends SET data=?,updated_at=? WHERE id=?", string(data), c.now().UnixNano(), id); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	c.store.bumpCatalogVersion()
	c.invalidateCapabilities(id)
	return nil
}

// resetAgentStates marks every agent backend offline at startup.
func (c *Controller) resetAgentStates() error {
	backends, err := c.store.listBackends()
	if err != nil {
		return err
	}
	for _, b := range backends {
		if b.Kind != model.BackendAgent || b.State == model.BackendOffline {
			continue
		}
		if err := c.updateBackend(context.Background(), b.ID, func(b *Backend) { b.State = model.BackendOffline }); err != nil && !IsCode(err, CodeNotFound) {
			return err
		}
	}
	return nil
}

// setAgentConnected records session s opening or closing. It is an internal
// state change, not an administrator heartbeat. configMu orders it against
// DeleteBackend and against other sessions of the same backend:
//   - online is written only while s is the current session and the backend
//     and its credential still exist; otherwise s is closed and false is
//     returned (a delete that raced the connect ends the tunnel here);
//   - offline is skipped when a newer session is already attached, so a late
//     close of an old tunnel cannot hide a live reconnect.
func (c *Controller) setAgentConnected(id string, s *agentSession, connected bool, version string) bool {
	c.configMu.Lock()
	defer c.configMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	current := c.agents.get(id)
	if !connected && current != nil {
		return false
	}
	if connected {
		if current != s {
			return false // replaced; the newer session reports itself
		}
		var enrolled bool
		err := c.store.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM agent_credentials WHERE backend_id=?)", id).Scan(&enrolled)
		if err != nil || !enrolled {
			s.close()
			return false
		}
	}
	now := c.now()
	err := c.updateBackend(ctx, id, func(b *Backend) {
		b.LastSeen = now
		b.Failure = nil
		if connected {
			b.State = model.BackendOnline
			if version != "" {
				b.Version = version
			}
			if s != nil {
				b.AgentBuild = s.build
			}
			return
		}
		b.State = model.BackendOffline
		b.Failure = &model.Failure{Code: CodeBackendOffline, Owner: model.OwnerBackend, BackendID: id, Message: "agent disconnected"}
	})
	if connected && err != nil {
		s.close()
		return false
	}
	return err == nil
}
