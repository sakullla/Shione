package engine

import (
	"context"
	"fmt"
	"github.com/chromedp/chromedp"
	"github.com/tideecho/tideecho/internal/model"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestResponsesChallengeNeedsCompletedAssistantText(t *testing.T) {
	const body = "{\"status\":\"completed\",\"output\":[{\"role\":\"assistant\",\"status\":\"completed\",\"type\":\"message\",\"content\":[{\"type\":\"output_text\",\"text\":\"123abc\"}]}]}"
	for _, tc := range []struct {
		body, nonce string
		want        bool
	}{{body, "123abc", true}, {body, "wrong", false}, {body, "", false}, {"{\"status\":\"completed\"}", "123abc", false}} {
		result := judgeService(ServiceOpenAI, FetchResult{StatusCode: 200, Body: tc.body}, tc.nonce)
		if (result.status == model.StatusSuccess) != tc.want {
			t.Fatal(result)
		}
	}
}
func TestFunctionalProbeUsesOfficialContentPages(t *testing.T) {
	for _, tc := range []struct {
		id, page string
		valid    bool
	}{{ServiceYouTube, "https://i.ytimg.com/vi/jNQXAC9IVRw/default.jpg", true}, {ServiceYouTube, "https://www.youtube.com.evil.test/watch?v=jNQXAC9IVRw", false}, {ServiceBilibili, "https://www.bilibili.com/video/BV1xx411c7mD", true}, {ServiceTikTok, "https://www.tiktok.com/@example/video/123", true}, {ServiceTikTok, "https://www.tiktok.com/", false}} {
		u, _ := url.Parse(tc.page)
		if (mediaPage(tc.id, u) != "") != tc.valid {
			t.Fatal(tc)
		}
	}
}
func TestBrowserDistinguishesAssistantReplyFromEchoedPrompt(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	alloc, stop := chromedp.NewExecAllocator(ctx, append(chromedp.DefaultExecAllocatorOptions[:], chromedp.Flag("disable-background-networking", true))...)
	defer stop()
	tab, closeTab := chromedp.NewContext(alloc)
	defer closeTab()
	if err := chromedp.Run(tab); err != nil {
		t.Skip("Chromium unavailable")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "<html><body></body></html>") }))
	defer server.Close()
	if err := chromedp.Run(tab, chromedp.Navigate(server.URL)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		role, msg string
		want      bool
	}{{"user", "abc123", false}, {"assistant", "Hello", false}, {"assistant", "abc123", true}} {
		expr := fmt.Sprintf("document.body.innerHTML='<div data-message-author-role=%s>%s</div>'", tc.role, tc.msg)
		var state struct{ Answered bool }
		if err := chromedp.Run(tab, chromedp.Evaluate(expr, nil), chromedp.Evaluate(fmt.Sprintf(browserState, server.URL, "abc123"), &state)); err != nil {
			t.Fatal(err)
		}
		if state.Answered != tc.want {
			t.Fatal(tc)
		}
	}
}
