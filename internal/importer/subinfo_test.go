package importer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tideecho/tideecho/internal/model"
)

func TestParseSubscriptionUserInfo(t *testing.T) {
	cases := []struct {
		name   string
		header string
		want   *model.SubscriptionUserInfo
		ok     bool
	}{
		{
			name:   "standard",
			header: "upload=1024; download=2048; total=10737418240; expire=1735689600",
			want:   &model.SubscriptionUserInfo{Upload: 1024, Download: 2048, Total: 10737418240, Expire: 1735689600},
			ok:     true,
		},
		{
			name:   "case_comma_scientific_and_no_expire",
			header: "UPLOAD=1e3, Download=2.5e3, Total=1.073741824e+11, expire=",
			want:   &model.SubscriptionUserInfo{Upload: 1000, Download: 2500, Total: 107374182400, Expire: 0},
			ok:     true,
		},
		{
			name:   "negative_clamped_and_trailing_semicolon",
			header: "upload=-50; download=4096; total=8192; expire=null;",
			want:   &model.SubscriptionUserInfo{Upload: 0, Download: 4096, Total: 8192, Expire: 0},
			ok:     true,
		},
		{
			name:   "empty",
			header: "   ",
			ok:     false,
		},
		{
			name:   "unrecognized",
			header: "foo=123; bar=abc",
			ok:     false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := ParseSubscriptionUserInfo(tc.header)
			if ok != tc.ok {
				t.Fatalf("ParseSubscriptionUserInfo(%q) ok=%v, want %v (got=%+v)", tc.header, ok, tc.ok, got)
			}
			if !ok {
				if got != nil {
					t.Fatalf("expected nil info when ok=false, got %+v", got)
				}
				return
			}
			if *got != *tc.want {
				t.Fatalf("ParseSubscriptionUserInfo(%q) = %+v, want %+v", tc.header, *got, *tc.want)
			}
		})
	}
}

func TestImportSubscriptionExtractsSubInfo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Subscription-Userinfo", "upload=100; download=400; total=1000; expire=1767225600")
		_, _ = w.Write([]byte("proxies:\n  - {name: HK-1, type: ss, server: 1.2.3.4, port: 8388, cipher: aes-128-gcm, password: pass}\n"))
	}))
	defer srv.Close()

	rep := New(Options{}).Import(context.Background(), Request{Kind: KindSubscriptionURL, URL: srv.URL + "/sub?token=secret"})
	if rep.Failed() || len(rep.Nodes) != 1 {
		t.Fatalf("import failed: %+v", rep.Failures)
	}
	if rep.SubInfo == nil || rep.SubInfo.Upload != 100 || rep.SubInfo.Download != 400 || rep.SubInfo.Total != 1000 || rep.SubInfo.Expire != 1767225600 {
		t.Fatalf("SubInfo = %+v", rep.SubInfo)
	}
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"subscription_info"`) {
		t.Fatalf("report JSON missing subscription_info: %s", raw)
	}
}

func TestSubStoreImportSubInfoPassthroughAndOriginFallback(t *testing.T) {
	// Case 1: Sub-Store itself forwards Subscription-Userinfo (download mode).
	subStoreWithHeader := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Subscription-Userinfo", "upload=10; download=20; total=100; expire=1700000000")
		_, _ = w.Write([]byte("proxies:\n  - {name: A, type: ss, server: 1.2.3.4, port: 8388, cipher: aes-128-gcm, password: pass}\n"))
	}))
	defer subStoreWithHeader.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Subscription-Userinfo", "upload=500; download=600; total=2000; expire=1800000000")
		_, _ = w.Write([]byte("proxies:\n  - {name: A, type: ss, server: 1.2.3.4, port: 8388, cipher: aes-128-gcm, password: pass}\n"))
	}))
	defer origin.Close()

	cfg := NewSubStoreConfig(subStoreWithHeader.URL)
	cfg.SubscriptionName = "demo"
	rep := New(Options{SubStore: cfg}).Import(context.Background(), Request{Kind: KindSubscriptionURL, URL: origin.URL + "/sub"})
	if rep.Failed() || rep.SubInfo == nil || rep.SubInfo.Total != 100 {
		t.Fatalf("Sub-Store passthrough SubInfo = %+v failures=%+v", rep.SubInfo, rep.Failures)
	}

	// Case 2: Sub-Store returns full YAML (with resolver so fetchResolverOrigin skips)
	// without Subscription-Userinfo -> lightweight origin HEAD/GET supplies SubInfo.
	subStoreNoHeader := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("hosts:\n  a.test: 1.2.3.4\nproxies:\n  - {name: A, type: ss, server: 1.2.3.4, port: 8388, cipher: aes-128-gcm, password: pass}\n"))
	}))
	defer subStoreNoHeader.Close()

	cfg2 := NewSubStoreConfig(subStoreNoHeader.URL)
	cfg2.SubscriptionName = "demo"
	rep2 := New(Options{SubStore: cfg2}).Import(context.Background(), Request{Kind: KindSubscriptionURL, URL: origin.URL + "/sub"})
	if rep2.Failed() || rep2.SubInfo == nil || rep2.SubInfo.Total != 2000 {
		t.Fatalf("Sub-Store origin fallback SubInfo = %+v failures=%+v", rep2.SubInfo, rep2.Failures)
	}
}

func TestFetchSubInfoHeadAndGetFallback(t *testing.T) {
	// 1. HEAD fast path succeeds without GET.
	var getCalls atomic.Int32
	srvHead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			getCalls.Add(1)
		}
		w.Header().Set("Subscription-Userinfo", "upload=11; download=22; total=333; expire=1900000000")
		w.WriteHeader(http.StatusOK)
	}))
	defer srvHead.Close()

	imp := New(Options{})
	info, err := imp.FetchSubInfo(context.Background(), srvHead.URL+"/sub?token=supersecret")
	if err != nil || info == nil || info.Total != 333 || getCalls.Load() != 0 {
		t.Fatalf("HEAD fast path info=%+v err=%v getCalls=%d", info, err, getCalls.Load())
	}

	// 2. HEAD returns 405 -> falls back to GET.
	var headCalls atomic.Int32
	srvGetFallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			headCalls.Add(1)
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Subscription-Userinfo", "upload=44; download=55; total=999")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("proxies: []\n"))
	}))
	defer srvGetFallback.Close()

	info, err = imp.FetchSubInfo(context.Background(), srvGetFallback.URL+"/sub")
	if err != nil || info == nil || info.Total != 999 || headCalls.Load() != 1 {
		t.Fatalf("GET fallback info=%+v err=%v headCalls=%d", info, err, headCalls.Load())
	}

	// 3. 200 without Subscription-Userinfo returns (nil, nil).
	srvNoHeader := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srvNoHeader.Close()

	info, err = imp.FetchSubInfo(context.Background(), srvNoHeader.URL+"/sub")
	if err != nil || info != nil {
		t.Fatalf("no header: info=%+v err=%v, want (nil, nil)", info, err)
	}

	// 4. Invalid URL and HTTP error redact secrets.
	if _, err := imp.FetchSubInfo(context.Background(), "ftp://example.com/sub"); err == nil {
		t.Fatal("expected error for non-http URL")
	}
	srvErr := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srvErr.Close()
	if _, err := imp.FetchSubInfo(context.Background(), srvErr.URL+"/sub?token=my-secret-token"); err == nil || strings.Contains(err.Error(), "my-secret-token") {
		t.Fatalf("HTTP error leaked secret or was nil: %v", err)
	}
}
