package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/model"
)

func TestStyleCardNewCallbacksAndBidirectionalWebSync(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)

	// 1. Open /style in ZH and verify defaults & streamlined controls (<= 6 rows, <= 13 buttons).
	e.send(200, "/style")
	sc := e.api.cardAt(t, 200, 0)
	if len(sc.Markup.Rows) > 6 || buttonCount(sc, true) > 13 {
		t.Fatalf("styleCard overloaded: %d rows, %d buttons", len(sc.Markup.Rows), buttonCount(sc, true))
	}
	for _, want := range []string{"外观　现代热力 · 浅色 · 2x 高清", "显示　MB/s · 详单卡片 · IP 脱敏开"} {
		if !strings.Contains(sc.Text, want) {
			t.Fatalf("styleCard missing %q in:\n%s", want, sc.Text)
		}
	}
	findButton(t, sc, "🌓 主题：浅色")
	findButton(t, sc, "🎨 风格：现代热力")
	findButton(t, sc, "⚡ 单位：MB/s")
	findButton(t, sc, "📋 单节点：详单卡片")

	// 2. Tap style-visual (cycle), style-unit, style-single callbacks and verify persistence.
	e.click(t, 200, sc, "🎨 风格：现代热力")
	sc = e.api.cardAt(t, 200, 0)
	if !strings.Contains(sc.Text, "外观　经典饱满") {
		t.Fatalf("after classic cycle = %q", sc.Text)
	}
	findButton(t, sc, "🎨 风格：经典饱满")
	e.click(t, 200, sc, "🎨 风格：经典饱满")
	sc = e.api.cardAt(t, 200, 0)
	if !strings.Contains(sc.Text, "外观　克制极简") {
		t.Fatalf("after minimal cycle = %q", sc.Text)
	}
	findButton(t, sc, "🎨 风格：克制极简")
	e.click(t, 200, sc, "⚡ 单位：MB/s")
	sc = e.api.cardAt(t, 200, 0)
	if !strings.Contains(sc.Text, "显示　Mbps") {
		t.Fatalf("after unit toggle = %q", sc.Text)
	}
	findButton(t, sc, "⚡ 单位：Mbps")

	e.click(t, 200, sc, "📋 单节点：详单卡片")
	sc = e.api.cardAt(t, 200, 0)
	if !strings.Contains(sc.Text, "紧凑表格") {
		t.Fatalf("after single-node toggle = %q", sc.Text)
	}
	findButton(t, sc, "📋 单节点：紧凑表格")

	prefs, err := e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if prefs.ReportPrefs.Style != model.ReportStyleMinimal ||
		prefs.ReportPrefs.SpeedUnit != model.SpeedUnitMbps ||
		prefs.ReportPrefs.SingleNodeView != model.SingleNodeViewTable {
		t.Fatalf("persisted ReportPrefs = %+v, want minimal/Mbps/table", prefs.ReportPrefs)
	}

	// 3. Web updates user preferences (including new color/tier/threshold fields) -> Telegram /style reflects & preserves them.
	prefs.ReportPrefs.Style = model.ReportStyleClassic
	prefs.ReportPrefs.SpeedUnit = model.SpeedUnitMBs
	prefs.ReportPrefs.SingleNodeView = model.SingleNodeViewCard
	prefs.ReportPrefs.LatencyColor = model.MonoColorEmerald
	prefs.ReportPrefs.SpeedColor = model.MonoColorRose
	prefs.ReportPrefs.ScaleTiers = model.ScaleTiersFine
	prefs.ReportPrefs.LatencyThresholds = []int{25, 60, 120, 240}
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", prefs); err != nil {
		t.Fatal(err)
	}
	e.send(200, "/style")
	synced := e.api.cardAt(t, 200, 0)
	for _, want := range []string{"外观　经典饱满", "显示　MB/s · 详单卡片"} {
		if !strings.Contains(synced.Text, want) {
			t.Fatalf("Web->TG sync missing %q in:\n%s", want, synced.Text)
		}
	}
	findButton(t, synced, "🎨 风格：经典饱满")
	findButton(t, synced, "⚡ 单位：MB/s")
	findButton(t, synced, "📋 单节点：详单卡片")

	// Tapping a /style toggle must preserve LatencyColor, SpeedColor, ScaleTiers, and custom thresholds.
	e.click(t, 200, synced, "⚡ 单位：MB/s")
	preserved, err := e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if preserved.ReportPrefs.LatencyColor != model.MonoColorEmerald ||
		preserved.ReportPrefs.SpeedColor != model.MonoColorRose ||
		preserved.ReportPrefs.ScaleTiers != model.ScaleTiersFine ||
		!slices.Equal(preserved.ReportPrefs.LatencyThresholds, []int{25, 60, 120, 240}) {
		t.Fatalf("/style edit clobbered color system fields: %+v", preserved.ReportPrefs)
	}
	// Restore MB/s before EN card assertions below.
	e.click(t, 200, e.api.cardAt(t, 200, 0), "⚡ 单位：Mbps")

	// 4. English user sees fully translated styleCard & styleHideCard with zero Chinese leakage.
	enUser := &User{ID: 200, LanguageCode: "en-US"}
	if err := e.bot.HandleUpdate(ctx, Update{Message: &Message{MessageID: 20, From: enUser, Chat: Chat{ID: 200, Type: "private"}, Text: "/style"}}); err != nil {
		t.Fatal(err)
	}
	enCard := e.api.cardAt(t, 200, 0)
	noChinese := func(label string, msg sentMessage) {
		t.Helper()
		if hasHan(msg.Text) {
			t.Fatalf("%s text leaked Chinese: %q", label, msg.Text)
		}
		for _, row := range msg.Markup.Rows {
			for _, b := range row {
				if hasHan(b.Text) {
					t.Fatalf("%s button leaked Chinese: %q", label, b.Text)
				}
			}
		}
	}
	noChinese("EN styleCard", enCard)
	findButton(t, enCard, "🌓 Theme: Light")
	findButton(t, enCard, "🎨 Style: Classic")
	findButton(t, enCard, "⚡ Unit: MB/s")
	findButton(t, enCard, "📋 Single: Card")

	e.clickAs(t, enUser, enCard, "⚡ Unit: MB/s")
	enCard = e.api.cardAt(t, 200, 0)
	noChinese("EN styleCard after unit toggle", enCard)
	findButton(t, enCard, "⚡ Unit: Mbps")

	e.clickAs(t, enUser, enCard, "📋 Single: Card")
	enCard = e.api.cardAt(t, 200, 0)
	noChinese("EN styleCard after single toggle", enCard)
	findButton(t, enCard, "📋 Single: Table")

	e.clickAs(t, enUser, enCard, "🙈 Hide cols")
	enHide := e.api.cardAt(t, 200, 0)
	noChinese("EN styleHideCard", enHide)
	findButton(t, enHide, "○ Peak speed")
	findButton(t, enHide, "○ Speed chart")
}

func TestStyleTextCommandsAndHideSpeedSubColumns(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)

	cases := []struct {
		cmd   string
		check func(model.ReportPreferences) bool
		desc  string
	}{
		{"/style classic", func(p model.ReportPreferences) bool { return p.Style == model.ReportStyleClassic }, "style=classic"},
		{"/style minimal", func(p model.ReportPreferences) bool { return p.Style == model.ReportStyleMinimal }, "style=minimal"},
		{"/style style modern", func(p model.ReportPreferences) bool { return p.Style == model.ReportStyleModern }, "style=modern"},
		{"/style mbps", func(p model.ReportPreferences) bool { return p.SpeedUnit == model.SpeedUnitMbps }, "unit=Mbps"},
		{"/style mb/s", func(p model.ReportPreferences) bool { return p.SpeedUnit == model.SpeedUnitMBs }, "unit=MB/s"},
		{"/style unit Mbps", func(p model.ReportPreferences) bool { return p.SpeedUnit == model.SpeedUnitMbps }, "unit=Mbps via key"},
		{"/style table", func(p model.ReportPreferences) bool { return p.SingleNodeView == model.SingleNodeViewTable }, "single=table"},
		{"/style card", func(p model.ReportPreferences) bool { return p.SingleNodeView == model.SingleNodeViewCard }, "single=card"},
		{"/style single table", func(p model.ReportPreferences) bool { return p.SingleNodeView == model.SingleNodeViewTable }, "single=table via key"},
	}
	for _, tc := range cases {
		e.send(200, tc.cmd)
		prefs, err := e.ctrl.GetUserPreferences(ctx, "200")
		if err != nil {
			t.Fatalf("%s: GetUserPreferences err=%v", tc.cmd, err)
		}
		if !tc.check(prefs.ReportPrefs) {
			t.Fatalf("%s -> ReportPrefs=%+v, want %s", tc.cmd, prefs.ReportPrefs, tc.desc)
		}
	}

	// Invalid arguments return usage hints without corrupting preferences.
	for _, bad := range []struct {
		cmd  string
		want string
	}{
		{"/style style retro", "modern|classic|minimal"},
		{"/style unit KB/s", "MB/s|Mbps"},
		{"/style single grid", "card|table"},
	} {
		reply := e.send(200, bad.cmd)
		if !strings.Contains(reply, bad.want) {
			t.Fatalf("%s reply = %q, want %q", bad.cmd, reply, bad.want)
		}
	}

	// Toggle speed_max and speed_series in styleHideCard.
	e.send(200, "/style")
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblHideColumns)
	hideCard := e.api.cardAt(t, 200, 0)
	e.click(t, 200, hideCard, "○ 最大速度")
	hideCard = e.api.cardAt(t, 200, 0)
	e.click(t, 200, hideCard, "○ 每秒时序图")

	prefs, err := e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(prefs.ReportPrefs.HideColumns, "speed_max") ||
		!slices.Contains(prefs.ReportPrefs.HideColumns, "speed_series") {
		t.Fatalf("HideColumns = %#v, want speed_max & speed_series", prefs.ReportPrefs.HideColumns)
	}

	// Clear hidden columns back to explicit empty slice.
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblShowAll)
	prefs, err = e.ctrl.GetUserPreferences(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	if prefs.ReportPrefs.HideColumns == nil || len(prefs.ReportPrefs.HideColumns) != 0 {
		t.Fatalf("HideColumns after show-all = %#v, want non-nil empty []string{}", prefs.ReportPrefs.HideColumns)
	}
}

func TestInviteReportPNGUsesSharedQueryParserForNewOptions(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	setupGroup(t, e)

	msg := &Message{
		MessageID: 95, ThreadID: 48,
		From: &User{ID: 200, FirstName: "Sponsor"},
		Chat: Chat{ID: -10001, Type: "supergroup"},
		Text: "/invite #fast",
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	_, invID, _ := strings.Cut(findButton(t, e.api.cardAt(t, -10001, 48), "💬 私聊提交").URL, "?start=invite_")
	e.send(200, "/start invite_"+invID)
	e.send(200, nativeYAML)
	jobs, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(jobs) != 1 {
		t.Fatalf("invite tasks = %v err=%v", jobs, err)
	}
	e.dispatch(jobs[0].TaskID)

	sess200, err := e.ctrl.TelegramSession(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	handler := e.bot.InviteHandler(e.ctrl.HTTPAuthenticator(nil))

	validURL := "http://localhost/v1/telegram/invites/" + invID + "/report.png?style=classic&speed_unit=Mbps&single_node_view=table&color_preset=vivid&latency_color=emerald&speed_color=rose&scale_tiers=9&watermark_enabled=true&watermark_text=TG&watermark_opacity=12&hide_columns=speed_max,speed_series"
	req := httptest.NewRequest(http.MethodGet, validURL, nil)
	req.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess200.Token})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid invite report.png status=%d body=%s", rec.Code, rec.Body.String())
	}
	if _, err := png.DecodeConfig(bytes.NewReader(rec.Body.Bytes())); err != nil {
		t.Fatalf("invalid PNG response: %v", err)
	}

	for _, badQuery := range []string{"speed_unit=KB/s", "style=retro", "single_node_view=grid", "watermark_opacity=99", "latency_color=neon", "speed_color=amber", "scale_tiers=5"} {
		badReq := httptest.NewRequest(http.MethodGet, "http://localhost/v1/telegram/invites/"+invID+"/report.png?"+badQuery, nil)
		badReq.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess200.Token})
		badRec := httptest.NewRecorder()
		handler.ServeHTTP(badRec, badReq)
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("invite report.png?%s status=%d, want 400", badQuery, badRec.Code)
		}
	}
}

func TestInviteContextAndReportPNGUseScopedGroupReportPrefs(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	setupGroup(t, e)

	// Configure distinct instance, group, and sponsor personal report_prefs.
	if _, err := e.ctrl.SaveReportDefaults(ctx, "100", control.UserPreferences{}.ReportPrefs.Merge(model.ReportPreferences{
		Theme:        model.ReportThemePaper,
		ColorPreset:  model.ColorPresetOceanGrad,
		LatencyColor: model.MonoColorAmber,
		ScaleTiers:   model.ScaleTiersStandard,
	})); err != nil {
		t.Fatal(err)
	}
	g, err := e.ctrl.Group(ctx, "-10001")
	if err != nil {
		t.Fatal(err)
	}
	pol := g.Policy
	pol.ReportPrefs = &model.ReportPreferences{
		Theme:        model.ReportThemeDark,
		LatencyColor: model.MonoColorEmerald,
		SpeedColor:   model.MonoColorRose,
		ScaleTiers:   model.ScaleTiersFine,
	}
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", "-10001", pol); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", control.UserPreferences{
		ReportPrefs: model.ReportPreferences{
			Theme:        model.ReportThemeOcean,
			LatencyColor: model.MonoColorSky,
			SpeedColor:   model.MonoColorViolet,
			ScaleTiers:   model.ScaleTiersStandard,
		},
	}); err != nil {
		t.Fatal(err)
	}

	msg := &Message{
		MessageID: 96, ThreadID: 49,
		From: &User{ID: 200, FirstName: "Sponsor"},
		Chat: Chat{ID: -10001, Type: "supergroup"},
		Text: "/invite #fast",
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	_, invID, _ := strings.Cut(findButton(t, e.api.cardAt(t, -10001, 49), "💬 私聊提交").URL, "?start=invite_")
	e.send(200, "/start invite_"+invID)
	e.send(200, nativeYAML)
	jobs, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(jobs) != 1 {
		t.Fatalf("invite tasks = %v err=%v", jobs, err)
	}
	e.dispatch(jobs[0].TaskID)

	sess200, err := e.ctrl.TelegramSession(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	handler := e.bot.InviteHandler(e.ctrl.HTTPAuthenticator(nil))

	// GET /v1/telegram/invites/{id} returns effective group report_prefs (NOT sponsor's personal prefs).
	ctxReq := httptest.NewRequest(http.MethodGet, "http://localhost/v1/telegram/invites/"+invID, nil)
	ctxReq.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess200.Token})
	ctxRec := httptest.NewRecorder()
	handler.ServeHTTP(ctxRec, ctxReq)
	if ctxRec.Code != http.StatusOK {
		t.Fatalf("GET invite context status=%d body=%s", ctxRec.Code, ctxRec.Body.String())
	}
	var ic inviteContextResponse
	if err := json.Unmarshal(ctxRec.Body.Bytes(), &ic); err != nil {
		t.Fatal(err)
	}
	if ic.ReportPrefs.Theme != model.ReportThemeDark ||
		ic.ReportPrefs.LatencyColor != model.MonoColorEmerald ||
		ic.ReportPrefs.SpeedColor != model.MonoColorRose ||
		ic.ReportPrefs.ScaleTiers != model.ScaleTiersFine ||
		ic.ReportPrefs.ColorPreset != model.ColorPresetOceanGrad {
		t.Fatalf("InviteContext.ReportPrefs = %+v, want group dark/emerald/rose/9 + instance ocean_grad", ic.ReportPrefs)
	}

	// Invite report.png reflects group report_prefs and changes when group report_prefs is cleared.
	fetchInvitePNG := func() []byte {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "http://localhost/v1/telegram/invites/"+invID+"/report.png?scale=1", nil)
		r.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess200.Token})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("invite report.png status=%d body=%s", w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	groupPNG := fetchInvitePNG()

	pol.ReportPrefs = nil
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", "-10001", pol); err != nil {
		t.Fatal(err)
	}
	inheritedPNG := fetchInvitePNG()
	if bytes.Equal(groupPNG, inheritedPNG) {
		t.Fatal("invite report.png did not change when group report_prefs was disabled")
	}
}

func TestInviteContextAndReportPNGScaleTiersClearsInheritedCustomThresholds(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	setupGroup(t, e)

	// fakeExecutor emits TCP latencies of 0, 11, 12, 13 ms, so [5, 10, 15, 25] places
	// nodes 1..3 in mid/high custom tiers whereas built-in 7/9 tiers place all of them in tier 0.
	instLat := []int{5, 10, 15, 25}
	instSpd := []float64{20, 100, 300, 800}
	if _, err := e.ctrl.SaveReportDefaults(ctx, "100", model.ReportPreferences{
		Theme:             model.ReportThemeLight,
		ScaleTiers:        model.ScaleTiersStandard,
		LatencyThresholds: instLat,
		SpeedThresholds:   instSpd,
	}); err != nil {
		t.Fatal(err)
	}

	// Group sets explicit ScaleTiers=9 (no custom thresholds) -> clears instance custom thresholds in InviteContext.
	g, err := e.ctrl.Group(ctx, "-10001")
	if err != nil {
		t.Fatal(err)
	}
	pol := g.Policy
	pol.ReportPrefs = &model.ReportPreferences{ScaleTiers: model.ScaleTiersFine}
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", "-10001", pol); err != nil {
		t.Fatal(err)
	}

	msg := &Message{
		MessageID: 97, ThreadID: 50,
		From: &User{ID: 200, FirstName: "Sponsor"},
		Chat: Chat{ID: -10001, Type: "supergroup"},
		Text: "/invite #fast",
	}
	if err := e.bot.HandleUpdate(ctx, Update{Message: msg}); err != nil {
		t.Fatal(err)
	}
	_, invID, _ := strings.Cut(findButton(t, e.api.cardAt(t, -10001, 50), "💬 私聊提交").URL, "?start=invite_")
	e.send(200, "/start invite_"+invID)
	e.send(200, nativeYAML)
	jobs, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
	if err != nil || len(jobs) != 1 {
		t.Fatalf("invite tasks = %v err=%v", jobs, err)
	}
	e.dispatch(jobs[0].TaskID)

	sess200, err := e.ctrl.TelegramSession(ctx, "200")
	if err != nil {
		t.Fatal(err)
	}
	handler := e.bot.InviteHandler(e.ctrl.HTTPAuthenticator(nil))

	fetchContext := func() inviteContextResponse {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://localhost/v1/telegram/invites/"+invID, nil)
		req.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess200.Token})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET invite context status=%d body=%s", rec.Code, rec.Body.String())
		}
		var ic inviteContextResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &ic); err != nil {
			t.Fatal(err)
		}
		return ic
	}

	icFine := fetchContext()
	if icFine.ReportPrefs.ScaleTiers != model.ScaleTiersFine ||
		icFine.ReportPrefs.LatencyThresholds != nil ||
		icFine.ReportPrefs.SpeedThresholds != nil {
		t.Fatalf("InviteContext(group ScaleTiers=9).ReportPrefs = %+v, want ScaleTiers=9 and nil thresholds", icFine.ReportPrefs)
	}

	// Clearing group ReportPrefs restores inherited Instance custom thresholds in InviteContext,
	// while ?scale_tiers=9 on invite /report.png overrides them cleanly.
	pol.ReportPrefs = nil
	if _, err := e.ctrl.ConfigureGroup(ctx, "100", "-10001", pol); err != nil {
		t.Fatal(err)
	}
	icInherited := fetchContext()
	if !slices.Equal(icInherited.ReportPrefs.LatencyThresholds, instLat) ||
		!slices.Equal(icInherited.ReportPrefs.SpeedThresholds, instSpd) {
		t.Fatalf("InviteContext(inherited).ReportPrefs = %+v, want preserved instance custom thresholds", icInherited.ReportPrefs)
	}

	fetchInvitePNG := func(query string) []byte {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://localhost/v1/telegram/invites/"+invID+"/report.png"+query, nil)
		req.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess200.Token})
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("invite report.png%s status=%d body=%s", query, rec.Code, rec.Body.String())
		}
		return rec.Body.Bytes()
	}
	pngInherited := fetchInvitePNG("?scale=1")
	pngThemeSameNoTier := fetchInvitePNG("?scale=1&theme=light")
	pngQueryFine := fetchInvitePNG("?scale=1&scale_tiers=9")
	pngQueryStd := fetchInvitePNG("?scale=1&scale_tiers=7")
	if !bytes.Equal(pngInherited, pngThemeSameNoTier) {
		t.Fatal("invite report.png?theme=light unexpectedly changed inherited custom thresholds")
	}
	if bytes.Equal(pngInherited, pngQueryFine) {
		t.Fatal("invite report.png?scale_tiers=9 did not override inherited instance custom thresholds")
	}
	if bytes.Equal(pngInherited, pngQueryStd) {
		t.Fatal("invite report.png?scale_tiers=7 did not override inherited instance custom thresholds")
	}
}
