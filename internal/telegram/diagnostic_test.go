package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

type diagnosticExecutor struct{ fakeExecutor }

func (*diagnosticExecutor) Capabilities(context.Context) (worker.Capabilities, error) {
	return worker.Capabilities{Diagnostics: &diagnostics.Capability{Available: true, MTR: true, Features: []string{"ip-4", "icmp"}}}, nil
}
func (*diagnosticExecutor) Cancel(context.Context, string, string, int) (worker.ExecStatus, error) {
	return worker.ExecStatus{}, nil
}
func testObservation() *diagnostics.Observation {
	got, zero, ms := 4, 0, 30.0
	noReply, loss, last, best, worst, std := 100., 20., 31., 27., 33., 2.2
	dst := diagnostics.Hop{Country: "JP", ASN: 2497, Number: 2, Sent: 5, Received: &got, Avg: &ms, Loss: &loss, Last: &last, Best: &best, Worst: &worst, StdDev: &std, Responders: []string{"H2"}}
	entry := diagnostics.Segment{Requested: 5, Side: "entry", Origin: "backend", Target: "secret", Address: "192.0.2.7", Condition: "hidden", Family: 4, Protocol: "icmp", Rounds: 5, Started: time.Now().Unix(), State: "reached", Hops: []diagnostics.Hop{{Number: 1, Sent: 5, Received: &zero, Loss: &noReply}, dst}, Destination: &dst}
	return &diagnostics.Observation{Mode: diagnostics.Entry, Segments: []diagnostics.Segment{entry}}
}
func (e *diagnosticExecutor) Run(ctx context.Context, req worker.ExecRequest) (worker.ExecResult, error) {
	r, err := e.fakeExecutor.Run(ctx, req)
	if req.Params.Diagnostic == diagnostics.Both || req.Params.Diagnostic == diagnostics.Entry {
		for i := range r.Measurements {
			m := &r.Measurements[i]
			m.HasValue = false
			m.HasText = true
			m.Text = "MTR"
			m.Status = model.StatusPartial
			m.Diagnostic = testObservation()
		}
	}
	return r, err
}
func (e *diagnosticExecutor) Start(ctx context.Context, req worker.ExecRequest) (worker.ExecStatus, error) {
	r, err := e.Run(ctx, req)
	return worker.ExecStatus{State: worker.ExecCompleted, Result: &r}, err
}
func setDiagnosticPolicy(t *testing.T, e *botEnv, exit bool) {
	t.Helper()
	p := diagnostics.Policy{Enabled: true, Entries: []string{"192.0.2.7"}, Family: 4, Protocol: "icmp", Rounds: 5, Hops: 8, Timeout: 10, MaxNodes: 8, Parallel: 1}
	if exit {
		p.Probe, p.Target, p.ExitAddress = "b1", "office", "203.0.113.11"
	}
	raw, _ := json.Marshal(p)
	if _, err := e.bot.db.Exec("INSERT OR REPLACE INTO system_settings(key,value,updated_at) VALUES('diagnostic:b1',?,1)", string(raw)); err != nil {
		t.Fatal(err)
	}
}
func diagnosticEnv(t *testing.T) *botEnv {
	e := newBotEnvWithExecutor(t, false, &diagnosticExecutor{})
	setDiagnosticPolicy(t, e, true)
	return e
}

var diagnosticYAML = strings.ReplaceAll(nativeYAML, "127.0.0.1", "192.0.2.7")

func TestDiagnosticFromPreview(t *testing.T) {
	e := diagnosticEnv(t)
	e.send(200, "/preview "+diagnosticYAML)
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblAdjust)
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblDiagnostic)
	e.click(t, 200, e.api.cardAt(t, 200, 0), diagnosticLabels[diagnostics.Both])
	review := e.api.cardAt(t, 200, 0)
	if !strings.Contains(review.Text, "office") || !strings.Contains(review.Text, "IPv4") || !strings.Contains(review.Text, "个人额度") || len(e.tasks("200")) != 0 {
		t.Fatal(review.Text)
	}
	findButton(t, review, lblDiagChangeMode)
	e.click(t, 200, review, lblStartDiagnostic)
	e.click(t, 200, review, lblStartDiagnostic)
	if len(e.tasks("200")) != 1 {
		t.Fatal("duplicate or missing task", e.api.lastMessage())
	}
}

func TestDiagnosticInviteAPI(t *testing.T) {
	ctx := context.Background()
	e := diagnosticEnv(t)
	id := handoffInvite(t, e)
	sess, err := e.ctrl.TelegramSession(ctx, "301")
	if err != nil {
		t.Fatal(err)
	}
	handler := e.bot.InviteHandler(e.ctrl.HTTPAuthenticator(nil))
	call := func(path string, body any) *httptest.ResponseRecorder {
		method := "POST"
		if path == "" || path == "/result" {
			method = "GET"
		}
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(method, "http://localhost/v1/telegram/invites/"+id+path, bytes.NewReader(raw))
		req.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess.Token})
		req.Header.Set(control.CSRFHeader, sess.CSRF)
		req.Header.Set("Origin", "http://localhost")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	get := call("", nil)
	if get.Code != 200 || !strings.Contains(get.Body.String(), `"diagnostics"`) || strings.Contains(get.Body.String(), `"bound"`) {
		t.Fatal(get.Code, get.Body.String())
	}
	body := map[string]any{"diagnostic": "mtr_both", "input": map[string]string{"value": diagnosticYAML}, "items": []string{}}
	if res := call("/submit", body); res.Code == 200 {
		t.Fatal("bypassed preview")
	}
	body["diagnostic_versions"] = map[string]string{"b1": "stale"}
	if res := call("/preview", body); res.Code == 200 {
		t.Fatal("stale conditions accepted")
	}
	var contextData inviteContextResponse
	if json.Unmarshal(get.Body.Bytes(), &contextData) != nil || len(contextData.Backends) == 0 || contextData.Backends[0].Diagnostics == nil {
		t.Fatal(get.Body.String())
	}
	body["diagnostic_versions"] = map[string]string{"b1": contextData.Backends[0].Diagnostics.Version}
	prev := call("/preview", body)
	if prev.Code != 200 {
		t.Fatal(prev.Code, prev.Body.String())
	}
	var p control.Preview
	if json.Unmarshal(prev.Body.Bytes(), &p) != nil || p.Params.Diagnostic != diagnostics.Both {
		t.Fatal(prev.Body.String())
	}
	if resumed := call("", nil); !strings.Contains(resumed.Body.String(), `"diagnostic":"mtr_both"`) {
		t.Fatal(resumed.Body.String())
	}
	submit := map[string]any{"draft_id": p.DraftID, "revision": p.Revision}
	if res := call("/submit", submit); res.Code == 200 {
		t.Fatal("missing diagnostic accepted")
	}
	submit["diagnostic"] = diagnostics.Entry
	if res := call("/submit", submit); res.Code == 200 {
		t.Fatal("different mode accepted")
	}
	submit["diagnostic"] = diagnostics.Both
	if res := call("/submit", submit); res.Code != 200 {
		t.Fatal(res.Code, res.Body.String())
	}
	if res := call("/submit", submit); res.Code == 200 {
		t.Fatal("replayed")
	}
	inv, _, err := e.bot.readInvite(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	e.dispatch(inv.TaskID)
	res := call("/result", nil)
	if res.Code != 200 || !strings.Contains(res.Body.String(), `"diagnostic":`) {
		t.Fatal(res.Code, res.Body.String())
	}
	for _, value := range []string{`"diagnostic_params"`, `"can_export_nodes":true`, `"office"`, `"hidden"`, `"secret"`, `"192.0.2.7"`} {
		if strings.Contains(res.Body.String(), value) {
			t.Fatal("exposed", value)
		}
	}

}
func TestDiagnosticFromReport(t *testing.T) {
	e := diagnosticEnv(t)
	ctx := context.Background()
	e.send(200, diagnosticYAML)
	id := e.tasks("200")[0].TaskID
	e.dispatch(id)
	e.bot.drain(ctx)
	card := func() sentMessage { return e.api.cardAt(t, 200, 0) }
	click := func(text string) { e.click(t, 200, card(), text) }
	initial := card().ID
	if rows := card().Markup.Rows; len(rows) != 3 || len(rows[1]) != 2 || len(rows[2]) != 2 {
		t.Fatal("unexpected ordinary test shortcuts", rows)
	}
	click(lblDiagnostic)
	checkNoIconMix(t, "diag-menu", card().Markup.Rows)
	// Flattened diag-menu surfaces both MTR path modes and App diagnostics directly.
	findButton(t, card(), diagnosticLabels[diagnostics.Stability])
	findButton(t, card(), diagnosticLabels[diagnostics.HTTP])
	click(lblDiagTraceToggle)
	checkNoIconMix(t, "diag-menu trace", card().Markup.Rows)
	findButton(t, card(), diagnosticLabels["trace_both"])
	click(lblDiagMTRToggle)
	click(lblDiagBackReport)
	if card().ID != initial || len(e.tasks("200")) != 1 {
		t.Fatal(card().Text)
	}
	click(lblDiagnostic)
	click(lblDiagPickNode)
	checkNoIconMix(t, "diag-nodes", card().Markup.Rows)
	if !strings.Contains(card().Text, "#1") || !strings.Contains(card().Text, "US Node") || !strings.Contains(card().Text, "JP Node") {
		t.Fatalf("diag-nodes missing node names: %s", card().Text)
	}
	click("📍 #2")
	click(diagnosticLabels[diagnostics.Both])
	review := card()
	if !strings.Contains(review.Text, "#2") || len(e.tasks("200")) != 1 {
		t.Fatal(review.Text)
	}
	click(lblStartDiagnostic)
	e.click(t, 200, review, lblStartDiagnostic)
	tasks := e.tasks("200")
	if len(tasks) != 2 {
		t.Fatal(tasks, card().Text)
	}
	for _, task := range tasks {
		if task.TaskID == id {
			continue
		}
		e.dispatch(task.TaskID)
		e.bot.drain(ctx)
		res, err := e.ctrl.Result(ctx, "200", task.TaskID)
		if res.State != model.TaskPartial || res.Failure != nil {
			t.Fatal("partial route reported as failure", res.State, res.Failure)
		}
		if err != nil || len(res.NodeOrder) != 1 || len(res.Measurements) != 1 || res.Measurements[0].Diagnostic == nil {
			t.Fatal(res, err)
		}
	}
	check := func(text string) {
		t.Helper()
		for _, v := range []string{"终点回复 4/5", "未响应 20.0%", "出口探针离线"} {
			if !strings.Contains(text, v) {
				t.Fatal(v, text)
			}
		}
		for _, v := range []string{"192.0.2.7", "secret", "hidden", "office", "bound"} {
			if strings.Contains(text, v) {
				t.Fatal(v, text)
			}
		}
	}
	check(card().Text)
	click(lblReport)
	if e.api.photoCount() < 1 {
		t.Fatal(card().Text)
	}
	img := e.api.photo(0)
	check(img.Caption)
	if _, err := png.DecodeConfig(bytes.NewReader(img.Data)); err != nil {
		t.Fatal(err)
	}
	e.send(200, "/re")
	if len(e.tasks("200")) != 2 {
		t.Fatal("quick retest started diagnostic")
	}
	e.send(200, diagnosticYAML)
	if len(e.tasks("200")) != 3 {
		t.Fatal(e.api.lastMessage())
	}
	for _, job := range e.tasks("200") {
		if !job.State.Terminal() {
			e.dispatch(job.TaskID)
			r, err := e.ctrl.Result(ctx, "200", job.TaskID)
			if err != nil || len(r.SelectedItems) == 0 || r.SelectedItems[0] == "diagnostics.route" {
				t.Fatal("ordinary input inherited diagnostics", err)
			}
		}
	}
}
func TestDiagnosticGroup(t *testing.T) {
	ctx := context.Background()
	e := diagnosticEnv(t)
	setupGroup(t, e)
	launch := e.launchFor(t, 200, 19, "🏢 本群额度")
	e.send(200, "/start launch_"+launch)
	e.send(200, diagnosticYAML)
	ln, err := e.bot.readLaunch(ctx, launch)
	if err != nil || ln.Task == "" {
		t.Fatal(err, e.api.allMessages())
	}
	e.dispatch(ln.Task)
	e.bot.drain(ctx)
	card := func() sentMessage { return e.api.cardAt(t, -10001, 19) }
	click := func(text string) { e.click(t, 200, card(), text) }
	original := card()
	click(lblDiagnostic)
	click(diagnosticLabels[diagnostics.Exit])
	start := card()
	for _, v := range []string{"office", "192.0.2.7", "bound"} {
		if strings.Contains(start.Text, v) {
			t.Fatal(start.Text)
		}
	}
	bad := start
	bad.ThreadID = 20
	e.click(t, 200, bad, lblStartDiagnostic)
	e.click(t, 301, start, lblStartDiagnostic)
	setDiagnosticPolicy(t, e, false)
	click(lblStartDiagnostic)
	if !strings.Contains(card().Text, "未绑定出口探针") {
		t.Fatal(card().Text)
	}
	click(diagnosticLabels[diagnostics.Entry])
	now := e.bot.now().Add(11 * time.Minute)
	e.bot.now = func() time.Time { return now }
	click(lblStartDiagnostic)
	jobs, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	e.bot.now = time.Now
	click(lblDiagBackReport)
	if card().ID != original.ID {
		t.Fatal("topic changed")
	}
	click(lblDiagnostic)
	click(diagnosticLabels[diagnostics.Entry])
	click(lblStartDiagnostic)
	jobs, err = e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(jobs) != 2 {
		t.Fatal(jobs, err, card().Text)
	}
	for _, job := range jobs {
		if job.TaskID == ln.Task {
			continue
		}
		var thread int64
		if err = e.bot.db.QueryRow("SELECT thread FROM tg_delivery WHERE task=? AND chat=-10001 AND kind='group'", job.TaskID).Scan(&thread); err != nil || thread != 19 {
			t.Fatal(err, thread)
		}
	}
}
func TestDiagnosticInviteDM(t *testing.T) {
	e := diagnosticEnv(t)
	id := handoffInvite(t, e)
	if _, err := e.bot.db.Exec("UPDATE tg_invites SET require_confirm=1 WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	e.send(301, "/start invite_"+id)
	click := func(text string) { e.click(t, 301, e.api.cardAt(t, 301, 0), text) }
	// Diagnostic entry is surfaced directly on inviteGuidanceCard (1 fewer tap).
	click(lblDiagnostic)
	click(diagnosticLabels[diagnostics.Both])
	e.send(301, diagnosticYAML)
	dm := e.api.cardAt(t, 301, 0)
	if !strings.Contains(dm.Text, "两段对照") {
		t.Fatal(dm.Text)
	}
	click(lblSubmitSponsorConfirm)
	inv, _, err := e.bot.readInvite(context.Background(), id)
	if err != nil || inv.State != inviteStatePendingConfirm || inv.TaskID != "" {
		t.Fatal(inv, err)
	}

	sponsor := e.api.cardAt(t, 200, 0)
	if !strings.Contains(sponsor.Text, "两段对照") {
		t.Fatal(sponsor.Text)
	}
	e.click(t, 200, sponsor, lblStartDiagnostic)
	inv, _, err = e.bot.readInvite(context.Background(), id)
	if err != nil || inv.State != inviteStateSubmitted || inv.TaskID == "" {
		t.Fatal(inv, err, e.api.lastMessage())
	}
	e.dispatch(inv.TaskID)
	e.bot.drain(context.Background())
	topic := e.api.cardAt(t, -10001, 77).Text
	if !strings.Contains(topic, "终点回复 4/5") || !strings.Contains(topic, "检测项 4/4") || strings.Contains(topic, "失败 4") || strings.Contains(topic, "office") || strings.Contains(topic, "192.0.2.7") {
		t.Fatal(topic)
	}
}

func TestDiagnosticSummary(t *testing.T) {
	median, p95, variation, load, delta := 30., 40., 7.5, 90., 60.
	idle := &diagnostics.Distribution{Count: 3, Timeouts: 1, Median: &median, P95: &p95, Variation: &variation}
	check := func(o *diagnostics.Observation, want ...string) string {
		t.Helper()
		summary := diagnosticSummary(langZH, model.ResultSet{Measurements: []model.Measurement{{Diagnostic: o, Direction: model.DirectionDownload}}})
		for _, v := range want {
			if !strings.Contains(summary, v) {
				t.Fatal(v, summary)
			}
		}
		return summary
	}
	check(&diagnostics.Observation{Mode: diagnostics.Stability, Idle: idle}, "有效 3", "超时 1", "中位数 30.0 ms", "P95 40.0 ms", "相邻波动 7.5 ms")
	check(&diagnostics.Observation{Mode: diagnostics.Loaded, Idle: idle}, "空闲中位数 30.0 ms", "负载样本不足")
	if s := check(&diagnostics.Observation{Mode: diagnostics.Loaded, Idle: idle, Load: &diagnostics.Distribution{Count: 2, Median: &load}, Delta: &delta}, "↓", "增量 60.0 ms"); strings.Contains(s, "↑") {
		t.Fatal(s)
	}
	if text := check(&diagnostics.Observation{Mode: diagnostics.HTTP, Reused: true, HTTPState: "redirect", HTTPStatus: 302, Phases: map[string]float64{"ttfb": 35}}, "首个请求", "重定向", "复用连接", "总首字节 35.0 ms"); strings.Contains(text, "DNS") {
		t.Fatal(text)
	}
	o := testObservation()
	*o.Segments[0].Destination.Received = 5
	check(o, "中间跳可能限制回复", "未响应 0.0%", "🇯🇵 日本 AS2497")
	o.Mode = "trace_both"
	if s := check(o, "终点回复 5/5"); strings.Contains(s, "%") {
		t.Fatal(s)
	}
	o.Segments[0].Destination = nil
	o.Segments[0].State = "no_destination_reply"
	check(o, "本次未收到终点响应")
}
func TestDiagnosticLockedInvite(t *testing.T) {
	e := diagnosticEnv(t)
	id := handoffInvite(t, e)
	if _, err := e.bot.db.Exec("UPDATE tg_invites SET allow_pick=0 WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	e.send(301, "/start invite_"+id)
	for _, row := range e.api.cardAt(t, 301, 0).Markup.Rows {
		for _, bt := range row {
			if bt.Text == lblDiagnostic {
				t.Fatal("locked invite offers diagnostics")
			}
		}
	}
	_, _, _, err := e.bot.previewInviteInput(context.Background(), id, 301, "guest", control.InputRequest{Value: diagnosticYAML}, invitePreviewOptions{Diagnostic: diagnostics.Both})
	if err == nil {
		t.Fatal("locked invite accepted diagnostics")
	}
}

func TestDiagnosticFallbackCards(t *testing.T) {
	e := diagnosticEnv(t)
	e.send(200, "/preview "+diagnosticYAML)
	card := func() sentMessage { return e.api.cardAt(t, 200, 0) }
	e.click(t, 200, card(), lblAdjust)
	preview := card()
	e.api.mu.Lock()
	e.api.failEdit = true
	e.api.mu.Unlock()
	e.click(t, 200, preview, lblDiagnostic)
	menu := card()
	if menu.ID == preview.ID {
		t.Fatal("missing replacement menu")
	}
	e.click(t, 200, menu, diagnosticLabels[diagnostics.Both])
	confirm := card()
	if confirm.ID == menu.ID {
		t.Fatal("replacement menu cannot continue", confirm.Text, e.api.lastToast())
	}
	e.click(t, 200, preview, lblDiagnostic)
	e.click(t, 200, menu, diagnosticLabels[diagnostics.Entry])
	if card().ID != confirm.ID {
		t.Fatal("replayed previous panel")
	}
	stale := confirm
	stale.ID = menu.ID
	e.click(t, 200, stale, lblStartDiagnostic)
	e.click(t, 301, confirm, lblStartDiagnostic)
	if len(e.tasks("200")) != 0 {
		t.Fatal("wrong card or user could submit")
	}
	e.click(t, 200, confirm, lblBack)
	restored := card()
	if restored.ID == confirm.ID || !strings.Contains(restored.Text, "测试预览") {
		t.Fatal("cannot return from replacement", restored.Text)
	}
	e.click(t, 200, confirm, lblStartDiagnostic)
	if len(e.tasks("200")) != 0 {
		t.Fatal("confirmed after back")
	}
	e.click(t, 200, restored, lblAdjust)
	e.click(t, 200, card(), lblDiagnostic)
	e.click(t, 200, card(), diagnosticLabels[diagnostics.Both])
	confirm = card()
	e.click(t, 200, confirm, lblStartDiagnostic)
	e.click(t, 200, confirm, lblStartDiagnostic)
	if len(e.tasks("200")) != 1 {
		t.Fatal("replacement confirmation count", len(e.tasks("200")))
	}
}

func diagnosticInviteReader(t *testing.T, e *botEnv, id string) func(string, int) map[string]any {
	t.Helper()
	ctx := context.Background()
	handler := e.bot.InviteHandler(e.ctrl.HTTPAuthenticator(nil))
	return func(tgid string, status int) map[string]any {
		t.Helper()
		sess, err := e.ctrl.TelegramSession(ctx, tgid)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("GET", "http://localhost/v1/telegram/invites/"+id, nil)
		req.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess.Token})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		var doc map[string]any
		if rec.Code != status || json.Unmarshal(rec.Body.Bytes(), &doc) != nil {
			t.Fatal(rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "secret-value") || strings.Contains(rec.Body.String(), "192.0.2.7") {
			t.Fatal("raw config exposed")
		}
		return doc
	}
}

func TestDiagnosticSelfInviteReload(t *testing.T) {
	ctx := context.Background()
	e := diagnosticEnv(t)
	setupGroup(t, e)
	e.groupSend(t, 200, 77, "/invite@TestBot")
	_, id, ok := strings.Cut(findButton(t, e.api.cardAt(t, -10001, 77), lblDMSubmit).URL, "?start=invite_")
	if !ok {
		t.Fatal("missing self invitation link")
	}
	e.send(200, "/start invite_"+id)
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblDiagnostic)
	e.click(t, 200, e.api.cardAt(t, 200, 0), diagnosticLabels[diagnostics.Both])
	e.send(200, diagnosticYAML)
	inv, _, err := e.bot.readInvite(ctx, id)
	if err != nil || inv.Recipient != 200 || inv.ClaimedBy != 200 || inv.State != inviteStateOpen || inv.DraftID == "" || inv.TaskID != "" {
		t.Fatal(err, inv, e.api.lastMessage())
	}
	get := diagnosticInviteReader(t, e, id)
	doc := get("200", 200)
	if doc["role"] != "sponsor" || doc["can_submit"] != true || doc["diagnostic"] != diagnostics.Both {
		t.Fatal("wrong role or selection")
	}
	preview, ok := doc["draft_preview"].(map[string]any)
	if !ok || preview["draft_id"] != inv.DraftID || preview["revision"] != float64(inv.DraftRev) || preview["params"].(map[string]any)["diagnostic"] != diagnostics.Both {
		t.Fatal("self-invite DM draft unavailable in Mini App")
	}
	if other := get("301", 403); other["draft_preview"] != nil {
		t.Fatal("self-invite preview exposed")
	}
}

func TestDiagnosticInviteReload(t *testing.T) {
	ctx := context.Background()
	e := diagnosticEnv(t)
	id := handoffInvite(t, e)
	if _, err := e.bot.db.Exec("UPDATE tg_invites SET require_confirm=1 WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	get := diagnosticInviteReader(t, e, id)
	input := control.InputRequest{Value: strings.ReplaceAll(diagnosticYAML, "    port:", "    username: user\n    password: secret-value\n    port:")}
	for _, mode := range []string{"", diagnostics.Both} {
		p, _, _, err := e.bot.previewInviteInput(ctx, id, 301, "A", input, invitePreviewOptions{Diagnostic: mode})
		if err != nil {
			t.Fatal(err)
		}
		data := get("301", 200)
		preview, ok := data["draft_preview"].(map[string]any)
		if !ok || preview["draft_id"] != p.DraftID || preview["revision"] != float64(p.Revision) || preview["filtered"] != float64(p.Filtered) {
			t.Fatal("missing or stale resumed preview", mode)
		}
		if mode != "" && (data["diagnostic"] != mode || preview["params"].(map[string]any)["diagnostic"] != mode) {
			t.Fatal("diagnostic preview lost")
		}
		for user, status := range map[string]int{"200": 200, "302": 409} {
			other := get(user, status)
			if other["draft_preview"] != nil || other["diagnostic"] != nil || other["draft_id"] != nil {
				t.Fatal("draft visible to", user)
			}
		}
		if mode == "" {
			if _, err = e.bot.db.Exec("UPDATE tg_invites SET claim_expires=0 WHERE id=?", id); err != nil {
				t.Fatal(err)
			}
			fresh := get("302", 200)
			if fresh["draft_preview"] != nil || fresh["draft_id"] != nil || fresh["diagnostic"] != nil {
				t.Fatal("new claimant inherited the previous draft")
			}
			if _, _, _, err = e.bot.commitInviteDraft(ctx, id, 302, "B", p.DraftID, p.Revision); err == nil {
				t.Fatal("old lease submitted by new claimant")
			}
			if _, _, err = e.bot.releaseInvite(ctx, id, 302); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, _, _, err = e.bot.commitInviteDraft(ctx, id, 301, "A", p.DraftID, p.Revision); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, user := range []string{"301", "200"} {
		doc := get(user, 200)
		if doc["state"] != inviteStatePendingConfirm || doc["diagnostic"] != diagnostics.Both || doc["can_submit"] != false || doc["draft_preview"] != nil || doc["draft_id"] == nil {
			t.Fatal("lost pending mode or exposed draft", user)
		}
	}
	get("302", 409)
	if _, err := e.bot.db.Exec("UPDATE tg_invites SET draft_rev=draft_rev+1 WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	if stale := get("301", 200); stale["diagnostic"] != nil || stale["draft_preview"] != nil {
		t.Fatal("restored stale revision")
	}
}

func TestDiagnosticTargetedReload(t *testing.T) {
	ctx := context.Background()
	e := diagnosticEnv(t)
	id := handoffInvite(t, e)
	if _, err := e.bot.db.Exec("UPDATE tg_invites SET recipient=301 WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	p, _, _, err := e.bot.previewInviteInput(ctx, id, 301, "A", control.InputRequest{Value: diagnosticYAML}, invitePreviewOptions{Diagnostic: diagnostics.Entry})
	if err != nil {
		t.Fatal(err)
	}
	inv, ln, err := e.bot.readInvite(ctx, id)
	if err != nil || inv.State != inviteStateOpen || inv.ClaimedBy != 301 || inv.Recipient != 301 {
		t.Fatal(err, inv.State, inv.ClaimedBy, inv.Recipient)
	}
	data := buildInviteContext(ctx, e.bot, ln, inv, 301, "invitee", true)
	if data.DraftPreview == nil || data.DraftPreview.DraftID != p.DraftID || data.Diagnostic != diagnostics.Entry {
		t.Fatal("missing targeted preview")
	}
	other := buildInviteContext(ctx, e.bot, ln, inv, 302, "invitee", true)
	if other.DraftPreview != nil || other.DraftID != "" || other.Diagnostic != "" {
		t.Fatal("preview reached wrong viewer")
	}
}

func TestDiagnosticFallbackGroupReport(t *testing.T) {
	ctx := context.Background()
	e := diagnosticEnv(t)
	setupGroup(t, e)
	launch := e.launchFor(t, 200, 19, "🏢 本群额度")
	e.send(200, "/start launch_"+launch)
	e.send(200, diagnosticYAML)
	ln, err := e.bot.readLaunch(ctx, launch)
	if err != nil || ln.Task == "" {
		t.Fatal(err)
	}
	e.dispatch(ln.Task)
	e.bot.drain(ctx)
	card := func() sentMessage { return e.api.cardAt(t, -10001, 19) }
	click := func(v string) { e.click(t, 200, card(), v) }
	e.api.mu.Lock()
	e.api.failEdit = true
	e.api.mu.Unlock()
	click(lblDiagnostic)
	click(lblDiagPickNode)
	if !strings.Contains(card().Text, "#1") || !strings.Contains(card().Text, "US Node") || !strings.Contains(card().Text, "JP Node") {
		t.Fatalf("diag-nodes missing node names: %s", card().Text)
	}
	click("📍 #2")
	click(diagnosticLabels[diagnostics.Entry])
	confirm := card()
	click(lblDiagBackReport)
	restored := card()
	if restored.ID == confirm.ID || !strings.Contains(restored.Text, "节点 4") {
		t.Fatal("missing original report", restored.Text)
	}
	e.click(t, 200, confirm, lblStartDiagnostic)
	click(lblDiagnostic)
	click(diagnosticLabels[diagnostics.Entry])
	confirm = card()
	other := confirm
	other.ThreadID = 20
	e.click(t, 200, other, lblStartDiagnostic)
	other = confirm
	other.ID = restored.ID
	e.click(t, 200, other, lblStartDiagnostic)
	jobs, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(jobs) != 1 {
		t.Fatal("stale or wrong topic started task", jobs, err)
	}
	click(lblStartDiagnostic)
	e.click(t, 200, confirm, lblStartDiagnostic)
	jobs, err = e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(jobs) != 2 {
		t.Fatal("replacement task count", jobs, err)
	}
}
