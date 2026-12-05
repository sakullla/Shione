// Command shione-agent is the lightweight reverse-connected test backend. It
// runs the same agent as "shione agent" (enrollment, tunnel, worker protocol,
// data directory and credential format are unchanged) but links only the
// worker layer: no control service, Web UI, report renderer, Telegram bot or
// compatibility endpoints, and it needs no Chromium, fonts or geo databases.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"

	"github.com/tideecho/tideecho/internal/agent"
	"github.com/tideecho/tideecho/internal/buildinfo"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/nodes"
	"github.com/tideecho/tideecho/internal/worker"
	"github.com/tideecho/tideecho/internal/workerhttp"

	// Zone data for TZ in the minimal image.
	_ "time/tzdata"
)

const usage = `usage:
  shione-agent enroll --server URL --code CODE [--data-dir DIR]
  shione-agent run [--data-dir DIR] [--server URL --code CODE]
  shione-agent -version

Environment: SHIONE_AGENT_SERVER, SHIONE_AGENT_CODE and SHIONE_DATA_DIR
provide the same values. The data directory and agent.json of an agent
started with "shione agent" can be used unchanged. Exit status 78 means the
code or credential was refused and the join command must be generated again.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr, nil)
	stop()
	os.Exit(code)
}

// run executes one command line and returns the exit status. client is nil
// outside tests.
func run(ctx context.Context, args []string, stdout, stderr io.Writer, client *http.Client) int {
	// "shione-agent agent run" keeps commands written for the main program
	// working after only the binary or image name was changed.
	if len(args) > 0 && args[0] == "agent" {
		args = args[1:]
	}
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "-version", "--version", "version":
		printVersion(stdout)
		return 0
	case "-h", "-help", "--help", "help":
		fmt.Fprint(stdout, usage)
		return 0
	case "enroll", "run":
	default:
		fmt.Fprint(stderr, usage)
		return 2
	}
	command := args[0]
	fs := flag.NewFlagSet("shione-agent "+command, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	dataDir := fs.String("data-dir", envOr("SHIONE_DATA_DIR", "data"), "agent data directory")
	server := fs.String("server", os.Getenv("SHIONE_AGENT_SERVER"), "control service URL")
	code := fs.String("code", os.Getenv("SHIONE_AGENT_CODE"), "one-time enrollment code")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "shione-agent: unexpected argument %q\n", fs.Arg(0))
		fmt.Fprint(stderr, usage)
		return 2
	}
	if client == nil {
		client = &http.Client{}
	}
	opts := agent.Options{
		DataDir:       strings.TrimSpace(*dataDir),
		Server:        *server,
		Code:          *code,
		Log:           stderr,
		HTTPClient:    withBuildHeader(client),
		WorkerHandler: func(exec worker.Executor) http.Handler { return workerhttp.New(exec, "") },
	}
	var err error
	if command == "enroll" {
		if strings.TrimSpace(opts.Server) == "" || strings.TrimSpace(opts.Code) == "" {
			if st, _, loadErr := agent.LoadState(opts.DataDir); loadErr != nil || !st.Enrolled() {
				fmt.Fprint(stderr, usage)
				return 2
			}
		}
		_, err = agent.Enroll(ctx, opts)
	} else {
		err = agent.Run(ctx, opts)
	}
	var rejected *agent.RejectedError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &rejected), errors.Is(err, agent.ErrRevoked):
		fmt.Fprintf(stderr, "shione-agent: %v\n", err)
		return agent.ExitRevoked
	default:
		fmt.Fprintf(stderr, "shione-agent: %v\n", err)
		return 1
	}
}

// buildTransport marks every request of this agent (enrollment and the
// tunnel dial) as coming from the lightweight build, so the control service
// can tell it from agents still run by the main program.
type buildTransport struct{ base http.RoundTripper }

func (t buildTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set(workerhttp.AgentBuildHeader, workerhttp.AgentBuildLite)
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(req)
}

func withBuildHeader(client *http.Client) *http.Client {
	c := *client
	c.Transport = buildTransport{base: client.Transport}
	return &c
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func printVersion(w io.Writer) {
	info := map[string]any{
		"version":  buildinfo.Version,
		"build":    workerhttp.AgentBuildLite,
		"go":       runtime.Version(),
		"platform": runtime.GOOS + "/" + runtime.GOARCH,
		"kernel":   nodes.Version(),
		"engine":   engine.Version,
		"upstream": nodes.UpstreamModule + "@" + nodes.UpstreamVersion,
	}
	encoded, _ := json.MarshalIndent(info, "", "  ")
	fmt.Fprintln(w, string(encoded))
}
