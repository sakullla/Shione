// Package report renders TideEcho measurement records as per-node PNG reports.
//
// Every view and every line is derived from the same model.ResultSet the HTTP
// API returns, so values, units, status and failure reasons cannot drift
// between the JSON response and the image. The renderer only performs unit
// formatting, display rounding and pagination (technical solution step 4).
package report

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

// Report-local measurement states. They extend model.MeasurementStatus without
// changing the shared DTO: "unselected" and "missing" are presentation states
// derived from the task selection snapshot and the stored measurements.
const (
	StatusUnselected model.MeasurementStatus = "unselected"
	StatusMissing    model.MeasurementStatus = "missing"
)

// Options controls pagination and the report header.
type Options struct {
	// PageSize is the maximum number of nodes on one image. Zero or negative
	// renders all nodes onto a single unpaginated image.
	PageSize int
	// Title overrides the default report title.
	Title string
	// Now overrides the generated timestamp. Zero uses time.Now.
	Now time.Time
}

// EffectivePageSize returns the node count per page. Zero or negative disables
// pagination so all nodes render onto a single image.
func EffectivePageSize(pageSize, total int) int {
	if pageSize > 0 {
		return pageSize
	}
	return max(1, total)
}

func normalized(opts Options) Options {
	if strings.TrimSpace(opts.Title) == "" {
		opts.Title = "汐音测试报告"
	}
	return opts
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
	opts = normalized(opts)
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

// BuildView derives one page view from the shared result record.
func BuildView(result model.ResultSet, page model.Page, opts Options) model.ReportView {
	opts = normalized(opts)
	now := opts.Now
	if now.IsZero() {
		now = result.GeneratedAt
	}
	if now.IsZero() {
		now = time.Now()
	}
	view := model.ReportView{
		TaskID:      result.TaskID,
		Title:       opts.Title,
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
	view.Items = itemViews(result)
	start := page.Index * page.Size
	end := start + page.Size
	if start > len(result.NodeOrder) {
		start = len(result.NodeOrder)
	}
	if end > len(result.NodeOrder) {
		end = len(result.NodeOrder)
	}
	selected := selectedItems(result)
	backends := result.Backends
	if len(backends) == 0 {
		backends = []string{""}
	}
	pageNodes := make(map[string]bool, end-start)
	for _, id := range result.NodeOrder[start:end] {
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
	for index, nodeID := range result.NodeOrder[start:end] {
		name := result.NodeNames[nodeID]
		if name == "" {
			name = fmt.Sprintf("节点 %d", start+index+1)
		}
		node := model.NodeView{NodeID: nodeID, Name: name, Protocol: result.NodeProtocols[nodeID]}
		node.Entries = result.NodeEntrances[nodeID]
		var entries []string
		for _, entry := range result.NodeEntrances[nodeID] {
			entries = append(entries, entry.String())
		}
		node.Entrance = strings.Join(entries, " / ")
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
					metric.Entries = m.Entries
					metric.Network = m.Network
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
					metric.Reason = Reason(m)
					metric.FailureOwner = m.FailureOwner
					metric.Stats = m.Stats
					metric.Samples = m.Samples
					switch m.Status {
					case model.StatusSuccess:
						observed = true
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
