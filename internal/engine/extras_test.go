package engine

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tideecho/tideecho/internal/model"
)

// TestTLSVerify covers the http target shortcut and a successful TLS
// handshake against an httptest TLS server (whose certificate is not publicly
// trusted, so the verification is expected to report restricted).
func TestTLSVerify(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer plain.Close()
	engine := New(Config{Targets: []Target{
		{Purpose: PurposeDownload, URL: plain.URL + "/download"},
		{Purpose: PurposeSpeedtest, URL: plain.URL + "/speedtest"},
	}}, nil)
	m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemSpeedTLSVerify)
	if m.Status != model.StatusSuccess || !m.HasValue {
		t.Fatalf("http tls verify = %+v", m)
	}

	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer tlsSrv.Close()
	engine = New(Config{Targets: []Target{{Purpose: PurposeSpeedtest, URL: tlsSrv.URL + "/speedtest"}}}, nil)
	m = runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemSpeedTLSVerify)
	if m.Status != model.StatusRestricted {
		t.Fatalf("untrusted certificate should be restricted, got %s (%s)", m.Status, m.Message)
	}
}

// TestDownloadRestrictedStatus: a 403/429 target is a target restriction, not
// a node failure.
func TestDownloadRestrictedStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	engine := New(Config{Targets: []Target{{Purpose: PurposeDownload, URL: srv.URL}}}, nil)
	m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemDownload)
	if m.Status != model.StatusRestricted || m.FailureOwner != model.OwnerTarget {
		t.Fatalf("download 429 = %+v", m)
	}
}

// TestUploadTargetRefuses: a 4xx upload target keeps its bytes but marks the
// measurement restricted.
func TestUploadTargetRefuses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	engine := New(Config{Targets: []Target{{Purpose: PurposeUpload, URL: srv.URL, SizeBytes: 4096}}}, nil)
	m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemUpload)
	if m.Status != model.StatusRestricted || m.FailureOwner != model.OwnerTarget {
		t.Fatalf("upload 403 = %+v", m)
	}
	if m.Message == "" || m.HasValue {
		t.Fatalf("upload 403 value/message = %v/%q", m.HasValue, m.Message)
	}
}

// TestDNSAnswerParsing checks the DNS wire parser and region table used by the
// DNS region item without contacting any resolver.
func TestDNSAnswerParsing(t *testing.T) {
	query := buildDNSQuery("us1.dns.example")
	// Build a response: the query with QR set and one A answer 1.1.1.1.
	resp := append([]byte(nil), query...)
	resp[2] = 0x81 // QR + RD
	resp[7] = 1    // ANCOUNT=1
	resp = append(resp, 0xC0, 0x0C, 0, 1, 0, 1, 0, 0, 0, 60, 0, 4, 1, 1, 1, 1)
	answers := parseDNSAnswers(resp)
	if len(answers) != 1 || answers[0] != "1.1.1.1" {
		t.Fatalf("answers = %v", answers)
	}
	table := addressRegions("region=JP:1.1.1.1,region=US:2.2.2.2")
	if got := regionFromAddress("1.1.1.1", table); got != "JP" {
		t.Fatalf("regionFromAddress = %q", got)
	}
	if got := resolveRegionFromName("us.dns.example"); got != "US" {
		t.Fatalf("name region = %q", got)
	}
}

// TestValidateTargets checks administrator target validation reports problems
// without rejecting valid entries.
func TestValidateTargets(t *testing.T) {
	problems := ValidateTargets([]Target{
		{Purpose: PurposeLatency, URL: "not-a-url"},
		{Purpose: PurposeDownload, URL: "https://example.test/file", SizeBytes: 1024},
		{Purpose: PurposeService, URL: "https://example.test/", HTTPHeader: "X: y\r\nInjected: 1"},
	})
	if len(problems) != 2 {
		t.Fatalf("problems = %v", problems)
	}
}

// TestBuildSelectionExplicitRequested covers the control-side contract: a
// requested but unavailable item is marked disabled, never silently dropped.
func TestBuildSelectionExplicitRequested(t *testing.T) {
	engine := New(Config{}, nil)
	sel := engine.BuildSelection([]string{ItemKernel, ItemDownload, "script.unknown"})
	if !sel.IsSelected(ItemKernel) {
		t.Fatalf("kernel not selected")
	}
	if sel.IsSelected(ItemDownload) {
		t.Fatalf("unavailable download selected")
	}
	item, ok := sel.Item("script.unknown")
	if !ok || item.Enabled {
		t.Fatalf("unknown requested item = %+v, offered=%v", item, ok)
	}
}

// TestRunWithoutNodePath: the engine refuses to run without a path rather than
// dialing anything.
func TestRunWithoutNodePath(t *testing.T) {
	engine := New(Config{}, nil)
	got := engine.Run(context.Background(), Batch{Selection: selectionOf(ItemKernel)})
	if len(got) != 1 || got[0].FailureOwner != model.OwnerBackend {
		t.Fatalf("no-path run = %+v", got)
	}
}
