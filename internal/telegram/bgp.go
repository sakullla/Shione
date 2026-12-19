package telegram

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/tideecho/tideecho/internal/control"
)

func bgpUsage(l lang) string {
	return esc(tr(l, "用法：/bgp <AS编号>\n例如：/bgp 13335 或 /bgp AS13335"))
}

func bgpText(l lang, r control.BGPSummary) string {
	head := fmt.Sprintf("AS%d", r.ASN)
	if r.Announced != nil {
		if *r.Announced {
			head += " · " + tr(l, "已宣告")
		} else {
			head += " · " + tr(l, "未观测到路由宣告")
		}
	}
	lines := []string{hb(head)}
	if r.Holder != "" {
		lines = append(lines, esc(truncateRunes(r.Holder, 128)))
	}
	count := func(n *uint64) string {
		if n == nil {
			return "—"
		}
		return strconv.FormatUint(*n, 10)
	}
	if r.IPv4 != nil || r.IPv6 != nil {
		lines = append(lines, trf(l, "前缀　IPv4 %s · IPv6 %s", count(r.IPv4), count(r.IPv6)))
	}
	if r.Neighbours != nil {
		lines = append(lines, trf(l, "观测到的邻居　%s", count(r.Neighbours)))
	}
	if r.Partial {
		lines = append(lines, tr(l, "部分数据暂不可用"))
	}
	source := fmt.Sprintf(`<a href="https://stat.ripe.net/AS%d">RIPEstat</a>`, r.ASN)
	if r.ObservedAt != "" {
		source += " · " + esc(strings.Replace(r.ObservedAt, "T", " ", 1))
	}
	return strings.Join(append(lines, source), "\n")
}

// A lookup replies separately so it never replaces the user's current draft.
func (b *Bot) handleBGP(ctx context.Context, m *Message, actor, group, query, args string, l lang) error {
	text := bgpUsage(l)
	if _, ok := control.ParseASN(args); ok && query == "" {
		b.sendTyping(m.Chat.ID, m.ThreadID, "typing")
		res, err := b.ctrl.LookupBGP(ctx, actor, group, args)
		switch {
		case err == nil:
			text = bgpText(l, res)
		case control.IsCode(err, control.CodeRateLimited):
			text = tr(l, "查询过于频繁，请稍后重试。")
		case ctx.Err() != nil:
			return ctx.Err()
		default:
			text = tr(l, "暂时无法获取 BGP 数据，请稍后重试。")
		}
	} else if m.Chat.ID < 0 && (m.Document != nil || looksImportable(args) || looksImportable(query)) {
		if err := b.queueSensitiveDelete(ctx, m.Chat.ID, m.MessageID, m.From.ID); err != nil {
			return err
		}
	}
	_, err := b.client.replyCard(ctx, m.Chat.ID, m.ThreadID, text, nil, m.MessageID)
	return err
}
