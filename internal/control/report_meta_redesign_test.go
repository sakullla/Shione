package control

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/buildinfo"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/report"
)

func TestReportMetaPropagationAcrossResultAndFallbacks(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.Now = func() time.Time { return now }
	})
	env.setupUsers("alice")

	// Register two backends: b1 with explicit Version, b2 with Kernel only.
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b1", Name: "HK Edge", Kind: model.BackendLocal, State: model.BackendOnline,
		Kernel: model.KernelVersion{Name: "mihomo", CoreVersion: "v1.19.1"},
		Targets: []engine.Target{
			{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:9"},
			{Purpose: engine.PurposeDownload, URL: "http://127.0.0.1:9/dl", SizeBytes: 1 << 20},
			{Purpose: engine.PurposeUpload, URL: "http://127.0.0.1:9/ul", SizeBytes: 1 << 20},
		},
	}); err != nil {
		t.Fatal(err)
	}
	// Stamp Version on b1 directly in store (as agent/probe does).
	b1, err := env.ctrl.store.loadBackend("b1")
	if err != nil {
		t.Fatal(err)
	}
	b1.Version = "v2.4.0"
	if err := env.ctrl.store.putBackend(b1, now, "root"); err != nil {
		t.Fatal(err)
	}

	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b2", Name: "JP Local", Kind: model.BackendLocal, State: model.BackendOnline,
		Kernel: model.KernelVersion{Name: "mihomo", CoreVersion: "v1.19.2"},
		Targets: []engine.Target{
			{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:9"},
			{Purpose: engine.PurposeDownload, URL: "http://127.0.0.1:9/dl", SizeBytes: 1 << 20},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Task 1: Full metadata with attempt_usage, Filter, Params, StartedAt->UpdatedAt elapsed.
	st1, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Filter:   model.Filter{Include: []string{"US", "JP"}, Exclude: []string{"Excluded"}, Protocols: []string{"socks5"}},
		Items:    []string{engine.ItemTCPPing, engine.ItemDownload, engine.ItemUpload},
		Backends: []string{"b1"},
		Params: &Params{
			LatencySamples:  5,
			DownloadThreads: 4,
			UploadThreads:   2,
			SortBy:          model.SortDownloadDesc,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec1, err := env.ctrl.store.loadTask(st1.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	started := now
	now = now.Add(14*time.Second + 500*time.Millisecond)
	rec1.Task.Progress.StartedAt = &started
	rec1.Task.UpdatedAt = now
	if err := env.ctrl.store.updateTask(rec1, now); err != nil {
		t.Fatal(err)
	}

	// Record attempt_usage bytes (up + down = 50 MB).
	if _, err := env.ctrl.store.db.ExecContext(ctx,
		`INSERT INTO attempt_usage(task_id, backend, attempt, seq, up, down) VALUES(?, ?, 1, 1, ?, ?)`,
		st1.TaskID, "b1", int64(15<<20), int64(35<<20)); err != nil {
		t.Fatal(err)
	}
	_, err = env.ctrl.ApplyReceipt(ctx, Receipt{
		TaskID:    st1.TaskID,
		BackendID: "b1",
		Attempt:   1,
		Final:     true,
		Measurements: []model.Measurement{
			{
				NodeID: rec1.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing,
				Kind: model.MetricLatency, Unit: model.UnitMillisecond,
				Status: model.StatusSuccess, HasValue: true, Value: 42,
				Stats: &model.Stats{Count: 5, Min: 38, Max: 49, Mean: 42},
			},
			{
				NodeID: rec1.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemDownload,
				Kind: model.MetricDownload, Unit: model.UnitMegabit,
				Status: model.StatusSuccess, HasValue: true, Value: 320, Threads: 4, PayloadBytes: 10 << 20,
			},
			{
				NodeID: rec1.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemUpload,
				Kind: model.MetricUpload, Unit: model.UnitMegabit,
				Status: model.StatusSuccess, HasValue: true, Value: 120, Threads: 2, PayloadBytes: 5 << 20,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	res1, err := env.ctrl.Result(ctx, "alice", st1.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if res1.Meta == nil {
		t.Fatal("expected res1.Meta to be populated")
	}
	if res1.Meta.AppVersion != buildinfo.Version {
		t.Fatalf("AppVersion = %q, want %q", res1.Meta.AppVersion, buildinfo.Version)
	}
	if got := res1.Meta.BackendVersions["b1"]; got != "v2.4.0" {
		t.Fatalf("BackendVersions[b1] = %q, want v2.4.0", got)
	}
	if !res1.Meta.HasElapsed || res1.Meta.ElapsedSeconds < 14.0 || res1.Meta.ElapsedSeconds > 15.0 {
		t.Fatalf("Elapsed = (%v, %v), want (~14.5, true)", res1.Meta.ElapsedSeconds, res1.Meta.HasElapsed)
	}
	if wantBytes := int64(50 << 20); res1.Meta.TotalTrafficBytes != wantBytes {
		t.Fatalf("TotalTrafficBytes = %d, want %d (from attempt_usage)", res1.Meta.TotalTrafficBytes, wantBytes)
	}
	if res1.Meta.DownloadThreads != 4 || res1.Meta.UploadThreads != 2 {
		t.Fatalf("Threads = (dl=%d, ul=%d), want (4, 2)", res1.Meta.DownloadThreads, res1.Meta.UploadThreads)
	}
	if res1.Meta.PingCount != 5 {
		t.Fatalf("PingCount = %d, want 5", res1.Meta.PingCount)
	}
	if !strings.Contains(res1.Meta.FilterSummary, "+US,JP") || !strings.Contains(res1.Meta.FilterSummary, "-Excluded") || !strings.Contains(res1.Meta.FilterSummary, "proto:socks5") {
		t.Fatalf("FilterSummary = %q, want include/exclude/proto tokens", res1.Meta.FilterSummary)
	}
	if res1.Meta.SortBy != model.SortDownloadDesc {
		t.Fatalf("SortBy = %q, want %q", res1.Meta.SortBy, model.SortDownloadDesc)
	}

	// Task 2: No attempt_usage -> fallback to measurement PayloadBytes / Stats.Total / Samples;
	// Kernel-only backend version; observed PingCount fallback when LatencySamples == 0;
	// BackendSpeed fallback when m.Threads == 0.
	st2, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Items:    []string{engine.ItemTCPPing, engine.ItemDownload},
		Backends: []string{"b2"},
		Params:   &Params{DownloadThreads: 3},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec2, err := env.ctrl.store.loadTask(st2.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = env.ctrl.ApplyReceipt(ctx, Receipt{
		TaskID:    st2.TaskID,
		BackendID: "b2",
		Attempt:   1,
		Final:     true,
		Measurements: []model.Measurement{
			{
				NodeID: rec2.Nodes[0].InstanceID, BackendID: "b2", ItemID: engine.ItemTCPPing,
				Kind: model.MetricLatency, Unit: model.UnitMillisecond,
				Status: model.StatusSuccess, HasValue: true, Value: 25,
				Stats: &model.Stats{Count: 4},
			},
			{
				NodeID: rec2.Nodes[0].InstanceID, BackendID: "b2", ItemID: engine.ItemDownload,
				Kind: model.MetricDownload, Unit: model.UnitMegabit,
				Status: model.StatusSuccess, HasValue: true, Value: 80,
				// PayloadBytes == 0, fallback to Stats.Total
				Stats: &model.Stats{Total: float64(12 << 20)},
			},
			{
				NodeID: rec2.Nodes[1].InstanceID, BackendID: "b2", ItemID: engine.ItemDownload,
				Kind: model.MetricDownload, Unit: model.UnitMegabit,
				Status: model.StatusSuccess, HasValue: true, Value: 80,
				// PayloadBytes == 0 and Stats == nil -> estimate from 2s @ 80 Mbps (= 20,000,000 bytes)
				Samples: []model.Sample{
					{Offset: 1 * time.Second, Value: 80},
					{Offset: 2 * time.Second, Value: 80},
				},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	res2, err := env.ctrl.Result(ctx, "alice", st2.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if res2.Meta == nil {
		t.Fatal("expected res2.Meta to be populated")
	}
	if got := res2.Meta.BackendVersions["b2"]; got != "mihomo v1.19.2" {
		t.Fatalf("BackendVersions[b2] = %q, want %q", got, "mihomo v1.19.2")
	}
	wantFallback := int64(12<<20) + int64(20_000_000)
	if res2.Meta.TotalTrafficBytes != wantFallback {
		t.Fatalf("TotalTrafficBytes fallback = %d, want %d", res2.Meta.TotalTrafficBytes, wantFallback)
	}
	if res2.Meta.DownloadThreads != 3 || res2.Meta.UploadThreads != 0 {
		t.Fatalf("Threads = (dl=%d, ul=%d), want (3, 0)", res2.Meta.DownloadThreads, res2.Meta.UploadThreads)
	}
	if res2.Meta.PingCount != 4 {
		t.Fatalf("PingCount fallback = %d, want 4", res2.Meta.PingCount)
	}
}

func TestEphemeralSnapshotPreservesBackendSpeedAndReportMeta(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 13, 0, 0, 0, time.UTC)
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.Now = func() time.Time { return now }
	})
	env.setupUsers("alice")
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b1", Name: "Local", Kind: model.BackendLocal, State: model.BackendOnline,
		Kernel: model.KernelVersion{Name: "mihomo", CoreVersion: "v1.19.0"},
		Targets: []engine.Target{
			{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:9"},
			{Purpose: engine.PurposeDownload, URL: "http://127.0.0.1:9/dl", SizeBytes: 1 << 20},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := env.ctrl.SetRetentionDays(ctx, "root", 0); err != nil {
		t.Fatal(err)
	}

	st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Filter:   model.Filter{Include: []string{"JP"}},
		Items:    []string{engine.ItemTCPPing, engine.ItemDownload},
		Backends: []string{"b1"},
		Params:   &Params{LatencySamples: 6, DownloadThreads: 4, SortBy: model.SortLatencyAsc},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := env.ctrl.store.loadTask(st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	started := now
	now = now.Add(9 * time.Second)
	rec.Task.Progress.StartedAt = &started
	rec.Task.UpdatedAt = now
	if err := env.ctrl.store.updateTask(rec, now); err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.store.db.ExecContext(ctx,
		`INSERT INTO attempt_usage(task_id, backend, attempt, seq, up, down) VALUES(?, ?, 1, 1, 0, ?)`,
		st.TaskID, "b1", int64(28<<20)); err != nil {
		t.Fatal(err)
	}
	_, err = env.ctrl.ApplyReceipt(ctx, Receipt{
		TaskID:    st.TaskID,
		BackendID: "b1",
		Attempt:   1,
		Final:     true,
		Measurements: []model.Measurement{
			{NodeID: rec.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Status: model.StatusSuccess, HasValue: true, Value: 18},
			{NodeID: rec.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemDownload, Kind: model.MetricDownload, Status: model.StatusSuccess, HasValue: true, Value: 410},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Archive task into ephemeral cache (deletes SQLite task & attempt_usage rows).
	unlock := env.ctrl.lockTask(st.TaskID)
	err = env.ctrl.finalizeEphemeralLocked(ctx, st.TaskID)
	unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.store.loadTask(st.TaskID); !IsCode(err, CodeNotFound) {
		t.Fatalf("expected task purged from DB, got err=%v", err)
	}

	res, err := env.ctrl.Result(ctx, "alice", st.TaskID)
	if err != nil {
		t.Fatalf("ephemeral Result err=%v", err)
	}
	if fs, ok := res.BackendSpeed["b1"]; !ok || fs.DownloadThreads != 4 {
		t.Fatalf("ephemeral BackendSpeed = %+v, want b1.DownloadThreads=4", res.BackendSpeed)
	}
	if res.Meta == nil {
		t.Fatal("ephemeral Result.Meta is nil")
	}
	if res.Meta.TotalTrafficBytes != int64(28<<20) {
		t.Fatalf("ephemeral TotalTrafficBytes = %d, want %d", res.Meta.TotalTrafficBytes, int64(28<<20))
	}
	if res.Meta.DownloadThreads != 4 || res.Meta.PingCount != 6 || res.Meta.SortBy != model.SortLatencyAsc {
		t.Fatalf("ephemeral Meta = %+v", res.Meta)
	}
	if !res.Meta.HasElapsed || res.Meta.ElapsedSeconds != 9 {
		t.Fatalf("ephemeral Elapsed = (%v, %v), want (9, true)", res.Meta.ElapsedSeconds, res.Meta.HasElapsed)
	}
	if res.Meta.FilterSummary != "+JP" {
		t.Fatalf("ephemeral FilterSummary = %q, want +JP", res.Meta.FilterSummary)
	}
}

func TestShareRedactionAndWatermarkProtection(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 14, 0, 0, 0, time.UTC)
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.Now = func() time.Time { return now }
	})
	env.setupUsers("alice")

	// Configure instance-level anti-theft watermark.
	if _, err := env.ctrl.SaveReportDefaults(ctx, "root", model.ReportPreferences{
		WatermarkEnabled: boolPtr(true),
		WatermarkText:    "SHIONE-ANTI-THEFT",
		WatermarkOpacity: 25,
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID: "b1", Name: "Node 198.51.100.7", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:9"},
			{Purpose: engine.PurposeDownload, URL: "http://127.0.0.1:9/dl", SizeBytes: 1 << 20},
		},
	}); err != nil {
		t.Fatal(err)
	}
	// Inject sensitive IP/CIDR into backend version to test strict share redaction.
	b1, err := env.ctrl.store.loadBackend("b1")
	if err != nil {
		t.Fatal(err)
	}
	b1.Version = "v3.1 @ 198.51.100.8/24"
	if err := env.ctrl.store.putBackend(b1, now, "root"); err != nil {
		t.Fatal(err)
	}

	st, err := env.ctrl.Submit(ctx, "alice", SubmitRequest{
		Input:    yamlInput(),
		Filter:   model.Filter{Include: []string{"US"}, ExcludeRegex: "secret-internal-tag"},
		Items:    []string{engine.ItemTCPPing, engine.ItemDownload},
		Backends: []string{"b1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := env.ctrl.store.loadTask(st.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	_, err = env.ctrl.ApplyReceipt(ctx, Receipt{
		TaskID:    st.TaskID,
		BackendID: "b1",
		Attempt:   1,
		Final:     true,
		Measurements: []model.Measurement{
			{NodeID: rec.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Status: model.StatusSuccess, HasValue: true, Value: 31},
			{NodeID: rec.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemDownload, Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 240, PayloadBytes: 8 << 20},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	share, err := env.ctrl.CreateTaskShare(ctx, "alice", st.TaskID, CreateShareRequest{TTL: "24h"})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Verify ShareView clears Meta.FilterSummary and masks Meta.BackendVersions.
	sv, err := env.ctrl.ShareView(ctx, share.Token)
	if err != nil {
		t.Fatal(err)
	}
	if sv.Result.Meta == nil {
		t.Fatal("expected shared result Meta to be present")
	}
	if sv.Result.Meta.FilterSummary != "" {
		t.Fatalf("shared Meta.FilterSummary = %q, want empty", sv.Result.Meta.FilterSummary)
	}
	ver := sv.Result.Meta.BackendVersions["b1"]
	if strings.Contains(ver, "198.51.100.8") || strings.Contains(ver, "/24") {
		t.Fatalf("shared Meta.BackendVersions[b1] leaked sensitive info: %q", ver)
	}

	// 2. Verify sharedReportPNG ignores watermark override query params & MaskIP=false.
	api := httptest.NewServer(NewServer(env.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()

	fetchPNG := func(query string) []byte {
		t.Helper()
		resp, err := http.Get(api.URL + "/v1/shares/" + share.Token + "/report.png" + query)
		if err != nil {
			t.Fatal(err)
		}
		body, err := readAllAndClose(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET report.png%s status=%d body=%s", query, resp.StatusCode, body)
		}
		if _, err := png.Decode(bytes.NewReader(body)); err != nil {
			t.Fatalf("invalid PNG for %s: %v", query, err)
		}
		return body
	}

	baseline := fetchPNG("")
	tampered := fetchPNG("?mask_ip=false&watermark_enabled=false&watermark_text=HACKED&watermark_opacity=1")
	if !bytes.Equal(baseline, tampered) {
		t.Fatal("sharedReportPNG allowed query params to alter watermark or mask_ip output")
	}

	// Benign style & speed_unit overrides still work on shared PNG.
	classicMbps := fetchPNG("?style=classic&speed_unit=Mbps")
	if bytes.Equal(baseline, classicMbps) {
		t.Fatal("expected ?style=classic&speed_unit=Mbps to render differently from default modern MB/s")
	}

	// 3. When instance enables watermark with empty WatermarkText (default brand fallback),
	// passing ?brand=HACKED must NOT rewrite the diagonal anti-theft watermark text.
	if _, err := env.ctrl.SaveReportDefaults(ctx, "root", model.ReportPreferences{
		Brand:            "SHIONE-BRAND",
		WatermarkEnabled: boolPtr(true),
		WatermarkText:    "",
		WatermarkOpacity: 25,
	}); err != nil {
		t.Fatal(err)
	}
	brandQueryPNG := fetchPNG("?brand=HACKED")

	// Render expected (watermark pinned to instance brand) vs vulnerable (watermark = HACKED).
	renderDirect := func(watermarkText string) []byte {
		t.Helper()
		opts := report.OptionsFromPreferences(model.DefaultReportPreferences().Merge(model.ReportPreferences{
			Brand:            "HACKED",
			MaskIP:           boolPtr(true),
			WatermarkEnabled: boolPtr(true),
			WatermarkText:    watermarkText,
			WatermarkOpacity: 25,
		}))
		opts.Lang = model.ReportLangZH
		opts.Now = now
		sampleView := report.BuildView(sv.Result.ResultSet, model.NewPage(0, max(1, min(40, len(sv.Result.NodeOrder))), len(sv.Result.NodeOrder)), opts)
		autoSize, autoScale := report.AutoPageLayout(sampleView, opts)
		opts.PageSize = autoSize
		opts.Scale = autoScale
		size := report.EffectivePageSize(opts.PageSize, len(sv.Result.NodeOrder))
		page, err := report.RenderPage(sv.Result.ResultSet, model.NewPage(0, size, len(sv.Result.NodeOrder)), opts)
		if err != nil {
			t.Fatal(err)
		}
		return page.PNG
	}
	wantPinned := renderDirect("SHIONE-BRAND")
	vulnerable := renderDirect("")
	if !bytes.Equal(brandQueryPNG, wantPinned) {
		t.Fatal("sharedReportPNG did not pin default brand watermark text when ?brand=HACKED was supplied")
	}
	if bytes.Equal(brandQueryPNG, vulnerable) {
		t.Fatal("sharedReportPNG allowed ?brand=HACKED to tamper with diagonal anti-theft watermark text")
	}
}

func TestParseReportQueryPrefsNewOptionsAndValidation(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet,
		"/v1/tasks/t1/report.png?speed_unit=mbps&style=CLASSIC&single_node_view=TABLE&color_preset=OCEAN_GRAD&latency_color=EMERALD&speed_color=ROSE&scale_tiers=9&latency_thresholds=20,40,70,110,160,240,350,500&speed_thresholds=8,16,40,80,200,400,800,1600&watermark_enabled=true&watermark_text=Shione&watermark_opacity=18&hide_columns=speed_max,speed_series",
		nil)
	got, err := ParseReportQueryPrefs(req)
	if err != nil {
		t.Fatalf("ParseReportQueryPrefs valid query err=%v", err)
	}
	if got.SpeedUnit != model.SpeedUnitMbps {
		t.Fatalf("SpeedUnit = %q, want %q", got.SpeedUnit, model.SpeedUnitMbps)
	}
	if got.Style != model.ReportStyleClassic {
		t.Fatalf("Style = %q, want %q", got.Style, model.ReportStyleClassic)
	}
	if got.SingleNodeView != model.SingleNodeViewTable {
		t.Fatalf("SingleNodeView = %q, want %q", got.SingleNodeView, model.SingleNodeViewTable)
	}
	if got.ColorPreset != model.ColorPresetOceanGrad {
		t.Fatalf("ColorPreset = %q, want %q", got.ColorPreset, model.ColorPresetOceanGrad)
	}
	if got.LatencyColor != model.MonoColorEmerald || got.SpeedColor != model.MonoColorRose || got.ScaleTiers != model.ScaleTiersFine {
		t.Fatalf("Color/ScaleTiers = (%q, %q, %d), want (emerald, rose, 9)", got.LatencyColor, got.SpeedColor, got.ScaleTiers)
	}
	if len(got.LatencyThresholds) != 8 || got.LatencyThresholds[0] != 20 || got.LatencyThresholds[7] != 500 {
		t.Fatalf("LatencyThresholds = %#v", got.LatencyThresholds)
	}
	if len(got.SpeedThresholds) != 8 || got.SpeedThresholds[0] != 8 || got.SpeedThresholds[7] != 1600 {
		t.Fatalf("SpeedThresholds = %#v", got.SpeedThresholds)
	}
	if got.WatermarkEnabled == nil || !*got.WatermarkEnabled {
		t.Fatalf("WatermarkEnabled = %v, want true", got.WatermarkEnabled)
	}
	if got.WatermarkText != "Shione" || got.WatermarkOpacity != 18 {
		t.Fatalf("Watermark = (%q, %d), want (Shione, 18)", got.WatermarkText, got.WatermarkOpacity)
	}
	if len(got.HideColumns) != 2 || got.HideColumns[0] != "speed_max" || got.HideColumns[1] != "speed_series" {
		t.Fatalf("HideColumns = %#v", got.HideColumns)
	}

	// Case-insensitive MB/s normalization.
	reqMBs := httptest.NewRequest(http.MethodGet, "/v1/tasks/t1/report.png?speed_unit=mb/s", nil)
	gotMBs, err := ParseReportQueryPrefs(reqMBs)
	if err != nil || gotMBs.SpeedUnit != model.SpeedUnitMBs {
		t.Fatalf("mb/s parse = (%q, %v), want (%q, nil)", gotMBs.SpeedUnit, err, model.SpeedUnitMBs)
	}

	// Invalid enum / bounds rejection.
	invalidQueries := []string{
		"?speed_unit=KB/s",
		"?style=retro",
		"?single_node_view=grid",
		"?color_preset=rainbow",
		"?latency_color=neon",
		"?latency_color=violet",
		"?speed_color=amber",
		"?scale_tiers=0",
		"?scale_tiers=5",
		"?scale_tiers=abc",
		"?latency_thresholds=100",
		"?latency_thresholds=300,100",
		"?latency_thresholds=10,20,30,40,50,60,70,80,90",
		"?latency_thresholds=abc,200",
		"?speed_thresholds=10",
		"?speed_thresholds=100,50",
		"?speed_thresholds=0,50",
		"?speed_thresholds=NaN,50",
		"?watermark_enabled=maybe",
		"?watermark_opacity=99",
		"?watermark_opacity=-1",
		"?watermark_text=" + strings.Repeat("x", 65),
	}
	for _, q := range invalidQueries {
		r := httptest.NewRequest(http.MethodGet, "/v1/tasks/t1/report.png"+q, nil)
		if _, err := ParseReportQueryPrefs(r); !IsCode(err, CodeInvalid) {
			t.Fatalf("ParseReportQueryPrefs(%q) err=%v, want %s", q, err, CodeInvalid)
		}
	}
}

func TestStoredReportPrefsSanitizeInvalidLegacyEnums(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.setupUsers("alice")

	// Inject invalid legacy enum values and malformed thresholds directly into report_defaults and user_preferences.
	corruptPrefs := map[string]any{
		"scale":              9,
		"theme":              "neon",
		"style":              "retro",
		"speed_unit":         "KB/s",
		"single_node_view":   "grid",
		"view_mode":          "3d",
		"sort_by":            "random",
		"color_preset":       "rainbow",
		"latency_color":      "neon",
		"speed_color":        "amber",
		"scale_tiers":        5,
		"latency_thresholds": []int{300, 100},
		"speed_thresholds":   []float64{10},
		"page_size":          999,
		"watermark_opacity":  99,
		"brand":              "LegacyBrand",
	}
	rawDefaults, err := json.Marshal(corruptPrefs)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.store.db.ExecContext(ctx,
		`INSERT INTO system_settings(key, value, updated_at) VALUES(?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
		reportDefaultsSettingKey, string(rawDefaults), time.Now().UnixNano()); err != nil {
		t.Fatal(err)
	}

	rawUser, err := json.Marshal(map[string]any{"report_prefs": corruptPrefs})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.ctrl.store.db.ExecContext(ctx,
		`INSERT INTO user_preferences(user_id, prefs_json, updated_at) VALUES(?, ?, ?)
		 ON CONFLICT(user_id) DO UPDATE SET prefs_json=excluded.prefs_json, updated_at=excluded.updated_at`,
		"alice", string(rawUser), time.Now().UnixNano()); err != nil {
		t.Fatal(err)
	}

	inst, err := env.ctrl.LoadStoredReportDefaults(ctx)
	if err != nil {
		t.Fatalf("LoadStoredReportDefaults err=%v", err)
	}
	if inst.Theme != "" || inst.Style != "" || inst.SpeedUnit != "" || inst.SingleNodeView != "" ||
		inst.ViewMode != "" || inst.SortBy != "" || inst.ColorPreset != "" ||
		inst.LatencyColor != "" || inst.SpeedColor != "" || inst.ScaleTiers != 0 ||
		inst.LatencyThresholds != nil || inst.SpeedThresholds != nil ||
		inst.Scale != 0 || inst.PageSize != 0 || inst.WatermarkOpacity != 0 || inst.Brand != "LegacyBrand" {
		t.Fatalf("unsanitized LoadStoredReportDefaults = %+v", inst)
	}

	up, err := env.ctrl.GetUserPreferences(ctx, "alice")
	if err != nil {
		t.Fatalf("GetUserPreferences err=%v", err)
	}
	if up.ReportPrefs.Theme != "" || up.ReportPrefs.Style != "" || up.ReportPrefs.SpeedUnit != "" ||
		up.ReportPrefs.SingleNodeView != "" || up.ReportPrefs.ColorPreset != "" ||
		up.ReportPrefs.LatencyColor != "" || up.ReportPrefs.SpeedColor != "" || up.ReportPrefs.ScaleTiers != 0 ||
		up.ReportPrefs.LatencyThresholds != nil || up.ReportPrefs.SpeedThresholds != nil ||
		up.ReportPrefs.Brand != "LegacyBrand" {
		t.Fatalf("unsanitized user ReportPrefs = %+v", up.ReportPrefs)
	}

	// Valid legacy 4-threshold latency & 5-threshold speed survive sanitization intact.
	legacyValid := sanitizeStoredReportPrefs(model.ReportPreferences{
		LatencyThresholds: []int{100, 200, 350, 600},
		SpeedThresholds:   []float64{10, 50, 150, 300, 600},
	})
	if len(legacyValid.LatencyThresholds) != 4 || len(legacyValid.SpeedThresholds) != 5 {
		t.Fatalf("valid legacy thresholds were unexpectedly dropped: %+v", legacyValid)
	}

	opts, err := env.ctrl.ResolveTaskReportOptions(ctx, "alice", "", model.ReportPreferences{})
	if err != nil {
		t.Fatalf("ResolveTaskReportOptions err=%v", err)
	}
	if opts.Theme != model.ReportThemeLight || opts.Style != model.ReportStyleModern ||
		opts.SpeedUnit != model.SpeedUnitMBs || opts.SingleNodeView != model.SingleNodeViewCard ||
		opts.Scale != 2 || opts.Brand != "LegacyBrand" {
		t.Fatalf("unexpected resolved fallback options: %+v", opts)
	}
}
