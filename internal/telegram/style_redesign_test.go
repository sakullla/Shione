package telegram

import (
	"bytes"
	"context"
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

	// 1. Open /style in ZH and verify defaults & new controls.
	e.send(200, "/style")
	sc := e.api.cardAt(t, 200, 0)
	for _, want := range []string{"外观风格　现代热力", "速度单位　MB/s", "单节点样式　详单卡片"} {
		if !strings.Contains(sc.Text, want) {
			t.Fatalf("styleCard missing %q in:\n%s", want, sc.Text)
		}
	}
	findButton(t, sc, "✓ 现代热力")
	findButton(t, sc, "○ 经典饱满")
	findButton(t, sc, "○ 克制极简")
	findButton(t, sc, "⚡ 单位：MB/s")
	findButton(t, sc, "📋 单节点：详单卡片")

	// 2. Tap style-visual, style-unit, style-single callbacks and verify persistence.
	e.click(t, 200, sc, "○ 经典饱满")
	sc = e.api.cardAt(t, 200, 0)
	if !strings.Contains(sc.Text, "外观风格　经典饱满") {
		t.Fatalf("after classic click = %q", sc.Text)
	}
	e.click(t, 200, sc, "○ 克制极简")
	sc = e.api.cardAt(t, 200, 0)
	if !strings.Contains(sc.Text, "外观风格　克制极简") {
		t.Fatalf("after minimal click = %q", sc.Text)
	}
	e.click(t, 200, sc, "⚡ 单位：MB/s")
	sc = e.api.cardAt(t, 200, 0)
	if !strings.Contains(sc.Text, "速度单位　Mbps") {
		t.Fatalf("after unit toggle = %q", sc.Text)
	}
	findButton(t, sc, "⚡ 单位：Mbps")

	e.click(t, 200, sc, "📋 单节点：详单卡片")
	sc = e.api.cardAt(t, 200, 0)
	if !strings.Contains(sc.Text, "单节点样式　紧凑表格") {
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

	// 3. Web updates user preferences -> Telegram /style reflects them immediately.
	prefs.ReportPrefs.Style = model.ReportStyleClassic
	prefs.ReportPrefs.SpeedUnit = model.SpeedUnitMBs
	prefs.ReportPrefs.SingleNodeView = model.SingleNodeViewCard
	if _, err := e.ctrl.SaveUserPreferences(ctx, "200", prefs); err != nil {
		t.Fatal(err)
	}
	e.send(200, "/style")
	synced := e.api.cardAt(t, 200, 0)
	for _, want := range []string{"外观风格　经典饱满", "速度单位　MB/s", "单节点样式　详单卡片"} {
		if !strings.Contains(synced.Text, want) {
			t.Fatalf("Web->TG sync missing %q in:\n%s", want, synced.Text)
		}
	}
	findButton(t, synced, "✓ 经典饱满")
	findButton(t, synced, "⚡ 单位：MB/s")
	findButton(t, synced, "📋 单节点：详单卡片")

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
	findButton(t, enCard, "✓ Classic")
	findButton(t, enCard, "○ Modern")
	findButton(t, enCard, "○ Minimal")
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

	validURL := "http://localhost/v1/telegram/invites/" + invID + "/report.png?style=classic&speed_unit=Mbps&single_node_view=table&color_preset=vivid&watermark_enabled=true&watermark_text=TG&watermark_opacity=12&hide_columns=speed_max,speed_series"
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

	for _, badQuery := range []string{"speed_unit=KB/s", "style=retro", "single_node_view=grid", "watermark_opacity=99"} {
		badReq := httptest.NewRequest(http.MethodGet, "http://localhost/v1/telegram/invites/"+invID+"/report.png?"+badQuery, nil)
		badReq.AddCookie(&http.Cookie{Name: control.SessionCookie, Value: sess200.Token})
		badRec := httptest.NewRecorder()
		handler.ServeHTTP(badRec, badReq)
		if badRec.Code != http.StatusBadRequest {
			t.Fatalf("invite report.png?%s status=%d, want 400", badQuery, badRec.Code)
		}
	}
}
