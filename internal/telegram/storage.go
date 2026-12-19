package telegram

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/tideecho/tideecho/internal/control"
	"strconv"
	"strings"
	"time"
)

const launchLife = 24 * time.Hour

type launch struct {
	ID, Actor, GroupID, Task          string
	TGID, Chat, Thread, Card, Expires int64
}

const launchColumns = "id,actor,tgid,chat,thread,card,group_id,expires,task"

func ensureTableColumns(tx *sql.Tx, table string, cols [][2]string) error {
	rows, err := tx.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return err
	}
	existing := make(map[string]bool)
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull int
		var dflt sql.NullString
		var pk int
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		existing[name] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, col := range cols {
		if existing[col[0]] {
			continue
		}
		if _, err := tx.Exec("ALTER TABLE " + table + " ADD COLUMN " + col[0] + " " + col[1]); err != nil {
			return err
		}
	}
	return nil
}

func (b *Bot) openDelivery() error {
	if b.db == nil {
		return errors.New("telegram: control database unavailable")
	}
	tx, err := b.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS tg_launches(id TEXT PRIMARY KEY,actor TEXT NOT NULL,tgid INTEGER NOT NULL,chat INTEGER NOT NULL,thread INTEGER NOT NULL,card INTEGER NOT NULL,group_id TEXT NOT NULL,expires INTEGER NOT NULL,task TEXT NOT NULL DEFAULT '')`,
		`CREATE TABLE IF NOT EXISTS tg_preview_cards(launch TEXT PRIMARY KEY,chat INTEGER NOT NULL,card INTEGER NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS tg_group_sources(id TEXT PRIMARY KEY,chat INTEGER NOT NULL,command INTEGER NOT NULL,source INTEGER NOT NULL,input TEXT NOT NULL,expires INTEGER NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS tg_source_deletes(chat INTEGER NOT NULL,message INTEGER NOT NULL,submitter INTEGER NOT NULL,next INTEGER NOT NULL DEFAULT 0,warn INTEGER NOT NULL DEFAULT 1,PRIMARY KEY(chat,message))`,
		`CREATE INDEX IF NOT EXISTS tg_launch_task ON tg_launches(task)`,
		`CREATE TABLE IF NOT EXISTS tg_invites(id TEXT PRIMARY KEY, recipient INTEGER NOT NULL, expires INTEGER NOT NULL, claimed INTEGER NOT NULL DEFAULT 0)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS tg_launch_origin ON tg_launches(chat,thread,card) WHERE chat<0 AND card>0`,
		`CREATE TABLE IF NOT EXISTS tg_actions(id TEXT PRIMARY KEY,actor TEXT NOT NULL,tgid INTEGER NOT NULL,chat INTEGER NOT NULL,thread INTEGER NOT NULL,slot TEXT NOT NULL,version INTEGER NOT NULL,command TEXT NOT NULL,value TEXT NOT NULL,expires INTEGER NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS tg_sessions(actor TEXT NOT NULL,tgid INTEGER NOT NULL,slot TEXT NOT NULL,data TEXT NOT NULL,expires INTEGER NOT NULL,PRIMARY KEY(actor,tgid,slot))`,
		`CREATE TABLE IF NOT EXISTS tg_active(tgid INTEGER PRIMARY KEY,slot TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS tg_lang(tgid INTEGER PRIMARY KEY,lang TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS tg_lang_pref(tgid INTEGER PRIMARY KEY,lang TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS tg_delivery(task TEXT NOT NULL,actor TEXT NOT NULL,tgid INTEGER NOT NULL,chat INTEGER NOT NULL,thread INTEGER NOT NULL,card INTEGER NOT NULL,kind TEXT NOT NULL,state TEXT NOT NULL DEFAULT 'pending',last_text TEXT NOT NULL DEFAULT '',next INTEGER NOT NULL DEFAULT 0,reason TEXT NOT NULL DEFAULT '',PRIMARY KEY(task,chat,thread,kind))`,
		// Remove legacy auto-delete trigger so completed group invitation cards
		// stay in place and remain actionable for both sponsor and invitee.
		`DROP TRIGGER IF EXISTS tg_delete_delivered_invitation`,
		`CREATE TABLE IF NOT EXISTS tg_card_notes(task TEXT NOT NULL,chat INTEGER NOT NULL,thread INTEGER NOT NULL,kind TEXT NOT NULL,notes TEXT NOT NULL,PRIMARY KEY(task,chat,thread,kind))`,
		`CREATE TABLE IF NOT EXISTS tg_pages(task TEXT NOT NULL,chat INTEGER NOT NULL,page INTEGER NOT NULL,state TEXT NOT NULL,receipt INTEGER NOT NULL DEFAULT 0,next INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(task,chat,page))`,
		`CREATE INDEX IF NOT EXISTS tg_delivery_pending ON tg_delivery(next) WHERE state='pending'`,
		`CREATE INDEX IF NOT EXISTS tg_delivery_card ON tg_delivery(chat,card)`,
		`CREATE INDEX IF NOT EXISTS tg_group_sources_expiry ON tg_group_sources(expires)`,
		`CREATE INDEX IF NOT EXISTS tg_source_deletes_due ON tg_source_deletes(next)`,
	} {
		if _, err = tx.Exec(q); err != nil {
			return err
		}
	}
	if err = ensureTableColumns(tx, "tg_source_deletes", [][2]string{
		{"warn", "INTEGER NOT NULL DEFAULT 1"},
	}); err != nil {
		return err
	}
	// card and tgid let an expired staged input close its scope card and
	// report an undeletable source to the initiator.
	if err = ensureTableColumns(tx, "tg_group_sources", [][2]string{
		{"revision", "INTEGER NOT NULL DEFAULT 1"},
		{"card", "INTEGER NOT NULL DEFAULT 0"},
		{"tgid", "INTEGER NOT NULL DEFAULT 0"},
	}); err != nil {
		return err
	}
	if err = ensureTableColumns(tx, "tg_invites", [][2]string{
		{"sponsor_name", "TEXT NOT NULL DEFAULT ''"},
		{"recipient_name", "TEXT NOT NULL DEFAULT ''"},
		{"group_title", "TEXT NOT NULL DEFAULT ''"},
		{"claim_generation", "INTEGER NOT NULL DEFAULT 0"},
		{"draft_config", "TEXT NOT NULL DEFAULT ''"},
		{"claimed_by", "INTEGER NOT NULL DEFAULT 0"},
		{"claimed_name", "TEXT NOT NULL DEFAULT ''"},
		{"claim_expires", "INTEGER NOT NULL DEFAULT 0"},
		{"preset_kind", "TEXT NOT NULL DEFAULT ''"},
		{"preset_id", "TEXT NOT NULL DEFAULT ''"},
		{"preset_name", "TEXT NOT NULL DEFAULT ''"},
		{"allow_pick", "INTEGER NOT NULL DEFAULT 0"},
		{"backends", "TEXT NOT NULL DEFAULT '[]'"},
		{"items", "TEXT NOT NULL DEFAULT '[]'"},
		{"require_confirm", "INTEGER NOT NULL DEFAULT 0"},
		{"personal_group_report", "INTEGER NOT NULL DEFAULT 0"},
		{"state", "TEXT NOT NULL DEFAULT 'open'"},
		{"draft_id", "TEXT NOT NULL DEFAULT ''"},
		{"draft_rev", "INTEGER NOT NULL DEFAULT 0"},
		{"draft_nodes", "INTEGER NOT NULL DEFAULT 0"},
		{"task_id", "TEXT NOT NULL DEFAULT ''"},
		{"invitee_chat", "INTEGER NOT NULL DEFAULT 0"},
		{"card_synced_state", "TEXT NOT NULL DEFAULT ''"},
	}); err != nil {
		return err
	}
	if _, err = tx.Exec(`CREATE INDEX IF NOT EXISTS tg_invites_task ON tg_invites(task_id)`); err != nil {
		return err
	}
	if _, err = tx.Exec(`CREATE INDEX IF NOT EXISTS tg_invites_state_expiry ON tg_invites(state,expires)`); err != nil {
		return err
	}
	for _, q := range []string{
		`CREATE INDEX IF NOT EXISTS tg_actions_expires ON tg_actions(expires)`,
		`CREATE INDEX IF NOT EXISTS tg_actions_actor_slot ON tg_actions(actor,slot)`,
		`CREATE INDEX IF NOT EXISTS tg_sessions_expires ON tg_sessions(expires)`,
		`CREATE INDEX IF NOT EXISTS tg_sessions_tgid ON tg_sessions(tgid)`,
		`CREATE INDEX IF NOT EXISTS tg_active_slot ON tg_active(slot)`,
		`CREATE INDEX IF NOT EXISTS tg_launches_expires ON tg_launches(expires)`,
		`CREATE INDEX IF NOT EXISTS tg_invites_state_sync ON tg_invites(state,card_synced_state)`,
		`CREATE INDEX IF NOT EXISTS tg_invites_recipient_state ON tg_invites(recipient,state,claim_expires)`,
		`CREATE INDEX IF NOT EXISTS tg_delivery_task_actor ON tg_delivery(task,actor)`,
		`CREATE INDEX IF NOT EXISTS tg_delivery_task_kind ON tg_delivery(task,kind)`,
		`CREATE INDEX IF NOT EXISTS tg_preview_cards_chat_card ON tg_preview_cards(chat,card)`,
	} {
		if _, err = tx.Exec(q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (b *Bot) cleanup(ctx context.Context) error {
	// Both maps are read-through caches. Drop inactive users between sweeps.
	b.langs.Clear()
	b.langPrefs.Clear()
	b.pruneGroupNotices()
	b.pruneGroupDocCooldown()
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := b.now()
	if _, err = tx.ExecContext(ctx, "DELETE FROM tg_preview_cards WHERE launch NOT IN (SELECT id FROM tg_launches WHERE expires>=? AND task='')", now.Unix()); err != nil {
		return err
	}
	// Staged inputs normally close through expireGroupSources; rows it could
	// not close are dropped a day later.
	if _, err = tx.ExecContext(ctx, "DELETE FROM tg_group_sources WHERE expires<?", now.Add(-24*time.Hour).Unix()); err != nil {
		return err
	}
	// An expired deep link can still identify the group card of an ongoing task.
	for _, q := range []string{
		"DELETE FROM tg_actions WHERE expires<?",
		"DELETE FROM tg_sessions WHERE expires<?",
		"DELETE FROM tg_launches WHERE task IN ('','discarded') AND expires<?",
	} {
		if _, err = tx.ExecContext(ctx, q, now.Unix()); err != nil {
			return err
		}
	}
	// Retain completed invite records (task_id <> '') for invitee report closure
	// and keep expired/canceled invites for 24h so sponsor reissue remains valid.
	if _, err = tx.ExecContext(ctx, `DELETE FROM tg_invites WHERE task_id='' AND expires<?`, now.Add(-24*time.Hour).Unix()); err != nil {
		return err
	}
	return tx.Commit()
}
func (b *Bot) activeKey(ctx context.Context, tg int64) (string, error) {
	var k string
	err := b.db.QueryRowContext(ctx, "SELECT slot FROM tg_active WHERE tgid=?", tg).Scan(&k)
	if errors.Is(err, sql.ErrNoRows) {
		return "personal", nil
	}
	return k, err
}
func (b *Bot) loadSession(ctx context.Context, actor string, tg int64, k string) (*session, error) {
	if k == "" {
		k = "personal"
	}
	var raw []byte
	err := b.db.QueryRowContext(ctx, "SELECT data FROM tg_sessions WHERE actor=? AND tgid=? AND slot=? AND expires>?", actor, tg, k, b.now().Unix()).Scan(&raw)
	s := &session{TGID: tg, Actor: actor, ChatID: tg, Key: k, lang: b.langOf(ctx, tg)}
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(raw, s); err != nil {
		return nil, err
	}
	s.previewed = s.currentKey()
	return s, nil
}
func (b *Bot) saveSession(ctx context.Context, s *session, active bool) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO tg_sessions VALUES(?,?,?,?,?) ON CONFLICT(actor,tgid,slot) DO UPDATE SET data=excluded.data,expires=excluded.expires`, s.Actor, s.TGID, s.Key, string(raw), b.now().Add(launchLife).Unix()); err != nil {
		return err
	}
	if active {
		_, err = tx.ExecContext(ctx, `INSERT INTO tg_active VALUES(?,?) ON CONFLICT(tgid) DO UPDATE SET slot=excluded.slot`, s.TGID, s.Key)
		if err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (b *Bot) readLaunch(ctx context.Context, id string) (launch, error) {
	var l launch
	err := b.db.QueryRowContext(ctx, "SELECT "+launchColumns+" FROM tg_launches WHERE id=?", id).Scan(&l.ID, &l.Actor, &l.TGID, &l.Chat, &l.Thread, &l.Card, &l.GroupID, &l.Expires, &l.Task)
	return l, err
}
func (b *Bot) lookupLaunch(ctx context.Context, actor, id string) (launch, error) {
	l, err := b.readLaunch(ctx, id)
	if err != nil {
		return l, err
	}
	if l.Actor != actor || l.Expires <= b.now().Unix() || l.Task != "" {
		return l, errors.New("入口已过期、已使用或身份不符")
	}
	var invState string
	var invExpires int64
	if iErr := b.db.QueryRowContext(ctx, "SELECT state,expires FROM tg_invites WHERE id=?", id).Scan(&invState, &invExpires); iErr == nil {
		// Sponsor continuation links (?start=launch_<id> / /v1/telegram/launch/<id>)
		// are only accessible once an invitee explicitly hands off a draft for
		// sponsor confirmation, preventing premature access to unsubmitted nodes.
		if invState != inviteStatePendingConfirm || invExpires <= b.now().Unix() {
			return l, errors.New("入口已过期、已使用或身份不符")
		}
	}
	if l.Chat < 0 {
		_, err = b.ctrl.RequireGroup(ctx, actor, strconv.FormatInt(l.Chat, 10), false)
	}
	if err == nil && l.GroupID == "" {
		_, err = b.ctrl.Backends(ctx, actor)
	}
	return l, err
}
func (b *Bot) createLaunch(ctx context.Context, l launch) error {
	_, err := b.db.ExecContext(ctx, `INSERT INTO tg_launches(id,actor,tgid,chat,thread,card,group_id,expires) VALUES(?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`, l.ID, l.Actor, l.TGID, l.Chat, l.Thread, l.Card, l.GroupID, b.now().Add(launchLife).Unix())
	return err
}

func (b *Bot) discardDraft(ctx context.Context, s *session) error {
	launchID := s.Launch
	if s.DraftID != "" {
		err := b.ctrl.DiscardDraft(ctx, s.Actor, s.DraftID)
		if !control.IsCode(err, control.CodeNotFound) {
			if err == nil && launchID != "" {
				b.syncCanceledInviteCard(ctx, launchID)
			}
			return err
		}
	}
	if launchID != "" {
		err := b.ctrl.DiscardContinuation(ctx, s.Actor, launchID)
		if err == nil {
			b.syncCanceledInviteCard(ctx, launchID)
		}
		return err
	}
	return nil
}

func (b *Bot) discardLaunch(ctx context.Context, tx *sql.Tx, actor, id string) error {
	// Keep the original card claimed until its buttons expire, so replaying
	// the original callback cannot recreate a canceled continuation.
	if _, err := tx.ExecContext(ctx, "UPDATE tg_launches SET task='discarded' WHERE id=? AND actor=? AND task=''", id, actor); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE tg_invites
		SET state=?, claimed=-1, claimed_by=0, claim_expires=0, draft_id='', draft_rev=0, draft_nodes=0
		WHERE id=? AND state IN (?,?,?)`,
		inviteStateCanceled, id, inviteStateOpen, inviteStateClaimed, inviteStatePendingConfirm); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM tg_actions WHERE actor=? AND version>0 AND slot IN
		(SELECT slot FROM tg_sessions WHERE actor=? AND json_extract(data,'$.Launch')=?)`, actor, actor, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM tg_sessions WHERE actor=? AND json_extract(data,'$.Launch')=?", actor, id)
	return err
}
func (b *Bot) ensureLaunch(ctx context.Context, s *session) error {
	if s.Launch != "" {
		l, err := b.readLaunch(ctx, s.Launch)
		if err != nil {
			return err
		}
		if l.Task == "" && l.Expires > b.now().Unix() {
			return nil
		}
		if l.Task == "discarded" {
			return errors.New(tr(s.lang, "草稿已取消，请重新发起"))
		}
		if l.Chat < 0 {
			return errors.New(tr(s.lang, "群入口已使用或过期，请在原话题重新发起"))
		}
	}
	id := nonce()
	if err := b.createLaunch(ctx, launch{ID: id, Actor: s.Actor, TGID: s.TGID, Chat: s.ChatID}); err != nil {
		return err
	}
	s.Launch = id
	return nil
}
func (b *Bot) bindLaunch(ctx context.Context, tx *sql.Tx, actor, group, id, task string) error {
	if id == "" {
		return nil
	}
	var chat, tg, thread, card int64
	err := tx.QueryRowContext(ctx, `UPDATE tg_launches SET task=? WHERE id=? AND actor=? AND group_id=? AND expires>? AND task='' RETURNING tgid,chat,thread,card`, task, id, actor, group, b.now().Unix()).Scan(&tg, &chat, &thread, &card)
	if errors.Is(err, sql.ErrNoRows) {
		return &control.RequestError{Code: control.CodeForbidden, Message: "Telegram 入口已过期或不属于本任务"}
	}
	if err != nil {
		return err
	}
	var isInvite bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM tg_invites WHERE id=?)", id).Scan(&isInvite); err != nil {
		return err
	}
	if isInvite {
		res, err := tx.ExecContext(ctx, `UPDATE tg_invites
			SET state=?, task_id=?, claimed=-1
			WHERE id=? AND state NOT IN (?,?) AND expires>?`,
			inviteStateSubmitted, task, id, inviteStateCanceled, inviteStateExpired, b.now().Unix())
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return &control.RequestError{Code: control.CodeForbidden, Message: "Telegram 入口已过期或不属于本任务"}
		}
	}
	var preview int64
	err = tx.QueryRowContext(ctx, "SELECT card FROM tg_preview_cards WHERE launch=? AND chat=?", id, tg).Scan(&preview)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM tg_preview_cards WHERE launch=?", id); err != nil {
		return err
	}
	var groupDirectImage bool
	if group == "" && chat < 0 && !isInvite {
		var policyRaw string
		if pErr := tx.QueryRowContext(ctx, "SELECT policy FROM group_grants WHERE group_id=?", strconv.FormatInt(chat, 10)).Scan(&policyRaw); pErr == nil {
			var pol control.GroupPolicy
			if json.Unmarshal([]byte(policyRaw), &pol) == nil {
				groupDirectImage = pol.DirectImageEnabled()
			}
		}
	}
	personalGroupCard := group == "" && chat < 0 && (isInvite || groupDirectImage)
	if (group != "" || personalGroupCard) && preview > 0 {
		if _, err = tx.ExecContext(ctx, `INSERT INTO tg_delivery(task,actor,tgid,chat,thread,card,kind) VALUES(?,?,?,?,0,?,'monitor')`, task, actor, tg, tg, preview); err != nil {
			return err
		}
	}
	if group == "" {
		if personalGroupCard {
			// Group task or invitation funded by personal quota: keep updating the
			// original group card in place with sanitized progress/summary.
			_, err = tx.ExecContext(ctx, `INSERT INTO tg_delivery(task,actor,tgid,chat,thread,card,kind) VALUES(?,?,?,?,?,?,'group_personal')`, task, actor, tg, chat, thread, card)
			return err
		}
		if chat < 0 {
			card = 0
		}
		chat = tg
		thread = 0
		if preview > 0 {
			card = preview
		}
	}
	kind := "private"
	if group != "" {
		kind = "group"
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO tg_delivery(task,actor,tgid,chat,thread,card,kind) VALUES(?,?,?,?,?,?,?)`, task, actor, tg, chat, thread, card, kind)
	return err
}
func (b *Bot) chooseGroup(ctx context.Context, l launch, kind, recipient string, lg lang) error {
	group := strconv.FormatInt(l.Chat, 10)
	if _, err := b.ctrl.RequireGroup(ctx, l.Actor, group, false); err != nil {
		return b.edit(ctx, l.Chat, l.Card, tr(lg, "🚫 群入口不可用，请重新发起"), nil)
	}
	l.GroupID = group
	if kind == "personal" {
		l.GroupID = ""
		if _, err := b.ctrl.Backends(ctx, l.Actor); err != nil {
			s := &session{Actor: l.Actor, TGID: l.TGID, ChatID: l.Chat, ThreadID: l.Thread, lang: lg}
			keys, kErr := b.keys(ctx, s, [][]choice{
				{{lblGroupQuota, "group", recipient}, {lblCancel, "group-cancel", recipient}},
			})
			if kErr != nil {
				return kErr
			}
			return b.edit(ctx, l.Chat, l.Card, tr(lg, "🚫 你还没有个人测试权限，可改用本群额度"), keys)
		}
	}
	if err := b.createLaunch(ctx, l); err != nil {
		return err
	}
	var chosen, task string
	if err := b.db.QueryRowContext(ctx, "SELECT id,task FROM tg_launches WHERE chat=? AND thread=? AND card=?", l.Chat, l.Thread, l.Card).Scan(&chosen, &task); err != nil {
		return err
	}
	if chosen != l.ID || task != "" {
		return nil
	}
	if strings.HasPrefix(recipient, "source_") {
		return b.acceptGroupSource(ctx, l, recipient, lg)
	}
	if recipient != "" {
		tg, err := strconv.ParseInt(recipient, 10, 64)
		if err != nil {
			return err
		}
		return b.inviteCard(ctx, l, lg, tg)
	}
	name, err := b.botName(ctx)
	if err != nil {
		return err
	}
	key := keyboard{{{Text: tr(lg, lblDMFill), URL: "https://t.me/" + name + "?start=launch_" + l.ID}}}
	if b.cfg.MiniAppName != "" {
		key = append(key, []button{{Text: tr(lg, lblAppContinue), URL: miniAppURL(name, b.cfg.MiniAppName, "launch_"+l.ID)}})
	}
	return b.edit(ctx, l.Chat, l.Card, hb(b.inviteQuotaDisplay(ctx, lg, l.Chat, l.GroupID))+"\n"+tr(lg, "请发起人在私聊发送订阅。"), key)
}
