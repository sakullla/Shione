package control

import (
	"context"
	"database/sql"
	"errors"
)

type ContinuationDiscarder func(context.Context, *sql.Tx, string, string) error

func (c *Controller) SetContinuationDiscarder(f ContinuationDiscarder) {
	c.store.policyMu.Lock()
	defer c.store.policyMu.Unlock()
	c.continuationDiscarder = f
}

// DiscardDraft invalidates every outstanding revision from this launch. A
// confirmed task and its delivery target survive a later draft cancellation.
func (c *Controller) DiscardDraft(ctx context.Context, actor, id string) error {
	return c.discardDraft(ctx, actor, id, "")
}

// DiscardContinuation also closes a Telegram entry before its first preview.
func (c *Controller) DiscardContinuation(ctx context.Context, actor, continuation string) error {
	return c.discardDraft(ctx, actor, "", continuation)
}

func (c *Controller) discardDraft(ctx context.Context, actor, id, continuation string) error {
	if id == "" && continuation == "" {
		return notFound("draft unavailable")
	}
	if validTelegramID(actor) {
		var err error
		actor, err = c.ResolveTelegram(ctx, actor)
		if err != nil {
			return err
		}
	}
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if id != "" {
		// The conditional write serializes cancellation against task admission.
		err = tx.QueryRowContext(ctx, `DELETE FROM drafts WHERE actor=? AND id=? AND task_id=''
			RETURNING coalesce(json_extract(snapshot,'$.Request.continuation_id'),'')`, actor, id).Scan(&continuation)
		if errors.Is(err, sql.ErrNoRows) {
			return notFound("draft unavailable or already confirmed")
		}
		if err != nil {
			return err
		}
	}
	if continuation != "" {
		c.store.policyMu.RLock()
		revoke := c.continuationDiscarder
		c.store.policyMu.RUnlock()
		if revoke == nil {
			return requestError(CodeForbidden, "Telegram continuation unavailable")
		}
		if err := revoke(ctx, tx, actor, continuation); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM drafts WHERE actor=? AND task_id='' AND json_extract(snapshot,'$.Request.continuation_id')=?`, actor, continuation); err != nil {
			return err
		}
	}
	return tx.Commit()
}
