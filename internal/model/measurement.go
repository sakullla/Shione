package model

import (
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/netinfo"
)

// Unit is the measurement unit shown next to a value. The renderer converts
// and rounds; stored values are always in these units.
type Unit string

const (
	UnitMillisecond Unit = "ms"
	UnitSecond      Unit = "s"
	UnitMegabit     Unit = "Mbps"
	UnitByte        Unit = "bytes"
	UnitBytePerSec  Unit = "B/s"
	UnitCount       Unit = "count"
	UnitPercent     Unit = "%"
	UnitBoolean     Unit = "bool"
	UnitText        Unit = "text"
	UnitIP          Unit = "ip"
	UnitDegree      Unit = "deg"
	UnitNone        Unit = ""
)

// Direction describes the traffic direction of a measurement.
type Direction string

// PayloadBytes holds cumulative bandwidth-test payloads for a single attempt.
type PayloadBytes struct {
	DownloadBytes int64 `json:"download_bytes"`
	UploadBytes   int64 `json:"upload_bytes"`
}

const (
	DirectionNone      Direction = ""
	DirectionDownload  Direction = "download"
	DirectionUpload    Direction = "upload"
	DirectionRoundTrip Direction = "roundtrip"
)

// MeasurementStatus is the outcome of one item on one node.
type MeasurementStatus string

const (
	StatusSuccess     MeasurementStatus = "success"
	StatusFailed      MeasurementStatus = "failed"
	StatusTimeout     MeasurementStatus = "timeout"
	StatusUnsupported MeasurementStatus = "unsupported"
	StatusSkipped     MeasurementStatus = "skipped"
	StatusRestricted  MeasurementStatus = "restricted"
	StatusUnknown     MeasurementStatus = "unknown"
	// StatusPartial marks a node-level summary where some selected items
	// succeeded and others failed, or a service probe that achieved partial
	// unlock (for example Netflix Originals only).
	StatusPartial MeasurementStatus = "partial"
)

// Unlock level identifiers shared across API, Web and PNG report renderers.
const (
	UnlockFull        = "full"
	UnlockPartial     = "partial"
	UnlockRestricted  = "restricted"
	UnlockRateLimited = "rate_limited"
	UnlockChallenge   = "challenge"
	UnlockTimeout     = "timeout"
	UnlockFailed      = "failed"
	UnlockUnsupported = "unsupported"
	UnlockUnknown     = "unknown"
)

// STUN UDP NAT classification constants shared across engine, API, Web and PNG
// report renderers.
const (
	NATFullCone           = "full_cone"
	NATRestrictedCone     = "restricted_cone"
	NATPortRestrictedCone = "port_restricted_cone"
	NATSymmetric          = "symmetric"
	NATUDPBlocked         = "udp_blocked"
	NATUnsupported        = "unsupported"
	NATUnknown            = "unknown"
)

// Unlock relation constants comparing a node's exit IP country against a
// service's observed unlock region.
const (
	UnlockRelationNative      = "native"
	UnlockRelationCrossRegion = "cross_region"
)

// IPQuality holds structured multi-dimensional IP quality attributes parsed
// from JSON IP quality endpoints. Missing attributes stay nil or empty rather
// than being guessed.
type IPQuality struct {
	Score     *float64 `json:"score,omitempty"`
	RiskLevel string   `json:"risk_level,omitempty"`
	IPType    string   `json:"ip_type,omitempty"`
	Native    *bool    `json:"native,omitempty"`
	Proxy     *bool    `json:"proxy,omitempty"`
	VPN       *bool    `json:"vpn,omitempty"`
	Tor       *bool    `json:"tor,omitempty"`
	Tags      []string `json:"tags,omitempty"`
}

// Clone returns a deep copy of q, or nil when q is nil.
func (q *IPQuality) Clone() *IPQuality {
	if q == nil {
		return nil
	}
	cp := *q
	if q.Score != nil {
		v := *q.Score
		cp.Score = &v
	}
	if q.Native != nil {
		v := *q.Native
		cp.Native = &v
	}
	if q.Proxy != nil {
		v := *q.Proxy
		cp.Proxy = &v
	}
	if q.VPN != nil {
		v := *q.VPN
		cp.VPN = &v
	}
	if q.Tor != nil {
		v := *q.Tor
		cp.Tor = &v
	}
	if len(q.Tags) > 0 {
		cp.Tags = make([]string, len(q.Tags))
		copy(cp.Tags, q.Tags)
	}
	return &cp
}

// MetricKind groups metrics by their test category.
type MetricKind string

const (
	MetricLatency    MetricKind = "latency"
	MetricHTTP       MetricKind = "http"
	MetricDownload   MetricKind = "download"
	MetricUpload     MetricKind = "upload"
	MetricPacketLoss MetricKind = "packet_loss"
	MetricTopology   MetricKind = "topology"
	MetricService    MetricKind = "service"
	MetricScript     MetricKind = "script"
)

// Sample is one raw observation. Offset is relative to the start of the test.
// Rendering never recomputes statistics from samples.
type Sample struct {
	Offset time.Duration `json:"offset"`
	Value  float64       `json:"value"`
}

// Stats summarizes a sample series. LossPercent uses the attempted denominator
// and stays 0 when not applicable.
type Stats struct {
	Count       int     `json:"count"`
	Min         float64 `json:"min"`
	Max         float64 `json:"max"`
	Mean        float64 `json:"mean"`
	Total       float64 `json:"total"`
	StdDev      float64 `json:"stddev"`
	Peak        float64 `json:"peak"`
	LossPercent float64 `json:"loss_percent"`
}

// Measurement is one stored observation. Zero values are valid results and
// are distinguished from failures by Status and HasValue.
type Measurement struct {
	Diagnostic    *diagnostics.Observation `json:"diagnostic,omitempty"`
	Entries       []netinfo.Network        `json:"entrances,omitempty"`
	Network       *netinfo.Network         `json:"network,omitempty"`
	SiteRegion    string                   `json:"site_region,omitempty"`
	RegionSource  string                   `json:"service_region_source,omitempty"`
	ServiceRegion string                   `json:"service_region,omitempty"`
	Evidence      string                   `json:"evidence,omitempty"`
	PartialLabel  string                   `json:"partial_label,omitempty"`
	// PayloadBytes counts only the upload request or download response body.
	// It remains available when a partially transferred measurement fails.
	PayloadBytes int64 `json:"payload_bytes,omitempty"`
	// Threads records the effective concurrency used by a bandwidth download or
	// upload measurement. Zero in legacy records means unspecified (1 thread).
	Threads int `json:"threads,omitempty"`
	// NATType classifies a STUN UDP NAT detection result.
	NATType string `json:"nat_type,omitempty"`
	// IPQuality carries structured IP quality attributes parsed from JSON
	// network.ip_risk responses.
	IPQuality *IPQuality `json:"ip_quality,omitempty"`
	// UnlockRelation compares a service measurement's ServiceRegion against
	// ExitRegion ("native" or "cross_region"). Populated in public views.
	UnlockRelation string `json:"unlock_relation,omitempty"`
	// ExitRegion is the 2-letter ISO country code of the node's exit IP used
	// when computing UnlockRelation (never an IP address).
	ExitRegion string `json:"exit_region,omitempty"`
	TaskID     string `json:"task_id"`
	NodeID     string `json:"node_id"`
	BackendID  string `json:"backend_id"`
	ItemID     string `json:"item_id"`

	Kind         MetricKind        `json:"kind"`
	Unit         Unit              `json:"unit"`
	Direction    Direction         `json:"direction"`
	Status       MeasurementStatus `json:"status"`
	FailureOwner FailureOwner      `json:"failure_owner,omitempty"`

	HasValue bool     `json:"has_value"`
	Value    float64  `json:"value"`
	Samples  []Sample `json:"samples,omitempty"`
	Stats    *Stats   `json:"stats,omitempty"`

	// HasText/Text carry textual observations such as IP, region, UDP type or
	// a service conclusion. They stay separate from Message so a renderer can
	// distinguish an empty result from a failure reason.
	HasText bool   `json:"has_text,omitempty"`
	Text    string `json:"text,omitempty"`
	// ScriptColor and ScriptBackground carry optional visual color hints
	// returned by MiaoSpeed/koipy scripts (e.g. "#ffffff", "#22c55e", "rgb(...)").
	ScriptColor      string `json:"script_color,omitempty"`
	ScriptBackground string `json:"script_background,omitempty"`

	Message string `json:"message,omitempty"`
	// Reason and ReasonEN are the user-facing explanation of a failed or
	// inconclusive observation, mapped from Message (which stays the raw
	// technical detail). They are filled by the public result view only.
	Reason   string `json:"reason,omitempty"`
	ReasonEN string `json:"reason_en,omitempty"`
	// NetworkNote explains why an entry/exit observation has no region or
	// network attribution (for example "未配置地区库"). Public view only.
	NetworkNote string `json:"network_note,omitempty"`
	// NetworkNoteEN is the English text of NetworkNote.
	NetworkNoteEN string    `json:"network_note_en,omitempty"`
	TestedAt      time.Time `json:"tested_at"`
	// Attempt is the monotonically increasing execution attempt. A stale
	// attempt must never overwrite a newer result.
	Attempt int `json:"attempt"`
}

// ReportMeta carries task-level execution metadata surfaced on API results and
// rendered into report footers. Missing or legacy fields remain zero and are
// omitted from JSON and rendered footers.
type ReportMeta struct {
	AppVersion        string            `json:"app_version,omitempty"`
	BackendVersions   map[string]string `json:"backend_versions,omitempty"`
	ElapsedSeconds    float64           `json:"elapsed_seconds,omitempty"`
	HasElapsed        bool              `json:"has_elapsed,omitempty"`
	TotalTrafficBytes int64             `json:"total_traffic_bytes,omitempty"`
	DownloadThreads   int               `json:"download_threads,omitempty"`
	UploadThreads     int               `json:"upload_threads,omitempty"`
	PingCount         int               `json:"ping_count,omitempty"`
	FilterSummary     string            `json:"filter_summary,omitempty"`
	SortBy            string            `json:"sort_by,omitempty"`
}

// Clone returns a deep copy of m, or nil when m is nil.
func (m *ReportMeta) Clone() *ReportMeta {
	if m == nil {
		return nil
	}
	cp := *m
	if len(m.BackendVersions) > 0 {
		cp.BackendVersions = make(map[string]string, len(m.BackendVersions))
		for k, v := range m.BackendVersions {
			cp.BackendVersions[k] = v
		}
	} else {
		cp.BackendVersions = nil
	}
	return &cp
}

// IsEmpty reports whether m is nil or has no populated metadata fields.
func (m *ReportMeta) IsEmpty() bool {
	if m == nil {
		return true
	}
	return strings.TrimSpace(m.AppVersion) == "" &&
		len(m.BackendVersions) == 0 &&
		!m.HasElapsed &&
		m.ElapsedSeconds == 0 &&
		m.TotalTrafficBytes == 0 &&
		m.DownloadThreads == 0 &&
		m.UploadThreads == 0 &&
		m.PingCount == 0 &&
		strings.TrimSpace(m.FilterSummary) == "" &&
		strings.TrimSpace(m.SortBy) == ""
}

// ResultSet is the structured API result for one task. NodeOrder preserves the
// submission order and SelectedItems preserves the user selection, including
// items that were not executed or produced no value.
type ResultSet struct {
	BackendNames  map[string]string            `json:"backend_names,omitempty"`
	NodeEntrances map[string][]netinfo.Network `json:"node_entrances,omitempty"`
	TaskID        string                       `json:"task_id"`
	State         TaskState                    `json:"state"`
	NodeOrder     []string                     `json:"node_order"`
	NodeProtocols map[string]string            `json:"node_protocols,omitempty"`
	NodeNames     map[string]string            `json:"node_names"`
	SelectedItems []string                     `json:"selected_items"`
	Backends      []string                     `json:"backends"`
	// Selection restores which items were offered/selected and which were
	// disabled (R5) from the same record as the measurements.
	Selection    ItemSelection `json:"selection,omitempty"`
	Measurements []Measurement `json:"measurements"`
	Failure      *Failure      `json:"failure,omitempty"`
	GeneratedAt  time.Time     `json:"generated_at"`
	// Meta holds optional task-level execution metadata surfaced on API
	// results and report footers. Nil on legacy records.
	Meta *ReportMeta `json:"meta,omitempty"`
	// BackendStates is the run state of each task backend. Report views use
	// it to tell a cell that is still pending, canceled or skipped from one
	// the backend did not return. Results without it render missing cells
	// as before.
	BackendStates map[string]BackendOutcome `json:"backend_states,omitempty"`
	// NodeEntranceNotes explains, per node, why no entry attribution is shown
	// (domain entry without entry resolution, failed resolution, no geo
	// database).
	NodeEntranceNotes map[string]string `json:"node_entrance_notes,omitempty"`
	// NodeEntranceNotesEN holds the English text of NodeEntranceNotes.
	NodeEntranceNotesEN map[string]string `json:"node_entrance_notes_en,omitempty"`
}

// Backend run states as seen by report views.
const (
	BackendRunPending   = "pending"
	BackendRunRunning   = "running"
	BackendRunCompleted = "completed"
	BackendRunFailed    = "failed"
	BackendRunCanceled  = "canceled"
)

// BackendOutcome summarizes one backend run for report rendering. State is
// one of the BackendRun* values; Reason is the localized explanation when the
// run ended without results (skipped, offline, failed) and Detail its raw
// technical message.
type BackendOutcome struct {
	State    string `json:"state"`
	Code     string `json:"code,omitempty"`
	Reason   string `json:"reason,omitempty"`
	ReasonEN string `json:"reason_en,omitempty"`
	Detail   string `json:"detail,omitempty"`
	// Notice/NoticeEN explain a caveat of a run that may still have
	// completed, for example a backend that resolved node servers with its
	// own DNS instead of the subscription DNS settings.
	Notice   string `json:"notice,omitempty"`
	NoticeEN string `json:"notice_en,omitempty"`
}

// Active reports whether the backend may still deliver results.
func (o BackendOutcome) Active() bool {
	return o.State == BackendRunPending || o.State == BackendRunRunning
}

// Find returns the first measurement matching node/item/backend.
func (r ResultSet) Find(nodeID, itemID, backendID string) (Measurement, bool) {
	for _, m := range r.Measurements {
		if m.NodeID == nodeID && m.ItemID == itemID && (backendID == "" || m.BackendID == backendID) {
			return m, true
		}
	}
	return Measurement{}, false
}

// The provider fields have different meanings across products. Keep the scope
// in the public result even when playback or generation could not be verified.
func (m *Measurement) DescribeServiceRegion() {
	if !strings.HasPrefix(m.ItemID, "service.") {
		return
	}
	if m.SiteRegion != "" {
		suffix := "站点入口 " + m.SiteRegion
		if strings.HasSuffix(m.Text, suffix) {
			m.Text = strings.TrimSuffix(m.Text, suffix) + "站点入口 " + netinfo.Region(m.SiteRegion)
		}
	}
	if m.ServiceRegion == "" {
		return
	}
	if m.RegionSource == "" {
		sources := map[string]string{
			"service.youtube":  "网页市场",
			"service.disney":   "服务区域",
			"service.netflix":  "目录地区",
			"service.tiktok":   "站点 Cookie",
			"service.spotify":  "注册市场",
			"service.chatgpt":  "站点入口",
			"service.openai":   "站点入口",
			"service.claude":   "站点入口",
			"service.copilot":  "站点市场",
			"service.viu":      "服务区域",
			"service.bilibili": "服务区域",
		}
		m.RegionSource = sources[m.ItemID]
		if m.RegionSource == "" && m.ItemID == CustomProbeItemPrefix+"steam_currency" {
			m.RegionSource = "商店货币"
		}
		if m.RegionSource == "" && strings.HasPrefix(m.ItemID, CustomProbeItemPrefix) {
			m.RegionSource = "自定义探测"
		}
	}
	if strings.HasSuffix(m.Text, " "+m.ServiceRegion) {
		head := strings.TrimSuffix(m.Text, " "+m.ServiceRegion)
		if strings.HasSuffix(head, "·") && m.RegionSource != "" {
			head += " " + m.RegionSource
		}
		m.Text = head + " " + netinfo.Region(m.ServiceRegion)
	}
}

// ReviewServiceEvidence ensures legacy unverified network observations are not
// presented as verified service unlocks while accepting lightweight HTTP/API,
// custom probe and historical verified evidence.
func ReviewServiceEvidence(m *Measurement) {
	if !strings.HasPrefix(m.ItemID, "service.") {
		return
	}
	if m.Status != StatusSuccess && m.Status != StatusPartial && m.Status != StatusRestricted {
		return
	}
	valid := false
	switch m.Evidence {
	case "http_probe_full":
		valid = m.Status == StatusSuccess
	case "http_probe_originals", "http_probe_partial":
		valid = m.Status == StatusPartial
	case "http_probe_custom":
		valid = strings.HasPrefix(m.ItemID, CustomProbeItemPrefix) &&
			(m.Status == StatusSuccess || m.Status == StatusPartial || m.Status == StatusRestricted)
	case "http_probe_restricted":
		valid = m.Status == StatusRestricted
	case "responses_challenge":
		valid = m.ItemID == "service.openai" && m.Status == StatusSuccess
	case "web_chat_challenge":
		valid = (m.ItemID == "service.chatgpt" || m.ItemID == "service.claude" || m.ItemID == "service.copilot") && m.Status == StatusSuccess
	case "video_time_advanced":
		valid = (m.ItemID == "service.youtube" || m.ItemID == "service.bilibili" || m.ItemID == "service.tiktok") && m.Status == StatusSuccess
	case "article_extract":
		valid = m.ItemID == "service.wikipedia" && m.Status == StatusSuccess
	case "explicit_region_denial":
		valid = m.Status == StatusRestricted
	}
	if !valid {
		m.Status = StatusUnknown
		m.Text = "功能未验证 · 地区未披露"
		m.HasText = true
		m.HasValue = false
		m.Evidence = ""
		m.ServiceRegion = ""
		m.PartialLabel = ""
		m.Message = "历史记录缺少服务功能或地区限制证据"
		m.FailureOwner = OwnerService
	}
}

// UnlockLevel classifies a service measurement into a stable semantic level
// shared across API, Web UI and PNG report renderers.
func (m Measurement) UnlockLevel() string {
	if !strings.HasPrefix(m.ItemID, "service.") {
		return ""
	}
	switch m.Status {
	case StatusSuccess:
		if m.Evidence != "" {
			return UnlockFull
		}
		return UnlockUnknown
	case StatusPartial:
		return UnlockPartial
	case StatusRestricted:
		return UnlockRestricted
	case StatusTimeout:
		return UnlockTimeout
	case StatusFailed:
		return UnlockFailed
	case StatusUnsupported, StatusSkipped:
		return UnlockUnsupported
	default:
		lowerMsg := strings.ToLower(m.Message)
		switch {
		case strings.Contains(m.Message, "限流") || strings.Contains(lowerMsg, "rate limit") || strings.Contains(lowerMsg, "too many requests") || strings.Contains(lowerMsg, "429"):
			return UnlockRateLimited
		case strings.Contains(m.Message, "人机") ||
			strings.Contains(m.Message, "风控") ||
			strings.Contains(m.Message, "验证") ||
			strings.Contains(m.Message, "登录") ||
			strings.Contains(m.Message, "密钥") ||
			strings.Contains(lowerMsg, "captcha") ||
			strings.Contains(lowerMsg, "challenge") ||
			strings.Contains(lowerMsg, "login") ||
			strings.Contains(lowerMsg, "api key"):
			return UnlockChallenge
		default:
			return UnlockUnknown
		}
	}
}

// UnlockSummary keeps the matrix concise; Text and Message retain the evidence.
func (m Measurement) UnlockSummary() string {
	return m.UnlockSummaryLang(ReportLangZH)
}

// UnlockSummaryLang formats a concise service unlock summary in the requested
// language ("zh" or "en").
func (m Measurement) UnlockSummaryLang(lang string) string {
	if !strings.HasPrefix(m.ItemID, "service.") {
		return ""
	}
	en := NormalizeReportLang(lang) == ReportLangEN
	status := "未知"
	if en {
		status = "Unknown"
	}
	switch m.Status {
	case StatusSuccess:
		if m.Evidence == "article_extract" {
			if en {
				status = "Readable"
			} else {
				status = "可读"
			}
		} else if m.Evidence != "" {
			if en {
				status = "Unlocked"
			} else {
				status = "解锁"
			}
		}
	case StatusPartial:
		if label := strings.TrimSpace(m.PartialLabel); label != "" {
			if en {
				status = translatePartialLabelEN(label)
			} else {
				status = label
			}
		} else if en {
			status = "Originals"
		} else {
			status = "仅自制"
		}
	case StatusRestricted:
		if en {
			status = "Restricted"
		} else {
			status = "地区受限"
		}
	case StatusTimeout:
		if en {
			status = "Timeout"
		} else {
			status = "超时"
		}
	case StatusFailed:
		if en {
			status = "Failed"
		} else {
			status = "失败"
		}
	case StatusUnsupported, StatusSkipped:
		status = "N/A"
	default:
		lowerMsg := strings.ToLower(m.Message)
		switch {
		case strings.Contains(m.Message, "限流") || strings.Contains(lowerMsg, "rate limit") || strings.Contains(lowerMsg, "429"):
			if en {
				status = "Rate Ltd"
			} else {
				status = "限流"
			}
		case strings.Contains(m.Message, "人机") || strings.Contains(m.Message, "风控") || strings.Contains(m.Message, "验证") || strings.Contains(lowerMsg, "captcha") || strings.Contains(lowerMsg, "challenge"):
			if en {
				status = "Challenge"
			} else {
				status = "需验证"
			}
		case strings.Contains(m.Message, "登录") || strings.Contains(lowerMsg, "login"):
			if en {
				status = "Login Req"
			} else {
				status = "需登录"
			}
		case strings.Contains(m.Message, "密钥") || strings.Contains(lowerMsg, "api key"):
			if en {
				status = "Key Req"
			} else {
				status = "需密钥"
			}
		}
	}
	if m.ServiceRegion != "" {
		if code := netinfo.CanonicalCountry(m.ServiceRegion); code != "" {
			if flag := netinfo.Flag(code); flag != "" {
				status += " " + flag + " " + code
			} else {
				status += " " + code
			}
		} else if badge := netinfo.CurrencyBadge(m.ServiceRegion); badge != "" {
			status += " " + badge
		} else {
			status += " " + m.ServiceRegion
		}
	}
	return strings.TrimSpace(status)
}

func translatePartialLabelEN(label string) string {
	trimmed := strings.TrimSpace(label)
	switch trimmed {
	case "仅自制", "仅自制剧":
		return "Originals"
	case "仅预告", "仅预告片":
		return "Trailers"
	case "仅网页", "仅网页可用":
		return "Web Only"
	case "仅大陆":
		return "Mainland"
	case "仅海外", "仅海外内容":
		return "Overseas"
	case "仅限台湾", "仅台湾":
		return "TW Only"
	case "仅限日本", "仅日本":
		return "JP Only"
	case "仅限港澳台":
		return "HK/MO/TW"
	case "部分解锁", "部分可用":
		return "Partial"
	default:
		if hasCJKRunes(trimmed) {
			return "Partial"
		}
		return trimmed
	}
}

func hasCJKRunes(s string) bool {
	for _, r := range s {
		if (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) || (r >= 0x3000 && r <= 0x303F) || (r >= 0xFF00 && r <= 0xFFEF) {
			return true
		}
	}
	return false
}
