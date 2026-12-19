// Package report renders TideEcho measurement records as per-node PNG reports.
//
// Every view and every line is derived from the same model.ResultSet the HTTP
// API returns, so values, units, status and failure reasons cannot drift
// between the JSON response and the image. The renderer only performs unit
// formatting, display rounding, sorting, filtering and pagination.
package report

import (
	"fmt"
	"math"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

// Report-local measurement states. They extend model.MeasurementStatus without
// changing the shared DTO: "unselected" and "missing" are presentation states
// derived from the task selection snapshot and the stored measurements.
const (
	StatusUnselected model.MeasurementStatus = "unselected"
	StatusMissing    model.MeasurementStatus = "missing"
	// StatusPending marks a cell whose backend is still running: it is not a
	// failure, is left out of availability denominators and issue counts.
	StatusPending model.MeasurementStatus = "pending"
	// StatusCanceled marks a cell that will never run because the task was
	// canceled.
	StatusCanceled model.MeasurementStatus = "canceled"

	defaultReportTitle = "汐音测试报告"
	defaultReportBrand = "Shione"
)

// Options controls pagination, HiDPI scaling, theme, language, header/footer
// text, column visibility, node sorting, and IP masking.
type Options struct {
	// PageSize is the maximum number of nodes on one image. Zero or negative
	// renders all nodes onto a single unpaginated image.
	PageSize int
	// Scale controls HiDPI rasterization density (1 or 2). Zero defaults to 2.
	Scale int
	// Theme selects the visual color palette ("light", "dark", "ocean", or "paper"). Empty defaults to "light".
	Theme string
	// Style selects the visual rendering style ("modern", "classic", or "minimal"). Empty defaults to "modern".
	Style string
	// SpeedUnit selects the bandwidth display unit ("MB/s" or "Mbps"). Empty defaults to "MB/s".
	SpeedUnit string
	// SingleNodeView selects the single-node layout ("card" or "table"). Empty defaults to "card".
	SingleNodeView string
	// Lang selects the report language ("zh" or "en"). Empty or unsupported defaults to "zh".
	Lang string
	// Title overrides the default report title.
	Title string
	// Brand overrides the brand/watermark label. Empty defaults to "Shione".
	Brand string
	// Footer sets an optional custom footer note on the bottom bar.
	Footer string
	// HideColumns hides built-in columns ("protocol", "entry", "exit") or
	// specific metric item IDs from the rendered report view and PNG.
	HideColumns []string
	// SortBy orders nodes before pagination ("original", "name", "latency_asc",
	// "download_desc", "upload_desc", "unlocks_desc").
	SortBy string
	// MaskIP controls whether IP addresses and CIDR prefixes are masked/hidden.
	// Nil defaults to true.
	MaskIP *bool
	// ViewMode selects the report layout ("", "matrix", or "topology").
	// Empty renders standalone topology only for pure topology tasks and
	// renders regular tasks as a compact matrix (with exit region inline).
	ViewMode string
	// WatermarkEnabled controls whether a diagonal tiled watermark is overlaid on
	// rendered PNG reports. Nil or false disables the watermark.
	WatermarkEnabled *bool
	// WatermarkText overrides the tiled watermark text. When WatermarkEnabled is
	// true and WatermarkText is empty, the effective Brand is used.
	WatermarkText string
	// WatermarkOpacity controls watermark alpha in percentage points [1..35].
	// Zero defaults to model.DefaultWatermarkOpacity (10).
	WatermarkOpacity int
	// ColorPreset selects the latency/speed color grading preset ("default",
	// "vivid", "high_contrast", or "ocean_grad"). Empty defaults to "default".
	ColorPreset string
	// LatencyColor optionally overrides the latency scale with a single-hue
	// monochrome ramp ("", "follow", "emerald", "teal", "sky", "amber",
	// "orange", "rose"). Empty or "follow" inherits ColorPreset.
	LatencyColor string
	// SpeedColor optionally overrides the speed scale with a single-hue
	// monochrome ramp ("", "follow", "emerald", "teal", "sky", "violet",
	// "orange", "rose"). Empty or "follow" inherits ColorPreset.
	SpeedColor string
	// ScaleTiers selects the built-in default threshold granularity (7 standard
	// or 9 fine) when custom thresholds are unset. Zero defaults to 7.
	ScaleTiers int
	// LatencyThresholds overrides latency grading thresholds in milliseconds
	// (2..8 strictly increasing positive integers). Empty uses built-in defaults.
	LatencyThresholds []int
	// SpeedThresholds overrides bandwidth grading thresholds in Mbps
	// (2..8 strictly increasing positive floats). Empty uses built-in defaults.
	SpeedThresholds []float64
	// Now overrides the generated timestamp. Zero uses time.Now.
	Now time.Time
}

// OptionsFromPreferences converts shared model.ReportPreferences into renderer Options.
func OptionsFromPreferences(prefs model.ReportPreferences) Options {
	p := prefs.Normalized()
	opts := Options{
		PageSize:         p.PageSize,
		Scale:            p.Scale,
		Theme:            p.Theme,
		Style:            p.Style,
		SpeedUnit:        p.SpeedUnit,
		SingleNodeView:   p.SingleNodeView,
		Title:            p.Title,
		Brand:            p.Brand,
		Footer:           p.Footer,
		SortBy:           p.SortBy,
		ViewMode:         p.ViewMode,
		WatermarkText:    p.WatermarkText,
		WatermarkOpacity: p.WatermarkOpacity,
		ColorPreset:      p.ColorPreset,
		LatencyColor:     p.LatencyColor,
		SpeedColor:       p.SpeedColor,
		ScaleTiers:       p.ScaleTiers,
	}
	if p.HideColumns != nil {
		opts.HideColumns = make([]string, len(p.HideColumns))
		copy(opts.HideColumns, p.HideColumns)
	}
	if p.MaskIP != nil {
		v := *p.MaskIP
		opts.MaskIP = &v
	}
	if p.WatermarkEnabled != nil {
		v := *p.WatermarkEnabled
		opts.WatermarkEnabled = &v
	}
	if len(p.LatencyThresholds) > 0 {
		opts.LatencyThresholds = make([]int, len(p.LatencyThresholds))
		copy(opts.LatencyThresholds, p.LatencyThresholds)
	}
	if len(p.SpeedThresholds) > 0 {
		opts.SpeedThresholds = make([]float64, len(p.SpeedThresholds))
		copy(opts.SpeedThresholds, p.SpeedThresholds)
	}
	return opts
}

// EffectivePageSize returns the node count per page. Zero or negative disables
// pagination so all nodes render onto a single image.
func EffectivePageSize(pageSize, total int) int {
	if pageSize > 0 {
		return pageSize
	}
	return max(1, total)
}

const (
	autoPageMaxDimSum   = 5600
	autoPageMaxAspect   = 2.8
	autoPageDefaultRows = 36
	autoPageTopoMaxRows = 30
	autoPageMinRows     = 12
	autoPageStrictMin   = 6
)

type autoPageMetrics struct {
	logicalW      int
	singleChromeH int
	firstChromeH  int
	contChromeH   int
	lastChromeH   int
	avgRowH       int
	minRowH       int
	capRows       int
	valid         bool
}

func measureAutoPageMetrics(view model.ReportView, opts Options) autoPageMetrics {
	if len(view.Nodes) <= 1 {
		return autoPageMetrics{capRows: autoPageDefaultRows}
	}
	face, err := loadedFont()
	if err != nil {
		return autoPageMetrics{capRows: autoPageDefaultRows}
	}

	// Sample up to 40 nodes for fast, representative column width and row height measurement.
	sample := view
	if len(sample.Nodes) > 40 {
		sample.Nodes = sample.Nodes[:40]
	}
	sample = applyViewOptions(sample, opts)

	var m autoPageMetrics
	if shouldRenderTopology(sample, opts) {
		pt := prepareTopology(face, sample, opts)
		m.logicalW = pt.width
		const colHeadH = 30
		footH := pt.footer.height
		if footH < footerMinH {
			footH = footerMinH
		}
		m.singleChromeH = matrixHeaderH + reportTopGap + colHeadH + reportTopGap + footH
		m.firstChromeH = matrixHeaderH + reportTopGap + colHeadH + reportTopGap
		m.contChromeH = matrixContHeaderH + reportContTopGap + colHeadH + reportTopGap
		m.lastChromeH = matrixContHeaderH + reportContTopGap + colHeadH + reportTopGap + footH
		totalH := pt.tableBodyH
		if totalH <= 0 || len(sample.Nodes) == 0 {
			m.avgRowH = 38
			m.minRowH = 32
		} else {
			perNodeCeil := (totalH + len(sample.Nodes) - 1) / len(sample.Nodes)
			perNodeFloor := totalH / len(sample.Nodes)
			m.avgRowH = max(34, perNodeCeil)
			m.minRowH = max(20, min(m.avgRowH, perNodeFloor))
		}
		m.capRows = autoPageTopoMaxRows
	} else {
		pm := preparePanels(face, sample, false, opts)
		m.logicalW = pm.layout.width
		footH := pm.footer.height
		if footH < footerMinH {
			footH = footerMinH
		}
		m.singleChromeH = matrixHeaderH + reportTopGap + pm.headerRowH + matrixSummaryRowH + reportTopGap + footH
		m.firstChromeH = matrixHeaderH + reportTopGap + pm.headerRowH + matrixSummaryRowH + reportTopGap
		m.contChromeH = matrixContHeaderH + reportContTopGap + pm.headerRowH + matrixSummaryRowH + reportTopGap
		m.lastChromeH = matrixContHeaderH + reportContTopGap + pm.headerRowH + matrixSummaryRowH + reportTopGap + footH
		if len(pm.rows) == 0 {
			m.avgRowH = matrixRowMinH
			m.minRowH = matrixRowMinH
		} else {
			m.avgRowH = max(matrixRowMinH, (pm.bodyH+len(pm.rows)-1)/len(pm.rows))
			minH := pm.rows[0].h
			for _, r := range pm.rows[1:] {
				if r.h < minH {
					minH = r.h
				}
			}
			m.minRowH = max(matrixRowMinH, minH)
		}
		canvas := sheetCanvas{face: face, pal: paletteForOptions(opts)}
		extra := drawScaleLegend(canvas, sample, m.logicalW, 0, pm.layout.lang, pm.layout.speedUnit)
		extra = pm.issues.draw(canvas, sample, m.logicalW, extra, pm.layout.lang)
		for _, group := range pm.more {
			extra += group.headerRowH + matrixSummaryRowH + reportTopGap
			m.avgRowH += (group.bodyH + len(group.rows) - 1) / len(group.rows)
			minH := group.rows[0].h
			for _, row := range group.rows {
				minH = min(minH, row.h)
			}
			m.minRowH += minH
		}
		m.singleChromeH += extra
		m.firstChromeH += extra
		m.contChromeH += extra
		m.lastChromeH += extra
		m.capRows = autoPageDefaultRows
	}
	m.valid = m.logicalW > 0
	return m
}

func (m autoPageMetrics) pageBounds(totalNodes, pageSize int) (pages, maxH, minH int) {
	if pageSize <= 0 {
		pageSize = 1
	}
	if totalNodes <= 0 {
		totalNodes = 1
	}
	pages = 1
	if totalNodes > pageSize {
		pages = (totalNodes + pageSize - 1) / pageSize
	}
	if pages == 1 {
		maxH = m.singleChromeH + totalNodes*m.avgRowH
		minH = m.singleChromeH + totalNodes*m.minRowH
		return pages, maxH, minH
	}
	lastRows := totalNodes - (pages-1)*pageSize
	if lastRows < 1 {
		lastRows = 1
	}
	firstMax := m.firstChromeH + pageSize*m.avgRowH
	lastMax := m.lastChromeH + lastRows*m.avgRowH
	maxH = max(firstMax, lastMax)

	firstMin := m.firstChromeH + pageSize*m.minRowH
	lastMin := m.lastChromeH + lastRows*m.minRowH
	minH = min(firstMin, lastMin)
	if pages >= 3 {
		contMax := m.contChromeH + pageSize*m.avgRowH
		contMin := m.contChromeH + pageSize*m.minRowH
		maxH = max(maxH, contMax)
		minH = min(minH, contMin)
	}
	return pages, maxH, minH
}

func (m autoPageMetrics) upperFits(totalNodes, pageSize, scale int) bool {
	_, maxH, _ := m.pageBounds(totalNodes, pageSize)
	if (m.logicalW+maxH)*scale > autoPageMaxDimSum {
		return false
	}
	if float64(maxH) > autoPageMaxAspect*float64(m.logicalW) {
		return false
	}
	return true
}

func (m autoPageMetrics) aspectFits(totalNodes, pageSize int) bool {
	_, _, minH := m.pageBounds(totalNodes, pageSize)
	return float64(m.logicalW) <= autoPageMaxAspect*float64(minH)
}

// balanceAutoPageSize spreads nodes evenly across the minimum page count when
// total > maxRows so multi-page albums avoid tiny orphan last pages or overly
// flat trailing sheets (e.g. 72 nodes at max 20 -> 18/18/18/18 instead of
// 20/20/20/12).
func balanceAutoPageSize(maxRows, total int) int {
	if maxRows <= 0 || total <= maxRows {
		return maxRows
	}
	pages := (total + maxRows - 1) / maxRows
	return (total + pages - 1) / pages
}

// planAutoPageSizeForScale finds the best balanced pageSize at a fixed scale,
// validating actual first, continuation, and final page heights against both
// W+H <= 5600 and aspect ratio <= 2.8:1. When allowRelaxCap is true (1x wide
// tables), it may reduce page count / allow > capRows per page within the
// upper W+H budget so wide tables never split into flat (>2.8:1) pages.
func planAutoPageSizeForScale(m autoPageMetrics, totalNodes, scale int, allowRelaxCap bool) (pageSize int, fitsUpper bool, fitsAspect bool) {
	maxHByRatio := int(math.Floor(autoPageMaxAspect * float64(m.logicalW)))
	maxHBySum := autoPageMaxDimSum/scale - m.logicalW
	maxHAllowed := min(maxHBySum, maxHByRatio)
	hardMax1 := (maxHAllowed - m.singleChromeH) / m.avgRowH
	hardMaxM := (maxHAllowed - max(m.firstChromeH, m.lastChromeH)) / m.avgRowH

	// 1. Common case: all nodes fit on 1 page within the soft cap and upper bounds.
	if totalNodes <= m.capRows && totalNodes <= hardMax1 {
		ps := min(m.capRows, hardMax1)
		if ps < totalNodes {
			ps = totalNodes
		}
		return ps, m.upperFits(totalNodes, ps, scale), m.aspectFits(totalNodes, ps)
	}

	// 2. If upper budget cannot even hold 1 multi-page row, clamp cleanly.
	if hardMaxM <= 0 {
		return autoPageStrictMin, false, false
	}

	prefMax := min(m.capRows, hardMaxM)
	if prefMax < autoPageStrictMin {
		prefMax = max(1, hardMaxM)
	}
	prefPages := 1
	if totalNodes > prefMax {
		prefPages = (totalNodes + prefMax - 1) / prefMax
	}
	bal := (totalNodes + prefPages - 1) / prefPages
	if prefPages == 1 {
		bal = max(prefMax, totalNodes)
	}
	up := m.upperFits(totalNodes, bal, scale)
	asp := m.aspectFits(totalNodes, bal)
	if up && asp {
		return bal, true, true
	}

	// 3. Wide-table aspect recovery: if splitting into prefPages made pages
	// flatter than 2.8:1, try fewer (taller) pages within the upper W+H budget.
	if allowRelaxCap && !asp && prefPages > 1 {
		for p := prefPages - 1; p >= 1; p-- {
			cand := (totalNodes + p - 1) / p
			if !m.upperFits(totalNodes, cand, scale) {
				break
			}
			if m.aspectFits(totalNodes, cand) {
				return cand, true, true
			}
		}
		// Even the fewest upper-fitting pages couldn't reach 2.8:1 (e.g. a very
		// wide table with very few total nodes): return the tallest valid split.
		for p := 1; p <= prefPages; p++ {
			cand := (totalNodes + p - 1) / p
			if m.upperFits(totalNodes, cand, scale) {
				return cand, true, m.aspectFits(totalNodes, cand)
			}
		}
	}

	if bal < autoPageStrictMin && prefPages > 1 {
		bal = autoPageStrictMin
	}
	return bal, m.upperFits(totalNodes, bal, scale), m.aspectFits(totalNodes, bal)
}

// AutoPageLayout computes a clarity-first (pageSize, scale) pair for auto
// pagination (opts.PageSize <= 0). When opts.PageSize > 0, it preserves the
// explicit page size and effective scale.
//
// In auto mode, it validates actual first, continuation (28pt, no bottom
// footer), and final page heights so rendered pages stay within Telegram's
// lossless photo threshold (W+H <= 5600, aspect ratio <= 2.8:1):
//   - Common node sets (1–35 nodes on standard widths) stay on 1 sharp 2x PNG;
//   - Wide tables reduce rows/page while 2x satisfies both W+H and W/H bounds;
//   - When 2x pagination would produce flat (>2.8:1) or oversized pages (e.g.
//     wide/ultra-wide multi-column or multi-backend tables), it gracefully
//     downgrades to scale=1 and adjusts page count so every page stays sharp,
//     well-proportioned, and album-ready.
func AutoPageLayout(view model.ReportView, opts Options) (pageSize int, scale int) {
	scale = opts.effectiveScale()
	if opts.PageSize > 0 {
		return opts.PageSize, scale
	}
	if sheet := prepareDiagnostics(view, opts); len(sheet.blocks) > 0 {
		return sheet.pageLayout(scale)
	}
	m := measureAutoPageMetrics(view, opts)
	if !m.valid {
		return autoPageDefaultRows, scale
	}
	totalNodes := max(view.Page.Total, len(view.Nodes))

	if scale > 1 {
		ps2, up2, asp2 := planAutoPageSizeForScale(m, totalNodes, scale, false)
		pages2, _, _ := m.pageBounds(totalNodes, ps2)
		if up2 && asp2 && (pages2 == 1 || ps2 >= autoPageMinRows) {
			return ps2, scale
		}
		ps1, up1, asp1 := planAutoPageSizeForScale(m, totalNodes, 1, true)
		if !up2 || (pages2 > 1 && ps2 < autoPageMinRows) || (up1 && asp1) {
			return ps1, 1
		}
		// Both scales fail aspect only when totalNodes itself is tiny on 1 page;
		// keep 2x if 1 page fits W+H <= 5600, else fall back to 1x.
		if up2 && pages2 == 1 {
			return ps2, scale
		}
		return ps1, 1
	}

	ps1, _, _ := planAutoPageSizeForScale(m, totalNodes, 1, true)
	return ps1, 1
}

// AutoPageSize computes a clarity-first page size (nodes per image) at
// opts.effectiveScale() without altering scale. Callers that can also apply an
// automatic 1x scale downgrade on wide/ultra-wide tables (such as Telegram
// photo/album delivery) should prefer AutoPageLayout(view, opts).
//
// Unlike AutoPageLayout, AutoPageSize never switches to a 1x row budget while
// the caller remains at 2x: on wide tables it reduces rows down to fit 2x
// bounds instead of jumping back up to 36 rows.
func AutoPageSize(view model.ReportView, opts Options) int {
	if opts.PageSize > 0 {
		return opts.PageSize
	}
	if sheet := prepareDiagnostics(view, opts); len(sheet.blocks) > 0 {
		size, _ := sheet.pageLayout(opts.effectiveScale())
		return size
	}
	m := measureAutoPageMetrics(view, opts)
	if !m.valid {
		return autoPageDefaultRows
	}
	totalNodes := max(view.Page.Total, len(view.Nodes))
	scale := opts.effectiveScale()
	ps, _, _ := planAutoPageSizeForScale(m, totalNodes, scale, scale == 1)
	return ps
}

func (o Options) effectiveScale() int {
	if o.Scale == 1 {
		return 1
	}
	return 2
}

func (o Options) effectiveTheme() string {
	return model.NormalizeReportTheme(o.Theme)
}

func (o Options) effectiveStyle() string {
	return model.NormalizeReportStyle(o.Style)
}

func (o Options) effectiveSpeedUnit() string {
	return model.NormalizeSpeedUnit(o.SpeedUnit)
}

func (o Options) effectiveSingleNodeView() string {
	return model.NormalizeSingleNodeView(o.SingleNodeView)
}

func (o Options) effectiveLang() string {
	return normalizeLang(o.Lang)
}

func (o Options) effectiveBrand() string {
	if b := strings.TrimSpace(o.Brand); b != "" {
		return b
	}
	return defaultReportBrand
}

func (o Options) effectiveFooter() string {
	return strings.TrimSpace(o.Footer)
}

func (o Options) effectiveSortBy() string {
	s := strings.ToLower(strings.TrimSpace(o.SortBy))
	if !model.ValidSortBy(s) || s == "" {
		return model.SortOriginal
	}
	return s
}

func (o Options) effectiveViewMode() string {
	m := strings.ToLower(strings.TrimSpace(o.ViewMode))
	if m == model.ReportViewMatrix || m == model.ReportViewTopology {
		return m
	}
	return ""
}

func (o Options) maskIPEnabled() bool {
	return o.MaskIP == nil || *o.MaskIP
}

func (o Options) watermarkEnabled() bool {
	return o.WatermarkEnabled != nil && *o.WatermarkEnabled
}

func (o Options) effectiveWatermarkText() string {
	if s := strings.TrimSpace(o.WatermarkText); s != "" {
		return s
	}
	return o.effectiveBrand()
}

func (o Options) effectiveWatermarkOpacity() int {
	if o.WatermarkOpacity <= 0 {
		return model.DefaultWatermarkOpacity
	}
	if o.WatermarkOpacity > model.MaxWatermarkOpacity {
		return model.MaxWatermarkOpacity
	}
	return o.WatermarkOpacity
}

func (o Options) effectiveColorPreset() string {
	return model.NormalizeReportColorPreset(o.ColorPreset)
}

func (o Options) effectiveLatencyColor() string {
	return model.NormalizeReportLatencyColor(o.LatencyColor)
}

func (o Options) effectiveSpeedColor() string {
	return model.NormalizeReportSpeedColor(o.SpeedColor)
}

func (o Options) effectiveScaleTiers() int {
	return model.NormalizeScaleTiers(o.ScaleTiers)
}

func (o Options) effectiveLatencyThresholds() []int {
	return sanitizeCustomLatencyThresholds(o.LatencyThresholds)
}

func (o Options) effectiveSpeedThresholds() []float64 {
	return sanitizeCustomSpeedThresholds(o.SpeedThresholds)
}

func (o Options) hasCustomTitle() bool {
	return strings.TrimSpace(o.Title) != ""
}

func (o Options) hiddenSet() map[string]bool {
	if len(o.HideColumns) == 0 {
		return nil
	}
	set := make(map[string]bool, len(o.HideColumns))
	for _, col := range o.HideColumns {
		col = strings.ToLower(strings.TrimSpace(col))
		if col != "" {
			set[col] = true
		}
	}
	return set
}

func (o Options) hidesColumn(name string) bool {
	if len(o.HideColumns) == 0 {
		return false
	}
	needle := strings.ToLower(strings.TrimSpace(name))
	for _, col := range o.HideColumns {
		if strings.ToLower(strings.TrimSpace(col)) == needle {
			return true
		}
	}
	return false
}

func normalized(opts Options) Options {
	opts.Scale = opts.effectiveScale()
	opts.Theme = opts.effectiveTheme()
	opts.Style = opts.effectiveStyle()
	opts.SpeedUnit = opts.effectiveSpeedUnit()
	opts.SingleNodeView = opts.effectiveSingleNodeView()
	opts.Lang = opts.effectiveLang()
	opts.Brand = opts.effectiveBrand()
	opts.Footer = opts.effectiveFooter()
	opts.SortBy = opts.effectiveSortBy()
	opts.ViewMode = opts.effectiveViewMode()
	opts.WatermarkText = strings.TrimSpace(opts.WatermarkText)
	opts.ColorPreset = opts.effectiveColorPreset()
	opts.LatencyColor = opts.effectiveLatencyColor()
	opts.SpeedColor = opts.effectiveSpeedColor()
	opts.ScaleTiers = opts.effectiveScaleTiers()
	opts.LatencyThresholds = opts.effectiveLatencyThresholds()
	opts.SpeedThresholds = opts.effectiveSpeedThresholds()
	if strings.TrimSpace(opts.Title) == "" {
		opts.Title = localeFor(opts.Lang).defaultTitle
	} else {
		opts.Title = strings.TrimSpace(opts.Title)
	}
	return opts
}

func sortByLabel(sortBy string) string {
	switch strings.ToLower(strings.TrimSpace(sortBy)) {
	case model.SortName:
		return "按名称排序"
	case model.SortLatencyAsc:
		return "按延迟升序"
	case model.SortDownloadDesc:
		return "按下载降序"
	case model.SortUploadDesc:
		return "按上传降序"
	case model.SortUnlocksDesc:
		return "按解锁数降序"
	default:
		return ""
	}
}

// PNGPage is one rendered report image.
type PNGPage struct {
	Index     int    `json:"index"`
	Total     int    `json:"total"`
	NodeCount int    `json:"node_count"`
	PNG       []byte `json:"-"`
}

// Line is one line of the plain-text representation of a report view.
type Line struct {
	Text   string                  `json:"text"`
	Kind   string                  `json:"kind"`
	Status model.MeasurementStatus `json:"status,omitempty"`
}

// BuildViews splits a result into report pages and builds one view per page.
func BuildViews(result model.ResultSet, opts Options) []model.ReportView {
	total := len(result.NodeOrder)
	size := EffectivePageSize(opts.PageSize, total)
	views := make([]model.ReportView, 0, 1)
	for index := 0; ; index++ {
		page := model.NewPage(index, size, total)
		views = append(views, BuildView(result, page, opts))
		if index+1 >= page.TotalPages {
			break
		}
	}
	return views
}

// BuildView derives one page view from the shared result record, applying node
// sorting (before pagination), hidden-column filtering, IP masking, and service
// unlock metadata enrichment so JSON/Web and PNG share one source of truth.
func BuildView(result model.ResultSet, page model.Page, opts Options) model.ReportView {
	norm := normalized(opts)
	lang := norm.Lang
	loc := localeFor(lang)
	hidden := opts.hiddenSet()
	maskIP := opts.maskIPEnabled()

	now := norm.Now
	if now.IsZero() {
		now = result.GeneratedAt
	}
	if now.IsZero() {
		now = time.Now()
	}
	view := model.ReportView{
		TaskID:      result.TaskID,
		Title:       norm.Title,
		State:       result.State,
		Page:        page,
		GeneratedAt: now,
		Failure:     result.Failure,
		Meta:        result.Meta.Clone(),
	}
	view.BackendNames = make(map[string]string, len(result.Backends))
	for index, id := range result.Backends {
		name := result.BackendNames[id]
		if name == "" {
			name = loc.backendFallback(id, index)
		} else {
			name = loc.localizeBackendName(name)
		}
		view.BackendNames[id] = name
	}
	mode := resultDiagnosticMode(result)
	view.Items = filterItemViews(itemViewsLang(result, lang, maskIP), hidden)
	var ordinals map[string]int
	if mode != "" {
		// Alias numbers must follow the submission, even when rendering just
		// one page of a sorted view. Keep the node ID for metric lookup only.
		ordinals = make(map[string]int, len(result.NodeOrder))
		for i, id := range result.NodeOrder {
			ordinals[id] = i + 1
		}
	}
	taskCanceled := result.State == model.TaskCanceled || result.State == model.TaskCanceling
	taskActive := result.State == model.TaskPending || result.State == model.TaskRunning
	// missingCell classifies a selected cell without a measurement by the run
	// state of its backend. Only an active task (pending or running) can
	// have waiting cells: once the task is in any other state, a backend
	// that still reads as active (for example a synthesized run without a
	// persisted row) ended without this result.
	missingCell := func(backendID string) (model.MeasurementStatus, string, string) {
		outcome, known := result.BackendStates[backendID]
		switch {
		case outcome.State == model.BackendRunCompleted:
			return StatusMissing, loc.missingReason, ""
		case taskCanceled || outcome.State == model.BackendRunCanceled:
			return StatusCanceled, loc.canceledReason, ""
		case taskActive && (!known || outcome.Active()):
			return StatusPending, loc.pendingReason, ""
		case known && outcome.Active():
			return StatusMissing, loc.backendEndedReason, ""
		case known && (outcome.Reason != "" || outcome.Detail != ""):
			reason := outcome.Reason
			if loc.en {
				reason = outcome.ReasonEN
			}
			if reason == "" {
				reason = loc.backendEndedReason
			}
			return StatusMissing, reason, outcome.Detail
		}
		return StatusMissing, loc.missingReason, ""
	}

	order := sortedNodeOrder(result, norm.SortBy)
	start := page.Index * page.Size
	end := start + page.Size
	if start > len(order) {
		start = len(order)
	}
	if end > len(order) {
		end = len(order)
	}

	selected := filterSelectedItems(selectedItems(result), hidden)
	backends := result.Backends
	if len(backends) == 0 {
		backends = []string{""}
	}
	pageNodes := make(map[string]bool, end-start)
	for _, id := range order[start:end] {
		pageNodes[id] = true
	}
	type reading struct{ node, item, backend string }
	observedItems := make(map[reading]*model.Measurement)
	for i := range result.Measurements {
		m := &result.Measurements[i]
		if !pageNodes[m.NodeID] {
			continue
		}
		key := reading{m.NodeID, m.ItemID, m.BackendID}
		if len(result.Backends) == 0 {
			key.backend = ""
		}
		if _, exists := observedItems[key]; !exists {
			observedItems[key] = m
		}
	}
	for index, nodeID := range order[start:end] {
		name := result.NodeNames[nodeID]
		if mode != "" {
			name = "#" + strconv.Itoa(ordinals[nodeID])
		} else if name == "" {
			name = loc.nodeFallback(start + index + 1)
		}
		proto := result.NodeProtocols[nodeID]
		if hidden["protocol"] {
			proto = ""
		}
		node := model.NodeView{NodeID: nodeID, Name: name, Protocol: proto}
		if !hidden["entry"] {
			rawEntries := result.NodeEntrances[nodeID]
			note := result.NodeEntranceNotes[nodeID]
			if isEnglish(lang) {
				if en := result.NodeEntranceNotesEN[nodeID]; en != "" {
					note = en
				} else {
					note = translateReasonEN(note)
				}
			}
			if len(rawEntries) > 0 {
				node.Entries = cloneNetworks(rawEntries, maskIP)
				entries := make([]string, 0, len(rawEntries))
				for _, entry := range rawEntries {
					text := formatNetworkLang(entry, maskIP, lang)
					if (entry.Country == "" || entry.ASN == 0) && note != "" {
						text += " · " + note
					}
					entries = append(entries, text)
				}
				node.Entrance = strings.Join(entries, " / ")
			} else if note != "" {
				node.Entrance = note
			}
			node.EntranceNote = note
		}
		observed, failed, missing, pending, canceled := false, false, false, false, false
		for _, itemID := range selected {
			label, unit, direction, kind := itemMeta(result.Selection, itemID)
			label = localizeItemLabel(itemID, label, lang, maskIP)
			for _, backendID := range backends {
				metric := model.MetricView{
					ItemID: itemID, BackendID: backendID, Label: label, Kind: kind,
					Unit: unit, Direction: direction,
				}
				if found := observedItems[reading{nodeID, itemID, backendID}]; found != nil {
					m := *found
					if !hidden["entry"] && len(m.Entries) > 0 {
						metric.Entries = cloneNetworks(m.Entries, maskIP)
					}
					if m.Network != nil {
						cloned := cloneNetwork(*m.Network, maskIP)
						metric.Network = &cloned
					}
					metric.Summary = m.UnlockSummaryLang(lang)
					metric.Kind = m.Kind
					metric.Unit = m.Unit
					metric.Direction = m.Direction
					metric.Status = m.Status
					metric.HasValue = m.HasValue
					metric.Value = m.Value
					metric.DisplayValue = DisplayValueLang(m, lang)
					metric.HasText = m.HasText
					metric.Text = m.Text
					metric.ServiceRegion = m.ServiceRegion
					metric.RegionSource = m.RegionSource
					metric.SiteRegion = m.SiteRegion
					metric.Evidence = m.Evidence
					metric.UnlockLevel = m.UnlockLevel()
					metric.Reason, metric.Detail = friendlyReasonLang(m, lang)
					if note := networkNoteLang(m, lang); note != "" {
						if metric.Reason == "" {
							metric.Reason = note
						} else if !strings.Contains(metric.Reason, note) {
							metric.Reason += "；" + note
						}
					}
					metric.FailureOwner = m.FailureOwner
					metric.Diagnostic = reportObservation(m.Diagnostic)
					metric.Stats = m.Stats
					metric.Samples = m.Samples
					metric.Threads = m.Threads
					metric.NATType = m.NATType
					if m.IPQuality != nil {
						metric.IPQuality = m.IPQuality.Clone()
					}
					metric.UnlockRelation = m.UnlockRelation
					metric.ExitRegion = m.ExitRegion
					if strings.HasPrefix(metric.ItemID, "service.") {
						metric.Summary = formatServiceSummaryLang(metric, lang, true)
					} else if hasSTUNNATType(metric) {
						if lbl := formatNATTypeLabelLang(metric.NATType, lang, false); lbl != "" {
							metric.DisplayValue = lbl
						}
					} else if metric.ItemID == "network.ip_risk" && metric.Status == model.StatusSuccess && metric.IPQuality != nil {
						if formatted := formatIPQualityLang(metric.IPQuality, lang, false); formatted != "" {
							metric.DisplayValue = formatted
						}
					}

					if maskIP {
						applyMetricIPMaskLang(&metric, m, lang)
					}
					if isEnglish(lang) {
						localizeMetricViewLang(&metric, m.Entries, m.Network, m.Text, maskIP, lang)
					}

					switch m.Status {
					case model.StatusSuccess:
						observed = true
					case model.StatusPartial:
						if strings.HasPrefix(m.ItemID, "service.") {
							observed = true
						} else {
							failed = true
						}
					case model.StatusRestricted:
						if strings.HasPrefix(m.ItemID, "service.") {
							// Streaming/AI geo-restriction proves the node reached the
							// service and is not a node connectivity failure.
							observed = true
						} else {
							failed = true
						}
					case model.StatusFailed, model.StatusTimeout:
						failed = true
					case model.StatusUnknown, model.StatusUnsupported, model.StatusSkipped:
						// Non-core inconclusive/unsupported/skipped probes (e.g. service CAPTCHA,
						// IP risk unavailable, UDP unsupported) do not mark a connected
						// node unhealthy.
						if isCoreHealthItem(m.ItemID) {
							missing = true
						}
					default:
						missing = true
					}
				} else {
					metric.Status, metric.Reason, metric.Detail = missingCell(backendID)
					if maskIP && metric.Detail != "" {
						metric.Detail = loc.maskBrackets(netinfo.Mask(metric.Detail))
					}
					switch metric.Status {
					case StatusPending:
						pending = true
					case StatusCanceled:
						canceled = true
					default:
						missing = true
					}
				}
				node.Metrics = append(node.Metrics, metric)
			}
		}
		// A node only reads as successful when every selected item was
		// observed; any failed item makes it partial (mixed) or failed, so a
		// dead node with only the kernel probe succeeding is not reported as a
		// healthy node (R2 failure attribution readability).
		// Cells still waiting for a running backend (or canceled with the
		// task) are not failures: a node with only successes and pending
		// cells reads as pending, not as an issue.
		switch {
		case observed && !failed && !missing && !pending && !canceled:
			node.State = model.StatusSuccess
		case failed && !observed:
			node.State = model.StatusFailed
		case (failed || missing) && observed:
			node.State = model.StatusPartial
		case pending:
			node.State = StatusPending
		case canceled:
			node.State = StatusCanceled
		default:
			node.State = model.StatusUnknown
		}
		view.Nodes = append(view.Nodes, node)
	}
	view.Stats = nodeStats(view.Nodes)
	if mode != "" && diagnosticMode(view) != mode {
		// No observation on this page can identify the mode. Preserve just
		// the selected test type, without restoring a hidden measurement.
		view.Items = append(view.Items, model.ItemView{ItemID: modeItemPrefix + mode,
			Label: diagnosticText(loc.en).diagnosticTitle(mode), Selected: true, Enabled: true})
	}
	return view
}

// nodeStats counts report nodes in the shared statistics semantics used by
// the PNG summary strip and the JSON view: pending/canceled nodes are neither
// healthy nor issues.
func nodeStats(nodes []model.NodeView) model.ReportStats {
	var s model.ReportStats
	for _, n := range nodes {
		switch n.State {
		case model.StatusSuccess:
			s.Healthy++
		case model.StatusFailed, model.StatusPartial:
			s.Issues++
		case StatusPending:
			s.Pending++
		case StatusCanceled:
			s.Canceled++
		default:
			// Mixed unknown nodes: classify by their metrics.
			hasSuccess, hasFail := false, false
			for _, m := range n.Metrics {
				isService := strings.HasPrefix(m.ItemID, "service.")
				switch m.Status {
				case model.StatusSuccess:
					hasSuccess = true
				case model.StatusPartial, model.StatusRestricted:
					if isService {
						hasSuccess = true
					} else {
						hasFail = true
					}
				case model.StatusFailed, model.StatusTimeout:
					hasFail = true
				}
			}
			if hasSuccess && !hasFail {
				s.Healthy++
			} else if hasFail {
				s.Issues++
			}
		}
	}
	s.Completed = len(nodes) - s.Pending - s.Canceled
	return s
}

// isCoreHealthItem reports whether an item measures core node connectivity,
// bandwidth, or primary exit reachability (as opposed to auxiliary/streaming
// probes whose unknown/unsupported outcomes do not imply an unhealthy node).
func isCoreHealthItem(itemID string) bool {
	switch itemID {
	case "latency.tcp", "connectivity.http", "latency.loss",
		"bandwidth.download", "bandwidth.upload",
		"topology.exit_ip":
		return true
	}
	return false
}

// awaiting reports whether a cell has no result yet because its backend is
// still running or the task was canceled; such cells stay out of
// availability denominators and issue lists.
func awaiting(status model.MeasurementStatus) bool {
	return status == StatusPending || status == StatusCanceled
}

// friendlyReasonLang returns the localized reason of a measurement and the
// raw technical message behind it (empty when the reason is the raw text).
func friendlyReasonLang(m model.Measurement, lang string) (string, string) {
	raw := ReasonLang(m, lang)
	if m.Message == "" {
		return raw, ""
	}
	zh, en := m.Reason, m.ReasonEN
	if zh == "" {
		var ok bool
		if zh, en, ok = model.FriendlyReason(m.Message); !ok {
			return raw, ""
		}
	}
	reason := zh
	if isEnglish(lang) && en != "" {
		reason = en
	}
	if reason == m.Message {
		return reason, ""
	}
	return reason, m.Message
}

// networkNoteLang returns the attribution note of an entry/exit observation.
func networkNoteLang(m model.Measurement, lang string) string {
	if m.NetworkNote == "" {
		return ""
	}
	if isEnglish(lang) {
		if m.NetworkNoteEN != "" {
			return m.NetworkNoteEN
		}
		return translateReasonEN(m.NetworkNote)
	}
	return m.NetworkNote
}

func isExitMetric(itemID string) bool {
	switch itemID {
	case "topology.exit_ip", "topology.exit_v4", "topology.exit_v6":
		return true
	}
	return false
}

func isHiddenItem(itemID string, hidden map[string]bool) bool {
	if len(hidden) == 0 {
		return false
	}
	if hidden[strings.ToLower(itemID)] {
		return true
	}
	if hidden["entry"] && itemID == "topology.node_entry" {
		return true
	}
	if hidden["exit"] && isExitMetric(itemID) {
		return true
	}
	return false
}

func filterSelectedItems(selected []string, hidden map[string]bool) []string {
	if len(hidden) == 0 {
		return selected
	}
	out := make([]string, 0, len(selected))
	for _, id := range selected {
		if !isHiddenItem(id, hidden) {
			out = append(out, id)
		}
	}
	return out
}

func filterItemViews(items []model.ItemView, hidden map[string]bool) []model.ItemView {
	if len(hidden) == 0 {
		return items
	}
	out := make([]model.ItemView, 0, len(items))
	for _, item := range items {
		if !isHiddenItem(item.ItemID, hidden) {
			out = append(out, item)
		}
	}
	return out
}

// sortedNodeOrder returns a copy of result.NodeOrder ordered according to sortBy.
// Ties always preserve original submission order.
func sortedNodeOrder(result model.ResultSet, sortBy string) []string {
	if len(result.NodeOrder) <= 1 || sortBy == "" || sortBy == model.SortOriginal {
		return result.NodeOrder
	}
	order := append([]string(nil), result.NodeOrder...)
	switch sortBy {
	case model.SortName:
		sort.SliceStable(order, func(i, j int) bool {
			na := strings.ToLower(strings.TrimSpace(result.NodeNames[order[i]]))
			nb := strings.ToLower(strings.TrimSpace(result.NodeNames[order[j]]))
			if na == "" {
				na = order[i]
			}
			if nb == "" {
				nb = order[j]
			}
			return na < nb
		})
	case model.SortLatencyAsc:
		type latStat struct {
			tcpSum, tcpCnt float64
			anySum, anyCnt float64
		}
		stats := make(map[string]*latStat, len(order))
		for i := range result.Measurements {
			m := &result.Measurements[i]
			if m.Status != model.StatusSuccess || !m.HasValue {
				continue
			}
			if m.ItemID != "latency.tcp" && m.ItemID != "latency.http" && m.Kind != model.MetricLatency && m.Unit != model.UnitMillisecond {
				continue
			}
			st := stats[m.NodeID]
			if st == nil {
				st = &latStat{}
				stats[m.NodeID] = st
			}
			if m.ItemID == "latency.tcp" {
				st.tcpSum += m.Value
				st.tcpCnt++
			}
			st.anySum += m.Value
			st.anyCnt++
		}
		metricVal := func(id string) (float64, bool) {
			st := stats[id]
			if st == nil {
				return 0, false
			}
			if st.tcpCnt > 0 {
				return st.tcpSum / st.tcpCnt, true
			}
			if st.anyCnt > 0 {
				return st.anySum / st.anyCnt, true
			}
			return 0, false
		}
		sort.SliceStable(order, func(i, j int) bool {
			va, oka := metricVal(order[i])
			vb, okb := metricVal(order[j])
			if oka != okb {
				return oka
			}
			if !oka {
				return false
			}
			return va < vb
		})
	case model.SortDownloadDesc, model.SortUploadDesc:
		wantItem := "bandwidth.download"
		wantKind := model.MetricDownload
		if sortBy == model.SortUploadDesc {
			wantItem = "bandwidth.upload"
			wantKind = model.MetricUpload
		}
		type bwStat struct {
			sum float64
			cnt int
		}
		stats := make(map[string]*bwStat, len(order))
		for i := range result.Measurements {
			m := &result.Measurements[i]
			if m.Status != model.StatusSuccess || !m.HasValue {
				continue
			}
			if m.ItemID != wantItem && m.Kind != wantKind {
				continue
			}
			st := stats[m.NodeID]
			if st == nil {
				st = &bwStat{}
				stats[m.NodeID] = st
			}
			st.sum += m.Value
			st.cnt++
		}
		metricVal := func(id string) (float64, bool) {
			st := stats[id]
			if st == nil || st.cnt == 0 {
				return 0, false
			}
			return st.sum / float64(st.cnt), true
		}
		sort.SliceStable(order, func(i, j int) bool {
			va, oka := metricVal(order[i])
			vb, okb := metricVal(order[j])
			if oka != okb {
				return oka
			}
			if !oka {
				return false
			}
			return va > vb
		})
	case model.SortUnlocksDesc:
		type unlockStat struct {
			full    int
			partial int
		}
		stats := make(map[string]*unlockStat, len(order))
		for i := range result.Measurements {
			m := &result.Measurements[i]
			if !strings.HasPrefix(m.ItemID, "service.") {
				continue
			}
			st := stats[m.NodeID]
			if st == nil {
				st = &unlockStat{}
				stats[m.NodeID] = st
			}
			switch m.Status {
			case model.StatusSuccess:
				st.full++
			case model.StatusPartial:
				st.partial++
			}
		}
		get := func(id string) unlockStat {
			if st := stats[id]; st != nil {
				return *st
			}
			return unlockStat{}
		}
		sort.SliceStable(order, func(i, j int) bool {
			a, b := get(order[i]), get(order[j])
			if a.full != b.full {
				return a.full > b.full
			}
			return a.partial > b.partial
		})
	}
	return order
}

func cloneNetwork(n netinfo.Network, maskIP bool) netinfo.Network {
	if !maskIP {
		return n
	}
	n.CIDR = ""
	if n.Organization != "" {
		n.Organization = netinfo.Mask(n.Organization)
	}
	if n.Detail != "" {
		n.Detail = netinfo.Mask(n.Detail)
	}
	return n
}

func cloneNetworks(src []netinfo.Network, maskIP bool) []netinfo.Network {
	if len(src) == 0 {
		return nil
	}
	out := make([]netinfo.Network, len(src))
	for i, n := range src {
		out[i] = cloneNetwork(n, maskIP)
	}
	return out
}

// formatNetwork formats a network entry/exit, omitting CIDR when maskIP is true
// so only flag, region and ASN remain visible.
func formatNetwork(n netinfo.Network, maskIP bool) string {
	return formatNetworkLang(n, maskIP, model.ReportLangZH)
}

func formatNetworkLang(n netinfo.Network, maskIP bool, lang string) string {
	if !maskIP && !isEnglish(lang) {
		return n.String()
	}
	return localeFor(lang).formatNetwork(n, maskIP)
}

var (
	cidrTokenRe      = regexp.MustCompile(`(?:(?:[0-9]{1,3}\.){3}[0-9]{1,3}|[0-9A-Fa-f:.]*:[0-9A-Fa-f:.]+)/[0-9]{1,3}`)
	entrySeparatorRe = regexp.MustCompile(`\s+/\s+`)
)

// stripCIDRAndMaskIP removes CIDR tokens (cleaning adjacent middot separators
// per " / "-delimited entry segment) and masks any remaining IPv4/IPv6 literals.
func stripCIDRAndMaskIP(s string) string {
	return stripCIDRAndMaskIPLang(s, model.ReportLangZH)
}

func stripCIDRAndMaskIPLang(s, lang string) string {
	if s == "" {
		return ""
	}
	loc := localeFor(lang)
	segments := entrySeparatorRe.Split(s, -1)
	cleanedSegs := make([]string, 0, len(segments))
	for _, seg := range segments {
		cleaned := cidrTokenRe.ReplaceAllStringFunc(seg, func(tok string) string {
			if _, err := netip.ParsePrefix(tok); err == nil {
				return ""
			}
			return tok
		})
		parts := strings.Split(cleaned, "·")
		kept := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				if loc.en {
					p = loc.localizeFlagRegionEN(p)
				}
				kept = append(kept, p)
			}
		}
		joined := strings.TrimSpace(strings.Join(kept, " · "))
		if joined != "" {
			cleanedSegs = append(cleanedSegs, loc.maskBrackets(netinfo.Mask(joined)))
		}
	}
	if len(cleanedSegs) == 0 && strings.TrimSpace(s) != "" {
		return loc.hiddenPlaceholder
	}
	return strings.Join(cleanedSegs, " / ")
}

func maskExitIPDisplay(text string, net *netinfo.Network, maskIP bool) string {
	return maskExitIPDisplayLang(text, net, maskIP, model.ReportLangZH)
}

func maskExitIPDisplayLang(text string, net *netinfo.Network, maskIP bool, lang string) string {
	loc := localeFor(lang)
	if !maskIP {
		if ip, locationText, ok := strings.Cut(strings.TrimPrefix(text, "ExitIP: "), " Location: "); ok {
			if locationText == "未知" || strings.EqualFold(locationText, "unknown") {
				return ip + " · " + loc.unknownRegion
			}
			if isEnglish(lang) {
				if net != nil && net.Country != "" {
					return ip + " · " + loc.region(net.Country)
				}
				return ip + " · " + loc.localizeFlagRegionEN(locationText)
			}
			return ip + " · " + locationText
		}
		if isEnglish(lang) && !strings.HasPrefix(text, "ExitIP: ") {
			if net != nil && (net.Country != "" || net.ASN > 0 || net.CIDR != "") {
				return formatNetworkLang(*net, false, lang)
			}
			return loc.localizeNetworkTextEN(text)
		}
		res := strings.Replace(strings.Replace(strings.TrimPrefix(text, "ExitIP: "), " Location: 未知", " · "+loc.unknownRegion, 1), " Location: ", " · ", 1)
		if isEnglish(lang) {
			return loc.localizeNetworkTextEN(res)
		}
		return res
	}
	if net != nil && (net.Country != "" || net.ASN > 0) {
		return formatNetworkLang(*net, true, lang)
	}
	if _, locationText, ok := strings.Cut(strings.TrimPrefix(text, "ExitIP: "), " Location: "); ok {
		locationText = strings.TrimSpace(locationText)
		if locationText == "" || locationText == "未知" || strings.EqualFold(locationText, "unknown") {
			return loc.unknownRegion
		}
		if isEnglish(lang) {
			locationText = loc.localizeFlagRegionEN(locationText)
		}
		return loc.maskBrackets(netinfo.Mask(locationText))
	}
	return stripCIDRAndMaskIPLang(strings.TrimPrefix(text, "ExitIP: "), lang)
}

// localizeMetricViewLang translates Chinese region/network/reason display values
// for English reports across both MaskIP=true and MaskIP=false paths, covering
// control.publicResult outputs (network.dns, topology.exit_ip/entry_ip/node_entry/
// exit_v4/exit_v6) and direct ReportView callers.
func localizeMetricViewLang(metric *model.MetricView, rawEntries []netinfo.Network, rawNetwork *netinfo.Network, rawText string, maskIP bool, lang string) {
	if !isEnglish(lang) {
		return
	}
	loc := localeFor(lang)
	if metric.Reason != "" {
		metric.Reason = reportReasonLang(*metric, lang)
	}
	switch {
	case strings.HasPrefix(metric.ItemID, "service."):
		metric.Summary = formatServiceSummaryLang(*metric, lang, true)
		if metric.Summary != "" {
			if metric.DisplayValue == "" || containsCJK(metric.DisplayValue) {
				metric.DisplayValue = metric.Summary
			}
			if containsCJK(metric.Text) {
				metric.Text = metric.Summary
			}
		}
		if metric.RegionSource != "" {
			metric.RegionSource = translateRegionSourceEN(metric.RegionSource)
		}
	case metric.ItemID == "network.udp":
		if lbl := formatNATTypeLabelLang(metric.NATType, lang, false); lbl != "" {
			metric.Text = lbl
			metric.DisplayValue = lbl
			if metric.Summary != "" {
				metric.Summary = lbl
			}
		} else {
			if containsCJK(metric.Text) {
				metric.Text = translateReasonEN(metric.Text)
			}
			if containsCJK(metric.DisplayValue) {
				metric.DisplayValue = translateReasonEN(metric.DisplayValue)
			}
			if containsCJK(metric.Summary) {
				metric.Summary = translateReasonEN(metric.Summary)
			}
		}
	case metric.ItemID == "network.ip_risk":
		if metric.Status == model.StatusSuccess && metric.IPQuality != nil {
			if formatted := formatIPQualityLang(metric.IPQuality, lang, false); formatted != "" {
				metric.DisplayValue = formatted
				if containsCJK(metric.Text) || metric.Text == "" {
					metric.Text = formatted
				}
				if metric.Summary != "" && containsCJK(metric.Summary) {
					metric.Summary = formatted
				}
			}
		} else {
			if containsCJK(metric.Text) {
				metric.Text = translateReasonEN(metric.Text)
			}
			if containsCJK(metric.DisplayValue) {
				metric.DisplayValue = translateReasonEN(metric.DisplayValue)
			}
		}
	case metric.ItemID == "network.dns":
		if metric.Text != "" {
			metric.Text = loc.localizeFlagRegionEN(metric.Text)
		}
		if metric.DisplayValue != "" {
			metric.DisplayValue = loc.localizeFlagRegionEN(metric.DisplayValue)
		}
	case metric.ItemID == "topology.node_entry":
		if !maskIP {
			if len(rawEntries) > 0 {
				parts := make([]string, 0, len(rawEntries))
				for _, e := range rawEntries {
					parts = append(parts, formatNetworkLang(e, false, lang))
				}
				joined := strings.Join(parts, " / ")
				if metric.HasText || metric.Text != "" {
					metric.Text = joined
				}
				if metric.HasText || metric.DisplayValue != "" || len(rawEntries) > 0 {
					metric.DisplayValue = joined
				}
			} else {
				if metric.Text != "" {
					metric.Text = loc.localizeNetworkTextEN(metric.Text)
				}
				if metric.DisplayValue != "" {
					metric.DisplayValue = loc.localizeNetworkTextEN(metric.DisplayValue)
				}
			}
		}
	case metric.ItemID == "topology.exit_ip":
		if !maskIP {
			src := rawText
			if src == "" {
				src = metric.Text
			}
			if src == "" {
				src = metric.DisplayValue
			}
			if metric.HasText || src != "" {
				formatted := maskExitIPDisplayLang(src, rawNetwork, false, lang)
				if metric.HasText || metric.Text != "" {
					metric.Text = formatted
				}
				if metric.HasText || metric.DisplayValue != "" {
					metric.DisplayValue = formatted
				}
			}
		}
	case metric.Unit == model.UnitIP || strings.HasPrefix(metric.ItemID, "topology."):
		if !maskIP {
			if rawNetwork != nil && (rawNetwork.Country != "" || rawNetwork.ASN > 0 || rawNetwork.CIDR != "") && (metric.HasText || metric.Text != "" || metric.DisplayValue != "") {
				formatted := formatNetworkLang(*rawNetwork, false, lang)
				if metric.HasText || metric.Text != "" {
					metric.Text = formatted
				}
				if metric.HasText || metric.DisplayValue != "" {
					metric.DisplayValue = formatted
				}
			} else {
				if metric.Text != "" {
					metric.Text = loc.localizeNetworkTextEN(metric.Text)
				}
				if metric.DisplayValue != "" {
					metric.DisplayValue = loc.localizeNetworkTextEN(metric.DisplayValue)
				}
			}
		}
	}
}

func applyMetricIPMask(metric *model.MetricView, raw model.Measurement) {
	maskMetricViewLang(metric, raw.Entries, raw.Network, raw.Text, model.ReportLangZH)
}

func applyMetricIPMaskLang(metric *model.MetricView, raw model.Measurement, lang string) {
	maskMetricViewLang(metric, raw.Entries, raw.Network, raw.Text, lang)
}

// maskMetricView applies uniform IP and CIDR masking across both BuildView and
// direct RenderView/RenderViewWithOptions paths.
func maskMetricView(metric *model.MetricView, rawEntries []netinfo.Network, rawNetwork *netinfo.Network, rawText string) {
	maskMetricViewLang(metric, rawEntries, rawNetwork, rawText, model.ReportLangZH)
}

func maskMetricViewLang(metric *model.MetricView, rawEntries []netinfo.Network, rawNetwork *netinfo.Network, rawText, lang string) {
	loc := localeFor(lang)
	if metric.Reason != "" {
		metric.Reason = loc.maskBrackets(netinfo.Mask(metric.Reason))
	}
	if metric.Detail != "" {
		metric.Detail = loc.maskBrackets(netinfo.Mask(metric.Detail))
	}
	if metric.Summary != "" {
		metric.Summary = loc.maskBrackets(netinfo.Mask(metric.Summary))
	}
	if metric.ExitRegion != "" {
		if code := canonicalISO2(metric.ExitRegion); code != "" {
			metric.ExitRegion = code
		} else {
			metric.ExitRegion = loc.maskBrackets(netinfo.Mask(metric.ExitRegion))
		}
	}
	switch {
	case metric.ItemID == "topology.exit_ip":
		src := rawText
		if src == "" {
			src = metric.Text
		}
		if src == "" {
			src = metric.DisplayValue
		}
		if metric.HasText || src != "" {
			masked := maskExitIPDisplayLang(src, rawNetwork, true, lang)
			if metric.HasText || metric.Text != "" {
				metric.Text = masked
			}
			if metric.HasText || metric.DisplayValue != "" {
				metric.DisplayValue = masked
			}
		}
	case metric.ItemID == "topology.node_entry":
		if len(rawEntries) > 0 {
			parts := make([]string, 0, len(rawEntries))
			for _, e := range rawEntries {
				parts = append(parts, formatNetworkLang(e, true, lang))
			}
			joined := strings.Join(parts, " / ")
			if metric.HasText || metric.Text != "" {
				metric.Text = joined
			}
			if metric.HasText || metric.DisplayValue != "" || len(rawEntries) > 0 {
				metric.DisplayValue = joined
			}
		} else {
			if metric.Text != "" {
				metric.Text = stripCIDRAndMaskIPLang(metric.Text, lang)
			}
			if metric.DisplayValue != "" {
				metric.DisplayValue = stripCIDRAndMaskIPLang(metric.DisplayValue, lang)
			}
		}
	case metric.Unit == model.UnitIP || strings.HasPrefix(metric.ItemID, "topology."):
		if rawNetwork != nil && (rawNetwork.Country != "" || rawNetwork.ASN > 0) && (metric.HasText || metric.Text != "" || metric.DisplayValue != "") {
			masked := formatNetworkLang(*rawNetwork, true, lang)
			if metric.HasText || metric.Text != "" {
				metric.Text = masked
			}
			if metric.HasText || metric.DisplayValue != "" {
				metric.DisplayValue = masked
			}
		} else {
			if metric.Text != "" {
				metric.Text = stripCIDRAndMaskIPLang(metric.Text, lang)
			}
			if metric.DisplayValue != "" {
				metric.DisplayValue = stripCIDRAndMaskIPLang(metric.DisplayValue, lang)
			}
		}
	default:
		if metric.Text != "" {
			metric.Text = loc.maskBrackets(netinfo.Mask(metric.Text))
		}
		if metric.DisplayValue != "" {
			metric.DisplayValue = loc.maskBrackets(netinfo.Mask(metric.DisplayValue))
		}
	}
}

// selectedItems returns the submitted selection in its stored order.
func selectedItems(result model.ResultSet) []string {
	if len(result.SelectedItems) > 0 {
		return result.SelectedItems
	}
	return result.Selection.Selected
}

// itemViews lists every offered item with its selection and availability, so
// "not selected" and "disabled" stay visible in the report.
func itemViews(result model.ResultSet) []model.ItemView {
	return itemViewsLang(result, model.ReportLangZH, true)
}

func itemViewsLang(result model.ResultSet, lang string, maskIP bool) []model.ItemView {
	selection := result.Selection
	selected := map[string]bool{}
	for _, id := range selectedItems(result) {
		selected[id] = true
	}
	seen := map[string]bool{}
	var out []model.ItemView
	for _, item := range selection.Offered {
		seen[item.ID] = true
		out = append(out, model.ItemView{
			ItemID: item.ID, Label: localizeItemLabel(item.ID, item.Label, lang, maskIP), Unit: item.Unit, Direction: item.Direction,
			Selected: selected[item.ID], Enabled: item.Enabled,
		})
	}
	for _, id := range selectedItems(result) {
		if seen[id] {
			continue
		}
		seen[id] = true
		label, unit, direction, _ := itemMeta(selection, id)
		out = append(out, model.ItemView{
			ItemID: id, Label: localizeItemLabel(id, label, lang, maskIP), Unit: unit, Direction: direction,
			Selected: true, Enabled: true,
		})
	}
	return out
}

func itemMeta(selection model.ItemSelection, itemID string) (label string, unit model.Unit, direction model.Direction, kind model.MetricKind) {
	if item, ok := selection.Item(itemID); ok {
		label = item.Label
		if label == "" {
			label = itemID
		}
		return label, item.Unit, item.Direction, item.Kind
	}
	return itemID, model.UnitNone, model.DirectionNone, ""
}

// DisplayValue is the single display formatter shared by text lines and the
// PNG renderer. Stored values keep their stored unit; only decimals are fixed
// so the image can be compared with the API record by unit and rounding.
func DisplayValue(m model.Measurement) string {
	if m.HasText && m.Text != "" {
		if !m.HasValue {
			return m.Text
		}
		switch m.Unit {
		case model.UnitText, model.UnitIP, model.UnitDegree, model.UnitNone, model.UnitBoolean:
			return m.Text
		}
	}
	if !m.HasValue {
		return ""
	}
	switch m.Unit {
	case model.UnitMillisecond:
		return formatFloat(m.Value, 2) + " ms"
	case model.UnitSecond:
		return formatFloat(m.Value, 3) + " s"
	case model.UnitMegabit:
		return formatFloat(m.Value, 2) + " Mbps"
	case model.UnitBytePerSec:
		return formatFloat(m.Value, 2) + " B/s"
	case model.UnitByte:
		return formatFloat(m.Value, 0) + " bytes"
	case model.UnitCount:
		return formatFloat(m.Value, 0)
	case model.UnitPercent:
		return formatFloat(m.Value, 2) + "%"
	case model.UnitBoolean:
		if m.Value != 0 {
			return "是"
		}
		return "否"
	case model.UnitText:
		return m.Text
	case model.UnitIP:
		return m.Text
	case model.UnitDegree:
		return m.Text
	default:
		return formatFloat(m.Value, 2)
	}
}

func formatFloat(value float64, decimals int) string {
	return strconv.FormatFloat(value, 'f', decimals, 64)
}

// Reason returns the failure/limitation reason for a measurement. It is empty
// for a completed observation that carries a value or text.
func Reason(m model.Measurement) string {
	switch m.Status {
	case model.StatusSuccess:
		if !m.HasValue && !m.HasText {
			return "成功但缺少结果值"
		}
		return m.Message
	case model.StatusPartial:
		return m.Message
	case model.StatusFailed:
		if m.Message != "" {
			return m.Message
		}
		return "检测失败"
	case model.StatusTimeout:
		if m.Message != "" {
			return m.Message
		}
		return "检测超时"
	case model.StatusRestricted:
		if m.Message != "" {
			return m.Message
		}
		return "目标明确限制访问"
	case model.StatusUnsupported:
		if m.Message != "" {
			return m.Message
		}
		return "该节点或检测项不受支持"
	case model.StatusUnknown:
		if m.Message != "" {
			return m.Message
		}
		return "无法判定"
	case model.StatusSkipped:
		if m.Message != "" {
			return m.Message
		}
		return "已跳过"
	}
	return m.Message
}

// StatusLabel returns the Chinese label used in reports.
func StatusLabel(status model.MeasurementStatus) string {
	switch status {
	case model.StatusSuccess:
		return "成功"
	case model.StatusFailed:
		return "失败"
	case model.StatusTimeout:
		return "超时"
	case model.StatusRestricted:
		return "受限"
	case model.StatusUnsupported:
		return "不支持"
	case model.StatusSkipped:
		return "跳过"
	case model.StatusUnknown:
		return "未知"
	case model.StatusPartial:
		return "部分失败"
	case StatusUnselected:
		return "未选择"
	case StatusMissing:
		return "无结果"
	case StatusPending:
		return "等待中"
	case StatusCanceled:
		return "已取消"
	}
	return string(status)
}

// TaskStateLabel returns the Chinese task state label.
func TaskStateLabel(state model.TaskState) string {
	switch state {
	case model.TaskPending:
		return "等待"
	case model.TaskRunning:
		return "运行中"
	case model.TaskPartial:
		return "部分失败"
	case model.TaskCompleted:
		return "完成"
	case model.TaskFailed:
		return "失败"
	case model.TaskCanceled:
		return "已取消"
	}
	return string(state)
}

// Lines returns a text representation of the report with full metric details.
func Lines(view model.ReportView) []Line {
	return LinesWithLang(view, model.ReportLangZH)
}

// LinesWithLang returns a localized text representation of the report ("zh" or "en").
func LinesWithLang(view model.ReportView, lang string) []Line {
	en := isEnglish(lang)
	var out []Line
	title := view.Title
	if en && localeFor(lang).isDefaultTitle(title) {
		title = defaultReportTitleEN
	}
	out = append(out, Line{Text: title, Kind: "title"})
	if en {
		out = append(out, Line{Text: "Status: " + TaskStateLabelLang(view.State, lang), Kind: "meta"})
	} else {
		out = append(out, Line{Text: "状态：" + TaskStateLabel(view.State), Kind: "meta"})
	}
	if !view.GeneratedAt.IsZero() {
		if en {
			out = append(out, Line{Text: "Generated: " + view.GeneratedAt.Format(reportTimestampFormat), Kind: "meta"})
		} else {
			out = append(out, Line{Text: "生成时间：" + view.GeneratedAt.Format(reportTimestampFormat), Kind: "meta"})
		}
	}
	totalPages := view.Page.TotalPages
	if totalPages <= 0 {
		totalPages = 1
	}
	if en {
		out = append(out, Line{Text: fmt.Sprintf("Page %d/%d (%s)", view.Page.Index+1, totalPages, localeFor(lang).nodeCount(view.Page.Total)), Kind: "meta"})
	} else {
		out = append(out, Line{Text: fmt.Sprintf("第 %d/%d 页（共 %d 个节点）", view.Page.Index+1, totalPages, view.Page.Total), Kind: "meta"})
	}
	out = append(out, Line{Text: "", Kind: "blank"})

	multiBackend := false
	seenBackend := map[string]bool{}
	for _, node := range view.Nodes {
		for _, metric := range node.Metrics {
			if metric.BackendID != "" {
				seenBackend[metric.BackendID] = true
			}
		}
	}
	if len(seenBackend) > 1 {
		multiBackend = true
	}

	for _, node := range view.Nodes {
		kind := "heading"
		switch node.State {
		case model.StatusFailed:
			kind = "failure"
		case model.StatusPartial:
			kind = "warning"
		}
		heading := "节点：" + node.Name
		if en {
			heading = "Node: " + node.Name
		}
		if node.State == model.StatusPartial || node.State == model.StatusFailed {
			heading += " — " + StatusLabelLang(node.State, lang)
		}
		out = append(out, Line{Text: heading, Kind: kind, Status: node.State})
		for _, metric := range node.Metrics {
			out = append(out, metricLineLang(metric, multiBackend, localeFor(lang).localizeBackendName(view.BackendNames[metric.BackendID]), lang))
		}
		if en {
			out = append(out, itemSummaryLang(view.Items, "Unselected", ", ", lang, func(item model.ItemView) bool {
				return !item.Selected && item.Enabled
			})...)
			out = append(out, itemSummaryLang(view.Items, "Unavailable", ", ", lang, func(item model.ItemView) bool {
				return !item.Enabled
			})...)
		} else {
			out = append(out, itemSummaryLang(view.Items, "未选择", "、", lang, func(item model.ItemView) bool {
				return !item.Selected && item.Enabled
			})...)
			out = append(out, itemSummaryLang(view.Items, "不可用", "、", lang, func(item model.ItemView) bool {
				return !item.Enabled
			})...)
		}
		out = append(out, Line{Text: "", Kind: "blank"})
	}
	if view.Failure != nil {
		reason := failureTextLang(view.Failure, lang)
		if en {
			out = append(out, Line{Text: "Task failure: " + reason, Kind: "failure"})
		} else {
			out = append(out, Line{Text: "任务失败原因：" + reason, Kind: "failure"})
		}
	}
	if en {
		out = append(out, Line{Text: "Legend: OK=passed; Failed/Timeout=incomplete; Missing=no reading; Pending=backend still running; Unselected=not requested", Kind: "legend"})
	} else {
		out = append(out, Line{Text: "图例：成功=已完成；失败/超时=未完成；无结果=缺少测量；等待中=后端仍在运行；未选择=本次未勾选", Kind: "legend"})
	}
	return out
}

func metricLineLang(metric model.MetricView, multiBackend bool, backendName, lang string) Line {
	en := isEnglish(lang)
	label := localizeItemLabel(metric.ItemID, metric.Label, lang, true)
	if label == "" {
		label = metric.ItemID
	}
	if multiBackend && metric.BackendID != "" {
		label = label + " [" + backendName + "]"
	}
	status := StatusLabelLang(metric.Status, lang)
	sep := "："
	openP, closeP := "（", "）"
	if en {
		sep = ": "
		openP, closeP = " (", ")"
	}
	switch metric.Status {
	case model.StatusSuccess:
		value := metric.DisplayValue
		if value == "" {
			value = metric.Text
		}
		if hasSTUNNATType(metric) {
			if lbl := formatNATTypeLabelLang(metric.NATType, lang, false); lbl != "" {
				value = lbl
			}
		} else if metric.ItemID == "network.ip_risk" && metric.IPQuality != nil {
			if formatted := formatIPQualityLang(metric.IPQuality, lang, false); formatted != "" {
				value = formatted
			}
		} else if isBandwidthMetric(metric) && metric.Threads > 1 && value != "" {
			value = appendBandwidthThreads(value, metric.Threads)
		} else if isCrossRegionUnlock(metric) && value != "" {
			if hint := crossRegionHintLang(metric, lang, false); hint != "" {
				value = stripCrossRegionSuffix(value) + " · " + hint
			}
		}
		if value == "" {
			if en {
				value = "no value"
			} else {
				value = "无值"
			}
		}
		text := label + sep + status + " " + value
		if metric.Reason != "" {
			text += openP + reportReasonLang(metric, lang) + closeP
		}
		return Line{Text: text, Kind: "success", Status: metric.Status}
	case model.StatusPartial:
		if strings.HasPrefix(metric.ItemID, "service.") {
			val := formatServiceSummaryLang(metric, lang, false)
			partialWord := "部分解锁"
			if en {
				partialWord = "Partial"
			}
			text := label + sep + partialWord + " " + val
			if !en && metric.HasText && metric.Text != "" && metric.Text != val {
				text += openP + metric.Text + closeP
			}
			return Line{Text: text, Kind: "warning", Status: metric.Status}
		}
		text := label + sep + status
		if metric.Reason != "" {
			text += openP + reportReasonLang(metric, lang) + closeP
		}
		return Line{Text: text, Kind: "warning", Status: metric.Status}
	case model.StatusRestricted, model.StatusUnknown, model.StatusUnsupported:
		if hasSTUNNATType(metric) {
			if natLbl := formatNATTypeLabelLang(metric.NATType, lang, false); natLbl != "" {
				text := label + sep + natLbl
				if metric.Reason != "" {
					text += openP + reportReasonLang(metric, lang) + closeP
				}
				return Line{Text: text, Kind: "warning", Status: metric.Status}
			}
		}
		text := label + sep + status
		if strings.HasPrefix(metric.ItemID, "service.") && metric.HasText && !en {
			return Line{Text: text + openP + metric.Text + closeP, Kind: "warning", Status: metric.Status}
		}
		if metric.Reason != "" {
			text += openP + reportReasonLang(metric, lang) + closeP
		}
		return Line{Text: text, Kind: "warning", Status: metric.Status}
	case StatusMissing, StatusPending, StatusCanceled:
		reason := metric.Reason
		if en {
			reason = translateReasonEN(reason)
		}
		if reason == "" || reason == status {
			return Line{Text: label + sep + status, Kind: "muted", Status: metric.Status}
		}
		return Line{Text: label + sep + status + openP + reason + closeP, Kind: "muted", Status: metric.Status}
	default:
		text := label + sep + status
		if metric.Reason != "" {
			text += openP + reportReasonLang(metric, lang) + closeP
		}
		return Line{Text: text, Kind: "failure", Status: metric.Status}
	}
}

// itemSummaryLang renders one compact line listing item labels matching keep.
func itemSummaryLang(items []model.ItemView, prefix, sep, lang string, keep func(model.ItemView) bool) []Line {
	var labels []string
	for _, item := range items {
		if !keep(item) {
			continue
		}
		label := localizeItemLabel(item.ItemID, item.Label, lang, true)
		if label == "" {
			label = item.ItemID
		}
		labels = append(labels, label)
	}
	if len(labels) == 0 {
		return nil
	}
	colon := "："
	if isEnglish(lang) {
		colon = ": "
	}
	return []Line{{Text: prefix + colon + strings.Join(labels, sep), Kind: "muted"}}
}

// AllLines returns the lines of every page for text-level verification.
func AllLines(result model.ResultSet, opts Options) []Line {
	lang := opts.effectiveLang()
	var out []Line
	for _, view := range BuildViews(result, opts) {
		out = append(out, LinesWithLang(view, lang)...)
	}
	return out
}
