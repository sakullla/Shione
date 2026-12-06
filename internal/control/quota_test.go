package control

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

type quotaFixture struct {
	env *testEnv
	c   *Controller
	ctx context.Context
	cap model.PayloadBytes
}

func newQuotaFixture(t *testing.T) *quotaFixture {
	env := newTestEnv(t, false)
	env.setupUsers("alice", "bob")
	for _, id := range []string{"A", "B"} {
		env.registerBackend(id, model.BackendOnline)
		env.executors[id] = &meteredStub{}
	}
	setMaxBackends(t, env.ctrl, 2)
	return &quotaFixture{env: env, c: env.ctrl, ctx: context.Background(), cap: model.PayloadBytes{DownloadBytes: 2}}
}

// download submits a metered download over 4 nodes: 8 bytes per backend.
func (f *quotaFixture) download(actor string, backends ...string) (model.TaskStatus, error) {
	return f.c.Submit(f.ctx, actor, SubmitRequest{Input: yamlInput(), Items: []string{engine.ItemDownload}, Backends: backends, PerNodeLimit: &f.cap})
}

func (f *quotaFixture) ping(actor string, backends ...string) (model.TaskStatus, error) {
	return f.c.Submit(f.ctx, actor, SubmitRequest{Input: yamlInput(), Items: []string{engine.ItemTCPPing}, Backends: backends})
}

func (f *quotaFixture) setQuota(t *testing.T, scope, backend string, l GroupLimits) {
	t.Helper()
	if _, err := f.c.SetQuota(f.ctx, "root", QuotaInput{Scope: scope, BackendID: backend, Limits: l}); err != nil {
		t.Fatalf("set quota %s@%s: %v", scope, backend, err)
	}
}

func quotaDetails(t *testing.T, err error) QuotaExceeded {
	t.Helper()
	var re *RequestError
	if !errors.As(err, &re) || re.Code != CodeQuotaExceeded {
		t.Fatalf("want quota_exceeded, got %v", err)
	}
	d, ok := re.Details.(QuotaExceeded)
	if !ok {
		t.Fatalf("details %T", re.Details)
	}
	return d
}

func backendRow(t *testing.T, u UsageView, id string) BackendQuotaView {
	t.Helper()
	for _, b := range u.Backends {
		if b.ID == id {
			return b
		}
	}
	t.Fatalf("backend %s missing from %+v", id, u.Backends)
	return BackendQuotaView{}
}

func TestBackendTotalQuotaIsolatesBackendsAndSurvivesCleanup(t *testing.T) {
	f := newQuotaFixture(t)
	f.setQuota(t, "*", "A", GroupLimits{Tasks: -1, UploadBytes: -1, DownloadBytes: 10})
	first, err := f.download("alice", "A")
	if err != nil {
		t.Fatal(err)
	}
	if err = f.c.DispatchTask(f.ctx, first.TaskID); err != nil {
		t.Fatal(err)
	}
	_, err = f.download("bob", "A")
	d := quotaDetails(t, err)
	if d != (QuotaExceeded{LimitKind: QuotaLimitBackend, BackendID: "A", BackendName: "A", Resource: QuotaResourceDownload, Remaining: 3}) {
		t.Fatalf("details %+v", d)
	}
	if _, err = f.download("bob", "B"); err != nil {
		t.Fatalf("backend B affected: %v", err)
	}
	admin, err := f.c.Usage(f.ctx, "root", "")
	if err != nil || !admin.Editable {
		t.Fatalf("admin usage %+v %v", admin, err)
	}
	a := backendRow(t, admin, "A")
	if a.TotalLimits == nil || a.TotalUsed == nil || a.TotalUsed.DownloadBytes != 7 || a.TotalUsed.Tasks != 1 || a.TotalRemaining.DownloadBytes != 3 {
		t.Fatalf("admin backend view %+v", a)
	}
	bob, err := f.c.Usage(f.ctx, "bob", "")
	if err != nil || bob.Editable {
		t.Fatalf("bob usage %+v %v", bob, err)
	}
	if v := backendRow(t, bob, "A"); v.TotalLimits != nil || v.TotalUsed != nil || v.Remaining.DownloadBytes != 3 || v.ScopeUsed != (GroupLimits{}) {
		t.Fatalf("member sees totals or wrong remaining %+v", v)
	}
	if v := backendRow(t, bob, "B"); v.ScopeReserved != (GroupLimits{Tasks: 1, DownloadBytes: 8}) {
		t.Fatalf("bob B %+v", v)
	}

	// Cleaning up the task keeps both the space and the backend counters.
	spaceBefore, _ := f.c.Usage(f.ctx, "alice", "")
	if err = f.c.DeleteTask(f.ctx, "alice", first.TaskID); err != nil {
		t.Fatal(err)
	}
	spaceAfter, _ := f.c.Usage(f.ctx, "alice", "")
	if spaceAfter.Used != spaceBefore.Used || spaceAfter.Used != (GroupLimits{Tasks: 1, DownloadBytes: 7}) {
		t.Fatalf("space usage changed by cleanup %+v -> %+v", spaceBefore.Used, spaceAfter.Used)
	}
	if backendRow(t, spaceAfter, "A").ScopeUsed != backendRow(t, spaceBefore, "A").ScopeUsed {
		t.Fatalf("space×backend usage changed by cleanup")
	}
	adminAfter, _ := f.c.Usage(f.ctx, "root", "")
	if got := backendRow(t, adminAfter, "A"); *got.TotalUsed != *a.TotalUsed {
		t.Fatalf("backend total changed by cleanup %+v -> %+v", *a.TotalUsed, *got.TotalUsed)
	}
	if _, err = f.download("bob", "A"); !IsCode(err, CodeQuotaExceeded) {
		t.Fatalf("archived usage no longer counted: %v", err)
	}

	// Deleting the backend removes its quota rows.
	f.setQuota(t, "u:bob", "A", GroupLimits{Tasks: 3, UploadBytes: -1, DownloadBytes: -1})
	if err = f.c.DeleteBackend(f.ctx, "root", "A"); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err = f.c.store.db.QueryRow("SELECT count(*) FROM backend_quota WHERE backend_id='A'").Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("quota rows after delete %d %v", rows, err)
	}
}

func TestScopeBackendAndScopeQuotaDetails(t *testing.T) {
	f := newQuotaFixture(t)
	f.setQuota(t, "u:alice", "A", GroupLimits{Tasks: 1, UploadBytes: -1, DownloadBytes: -1})
	if _, err := f.ping("alice", "A"); err != nil {
		t.Fatal(err)
	}
	_, err := f.ping("alice", "A")
	if d := quotaDetails(t, err); d != (QuotaExceeded{LimitKind: QuotaLimitScopeBackend, BackendID: "A", BackendName: "A", Resource: QuotaResourceTasks, Remaining: 0}) {
		t.Fatalf("details %+v", d)
	}
	if _, err = f.ping("bob", "A"); err != nil {
		t.Fatalf("another space affected: %v", err)
	}
	if _, err = f.ping("alice", "B"); err != nil {
		t.Fatal(err)
	}
	// The space quota still refuses first and keeps its message text.
	f.setQuota(t, "u:alice", "", GroupLimits{Tasks: 2, UploadBytes: -1, DownloadBytes: -1})
	_, err = f.ping("alice", "B")
	if d := quotaDetails(t, err); d != (QuotaExceeded{LimitKind: QuotaLimitScope, Resource: QuotaResourceTasks, Remaining: 0}) || err.Error() != "insufficient remaining quota for this scope" {
		t.Fatalf("scope details %+v %q", d, err.Error())
	}
	if l, err := f.c.PersonalLimits(f.ctx, "root", "alice"); err != nil || l != (GroupLimits{Tasks: 2, UploadBytes: -1, DownloadBytes: -1}) {
		t.Fatalf("personal limits %+v %v", l, err)
	}

	// Group quotas: the overall value updates allocation and policy; a
	// space-by-backend download quota requires metering and refuses overuse.
	group := "-100777"
	if _, err = f.c.AllocateGroup(f.ctx, "root", GroupAllocation{ID: group, Name: "G", Enabled: true, Backends: []string{"A", "B"}, Limits: GroupLimits{-1, -1, -1}}); err != nil {
		t.Fatal(err)
	}
	f.setQuota(t, "g:"+group, "", GroupLimits{Tasks: 5, UploadBytes: -1, DownloadBytes: -1})
	g, err := f.c.Group(f.ctx, group)
	if err != nil || g.Limits.Tasks != 5 || g.Policy.Limits.Tasks != 5 {
		t.Fatalf("group quota %+v %v", g, err)
	}
	f.setQuota(t, "g:"+group, "B", GroupLimits{Tasks: -1, UploadBytes: -1, DownloadBytes: 4})
	var n int
	if err = f.c.store.db.QueryRow("SELECT count(*) FROM backend_quota WHERE scope=? AND backend_id='B' AND down=4", "g:"+group).Scan(&n); err != nil || n != 1 {
		t.Fatalf("group backend quota row %d %v", n, err)
	}
	// Writing all -1 removes the row (unlimited).
	f.setQuota(t, "g:"+group, "B", GroupLimits{-1, -1, -1})
	if err = f.c.store.db.QueryRow("SELECT count(*) FROM backend_quota WHERE scope=?", "g:"+group).Scan(&n); err != nil || n != 0 {
		t.Fatalf("unlimited row kept %d %v", n, err)
	}
	for _, bad := range []QuotaInput{
		{Scope: "*", Limits: GroupLimits{1, -1, -1}},
		{Scope: "u:alice", BackendID: "A", Limits: GroupLimits{-2, -1, -1}},
		{Scope: "u:nobody", BackendID: "A", Limits: GroupLimits{1, -1, -1}},
		{Scope: "u:alice", BackendID: "missing", Limits: GroupLimits{1, -1, -1}},
		{Scope: "x:1", Limits: GroupLimits{1, -1, -1}},
	} {
		if _, err = f.c.SetQuota(f.ctx, "root", bad); !IsCode(err, CodeInvalid) {
			t.Fatalf("accepted %+v: %v", bad, err)
		}
	}
	if _, err = f.c.SetQuota(f.ctx, "alice", QuotaInput{Scope: "*", BackendID: "A", Limits: GroupLimits{1, 1, 1}}); !IsCode(err, CodeForbidden) {
		t.Fatalf("member wrote quota: %v", err)
	}
}

func TestMultiBackendTaskCountsOncePerBackend(t *testing.T) {
	f := newQuotaFixture(t)
	if _, err := f.download("alice", "A", "B"); err != nil {
		t.Fatal(err)
	}
	u, err := f.c.Usage(f.ctx, "alice", "")
	if err != nil || u.Reserved.Tasks != 1 || u.Reserved.DownloadBytes != 16 {
		t.Fatalf("space %+v %v", u, err)
	}
	for _, id := range []string{"A", "B"} {
		if v := backendRow(t, u, id); v.ScopeReserved != (GroupLimits{Tasks: 1, DownloadBytes: 8}) {
			t.Fatalf("%s %+v", id, v)
		}
	}
	f.setQuota(t, "*", "B", GroupLimits{Tasks: 1, UploadBytes: -1, DownloadBytes: -1})
	_, err = f.ping("bob", "A", "B")
	if d := quotaDetails(t, err); d.LimitKind != QuotaLimitBackend || d.BackendID != "B" || d.Resource != QuotaResourceTasks {
		t.Fatalf("details %+v", d)
	}
}

func TestConcurrentSubmissionsNeverExceedBackendQuota(t *testing.T) {
	f := newQuotaFixture(t)
	f.setQuota(t, "*", "A", GroupLimits{Tasks: -1, UploadBytes: -1, DownloadBytes: 16})
	f.setQuota(t, "u:alice", "B", GroupLimits{Tasks: 2, UploadBytes: -1, DownloadBytes: -1})
	type outcome struct{ err error }
	run := func(n int, submit func(i int) error) (ok, denied int) {
		var wg sync.WaitGroup
		out := make(chan outcome, n)
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				out <- outcome{submit(i)}
			}()
		}
		wg.Wait()
		close(out)
		for o := range out {
			switch {
			case o.err == nil:
				ok++
			case IsCode(o.err, CodeQuotaExceeded):
				denied++
			default:
				t.Errorf("unexpected %v", o.err)
			}
		}
		return ok, denied
	}
	users := []string{"alice", "bob"}
	if ok, denied := run(5, func(i int) error { _, e := f.download(users[i%2], "A"); return e }); ok != 2 || denied != 3 {
		t.Fatalf("backend total: %d admitted %d denied", ok, denied)
	}
	if ok, denied := run(5, func(int) error { _, e := f.ping("alice", "B"); return e }); ok != 2 || denied != 3 {
		t.Fatalf("space×backend: %d admitted %d denied", ok, denied)
	}
	admin, _ := f.c.Usage(f.ctx, "root", "")
	a := backendRow(t, admin, "A")
	if a.TotalUsed.DownloadBytes+a.TotalReserved.DownloadBytes > 16 {
		t.Fatalf("over-reserved %+v %+v", *a.TotalUsed, *a.TotalReserved)
	}
	alice, _ := f.c.Usage(f.ctx, "alice", "")
	if b := backendRow(t, alice, "B"); b.ScopeUsed.Tasks+b.ScopeReserved.Tasks > 2 {
		t.Fatalf("over-reserved tasks %+v", b)
	}
}

func TestQuotaHTTPAccessAndValidation(t *testing.T) {
	f := newQuotaFixture(t)
	f.setQuota(t, "*", "A", GroupLimits{Tasks: 0, UploadBytes: -1, DownloadBytes: -1})
	api := httptest.NewServer(NewServer(f.c, HeaderAuthenticator()).Handler())
	defer api.Close()
	call := func(method, path, user, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(method, api.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(UserHeader, user)
		req.Header.Set("Content-Type", "application/json")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		return res.StatusCode, string(raw)
	}
	status, body := call("GET", "/v1/usage", "alice", "")
	if status != 200 || strings.Contains(body, "total_") || !strings.Contains(body, `"backends"`) || !strings.Contains(body, `"editable":false`) {
		t.Fatalf("member usage %d %s", status, body)
	}
	status, body = call("GET", "/v1/usage", "root", "")
	if status != 200 || !strings.Contains(body, `"total_limits"`) || !strings.Contains(body, `"editable":true`) {
		t.Fatalf("admin usage %d %s", status, body)
	}
	valid := `{"scope":"u:alice","backend_id":"B","limits":{"tasks":3,"upload_bytes":-1,"download_bytes":100}}`
	if status, body = call("PUT", "/v1/admin/quota", "alice", valid); status != 403 {
		t.Fatalf("member quota write %d %s", status, body)
	}
	for _, bad := range []string{
		`{"scope":"u:alice","backend_id":"B","limits":{"tasks":-2,"upload_bytes":-1,"download_bytes":-1}}`,
		`{"scope":"u:alice","backend_id":"B","limits":{"tasks":1.5,"upload_bytes":-1,"download_bytes":-1}}`,
	} {
		if status, body = call("PUT", "/v1/admin/quota", "root", bad); status != 400 {
			t.Fatalf("invalid quota %s -> %d %s", bad, status, body)
		}
	}
	if status, body = call("PUT", "/v1/admin/quota", "root", valid); status != 200 {
		t.Fatalf("admin quota write %d %s", status, body)
	}
	if status, body = call("PUT", "/v1/admin/users/alice/limits", "root", `{"tasks":4,"upload_bytes":-1,"download_bytes":9}`); status != 200 {
		t.Fatalf("personal write %d %s", status, body)
	}
	if status, body = call("GET", "/v1/admin/users/alice/limits", "alice", ""); status != 403 {
		t.Fatalf("member read limits %d %s", status, body)
	}
	status, body = call("GET", "/v1/admin/users/alice/limits", "root", "")
	var limits GroupLimits
	if status != 200 || json.Unmarshal([]byte(body), &limits) != nil || limits != (GroupLimits{Tasks: 4, UploadBytes: -1, DownloadBytes: 9}) {
		t.Fatalf("admin read limits %d %s", status, body)
	}
	status, body = call("POST", "/v1/tasks", "bob", `{"input":{"kind":"native_yaml","value":`+jsonString(nativeYAMLInput)+`},"items":["`+engine.ItemTCPPing+`"],"backends":["A"]}`)
	var e struct {
		Code    string        `json:"code"`
		Details QuotaExceeded `json:"details"`
	}
	if status != 409 || json.Unmarshal([]byte(body), &e) != nil || e.Code != CodeQuotaExceeded || e.Details.LimitKind != QuotaLimitBackend || e.Details.BackendID != "A" || e.Details.Resource != QuotaResourceTasks {
		t.Fatalf("quota refusal %d %s", status, body)
	}
}

func jsonString(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

func TestDeletedBackendLeavesGroupUsable(t *testing.T) {
	f := newQuotaFixture(t)
	group := "-100778"
	if _, err := f.c.AllocateGroup(f.ctx, "root", GroupAllocation{ID: group, Name: "G", Enabled: true, Backends: []string{"A", "B"}, Limits: GroupLimits{-1, -1, -1}}); err != nil {
		t.Fatal(err)
	}
	f.c.SetGroupMemberVerifier(func(context.Context, string, string) (GroupMembership, error) {
		return GroupMembership{Member: true}, nil
	})
	if _, err := f.c.Usage(f.ctx, "101", group); err != nil {
		t.Fatal(err)
	}
	if err := f.c.DeleteBackend(f.ctx, "root", "A"); err != nil {
		t.Fatal(err)
	}
	g, err := f.c.Group(f.ctx, group)
	if err != nil || !slices.Equal(g.Backends, []string{"B"}) || !slices.Equal(g.Policy.Backends, []string{"B"}) {
		t.Fatalf("group after delete %+v %v", g, err)
	}
	u, err := f.c.Usage(f.ctx, "101", group)
	if err != nil || len(u.Backends) != 1 || u.Backends[0].ID != "B" {
		t.Fatalf("member usage after delete %+v %v", u, err)
	}
	scoped, err := f.c.ScopedBackends(f.ctx, "101", group)
	if err != nil || len(scoped) != 1 || scoped[0].ID != "B" {
		t.Fatalf("scoped backends %+v %v", scoped, err)
	}
	if _, err = f.c.Preview(f.ctx, "101", PreviewRequest{GroupID: group, Input: yamlInput(), Backends: []string{"B"}, Items: []string{engine.ItemTCPPing}}); err != nil {
		t.Fatalf("preview after delete: %v", err)
	}

	// A grant written before deletion pruned groups still names the backend;
	// the usage view skips it instead of failing.
	if _, err = f.c.store.db.Exec("UPDATE group_grants SET policy=json_set(policy,'$.backends',json('[\"A\",\"B\"]')) WHERE group_id=?", group); err != nil {
		t.Fatal(err)
	}
	u, err = f.c.Usage(f.ctx, "101", group)
	if err != nil || len(u.Backends) != 1 || u.Backends[0].ID != "B" {
		t.Fatalf("legacy grant usage %+v %v", u, err)
	}
}

func TestCleanupMatchesLiveBackendUsageWithoutCaps(t *testing.T) {
	f := newQuotaFixture(t)
	st, err := f.download("alice", "A")
	if err != nil {
		t.Fatal(err)
	}
	if err = f.c.DispatchTask(f.ctx, st.TaskID); err != nil {
		t.Fatal(err)
	}
	// A legacy task confirmed before per-backend caps counts for no backend.
	if _, err = f.c.store.db.Exec("UPDATE task_budget SET caps='{}' WHERE task_id=?", st.TaskID); err != nil {
		t.Fatal(err)
	}
	before, err := f.c.Usage(f.ctx, "root", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = f.c.DeleteTask(f.ctx, "alice", st.TaskID); err != nil {
		t.Fatal(err)
	}
	after, err := f.c.Usage(f.ctx, "root", "")
	if err != nil {
		t.Fatal(err)
	}
	b, a := backendRow(t, before, "A"), backendRow(t, after, "A")
	if *a.TotalUsed != *b.TotalUsed || a.TotalUsed.Tasks != 0 || a.TotalUsed.DownloadBytes != 0 {
		t.Fatalf("backend usage changed by cleanup %+v -> %+v", *b.TotalUsed, *a.TotalUsed)
	}
	alice, _ := f.c.Usage(f.ctx, "alice", "")
	if alice.Used.Tasks != 1 {
		t.Fatalf("space total lost %+v", alice.Used)
	}
}

// groupQuotaFixture allocates group with limits on backend A and lets user
// "101" act as a member.
func groupQuotaFixture(t *testing.T, group string, limits GroupLimits) *quotaFixture {
	t.Helper()
	f := newQuotaFixture(t)
	if _, err := f.c.AllocateGroup(f.ctx, "root", GroupAllocation{ID: group, Name: "G", Enabled: true, Backends: []string{"A"}, Limits: limits}); err != nil {
		t.Fatal(err)
	}
	f.c.SetGroupMemberVerifier(func(context.Context, string, string) (GroupMembership, error) {
		return GroupMembership{Member: true}, nil
	})
	return f
}

func (f *quotaFixture) groupLimits(t *testing.T, group string) (GroupLimits, GroupLimits) {
	t.Helper()
	g, err := f.c.Group(f.ctx, group)
	if err != nil {
		t.Fatal(err)
	}
	return g.Limits, g.Policy.Limits
}

// groupPreview previews a TCP ping on A for member 101 in group.
func (f *quotaFixture) groupPreview(t *testing.T, group string) Preview {
	t.Helper()
	p, err := f.c.Preview(f.ctx, "101", PreviewRequest{GroupID: group, Input: yamlInput(), Backends: []string{"A"}, Items: []string{engine.ItemTCPPing}})
	if err != nil {
		t.Fatalf("preview: %v", err)
	}
	return p
}

func (f *quotaFixture) groupConfirm(group string, p Preview) error {
	_, err := f.c.Submit(f.ctx, "101", SubmitRequest{GroupID: group, DraftID: p.DraftID, Revision: p.Revision})
	return err
}

// An overall group quota the group admin did not narrow follows every admin
// change, up or down, in Usage, preview and confirm.
func TestGroupOverallQuotaFollowsUnnarrowedPolicy(t *testing.T) {
	group := "-100780"
	f := groupQuotaFixture(t, group, GroupLimits{1, -1, -1})
	if err := f.groupConfirm(group, f.groupPreview(t, group)); err != nil {
		t.Fatal(err)
	}
	if err := f.groupConfirm(group, f.groupPreview(t, group)); quotaDetails(t, err).LimitKind != QuotaLimitScope {
		t.Fatalf("limit 1 not enforced: %v", err)
	}

	// Raise: 1 -> 3.
	f.setQuota(t, "g:"+group, "", GroupLimits{Tasks: 3, UploadBytes: -1, DownloadBytes: 10})
	if a, p := f.groupLimits(t, group); a != (GroupLimits{3, -1, 10}) || p != (GroupLimits{3, -1, 10}) {
		t.Fatalf("raise allocation %+v policy %+v", a, p)
	}
	u, err := f.c.Usage(f.ctx, "101", group)
	if err != nil || u.Limits != (GroupLimits{3, -1, 10}) || u.Remaining.Tasks != 2 {
		t.Fatalf("usage after raise %+v %v", u, err)
	}
	p := f.groupPreview(t, group)
	if p.Usage.Limits != (GroupLimits{3, -1, 10}) || p.Usage.Remaining.Tasks != 2 {
		t.Fatalf("preview after raise %+v", p.Usage)
	}
	if err = f.groupConfirm(group, p); err != nil {
		t.Fatalf("confirm after raise: %v", err)
	}

	// Lower: 3 -> 2 (already used 2).
	f.setQuota(t, "g:"+group, "", GroupLimits{Tasks: 2, UploadBytes: -1, DownloadBytes: -1})
	if a, p := f.groupLimits(t, group); a != (GroupLimits{2, -1, -1}) || p != (GroupLimits{2, -1, -1}) {
		t.Fatalf("lower allocation %+v policy %+v", a, p)
	}
	if u, err = f.c.Usage(f.ctx, "101", group); err != nil || u.Limits != (GroupLimits{2, -1, -1}) || u.Remaining.Tasks != 0 {
		t.Fatalf("usage after lower %+v %v", u, err)
	}
	p = f.groupPreview(t, group)
	if p.Usage.Limits != (GroupLimits{2, -1, -1}) || p.Usage.Remaining.Tasks != 0 {
		t.Fatalf("preview after lower %+v", p.Usage)
	}
	if err = f.groupConfirm(group, p); quotaDetails(t, err).LimitKind != QuotaLimitScope {
		t.Fatalf("lowered limit not enforced: %v", err)
	}
}

// A limit the group admin narrowed stays narrowed when the admin raises the
// overall quota, while the other limits follow the new allocation.
func TestGroupOverallQuotaRaiseKeepsNarrowedLimit(t *testing.T) {
	group := "-100781"
	f := groupQuotaFixture(t, group, GroupLimits{5, -1, 100})
	if _, err := f.c.ConfigureGroup(f.ctx, "root", group, GroupPolicy{Enabled: true, Backends: []string{"A"}, Limits: GroupLimits{Tasks: 2, UploadBytes: 40, DownloadBytes: 100}}); err != nil {
		t.Fatal(err)
	}
	f.setQuota(t, "g:"+group, "", GroupLimits{Tasks: 8, UploadBytes: -1, DownloadBytes: 200})
	g, err := f.c.Group(f.ctx, group)
	if err != nil || g.Limits != (GroupLimits{8, -1, 200}) || g.Policy.Limits != (GroupLimits{2, 40, 200}) || !slices.Equal(g.Policy.Backends, []string{"A"}) || !g.Policy.Enabled {
		t.Fatalf("raise %+v %v", g, err)
	}
	u, err := f.c.Usage(f.ctx, "101", group)
	if err != nil || u.Limits != (GroupLimits{2, 40, 200}) {
		t.Fatalf("usage %+v %v", u, err)
	}
	for i := 0; i < 2; i++ {
		if err = f.groupConfirm(group, f.groupPreview(t, group)); err != nil {
			t.Fatalf("confirm %d: %v", i, err)
		}
	}
	if err = f.groupConfirm(group, f.groupPreview(t, group)); quotaDetails(t, err).LimitKind != QuotaLimitScope {
		t.Fatalf("narrowed tasks limit not enforced: %v", err)
	}
}

// Lowering the overall quota below a narrowed value takes the new value;
// narrowed values also survive a change to unlimited.
func TestGroupOverallQuotaLowerBelowNarrowedLimit(t *testing.T) {
	group := "-100779"
	f := groupQuotaFixture(t, group, GroupLimits{-1, -1, -1})
	if _, err := f.c.ConfigureGroup(f.ctx, "root", group, GroupPolicy{Enabled: true, Backends: []string{"A"}, Limits: GroupLimits{Tasks: 3, UploadBytes: -1, DownloadBytes: 50}}); err != nil {
		t.Fatal(err)
	}
	f.setQuota(t, "g:"+group, "", GroupLimits{Tasks: 10, UploadBytes: 7, DownloadBytes: 20})
	if a, p := f.groupLimits(t, group); a != (GroupLimits{10, 7, 20}) || p != (GroupLimits{3, 7, 20}) {
		t.Fatalf("first change allocation %+v policy %+v", a, p)
	}
	// Tasks (3 < 10) is narrowed; 2 is below it and wins. Upload and download
	// equal the allocation, so they follow it to unlimited.
	f.setQuota(t, "g:"+group, "", GroupLimits{Tasks: 2, UploadBytes: -1, DownloadBytes: -1})
	if a, p := f.groupLimits(t, group); a != (GroupLimits{2, -1, -1}) || p != (GroupLimits{2, -1, -1}) {
		t.Fatalf("lower allocation %+v policy %+v", a, p)
	}
	if u, err := f.c.Usage(f.ctx, "101", group); err != nil || u.Limits != (GroupLimits{2, -1, -1}) {
		t.Fatalf("usage %+v %v", u, err)
	}
	// Narrowed tasks 1 < 2 is kept when the allocation becomes unlimited.
	if _, err := f.c.ConfigureGroup(f.ctx, "root", group, GroupPolicy{Enabled: true, Backends: []string{"A"}, Limits: GroupLimits{Tasks: 1, UploadBytes: -1, DownloadBytes: -1}}); err != nil {
		t.Fatal(err)
	}
	f.setQuota(t, "g:"+group, "", GroupLimits{-1, -1, -1})
	if a, p := f.groupLimits(t, group); a != (GroupLimits{-1, -1, -1}) || p != (GroupLimits{1, -1, -1}) {
		t.Fatalf("unlimited allocation %+v policy %+v", a, p)
	}
}

// allocate replaces the group allocation through the management-page entry
// point (PUT /v1/admin/groups/{id}) and returns the stored limits.
func (f *quotaFixture) allocate(t *testing.T, group string, backends []string, l GroupLimits) (GroupLimits, GroupLimits) {
	t.Helper()
	g, err := f.c.AllocateGroup(f.ctx, "root", GroupAllocation{ID: group, Name: "G", Enabled: true, Backends: backends, Limits: l})
	if err != nil {
		t.Fatal(err)
	}
	a, p := f.groupLimits(t, group)
	if a != g.Limits || p != g.Policy.Limits {
		t.Fatalf("returned %+v/%+v, stored %+v/%+v", g.Limits, g.Policy.Limits, a, p)
	}
	return a, p
}

// AllocateGroup follows the same per-field rule as the usage-page quota
// editor: unnarrowed values follow the allocation up and down, narrowed values
// are kept and capped, and survive an unlimited allocation.
func TestAllocateGroupFollowsAllocation(t *testing.T) {
	group := "-100782"
	f := groupQuotaFixture(t, group, GroupLimits{2, -1, -1})
	if err := f.groupConfirm(group, f.groupPreview(t, group)); err != nil {
		t.Fatal(err)
	}

	// Raise: 2 -> 10 takes effect in policy, usage and preview.
	if a, p := f.allocate(t, group, []string{"A"}, GroupLimits{10, -1, 100}); a != (GroupLimits{10, -1, 100}) || p != (GroupLimits{10, -1, 100}) {
		t.Fatalf("raise allocation %+v policy %+v", a, p)
	}
	if u, err := f.c.Usage(f.ctx, "101", group); err != nil || u.Limits != (GroupLimits{10, -1, 100}) || u.Remaining.Tasks != 9 {
		t.Fatalf("usage after raise %+v %v", u, err)
	}
	if p := f.groupPreview(t, group); p.Usage.Limits != (GroupLimits{10, -1, 100}) {
		t.Fatalf("preview after raise %+v", p.Usage)
	}

	// Lower: 10 -> 1 (1 used) is enforced.
	if a, p := f.allocate(t, group, []string{"A"}, GroupLimits{1, -1, 100}); a != (GroupLimits{1, -1, 100}) || p != (GroupLimits{1, -1, 100}) {
		t.Fatalf("lower allocation %+v policy %+v", a, p)
	}
	if err := f.groupConfirm(group, f.groupPreview(t, group)); quotaDetails(t, err).LimitKind != QuotaLimitScope {
		t.Fatalf("lowered limit not enforced: %v", err)
	}

	// Narrowed by the group admin: tasks 3 < 8, download 40 < 100.
	f.allocate(t, group, []string{"A"}, GroupLimits{8, -1, 100})
	if _, err := f.c.ConfigureGroup(f.ctx, "root", group, GroupPolicy{Enabled: true, Backends: []string{"A"}, Limits: GroupLimits{Tasks: 3, UploadBytes: -1, DownloadBytes: 40}}); err != nil {
		t.Fatal(err)
	}
	// Finite new allocation: tasks kept (3 < 20), download capped (min(40, 30)),
	// upload unnarrowed follows the new value.
	if a, p := f.allocate(t, group, []string{"A", "B"}, GroupLimits{20, 50, 30}); a != (GroupLimits{20, 50, 30}) || p != (GroupLimits{3, 50, 30}) {
		t.Fatalf("narrowed finite allocation %+v policy %+v", a, p)
	}
	g, err := f.c.Group(f.ctx, group)
	if err != nil || !slices.Equal(g.Policy.Backends, []string{"A", "B"}) {
		t.Fatalf("newly granted backend must be enabled in the group by default %+v %v", g.Policy, err)
	}
	// Unlimited new allocation keeps the narrowed tasks value; upload and
	// download now equal the allocation (download was capped to it), so they
	// follow it to unlimited.
	if a, p := f.allocate(t, group, []string{"A"}, GroupLimits{-1, -1, -1}); a != (GroupLimits{-1, -1, -1}) || p != (GroupLimits{3, -1, -1}) {
		t.Fatalf("narrowed unlimited allocation %+v policy %+v", a, p)
	}
	if u, err := f.c.Usage(f.ctx, "101", group); err != nil || u.Limits != (GroupLimits{3, -1, -1}) {
		t.Fatalf("usage after unlimited %+v %v", u, err)
	}
	if g, err := f.c.Group(f.ctx, group); err != nil || !slices.Equal(g.Policy.Backends, []string{"A"}) {
		t.Fatalf("backend removed from the grant must leave the policy %+v %v", g.Policy, err)
	}
}

// A previously granted backend the group admin switched off stays off when the
// instance admin re-saves the same (or a superset) allocation; only backends
// that were not granted before are enabled automatically.
func TestAllocateGroupKeepsGroupAdminDisabledBackend(t *testing.T) {
	group := "-100783"
	f := groupQuotaFixture(t, group, GroupLimits{-1, -1, -1})
	f.allocate(t, group, []string{"A", "B"}, GroupLimits{-1, -1, -1})
	if g, err := f.c.Group(f.ctx, group); err != nil || !slices.Equal(g.Policy.Backends, []string{"A", "B"}) {
		t.Fatalf("new grant must be enabled %+v %v", g.Policy, err)
	}
	if _, err := f.c.ConfigureGroup(f.ctx, "root", group, GroupPolicy{Enabled: true, Backends: []string{"A"}, Limits: GroupLimits{-1, -1, -1}}); err != nil {
		t.Fatal(err)
	}
	f.allocate(t, group, []string{"A", "B"}, GroupLimits{-1, -1, -1})
	if g, err := f.c.Group(f.ctx, group); err != nil || !slices.Equal(g.Policy.Backends, []string{"A"}) {
		t.Fatalf("group admin disabled backend must stay off after re-save %+v %v", g.Policy, err)
	}
	// Disabling everything is also a group admin choice that a re-save keeps.
	if _, err := f.c.ConfigureGroup(f.ctx, "root", group, GroupPolicy{Enabled: true, Limits: GroupLimits{-1, -1, -1}}); err != nil {
		t.Fatal(err)
	}
	f.allocate(t, group, []string{"A", "B"}, GroupLimits{-1, -1, -1})
	if g, err := f.c.Group(f.ctx, group); err != nil || len(g.Policy.Backends) != 0 {
		t.Fatalf("all-disabled policy must stay off after re-save %+v %v", g.Policy, err)
	}
}

// Replacing the whole grant enables the new backend and drops the removed one,
// which is the field report: a group moved to a single new backend must not end
// up with an empty group policy.
func TestAllocateGroupReplacedGrantEnablesNewBackend(t *testing.T) {
	group := "-100784"
	f := groupQuotaFixture(t, group, GroupLimits{-1, -1, -1})
	f.allocate(t, group, []string{"B"}, GroupLimits{-1, -1, -1})
	if g, err := f.c.Group(f.ctx, group); err != nil || !slices.Equal(g.Policy.Backends, []string{"B"}) {
		t.Fatalf("replaced grant policy %+v %v", g.Policy, err)
	}
}
