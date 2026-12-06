package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"testing"

	"github.com/tideecho/tideecho/internal/model"
)

// v9 -> v10 enables every granted backend for groups whose group policy has
// none enabled while the instance grant has some; every other group is left
// exactly as stored.
func TestMigrateV9ToV10EnablesGrantedBackendsForEmptyGroupPolicy(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.registerBackend("A", model.BackendOnline)
	env.registerBackend("B", model.BackendOnline)
	for _, id := range []string{"-1001", "-1002", "-1003", "-1004"} {
		if _, err := env.ctrl.AllocateGroup(ctx, "root", GroupAllocation{ID: id, Name: "G" + id, Enabled: true, Backends: []string{"A", "B"}, Limits: GroupLimits{-1, -1, -1}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := env.ctrl.Close(); err != nil {
		t.Fatal(err)
	}
	env.ctrl = nil

	raw, err := sql.Open("sqlite", env.path)
	if err != nil {
		t.Fatal(err)
	}
	// Recreate the stored v9 shapes:
	//   -1001 granted A,B with an empty group policy (the reported failure);
	//   -1002 granted A,B with only A enabled (group admin choice, untouched);
	//   -1003 no grant backends and an empty policy (untouched);
	//   -1004 granted A,B with a null policy backend list plus other fields.
	fixtures := map[string][2]string{
		"-1001": {`{"id":"-1001","name":"G","enabled":true,"backends":["B","A"],"limits":{"tasks":-1,"upload_bytes":-1,"download_bytes":-1}}`,
			`{"enabled":true,"backends":[],"limits":{"tasks":5,"upload_bytes":-1,"download_bytes":-1},"listed_only":false,"private_details":false}`},
		"-1002": {`{"id":"-1002","name":"G","enabled":true,"backends":["A","B"],"limits":{"tasks":-1,"upload_bytes":-1,"download_bytes":-1}}`,
			`{"enabled":true,"backends":["A"],"limits":{"tasks":-1,"upload_bytes":-1,"download_bytes":-1},"listed_only":false,"private_details":false}`},
		"-1003": {`{"id":"-1003","name":"G","enabled":true,"backends":[],"limits":{"tasks":-1,"upload_bytes":-1,"download_bytes":-1}}`,
			`{"enabled":true,"backends":[],"limits":{"tasks":-1,"upload_bytes":-1,"download_bytes":-1},"listed_only":false,"private_details":false}`},
		"-1004": {`{"id":"-1004","name":"G","enabled":true,"backends":["A","B"],"limits":{"tasks":-1,"upload_bytes":-1,"download_bytes":-1},"max_concurrency":2}`,
			`{"enabled":false,"backends":null,"limits":{"tasks":3,"upload_bytes":10,"download_bytes":20},"max_concurrency":1,"listed_only":true,"telegram_users":["42"],"private_details":true}`},
	}
	for id, f := range fixtures {
		if _, err := raw.Exec("UPDATE group_grants SET allocation=?, policy=? WHERE group_id=?", f[0], f[1], id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := raw.Exec("DELETE FROM migration_history WHERE version >= 10; PRAGMA user_version = 9;"); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	ctrl := env.reopen(false)
	db := ctrl.store.db
	if v := schemaVersion(t, db); v != 10 || currentSchemaVersion != 10 {
		t.Fatalf("schema version after upgrade = %d, want 10", v)
	}
	var history int
	if err := db.QueryRow("SELECT count(*) FROM migration_history WHERE version=10").Scan(&history); err != nil || history != 1 {
		t.Fatalf("migration_history v10 count=%d err=%v", history, err)
	}

	group := func(id string) Group {
		t.Helper()
		g, err := ctrl.Group(ctx, id)
		if err != nil {
			t.Fatalf("group %s: %v", id, err)
		}
		return g
	}
	if g := group("-1001"); !slices.Equal(g.Policy.Backends, []string{"A", "B"}) || g.Policy.Limits.Tasks != 5 || !g.Policy.Enabled {
		t.Fatalf("empty policy must enable all granted backends, keep the rest: %+v", g.Policy)
	}
	if g := group("-1002"); !slices.Equal(g.Policy.Backends, []string{"A"}) {
		t.Fatalf("partially enabled policy must be untouched: %+v", g.Policy)
	}
	if g := group("-1003"); len(g.Policy.Backends) != 0 {
		t.Fatalf("group without granted backends must be untouched: %+v", g.Policy)
	}
	g := group("-1004")
	want := GroupPolicy{Enabled: false, Backends: []string{"A", "B"}, Limits: GroupLimits{3, 10, 20}, MaxConcurrency: 1, ListedOnly: true, TelegramUsers: []string{"42"}, PrivateDetails: true}
	gotJSON, _ := json.Marshal(g.Policy)
	wantJSON, _ := json.Marshal(want)
	if string(gotJSON) != string(wantJSON) {
		t.Fatalf("null policy backends repaired with other fields kept:\n got %s\nwant %s", gotJSON, wantJSON)
	}
	// The other stored policies are byte-identical to the v9 rows.
	for _, id := range []string{"-1002", "-1003"} {
		var stored string
		if err := db.QueryRow("SELECT policy FROM group_grants WHERE group_id=?", id).Scan(&stored); err != nil || stored != fixtures[id][1] {
			t.Fatalf("group %s policy rewritten: %s err=%v", id, stored, err)
		}
	}
}
