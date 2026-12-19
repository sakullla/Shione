package control

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

func TestSharedDiagnosticStatusModeAndRedaction(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.executors["b1"] = &diagExecutor{}
	env.registerBackend("b1", model.BackendOnline)

	policy := diagnostics.Policy{
		Enabled:     true,
		Entries:     []string{"192.0.2.7"},
		Probe:       "b1",
		Target:      "test",
		ExitAddress: "203.0.113.11",
		Family:      4,
		Protocol:    "icmp",
		Rounds:      4,
		Hops:        8,
		MaxNodes:    5,
		Parallel:    1,
		Timeout:     6,
	}
	if err := env.ctrl.saveSettingJSON(ctx, "root", "diagnostic:b1", "settings.diagnostics", policy); err != nil {
		t.Fatal(err)
	}

	in := yamlInput()
	in.Value = strings.ReplaceAll(in.Value, "127.0.0.1", "192.0.2.7")
	diagTask, err := env.ctrl.DirectSubmit(ctx, "alice", SubmitRequest{
		Input:           in,
		SelectedNodeIDs: []string{"yaml-0001"},
		Backends:        []string{"b1"},
		Params:          &Params{Diagnostic: diagnostics.Both},
	})
	if err != nil {
		t.Fatalf("submit diagnostic task: %v", err)
	}

	received := 4
	avg := 23.4
	_, err = env.ctrl.ApplyReceipt(ctx, Receipt{
		TaskID:    diagTask.TaskID,
		BackendID: "b1",
		Attempt:   1,
		Final:     true,
		Measurements: []model.Measurement{{
			TaskID:    diagTask.TaskID,
			BackendID: "b1",
			NodeID:    "yaml-0001",
			ItemID:    engine.ItemDiagnostic,
			Kind:      model.MetricTopology,
			Attempt:   1,
			Status:    model.StatusSuccess,
			Diagnostic: &diagnostics.Observation{
				Mode: diagnostics.Both,
				Segments: []diagnostics.Segment{{
					Side:      "entry",
					Origin:    "backend",
					Target:    "entry_1",
					Address:   "192.0.2.7",
					Condition: "secret-condition-marker",
					Family:    4,
					Protocol:  "icmp",
					Rounds:    4,
					Requested: 4,
					State:     "reached",
					Hops: []diagnostics.Hop{{
						Number:       1,
						Responders:   []string{"H1"},
						Sent:         4,
						Received:     &received,
						Avg:          &avg,
						Country:      "US",
						ASN:          13335,
						Organization: "Secret Transit Org",
						Detail:       "Private City Detail 192.0.2.7",
					}},
				}},
			},
		}},
	})
	if err != nil {
		t.Fatalf("apply diagnostic receipt: %v", err)
	}

	share, err := env.ctrl.CreateTaskShare(ctx, "alice", diagTask.TaskID, CreateShareRequest{TTL: "24h"})
	if err != nil {
		t.Fatalf("create diagnostic share: %v", err)
	}

	statusView, err := env.ctrl.ShareStatusView(ctx, share.Token)
	if err != nil {
		t.Fatalf("ShareStatusView: %v", err)
	}
	if statusView.DiagnosticMode != diagnostics.Both {
		t.Fatalf("ShareStatusView.DiagnosticMode = %q, want %q", statusView.DiagnosticMode, diagnostics.Both)
	}
	if statusView.ActorID != "" || statusView.CanExportNodes {
		t.Fatalf("ShareStatusView leaked private fields: %+v", statusView)
	}

	srv := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/v1/shares/" + share.Token)
	if err != nil {
		t.Fatalf("GET /v1/shares: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/shares status = %d, want 200", resp.StatusCode)
	}
	decBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read share response: %v", err)
	}
	var payload SharedTaskView
	if err := json.Unmarshal(decBytes, &payload); err != nil {
		t.Fatalf("unmarshal SharedTaskView: %v", err)
	}

	if payload.Status.DiagnosticMode != diagnostics.Both {
		t.Fatalf("shared view status.diagnostic_mode = %q, want %q", payload.Status.DiagnosticMode, diagnostics.Both)
	}
	if payload.Result.DiagnosticParams != nil {
		t.Fatalf("shared view leaked DiagnosticParams: %+v", payload.Result.DiagnosticParams)
	}
	if len(payload.Result.Measurements) != 1 || payload.Result.Measurements[0].Diagnostic == nil {
		t.Fatalf("unexpected shared diagnostic measurements: %+v", payload.Result.Measurements)
	}
	seg := payload.Result.Measurements[0].Diagnostic.Segments[0]
	if seg.Address != "" || seg.Condition != "" || seg.Origin != "entry" || seg.Target != "destination" {
		t.Fatalf("shared segment leaked sensitive metadata: %+v", seg)
	}
	if len(seg.Hops) != 1 || seg.Hops[0].Organization != "" || seg.Hops[0].Detail != "" {
		t.Fatalf("shared hop leaked sensitive metadata: %+v", seg.Hops)
	}
	if seg.Hops[0].Country != "US" || seg.Hops[0].ASN != 13335 {
		t.Fatalf("shared hop lost public attribution: %+v", seg.Hops[0])
	}

	rawStr := string(decBytes)
	for _, secret := range []string{
		"192.0.2.7",
		"secret-condition-marker",
		"Secret Transit Org",
		"Private City Detail",
		"entry_1",
	} {
		if strings.Contains(rawStr, secret) {
			t.Fatalf("shared JSON leaked %q: %s", secret, rawStr)
		}
	}

	// Non-diagnostic task share leaves diagnostic_mode empty and omitted.
	normalTask, err := env.ctrl.DirectSubmit(ctx, "alice", SubmitRequest{
		Input:    in,
		Items:    []string{engine.ItemTCPPing},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatalf("submit normal task: %v", err)
	}
	normalShare, err := env.ctrl.CreateTaskShare(ctx, "alice", normalTask.TaskID, CreateShareRequest{TTL: "24h"})
	if err != nil {
		t.Fatalf("create normal share: %v", err)
	}
	normalView, err := env.ctrl.ShareView(ctx, normalShare.Token)
	if err != nil {
		t.Fatalf("ShareView normal: %v", err)
	}
	if normalView.Status.DiagnosticMode != "" {
		t.Fatalf("normal share diagnostic_mode = %q, want empty", normalView.Status.DiagnosticMode)
	}
}
