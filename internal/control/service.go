package control

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/tideecho/tideecho/internal/netinfo"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tideecho/tideecho/internal/compat"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

// Config configures a Controller.
type Config struct {
	SlaveSupports map[string]func(itemID string) bool
	// Path is the SQLite database file. It holds restricted input and node
	// credential tables; operators must protect the file.
	Path string
	// SubStore configures the administrator's Sub-Store conversion service.
	SubStore *importer.SubStoreConfig
	// Fetch configures subscription downloads.
	Fetch importer.FetchConfig
	// Admins are user IDs seeded with the admin role on startup.
	Admins []string
	// AutoDispatch runs submitted tasks in the background. Tests set it false
	// and call DispatchTask for deterministic execution.
	AutoDispatch bool
	// DeferStart lets the host register its backends and verifiers before recovery.
	DeferStart bool
	// TaskTimeout bounds one backend dispatch.
	TaskTimeout time.Duration
	// MaxAttempts bounds execution retries after a recovery check.
	MaxAttempts int
	// AgentAttemptGrace is how long after an attempt's deadline control keeps
	// waiting for an agent backend that is offline, deleted or reports the
	// attempt interrupted before it ends the attempt with an explicit failure.
	// It covers clock skew and the agent's final checkpoint. Default 2 minutes.
	AgentAttemptGrace time.Duration
	// ExecutorFor builds the executor for a backend. When nil, local backends
	// use the in-process engine and remote backends use the HTTP executor.
	ExecutorFor func(Backend) (worker.Executor, error)
	// InternalToken protects the receipt ingestion endpoint.
	InternalToken string
	// DefaultRetentionDays overrides the initial default retention window (7 days when nil).
	DefaultRetentionDays *int
	// Now is injectable for deterministic timestamps.
	Now func() time.Time
	// Geo serves the country and ASN databases used to attribute entry and
	// exit addresses. When nil, New loads them in priority order (operator
	// databases from SHIONE_COUNTRY_MMDB/SHIONE_ASN_MMDB, updated copies in
	// <data dir>/geo, image databases in SHIONE_GEO_DIR) and Start keeps
	// them refreshed unless SHIONE_GEO_AUTO_UPDATE=false.
	Geo *netinfo.Manager
	// DisableGeoAutoUpdate turns off the background refresh of the geo
	// databases New loads when Geo is nil (they are still loaded once).
	// Tests set it so they never download databases.
	DisableGeoAutoUpdate bool
}

// Controller is the control service. It is safe for concurrent use.
type Controller struct {
	bgp                   *bgpService
	geo                   *netinfo.Manager
	geoOwned              bool
	continuationBinder    ContinuationBinder
	continuationDiscarder ContinuationDiscarder
	activeDispatch        sync.Map
	configMu              sync.RWMutex
	settingsMu            sync.RWMutex
	applier               SettingsApplier
	telegramNotifier      TelegramNotifier
	terminalObserved      sync.Map
	slaveMu               sync.RWMutex
	dynamicSlaveSupports  map[string]func(itemID string) bool

	ephemeralMu      sync.RWMutex
	ephemeral        map[string]*ephemeralEntry
	ephemeralByNum   map[int64]string
	ephemeralPending map[string]bool
	lastCleanupAt    time.Time
	lastPurgedCount  int

	store *Store
	cfg   Config
	now   func() time.Time

	execMu    sync.Mutex
	executors map[string]*executorLease

	availCacheMu  sync.RWMutex
	availCacheVer uint64
	availCache    map[string]cachedAvailability

	capsCacheMu    sync.RWMutex
	capsCache      map[string]cachedCapabilities
	capsInflightMu sync.Mutex
	capsInflight   map[string]*capsCall

	// agents holds the live reverse tunnels of agent backends.
	agents        *agentHub
	enrollLimiter *rateLimiter
	submitLimiter *rateLimiter

	closeErr error

	dispatchMu      sync.Mutex
	taskLocks       map[string]*taskLockEntry
	pipelineMu      sync.Mutex
	pipelineSignals map[string]map[string]chan struct{}

	scheduler   *taskScheduler
	events      *taskEventHub
	probeWakeCh chan struct{}
	startOnce   sync.Once
	stopCh      chan struct{}
	stopOnce    sync.Once
	wg          sync.WaitGroup
}

// New opens the database and returns a controller.
func New(cfg Config) (*Controller, error) {
	store, err := OpenStore(cfg.Path)
	if err != nil {
		return nil, err
	}
	if cfg.TaskTimeout <= 0 {
		cfg.TaskTimeout = 30 * time.Minute
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 3
	}
	if cfg.AgentAttemptGrace <= 0 {
		cfg.AgentAttemptGrace = 2 * time.Minute
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	geo, geoOwned := cfg.Geo, false
	if geo == nil {
		geo, geoOwned = netinfo.NewManager(geoConfig(cfg.Path, !cfg.DisableGeoAutoUpdate)), true
	}
	c := &Controller{bgp: newBGPService(), geo: geo, geoOwned: geoOwned,
		store: store, cfg: cfg, now: now,
		executors:            map[string]*executorLease{},
		availCache:           map[string]cachedAvailability{},
		capsCache:            map[string]cachedCapabilities{},
		capsInflight:         map[string]*capsCall{},
		taskLocks:            map[string]*taskLockEntry{},
		pipelineSignals:      map[string]map[string]chan struct{}{},
		ephemeral:            map[string]*ephemeralEntry{},
		ephemeralByNum:       map[int64]string{},
		ephemeralPending:     map[string]bool{},
		events:               newTaskEventHub(),
		probeWakeCh:          make(chan struct{}, 1),
		stopCh:               make(chan struct{}),
		agents:               newAgentHub(),
		enrollLimiter:        &rateLimiter{limit: enrollLimit, window: enrollWindow},
		submitLimiter:        &rateLimiter{window: time.Minute},
		dynamicSlaveSupports: map[string]func(itemID string) bool{},
	}
	c.scheduler = newTaskScheduler(c)
	c.agents.onChange = c.invalidateCapabilities
	c.SetIdentityHistoryTransfer(transferTaskHistory)
	// No tunnel survives a restart: every agent is offline until it dials in.
	if err := c.resetAgentStates(); err != nil {
		_ = store.Close()
		return nil, err
	}
	for _, id := range cfg.Admins {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if err := c.SeedConfiguredUser(context.Background(), UserInput{ID: id, Name: id, Role: RoleAdmin}, false); err != nil {
			_ = store.Close()
			return nil, err
		}
	}
	if err := c.seedBuiltinScripts(); err != nil {
		_ = store.Close()
		return nil, err
	}
	if err := c.migrateLegacyDNSTargets(context.Background()); err != nil {
		_ = store.Close()
		return nil, err
	}
	if err := c.migrateLegacyCloudflareDownloadTargets(context.Background()); err != nil {
		_ = store.Close()
		return nil, err
	}
	if err := c.migrateLegacyCustomProbes(context.Background()); err != nil {
		_ = store.Close()
		return nil, err
	}
	c.loadDynamicSlaveSupports(context.Background())
	if cfg.AutoDispatch && !cfg.DeferStart {
		c.Start()
	}
	return c, nil
}

func (c *Controller) seedBuiltinScripts() error {
	at := c.now()
	for _, src := range engine.BuiltinScripts() {
		_, err := c.store.loadScript(src.Script.ID)
		if err == nil {
			continue
		}
		if !IsCode(err, CodeNotFound) {
			return err
		}
		descriptor := src.Script
		// The sample script is available but switched off until an
		// administrator enables it (R5).
		descriptor.Enabled = false
		if err := c.store.putScript(Script{Script: descriptor, Source: src.Source}, at, "", ""); err != nil {
			return err
		}
	}
	return nil
}

// geoConfig is the default geo database configuration of a control service
// whose database file is dbPath: updated databases live in <data dir>/geo.
// autoUpdate false disables the background refresh whatever the
// environment says.
func geoConfig(dbPath string, autoUpdate bool) netinfo.GeoConfig {
	dir := ""
	if p := strings.TrimSpace(dbPath); p != "" && p != ":memory:" && !strings.HasPrefix(p, "file:") {
		dir = filepath.Dir(p)
	}
	cfg := netinfo.ConfigFromEnv(dir)
	if !autoUpdate {
		cfg.AutoUpdate = false
	}
	return cfg
}

// GeoStatus reports where each geo database was loaded from and the latest
// update attempt.
func (c *Controller) GeoStatus() []netinfo.SourceStatus { return c.geo.Status() }

// Start launches the decoupled background scheduler, recovery, retention
// maintenance, forward health probe and GeoIP loops. It is idempotent.
func (c *Controller) Start() {
	c.startOnce.Do(func() {
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			<-c.stopCh
			cancel()
		}()

		// 1. Concurrent task scheduler loop.
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			c.scheduler.run(ctx)
		}()

		// 2. Non-blocking durable recovery scan loop (never waits on DispatchTask).
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			_ = c.recoverNonBlocking(ctx)
			ticker := time.NewTicker(2 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					_ = c.recoverNonBlocking(ctx)
				}
			}
		}()

		// 3. Independent retention & ephemeral sweep maintenance loop.
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			_, _ = c.PurgeExpiredTasks(ctx)
			retentionTicker := time.NewTicker(1 * time.Hour)
			defer retentionTicker.Stop()
			ephemeralTicker := time.NewTicker(1 * time.Minute)
			defer ephemeralTicker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-retentionTicker.C:
					_, _ = c.PurgeExpiredTasks(ctx)
				case <-ephemeralTicker.C:
					c.sweepEphemeral()
				}
			}
		}()

		// 4. Forward remote & miaospeed background health probe loop.
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			c.healthProbeLoop(ctx)
		}()

		// 5. GeoIP auto-update loop.
		if c.geoOwned {
			c.wg.Add(1)
			go func() {
				defer c.wg.Done()
				c.geo.Run(ctx)
			}()
		}

		// 6. Cron-driven subscription inspection scheduler loop.
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			c.scheduleLoop(ctx)
		}()
	})
}

// Close stops background dispatch and closes the database.
func (c *Controller) Close() error {
	c.stopOnce.Do(func() {
		close(c.stopCh)
		c.agents.closeAll()
		c.wg.Wait()
		c.execMu.Lock()
		for _, e := range c.executors {
			c.closeErr = errors.Join(c.closeErr, closeExecutor(e.exec))
		}
		c.executors = nil
		c.execMu.Unlock()
		c.closeErr = errors.Join(c.closeErr, c.store.Close())
	})
	return c.closeErr
}

// Store exposes the persistence layer for maintenance and tests. It is not
// used by user-facing code paths.
func (c *Controller) Store() *Store { return c.store }

// ---------------------------------------------------------------------------
// users and authorization

func (c *Controller) requireUser(actorID string) (User, error) {
	if strings.TrimSpace(actorID) == "" {
		return User{}, &RequestError{Code: CodeUnauthorized, Message: "authentication required"}
	}
	user, err := c.store.loadUser(actorID)
	if err != nil {
		if IsCode(err, CodeNotFound) {
			return User{}, &RequestError{Code: CodeUnauthorized, Message: "unknown user"}
		}
		return User{}, err
	}
	return user, nil
}

func (c *Controller) requireAuthorized(actorID string) (User, error) {
	user, err := c.requireUser(actorID)
	if err != nil {
		return User{}, err
	}
	if !user.Authorized {
		return User{}, &RequestError{Code: CodeForbidden, Message: "user is not authorized to run tests"}
	}
	return user, nil
}

func (c *Controller) requireAdmin(actorID string) (User, error) {
	user, err := c.requireUser(actorID)
	if err != nil {
		return User{}, err
	}
	if user.Role != RoleAdmin {
		return User{}, &RequestError{Code: CodeForbidden, Message: "administrator role required"}
	}
	return user, nil
}

// Role returns the persisted role of a user.
func (c *Controller) Role(ctx context.Context, userID string) (string, error) {
	user, err := c.requireUser(userID)
	if err != nil {
		return "", err
	}
	return user.Role, nil
}

// CreateUser creates or updates a user (administrator only).
func (c *Controller) CreateUser(ctx context.Context, actorID string, in UserInput) (User, error) {
	if _, err := c.requireAdmin(actorID); err != nil {
		return User{}, err
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		return User{}, requestError(CodeInvalid, "user id is required")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = id
	}
	role := in.Role
	if role == "" {
		role = RoleUser
	}
	if role != RoleAdmin && role != RoleUser {
		return User{}, requestError(CodeInvalid, "unknown role %q", role)
	}
	if err := c.store.putUser(actorID, id, name, role, c.now()); err != nil {
		return User{}, err
	}
	return c.store.loadUser(id)
}

// Grant authorizes a user to submit tests (administrator only).
func (c *Controller) Grant(ctx context.Context, actorID, userID string) (User, error) {
	if _, err := c.requireAdmin(actorID); err != nil {
		return User{}, err
	}
	if _, err := c.store.loadUser(userID); err != nil {
		return User{}, err
	}
	if err := c.store.grant(userID, actorID, c.now()); err != nil {
		return User{}, err
	}
	return c.store.loadUser(userID)
}

// Revoke removes a user's test authorization (administrator only).
func (c *Controller) Revoke(ctx context.Context, actorID, userID string) (User, error) {
	if _, err := c.requireAdmin(actorID); err != nil {
		return User{}, err
	}
	user, err := c.store.loadUser(userID)
	if err != nil {
		return User{}, err
	}
	if user.Role == RoleAdmin {
		// Administrators keep inherent access; revoking a grant is a no-op but
		// still reported so callers can show the current state.
		return user, nil
	}
	if err := c.store.revoke(userID, actorID, c.now()); err != nil {
		return User{}, err
	}
	return c.store.loadUser(userID)
}

// ---------------------------------------------------------------------------
// backends and scripts

// RegisterBackend registers or updates a test backend (administrator only).
func (c *Controller) RegisterBackend(ctx context.Context, actorID string, in BackendInput) (Backend, error) {
	c.configMu.Lock()
	defer c.configMu.Unlock()
	if _, err := c.requireAdmin(actorID); err != nil {
		return Backend{}, err
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		return Backend{}, requestError(CodeInvalid, "backend id is required")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = id
	}
	existing, loadErr := c.store.loadBackend(id)
	if loadErr != nil && !IsCode(loadErr, CodeNotFound) {
		return Backend{}, loadErr
	}
	speed := SpeedLimits{}
	hidden := false
	if loadErr == nil {
		speed = existing.SpeedLimits
		hidden = existing.Hidden
	}
	if in.Hidden != nil {
		hidden = *in.Hidden
	}
	if in.SpeedLimits != nil {
		if err := in.SpeedLimits.validate(); err != nil {
			return Backend{}, err
		}
		speed = *in.SpeedLimits
	}
	// Saving a local or agent backend without targets of its own means it uses
	// the shared detection targets. Remote and koipy backends keep their own.
	if len(in.Targets) == 0 {
		kind := in.Kind
		if kind == "" && loadErr == nil {
			kind = existing.Kind
		}
		if kind == "" || kind == model.BackendLocal || kind == model.BackendAgent {
			shared, _, err := c.LoadStoredTargets(ctx)
			if err != nil {
				return Backend{}, err
			}
			in.Targets = shared
		}
	}
	if loadErr == nil && existing.Kind == model.BackendAgent {
		if in.Kind != "" && in.Kind != model.BackendAgent {
			return Backend{}, requestError(CodeInvalid, "the kind of an agent backend cannot be changed")
		}
		existing.SpeedLimits = speed
		existing.Hidden = hidden
		return c.updateAgentBackendLocked(ctx, actorID, existing, name, in)
	}
	if loadErr == nil && existing.Kind == model.BackendMiaoSpeed {
		if in.Kind != "" && in.Kind != model.BackendMiaoSpeed {
			return Backend{}, requestError(CodeInvalid, "the kind of a koipy backend cannot be changed")
		}
		if in.Kind == "" {
			in.Kind = model.BackendMiaoSpeed
		}
		if c.isStaticKoipySlave(id) {
			inAddr := strings.TrimSpace(in.Address)
			existingAddr := strings.TrimSpace(existing.Address)
			if inAddr != "" && inAddr != existingAddr {
				return Backend{}, requestError(CodeConflict, "address of static koipy_config backend %q cannot be changed", id)
			}
			in.Address = existing.Address
		}
	}
	kind := in.Kind
	if kind == "" {
		kind = model.BackendLocal
	}
	if kind == model.BackendAgent {
		return Backend{}, requestError(CodeInvalid, "agent backends are created by enrollment, not registration")
	}
	if kind != model.BackendLocal && kind != model.BackendRemote && kind != model.BackendMiaoSpeed {
		return Backend{}, requestError(CodeInvalid, "unknown backend kind %q", kind)
	}
	state := in.State
	if state == "" {
		state = model.BackendUnknown
	}
	if !validBackendState(state) {
		return Backend{}, requestError(CodeInvalid, "unknown backend state %q", state)
	}
	if kind == model.BackendRemote && strings.TrimSpace(in.Address) == "" {
		return Backend{}, requestError(CodeInvalid, "remote backend requires an address")
	}
	if problems := validateBackendTargets(in.Targets); len(problems) > 0 {
		return Backend{}, &RequestError{
			Code: CodeInvalid, Message: "invalid backend targets", Details: problems,
		}
	}
	kernel := in.Kernel
	capacity := in.Capacity
	address := strings.TrimSpace(in.Address)
	now := c.now()
	registered, lastSeen := now, now
	var (
		failure             *model.Failure
		version             string
		probeLatencyMS      int
		probeCheckedAt      *time.Time
		consecutiveFailures int
	)
	if loadErr == nil {
		// Updating a registered backend (for example toggling hidden) keeps
		// what the backend itself reported: an omitted kernel or capacity is
		// not cleared while the backend is the same kind at the same address,
		// and the registration time never resets.
		if !existing.Registered.IsZero() {
			registered = existing.Registered
		}
		if existing.Kind == kind && strings.TrimSpace(existing.Address) == address {
			// The local kernel is always this build's, filled in below.
			if kernel == (model.KernelVersion{}) && kind != model.BackendLocal {
				kernel = existing.Kernel
			}
			if capacity == (model.Capacity{}) {
				capacity = existing.Capacity
			}
			version = existing.Version
			probeLatencyMS = existing.ProbeLatencyMS
			probeCheckedAt = existing.ProbeCheckedAt
			consecutiveFailures = existing.ConsecutiveFailures
			if existing.State == state {
				if !existing.LastSeen.IsZero() {
					lastSeen = existing.LastSeen
				}
				failure = existing.Failure
			}
		}
	}
	if kernel.Name == "" && kind == model.BackendLocal {
		kernel = engine.KernelVersion()
	}
	backend := Backend{
		Backend: model.Backend{
			ID: id, Name: name, Kind: kind, Address: address,
			State: state, Kernel: kernel, Capacity: capacity,
			Registered: registered, LastSeen: lastSeen, Failure: failure,
		},
		Targets:             in.Targets,
		BaseURL:             in.BaseURL,
		MaxConcurrentNodes:  in.MaxConcurrentNodes,
		Version:             version,
		ProbeLatencyMS:      probeLatencyMS,
		ProbeCheckedAt:      probeCheckedAt,
		ConsecutiveFailures: consecutiveFailures,
		SpeedLimits:         speed,
		Hidden:              hidden,
	}
	if backend.MaxConcurrentNodes <= 0 {
		backend.MaxConcurrentNodes = 1
	}
	if loadErr == nil && (existing.Kind != backend.Kind || existing.Address != backend.Address || existing.BaseURL != backend.BaseURL || in.ClearToken || in.Token != "") {
		// Rebinding an executor must not transfer a previous diagnostic grant.
		if _, err := c.store.db.ExecContext(ctx, "DELETE FROM system_settings WHERE key=?", "diagnostic:"+id); err != nil {
			return Backend{}, err
		}
	}
	if err := c.store.putBackend(backend, now, actorID); err != nil {
		return Backend{}, err
	}
	if err := c.SaveRemoteBackendToken(ctx, id, in.Token, in.ClearToken); err != nil {
		return Backend{}, err
	}
	c.invalidateExecutor(id)
	return backend, nil
}

func validBackendState(state model.BackendState) bool {
	switch state {
	case model.BackendOnline, model.BackendOffline, model.BackendDegraded, model.BackendUnknown:
		return true
	}
	return false
}

// backendTargetPurposes mirrors the purpose values the engine understands.
// engine.targetPurpose is not exported, so control cannot construct or compare
// against the constants directly; keep this list in sync until the engine
// exposes an exported validator.
var backendTargetPurposes = map[string]bool{
	"latency":    true,
	"download":   true,
	"upload":     true,
	"entry_echo": true,
	"exit_echo":  true, "exit_echo_v4": true, "exit_echo_v6": true,
	"udp_echo":  true,
	"dns":       true,
	"ip_risk":   true,
	"speedtest": true,
	"ssh":       true,
	"service":   true,
}

// validateBackendTargets rejects targets the engine would silently ignore. It
// returns redaction-safe problem descriptions.
func validateBackendTargets(targets []engine.Target) []string {
	var problems []string
	for _, target := range targets {
		if !backendTargetPurposes[string(target.Purpose)] {
			problems = append(problems, fmt.Sprintf("target purpose %q is not supported", importer.Redact(string(target.Purpose))))
		}
	}
	for _, err := range engine.ValidateTargets(targets) {
		problems = append(problems, importer.Redact(err.Error()))
	}
	return problems
}

// redactFailure returns a copy of failure with its message redacted. Callers
// must use this before storing or returning backend observations.
func redactFailure(failure *model.Failure) *model.Failure {
	if failure == nil {
		return nil
	}
	redacted := *failure
	redacted.Message = netinfo.Mask(importer.Redact(redacted.Message))
	return &redacted
}

// Heartbeat records a backend state observation (administrator only).
func (c *Controller) Heartbeat(ctx context.Context, actorID, backendID string, state model.BackendState, failure *model.Failure) (BackendView, error) {
	c.configMu.Lock()
	defer c.configMu.Unlock()
	if _, err := c.requireAdmin(actorID); err != nil {
		return BackendView{}, err
	}
	if !validBackendState(state) {
		return BackendView{}, requestError(CodeInvalid, "unknown backend state %q", state)
	}
	backend, err := c.store.loadBackend(backendID)
	if err != nil {
		return BackendView{}, err
	}
	if backend.Kind == model.BackendAgent {
		// An agent's state follows its tunnel (setAgentConnected); an
		// observation cannot mark a connected agent offline or a
		// disconnected one online. configMu orders this against the tunnel.
		if c.agents.get(backendID) != nil {
			state, failure = model.BackendOnline, nil
		} else {
			state = model.BackendOffline
			if failure == nil {
				failure = backend.Failure
			}
		}
	}
	prevState := backend.State
	now := c.now()
	backend.State = state
	backend.Failure = redactFailure(failure)
	if state == model.BackendOnline || state == model.BackendDegraded {
		backend.LastSeen = now
	}
	if err := c.store.putBackend(backend, now, ""); err != nil {
		return BackendView{}, err
	}
	if prevState != state || state == model.BackendOffline {
		c.invalidateCapabilities(backend.ID)
	}
	return backendView(backend), nil
}

// Backends returns the registered backends visible to an authorized user.
// Hidden backends are left out unless the user is an administrator.
func (c *Controller) Backends(ctx context.Context, actorID string) ([]BackendView, error) {
	user, err := c.requireAuthorized(actorID)
	if err != nil {
		return nil, err
	}
	views, err := c.backendViewsFor(ctx, nil)
	if err != nil {
		return nil, err
	}
	return visibleViews(views, user.Role == RoleAdmin), nil
}

func backendView(b Backend) BackendView {
	return BackendView{
		ID: b.ID, Name: b.Name, Kind: b.Kind, State: b.State,
		Kernel: b.Kernel, LastSeen: b.LastSeen, Failure: redactFailure(b.Failure),
		Version: b.Version, Platform: b.Platform,
		TargetsMissing:      b.Kind == model.BackendAgent && len(b.Targets) == 0,
		Hidden:              b.Hidden,
		AgentBuild:          b.AgentBuild,
		LegacyAgent:         legacyAgent(b),
		ProbeLatencyMS:      b.ProbeLatencyMS,
		ProbeCheckedAt:      b.ProbeCheckedAt,
		ConsecutiveFailures: b.ConsecutiveFailures,
	}
}

// AddScript registers a custom detection script (administrator only).
func (c *Controller) AddScript(ctx context.Context, actorID string, in ScriptInput) (model.Script, error) {
	c.configMu.Lock()
	defer c.configMu.Unlock()
	if _, err := c.requireAdmin(actorID); err != nil {
		return model.Script{}, err
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		return model.Script{}, requestError(CodeInvalid, "script id is required")
	}
	if strings.TrimSpace(in.ItemID) == "" {
		return model.Script{}, requestError(CodeInvalid, "script item id is required")
	}
	src := in.Source
	if strings.TrimSpace(src) == "" && strings.TrimSpace(in.Code) != "" {
		src = in.Code
	}
	if strings.TrimSpace(src) == "" {
		return model.Script{}, requestError(CodeInvalid, "script source is required")
	}
	if !model.ValidScriptFormat(in.Format) {
		return model.Script{}, requestError(CodeInvalid, "unsupported script format %q", in.Format)
	}
	kind := in.Kind
	if kind == "" {
		kind = model.ScriptCustom
	}
	now := c.now()
	script := Script{Script: model.Script{
		ID: id, Name: firstNonEmpty(in.Name, id), Version: in.Version,
		Description: in.Description, Kind: kind, Format: model.NormalizeScriptFormat(in.Format), Enabled: in.Enabled,
		ItemID: in.ItemID, Timeout: time.Duration(in.TimeoutSeconds) * time.Second,
		Source: "db:" + id,
	}, Source: src}
	if err := c.store.putScript(script, now, actorID, "script.configure"); err != nil {
		return model.Script{}, err
	}
	return script.Script, nil
}

// SetScriptEnabled is the administrator switch for one detection script.
func (c *Controller) SetScriptEnabled(ctx context.Context, actorID, scriptID string, enabled bool) (model.Script, error) {
	c.configMu.Lock()
	defer c.configMu.Unlock()
	if _, err := c.requireAdmin(actorID); err != nil {
		return model.Script{}, err
	}
	script, err := c.store.loadScript(scriptID)
	if err != nil {
		return model.Script{}, err
	}
	script.Enabled = enabled
	action := "script.disable"
	if enabled {
		action = "script.enable"
	}
	if err := c.store.putScript(script, c.now(), actorID, action); err != nil {
		return model.Script{}, err
	}
	return script.Script, nil
}

// Scripts lists script descriptors (administrator only). Source is omitted.
func (c *Controller) Scripts(ctx context.Context, actorID string) ([]model.Script, error) {
	if _, err := c.requireAdmin(actorID); err != nil {
		return nil, err
	}
	list, err := c.store.listScripts()
	if err != nil {
		return nil, err
	}
	out := make([]model.Script, len(list))
	for i, script := range list {
		out[i] = script.Script
	}
	return out, nil
}

func isBuiltinScript(script Script) bool {
	if script.Kind == model.ScriptBuiltin || strings.HasPrefix(script.Script.Source, "builtin:") {
		return true
	}
	for _, b := range engine.BuiltinScripts() {
		if b.Script.ID == script.ID {
			return true
		}
	}
	return false
}

func scriptDetailOf(script Script) ScriptDetail {
	return ScriptDetail{
		Script:         script.Script,
		Code:           script.Source,
		TimeoutSeconds: int(script.Timeout / time.Second),
		Builtin:        isBuiltinScript(script),
	}
}

// ScriptDetail returns one detection script including its source code (administrator only).
func (c *Controller) ScriptDetail(ctx context.Context, actorID, scriptID string) (ScriptDetail, error) {
	if _, err := c.requireAdmin(actorID); err != nil {
		return ScriptDetail{}, err
	}
	id := strings.TrimSpace(scriptID)
	if id == "" {
		return ScriptDetail{}, requestError(CodeInvalid, "script id is required")
	}
	script, err := c.store.loadScript(id)
	if err != nil {
		return ScriptDetail{}, err
	}
	return scriptDetailOf(script), nil
}

// UpdateScript updates an existing detection script's metadata and/or source code (administrator only).
func (c *Controller) UpdateScript(ctx context.Context, actorID, scriptID string, in ScriptUpdateInput) (ScriptDetail, error) {
	c.configMu.Lock()
	defer c.configMu.Unlock()
	if _, err := c.requireAdmin(actorID); err != nil {
		return ScriptDetail{}, err
	}
	id := strings.TrimSpace(scriptID)
	if id == "" {
		return ScriptDetail{}, requestError(CodeInvalid, "script id is required")
	}
	script, err := c.store.loadScript(id)
	if err != nil {
		return ScriptDetail{}, err
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return ScriptDetail{}, requestError(CodeInvalid, "script name is required")
		}
		script.Name = name
	}
	if in.Version != nil {
		script.Version = strings.TrimSpace(*in.Version)
	}
	if in.Description != nil {
		script.Description = *in.Description
	}
	if in.Kind != nil && *in.Kind != "" {
		script.Kind = *in.Kind
	}
	if in.Format != nil {
		if !model.ValidScriptFormat(*in.Format) {
			return ScriptDetail{}, requestError(CodeInvalid, "unsupported script format %q", *in.Format)
		}
		script.Format = model.NormalizeScriptFormat(*in.Format)
	}
	if in.ItemID != nil {
		itemID := strings.TrimSpace(*in.ItemID)
		if itemID == "" {
			return ScriptDetail{}, requestError(CodeInvalid, "script item id is required")
		}
		script.ItemID = itemID
	}
	if in.TimeoutSeconds != nil {
		if *in.TimeoutSeconds < 0 {
			return ScriptDetail{}, requestError(CodeInvalid, "timeout_seconds must be non-negative")
		}
		script.Timeout = time.Duration(*in.TimeoutSeconds) * time.Second
	}
	if in.Enabled != nil {
		script.Enabled = *in.Enabled
	}
	if in.Code != nil {
		if strings.TrimSpace(*in.Code) == "" {
			return ScriptDetail{}, requestError(CodeInvalid, "script source is required")
		}
		script.Source = *in.Code
	} else if in.Source != nil {
		if strings.TrimSpace(*in.Source) == "" {
			return ScriptDetail{}, requestError(CodeInvalid, "script source is required")
		}
		script.Source = *in.Source
	}
	if err := c.store.putScript(script, c.now(), actorID, "script.update"); err != nil {
		return ScriptDetail{}, err
	}
	return scriptDetailOf(script), nil
}

// DeleteScript deletes a custom detection script (administrator only). Built-in
// scripts are protected from deletion and return CodeConflict so administrators
// can disable them instead.
func (c *Controller) DeleteScript(ctx context.Context, actorID, scriptID string) error {
	c.configMu.Lock()
	defer c.configMu.Unlock()
	if _, err := c.requireAdmin(actorID); err != nil {
		return err
	}
	id := strings.TrimSpace(scriptID)
	if id == "" {
		return requestError(CodeInvalid, "script id is required")
	}
	script, err := c.store.loadScript(id)
	if err != nil {
		return err
	}
	if isBuiltinScript(script) {
		return requestError(CodeConflict, "built-in scripts cannot be deleted; disable it instead")
	}
	return c.store.deleteScript(id, c.now(), actorID)
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// import and selection

func (c *Controller) runImport(ctx context.Context, in InputRequest, filter model.Filter) *importer.Report {
	opts := importer.Options{Filter: filter, SubStore: c.currentSubStore(), Fetch: c.cfg.Fetch}
	return importer.New(opts).Import(ctx, in.importerRequest())
}

// Keep public candidate metadata without retaining rejected proxy configurations.
func (c *Controller) runImportWithCandidates(ctx context.Context, in InputRequest, filter model.Filter) (*importer.Report, []NodeInfo) {
	candidates := []NodeInfo{}
	opts := importer.Options{Filter: filter, SubStore: c.currentSubStore(), Fetch: c.cfg.Fetch}
	opts.OnValidNode = func(node model.ProxyNode) {
		candidates = append(candidates, NodeInfo{InstanceID: node.InstanceID, Name: node.Name, Protocol: node.Protocol, Source: node.Source})
	}
	report := importer.New(opts).Import(ctx, in.importerRequest())
	return report, candidates
}

func redactedInput(in InputRequest, actual model.InputKind) model.InputSpec {
	kind := actual
	if kind == "" {
		kind = in.Kind
	}
	value := "inline"
	if kind == model.InputSubscriptionURL || in.Kind == model.InputSubscriptionURL {
		value = importer.HostRef(in.Value)
	}
	return model.InputSpec{Kind: kind, Value: value, FileName: in.FileName}
}

// buildSelection builds the control-level selection catalog from the native
// specs and the currently enabled scripts. When the selected backends are all
// local, their configured targets are used through engine.BuildSelection so an
// item no backend can run is offered as disabled instead of failing later.
// Remote backends carry their own target configuration, so item availability
// cannot be decided here and the static catalog is used.
func (c *Controller) buildSelection(ctx context.Context, requested []string, backendIDs []string) (model.ItemSelection, []string, error) {
	availability, known := c.backendItemAvailability(backendIDs)
	return c.buildSelectionFrom(ctx, requested, availability, known)
}

// buildVisibleSelection is buildSelection for a viewer: without an explicit
// backend list a non-administrator's availability is computed from the
// backends they can see, never from hidden ones.
func (c *Controller) buildVisibleSelection(ctx context.Context, requested []string, backendIDs []string, admin bool) (model.ItemSelection, []string, error) {
	if len(backendIDs) == 0 {
		visible, scoped, err := c.visibleBackendIDs(admin)
		if err != nil {
			return model.ItemSelection{}, nil, err
		}
		if scoped {
			if len(visible) == 0 {
				return c.buildSelectionFrom(ctx, requested, nil, false)
			}
			backendIDs = visible
		}
	}
	return c.buildSelection(ctx, requested, backendIDs)
}

func (c *Controller) buildSelectionFrom(ctx context.Context, requested []string, availability map[string]model.TestItem, known bool) (model.ItemSelection, []string, error) {
	scripts, err := c.store.listScripts()
	if err != nil {
		return model.ItemSelection{}, nil, err
	}
	customProbes, err := c.LoadStoredCustomProbes(ctx)
	if err != nil {
		return model.ItemSelection{}, nil, err
	}
	modelScripts := make([]model.Script, 0, len(scripts))
	for _, script := range scripts {
		modelScripts = append(modelScripts, script.Script)
	}
	selection := model.ItemSelection{}
	found := map[string]bool{}
	for _, spec := range engine.StaticSpecs() {
		item := spec.TestItem
		if known {
			if resolved, ok := availability[item.ID]; ok {
				item = resolved
			} else {
				item.Enabled = false
			}
		}
		selection.Offered = append(selection.Offered, item)
		found[item.ID] = true
	}
	for _, probe := range customProbes {
		itemID := probe.ItemID()
		if !probe.Enabled || itemID == "" || found[itemID] {
			continue
		}
		item := customProbeTestItem(probe)
		if known {
			if resolved, ok := availability[item.ID]; ok {
				item = resolved
			} else {
				item.Enabled = false
			}
		}
		selection.Offered = append(selection.Offered, item)
		found[item.ID] = true
	}
	for _, script := range modelScripts {
		if !script.Enabled || script.ItemID == "" || found[script.ItemID] {
			continue
		}
		item := scriptTestItem(script)
		if known {
			if resolved, ok := availability[item.ID]; ok {
				item = resolved
			} else {
				item.Enabled = false
			}
		}
		selection.Offered = append(selection.Offered, item)
		found[script.ItemID] = true
	}
	var unavailable []string
	if requested == nil {
		for _, item := range selection.Offered {
			if item.Enabled {
				selection.Selected = append(selection.Selected, item.ID)
			}
		}
		return selection, nil, nil
	}
	seen := map[string]bool{}
	for _, id := range requested {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		item, ok := selection.Item(id)
		if !ok {
			selection.Offered = append(selection.Offered, model.TestItem{
				ID: id, Label: id, Enabled: false, Description: "未注册或未启用的检测项",
			})
			unavailable = append(unavailable, id)
			continue
		}
		if !item.Enabled {
			unavailable = append(unavailable, id)
			continue
		}
		selection.Selected = append(selection.Selected, id)
	}
	return selection, unavailable, nil
}

// cachedAvailability holds the versioned item availability result for a
// canonical set of backend IDs. Callers must treat items as read-only.
type cachedAvailability struct {
	items map[string]model.TestItem
	known bool
}

// cachedCapabilities holds a short-TTL Capabilities() response for a backend.
type cachedCapabilities struct {
	caps      worker.Capabilities
	kind      model.BackendKind
	address   string
	expiresAt time.Time
}

type capsCall struct {
	done chan struct{}
	caps worker.Capabilities
	err  error
}

const capabilitiesCacheTTL = 30 * time.Second

func (c *Controller) invalidateCapabilities(backendID string) {
	if c == nil || backendID == "" {
		return
	}
	c.capsCacheMu.Lock()
	delete(c.capsCache, backendID)
	c.capsCacheMu.Unlock()
}

func (c *Controller) setCachedCapabilities(b Backend, caps worker.Capabilities) {
	if c == nil || b.ID == "" {
		return
	}
	c.capsCacheMu.Lock()
	if c.capsCache == nil {
		c.capsCache = map[string]cachedCapabilities{}
	}
	c.capsCache[b.ID] = cachedCapabilities{
		caps:      caps,
		kind:      b.Kind,
		address:   b.Address,
		expiresAt: c.now().Add(capabilitiesCacheTTL),
	}
	c.capsCacheMu.Unlock()
}

// backendCapabilities returns the managed executor's capabilities using a 30s
// in-process cache and singleflight-style deduplication to avoid repeating
// concurrent 3s RPCs on every invite/preview/paste. Only successful responses
// are cached; config updates, heartbeats and agent connect/disconnect events
// invalidate the entry immediately.
func (c *Controller) backendCapabilities(ctx context.Context, b Backend, m worker.ManagedExecutor) (worker.Capabilities, error) {
	now := c.now()
	c.capsCacheMu.RLock()
	entry, ok := c.capsCache[b.ID]
	c.capsCacheMu.RUnlock()
	if ok && entry.kind == b.Kind && entry.address == b.Address && now.Before(entry.expiresAt) {
		return entry.caps, nil
	}

	callKey := b.ID + "\x00" + string(b.Kind) + "\x00" + b.Address
	c.capsInflightMu.Lock()
	if c.capsInflight == nil {
		c.capsInflight = map[string]*capsCall{}
	}
	if call, waiting := c.capsInflight[callKey]; waiting {
		c.capsInflightMu.Unlock()
		select {
		case <-call.done:
			return call.caps, call.err
		case <-ctx.Done():
			return worker.Capabilities{}, ctx.Err()
		}
	}
	call := &capsCall{done: make(chan struct{})}
	c.capsInflight[callKey] = call
	c.capsInflightMu.Unlock()

	go func() {
		defer func() {
			c.capsInflightMu.Lock()
			delete(c.capsInflight, callKey)
			c.capsInflightMu.Unlock()
			close(call.done)
		}()
		timeout, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		caps, err := m.Capabilities(timeout)
		cancel()
		call.caps, call.err = caps, err
		if err == nil {
			c.setCachedCapabilities(b, caps)
		}
	}()

	select {
	case <-call.done:
		return call.caps, call.err
	case <-ctx.Done():
		return worker.Capabilities{}, ctx.Err()
	}
}

func availabilityCacheKey(backendIDs []string) string {
	if len(backendIDs) == 0 {
		return "*"
	}
	ids := make([]string, 0, len(backendIDs))
	seen := make(map[string]bool, len(backendIDs))
	for _, id := range backendIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return "*"
	}
	sort.Strings(ids)
	return strings.Join(ids, "\x00")
}

// backendItemAvailability resolves the union of targets declared by the
// selected backends. The bool is false when availability cannot be decided:
// no backend is selected, a backend is missing, or one of them is remote. A
// union means an item is offered while at least one selected backend can run
// it; per-backend failures remain visible in the result.
func (c *Controller) backendItemAvailability(backendIDs []string) (map[string]model.TestItem, bool) {
	key := availabilityCacheKey(backendIDs)
	ver := c.store.catalogVersion()
	c.availCacheMu.RLock()
	if c.availCacheVer == ver && c.availCache != nil {
		if hit, ok := c.availCache[key]; ok {
			c.availCacheMu.RUnlock()
			return hit.items, hit.known
		}
	}
	c.availCacheMu.RUnlock()

	var (
		backends []Backend
		err      error
	)
	if len(backendIDs) == 0 {
		backends, err = c.store.listBackends()
		if err != nil {
			return nil, false
		}
	} else {
		seen := map[string]bool{}
		for _, id := range backendIDs {
			id = strings.TrimSpace(id)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			backend, err := c.store.loadBackend(id)
			if err != nil {
				return nil, false
			}
			backends = append(backends, backend)
		}
	}
	if len(backends) == 0 {
		return nil, false
	}
	var targets []engine.Target
	var slaves []string
	hasControlled := false
	for _, backend := range backends {
		if backend.Kind == model.BackendMiaoSpeed {
			slaves = append(slaves, backend.ID)
			continue
		}
		if backend.Kind != model.BackendLocal && backend.Kind != model.BackendAgent {
			c.storeAvailabilityCache(ver, key, nil, false)
			return nil, false
		}
		hasControlled = true
		targets = append(targets, backend.Targets...)
	}
	customProbes := c.loadedCustomProbesBestEffort(context.Background())
	eng := engine.New(engine.Config{Targets: targets, CustomProbes: customProbes}, nil)
	availability := map[string]model.TestItem{}
	for _, item := range eng.BuildSelection(nil).Offered {
		item.Enabled = hasControlled && item.Enabled
		for _, id := range slaves {
			if supports := c.slaveSupportsFor(id); supports != nil && supports(item.ID) {
				item.Enabled = true
				break
			}
		}
		availability[item.ID] = item
	}
	if scripts, sErr := c.store.listScripts(); sErr == nil {
		for _, s := range scripts {
			if !s.Enabled || s.ItemID == "" {
				continue
			}
			if _, exists := availability[s.ItemID]; exists {
				continue
			}
			item := scriptTestItem(s.Script)
			item.Enabled = hasControlled
			for _, id := range slaves {
				if supports := c.slaveSupportsFor(id); supports != nil && supports(item.ID) {
					item.Enabled = true
					break
				}
			}
			availability[item.ID] = item
		}
	}
	c.storeAvailabilityCache(ver, key, availability, true)
	return availability, true
}

func (c *Controller) storeAvailabilityCache(ver uint64, key string, items map[string]model.TestItem, known bool) {
	if c.store.catalogVersion() != ver {
		return
	}
	c.availCacheMu.Lock()
	defer c.availCacheMu.Unlock()
	if c.store.catalogVersion() != ver {
		return
	}
	if c.availCacheVer != ver || c.availCache == nil {
		c.availCacheVer = ver
		c.availCache = make(map[string]cachedAvailability, 8)
	}
	c.availCache[key] = cachedAvailability{items: items, known: known}
}

func customProbeTestItem(probe model.CustomProbe) model.TestItem {
	desc := strings.TrimSpace(probe.Description)
	if desc == "" {
		desc = fmt.Sprintf("经节点发起自定义 HTTP 探测（%s）", probe.EffectiveMethod())
	}
	return model.TestItem{
		ID:          probe.ItemID(),
		Label:       probe.Name,
		LabelEN:     strings.TrimSpace(probe.NameEN),
		Description: desc,
		Kind:        model.MetricService,
		Unit:        model.UnitText,
		Direction:   model.DirectionNone,
		Version:     engine.Version,
		Category:    engine.CategoryService,
		Group:       strings.TrimSpace(probe.Group),
		Enabled:     probe.Enabled,
	}
}

func scriptTestItem(script model.Script) model.TestItem {
	return model.TestItem{
		ID: script.ItemID, Label: script.Name, Description: script.Description,
		Kind: model.MetricScript, Unit: model.UnitText, Version: script.Version,
		Category: engine.CategoryScript, ScriptID: script.ID, Enabled: script.Enabled,
	}
}

func frozenScripts(all []Script, selection model.ItemSelection) []Script {
	wanted := map[string]bool{}
	for _, id := range selection.Selected {
		if item, ok := selection.Item(id); ok && item.ScriptID != "" {
			wanted[item.ScriptID] = true
		}
	}
	var out []Script
	for _, script := range all {
		if wanted[script.ID] {
			out = append(out, script)
		}
	}
	return out
}

func scriptsForExecution(ctx context.Context, rec *taskRecord, store *Store) ([]engine.ScriptSource, error) {
	current, err := store.listScripts()
	if err != nil {
		return nil, err
	}
	byID := map[string]Script{}
	for _, script := range current {
		byID[script.ID] = script
	}
	out := make([]engine.ScriptSource, 0, len(rec.Scripts))
	for _, frozen := range rec.Scripts {
		descriptor := frozen.Script
		if live, ok := byID[frozen.ID]; ok {
			descriptor.Enabled = live.Enabled
		} else {
			descriptor.Enabled = false
		}
		out = append(out, engine.ScriptSource{Script: descriptor, Source: frozen.Source})
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// preview and submission

func (c *Controller) backendViewsFor(ctx context.Context, ids []string) ([]BackendView, error) {
	if len(ids) == 0 {
		list, err := c.store.listBackends()
		if err != nil {
			return nil, err
		}
		out := make([]BackendView, 0, len(list))
		for _, backend := range list {
			if backend.Kind != model.BackendMiaoSpeed || c.slaveSupportsFor(backend.ID) != nil {
				out = append(out, backendView(backend))
			}
		}
		return out, nil
	}
	out := make([]BackendView, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		backend, err := c.store.loadBackend(id)
		if err != nil {
			if IsCode(err, CodeNotFound) {
				return nil, requestError(CodeInvalid, "unknown backend %q", id)
			}
			return nil, err
		}
		if backend.Kind != model.BackendMiaoSpeed || c.slaveSupportsFor(backend.ID) != nil {
			out = append(out, backendView(backend))
		}
	}
	return out, nil
}

func (c *Controller) validateBackends(ids []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		backend, err := c.store.loadBackend(id)
		if err != nil {
			if IsCode(err, CodeNotFound) {
				return nil, requestError(CodeInvalid, "unknown backend %q", id)
			}
			return nil, err
		}
		if backend.Kind == model.BackendMiaoSpeed && c.slaveSupportsFor(id) == nil {
			return nil, requestError(CodeInvalid, "slave %q is no longer configured", id)
		}
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil, requestError(CodeInvalid, "at least one backend is required")
	}
	return out, nil
}

// Submit creates a task. Authorization and the selected items are re-checked
// immediately before the task is persisted and queued (R5).
func (c *Controller) Submit(ctx context.Context, actorID string, req SubmitRequest) (model.TaskStatus, error) {
	return c.submit(ctx, actorID, req, "")
}

// DirectSubmit runs atomic one-step direct task admission with Direct=true.
func (c *Controller) DirectSubmit(ctx context.Context, actorID string, req SubmitRequest) (model.TaskStatus, error) {
	req.Direct = true
	return c.submit(ctx, actorID, req, "")
}

func importTaskFailure(report *importer.Report, taskID string) *model.Failure {
	if len(report.Failures) > 0 {
		failure := report.Failures[0]
		failure.TaskID = taskID
		return &failure
	}
	if len(report.Nodes) == 0 {
		return &model.Failure{
			Code: importer.CodeEmptyNodeSet, Owner: model.OwnerInput, TaskID: taskID,
			Message: "no usable nodes were imported",
		}
	}
	return nil
}

// SubInfoRequest queries a subscription URL's Subscription-Userinfo header
// without downloading or testing proxy nodes.
type SubInfoRequest struct {
	URL     string `json:"url"`
	GroupID string `json:"group_id,omitempty"`
}

// SubInfoResponse returns sanitized traffic and expiration metadata extracted
// from Subscription-Userinfo without ever echoing the raw subscription URL.
type SubInfoResponse struct {
	Available        bool                        `json:"available"`
	Source           string                      `json:"source,omitempty"`
	SubscriptionInfo *model.SubscriptionUserInfo `json:"subscription_info,omitempty"`
	Message          string                      `json:"message,omitempty"`
}

// SubInfo performs a lightweight Subscription-Userinfo lookup for a personal-scope caller.
func (c *Controller) SubInfo(ctx context.Context, actor, rawURL string) (SubInfoResponse, error) {
	return c.SubInfoScoped(ctx, actor, "", rawURL)
}

// SubInfoScoped performs a lightweight Subscription-Userinfo lookup enforcing
// either personal authorization or group membership when groupID is non-empty.
func (c *Controller) SubInfoScoped(ctx context.Context, actor, groupID, rawURL string) (SubInfoResponse, error) {
	if _, _, err := c.scopeActor(ctx, actor, groupID, false); err != nil {
		return SubInfoResponse{}, err
	}
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return SubInfoResponse{}, requestError(CodeInvalid, "subscription url is required")
	}
	imp := importer.New(importer.Options{SubStore: c.currentSubStore(), Fetch: c.cfg.Fetch})
	info, err := imp.FetchSubInfo(ctx, rawURL)
	if err != nil {
		return SubInfoResponse{}, requestError(CodeInvalid, "%s", importer.Redact(err.Error()))
	}
	src := importer.HostRef(rawURL)
	if info == nil {
		return SubInfoResponse{
			Available: false,
			Source:    src,
			Message:   "该订阅未提供流量信息",
		}, nil
	}
	return SubInfoResponse{
		Available:        true,
		Source:           src,
		SubscriptionInfo: info,
	}, nil
}

func (c *Controller) backendNames(ctx context.Context, ids []string) map[string]string {
	names := make(map[string]string, len(ids))
	for index, id := range ids {
		var label string
		err := c.store.db.QueryRowContext(ctx, "SELECT json_extract(data,'$.name') FROM backends WHERE id=?", id).Scan(&label)
		if err != nil || label == "" || label == id {
			label = fmt.Sprintf("执行位置 %d", index+1)
			if id == "local" {
				label = "本机"
			}
		}
		names[id] = netinfo.Mask(label)
	}
	return names
}
func testTitle(s model.ItemSelection) string {
	categories := make(map[string]bool)
	for _, id := range s.Selected {
		if item, ok := s.Item(id); ok {
			if len(s.Selected) == 1 && item.Label != "" {
				return netinfo.Mask(item.Label)
			}
			categories[item.Category] = true
		}
	}
	switch {
	case categories["bandwidth"] && categories["service"]:
		return "综合节点检测"
	case categories["bandwidth"]:
		return "节点测速"
	case categories["service"] && categories["topology"]:
		return "拓扑与服务检测"
	case categories["service"]:
		return "服务可用性检测"
	case categories["topology"]:
		return "网络拓扑检测"
	case len(categories) == 1 && categories["connectivity"]:
		return "连通性检测"
	default:
		return "节点检测"
	}
}
func selectedLabels(selection model.ItemSelection) []string {
	labels := make([]string, 0, len(selection.Selected))
	for _, id := range selection.Selected {
		label := "扩展检测"
		if item, ok := selection.Item(id); ok && item.Label != "" {
			label = item.Label
		}
		labels = append(labels, label)
	}
	return labels
}
func statusOf(rec *taskRecord) model.TaskStatus {
	st := model.TaskStatus{
		ReportNumber: rec.ReportNumber, Title: testTitle(rec.Task.Selection), Backends: rec.Task.Backends, ItemLabels: selectedLabels(rec.Task.Selection), TaskID: rec.Task.ID, GroupID: rec.GroupID, ActorID: rec.Task.UserID, CreatedAt: rec.Task.CreatedAt, State: rec.Task.State, Progress: rec.Task.Progress,
		Failure: publicFailure(rec.Task.Failure), UpdatedAt: rec.Task.UpdatedAt,
	}
	st.SourceKind, st.SourceLabel = taskSource(rec)
	st.SplitBackendProgress()
	return st
}

// SourceKindRule marks a task submitted from a saved rule.
const SourceKindRule = "rule"

// taskSource names a task's node source without revealing the input: the
// rule marker or the input kind, and the uploaded file's base name for
// file inputs. Subscription URLs, hosts and inline text are never returned;
// the rule name is added by the caller once the reader may see the rule.
func taskSource(rec *taskRecord) (kind, label string) {
	if rec.RuleID != "" {
		return SourceKindRule, ""
	}
	kind = string(rec.Task.Input.Kind)
	if kind == string(model.InputSubscriptionURL) {
		return kind, ""
	}
	name := strings.TrimSpace(rec.Task.Input.FileName)
	if name == "" {
		name = strings.TrimSpace(rec.Input.FileName)
	}
	if name == "" {
		return kind, ""
	}
	if strings.Contains(name, "://") || strings.ContainsAny(name, "?&=@") {
		return kind, ""
	}
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	return kind, truncateRunes(netinfo.Mask(name), 64)
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// ---------------------------------------------------------------------------
// reading tasks

// Status returns task lifecycle state to its owner or an administrator.
func (c *Controller) Status(ctx context.Context, actorID, taskID string) (model.TaskStatus, error) {
	status, _, err := c.status(ctx, actorID, taskID)
	return status, err
}

// TaskStatusView is the GET /v1/tasks/{id} response: the unchanged task
// status plus the per-backend run states shared with /result. BackendRuns is
// omitted for finalized zero-retention tasks, which keep no persisted runs.
type TaskStatusView struct {
	model.TaskStatus
	DiagnosticMode string       `json:"diagnostic_mode,omitempty"`
	SubscriptionID string       `json:"subscription_id,omitempty"`
	ScheduleID     string       `json:"schedule_id,omitempty"`
	BackendRuns    []BackendRun `json:"backend_runs,omitempty"`
	// Estimate is the sum of every backend's quota estimate frozen at
	// confirmation (read-only). It is omitted when the task has no budget.
	Estimate *GroupLimits `json:"estimate,omitempty"`
	// CanExportNodes is true only when the caller is the task initiator and
	// raw node snapshots are retained and available for export.
	CanExportNodes bool `json:"can_export_nodes,omitempty"`
}

// canExportTaskNodes reports whether actorID is authorized to export raw node
// configurations from rec. Access is restricted to the task initiator, and for
// protected group-subscription tasks (GroupID != "" && SubscriptionID != "")
// additionally requires group management privilege so non-admin group members
// cannot extract raw credentials from group subscriptions they cannot edit.
func (c *Controller) canExportTaskNodes(ctx context.Context, actorID string, rec *taskRecord) bool {
	if rec == nil || actorID == "" {
		return false
	}
	resolved := actorID
	if validTelegramID(resolved) {
		var err error
		resolved, err = c.ResolveTelegram(ctx, resolved)
		if err != nil {
			return false
		}
	}
	if rec.Task.UserID != resolved {
		return false
	}
	if rec.GroupID != "" && rec.SubscriptionID != "" {
		_, _, isAdmin, err := c.scopeActorWithRole(ctx, resolved, rec.GroupID, false)
		if err != nil || !isAdmin {
			return false
		}
	}
	return true
}

func (c *Controller) canExportNodes(ctx context.Context, actorID string, rec *taskRecord, ephemeral bool) bool {
	if rec == nil || ephemeral || len(rec.Nodes) == 0 || actorID == "" {
		return false
	}
	return c.canExportTaskNodes(ctx, actorID, rec)
}

// StatusView returns Status together with each task backend's run state.
func (c *Controller) StatusView(ctx context.Context, actorID, taskID string) (TaskStatusView, error) {
	status, rec, err := c.status(ctx, actorID, taskID)
	if err != nil {
		return TaskStatusView{}, err
	}
	view := TaskStatusView{TaskStatus: status}
	if rec == nil {
		return view, nil
	}
	view.DiagnosticMode = rec.Params.Diagnostic
	view.SubscriptionID = rec.SubscriptionID
	view.ScheduleID = rec.ScheduleID
	view.CanExportNodes = c.canExportNodes(ctx, actorID, rec, status.Ephemeral)
	if view.BackendRuns, err = c.backendRuns(rec); err != nil {
		return TaskStatusView{}, err
	}
	for i := range view.BackendRuns {
		if f := view.BackendRuns[i].Failure; f != nil {
			f.Message = netinfo.Mask(f.Message)
		}
	}
	if view.Estimate, err = c.taskEstimate(ctx, rec.Task.ID); err != nil {
		return TaskStatusView{}, err
	}
	return view, nil
}

// status resolves a task's status; rec is nil for finalized zero-retention
// tasks served from memory.
func (c *Controller) status(ctx context.Context, actorID, taskID string) (model.TaskStatus, *taskRecord, error) {
	if entry, ok := c.getEphemeral(taskID); ok {
		if err := c.authorizeEphemeral(ctx, actorID, entry, false); err != nil {
			return model.TaskStatus{}, nil, err
		}
		return entry.Status, nil, nil
	}
	rec, err := c.viewTask(ctx, actorID, taskID)
	if err != nil {
		return model.TaskStatus{}, nil, err
	}
	status := statusOf(rec)
	if rec.RuleID != "" {
		// The rule name is shown only to readers who may see the rule.
		if rule, err := c.visibleRule(ctx, actorID, rec.RuleID); err == nil {
			status.SourceLabel = truncateRunes(strings.TrimSpace(rule.Name), 64)
		}
	}
	if c.isEphemeralPending(taskID) {
		status.Ephemeral = true
	}
	if status.State == model.TaskPending {
		if pos, length := c.scheduler.queuePosition(taskID); pos > 0 {
			status.QueuePosition = pos
			status.QueueLength = length
		}
	}
	status.BackendNames = c.backendNames(ctx, rec.Task.Backends)
	if status.Progress.NodesTotal == 0 && len(rec.Nodes) > 0 {
		status.Progress.NodesTotal = len(rec.Nodes)
		expected := len(rec.Task.Selection.Selected) * len(rec.Task.Backends)
		err = c.store.db.QueryRowContext(ctx, `SELECT count(*) FROM (SELECT m.node_id FROM measurements m JOIN task_backends b ON m.task_id=b.task_id AND m.backend_id=b.backend_id WHERE m.task_id=? AND (m.attempt=b.attempt OR m.attempt=0) GROUP BY m.node_id HAVING count(*)=?)`, taskID, expected).Scan(&status.Progress.NodesDone)
	}
	return status, rec, err
}

// backendRuns returns one run per task backend in task order; backends
// without a persisted run are reported as pending. Failure messages are raw.
func (c *Controller) backendRuns(rec *taskRecord) ([]BackendRun, error) {
	runs, err := c.store.loadBackendRuns(rec.Task.ID)
	if err != nil {
		return nil, err
	}
	out := make([]BackendRun, 0, len(rec.Task.Backends))
	for _, id := range rec.Task.Backends {
		run := runs[id]
		if run.BackendID == "" {
			run.BackendID = id
			run.State = RunPending
		}
		out = append(out, run)
	}
	return out, nil
}

// Tasks lists the caller's tasks (all tasks for administrators).
func (c *Controller) Tasks(ctx context.Context, actorID string) ([]model.TaskStatus, error) {
	return c.ScopedTasks(ctx, actorID, "")
}

func (c *Controller) readableResult(ctx context.Context, actorID, taskID string) (*ephemeralEntry, *taskRecord, error) {
	if entry, ok := c.getEphemeral(taskID); ok {
		return entry, nil, c.authorizeEphemeral(ctx, actorID, entry, false)
	}
	rec, err := c.viewTask(ctx, actorID, taskID)
	return nil, rec, err
}

// ResultGroupID rechecks access to full result details before a report is sent
// and identifies its group (empty for personal tasks), without loading measurements.
func (c *Controller) ResultGroupID(ctx context.Context, actorID, taskID string) (string, error) {
	entry, rec, err := c.readableResult(ctx, actorID, taskID)
	if err != nil {
		return "", err
	}
	if entry != nil {
		return entry.Result.GroupID, nil
	}
	return rec.GroupID, nil
}

// Result returns the structured result shared with the report renderer (R3).
func (c *Controller) Result(ctx context.Context, actorID, taskID string) (TaskResult, error) {
	entry, rec, err := c.readableResult(ctx, actorID, taskID)
	if err != nil {
		return TaskResult{}, err
	}
	if entry != nil {
		return diagnosticProjection(entry.Result, false), nil
	}
	measurements, err := c.store.loadMeasurements(taskID)
	if err != nil {
		return TaskResult{}, err
	}
	scriptRuns, err := c.store.loadScriptRuns(taskID)
	if err != nil {
		return TaskResult{}, err
	}
	runs, err := c.backendRuns(rec)
	if err != nil {
		return TaskResult{}, err
	}
	sortMeasurements(measurements, rec.Nodes, rec.Task.Selection, rec.Task.Backends)
	nodeOrder := make([]string, len(rec.Nodes))
	nodeProtocols := make(map[string]string, len(rec.Nodes))
	nodeNames := make(map[string]string, len(rec.Nodes))
	for i, node := range rec.Nodes {
		nodeOrder[i] = node.InstanceID
		nodeNames[node.InstanceID] = node.Name
		nodeProtocols[node.InstanceID] = node.Protocol
	}
	keys, err := c.nodeKeys(ctx, rec)
	if err != nil {
		return TaskResult{}, err
	}
	result := TaskResult{StartedAt: rec.Task.Progress.StartedAt, NodeKeys: keys, ActorID: rec.Task.UserID, GroupID: rec.GroupID, CreatedAt: rec.Task.CreatedAt, SortBy: rec.Params.SortBy,
		SubscriptionID: rec.SubscriptionID, ScheduleID: rec.ScheduleID,
		ResultSet: model.ResultSet{
			BackendNames: c.backendNames(ctx, rec.Task.Backends), TaskID: taskID, State: rec.Task.State, NodeOrder: nodeOrder, NodeNames: nodeNames, NodeProtocols: nodeProtocols,
			SelectedItems: append([]string(nil), rec.Task.Selection.Selected...),
			Backends:      append([]string(nil), rec.Task.Backends...),
			Selection:     rec.Task.Selection,
			Measurements:  measurements, Failure: rec.Task.Failure, GeneratedAt: rec.Task.UpdatedAt,
		},
		ScriptRuns: scriptRuns,
	}
	if len(runs) > 0 {
		result.BackendRuns = runs
	}
	if result.BackendSpeed, err = c.frozenSpeeds(ctx, taskID); err != nil {
		return TaskResult{}, err
	}
	c.populateResultMeta(ctx, rec, &result)
	if c.isEphemeralPending(taskID) {
		result.Ephemeral = true
	}
	result.CanExportNodes = c.canExportNodes(ctx, actorID, rec, result.Ephemeral)
	if result.CanExportNodes {
		params := normalizedParams(rec.Params)
		result.DiagnosticParams = &Params{
			LatencySamples: params.LatencySamples, TimeoutSeconds: params.TimeoutSeconds,
			SingleTimeoutSeconds: params.SingleTimeoutSeconds,
			DownloadSeconds:      params.DownloadSeconds, UploadSeconds: params.UploadSeconds,
		}
	}
	c.publicResult(&result, rec.Nodes)
	return diagnosticProjection(result, result.CanExportNodes), nil
}

func sortMeasurements(list []model.Measurement, nodes []model.ProxyNode, selection model.ItemSelection, backends []string) {
	nodeRank := map[string]int{}
	for i, node := range nodes {
		nodeRank[node.InstanceID] = i
	}
	itemRank := map[string]int{}
	for i, id := range selection.Selected {
		if _, ok := itemRank[id]; !ok {
			itemRank[id] = i
		}
	}
	backendRank := map[string]int{}
	for i, id := range backends {
		backendRank[id] = i
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if ra, rb := nodeRank[a.NodeID], nodeRank[b.NodeID]; ra != rb {
			return ra < rb
		}
		if ra, rb := itemRank[a.ItemID], itemRank[b.ItemID]; ra != rb {
			return ra < rb
		}
		return backendRank[a.BackendID] < backendRank[b.BackendID]
	})
}

// ---------------------------------------------------------------------------
// rules and retest

// SaveRule stores reusable filter, item, speed and backend parameters (R4).
func (c *Controller) SaveRule(ctx context.Context, actorID string, in RuleInput) (Rule, error) {
	actorID, g, err := c.scopeActor(ctx, actorID, in.GroupID, in.GroupID != "")
	if err != nil {
		return Rule{}, err
	}
	backends, err := c.authorizeBackends(ctx, actorID, g, in.Backends)
	if err != nil {
		return Rule{}, err
	}
	if err := in.Filter.Validate(); err != nil {
		return Rule{}, requestError(CodeInvalid, "invalid filter: %s", err.Error())
	}
	if in.PerNodeLimit != nil && (in.PerNodeLimit.DownloadBytes < 0 || in.PerNodeLimit.UploadBytes < 0) {
		return Rule{}, requestError(CodeInvalid, "payload limits must be non-negative")
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Rule{}, requestError(CodeInvalid, "rule name is required")
	}
	description := strings.TrimSpace(in.Description)
	if len([]rune(description)) > 200 {
		return Rule{}, requestError(CodeInvalid, "rule description must be at most 200 characters")
	}
	sortBy := strings.ToLower(strings.TrimSpace(in.SortBy))
	if !model.ValidSortBy(sortBy) {
		return Rule{}, requestError(CodeInvalid, "sort_by: unsupported sort order %q", in.SortBy)
	}
	selection, unavailable, err := c.buildSelection(ctx, in.Items, in.Backends)
	if err != nil {
		return Rule{}, err
	}
	if len(in.Items) > 0 && len(unavailable) > 0 {
		return Rule{}, &RequestError{Code: CodeItemDisabled, Message: "selected test item is not available", Details: unavailable}
	}
	params := Params{}
	if in.Params != nil {
		params = *in.Params
	}
	if sortBy != "" && strings.TrimSpace(params.SortBy) == "" {
		params.SortBy = sortBy
	} else if sortBy == "" && strings.TrimSpace(params.SortBy) != "" {
		sortBy = strings.ToLower(strings.TrimSpace(params.SortBy))
	}
	if params.Diagnostic != "" {
		return Rule{}, requestError(CodeInvalid, "choose diagnostics explicitly for each task")
	}
	if err = validateParams(params); err != nil {
		return Rule{}, err
	}
	// Durations stay as entered (zero: backend default) and use the same
	// limit check as submission, retest and rule use.
	if err = c.checkSpeed(ctx, params, backends); err != nil {
		return Rule{}, err
	}
	if err = c.checkConcurrency(ctx, g, params, backends); err != nil {
		return Rule{}, err
	}
	params = normalizedParams(params)
	now := c.now()
	rule := Rule{
		ID: newID("rule"), GroupID: in.GroupID, PerNodeLimit: in.PerNodeLimit, OwnerID: actorID, Name: name,
		Description: description, IsDefault: in.IsDefault, SortBy: sortBy,
		Filter: in.Filter, Items: selection.Selected, Backends: backends,
		Params: params, CreatedAt: now, UpdatedAt: now,
	}
	action := "rule.create"
	if in.ID != "" {
		old, err := c.store.loadRule(in.ID)
		if err != nil {
			return Rule{}, err
		}
		if old.GroupID != in.GroupID || (old.GroupID == "" && old.OwnerID != actorID) {
			return Rule{}, requestError(CodeForbidden, "rule is outside your scope")
		}
		rule.ID, rule.OwnerID, rule.CreatedAt = old.ID, old.OwnerID, old.CreatedAt
		action = "rule.update"
	}
	if err := c.store.putRule(ctx, actorID, action, rule, g, now); err != nil {
		return Rule{}, err
	}
	return c.store.loadRule(rule.ID)
}

// Rules lists the caller's rules (all rules for administrators).
func (c *Controller) Rules(ctx context.Context, actorID string) ([]Rule, error) {
	return c.ScopedRules(ctx, actorID, "")
}

// SubmitRule creates a task from a saved rule and a new input.
func (c *Controller) SubmitRule(ctx context.Context, actorID, ruleID string, in InputRequest) (model.TaskStatus, error) {
	return c.SubmitRuleWithOptions(ctx, actorID, ruleID, RuleSubmitRequest{Input: &in})
}

// SubmitRuleWithOptions creates a task from a saved rule with optional per-run
// filter, params, ephemeral, continuation and direct-launch overrides.
func (c *Controller) SubmitRuleWithOptions(ctx context.Context, actorID, ruleID string, req RuleSubmitRequest) (model.TaskStatus, error) {
	rule, err := c.visibleRule(ctx, actorID, ruleID)
	if err != nil {
		return model.TaskStatus{}, err
	}
	in := InputRequest{Kind: req.Kind, Value: req.Value, FileName: req.FileName}
	if req.Input != nil {
		in = *req.Input
	}
	filter := rule.Filter
	if req.Filter != nil {
		filter = *req.Filter
	}
	params := rule.Params
	if req.Params != nil {
		params = *req.Params
		if params.SortBy == "" {
			params.SortBy = rule.Params.SortBy
		}
		if params.BackendMode == "" {
			params.BackendMode = rule.Params.BackendMode
		}
	}
	if params.SortBy == "" && rule.SortBy != "" {
		params.SortBy = rule.SortBy
	}
	perNodeLimit := rule.PerNodeLimit
	if req.PerNodeLimit != nil {
		perNodeLimit = req.PerNodeLimit
	}
	return c.submitDirect(ctx, actorID, SubmitRequest{
		GroupID:        rule.GroupID,
		ContinuationID: req.ContinuationID,
		PerNodeLimit:   perNodeLimit,
		Input:          in,
		Filter:         filter,
		Items:          rule.Items,
		Backends:       rule.Backends,
		Params:         &params,
		RuleID:         rule.ID,
		Ephemeral:      req.Ephemeral,
		Direct:         req.Direct,
	}, "", false)
}

// Retest re-reads the original input and creates a new task with the original
// conditions (R4). Import errors are recorded on the new task so a now-invalid
// subscription is visible.
func (c *Controller) Retest(ctx context.Context, actorID, taskID string) (model.TaskStatus, error) {
	return c.RetestWithOptions(ctx, actorID, taskID, RetestRequest{})
}

// RetestWithOptions retests either the original full input or, when
// req.FailedOnly is true, only the nodes from persisted task_nodes snapshots
// that did not succeed completely on the original task.
func (c *Controller) RetestWithOptions(ctx context.Context, actorID, taskID string, req RetestRequest) (model.TaskStatus, error) {
	rec, err := c.actionTask(ctx, actorID, taskID, false)
	if err != nil {
		if IsCode(err, CodeNotFound) {
			if entry, ok := c.getEphemeral(taskID); ok {
				if authErr := c.authorizeEphemeral(ctx, actorID, entry, false); authErr != nil {
					return model.TaskStatus{}, authErr
				}
				resolved := actorID
				if validTelegramID(resolved) {
					var rErr error
					resolved, rErr = c.ResolveTelegram(ctx, resolved)
					if rErr != nil {
						return model.TaskStatus{}, rErr
					}
				}
				if entry.ActorID != resolved {
					return model.TaskStatus{}, requestError(CodeForbidden, "only the initiator can reuse this private input")
				}
				return model.TaskStatus{}, requestError(CodeNotFound, "task snapshot is not retained and cannot be retested")
			}
		}
		return model.TaskStatus{}, err
	}
	params := rec.Params
	// A diagnostic may cover only one node of the original subscription.
	// Never let a quick rerun expand it or silently adopt a new offer.
	if params.Diagnostic != "" && (req.Diagnostic == "" || req.DiagnosticVersions == nil) {
		return model.TaskStatus{}, diagnosticReviewRequired()
	}
	submitCtx := ctx
	if rec.SubscriptionID != "" {
		submitCtx = withTrustedSubscriptionRun(ctx, rec.SubscriptionID)
	}
	if req.Diagnostic != "" {
		if req.FailedOnly || len(rec.Nodes) == 0 {
			return model.TaskStatus{}, requestError(CodeInvalid, "diagnostic needs a retained node snapshot")
		}
		params.Diagnostic = req.Diagnostic
		params.DiagnosticRevision = ""
		nodes := rec.Nodes
		if req.NodeID != "" {
			nodes = nil
			for _, n := range rec.Nodes {
				if n.InstanceID == req.NodeID {
					nodes = []model.ProxyNode{n}
					break
				}
			}
			if len(nodes) == 0 {
				return model.TaskStatus{}, requestError(CodeNotFound, "node not found")
			}
		}
		inRef := rec.Task.Input
		return c.submitDirectWithNodes(submitCtx, actorID, SubmitRequest{
			DiagnosticVersions: req.DiagnosticVersions,
			ContinuationID:     req.ContinuationID,
			GroupID:            rec.GroupID,
			PerNodeLimit:       rec.PerNodeLimit,
			Input:              rec.Input,
			Filter:             rec.Task.Filter,
			Items:              diagnosticItems(req.Diagnostic, rec.Task.Selection.Selected),
			Backends:           rec.Task.Backends,
			Params:             &params,
			SubscriptionID:     rec.SubscriptionID,
		}, rec.Task.ID, false, nodes, &inRef, rec.Resolver)
	}
	submitReq := SubmitRequest{
		GroupID:        rec.GroupID,
		PerNodeLimit:   rec.PerNodeLimit,
		Input:          rec.Input,
		Filter:         rec.Task.Filter,
		Items:          rec.Task.Selection.Selected,
		Backends:       rec.Task.Backends,
		Params:         &params,
		RuleID:         rec.RuleID,
		SubscriptionID: rec.SubscriptionID,
	}
	if !req.FailedOnly && len(req.NodeIDs) == 0 {
		return c.submit(submitCtx, actorID, submitReq, rec.Task.ID)
	}
	if len(rec.Nodes) == 0 {
		return model.TaskStatus{}, requestError(CodeNotFound, "task node snapshots are not available for retest")
	}
	candidates := rec.Nodes
	if req.FailedOnly {
		measurements, err := c.store.loadMeasurements(rec.Task.ID)
		if err != nil {
			return model.TaskStatus{}, err
		}
		for i := range measurements {
			model.ReviewServiceEvidence(&measurements[i])
		}
		candidates = selectFailedNodes(rec.Nodes, measurements, len(rec.Task.Selection.Selected)*len(rec.Task.Backends))
		if len(candidates) == 0 {
			return model.TaskStatus{}, requestError(CodeInvalid, "no failed nodes to retest")
		}
	}
	if len(req.NodeIDs) > 0 {
		selected, err := filterSelectedNodes(candidates, req.NodeIDs)
		if err != nil {
			return model.TaskStatus{}, err
		}
		candidates = selected
	}
	inRef := rec.Task.Input
	return c.submitDirectWithNodes(submitCtx, actorID, submitReq, rec.Task.ID, false, candidates, &inRef, rec.Resolver)
}

func selectFailedNodes(nodes []model.ProxyNode, measurements []model.Measurement, expectedPerNode int) []model.ProxyNode {
	type nodeStats struct {
		recorded  int
		completed int
		failed    int
	}
	stats := make(map[string]*nodeStats, len(nodes))
	for _, m := range measurements {
		s := stats[m.NodeID]
		if s == nil {
			s = &nodeStats{}
			stats[m.NodeID] = s
		}
		s.recorded++
		if observationCompleted(m) {
			s.completed++
		} else if m.Status != model.StatusSkipped {
			s.failed++
		}
	}
	var out []model.ProxyNode
	for _, n := range nodes {
		s := stats[n.InstanceID]
		if s == nil || s.failed > 0 || s.completed == 0 || (expectedPerNode > 0 && s.recorded < expectedPerNode) {
			out = append(out, n)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// dispatch and receipts

type taskLockEntry struct {
	mu   sync.Mutex
	refs int
}

// lockTask acquires the per-task mutex and returns an unlock function that
// reclaims the map entry once no other goroutine references it.
func (c *Controller) lockTask(taskID string) func() {
	c.dispatchMu.Lock()
	entry := c.taskLocks[taskID]
	if entry == nil {
		entry = &taskLockEntry{}
		c.taskLocks[taskID] = entry
	}
	entry.refs++
	c.dispatchMu.Unlock()
	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		c.dispatchMu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(c.taskLocks, taskID)
		}
		c.dispatchMu.Unlock()
	}
}

type executorLease struct {
	exec    worker.Executor
	refs    int
	retired bool
}

func closeExecutor(e worker.Executor) error {
	if closer, ok := e.(interface{ Close() error }); ok {
		return closer.Close()
	}
	return nil
}
func (c *Controller) invalidateExecutor(id string) {
	c.invalidateCapabilities(id)
	c.execMu.Lock()
	defer c.execMu.Unlock()
	lease := c.executors[id]
	delete(c.executors, id)
	if lease != nil {
		lease.retired = true
		if lease.refs == 0 {
			_ = closeExecutor(lease.exec)
		}
	}
}
func (c *Controller) acquire(backend Backend) (worker.Executor, func(), error) {
	c.execMu.Lock()
	defer c.execMu.Unlock()
	if c.executors == nil {
		return nil, nil, errors.New("controller closed")
	}
	lease := c.executors[backend.ID]
	if lease == nil {
		exec, err := c.buildExecutor(backend)
		if err != nil {
			return nil, nil, err
		}
		lease = &executorLease{exec: exec}
		c.executors[backend.ID] = lease
	}
	lease.refs++
	return lease.exec, func() {
		c.execMu.Lock()
		defer c.execMu.Unlock()
		lease.refs--
		if lease.refs == 0 && lease.retired {
			_ = closeExecutor(lease.exec)
		}
	}, nil
}
func (c *Controller) buildExecutor(backend Backend) (worker.Executor, error) {
	var (
		executor worker.Executor
		err      error
	)
	if c.cfg.ExecutorFor != nil {
		executor, err = c.cfg.ExecutorFor(backend)
	} else {
		switch backend.Kind {
		case model.BackendLocal:
			stateDir := ""
			if c.cfg.Path != "" && c.cfg.Path != ":memory:" && !strings.HasPrefix(c.cfg.Path, "file:") {
				stateDir = c.cfg.Path + ".workers"
			}
			executor = worker.NewLocalExecutor(worker.LocalOptions{
				StateDir: stateDir, BackendID: backend.ID, Targets: backend.Targets,
				CustomProbes: c.loadedCustomProbesBestEffort(context.Background()), BaseURL: backend.BaseURL,
				MaxConcurrentNodes: backend.MaxConcurrentNodes,
			})
		case model.BackendRemote:
			executor = worker.NewRemoteExecutor(worker.RemoteOptions{
				BackendID: backend.ID, Endpoint: backend.Address,
			})
		case model.BackendAgent:
			executor = c.AgentExecutor(backend.ID, c.cfg.TaskTimeout)
		case model.BackendMiaoSpeed:
			slaves, loadErr := c.LoadStoredKoipySlaves(context.Background())
			if loadErr != nil {
				err = loadErr
			} else if rec, ok := slaves[backend.ID]; ok {
				var client *compat.SlaveClient
				client, err = compat.NewSlaveClient(rec.ToCompatSlave(), "")
				if err == nil {
					if shared, ok, sErr := c.LoadStoredTargets(context.Background()); sErr == nil && ok {
						var fallbackURLs []string
						for _, t := range shared {
							if t.Purpose == engine.PurposeDownload && t.ValidURL() {
								fallbackURLs = append(fallbackURLs, t.URL)
							}
						}
						if len(fallbackURLs) > 0 {
							client.SetFallbackSpeedURLs(fallbackURLs)
						}
					}
					executor = client
				}
			} else {
				err = fmt.Errorf("slave %q is not configured", backend.ID)
			}
		default:
			err = fmt.Errorf("backend %q has unknown kind %q", backend.ID, backend.Kind)
		}
	}
	if err != nil {
		return nil, err
	}
	return executor, nil
}

func receiptFromResult(result worker.ExecResult, fallbackTaskID, fallbackBackendID string, fallbackAttempt int) Receipt {
	return Receipt{
		TaskID: fallbackTaskID, BackendID: fallbackBackendID, Attempt: fallbackAttempt, Usage: result.Usage, Sequence: result.Sequence,
		Measurements: result.Measurements, ScriptRuns: result.ScriptRuns,
		Failure: result.Failure, Final: true,
	}
}

// ApplyReceipt ingests a backend result delivery. It reports false when the
// receipt is a duplicate or belongs to an outdated attempt.
func (c *Controller) ApplyReceipt(ctx context.Context, receipt Receipt) (bool, error) {
	if strings.TrimSpace(receipt.TaskID) == "" || strings.TrimSpace(receipt.BackendID) == "" {
		return false, requestError(CodeInvalid, "receipt requires task and backend ids")
	}
	if receipt.Attempt <= 0 {
		return false, requestError(CodeInvalid, "receipt requires a positive attempt")
	}
	if receipt.Failure != nil {
		receipt.Failure.Message = importer.Redact(receipt.Failure.Message)
	}
	unlock := c.lockTask(receipt.TaskID)
	applied, err := c.applyReceiptLocked(ctx, receipt)
	var (
		signalPipeline bool
		terminalSnap   *terminalTaskSnapshot
	)
	if err == nil && applied {
		terminalSnap, err = c.aggregateTaskLocked(ctx, receipt.TaskID)
		if err == nil {
			if receipt.Final {
				signalPipeline = true
			} else if len(receipt.Measurements) > 0 {
				if rec, lErr := c.store.loadTask(receipt.TaskID); lErr == nil {
					if bp, ok := rec.Task.Progress.Backends[receipt.BackendID]; ok && bp.NodesDone > 0 {
						signalPipeline = true
					}
				}
			}
		}
	}
	unlock()
	if err != nil {
		return applied, err
	}
	if applied {
		if signalPipeline {
			c.signalPipelineBackend(receipt.TaskID, receipt.BackendID)
		}
		if len(receipt.Measurements) > 0 {
			c.publishTaskMeasurements(receipt.TaskID, receipt.BackendID, receipt.Measurements)
		}
		c.publishTaskStatus(ctx, receipt.TaskID)
		if terminalSnap != nil {
			c.dispatchTerminalObservation(ctx, terminalSnap)
		}
	}
	return applied, nil
}

func (c *Controller) applyReceiptLocked(ctx context.Context, receipt Receipt) (bool, error) {
	// Polls carry no new node configuration. Read only the admission facts
	// needed to classify the receipt, including those for already-terminal tasks.
	var state model.TaskState
	var known bool
	err := c.store.db.QueryRowContext(ctx, `SELECT state,
		EXISTS (SELECT 1 FROM json_each(tasks.backends_json) WHERE value = ?)
		FROM tasks WHERE id = ?`, receipt.BackendID, receipt.TaskID).Scan(&state, &known)
	if errors.Is(err, sql.ErrNoRows) {
		return false, notFound("task " + receipt.TaskID)
	}
	if err != nil {
		return false, err
	}
	if !known {
		return false, requestError(CodeInvalid, "backend %q is not part of task %q", receipt.BackendID, receipt.TaskID)
	}
	if state.Terminal() {
		// A late receipt may only be a duplicate; it must not change a
		// terminal task's stored results.
		return false, nil
	}
	runs, err := c.store.loadBackendRuns(receipt.TaskID)
	if err != nil {
		return false, err
	}
	currentAttempt := runs[receipt.BackendID].Attempt

	tx, err := c.store.db.Begin()
	if err != nil {
		return false, err
	}
	fresh, err := insertReceipt(tx, receipt, c.now())
	if err != nil {
		_ = tx.Rollback()
		return false, err
	}
	if !fresh {
		_ = tx.Rollback()
		return false, nil
	}
	if receipt.Attempt < currentAttempt {
		// A late receipt from an older attempt must never overwrite newer
		// results. The duplicate marker is rolled back too, so a replay is
		// still classified as stale rather than duplicate.
		_ = tx.Rollback()
		return false, nil
	}
	if receipt.Attempt > currentAttempt {
		// Even a non-final receipt raises the observed attempt so a later
		// stale delivery cannot slip through.
		run := runs[receipt.BackendID]
		if err := setBackendRunTx(tx, receipt.TaskID, receipt.BackendID, run.State, receipt.Attempt, run.Failure, c.now()); err != nil {
			_ = tx.Rollback()
			return false, err
		}
	}
	if receipt.Sequence > 0 {
		fresh, err := applyUsage(tx, receipt)
		if err != nil || !fresh {
			_ = tx.Rollback()
			return false, err
		}
	}
	if err := applyMeasurements(tx, receipt, c.now()); err != nil {
		_ = tx.Rollback()
		return false, err
	}
	if receipt.Final {
		state := classifyBackendState(receipt.Measurements, receipt.Failure)
		if err := setBackendRunTx(tx, receipt.TaskID, receipt.BackendID, state, receipt.Attempt, receipt.Failure, c.now()); err != nil {
			_ = tx.Rollback()
			return false, err
		}
	}
	if receipt.Final {
		if _, err = tx.Exec("UPDATE attempt_dispatch SET request=NULL WHERE task_id=? AND backend=? AND attempt=?", receipt.TaskID, receipt.BackendID, receipt.Attempt); err != nil {
			tx.Rollback()
			return false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// A route can contain valid observations even when a later round or the
// independent exit probe fails. It counts as one result, never two items.
func partialRoute(m model.Measurement) bool {
	if m.ItemID != engine.ItemDiagnostic || m.Status != model.StatusPartial || m.Diagnostic == nil {
		return false
	}
	for _, segment := range m.Diagnostic.Segments {
		if segment.Rounds > 0 {
			return true
		}
	}
	return false
}

func classifyBackendState(measurements []model.Measurement, failure *model.Failure) BackendRunState {
	for _, m := range measurements {
		if partialRoute(m) {
			return RunPartial
		}
	}
	if failure != nil {
		return RunFailed
	}
	if len(measurements) == 0 {
		return RunFailed
	}
	observed, failed := 0, 0
	for _, m := range measurements {
		if observationCompleted(m) {
			observed++
		} else {
			failed++
		}
	}
	switch {
	case failed == 0:
		return RunCompleted
	case observed > 0:
		return RunPartial
	default:
		return RunFailed
	}
}

// observationCompleted reports whether the measurement reached a completed
// detection conclusion (including partial/originals-only service unlocks,
// restricted or unknown service region). Only an unfinished or failed check
// counts against the task.
func observationCompleted(m model.Measurement) bool {
	switch m.Status {
	case model.StatusSuccess, model.StatusRestricted, model.StatusUnknown, model.StatusUnsupported:
		return true
	case model.StatusPartial:
		return m.Kind == model.MetricService || strings.HasPrefix(m.ItemID, "service.")
	}
	return false
}

func (c *Controller) aggregateTaskLocked(ctx context.Context, taskID string) (*terminalTaskSnapshot, error) {
	rec, err := c.store.loadTask(taskID)
	if err != nil {
		if IsCode(err, CodeNotFound) {
			if _, ok := c.getEphemeral(taskID); ok {
				return nil, nil
			}
		}
		return nil, err
	}
	if rec.Task.State.Terminal() {
		return nil, nil
	}
	runs, err := c.store.loadBackendRuns(taskID)
	if err != nil {
		return nil, err
	}
	measurements, err := c.store.loadMeasurements(taskID)
	if err != nil {
		return nil, err
	}
	selected := rec.Task.Selection.Selected
	plannedPerBackend := len(rec.Nodes) * len(selected)
	progress := model.Progress{StartedAt: rec.Task.Progress.StartedAt, NodesTotal: len(rec.Nodes)}
	byNode := make(map[string]int, len(rec.Nodes))
	for _, m := range measurements {
		byNode[m.NodeID]++
	}
	expected := len(selected) * len(rec.Task.Backends)
	for _, node := range rec.Nodes {
		if expected > 0 && byNode[node.InstanceID] == expected {
			progress.NodesDone++
		}
	}
	anyActive := false
	anyStarted := false
	anyResults := false
	anyObserved := false
	anyPartial := false
	var failures []*model.Failure
	perBackend := make(map[string]model.BackendProgress, len(rec.Task.Backends))
	for _, backendID := range rec.Task.Backends {
		run := runs[backendID]
		anyStarted = anyStarted || run.Attempt > 0
		switch run.State {
		case RunPending, RunRunning, RunReconciling:
			anyActive = true
		case RunPartial, RunFailed, RunOffline:
			anyPartial = true
		}
		if run.Failure != nil {
			failures = append(failures, run.Failure)
		}
		bp := model.BackendProgress{NodesTotal: len(rec.Nodes)}
		if plannedPerBackend == 0 {
			perBackend[backendID] = bp
			continue
		}
		bp.Total = plannedPerBackend
		count := 0
		nodeItems := make(map[string]int, len(rec.Nodes))
		for _, m := range measurements {
			if m.BackendID != backendID {
				continue
			}
			count++
			nodeItems[m.NodeID]++
			anyResults = true
			switch {
			case m.Attempt == 0 && m.Status == model.StatusUnsupported:
				bp.Skipped++
			case partialRoute(m):
				bp.Done++
				anyObserved, anyPartial = true, true
			case observationCompleted(m):
				bp.Done++
				anyObserved = true
			case m.Status == model.StatusSkipped:
				bp.Skipped++
			default:
				bp.Failed++
			}
		}
		if missing := plannedPerBackend - count; missing > 0 && backendTerminal(run.State) {
			bp.Failed += missing
		}
		clampBackendProgress(&bp)
		for _, node := range rec.Nodes {
			if nodeItems[node.InstanceID] >= len(selected) {
				bp.NodesDone++
			}
		}
		perBackend[backendID] = bp
		progress.Total += bp.Total
		progress.Done += bp.Done
		progress.Failed += bp.Failed
		progress.Skipped += bp.Skipped
	}
	if len(perBackend) > 0 {
		progress.Backends = perBackend
	}
	rec.Task.Progress = progress
	rec.Task.UpdatedAt = c.now()
	switch {
	case rec.Task.State == model.TaskCanceling:
		if !anyActive {
			rec.Task.State = model.TaskCanceled
		}
	case anyActive && !anyStarted:
		rec.Task.State = model.TaskPending
	case anyActive:
		rec.Task.State = model.TaskRunning
	case !anyResults && !anyObserved:
		rec.Task.State = model.TaskFailed
	case !anyObserved:
		rec.Task.State = model.TaskFailed
	case anyPartial || len(failures) > 0:
		rec.Task.State = model.TaskPartial
	default:
		rec.Task.State = model.TaskCompleted
	}
	if rec.Task.State == model.TaskFailed || rec.Task.State == model.TaskPartial {
		if len(failures) > 0 {
			rec.Task.Failure = failures[0]
		} else if rec.Task.State == model.TaskFailed {
			rec.Task.Failure = &model.Failure{
				Code: "task_failed", Owner: model.OwnerTask, TaskID: taskID,
				Message: "no test item completed successfully",
			}
		}
	} else {
		rec.Task.Failure = nil
	}
	if err := c.store.updateTask(rec, rec.Task.UpdatedAt); err != nil {
		return nil, err
	}
	var terminalSnap *terminalTaskSnapshot
	if rec.Task.State.Terminal() {
		isEphemeral := c.isEphemeralPending(taskID) || c.RetentionDays(ctx) == 0
		terminalSnap = c.buildTerminalTaskSnapshot(rec, measurements, isEphemeral)
		if isEphemeral {
			if err := c.finalizeEphemeralLocked(ctx, taskID); err != nil {
				return nil, err
			}
		}
	}
	return terminalSnap, nil
}

// clampBackendProgress keeps Done+Failed+Skipped within Total (a duplicate or
// unexpected measurement must not report more than 100%).
func clampBackendProgress(p *model.BackendProgress) {
	over := p.Done + p.Failed + p.Skipped - p.Total
	if over <= 0 {
		return
	}
	if p.Failed >= over {
		p.Failed -= over
		return
	}
	over -= p.Failed
	p.Failed = 0
	if p.Skipped >= over {
		p.Skipped -= over
		return
	}
	over -= p.Skipped
	p.Skipped = 0
	p.Done = max(0, p.Done-over)
}

func backendTerminal(state BackendRunState) bool {
	switch state {
	case RunCompleted, RunPartial, RunFailed, RunOffline:
		return true
	}
	return false
}

// Recover restores dispatch after a control restart. Existing attempts are
// verified through Executor.Status; only unknown or unstarted attempts are
// retried.
func (c *Controller) Recover(ctx context.Context) error {
	ids, err := c.store.listNonTerminalTasks()
	if err != nil {
		return err
	}
	var failures []error
	for _, id := range ids {
		if err := c.DispatchTask(ctx, id); err != nil {
			failures = append(failures, fmt.Errorf("task %s: %w", id, err))
		}
	}
	return errors.Join(failures...)
}

// ---------------------------------------------------------------------------
// helpers

func newID(prefix string) string {
	var buf [12]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("%s-%d", prefix, time.Now().UnixNano())
	}
	return prefix + "_" + hex.EncodeToString(buf[:])
}

func notFound(message string) error {
	return &RequestError{Code: CodeNotFound, Message: message}
}
