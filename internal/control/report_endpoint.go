package control

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/report"
)

func (s *Server) reportID(r *http.Request, number string) (string, error) {
	var id string
	err := s.ctrl.store.reader().QueryRowContext(r.Context(), "SELECT resource FROM tasks_links WHERE number=?", number).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		if num, parseErr := strconv.ParseInt(number, 10, 64); parseErr == nil {
			if entry, ok := s.ctrl.getEphemeralByNumber(num); ok {
				return entry.TaskID, nil
			}
		}
		err = notFound("report")
	}
	return id, err
}

func (s *Server) reportPNG(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	actor = strings.TrimSpace(actor)
	if !ok || actor == "" {
		http.Error(w, `{"error":"authentication required","code":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	id := r.PathValue("id")
	if number := r.PathValue("number"); number != "" {
		var err error
		id, err = s.reportID(r, number)
		if err != nil {
			writeError(w, err)
			return
		}
	}
	queryPrefs, err := parseReportQueryPrefs(r)
	if err != nil {
		writeError(w, err)
		return
	}
	result, err := s.ctrl.Result(r.Context(), actor, id)
	if err != nil {
		writeError(w, err)
		return
	}
	opts, err := s.ctrl.ResolveTaskReportOptions(r.Context(), actor, result.SortBy, queryPrefs)
	if err != nil {
		writeError(w, err)
		return
	}
	opts.Lang = parseReportQueryLang(r)
	if opts.Now.IsZero() {
		opts.Now = s.ctrl.now()
	}
	index := 1
	if raw := strings.TrimSpace(r.URL.Query().Get("page")); raw != "" {
		if parsed, parseErr := strconv.Atoi(raw); parseErr == nil && parsed > 0 {
			index = parsed
		}
	}
	size := report.EffectivePageSize(opts.PageSize, len(result.NodeOrder))
	selected := model.NewPage(index-1, size, len(result.NodeOrder))
	if index > selected.TotalPages {
		http.Error(w, `{"error":"page out of range","code":"invalid_request"}`, http.StatusBadRequest)
		return
	}
	page, err := report.RenderPage(result.ResultSet, selected, opts)
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(page.PNG)
}

func parseReportQueryPrefs(r *http.Request) (model.ReportPreferences, error) {
	q := r.URL.Query()
	var prefs model.ReportPreferences

	if raw := strings.TrimSpace(q.Get("scale")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || (v != 1 && v != 2) {
			return model.ReportPreferences{}, requestError(CodeInvalid, "scale must be 1 or 2")
		}
		prefs.Scale = v
	}
	if raw := strings.TrimSpace(q.Get("theme")); raw != "" {
		if !model.ValidReportTheme(raw) {
			return model.ReportPreferences{}, requestError(CodeInvalid, "theme: must be light, dark, ocean, or paper")
		}
		prefs.Theme = raw
	}
	if raw := strings.TrimSpace(q.Get("title")); raw != "" {
		prefs.Title = raw
	}
	if raw := strings.TrimSpace(q.Get("brand")); raw != "" {
		prefs.Brand = raw
	}
	if raw := strings.TrimSpace(q.Get("footer")); raw != "" {
		prefs.Footer = raw
	}
	if raw := strings.TrimSpace(q.Get("sort_by")); raw != "" {
		prefs.SortBy = raw
	}
	if q.Has("hide_columns") {
		cols := []string{}
		for _, entry := range q["hide_columns"] {
			for _, part := range strings.Split(entry, ",") {
				col := strings.TrimSpace(part)
				if col == "" || strings.EqualFold(col, "none") {
					continue
				}
				cols = append(cols, col)
			}
		}
		prefs.HideColumns = cols
	}
	if raw := strings.TrimSpace(q.Get("mask_ip")); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return model.ReportPreferences{}, requestError(CodeInvalid, "mask_ip must be a boolean")
		}
		prefs.MaskIP = &v
	}
	if raw := strings.TrimSpace(q.Get("page_size")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 || v > 500 {
			return model.ReportPreferences{}, requestError(CodeInvalid, "page_size must be between 0 and 500")
		}
		prefs.PageSize = v
	}
	rawView := strings.TrimSpace(q.Get("view"))
	if rawView == "" {
		rawView = strings.TrimSpace(q.Get("view_mode"))
	}
	if rawView != "" {
		if !model.ValidReportViewMode(rawView) {
			return model.ReportPreferences{}, requestError(CodeInvalid, "view: must be matrix or topology")
		}
		prefs.ViewMode = rawView
	}
	if err := prefs.Validate(); err != nil {
		return model.ReportPreferences{}, requestError(CodeInvalid, "%s", err.Error())
	}
	return prefs.Normalized(), nil
}

func parseReportQueryLang(r *http.Request) string {
	if raw := strings.TrimSpace(r.URL.Query().Get("lang")); raw != "" {
		return model.NormalizeReportLang(raw)
	}
	return model.ReportLangZH
}
