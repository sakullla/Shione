// Command tideecho runs one TideEcho process. The role in the configuration
// file selects a control service, a test backend or a single-machine
// deployment. All behaviour lives in internal packages; this command only
// loads configuration, starts the process and handles shutdown.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"syscall"

	"github.com/tideecho/tideecho/internal/compat"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/integration"
	"github.com/tideecho/tideecho/internal/nodes"
)

func main() {
	configPath := flag.String("config", "", "path to the YAML configuration file")
	role := flag.String("role", "", "override the configured role: control, backend or standalone")
	check := flag.Bool("check-config", false, "validate the configuration and exit")
	version := flag.Bool("version", false, "print build and component information and exit")
	flag.Parse()

	if *version {
		printVersion()
		return
	}
	if *configPath == "" {
		fatalf("--config is required")
	}
	cfg, err := integration.LoadConfig(*configPath)
	if err != nil {
		fatalf("%v", err)
	}
	if *role != "" {
		cfg.Role = integration.Role(*role)
		if err := cfg.Normalize(); err != nil {
			fatalf("%v", err)
		}
	}
	if *check {
		fmt.Fprintf(os.Stdout, "configuration ok: %s\n", cfg.Summary())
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

func printVersion() {
	kernel := nodes.Version()
	info := map[string]any{
		"go":           runtime.Version(),
		"platform":     runtime.GOOS + "/" + runtime.GOARCH,
		"cgo_enabled":  cgoEnabled(),
		"kernel":       kernel,
		"engine":       engine.Version,
		"compat":       compat.ReferenceMiaoSpeedVersion,
		"upstream":     nodes.UpstreamModule + "@" + nodes.UpstreamVersion,
		"capabilities": "control, backend, standalone, substore, telegram, forward-wss-miaospeed",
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
