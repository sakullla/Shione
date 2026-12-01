package model

import "time"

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
	// succeeded and others failed; per-item measurements keep their own state.
	StatusPartial MeasurementStatus = "partial"
)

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
	// PayloadBytes counts only the upload request or download response body.
	// It remains available when a partially transferred measurement fails.
	PayloadBytes int64  `json:"payload_bytes,omitempty"`
	TaskID       string `json:"task_id"`
	NodeID       string `json:"node_id"`
	BackendID    string `json:"backend_id"`
	ItemID       string `json:"item_id"`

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

	Message  string    `json:"message,omitempty"`
	TestedAt time.Time `json:"tested_at"`
	// Attempt is the monotonically increasing execution attempt. A stale
	// attempt must never overwrite a newer result.
	Attempt int `json:"attempt"`
}

// ResultSet is the structured API result for one task. NodeOrder preserves the
// submission order and SelectedItems preserves the user selection, including
// items that were not executed or produced no value.
type ResultSet struct {
	TaskID        string            `json:"task_id"`
	State         TaskState         `json:"state"`
	NodeOrder     []string          `json:"node_order"`
	NodeNames     map[string]string `json:"node_names"`
	SelectedItems []string          `json:"selected_items"`
	Backends      []string          `json:"backends"`
	// Selection restores which items were offered/selected and which were
	// disabled (R5) from the same record as the measurements.
	Selection    ItemSelection `json:"selection,omitempty"`
	Measurements []Measurement `json:"measurements"`
	Failure      *Failure      `json:"failure,omitempty"`
	GeneratedAt  time.Time     `json:"generated_at"`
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
