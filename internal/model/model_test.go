package model

import "testing"

func TestFilterMatch(t *testing.T) {
	cases := []struct {
		name   string
		filter Filter
		node   string
		want   bool
	}{
		{"empty keeps", Filter{}, "Tokyo-01", true},
		{"include substring case insensitive", Filter{Include: []string{"tok"}}, "Tokyo-01", true},
		{"include miss", Filter{Include: []string{"us"}}, "Tokyo-01", false},
		{"exclude wins", Filter{Include: []string{"tok"}, Exclude: []string{"01"}}, "Tokyo-01", false},
		{"blank entries ignored", Filter{Include: []string{"  "}}, "Tokyo-01", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.filter.Match(tc.node); got != tc.want {
				t.Fatalf("Match(%q) = %v, want %v", tc.node, got, tc.want)
			}
		})
	}
}

func TestProgress(t *testing.T) {
	if got := (Progress{}).Percent(); got != 100 {
		t.Fatalf("empty progress = %v", got)
	}
	if got := (Progress{Total: 4, Done: 2}).Percent(); got != 50 {
		t.Fatalf("progress = %v", got)
	}
	if got := (Progress{Total: 2, Done: 1, Failed: 1}).Percent(); got != 100 {
		t.Fatalf("failed counts as done: %v", got)
	}
}

func TestTaskStateTerminal(t *testing.T) {
	if !TaskCompleted.Terminal() || !TaskPartial.Terminal() || !TaskFailed.Terminal() || !TaskCanceled.Terminal() {
		t.Fatal("terminal states not recognized")
	}
	if TaskRunning.Terminal() || TaskPending.Terminal() {
		t.Fatal("non-terminal state marked terminal")
	}
	// Partial still means the task is finished; only its summary is partial.
	if TaskPartial == TaskCompleted || TaskPartial == TaskFailed {
		t.Fatal("partial must stay a distinct state")
	}
}

func TestNewPage(t *testing.T) {
	p := NewPage(0, 10, 25)
	if p.TotalPages != 3 || p.Index != 0 {
		t.Fatalf("page = %+v", p)
	}
	if p := NewPage(99, 10, 25); p.Index != 2 {
		t.Fatalf("clamped index = %d", p.Index)
	}
	if p := NewPage(0, 0, 0); p.Size != 50 || p.TotalPages != 1 {
		t.Fatalf("default page = %+v", p)
	}
}

func TestResultSetFind(t *testing.T) {
	set := ResultSet{Measurements: []Measurement{
		{NodeID: "n1", ItemID: "latency", BackendID: "b1", Value: 10},
		{NodeID: "n1", ItemID: "latency", BackendID: "b2", Value: 20},
	}}
	if m, ok := set.Find("n1", "latency", "b2"); !ok || m.Value != 20 {
		t.Fatalf("find b2 = %+v %v", m, ok)
	}
	if m, ok := set.Find("n1", "latency", ""); !ok || m.Value != 10 {
		t.Fatalf("find any = %+v %v", m, ok)
	}
	if _, ok := set.Find("n2", "latency", ""); ok {
		t.Fatal("unexpected match")
	}
}

func TestItemSelection(t *testing.T) {
	sel := ItemSelection{
		Selected: []string{"latency"},
		Offered:  []TestItem{{ID: "latency", Label: "Latency", Unit: UnitMillisecond}},
	}
	if !sel.IsSelected("latency") || sel.IsSelected("download") {
		t.Fatal("selection mismatch")
	}
	if item, ok := sel.Item("latency"); !ok || item.Label != "Latency" {
		t.Fatalf("item = %+v %v", item, ok)
	}
}

func TestKernelVersionString(t *testing.T) {
	v := KernelVersion{Name: "mihomo", CoreVersion: "1.10.0", ModuleVersion: "v1.19.34"}
	if got := v.String(); got != "mihomo core=1.10.0 module=v1.19.34" {
		t.Fatalf("version string = %q", got)
	}
}

func TestMeasurementZeroValueDistinguishable(t *testing.T) {
	zero := Measurement{Status: StatusSuccess, HasValue: true, Value: 0, Unit: UnitMillisecond}
	if !zero.HasValue || zero.Status != StatusSuccess || zero.FailureOwner != OwnerNone {
		t.Fatalf("zero measurement = %+v", zero)
	}
	failed := Measurement{Status: StatusFailed, FailureOwner: OwnerNode, Message: "refused"}
	if failed.HasValue || failed.FailureOwner != OwnerNode {
		t.Fatalf("failed measurement = %+v", failed)
	}
	text := Measurement{Status: StatusSuccess, Unit: UnitText, HasText: true, Text: "Netflix: US"}
	if !text.HasText || text.Text == "" || text.HasValue {
		t.Fatalf("text measurement = %+v", text)
	}
	emptyText := Measurement{Status: StatusSuccess, Unit: UnitText}
	if emptyText.HasText || emptyText.Text != "" {
		t.Fatalf("empty text should be distinguishable: %+v", emptyText)
	}
}
