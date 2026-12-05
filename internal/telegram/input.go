package telegram

import (
	"net/url"
	"strings"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/model"
)

// DetectInput classifies one text submission. A single http(s) URL is a
// subscription URL; everything else is handed to the shared importer in auto
// mode so native YAML, share links and base64 files use the exact same import
// path as the JSON API (R1). The boolean is false for empty input.
func DetectInput(text string) (control.InputRequest, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return control.InputRequest{}, false
	}
	if isSubscriptionURL(trimmed) {
		return control.InputRequest{Kind: model.InputSubscriptionURL, Value: trimmed}, true
	}
	return control.InputRequest{Kind: model.InputAuto, Value: trimmed}, true
}

func isSubscriptionURL(text string) bool {
	if text == "" || strings.ContainsAny(text, " \t\r\n") {
		return false
	}
	u, err := url.Parse(text)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return u.Host != ""
}

// looksLikeChitchat returns true for short conversational DM text that does not
// resemble a subscription URL, share link, YAML/JSON config, or base64 payload,
// so stray greetings can return friendly guidance without resetting session state.
func looksLikeChitchat(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || strings.HasPrefix(trimmed, "/") {
		return false
	}
	if len([]rune(trimmed)) > 80 {
		return false
	}
	if strings.Count(trimmed, "\n") > 1 {
		return false
	}
	lower := strings.ToLower(trimmed)
	if strings.Contains(lower, "://") {
		return false
	}
	for _, marker := range []string{"proxies:", "outbounds", "server:", "port:", "cipher:", "uuid:", "password:", "{", "}"} {
		if strings.Contains(lower, marker) {
			return false
		}
	}
	if !strings.ContainsAny(trimmed, " \t\r\n") && len(trimmed) >= 24 && isLikelyBase64(trimmed) {
		return false
	}
	return true
}

func isLikelyBase64(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '+' || c == '/' || c == '-' || c == '_' || c == '=' {
			continue
		}
		return false
	}
	return true
}
