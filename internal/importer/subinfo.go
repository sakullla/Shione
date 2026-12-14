package importer

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

// subInfoTimeout bounds lightweight Subscription-Userinfo header lookups so a
// slow or unresponsive origin never stalls preview or import.
var subInfoTimeout = 5 * time.Second

// ParseSubscriptionUserInfo tolerantly parses an HTTP Subscription-Userinfo
// header value such as:
//
//	upload=123456; download=789012; total=10737418240; expire=1735689600
//
// Keys are matched case-insensitively, semicolon and comma separators are both
// accepted, and integer or floating/scientific values are supported. It returns
// (nil, false) when no recognized numeric field is present.
func ParseSubscriptionUserInfo(header string) (*model.SubscriptionUserInfo, bool) {
	raw := strings.TrimSpace(header)
	if raw == "" {
		return nil, false
	}
	var info model.SubscriptionUserInfo
	found := false
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ';' || r == ','
	})
	for _, part := range parts {
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(k))
		valStr := strings.TrimSpace(v)
		if valStr == "" || strings.EqualFold(valStr, "null") || strings.EqualFold(valStr, "none") {
			continue
		}
		n, ok := parseSubInfoInt64(valStr)
		if !ok {
			continue
		}
		if n < 0 {
			n = 0
		}
		switch key {
		case "upload":
			info.Upload = n
			found = true
		case "download":
			info.Download = n
			found = true
		case "total":
			info.Total = n
			found = true
		case "expire":
			info.Expire = n
			found = true
		}
	}
	if !found {
		return nil, false
	}
	return &info, true
}

func parseSubInfoInt64(s string) (int64, bool) {
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return n, true
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	if f > float64(math.MaxInt64) {
		return math.MaxInt64, true
	}
	return int64(math.Round(f)), true
}

// FetchSubInfo performs a lightweight, bounded-timeout lookup of the
// Subscription-Userinfo header for rawURL without downloading the full
// subscription body. It tries HEAD first and falls back to a header-only GET
// when HEAD is rejected or omits the header. It returns (nil, nil) when the
// server responds 2xx without a Subscription-Userinfo header.
func (i *Importer) FetchSubInfo(ctx context.Context, rawURL string) (*model.SubscriptionUserInfo, error) {
	var cfg FetchConfig
	if i != nil {
		cfg = i.opts.Fetch
	}
	return fetchSubInfoHeader(ctx, rawURL, cfg)
}

func fetchSubInfoHeader(ctx context.Context, rawURL string, cfg FetchConfig) (*model.SubscriptionUserInfo, error) {
	rawURL = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rawURL), "\ufeff"))
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("subscription URL must be an absolute http(s) URL")
	}

	ua := strings.TrimSpace(cfg.UserAgent)
	if ua == "" {
		ua = resolverOriginUserAgent
	}
	timeout := cfg.Timeout
	if timeout <= 0 || timeout > subInfoTimeout {
		timeout = subInfoTimeout
	}
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// Try HEAD first to avoid transferring the subscription body.
	info, status, headErr := probeSubInfoMethod(ctx, client, http.MethodHead, rawURL, ua)
	if headErr == nil && info != nil {
		return info, nil
	}
	// If HEAD failed with a transport/context error, only skip GET when the
	// caller's context is already done.
	if headErr != nil && ctx.Err() != nil {
		return nil, fmt.Errorf("fetch subscription info: %s", Redact(headErr.Error()))
	}
	// Many subscription providers reject HEAD (405/501/400/403/404) or only
	// attach Subscription-Userinfo on GET. Fall back to GET and close body
	// immediately after reading headers.
	if headErr != nil || status < 200 || status >= 300 || info == nil {
		getInfo, getStatus, getErr := probeSubInfoMethod(ctx, client, http.MethodGet, rawURL, ua)
		if getErr != nil {
			return nil, fmt.Errorf("fetch subscription info: %s", Redact(getErr.Error()))
		}
		if getStatus < 200 || getStatus >= 300 {
			return nil, fmt.Errorf("subscription returned HTTP %d", getStatus)
		}
		return getInfo, nil
	}
	return info, nil
}

func probeSubInfoMethod(ctx context.Context, client *http.Client, method, rawURL, ua string) (*model.SubscriptionUserInfo, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "*/*")
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 512))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, nil
	}
	info, _ := ParseSubscriptionUserInfo(resp.Header.Get("Subscription-Userinfo"))
	return info, resp.StatusCode, nil
}
