package control

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

type AccountInput struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Name     string `json:"name,omitempty"`
	Grant    bool   `json:"grant,omitempty"`
}

type Account struct {
	User
	Username   string `json:"username,omitempty"`
	TelegramID string `json:"telegram_id,omitempty"`
}

type Session struct {
	ActorID string    `json:"actor_id"`
	Token   string    `json:"-"`
	CSRF    string    `json:"csrf_token"`
	Source  string    `json:"source"`
	Expires time.Time `json:"expires_at"`
}

// IdentityHistoryTransfer lets the task/ledger owner merge personal ownership
// in the very transaction that changes both identities. Group ownership stays put.
type IdentityHistoryTransfer func(context.Context, *sql.Tx, string, string) error

func (c *Controller) SetIdentityHistoryTransfer(f IdentityHistoryTransfer) {
	c.store.policyMu.Lock()
	defer c.store.policyMu.Unlock()
	c.store.transferHistory = f
}

func opaqueToken() string {
	return base64.RawURLEncoding.EncodeToString(randBytes(32))
}

func randBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

func tokenHash(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}

var passwordJobs = make(chan struct{}, 4)

func passwordHash(ctx context.Context, password string, salt []byte) ([]byte, error) {
	select {
	case passwordJobs <- struct{}{}:
		defer func() { <-passwordJobs }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return argon2.IDKey([]byte(password), salt, 3, 32*1024, 2, 32), nil
}

func validatePassword(password string) error {
	if len(password) < 8 || len(password) > 1024 {
		return requestError(CodeInvalid, "password must be between 8 and 1024 bytes")
	}
	return nil
}

func validTelegramID(id string) bool {
	n, err := strconv.ParseInt(id, 10, 64)
	return err == nil && n > 0 && strconv.FormatInt(n, 10) == id
}

func (c *Controller) Account(ctx context.Context, id string) (Account, error) {
	u, err := c.requireUser(id)
	if err != nil {
		return Account{}, err
	}
	a := Account{User: u}
	err = c.store.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT username FROM credentials WHERE user_id=?),''),
COALESCE((SELECT telegram_id FROM telegram_bindings WHERE user_id=?),'')`, u.ID, u.ID).Scan(&a.Username, &a.TelegramID)
	return a, err
}

// BootstrapAccount is a local provisioning operation. There is deliberately
// no HTTP endpoint for first-admin creation.
func (c *Controller) BootstrapAccount(ctx context.Context, username, password string) (Account, error) {
	return c.provisionAccount(ctx, "local", AccountInput{Username: username, Password: password}, true)
}

func (c *Controller) CreateAccount(ctx context.Context, actor string, in AccountInput) (Account, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return Account{}, err
	}
	return c.provisionAccount(ctx, actor, in, false)
}

func (c *Controller) provisionAccount(ctx context.Context, actor string, in AccountInput, bootstrap bool) (Account, error) {
	username := strings.ToLower(strings.TrimSpace(in.Username))
	if username == "" || len(username) > 128 || strings.ContainsAny(username, "\x00\r\n\t") {
		return Account{}, requestError(CodeInvalid, "invalid login name")
	}
	if err := validatePassword(in.Password); err != nil {
		return Account{}, err
	}
	salt := randBytes(16)
	hash, err := passwordHash(ctx, in.Password, salt)
	if err != nil {
		return Account{}, err
	}
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Account{}, err
	}
	defer tx.Rollback()
	role := RoleUser
	if bootstrap {
		var admins int
		if err = tx.QueryRow("SELECT count(*) FROM credentials c JOIN users u ON u.id=c.user_id WHERE u.role=?", RoleAdmin).Scan(&admins); err != nil {
			return Account{}, err
		}
		if admins > 0 {
			return Account{}, requestError(CodeConflict, "a browser administrator already exists")
		}
		role = RoleAdmin
	}
	var exists bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM credentials WHERE username=?)", username).Scan(&exists); err != nil {
		return Account{}, err
	}
	if exists {
		return Account{}, requestError(CodeConflict, "login name already in use")
	}
	id := newID("account")
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = username
	}
	now := c.now().UnixNano()
	if _, err = tx.Exec("INSERT INTO users(id,name,role,created_at) VALUES(?,?,?,?)", id, name, role, now); err != nil {
		return Account{}, err
	}
	if _, err = tx.Exec("INSERT INTO credentials(user_id,username,salt,hash) VALUES(?,?,?,?)", id, username, salt, hash); err != nil {
		return Account{}, err
	}
	if in.Grant {
		if _, err = tx.Exec("INSERT INTO grants VALUES(?,?,?)", id, actor, now); err != nil {
			return Account{}, err
		}
	}
	if err = auditIdentity(tx, now, actor, "", "account.create", id); err != nil {
		return Account{}, err
	}
	if err = tx.Commit(); err != nil {
		return Account{}, err
	}
	return c.Account(ctx, id)
}

func (c *Controller) ResetPassword(ctx context.Context, actor, id, password string) error {
	if _, err := c.requireAdmin(actor); err != nil {
		return err
	}
	if err := validatePassword(password); err != nil {
		return err
	}
	salt := randBytes(16)
	hash, err := passwordHash(ctx, password, salt)
	if err != nil {
		return err
	}
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := tx.Exec("UPDATE credentials SET salt=?,hash=?,generation=generation+1 WHERE user_id=?", salt, hash, id)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return notFound("browser account")
	}
	if err = clearIdentitySessions(tx, id); err != nil {
		return err
	}
	if err = auditIdentity(tx, c.now().UnixNano(), actor, "", "password.reset", id); err != nil {
		return err
	}
	return tx.Commit()
}

func clearIdentitySessions(tx *sql.Tx, id string) error {
	if _, err := tx.Exec("DELETE FROM web_sessions WHERE user_id=?", id); err != nil {
		return err
	}
	_, err := tx.Exec("DELETE FROM link_challenges WHERE user_id=?", id)
	return err
}

func (c *Controller) Login(ctx context.Context, username, password string) (Session, error) {
	denied := requestError(CodeUnauthorized, "invalid login name or password")
	if len(password) > 1024 || len(username) > 128 {
		return Session{}, denied
	}
	var id string
	var salt, hash []byte
	var gen int64
	err := c.store.db.QueryRowContext(ctx, "SELECT user_id,salt,hash,generation FROM credentials WHERE username=?", strings.TrimSpace(username)).Scan(&id, &salt, &hash, &gen)
	missing := errors.Is(err, sql.ErrNoRows)
	if err != nil && !missing {
		return Session{}, err
	}
	if missing {
		salt = make([]byte, 16)
		hash = make([]byte, 32)
	}
	check, err := passwordHash(ctx, password, salt)
	if err != nil {
		return Session{}, err
	}
	if subtle.ConstantTimeCompare(check, hash) != 1 || missing {
		return Session{}, denied
	}
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback()
	var matches bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM credentials WHERE user_id=? AND generation=?)", id, gen).Scan(&matches); err != nil {
		return Session{}, err
	}
	if !matches {
		return Session{}, denied
	}
	s, err := c.issueSession(tx, id, "password")
	if err != nil {
		return Session{}, err
	}
	return s, tx.Commit()
}

func (c *Controller) issueSession(tx *sql.Tx, id, source string) (Session, error) {
	now := c.now()
	session := Session{ActorID: id, Token: opaqueToken(), CSRF: opaqueToken(), Source: source, Expires: now.Add(24 * time.Hour)}
	if _, err := tx.Exec("DELETE FROM web_sessions WHERE expires<=?", now.Unix()); err != nil {
		return Session{}, err
	}
	_, err := tx.Exec("INSERT INTO web_sessions VALUES(?,?,?,?,?)", tokenHash(session.Token), id, session.CSRF, source, session.Expires.Unix())
	return session, err
}

func (c *Controller) Session(ctx context.Context, token string) (Session, error) {
	var s Session
	var expiry int64
	err := c.store.db.QueryRowContext(ctx, "SELECT user_id,csrf,source,expires FROM web_sessions WHERE token_hash=? AND expires>?", tokenHash(token), c.now().Unix()).Scan(&s.ActorID, &s.CSRF, &s.Source, &expiry)
	if errors.Is(err, sql.ErrNoRows) {
		return s, requestError(CodeUnauthorized, "session expired")
	}
	s.Expires = time.Unix(expiry, 0)
	return s, err
}

func (c *Controller) Logout(ctx context.Context, token string) error {
	_, err := c.store.db.ExecContext(ctx, "DELETE FROM web_sessions WHERE token_hash=?", tokenHash(token))
	return err
}

// ResolveTelegram accepts only a Telegram user ID that the caller has already
// authenticated. A Telegram-only user can join an authorized group without a
// personal testing grant.
func (c *Controller) ResolveTelegram(ctx context.Context, tgID string) (string, error) {
	if !validTelegramID(tgID) {
		return "", requestError(CodeInvalid, "invalid Telegram user")
	}
	var actor string
	err := c.store.db.QueryRowContext(ctx, "SELECT COALESCE((SELECT user_id FROM telegram_bindings WHERE telegram_id=?),?)", tgID, tgID).Scan(&actor)
	return actor, err
}

// TelegramSession is called only after server-side validation of Mini App initData.
func (c *Controller) TelegramSession(ctx context.Context, tgID string) (Session, error) {
	if !validTelegramID(tgID) {
		return Session{}, requestError(CodeInvalid, "invalid Telegram user")
	}
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback()
	var id string
	if err = tx.QueryRow("SELECT COALESCE((SELECT user_id FROM telegram_bindings WHERE telegram_id=?),?)", tgID, tgID).Scan(&id); err != nil {
		return Session{}, err
	}
	if _, err = tx.Exec("INSERT INTO users VALUES(?,?,?,?) ON CONFLICT(id) DO NOTHING", id, tgID, RoleUser, c.now().UnixNano()); err != nil {
		return Session{}, err
	}
	s, err := c.issueSession(tx, id, "telegram")
	if err != nil {
		return Session{}, err
	}
	return s, tx.Commit()
}

type LinkChallenge struct {
	Code       string    `json:"code,omitempty"`
	TelegramID string    `json:"telegram_id"`
	Proved     bool      `json:"proved"`
	Expires    time.Time `json:"expires_at"`
	Tasks      int       `json:"personal_tasks"`
	Rules      int       `json:"personal_rules"`
}

type queryRower interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func validateTelegramLinkAllowed(ctx context.Context, q queryRower, actor, tgID string) error {
	var actorBound bool
	if err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM telegram_bindings WHERE user_id=?)", actor).Scan(&actorBound); err != nil {
		return err
	}
	if actorBound {
		return requestError(CodeConflict, "account already bound to Telegram")
	}
	var tgBound bool
	if err := q.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM telegram_bindings WHERE telegram_id=?)", tgID).Scan(&tgBound); err != nil {
		return err
	}
	if tgBound {
		return requestError(CodeConflict, "telegram identity already bound to another account")
	}
	var actorRole string
	if err := q.QueryRowContext(ctx, "SELECT role FROM users WHERE id=?", actor).Scan(&actorRole); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return requestError(CodeForbidden, "independent account required")
		}
		return err
	}
	var oldRole string
	if err := q.QueryRowContext(ctx, "SELECT COALESCE((SELECT role FROM users WHERE id=?), '')", tgID).Scan(&oldRole); err != nil {
		return err
	}
	if actorRole != RoleAdmin && oldRole == RoleAdmin {
		return requestError(CodeConflict, "account roles conflict")
	}
	return nil
}

func (c *Controller) BeginTelegramLink(ctx context.Context, actor, tgID string) (LinkChallenge, error) {
	if !validTelegramID(tgID) {
		return LinkChallenge{}, requestError(CodeInvalid, "invalid Telegram user")
	}
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return LinkChallenge{}, err
	}
	defer tx.Rollback()
	var hasCredentials bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM credentials WHERE user_id=?)", actor).Scan(&hasCredentials); err != nil {
		return LinkChallenge{}, err
	}
	if !hasCredentials {
		return LinkChallenge{}, requestError(CodeForbidden, "independent account required")
	}
	if err = validateTelegramLinkAllowed(ctx, tx, actor, tgID); err != nil {
		return LinkChallenge{}, err
	}
	ch := LinkChallenge{Code: opaqueToken(), TelegramID: tgID, Expires: c.now().Add(10 * time.Minute)}
	r, err := tx.ExecContext(ctx, `INSERT INTO link_challenges(code_hash,user_id,telegram_id,expires)
SELECT ?,user_id,?,? FROM credentials WHERE user_id=?
ON CONFLICT(user_id) DO UPDATE SET code_hash=excluded.code_hash,telegram_id=excluded.telegram_id,expires=excluded.expires,proved=0`, tokenHash(ch.Code), tgID, ch.Expires.Unix(), actor)
	if err != nil {
		return LinkChallenge{}, err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return LinkChallenge{}, requestError(CodeForbidden, "independent account required")
	}
	if err = tx.Commit(); err != nil {
		return LinkChallenge{}, err
	}
	return ch, nil
}

// TelegramLinkTarget identifies the requesting browser login for the private-chat
// confirmation button without exposing anyone's task details or credentials.
func (c *Controller) TelegramLinkTarget(ctx context.Context, tgID, code string) (string, error) {
	var userID, name string
	err := c.store.db.QueryRowContext(ctx, `SELECT l.user_id, c.username FROM credentials c JOIN link_challenges l ON l.user_id=c.user_id
WHERE l.telegram_id=? AND l.code_hash=? AND l.proved=0 AND l.expires>?`, tgID, tokenHash(code), c.now().Unix()).Scan(&userID, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", requestError(CodeForbidden, "binding challenge expired or belongs to another user")
	}
	if err != nil {
		return "", err
	}
	if err = validateTelegramLinkAllowed(ctx, c.store.db, userID, tgID); err != nil {
		return "", err
	}
	return name, nil
}

func (c *Controller) ConfirmTelegramLink(ctx context.Context, tgID, code string) error {
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	nowUnix := c.now().Unix()
	var userID string
	err = tx.QueryRowContext(ctx, `SELECT user_id FROM link_challenges WHERE telegram_id=? AND code_hash=? AND expires>? AND proved=0`, tgID, tokenHash(code), nowUnix).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		return requestError(CodeForbidden, "binding challenge expired or belongs to another user")
	}
	if err != nil {
		return err
	}
	if err = validateTelegramLinkAllowed(ctx, tx, userID, tgID); err != nil {
		return err
	}
	r, err := tx.ExecContext(ctx, "UPDATE link_challenges SET proved=1 WHERE telegram_id=? AND code_hash=? AND expires>? AND proved=0", tgID, tokenHash(code), nowUnix)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return requestError(CodeForbidden, "binding challenge expired or belongs to another user")
	}
	return tx.Commit()
}

func (c *Controller) TelegramLinkStatus(ctx context.Context, actor string) (LinkChallenge, error) {
	var ch LinkChallenge
	var expiry int64
	err := c.store.db.QueryRowContext(ctx, `SELECT telegram_id,proved,expires,
CASE WHEN proved THEN (SELECT count(*) FROM tasks WHERE user_id=telegram_id) ELSE 0 END,
CASE WHEN proved THEN (SELECT count(*) FROM rules WHERE owner_id=telegram_id) ELSE 0 END
FROM link_challenges WHERE user_id=? AND expires>?`, actor, c.now().Unix()).Scan(&ch.TelegramID, &ch.Proved, &expiry, &ch.Tasks, &ch.Rules)
	if errors.Is(err, sql.ErrNoRows) {
		return ch, notFound("binding challenge")
	}
	ch.Expires = time.Unix(expiry, 0)
	return ch, err
}

func (c *Controller) FinishTelegramLink(ctx context.Context, actor, code string) error {
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var tgID string
	err = tx.QueryRowContext(ctx, `SELECT c.telegram_id FROM link_challenges c JOIN users u ON u.id=c.user_id
WHERE c.code_hash=? AND c.user_id=? AND c.proved=1 AND c.expires>?`, tokenHash(code), actor, c.now().Unix()).Scan(&tgID)
	if errors.Is(err, sql.ErrNoRows) {
		return requestError(CodeForbidden, "binding requires both confirmations")
	}
	if err != nil {
		return err
	}
	if err = validateTelegramLinkAllowed(ctx, tx, actor, tgID); err != nil {
		return err
	}
	// Ownership of preexisting personal history is explicitly transferred.
	// The numeric legacy identity remains for old API tokens and future unlink.
	if _, err = tx.Exec("UPDATE tasks SET user_id=? WHERE user_id=?", actor, tgID); err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE rules SET owner_id=? WHERE owner_id=?", actor, tgID); err != nil {
		return err
	}
	c.store.policyMu.RLock()
	transfer := c.store.transferHistory
	c.store.policyMu.RUnlock()
	if transfer != nil {
		if err = transfer(ctx, tx, tgID, actor); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("INSERT OR IGNORE INTO grants SELECT ?,granted_by,created_at FROM grants WHERE user_id=?", actor, tgID); err != nil {
		return err
	}
	// Move grants, rather than retaining a dormant copy on the numeric
	// identity. Unbinding must not resurrect permissions previously revoked.
	if _, err = tx.Exec("DELETE FROM grants WHERE user_id=?", tgID); err != nil {
		return err
	}
	if _, err = tx.Exec("DELETE FROM link_challenges WHERE telegram_id=?", tgID); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO telegram_bindings VALUES(?,?)", tgID, actor); err != nil {
		return err
	}
	if err = clearIdentitySessions(tx, tgID); err != nil {
		return err
	}
	if err = clearIdentitySessions(tx, actor); err != nil {
		return err
	}
	if err = auditIdentity(tx, c.now().UnixNano(), actor, "", "telegram.bind", tgID); err != nil {
		return err
	}
	return tx.Commit()
}

func (c *Controller) UnlinkTelegram(ctx context.Context, actor string) error {
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A proof collected while this Telegram identity was owned by a different
	// account must not become a fresh binding merely because its owner unlinks.
	if _, err = tx.Exec("DELETE FROM link_challenges WHERE telegram_id=(SELECT telegram_id FROM telegram_bindings WHERE user_id=?)", actor); err != nil {
		return err
	}
	r, err := tx.Exec("DELETE FROM telegram_bindings WHERE user_id=? AND EXISTS(SELECT 1 FROM credentials WHERE user_id=?)", actor, actor)
	if err != nil {
		return err
	}
	if n, _ := r.RowsAffected(); n != 1 {
		return requestError(CodeConflict, "no removable binding")
	}
	if err = clearIdentitySessions(tx, actor); err != nil {
		return err
	}
	if err = auditIdentity(tx, c.now().UnixNano(), actor, "", "telegram.unlink", ""); err != nil {
		return err
	}
	return tx.Commit()
}

// SeedConfiguredUser applies deployment defaults only when creating a user.
// Existing accounts, including users whose grant was revoked, retain runtime policy.
func (c *Controller) SeedConfiguredUser(ctx context.Context, in UserInput, grant bool) error {
	id := strings.TrimSpace(in.ID)
	if id == "" {
		return requestError(CodeInvalid, "missing configured user id")
	}
	if in.Name == "" {
		in.Name = id
	}
	if in.Role == "" {
		in.Role = RoleUser
	}
	if in.Role != RoleAdmin && in.Role != RoleUser {
		return requestError(CodeInvalid, "invalid configured role")
	}
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := c.now().UnixNano()
	r, err := tx.Exec("INSERT INTO users(id,name,role,created_at) VALUES(?,?,?,?) ON CONFLICT(id) DO NOTHING", id, in.Name, in.Role, now)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 && grant {
		if _, err = tx.Exec("INSERT INTO grants VALUES(?,?,?)", id, "config", now); err != nil {
			return err
		}
	}
	return tx.Commit()
}
