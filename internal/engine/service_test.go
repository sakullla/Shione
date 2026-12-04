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
