package integration

import (
	"net/http"

	"github.com/tideecho/tideecho/internal/control"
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
	return control.NewServer(ctrl, authenticate).Handler()
}
