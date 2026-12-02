package telegram

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/control"
)

// Capture an explicitly submitted group input while the initiator chooses its scope.
// The private payload expires and is removed once the controller owns the draft.
func (b *Bot) groupTestInput(ctx context.Context, m *Message, args string) (control.InputRequest, int64, bool, error) {
	source := m
	if args == "" && m.Document == nil {
		if m.ReplyTo == nil || m.ReplyTo.From != nil && m.ReplyTo.From.IsBot {
			return control.InputRequest{}, 0, false, nil
		}
		source = m.ReplyTo
		args = strings.TrimSpace(source.Text + " " + source.Caption)
	}
	if source.Document != nil {
		doc := source.Document
		if doc.FileSize > 16<<20 {
			return control.InputRequest{}, 0, false, errors.New("配置文件超过 16 MiB")
		}
		file, err := b.client.GetFile(ctx, doc.FileID)
		if err != nil {
			return control.InputRequest{}, 0, false, err
		}
		buf, err := b.client.DownloadFile(ctx, file.FilePath)
		if err != nil {
			return control.InputRequest{}, 0, false, err
		}
		return control.InputRequest{Value: string(buf), FileName: doc.FileName}, source.MessageID, true, nil
	}
	input, ok := DetectInput(args)
	return input, source.MessageID, ok, nil
}
func (b *Bot) acceptGroupSource(ctx context.Context, l launch, id string, lg lang) error {
	var raw string
	var command, source int64
	err := b.db.QueryRowContext(ctx, "SELECT input,command,source FROM tg_group_sources WHERE id=? AND chat=? AND expires>?", id, l.Chat, b.now().Unix()).Scan(&raw, &command, &source)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	p, e := b.ctrl.ContinuationDraft(ctx, l.Actor, l.ID)
	if e != nil {
		if !control.IsCode(e, control.CodeNotFound) {
			return e
		}
		if raw == "" {
			return b.edit(ctx, l.Chat, l.Card, tr(lg, "⌛ 输入已过期，请重新发送 /test"), nil)
		}
		var input control.InputRequest
		if err = json.Unmarshal([]byte(raw), &input); err != nil {
			return err
		}
		p, err = b.ctrl.Preview(ctx, l.Actor, control.PreviewRequest{GroupID: l.GroupID, Input: input, ContinuationID: l.ID})
		if err != nil || p.Filtered == 0 {
			return b.edit(ctx, l.Chat, l.Card, formatInputFailure(lg, p, err), nil)
		}
	}
	if p.Filtered == 0 {
		return b.edit(ctx, l.Chat, l.Card, formatInputFailure(lg, p, nil), nil)
	}
	tx, err := b.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, msg := range []int64{command, source} {
		if msg > 0 {
			if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO tg_source_deletes(chat,message,submitter) VALUES(?,?,?)", l.Chat, msg, l.TGID); err != nil {
				return err
			}
		}
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM tg_group_sources WHERE id=?", id); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	name, err := b.botName(ctx)
	if err != nil {
		return err
	}
	key := keyboard{{{Text: tr(lg, "私聊确认"), URL: "https://t.me/" + name + "?start=launch_" + l.ID, Style: "primary"}}}
	scope := tr(lg, "进度与报告在私聊查看")
	if l.GroupID != "" {
		scope = tr(lg, "进度与摘要显示在本话题")
	}
	return b.edit(ctx, l.Chat, l.Card, trf(lg, "✅ 已接收 %d 个节点，请在私聊确认", p.Filtered)+"\n"+scope, key)
}

func (b *Bot) queueGroupCommand(ctx context.Context, chat, msg, submitter int64) error {
	if chat >= 0 || msg <= 0 {
		return nil
	}
	_, err := b.db.ExecContext(ctx, "INSERT OR IGNORE INTO tg_source_deletes(chat,message,submitter) VALUES(?,?,?)", chat, msg, submitter)
	return err
}
func (b *Bot) cleanGroupSources(ctx context.Context) {
	rows, err := b.db.QueryContext(ctx, "SELECT chat,message,submitter FROM tg_source_deletes WHERE next<=? LIMIT 20", b.now().Unix())
	if err != nil {
		return
	}
	var jobs [][3]int64
	for rows.Next() {
		var pair [3]int64
		if rows.Scan(&pair[0], &pair[1], &pair[2]) == nil {
			jobs = append(jobs, pair)
		}
	}
	rows.Close()
	for _, pair := range jobs {
		chat, msg := pair[0], pair[1]
		if chat >= 0 || msg <= 0 {
			continue
		}
		err = b.client.call(ctx, "deleteMessage", map[string]any{"chat_id": chat, "message_id": msg}, nil)
		var api *APIError
		if err != nil && !(errors.As(err, &api) && (api.Code == 400 || api.Code == 403)) {
			_, delay := deliveryFault(err)
			if delay <= 0 {
				delay = time.Minute
			}
			_, _ = b.db.ExecContext(ctx, "UPDATE tg_source_deletes SET next=? WHERE chat=? AND message=?", b.now().Add(delay).Unix(), chat, msg)
			continue
		}
		_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_source_deletes WHERE chat=? AND message=?", chat, msg)
		if err != nil && api != nil && !strings.Contains(strings.ToLower(api.Description), "not found") {
			// Notify the submitter privately; never repeat their source in chat.
			if actor := pair[2]; actor > 0 {
				_ = b.reply(ctx, actor, trf(b.langOf(ctx, actor), "⚠️ 群 %s 的源消息未能删除，请授予删除权限或手动清理", strconv.FormatInt(chat, 10)))
			}
		}
	}
}
