// shione-probe is an optional, independently deployed exit observer.
package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/tideecho/tideecho/internal/diagnostics"
)

func main() {
	var targets map[string]diagnostics.Endpoint
	if json.Unmarshal([]byte(os.Getenv("SHIONE_PROBE_TARGETS")), &targets) != nil {
		log.Fatal("invalid SHIONE_PROBE_TARGETS")
	}
	handler, err := diagnostics.Handler(os.Getenv("SHIONE_PROBE_TOKEN"), targets)
	if err != nil {
		log.Fatal(err)
	}
	addr := os.Getenv("SHIONE_PROBE_LISTEN")
	if addr == "" {
		addr = "127.0.0.1:8443"
	}
	s := http.Server{Addr: addr, Handler: handler, ReadTimeout: 5 * time.Second, WriteTimeout: 100 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 8192}
	log.Fatal(s.ListenAndServeTLS(os.Getenv("SHIONE_PROBE_CERT"), os.Getenv("SHIONE_PROBE_KEY")))
}
