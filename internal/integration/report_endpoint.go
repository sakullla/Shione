package integration

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/report"
)

// NewControlHandler returns the combined control HTTP handler. The JSON API is
// served by internal/control unchanged; this layer adds the per-page PNG report
// endpoint so an API-only deployment can fetch the same report Telegram sends.
//
// GET /v1/tasks/{id}/report.png?page=1&page_size=20
//
// The image is rendered from control.Result, the same record the JSON result
// endpoint returns, so values, units, selection state and failure reasons
// cannot drift between the two representations.
func NewControlHandler(ctrl *control.Controller, authenticate func(*http.Request) (string, bool)) http.Handler {
	api := control.NewServer(ctrl, authenticate)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/tasks/{id}/report.png", reportPNG(ctrl, ctrl.HTTPAuthenticator(authenticate)))
	mux.Handle("/", api.Handler())
	return mux
}

func reportPNG(ctrl *control.Controller, authenticate func(*http.Request) (string, bool)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, ok := "", false
		if authenticate != nil {
			actor, ok = authenticate(r)
		}
		actor = strings.TrimSpace(actor)
		if !ok || actor == "" {
			http.Error(w, `{"error":"authentication required","code":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		result, err := ctrl.Result(r.Context(), actor, r.PathValue("id"))
		if err != nil {
			switch {
			case control.IsCode(err, control.CodeNotFound):
				http.Error(w, `{"error":"task not found","code":"not_found"}`, http.StatusNotFound)
			case control.IsCode(err, control.CodeForbidden):
				http.Error(w, `{"error":"task belongs to another user","code":"forbidden"}`, http.StatusForbidden)
			case control.IsCode(err, control.CodeUnauthorized):
				http.Error(w, `{"error":"authentication required","code":"unauthorized"}`, http.StatusUnauthorized)
			default:
				http.Error(w, `{"error":"report could not be rendered","code":"internal_error"}`, http.StatusInternalServerError)
			}
			return
		}
		opts := report.Options{PageSize: pageSizeParam(r)}
		pages, err := report.RenderPages(result.ResultSet, opts)
		if err != nil {
			http.Error(w, `{"error":"report could not be rendered","code":"internal_error"}`, http.StatusInternalServerError)
			return
		}
		index := 1
		if raw := strings.TrimSpace(r.URL.Query().Get("page")); raw != "" {
			if parsed, parseErr := strconv.Atoi(raw); parseErr == nil && parsed > 0 {
				index = parsed
			}
		}
		if index > len(pages) {
			http.Error(w, `{"error":"page out of range","code":"invalid_request"}`, http.StatusBadRequest)
			return
		}
		page := pages[index-1]
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(page.PNG)
	}
}

func pageSizeParam(r *http.Request) int {
	raw := strings.TrimSpace(r.URL.Query().Get("page_size"))
	if raw == "" {
		return 0
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		return 0
	}
	return value
}
