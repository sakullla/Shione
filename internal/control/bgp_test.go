package control

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type bgpStub func(*http.Request) string

func (f bgpStub) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(f(req)))}, nil
}

func TestBGPAPI(t *testing.T) {
	e := newTestEnv(t, false)
	e.setupUsers("alice")
	var hits atomic.Int32
	e.ctrl.bgp.client.Transport = bgpStub(func(r *http.Request) string {
		hits.Add(1)
		if r.URL.Scheme != "https" || r.Host != "stat.ripe.net" || len(r.URL.Query()) != 1 {
			t.Errorf("unexpected upstream %s", r.URL)
		}
		id := strings.TrimPrefix(r.URL.Query().Get("resource"), "AS")
		fields := "\"holder\":\"Test \\n Org\",\"announced\":false"
		if r.URL.Path == "/data/routing-status/data.json" {
			fields = `"query_time":"2026-12-19T00:00:00","announced_space":{"v4":{"prefixes":0},"v6":{"prefixes":3}},"observed_neighbours":0`
		}
		return fmt.Sprintf(`{"status":"ok","data":{"resource":"%s",%s}}`, id, fields)
	})
	api := httptest.NewServer(NewServer(e.ctrl, HeaderAuthenticator()).Handler())
	defer api.Close()
	for _, actor := range []string{"", "unknown"} {
		code, _ := apiDo(t, api.URL, "GET", "/v1/bgp/13335", actor, nil)
		if code < 400 {
			t.Fatal("unprivileged query", code)
		}
	}
	for _, v := range []string{"0", "AS", "AS-1", "4294967295", "4294967296", "AS123x", "1.1.1.1", "AS+1"} {
		if _, ok := ParseASN(v); ok {
			t.Fatal(v)
		}
	}
	if code, _ := apiDo(t, api.URL, "GET", "/v1/bgp/AS0", "alice", nil); code != 400 || hits.Load() != 0 {
		t.Fatal(code, hits.Load())
	}
	for _, v := range []string{"AS13335", "13335", "as13335"} {
		code, body := apiDo(t, api.URL, "GET", "/v1/bgp/"+v, "alice", nil)
		var got BGPSummary
		if code != 200 || json.Unmarshal(body, &got) != nil || got.Partial || got.ASN != 13335 || got.Holder != "Test Org" || got.Announced == nil || *got.Announced || got.IPv4 == nil || *got.IPv4 != 0 || got.IPv6 == nil || *got.IPv6 != 3 || got.Neighbours == nil || *got.Neighbours != 0 || got.ObservedAt != "2026-12-19T00:00:00Z" {
			t.Fatalf("%d %s", code, body)
		}
	}
	if code, _ := apiDo(t, api.URL, "GET", "/v1/bgp/13335?group_id=other", "alice", nil); code < 400 || hits.Load() != 2 {
		t.Fatal("cache access", code, hits.Load())
	}
	for i := 1; i <= 11; i++ {
		if _, err := e.ctrl.LookupBGP(context.Background(), "alice", "", fmt.Sprint(i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.ctrl.LookupBGP(context.Background(), "alice", "", "12"); !IsCode(err, CodeRateLimited) {
		t.Fatal("missing rate limit", err)
	}
}

func TestBGPPartialAndUnavailable(t *testing.T) {
	b := newBGPService()
	for _, invalid := range []string{strings.Repeat(" ", 65536) + `{"status":"ok","data":{"resource":"42","observed_neighbours":1}}`, `{"status":"ok","data":{"resource":"7","observed_neighbours":1}}`, `{"status":"error","data":{"resource":"42","observed_neighbours":1}}`, "not JSON"} {
		b.client.Transport = bgpStub(func(r *http.Request) string {
			if strings.Contains(r.URL.Path, "overview") {
				return `{"status":"ok","data":{"resource":"42","announced":true}}`
			}
			return invalid
		})
		got, err := b.query(context.Background(), 42)
		if err != nil || !got.Partial || got.Announced == nil || !*got.Announced || got.Neighbours != nil {
			t.Fatal(got, err)
		}
	}
	b.client.Transport = bgpStub(func(*http.Request) string { return "{}" })
	if _, err := b.query(context.Background(), 42); !IsCode(err, CodeBGPUnavailable) {
		t.Fatal(err)
	}
}
