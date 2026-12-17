package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestConfirmationFreezesImportAndDeduplicates(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	ctx := context.Background()
	var reads atomic.Int32
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reads.Add(1); w.Write([]byte(nativeYAMLInput)) }))
	defer sub.Close()
	p, e := env.ctrl.Preview(ctx, "alice", PreviewRequest{Input: InputRequest{Kind: model.InputSubscriptionURL, Value: sub.URL}, Backends: []string{"b1"}, Items: []string{engine.ItemTCPPing}})
	if e != nil || p.Valid != 4 {
		t.Fatalf("preview %+v %v", p, e)
	}
	req := SubmitRequest{DraftID: p.DraftID, Revision: p.Revision}
	var wg sync.WaitGroup
	ids := make(chan string, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, e := env.ctrl.Submit(ctx, "alice", req)
			if e != nil {
				t.Errorf("confirm: %v", e)
				return
			}
			ids <- s.TaskID
		}()
	}
	wg.Wait()
	close(ids)
	var id string
	for got := range ids {
		if id != "" && got != id {
			t.Fatal("duplicate execution")
		}
		id = got
	}
	if reads.Load() != 1 {
		t.Fatalf("subscription downloaded %d times", reads.Load())
	}
	u, e := env.ctrl.Usage(ctx, "alice", "")
	if e != nil || u.Reserved.Tasks != 1 || u.Used.Tasks != 0 {
		t.Fatalf("before cancel %+v %v", u, e)
	}
	s, e := env.ctrl.Cancel(ctx, "alice", id)
	if e != nil || s.State != model.TaskCanceled {
		t.Fatalf("cancel %v %v", s, e)
	}
	if e = env.ctrl.DispatchTask(ctx, id); e != nil || env.executor("b1").calls() != 0 {
		t.Fatalf("canceled task dispatched: %v", e)
	}
	u, _ = env.ctrl.Usage(ctx, "alice", "")
	if u.Reserved.Tasks != 0 || u.Used.Tasks != 0 {
		t.Fatalf("after cancel %+v", u)
	}
}

type meteredStub struct {
	fakeExecutor
	mu          sync.Mutex
	req         worker.ExecRequest
	starts      int
	interrupted bool
	initialLost bool
	terminal    bool
	cancels     int
	accepted    chan struct{}
}

func (s *meteredStub) Capabilities(context.Context) (worker.Capabilities, error) {
	return worker.Capabilities{Durable: true, Metered: true, Cancellation: true}, nil
}
func (s *meteredStub) result() worker.ExecStatus {
	r := defaultSuccessResult(s.req)
	r.Sequence = 2
	r.Usage = model.PayloadBytes{DownloadBytes: 7}
	state := worker.ExecCompleted
	if s.interrupted {
		state = worker.ExecInterrupted
		r.Sequence = 1
		r.Usage.DownloadBytes = 3
	}
	if s.req.Selection.IsSelected(engine.ItemUpload) && !s.req.Selection.IsSelected(engine.ItemDownload) {
		r.Usage.UploadBytes, r.Usage.DownloadBytes = r.Usage.DownloadBytes, 0
	}
	if s.accepted != nil && !s.interrupted {
		state = worker.ExecRunning
	}
	if s.terminal {
		state = worker.ExecCanceled
	}
	return worker.ExecStatus{State: state, Result: &r}
}
func (s *meteredStub) Start(_ context.Context, r worker.ExecRequest) (worker.ExecStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.req = r
	s.starts++
	if s.accepted != nil && s.starts == 1 {
		close(s.accepted)
	}
	if s.initialLost {
		return worker.ExecStatus{}, errors.New("lost response")
	}
	return s.result(), nil
}
func (s *meteredStub) Status(context.Context, string, string, int) (worker.ExecStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.result(), nil
}
func (s *meteredStub) Cancel(context.Context, string, string, int) (worker.ExecStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.interrupted = false
	s.terminal = true
	s.cancels++
	return s.result(), nil
}

func TestGroupQuotaRecoveryAndMemberBoundaries(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	m := &meteredStub{initialLost: true, interrupted: true}
	env.executors["b1"] = m
	ctx := context.Background()
	group := "-100012"
	c := env.ctrl
	limits := GroupLimits{Tasks: 1, DownloadBytes: 8, UploadBytes: 0}
	if _, e := c.AllocateGroup(ctx, "root", GroupAllocation{ID: group, Name: "Research", Enabled: true, Backends: []string{"b1"}, Limits: limits}); e != nil {
		t.Fatal(e)
	}
	var revoked atomic.Bool
	verifier := func(ctx context.Context, g, tg string) (GroupMembership, error) {
		return GroupMembership{Member: !revoked.Load(), Admin: tg == "103"}, nil
	}
	c.SetGroupMemberVerifier(verifier)
	cap := model.PayloadBytes{DownloadBytes: 2}
	preview := func(actor string) Preview {
		p, e := c.Preview(ctx, actor, PreviewRequest{GroupID: group, Input: yamlInput(), Backends: []string{"b1"}, Items: []string{engine.ItemDownload}, PerNodeLimit: &cap})
		if e != nil || p.Estimate.DownloadBytes != 8 {
			t.Fatalf("preview %v %v", p, e)
		}
		return p
	}
	a, b := preview("101"), preview("102")
	var wg sync.WaitGroup
	type admission struct {
		actor  string
		status model.TaskStatus
		err    error
	}
	out := make(chan admission, 2)
	for actor, p := range map[string]Preview{"101": a, "102": b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, e := c.Submit(ctx, actor, SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
			out <- admission{actor, s, e}
		}()
	}
	wg.Wait()
	close(out)
	var winner admission
	denials := 0
	for x := range out {
		if IsCode(x.err, CodeQuotaExceeded) {
			denials++
		} else if x.err != nil {
			t.Fatal(x.err)
		} else {
			winner = x
		}
	}
	if denials != 1 {
		t.Fatalf("quota race: %d denials", denials)
	}
	id := winner.status.TaskID
	if e := c.DispatchTask(ctx, id); e != nil {
		t.Fatal(e)
	}
	u, e := c.Usage(ctx, "103", group)
	if e != nil || u.PendingReconciliation != 1 || u.Reserved.DownloadBytes != 8 || u.Used.Tasks != 1 {
		t.Fatalf("unknown %+v %v", u, e)
	}
	c = env.reopen(false)
	c.SetGroupMemberVerifier(verifier)
	if e = c.Recover(ctx); e != nil {
		t.Fatal(e)
	}
	u, _ = c.Usage(ctx, "103", group)
	if u.Used.DownloadBytes != 3 || u.Reserved.DownloadBytes != 5 || m.starts != 1 {
		t.Fatalf("interrupted %+v starts=%d", u, m.starts)
	}
	if e = c.Recover(ctx); e != nil {
		t.Fatal(e)
	}
	u, _ = c.Usage(ctx, "103", group)
	if u.Used.DownloadBytes != 3 {
		t.Fatal("duplicate cumulative receipt")
	}
	m.mu.Lock()
	m.interrupted = false
	m.mu.Unlock()
	if e = c.Recover(ctx); e != nil {
		t.Fatal(e)
	}
	u, _ = c.Usage(ctx, "103", group)
	if u.Used.DownloadBytes != 7 || u.Reserved.DownloadBytes != 0 || u.Members[winner.actor].DownloadBytes != 7 || u.PendingReconciliation != 0 || m.starts != 1 {
		t.Fatalf("settled %+v starts=%d", u, m.starts)
	}
	p, _ := c.Usage(ctx, "alice", "")
	if p.Used.Tasks != 0 {
		t.Fatal("cross charged")
	}
	rule, e := c.SaveRule(ctx, "103", RuleInput{GroupID: group, Name: "metered", Backends: []string{"b1"}, Items: []string{engine.ItemDownload}, PerNodeLimit: &cap})
	if e != nil {
		t.Fatal(e)
	}
	rp, e := c.RulePreview(ctx, winner.actor, rule.ID, yamlInput())
	if e != nil || rp.PerNodeLimit == nil || rp.PerNodeLimit.DownloadBytes != 2 {
		t.Fatalf("rule limit %+v %v", rp, e)
	}
	newCap := model.PayloadBytes{DownloadBytes: 1}
	edited, e := c.SaveRule(ctx, "103", RuleInput{ID: rule.ID, GroupID: group, Name: "revised", Items: []string{engine.ItemDownload}, Backends: []string{"b1"}, PerNodeLimit: &newCap})
	if e != nil || edited.ID != rule.ID || edited.PerNodeLimit.DownloadBytes != 1 {
		t.Fatalf("edit %+v %v", edited, e)
	}
	rp, e = c.RetestPreview(ctx, winner.actor, id)
	if e != nil || rp.PerNodeLimit == nil || rp.Estimate.DownloadBytes != 8 {
		t.Fatalf("retest limit %+v %v", rp, e)
	}
	if _, e = c.RetestPreview(ctx, "103", id); !IsCode(e, CodeForbidden) {
		t.Fatalf("unowned input reused %v", e)
	}
	revoked.Store(true)
	if _, e = c.Result(ctx, winner.actor, id); !IsCode(e, CodeForbidden) {
		t.Fatalf("revoked result %v", e)
	}
	if _, e = c.Summary(ctx, winner.actor, id); !IsCode(e, CodeForbidden) {
		t.Fatalf("revoked summary %v", e)
	}
}
func TestStaleDraftAndLimits(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice", "bob")
	env.registerBackend("b1", model.BackendOnline)
	c, ctx := env.ctrl, context.Background()
	r := PreviewRequest{Input: yamlInput(), Backends: []string{"b1"}, Items: []string{engine.ItemTCPPing}}
	p, e := c.Preview(ctx, "alice", r)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = c.Draft(ctx, "bob", p.DraftID); !IsCode(e, CodeNotFound) {
		t.Fatal("draft visible to other actor")
	}
	r.Input = InputRequest{}
	r.Filter = model.Filter{Include: []string{"JP"}}
	r.DraftID = p.DraftID
	r.Revision = p.Revision
	p2, e := c.Preview(ctx, "alice", r)
	if e != nil || p2.Filtered != 1 {
		t.Fatalf("edit %+v %v", p2, e)
	}
	if _, e = c.Submit(ctx, "alice", SubmitRequest{DraftID: p.DraftID, Revision: p.Revision}); !IsCode(e, CodeConflict) {
		t.Fatal("stale accepted")
	}
	if e = c.SetPersonalLimits(ctx, "root", "alice", GroupLimits{}); e != nil {
		t.Fatal(e)
	}
	if _, e = c.Submit(ctx, "alice", SubmitRequest{DraftID: p2.DraftID, Revision: p2.Revision}); !IsCode(e, CodeConflict) {
		t.Fatal("zero quota accepted")
	}
	p, e = c.Preview(ctx, "alice", PreviewRequest{Input: yamlInput(), Backends: []string{"b1"}, Items: []string{engine.ItemDownload}})
	if e != nil || len(p.Restrictions) == 0 {
		t.Fatalf("legacy strict backend restriction %+v %v", p, e)
	}
}

func TestCancelRunningPreservesMeasurementsAndUsage(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	m := &meteredStub{accepted: make(chan struct{})}
	env.executors["b1"] = m
	c, ctx := env.ctrl, context.Background()
	cap := model.PayloadBytes{DownloadBytes: 2}
	s, err := c.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: []string{engine.ItemDownload}, Backends: []string{"b1"}, PerNodeLimit: &cap})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- c.DispatchTask(ctx, s.TaskID) }()
	select {
	case <-m.accepted:
	case <-time.After(3 * time.Second):
		t.Fatal("worker never accepted task")
	}
	stopped, err := c.Cancel(ctx, "alice", s.TaskID)
	if err != nil || stopped.State != model.TaskCanceled {
		t.Fatalf("cancel %+v %v", stopped, err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	u, err := c.Usage(ctx, "alice", "")
	if err != nil || u.Used.Tasks != 1 || u.Used.DownloadBytes != 7 || u.Reserved.DownloadBytes != 0 || u.PendingReconciliation != 0 {
		t.Fatalf("usage %+v %v", u, err)
	}
	r, err := c.Result(ctx, "alice", s.TaskID)
	if err != nil || len(r.Measurements) == 0 || m.cancels < 1 || m.starts != 1 {
		t.Fatalf("measurements %d cancels %d starts %d: %v", len(r.Measurements), m.cancels, m.starts, err)
	}
}

func TestTemporaryVerificationKeepsQueuedGroupTask(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b1", model.BackendOnline)
	ctx, c := context.Background(), env.ctrl
	group := "-104276"
	_, err := c.AllocateGroup(ctx, "root", GroupAllocation{ID: group, Name: "Team", Enabled: true, Backends: []string{"b1"}, Limits: GroupLimits{Tasks: 1}})
	if err != nil {
		t.Fatal(err)
	}
	verifier := func(context.Context, string, string) (GroupMembership, error) {
		return GroupMembership{Member: true}, nil
	}
	c.SetGroupMemberVerifier(verifier)
	st, err := c.Submit(ctx, "111", SubmitRequest{GroupID: group, Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"}})
	if err != nil {
		t.Fatal(err)
	}
	c.SetGroupMemberVerifier(nil)
	if err = c.DispatchTask(ctx, st.TaskID); !errors.Is(err, ErrMembershipUnavailable) {
		t.Fatalf("verification: %v", err)
	}
	c.SetGroupMemberVerifier(verifier)
	u, err := c.Usage(ctx, "111", group)
	if err != nil || u.Reserved.Tasks != 1 || u.Used.Tasks != 0 {
		t.Fatalf("usage %+v %v", u, err)
	}
	if err = c.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	st, err = c.Status(ctx, "111", st.TaskID)
	if err != nil || st.State != model.TaskCompleted || env.executor("b1").calls() != 1 {
		t.Fatalf("recovery %+v %v", st, err)
	}
}

type dispatchJournalStub struct {
	meteredStub
	journal         string
	beforeAdmission bool
	afterAdmission  bool
	callsIn         []worker.ExecRequest
}

func (s *dispatchJournalStub) Capabilities(context.Context) (worker.Capabilities, error) {
	return worker.Capabilities{Metered: true, Durable: true, Cancellation: true, JournalID: s.journal}, nil
}
func (s *dispatchJournalStub) BindJournal(id string) (worker.ManagedExecutor, error) {
	if id != s.journal {
		return nil, errors.New("changed journal")
	}
	return s, nil
}
func (s *dispatchJournalStub) Start(ctx context.Context, r worker.ExecRequest) (worker.ExecStatus, error) {
	s.callsIn = append(s.callsIn, r)
	if s.beforeAdmission {
		s.beforeAdmission = false
		return worker.ExecStatus{}, errors.New("request never arrived")
	}
	state, e := s.meteredStub.Start(ctx, r)
	if s.afterAdmission {
		s.afterAdmission = false
		return worker.ExecStatus{}, errors.New("reply never arrived")
	}
	return state, e
}
func (s *dispatchJournalStub) Status(ctx context.Context, t, b string, a int) (worker.ExecStatus, error) {
	if s.starts == 0 {
		return worker.ExecStatus{State: worker.ExecUnknown}, nil
	}
	return s.meteredStub.Status(ctx, t, b, a)
}

func TestJournalBoundClaimRecovery(t *testing.T) {
	for _, when := range []string{"before admission", "after admission"} {
		t.Run(when, func(t *testing.T) {
			env := newTestEnv(t, false)
			env.setupUsers("alice")
			env.registerBackend("b1", model.BackendOnline)
			original := &dispatchJournalStub{journal: "original", beforeAdmission: when == "before admission", afterAdmission: when == "after admission"}
			env.executors["b1"] = original
			ctx, c := context.Background(), env.ctrl
			cap := model.PayloadBytes{DownloadBytes: 2}
			s, e := c.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: []string{engine.ItemDownload}, Backends: []string{"b1"}, PerNodeLimit: &cap})
			if e != nil {
				t.Fatal(e)
			}
			if e = c.DispatchTask(ctx, s.TaskID); e != nil {
				t.Fatal(e)
			}
			c = env.reopen(false)
			replacement := &dispatchJournalStub{journal: "replacement"}
			env.executors["b1"] = replacement
			if _, e = c.RegisterBackend(ctx, "root", BackendInput{ID: "b1", Kind: model.BackendRemote, Address: "http://127.0.0.1:19", State: model.BackendOnline}); e != nil {
				t.Fatal(e)
			}
			if e = c.Recover(ctx); e != nil {
				t.Fatal(e)
			}
			usage, e := c.Usage(ctx, "alice", "")
			if e != nil || usage.Reserved.DownloadBytes != 8 || usage.PendingReconciliation != 1 || len(replacement.callsIn) != 0 {
				t.Fatalf("replacement used %+v: %v", usage, e)
			}
			env.executors["b1"] = original
			env.registerBackend("b1", model.BackendOnline)
			if e = c.Recover(ctx); e != nil {
				t.Fatal(e)
			}
			if e = c.Recover(ctx); e != nil {
				t.Fatal(e)
			}
			if original.starts != 1 {
				t.Fatalf("%d admissions", original.starts)
			}
			expected := 1
			if when == "before admission" {
				expected = 2
			}
			if len(original.callsIn) != expected {
				t.Fatalf("start calls=%d", len(original.callsIn))
			}
			first, _ := json.Marshal(original.callsIn[0])
			last, _ := json.Marshal(original.callsIn[expected-1])
			if string(first) != string(last) || original.callsIn[0].Attempt != 1 {
				t.Fatal("recovery changed key or request")
			}
			usage, e = c.Usage(ctx, "alice", "")
			if e != nil || usage.Reserved.DownloadBytes != 0 || usage.PendingReconciliation != 0 || usage.Used.DownloadBytes != 7 || usage.Used.Tasks != 1 {
				t.Fatalf("final %+v: %v", usage, e)
			}
		})
	}
}

func TestBackendCapabilityMatrixAndContinuation(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice", "bob")
	c := env.ctrl
	env.registerBackend("yes", model.BackendOnline)
	if _, err := c.RegisterBackend(ctx, "root", BackendInput{ID: "no", Kind: model.BackendLocal, State: model.BackendOnline}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RegisterBackend(ctx, "root", BackendInput{ID: "remote", Kind: model.BackendRemote, State: model.BackendOnline, Address: "http://127.0.0.1:19"}); err != nil {
		t.Fatal(err)
	}
	setMaxBackends(t, c, 3)
	p, err := c.Preview(ctx, "alice", PreviewRequest{ContinuationID: "launch", Input: yamlInput(), Backends: []string{"yes", "no", "remote"}, Items: []string{engine.ItemTCPPing}})
	if err != nil {
		t.Fatal(err)
	}
	if p.BackendItems["yes"][engine.ItemTCPPing] != "available" || p.BackendItems["no"][engine.ItemTCPPing] != "unavailable" || p.BackendItems["remote"][engine.ItemTCPPing] != "unknown" {
		t.Fatalf("matrix %+v", p.BackendItems)
	}
	if _, err = c.ContinuationDraft(ctx, "bob", "launch"); !IsCode(err, CodeNotFound) {
		t.Fatalf("another actor read draft %v", err)
	}
	env.registerBackend("no", model.BackendOnline)
	if _, err = c.Submit(ctx, "alice", SubmitRequest{DraftID: p.DraftID, Revision: p.Revision}); !IsCode(err, CodeConflict) {
		t.Fatalf("changed capability admitted %v", err)
	}
	updated, err := c.ContinuationDraft(ctx, "alice", "launch")
	if err != nil || updated.DraftID != p.DraftID || updated.Revision != p.Revision+1 || updated.BackendItems["no"][engine.ItemTCPPing] != "available" {
		t.Fatalf("latest %+v %v", updated, err)
	}
	c.SetContinuationBinder(func(context.Context, *sql.Tx, string, string, string, string) error { return nil })
	if _, err = c.Submit(ctx, "alice", SubmitRequest{DraftID: updated.DraftID, Revision: updated.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err = c.ContinuationDraft(ctx, "alice", "launch"); !IsCode(err, CodeNotFound) {
		t.Fatalf("confirmed draft resumed %v", err)
	}
}

func TestMixedBackendMeasurementFailuresArePartial(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("ok", model.BackendOnline)
	env.registerBackend("bad", model.BackendOnline)
	setMaxBackends(t, env.ctrl, 2)
	env.executor("bad").runFn = func(r worker.ExecRequest) (worker.ExecResult, error) {
		v := defaultSuccessResult(r)
		for i := range v.Measurements {
			v.Measurements[i].Status = model.StatusFailed
		}
		return v, nil
	}
	ctx, c := context.Background(), env.ctrl
	s, e := c.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Backends: []string{"ok", "bad"}, Items: []string{engine.ItemTCPPing}})
	if e != nil {
		t.Fatal(e)
	}
	if e = c.DispatchTask(ctx, s.TaskID); e != nil {
		t.Fatal(e)
	}
	s, e = c.Status(ctx, "alice", s.TaskID)
	if e != nil || s.State != model.TaskPartial || s.Progress.Done != 4 || s.Progress.Failed != 4 {
		t.Fatalf("mixed backend results %+v %v", s, e)
	}
}

func TestRestartBetweenClaimCommitAndFirstStart(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("b", model.BackendOnline)
	m := &dispatchJournalStub{journal: "same-journal"}
	env.executors["b"] = m
	c := env.ctrl
	cap := model.PayloadBytes{DownloadBytes: 2}
	task, err := c.Submit(ctx, "alice", SubmitRequest{Input: yamlInput(), Items: []string{engine.ItemDownload}, Backends: []string{"b"}, PerNodeLimit: &cap})
	if err != nil {
		t.Fatal(err)
	}
	record, err := c.store.loadTask(task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	req := worker.ExecRequest{TaskID: task.TaskID, BackendID: "b", Attempt: 1, Nodes: record.Nodes, Selection: record.Task.Selection, Params: record.Params, PerNodeLimit: &cap, Deadline: time.Now().UTC().Add(time.Minute), MaxConcurrentNodes: 3}
	claimed, err := c.claim(ctx, "alice", Group{}, req, m.journal, BackendRun{State: RunPending}, false)
	if err != nil || !claimed {
		t.Fatalf("claim %v %v", claimed, err)
	}
	c = env.reopen(false)
	if err = c.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if len(m.callsIn) != 1 || m.starts != 1 || !m.callsIn[0].Deadline.Equal(req.Deadline) || m.callsIn[0].MaxConcurrentNodes != 3 || m.callsIn[0].Attempt != 1 {
		t.Fatalf("recovery requests %+v", m.callsIn)
	}
	task, err = c.Status(ctx, "alice", task.TaskID)
	if err != nil || task.State != model.TaskCompleted {
		t.Fatalf("task %+v %v", task, err)
	}
	usage, err := c.Usage(ctx, "alice", "")
	if err != nil || usage.Reserved.DownloadBytes != 0 || usage.Used.DownloadBytes != 7 || usage.Used.Tasks != 1 || usage.PendingReconciliation != 0 {
		t.Fatalf("usage %+v %v", usage, err)
	}
}

func TestDirectionalBackendReservations(t *testing.T) {
	for _, tc := range []struct {
		item  string
		limit model.PayloadBytes
		quota GroupLimits
	}{
		{engine.ItemDownload, model.PayloadBytes{DownloadBytes: 2}, GroupLimits{Tasks: 1, DownloadBytes: 8}},
		{engine.ItemUpload, model.PayloadBytes{UploadBytes: 2}, GroupLimits{Tasks: 1, UploadBytes: 8}},
	} {
		t.Run(tc.item, func(t *testing.T) {
			env := newTestEnv(t, false)
			env.setupUsers("alice")
			c, ctx := env.ctrl, context.Background()
			capable := env.registerBackend("transfer", model.BackendOnline)
			targets := append(capable.Targets, engine.Target{Purpose: engine.PurposeUpload, URL: "http://127.0.0.1:9/upload", SizeBytes: 1024})
			if _, err := c.RegisterBackend(ctx, "root", BackendInput{ID: "transfer", Kind: model.BackendLocal, State: model.BackendOnline, Targets: targets}); err != nil {
				t.Fatal(err)
			}
			m := &meteredStub{}
			env.executors["transfer"] = m
			if _, err := c.RegisterBackend(ctx, "root", BackendInput{ID: "latency", Kind: model.BackendLocal, State: model.BackendOnline, Targets: targets[:1]}); err != nil {
				t.Fatal(err)
			}
			limited := &fakeExecutor{}
			env.executors["latency"] = limited
			setMaxBackends(t, c, 3)
			if err := c.SetPersonalLimits(ctx, "root", "alice", tc.quota); err != nil {
				t.Fatal(err)
			}
			req := PreviewRequest{Input: yamlInput(), Items: []string{tc.item, engine.ItemTCPPing}, Backends: []string{"transfer", "latency"}, PerNodeLimit: &tc.limit}
			p, err := c.Preview(ctx, "alice", req)
			if err != nil || p.Estimate != tc.quota || len(p.Restrictions) > 0 {
				t.Fatalf("estimate %+v restrictions %v err %v", p.Estimate, p.Restrictions, err)
			}
			admitted, err := c.Submit(ctx, "alice", SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
			if err != nil {
				t.Fatal(err)
			}
			u, err := c.Usage(ctx, "alice", "")
			if err != nil || u.Reserved != tc.quota {
				t.Fatalf("reserved %+v %v", u, err)
			}
			if err = c.DispatchTask(ctx, admitted.TaskID); err != nil {
				t.Fatal(err)
			}
			got, ok := limited.lastRequest()
			if !ok || len(got.Selection.Selected) != 1 || got.Selection.Selected[0] != engine.ItemTCPPing || got.PerNodeLimit == nil || *got.PerNodeLimit != (model.PayloadBytes{}) {
				t.Fatalf("latency-only backend selection %v cap %+v", got.Selection.Selected, got.PerNodeLimit)
			}
			if !m.req.Selection.IsSelected(tc.item) || m.req.PerNodeLimit == nil || *m.req.PerNodeLimit != tc.limit {
				t.Fatalf("transfer backend selection %v cap %+v", m.req.Selection.Selected, m.req.PerNodeLimit)
			}
			u, err = c.Usage(ctx, "alice", "")
			used := GroupLimits{Tasks: 1}
			if tc.item == engine.ItemDownload {
				used.DownloadBytes = 7
			} else {
				used.UploadBytes = 7
			}
			if err != nil || u.Reserved != (GroupLimits{}) || u.Used != used {
				t.Fatalf("settled usage %+v %v", u, err)
			}
			result, err := c.Result(ctx, "alice", admitted.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			unsupported := 0
			for _, measurement := range result.Measurements {
				if measurement.BackendID == "latency" && measurement.ItemID == tc.item && measurement.Status == model.StatusUnsupported {
					unsupported++
				}
			}
			if unsupported != 4 {
				t.Fatalf("report recorded %d unsupported directional checks", unsupported)
			}
			if err = c.SetPersonalLimits(ctx, "root", "alice", GroupLimits{Tasks: 2, UploadBytes: tc.quota.UploadBytes * 2, DownloadBytes: tc.quota.DownloadBytes * 2}); err != nil {
				t.Fatal(err)
			}
			req.Items = []string{tc.item}
			p, err = c.Preview(ctx, "alice", req)
			if err != nil {
				t.Fatal(err)
			}
			single, err := c.Submit(ctx, "alice", SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
			if err != nil {
				t.Fatal(err)
			}
			if err = c.DispatchTask(ctx, single.TaskID); err != nil {
				t.Fatal(err)
			}
			if limited.calls() != 1 {
				t.Fatal("worker received an empty selection")
			}
			if _, err = c.RegisterBackend(ctx, "root", BackendInput{ID: "remote", Kind: model.BackendRemote, Address: "http://127.0.0.1:19", State: model.BackendOnline}); err != nil {
				t.Fatal(err)
			}
			env.executors["remote"] = &meteredStub{}
			req.Backends = append(req.Backends, "remote")
			p, err = c.Preview(ctx, "alice", req)
			if err != nil || p.BackendItems["remote"][tc.item] != "unknown" || p.Estimate.DownloadBytes != 2*tc.quota.DownloadBytes || p.Estimate.UploadBytes != 2*tc.quota.UploadBytes {
				t.Fatalf("unknown backend estimate %+v %v", p.Estimate, err)
			}
		})
	}
}

func TestFiniteUploadQuotaDoesNotRequireMeteringOnDownloadOnlyLegacy(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("download", model.BackendOnline)
	c := env.ctrl
	if _, err := c.RegisterBackend(ctx, "root", BackendInput{ID: "upload", Kind: model.BackendLocal, State: model.BackendOnline, Targets: []engine.Target{{Purpose: engine.PurposeUpload, URL: "http://127.0.0.1:9/upload", SizeBytes: 2}}}); err != nil {
		t.Fatal(err)
	}
	setMaxBackends(t, c, 2)
	env.executors["upload"] = &meteredStub{}
	if err := c.SetPersonalLimits(ctx, "root", "alice", GroupLimits{Tasks: 1, UploadBytes: 8, DownloadBytes: -1}); err != nil {
		t.Fatal(err)
	}
	p, err := c.Preview(ctx, "alice", PreviewRequest{Input: yamlInput(), Items: []string{engine.ItemDownload, engine.ItemUpload}, Backends: []string{"download", "upload"}})
	if err != nil || len(p.Restrictions) > 0 || p.Estimate.UploadBytes != 8 || p.Estimate.DownloadBytes != 4096 {
		t.Fatalf("preview %+v %v %v", p.Estimate, p.Restrictions, err)
	}
	task, err := c.Submit(ctx, "alice", SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
	if err != nil {
		t.Fatal(err)
	}
	if err = c.DispatchTask(ctx, task.TaskID); err != nil {
		t.Fatal(err)
	}
	legacy, ok := env.executor("download").lastRequest()
	if !ok || len(legacy.Selection.Selected) != 1 || legacy.Selection.Selected[0] != engine.ItemDownload {
		t.Fatalf("legacy dispatch %v", legacy.Selection.Selected)
	}
}
