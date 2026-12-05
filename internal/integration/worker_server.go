package integration

import (
	"net/http"

	"github.com/tideecho/tideecho/internal/worker"
	"github.com/tideecho/tideecho/internal/workerhttp"
)

// NewWorkerServer returns the HTTP handler for a remote test backend. The
// implementation lives in internal/workerhttp so the lightweight agent binary
// can serve the same protocol without linking the control service. An empty
// token disables authentication; deployments should set one whenever the
// listener is reachable beyond loopback.
func NewWorkerServer(executor worker.Executor, token string) http.Handler {
	return workerhttp.New(executor, token)
}
