package engine

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

type serviceBranch struct {
	name       string
	handler    http.HandlerFunc
	want       model.MeasurementStatus
	wantRegion string
}

var serviceBranches = map[string][]serviceBranch{
	ServiceYouTube: {
		{"unlocked", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`<html>"INNERTUBE_CONTEXT_GL":"JP","purchaseButtonOverride":{}</html>`))
		}, model.StatusSuccess, "JP"},
		{"restricted_cn", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`<html>redirect to www.google.cn</html>`))
		}, model.StatusRestricted, "CN"},
		{"restricted_msg", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`<html>YouTube Premium is not available in your country "countryCode":"RU"</html>`))
		}, model.StatusRestricted, "RU"},
		{"rate_limited", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
		}, model.StatusUnknown, ""},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}, model.StatusUnknown, ""},
	},
	ServiceDisney: {
		{"unlocked", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"inServiceArea":true,"country":"US"}`))
		}, model.StatusSuccess, "US"},
		{"restricted_json", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"inServiceArea":false,"country":"CA"}`))
		}, model.StatusRestricted, "CA"},
		{"restricted_redirect", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/unavailable" {
				_, _ = w.Write([]byte(`<html>Sorry, Disney+ is not available in your region.</html>`))
				return
			}
			http.Redirect(w, r, "/unavailable", http.StatusFound)
		}, model.StatusRestricted, ""},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"something":"else"}`))
		}, model.StatusUnknown, ""},
	},
	ServiceChatGPT: {
		{"unlocked_trace", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("fl=123\nh=chatgpt.com\nloc=US\n"))
		}, model.StatusSuccess, "US"},
		{"restricted_trace", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("fl=123\nh=chatgpt.com\nloc=HK\n"))
		}, model.StatusRestricted, "HK"},
		{"restricted_body", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":"unsupported_country_region_territory"}}`))
		}, model.StatusRestricted, ""},
		{"web_only_partial", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"cf_details":"(1)"}`))
		}, model.StatusPartial, ""},
		{"cf_challenge", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cf-Mitigated", "challenge")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`<html>Just a moment...</html>`))
		}, model.StatusUnknown, ""},
	},
	ServiceOpenAI: {
		{"unlocked_401", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"invalid_api_key","message":"missing bearer"}}`))
		}, model.StatusSuccess, ""},
		{"restricted", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"code":"unsupported_country_region_territory"}}`))
		}, model.StatusRestricted, ""},
		{"cf_blocked", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`<html>Attention Required! Cloudflare</html>`))
		}, model.StatusUnknown, ""},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}, model.StatusUnknown, ""},
	},
	ServiceNetflix: {
		{"unlocked_full", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`<html><meta property="og:video" content="1">netflix.reactContext={"models":{"geo":{"data":{"requestCountry":{"id":"US"}}}}}</html>`))
		}, model.StatusSuccess, "US"},
		{"originals_only", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/title/80018499" {
				_, _ = w.Write([]byte(`<html>netflix "countryCode":"JP"</html>`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
		}, model.StatusPartial, "JP"},
		{"restricted_all_403", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}, model.StatusRestricted, ""},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`<html>no signals</html>`))
		}, model.StatusUnknown, ""},
	},
	ServiceTikTok: {
		{"unlocked_cookie", func(w http.ResponseWriter, r *http.Request) {
			http.SetCookie(w, &http.Cookie{Name: "TTRegionCode", Value: "US"})
			_, _ = w.Write([]byte(`ok`))
		}, model.StatusSuccess, "US"},
		{"restricted_cn", func(w http.ResponseWriter, r *http.Request) {
			http.SetCookie(w, &http.Cookie{Name: "TTRegionCode", Value: "CN"})
			_, _ = w.Write([]byte(`ok`))
		}, model.StatusRestricted, "CN"},
		{"restricted_about_redirect", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/about" {
				_, _ = w.Write([]byte(`<html>TikTok About</html>`))
				return
			}
			http.Redirect(w, r, "/about", http.StatusFound)
		}, model.StatusRestricted, ""},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`ok`))
		}, model.StatusUnknown, ""},
	},
	ServiceWiki: {
		{"article", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"query":{"pages":{"9228":{"pageid":9228,"title":"Earth","extract":"Earth is the third planet from the Sun and orbits the Sun once a year."}}}}`))
		}, model.StatusSuccess, ""},
		{"insufficient_evidence", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Cache", "cp5009 int")
			_, _ = w.Write([]byte("wiki"))
		}, model.StatusUnknown, ""},
		{"denied", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}, model.StatusUnknown, ""},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}, model.StatusUnknown, ""},
	},
	ServiceClaude: {
		{"unlocked", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`<html><title>Claude</title></html>`))
		}, model.StatusSuccess, ""},
		{"restricted_body", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`not available in your region`))
		}, model.StatusRestricted, ""},
		{"restricted_redirect", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/app-unavailable-in-region" {
				_, _ = w.Write([]byte(`<html>Unavailable</html>`))
				return
			}
			http.Redirect(w, r, "/app-unavailable-in-region", http.StatusFound)
		}, model.StatusRestricted, ""},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}, model.StatusUnknown, ""},
	},
	ServiceBilibili: {
		{"unlocked_pgc", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"code":0}`))
		}, model.StatusSuccess, ""},
		{"unlocked_zone_tw", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"code":0,"data":{"country_code":886}}`))
		}, model.StatusSuccess, "TW"},
		{"restricted_10403", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"code":-10403,"message":"region"}`))
		}, model.StatusRestricted, ""},
		{"rate_limited_412", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusPreconditionFailed)
		}, model.StatusUnknown, ""},
	},
	ServiceCopilot: {
		{"unlocked", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`<html>Microsoft Copilot RevIpCC:"SG"</html>`))
		}, model.StatusSuccess, "SG"},
		{"restricted", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`<html>Sorry, Copilot isn't available in your region.</html>`))
		}, model.StatusRestricted, ""},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}, model.StatusUnknown, ""},
	},
	ServiceSpotify: {
		{"unlocked_geo", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"geoCountry":"TW","geoCountryMarket":"TW"}`))
		}, model.StatusSuccess, "TW"},
		{"restricted", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`<html>Spotify is currently not available in your country.</html>`))
		}, model.StatusRestricted, ""},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}, model.StatusUnknown, ""},
	},
	ServiceViu: {
		{"unlocked_redirect", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/ott/hk/en" {
				_, _ = w.Write([]byte(`<html>Viu HK</html>`))
				return
			}
			http.Redirect(w, r, "/ott/hk/en", http.StatusFound)
		}, model.StatusSuccess, "HK"},
		{"restricted_no_service", func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/ott/no-service/" {
				_, _ = w.Write([]byte(`<html>Viu</html>`))
				return
			}
			http.Redirect(w, r, "/ott/no-service/", http.StatusFound)
		}, model.StatusRestricted, ""},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}, model.StatusUnknown, ""},
	},
}

// TestServiceBranches runs every one of the 12 built-in services against real
// httptest servers reached through a SOCKS5 node path, without Chrome/Chromium
// or external network calls.
func TestServiceBranches(t *testing.T) {
	if len(serviceBranches) != 12 {
		t.Fatalf("serviceBranches covers %d services, want 12", len(serviceBranches))
	}
	for itemID, branches := range serviceBranches {
		itemID := itemID
		for _, branch := range append(branches, serviceBranch{name: "timeout", want: model.StatusTimeout}) {
			branch := branch
			t.Run(itemID+"/"+branch.name, func(t *testing.T) {
				handler := branch.handler
				release := make(chan struct{})
				if branch.name == "timeout" {
					handler = func(http.ResponseWriter, *http.Request) { <-release }
				}
				srv := httptest.NewServer(handler)
				defer srv.Close()
				defer close(release)
				eng := New(Config{
					Targets:       []Target{{Purpose: PurposeService, ItemID: itemID, URL: srv.URL}},
					SingleTimeout: 150 * time.Millisecond,
				}, nil)
				path := socksPath(t, newTestSocks5(t), false)
				got := eng.RunNode(context.Background(), path, Batch{Selection: selectionOf(itemID)})
				if len(got) != 1 {
					t.Fatalf("measurements = %d", len(got))
				}
				m := got[0]
				if m.Status != branch.want {
					t.Fatalf("status = %s, want %s (%s)", m.Status, branch.want, m.Message)
				}
				if branch.wantRegion != "" && m.ServiceRegion != branch.wantRegion {
					t.Fatalf("region = %q, want %q", m.ServiceRegion, branch.wantRegion)
				}
				if m.Unit != model.UnitText || m.Kind != model.MetricService {
					t.Fatalf("unit/kind = %s/%s", m.Unit, m.Kind)
				}
				if m.Message == "" {
					t.Fatalf("branch decision has no explanation")
				}
				// Ensure every success/partial/restricted result passes ReviewServiceEvidence cleanly.
				reviewed := m
				model.ReviewServiceEvidence(&reviewed)
				if reviewed.Status != m.Status {
					t.Fatalf("ReviewServiceEvidence downgraded %s -> %s (evidence=%q)", m.Status, reviewed.Status, m.Evidence)
				}
				if branch.want == model.StatusRestricted && m.FailureOwner != model.OwnerService {
					t.Fatalf("restricted owner = %q", m.FailureOwner)
				}
				if branch.want == model.StatusTimeout && m.FailureOwner != model.OwnerService {
					t.Fatalf("timeout owner = %q", m.FailureOwner)
				}
				t.Logf("observed: %s -> %s [%s] (%s)", itemID, m.Status, m.UnlockSummary(), m.Message)
			})
		}
	}
}

func TestServiceTimeoutIsNotNodeFailure(t *testing.T) {
	prober := &fakeProber{handler: func(FetchRequest) (FetchResult, error) {
		return FetchResult{}, timeoutErr{}
	}}
	eng := New(Config{Targets: []Target{{Purpose: PurposeService, ItemID: ServiceNetflix, URL: "http://netflix.invalid/"}}, Prober: prober}, nil)
	m := runOne(t, eng, socksPath(t, newTestSocks5(t), false), ServiceNetflix)
	if m.Status != model.StatusTimeout || m.FailureOwner != model.OwnerService {
		t.Fatalf("timeout = %+v", m)
	}
}

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "i/o timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

func TestServiceNodeFailure(t *testing.T) {
	eng := New(Config{Targets: []Target{{Purpose: PurposeService, ItemID: ServiceNetflix, URL: "http://netflix.invalid/"}}}, nil)
	prober := &fakeProber{handler: func(FetchRequest) (FetchResult, error) {
		return FetchResult{NodeErr: errors.New("dial through node failed")}, errors.New("dial through node failed")
	}}
	eng.Config.Prober = prober
	m := runOne(t, eng, socksPath(t, newTestSocks5(t), false), ServiceNetflix)
	if m.FailureOwner != model.OwnerNode {
		t.Fatalf("owner = %q (%s)", m.FailureOwner, m.Message)
	}
}

func TestServiceTargetsAreDistinct(t *testing.T) {
	seen := map[string]string{}
	for id, rule := range serviceRules {
		if _, dup := seen[rule.Condition]; dup {
			t.Fatalf("%s duplicates %s condition", id, seen[rule.Condition])
		}
		seen[rule.Condition] = id
		if !strings.Contains(rule.Condition, "经节点") {
			t.Fatalf("%s condition does not state the node path", id)
		}
	}
}

func TestProbeNetflixOfficialHostBranches(t *testing.T) {
	cases := []struct {
		name       string
		handler    func(FetchRequest) (FetchResult, error)
		wantStatus model.MeasurementStatus
		wantRegion string
		wantEv     string
	}{
		{
			name: "full_unlock_with_og_video",
			handler: func(req FetchRequest) (FetchResult, error) {
				if strings.Contains(req.URL, "/title/81280792") {
					return FetchResult{StatusCode: 200, Body: `<meta property="og:video">netflix.reactContext={"models":{"geo":{"data":{"requestCountry":{"id":"US"}}}}}`}, nil
				}
				return FetchResult{StatusCode: 404}, nil
			},
			wantStatus: model.StatusSuccess, wantRegion: "US", wantEv: "http_probe_full",
		},
		{
			name: "full_unlock_without_literal_og_video",
			handler: func(req FetchRequest) (FetchResult, error) {
				if strings.Contains(req.URL, "/title/81280792") {
					return FetchResult{StatusCode: 200, Body: `<html>netflix.reactContext={"models":{"geo":{"data":{"requestCountry":{"id":"JP"}}}}} "videoId":81280792</html>`}, nil
				}
				return FetchResult{StatusCode: 404}, nil
			},
			wantStatus: model.StatusSuccess, wantRegion: "JP", wantEv: "http_probe_full",
		},
		{
			name: "full_unlock_via_second_non_original",
			handler: func(req FetchRequest) (FetchResult, error) {
				if strings.Contains(req.URL, "/title/81280792") {
					return FetchResult{StatusCode: 404}, nil
				}
				if strings.Contains(req.URL, "/title/70143836") {
					return FetchResult{StatusCode: 200, Body: `<html>"countryCode":"SG" "videoId":70143836</html>`}, nil
				}
				return FetchResult{StatusCode: 404}, nil
			},
			wantStatus: model.StatusSuccess, wantRegion: "SG", wantEv: "http_probe_full",
		},
		{
			name: "originals_only_partial",
			handler: func(req FetchRequest) (FetchResult, error) {
				if strings.Contains(req.URL, "/title/80018499") {
					return FetchResult{StatusCode: 200, Body: `<html>netflix.reactContext={"models":{"geo":{"data":{"requestCountry":{"id":"TW"}}}}}</html>`}, nil
				}
				return FetchResult{StatusCode: 404}, nil
			},
			wantStatus: model.StatusPartial, wantRegion: "TW", wantEv: "http_probe_originals",
		},
		{
			name: "originals_lost_your_way_is_restricted",
			handler: func(req FetchRequest) (FetchResult, error) {
				if strings.Contains(req.URL, "/title/80018499") {
					return FetchResult{StatusCode: 200, Body: `<html>Lost your way? Sorry, we can't find that page. "countryCode":"HK"</html>`}, nil
				}
				return FetchResult{StatusCode: 404}, nil
			},
			wantStatus: model.StatusRestricted, wantRegion: "HK", wantEv: "http_probe_restricted",
		},
		{
			name: "originals_cloudflare_challenge_is_unknown",
			handler: func(req FetchRequest) (FetchResult, error) {
				if strings.Contains(req.URL, "/title/80018499") {
					return FetchResult{StatusCode: 403, Header: map[string]string{"Cf-Mitigated": "challenge"}, Body: "Just a moment"}, nil
				}
				return FetchResult{StatusCode: 404}, nil
			},
			wantStatus: model.StatusUnknown,
		},
		{
			name: "originals_timeout_never_fakes_partial",
			handler: func(req FetchRequest) (FetchResult, error) {
				if strings.Contains(req.URL, "/title/80018499") {
					return FetchResult{}, timeoutErr{}
				}
				return FetchResult{StatusCode: 200, Body: `<html>Lost your way "countryCode":"US"</html>`}, nil
			},
			wantStatus: model.StatusTimeout,
		},
		{
			name: "originals_unrelated_200_never_fakes_partial",
			handler: func(req FetchRequest) (FetchResult, error) {
				if strings.Contains(req.URL, "/title/80018499") {
					return FetchResult{StatusCode: 200, Body: `<html>captive portal</html>`}, nil
				}
				return FetchResult{StatusCode: 200, Body: `<html>Lost your way "countryCode":"US"</html>`}, nil
			},
			wantStatus: model.StatusUnknown,
		},
	}

	path := socksPath(t, newTestSocks5(t), false)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			eng := New(Config{
				Targets: []Target{{Purpose: PurposeService, ItemID: ServiceNetflix, URL: "https://www.netflix.com/title/81280792"}},
				Prober:  &fakeProber{handler: tc.handler},
			}, nil)
			m := runOne(t, eng, path, ServiceNetflix)
			if m.Status != tc.wantStatus {
				t.Fatalf("status = %s, want %s (msg=%q)", m.Status, tc.wantStatus, m.Message)
			}
			if tc.wantRegion != "" && m.ServiceRegion != tc.wantRegion {
				t.Fatalf("region = %q, want %q", m.ServiceRegion, tc.wantRegion)
			}
			if tc.wantEv != "" && m.Evidence != tc.wantEv {
				t.Fatalf("evidence = %q, want %q", m.Evidence, tc.wantEv)
			}
		})
	}
}

func TestProbeChatGPTOfficialHostBranches(t *testing.T) {
	cases := []struct {
		name       string
		webRes     FetchResult
		iosRes     FetchResult
		iosErr     error
		traceLoc   string
		wantStatus model.MeasurementStatus
		wantRegion string
		wantLabel  string
	}{
		{
			name:       "full_unlock_us",
			webRes:     FetchResult{StatusCode: 200, Body: `<html><title>ChatGPT</title></html>`},
			iosRes:     FetchResult{StatusCode: 403, Body: `{"detail":"Not authenticated"}`},
			traceLoc:   "US",
			wantStatus: model.StatusSuccess, wantRegion: "US",
		},
		{
			name:       "blocked_region_hk_rejected_even_with_200",
			webRes:     FetchResult{StatusCode: 200, Body: `<html><title>ChatGPT</title></html>`},
			iosRes:     FetchResult{StatusCode: 200, Body: `{"ok":true}`},
			traceLoc:   "HK",
			wantStatus: model.StatusRestricted, wantRegion: "HK",
		},
		{
			name:       "blocked_region_cn_rejected_even_with_200",
			webRes:     FetchResult{StatusCode: 200, Body: `<html><title>ChatGPT</title></html>`},
			iosRes:     FetchResult{StatusCode: 200, Body: `{"ok":true}`},
			traceLoc:   "CN",
			wantStatus: model.StatusRestricted, wantRegion: "CN",
		},
		{
			name:       "arbitrary_200_captive_portal_is_unknown",
			webRes:     FetchResult{StatusCode: 200, Body: `<html>Welcome to Airport WiFi</html>`},
			iosRes:     FetchResult{StatusCode: 200, Body: `<html>Welcome to Airport WiFi</html>`},
			traceLoc:   "US",
			wantStatus: model.StatusUnknown,
		},
		{
			name:       "ios_transport_error_does_not_assume_full",
			webRes:     FetchResult{StatusCode: 200, Body: `<html><title>ChatGPT</title></html>`},
			iosRes:     FetchResult{},
			iosErr:     errors.New("reset by peer"),
			traceLoc:   "JP",
			wantStatus: model.StatusUnknown,
		},
		{
			name:       "ios_502_does_not_assume_full",
			webRes:     FetchResult{StatusCode: 200, Body: `<html><title>ChatGPT</title></html>`},
			iosRes:     FetchResult{StatusCode: 502, Body: "bad gateway"},
			traceLoc:   "JP",
			wantStatus: model.StatusUnknown,
		},
		{
			name:       "cf_details_web_only_partial",
			webRes:     FetchResult{StatusCode: 200, Body: `<html><title>ChatGPT</title></html>`},
			iosRes:     FetchResult{StatusCode: 403, Body: `{"cf_details":"(1)"}`},
			traceLoc:   "US",
			wantStatus: model.StatusPartial, wantRegion: "US", wantLabel: "仅网页",
		},
		{
			name:       "cf_details_with_blocked_web_is_restricted",
			webRes:     FetchResult{StatusCode: 403, Body: `<html>Access denied</html>`},
			iosRes:     FetchResult{StatusCode: 403, Body: `{"cf_details":"(2)"}`},
			traceLoc:   "US",
			wantStatus: model.StatusRestricted, wantRegion: "US",
		},
	}

	path := socksPath(t, newTestSocks5(t), false)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prober := &fakeProber{handler: func(req FetchRequest) (FetchResult, error) {
				switch {
				case strings.Contains(req.URL, "/cdn-cgi/trace"):
					return FetchResult{StatusCode: 200, Body: "fl=1\nh=chatgpt.com\nloc=" + tc.traceLoc + "\n"}, nil
				case strings.Contains(req.URL, "ios.chat.openai.com"):
					return tc.iosRes, tc.iosErr
				default:
					return tc.webRes, nil
				}
			}}
			eng := New(Config{
				Targets: []Target{{Purpose: PurposeService, ItemID: ServiceChatGPT, URL: "https://chatgpt.com/"}},
				Prober:  prober,
			}, nil)
			m := runOne(t, eng, path, ServiceChatGPT)
			if m.Status != tc.wantStatus {
				t.Fatalf("status = %s, want %s (msg=%q)", m.Status, tc.wantStatus, m.Message)
			}
			if tc.wantRegion != "" && m.ServiceRegion != tc.wantRegion {
				t.Fatalf("region = %q, want %q", m.ServiceRegion, tc.wantRegion)
			}
			if tc.wantLabel != "" && m.PartialLabel != tc.wantLabel {
				t.Fatalf("partialLabel = %q, want %q", m.PartialLabel, tc.wantLabel)
			}
		})
	}
}

func TestProbeFixesNetflixTikTokClaudeCopilotAndGoogle(t *testing.T) {
	path := socksPath(t, newTestSocks5(t), false)

	t.Run("netflix_uses_2mb_limit", func(t *testing.T) {
		var seenMax int64
		prober := &fakeProber{handler: func(req FetchRequest) (FetchResult, error) {
			seenMax = req.MaxBytes
			if strings.Contains(req.URL, "/title/80018499") {
				return FetchResult{StatusCode: 200, Body: `<html>netflix.reactContext={"models":{"geo":{"data":{"requestCountry":{"id":"US"}}}}}</html>`}, nil
			}
			return FetchResult{StatusCode: 404}, nil
		}}
		eng := New(Config{
			Targets: []Target{{Purpose: PurposeService, ItemID: ServiceNetflix, URL: "https://www.netflix.com/title/81280792"}},
			Prober:  prober,
		}, nil)
		m := runOne(t, eng, path, ServiceNetflix)
		if m.Status != model.StatusPartial || m.ServiceRegion != "US" {
			t.Fatalf("netflix = %+v", m)
		}
		if seenMax < 2<<20 {
			t.Fatalf("netflix MaxBytes = %d, want >= 2 MiB", seenMax)
		}
	})

	t.Run("tiktok_unlocked_spa_with_i18n_geo_string", func(t *testing.T) {
		prober := &fakeProber{handler: func(req FetchRequest) (FetchResult, error) {
			if strings.Contains(req.URL, "store_region") {
				return FetchResult{StatusCode: 200, Body: `{"data":{"store_region":"us"},"message":"success"}`}, nil
			}
			return FetchResult{
				StatusCode: 200,
				FinalURL:   "https://www.tiktok.com/",
				Body:       `<html><title>TikTok - Make Your Day</title><script id="__UNIVERSAL_DATA_FOR_REHYDRATION__">{"acct_geo_block_restriction_error_desc":"This account is not available in your country or region."}</script></html>`,
			}, nil
		}}
		eng := New(Config{
			Targets: []Target{{Purpose: PurposeService, ItemID: ServiceTikTok, URL: "https://www.tiktok.com/"}},
			Prober:  prober,
		}, nil)
		m := runOne(t, eng, path, ServiceTikTok)
		if m.Status != model.StatusSuccess || m.ServiceRegion != "US" {
			t.Fatalf("tiktok = %+v, want unlocked US", m)
		}
	})

	t.Run("claude_challenge_falls_back_to_api_and_trace", func(t *testing.T) {
		prober := &fakeProber{handler: func(req FetchRequest) (FetchResult, error) {
			switch {
			case strings.Contains(req.URL, "/cdn-cgi/trace"):
				return FetchResult{StatusCode: 200, Body: "fl=1\nh=claude.ai\nloc=DE\n"}, nil
			case strings.Contains(req.URL, "api.anthropic.com"):
				return FetchResult{StatusCode: 401, Body: `{"type":"error","error":{"type":"authentication_error","message":"x-api-key header is required"}}`}, nil
			default:
				return FetchResult{StatusCode: 403, Header: map[string]string{"Cf-Mitigated": "challenge"}, Body: "Just a moment"}, nil
			}
		}}
		eng := New(Config{
			Targets: []Target{{Purpose: PurposeService, ItemID: ServiceClaude, URL: "https://claude.ai/"}},
			Prober:  prober,
		}, nil)
		m := runOne(t, eng, path, ServiceClaude)
		if m.Status != model.StatusSuccess || m.ServiceRegion != "DE" {
			t.Fatalf("claude = %+v, want unlocked DE", m)
		}
	})

	t.Run("copilot_empty_chats_json_is_unlocked", func(t *testing.T) {
		prober := &fakeProber{handler: func(req FetchRequest) (FetchResult, error) {
			if strings.Contains(req.URL, "/turing/conversation/chats") {
				return FetchResult{StatusCode: 200, Body: `{"chats":[],"result":{}}`}, nil
			}
			return FetchResult{StatusCode: 200, FinalURL: "https://copilot.com/", Body: `<html>Copilot "market":"en-US"</html>`}, nil
		}}
		eng := New(Config{
			Targets: []Target{{Purpose: PurposeService, ItemID: ServiceCopilot, URL: "https://copilot.microsoft.com/"}},
			Prober:  prober,
		}, nil)
		m := runOne(t, eng, path, ServiceCopilot)
		if m.Status != model.StatusSuccess || m.ServiceRegion != "US" {
			t.Fatalf("copilot = %+v, want unlocked US", m)
		}
	})

	t.Run("custom_presets_google_claude_copilot", func(t *testing.T) {
		byID := map[string]model.CustomProbe{}
		for _, pack := range ProbePresetPacks() {
			for _, p := range pack.Probes {
				byID[p.ID] = p.Normalized()
			}
		}
		gc, matched := evaluateCustomProbe(byID["google_location"], FetchResult{
			StatusCode: 200,
			Body:       `[["wrb.fr","K4WWud","[[\"Germany\",\"SWML_DESCRIPTION_FROM_YOUR_INTERNET_ADDRESS\"]]"]]`,
		})
		if matched != "full" || gc.status != model.StatusSuccess || gc.region != "DE" {
			t.Fatalf("google_location = %+v matched=%q", gc, matched)
		}
		cc, matched := evaluateCustomProbe(byID["claude_web"], FetchResult{
			StatusCode: 200,
			Body:       "fl=1\nh=claude.ai\nloc=US\n",
		})
		if matched != "full" || cc.status != model.StatusSuccess || cc.region != "US" {
			t.Fatalf("claude_web unlocked = %+v matched=%q", cc, matched)
		}
		cr, matched := evaluateCustomProbe(byID["claude_web"], FetchResult{
			StatusCode: 200,
			Body:       "fl=1\nh=claude.ai\nloc=HK\n",
		})
		if matched != "restricted" || cr.status != model.StatusRestricted || cr.region != "HK" {
			t.Fatalf("claude_web restricted = %+v matched=%q", cr, matched)
		}
		cpc, matched := evaluateCustomProbe(byID["copilot_chat"], FetchResult{
			StatusCode: 200,
			Body:       `{"chats":[],"result":{}}`,
		})
		if matched != "full" || cpc.status != model.StatusSuccess {
			t.Fatalf("copilot_chat = %+v matched=%q", cpc, matched)
		}
	})

	t.Run("disney_lang_region_redirect_props", func(t *testing.T) {
		unlocked := judgeDisney(FetchResult{
			StatusCode: 200,
			FinalURL:   "https://www.disneyplus.com/",
			Body:       `<html lang="en"><script>window.langRegionRedirectProps={"availableLocales":["de-de","en-de"],"urlRegion":"us","location":"DE","hasContent":true};</script>Disney+</html>`,
		})
		if unlocked.status != model.StatusSuccess || unlocked.region != "DE" {
			t.Fatalf("disney unlocked = %+v, want success DE", unlocked)
		}
		restricted := judgeDisney(FetchResult{
			StatusCode: 200,
			FinalURL:   "https://www.disneyplus.com/",
			Body:       `<html lang="en"><script>window.langRegionRedirectProps={"availableLocales":[],"urlRegion":"us","location":"CN","hasContent":false};</script>Disney+</html>`,
		})
		if restricted.status != model.StatusRestricted || restricted.region != "CN" {
			t.Fatalf("disney restricted = %+v, want restricted CN", restricted)
		}
	})
}
