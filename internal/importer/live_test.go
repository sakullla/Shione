package importer

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/nodes"
)

// TestLiveSubStore runs against a real self-hosted Sub-Store instance. It is
// skipped unless TIDECHO_SUBSTORE_URL is set, so normal test runs never depend
// on Docker or the network.
//
// Example:
//
//	docker run -d --name substore-test -p 13000:3000 xream/sub-store:latest
//	TIDECHO_SUBSTORE_URL=http://127.0.0.1:13000 go test -run TestLiveSubStore -v ./internal/importer
func TestLiveSubStore(t *testing.T) {
	base := strings.TrimRight(os.Getenv("TIDECHO_SUBSTORE_URL"), "/")
	if base == "" {
		t.Skip("set TIDECHO_SUBSTORE_URL to run against a real Sub-Store instance")
	}
	resp, err := http.Get(base + "/api/utils/env")
	if err != nil {
		t.Fatalf("Sub-Store env request: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var env struct {
		Data struct {
			Version string `json:"version"`
			Backend string `json:"backend"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		t.Fatalf("decode env: %v body=%s", err, trimForLog(body))
	}
	t.Logf("live Sub-Store %s backend=%s at %s", env.Data.Version, env.Data.Backend, base)
	if env.Data.Version == "" {
		t.Fatalf("Sub-Store did not report a version: %s", trimForLog(body))
	}

	// Content conversion is stateless and works even when Sub-Store cannot
	// reach the test host, so it is the primary live check. Share links go
	// through the deployed version's content input interface.
	content := vmessLink("Live-A", "live.example.com", "/live", "live.example.com") + "\n" +
		"trojan://live-secret@127.0.0.1:443#Live-B\n"
	cfg := NewSubStoreConfig(base)
	rep := New(Options{Validator: nodes.NewKernel(), SubStore: cfg}).Import(context.Background(), Request{
		Kind:    KindShareLinks,
		Content: content,
	})
	if rep.SubStore == nil || !rep.SubStore.OK {
		t.Fatalf("content conversion trace = %+v failures=%+v", rep.SubStore, rep.Failures)
	}
	if rep.Valid != 2 || len(rep.Nodes) != 2 {
		t.Fatalf("content conversion valid=%d nodes=%d invalid=%+v", rep.Valid, len(rep.Nodes), rep.Invalid)
	}
	var liveA *model.ProxyNode
	for i := range rep.Nodes {
		if rep.Nodes[i].Name == "Live-A" {
			liveA = &rep.Nodes[i]
		}
	}
	if liveA == nil {
		t.Fatalf("Sub-Store output lost node name: %+v", rep.Nodes)
	}
	ws, ok := liveA.Config["ws-opts"].(map[string]any)
	if !ok || ws["path"] != "/live" {
		t.Fatalf("Sub-Store output lost ws path: %#v", liveA.Config)
	}
	t.Logf("content conversion: status=%d mode=%s valid=%d", rep.SubStore.HTTPStatus, rep.SubStore.Mode, rep.Valid)

	subURL := os.Getenv("TIDECHO_SUBSTORE_SUB_URL")
	if subURL == "" {
		t.Log("TIDECHO_SUBSTORE_SUB_URL not set; URL conversion skipped")
		return
	}
	name := os.Getenv("TIDECHO_SUBSTORE_NAME")
	if name != "" {
		cfg.SubscriptionName = name
	}
	rep = New(Options{Validator: nodes.NewKernel(), SubStore: cfg}).Import(context.Background(), Request{
		Kind: KindSubscriptionURL,
		URL:  subURL,
	})
	if rep.SubStore == nil || !rep.SubStore.OK {
		t.Fatalf("URL conversion trace = %+v failures=%+v", rep.SubStore, rep.Failures)
	}
	if len(rep.Nodes) == 0 {
		t.Fatalf("URL conversion returned no nodes")
	}
	t.Logf("url conversion: mode=%s status=%d valid=%d source=%s", rep.SubStore.Mode, rep.SubStore.HTTPStatus, rep.Valid, rep.Source)
}

func trimForLog(b []byte) string {
	s := string(b)
	if len(s) > 500 {
		return s[:500]
	}
	return s
}
