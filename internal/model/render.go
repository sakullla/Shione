package model

import (
	"github.com/tideecho/tideecho/internal/netinfo"
	"time"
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
	HasText      bool              `json:"has_text,omitempty"`
	Text         string            `json:"text,omitempty"`
	Reason       string            `json:"reason,omitempty"`
	FailureOwner FailureOwner      `json:"failure_owner,omitempty"`
	Stats        *Stats            `json:"stats,omitempty"`
	Samples      []Sample          `json:"samples,omitempty"`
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
