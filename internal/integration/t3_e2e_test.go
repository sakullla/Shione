package integration

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

func TestT3EndToEndAPITokensSharesSSEHealthCheckSubInfoAndGzip(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	target := newTestTarget(t)
	node := newTestSocks5(t)

	// Subscription server returning Subscription-Userinfo + YAML node.
	subSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Subscription-Userinfo", "upload=500; download=1500; total=10000; expire=1900000000")
		w.Header().Set("Content-Type", "text/yaml")
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		_, _ = w.Write([]byte(workingOnlyYAML(node.Port())))
	}))
	defer subSrv.Close()

	dir := t.TempDir()
	auto := true
	cfg := Config{
		Role:    RoleStandalone,
		DataDir: dir,
		Control: Control{
			Listen:       "127.0.0.1:0",
			DBPath:       filepath.Join(dir, "control.db"),
			Admins:       []string{"root"},
			AutoDispatch: &auto,
			APIAuth: APIAuth{
				Mode: "bearer",
				Tokens: map[string]string{
					"static-root-token":  "root",
					"static-alice-token": "alice",
				},
			},
		},
		Backend: Worker{ID: "local"},
		Users:   []User{{ID: "alice", Name: "Alice", Grant: true}},
		Targets: []Target{
			{Purpose: "latency", URL: target.URL + "/"},
			{Purpose: "exit_echo", URL: target.URL + "/"},
			{Purpose: "download", URL: target.URL + "/file", SizeBytes: 4096},
			{Purpose: "upload", URL: target.URL + "/up", SizeBytes: 2048},
		},
	}
	app, err := Start(ctx, cfg)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer app.Close()

	base := app.ControlURL()
	client := &http.Client{Timeout: 10 * time.Second}

	// 1. Create a personal API token using alice's static YAML bearer token.
	var pat control.APITokenCreated
	if code := postJSON(t, client, base+"/v1/account/tokens", "static-alice-token", control.CreateAPITokenRequest{
		Name:          "e2e-cli",
		ExpiresInDays: 7,
	}, &pat); code != http.StatusCreated {
		t.Fatalf("create PAT status=%d", code)
	}
	if !strings.HasPrefix(pat.Token, "shn_pat_") {
		t.Fatalf("unexpected PAT prefix: %q", pat.Token)
	}

	// 2. Verify /v1/catalog compresses large JSON responses when Accept-Encoding: gzip is set.
	rawClient := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableCompression: true}}
	reqCat, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/catalog", nil)
	reqCat.Header.Set("Authorization", "Bearer "+pat.Token)
	reqCat.Header.Set("Accept-Encoding", "gzip")
	respCat, err := rawClient.Do(reqCat)
	if err != nil {
		t.Fatal(err)
	}
	catGZ, _ := io.ReadAll(respCat.Body)
	respCat.Body.Close()
	if respCat.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/catalog with PAT status=%d", respCat.StatusCode)
	}
	if respCat.Header.Get("Content-Encoding") != "gzip" || !strings.Contains(respCat.Header.Get("Vary"), "Accept-Encoding") {
		t.Fatalf("expected gzipped /v1/catalog: CE=%q Vary=%q", respCat.Header.Get("Content-Encoding"), respCat.Header.Get("Vary"))
	}
	zr, err := gzip.NewReader(bytes.NewReader(catGZ))
	if err != nil {
		t.Fatalf("gunzip catalog: %v", err)
	}
	catRaw, err := io.ReadAll(zr)
	_ = zr.Close()
	if err != nil || !strings.Contains(string(catRaw), `"uspeed"`) {
		t.Fatalf("catalog missing uspeed preset or corrupt gzip: err=%v", err)
	}

	// 3. POST /v1/subinfo using PAT.
	var subInfo control.SubInfoResponse
	if code := postJSON(t, client, base+"/v1/subinfo", pat.Token, control.SubInfoRequest{
		URL: subSrv.URL + "/sub?secret=do_not_echo",
	}, &subInfo); code != http.StatusOK {
		t.Fatalf("POST /v1/subinfo status=%d", code)
	}
	if !subInfo.Available || subInfo.SubscriptionInfo == nil || subInfo.SubscriptionInfo.Total != 10000 {
		t.Fatalf("unexpected subinfo: %+v", subInfo)
	}

	// 4. GET /v1/backends/check using PAT.
	reqCheck, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/backends/check", nil)
	reqCheck.Header.Set("Authorization", "Bearer "+pat.Token)
	respCheck, err := client.Do(reqCheck)
	if err != nil {
		t.Fatal(err)
	}
	var checkRes control.BackendCheckResult
	if err := json.NewDecoder(respCheck.Body).Decode(&checkRes); err != nil {
		respCheck.Body.Close()
		t.Fatal(err)
	}
	respCheck.Body.Close()
	if respCheck.StatusCode != http.StatusOK || checkRes.Total != 1 || checkRes.Online != 1 {
		t.Fatalf("backends check status=%d res=%+v", respCheck.StatusCode, checkRes)
	}

	// 5. Submit task using PAT and consume real SSE stream to terminal done event.
	var created model.TaskStatus
	if code := postJSON(t, client, base+"/v1/tasks", pat.Token, control.SubmitRequest{
		Direct: true,
		Input:  control.InputRequest{Kind: model.InputSubscriptionURL, Value: subSrv.URL + "/sub?secret=do_not_echo"},
		Items:  []string{engine.ItemTCPPing, engine.ItemExitIP},
	}, &created); code != http.StatusCreated {
		t.Fatalf("POST /v1/tasks with PAT status=%d", code)
	}

	sseReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/tasks/"+created.TaskID+"/events", nil)
	sseReq.Header.Set("Authorization", "Bearer "+pat.Token)
	sseReq.Header.Set("Accept-Encoding", "gzip")
	sseResp, err := rawClient.Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	if sseResp.StatusCode != http.StatusOK || sseResp.Header.Get("Content-Encoding") != "" {
		sseResp.Body.Close()
		t.Fatalf("SSE status=%d CE=%q", sseResp.StatusCode, sseResp.Header.Get("Content-Encoding"))
	}
	scanner := bufio.NewScanner(sseResp.Body)
	sawDone := false
	for scanner.Scan() {
		if strings.TrimSpace(scanner.Text()) == "event: done" {
			sawDone = true
			break
		}
	}
	sseResp.Body.Close()
	if !sawDone {
		t.Fatal("SSE stream did not reach event: done")
	}

	// 6. Create share link, verify anonymous /share/{token}, /v1/shares/{token}, /report.png, and revoke.
	var share control.TaskShare
	if code := postJSON(t, client, base+"/v1/tasks/"+created.TaskID+"/shares", pat.Token, control.CreateShareRequest{TTL: "24h"}, &share); code != http.StatusCreated {
		t.Fatalf("create share status=%d", code)
	}
	htmlResp, err := client.Get(base + share.SharePath)
	if err != nil {
		t.Fatal(err)
	}
	htmlResp.Body.Close()
	if htmlResp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s status=%d", share.SharePath, htmlResp.StatusCode)
	}
	shareResp, err := client.Get(base + "/v1/shares/" + share.Token)
	if err != nil {
		t.Fatal(err)
	}
	shareRaw, _ := io.ReadAll(shareResp.Body)
	shareResp.Body.Close()
	if shareResp.StatusCode != http.StatusOK || strings.Contains(string(shareRaw), "do_not_echo") || strings.Contains(string(shareRaw), `"node_keys"`) {
		t.Fatalf("anonymous share failed or leaked: status=%d body=%s", shareResp.StatusCode, shareRaw)
	}
	pngResp, err := client.Get(base + "/v1/shares/" + share.Token + "/report.png")
	if err != nil {
		t.Fatal(err)
	}
	pngRaw, _ := io.ReadAll(pngResp.Body)
	pngResp.Body.Close()
	if pngResp.StatusCode != http.StatusOK || !bytes.HasPrefix(pngRaw, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("anonymous share PNG failed: status=%d len=%d", pngResp.StatusCode, len(pngRaw))
	}

	// Revoke PAT -> immediately rejected with 401 while static YAML bearer token still works.
	delReq, _ := http.NewRequestWithContext(ctx, http.MethodDelete, base+"/v1/account/tokens/"+pat.ID, nil)
	delReq.Header.Set("Authorization", "Bearer "+pat.Token)
	delResp, err := client.Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	delResp.Body.Close()
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("revoke PAT status=%d", delResp.StatusCode)
	}

	reqAfter, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/backends/check", nil)
	reqAfter.Header.Set("Authorization", "Bearer "+pat.Token)
	respAfter, err := client.Do(reqAfter)
	if err != nil {
		t.Fatal(err)
	}
	respAfter.Body.Close()
	if respAfter.StatusCode != http.StatusUnauthorized {
		t.Fatalf("revoked PAT status=%d, want 401", respAfter.StatusCode)
	}

	reqStatic, _ := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v1/backends/check", nil)
	reqStatic.Header.Set("Authorization", "Bearer static-alice-token")
	respStatic, err := client.Do(reqStatic)
	if err != nil {
		t.Fatal(err)
	}
	respStatic.Body.Close()
	if respStatic.StatusCode != http.StatusOK {
		t.Fatalf("static YAML token status=%d, want 200", respStatic.StatusCode)
	}
}
