package model

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"
)

// CustomProbeItemPrefix namespaces custom HTTP probe item IDs inside the
// service category so they share unlock summaries, badges and filtering.
const CustomProbeItemPrefix = "service.custom."

// Custom probe timeout bounds in seconds.
const (
	MinCustomProbeTimeoutSeconds     = 1
	DefaultCustomProbeTimeoutSeconds = 8
	MaxCustomProbeTimeoutSeconds     = 30
)

var customProbeIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)

// ProbeMatch defines one outcome tier (Restricted, Full or Partial) for a
// CustomProbe. Every non-empty condition in the tier must match (logical AND);
// an empty ProbeMatch never matches.
type ProbeMatch struct {
	StatusCodes []int  `json:"status_codes,omitempty"`
	BodyRegex   string `json:"body_regex,omitempty"`
	HeaderRegex string `json:"header_regex,omitempty"`
	URLRegex    string `json:"url_regex,omitempty"`
}

// Empty reports whether no match conditions are configured.
func (m ProbeMatch) Empty() bool {
	return len(m.StatusCodes) == 0 &&
		strings.TrimSpace(m.BodyRegex) == "" &&
		strings.TrimSpace(m.HeaderRegex) == "" &&
		strings.TrimSpace(m.URLRegex) == ""
}

// Validate checks status code bounds and regex compilation.
func (m ProbeMatch) Validate(field string) error {
	for _, code := range m.StatusCodes {
		if code < 100 || code > 599 {
			return fmt.Errorf("%s.status_codes: invalid HTTP status code %d", field, code)
		}
	}
	if pattern := strings.TrimSpace(m.BodyRegex); pattern != "" {
		if _, err := regexp.Compile(pattern); err != nil {
			return fmt.Errorf("%s.body_regex: %w", field, err)
		}
	}
	if pattern := strings.TrimSpace(m.HeaderRegex); pattern != "" {
		if _, err := regexp.Compile(pattern); err != nil {
			return fmt.Errorf("%s.header_regex: %w", field, err)
		}
	}
	if pattern := strings.TrimSpace(m.URLRegex); pattern != "" {
		if _, err := regexp.Compile(pattern); err != nil {
			return fmt.Errorf("%s.url_regex: %w", field, err)
		}
	}
	return nil
}

// Clone returns a deep copy of m.
func (m ProbeMatch) Clone() ProbeMatch {
	out := m
	if len(m.StatusCodes) > 0 {
		out.StatusCodes = append([]int(nil), m.StatusCodes...)
	}
	return out
}

// CustomProbe is an administrator-defined HTTP service unlock probe rule.
// Rules are evaluated in fixed priority order:
// node error/timeout -> Restricted -> Full -> Partial -> 429/challenge -> Unknown.
type CustomProbe struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	NameEN          string            `json:"name_en,omitempty"`
	Group           string            `json:"group,omitempty"`
	Description     string            `json:"description,omitempty"`
	Enabled         bool              `json:"enabled"`
	Order           int               `json:"order,omitempty"`
	URL             string            `json:"url"`
	Method          string            `json:"method,omitempty"`
	Headers         map[string]string `json:"headers,omitempty"`
	Body            string            `json:"body,omitempty"`
	FollowRedirects *bool             `json:"follow_redirects,omitempty"`
	TimeoutSeconds  int               `json:"timeout_seconds,omitempty"`

	Restricted         ProbeMatch `json:"restricted,omitempty"`
	Full               ProbeMatch `json:"full,omitempty"`
	Partial            ProbeMatch `json:"partial,omitempty"`
	RestrictedURLRegex string     `json:"restricted_url_regex,omitempty"`
	FullURLRegex       string     `json:"full_url_regex,omitempty"`
	PartialURLRegex    string     `json:"partial_url_regex,omitempty"`
	PartialLabel       string     `json:"partial_label,omitempty"`

	RegionRegex  string `json:"region_regex,omitempty"`
	RegionSource string `json:"region_source,omitempty"`
}

// ProbePresetPack groups curated region/category custom HTTP probe presets
// so administrators can browse and enable packs in one click.
type ProbePresetPack struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	NameEN      string        `json:"name_en,omitempty"`
	Region      string        `json:"region,omitempty"`
	Description string        `json:"description,omitempty"`
	Recommended bool          `json:"recommended,omitempty"`
	Probes      []CustomProbe `json:"probes"`
}

// ItemID returns the catalog item identifier ("service.custom.<id>").
func (p CustomProbe) ItemID() string {
	id := strings.TrimSpace(p.ID)
	if id == "" {
		return ""
	}
	return CustomProbeItemPrefix + id
}

// CustomProbeID extracts the custom probe ID from an item ID when it has the
// custom service prefix.
func CustomProbeID(itemID string) (string, bool) {
	if !strings.HasPrefix(itemID, CustomProbeItemPrefix) {
		return "", false
	}
	id := strings.TrimPrefix(itemID, CustomProbeItemPrefix)
	if id == "" {
		return "", false
	}
	return id, true
}

// ShouldFollowRedirects reports whether HTTP redirects should be followed.
// Nil defaults to true.
func (p CustomProbe) ShouldFollowRedirects() bool {
	if p.FollowRedirects == nil {
		return true
	}
	return *p.FollowRedirects
}

// EffectiveMethod returns the normalized HTTP method, defaulting to GET.
func (p CustomProbe) EffectiveMethod() string {
	method := strings.ToUpper(strings.TrimSpace(p.Method))
	if method == "" {
		return http.MethodGet
	}
	return method
}

// EffectiveTimeoutSeconds returns the configured timeout or the default (8s).
func (p CustomProbe) EffectiveTimeoutSeconds() int {
	if p.TimeoutSeconds <= 0 {
		return DefaultCustomProbeTimeoutSeconds
	}
	return p.TimeoutSeconds
}

// EffectiveRegionSource returns the normalized region source ("body", "header" or "url").
func (p CustomProbe) EffectiveRegionSource() string {
	src := strings.ToLower(strings.TrimSpace(p.RegionSource))
	if src == "" {
		return "body"
	}
	return src
}

// Clone returns a deep copy of p.
func (p CustomProbe) Clone() CustomProbe {
	out := p
	if p.FollowRedirects != nil {
		v := *p.FollowRedirects
		out.FollowRedirects = &v
	}
	if len(p.Headers) > 0 {
		out.Headers = make(map[string]string, len(p.Headers))
		for k, v := range p.Headers {
			out.Headers[k] = v
		}
	}
	out.Restricted = p.Restricted.Clone()
	out.Full = p.Full.Clone()
	out.Partial = p.Partial.Clone()
	return out
}

// CloneCustomProbes returns a deep copy of a probe slice.
func CloneCustomProbes(in []CustomProbe) []CustomProbe {
	if len(in) == 0 {
		return nil
	}
	out := make([]CustomProbe, len(in))
	for i, p := range in {
		out[i] = p.Clone()
	}
	return out
}

// Normalized returns a trimmed copy of p with default method/timeout/region_source applied.
func (p CustomProbe) Normalized() CustomProbe {
	out := p.Clone()
	out.ID = strings.TrimSpace(out.ID)
	out.Name = strings.TrimSpace(out.Name)
	out.NameEN = strings.TrimSpace(out.NameEN)
	out.Group = strings.TrimSpace(out.Group)
	out.Description = strings.TrimSpace(out.Description)
	out.URL = strings.TrimSpace(out.URL)
	out.Method = out.EffectiveMethod()
	if out.TimeoutSeconds <= 0 {
		out.TimeoutSeconds = DefaultCustomProbeTimeoutSeconds
	}
	out.PartialLabel = strings.TrimSpace(out.PartialLabel)
	out.RegionRegex = strings.TrimSpace(out.RegionRegex)
	if out.RegionRegex != "" || strings.TrimSpace(out.RegionSource) != "" {
		out.RegionSource = out.EffectiveRegionSource()
	}
	out.Restricted.BodyRegex = strings.TrimSpace(out.Restricted.BodyRegex)
	out.Restricted.HeaderRegex = strings.TrimSpace(out.Restricted.HeaderRegex)
	out.Restricted.URLRegex = strings.TrimSpace(out.Restricted.URLRegex)
	out.Full.BodyRegex = strings.TrimSpace(out.Full.BodyRegex)
	out.Full.HeaderRegex = strings.TrimSpace(out.Full.HeaderRegex)
	out.Full.URLRegex = strings.TrimSpace(out.Full.URLRegex)
	out.Partial.BodyRegex = strings.TrimSpace(out.Partial.BodyRegex)
	out.Partial.HeaderRegex = strings.TrimSpace(out.Partial.HeaderRegex)
	out.Partial.URLRegex = strings.TrimSpace(out.Partial.URLRegex)
	out.RestrictedURLRegex = strings.TrimSpace(out.RestrictedURLRegex)
	out.FullURLRegex = strings.TrimSpace(out.FullURLRegex)
	out.PartialURLRegex = strings.TrimSpace(out.PartialURLRegex)
	return out
}

// Validate checks every field of p against the custom probe contract.
func (p CustomProbe) Validate() error {
	id := strings.TrimSpace(p.ID)
	if !customProbeIDPattern.MatchString(id) {
		return fmt.Errorf("id: must match ^[a-z0-9][a-z0-9_-]{0,31}$")
	}
	name := strings.TrimSpace(p.Name)
	if name == "" {
		return fmt.Errorf("name: is required")
	}
	if utf8.RuneCountInString(name) > 64 {
		return fmt.Errorf("name: must be at most 64 characters")
	}
	if utf8.RuneCountInString(strings.TrimSpace(p.NameEN)) > 64 {
		return fmt.Errorf("name_en: must be at most 64 characters")
	}
	if utf8.RuneCountInString(strings.TrimSpace(p.Group)) > 32 {
		return fmt.Errorf("group: must be at most 32 characters")
	}
	rawURL := strings.TrimSpace(p.URL)
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("url: must be a valid http:// or https:// URL")
	}
	switch p.EffectiveMethod() {
	case http.MethodGet, http.MethodHead, http.MethodPost:
	default:
		return fmt.Errorf("method: must be GET, HEAD or POST")
	}
	for k, v := range p.Headers {
		key := strings.TrimSpace(k)
		if key == "" {
			return fmt.Errorf("headers: header name cannot be empty")
		}
		if strings.ContainsAny(k, "\r\n") || strings.ContainsAny(v, "\r\n") {
			return fmt.Errorf("headers: header %q contains newline", key)
		}
	}
	if p.TimeoutSeconds != 0 && (p.TimeoutSeconds < MinCustomProbeTimeoutSeconds || p.TimeoutSeconds > MaxCustomProbeTimeoutSeconds) {
		return fmt.Errorf("timeout_seconds: must be between %d and %d", MinCustomProbeTimeoutSeconds, MaxCustomProbeTimeoutSeconds)
	}
	if err := p.Restricted.Validate("restricted"); err != nil {
		return err
	}
	if err := p.Full.Validate("full"); err != nil {
		return err
	}
	if err := p.Partial.Validate("partial"); err != nil {
		return err
	}
	if pattern := strings.TrimSpace(p.RestrictedURLRegex); pattern != "" {
		if _, err := regexp.Compile(pattern); err != nil {
			return fmt.Errorf("restricted_url_regex: %w", err)
		}
	}
	if pattern := strings.TrimSpace(p.FullURLRegex); pattern != "" {
		if _, err := regexp.Compile(pattern); err != nil {
			return fmt.Errorf("full_url_regex: %w", err)
		}
	}
	if pattern := strings.TrimSpace(p.PartialURLRegex); pattern != "" {
		if _, err := regexp.Compile(pattern); err != nil {
			return fmt.Errorf("partial_url_regex: %w", err)
		}
	}
	hasRestricted := !p.Restricted.Empty() || strings.TrimSpace(p.RestrictedURLRegex) != ""
	hasFull := !p.Full.Empty() || strings.TrimSpace(p.FullURLRegex) != ""
	hasPartial := !p.Partial.Empty() || strings.TrimSpace(p.PartialURLRegex) != ""
	if !hasRestricted && !hasFull && !hasPartial {
		return fmt.Errorf("match: at least one of restricted, full or partial conditions is required")
	}
	if utf8.RuneCountInString(strings.TrimSpace(p.PartialLabel)) > 24 {
		return fmt.Errorf("partial_label: must be at most 24 characters")
	}
	if pattern := strings.TrimSpace(p.RegionRegex); pattern != "" {
		re, err := regexp.Compile(pattern)
		if err != nil {
			return fmt.Errorf("region_regex: %w", err)
		}
		if re.NumSubexp() < 1 {
			return fmt.Errorf("region_regex: must contain at least one capture group")
		}
	}
	if src := strings.ToLower(strings.TrimSpace(p.RegionSource)); src != "" {
		switch src {
		case "body", "header", "url":
		default:
			return fmt.Errorf("region_source: must be body, header or url")
		}
	}
	return nil
}

// ValidateCustomProbes validates a list of custom probes and rejects duplicate IDs.
func ValidateCustomProbes(probes []CustomProbe) error {
	seen := make(map[string]struct{}, len(probes))
	for i, p := range probes {
		if err := p.Validate(); err != nil {
			return fmt.Errorf("probe[%d] (%s): %w", i, strings.TrimSpace(p.ID), err)
		}
		id := strings.TrimSpace(p.ID)
		if _, dup := seen[id]; dup {
			return fmt.Errorf("probe[%d] (%s): duplicate probe id", i, id)
		}
		seen[id] = struct{}{}
	}
	return nil
}
