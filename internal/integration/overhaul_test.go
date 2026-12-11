package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/agent"
	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/telegram"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestStandaloneDirectLaunchCustomProbeAndReportCustomization(t *testing.T) {
	ctx := context.Background()
	proxy := newTestSocks5(t)
	target := newTestTarget(t)

	// Custom streaming service mock reached through the SOCKS5 proxy node.
	customSite := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Client-Mark") != "shione" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("blocked"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"available":true,"country":"SG"}`))
	}))
	defer customSite.Close()

	app, err := Start(ctx, Config{
		Role:    RoleStandalone,
		DataDir: t.TempDir(),
		Control: Control{
			Listen:       "127.0.0.1:0",
			Admins:       []string{"root"},
			AutoDispatch: boolPtr(true),
			APIAuth: APIAuth{
				Mode: "bearer",
				Tokens: map[string]string{
					"root-token":  "root",
					"alice-token": "alice",
				},
			},
		},
		Users:   []User{{ID: "alice", Grant: true}},
		Targets: latencyTargets(target),
	})
	if err != nil {
		t.Fatalf("start standalone: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	base := app.ControlURL()
	client := &http.Client{Timeout: 30 * time.Second}

	// 1. Admin creates a custom HTTP service probe rule via HTTP API.
	probe := model.CustomProbe{
		ID:             "sg_stream",
		Name:           "SG Stream",
		Description:    "Integration test custom HTTP probe",
		Enabled:        true,
		Order:          1,
		URL:            customSite.URL,
		Method:         http.MethodGet,
		Headers:        map[string]string{"X-Client-Mark": "shione"},
		TimeoutSeconds: 5,
		Full:           model.ProbeMatch{StatusCodes: []int{200}, BodyRegex: `"available":true`},
		Restricted:     model.ProbeMatch{StatusCodes: []int{403}, BodyRegex: `blocked`},
		RegionRegex:    `"country":"([A-Z]{2})"`,
		RegionSource:   "body",
	}
	var createdProbe model.CustomProbe
	if code := postJSON(t, client, base+"/v1/admin/probes", "root-token", probe, &createdProbe); code != http.StatusCreated {
		t.Fatalf("create custom probe status = %d", code)
	}

	// 2. User fetches GET /v1/catalog and sees the new custom probe enabled.
	var cat control.CatalogView
	if code := getJSON(t, client, base+"/v1/catalog", "alice-token", &cat); code != http.StatusOK {
		t.Fatalf("GET /v1/catalog status = %d", code)
	}
	foundInCatalog := false
	for _, item := range cat.Items {
		if item.ID == "service.custom.sg_stream" && item.Enabled && item.Label == "SG Stream" {
			foundInCatalog = true
			break
		}
	}
	if !foundInCatalog {
		t.Fatalf("custom probe not offered in catalog: %+v", cat.Items)
	}

	// 3. User launches atomic one-step direct test (no Backends specified -> auto-selects online local backend).
	var created model.TaskStatus
	if code := postJSON(t, client, base+"/v1/tasks", "alice-token", control.SubmitRequest{
		Direct: true,
		Input:  control.InputRequest{Kind: model.InputNativeYAML, Value: workingOnlyYAML(proxy.Port())},
		Items:  []string{engine.ItemTCPPing, "service.custom.sg_stream"},
	}, &created); code != http.StatusCreated {
		t.Fatalf("direct submit status = %d", code)
	}

	var final model.TaskStatus
	waitFor(t, 30*time.Second, "direct task terminal", func() bool {
		if getJSON(t, client, base+"/v1/tasks/"+created.TaskID, "alice-token", &final) != http.StatusOK {
			return false
		}
		return final.State.Terminal()
	})
	if final.State != model.TaskCompleted {
		t.Fatalf("direct task state = %s failure=%+v", final.State, final.Failure)
	}

	var result control.TaskResult
	if code := getJSON(t, client, base+"/v1/tasks/"+created.TaskID+"/result", "alice-token", &result); code != http.StatusOK {
		t.Fatalf("result status = %d", code)
	}
	nodeID := nodeIDByName(result.ResultSet, "Working")
	m, ok := result.Find(nodeID, "service.custom.sg_stream", app.Config().Backend.ID)
	if !ok {
		t.Fatalf("missing custom probe measurement in result: %+v", result.Measurements)
	}
	if m.Status != model.StatusSuccess || m.ServiceRegion != "SG" || !strings.Contains(m.Text, "新加坡") {
		t.Fatalf("custom probe measurement = %+v, want full unlock in SG", m)
	}

	// Verify traffic actually traversed the SOCKS5 proxy node.
	if proxy.hits(strings.TrimPrefix(customSite.URL, "http://")) == 0 {
		t.Fatalf("expected custom probe traffic to dial through SOCKS5 proxy")
	}

	// 4. Delete the custom probe rule and confirm historical result + customized 2x dark PNG still render.
	delReq, _ := http.NewRequest(http.MethodDelete, base+"/v1/admin/probes/sg_stream", nil)
	delReq.Header.Set("Authorization", "Bearer root-token")
	delResp, err := client.Do(delReq)
	if err != nil || delResp.StatusCode != http.StatusOK {
		t.Fatalf("delete custom probe err=%v resp=%v", err, delResp)
	}
	delResp.Body.Close()

	pngReq, _ := http.NewRequest(http.MethodGet, base+"/v1/tasks/"+created.TaskID+"/report.png?theme=dark&scale=2&title=OverhaulCheck&brand=ShioneQA", nil)
	pngReq.Header.Set("Authorization", "Bearer alice-token")
	pngResp, err := client.Do(pngReq)
	if err != nil {
		t.Fatalf("fetch dark 2x report.png: %v", err)
	}
	defer pngResp.Body.Close()
	if pngResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(pngResp.Body)
		t.Fatalf("dark 2x report.png status = %d body = %s", pngResp.StatusCode, body)
	}
	pngData, _ := io.ReadAll(pngResp.Body)
	imgCfg, err := png.DecodeConfig(bytes.NewReader(pngData))
	if err != nil || imgCfg.Width < 1000 || imgCfg.Height <= 0 {
		t.Fatalf("decoded 2x dark PNG = %dx%d err=%v", imgCfg.Width, imgCfg.Height, err)
	}
}

func TestAgentHotSyncReceivesTargetsAndCustomProbes(t *testing.T) {
	ctx := context.Background()
	app, err := Start(ctx, Config{
		Role:    RoleControl,
		DataDir: t.TempDir(),
		Control: Control{
			Listen:       "127.0.0.1:0",
			Admins:       []string{"root"},
			AutoDispatch: boolPtr(true),
			APIAuth: APIAuth{
				Mode:   "bearer",
				Tokens: map[string]string{"root-token": "root"},
			},
		},
	})
	if err != nil {
		t.Fatalf("start control: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	issued, err := app.Controller().CreateAgentEnrollment(ctx, "root", control.AgentEnrollmentInput{Name: "edge-sync"})
	if err != nil {
		t.Fatal(err)
	}

	agentDir := t.TempDir()
	agentCtx, cancelAgent := context.WithCancel(ctx)
	connected := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		done <- agent.Run(agentCtx, agent.Options{
			DataDir:       agentDir,
			Server:        app.ControlURL(),
			Code:          issued.Code,
			Log:           io.Discard,
			WorkerHandler: func(exec worker.Executor) http.Handler { return NewWorkerServer(exec, "") },
			OnConnect: func() {
				select {
				case connected <- struct{}{}:
				default:
				}
			},
		})
	}()
	t.Cleanup(func() {
		cancelAgent()
		<-done
	})

	select {
	case <-connected:
	case <-time.After(10 * time.Second):
		t.Fatal("agent did not connect")
	}

	// Update shared targets and add a custom probe via Controller; agent must persist both via PUT /agent/config.
	if _, err := app.Controller().SaveTargets(ctx, "root", []control.TargetSpec{
		{Purpose: "latency", URL: "https://www.gstatic.com/generate_204"},
	}); err != nil {
		t.Fatalf("SaveTargets: %v", err)
	}
	if _, err := app.Controller().CreateCustomProbe(ctx, "root", model.CustomProbe{
		ID:      "agent_probe",
		Name:    "Agent Probe",
		Enabled: true,
		URL:     "https://example.com/probe",
		Full:    model.ProbeMatch{StatusCodes: []int{200}},
	}); err != nil {
		t.Fatalf("CreateCustomProbe: %v", err)
	}

	waitFor(t, 10*time.Second, "agent state receives synced targets and custom probes", func() bool {
		st, ok, err := agent.LoadState(agentDir)
		if err != nil || !ok {
			return false
		}
		if len(st.Targets) != 1 || st.Targets[0].URL != "https://www.gstatic.com/generate_204" {
			return false
		}
		for _, p := range st.CustomProbes {
			if p.ID == "agent_probe" {
				return true
			}
		}
		return false
	})
	// Verify JSON encoding/decoding sanity of catalog for the synced agent.
	var cat control.CatalogView
	if code := getJSON(t, &http.Client{Timeout: 10 * time.Second}, app.ControlURL()+"/v1/catalog", "root-token", &cat); code != http.StatusOK {
		t.Fatalf("GET /v1/catalog status = %d", code)
	}
	raw, _ := json.Marshal(cat.BackendItems)
	if !strings.Contains(string(raw), `"service.custom.agent_probe":"available"`) || !strings.Contains(string(raw), `"latency.tcp":"available"`) {
		t.Fatalf("agent backend items not accurately reported: %s", string(raw))
	}
}

func TestTelegramPrivateChatOneStepDirectLaunchToReport(t *testing.T) {
	ctx := context.Background()
	proxy := newTestSocks5(t)
	target := newTestTarget(t)
	fake := newFakeTelegram(t, "bot-token")

	var (
		cardMu   sync.Mutex
		sentText []string
		hasStop  bool
	)
	tgProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body.Close()
		req, err := http.NewRequestWithContext(r.Context(), r.Method, fake.server.URL+r.URL.RequestURI(), bytes.NewReader(body))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		req.Header = r.Header.Clone()
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		respBody, _ := io.ReadAll(resp.Body)
		if strings.HasSuffix(r.URL.Path, "/sendMessage") || strings.HasSuffix(r.URL.Path, "/editMessageText") {
			var sent struct {
				Text        string `json:"text"`
				ReplyMarkup struct {
					InlineKeyboard [][]struct {
						Text         string `json:"text"`
						CallbackData string `json:"callback_data"`
					} `json:"inline_keyboard"`
				} `json:"reply_markup"`
			}
			if json.Unmarshal(body, &sent) == nil {
				cardMu.Lock()
				sentText = append(sentText, sent.Text)
				for _, row := range sent.ReplyMarkup.InlineKeyboard {
					for _, btn := range row {
						if strings.Contains(btn.Text, "中止") {
							hasStop = true
						}
					}
				}
				cardMu.Unlock()
			}
		}
		for k, vv := range resp.Header {
			for _, v := range vv {
				w.Header().Add(k, v)
			}
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(respBody)
	}))
	t.Cleanup(tgProxy.Close)

	app, err := Start(ctx, Config{
		Role:    RoleStandalone,
		DataDir: t.TempDir(),
		Control: Control{
			Listen:       "127.0.0.1:0",
			Admins:       []string{"3003"},
			AutoDispatch: boolPtr(true),
			APIAuth: APIAuth{
				Mode:   "bearer",
				Tokens: map[string]string{"bot-direct-token": "3003"},
			},
		},
		Telegram: Telegram{
			Token:              "bot-token",
			BaseURL:            tgProxy.URL,
			FileBaseURL:        tgProxy.URL + "/file",
			PollTimeoutSeconds: 1,
		},
		Targets: []Target{{Purpose: "latency", URL: target.URL}},
	})
	if err != nil {
		t.Fatalf("start telegram standalone: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })
	bot := app.Bot()
	if bot == nil {
		t.Fatal("telegram bot was not started")
	}

	// Sending raw YAML in private chat with a single unambiguous online backend
	// launches immediately in one step (no confirmation card) and delivers the 2x PNG report.
	if err := bot.HandleUpdate(ctx, telegram.Update{
		UpdateID: 1,
		Message: &telegram.Message{
			From: &telegram.User{ID: 3003},
			Chat: telegram.Chat{ID: 3003},
			Text: workingOnlyYAML(proxy.Port()),
		},
	}); err != nil {
		t.Fatalf("handle raw YAML update: %v", err)
	}

	var taskID string
	waitFor(t, 10*time.Second, "raw DM YAML directly creates task", func() bool {
		jobs, err := app.Controller().Tasks(ctx, "3003")
		if err != nil || len(jobs) != 1 {
			return false
		}
		taskID = jobs[0].TaskID
		return true
	})

	var final model.TaskStatus
	waitFor(t, 30*time.Second, "direct telegram task completion", func() bool {
		st, err := app.Controller().Status(ctx, "3003", taskID)
		if err != nil {
			return false
		}
		final = st
		return st.State.Terminal()
	})
	if final.State != model.TaskCompleted {
		t.Fatalf("direct telegram task state = %s failure=%+v", final.State, final.Failure)
	}

	waitFor(t, 10*time.Second, "auto-delivered 2x PNG report", func() bool {
		return len(fake.photosSnapshot()) > 0
	})
	cardMu.Lock()
	sawStop := hasStop
	cardsCopy := append([]string(nil), sentText...)
	cardMu.Unlock()
	if !sawStop {
		// Fast local task may still emit a live progress card with stop button before completion;
		// ensure at least one status/result card was sent without a stale confirmation card.
		for _, txt := range cardsCopy {
			if strings.Contains(txt, "准备就绪") {
				t.Fatalf("direct DM launch unexpectedly stopped on confirmation card: %q", txt)
			}
		}
		if len(cardsCopy) == 0 {
			t.Fatalf("expected progress/result card to be sent for direct DM launch")
		}
	}

	photo := fake.photosSnapshot()[0]
	imgCfg, err := png.DecodeConfig(bytes.NewReader(photo.Data))
	if err != nil {
		t.Fatalf("delivered report is not a valid PNG: %v", err)
	}
	if imgCfg.Width < 1000 || imgCfg.Height <= 0 {
		t.Fatalf("expected 2x HiDPI report dimensions, got %dx%d", imgCfg.Width, imgCfg.Height)
	}

	// Explicit /preview still inspects the session input without auto-starting a second task.
	if err := bot.HandleUpdate(ctx, telegram.Update{
		UpdateID: 2,
		Message: &telegram.Message{
			From: &telegram.User{ID: 3003},
			Chat: telegram.Chat{ID: 3003},
			Text: "/preview",
		},
	}); err != nil {
		t.Fatalf("handle /preview update: %v", err)
	}
	if jobs, err := app.Controller().Tasks(ctx, "3003"); err != nil || len(jobs) != 1 {
		t.Fatalf("/preview unexpectedly started another task: jobs=%d err=%v", len(jobs), err)
	}
	cardMu.Lock()
	var sawPreview bool
	for _, txt := range sentText {
		if strings.Contains(txt, "测试预览") {
			sawPreview = true
			break
		}
	}
	cardMu.Unlock()
	if !sawPreview {
		t.Fatalf("explicit /preview did not render preview card; sent=%v", sentText)
	}
}

func TestOverhaulEndToEndContracts(t *testing.T) {
	ctx := context.Background()
	proxy := newTestSocks5(t)
	target := newTestTarget(t)

	headerProbe := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-First") != "one" || r.Header.Get("X-Second") != "two" {
			http.Error(w, "missing multiline headers", http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer headerProbe.Close()

	app, err := Start(ctx, Config{
		Role:    RoleStandalone,
		DataDir: t.TempDir(),
		Control: Control{
			Listen:       "127.0.0.1:0",
			Admins:       []string{"root"},
			AutoDispatch: boolPtr(true),
			APIAuth: APIAuth{
				Mode: "bearer",
				Tokens: map[string]string{
					"root-token":  "root",
					"alice-token": "alice",
				},
			},
		},
		Users:   []User{{ID: "alice", Grant: true}},
		Targets: latencyTargets(target),
	})
	if err != nil {
		t.Fatalf("start standalone: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	base := app.ControlURL()
	client := &http.Client{Timeout: 30 * time.Second}

	// 1. Submit direct task with 1 working node + 1 dead node -> partial completion.
	mixedYAML := workingOnlyYAML(proxy.Port()) + "\n  - {name: DeadNode, type: socks5, server: 127.0.0.1, port: 1}\n"
	var first model.TaskStatus
	if code := postJSON(t, client, base+"/v1/tasks", "alice-token", control.SubmitRequest{
		Direct: true,
		Input:  control.InputRequest{Kind: model.InputNativeYAML, Value: mixedYAML},
		Items:  []string{engine.ItemTCPPing},
	}, &first); code != http.StatusCreated {
		t.Fatalf("mixed direct submit status = %d", code)
	}
	var firstFinal model.TaskStatus
	waitFor(t, 30*time.Second, "mixed task terminal", func() bool {
		return getJSON(t, client, base+"/v1/tasks/"+first.TaskID, "alice-token", &firstFinal) == http.StatusOK && firstFinal.State.Terminal()
	})
	if firstFinal.State != model.TaskPartial {
		t.Fatalf("mixed task state = %s, want partial", firstFinal.State)
	}

	// 2. Fetch report PNG in both zh and en languages -> valid distinct PNGs.
	fetchPNG := func(lang string) []byte {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, base+"/v1/tasks/"+first.TaskID+"/report.png?lang="+lang, nil)
		req.Header.Set("Authorization", "Bearer alice-token")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("fetch report.png lang=%s: %v", lang, err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("report.png lang=%s status=%d body=%s", lang, resp.StatusCode, b)
		}
		if _, err := png.DecodeConfig(bytes.NewReader(b)); err != nil {
			t.Fatalf("report.png lang=%s invalid PNG: %v", lang, err)
		}
		return b
	}
	zhPNG := fetchPNG("zh")
	enPNG := fetchPNG("en")
	if bytes.Equal(zhPNG, enPNG) {
		t.Fatalf("expected lang=en and lang=zh PNG reports to differ")
	}

	// 3. Failed-only retest runs ONLY DeadNode (1 node instead of 2).
	var retested model.TaskStatus
	if code := postJSON(t, client, base+"/v1/tasks/"+first.TaskID+"/retest", "alice-token", map[string]any{"failed_only": true}, &retested); code != http.StatusCreated {
		t.Fatalf("failed-only retest status = %d", code)
	}
	var retestFinal model.TaskStatus
	waitFor(t, 30*time.Second, "failed-only retest terminal", func() bool {
		return getJSON(t, client, base+"/v1/tasks/"+retested.TaskID, "alice-token", &retestFinal) == http.StatusOK && retestFinal.State.Terminal()
	})
	var retestRes control.TaskResult
	if code := getJSON(t, client, base+"/v1/tasks/"+retested.TaskID+"/result", "alice-token", &retestRes); code != http.StatusOK {
		t.Fatalf("retest result status = %d", code)
	}
	if len(retestRes.NodeOrder) != 1 || retestRes.NodeNames[retestRes.NodeOrder[0]] != "DeadNode" {
		t.Fatalf("failed-only retest nodes = %v (%v), want [DeadNode]", retestRes.NodeOrder, retestRes.NodeNames)
	}

	// 4. Batch delete removes both tasks while conserving monthly usage (tasks == 2).
	var batchOut struct {
		Deleted int      `json:"deleted"`
		Skipped []string `json:"skipped"`
	}
	if code := postJSON(t, client, base+"/v1/tasks/batch-delete", "alice-token", map[string]any{
		"task_ids": []string{first.TaskID, retested.TaskID},
	}, &batchOut); code != http.StatusOK || batchOut.Deleted != 2 {
		t.Fatalf("batch-delete code=%d out=%+v", code, batchOut)
	}
	var usage struct {
		Used struct {
			Tasks int `json:"tasks"`
		} `json:"used"`
	}
	if code := getJSON(t, client, base+"/v1/usage", "alice-token", &usage); code != http.StatusOK || usage.Used.Tasks != 2 {
		t.Fatalf("usage after batch-delete code=%d used.tasks=%d, want 2", code, usage.Used.Tasks)
	}

	// 5. Admin single-target connectivity test with multiline HTTPHeader.
	var testOut struct {
		OK         bool   `json:"ok"`
		StatusCode int    `json:"status_code"`
		Error      string `json:"error"`
	}
	if code := postJSON(t, client, base+"/v1/admin/settings/targets/test", "root-token", map[string]any{
		"purpose":     "latency",
		"url":         headerProbe.URL,
		"http_header": "X-First: one\nX-Second: two",
	}, &testOut); code != http.StatusOK || !testOut.OK || testOut.StatusCode != http.StatusNoContent {
		t.Fatalf("targets/test code=%d out=%+v", code, testOut)
	}

	// 6. Admin scripts CRUD + built-in deletion guard (409).
	var scriptOut map[string]any
	if code := postJSON(t, client, base+"/v1/admin/scripts", "root-token", map[string]any{
		"id":      "e2e_script",
		"name":    "E2E Script",
		"item_id": "script.e2e",
		"version": "1",
		"source":  "echo hello",
		"enabled": true,
	}, &scriptOut); code != http.StatusCreated && code != http.StatusOK {
		t.Fatalf("create script code=%d", code)
	}
	var gotScript map[string]any
	if code := getJSON(t, client, base+"/v1/admin/scripts/e2e_script", "root-token", &gotScript); code != http.StatusOK || gotScript["code"] != "echo hello" {
		t.Fatalf("get script code=%d out=%+v", code, gotScript)
	}
	putBody, _ := json.Marshal(map[string]any{
		"name":    "E2E Script Updated",
		"item_id": "script.e2e",
		"version": "2",
		"code":    "echo updated",
		"enabled": false,
	})
	putReq, _ := http.NewRequest(http.MethodPut, base+"/v1/admin/scripts/e2e_script", bytes.NewReader(putBody))
	putReq.Header.Set("Authorization", "Bearer root-token")
	putReq.Header.Set("Content-Type", "application/json")
	putResp, err := client.Do(putReq)
	if err != nil || putResp.StatusCode != http.StatusOK {
		t.Fatalf("update script err=%v resp=%v", err, putResp)
	}
	putResp.Body.Close()

	delReq, _ := http.NewRequest(http.MethodDelete, base+"/v1/admin/scripts/e2e_script", nil)
	delReq.Header.Set("Authorization", "Bearer root-token")
	delResp, err := client.Do(delReq)
	if err != nil || delResp.StatusCode != http.StatusOK {
		t.Fatalf("delete script err=%v resp=%v", err, delResp)
	}
	delResp.Body.Close()

	// Built-in script cannot be deleted -> 409 Conflict.
	delBuiltinReq, _ := http.NewRequest(http.MethodDelete, base+"/v1/admin/scripts/"+engine.ExampleExportScriptID, nil)
	delBuiltinReq.Header.Set("Authorization", "Bearer root-token")
	delBuiltinResp, err := client.Do(delBuiltinReq)
	if err != nil {
		t.Fatalf("delete built-in script err=%v", err)
	}
	delBuiltinResp.Body.Close()
	if delBuiltinResp.StatusCode != http.StatusConflict {
		t.Fatalf("delete built-in script status = %d, want 409", delBuiltinResp.StatusCode)
	}

	// 7. Admin audit query with filters populates actor_name.
	var auditRows []map[string]any
	if code := getJSON(t, client, base+"/v1/admin/audit?action=script.delete&limit=10&offset=0", "root-token", &auditRows); code != http.StatusOK || len(auditRows) == 0 {
		t.Fatalf("audit filter code=%d rows=%+v", code, auditRows)
	}
	if _, ok := auditRows[0]["actor_name"]; !ok {
		t.Fatalf("audit row missing actor_name: %+v", auditRows[0])
	}
}
