package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

func TestBrowserAccountsAndSessionBoundaries(t *testing.T) {
	ctx := context.Background()
	ctrl := newTestEnv(t, false).ctrl
	admin, err := ctrl.BootstrapAccount(ctx, "Owner", "my-admin-password")
	if err != nil || admin.Role != RoleAdmin {
		t.Fatalf("bootstrap %+v %v", admin, err)
	}
	if _, err = ctrl.BootstrapAccount(ctx, "Another", "next-admin-password"); !IsCode(err, CodeConflict) {
		t.Fatalf("second bootstrap: %v", err)
	}
	user, err := ctrl.CreateAccount(ctx, admin.ID, AccountInput{Username: "Alice", Password: "first-passphrase", Grant: true})
	if err != nil || !user.Authorized {
		t.Fatalf("account %+v %v", user, err)
	}
	if _, err = ctrl.CreateAccount(ctx, user.ID, AccountInput{Username: "Eve", Password: "another-passphrase"}); !IsCode(err, CodeForbidden) {
		t.Fatalf("unauthorized create: %v", err)
	}
	if _, err = ctrl.Login(ctx, "alice", "wrong"); !IsCode(err, CodeUnauthorized) {
		t.Fatalf("wrong pass: %v", err)
	}

	api := NewServer(ctrl, HeaderAuthenticator()).Handler()
	call := func(method, path, body string, ck *http.Cookie, csrf, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://tide.example"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		r.Header.Set(CSRFHeader, csrf)
		if ck != nil {
			r.AddCookie(ck)
			r.Header.Set(UserHeader, admin.ID)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w
	}
	if w := call("POST", "/v1/auth/login", `{"username":"alice","password":"first-passphrase"}`, nil, "", "https://other.example"); w.Code != 400 {
		t.Fatalf("cross origin login %d", w.Code)
	}
	w := call("POST", "/v1/auth/login", `{"username":"ALICE","password":"first-passphrase"}`, nil, "", "")
	if w.Code != 200 {
		t.Fatalf("login %d %s", w.Code, w.Body)
	}
	var session Session
	if err = json.Unmarshal(w.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("cookie flags: %+v", cookies)
	}
	if session.CSRF == "" || strings.Contains(w.Body.String(), cookies[0].Value) {
		t.Fatal("session response must provide CSRF but hide bearer token")
	}
	if w = call("GET", "/v1/auth/me", "", cookies[0], "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), user.ID) {
		t.Fatalf("me %d %s", w.Code, w.Body)
	}
	if w = call("POST", "/v1/admin/accounts", `{}`, cookies[0], session.CSRF, ""); w.Code != 403 {
		t.Fatalf("spoofed admin header: %d", w.Code)
	}
	if w = call("POST", "/v1/auth/logout", "", cookies[0], "", ""); w.Code != 401 {
		t.Fatalf("unprotected write %d", w.Code)
	}
	if w = call("POST", "/v1/auth/logout", "", cookies[0], session.CSRF, "https://other.example"); w.Code != 401 {
		t.Fatalf("cross origin logout %d", w.Code)
	}
	if err = ctrl.ResetPassword(ctx, admin.ID, user.ID, "replacement-password"); err != nil {
		t.Fatal(err)
	}
	if w = call("GET", "/v1/auth/me", "", cookies[0], "", ""); w.Code != 401 {
		t.Fatalf("stale session %d", w.Code)
	}
	if _, err = ctrl.Login(ctx, "alice", "first-passphrase"); !IsCode(err, CodeUnauthorized) {
		t.Fatal("old password still valid")
	}
	s, err := ctrl.Login(ctx, "alice", "replacement-password")
	if err != nil {
		t.Fatal(err)
	}
	if err = ctrl.Logout(ctx, s.Token); err != nil {
		t.Fatal(err)
	}
	if _, err = ctrl.Session(ctx, s.Token); !IsCode(err, CodeUnauthorized) {
		t.Fatal("logout did not invalidate")
	}
}

func TestBindingProofConflictHistoryAndUnlink(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	c := env.ctrl
	env.setupUsers("123", "456")
	env.registerBackend("b1", model.BackendOnline)
	web, err := c.CreateAccount(ctx, "root", AccountInput{Username: "alice", Password: "personal-password", Grant: true})
	if err != nil {
		t.Fatal(err)
	}
	other, err := c.CreateAccount(ctx, "root", AccountInput{Username: "other", Password: "personal-password", Grant: true})
	if err != nil {
		t.Fatal(err)
	}
	old := mustSubmit(t, env, "123", []string{"b1"})
	own := mustSubmit(t, env, web.ID, []string{"b1"})
	rule, err := c.SaveRule(ctx, "123", RuleInput{Name: "old", Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"}})
	if err != nil {
		t.Fatal(err)
	}
	ch, err := c.BeginTelegramLink(ctx, web.ID, "123")
	if err != nil {
		t.Fatal(err)
	}
	if err = c.FinishTelegramLink(ctx, web.ID, ch.Code); !IsCode(err, CodeForbidden) {
		t.Fatalf("missing TG proof %v", err)
	}
	if err = c.ConfirmTelegramLink(ctx, "456", ch.Code); !IsCode(err, CodeForbidden) {
		t.Fatalf("wrong TG %v", err)
	}
	if err = c.ConfirmTelegramLink(ctx, "123", ch.Code); err != nil {
		t.Fatal(err)
	}
	status, err := c.TelegramLinkStatus(ctx, web.ID)
	if err != nil || !status.Proved || status.Tasks != 1 || status.Rules != 1 {
		t.Fatalf("status %+v %v", status, err)
	}
	if err = c.FinishTelegramLink(ctx, other.ID, ch.Code); !IsCode(err, CodeForbidden) {
		t.Fatalf("wrong account %v", err)
	}
	session, err := c.TelegramSession(ctx, "123")
	if err != nil {
		t.Fatal(err)
	}
	c.SetIdentityHistoryTransfer(func(_ context.Context, _ *sql.Tx, _, _ string) error {
		return errors.New("injected ledger merge failure")
	})
	if err = c.FinishTelegramLink(ctx, web.ID, ch.Code); err == nil {
		t.Fatal("binding survived failed merge")
	}
	if _, err = c.Status(ctx, "123", old.TaskID); err != nil {
		t.Fatalf("failed transfer changed history: %v", err)
	}
	c.SetIdentityHistoryTransfer(nil)
	// Start a concurrent challenge for another web account targeting the same TG ID
	// before web finishes binding, to verify stale challenges are also invalidated.
	rival, err := c.BeginTelegramLink(ctx, other.ID, "123")
	if err != nil {
		t.Fatal(err)
	}
	if err = c.FinishTelegramLink(ctx, web.ID, ch.Code); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Session(ctx, session.Token); !IsCode(err, CodeUnauthorized) {
		t.Fatal("original TG session survived")
	}
	id, err := c.ResolveTelegram(ctx, "123")
	if err != nil || id != web.ID {
		t.Fatalf("bound to %s: %v", id, err)
	}
	for _, task := range []string{old.TaskID, own.TaskID} {
		if _, err = c.Status(ctx, id, task); err != nil {
			t.Fatal(err)
		}
	}
	rules, err := c.Rules(ctx, id)
	if err != nil || len(rules) != 1 || rules[0].ID != rule.ID {
		t.Fatalf("rules %+v %v", rules, err)
	}
	if err = c.FinishTelegramLink(ctx, web.ID, ch.Code); !IsCode(err, CodeForbidden) {
		t.Fatalf("replay: %v", err)
	}
	if _, err = c.BeginTelegramLink(ctx, other.ID, "123"); !IsCode(err, CodeConflict) || !strings.Contains(err.Error(), "telegram identity already bound to another account") {
		t.Fatalf("expected occupied TG rejection at BeginTelegramLink, got %v", err)
	}
	if _, err = c.BeginTelegramLink(ctx, web.ID, "456"); !IsCode(err, CodeConflict) || !strings.Contains(err.Error(), "account already bound to Telegram") {
		t.Fatalf("expected already-bound account rejection at BeginTelegramLink, got %v", err)
	}
	if _, err = c.TelegramLinkTarget(ctx, "123", rival.Code); !IsCode(err, CodeForbidden) {
		t.Fatalf("rival challenge should have been cleared on finish: %v", err)
	}
	tg, err := c.TelegramSession(ctx, "123")
	if err != nil || tg.ActorID != web.ID {
		t.Fatalf("derived session %+v %v", tg, err)
	}
	if err = c.UnlinkTelegram(ctx, web.ID); err != nil {
		t.Fatal(err)
	}
	if err = c.FinishTelegramLink(ctx, other.ID, rival.Code); !IsCode(err, CodeForbidden) {
		t.Fatalf("proof collected during prior binding survived unlink: %v", err)
	}
	if _, err = c.Session(ctx, tg.Token); !IsCode(err, CodeUnauthorized) {
		t.Fatal("derived session survived unlink")
	}
	if _, err = c.Status(ctx, "123", old.TaskID); !IsCode(err, CodeForbidden) {
		t.Fatalf("old identity read personal history %v", err)
	}
	if _, err = c.Status(ctx, web.ID, old.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Login(ctx, "alice", "personal-password"); err != nil {
		t.Fatal(err)
	}
}

func TestGroupHierarchyAndCurrentMembership(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	c := env.ctrl
	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOnline)
	in := GroupAllocation{ID: "-100", Name: "test", Enabled: true, Backends: []string{"b1"}, Limits: GroupLimits{Tasks: 3, UploadBytes: 120, DownloadBytes: 200}}
	g, err := c.AllocateGroup(ctx, "root", in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.RequireGroup(ctx, "123", g.ID, false); !IsCode(err, CodeForbidden) {
		t.Fatalf("unknown membership %v", err)
	}
	members := map[string]GroupMembership{"123": {Member: true}, "456": {Member: true, Admin: true}}
	c.SetGroupMemberVerifier(func(_ context.Context, group, tg string) (GroupMembership, error) {
		if group != "-100" {
			t.Fatalf("wrong group %s", group)
		}
		return members[tg], nil
	})
	if _, err = c.RequireGroup(ctx, "123", g.ID, false); err != nil {
		t.Fatalf("member lacks personal grant: %v", err)
	}
	if _, err = c.ConfigureGroup(ctx, "123", g.ID, g.Policy); !IsCode(err, CodeForbidden) {
		t.Fatalf("member changed policy: %v", err)
	}
	p := g.Policy
	p.Backends = []string{"b2"}
	if _, err = c.ConfigureGroup(ctx, "456", g.ID, p); !IsCode(err, CodeForbidden) {
		t.Fatalf("scope escalation: %v", err)
	}
	p = g.Policy
	p.Limits.Tasks = -1
	if _, err = c.ConfigureGroup(ctx, "456", g.ID, p); !IsCode(err, CodeForbidden) {
		t.Fatalf("unlimited escalation: %v", err)
	}
	p = g.Policy
	p.ListedOnly = true
	p.TelegramUsers = []string{"123"}
	if _, err = c.ConfigureGroup(ctx, "456", g.ID, p); err != nil {
		t.Fatal(err)
	}
	delete(members, "123")
	if _, err = c.RequireGroup(ctx, "123", g.ID, false); !IsCode(err, CodeForbidden) {
		t.Fatalf("departed member %v", err)
	}
	log, err := c.Audit(ctx, "456", g.ID)
	if err != nil || len(log) != 2 {
		t.Fatalf("audit %+v %v", log, err)
	}
	in.Enabled = false
	if _, err = c.AllocateGroup(ctx, "root", in); err != nil {
		t.Fatal(err)
	}
	if _, err = c.RequireGroup(ctx, "456", g.ID, true); !IsCode(err, CodeForbidden) {
		t.Fatalf("revoked grant %v", err)
	}
}

func TestVersionedUpgradeRestorableSnapshotAndSeed(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "legacy.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err = legacySchema(tx); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec("INSERT INTO users VALUES('alice','Legacy','user',0),('bob','Bob','user',0)"); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec("INSERT INTO grants VALUES('alice','old',0)"); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	c, err := New(Config{Path: path, DisableGeoAutoUpdate: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err = c.SeedConfiguredUser(ctx, UserInput{ID: "bob", Name: "Wrong", Role: RoleAdmin}, true); err != nil {
		t.Fatal(err)
	}
	bob, err := c.Account(ctx, "bob")
	if err != nil || bob.Name != "Bob" || bob.Authorized {
		t.Fatalf("overwrote runtime policy %+v %v", bob, err)
	}
	alice, err := c.Account(ctx, "alice")
	if err != nil || !alice.Authorized {
		t.Fatalf("lost grant: %+v %v", alice, err)
	}
	backup, err := filepath.Glob(path + ".pre-v1-*.db")
	if err != nil || len(backup) != 1 {
		t.Fatalf("backups %v err %v", backup, err)
	}
	restore := filepath.Join(dir, "restored.db")
	bytes, err := os.ReadFile(backup[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(restore, bytes, 0600); err != nil {
		t.Fatal(err)
	}
	restored, err := OpenStore(restore)
	if err != nil {
		t.Fatal(err)
	}
	if u, err := restored.loadUser("alice"); err != nil || !u.Authorized {
		t.Fatalf("restored %+v %v", u, err)
	}
	restored.Close()
	if err = c.store.migrate(); err != nil {
		t.Fatal(err)
	}
	second, _ := filepath.Glob(path + ".pre-v1-*.db")
	if len(second) != 1 {
		t.Fatalf("duplicate backups %v", second)
	}
	var unknown bool
	if err = c.store.db.QueryRow("SELECT legacy_usage_unknown FROM migration_history WHERE version=1").Scan(&unknown); err != nil || !unknown {
		t.Fatalf("old usage attribution %v %v", unknown, err)
	}
}

func TestExpiredChallengeAndSession(t *testing.T) {
	ctx := context.Background()
	c := newTestEnv(t, false).ctrl
	a, err := c.CreateAccount(ctx, "root", AccountInput{Username: "timed", Password: "timed-passphrase"})
	if err != nil {
		t.Fatal(err)
	}
	ch, err := c.BeginTelegramLink(ctx, a.ID, "111")
	if err != nil {
		t.Fatal(err)
	}
	s, err := c.Login(ctx, "timed", "timed-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	c.now = func() time.Time { return s.Expires.Add(time.Second) }
	if err = c.ConfirmTelegramLink(ctx, "111", ch.Code); !IsCode(err, CodeForbidden) {
		t.Fatalf("stale proof %v", err)
	}
	if _, err = c.Session(ctx, s.Token); !IsCode(err, CodeUnauthorized) {
		t.Fatalf("stale session %v", err)
	}
}

func TestFailedUpgradeLeavesOriginalSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE users (id TEXT PRIMARY KEY, name TEXT, role TEXT, created_at INTEGER); INSERT INTO users VALUES('123','old','user',0); CREATE TABLE credentials (legacy_custom_field TEXT)"); err != nil {
		t.Fatal(err)
	}
	if s, err := OpenStore(path); err == nil {
		s.Close()
		t.Fatal("unexpectedly accepted conflicting schema")
	}
	var version, added, present int
	if err = db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name='task_inputs'").Scan(&added); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT count(*) FROM users WHERE id='123'").Scan(&present); err != nil {
		t.Fatal(err)
	}
	if version != 0 || added != 0 || present != 1 {
		t.Fatalf("partial upgrade: version=%d new tables=%d original users=%d", version, added, present)
	}
}

func TestBindingRejectsConflictingRolesAndOtherProofs(t *testing.T) {
	ctx := context.Background()
	c := newTestEnv(t, false).ctrl
	a, err := c.CreateAccount(ctx, "root", AccountInput{Username: "owner", Password: "personal-passphrase"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.CreateUser(ctx, "root", UserInput{ID: "111", Role: RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	if _, err = c.BeginTelegramLink(ctx, a.ID, "111"); !IsCode(err, CodeConflict) || !strings.Contains(err.Error(), "account roles conflict") {
		t.Fatalf("expected role conflict at BeginTelegramLink, got %v", err)
	}
	if _, err = c.TelegramLinkStatus(ctx, a.ID); !IsCode(err, CodeNotFound) {
		t.Fatalf("rejected BeginTelegramLink must not persist a challenge: %v", err)
	}
	if id, err := c.ResolveTelegram(ctx, "111"); err != nil || id != "111" {
		t.Fatalf("restored identity %s %v", id, err)
	}

	api := NewServer(c, HeaderAuthenticator()).Handler()
	r := httptest.NewRequest("POST", "http://localhost/v1/auth/telegram/link", strings.NewReader(`{"telegram_id":"111"}`))
	r.Header.Set(UserHeader, a.ID)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("legacy API was accepted as independent password proof: %d", w.Code)
	}
}

func TestTelegramLinkFullLifecycleConflictPrevention(t *testing.T) {
	ctx := context.Background()
	c := newTestEnv(t, false).ctrl
	alice, err := c.CreateAccount(ctx, "root", AccountInput{Username: "alice", Password: "alice-password"})
	if err != nil {
		t.Fatal(err)
	}
	bob, err := c.CreateAccount(ctx, "root", AccountInput{Username: "bob", Password: "bob-password"})
	if err != nil {
		t.Fatal(err)
	}
	carol, err := c.CreateAccount(ctx, "root", AccountInput{Username: "carol", Password: "carol-password"})
	if err != nil {
		t.Fatal(err)
	}

	// Stage 1: BeginTelegramLink rejects already-bound account, occupied TG ID, and role conflict
	// without writing any link_challenges rows.
	if err := linkIdentitiesForTest(t, c, alice.ID, "1001"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.BeginTelegramLink(ctx, alice.ID, "1002"); !IsCode(err, CodeConflict) || !strings.Contains(err.Error(), "account already bound to Telegram") {
		t.Fatalf("BeginTelegramLink already-bound account: %v", err)
	}
	if _, err := c.TelegramLinkStatus(ctx, alice.ID); !IsCode(err, CodeNotFound) {
		t.Fatalf("already-bound BeginTelegramLink created challenge: %v", err)
	}
	if _, err := c.BeginTelegramLink(ctx, bob.ID, "1001"); !IsCode(err, CodeConflict) || !strings.Contains(err.Error(), "telegram identity already bound to another account") {
		t.Fatalf("BeginTelegramLink occupied TG: %v", err)
	}
	if _, err := c.TelegramLinkStatus(ctx, bob.ID); !IsCode(err, CodeNotFound) {
		t.Fatalf("occupied-TG BeginTelegramLink created challenge: %v", err)
	}
	if _, err := c.CreateUser(ctx, "root", UserInput{ID: "1099", Role: RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.BeginTelegramLink(ctx, bob.ID, "1099"); !IsCode(err, CodeConflict) || !strings.Contains(err.Error(), "account roles conflict") {
		t.Fatalf("BeginTelegramLink role conflict: %v", err)
	}

	// Verify HTTP POST /v1/auth/telegram/link returns 409 with exact conflict message.
	api := NewServer(c, HeaderAuthenticator()).Handler()
	loginCall := func(username, password string) (*http.Cookie, string) {
		r := httptest.NewRequest("POST", "https://tide.example/v1/auth/login", strings.NewReader(`{"username":"`+username+`","password":"`+password+`"}`))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("login %s: %d %s", username, w.Code, w.Body)
		}
		var s Session
		_ = json.Unmarshal(w.Body.Bytes(), &s)
		return w.Result().Cookies()[0], s.CSRF
	}
	aliceCK, aliceCSRF := loginCall("alice", "alice-password")
	req := httptest.NewRequest("POST", "https://tide.example/v1/auth/telegram/link", strings.NewReader(`{"telegram_id":"1002"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(CSRFHeader, aliceCSRF)
	req.AddCookie(aliceCK)
	w := httptest.NewRecorder()
	api.ServeHTTP(w, req)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "account already bound to Telegram") {
		t.Fatalf("HTTP already-bound link: %d %s", w.Code, w.Body)
	}

	// Stage 2 & 3: TelegramLinkTarget and ConfirmTelegramLink reject mid-flight conflicts
	// (e.g. role changed or account/TG bound after BeginTelegramLink) and never set proved=1.
	chRole, err := c.BeginTelegramLink(ctx, bob.ID, "2001")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.CreateUser(ctx, "root", UserInput{ID: "2001", Role: RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.TelegramLinkTarget(ctx, "2001", chRole.Code); !IsCode(err, CodeConflict) || !strings.Contains(err.Error(), "account roles conflict") {
		t.Fatalf("TelegramLinkTarget role conflict: %v", err)
	}
	if err := c.ConfirmTelegramLink(ctx, "2001", chRole.Code); !IsCode(err, CodeConflict) || !strings.Contains(err.Error(), "account roles conflict") {
		t.Fatalf("ConfirmTelegramLink role conflict: %v", err)
	}
	st, err := c.TelegramLinkStatus(ctx, bob.ID)
	if err != nil || st.Proved {
		t.Fatalf("rejected ConfirmTelegramLink must not mark proved: %+v %v", st, err)
	}

	// Mid-flight occupied TG ID at TelegramLinkTarget / ConfirmTelegramLink:
	// Both bob and carol start challenges for 2002, then simulate direct binding of 2002 to carol
	// while bob's challenge still exists.
	chBob, err := c.BeginTelegramLink(ctx, bob.ID, "2002")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.store.db.ExecContext(ctx, "INSERT INTO telegram_bindings(telegram_id,user_id) VALUES(?,?)", "2002", carol.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.TelegramLinkTarget(ctx, "2002", chBob.Code); !IsCode(err, CodeConflict) || !strings.Contains(err.Error(), "telegram identity already bound to another account") {
		t.Fatalf("TelegramLinkTarget occupied TG: %v", err)
	}
	if err := c.ConfirmTelegramLink(ctx, "2002", chBob.Code); !IsCode(err, CodeConflict) || !strings.Contains(err.Error(), "telegram identity already bound to another account") {
		t.Fatalf("ConfirmTelegramLink occupied TG: %v", err)
	}

	// Mid-flight already-bound web account at TelegramLinkTarget / ConfirmTelegramLink:
	chBob2, err := c.BeginTelegramLink(ctx, bob.ID, "2003")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.store.db.ExecContext(ctx, "INSERT INTO telegram_bindings(telegram_id,user_id) VALUES(?,?)", "2004", bob.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := c.TelegramLinkTarget(ctx, "2003", chBob2.Code); !IsCode(err, CodeConflict) || !strings.Contains(err.Error(), "account already bound to Telegram") {
		t.Fatalf("TelegramLinkTarget already-bound account: %v", err)
	}
	if err := c.ConfirmTelegramLink(ctx, "2003", chBob2.Code); !IsCode(err, CodeConflict) || !strings.Contains(err.Error(), "account already bound to Telegram") {
		t.Fatalf("ConfirmTelegramLink already-bound account: %v", err)
	}

	// Stage 4: FinishTelegramLink rejects all 3 conflicts inside its transaction even after proof.
	dave, err := c.CreateAccount(ctx, "root", AccountInput{Username: "dave", Password: "dave-password"})
	if err != nil {
		t.Fatal(err)
	}
	chFinish, err := c.BeginTelegramLink(ctx, dave.ID, "3001")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ConfirmTelegramLink(ctx, "3001", chFinish.Code); err != nil {
		t.Fatal(err)
	}
	// Role flips after confirmation -> FinishTelegramLink rejects with role conflict.
	if _, err := c.CreateUser(ctx, "root", UserInput{ID: "3001", Role: RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	if err := c.FinishTelegramLink(ctx, dave.ID, chFinish.Code); !IsCode(err, CodeConflict) || !strings.Contains(err.Error(), "account roles conflict") {
		t.Fatalf("FinishTelegramLink role conflict: %v", err)
	}
	// Restore role, occupy 3001 -> FinishTelegramLink rejects occupied TG.
	if _, err := c.CreateUser(ctx, "root", UserInput{ID: "3001", Role: RoleUser}); err != nil {
		t.Fatal(err)
	}
	erin, err := c.CreateAccount(ctx, "root", AccountInput{Username: "erin", Password: "erin-password"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.store.db.ExecContext(ctx, "INSERT INTO telegram_bindings(telegram_id,user_id) VALUES(?,?)", "3001", erin.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.FinishTelegramLink(ctx, dave.ID, chFinish.Code); !IsCode(err, CodeConflict) || !strings.Contains(err.Error(), "telegram identity already bound to another account") {
		t.Fatalf("FinishTelegramLink occupied TG: %v", err)
	}
	// Bind dave to another TG -> FinishTelegramLink rejects already-bound account.
	if _, err := c.store.db.ExecContext(ctx, "INSERT INTO telegram_bindings(telegram_id,user_id) VALUES(?,?)", "3002", dave.ID); err != nil {
		t.Fatal(err)
	}
	if err := c.FinishTelegramLink(ctx, dave.ID, chFinish.Code); !IsCode(err, CodeConflict) || !strings.Contains(err.Error(), "account already bound to Telegram") {
		t.Fatalf("FinishTelegramLink already-bound account: %v", err)
	}
}

func linkIdentitiesForTest(t *testing.T, c *Controller, web, tg string) error {
	t.Helper()
	ctx := context.Background()
	ch, err := c.BeginTelegramLink(ctx, web, tg)
	if err != nil {
		return err
	}
	if err = c.ConfirmTelegramLink(ctx, tg, ch.Code); err != nil {
		return err
	}
	return c.FinishTelegramLink(ctx, web, ch.Code)
}

func TestBoundLegacyHTTPIdentityUsesCanonicalHistory(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	c := env.ctrl
	env.setupUsers("123")
	env.registerBackend("b1", model.BackendOnline)
	old := mustSubmit(t, env, "123", []string{"b1"})
	web, err := c.CreateAccount(ctx, "root", AccountInput{Username: "dal", Password: "long-passphrase", Grant: true})
	if err != nil {
		t.Fatal(err)
	}
	if err = linkIdentitiesForTest(t, c, web.ID, "123"); err != nil {
		t.Fatal(err)
	}
	legacyAuth := func(r *http.Request) (string, bool) {
		if r.Header.Get("Authorization") == "Bearer old-token" {
			return "123", true
		}
		return HeaderAuthenticator()(r)
	}
	api := NewServer(c, legacyAuth).Handler()
	call := func(method, path, body string, token bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token {
			r.Header.Set("Authorization", "Bearer old-token")
		} else {
			r.Header.Set(UserHeader, "123")
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w
	}
	for _, token := range []bool{true, false} {
		w := call("GET", "/v1/tasks/"+old.TaskID, "", token)
		if w.Code != 200 {
			t.Fatalf("can't read old task using bound identity: %d", w.Code)
		}
		b, _ := json.Marshal(SubmitRequest{Input: yamlInput(), Backends: []string{"b1"}, Items: []string{engine.ItemTCPPing}})
		w = call("POST", "/v1/tasks", string(b), token)
		if w.Code != 201 {
			t.Fatalf("legacy submit %d %s", w.Code, w.Body)
		}
		var st model.TaskStatus
		if err = json.Unmarshal(w.Body.Bytes(), &st); err != nil {
			t.Fatal(err)
		}
		rec, err := c.store.loadTask(st.TaskID)
		if err != nil || rec.Task.UserID != web.ID {
			t.Fatalf("split new history %v %v", rec, err)
		}
	}
	st := mustSubmit(t, env, "123", []string{"b1"})
	rec, err := c.store.loadTask(st.TaskID)
	if err != nil || rec.Task.UserID != web.ID {
		t.Fatal("direct controller split task ownership")
	}
	rule, err := c.SaveRule(ctx, "123", RuleInput{Name: "personal", Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"}})
	if err != nil || rule.OwnerID != web.ID {
		t.Fatalf("split rule: %+v %v", rule, err)
	}
	if err = c.UnlinkTelegram(ctx, web.ID); err != nil {
		t.Fatal(err)
	}
	for _, token := range []bool{true, false} {
		w := call("GET", "/v1/tasks/"+old.TaskID, "", token)
		if w.Code != 403 {
			t.Fatalf("legacy read after unlink: %d", w.Code)
		}
	}
	if _, err = c.Result(ctx, web.ID, old.TaskID); err != nil {
		t.Fatal(err)
	}
}

func TestBindingMovesGrantAndCannotReviveAfterRevoke(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	c := env.ctrl
	env.setupUsers("321")
	web, err := c.CreateAccount(ctx, "root", AccountInput{Username: "elma", Password: "personal-passphrase"})
	if err != nil {
		t.Fatal(err)
	}
	if err = linkIdentitiesForTest(t, c, web.ID, "321"); err != nil {
		t.Fatal(err)
	}
	u, err := c.Account(ctx, web.ID)
	if err != nil || !u.Authorized {
		t.Fatalf("missing moved grant %+v %v", u, err)
	}
	if _, err = c.Revoke(ctx, "root", web.ID); err != nil {
		t.Fatal(err)
	}
	if u, err := c.Grant(ctx, "root", "321"); err != nil || u.ID != web.ID || !u.Authorized {
		t.Fatalf("grant addressed to TG alias: %+v %v", u, err)
	}
	if u, err := c.Revoke(ctx, "root", "321"); err != nil || u.ID != web.ID || u.Authorized {
		t.Fatalf("revoke addressed to TG alias: %+v %v", u, err)
	}
	if err = c.UnlinkTelegram(ctx, web.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Backends(ctx, "321"); !IsCode(err, CodeForbidden) {
		t.Fatalf("grant revived after unlink: %v", err)
	}
	if err = linkIdentitiesForTest(t, c, web.ID, "321"); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Backends(ctx, web.ID); !IsCode(err, CodeForbidden) {
		t.Fatalf("grant revived after relink: %v", err)
	}
}

func TestFirstSeenTelegramHasOrdinaryRoleBeforeBinding(t *testing.T) {
	ctx := context.Background()
	c := newTestEnv(t, false).ctrl
	web, err := c.BootstrapAccount(ctx, "owner", "long-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	// A first-seen Telegram user must only receive ordinary user role before binding.
	s, err := c.TelegramSession(ctx, "776")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.requireAdmin(s.ActorID); !IsCode(err, CodeForbidden) {
		t.Fatalf("received admin session before binding: %v", err)
	}

	// An unregistered Telegram ID has no admin privilege before binding, can be
	// bound by a Web administrator across all 4 link stages, and immediately
	// loses admin privilege upon unlink.
	if _, err = c.requireAdmin("777"); !IsCode(err, CodeUnauthorized) {
		t.Fatalf("unregistered Telegram had admin access before binding: %v", err)
	}
	ch, err := c.BeginTelegramLink(ctx, web.ID, "777")
	if err != nil {
		t.Fatalf("admin BeginTelegramLink unregistered TG: %v", err)
	}
	target, err := c.TelegramLinkTarget(ctx, "777", ch.Code)
	if err != nil || target != "owner" {
		t.Fatalf("admin TelegramLinkTarget unregistered TG: target=%q err=%v", target, err)
	}
	if err = c.ConfirmTelegramLink(ctx, "777", ch.Code); err != nil {
		t.Fatalf("admin ConfirmTelegramLink unregistered TG: %v", err)
	}
	if err = c.FinishTelegramLink(ctx, web.ID, ch.Code); err != nil {
		t.Fatalf("admin FinishTelegramLink unregistered TG: %v", err)
	}
	if id, err := c.ResolveTelegram(ctx, "777"); err != nil || id != web.ID {
		t.Fatalf("bound unregistered TG resolved to %q err=%v", id, err)
	}
	if u, err := c.requireAdmin("777"); err != nil || u.ID != web.ID || u.Role != RoleAdmin {
		t.Fatalf("bound admin TG requireAdmin: %+v %v", u, err)
	}
	tgSess, err := c.TelegramSession(ctx, "777")
	if err != nil || tgSess.ActorID != web.ID {
		t.Fatalf("bound admin TG session: %+v %v", tgSess, err)
	}
	if _, err = c.requireAdmin(tgSess.ActorID); err != nil {
		t.Fatalf("bound admin TG session lacked admin: %v", err)
	}
	if err = c.UnlinkTelegram(ctx, web.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Session(ctx, tgSess.Token); !IsCode(err, CodeUnauthorized) {
		t.Fatalf("derived admin TG session survived unlink: %v", err)
	}
	if id, err := c.ResolveTelegram(ctx, "777"); err != nil || id != "777" {
		t.Fatalf("unlinked TG resolved to %q err=%v", id, err)
	}
	if _, err = c.requireAdmin("777"); !IsCode(err, CodeUnauthorized) {
		t.Fatalf("unlinked unregistered TG retained admin: %v", err)
	}
	afterSess, err := c.TelegramSession(ctx, "777")
	if err != nil || afterSess.ActorID != "777" {
		t.Fatalf("post-unlink TG session: %+v %v", afterSess, err)
	}
	if _, err = c.requireAdmin(afterSess.ActorID); !IsCode(err, CodeForbidden) {
		t.Fatalf("post-unlink TG session retained admin: %v", err)
	}
}

func TestAdminCanBindRegularUserTelegramAndUnlinkDropsAdmin(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	c := env.ctrl
	env.setupUsers("888")
	env.registerBackend("b1", model.BackendOnline)

	web, err := c.BootstrapAccount(ctx, "owner", "admin-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	other, err := c.CreateAccount(ctx, web.ID, AccountInput{Username: "member", Password: "member-passphrase", Grant: true})
	if err != nil {
		t.Fatal(err)
	}
	oldTask := mustSubmit(t, env, "888", []string{"b1"})
	oldRule, err := c.SaveRule(ctx, "888", RuleInput{Name: "member-rule", Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.requireAdmin("888"); !IsCode(err, CodeForbidden) {
		t.Fatalf("regular TG user had admin before binding: %v", err)
	}
	preSess, err := c.TelegramSession(ctx, "888")
	if err != nil {
		t.Fatal(err)
	}

	// Admin binds existing regular-member Telegram ID across all 4 stages.
	ch, err := c.BeginTelegramLink(ctx, web.ID, "888")
	if err != nil {
		t.Fatalf("admin BeginTelegramLink regular TG: %v", err)
	}
	target, err := c.TelegramLinkTarget(ctx, "888", ch.Code)
	if err != nil || target != "owner" {
		t.Fatalf("admin TelegramLinkTarget regular TG: target=%q err=%v", target, err)
	}
	if err = c.ConfirmTelegramLink(ctx, "888", ch.Code); err != nil {
		t.Fatalf("admin ConfirmTelegramLink regular TG: %v", err)
	}
	if err = c.FinishTelegramLink(ctx, web.ID, ch.Code); err != nil {
		t.Fatalf("admin FinishTelegramLink regular TG: %v", err)
	}

	if _, err = c.Session(ctx, preSess.Token); !IsCode(err, CodeUnauthorized) {
		t.Fatalf("pre-binding TG session survived link: %v", err)
	}
	if id, err := c.ResolveTelegram(ctx, "888"); err != nil || id != web.ID {
		t.Fatalf("bound regular TG resolved to %q err=%v", id, err)
	}
	if u, err := c.requireAdmin("888"); err != nil || u.ID != web.ID || u.Role != RoleAdmin {
		t.Fatalf("bound admin via regular TG requireAdmin: %+v %v", u, err)
	}
	if _, err = c.Status(ctx, web.ID, oldTask.TaskID); err != nil {
		t.Fatalf("transferred task unreadable by admin: %v", err)
	}
	rules, err := c.Rules(ctx, web.ID)
	if err != nil || len(rules) != 1 || rules[0].ID != oldRule.ID {
		t.Fatalf("transferred rules: %+v %v", rules, err)
	}

	// Duplicate-binding guards still hold for admin and bound TG ID.
	if _, err = c.BeginTelegramLink(ctx, web.ID, "889"); !IsCode(err, CodeConflict) || !strings.Contains(err.Error(), "account already bound to Telegram") {
		t.Fatalf("already-bound admin allowed second link: %v", err)
	}
	if _, err = c.BeginTelegramLink(ctx, other.ID, "888"); !IsCode(err, CodeConflict) || !strings.Contains(err.Error(), "telegram identity already bound to another account") {
		t.Fatalf("occupied TG allowed second link: %v", err)
	}

	boundSess, err := c.TelegramSession(ctx, "888")
	if err != nil || boundSess.ActorID != web.ID {
		t.Fatalf("bound TG session: %+v %v", boundSess, err)
	}

	// Unlinking immediately strips admin privilege and invalidates derived session.
	if err = c.UnlinkTelegram(ctx, web.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Session(ctx, boundSess.Token); !IsCode(err, CodeUnauthorized) {
		t.Fatalf("derived TG session survived unlink: %v", err)
	}
	if id, err := c.ResolveTelegram(ctx, "888"); err != nil || id != "888" {
		t.Fatalf("unlinked regular TG resolved to %q err=%v", id, err)
	}
	if _, err = c.requireAdmin("888"); !IsCode(err, CodeForbidden) {
		t.Fatalf("unlinked regular TG retained admin privilege: %v", err)
	}
	acc, err := c.Account(ctx, "888")
	if err != nil || acc.Role != RoleUser || acc.Authorized {
		t.Fatalf("unlinked regular TG account state unexpected: %+v %v", acc, err)
	}
	afterSess, err := c.TelegramSession(ctx, "888")
	if err != nil || afterSess.ActorID != "888" {
		t.Fatalf("post-unlink TG session: %+v %v", afterSess, err)
	}
	if _, err = c.requireAdmin(afterSess.ActorID); !IsCode(err, CodeForbidden) {
		t.Fatalf("post-unlink TG session retained admin: %v", err)
	}

	// Admin can also bind an unbound admin Telegram ID across all 4 stages.
	if _, err = c.CreateUser(ctx, "root", UserInput{ID: "999", Role: RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	chAdmin, err := c.BeginTelegramLink(ctx, web.ID, "999")
	if err != nil {
		t.Fatalf("admin BeginTelegramLink admin TG: %v", err)
	}
	if target, err := c.TelegramLinkTarget(ctx, "999", chAdmin.Code); err != nil || target != "owner" {
		t.Fatalf("admin TelegramLinkTarget admin TG: target=%q err=%v", target, err)
	}
	if err = c.ConfirmTelegramLink(ctx, "999", chAdmin.Code); err != nil {
		t.Fatalf("admin ConfirmTelegramLink admin TG: %v", err)
	}
	if err = c.FinishTelegramLink(ctx, web.ID, chAdmin.Code); err != nil {
		t.Fatalf("admin FinishTelegramLink admin TG: %v", err)
	}
	if id, err := c.ResolveTelegram(ctx, "999"); err != nil || id != web.ID {
		t.Fatalf("bound admin TG resolved to %q err=%v", id, err)
	}
}

func TestPreviouslyAuthorizedAdminSurvivesUnlinkAndConfiguredRestart(t *testing.T) {
	ctx := context.Background()
	cfg := Config{Path: filepath.Join(t.TempDir(), "legacy.db"), Admins: []string{"123"}, DisableGeoAutoUpdate: true}
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	web, err := c.BootstrapAccount(ctx, "owner", "admin-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	if err = linkIdentitiesForTest(t, c, web.ID, "123"); err != nil {
		t.Fatal(err)
	}
	if err = c.UnlinkTelegram(ctx, web.ID); err != nil {
		t.Fatal(err)
	}
	if err = c.Close(); err != nil {
		t.Fatal(err)
	}
	c, err = New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.RegisterBackend(ctx, "123", BackendInput{ID: "default", Kind: model.BackendLocal, State: model.BackendOnline})
	if err != nil {
		t.Fatalf("original configured administrator cannot register local backend on restart: %v", err)
	}
}

func TestDemotionDuringBindingSurvivesUnlink(t *testing.T) {
	ctx := context.Background()
	c := newTestEnv(t, false).ctrl
	if _, err := c.CreateUser(ctx, "root", UserInput{ID: "555", Role: RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	web, err := c.BootstrapAccount(ctx, "owner", "admin-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	if err = linkIdentitiesForTest(t, c, web.ID, "555"); err != nil {
		t.Fatal(err)
	}
	if _, err = c.CreateUser(ctx, "root", UserInput{ID: "555", Role: RoleUser}); err != nil {
		t.Fatal(err)
	}
	// A later promotion of the independent account must not silently re-grant
	// the now-revoked original administrator after its Telegram login separates.
	if _, err = c.CreateUser(ctx, "root", UserInput{ID: web.ID, Role: RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	if err = c.UnlinkTelegram(ctx, web.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = c.requireAdmin("555"); !IsCode(err, CodeForbidden) {
		t.Fatalf("revoked old administrator revived: %v", err)
	}
}
