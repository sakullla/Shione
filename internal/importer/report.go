// Package importer converts subscription URLs, share links, line oriented
// files, base64 files, native Mihomo YAML and ClashMeta output into validated
// proxy nodes for the rest of TideEcho.
package importer

import (
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

// Kind is an import input form.
type Kind string

const (
	KindAuto            Kind = "auto"
	KindSubscriptionURL Kind = "subscription_url"
	KindShareLinks      Kind = "share_links"
	KindNativeYAML      Kind = "native_yaml"
	KindBase64File      Kind = "base64_file"
	KindClashMeta       Kind = "clash_meta"
)

// Failure codes are stable identifiers used by both user interfaces and the
// HTTP API. A report may contain several codes.
const (
	CodeSubscriptionFetch   = "subscription_fetch_failed"
	CodeContentUnparsable   = "content_unparsable"
	CodeOutputFormat        = "output_format_mismatch"
	CodeEmptyNodeSet        = "empty_node_set"
	CodeKernelRejected      = "kernel_rejected_config"
	CodeFilteredEmpty       = "filtered_empty"
	CodeProtocolUnsupported = "protocol_unsupported"
	CodeSubStoreUnreachable = "substore_unreachable"
	CodeSubStoreResponse    = "substore_bad_response"
	CodeInputTooLarge       = "input_too_large"
	CodeInvalidFilter       = "invalid_filter"
)

// Request is one import submission.
type Request struct {
	Kind Kind
	// URL is required for KindSubscriptionURL (and for KindAuto when Value
	// looks like an http(s) URL).
	URL string
	// Content holds inline share links, base64 text or YAML.
	Content string
	// FileName is used only for reporting.
	FileName string
}

// Validator checks that the proxy kernel accepts a raw configuration.
type Validator interface {
	Validate(raw map[string]any) error
}

// Options configures an Importer. The zero value is usable for native YAML.
type Options struct {
	// OnValidNode observes each kernel-validated candidate in source order before filtering.
	OnValidNode func(model.ProxyNode)
	Filter      model.Filter
	Validator   Validator
	SubStore    *SubStoreConfig
	Fetch       FetchConfig
}

// InvalidEntry describes one rejected entry in a mixed input. Index is the zero
// based parse position, Line is one based for line inputs. Message is redacted.
type InvalidEntry struct {
	Index    int    `json:"index"`
	Line     int    `json:"line,omitempty"`
	Name     string `json:"name,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

// Report is the structured result of one import. Failures are batch level;
// Invalid holds per-entry problems that did not discard the other entries.
type Report struct {
	Kind       Kind                        `json:"kind"`
	Source     string                      `json:"source,omitempty"`
	SubStore   *SubStoreTrace              `json:"substore,omitempty"`
	SubInfo    *model.SubscriptionUserInfo `json:"subscription_info,omitempty"`
	Recognized int                         `json:"recognized"`
	Valid      int                         `json:"valid"`
	Filtered   int                         `json:"filtered"`
	Nodes      []model.ProxyNode           `json:"nodes"`
	Invalid    []InvalidEntry              `json:"invalid,omitempty"`
	Failures   []model.Failure             `json:"failures,omitempty"`
	Warnings   []string                    `json:"warnings,omitempty"`
	Duplicates []string                    `json:"duplicate_names,omitempty"`
	// Resolver holds the hosts/dns settings of a full Mihomo configuration.
	// It can name private DoH servers, so it is never serialized with the
	// report; callers store it with the node snapshot only.
	Resolver *model.ResolverProfile `json:"-"`
}

// Failed reports whether no usable node reached the filter output.
func (r *Report) Failed() bool { return len(r.Failures) > 0 && r.Filtered == 0 }

// HasCode reports whether a batch level failure code is present.
func (r *Report) HasCode(code string) bool {
	for _, f := range r.Failures {
		if f.Code == code {
			return true
		}
	}
	return false
}

// AddFailure appends a redaction-safe batch failure.
func (r *Report) AddFailure(code, message string, owner model.FailureOwner) {
	r.Failures = append(r.Failures, model.Failure{Code: code, Message: Redact(message), Owner: owner})
}

// SubStoreTrace records the actual conversion request conditions. It never
// contains the encoded subscription URL or node credentials.
type SubStoreTrace struct {
	Endpoint   string        `json:"endpoint"`
	Mode       string        `json:"mode"`
	Target     string        `json:"target"`
	HTTPStatus int           `json:"http_status,omitempty"`
	Duration   time.Duration `json:"duration"`
	OK         bool          `json:"ok"`
}

var (
	// Greedy userinfo matching masks passwords that contain an unescaped '@'
	// while keeping the scheme and host visible.
	urlUserPattern = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)([^/\s]+)@`)
	// vmess and legacy ss/ssr links carry credentials inside a base64 payload
	// that has no userinfo separator.
	payloadPattern     = regexp.MustCompile(`(?i)\b(vmess|ss|ssr)://[A-Za-z0-9+/=_-]+`)
	querySecretPattern = regexp.MustCompile(`(?i)(password|passwd|pwd|uuid|psk|private[-_]?key|obfs[-_]?password|auth(?:[-_]?str)?|token|secret|key|credential|enrollment[-_]?code|code)=([^&\s"',}]+)`)
	httpPathPattern    = regexp.MustCompile(`(?i)\b(https?://[^/\s"'<>]+)(/[^\s"'<>]*)?`)
	jsonSecretPattern  = regexp.MustCompile(`(?i)("(?:password|passwd|pwd|uuid|psk|private[-_]?key|obfs[-_]?password|auth|auth-str|token|secret|key|credential|enrollment[-_]?code)"\s*:\s*")([^"]*)(")`)
	// Agent enrollment codes are recognizable by their prefix wherever they
	// appear, for example in a pasted command line.
	enrollmentCodePattern = regexp.MustCompile(`\bshn_[A-Za-z0-9_-]{8,}`)
	// "Authorization: Bearer|Enrollment <secret>" headers echoed in text.
	authHeaderPattern = regexp.MustCompile(`(?i)\b(bearer|enrollment)\s+[A-Za-z0-9._~+/=-]{16,}`)
)

// Redact removes credentials from error and diagnostic text. It is applied to
// every message that can reach logs, the API or a rendered report.
//
// Text is unescaped repeatedly before redacting so nested/composed URLs such as
// "url=https%3A%2F%2Fhost%2Fsub%3Ftoken%3D..." and double encoded values cannot
// bypass the filters. Unescaping changes the wording of logs but never retains
// the secret.
func Redact(text string) string {
	out := text
	for i := 0; i < 6; i++ {
		out = redactOnce(out)
		decoded, ok := unescapeOnce(out)
		if !ok {
			break
		}
		out = decoded
	}
	return redactOnce(out)
}

func redactOnce(text string) string {
	out := urlUserPattern.ReplaceAllString(text, "${1}***@")
	out = payloadPattern.ReplaceAllString(out, "${1}://***")
	out = querySecretPattern.ReplaceAllString(out, "${1}=***")
	out = jsonSecretPattern.ReplaceAllString(out, "${1}***${3}")
	out = enrollmentCodePattern.ReplaceAllString(out, "shn_***")
	out = authHeaderPattern.ReplaceAllString(out, "${1} ***")
	// Subscription paths often embed a token. Error text must not expose them.
	out = httpPathPattern.ReplaceAllString(out, "${1}/***")
	return out
}

func unescapeOnce(text string) (string, bool) {
	if !strings.Contains(text, "%") {
		return text, false
	}
	decoded, err := url.QueryUnescape(text)
	if err != nil || decoded == text {
		return text, false
	}
	return decoded, true
}

// HostRef returns a credential-free reference for a subscription URL.
func HostRef(raw string) string {
	raw = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "\ufeff"))
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return Redact(raw)
	}
	return u.Scheme + "://" + u.Host
}
