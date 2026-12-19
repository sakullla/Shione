package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/model"
)

func TestAdminBackendsDiagnosticSummary(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")

	env.registerBackend("b1", model.BackendOnline)
	env.registerBackend("b2", model.BackendOnline)
	env.registerBackend("b3", model.BackendOnline)
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID:      "b4",
		Name:    "Remote B4",
		Kind:    model.BackendRemote,
		Address: "https://probe-internal.example:9443/secret-path",
		State:   model.BackendOnline,
		BaseURL: "https://probe-internal.example:9443/secret-path",
		Token:   "super-secret-probe-token-1234",
	}); err != nil {
		t.Fatalf("register b4: %v", err)
	}

	p1 := diagnostics.Policy{
		Enabled:     true,
		Entries:     []string{"192.0.2.7", "192.0.2.8"},
		Probe:       "west",
		Target:      "test",
		ExitAddress: "203.0.113.11",
		Family:      4,
		Protocol:    "icmp",
		Rounds:      4,
		Hops:        16,
		Timeout:     8,
		MaxNodes:    5,
		Parallel:    2,
	}
	if err := env.ctrl.saveSettingJSON(ctx, "root", "diagnostic:b1", "settings.diagnostics", p1); err != nil {
		t.Fatal(err)
	}
	p3 := p1
	if err := env.ctrl.saveSettingJSON(ctx, "root", "diagnostic:b3", "settings.diagnostics", p3); err != nil {
		t.Fatal(err)
	}
	p4 := diagnostics.Policy{
		Enabled:     true,
		Entries:     []string{"2001:db8::1"},
		Probe:       "east",
		Target:      "https-target",
		ExitAddress: "2001:db8::2",
		Family:      6,
		Protocol:    "tcp",
		Port:        443,
		Rounds:      6,
		Hops:        24,
		Timeout:     10,
		MaxNodes:    12,
		Parallel:    2,
	}
	if err := env.ctrl.saveSettingJSON(ctx, "root", "diagnostic:b4", "settings.diagnostics", p4); err != nil {
		t.Fatal(err)
	}

	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	// Disable b3 through the admin settings API so it must no longer report an enabled summary.
	status, body := apiDo(t, api.URL, http.MethodPut, "/v1/admin/settings/diagnostics/b3", "root", map[string]any{
		"enabled": false,
	})
	if status != http.StatusOK {
		t.Fatalf("disable b3 diagnostics: status=%d body=%s", status, body)
	}

	// Non-admin is forbidden from listing admin backends.
	if st, _ := apiDo(t, api.URL, http.MethodGet, "/v1/admin/backends", "alice", nil); st != http.StatusForbidden {
		t.Fatalf("non-admin GET /v1/admin/backends status = %d, want 403", st)
	}

	status, body = apiDo(t, api.URL, http.MethodGet, "/v1/admin/backends", "root", nil)
	if status != http.StatusOK {
		t.Fatalf("GET /v1/admin/backends status=%d body=%s", status, body)
	}

	var resp struct {
		Backends []AdminBackendDetail `json:"backends"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		t.Fatalf("unmarshal admin backends: %v", err)
	}
	byID := make(map[string]AdminBackendDetail, len(resp.Backends))
	for _, b := range resp.Backends {
		byID[b.ID] = b
	}

	b1, ok := byID["b1"]
	if !ok || b1.DiagnosticSummary == nil {
		t.Fatalf("b1 missing diagnostic_summary: %+v", b1)
	}
	want1 := AdminDiagnosticSummary{
		Enabled:    true,
		EntryCount: 2,
		Probe:      "west",
		Target:     "test",
		Family:     4,
		Protocol:   "icmp",
		Port:       0,
		MaxNodes:   5,
	}
	if *b1.DiagnosticSummary != want1 {
		t.Fatalf("b1 diagnostic_summary = %+v, want %+v", *b1.DiagnosticSummary, want1)
	}

	if b2, ok := byID["b2"]; !ok || b2.DiagnosticSummary != nil {
		t.Fatalf("b2 should have nil diagnostic_summary: %+v", b2)
	}
	if b3, ok := byID["b3"]; !ok || b3.DiagnosticSummary != nil {
		t.Fatalf("b3 disabled should have nil diagnostic_summary: %+v", b3)
	}

	b4, ok := byID["b4"]
	if !ok || b4.DiagnosticSummary == nil {
		t.Fatalf("b4 missing diagnostic_summary: %+v", b4)
	}
	want4 := AdminDiagnosticSummary{
		Enabled:    true,
		EntryCount: 1,
		Probe:      "east",
		Target:     "https-target",
		Family:     6,
		Protocol:   "tcp",
		Port:       443,
		MaxNodes:   12,
	}
	if *b4.DiagnosticSummary != want4 {
		t.Fatalf("b4 diagnostic_summary = %+v, want %+v", *b4.DiagnosticSummary, want4)
	}

	// Verify diagnostic_summary JSON contains only expected metadata and never leaks
	// probe tokens, internal URLs, or authorized entry IP addresses.
	var rawResp struct {
		Backends []struct {
			ID                string          `json:"id"`
			DiagnosticSummary json.RawMessage `json:"diagnostic_summary"`
		} `json:"backends"`
	}
	if err := json.Unmarshal(body, &rawResp); err != nil {
		t.Fatal(err)
	}
	for _, row := range rawResp.Backends {
		if len(row.DiagnosticSummary) == 0 {
			continue
		}
		summaryJSON := string(row.DiagnosticSummary)
		for _, forbidden := range []string{
			"192.0.2.7",
			"192.0.2.8",
			"2001:db8::1",
			"super-secret-probe-token-1234",
			"probe-internal.example",
			"entries",
			"token",
			"url",
		} {
			if strings.Contains(summaryJSON, forbidden) {
				t.Fatalf("backend %s diagnostic_summary leaked %q: %s", row.ID, forbidden, summaryJSON)
			}
		}
	}
}
