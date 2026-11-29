package telegram

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/report"
)

// Config configures a Bot. Controller and Client are required.
type Config struct {
	Controller *control.Controller
	Client     *Client
	// PollTimeout is the getUpdates long-poll timeout. Zero uses 30s.
	PollTimeout time.Duration
	// PollInterval is how often a submitted task's status is checked for the
	// automatic report. Zero uses 2s.
	PollInterval time.Duration
	// PageSize is the maximum number of nodes per report image. Zero uses the
	// report default.
	PageSize int
	// DisableAutoReport turns off automatic report delivery after a submitted
	// task reaches a terminal state. Automatic delivery is on by default so
	// users receive the per-node images after /run or /retest (R3).
	DisableAutoReport bool
	// Now is injectable for deterministic timestamps.
	Now func() time.Time
}

// Bot is the Telegram session state machine. All task operations go through the
// control service, never directly through storage, so Telegram and the API see
// the same records.
type Bot struct {
	ctrl   *control.Controller
	client *Client
	cfg    Config
	now    func() time.Time

	mu       sync.Mutex
	sessions map[int64]*session
	offset   int64

	watchCtx    context.Context
	watchCancel context.CancelFunc
	wg          sync.WaitGroup
	// autoSent records tasks whose automatic report was already delivered, so
	// a /run plus /retest (or repeated watchers) send it once.
	autoSentMu sync.Mutex
	autoSent   map[string]bool
}

type session struct {
	Actor    string
	ChatID   int64
	Role     string
	Input    *control.InputRequest
	Filter   model.Filter
	Items    []string
	Backends []string
	Params   control.Params
	TaskID   string
	Offered  []model.TestItem
	// ItemsKnown reports that Items holds the user's explicit choice. When
	// false, Items nil means "all available items" and the effective item set
	// is resolved from Offered.
	ItemsKnown bool
	// previewed tracks the input and filter the current Offered snapshot was
	// computed for, so a stale selection is refreshed before it is shown or
	// submitted.
	previewed previewKey
}

// previewKey identifies the inputs of one preview. A change in any field
// invalidates Offered.
type previewKey struct {
	Input   control.InputRequest
	Include string
	Exclude string
}

var errNoInput = errors.New("尚未提交订阅、分享链接或节点配置")

// New builds a bot. Call Close when finished to stop automatic report watchers.
func New(cfg Config) (*Bot, error) {
	if cfg.Controller == nil {
		return nil, errors.New("telegram: controller is required")
	}
	if cfg.Client == nil {
		return nil, errors.New("telegram: Bot API client is required")
	}
	if cfg.PollTimeout <= 0 {
		cfg.PollTimeout = 30 * time.Second
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 2 * time.Second
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	watchCtx, cancel := context.WithCancel(context.Background())
	return &Bot{
		ctrl: cfg.Controller, client: cfg.Client, cfg: cfg, now: now,
		sessions: map[int64]*session{},
		watchCtx: watchCtx, watchCancel: cancel,
		autoSent: map[string]bool{},
	}, nil
}

// Close stops automatic report watchers.
func (b *Bot) Close() {
	b.watchCancel()
	b.wg.Wait()
}

// Run long-polls the Bot API until ctx is canceled.
func (b *Bot) Run(ctx context.Context) error {
	for {
		if ctx.Err() != nil {
			return nil
		}
		b.mu.Lock()
		offset := b.offset
		b.mu.Unlock()
		updates, err := b.client.GetUpdates(ctx, offset, b.cfg.PollTimeout)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		for _, update := range updates {
			b.mu.Lock()
			stale := update.UpdateID < b.offset
			if !stale && update.UpdateID >= b.offset {
				b.offset = update.UpdateID + 1
			}
			b.mu.Unlock()
			if stale {
				continue
			}
			if err := b.HandleUpdate(ctx, update); err != nil {
				return err
			}
		}
	}
}

// Offset returns the next getUpdates offset (the last update id + 1).
func (b *Bot) Offset() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.offset
}

// HandleUpdate processes one update. It is exported so tests can drive the
// session without a network long poll.
func (b *Bot) HandleUpdate(ctx context.Context, update Update) error {
	switch {
	case update.Message != nil:
		return b.handleMessage(ctx, update.Message)
	case update.CallbackQuery != nil:
		return b.handleCallback(ctx, update.CallbackQuery)
	}
	return nil
}

func (b *Bot) handleCallback(ctx context.Context, query *CallbackQuery) error {
	if query == nil || query.From == nil || query.From.IsBot {
		return nil
	}
	// No inline keyboards are used yet; acknowledge the callback so clients do
	// not show a spinner forever.
	return b.client.call(ctx, "answerCallbackQuery", map[string]any{
		"callback_query_id": query.ID,
	}, nil)
}

func (b *Bot) handleMessage(ctx context.Context, msg *Message) error {
	if msg == nil || msg.From == nil || msg.From.IsBot || msg.Chat.ID == 0 {
		return nil
	}
	sess := b.sessionFor(msg.From.ID, msg.Chat.ID)
	text := strings.TrimSpace(msg.Text)
	if msg.Document != nil {
		return b.handleDocument(ctx, sess, msg.Document)
	}
	if text == "" {
		return nil
	}
	if strings.HasPrefix(text, "/") {
		return b.handleCommand(ctx, sess, text)
	}
	return b.handleInput(ctx, sess, text)
}

func (b *Bot) sessionFor(fromID, chatID int64) *session {
	b.mu.Lock()
	defer b.mu.Unlock()
	sess := b.sessions[fromID]
	if sess == nil {
		sess = &session{Actor: strconv.FormatInt(fromID, 10)}
		b.sessions[fromID] = sess
	}
	sess.ChatID = chatID
	return sess
}

// ---------------------------------------------------------------------------
// access control

// requireUser resolves the persisted user and test authorization. It replies
// with the reason and returns false for an unknown or unauthorized user.
func (b *Bot) requireUser(ctx context.Context, sess *session) (bool, error) {
	role, err := b.ctrl.Role(ctx, sess.Actor)
	if err != nil {
		if control.IsCode(err, control.CodeUnauthorized) {
			return false, b.reply(ctx, sess.ChatID,
				"未授权：Telegram 用户 "+sess.Actor+" 未注册。请管理员先执行 /grant "+sess.Actor)
		}
		return false, err
	}
	sess.Role = role
	if role == control.RoleAdmin {
		return true, nil
	}
	if _, err := b.ctrl.Backends(ctx, sess.Actor); err != nil {
		if control.IsCode(err, control.CodeForbidden) {
			return false, b.reply(ctx, sess.ChatID,
				"未授权：用户 "+sess.Actor+" 没有测试权限，请联系管理员授权")
		}
		return false, err
	}
	return true, nil
}

func (b *Bot) requireAdmin(ctx context.Context, sess *session) (bool, error) {
	ok, err := b.requireUser(ctx, sess)
	if !ok || err != nil {
		return false, err
	}
	if sess.Role != control.RoleAdmin {
		return false, b.reply(ctx, sess.ChatID, "需要管理员权限")
	}
	return true, nil
}

// ---------------------------------------------------------------------------
// input and preview

func (b *Bot) handleInput(ctx context.Context, sess *session, text string) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	req, ok := DetectInput(text)
	if !ok {
		return b.reply(ctx, sess.ChatID, "输入为空")
	}
	b.resetChoice(sess)
	sess.Input = &req
	return b.previewAndReply(ctx, sess)
}

// resetChoice forgets the selection screen so a new input starts from the
// control defaults.

func (b *Bot) resetChoice(sess *session) {
	sess.Offered, sess.Items, sess.ItemsKnown, sess.previewed = nil, nil, false, previewKey{}
}

func (b *Bot) handleDocument(ctx context.Context, sess *session, doc *Document) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	if doc.FileSize > 16<<20 {
		return b.reply(ctx, sess.ChatID, "文件过大：请上传 16 MiB 以内的节点配置或 Base64 文件")
	}
	file, err := b.client.GetFile(ctx, doc.FileID)
	if err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	data, err := b.client.DownloadFile(ctx, file.FilePath)
	if err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	req := control.InputRequest{Kind: model.InputAuto, Value: string(data), FileName: doc.FileName}
	b.resetChoice(sess)
	sess.Input = &req
	return b.previewAndReply(ctx, sess)
}

// currentKey is the preview input signature of the session.
func (sess *session) currentKey() previewKey {
	key := previewKey{
		Include: strings.Join(sess.Filter.Include, ","),
		Exclude: strings.Join(sess.Filter.Exclude, ","),
	}
	if sess.Input != nil {
		key.Input = *sess.Input
	}
	return key
}

func (b *Bot) runPreview(ctx context.Context, sess *session) (control.Preview, error) {
	if sess.Input == nil {
		return control.Preview{}, errNoInput
	}
	pv, perr := b.ctrl.Preview(ctx, sess.Actor, control.PreviewRequest{
		Input: *sess.Input, Filter: sess.Filter, Items: sess.Items, Backends: sess.Backends,
	})
	return pv, perr
}

// refreshPreview re-runs the preview and replaces Offered with the selection
// control computed for the current input, filter and backends. Availability
// therefore comes from the same control logic that validates a submission.
func (b *Bot) refreshPreview(ctx context.Context, sess *session) (control.Preview, error) {
	preview, err := b.runPreview(ctx, sess)
	if err != nil {
		return control.Preview{}, err
	}
	sess.Offered = append([]model.TestItem(nil), preview.Selection.Offered...)
	key := sess.currentKey()
	switch {
	case sess.ItemsKnown && sess.Items != nil:
		// An explicit choice is kept; ids the current targets cannot run are
		// dropped so the forced list never contains an unavailable item
		// (creating a distinct list, never the control-owned Selected).
		sess.Items = intersectAvailable(sess.Items, sess.Offered)
	case sess.ItemsKnown:
		// The choice was "all" (nil): keep it nil so every available item,
		// including ones a newly added target enables, stays selected.
		sess.Items = nil
	default:
		// Nothing chosen yet: preselect what control reports as selected (all
		// available items), so the screen and the submission agree.
		sess.Items = append([]string{}, preview.Selection.Selected...)
	}
	sess.previewed = key
	return preview, nil
}

// effectiveItems resolves the concrete item ids a submission would run: an
// explicit choice is returned as is, while "all" (ItemsKnown and nil Items)
// expands to the currently available offered items in screen order. Callers
// submit these ids so the screen, the task and a saved rule agree, and an
// empty result means nothing is runnable under the current targets.
func effectiveItems(sess *session) []string {
	if sess.ItemsKnown && sess.Items == nil {
		out := make([]string, 0, len(sess.Offered))
		for _, item := range sess.Offered {
			if item.Enabled {
				out = append(out, item.ID)
			}
		}
		return out
	}
	return sess.Items
}

// intersectAvailable removes ids the current selection marks unavailable, so
// a forced selection can never contain an item control would reject.
func intersectAvailable(ids []string, offered []model.TestItem) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		if item, ok := offeredItem(offered, id); ok && item.Enabled {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// ensureFresh re-runs the preview when the input, filter or backend set
// changed since Offered was computed, so /items, /run and /rule_save always
// use the snapshot that matches the current conditions.
func (b *Bot) ensureFresh(ctx context.Context, sess *session) error {
	if sess.Input == nil {
		return nil
	}
	if sess.Offered != nil && sess.previewed == sess.currentKey() {
		return nil
	}
	if _, err := b.refreshPreview(ctx, sess); err != nil {
		// The snapshot does not match the current conditions; leave the
		// session unrefreshed so the next /run retries instead of reusing it.
		b.resetChoice(sess)
		return err
	}
	return nil
}

func (b *Bot) previewAndReply(ctx context.Context, sess *session) error {
	preview, err := b.refreshPreview(ctx, sess)
	if err != nil {
		if errors.Is(err, errNoInput) {
			return b.reply(ctx, sess.ChatID, "请先发送订阅链接、分享链接、原生 YAML 或 Base64 文件")
		}
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	return b.reply(ctx, sess.ChatID, formatPreview(preview))
}

// ---------------------------------------------------------------------------
// commands

func (b *Bot) handleCommand(ctx context.Context, sess *session, text string) error {
	cmd, args := splitCommand(text)
	switch cmd {
	case "start", "help":
		return b.reply(ctx, sess.ChatID, helpText()+"\n\n"+b.statusLine(ctx, sess))
	case "whoami":
		return b.reply(ctx, sess.ChatID, b.statusLine(ctx, sess))
	case "cancel":
		sess.Input, sess.TaskID = nil, ""
		sess.Filter, sess.Backends, sess.Params = model.Filter{}, nil, control.Params{}
		b.resetChoice(sess)
		return b.reply(ctx, sess.ChatID, "已清除当前输入、筛选、测试项、后端与任务。")
	case "filter":
		return b.handleFilter(ctx, sess, args)
	case "items":
		return b.handleItems(ctx, sess, args)
	case "backends":
		return b.handleBackends(ctx, sess, args)
	case "preview":
		if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
			return err
		}
		return b.previewAndReply(ctx, sess)
	case "run":
		return b.handleRun(ctx, sess)
	case "status", "progress":
		return b.handleStatus(ctx, sess, args)
	case "report":
		return b.handleReport(ctx, sess, args)
	case "retest":
		return b.handleRetest(ctx, sess, args)
	case "params":
		return b.handleParams(ctx, sess, args)
	case "rules":
		return b.handleRules(ctx, sess)
	case "rule_save":
		return b.handleRuleSave(ctx, sess, args)
	case "rule_run":
		return b.handleRuleRun(ctx, sess, args)
	case "grant":
		return b.handleGrant(ctx, sess, args, true)
	case "revoke":
		return b.handleGrant(ctx, sess, args, false)
	case "backend_add":
		return b.handleBackendAdd(ctx, sess, args)
	case "backend_state":
		return b.handleBackendState(ctx, sess, args)
	case "scripts":
		return b.handleScripts(ctx, sess)
	case "script_enable":
		return b.handleScriptToggle(ctx, sess, args, true)
	case "script_disable":
		return b.handleScriptToggle(ctx, sess, args, false)
	default:
		return b.reply(ctx, sess.ChatID, "未知命令 /"+cmd+"。发送 /help 查看用法。")
	}
}

func (b *Bot) handleFilter(ctx context.Context, sess *session, args string) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	fields := strings.Fields(args)
	if len(fields) == 0 {
		return b.reply(ctx, sess.ChatID, formatFilter(sess.Filter))
	}
	action := strings.ToLower(fields[0])
	values := parseList(fields[1:])
	switch action {
	case "include", "exclude":
		if len(values) == 0 {
			return b.reply(ctx, sess.ChatID, "用法：/filter include 名称1,名称2 或 /filter exclude 名称")
		}
		if action == "include" {
			sess.Filter.Include = values
		} else {
			sess.Filter.Exclude = values
		}
	case "clear", "reset":
		sess.Filter = model.Filter{}
	case "show":
	default:
		return b.reply(ctx, sess.ChatID, "用法：/filter [include|exclude|clear] 名称1,名称2")
	}
	// Re-run the preview so the node set, counts and item availability the
	// user sees and submits are computed from the new filter (R1).
	if sess.Input == nil {
		return b.reply(ctx, sess.ChatID, formatFilter(sess.Filter))
	}
	b.resetChoice(sess)
	preview, err := b.refreshPreview(ctx, sess)
	if err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	return b.reply(ctx, sess.ChatID, formatFilter(sess.Filter)+"\n"+formatPreview(preview))
}

func firstField(fields []string) string {
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func (b *Bot) handleItems(ctx context.Context, sess *session, args string) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	if sess.Input == nil {
		return b.reply(ctx, sess.ChatID, "请先发送输入，再选择检测项")
	}
	fields := strings.Fields(args)
	switch strings.ToLower(firstField(fields)) {
	case "all":
		sess.Items, sess.ItemsKnown = nil, true
	case "none":
		sess.Items, sess.ItemsKnown = []string{}, true
	}
	if err := b.ensureFresh(ctx, sess); err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	switch strings.ToLower(firstField(fields)) {
	case "all":
		total := 0
		for _, item := range sess.Offered {
			if item.Enabled {
				total++
			}
		}
		return b.reply(ctx, sess.ChatID, fmt.Sprintf("已选择全部 %d 个可用检测项。", total))
	case "none":
		return b.reply(ctx, sess.ChatID, "已取消全部检测项；请在 /run 前重新选择。")
	case "":
		return b.reply(ctx, sess.ChatID, formatItems(sess))
	}
	tokens := parseList(fields)
	var selected []string
	seen := map[string]bool{}
	for _, token := range tokens {
		id, err := resolveItem(sess.Offered, token)
		if err != nil {
			return b.reply(ctx, sess.ChatID, "未知检测项 "+token+"。发送 /items 查看编号。")
		}
		item, _ := offeredItem(sess.Offered, id)
		if !item.Enabled {
			return b.reply(ctx, sess.ChatID, "检测项 "+id+" 当前不可用，无法选择。")
		}
		if !seen[id] {
			seen[id] = true
			selected = append(selected, id)
		}
	}
	sess.Items, sess.ItemsKnown = selected, true
	return b.reply(ctx, sess.ChatID, fmt.Sprintf("已选择 %d 项：%s", len(selected), strings.Join(selected, ", ")))
}

func (b *Bot) handleBackends(ctx context.Context, sess *session, args string) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	list, err := b.ctrl.Backends(ctx, sess.Actor)
	if err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	fields := strings.Fields(args)
	if len(fields) == 0 {
		return b.reply(ctx, sess.ChatID, formatBackends(list))
	}
	var selected []string
	seen := map[string]bool{}
	for _, token := range parseList(fields) {
		id := ""
		if index, ok := parseIndex(token); ok && index >= 1 && index <= len(list) {
			id = list[index-1].ID
		} else {
			for _, backend := range list {
				if backend.ID == token {
					id = backend.ID
					break
				}
			}
		}
		if id == "" {
			return b.reply(ctx, sess.ChatID, "未知后端 "+token+"。发送 /backends 查看列表。")
		}
		if !seen[id] {
			seen[id] = true
			selected = append(selected, id)
		}
	}
	sess.Backends = selected
	// Backend capability decides item availability; recompute the screen so
	// the next /items or /run uses the new snapshot.
	note := ""
	if sess.Input != nil {
		if _, err := b.refreshPreview(ctx, sess); err != nil {
			b.replyControlError(ctx, sess.ChatID, err)
			b.resetChoice(sess)
		} else {
			note = b.availabilityNote(ctx, sess)
		}
	}
	return b.reply(ctx, sess.ChatID, "已选择后端："+strings.Join(selected, ", ")+note)
}

// availabilityNote tells the user which items the selected backends cannot
// run, so the selection screen is not mistaken for a working configuration.
func (b *Bot) availabilityNote(ctx context.Context, sess *session) string {
	if sess.Input == nil || len(sess.Backends) == 0 {
		return ""
	}
	names, err := b.ctrl.Backends(ctx, sess.Actor)
	if err != nil {
		return ""
	}
	kind := map[string]model.BackendKind{}
	for _, view := range names {
		kind[view.ID] = view.Kind
	}
	// Remote backends carry their own targets; control cannot decide
	// availability here and uses the static catalog.
	for _, id := range sess.Backends {
		if kind[id] != model.BackendLocal {
			return ""
		}
	}
	var unavailable []string
	for _, item := range sess.Offered {
		if !item.Enabled {
			unavailable = append(unavailable, item.ID)
		}
	}
	if len(unavailable) == 0 {
		return ""
	}
	text := "\n所选后端缺少目标，以下检测项不可用（管理员可用 /backend_add 增加目标）：" +
		strings.Join(unavailable, ", ")
	if len(unavailable) > 8 {
		text = "\n所选后端缺少目标，" + strconv.Itoa(len(unavailable)) + " 个检测项不可用（管理员可用 /backend_add 增加目标，如 service=URL 启用服务检测）"
	}
	return text
}

func (b *Bot) handleRun(ctx context.Context, sess *session) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	if sess.Input == nil {
		return b.reply(ctx, sess.ChatID, "请先发送订阅链接、分享链接、原生 YAML 或 Base64 文件")
	}
	backends, err := b.ensureBackends(ctx, sess)
	if err != nil {
		return b.reply(ctx, sess.ChatID, err.Error())
	}
	// Submit against the snapshot for the current filter and backends, never
	// against a stale selection screen (R1).
	if err := b.ensureFresh(ctx, sess); err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	items := effectiveItems(sess)
	if len(items) == 0 {
		return b.reply(ctx, sess.ChatID, "当前没有可用的检测项（后端目标可能不足）。管理员可用 /backend_add 增加目标，再用 /items 查看。")
	}
	params := sess.Params
	status, err := b.ctrl.Submit(ctx, sess.Actor, control.SubmitRequest{
		Input: *sess.Input, Filter: sess.Filter, Items: items,
		Backends: backends, Params: &params,
	})
	if err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	sess.TaskID = status.TaskID
	if err := b.reply(ctx, sess.ChatID, "任务已创建\n"+formatStatus(status)+
		"\n完成后自动发送报告；也可发送 /report 手动获取。"); err != nil {
		return err
	}
	b.startWatcher(sess.Actor, sess.ChatID, status.TaskID)
	return nil
}

func (b *Bot) handleStatus(ctx context.Context, sess *session, args string) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	taskID, errText := b.taskArg(sess, args)
	if taskID == "" {
		return b.reply(ctx, sess.ChatID, errText)
	}
	status, err := b.ctrl.Status(ctx, sess.Actor, taskID)
	if err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	return b.reply(ctx, sess.ChatID, formatStatus(status))
}

func (b *Bot) handleReport(ctx context.Context, sess *session, args string) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	taskID, errText := b.taskArg(sess, args)
	if taskID == "" {
		return b.reply(ctx, sess.ChatID, errText)
	}
	if err := b.DeliverReport(ctx, sess.Actor, sess.ChatID, taskID); err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	return nil
}

func (b *Bot) handleRetest(ctx context.Context, sess *session, args string) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	taskID, errText := b.taskArg(sess, args)
	if taskID == "" {
		return b.reply(ctx, sess.ChatID, errText)
	}
	status, err := b.ctrl.Retest(ctx, sess.Actor, taskID)
	if err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	sess.TaskID = status.TaskID
	if err := b.reply(ctx, sess.ChatID, "已按原条件复测\n"+formatStatus(status)); err != nil {
		return err
	}
	b.startWatcher(sess.Actor, sess.ChatID, status.TaskID)
	return nil
}

func (b *Bot) handleParams(ctx context.Context, sess *session, args string) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	fields := strings.Fields(args)
	if len(fields) == 0 {
		return b.reply(ctx, sess.ChatID, formatParams(sess.Params))
	}
	for _, field := range fields {
		key, value, ok := strings.Cut(field, "=")
		if !ok {
			return b.reply(ctx, sess.ChatID, "用法：/params latency=5 download=10 upload=5 timeout=15 single=5 script=10")
		}
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 {
			return b.reply(ctx, sess.ChatID, "参数值必须是非负整数："+field)
		}
		switch strings.ToLower(key) {
		case "latency", "samples":
			sess.Params.LatencySamples = n
		case "download":
			sess.Params.DownloadSeconds = n
		case "upload":
			sess.Params.UploadSeconds = n
		case "timeout":
			sess.Params.TimeoutSeconds = n
		case "single":
			sess.Params.SingleTimeoutSeconds = n
		case "script":
			sess.Params.ScriptTimeoutSeconds = n
		case "reset":
			sess.Params = control.Params{}
		default:
			return b.reply(ctx, sess.ChatID, "未知参数 "+key)
		}
	}
	return b.reply(ctx, sess.ChatID, formatParams(sess.Params))
}

func (b *Bot) handleRules(ctx context.Context, sess *session) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	rules, err := b.ctrl.Rules(ctx, sess.Actor)
	if err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	if len(rules) == 0 {
		return b.reply(ctx, sess.ChatID, "尚无规则。先提交输入并选择条件，再用 /rule_save 名称 保存。")
	}
	var text strings.Builder
	text.WriteString("规则列表：\n")
	for _, rule := range rules {
		fmt.Fprintf(&text, "- %s %s｜测试项 %d｜后端 %s\n", rule.ID, rule.Name, len(rule.Items), strings.Join(rule.Backends, ","))
	}
	return b.reply(ctx, sess.ChatID, text.String())
}

func (b *Bot) handleRuleSave(ctx context.Context, sess *session, args string) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	name := strings.TrimSpace(args)
	if name == "" {
		return b.reply(ctx, sess.ChatID, "用法：/rule_save 规则名称")
	}
	backends, err := b.ensureBackends(ctx, sess)
	if err != nil {
		return b.reply(ctx, sess.ChatID, err.Error())
	}
	if err := b.ensureFresh(ctx, sess); err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	items := effectiveItems(sess)
	if len(items) == 0 {
		return b.reply(ctx, sess.ChatID, "当前没有可用的检测项，无法保存规则。")
	}
	params := sess.Params
	rule, err := b.ctrl.SaveRule(ctx, sess.Actor, control.RuleInput{
		Name: name, Filter: sess.Filter, Items: items,
		Backends: backends, Params: &params,
	})
	if err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	return b.reply(ctx, sess.ChatID, "规则已保存："+rule.ID+"（"+rule.Name+"）")
}

func (b *Bot) handleRuleRun(ctx context.Context, sess *session, args string) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	ruleID := strings.TrimSpace(args)
	if ruleID == "" {
		return b.reply(ctx, sess.ChatID, "用法：/rule_run 规则ID（请先发送输入）")
	}
	if sess.Input == nil {
		return b.reply(ctx, sess.ChatID, "请先发送订阅链接、分享链接、原生 YAML 或 Base64 文件")
	}
	status, err := b.ctrl.SubmitRule(ctx, sess.Actor, ruleID, *sess.Input)
	if err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	sess.TaskID = status.TaskID
	if err := b.reply(ctx, sess.ChatID, "已按规则发起任务\n"+formatStatus(status)); err != nil {
		return err
	}
	b.startWatcher(sess.Actor, sess.ChatID, status.TaskID)
	return nil
}

// ---------------------------------------------------------------------------
// administrator commands

func (b *Bot) handleGrant(ctx context.Context, sess *session, args string, grant bool) error {
	if ok, err := b.requireAdmin(ctx, sess); !ok || err != nil {
		return err
	}
	userID := strings.TrimSpace(args)
	if userID == "" {
		return b.reply(ctx, sess.ChatID, "用法：/grant 用户ID 或 /revoke 用户ID")
	}
	if grant {
		if _, err := b.ctrl.Role(ctx, userID); err != nil {
			if !control.IsCode(err, control.CodeUnauthorized) {
				return b.replyControlError(ctx, sess.ChatID, err)
			}
			if _, err := b.ctrl.CreateUser(ctx, sess.Actor, control.UserInput{ID: userID, Name: userID}); err != nil {
				return b.replyControlError(ctx, sess.ChatID, err)
			}
		}
		user, err := b.ctrl.Grant(ctx, sess.Actor, userID)
		if err != nil {
			return b.replyControlError(ctx, sess.ChatID, err)
		}
		return b.reply(ctx, sess.ChatID, fmt.Sprintf("已授权用户 %s（角色 %s，已授权 %v）", user.ID, user.Role, user.Authorized))
	}
	user, err := b.ctrl.Revoke(ctx, sess.Actor, userID)
	if err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	return b.reply(ctx, sess.ChatID, fmt.Sprintf("已撤销用户 %s 的测试权限（已授权 %v）", user.ID, user.Authorized))
}

func (b *Bot) handleBackendAdd(ctx context.Context, sess *session, args string) error {
	if ok, err := b.requireAdmin(ctx, sess); !ok || err != nil {
		return err
	}
	fields := strings.Fields(args)
	if len(fields) == 0 {
		return b.reply(ctx, sess.ChatID, backendAddUsage)
	}
	input := control.BackendInput{ID: fields[0], Name: fields[0], Kind: model.BackendLocal}
	var (
		positional []string
		raw        []engine.Target
		err        error
	)
	// Targets may arrive as key=value (latency=URL, service=URL) or split over
	// two fields (service.netflix URL, size=1048576, header="X-Y: z").
	rest := fields[1:]
	for i := 0; i < len(rest); i++ {
		field := rest[i]
		key, value, isTarget := strings.Cut(field, "=")
		key = strings.ToLower(strings.TrimSpace(key))
		if !isTarget && isTargetField(key) && i+1 < len(rest) {
			i++
			value, isTarget = rest[i], true
		}
		if !isTarget {
			positional = append(positional, field)
			continue
		}
		target, ok, targetErr := parseTarget(key, value)
		if !ok {
			return b.reply(ctx, sess.ChatID, "未知目标类型 "+key)
		}
		if targetErr != nil {
			return b.reply(ctx, sess.ChatID, targetErr.Error())
		}
		raw = append(raw, target)
	}
	input.Targets, err = buildTargets(raw)
	if err != nil {
		return b.reply(ctx, sess.ChatID, err.Error())
	}
	if len(positional) >= 1 {
		input.Name = positional[0]
	}
	if len(positional) >= 2 {
		switch strings.ToLower(positional[1]) {
		case string(model.BackendLocal):
			input.Kind = model.BackendLocal
		case string(model.BackendRemote):
			input.Kind = model.BackendRemote
		default:
			return b.reply(ctx, sess.ChatID, "后端类型必须是 local 或 remote")
		}
	}
	if input.Kind == model.BackendRemote {
		if len(positional) < 3 {
			return b.reply(ctx, sess.ChatID, "remote 后端需要地址：/backend_add ID 名称 remote http://host:port")
		}
		input.Address = positional[2]
	}
	if problems := engine.ValidateTargets(input.Targets); len(problems) > 0 {
		details := make([]string, 0, len(problems))
		for _, problem := range problems {
			details = append(details, importer.Redact(problem.Error()))
		}
		return b.reply(ctx, sess.ChatID, "目标配置无效："+strings.Join(details, "；"))
	}
	backend, err := b.ctrl.RegisterBackend(ctx, sess.Actor, input)
	if err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	msg := fmt.Sprintf("后端 %s 已注册：%s（%s，状态 %s，目标 %d）",
		backend.ID, backend.Name, backend.Kind, backend.State, len(backend.Targets))
	if sess.Input != nil {
		// Target availability decides which items are offered; refresh the
		// selection screen so /items and /run use the new capability.
		b.resetChoice(sess)
		if _, err := b.refreshPreview(ctx, sess); err != nil {
			msg += "\n提示：重新预览失败，请发送 /preview 再次刷新检测项"
		} else {
			msg += "\n检测项已按新后端能力刷新，用 /items 查看。"
		}
	}
	return b.reply(ctx, sess.ChatID, msg)
}

// targetPurposes are the purpose names the engine accepts. The engine purpose
// type is unexported, so each literal is assigned directly; keeping the list
// here mirrors control's backendTargetPurposes.
var targetPurposes = []string{
	"latency", "download", "upload", "entry_echo", "exit_echo", "udp_echo",
	"dns", "ip_risk", "speedtest", "ssh", "service",
}

func isTargetField(key string) bool {
	if key == "size" || key == "header" || key == "match" {
		return true
	}
	base, _, _ := strings.Cut(key, ".")
	for _, purpose := range targetPurposes {
		if base == purpose {
			return true
		}
	}
	return false
}

// parseTarget maps one command-line target field to an engine target.
//
//	latency=URL download=URL size=BYTES header="Name: Value"
//	service=URL                      service item chosen by the item selector
//	service.<name>=URL               e.g. service.netflix=URL
//	<item>=URL                       e.g. service.netflix=URL or latency.tcp=URL
//
// A service target without any item selector is expanded to every service
// item ("service.*"), so one URL enables R2 service detection (incl. Netflix).
// buildTargets performs that split; it needs every field first.
func parseTarget(key, value string) (engine.Target, bool, error) {
	var target engine.Target
	base, qualifier, hasQualifier := strings.Cut(key, ".")
	value = strings.TrimSpace(value)
	switch base {
	case "service":
		target.Purpose = "service"
		switch {
		case !hasQualifier || qualifier == "" || qualifier == "*":
			target.ItemID = "*"
		case strings.HasPrefix(qualifier, "service."):
			target.ItemID = qualifier
		default:
			// A bare name ("netflix") or a probe name ("youtube") both bind to
			// the service.<name> item; an exact item id also matches.
			target.Service = strings.TrimPrefix(qualifier, "service.")
			for _, spec := range engine.StaticSpecs() {
				if spec.TestItem.ID == qualifier {
					target.ItemID, target.Service = qualifier, ""
					break
				}
			}
		}
		target.URL = value
		if target.ItemID == "" && target.Service == "" {
			return target, true, errors.New("service 目标需要服务名：service=URL 或 service.<服务>=URL")
		}
		return target, true, nil
	case "latency", "download", "upload", "entry_echo", "exit_echo", "udp_echo",
		"dns", "ip_risk", "speedtest", "ssh":
		// The engine purpose type is unexported; the literal assignment
		// mirrors control's accepted purposes.
		switch base {
		case "latency":
			target.Purpose = "latency"
		case "download":
			target.Purpose = "download"
		case "upload":
			target.Purpose = "upload"
		case "entry_echo":
			target.Purpose = "entry_echo"
		case "exit_echo":
			target.Purpose = "exit_echo"
		case "udp_echo":
			target.Purpose = "udp_echo"
		case "dns":
			target.Purpose = "dns"
		case "ip_risk":
			target.Purpose = "ip_risk"
		case "speedtest":
			target.Purpose = "speedtest"
		case "ssh":
			target.Purpose = "ssh"
		}
		target.URL = value
		return target, true, nil
	case "size":
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil || n < 0 {
			return target, true, errors.New("size 必须是非负整数：" + value)
		}
		target.SizeBytes = n
		return target, true, nil
	case "header":
		target.HTTPHeader = strings.ReplaceAll(value, `\n`, "\n")
		return target, true, nil
	case "match":
		target.Match = value
		return target, true, nil
	}
	return target, false, nil
}

// buildTargets merges the modifiers (size, header, match) into the detection
// target that precedes them and expands a selector-less service target to one
// target per service item.
func buildTargets(raw []engine.Target) ([]engine.Target, error) {
	var out []engine.Target
	var modifier *engine.Target
	for _, target := range raw {
		if string(target.Purpose) == "" {
			if modifier == nil {
				return nil, errors.New("size/header/match 必须跟在目标之后（如 download=URL size=1048576）")
			}
			modifier.SizeBytes += target.SizeBytes
			if target.HTTPHeader != "" {
				if modifier.HTTPHeader != "" {
					modifier.HTTPHeader += "\n"
				}
				modifier.HTTPHeader += target.HTTPHeader
			}
			if target.Match != "" {
				modifier.Match = target.Match
			}
			continue
		}
		out = append(out, target)
		modifier = &out[len(out)-1]
	}
	var expanded []engine.Target
	for _, target := range out {
		if string(target.Purpose) != "service" || target.ItemID != "*" {
			expanded = append(expanded, target)
			continue
		}
		for _, spec := range engine.StaticSpecs() {
			id := spec.TestItem.ID
			if !strings.HasPrefix(id, "service.") {
				continue
			}
			copy := target
			copy.ItemID = id
			expanded = append(expanded, copy)
		}
	}
	if len(expanded) == 0 {
		return out, nil
	}
	return expanded, nil
}

func (b *Bot) handleBackendState(ctx context.Context, sess *session, args string) error {
	if ok, err := b.requireAdmin(ctx, sess); !ok || err != nil {
		return err
	}
	fields := strings.Fields(args)
	if len(fields) != 2 {
		return b.reply(ctx, sess.ChatID, "用法：/backend_state 后端ID online|offline|degraded|unknown")
	}
	state := model.BackendState(strings.ToLower(fields[1]))
	switch state {
	case model.BackendOnline, model.BackendOffline, model.BackendDegraded, model.BackendUnknown:
	default:
		return b.reply(ctx, sess.ChatID, "未知后端状态 "+fields[1])
	}
	view, err := b.ctrl.Heartbeat(ctx, sess.Actor, fields[0], state, nil)
	if err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	return b.reply(ctx, sess.ChatID, fmt.Sprintf("后端 %s 状态：%s", view.ID, view.State))
}

func (b *Bot) handleScripts(ctx context.Context, sess *session) error {
	if ok, err := b.requireAdmin(ctx, sess); !ok || err != nil {
		return err
	}
	scripts, err := b.ctrl.Scripts(ctx, sess.Actor)
	if err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	if len(scripts) == 0 {
		return b.reply(ctx, sess.ChatID, "尚无检测脚本")
	}
	var text strings.Builder
	text.WriteString("检测脚本：\n")
	for _, script := range scripts {
		status := "停用"
		if script.Enabled {
			status = "启用"
		}
		fmt.Fprintf(&text, "- %s %s（%s，v%s，项 %s）\n", script.ID, script.Name, status, script.Version, script.ItemID)
	}
	return b.reply(ctx, sess.ChatID, text.String())
}

func (b *Bot) handleScriptToggle(ctx context.Context, sess *session, args string, enabled bool) error {
	if ok, err := b.requireAdmin(ctx, sess); !ok || err != nil {
		return err
	}
	scriptID := strings.TrimSpace(args)
	if scriptID == "" {
		return b.reply(ctx, sess.ChatID, "用法：/script_enable 脚本ID 或 /script_disable 脚本ID")
	}
	script, err := b.ctrl.SetScriptEnabled(ctx, sess.Actor, scriptID, enabled)
	if err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	state := "停用"
	if script.Enabled {
		state = "启用"
	}
	return b.reply(ctx, sess.ChatID, fmt.Sprintf("脚本 %s 已%s（检测项 %s）", script.ID, state, script.ItemID))
}

// ---------------------------------------------------------------------------
// report delivery

// DeliverReport renders and sends every page of a task report. It reads the
// same control result the JSON API returns.
func (b *Bot) DeliverReport(ctx context.Context, actorID string, chatID int64, taskID string) error {
	result, err := b.ctrl.Result(ctx, actorID, taskID)
	if err != nil {
		return err
	}
	return b.sendResultReport(ctx, chatID, result)
}

func (b *Bot) sendResultReport(ctx context.Context, chatID int64, result control.TaskResult) error {
	if len(result.NodeOrder) == 0 && result.Failure == nil {
		return b.reply(ctx, chatID, "任务没有可渲染的节点")
	}
	pages, err := report.RenderPages(result.ResultSet, report.Options{PageSize: b.cfg.PageSize, Now: b.now()})
	if err != nil {
		return b.replyControlError(ctx, chatID, err)
	}
	for _, page := range pages {
		caption := fmt.Sprintf("任务 %s · 第 %d/%d 页 · %s",
			result.TaskID, page.Index+1, page.Total, report.TaskStateLabel(result.State))
		if len(pages) > 1 {
			// Telegram treats separate sendPhoto calls as unrelated albums;
			// the caption says so instead of implying one grouped photo.
			caption += fmt.Sprintf("（分页图 %d/%d，本页 %d 个节点）", page.Index+1, page.Total, page.NodeCount)
		}
		filename := fmt.Sprintf("tideecho-%s-%d.png", result.TaskID, page.Index+1)
		if err := b.client.SendPhoto(ctx, chatID, filename, page.PNG, caption); err != nil {
			return err
		}
	}
	return nil
}

func (b *Bot) startWatcher(actor string, chatID int64, taskID string) {
	if b.cfg.DisableAutoReport {
		return
	}
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		b.watch(actor, chatID, taskID)
	}()
}

// claimAutoReport reserves the automatic report of one task; it returns false
// when another watcher already claimed or delivered it. A failed result read
// releases the claim so a later trigger can retry.
func (b *Bot) claimAutoReport(taskID string) bool {
	b.autoSentMu.Lock()
	defer b.autoSentMu.Unlock()
	if b.autoSent[taskID] {
		return false
	}
	b.autoSent[taskID] = true
	return true
}

func (b *Bot) releaseAutoReport(taskID string) {
	b.autoSentMu.Lock()
	defer b.autoSentMu.Unlock()
	delete(b.autoSent, taskID)
}

func (b *Bot) watch(actor string, chatID int64, taskID string) {
	ticker := time.NewTicker(b.cfg.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-b.watchCtx.Done():
			return
		case <-ticker.C:
		}
		status, err := b.ctrl.Status(b.watchCtx, actor, taskID)
		if err != nil {
			if control.IsCode(err, control.CodeNotFound) || control.IsCode(err, control.CodeForbidden) {
				return
			}
			continue
		}
		if !status.State.Terminal() {
			continue
		}
		if !b.claimAutoReport(taskID) {
			return
		}
		result, err := b.ctrl.Result(b.watchCtx, actor, taskID)
		if err != nil {
			b.releaseAutoReport(taskID)
			return
		}
		_ = b.sendResultReport(b.watchCtx, chatID, result)
		return
	}
}

// ---------------------------------------------------------------------------
// helpers

func (b *Bot) reply(ctx context.Context, chatID int64, text string) error {
	_, err := b.client.SendMessage(ctx, chatID, text)
	return err
}

func (b *Bot) replyControlError(ctx context.Context, chatID int64, err error) error {
	var reqErr *control.RequestError
	if errors.As(err, &reqErr) {
		text := "操作失败：" + reqErr.Message
		if details, ok := reqErr.Details.([]string); ok && len(details) > 0 {
			text += "（" + strings.Join(details, "、") + "）"
		}
		return b.reply(ctx, chatID, text)
	}
	return b.reply(ctx, chatID, "操作失败："+importer.Redact(err.Error()))
}

func (b *Bot) statusLine(ctx context.Context, sess *session) string {
	role, err := b.ctrl.Role(ctx, sess.Actor)
	if err != nil {
		return "用户 ID：" + sess.Actor + "（未注册或未授权）"
	}
	authorized := role == control.RoleAdmin
	if !authorized {
		if _, err := b.ctrl.Backends(ctx, sess.Actor); err == nil {
			authorized = true
		}
	}
	return fmt.Sprintf("用户 ID：%s\n角色：%s\n测试权限：%v", sess.Actor, role, authorized)
}

func (b *Bot) ensureBackends(ctx context.Context, sess *session) ([]string, error) {
	if len(sess.Backends) > 0 {
		return append([]string(nil), sess.Backends...), nil
	}
	list, err := b.ctrl.Backends(ctx, sess.Actor)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, backend := range list {
		ids = append(ids, backend.ID)
	}
	if len(ids) == 0 {
		return nil, errors.New("尚未注册测试后端，请管理员先配置后端")
	}
	sess.Backends = ids
	return ids, nil
}

func (b *Bot) taskArg(sess *session, args string) (string, string) {
	if fields := strings.Fields(args); len(fields) > 0 {
		return fields[0], ""
	}
	if sess.TaskID != "" {
		return sess.TaskID, ""
	}
	return "", "请指定任务 ID，或先创建一个任务"
}

func splitCommand(text string) (string, string) {
	raw := strings.TrimPrefix(strings.TrimSpace(text), "/")
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return "", ""
	}
	cmd := strings.ToLower(fields[0])
	if i := strings.IndexByte(cmd, '@'); i >= 0 {
		cmd = cmd[:i]
	}
	args := strings.TrimSpace(strings.TrimPrefix(raw, fields[0]))
	return cmd, args
}

func parseList(fields []string) []string {
	var out []string
	for _, field := range fields {
		for _, part := range strings.FieldsFunc(field, func(r rune) bool {
			return r == ',' || r == '，' || r == ';' || r == '；'
		}) {
			part = strings.TrimSpace(part)
			if part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

func parseIndex(token string) (int, bool) {
	n, err := strconv.Atoi(token)
	if err != nil {
		return 0, false
	}
	return n, true
}

func resolveItem(offered []model.TestItem, token string) (string, error) {
	if index, ok := parseIndex(token); ok {
		if index < 1 || index > len(offered) {
			return "", fmt.Errorf("out of range")
		}
		return offered[index-1].ID, nil
	}
	for _, item := range offered {
		if item.ID == token {
			return item.ID, nil
		}
	}
	return "", fmt.Errorf("not found")
}

func offeredItem(offered []model.TestItem, id string) (model.TestItem, bool) {
	for _, item := range offered {
		if item.ID == id {
			return item, true
		}
	}
	return model.TestItem{}, false
}

// ---------------------------------------------------------------------------
// formatting

func formatPreview(preview control.Preview) string {
	var text strings.Builder
	text.WriteString("输入识别：" + string(preview.Input.Kind) + "\n")
	fmt.Fprintf(&text, "识别节点 %d，有效 %d，筛选后 %d\n",
		preview.Recognized, preview.Valid, preview.Filtered)
	if len(preview.Nodes) > 0 {
		names := make([]string, 0, len(preview.Nodes))
		for i, node := range preview.Nodes {
			if i >= 8 {
				names = append(names, "…")
				break
			}
			names = append(names, node.Name)
		}
		text.WriteString("节点：" + strings.Join(names, "、") + "\n")
	}
	for _, failure := range preview.Failures {
		fmt.Fprintf(&text, "失败 [%s]：%s\n", failure.Code, failure.Message)
	}
	for _, invalid := range preview.Invalid {
		location := fmt.Sprintf("#%d", invalid.Index)
		if invalid.Line > 0 {
			location = fmt.Sprintf("第 %d 行", invalid.Line)
		}
		name := invalid.Name
		if name == "" {
			name = "条目"
		}
		fmt.Fprintf(&text, "无效条目 %s %s：%s\n", location, name, invalid.Message)
	}
	for _, warning := range preview.Warnings {
		text.WriteString("提示：" + warning + "\n")
	}
	if len(preview.Duplicates) > 0 {
		text.WriteString("同名节点：" + strings.Join(preview.Duplicates, "、") + "（按导入位置独立）\n")
	}
	selected := len(preview.Selection.Selected)
	offered := len(preview.Selection.Offered)
	fmt.Fprintf(&text, "检测项：可选 %d，已选 %d\n", offered, selected)
	if len(preview.Unavailable) > 0 {
		text.WriteString("不可用：" + strings.Join(preview.Unavailable, "、") + "\n")
	}
	if len(preview.Backends) > 0 {
		states := make([]string, 0, len(preview.Backends))
		for _, backend := range preview.Backends {
			states = append(states, backend.ID+"="+string(backend.State))
		}
		text.WriteString("后端：" + strings.Join(states, "、") + "\n")
	}
	text.WriteString("使用 /filter、/items、/backends 调整，/run 发起任务。")
	return text.String()
}

func formatFilter(filter model.Filter) string {
	include := "（无）"
	exclude := "（无）"
	if len(filter.Include) > 0 {
		include = strings.Join(filter.Include, "、")
	}
	if len(filter.Exclude) > 0 {
		exclude = strings.Join(filter.Exclude, "、")
	}
	return "筛选：包含 " + include + "；排除 " + exclude + "\n用法：/filter include 名称1,名称2 或 /filter exclude 名称 或 /filter clear"
}

func formatItems(sess *session) string {
	var text strings.Builder
	text.WriteString("检测项（发送 /items 编号或 ID 选择；/items all /items none）：\n")
	selected := 0
	for i, item := range sess.Offered {
		mark := " "
		if itemSelected(sess, item) {
			mark = "x"
			selected++
		}
		line := fmt.Sprintf("%d. [%s] %s（%s", i+1, mark, item.Label, item.ID)
		if item.Unit != model.UnitNone {
			line += "，" + string(item.Unit)
		}
		line += "）"
		if !item.Enabled {
			line += " 不可用"
		}
		text.WriteString(line + "\n")
	}
	fmt.Fprintf(&text, "已选 %d 项；不可用项无法选择。\n", selected)
	return text.String()
}

// itemSelected reports whether the item is part of the effective selection.
// The effective set is refreshPreview's Items (explicit choice or the items
// control preselects), so the screen never preselects what /run would reject.
func itemSelected(sess *session, item model.TestItem) bool {
	if !item.Enabled {
		return false
	}
	if len(sess.Items) == 0 {
	}
	for _, id := range sess.Items {
		if id == item.ID {
			return true
		}
	}
	return false
}

func formatBackends(list []control.BackendView) string {
	if len(list) == 0 {
		return "尚未注册后端。"
	}
	var text strings.Builder
	text.WriteString("测试后端（发送 /backends ID1,ID2 选择）：\n")
	for i, backend := range list {
		fmt.Fprintf(&text, "%d. %s %s（%s，%s）\n", i+1, backend.ID, backend.Name, backend.Kind, backend.State)
	}
	return text.String()
}

func formatStatus(status model.TaskStatus) string {
	progress := status.Progress
	done := progress.Done + progress.Failed + progress.Skipped
	var text strings.Builder
	text.WriteString("任务：" + status.TaskID + "\n")
	text.WriteString("状态：" + report.TaskStateLabel(status.State) + "\n")
	if progress.Total == 0 && !status.State.Terminal() {
		text.WriteString("进度：等待执行\n")
	} else {
		fmt.Fprintf(&text, "进度：%d/%d（%.1f%%）\n", done, progress.Total, progress.Percent())
	}
	if progress.Failed > 0 {
		fmt.Fprintf(&text, "失败项：%d\n", progress.Failed)
	}
	if progress.Skipped > 0 {
		fmt.Fprintf(&text, "跳过项：%d\n", progress.Skipped)
	}
	if status.Failure != nil {
		reason := status.Failure.Message
		if reason == "" {
			reason = status.Failure.Code
		}
		text.WriteString("原因：" + reason)
	}
	return strings.TrimRight(text.String(), "\n")
}

func formatParams(params control.Params) string {
	normalized := params.Normalized()
	return fmt.Sprintf("参数：延迟样本 %d，下载 %ds，上传 %ds，总超时 %ds，单项超时 %ds，脚本超时 %ds",
		normalized.LatencySamples, normalized.DownloadSeconds, normalized.UploadSeconds,
		normalized.TimeoutSeconds, normalized.SingleTimeoutSeconds, normalized.ScriptTimeoutSeconds)
}

func helpText() string {
	return `听潮 Telegram 入口

用户：
直接发送订阅链接、分享链接、原生 YAML 或 Base64 文件
/filter include 名称1,名称2  /filter exclude 名称  /filter clear
/items [编号或ID|all|none]
/backends [编号或ID]
/preview  查看识别、筛选与可选项
/run      发起任务
/status [任务ID]  /report [任务ID]  /retest 任务ID
/params latency=5 download=10 upload=5 timeout=15
/rules  /rule_save 名称  /rule_run 规则ID
/cancel   清除当前条件

管理员：
/grant 用户ID  /revoke 用户ID
/backend_add ID [名称] [local|remote] [地址] [目标...]
/backend_state ID online|offline|degraded|unknown
/scripts  /script_enable 脚本ID  /script_disable 脚本ID`
}

const backendAddUsage = `/backend_add ID [名称] [local|remote] [地址] [目标...]
目标写法（可用 key=值 或 key 值）：
  latency=URL download=URL upload=URL  时延与带宽
  entry_echo=URL exit_echo=URL udp_echo=URL dns=URL ip_risk=URL speedtest=URL ssh=URL
  size=字节   header="Name: Value"  修饰前一个 download/upload 目标
  service=URL                     启用全部服务检测（含 Netflix）
  service.<服务>=URL              只配置该服务，如 service.netflix=URL
示例：/backend_add b2 本地 local latency=http://t download=http://t/f size=1048576 service=http://t`
