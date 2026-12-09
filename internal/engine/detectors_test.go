package engine

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

func runOne(t *testing.T, engine *Engine, path NodePath, id string) model.Measurement {
	t.Helper()
	got := engine.RunNode(context.Background(), path, Batch{TaskID: "t", NodeID: "n", BackendID: "b", Selection: selectionOf(id)})
	if len(got) != 1 {
		t.Fatalf("item %s produced %d measurements", id, len(got))
	}
	return got[0]
}

// TestLatencyStats verifies max/total/stddev/mean and RTT loss over attempts.
func TestLatencyStats(t *testing.T) {
	delays := []time.Duration{5 * time.Millisecond, 10 * time.Millisecond, 15 * time.Millisecond, 0}
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d := delays[calls%len(delays)]
		calls++
		if d == 0 {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		time.Sleep(d)
	}))
	defer srv.Close()

	engine := New(Config{
		Targets:        []Target{{Purpose: PurposeLatency, URL: srv.URL + "/latency"}},
		LatencySamples: 4,
		SingleTimeout:  600 * time.Millisecond,
	}, nil)
	m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemHTTP)
	if m.Status != model.StatusSuccess || !m.HasValue {
		t.Fatalf("http latency = %+v", m)
	}
	if m.Stats == nil || m.Stats.Count != 4 {
		t.Fatalf("stats = %+v", m.Stats)
	}
	if m.Stats.LossPercent != 25 {
		t.Fatalf("loss = %v, want 25", m.Stats.LossPercent)
	}
	if m.Stats.Max < 15 || m.Stats.Total < 30 || m.Stats.StdDev <= 0 {
		t.Fatalf("stats max/total/stddev = %+v", m.Stats)
	}
	if len(m.Samples) != 4 {
		t.Fatalf("samples = %d", len(m.Samples))
	}
}

// TestPacketLossUsesAttemptDenominator checks that a node dial failure counts
// in the RTT loss denominator and attributes the failure to the node.
func TestPacketLossUsesAttemptDenominator(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	engine := New(Config{
		Targets:        []Target{{Purpose: PurposeLatency, URL: srv.URL + "/latency"}},
		LatencySamples: 2,
		SingleTimeout:  200 * time.Millisecond,
	}, nil)
	dead := &fakePath{tcpErr: fmt.Errorf("%w: refused", ErrNodeUnavailable)}
	got := engine.RunNode(context.Background(), dead, Batch{Selection: selectionOf(ItemTCPPing, ItemPacketLoss)})
	byID := map[string]model.Measurement{}
	for _, m := range got {
		byID[m.ItemID] = m
	}
	if m := byID[ItemTCPPing]; m.FailureOwner != model.OwnerNode {
		t.Fatalf("tcp ping owner = %q", m.FailureOwner)
	}
	if m := byID[ItemPacketLoss]; m.FailureOwner != model.OwnerNode {
		t.Fatalf("loss owner = %q, want node", m.FailureOwner)
	}
}

// TestBandwidthSampling uses a deterministic clock to verify per-second
// samples, average and peak, independent of wall-clock jitter.
func TestBandwidthSampling(t *testing.T) {
	clock := newFakeClock()
	meter := newSpeedMeter(clock, model.DirectionDownload, 1<<30, 3)
	// 1 MiB in window 1, 2 MiB in window 2, then 1 MiB over the trailing
	// 0.5 s window; finish at 2.5 s. add(0) crosses a boundary and flushes
	// the completed window exactly as a read arriving after the boundary
	// would.
	clock.advance(500 * time.Millisecond)
	meter.add(1 << 20)
	clock.advance(550 * time.Millisecond)
	meter.add(0) // flush window 1
	clock.advance(400 * time.Millisecond)
	meter.add(2 << 20)
	clock.advance(550 * time.Millisecond)
	meter.add(0) // flush window 2
	clock.advance(450 * time.Millisecond)
	meter.add(1 << 20)
	avg, st := meter.finish(2500 * time.Millisecond)
	if st.Count != 3 {
		t.Fatalf("samples = %d (%+v)", st.Count, st)
	}
	if st.Peak <= st.Mean {
		t.Fatalf("peak %v should exceed mean %v", st.Peak, st.Mean)
	}
	wantAvg := 8 * float64(4<<20) / 2.5 / 1e6
	if math.Abs(avg-wantAvg) > 0.01 {
		t.Fatalf("avg = %v, want %v", avg, wantAvg)
	}
	if st.Total != float64(4<<20) {
		t.Fatalf("total bytes = %v", st.Total)
	}
}

// TestTopologyEntryExit covers entry (direct) and exit (through node) IP with
// a decidable region, plus unknown when the echo hides the IP.
func TestTopologyEntryExit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/entry":
			_, _ = w.Write([]byte("IP: 198.51.100.7 Location: JP"))
		case "/exit":
			_, _ = w.Write([]byte(`{"ip":"203.0.113.9","location":"US"}`))
		}
	}))
	defer srv.Close()
	prober := &fakeProber{
		handler: func(req FetchRequest) (FetchResult, error) {
			if strings.HasSuffix(req.URL, "/exit") {
				return FetchResult{StatusCode: 200, Body: `{"ip":"203.0.113.9","location":"US"}`}, nil
			}
			return FetchResult{StatusCode: 200}, nil
		},
		direct: func(url string) (FetchResult, error) {
			return FetchResult{StatusCode: 200, Body: "IP: 198.51.100.7 Location: JP"}, nil
		},
	}
	engine := New(Config{Targets: testTargets(srv), Prober: prober}, nil)
	got := engine.RunNode(context.Background(), socksPath(t, newTestSocks5(t), false),
		Batch{Selection: selectionOf(ItemEntryIP, ItemExitIP)})
	byID := map[string]model.Measurement{}
	for _, m := range got {
		byID[m.ItemID] = m
	}
	entry := byID[ItemEntryIP]
	if entry.Status != model.StatusSuccess || !strings.Contains(entry.Text, "198.51.100.7") || !strings.Contains(entry.Text, "JP") {
		t.Fatalf("entry = %+v", entry)
	}
	exit := byID[ItemExitIP]
	if exit.Status != model.StatusSuccess || !strings.Contains(exit.Text, "203.0.113.9") || !strings.Contains(exit.Text, "US") {
		t.Fatalf("exit = %+v", exit)
	}
}

// TestExitUnknownRegionIsMarkedUnknown: a 204 echo yields unknown, not a
// fabricated region.
func TestExitUnknownRegionIsMarkedUnknown(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(204)
	}))
	defer srv.Close()
	engine := New(Config{Targets: testTargets(srv)}, nil)
	m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemExitIP)
	if m.Status != model.StatusUnknown {
		t.Fatalf("exit status = %s (%s)", m.Status, m.Message)
	}
}

// TestUDPTypes covers success, unknown signer and masked provider.
func TestUDPTypes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	cases := []struct {
		name  string
		reply string
		want  model.MeasurementStatus
	}{
		{"known signer", "ExampleNet datacenter\n", model.StatusSuccess},
		{"masked address", "198.51.100.1:4000 ExampleNet\n", model.StatusRestricted},
		{"unknown signer", "OtherOrg datacenter\n", model.StatusUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prober := &fakeProber{udp: func(*Target) (string, error) { return tc.reply, nil }}
			engine := New(Config{Targets: testTargets(srv), Prober: prober}, nil)
			m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemUDP)
			if m.Status != tc.want {
				t.Fatalf("status = %s, want %s (%s)", m.Status, tc.want, m.Message)
			}
		})
	}
}

// TestDNSRegion checks the region-table DNS decision: a mapped answer yields
// the region; an unmapped one stays unknown; a node failure is attributed.
func TestDNSRegion(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	for _, tc := range []struct {
		name   string
		region string
		found  bool
		err    error
		want   model.MeasurementStatus
	}{
		{"mapped", "JP", true, nil, model.StatusSuccess},
		{"unmapped", "", false, nil, model.StatusUnknown},
		{"node failure", "", false, ErrNodeUnavailable, model.StatusFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prober := &dnsFake{region: tc.region, found: tc.found, err: tc.err}
			targets := testTargets(srv)
			for i := range targets {
				if targets[i].Purpose == PurposeDNS {
					targets[i].Match = "region=JP:203.0.113.1"
				}
			}
			engine := New(Config{Targets: targets, Prober: prober}, nil)
			m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemDNSRegion)
			if m.Status != tc.want {
				t.Fatalf("status = %s, want %s (%s)", m.Status, tc.want, m.Message)
			}
			if tc.want == model.StatusSuccess && (!m.HasText || m.Text != "JP" || m.HasValue) {
				t.Fatalf("region result = %+v", m)
			}
			if tc.want == model.StatusFailed && m.FailureOwner != model.OwnerNode {
				t.Fatalf("owner = %q", m.FailureOwner)
			}
		})
	}
}

type dnsFake struct {
	region string
	found  bool
	err    error
}

func (d *dnsFake) Fetch(ctx context.Context, path NodePath, req FetchRequest) (FetchResult, error) {
	return FetchResult{StatusCode: 200}, nil
}

func (d *dnsFake) DNSServerRegion(ctx context.Context, path NodePath, targets []*Target) (string, bool, error) {
	return d.region, d.found, d.err
}

// TestIPRisk covers a numeric score, a refusal and an unparsable body.
func TestIPRisk(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	cases := []struct {
		name   string
		status int
		body   string
		want   model.MeasurementStatus
	}{
		{"score", 200, "42", model.StatusSuccess},
		{"refused", 429, "", model.StatusRestricted},
		{"garbage", 200, "n/a", model.StatusUnknown},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prober := &fakeProber{handler: func(FetchRequest) (FetchResult, error) {
				return FetchResult{StatusCode: tc.status, Body: tc.body}, nil
			}}
			engine := New(Config{Targets: testTargets(srv), Prober: prober}, nil)
			m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemIPRisk)
			if m.Status != tc.want {
				t.Fatalf("status = %s, want %s (%s)", m.Status, tc.want, m.Message)
			}
			if tc.want == model.StatusSuccess && m.Value != 42 {
				t.Fatalf("score = %v", m.Value)
			}
		})
	}
}

// TestHijack covers identical, different and unavailable reference content.
func TestHijack(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	cases := []struct {
		name   string
		node   string
		direct string
		want   model.MeasurementStatus
		value  float64
	}{
		{"no hijack", "same", "same", model.StatusSuccess, 0},
		{"hijack", "tampered", "same", model.StatusSuccess, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			prober := &fakeProber{
				handler: func(FetchRequest) (FetchResult, error) {
					return FetchResult{StatusCode: 200, Hash: tc.node, Length: 4}, nil
				},
				direct: func(string) (FetchResult, error) {
					return FetchResult{StatusCode: 200, Hash: tc.direct, Length: 4}, nil
				},
			}
			engine := New(Config{Targets: testTargets(srv), Prober: prober}, nil)
			m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemSpeedHijack)
			if m.Status != tc.want || m.Value != tc.value {
				t.Fatalf("status/value = %s/%v, want %s/%v", m.Status, m.Value, tc.want, tc.value)
			}
		})
	}
	t.Run("no reference", func(t *testing.T) {
		prober := &fakeProber{handler: func(FetchRequest) (FetchResult, error) {
			return FetchResult{StatusCode: 200, Hash: "x", Length: 1}, nil
		}}
		engine := New(Config{Targets: testTargets(srv), Prober: prober}, nil)
		if m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemSpeedHijack); m.Status != model.StatusUnknown {
			t.Fatalf("no reference status = %s", m.Status)
		}
	})
}

// TestSSH22 runs a scripted SSH server (banner + KEXINIT) through the node and
// checks reachable (1), non-SSH (0) and refusal (0).
func TestSSH22(t *testing.T) {
	sshSrv := startSSHTestServer(t, true)
	bannerSrv := startBannerServer(t, "HTTP/1.1 400 Bad Request\nContent-Length: 0\n\n")

	engine := New(Config{Targets: []Target{{Purpose: PurposeSSH, URL: sshSrv}}}, nil)
	if m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemSSH22); m.Status != model.StatusSuccess || m.Value != 1 {
		t.Fatalf("ssh reachable = %+v", m)
	}

	// A service answering on the SSH target port is not SSH.
	engine = New(Config{Targets: []Target{{Purpose: PurposeSSH, URL: bannerSrv}}}, nil)
	if m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemSSH22); m.Status != model.StatusSuccess || m.Value != 0 {
		t.Fatalf("non-ssh answer = %+v", m)
	}

	// An unmarked dial failure is not a decided refusal: production node paths
	// wrap every dial failure with ErrNodeUnavailable, so a bare error is
	// recorded as a target-side failure rather than success/0.
	engine = New(Config{Targets: []Target{{Purpose: PurposeSSH, URL: "http://127.0.0.1:22/"}}}, nil)
	refused := &fakePath{tcpErr: errors.New("connect: connection refused")}
	if m := runOne(t, engine, refused, ItemSSH22); m.Status != model.StatusFailed || m.FailureOwner != model.OwnerTarget {
		t.Fatalf("unmarked ssh dial failure = %+v", m)
	}
}

// TestKernelItem verifies the kernel identity is reported.
func TestKernelItem(t *testing.T) {
	engine := New(Config{}, nil)
	m := runOne(t, engine, socksPath(t, newTestSocks5(t), false), ItemKernel)
	if m.Status != model.StatusSuccess || !strings.Contains(m.Text, "mihomo") {
		t.Fatalf("kernel item = %+v", m)
	}
	// Compact text "mihomo v1.19.34"; the full identity stays in Message.
	if !regexp.MustCompile(`^mihomo v\d+\.\d+\.\d+\S*$`).MatchString(m.Text) {
		t.Fatalf("kernel text = %q, want compact \"mihomo v1.19.34\" form", m.Text)
	}
	if m.Text != CompactKernelVersion(KernelVersion()) || m.Message != KernelVersion().String() {
		t.Fatalf("kernel text/message = %q / %q", m.Text, m.Message)
	}
}

// TestCompactKernelVersion covers the compact formatting rules.
func TestCompactKernelVersion(t *testing.T) {
	for _, tc := range []struct {
		in   model.KernelVersion
		want string
	}{
		{model.KernelVersion{Name: "mihomo", CoreVersion: "1.10.0", ModuleVersion: "v1.19.34"}, "mihomo v1.19.34"},
		{model.KernelVersion{Name: "mihomo", CoreVersion: "1.19.34", ModuleVersion: "(devel)"}, "mihomo v1.19.34"},
		{model.KernelVersion{CoreVersion: "v1.19.34"}, "mihomo v1.19.34"},
		{model.KernelVersion{Name: "mihomo"}, "mihomo"},
	} {
		if got := CompactKernelVersion(tc.in); got != tc.want {
			t.Errorf("CompactKernelVersion(%+v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestCatalogExplainsEveryItem ensures every R2 item has a documented,
// non-empty detection condition and correct category/unit.
func TestCatalogExplainsEveryItem(t *testing.T) {
	specs := StaticSpecs()
	if len(specs) < 25 {
		t.Fatalf("catalog has %d specs", len(specs))
	}
	categories := map[string]bool{CategoryConnectivity: true, CategoryBandwidth: true, CategoryTopology: true, CategoryService: true}
	services := 0
	for _, spec := range specs {
		if strings.TrimSpace(spec.StoppingCondition()) == "" {
			t.Fatalf("%s has no detection condition", spec.TestItem.ID)
		}
		if !categories[spec.TestItem.Category] {
			t.Fatalf("%s category = %q", spec.TestItem.ID, spec.TestItem.Category)
		}
		if spec.TestItem.Category == CategoryService {
			services++
			if spec.TestItem.Unit != model.UnitText {
				t.Fatalf("%s unit = %s", spec.TestItem.ID, spec.TestItem.Unit)
			}
		}
		if spec.TestItem.Unit == "" || spec.TestItem.Kind == "" {
			t.Fatalf("%s missing unit/kind", spec.TestItem.ID)
		}
	}
	if services != 12 {
		t.Fatalf("services = %d, want 11", services)
	}
}

// TestSelectionMarksUnavailableItems covers R5: an item without a target is
// offered as disabled with the reason, and not selected by default.
func TestSelectionMarksUnavailableItems(t *testing.T) {
	engine := New(Config{}, nil)
	sel := engine.BuildSelection(nil)
	for _, item := range sel.Offered {
		if item.ID == ItemDownload && item.Enabled {
			t.Fatalf("download offered without a target")
		}
		if item.ID == ItemKernel && !item.Enabled {
			t.Fatalf("kernel should always be available")
		}
	}
	if sel.IsSelected(ItemDownload) {
		t.Fatalf("unavailable item selected by default")
	}
	if !sel.IsSelected(ItemKernel) {
		t.Fatalf("kernel not selected by default")
	}
}

// TestNodeFailureIsNotTimeout: a dial failure through the node path is always
// attributed to the node, never reported as a detector timeout.
func TestNodeFailureIsNotTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	engine := New(Config{Targets: []Target{{Purpose: PurposeLatency, URL: srv.URL}}, LatencySamples: 1}, nil)
	m := runOne(t, engine, &fakePath{tcpErr: errors.New("boom")}, ItemTCPPing)
	if m.Status != model.StatusFailed || m.FailureOwner != model.OwnerNode {
		t.Fatalf("unexpected = %+v", m)
	}
}
func TestPlainAndIPv6ExitEchoReplies(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{" 192.0.2.6\n", "192.0.2.6"},
		{"2001:db8::1", "2001:db8::1"},
		{`{"ip":"2001:db8::2"}`, "2001:db8::2"},
		{`{"ip":"error:192.0.2.9"}`, ""},
	} {
		if ip, _ := extractIPAndLocation(tc.body, 200); ip != tc.want {
			t.Errorf("echo %q: got %q, want %q", tc.body, ip, tc.want)
		}
	}
}
func TestEchoRegionUsesVisitorLocation(t *testing.T) {
	for _, tc := range []struct{ body, ip, region string }{
		{"ip=2001:db8::4\ncolo=LAX\nloc=JP\n", "2001:db8::4", "JP"},
		{"ip=192.0.2.4\ncolo=HKG\nloc=XX", "192.0.2.4", ""},
		{"colo=HKG\nloc=HK", "", ""},
		{`{"ip":"192.0.2.6","country_code":"SG"}`, "192.0.2.6", "SG"},
		{`{"ip":"192.0.2.1","location":"New Zealand"}`, "192.0.2.1", "New Zealand"},
	} {
		ip, region := extractIPAndLocation(tc.body, 200)
		if ip != tc.ip || region != tc.region {
			t.Errorf("echo %q returned (%q,%q), want (%q,%q)", tc.body, ip, region, tc.ip, tc.region)
		}
	}
}

func TestExitFamilyRequiresMatchingEcho(t *testing.T) {
	for _, tc := range []struct {
		id      string
		purpose targetPurpose
		answer  string
		want    model.MeasurementStatus
	}{
		{ItemExitV6, PurposeExitV6, "2001:db8:ac::1", model.StatusSuccess},
		{ItemExitV6, PurposeExitV6, "192.0.2.5", model.StatusUnknown},
		{ItemExitV4, PurposeExitV4, "2001:db8:ac::1", model.StatusUnknown},
		{ItemExitV4, PurposeExitV4, "192.0.2.5", model.StatusSuccess},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprintf(w, `{"ip":"%s"}`, tc.answer) }))
		func() {
			defer srv.Close()
			e := New(Config{Targets: []Target{{Purpose: tc.purpose, URL: srv.URL}}}, nil)
			m := runOne(t, e, socksPath(t, newTestSocks5(t), false), tc.id)
			if m.Status != tc.want {
				t.Fatalf("%s: %v", tc.id, m)
			}
		}()
	}
}

func TestNetflixDisneyTikTokOptimizedProbePaths(t *testing.T) {
	path := &fakePath{}

	t.Run("netflix_sends_browser_headers_bounded_hops_and_originating_url_region", func(t *testing.T) {
		var seen []FetchRequest
		prober := &fakeProber{handler: func(req FetchRequest) (FetchResult, error) {
			seen = append(seen, req)
			return FetchResult{
				StatusCode: 200,
				Header:     map[string]string{"X-Originating-URL": "https://www.netflix.com/jp-en/title/81280792"},
				Body:       `<html><script>netflix.falcorCache={"videos":{}}</script></html>`,
			}, nil
		}}
		eng := New(Config{
			Targets:        []Target{{Purpose: PurposeService, ItemID: ServiceNetflix, URL: "https://www.netflix.com/title/81280792"}},
			Prober:         prober,
			ServiceTimeout: 10 * time.Second,
		}, nil)
		m := runOne(t, eng, path, ServiceNetflix)
		if m.Status != model.StatusSuccess || m.ServiceRegion != "JP" {
			t.Fatalf("netflix = %+v, want success JP", m)
		}
		if len(seen) != 1 || seen[0].Header["Accept"] == "" || seen[0].Header["Sec-Fetch-Mode"] != "navigate" {
			t.Fatalf("netflix headers missing browser defaults: %+v", seen)
		}
		if seen[0].Timeout > 6*time.Second {
			t.Fatalf("netflix hop1 timeout = %s, want <= 6s", seen[0].Timeout)
		}
	})

	t.Run("disney_falls_back_to_home_after_root_timeout_or_403", func(t *testing.T) {
		var urls []string
		prober := &fakeProber{handler: func(req FetchRequest) (FetchResult, error) {
			urls = append(urls, req.URL)
			if strings.HasSuffix(req.URL, "/home") {
				return FetchResult{
					StatusCode: 200,
					FinalURL:   "https://www.disneyplus.com/en-sg/home",
					Body:       `<html><script src="https://cdn.dssott.com/app.js"></script><div data-testid="hero"></div></html>`,
				}, nil
			}
			return FetchResult{}, context.DeadlineExceeded
		}}
		eng := New(Config{
			Targets:        []Target{{Purpose: PurposeService, ItemID: ServiceDisney, URL: "https://www.disneyplus.com/"}},
			Prober:         prober,
			ServiceTimeout: 8 * time.Second,
		}, nil)
		m := runOne(t, eng, path, ServiceDisney)
		if m.Status != model.StatusSuccess || m.ServiceRegion != "SG" {
			t.Fatalf("disney fallback = %+v, want success SG", m)
		}
		if len(urls) != 2 || !strings.HasSuffix(urls[1], "/home") {
			t.Fatalf("disney urls = %v, want root then /home", urls)
		}
	})

	t.Run("tiktok_lightweight_store_region_succeeds_without_fetching_heavy_homepage", func(t *testing.T) {
		var urls []string
		prober := &fakeProber{handler: func(req FetchRequest) (FetchResult, error) {
			urls = append(urls, req.Method+" "+req.URL)
			if strings.Contains(req.URL, "/passport/web/store_region/") {
				return FetchResult{StatusCode: 200, Body: `{"data":{"store_region":"jp"},"message":"success"}`}, nil
			}
			t.Fatalf("should not fetch heavy homepage when store_region already succeeded: %s", req.URL)
			return FetchResult{}, nil
		}}
		eng := New(Config{
			Targets:        []Target{{Purpose: PurposeService, ItemID: ServiceTikTok, URL: "https://www.tiktok.com/"}},
			Prober:         prober,
			ServiceTimeout: 8 * time.Second,
		}, nil)
		m := runOne(t, eng, path, ServiceTikTok)
		if m.Status != model.StatusSuccess || m.ServiceRegion != "JP" {
			t.Fatalf("tiktok lightweight = %+v, want success JP", m)
		}
		if len(urls) != 1 || !strings.HasPrefix(urls[0], "POST ") {
			t.Fatalf("tiktok calls = %v", urls)
		}
	})

	t.Run("tiktok_lightweight_timeout_falls_back_to_homepage", func(t *testing.T) {
		var urls []string
		prober := &fakeProber{handler: func(req FetchRequest) (FetchResult, error) {
			urls = append(urls, req.Method+" "+req.URL)
			if strings.Contains(req.URL, "/passport/web/store_region/") {
				return FetchResult{}, context.DeadlineExceeded
			}
			return FetchResult{
				StatusCode: 200,
				FinalURL:   "https://www.tiktok.com/",
				Body:       `<html><script id="__UNIVERSAL_DATA_FOR_REHYDRATION__">{"regionCode":"US"}</script></html>`,
			}, nil
		}}
		eng := New(Config{
			Targets:        []Target{{Purpose: PurposeService, ItemID: ServiceTikTok, URL: "https://www.tiktok.com/"}},
			Prober:         prober,
			ServiceTimeout: 8 * time.Second,
		}, nil)
		m := runOne(t, eng, path, ServiceTikTok)
		if m.Status != model.StatusSuccess || m.ServiceRegion != "US" {
			t.Fatalf("tiktok fallback = %+v, want success US", m)
		}
		if len(urls) != 2 || !strings.Contains(urls[0], "store_region") || !strings.HasPrefix(urls[1], "GET ") {
			t.Fatalf("tiktok calls = %v", urls)
		}
	})
}
