package importer

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// FetchConfig controls subscription downloads. Tests use a local httptest
// server; production keeps a bounded timeout and body size.
type FetchConfig struct {
	Client    *http.Client
	UserAgent string
	MaxBytes  int64
	Timeout   time.Duration
}

const (
	defaultMaxBytes  = 10 << 20
	defaultUserAgent = "TideEcho/0.1"
)

func (c FetchConfig) normalized() FetchConfig {
	if c.MaxBytes <= 0 {
		c.MaxBytes = defaultMaxBytes
	}
	if c.Timeout <= 0 {
		c.Timeout = 20 * time.Second
	}
	if c.UserAgent == "" {
		c.UserAgent = defaultUserAgent
	}
	if c.Client == nil {
		c.Client = &http.Client{Timeout: c.Timeout}
	}
	return c
}

type fetchResult struct {
	body []byte
	code string
	err  error
}

func fetchSubscription(ctx context.Context, rawURL string, cfg FetchConfig) fetchResult {
	cfg = cfg.normalized()
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fetchResult{code: CodeSubscriptionFetch, err: fmt.Errorf("subscription URL must be an absolute http(s) URL")}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return fetchResult{code: CodeSubscriptionFetch, err: fmt.Errorf("build subscription request: %w", err)}
	}
	req.Header.Set("User-Agent", cfg.UserAgent)
	req.Header.Set("Accept", "*/*")
	resp, err := cfg.Client.Do(req)
	if err != nil {
		return fetchResult{code: CodeSubscriptionFetch, err: fmt.Errorf("fetch subscription: %w", err)}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return fetchResult{code: CodeSubscriptionFetch, err: fmt.Errorf("subscription returned HTTP %d", resp.StatusCode)}
	}
	limited := io.LimitReader(resp.Body, cfg.MaxBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return fetchResult{code: CodeSubscriptionFetch, err: fmt.Errorf("read subscription body: %w", err)}
	}
	if int64(len(body)) > cfg.MaxBytes {
		return fetchResult{code: CodeInputTooLarge, err: fmt.Errorf("subscription body exceeds %d bytes", cfg.MaxBytes)}
	}
	return fetchResult{body: body}
}
