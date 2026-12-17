package control

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sync"

	"github.com/tideecho/tideecho/internal/engine"
)

// RateLimitExceeded is the RequestError detail attached to HTTP 429
// (CodeRateLimited) responses when user or group submission rate limits fire.
type RateLimitExceeded struct {
	Scope             string `json:"scope"`
	Limit             int    `json:"limit"`
	WindowSeconds     int    `json:"window_seconds"`
	RetryAfterSeconds int    `json:"retry_after_seconds"`
}

type queuedTask struct {
	id                string
	backends          []string
	bandwidthBackends []string
}

type runningTask struct {
	id                string
	backends          []string
	bandwidthBackends []string
}

type taskScheduler struct {
	ctrl *Controller

	mu            sync.Mutex
	queued        []queuedTask
	queuedSet     map[string]struct{}
	running       map[string]runningTask
	bandwidthBusy map[string]map[string]struct{} // backendID -> set of active bandwidth taskIDs
	notifyCh      chan struct{}
}

func newTaskScheduler(ctrl *Controller) *taskScheduler {
	return &taskScheduler{
		ctrl:          ctrl,
		queuedSet:     map[string]struct{}{},
		running:       map[string]runningTask{},
		bandwidthBusy: map[string]map[string]struct{}{},
		notifyCh:      make(chan struct{}, 1),
	}
}

func itemsIncludeBandwidth(items []string) bool {
	for _, id := range items {
		if id == engine.ItemDownload || id == engine.ItemUpload {
			return true
		}
	}
	return false
}

func (s *taskScheduler) signal() {
	if s == nil {
		return
	}
	select {
	case s.notifyCh <- struct{}{}:
	default:
	}
}

// enqueue adds a task to the FIFO queue if it is not already queued or running,
// returning the queued task IDs whose queue metadata changed.
func (s *taskScheduler) enqueue(item queuedTask) (added bool, queuedIDs []string) {
	if s == nil || item.id == "" {
		return false, nil
	}
	s.mu.Lock()
	if _, ok := s.running[item.id]; ok {
		s.mu.Unlock()
		return false, nil
	}
	if _, ok := s.queuedSet[item.id]; ok {
		s.mu.Unlock()
		return false, nil
	}
	item.backends = slices.Clone(item.backends)
	item.bandwidthBackends = slices.Clone(item.bandwidthBackends)
	s.queued = append(s.queued, item)
	s.queuedSet[item.id] = struct{}{}
	queuedIDs = s.queuedIDsLocked()
	s.mu.Unlock()
	s.signal()
	return true, queuedIDs
}

// removeQueued removes a pending task from the FIFO queue (for example on
// Cancel or deletion) and returns the remaining queued task IDs so their
// positions can be broadcast.
func (s *taskScheduler) removeQueued(taskID string) (removed bool, remainingIDs []string) {
	if s == nil || taskID == "" {
		return false, nil
	}
	s.mu.Lock()
	if _, ok := s.queuedSet[taskID]; !ok {
		s.mu.Unlock()
		return false, nil
	}
	delete(s.queuedSet, taskID)
	for i := range s.queued {
		if s.queued[i].id == taskID {
			s.queued = append(s.queued[:i], s.queued[i+1:]...)
			removed = true
			break
		}
	}
	remainingIDs = s.queuedIDsLocked()
	s.mu.Unlock()
	if removed {
		s.signal()
	}
	return removed, remainingIDs
}

func (s *taskScheduler) finish(taskID string) {
	if s == nil || taskID == "" {
		return
	}
	s.mu.Lock()
	if rt, ok := s.running[taskID]; ok {
		delete(s.running, taskID)
		for _, bid := range rt.bandwidthBackends {
			if set := s.bandwidthBusy[bid]; set != nil {
				delete(set, taskID)
				if len(set) == 0 {
					delete(s.bandwidthBusy, bid)
				}
			}
		}
	}
	s.mu.Unlock()
	s.signal()
}

func (s *taskScheduler) queuePosition(taskID string) (pos int, length int) {
	if s == nil || taskID == "" {
		return 0, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	length = len(s.queued)
	if length == 0 {
		return 0, 0
	}
	for i, q := range s.queued {
		if q.id == taskID {
			return i + 1, length
		}
	}
	return 0, 0
}

func (s *taskScheduler) isTracked(taskID string) bool {
	if s == nil || taskID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.running[taskID]; ok {
		return true
	}
	_, ok := s.queuedSet[taskID]
	return ok
}

func (s *taskScheduler) isBackendRunning(backendID string) bool {
	if s == nil || backendID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rt := range s.running {
		if slices.Contains(rt.backends, backendID) {
			return true
		}
	}
	return false
}

func (s *taskScheduler) queuedIDsLocked() []string {
	if len(s.queued) == 0 {
		return nil
	}
	out := make([]string, len(s.queued))
	for i, q := range s.queued {
		out[i] = q.id
	}
	return out
}

func (s *taskScheduler) run(ctx context.Context) {
	for {
		s.pump(ctx)
		select {
		case <-ctx.Done():
			return
		case <-s.notifyCh:
		}
	}
}

func (s *taskScheduler) pump(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	settings, err := loadTaskSettings(ctx, s.ctrl.store.reader())
	if err != nil {
		settings = DefaultTaskSettings()
	}
	maxConcurrent := settings.MaxConcurrentTasks
	if maxConcurrent < 1 {
		maxConcurrent = DefaultMaxConcurrentTasks
	}
	serializeBW := settings.SerializeBandwidth()

	var (
		toStart      []queuedTask
		remainingIDs []string
	)
	s.mu.Lock()
	if len(s.queued) > 0 && len(s.running) < maxConcurrent {
		kept := s.queued[:0]
		for _, cand := range s.queued {
			if len(s.running) >= maxConcurrent {
				kept = append(kept, cand)
				continue
			}
			if serializeBW && len(cand.bandwidthBackends) > 0 {
				blocked := false
				for _, bid := range cand.bandwidthBackends {
					if len(s.bandwidthBusy[bid]) > 0 {
						blocked = true
						break
					}
				}
				if blocked {
					kept = append(kept, cand)
					continue
				}
			}
			delete(s.queuedSet, cand.id)
			s.running[cand.id] = runningTask{
				id:                cand.id,
				backends:          cand.backends,
				bandwidthBackends: cand.bandwidthBackends,
			}
			for _, bid := range cand.bandwidthBackends {
				set := s.bandwidthBusy[bid]
				if set == nil {
					set = map[string]struct{}{}
					s.bandwidthBusy[bid] = set
				}
				set[cand.id] = struct{}{}
			}
			toStart = append(toStart, cand)
		}
		s.queued = kept
		if len(toStart) > 0 {
			remainingIDs = s.queuedIDsLocked()
		}
	}
	s.mu.Unlock()

	if len(toStart) == 0 {
		return
	}
	for _, item := range toStart {
		item := item
		s.ctrl.wg.Add(1)
		go func() {
			defer s.ctrl.wg.Done()
			defer func() {
				s.finish(item.id)
				s.ctrl.publishTaskStatus(context.WithoutCancel(ctx), item.id)
			}()
			s.ctrl.publishTaskStatus(ctx, item.id)
			_ = s.ctrl.DispatchTask(ctx, item.id)
		}()
	}
	for _, qid := range remainingIDs {
		s.ctrl.publishTaskStatus(ctx, qid)
	}
}

func (c *Controller) enqueueTask(rec *taskRecord) {
	if rec == nil || rec.Task.State.Terminal() {
		return
	}
	items := rec.Task.Selection.Selected
	if len(items) == 0 {
		items = rec.Task.Items
	}
	bwBackends := c.bandwidthBackendsForTask(rec.Task.ID, rec.Task.Backends, items)
	added, queuedIDs := c.scheduler.enqueue(queuedTask{
		id:                rec.Task.ID,
		backends:          rec.Task.Backends,
		bandwidthBackends: bwBackends,
	})
	if added {
		for _, qid := range queuedIDs {
			c.publishTaskStatus(context.Background(), qid)
		}
	}
}

func (c *Controller) bandwidthBackendsForTask(taskID string, backends, items []string) []string {
	hasDown := slices.Contains(items, engine.ItemDownload)
	hasUp := slices.Contains(items, engine.ItemUpload)
	if !hasDown && !hasUp {
		return nil
	}
	var capsJSON string
	if err := c.store.reader().QueryRow("SELECT caps FROM task_budget WHERE task_id=?", taskID).Scan(&capsJSON); err != nil || capsJSON == "" {
		return slices.Clone(backends)
	}
	var caps map[string]backendBudget
	if err := json.Unmarshal([]byte(capsJSON), &caps); err != nil || len(caps) == 0 {
		return slices.Clone(backends)
	}
	var out []string
	for _, bid := range backends {
		cap, ok := caps[bid]
		if !ok {
			out = append(out, bid)
			continue
		}
		execDown := hasDown && cap.DownloadBytes > 0 && !slices.Contains(cap.UnsupportedItems, engine.ItemDownload)
		execUp := hasUp && cap.UploadBytes > 0 && !slices.Contains(cap.UnsupportedItems, engine.ItemUpload)
		if execDown || execUp {
			out = append(out, bid)
		}
	}
	return out
}

func (c *Controller) enqueue(taskID string) {
	if taskID == "" {
		return
	}
	if c.scheduler.isTracked(taskID) {
		return
	}
	rec, err := c.store.loadTask(taskID)
	if err != nil || rec.Task.State.Terminal() {
		return
	}
	c.enqueueTask(rec)
}

// recoverNonBlocking enqueues any durable non-terminal task that is not
// currently tracked by the scheduler or actively dispatching, without blocking
// the maintenance loop on task execution.
func (c *Controller) recoverNonBlocking(ctx context.Context) error {
	ids, err := c.store.listNonTerminalTasks()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if c.scheduler.isTracked(id) {
			continue
		}
		if _, active := c.activeDispatch.Load(id); active {
			continue
		}
		rec, loadErr := c.store.loadTask(id)
		if loadErr != nil || rec.Task.State.Terminal() {
			continue
		}
		c.enqueueTask(rec)
	}
	return nil
}

// checkSubmitRateLimit enforces configurable per-user and per-group per-minute
// submission limits before quota reservation or task creation.
func (c *Controller) checkSubmitRateLimit(ctx context.Context, actor, groupID string) error {
	if c.submitLimiter == nil {
		return nil
	}
	settings, err := loadTaskSettings(ctx, c.store.reader())
	if err != nil {
		return err
	}
	specs := make([]rateLimitSpec, 0, 2)
	scopes := make([]string, 0, 2)
	if settings.SubmitRateLimitPerMinute > 0 && actor != "" {
		specs = append(specs, rateLimitSpec{
			key:   "user:" + actor,
			limit: settings.SubmitRateLimitPerMinute,
		})
		scopes = append(scopes, "user")
	}
	if groupID != "" && settings.GroupSubmitRateLimitPerMinute > 0 {
		specs = append(specs, rateLimitSpec{
			key:   "group:" + groupID,
			limit: settings.GroupSubmitRateLimitPerMinute,
		})
		scopes = append(scopes, "group")
	}
	if len(specs) == 0 {
		return nil
	}
	idx, retryAfter := c.submitLimiter.allowAll(specs, c.now())
	if idx < 0 {
		return nil
	}
	sec := int(math.Ceil(retryAfter.Seconds()))
	if sec < 1 {
		sec = 1
	}
	scope := scopes[idx]
	limit := specs[idx].limit
	msg := fmt.Sprintf("submission rate limit exceeded (%d/min); retry in %ds", limit, sec)
	if scope == "group" {
		msg = fmt.Sprintf("group submission rate limit exceeded (%d/min); retry in %ds", limit, sec)
	}
	return &RequestError{
		Code:    CodeRateLimited,
		Message: msg,
		Details: RateLimitExceeded{
			Scope:             scope,
			Limit:             limit,
			WindowSeconds:     60,
			RetryAfterSeconds: sec,
		},
	}
}
