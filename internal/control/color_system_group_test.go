package control

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/report"
)

func TestGroupPolicyReportPrefsCRUDValidationAndSanitization(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)
	env.registerBackend("b1", model.BackendOnline)
	c := env.ctrl

	// 103 is group admin, 101 is normal member, root is instance admin.
	c.SetGroupMemberVerifier(func(_ context.Context, _ string, tg string) (GroupMembership, error) {
		return GroupMembership{Member: tg == "101" || tg == "103", Admin: tg == "103"}, nil
	})
	const gid = "-9100"
	if _, err := c.AllocateGroup(ctx, "root", GroupAllocation{
		ID: gid, Name: "ColorGroup", Enabled: true, Backends: []string{"b1"}, Limits: GroupLimits{-1, -1, -1},
	}); err != nil {
		t.Fatal(err)
	}

	api := NewServer(c, HeaderAuthenticator()).Handler()

	// 1. Existing/new group starts with ReportPrefs == nil (inherits instance defaults).
	g0, err := c.Group(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	if g0.Policy.ReportPrefs != nil {
		t.Fatalf("initial ReportPrefs = %+v, want nil", g0.Policy.ReportPrefs)
	}

	// 2. Non-group-admin (101) attempting to configure report_prefs gets 403.
	wForbidden := doAuthedJSON(t, api, "101", http.MethodPut, "/v1/groups/"+gid+"/policy", `{
		"enabled": true,
		"backends": ["b1"],
		"limits": {"tasks": -1, "upload_bytes": -1, "download_bytes": -1},
		"report_prefs": {"theme": "dark", "latency_color": "emerald"}
	}`)
	if wForbidden.Code != http.StatusForbidden {
		t.Fatalf("non-admin PUT policy status=%d body=%s, want 403", wForbidden.Code, wForbidden.Body.String())
	}

	// 3. Group admin (103) saves valid ReportPrefs with new color/tier/threshold fields (including uppercase normalization).
	wOK := doAuthedJSON(t, api, "103", http.MethodPut, "/v1/groups/"+gid+"/policy", `{
		"enabled": true,
		"backends": ["b1"],
		"limits": {"tasks": -1, "upload_bytes": -1, "download_bytes": -1},
		"report_prefs": {
			"theme": "DARK",
			"style": "CLASSIC",
			"speed_unit": "mbps",
			"color_preset": "VIVID",
			"latency_color": "EMERALD",
			"speed_color": "ROSE",
			"scale_tiers": 9,
			"latency_thresholds": [20, 40, 70, 110, 160, 240, 350, 500],
			"speed_thresholds": [8, 16, 40, 80, 200, 400, 800, 1600],
			"watermark_enabled": true,
			"watermark_text": "  GRP-COLOR  ",
			"watermark_opacity": 18
		}
	}`)
	if wOK.Code != http.StatusOK {
		t.Fatalf("group admin PUT policy status=%d body=%s, want 200", wOK.Code, wOK.Body.String())
	}
	var saved Group
	if err := json.Unmarshal(wOK.Body.Bytes(), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Policy.ReportPrefs == nil {
		t.Fatal("saved ReportPrefs is nil")
	}
	rp := saved.Policy.ReportPrefs
	if rp.Theme != model.ReportThemeDark || rp.Style != model.ReportStyleClassic || rp.SpeedUnit != model.SpeedUnitMbps ||
		rp.ColorPreset != model.ColorPresetVivid || rp.LatencyColor != model.MonoColorEmerald || rp.SpeedColor != model.MonoColorRose ||
		rp.ScaleTiers != model.ScaleTiersFine || rp.WatermarkText != "GRP-COLOR" || rp.WatermarkOpacity != 18 ||
		!slices.Equal(rp.LatencyThresholds, []int{20, 40, 70, 110, 160, 240, 350, 500}) ||
		!slices.Equal(rp.SpeedThresholds, []float64{8, 16, 40, 80, 200, 400, 800, 1600}) {
		t.Fatalf("normalized saved ReportPrefs = %+v", rp)
	}

	// Audit entry recorded for group.configure.
	entries, err := c.Audit(ctx, "103", gid)
	if err != nil {
		t.Fatal(err)
	}
	foundAudit := false
	for _, e := range entries {
		if e.Action == "group.configure" && e.Actor == "103" && e.GroupID == gid {
			foundAudit = true
			break
		}
	}
	if !foundAudit {
		t.Fatalf("expected group.configure audit entry by 103, got %+v", entries)
	}

	// 4. Invalid appearance payloads are rejected with 400 and MUST NOT overwrite persisted prefs.
	invalidPayloads := []string{
		`{"enabled":true,"backends":["b1"],"limits":{"tasks":-1,"upload_bytes":-1,"download_bytes":-1},"report_prefs":{"latency_color":"neon"}}`,
		`{"enabled":true,"backends":["b1"],"limits":{"tasks":-1,"upload_bytes":-1,"download_bytes":-1},"report_prefs":{"speed_color":"amber"}}`,
		`{"enabled":true,"backends":["b1"],"limits":{"tasks":-1,"upload_bytes":-1,"download_bytes":-1},"report_prefs":{"scale_tiers":5}}`,
		`{"enabled":true,"backends":["b1"],"limits":{"tasks":-1,"upload_bytes":-1,"download_bytes":-1},"report_prefs":{"latency_thresholds":[100]}}`,
		`{"enabled":true,"backends":["b1"],"limits":{"tasks":-1,"upload_bytes":-1,"download_bytes":-1},"report_prefs":{"latency_thresholds":[300,100]}}`,
		`{"enabled":true,"backends":["b1"],"limits":{"tasks":-1,"upload_bytes":-1,"download_bytes":-1},"report_prefs":{"latency_thresholds":[10,20,30,40,50,60,70,80,90]}}`,
		`{"enabled":true,"backends":["b1"],"limits":{"tasks":-1,"upload_bytes":-1,"download_bytes":-1},"report_prefs":{"speed_thresholds":[0,100]}}`,
		`{"enabled":true,"backends":["b1"],"limits":{"tasks":-1,"upload_bytes":-1,"download_bytes":-1},"report_prefs":{"theme":"neon"}}`,
		`{"enabled":true,"backends":["b1"],"limits":{"tasks":-1,"upload_bytes":-1,"download_bytes":-1},"report_prefs":{"color_preset":"rainbow"}}`,
	}
	for _, payload := range invalidPayloads {
		wBad := doAuthedJSON(t, api, "103", http.MethodPut, "/v1/groups/"+gid+"/policy", payload)
		if wBad.Code != http.StatusBadRequest {
			t.Fatalf("invalid payload %s -> status=%d body=%s, want 400", payload, wBad.Code, wBad.Body.String())
		}
	}
	stillSaved, err := c.Group(ctx, gid)
	if err != nil || stillSaved.Policy.ReportPrefs == nil || stillSaved.Policy.ReportPrefs.LatencyColor != model.MonoColorEmerald {
		t.Fatalf("invalid writes altered persisted group ReportPrefs: %+v err=%v", stillSaved.Policy.ReportPrefs, err)
	}

	// 5. Re-allocating group preserves Policy.ReportPrefs.
	realloc, err := c.AllocateGroup(ctx, "root", GroupAllocation{
		ID: gid, Name: "ColorGroupRenamed", Enabled: true, Backends: []string{"b1"}, Limits: GroupLimits{-1, -1, -1},
	})
	if err != nil {
		t.Fatal(err)
	}
	if realloc.Policy.ReportPrefs == nil || realloc.Policy.ReportPrefs.LatencyColor != model.MonoColorEmerald || realloc.Policy.ReportPrefs.ScaleTiers != 9 {
		t.Fatalf("AllocateGroup lost ReportPrefs: %+v", realloc.Policy.ReportPrefs)
	}

	// 6. Clearing ReportPrefs with empty object {} normalizes to nil (inherit instance defaults).
	wClear := doAuthedJSON(t, api, "103", http.MethodPut, "/v1/groups/"+gid+"/policy", `{
		"enabled": true,
		"backends": ["b1"],
		"limits": {"tasks": -1, "upload_bytes": -1, "download_bytes": -1},
		"report_prefs": {}
	}`)
	if wClear.Code != http.StatusOK {
		t.Fatalf("clear ReportPrefs status=%d body=%s", wClear.Code, wClear.Body.String())
	}
	cleared, err := c.Group(ctx, gid)
	if err != nil || cleared.Policy.ReportPrefs != nil {
		t.Fatalf("empty report_prefs should normalize to nil, got %+v err=%v", cleared.Policy.ReportPrefs, err)
	}

	// 7. Corrupted stored policy.report_prefs in SQLite is safely sanitized on read.
	corruptPolicy := `{"enabled":true,"backends":["b1"],"limits":{"tasks":-1,"upload_bytes":-1,"download_bytes":-1},"report_prefs":{"theme":"neon","latency_color":"invalid","speed_color":"bad","scale_tiers":11,"latency_thresholds":[300,100],"speed_thresholds":[10],"brand":"KeepBrand"}}`
	if _, err := c.store.db.ExecContext(ctx, "UPDATE group_grants SET policy=? WHERE group_id=?", corruptPolicy, gid); err != nil {
		t.Fatal(err)
	}
	sanitized, err := c.Group(ctx, gid)
	if err != nil {
		t.Fatal(err)
	}
	if sanitized.Policy.ReportPrefs == nil {
		t.Fatal("expected Brand to be preserved after sanitizing corrupt fields")
	}
	srp := sanitized.Policy.ReportPrefs
	if srp.Theme != "" || srp.LatencyColor != "" || srp.SpeedColor != "" || srp.ScaleTiers != 0 ||
		srp.LatencyThresholds != nil || srp.SpeedThresholds != nil || srp.Brand != "KeepBrand" {
		t.Fatalf("corrupt group report_prefs not sanitized properly: %+v", srp)
	}
}

func TestScopedReportPreferencesPrecedenceCatalogAndPNG(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.Now = func() time.Time { return now }
	})
	c := env.ctrl
	env.setupUsers("alice")
	env.executors["b1"] = &exportTestExecutor{}
	if _, err := c.RegisterBackend(ctx, "root", BackendInput{
		ID: "b1", Name: "HK", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:9"},
			{Purpose: engine.PurposeDownload, URL: "http://127.0.0.1:9/dl", SizeBytes: 1 << 20},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Bind alice to telegram ID "200" and allow membership in Group A (-9201) & Group B (-9202).
	if _, err := c.store.db.ExecContext(ctx, "INSERT INTO telegram_bindings(telegram_id, user_id) VALUES(?, ?)", "200", "alice"); err != nil {
		t.Fatal(err)
	}
	c.SetGroupMemberVerifier(func(_ context.Context, _ string, tg string) (GroupMembership, error) {
		return GroupMembership{Member: tg == "200", Admin: tg == "200"}, nil
	})

	const groupA = "-9201"
	const groupB = "-9202"
	for _, gid := range []string{groupA, groupB} {
		if _, err := c.AllocateGroup(ctx, "root", GroupAllocation{
			ID: gid, Name: "G" + gid, Enabled: true, Backends: []string{"b1"}, Limits: GroupLimits{-1, -1, -1},
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Layer 1: Instance defaults.
	if _, err := c.SaveReportDefaults(ctx, "root", model.ReportPreferences{
		Theme:        model.ReportThemePaper,
		Style:        model.ReportStyleModern,
		ColorPreset:  model.ColorPresetOceanGrad,
		LatencyColor: model.MonoColorAmber,
		SpeedColor:   model.MonoColorSky,
		ScaleTiers:   model.ScaleTiersStandard,
		Brand:        "InstBrand",
	}); err != nil {
		t.Fatal(err)
	}

	// Layer 2a: Group A sets independent appearance; Group B leaves ReportPrefs nil (inherits instance).
	if _, err := c.ConfigureGroup(ctx, "root", groupA, GroupPolicy{
		Enabled:          true,
		Backends:         []string{"b1"},
		Limits:           GroupLimits{-1, -1, -1},
		AllowPublicShare: true,
		ReportPrefs: &model.ReportPreferences{
			Theme:            model.ReportThemeDark,
			LatencyColor:     model.MonoColorEmerald,
			SpeedColor:       model.MonoColorRose,
			ScaleTiers:       model.ScaleTiersFine,
			MaskIP:           boolPtr(false),
			WatermarkEnabled: boolPtr(true),
			Brand:            "GroupA-Brand",
		},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ConfigureGroup(ctx, "root", groupB, GroupPolicy{
		Enabled:          true,
		Backends:         []string{"b1"},
		Limits:           GroupLimits{-1, -1, -1},
		AllowPublicShare: true,
	}); err != nil {
		t.Fatal(err)
	}

	// Layer 2b: Alice sets distinct personal appearance.
	if _, err := c.SaveUserPreferences(ctx, "alice", UserPreferences{
		ReportPrefs: model.ReportPreferences{
			Theme:        model.ReportThemeOcean,
			Style:        model.ReportStyleMinimal,
			LatencyColor: model.MonoColorSky,
			SpeedColor:   model.MonoColorViolet,
			ScaleTiers:   model.ScaleTiersFine,
			Brand:        "AliceBrand",
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Verify ResolveScopedReportPreferences precedence chain:
	// 1. Group A: Group A > Instance > Built-in (NEVER inherits Alice's personal prefs).
	gotA, err := c.ResolveScopedReportPreferences(ctx, "alice", groupA, "", model.ReportPreferences{})
	if err != nil {
		t.Fatal(err)
	}
	if gotA.Theme != model.ReportThemeDark || gotA.Style != model.ReportStyleModern ||
		gotA.ColorPreset != model.ColorPresetOceanGrad || gotA.LatencyColor != model.MonoColorEmerald ||
		gotA.SpeedColor != model.MonoColorRose || gotA.ScaleTiers != model.ScaleTiersFine ||
		gotA.Brand != "GroupA-Brand" {
		t.Fatalf("Group A resolved prefs = %+v", gotA)
	}

	// 2. Query override beats Group A (including explicit "follow" resetting mono color).
	gotAQuery, err := c.ResolveScopedReportPreferences(ctx, "alice", groupA, "", model.ReportPreferences{
		LatencyColor: model.MonoColorFollow,
		SpeedColor:   model.MonoColorTeal,
		ScaleTiers:   model.ScaleTiersStandard,
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotAQuery.LatencyColor != model.MonoColorFollow || gotAQuery.SpeedColor != model.MonoColorTeal ||
		gotAQuery.ScaleTiers != model.ScaleTiersStandard || gotAQuery.Theme != model.ReportThemeDark {
		t.Fatalf("Group A + query resolved prefs = %+v", gotAQuery)
	}

	// 3. Group B (nil report_prefs): inherits Instance defaults, NOT Alice's personal prefs.
	gotB, err := c.ResolveScopedReportPreferences(ctx, "alice", groupB, "", model.ReportPreferences{})
	if err != nil {
		t.Fatal(err)
	}
	if gotB.Theme != model.ReportThemePaper || gotB.Style != model.ReportStyleModern ||
		gotB.LatencyColor != model.MonoColorAmber || gotB.SpeedColor != model.MonoColorSky ||
		gotB.ScaleTiers != model.ScaleTiersStandard || gotB.Brand != "InstBrand" {
		t.Fatalf("Group B resolved prefs = %+v", gotB)
	}

	// 4. Personal space (groupID == ""): Personal > Instance > Built-in.
	gotPersonal, err := c.ResolveScopedReportPreferences(ctx, "alice", "", "", model.ReportPreferences{})
	if err != nil {
		t.Fatal(err)
	}
	if gotPersonal.Theme != model.ReportThemeOcean || gotPersonal.Style != model.ReportStyleMinimal ||
		gotPersonal.ColorPreset != model.ColorPresetOceanGrad || gotPersonal.LatencyColor != model.MonoColorSky ||
		gotPersonal.SpeedColor != model.MonoColorViolet || gotPersonal.ScaleTiers != model.ScaleTiersFine ||
		gotPersonal.Brand != "AliceBrand" {
		t.Fatalf("Personal resolved prefs = %+v", gotPersonal)
	}

	// 5. CatalogView returns GroupReportPrefs only for group with configured ReportPrefs.
	api := httptest.NewServer(NewServer(c, HeaderAuthenticator()).Handler())
	defer api.Close()

	getCatalog := func(query string) CatalogView {
		t.Helper()
		code, body := apiDo(t, api.URL, http.MethodGet, "/v1/catalog"+query, "alice", nil)
		if code != http.StatusOK {
			t.Fatalf("GET /v1/catalog%s status=%d body=%s", query, code, body)
		}
		var cat CatalogView
		if err := json.Unmarshal(body, &cat); err != nil {
			t.Fatal(err)
		}
		return cat
	}
	catA := getCatalog("?group_id=" + groupA)
	if catA.GroupReportPrefs == nil || catA.GroupReportPrefs.Theme != model.ReportThemeDark ||
		catA.GroupReportPrefs.LatencyColor != model.MonoColorEmerald || catA.GroupReportPrefs.SpeedColor != model.MonoColorRose ||
		catA.GroupReportPrefs.ScaleTiers != model.ScaleTiersFine {
		t.Fatalf("catalog Group A GroupReportPrefs = %+v", catA.GroupReportPrefs)
	}
	if catB := getCatalog("?group_id=" + groupB); catB.GroupReportPrefs != nil {
		t.Fatalf("catalog Group B GroupReportPrefs = %+v, want nil", catB.GroupReportPrefs)
	}
	if catPersonal := getCatalog(""); catPersonal.GroupReportPrefs != nil {
		t.Fatalf("catalog personal GroupReportPrefs = %+v, want nil", catPersonal.GroupReportPrefs)
	}

	// 6. Submit identical tasks in Group A, Group B, and personal space, then compare rendered PNGs & Shares.
	submitAndFinish := func(gid string) (model.TaskStatus, *taskRecord) {
		t.Helper()
		st, err := c.Submit(ctx, "alice", SubmitRequest{
			GroupID:  gid,
			Input:    yamlInput(),
			Items:    []string{engine.ItemTCPPing, engine.ItemDownload},
			Backends: []string{"b1"},
		})
		if err != nil {
			t.Fatal(err)
		}
		rec, err := c.store.loadTask(st.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.ApplyReceipt(ctx, Receipt{
			TaskID: st.TaskID, BackendID: "b1", Attempt: 1, Final: true,
			Measurements: []model.Measurement{
				{NodeID: rec.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 42},
				{NodeID: rec.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemDownload, Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 260},
			},
		}); err != nil {
			t.Fatal(err)
		}
		return st, rec
	}

	stA, _ := submitAndFinish(groupA)
	stB, _ := submitAndFinish(groupB)
	stP, _ := submitAndFinish("")

	fetchAuthedPNG := func(path string) []byte {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, api.URL+path, nil)
		req.Header.Set(UserHeader, "alice")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := readAllAndClose(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", path, resp.StatusCode, body)
		}
		if _, err := png.Decode(bytes.NewReader(body)); err != nil {
			t.Fatalf("invalid PNG %s: %v", path, err)
		}
		return body
	}

	pngA := fetchAuthedPNG("/v1/tasks/" + stA.TaskID + "/report.png?scale=1")
	pngAByNum := fetchAuthedPNG("/v1/reports/" + strconv.FormatInt(stA.ReportNumber, 10) + "/image.png?scale=1")
	pngB := fetchAuthedPNG("/v1/tasks/" + stB.TaskID + "/report.png?scale=1")
	pngP := fetchAuthedPNG("/v1/tasks/" + stP.TaskID + "/report.png?scale=1")
	pngAQuery := fetchAuthedPNG("/v1/tasks/" + stA.TaskID + "/report.png?scale=1&latency_color=sky&speed_color=teal&scale_tiers=7")

	if !bytes.Equal(pngA, pngAByNum) {
		t.Fatal("report.png and reports/{number}/image.png diverged for group task")
	}
	if bytes.Equal(pngA, pngB) {
		t.Fatal("Group A PNG should differ from Group B PNG (instance default)")
	}
	if bytes.Equal(pngA, pngP) {
		t.Fatal("Group A PNG should differ from Alice personal PNG")
	}
	if bytes.Equal(pngB, pngP) {
		t.Fatal("Group B PNG (instance default) should differ from Alice personal PNG")
	}
	if bytes.Equal(pngA, pngAQuery) {
		t.Fatal("query latency_color/speed_color/scale_tiers override did not change Group A PNG")
	}

	// 7. ShareView & sharedReportPNG for Group A:
	//    - SharedTaskView.ReportPrefs reflects Group A's color/theme/tiers while enforcing MaskIP=true
	//    - sharedReportPNG renders with Group A's prefs, keeps MaskIP=true, pins anti-theft watermark to GroupA-Brand
	shareA, err := c.CreateTaskShare(ctx, "alice", stA.TaskID, CreateShareRequest{TTL: "24h"})
	if err != nil {
		t.Fatal(err)
	}
	svA, err := c.ShareView(ctx, shareA.Token)
	if err != nil {
		t.Fatal(err)
	}
	if svA.ReportPrefs.Theme != model.ReportThemeDark ||
		svA.ReportPrefs.LatencyColor != model.MonoColorEmerald ||
		svA.ReportPrefs.SpeedColor != model.MonoColorRose ||
		svA.ReportPrefs.ScaleTiers != model.ScaleTiersFine ||
		svA.ReportPrefs.Brand != "GroupA-Brand" {
		t.Fatalf("SharedTaskView(Group A).ReportPrefs = %+v", svA.ReportPrefs)
	}
	if svA.ReportPrefs.MaskIP == nil || !*svA.ReportPrefs.MaskIP {
		t.Fatalf("SharedTaskView(Group A).ReportPrefs.MaskIP = %v, want true even when group sets false", svA.ReportPrefs.MaskIP)
	}

	fetchSharePNG := func(token, query string) []byte {
		t.Helper()
		resp, err := http.Get(api.URL + "/v1/shares/" + token + "/report.png" + query)
		if err != nil {
			t.Fatal(err)
		}
		body, err := readAllAndClose(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET share PNG%s status=%d body=%s", query, resp.StatusCode, body)
		}
		if _, err := png.Decode(bytes.NewReader(body)); err != nil {
			t.Fatalf("invalid share PNG: %v", err)
		}
		return body
	}

	shareBaseA := fetchSharePNG(shareA.Token, "")
	shareTamperedA := fetchSharePNG(shareA.Token, "?mask_ip=false&watermark_enabled=false&watermark_text=HACKED&watermark_opacity=1")
	if !bytes.Equal(shareBaseA, shareTamperedA) {
		t.Fatal("sharedReportPNG for Group A allowed tampering with mask_ip or watermark")
	}

	// Verify ?brand=HACKED still pins diagonal watermark text to GroupA-Brand (not HACKED).
	shareBrandQuery := fetchSharePNG(shareA.Token, "?brand=HACKED")
	renderShareDirect := func(watermarkText string) []byte {
		t.Helper()
		opts := report.OptionsFromPreferences(gotA.Merge(model.ReportPreferences{
			Brand:         "HACKED",
			MaskIP:        boolPtr(true),
			WatermarkText: watermarkText,
		}))
		opts.Lang = model.ReportLangZH
		opts.Now = now
		sampleView := report.BuildView(svA.Result.ResultSet, model.NewPage(0, max(1, min(40, len(svA.Result.NodeOrder))), len(svA.Result.NodeOrder)), opts)
		autoSize, autoScale := report.AutoPageLayout(sampleView, opts)
		opts.PageSize = autoSize
		opts.Scale = autoScale
		size := report.EffectivePageSize(opts.PageSize, len(svA.Result.NodeOrder))
		page, err := report.RenderPage(svA.Result.ResultSet, model.NewPage(0, size, len(svA.Result.NodeOrder)), opts)
		if err != nil {
			t.Fatal(err)
		}
		return page.PNG
	}
	if !bytes.Equal(shareBrandQuery, renderShareDirect("GroupA-Brand")) {
		t.Fatal("sharedReportPNG did not pin group brand watermark text when ?brand=HACKED was supplied")
	}

	// Share for Group B renders differently from Group A share (uses Instance defaults).
	shareB, err := c.CreateTaskShare(ctx, "alice", stB.TaskID, CreateShareRequest{TTL: "24h"})
	if err != nil {
		t.Fatal(err)
	}
	svB, err := c.ShareView(ctx, shareB.Token)
	if err != nil {
		t.Fatal(err)
	}
	if svB.ReportPrefs.Theme != model.ReportThemePaper || svB.ReportPrefs.LatencyColor != model.MonoColorAmber {
		t.Fatalf("SharedTaskView(Group B).ReportPrefs = %+v, want instance defaults", svB.ReportPrefs)
	}
	shareBaseB := fetchSharePNG(shareB.Token, "")
	if bytes.Equal(shareBaseA, shareBaseB) {
		t.Fatal("Group A shared PNG should differ from Group B shared PNG")
	}

	// 8. Turning off Group A independent ReportPrefs immediately restores fallback to Instance defaults.
	if _, err := c.ConfigureGroup(ctx, "root", groupA, GroupPolicy{
		Enabled:          true,
		Backends:         []string{"b1"},
		Limits:           GroupLimits{-1, -1, -1},
		AllowPublicShare: true,
		ReportPrefs:      nil,
	}); err != nil {
		t.Fatal(err)
	}
	gotAAfterDisable, err := c.ResolveScopedReportPreferences(ctx, "alice", groupA, "", model.ReportPreferences{})
	if err != nil {
		t.Fatal(err)
	}
	if gotAAfterDisable.Theme != model.ReportThemePaper || gotAAfterDisable.LatencyColor != model.MonoColorAmber ||
		gotAAfterDisable.SpeedColor != model.MonoColorSky || gotAAfterDisable.ScaleTiers != model.ScaleTiersStandard {
		t.Fatalf("Group A after disabling independent prefs = %+v, want instance defaults", gotAAfterDisable)
	}
}

func TestScaleTiersOverridesInheritedCustomThresholdsAcrossLayers(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	env := newTestEnvWith(t, func(cfg *Config) {
		cfg.AutoDispatch = false
		cfg.Now = func() time.Time { return now }
	})
	c := env.ctrl
	env.setupUsers("alice", "bob")
	env.executors["b1"] = &exportTestExecutor{}
	if _, err := c.RegisterBackend(ctx, "root", BackendInput{
		ID: "b1", Name: "HK", Kind: model.BackendLocal, State: model.BackendOnline,
		Targets: []engine.Target{
			{Purpose: engine.PurposeLatency, URL: "http://127.0.0.1:9"},
			{Purpose: engine.PurposeDownload, URL: "http://127.0.0.1:9/dl", SizeBytes: 1 << 20},
		},
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := c.store.db.ExecContext(ctx, "INSERT INTO telegram_bindings(telegram_id, user_id) VALUES(?, ?)", "200", "alice"); err != nil {
		t.Fatal(err)
	}
	c.SetGroupMemberVerifier(func(_ context.Context, _ string, tg string) (GroupMembership, error) {
		return GroupMembership{Member: tg == "200", Admin: tg == "200"}, nil
	})

	const (
		groupFine   = "-9301" // explicit ScaleTiers=9, no custom thresholds -> clears instance custom thresholds
		groupStd    = "-9302" // explicit ScaleTiers=7, no custom thresholds -> clears instance custom thresholds
		groupTheme  = "-9303" // Theme=dark only (ScaleTiers=0) -> preserves instance custom thresholds
		groupCustom = "-9304" // custom group thresholds -> cleared by ?scale_tiers=7|9, preserved by ?theme=dark
	)
	for _, gid := range []string{groupFine, groupStd, groupTheme, groupCustom} {
		if _, err := c.AllocateGroup(ctx, "root", GroupAllocation{
			ID: gid, Name: "G" + gid, Enabled: true, Backends: []string{"b1"}, Limits: GroupLimits{-1, -1, -1},
		}); err != nil {
			t.Fatal(err)
		}
	}

	instLat := []int{50, 150, 300, 600}
	instSpd := []float64{20, 100, 300, 800}
	if _, err := c.SaveReportDefaults(ctx, "root", model.ReportPreferences{
		Theme:             model.ReportThemeLight,
		Style:             model.ReportStyleModern,
		ScaleTiers:        model.ScaleTiersStandard,
		LatencyThresholds: instLat,
		SpeedThresholds:   instSpd,
	}); err != nil {
		t.Fatal(err)
	}

	grpCustomLat := []int{40, 120, 250}
	grpCustomSpd := []float64{15, 75, 250}
	groupPolicies := map[string]*model.ReportPreferences{
		groupFine:   {ScaleTiers: model.ScaleTiersFine},
		groupStd:    {ScaleTiers: model.ScaleTiersStandard},
		groupTheme:  {Theme: model.ReportThemeDark},
		groupCustom: {LatencyThresholds: grpCustomLat, SpeedThresholds: grpCustomSpd},
	}
	for gid, rp := range groupPolicies {
		if _, err := c.ConfigureGroup(ctx, "root", gid, GroupPolicy{
			Enabled:          true,
			Backends:         []string{"b1"},
			Limits:           GroupLimits{-1, -1, -1},
			AllowPublicShare: true,
			ReportPrefs:      rp,
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Alice sets personal ScaleTiers=9 (no custom thresholds); Bob sets personal Theme=dark (ScaleTiers=0).
	if _, err := c.SaveUserPreferences(ctx, "alice", UserPreferences{
		ReportPrefs: model.ReportPreferences{ScaleTiers: model.ScaleTiersFine},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SaveUserPreferences(ctx, "bob", UserPreferences{
		ReportPrefs: model.ReportPreferences{Theme: model.ReportThemeDark},
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Group with explicit ScaleTiers=9 clears inherited Instance custom thresholds.
	gotGroupFine, err := c.ResolveScopedReportPreferences(ctx, "alice", groupFine, "", model.ReportPreferences{})
	if err != nil {
		t.Fatal(err)
	}
	if gotGroupFine.ScaleTiers != model.ScaleTiersFine || gotGroupFine.LatencyThresholds != nil || gotGroupFine.SpeedThresholds != nil {
		t.Fatalf("groupFine resolved = %+v, want ScaleTiers=9 and nil custom thresholds", gotGroupFine)
	}

	// 2. Group with explicit ScaleTiers=7 also clears inherited Instance custom thresholds.
	gotGroupStd, err := c.ResolveScopedReportPreferences(ctx, "alice", groupStd, "", model.ReportPreferences{})
	if err != nil {
		t.Fatal(err)
	}
	if gotGroupStd.ScaleTiers != model.ScaleTiersStandard || gotGroupStd.LatencyThresholds != nil || gotGroupStd.SpeedThresholds != nil {
		t.Fatalf("groupStd resolved = %+v, want ScaleTiers=7 and nil custom thresholds", gotGroupStd)
	}

	// 3. Group with Theme=dark only (ScaleTiers=0) preserves inherited Instance custom thresholds.
	gotGroupTheme, err := c.ResolveScopedReportPreferences(ctx, "alice", groupTheme, "", model.ReportPreferences{})
	if err != nil {
		t.Fatal(err)
	}
	if gotGroupTheme.Theme != model.ReportThemeDark ||
		!slices.Equal(gotGroupTheme.LatencyThresholds, instLat) ||
		!slices.Equal(gotGroupTheme.SpeedThresholds, instSpd) {
		t.Fatalf("groupTheme resolved = %+v, want Theme=dark and inherited instance custom thresholds", gotGroupTheme)
	}

	// 4. Personal task: Alice (ScaleTiers=9) clears Instance custom thresholds; Bob (Theme=dark) preserves them.
	gotAlicePersonal, err := c.ResolveScopedReportPreferences(ctx, "alice", "", "", model.ReportPreferences{})
	if err != nil {
		t.Fatal(err)
	}
	if gotAlicePersonal.ScaleTiers != model.ScaleTiersFine || gotAlicePersonal.LatencyThresholds != nil || gotAlicePersonal.SpeedThresholds != nil {
		t.Fatalf("alice personal resolved = %+v, want ScaleTiers=9 and nil custom thresholds", gotAlicePersonal)
	}
	gotBobPersonal, err := c.ResolveScopedReportPreferences(ctx, "bob", "", "", model.ReportPreferences{})
	if err != nil {
		t.Fatal(err)
	}
	if gotBobPersonal.Theme != model.ReportThemeDark ||
		!slices.Equal(gotBobPersonal.LatencyThresholds, instLat) ||
		!slices.Equal(gotBobPersonal.SpeedThresholds, instSpd) {
		t.Fatalf("bob personal resolved = %+v, want Theme=dark and inherited instance custom thresholds", gotBobPersonal)
	}

	// 5. One-off query ?scale_tiers=7 or ?scale_tiers=9 clears custom thresholds inherited from Instance/Group/User,
	//    while ?theme=dark (without scale_tiers) preserves inherited custom thresholds.
	qFine, err := ParseReportQueryPrefs(httptest.NewRequest(http.MethodGet, "/?scale_tiers=9", nil))
	if err != nil {
		t.Fatal(err)
	}
	qStd, err := ParseReportQueryPrefs(httptest.NewRequest(http.MethodGet, "/?scale_tiers=7", nil))
	if err != nil {
		t.Fatal(err)
	}
	qDark, err := ParseReportQueryPrefs(httptest.NewRequest(http.MethodGet, "/?theme=dark", nil))
	if err != nil {
		t.Fatal(err)
	}

	if got, err := c.ResolveScopedReportPreferences(ctx, "alice", groupCustom, "", qFine); err != nil {
		t.Fatal(err)
	} else if got.ScaleTiers != model.ScaleTiersFine || got.LatencyThresholds != nil || got.SpeedThresholds != nil {
		t.Fatalf("groupCustom + ?scale_tiers=9 = %+v, want ScaleTiers=9 and nil thresholds", got)
	}
	if got, err := c.ResolveScopedReportPreferences(ctx, "alice", groupCustom, "", qStd); err != nil {
		t.Fatal(err)
	} else if got.ScaleTiers != model.ScaleTiersStandard || got.LatencyThresholds != nil || got.SpeedThresholds != nil {
		t.Fatalf("groupCustom + ?scale_tiers=7 = %+v, want ScaleTiers=7 and nil thresholds", got)
	}
	if got, err := c.ResolveScopedReportPreferences(ctx, "alice", groupCustom, "", qDark); err != nil {
		t.Fatal(err)
	} else if got.Theme != model.ReportThemeDark ||
		!slices.Equal(got.LatencyThresholds, grpCustomLat) ||
		!slices.Equal(got.SpeedThresholds, grpCustomSpd) {
		t.Fatalf("groupCustom + ?theme=dark = %+v, want Theme=dark and preserved group custom thresholds", got)
	}
	if got, err := c.ResolveScopedReportPreferences(ctx, "bob", "", "", qFine); err != nil {
		t.Fatal(err)
	} else if got.ScaleTiers != model.ScaleTiersFine || got.LatencyThresholds != nil || got.SpeedThresholds != nil {
		t.Fatalf("bob personal + ?scale_tiers=9 = %+v, want ScaleTiers=9 and nil thresholds", got)
	}
	if got, err := c.ResolveScopedReportPreferences(ctx, "bob", "", "", qStd); err != nil {
		t.Fatal(err)
	} else if got.ScaleTiers != model.ScaleTiersStandard || got.LatencyThresholds != nil || got.SpeedThresholds != nil {
		t.Fatalf("bob personal + ?scale_tiers=7 = %+v, want ScaleTiers=7 and nil thresholds", got)
	}
	if got, err := c.ResolveScopedReportPreferences(ctx, "bob", "", "", qDark); err != nil {
		t.Fatal(err)
	} else if !slices.Equal(got.LatencyThresholds, instLat) || !slices.Equal(got.SpeedThresholds, instSpd) {
		t.Fatalf("bob personal + ?theme=dark = %+v, want preserved instance custom thresholds", got)
	}

	// 6. Verify SharedTaskView.ReportPrefs and actual PNG rendering for Group tasks & Shares.
	submitAndFinish := func(actor, gid string) model.TaskStatus {
		t.Helper()
		st, err := c.Submit(ctx, actor, SubmitRequest{
			GroupID:  gid,
			Input:    yamlInput(),
			Items:    []string{engine.ItemTCPPing, engine.ItemDownload},
			Backends: []string{"b1"},
		})
		if err != nil {
			t.Fatal(err)
		}
		rec, err := c.store.loadTask(st.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		// Latency=130ms and Download=50Mbps map to distinct color tiers across custom [50,150,300,600]/[20,100,300,800],
		// built-in 7-tier, and built-in 9-tier scales.
		if _, err := c.ApplyReceipt(ctx, Receipt{
			TaskID: st.TaskID, BackendID: "b1", Attempt: 1, Final: true,
			Measurements: []model.Measurement{
				{NodeID: rec.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemTCPPing, Kind: model.MetricLatency, Unit: model.UnitMillisecond, Status: model.StatusSuccess, HasValue: true, Value: 130},
				{NodeID: rec.Nodes[0].InstanceID, BackendID: "b1", ItemID: engine.ItemDownload, Kind: model.MetricDownload, Unit: model.UnitMegabit, Status: model.StatusSuccess, HasValue: true, Value: 50},
			},
		}); err != nil {
			t.Fatal(err)
		}
		return st
	}

	stFine := submitAndFinish("alice", groupFine)
	stCustom := submitAndFinish("alice", groupCustom)
	stBob := submitAndFinish("bob", "")

	shareFine, err := c.CreateTaskShare(ctx, "alice", stFine.TaskID, CreateShareRequest{TTL: "24h"})
	if err != nil {
		t.Fatal(err)
	}
	svFine, err := c.ShareView(ctx, shareFine.Token)
	if err != nil {
		t.Fatal(err)
	}
	if svFine.ReportPrefs.ScaleTiers != model.ScaleTiersFine ||
		svFine.ReportPrefs.LatencyThresholds != nil ||
		svFine.ReportPrefs.SpeedThresholds != nil {
		t.Fatalf("SharedTaskView(groupFine).ReportPrefs = %+v, want ScaleTiers=9 and nil custom thresholds", svFine.ReportPrefs)
	}

	shareCustom, err := c.CreateTaskShare(ctx, "alice", stCustom.TaskID, CreateShareRequest{TTL: "24h"})
	if err != nil {
		t.Fatal(err)
	}
	svCustom, err := c.ShareView(ctx, shareCustom.Token)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(svCustom.ReportPrefs.LatencyThresholds, grpCustomLat) ||
		!slices.Equal(svCustom.ReportPrefs.SpeedThresholds, grpCustomSpd) {
		t.Fatalf("SharedTaskView(groupCustom).ReportPrefs = %+v, want preserved group custom thresholds", svCustom.ReportPrefs)
	}

	api := httptest.NewServer(NewServer(c, HeaderAuthenticator()).Handler())
	defer api.Close()

	fetchPNG := func(actor, path string) []byte {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, api.URL+path, nil)
		if actor != "" {
			req.Header.Set(UserHeader, actor)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := readAllAndClose(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s status=%d body=%s", path, resp.StatusCode, body)
		}
		if _, err := png.Decode(bytes.NewReader(body)); err != nil {
			t.Fatalf("invalid PNG %s: %v", path, err)
		}
		return body
	}

	// Task PNG: groupCustom (custom thresholds) vs ?scale_tiers=9 vs ?scale_tiers=7 must render differently,
	// and groupFine default PNG must match groupCustom+?scale_tiers=9? (different TaskID header, so render directly to verify exact match).
	pngCustomBase := fetchPNG("alice", "/v1/tasks/"+stCustom.TaskID+"/report.png?scale=1")
	pngCustomQ9 := fetchPNG("alice", "/v1/tasks/"+stCustom.TaskID+"/report.png?scale=1&scale_tiers=9")
	pngCustomQ7 := fetchPNG("alice", "/v1/tasks/"+stCustom.TaskID+"/report.png?scale=1&scale_tiers=7")
	if bytes.Equal(pngCustomBase, pngCustomQ9) {
		t.Fatal("query ?scale_tiers=9 did not override group custom thresholds in task PNG")
	}
	if bytes.Equal(pngCustomBase, pngCustomQ7) {
		t.Fatal("query ?scale_tiers=7 did not override group custom thresholds in task PNG")
	}
	if bytes.Equal(pngCustomQ9, pngCustomQ7) {
		t.Fatal("query ?scale_tiers=9 and ?scale_tiers=7 produced identical PNGs")
	}

	// Verify groupFine PNG matches explicit ScaleTiers=9 with nil custom thresholds (not Instance custom thresholds).
	pngFine := fetchPNG("alice", "/v1/tasks/"+stFine.TaskID+"/report.png?scale=1")
	pngFineWithQ9 := fetchPNG("alice", "/v1/tasks/"+stFine.TaskID+"/report.png?scale=1&scale_tiers=9")
	if !bytes.Equal(pngFine, pngFineWithQ9) {
		t.Fatal("groupFine default PNG diverged from explicit ?scale_tiers=9 PNG (inherited custom thresholds were not cleared)")
	}

	// Personal task PNG (Bob with Theme=dark, inheriting Instance custom thresholds): ?scale_tiers=9 overrides custom thresholds.
	pngBobBase := fetchPNG("bob", "/v1/tasks/"+stBob.TaskID+"/report.png?scale=1")
	pngBobQ9 := fetchPNG("bob", "/v1/tasks/"+stBob.TaskID+"/report.png?scale=1&scale_tiers=9")
	if bytes.Equal(pngBobBase, pngBobQ9) {
		t.Fatal("query ?scale_tiers=9 did not override instance custom thresholds in personal task PNG")
	}

	// Shared PNG: ?scale_tiers=9 overrides custom thresholds on groupCustom share, while groupFine share already uses 9-tier.
	shareCustomBase := fetchPNG("", "/v1/shares/"+shareCustom.Token+"/report.png?scale=1")
	shareCustomQ9 := fetchPNG("", "/v1/shares/"+shareCustom.Token+"/report.png?scale=1&scale_tiers=9")
	if bytes.Equal(shareCustomBase, shareCustomQ9) {
		t.Fatal("query ?scale_tiers=9 did not override group custom thresholds in shared PNG")
	}
	shareFineBase := fetchPNG("", "/v1/shares/"+shareFine.Token+"/report.png?scale=1")
	shareFineQ9 := fetchPNG("", "/v1/shares/"+shareFine.Token+"/report.png?scale=1&scale_tiers=9")
	if !bytes.Equal(shareFineBase, shareFineQ9) {
		t.Fatal("groupFine shared PNG diverged from ?scale_tiers=9 (inherited custom thresholds were not cleared)")
	}
}
