package model

// TestItem is a selectable detection item. The control service stores the
// selected IDs, the backend resolves them to an implementation (native or
// script) and every measurement references the same ID.
type TestItem struct {
	ID          string     `json:"id"`
	Label       string     `json:"label"`
	LabelEN     string     `json:"label_en,omitempty"`
	Description string     `json:"description,omitempty"`
	Kind        MetricKind `json:"kind"`
	Unit        Unit       `json:"unit"`
	Direction   Direction  `json:"direction"`
	// Version identifies the detector/script version that produced a result.
	Version string `json:"version,omitempty"`
	// Category is the R2 category: connectivity, bandwidth, topology or service.
	Category string `json:"category,omitempty"`
	// Group optionally categorizes service unlock items (e.g. "ai", "global", "tw", "jp").
	Group string `json:"group,omitempty"`
	// ScriptID is set when the item is implemented by a detection script.
	ScriptID string `json:"script_id,omitempty"`
	// Enabled reflects the administrator switch at submission time.
	Enabled bool `json:"enabled"`
}

// ItemSelection is the immutable snapshot of the offered items when a task is
// submitted. It lets reports distinguish "not selected", "disabled" and
// "selected but failed".
type ItemSelection struct {
	Selected []string   `json:"selected"`
	Offered  []TestItem `json:"offered"`
}

// IsSelected reports whether id was chosen.
func (s ItemSelection) IsSelected(id string) bool {
	for _, item := range s.Selected {
		if item == id {
			return true
		}
	}
	return false
}

// Item returns the offered definition for id.
func (s ItemSelection) Item(id string) (TestItem, bool) {
	for _, item := range s.Offered {
		if item.ID == id {
			return item, true
		}
	}
	return TestItem{}, false
}
