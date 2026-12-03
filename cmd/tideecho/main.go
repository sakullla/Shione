// Command tideecho runs one TideEcho process. The role in the configuration
// file selects a control service, a test backend or a single-machine
// deployment. All behaviour lives in internal packages; this command only
// loads configuration, starts the process and handles shutdown.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/tideecho/tideecho/internal/buildinfo"
	"github.com/tideecho/tideecho/internal/compat"
	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/integration"
	"github.com/tideecho/tideecho/internal/nodes"
	"golang.org/x/term"
)

func main() {
	configPath := flag.String("config", "", "path to the YAML configuration file")
	role := flag.String("role", "", "override the configured role: control, backend or standalone")
	check := flag.Bool("check-config", false, "validate the configuration and exit")
	checkSlaves := flag.Bool("check-slaves", false, "probe koipy forward slaves with a signed request and exit")
	version := flag.Bool("version", false, "print build and component information and exit")
	initAdmin := flag.String("init-admin", "", "create the first Web administrator locally and exit (password from terminal or stdin)")
	flag.Parse()

	if *version {
		printVersion()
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
		"capabilities": "control, backend, standalone, substore, telegram, web, mini-app, forward-wss-miaospeed",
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
