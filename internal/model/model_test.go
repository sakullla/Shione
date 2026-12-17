package model

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
)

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

func TestFilterValidateAndMatchNode(t *testing.T) {
	if err := (Filter{IncludeRegex: "^JP-\\d+$", ExcludeRegex: "test"}).Validate(); err != nil {
		t.Fatalf("valid regex rejected: %v", err)
	}
	if err := (Filter{IncludeRegex: "[invalid"}).Validate(); err == nil || !strings.Contains(err.Error(), "include_regex") {
		t.Fatalf("invalid include_regex err = %v", err)
	}
	if err := (Filter{ExcludeRegex: "(unclosed"}).Validate(); err == nil || !strings.Contains(err.Error(), "exclude_regex") {
		t.Fatalf("invalid exclude_regex err = %v", err)
	}

	f := Filter{
		IncludeRegex: `^(JP|SG)-\d+$`,
		ExcludeRegex: `03$`,
		Protocols:    []string{"vless", "shadowsocks", "hy2"},
	}
	if f.Empty() {
		t.Fatal("filter with regex/protocols reported empty")
	}
	cases := []struct {
		name, proto string
		want        bool
	}{
		{"JP-01", "vless", true},
		{"SG-02", "ss", true},
		{"JP-04", "hysteria2", true},
		{"JP-03", "vless", false},  // excluded by regex
		{"US-01", "vless", false},  // missed include_regex
		{"JP-01", "trojan", false}, // missed protocol
		{"JP-01", "", false},       // empty protocol rejected when protocols set
	}
	for _, tc := range cases {
		if got := f.MatchNode(tc.name, tc.proto); got != tc.want {
			t.Fatalf("MatchNode(%q, %q) = %v, want %v", tc.name, tc.proto, got, tc.want)
		}
	}
}

func TestCustomProbeValidation(t *testing.T) {
	valid := CustomProbe{
		ID:             "abema_jp",
		Name:           "Abema TV",
		Enabled:        true,
		URL:            "https://api.abema.io/v1/ip/check",
		Method:         "get",
		Headers:        map[string]string{"Accept": "application/json"},
		TimeoutSeconds: 10,
		Full:           ProbeMatch{StatusCodes: []int{200}, BodyRegex: `"isoCountryCode":"JP"`},
		Restricted:     ProbeMatch{StatusCodes: []int{403}},
		RegionRegex:    `"isoCountryCode":"([A-Z]{2})"`,
		RegionSource:   "body",
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid probe rejected: %v", err)
	}
	if got := valid.ItemID(); got != "service.custom.abema_jp" {
		t.Fatalf("ItemID = %q", got)
	}
	if id, ok := CustomProbeID(valid.ItemID()); !ok || id != "abema_jp" {
		t.Fatalf("CustomProbeID = %q %v", id, ok)
	}
	norm := valid.Normalized()
	if norm.Method != "GET" || !norm.ShouldFollowRedirects() {
		t.Fatalf("normalized = %+v", norm)
	}

	badCases := []struct {
		name  string
		mut   func(*CustomProbe)
		field string
	}{
		{"bad id uppercase", func(p *CustomProbe) { p.ID = "Abema" }, "id"},
		{"empty name", func(p *CustomProbe) { p.Name = "   " }, "name"},
		{"bad url scheme", func(p *CustomProbe) { p.URL = "ftp://example.com" }, "url"},
		{"bad method", func(p *CustomProbe) { p.Method = "DELETE" }, "method"},
		{"header newline", func(p *CustomProbe) { p.Headers = map[string]string{"X-Test": "a\nb"} }, "headers"},
		{"timeout too high", func(p *CustomProbe) { p.TimeoutSeconds = 31 }, "timeout_seconds"},
		{"bad status code", func(p *CustomProbe) { p.Full.StatusCodes = []int{99} }, "status_codes"},
		{"bad body regex", func(p *CustomProbe) { p.Full.BodyRegex = "[bad" }, "body_regex"},
		{"no conditions", func(p *CustomProbe) { p.Full = ProbeMatch{}; p.Restricted = ProbeMatch{} }, "match"},
		{"region regex no capture", func(p *CustomProbe) { p.RegionRegex = "[A-Z]{2}" }, "region_regex"},
		{"bad region source", func(p *CustomProbe) { p.RegionSource = "cookie" }, "region_source"},
		{"bad restricted url regex", func(p *CustomProbe) { p.RestrictedURLRegex = "[bad" }, "restricted_url_regex"},
		{"bad full url regex", func(p *CustomProbe) { p.FullURLRegex = "(bad" }, "full_url_regex"},
		{"bad partial url regex", func(p *CustomProbe) { p.PartialURLRegex = "*bad" }, "partial_url_regex"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			p := valid.Clone()
			tc.mut(&p)
			err := p.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("Validate() = %v, want error containing %q", err, tc.field)
			}
		})
	}
	if err := ValidateCustomProbes([]CustomProbe{valid, valid}); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate IDs err = %v", err)
	}
}

func TestReviewServiceEvidenceAndUnlockSummary(t *testing.T) {
	// New HTTP probe full unlock passes review.
	m := Measurement{
		ItemID:        "service.netflix",
		Status:        StatusSuccess,
		Evidence:      "http_probe_full",
		ServiceRegion: "US",
	}
	ReviewServiceEvidence(&m)
	if m.Status != StatusSuccess || m.UnlockLevel() != UnlockFull || m.UnlockSummary() != "解锁 🇺🇸 US" {
		t.Fatalf("netflix full = %+v summary=%q level=%q", m, m.UnlockSummary(), m.UnlockLevel())
	}

	// Originals-only partial unlock passes review.
	partial := Measurement{
		ItemID:        "service.netflix",
		Status:        StatusPartial,
		Evidence:      "http_probe_originals",
		ServiceRegion: "JP",
	}
	ReviewServiceEvidence(&partial)
	if partial.Status != StatusPartial || partial.UnlockLevel() != UnlockPartial || partial.UnlockSummary() != "仅自制 🇯🇵 JP" {
		t.Fatalf("netflix partial = %+v summary=%q level=%q", partial, partial.UnlockSummary(), partial.UnlockLevel())
	}

	// Custom probe partial unlock preserves custom PartialLabel.
	custom := Measurement{
		ItemID:        "service.custom.abema",
		Status:        StatusPartial,
		Evidence:      "http_probe_custom",
		PartialLabel:  "仅预告",
		ServiceRegion: "JP",
	}
	ReviewServiceEvidence(&custom)
	if custom.Status != StatusPartial || custom.UnlockSummary() != "仅预告 🇯🇵 JP" {
		t.Fatalf("custom partial = %+v summary=%q", custom, custom.UnlockSummary())
	}

	// Missing evidence is still downgraded to StatusUnknown.
	legacy := Measurement{
		ItemID:        "service.netflix",
		Status:        StatusSuccess,
		ServiceRegion: "US",
	}
	ReviewServiceEvidence(&legacy)
	if legacy.Status != StatusUnknown || legacy.ServiceRegion != "" {
		t.Fatalf("legacy without evidence not downgraded: %+v", legacy)
	}

	// Rate limited summary and level.
	limited := Measurement{
		ItemID:  "service.youtube",
		Status:  StatusUnknown,
		Message: "服务限流",
	}
	if limited.UnlockLevel() != UnlockRateLimited || limited.UnlockSummary() != "限流" {
		t.Fatalf("rate limited level=%q summary=%q", limited.UnlockLevel(), limited.UnlockSummary())
	}

	// UK ServiceRegion canonicalizes to GB flag + code, and DescribeServiceRegion uses concise names.
	uk := Measurement{
		ItemID:        "service.netflix",
		Status:        StatusSuccess,
		Evidence:      "http_probe_full",
		ServiceRegion: "UK",
		HasText:       true,
		Text:          "完整解锁 · UK",
	}
	uk.DescribeServiceRegion()
	if uk.UnlockSummary() != "解锁 🇬🇧 GB" || !strings.Contains(uk.Text, "🇬🇧 英国") {
		t.Fatalf("uk service = summary:%q text:%q", uk.UnlockSummary(), uk.Text)
	}
	hk := Measurement{
		ItemID:        "service.netflix",
		Status:        StatusSuccess,
		Evidence:      "http_probe_full",
		ServiceRegion: "HK",
		HasText:       true,
		Text:          "完整解锁 · HK",
	}
	hk.DescribeServiceRegion()
	if !strings.Contains(hk.Text, "🇭🇰 香港") || strings.Contains(hk.Text, "特别行政区") {
		t.Fatalf("hk service text = %q, want concise 香港", hk.Text)
	}
}

func TestReportPreferencesValidationAndMerge(t *testing.T) {
	base := DefaultReportPreferences()
	if base.Scale != 2 || base.Theme != ReportThemeLight || base.MaskIP == nil || !*base.MaskIP {
		t.Fatalf("defaults = %+v", base)
	}
	if err := (ReportPreferences{Scale: 3}).Validate(); err == nil {
		t.Fatal("scale 3 accepted")
	}
	if err := (ReportPreferences{Theme: "neon"}).Validate(); err == nil {
		t.Fatal("invalid theme accepted")
	}
	if err := (ReportPreferences{SortBy: "random"}).Validate(); err == nil {
		t.Fatal("invalid sort_by accepted")
	}
	maskFalse := false
	merged := base.Merge(ReportPreferences{
		Theme:       "DARK",
		Title:       " Custom Report ",
		HideColumns: []string{"protocol", "protocol", "exit"},
		SortBy:      SortLatencyAsc,
		MaskIP:      &maskFalse,
	})
	if merged.Scale != 2 || merged.Theme != ReportThemeDark || merged.Title != "Custom Report" ||
		len(merged.HideColumns) != 2 || merged.SortBy != SortLatencyAsc || *merged.MaskIP != false {
		t.Fatalf("merged = %+v", merged)
	}
}

func TestReportThemesValidationNormalizationAndMerge(t *testing.T) {
	themes := ReportThemes()
	wantThemes := []string{ReportThemeLight, ReportThemeDark, ReportThemeOcean, ReportThemePaper}
	if len(themes) != len(wantThemes) {
		t.Fatalf("ReportThemes() = %v, want %v", themes, wantThemes)
	}
	for i := range wantThemes {
		if themes[i] != wantThemes[i] {
			t.Fatalf("ReportThemes()[%d] = %q, want %q", i, themes[i], wantThemes[i])
		}
	}
	// Returned slice must be a fresh copy.
	themes[0] = "mutated"
	if ReportThemes()[0] != ReportThemeLight {
		t.Fatalf("ReportThemes() aliased internal slice: %v", ReportThemes())
	}

	if DefaultReportPreferences().Theme != ReportThemeLight {
		t.Fatalf("default theme = %q, want %q", DefaultReportPreferences().Theme, ReportThemeLight)
	}

	validCases := []struct {
		raw        string
		normalized string
		resolved   string
	}{
		{"", "", ReportThemeLight},
		{"   ", "", ReportThemeLight},
		{"light", ReportThemeLight, ReportThemeLight},
		{" LIGHT ", ReportThemeLight, ReportThemeLight},
		{"dark", ReportThemeDark, ReportThemeDark},
		{"Dark", ReportThemeDark, ReportThemeDark},
		{"ocean", ReportThemeOcean, ReportThemeOcean},
		{" OCEAN ", ReportThemeOcean, ReportThemeOcean},
		{"paper", ReportThemePaper, ReportThemePaper},
		{"\tPaper\n", ReportThemePaper, ReportThemePaper},
	}
	for _, tc := range validCases {
		if !ValidReportTheme(tc.raw) {
			t.Fatalf("ValidReportTheme(%q) = false, want true", tc.raw)
		}
		if got := NormalizeReportTheme(tc.raw); got != tc.resolved {
			t.Fatalf("NormalizeReportTheme(%q) = %q, want %q", tc.raw, got, tc.resolved)
		}
		prefs := ReportPreferences{Theme: tc.raw}
		if err := prefs.Validate(); err != nil {
			t.Fatalf("ReportPreferences{Theme:%q}.Validate() = %v, want nil", tc.raw, err)
		}
		norm := prefs.Normalized()
		if norm.Theme != tc.normalized {
			t.Fatalf("ReportPreferences{Theme:%q}.Normalized().Theme = %q, want %q", tc.raw, norm.Theme, tc.normalized)
		}
		if err := norm.Validate(); err != nil {
			t.Fatalf("normalized ReportPreferences{Theme:%q}.Validate() = %v, want nil", tc.raw, err)
		}
	}

	for _, bad := range []string{"neon", "midnight", "sepia", "light-dark", "blue"} {
		if ValidReportTheme(bad) {
			t.Fatalf("ValidReportTheme(%q) = true, want false", bad)
		}
		if got := NormalizeReportTheme(bad); got != ReportThemeLight {
			t.Fatalf("NormalizeReportTheme(%q) = %q, want default %q", bad, got, ReportThemeLight)
		}
		prefs := ReportPreferences{Theme: bad}
		if err := prefs.Validate(); err == nil || !strings.Contains(err.Error(), "theme:") {
			t.Fatalf("ReportPreferences{Theme:%q}.Validate() = %v, want theme error", bad, err)
		}
		if err := prefs.Normalized().Validate(); err == nil {
			t.Fatalf("normalized invalid theme %q unexpectedly passed Validate()", bad)
		}
	}

	// Merge overlays all 4 themes cleanly, inherits on empty, and ignores invalid themes.
	base := DefaultReportPreferences()
	ocean := base.Merge(ReportPreferences{Theme: " OCEAN "})
	if ocean.Theme != ReportThemeOcean {
		t.Fatalf("ocean merged theme = %q, want %q", ocean.Theme, ReportThemeOcean)
	}
	inherited := ocean.Merge(ReportPreferences{Theme: "   "})
	if inherited.Theme != ReportThemeOcean {
		t.Fatalf("empty override clobbered theme: got %q, want %q", inherited.Theme, ReportThemeOcean)
	}
	paper := ocean.Merge(ReportPreferences{Theme: "Paper"})
	if paper.Theme != ReportThemePaper {
		t.Fatalf("paper merged theme = %q, want %q", paper.Theme, ReportThemePaper)
	}
	ignoredBad := paper.Merge(ReportPreferences{Theme: "neon"})
	if ignoredBad.Theme != ReportThemePaper {
		t.Fatalf("invalid override clobbered theme: got %q, want %q", ignoredBad.Theme, ReportThemePaper)
	}
}

func TestReportPreferencesHideColumnsNilVsEmptySemantics(t *testing.T) {
	// 1. IsEmpty distinguishes nil vs non-nil empty HideColumns.
	if !(ReportPreferences{}).IsEmpty() {
		t.Fatal("zero ReportPreferences should be empty")
	}
	if (ReportPreferences{HideColumns: []string{}}).IsEmpty() {
		t.Fatal("explicit empty HideColumns should not be considered empty")
	}
	if (ReportPreferences{Theme: ReportThemeDark}).IsEmpty() {
		t.Fatal("ReportPreferences with Theme should not be empty")
	}

	// 2. Clone preserves nil vs non-nil empty HideColumns and deep copies elements.
	nilClone := (ReportPreferences{}).Clone()
	if nilClone.HideColumns != nil {
		t.Fatalf("nil Clone().HideColumns = %#v, want nil", nilClone.HideColumns)
	}
	emptyClone := (ReportPreferences{HideColumns: []string{}}).Clone()
	if emptyClone.HideColumns == nil || len(emptyClone.HideColumns) != 0 {
		t.Fatalf("empty Clone().HideColumns = %#v, want non-nil empty slice", emptyClone.HideColumns)
	}
	orig := ReportPreferences{HideColumns: []string{"protocol"}}
	copied := orig.Clone()
	copied.HideColumns[0] = "mutated"
	if orig.HideColumns[0] != "protocol" {
		t.Fatalf("Clone() shared backing array: orig = %+v", orig.HideColumns)
	}

	// 3. Normalized preserves nil vs non-nil empty (including when all entries are whitespace).
	if got := (ReportPreferences{}).Normalized(); got.HideColumns != nil {
		t.Fatalf("nil Normalized().HideColumns = %#v, want nil", got.HideColumns)
	}
	if got := (ReportPreferences{HideColumns: []string{}}).Normalized(); got.HideColumns == nil || len(got.HideColumns) != 0 {
		t.Fatalf("empty Normalized().HideColumns = %#v, want non-nil empty slice", got.HideColumns)
	}
	if got := (ReportPreferences{HideColumns: []string{" ", "\t"}}).Normalized(); got.HideColumns == nil || len(got.HideColumns) != 0 {
		t.Fatalf("blank-entries Normalized().HideColumns = %#v, want non-nil empty slice", got.HideColumns)
	}
	if got := (ReportPreferences{HideColumns: []string{" protocol ", "protocol", "exit"}}).Normalized(); len(got.HideColumns) != 2 || got.HideColumns[0] != "protocol" || got.HideColumns[1] != "exit" {
		t.Fatalf("dedup Normalized().HideColumns = %#v", got.HideColumns)
	}

	// 4. JSON Marshal/Unmarshal preserves nil (omitted) vs []string{} ("hide_columns":[]) vs populated.
	rawNil, err := json.Marshal(ReportPreferences{Theme: ReportThemeDark})
	if err != nil {
		t.Fatalf("marshal nil: %v", err)
	}
	if strings.Contains(string(rawNil), "hide_columns") {
		t.Fatalf("nil HideColumns should be omitted from JSON, got %s", rawNil)
	}
	var decodedNil ReportPreferences
	if err := json.Unmarshal(rawNil, &decodedNil); err != nil {
		t.Fatalf("unmarshal omitted: %v", err)
	}
	if decodedNil.HideColumns != nil {
		t.Fatalf("unmarshal omitted HideColumns = %#v, want nil", decodedNil.HideColumns)
	}

	var decodedNull ReportPreferences
	if err := json.Unmarshal([]byte(`{"theme":"dark","hide_columns":null}`), &decodedNull); err != nil {
		t.Fatalf("unmarshal null field: %v", err)
	}
	if decodedNull.HideColumns != nil {
		t.Fatalf("unmarshal null HideColumns = %#v, want nil", decodedNull.HideColumns)
	}

	rawEmpty, err := json.Marshal(ReportPreferences{HideColumns: []string{}})
	if err != nil {
		t.Fatalf("marshal empty: %v", err)
	}
	if !strings.Contains(string(rawEmpty), `"hide_columns":[]`) {
		t.Fatalf("explicit empty HideColumns JSON = %s, want \"hide_columns\":[]", rawEmpty)
	}
	var decodedEmpty ReportPreferences
	if err := json.Unmarshal(rawEmpty, &decodedEmpty); err != nil {
		t.Fatalf("unmarshal empty: %v", err)
	}
	if decodedEmpty.HideColumns == nil || len(decodedEmpty.HideColumns) != 0 {
		t.Fatalf("unmarshal [] HideColumns = %#v, want non-nil empty slice", decodedEmpty.HideColumns)
	}

	rawCols, err := json.Marshal(ReportPreferences{HideColumns: []string{"protocol", "exit"}})
	if err != nil {
		t.Fatalf("marshal populated: %v", err)
	}
	var decodedCols ReportPreferences
	if err := json.Unmarshal(rawCols, &decodedCols); err != nil {
		t.Fatalf("unmarshal populated: %v", err)
	}
	if len(decodedCols.HideColumns) != 2 || decodedCols.HideColumns[0] != "protocol" || decodedCols.HideColumns[1] != "exit" {
		t.Fatalf("unmarshal populated HideColumns = %#v", decodedCols.HideColumns)
	}

	// Unmarshaling top-level null leaves existing struct intact.
	existing := ReportPreferences{Theme: ReportThemeDark, HideColumns: []string{"protocol"}}
	if err := json.Unmarshal([]byte("null"), &existing); err != nil {
		t.Fatalf("unmarshal top-level null: %v", err)
	}
	if existing.Theme != ReportThemeDark || len(existing.HideColumns) != 1 {
		t.Fatalf("top-level null altered existing prefs: %+v", existing)
	}

	// 5. Merge inherits base when nil and clears base when explicit []string{}.
	base := DefaultReportPreferences().Merge(ReportPreferences{HideColumns: []string{"protocol", "exit"}})
	inherited := base.Merge(ReportPreferences{Theme: ReportThemeDark})
	if len(inherited.HideColumns) != 2 || inherited.HideColumns[0] != "protocol" {
		t.Fatalf("nil override failed to inherit HideColumns: %#v", inherited.HideColumns)
	}
	cleared := base.Merge(decodedEmpty)
	if cleared.HideColumns == nil || len(cleared.HideColumns) != 0 {
		t.Fatalf("explicit []string{} override failed to clear HideColumns: %#v", cleared.HideColumns)
	}
	replaced := base.Merge(ReportPreferences{HideColumns: []string{"entry"}})
	if len(replaced.HideColumns) != 1 || replaced.HideColumns[0] != "entry" {
		t.Fatalf("populated override failed to replace HideColumns: %#v", replaced.HideColumns)
	}
}

func TestMeasurementAndMetricViewProbeExtensionsJSON(t *testing.T) {
	// 1. Legacy JSON without new fields unmarshals to zero/nil cleanly.
	legacyJSON := `{"task_id":"t1","node_id":"n1","backend_id":"b1","item_id":"bandwidth.download","kind":"download","unit":"Mbps","direction":"download","status":"success","has_value":true,"value":120.5}`
	var legacy Measurement
	if err := json.Unmarshal([]byte(legacyJSON), &legacy); err != nil {
		t.Fatalf("unmarshal legacy measurement: %v", err)
	}
	if legacy.Threads != 0 || legacy.NATType != "" || legacy.IPQuality != nil || legacy.UnlockRelation != "" || legacy.ExitRegion != "" {
		t.Fatalf("legacy zero fields polluted: %+v", legacy)
	}
	encodedLegacy, err := json.Marshal(legacy)
	if err != nil {
		t.Fatalf("marshal legacy: %v", err)
	}
	for _, key := range []string{`"threads"`, `"nat_type"`, `"ip_quality"`, `"unlock_relation"`, `"exit_region"`} {
		if strings.Contains(string(encodedLegacy), key) {
			t.Fatalf("zero field %s not omitted: %s", key, encodedLegacy)
		}
	}

	// 2. Populated fields round-trip on Measurement and MetricView.
	score := 12.5
	native := true
	proxy := false
	vpn := true
	tor := false
	q := &IPQuality{
		Score:     &score,
		RiskLevel: "low",
		IPType:    "hosting",
		Native:    &native,
		Proxy:     &proxy,
		VPN:       &vpn,
		Tor:       &tor,
		Tags:      []string{"abuser"},
	}
	orig := Measurement{
		TaskID:         "t2",
		NodeID:         "n2",
		BackendID:      "b1",
		ItemID:         "network.ip_risk",
		Status:         StatusSuccess,
		HasValue:       true,
		Value:          12.5,
		Threads:        4,
		NATType:        NATFullCone,
		IPQuality:      q,
		UnlockRelation: UnlockRelationCrossRegion,
		ExitRegion:     "US",
	}
	raw, err := json.Marshal(orig)
	if err != nil {
		t.Fatalf("marshal extended measurement: %v", err)
	}
	var decoded Measurement
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal extended measurement: %v", err)
	}
	if decoded.Threads != 4 || decoded.NATType != NATFullCone || decoded.UnlockRelation != UnlockRelationCrossRegion || decoded.ExitRegion != "US" {
		t.Fatalf("decoded fields mismatch: %+v", decoded)
	}
	if decoded.IPQuality == nil || decoded.IPQuality.Score == nil || *decoded.IPQuality.Score != 12.5 ||
		decoded.IPQuality.RiskLevel != "low" || decoded.IPQuality.IPType != "hosting" ||
		decoded.IPQuality.Native == nil || !*decoded.IPQuality.Native ||
		decoded.IPQuality.Proxy == nil || *decoded.IPQuality.Proxy ||
		decoded.IPQuality.VPN == nil || !*decoded.IPQuality.VPN ||
		decoded.IPQuality.Tor == nil || *decoded.IPQuality.Tor ||
		len(decoded.IPQuality.Tags) != 1 || decoded.IPQuality.Tags[0] != "abuser" {
		t.Fatalf("decoded IPQuality mismatch: %+v", decoded.IPQuality)
	}

	// Clone is independent of original.
	cloned := q.Clone()
	*cloned.Score = 99
	*cloned.Native = false
	cloned.Tags[0] = "mutated"
	if *q.Score != 12.5 || !*q.Native || q.Tags[0] != "abuser" {
		t.Fatalf("IPQuality.Clone aliased original: %+v", q)
	}
	if (*IPQuality)(nil).Clone() != nil {
		t.Fatal("nil Clone must return nil")
	}

	// MetricView round-trip.
	mv := MetricView{
		ItemID:         "service.netflix",
		Threads:        8,
		NATType:        NATSymmetric,
		IPQuality:      q.Clone(),
		UnlockRelation: UnlockRelationNative,
		ExitRegion:     "JP",
	}
	mvRaw, err := json.Marshal(mv)
	if err != nil {
		t.Fatalf("marshal MetricView: %v", err)
	}
	var mvDec MetricView
	if err := json.Unmarshal(mvRaw, &mvDec); err != nil {
		t.Fatalf("unmarshal MetricView: %v", err)
	}
	if mvDec.Threads != 8 || mvDec.NATType != NATSymmetric || mvDec.UnlockRelation != UnlockRelationNative || mvDec.ExitRegion != "JP" || mvDec.IPQuality == nil {
		t.Fatalf("decoded MetricView mismatch: %+v", mvDec)
	}
}

func TestTaskStatusQueueBackendModeAndSubInfo(t *testing.T) {
	// QueuePosition / QueueLength omitempty and backwards compatibility.
	legacy := `{"actor_id":"u1","task_id":"t1","state":"pending","progress":{"total":10}}`
	var st TaskStatus
	if err := json.Unmarshal([]byte(legacy), &st); err != nil {
		t.Fatalf("unmarshal legacy TaskStatus: %v", err)
	}
	if st.QueuePosition != 0 || st.QueueLength != 0 {
		t.Fatalf("legacy queue fields = %d/%d", st.QueuePosition, st.QueueLength)
	}
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "queue_position") || strings.Contains(string(raw), "queue_length") {
		t.Fatalf("zero queue fields not omitted: %s", raw)
	}
	st.QueuePosition = 2
	st.QueueLength = 5
	raw, err = json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var st2 TaskStatus
	if err := json.Unmarshal(raw, &st2); err != nil {
		t.Fatal(err)
	}
	if st2.QueuePosition != 2 || st2.QueueLength != 5 {
		t.Fatalf("round-trip queue fields = %d/%d", st2.QueuePosition, st2.QueueLength)
	}

	// BackendMode helpers.
	for _, valid := range []string{"", "parallel", "pipeline", " PIPELINE ", "serial", " SERIAL ", "Parallel"} {
		if !ValidBackendMode(valid) {
			t.Fatalf("ValidBackendMode(%q) = false, want true", valid)
		}
	}
	if ValidBackendMode("round_robin") {
		t.Fatal("ValidBackendMode(round_robin) = true, want false")
	}
	if NormalizeBackendMode(" SERIAL ") != BackendModeSerial ||
		NormalizeBackendMode(" PIPELINE ") != BackendModePipeline ||
		NormalizeBackendMode("") != BackendModeParallel {
		t.Fatal("NormalizeBackendMode mismatch")
	}

	// SubscriptionUserInfo helpers & JSON round-trip.
	sub := SubscriptionUserInfo{Upload: 100, Download: 300, Total: 1000, Expire: 1735689600}
	if sub.Used() != 400 || sub.Remaining() != 600 {
		t.Fatalf("sub used=%d rem=%d", sub.Used(), sub.Remaining())
	}
	over := SubscriptionUserInfo{Upload: 600, Download: 600, Total: 1000}
	if over.Remaining() != 0 {
		t.Fatalf("over-quota remaining = %d, want 0", over.Remaining())
	}
	subRaw, err := json.Marshal(sub)
	if err != nil {
		t.Fatal(err)
	}
	var subDec SubscriptionUserInfo
	if err := json.Unmarshal(subRaw, &subDec); err != nil {
		t.Fatal(err)
	}
	if subDec != sub {
		t.Fatalf("sub round-trip = %+v, want %+v", subDec, sub)
	}
}

func TestResolverProfileFakeIPAndReason(t *testing.T) {
	if ResolveCauseFakeIP != "fake_ip" {
		t.Fatalf("ResolveCauseFakeIP = %q, want fake_ip", ResolveCauseFakeIP)
	}
	p := &ResolverProfile{
		Hosts:        map[string][]string{"a.test": {"1.2.3.4"}},
		FakeIPRanges: []string{"198.18.0.0/16", "fc00::/18"},
	}
	cp := p.Clone()
	cp.FakeIPRanges[0] = "100.64.0.0/10"
	if p.FakeIPRanges[0] != "198.18.0.0/16" {
		t.Fatal("ResolverProfile.Clone aliased FakeIPRanges")
	}
	if (*ResolverProfile)(nil).Persistable() || (&ResolverProfile{}).Persistable() {
		t.Fatal("nil or empty ResolverProfile must not be persistable")
	}
	fakeOnly := &ResolverProfile{FakeIPRanges: []string{"100.64.0.0/10"}}
	if fakeOnly.Active() || !fakeOnly.Persistable() {
		t.Fatalf("fakeOnly Active=%v Persistable=%v, want false/true", fakeOnly.Active(), fakeOnly.Persistable())
	}
	if !p.Active() || !p.Persistable() {
		t.Fatalf("full profile Active=%v Persistable=%v, want true/true", p.Active(), p.Persistable())
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var dec ResolverProfile
	if err := json.Unmarshal(raw, &dec); err != nil {
		t.Fatal(err)
	}
	if len(dec.FakeIPRanges) != 2 || dec.FakeIPRanges[0] != "198.18.0.0/16" {
		t.Fatalf("round-trip FakeIPRanges = %v", dec.FakeIPRanges)
	}
	for _, msg := range []string{
		SubscriptionDNSFailure(ResolveCauseFakeIP),
		SubscriptionDNSFailurePrefix + ResolveCauseFakeIP,
		"resolved to fake-ip address",
	} {
		zh, en, ok := FriendlyReason(msg)
		if !ok || !strings.Contains(zh, "Fake-IP") || !strings.Contains(en, "Fake-IP") {
			t.Fatalf("FriendlyReason(%q) = (%q, %q, %v)", msg, zh, en, ok)
		}
	}
}

func TestResolverProfileNameserverPolicyCloneAndPrecedence(t *testing.T) {
	p := &ResolverProfile{
		Nameserver: []string{"https://doh.pub/dns-query"},
		NameserverPolicy: map[string][]string{
			"+.example.test": {"https://198.51.100.1:8080/dns-query"},
		},
		ProxyServerNameserverPolicy: map[string][]string{
			"+.proxy.test": {"https://198.51.100.2:8080/dns-query"},
		},
	}
	if got := p.ServerNameserverPolicy(); len(got) != 1 || got["+.example.test"][0] != "https://198.51.100.1:8080/dns-query" {
		t.Fatalf("ServerNameserverPolicy without proxy-server-nameserver = %v", got)
	}
	p.ProxyServerNameserver = []string{"1.1.1.1"}
	if got := p.ServerNameserverPolicy(); len(got) != 1 || got["+.proxy.test"][0] != "https://198.51.100.2:8080/dns-query" {
		t.Fatalf("ServerNameserverPolicy with proxy-server-nameserver = %v", got)
	}
	policyOnly := &ResolverProfile{
		NameserverPolicy: map[string][]string{"+.example.test": {"1.1.1.1"}},
	}
	if !policyOnly.Active() || !policyOnly.Persistable() {
		t.Fatalf("policy-only profile Active=%v Persistable=%v, want true/true", policyOnly.Active(), policyOnly.Persistable())
	}

	cp := p.Clone()
	cp.NameserverPolicy["+.example.test"][0] = "mutated"
	cp.ProxyServerNameserverPolicy["+.proxy.test"][0] = "mutated"
	if p.NameserverPolicy["+.example.test"][0] != "https://198.51.100.1:8080/dns-query" {
		t.Fatal("Clone aliased NameserverPolicy")
	}
	if p.ProxyServerNameserverPolicy["+.proxy.test"][0] != "https://198.51.100.2:8080/dns-query" {
		t.Fatal("Clone aliased ProxyServerNameserverPolicy")
	}

	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var dec ResolverProfile
	if err := json.Unmarshal(raw, &dec); err != nil {
		t.Fatal(err)
	}
	if dec.NameserverPolicy["+.example.test"][0] != "https://198.51.100.1:8080/dns-query" ||
		dec.ProxyServerNameserverPolicy["+.proxy.test"][0] != "https://198.51.100.2:8080/dns-query" {
		t.Fatalf("round-trip policy = %+v", dec)
	}
}

func TestReportPreferencesWatermarkAndColorPreset(t *testing.T) {
	// Legacy JSON without new fields stays backwards compatible.
	var legacy ReportPreferences
	if err := json.Unmarshal([]byte(`{"scale":2,"theme":"ocean"}`), &legacy); err != nil {
		t.Fatalf("unmarshal legacy prefs: %v", err)
	}
	if legacy.WatermarkEnabled != nil || legacy.WatermarkText != "" || legacy.WatermarkOpacity != 0 ||
		legacy.ColorPreset != "" || len(legacy.LatencyThresholds) != 0 || len(legacy.SpeedThresholds) != 0 {
		t.Fatalf("legacy prefs polluted: %+v", legacy)
	}

	wm := true
	prefs := ReportPreferences{
		Theme:             ReportThemeDark,
		WatermarkEnabled:  &wm,
		WatermarkText:     "  Shione Lab  ",
		WatermarkOpacity:  15,
		ColorPreset:       " VIVID ",
		LatencyThresholds: []int{80, 180, 350},
		SpeedThresholds:   []float64{20, 100, 300},
	}
	if prefs.IsEmpty() {
		t.Fatal("prefs with watermark/color should not be empty")
	}
	if err := prefs.Validate(); err != nil {
		t.Fatalf("valid prefs rejected: %v", err)
	}
	norm := prefs.Normalized()
	if norm.WatermarkText != "Shione Lab" || norm.ColorPreset != ColorPresetVivid {
		t.Fatalf("normalized = %+v", norm)
	}

	// JSON round-trip preserves all new fields.
	raw, err := json.Marshal(norm)
	if err != nil {
		t.Fatal(err)
	}
	var dec ReportPreferences
	if err := json.Unmarshal(raw, &dec); err != nil {
		t.Fatal(err)
	}
	if dec.WatermarkEnabled == nil || !*dec.WatermarkEnabled || dec.WatermarkText != "Shione Lab" ||
		dec.WatermarkOpacity != 15 || dec.ColorPreset != ColorPresetVivid ||
		len(dec.LatencyThresholds) != 3 || len(dec.SpeedThresholds) != 3 {
		t.Fatalf("decoded prefs = %+v", dec)
	}

	// Clone independence.
	cloned := dec.Clone()
	*cloned.WatermarkEnabled = false
	cloned.LatencyThresholds[0] = 999
	cloned.SpeedThresholds[0] = 999
	if !*dec.WatermarkEnabled || dec.LatencyThresholds[0] != 80 || dec.SpeedThresholds[0] != 20 {
		t.Fatal("ReportPreferences.Clone aliased original")
	}

	// Merge overlays and inherits properly.
	base := DefaultReportPreferences().Merge(dec)
	if base.WatermarkEnabled == nil || !*base.WatermarkEnabled || base.ColorPreset != ColorPresetVivid {
		t.Fatalf("merged base = %+v", base)
	}
	wmOff := false
	overridden := base.Merge(ReportPreferences{WatermarkEnabled: &wmOff, ColorPreset: ColorPresetOceanGrad})
	if overridden.WatermarkEnabled == nil || *overridden.WatermarkEnabled || overridden.ColorPreset != ColorPresetOceanGrad || overridden.WatermarkText != "Shione Lab" {
		t.Fatalf("overridden = %+v", overridden)
	}

	// Validation boundary failures.
	for _, bad := range []ReportPreferences{
		{WatermarkOpacity: -1},
		{WatermarkOpacity: MaxWatermarkOpacity + 1},
		{WatermarkText: strings.Repeat("水", 65)},
		{ColorPreset: "rainbow"},
		{LatencyThresholds: []int{100}},
		{LatencyThresholds: []int{200, 100}},
		{LatencyThresholds: []int{0, 100}},
		{LatencyThresholds: []int{10, 20, 30, 40, 50, 60}},
		{SpeedThresholds: []float64{50}},
		{SpeedThresholds: []float64{100, 100}},
		{SpeedThresholds: []float64{-1, 50}},
		{SpeedThresholds: []float64{math.NaN(), 50}},
	} {
		if err := bad.Validate(); err == nil {
			t.Fatalf("invalid ReportPreferences accepted: %+v", bad)
		}
	}
}

func TestMeasurementScriptColorsAndScriptFormat(t *testing.T) {
	// Measurement ScriptColor/ScriptBackground omitempty & round-trip.
	plain := Measurement{TaskID: "t1", NodeID: "n1", BackendID: "b1", ItemID: "script.s1", Status: StatusSuccess}
	rawPlain, err := json.Marshal(plain)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawPlain), "script_color") || strings.Contains(string(rawPlain), "script_background") {
		t.Fatalf("empty script colors should be omitted: %s", rawPlain)
	}

	colored := plain
	colored.ScriptColor = "#ffffff"
	colored.ScriptBackground = "#22c55e"
	rawColored, err := json.Marshal(colored)
	if err != nil {
		t.Fatal(err)
	}
	var dec Measurement
	if err := json.Unmarshal(rawColored, &dec); err != nil {
		t.Fatal(err)
	}
	if dec.ScriptColor != "#ffffff" || dec.ScriptBackground != "#22c55e" {
		t.Fatalf("round-trip script colors = %q/%q", dec.ScriptColor, dec.ScriptBackground)
	}

	// Script Format helpers and JSON compatibility.
	for _, valid := range []string{"", "auto", " AUTO ", "shione", "Shione", "miaospeed", " MIAOSPEED "} {
		if !ValidScriptFormat(valid) {
			t.Fatalf("ValidScriptFormat(%q) = false, want true", valid)
		}
	}
	if ValidScriptFormat("lua") {
		t.Fatal("ValidScriptFormat(lua) = true, want false")
	}
	if NormalizeScriptFormat("auto") != ScriptFormatAuto ||
		NormalizeScriptFormat(" SHIONE ") != ScriptFormatShione ||
		NormalizeScriptFormat(" MiaoSpeed ") != ScriptFormatMiaoSpeed ||
		NormalizeScriptFormat("unknown") != ScriptFormatAuto {
		t.Fatal("NormalizeScriptFormat mismatch")
	}

	s := Script{ID: "nf", Name: "Netflix", Kind: ScriptCustom, Format: ScriptFormatMiaoSpeed, Enabled: true, ItemID: "script.nf"}
	rawScript, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var decScript Script
	if err := json.Unmarshal(rawScript, &decScript); err != nil {
		t.Fatal(err)
	}
	if decScript.Format != ScriptFormatMiaoSpeed {
		t.Fatalf("decoded Script.Format = %q, want %q", decScript.Format, ScriptFormatMiaoSpeed)
	}
}
