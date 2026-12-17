package telegram

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

type t5VersionProbeExec struct {
	version string
	probed  atomic.Int32
}

func (v *t5VersionProbeExec) Run(context.Context, worker.ExecRequest) (worker.ExecResult, error) {
	return worker.ExecResult{}, nil
}

func (v *t5VersionProbeExec) Status(context.Context, string, string, int) (worker.ExecStatus, error) {
	return worker.ExecStatus{State: worker.ExecUnknown}, nil
}

func (v *t5VersionProbeExec) ProbeVersion(context.Context) (string, error) {
	v.probed.Add(1)
	time.Sleep(2 * time.Millisecond)
	return v.version, nil
}

type t5MockApplier struct {
	reverseConnected map[string]bool
}

func (a *t5MockApplier) ApplyTelegram(context.Context, control.TelegramSettings) error { return nil }
func (a *t5MockApplier) ApplyCompat(context.Context, control.CompatSettings) error     { return nil }
func (a *t5MockApplier) ApplyRemoteTokens(map[string]string)                           {}
func (a *t5MockApplier) ApplyKoipySlaves(map[string]control.KoipySlaveRecord) error    { return nil }
func (a *t5MockApplier) KoipyReverseHandler(string) http.Handler                       { return nil }
func (a *t5MockApplier) KoipyReverseConnected(id string) bool                          { return a.reverseConnected[id] }
func (a *t5MockApplier) StaticKoipySlaves() map[string]control.KoipySlaveRecord        { return nil }
func (a *t5MockApplier) RuntimeStatus() control.RuntimeStatus                          { return control.RuntimeStatus{} }
func (a *t5MockApplier) DefaultTelegram() control.TelegramSettings                     { return control.TelegramSettings{} }
func (a *t5MockApplier) DefaultCompat() control.CompatSettings                         { return control.CompatSettings{} }

func TestCodeItemDisabledLocalizationAndNextSteps(t *testing.T) {
	// 1. localizeControlError with []string details (the exact screenshot failure shape)
	rawErr := &control.RequestError{
		Code:    control.CodeItemDisabled,
		Message: "selected test item is not available",
		Details: []string{engine.ItemExitIP, engine.ItemNodeEntry},
	}
	zh := localizeControlError(langZH, rawErr)
	if strings.Contains(zh, "操作未完成") || strings.Contains(zh, engine.ItemExitIP) || strings.Contains(zh, engine.ItemNodeEntry) {
		t.Fatalf("localizeControlError(ZH) leaked fallback or raw IDs: %q", zh)
	}
	if !strings.Contains(zh, "出口 IP 与地区") || !strings.Contains(zh, "节点入口解析") {
		t.Fatalf("localizeControlError(ZH) missing localized item names: %q", zh)
	}

	en := localizeControlError(langEN, rawErr)
	if hasHan(en) || strings.Contains(en, engine.ItemExitIP) || strings.Contains(en, engine.ItemNodeEntry) {
		t.Fatalf("localizeControlError(EN) leaked Chinese or raw IDs: %q", en)
	}
	if !strings.Contains(en, "Exit IP &amp; region") || !strings.Contains(en, "Node entry lookup") {
		t.Fatalf("localizeControlError(EN) missing localized item names: %q", en)
	}

	// 2. localizeControlError with DirectLaunchDiagnostics + service/custom/script IDs
	diagErr := &control.RequestError{
		Code:    control.CodeItemDisabled,
		Message: "selected test item is not available",
		Details: control.DirectLaunchDiagnostics{
			Unavailable: []string{engine.ItemUpload, engine.ServiceBilibili, "custom.demo", "script.demo"},
		},
	}
	zhDiag := localizeControlError(langZH, diagErr)
	for _, want := range []string{"上传速度", "哔哩哔哩", "自定义探测（demo）", "自定义脚本（demo）"} {
		if !strings.Contains(zhDiag, want) {
			t.Fatalf("localizeControlError(ZH, diag) missing %q: %q", want, zhDiag)
		}
	}
	enDiag := localizeControlError(langEN, diagErr)
	if hasHan(enDiag) {
		t.Fatalf("localizeControlError(EN, diag) contains Chinese: %q", enDiag)
	}
	for _, want := range []string{"Upload speed", "Bilibili", "Custom probe (demo)", "Custom script (demo)"} {
		if !strings.Contains(enDiag, want) {
			t.Fatalf("localizeControlError(EN, diag) missing %q: %q", want, enDiag)
		}
	}

	// 3. localizeControlError with empty details
	emptyErr := &control.RequestError{Code: control.CodeItemDisabled, Message: "selected test item is not available"}
	if got := localizeControlError(langZH, emptyErr); strings.Contains(got, "操作未完成") || !strings.Contains(got, "不支持") {
		t.Fatalf("localizeControlError(ZH, empty) = %q", got)
	}
	if got := localizeControlError(langEN, emptyErr); hasHan(got) || !strings.Contains(got, "not support") {
		t.Fatalf("localizeControlError(EN, empty) = %q", got)
	}

	// 4. errorNextSteps returns actionable switch-backend + items + home buttons
	steps := errorNextSteps(rawErr)
	if len(steps) != 2 || len(steps[0]) != 2 || steps[0][0].command != "backends" || steps[0][1].command != "items" || steps[1][0].command != "home" {
		t.Fatalf("errorNextSteps(CodeItemDisabled) = %+v", steps)
	}

	// 5. directBlockHint renders localized item names for both []string and DirectLaunchDiagnostics
	e := newBotEnv(t, false)
	hintZH := e.bot.directBlockHint(langZH, rawErr)
	if strings.Contains(hintZH, engine.ItemExitIP) || !strings.Contains(hintZH, "出口 IP 与地区") || !strings.Contains(hintZH, "节点入口解析") {
		t.Fatalf("directBlockHint(ZH) = %q", hintZH)
	}
	hintEN := e.bot.directBlockHint(langEN, diagErr)
	if hasHan(hintEN) || strings.Contains(hintEN, engine.ItemUpload) || !strings.Contains(hintEN, "Upload speed") {
		t.Fatalf("directBlockHint(EN) = %q", hintEN)
	}

	// 6. handleDirectLaunchFailure renders localized item names even when sess.Offered is empty
	ctx := context.Background()
	sess := &session{Actor: "200", TGID: 200, ChatID: 200, Key: "personal", lang: langZH}
	if err := e.bot.handleDirectLaunchFailure(ctx, sess, rawErr); err != nil {
		t.Fatal(err)
	}
	card := e.api.cardAt(t, 200, 0)
	if strings.Contains(card.Text, engine.ItemExitIP) || strings.Contains(card.Text, engine.ItemNodeEntry) {
		t.Fatalf("handleDirectLaunchFailure leaked raw IDs: %q", card.Text)
	}
	if !strings.Contains(card.Text, "出口 IP 与地区") || !strings.Contains(card.Text, "节点入口解析") {
		t.Fatalf("handleDirectLaunchFailure missing localized labels: %q", card.Text)
	}
	findButton(t, card, lblDropUnavailable)
	findButton(t, card, lblItems)
	findButton(t, card, lblSwitchBackend)
}

func TestScopedPresetPickersExclusiveCommandsAndAvailabilityNote(t *testing.T) {
	ctx := context.Background()

	// Part 1: directBackendPickCard + pick-direct-preset + /uspeed & /topo RequiredItems
	t.Run("direct picker scopes presets and /uspeed /topo pass RequiredItems", func(t *testing.T) {
		e := newBotEnv(t, false)
		// b1 (default in newBotEnv) has latency + download only (NO upload, NO topology).
		// b2 has latency + download + upload + exit_echo.
		if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
			ID: "b2", Name: "全能机", Kind: model.BackendLocal, State: model.BackendOnline,
			Targets: []engine.Target{
				{Purpose: "latency", URL: "http://127.0.0.1:9"},
				{Purpose: "download", URL: "http://127.0.0.1:9/dl", SizeBytes: 1024},
				{Purpose: "upload", URL: "http://127.0.0.1:9/ul", SizeBytes: 1024},
				{Purpose: "exit_echo", URL: "http://127.0.0.1:9/ip"},
			},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 2}); err != nil {
			t.Fatal(err)
		}

		// Sending YAML with 2 unpinned online backends opens directBackendPickCard.
		e.send(200, nativeYAML)
		pickCard := e.api.cardAt(t, 200, 0)
		if !strings.Contains(pickCard.Text, "请先选择测速后端") {
			t.Fatalf("expected backend picker, got %q", pickCard.Text)
		}
		// Switch to multi-select and select ONLY b1 (lacks upload & topology).
		e.click(t, 200, pickCard, lblMultiSelectBackend)
		multiCard := e.api.cardAt(t, 200, 0)
		e.click(t, 200, multiCard, "○ 🟢 本地")
		scopedCard := e.api.cardAt(t, 200, 0)
		for _, row := range scopedCard.Markup.Rows {
			for _, btn := range row {
				if strings.Contains(btn.Text, "上传测速") || strings.Contains(btn.Text, "拓扑分析") {
					t.Fatalf("directBackendPickCard leaked unsupported preset %q for b1-only selection", btn.Text)
				}
			}
		}

		// Attempting pick-direct-preset with "uspeed" while s.Backends=["b1"] must not adopt uspeed.
		s, err := e.bot.loadSession(ctx, "200", 200, "personal")
		if err != nil {
			t.Fatal(err)
		}
		origPreset := s.PickPresetID
		cat, err := e.ctrl.LightCatalog(ctx, "200", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		// Register a synthetic callback for pick-direct-preset=uspeed on the current session.
		keys, err := e.bot.keys(ctx, s, [][]choice{{{"probe-uspeed", "pick-direct-preset", "uspeed"}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.bot.HandleUpdate(ctx, Update{CallbackQuery: &CallbackQuery{
			ID:      "cb-preset-b1",
			From:    &User{ID: 200},
			Message: &Message{MessageID: scopedCard.ID, Chat: Chat{ID: 200, Type: "private"}},
			Data:    keys[0][0].Data,
		}}); err != nil {
			t.Fatal(err)
		}
		sAfter, err := e.bot.loadSession(ctx, "200", 200, "personal")
		if err != nil {
			t.Fatal(err)
		}
		if sAfter.PickPresetID == "uspeed" || sAfter.PickPresetID != origPreset {
			t.Fatalf("pick-direct-preset adopted unsupported uspeed on b1: got %q want %q", sAfter.PickPresetID, origPreset)
		}

		// Now toggle b2 on -> uspeed and topology presets appear.
		e.click(t, 200, e.api.cardAt(t, 200, 0), "○ 🟢 全能机")
		bothCard := e.api.cardAt(t, 200, 0)
		hasUspeed := false
		for _, row := range bothCard.Markup.Rows {
			for _, btn := range row {
				if strings.Contains(btn.Text, "上传测速") {
					hasUspeed = true
				}
			}
		}
		if !hasUspeed {
			t.Fatalf("expected 上传测速 preset button once b2 is selected, rows=%+v", bothCard.Markup.Rows)
		}

		// Exclusive /uspeed: open backend picker (unpinned b1+b2) and pick b1 (lacks upload).
		// Must fail with CodeItemDisabled + localized "上传速度" instead of degrading to TCP ping.
		e.send(200, "/uspeed "+nativeYAML)
		uspeedPick := e.api.cardAt(t, 200, 0)
		e.click(t, 200, uspeedPick, "🟢 本地")
		uspeedErr := e.api.cardAt(t, 200, 0).Text
		if !strings.Contains(uspeedErr, "上传速度") || strings.Contains(uspeedErr, engine.ItemUpload) {
			t.Fatalf("/uspeed on b1 should fail with localized 上传速度, got %q", uspeedErr)
		}
		if len(e.tasks("200")) != 0 {
			t.Fatalf("/uspeed on upload-less b1 must create 0 tasks, got %d", len(e.tasks("200")))
		}

		// Exclusive /topo: open backend picker and pick b1 (lacks topology).
		// Must fail with CodeItemDisabled + localized topology label, 0 tasks created.
		e.send(200, "/topo "+nativeYAML)
		topoPick := e.api.cardAt(t, 200, 0)
		e.click(t, 200, topoPick, "🟢 本地")
		topoErr := e.api.cardAt(t, 200, 0).Text
		if (!strings.Contains(topoErr, "节点入口解析") && !strings.Contains(topoErr, "出口 IP 与地区")) ||
			strings.Contains(topoErr, engine.ItemNodeEntry) || strings.Contains(topoErr, engine.ItemExitIP) {
			t.Fatalf("/topo on b1 should fail with localized topology item, got %q", topoErr)
		}
		if len(e.tasks("200")) != 0 {
			t.Fatalf("/topo on topology-less b1 must create 0 tasks, got %d", len(e.tasks("200")))
		}
		_ = cat
	})

	// Part 2: gs-pick-preset scopes LightCatalog to staged.Backends
	t.Run("gs-pick-preset scopes LightCatalog to staged backends", func(t *testing.T) {
		e := newBotEnv(t, false)
		if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
			ID: "b2", Name: "全能机", Kind: model.BackendLocal, State: model.BackendOnline,
			Targets: []engine.Target{
				{Purpose: "latency", URL: "http://127.0.0.1:9"},
				{Purpose: "upload", URL: "http://127.0.0.1:9/ul", SizeBytes: 1024},
				{Purpose: "exit_echo", URL: "http://127.0.0.1:9/ip"},
			},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
			ID: "-10001", Name: "测试群", Enabled: true,
			Backends: []string{"b1", "b2"},
			Limits:   control.GroupLimits{Tasks: -1, UploadBytes: -1, DownloadBytes: -1},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 2}); err != nil {
			t.Fatal(err)
		}

		// Trigger a staged group source via /test@TestBot with 2 unpinned backends,
		// then pin staged.Backends = ["b1"] (no upload) and tap gs-pick-preset=uspeed.
		e.groupMsg(t, &Message{MessageID: 55, From: &User{ID: 200}, ThreadID: 0, Text: "/test@TestBot " + nativeYAML})
		var sourceID string
		if err := e.bot.db.QueryRow("SELECT id FROM tg_group_sources ORDER BY rowid DESC LIMIT 1").Scan(&sourceID); err != nil {
			t.Fatal(err)
		}
		staged, _, _, _, err := e.bot.readGroupSource(ctx, -10001, sourceID)
		if err != nil {
			t.Fatal(err)
		}
		staged.Backends = []string{"b1"}
		if err := e.bot.saveGroupSource(ctx, -10001, sourceID, staged); err != nil {
			t.Fatal(err)
		}
		gsSess := &session{Actor: "200", TGID: 200, ChatID: -10001, Key: "group", GroupID: "-10001", lang: langZH}
		keys, err := e.bot.keys(ctx, gsSess, [][]choice{{{"uspeed", "gs-pick-preset", sourceID + "|uspeed"}}})
		if err != nil {
			t.Fatal(err)
		}
		e.api.mu.Lock()
		e.api.toasts = nil
		e.api.mu.Unlock()
		if err := e.bot.HandleUpdate(ctx, Update{CallbackQuery: &CallbackQuery{
			ID:      "cb-gs-uspeed-b1",
			From:    &User{ID: 200},
			Message: &Message{MessageID: 55, Chat: Chat{ID: -10001, Type: "supergroup"}},
			Data:    keys[0][0].Data,
		}}); err != nil {
			t.Fatal(err)
		}
		e.api.mu.Lock()
		var lastCB string
		if len(e.api.toasts) > 0 {
			lastCB = e.api.toasts[len(e.api.toasts)-1]
		}
		e.api.mu.Unlock()
		if !strings.Contains(lastCB, "不支持该方案") {
			t.Fatalf("gs-pick-preset on b1 should reject uspeed, got toast=%q", lastCB)
		}
	})

	// Part 3: availabilityNote supports MiaoSpeed, Agent, and Remote backends
	t.Run("availabilityNote supports MiaoSpeed, Agent, and Remote backends", func(t *testing.T) {
		api := newFakeTelegram(t)
		ctrl, err := control.New(control.Config{
			Path:                 filepath.Join(t.TempDir(), "avail.db"),
			Admins:               []string{"100"},
			AutoDispatch:         false,
			DisableGeoAutoUpdate: true,
			SlaveSupports: map[string]func(string) bool{
				"ms1": func(id string) bool {
					return id == engine.ItemTCPPing || id == engine.ItemExitIP || id == engine.ItemNodeEntry
				},
			},
			ExecutorFor: func(control.Backend) (worker.Executor, error) { return &fakeExecutor{}, nil },
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ctrl.Close() })
		if _, err := ctrl.CreateUser(ctx, "100", control.UserInput{ID: "200", Name: "Alice"}); err != nil {
			t.Fatal(err)
		}
		if _, err := ctrl.Grant(ctx, "100", "200"); err != nil {
			t.Fatal(err)
		}
		for _, in := range []control.BackendInput{
			{ID: "ms1", Name: "苗速机", Kind: model.BackendMiaoSpeed, State: model.BackendOnline},
			{ID: "rem1", Name: "远程机", Kind: model.BackendRemote, State: model.BackendOnline, Address: "http://127.0.0.1:9999", BaseURL: "http://127.0.0.1:9999"},
		} {
			if _, err := ctrl.RegisterBackend(ctx, "100", in); err != nil {
				t.Fatal(err)
			}
		}
		issued, err := ctrl.CreateAgentEnrollment(ctx, "100", control.AgentEnrollmentInput{Name: "代理机"})
		if err != nil {
			t.Fatal(err)
		}
		enrolled, err := ctrl.EnrollAgent(ctx, issued.Code, control.AgentEnrollRequest{Hostname: "edge-ag"})
		if err != nil {
			t.Fatal(err)
		}
		agID := enrolled.BackendID
		if _, err := ctrl.Heartbeat(ctx, "100", agID, model.BackendOnline, nil); err != nil {
			t.Fatal(err)
		}
		client := NewClient(testToken, api.server.Client())
		client.BaseURL = api.server.URL
		bot, err := New(Config{Controller: ctrl, Client: client, DisableAutoReport: true, PollInterval: time.Hour, MemberCacheTTL: -1})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { bot.Close() })

		input := control.InputRequest{Kind: model.InputNativeYAML, Value: nativeYAML}
		// MiaoSpeed backend: availabilityNote reports unavailable items
		msSess := &session{Actor: "200", TGID: 200, ChatID: 200, Key: "personal", lang: langZH, Input: &input, Backends: []string{"ms1"}}
		if _, err := bot.refreshPreview(ctx, msSess); err != nil {
			t.Fatal(err)
		}
		if note := bot.availabilityNote(ctx, msSess); !strings.Contains(note, "不可用") {
			t.Fatalf("availabilityNote(MiaoSpeed) = %q, want unavailable note", note)
		}

		// Agent backend: availabilityNote reports unavailable items
		agSess := &session{Actor: "200", TGID: 200, ChatID: 200, Key: "personal", lang: langZH, Input: &input, Backends: []string{agID}}
		if _, err := bot.refreshPreview(ctx, agSess); err != nil {
			t.Fatal(err)
		}
		if note := bot.availabilityNote(ctx, agSess); !strings.Contains(note, "不可用") {
			t.Fatalf("availabilityNote(Agent) = %q, want unavailable note", note)
		}

		// Remote backend: availabilityNote reports remote runtime determination note (ZH & EN)
		remSess := &session{Actor: "200", TGID: 200, ChatID: 200, Key: "personal", lang: langZH, Input: &input, Backends: []string{"rem1"}}
		if _, err := bot.refreshPreview(ctx, remSess); err != nil {
			t.Fatal(err)
		}
		if note := bot.availabilityNote(ctx, remSess); !strings.Contains(note, "远程后端") {
			t.Fatalf("availabilityNote(Remote ZH) = %q, want remote note", note)
		}
		remSess.lang = langEN
		if note := bot.availabilityNote(ctx, remSess); hasHan(note) || !strings.Contains(note, "Remote backend") {
			t.Fatalf("availabilityNote(Remote EN) = %q, want English remote note", note)
		}
	})
}

func TestPipelineBackendModeAndTranslations(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	registerBackend(t, e, "b2", "香港节点", false)
	if _, err := e.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 2}); err != nil {
		t.Fatal(err)
	}

	// 1. /params mode=pipeline persists and renders pipeline label + button in ZH.
	zhCardText := e.send(200, "/params mode=pipeline")
	if !strings.Contains(zhCardText, "多后端调度") || !strings.Contains(zhCardText, "流水线") {
		t.Fatalf("/params mode=pipeline ZH card = %q", zhCardText)
	}
	zhCard := e.api.cardAt(t, 200, 0)
	findButton(t, zhCard, lblBackendModePipeline)

	// 2. params-mode callback cycles pipeline -> serial -> parallel -> pipeline.
	e.click(t, 200, zhCard, lblBackendModePipeline)
	serialCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(serialCard.Text, "串行依次") {
		t.Fatalf("after pipeline click = %q", serialCard.Text)
	}
	findButton(t, serialCard, lblBackendModeSerial)

	e.click(t, 200, serialCard, lblBackendModeSerial)
	parallelCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(parallelCard.Text, "并发联测") {
		t.Fatalf("after serial click = %q", parallelCard.Text)
	}
	findButton(t, parallelCard, lblBackendModeParallel)

	e.click(t, 200, parallelCard, lblBackendModeParallel)
	backToPipeline := e.api.cardAt(t, 200, 0)
	if !strings.Contains(backToPipeline.Text, "流水线") {
		t.Fatalf("after parallel click = %q", backToPipeline.Text)
	}
	findButton(t, backToPipeline, lblBackendModePipeline)

	// 3. English user /params mode=pipeline has no Chinese and shows Pipeline.
	enUser := &User{ID: 200, LanguageCode: "en-US"}
	if err := e.bot.HandleUpdate(ctx, Update{Message: &Message{
		MessageID: 30, From: enUser, Chat: Chat{ID: 200, Type: "private"}, Text: "/params mode=pipeline",
	}}); err != nil {
		t.Fatal(err)
	}
	enCard := e.api.cardAt(t, 200, 0)
	if hasHan(enCard.Text) || !strings.Contains(enCard.Text, "Pipeline") {
		t.Fatalf("EN /params mode=pipeline = %q", enCard.Text)
	}
	findButton(t, enCard, tr(langEN, lblBackendModePipeline))

	// 4. ?mode=pipeline query override submits BackendModePipeline.
	if r := e.send(200, "/test?s=b1,b2&mode=pipeline "+nativeYAML); !strings.Contains(r, "排队中") {
		t.Fatalf("/test?mode=pipeline reply = %q", r)
	}
	task, _ := e.lastTask(t)
	prev, err := e.ctrl.RetestPreview(ctx, "200", task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if prev.Params.BackendMode != model.BackendModePipeline {
		t.Fatalf("submitted BackendMode = %q, want %q", prev.Params.BackendMode, model.BackendModePipeline)
	}

	// 5. Card & help renderers include pipeline in both ZH and EN.
	compactZH := formatParamsCompact(langZH, control.Params{BackendMode: model.BackendModePipeline}, nil, control.SpeedEffective{})
	if !strings.Contains(compactZH, "多后端流水线") {
		t.Fatalf("formatParamsCompact(ZH) = %q", compactZH)
	}
	compactEN := formatParamsCompact(langEN, control.Params{BackendMode: model.BackendModePipeline}, nil, control.SpeedEffective{})
	if hasHan(compactEN) || !strings.Contains(compactEN, "Multi-backend pipeline") {
		t.Fatalf("formatParamsCompact(EN) = %q", compactEN)
	}
	ruleZH := formatRuleDetail(langZH, control.Rule{Name: "R", Params: control.Params{BackendMode: model.BackendModePipeline}}, false, nil, nil)
	if !strings.Contains(ruleZH, "流水线") {
		t.Fatalf("formatRuleDetail(ZH) = %q", ruleZH)
	}
	ruleEN := formatRuleDetail(langEN, control.Rule{Name: "R", Params: control.Params{BackendMode: model.BackendModePipeline}}, false, nil, nil)
	if hasHan(ruleEN) || !strings.Contains(ruleEN, "Pipeline") {
		t.Fatalf("formatRuleDetail(EN) = %q", ruleEN)
	}
	if !strings.Contains(helpText(langZH), "pipeline") || !strings.Contains(helpText(langEN), "pipeline") || hasHan(helpText(langEN)) {
		t.Fatalf("helpText missing pipeline or leaked Chinese")
	}
	for _, cmd := range []string{"speed", "uspeed", "topo"} {
		if !strings.Contains(shortcutUsageText(langZH, cmd), "pipeline") {
			t.Fatalf("shortcutUsageText(ZH, %s) missing pipeline", cmd)
		}
		enUsage := shortcutUsageText(langEN, cmd)
		if hasHan(enUsage) || !strings.Contains(enUsage, "pipeline") {
			t.Fatalf("shortcutUsageText(EN, %s) = %q", cmd, enUsage)
		}
	}

	// 6. Invalid mode error mentions parallel/pipeline/serial in ZH and EN.
	if bad := e.send(200, "/test?mode=bogus "+nativeYAML); !strings.Contains(bad, "parallel/pipeline/serial") {
		t.Fatalf("invalid mode ZH = %q", bad)
	}
	if _, _, err := parseTestQuery(langEN, "mode=bogus"); err == nil || hasHan(err.Error()) || !strings.Contains(err.Error(), "parallel/pipeline/serial") {
		t.Fatalf("invalid mode EN err = %v", err)
	}
}

func TestCheckSlaveForwardAndReverseMiaoSpeedVersionAndLatency(t *testing.T) {
	ctx := context.Background()
	fwdExec := &t5VersionProbeExec{version: "miaospeed 4.8.2-fwd"}
	revOnExec := &t5VersionProbeExec{version: "miaospeed 4.8.9-rev"}
	revOffExec := &t5VersionProbeExec{version: "miaospeed 4.8.0-off"}

	api := newFakeTelegram(t)
	ctrl, err := control.New(control.Config{
		Path:                 filepath.Join(t.TempDir(), "checkslave.db"),
		Admins:               []string{"100"},
		AutoDispatch:         false,
		DisableGeoAutoUpdate: true,
		SlaveSupports: map[string]func(string) bool{
			"ms-fwd":     func(string) bool { return true },
			"ms-rev-on":  func(string) bool { return true },
			"ms-rev-off": func(string) bool { return true },
		},
		ExecutorFor: func(b control.Backend) (worker.Executor, error) {
			switch b.ID {
			case "ms-fwd":
				return fwdExec, nil
			case "ms-rev-on":
				return revOnExec, nil
			case "ms-rev-off":
				return revOffExec, nil
			default:
				return &fakeExecutor{}, nil
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ctrl.Close() })
	ctrl.SetSettingsApplier(&t5MockApplier{
		reverseConnected: map[string]bool{"ms-rev-on": true, "ms-rev-off": false},
	})
	if _, err := ctrl.CreateUser(ctx, "100", control.UserInput{ID: "200", Name: "Alice"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.Grant(ctx, "100", "200"); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.SaveKoipySlave(ctx, "100", control.KoipySlaveSpec{
		ID: "ms-fwd", Name: "Forward MS", Mode: control.KoipyModeForward, Address: "127.0.0.1:8765", Token: "tok-f", APIVersion: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.SaveKoipySlave(ctx, "100", control.KoipySlaveSpec{
		ID: "ms-rev-on", Name: "Reverse Online", Mode: control.KoipyModeReverse, Token: "tok-r1", APIVersion: 3,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.SaveKoipySlave(ctx, "100", control.KoipySlaveSpec{
		ID: "ms-rev-off", Name: "Reverse Offline", Mode: control.KoipyModeReverse, Token: "tok-r2", APIVersion: 3,
	}); err != nil {
		t.Fatal(err)
	}

	client := NewClient(testToken, api.server.Client())
	client.BaseURL = api.server.URL
	bot, err := New(Config{Controller: ctrl, Client: client, DisableAutoReport: true, PollInterval: time.Hour, MemberCacheTTL: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bot.Close() })

	// Private /checkslave in ZH probes both forward & connected reverse slaves and displays version + latency.
	if err := bot.HandleUpdate(ctx, Update{Message: &Message{
		MessageID: 1, From: &User{ID: 200}, Chat: Chat{ID: 200, Type: "private"}, Text: "/checkslave",
	}}); err != nil {
		t.Fatal(err)
	}
	zhText := api.cardAt(t, 200, 0).Text
	for _, want := range []string{"Forward MS", "Reverse Online", "Reverse Offline", "MiaoSpeed", "miaospeed 4.8.2-fwd", "miaospeed 4.8.9-rev", "ms"} {
		if !strings.Contains(zhText, want) {
			t.Fatalf("/checkslave ZH missing %q:\n%s", want, zhText)
		}
	}
	if fwdExec.probed.Load() < 1 || revOnExec.probed.Load() < 1 {
		t.Fatalf("expected forward & connected reverse probes, got fwd=%d revOn=%d", fwdExec.probed.Load(), revOnExec.probed.Load())
	}
	if revOffExec.probed.Load() != 0 {
		t.Fatalf("disconnected reverse slave should not be probed, got %d", revOffExec.probed.Load())
	}

	// English /checkslave shows versions + latency with zero Chinese.
	if err := bot.HandleUpdate(ctx, Update{Message: &Message{
		MessageID: 2, From: &User{ID: 200, LanguageCode: "en-US"}, Chat: Chat{ID: 200, Type: "private"}, Text: "/checkslave",
	}}); err != nil {
		t.Fatal(err)
	}
	enText := api.cardAt(t, 200, 0).Text
	if hasHan(enText) {
		t.Fatalf("/checkslave EN contains Chinese:\n%s", enText)
	}
	for _, want := range []string{"Backend Health Check", "Forward MS", "Reverse Online", "miaospeed 4.8.2-fwd", "miaospeed 4.8.9-rev", "ms"} {
		if !strings.Contains(enText, want) {
			t.Fatalf("/checkslave EN missing %q:\n%s", want, enText)
		}
	}
}

func TestExclusivePresetPrecheckActionableCards(t *testing.T) {
	ctx := context.Background()

	// 1. Sole / pinned-default / ?s= MiaoSpeed v2 backend without upload:
	//    private /uspeed, /topo, /re #uspeed, and group /uspeed@TestBot all render actionable cards.
	t.Run("private sole, pinned-default, ?s=, and /re render actionable switch-backend and items buttons", func(t *testing.T) {
		api := newFakeTelegram(t)
		ctrl, err := control.New(control.Config{
			Path:                 filepath.Join(t.TempDir(), "excl.db"),
			Admins:               []string{"100"},
			AutoDispatch:         false,
			DisableGeoAutoUpdate: true,
			SlaveSupports: map[string]func(string) bool{
				"ms-v2": func(id string) bool {
					// Simulates MiaoSpeed apiVersion < 3 (no upload) and no topology.
					return id == engine.ItemTCPPing || id == engine.ItemDownload
				},
			},
			ExecutorFor: func(control.Backend) (worker.Executor, error) { return &fakeExecutor{}, nil },
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ctrl.Close() })
		if _, err := ctrl.CreateUser(ctx, "100", control.UserInput{ID: "200", Name: "Alice"}); err != nil {
			t.Fatal(err)
		}
		if _, err := ctrl.Grant(ctx, "100", "200"); err != nil {
			t.Fatal(err)
		}
		if _, err := ctrl.RegisterBackend(ctx, "100", control.BackendInput{
			ID: "ms-v2", Name: "MiaoV2", Kind: model.BackendMiaoSpeed, State: model.BackendOnline,
		}); err != nil {
			t.Fatal(err)
		}
		client := NewClient(testToken, api.server.Client())
		client.BaseURL = api.server.URL
		bot, err := New(Config{Controller: ctrl, Client: client, DisableAutoReport: true, PollInterval: time.Hour, MemberCacheTTL: -1})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { bot.Close() })

		send := func(text string) sentMessage {
			t.Helper()
			if err := bot.HandleUpdate(ctx, Update{Message: &Message{
				MessageID: 1, From: &User{ID: 200}, Chat: Chat{ID: 200, Type: "private"}, Text: text,
			}}); err != nil {
				t.Fatal(err)
			}
			return api.cardAt(t, 200, 0)
		}

		// Sole backend: /uspeed returns card with "上传测速" + actionable buttons.
		usCard := send("/uspeed " + nativeYAML)
		if !strings.Contains(usCard.Text, "上传测速") {
			t.Fatalf("sole /uspeed text = %q", usCard.Text)
		}
		findButton(t, usCard, lblSwitchBackend)
		findButton(t, usCard, lblItems)

		// Sole backend: /topo returns card with "拓扑" + actionable buttons.
		topoCard := send("/topo " + nativeYAML)
		if !strings.Contains(topoCard.Text, "拓扑") {
			t.Fatalf("sole /topo text = %q", topoCard.Text)
		}
		findButton(t, topoCard, lblSwitchBackend)
		findButton(t, topoCard, lblItems)

		// English user: /uspeed renders localized EN card with buttons and zero Chinese.
		if err := bot.HandleUpdate(ctx, Update{Message: &Message{
			MessageID: 2, From: &User{ID: 200, LanguageCode: "en-US"}, Chat: Chat{ID: 200, Type: "private"}, Text: "/uspeed " + nativeYAML,
		}}); err != nil {
			t.Fatal(err)
		}
		enCard := api.cardAt(t, 200, 0)
		if hasHan(enCard.Text) || !strings.Contains(enCard.Text, "/uspeed") {
			t.Fatalf("EN /uspeed card = %q", enCard.Text)
		}
		findButton(t, enCard, tr(langEN, lblSwitchBackend))
		findButton(t, enCard, tr(langEN, lblItems))

		// Run a valid task on ms-v2 so /re #uspeed has history, then add an upload-capable backend b-up.
		if okCard := send("/test " + nativeYAML); !strings.Contains(okCard.Text, "排队中") {
			t.Fatalf("seed /test card = %q", okCard.Text)
		}
		if _, err := ctrl.RegisterBackend(ctx, "100", control.BackendInput{
			ID: "b-up", Name: "上传机", Kind: model.BackendLocal, State: model.BackendOnline,
			Targets: []engine.Target{
				{Purpose: "latency", URL: "http://127.0.0.1:9"},
				{Purpose: "upload", URL: "http://127.0.0.1:9/ul", SizeBytes: 1024},
				{Purpose: "exit_echo", URL: "http://127.0.0.1:9/ip"},
			},
		}); err != nil {
			t.Fatal(err)
		}

		// ?s=ms-v2 with b-up present: /uspeed?s=ms-v2 renders actionable card.
		explicitCard := send("/uspeed?s=ms-v2 " + nativeYAML)
		if !strings.Contains(explicitCard.Text, "上传测速") {
			t.Fatalf("/uspeed?s=ms-v2 text = %q", explicitCard.Text)
		}
		findButton(t, explicitCard, lblSwitchBackend)
		findButton(t, explicitCard, lblItems)

		// Pinned default backend = ms-v2: /uspeed renders actionable card.
		if _, err := ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
			DefaultBackends: []string{"ms-v2"},
		}); err != nil {
			t.Fatal(err)
		}
		pinnedCard := send("/uspeed " + nativeYAML)
		if !strings.Contains(pinnedCard.Text, "上传测速") {
			t.Fatalf("pinned /uspeed text = %q", pinnedCard.Text)
		}
		findButton(t, pinnedCard, lblSwitchBackend)
		findButton(t, pinnedCard, lblItems)

		// /re #uspeed on ms-v2 history task renders actionable card.
		reCard := send("/re #uspeed")
		if !strings.Contains(reCard.Text, "上传测速") {
			t.Fatalf("/re #uspeed text = %q", reCard.Text)
		}
		findButton(t, reCard, lblSwitchBackend)
		findButton(t, reCard, lblItems)

		// Group /uspeed@TestBot on group whose default backend lacks upload falls back
		// to the adjustable group source card with BlockHint + buttons (not nil markup).
		if _, err := ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
			ID: "-10001", Name: "测试群", Enabled: true,
			Backends: []string{"ms-v2", "b-up"},
			Limits:   control.GroupLimits{Tasks: -1, UploadBytes: -1, DownloadBytes: -1},
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := ctrl.ConfigureGroup(ctx, "100", "-10001", control.GroupPolicy{
			Enabled:         true,
			Backends:        []string{"ms-v2", "b-up"},
			DefaultBackends: []string{"ms-v2"},
			Limits:          control.GroupLimits{Tasks: -1, UploadBytes: -1, DownloadBytes: -1},
		}); err != nil {
			t.Fatal(err)
		}
		if err := bot.HandleUpdate(ctx, Update{Message: &Message{
			MessageID: 80, From: &User{ID: 200}, Chat: Chat{ID: -10001, Type: "supergroup"},
			Text: "/uspeed@TestBot " + nativeYAML,
		}}); err != nil {
			t.Fatal(err)
		}
		gCard := api.cardAt(t, -10001, 0)
		if !strings.Contains(gCard.Text, "上传测速") {
			t.Fatalf("group /uspeed card text = %q", gCard.Text)
		}
		if len(gCard.Markup.Rows) == 0 {
			t.Fatalf("group /uspeed card has no buttons (dead-end plain text)")
		}
		findButton(t, gCard, lblAdjust)
		findButton(t, gCard, lblCancel)
	})
}

func TestFixDropUnavailableAndLightRunClearExclusivePreset(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	// b1 has latency + download only (no upload, no topology); b2 has upload + topology.
	if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b2", Name: "全能机", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "download", URL: "http://127.0.0.1:9/dl", SizeBytes: 1024},
			{Purpose: "upload", URL: "http://127.0.0.1:9/ul", SizeBytes: 1024},
			{Purpose: "exit_echo", URL: "http://127.0.0.1:9/ip"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 2}); err != nil {
		t.Fatal(err)
	}

	// 1. /uspeed -> pick b1 (fails with CodeItemDisabled) -> click fix-drop-unavailable -> succeeds!
	e.send(200, "/uspeed "+nativeYAML)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🟢 本地")
	uspeedErrCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(uspeedErrCard.Text, "上传速度") {
		t.Fatalf("/uspeed on b1 card = %q", uspeedErrCard.Text)
	}
	e.click(t, 200, uspeedErrCard, lblDropUnavailable)
	afterUspeedFix := e.api.cardAt(t, 200, 0).Text
	if !strings.HasPrefix(afterUspeedFix, "<b>⏳ 排队中") {
		t.Fatalf("fix-drop-unavailable after /uspeed looped instead of launching: %q", afterUspeedFix)
	}
	if len(e.tasks("200")) != 1 {
		t.Fatalf("tasks after /uspeed fix-drop-unavailable = %d, want 1", len(e.tasks("200")))
	}

	// 2. /topo -> pick b1 (fails with CodeItemDisabled) -> click fix-drop-unavailable -> succeeds!
	e.send(200, "/topo "+nativeYAML)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🟢 本地")
	topoErrCard := e.api.cardAt(t, 200, 0)
	if !strings.Contains(topoErrCard.Text, "节点入口解析") && !strings.Contains(topoErrCard.Text, "出口 IP 与地区") {
		t.Fatalf("/topo on b1 card = %q", topoErrCard.Text)
	}
	e.click(t, 200, topoErrCard, lblDropUnavailable)
	afterTopoFix := e.api.cardAt(t, 200, 0).Text
	if !strings.HasPrefix(afterTopoFix, "<b>⏳ 排队中") {
		t.Fatalf("fix-drop-unavailable after /topo looped instead of launching: %q", afterTopoFix)
	}
	if len(e.tasks("200")) != 2 {
		t.Fatalf("tasks after /topo fix-drop-unavailable = %d, want 2", len(e.tasks("200")))
	}

	// 3. light-run after /uspeed rejection clears PickPresetKind/PickPresetID and succeeds!
	e.send(200, "/uspeed "+nativeYAML)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🟢 本地")
	s, err := e.bot.loadSession(ctx, "200", 200, "personal")
	if err != nil {
		t.Fatal(err)
	}
	keys, err := e.bot.keys(ctx, s, [][]choice{{{lblLightRun, "light-run", ""}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.bot.HandleUpdate(ctx, Update{CallbackQuery: &CallbackQuery{
		ID:      "cb-light-run-after-uspeed",
		From:    &User{ID: 200},
		Message: &Message{MessageID: e.api.cardAt(t, 200, 0).ID, Chat: Chat{ID: 200, Type: "private"}},
		Data:    keys[0][0].Data,
	}}); err != nil {
		t.Fatal(err)
	}
	afterLightRun := e.api.cardAt(t, 200, 0).Text
	if !strings.HasPrefix(afterLightRun, "<b>⏳ 排队中") {
		t.Fatalf("light-run after /uspeed looped instead of launching: %q", afterLightRun)
	}
	if len(e.tasks("200")) != 3 {
		t.Fatalf("tasks after light-run = %d, want 3", len(e.tasks("200")))
	}
}

func TestRetestPickQuickScopesToSelectedBackends(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	// b1 has latency + download only (NO upload); b2 has upload.
	if _, err := e.ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b2", Name: "上传机", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "upload", URL: "http://127.0.0.1:9/ul", SizeBytes: 1024},
		},
	}); err != nil {
		t.Fatal(err)
	}
	// Run a task on b1 and open a retest preview draft on b1.
	if r := e.send(200, "/test?s=b1 "+nativeYAML); !strings.Contains(r, "排队中") {
		t.Fatalf("seed task reply = %q", r)
	}
	task, _ := e.lastTask(t)
	s, err := e.bot.loadSession(ctx, "200", 200, "personal")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.bot.retestPresetCard(ctx, s, task.TaskID); err != nil {
		t.Fatal(err)
	}
	if err := e.bot.saveSession(ctx, s, false); err != nil {
		t.Fatal(err)
	}
	card := e.api.cardAt(t, 200, 0)
	// Invoke retest-pick-quick with "uspeed" while s.Backends=["b1"].
	keys, err := e.bot.keys(ctx, s, [][]choice{{{"uspeed", "retest-pick-quick", "uspeed"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.bot.HandleUpdate(ctx, Update{CallbackQuery: &CallbackQuery{
		ID:      "cb-retest-uspeed-b1",
		From:    &User{ID: 200},
		Message: &Message{MessageID: card.ID, Chat: Chat{ID: 200, Type: "private"}},
		Data:    keys[0][0].Data,
	}}); err != nil {
		t.Fatal(err)
	}
	got := e.api.cardAt(t, 200, 0).Text
	if !strings.Contains(got, "所选方案当前不可用") {
		t.Fatalf("retest-pick-quick on upload-less b1 should reject uspeed, got %q", got)
	}
	if len(e.tasks("200")) != 1 {
		t.Fatalf("retest-pick-quick created unexpected task: %d", len(e.tasks("200")))
	}
}

func TestUnsupportedItemsBackendNoticeLines(t *testing.T) {
	notice := control.UnsupportedItemsNotice([]string{
		engine.ItemExitIP,
		engine.ItemEntryIP,
		engine.ItemDownload,
		engine.ServiceBilibili,
		"custom.demo",
	})
	runs := []control.BackendRun{{
		BackendID: "ms1",
		State:     control.RunCompleted,
		Notices:   []string{notice},
	}}
	status := model.TaskStatus{BackendNames: map[string]string{"ms1": "MiaoSpeed-HK"}}

	zhLines := strings.Join(formatBackendRunLines(langZH, status, runs), "\n")
	for _, want := range []string{"该后端自动跳过不支持的项", "出口 IP 与地区", "后端公网出口", "下载速度", "哔哩哔哩", "…"} {
		if !strings.Contains(zhLines, want) {
			t.Fatalf("formatBackendRunLines(ZH) missing %q:\n%s", want, zhLines)
		}
	}
	for _, raw := range []string{engine.ItemExitIP, engine.ItemEntryIP, engine.ItemDownload, engine.ServiceBilibili, "custom.demo"} {
		if strings.Contains(zhLines, raw) {
			t.Fatalf("formatBackendRunLines(ZH) leaked raw item ID %q:\n%s", raw, zhLines)
		}
	}

	enLines := strings.Join(formatBackendRunLines(langEN, status, runs), "\n")
	if hasHan(enLines) {
		t.Fatalf("formatBackendRunLines(EN) contains Chinese:\n%s", enLines)
	}
	for _, want := range []string{"Auto-skipped unsupported items on this backend", "Exit IP &amp; region", "Backend public exit", "Download speed", "Bilibili", "…"} {
		if !strings.Contains(enLines, want) {
			t.Fatalf("formatBackendRunLines(EN) missing %q:\n%s", want, enLines)
		}
	}
	for _, raw := range []string{engine.ItemExitIP, engine.ItemEntryIP, engine.ItemDownload, engine.ServiceBilibili, "custom.demo"} {
		if strings.Contains(enLines, raw) {
			t.Fatalf("formatBackendRunLines(EN) leaked raw item ID %q:\n%s", raw, enLines)
		}
	}
}

func TestQueryThreadAndDurationOverridesForMiaoSpeedAndLocal(t *testing.T) {
	ctx := context.Background()

	// 1. parseTestQuery accepts dl_threads / ul_threads alongside d / t.
	ov, notes, err := parseTestQuery(langZH, "d=5&t=2&dl_threads=4&ul_threads=3")
	if err != nil || len(notes) != 0 {
		t.Fatalf("parseTestQuery err=%v notes=%v", err, notes)
	}
	if ov.Duration != 5 || ov.Thread != 2 || ov.DownloadThreads != 4 || ov.UploadThreads != 3 {
		t.Fatalf("parsed overrides = %+v", ov)
	}

	// 2. End-to-end bot with b1 (Local, MaxConcurrentNodes=4) and ms1 (MiaoSpeed, MaxConcurrentNodes=1).
	api := newFakeTelegram(t)
	ctrl, err := control.New(control.Config{
		Path:                 filepath.Join(t.TempDir(), "threads.db"),
		Admins:               []string{"100"},
		AutoDispatch:         false,
		DisableGeoAutoUpdate: true,
		SlaveSupports: map[string]func(string) bool{
			"ms1": func(id string) bool {
				return id == engine.ItemTCPPing || id == engine.ItemDownload || id == engine.ItemUpload
			},
		},
		ExecutorFor: func(control.Backend) (worker.Executor, error) { return &fakeExecutor{}, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ctrl.Close() })
	if _, err := ctrl.CreateUser(ctx, "100", control.UserInput{ID: "200", Name: "Alice"}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.Grant(ctx, "100", "200"); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b1", Name: "本地", Kind: model.BackendLocal, State: model.BackendOnline, MaxConcurrentNodes: 4,
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "download", URL: "http://127.0.0.1:9/dl", SizeBytes: 1024},
			{Purpose: "upload", URL: "http://127.0.0.1:9/ul", SizeBytes: 1024},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "ms1", Name: "苗速机", Kind: model.BackendMiaoSpeed, State: model.BackendOnline, MaxConcurrentNodes: 1,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ctrl.SaveTaskSettings(ctx, "100", control.TaskSettings{MaxBackends: 2}); err != nil {
		t.Fatal(err)
	}

	client := NewClient(testToken, api.server.Client())
	client.BaseURL = api.server.URL
	bot, err := New(Config{Controller: ctrl, Client: client, DisableAutoReport: true, PollInterval: time.Hour, MemberCacheTTL: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bot.Close() })

	send := func(text string) sentMessage {
		t.Helper()
		if err := bot.HandleUpdate(ctx, Update{Message: &Message{
			MessageID: 1, From: &User{ID: 200}, Chat: Chat{ID: 200, Type: "private"}, Text: text,
		}}); err != nil {
			t.Fatal(err)
		}
		return api.cardAt(t, 200, 0)
	}
	latestParams := func() control.Params {
		t.Helper()
		tasks, err := ctrl.ScopedTasks(ctx, "200", "")
		if err != nil || len(tasks) == 0 {
			t.Fatalf("ScopedTasks = %+v err=%v", tasks, err)
		}
		prev, err := ctrl.RetestPreview(ctx, "200", tasks[0].TaskID)
		if err != nil {
			t.Fatal(err)
		}
		return prev.Params
	}

	// 2a. ?s=ms1&d=5&t=2 against MiaoSpeed (MaxConcurrentNodes=1):
	// must NOT trip checkConcurrency and must set DownloadThreads=2, UploadThreads=2, DownloadSeconds=5, UploadSeconds=5.
	msReply := send("/test?s=ms1&d=5&t=2 " + nativeYAML)
	if !strings.Contains(msReply.Text, "排队中") {
		t.Fatalf("/test?s=ms1&d=5&t=2 reply = %q", msReply.Text)
	}
	msParams := latestParams()
	if msParams.DownloadSeconds != 5 || msParams.UploadSeconds != 5 || msParams.DownloadThreads != 2 || msParams.UploadThreads != 2 || msParams.Concurrency != 0 {
		t.Fatalf("MiaoSpeed ?d=5&t=2 params = %+v", msParams)
	}

	// 2b. ?s=b1&d=5&t=2 against Local preserves Concurrency=2.
	localReply := send("/test?s=b1&d=5&t=2 " + nativeYAML)
	if !strings.Contains(localReply.Text, "排队中") {
		t.Fatalf("/test?s=b1&d=5&t=2 reply = %q", localReply.Text)
	}
	localParams := latestParams()
	if localParams.Concurrency != 2 || localParams.DownloadSeconds != 5 || localParams.UploadSeconds != 5 {
		t.Fatalf("Local ?d=5&t=2 params = %+v", localParams)
	}

	// 2c. Explicit ?dl_threads=4&ul_threads=3 works on Local and MiaoSpeed.
	explicitReply := send("/test?s=b1&dl_threads=4&ul_threads=3 " + nativeYAML)
	if !strings.Contains(explicitReply.Text, "排队中") {
		t.Fatalf("/test?s=b1&dl_threads=4&ul_threads=3 reply = %q", explicitReply.Text)
	}
	explicitParams := latestParams()
	if explicitParams.DownloadThreads != 4 || explicitParams.UploadThreads != 3 {
		t.Fatalf("explicit thread params = %+v", explicitParams)
	}

	// 2d. Manual backend pick: /test?d=5&t=2 (no ?s=) -> pick ms1 -> maps to DownloadThreads=2, UploadThreads=2!
	pickCard := send("/test?d=5&t=2 " + nativeYAML)
	if !strings.Contains(pickCard.Text, "请先选择测速后端") {
		t.Fatalf("expected backend picker, got %q", pickCard.Text)
	}
	btn := findButton(t, pickCard, "🟢 苗速机")
	if err := bot.HandleUpdate(ctx, Update{CallbackQuery: &CallbackQuery{
		ID:      "cb-pick-ms1-thread",
		From:    &User{ID: 200},
		Message: &Message{MessageID: pickCard.ID, Chat: Chat{ID: 200, Type: "private"}},
		Data:    btn.Data,
	}}); err != nil {
		t.Fatal(err)
	}
	afterPickMS := api.cardAt(t, 200, 0).Text
	if !strings.Contains(afterPickMS, "排队中") {
		t.Fatalf("manual pick ms1 with ?d=5&t=2 failed: %q", afterPickMS)
	}
	pickedMSParams := latestParams()
	if pickedMSParams.DownloadThreads != 2 || pickedMSParams.UploadThreads != 2 || pickedMSParams.Concurrency != 0 {
		t.Fatalf("manual pick ms1 params = %+v", pickedMSParams)
	}
}

func TestGroupQuickRetestItemDisabledOffersDMAdjust(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
		ID: "-10001", Name: "测试群", Enabled: true,
		Backends: []string{"b1"},
		Limits:   control.GroupLimits{Tasks: -1, UploadBytes: -1, DownloadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}
	// Seed a group task on b1 (no upload target).
	e.groupMsg(t, &Message{MessageID: 90, From: &User{ID: 200}, ThreadID: 0, Text: "/test@TestBot #fast " + nativeYAML})
	tasks, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(tasks) == 0 {
		t.Fatalf("expected initial group task, tasks=%+v err=%v", tasks, err)
	}
	// Run /re@TestBot #uspeed -> b1 lacks upload -> should offer DM adjust button instead of dead-end plain text.
	e.groupMsg(t, &Message{MessageID: 91, From: &User{ID: 200}, ThreadID: 0, Text: "/re@TestBot #uspeed"})
	card := e.api.cardAt(t, -10001, 0)
	if !strings.Contains(card.Text, "上传测速") {
		t.Fatalf("group /re #uspeed card = %q", card.Text)
	}
	findButton(t, card, lblDMAdjust)
}
