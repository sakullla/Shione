package engine

import (
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/model"
)

func hasCJK(s string) bool {
	for _, r := range s {
		if (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) || (r >= 0x3000 && r <= 0x303F) || (r >= 0xFF00 && r <= 0xFFEF) {
			return true
		}
	}
	return false
}

func TestFeaturedUnlockPackAndMetadataCompleteness(t *testing.T) {
	packs := ProbePresetPacks()
	if len(packs) != 14 {
		t.Fatalf("len(ProbePresetPacks()) = %d, want 14", len(packs))
	}
	featured := packs[0]
	if featured.ID != "featured_unlock" || !featured.Recommended {
		t.Fatalf("first pack = %+v, want recommended featured_unlock", featured)
	}
	wantFeatured := []string{
		"google_gemini",
		"perplexity",
		"sora",
		"prime_video",
		"hbo_max",
		"bahamut_anime",
		"abema_tv",
		"steam_currency",
	}
	gotFeatured := make(map[string]model.CustomProbe, len(featured.Probes))
	for _, p := range featured.Probes {
		gotFeatured[p.ID] = p.Normalized()
	}
	for _, id := range wantFeatured {
		if _, ok := gotFeatured[id]; !ok {
			t.Fatalf("featured_unlock missing expected probe %q", id)
		}
	}

	// Verify every pack and every probe has clean English metadata and canonical Group,
	// and featured_unlock probes match their canonical group definitions identically.
	canonical := map[string]model.CustomProbe{}
	for _, pack := range packs {
		if strings.TrimSpace(pack.NameEN) == "" || hasCJK(pack.NameEN) {
			t.Fatalf("pack %q has invalid NameEN: %q", pack.ID, pack.NameEN)
		}
		for _, p := range pack.Probes {
			if strings.TrimSpace(p.NameEN) == "" || hasCJK(p.NameEN) {
				t.Fatalf("probe %q in pack %q has invalid NameEN: %q", p.ID, pack.ID, p.NameEN)
			}
			if strings.TrimSpace(p.Group) == "" {
				t.Fatalf("probe %q in pack %q has empty Group", p.ID, pack.ID)
			}
			if pack.ID != "featured_unlock" {
				if p.Group != pack.ID {
					t.Fatalf("probe %q group = %q, want pack id %q", p.ID, p.Group, pack.ID)
				}
				canonical[p.ID] = p.Normalized()
			}
		}
	}
	for id, fp := range gotFeatured {
		cp, ok := canonical[id]
		if !ok {
			t.Fatalf("featured probe %q not found in canonical packs", id)
		}
		if !reflect.DeepEqual(fp, cp) {
			t.Fatalf("featured probe %q does not match canonical definition", id)
		}
	}
}

func TestUpgradedHighFrequencyUnlockProbes(t *testing.T) {
	byID := map[string]model.CustomProbe{}
	for _, pack := range ProbePresetPacks() {
		for _, p := range pack.Probes {
			byID[p.ID] = p.Normalized()
		}
	}

	// Verify browser/API headers on upgraded probes.
	if len(byID["prime_video"].Headers) == 0 {
		t.Fatalf("prime_video should include browser navigation headers")
	}
	if byID["sora"].EffectiveMethod() != "GET" || !byID["sora"].ShouldFollowRedirects() {
		t.Fatalf("sora should use GET with redirect following, got method=%s follow=%v",
			byID["sora"].EffectiveMethod(), byID["sora"].ShouldFollowRedirects())
	}
	if !strings.Contains(byID["hbo_max"].URL, "max.com") {
		t.Fatalf("hbo_max URL = %q, want max.com", byID["hbo_max"].URL)
	}
	if byID["bahamut_anime"].RegionRegex == "" || byID["bahamut_anime"].EffectiveRegionSource() != "url" {
		t.Fatalf("bahamut_anime missing TW region extraction: %+v", byID["bahamut_anime"])
	}
	if re := regexp.MustCompile(byID["steam_currency"].RegionRegex); re.NumSubexp() != 1 {
		t.Fatalf("steam_currency RegionRegex NumSubexp = %d, want 1", re.NumSubexp())
	}

	cases := []struct {
		name        string
		probeID     string
		res         FetchResult
		wantStatus  model.MeasurementStatus
		wantMatched string
		wantRegion  string
		wantLabel   string
	}{
		// Perplexity AI (new)
		{
			name:        "perplexity_us_unlocked",
			probeID:     "perplexity",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://www.perplexity.ai/cdn-cgi/trace", Body: "fl=1\nh=www.perplexity.ai\nloc=US\n"},
			wantStatus:  model.StatusSuccess,
			wantMatched: "full",
			wantRegion:  "US",
		},
		{
			name:        "perplexity_hk_restricted",
			probeID:     "perplexity",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://www.perplexity.ai/cdn-cgi/trace", Body: "fl=1\nh=www.perplexity.ai\nloc=HK\n"},
			wantStatus:  model.StatusRestricted,
			wantMatched: "restricted",
			wantRegion:  "HK",
		},
		{
			name:        "perplexity_cf_challenge",
			probeID:     "perplexity",
			res:         FetchResult{StatusCode: 403, FinalURL: "https://www.perplexity.ai/cdn-cgi/trace", Header: map[string]string{"Cf-Mitigated": "challenge"}, Body: "Just a moment..."},
			wantStatus:  model.StatusUnknown,
			wantMatched: "challenge",
		},
		{
			name:        "perplexity_rate_limited",
			probeID:     "perplexity",
			res:         FetchResult{StatusCode: 429, FinalURL: "https://www.perplexity.ai/cdn-cgi/trace", Body: "Too Many Requests"},
			wantStatus:  model.StatusUnknown,
			wantMatched: "rate_limit",
		},
		{
			name:        "perplexity_trace_tor_t1_not_full",
			probeID:     "perplexity",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://www.perplexity.ai/cdn-cgi/trace", Body: "fl=1\nh=www.perplexity.ai\nloc=T1\n"},
			wantStatus:  model.StatusUnknown,
			wantMatched: "none",
			wantRegion:  "",
		},
		{
			name:        "perplexity_trace_unknown_xx_not_full_or_region",
			probeID:     "perplexity",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://www.perplexity.ai/cdn-cgi/trace", Body: "fl=1\nh=www.perplexity.ai\nloc=XX\n"},
			wantStatus:  model.StatusUnknown,
			wantMatched: "none",
			wantRegion:  "",
		},
		{
			name:        "perplexity_200_waf_interstitial_not_full",
			probeID:     "perplexity",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://www.perplexity.ai/cdn-cgi/trace", Body: "<html><title>Security Check</title><p>Checking access to www.perplexity.ai</p></html>"},
			wantStatus:  model.StatusUnknown,
			wantMatched: "none",
			wantRegion:  "",
		},
		{
			name:        "perplexity_curly_apostrophe_restricted",
			probeID:     "perplexity",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://www.perplexity.ai/", Body: "Perplexity isn’t available in your country yet."},
			wantStatus:  model.StatusRestricted,
			wantMatched: "restricted",
		},

		// Google Gemini (upgraded with restricted region detection)
		{
			name:        "gemini_us_unlocked",
			probeID:     "google_gemini",
			res:         FetchResult{StatusCode: 200, Body: `[["wrb.fr","K4WWud","[[\"San Jose, California, United States\",\"SWML_DESCRIPTION_FROM_YOUR_INTERNET_ADDRESS\"]]"]]`},
			wantStatus:  model.StatusSuccess,
			wantMatched: "full",
			wantRegion:  "US",
		},
		{
			name:        "gemini_hk_restricted",
			probeID:     "google_gemini",
			res:         FetchResult{StatusCode: 200, Body: `[["wrb.fr","K4WWud","[[\"Hong Kong\",\"SWML_DESCRIPTION_FROM_YOUR_INTERNET_ADDRESS\"]]"]]`},
			wantStatus:  model.StatusRestricted,
			wantMatched: "restricted",
			wantRegion:  "HK",
		},
		{
			name:        "gemini_hk_sar_china_restricted",
			probeID:     "google_gemini",
			res:         FetchResult{StatusCode: 200, Body: `[["wrb.fr","K4WWud","[[\"Hong Kong SAR China\",\"SWML_DESCRIPTION_FROM_YOUR_INTERNET_ADDRESS\"]]"]]`},
			wantStatus:  model.StatusRestricted,
			wantMatched: "restricted",
			wantRegion:  "HK",
		},
		{
			name:        "gemini_macao_sar_china_restricted",
			probeID:     "google_gemini",
			res:         FetchResult{StatusCode: 200, Body: `[["wrb.fr","K4WWud","[[\"Macao SAR China\",\"SWML_DESCRIPTION_FROM_YOUR_INTERNET_ADDRESS\"]]"]]`},
			wantStatus:  model.StatusRestricted,
			wantMatched: "restricted",
			wantRegion:  "MO",
		},
		{
			name:        "gemini_cn_city_restricted",
			probeID:     "google_gemini",
			res:         FetchResult{StatusCode: 200, Body: `[["wrb.fr","K4WWud","[[\"Beijing, China\",\"SWML_DESCRIPTION_FROM_YOUR_INTERNET_ADDRESS\"]]"]]`},
			wantStatus:  model.StatusRestricted,
			wantMatched: "restricted",
			wantRegion:  "CN",
		},

		// OpenAI Sora (upgraded GET + redirect destination + region restriction)
		{
			name:        "sora_unlocked_explore",
			probeID:     "sora",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://sora.chatgpt.com/explore", Body: `<html><title>Sora by OpenAI</title></html>`},
			wantStatus:  model.StatusSuccess,
			wantMatched: "full",
		},
		{
			name:        "sora_redirect_not_available",
			probeID:     "sora",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://sora.chatgpt.com/not-available", Body: `<html>Sora</html>`},
			wantStatus:  model.StatusRestricted,
			wantMatched: "restricted",
		},
		{
			name:        "sora_body_unsupported_country",
			probeID:     "sora",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://sora.chatgpt.com/", Body: `Sorry, Sora is not available in your country yet.`},
			wantStatus:  model.StatusRestricted,
			wantMatched: "restricted",
		},
		{
			name:        "sora_body_isnt_available_country",
			probeID:     "sora",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://sora.chatgpt.com/", Body: `<html><title>Sora</title><p>Sora isn't available in your country</p></html>`},
			wantStatus:  model.StatusRestricted,
			wantMatched: "restricted",
		},
		{
			name:        "sora_body_curly_apostrophe_and_not_yet_available",
			probeID:     "sora",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://sora.chatgpt.com/", Body: `<html><title>Sora</title><p>Sora isn’t yet available in your region</p></html>`},
			wantStatus:  model.StatusRestricted,
			wantMatched: "restricted",
		},
		{
			name:        "sora_body_html_entity_apostrophe",
			probeID:     "sora",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://sora.chatgpt.com/", Body: `<html><title>Sora</title><p>Sora isn&#x27;t available in your country</p></html>`},
			wantStatus:  model.StatusRestricted,
			wantMatched: "restricted",
		},
		{
			name:        "sora_200_waf_interstitial_not_full",
			probeID:     "sora",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://sora.chatgpt.com/", Body: `<html><title>Just a moment...</title><p>Checking if sora.com connection is secure</p></html>`},
			wantStatus:  model.StatusUnknown,
			wantMatched: "none",
		},
		{
			name:        "sora_cf_challenge_not_restricted_or_full",
			probeID:     "sora",
			res:         FetchResult{StatusCode: 403, FinalURL: "https://sora.com/", Header: map[string]string{"Cf-Mitigated": "challenge"}, Body: `Just a moment...`},
			wantStatus:  model.StatusUnknown,
			wantMatched: "challenge",
		},
		{
			name:        "sora_unrelated_redirect_not_false_full",
			probeID:     "sora",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://captive.example.invalid/login", Body: `Welcome`},
			wantStatus:  model.StatusUnknown,
			wantMatched: "none",
		},

		// Amazon Prime Video
		{
			name:        "prime_video_jp_unlocked",
			probeID:     "prime_video",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://www.primevideo.com/", Body: `{"currentTerritory":"JP"}`},
			wantStatus:  model.StatusSuccess,
			wantMatched: "full",
			wantRegion:  "JP",
		},
		{
			name:        "prime_video_proxy_blocked",
			probeID:     "prime_video",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://www.primevideo.com/", Body: `Your device is connected to the Internet using a VPN or proxy service.`},
			wantStatus:  model.StatusRestricted,
			wantMatched: "restricted",
		},
		{
			name:        "prime_video_location_blocked_json",
			probeID:     "prime_video",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://www.primevideo.com/", Body: `{"isLocationBlocked":true,"currentTerritory":"US"}`},
			wantStatus:  model.StatusRestricted,
			wantMatched: "restricted",
			wantRegion:  "US",
		},

		// Max (HBO Max)
		{
			name:        "max_com_us_unlocked",
			probeID:     "hbo_max",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://www.max.com/us/en", Body: `<html><link rel="canonical" href="https://www.max.com/us/en"></html>`},
			wantStatus:  model.StatusSuccess,
			wantMatched: "full",
			wantRegion:  "US",
		},
		{
			name:        "max_com_not_available_body",
			probeID:     "hbo_max",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://www.max.com/", Body: `Max isn't available in your region yet.`},
			wantStatus:  model.StatusRestricted,
			wantMatched: "restricted",
		},
		{
			name:        "max_com_curly_apostrophe_with_canonical",
			probeID:     "hbo_max",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://www.max.com/", Body: `<html><link rel="canonical" href="https://www.max.com/"><p>Max isn’t available in your region yet</p></html>`},
			wantStatus:  model.StatusRestricted,
			wantMatched: "restricted",
		},
		{
			name:        "max_com_html_entity_and_not_yet_available",
			probeID:     "hbo_max",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://www.max.com/", Body: `<html><link rel="canonical" href="https://www.max.com/"><p>Max is not yet available in your country</p></html>`},
			wantStatus:  model.StatusRestricted,
			wantMatched: "restricted",
		},
		{
			name:        "max_com_200_waf_interstitial_not_full",
			probeID:     "hbo_max",
			res:         FetchResult{StatusCode: 200, FinalURL: "https://www.max.com/", Body: `<html><title>Access Verification</title><link rel="canonical" href="https://www.max.com/">hbomax</html>`},
			wantStatus:  model.StatusUnknown,
			wantMatched: "none",
		},

		// Bahamut Anime (TW region on full unlock, no misleading TW region on restricted/challenge)
		{
			name:        "bahamut_unlocked_tw_region",
			probeID:     "bahamut_anime",
			res:         FetchResult{StatusCode: 200, FinalURL: byID["bahamut_anime"].URL, Body: `{"animeSn":38832,"device":"shioneprobe"}`},
			wantStatus:  model.StatusSuccess,
			wantMatched: "full",
			wantRegion:  "TW",
		},
		{
			name:        "bahamut_unlocked_empty_final_url_fallback",
			probeID:     "bahamut_anime",
			res:         FetchResult{StatusCode: 200, Body: `{"animeSn":38832}`},
			wantStatus:  model.StatusSuccess,
			wantMatched: "full",
			wantRegion:  "TW",
		},
		{
			name:        "bahamut_restricted_no_false_tw_region",
			probeID:     "bahamut_anime",
			res:         FetchResult{StatusCode: 200, FinalURL: byID["bahamut_anime"].URL, Body: `{"error":{"code":1001,"message":"此影片僅限台灣地區觀看"}}`},
			wantStatus:  model.StatusRestricted,
			wantMatched: "restricted",
			wantRegion:  "",
		},

		// AbemaTV
		{
			name:        "abema_jp_full",
			probeID:     "abema_tv",
			res:         FetchResult{StatusCode: 200, Body: `{"isoCountryCode":"JP"}`},
			wantStatus:  model.StatusSuccess,
			wantMatched: "full",
			wantRegion:  "JP",
		},
		{
			name:        "abema_overseas_partial",
			probeID:     "abema_tv",
			res:         FetchResult{StatusCode: 200, Body: `{"isoCountryCode":"SG"}`},
			wantStatus:  model.StatusPartial,
			wantMatched: "partial",
			wantRegion:  "SG",
			wantLabel:   "仅海外",
		},
		{
			name:        "abema_451_restricted",
			probeID:     "abema_tv",
			res:         FetchResult{StatusCode: 451, Body: `Unavailable For Legal Reasons`},
			wantStatus:  model.StatusRestricted,
			wantMatched: "restricted",
		},

		// Steam Store Currency
		{
			name:        "steam_json_jpy",
			probeID:     "steam_currency",
			res:         FetchResult{StatusCode: 200, Body: `{"offers":{"priceCurrency":"JPY","price":"1980"}}`},
			wantStatus:  model.StatusSuccess,
			wantMatched: "full",
			wantRegion:  "JPY",
		},
		{
			name:        "steam_meta_eur",
			probeID:     "steam_currency",
			res:         FetchResult{StatusCode: 200, Body: `<meta itemprop="priceCurrency" content="EUR">`},
			wantStatus:  model.StatusSuccess,
			wantMatched: "full",
			wantRegion:  "EUR",
		},
		{
			name:        "steam_451_restricted",
			probeID:     "steam_currency",
			res:         FetchResult{StatusCode: 451, Body: `Region blocked`},
			wantStatus:  model.StatusRestricted,
			wantMatched: "restricted",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probe, ok := byID[tc.probeID]
			if !ok {
				t.Fatalf("probe %q not found", tc.probeID)
			}
			c, matched := evaluateCustomProbe(probe, tc.res)
			if c.status != tc.wantStatus || matched != tc.wantMatched {
				t.Fatalf("%s: got status=%s matched=%q, want status=%s matched=%q",
					tc.probeID, c.status, matched, tc.wantStatus, tc.wantMatched)
			}
			if c.region != tc.wantRegion {
				t.Fatalf("%s: region = %q, want %q", tc.probeID, c.region, tc.wantRegion)
			}
			if tc.wantLabel != "" && c.partialLabel != tc.wantLabel {
				t.Fatalf("%s: partialLabel = %q, want %q", tc.probeID, c.partialLabel, tc.wantLabel)
			}
		})
	}

	// Verify Steam currency conclusion produces friendly ZH text and CJK-free EN summary.
	steamProbe := byID["steam_currency"]
	c, _ := evaluateCustomProbe(steamProbe, FetchResult{StatusCode: 200, Body: `{"priceCurrency":"TWD"}`})
	m := recordConclusion(model.Measurement{ItemID: steamProbe.ItemID(), Kind: model.MetricService, Unit: model.UnitText}, c)
	if m.RegionSource != "商店货币" || !strings.Contains(m.Text, "🇹🇼 台湾 (TWD)") {
		t.Fatalf("steam recordConclusion text=%q source=%q", m.Text, m.RegionSource)
	}
	if got := m.UnlockSummaryLang(model.ReportLangEN); got != "Unlocked 🇹🇼 TWD" || hasCJK(got) {
		t.Fatalf("steam UnlockSummaryLang(en) = %q", got)
	}
}

func TestNativeCatalogKeeps12ServicesAndExposesMetadata(t *testing.T) {
	specs := StaticSpecs()
	wantNativeServices := map[string]string{
		ServiceYouTube:  "global",
		ServiceDisney:   "global",
		ServiceChatGPT:  "ai",
		ServiceOpenAI:   "ai",
		ServiceNetflix:  "global",
		ServiceTikTok:   "global",
		ServiceWiki:     "global",
		ServiceClaude:   "ai",
		ServiceBilibili: "asia",
		ServiceCopilot:  "ai",
		ServiceSpotify:  "global",
		ServiceViu:      "asia",
	}
	foundServices := 0
	for _, s := range specs {
		if strings.TrimSpace(s.TestItem.LabelEN) == "" || hasCJK(s.TestItem.LabelEN) {
			t.Fatalf("native item %q has invalid LabelEN: %q", s.TestItem.ID, s.TestItem.LabelEN)
		}
		if s.TestItem.Category == CategoryService {
			foundServices++
			wantGroup, ok := wantNativeServices[s.TestItem.ID]
			if !ok {
				t.Fatalf("unexpected native service ID %q", s.TestItem.ID)
			}
			if s.TestItem.Group != wantGroup {
				t.Fatalf("native service %q group = %q, want %q", s.TestItem.ID, s.TestItem.Group, wantGroup)
			}
		}
	}
	if foundServices != 12 {
		t.Fatalf("native service count = %d, want 12", foundServices)
	}

	// Custom probes propagate NameEN -> LabelEN and Group -> Group into Engine catalog.
	eng := New(Config{CustomProbes: []model.CustomProbe{presetPerplexity()}}, nil)
	sel := eng.BuildSelection(nil)
	item, ok := sel.Item("service.custom.perplexity")
	if !ok {
		t.Fatalf("perplexity missing from Engine selection")
	}
	if item.LabelEN != "Perplexity AI" || item.Group != "ai" {
		t.Fatalf("custom item metadata = %+v, want LabelEN=Perplexity AI Group=ai", item)
	}
}
