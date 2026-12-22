package integration

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/compat"
	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/telegram"
	"github.com/tideecho/tideecho/internal/worker"
)

func (a *App) applyStoredSettings(ctx context.Context) error {
	// 1. Sub-Store override
	if sub, ok, err := a.ctrl.LoadStoredSubStore(ctx); err == nil && ok {
		if strings.TrimSpace(sub.BaseURL) == "" {
			a.ctrl.SetSubStoreConfig(nil)
		} else {
			a.ctrl.SetSubStoreConfig(&importer.SubStoreConfig{
				BaseURL:          sub.BaseURL,
				Target:           sub.Target,
				SubscriptionName: sub.SubscriptionName,
				ConvertContent:   sub.ConvertContent,
				Timeout:          time.Duration(max(1, sub.TimeoutSeconds)) * time.Second,
			})
		}
	}
	// 2. Remote backend tokens
	if tokens, err := a.ctrl.LoadStoredRemoteTokens(ctx); err == nil && len(tokens) > 0 {
		a.ApplyRemoteTokens(tokens)
	}
	// 3. Telegram override (or YAML baseline) — applied before Koipy slaves so
	// activeTelegramToken and MiaoSpeed invoker IDs reflect stored Telegram settings.
	tgCfg := a.DefaultTelegram()
	if stored, ok, err := a.ctrl.LoadStoredTelegram(ctx); err == nil && ok {
		tgCfg = stored
	}
	a.setTelegramTokenAndRefreshSlaves(tgCfg.Token)
	if strings.TrimSpace(tgCfg.Token) != "" {
		if err := a.ApplyTelegram(ctx, tgCfg); err != nil {
			// Don't fail startup if a Web-saved token became invalid; record the error for Web Settings.
			if a.cfg.Telegram.Token != "" && tgCfg.Token == a.cfg.Telegram.Token {
				return err
			}
		}
	}
	// 4. Web-managed Koipy (MiaoSpeed) slaves
	if slaves, err := a.ctrl.LoadStoredKoipySlaves(ctx); err == nil && len(slaves) > 0 {
		if err := a.ApplyKoipySlaves(slaves); err != nil {
			return err
		}
	}
	// 5. Compat override (or YAML baseline)
	compCfg := a.DefaultCompat()
	if stored, ok, err := a.ctrl.LoadStoredCompat(ctx); err == nil && ok {
		compCfg = stored
	}
	if compCfg.Enabled || hasEnabledControlReverseTargets(compCfg.ReverseTargets) {
		if err := a.ApplyCompat(ctx, compCfg); err != nil {
			if (a.cfg.Compat.Enabled && compCfg.Listen == a.cfg.Compat.Listen) || a.cfg.Compat.hasEnabledReverseTargets() {
				return err
			}
		}
	}
	return nil
}

func hasEnabledControlReverseTargets(targets []control.CompatReverseTarget) bool {
	for _, t := range targets {
		if t.Enabled {
			return true
		}
	}
	return false
}

// DefaultTelegram returns the startup YAML Telegram baseline.
func (a *App) DefaultTelegram() control.TelegramSettings {
	return control.TelegramSettings{
		Token:              a.cfg.Telegram.Token,
		Username:           a.cfg.Telegram.Username,
		MiniAppName:        a.cfg.Telegram.MiniAppName,
		BaseURL:            a.cfg.Telegram.BaseURL,
		FileBaseURL:        a.cfg.Telegram.FileBaseURL,
		PageSize:           a.cfg.Telegram.PageSize,
		UploadKiBPerSecond: a.cfg.Telegram.UploadKiBPerSecond,
		DisableAutoReport:  a.cfg.Telegram.DisableAutoReport,
	}
}

// DefaultCompat returns the startup YAML Compat baseline.
func (a *App) DefaultCompat() control.CompatSettings {
	var revTargets []control.CompatReverseTarget
	if len(a.cfg.Compat.ReverseTargets) > 0 {
		revTargets = make([]control.CompatReverseTarget, 0, len(a.cfg.Compat.ReverseTargets))
		for _, rt := range a.cfg.Compat.ReverseTargets {
			revTargets = append(revTargets, control.CompatReverseTarget{
				ID:                 rt.ID,
				URL:                rt.URL,
				Token:              rt.Token,
				BuildToken:         rt.BuildToken,
				SkipCertVerify:     rt.SkipCertVerify,
				CAFile:             rt.CAFile,
				CAPEM:              rt.CAPEM,
				UploadEnabled:      rt.UploadEnabled,
				MaxConcurrentNodes: rt.MaxConcurrentNodes,
				PoolSize:           rt.PoolSize,
				BackendID:          rt.BackendID,
				Version:            rt.Version,
				Enabled:            rt.isEnabled(),
			})
		}
	}
	return control.CompatSettings{
		Enabled:            a.cfg.Compat.Enabled,
		Listen:             a.cfg.Compat.Listen,
		Path:               a.cfg.Compat.Path,
		Token:              a.cfg.Compat.Token,
		BuildToken:         a.cfg.Compat.BuildToken,
		UploadEnabled:      a.cfg.Compat.UploadEnabled,
		MaxConcurrentNodes: a.cfg.Compat.MaxConcurrentNodes,
		BackendID:          a.cfg.Compat.BackendID,
		Version:            a.cfg.Compat.Version,
		ReverseTargets:     revTargets,
	}
}

func (a *App) activeTelegramToken() string {
	a.rtMu.Lock()
	defer a.rtMu.Unlock()
	return a.telegramToken
}

func (a *App) activeBot() *telegram.Bot {
	a.rtMu.Lock()
	defer a.rtMu.Unlock()
	return a.bot
}

// ApplyRemoteTokens merges Web-saved remote worker bearer tokens live.
func (a *App) ApplyRemoteTokens(tokens map[string]string) {
	a.rtMu.Lock()
	defer a.rtMu.Unlock()
	merged := map[string]string{}
	for _, b := range a.cfg.Backends {
		if strings.TrimSpace(b.Token) != "" {
			merged[b.ID] = b.Token
		}
	}
	for k, v := range tokens {
		if strings.TrimSpace(v) != "" {
			merged[k] = v
		}
	}
	a.remoteTokens = merged
}

func (a *App) remoteToken(id string) string {
	a.rtMu.Lock()
	defer a.rtMu.Unlock()
	return a.remoteTokens[id]
}

// slaveExecutor delegates managed execution and probing to a live
// compat.SlaveClient without exposing Close() to Controller's executor cache,
// since App owns SlaveClient lifecycle across hot reloads and shutdown.
type slaveExecutor struct {
	client           *compat.SlaveClient
	refreshSpeedURLs func()
}

var _ worker.ManagedExecutor = slaveExecutor{}

func (e slaveExecutor) syncFallbackSpeedURLs() {
	if e.refreshSpeedURLs != nil {
		e.refreshSpeedURLs()
	}
}

func (e slaveExecutor) Capabilities(ctx context.Context) (worker.Capabilities, error) {
	return e.client.Capabilities(ctx)
}

func (e slaveExecutor) Start(ctx context.Context, req worker.ExecRequest) (worker.ExecStatus, error) {
	e.syncFallbackSpeedURLs()
	return e.client.Start(ctx, req)
}

func (e slaveExecutor) Run(ctx context.Context, req worker.ExecRequest) (worker.ExecResult, error) {
	e.syncFallbackSpeedURLs()
	return e.client.Run(ctx, req)
}

func (e slaveExecutor) Status(ctx context.Context, taskID, backendID string, attempt int) (worker.ExecStatus, error) {
	return e.client.Status(ctx, taskID, backendID, attempt)
}

func (e slaveExecutor) Cancel(ctx context.Context, taskID, backendID string, attempt int) (worker.ExecStatus, error) {
	return e.client.Cancel(ctx, taskID, backendID, attempt)
}

func (e slaveExecutor) Probe(ctx context.Context) error {
	e.syncFallbackSpeedURLs()
	return e.client.Probe(ctx)
}

func (e slaveExecutor) ProbeVersion(ctx context.Context) (string, error) {
	e.syncFallbackSpeedURLs()
	return e.client.ProbeVersion(ctx)
}

func (a *App) syncSlaveFallbackSpeedURLs(client *compat.SlaveClient) {
	if client == nil {
		return
	}
	var targets []engine.Target
	if a.ctrl != nil {
		if stored, ok, err := a.ctrl.LoadStoredTargets(context.Background()); err == nil && ok {
			targets = stored
		} else {
			targets, _ = a.cfg.buildTargets(a.cfg.Targets)
		}
	} else {
		targets, _ = a.cfg.buildTargets(a.cfg.Targets)
	}
	var urls []string
	for _, t := range targets {
		if t.Purpose == engine.PurposeDownload && t.ValidURL() {
			urls = append(urls, t.URL)
		}
	}
	client.SetFallbackSpeedURLs(urls)
}

// ApplyKoipySlaves hot-reloads Web-managed Koipy (MiaoSpeed) slave clients
// without restarting the process, preserving static koipy_config slaves and
// keeping unchanged live reverse sessions connected.
func (a *App) ApplyKoipySlaves(slaves map[string]control.KoipySlaveRecord) error {
	invoker, _, _ := strings.Cut(a.activeTelegramToken(), ":")

	a.rtMu.Lock()
	prevWeb := make(map[string]*compat.SlaveClient, len(a.webSlaves))
	for k, v := range a.webSlaves {
		prevWeb[k] = v
	}
	prevRecs := make(map[string]control.KoipySlaveRecord, len(a.webSlaveRecs))
	for k, v := range a.webSlaveRecs {
		prevRecs[k] = v
	}
	staticIDs := make(map[string]bool, len(a.staticSlaves))
	for k := range a.staticSlaves {
		staticIDs[k] = true
	}
	a.rtMu.Unlock()

	newWeb := make(map[string]*compat.SlaveClient, len(slaves))
	newRecs := make(map[string]control.KoipySlaveRecord, len(slaves))
	created := make([]*compat.SlaveClient, 0)
	reused := make(map[*compat.SlaveClient]bool)

	for id, rec := range slaves {
		if staticIDs[id] {
			continue
		}
		rec.ID = id
		if rec.Source == "" {
			rec.Source = control.KoipySourceWeb
		}
		if oldRec, ok := prevRecs[id]; ok && reflect.DeepEqual(oldRec, rec) && prevWeb[id] != nil {
			newWeb[id] = prevWeb[id]
			newRecs[id] = rec
			reused[prevWeb[id]] = true
			continue
		}
		client, err := compat.NewSlaveClient(rec.ToCompatSlave(), invoker)
		if err != nil {
			for _, c := range created {
				_ = c.Close()
			}
			return fmt.Errorf("initialize koipy slave %q: %w", id, err)
		}
		if rec.Mode == control.KoipyModeReverse {
			slaveID := id
			slaveClient := client
			client.SetReverseStateHook(func(connected bool) {
				a.onKoipyReverseState(slaveID, slaveClient, connected)
			})
		}
		newWeb[id] = client
		newRecs[id] = rec
		created = append(created, client)
	}

	var toClose []*compat.SlaveClient
	a.rtMu.Lock()
	for _, oldClient := range a.webSlaves {
		if oldClient != nil && !reused[oldClient] {
			toClose = append(toClose, oldClient)
		}
	}
	a.webSlaves = newWeb
	a.webSlaveRecs = newRecs
	merged := make(map[string]*compat.SlaveClient, len(newWeb)+len(a.staticSlaves))
	for k, v := range newWeb {
		merged[k] = v
	}
	for k, v := range a.staticSlaves {
		merged[k] = v
	}
	a.slaves = merged
	a.rtMu.Unlock()

	for _, oldClient := range toClose {
		oldClient.SetReverseStateHook(nil)
		_ = oldClient.Close()
	}

	if a.ctrl != nil {
		supports := make(map[string]func(string) bool, len(newWeb))
		for id, client := range newWeb {
			supports[id] = client.Supports
		}
		a.ctrl.SetDynamicSlaveSupports(supports)
	}
	return nil
}

// KoipyReverseHandler returns the live msr-v1 WebSocket handler for a
// Web-managed reverse Koipy slave, mounted on the main control server under
// /v1/compat/reverse/{id}.
func (a *App) KoipyReverseHandler(id string) http.Handler {
	a.rtMu.Lock()
	client := a.webSlaves[id]
	rec, ok := a.webSlaveRecs[id]
	a.rtMu.Unlock()
	if client == nil || !ok || rec.Mode != control.KoipyModeReverse {
		return nil
	}
	return client.ReverseHandler(a.runCtx)
}

// KoipyReverseConnected reports whether a reverse Koipy slave currently has an
// active authenticated msr-v1 session.
func (a *App) KoipyReverseConnected(id string) bool {
	a.rtMu.Lock()
	client := a.slaves[id]
	a.rtMu.Unlock()
	if client == nil {
		return false
	}
	return client.ReverseConnected()
}

var _ control.KoipyReverseStatusProvider = (*App)(nil)

// KoipyReverseStatus reports live reverse session pool telemetry for a Koipy
// slave without exposing any credentials.
func (a *App) KoipyReverseStatus(id string) control.KoipyReverseStatus {
	a.rtMu.Lock()
	client := a.slaves[id]
	a.rtMu.Unlock()
	if client == nil {
		return control.KoipyReverseStatus{}
	}
	return control.KoipyReverseStatus{
		Connected:        client.ReverseConnected(),
		ControlConnected: client.ControlConnected(),
		ActiveSessions:   client.ActiveSessions(),
	}
}

// StaticKoipySlaves returns read-only metadata for slaves loaded from koipy_config.
func (a *App) StaticKoipySlaves() map[string]control.KoipySlaveRecord {
	a.rtMu.Lock()
	defer a.rtMu.Unlock()
	out := make(map[string]control.KoipySlaveRecord, len(a.staticSlaveRec))
	for k, v := range a.staticSlaveRec {
		out[k] = v
	}
	return out
}

func (a *App) onKoipyReverseState(id string, client *compat.SlaveClient, connected bool) {
	a.rtMu.Lock()
	active := a.slaves[id] == client
	ctrl := a.ctrl
	a.rtMu.Unlock()
	if !active || ctrl == nil {
		return
	}
	state := model.BackendOffline
	if connected {
		state = model.BackendOnline
	}
	ctrl.SetKoipyReverseState(context.Background(), id, state)
}

func refreshSlaveInvokers(slaves []*compat.SlaveClient, fallbackInvoker string) {
	for _, sc := range slaves {
		if sc == nil {
			continue
		}
		// Preserve explicit per-slave invoker overrides configured on the slave.
		if strings.TrimSpace(sc.Config().Invoker) != "" {
			continue
		}
		sc.SetInvoker(fallbackInvoker)
	}
}

func (a *App) setTelegramTokenAndRefreshSlaves(rawToken string) {
	token := strings.TrimSpace(rawToken)
	invoker, _, _ := strings.Cut(token, ":")
	a.rtMu.Lock()
	a.telegramToken = token
	slaves := make([]*compat.SlaveClient, 0, len(a.slaves))
	for _, sc := range a.slaves {
		if sc != nil {
			slaves = append(slaves, sc)
		}
	}
	a.rtMu.Unlock()
	refreshSlaveInvokers(slaves, invoker)
}

// ApplyTelegram hot-starts, reloads, or stops the Telegram bot without process restart.
func (a *App) ApplyTelegram(_ context.Context, cfg control.TelegramSettings) error {
	token := strings.TrimSpace(cfg.Token)
	invoker, _, _ := strings.Cut(token, ":")
	a.rtMu.Lock()
	oldBot := a.bot
	oldCancel := a.botCancel
	oldDone := a.botDone
	a.bot = nil
	a.botCancel = nil
	a.botDone = nil
	a.telegramToken = token
	a.telegramErr = ""
	slaves := make([]*compat.SlaveClient, 0, len(a.slaves))
	for _, sc := range a.slaves {
		if sc != nil {
			slaves = append(slaves, sc)
		}
	}
	a.rtMu.Unlock()
	refreshSlaveInvokers(slaves, invoker)

	if oldCancel != nil {
		oldCancel()
	}
	if oldBot != nil {
		if a.ctrl != nil {
			a.ctrl.SetTelegramNotifier(nil)
		}
		oldBot.Close()
	}
	if oldDone != nil {
		select {
		case <-oldDone:
		case <-time.After(3 * time.Second):
		}
	}

	if token == "" {
		return nil
	}

	client := telegram.NewClient(token, nil)
	client.UploadKiBPerSecond = cfg.UploadKiBPerSecond
	if strings.TrimSpace(cfg.BaseURL) != "" {
		client.BaseURL = strings.TrimSpace(cfg.BaseURL)
	}
	if strings.TrimSpace(cfg.FileBaseURL) != "" {
		client.FileBaseURL = strings.TrimSpace(cfg.FileBaseURL)
	}
	bot, err := telegram.New(telegram.Config{
		Controller:        a.ctrl,
		Username:          cfg.Username,
		MiniAppName:       cfg.MiniAppName,
		Client:            client,
		PollTimeout:       time.Duration(a.cfg.Telegram.PollTimeoutSeconds) * time.Second,
		PollInterval:      time.Duration(a.cfg.Telegram.PollIntervalSeconds) * time.Second,
		PageSize:          cfg.PageSize,
		DisableAutoReport: cfg.DisableAutoReport,
	})
	if err != nil {
		a.rtMu.Lock()
		a.telegramErr = err.Error()
		a.rtMu.Unlock()
		return fmt.Errorf("start telegram bot: %w", err)
	}

	botCtx, botCancel := context.WithCancel(a.runCtx)
	done := make(chan struct{})
	a.rtMu.Lock()
	a.bot = bot
	a.botCancel = botCancel
	a.botDone = done
	a.telegramToken = token
	a.telegramErr = ""
	a.rtMu.Unlock()
	if a.ctrl != nil {
		a.ctrl.SetTelegramNotifier(bot)
	}

	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer close(done)
		if err := bot.Run(botCtx); err != nil && botCtx.Err() == nil {
			a.rtMu.Lock()
			a.telegramErr = err.Error()
			a.rtMu.Unlock()
		}
	}()
	return nil
}

// ApplyCompat hot-starts, reloads, or stops both the forward WSS MiaoSpeed
// compat listener and outbound msr-v1 reverse client instances.
func (a *App) ApplyCompat(ctx context.Context, cfg control.CompatSettings) error {
	hasReverse := hasEnabledControlReverseTargets(cfg.ReverseTargets)
	if !cfg.Enabled && !hasReverse {
		a.rtMu.Lock()
		oldSrv := a.compatServer
		oldRev := a.compatReverseClients
		a.compatServer = nil
		a.compatReverseClients = nil
		a.compatErr = ""
		a.compatPath = cfg.Path
		a.rtMu.Unlock()

		if oldSrv != nil {
			shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = oldSrv.srv.Shutdown(shutCtx)
			cancel()
		}
		for _, rc := range oldRev {
			if rc != nil {
				_ = rc.Close()
			}
		}
		return nil
	}

	var targets []engine.Target
	if a.ctrl != nil {
		if stored, ok, err := a.ctrl.LoadStoredTargets(ctx); err == nil && ok {
			targets = stored
		}
	}
	if len(targets) == 0 {
		var err error
		targets, err = a.cfg.compatTargets()
		if err != nil {
			a.rtMu.Lock()
			a.compatErr = err.Error()
			a.rtMu.Unlock()
			return err
		}
	}
	backendID := strings.TrimSpace(cfg.BackendID)
	if backendID == "" {
		backendID = a.cfg.Compat.BackendID
	}
	defaultConcurrency := cfg.MaxConcurrentNodes
	if defaultConcurrency <= 0 {
		defaultConcurrency = a.cfg.Compat.MaxConcurrentNodes
	}
	if defaultConcurrency <= 0 {
		defaultConcurrency = a.cfg.Backend.MaxConcurrentNodes
	}
	if defaultConcurrency <= 0 {
		defaultConcurrency = 1
	}
	path := strings.TrimSpace(cfg.Path)
	if path == "" {
		path = "/ws"
	}

	var (
		forwardServer *compat.Server
		err           error
	)
	if cfg.Enabled {
		executor := compat.NewEngineExecutor(compat.EngineExecutorOptions{
			BackendID: backendID,
			Paths:     worker.NewKernelPathFactory(),
			Targets:   targets,
			BaseURL:   a.cfg.Compat.BaseURL,
			Durations: a.compatDurations(backendID),
			Threads:   a.compatThreads(backendID),
		})
		forwardServer, err = compat.NewServer(compat.Config{
			Token:              cfg.Token,
			BuildToken:         cfg.BuildToken,
			Path:               path,
			UploadEnabled:      cfg.UploadEnabled,
			MaxConcurrentNodes: defaultConcurrency,
			Version:            cfg.Version,
			BackendID:          backendID,
			Executor:           executor,
		})
		if err != nil {
			a.rtMu.Lock()
			a.compatErr = err.Error()
			a.rtMu.Unlock()
			return fmt.Errorf("configure compat server: %w", err)
		}
	}

	var newRevClients []*compat.ReverseClient
	for _, rt := range cfg.ReverseTargets {
		if !rt.Enabled {
			continue
		}
		rtBackendID := strings.TrimSpace(rt.BackendID)
		if rtBackendID == "" {
			rtBackendID = backendID
		}
		rtConc := rt.MaxConcurrentNodes
		if rtConc <= 0 {
			rtConc = defaultConcurrency
		}
		rtVersion := strings.TrimSpace(rt.Version)
		if rtVersion == "" {
			rtVersion = strings.TrimSpace(cfg.Version)
		}
		if rtVersion == "" {
			rtVersion = a.cfg.Compat.Version
		}
		rtExec := compat.NewEngineExecutor(compat.EngineExecutorOptions{
			BackendID: rtBackendID,
			Paths:     worker.NewKernelPathFactory(),
			Targets:   targets,
			BaseURL:   a.cfg.Compat.BaseURL,
			Durations: a.compatDurations(rtBackendID),
			Threads:   a.compatThreads(rtBackendID),
		})
		rc, rcErr := compat.NewReverseClient(compat.ReverseClientConfig{
			ID:                 rt.ID,
			URL:                rt.URL,
			Token:              rt.Token,
			BuildToken:         rt.BuildToken,
			SkipCertVerify:     rt.SkipCertVerify,
			CAFile:             rt.CAFile,
			CAPEM:              rt.CAPEM,
			UploadEnabled:      rt.UploadEnabled,
			MaxConcurrentNodes: rtConc,
			Version:            rtVersion,
			BackendID:          rtBackendID,
			PoolSize:           rt.PoolSize,
			Executor:           rtExec,
		})
		if rcErr != nil {
			for _, created := range newRevClients {
				_ = created.Close()
			}
			a.rtMu.Lock()
			a.compatErr = rcErr.Error()
			a.rtMu.Unlock()
			return fmt.Errorf("configure compat reverse target %q: %w", rt.ID, rcErr)
		}
		newRevClients = append(newRevClients, rc)
	}

	// Tear down previous forward listener and reverse clients before binding the
	// replacement listener (which may reuse the same listen address).
	a.rtMu.Lock()
	oldSrv := a.compatServer
	oldRev := a.compatReverseClients
	a.compatServer = nil
	a.compatReverseClients = nil
	a.compatErr = ""
	a.compatPath = path
	a.rtMu.Unlock()

	if oldSrv != nil {
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = oldSrv.srv.Shutdown(shutCtx)
		cancel()
	}
	for _, rc := range oldRev {
		if rc != nil {
			_ = rc.Close()
		}
	}

	var newSrv *managedServer
	if forwardServer != nil {
		newSrv, err = a.serve("compat", cfg.Listen, a.cfg.Compat.TLS, forwardServer.Handler())
		if err != nil {
			for _, created := range newRevClients {
				_ = created.Close()
			}
			a.rtMu.Lock()
			a.compatErr = err.Error()
			a.rtMu.Unlock()
			return err
		}
	}

	if a.runCtx.Err() != nil {
		for _, created := range newRevClients {
			_ = created.Close()
		}
		return a.runCtx.Err()
	}
	for _, rc := range newRevClients {
		rc.Start(a.runCtx)
	}

	a.rtMu.Lock()
	a.compatServer = newSrv
	a.compatReverseClients = newRevClients
	a.compatPath = path
	a.compatErr = ""
	a.rtMu.Unlock()
	return nil
}

// RuntimeStatus reports the live status of dynamically managed components.
func (a *App) RuntimeStatus() control.RuntimeStatus {
	a.rtMu.Lock()
	botRunning := a.bot != nil && a.telegramErr == ""
	tgErr := a.telegramErr
	compSrv := a.compatServer
	compPath := a.compatPath
	compErr := a.compatErr
	revClients := append([]*compat.ReverseClient(nil), a.compatReverseClients...)
	a.rtMu.Unlock()

	st := control.RuntimeStatus{
		TelegramRunning: botRunning,
		TelegramError:   tgErr,
		CompatRunning:   compSrv != nil,
		CompatError:     compErr,
	}
	if compSrv != nil {
		p := compPath
		if p == "" {
			p = "/"
		}
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		st.CompatURL = strings.Replace(strings.Replace(compSrv.url, "https://", "wss://", 1), "http://", "ws://", 1) + p
	}
	if len(revClients) > 0 {
		st.CompatReverse = make([]compat.ReverseClientStatus, 0, len(revClients))
		for _, rc := range revClients {
			if rc != nil {
				st.CompatReverse = append(st.CompatReverse, rc.Status())
			}
		}
	}
	return st
}

// launchHandler delegates /v1/telegram/launch/ to whichever bot instance is currently active.
func (a *App) launchHandler(auth func(*http.Request) (string, bool)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bot := a.activeBot()
		if bot == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"telegram bot is not enabled"}`))
			return
		}
		bot.LaunchHandler(auth).ServeHTTP(w, r)
	})
}

// inviteHandler delegates /v1/telegram/invites/ to whichever bot instance is currently active.
func (a *App) inviteHandler(auth func(*http.Request) (string, bool)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bot := a.activeBot()
		if bot == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"code":"service_unavailable","error":"telegram bot is not enabled"}`))
			return
		}
		bot.InviteHandler(auth).ServeHTTP(w, r)
	})
}
