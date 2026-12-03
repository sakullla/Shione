package integration

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/compat"
	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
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
	// 3. Telegram override (or YAML baseline)
	tgCfg := a.DefaultTelegram()
	if stored, ok, err := a.ctrl.LoadStoredTelegram(ctx); err == nil && ok {
		tgCfg = stored
	}
	if strings.TrimSpace(tgCfg.Token) != "" {
		if err := a.ApplyTelegram(ctx, tgCfg); err != nil {
			// Don't fail startup if a Web-saved token became invalid; record the error for Web Settings.
			if a.cfg.Telegram.Token != "" && tgCfg.Token == a.cfg.Telegram.Token {
				return err
			}
		}
	}
	// 4. Compat override (or YAML baseline)
	compCfg := a.DefaultCompat()
	if stored, ok, err := a.ctrl.LoadStoredCompat(ctx); err == nil && ok {
		compCfg = stored
	}
	if compCfg.Enabled {
		if err := a.ApplyCompat(ctx, compCfg); err != nil {
			if a.cfg.Compat.Enabled && compCfg.Listen == a.cfg.Compat.Listen {
				return err
			}
		}
	}
	return nil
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
	return control.CompatSettings{
		Enabled:       a.cfg.Compat.Enabled,
		Listen:        a.cfg.Compat.Listen,
		Path:          a.cfg.Compat.Path,
		Token:         a.cfg.Compat.Token,
		BuildToken:    a.cfg.Compat.BuildToken,
		UploadEnabled: a.cfg.Compat.UploadEnabled,
		BackendID:     a.cfg.Compat.BackendID,
		Version:       a.cfg.Compat.Version,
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

// ApplyTelegram hot-starts, reloads, or stops the Telegram bot without process restart.
func (a *App) ApplyTelegram(_ context.Context, cfg control.TelegramSettings) error {
	a.rtMu.Lock()
	oldBot := a.bot
	oldCancel := a.botCancel
	oldDone := a.botDone
	a.bot = nil
	a.botCancel = nil
	a.botDone = nil
	a.telegramToken = strings.TrimSpace(cfg.Token)
	a.telegramErr = ""
	a.rtMu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}
	if oldBot != nil {
		oldBot.Close()
	}
	if oldDone != nil {
		select {
		case <-oldDone:
		case <-time.After(3 * time.Second):
		}
	}

	token := strings.TrimSpace(cfg.Token)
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

// ApplyCompat hot-starts, reloads, or stops the forward WSS MiaoSpeed compat listener.
func (a *App) ApplyCompat(ctx context.Context, cfg control.CompatSettings) error {
	a.rtMu.Lock()
	oldSrv := a.compatServer
	a.compatServer = nil
	a.compatErr = ""
	a.compatPath = cfg.Path
	a.rtMu.Unlock()

	if oldSrv != nil {
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = oldSrv.srv.Shutdown(shutCtx)
		cancel()
	}

	if !cfg.Enabled {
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
	path := strings.TrimSpace(cfg.Path)
	if path == "" {
		path = "/ws"
	}
	executor := compat.NewEngineExecutor(compat.EngineExecutorOptions{
		BackendID: backendID,
		Paths:     worker.NewKernelPathFactory(),
		Targets:   targets,
		BaseURL:   a.cfg.Compat.BaseURL,
		Durations: a.compatDurations(backendID),
	})
	compatServer, err := compat.NewServer(compat.Config{
		Token:         cfg.Token,
		BuildToken:    cfg.BuildToken,
		Path:          path,
		UploadEnabled: cfg.UploadEnabled,
		Version:       cfg.Version,
		BackendID:     backendID,
		Executor:      executor,
	})
	if err != nil {
		a.rtMu.Lock()
		a.compatErr = err.Error()
		a.rtMu.Unlock()
		return fmt.Errorf("configure compat server: %w", err)
	}
	server, err := a.serve("compat", cfg.Listen, a.cfg.Compat.TLS, compatServer.Handler())
	if err != nil {
		a.rtMu.Lock()
		a.compatErr = err.Error()
		a.rtMu.Unlock()
		return err
	}
	a.rtMu.Lock()
	a.compatServer = server
	a.compatPath = path
	a.compatErr = ""
	a.rtMu.Unlock()
	return nil
}

// RuntimeStatus reports the live status of dynamically managed components.
func (a *App) RuntimeStatus() control.RuntimeStatus {
	a.rtMu.Lock()
	defer a.rtMu.Unlock()
	st := control.RuntimeStatus{
		TelegramRunning: a.bot != nil && a.telegramErr == "",
		TelegramError:   a.telegramErr,
		CompatRunning:   a.compatServer != nil,
		CompatError:     a.compatErr,
	}
	if a.compatServer != nil {
		p := a.compatPath
		if p == "" {
			p = "/"
		}
		if !strings.HasPrefix(p, "/") {
			p = "/" + p
		}
		st.CompatURL = strings.Replace(strings.Replace(a.compatServer.url, "https://", "wss://", 1), "http://", "ws://", 1) + p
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
