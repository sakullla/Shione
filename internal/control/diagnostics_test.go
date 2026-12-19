package control

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

type diagExecutor struct{ multiThreadAwareExecutor }

func (e *diagExecutor) Capabilities(context.Context) (worker.Capabilities, error) {
	return worker.Capabilities{Diagnostics: &diagnostics.Capability{Available: true, MTR: true, Probes: map[string][]string{"west": {"test"}}}}, nil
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
	p := diagnostics.Policy{Enabled: true, Entries: []string{"192.0.2.7"}, Probe: "west", Target: "test", Family: 4, Protocol: "icmp", Rounds: 4, Hops: 8, MaxNodes: 5, Parallel: 1, Timeout: 6}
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
	ret, e := env.ctrl.RetestWithOptions(ctx, "alice", id, RetestRequest{Diagnostic: diagnostics.Exit, NodeID: "yaml-0001"})
	if e != nil {
		t.Fatal(e)
	}
	p.Probe = ""
	p.Target = ""
	set()
	if err := env.ctrl.DispatchTask(ctx, ret.TaskID); err != nil {
		t.Fatal(err)
	}
	if exec.calls() != 1 {
		t.Fatal("dispatched revoked probe")
	}
}

func TestDiagnosticBoundLocalWorkerAndShare(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	dir := t.TempDir()
	if e := os.WriteFile(filepath.Join(dir, "mtr"), []byte(`#!/bin/sh
printf '{"report":{"hubs":[{"count":1,"host":"192.0.2.7","Snt":4,"Loss%%":0,"Avg":34.5}]}}'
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
	masked := maskMeasurementsStrict(res.Measurements)
	if masked[0].Diagnostic.Segments[0].Target != "destination" || res.Measurements[0].Diagnostic.Segments[0].Target != "entry_1" {
		t.Fatal("unsafe or mutating share projection")
	}
}
