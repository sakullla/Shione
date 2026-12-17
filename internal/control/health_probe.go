package control

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/tideecho/tideecho/internal/buildinfo"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
	"github.com/tideecho/tideecho/internal/worker"
)

const (
	healthProbeConcurrency = 4
	healthProbeTimeout     = 5 * time.Second
)

// BackendCheckFilter narrows the backends returned by CheckBackends.
type BackendCheckFilter struct {
	Include []string `json:"include,omitempty"`
	Exclude []string `json:"exclude,omitempty"`
	Slave   string   `json:"slave,omitempty"`
}

// BackendCheckItem is the sanitized per-backend health summary returned by
// CheckBackends and GET /v1/backends/check. It never includes internal
// addresses, URLs, or credentials.
type BackendCheckItem struct {
	ID                  string              `json:"id"`
	Name                string              `json:"name"`
	Kind                model.BackendKind   `json:"kind"`
	State               model.BackendState  `json:"state"`
	LatencyMS           int                 `json:"latency_ms,omitempty"`
	CheckedAt           *time.Time          `json:"checked_at,omitempty"`
	Version             string              `json:"version,omitempty"`
	Kernel              model.KernelVersion `json:"kernel,omitzero"`
	ConsecutiveFailures int                 `json:"consecutive_failures,omitempty"`
	Summary             string              `json:"summary,omitempty"`
	Error               string              `json:"error,omitempty"`
}

// BackendCheckResult aggregates space-isolated backend health status.
type BackendCheckResult struct {
	GroupID   string             `json:"group_id,omitempty"`
	CheckedAt time.Time          `json:"checked_at"`
	Total     int                `json:"total"`
	Online    int                `json:"online"`
	Degraded  int                `json:"degraded"`
	Offline   int                `json:"offline"`
	Backends  []BackendCheckItem `json:"backends"`
}

func (c *Controller) wakeHealthProbe() {
	if c == nil || c.probeWakeCh == nil {
		return
	}
	select {
	case c.probeWakeCh <- struct{}{}:
	default:
	}
}

func (c *Controller) healthProbeLoop(ctx context.Context) {
	for {
		settings, err := loadTaskSettings(ctx, c.store.reader())
		if err != nil {
			settings = DefaultTaskSettings()
		}
		interval := settings.HealthProbeIntervalSeconds
		if interval <= 0 {
			select {
			case <-ctx.Done():
				return
			case <-c.probeWakeCh:
				continue
			}
		}
		timer := time.NewTimer(time.Duration(interval) * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-c.probeWakeCh:
			timer.Stop()
			continue
		case <-timer.C:
			c.ProbeForwardBackendsOnce(ctx)
		}
	}
}

// ProbeForwardBackendsOnce executes one bounded health probe sweep across all
// registered forward remote, forward miaospeed, and connected reverse
// miaospeed backends.
func (c *Controller) ProbeForwardBackendsOnce(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	settings, err := loadTaskSettings(ctx, c.store.reader())
	if err != nil {
		settings = DefaultTaskSettings()
	}
	threshold := settings.HealthProbeFailureThreshold
	if threshold < 1 {
		threshold = DefaultHealthProbeFailureThreshold
	}
	list, err := c.store.listBackends()
	if err != nil || len(list) == 0 {
		return
	}
	reverseSlaves := c.reverseKoipyBackendSet(ctx)
	var targets []Backend
	for _, b := range list {
		if c.isCheckProbeBackend(b, reverseSlaves) {
			targets = append(targets, b)
		}
	}
	if len(targets) == 0 {
		return
	}
	sem := make(chan struct{}, healthProbeConcurrency)
	var wg sync.WaitGroup
	for _, b := range targets {
		if ctx.Err() != nil {
			break
		}
		b := b
		isRev := reverseSlaves[b.ID]
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			_, _, _ = c.probeAndRecordBackend(ctx, b, threshold, isRev)
		}()
	}
	wg.Wait()
}

func (c *Controller) reverseKoipyBackendSet(ctx context.Context) map[string]bool {
	out := map[string]bool{}
	for id, rec := range c.staticKoipySlaves() {
		if rec.Mode == KoipyModeReverse {
			out[id] = true
		}
	}
	if stored, err := c.LoadStoredKoipySlaves(ctx); err == nil {
		for id, rec := range stored {
			if rec.Mode == KoipyModeReverse {
				out[id] = true
			}
		}
	}
	return out
}

func (c *Controller) isForwardProbeBackend(b Backend, reverseSlaves map[string]bool) bool {
	switch b.Kind {
	case model.BackendRemote:
		return true
	case model.BackendMiaoSpeed:
		if reverseSlaves[b.ID] {
			return false
		}
		return c.slaveSupportsFor(b.ID) != nil
	default:
		return false
	}
}

func (c *Controller) isReverseKoipyConnected(id string, b Backend) bool {
	c.settingsMu.RLock()
	applier := c.applier
	c.settingsMu.RUnlock()
	if applier != nil {
		return applier.KoipyReverseConnected(id)
	}
	return b.State == model.BackendOnline
}

func (c *Controller) isCheckProbeBackend(b Backend, reverseSlaves map[string]bool) bool {
	if c.isForwardProbeBackend(b, reverseSlaves) {
		return true
	}
	if b.Kind == model.BackendMiaoSpeed && reverseSlaves[b.ID] && c.slaveSupportsFor(b.ID) != nil {
		return c.isReverseKoipyConnected(b.ID, b)
	}
	return false
}

func (c *Controller) isBackendBusy(ctx context.Context, backendID string) bool {
	if c.scheduler != nil && c.scheduler.isBackendRunning(backendID) {
		return true
	}
	var busy bool
	err := c.store.reader().QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM task_backends tb
		JOIN tasks t ON t.id = tb.task_id
		WHERE tb.backend_id = ? AND tb.state = ? AND t.state IN (?, ?)
	)`, backendID, string(RunRunning), string(model.TaskRunning), string(model.TaskCanceling)).Scan(&busy)
	return err == nil && busy
}

func (c *Controller) probeExecutor(ctx context.Context, b Backend) (worker.Capabilities, bool, error) {
	exec, release, err := c.acquire(b)
	if err != nil {
		return worker.Capabilities{}, false, err
	}
	defer release()
	probeCtx, cancel := context.WithTimeout(ctx, healthProbeTimeout)
	defer cancel()
	// For MiaoSpeed backends, Capabilities() is static+cached (to avoid burning
	// msr-v1 reverse sessions during preview/dispatch), so explicit health
	// probes must call ProbeVersion/Probe directly to verify live connectivity
	// and refresh MiaoSpeedVersion.
	if b.Kind == model.BackendMiaoSpeed {
		if pv, ok := exec.(interface{ ProbeVersion(context.Context) (string, error) }); ok {
			ver, e := pv.ProbeVersion(probeCtx)
			if e != nil {
				return worker.Capabilities{}, false, e
			}
			if m, ok := exec.(worker.ManagedExecutor); ok {
				if caps, cErr := m.Capabilities(probeCtx); cErr == nil {
					if ver != "" {
						caps.Version = ver
					}
					return caps, true, nil
				}
			}
			return worker.Capabilities{Version: ver}, false, nil
		}
		if p, ok := exec.(interface{ Probe(context.Context) error }); ok {
			return worker.Capabilities{}, false, p.Probe(probeCtx)
		}
	}
	if m, ok := exec.(worker.ManagedExecutor); ok {
		caps, e := m.Capabilities(probeCtx)
		return caps, e == nil, e
	}
	if pv, ok := exec.(interface{ ProbeVersion(context.Context) (string, error) }); ok {
		ver, e := pv.ProbeVersion(probeCtx)
		return worker.Capabilities{Version: ver}, false, e
	}
	if p, ok := exec.(interface{ Probe(context.Context) error }); ok {
		return worker.Capabilities{}, false, p.Probe(probeCtx)
	}
	_, err = exec.Status(probeCtx, "_probe", b.ID, 1)
	return worker.Capabilities{}, false, err
}

func (c *Controller) probeAndRecordForwardBackend(ctx context.Context, b Backend, threshold int) (Backend, worker.Capabilities, error) {
	return c.probeAndRecordBackend(ctx, b, threshold, false)
}

func (c *Controller) probeAndRecordBackend(ctx context.Context, b Backend, threshold int, isReverse bool) (Backend, worker.Capabilities, error) {
	if threshold < 1 {
		threshold = DefaultHealthProbeFailureThreshold
	}
	start := time.Now()
	caps, hasCaps, probeErr := c.probeExecutor(ctx, b)
	elapsedMS := int(time.Since(start).Milliseconds())
	if probeErr == nil && elapsedMS < 1 {
		elapsedMS = 1
	}
	busy := false
	if probeErr != nil {
		busy = c.isBackendBusy(ctx, b.ID)
	}

	c.configMu.Lock()
	defer c.configMu.Unlock()
	cur, loadErr := c.store.loadBackend(b.ID)
	if loadErr != nil {
		return b, caps, probeErr
	}
	now := c.now()
	cur.ProbeCheckedAt = &now
	if probeErr == nil {
		cur.State = model.BackendOnline
		cur.Failure = nil
		cur.LastSeen = now
		cur.ProbeLatencyMS = elapsedMS
		cur.ConsecutiveFailures = 0
		if v := clipText(caps.Version, 64); v != "" {
			cur.Version = v
		}
		if caps.Kernel.Name != "" {
			cur.Kernel = caps.Kernel
		}
		if err := c.store.putBackend(cur, now, ""); err == nil && hasCaps {
			c.setCachedCapabilities(cur, caps)
		}
		return cur, caps, nil
	}

	// A connected reverse MiaoSpeed slave's online/offline state tracks its
	// msr-v1 session lifecycle: a transient probe timeout while sessions are
	// still connected must not flip it offline.
	if isReverse && c.isReverseKoipyConnected(cur.ID, cur) {
		return cur, caps, probeErr
	}

	fail := &model.Failure{
		Code:      CodeBackendOffline,
		Owner:     model.OwnerBackend,
		BackendID: cur.ID,
		Message:   importer.Redact(probeErr.Error()),
	}
	cur.Failure = redactFailure(fail)
	cur.ProbeLatencyMS = 0
	if !busy {
		cur.ConsecutiveFailures++
		if cur.ConsecutiveFailures >= threshold {
			cur.State = model.BackendOffline
			c.invalidateCapabilities(cur.ID)
		}
	}
	_ = c.store.putBackend(cur, now, "")
	return cur, caps, probeErr
}

// CheckBackends returns a space-isolated, credential-free health summary of
// visible backends. Hidden backends are omitted for non-administrators and
// group spaces are restricted to enabled group backends.
func (c *Controller) CheckBackends(ctx context.Context, actor, groupID string, filter BackendCheckFilter, probeNow bool) (BackendCheckResult, error) {
	canonicalActor, g, err := c.scopeActor(ctx, actor, groupID, false)
	if err != nil {
		return BackendCheckResult{}, err
	}
	admin := c.actorIsAdmin(ctx, canonicalActor)
	visible, err := c.scopedBackendsFor(ctx, groupID, g, admin)
	if err != nil {
		return BackendCheckResult{}, err
	}
	filtered := filterBackendViews(visible, filter)
	if probeNow && len(filtered) > 0 {
		settings, sErr := loadTaskSettings(ctx, c.store.reader())
		if sErr != nil {
			settings = DefaultTaskSettings()
		}
		threshold := settings.HealthProbeFailureThreshold
		if threshold < 1 {
			threshold = DefaultHealthProbeFailureThreshold
		}
		reverseSlaves := c.reverseKoipyBackendSet(ctx)
		sem := make(chan struct{}, healthProbeConcurrency)
		var wg sync.WaitGroup
		updated := make(map[string]BackendView, len(filtered))
		var mu sync.Mutex
		for _, v := range filtered {
			v := v
			b, lErr := c.store.loadBackend(v.ID)
			if lErr != nil {
				continue
			}
			if !c.isCheckProbeBackend(b, reverseSlaves) {
				continue
			}
			isRev := reverseSlaves[b.ID]
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				cur, _, _ := c.probeAndRecordBackend(ctx, b, threshold, isRev)
				mu.Lock()
				updated[cur.ID] = backendView(cur)
				mu.Unlock()
			}()
		}
		wg.Wait()
		for i := range filtered {
			if u, ok := updated[filtered[i].ID]; ok {
				filtered[i] = u
			}
		}
	}

	now := c.now()
	res := BackendCheckResult{
		GroupID:   groupID,
		CheckedAt: now,
		Total:     len(filtered),
		Backends:  make([]BackendCheckItem, 0, len(filtered)),
	}
	for _, v := range filtered {
		switch v.State {
		case model.BackendOnline:
			res.Online++
		case model.BackendDegraded:
			res.Degraded++
		default:
			res.Offline++
		}
		version := v.Version
		if version == "" && v.Kind == model.BackendLocal {
			version = buildinfo.Version
		}
		latency := v.ProbeLatencyMS
		if latency == 0 && v.Kind == model.BackendLocal && v.State == model.BackendOnline {
			latency = 1
		}
		errMsg := ""
		if v.Failure != nil {
			errMsg = netinfo.Mask(importer.Redact(v.Failure.Message))
		}
		summary := backendCheckSummary(v, latency, errMsg)
		res.Backends = append(res.Backends, BackendCheckItem{
			ID:                  v.ID,
			Name:                netinfo.Mask(v.Name),
			Kind:                v.Kind,
			State:               v.State,
			LatencyMS:           latency,
			CheckedAt:           v.ProbeCheckedAt,
			Version:             version,
			Kernel:              v.Kernel,
			ConsecutiveFailures: v.ConsecutiveFailures,
			Summary:             summary,
			Error:               errMsg,
		})
	}
	return res, nil
}

func filterBackendViews(views []BackendView, filter BackendCheckFilter) []BackendView {
	slave := strings.ToLower(strings.TrimSpace(filter.Slave))
	inc := make([]string, 0, len(filter.Include))
	for _, t := range filter.Include {
		if s := strings.ToLower(strings.TrimSpace(t)); s != "" {
			inc = append(inc, s)
		}
	}
	exc := make([]string, 0, len(filter.Exclude))
	for _, t := range filter.Exclude {
		if s := strings.ToLower(strings.TrimSpace(t)); s != "" {
			exc = append(exc, s)
		}
	}
	out := make([]BackendView, 0, len(views))
	for _, v := range views {
		idLow := strings.ToLower(v.ID)
		nameLow := strings.ToLower(v.Name)
		if slave != "" && idLow != slave && !strings.Contains(idLow, slave) && !strings.Contains(nameLow, slave) {
			continue
		}
		if len(inc) > 0 {
			matched := false
			for _, term := range inc {
				if strings.Contains(idLow, term) || strings.Contains(nameLow, term) {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		if len(exc) > 0 {
			excluded := false
			for _, term := range exc {
				if strings.Contains(idLow, term) || strings.Contains(nameLow, term) {
					excluded = true
					break
				}
			}
			if excluded {
				continue
			}
		}
		out = append(out, v)
	}
	return out
}

func backendCheckSummary(v BackendView, latencyMS int, errMsg string) string {
	switch v.State {
	case model.BackendOnline:
		if latencyMS > 0 {
			return "online"
		}
		return "online"
	case model.BackendDegraded:
		if errMsg != "" {
			return "degraded: " + errMsg
		}
		return "degraded"
	default:
		if errMsg != "" {
			return "offline: " + errMsg
		}
		return "offline"
	}
}
