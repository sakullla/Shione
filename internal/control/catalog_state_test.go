package control

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/model"
)

func catalogState(t *testing.T, c *Controller, actor, group string) CatalogView {
	t.Helper()
	v, err := c.Catalog(context.Background(), actor, group, nil)
	if err != nil {
		t.Fatalf("catalog %s@%q: %v", actor, group, err)
	}
	return v
}

// Catalog explains why a space has no usable backend: unallocated, not enabled
// in the group (including when only hidden backends are enabled for a normal
// member, without naming them), all offline, or ok.
func TestCatalogBackendStateReasons(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("A", model.BackendOnline)
	env.registerBackend("OFF", model.BackendOffline)
	hidden := true
	in := localBackendInput("SECRETNODE")
	in.Hidden = &hidden
	if _, err := env.ctrl.RegisterBackend(ctx, "root", in); err != nil {
		t.Fatal(err)
	}
	c := env.ctrl
	c.SetGroupMemberVerifier(func(context.Context, string, string) (GroupMembership, error) {
		return GroupMembership{Member: true}, nil
	})
	allocate := func(id string, backends ...string) {
		t.Helper()
		if _, err := c.AllocateGroup(ctx, "root", GroupAllocation{ID: id, Name: "G", Enabled: true, Backends: backends, Limits: GroupLimits{-1, -1, -1}}); err != nil {
			t.Fatal(err)
		}
	}
	configure := func(id string, backends ...string) {
		t.Helper()
		if _, err := c.ConfigureGroup(ctx, "root", id, GroupPolicy{Enabled: true, Backends: backends, Limits: GroupLimits{-1, -1, -1}}); err != nil {
			t.Fatal(err)
		}
	}

	allocate("-2001")
	if v := catalogState(t, c, "101", "-2001"); v.BackendState != CatalogBackendsUnallocated {
		t.Fatalf("no grant: %q", v.BackendState)
	}

	allocate("-2002", "A")
	configure("-2002")
	if v := catalogState(t, c, "101", "-2002"); v.BackendState != CatalogBackendsNotEnabled {
		t.Fatalf("granted but not enabled: %q", v.BackendState)
	}

	allocate("-2003", "OFF")
	if v := catalogState(t, c, "101", "-2003"); v.BackendState != CatalogBackendsOffline {
		t.Fatalf("enabled but offline: %q", v.BackendState)
	}

	allocate("-2004", "A", "OFF")
	if v := catalogState(t, c, "101", "-2004"); v.BackendState != CatalogBackendsOK {
		t.Fatalf("one online: %q", v.BackendState)
	}

	// Only a hidden backend is enabled: a normal member sees "not enabled"
	// and the hidden backend never appears in the payload.
	allocate("-2005", "SECRETNODE")
	v := catalogState(t, c, "101", "-2005")
	if v.BackendState != CatalogBackendsNotEnabled {
		t.Fatalf("hidden-only for a member: %q", v.BackendState)
	}
	body, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "SECRETNODE") {
		t.Fatalf("hidden backend leaked: %s", body)
	}

	// Personal space: ok with an online backend.
	if v := catalogState(t, c, "alice", ""); v.BackendState != CatalogBackendsOK {
		t.Fatalf("personal online: %q", v.BackendState)
	}
}

// A personal space reports only offline or ok.
func TestCatalogBackendStatePersonalOffline(t *testing.T) {
	env := newTestEnv(t, false)
	env.setupUsers("alice")
	env.registerBackend("OFF", model.BackendOffline)
	if v := catalogState(t, env.ctrl, "alice", ""); v.BackendState != CatalogBackendsOffline {
		t.Fatalf("personal all offline: %q", v.BackendState)
	}
	env2 := newTestEnv(t, false)
	env2.setupUsers("alice")
	if v := catalogState(t, env2.ctrl, "alice", ""); v.BackendState != CatalogBackendsOffline {
		t.Fatalf("personal without backends: %q", v.BackendState)
	}
}

// A group space whose policy enables nothing serializes every list field as []
// (never null), including every quick preset's items, so clients can iterate
// them without guards.
func TestCatalogEmptyGroupListsAreEmptyArrays(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.registerBackend("A", model.BackendOnline)
	c := env.ctrl
	c.SetGroupMemberVerifier(func(context.Context, string, string) (GroupMembership, error) {
		return GroupMembership{Member: true}, nil
	})
	if _, err := c.AllocateGroup(ctx, "root", GroupAllocation{ID: "-2101", Name: "G", Enabled: true, Backends: []string{"A"}, Limits: GroupLimits{-1, -1, -1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ConfigureGroup(ctx, "root", "-2101", GroupPolicy{Enabled: true, Limits: GroupLimits{-1, -1, -1}}); err != nil {
		t.Fatal(err)
	}
	v := catalogState(t, c, "101", "-2101")
	body, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Backends        json.RawMessage `json:"backends"`
		DefaultBackends json.RawMessage `json:"default_backends"`
		Items           json.RawMessage `json:"items"`
		Rules           json.RawMessage `json:"rules"`
		QuickPresets    []struct {
			ID    string          `json:"id"`
			Items json.RawMessage `json:"items"`
		} `json:"quick_presets"`
		BackendState string `json:"backend_state"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		t.Fatal(err)
	}
	for name, field := range map[string]json.RawMessage{"backends": raw.Backends, "default_backends": raw.DefaultBackends, "items": raw.Items, "rules": raw.Rules} {
		if string(field) != "[]" {
			t.Fatalf("%s = %s, want []", name, field)
		}
	}
	if len(raw.QuickPresets) == 0 {
		t.Fatalf("quick presets missing: %s", body)
	}
	for _, p := range raw.QuickPresets {
		if string(p.Items) != "[]" {
			t.Fatalf("quick preset %s items = %s, want []", p.ID, p.Items)
		}
	}
	if raw.BackendState != string(CatalogBackendsNotEnabled) {
		t.Fatalf("backend_state = %q", raw.BackendState)
	}
}
