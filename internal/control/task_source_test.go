package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

// TestTaskStatusSource checks that the task status names its node source
// (rule name, input kind, uploaded file name) and never the subscription
// URL, host or token.
func TestTaskStatusSource(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice", "bob")
	env.registerBackend("b1", model.BackendOnline)
	ctx := context.Background()

	const token = "s3cr3t-token"
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/yaml")
		_, _ = w.Write([]byte(nativeYAMLInput))
	}))
	defer sub.Close()

	submit := func(in InputRequest) model.TaskStatus {
		t.Helper()
		st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
			Input: in, Filter: model.Filter{Exclude: []string{"Excluded"}},
			Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"},
		})
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	noSecrets := func(st model.TaskStatus) {
		t.Helper()
		raw, err := json.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		host := strings.TrimPrefix(sub.URL, "http://")
		for _, bad := range []string{token, host, "/sub", "http://"} {
			if strings.Contains(string(raw), bad) {
				t.Fatalf("status leaks %q: %s", bad, raw)
			}
		}
	}

	// Subscription: the kind only.
	created := submit(InputRequest{Kind: model.InputSubscriptionURL, Value: sub.URL + "/sub?token=" + token})
	if created.SourceKind != string(model.InputSubscriptionURL) || created.SourceLabel != "" {
		t.Fatalf("submit source = %q %q", created.SourceKind, created.SourceLabel)
	}
	noSecrets(created)
	st, err := env.ctrl.Status(ctx, "alice", created.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if st.SourceKind != string(model.InputSubscriptionURL) || st.SourceLabel != "" {
		t.Fatalf("status source = %q %q", st.SourceKind, st.SourceLabel)
	}
	noSecrets(st)

	// Uploaded file: the kind and the base name.
	created = submit(InputRequest{Kind: model.InputNativeYAML, Value: nativeYAMLInput, FileName: `C:\Users\me\nodes.yaml`})
	st, err = env.ctrl.Status(ctx, "alice", created.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if st.SourceKind != string(model.InputNativeYAML) || st.SourceLabel != "nodes.yaml" {
		t.Fatalf("file source = %q %q", st.SourceKind, st.SourceLabel)
	}

	// A file name that looks like a URL with a query is dropped.
	created = submit(InputRequest{Kind: model.InputNativeYAML, Value: nativeYAMLInput, FileName: "sub?token=" + token})
	st, _ = env.ctrl.Status(ctx, "alice", created.TaskID)
	if st.SourceLabel != "" {
		t.Fatalf("query-like file name kept: %q", st.SourceLabel)
	}
	noSecrets(st)

	// Rule: the rule marker and its name for readers who may see the rule.
	rule, err := env.ctrl.SaveRule(ctx, "alice", RuleInput{
		Name: "每日巡检", Filter: model.Filter{Exclude: []string{"Excluded"}},
		Items: []string{engine.ItemTCPPing}, Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	created, err = env.ctrl.SubmitRule(ctx, "alice", rule.ID, InputRequest{Kind: model.InputSubscriptionURL, Value: sub.URL + "/sub?token=" + token})
	if err != nil {
		t.Fatal(err)
	}
	if created.SourceKind != SourceKindRule {
		t.Fatalf("rule submit source kind = %q", created.SourceKind)
	}
	noSecrets(created)
	st, err = env.ctrl.Status(ctx, "alice", created.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if st.SourceKind != SourceKindRule || st.SourceLabel != "每日巡检" {
		t.Fatalf("rule status source = %q %q", st.SourceKind, st.SourceLabel)
	}
	noSecrets(st)
	// An administrator sees the rule name too.
	st, err = env.ctrl.Status(ctx, "root", created.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if st.SourceLabel != "每日巡检" {
		t.Fatalf("admin rule source label = %q", st.SourceLabel)
	}
	// The API carries the fields.
	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()
	_, raw := getStatusRuns(t, api.URL, created.TaskID, "alice")
	if string(raw["source_kind"]) != `"rule"` || string(raw["source_label"]) != `"每日巡检"` {
		t.Fatalf("api source = %s %s", raw["source_kind"], raw["source_label"])
	}
}

func TestTaskSourceHelper(t *testing.T) {
	cases := []struct {
		rec         taskRecord
		kind, label string
	}{
		{taskRecord{RuleID: "r1", Task: model.Task{Input: model.InputSpec{Kind: model.InputSubscriptionURL, Value: "https://h"}}}, SourceKindRule, ""},
		{taskRecord{Task: model.Task{Input: model.InputSpec{Kind: model.InputSubscriptionURL, Value: "https://h", FileName: "x.yaml"}}}, "subscription_url", ""},
		{taskRecord{Task: model.Task{Input: model.InputSpec{Kind: model.InputShareLinks, Value: "inline"}}}, "share_links", ""},
		{taskRecord{Task: model.Task{Input: model.InputSpec{Kind: model.InputBase64File, FileName: "/tmp/a/b.txt"}}}, "base64_file", "b.txt"},
		{taskRecord{Task: model.Task{Input: model.InputSpec{Kind: model.InputClashMeta, FileName: "https://h/x.yaml"}}}, "clash_meta", ""},
		{taskRecord{Task: model.Task{Input: model.InputSpec{Kind: model.InputNativeYAML, FileName: strings.Repeat("长", 80)}}}, "native_yaml", strings.Repeat("长", 63) + "…"},
	}
	for i, c := range cases {
		kind, label := taskSource(&c.rec)
		if kind != c.kind || label != c.label {
			t.Errorf("case %d: got %q %q, want %q %q", i, kind, label, c.kind, c.label)
		}
	}
}
