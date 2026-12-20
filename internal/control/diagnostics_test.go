package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

type diagExecutor struct{ multiThreadAwareExecutor }

func (e *diagExecutor) Capabilities(context.Context) (worker.Capabilities, error) {
	return worker.Capabilities{Diagnostics: &diagnostics.Capability{Available: true, MTR: true, Features: []string{"ip-4", "icmp"}}}, nil
}

func (e *diagExecutor) RunProbe(_ context.Context, req diagnostics.ProbeRequest) (diagnostics.Segment, error) {
	got := req.Rounds
	ms := 22.5
	loss := 0.0
	dst := diagnostics.Hop{Number: 1, Sent: req.Rounds, Received: &got, Loss: &loss, Avg: &ms, Responders: []string{"H1"}}
	return diagnostics.Segment{
		Side: "exit", Origin: "probe", Target: req.Target, Family: req.Family, Protocol: req.Protocol,
		Port: req.Port, Requested: req.Rounds, Rounds: req.Rounds, State: "reached",
		Started: time.Now().Unix(), Hops: []diagnostics.Hop{dst}, Destination: &dst,
	}, nil
}

func TestDiagnosticOptInAndRevocation(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	ctx := context.Background()
	exec := &diagExecutor{}
	env.executors["b1"] = exec
	env.registerBackend("b1", model.BackendOnline)
	req := SubmitRequest{Backends: []string{"b1"}, Input: yamlInput(), Params: &Params{Diagnostic: diagnostics.Both}}
	if _, e := env.ctrl.DirectSubmit(ctx, "alice", req); e == nil {
		t.Fatal("disabled accepted")
	}
	p := diagnostics.Policy{Enabled: true, Entries: []string{"192.0.2.7"}, Probe: "b1", Target: "test", ExitAddress: "203.0.113.11", Family: 4, Protocol: "icmp", Rounds: 4, Hops: 8, MaxNodes: 5, Parallel: 1, Timeout: 6}
	set := func() {
		if e := env.ctrl.saveSettingJSON(ctx, "root", "diagnostic:b1", "settings.diagnostics", p); e != nil {
			t.Fatal(e)
		}
	}
	set()
	if _, e := env.ctrl.DirectSubmit(ctx, "alice", req); e == nil {
		t.Fatal("unapproved entry")
	}
	req.Input.Value = strings.ReplaceAll(req.Input.Value, "127.0.0.1", "192.0.2.7")
	submit := func() string {
		task, e := env.ctrl.DirectSubmit(ctx, "alice", req)
		if e != nil {
			t.Fatal(e)
		}
		rec, err := env.ctrl.store.loadTask(task.TaskID)
		if err != nil || rec.Params.DiagnosticRevision == "" || len(rec.Task.Items) != 1 || rec.Task.Items[0] != engine.ItemDiagnostic {
			t.Fatal(rec, err)
		}
		if err := env.ctrl.DispatchTask(ctx, task.TaskID); err != nil {
			t.Fatal(err)
		}
		return task.TaskID
	}
	id := submit()
	if exec.calls() != 1 {
		t.Fatal(exec.calls())
	}
	cat, err := env.ctrl.Catalog(ctx, "alice", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	ret, e := env.ctrl.RetestWithOptions(ctx, "alice", id, RetestRequest{Diagnostic: diagnostics.Exit, NodeID: "yaml-0001", DiagnosticVersions: map[string]string{"b1": cat.Backends[0].Diagnostics.Version}})
	if e != nil {
		t.Fatal(e)
	}
	// A refreshed offline probe does not revoke the independent entry grant.
	first := exec.requests[0]
	rec, err := env.ctrl.store.loadTask(id)
	if err != nil {
		t.Fatal(err)
	}
	frozen := first.DiagnosticPolicy.Frozen
	if !env.ctrl.permitDiagnostic(ctx, rec, &first, diagnostics.Capability{Available: true}, frozen) {
		t.Fatal("single segment degradation blocked")
	}
	pending, err := env.ctrl.store.loadTask(ret.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	wire, _ := json.Marshal(worker.ExecRequest{TaskID: ret.TaskID, BackendID: "b1", Attempt: 1, Nodes: pending.Nodes, Params: pending.Params, Deadline: time.Now().Add(time.Minute)})
	p.Probe = ""
	p.Target = ""
	p.ExitAddress = ""
	set()
	trap := &replayTrap{}
	_ = env.ctrl.replayDispatch(ctx, trap, pending, BackendRun{Attempt: 1}, durableDispatch{request: wire}, diagnostics.Capability{Available: true}, frozen)
	if !trap.canceled || trap.started {
		t.Fatal("revoked journal replay")
	}
	if err := env.ctrl.DispatchTask(ctx, ret.TaskID); err != nil {
		t.Fatal(err)
	}
	if exec.calls() != 1 {
		t.Fatal("dispatched revoked probe")
	}
	if err := env.ctrl.deleteBackendRecord(ctx, "root", "b1"); err != nil {
		t.Fatal(err)
	}
	env.registerBackend("b1", model.BackendOnline)
	if _, ok := env.ctrl.diagnosticPolicy(ctx, "b1"); ok {
		t.Fatal("reused backend inherited grant")
	}
}

func TestDiagnosticBoundLocalWorkerAndShare(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	dir := t.TempDir()
	if e := os.WriteFile(filepath.Join(dir, "mtr"), []byte(`#!/bin/sh
if [ "$1" = "--help" ]; then echo --json; exit 0; fi
printf '{"report":{"hubs":[{"count":1,"host":"192.0.2.7","Snt":4,"Loss%%":0,"Avg":34.5}]}}'
`), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dir, "mtr-packet"), []byte(`#!/bin/sh
while read id cmd key arg; do echo "$id feature-support support ok"; done
`), 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", dir)
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	ctx := context.Background()
	env.executors["b1"] = worker.NewLocalExecutor(worker.LocalOptions{BackendID: "b1", StateDir: t.TempDir()})
	env.registerBackend("b1", model.BackendOnline)
	p := diagnostics.Policy{Enabled: true, Entries: []string{"192.0.2.7"}, Family: 4, Protocol: "icmp", Rounds: 4, Hops: 8, MaxNodes: 5, Parallel: 1, Timeout: 6}
	if e := env.ctrl.saveSettingJSON(ctx, "root", "diagnostic:b1", "settings.diagnostics", p); e != nil {
		t.Fatal(e)
	}
	cat, e := env.ctrl.Catalog(ctx, "alice", "", []string{"b1"})
	if e != nil || len(cat.Backends) != 1 || cat.Backends[0].Diagnostics == nil || !cat.Backends[0].Diagnostics.Entry || cat.Backends[0].Diagnostics.Exit {
		t.Fatalf("catalog offer: %+v, %v", cat.Backends, e)
	}
	req := SubmitRequest{Backends: []string{"b1"}, Input: yamlInput(), Params: &Params{Diagnostic: diagnostics.Entry}}
	req.Input.Value = strings.ReplaceAll(req.Input.Value, "127.0.0.1", "192.0.2.7")
	task, e := env.ctrl.DirectSubmit(ctx, "alice", req)
	if e != nil {
		t.Fatal(e)
	}
	if e = env.ctrl.DispatchTask(ctx, task.TaskID); e != nil {
		t.Fatal(e)
	}
	res, e := env.ctrl.Result(ctx, "alice", task.TaskID)
	if e != nil || len(res.Measurements) != 4 {
		t.Fatal(e, res)
	}
	for _, m := range res.Measurements {
		if m.Diagnostic == nil || len(m.Diagnostic.Segments) != 1 || m.Diagnostic.Segments[0].State != "reached" {
			t.Fatalf("measurement %+v", m)
		}
	}
	events := env.ctrl.sanitizeEventMeasurements(res.Measurements)
	if events[0].Diagnostic.Segments[0].Address != "" || events[0].Diagnostic.Segments[0].Condition != "" {
		t.Fatal("event contains private route")
	}
	if res.Measurements[0].Diagnostic.Segments[0].Address != "192.0.2.7" {
		t.Fatal("initiator lost actual candidate")
	}
	masked := maskMeasurementsStrict(res.Measurements)
	if masked[0].Diagnostic.Segments[0].Target != "destination" || res.Measurements[0].Diagnostic.Segments[0].Target != "entry_1" {
		t.Fatal("unsafe or mutating share projection")
	}
	c := env.ctrl
	c.SetGroupMemberVerifier(func(_ context.Context, _ string, tg string) (GroupMembership, error) {
		return GroupMembership{Member: tg == "101" || tg == "102" || tg == "103", Admin: tg == "103"}, nil
	})
	const gid = "-4201"
	if _, err := c.AllocateGroup(ctx, "root", GroupAllocation{ID: gid, Name: "ExportGroup", Enabled: true, Backends: []string{"b1"}, Limits: GroupLimits{-1, -1, -1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ConfigureGroup(ctx, "103", gid, GroupPolicy{Enabled: true, Backends: []string{"b1"}, Limits: GroupLimits{-1, -1, -1}}); err != nil {
		t.Fatal(err)
	}

	req.GroupID = gid
	for _, ephemeral := range []bool{false, true} {
		req.Ephemeral = ephemeral
		groupTask, err := c.DirectSubmit(ctx, "101", req)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.DispatchTask(ctx, groupTask.TaskID); err != nil {
			t.Fatal(err)
		}
		for _, actor := range []string{"102", "101", "103"} {
			got, err := c.Result(ctx, actor, groupTask.TaskID)
			if err != nil || len(got.Measurements) == 0 {
				t.Fatal(actor, err)
			}
			if (got.DiagnosticParams != nil) != (actor == "101" && !ephemeral) {
				t.Fatalf("unexpected diagnostic budget for %q, ephemeral %t", actor, ephemeral)
			}
			segment := got.Measurements[0].Diagnostic.Segments[0]
			if (segment.Address != "") != (actor == "101" && !ephemeral) {
				t.Fatal(actor, ephemeral, segment)
			}
		}
	}
}

type replayTrap struct {
	diagExecutor
	canceled, started bool
}

func (t *replayTrap) Cancel(context.Context, string, string, int) (worker.ExecStatus, error) {
	t.canceled = true
	return worker.ExecStatus{}, errors.New("cancel recorded")
}
func (t *replayTrap) Start(context.Context, worker.ExecRequest) (worker.ExecStatus, error) {
	t.started = true
	return worker.ExecStatus{}, errors.New("unexpected start")
}

func TestDiagnosticPinChanged(t *testing.T) {
	p := diagnostics.Policy{Enabled: true, Entries: []string{"192.0.2.7", "192.0.2.8"}, Family: 4, Protocol: "icmp", Rounds: 2, Hops: 8, Timeout: 3, MaxNodes: 1, Parallel: 1}
	nodes := []model.ProxyNode{{InstanceID: "a", Server: "a.fixture.test"}}
	profile := &model.ResolverProfile{Hosts: map[string][]string{"a.fixture.test": {"192.0.2.7"}}}
	pin, err := freezeDiagnostic(context.Background(), p, diagnostics.Entry, nodes, profile)
	if err != nil || pin.Entries["a"] != "192.0.2.7" {
		t.Fatal(err, pin)
	}
	p.Entries = []string{pin.Entries["a"]}
	if _, ok := diagnostics.ResolveEntry(context.Background(), p, nodes[0].Server, []string{"192.0.2.8"}); ok {
		t.Fatal("changed target")
	}
}

func TestDiagnosticRetestBindsOnce(t *testing.T) {
	env := newTestEnv(t, false)
	ctx := context.Background()
	env.setupUsers("alice")
	env.executors["b1"] = &diagExecutor{}
	env.registerBackend("b1", model.BackendOnline)
	p := diagnostics.Policy{Enabled: true, Entries: []string{"192.0.2.7"}, Family: 4, Protocol: "icmp", Rounds: 4, Hops: 8, MaxNodes: 5, Parallel: 1, Timeout: 6}
	c := env.ctrl
	if e := c.saveSettingJSON(ctx, "root", "diagnostic:b1", "settings.diagnostics", p); e != nil {
		t.Fatal(e)
	}
	input := yamlInput()
	input.Value = strings.ReplaceAll(input.Value, "127.0.0.1", "192.0.2.7")
	original, err := c.DirectSubmit(ctx, "alice", SubmitRequest{Input: input, Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"}})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate the adapter's single-use launch constraint in the same database.
	if _, err := c.store.db.Exec("CREATE TABLE fixture_launch(id TEXT PRIMARY KEY,task TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	c.SetContinuationBinder(func(ctx context.Context, tx *sql.Tx, actor, group, id, task string) error {
		if actor != "alice" || group != "" || id != "original-topic" {
			t.Fatalf("wrong launch %q %q %q", actor, group, id)
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO fixture_launch VALUES(?,?)", id, task)
		return err
	})
	req := RetestRequest{Diagnostic: diagnostics.Entry, NodeID: "yaml-0001", ContinuationID: "original-topic"}
	result, err := c.RetestWithOptions(ctx, "alice", original.TaskID, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.RetestWithOptions(ctx, "alice", original.TaskID, req); err == nil {
		t.Fatal("admitted duplicate launch")
	}
	var count int
	var task string
	if err := c.store.db.QueryRow("SELECT task,(SELECT COUNT(*) FROM tasks) FROM fixture_launch WHERE id=?", req.ContinuationID).Scan(&task, &count); err != nil || task != result.TaskID || count != 2 {
		t.Fatal("replay did not roll back", task, count, err)
	}
	rec, err := c.store.loadTask(task)
	if err != nil || len(rec.Nodes) != 1 || rec.Nodes[0].InstanceID != req.NodeID {
		t.Fatal("lost node selection", err)
	}
	var wire RetestRequest
	if err := json.Unmarshal([]byte(`{"diagnostic":"mtr_entry","continuation_id":"original-topic","ContinuationID":"original-topic"}`), &wire); err != nil || wire.ContinuationID != "" {
		t.Fatal("continuation exposed", err)
	}
}

type changingDiagnosticExecutor struct {
	diagExecutor
	features []string
}

func (e *changingDiagnosticExecutor) Capabilities(ctx context.Context) (worker.Capabilities, error) {
	caps, err := e.diagExecutor.Capabilities(ctx)
	if len(e.features) > 0 {
		caps.Diagnostics.Features = e.features
	}
	return caps, err
}

func TestDiagnosticOfferBoundThroughAdmission(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	ctx := context.Background()
	exec := &changingDiagnosticExecutor{features: []string{"ip-4", "icmp"}}
	env.executors["b1"] = exec
	env.registerBackend("b1", model.BackendOnline)
	c := env.ctrl
	policy := diagnostics.Policy{Enabled: true, Entries: []string{"192.0.2.7"}, Probe: "b1", Target: "test", ExitAddress: "203.0.113.11", Family: 4, Protocol: "icmp", Rounds: 4, Hops: 8, MaxNodes: 5, Parallel: 1, Timeout: 6}
	save := func() {
		t.Helper()
		if err := c.saveSettingJSON(ctx, "root", "diagnostic:b1", "settings.diagnostics", policy); err != nil {
			t.Fatal(err)
		}
	}
	save()
	cat, err := c.Catalog(ctx, "alice", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	offer := cat.Backends[0].Diagnostics
	if offer == nil || offer.Version == "" || offer.Defaults == nil || offer.Defaults.LatencySamples != engine.DefaultLatencySamples {
		t.Fatalf("offer %+v", offer)
	}
	versions := map[string]string{"b1": offer.Version}
	in := yamlInput()
	in.Value = strings.ReplaceAll(in.Value, "127.0.0.1", "192.0.2.7")
	params := &Params{Diagnostic: diagnostics.Both, LatencySamples: 7, SingleTimeoutSeconds: 4, TimeoutSeconds: 55, Concurrency: 1, SortBy: model.SortOriginal}
	req := PreviewRequest{Input: in, Backends: []string{"b1"}, Params: params, DiagnosticVersions: versions}
	preview, err := c.Preview(ctx, "alice", req)
	if err != nil {
		t.Fatal(err)
	}
	if preview.Backends[0].Diagnostics.Version != offer.Version {
		t.Fatal("wrong preview version")
	}
	commit := SubmitRequest{DraftID: preview.DraftID, Revision: preview.Revision, DiagnosticVersions: map[string]string{"b1": "other"}}
	if _, err := c.Submit(ctx, "alice", commit); !IsCode(err, CodeConflict) {
		t.Fatalf("changed confirmation version: %v", err)
	}
	commit.DiagnosticVersions = nil
	direct := SubmitRequest{Input: in, Backends: req.Backends, Params: params, DiagnosticVersions: versions}
	original, err := c.DirectSubmit(ctx, "alice", direct)
	if err != nil {
		t.Fatal(err)
	}
	result, err := c.Result(ctx, "alice", original.TaskID)
	if err != nil || result.DiagnosticParams == nil || *result.DiagnosticParams != (Params{LatencySamples: 7, SingleTimeoutSeconds: 4, TimeoutSeconds: 55}) {
		t.Fatalf("budget projection %+v: %v", result.DiagnosticParams, err)
	}
	sanitizeResultForShare(&result)
	if result.DiagnosticParams != nil {
		t.Fatal("budget in public projection")
	}
	retest := RetestRequest{NodeID: "yaml-0001", Diagnostic: diagnostics.Both, DiagnosticVersions: versions}
	reject := func() {
		t.Helper()
		if _, err := c.Preview(ctx, "alice", req); !IsCode(err, CodeConflict) {
			t.Fatalf("preview: %v", err)
		}
		if _, err := c.DirectSubmit(ctx, "alice", direct); !IsCode(err, CodeConflict) {
			t.Fatalf("direct submit: %v", err)
		}
		if _, err := c.RetestWithOptions(ctx, "alice", original.TaskID, retest); !IsCode(err, CodeConflict) {
			t.Fatalf("retest: %v", err)
		}
		if _, err := c.Submit(ctx, "alice", commit); !IsCode(err, CodeConflict) {
			t.Fatalf("draft submit: %v", err)
		}
	}
	policy.Rounds++
	save()
	reject()
	policy.Rounds--
	policy.Target = "other"
	save()
	reject()
	policy.Target = "test"
	policy.ExitAddress = "203.0.113.12"
	save()
	reject()
	policy.ExitAddress = "203.0.113.11"
	save()
	exec.features = []string{"ip-4", "icmp", "tcp"}
	c.invalidateCapabilities("b1")
	reject()
	exec.features = []string{"ip-4", "icmp"}
	c.invalidateCapabilities("b1")
	if _, err := c.Submit(ctx, "alice", commit); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RetestWithOptions(ctx, "alice", original.TaskID, retest); err != nil {
		t.Fatal(err)
	}
}

func TestDiagnosticPartialRouteReceipt(t *testing.T) {
	env := newTestEnv(t, false)
	ctx := context.Background()
	env.setupUsers("alice")
	env.executors["b1"] = &diagExecutor{}
	env.registerBackend("b1", model.BackendOnline)
	c := env.ctrl
	policy := diagnostics.Policy{Enabled: true, Entries: []string{"192.0.2.7"}, Probe: "b1", Target: "test", ExitAddress: "203.0.113.11", Family: 4, Protocol: "icmp", Rounds: 4, Hops: 8, MaxNodes: 5, Parallel: 1, Timeout: 6}
	if err := c.saveSettingJSON(ctx, "root", "diagnostic:b1", "settings.diagnostics", policy); err != nil {
		t.Fatal(err)
	}
	in := yamlInput()
	in.Value = strings.ReplaceAll(in.Value, "127.0.0.1", "192.0.2.7")
	task, err := c.DirectSubmit(ctx, "alice", SubmitRequest{Input: in, Backends: []string{"b1"}, Params: &Params{Diagnostic: diagnostics.Both}})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := c.store.loadTask(task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	receipt := Receipt{TaskID: task.TaskID, BackendID: "b1", Attempt: 1, Final: true}
	for _, node := range rec.Nodes {
		receipt.Measurements = append(receipt.Measurements, model.Measurement{
			TaskID: task.TaskID, BackendID: "b1", NodeID: node.InstanceID, ItemID: engine.ItemDiagnostic, Kind: model.MetricTopology,
			Attempt: 1, Status: model.StatusPartial, Diagnostic: &diagnostics.Observation{Mode: diagnostics.Both,
				Segments: []diagnostics.Segment{{Side: "entry", Rounds: 4, Requested: 4, State: "reached"}, {Side: "exit", State: "probe_unavailable"}}},
		})
	}
	if ok, err := c.ApplyReceipt(ctx, receipt); err != nil || !ok {
		t.Fatal(ok, err)
	}
	runs, err := c.store.loadBackendRuns(task.TaskID)
	if err != nil || runs["b1"].State != RunPartial {
		t.Fatal(runs, err)
	}
	status, err := c.Status(ctx, "alice", task.TaskID)
	if err != nil || status.State != model.TaskPartial || status.Failure != nil || status.Progress.Done != len(rec.Nodes) || status.Progress.Failed != 0 {
		t.Fatal(status, err)
	}
	for _, item := range []string{engine.ItemDiagnostic, engine.ItemTCPPing} {
		if classifyBackendState([]model.Measurement{{Status: model.StatusPartial, ItemID: item}}, nil) != RunFailed {
			t.Fatal("empty partial accepted", item)
		}
	}
}

func TestDiagnosticRetestRequiresSnapshotReview(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	ctx := context.Background()
	exec := &changingDiagnosticExecutor{features: []string{"ip-4", "icmp"}}
	env.executors["b1"] = exec
	env.registerBackend("b1", model.BackendOnline)
	c := env.ctrl
	policy := diagnostics.Policy{Enabled: true, Entries: []string{"192.0.2.7"}, Probe: "b1", Target: "test", ExitAddress: "203.0.113.11", Family: 4, Protocol: "icmp", Rounds: 4, Hops: 8, MaxNodes: 5, Parallel: 1, Timeout: 6}
	save := func() {
		t.Helper()
		if err := c.saveSettingJSON(ctx, "root", "diagnostic:b1", "settings.diagnostics", policy); err != nil {
			t.Fatal(err)
		}
	}
	versions := func() map[string]string {
		t.Helper()
		cat, err := c.Catalog(ctx, "alice", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		return map[string]string{"b1": cat.Backends[0].Diagnostics.Version}
	}
	save()
	in := yamlInput()
	in.Value = strings.ReplaceAll(in.Value, "127.0.0.1", "192.0.2.7")
	original, err := c.DirectSubmit(ctx, "alice", SubmitRequest{Input: in, Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.DispatchTask(ctx, original.TaskID); err != nil {
		t.Fatal(err)
	}
	req := RetestRequest{NodeID: "yaml-0002", Diagnostic: diagnostics.Both, DiagnosticVersions: versions()}
	one, err := c.RetestWithOptions(ctx, "alice", original.TaskID, req)
	if err != nil {
		t.Fatal(err)
	}
	exec.runFn = func(req worker.ExecRequest) (worker.ExecResult, error) {
		return worker.ExecResult{}, errors.New("diagnostic failed")
	}
	if err := c.DispatchTask(ctx, one.TaskID); err != nil {
		t.Fatal(err)
	}
	list, err := c.scopedTaskViews(ctx, "alice", "")
	if err != nil || len(list) != 2 || list[0].DiagnosticMode != diagnostics.Both || list[0].Progress.NodesTotal != 1 || list[1].DiagnosticMode != "" || list[1].Progress.NodesTotal != 4 {
		t.Fatalf("incorrect history %+v: %v", list, err)
	}
	status, err := c.StatusView(ctx, "alice", one.TaskID)
	if err != nil || status.DiagnosticMode != diagnostics.Both || !status.CanExportNodes || status.State != model.TaskFailed {
		t.Fatalf("status %+v: %v", status, err)
	}
	type effects struct {
		used, reserved      GroupLimits
		tasks, drafts, runs int
	}
	snapshot := func() effects {
		t.Helper()
		usage, err := c.Usage(ctx, "alice", "")
		if err != nil {
			t.Fatal(err)
		}
		state := effects{used: usage.Used, reserved: usage.Reserved, runs: exec.calls()}
		if err := c.store.db.QueryRow("SELECT (SELECT count(*) FROM tasks),(SELECT count(*) FROM drafts)").Scan(&state.tasks, &state.drafts); err != nil {
			t.Fatal(err)
		}
		return state
	}
	before := snapshot()
	if _, err := c.Retest(ctx, "alice", one.TaskID); !IsCode(err, CodeConflict) {
		t.Fatalf("implicit rerun: %v", err)
	}
	policy.Rounds++
	policy.Target = "other"
	save()
	for _, r := range []RetestRequest{{}, {FailedOnly: true}, {Diagnostic: req.Diagnostic, NodeID: req.NodeID}, req} {
		if _, err := c.RetestWithOptions(ctx, "alice", one.TaskID, r); !IsCode(err, CodeConflict) {
			t.Fatalf("unconfirmed rerun %+v: %v", r, err)
		}
	}
	if p, err := c.RetestPreview(ctx, "alice", one.TaskID); !IsCode(err, CodeConflict) || p.DraftID != "" {
		t.Fatalf("implicit draft %q: %v", p.DraftID, err)
	}
	var discarded string
	c.SetContinuationDiscarder(func(ctx context.Context, tx *sql.Tx, actor, launch string) error {
		discarded = actor + "/" + launch
		return nil
	})
	hint, err := c.RetestPreview(ctx, "alice", one.TaskID, "tg")
	if err != nil || hint.DraftID != "" || hint.Params.Diagnostic != diagnostics.Both || len(hint.Nodes) != 0 || discarded != "alice/tg" {
		t.Fatalf("Telegram preview %+v: %v", hint, err)
	}
	if after := snapshot(); after != before {
		t.Fatalf("side effects before review %+v -> %+v", before, after)
	}
	req.DiagnosticVersions = versions()
	fresh, err := c.RetestWithOptions(ctx, "alice", one.TaskID, req)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := c.store.loadTask(fresh.TaskID)
	if err != nil || len(rec.Nodes) != 1 || rec.Nodes[0].InstanceID != req.NodeID {
		t.Fatalf("lost selected snapshot: %v", err)
	}
	if after := snapshot(); after.tasks != before.tasks+1 || after.used.Tasks+after.reserved.Tasks != before.used.Tasks+before.reserved.Tasks+1 {
		t.Fatalf("wrong confirmed cost %+v -> %+v", before, after)
	}
}

func TestSelectedNodeIDsPreviewAndSubmit(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	ctx := context.Background()
	exec := &diagExecutor{}
	env.executors["b1"] = exec
	env.registerBackend("b1", model.BackendOnline)

	c := env.ctrl
	policy := diagnostics.Policy{
		Enabled:     true,
		Entries:     []string{"192.0.2.7", "192.0.2.8"},
		Probe:       "b1",
		Target:      "test",
		ExitAddress: "203.0.113.11",
		Family:      4,
		Protocol:    "icmp",
		Rounds:      4,
		Hops:        8,
		MaxNodes:    2,
		Parallel:    1,
		Timeout:     6,
	}
	savePolicy := func() {
		t.Helper()
		if err := c.saveSettingJSON(ctx, "root", "diagnostic:b1", "settings.diagnostics", policy); err != nil {
			t.Fatal(err)
		}
	}
	savePolicy()

	cat, err := c.Catalog(ctx, "alice", "", nil)
	if err != nil || len(cat.Backends) != 1 || cat.Backends[0].Diagnostics == nil {
		t.Fatalf("catalog: %+v err=%v", cat.Backends, err)
	}
	versions := map[string]string{"b1": cat.Backends[0].Diagnostics.Version}

	multiInput := InputRequest{
		Kind: model.InputNativeYAML,
		Value: `proxies:
  - name: "US Node 1"
    type: socks5
    server: 192.0.2.7
    port: 1080
  - name: "Unapproved Node"
    type: socks5
    server: 198.51.100.9
    port: 1081
  - name: "JP Node"
    type: socks5
    server: 192.0.2.8
    port: 1082
  - name: "Excluded Node"
    type: socks5
    server: 192.0.2.7
    port: 1083
`,
	}
	baseFilter := model.Filter{Exclude: []string{"Excluded"}}

	// 1. Omitting selected_node_ids preserves existing behavior.
	plainPreview, err := c.Preview(ctx, "alice", PreviewRequest{
		Input:    multiInput,
		Filter:   baseFilter,
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatalf("plain preview: %v", err)
	}
	if plainPreview.Filtered != 3 || len(plainPreview.Nodes) != 3 || len(plainPreview.Candidates) != 4 {
		t.Fatalf("unexpected plain preview counts: filtered=%d nodes=%d candidates=%d", plainPreview.Filtered, len(plainPreview.Nodes), len(plainPreview.Candidates))
	}

	// 2. Preview with selected_node_ids deduplicates, preserves original order,
	//    and enters validateDiagnostic/freezeDiagnostic with only matched nodes.
	diagParams := &Params{Diagnostic: diagnostics.Both}
	diagPreview, err := c.Preview(ctx, "alice", PreviewRequest{
		Input:              multiInput,
		Filter:             baseFilter,
		SelectedNodeIDs:    []string{"yaml-0003", "yaml-0001", "yaml-0003"},
		Backends:           []string{"b1"},
		Params:             diagParams,
		DiagnosticVersions: versions,
	})
	if err != nil {
		t.Fatalf("selected diagnostic preview: %v", err)
	}
	if diagPreview.Filtered != 2 || len(diagPreview.Nodes) != 2 {
		t.Fatalf("selected preview counts: filtered=%d nodes=%+v", diagPreview.Filtered, diagPreview.Nodes)
	}
	if diagPreview.Nodes[0].InstanceID != "yaml-0001" || diagPreview.Nodes[1].InstanceID != "yaml-0003" {
		t.Fatalf("selected preview order not preserved: %+v", diagPreview.Nodes)
	}
	draftTask, err := c.Submit(ctx, "alice", SubmitRequest{
		DraftID:            diagPreview.DraftID,
		Revision:           diagPreview.Revision,
		DiagnosticVersions: versions,
	})
	if err != nil {
		t.Fatalf("confirm selected draft: %v", err)
	}
	draftRec, err := c.store.loadTask(draftTask.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(draftRec.Nodes) != 2 || draftRec.Nodes[0].InstanceID != "yaml-0001" || draftRec.Nodes[1].InstanceID != "yaml-0003" {
		t.Fatalf("confirmed task nodes = %+v", draftRec.Nodes)
	}
	if err := c.DispatchTask(ctx, draftTask.TaskID); err != nil {
		t.Fatal(err)
	}
	req0, ok := exec.lastRequest()
	if !ok || len(req0.Nodes) != 2 || req0.Nodes[0].InstanceID != "yaml-0001" || req0.Nodes[1].InstanceID != "yaml-0003" {
		t.Fatalf("dispatched draft nodes = %+v", req0.Nodes)
	}
	if req0.DiagnosticPolicy == nil || req0.DiagnosticPolicy.Frozen == nil ||
		req0.DiagnosticPolicy.Frozen.Entries["yaml-0001"] != "192.0.2.7" ||
		req0.DiagnosticPolicy.Frozen.Entries["yaml-0003"] != "192.0.2.8" ||
		len(req0.DiagnosticPolicy.Frozen.Entries) != 2 {
		t.Fatalf("frozen entries mismatch: %+v", req0.DiagnosticPolicy)
	}

	// 3. Direct submit (Direct=false and Direct=true) with selected_node_ids.
	for _, directFlag := range []bool{false, true} {
		st, err := c.DirectSubmit(ctx, "alice", SubmitRequest{
			Input:              multiInput,
			Filter:             baseFilter,
			SelectedNodeIDs:    []string{"yaml-0003", "yaml-0001", "yaml-0003"},
			Backends:           []string{"b1"},
			Params:             diagParams,
			DiagnosticVersions: versions,
			Direct:             directFlag,
		})
		if err != nil {
			t.Fatalf("direct submit (Direct=%v): %v", directFlag, err)
		}
		rec, err := c.store.loadTask(st.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if len(rec.Nodes) != 2 || rec.Nodes[0].InstanceID != "yaml-0001" || rec.Nodes[1].InstanceID != "yaml-0003" || rec.Task.FilteredNodes != 2 {
			t.Fatalf("direct submit (Direct=%v) nodes=%+v filtered=%d", directFlag, rec.Nodes, rec.Task.FilteredNodes)
		}
	}

	// 4. Counterexample: selected_node_ids targets a node excluded by model.Filter -> 400 invalid_request.
	if _, err := c.Preview(ctx, "alice", PreviewRequest{
		Input:           multiInput,
		Filter:          baseFilter,
		SelectedNodeIDs: []string{"yaml-0004"},
		Backends:        []string{"b1"},
	}); !IsCode(err, CodeInvalid) {
		t.Fatalf("preview excluded node id: got %v, want CodeInvalid", err)
	}
	if _, err := c.DirectSubmit(ctx, "alice", SubmitRequest{
		Input:           multiInput,
		Filter:          baseFilter,
		SelectedNodeIDs: []string{"yaml-0004"},
		Backends:        []string{"b1"},
		Direct:          true,
	}); !IsCode(err, CodeInvalid) {
		t.Fatalf("submit excluded node id: got %v, want CodeInvalid", err)
	}

	// 5. Counterexample: empty match / blank IDs return HTTP 400 invalid_request.
	api := httptest.NewServer(NewServer(c, HeaderAuthenticator()).Handler())
	defer api.Close()
	for _, ids := range [][]string{{"does-not-exist"}, {"   "}} {
		for _, path := range []string{"/v1/preview", "/v1/tasks"} {
			status, body := apiDo(t, api.URL, "POST", path, "alice", map[string]any{
				"input":             multiInput,
				"filter":            baseFilter,
				"selected_node_ids": ids,
				"backends":          []string{"b1"},
				"direct":            true,
			})
			if status != 400 {
				t.Fatalf("POST %s with %v: status=%d body=%s", path, ids, status, body)
			}
			var errResp struct {
				Code  string `json:"code"`
				Error string `json:"error"`
			}
			if err := json.Unmarshal(body, &errResp); err != nil || errResp.Code != CodeInvalid {
				t.Fatalf("POST %s error payload=%s err=%v", path, body, err)
			}
		}
	}

	// 6. Counterexample: selected node fails diagnostic entry whitelist -> CodeForbidden.
	if _, err := c.Preview(ctx, "alice", PreviewRequest{
		Input:              multiInput,
		Filter:             baseFilter,
		SelectedNodeIDs:    []string{"yaml-0002"},
		Backends:           []string{"b1"},
		Params:             diagParams,
		DiagnosticVersions: versions,
	}); !IsCode(err, CodeForbidden) {
		t.Fatalf("preview unapproved selected node: got %v, want CodeForbidden", err)
	}
	if _, err := c.DirectSubmit(ctx, "alice", SubmitRequest{
		Input:              multiInput,
		Filter:             baseFilter,
		SelectedNodeIDs:    []string{"yaml-0002"},
		Backends:           []string{"b1"},
		Params:             diagParams,
		DiagnosticVersions: versions,
	}); !IsCode(err, CodeForbidden) {
		t.Fatalf("submit unapproved selected node: got %v, want CodeForbidden", err)
	}

	// 7. Counterexample: selected subset exceeds policy.MaxNodes -> CodeInvalid.
	policy.MaxNodes = 1
	savePolicy()
	cat, err = c.Catalog(ctx, "alice", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	versions = map[string]string{"b1": cat.Backends[0].Diagnostics.Version}
	if _, err := c.Preview(ctx, "alice", PreviewRequest{
		Input:              multiInput,
		Filter:             baseFilter,
		SelectedNodeIDs:    []string{"yaml-0001", "yaml-0003"},
		Backends:           []string{"b1"},
		Params:             diagParams,
		DiagnosticVersions: versions,
	}); !IsCode(err, CodeInvalid) {
		t.Fatalf("preview over max_nodes: got %v, want CodeInvalid", err)
	}
	if _, err := c.DirectSubmit(ctx, "alice", SubmitRequest{
		Input:              multiInput,
		Filter:             baseFilter,
		SelectedNodeIDs:    []string{"yaml-0001", "yaml-0003"},
		Backends:           []string{"b1"},
		Params:             diagParams,
		DiagnosticVersions: versions,
	}); !IsCode(err, CodeInvalid) {
		t.Fatalf("submit over max_nodes: got %v, want CodeInvalid", err)
	}
}

func TestDiagnosticAgentNativeExitProbe(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	ctx := context.Background()
	entryExec := &diagExecutor{}
	exitExec := &diagExecutor{}
	env.executors["b1"] = entryExec
	env.executors["b2"] = exitExec
	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOnline)

	// 1. Admin probe options list both native agents without any env vars.
	opts := env.ctrl.probeBackendOptions(ctx)
	if len(opts) != 2 || !opts[0].MTR || !opts[1].MTR {
		t.Fatalf("probeBackendOptions = %+v", opts)
	}

	// 2. Exit-only MTR works WITHOUT any authorized entry whitelist.
	policy := diagnostics.Policy{
		Enabled:     true,
		Probe:       "b2",
		Target:      "cf_dns",
		ExitAddress: "1.1.1.1",
		Family:      4,
		Protocol:    "icmp",
		Rounds:      4,
		Hops:        8,
		MaxNodes:    4,
		Parallel:    1,
		Timeout:     6,
	}
	if err := env.ctrl.saveSettingJSON(ctx, "root", "diagnostic:b1", "settings.diagnostics", policy); err != nil {
		t.Fatal(err)
	}
	cat, err := env.ctrl.Catalog(ctx, "alice", "", []string{"b1"})
	if err != nil || len(cat.Backends) < 1 || cat.Backends[0].Diagnostics == nil {
		t.Fatalf("catalog: %+v %v", cat.Backends, err)
	}
	offer := cat.Backends[0].Diagnostics
	if offer.Entry || !offer.Exit || offer.Target != "cf_dns" {
		t.Fatalf("expected exit-only offer without entries, got %+v", offer)
	}
	task, err := env.ctrl.DirectSubmit(ctx, "alice", SubmitRequest{
		Backends:           []string{"b1"},
		Input:              yamlInput(),
		Params:             &Params{Diagnostic: diagnostics.Exit},
		DiagnosticVersions: map[string]string{"b1": offer.Version},
	})
	if err != nil {
		t.Fatalf("exit-only DirectSubmit: %v", err)
	}
	if err := env.ctrl.DispatchTask(ctx, task.TaskID); err != nil {
		t.Fatalf("exit-only DispatchTask: %v", err)
	}
	res, err := env.ctrl.Result(ctx, "alice", task.TaskID)
	if err != nil || len(res.Measurements) == 0 {
		t.Fatalf("exit-only Result: %+v %v", res, err)
	}
	seg := res.Measurements[0].Diagnostic.Segments[0]
	if seg.Side != "exit" || seg.State != "reached" || seg.Target != "cf_dns" || seg.Address != "" {
		t.Fatalf("unexpected exit segment: %+v", seg)
	}
	// Entry executor was NOT called for exit-only MTR.
	if entryExec.calls() != 0 {
		t.Fatalf("entry executor called %d times for exit-only MTR", entryExec.calls())
	}
}

type countingSlowDiagExecutor struct {
	diagExecutor
	delay time.Duration
	count atomic.Int32
}

func (e *countingSlowDiagExecutor) Capabilities(ctx context.Context) (worker.Capabilities, error) {
	e.count.Add(1)
	if e.delay > 0 {
		select {
		case <-time.After(e.delay):
		case <-ctx.Done():
			return worker.Capabilities{}, ctx.Err()
		}
	}
	return e.diagExecutor.Capabilities(ctx)
}

func TestCatalogPerformanceAndSingleflight(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	ctx := context.Background()

	exec1 := &countingSlowDiagExecutor{delay: 40 * time.Millisecond}
	exec2 := &countingSlowDiagExecutor{delay: 40 * time.Millisecond}
	execOffline := &countingSlowDiagExecutor{delay: 500 * time.Millisecond}
	env.executors["b1"] = exec1
	env.executors["b2"] = exec2
	env.executors["b3"] = execOffline
	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOnline)
	env.registerBackend("b3", model.BackendOffline)

	policy := diagnostics.Policy{
		Enabled: true, Entries: []string{"192.0.2.7"}, Family: 4, Protocol: "icmp",
		Rounds: 4, Hops: 8, MaxNodes: 5, Parallel: 1, Timeout: 6,
	}
	for _, id := range []string{"b1", "b2", "b3"} {
		if err := env.ctrl.saveSettingJSON(ctx, "root", "diagnostic:"+id, "settings.diagnostics", policy); err != nil {
			t.Fatal(err)
		}
	}

	// 1. LightCatalogBasic skips diagnostic capability RPCs completely.
	basic, err := env.ctrl.LightCatalogBasic(ctx, "alice", "", nil)
	if err != nil {
		t.Fatalf("LightCatalogBasic: %v", err)
	}
	if len(basic.Backends) != 3 {
		t.Fatalf("basic backends = %d, want 3", len(basic.Backends))
	}
	if exec1.count.Load() != 0 || exec2.count.Load() != 0 || execOffline.count.Load() != 0 {
		t.Fatalf("LightCatalogBasic dialed capabilities: b1=%d b2=%d b3=%d",
			exec1.count.Load(), exec2.count.Load(), execOffline.count.Load())
	}

	// 2. Concurrent LightCatalog calls coalesce in-flight RPCs per backend and
	//    skip offline backends without waiting on their executor.
	var wg sync.WaitGroup
	errs := make([]error, 3)
	for i := range errs {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, errs[idx] = env.ctrl.LightCatalog(ctx, "alice", "", nil)
		}(i)
	}
	wg.Wait()
	for i, e := range errs {
		if e != nil {
			t.Fatalf("LightCatalog[%d]: %v", i, e)
		}
	}
	if execOffline.count.Load() != 0 {
		t.Fatalf("offline backend Capabilities called %d times, want 0", execOffline.count.Load())
	}
	if exec1.count.Load() != 1 || exec2.count.Load() != 1 {
		t.Fatalf("expected singleflight coalescing to 1 call per online backend, got b1=%d b2=%d",
			exec1.count.Load(), exec2.count.Load())
	}

	// 3. freezeDiagnostic handles duplicate and distinct authorized entry IPs cleanly.
	nodes := []model.ProxyNode{
		{InstanceID: "n1", Server: "192.0.2.7"},
		{InstanceID: "n2", Server: "192.0.2.7"},
		{InstanceID: "n3", Server: "192.0.2.7"},
	}
	snap, err := freezeDiagnostic(ctx, policy, diagnostics.Entry, nodes, nil)
	if err != nil {
		t.Fatalf("freezeDiagnostic: %v", err)
	}
	for _, n := range nodes {
		if snap.Entries[n.InstanceID] != "192.0.2.7" {
			t.Fatalf("frozen entry[%s] = %q, want 192.0.2.7", n.InstanceID, snap.Entries[n.InstanceID])
		}
	}
}
