package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tideecho/tideecho/internal/diagnostics"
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
	Diagnostic    *diagnostics.Observation `json:"diagnostic,omitempty"`
	Entries       []netinfo.Network        `json:"entrances,omitempty"`
	Network       *netinfo.Network         `json:"network,omitempty"`
	Summary       string                   `json:"summary,omitempty"`
	ItemID        string                   `json:"item_id"`
	BackendID     string                   `json:"backend_id,omitempty"`
	Label         string                   `json:"label"`
	Kind          MetricKind               `json:"kind"`
	Unit          Unit                     `json:"unit"`
	Direction     Direction                `json:"direction"`
	Status        MeasurementStatus        `json:"status"`
	HasValue      bool                     `json:"has_value"`
	Value         float64                  `json:"value"`
	DisplayValue  string                   `json:"display_value"`
	HasText       bool                     `json:"has_text,omitempty"`
	Text          string                   `json:"text,omitempty"`
	ServiceRegion string                   `json:"service_region,omitempty"`
	RegionSource  string                   `json:"service_region_source,omitempty"`
	SiteRegion    string                   `json:"site_region,omitempty"`
	Evidence      string                   `json:"evidence,omitempty"`
	UnlockLevel   string                   `json:"unlock_level,omitempty"`
	Reason        string                   `json:"reason,omitempty"`
	// Detail is the raw technical message behind Reason, kept for a
	// collapsible "technical details" view. Empty when it equals Reason.
	Detail         string       `json:"detail,omitempty"`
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
	Ordinal  int               `json:"ordinal,omitempty"`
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
	// Meta carries optional task-level execution metadata copied from ResultSet.
	Meta *ReportMeta `json:"meta,omitempty"`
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

	SpeedUnitMBs  = "MB/s"
	SpeedUnitMbps = "Mbps"

	ReportStyleModern  = "modern"
	ReportStyleClassic = "classic"
	ReportStyleMinimal = "minimal"

	SingleNodeViewCard  = "card"
	SingleNodeViewTable = "table"

	ColorPresetDefault      = "default"
	ColorPresetVivid        = "vivid"
	ColorPresetHighContrast = "high_contrast"
	ColorPresetOceanGrad    = "ocean_grad"

	MonoColorFollow  = "follow"
	MonoColorEmerald = "emerald"
	MonoColorTeal    = "teal"
	MonoColorSky     = "sky"
	MonoColorViolet  = "violet"
	MonoColorAmber   = "amber"
	MonoColorOrange  = "orange"
	MonoColorRose    = "rose"

	ScaleTiersStandard = 7
	ScaleTiersFine     = 9

	MinCustomThresholds = 2
	MaxCustomThresholds = 8

	DefaultWatermarkOpacity = 10
	MaxWatermarkOpacity     = 35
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

// ReportSpeedUnits returns all supported bandwidth display speed units in
// canonical order.
func ReportSpeedUnits() []string {
	return []string{SpeedUnitMBs, SpeedUnitMbps}
}

// ValidSpeedUnit reports whether unit is empty (unset/inherit) or one of the
// supported speed display units ("MB/s", "Mbps"), matched case-insensitively.
func ValidSpeedUnit(unit string) bool {
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "", "mb/s", "mbps":
		return true
	default:
		return false
	}
}

// NormalizeSpeedUnit normalizes a speed display unit to canonical casing
// ("MB/s" or "Mbps"), safely defaulting empty or unsupported values to "MB/s".
func NormalizeSpeedUnit(unit string) string {
	switch strings.ToLower(strings.TrimSpace(unit)) {
	case "mbps":
		return SpeedUnitMbps
	default:
		return SpeedUnitMBs
	}
}

// ReportStyles returns all supported report visual style identifiers in
// canonical order.
func ReportStyles() []string {
	return []string{ReportStyleModern, ReportStyleClassic, ReportStyleMinimal}
}

// ValidReportStyle reports whether style is empty (unset/inherit) or one of
// the supported report styles ("modern", "classic", "minimal").
func ValidReportStyle(style string) bool {
	switch strings.ToLower(strings.TrimSpace(style)) {
	case "", ReportStyleModern, ReportStyleClassic, ReportStyleMinimal:
		return true
	default:
		return false
	}
}

// NormalizeReportStyle normalizes a report style identifier to one of the
// supported styles ("modern", "classic", "minimal"), safely defaulting empty
// or unsupported values to "modern".
func NormalizeReportStyle(style string) string {
	switch strings.ToLower(strings.TrimSpace(style)) {
	case ReportStyleClassic:
		return ReportStyleClassic
	case ReportStyleMinimal:
		return ReportStyleMinimal
	default:
		return ReportStyleModern
	}
}

// SingleNodeViews returns all supported single-node report view identifiers in
// canonical order.
func SingleNodeViews() []string {
	return []string{SingleNodeViewCard, SingleNodeViewTable}
}

// ValidSingleNodeView reports whether view is empty (unset/inherit) or one of
// the supported single-node views ("card", "table").
func ValidSingleNodeView(view string) bool {
	switch strings.ToLower(strings.TrimSpace(view)) {
	case "", SingleNodeViewCard, SingleNodeViewTable:
		return true
	default:
		return false
	}
}

// NormalizeSingleNodeView normalizes a single-node view identifier to "card"
// or "table", safely defaulting empty or unsupported values to "card".
func NormalizeSingleNodeView(view string) string {
	switch strings.ToLower(strings.TrimSpace(view)) {
	case SingleNodeViewTable:
		return SingleNodeViewTable
	default:
		return SingleNodeViewCard
	}
}

// ReportColorPresets returns all supported report color preset identifiers in
// canonical order.
func ReportColorPresets() []string {
	return []string{ColorPresetDefault, ColorPresetVivid, ColorPresetHighContrast, ColorPresetOceanGrad}
}

// ValidReportColorPreset reports whether preset is empty (unset/inherit) or one
// of the supported color presets (default, vivid, high_contrast, ocean_grad).
func ValidReportColorPreset(preset string) bool {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "", ColorPresetDefault, ColorPresetVivid, ColorPresetHighContrast, ColorPresetOceanGrad:
		return true
	default:
		return false
	}
}

// NormalizeReportColorPreset normalizes a color preset identifier to one of the
// supported presets, safely defaulting empty or unsupported values to "default".
func NormalizeReportColorPreset(preset string) string {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case ColorPresetVivid:
		return ColorPresetVivid
	case ColorPresetHighContrast:
		return ColorPresetHighContrast
	case ColorPresetOceanGrad:
		return ColorPresetOceanGrad
	default:
		return ColorPresetDefault
	}
}

// ReportLatencyColors returns all supported latency monochrome override choices
// in canonical order (including "follow").
func ReportLatencyColors() []string {
	return []string{
		MonoColorFollow,
		MonoColorEmerald,
		MonoColorTeal,
		MonoColorSky,
		MonoColorAmber,
		MonoColorOrange,
		MonoColorRose,
	}
}

// ValidReportLatencyColor reports whether color is empty (unset/inherit),
// "follow" (explicitly inherit active preset), or one of the supported latency
// monochrome chip identifiers.
func ValidReportLatencyColor(c string) bool {
	switch strings.ToLower(strings.TrimSpace(c)) {
	case "", MonoColorFollow, MonoColorEmerald, MonoColorTeal, MonoColorSky, MonoColorAmber, MonoColorOrange, MonoColorRose:
		return true
	default:
		return false
	}
}

// NormalizeReportLatencyColor normalizes a latency monochrome color choice to
// a canonical identifier, safely defaulting empty or unsupported values to "follow".
func NormalizeReportLatencyColor(c string) string {
	switch strings.ToLower(strings.TrimSpace(c)) {
	case MonoColorEmerald:
		return MonoColorEmerald
	case MonoColorTeal:
		return MonoColorTeal
	case MonoColorSky:
		return MonoColorSky
	case MonoColorAmber:
		return MonoColorAmber
	case MonoColorOrange:
		return MonoColorOrange
	case MonoColorRose:
		return MonoColorRose
	default:
		return MonoColorFollow
	}
}

// ReportSpeedColors returns all supported speed monochrome override choices in
// canonical order (including "follow").
func ReportSpeedColors() []string {
	return []string{
		MonoColorFollow,
		MonoColorEmerald,
		MonoColorTeal,
		MonoColorSky,
		MonoColorViolet,
		MonoColorOrange,
		MonoColorRose,
	}
}

// ValidReportSpeedColor reports whether color is empty (unset/inherit),
// "follow" (explicitly inherit active preset), or one of the supported speed
// monochrome chip identifiers.
func ValidReportSpeedColor(c string) bool {
	switch strings.ToLower(strings.TrimSpace(c)) {
	case "", MonoColorFollow, MonoColorEmerald, MonoColorTeal, MonoColorSky, MonoColorViolet, MonoColorOrange, MonoColorRose:
		return true
	default:
		return false
	}
}

// NormalizeReportSpeedColor normalizes a speed monochrome color choice to a
// canonical identifier, safely defaulting empty or unsupported values to "follow".
func NormalizeReportSpeedColor(c string) string {
	switch strings.ToLower(strings.TrimSpace(c)) {
	case MonoColorEmerald:
		return MonoColorEmerald
	case MonoColorTeal:
		return MonoColorTeal
	case MonoColorSky:
		return MonoColorSky
	case MonoColorViolet:
		return MonoColorViolet
	case MonoColorOrange:
		return MonoColorOrange
	case MonoColorRose:
		return MonoColorRose
	default:
		return MonoColorFollow
	}
}

// ReportScaleTiers returns all supported built-in color grading tier counts.
func ReportScaleTiers() []int {
	return []int{ScaleTiersStandard, ScaleTiersFine}
}

// ValidScaleTiers reports whether tiers is 0 (unset/inherit), 7 (standard), or 9 (fine).
func ValidScaleTiers(tiers int) bool {
	return tiers == 0 || tiers == ScaleTiersStandard || tiers == ScaleTiersFine
}

// NormalizeScaleTiers normalizes a built-in tier count to 7 or 9, safely
// defaulting empty or unsupported values to 7 (standard).
func NormalizeScaleTiers(tiers int) int {
	if tiers == ScaleTiersFine {
		return ScaleTiersFine
	}
	return ScaleTiersStandard
}

// ReportPreferences holds cross-client PNG/view report appearance preferences.
// Zero/nil fields mean "inherit from lower-priority defaults".
// For HideColumns, nil means unset/inherit whereas a non-nil empty slice
// ([]string{}) explicitly overrides lower-priority defaults to show all columns.
type ReportPreferences struct {
	Scale             int       `json:"scale,omitempty"`
	Theme             string    `json:"theme,omitempty"`
	Style             string    `json:"style,omitempty"`
	SpeedUnit         string    `json:"speed_unit,omitempty"`
	SingleNodeView    string    `json:"single_node_view,omitempty"`
	Title             string    `json:"title,omitempty"`
	Brand             string    `json:"brand,omitempty"`
	Footer            string    `json:"footer,omitempty"`
	HideColumns       []string  `json:"hide_columns,omitempty"`
	SortBy            string    `json:"sort_by,omitempty"`
	MaskIP            *bool     `json:"mask_ip,omitempty"`
	PageSize          int       `json:"page_size,omitempty"`
	ViewMode          string    `json:"view_mode,omitempty"`
	WatermarkEnabled  *bool     `json:"watermark_enabled,omitempty"`
	WatermarkText     string    `json:"watermark_text,omitempty"`
	WatermarkOpacity  int       `json:"watermark_opacity,omitempty"`
	ColorPreset       string    `json:"color_preset,omitempty"`
	LatencyColor      string    `json:"latency_color,omitempty"`
	SpeedColor        string    `json:"speed_color,omitempty"`
	ScaleTiers        int       `json:"scale_tiers,omitempty"`
	LatencyThresholds []int     `json:"latency_thresholds,omitempty"`
	SpeedThresholds   []float64 `json:"speed_thresholds,omitempty"`
}

type reportPreferencesJSON struct {
	Scale             int       `json:"scale,omitempty"`
	Theme             string    `json:"theme,omitempty"`
	Style             string    `json:"style,omitempty"`
	SpeedUnit         string    `json:"speed_unit,omitempty"`
	SingleNodeView    string    `json:"single_node_view,omitempty"`
	Title             string    `json:"title,omitempty"`
	Brand             string    `json:"brand,omitempty"`
	Footer            string    `json:"footer,omitempty"`
	HideColumns       *[]string `json:"hide_columns,omitempty"`
	SortBy            string    `json:"sort_by,omitempty"`
	MaskIP            *bool     `json:"mask_ip,omitempty"`
	PageSize          int       `json:"page_size,omitempty"`
	ViewMode          string    `json:"view_mode,omitempty"`
	WatermarkEnabled  *bool     `json:"watermark_enabled,omitempty"`
	WatermarkText     string    `json:"watermark_text,omitempty"`
	WatermarkOpacity  int       `json:"watermark_opacity,omitempty"`
	ColorPreset       string    `json:"color_preset,omitempty"`
	LatencyColor      string    `json:"latency_color,omitempty"`
	SpeedColor        string    `json:"speed_color,omitempty"`
	ScaleTiers        int       `json:"scale_tiers,omitempty"`
	LatencyThresholds []int     `json:"latency_thresholds,omitempty"`
	SpeedThresholds   []float64 `json:"speed_thresholds,omitempty"`
}

// MarshalJSON preserves the distinction between HideColumns == nil (omitted)
// and HideColumns == []string{} (emitted as "hide_columns":[]).
func (p ReportPreferences) MarshalJSON() ([]byte, error) {
	wire := reportPreferencesJSON{
		Scale:             p.Scale,
		Theme:             p.Theme,
		Style:             p.Style,
		SpeedUnit:         p.SpeedUnit,
		SingleNodeView:    p.SingleNodeView,
		Title:             p.Title,
		Brand:             p.Brand,
		Footer:            p.Footer,
		SortBy:            p.SortBy,
		MaskIP:            p.MaskIP,
		PageSize:          p.PageSize,
		ViewMode:          p.ViewMode,
		WatermarkEnabled:  p.WatermarkEnabled,
		WatermarkText:     p.WatermarkText,
		WatermarkOpacity:  p.WatermarkOpacity,
		ColorPreset:       p.ColorPreset,
		LatencyColor:      p.LatencyColor,
		SpeedColor:        p.SpeedColor,
		ScaleTiers:        p.ScaleTiers,
		LatencyThresholds: p.LatencyThresholds,
		SpeedThresholds:   p.SpeedThresholds,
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
	p.Style = wire.Style
	p.SpeedUnit = wire.SpeedUnit
	p.SingleNodeView = wire.SingleNodeView
	p.Title = wire.Title
	p.Brand = wire.Brand
	p.Footer = wire.Footer
	p.SortBy = wire.SortBy
	p.MaskIP = wire.MaskIP
	p.PageSize = wire.PageSize
	p.ViewMode = wire.ViewMode
	p.WatermarkEnabled = wire.WatermarkEnabled
	p.WatermarkText = wire.WatermarkText
	p.WatermarkOpacity = wire.WatermarkOpacity
	p.ColorPreset = wire.ColorPreset
	p.LatencyColor = wire.LatencyColor
	p.SpeedColor = wire.SpeedColor
	p.ScaleTiers = wire.ScaleTiers
	p.LatencyThresholds = wire.LatencyThresholds
	p.SpeedThresholds = wire.SpeedThresholds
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
		strings.TrimSpace(p.Style) == "" &&
		strings.TrimSpace(p.SpeedUnit) == "" &&
		strings.TrimSpace(p.SingleNodeView) == "" &&
		strings.TrimSpace(p.Title) == "" &&
		strings.TrimSpace(p.Brand) == "" &&
		strings.TrimSpace(p.Footer) == "" &&
		p.HideColumns == nil &&
		strings.TrimSpace(p.SortBy) == "" &&
		p.MaskIP == nil &&
		p.PageSize == 0 &&
		strings.TrimSpace(p.ViewMode) == "" &&
		p.WatermarkEnabled == nil &&
		strings.TrimSpace(p.WatermarkText) == "" &&
		p.WatermarkOpacity == 0 &&
		strings.TrimSpace(p.ColorPreset) == "" &&
		strings.TrimSpace(p.LatencyColor) == "" &&
		strings.TrimSpace(p.SpeedColor) == "" &&
		p.ScaleTiers == 0 &&
		len(p.LatencyThresholds) == 0 &&
		len(p.SpeedThresholds) == 0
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
	if p.WatermarkEnabled != nil {
		v := *p.WatermarkEnabled
		out.WatermarkEnabled = &v
	}
	if len(p.LatencyThresholds) > 0 {
		out.LatencyThresholds = append([]int(nil), p.LatencyThresholds...)
	} else {
		out.LatencyThresholds = nil
	}
	if len(p.SpeedThresholds) > 0 {
		out.SpeedThresholds = append([]float64(nil), p.SpeedThresholds...)
	} else {
		out.SpeedThresholds = nil
	}
	return out
}

// Validate checks scale, theme, sort order, page size, watermark, color preset,
// threshold ordering and text length bounds.
func (p ReportPreferences) Validate() error {
	if p.Scale != 0 && p.Scale != 1 && p.Scale != 2 {
		return fmt.Errorf("scale: must be 1 or 2")
	}
	if !ValidReportTheme(p.Theme) {
		return fmt.Errorf("theme: must be light, dark, ocean, or paper")
	}
	if !ValidReportStyle(p.Style) {
		return fmt.Errorf("style: must be modern, classic, or minimal")
	}
	if !ValidSpeedUnit(p.SpeedUnit) {
		return fmt.Errorf("speed_unit: must be MB/s or Mbps")
	}
	if !ValidSingleNodeView(p.SingleNodeView) {
		return fmt.Errorf("single_node_view: must be card or table")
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
	if utf8.RuneCountInString(strings.TrimSpace(p.WatermarkText)) > 64 {
		return fmt.Errorf("watermark_text: must be at most 64 characters")
	}
	if p.WatermarkOpacity < 0 || p.WatermarkOpacity > MaxWatermarkOpacity {
		return fmt.Errorf("watermark_opacity: must be between 0 and %d", MaxWatermarkOpacity)
	}
	if !ValidReportColorPreset(p.ColorPreset) {
		return fmt.Errorf("color_preset: must be default, vivid, high_contrast, or ocean_grad")
	}
	if !ValidReportLatencyColor(p.LatencyColor) {
		return fmt.Errorf("latency_color: must be follow, emerald, teal, sky, amber, orange, or rose")
	}
	if !ValidReportSpeedColor(p.SpeedColor) {
		return fmt.Errorf("speed_color: must be follow, emerald, teal, sky, violet, orange, or rose")
	}
	if !ValidScaleTiers(p.ScaleTiers) {
		return fmt.Errorf("scale_tiers: must be 7 or 9")
	}
	if len(p.LatencyThresholds) > 0 {
		if len(p.LatencyThresholds) < MinCustomThresholds || len(p.LatencyThresholds) > MaxCustomThresholds {
			return fmt.Errorf("latency_thresholds: must contain between %d and %d values", MinCustomThresholds, MaxCustomThresholds)
		}
		for i, v := range p.LatencyThresholds {
			if v <= 0 || v > 60000 {
				return fmt.Errorf("latency_thresholds[%d]: must be between 1 and 60000", i)
			}
			if i > 0 && v <= p.LatencyThresholds[i-1] {
				return fmt.Errorf("latency_thresholds: values must be strictly increasing")
			}
		}
	}
	if len(p.SpeedThresholds) > 0 {
		if len(p.SpeedThresholds) < MinCustomThresholds || len(p.SpeedThresholds) > MaxCustomThresholds {
			return fmt.Errorf("speed_thresholds: must contain between %d and %d values", MinCustomThresholds, MaxCustomThresholds)
		}
		for i, v := range p.SpeedThresholds {
			if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 || v > 100000 {
				return fmt.Errorf("speed_thresholds[%d]: must be between 0 and 100000", i)
			}
			if i > 0 && v <= p.SpeedThresholds[i-1] {
				return fmt.Errorf("speed_thresholds: values must be strictly increasing")
			}
		}
	}
	return nil
}

// Normalized returns a trimmed/lowercased copy without filling unset fields.
// Non-nil HideColumns (including []string{}) remains non-nil after normalization.
func (p ReportPreferences) Normalized() ReportPreferences {
	out := p.Clone()
	out.Theme = strings.ToLower(strings.TrimSpace(out.Theme))
	out.Style = strings.ToLower(strings.TrimSpace(out.Style))
	switch strings.ToLower(strings.TrimSpace(out.SpeedUnit)) {
	case "":
		out.SpeedUnit = ""
	case "mb/s":
		out.SpeedUnit = SpeedUnitMBs
	case "mbps":
		out.SpeedUnit = SpeedUnitMbps
	default:
		out.SpeedUnit = strings.TrimSpace(out.SpeedUnit)
	}
	out.SingleNodeView = strings.ToLower(strings.TrimSpace(out.SingleNodeView))
	out.Title = strings.TrimSpace(out.Title)
	out.Brand = strings.TrimSpace(out.Brand)
	out.Footer = strings.TrimSpace(out.Footer)
	out.SortBy = strings.ToLower(strings.TrimSpace(out.SortBy))
	out.ViewMode = strings.ToLower(strings.TrimSpace(out.ViewMode))
	out.WatermarkText = strings.TrimSpace(out.WatermarkText)
	out.ColorPreset = strings.ToLower(strings.TrimSpace(out.ColorPreset))
	out.LatencyColor = strings.ToLower(strings.TrimSpace(out.LatencyColor))
	out.SpeedColor = strings.ToLower(strings.TrimSpace(out.SpeedColor))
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
// while a nil HideColumns inherits p.HideColumns. When override specifies a
// valid ScaleTiers without supplying its own LatencyThresholds or
// SpeedThresholds, the corresponding inherited custom thresholds are cleared so
// the higher-priority tier granularity is not shadowed by lower-priority custom
// thresholds.
func (p ReportPreferences) Merge(override ReportPreferences) ReportPreferences {
	out := p.Clone()
	ov := override.Normalized()
	if ov.Scale != 0 {
		out.Scale = ov.Scale
	}
	if ov.Theme != "" && ValidReportTheme(ov.Theme) {
		out.Theme = ov.Theme
	}
	if ov.Style != "" && ValidReportStyle(ov.Style) {
		out.Style = ov.Style
	}
	if ov.SpeedUnit != "" && ValidSpeedUnit(ov.SpeedUnit) {
		out.SpeedUnit = ov.SpeedUnit
	}
	if ov.SingleNodeView != "" && ValidSingleNodeView(ov.SingleNodeView) {
		out.SingleNodeView = ov.SingleNodeView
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
	if ov.WatermarkEnabled != nil {
		v := *ov.WatermarkEnabled
		out.WatermarkEnabled = &v
	}
	if ov.WatermarkText != "" {
		out.WatermarkText = ov.WatermarkText
	}
	if ov.WatermarkOpacity > 0 && ov.WatermarkOpacity <= MaxWatermarkOpacity {
		out.WatermarkOpacity = ov.WatermarkOpacity
	}
	if ov.ColorPreset != "" && ValidReportColorPreset(ov.ColorPreset) {
		out.ColorPreset = ov.ColorPreset
	}
	if ov.LatencyColor != "" && ValidReportLatencyColor(ov.LatencyColor) {
		out.LatencyColor = ov.LatencyColor
	}
	if ov.SpeedColor != "" && ValidReportSpeedColor(ov.SpeedColor) {
		out.SpeedColor = ov.SpeedColor
	}
	if ov.ScaleTiers != 0 && ValidScaleTiers(ov.ScaleTiers) {
		out.ScaleTiers = ov.ScaleTiers
		if len(ov.LatencyThresholds) == 0 {
			out.LatencyThresholds = nil
		}
		if len(ov.SpeedThresholds) == 0 {
			out.SpeedThresholds = nil
		}
	}
	if len(ov.LatencyThresholds) > 0 {
		out.LatencyThresholds = append([]int(nil), ov.LatencyThresholds...)
	}
	if len(ov.SpeedThresholds) > 0 {
		out.SpeedThresholds = append([]float64(nil), ov.SpeedThresholds...)
	}
	return out
}

// DefaultReportPreferences returns the built-in report defaults (2x light,
// modern style, MB/s speed unit, single-node card view, IP masked).
func DefaultReportPreferences() ReportPreferences {
	mask := true
	return ReportPreferences{
		Scale:          2,
		Theme:          ReportThemeLight,
		Style:          ReportStyleModern,
		SpeedUnit:      SpeedUnitMBs,
		SingleNodeView: SingleNodeViewCard,
		Brand:          "Shione",
		SortBy:         SortOriginal,
		MaskIP:         &mask,
	}
}
