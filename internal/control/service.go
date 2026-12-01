package control

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

// Config configures a Controller.
type Config struct {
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
	// TaskTimeout bounds one backend dispatch.
	TaskTimeout time.Duration
	// MaxAttempts bounds execution retries after a recovery check.
	MaxAttempts int
	// ExecutorFor builds the executor for a backend. When nil, local backends
	// use the in-process engine and remote backends use the HTTP executor.
	ExecutorFor func(Backend) (worker.Executor, error)
	// InternalToken protects the receipt ingestion endpoint.
	InternalToken string
	// Now is injectable for deterministic timestamps.
	Now func() time.Time
}

// Controller is the control service. It is safe for concurrent use.
type Controller struct {
	store *Store
	cfg   Config
	now   func() time.Time

	execMu    sync.Mutex
	executors map[string]worker.Executor

	dispatchMu sync.Mutex
	taskLocks  map[string]*sync.Mutex

	queue     chan string
	startOnce sync.Once
	stopCh    chan struct{}
	stopOnce  sync.Once
	wg        sync.WaitGroup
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
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	c := &Controller{
		store: store, cfg: cfg, now: now,
		executors: map[string]worker.Executor{},
		taskLocks: map[string]*sync.Mutex{},
		queue:     make(chan string, 256),
		stopCh:    make(chan struct{}),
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
	if cfg.AutoDispatch {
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
		if err := c.store.putScript(Script{Script: descriptor, Source: src.Source}, at); err != nil {
			return err
		}
	}
	return nil
}

// Start launches the background dispatch loop. It is idempotent.
func (c *Controller) Start() {
	c.startOnce.Do(func() {
		c.wg.Add(1)
		go func() {
			defer c.wg.Done()
			for {
				select {
				case taskID := <-c.queue:
					if err := c.DispatchTask(context.Background(), taskID); err != nil {
						// Persisted task state already carries the failure when
						// possible; nothing else to do for a detached dispatch.
						_ = err
					}
				case <-c.stopCh:
					return
				}
			}
		}()
	})
}

// Close stops background dispatch and closes the database.
func (c *Controller) Close() error {
	c.stopOnce.Do(func() {
		close(c.stopCh)
	})
	c.wg.Wait()
	return c.store.Close()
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
	if err := c.store.putUser(id, name, role, c.now()); err != nil {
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
	if err := c.store.revoke(userID); err != nil {
		return User{}, err
	}
	return c.store.loadUser(userID)
}

// ---------------------------------------------------------------------------
// backends and scripts

// RegisterBackend registers or updates a test backend (administrator only).
func (c *Controller) RegisterBackend(ctx context.Context, actorID string, in BackendInput) (Backend, error) {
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
	kind := in.Kind
	if kind == "" {
		kind = model.BackendLocal
	}
	if kind != model.BackendLocal && kind != model.BackendRemote {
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
	if kernel.Name == "" && kind == model.BackendLocal {
		kernel = engine.KernelVersion()
	}
	now := c.now()
	backend := Backend{
		Backend: model.Backend{
			ID: id, Name: name, Kind: kind, Address: strings.TrimSpace(in.Address),
			State: state, Kernel: kernel, Capacity: in.Capacity,
			Registered: now, LastSeen: now,
		},
		Targets:            in.Targets,
		BaseURL:            in.BaseURL,
		MaxConcurrentNodes: in.MaxConcurrentNodes,
	}
	if backend.MaxConcurrentNodes <= 0 {
		backend.MaxConcurrentNodes = 1
	}
	if err := c.store.putBackend(backend, now); err != nil {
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
	"exit_echo":  true,
	"udp_echo":   true,
	"dns":        true,
	"ip_risk":    true,
	"speedtest":  true,
	"ssh":        true,
	"service":    true,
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
	redacted.Message = importer.Redact(redacted.Message)
	return &redacted
}

// Heartbeat records a backend state observation (administrator only).
func (c *Controller) Heartbeat(ctx context.Context, actorID, backendID string, state model.BackendState, failure *model.Failure) (BackendView, error) {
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
	now := c.now()
	backend.State = state
	backend.Failure = redactFailure(failure)
	if state == model.BackendOnline || state == model.BackendDegraded {
		backend.LastSeen = now
	}
	if err := c.store.putBackend(backend, now); err != nil {
		return BackendView{}, err
	}
	c.invalidateExecutor(backendID)
	return backendView(backend), nil
}

// Backends returns the registered backends visible to an authorized user.
func (c *Controller) Backends(ctx context.Context, actorID string) ([]BackendView, error) {
	if _, err := c.requireAuthorized(actorID); err != nil {
		return nil, err
	}
	list, err := c.store.listBackends()
	if err != nil {
		return nil, err
	}
	out := make([]BackendView, len(list))
	for i, backend := range list {
		out[i] = backendView(backend)
	}
	return out, nil
}

func backendView(b Backend) BackendView {
	return BackendView{
		ID: b.ID, Name: b.Name, Kind: b.Kind, State: b.State,
		Kernel: b.Kernel, LastSeen: b.LastSeen, Failure: redactFailure(b.Failure),
	}
}

// AddScript registers a custom detection script (administrator only).
func (c *Controller) AddScript(ctx context.Context, actorID string, in ScriptInput) (model.Script, error) {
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
	if strings.TrimSpace(in.Source) == "" {
		return model.Script{}, requestError(CodeInvalid, "script source is required")
	}
	kind := in.Kind
	if kind == "" {
		kind = model.ScriptCustom
	}
	now := c.now()
	script := Script{Script: model.Script{
		ID: id, Name: firstNonEmpty(in.Name, id), Version: in.Version,
		Description: in.Description, Kind: kind, Enabled: in.Enabled,
		ItemID: in.ItemID, Timeout: time.Duration(in.TimeoutSeconds) * time.Second,
		Source: "db:" + id,
	}, Source: in.Source}
	if err := c.store.putScript(script, now); err != nil {
		return model.Script{}, err
	}
	return script.Script, nil
}

// SetScriptEnabled is the administrator switch for one detection script.
func (c *Controller) SetScriptEnabled(ctx context.Context, actorID, scriptID string, enabled bool) (model.Script, error) {
	if _, err := c.requireAdmin(actorID); err != nil {
		return model.Script{}, err
	}
	script, err := c.store.loadScript(scriptID)
	if err != nil {
		return model.Script{}, err
	}
	script.Enabled = enabled
	if err := c.store.putScript(script, c.now()); err != nil {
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
	opts := importer.Options{Filter: filter, SubStore: c.cfg.SubStore, Fetch: c.cfg.Fetch}
	return importer.New(opts).Import(ctx, in.importerRequest())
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
	scripts, err := c.store.listScripts()
	if err != nil {
		return model.ItemSelection{}, nil, err
	}
	modelScripts := make([]model.Script, 0, len(scripts))
	for _, script := range scripts {
		modelScripts = append(modelScripts, script.Script)
	}
	availability, known := c.backendItemAvailability(backendIDs)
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
	for _, script := range modelScripts {
		if !script.Enabled || script.ItemID == "" || found[script.ItemID] {
			continue
		}
		selection.Offered = append(selection.Offered, scriptTestItem(script))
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

// backendItemAvailability resolves the union of targets declared by the
// selected backends. The bool is false when availability cannot be decided:
// no backend is selected, a backend is missing, or one of them is remote. A
// union means an item is offered while at least one selected backend can run
// it; per-backend failures remain visible in the result.
func (c *Controller) backendItemAvailability(backendIDs []string) (map[string]model.TestItem, bool) {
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
	for _, backend := range backends {
		if backend.Kind != model.BackendLocal {
			return nil, false
		}
		targets = append(targets, backend.Targets...)
	}
	eng := engine.New(engine.Config{Targets: targets}, nil)
	availability := map[string]model.TestItem{}
	for _, item := range eng.BuildSelection(nil).Offered {
		availability[item.ID] = item
	}
	return availability, true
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

// Preview imports an input and returns the selection screen (R1).
func (c *Controller) Preview(ctx context.Context, actorID string, req PreviewRequest) (Preview, error) {
	if _, err := c.requireAuthorized(actorID); err != nil {
		return Preview{}, err
	}
	report := c.runImport(ctx, req.Input, req.Filter)
	selection, unavailable, err := c.buildSelection(ctx, req.Items, req.Backends)
	if err != nil {
		return Preview{}, err
	}
	preview := Preview{
		Input:       redactedInput(req.Input, model.InputKind(report.Kind)),
		Recognized:  report.Recognized,
		Valid:       report.Valid,
		Filtered:    report.Filtered,
		Selection:   selection,
		Unavailable: unavailable,
		Failures:    report.Failures,
		Invalid:     report.Invalid,
		Warnings:    report.Warnings,
		Duplicates:  report.Duplicates,
	}
	for _, node := range report.Nodes {
		preview.Nodes = append(preview.Nodes, NodeInfo{
			InstanceID: node.InstanceID, Name: node.Name, Protocol: node.Protocol, Source: node.Source,
		})
	}
	backends, err := c.backendViewsFor(ctx, req.Backends)
	if err != nil {
		return Preview{}, err
	}
	preview.Backends = backends
	return preview, nil
}

func (c *Controller) backendViewsFor(ctx context.Context, ids []string) ([]BackendView, error) {
	if len(ids) == 0 {
		list, err := c.store.listBackends()
		if err != nil {
			return nil, err
		}
		out := make([]BackendView, len(list))
		for i, backend := range list {
			out[i] = backendView(backend)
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
		out = append(out, backendView(backend))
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
		if _, err := c.store.loadBackend(id); err != nil {
			if IsCode(err, CodeNotFound) {
				return nil, requestError(CodeInvalid, "unknown backend %q", id)
			}
			return nil, err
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

func (c *Controller) submit(ctx context.Context, actorID string, req SubmitRequest, retryOf string) (model.TaskStatus, error) {
	if _, err := c.requireAuthorized(actorID); err != nil {
		return model.TaskStatus{}, err
	}
	backends, err := c.validateBackends(req.Backends)
	if err != nil {
		return model.TaskStatus{}, err
	}
	params := Params{}
	if req.Params != nil {
		params = *req.Params
	}
	params = params.Normalized()

	// First pass: reject explicitly unavailable items before doing network IO.
	if _, unavailable, err := c.buildSelection(ctx, req.Items, req.Backends); err != nil {
		return model.TaskStatus{}, err
	} else if len(req.Items) > 0 && len(unavailable) > 0 {
		return model.TaskStatus{}, &RequestError{
			Code: CodeItemDisabled, Message: "selected test item is not available",
			Details: unavailable,
		}
	}

	report := c.runImport(ctx, req.Input, req.Filter)

	// Re-check after the import: an administrator may have disabled a script
	// while the user was on the selection screen.
	selection, unavailable, err := c.buildSelection(ctx, req.Items, req.Backends)
	if err != nil {
		return model.TaskStatus{}, err
	}
	if len(req.Items) > 0 && len(unavailable) > 0 {
		return model.TaskStatus{}, &RequestError{
			Code: CodeItemDisabled, Message: "selected test item is not available",
			Details: unavailable,
		}
	}
	if len(selection.Selected) == 0 {
		return model.TaskStatus{}, requestError(CodeInvalid, "no test items selected")
	}
	// Final authorization check immediately before the enqueue.
	if ok, err := c.store.authorized(actorID); err != nil {
		return model.TaskStatus{}, err
	} else if !ok {
		return model.TaskStatus{}, &RequestError{Code: CodeForbidden, Message: "test authorization was revoked"}
	}

	now := c.now()
	taskID := newID("task")
	actualKind := model.InputKind(report.Kind)
	if actualKind == "" {
		actualKind = req.Input.Kind
	}
	task := model.Task{
		ID: taskID, UserID: actorID,
		Input: redactedInput(req.Input, actualKind), Filter: req.Filter,
		Items: selection.Selected, Backends: backends, Selection: selection,
		State: model.TaskPending, CreatedAt: now, UpdatedAt: now,
		RecognizedNodes: report.Recognized, ValidNodes: report.Valid, FilteredNodes: report.Filtered,
	}
	failure := importTaskFailure(report, taskID)
	if len(report.Nodes) == 0 || report.Failed() {
		task.State = model.TaskFailed
		task.Failure = failure
	}
	if task.State == model.TaskFailed && task.Failure == nil {
		task.Failure = &model.Failure{
			Code: "task_failed", Owner: model.OwnerTask, TaskID: taskID,
			Message: "no usable nodes were imported",
		}
	}
	allScripts, err := c.store.listScripts()
	if err != nil {
		return model.TaskStatus{}, err
	}
	rec := &taskRecord{
		Task: task, RuleID: req.RuleID, RetryOf: retryOf,
		Input: req.Input, Nodes: report.Nodes,
		Scripts: frozenScripts(allScripts, selection), Params: params,
	}
	tx, err := c.store.db.Begin()
	if err != nil {
		return model.TaskStatus{}, err
	}
	if err := c.store.insertTask(tx, rec, now); err != nil {
		_ = tx.Rollback()
		return model.TaskStatus{}, err
	}
	if err := tx.Commit(); err != nil {
		return model.TaskStatus{}, err
	}
	if task.State == model.TaskPending && c.cfg.AutoDispatch {
		c.Start()
		c.enqueue(task.ID)
	}
	return statusOf(rec), nil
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

func (c *Controller) enqueue(taskID string) {
	select {
	case c.queue <- taskID:
	default:
		go func() { _ = c.DispatchTask(context.Background(), taskID) }()
	}
}

func statusOf(rec *taskRecord) model.TaskStatus {
	return model.TaskStatus{
		TaskID: rec.Task.ID, State: rec.Task.State, Progress: rec.Task.Progress,
		Failure: rec.Task.Failure, UpdatedAt: rec.Task.UpdatedAt,
	}
}

// ---------------------------------------------------------------------------
// reading tasks

func (c *Controller) viewTask(actorID, taskID string) (*taskRecord, error) {
	user, err := c.requireUser(actorID)
	if err != nil {
		return nil, err
	}
	rec, err := c.store.loadTask(taskID)
	if err != nil {
		return nil, err
	}
	if user.Role != RoleAdmin && rec.Task.UserID != user.ID {
		return nil, &RequestError{Code: CodeForbidden, Message: "task belongs to another user"}
	}
	return rec, nil
}

// Status returns task lifecycle state to its owner or an administrator.
func (c *Controller) Status(ctx context.Context, actorID, taskID string) (model.TaskStatus, error) {
	rec, err := c.viewTask(actorID, taskID)
	if err != nil {
		return model.TaskStatus{}, err
	}
	return statusOf(rec), nil
}

// Tasks lists the caller's tasks (all tasks for administrators).
func (c *Controller) Tasks(ctx context.Context, actorID string) ([]model.TaskStatus, error) {
	user, err := c.requireUser(actorID)
	if err != nil {
		return nil, err
	}
	if user.Role != RoleAdmin && !user.Authorized {
		return nil, &RequestError{Code: CodeForbidden, Message: "user is not authorized to view tasks"}
	}
	return c.store.listTaskStatuses(user.ID, user.Role == RoleAdmin)
}

// Result returns the structured result shared with the report renderer (R3).
func (c *Controller) Result(ctx context.Context, actorID, taskID string) (TaskResult, error) {
	rec, err := c.viewTask(actorID, taskID)
	if err != nil {
		return TaskResult{}, err
	}
	measurements, err := c.store.loadMeasurements(taskID)
	if err != nil {
		return TaskResult{}, err
	}
	scriptRuns, err := c.store.loadScriptRuns(taskID)
	if err != nil {
		return TaskResult{}, err
	}
	runs, err := c.store.loadBackendRuns(taskID)
	if err != nil {
		return TaskResult{}, err
	}
	sortMeasurements(measurements, rec.Nodes, rec.Task.Selection, rec.Task.Backends)
	nodeOrder := make([]string, len(rec.Nodes))
	nodeNames := make(map[string]string, len(rec.Nodes))
	for i, node := range rec.Nodes {
		nodeOrder[i] = node.InstanceID
		nodeNames[node.InstanceID] = node.Name
	}
	result := TaskResult{
		ResultSet: model.ResultSet{
			TaskID: taskID, State: rec.Task.State, NodeOrder: nodeOrder, NodeNames: nodeNames,
			SelectedItems: append([]string(nil), rec.Task.Selection.Selected...),
			Backends:      append([]string(nil), rec.Task.Backends...),
			Selection:     rec.Task.Selection,
			Measurements:  measurements, Failure: rec.Task.Failure, GeneratedAt: c.now(),
		},
		ScriptRuns: scriptRuns,
	}
	for _, id := range rec.Task.Backends {
		run := runs[id]
		if run.BackendID == "" {
			run.BackendID = id
			run.State = RunPending
		}
		result.BackendRuns = append(result.BackendRuns, run)
	}
	return result, nil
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
	if _, err := c.requireAuthorized(actorID); err != nil {
		return Rule{}, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Rule{}, requestError(CodeInvalid, "rule name is required")
	}
	backends, err := c.validateBackends(in.Backends)
	if err != nil {
		return Rule{}, err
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
	params = params.Normalized()
	now := c.now()
	rule := Rule{
		ID: newID("rule"), OwnerID: actorID, Name: name,
		Filter: in.Filter, Items: selection.Selected, Backends: backends,
		Params: params, CreatedAt: now, UpdatedAt: now,
	}
	if err := c.store.putRule(rule, now); err != nil {
		return Rule{}, err
	}
	return c.store.loadRule(rule.ID)
}

// Rules lists the caller's rules (all rules for administrators).
func (c *Controller) Rules(ctx context.Context, actorID string) ([]Rule, error) {
	user, err := c.requireAuthorized(actorID)
	if err != nil {
		return nil, err
	}
	return c.store.listRules(user.ID, user.Role == RoleAdmin)
}

// SubmitRule creates a task from a saved rule and a new input.
func (c *Controller) SubmitRule(ctx context.Context, actorID, ruleID string, in InputRequest) (model.TaskStatus, error) {
	user, err := c.requireAuthorized(actorID)
	if err != nil {
		return model.TaskStatus{}, err
	}
	rule, err := c.store.loadRule(ruleID)
	if err != nil {
		return model.TaskStatus{}, err
	}
	if user.Role != RoleAdmin && rule.OwnerID != user.ID {
		return model.TaskStatus{}, &RequestError{Code: CodeForbidden, Message: "rule belongs to another user"}
	}
	params := rule.Params
	return c.Submit(ctx, actorID, SubmitRequest{
		Input: in, Filter: rule.Filter, Items: rule.Items, Backends: rule.Backends,
		Params: &params, RuleID: rule.ID,
	})
}

// Retest re-reads the original input and creates a new task with the original
// conditions (R4). Import errors are recorded on the new task so a now-invalid
// subscription is visible.
func (c *Controller) Retest(ctx context.Context, actorID, taskID string) (model.TaskStatus, error) {
	rec, err := c.viewTask(actorID, taskID)
	if err != nil {
		return model.TaskStatus{}, err
	}
	params := rec.Params
	return c.submit(ctx, actorID, SubmitRequest{
		Input: rec.Input, Filter: rec.Task.Filter, Items: rec.Task.Selection.Selected,
		Backends: rec.Task.Backends, Params: &params, RuleID: rec.RuleID,
	}, rec.Task.ID)
}

// ---------------------------------------------------------------------------
// dispatch and receipts

func (c *Controller) taskLock(taskID string) *sync.Mutex {
	c.dispatchMu.Lock()
	defer c.dispatchMu.Unlock()
	lock := c.taskLocks[taskID]
	if lock == nil {
		lock = &sync.Mutex{}
		c.taskLocks[taskID] = lock
	}
	return lock
}

func (c *Controller) invalidateExecutor(backendID string) {
	c.execMu.Lock()
	defer c.execMu.Unlock()
	delete(c.executors, backendID)
}

func (c *Controller) executorFor(backend Backend) (worker.Executor, error) {
	c.execMu.Lock()
	defer c.execMu.Unlock()
	if executor, ok := c.executors[backend.ID]; ok {
		return executor, nil
	}
	var (
		executor worker.Executor
		err      error
	)
	if c.cfg.ExecutorFor != nil {
		executor, err = c.cfg.ExecutorFor(backend)
	} else {
		switch backend.Kind {
		case model.BackendLocal:
			executor = worker.NewLocalExecutor(worker.LocalOptions{
				BackendID: backend.ID, Targets: backend.Targets, BaseURL: backend.BaseURL,
				MaxConcurrentNodes: backend.MaxConcurrentNodes,
			})
		case model.BackendRemote:
			executor = worker.NewRemoteExecutor(worker.RemoteOptions{
				BackendID: backend.ID, Endpoint: backend.Address,
			})
		default:
			err = fmt.Errorf("backend %q has unknown kind %q", backend.ID, backend.Kind)
		}
	}
	if err != nil {
		return nil, err
	}
	c.executors[backend.ID] = executor
	return executor, nil
}

// DispatchTask executes every pending backend of one task. Backends already in
// a terminal state are skipped; a running attempt is checked against the
// executor before any retry.
func (c *Controller) DispatchTask(ctx context.Context, taskID string) error {
	lock := c.taskLock(taskID)
	lock.Lock()
	defer lock.Unlock()

	rec, err := c.store.loadTask(taskID)
	if err != nil {
		return err
	}
	if rec.Task.State.Terminal() {
		return nil
	}
	user, err := c.requireUser(rec.Task.UserID)
	if err != nil {
		return err
	}
	if !user.Authorized {
		failure := &model.Failure{
			Code: "permission_revoked", Owner: model.OwnerTask, TaskID: taskID,
			Message: "test authorization was revoked before the task was dispatched",
		}
		rec.Task.State = model.TaskFailed
		rec.Task.Failure = failure
		rec.Task.UpdatedAt = c.now()
		if err := c.store.updateTask(rec, c.now()); err != nil {
			return err
		}
		return nil
	}
	if len(rec.Nodes) == 0 {
		if rec.Task.Failure == nil {
			rec.Task.Failure = &model.Failure{
				Code: importer.CodeEmptyNodeSet, Owner: model.OwnerInput, TaskID: taskID,
				Message: "no usable nodes were imported",
			}
		}
		rec.Task.State = model.TaskFailed
		rec.Task.UpdatedAt = c.now()
		return c.store.updateTask(rec, c.now())
	}

	runs, err := c.store.loadBackendRuns(taskID)
	if err != nil {
		return err
	}
	scripts, err := scriptsForExecution(ctx, rec, c.store)
	if err != nil {
		return err
	}

	for _, backendID := range rec.Task.Backends {
		run := runs[backendID]
		switch run.State {
		case RunCompleted, RunPartial, RunFailed, RunOffline:
			continue
		}
		backend, err := c.store.loadBackend(backendID)
		if err != nil {
			failure := &model.Failure{
				Code: "backend_unknown", Owner: model.OwnerBackend, TaskID: taskID, BackendID: backendID,
				Message: "registered backend is missing",
			}
			_ = c.store.setBackendRun(taskID, backendID, RunFailed, run.Attempt, failure, c.now())
			continue
		}
		if backend.State == model.BackendOffline {
			failure := &model.Failure{
				Code: CodeBackendOffline, Owner: model.OwnerBackend, TaskID: taskID, BackendID: backendID,
				Message: "backend is offline",
			}
			_ = c.store.setBackendRun(taskID, backendID, RunOffline, run.Attempt, failure, c.now())
			continue
		}
		if backend.Kind == model.BackendLocal {
			if problems := validateBackendTargets(backend.Targets); len(problems) > 0 {
				failure := &model.Failure{
					Code: "invalid_targets", Owner: model.OwnerBackend, TaskID: taskID, BackendID: backendID,
					Message: importer.Redact(strings.Join(problems, "; ")),
				}
				_ = c.store.setBackendRun(taskID, backendID, RunFailed, run.Attempt, failure, c.now())
				continue
			}
		}
		executor, err := c.executorFor(backend)
		if err != nil {
			failure := &model.Failure{
				Code: "executor_unavailable", Owner: model.OwnerBackend, TaskID: taskID, BackendID: backendID,
				Message: importer.Redact(err.Error()),
			}
			_ = c.store.setBackendRun(taskID, backendID, RunFailed, run.Attempt, failure, c.now())
			continue
		}
		if run.State == RunRunning && run.Attempt > 0 {
			status, statusErr := executor.Status(ctx, taskID, backendID, run.Attempt)
			if statusErr == nil {
				switch status.State {
				case worker.ExecRunning, worker.ExecPending:
					continue
				case worker.ExecCompleted:
					if status.Result == nil {
						// The attempt finished but the result is not available.
						// Retry with a new attempt (bounded by MaxAttempts)
						// rather than pretending the backend produced nothing.
						break
					}
					receipt := receiptFromResult(*status.Result, taskID, backendID, run.Attempt)
					if _, applyErr := c.applyReceiptLocked(ctx, receipt); applyErr != nil {
						return applyErr
					}
					continue
				case worker.ExecFailed:
					failure := status.Failure
					if failure == nil {
						failure = &model.Failure{
							Code: "executor_failed", Owner: model.OwnerBackend, TaskID: taskID, BackendID: backendID,
							Message: "executor reported failure",
						}
					}
					_ = c.store.setBackendRun(taskID, backendID, RunFailed, run.Attempt, failure, c.now())
					continue
				}
			}
			// Unknown or unreachable: retry with a new attempt.
		}
		attempt := run.Attempt + 1
		if attempt > c.cfg.MaxAttempts {
			failure := &model.Failure{
				Code: "attempts_exhausted", Owner: model.OwnerBackend, TaskID: taskID, BackendID: backendID,
				Message: fmt.Sprintf("backend exceeded %d execution attempts", c.cfg.MaxAttempts),
			}
			_ = c.store.setBackendRun(taskID, backendID, RunFailed, run.Attempt, failure, c.now())
			continue
		}
		if err := c.store.setBackendRun(taskID, backendID, RunRunning, attempt, nil, c.now()); err != nil {
			return err
		}
		if rec.Task.State != model.TaskRunning {
			rec.Task.State = model.TaskRunning
			rec.Task.Failure = nil
			rec.Task.UpdatedAt = c.now()
			if err := c.store.updateTask(rec, c.now()); err != nil {
				return err
			}
		}
		execReq := worker.ExecRequest{
			TaskID: taskID, BackendID: backendID, Attempt: attempt,
			Nodes: rec.Nodes, Selection: rec.Task.Selection, Scripts: scripts,
			Params: rec.Params, MaxConcurrentNodes: backend.MaxConcurrentNodes,
		}
		runCtx, cancel := context.WithTimeout(ctx, c.cfg.TaskTimeout)
		result, runErr := executor.Run(runCtx, execReq)
		cancel()
		if runErr != nil {
			result = worker.ExecResult{
				TaskID: taskID, BackendID: backendID, Attempt: attempt,
				Failure: &model.Failure{
					Code: "executor_error", Owner: model.OwnerBackend, TaskID: taskID, BackendID: backendID,
					Message: importer.Redact(runErr.Error()), Retryable: true,
				},
			}
		}
		result.TaskID, result.BackendID, result.Attempt = taskID, backendID, attempt
		if result.Failure == nil && len(result.Measurements) == 0 {
			result.Failure = &model.Failure{
				Code: "backend_no_results", Owner: model.OwnerBackend, TaskID: taskID, BackendID: backendID,
				Message: "backend returned neither measurements nor a failure",
			}
		}
		receipt := Receipt{
			TaskID: taskID, BackendID: backendID, Attempt: attempt,
			Measurements: result.Measurements, ScriptRuns: result.ScriptRuns,
			Failure: result.Failure, Final: true,
		}
		if _, err := c.applyReceiptLocked(ctx, receipt); err != nil {
			return err
		}
		if err := c.aggregateTaskLocked(ctx, taskID); err != nil {
			return err
		}
	}
	return c.aggregateTaskLocked(ctx, taskID)
}

func receiptFromResult(result worker.ExecResult, fallbackTaskID, fallbackBackendID string, fallbackAttempt int) Receipt {
	attempt := result.Attempt
	if attempt == 0 {
		attempt = fallbackAttempt
	}
	taskID := result.TaskID
	if taskID == "" {
		taskID = fallbackTaskID
	}
	backendID := result.BackendID
	if backendID == "" {
		backendID = fallbackBackendID
	}
	return Receipt{
		TaskID: taskID, BackendID: backendID, Attempt: attempt,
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
	lock := c.taskLock(receipt.TaskID)
	lock.Lock()
	defer lock.Unlock()
	applied, err := c.applyReceiptLocked(ctx, receipt)
	if err != nil {
		return false, err
	}
	if applied && receipt.Final {
		if err := c.aggregateTaskLocked(ctx, receipt.TaskID); err != nil {
			return true, err
		}
	}
	return applied, nil
}

func (c *Controller) applyReceiptLocked(ctx context.Context, receipt Receipt) (bool, error) {
	rec, err := c.store.loadTask(receipt.TaskID)
	if err != nil {
		return false, err
	}
	known := false
	for _, id := range rec.Task.Backends {
		if id == receipt.BackendID {
			known = true
			break
		}
	}
	if !known {
		return false, requestError(CodeInvalid, "backend %q is not part of task %q", receipt.BackendID, receipt.TaskID)
	}
	if rec.Task.State.Terminal() {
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
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

func classifyBackendState(measurements []model.Measurement, failure *model.Failure) BackendRunState {
	if failure != nil {
		return RunFailed
	}
	if len(measurements) == 0 {
		return RunFailed
	}
	observed, failed := 0, 0
	for _, m := range measurements {
		if observationCompleted(m.Status) {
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

// observationCompleted reports whether the status is a completed detection
// conclusion (including a restricted or unknown service region). Only an
// unfinished or failed check counts against the task.
func observationCompleted(status model.MeasurementStatus) bool {
	switch status {
	case model.StatusSuccess, model.StatusRestricted, model.StatusUnknown, model.StatusUnsupported:
		return true
	}
	return false
}

func (c *Controller) aggregateTaskLocked(ctx context.Context, taskID string) error {
	rec, err := c.store.loadTask(taskID)
	if err != nil {
		return err
	}
	if rec.Task.State.Terminal() {
		return nil
	}
	runs, err := c.store.loadBackendRuns(taskID)
	if err != nil {
		return err
	}
	measurements, err := c.store.loadMeasurements(taskID)
	if err != nil {
		return err
	}
	selected := rec.Task.Selection.Selected
	plannedPerBackend := len(rec.Nodes) * len(selected)
	progress := model.Progress{}
	anyActive := false
	anyResults := false
	anyObserved := false
	anyPartial := false
	var failures []*model.Failure
	for _, backendID := range rec.Task.Backends {
		run := runs[backendID]
		switch run.State {
		case RunPending, RunRunning:
			anyActive = true
		case RunPartial:
			anyPartial = true
		}
		if run.Failure != nil {
			failures = append(failures, run.Failure)
		}
		if plannedPerBackend == 0 {
			continue
		}
		progress.Total += plannedPerBackend
		count := 0
		for _, m := range measurements {
			if m.BackendID != backendID {
				continue
			}
			count++
			anyResults = true
			switch {
			case observationCompleted(m.Status):
				progress.Done++
				anyObserved = true
			case m.Status == model.StatusSkipped:
				progress.Skipped++
			default:
				progress.Failed++
			}
		}
		if missing := plannedPerBackend - count; missing > 0 && backendTerminal(run.State) {
			progress.Failed += missing
		}
	}
	if limit := progress.Total; progress.Done+progress.Failed+progress.Skipped > limit {
		over := progress.Done + progress.Failed + progress.Skipped - limit
		if progress.Failed >= over {
			progress.Failed -= over
		} else {
			progress.Skipped = 0
			progress.Done = 0
		}
	}
	rec.Task.Progress = progress
	rec.Task.UpdatedAt = c.now()
	switch {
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
	return c.store.updateTask(rec, rec.Task.UpdatedAt)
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
