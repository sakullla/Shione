// Package report renders TideEcho measurement records as per-node PNG reports.
//
// Every view and every line is derived from the same model.ResultSet the HTTP
// API returns, so values, units, status and failure reasons cannot drift
// between the JSON response and the image. The renderer only performs unit
// formatting, display rounding, sorting, filtering and pagination.
package report

import (
	"fmt"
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

	defaultReportTitle = "汐音测试报告"
	defaultReportBrand = "Shione"
)

// Options controls pagination, HiDPI scaling, theme, header/footer text,
// column visibility, node sorting, and IP masking.
type Options struct {
	// PageSize is the maximum number of nodes on one image. Zero or negative
	// renders all nodes onto a single unpaginated image.
	PageSize int
	// Scale controls HiDPI rasterization density (1 or 2). Zero defaults to 2.
	Scale int
	// Theme selects the visual color palette ("light" or "dark"). Empty defaults to "light".
	Theme string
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
	// Now overrides the generated timestamp. Zero uses time.Now.
	Now time.Time
}

// OptionsFromPreferences converts shared model.ReportPreferences into renderer Options.
func OptionsFromPreferences(prefs model.ReportPreferences) Options {
	p := prefs.Normalized()
	opts := Options{
		PageSize: p.PageSize,
		Scale:    p.Scale,
		Theme:    p.Theme,
		Title:    p.Title,
		Brand:    p.Brand,
		Footer:   p.Footer,
		SortBy:   p.SortBy,
	}
	if p.HideColumns != nil {
		opts.HideColumns = make([]string, len(p.HideColumns))
		copy(opts.HideColumns, p.HideColumns)
	}
	if p.MaskIP != nil {
		v := *p.MaskIP
		opts.MaskIP = &v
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

func (o Options) effectiveScale() int {
	if o.Scale == 1 {
		return 1
	}
	return 2
}

func (o Options) effectiveTheme() string {
	if strings.EqualFold(strings.TrimSpace(o.Theme), model.ReportThemeDark) {
		return model.ReportThemeDark
	}
	return model.ReportThemeLight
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

func (o Options) maskIPEnabled() bool {
	return o.MaskIP == nil || *o.MaskIP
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
	opts.Brand = opts.effectiveBrand()
	opts.Footer = opts.effectiveFooter()
	opts.SortBy = opts.effectiveSortBy()
	if strings.TrimSpace(opts.Title) == "" {
		opts.Title = defaultReportTitle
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
	}
	view.BackendNames = make(map[string]string, len(result.Backends))
	for index, id := range result.Backends {
		name := result.BackendNames[id]
		if name == "" {
			name = fmt.Sprintf("执行位置 %d", index+1)
			if id == "local" {
				name = "本机"
			}
		}
		view.BackendNames[id] = name
	}
	view.Items = filterItemViews(itemViews(result), hidden)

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
		if name == "" {
			name = fmt.Sprintf("节点 %d", start+index+1)
		}
		proto := result.NodeProtocols[nodeID]
		if hidden["protocol"] {
			proto = ""
		}
		node := model.NodeView{NodeID: nodeID, Name: name, Protocol: proto}
		if !hidden["entry"] {
			rawEntries := result.NodeEntrances[nodeID]
			if len(rawEntries) > 0 {
				node.Entries = cloneNetworks(rawEntries, maskIP)
				entries := make([]string, 0, len(rawEntries))
				for _, entry := range rawEntries {
					entries = append(entries, formatNetwork(entry, maskIP))
				}
				node.Entrance = strings.Join(entries, " / ")
			}
		}
		observed, failed, missing := false, false, false
		for _, itemID := range selected {
			label, unit, direction, kind := itemMeta(result.Selection, itemID)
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
					metric.Summary = m.UnlockSummary()
					metric.Kind = m.Kind
					metric.Unit = m.Unit
					metric.Direction = m.Direction
					metric.Status = m.Status
					metric.HasValue = m.HasValue
					metric.Value = m.Value
					metric.DisplayValue = DisplayValue(m)
					metric.HasText = m.HasText
					metric.Text = m.Text
					metric.ServiceRegion = m.ServiceRegion
					metric.RegionSource = m.RegionSource
					metric.SiteRegion = m.SiteRegion
					metric.Evidence = m.Evidence
					metric.UnlockLevel = m.UnlockLevel()
					metric.Reason = Reason(m)
					metric.FailureOwner = m.FailureOwner
					metric.Stats = m.Stats
					metric.Samples = m.Samples

					if maskIP {
						applyMetricIPMask(&metric, m)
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
					case model.StatusFailed, model.StatusTimeout, model.StatusRestricted:
						failed = true
					default:
						missing = true
					}
				} else {
					metric.Status = StatusMissing
					metric.Reason = "无结果：后端未返回该项"
					missing = true
				}
				node.Metrics = append(node.Metrics, metric)
			}
		}
		// A node only reads as successful when every selected item was
		// observed; any failed item makes it partial (mixed) or failed, so a
		// dead node with only the kernel probe succeeding is not reported as a
		// healthy node (R2 failure attribution readability).
		switch {
		case observed && !failed && !missing:
			node.State = model.StatusSuccess
		case failed && !observed:
			node.State = model.StatusFailed
		case (failed || missing) && observed:
			node.State = model.StatusPartial
		default:
			node.State = model.StatusUnknown
		}
		view.Nodes = append(view.Nodes, node)
	}
	return view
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
	if !maskIP {
		return n.String()
	}
	var parts []string
	if n.Country != "" {
		parts = append(parts, netinfo.Region(n.Country))
	} else {
		parts = append(parts, "地区未知")
	}
	if n.ASN > 0 {
		parts = append(parts, fmt.Sprintf("AS%d", n.ASN))
	}
	return strings.Join(parts, " · ")
}

var (
	cidrTokenRe      = regexp.MustCompile(`(?:(?:[0-9]{1,3}\.){3}[0-9]{1,3}|[0-9A-Fa-f:.]*:[0-9A-Fa-f:.]+)/[0-9]{1,3}`)
	entrySeparatorRe = regexp.MustCompile(`\s+/\s+`)
)

// stripCIDRAndMaskIP removes CIDR tokens (cleaning adjacent middot separators
// per " / "-delimited entry segment) and masks any remaining IPv4/IPv6 literals.
func stripCIDRAndMaskIP(s string) string {
	if s == "" {
		return ""
	}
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
				kept = append(kept, p)
			}
		}
		joined := strings.TrimSpace(strings.Join(kept, " · "))
		if joined != "" {
			cleanedSegs = append(cleanedSegs, netinfo.Mask(joined))
		}
	}
	if len(cleanedSegs) == 0 && strings.TrimSpace(s) != "" {
		return "已隐藏"
	}
	return strings.Join(cleanedSegs, " / ")
}

func maskExitIPDisplay(text string, net *netinfo.Network, maskIP bool) string {
	if !maskIP {
		if ip, loc, ok := strings.Cut(strings.TrimPrefix(text, "ExitIP: "), " Location: "); ok {
			if loc == "未知" {
				return ip + " · 地区未知"
			}
			return ip + " · " + loc
		}
		return strings.Replace(strings.Replace(strings.TrimPrefix(text, "ExitIP: "), " Location: 未知", " · 地区未知", 1), " Location: ", " · ", 1)
	}
	if net != nil && (net.Country != "" || net.ASN > 0) {
		return formatNetwork(*net, true)
	}
	if _, loc, ok := strings.Cut(strings.TrimPrefix(text, "ExitIP: "), " Location: "); ok {
		loc = strings.TrimSpace(loc)
		if loc == "" || loc == "未知" {
			return "地区未知"
		}
		return netinfo.Mask(loc)
	}
	return stripCIDRAndMaskIP(strings.TrimPrefix(text, "ExitIP: "))
}

func applyMetricIPMask(metric *model.MetricView, raw model.Measurement) {
	maskMetricView(metric, raw.Entries, raw.Network, raw.Text)
}

// maskMetricView applies uniform IP and CIDR masking across both BuildView and
// direct RenderView/RenderViewWithOptions paths.
func maskMetricView(metric *model.MetricView, rawEntries []netinfo.Network, rawNetwork *netinfo.Network, rawText string) {
	if metric.Reason != "" {
		metric.Reason = netinfo.Mask(metric.Reason)
	}
	if metric.Summary != "" {
		metric.Summary = netinfo.Mask(metric.Summary)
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
			masked := maskExitIPDisplay(src, rawNetwork, true)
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
				parts = append(parts, formatNetwork(e, true))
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
				metric.Text = stripCIDRAndMaskIP(metric.Text)
			}
			if metric.DisplayValue != "" {
				metric.DisplayValue = stripCIDRAndMaskIP(metric.DisplayValue)
			}
		}
	case metric.Unit == model.UnitIP || strings.HasPrefix(metric.ItemID, "topology."):
		if rawNetwork != nil && (rawNetwork.Country != "" || rawNetwork.ASN > 0) && (metric.HasText || metric.Text != "" || metric.DisplayValue != "") {
			masked := formatNetwork(*rawNetwork, true)
			if metric.HasText || metric.Text != "" {
				metric.Text = masked
			}
			if metric.HasText || metric.DisplayValue != "" {
				metric.DisplayValue = masked
			}
		} else {
			if metric.Text != "" {
				metric.Text = stripCIDRAndMaskIP(metric.Text)
			}
			if metric.DisplayValue != "" {
				metric.DisplayValue = stripCIDRAndMaskIP(metric.DisplayValue)
			}
		}
	default:
		if metric.Text != "" {
			metric.Text = netinfo.Mask(metric.Text)
		}
		if metric.DisplayValue != "" {
			metric.DisplayValue = netinfo.Mask(metric.DisplayValue)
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
			ItemID: item.ID, Label: item.Label, Unit: item.Unit, Direction: item.Direction,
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
			ItemID: id, Label: label, Unit: unit, Direction: direction,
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
	var out []Line
	out = append(out, Line{Text: view.Title, Kind: "title"})
	out = append(out, Line{Text: "状态：" + TaskStateLabel(view.State), Kind: "meta"})
	if !view.GeneratedAt.IsZero() {
		out = append(out, Line{Text: "生成时间：" + view.GeneratedAt.Format("2006-01-02 15:04:05"), Kind: "meta"})
	}
	totalPages := view.Page.TotalPages
	if totalPages <= 0 {
		totalPages = 1
	}
	out = append(out, Line{Text: fmt.Sprintf("第 %d/%d 页（共 %d 个节点）", view.Page.Index+1, totalPages, view.Page.Total), Kind: "meta"})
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
		if node.State == model.StatusPartial || node.State == model.StatusFailed {
			heading += " — " + StatusLabel(node.State)
		}
		out = append(out, Line{Text: heading, Kind: kind, Status: node.State})
		for _, metric := range node.Metrics {
			out = append(out, metricLine(metric, multiBackend, view.BackendNames[metric.BackendID]))
		}
		out = append(out, itemSummary(view.Items, "未选择", func(item model.ItemView) bool {
			return !item.Selected && item.Enabled
		})...)
		out = append(out, itemSummary(view.Items, "不可用", func(item model.ItemView) bool {
			return !item.Enabled
		})...)
		out = append(out, Line{Text: "", Kind: "blank"})
	}
	if view.Failure != nil {
		reason := view.Failure.Message
		if reason == "" {
			reason = view.Failure.Code
		}
		out = append(out, Line{Text: "任务失败原因：" + reason, Kind: "failure"})
	}
	out = append(out, Line{Text: "图例：成功=已完成；失败/超时=未完成；无结果=缺少测量；未选择=本次未勾选", Kind: "legend"})
	return out
}

func metricLine(metric model.MetricView, multiBackend bool, backendName string) Line {
	label := metric.Label
	if label == "" {
		label = metric.ItemID
	}
	if multiBackend && metric.BackendID != "" {
		label = label + " [" + backendName + "]"
	}
	status := StatusLabel(metric.Status)
	switch metric.Status {
	case model.StatusSuccess:
		value := metric.DisplayValue
		if value == "" {
			value = metric.Text
		}
		if value == "" {
			value = "无值"
		}
		text := label + "：成功 " + value
		if metric.Reason != "" {
			text += "（" + metric.Reason + "）"
		}
		return Line{Text: text, Kind: "success", Status: metric.Status}
	case model.StatusPartial:
		if strings.HasPrefix(metric.ItemID, "service.") {
			val := metric.Summary
			if val == "" {
				val = metric.Text
			}
			if val == "" {
				val = "仅自制"
			}
			text := label + "：部分解锁 " + val
			if metric.HasText && metric.Text != "" && metric.Text != val {
				text += "（" + metric.Text + "）"
			}
			return Line{Text: text, Kind: "warning", Status: metric.Status}
		}
		text := label + "：" + status
		if metric.Reason != "" {
			text += "（" + metric.Reason + "）"
		}
		return Line{Text: text, Kind: "warning", Status: metric.Status}
	case model.StatusRestricted, model.StatusUnknown, model.StatusUnsupported:
		text := label + "：" + status
		if strings.HasPrefix(metric.ItemID, "service.") && metric.HasText {
			return Line{Text: text + "（" + metric.Text + "）", Kind: "warning", Status: metric.Status}
		}
		if metric.Reason != "" {
			text += "（" + metric.Reason + "）"
		}
		return Line{Text: text, Kind: "warning", Status: metric.Status}
	case StatusMissing:
		return Line{Text: label + "：" + status + "（" + metric.Reason + "）", Kind: "muted", Status: metric.Status}
	default:
		text := label + "：" + status
		if metric.Reason != "" {
			text += "（" + metric.Reason + "）"
		}
		return Line{Text: text, Kind: "failure", Status: metric.Status}
	}
}

// itemSummary renders one compact line listing item labels matching keep.
func itemSummary(items []model.ItemView, prefix string, keep func(model.ItemView) bool) []Line {
	var labels []string
	for _, item := range items {
		if !keep(item) {
			continue
		}
		label := item.Label
		if label == "" {
			label = item.ItemID
		}
		labels = append(labels, label)
	}
	if len(labels) == 0 {
		return nil
	}
	return []Line{{Text: prefix + "：" + strings.Join(labels, "、"), Kind: "muted"}}
}

// AllLines returns the lines of every page for text-level verification.
func AllLines(result model.ResultSet, opts Options) []Line {
	var out []Line
	for _, view := range BuildViews(result, opts) {
		out = append(out, Lines(view)...)
	}
	return out
}
