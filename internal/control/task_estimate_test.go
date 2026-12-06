package control

import (
	"encoding/json"
	"testing"
)

// StatusView exposes the read-only sum of the per-backend estimates frozen in
// task_budget.caps: a single backend, several backends summed, and nil (and an
// absent JSON key) when the task has no budget estimate.
func TestStatusViewEstimateSumsBackendBudgets(t *testing.T) {
	f := newQuotaFixture(t)

	single, err := f.download("alice", "A")
	if err != nil {
		t.Fatal(err)
	}
	view, err := f.c.StatusView(f.ctx, "alice", single.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Estimate == nil || *view.Estimate != (GroupLimits{Tasks: 1, UploadBytes: 0, DownloadBytes: 8}) {
		t.Fatalf("single backend estimate %+v", view.Estimate)
	}

	multi, err := f.download("alice", "A", "B")
	if err != nil {
		t.Fatal(err)
	}
	view, err = f.c.StatusView(f.ctx, "alice", multi.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if view.Estimate == nil || *view.Estimate != (GroupLimits{Tasks: 2, UploadBytes: 0, DownloadBytes: 16}) {
		t.Fatalf("multi backend estimate %+v", view.Estimate)
	}
	// The per-backend sum matches the stored caps exactly.
	var raw string
	if err := f.c.store.db.QueryRow("SELECT caps FROM task_budget WHERE task_id=?", multi.TaskID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	caps := map[string]backendBudget{}
	if err := json.Unmarshal([]byte(raw), &caps); err != nil {
		t.Fatal(err)
	}
	var want GroupLimits
	for _, b := range caps {
		want.Tasks += b.Estimate.Tasks
		want.UploadBytes += b.Estimate.UploadBytes
		want.DownloadBytes += b.Estimate.DownloadBytes
	}
	if *view.Estimate != want {
		t.Fatalf("estimate %+v, caps sum %+v", *view.Estimate, want)
	}

	// A budget confirmed before backend estimates existed has none.
	if _, err := f.c.store.db.Exec(`UPDATE task_budget SET caps='{"A":{"download_bytes":2}}' WHERE task_id=?`, single.TaskID); err != nil {
		t.Fatal(err)
	}
	if view, err = f.c.StatusView(f.ctx, "alice", single.TaskID); err != nil || view.Estimate != nil {
		t.Fatalf("legacy budget estimate %+v err=%v", view.Estimate, err)
	}
	// No budget row at all.
	if _, err := f.c.store.db.Exec(`DELETE FROM task_budget WHERE task_id=?`, single.TaskID); err != nil {
		t.Fatal(err)
	}
	view, err = f.c.StatusView(f.ctx, "alice", single.TaskID)
	if err != nil || view.Estimate != nil {
		t.Fatalf("no budget estimate %+v err=%v", view.Estimate, err)
	}
	body, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(body, &keys); err != nil {
		t.Fatal(err)
	}
	if _, ok := keys["estimate"]; ok {
		t.Fatalf("estimate must be omitted without a budget: %s", body)
	}
}
