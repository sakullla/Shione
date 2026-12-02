package compat

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket/wsjson"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestImportedSlaveRun(t *testing.T) {
	srv := httptest.NewServer(testServer(t, Config{Executor: &fakeExecutor{}}))
	defer srv.Close()
	for _, version := range []int{1, 2, 3} {
		s := Slave{ID: "example", Address: strings.TrimPrefix(srv.URL, "http://"), Path: "/miaospeed", Token: fixtureToken, Option: Configs{ApiVersion: version, DownloadURL: "https://example.org/file"}}
		client, err := NewSlaveClient(s, "123")
		if err != nil {
			t.Fatal(err)
		}
		cfg := map[string]any{"name": "duplicate", "type": "socks5", "server": "localhost", "port": 1080}
		req := worker.ExecRequest{TaskID: "task", BackendID: "koipy-example", Attempt: 1, Nodes: []model.ProxyNode{{InstanceID: "first", Config: cfg}, {InstanceID: "second", Config: cfg}}, Selection: model.ItemSelection{Selected: []string{engine.ItemDownload}}}
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		out, err := client.Run(ctx, req)
		cancel()
		if err != nil || len(out.Measurements) != 2 || out.Measurements[0].NodeID != "first" || out.Measurements[1].NodeID != "second" || cfg["name"] != "duplicate" {
			t.Fatalf("API %d: outcome %+v, error %v", version, out, err)
		}
		for _, m := range out.Measurements {
			if m.Status != model.StatusSuccess || m.Value != 100 || m.Stats.Min != 90 || m.Stats.Peak != 110 {
				t.Fatalf("measurement: %+v", m)
			}
		}
		client.config.Token = "incorrect"
		if err := client.Probe(t.Context()); !errors.As(err, new(rejected)) {
			t.Fatalf("expected definitive rejection, got %v", err)
		}
	}
}

func TestReadSlaves(t *testing.T) {
	p := filepath.Join(t.TempDir(), "koipy.yaml")
	if err := os.WriteFile(p, []byte(`bot: {}
slaveConfig:
  slaves:
    - {id: hidden, type: miaospeed, hidden: true}
    - {id: other, type: other}
    - {id: edge, type: miaospeed, address: "localhost:8443", token: sample, path: test, tls: true, caCertFile: ca.pem, option: {apiVersion: 1, pingAddress: "https://example.org"}}
`), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := ReadSlaves(p)
	if err != nil || len(s) != 1 || s[0].Path != "/test" || s[0].CA != filepath.Join(filepath.Dir(p), "ca.pem") || s[0].Option.PingAddress == "" {
		t.Fatalf("read slaves: %+v %v", s, err)
	}
}

func TestReverseHelloRejectsReusedNonce(t *testing.T) {
	c, err := NewSlaveClient(Slave{Token: fixtureToken, Reverse: true, Path: "/reverse"}, "123")
	if err != nil {
		t.Fatal(err)
	}
	life, stop := context.WithCancel(t.Context())
	s := httptest.NewServer(c.ReverseHandler(life))
	defer s.Close()
	defer stop()
	now := time.Now().Unix()
	hello := map[string]any{"Type": "hello", "Protocol": "msr-v1", "Nonce": "one", "Timestamp": now, "Sign": signRequest(fixtureToken, "", fmt.Sprintf("reverse-hello|one|%d", now))}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	for attempt := range 2 {
		conn := dialServer(t, s, "/reverse", nil)
		if err := wsjson.Write(ctx, conn, hello); err != nil {
			t.Fatal(err)
		}
		var ack struct{ Type, Sign string }
		err := wsjson.Read(ctx, conn, &ack)
		if attempt == 0 && (err != nil || ack.Type != "ack" || ack.Sign != signRequest(fixtureToken, "", hello["Sign"].(string))) {
			t.Fatalf("unexpected acknowledgment: %+v %v", ack, err)
		}
		if attempt == 1 && err == nil {
			t.Fatal("replayed hello accepted")
		}
		conn.CloseNow()
	}
}
