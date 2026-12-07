package control

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/model"
)

// GET /v1/groups/{id}/policy returns allocated_backends: real names and
// states for a group administrator without personal testing rights (also for
// allocated backends the group has not enabled), hidden backends only as
// id+enabled+hidden to anyone but an instance administrator, and nothing to a
// normal member.
func TestGroupManageAllocatedBackends(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.registerBackend("A", model.BackendOnline)
	env.registerBackend("OFF", model.BackendOffline)
	hidden := true
	in := localBackendInput("SECRETNODE")
	in.Hidden = &hidden
	if _, err := env.ctrl.RegisterBackend(ctx, "root", in); err != nil {
		t.Fatal(err)
	}
	c := env.ctrl
	// "111" is an instance administrator who is a group member, "103" a group
	// administrator without any personal grant, "101" a normal member.
	if _, err := c.CreateUser(ctx, "root", UserInput{ID: "111", Role: RoleAdmin}); err != nil {
		t.Fatal(err)
	}
	c.SetGroupMemberVerifier(func(_ context.Context, _ string, tg string) (GroupMembership, error) {
		return GroupMembership{Member: true, Admin: tg == "103"}, nil
	})
	const gid = "-2301"
	if _, err := c.AllocateGroup(ctx, "root", GroupAllocation{ID: gid, Name: "G", Enabled: true, Backends: []string{"A", "OFF", "SECRETNODE"}, Limits: GroupLimits{-1, -1, -1}}); err != nil {
		t.Fatal(err)
	}
	// The group admin enables only the hidden backend.
	if _, err := c.ConfigureGroup(ctx, "103", gid, GroupPolicy{Enabled: true, Backends: []string{"SECRETNODE"}, Limits: GroupLimits{-1, -1, -1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Backends(ctx, "103"); err == nil {
		t.Fatal("103 must not have personal testing rights in this test")
	}

	api := NewServer(c, HeaderAuthenticator()).Handler()
	get := func(actor string) (*GroupManageView, string, int) {
		t.Helper()
		w := doAuthedJSON(t, api, actor, http.MethodGet, "/v1/groups/"+gid+"/policy", "")
		if w.Code != http.StatusOK {
			return nil, w.Body.String(), w.Code
		}
		var v GroupManageView
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return &v, w.Body.String(), w.Code
	}
	byID := func(v *GroupManageView) map[string]AllocatedBackend {
		m := map[string]AllocatedBackend{}
		for _, b := range v.AllocatedBackends {
			m[b.ID] = b
		}
		return m
	}

	// Group administrator: real names and states, hidden backend neutral.
	v, body, code := get("103")
	if v == nil {
		t.Fatalf("group admin: %d %s", code, body)
	}
	if v.ID != gid || len(v.Policy.Backends) != 1 || len(v.Backends) != 3 {
		t.Fatalf("group admin keeps the group payload: %s", body)
	}
	got := byID(v)
	if b := got["A"]; b.Name != "A" || b.State != model.BackendOnline || b.Enabled || b.Hidden {
		t.Fatalf("A for group admin: %+v", b)
	}
	if b := got["OFF"]; b.Name != "OFF" || b.State != model.BackendOffline || b.Enabled {
		t.Fatalf("OFF for group admin: %+v", b)
	}
	if b := got["SECRETNODE"]; b.Name != "" || b.State != "" || !b.Enabled || !b.Hidden {
		t.Fatalf("hidden backend for group admin: %+v", b)
	}
	var raw struct {
		AllocatedBackends []map[string]any `json:"allocated_backends"`
	}
	if err := json.Unmarshal([]byte(body), &raw); err != nil {
		t.Fatal(err)
	}
	for _, b := range raw.AllocatedBackends {
		if b["id"] == "SECRETNODE" {
			if _, ok := b["name"]; ok {
				t.Fatalf("hidden name field present: %v", b)
			}
			if _, ok := b["state"]; ok {
				t.Fatalf("hidden state field present: %v", b)
			}
		}
	}

	// Saving a new selection changes enabled.
	if _, err := c.ConfigureGroup(ctx, "103", gid, GroupPolicy{Enabled: true, Backends: []string{"A", "SECRETNODE"}, Limits: GroupLimits{-1, -1, -1}}); err != nil {
		t.Fatal(err)
	}
	v, body, _ = get("103")
	got = byID(v)
	if !got["A"].Enabled || got["OFF"].Enabled || !got["SECRETNODE"].Enabled {
		t.Fatalf("enabled after save: %s", body)
	}

	// Normal member: refused.
	if v, body, code = get("101"); v != nil || code != http.StatusForbidden {
		t.Fatalf("member must not read the policy: %d %s", code, body)
	}
	if strings.Contains(body, "SECRETNODE") || strings.Contains(body, "allocated_backends") {
		t.Fatalf("member response leaks: %s", body)
	}

	// Instance administrator: hidden backend with name and state.
	for _, actor := range []string{"root", "111"} {
		v, body, code = get(actor)
		if v == nil {
			t.Fatalf("instance admin %s: %d %s", actor, code, body)
		}
		if b := byID(v)["SECRETNODE"]; b.Name != "SECRETNODE" || b.State != model.BackendOnline || !b.Hidden || !b.Enabled {
			t.Fatalf("hidden backend for instance admin %s: %+v", actor, b)
		}
	}
}

// A deleted allocated backend yields only its ID, and an empty allocation an
// empty list rather than null.
func TestGroupManageMissingAndEmpty(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.registerBackend("A", model.BackendOnline)
	c := env.ctrl
	if _, err := c.AllocateGroup(ctx, "root", GroupAllocation{ID: "-2302", Name: "G", Enabled: true, Limits: GroupLimits{-1, -1, -1}}); err != nil {
		t.Fatal(err)
	}
	v, err := c.GroupManage(ctx, "root", "-2302")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(v)
	if !strings.Contains(string(body), `"allocated_backends":[]`) {
		t.Fatalf("empty allocation: %s", body)
	}
	if _, err := c.AllocateGroup(ctx, "root", GroupAllocation{ID: "-2303", Name: "G", Enabled: true, Backends: []string{"A"}, Limits: GroupLimits{-1, -1, -1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.store.db.Exec("DELETE FROM backends WHERE id='A'"); err != nil {
		t.Fatal(err)
	}
	v, err = c.GroupManage(ctx, "root", "-2303")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.AllocatedBackends) != 1 || v.AllocatedBackends[0].ID != "A" || v.AllocatedBackends[0].Name != "" || !v.AllocatedBackends[0].Enabled {
		t.Fatalf("missing backend: %+v", v.AllocatedBackends)
	}
}

func TestGroupPolicyDirectImageAndPrivateDetailsMutualExclusion(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.registerBackend("A", model.BackendOnline)
	c := env.ctrl
	const gid = "-2304"
	if _, err := c.AllocateGroup(ctx, "root", GroupAllocation{
		ID: gid, Name: "G", Enabled: true, Backends: []string{"A"}, Limits: GroupLimits{-1, -1, -1},
	}); err != nil {
		t.Fatal(err)
	}

	// Default: DirectImage is nil, DefaultDirectImage reflects !DisableAutoReport (true).
	v, err := c.GroupManage(ctx, "root", gid)
	if err != nil {
		t.Fatal(err)
	}
	if v.Policy.DirectImage != nil || v.Policy.DirectImageEnabled() || v.Policy.DirectImageDisabled() {
		t.Fatalf("unexpected initial DirectImage: %+v", v.Policy)
	}
	if !v.DefaultDirectImage {
		t.Fatalf("DefaultDirectImage = false, want true when DisableAutoReport is false")
	}

	// Explicitly enable DirectImage.
	trVal := true
	updated, err := c.ConfigureGroup(ctx, "root", gid, GroupPolicy{
		Enabled:     true,
		Backends:    []string{"A"},
		Limits:      GroupLimits{-1, -1, -1},
		DirectImage: &trVal,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !updated.Policy.DirectImageEnabled() || updated.Policy.DirectImageDisabled() {
		t.Fatalf("DirectImageEnabled = false after enabling: %+v", updated.Policy)
	}

	// Re-allocating preserves DirectImage.
	reallocated, err := c.AllocateGroup(ctx, "root", GroupAllocation{
		ID: gid, Name: "G2", Enabled: true, Backends: []string{"A"}, Limits: GroupLimits{-1, -1, -1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reallocated.Policy.DirectImageEnabled() {
		t.Fatalf("AllocateGroup lost DirectImage: %+v", reallocated.Policy)
	}

	// PrivateDetails=true forces DirectImage=false even if caller sends DirectImage=true.
	bothTrue, err := c.ConfigureGroup(ctx, "root", gid, GroupPolicy{
		Enabled:        true,
		Backends:       []string{"A"},
		Limits:         GroupLimits{-1, -1, -1},
		PrivateDetails: true,
		DirectImage:    &trVal,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !bothTrue.Policy.PrivateDetails || bothTrue.Policy.DirectImageEnabled() || !bothTrue.Policy.DirectImageDisabled() {
		t.Fatalf("PrivateDetails must force DirectImage=false: %+v", bothTrue.Policy)
	}

	// Explicitly disable DirectImage with PrivateDetails=false.
	flVal := false
	disabled, err := c.ConfigureGroup(ctx, "root", gid, GroupPolicy{
		Enabled:        true,
		Backends:       []string{"A"},
		Limits:         GroupLimits{-1, -1, -1},
		PrivateDetails: false,
		DirectImage:    &flVal,
	})
	if err != nil {
		t.Fatal(err)
	}
	if disabled.Policy.DirectImageEnabled() || !disabled.Policy.DirectImageDisabled() {
		t.Fatalf("DirectImageDisabled = false after disabling: %+v", disabled.Policy)
	}

	// Saving global Telegram DisableAutoReport=true flips DefaultDirectImage to false.
	if _, err := c.SaveTelegram(ctx, "root", TelegramSettings{DisableAutoReport: true}); err != nil {
		t.Fatal(err)
	}
	v2, err := c.GroupManage(ctx, "root", gid)
	if err != nil {
		t.Fatal(err)
	}
	if v2.DefaultDirectImage {
		t.Fatalf("DefaultDirectImage = true, want false when DisableAutoReport is true")
	}
}
