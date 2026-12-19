package telegram

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

func pageIntervals(pages []int) string {
	var spans []string
	for i := 0; i < len(pages); {
		start := pages[i]
		i++
		for i < len(pages) && pages[i] == pages[i-1]+1 {
			i++
		}
		span := strconv.Itoa(start)
		if end := pages[i-1]; end != start {
			span += "–" + strconv.Itoa(end)
		}
		spans = append(spans, span)
	}
	return strings.Join(spans, ", ")
}

func pageStatusText(l lang, states []string) string {
	var sent, unknown, pending []int
	for i, st := range states {
		switch st {
		case "sent":
			sent = append(sent, i+1)
		case "uncertain":
			unknown = append(unknown, i+1)
		default:
			pending = append(pending, i+1)
		}
	}
	lines := []string{trf(l, "原图已送达 %d/%d 页", len(sent), len(states))}
	if len(sent) > 0 {
		lines = append(lines, trf(l, "已送达 %s", pageIntervals(sent)))
	}
	if len(unknown) > 0 {
		lines = append(lines, trf(l, "不确定 %s", pageIntervals(unknown)))
	}
	if len(pending) > 0 {
		lines = append(lines, trf(l, "待处理 %s", pageIntervals(pending)))
	}
	return strings.Join(lines, " · ")
}

func (b *Bot) pageReceipts(ctx context.Context, d delivery, l lang, total int) string {
	rows, err := b.db.QueryContext(ctx, "SELECT page,state FROM tg_pages WHERE task=? AND chat=? AND page BETWEEN 1 AND ?", d.Task, d.Chat, total)
	if err != nil {
		return ""
	}
	defer rows.Close()
	states := make([]string, total)
	for rows.Next() {
		var n int
		var state string
		if rows.Scan(&n, &state) != nil {
			return ""
		}
		states[n-1] = state
	}
	if rows.Err() != nil {
		return ""
	}
	return pageStatusText(l, states)
}

// A manual request has its own receipts. Do not modify the automatic upload
// ledger, which controls whether background delivery is allowed to retry.
type manualUploadError struct {
	cause  error
	states []string
}

func (e *manualUploadError) Error() string { return e.cause.Error() }
func (e *manualUploadError) Unwrap() error { return e.cause }

func manualDeliveryMessage(l lang, err error) string {
	var upload *manualUploadError
	if errors.As(err, &upload) {
		prefix := ""
		if len(upload.states) > 1 {
			prefix = pageStatusText(l, upload.states) + "\n"
		}
		if state, _ := deliveryFault(upload.cause); state == "uncertain" {
			return prefix + tr(l, "⚠️ 原图送达不确定，请先核对聊天记录再补发。")
		}
		return prefix + tr(l, "❌ 报告未完全送达，可点选单页重新获取")
	}
	return tr(l, "❌ 暂时无法获取报告")
}
