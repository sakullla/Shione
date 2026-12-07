package telegram

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/report"
	"github.com/tideecho/tideecho/internal/worker"
)

const testToken = "test-token"

func BenchmarkMediaGroupUpload(b *testing.B) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, err := io.Copy(io.Discard, r.Body)
		if err != nil || n != r.ContentLength {
			b.Errorf("upload length %d, expected %d: %v", n, r.ContentLength, err)
		}
		io.WriteString(w, `{"ok":true,"result":[{"message_id":1},{"message_id":2},{"message_id":3},{"message_id":4}]}`)
	}))
	defer srv.Close()
	client := NewClient(testToken, srv.Client())
	client.BaseURL = srv.URL
	items := make([]mediaItem, 4)
	for i := range items {
		items[i] = mediaItem{Filename: "page.png", Data: make([]byte, 2<<20), AsPhoto: true}
	}
	b.ReportAllocs()
	b.SetBytes(8 << 20)
	for b.Loop() {
		if _, err := client.sendMediaGroup(b.Context(), 123, items, 0, 0); err != nil {
			b.Fatal(err)
		}
	}
}

const nativeYAML = `proxies:
  - name: "US Node"
    type: socks5
    server: 127.0.0.1
    port: 1080
  - name: "US Node"
    type: socks5
    server: 127.0.0.1
    port: 1081
  - name: "JP Node"
    type: socks5
    server: 127.0.0.1
    port: 1082
  - name: "Excluded Node"
    type: socks5
    server: 127.0.0.1
    port: 1083
`

// ---------------------------------------------------------------------------
// fake Bot API

type sentMessage struct {
	ChatID    int64  `json:"chat_id"`
	ThreadID  int64  `json:"message_thread_id"`
	ID        int64  `json:"message_id"`
	Text      string `json:"text"`
	ParseMode string `json:"parse_mode"`
	Reply     struct {
		MessageID int64 `json:"message_id"`
	} `json:"reply_parameters"`
	Markup struct {
		Rows keyboard `json:"inline_keyboard"`
	} `json:"reply_markup"`
}

type sentPhoto struct {
	ThreadID  int64
	Method    string
	ChatID    int64
	Filename  string
	Caption   string
	ParseMode string
	Data      []byte
	Thumbnail []byte
}

type fakeTelegram struct {
	deleted         [][2]int64
	edits           int
	t               *testing.T
	server          *httptest.Server
	token           string
	mu              sync.Mutex
	messages        []sentMessage
	photos          []sentPhoto
	toasts          []string
	mediaGroups     int
	mediaGroupFault bool
	mediaGroupCode  int
	partialReceipts bool
	files           map[string][]byte
	updates         []Update
	authFail        bool
	nextID          int64
	nonMember       map[int64]bool
	memberChecks    int
	blockedDM       map[int64]bool
	deleteError     int
	failEdit        bool
	pollFault       bool
	photoFault      int
	photoTries      int
	photoCode       int
	afterPhoto      func(int)
}

func newFakeTelegram(t *testing.T) *fakeTelegram {
	t.Helper()
	f := &fakeTelegram{t: t, token: testToken, files: map[string][]byte{}}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeTelegram) unauthorized(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"ok":false,"error_code":401,"description":"Unauthorized"}`))
}

func (f *fakeTelegram) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	authFail := f.authFail
	f.mu.Unlock()
	if strings.HasPrefix(r.URL.Path, "/file/") {
		rest := strings.TrimPrefix(r.URL.Path, "/file/bot")
		parts := strings.SplitN(rest, "/", 2)
		if authFail || len(parts) != 2 || parts[0] != f.token {
			f.unauthorized(w)
			return
		}
		f.mu.Lock()
		data, ok := f.files[parts[1]]
		f.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/bot")
	parts := strings.SplitN(rest, "/", 2)
	if authFail || len(parts) != 2 || parts[0] != f.token {
		f.unauthorized(w)
		return
	}
	switch parts[1] {
	case "getUpdates":
		f.mu.Lock()
		if f.pollFault {
			f.pollFault = false
			f.mu.Unlock()
			writeAPIError(w, 503, "temporary outage")
			return
		}
		updates := append([]Update(nil), f.updates...)
		f.updates = nil
		f.mu.Unlock()
		writeAPI(w, http.StatusOK, updates)
	case "getMe":
		writeAPI(w, 200, User{ID: 999, IsBot: true, Username: "testbot"})
	case "getChatMember":
		var payload struct {
			ID int64 `json:"user_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		f.mu.Lock()
		left := f.nonMember[payload.ID]
		f.memberChecks++
		f.mu.Unlock()
		status := "member"
		if left {
			status = "left"
		}
		writeAPI(w, 200, map[string]any{"status": status})
	case "deleteMessage":
		var req struct {
			Chat    int64 `json:"chat_id"`
			Message int64 `json:"message_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		f.mu.Lock()
		delErr := f.deleteError
		if delErr == 0 {
			f.deleted = append(f.deleted, [2]int64{req.Chat, req.Message})
		}
		f.mu.Unlock()
		if delErr != 0 {
			writeAPIError(w, delErr, "Bad Request: message can't be deleted")
			return
		}
		writeAPI(w, 200, true)
	case "editMessageText":
		var payload sentMessage
		_ = json.NewDecoder(r.Body).Decode(&payload)
		f.mu.Lock()
		if f.failEdit {
			f.mu.Unlock()
			writeAPIError(w, 400, "topic closed")
			return
		}
		for i := range f.messages {
			if f.messages[i].ID == payload.ID && payload.ChatID == f.messages[i].ChatID {
				// An edited card is the latest state of the chat: move it to the
				// end so lastMessage and cardAt observe the in-place update.
				payload.ThreadID = f.messages[i].ThreadID
				f.messages = append(f.messages[:i], f.messages[i+1:]...)
				f.messages = append(f.messages, payload)
				f.edits++
				f.mu.Unlock()
				writeAPI(w, 200, map[string]any{"message_id": payload.ID})
				return
			}
		}
		f.mu.Unlock()
		writeAPIError(w, 400, "Bad Request: message to edit not found")
	case "sendMessage":
		var payload sentMessage
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			writeAPIError(w, 400, "bad json")
			return
		}
		f.mu.Lock()
		if f.blockedDM[payload.ChatID] {
			f.mu.Unlock()
			writeAPIError(w, 403, "Forbidden: bot can't initiate conversation with a user")
			return
		}
		f.nextID++
		payload.ID = f.nextID
		f.messages = append(f.messages, payload)
		id := f.nextID
		f.mu.Unlock()
		writeAPI(w, http.StatusOK, map[string]any{
			"message_id": id, "chat": map[string]any{"id": payload.ChatID}, "text": payload.Text,
		})
	case "sendPhoto", "sendDocument":
		f.mu.Lock()
		f.photoTries++
		fault := f.photoFault > 0 && f.photoTries == f.photoFault
		code := f.photoCode
		f.mu.Unlock()
		if fault {
			if code == 429 {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"ok":false,"error_code":429,"description":"rate limited","parameters":{"retry_after":1}}`))
			} else {
				writeAPIError(w, code, "simulated failure")
			}
			return
		}
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			writeAPIError(w, 400, "bad multipart")
			return
		}
		chatID, _ := strconv.ParseInt(r.FormValue("chat_id"), 10, 64)
		field := "photo"
		if parts[1] == "sendDocument" {
			field = "document"
		}
		file, header, err := r.FormFile(field)
		if err != nil {
			writeAPIError(w, 400, "missing photo")
			return
		}
		data, _ := io.ReadAll(file)
		_ = file.Close()
		var thumb []byte
		if tf, _, tErr := r.FormFile("thumbnail"); tErr == nil {
			thumb, _ = io.ReadAll(tf)
			_ = tf.Close()
		}
		f.mu.Lock()
		thread, _ := strconv.ParseInt(r.FormValue("message_thread_id"), 10, 64)
		f.photos = append(f.photos, sentPhoto{
			ChatID:    chatID,
			ThreadID:  thread,
			Method:    parts[1],
			Filename:  header.Filename,
			Caption:   r.FormValue("caption"),
			ParseMode: r.FormValue("parse_mode"),
			Data:      data,
			Thumbnail: thumb,
		})
		hook, count := f.afterPhoto, len(f.photos)
		f.nextID++
		id := f.nextID
		f.mu.Unlock()
		if hook != nil {
			hook(count)
		}
		writeAPI(w, http.StatusOK, map[string]any{
			"message_id": id, "chat": map[string]any{"id": chatID},
			"caption": r.FormValue("caption"), "photo": []map[string]any{{"file_id": "p"}},
		})
	case "sendMediaGroup":
		f.mu.Lock()
		mgFault := f.mediaGroupFault
		mgCode := f.mediaGroupCode
		f.mu.Unlock()
		if mgFault {
			if mgCode == 0 {
				mgCode = 400
			}
			writeAPIError(w, mgCode, "media group rejected")
			return
		}
		if err := r.ParseMultipartForm(64 << 20); err != nil {
			writeAPIError(w, 400, "bad multipart")
			return
		}
		chatID, _ := strconv.ParseInt(r.FormValue("chat_id"), 10, 64)
		thread, _ := strconv.ParseInt(r.FormValue("message_thread_id"), 10, 64)
		var items []struct {
			Type      string `json:"type"`
			Media     string `json:"media"`
			Caption   string `json:"caption"`
			ParseMode string `json:"parse_mode"`
			Thumbnail string `json:"thumbnail"`
		}
		if err := json.Unmarshal([]byte(r.FormValue("media")), &items); err != nil || len(items) < 2 {
			writeAPIError(w, 400, "bad media")
			return
		}
		var receipts []map[string]any
		f.mu.Lock()
		f.mediaGroups++
		for _, item := range items {
			field := strings.TrimPrefix(item.Media, "attach://")
			file, header, err := r.FormFile(field)
			if err != nil {
				f.mu.Unlock()
				writeAPIError(w, 400, "missing attachment "+field)
				return
			}
			data, _ := io.ReadAll(file)
			_ = file.Close()
			var thumb []byte
			if item.Thumbnail != "" {
				tField := strings.TrimPrefix(item.Thumbnail, "attach://")
				if tf, _, tErr := r.FormFile(tField); tErr == nil {
					thumb, _ = io.ReadAll(tf)
					_ = tf.Close()
				}
			}
			f.photos = append(f.photos, sentPhoto{
				ChatID:    chatID,
				ThreadID:  thread,
				Method:    "sendMediaGroup:" + item.Type,
				Filename:  header.Filename,
				Caption:   item.Caption,
				ParseMode: item.ParseMode,
				Data:      data,
				Thumbnail: thumb,
			})
			f.nextID++
			receipts = append(receipts, map[string]any{"message_id": f.nextID, "chat": map[string]any{"id": chatID}})
		}
		if f.partialReceipts {
			receipts = receipts[:1]
		}
		f.mu.Unlock()
		writeAPI(w, http.StatusOK, receipts)
	case "getFile":
		var payload struct {
			FileID string `json:"file_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		writeAPI(w, http.StatusOK, map[string]any{"file_id": payload.FileID, "file_path": "files/" + payload.FileID})
	case "answerCallbackQuery":
		var payload struct {
			Text string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if payload.Text != "" {
			f.mu.Lock()
			f.toasts = append(f.toasts, payload.Text)
			f.mu.Unlock()
		}
		writeAPI(w, http.StatusOK, true)
	default:
		writeAPIError(w, 404, "unknown method "+parts[1])
	}
}

func writeAPI(w http.ResponseWriter, status int, result any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
}

func writeAPIError(w http.ResponseWriter, code int, description string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": code, "description": description})
}

func (f *fakeTelegram) lastMessage() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.messages) == 0 {
		return ""
	}
	return f.messages[len(f.messages)-1].Text
}

func (f *fakeTelegram) allMessages() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var b strings.Builder
	for _, message := range f.messages {
		b.WriteString(message.Text)
		b.WriteString("\n---\n")
	}
	return b.String()
}

func (f *fakeTelegram) photoCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.photos)
}

func (f *fakeTelegram) photo(index int) sentPhoto {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.photos[index]
}

func (f *fakeTelegram) addFile(fileID string, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files["files/"+fileID] = data
}

func (f *fakeTelegram) queueUpdate(update Update) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.updates = append(f.updates, update)
}

// ---------------------------------------------------------------------------
// deterministic executor

type fakeExecutor struct {
	mu       sync.Mutex
	requests []worker.ExecRequest
}

func (f *fakeExecutor) Run(ctx context.Context, req worker.ExecRequest) (worker.ExecResult, error) {
	f.mu.Lock()
	f.requests = append(f.requests, req)
	f.mu.Unlock()
	result := worker.ExecResult{TaskID: req.TaskID, BackendID: req.BackendID, Attempt: req.Attempt}
	now := time.Now()
	for nodeIndex, node := range req.Nodes {
		for _, itemID := range req.Selection.Selected {
			item, _ := req.Selection.Item(itemID)
			measurement := model.Measurement{
				TaskID: req.TaskID, NodeID: node.InstanceID, BackendID: req.BackendID,
				ItemID: itemID, Kind: item.Kind, Unit: item.Unit, Direction: item.Direction,
				Status: model.StatusSuccess, HasValue: true, TestedAt: now, Attempt: req.Attempt,
			}
			switch itemID {
			case engine.ItemTCPPing:
				if nodeIndex == 0 {
					measurement.Value = 0 // valid zero must survive
				} else {
					measurement.Value = float64(10 + nodeIndex)
				}
			case engine.ItemDownload:
				if nodeIndex == 2 {
					measurement.Status = model.StatusFailed
					measurement.HasValue = false
					measurement.Message = "dial tcp 127.0.0.1:9: connection refused"
				} else {
					measurement.Value = 100.25
				}
			default:
				measurement.Value = 1
			}
			result.Measurements = append(result.Measurements, measurement)
		}
	}
	return result, nil
}

func (f *fakeExecutor) Status(ctx context.Context, taskID, backendID string, attempt int) (worker.ExecStatus, error) {
	return worker.ExecStatus{State: worker.ExecUnknown}, nil
}

// ---------------------------------------------------------------------------
// environment

type botEnv struct {
	t        *testing.T
	ctrl     *control.Controller
	api      *fakeTelegram
	bot      *Bot
	executor *fakeExecutor
}

func newBotEnv(t *testing.T, autoReport bool, configure ...func(*Config)) *botEnv {
	return newBotEnvWithExecutor(t, autoReport, nil, configure...)
}

func newBotEnvWithExecutor(t *testing.T, autoReport bool, backendExecutor worker.Executor, configure ...func(*Config)) *botEnv {
	t.Helper()
	// A local executor keeps its attempt journal (SQLite) open until Close.
	// Registered before the bot and controller cleanups, it runs after them
	// and before the executor's TempDir is removed (Windows cannot delete an
	// open database file).
	if closer, ok := backendExecutor.(io.Closer); ok {
		t.Cleanup(func() { _ = closer.Close() })
	}
	api := newFakeTelegram(t)
	executor := &fakeExecutor{}
	ctrl, err := control.New(control.Config{
		Path:         filepath.Join(t.TempDir(), "telegram.db"),
		Admins:       []string{"100"},
		AutoDispatch: false,
		// Never download real geo databases from a test.
		DisableGeoAutoUpdate: true,
		ExecutorFor: func(backend control.Backend) (worker.Executor, error) {
			if backendExecutor != nil {
				return backendExecutor, nil
			}
			return executor, nil
		},
	})
	if err != nil {
		t.Fatalf("open control: %v", err)
	}
	ctx := context.Background()
	if _, err := ctrl.RegisterBackend(ctx, "100", control.BackendInput{
		ID: "b1", Name: "本地", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: "latency", URL: "http://127.0.0.1:9"},
			{Purpose: "download", URL: "http://127.0.0.1:9/file", SizeBytes: 1024},
		},
	}); err != nil {
		t.Fatalf("register backend: %v", err)
	}
	if _, err := ctrl.CreateUser(ctx, "100", control.UserInput{ID: "200", Name: "Alice"}); err != nil {
		t.Fatalf("create user: %v", err)
	}
	if _, err := ctrl.Grant(ctx, "100", "200"); err != nil {
		t.Fatalf("grant user: %v", err)
	}
	client := NewClient(testToken, api.server.Client())
	client.BaseURL = api.server.URL
	cfg := Config{
		Controller: ctrl, Client: client, DisableAutoReport: !autoReport,
		PollInterval: 10 * time.Millisecond,
	}
	if !autoReport {
		cfg.PollInterval = time.Hour
	}
	for _, set := range configure {
		set(&cfg)
	}
	bot, err := New(cfg)
	if err != nil {
		t.Fatalf("new bot: %v", err)
	}
	env := &botEnv{t: t, ctrl: ctrl, api: api, bot: bot, executor: executor}
	t.Cleanup(func() {
		bot.Close()
		_ = ctrl.Close()
	})
	return env
}

func (e *botEnv) send(userID int64, text string) string {
	e.t.Helper()
	err := e.bot.HandleUpdate(context.Background(), Update{
		UpdateID: 1,
		Message: &Message{
			MessageID: 1, From: &User{ID: userID, FirstName: "U"},
			Chat: Chat{ID: userID, Type: "private"}, Text: text,
		},
	})
	if err != nil {
		e.t.Fatalf("handle %q: %v", text, err)
	}
	return e.api.lastMessage()
}

func (e *botEnv) sendDocumentWithCaption(userID int64, name string, data []byte, caption string) string {
	e.t.Helper()
	fileID := name + "-file"
	e.api.addFile(fileID, data)
	err := e.bot.HandleUpdate(context.Background(), Update{
		UpdateID: 1,
		Message: &Message{
			MessageID: 1, From: &User{ID: userID, FirstName: "U"},
			Chat:     Chat{ID: userID, Type: "private"},
			Caption:  caption,
			Document: &Document{FileID: fileID, FileName: name, FileSize: int64(len(data))},
		},
	})
	if err != nil {
		e.t.Fatalf("handle document %q: %v", name, err)
	}
	return e.api.lastMessage()
}

func (e *botEnv) sendDocument(userID int64, name string, data []byte) string {
	return e.sendDocumentWithCaption(userID, name, data, "")
}

func (e *botEnv) tasks(userID string) []model.TaskStatus {
	e.t.Helper()
	list, err := e.ctrl.Tasks(context.Background(), userID)
	if err != nil {
		e.t.Fatalf("list tasks: %v", err)
	}
	return list
}

func (e *botEnv) dispatch(taskID string) {
	e.t.Helper()
	if err := e.ctrl.DispatchTask(context.Background(), taskID); err != nil {
		e.t.Fatalf("dispatch %s: %v", taskID, err)
	}
}

// ---------------------------------------------------------------------------
// tests

func TestClientRejectsBadCredentialsAndSupportsPhoto(t *testing.T) {
	api := newFakeTelegram(t)
	ctx := context.Background()

	good := NewClient(testToken, api.server.Client())
	good.BaseURL = api.server.URL
	if _, err := good.SendMessage(ctx, 7, "hello"); err != nil {
		t.Fatalf("send message: %v", err)
	}
	if err := good.SendPhoto(ctx, 7, "report.png", []byte{0x89, 'P', 'N', 'G'}, "第 1/1 页"); err != nil {
		t.Fatalf("send photo: %v", err)
	}
	if api.photoCount() != 1 || api.photo(0).Caption != "第 1/1 页" {
		t.Fatalf("photo was not recorded: %+v", api.photo(0))
	}
	if !strings.HasPrefix(api.photo(0).Filename, "report") {
		t.Fatalf("photo filename = %q", api.photo(0).Filename)
	}

	api.mu.Lock()
	api.authFail = true
	api.mu.Unlock()
	bad := NewClient("bad-token", api.server.Client())
	bad.BaseURL = api.server.URL
	if _, err := bad.SendMessage(ctx, 7, "hello"); err == nil {
		t.Fatal("bad credentials were accepted")
	} else {
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Code != http.StatusUnauthorized {
			t.Fatalf("bad credential error = %v", err)
		}
	}
}

func TestDetectInputClassifiesForms(t *testing.T) {
	cases := []struct {
		text string
		kind model.InputKind
	}{
		{"https://example.com/sub?token=x", model.InputSubscriptionURL},
		{nativeYAML, model.InputAuto},
		{"ss://YWVzLTEyOC1nY206c2VjcmV0@127.0.0.1:8388#SS", model.InputAuto},
	}
	for _, tc := range cases {
		req, ok := DetectInput(tc.text)
		if !ok || req.Kind != tc.kind {
			t.Fatalf("DetectInput(%.20q) = %+v ok=%v, want kind %s", tc.text, req, ok, tc.kind)
		}
	}
	if _, ok := DetectInput("   "); ok {
		t.Fatal("empty input was accepted")
	}
}

func TestUnknownAndUnauthorizedUsersAreRejected(t *testing.T) {
	env := newBotEnv(t, false)
	ctx := context.Background()

	reply := env.send(300, nativeYAML)
	if !strings.Contains(reply, "未授权") || !strings.Contains(reply, "未注册") {
		t.Fatalf("unknown user reply = %q", reply)
	}
	if len(env.tasks("100")) != 0 {
		t.Fatal("unknown user created a task")
	}

	if _, err := env.ctrl.CreateUser(ctx, "100", control.UserInput{ID: "201", Name: "Bob"}); err != nil {
		t.Fatal(err)
	}
	reply = env.send(201, nativeYAML)
	if !strings.Contains(reply, "未授权") || !strings.Contains(reply, "没有测试权限") {
		t.Fatalf("unauthorized user reply = %q", reply)
	}

	reply = env.send(200, "/grant 300")
	if !strings.Contains(reply, "需要管理员权限") {
		t.Fatalf("non-admin admin command reply = %q", reply)
	}
}

func TestAuthorizedUserSubmitsSelectsRunsAndReceivesReport(t *testing.T) {
	env := newBotEnv(t, false)

	reply := env.send(200, "/preview "+nativeYAML)
	if !strings.Contains(reply, "节点　4 个") {
		t.Fatalf("input preview = %q", reply)
	}
	if !strings.Contains(reply, "来源　节点配置") {
		t.Fatalf("preview did not report the detected input kind: %q", reply)
	}

	reply = env.send(200, "/filter exclude Excluded")
	if !strings.Contains(reply, "排除 Excluded") {
		t.Fatalf("filter reply = %q", reply)
	}
	reply = env.send(200, "/items latency.tcp,bandwidth.download")
	if !strings.Contains(reply, "已选 2 项") {
		t.Fatalf("items reply = %q", reply)
	}
	reply = env.send(200, "/backends b1")
	if !strings.Contains(reply, "已选后端：本地") {
		t.Fatalf("backends reply = %q", reply)
	}
	reply = env.send(200, "/preview")
	if !strings.Contains(reply, "节点　3 个") {
		t.Fatalf("filtered preview = %q", reply)
	}

	reply = env.send(200, "/run")
	if !strings.Contains(reply, "⏳ 排队中") {
		t.Fatalf("run reply = %q", reply)
	}
	tasks := env.tasks("200")
	if len(tasks) != 1 {
		t.Fatalf("tasks = %d", len(tasks))
	}
	taskID := tasks[0].TaskID
	env.dispatch(taskID)

	reply = env.send(200, "/status")
	if !strings.Contains(reply, "部分完成") || !strings.Contains(reply, "检测项　6/6") {
		t.Fatalf("status reply = %q", reply)
	}

	reply = env.send(200, "/report")
	_ = reply // successful report delivery sends photos, not an extra text message
	if env.api.photoCount() != 1 {
		t.Fatalf("photos = %d, want 1", env.api.photoCount())
	}
	photo := env.api.photo(0)
	if strings.Contains(photo.Caption, taskID) || strings.Contains(photo.Filename, taskID) || !strings.Contains(photo.Caption, "3 个节点") {
		t.Fatalf("photo caption = %q", photo.Caption)
	}
	img, err := png.Decode(bytes.NewReader(photo.Data))
	if err != nil {
		t.Fatalf("report photo is not a PNG: %v", err)
	}
	if img.Bounds().Dx() < 690 {
		t.Fatalf("report width = %d", img.Bounds().Dx())
	}

	result, err := env.ctrl.Result(context.Background(), "200", taskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Measurements) != 6 {
		t.Fatalf("measurements = %d", len(result.Measurements))
	}
	zero, ok := result.Find("yaml-0001", engine.ItemTCPPing, "b1")
	if !ok || !zero.HasValue || zero.Value != 0 || zero.Status != model.StatusSuccess {
		t.Fatalf("valid zero was not preserved in the shared record: %+v", zero)
	}
	failed, ok := result.Find("yaml-0003", engine.ItemDownload, "b1")
	if !ok || failed.Status != model.StatusFailed || !strings.Contains(failed.Message, "connection refused") {
		t.Fatalf("failure was not preserved: %+v", failed)
	}

	lines := report.AllLines(result.ResultSet, report.Options{PageSize: 20})
	text := joinLines(lines)
	for _, want := range []string{
		"TCP 延迟：成功 0.00 ms",
		// The report shows the localized reason; the raw message stays in
		// the record (checked above) as the technical detail.
		"下载速度：失败（连接被拒绝）",
		"未选择：内核版本",
		"不可用：",
		"Netflix",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("report does not match the API record, missing %q:\n%s", want, text)
		}
	}
}

func TestSubscriptionShareLinkAndBase64Inputs(t *testing.T) {
	env := newBotEnv(t, false)

	subscription := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/yaml")
		_, _ = io.WriteString(w, nativeYAML)
	}))
	t.Cleanup(subscription.Close)

	reply := env.send(200, "/preview "+subscription.URL+"/sub?token=secret")
	if !strings.Contains(reply, "节点　4 个") || !strings.Contains(reply, "来源　订阅链接") {
		t.Fatalf("subscription reply = %q", reply)
	}
	if strings.Contains(reply, "secret") {
		t.Fatalf("subscription preview leaked the URL secret: %q", reply)
	}

	ssUser := base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:secret"))
	reply = env.send(200, "/preview ss://"+ssUser+"@127.0.0.1:8388#SS-1")
	if !strings.Contains(reply, "节点　1 个") || !strings.Contains(reply, "来源　分享链接") {
		t.Fatalf("share link reply = %q", reply)
	}

	encoded := base64.StdEncoding.EncodeToString([]byte(nativeYAML))
	reply = env.send(200, "/preview "+encoded)
	if !strings.Contains(reply, "节点　4 个") || !strings.Contains(reply, "来源　Base64 配置") {
		t.Fatalf("base64 text reply = %q", reply)
	}

	reply = env.sendDocumentWithCaption(200, "nodes.b64", []byte(encoded), "/preview")
	if !strings.Contains(reply, "节点　4 个") || !strings.Contains(reply, "来源　Base64 配置") {
		t.Fatalf("base64 document reply = %q", reply)
	}

	reply = env.sendDocumentWithCaption(200, "nodes.yaml", []byte(nativeYAML), "/preview")
	if !strings.Contains(reply, "节点　4 个") || !strings.Contains(reply, "来源　节点配置") {
		t.Fatalf("YAML document reply = %q", reply)
	}
}

func TestAdminGrantRevokeBackendAndScripts(t *testing.T) {
	env := newBotEnv(t, false)

	if reply := env.send(100, "/grant 300"); !strings.Contains(reply, "已授权用户 300") {
		t.Fatalf("grant reply = %q", reply)
	}
	if reply := env.send(300, nativeYAML); !strings.Contains(reply, "准备就绪") {
		t.Fatalf("granted user was rejected: %q", reply)
	}
	if reply := env.send(100, "/revoke 300"); !strings.Contains(reply, "已撤销用户 300") {
		t.Fatalf("revoke reply = %q", reply)
	}
	if reply := env.send(300, nativeYAML); !strings.Contains(reply, "没有测试权限") {
		t.Fatalf("revoked user was not rejected: %q", reply)
	}

	if reply := env.send(100, "/backend_add b2 备用 local latency=http://127.0.0.1:9"); !strings.Contains(reply, "后端 <code>b2</code> 已注册") || !strings.Contains(reply, "目标 1") {
		t.Fatalf("backend add reply = %q", reply)
	}
	if reply := env.send(100, "/backend_add b5 错误 local bogus=http://x"); !strings.Contains(reply, "未知目标类型") {
		t.Fatalf("unknown target reply = %q", reply)
	}
	if reply := env.send(100, "/backend_state b2 offline"); !strings.Contains(reply, "offline") {
		t.Fatalf("backend state reply = %q", reply)
	}
	backends, err := env.ctrl.Backends(context.Background(), "100")
	if err != nil {
		t.Fatal(err)
	}
	foundOffline := false
	for _, backend := range backends {
		if backend.ID == "b2" && backend.State == model.BackendOffline {
			foundOffline = true
		}
	}
	if !foundOffline {
		t.Fatalf("backend state was not updated: %+v", backends)
	}

	if reply := env.send(100, "/scripts"); !strings.Contains(reply, engine.ExampleExportScriptID) {
		t.Fatalf("scripts reply = %q", reply)
	}
	if reply := env.send(100, "/script_enable "+engine.ExampleExportScriptID); !strings.Contains(reply, "已启用") {
		t.Fatalf("script enable reply = %q", reply)
	}
	env.send(200, nativeYAML)
	if reply := env.send(200, "/items"); !strings.Contains(reply, "🟤 脚本") {
		t.Fatalf("enabled script was not offered to users: %q", reply)
	}
	if reply := env.send(100, "/script_disable "+engine.ExampleExportScriptID); !strings.Contains(reply, "已停用") {
		t.Fatalf("script disable reply = %q", reply)
	}
	env.send(200, nativeYAML)
	if reply := env.send(200, "/items"); strings.Contains(reply, "🟤 脚本") {
		t.Fatalf("disabled script was still offered to users: %q", reply)
	}
	if reply := env.send(200, "/backend_add b3 越权 local"); !strings.Contains(reply, "需要管理员权限") {
		t.Fatalf("non-admin backend reply = %q", reply)
	}
}

func TestRuleSaveSubmitAndRetestKeepConditions(t *testing.T) {
	env := newBotEnv(t, false)

	env.send(200, "/preview "+nativeYAML)
	env.send(200, "/filter exclude Excluded")
	env.send(200, "/items latency.tcp,bandwidth.download")
	env.send(200, "/backends b1")
	reply := env.send(200, "/rule_save 规则A")
	if !strings.Contains(reply, "已保存规则") {
		t.Fatalf("rule save reply = %q", reply)
	}
	rules, err := env.ctrl.Rules(context.Background(), "200")
	if err != nil || len(rules) != 1 {
		t.Fatalf("rules = %+v err=%v", rules, err)
	}
	ruleID := rules[0].ID

	if reply := env.send(200, "/run"); !strings.Contains(reply, "⏳ 排队中") {
		t.Fatalf("run reply = %q", reply)
	}
	first := env.tasks("200")[0]
	if reply := env.send(200, "/retest "+first.TaskID); !strings.Contains(reply, "测试预览") {
		t.Fatalf("retest reply = %q", reply)
	}
	env.send(200, "/run")
	env.send(200, "/preview "+nativeYAML)
	if reply := env.send(200, "/rule_run "+ruleID); !strings.Contains(reply, "测试预览") {
		t.Fatalf("rule run reply = %q", reply)
	}
	env.send(200, "/run")
	tasks := env.tasks("200")
	if len(tasks) != 3 {
		t.Fatalf("tasks = %d, want 3", len(tasks))
	}
	for _, task := range tasks {
		result, err := env.ctrl.Result(context.Background(), "200", task.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.NodeOrder) != 3 {
			t.Fatalf("task %s nodes = %d, filter was not reused", task.TaskID, len(result.NodeOrder))
		}
		if strings.Join(result.SelectedItems, ",") != "latency.tcp,bandwidth.download" {
			t.Fatalf("task %s items = %v", task.TaskID, result.SelectedItems)
		}
		if strings.Join(result.Backends, ",") != "b1" {
			t.Fatalf("task %s backends = %v", task.TaskID, result.Backends)
		}
	}
}

func TestAutomaticReportAfterTerminalState(t *testing.T) {
	env := newBotEnv(t, true)
	env.send(200, nativeYAML)
	env.send(200, "/items latency.tcp")
	env.send(200, "/backends b1")
	if reply := env.send(200, "/run"); !strings.Contains(reply, "⏳ 排队中") {
		t.Fatalf("run reply = %q", reply)
	}
	env.dispatch(env.tasks("200")[0].TaskID)

	deadline := time.Now().Add(3 * time.Second)
	for env.api.photoCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if env.api.photoCount() == 0 {
		t.Fatal("automatic report was not delivered after the task became terminal")
	}
}

func TestRunLongPollsAndAdvancesOffset(t *testing.T) {
	env := newBotEnv(t, false)
	env.api.queueUpdate(Update{UpdateID: 42, Message: &Message{
		MessageID: 1, From: &User{ID: 200}, Chat: Chat{ID: 200, Type: "private"}, Text: "/whoami",
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer cancel()
	if err := env.bot.Run(ctx); err != nil {
		t.Fatalf("run: %v", err)
	}
	if env.bot.Offset() != 43 {
		t.Fatalf("offset = %d, want 43", env.bot.Offset())
	}
	if !strings.Contains(env.api.allMessages(), "用户 ID：<code>200</code>") {
		t.Fatalf("queued update was not processed: %q", env.api.allMessages())
	}
}

func TestSendPageUsesPhotoForCompactAndDocumentForTall(t *testing.T) {
	var methods []string
	var mu sync.Mutex
	var rejectPhoto bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		method := parts[len(parts)-1]
		mu.Lock()
		methods = append(methods, method)
		reject := rejectPhoto && method == "sendPhoto"
		mu.Unlock()
		if reject {
			writeAPIError(w, 400, "Bad Request: PHOTO_INVALID_DIMENSIONS")
			return
		}
		writeAPI(w, http.StatusOK, map[string]any{"message_id": len(methods)})
	}))
	defer srv.Close()

	client := NewClient(testToken, srv.Client())
	client.BaseURL = srv.URL

	makePNG := func(w, h int) []byte {
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}

	compact := makePNG(800, 600)
	if _, err := client.sendPage(context.Background(), 1, "compact.png", compact, "ok"); err != nil {
		t.Fatalf("compact sendPage: %v", err)
	}
	tall := makePNG(900, 6000)
	if _, err := client.sendPage(context.Background(), 1, "tall.png", tall, "tall"); err != nil {
		t.Fatalf("tall sendPage: %v", err)
	}
	mu.Lock()
	rejectPhoto = true
	mu.Unlock()
	if _, err := client.sendPage(context.Background(), 1, "fallback.png", compact, "fb"); err != nil {
		t.Fatalf("fallback sendPage: %v", err)
	}

	want := []string{"sendPhoto", "sendDocument", "sendPhoto", "sendDocument"}
	if strings.Join(methods, ",") != strings.Join(want, ",") {
		t.Fatalf("methods = %v, want %v", methods, want)
	}
}

func joinLines(lines []report.Line) string {
	var b strings.Builder
	for _, line := range lines {
		b.WriteString(line.Text)
		b.WriteString("\n")
	}
	return b.String()
}
