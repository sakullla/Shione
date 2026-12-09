package telegram

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
)

func pagedReportConfig(c *Config) { c.DisableAutoReport = false; c.PageSize = 1 }

func TestPageDeliveryReauthorizesAfterFirstPhoto(t *testing.T) {
	for _, mode := range []string{"auto-unlink", "manual-unlink", "manual-left-group"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			e := newBotEnv(t, false, pagedReportConfig)
			a, err := e.ctrl.CreateAccount(ctx, "100", control.AccountInput{Username: "browser-user", Password: "personal-password", Grant: true})
			if err != nil {
				t.Fatal(err)
			}
			link, err := e.ctrl.BeginTelegramLink(ctx, a.ID, "200")
			if err != nil {
				t.Fatal(err)
			}
			if err = e.ctrl.ConfirmTelegramLink(ctx, "200", link.Code); err != nil {
				t.Fatal(err)
			}
			if err = e.ctrl.FinishTelegramLink(ctx, a.ID, link.Code); err != nil {
				t.Fatal(err)
			}
			group := ""
			if mode == "manual-left-group" {
				group = "-10001"
				setupGroup(t, e)
				e.send(200, "/start launch_"+e.launchFor(t, 200, 31, "🏢 本群额度"))
			}
			e.send(200, "/preview "+nativeYAML)
			e.send(200, "/items latency.tcp")
			e.send(200, "/run")
			jobs, err := e.ctrl.ScopedTasks(ctx, a.ID, group)
			if err != nil || len(jobs) != 1 {
				t.Fatalf("tasks=%v err=%v", jobs, err)
			}
			id := jobs[0].TaskID
			e.dispatch(id)
			e.api.afterPhoto = func(n int) {
				if n != 1 {
					return
				}
				if group != "" {
					e.api.mu.Lock()
					e.api.nonMember = map[int64]bool{200: true}
					e.api.mu.Unlock()
				} else if err := e.ctrl.UnlinkTelegram(ctx, a.ID); err != nil {
					t.Errorf("unlink: %v", err)
				}
			}
			if mode == "auto-unlink" {
				// Force fallback from sendMediaGroup to per-page uploads to verify
				// per-page re-authorization between page 1 and page 2.
				e.api.mu.Lock()
				e.api.mediaGroupFault = true
				e.api.mu.Unlock()
				e.bot.drain(ctx)
				var state string
				if err := e.bot.db.QueryRow("SELECT state FROM tg_pages WHERE task=? AND page=2", id).Scan(&state); err != nil || state != "failed" {
					t.Fatalf("page state=%s err=%v", state, err)
				}
			} else if err := e.bot.DeliverReport(ctx, a.ID, 200, id); !control.IsCode(err, control.CodeForbidden) {
				t.Fatalf("manual report returned %v", err)
			}
			if e.api.photoCount() != 1 {
				t.Fatalf("sent %d pages after revocation", e.api.photoCount())
			}
		})
	}
}

func TestDraftDiscardInvalidatesBothEntrypoints(t *testing.T) {
	for _, source := range []string{"bot", "web"} {
		t.Run(source, func(t *testing.T) {
			ctx := context.Background()
			e := newBotEnv(t, false)
			setupGroup(t, e)
			entry := e.launchFor(t, 200, 7, "🏢 本群额度")
			e.send(200, "/start launch_"+entry)
			e.send(200, "/preview "+nativeYAML)
			e.click(t, 200, e.api.cardAt(t, 200, 0), "🧪 检测项目")
			e.click(t, 200, e.api.cardAt(t, 200, 0), "🪶 轻量检查")
			card := e.api.cardAt(t, 200, 0)
			p, err := e.ctrl.ContinuationDraft(ctx, "200", entry)
			if err != nil {
				t.Fatal(err)
			}
			if source == "bot" {
				e.send(200, "/cancel")
			} else {
				removeAs := func(actor string) int {
					server := control.NewServer(e.ctrl, func(*http.Request) (string, bool) { return actor, true })
					r := httptest.NewRecorder()
					server.Handler().ServeHTTP(r, httptest.NewRequest(http.MethodDelete, "/v1/drafts/"+p.DraftID, nil))
					return r.Code
				}
				otherWeb, err := e.ctrl.CreateAccount(ctx, "100", control.AccountInput{Username: "other-web", Password: "another-test-password", Grant: true})
				if err != nil {
					t.Fatal(err)
				}
				for _, other := range []string{otherWeb.ID, "301"} {
					if status := removeAs(other); status != http.StatusNotFound {
						t.Fatalf("foreign actor %s deleting draft: HTTP %d", other, status)
					}
				}
				e.send(200, "/start launch_"+entry)
				e.click(t, 200, e.api.cardAt(t, 200, 0), "🧪 检测项目")
				e.click(t, 200, e.api.cardAt(t, 200, 0), "🪶 轻量检查")
				updated, err := e.ctrl.ContinuationDraft(ctx, "200", entry)
				if err != nil || updated.DraftID != p.DraftID || updated.Revision <= p.Revision {
					t.Fatalf("owner could not resume original draft %s at revision %d: %v", p.DraftID, p.Revision, err)
				}
				p = updated
				card = e.api.cardAt(t, 200, 0)
				if status := removeAs("200"); status != http.StatusOK {
					t.Fatalf("owner discard: HTTP %d", status)
				}
			}
			if _, err = e.ctrl.Submit(ctx, "200", control.SubmitRequest{DraftID: p.DraftID, Revision: p.Revision}); !control.IsCode(err, control.CodeNotFound) {
				t.Fatalf("old preview submit: %v", err)
			}
			if _, err = e.ctrl.ContinuationDraft(ctx, "200", entry); !control.IsCode(err, control.CodeNotFound) {
				t.Fatalf("old draft restored: %v", err)
			}
			if _, err = e.bot.lookupLaunch(ctx, "200", entry); err == nil {
				t.Fatal("old continuation valid")
			}
			e.click(t, 200, card, "🚀 立即开测")
			e.send(200, "/start launch_"+entry)
			if !strings.Contains(e.api.cardAt(t, 200, 0).Text, "过期") {
				t.Fatal("old private link restored")
			}
			fresh := e.launchFor(t, 200, 7, "🏢 本群额度")
			e.send(200, "/start launch_"+fresh)
			e.send(200, nativeYAML)
			e.click(t, 200, e.api.cardAt(t, 200, 0), lblLaunch)
			jobs, err := e.ctrl.ScopedTasks(ctx, "200", "-10001")
			if err != nil || len(jobs) != 1 {
				t.Fatalf("new tasks=%v err=%v", jobs, err)
			}
		})
	}
}

func TestRetestUsesSourceTopicAndPreservesOtherDraft(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, false)
	setupGroup(t, e)
	a := e.launchFor(t, 200, 11, "🏢 本群额度")
	e.send(200, "/start launch_"+a)
	e.send(200, nativeYAML)
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblLaunch)
	src, _ := e.bot.readLaunch(ctx, a)
	e.dispatch(src.Task)
	e.bot.drain(ctx)
	b := e.launchFor(t, 200, 22, "🏢 本群额度")
	e.send(200, "/start launch_"+b)
	e.send(200, "/preview "+nativeYAML)
	before, _ := e.ctrl.ContinuationDraft(ctx, "200", b)
	e.send(200, "/retest "+src.Task)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🚀 立即开测")
	var newTask string
	var thread int64
	err := e.bot.db.QueryRow("SELECT task,thread FROM tg_delivery WHERE task<>? AND kind='group'", src.Task).Scan(&newTask, &thread)
	if err != nil || thread != 11 {
		t.Fatalf("retest origin=%d err=%v", thread, err)
	}
	e.dispatch(newTask)
	e.bot.drain(ctx)
	if !strings.Contains(e.api.cardAt(t, -10001, 11).Text, "节点 4") || strings.Contains(e.api.cardAt(t, -10001, 22).Text, "节点 4") {
		t.Fatal("summary changed topics")
	}
	after, err := e.ctrl.ContinuationDraft(ctx, "200", b)
	if err != nil || after.DraftID != before.DraftID || after.Revision != before.Revision {
		t.Fatalf("topic B draft changed: %v", err)
	}
}

func TestDisableAutoReportKeepsLiveProgressAndGroupSummary(t *testing.T) {
	ctx := context.Background()
	e := newBotEnv(t, true, func(c *Config) { c.DisableAutoReport = true })
	setupGroup(t, e)
	e.send(200, "/items latency.tcp")
	e.send(200, nativeYAML)
	e.click(t, 200, e.api.cardAt(t, 200, 0), "🚀 立即开测")
	private := e.tasks("200")[0].TaskID
	e.dispatch(private)
	// Let the background loop finish the private progress card first; card
	// edits move it to the end of the chat, and later lookups expect the
	// group draft's preview there.
	for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
		var state string
		if e.bot.db.QueryRow("SELECT state FROM tg_delivery WHERE task=?", private).Scan(&state) == nil && state == "sent" {
			break
		}
	}
	g := e.launchFor(t, 200, 52, "🏢 本群额度")
	e.send(200, "/start launch_"+g)
	e.send(200, nativeYAML)
	e.click(t, 200, e.api.cardAt(t, 200, 0), lblLaunch)
	launch, _ := e.bot.readLaunch(ctx, g)
	e.dispatch(launch.Task)
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		var sent int
		if err := e.bot.db.QueryRow("SELECT count(*) FROM tg_delivery WHERE task=? AND kind='group' AND state='sent'", launch.Task).Scan(&sent); err != nil {
			t.Fatal(err)
		}
		if sent == 1 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	var cardText string
	if err := e.bot.db.QueryRow("SELECT last_text FROM tg_delivery WHERE task=? AND state='sent'", private).Scan(&cardText); err != nil || cardText == "" {
		t.Fatalf("private progress=%q err=%v", cardText, err)
	}
	if !strings.Contains(e.api.cardAt(t, -10001, 52).Text, "节点 4") || e.api.photoCount() != 0 {
		t.Fatalf("group=%s photos=%d", e.api.cardAt(t, -10001, 52).Text, e.api.photoCount())
	}
	if err := e.bot.DeliverReport(ctx, "200", 200, private); err != nil || e.api.photoCount() != 1 {
		t.Fatalf("manual report unavailable: %v", err)
	}
}
