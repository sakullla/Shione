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

// serviceBranch is one response scenario for a service: available, clearly
// restricted, unknown, and timeout.
type serviceBranch struct {
	name    string
	handler http.HandlerFunc
	want    model.MeasurementStatus
}

// serviceBranches defines the four independently verifiable branches for
// every R2 service, following each rule's documented condition.
var serviceBranches = map[string][]serviceBranch{
	ServiceYouTube: {
		{"available", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("thumbnail-bytes"))
		}, model.StatusSuccess},
		{"restricted", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}, model.StatusRestricted},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}, model.StatusUnknown},
		{"timeout", func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
		}, model.StatusTimeout},
	},
	ServiceDisney: {
		{"available", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"inServiceArea":true,"country":"US"}`))
		}, model.StatusSuccess},
		{"restricted", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"inServiceArea":false,"country":"CA"}`))
		}, model.StatusRestricted},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"something":"else"}`))
		}, model.StatusUnknown},
		{"timeout", func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
		}, model.StatusTimeout},
	},
	ServiceOpenAI: {
		{"available", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"missing key"}`))
		}, model.StatusSuccess},
		{"restricted", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`<html>cloudflare</html>`))
		}, model.StatusRestricted},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}, model.StatusUnknown},
		{"timeout", func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
		}, model.StatusTimeout},
	},
	ServiceNetflix: {
		{"available", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"promotion_enabled":true,"country":"US"}`))
		}, model.StatusSuccess},
		{"restricted", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"promotion_enabled":false,"country":"CN"}`))
		}, model.StatusRestricted},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`<html>no signals</html>`))
		}, model.StatusUnknown},
		{"timeout", func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
		}, model.StatusTimeout},
	},
	ServiceTikTok: {
		{"available", func(w http.ResponseWriter, r *http.Request) {
			http.SetCookie(w, &http.Cookie{Name: "TTRegionCode", Value: "US"})
			_, _ = w.Write([]byte(`ok`))
		}, model.StatusSuccess},
		{"restricted", func(w http.ResponseWriter, r *http.Request) {
			http.SetCookie(w, &http.Cookie{Name: "TTRegionCode", Value: "CN"})
			_, _ = w.Write([]byte(`ok`))
		}, model.StatusRestricted},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`ok`))
		}, model.StatusUnknown},
		{"timeout", func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
		}, model.StatusTimeout},
	},
	ServiceWiki: {
		{"available", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Cache", "cp5009 int")
			_, _ = w.Write([]byte("wiki"))
		}, model.StatusSuccess},
		{"restricted", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}, model.StatusRestricted},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}, model.StatusUnknown},
		{"timeout", func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
		}, model.StatusTimeout},
	},
	ServiceClaude: {
		{"available", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`<html>Claude</html>`))
		}, model.StatusSuccess},
		{"restricted", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`not available in your region`))
		}, model.StatusRestricted},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}, model.StatusUnknown},
		{"timeout", func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
		}, model.StatusTimeout},
	},
	ServiceBilibili: {
		{"available", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"code":0}`))
		}, model.StatusSuccess},
		{"restricted", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"code":-10403,"message":"region"}`))
		}, model.StatusRestricted},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusPreconditionFailed)
		}, model.StatusUnknown},
		{"timeout", func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
		}, model.StatusTimeout},
	},
	ServiceCopilot: {
		{"available", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
		}, model.StatusSuccess},
		{"restricted", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}, model.StatusRestricted},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}, model.StatusUnknown},
		{"timeout", func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
		}, model.StatusTimeout},
	},
	ServiceSpotify: {
		{"available", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("spotify"))
		}, model.StatusSuccess},
		{"restricted", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}, model.StatusRestricted},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}, model.StatusUnknown},
		{"timeout", func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
		}, model.StatusTimeout},
	},
	ServiceViu: {
		{"available", func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("viu"))
		}, model.StatusSuccess},
		{"restricted", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}, model.StatusRestricted},
		{"unknown", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}, model.StatusUnknown},
		{"timeout", func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(300 * time.Millisecond)
		}, model.StatusTimeout},
	},
}

// TestServiceBranches runs every service's four branches against a real
// httptest server reached through the node path, without touching external
// services.
func TestServiceBranches(t *testing.T) {
	for itemID, branches := range serviceBranches {
		itemID := itemID
		for _, branch := range branches {
			branch := branch
			t.Run(itemID+"/"+branch.name, func(t *testing.T) {
				srv := httptest.NewServer(branch.handler)
				defer srv.Close()
				engine := New(Config{
					Targets:       []Target{{Purpose: PurposeService, ItemID: itemID, URL: srv.URL}},
					SingleTimeout: 150 * time.Millisecond,
				}, nil)
				path := socksPath(t, newTestSocks5(t), false)
				got := engine.RunNode(context.Background(), path, Batch{Selection: selectionOf(itemID)})
				if len(got) != 1 {
					t.Fatalf("measurements = %d", len(got))
				}
				m := got[0]
				if m.Status != branch.want {
					t.Fatalf("status = %s, want %s (%s)", m.Status, branch.want, m.Message)
				}
				if m.Unit != model.UnitText || m.Kind != model.MetricService {
					t.Fatalf("unit/kind = %s/%s", m.Unit, m.Kind)
				}
				if m.Message == "" {
					t.Fatalf("branch decision has no explanation")
				}
				if branch.want == model.StatusRestricted && m.FailureOwner != model.OwnerService {
					t.Fatalf("restricted owner = %q", m.FailureOwner)
				}
				if branch.want == model.StatusTimeout && m.FailureOwner != model.OwnerService {
					t.Fatalf("timeout owner = %q", m.FailureOwner)
				}
				t.Logf("observed: %s -> %s (%s)", itemID, m.Status, m.Message)
			})
		}
	}
}

// TestServiceTimeoutIsNotNodeFailure ensures the timeout branch is reported as
// the service/check timing out rather than a node failure.
func TestServiceTimeoutIsNotNodeFailure(t *testing.T) {
	prober := &fakeProber{handler: func(FetchRequest) (FetchResult, error) {
		return FetchResult{}, timeoutErr{}
	}}
	engine := New(Config{Targets: []Target{{Purpose: PurposeService, ItemID: ServiceNetflix, URL: "http://netflix.invalid/"}}, Prober: prober}, nil)
	m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), ServiceNetflix)
	if m.Status != model.StatusTimeout || m.FailureOwner != model.OwnerService {
		t.Fatalf("timeout = %+v", m)
	}
}

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "i/o timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

// TestServiceNodeFailure covers R2's "node connection failed" owner.
func TestServiceNodeFailure(t *testing.T) {
	engine := New(Config{Targets: []Target{{Purpose: PurposeService, ItemID: ServiceNetflix, URL: "http://netflix.invalid/"}}}, nil)
	prober := &fakeProber{handler: func(FetchRequest) (FetchResult, error) {
		return FetchResult{NodeErr: errors.New("dial through node failed")}, errors.New("dial through node failed")
	}}
	engine.Config.Prober = prober
	m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), ServiceNetflix)
	if m.FailureOwner != model.OwnerNode {
		t.Fatalf("owner = %q (%s)", m.FailureOwner, m.Message)
	}
}

// TestServiceTargetsAreDistinct asserts the eleven condition descriptions are
// not duplicated boilerplate: each names its own endpoint/signal.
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
