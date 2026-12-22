package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

func TestFetchResultFinalURLAndNormalizedHeaders(t *testing.T) {
	var seenUA, seenLang string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenUA = r.Header.Get("User-Agent")
		seenLang = r.Header.Get("Accept-Language")
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/ott/sg/home", http.StatusFound)
			return
		}
		w.Header().Set("X-Region-Tag", "SG")
		w.Header().Add("Set-Cookie", "a=1")
		w.Header().Add("Set-Cookie", "b=2")
		_, _ = w.Write([]byte("final-body"))
	}))
	defer srv.Close()

	path := socksPath(t, newTestSocks5(t), false)
	prober := &serviceProbe{}
	res, err := prober.Fetch(context.Background(), path, FetchRequest{
		URL:      srv.URL + "/start",
		Timeout:  3 * time.Second,
		MaxBytes: DefaultServiceMaxBytes,
	})
	if err != nil {
		t.Fatalf("Fetch error = %v", err)
	}
	if !strings.HasSuffix(res.FinalURL, "/ott/sg/home") {
		t.Fatalf("FinalURL = %q, want /ott/sg/home", res.FinalURL)
	}
	if res.HeaderValue("x-region-tag") != "SG" {
		t.Fatalf("X-Region-Tag = %q, headers = %+v", res.HeaderValue("x-region-tag"), res.Header)
	}
	if !strings.Contains(res.HeaderValue("Set-Cookie"), "a=1") || !strings.Contains(res.HeaderValue("Set-Cookie"), "b=2") {
		t.Fatalf("Set-Cookie = %q", res.HeaderValue("Set-Cookie"))
	}
	if seenUA == "" || seenLang == "" {
		t.Fatalf("default headers missing: ua=%q lang=%q", seenUA, seenLang)
	}

	// No-redirect mode stops at 302 and exposes Location header.
	noFollow := false
	res2, err := prober.Fetch(context.Background(), path, FetchRequest{
		URL:             srv.URL + "/start",
		FollowRedirects: &noFollow,
		Timeout:         3 * time.Second,
	})
	if err != nil || res2.StatusCode != http.StatusFound || res2.HeaderValue("Location") != "/ott/sg/home" {
		t.Fatalf("no-redirect res = %+v err=%v", res2, err)
	}
}

func TestCustomProbeCatalogAndExecutionPriority(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/restricted-beats-full":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"country":"CN","blocked":true,"ok":true}`))
		case "/full":
			w.Header().Set("X-Country", "JP")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"ok":true,"isoCountryCode":"JP"}`))
		case "/partial":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"oversea":true,"isoCountryCode":"US"}`))
		case "/redirect-block":
			if r.URL.RawQuery == "final=1" {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`ok`))
				return
			}
			http.Redirect(w, r, "/unavailable?final=1", http.StatusFound)
		case "/rate-limit":
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer srv.Close()

	probes := []model.CustomProbe{
		{
			ID:           "abema",
			Name:         "Abema Custom",
			Enabled:      true,
			Order:        2,
			URL:          srv.URL + "/full",
			Method:       "GET",
			Restricted:   model.ProbeMatch{BodyRegex: `"blocked":true`},
			Full:         model.ProbeMatch{StatusCodes: []int{200}, BodyRegex: `"ok":true`},
			Partial:      model.ProbeMatch{StatusCodes: []int{200}, BodyRegex: `"oversea":true`},
			PartialLabel: "仅海外",
			RegionRegex:  `"isoCountryCode":"([A-Z]{2})"`,
			RegionSource: "body",
		},
		{
			ID:                 "redir_check",
			Name:               "Redirect Check",
			Enabled:            true,
			Order:              1,
			URL:                srv.URL + "/redirect-block",
			Method:             "GET",
			RestrictedURLRegex: `/unavailable`,
			Full:               model.ProbeMatch{StatusCodes: []int{200}},
		},
		{
			ID:      "disabled_probe",
			Name:    "Disabled",
			Enabled: false,
			URL:     srv.URL + "/full",
			Full:    model.ProbeMatch{StatusCodes: []int{200}},
		},
	}

	eng := New(Config{CustomProbes: probes}, nil)
	sel := eng.BuildSelection(nil)
	if !sel.IsSelected("service.custom.abema") || !sel.IsSelected("service.custom.redir_check") {
		t.Fatalf("enabled custom probes not selected: %+v", sel.Selected)
	}
	if sel.IsSelected("service.custom.disabled_probe") {
		t.Fatalf("disabled custom probe selected")
	}
	item, ok := sel.Item("service.custom.abema")
	if !ok || item.Category != CategoryService || item.Kind != model.MetricService || item.Unit != model.UnitText {
		t.Fatalf("custom item metadata = %+v ok=%v", item, ok)
	}

	path := socksPath(t, newTestSocks5(t), false)

	// Full unlock via Engine.RunNode
	got := eng.RunNode(context.Background(), path, Batch{Selected: []string{"service.custom.abema", "service.custom.redir_check"}})
	if len(got) != 2 {
		t.Fatalf("measurements = %d", len(got))
	}
	if got[0].Status != model.StatusSuccess || got[0].ServiceRegion != "JP" || got[0].Evidence != "http_probe_custom" {
		t.Fatalf("full custom probe = %+v", got[0])
	}
	if got[1].Status != model.StatusRestricted || got[1].Evidence != "http_probe_custom" {
		t.Fatalf("redirect restricted probe = %+v", got[1])
	}

	// Restricted takes priority over Full even when both match.
	pPriority := probes[0].Clone()
	pPriority.URL = srv.URL + "/restricted-beats-full"
	resPriority, err := TestCustomProbe(context.Background(), pPriority, path, nil)
	if err != nil {
		t.Fatalf("TestCustomProbe priority err = %v", err)
	}
	if resPriority.Status != model.StatusRestricted || resPriority.MatchedRule != "restricted" || resPriority.UnlockLevel != model.UnlockRestricted {
		t.Fatalf("priority result = %+v", resPriority)
	}

	// Partial match uses PartialLabel and extracts region.
	pPartial := probes[0].Clone()
	pPartial.URL = srv.URL + "/partial"
	resPartial, err := TestCustomProbe(context.Background(), pPartial, nil, nil) // direct mode (path == nil)
	if err != nil {
		t.Fatalf("TestCustomProbe partial err = %v", err)
	}
	if resPartial.Status != model.StatusPartial || resPartial.MatchedRule != "partial" || resPartial.Region != "US" || resPartial.Summary != "仅海外 🇺🇸 US" {
		t.Fatalf("partial result = %+v", resPartial)
	}

	// 429 rate limit
	pRate := probes[0].Clone()
	pRate.URL = srv.URL + "/rate-limit"
	resRate, err := TestCustomProbe(context.Background(), pRate, nil, nil)
	if err != nil || resRate.Status != model.StatusUnknown || resRate.MatchedRule != "rate_limit" || resRate.UnlockLevel != model.UnlockRateLimited {
		t.Fatalf("rate limit result = %+v err=%v", resRate, err)
	}

	// Invalid probe is rejected by TestCustomProbe.
	if _, err := TestCustomProbe(context.Background(), model.CustomProbe{ID: "BAD"}, nil, nil); err == nil {
		t.Fatal("invalid probe accepted by TestCustomProbe")
	}
}

func TestProbePresetPacksValidateAll13Groups(t *testing.T) {
	packs := ProbePresetPacks()
	wantGroups := []string{"featured_unlock", "global", "ai", "hk", "tw", "jp", "kr", "na", "eu", "sea", "oa", "sa", "af", "sport"}
	if len(packs) != len(wantGroups) {
		t.Fatalf("pack count = %d, want %d", len(packs), len(wantGroups))
	}
	packByID := map[string]model.ProbePresetPack{}
	canonicalByID := map[string]model.CustomProbe{}
	var canonicalProbes []model.CustomProbe
	for _, pack := range packs {
		if pack.ID == "" || pack.Name == "" || pack.NameEN == "" || len(pack.Probes) == 0 {
			t.Fatalf("incomplete pack: %+v", pack)
		}
		if _, dup := packByID[pack.ID]; dup {
			t.Fatalf("duplicate pack ID %q", pack.ID)
		}
		if err := model.ValidateCustomProbes(pack.Probes); err != nil {
			t.Fatalf("pack %q failed validation: %v", pack.ID, err)
		}
		packByID[pack.ID] = pack
		if pack.ID != "featured_unlock" {
			for _, p := range pack.Probes {
				canonicalByID[p.ID] = p.Normalized()
				canonicalProbes = append(canonicalProbes, p)
			}
		}
	}
	for _, groupID := range wantGroups {
		if _, ok := packByID[groupID]; !ok {
			t.Fatalf("missing RegionRestrictionCheck preset group %q", groupID)
		}
	}
	if err := model.ValidateCustomProbes(canonicalProbes); err != nil {
		t.Fatalf("canonical preset probes failed validation: %v", err)
	}
	// Every probe in featured_unlock must match its canonical group definition identically.
	for _, p := range packByID["featured_unlock"].Probes {
		canon, ok := canonicalByID[p.ID]
		if !ok {
			t.Fatalf("featured_unlock probe %q missing from canonical groups", p.ID)
		}
		if !reflect.DeepEqual(p.Normalized(), canon) {
			t.Fatalf("featured_unlock probe %q diverges from canonical group definition", p.ID)
		}
	}
	t.Logf("validated %d preset packs with %d unique custom probes", len(packs), len(canonicalProbes))
}

func TestProbePresetPacksEvaluationBranches(t *testing.T) {
	byID := map[string]model.CustomProbe{}
	for _, pack := range ProbePresetPacks() {
		for _, p := range pack.Probes {
			byID[p.ID] = p.Normalized()
		}
	}

	cases := []struct {
		name       string
		probeID    string
		res        FetchResult
		wantStatus model.MeasurementStatus
		wantRegion string
		wantLabel  string
	}{
		// 9 previously shadowed catch-all Restricted presets
		{"kktv_unlocked", "kktv", FetchResult{StatusCode: 200, Body: `{"country":"TW"}`}, model.StatusSuccess, "TW", ""},
		{"kktv_restricted", "kktv", FetchResult{StatusCode: 200, Body: `{"country":"US"}`}, model.StatusRestricted, "US", ""},
		{"linetv_tw_unlocked", "linetv_tw", FetchResult{StatusCode: 200, Body: `{"countryCode":228}`}, model.StatusSuccess, "", ""},
		{"linetv_tw_restricted", "linetv_tw", FetchResult{StatusCode: 200, Body: `{"countryCode":230}`}, model.StatusRestricted, "", ""},
		{"crunchyroll_unlocked", "crunchyroll", FetchResult{StatusCode: 200, Body: `{'code':'us'}`}, model.StatusSuccess, "US", ""},
		{"crunchyroll_restricted", "crunchyroll", FetchResult{StatusCode: 200, Body: `{'code':'jp'}`}, model.StatusRestricted, "JP", ""},
		{"cbc_gem_unlocked", "cbc_gem", FetchResult{StatusCode: 200, Body: `{"country":"CA"}`}, model.StatusSuccess, "CA", ""},
		{"cbc_gem_restricted", "cbc_gem", FetchResult{StatusCode: 200, Body: `{"country":"US"}`}, model.StatusRestricted, "US", ""},
		{"france_tv_unlocked", "france_tv", FetchResult{StatusCode: 200, Body: `{"country_code":"FR"}`}, model.StatusSuccess, "FR", ""},
		{"france_tv_restricted", "france_tv", FetchResult{StatusCode: 200, Body: `{"country_code":"DE"}`}, model.StatusRestricted, "DE", ""},
		{"bglobal_sea_unlocked", "bglobal_sea", FetchResult{StatusCode: 200, Body: `{"code":0}`}, model.StatusSuccess, "", ""},
		{"bglobal_sea_restricted", "bglobal_sea", FetchResult{StatusCode: 200, Body: `{"code":-10403}`}, model.StatusRestricted, "", ""},
		{"bglobal_th_unlocked", "bglobal_th", FetchResult{StatusCode: 200, Body: `{"code":0}`}, model.StatusSuccess, "", ""},
		{"bglobal_th_restricted", "bglobal_th", FetchResult{StatusCode: 200, Body: `{"code":10004}`}, model.StatusRestricted, "", ""},
		{"bglobal_id_unlocked", "bglobal_id", FetchResult{StatusCode: 200, Body: `{"code":0}`}, model.StatusSuccess, "", ""},
		{"bglobal_id_restricted", "bglobal_id", FetchResult{StatusCode: 200, Body: `{"code":-404}`}, model.StatusRestricted, "", ""},
		{"bglobal_vn_unlocked", "bglobal_vn", FetchResult{StatusCode: 200, Body: `{"code":0}`}, model.StatusSuccess, "", ""},
		{"bglobal_vn_restricted", "bglobal_vn", FetchResult{StatusCode: 200, Body: `{"code":-10403}`}, model.StatusRestricted, "", ""},

		// Partial reachability for tvb_anywhere & iqiyi_intl & abema_tv
		{"tvb_anywhere_full", "tvb_anywhere", FetchResult{StatusCode: 200, Body: `{"country":"US","allow_in_this_country":true}`}, model.StatusSuccess, "US", ""},
		{"tvb_anywhere_partial_hk", "tvb_anywhere", FetchResult{StatusCode: 200, Body: `{"country":"HK","allow_in_this_country":false}`}, model.StatusPartial, "HK", "MyTVSuper"},
		{"tvb_anywhere_restricted", "tvb_anywhere", FetchResult{StatusCode: 200, Body: `{"country":"CN","allow_in_this_country":false}`}, model.StatusRestricted, "CN", ""},
		{"iqiyi_full_tw", "iqiyi_intl", FetchResult{StatusCode: 200, Header: map[string]string{"Set-Cookie": "mod=tw; path=/", "X-Custom-Client-Ip": "1.2.3.4:tw"}}, model.StatusSuccess, "TW", ""},
		{"iqiyi_partial_cn", "iqiyi_intl", FetchResult{StatusCode: 200, Header: map[string]string{"Set-Cookie": "mod=cn; path=/", "X-Custom-Client-Ip": "1.2.3.4:cn"}}, model.StatusPartial, "CN", "仅大陆"},
		{"iqiyi_restricted_intl", "iqiyi_intl", FetchResult{StatusCode: 200, Header: map[string]string{"Set-Cookie": "mod=intl; path=/", "X-Custom-Client-Ip": "1.2.3.4:jp"}}, model.StatusRestricted, "JP", ""},
		{"abema_full_jp", "abema_tv", FetchResult{StatusCode: 200, Body: `{"isoCountryCode":"JP"}`}, model.StatusSuccess, "JP", ""},
		{"abema_partial_us", "abema_tv", FetchResult{StatusCode: 200, Body: `{"isoCountryCode":"US"}`}, model.StatusPartial, "US", "仅海外"},

		// 7 redirect + status/body OR presets
		{"hulu_jp_redirect_restrict", "hulu_jp", FetchResult{StatusCode: 200, FinalURL: "https://id.hulu.jp/restrict/geo"}, model.StatusRestricted, "", ""},
		{"hulu_jp_403", "hulu_jp", FetchResult{StatusCode: 403, FinalURL: "https://id.hulu.jp/"}, model.StatusRestricted, "", ""},
		{"hulu_jp_unlocked", "hulu_jp", FetchResult{StatusCode: 200, FinalURL: "https://id.hulu.jp/login"}, model.StatusSuccess, "", ""},
		{"paramount_redirect_intl", "paramount_plus", FetchResult{StatusCode: 200, FinalURL: "https://www.paramountplus.com/intl/"}, model.StatusRestricted, "", ""},
		{"paramount_403", "paramount_plus", FetchResult{StatusCode: 403, FinalURL: "https://www.paramountplus.com/"}, model.StatusRestricted, "", ""},
		{"paramount_unlocked_us", "paramount_plus", FetchResult{StatusCode: 200, FinalURL: "https://www.paramountplus.com/us/"}, model.StatusSuccess, "US", ""},
		{"coupang_redirect_not_avail", "coupang_play", FetchResult{StatusCode: 200, FinalURL: "https://www.coupangplay.com/not-available"}, model.StatusRestricted, "", ""},
		{"coupang_unlocked", "coupang_play", FetchResult{StatusCode: 200, FinalURL: "https://www.coupangplay.com/home"}, model.StatusSuccess, "", ""},
		{"showmax_redirect_unavail", "showmax", FetchResult{StatusCode: 200, FinalURL: "https://www.showmax.com/unavailable", Body: "<html>Showmax</html>"}, model.StatusRestricted, "", ""},
		{"showmax_body_unavail", "showmax", FetchResult{StatusCode: 200, FinalURL: "https://www.showmax.com/", Body: "Showmax is not available in your country"}, model.StatusRestricted, "", ""},
		{"showmax_unlocked", "showmax", FetchResult{StatusCode: 200, FinalURL: "https://www.showmax.com/", Body: "<html>Welcome to Showmax</html>"}, model.StatusSuccess, "", ""},
		{"hbo_max_redirect_unavail", "hbo_max", FetchResult{StatusCode: 200, FinalURL: "https://www.hbomax.com/geo-availability", Body: "<html>hbomax</html>"}, model.StatusRestricted, "", ""},
		{"hbo_max_unlocked", "hbo_max", FetchResult{StatusCode: 200, FinalURL: "https://www.hbomax.com/us/en", Body: `{"url":"/us/en"}`}, model.StatusSuccess, "US", ""},
		{"claude_web_redirect_unavail", "claude_web", FetchResult{StatusCode: 200, FinalURL: "https://claude.ai/app-unavailable-in-region", Body: "<html>Claude</html>"}, model.StatusRestricted, "", ""},
		{"claude_web_unlocked", "claude_web", FetchResult{StatusCode: 200, FinalURL: "https://claude.ai/login", Body: "<html>Claude</html>"}, model.StatusSuccess, "", ""},
		{"copilot_chat_redirect_cn", "copilot_chat", FetchResult{StatusCode: 200, FinalURL: "https://cn.bing.com/", Body: `{"result":{"value":"Success"}}`}, model.StatusRestricted, "", ""},
		{"copilot_chat_unlocked", "copilot_chat", FetchResult{StatusCode: 200, FinalURL: "https://copilot.microsoft.com/turing/conversation/chats", Body: `{"result":{"value":"Success"}}`}, model.StatusSuccess, "", ""},

		// Additional checks: mytvsuper, espn_plus, fubo_tv
		{"mytvsuper_unlocked", "mytvsuper", FetchResult{StatusCode: 200, Body: `{"region":1}`}, model.StatusSuccess, "", ""},
		{"mytvsuper_restricted_10", "mytvsuper", FetchResult{StatusCode: 200, Body: `{"region":10}`}, model.StatusRestricted, "", ""},
		{"espn_plus_restricted", "espn_plus", FetchResult{StatusCode: 400, Body: `{"error":"forbidden-location"}`}, model.StatusRestricted, "", ""},
		{"espn_plus_unlocked", "espn_plus", FetchResult{StatusCode: 400, Body: `{"error":"invalid_grant"}`}, model.StatusSuccess, "", ""},
		{"fubo_tv_restricted_200", "fubo_tv", FetchResult{StatusCode: 200, Body: `{"message":"Forbidden IP"}`}, model.StatusRestricted, "", ""},
		{"fubo_tv_unlocked", "fubo_tv", FetchResult{StatusCode: 200, Body: `{"sections":[]}`}, model.StatusSuccess, "", ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probe, ok := byID[tc.probeID]
			if !ok {
				t.Fatalf("preset probe %q not found", tc.probeID)
			}
			c, matched := evaluateCustomProbe(probe, tc.res)
			if c.status != tc.wantStatus {
				t.Fatalf("%s: status=%s (matched=%s), want %s", tc.probeID, c.status, matched, tc.wantStatus)
			}
			if tc.wantRegion != "" && c.region != tc.wantRegion {
				t.Fatalf("%s: region=%q, want %q", tc.probeID, c.region, tc.wantRegion)
			}
			if tc.wantLabel != "" && c.partialLabel != tc.wantLabel {
				t.Fatalf("%s: partialLabel=%q, want %q", tc.probeID, c.partialLabel, tc.wantLabel)
			}
		})
	}
}

func TestRunCustomProbeRespectsConfiguredTimeoutOver8Seconds(t *testing.T) {
	var seenTimeout time.Duration
	prober := &fakeProber{handler: func(req FetchRequest) (FetchResult, error) {
		seenTimeout = req.Timeout
		return FetchResult{StatusCode: 200, Body: `{"ok":true}`}, nil
	}}

	// Case 1: CustomProbe with TimeoutSeconds=18 must NOT be clamped to 8s/SingleTimeout(5s).
	slowProbe := model.CustomProbe{
		ID:             "slow_probe",
		Name:           "Slow Probe",
		Enabled:        true,
		URL:            "https://slow.example/check",
		TimeoutSeconds: 18,
		Full:           model.ProbeMatch{StatusCodes: []int{200}},
	}
	eng := New(Config{
		CustomProbes:  []model.CustomProbe{slowProbe},
		SingleTimeout: 5 * time.Second,
		Timeout:       90 * time.Second,
		Prober:        prober,
	}, nil)
	m := runOne(t, eng, socksPath(t, newTestSocks5(t), false), slowProbe.ItemID())
	if m.Status != model.StatusSuccess {
		t.Fatalf("slow probe status = %s (%s)", m.Status, m.Message)
	}
	if seenTimeout != 18*time.Second {
		t.Fatalf("slow probe timeout = %s, want 18s", seenTimeout)
	}

	// Case 2: Bounded by Config.Timeout when item deadline is shorter than probe.TimeoutSeconds.
	seenTimeout = 0
	engBounded := New(Config{
		CustomProbes:  []model.CustomProbe{slowProbe},
		SingleTimeout: 5 * time.Second,
		Timeout:       12 * time.Second,
		Prober:        prober,
	}, nil)
	m = runOne(t, engBounded, socksPath(t, newTestSocks5(t), false), slowProbe.ItemID())
	if m.Status != model.StatusSuccess || seenTimeout != 12*time.Second {
		t.Fatalf("bounded timeout = %s (status=%s), want 12s", seenTimeout, m.Status)
	}

	// Case 3: Unset TimeoutSeconds (0) falls back to engine.serviceTimeout().
	seenTimeout = 0
	unsetProbe := slowProbe.Clone()
	unsetProbe.ID = "unset_probe"
	unsetProbe.TimeoutSeconds = 0
	engShort := New(Config{
		CustomProbes:  []model.CustomProbe{unsetProbe},
		SingleTimeout: 150 * time.Millisecond,
		Prober:        prober,
	}, nil)
	m = runOne(t, engShort, socksPath(t, newTestSocks5(t), false), unsetProbe.ItemID())
	if m.Status != model.StatusSuccess || seenTimeout != 150*time.Millisecond {
		t.Fatalf("unset timeout = %s (status=%s), want 150ms", seenTimeout, m.Status)
	}
}
