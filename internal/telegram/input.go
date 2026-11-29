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
