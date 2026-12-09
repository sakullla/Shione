package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tideecho/tideecho/internal/netinfo"
)

// Page describes pagination of a rendered report. The same page is applied to
// every rendered view so images can be produced deterministically.
type Page struct {
	Index      int `json:"index"`
	Size       int `json:"size"`
	Total      int `json:"total"`
	TotalPages int `json:"total_pages"`
}

// NewPage normalizes an index/size pair for total items.
func NewPage(index, size, total int) Page {
	if size <= 0 {
		size = 50
	}
	if index < 0 {
		index = 0
	}
	pages := 1
	if total > 0 {
		pages = 1 + (total-1)/size
	}
	if index >= pages {
		index = pages - 1
	}
	return Page{Index: index, Size: size, Total: total, TotalPages: pages}
}

// MetricView is one renderable metric. DisplayValue is preformatted from the
// stored value and unit; the renderer must not recompute statistics.
type MetricView struct {
	Entries       []netinfo.Network `json:"entrances,omitempty"`
	Network       *netinfo.Network  `json:"network,omitempty"`
	Summary       string            `json:"summary,omitempty"`
	ItemID        string            `json:"item_id"`
	BackendID     string            `json:"backend_id,omitempty"`
	Label         string            `json:"label"`
	Kind          MetricKind        `json:"kind"`
	Unit          Unit              `json:"unit"`
	Direction     Direction         `json:"direction"`
	Status        MeasurementStatus `json:"status"`
	HasValue      bool              `json:"has_value"`
	Value         float64           `json:"value"`
	DisplayValue  string            `json:"display_value"`
	HasText       bool              `json:"has_text,omitempty"`
	Text          string            `json:"text,omitempty"`
	ServiceRegion string            `json:"service_region,omitempty"`
	RegionSource  string            `json:"service_region_source,omitempty"`
	SiteRegion    string            `json:"site_region,omitempty"`
	Evidence      string            `json:"evidence,omitempty"`
	UnlockLevel   string            `json:"unlock_level,omitempty"`
	Reason        string            `json:"reason,omitempty"`
	// Detail is the raw technical message behind Reason, kept for a
	// collapsible "technical details" view. Empty when it equals Reason.
	Detail       string       `json:"detail,omitempty"`
	FailureOwner   FailureOwner `json:"failure_owner,omitempty"`
	Stats          *Stats       `json:"stats,omitempty"`
	Samples        []Sample     `json:"samples,omitempty"`
	Threads        int          `json:"threads,omitempty"`
	NATType        string       `json:"nat_type,omitempty"`
	IPQuality      *IPQuality   `json:"ip_quality,omitempty"`
	UnlockRelation string       `json:"unlock_relation,omitempty"`
	ExitRegion     string       `json:"exit_region,omitempty"`
}

// NodeView is one node block in a report page.
type NodeView struct {
	Entries  []netinfo.Network `json:"entries,omitempty"`
	Entrance string            `json:"entrance,omitempty"`
	NodeID   string            `json:"node_id"`
	Name     string            `json:"name"`
	Protocol string            `json:"protocol,omitempty"`
	Address  string            `json:"address,omitempty"`
	State    MeasurementStatus `json:"state"`
	Metrics  []MetricView      `json:"metrics"`
	// EntranceNote explains a missing entry attribution.
	EntranceNote string `json:"entrance_note,omitempty"`
}

// ItemView describes a selected test item and its display metadata. It lets the
// renderer show unselected, skipped and zero-valued items distinctly.
type ItemView struct {
	ItemID    string    `json:"item_id"`
	Label     string    `json:"label"`
	Unit      Unit      `json:"unit"`
	Direction Direction `json:"direction"`
	Selected  bool      `json:"selected"`
	Enabled   bool      `json:"enabled"`
}

// ReportView is the renderer input. It is derived from ResultSet only.
type ReportView struct {
	BackendNames map[string]string `json:"backend_names,omitempty"`
	TaskID       string            `json:"task_id"`
	Title        string            `json:"title"`
	State        TaskState         `json:"state"`
	Nodes        []NodeView        `json:"nodes"`
	Items        []ItemView        `json:"items"`
	Page         Page              `json:"page"`
	GeneratedAt  time.Time         `json:"generated_at"`
	Failure      *Failure          `json:"failure,omitempty"`
	// Stats counts nodes in the report's statistics semantics: pending and
	// canceled nodes are neither healthy nor issues.
	Stats ReportStats `json:"stats"`
}

// ReportStats are the node counts of a report view (one page).
type ReportStats struct {
	// Healthy nodes observed every selected item successfully.
	Healthy int `json:"healthy"`
	// Issues are nodes with at least one real failure (or a missing result
	// on a finished backend).
	Issues int `json:"issues"`
	// Completed nodes have a result for every cell.
	Completed int `json:"completed"`
	// Pending nodes still wait for a running backend.
	Pending int `json:"pending"`
	// Canceled nodes have cells that will never run because the task was
	// canceled.
	Canceled int `json:"canceled"`
}

// Report theme, language and node sort identifiers shared across report renderer,
// control API, Web UI and Telegram Bot.
const (
	ReportThemeLight = "light"
	ReportThemeDark  = "dark"
	ReportThemeOcean = "ocean"
	ReportThemePaper = "paper"

	ReportLangZH = "zh"
	ReportLangEN = "en"

	SortOriginal     = "original"
	SortName         = "name"
	SortLatencyAsc   = "latency_asc"
	SortDownloadDesc = "download_desc"
	SortUploadDesc   = "upload_desc"
	SortUnlocksDesc  = "unlocks_desc"

	ReportViewMatrix   = "matrix"
	ReportViewTopology = "topology"
)

// ReportThemes returns all supported report theme identifiers in canonical order.
func ReportThemes() []string {
	return []string{ReportThemeLight, ReportThemeDark, ReportThemeOcean, ReportThemePaper}
}

// ValidReportTheme reports whether theme is empty (unset/inherit) or one of the
// supported report themes (light, dark, ocean, paper).
func ValidReportTheme(theme string) bool {
	switch strings.ToLower(strings.TrimSpace(theme)) {
	case "", ReportThemeLight, ReportThemeDark, ReportThemeOcean, ReportThemePaper:
		return true
	default:
		return false
	}
}

// NormalizeReportTheme normalizes a report theme identifier to one of the
// supported themes (light, dark, ocean, paper), safely defaulting empty or
// unsupported values to ReportThemeLight.
func NormalizeReportTheme(theme string) string {
	switch strings.ToLower(strings.TrimSpace(theme)) {
	case ReportThemeDark:
		return ReportThemeDark
	case ReportThemeOcean:
		return ReportThemeOcean
	case ReportThemePaper:
		return ReportThemePaper
	default:
		return ReportThemeLight
	}
}

// NormalizeReportLang normalizes a report language code to "zh" or "en",
// safely defaulting empty or unsupported values to "zh".
func NormalizeReportLang(lang string) string {
	s := strings.ToLower(strings.TrimSpace(lang))
	if s == ReportLangEN || strings.HasPrefix(s, "en-") || strings.HasPrefix(s, "en_") {
		return ReportLangEN
	}
	return ReportLangZH
}

// ValidSortBy reports whether sortBy is empty (default) or one of the
// supported node sort orders.
func ValidSortBy(sortBy string) bool {
	switch strings.ToLower(strings.TrimSpace(sortBy)) {
	case "", SortOriginal, SortName, SortLatencyAsc, SortDownloadDesc, SortUploadDesc, SortUnlocksDesc:
		return true
	default:
		return false
	}
}

// ValidReportViewMode reports whether mode is empty (auto/default) or one of
// the supported report view modes ("matrix", "topology").
func ValidReportViewMode(mode string) bool {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", ReportViewMatrix, ReportViewTopology:
		return true
	default:
		return false
	}
}

// ReportPreferences holds cross-client PNG/view report appearance preferences.
// Zero/nil fields mean "inherit from lower-priority defaults".
// For HideColumns, nil means unset/inherit whereas a non-nil empty slice
// ([]string{}) explicitly overrides lower-priority defaults to show all columns.
type ReportPreferences struct {
	Scale       int      `json:"scale,omitempty"`
	Theme       string   `json:"theme,omitempty"`
	Title       string   `json:"title,omitempty"`
	Brand       string   `json:"brand,omitempty"`
	Footer      string   `json:"footer,omitempty"`
	HideColumns []string `json:"hide_columns,omitempty"`
	SortBy      string   `json:"sort_by,omitempty"`
	MaskIP      *bool    `json:"mask_ip,omitempty"`
	PageSize    int      `json:"page_size,omitempty"`
	ViewMode    string   `json:"view_mode,omitempty"`
}

type reportPreferencesJSON struct {
	Scale       int       `json:"scale,omitempty"`
	Theme       string    `json:"theme,omitempty"`
	Title       string    `json:"title,omitempty"`
	Brand       string    `json:"brand,omitempty"`
	Footer      string    `json:"footer,omitempty"`
	HideColumns *[]string `json:"hide_columns,omitempty"`
	SortBy      string    `json:"sort_by,omitempty"`
	MaskIP      *bool     `json:"mask_ip,omitempty"`
	PageSize    int       `json:"page_size,omitempty"`
	ViewMode    string    `json:"view_mode,omitempty"`
}

// MarshalJSON preserves the distinction between HideColumns == nil (omitted)
// and HideColumns == []string{} (emitted as "hide_columns":[]).
func (p ReportPreferences) MarshalJSON() ([]byte, error) {
	wire := reportPreferencesJSON{
		Scale:    p.Scale,
		Theme:    p.Theme,
		Title:    p.Title,
		Brand:    p.Brand,
		Footer:   p.Footer,
		SortBy:   p.SortBy,
		MaskIP:   p.MaskIP,
		PageSize: p.PageSize,
		ViewMode: p.ViewMode,
	}
	if p.HideColumns != nil {
		cols := p.HideColumns
		wire.HideColumns = &cols
	}
	return json.Marshal(wire)
}

// UnmarshalJSON maps omitted or null "hide_columns" to nil (unset/inherit)
// and explicit "hide_columns":[] to a non-nil empty slice (show all columns).
func (p *ReportPreferences) UnmarshalJSON(data []byte) error {
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return nil
	}
	var wire reportPreferencesJSON
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	p.Scale = wire.Scale
	p.Theme = wire.Theme
	p.Title = wire.Title
	p.Brand = wire.Brand
	p.Footer = wire.Footer
	p.SortBy = wire.SortBy
	p.MaskIP = wire.MaskIP
	p.PageSize = wire.PageSize
	p.ViewMode = wire.ViewMode
	if wire.HideColumns == nil || *wire.HideColumns == nil {
		p.HideColumns = nil
	} else {
		p.HideColumns = *wire.HideColumns
	}
	return nil
}

// IsEmpty reports whether all preference fields are unset (inherit everything).
// A non-nil empty HideColumns slice counts as explicitly set.
func (p ReportPreferences) IsEmpty() bool {
	return p.Scale == 0 &&
		strings.TrimSpace(p.Theme) == "" &&
		strings.TrimSpace(p.Title) == "" &&
		strings.TrimSpace(p.Brand) == "" &&
		strings.TrimSpace(p.Footer) == "" &&
		p.HideColumns == nil &&
		strings.TrimSpace(p.SortBy) == "" &&
		p.MaskIP == nil &&
		p.PageSize == 0 &&
		strings.TrimSpace(p.ViewMode) == ""
}

// Clone returns a deep copy of p, preserving nil vs non-nil empty HideColumns.
func (p ReportPreferences) Clone() ReportPreferences {
	out := p
	if p.HideColumns != nil {
		out.HideColumns = make([]string, len(p.HideColumns))
		copy(out.HideColumns, p.HideColumns)
	}
	if p.MaskIP != nil {
		v := *p.MaskIP
		out.MaskIP = &v
	}
	return out
}

// Validate checks scale, theme, sort order, page size and text length bounds.
func (p ReportPreferences) Validate() error {
	if p.Scale != 0 && p.Scale != 1 && p.Scale != 2 {
		return fmt.Errorf("scale: must be 1 or 2")
	}
	if !ValidReportTheme(p.Theme) {
		return fmt.Errorf("theme: must be light, dark, ocean, or paper")
	}
	if !ValidSortBy(p.SortBy) {
		return fmt.Errorf("sort_by: unsupported sort order %q", p.SortBy)
	}
	if !ValidReportViewMode(p.ViewMode) {
		return fmt.Errorf("view_mode: must be matrix or topology")
	}
	if p.PageSize < 0 || p.PageSize > 500 {
		return fmt.Errorf("page_size: must be between 0 and 500")
	}
	if utf8.RuneCountInString(strings.TrimSpace(p.Title)) > 120 {
		return fmt.Errorf("title: must be at most 120 characters")
	}
	if utf8.RuneCountInString(strings.TrimSpace(p.Brand)) > 64 {
		return fmt.Errorf("brand: must be at most 64 characters")
	}
	if utf8.RuneCountInString(strings.TrimSpace(p.Footer)) > 160 {
		return fmt.Errorf("footer: must be at most 160 characters")
	}
	return nil
}

// Normalized returns a trimmed/lowercased copy without filling unset fields.
// Non-nil HideColumns (including []string{}) remains non-nil after normalization.
func (p ReportPreferences) Normalized() ReportPreferences {
	out := p.Clone()
	out.Theme = strings.ToLower(strings.TrimSpace(out.Theme))
	out.Title = strings.TrimSpace(out.Title)
	out.Brand = strings.TrimSpace(out.Brand)
	out.Footer = strings.TrimSpace(out.Footer)
	out.SortBy = strings.ToLower(strings.TrimSpace(out.SortBy))
	out.ViewMode = strings.ToLower(strings.TrimSpace(out.ViewMode))
	if out.HideColumns != nil {
		clean := make([]string, 0, len(out.HideColumns))
		seen := make(map[string]struct{}, len(out.HideColumns))
		for _, col := range out.HideColumns {
			col = strings.TrimSpace(col)
			if col == "" {
				continue
			}
			if _, ok := seen[col]; ok {
				continue
			}
			seen[col] = struct{}{}
			clean = append(clean, col)
		}
		out.HideColumns = clean
	}
	return out
}

// Merge overlays non-zero fields of override onto p and returns the result.
// An explicit non-nil HideColumns (including []string{}) replaces p.HideColumns,
// while a nil HideColumns inherits p.HideColumns.
func (p ReportPreferences) Merge(override ReportPreferences) ReportPreferences {
	out := p.Clone()
	ov := override.Normalized()
	if ov.Scale != 0 {
		out.Scale = ov.Scale
	}
	if ov.Theme != "" && ValidReportTheme(ov.Theme) {
		out.Theme = ov.Theme
	}
	if ov.Title != "" {
		out.Title = ov.Title
	}
	if ov.Brand != "" {
		out.Brand = ov.Brand
	}
	if ov.Footer != "" {
		out.Footer = ov.Footer
	}
	if ov.HideColumns != nil {
		out.HideColumns = make([]string, len(ov.HideColumns))
		copy(out.HideColumns, ov.HideColumns)
	}
	if ov.SortBy != "" {
		out.SortBy = ov.SortBy
	}
	if ov.MaskIP != nil {
		v := *ov.MaskIP
		out.MaskIP = &v
	}
	if ov.PageSize > 0 {
		out.PageSize = ov.PageSize
	}
	if ov.ViewMode != "" && ValidReportViewMode(ov.ViewMode) {
		out.ViewMode = ov.ViewMode
	}
	return out
}

// DefaultReportPreferences returns the built-in report defaults (2x light, IP masked).
func DefaultReportPreferences() ReportPreferences {
	mask := true
	return ReportPreferences{
		Scale:  2,
		Theme:  ReportThemeLight,
		Brand:  "Shione",
		SortBy: SortOriginal,
		MaskIP: &mask,
	}
}
