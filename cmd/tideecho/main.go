// Command tideecho runs one TideEcho process. The role in the configuration
// file selects a control service, a test backend or a single-machine
// deployment. All behaviour lives in internal packages; this command only
// loads configuration, starts the process and handles shutdown.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/tideecho/tideecho/internal/agent"
	"github.com/tideecho/tideecho/internal/buildinfo"
	"github.com/tideecho/tideecho/internal/compat"
	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/integration"
	"github.com/tideecho/tideecho/internal/netinfo"
	"github.com/tideecho/tideecho/internal/nodes"
	"github.com/tideecho/tideecho/internal/worker"
	"golang.org/x/term"

	// Embedded zone data lets TZ work in minimal images without /usr/share/zoneinfo.
	_ "time/tzdata"
)

const agentUsage = `usage:
  shione agent enroll --server URL --code CODE [--data-dir DIR]
  shione agent run [--data-dir DIR] [--server URL --code CODE]

Environment: SHIONE_AGENT_SERVER, SHIONE_AGENT_CODE and SHIONE_DATA_DIR
provide the same values. Exit status 78 means the code or credential was
refused and the join command must be generated again.

Deprecated: use the lightweight shione-agent binary (release archive
shione-agent-<os>-<arch>) or the ghcr.io/sakullla/shione-agent image with the
same arguments; it keeps this data directory and credential.
`

// agentDeprecation is printed whenever the main program runs an agent.
const agentDeprecation = "shione agent: warning: running the agent from the main program is deprecated. " +
	"Use the lightweight shione-agent binary or the ghcr.io/sakullla/shione-agent image with the same arguments; " +
	"it reuses this data directory and credential without enrolling again.\n"

// configureTimezone applies TZ to time.Local on every platform (Windows and
// minimal images ignore or cannot resolve it otherwise). An unknown zone is
// reported and UTC is used instead of failing at startup.
func configureTimezone(tz string, warn io.Writer) {
	tz = strings.TrimPrefix(strings.TrimSpace(tz), ":")
	if tz == "" {
		return
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		fmt.Fprintf(warn, "tideecho: warning: TZ=%q is not a known time zone (%v); using UTC\n", tz, err)
		time.Local = time.UTC
		return
	}
	time.Local = loc
}

// checkGeo validates the country.mmdb and asn.mmdb files in dir, as the
// container build does for the databases it downloads.
func checkGeo(dir string, out, errOut io.Writer) error {
	m := netinfo.NewManager(netinfo.GeoConfig{
		BuiltinDir: dir,
		Logf:       func(format string, args ...any) { fmt.Fprintf(errOut, format+"\n", args...) },
	})
	var problems []string
	for _, st := range m.Status() {
		if st.Source == "" {
			reason := st.LoadError
			if reason == "" {
				reason = "file not found"
			}
			problems = append(problems, fmt.Sprintf("%s database in %s: %s", st.Kind, dir, reason))
			continue
		}
		fmt.Fprintf(out, "%s database ok: %s (%s, built %s)\n", st.Kind, st.Path, st.DatabaseType, st.BuiltAt.Format(time.DateOnly))
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// runAgent implements the reverse-connected backend subcommands and returns
// the process exit status.
func runAgent(args []string) int {
	if len(args) == 0 || (args[0] != "enroll" && args[0] != "run") {
		fmt.Fprint(os.Stderr, agentUsage)
		return 2
	}
	command := args[0]
	fmt.Fprint(os.Stderr, agentDeprecation)
	fs := flag.NewFlagSet("agent "+command, flag.ContinueOnError)
	fs.Usage = func() { fmt.Fprint(os.Stderr, agentUsage) }
	dataDir := fs.String("data-dir", envOr("SHIONE_DATA_DIR", "data"), "agent data directory")
	server := fs.String("server", os.Getenv("SHIONE_AGENT_SERVER"), "control service URL")
	code := fs.String("code", os.Getenv("SHIONE_AGENT_CODE"), "one-time enrollment code")
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	opts := agent.Options{
		DataDir:       strings.TrimSpace(*dataDir),
		Server:        *server,
		Code:          *code,
		Log:           os.Stderr,
		WorkerHandler: func(exec worker.Executor) http.Handler { return integration.NewWorkerServer(exec, "") },
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var err error
	if command == "enroll" {
		if strings.TrimSpace(opts.Server) == "" || strings.TrimSpace(opts.Code) == "" {
			if st, _, loadErr := agent.LoadState(opts.DataDir); loadErr != nil || !st.Enrolled() {
				fmt.Fprint(os.Stderr, agentUsage)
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
		fmt.Fprintf(os.Stderr, "shione agent: %v\n", err)
		return agent.ExitRevoked
	default:
		fmt.Fprintf(os.Stderr, "shione agent: %v\n", err)
		return 1
	}
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func main() {
	configureTimezone(os.Getenv("TZ"), os.Stderr)
	if len(os.Args) > 1 && os.Args[1] == "agent" {
		os.Exit(runAgent(os.Args[2:]))
	}
	configPath := flag.String("config", "", "path to the YAML configuration file")
	role := flag.String("role", "", "override the configured role: control, backend or standalone")
	check := flag.Bool("check-config", false, "validate the configuration and exit")
	checkSlaves := flag.Bool("check-slaves", false, "probe koipy forward slaves with a signed request and exit")
	version := flag.Bool("version", false, "print build and component information and exit")
	initAdmin := flag.String("init-admin", "", "create the first Web administrator locally and exit (password from terminal or stdin)")
	geoDir := flag.String("check-geo", "", "validate country.mmdb and asn.mmdb in the given directory and exit")
	flag.Parse()

	if *version {
		printVersion()
		return
	}
	if *geoDir != "" {
		if err := checkGeo(*geoDir, os.Stdout, os.Stderr); err != nil {
			fatalf("%v", err)
		}
		return
	}
	cfgPath := strings.TrimSpace(*configPath)
	if cfgPath == "" {
		if envCfg := strings.TrimSpace(os.Getenv("SHIONE_CONFIG")); envCfg != "" {
			if _, err := os.Stat(envCfg); err == nil {
				cfgPath = envCfg
			}
		}
	}
	var (
		cfg integration.Config
		err error
	)
	if cfgPath != "" {
		cfg, err = integration.LoadConfig(cfgPath)
		if err != nil {
			fatalf("%v", err)
		}
	} else {
		cfg = integration.DefaultConfig()
	}
	if err := cfg.ApplyEnv(); err != nil {
		fatalf("%v", err)
	}
	if *role != "" {
		cfg.Role = integration.Role(*role)
	}
	if err := cfg.Normalize(); err != nil {
		fatalf("%v", err)
	}
	if *check {
		fmt.Fprintf(os.Stdout, "configuration ok: %s\n", cfg.Summary())
		return
	}
	if *checkSlaves {
		if err := cfg.CheckSlaves(context.Background(), os.Stdout, 15*time.Second); err != nil {
			fatalf("%v", err)
		}
		return
	}
	if *initAdmin != "" {
		if err := createFirstAdmin(cfg, *initAdmin); err != nil {
			fatalf("%v", err)
		}
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	app, err := integration.Start(ctx, cfg)
	if err != nil {
		fatalf("%v", err)
	}
	defer func() {
		if err := app.Close(); err != nil {
			fmt.Fprintf(os.Stderr, "shutdown: %v\n", err)
		}
	}()

	fmt.Fprintf(os.Stdout, "TideEcho started: %s\n", app.Config().Summary())
	if url := app.ControlURL(); url != "" {
		fmt.Fprintf(os.Stdout, "control API: %s\n", url)
		if ctrl := app.Controller(); ctrl != nil {
			if needs, err := ctrl.NeedsSetup(ctx); err == nil && needs {
				fmt.Fprintf(os.Stdout, "first-run setup: open %s in your browser to create the administrator account\n", url)
			}
		}
	}
	if url := app.WorkerURL(); url != "" {
		fmt.Fprintf(os.Stdout, "test backend: %s\n", url)
	}
	if url := app.CompatWSURL(); url != "" {
		fmt.Fprintf(os.Stdout, "forward WSS: %s\n", url)
	}
	for _, rev := range app.CompatReverseStatuses() {
		fmt.Fprintf(os.Stdout, "reverse msr-v1 [%s]: %s\n", rev.ID, rev.URL)
	}

	<-ctx.Done()
	stop()
	if err := app.ServeErr(); err != nil {
		fmt.Fprintf(os.Stderr, "runtime error: %v\n", err)
		os.Exit(1)
	}
}

func createFirstAdmin(cfg integration.Config, username string) error {
	if cfg.Role == integration.RoleBackend {
		return fmt.Errorf("Web accounts belong to a control or standalone instance")
	}
	var password string
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stderr, "Web 管理员密码：")
		raw, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return err
		}
		password = string(raw)
	} else {
		reader := bufio.NewReader(os.Stdin)
		line, err := reader.ReadString('\n')
		if err != nil && len(line) == 0 {
			return fmt.Errorf("read password from stdin: %w", err)
		}
		password = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	}
	if err := os.MkdirAll(filepath.Dir(cfg.Control.DBPath), 0700); err != nil {
		return err
	}
	ctrl, err := control.New(control.Config{Path: cfg.Control.DBPath, Admins: cfg.Control.Admins})
	if err != nil {
		return err
	}
	defer ctrl.Close()
	admin, err := ctrl.BootstrapAccount(context.Background(), username, password)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stdout, "Web 管理员已创建：%s (%s)\n", admin.Username, admin.ID)
	return nil
}

func printVersion() {
	kernel := nodes.Version()
	info := map[string]any{
		"version":      buildinfo.Version,
		"go":           runtime.Version(),
		"platform":     runtime.GOOS + "/" + runtime.GOARCH,
		"cgo_enabled":  cgoEnabled(),
		"kernel":       kernel,
		"engine":       engine.Version,
		"compat":       compat.ReferenceMiaoSpeedVersion,
		"upstream":     nodes.UpstreamModule + "@" + nodes.UpstreamVersion,
		"capabilities": "control, backend, standalone, agent, substore, telegram, web, mini-app, forward-wss-miaospeed, reverse-msr-v1",
	}
	encoded, _ := json.MarshalIndent(info, "", "  ")
	fmt.Fprintln(os.Stdout, string(encoded))
}

// cgoEnabled reports the CGO_ENABLED setting the binary was built with. The
// product uses pure-Go SQLite, so the default build does not require cgo.
func cgoEnabled() bool {
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "CGO_ENABLED" {
				return setting.Value == "1"
			}
		}
	}
	return false
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "tideecho: "+format+"\n", args...)
	os.Exit(2)
}
