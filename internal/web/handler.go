// Package web serves the embedded TideEcho browser and Telegram workspaces.
package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/agent/install"
	"github.com/tideecho/tideecho/internal/buildinfo"
	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/regionflags"
)

//go:embed all:dist
var files embed.FS

var page = template.Must(template.ParseFS(files, "dist/index.html"))

// NewHandler wraps the existing authenticated API and PNG handler. Only the Mini
// App entry loads Telegram's bridge; standalone deployments have no CDN dependencies.
func NewHandler(ctrl *control.Controller, botToken string, api http.Handler) http.Handler {
	return NewHandlerWithTokenSource(ctrl, func() string { return botToken }, api)
}

// NewHandlerWithTokenSource reads the active Telegram bot token dynamically so
// Web-configured Telegram settings take effect for Mini App auth without restart.
func NewHandlerWithTokenSource(ctrl *control.Controller, tokenSource func() string, api http.Handler) http.Handler {
	mux := http.NewServeMux()
	assets, err := fs.Sub(files, "dist/assets")
	if err != nil {
		panic(err)
	}
	flagsETag := shortETag(regionflags.PNG)
	assetETags := computeAssetETags(assets)
	assetServer := http.StripPrefix("/assets/", http.FileServerFS(assets))

	mux.HandleFunc("GET /assets/flags.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		w.Header().Set("ETag", flagsETag)
		if etagMatches(r.Header.Get("If-None-Match"), flagsETag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = w.Write(regionflags.PNG)
	})
	mux.HandleFunc("GET /assets/", func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/assets/")
		if etag, ok := assetETags[name]; ok {
			if isHashedAsset(name) {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "public, max-age=86400")
			}
			w.Header().Set("ETag", etag)
			if etagMatches(r.Header.Get("If-None-Match"), etag) {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
		assetServer.ServeHTTP(w, r)
	})
	// The reverse-agent installer is public: remote hosts fetch it with curl
	// before they hold any credential. It carries no secrets.
	mux.Handle("GET /install/agent.sh", install.Handler(buildinfo.Version))
	mux.HandleFunc("POST /v1/auth/mini-app", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		fail := func(code int, msg string) {
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
		}
		botToken := ""
		if tokenSource != nil {
			botToken = strings.TrimSpace(tokenSource())
		}
		if botToken == "" {
			fail(http.StatusServiceUnavailable, "此实例尚未启用 Telegram。")
			return
		}
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		origin := r.Header.Get("Origin")
		if origin != "" {
			u, e := url.Parse(origin)
			if e != nil || !strings.EqualFold(u.Host, r.Host) || (u.Scheme != "https" && (r.TLS != nil || u.Scheme != "http")) {
				fail(http.StatusForbidden, "请求来源不匹配。")
				return
			}
		}
		if err != nil || media != "application/json" || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			fail(http.StatusBadRequest, "请从工作台发起登录。")
			return
		}
		var input struct {
			InitData string `json:"init_data"`
			Framed   bool   `json:"framed,omitempty"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 24<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF {
			fail(http.StatusBadRequest, "启动数据无效。")
			return
		}
		user, start, err := validateInitData(input.InitData, botToken, time.Now())
		if err != nil {
			fail(http.StatusUnauthorized, "Telegram 启动信息无效或已过期，请从机器人重新打开。")
			return
		}
		session, err := ctrl.TelegramSession(r.Context(), user)
		if err != nil {
			fail(http.StatusServiceUnavailable, "无法建立会话，请稍后重试。")
			return
		}
		// Native clients are top-level webviews. Telegram Web embeds the application
		// cross-site, where a partitioned cookie is needed; API CSRF checks remain active.
		if input.Framed && (r.TLS != nil || strings.HasPrefix(origin, "https://")) {
			http.SetCookie(w, &http.Cookie{Name: control.SessionCookie, Value: session.Token, Path: "/", Expires: session.Expires, HttpOnly: true, Secure: true, SameSite: http.SameSiteNoneMode, Partitioned: true})
		} else {
			control.SetSessionCookie(w, r, session)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"csrf_token": session.CSRF, "start_param": start})
	})
	render := func(w http.ResponseWriter, r *http.Request) {
		mini := r.URL.Path == "/mini-app"
		scriptSrc := "'self'"
		frames := "'self'"
		if mini {
			scriptSrc += " https://telegram.org"
			frames += " https://web.telegram.org https://*.telegram.org"
		}
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src "+scriptSrc+"; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; frame-ancestors "+frames+"; form-action 'self'; object-src 'none'; base-uri 'none'")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = page.ExecuteTemplate(w, "index.html", struct{ Mini bool }{mini})
	}
	mux.HandleFunc("GET /{$}", render)
	mux.HandleFunc("GET /mini-app", render)
	mux.HandleFunc("GET /share/{token}", render)
	mux.Handle("/", api)
	handler := control.GzipMiddleware(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		handler.ServeHTTP(w, r)
	})
}

var hashedAssetPattern = regexp.MustCompile(`-[A-Za-z0-9_-]{8,}\.[^./]+$`)

func isHashedAsset(name string) bool {
	return hashedAssetPattern.MatchString(path.Base(name))
}

func shortETag(data []byte) string {
	sum := sha256.Sum256(data)
	return fmt.Sprintf(`"%x"`, sum[:8])
}

func computeAssetETags(assets fs.FS) map[string]string {
	out := map[string]string{}
	_ = fs.WalkDir(assets, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		data, rErr := fs.ReadFile(assets, p)
		if rErr != nil {
			return nil
		}
		out[p] = shortETag(data)
		return nil
	})
	return out
}

func etagMatches(header, etag string) bool {
	if header == "" || etag == "" {
		return false
	}
	target := strings.TrimPrefix(strings.TrimSpace(etag), "W/")
	for _, part := range strings.Split(header, ",") {
		p := strings.TrimSpace(part)
		if p == "*" {
			return true
		}
		if strings.TrimPrefix(p, "W/") == target {
			return true
		}
	}
	return false
}

func validateInitData(raw, token string, now time.Time) (userID, start string, err error) {
	invalid := errors.New("invalid Telegram init data")
	if token == "" {
		return "", "", invalid
	}
	data, err := url.ParseQuery(raw)
	if err != nil {
		return "", "", invalid
	}
	var lines []string
	for k, v := range data {
		if len(v) != 1 || strings.ContainsAny(k, "=\r\n") || strings.ContainsAny(v[0], "\r\n") {
			return "", "", invalid
		}
		if k != "hash" {
			lines = append(lines, k+"="+v[0])
		}
	}
	sort.Strings(lines)
	secret := hmac.New(sha256.New, []byte("WebAppData"))
	secret.Write([]byte(token))
	mac := hmac.New(sha256.New, secret.Sum(nil))
	mac.Write([]byte(strings.Join(lines, "\n")))
	signature, err := hex.DecodeString(data.Get("hash"))
	if err != nil || !hmac.Equal(signature, mac.Sum(nil)) {
		return "", "", invalid
	}
	issued, err := strconv.ParseInt(data.Get("auth_date"), 10, 64)
	if err != nil || issued > now.Add(30*time.Second).Unix() || issued < now.Add(-5*time.Minute).Unix() {
		return "", "", invalid
	}
	var user struct {
		ID int64 `json:"id"`
	}
	if json.Unmarshal([]byte(data.Get("user")), &user) != nil || user.ID <= 0 {
		return "", "", invalid
	}
	return strconv.FormatInt(user.ID, 10), data.Get("start_param"), nil
}
