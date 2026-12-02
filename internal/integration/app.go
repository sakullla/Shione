package integration

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/tideecho/tideecho/internal/compat"
	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/telegram"
	"github.com/tideecho/tideecho/internal/web"
	"github.com/tideecho/tideecho/internal/worker"
)

// App is a running TideEcho process. Which components exist depends on the
// configured role; accessors return empty values for disabled components.
type App struct {
	cfg Config

	ctrl *control.Controller
	bot  *telegram.Bot

	remoteTokens map[string]string
	slaves       map[string]*compat.SlaveClient

	servers []*managedServer

	controlServer  *managedServer
	workerServer   *managedServer
	workerExecutor *worker.LocalExecutor
	compatServer   *managedServer

	cancel   context.CancelFunc
	wg       sync.WaitGroup
	closeOne sync.Once
	closeErr error

	errMu    sync.Mutex
	serveErr error
}

// managedServer is one HTTP listener together with its public base URL.
type managedServer struct {
	srv *http.Server
	ln  net.Listener
	// url is scheme://host:port with the actual bound address.
	url string
}

// Start normalizes the configuration and starts every component for its role.
// The returned App must be closed. Context cancellation stops background
// Telegram polling; Close performs the remaining shutdown.
func Start(ctx context.Context, cfg Config) (*App, error) {
	if err := cfg.Normalize(); err != nil {
		return nil, err
	}
	runCtx, cancel := context.WithCancel(ctx)
	app := &App{cfg: cfg, cancel: cancel, remoteTokens: map[string]string{}}
	for _, backend := range cfg.Backends {
		if strings.TrimSpace(backend.Token) != "" {
			app.remoteTokens[backend.ID] = backend.Token
		}
	}
	var err error
	switch cfg.Role {
	case RoleControl:
		err = app.startControl(runCtx, false)
	case RoleStandalone:
		err = app.startControl(runCtx, true)
	case RoleBackend:
		err = app.startBackend(runCtx)
	default:
		err = fmt.Errorf("integration: unknown role %q", cfg.Role)
	}
	if err != nil {
		_ = app.Close()
		return nil, err
	}
	return app, nil
}

func (a *App) startControl(ctx context.Context, registerLocal bool) error {
	a.slaves = make(map[string]*compat.SlaveClient)
	slaveItems := make(map[string]func(string) bool)
	invoker, _, _ := strings.Cut(a.cfg.Telegram.Token, ":")
	for _, s := range a.cfg.slaves {
		id := "koipy-" + s.ID
		client, err := compat.NewSlaveClient(s, invoker)
		if err != nil {
			return fmt.Errorf("initialize imported slave %s: %w", id, err)
		}
		a.slaves[id] = client
		slaveItems[id] = client.Supports
		if s.Reverse {
			var tlsSettings TLS
			if s.ReverseTLS {
				tlsSettings = TLS{CertFile: s.ReverseCert, KeyFile: s.ReverseKey}
			}
			if _, err = a.serve("reverse "+id, s.Listen, tlsSettings, client.ReverseHandler(ctx)); err != nil {
				return err
			}
		}
	}
	if dir := filepath.Dir(a.cfg.Control.DBPath); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("create database directory: %w", err)
		}
	}
	ctrl, err := control.New(control.Config{
		Path:          a.cfg.Control.DBPath,
		SubStore:      a.cfg.substoreConfig(),
		Admins:        a.cfg.Control.Admins,
		AutoDispatch:  *a.cfg.Control.AutoDispatch,
		DeferStart:    true,
		TaskTimeout:   time.Duration(a.cfg.Control.TaskTimeoutSeconds) * time.Second,
		MaxAttempts:   a.cfg.Control.MaxAttempts,
		ExecutorFor:   a.executorFor,
		SlaveSupports: slaveItems,
		InternalToken: a.cfg.Control.InternalToken,
	})
	if err != nil {
		return fmt.Errorf("open control service: %w", err)
	}
	a.ctrl = ctrl
	if err := a.bootstrap(ctx, registerLocal); err != nil {
		return err
	}
	api := http.NewServeMux()
	if strings.TrimSpace(a.cfg.Telegram.Token) != "" {
		if err := a.startTelegram(ctx); err != nil {
			return err
		}
		api.Handle("/v1/telegram/launch/", a.bot.LaunchHandler(ctrl.HTTPAuthenticator(a.authenticate)))
	}
	api.Handle("/", NewControlHandler(ctrl, a.authenticate))
	server, err := a.serve("control", a.cfg.Control.Listen, a.cfg.Control.TLS,
		web.NewHandler(ctrl, a.cfg.Telegram.Token, api))
	if err != nil {
		return err
	}
	a.controlServer = server
	if *a.cfg.Control.AutoDispatch {
		ctrl.Start()
	}
	if a.cfg.Compat.Enabled {
		if err := a.startCompat(); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) startBackend(ctx context.Context) error {
	targets, err := a.cfg.targetsOrDefault(a.cfg.Backend.Targets)
	if err != nil {
		return err
	}
	executor := worker.NewLocalExecutor(worker.LocalOptions{
		StateDir:           filepath.Join(a.cfg.DataDir, "worker-state"),
		BackendID:          a.cfg.Backend.ID,
		Targets:            targets,
		MaxConcurrentNodes: a.cfg.Backend.MaxConcurrentNodes,
	})
	a.workerExecutor = executor
	if _, err := executor.Capabilities(ctx); err != nil {
		return fmt.Errorf("open worker journal: %w", err)
	}
	if strings.TrimSpace(a.cfg.Backend.Listen) != "" {
		server, err := a.serve("worker", a.cfg.Backend.Listen, a.cfg.Backend.TLS,
			NewWorkerServer(executor, a.cfg.Backend.Token))
		if err != nil {
			return err
		}
		a.workerServer = server
	}
	if a.cfg.Compat.Enabled {
		if err := a.startCompat(); err != nil {
			return err
		}
	}
	if len(a.servers) == 0 {
		return errors.New("backend role started no listener")
	}
	return nil
}

func (a *App) startTelegram(ctx context.Context) error {
	client := telegram.NewClient(a.cfg.Telegram.Token, nil)
	client.UploadKiBPerSecond = a.cfg.Telegram.UploadKiBPerSecond
	if strings.TrimSpace(a.cfg.Telegram.BaseURL) != "" {
		client.BaseURL = strings.TrimSpace(a.cfg.Telegram.BaseURL)
	}
	if strings.TrimSpace(a.cfg.Telegram.FileBaseURL) != "" {
		client.FileBaseURL = strings.TrimSpace(a.cfg.Telegram.FileBaseURL)
	}
	bot, err := telegram.New(telegram.Config{
		Controller:        a.ctrl,
		Username:          a.cfg.Telegram.Username,
		MiniAppName:       a.cfg.Telegram.MiniAppName,
		Client:            client,
		PollTimeout:       time.Duration(a.cfg.Telegram.PollTimeoutSeconds) * time.Second,
		PollInterval:      time.Duration(a.cfg.Telegram.PollIntervalSeconds) * time.Second,
		PageSize:          a.cfg.Telegram.PageSize,
		DisableAutoReport: a.cfg.Telegram.DisableAutoReport,
	})
	if err != nil {
		return fmt.Errorf("start telegram bot: %w", err)
	}
	a.bot = bot
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		if err := bot.Run(ctx); err != nil {
			a.setServeErr(fmt.Errorf("telegram polling: %w", err))
		}
	}()
	return nil
}

func (a *App) startCompat() error {
	targets, err := a.cfg.compatTargets()
	if err != nil {
		return err
	}
	executor := compat.NewEngineExecutor(compat.EngineExecutorOptions{
		BackendID: a.cfg.Compat.BackendID,
		Paths:     worker.NewKernelPathFactory(),
		Targets:   targets,
		BaseURL:   a.cfg.Compat.BaseURL,
	})
	compatServer, err := compat.NewServer(compat.Config{
		Token:         a.cfg.Compat.Token,
		BuildToken:    a.cfg.Compat.BuildToken,
		Path:          a.cfg.Compat.Path,
		UploadEnabled: a.cfg.Compat.UploadEnabled,
		Version:       a.cfg.Compat.Version,
		BackendID:     a.cfg.Compat.BackendID,
		Executor:      executor,
	})
	if err != nil {
		return fmt.Errorf("configure compat server: %w", err)
	}
	server, err := a.serve("compat", a.cfg.Compat.Listen, a.cfg.Compat.TLS, compatServer.Handler())
	if err != nil {
		return err
	}
	a.compatServer = server
	return nil
}

func (a *App) bootstrap(ctx context.Context, registerLocal bool) error {
	var actor string
	for _, id := range a.cfg.Control.Admins {
		if role, err := a.ctrl.Role(ctx, id); err == nil && role == control.RoleAdmin {
			actor = id
			break
		}
	}
	if actor == "" {
		var err error
		actor, err = a.ctrl.BootstrapAdministrator(ctx)
		if err != nil {
			return fmt.Errorf("resolve startup administrator (use -config <file> -init-admin <name> for a new instance): %w", err)
		}
	}
	for _, user := range a.cfg.Users {
		role := control.RoleUser
		if user.Admin {
			role = control.RoleAdmin
		}
		name := strings.TrimSpace(user.Name)
		if name == "" {
			name = user.ID
		}
		if err := a.ctrl.SeedConfiguredUser(ctx, control.UserInput{ID: user.ID, Name: name, Role: role}, user.Grant); err != nil {
			return fmt.Errorf("seed configured user %q: %w", user.ID, err)
		}
	}
	hasLocal := false
	for _, backend := range a.cfg.Backends {
		if model.BackendKind(backend.Kind) == model.BackendLocal {
			hasLocal = true
		}
		if err := a.registerBackend(ctx, actor, backend); err != nil {
			return err
		}
	}
	if registerLocal && !hasLocal {
		// A standalone deployment always owns one in-process test backend.
		auto := Backend{
			ID:                 a.cfg.Backend.ID,
			Name:               "local",
			Kind:               string(model.BackendLocal),
			State:              string(model.BackendOnline),
			MaxConcurrentNodes: a.cfg.Backend.MaxConcurrentNodes,
		}
		if err := a.registerBackend(ctx, actor, auto); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) registerBackend(ctx context.Context, actor string, backend Backend) error {
	targets, err := a.cfg.targetsOrDefault(backend.Targets)
	if err != nil {
		return fmt.Errorf("backend %q: %w", backend.ID, err)
	}
	name := strings.TrimSpace(backend.Name)
	if name == "" {
		name = backend.ID
	}
	state := model.BackendState(backend.State)
	if state == "" {
		state = model.BackendOnline
	}
	if _, err := a.ctrl.RegisterBackend(ctx, actor, control.BackendInput{
		ID:                 backend.ID,
		Name:               name,
		Kind:               model.BackendKind(backend.Kind),
		Address:            backend.Address,
		State:              state,
		Targets:            targets,
		BaseURL:            backend.BaseURL,
		MaxConcurrentNodes: backend.MaxConcurrentNodes,
	}); err != nil {
		return fmt.Errorf("register backend %q: %w", backend.ID, err)
	}
	return nil
}

// executorFor mirrors the control defaults for local backends and adds the
// configured bearer token, task-scoped timeout and base URL for remote ones.
func (a *App) executorFor(backend control.Backend) (worker.Executor, error) {
	switch backend.Kind {
	case model.BackendMiaoSpeed:
		client := a.slaves[backend.ID]
		if client == nil {
			return nil, fmt.Errorf("slave %q missing from koipy_config", backend.ID)
		}
		return client, nil
	case model.BackendLocal:
		return worker.NewLocalExecutor(worker.LocalOptions{
			StateDir:           filepath.Join(a.cfg.DataDir, "worker-state"),
			BackendID:          backend.ID,
			Targets:            backend.Targets,
			BaseURL:            backend.BaseURL,
			MaxConcurrentNodes: backend.MaxConcurrentNodes,
		}), nil
	case model.BackendRemote:
		return worker.NewRemoteExecutor(worker.RemoteOptions{
			BackendID: backend.ID,
			Endpoint:  backend.Address,
			Token:     a.remoteTokens[backend.ID],
			Timeout:   time.Duration(a.cfg.Control.TaskTimeoutSeconds) * time.Second,
		}), nil
	default:
		return nil, fmt.Errorf("backend %q has unknown kind %q", backend.ID, backend.Kind)
	}
}

// authenticate resolves the API caller. Bearer tokens are compared in constant
// time; header mode trusts a reverse proxy supplied identity and is documented
// as safe only behind a trusted front end.
func (a *App) authenticate(r *http.Request) (string, bool) {
	switch a.cfg.Control.APIAuth.Mode {
	case "bearer":
		token := strings.TrimSpace(r.Header.Get("Authorization"))
		if strings.HasPrefix(strings.ToLower(token), "bearer ") {
			token = strings.TrimSpace(token[len("Bearer "):])
		}
		if token == "" {
			token = strings.TrimSpace(r.Header.Get("X-TideEcho-Token"))
		}
		if token == "" {
			return "", false
		}
		for candidate, user := range a.cfg.Control.APIAuth.Tokens {
			if subtle.ConstantTimeCompare([]byte(token), []byte(candidate)) == 1 {
				return user, true
			}
		}
		return "", false
	case "header":
		id := strings.TrimSpace(r.Header.Get(a.cfg.Control.APIAuth.Header))
		return id, id != ""
	default:
		return "", false
	}
}

func (a *App) serve(name, addr string, tlsConfig TLS, handler http.Handler) (*managedServer, error) {
	ln, scheme, err := listen(addr, tlsConfig)
	if err != nil {
		return nil, fmt.Errorf("%s listener: %w", name, err)
	}
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	managed := &managedServer{srv: server, ln: ln, url: scheme + "://" + ln.Addr().String()}
	a.servers = append(a.servers, managed)
	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		if err := server.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			a.setServeErr(fmt.Errorf("%s listener stopped: %w", name, err))
		}
	}()
	return managed, nil
}

func listen(addr string, tlsConfig TLS) (net.Listener, string, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, "", err
	}
	if !tlsConfig.Enabled() {
		return ln, "http", nil
	}
	certificate, err := tls.LoadX509KeyPair(tlsConfig.CertFile, tlsConfig.KeyFile)
	if err != nil {
		_ = ln.Close()
		return nil, "", fmt.Errorf("load certificate: %w", err)
	}
	return tls.NewListener(ln, &tls.Config{
		Certificates: []tls.Certificate{certificate},
		MinVersion:   tls.VersionTLS12,
	}), "https", nil
}

func (a *App) setServeErr(err error) {
	if err == nil {
		return
	}
	a.errMu.Lock()
	defer a.errMu.Unlock()
	if a.serveErr == nil {
		a.serveErr = err
	}
}

// ServeErr returns the first unexpected listener or polling error, if any.
func (a *App) ServeErr() error {
	a.errMu.Lock()
	defer a.errMu.Unlock()
	return a.serveErr
}

// Close stops Telegram polling and the listeners, then closes the control
// database. It is idempotent.
func (a *App) Close() error {
	a.closeOne.Do(func() {
		if a.cancel != nil {
			a.cancel()
		}
		if a.bot != nil {
			a.bot.Close()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, server := range a.servers {
			_ = server.srv.Shutdown(ctx)
		}
		a.wg.Wait()
		if a.workerExecutor != nil {
			a.closeErr = a.workerExecutor.Close()
		}
		if a.ctrl != nil {
			a.closeErr = errors.Join(a.closeErr, a.ctrl.Close())
		}
	})
	return a.closeErr
}

// Config returns the normalized configuration in use.
func (a *App) Config() Config { return a.cfg }

// Controller returns the control service, or nil for a backend-only process.
func (a *App) Controller() *control.Controller { return a.ctrl }

// Bot returns the Telegram bot, or nil when Telegram is disabled.
func (a *App) Bot() *telegram.Bot { return a.bot }

// ControlURL is the JSON API base URL, or "" when the role has no control
// listener.
func (a *App) ControlURL() string {
	if a.controlServer == nil {
		return ""
	}
	return a.controlServer.url
}

// WorkerURL is the test backend HTTP base URL, or "" for local-only roles.
func (a *App) WorkerURL() string {
	if a.workerServer == nil {
		return ""
	}
	return a.workerServer.url
}

// CompatURL is the forward WSS compatibility HTTP base URL, or "" when compat
// is disabled.
func (a *App) CompatURL() string {
	if a.compatServer == nil {
		return ""
	}
	return a.compatServer.url
}

// CompatWSURL is the WebSocket URL an original client uses. It maps https to
// wss and http to ws.
func (a *App) CompatWSURL() string {
	base := a.CompatURL()
	if base == "" {
		return ""
	}
	path := a.cfg.Compat.Path
	if path == "" {
		path = "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return strings.Replace(strings.Replace(base, "https://", "wss://", 1), "http://", "ws://", 1) + path
}

// compatTargets resolves the detection endpoints for the compatibility
// executor: an explicit compat block wins, then the backend block (backend
// role), then the deployment-wide targets.
func (c Config) compatTargets() ([]engine.Target, error) {
	if len(c.Compat.Targets) > 0 {
		return c.buildTargets(c.Compat.Targets)
	}
	if c.Role == RoleBackend {
		return c.targetsOrDefault(c.Backend.Targets)
	}
	return c.targetsOrDefault(nil)
}
