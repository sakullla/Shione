package control

import (
	"strings"

	"github.com/tideecho/tideecho/internal/engine"
)

// NoticeSubscriptionDNSUnsupported marks a backend that ran a task carrying
// the subscription's hosts/dns settings but does not honor them (an outdated
// agent or worker, or a third-party backend): it resolved node servers with
// its own DNS.
const NoticeSubscriptionDNSUnsupported = "subscription_dns_unsupported"

// NoticeMultiThreadUnsupported marks a backend that received a multi-thread
// bandwidth task (> 1 download or upload thread) but does not advertise
// multi_thread_speed capability: dispatch automatically downgraded it to 1
// thread.
const NoticeMultiThreadUnsupported = "multi_thread_unsupported"

// NoticeUnsupportedItemsPrefix prefixes a per-backend execution notice listing
// selected items that were automatically degraded to StatusUnsupported because
// this backend does not support them ("unsupported_items:<id1>,<id2>").
const NoticeUnsupportedItemsPrefix = "unsupported_items:"

const (
	subscriptionDNSUnsupportedZH = "该执行节点版本过旧或不支持订阅 DNS 配置，节点服务器按其自身 DNS 解析。"
	subscriptionDNSUnsupportedEN = "This backend is outdated or does not support the subscription DNS config; node servers were resolved with its own DNS."
	multiThreadUnsupportedZH     = "该执行节点版本过旧或不支持多线程测速，已自动降级为单线程执行。"
	multiThreadUnsupportedEN     = "This backend is outdated or does not support multi-thread speedtest; bandwidth tests were automatically downgraded to 1 thread."
)

// UnsupportedItemsNotice encodes a list of skipped unsupported item IDs into a
// stable per-backend notice code. Returns "" when items is empty.
func UnsupportedItemsNotice(items []string) string {
	var cleaned []string
	seen := make(map[string]bool, len(items))
	for _, raw := range items {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		cleaned = append(cleaned, id)
	}
	if len(cleaned) == 0 {
		return ""
	}
	return NoticeUnsupportedItemsPrefix + strings.Join(cleaned, ",")
}

// ParseUnsupportedItemsNotice extracts the skipped item IDs from a notice code
// prefixed with NoticeUnsupportedItemsPrefix.
func ParseUnsupportedItemsNotice(code string) ([]string, bool) {
	rest, ok := strings.CutPrefix(code, NoticeUnsupportedItemsPrefix)
	if !ok {
		return nil, false
	}
	var out []string
	for _, part := range strings.Split(rest, ",") {
		if id := strings.TrimSpace(part); id != "" {
			out = append(out, id)
		}
	}
	return out, len(out) > 0
}

func noticeItemLabel(id string) string {
	for _, spec := range engine.StaticSpecs() {
		if spec.TestItem.ID == id && spec.TestItem.Label != "" {
			return spec.TestItem.Label
		}
	}
	return id
}

// subscriptionDNSUnsupportedWarning is the preview warning for a backend that
// will ignore the subscription DNS settings. Clients show warnings verbatim,
// so it carries both languages.
func subscriptionDNSUnsupportedWarning(name string) string {
	return name + " 版本过旧或不支持订阅 DNS 配置，将按其自身 DNS 解析节点服务器。 / " +
		name + " is outdated or does not support the subscription DNS config and will resolve node servers with its own DNS."
}

// multiThreadUnsupportedWarning is the preview warning for a backend that does
// not support multi-thread speedtest and will be downgraded to 1 thread.
func multiThreadUnsupportedWarning(name string) string {
	return name + " 版本过旧或不支持多线程测速，将自动降级为单线程执行。 / " +
		name + " is outdated or does not support multi-thread speedtest and will automatically downgrade to 1 thread."
}

// backendNoticeText renders notice codes as one Chinese and one English line.
func backendNoticeText(codes []string) (string, string) {
	var zh, en []string
	for _, code := range codes {
		switch code {
		case NoticeSubscriptionDNSUnsupported:
			zh, en = append(zh, subscriptionDNSUnsupportedZH), append(en, subscriptionDNSUnsupportedEN)
		case NoticeMultiThreadUnsupported:
			zh, en = append(zh, multiThreadUnsupportedZH), append(en, multiThreadUnsupportedEN)
		default:
			if items, ok := ParseUnsupportedItemsNotice(code); ok {
				labels := make([]string, len(items))
				for i, id := range items {
					labels[i] = noticeItemLabel(id)
				}
				zh = append(zh, "该执行节点不支持部分检测项，已自动跳过："+strings.Join(labels, "、")+"。")
				en = append(en, "This backend does not support some requested items (auto-skipped): "+strings.Join(labels, ", ")+".")
			}
		}
	}
	return strings.Join(zh, " "), strings.Join(en, " ")
}
