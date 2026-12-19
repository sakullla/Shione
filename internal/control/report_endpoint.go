package control

import (
	"database/sql"
	"errors"
	"math"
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
	queryPrefs, err := ParseReportQueryPrefs(r)
	if err != nil {
		writeError(w, err)
		return
	}
	result, err := s.ctrl.Result(r.Context(), actor, id)
	if err != nil {
		writeError(w, err)
		return
	}
	opts, err := s.ctrl.ResolveScopedReportOptions(r.Context(), actor, result.GroupID, result.SortBy, queryPrefs)
	if err != nil {
		writeError(w, err)
		return
	}
	if ExplicitAutoPageSizeQuery(r) {
		opts.PageSize = 0
	}
	opts.Lang = parseReportQueryLang(r)
	if opts.Now.IsZero() {
		opts.Now = s.ctrl.now()
	}
	if opts.PageSize <= 0 && opts.ViewMode != model.ReportViewTopology {
		sampleSize := len(result.NodeOrder)
		if sampleSize > 40 {
			sampleSize = 40
		}
		if sampleSize < 1 {
			sampleSize = 1
		}
		sampleView := report.BuildView(result.ResultSet, model.NewPage(0, sampleSize, len(result.NodeOrder)), opts)
		autoSize, autoScale := report.AutoPageLayout(sampleView, opts)
		opts.PageSize = autoSize
		opts.Scale = autoScale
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
	totalPages := max(1, selected.TotalPages)
	currentPage := max(1, selected.Index+1)
	if currentPage > totalPages {
		currentPage = totalPages
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Report-Total-Pages", strconv.Itoa(totalPages))
	w.Header().Set("X-Report-Page-Size", strconv.Itoa(opts.PageSize))
	w.Header().Set("X-Report-Page", strconv.Itoa(currentPage))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(page.PNG)
}

// ExplicitAutoPageSizeQuery reports whether the HTTP query explicitly passes
// page_size=0 to force clarity-first automatic pagination over stored defaults.
func ExplicitAutoPageSizeQuery(r *http.Request) bool {
	q := r.URL.Query()
	if !q.Has("page_size") {
		return false
	}
	raw := strings.TrimSpace(q.Get("page_size"))
	if raw == "" {
		return false
	}
	v, err := strconv.Atoi(raw)
	return err == nil && v == 0
}

// ParseReportQueryPrefs parses and validates PNG report appearance query
// overrides shared across Control API, Share endpoints, and Telegram Mini App
// invite report endpoints.
func ParseReportQueryPrefs(r *http.Request) (model.ReportPreferences, error) {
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
	if raw := strings.TrimSpace(q.Get("style")); raw != "" {
		if !model.ValidReportStyle(raw) {
			return model.ReportPreferences{}, requestError(CodeInvalid, "style: must be modern, classic, or minimal")
		}
		prefs.Style = raw
	}
	if raw := strings.TrimSpace(q.Get("speed_unit")); raw != "" {
		if !model.ValidSpeedUnit(raw) {
			return model.ReportPreferences{}, requestError(CodeInvalid, "speed_unit: must be MB/s or Mbps")
		}
		prefs.SpeedUnit = raw
	}
	if raw := strings.TrimSpace(q.Get("single_node_view")); raw != "" {
		if !model.ValidSingleNodeView(raw) {
			return model.ReportPreferences{}, requestError(CodeInvalid, "single_node_view: must be card or table")
		}
		prefs.SingleNodeView = raw
	}
	if raw := strings.TrimSpace(q.Get("color_preset")); raw != "" {
		if !model.ValidReportColorPreset(raw) {
			return model.ReportPreferences{}, requestError(CodeInvalid, "color_preset: must be default, vivid, high_contrast, or ocean_grad")
		}
		prefs.ColorPreset = raw
	}
	if raw := strings.TrimSpace(q.Get("latency_color")); raw != "" {
		if !model.ValidReportLatencyColor(raw) {
			return model.ReportPreferences{}, requestError(CodeInvalid, "latency_color: must be follow, emerald, teal, sky, amber, orange, or rose")
		}
		prefs.LatencyColor = raw
	}
	if raw := strings.TrimSpace(q.Get("speed_color")); raw != "" {
		if !model.ValidReportSpeedColor(raw) {
			return model.ReportPreferences{}, requestError(CodeInvalid, "speed_color: must be follow, emerald, teal, sky, violet, orange, or rose")
		}
		prefs.SpeedColor = raw
	}
	if raw := strings.TrimSpace(q.Get("scale_tiers")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || (v != model.ScaleTiersStandard && v != model.ScaleTiersFine) {
			return model.ReportPreferences{}, requestError(CodeInvalid, "scale_tiers: must be 7 or 9")
		}
		prefs.ScaleTiers = v
	}
	if raw := strings.TrimSpace(q.Get("latency_thresholds")); raw != "" {
		parts := strings.Split(raw, ",")
		vals := make([]int, 0, len(parts))
		for _, part := range parts {
			p := strings.TrimSpace(part)
			v, err := strconv.Atoi(p)
			if err != nil {
				return model.ReportPreferences{}, requestError(CodeInvalid, "latency_thresholds: invalid integer %q", p)
			}
			vals = append(vals, v)
		}
		prefs.LatencyThresholds = vals
	}
	if raw := strings.TrimSpace(q.Get("speed_thresholds")); raw != "" {
		parts := strings.Split(raw, ",")
		vals := make([]float64, 0, len(parts))
		for _, part := range parts {
			p := strings.TrimSpace(part)
			v, err := strconv.ParseFloat(p, 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
				return model.ReportPreferences{}, requestError(CodeInvalid, "speed_thresholds: invalid number %q", p)
			}
			vals = append(vals, v)
		}
		prefs.SpeedThresholds = vals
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
	if raw := strings.TrimSpace(q.Get("watermark_enabled")); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return model.ReportPreferences{}, requestError(CodeInvalid, "watermark_enabled: must be a boolean")
		}
		prefs.WatermarkEnabled = &v
	}
	if raw := strings.TrimSpace(q.Get("watermark_text")); raw != "" {
		prefs.WatermarkText = raw
	}
	if raw := strings.TrimSpace(q.Get("watermark_opacity")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 || v > model.MaxWatermarkOpacity {
			return model.ReportPreferences{}, requestError(CodeInvalid, "watermark_opacity: must be between 0 and %d", model.MaxWatermarkOpacity)
		}
		prefs.WatermarkOpacity = v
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
