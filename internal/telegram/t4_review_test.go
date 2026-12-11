package telegram

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/model"
)

// startsWithIcon reports whether a button label opens with an icon (emoji,
// arrow, check mark or other symbol) rather than a letter or digit.
func startsWithIcon(s string) bool {
	r, _ := utf8.DecodeRuneInString(strings.TrimSpace(s))
	return r != utf8.RuneError && !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsPunct(r) && !unicode.IsSpace(r)
}

// checkNoIconMix fails when some buttons of a card carry an icon and others
// do not (R1).
func checkNoIconMix(t *testing.T, name string, rows keyboard) {
	t.Helper()
	var icon, plain []string
	for _, row := range rows {
		for _, b := range row {
			if startsWithIcon(b.Text) {
				icon = append(icon, b.Text)
			} else {
				plain = append(plain, b.Text)
			}
		}
	}
	if len(icon) > 0 && len(plain) > 0 {
		t.Errorf("%s mixes buttons with and without an icon: plain %q next to %q", name, plain, icon)
	}
}

func TestIconMixCheckDetectsMixedCards(t *testing.T) {
	mixed := keyboard{{{Text: "清除筛选"}}, {{Text: lblAdjust}}}
	if icon, plain := startsWithIcon(mixed[1][0].Text), startsWithIcon(mixed[0][0].Text); !icon || plain {
		t.Fatalf("startsWithIcon: %v %v", icon, plain)
	}
	for _, s := range []string{"← 返回", "✓ 本地", "○ 本地", "↓ 5s", "★ 规则", "⬜ 清空", "📄 第 1 页 (1–2)"} {
		if !startsWithIcon(s) {
			t.Errorf("%q has no icon", s)
		}
	}
	for _, s := range []string{"第 1 页", "English", "15"} {
		if startsWithIcon(s) {
			t.Errorf("%q has an icon", s)
		}
	}
}

// TestVocabularyLabelsCarryIcon keeps every shared button name, in both
// languages, opening with an icon, so cards built from it never mix.
func TestVocabularyLabelsCarryIcon(t *testing.T) {
	seen := map[string]bool{}
	for _, v := range vocabulary {
		if seen[v] {
			t.Errorf("duplicate vocabulary entry %q", v)
		}
		seen[v] = true
		for _, l := range []lang{langZH, langEN} {
			if s := tr(l, v); !startsWithIcon(s) {
				t.Errorf("%s label %q has no icon", l, s)
			}
		}
		if hasHan(tr(langEN, v)) {
			t.Errorf("English label of %q has Chinese: %q", v, tr(langEN, v))
		}
	}
}

// TestCardsNeverMixIconAndPlainButtons renders the blocked confirmation
// cards, the /test fix cards, the private and group end-of-task cards, the
// items overview and the group quota fallback card and requires each to use
// icons on all of its buttons.
func TestCardsNeverMixIconAndPlainButtons(t *testing.T) {
	ctx := context.Background()
	for _, l := range []lang{langZH, langEN} {
		t.Run(string(l), func(t *testing.T) {
			e := newBotEnv(t, false)
			code := "zh-hans"
			if l == langEN {
				code = "en"
			}
			user := &User{ID: 200, LanguageCode: code}
			if err := e.bot.HandleUpdate(ctx, Update{Message: &Message{MessageID: 1, From: user, Chat: Chat{ID: 200, Type: "private"}, Text: "/preview " + nativeYAML}}); err != nil {
				t.Fatal(err)
			}
			s, err := e.bot.loadSession(ctx, "200", 200, "personal")
			if err != nil || !hasActiveDraft(s) {
				t.Fatalf("draft = %+v err=%v", s, err)
			}
			s.lang = l
			base := s.LastPreview

			// Blocked confirmation cards: filter empty, unavailable items,
			// restriction that a quick check lifts.
			filtered := base
			filtered.Filtered = 0
			filtered.Filter = model.Filter{Include: []string{"nothing"}}
			unavailable := base
			unavailable.Unavailable = []string{"netflix"}
			restricted := base
			restricted.Usage.Backends = nil
			restricted.Usage.Remaining = control.GroupLimits{Tasks: -1, DownloadBytes: -1, UploadBytes: -1}
			restricted.Restrictions = []string{"b1 暂时不能执行限额测速。请选择其他执行位置，或改做轻量检查。"}
			for _, c := range []struct {
				name  string
				p     control.Preview
				first string
			}{
				{"blocked by filter", filtered, lblClearFilter},
				{"blocked by unavailable items", unavailable, lblDropUnavailable},
				{"blocked by restriction", restricted, ""},
			} {
				cs := *s
				cs.editCard = 0
				if err := e.bot.confirmReadyCard(ctx, &cs, c.p, ""); err != nil {
					t.Fatal(err)
				}
				card := e.api.cardAt(t, 200, 0)
				if c.first != "" && card.Markup.Rows[0][0].Text != tr(l, c.first) {
					t.Errorf("%s first row = %+v, want %q", c.name, card.Markup.Rows[0], tr(l, c.first))
				}
				checkNoIconMix(t, c.name, card.Markup.Rows)
			}

			// /test fix cards.
			fixes := []struct {
				name  string
				err   error
				first string
			}{
				{"fix: filter empty", &control.RequestError{Code: control.CodeInvalid, Message: "filtered", Details: control.DirectLaunchDiagnostics{Valid: 4, Filtered: 0}}, lblClearFilter},
				{"fix: backend offline", &control.RequestError{Code: control.CodeBackendOffline, Message: "offline", Details: control.DirectLaunchDiagnostics{Valid: 4, Filtered: 4, Backends: base.Backends, Offline: []string{"b1"}}}, lblSwitchBackend},
				{"fix: no visible backend", &control.RequestError{Code: control.CodeBackendOffline, Message: "offline", Details: control.DirectLaunchDiagnostics{Valid: 4, Filtered: 4}}, lblAccount},
				{"fix: items unavailable", &control.RequestError{Code: control.CodeItemDisabled, Message: "disabled", Details: control.DirectLaunchDiagnostics{Unavailable: []string{"netflix"}}}, lblDropUnavailable},
				{"fix: restriction", &control.RequestError{Code: control.CodeInvalid, Message: "restricted", Details: control.DirectLaunchDiagnostics{Valid: 4, Filtered: 4, Restrictions: restricted.Restrictions}}, lblLightRun},
				{"fix: quota", &control.RequestError{Code: control.CodeQuotaExceeded, Message: "quota", Details: control.QuotaExceeded{LimitKind: "space", Resource: "tasks"}}, lblLightRun},
				{"fix: speed", &control.RequestError{Code: control.CodeInvalid, Message: "speed", Details: control.SpeedLimitExceeded{BackendID: "b1", BackendName: "本地", Direction: "download", Requested: 60, MaxSeconds: 20}}, lblResetParamsRun},
				{"fix: concurrency", &control.RequestError{Code: control.CodeInvalid, Message: "conc", Details: control.ConcurrencyLimitExceeded{BackendName: "本地", Requested: 10, MaxConcurrency: 2}}, lblResetParamsRun},
			}
			for _, f := range fixes {
				cs := *s
				cs.editCard = 0
				if err := e.bot.handleDirectLaunchFailure(ctx, &cs, f.err); err != nil {
					t.Fatal(err)
				}
				card := e.api.cardAt(t, 200, 0)
				if len(card.Markup.Rows) == 0 || card.Markup.Rows[0][0].Text != tr(l, f.first) {
					t.Errorf("%s rows = %+v, want %q first", f.name, card.Markup.Rows, tr(l, f.first))
				}
				checkNoIconMix(t, f.name, card.Markup.Rows)
			}

			// Items overview.
			if err := e.bot.itemsCategoryOverviewCard(ctx, s); err != nil {
				t.Fatal(err)
			}
			items := e.api.cardAt(t, 200, 0)
			findButton(t, items, tr(l, lblSelectAll))
			checkNoIconMix(t, "items overview", items.Markup.Rows)

			// Private end-of-task card, with the share row.
			if err := e.bot.HandleUpdate(ctx, Update{Message: &Message{MessageID: 2, From: user, Chat: Chat{ID: 200, Type: "private"}, Text: "/test #fast " + nativeYAML}}); err != nil {
				t.Fatal(err)
			}
			task := e.tasks("200")[0].TaskID
			if _, err := e.bot.db.Exec(`INSERT INTO tg_launches(id,actor,tgid,chat,thread,card,group_id,expires,task) VALUES('share-origin','200',200,-10001,1,0,'',?,?)`, time.Now().Add(time.Hour).Unix(), task); err != nil {
				t.Fatal(err)
			}
			e.dispatch(task)
			e.bot.drain(ctx)
			terminal := e.api.cardAt(t, 200, 0)
			findButton(t, terminal, tr(l, lblShare))
			checkNoIconMix(t, "private terminal", terminal.Markup.Rows)

			// Group end-of-task card.
			keys, err := e.bot.groupTaskKeys(ctx, delivery{Task: task, Actor: "200", TG: 200, Chat: -10001, Thread: 1}, true)
			if err != nil {
				t.Fatal(err)
			}
			if got := keys[0][0].Text; got != tr(l, lblReportDM) {
				t.Errorf("group terminal first button = %q", got)
			}
			checkNoIconMix(t, "group terminal", keys)
		})
	}
}

// TestGroupQuotaFallbackUsesSharedName: a member who lost personal rights
// after the scope card was shown gets the shared "🏢 本群额度" name, not a
// second name for the same action.
func TestGroupQuotaFallbackUsesSharedName(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	setupGroup(t, e)
	if _, err := e.ctrl.CreateUser(ctx, "100", control.UserInput{ID: "303", Name: "Carol"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.Grant(ctx, "100", "303"); err != nil {
		t.Fatal(err)
	}
	legacyMsg, err := e.bot.client.sendCard(ctx, -10001, 61, hb("新测试"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ctrl.Revoke(ctx, "100", "303"); err != nil {
		t.Fatal(err)
	}
	if err := e.bot.chooseGroup(ctx, launch{ID: nonce(), Actor: "303", TGID: 303, Chat: -10001, Thread: 61, Card: legacyMsg.MessageID}, "personal", "", langZH); err != nil {
		t.Fatal(err)
	}
	denied := e.api.cardAt(t, -10001, 61)
	if rows := denied.Markup.Rows; len(rows) != 1 || len(rows[0]) != 2 || rows[0][0].Text != lblGroupQuota || rows[0][1].Text != lblCancel {
		t.Fatalf("fallback rows = %+v", rows)
	}
	e.click(t, 303, denied, lblGroupQuota)
	fallback := e.api.cardAt(t, -10001, 61)
	findButton(t, fallback, lblDMFill)
	checkNoIconMix(t, "group fill-in card", fallback.Markup.Rows)
}

// TestNoVisibleBackendAndUsageErrorsOfferNextStep: a private /test in a
// scope without any visible backend, /preview and /run without input and
// /filter or /params usage errors answer with cards that lead somewhere.
func TestNoVisibleBackendAndUsageErrorsOfferNextStep(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	buttons := func(c sentMessage) []string {
		var out []string
		for _, row := range c.Markup.Rows {
			for _, b := range row {
				out = append(out, b.Text)
			}
		}
		return out
	}

	e.send(200, "/preview")
	if c := e.api.cardAt(t, 200, 0); c.Text != msgNoInput || !slices.Equal(buttons(c), []string{lblHelp, lblHome}) {
		t.Fatalf("/preview without input = %q %v", c.Text, buttons(c))
	}
	e.send(200, "/run")
	if c := e.api.cardAt(t, 200, 0); c.Text != msgNoInput || !slices.Equal(buttons(c), []string{lblHelp, lblHome}) {
		t.Fatalf("/run without input = %q %v", c.Text, buttons(c))
	}
	e.send(200, "/filter bogus")
	filter := e.api.cardAt(t, 200, 0)
	if !strings.HasPrefix(filter.Text, "用法：/filter") || !slices.Equal(buttons(filter), []string{lblFilter, lblHelp}) {
		t.Fatalf("/filter usage = %q %v", filter.Text, buttons(filter))
	}
	e.click(t, 200, filter, lblFilter)
	if c := e.api.cardAt(t, 200, 0); !strings.Contains(c.Text, "节点筛选") {
		t.Fatalf("filter next step = %q", c.Text)
	}
	e.send(200, "/params bogus")
	params := e.api.cardAt(t, 200, 0)
	if !strings.HasPrefix(params.Text, "用法：/params") || !slices.Equal(buttons(params), []string{lblParams, lblHelp}) {
		t.Fatalf("/params usage = %q %v", params.Text, buttons(params))
	}
	e.send(200, "/params timeout=1")
	if c := e.api.cardAt(t, 200, 0); !strings.Contains(c.Text, "总超时") || !slices.Equal(buttons(c), []string{lblParams, lblHelp}) {
		t.Fatalf("/params value = %q %v", c.Text, buttons(c))
	}

	// No backend registered any more: the probe of the delivery review.
	if err := e.ctrl.DeleteBackend(ctx, "100", "b1"); err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"/test " + nativeYAML, nativeYAML} {
		e.send(200, text)
		card := e.api.cardAt(t, 200, 0)
		if !strings.Contains(card.Text, "当前没有可用的在线后端") || !slices.Equal(buttons(card), []string{lblAccount, lblHelp, lblHome}) {
			t.Fatalf("%q without visible backend = %q %v", text[:6], card.Text, buttons(card))
		}
		e.click(t, 200, card, lblAccount)
		if c := e.api.cardAt(t, 200, 0); !strings.Contains(c.Text, "账号与用量") {
			t.Fatalf("account next step = %q", c.Text)
		}
	}
}

// TestUnopenedGroupRemovesSubscriptionsAndAnswersMembers: a refused command
// that carries a subscription (inline, as a file or in the replied message of
// /test) is deleted right away with the private warning on failure. A
// group-wide reason stays throttled, while a member reason still answers
// each retry with a short self-deleting notice.
func TestUnopenedGroupRemovesSubscriptionsAndAnswersMembers(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	now := time.Now()
	e.bot.now = func() time.Time { return now }
	other := Chat{ID: -20002, Type: "supergroup"}

	e.groupMsg(t, &Message{MessageID: 30, From: &User{ID: 200}, Chat: other, Text: "/test@TestBot https://example.com/sub?token=secret"})
	if !strings.Contains(e.api.lastMessage(), "本群暂未开通测试") || strings.Contains(e.api.allMessages(), "secret") {
		t.Fatalf("first notice: %s", e.api.allMessages())
	}
	if next, warn, submitter, ok := e.pendingDelete(t, -20002, 30); !ok || warn != 1 || submitter != 200 || next > now.Unix() {
		t.Fatalf("subscription command next=%d warn=%d submitter=%d ok=%v", next, warn, submitter, ok)
	}
	sent := e.api.count()
	// Within the quiet window: no second card, but the subscription in the
	// replied message of /test and in "@bot <sub>" is still removed.
	e.groupMsg(t, &Message{MessageID: 32, From: &User{ID: 301}, Chat: other, Text: "/test@TestBot",
		ReplyTo: &Message{MessageID: 31, From: &User{ID: 302}, Chat: other, Text: "vmess://abc"}})
	e.groupMsg(t, &Message{MessageID: 33, From: &User{ID: 301}, Chat: other, Text: "@TestBot https://example.com/sub2"})
	e.groupMsg(t, &Message{MessageID: 34, From: &User{ID: 301}, Chat: other, Text: "/invite@TestBot"})
	if e.api.count() != sent {
		t.Fatalf("group-wide notice repeated: %s", e.api.allMessages())
	}
	for _, msg := range []int64{31, 33} {
		if _, warn, _, ok := e.pendingDelete(t, -20002, msg); !ok || warn != 1 {
			t.Fatalf("message %d warn=%d ok=%v, want an immediate sensitive delete", msg, warn, ok)
		}
	}
	for _, msg := range []int64{32, 34} {
		if _, warn, _, ok := e.pendingDelete(t, -20002, msg); !ok || warn != 0 {
			t.Fatalf("plain command %d warn=%d ok=%v", msg, warn, ok)
		}
	}
	// Without delete permission the sender of the subscription is warned.
	e.api.mu.Lock()
	e.api.deleteError = 400
	e.api.mu.Unlock()
	e.bot.cleanGroupSources(ctx)
	if !strings.Contains(e.api.allMessages(), "源消息未能删除") {
		t.Fatalf("no private warning for an undeletable subscription:\n%s", e.api.allMessages())
	}
	e.api.mu.Lock()
	e.api.deleteError = 0
	e.api.mu.Unlock()

	// A member reason (whitelist) answers every retry.
	setupGroup(t, e)
	g, err := e.ctrl.Group(ctx, "-10001")
	if err != nil {
		t.Fatal(err)
	}
	g.Policy.ListedOnly = true
	g.Policy.TelegramUsers = []string{"200"}
	if _, err = e.ctrl.ConfigureGroup(ctx, "100", g.ID, g.Policy); err != nil {
		t.Fatal(err)
	}
	e.groupMsg(t, &Message{MessageID: 40, From: &User{ID: 301}, ThreadID: 3, Text: "/invite@TestBot"})
	first := e.api.cardAt(t, -10001, 3)
	if !strings.Contains(first.Text, "本群暂未开通测试") || !strings.Contains(first.Text, "白名单") {
		t.Fatalf("whitelist card = %q", first.Text)
	}
	e.groupMsg(t, &Message{MessageID: 41, From: &User{ID: 301}, ThreadID: 4, Text: "/test@TestBot " + nativeYAML})
	retry := e.api.cardAt(t, -10001, 4)
	if retry.ID == first.ID || !strings.Contains(retry.Text, "白名单") || strings.Contains(retry.Text, "-10001") {
		t.Fatalf("retry within the quiet window = %+v", retry)
	}
	if next, _, _, ok := e.pendingDelete(t, -10001, retry.ID); !ok || next != now.Add(transientNoticeLife).Unix() {
		t.Fatalf("short notice cleanup next=%d ok=%v", next, ok)
	}
	if _, warn, _, ok := e.pendingDelete(t, -10001, 41); !ok || warn != 1 {
		t.Fatalf("whitelisted retry with nodes warn=%d ok=%v", warn, ok)
	}
	if next, warn, _, ok := e.pendingDelete(t, -10001, 40); !ok || warn != 0 || next != now.Add(transientNoticeLife).Unix() {
		t.Fatalf("plain command cleanup next=%d warn=%d ok=%v", next, warn, ok)
	}
}

// TestGroupNoticeThrottleRecordedOnlyAfterSend: a notice that could not be
// sent does not mute the group; old throttle entries are pruned.
func TestGroupNoticeThrottleRecordedOnlyAfterSend(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	registerBackend(t, e, "b2", "二号", false)
	if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
		ID: "-10001", Name: "测试群", Enabled: true, Backends: []string{"b1", "b2"},
		Limits: control.GroupLimits{Tasks: 20, DownloadBytes: 50000, UploadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	e.bot.now = func() time.Time { return now }
	e.api.mu.Lock()
	e.api.blockedDM = map[int64]bool{-10001: true}
	e.api.mu.Unlock()
	if err := e.bot.HandleUpdate(ctx, Update{Message: &Message{MessageID: 20, From: &User{ID: 200}, Chat: Chat{ID: -10001, Type: "supergroup"}, ThreadID: 7, Text: "/test"}}); err == nil {
		t.Fatal("blocked send reported success")
	}
	e.api.mu.Lock()
	e.api.blockedDM = nil
	e.api.mu.Unlock()
	e.groupMsg(t, &Message{MessageID: 21, From: &User{ID: 200}, ThreadID: 8, Text: "/test"})
	if hint := e.api.cardAt(t, -10001, 8); !strings.Contains(hint.Text, "/test@testbot") {
		t.Fatalf("notice after a failed send = %q", hint.Text)
	}

	stamp, ok := e.bot.allowGroupNotice("-30003:1")
	if !ok {
		t.Fatal("fresh key refused")
	}
	if _, ok := e.bot.allowGroupNotice("-30003:1"); ok {
		t.Fatal("key not reserved")
	}
	e.bot.releaseGroupNotice("-30003:1", stamp)
	if _, ok := e.bot.allowGroupNotice("-30003:1"); !ok {
		t.Fatal("released key still reserved")
	}
	now = now.Add(groupNoticeQuiet)
	e.bot.pruneGroupNotices()
	n := 0
	e.bot.groupNotices.Range(func(any, any) bool { n++; return true })
	if n != 0 {
		t.Fatalf("%d throttle entries left after the quiet window", n)
	}
}

// TestBareReplyTestOnlyHints: a /test without @bot that replies to a member
// (koipy's usual pattern) gets the usage notice and starts nothing; a reply
// to this bot's own message and /test@bot keep working.
func TestBareReplyTestOnlyHints(t *testing.T) {
	e := newBotEnv(t, false)
	setupGroup(t, e)
	sub := &Message{MessageID: 60, From: &User{ID: 301}, ThreadID: 9, Text: "https://example.com/sub?token=x"}
	e.groupMsg(t, &Message{MessageID: 61, From: &User{ID: 200}, ThreadID: 9, Text: "/test", ReplyTo: sub})
	hint := e.api.cardAt(t, -10001, 9)
	if !strings.Contains(hint.Text, "/test@testbot") || len(hint.Markup.Rows) != 0 {
		t.Fatalf("bare reply /test = %+v", hint)
	}
	if n := e.countRows(t, "SELECT count(*) FROM tg_group_sources"); n != 0 {
		t.Fatalf("bare reply /test staged %d inputs", n)
	}
	for _, msg := range []int64{60, 61} {
		if _, _, _, ok := e.pendingDelete(t, -10001, msg); ok {
			t.Fatalf("bare reply /test queued message %d for deletion", msg)
		}
	}
	// A reply to another bot stays silent.
	before := e.api.count()
	e.groupMsg(t, &Message{MessageID: 62, From: &User{ID: 200}, ThreadID: 10, Text: "/test", ReplyTo: &Message{MessageID: 59, From: &User{ID: 777, IsBot: true, Username: "koipybot"}, Text: "x"}})
	if e.api.count() != before {
		t.Fatalf("reply to another bot answered: %s", e.api.lastMessage())
	}
	// /test@bot replying to a node message launches directly!
	validSub := &Message{MessageID: 60, From: &User{ID: 301}, ThreadID: 9, Text: nativeYAML}
	e.groupMsg(t, &Message{MessageID: 63, From: &User{ID: 200}, ThreadID: 11, Text: "/test@TestBot", ReplyTo: validSub})
	if c := e.api.cardAt(t, -10001, 11); !strings.Contains(c.Text, "⏳ 排队中") {
		t.Fatalf("/test@bot reply = %q", c.Text)
	}
	// A reply to this bot's own message keeps addressing it and opens the unified invite card.
	own := e.api.cardAt(t, -10001, 11)
	e.groupMsg(t, &Message{MessageID: 64, From: &User{ID: 200}, ThreadID: 12, Text: "/test", ReplyTo: &Message{MessageID: own.ID, From: &User{ID: 999, IsBot: true, Username: "testbot"}, Text: own.Text}})
	if c := e.api.cardAt(t, -10001, 12); !strings.Contains(c.Text, "测试邀请") {
		t.Fatalf("reply to the bot = %q", c.Text)
	}
}

// TestClaimedGroupSourceSurvivesExpirySweep: once a launch claims a staged
// input, the expiry sweep running during the submission leaves it alone.
func TestClaimedGroupSourceSurvivesExpirySweep(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	registerBackend(t, e, "b2", "二号", false)
	if _, err := e.ctrl.AllocateGroup(ctx, "100", control.GroupAllocation{
		ID: "-10001", Name: "测试群", Enabled: true, Backends: []string{"b1", "b2"},
		Limits: control.GroupLimits{Tasks: 20, DownloadBytes: 50000, UploadBytes: -1},
	}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	e.bot.now = func() time.Time { return now }
	e.groupMsg(t, &Message{MessageID: 70, From: &User{ID: 200}, ThreadID: 13, Text: "/test@TestBot " + nativeYAML})
	card := e.api.cardAt(t, -10001, 13)
	var id string
	if err := e.bot.db.QueryRow("SELECT id FROM tg_group_sources").Scan(&id); err != nil {
		t.Fatal(err)
	}
	now = now.Add(15*time.Minute - time.Second)
	raw, command, _, err := e.bot.claimGroupSource(ctx, -10001, id)
	if err != nil || raw == "" || command != 70 {
		t.Fatalf("claim raw=%d command=%d err=%v", len(raw), command, err)
	}
	// The original expiry passes while the launch is still submitting.
	now = now.Add(2 * time.Second)
	e.bot.expireGroupSources(ctx)
	if c := e.api.cardAt(t, -10001, 13); c.ID == card.ID && strings.Contains(c.Text, "输入已过期") {
		t.Fatalf("claimed input was expired: %q", c.Text)
	}
	if n := e.countRows(t, "SELECT count(*) FROM tg_group_sources"); n != 1 {
		t.Fatalf("claimed row taken by the sweep: %d rows", n)
	}
	// A non-expired row is never taken by the expiry path.
	if taken, err := e.bot.takeGroupSource(ctx, -10001, id, 200, true); err != nil || taken {
		t.Fatalf("expiry took a claimed row: taken=%v err=%v", taken, err)
	}
	// An expired claim is closed as usual.
	now = now.Add(groupSourceClaim + time.Minute)
	e.bot.expireGroupSources(ctx)
	if n := e.countRows(t, "SELECT count(*) FROM tg_group_sources"); n != 0 {
		t.Fatalf("stale claim not expired: %d rows", n)
	}
	// An expired row cannot be claimed.
	if raw, _, _, err := e.bot.claimGroupSource(ctx, -10001, id); err != nil || raw != "" {
		t.Fatalf("claimed a removed row: %q %v", raw, err)
	}
}
