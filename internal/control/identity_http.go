package control

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const SessionCookie = "tideecho_session"
const CSRFHeader = "X-CSRF-Token"

func sameOrigin(r *http.Request) bool {
	raw := r.Header.Get("Origin")
	if raw == "" {
		return r.Header.Get("Sec-Fetch-Site") != "cross-site"
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && strings.EqualFold(u.Host, r.Host) && (r.TLS == nil || u.Scheme == "https")
}

func loopbackHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	return strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
}

// HTTPAuthenticator composes browser sessions with an explicitly configured
// legacy credential source. A supplied cookie never falls back to a user header.
func (c *Controller) HTTPAuthenticator(legacy func(*http.Request) (string, bool)) func(*http.Request) (string, bool) {
	return func(r *http.Request) (string, bool) {
		ck, err := r.Cookie(SessionCookie)
		if err == nil {
			s, err := c.Session(r.Context(), ck.Value)
			if err != nil {
				return "", false
			}
			switch r.Method {
			case http.MethodGet, http.MethodHead, http.MethodOptions:
			default:
				if !sameOrigin(r) || subtle.ConstantTimeCompare([]byte(r.Header.Get(CSRFHeader)), []byte(s.CSRF)) != 1 {
					return "", false
				}
			}
			return s.ActorID, true
		}
		if bearer := extractBearerToken(r); bearer != "" {
			if userID, ok := c.AuthenticateAPIToken(r.Context(), bearer); ok {
				return userID, true
			}
			// Personal API tokens carry a dedicated prefix; an invalid, expired
			// or revoked PAT never falls back to legacy credentials.
			if strings.HasPrefix(bearer, apiTokenPrefix) {
				return "", false
			}
		}
		if legacy == nil || !sameOrigin(r) && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
			return "", false
		}
		id, ok := legacy(r)
		if !ok {
			return "", false
		}
		id = strings.TrimSpace(id)
		if validTelegramID(id) {
			actor, err := c.ResolveTelegram(r.Context(), id)
			return actor, err == nil
		}
		return id, id != ""
	}
}

// SetSessionCookie is shared by the password and validated Mini App login routes.
func SetSessionCookie(w http.ResponseWriter, r *http.Request, session Session) {
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: session.Token, Path: "/", Expires: session.Expires,
		HttpOnly: true, Secure: r.TLS != nil || !loopbackHost(r.Host), SameSite: http.SameSiteLaxMode})
}

func (s *Server) identityRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/setup/status", s.setupStatus)
	mux.HandleFunc("POST /v1/setup/complete", s.setupComplete)
	mux.HandleFunc("POST /v1/auth/login", s.login)
	mux.HandleFunc("POST /v1/auth/logout", s.logout)
	mux.HandleFunc("GET /v1/auth/me", s.me)
	mux.HandleFunc("PUT /v1/auth/profile", s.updateProfile)
	mux.HandleFunc("POST /v1/auth/password", s.changePassword)
	mux.HandleFunc("POST /v1/auth/telegram/link", s.linkStart)
	mux.HandleFunc("GET /v1/auth/telegram/link", s.linkStatus)
	mux.HandleFunc("POST /v1/auth/telegram/confirm", s.linkFinish)
	mux.HandleFunc("POST /v1/auth/telegram/unlink", s.unlink)
	mux.HandleFunc("POST /v1/admin/accounts", s.accountCreate)
	mux.HandleFunc("GET /v1/admin/accounts", s.accountList)
	mux.HandleFunc("POST /v1/admin/accounts/{id}/reset", s.accountReset)
	mux.HandleFunc("PUT /v1/admin/accounts/{id}/role", s.accountRole)
	mux.HandleFunc("GET /v1/groups", s.groupList)
	mux.HandleFunc("GET /v1/groups/{id}/policy", s.groupPolicy)
	mux.HandleFunc("PUT /v1/admin/groups/{id}", s.groupAllocate)
	mux.HandleFunc("PUT /v1/groups/{id}/policy", s.groupConfigure)
	mux.HandleFunc("GET /v1/admin/audit", s.audit)
	mux.HandleFunc("GET /v1/groups/{id}/audit", s.audit)
}

// Identity operations accept bounded JSON; requiring application/json prevents a
// plain cross-site HTML form from initiating a login into someone else's account.
func identityBody(w http.ResponseWriter, r *http.Request, out any) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" || !sameOrigin(r) {
		writeError(w, requestError(CodeInvalid, "same-origin JSON required"))
		return false
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	d.DisallowUnknownFields()
	if err = d.Decode(out); err != nil {
		writeError(w, requestError(CodeInvalid, "invalid JSON body"))
		return false
	}
	if err = d.Decode(new(any)); err != io.EOF {
		writeError(w, requestError(CodeInvalid, "invalid JSON body"))
		return false
	}
	return true
}

func identityResponse(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Cache-Control", "no-store")
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) identityActor(w http.ResponseWriter, r *http.Request) (string, bool) {
	id, ok := s.actorID(r)
	if !ok {
		writeError(w, requestError(CodeUnauthorized, "authentication required"))
	}
	return id, ok
}

// Typed password sessions are required for linking. A Telegram-derived login,
// domain-proxy identity or legacy API credential cannot be a second proof.
func (s *Server) passwordActor(w http.ResponseWriter, r *http.Request) (string, bool) {
	id, ok := s.identityActor(w, r)
	if !ok {
		return "", false
	}
	ck, err := r.Cookie(SessionCookie)
	if err == nil {
		v, err := s.ctrl.Session(r.Context(), ck.Value)
		if err == nil && v.Source == "password" && v.ActorID == id {
			return id, true
		}
	}
	writeError(w, requestError(CodeForbidden, "log in with your independent password first"))
	return "", false
}

func (s *Server) setupStatus(w http.ResponseWriter, r *http.Request) {
	v, err := s.ctrl.SetupStatusInfo(r.Context())
	identityResponse(w, v, err)
}

func (s *Server) setupComplete(w http.ResponseWriter, r *http.Request) {
	var in SetupRequest
	if !identityBody(w, r, &in) {
		return
	}
	acc, session, err := s.ctrl.CompleteSetup(r.Context(), in)
	if err == nil {
		SetSessionCookie(w, r, session)
	}
	identityResponse(w, map[string]any{
		"account":    acc,
		"csrf_token": session.CSRF,
		"source":     session.Source,
	}, err)
}

func (s *Server) updateProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := s.identityActor(w, r)
	if !ok {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if !identityBody(w, r, &in) {
		return
	}
	a, err := s.ctrl.UpdateProfile(r.Context(), id, in.Name)
	identityResponse(w, a, err)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	id, ok := s.passwordActor(w, r)
	if !ok {
		return
	}
	var in struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if !identityBody(w, r, &in) {
		return
	}
	session, err := s.ctrl.ChangePassword(r.Context(), id, in.CurrentPassword, in.NewPassword)
	if err == nil {
		SetSessionCookie(w, r, session)
	}
	identityResponse(w, session, err)
}

func (s *Server) accountRole(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.identityActor(w, r)
	if !ok {
		return
	}
	var in struct {
		Role string `json:"role"`
	}
	if !identityBody(w, r, &in) {
		return
	}
	a, err := s.ctrl.SetUserRole(r.Context(), actor, r.PathValue("id"), in.Role)
	identityResponse(w, a, err)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !identityBody(w, r, &in) {
		return
	}
	session, err := s.ctrl.Login(r.Context(), in.Username, in.Password)
	if err == nil {
		SetSessionCookie(w, r, session)
	}
	identityResponse(w, session, err)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.identityActor(w, r); !ok {
		return
	}
	ck, err := r.Cookie(SessionCookie)
	if err != nil {
		writeError(w, requestError(CodeUnauthorized, "no browser session"))
		return
	}
	err = s.ctrl.Logout(r.Context(), ck.Value)
	if err == nil {
		http.SetCookie(w, &http.Cookie{Name: SessionCookie, Path: "/", MaxAge: -1, HttpOnly: true, Secure: r.TLS != nil || !loopbackHost(r.Host), SameSite: http.SameSiteLaxMode})
	}
	identityResponse(w, map[string]bool{"ok": err == nil}, err)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	id, ok := s.identityActor(w, r)
	if !ok {
		return
	}
	a, err := s.ctrl.Account(r.Context(), id)
	if err != nil {
		writeError(w, err)
		return
	}
	response := map[string]any{"account": a}
	if ck, err := r.Cookie(SessionCookie); err == nil {
		session, err := s.ctrl.Session(r.Context(), ck.Value)
		if err != nil {
			writeError(w, err)
			return
		}
		response["csrf_token"] = session.CSRF
		response["source"] = session.Source
	}
	identityResponse(w, response, nil)
}

func (s *Server) accountCreate(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.identityActor(w, r)
	if !ok {
		return
	}
	var in AccountInput
	if !identityBody(w, r, &in) {
		return
	}
	a, err := s.ctrl.CreateAccount(r.Context(), actor, in)
	identityResponse(w, a, err)
}

func (s *Server) accountList(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.identityActor(w, r)
	if !ok {
		return
	}
	items, err := s.ctrl.Accounts(r.Context(), actor)
	identityResponse(w, items, err)
}

func (s *Server) accountReset(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.identityActor(w, r)
	if !ok {
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	if !identityBody(w, r, &in) {
		return
	}
	err := s.ctrl.ResetPassword(r.Context(), actor, r.PathValue("id"), in.Password)
	identityResponse(w, map[string]bool{"ok": err == nil}, err)
}

func (s *Server) linkStart(w http.ResponseWriter, r *http.Request) {
	id, ok := s.passwordActor(w, r)
	if !ok {
		return
	}
	var in struct {
		TelegramID string `json:"telegram_id"`
	}
	if !identityBody(w, r, &in) {
		return
	}
	v, err := s.ctrl.BeginTelegramLink(r.Context(), id, in.TelegramID)
	identityResponse(w, v, err)
}

func (s *Server) linkStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := s.passwordActor(w, r)
	if !ok {
		return
	}
	v, err := s.ctrl.TelegramLinkStatus(r.Context(), id)
	identityResponse(w, v, err)
}

func (s *Server) linkFinish(w http.ResponseWriter, r *http.Request) {
	id, ok := s.passwordActor(w, r)
	if !ok {
		return
	}
	var in struct {
		Code string `json:"code"`
	}
	if !identityBody(w, r, &in) {
		return
	}
	err := s.ctrl.FinishTelegramLink(r.Context(), id, in.Code)
	identityResponse(w, map[string]bool{"ok": err == nil}, err)
}

func (s *Server) unlink(w http.ResponseWriter, r *http.Request) {
	id, ok := s.passwordActor(w, r)
	if !ok {
		return
	}
	err := s.ctrl.UnlinkTelegram(r.Context(), id)
	identityResponse(w, map[string]bool{"ok": err == nil}, err)
}

func (s *Server) groupList(w http.ResponseWriter, r *http.Request) {
	id, ok := s.identityActor(w, r)
	if !ok {
		return
	}
	v, err := s.ctrl.Groups(r.Context(), id)
	identityResponse(w, v, err)
}

func (s *Server) groupPolicy(w http.ResponseWriter, r *http.Request) {
	id, ok := s.identityActor(w, r)
	if !ok {
		return
	}
	v, err := s.ctrl.GroupManage(r.Context(), id, r.PathValue("id"))
	identityResponse(w, v, err)
}

func (s *Server) groupAllocate(w http.ResponseWriter, r *http.Request) {
	id, ok := s.identityActor(w, r)
	if !ok {
		return
	}
	var in GroupAllocation
	if !identityBody(w, r, &in) {
		return
	}
	in.ID = r.PathValue("id")
	v, err := s.ctrl.AllocateGroup(r.Context(), id, in)
	identityResponse(w, v, err)
}

func (s *Server) groupConfigure(w http.ResponseWriter, r *http.Request) {
	id, ok := s.identityActor(w, r)
	if !ok {
		return
	}
	var in GroupPolicy
	if !identityBody(w, r, &in) {
		return
	}
	v, err := s.ctrl.ConfigureGroup(r.Context(), id, r.PathValue("id"), in)
	identityResponse(w, v, err)
}

func parseAuditQuery(r *http.Request) (AuditQuery, error) {
	q := r.URL.Query()
	out := AuditQuery{
		Q:      strings.TrimSpace(q.Get("q")),
		Action: strings.TrimSpace(q.Get("action")),
		Actor:  strings.TrimSpace(q.Get("actor")),
	}
	if raw := strings.TrimSpace(q.Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > MaxAuditLimit {
			return AuditQuery{}, requestError(CodeInvalid, "limit must be between 1 and %d", MaxAuditLimit)
		}
		out.Limit = n
	}
	if raw := strings.TrimSpace(q.Get("offset")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			return AuditQuery{}, requestError(CodeInvalid, "offset must be non-negative")
		}
		out.Offset = n
	}
	return out, nil
}

func (s *Server) audit(w http.ResponseWriter, r *http.Request) {
	id, ok := s.identityActor(w, r)
	if !ok {
		return
	}
	query, err := parseAuditQuery(r)
	if err != nil {
		writeError(w, err)
		return
	}
	v, err := s.ctrl.AuditFiltered(r.Context(), id, r.PathValue("id"), query)
	identityResponse(w, v, err)
}

func (c *Controller) Accounts(ctx context.Context, actor string) ([]Account, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return nil, err
	}
	rows, err := c.store.db.QueryContext(ctx, "SELECT id FROM users WHERE NOT EXISTS(SELECT 1 FROM telegram_bindings WHERE telegram_id=users.id) ORDER BY created_at,id")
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
	accounts := make([]Account, 0, len(ids))
	for _, id := range ids {
		a, err := c.Account(ctx, id)
		if err != nil {
			return nil, err
		}
		accounts = append(accounts, a)
	}
	return accounts, nil
}
