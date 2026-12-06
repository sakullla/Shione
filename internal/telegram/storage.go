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
		`CREATE TABLE IF NOT EXISTS tg_source_deletes(chat INTEGER NOT NULL,message INTEGER NOT NULL,submitter INTEGER NOT NULL,next INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(chat,message))`,
		`CREATE INDEX IF NOT EXISTS tg_launch_task ON tg_launches(task)`,
		`CREATE TABLE IF NOT EXISTS tg_invites(id TEXT PRIMARY KEY, recipient INTEGER NOT NULL, expires INTEGER NOT NULL, claimed INTEGER NOT NULL DEFAULT 0)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS tg_launch_origin ON tg_launches(chat,thread,card) WHERE chat<0 AND card>0`,
		`CREATE TABLE IF NOT EXISTS tg_actions(id TEXT PRIMARY KEY,actor TEXT NOT NULL,tgid INTEGER NOT NULL,chat INTEGER NOT NULL,thread INTEGER NOT NULL,slot TEXT NOT NULL,version INTEGER NOT NULL,command TEXT NOT NULL,value TEXT NOT NULL,expires INTEGER NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS tg_sessions(actor TEXT NOT NULL,tgid INTEGER NOT NULL,slot TEXT NOT NULL,data TEXT NOT NULL,expires INTEGER NOT NULL,PRIMARY KEY(actor,tgid,slot))`,
		`CREATE TABLE IF NOT EXISTS tg_active(tgid INTEGER PRIMARY KEY,slot TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS tg_lang(tgid INTEGER PRIMARY KEY,lang TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS tg_lang_pref(tgid INTEGER PRIMARY KEY,lang TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS tg_delivery(task TEXT NOT NULL,actor TEXT NOT NULL,tgid INTEGER NOT NULL,chat INTEGER NOT NULL,thread INTEGER NOT NULL,card INTEGER NOT NULL,kind TEXT NOT NULL,state TEXT NOT NULL DEFAULT 'pending',last_text TEXT NOT NULL DEFAULT '',next INTEGER NOT NULL DEFAULT 0,reason TEXT NOT NULL DEFAULT '',PRIMARY KEY(task,chat,thread,kind))`,
		// Queue the original invitation only after the final group report (or summary)
		// is acknowledged. The delivery update and cleanup intent commit together.
		`CREATE TRIGGER IF NOT EXISTS tg_delete_delivered_invitation
		 AFTER UPDATE OF state ON tg_delivery
		 WHEN NEW.kind='group' AND NEW.state='sent' AND OLD.state<>'sent'
		 BEGIN
		   INSERT OR IGNORE INTO tg_source_deletes(chat,message,submitter)
		   SELECT l.chat,l.card,l.tgid FROM tg_launches l JOIN tg_invites i ON i.id=l.id
		   WHERE l.task=NEW.task AND l.chat=NEW.chat AND l.thread=NEW.thread AND l.card>0;
		 END`,
		`CREATE TABLE IF NOT EXISTS tg_card_notes(task TEXT NOT NULL,chat INTEGER NOT NULL,thread INTEGER NOT NULL,kind TEXT NOT NULL,notes TEXT NOT NULL,PRIMARY KEY(task,chat,thread,kind))`,
		`CREATE TABLE IF NOT EXISTS tg_pages(task TEXT NOT NULL,chat INTEGER NOT NULL,page INTEGER NOT NULL,state TEXT NOT NULL,receipt INTEGER NOT NULL DEFAULT 0,next INTEGER NOT NULL DEFAULT 0,PRIMARY KEY(task,chat,page))`,
	} {
		if _, err = tx.Exec(q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (b *Bot) cleanup(ctx context.Context) error {
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM tg_preview_cards WHERE launch NOT IN (SELECT id FROM tg_launches WHERE expires>=? AND task='')", b.now().Unix()); err != nil {
		return err
	}
	// An expired deep link can still identify the group card of an ongoing task.
	for _, q := range []string{
		"DELETE FROM tg_group_sources WHERE expires<?",
		"DELETE FROM tg_actions WHERE expires<?",
		"DELETE FROM tg_sessions WHERE expires<?",
		"DELETE FROM tg_launches WHERE task IN ('','discarded') AND expires<?",
		`DELETE FROM tg_invites WHERE expires<? AND NOT EXISTS (
			SELECT 1 FROM tg_launches l WHERE l.id=tg_invites.id AND l.group_id<>''
			AND (l.task='' OR EXISTS (
				SELECT 1 FROM tg_delivery d WHERE d.task=l.task AND d.chat=l.chat AND d.thread=l.thread
				AND d.kind='group' AND d.state IN ('pending','uncertain'))))`,
	} {
		if _, err = tx.ExecContext(ctx, q, b.now().Unix()); err != nil {
			return err
		}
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
	if s.DraftID != "" {
		err := b.ctrl.DiscardDraft(ctx, s.Actor, s.DraftID)
		if !control.IsCode(err, control.CodeNotFound) {
			return err
		}
	}
	if s.Launch != "" {
		return b.ctrl.DiscardContinuation(ctx, s.Actor, s.Launch)
	}
	return nil
}

func (b *Bot) discardLaunch(ctx context.Context, tx *sql.Tx, actor, id string) error {
	// Keep the original card claimed until its buttons expire, so replaying
	// the original callback cannot recreate a canceled continuation.
	if _, err := tx.ExecContext(ctx, "UPDATE tg_launches SET task='discarded' WHERE id=? AND actor=? AND task=''", id, actor); err != nil {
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
	var preview int64
	err = tx.QueryRowContext(ctx, "SELECT card FROM tg_preview_cards WHERE launch=? AND chat=?", id, tg).Scan(&preview)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM tg_preview_cards WHERE launch=?", id); err != nil {
		return err
	}
	if group != "" && preview > 0 {
		if _, err = tx.ExecContext(ctx, `INSERT INTO tg_delivery(task,actor,tgid,chat,thread,card,kind) VALUES(?,?,?,?,0,?,'monitor')`, task, actor, tg, tg, preview); err != nil {
			return err
		}
	}
	if group == "" {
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
	label := tr(lg, "本群额度")
	l.GroupID = group
	if kind == "personal" {
		l.GroupID = ""
		label = tr(lg, "个人额度")
		if _, err := b.ctrl.Backends(ctx, l.Actor); err != nil {
			s := &session{Actor: l.Actor, TGID: l.TGID, ChatID: l.Chat, ThreadID: l.Thread, lang: lg}
			keys, kErr := b.keys(ctx, s, [][]choice{
				{{"改用本群额度", "group", recipient}, {"取消", "group-cancel", recipient}},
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
	key := keyboard{{{Text: tr(lg, "私聊填写"), URL: "https://t.me/" + name + "?start=launch_" + l.ID}}}
	if b.cfg.MiniAppName != "" {
		key = append(key, []button{{Text: tr(lg, "打开工作台"), URL: "https://t.me/" + name + "/" + b.cfg.MiniAppName + "?startapp=launch_" + l.ID}})
	}
	return b.edit(ctx, l.Chat, l.Card, hb(label)+"\n"+tr(lg, "请发起人在私聊发送订阅。"), key)
}
