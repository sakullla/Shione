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
	err := s.ctrl.store.db.QueryRowContext(r.Context(), "SELECT resource FROM tasks_links WHERE number=?", number).Scan(&id)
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
	result, err := s.ctrl.Result(r.Context(), actor, id)
	if err != nil {
		writeError(w, err)
		return
	}
	opts := report.Options{PageSize: pageSizeParam(r)}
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
