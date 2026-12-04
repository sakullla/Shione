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
			BaseURL:            fake.server.URL,
			FileBaseURL:        fake.server.URL + "/file",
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

	// Sending raw YAML in private chat performs 1-step direct launch (no /preview or /run needed).
	if err := bot.HandleUpdate(ctx, telegram.Update{
		UpdateID: 1,
		Message: &telegram.Message{
			From: &telegram.User{ID: 3003},
			Chat: telegram.Chat{ID: 3003},
			Text: workingOnlyYAML(proxy.Port()),
		},
	}); err != nil {
		t.Fatalf("handle direct YAML update: %v", err)
	}

	var taskID string
	waitFor(t, 10*time.Second, "direct launch creates task", func() bool {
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
	photo := fake.photosSnapshot()[0]
	imgCfg, err := png.DecodeConfig(bytes.NewReader(photo.Data))
	if err != nil {
		t.Fatalf("delivered report is not a valid PNG: %v", err)
	}
	if imgCfg.Width < 1000 || imgCfg.Height <= 0 {
		t.Fatalf("expected 2x HiDPI report dimensions, got %dx%d", imgCfg.Width, imgCfg.Height)
	}
}
