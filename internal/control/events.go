package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

const (
	EventTypeStatus       = "status"
	EventTypeMeasurements = "measurements"
	EventTypeDone         = "done"

	taskEventBufferSize = 32
)

// ssePingInterval controls the periodic SSE keepalive comment interval.
// Tests may override it to verify heartbeat delivery quickly.
var ssePingInterval = 15 * time.Second

// TaskEvent is one structured incremental event emitted by taskEventHub.
type TaskEvent struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

// TaskMeasurementsEvent carries sanitized incremental measurements for one task.
type TaskMeasurementsEvent struct {
	TaskID       string              `json:"task_id"`
	BackendID    string              `json:"backend_id,omitempty"`
	Measurements []model.Measurement `json:"measurements"`
}

type taskSub struct {
	ch           chan TaskEvent
	wake         chan struct{}
	needSnapshot atomic.Bool
}

type taskEventHub struct {
	mu   sync.Mutex
	subs map[string]map[*taskSub]struct{}
}

func newTaskEventHub() *taskEventHub {
	return &taskEventHub{
		subs: map[string]map[*taskSub]struct{}{},
	}
}

func (h *taskEventHub) subscribe(taskID string) (*taskSub, func()) {
	sub := &taskSub{
		ch:   make(chan TaskEvent, taskEventBufferSize),
		wake: make(chan struct{}, 1),
	}
	h.mu.Lock()
	set := h.subs[taskID]
	if set == nil {
		set = map[*taskSub]struct{}{}
		h.subs[taskID] = set
	}
	set[sub] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			h.mu.Lock()
			if set := h.subs[taskID]; set != nil {
				delete(set, sub)
				if len(set) == 0 {
					delete(h.subs, taskID)
				}
			}
			h.mu.Unlock()
		})
	}
	return sub, unsub
}

func (h *taskEventHub) publish(taskID string, ev TaskEvent) {
	if h == nil || taskID == "" {
		return
	}
	h.mu.Lock()
	set := h.subs[taskID]
	if len(set) == 0 {
		h.mu.Unlock()
		return
	}
	targets := make([]*taskSub, 0, len(set))
	for sub := range set {
		targets = append(targets, sub)
	}
	h.mu.Unlock()

	for _, sub := range targets {
		select {
		case sub.ch <- ev:
		default:
			sub.needSnapshot.Store(true)
			select {
			case sub.wake <- struct{}{}:
			default:
			}
		}
	}
}

func (h *taskEventHub) hasSubscribers(taskID string) bool {
	if h == nil || taskID == "" {
		return false
	}
	h.mu.Lock()
	n := len(h.subs[taskID])
	h.mu.Unlock()
	return n > 0
}

func (h *taskEventHub) subscriberCount(taskID string) int {
	if h == nil || taskID == "" {
		return 0
	}
	h.mu.Lock()
	n := len(h.subs[taskID])
	h.mu.Unlock()
	return n
}

// SubscribeTaskEvents returns a bounded read-only channel of incremental task
// events and an unsubscribe function that must be called when the consumer exits.
func (c *Controller) SubscribeTaskEvents(taskID string) (<-chan TaskEvent, func()) {
	sub, unsub := c.events.subscribe(taskID)
	return sub.ch, unsub
}

// publishTaskStatus notifies active subscribers of updated task status or
// terminal completion. Callers must not hold taskLock or schedMu.
func (c *Controller) publishTaskStatus(ctx context.Context, taskID string) {
	if c == nil || c.events == nil || !c.events.hasSubscribers(taskID) {
		return
	}
	evType := EventTypeStatus
	if entry, ok := c.getEphemeral(taskID); ok {
		if entry.Status.State.Terminal() {
			c.events.publish(taskID, TaskEvent{Type: EventTypeStatus, Data: entry.Status})
			c.events.publish(taskID, TaskEvent{Type: EventTypeDone, Data: entry.Status})
			return
		}
	} else if rec, err := c.store.loadTask(taskID); err == nil && rec.Task.State.Terminal() {
		c.events.publish(taskID, TaskEvent{Type: EventTypeStatus, Data: statusOf(rec)})
		c.events.publish(taskID, TaskEvent{Type: EventTypeDone, Data: statusOf(rec)})
		return
	}
	c.events.publish(taskID, TaskEvent{Type: evType})
}

// publishTaskDone notifies active subscribers that a task reached a terminal state.
func (c *Controller) publishTaskDone(taskID string) {
	if c == nil || c.events == nil || !c.events.hasSubscribers(taskID) {
		return
	}
	c.events.publish(taskID, TaskEvent{Type: EventTypeDone})
}

// publishTaskMeasurements emits sanitized incremental measurements for taskID
// when there are active SSE subscribers. Callers must not hold taskLock.
func (c *Controller) publishTaskMeasurements(taskID, backendID string, raw []model.Measurement) {
	if c == nil || c.events == nil || len(raw) == 0 || !c.events.hasSubscribers(taskID) {
		return
	}
	sanitized := c.sanitizeEventMeasurements(raw)
	c.events.publish(taskID, TaskEvent{
		Type: EventTypeMeasurements,
		Data: TaskMeasurementsEvent{
			TaskID:       taskID,
			BackendID:    backendID,
			Measurements: sanitized,
		},
	})
}

func (c *Controller) sanitizeEventMeasurements(raw []model.Measurement) []model.Measurement {
	out := make([]model.Measurement, len(raw))
	copy(out, raw)
	for i := range out {
		m := &out[i]
		if m.Diagnostic != nil {
			m.Diagnostic = m.Diagnostic.Public()
		}
		m.Network = nil
		m.Entries = nil
		m.NetworkNote, m.NetworkNoteEN = "", ""
		m.UnlockRelation, m.ExitRegion = "", ""
		safeNetworkText := ""
		if m.ItemID == engine.ItemNodeEntry && m.HasText {
			var display []string
			var found []netinfo.Network
			for _, s := range strings.Fields(m.Text) {
				if ip, err := netip.ParseAddr(s); err == nil {
					n := c.geo.Describe(ip, "")
					found = append(found, n)
					display = append(display, n.String())
				}
			}
			if len(found) > 0 {
				m.Entries = found
				safeNetworkText = strings.Join(display, " / ")
				if note := c.geoNote(found[0]); !note.empty() {
					m.NetworkNote, m.NetworkNoteEN = note.zh, note.en
				}
			} else if m.Status == model.StatusSuccess {
				m.NetworkNote, m.NetworkNoteEN = noteEntryNoAddress.zh, noteEntryNoAddress.en
			}
		}
		for _, prefix := range []string{"ExitIP: ", "EntryIP: "} {
			if strings.HasPrefix(m.Text, prefix) {
				rawVal, loc, _ := strings.Cut(strings.TrimPrefix(m.Text, prefix), " Location: ")
				if addr, err := netip.ParseAddr(rawVal); err == nil {
					info := c.geo.Describe(addr, netinfo.Mask(loc))
					if echo := echoAttribution(m.Message); !echo.Empty() {
						applyEchoAttribution(&info, echo)
						m.Message = ""
					}
					m.Network = &info
					note := c.geoNote(info)
					m.NetworkNote, m.NetworkNoteEN = note.zh, note.en
					safeNetworkText = info.String()
				}
			}
		}
		if m.ItemID == engine.ItemDNSRegion && m.Status == model.StatusUnknown {
			c.attributeDNSResolver(m)
		}
		if safeNetworkText != "" {
			m.Text = safeNetworkText
		} else {
			m.Text = netinfo.Mask(m.Text)
		}
		m.Message = netinfo.Mask(m.Message)
		model.ReviewServiceEvidence(m)
		m.DescribeServiceRegion()
		if m.ItemID == "network.dns" && m.HasText {
			if netinfo.Flag(m.Text) != "" {
				m.Text = netinfo.Region(m.Text)
			} else if strings.HasPrefix(m.Text, "🇺🇰") {
				m.Text = "🇬🇧" + strings.TrimPrefix(m.Text, "🇺🇰")
			}
		}
		m.Reason, m.ReasonEN = "", ""
		if m.Status != model.StatusSuccess || m.Message != "" {
			if zh, en, ok := model.FriendlyReason(m.Message); ok {
				m.Reason, m.ReasonEN = zh, en
			}
		}
	}
	return out
}

// ServeTaskEvents streams SSE incremental events for an already-authorized
// viewer (regular user, Telegram invite viewer, etc.). fetchStatus is called
// for the initial snapshot and whenever status updates are delivered, ensuring
// viewer-scoped fields and authorization stay accurate throughout the stream.
func (c *Controller) ServeTaskEvents(w http.ResponseWriter, r *http.Request, taskID string, fetchStatus func(context.Context) (TaskStatusView, error)) {
	c.serveTaskEvents(w, r, taskID, fetchStatus, false)
}

func (c *Controller) serveTaskEvents(w http.ResponseWriter, r *http.Request, taskID string, fetchStatus func(context.Context) (TaskStatusView, error), maskShare bool) {
	ctx := r.Context()
	sub, unsub := c.events.subscribe(taskID)
	defer unsub()

	initial, err := fetchStatus(ctx)
	if err != nil {
		writeError(w, err)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	rc := http.NewResponseController(w)
	writeEvent := func(eventType string, payload any) bool {
		raw, mErr := json.Marshal(payload)
		if mErr != nil {
			return false
		}
		if _, wErr := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", eventType, raw); wErr != nil {
			return false
		}
		_ = rc.Flush()
		return true
	}

	if !writeEvent(EventTypeStatus, initial) {
		return
	}
	if initial.State.Terminal() {
		_ = writeEvent(EventTypeDone, initial)
		return
	}

	interval := ssePingInterval
	if interval <= 0 {
		interval = 15 * time.Second
	}
	ping := time.NewTicker(interval)
	defer ping.Stop()

	sendSnapshot := func() (terminal bool, ok bool) {
		st, sErr := fetchStatus(ctx)
		if sErr != nil {
			return false, false
		}
		if !writeEvent(EventTypeStatus, st) {
			return false, false
		}
		if st.State.Terminal() {
			_ = writeEvent(EventTypeDone, st)
			return true, true
		}
		return false, true
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-c.stopCh:
			return
		case <-ping.C:
			if _, sErr := fetchStatus(ctx); sErr != nil {
				return
			}
			if _, wErr := fmt.Fprint(w, ": ping\n\n"); wErr != nil {
				return
			}
			_ = rc.Flush()
		case <-sub.wake:
			if sub.needSnapshot.Swap(false) {
				terminal, ok := sendSnapshot()
				if !ok || terminal {
					return
				}
			}
		case ev := <-sub.ch:
			if sub.needSnapshot.Swap(false) {
				terminal, ok := sendSnapshot()
				if !ok || terminal {
					return
				}
			}
			switch ev.Type {
			case EventTypeStatus:
				terminal, ok := sendSnapshot()
				if !ok || terminal {
					return
				}
			case EventTypeDone:
				st, sErr := fetchStatus(ctx)
				if sErr != nil {
					return
				}
				_ = writeEvent(EventTypeDone, st)
				return
			case EventTypeMeasurements:
				payload, ok := ev.Data.(TaskMeasurementsEvent)
				if !ok {
					continue
				}
				if _, sErr := fetchStatus(ctx); sErr != nil {
					return
				}
				if maskShare {
					payload.Measurements = maskMeasurementsStrict(payload.Measurements)
				}
				if !writeEvent(EventTypeMeasurements, payload) {
					return
				}
			}
		}
	}
}
