package control

import "strings"

// NoticeSubscriptionDNSUnsupported marks a backend that ran a task carrying
// the subscription's hosts/dns settings but does not honor them (an outdated
// agent or worker, or a third-party backend): it resolved node servers with
// its own DNS.
const NoticeSubscriptionDNSUnsupported = "subscription_dns_unsupported"

const (
	subscriptionDNSUnsupportedZH = "该执行节点版本过旧或不支持订阅 DNS 配置，节点服务器按其自身 DNS 解析。"
	subscriptionDNSUnsupportedEN = "This backend is outdated or does not support the subscription DNS config; node servers were resolved with its own DNS."
)

// subscriptionDNSUnsupportedWarning is the preview warning for a backend that
// will ignore the subscription DNS settings. Clients show warnings verbatim,
// so it carries both languages.
func subscriptionDNSUnsupportedWarning(name string) string {
	return name + " 版本过旧或不支持订阅 DNS 配置，将按其自身 DNS 解析节点服务器。 / " +
		name + " is outdated or does not support the subscription DNS config and will resolve node servers with its own DNS."
}

// backendNoticeText renders notice codes as one Chinese and one English line.
func backendNoticeText(codes []string) (string, string) {
	var zh, en []string
	for _, code := range codes {
		switch code {
		case NoticeSubscriptionDNSUnsupported:
			zh, en = append(zh, subscriptionDNSUnsupportedZH), append(en, subscriptionDNSUnsupportedEN)
		}
	}
	return strings.Join(zh, " "), strings.Join(en, " ")
}
