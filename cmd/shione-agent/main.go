// Command shione-agent is the lightweight reverse-connected test backend. It
// runs the same agent as "shione agent" (enrollment, tunnel, worker protocol,
// data directory and credential format are unchanged) and can also connect
// outbound via the MiaoSpeed msr-v1 reverse protocol, linking only the worker
// and compat protocol layers: no control service, Web UI, report renderer or
// Telegram bot, and it needs no Chromium, fonts or geo databases.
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
	"strconv"
	"strings"
	"syscall"

	"github.com/tideecho/tideecho/internal/agent"
	"github.com/tideecho/tideecho/internal/buildinfo"
	"github.com/tideecho/tideecho/internal/compat"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/nodes"
	"github.com/tideecho/tideecho/internal/worker"
	"github.com/tideecho/tideecho/internal/workerhttp"

	// Zone data for TZ in the minimal image.
	_ "time/tzdata"
)

const usage = `usage:
  shione-agent enroll --server URL --code CODE [--data-dir DIR]
  shione-agent run [--data-dir DIR] [--server URL --code CODE] [--miaospeed-connect URL --miaospeed-token TOKEN ...]
  shione-agent -version

Environment: SHIONE_AGENT_SERVER, SHIONE_AGENT_CODE and SHIONE_DATA_DIR
configure the Shione control tunnel. SHIONE_MIAOSPEED_CONNECT,
SHIONE_MIAOSPEED_TOKEN, SHIONE_MIAOSPEED_BUILD_TOKEN, SHIONE_MIAOSPEED_UPLOAD,
SHIONE_MIAOSPEED_SKIP_VERIFY and SHIONE_MIAOSPEED_CONCURRENCY configure
outbound MiaoSpeed msr-v1 reverse mode (standalone or alongside the Shione
agent tunnel). The data directory and agent.json of an agent started with
"shione agent" can be used unchanged. Exit status 78 means the code or
credential was refused and the join command must be generated again.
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
	return runWithCompatExecutor(ctx, args, stdout, stderr, client, nil)
}

func runWithCompatExecutor(ctx context.Context, args []string, stdout, stderr io.Writer, client *http.Client, compatExec compat.Executor) int {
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

	var (
		miaoConnect       *string
		miaoToken         *string
		miaoBuildToken    *string
		miaoUpload        *bool
		miaoSkipVerify    *bool
		miaoConcurrency   *int
		envConcurrencyErr error
	)
	if command == "run" {
		defaultConcurrency := 1
		if raw := strings.TrimSpace(os.Getenv("SHIONE_MIAOSPEED_CONCURRENCY")); raw != "" {
			n, convErr := strconv.Atoi(raw)
			if convErr != nil || n < 1 {
				envConcurrencyErr = errors.New("SHIONE_MIAOSPEED_CONCURRENCY must be a positive integer")
			} else {
				defaultConcurrency = n
			}
		}
		miaoConnect = fs.String("miaospeed-connect", os.Getenv("SHIONE_MIAOSPEED_CONNECT"), "upstream MiaoSpeed msr-v1 reverse WebSocket URL")
		miaoToken = fs.String("miaospeed-token", os.Getenv("SHIONE_MIAOSPEED_TOKEN"), "shared MiaoSpeed token for outbound reverse mode")
		miaoBuildToken = fs.String("miaospeed-build-token", os.Getenv("SHIONE_MIAOSPEED_BUILD_TOKEN"), "optional MiaoSpeed build token for outbound reverse mode")
		miaoUpload = fs.Bool("miaospeed-upload", envBool("SHIONE_MIAOSPEED_UPLOAD"), "enable upload speed matrices in MiaoSpeed reverse mode")
		miaoSkipVerify = fs.Bool("miaospeed-skip-verify", envBool("SHIONE_MIAOSPEED_SKIP_VERIFY"), "skip TLS verification for MiaoSpeed reverse wss:// endpoint")
		miaoConcurrency = fs.Int("miaospeed-concurrency", defaultConcurrency, "max concurrent nodes per task in MiaoSpeed reverse mode")
	}

	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "shione-agent: unexpected argument %q\n", fs.Arg(0))
		fmt.Fprint(stderr, usage)
		return 2
	}

	rawClient := client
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

	if command == "enroll" {
		if strings.TrimSpace(opts.Server) == "" || strings.TrimSpace(opts.Code) == "" {
			if st, _, loadErr := agent.LoadState(opts.DataDir); loadErr != nil || !st.Enrolled() {
				fmt.Fprint(stderr, usage)
				return 2
			}
		}
		_, err := agent.Enroll(ctx, opts)
		return agentExitCode(err, stderr)
	}

	var revClient *compat.ReverseClient
	connectURL := strings.TrimSpace(*miaoConnect)
	if connectURL != "" {
		concurrencyExplicit := false
		fs.Visit(func(f *flag.Flag) {
			if f.Name == "miaospeed-concurrency" {
				concurrencyExplicit = true
			}
		})
		if !concurrencyExplicit && envConcurrencyErr != nil {
			fmt.Fprintf(stderr, "shione-agent: %v\n", envConcurrencyErr)
			return 2
		}
		if strings.TrimSpace(*miaoToken) == "" {
			fmt.Fprintln(stderr, "shione-agent: --miaospeed-token (or SHIONE_MIAOSPEED_TOKEN) is required with --miaospeed-connect")
			return 2
		}
		if *miaoConcurrency <= 0 {
			fmt.Fprintln(stderr, "shione-agent: --miaospeed-concurrency must be at least 1")
			return 2
		}
		backendID := "shione-agent"
		if st, ok, loadErr := agent.LoadState(opts.DataDir); loadErr == nil && ok && strings.TrimSpace(st.BackendID) != "" {
			backendID = strings.TrimSpace(st.BackendID)
		} else if host, herr := os.Hostname(); herr == nil && strings.TrimSpace(host) != "" {
			backendID = strings.TrimSpace(host)
		}
		exec := compatExec
		if exec == nil {
			exec = compat.NewEngineExecutor(compat.EngineExecutorOptions{
				BackendID: backendID,
				Paths:     worker.NewKernelPathFactory(),
			})
		}
		var revErr error
		revClient, revErr = compat.NewReverseClient(compat.ReverseClientConfig{
			ID:                 backendID,
			URL:                connectURL,
			Token:              strings.TrimSpace(*miaoToken),
			BuildToken:         strings.TrimSpace(*miaoBuildToken),
			SkipCertVerify:     *miaoSkipVerify,
			UploadEnabled:      *miaoUpload,
			MaxConcurrentNodes: *miaoConcurrency,
			Version:            compat.ReferenceMiaoSpeedVersion + "-shione-agent",
			BackendID:          backendID,
			Executor:           exec,
			HTTPClient:         rawClient,
		})
		if revErr != nil {
			fmt.Fprintf(stderr, "shione-agent: %v\n", revErr)
			return 2
		}
	}

	hasAgentConfig := strings.TrimSpace(opts.Server) != "" || strings.TrimSpace(opts.Code) != ""
	if !hasAgentConfig {
		if st, ok, loadErr := agent.LoadState(opts.DataDir); loadErr == nil && ok && st.Enrolled() {
			hasAgentConfig = true
		}
	}

	if revClient != nil {
		fmt.Fprintf(stderr, "shione-agent: connecting outbound MiaoSpeed reverse msr-v1 to %s (concurrency=%d, upload=%v)\n",
			revClient.Status().URL, *miaoConcurrency, *miaoUpload)
		revClient.Start(ctx)
		defer func() { _ = revClient.Close() }()
		if !hasAgentConfig {
			<-ctx.Done()
			return 0
		}
	}

	err := agent.Run(ctx, opts)
	return agentExitCode(err, stderr)
}

func agentExitCode(err error, stderr io.Writer) int {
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

func envBool(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func printVersion(w io.Writer) {
	info := map[string]any{
		"version":  buildinfo.Version,
		"build":    workerhttp.AgentBuildLite,
		"go":       runtime.Version(),
		"platform": runtime.GOOS + "/" + runtime.GOARCH,
		"kernel":   nodes.Version(),
		"engine":   engine.Version,
		"compat":   compat.ReferenceMiaoSpeedVersion,
		"upstream": nodes.UpstreamModule + "@" + nodes.UpstreamVersion,
	}
	encoded, _ := json.MarshalIndent(info, "", "  ")
	fmt.Fprintln(w, string(encoded))
}
