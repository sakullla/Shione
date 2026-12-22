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
	// MemberCacheTTL bounds how long positive getChatMember results are cached
	// per (group, user). Zero uses the default (30s); negative disables caching.
	MemberCacheTTL time.Duration
	// MaxConcurrentUpdates bounds cross-chat parallel update handling in Run.
	// Zero uses the default (16).
	MaxConcurrentUpdates int
}

const (
	defaultMemberCacheTTL       = 30 * time.Second
	maxMemberCacheEntries       = 2048
	defaultMaxConcurrentUpdates = 16
)

type chatLockEntry struct {
	mu   sync.Mutex
	refs int
}

type updateLockKey struct {
	chatID int64
	userID int64
}

type cardLockKey struct {
	task   string
	chat   int64
	thread int64
	kind   string
}

type memberCacheKey struct {
	group string
	tg    string
}

type memberCacheEntry struct {
	membership control.GroupMembership
	expires    time.Time
}

type asyncDeliveryKey struct{}

func withAsyncDelivery(ctx context.Context) context.Context {
	return context.WithValue(ctx, asyncDeliveryKey{}, true)
}

func isAsyncDelivery(ctx context.Context) bool {
	v, _ := ctx.Value(asyncDeliveryKey{}).(bool)
	return v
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
	chatMu           sync.Mutex
	chatLocks        map[updateLockKey]*chatLockEntry
	cardMu           sync.Mutex
	cardLocks        map[cardLockKey]*chatLockEntry
	memberCacheTTL   time.Duration
	memberCacheMu    sync.Mutex
	memberCache      map[memberCacheKey]memberCacheEntry
	activeDeliveries sync.Map
	langs            sync.Map // Telegram user ID -> detected client language
	langPrefs        sync.Map // Telegram user ID -> explicit pref ("", "zh", "en")
	deliverySlots    chan struct{}
	db               *sql.DB
	usernameMu       sync.Mutex
	username         string
	offset           int64
	// groupNotices throttles the "testing not enabled" card per group (see
	// groupNoticeQuiet). It is process local: a restart may repeat it once.
	groupNotices sync.Map // notice key -> time.Time

	// groupDocCooldown throttles manual lossless group PNG sends per (task, chat).
	groupDocMu       sync.Mutex
	groupDocCooldown map[groupDocCooldownKey]time.Time

	closeMu     sync.RWMutex
	closed      bool
	watchCtx    context.Context
	watchCancel context.CancelFunc
	wg          sync.WaitGroup
}

type groupDocCooldownKey struct {
	task string
	chat int64
}

const groupDocCooldownWindow = 30 * time.Second

func (b *Bot) pruneGroupDocCooldown() {
	now := b.now()
	b.groupDocMu.Lock()
	defer b.groupDocMu.Unlock()
	for k, until := range b.groupDocCooldown {
		if !now.Before(until) {
			delete(b.groupDocCooldown, k)
		}
	}
}

type session struct {
	confirmCard int64
	replyTo     int64
	// editCard is the message a callback was tapped on. Cards rendered while
	// handling that callback replace it instead of sending a new message.
	editCard int64
	// lang is the interface language of the user driving this session.
	lang lang
	// notes are launch adjustment notes of a direct /test; they are shown at
	// the end of its progress card instead of as separate messages.
	notes            []string
	TGID             int64
	Key              string
	GroupID          string
	Launch           string
	ThreadID         int64
	Version          int
	Pending          string
	InviteVersions   map[string]string
	InviteDiagnostic string
	DraftID          string
	Revision         int
	LastPreview      control.Preview
	Actor            string
	ChatID           int64
	Role             string
	Input            *control.InputRequest
	Filter           model.Filter
	Items            []string
	Backends         []string
	Params           control.Params
	PerNodeLimit     *model.PayloadBytes
	TaskID           string
	// RetestTaskID records the originating task ID while a retest picker is
	// active so the picker offers "← 返回任务" across restarts without global state.
	RetestTaskID   string
	ActivePageTask string
	ActivePage     int
	Offered        []model.TestItem
	// ItemsKnown reports that Items holds the user's explicit choice. When
	// false, Items nil means "all available items" and the effective item set
	// is resolved from Offered.
	ItemsKnown bool
	// ItemsModified tracks whether the user explicitly altered item toggles in
	// the current item picker flow so "完成" only overrides DefaultRuleID when
	// items were actually changed.
	ItemsModified bool
	// BackendsModified tracks whether the user explicitly toggled backends in
	// the current backend picker flow so "完成" only updates LastBackends when
	// backends were actually changed.
	BackendsModified bool
	// ConfirmMode is true when the current draft originated from raw private DM
	// input (subscription/share links/YAML/file) and should render the streamlined
	// 1-card confirmation rather than the legacy /preview card.
	ConfirmMode bool
	// PickMulti is true when the 1-step direct backend picker is in multi-select
	// comparison mode (available when max_backends > 1).
	PickMulti bool
	// BackendPage tracks the current 0-based page in paginated backend pickers.
	BackendPage int
	// PickPresetKind / PickPresetID / PickPresetName track the active preset label
	// displayed on the 1-step direct backend picker so in-place quick preset switches
	// stay isolated to the current run without overwriting account defaults.
	PickPresetKind string
	PickPresetID   string
	PickPresetName string
	// PendingThread remembers a ?t=/?thread= override while awaiting manual
	// backend selection so it maps to speedtest threads for MiaoSpeed or node
	// concurrency for native backends once the user picks.
	PendingThread int
	// previewed tracks the input and filter the current Offered snapshot was
	// computed for, so a stale selection is refreshed before it is shown or
	// submitted.
	previewed previewKey
}

// previewKey identifies the inputs of one preview. A change in any field
// invalidates Offered.
type previewKey struct {
	Input        control.InputRequest
	Include      string
	Exclude      string
	IncludeRegex string
	ExcludeRegex string
	Protocols    string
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
	if cfg.MaxConcurrentUpdates <= 0 {
		cfg.MaxConcurrentUpdates = defaultMaxConcurrentUpdates
	}
	memberCacheTTL := cfg.MemberCacheTTL
	if memberCacheTTL == 0 {
		memberCacheTTL = defaultMemberCacheTTL
	} else if memberCacheTTL < 0 {
		memberCacheTTL = 0
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	watchCtx, cancel := context.WithCancel(context.Background())
	b := &Bot{
		deliverySlots: make(chan struct{}, 6), ctrl: cfg.Controller, client: cfg.Client, cfg: cfg, now: now,
		chatLocks:      map[updateLockKey]*chatLockEntry{},
		cardLocks:      map[cardLockKey]*chatLockEntry{},
		memberCacheTTL: memberCacheTTL,
		memberCache:    map[memberCacheKey]memberCacheEntry{},
		db:             cfg.Controller.TelegramDB(), username: strings.TrimPrefix(cfg.Username, "@"),
		groupDocCooldown: map[groupDocCooldownKey]time.Time{},
		watchCtx:         watchCtx, watchCancel: cancel,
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

// Close stops automatic report watchers and background deliveries.
func (b *Bot) Close() {
	b.closeMu.Lock()
	b.closed = true
	b.closeMu.Unlock()
	b.watchCancel()
	b.wg.Wait()
}

// SendNotification delivers a controlled operational notification (such as a
// scheduled inspection alert) to a private or group chat via the Bot client.
func (b *Bot) SendNotification(ctx context.Context, chatID int64, text string) error {
	if b == nil || b.client == nil {
		return errors.New("telegram: bot is not running")
	}
	if chatID == 0 {
		return errors.New("telegram: chat id is required")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return errors.New("telegram: notification text is empty")
	}
	b.closeMu.RLock()
	closed := b.closed
	b.closeMu.RUnlock()
	if closed {
		return errors.New("telegram: bot is closed")
	}
	sendCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, err := b.client.SendMessage(sendCtx, chatID, text)
	return err
}

func (b *Bot) startBackground(fn func(ctx context.Context)) bool {
	b.closeMu.RLock()
	if b.closed || b.watchCtx == nil || b.watchCtx.Err() != nil {
		b.closeMu.RUnlock()
		return false
	}
	b.wg.Add(1)
	b.closeMu.RUnlock()
	go func() {
		defer b.wg.Done()
		fn(b.watchCtx)
	}()
	return true
}

func (b *Bot) sendTyping(chatID, thread int64, action string) {
	if chatID == 0 || b.client == nil {
		return
	}
	if action == "" {
		action = "typing"
	}
	b.startBackground(func(bgCtx context.Context) {
		c, cancel := context.WithTimeout(bgCtx, 3*time.Second)
		defer cancel()
		_ = b.client.SendChatAction(c, chatID, thread, action)
	})
}

func (b *Bot) offloadDelivery(ctx context.Context, fn func(context.Context) error) error {
	if !isAsyncDelivery(ctx) {
		return fn(ctx)
	}
	b.startBackground(func(bgCtx context.Context) {
		select {
		case b.deliverySlots <- struct{}{}:
			defer func() { <-b.deliverySlots }()
		case <-bgCtx.Done():
			return
		}
		if err := fn(bgCtx); err != nil && bgCtx.Err() == nil {
			slog.Warn("Telegram async delivery failed", "err", err)
		}
	})
	return nil
}

func updateChatID(update Update) int64 {
	if q := update.CallbackQuery; q != nil {
		if q.Message != nil && q.Message.Chat.ID != 0 {
			return q.Message.Chat.ID
		}
		if q.From != nil && q.From.ID != 0 {
			return q.From.ID
		}
	}
	if m := update.Message; m != nil && m.Chat.ID != 0 {
		return m.Chat.ID
	}
	return 0
}

func updateSerializationKey(update Update) updateLockKey {
	chatID := updateChatID(update)
	if chatID >= 0 {
		return updateLockKey{chatID: chatID}
	}
	var userID int64
	if q := update.CallbackQuery; q != nil && q.From != nil {
		userID = q.From.ID
	} else if m := update.Message; m != nil && m.From != nil {
		userID = m.From.ID
	}
	return updateLockKey{chatID: chatID, userID: userID}
}

func (b *Bot) lockChat(key updateLockKey) func() {
	b.chatMu.Lock()
	if b.chatLocks == nil {
		b.chatLocks = map[updateLockKey]*chatLockEntry{}
	}
	entry := b.chatLocks[key]
	if entry == nil {
		entry = &chatLockEntry{}
		b.chatLocks[key] = entry
	}
	entry.refs++
	b.chatMu.Unlock()
	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		b.chatMu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(b.chatLocks, key)
		}
		b.chatMu.Unlock()
	}
}

func (b *Bot) lockCard(d delivery) func() {
	return b.lockCardKey(cardLockKey{task: d.Task, chat: d.Chat, thread: d.Thread, kind: d.Kind})
}

func (b *Bot) lockInviteCard(chatID, cardID int64, invID string) func() {
	if cardID > 0 {
		return b.lockCardKey(cardLockKey{task: "msg:" + strconv.FormatInt(cardID, 10), chat: chatID, kind: "invite_msg"})
	}
	return b.lockCardKey(cardLockKey{task: "inv:" + invID, chat: chatID, kind: "invite"})
}

func (b *Bot) lockCardKey(key cardLockKey) func() {
	b.cardMu.Lock()
	if b.cardLocks == nil {
		b.cardLocks = map[cardLockKey]*chatLockEntry{}
	}
	entry := b.cardLocks[key]
	if entry == nil {
		entry = &chatLockEntry{}
		b.cardLocks[key] = entry
	}
	entry.refs++
	b.cardMu.Unlock()
	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		b.cardMu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(b.cardLocks, key)
		}
		b.cardMu.Unlock()
	}
}

// Run long-polls the Bot API until ctx is canceled. Updates belonging to
// different chats execute concurrently up to MaxConcurrentUpdates while
// preserving per-chat FIFO arrival order.
func (b *Bot) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	var dispatchWG sync.WaitGroup
	menuDone := make(chan struct{})
	go func() { defer close(menuDone); b.syncMenu(ctx) }()
	defer func() {
		cancel()
		dispatchWG.Wait()
		<-menuDone
	}()
	stop := context.AfterFunc(b.watchCtx, cancel)
	defer stop()

	maxConc := b.cfg.MaxConcurrentUpdates
	if maxConc <= 0 {
		maxConc = defaultMaxConcurrentUpdates
	}
	updateSlots := make(chan struct{}, maxConc)
	perKeyTail := map[updateLockKey]chan struct{}{}
	nextOffset := b.Offset()

	var offsetMu sync.Mutex
	inFlight := map[int64]bool{}
	maxDispatched := nextOffset - 1
	markDone := func(id int64) {
		offsetMu.Lock()
		delete(inFlight, id)
		var minPending int64
		hasPending := false
		for pendingID := range inFlight {
			if !hasPending || pendingID < minPending {
				minPending = pendingID
				hasPending = true
			}
		}
		watermark := maxDispatched + 1
		if hasPending && minPending < watermark {
			watermark = minPending
		}
		offsetMu.Unlock()
		b.mu.Lock()
		if watermark > b.offset {
			b.offset = watermark
		}
		b.mu.Unlock()
	}

	backoff := time.Second
	for ctx.Err() == nil {
		updates, err := b.client.GetUpdates(ctx, nextOffset, b.cfg.PollTimeout)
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
		for id, ch := range perKeyTail {
			select {
			case <-ch:
				delete(perKeyTail, id)
			default:
			}
		}
		for _, update := range updates {
			if update.UpdateID < nextOffset {
				continue
			}
			nextOffset = update.UpdateID + 1
			offsetMu.Lock()
			inFlight[update.UpdateID] = true
			if update.UpdateID > maxDispatched {
				maxDispatched = update.UpdateID
			}
			offsetMu.Unlock()

			lockKey := updateSerializationKey(update)
			prev := perKeyTail[lockKey]
			done := make(chan struct{})
			perKeyTail[lockKey] = done

			dispatchWG.Add(1)
			go func(u Update, waitPrev, myDone chan struct{}) {
				defer dispatchWG.Done()
				defer close(myDone)
				defer markDone(u.UpdateID)
				if waitPrev != nil {
					select {
					case <-waitPrev:
					case <-ctx.Done():
						return
					}
				}
				select {
				case updateSlots <- struct{}{}:
				case <-ctx.Done():
					return
				}
				defer func() { <-updateSlots }()
				if err := b.HandleUpdate(withAsyncDelivery(ctx), u); err != nil && ctx.Err() == nil {
					slog.Warn("Telegram update handling failed", "update_id", u.UpdateID)
				}
			}(update, prev, done)
		}
	}
	return nil
}

// Offset returns the next getUpdates offset (the last completed contiguous update id + 1).
func (b *Bot) Offset() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.offset
}

// HandleUpdate processes one update synchronously for its serialization key
// (private chats serialize per chatID; group chats serialize per (chatID, userID)
// so one member's slow fetch never blocks another member's /invite or tap).
// Exported so tests can drive the session without a network long poll.
func (b *Bot) HandleUpdate(ctx context.Context, update Update) error {
	unlock := b.lockChat(updateSerializationKey(update))
	defer unlock()
	ctx = withInteractiveRetry(ctx)
	if q := update.CallbackQuery; q != nil {
		l := langZH
		if q.From != nil && !q.From.IsBot {
			l = b.resolveUserLang(ctx, q.From.ID, q.From.LanguageCode)
		}
		err := b.action(ctx, q)
		if err != nil && ctx.Err() == nil {
			// Best effort: a callback that already got its answer rejects
			// this one, which is fine.
			_ = b.answer(ctx, q.ID, tr(l, toastRetryLater))
		}
		return err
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
	b.resolveUserLang(ctx, msg.From.ID, msg.From.LanguageCode)
	return b.privateMessage(ctx, msg)
}

// ---------------------------------------------------------------------------
// access control

// requireUser resolves the persisted user and test authorization. It replies
// with the onboarding card and returns false for an unknown or unauthorized user.
func (b *Bot) requireUser(ctx context.Context, sess *session) (bool, error) {
	if sess.GroupID != "" {
		if _, err := b.ctrl.RequireGroup(ctx, sess.Actor, sess.GroupID, false); err != nil {
			// The group scope itself is gone: next steps lead to the personal
			// session, which the group draft can no longer serve.
			return false, b.replyControlError(ctx, sess.ChatID, err)
		}
		return true, nil
	}
	info, err := b.inspectAccess(ctx, sess)
	if err != nil {
		return false, err
	}
	sess.Role = info.Role
	if !info.Authorized {
		return false, b.onboardingCard(ctx, sess, info)
	}
	return true, nil
}

func (b *Bot) requireAdmin(ctx context.Context, sess *session) (bool, error) {
	role, err := b.ctrl.Role(ctx, sess.Actor)
	if err != nil || role != control.RoleAdmin {
		return false, b.reply(ctx, sess.ChatID, "🔒 需要管理员权限")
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
		return b.replyHint(ctx, sess.ChatID, "📭 输入为空")
	}
	b.sendTyping(sess.ChatID, sess.ThreadID, "typing")
	keepExplicitBackends := sess.BackendsModified && sess.Input == nil && sess.DraftID == "" && sess.TaskID == ""
	b.resetChoice(sess)
	if !keepExplicitBackends {
		sess.Backends = nil
	}
	sess.ConfirmMode = false
	sess.Input = &req
	sess.DraftID = ""
	sess.Revision = 0
	sess.TaskID = ""
	return b.previewAndReply(ctx, sess)
}

// resetChoice forgets the selection screen so a new input starts from the
// control defaults.

func (b *Bot) resetChoice(sess *session) {
	sess.Params.Diagnostic, sess.Params.DiagnosticRevision = "", ""
	sess.RetestTaskID = ""
	sess.Offered, sess.Items, sess.ItemsKnown, sess.ItemsModified, sess.BackendsModified, sess.PickMulti, sess.BackendPage, sess.PickPresetKind, sess.PickPresetID, sess.PickPresetName, sess.PendingThread, sess.previewed = nil, nil, false, false, false, false, 0, "", "", "", 0, previewKey{}
}

func (b *Bot) handleDocument(ctx context.Context, sess *session, doc *Document) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	if doc.FileSize > 16<<20 {
		return b.replyHint(ctx, sess.ChatID, "❌ 文件超过 16 MiB")
	}
	b.sendTyping(sess.ChatID, sess.ThreadID, "typing")
	file, err := b.client.GetFile(ctx, doc.FileID)
	if err != nil {
		return b.sessionErrorCard(ctx, sess, err)
	}
	data, err := b.client.DownloadFile(ctx, file.FilePath)
	if err != nil {
		return b.sessionErrorCard(ctx, sess, err)
	}
	req := control.InputRequest{Kind: model.InputAuto, Value: string(data), FileName: doc.FileName}
	keepExplicitBackends := sess.BackendsModified && sess.Input == nil && sess.DraftID == "" && sess.TaskID == ""
	b.resetChoice(sess)
	if !keepExplicitBackends {
		sess.Backends = nil
	}
	sess.ConfirmMode = false
	sess.Input = &req
	sess.DraftID = ""
	sess.Revision = 0
	sess.TaskID = ""
	return b.previewAndReply(ctx, sess)
}

// currentKey is the preview input signature of the session.
func (sess *session) currentKey() previewKey {
	key := previewKey{
		Include:      strings.Join(sess.Filter.Include, ","),
		Exclude:      strings.Join(sess.Filter.Exclude, ","),
		IncludeRegex: strings.TrimSpace(sess.Filter.IncludeRegex),
		ExcludeRegex: strings.TrimSpace(sess.Filter.ExcludeRegex),
		Protocols:    strings.Join(sess.Filter.Protocols, ","),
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
	draftID, revision := sess.DraftID, sess.Revision
	if sess.TaskID != "" {
		// Never reuse an already-submitted draft; keep sess.DraftID/Revision
		// untouched until refreshPreview succeeds so duplicate confirm taps
		// still recognize the submitted task.
		draftID, revision = "", 0
	}
	pv, perr := b.ctrl.Preview(ctx, sess.Actor, control.PreviewRequest{
		Input: *sess.Input, Filter: sess.Filter, Items: sess.Items, Backends: sess.Backends, GroupID: sess.GroupID, Params: &sess.Params, PerNodeLimit: sess.PerNodeLimit, DraftID: draftID, Revision: revision, ContinuationID: sess.Launch,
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
	sess.TaskID = ""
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
			return b.noInputCard(ctx, sess)
		}
		return b.sessionErrorCard(ctx, sess, err)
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
	case "settings":
		if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
			return err
		}
		b.hydratePersonalPrefs(ctx, sess)
		return b.settingsCard(ctx, sess)
	case "config":
		if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
			return err
		}
		b.hydratePersonalPrefs(ctx, sess)
		return b.configCard(ctx, sess)
	case "help":
		return b.helpCard(ctx, sess)
	case "tasks":
		if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
			return err
		}
		return b.tasksCard(ctx, sess, 0)
	case "stop":
		if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
			return err
		}
		return b.stopTask(ctx, sess, args)
	case "link":
		return b.linkCard(ctx, sess, args)
	case "whoami":
		return b.whoamiCard(ctx, sess)
	case "cancel":
		if err := b.discardDraft(ctx, sess); err != nil {
			return b.sessionErrorCard(ctx, sess, err)
		}
		sess.Launch = ""
		sess.Input, sess.TaskID = nil, ""
		sess.DraftID = ""
		sess.Revision = 0
		sess.ConfirmMode = false
		sess.LastPreview = control.Preview{}
		sess.Filter, sess.Backends, sess.Params, sess.PerNodeLimit = model.Filter{}, nil, control.Params{}, nil
		b.resetChoice(sess)
		return b.reply(ctx, sess.ChatID, "🗑 已清除草稿")
	case "usage":
		if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
			return err
		}
		return b.usageCard(ctx, sess)
	case "filter":
		return b.handleFilter(ctx, sess, args)
	case "items":
		return b.handleItems(ctx, sess, args)
	case "backends":
		return b.handleBackends(ctx, sess, args)
	case "preset", "presets":
		return b.handlePreset(ctx, sess, args)
	case "style":
		return b.handleStyle(ctx, sess, args)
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
		return b.reply(ctx, sess.ChatID, trf(sess.lang, "❓ 未知命令 %s · %s 查看", hcode("/"+cmd), hcode("/help")))
	}
}

func (b *Bot) handleFilter(ctx context.Context, sess *session, args string) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	b.hydratePersonalPrefs(ctx, sess)
	l := sess.lang
	trimmed := strings.TrimSpace(args)
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return b.filterCard(ctx, sess)
	}
	action := strings.ToLower(fields[0])
	rest := strings.TrimSpace(strings.TrimPrefix(trimmed, fields[0]))
	values := parseList(fields[1:])
	next := sess.Filter
	switch action {
	case "include", "exclude":
		if len(values) == 0 {
			return b.commandHint(ctx, sess, "用法：/filter include|exclude 关键词1,关键词2", choice{lblFilter, "draft-options", ""})
		}
		if action == "include" {
			next.Include = values
		} else {
			next.Exclude = values
		}
	case "regex", "include_regex", "inc_regex":
		if rest == "" {
			return b.commandHint(ctx, sess, "用法：/filter regex 正则表达式（用 clear 清除）", choice{lblFilter, "draft-options", ""})
		}
		if strings.EqualFold(rest, "clear") || rest == "-" {
			next.IncludeRegex = ""
		} else {
			next.IncludeRegex = rest
		}
	case "exclude_regex", "exc_regex":
		if rest == "" {
			return b.commandHint(ctx, sess, "用法：/filter exclude_regex 正则表达式（用 clear 清除）", choice{lblFilter, "draft-options", ""})
		}
		if strings.EqualFold(rest, "clear") || rest == "-" {
			next.ExcludeRegex = ""
		} else {
			next.ExcludeRegex = rest
		}
	case "proto", "protocol", "protocols":
		if len(values) == 0 {
			return b.commandHint(ctx, sess, "用法：/filter proto vmess,vless,trojan（用 clear 清除）", choice{lblFilter, "draft-options", ""})
		}
		if len(values) == 1 && (strings.EqualFold(values[0], "clear") || strings.EqualFold(values[0], "all")) {
			next.Protocols = nil
		} else {
			protos := make([]string, 0, len(values))
			for _, v := range values {
				protos = append(protos, strings.ToLower(strings.TrimSpace(v)))
			}
			next.Protocols = protos
		}
	case "clear", "reset":
		next = model.Filter{}
	case "show":
		return b.filterCard(ctx, sess)
	default:
		return b.commandHint(ctx, sess, "用法：/filter include|exclude|regex|exclude_regex|proto|clear 条件", choice{lblFilter, "draft-options", ""})
	}
	if err := next.Validate(); err != nil {
		return b.commandHint(ctx, sess, trf(l, "❌ 筛选正则无效：%s", esc(err.Error())), choice{lblFilter, "draft-options", ""})
	}
	sess.Filter = next
	if sess.GroupID == "" {
		_ = b.updateUserPrefs(ctx, sess.Actor, func(p *control.UserPreferences) {
			p.LastFilter = next
		})
	}
	// Re-run the preview only when editing an active unsubmitted draft; after a
	// task has already been submitted, keep the filter card standalone without
	// reviving the old task's input as a new draft.
	if sess.Input == nil || sess.TaskID != "" {
		return b.filterCard(ctx, sess)
	}
	b.resetChoice(sess)
	preview, err := b.refreshPreview(ctx, sess)
	if err != nil {
		return b.sessionErrorCard(ctx, sess, err)
	}
	return b.previewCard(ctx, sess, preview, "")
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
	l := sess.lang
	fields := strings.Fields(args)
	switch strings.ToLower(firstField(fields)) {
	case "all":
		sess.Items, sess.ItemsKnown = nil, true
	case "none":
		sess.Items, sess.ItemsKnown = []string{}, true
	}
	if sess.Input != nil && sess.TaskID == "" {
		if err := b.ensureFresh(ctx, sess); err != nil {
			return b.sessionErrorCard(ctx, sess, err)
		}
	} else {
		cat, err := b.ctrl.LightCatalog(ctx, sess.Actor, sess.GroupID, catalogBackends(sess))
		if err != nil {
			return b.sessionErrorCard(ctx, sess, err)
		}
		sess.Offered = append([]model.TestItem(nil), cat.Items...)
		first := strings.ToLower(firstField(fields))
		if first != "all" && first != "none" {
			if sess.GroupID == "" {
				hydrateItemsFromCatalog(sess, cat)
				sess.Backends = filterKnownBackends(cat.DefaultBackendsPinned, cat.Backends)
			} else if !sess.ItemsKnown {
				sess.Items, sess.ItemsKnown = nil, true
			}
		}
	}
	syncItems := func() {
		if sess.GroupID != "" {
			return
		}
		chosen := slices.Clone(sess.Items)
		_ = b.updateUserPrefs(ctx, sess.Actor, func(p *control.UserPreferences) {
			p.DefaultRuleID = ""
			p.DefaultItems = chosen
			p.LastItems = chosen
		})
	}
	switch strings.ToLower(firstField(fields)) {
	case "all":
		syncItems()
		return b.reply(ctx, sess.ChatID, trf(l, "☑️ 已全选 %d 项", len(effectiveItems(sess))))
	case "none":
		syncItems()
		return b.reply(ctx, sess.ChatID, "☑️ 已清空检测项")
	case "":
		return b.itemsCategoryOverviewCard(ctx, sess)
	}
	tokens := parseList(fields)
	var selected []string
	seen := map[string]bool{}
	for _, token := range tokens {
		id, err := resolveItem(sess.Offered, token)
		if err != nil {
			return b.reply(ctx, sess.ChatID, trf(l, "❓ 未知检测项：%s", esc(token)))
		}
		item, _ := offeredItem(sess.Offered, id)
		if !item.Enabled {
			return b.reply(ctx, sess.ChatID, trf(l, "⛔ %s 当前不可用", esc(itemLabel(l, item))))
		}
		if !seen[id] {
			seen[id] = true
			selected = append(selected, id)
		}
	}
	sess.Items, sess.ItemsKnown = selected, true
	syncItems()
	var names []string
	for _, id := range selected {
		item, _ := offeredItem(sess.Offered, id)
		names = append(names, esc(itemLabel(l, item)))
	}
	return b.reply(ctx, sess.ChatID, trf(l, "☑️ 已选 %d 项：%s", len(selected), listJoin(l, names)))
}

func (b *Bot) handleBackends(ctx context.Context, sess *session, args string) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	l := sess.lang
	list, err := b.ctrl.ScopedBackends(ctx, sess.Actor, sess.GroupID)
	if err != nil {
		return b.sessionErrorCard(ctx, sess, err)
	}
	fields := strings.Fields(args)
	if len(fields) == 0 {
		return b.backendsCard(ctx, sess)
	}
	if len(fields) == 1 && (strings.EqualFold(fields[0], "auto") || strings.EqualFold(fields[0], "clear") || strings.EqualFold(fields[0], "reset")) {
		sess.Backends = nil
		if sess.GroupID == "" {
			_ = b.updateUserPrefs(ctx, sess.Actor, func(p *control.UserPreferences) {
				p.DefaultBackends = nil
				p.LastBackends = nil
			})
		}
		return b.reply(ctx, sess.ChatID, tr(l, "🖥 已设为每次手动选择后端"))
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
			return b.reply(ctx, sess.ChatID, trf(l, "❓ 未知后端：%s", esc(token)))
		}
		if !seen[id] {
			seen[id] = true
			selected = append(selected, id)
		}
	}
	if limit := b.maxBackends(ctx); len(selected) > limit {
		return b.reply(ctx, sess.ChatID, trf(l, "❌ 单次测试最多 %d 个后端，已指定 %d 个", limit, len(selected)))
	}
	sess.Backends = selected
	sess.BackendsModified = true
	if sess.GroupID == "" {
		chosen := slices.Clone(selected)
		_ = b.updateUserPrefs(ctx, sess.Actor, func(p *control.UserPreferences) {
			p.DefaultBackends = chosen
			p.LastBackends = chosen
		})
	}
	// Backend capability decides item availability; recompute the screen only
	// when editing an active unsubmitted draft.
	note := ""
	if sess.Input != nil && sess.TaskID == "" {
		if _, err := b.refreshPreview(ctx, sess); err != nil {
			b.sessionErrorCard(ctx, sess, err)
			b.resetChoice(sess)
		} else {
			note = b.availabilityNote(ctx, sess)
		}
	}
	var labels []string
	for _, b := range list {
		if slices.Contains(selected, b.ID) {
			labels = append(labels, esc(b.Name))
		}
	}
	return b.reply(ctx, sess.ChatID, trf(l, "🖥 已选后端：%s", listJoin(l, labels))+note)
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
	hasRemote := false
	allRemote := true
	for _, id := range sess.Backends {
		if kind[id] == model.BackendRemote {
			hasRemote = true
		} else {
			allRemote = false
		}
	}
	var unavailable []string
	for _, item := range sess.Offered {
		if !item.Enabled {
			unavailable = append(unavailable, esc(itemLabel(sess.lang, item)))
		}
	}
	if len(unavailable) == 0 {
		if allRemote && hasRemote {
			return "\n" + tr(sess.lang, "ℹ️ 远程后端的检测项可用性由远端实时决定")
		}
		return ""
	}
	if len(unavailable) > 8 {
		return "\n" + trf(sess.lang, "⚠️ %d 项不可用（当前后端不支持或缺少检测目标）", len(unavailable))
	}
	return "\n" + trf(sess.lang, "⚠️ 不可用：%s", listJoin(sess.lang, unavailable))
}

func (b *Bot) handleRun(ctx context.Context, sess *session) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	if sess.Input == nil && sess.DraftID != "" && sess.TaskID == "" {
		// A retest, rule or continuation draft has no input to preview
		// again, so /params changed after it cannot be applied; refuse
		// instead of silently running the previewed parameters.
		if !sameParams(sess.Params, sess.LastPreview.Params) || !samePerNodeLimit(sess.PerNodeLimit, sess.LastPreview.PerNodeLimit) {
			return b.reply(ctx, sess.ChatID, msgParamsAfterPreview)
		}
		return b.confirm(ctx, sess, sess.DraftID, sess.Revision)
	}
	if sess.Input == nil {
		return b.noInputCard(ctx, sess)
	}
	if len(effectiveItems(sess)) == 0 {
		return b.reply(ctx, sess.ChatID, "☑️ 当前没有可用检测项")
	}
	if !sess.matchesPreview() {
		if _, err := b.refreshPreview(ctx, sess); err != nil {
			return b.sessionErrorCard(ctx, sess, err)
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
	view, err := b.ctrl.StatusView(ctx, sess.Actor, taskID)
	if err != nil {
		return b.sessionErrorCard(ctx, sess, err)
	}
	return b.taskView(ctx, sess, view)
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
		page := atoi(parts[1])
		sess.ActivePageTask = taskID
		sess.ActivePage = page
		if err := b.sendSinglePage(ctx, sess, taskID, page); err != nil {
			return b.sessionErrorCard(ctx, sess, err)
		}
		return nil
	}
	if err := b.DeliverReport(ctx, sess.Actor, sess.ChatID, taskID); err != nil {
		return b.sessionErrorCard(ctx, sess, err)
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
	b.hydratePersonalPrefs(ctx, sess)
	fields := strings.Fields(args)
	if len(fields) == 0 {
		return b.paramsCard(ctx, sess)
	}
	// The selected backends (or current preferred online backends in standalone
	// sessions) decide the effective duration default and limit; the session's
	// selection is left untouched.
	targetBackends := catalogBackends(sess)
	if isStandaloneSession(sess) {
		if cat, catErr := b.ctrl.LightCatalog(ctx, sess.Actor, sess.GroupID, nil); catErr == nil && len(cat.DefaultBackends) > 0 {
			targetBackends = cat.DefaultBackends
		}
	}
	speed, err := b.ctrl.ScopedSpeed(ctx, sess.Actor, sess.GroupID, targetBackends)
	if err != nil {
		return b.sessionErrorCard(ctx, sess, err)
	}
	maxConc, concOwner := b.maxConcurrencyFor(ctx, sess.Actor, sess.GroupID, targetBackends)
	next := sess.Params
	var nextLimit *model.PayloadBytes
	if sess.PerNodeLimit != nil {
		cp := *sess.PerNodeLimit
		nextLimit = &cp
	}
	for _, field := range fields {
		if strings.EqualFold(field, "reset") {
			next = control.Params{}
			nextLimit = nil
			continue
		}
		key, value, ok := strings.Cut(field, "=")
		if !ok {
			return b.commandHint(ctx, sess, "用法：/params concurrency=8 latency=5 download=15 upload=15 dl_threads=4 ul_threads=4 timeout=90 single=5 limit_down=100 sort=latency_asc mode=parallel|pipeline|serial", choice{lblParams, "params", ""})
		}
		k := strings.ToLower(key)
		if k == "sort" || k == "sort_by" {
			v := strings.ToLower(strings.TrimSpace(value))
			if !model.ValidSortBy(v) {
				return b.commandHint(ctx, sess, trf(sess.lang, "❌ 不支持的排序方式：%s", esc(value)), choice{lblParams, "params", ""})
			}
			next.SortBy = v
			continue
		}
		if k == "mode" || k == "backend_mode" {
			if strings.EqualFold(strings.TrimSpace(value), "default") {
				next.BackendMode = ""
				continue
			}
			mode, valid := parseBackendModeValue(value)
			if !valid {
				return b.commandHint(ctx, sess, trf(sess.lang, "❌ 不支持的多后端调度模式：%s（支持 parallel/pipeline/serial）", esc(value)), choice{lblParams, "params", ""})
			}
			next.BackendMode = mode
			continue
		}
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 {
			return b.commandHint(ctx, sess, trf(sess.lang, "❌ 参数须为非负整数：%s", esc(field)), choice{lblParams, "params", ""})
		}
		switch k {
		case "latency", "samples":
			next.LatencySamples = n
		case "download":
			if limit := speed.Combined.MaxDownloadSeconds; limit > 0 && n > limit {
				return b.commandHint(ctx, sess, esc(speedLimitText(sess.lang, "download", limit, speed, func(e control.SpeedEffective) int { return e.MaxDownloadSeconds })), choice{lblParams, "params", ""})
			}
			next.DownloadSeconds = n
		case "upload":
			if limit := speed.Combined.MaxUploadSeconds; limit > 0 && n > limit {
				return b.commandHint(ctx, sess, esc(speedLimitText(sess.lang, "upload", limit, speed, func(e control.SpeedEffective) int { return e.MaxUploadSeconds })), choice{lblParams, "params", ""})
			}
			next.UploadSeconds = n
		case "dl_threads", "dthreads", "download_threads":
			if limit := speed.Combined.MaxDownloadThreads; limit > 0 && n > limit {
				return b.commandHint(ctx, sess, esc(threadLimitText(sess.lang, "download", limit, speed, func(e control.SpeedEffective) int { return e.MaxDownloadThreads })), choice{lblParams, "params", ""})
			}
			if n > engine.MaxSpeedThreads {
				return b.commandHint(ctx, sess, trf(sess.lang, "🧵 下载线程不能超过 %d", engine.MaxSpeedThreads), choice{lblParams, "params", ""})
			}
			next.DownloadThreads = n
		case "ul_threads", "uthreads", "upload_threads":
			if limit := speed.Combined.MaxUploadThreads; limit > 0 && n > limit {
				return b.commandHint(ctx, sess, esc(threadLimitText(sess.lang, "upload", limit, speed, func(e control.SpeedEffective) int { return e.MaxUploadThreads })), choice{lblParams, "params", ""})
			}
			if n > engine.MaxSpeedThreads {
				return b.commandHint(ctx, sess, trf(sess.lang, "🧵 上传线程不能超过 %d", engine.MaxSpeedThreads), choice{lblParams, "params", ""})
			}
			next.UploadThreads = n
		case "concurrency", "conc":
			if maxConc > 0 && n > maxConc {
				return b.commandHint(ctx, sess, concurrencyExceededText(sess.lang, control.ConcurrencyLimitExceeded{
					BackendName: concOwner, Requested: n, MaxConcurrency: maxConc,
				}), choice{lblParams, "params", ""})
			}
			next.Concurrency = n
		case "timeout":
			if n != 0 && (n < 5 || n > 300) {
				return b.commandHint(ctx, sess, "❌ 总超时须为 5–300 秒（0 为默认）", choice{lblParams, "params", ""})
			}
			next.TimeoutSeconds = n
		case "single":
			if n != 0 && (n < 1 || n > 60) {
				return b.commandHint(ctx, sess, "❌ 单项超时须为 1–60 秒（0 为默认）", choice{lblParams, "params", ""})
			}
			next.SingleTimeoutSeconds = n
		case "script":
			next.ScriptTimeoutSeconds = n
		case "limit_down", "node_down":
			if nextLimit == nil {
				nextLimit = &model.PayloadBytes{}
			}
			nextLimit.DownloadBytes = int64(n) << 20
		case "limit_up", "node_up":
			if nextLimit == nil {
				nextLimit = &model.PayloadBytes{}
			}
			nextLimit.UploadBytes = int64(n) << 20
		case "reset":
			next = control.Params{}
			nextLimit = nil
		default:
			return b.commandHint(ctx, sess, trf(sess.lang, "❓ 未知参数：%s", esc(key)), choice{lblParams, "params", ""})
		}
	}
	if nextLimit != nil && nextLimit.DownloadBytes == 0 && nextLimit.UploadBytes == 0 {
		nextLimit = nil
	}
	sess.Params = next
	sess.PerNodeLimit = nextLimit
	b.persistSessionParams(ctx, sess)
	return b.paramsCard(ctx, sess)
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
		return b.reply(ctx, sess.ChatID, esc(err.Error()))
	}
	if err := b.ensureFresh(ctx, sess); err != nil {
		return b.sessionErrorCard(ctx, sess, err)
	}
	items := effectiveItems(sess)
	if len(items) == 0 {
		return b.reply(ctx, sess.ChatID, "☑️ 没有可用检测项，无法保存")
	}
	params := sess.Params
	rule, err := b.ctrl.SaveRule(ctx, sess.Actor, control.RuleInput{
		GroupID: sess.GroupID, Name: name, Filter: sess.Filter, Items: items,
		Backends: backends, Params: &params, PerNodeLimit: sess.PerNodeLimit,
	})
	if err != nil {
		return b.sessionErrorCard(ctx, sess, err)
	}
	return b.reply(ctx, sess.ChatID, trf(sess.lang, "💾 已保存规则：%s", esc(rule.Name)))
}

func (b *Bot) handleRuleRun(ctx context.Context, sess *session, args string) error {
	if ok, err := b.requireUser(ctx, sess); !ok || err != nil {
		return err
	}
	ruleID := strings.TrimSpace(args)
	if ruleID == "" {
		return b.reply(ctx, sess.ChatID, "用法：/rule_run 规则ID")
	}
	if sess.Input == nil {
		return b.noInputCard(ctx, sess)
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
		return b.reply(ctx, sess.ChatID, "用法：/grant 用户ID · /revoke 用户ID")
	}
	if grant {
		if _, err := b.ctrl.Role(ctx, userID); err != nil {
			if !control.IsCode(err, control.CodeUnauthorized) {
				return b.sessionErrorCard(ctx, sess, err)
			}
			if _, err := b.ctrl.CreateUser(ctx, sess.Actor, control.UserInput{ID: userID, Name: userID}); err != nil {
				return b.sessionErrorCard(ctx, sess, err)
			}
		}
		user, err := b.ctrl.Grant(ctx, sess.Actor, userID)
		if err != nil {
			return b.sessionErrorCard(ctx, sess, err)
		}
		return b.reply(ctx, sess.ChatID, trf(sess.lang, "✅ 已授权用户 %s · %s", esc(user.ID), esc(user.Role)))
	}
	user, err := b.ctrl.Revoke(ctx, sess.Actor, userID)
	if err != nil {
		return b.sessionErrorCard(ctx, sess, err)
	}
	return b.reply(ctx, sess.ChatID, trf(sess.lang, "⏹ 已撤销用户 %s 的测试权限", esc(user.ID)))
}

func (b *Bot) handleBackendAdd(ctx context.Context, sess *session, args string) error {
	if ok, err := b.requireAdmin(ctx, sess); !ok || err != nil {
		return err
	}
	fields := splitArgs(args)
	if len(fields) == 0 {
		return b.reply(ctx, sess.ChatID, esc(backendAddUsage))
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
			return b.reply(ctx, sess.ChatID, trf(sess.lang, "❓ 未知目标类型：%s", esc(key)))
		}
		if targetErr != nil {
			return b.reply(ctx, sess.ChatID, esc(targetErr.Error()))
		}
		raw = append(raw, target)
	}
	input.Targets, err = buildTargets(raw)
	if err != nil {
		return b.reply(ctx, sess.ChatID, esc(err.Error()))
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
			return b.reply(ctx, sess.ChatID, "后端类型须为 local 或 remote")
		}
	}
	if input.Kind == model.BackendRemote {
		if len(positional) < 3 {
			return b.reply(ctx, sess.ChatID, "用法：/backend_add ID 名称 remote http://host:port")
		}
		input.Address = positional[2]
	}
	if problems := engine.ValidateTargets(input.Targets); len(problems) > 0 {
		details := make([]string, 0, len(problems))
		for _, problem := range problems {
			details = append(details, esc(importer.Redact(problem.Error())))
		}
		return b.reply(ctx, sess.ChatID, trf(sess.lang, "❌ 目标配置无效：%s", strings.Join(details, "；")))
	}
	backend, err := b.ctrl.RegisterBackend(ctx, sess.Actor, input)
	if err != nil {
		return b.sessionErrorCard(ctx, sess, err)
	}
	msg := trf(sess.lang, "✅ 后端 %s 已注册：%s · %s · %s · 目标 %d",
		hcode(backend.ID), esc(backend.Name), backend.Kind, backend.State, len(backend.Targets))
	if sess.Input != nil && sess.TaskID == "" {
		// Target availability decides which items are offered; refresh the
		// selection screen so /items and /run use the new capability.
		b.resetChoice(sess)
		if _, err := b.refreshPreview(ctx, sess); err != nil {
			msg += "\n" + tr(sess.lang, "⚠️ 预览刷新失败，请发送 /preview")
		} else {
			msg += "\n" + tr(sess.lang, "☑️ 检测项已按新后端刷新")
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
		return b.reply(ctx, sess.ChatID, trf(sess.lang, "❓ 未知后端状态：%s", esc(fields[1])))
	}
	view, err := b.ctrl.Heartbeat(ctx, sess.Actor, fields[0], state, nil)
	if err != nil {
		return b.sessionErrorCard(ctx, sess, err)
	}
	return b.reply(ctx, sess.ChatID, trf(sess.lang, "%s 后端 %s 状态：%s", backendDot(view.State), esc(view.ID), view.State))
}

func (b *Bot) handleScripts(ctx context.Context, sess *session) error {
	if ok, err := b.requireAdmin(ctx, sess); !ok || err != nil {
		return err
	}
	scripts, err := b.ctrl.Scripts(ctx, sess.Actor)
	if err != nil {
		return b.sessionErrorCard(ctx, sess, err)
	}
	if len(scripts) == 0 {
		return b.reply(ctx, sess.ChatID, "🧩 尚无检测脚本")
	}
	lines := []string{hb(tr(sess.lang, "🧩 检测脚本"))}
	for _, script := range scripts {
		dot := "⚪"
		if script.Enabled {
			dot = "🟢"
		}
		lines = append(lines, fmt.Sprintf("%s %s %s · v%s · %s", dot, hcode(script.ID), esc(script.Name), esc(script.Version), hcode(script.ItemID)))
	}
	return b.reply(ctx, sess.ChatID, strings.Join(lines, "\n"))
}

func (b *Bot) handleScriptToggle(ctx context.Context, sess *session, args string, enabled bool) error {
	if ok, err := b.requireAdmin(ctx, sess); !ok || err != nil {
		return err
	}
	scriptID := strings.TrimSpace(args)
	if scriptID == "" {
		return b.reply(ctx, sess.ChatID, "用法：/script_enable 脚本ID · /script_disable 脚本ID")
	}
	script, err := b.ctrl.SetScriptEnabled(ctx, sess.Actor, scriptID, enabled)
	if err != nil {
		return b.sessionErrorCard(ctx, sess, err)
	}
	if script.Enabled {
		return b.reply(ctx, sess.ChatID, trf(sess.lang, "🟢 脚本 %s 已启用", esc(script.ID)))
	}
	return b.reply(ctx, sess.ChatID, trf(sess.lang, "⚪ 脚本 %s 已停用", esc(script.ID)))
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
	return b.deliverReportPages(ctx, actor, chatID, 0, result)
}

// ---------------------------------------------------------------------------
// helpers

// msgNoInput asks for the first input of a draft.
const msgNoInput = "📭 请先发送订阅链接、节点链接或配置文件"

// msgParamsAfterPreview refuses /run of a draft without input (retest, rule,
// continuation) whose parameters were changed after its preview.
const msgParamsAfterPreview = "⚠️ 预览后修改了参数，此预览无法采用新参数。请用 /params 改回预览中的参数后再 /run，或重新发送订阅以新参数预览"

// reply sends plain text to a chat. Catalog phrases are translated to the
// language remembered for that chat; composed text passes through unchanged.
func (b *Bot) reply(ctx context.Context, chatID int64, text string) error {
	_, err := b.client.SendMessage(ctx, chatID, tr(b.langOf(ctx, chatID), text))
	return err
}

func localizeControlError(l lang, reqErr *control.RequestError) string {
	text := strings.TrimSpace(reqErr.Message)
	lower := strings.ToLower(text)
	quota, isQuota := reqErr.Details.(control.QuotaExceeded)
	speed, isSpeed := reqErr.Details.(control.SpeedLimitExceeded)
	conc, isConc := reqErr.Details.(control.ConcurrencyLimitExceeded)
	tooMany, isTooMany := reqErr.Details.(control.TooManyBackends)
	var out string
	switch {
	case reqErr.Code == control.CodeQuotaExceeded && isQuota:
		out = quotaExceededText(l, quota)
	case reqErr.Code == control.CodeRateLimited:
		out = rateLimitedText(l, reqErr)
	case reqErr.Code == control.CodeInvalid && isSpeed:
		out = speedExceededText(l, speed)
	case reqErr.Code == control.CodeInvalid && isConc:
		out = concurrencyExceededText(l, conc)
	case reqErr.Code == control.CodeInvalid && isTooMany:
		out = trf(l, "❌ 单次测试最多 %d 个后端，已指定 %d 个", tooMany.MaxBackends, tooMany.Requested)
	case lower == "backend is not available":
		out = tr(l, "🚫 所选后端不可用")
	case lower == "at least one backend is required":
		out = tr(l, "🖥 请先选择至少一个在线执行后端")
	case lower == "account already bound to telegram":
		out = tr(l, "🔗 目标网页账号已绑定 Telegram，请先在网页端解绑后再试")
	case lower == "telegram identity already bound to another account":
		out = tr(l, "🔗 当前 Telegram 账号已绑定其他网页账号，请先解绑后再试")
	case lower == "account roles conflict":
		out = tr(l, "🚫 账号角色冲突，无法合并不同权限的账号")
	case lower == "binding challenge expired or belongs to another user":
		out = tr(l, "❌ 绑定码无效或已过期，请在网页重新发起")
	case lower == "binding requires both confirmations":
		out = tr(l, "❌ 绑定尚未完成双方确认，请在网页重新发起")
	case lower == "independent account required":
		out = tr(l, "🚫 仅独立网页账号支持发起绑定")
	case lower == "insufficient remaining quota for this scope":
		out = tr(l, "💳 额度不足，可减少节点或改做轻量检查")
	case lower == "backend is outside group allocation":
		out = tr(l, "🚫 所选后端不在本群可用范围内")
	case lower == "no failed nodes to retest":
		out = tr(l, "ℹ️ 原任务没有需要复测的失败节点")
	case lower == "group report details are restricted":
		out = tr(l, "🚫 本群策略限制查看详细报告")
	case lower == "no authorized entry":
		out = tr(l, "🚫 当前测速后端尚未配置授权入口 IP 白名单，无法执行路由诊断（MTR / Traceroute）。请联系管理员在测速后端设置中添加入口 IP。")
	case lower == "entry not authorized for diagnostics":
		out = tr(l, "🚫 所选节点的入口地址未在当前后端的授权入口 IP 白名单中，无法执行路由诊断。请筛选已授权节点，或联系管理员在测速后端设置中添加对应入口 IP。")
	case lower == "entry could not be confirmed":
		out = tr(l, "🚫 无法确认所选节点的入口 IP（域名解析失败或无法校验），无法执行路由诊断。")
	case lower == "diagnostic unavailable or node limit exceeded":
		out = tr(l, "⚠️ 当前诊断不可用，或所选节点数超过了后端诊断上限，请减少节点后重试")
	case lower == "diagnostics unavailable on selected backend":
		out = tr(l, "⚠️ 所选测速后端未开启或不支持高级诊断")
	case lower == "select download or upload for loaded latency":
		out = tr(l, "⚠️ 负载延迟测试需要同时选择下载或上传测速")
	case lower == "exit probe unavailable":
		out = tr(l, "⚠️ 当前测速后端未配置可用的出口探针或目标，无法执行出口段诊断")
	case lower == "entry mtr unavailable":
		out = tr(l, "⚠️ 当前测速后端的入口段 MTR 不可用，请检查运行环境或探测协议设置")
	case lower == "diagnostic settings changed; refresh and confirm again":
		out = tr(l, "🔄 后端诊断配置已变更，请刷新后重新预览并确认")
	case reqErr.Code == control.CodeItemDisabled:
		if _, ok := reqErr.Details.(exclusivePresetUnavailable); ok && reqErr.Message != "" {
			return esc(tr(l, reqErr.Message))
		}
		labels := localizeItemIDs(l, unavailableItemIDsFromError(reqErr), nil)
		if len(labels) > 0 {
			return trf(l, "⚠️ 当前所选后端不支持以下检测项：%s\n请切换后端或调整检测项目。", esc(listPreview(l, labels, 4)))
		}
		return tr(l, "⚠️ 当前所选后端不支持所选检测项\n请切换后端或调整检测项目。")
	case reqErr.Code == control.CodeBackendOffline:
		out = tr(l, "🔴 当前没有可用的在线后端")
	case reqErr.Code == control.CodeUnauthorized:
		out = tr(l, "🔒 账号尚未开通或登录状态已失效，请发送 /start 查看绑定与开通方式")
	case reqErr.Code == control.CodeNotFound:
		out = tr(l, "🔍 记录已不可用 · /tasks 查看其他任务")
	case reqErr.Code == control.CodeForbidden:
		out = tr(l, "🚫 当前账号无权执行此操作")
	case reqErr.Code == control.CodeConflict:
		out = tr(l, "🔄 条件已变更，请打开最新预览")
	case !strings.ContainsFunc(text, func(r rune) bool { return r >= '一' && r <= '鿿' }):
		out = tr(l, "❌ 操作未完成，请重试")
	default:
		out = "❌ " + esc(tr(l, text))
	}
	if details, ok := reqErr.Details.([]string); ok && len(details) > 0 {
		out += "\n" + listJoin(l, summarizeRestrictions(l, details))
	}
	return out
}

// replyControlError answers a control error in a chat without a draft
// session; its next-step buttons act on the personal session. Errors raised
// while handling a session use sessionErrorCard instead.
func (b *Bot) replyControlError(ctx context.Context, chatID int64, err error) error {
	l := b.langOf(ctx, chatID)
	var reqErr *control.RequestError
	if errors.As(err, &reqErr) {
		return b.noticeCard(ctx, chatID, localizeControlError(l, reqErr), errorNextSteps(reqErr)...)
	}
	return b.noticeCard(ctx, chatID, tr(l, toastRetryLater), navRow(homeChoice()))
}

// sessionErrorCard answers a control error raised while handling session s.
// The next-step buttons are registered on s's own slot, so they open the
// usage, backends or parameters of the scope and draft that failed (a group
// or launch draft rather than the personal session). Inside an active draft
// the home button becomes the way back to that draft.
func (b *Bot) sessionErrorCard(ctx context.Context, s *session, err error) error {
	l := s.lang
	if l == "" {
		l = b.langOf(ctx, s.ChatID)
	}
	var reqErr *control.RequestError
	text := tr(l, toastRetryLater)
	rows := [][]choice{navRow(homeChoice())}
	if errors.As(err, &reqErr) {
		text = localizeControlError(l, reqErr)
		rows = errorNextSteps(reqErr)
	}
	if hasActiveDraft(s) {
		backLabel, backCmd := backCommandFor(s)
		for _, row := range rows {
			for i, c := range row {
				if c.label == lblHome && c.command == "home" {
					row[i] = choice{backLabel, backCmd, ""}
				}
			}
		}
	}
	return b.sessionNoticeCard(ctx, s, text, rows...)
}

// sessionNoticeCard sends an already localized notice with next-step
// buttons registered on s's own slot. Group chats and sessions without an
// actor get the plain text.
func (b *Bot) sessionNoticeCard(ctx context.Context, s *session, text string, rows ...[]choice) error {
	l := s.lang
	if l == "" {
		l = b.langOf(ctx, s.ChatID)
	}
	if s.ChatID <= 0 || s.Actor == "" {
		_, sendErr := b.client.SendMessage(ctx, s.ChatID, text)
		return sendErr
	}
	// Version 0: the buttons recheck the session when tapped, so they stay
	// usable whether or not the caller saves the session afterwards.
	ks := *s
	ks.Version = 0
	ks.lang = l
	keys, kErr := b.keys(ctx, &ks, rows)
	if kErr != nil {
		_, sendErr := b.client.SendMessage(ctx, s.ChatID, text)
		return sendErr
	}
	_, sendErr := b.client.sendCard(ctx, s.ChatID, s.ThreadID, text, keys)
	return sendErr
}

// errorNextSteps are the buttons of an error card: the place where the user
// can resolve the problem, then home.
func errorNextSteps(e *control.RequestError) [][]choice {
	lower := strings.ToLower(strings.TrimSpace(e.Message))
	_, isSpeed := e.Details.(control.SpeedLimitExceeded)
	_, isConc := e.Details.(control.ConcurrencyLimitExceeded)
	_, isTooMany := e.Details.(control.TooManyBackends)
	switch {
	case e.Code == control.CodeQuotaExceeded || lower == "insufficient remaining quota for this scope":
		return [][]choice{{{lblAccount, "usage", ""}, homeChoice()}}
	case e.Code == control.CodeItemDisabled:
		return [][]choice{
			{{lblSwitchBackend, "backends", ""}, {lblItems, "items", ""}},
			navRow(homeChoice()),
		}
	case e.Code == control.CodeBackendOffline || isTooMany || lower == "backend is not available" || lower == "backend is outside group allocation" || lower == "at least one backend is required":
		return [][]choice{{{lblBackends, "backends", ""}, homeChoice()}}
	case isSpeed || isConc:
		return [][]choice{{{lblParams, "params", ""}, homeChoice()}}
	case e.Code == control.CodeNotFound:
		return [][]choice{{{lblTasks, "history", ""}}}
	case e.Code == control.CodeUnauthorized:
		return [][]choice{{{lblRefreshState, "home", ""}}}
	default:
		return [][]choice{navRow(homeChoice())}
	}
}

// noticeCard sends an already localized notice with next-step buttons to a
// private chat. Group chats and unknown users get the plain text.
func (b *Bot) noticeCard(ctx context.Context, chatID int64, text string, rows ...[]choice) error {
	if chatID > 0 && len(rows) > 0 {
		if actor, err := b.ctrl.ResolveTelegram(ctx, strconv.FormatInt(chatID, 10)); err == nil {
			s := &session{Actor: actor, TGID: chatID, ChatID: chatID, Key: "personal", lang: b.langOf(ctx, chatID)}
			if keys, err := b.keys(ctx, s, rows); err == nil {
				_, err = b.client.sendCard(ctx, chatID, 0, text, keys)
				return err
			}
		}
	}
	_, err := b.client.SendMessage(ctx, chatID, text)
	return err
}

// noInputCard answers a command that needs a draft input (/preview, /run,
// a confirmation without a draft) when none was sent yet.
func (b *Bot) noInputCard(ctx context.Context, s *session) error {
	return b.sessionNoticeCard(ctx, s, tr(b.sessionLang(ctx, s), msgNoInput), []choice{{lblHelp, "help", ""}, homeChoice()})
}

// noVisibleBackendCard answers a launch in a scope without any backend the
// user can see (none registered, or all hidden). Nothing on the draft can fix
// it, so the card leads to the account and usage, the help and home.
func (b *Bot) noVisibleBackendCard(ctx context.Context, s *session) error {
	l := b.sessionLang(ctx, s)
	text := tr(l, "🔴 当前没有可用的在线后端") + "\n" + tr(l, "请联系管理员注册或开通执行后端，可在账号与用量中查看当前权限。")
	return b.sessionNoticeCard(ctx, s, text, []choice{{lblAccount, "usage", ""}, {lblHelp, "help", ""}}, navRow(homeChoice()))
}

// commandHint answers a command usage or value error with the card where the
// setting can be changed and the help.
func (b *Bot) commandHint(ctx context.Context, s *session, text string, next choice) error {
	return b.sessionNoticeCard(ctx, s, tr(b.sessionLang(ctx, s), text), []choice{next, {lblHelp, "help", ""}})
}

func (b *Bot) sessionLang(ctx context.Context, s *session) lang {
	if s.lang != "" {
		return s.lang
	}
	return b.langOf(ctx, s.ChatID)
}

// replyHint answers a private input problem (empty input, file too large,
// unsupported format) with a link to the help card.
func (b *Bot) replyHint(ctx context.Context, chatID int64, text string) error {
	return b.noticeCard(ctx, chatID, tr(b.langOf(ctx, chatID), text), []choice{{lblHelp, "help", ""}})
}

func (b *Bot) replySessionControlError(ctx context.Context, s *session, err error) error {
	var reqErr *control.RequestError
	if errors.As(err, &reqErr) && s.GroupID == "" && (reqErr.Code == control.CodeUnauthorized || reqErr.Code == control.CodeForbidden) {
		if info, iErr := b.inspectAccess(ctx, s); iErr == nil && !info.Authorized {
			return b.onboardingCard(ctx, s, info)
		}
	}
	return b.sessionErrorCard(ctx, s, err)
}

func (b *Bot) statusLine(ctx context.Context, sess *session) string {
	info, err := b.inspectAccess(ctx, sess)
	if err != nil {
		idCode := hcode(strconv.FormatInt(sess.TGID, 10))
		return tr(sess.lang, "🔒 尚未开通个人测试") + "\n" + trf(sess.lang, "用户 ID：%s", idCode)
	}
	return formatWhoami(sess.lang, info)
}

// ensureBackends returns the session's backend selection, limited to the
// backends the user may see and to the instance limit per test. Without a
// selection it picks one backend: the first remembered one that is online,
// otherwise the first online one, otherwise the first visible one.
func (b *Bot) ensureBackends(ctx context.Context, sess *session) ([]string, error) {
	return b.selectBackends(ctx, sess, false)
}

// selectBackends is ensureBackends; with collect the clamp note is kept in
// sess.notes for the progress card of a direct launch instead of being sent.
// It honors R1: when >=2 online backends exist without a pinned default, it
// never silently picks one.
func (b *Bot) selectBackends(ctx context.Context, sess *session, collect bool) ([]string, error) {
	list, err := b.ctrl.ScopedBackends(ctx, sess.Actor, sess.GroupID)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errors.New(tr(sess.lang, "🖥 尚未注册测试后端"))
	}
	if kept, note := clampBackends(sess.lang, sess.Backends, list, b.maxBackends(ctx)); len(kept) > 0 {
		if note != "" && collect {
			sess.notes = append(sess.notes, note)
		} else if note != "" {
			// Shown once: the session keeps the cut selection.
			_, _ = b.client.SendMessage(ctx, sess.ChatID, note)
		}
		sess.Backends = kept
		return append([]string(nil), kept...), nil
	}
	if cat, catErr := b.ctrl.LightCatalog(ctx, sess.Actor, sess.GroupID, nil); catErr == nil {
		if len(cat.DefaultBackends) > 0 {
			sess.Backends = slices.Clone(cat.DefaultBackends)
			return slices.Clone(cat.DefaultBackends), nil
		}
		if cat.BackendSelectionMode == control.BackendSelectionManualRequired {
			sess.Backends = nil
			return nil, nil
		}
	}
	// Only 0 online backends remain (all offline): keep deterministic fallback for preview diagnostics.
	sess.Backends = []string{list[0].ID}
	return []string{list[0].ID}, nil
}

// maxBackends is the instance limit of backends one test may select.
func (b *Bot) maxBackends(ctx context.Context) int {
	settings, err := b.ctrl.LoadTaskSettings(ctx)
	if err != nil || settings.MaxBackends < 1 {
		return control.DefaultMaxBackends
	}
	return settings.MaxBackends
}

func (b *Bot) taskArg(sess *session, args string) (string, string) {
	if fields := strings.Fields(args); len(fields) > 0 {
		return fields[0], ""
	}
	if sess.TaskID != "" {
		return sess.TaskID, ""
	}
	return "", "📋 发送 /tasks 选择任务"
}

// splitCommand returns the lower-case command and its arguments. A bot
// mention and a koipy style "?query" are removed from the command.
func splitCommand(text string) (string, string) {
	cmd, _, _, args := splitCommandQuery(text)
	return cmd, args
}

// splitArgs splits whitespace-separated CLI tokens while keeping quoted segments
// (such as header="X-A: b") together and stripping outer quotes.
func splitArgs(s string) []string {
	var out []string
	var cur strings.Builder
	var quote rune
	inToken := false
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
			inToken = true
		case r == ' ' || r == '\t' || r == '\n' || r == '\r':
			if inToken {
				out = append(out, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteRune(r)
			inToken = true
		}
	}
	if inToken {
		out = append(out, cur.String())
	}
	return out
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
