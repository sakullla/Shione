package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

// Default HTTP probe limits for service/custom probes.
const (
	DefaultServiceTimeout  = 8 * time.Second
	DefaultServiceMaxBytes = 256 << 10
	DefaultMaxRedirects    = 5
)

// FetchRequest is one HTTP probe handed to a Prober. Every connection the
// Prober opens must go through path; a Prober must never use the default
// transport.
type FetchRequest struct {
	URL    string
	Method string
	Header map[string]string
	// BodyBytes makes the Prober send a deterministic request body of the
	// given size (upload and script POST probes).
	BodyBytes  int64
	Body       string
	NoRedirect bool
	// FollowRedirects overrides redirect following when non-nil. When nil,
	// redirects are followed up to MaxRedirects (default 5) unless NoRedirect is true.
	FollowRedirects *bool
	MaxRedirects    int
	// MaxBytes limits how much of the response body is read. Zero means the
	// Prober default (256 KiB for service probes, 1 MiB for general fetches).
	MaxBytes int64
	Timeout  time.Duration
}

// shouldFollowRedirects resolves FollowRedirects and NoRedirect into one flag.
func (r FetchRequest) shouldFollowRedirects() bool {
	if r.FollowRedirects != nil {
		return *r.FollowRedirects
	}
	return !r.NoRedirect
}

// FetchResult is the raw observation. NodeErr is set when the connection to
// the target could not be established through the node (node failure);
// Err is any other error observed after a connection existed.
type FetchResult struct {
	StatusCode int
	Proto      string
	Host       string
	// FinalURL is the effective URL after following any HTTP redirects.
	FinalURL string
	// Length and Hash describe the (limited) response body.
	Length int
	Hash   string
	// Duration spans request start to headers received.
	Duration time.Duration
	Body     string
	// Header carries all normalized response headers (canonical names,
	// multi-value headers joined with "\n") for service and custom probe rules.
	Header map[string]string
	// Invalid marks a request the engine could not even construct.
	Invalid bool
	Err     error
	// NodeErr marks a failure establishing the connection through the node.
	// It is the only error class attributed to the node.
	NodeErr error
}

// HeaderValue looks up a response header using canonical/case-insensitive matching.
func (r FetchResult) HeaderValue(name string) string {
	if len(r.Header) == 0 {
		return ""
	}
	canonical := http.CanonicalHeaderKey(name)
	if v, ok := r.Header[canonical]; ok {
		return v
	}
	for k, v := range r.Header {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

// DirectProber is implemented by probers that can also query the backend's
// own network side (entry IP, hijack reference download). This is the only
// capability that dials without the node path and it is used solely by the
// entry-IP item and the hijack comparison reference; no exit, service or
// speed-transfer traffic uses it.
type DirectProber interface {
	FetchDirect(ctx context.Context, url string, timeout time.Duration) (FetchResult, error)
}

// echoProber supplies UDP echo replies through the node for testability;
// production implementations dial path.DialPacket themselves.
type echoProber interface {
	UDPReply(ctx context.Context, path NodePath, target *Target) (string, error)
}

// DNSProber is implemented by probers that can query a DNS echo server
// through the node for the DNS region item. The server maps answer addresses
// to regions via the target's configured table.
type DNSProber interface {
	// DNSServerRegion queries the echo DNS server over UDP through the node.
	// ok=false with a nil error means no target/table produced a region;
	// a non-nil error means the query itself failed.
	DNSServerRegion(ctx context.Context, path NodePath, targets []*Target) (region string, ok bool, err error)
}

// Prober executes service and echo HTTP logic. The native implementation
// obtains the HTTP client exclusively from path.HTTPClient so detection
// traffic is routed through the node. Tests inject fake responses.
type Prober interface {
	Fetch(ctx context.Context, path NodePath, req FetchRequest) (FetchResult, error)
}

// parseHTTPURL parses an http(s) target URL.
func parseHTTPURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(u.Scheme, "http") && u.Host != "" {
		return u, nil
	}
	return nil, fmt.Errorf("target %q must be an absolute http(s) URL", raw)
}

// hostOf returns the hostname of raw.
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// withPath replaces the path of raw, keeping scheme, host and query.
func withPath(raw, path string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.Path = path
	u.RawPath = ""
	return u.String()
}

// site returns the host:port dial address for raw.
func site(raw string) (string, error) {
	u, err := parseHTTPURL(raw)
	if err != nil {
		return "", err
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return net.JoinHostPort(host, port), nil
}

// hashBytes returns the short SHA-256 of content for comparisons.
func hashBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// firstFloat extracts the first numeric literal from text.
func firstFloat(text string) (float64, bool) {
	re := regexp.MustCompile(`-?\d+(?:\.\d+)?`)
	m := re.FindString(text)
	if m == "" {
		return 0, false
	}
	f, err := strconv.ParseFloat(m, 64)
	return f, err == nil
}

// fetch runs one probe through the engine prober. When the node connection
// would fail, the result carries NodeErr (node attribution); an HTTP server
// answering with any status is a valid observation.
func (r *run) fetch(ctx context.Context, req FetchRequest) FetchResult {
	prober := r.engine.Config.Prober
	if req.Method == "" {
		req.Method = http.MethodGet
	}
	if req.Timeout <= 0 {
		req.Timeout = r.engine.Config.SingleTimeout
	}
	if req.MaxBytes <= 0 {
		req.MaxBytes = 1 << 20
	}
	if _, err := parseHTTPURL(req.URL); err != nil {
		return FetchResult{Err: err, Invalid: true}
	}
	// The request context carries the same deadline as the client timeout so
	// a dial or handshake that ignores the client timeout (adapter-level
	// session setup) still ends within the single request budget.
	ctx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()
	start := r.engine.Config.Clock.Now()
	result, err := prober.Fetch(ctx, r.path, req)
	result.Duration = r.engine.Config.Clock.Now().Sub(start)
	if result.Host == "" {
		result.Host = hostOf(req.URL)
	}
	if result.FinalURL == "" {
		result.FinalURL = req.URL
	}
	if err != nil && result.Err == nil {
		result.Err = err
	}
	return result
}

// latencyRecord accumulates attempts of one latency item. Every attempt is one
// sample; a failed attempt is either a node dial failure or a timeout. The
// mutex keeps a record safe even if a selection repeats an item.
type latencyRecord struct {
	mu       sync.Mutex
	attempts []attempt
	totals   float64 // sum of ok sample durations in ms
}

type attempt struct {
	offset time.Duration
	ms     float64
	ok     bool
	// node means the attempt failed because the node could not dial; otherwise
	// a failure is a timeout.
	node bool
}

func (rec *latencyRecord) add(a attempt) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	rec.attempts = append(rec.attempts, a)
	if a.ok {
		rec.totals += a.ms
	}
}

// snapshot returns a copy of the attempts and the totals sum.
func (rec *latencyRecord) snapshot() ([]attempt, float64) {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	out := make([]attempt, len(rec.attempts))
	copy(out, rec.attempts)
	return out, rec.totals
}

// samples reports every attempt with its value in ms. Failed attempts keep
// the timeout duration so Count equals attempts and the RTT loss denominator
// stays visible.
func (rec *latencyRecord) samples() []model.Sample {
	attempts, _ := rec.snapshot()
	out := make([]model.Sample, len(attempts))
	for i, a := range attempts {
		out[i] = model.Sample{Offset: a.offset, Value: a.ms}
	}
	return out
}

// stats computes max/total/stddev and RTT loss (population stddev over
// successful durations; loss = attempts not completed / attempts). Attempts
// that failed because the node could not connect count in the denominator
// but are reported through AllNodeFailures for attribution.
func (rec *latencyRecord) stats() model.Stats {
	attempts, totals := rec.snapshot()
	var st model.Stats
	st.Count = len(attempts)
	if st.Count > 0 {
		// RTT loss = attempts that never completed (timeouts and node dial
		// failures) over all attempts.
		ok := 0
		for _, a := range attempts {
			if a.ok {
				ok++
			}
		}
		st.LossPercent = float64(st.Count-ok) * 100 / float64(st.Count)
	}

	vals := make([]float64, 0, st.Count)
	for _, a := range attempts {
		if a.ok {
			vals = append(vals, a.ms)
		}
	}
	if len(vals) == 0 {
		return st
	}
	sort.Float64s(vals)
	st.Min = vals[0]
	st.Max = vals[len(vals)-1]
	st.Total = totals
	st.Mean = totals / float64(len(vals))
	var sq float64
	for _, v := range vals {
		sq += (v - st.Mean) * (v - st.Mean)
	}
	st.StdDev = math.Sqrt(sq / float64(len(vals)))
	return st
}
