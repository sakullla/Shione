package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/tideecho/tideecho/internal/compat"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

// speedSettingKey is the system_settings key of the instance-wide speed
// duration defaults and limits.
const speedSettingKey = "speed"

// SpeedLimits are the speed test duration (seconds) and thread count defaults
// and limits. The same shape is stored instance-wide (system_settings key
// "speed") and on each backend. Zero means "not set": a backend falls back to
// the instance value and the instance falls back to the engine default (15 s /
// 1 thread) and no limit (threads remain capped by engine.MaxSpeedThreads).
type SpeedLimits struct {
	DefaultDownloadSeconds int `json:"default_download_seconds"`
	DefaultUploadSeconds   int `json:"default_upload_seconds"`
	MaxDownloadSeconds     int `json:"max_download_seconds"`
	MaxUploadSeconds       int `json:"max_upload_seconds"`
	DefaultDownloadThreads int `json:"default_download_threads"`
	DefaultUploadThreads   int `json:"default_upload_threads"`
	MaxDownloadThreads     int `json:"max_download_threads"`
	MaxUploadThreads       int `json:"max_upload_threads"`
}

// SpeedEffective is the duration and thread policy one backend actually
// applies: the default used when a task leaves a field empty and the largest
// accepted value. A zero maximum means no administrator limit (threads remain
// subject to engine.MaxSpeedThreads).
type SpeedEffective struct {
	DefaultDownloadSeconds int `json:"default_download_seconds"`
	DefaultUploadSeconds   int `json:"default_upload_seconds"`
	MaxDownloadSeconds     int `json:"max_download_seconds,omitempty"`
	MaxUploadSeconds       int `json:"max_upload_seconds,omitempty"`
	DefaultDownloadThreads int `json:"default_download_threads"`
	DefaultUploadThreads   int `json:"default_upload_threads"`
	MaxDownloadThreads     int `json:"max_download_threads,omitempty"`
	MaxUploadThreads       int `json:"max_upload_threads,omitempty"`
}

// FrozenSpeed is the duration and thread count a task uses on one backend,
// fixed when the task is confirmed so later setting changes never alter an
// existing task.
type FrozenSpeed struct {
	DownloadSeconds int `json:"download_seconds"`
	UploadSeconds   int `json:"upload_seconds"`
	DownloadThreads int `json:"download_threads,omitempty"`
	UploadThreads   int `json:"upload_threads,omitempty"`
}

// SpeedLimitExceeded is the RequestError detail of a duration or thread count
// above the effective limit of a selected backend.
type SpeedLimitExceeded struct {
	BackendID   string `json:"backend_id"`
	BackendName string `json:"backend_name"`
	// Kind is "duration" or "threads". Empty defaults to "duration" for legacy callers.
	Kind string `json:"kind,omitempty"`
	// Direction is "download" or "upload".
	Direction        string `json:"direction"`
	Requested        int    `json:"requested_seconds,omitempty"`
	MaxSeconds       int    `json:"max_seconds,omitempty"`
	RequestedThreads int    `json:"requested_threads,omitempty"`
	MaxThreads       int    `json:"max_threads,omitempty"`
}

// SpeedSummary describes the effective durations of a backend selection.
// Combined uses the smallest limit and the smallest default of the backends
// so a single value is accepted by every one of them.
type SpeedSummary struct {
	Backends map[string]SpeedEffective `json:"backends"`
	Names    map[string]string         `json:"names"`
	Combined SpeedEffective            `json:"combined"`
}

// validate rejects negative values, thread counts above engine.MaxSpeedThreads,
// and any default above its own limit.
func (l SpeedLimits) validate() error {
	if l.DefaultDownloadSeconds < 0 || l.DefaultUploadSeconds < 0 || l.MaxDownloadSeconds < 0 || l.MaxUploadSeconds < 0 {
		return requestError(CodeInvalid, "speed durations must be non-negative")
	}
	if l.DefaultDownloadThreads < 0 || l.DefaultUploadThreads < 0 || l.MaxDownloadThreads < 0 || l.MaxUploadThreads < 0 {
		return requestError(CodeInvalid, "speed thread counts must be non-negative")
	}
	if l.DefaultDownloadThreads > engine.MaxSpeedThreads || l.DefaultUploadThreads > engine.MaxSpeedThreads ||
		l.MaxDownloadThreads > engine.MaxSpeedThreads || l.MaxUploadThreads > engine.MaxSpeedThreads {
		return requestError(CodeInvalid, "speed thread counts must not exceed %d", engine.MaxSpeedThreads)
	}
	if l.MaxDownloadSeconds > 0 && l.DefaultDownloadSeconds > l.MaxDownloadSeconds {
		return requestError(CodeInvalid, "default download duration %ds exceeds the maximum %ds", l.DefaultDownloadSeconds, l.MaxDownloadSeconds)
	}
	if l.MaxUploadSeconds > 0 && l.DefaultUploadSeconds > l.MaxUploadSeconds {
		return requestError(CodeInvalid, "default upload duration %ds exceeds the maximum %ds", l.DefaultUploadSeconds, l.MaxUploadSeconds)
	}
	if l.MaxDownloadThreads > 0 && l.DefaultDownloadThreads > l.MaxDownloadThreads {
		return requestError(CodeInvalid, "default download threads %d exceeds the maximum %d", l.DefaultDownloadThreads, l.MaxDownloadThreads)
	}
	if l.MaxUploadThreads > 0 && l.DefaultUploadThreads > l.MaxUploadThreads {
		return requestError(CodeInvalid, "default upload threads %d exceeds the maximum %d", l.DefaultUploadThreads, l.MaxUploadThreads)
	}
	return nil
}

// speedConfigurable reports whether a backend honours task duration and thread
// overrides. All Shione backends—including MiaoSpeed/koipy slaves—apply task
// speed parameters within administrator limits.
func speedConfigurable(_ model.BackendKind) bool {
	return true
}

func pick(values ...int) int {
	for _, v := range values {
		if v > 0 {
			return v
		}
	}
	return 0
}

// effectiveSpeed resolves one backend's durations and thread counts: backend
// value, then the instance value, then the engine default. A default above the
// resolved limit is lowered to the limit.
func effectiveSpeed(global, backend SpeedLimits) SpeedEffective {
	e := SpeedEffective{
		MaxDownloadSeconds:     pick(backend.MaxDownloadSeconds, global.MaxDownloadSeconds),
		MaxUploadSeconds:       pick(backend.MaxUploadSeconds, global.MaxUploadSeconds),
		DefaultDownloadSeconds: pick(backend.DefaultDownloadSeconds, global.DefaultDownloadSeconds, engine.DefaultDownloadSeconds),
		DefaultUploadSeconds:   pick(backend.DefaultUploadSeconds, global.DefaultUploadSeconds, engine.DefaultUploadSeconds),
		MaxDownloadThreads:     min(pick(backend.MaxDownloadThreads, global.MaxDownloadThreads), engine.MaxSpeedThreads),
		MaxUploadThreads:       min(pick(backend.MaxUploadThreads, global.MaxUploadThreads), engine.MaxSpeedThreads),
		DefaultDownloadThreads: min(pick(backend.DefaultDownloadThreads, global.DefaultDownloadThreads, engine.DefaultDownloadThreads), engine.MaxSpeedThreads),
		DefaultUploadThreads:   min(pick(backend.DefaultUploadThreads, global.DefaultUploadThreads, engine.DefaultUploadThreads), engine.MaxSpeedThreads),
	}
	if e.MaxDownloadSeconds > 0 && e.DefaultDownloadSeconds > e.MaxDownloadSeconds {
		e.DefaultDownloadSeconds = e.MaxDownloadSeconds
	}
	if e.MaxUploadSeconds > 0 && e.DefaultUploadSeconds > e.MaxUploadSeconds {
		e.DefaultUploadSeconds = e.MaxUploadSeconds
	}
	if e.MaxDownloadThreads > 0 && e.DefaultDownloadThreads > e.MaxDownloadThreads {
		e.DefaultDownloadThreads = e.MaxDownloadThreads
	}
	if e.MaxUploadThreads > 0 && e.DefaultUploadThreads > e.MaxUploadThreads {
		e.DefaultUploadThreads = e.MaxUploadThreads
	}
	return e
}

// effectiveSpeedForBackend resolves a backend's effective speed defaults and
// limits. For BackendMiaoSpeed, unspecified defaults fall back to the slave's
// own configured option (if known) before any instance-wide default, and remain
// 0 (deferring to the slave's native config) rather than forcing Shione's
// hardcoded engine defaults (15s / 1 thread). Administrator Max* limits still
// clamp defaults and reject over-limit requests.
func effectiveSpeedForBackend(global SpeedLimits, b Backend, koipyOpts map[string]compat.Configs) SpeedEffective {
	if b.Kind != model.BackendMiaoSpeed {
		return effectiveSpeed(global, b.SpeedLimits)
	}
	var opt compat.Configs
	if koipyOpts != nil {
		opt = koipyOpts[b.ID]
	}
	e := SpeedEffective{
		MaxDownloadSeconds:     pick(b.MaxDownloadSeconds, global.MaxDownloadSeconds),
		MaxUploadSeconds:       pick(b.MaxUploadSeconds, global.MaxUploadSeconds),
		DefaultDownloadSeconds: pick(b.DefaultDownloadSeconds, int(opt.DownloadDuration), global.DefaultDownloadSeconds),
		DefaultUploadSeconds:   pick(b.DefaultUploadSeconds, int(opt.UploadDuration), global.DefaultUploadSeconds),
		MaxDownloadThreads:     min(pick(b.MaxDownloadThreads, global.MaxDownloadThreads), engine.MaxSpeedThreads),
		MaxUploadThreads:       min(pick(b.MaxUploadThreads, global.MaxUploadThreads), engine.MaxSpeedThreads),
		DefaultDownloadThreads: min(pick(b.DefaultDownloadThreads, opt.DownloadThreading, global.DefaultDownloadThreads), engine.MaxSpeedThreads),
		DefaultUploadThreads:   min(pick(b.DefaultUploadThreads, opt.UploadThreading, global.DefaultUploadThreads), engine.MaxSpeedThreads),
	}
	if e.MaxDownloadSeconds > 0 && e.DefaultDownloadSeconds > e.MaxDownloadSeconds {
		e.DefaultDownloadSeconds = e.MaxDownloadSeconds
	}
	if e.MaxUploadSeconds > 0 && e.DefaultUploadSeconds > e.MaxUploadSeconds {
		e.DefaultUploadSeconds = e.MaxUploadSeconds
	}
	if e.MaxDownloadThreads > 0 && e.DefaultDownloadThreads > e.MaxDownloadThreads {
		e.DefaultDownloadThreads = e.MaxDownloadThreads
	}
	if e.MaxUploadThreads > 0 && e.DefaultUploadThreads > e.MaxUploadThreads {
		e.DefaultUploadThreads = e.MaxUploadThreads
	}
	return e
}

func (c *Controller) koipySlaveOptions(ctx context.Context) map[string]compat.Configs {
	out := map[string]compat.Configs{}
	if stored, err := c.LoadStoredKoipySlaves(ctx); err == nil {
		for id, rec := range stored {
			out[id] = rec.Option
		}
	}
	for id, rec := range c.staticKoipySlaves() {
		out[id] = rec.Option
	}
	return out
}

// freeze returns the durations and thread counts a task requesting params uses
// on this backend, or a SpeedLimitExceeded error when a requested value is
// above the effective limit.
func (e SpeedEffective) freeze(params Params, b Backend) (FrozenSpeed, error) {
	var f FrozenSpeed
	if b.Kind == model.BackendMiaoSpeed {
		f = FrozenSpeed{
			DownloadSeconds: pick(params.DownloadSeconds, e.DefaultDownloadSeconds),
			UploadSeconds:   pick(params.UploadSeconds, e.DefaultUploadSeconds),
			DownloadThreads: pick(params.DownloadThreads, e.DefaultDownloadThreads),
			UploadThreads:   pick(params.UploadThreads, e.DefaultUploadThreads),
		}
	} else {
		f = FrozenSpeed{
			DownloadSeconds: pick(params.DownloadSeconds, e.DefaultDownloadSeconds),
			UploadSeconds:   pick(params.UploadSeconds, e.DefaultUploadSeconds),
			DownloadThreads: pick(params.DownloadThreads, e.DefaultDownloadThreads, engine.DefaultDownloadThreads),
			UploadThreads:   pick(params.UploadThreads, e.DefaultUploadThreads, engine.DefaultUploadThreads),
		}
	}
	exceededDuration := func(direction string, requested, limit int) error {
		return &RequestError{Code: CodeInvalid,
			Message: fmt.Sprintf("the %s duration of %ds exceeds the %ds limit of backend %s", direction, requested, limit, b.Name),
			Details: SpeedLimitExceeded{BackendID: b.ID, BackendName: b.Name, Kind: "duration", Direction: direction, Requested: requested, MaxSeconds: limit}}
	}
	exceededThreads := func(direction string, requested, limit int) error {
		return &RequestError{Code: CodeInvalid,
			Message: fmt.Sprintf("the %s thread count of %d exceeds the %d thread limit of backend %s", direction, requested, limit, b.Name),
			Details: SpeedLimitExceeded{BackendID: b.ID, BackendName: b.Name, Kind: "threads", Direction: direction, RequestedThreads: requested, MaxThreads: limit}}
	}
	if e.MaxDownloadSeconds > 0 && f.DownloadSeconds > e.MaxDownloadSeconds {
		return f, exceededDuration("download", f.DownloadSeconds, e.MaxDownloadSeconds)
	}
	if e.MaxUploadSeconds > 0 && f.UploadSeconds > e.MaxUploadSeconds {
		return f, exceededDuration("upload", f.UploadSeconds, e.MaxUploadSeconds)
	}
	if e.MaxDownloadThreads > 0 && f.DownloadThreads > e.MaxDownloadThreads {
		return f, exceededThreads("download", f.DownloadThreads, e.MaxDownloadThreads)
	}
	if f.DownloadThreads > engine.MaxSpeedThreads {
		return f, exceededThreads("download", f.DownloadThreads, engine.MaxSpeedThreads)
	}
	if e.MaxUploadThreads > 0 && f.UploadThreads > e.MaxUploadThreads {
		return f, exceededThreads("upload", f.UploadThreads, e.MaxUploadThreads)
	}
	if f.UploadThreads > engine.MaxSpeedThreads {
		return f, exceededThreads("upload", f.UploadThreads, engine.MaxSpeedThreads)
	}
	return f, nil
}

// Clamp applies the effective default to an empty duration and lowers a
// duration above the limit to the limit. The koipy forward entry uses it
// because a compatibility request is truncated, never rejected.
func (e SpeedEffective) Clamp(download, upload int) (int, int) {
	download, upload = pick(download, e.DefaultDownloadSeconds), pick(upload, e.DefaultUploadSeconds)
	if e.MaxDownloadSeconds > 0 {
		download = min(download, e.MaxDownloadSeconds)
	}
	if e.MaxUploadSeconds > 0 {
		upload = min(upload, e.MaxUploadSeconds)
	}
	return download, upload
}

// ClampThreads applies the effective default to an empty thread count and
// lowers a thread count above the effective limit (or engine hard cap) to the
// limit. The koipy forward entry uses it because a compatibility request is
// truncated, never rejected.
func (e SpeedEffective) ClampThreads(download, upload int) (int, int) {
	download = pick(download, e.DefaultDownloadThreads, engine.DefaultDownloadThreads)
	upload = pick(upload, e.DefaultUploadThreads, engine.DefaultUploadThreads)
	if e.MaxDownloadThreads > 0 {
		download = min(download, e.MaxDownloadThreads)
	}
	if e.MaxUploadThreads > 0 {
		upload = min(upload, e.MaxUploadThreads)
	}
	download = min(download, engine.MaxSpeedThreads)
	upload = min(upload, engine.MaxSpeedThreads)
	return download, upload
}

// validateParamDurations rejects negative durations and thread counts. Zero
// keeps its meaning "use the backend default".
func validateParamDurations(p Params) error {
	if p.DownloadSeconds < 0 || p.UploadSeconds < 0 {
		return requestError(CodeInvalid, "speed durations must be non-negative")
	}
	if p.DownloadThreads < 0 || p.UploadThreads < 0 {
		return requestError(CodeInvalid, "speed thread counts must be non-negative")
	}
	return nil
}

// validateParams checks speed durations as well as timeout, concurrency and
// sort_by parameter bounds.
func validateParams(p Params) error {
	if err := validateParamDurations(p); err != nil {
		return err
	}
	if err := p.Validate(); err != nil {
		return requestError(CodeInvalid, "%s", err.Error())
	}
	return nil
}

// checkConcurrency validates requested node concurrency against group policy
// and every selected backend's configured maximum concurrency. Zero means "use
// backend default" and is always allowed.
func (c *Controller) checkConcurrency(ctx context.Context, g Group, params Params, backendIDs []string) error {
	if params.Concurrency <= 0 {
		return nil
	}
	if g.ID != "" {
		if groupLimit := effectiveGroupMaxConcurrency(g); groupLimit > 0 && params.Concurrency > groupLimit {
			return &RequestError{
				Code:    CodeInvalid,
				Message: fmt.Sprintf("concurrency %d exceeds group policy limit %d", params.Concurrency, groupLimit),
				Details: ConcurrencyLimitExceeded{
					Requested:      params.Concurrency,
					MaxConcurrency: groupLimit,
					Source:         "group",
				},
			}
		}
	}
	for _, id := range backendIDs {
		b, err := c.store.loadBackend(id)
		if err != nil {
			return err
		}
		limit := max(1, b.MaxConcurrentNodes)
		if params.Concurrency > limit {
			return &RequestError{
				Code:    CodeInvalid,
				Message: fmt.Sprintf("concurrency %d exceeds the %d limit of backend %s", params.Concurrency, limit, b.Name),
				Details: ConcurrencyLimitExceeded{
					BackendID:      b.ID,
					BackendName:    b.Name,
					Requested:      params.Concurrency,
					MaxConcurrency: limit,
					Source:         "backend",
				},
			}
		}
	}
	return nil
}

// normalizedParams fills the documented defaults of every field except the
// speed durations and thread counts, which stay as requested so each backend
// applies its own effective default when the task is confirmed.
func normalizedParams(p Params) Params {
	n := p.Normalized()
	n.DownloadSeconds, n.UploadSeconds = p.DownloadSeconds, p.UploadSeconds
	n.DownloadThreads, n.UploadThreads = p.DownloadThreads, p.UploadThreads
	return n
}

// loadSpeedSettings returns the stored instance-wide duration settings.
// Missing settings are all zero (engine default, no limit).
func loadSpeedSettings(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (SpeedLimits, error) {
	var s SpeedLimits
	var raw string
	err := q.QueryRowContext(ctx, "SELECT value FROM system_settings WHERE key=?", speedSettingKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal([]byte(raw), &s)
}

// SaveSpeed validates and stores the instance-wide duration settings (admin
// only). Existing tasks keep their frozen durations.
func (c *Controller) SaveSpeed(ctx context.Context, actor string, in SpeedLimits) (SpeedLimits, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return SpeedLimits{}, err
	}
	if err := in.validate(); err != nil {
		return SpeedLimits{}, err
	}
	// Serialize with confirmation so a task is admitted under one setting.
	c.configMu.Lock()
	defer c.configMu.Unlock()
	if err := c.saveSettingJSON(ctx, actor, speedSettingKey, "settings.speed", in); err != nil {
		return SpeedLimits{}, err
	}
	return in, nil
}

// EffectiveSpeed reports the effective durations of a backend by ID. An
// unknown ID (for example a compatibility entry that is not registered as a
// backend) uses the instance-wide settings only.
func (c *Controller) EffectiveSpeed(ctx context.Context, backendID string) (SpeedEffective, error) {
	global, err := loadSpeedSettings(ctx, c.store.reader())
	if err != nil {
		return SpeedEffective{}, err
	}
	b, err := c.store.loadBackend(backendID)
	if err != nil {
		if IsCode(err, CodeNotFound) {
			return effectiveSpeed(global, SpeedLimits{}), nil
		}
		return SpeedEffective{}, err
	}
	return effectiveSpeedForBackend(global, b, c.koipySlaveOptions(ctx)), nil
}

// ScopedSpeed reports the effective durations of the given backends (or of
// every backend visible in the scope when ids is empty).
func (c *Controller) ScopedSpeed(ctx context.Context, actor, group string, ids []string) (SpeedSummary, error) {
	visible, err := c.ScopedBackends(ctx, actor, group)
	if err != nil {
		return SpeedSummary{}, err
	}
	return c.speedSummaryFor(ctx, visible, ids)
}

func (c *Controller) speedSummaryFor(ctx context.Context, visible []BackendView, ids []string) (SpeedSummary, error) {
	global, err := loadSpeedSettings(ctx, c.store.reader())
	if err != nil {
		return SpeedSummary{}, err
	}
	koipyOpts := c.koipySlaveOptions(ctx)
	out := SpeedSummary{Backends: map[string]SpeedEffective{}, Names: map[string]string{}}
	first := true
	for _, view := range visible {
		if len(ids) > 0 && !slices.Contains(ids, view.ID) {
			continue
		}
		b, err := c.store.loadBackend(view.ID)
		if err != nil {
			if IsCode(err, CodeNotFound) {
				continue
			}
			return SpeedSummary{}, err
		}
		if !speedConfigurable(b.Kind) {
			continue
		}
		e := effectiveSpeedForBackend(global, b, koipyOpts)
		out.Backends[b.ID] = e
		out.Names[b.ID] = b.Name
		out.Combined = combineSpeed(out.Combined, e, first)
		first = false
	}
	if first {
		out.Combined = effectiveSpeed(global, SpeedLimits{})
	}
	return out, nil
}

// combineSpeed narrows acc by e: the smallest non-zero limit and the smallest
// non-zero default, clamped to the combined limit so each default stays within
// every combined backend's ceiling.
func combineSpeed(acc, e SpeedEffective, first bool) SpeedEffective {
	if first {
		return e
	}
	minNonZero := func(a, b int) int {
		switch {
		case a == 0:
			return b
		case b == 0:
			return a
		}
		return min(a, b)
	}
	out := SpeedEffective{
		DefaultDownloadSeconds: minNonZero(acc.DefaultDownloadSeconds, e.DefaultDownloadSeconds),
		DefaultUploadSeconds:   minNonZero(acc.DefaultUploadSeconds, e.DefaultUploadSeconds),
		MaxDownloadSeconds:     minNonZero(acc.MaxDownloadSeconds, e.MaxDownloadSeconds),
		MaxUploadSeconds:       minNonZero(acc.MaxUploadSeconds, e.MaxUploadSeconds),
		DefaultDownloadThreads: minNonZero(acc.DefaultDownloadThreads, e.DefaultDownloadThreads),
		DefaultUploadThreads:   minNonZero(acc.DefaultUploadThreads, e.DefaultUploadThreads),
		MaxDownloadThreads:     minNonZero(acc.MaxDownloadThreads, e.MaxDownloadThreads),
		MaxUploadThreads:       minNonZero(acc.MaxUploadThreads, e.MaxUploadThreads),
	}
	if out.MaxDownloadSeconds > 0 && out.DefaultDownloadSeconds > out.MaxDownloadSeconds {
		out.DefaultDownloadSeconds = out.MaxDownloadSeconds
	}
	if out.MaxUploadSeconds > 0 && out.DefaultUploadSeconds > out.MaxUploadSeconds {
		out.DefaultUploadSeconds = out.MaxUploadSeconds
	}
	if out.MaxDownloadThreads > 0 && out.DefaultDownloadThreads > out.MaxDownloadThreads {
		out.DefaultDownloadThreads = out.MaxDownloadThreads
	}
	if out.MaxUploadThreads > 0 && out.DefaultUploadThreads > out.MaxUploadThreads {
		out.DefaultUploadThreads = out.MaxUploadThreads
	}
	return out
}

// checkSpeed validates params against every selected backend that honours
// task durations and threads. Rules use it so a saved rule cannot exceed a limit.
func (c *Controller) checkSpeed(ctx context.Context, params Params, backendIDs []string) error {
	if err := validateParamDurations(params); err != nil {
		return err
	}
	if params.DownloadSeconds == 0 && params.UploadSeconds == 0 && params.DownloadThreads == 0 && params.UploadThreads == 0 {
		return nil
	}
	global, err := loadSpeedSettings(ctx, c.store.reader())
	if err != nil {
		return err
	}
	koipyOpts := c.koipySlaveOptions(ctx)
	for _, id := range backendIDs {
		b, err := c.store.loadBackend(id)
		if err != nil {
			return err
		}
		if !speedConfigurable(b.Kind) {
			continue
		}
		if _, err = effectiveSpeedForBackend(global, b, koipyOpts).freeze(params, b); err != nil {
			return err
		}
	}
	return nil
}

// frozenSpeeds returns the per-backend durations frozen at confirmation.
// Tasks confirmed before duration limits existed have none.
func (c *Controller) frozenSpeeds(ctx context.Context, taskID string) (map[string]FrozenSpeed, error) {
	var raw string
	err := c.store.db.QueryRowContext(ctx, "SELECT caps FROM task_budget WHERE task_id=?", taskID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) || raw == "" {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	caps := map[string]backendBudget{}
	if err = json.Unmarshal([]byte(raw), &caps); err != nil {
		return nil, err
	}
	var out map[string]FrozenSpeed
	for id, cap := range caps {
		if cap.Speed == nil {
			continue
		}
		if out == nil {
			out = map[string]FrozenSpeed{}
		}
		out[id] = *cap.Speed
	}
	return out, nil
}

// withFrozenSpeed applies a backend's frozen durations and thread counts to
// the task params.
func withFrozenSpeed(p Params, f *FrozenSpeed) Params {
	if f != nil {
		p.DownloadSeconds, p.UploadSeconds = f.DownloadSeconds, f.UploadSeconds
		if f.DownloadThreads > 0 {
			p.DownloadThreads = f.DownloadThreads
		}
		if f.UploadThreads > 0 {
			p.UploadThreads = f.UploadThreads
		}
	}
	return p
}

// withFrozenSpeedForBackend applies a backend's frozen speed parameters while
// preserving MiaoSpeed's configured defaults (0 = leave slave option intact)
// for any unspecified speed or latency sample fields.
func withFrozenSpeedForBackend(p Params, kind model.BackendKind, f *FrozenSpeed, preserveSlaveLatency bool) Params {
	if kind != model.BackendMiaoSpeed {
		return withFrozenSpeed(p, f)
	}
	if f != nil {
		p.DownloadSeconds = f.DownloadSeconds
		p.UploadSeconds = f.UploadSeconds
		p.DownloadThreads = f.DownloadThreads
		p.UploadThreads = f.UploadThreads
	}
	if preserveSlaveLatency {
		p.LatencySamples = 0
	}
	return p
}
