package importer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

// SubStoreConfig points at a self-hosted Sub-Store instance.
//
// Two conversion modes are supported:
//   - SubscriptionName set: GET /download/<name>?target=ClashMeta&url=<encoded>
//     which matches the documented external mode and passes the subscription
//     URL as an encoded query parameter.
//   - SubscriptionName empty: POST /api/preview/sub?target=ClashMeta which is
//     stateless and needs no pre-created subscription entry.
type SubStoreConfig struct {
	BaseURL          string
	Target           string
	SubscriptionName string
	// ConvertContent sends share links / base64 / line inputs to Sub-Store as
	// content instead of converting them natively.
	ConvertContent bool
	HTTPClient     *http.Client
	Timeout        time.Duration
	UserAgent      string
}

// NewSubStoreConfig returns a config with ClashMeta target and content
// conversion enabled.
func NewSubStoreConfig(baseURL string) *SubStoreConfig {
	return &SubStoreConfig{BaseURL: baseURL, Target: "ClashMeta", ConvertContent: true}
}

func (c *SubStoreConfig) normalized() *SubStoreConfig {
	cp := *c
	cp.BaseURL = strings.TrimRight(strings.TrimSpace(cp.BaseURL), "/")
	if cp.Target == "" {
		cp.Target = "ClashMeta"
	}
	if cp.Timeout <= 0 {
		cp.Timeout = 30 * time.Second
	}
	if cp.UserAgent == "" {
		cp.UserAgent = defaultUserAgent
	}
	if cp.HTTPClient == nil {
		cp.HTTPClient = &http.Client{Timeout: cp.Timeout}
	}
	return &cp
}

// SubStoreError is returned for transport or response failures.
type SubStoreError struct {
	Code       string
	HTTPStatus int
	Message    string
}

func (e *SubStoreError) Error() string { return e.Message }

type subStoreEnvelope struct {
	Status string          `json:"status"`
	Data   json.RawMessage `json:"data"`
	Error  *struct {
		Code    string `json:"code"`
		Type    string `json:"type"`
		Message string `json:"message"`
		Details string `json:"details"`
	} `json:"error"`
}

type previewPayload struct {
	Processed json.RawMessage `json:"processed"`
	Original  json.RawMessage `json:"original"`
}

// convertURL asks Sub-Store to fetch and convert a subscription.
func (c *SubStoreConfig) convertURL(ctx context.Context, subURL string) ([]byte, *SubStoreTrace, *model.SubscriptionUserInfo, error) {
	cfg := c.normalized()
	if cfg.BaseURL == "" {
		return nil, nil, nil, &SubStoreError{Code: CodeSubStoreUnreachable, Message: "Sub-Store base URL is not configured"}
	}
	trace := &SubStoreTrace{Endpoint: cfg.BaseURL, Target: cfg.Target}
	start := time.Now()
	defer func() { trace.Duration = time.Since(start) }()

	var (
		body []byte
		hdr  http.Header
		err  error
	)
	if cfg.SubscriptionName != "" {
		trace.Mode = "download"
		endpoint := cfg.BaseURL + "/download/" + url.PathEscape(cfg.SubscriptionName) + "?target=" + url.QueryEscape(cfg.Target) + "&url=" + url.QueryEscape(subURL)
		trace.Endpoint = endpointWithoutQuery(endpoint)
		body, trace.HTTPStatus, hdr, err = doRequest(ctx, cfg, http.MethodGet, endpoint, nil)
		if err != nil {
			trace.OK = false
			return nil, trace, nil, err
		}
		if trace.HTTPStatus < 200 || trace.HTTPStatus >= 300 {
			trace.OK = false
			return nil, trace, nil, responseError(body, trace.HTTPStatus)
		}
		trace.OK = true
		subInfo, _ := ParseSubscriptionUserInfo(hdr.Get("Subscription-Userinfo"))
		return body, trace, subInfo, nil
	}

	trace.Mode = "preview"
	endpoint := cfg.BaseURL + "/api/preview/sub?target=" + url.QueryEscape(cfg.Target)
	trace.Endpoint = endpointWithoutQuery(endpoint)
	payload := map[string]any{
		"name":         "tideecho",
		"source":       "remote",
		"url":          subURL,
		"mergeSources": "",
	}
	encoded, _ := json.Marshal(payload)
	body, trace.HTTPStatus, hdr, err = doRequest(ctx, cfg, http.MethodPost, endpoint, encoded)
	if err != nil {
		trace.OK = false
		return nil, trace, nil, err
	}
	if trace.HTTPStatus < 200 || trace.HTTPStatus >= 300 {
		trace.OK = false
		return nil, trace, nil, responseError(body, trace.HTTPStatus)
	}
	converted, err := extractPreview(body)
	if err != nil {
		trace.OK = false
		return nil, trace, nil, err
	}
	trace.OK = true
	subInfo, _ := ParseSubscriptionUserInfo(hdr.Get("Subscription-Userinfo"))
	return converted, trace, subInfo, nil
}

// convertContent asks Sub-Store to parse and convert inline content.
func (c *SubStoreConfig) convertContent(ctx context.Context, content string) ([]byte, *SubStoreTrace, error) {
	cfg := c.normalized()
	if cfg.BaseURL == "" {
		return nil, nil, &SubStoreError{Code: CodeSubStoreUnreachable, Message: "Sub-Store base URL is not configured"}
	}
	trace := &SubStoreTrace{Endpoint: cfg.BaseURL, Target: cfg.Target, Mode: "preview"}
	start := time.Now()
	defer func() { trace.Duration = time.Since(start) }()
	endpoint := cfg.BaseURL + "/api/preview/sub?target=" + url.QueryEscape(cfg.Target)
	trace.Endpoint = endpointWithoutQuery(endpoint)
	payload := map[string]any{
		"name":         "tideecho",
		"source":       "local",
		"content":      content,
		"mergeSources": "",
	}
	encoded, _ := json.Marshal(payload)
	body, status, _, err := doRequest(ctx, cfg, http.MethodPost, endpoint, encoded)
	trace.HTTPStatus = status
	if err != nil {
		trace.OK = false
		return nil, trace, err
	}
	if status < 200 || status >= 300 {
		trace.OK = false
		return nil, trace, responseError(body, status)
	}
	converted, err := extractPreview(body)
	if err != nil {
		trace.OK = false
		return nil, trace, err
	}
	trace.OK = true
	return converted, trace, nil
}

func doRequest(ctx context.Context, cfg *SubStoreConfig, method, endpoint string, body []byte) ([]byte, int, http.Header, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, reader)
	if err != nil {
		return nil, 0, nil, &SubStoreError{Code: CodeSubStoreUnreachable, Message: "build Sub-Store request: " + err.Error()}
	}
	req.Header.Set("User-Agent", cfg.UserAgent)
	req.Header.Set("Accept", "application/json, text/yaml, text/plain")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, 0, nil, &SubStoreError{Code: CodeSubStoreUnreachable, Message: Redact("Sub-Store request failed: " + err.Error())}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, resp.StatusCode, resp.Header.Clone(), &SubStoreError{Code: CodeSubStoreUnreachable, HTTPStatus: resp.StatusCode, Message: Redact("read Sub-Store response: " + err.Error())}
	}
	return data, resp.StatusCode, resp.Header.Clone(), nil
}

func responseError(body []byte, status int) error {
	message := strings.TrimSpace(string(body))
	var env subStoreEnvelope
	if err := json.Unmarshal(body, &env); err == nil && env.Error != nil {
		message = env.Error.Message
		if env.Error.Details != "" {
			message += ": " + env.Error.Details
		}
	}
	if message == "" {
		message = "empty response"
	}
	if len(message) > 500 {
		message = message[:500] + "..."
	}
	// error.details can contain the encoded subscription URL and node secrets.
	message = Redact(message)
	return &SubStoreError{Code: CodeSubStoreResponse, HTTPStatus: status, Message: fmt.Sprintf("Sub-Store returned HTTP %d: %s", status, message)}
}

// extractPreview converts the preview/download envelope into a YAML or JSON
// document that parseYAMLNodes accepts.
func extractPreview(body []byte) ([]byte, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, &SubStoreError{Code: CodeOutputFormat, Message: "Sub-Store returned an empty response"}
	}
	if trimmed[0] == '{' {
		var env subStoreEnvelope
		if err := json.Unmarshal(trimmed, &env); err == nil {
			if env.Status == "failed" {
				message := "Sub-Store conversion failed"
				if env.Error != nil {
					message = env.Error.Message
					if env.Error.Details != "" {
						message += ": " + env.Error.Details
					}
				}
				return nil, &SubStoreError{Code: CodeSubStoreResponse, Message: Redact(message)}
			}
			if len(env.Data) > 0 {
				var payload previewPayload
				if err := json.Unmarshal(env.Data, &payload); err == nil && len(payload.Processed) > 0 {
					return normalizeProcessed(payload.Processed)
				}
			}
		}
	}
	// Plain Clash YAML (download mode) is returned as-is.
	return trimmed, nil
}

func normalizeProcessed(raw json.RawMessage) ([]byte, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return nil, &SubStoreError{Code: CodeOutputFormat, Message: "Sub-Store returned no processed proxies"}
	}
	switch trimmed[0] {
	case '[':
		var list []map[string]any
		if err := json.Unmarshal(trimmed, &list); err != nil {
			return nil, &SubStoreError{Code: CodeOutputFormat, Message: "Sub-Store processed payload is not a proxy list: " + err.Error()}
		}
		return json.Marshal(list)
	case '"':
		var text string
		if err := json.Unmarshal(trimmed, &text); err != nil {
			return nil, &SubStoreError{Code: CodeOutputFormat, Message: "Sub-Store processed string is invalid: " + err.Error()}
		}
		if strings.TrimSpace(text) == "" {
			return nil, &SubStoreError{Code: CodeOutputFormat, Message: "Sub-Store returned an empty proxy document"}
		}
		return []byte(text), nil
	case '{':
		var single map[string]any
		if err := json.Unmarshal(trimmed, &single); err != nil {
			return nil, &SubStoreError{Code: CodeOutputFormat, Message: "Sub-Store processed payload is invalid: " + err.Error()}
		}
		return json.Marshal([]map[string]any{single})
	default:
		return nil, &SubStoreError{Code: CodeOutputFormat, Message: "Sub-Store processed payload has unexpected type"}
	}
}

func endpointWithoutQuery(endpoint string) string {
	if u, err := url.Parse(endpoint); err == nil {
		u.RawQuery = ""
		return u.String()
	}
	return endpoint
}
