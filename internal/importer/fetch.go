package importer

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/tideecho/tideecho/internal/model"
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
		// Providers return the full Mihomo YAML document (including hosts, dns
		// and transport fields) to Clash/Mihomo agents, and often a bare
		// share-link list without DNS settings to unknown agents.
		c.UserAgent = resolverOriginUserAgent
	}
	if c.Client == nil {
		c.Client = &http.Client{Timeout: c.Timeout}
	}
	return c
}

// resolverOriginUserAgent is sent when the original subscription is read
// only for its hosts/dns settings after Sub-Store converted it. Providers
// return the full Mihomo YAML document (with hosts and dns) to Clash/Mihomo
// clients, and often a bare share-link list to unknown agents.
const resolverOriginUserAgent = "clash.meta"

// resolverOriginTimeout bounds that extra read: the nodes are already
// imported, so a slow provider only costs the warning, not the import.
var resolverOriginTimeout = 8 * time.Second

// fetchResolverOrigin reads the original subscription document for its
// hosts/dns settings, with a Mihomo-style User-Agent and a short timeout.
func fetchResolverOrigin(ctx context.Context, rawURL string, cfg FetchConfig) fetchResult {
	cfg.UserAgent = resolverOriginUserAgent
	if cfg.Timeout <= 0 || cfg.Timeout > resolverOriginTimeout {
		cfg.Timeout = resolverOriginTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	return fetchSubscription(ctx, rawURL, cfg)
}

type fetchResult struct {
	body    []byte
	subInfo *model.SubscriptionUserInfo
	code    string
	err     error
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
	subInfo, _ := ParseSubscriptionUserInfo(resp.Header.Get("Subscription-Userinfo"))
	limited := io.LimitReader(resp.Body, cfg.MaxBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return fetchResult{code: CodeSubscriptionFetch, err: fmt.Errorf("read subscription body: %w", err)}
	}
	if int64(len(body)) > cfg.MaxBytes {
		return fetchResult{code: CodeInputTooLarge, err: fmt.Errorf("subscription body exceeds %d bytes", cfg.MaxBytes)}
	}
	return fetchResult{body: body, subInfo: subInfo}
}
