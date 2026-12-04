package model

import (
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
	Entries      []netinfo.Network `json:"entrances,omitempty"`
	Network      *netinfo.Network  `json:"network,omitempty"`
	Summary      string            `json:"summary,omitempty"`
	ItemID       string            `json:"item_id"`
	BackendID    string            `json:"backend_id,omitempty"`
	Label        string            `json:"label"`
	Kind         MetricKind        `json:"kind"`
	Unit         Unit              `json:"unit"`
	Direction    Direction         `json:"direction"`
	Status       MeasurementStatus `json:"status"`
	HasValue     bool              `json:"has_value"`
	Value        float64           `json:"value"`
	DisplayValue string            `json:"display_value"`
	HasText       bool         `json:"has_text,omitempty"`
	Text          string       `json:"text,omitempty"`
	ServiceRegion string       `json:"service_region,omitempty"`
	RegionSource  string       `json:"service_region_source,omitempty"`
	SiteRegion    string       `json:"site_region,omitempty"`
	Evidence      string       `json:"evidence,omitempty"`
	UnlockLevel   string       `json:"unlock_level,omitempty"`
	Reason        string       `json:"reason,omitempty"`
	FailureOwner  FailureOwner `json:"failure_owner,omitempty"`
	Stats         *Stats       `json:"stats,omitempty"`
	Samples       []Sample     `json:"samples,omitempty"`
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
}

// Report theme and node sort identifiers shared across report renderer,
// control API, Web UI and Telegram Bot.
const (
	ReportThemeLight = "light"
	ReportThemeDark  = "dark"

	SortOriginal     = "original"
	SortName         = "name"
	SortLatencyAsc   = "latency_asc"
	SortDownloadDesc = "download_desc"
	SortUploadDesc   = "upload_desc"
	SortUnlocksDesc  = "unlocks_desc"
)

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

// ReportPreferences holds cross-client PNG/view report appearance preferences.
// Zero/nil fields mean "inherit from lower-priority defaults".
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
}

// Clone returns a deep copy of p.
func (p ReportPreferences) Clone() ReportPreferences {
	out := p
	if len(p.HideColumns) > 0 {
		out.HideColumns = append([]string(nil), p.HideColumns...)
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
	if theme := strings.ToLower(strings.TrimSpace(p.Theme)); theme != "" && theme != ReportThemeLight && theme != ReportThemeDark {
		return fmt.Errorf("theme: must be light or dark")
	}
	if !ValidSortBy(p.SortBy) {
		return fmt.Errorf("sort_by: unsupported sort order %q", p.SortBy)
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
func (p ReportPreferences) Normalized() ReportPreferences {
	out := p.Clone()
	out.Theme = strings.ToLower(strings.TrimSpace(out.Theme))
	out.Title = strings.TrimSpace(out.Title)
	out.Brand = strings.TrimSpace(out.Brand)
	out.Footer = strings.TrimSpace(out.Footer)
	out.SortBy = strings.ToLower(strings.TrimSpace(out.SortBy))
	if len(out.HideColumns) > 0 {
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
func (p ReportPreferences) Merge(override ReportPreferences) ReportPreferences {
	out := p.Clone()
	ov := override.Normalized()
	if ov.Scale != 0 {
		out.Scale = ov.Scale
	}
	if ov.Theme != "" {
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
	if len(ov.HideColumns) > 0 {
		out.HideColumns = append([]string(nil), ov.HideColumns...)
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
