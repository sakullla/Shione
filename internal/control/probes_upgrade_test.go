package control

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/report"
)

func boolPtrTest(v bool) *bool { return &v }

func TestMigrateLegacyCustomProbesUpgradesUntouchedAndPreservesAdminEdits(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)

	// Seed a mix of untouched legacy rules (from pre-upgrade installs) and admin-customized rules.
	seed := []model.CustomProbe{
		{
			ID:              "sora",
			Name:            "OpenAI Sora",
			Enabled:         false, // preserved
			Order:           12,    // preserved
			TimeoutSeconds:  15,    // preserved
			URL:             "https://sora.com/",
			Method:          "HEAD",
			FollowRedirects: boolPtrTest(false),
			Restricted:      model.ProbeMatch{StatusCodes: []int{403, 451}},
			Full:            model.ProbeMatch{StatusCodes: []int{200, 301, 302, 307, 308}, HeaderRegex: `(?i)Location:`},
		},
		{
			ID:           "google_gemini",
			Name:         "Google Gemini",
			Enabled:      true,
			Order:        21,
			URL:          "https://gemini.google.com/_/BardChatUi/data/batchexecute",
			Method:       "POST",
			Headers:      map[string]string{"Content-Type": "application/x-www-form-urlencoded;charset=UTF-8", "Accept-Language": "en-US"},
			Body:         `f.req=[[["K4WWud","[[0],[\"en-US\"]]",null,"generic"]]]`,
			Restricted:   model.ProbeMatch{BodyRegex: `(?i)unsupported|not available in your country`},
			Full:         model.ProbeMatch{StatusCodes: []int{200}, BodyRegex: `K4WWud`},
			RegionRegex:  `\[\[\\"([^"\\]{2,64})\\",\\"`,
			RegionSource: "body",
		},
		{
			ID:           "prime_video",
			Name:         "Amazon Prime Video",
			Enabled:      true,
			Order:        30,
			URL:          "https://www.primevideo.com/",
			Method:       "GET",
			Full:         model.ProbeMatch{StatusCodes: []int{200}, BodyRegex: `"currentTerritory"\s*:\s*"[A-Z]{2}"`},
			Restricted:   model.ProbeMatch{BodyRegex: `(?i)not available in your location|vpn or proxy`},
			RegionRegex:  `"currentTerritory"\s*:\s*"([A-Z]{2})"`,
			RegionSource: "body",
		},
		{
			ID:                 "hbo_max",
			Name:               "HBO Max",
			Enabled:            true,
			Order:              40,
			URL:                "https://www.hbomax.com/",
			Method:             "GET",
			Restricted:         model.ProbeMatch{BodyRegex: `(?i)not available in your region|geo-?blocked`},
			RestrictedURLRegex: `(?i)geo-availability|unavailable`,
			Full:               model.ProbeMatch{StatusCodes: []int{200}, BodyRegex: `(?i)"url":"/[a-z]{2}/[a-z]{2}"|hbomax`},
			RegionRegex:        `(?i)/([a-z]{2})/[a-z]{2}`,
			RegionSource:       "url",
		},
		{
			ID:          "bahamut_anime",
			Name:        "巴哈姆特动画疯",
			Enabled:     true,
			Order:       50,
			URL:         "https://ani.gamer.com.tw/ajax/token.php?adID=89422&sn=38832&device=shioneprobe",
			Method:      "GET",
			Restricted:  model.ProbeMatch{BodyRegex: `(?i)error|無法觀看|地區限制`},
			Full:        model.ProbeMatch{StatusCodes: []int{200}, BodyRegex: `"animeSn"`},
		},
		{
			ID:           "abema_tv",
			Name:         "AbemaTV",
			Enabled:      true,
			Order:        60,
			URL:          "https://api.abema.io/v1/ip/check?device=android",
			Method:       "GET",
			Headers:      map[string]string{"User-Agent": "Dalvik/2.1.0 (Linux; U; Android 10; Pixel 4)"},
			Full:         model.ProbeMatch{StatusCodes: []int{200}, BodyRegex: `"isoCountryCode"\s*:\s*"JP"`},
			Partial:      model.ProbeMatch{StatusCodes: []int{200}, BodyRegex: `"isoCountryCode"\s*:\s*"[A-Z]{2}"`},
			PartialLabel: "仅海外",
			Restricted:   model.ProbeMatch{StatusCodes: []int{403}},
			RegionRegex:  `"isoCountryCode"\s*:\s*"([A-Z]{2})"`,
			RegionSource: "body",
		},
		{
			ID:           "steam_currency",
			Name:         "Steam 商店货币",
			Enabled:      true,
			Order:        70,
			URL:          "https://store.steampowered.com/app/761830",
			Method:       "GET",
			Full:         model.ProbeMatch{StatusCodes: []int{200}, BodyRegex: `"priceCurrency"\s*:\s*"[A-Z]{3}"`},
			Restricted:   model.ProbeMatch{StatusCodes: []int{403, 451}},
			RegionRegex:  `"priceCurrency"\s*:\s*"([A-Z]{3})"`,
			RegionSource: "body",
		},
		// Admin-customized probe with same ID as a built-in preset must NOT be overwritten.
		{
			ID:          "dazn",
			Name:        "My Custom DAZN",
			Enabled:     true,
			Order:       80,
			URL:         "https://custom-mirror.example.com/dazn",
			Method:      "GET",
			Full:        model.ProbeMatch{StatusCodes: []int{200}, BodyRegex: `CUSTOM_OK`},
			Restricted:  model.ProbeMatch{StatusCodes: []int{403}},
		},
	}

	if _, err := env.ctrl.SaveCustomProbes(ctx, "root", seed); err != nil {
		t.Fatalf("SaveCustomProbes seed: %v", err)
	}
	if err := env.ctrl.migrateLegacyCustomProbes(ctx); err != nil {
		t.Fatalf("migrateLegacyCustomProbes: %v", err)
	}

	after, err := env.ctrl.LoadStoredCustomProbes(ctx)
	if err != nil {
		t.Fatalf("LoadStoredCustomProbes: %v", err)
	}
	byID := map[string]model.CustomProbe{}
	for _, p := range after {
		byID[p.ID] = p
	}

	// sora upgraded to GET + URL/Body validation while preserving Enabled/Order/TimeoutSeconds
	sora := byID["sora"]
	if sora.EffectiveMethod() != "GET" || !sora.ShouldFollowRedirects() || sora.Full.URLRegex == "" || sora.RestrictedURLRegex == "" {
		t.Fatalf("sora not upgraded: %+v", sora)
	}
	if sora.Enabled != false || sora.Order != 12 || sora.TimeoutSeconds != 15 || sora.NameEN != "OpenAI Sora" || sora.Group != "ai" {
		t.Fatalf("sora metadata/admin prefs not preserved: %+v", sora)
	}

	// google_gemini upgraded with restricted region filter
	gemini := byID["google_gemini"]
	if !strings.Contains(gemini.Restricted.BodyRegex, "Hong Kong") || gemini.NameEN != "Google Gemini" || gemini.Group != "ai" {
		t.Fatalf("google_gemini not upgraded: %+v", gemini)
	}

	// prime_video upgraded with browser headers
	prime := byID["prime_video"]
	if len(prime.Headers) == 0 || prime.RestrictedURLRegex == "" || prime.NameEN != "Amazon Prime Video" {
		t.Fatalf("prime_video not upgraded: %+v", prime)
	}

	// hbo_max upgraded to max.com and renamed from default "HBO Max" -> "Max (HBO Max)"
	hbo := byID["hbo_max"]
	if !strings.Contains(hbo.URL, "max.com") || hbo.Name != "Max (HBO Max)" || hbo.NameEN != "Max (HBO Max)" {
		t.Fatalf("hbo_max not upgraded: %+v", hbo)
	}

	// bahamut_anime upgraded with TW region regex
	baha := byID["bahamut_anime"]
	if baha.RegionRegex == "" || baha.EffectiveRegionSource() != "url" || baha.NameEN != "Bahamut Anime" {
		t.Fatalf("bahamut_anime not upgraded: %+v", baha)
	}

	// abema_tv upgraded with 451 restricted status
	abema := byID["abema_tv"]
	if len(abema.Restricted.StatusCodes) != 2 || abema.NameEN != "AbemaTV" {
		t.Fatalf("abema_tv not upgraded: %+v", abema)
	}

	// steam_currency upgraded with age-check cookie header and new default name
	steam := byID["steam_currency"]
	if len(steam.Headers) == 0 || steam.Name != "Steam 区域定价" || steam.NameEN != "Steam Store Currency" {
		t.Fatalf("steam_currency not upgraded: %+v", steam)
	}

	// Admin-customized dazn kept intact (URL/Method/Full/Name untouched, NameEN not overwritten since Name differs)
	dazn := byID["dazn"]
	if dazn.URL != "https://custom-mirror.example.com/dazn" || dazn.Full.BodyRegex != "CUSTOM_OK" || dazn.Name != "My Custom DAZN" || dazn.NameEN != "" {
		t.Fatalf("admin-customized dazn was overwritten: %+v", dazn)
	}

	// Idempotent second pass does not error or mutate.
	if err := env.ctrl.migrateLegacyCustomProbes(ctx); err != nil {
		t.Fatalf("second migrateLegacyCustomProbes: %v", err)
	}

	// Also verify admin-customized sora (e.g. custom URL) is NEVER touched by migration.
	customSora := model.CustomProbe{
		ID:              "sora",
		Name:            "Custom Sora Proxy",
		Enabled:         true,
		Order:           1,
		URL:             "https://my-sora-mirror.example.com/",
		Method:          "HEAD",
		FollowRedirects: boolPtrTest(false),
		Full:            model.ProbeMatch{StatusCodes: []int{200, 302}, HeaderRegex: `(?i)Location:`},
	}
	if _, err := env.ctrl.SaveCustomProbes(ctx, "root", []model.CustomProbe{customSora}); err != nil {
		t.Fatalf("SaveCustomProbes custom sora: %v", err)
	}
	if err := env.ctrl.migrateLegacyCustomProbes(ctx); err != nil {
		t.Fatalf("migrateLegacyCustomProbes custom sora: %v", err)
	}
	storedCustom, err := env.ctrl.LoadStoredCustomProbes(ctx)
	if err != nil || len(storedCustom) != 1 || storedCustom[0].URL != customSora.URL || storedCustom[0].EffectiveMethod() != "HEAD" {
		t.Fatalf("admin-customized sora overwritten: %+v err=%v", storedCustom, err)
	}
}

func TestApplyFeaturedUnlockAndOverlappingPacksDeduplicatesCleanly(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)

	saved, added, err := env.ctrl.ApplyProbePresetPacks(ctx, "root", []string{"featured_unlock"}, false)
	if err != nil {
		t.Fatalf("ApplyProbePresetPacks(featured_unlock): %v", err)
	}
	if added != 8 || len(saved) != 8 {
		t.Fatalf("featured_unlock added=%d len=%d, want 8", added, len(saved))
	}

	// Applying "ai" + "global" afterwards only adds probes not already added by featured_unlock.
	saved2, added2, err := env.ctrl.ApplyProbePresetPacks(ctx, "root", []string{"ai", "global"}, false)
	if err != nil {
		t.Fatalf("ApplyProbePresetPacks(ai, global): %v", err)
	}
	if added2 == 0 || len(saved2) != len(saved)+added2 {
		t.Fatalf("overlapping apply mismatch: added2=%d len=%d prev=%d", added2, len(saved2), len(saved))
	}
	if err := model.ValidateCustomProbes(saved2); err != nil {
		t.Fatalf("merged custom probes invalid: %v", err)
	}
}

func containsCJKRunes(s string) bool {
	for _, r := range s {
		if (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) || (r >= 0x3000 && r <= 0x303F) || (r >= 0xFF00 && r <= 0xFFEF) {
			return true
		}
	}
	return false
}

func TestAllBuiltinPresetProbesZeroCJKInEnglishReportView(t *testing.T) {
	seen := map[string]bool{}
	var offered []model.TestItem
	var selected []string
	var measurements []model.Measurement

	for _, pack := range engine.ProbePresetPacks() {
		for _, p := range pack.Probes {
			if seen[p.ID] {
				continue
			}
			seen[p.ID] = true
			itemID := p.ItemID()
			offered = append(offered, model.TestItem{
				ID:       itemID,
				Label:    p.Name,
				LabelEN:  p.NameEN,
				Kind:     model.MetricService,
				Unit:     model.UnitText,
				Category: engine.CategoryService,
				Group:    p.Group,
				Enabled:  true,
			})
			selected = append(selected, itemID)

			m := model.Measurement{
				NodeID:        "n1",
				BackendID:     "b1",
				ItemID:        itemID,
				Kind:          model.MetricService,
				Unit:          model.UnitText,
				Status:        model.StatusSuccess,
				Evidence:      "http_probe_custom",
				ServiceRegion: "US",
				HasText:       true,
				Text:          "完整解锁 · US",
			}
			if p.ID == "steam_currency" {
				m.ServiceRegion = "JPY"
				m.Text = "完整解锁 · JPY"
			} else if p.ID == "bahamut_anime" {
				m.ServiceRegion = "TW"
				m.Text = "完整解锁 · TW"
			} else if strings.TrimSpace(p.PartialLabel) != "" {
				m.Status = model.StatusPartial
				m.PartialLabel = p.PartialLabel
				m.Text = p.PartialLabel + " · US"
			}
			m.DescribeServiceRegion()
			measurements = append(measurements, m)
		}
	}

	// Also include ad-hoc user-created custom probes:
	// (1) Chinese Label + explicit CJK-free LabelEN ("My Streaming" must win over fallback "My Stream")
	// (2) Chinese Label + empty LabelEN (fallback to formatted ID)
	// (3) Chinese Label + CJK LabelEN (must ignore CJK LabelEN and fall back safely)
	offered = append(offered,
		model.TestItem{
			ID:       model.CustomProbeItemPrefix + "my_stream",
			Label:    "我的媒体",
			LabelEN:  "My Streaming",
			Kind:     model.MetricService,
			Unit:     model.UnitText,
			Category: engine.CategoryService,
			Enabled:  true,
		},
		model.TestItem{
			ID:       model.CustomProbeItemPrefix + "my_custom_site",
			Label:    "自定义中文站点",
			Kind:     model.MetricService,
			Unit:     model.UnitText,
			Category: engine.CategoryService,
			Enabled:  true,
		},
		model.TestItem{
			ID:       model.CustomProbeItemPrefix + "my_cjk_en",
			Label:    "中文站点",
			LabelEN:  "中文英文名",
			Kind:     model.MetricService,
			Unit:     model.UnitText,
			Category: engine.CategoryService,
			Enabled:  true,
		},
	)
	selected = append(selected,
		model.CustomProbeItemPrefix+"my_stream",
		model.CustomProbeItemPrefix+"my_custom_site",
		model.CustomProbeItemPrefix+"my_cjk_en",
	)
	myStream := model.Measurement{
		NodeID:        "n1",
		BackendID:     "b1",
		ItemID:        model.CustomProbeItemPrefix + "my_stream",
		Kind:          model.MetricService,
		Unit:          model.UnitText,
		Status:        model.StatusSuccess,
		Evidence:      "http_probe_custom",
		ServiceRegion: "US",
		HasText:       true,
		Text:          "完整解锁 · US",
	}
	myStream.DescribeServiceRegion()
	adhoc := model.Measurement{
		NodeID:       "n1",
		BackendID:    "b1",
		ItemID:       model.CustomProbeItemPrefix + "my_custom_site",
		Kind:         model.MetricService,
		Unit:         model.UnitText,
		Status:       model.StatusPartial,
		Evidence:     "http_probe_custom",
		PartialLabel: "仅限本地测试",
		HasText:      true,
		Text:         "仅限本地测试",
	}
	adhoc.DescribeServiceRegion()
	cjkEN := model.Measurement{
		NodeID:    "n1",
		BackendID: "b1",
		ItemID:    model.CustomProbeItemPrefix + "my_cjk_en",
		Kind:      model.MetricService,
		Unit:      model.UnitText,
		Status:    model.StatusSuccess,
		Evidence:  "http_probe_custom",
		HasText:   true,
		Text:      "完整解锁",
	}
	measurements = append(measurements, myStream, adhoc, cjkEN)

	rs := model.ResultSet{
		TaskID:        "en-preset-zero-cjk",
		State:         model.TaskCompleted,
		GeneratedAt:   time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC),
		NodeOrder:     []string{"n1"},
		NodeNames:     map[string]string{"n1": "JP-01"},
		Backends:      []string{"b1"},
		BackendNames:  map[string]string{"b1": "本机"},
		SelectedItems: selected,
		Selection:     model.ItemSelection{Selected: selected, Offered: offered},
		Measurements:  measurements,
	}

	view := report.BuildView(rs, model.NewPage(0, 50, len(rs.NodeOrder)), report.Options{
		PageSize: 50,
		Lang:     model.ReportLangEN,
		MaskIP:   boolPtrTest(true),
	})
	if len(view.Items) != len(selected) {
		t.Fatalf("view.Items = %d, want %d", len(view.Items), len(selected))
	}
	itemLabels := make(map[string]string, len(view.Items))
	for _, it := range view.Items {
		if containsCJKRunes(it.Label) {
			t.Fatalf("English ReportView item %q leaked CJK label: %q", it.ItemID, it.Label)
		}
		itemLabels[it.ItemID] = it.Label
	}
	if got := itemLabels[model.CustomProbeItemPrefix+"my_stream"]; got != "My Streaming" {
		t.Fatalf("custom probe my_stream EN ItemView label = %q, want My Streaming", got)
	}
	if got := itemLabels[model.CustomProbeItemPrefix+"my_cjk_en"]; got != "MY Cjk EN" {
		t.Fatalf("custom probe my_cjk_en EN ItemView label = %q, want MY Cjk EN", got)
	}
	for _, node := range view.Nodes {
		for _, mv := range node.Metrics {
			if containsCJKRunes(mv.Label) {
				t.Fatalf("English ReportView metric %q leaked CJK label: %q", mv.ItemID, mv.Label)
			}
			if containsCJKRunes(mv.Summary) {
				t.Fatalf("English ReportView metric %q leaked CJK summary: %q", mv.ItemID, mv.Summary)
			}
			if mv.ItemID == model.CustomProbeItemPrefix+"my_stream" && mv.Label != "My Streaming" {
				t.Fatalf("custom probe my_stream EN MetricView label = %q, want My Streaming", mv.Label)
			}
			if mv.ItemID == "service.custom.steam_currency" && mv.Summary != "Unlocked 🇯🇵 JPY" {
				t.Fatalf("steam_currency EN summary = %q, want Unlocked 🇯🇵 JPY", mv.Summary)
			}
			if mv.ItemID == "service.custom.bahamut_anime" && mv.Summary != "Unlocked 🇹🇼 TW" {
				t.Fatalf("bahamut_anime EN summary = %q, want Unlocked 🇹🇼 TW", mv.Summary)
			}
		}
	}
}

func TestCatalogPreservesCustomProbeLabelENAndGroupWhenAvailabilityUnknown(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t, false)

	// Apply featured_unlock and add an admin-defined custom probe with explicit NameEN and Group.
	saved, _, err := env.ctrl.ApplyProbePresetPacks(ctx, "root", []string{"featured_unlock"}, false)
	if err != nil {
		t.Fatalf("ApplyProbePresetPacks: %v", err)
	}
	saved = append(saved, model.CustomProbe{
		ID:      "my_stream",
		Name:    "我的媒体",
		NameEN:  "My Streaming",
		Group:   "global",
		Enabled: true,
		URL:     "https://stream.example.com/",
		Full:    model.ProbeMatch{StatusCodes: []int{200}},
	})
	if _, err := env.ctrl.SaveCustomProbes(ctx, "root", saved); err != nil {
		t.Fatalf("SaveCustomProbes: %v", err)
	}

	// Register a remote backend (non-local/non-agent/non-miaospeed) so availability is unknown (known == false)
	// and Controller.Catalog exercises customProbeTestItem directly.
	if _, err := env.ctrl.RegisterBackend(ctx, "root", BackendInput{
		ID:      "remote-1",
		Name:    "Remote Backend",
		Kind:    model.BackendRemote,
		Address: "http://127.0.0.1:19991",
		State:   model.BackendOnline,
	}); err != nil {
		t.Fatalf("RegisterBackend: %v", err)
	}

	catalog, err := env.ctrl.Catalog(ctx, "root", "", []string{"remote-1"})
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	byID := make(map[string]model.TestItem, len(catalog.Items))
	for _, it := range catalog.Items {
		byID[it.ID] = it
	}

	for id, want := range map[string][2]string{
		"service.custom.perplexity":     {"Perplexity AI", "ai"},
		"service.custom.steam_currency": {"Steam Store Currency", "global"},
		"service.custom.bahamut_anime":  {"Bahamut Anime", "tw"},
		"service.custom.my_stream":      {"My Streaming", "global"},
	} {
		it, ok := byID[id]
		if !ok {
			t.Fatalf("remote catalog missing %q", id)
		}
		if it.LabelEN != want[0] || it.Group != want[1] {
			t.Fatalf("remote catalog %q = (LabelEN=%q, Group=%q), want (%q, %q)",
				id, it.LabelEN, it.Group, want[0], want[1])
		}
	}
}
