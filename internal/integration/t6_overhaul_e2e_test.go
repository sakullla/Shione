package integration

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/telegram"
)

func putJSON(t *testing.T, client *http.Client, url, token string, in, out any) int {
	t.Helper()
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal PUT %s: %v", url, err)
	}
	req, err := http.NewRequest(http.MethodPut, url, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("build PUT %s: %v", url, err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("PUT %s: %v", url, err)
	}
	defer resp.Body.Close()
	if out != nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatalf("decode PUT %s: %v", url, err)
		}
	}
	return resp.StatusCode
}

func multiNodeYAML(proxyPort, count int) string {
	var b strings.Builder
	b.WriteString("proxies:\n")
	for i := 1; i <= count; i++ {
		fmt.Fprintf(&b, "  - name: \"Node-%02d\"\n    type: socks5\n    server: 127.0.0.1\n    port: %d\n", i, proxyPort)
	}
	return b.String()
}

// TestSpaceDefaultsAndMultiBackendExplicitSelectionEndToEnd verifies R1 & R2
// across real standalone control + remote worker processes:
//  1. >=2 online backends with no pinned default -> manual_required & direct
//     submit without backends is rejected (never silently picks a backend).
//  2. Personal PUT /v1/preferences pins default_items & default_backends and
//     direct submit runs on the pinned remote worker with those items.
//  3. Group space defaults are strictly isolated from personal defaults and
//     configurable via PUT /v1/groups/{id}/policy.
//  4. Regular report.png decouples topology from the matrix while ?view=topology
//     renders the dedicated topology view.
func TestSpaceDefaultsAndMultiBackendExplicitSelectionEndToEnd(t *testing.T) {
	ctx := context.Background()
	proxy := newTestSocks5(t)
	target := newTestTarget(t)

	exitEcho := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ip":"203.0.113.42","country_code":"HK","country":"Hong Kong","isp":"TestISP"}`))
	}))
	defer exitEcho.Close()

	allTargets := append(latencyTargets(target), Target{Purpose: "exit_echo", URL: exitEcho.URL})

	// Start a real remote worker backend (edge-b).
	remoteWorker, err := Start(ctx, Config{
		Role:    RoleBackend,
		DataDir: t.TempDir(),
		Backend: Worker{
			ID:                 "edge-b",
			Listen:             "127.0.0.1:0",
			Token:              "worker-b-secret",
			MaxConcurrentNodes: 2,
			Targets:            allTargets,
		},
	})
	if err != nil {
		t.Fatalf("start remote worker: %v", err)
	}
	t.Cleanup(func() { _ = remoteWorker.Close() })

	// Start standalone control with local backend (edge-a) + remote backend (edge-b).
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
					"alice-token": "5001",
				},
			},
		},
		Users:   []User{{ID: "5001", Name: "Alice", Grant: true}},
		Targets: allTargets,
		Backends: []Backend{
			{ID: "edge-a", Name: "Edge A", Kind: string(model.BackendLocal), State: string(model.BackendOnline), MaxConcurrentNodes: 2},
			{ID: "edge-b", Name: "Edge B", Kind: string(model.BackendRemote), Address: remoteWorker.WorkerURL(), Token: "worker-b-secret", State: string(model.BackendOnline), MaxConcurrentNodes: 2},
		},
	})
	if err != nil {
		t.Fatalf("start standalone control: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	// Verify 5001 as a group admin of -10099.
	const gid = "-10099"
	app.Controller().SetGroupMemberVerifier(func(ctx context.Context, groupID, telegramID string) (control.GroupMembership, error) {
		if groupID == gid && telegramID == "5001" {
			return control.GroupMembership{Member: true, Admin: true}, nil
		}
		return control.GroupMembership{}, nil
	})
	if _, err := app.Controller().AllocateGroup(ctx, "root", control.GroupAllocation{
		ID:       gid,
		Name:     "Multi-Backend QA Group",
		Enabled:  true,
		Backends: []string{"edge-a", "edge-b"},
		Limits:   control.GroupLimits{Tasks: 10, DownloadBytes: -1, UploadBytes: -1},
	}); err != nil {
		t.Fatalf("allocate group: %v", err)
	}

	base := app.ControlURL()
	client := &http.Client{Timeout: 30 * time.Second}

	// 1. Personal catalog sees 2 online backends with no pinned default -> manual_required.
	var cat control.CatalogView
	if code := getJSON(t, client, base+"/v1/catalog", "alice-token", &cat); code != http.StatusOK {
		t.Fatalf("GET /v1/catalog status = %d", code)
	}
	if cat.BackendSelectionMode != control.BackendSelectionManualRequired || len(cat.DefaultBackends) != 0 {
		t.Fatalf("expected manual_required with empty default_backends, got mode=%q defaults=%v", cat.BackendSelectionMode, cat.DefaultBackends)
	}

	// Direct submit without backends MUST be rejected (never silently picks a backend).
	if code := postJSON(t, client, base+"/v1/tasks", "alice-token", control.SubmitRequest{
		Direct: true,
		Input:  control.InputRequest{Kind: model.InputNativeYAML, Value: workingOnlyYAML(proxy.Port())},
		Items:  []string{engine.ItemTCPPing},
	}, nil); code != http.StatusBadRequest {
		t.Fatalf("direct submit without backend under manual_required: status=%d, want 400", code)
	}

	// 2. Pin personal default_items & default_backends via PUT /v1/preferences.
	var savedPrefs control.UserPreferences
	if code := putJSON(t, client, base+"/v1/preferences", "alice-token", control.UserPreferences{
		DefaultItems:    []string{engine.ItemTCPPing, engine.ItemHTTP},
		DefaultBackends: []string{"edge-b"},
	}, &savedPrefs); code != http.StatusOK {
		t.Fatalf("PUT /v1/preferences status = %d", code)
	}

	cat = control.CatalogView{}
	if code := getJSON(t, client, base+"/v1/catalog", "alice-token", &cat); code != http.StatusOK {
		t.Fatalf("GET /v1/catalog after pin status = %d", code)
	}
	if cat.BackendSelectionMode != control.BackendSelectionPinned || !slices.Equal(cat.DefaultBackends, []string{"edge-b"}) {
		t.Fatalf("catalog after personal pin: mode=%q defaults=%v", cat.BackendSelectionMode, cat.DefaultBackends)
	}
	if cat.DefaultItemsSource != control.DefaultItemsSourceCustom || !slices.Equal(cat.DefaultItems, []string{engine.ItemTCPPing, engine.ItemHTTP}) {
		t.Fatalf("catalog default items after personal pin: source=%q items=%v", cat.DefaultItemsSource, cat.DefaultItems)
	}

	// Direct submit omitting backends (server resolves pinned edge-b) and using cat.DefaultItems.
	var created model.TaskStatus
	if code := postJSON(t, client, base+"/v1/tasks", "alice-token", control.SubmitRequest{
		Direct: true,
		Input:  control.InputRequest{Kind: model.InputNativeYAML, Value: workingOnlyYAML(proxy.Port())},
		Items:  cat.DefaultItems,
	}, &created); code != http.StatusCreated {
		t.Fatalf("direct submit using personal defaults status = %d", code)
	}
	var final model.TaskStatus
	waitFor(t, 30*time.Second, "personal pinned task terminal", func() bool {
		return getJSON(t, client, base+"/v1/tasks/"+created.TaskID, "alice-token", &final) == http.StatusOK && final.State.Terminal()
	})
	var res control.TaskResult
	if code := getJSON(t, client, base+"/v1/tasks/"+created.TaskID+"/result", "alice-token", &res); code != http.StatusOK {
		t.Fatalf("result status = %d", code)
	}
	if final.State != model.TaskCompleted {
		t.Fatalf("personal pinned task state = %s failure=%+v measurements=%+v", final.State, final.Failure, res.Measurements)
	}
	nodeID := nodeIDByName(res.ResultSet, "Working")
	if _, ok := res.Find(nodeID, engine.ItemTCPPing, "edge-b"); !ok {
		t.Fatalf("expected latency.tcp on pinned remote backend edge-b, measurements=%+v", res.Measurements)
	}
	if _, ok := res.Find(nodeID, engine.ItemHTTP, "edge-b"); !ok {
		t.Fatalf("expected latency.http on pinned remote backend edge-b, measurements=%+v", res.Measurements)
	}

	// 3. Group space catalog MUST NOT inherit Alice's personal defaults.
	var groupCat control.CatalogView
	if code := getJSON(t, client, base+"/v1/catalog?group_id="+gid, "alice-token", &groupCat); code != http.StatusOK {
		t.Fatalf("GET group catalog status = %d", code)
	}
	if groupCat.BackendSelectionMode != control.BackendSelectionManualRequired || len(groupCat.DefaultBackends) != 0 {
		t.Fatalf("group catalog leaked personal backend pin: mode=%q defaults=%v", groupCat.BackendSelectionMode, groupCat.DefaultBackends)
	}
	if groupCat.DefaultItemsSource == control.DefaultItemsSourceCustom {
		t.Fatalf("group catalog leaked personal default items: source=%q items=%v", groupCat.DefaultItemsSource, groupCat.DefaultItems)
	}

	// Configure group defaults via PUT /v1/groups/{id}/policy.
	var updatedGroup control.Group
	if code := putJSON(t, client, base+"/v1/groups/"+gid+"/policy", "alice-token", control.GroupPolicy{
		Enabled:         true,
		Backends:        []string{"edge-a", "edge-b"},
		Limits:          control.GroupLimits{Tasks: 10, DownloadBytes: -1, UploadBytes: -1},
		DefaultItems:    []string{engine.ItemTCPPing},
		DefaultBackends: []string{"edge-a"},
	}, &updatedGroup); code != http.StatusOK {
		t.Fatalf("PUT /v1/groups/%s/policy status = %d", gid, code)
	}

	groupCat = control.CatalogView{}
	if code := getJSON(t, client, base+"/v1/catalog?group_id="+gid, "alice-token", &groupCat); code != http.StatusOK {
		t.Fatalf("GET updated group catalog status = %d", code)
	}
	if groupCat.BackendSelectionMode != control.BackendSelectionPinned || !slices.Equal(groupCat.DefaultBackends, []string{"edge-a"}) {
		t.Fatalf("updated group catalog backend pin: mode=%q defaults=%v", groupCat.BackendSelectionMode, groupCat.DefaultBackends)
	}
	if groupCat.DefaultItemsSource != control.DefaultItemsSourceCustom || !slices.Equal(groupCat.DefaultItems, []string{engine.ItemTCPPing}) {
		t.Fatalf("updated group catalog default items: source=%q items=%v", groupCat.DefaultItemsSource, groupCat.DefaultItems)
	}

	// Personal defaults remain untouched after group policy update.
	cat = control.CatalogView{}
	if code := getJSON(t, client, base+"/v1/catalog", "alice-token", &cat); code != http.StatusOK {
		t.Fatalf("GET personal catalog status = %d", code)
	}
	if !slices.Equal(cat.DefaultBackends, []string{"edge-b"}) || !slices.Equal(cat.DefaultItems, []string{engine.ItemTCPPing, engine.ItemHTTP}) {
		t.Fatalf("personal defaults altered by group policy: backends=%v items=%v", cat.DefaultBackends, cat.DefaultItems)
	}

	// 4. Topology decoupling over HTTP: regular matrix vs ?view=topology.
	var topoTask model.TaskStatus
	if code := postJSON(t, client, base+"/v1/tasks", "alice-token", control.SubmitRequest{
		Direct:   true,
		Input:    control.InputRequest{Kind: model.InputNativeYAML, Value: workingOnlyYAML(proxy.Port())},
		Backends: []string{"edge-a"},
		Items:    []string{engine.ItemTCPPing, engine.ItemHTTP, engine.ItemExitIP},
	}, &topoTask); code != http.StatusCreated {
		t.Fatalf("submit matrix+exit_ip task status = %d", code)
	}
	waitFor(t, 30*time.Second, "matrix+exit_ip task terminal", func() bool {
		var st model.TaskStatus
		return getJSON(t, client, base+"/v1/tasks/"+topoTask.TaskID, "alice-token", &st) == http.StatusOK && st.State.Terminal()
	})

	fetchPNG := func(query string) ([]byte, int, int, http.Header) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, base+"/v1/tasks/"+topoTask.TaskID+"/report.png"+query, nil)
		req.Header.Set("Authorization", "Bearer alice-token")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET report.png%s: %v", query, err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET report.png%s status=%d body=%s", query, resp.StatusCode, raw)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			t.Fatalf("decode report.png%s: %v", query, err)
		}
		return raw, cfg.Width, cfg.Height, resp.Header.Clone()
	}
	matrixBytes, _, matrixH, matrixHdr := fetchPNG("?scale=1&page_size=0")
	if matrixHdr.Get("X-Report-Page") != "1" || matrixHdr.Get("X-Report-Total-Pages") != "1" {
		t.Fatalf("matrix ?page_size=0 headers: page=%q total=%q", matrixHdr.Get("X-Report-Page"), matrixHdr.Get("X-Report-Total-Pages"))
	}
	if ps, err := strconv.Atoi(matrixHdr.Get("X-Report-Page-Size")); err != nil || ps <= 0 {
		t.Fatalf("matrix ?page_size=0 X-Report-Page-Size = %q, want auto-computed > 0", matrixHdr.Get("X-Report-Page-Size"))
	}
	topoBytes, _, topoH, topoHdr := fetchPNG("?scale=1&view=topology&page_size=0")
	if topoHdr.Get("X-Report-Total-Pages") != "1" || topoHdr.Get("X-Report-Page-Size") != "0" || topoHdr.Get("X-Report-Page") != "1" {
		t.Fatalf("topology ?page_size=0 headers: total=%q size=%q page=%q, want 1/0/1",
			topoHdr.Get("X-Report-Total-Pages"), topoHdr.Get("X-Report-Page-Size"), topoHdr.Get("X-Report-Page"))
	}
	if bytes.Equal(matrixBytes, topoBytes) {
		t.Fatal("expected ?view=topology PNG to differ from regular matrix PNG")
	}
	if matrixH <= 0 || topoH <= 0 {
		t.Fatalf("invalid PNG dimensions: matrixH=%d topoH=%d", matrixH, topoH)
	}

	// 5. Embedded standalone Web UI exposes blob-safe CSP and zero external CDN links.
	webResp, err := client.Get(base + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	defer webResp.Body.Close()
	webHTML, _ := io.ReadAll(webResp.Body)
	if webResp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d", webResp.StatusCode)
	}
	csp := webResp.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "img-src 'self' data: blob:") || !strings.Contains(csp, "script-src 'self'") || strings.Contains(csp, "telegram.org") {
		t.Fatalf("standalone / CSP = %q, want img-src 'self' data: blob: and offline script-src", csp)
	}
	if strings.Contains(string(webHTML), "telegram.org") {
		t.Fatalf("standalone / unexpectedly included telegram.org script")
	}
}

type tgCardEvent struct {
	Method   string
	ChatID   int64
	ThreadID int64
	MsgID    int64
	Text     string
	Buttons  []tgButton
}

type tgButton struct {
	Text string
	Data string
	URL  string
}

type tgMediaItem struct {
	ChatID   int64
	Method   string
	Filename string
	Caption  string
	Data     []byte
}

// TestTelegramMultiBackendGroupConcurrencyAndAlbumDeliveryEndToEnd verifies R1,
// R2, R3, and R5 end-to-end through the real Bot.Run polling loop:
//  1. Group concurrency: while User A is blocked fetching a slow remote
//     subscription URL in group -10088, User B's /invite in the SAME group
//     completes promptly without waiting for User A.
//  2. Multi-backend explicit selection: unpinned group with 2 online backends
//     presents a backend-picker card first and evolves into the compact invite
//     card on click (using the group's custom default_items).
//  3. Auto-paging (PageSize=0, aligned with deploy examples) + multi-page PNG
//     album delivery via sendMediaGroup where every photo obeys the clarity
//     guard (W+H <= 6000, aspect ratio <= 3.0).
func TestTelegramMultiBackendGroupConcurrencyAndAlbumDeliveryEndToEnd(t *testing.T) {
	ctx := context.Background()
	proxy := newTestSocks5(t)
	target := newTestTarget(t)

	// Start a second real backend (remote worker edge-b) so there are 2 online backends.
	remoteWorker, err := Start(ctx, Config{
		Role:    RoleBackend,
		DataDir: t.TempDir(),
		Backend: Worker{
			ID:                 "edge-b",
			Listen:             "127.0.0.1:0",
			Token:              "worker-b-tg-secret",
			MaxConcurrentNodes: 2,
			Targets:            latencyTargets(target),
		},
	})
	if err != nil {
		t.Fatalf("start remote worker: %v", err)
	}
	t.Cleanup(func() { _ = remoteWorker.Close() })

	// Slow subscription server for User A in group -10088.
	slowStarted := make(chan struct{}, 1)
	releaseSlow := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseSlow) }) }
	t.Cleanup(release)

	var slowFetches atomic.Int32
	slowSub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		slowFetches.Add(1)
		select {
		case slowStarted <- struct{}{}:
		default:
		}
		select {
		case <-releaseSlow:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "text/yaml")
		_, _ = w.Write([]byte(workingOnlyYAML(proxy.Port())))
	}))
	t.Cleanup(slowSub.Close)

	// Controllable fake Telegram Bot API server supporting getUpdates queue & sendMediaGroup.
	const token = "888:t6-e2e-token"
	updatesCh := make(chan telegram.Update, 32)
	var (
		tgMu        sync.Mutex
		nextMsgID   int64 = 100
		cards       []tgCardEvent
		mediaItems  []tgMediaItem
		mediaGroups int
	)
	cardSignal := make(chan struct{}, 64)
	signalCard := func() {
		select {
		case cardSignal <- struct{}{}:
		default:
		}
	}

	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method := path.Base(r.URL.Path)
		switch method {
		case "getUpdates":
			select {
			case upd := <-updatesCh:
				batch := []telegram.Update{upd}
				for {
					select {
					case more := <-updatesCh:
						batch = append(batch, more)
					default:
						writeFakeTelegram(w, map[string]any{"ok": true, "result": batch})
						return
					}
				}
			case <-time.After(40 * time.Millisecond):
				writeFakeTelegram(w, map[string]any{"ok": true, "result": []any{}})
			case <-r.Context().Done():
				return
			}
		case "getMe":
			writeFakeTelegram(w, map[string]any{"ok": true, "result": map[string]any{"id": 888, "is_bot": true, "username": "t6bot"}})
		case "getChatMember":
			writeFakeTelegram(w, map[string]any{"ok": true, "result": map[string]any{"status": "member"}})
		case "sendMessage", "editMessageText":
			var req struct {
				ChatID      int64  `json:"chat_id"`
				ThreadID    int64  `json:"message_thread_id"`
				MessageID   int64  `json:"message_id"`
				Text        string `json:"text"`
				ReplyMarkup struct {
					InlineKeyboard [][]struct {
						Text         string `json:"text"`
						CallbackData string `json:"callback_data"`
						URL          string `json:"url"`
					} `json:"inline_keyboard"`
				} `json:"reply_markup"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			tgMu.Lock()
			if req.MessageID == 0 {
				nextMsgID++
				req.MessageID = nextMsgID
			}
			ev := tgCardEvent{
				Method:   method,
				ChatID:   req.ChatID,
				ThreadID: req.ThreadID,
				MsgID:    req.MessageID,
				Text:     req.Text,
			}
			for _, row := range req.ReplyMarkup.InlineKeyboard {
				for _, btn := range row {
					ev.Buttons = append(ev.Buttons, tgButton{Text: btn.Text, Data: btn.CallbackData, URL: btn.URL})
				}
			}
			cards = append(cards, ev)
			tgMu.Unlock()
			signalCard()
			writeFakeTelegram(w, map[string]any{"ok": true, "result": map[string]any{
				"message_id":        req.MessageID,
				"chat":              map[string]any{"id": req.ChatID},
				"message_thread_id": req.ThreadID,
				"text":              req.Text,
			}})
		case "sendMediaGroup":
			if err := r.ParseMultipartForm(64 << 20); err != nil {
				http.Error(w, "bad multipart", http.StatusBadRequest)
				return
			}
			chatID, _ := strconv.ParseInt(r.FormValue("chat_id"), 10, 64)
			var media []struct {
				Type    string `json:"type"`
				Media   string `json:"media"`
				Caption string `json:"caption"`
			}
			if err := json.Unmarshal([]byte(r.FormValue("media")), &media); err != nil || len(media) < 2 {
				http.Error(w, "bad media", http.StatusBadRequest)
				return
			}
			var receipts []map[string]any
			tgMu.Lock()
			mediaGroups++
			for _, item := range media {
				field := strings.TrimPrefix(item.Media, "attach://")
				f, hdr, err := r.FormFile(field)
				if err != nil {
					tgMu.Unlock()
					http.Error(w, "missing attachment", http.StatusBadRequest)
					return
				}
				data, _ := io.ReadAll(f)
				_ = f.Close()
				mediaItems = append(mediaItems, tgMediaItem{
					ChatID:   chatID,
					Method:   "sendMediaGroup:" + item.Type,
					Filename: hdr.Filename,
					Caption:  item.Caption,
					Data:     data,
				})
				nextMsgID++
				receipts = append(receipts, map[string]any{"message_id": nextMsgID, "chat": map[string]any{"id": chatID}})
			}
			tgMu.Unlock()
			writeFakeTelegram(w, map[string]any{"ok": true, "result": receipts})
		case "sendPhoto", "sendDocument":
			if err := r.ParseMultipartForm(64 << 20); err != nil {
				http.Error(w, "bad multipart", http.StatusBadRequest)
				return
			}
			chatID, _ := strconv.ParseInt(r.FormValue("chat_id"), 10, 64)
			for _, field := range []string{"photo", "document"} {
				if f, hdr, err := r.FormFile(field); err == nil {
					data, _ := io.ReadAll(f)
					_ = f.Close()
					tgMu.Lock()
					mediaItems = append(mediaItems, tgMediaItem{
						ChatID:   chatID,
						Method:   method,
						Filename: hdr.Filename,
						Caption:  r.FormValue("caption"),
						Data:     data,
					})
					nextMsgID++
					id := nextMsgID
					tgMu.Unlock()
					writeFakeTelegram(w, map[string]any{"ok": true, "result": map[string]any{"message_id": id, "chat": map[string]any{"id": chatID}}})
					return
				}
			}
			writeFakeTelegram(w, map[string]any{"ok": true, "result": map[string]any{"message_id": 1}})
		default:
			writeFakeTelegram(w, map[string]any{"ok": true, "result": true})
		}
	}))
	t.Cleanup(tgSrv.Close)

	app, err := Start(ctx, Config{
		Role:    RoleStandalone,
		DataDir: t.TempDir(),
		Control: Control{
			Listen:       "127.0.0.1:0",
			Admins:       []string{"3001"},
			AutoDispatch: boolPtr(true),
		},
		Targets: latencyTargets(target),
		Backends: []Backend{
			{ID: "edge-a", Name: "Edge A", Kind: string(model.BackendLocal), State: string(model.BackendOnline), MaxConcurrentNodes: 8},
			{ID: "edge-b", Name: "Edge B", Kind: string(model.BackendRemote), Address: remoteWorker.WorkerURL(), Token: "worker-b-tg-secret", State: string(model.BackendOnline), MaxConcurrentNodes: 2},
		},
		Telegram: Telegram{
			Token:               token,
			Username:            "t6bot",
			BaseURL:             tgSrv.URL,
			FileBaseURL:         tgSrv.URL + "/file",
			PollTimeoutSeconds:  1,
			PollIntervalSeconds: 1,
			PageSize:            0, // Aligned with deploy examples: intelligent auto-paging.
		},
	})
	if err != nil {
		t.Fatalf("start standalone app: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	// Allocate group -10088 with both online backends, unpinned DefaultBackends, and custom DefaultItems.
	const gid = "-10088"
	const groupChatID int64 = -10088
	g, err := app.Controller().AllocateGroup(ctx, "3001", control.GroupAllocation{
		ID:       gid,
		Name:     "Concurrency QA Group",
		Enabled:  true,
		Backends: []string{"edge-a", "edge-b"},
		Limits:   control.GroupLimits{Tasks: 20, DownloadBytes: -1, UploadBytes: -1},
	})
	if err != nil {
		t.Fatalf("allocate group: %v", err)
	}
	g.Policy.DefaultItems = []string{engine.ItemTCPPing}
	g.Policy.DefaultBackends = nil // Explicitly unpinned so >=2 online backends require manual selection.
	if _, err := app.Controller().ConfigureGroup(ctx, "3001", gid, g.Policy); err != nil {
		t.Fatalf("configure group policy: %v", err)
	}

	waitCard := func(timeout time.Duration, desc string, match func(tgCardEvent) bool) tgCardEvent {
		t.Helper()
		deadline := time.After(timeout)
		for {
			tgMu.Lock()
			for _, ev := range cards {
				if match(ev) {
					tgMu.Unlock()
					return ev
				}
			}
			tgMu.Unlock()
			select {
			case <-cardSignal:
			case <-deadline:
				tgMu.Lock()
				snapshot := append([]tgCardEvent(nil), cards...)
				tgMu.Unlock()
				t.Fatalf("timed out waiting for %s; captured cards=%+v", desc, snapshot)
			}
		}
	}

	var updSeq int64
	pushUpdate := func(u telegram.Update) {
		updSeq++
		u.UpdateID = updSeq
		updatesCh <- u
	}

	groupChat := telegram.Chat{ID: groupChatID, Type: "supergroup", Title: "Concurrency QA Group"}

	// --- Part A: Group concurrency + multi-backend explicit selection ---
	// 1. User A (2001) sends /test@t6bot <slowURL> in unpinned multi-backend group -10088.
	//    First step MUST ask User A to pick a backend (zero premature fetch); selecting
	//    Edge A then begins the slow subscription fetch.
	pushUpdate(telegram.Update{
		Message: &telegram.Message{
			MessageID: 10,
			ThreadID:  11,
			From:      &telegram.User{ID: 2001, FirstName: "UserA"},
			Chat:      groupChat,
			Text:      "/test@t6bot " + slowSub.URL + "/slow.yaml",
		},
	})
	userAPicker := waitCard(5*time.Second, "User A multi-backend picker card", func(ev tgCardEvent) bool {
		if ev.ChatID != groupChatID || ev.ThreadID != 11 {
			return false
		}
		var hasA, hasB bool
		for _, btn := range ev.Buttons {
			if strings.Contains(btn.Text, "Edge A") {
				hasA = true
			}
			if strings.Contains(btn.Text, "Edge B") {
				hasB = true
			}
		}
		return hasA && hasB
	})
	var userAEdgeAData string
	for _, btn := range userAPicker.Buttons {
		if strings.Contains(btn.Text, "Edge A") {
			userAEdgeAData = btn.Data
			break
		}
	}
	// Picking Edge A on a max_backends=1 multi-backend picker card starts the test immediately
	// in one step (no redundant group ready confirmation card) and begins the slow fetch.
	pushUpdate(telegram.Update{
		CallbackQuery: &telegram.CallbackQuery{
			ID:   "cb-user-a-pick-edge-a",
			From: &telegram.User{ID: 2001, FirstName: "UserA"},
			Message: &telegram.Message{
				MessageID: userAPicker.MsgID,
				ThreadID:  11,
				Chat:      groupChat,
			},
			Data: userAEdgeAData,
		},
	})
	select {
	case <-slowStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("User A slow subscription fetch did not start immediately after picking Edge A")
	}

	// 2. While User A is STILL blocked in slowSub, User B (2002) invokes /invite in the SAME group.
	pushUpdate(telegram.Update{
		Message: &telegram.Message{
			MessageID: 11,
			ThreadID:  22,
			From:      &telegram.User{ID: 2002, FirstName: "UserB"},
			Chat:      groupChat,
			Text:      "/invite",
		},
	})

	// User B MUST receive the multi-backend picker card promptly while User A is still blocked!
	picker := waitCard(5*time.Second, "User B non-blocked multi-backend picker card", func(ev tgCardEvent) bool {
		if ev.ChatID != groupChatID || ev.ThreadID != 22 {
			return false
		}
		var hasA, hasB bool
		for _, btn := range ev.Buttons {
			if strings.Contains(btn.Text, "Edge A") {
				hasA = true
			}
			if strings.Contains(btn.Text, "Edge B") {
				hasB = true
			}
		}
		return hasA && hasB
	})

	// Release User A's slow fetch now that we proved User B was not blocked.
	release()

	// 3. User B clicks Edge A on the backend picker -> card evolves into compact invite card.
	var pickEdgeAData string
	for _, btn := range picker.Buttons {
		if strings.Contains(btn.Text, "Edge A") {
			pickEdgeAData = btn.Data
			break
		}
	}
	if pickEdgeAData == "" {
		t.Fatalf("missing Edge A callback button on picker card: %+v", picker)
	}
	pushUpdate(telegram.Update{
		CallbackQuery: &telegram.CallbackQuery{
			ID:   "cb-pick-edge-a",
			From: &telegram.User{ID: 2002, FirstName: "UserB"},
			Message: &telegram.Message{
				MessageID: picker.MsgID,
				ThreadID:  22,
				Chat:      groupChat,
			},
			Data: pickEdgeAData,
		},
	})
	inviteCard := waitCard(5*time.Second, "User B invite card after picking Edge A", func(ev tgCardEvent) bool {
		return ev.ChatID == groupChatID && ev.MsgID == picker.MsgID && strings.Contains(ev.Text, "测试邀请") && strings.Contains(ev.Text, "Edge A")
	})
	if len(inviteCard.Buttons) > 8 {
		t.Fatalf("invite card should stay compact (no legacy 9-button panel), got %d buttons: %+v", len(inviteCard.Buttons), inviteCard.Buttons)
	}

	// --- Part B: Auto-paging (PageSize=0) + multi-page PNG album delivery (sendMediaGroup) ---
	// Pin edge-a & latency.tcp for admin 3001 so DM raw YAML launches immediately in one step.
	if _, err := app.Controller().SaveUserPreferences(ctx, "3001", control.UserPreferences{
		DefaultBackends: []string{"edge-a"},
		DefaultItems:    []string{engine.ItemTCPPing},
	}); err != nil {
		t.Fatalf("save admin prefs: %v", err)
	}

	// Submit a 45-node YAML in DM: with pinned backend, direct launch starts immediately,
	// PageSize=0 AutoPageLayout splits into 2 crisp pages, and auto-delivery batches them via sendMediaGroup!
	dmChat := telegram.Chat{ID: 3001, Type: "private"}
	pushUpdate(telegram.Update{
		Message: &telegram.Message{
			MessageID: 50,
			From:      &telegram.User{ID: 3001, FirstName: "Admin"},
			Chat:      dmChat,
			Text:      multiNodeYAML(proxy.Port(), 45),
		},
	})

	// Wait for sendMediaGroup album delivery to chat 3001.
	waitFor(t, 30*time.Second, "multi-page PNG album via sendMediaGroup", func() bool {
		tgMu.Lock()
		defer tgMu.Unlock()
		return mediaGroups >= 1
	})

	tgMu.Lock()
	delivered := append([]tgMediaItem(nil), mediaItems...)
	mgCount := mediaGroups
	tgMu.Unlock()

	if mgCount < 1 {
		t.Fatalf("expected sendMediaGroup to be called, got %d", mgCount)
	}
	var albumPhotos int
	for _, item := range delivered {
		if item.ChatID != 3001 || item.Method != "sendMediaGroup:photo" {
			continue
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(item.Data))
		if err != nil {
			t.Fatalf("album item %s is not valid PNG: %v", item.Filename, err)
		}
		if cfg.Width+cfg.Height > 6000 {
			t.Fatalf("album photo %s exceeds clarity threshold W+H<=6000: %dx%d", item.Filename, cfg.Width, cfg.Height)
		}
		ratio := math.Max(float64(cfg.Width)/float64(cfg.Height), float64(cfg.Height)/float64(cfg.Width))
		if ratio > 3.0 {
			t.Fatalf("album photo %s exceeds aspect ratio <=3.0: %dx%d (ratio=%.2f)", item.Filename, cfg.Width, cfg.Height, ratio)
		}
		albumPhotos++
	}
	if albumPhotos < 2 {
		t.Fatalf("expected >= 2 crisp album PNG photos for 45-node auto-paged report, got %d (total items=%d)", albumPhotos, len(delivered))
	}
}

// TestColorSystemGroupAppearanceSharesAndLegacyCompatEndToEnd verifies the
// report color system end-to-end across standalone HTTP API, SQLite persistence,
// group/personal precedence, monochrome OKLCH overrides, 7/9-tier switching,
// read-only share isolation, and legacy preference backward compatibility.
func TestColorSystemGroupAppearanceSharesAndLegacyCompatEndToEnd(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	proxy := newTestSocks5(t)
	target := newTestTarget(t)

	app, err := Start(ctx, Config{
		Role:    RoleStandalone,
		DataDir: dataDir,
		Control: Control{
			Listen:       "127.0.0.1:0",
			Admins:       []string{"root"},
			AutoDispatch: boolPtr(true),
			APIAuth: APIAuth{
				Mode: "bearer",
				Tokens: map[string]string{
					"root-token":   "root",
					"alice-token":  "6001",
					"member-token": "6002",
				},
			},
		},
		Users: []User{
			{ID: "6001", Name: "AliceAdmin", Grant: true},
			{ID: "6002", Name: "BobMember", Grant: true},
		},
		Targets: latencyTargets(target),
		Backends: []Backend{
			{ID: "edge-local", Name: "Edge Local", Kind: string(model.BackendLocal), State: string(model.BackendOnline), MaxConcurrentNodes: 4},
		},
	})
	if err != nil {
		t.Fatalf("start standalone app: %v", err)
	}
	t.Cleanup(func() { _ = app.Close() })

	const groupA = "-100951"
	const groupB = "-100952"

	// 6001 is group admin of both groups; 6002 is non-admin member only.
	app.Controller().SetGroupMemberVerifier(func(_ context.Context, groupID, tg string) (control.GroupMembership, error) {
		if groupID != groupA && groupID != groupB {
			return control.GroupMembership{}, nil
		}
		if tg == "6001" {
			return control.GroupMembership{Member: true, Admin: true}, nil
		}
		if tg == "6002" {
			return control.GroupMembership{Member: true, Admin: false}, nil
		}
		return control.GroupMembership{}, nil
	})

	for _, g := range []struct {
		id   string
		name string
	}{
		{groupA, "Color Group A"},
		{groupB, "Color Group B"},
	} {
		if _, err := app.Controller().AllocateGroup(ctx, "root", control.GroupAllocation{
			ID:       g.id,
			Name:     g.name,
			Enabled:  true,
			Backends: []string{"edge-local"},
			Limits:   control.GroupLimits{Tasks: 20, DownloadBytes: -1, UploadBytes: -1},
		}); err != nil {
			t.Fatalf("allocate %s: %v", g.id, err)
		}
	}

	base := app.ControlURL()
	client := &http.Client{Timeout: 30 * time.Second}

	// 1. Instance defaults: paper + modern + default + 7 tiers.
	if code := putJSON(t, client, base+"/v1/admin/settings/report", "root-token", model.ReportPreferences{
		Theme:            model.ReportThemePaper,
		Style:            model.ReportStyleModern,
		ColorPreset:      model.ColorPresetDefault,
		ScaleTiers:       model.ScaleTiersStandard,
		Brand:            "InstColorBrand",
		WatermarkEnabled: boolPtr(true),
		WatermarkText:    "InstWM",
		WatermarkOpacity: 12,
	}, nil); code != http.StatusOK {
		t.Fatalf("PUT /v1/admin/settings/report status = %d", code)
	}

	// 2. Non-admin member (6002) cannot configure Group A report_prefs -> 403.
	if code := putJSON(t, client, base+"/v1/groups/"+groupA+"/policy", "member-token", control.GroupPolicy{
		Enabled:          true,
		Backends:         []string{"edge-local"},
		Limits:           control.GroupLimits{Tasks: 20, DownloadBytes: -1, UploadBytes: -1},
		AllowPublicShare: true,
		ReportPrefs: &model.ReportPreferences{
			Theme:        model.ReportThemeDark,
			LatencyColor: model.MonoColorEmerald,
		},
	}, nil); code != http.StatusForbidden {
		t.Fatalf("non-admin PUT group A report_prefs status = %d, want 403", code)
	}

	// 3. Group admin (6001) configures Group A with independent dark + classic + mono emerald/rose + 9 tiers + watermark.
	if code := putJSON(t, client, base+"/v1/groups/"+groupA+"/policy", "alice-token", control.GroupPolicy{
		Enabled:          true,
		Backends:         []string{"edge-local"},
		Limits:           control.GroupLimits{Tasks: 20, DownloadBytes: -1, UploadBytes: -1},
		AllowPublicShare: true,
		ReportPrefs: &model.ReportPreferences{
			Theme:            model.ReportThemeDark,
			Style:            model.ReportStyleClassic,
			SpeedUnit:        model.SpeedUnitMbps,
			ColorPreset:      model.ColorPresetVivid,
			LatencyColor:     model.MonoColorEmerald,
			SpeedColor:       model.MonoColorRose,
			ScaleTiers:       model.ScaleTiersFine,
			MaskIP:           boolPtr(false),
			WatermarkEnabled: boolPtr(true),
			WatermarkText:    "GroupA-WM",
			WatermarkOpacity: 16,
		},
	}, nil); code != http.StatusOK {
		t.Fatalf("PUT group A policy with report_prefs status = %d", code)
	}
	// Group B enables public share but leaves report_prefs nil (inherits instance default).
	if code := putJSON(t, client, base+"/v1/groups/"+groupB+"/policy", "alice-token", control.GroupPolicy{
		Enabled:          true,
		Backends:         []string{"edge-local"},
		Limits:           control.GroupLimits{Tasks: 20, DownloadBytes: -1, UploadBytes: -1},
		AllowPublicShare: true,
	}, nil); code != http.StatusOK {
		t.Fatalf("PUT group B policy status = %d", code)
	}

	// Invalid group appearance payload is rejected with 400 and does not clobber saved config.
	if code := putJSON(t, client, base+"/v1/groups/"+groupA+"/policy", "alice-token", control.GroupPolicy{
		Enabled:          true,
		Backends:         []string{"edge-local"},
		Limits:           control.GroupLimits{Tasks: 20, DownloadBytes: -1, UploadBytes: -1},
		AllowPublicShare: true,
		ReportPrefs: &model.ReportPreferences{
			ScaleTiers:        5,
			LatencyThresholds: []int{300, 100},
		},
	}, nil); code != http.StatusBadRequest {
		t.Fatalf("invalid group A report_prefs status = %d, want 400", code)
	}

	// Alice sets distinct personal preferences (ocean + minimal + mono sky/violet + 9 tiers).
	if code := putJSON(t, client, base+"/v1/preferences", "alice-token", control.UserPreferences{
		ReportPrefs: model.ReportPreferences{
			Theme:        model.ReportThemeOcean,
			Style:        model.ReportStyleMinimal,
			LatencyColor: model.MonoColorSky,
			SpeedColor:   model.MonoColorViolet,
			ScaleTiers:   model.ScaleTiersFine,
			Brand:        "AlicePersonal",
		},
	}, nil); code != http.StatusOK {
		t.Fatalf("PUT /v1/preferences status = %d", code)
	}

	// 4. Verify catalog surfaces group_report_prefs strictly per group space.
	var catA, catB, catP control.CatalogView
	if code := getJSON(t, client, base+"/v1/catalog?group_id="+groupA, "alice-token", &catA); code != http.StatusOK {
		t.Fatalf("GET catalog group A = %d", code)
	}
	if catA.GroupReportPrefs == nil || catA.GroupReportPrefs.Theme != model.ReportThemeDark ||
		catA.GroupReportPrefs.LatencyColor != model.MonoColorEmerald || catA.GroupReportPrefs.SpeedColor != model.MonoColorRose ||
		catA.GroupReportPrefs.ScaleTiers != model.ScaleTiersFine {
		t.Fatalf("catalog group A group_report_prefs = %+v", catA.GroupReportPrefs)
	}
	if code := getJSON(t, client, base+"/v1/catalog?group_id="+groupB, "alice-token", &catB); code != http.StatusOK {
		t.Fatalf("GET catalog group B = %d", code)
	}
	if catB.GroupReportPrefs != nil {
		t.Fatalf("catalog group B group_report_prefs = %+v, want nil", catB.GroupReportPrefs)
	}
	if code := getJSON(t, client, base+"/v1/catalog", "alice-token", &catP); code != http.StatusOK {
		t.Fatalf("GET catalog personal = %d", code)
	}
	if catP.GroupReportPrefs != nil {
		t.Fatalf("catalog personal group_report_prefs = %+v, want nil", catP.GroupReportPrefs)
	}

	// 5. Run real tasks in Group A, Group B, and Personal space and compare rendered PNGs.
	runTask := func(groupID string) model.TaskStatus {
		t.Helper()
		var created model.TaskStatus
		if code := postJSON(t, client, base+"/v1/tasks", "alice-token", control.SubmitRequest{
			Direct:   true,
			GroupID:  groupID,
			Backends: []string{"edge-local"},
			Input:    control.InputRequest{Kind: model.InputNativeYAML, Value: workingOnlyYAML(proxy.Port())},
			Items:    []string{engine.ItemTCPPing, engine.ItemDownload},
		}, &created); code != http.StatusCreated {
			t.Fatalf("submit task (group=%q) status = %d", groupID, code)
		}
		var st model.TaskStatus
		waitFor(t, 30*time.Second, "task completed", func() bool {
			return getJSON(t, client, base+"/v1/tasks/"+created.TaskID, "alice-token", &st) == http.StatusOK && st.State.Terminal()
		})
		if st.State != model.TaskCompleted {
			t.Fatalf("task %s (group=%q) state = %s failure=%+v", created.TaskID, groupID, st.State, st.Failure)
		}
		return st
	}

	taskA := runTask(groupA)
	taskB := runTask(groupB)
	taskP := runTask("")

	fetchPNG := func(route, token string) []byte {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, base+route, nil)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("GET %s: %v", route, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", route, resp.StatusCode, raw)
		}
		if _, err := png.DecodeConfig(bytes.NewReader(raw)); err != nil {
			t.Fatalf("GET %s invalid PNG: %v", route, err)
		}
		return raw
	}

	pngA := fetchPNG("/v1/tasks/"+taskA.TaskID+"/report.png?scale=1", "alice-token")
	pngB := fetchPNG("/v1/tasks/"+taskB.TaskID+"/report.png?scale=1", "alice-token")
	pngP := fetchPNG("/v1/tasks/"+taskP.TaskID+"/report.png?scale=1", "alice-token")
	pngAOverride := fetchPNG("/v1/tasks/"+taskA.TaskID+"/report.png?scale=1&latency_color=amber&speed_color=teal&scale_tiers=7", "alice-token")
	pngAFollow := fetchPNG("/v1/tasks/"+taskA.TaskID+"/report.png?scale=1&latency_color=follow&speed_color=follow&scale_tiers=9", "alice-token")

	if bytes.Equal(pngA, pngB) {
		t.Fatal("Group A PNG (independent dark/mono/9T) should differ from Group B PNG (instance paper/7T)")
	}
	if bytes.Equal(pngA, pngP) {
		t.Fatal("Group A PNG should differ from Alice personal PNG (ocean/minimal)")
	}
	if bytes.Equal(pngB, pngP) {
		t.Fatal("Group B PNG (instance default) should not inherit Alice personal PNG")
	}
	if bytes.Equal(pngA, pngAOverride) {
		t.Fatal("query ?latency_color=amber&speed_color=teal&scale_tiers=7 did not override Group A PNG")
	}
	if bytes.Equal(pngA, pngAFollow) {
		t.Fatal("query ?latency_color=follow&speed_color=follow did not override Group A mono chips")
	}

	// 6. Read-only share isolation:
	//    - Group A share reflects Group A theme/mono/9T while enforcing mask_ip=true
	//    - Visitor query attempts to disable mask_ip or tamper watermark are ignored
	//    - Group A share PNG differs from Group B share PNG
	var shareA, shareB control.TaskShare
	if code := postJSON(t, client, base+"/v1/tasks/"+taskA.TaskID+"/shares", "alice-token", control.CreateShareRequest{TTL: "24h"}, &shareA); code != http.StatusCreated {
		t.Fatalf("create Group A share status = %d", code)
	}
	if code := postJSON(t, client, base+"/v1/tasks/"+taskB.TaskID+"/shares", "alice-token", control.CreateShareRequest{TTL: "24h"}, &shareB); code != http.StatusCreated {
		t.Fatalf("create Group B share status = %d", code)
	}

	var svA, svB control.SharedTaskView
	if code := getJSON(t, client, base+"/v1/shares/"+shareA.Token, "", &svA); code != http.StatusOK {
		t.Fatalf("GET share A view status = %d", code)
	}
	if svA.ReportPrefs.Theme != model.ReportThemeDark ||
		svA.ReportPrefs.LatencyColor != model.MonoColorEmerald ||
		svA.ReportPrefs.SpeedColor != model.MonoColorRose ||
		svA.ReportPrefs.ScaleTiers != model.ScaleTiersFine ||
		svA.ReportPrefs.MaskIP == nil || !*svA.ReportPrefs.MaskIP {
		t.Fatalf("share A ReportPrefs unexpected: %+v", svA.ReportPrefs)
	}
	if code := getJSON(t, client, base+"/v1/shares/"+shareB.Token, "", &svB); code != http.StatusOK {
		t.Fatalf("GET share B view status = %d", code)
	}
	if svB.ReportPrefs.Theme != model.ReportThemePaper || svB.ReportPrefs.ScaleTiers != model.ScaleTiersStandard {
		t.Fatalf("share B ReportPrefs = %+v, want instance paper/7T", svB.ReportPrefs)
	}

	sharePNGA := fetchPNG("/v1/shares/"+shareA.Token+"/report.png", "")
	sharePNGATampered := fetchPNG("/v1/shares/"+shareA.Token+"/report.png?mask_ip=false&watermark_enabled=false&watermark_text=HACKED&watermark_opacity=1", "")
	sharePNGB := fetchPNG("/v1/shares/"+shareB.Token+"/report.png", "")
	if !bytes.Equal(sharePNGA, sharePNGATampered) {
		t.Fatal("anonymous read-only share allowed tampering with mask_ip or watermark")
	}
	if bytes.Equal(sharePNGA, sharePNGB) {
		t.Fatal("Group A share PNG should differ from Group B share PNG")
	}

	// 7. Disabling Group A independent appearance immediately falls back to instance defaults.
	if code := putJSON(t, client, base+"/v1/groups/"+groupA+"/policy", "alice-token", control.GroupPolicy{
		Enabled:          true,
		Backends:         []string{"edge-local"},
		Limits:           control.GroupLimits{Tasks: 20, DownloadBytes: -1, UploadBytes: -1},
		AllowPublicShare: true,
		ReportPrefs:      nil,
	}, nil); code != http.StatusOK {
		t.Fatalf("disable group A report_prefs status = %d", code)
	}
	catA = control.CatalogView{}
	if code := getJSON(t, client, base+"/v1/catalog?group_id="+groupA, "alice-token", &catA); code != http.StatusOK || catA.GroupReportPrefs != nil {
		t.Fatalf("catalog group A after disable: code=%d prefs=%+v, want nil", code, catA.GroupReportPrefs)
	}
	pngAFallback := fetchPNG("/v1/tasks/"+taskA.TaskID+"/report.png?scale=1", "alice-token")
	if bytes.Equal(pngA, pngAFallback) {
		t.Fatal("Group A PNG did not revert to instance defaults after disabling group report_prefs")
	}

	// 8. Legacy + corrupt preference compatibility directly from SQLite storage:
	//    corrupt enum/threshold fields are sanitized cleanly while valid legacy 4-threshold prefs keep working.
	rawDB, err := sql.Open("sqlite", filepath.Join(dataDir, "tideecho.db"))
	if err != nil {
		t.Fatalf("open sqlite for legacy/corrupt prefs test: %v", err)
	}
	defer rawDB.Close()
	legacyCorruptPrefs := `{"report_prefs":{"theme":"paper","color_preset":"legacy_broken","latency_color":"neon","speed_color":"bad","scale_tiers":13,"latency_thresholds":[60,150,300,500],"speed_thresholds":[10,50,150,500],"brand":"LegacySafe"}}`
	if _, err := rawDB.ExecContext(ctx, "UPDATE user_preferences SET prefs_json=? WHERE user_id=?", legacyCorruptPrefs, "6001"); err != nil {
		t.Fatalf("inject legacy/corrupt user_preferences: %v", err)
	}
	var gotPrefs control.UserPreferences
	if code := getJSON(t, client, base+"/v1/preferences", "alice-token", &gotPrefs); code != http.StatusOK {
		t.Fatalf("GET /v1/preferences with legacy/corrupt payload status = %d", code)
	}
	if gotPrefs.ReportPrefs.Brand != "LegacySafe" ||
		gotPrefs.ReportPrefs.LatencyColor != "" || gotPrefs.ReportPrefs.SpeedColor != "" ||
		gotPrefs.ReportPrefs.ScaleTiers != 0 || gotPrefs.ReportPrefs.ColorPreset != "" ||
		!slices.Equal(gotPrefs.ReportPrefs.LatencyThresholds, []int{60, 150, 300, 500}) ||
		!slices.Equal(gotPrefs.ReportPrefs.SpeedThresholds, []float64{10, 50, 150, 500}) {
		t.Fatalf("sanitized legacy/corrupt user preferences unexpected: %+v", gotPrefs.ReportPrefs)
	}
	_ = fetchPNG("/v1/tasks/"+taskP.TaskID+"/report.png?scale=1", "alice-token")
}
