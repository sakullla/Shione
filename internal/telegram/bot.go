package telegram

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"slices"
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
	// DisableAutoReport disables automatic private report images. Progress
	// cards, terminal summaries and explicitly requested reports stay active.
	DisableAutoReport bool
	// Now is injectable for deterministic timestamps.
	Now         func() time.Time
	Username    string
	MiniAppName string
}

// Bot is the Telegram session state machine. All task operations go through the
// control service, never directly through storage, so Telegram and the API see
// the same records.
type Bot struct {
	ctrl   *control.Controller
	client *Client
	cfg    Config
	now    func() time.Time

	mu               sync.Mutex
	updates          sync.Mutex
	activeDeliveries sync.Map
	deliverySlots    chan struct{}
	deliveryMu       sync.Mutex
	db               *sql.DB
	username         string
	offset           int64
	nextCleanup      time.Time

	watchCtx    context.Context
	watchCancel context.CancelFunc
	wg          sync.WaitGroup
}

type session struct {
	confirmCard int64
	replyTo     int64
	TGID        int64
	Key         string
	GroupID     string
	Launch      string
	ThreadID    int64
	Version     int
	Pending     string
	DraftID     string
	Revision    int
	LastPreview control.Preview
	Actor       string
	ChatID      int64
	Role        string
	Input       *control.InputRequest
	Filter      model.Filter
	Items       []string
	Backends    []string
	Params      control.Params
	TaskID      string
	Offered     []model.TestItem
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
	b := &Bot{
		deliverySlots: make(chan struct{}, 6), ctrl: cfg.Controller, client: cfg.Client, cfg: cfg, now: now,
		db: cfg.Controller.TelegramDB(), username: strings.TrimPrefix(cfg.Username, "@"),
		watchCtx: watchCtx, watchCancel: cancel,
	}
	if err := b.openDelivery(); err != nil {
		cancel()
		return nil, err
	}
	b.ctrl.SetGroupMemberVerifier(b.membership)
	b.ctrl.SetContinuationBinder(b.bindLaunch)
	b.ctrl.SetContinuationDiscarder(b.discardLaunch)
	b.wg.Add(1)
	go b.deliveryLoop()
	return b, nil
}

// Close stops automatic report watchers.
func (b *Bot) Close() {
	b.watchCancel()
	b.wg.Wait()
}

// Run long-polls the Bot API until ctx is canceled.
func (b *Bot) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	menuDone := make(chan struct{})
	go func() { defer close(menuDone); b.syncMenu(ctx) }()
	defer func() { cancel(); <-menuDone }()
	stop := context.AfterFunc(b.watchCtx, cancel)
	defer stop()
	backoff := time.Second
	for ctx.Err() == nil {
		updates, err := b.client.GetUpdates(ctx, b.Offset(), b.cfg.PollTimeout)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			state, delay := deliveryFault(err)
			if state == "failed" {
				return err
			}
			if delay == 0 {
				delay = backoff
				backoff = min(30*time.Second, backoff*2)
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil
			case <-timer.C:
			}
			continue
		}
		backoff = time.Second
		for _, update := range updates {
			if update.UpdateID < b.Offset() {
				continue
			}
			// One update may already have changed persistent state or sent a
			// message. Retry safe deliveries through their own checkpoints.
			if err := b.HandleUpdate(ctx, update); err != nil && ctx.Err() == nil {
				slog.Warn("Telegram update handling failed", "update_id", update.UpdateID)
			}
			b.mu.Lock()
			b.offset = update.UpdateID + 1
			b.mu.Unlock()
		}
	}
	return nil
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
	b.updates.Lock()
	defer b.updates.Unlock()
	if !b.now().Before(b.nextCleanup) {
		if err := b.cleanup(ctx); err != nil {
			return err
		}
		b.nextCleanup = b.now().Add(time.Hour)
	}
	if update.CallbackQuery != nil {
		return b.action(ctx, update.CallbackQuery)
	}
	msg := update.Message
	if msg == nil || msg.From == nil || msg.From.IsBot || msg.Chat.ID == 0 {
		return nil
	}
	if msg.Chat.Type == "group" || msg.Chat.Type == "supergroup" || msg.Chat.ID < 0 {
		return b.groupMessage(ctx, msg)
	}
	if msg.Chat.ID != msg.From.ID {
		return nil
	}
	return b.privateMessage(ctx, msg)
}

// ---------------------------------------------------------------------------
// access control

// requireUser resolves the persisted user and test authorization. It replies
// with the reason and returns false for an unknown or unauthorized user.
func (b *Bot) requireUser(ctx context.Context, sess *session) (bool, error) {
	if sess.GroupID != "" {
		if _, err := b.ctrl.RequireGroup(ctx, sess.Actor, sess.GroupID, false); err != nil {
			return false, b.replyControlError(ctx, sess.ChatID, err)
		}
		return true, nil
	}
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
	if _, err := b.ctrl.ScopedBackends(ctx, sess.Actor, sess.GroupID); err != nil {
		if control.IsCode(err, control.CodeForbidden) {
			return false, b.reply(ctx, sess.ChatID,
				"未授权：用户 "+sess.Actor+" 没有测试权限，请联系管理员授权")
		}
		return false, err
	}
	return true, nil
}

func (b *Bot) requireAdmin(ctx context.Context, sess *session) (bool, error) {
	role, err := b.ctrl.Role(ctx, sess.Actor)
	if err != nil || role != control.RoleAdmin {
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
	sess.DraftID = ""
	sess.Revision = 0
	sess.TaskID = ""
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
	sess.DraftID = ""
	sess.Revision = 0
	sess.TaskID = ""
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
	if err := b.ensureLaunch(ctx, sess); err != nil {
		return control.Preview{}, err
	}
	if _, err := b.ensureBackends(ctx, sess); err != nil {
		return control.Preview{}, err
	}
	pv, perr := b.ctrl.Preview(ctx, sess.Actor, control.PreviewRequest{
		Input: *sess.Input, Filter: sess.Filter, Items: sess.Items, Backends: sess.Backends, GroupID: sess.GroupID, Params: &sess.Params, DraftID: sess.DraftID, Revision: sess.Revision, ContinuationID: sess.Launch,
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
	sess.LastPreview = preview
	sess.DraftID = preview.DraftID
	sess.Revision = preview.Revision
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
	return b.previewCard(ctx, sess, preview, "")
}

// ---------------------------------------------------------------------------
// commands

func (b *Bot) handleCommand(ctx context.Context, sess *session, text string) error {
	cmd, args := splitCommand(text)
	switch cmd {
	case "start", "new":
		return b.home(ctx, sess)
	case "help":
		return b.reply(ctx, sess.ChatID, helpText())
	case "tasks":
		return b.tasksCard(ctx, sess, 0)
	case "stop":
		return b.stopTask(ctx, sess, args)
	case "link":
		return b.linkCard(ctx, sess, args)
	case "whoami":
		return b.reply(ctx, sess.ChatID, b.statusLine(ctx, sess))
	case "cancel":
		if err := b.discardDraft(ctx, sess); err != nil {
			return b.replyControlError(ctx, sess.ChatID, err)
		}
		sess.Launch = ""
		sess.Input, sess.TaskID = nil, ""
		sess.DraftID = ""
		sess.Revision = 0
		sess.LastPreview = control.Preview{}
		sess.Filter, sess.Backends, sess.Params = model.Filter{}, nil, control.Params{}
		b.resetChoice(sess)
		return b.reply(ctx, sess.ChatID, "已清除当前草稿。可从原群话题重新发起，或用 /start 返回个人工作台。")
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
	return b.previewCard(ctx, sess, preview, formatFilter(sess.Filter)+"\n")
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
			return b.reply(ctx, sess.ChatID, "检测项 "+item.Label+" 当前不可用，可以选择其他执行位置。")
		}
		if !seen[id] {
			seen[id] = true
			selected = append(selected, id)
		}
	}
	sess.Items, sess.ItemsKnown = selected, true
	var names []string
	for _, id := range selected {
		item, _ := offeredItem(sess.Offered, id)
		names = append(names, item.Label)
	}
	return b.reply(ctx, sess.ChatID, fmt.Sprintf("已选择 %d 项：%s", len(selected), strings.Join(names, "、")))
}

func (b *Bot) handleBackends(ctx context.Context, sess *session, args string) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	list, err := b.ctrl.ScopedBackends(ctx, sess.Actor, sess.GroupID)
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
	var labels []string
	for _, b := range list {
		if slices.Contains(selected, b.ID) {
			labels = append(labels, b.Name)
		}
	}
	return b.reply(ctx, sess.ChatID, "已选择后端："+strings.Join(labels, "、")+note)
}

// availabilityNote tells the user which items the selected backends cannot
// run, so the selection screen is not mistaken for a working configuration.
func (b *Bot) availabilityNote(ctx context.Context, sess *session) string {
	if sess.Input == nil || len(sess.Backends) == 0 {
		return ""
	}
	names, err := b.ctrl.ScopedBackends(ctx, sess.Actor, sess.GroupID)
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
			unavailable = append(unavailable, item.Label)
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
	if sess.Input == nil && sess.DraftID != "" {
		return b.confirm(ctx, sess, sess.DraftID, sess.Revision)
	}
	if sess.Input == nil {
		return b.reply(ctx, sess.ChatID, "请先发送订阅链接、分享链接、原生 YAML 或 Base64 文件")
	}
	if len(effectiveItems(sess)) == 0 {
		return b.reply(ctx, sess.ChatID, "当前没有可用的检测项。")
	}
	if !sess.matchesPreview() {
		if _, err := b.refreshPreview(ctx, sess); err != nil {
			return b.replyControlError(ctx, sess.ChatID, err)
		}
	}
	return b.confirm(ctx, sess, sess.DraftID, sess.Revision)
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
	return b.card(ctx, sess, formatStatus(status)+b.deliveryNote(ctx, sess.Actor, taskID), b.taskChoices(ctx, taskID, status.State.Terminal(), true)...)
}

func (b *Bot) handleReport(ctx context.Context, sess *session, args string) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	taskID, errText := b.taskArg(sess, args)
	if taskID == "" {
		return b.reply(ctx, sess.ChatID, errText)
	}
	if parts := strings.Fields(args); len(parts) == 2 {
		if err := b.sendSinglePage(ctx, sess, taskID, atoi(parts[1])); err != nil {
			return b.replyControlError(ctx, sess.ChatID, err)
		}
		return nil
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
	return b.retestCard(ctx, sess, taskID)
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
	return b.rulesCard(ctx, sess, 0)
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
		GroupID: sess.GroupID, Name: name, Filter: sess.Filter, Items: items,
		Backends: backends, Params: &params,
	})
	if err != nil {
		return b.replyControlError(ctx, sess.ChatID, err)
	}
	return b.reply(ctx, sess.ChatID, "规则已保存："+rule.Name)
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
	return b.ruleCard(ctx, sess, ruleID)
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
	"latency", "download", "upload", "entry_echo", "exit_echo", "exit_echo_v4", "exit_echo_v6", "udp_echo",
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
	case "latency", "download", "upload", "entry_echo", "exit_echo", "exit_echo_v4", "exit_echo_v6", "udp_echo",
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
		case "exit_echo_v4":
			target.Purpose = "exit_echo_v4"
		case "exit_echo_v6":
			target.Purpose = "exit_echo_v6"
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
	result, err := b.privateResult(ctx, actorID, chatID, taskID)
	if err != nil {
		return err
	}
	return b.sendResultReport(ctx, actorID, chatID, result)
}

func (b *Bot) sendResultReport(ctx context.Context, actor string, chatID int64, result control.TaskResult) error {
	if len(result.NodeOrder) == 0 && result.Failure == nil {
		return b.reply(ctx, chatID, "任务没有可渲染的节点")
	}
	pages, err := report.RenderPages(result.ResultSet, report.Options{PageSize: b.cfg.PageSize})
	if err != nil {
		return b.replyControlError(ctx, chatID, err)
	}
	for _, page := range pages {
		caption := reportCaption(result, page)
		filename := reportFilename(result, page.Index+1)
		if _, err := b.privateResult(ctx, actor, chatID, result.TaskID); err != nil {
			return err
		}
		if _, err := b.client.sendPage(ctx, chatID, filename, page.PNG, caption); err != nil {
			return err
		}
	}
	return nil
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
		text := reqErr.Message
		switch {
		case text == "insufficient remaining quota for this scope":
			text = "当前额度不足，可减少节点、改做轻量检查，或切换额度来源。"
		case reqErr.Code == control.CodeNotFound:
			text = "这条记录已不可用。发送 /tasks 查看其他测试。"
		case reqErr.Code == control.CodeForbidden:
			text = "当前账号暂时无法进行这项操作。可返回原会话或切换资源空间。"
		case reqErr.Code == control.CodeConflict:
			text = "测试条件已变更，点开最新预览后可以继续。"
		case !strings.ContainsFunc(text, func(r rune) bool { return r >= '一' && r <= '鿿' }):
			text = "未能完成操作。请查看当前测试条件后重试。"
		}
		if details, ok := reqErr.Details.([]string); ok && len(details) > 0 {
			text += "\n" + strings.Join(details, "、")
		}
		return b.reply(ctx, chatID, text)
	}
	return b.reply(ctx, chatID, "暂时无法完成这项操作，请稍后重试。")
}

func (b *Bot) statusLine(ctx context.Context, sess *session) string {
	role, err := b.ctrl.Role(ctx, sess.Actor)
	if err != nil {
		return "此账号尚未开通个人测试。可以联系实例管理员，或在已开通的群里发起测试。"
	}
	authorized := role == control.RoleAdmin
	if !authorized {
		if _, err := b.ctrl.ScopedBackends(ctx, sess.Actor, sess.GroupID); err == nil {
			authorized = true
		}
	}
	label := "成员"
	if role == control.RoleAdmin {
		label = "管理员"
	}
	access := "尚未开通"
	if authorized {
		access = "已开通"
	}
	return fmt.Sprintf("Telegram 用户 ID：%d\n身份：%s\n当前空间测试：%s", sess.TGID, label, access)
}

func (b *Bot) ensureBackends(ctx context.Context, sess *session) ([]string, error) {
	if len(sess.Backends) > 0 {
		return append([]string(nil), sess.Backends...), nil
	}
	list, err := b.ctrl.ScopedBackends(ctx, sess.Actor, sess.GroupID)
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
	return "", "发送 /tasks 选择一项测试，或直接发送订阅开始测试。"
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
	kind := map[model.InputKind]string{
		model.InputSubscriptionURL: "订阅链接", model.InputNativeYAML: "节点配置",
		model.InputShareLinks: "分享链接", model.InputBase64File: "Base64 编码配置",
		model.InputClashMeta: "Clash Meta 配置",
	}[preview.Input.Kind]
	if kind == "" {
		kind = "节点输入"
	}
	text.WriteString("输入识别：" + kind + "\n")
	fmt.Fprintf(&text, "识别节点 %d，有效 %d，筛选后 %d\n",
		preview.Recognized, preview.Valid, preview.Filtered)
	if len(preview.Nodes) > 0 {
		names := make([]string, 0, len(preview.Nodes))
		for i, node := range preview.Nodes {
			if i >= 3 {
				names = append(names, fmt.Sprintf("另 %d 个", len(preview.Nodes)-i))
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
		var names []string
		for _, id := range preview.Unavailable {
			if item, ok := preview.Selection.Item(id); ok {
				names = append(names, item.Label)
			}
		}
		if len(names) > 0 {
			text.WriteString("不可用：" + strings.Join(names, "、") + "\n")
		}
	}
	if len(preview.Backends) > 0 {
		states := make([]string, 0, len(preview.Backends))
		for _, backend := range preview.Backends {
			entry := backend.Name + " · " + backendStateName(backend.State)
			if capabilities := preview.BackendItems[backend.ID]; len(capabilities) > 0 {
				var available, unavailable, unknown int
				for _, state := range capabilities {
					switch state {
					case "available":
						available++
					case "unavailable":
						unavailable++
					default:
						unknown++
					}
				}
				entry += fmt.Sprintf("（可用 %d、不可用 %d、未知 %d）", available, unavailable, unknown)
			}
			states = append(states, entry)
		}
		text.WriteString("后端：" + strings.Join(states, "、") + "\n")
	}
	return strings.TrimSpace(text.String())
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
	text.WriteString("检测项（发送 /items 1,2 选择）：\n")
	selected := 0
	for i, item := range sess.Offered {
		mark := " "
		if itemSelected(sess, item) {
			mark = "x"
			selected++
		}
		line := fmt.Sprintf("%d. [%s] %s", i+1, mark, item.Label)
		if item.Unit != model.UnitNone && item.Unit != model.UnitText && item.Unit != model.UnitBoolean {
			line += " · " + string(item.Unit)
		}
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

func backendStateName(state model.BackendState) string {
	switch state {
	case model.BackendOnline:
		return "在线"
	case model.BackendOffline:
		return "离线"
	case model.BackendDegraded:
		return "受限"
	default:
		return "待确认"
	}
}
func formatBackends(list []control.BackendView) string {
	if len(list) == 0 {
		return "尚未注册后端。"
	}
	var text strings.Builder
	text.WriteString("执行位置（发送 /backends 1,2 选择）：\n")
	for i, backend := range list {
		fmt.Fprintf(&text, "%d. %s · %s\n", i+1, backend.Name, backendStateName(backend.State))
	}
	return text.String()
}

func progressBar(percent float64) string {
	n := min(10, max(0, int(percent/10)))
	return strings.Repeat("▰", n) + strings.Repeat("▱", 10-n)
}
func statusLocations(status model.TaskStatus) string {
	var names []string
	for _, id := range status.Backends {
		if name := status.BackendNames[id]; name != "" {
			names = append(names, name)
		}
	}
	return strings.Join(names, "、")
}
func liveStatus(status model.TaskStatus, now time.Time) string {
	p := status.Progress
	heading := "汐音 · " + report.TaskStateLabel(status.State)
	done := p.Done + p.Failed + p.Skipped
	pct := p.Percent()
	if p.Total == 0 && !status.State.Terminal() {
		pct = 0
	}
	body := fmt.Sprintf("%s\n%s  %.0f%%", heading, progressBar(pct), pct)
	if p.Total > 0 {
		body += fmt.Sprintf("\n\n已收齐节点 %d/%d   ·   检测项进度：%d/%d", p.NodesDone, p.NodesTotal, done, p.Total)
	} else if !status.State.Terminal() {
		body += "\n\n等待后端开始检测"
	}
	if p.StartedAt != nil {
		end := now
		if status.State.Terminal() {
			end = status.UpdatedAt
		}
		if !end.Before(*p.StartedAt) {
			body += "\n耗时 " + end.Sub(*p.StartedAt).Truncate(time.Second).String()
		}
	}
	if name := statusLocations(status); name != "" {
		body += "   ·   " + name
	}
	if p.Failed > 0 || p.Skipped > 0 {
		body += fmt.Sprintf("\n失败 %d 项   ·   跳过 %d 项", p.Failed, p.Skipped)
	}
	if status.Failure != nil {
		body += "\n" + status.Failure.Message
	}
	if status.State.Terminal() {
		body += "\n\n本次测试已结束。可查看报告、复测或开始新测试。"
	}
	return body
}

func formatStatus(status model.TaskStatus) string {
	progress := status.Progress
	done := progress.Done + progress.Failed + progress.Skipped
	var text strings.Builder
	text.WriteString(status.Title + " · " + status.CreatedAt.Local().Format("01/02 15:04") + "\n")
	text.WriteString("状态：" + report.TaskStateLabel(status.State) + "\n")
	if progress.Total == 0 && !status.State.Terminal() {
		text.WriteString("进度：等待执行\n")
	} else {
		fmt.Fprintf(&text, "%s  %.1f%%\n检测项进度：%d/%d\n", progressBar(progress.Percent()), progress.Percent(), done, progress.Total)
	}
	if progress.NodesTotal > 0 {
		fmt.Fprintf(&text, "已收齐节点 %d/%d\n", progress.NodesDone, progress.NodesTotal)
	}
	if name := statusLocations(status); name != "" {
		fmt.Fprintf(&text, "执行位置：%s\n", name)
	}
	if len(status.ItemLabels) > 0 {
		fmt.Fprintf(&text, "检测：%s\n", truncateRunes(strings.Join(status.ItemLabels, "、"), 100))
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
	return `汐音 · 使用帮助

直接发送订阅、节点链接或配置文件，即可选择检测项目。点「确认并开始测试」后，在原消息查看进度。

/test  导入节点，也可以回复配置消息
/invite  邀请对方在私聊提交订阅
/tasks  查看进度、领取报告或按原条件复测
/rules  使用保存的检测条件
/start  返回工作台

在群里，回复成员的消息并发送 /invite 即可邀请。用 /test@机器人用户名 可以选择个人额度或群额度。`
}

const backendAddUsage = `/backend_add ID [名称] [local|remote] [地址] [目标...]
目标写法（可用 key=值 或 key 值）：
  latency=URL download=URL upload=URL  时延与带宽
  entry_echo=URL exit_echo=URL udp_echo=URL dns=URL ip_risk=URL speedtest=URL ssh=URL
  size=字节   header="Name: Value"  修饰前一个 download/upload 目标
  service=URL                     启用全部服务检测（含 Netflix）
  service.<服务>=URL              只配置该服务，如 service.netflix=URL
示例：/backend_add b2 本地 local latency=http://t download=http://t/f size=1048576 service=http://t`
