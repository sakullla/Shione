package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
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
	wantGroups := []string{"global", "ai", "hk", "tw", "jp", "kr", "na", "eu", "sea", "oa", "sa", "af", "sport"}
	if len(packs) != len(wantGroups) {
		t.Fatalf("pack count = %d, want %d", len(packs), len(wantGroups))
	}
	packByID := map[string]model.ProbePresetPack{}
	var allProbes []model.CustomProbe
	for _, pack := range packs {
		if pack.ID == "" || pack.Name == "" || len(pack.Probes) == 0 {
			t.Fatalf("incomplete pack: %+v", pack)
		}
		if _, dup := packByID[pack.ID]; dup {
			t.Fatalf("duplicate pack ID %q", pack.ID)
		}
		packByID[pack.ID] = pack
		allProbes = append(allProbes, pack.Probes...)
	}
	for _, groupID := range wantGroups {
		if _, ok := packByID[groupID]; !ok {
			t.Fatalf("missing RegionRestrictionCheck preset group %q", groupID)
		}
	}
	if err := model.ValidateCustomProbes(allProbes); err != nil {
		t.Fatalf("preset probes failed validation: %v", err)
	}
	t.Logf("validated %d preset packs with %d unique custom probes", len(packs), len(allProbes))
}
