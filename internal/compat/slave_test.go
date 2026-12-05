package compat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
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

func TestParseSlavesYAMLFormats(t *testing.T) {
	t.Run("full slaveConfig.slaves", func(t *testing.T) {
		raw := []byte(`
slaveConfig:
  slaves:
    - id: hk-1
      comment: Hong Kong
      type: miaospeed
      address: "10.0.0.1:8765"
      path: ws
      token: tok1
      buildtoken: btok1
      tls: true
      skipCertVerify: true
      option:
        apiVersion: 3
        downloadURL: https://example.org/dl
        uploadURL: https://example.org/ul
        pingAddress: https://www.gstatic.com/generate_204
    - id: rev-1
      comment: Reverse Node
      type: miaospeed
      reverse: true
      path: /rev
      token: tok2
      option:
        apiVersion: 2
        pingAddress: https://www.gstatic.com/generate_204
`)
		slaves, err := ParseSlavesYAML(raw, "")
		if err != nil {
			t.Fatalf("ParseSlavesYAML failed: %v", err)
		}
		if len(slaves) != 2 {
			t.Fatalf("got %d slaves, want 2", len(slaves))
		}
		if slaves[0].ID != "hk-1" || slaves[0].Path != "/ws" || slaves[0].BuildToken != "btok1" || !slaves[0].TLS || !slaves[0].SkipVerify || slaves[0].Option.ApiVersion != 3 {
			t.Fatalf("unexpected forward slave: %+v", slaves[0])
		}
		if slaves[1].ID != "rev-1" || !slaves[1].Reverse || slaves[1].Path != "/rev" || slaves[1].Option.ApiVersion != 2 {
			t.Fatalf("unexpected reverse slave: %+v", slaves[1])
		}
	})

	t.Run("top-level slaves list", func(t *testing.T) {
		raw := []byte(`
slaves:
  - id: sg-1
    comment: Singapore
    address: "sg.example.com:8443"
    token: secret-sg
    option:
      apiVersion: 1
      pingAddress: https://www.gstatic.com/generate_204
`)
		slaves, err := ParseSlavesYAML(raw, "")
		if err != nil {
			t.Fatalf("ParseSlavesYAML top-level slaves failed: %v", err)
		}
		if len(slaves) != 1 || slaves[0].ID != "sg-1" || slaves[0].Path != "/" || slaves[0].Type != "miaospeed" {
			t.Fatalf("unexpected slave: %+v", slaves)
		}
	})

	t.Run("bare sequence", func(t *testing.T) {
		raw := []byte(`
- id: jp-1
  address: "jp.example.com:9000"
  token: secret-jp
  path: /miao
`)
		slaves, err := ParseSlavesYAML(raw, "")
		if err != nil {
			t.Fatalf("ParseSlavesYAML bare sequence failed: %v", err)
		}
		if len(slaves) != 1 || slaves[0].ID != "jp-1" || slaves[0].Path != "/miao" {
			t.Fatalf("unexpected slave: %+v", slaves)
		}
	})

	t.Run("single slave object", func(t *testing.T) {
		raw := []byte(`
id: us-rev
comment: US Reverse
reverse: true
path: /custom
token: secret-us
option:
  apiVersion: 3
  downloadURL: https://example.org/10mb
`)
		slaves, err := ParseSlavesYAML(raw, "")
		if err != nil {
			t.Fatalf("ParseSlavesYAML single slave failed: %v", err)
		}
		if len(slaves) != 1 || slaves[0].ID != "us-rev" || !slaves[0].Reverse || slaves[0].Path != "/custom" {
			t.Fatalf("unexpected slave: %+v", slaves)
		}
		if !SlaveOptionSupports(slaves[0].Option, engine.ItemDownload) || SlaveOptionSupports(slaves[0].Option, engine.ItemUpload) {
			t.Fatalf("unexpected supports for %+v", slaves[0].Option)
		}
	})

	t.Run("file mode skips untyped entries while paste mode skips untyped placeholders", func(t *testing.T) {
		raw := []byte(`
slaveConfig:
  slaves:
    - {id: untyped-placeholder}
    - {id: untyped-with-conn, address: "10.0.0.9:8765", token: tok-conn}
    - {id: real-ms, type: miaospeed, address: "10.0.0.10:8765", token: tok-real}
`)
		// File mode (baseDir != "") skips untyped entries and keeps only explicit miaospeed.
		fileSlaves, err := ParseSlavesYAML(raw, "/etc/koipy")
		if err != nil {
			t.Fatalf("file mode ParseSlavesYAML failed: %v", err)
		}
		if len(fileSlaves) != 1 || fileSlaves[0].ID != "real-ms" {
			t.Fatalf("file mode slaves = %+v, want only real-ms", fileSlaves)
		}

		// Paste mode (baseDir == "") skips untyped placeholder, keeps untyped entry with connection fields + explicit miaospeed.
		pasteSlaves, err := ParseSlavesYAML(raw, "")
		if err != nil {
			t.Fatalf("paste mode ParseSlavesYAML failed: %v", err)
		}
		if len(pasteSlaves) != 2 || pasteSlaves[0].ID != "untyped-with-conn" || pasteSlaves[1].ID != "real-ms" {
			t.Fatalf("paste mode slaves = %+v, want untyped-with-conn and real-ms", pasteSlaves)
		}
	})

	t.Run("validation errors", func(t *testing.T) {
		cases := []struct {
			name    string
			yaml    string
			baseDir string
		}{
			{"empty", "   ", ""},
			{"broken yaml", "id: [unterminated", ""},
			{"missing token", "id: x\naddress: 1.2.3.4:80", ""},
			{"bad api version", "id: x\naddress: 1.2.3.4:80\ntoken: t\noption:\n  apiVersion: 4", ""},
			{"negative api version", "id: x\naddress: 1.2.3.4:80\ntoken: t\noption:\n  apiVersion: -1", ""},
			{"bad forward address", "id: x\naddress: http://1.2.3.4:80/ws\ntoken: t", ""},
			{"duplicate id", "slaves:\n  - {id: dup, address: 1.2.3.4:80, token: t}\n  - {id: dup, address: 1.2.3.5:80, token: t}", ""},
			{"reverse requires listen in file mode", "id: r\nreverse: true\ntoken: t", "/tmp"},
		}
		for _, tc := range cases {
			if _, err := ParseSlavesYAML([]byte(tc.yaml), tc.baseDir); err == nil {
				t.Errorf("%s: expected error, got nil", tc.name)
			}
		}
	})
}

func TestReverseConnectedProbeAndClose(t *testing.T) {
	c, err := NewSlaveClient(Slave{ID: "rev1", Token: fixtureToken, Reverse: true, Path: "/v1/compat/reverse/rev1"}, "123")
	if err != nil {
		t.Fatal(err)
	}
	if c.ReverseConnected() {
		t.Fatal("expected ReverseConnected false before connection")
	}
	if err := c.Probe(t.Context()); !errors.As(err, new(rejected)) {
		t.Fatalf("expected offline reverse probe rejection, got %v", err)
	}

	stateChanges := make(chan bool, 4)
	c.SetReverseStateHook(func(connected bool) {
		stateChanges <- connected
	})

	srv := httptest.NewServer(c.ReverseHandler(t.Context()))
	defer srv.Close()

	now := time.Now().Unix()
	hello := map[string]any{
		"Type":      "hello",
		"Protocol":  "msr-v1",
		"Nonce":     "probe-nonce-1",
		"Timestamp": now,
		"Sign":      signRequest(fixtureToken, "", fmt.Sprintf("reverse-hello|probe-nonce-1|%d", now)),
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	conn := dialServer(t, srv, "/v1/compat/reverse/rev1", nil)
	defer conn.CloseNow()
	if err := wsjson.Write(ctx, conn, hello); err != nil {
		t.Fatal(err)
	}
	var ack struct{ Type string }
	if err := wsjson.Read(ctx, conn, &ack); err != nil || ack.Type != "ack" {
		t.Fatalf("ack failed: %+v %v", ack, err)
	}

	select {
	case connected := <-stateChanges:
		if !connected {
			t.Fatal("expected connected=true hook")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for connected state hook")
	}

	if !c.ReverseConnected() {
		t.Fatal("expected ReverseConnected true while session active")
	}
	if err := c.Probe(ctx); err != nil {
		t.Fatalf("expected connected reverse probe to succeed, got %v", err)
	}

	// Closing client must drop the active reverse session cleanly and reset ReverseConnected.
	if err := c.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	// Close is idempotent.
	if err := c.Close(); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}

	select {
	case connected := <-stateChanges:
		if connected {
			t.Fatal("expected connected=false hook after Close")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for disconnected state hook")
	}
	if c.ReverseConnected() {
		t.Fatal("expected ReverseConnected false after Close")
	}
	if err := c.Probe(ctx); !errors.As(err, new(rejected)) {
		t.Fatalf("expected probe rejection after Close, got %v", err)
	}
}

func TestForwardCloseCancelsInFlightAndSetInvoker(t *testing.T) {
	// 1. In-flight forward exchange aborts immediately on Close().
	gotReq := make(chan Request, 2)
	blockCh := make(chan struct{})
	defer close(blockCh)

	stallSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		var req Request
		if err := wsjson.Read(r.Context(), conn, &req); err != nil {
			return
		}
		gotReq <- req
		// Stall until client closes or test finishes.
		select {
		case <-r.Context().Done():
		case <-blockCh:
		}
	}))
	defer stallSrv.Close()

	client, err := NewSlaveClient(Slave{
		ID:      "fwd-stall",
		Address: strings.TrimPrefix(stallSrv.URL, "http://"),
		Path:    "/ws",
		Token:   fixtureToken,
		Option:  Configs{ApiVersion: 1, PingAddress: "https://example.org"},
	}, "111")
	if err != nil {
		t.Fatal(err)
	}

	// Verify SetInvoker updates Basics.Invoker dynamically on next request.
	client.SetInvoker("999")
	probeErrCh := make(chan error, 1)
	go func() {
		probeErrCh <- client.Probe(context.Background())
	}()

	select {
	case req := <-gotReq:
		if req.Basics.Invoker != "999" {
			t.Fatalf("Basics.Invoker = %q, want 999", req.Basics.Invoker)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for forward probe request")
	}

	// Close client while wsjson.Read is blocked; exchange must abort immediately.
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-probeErrCh:
		if !errors.As(err, new(rejected)) || !strings.Contains(err.Error(), "closed") {
			t.Fatalf("expected rejected closed error, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight forward exchange did not abort on Close()")
	}

	// Subsequent forward Probe on a closed client fails immediately without dialing.
	if err := client.Probe(context.Background()); !errors.As(err, new(rejected)) || !strings.Contains(err.Error(), "closed") {
		t.Fatalf("expected immediate closed error, got %v", err)
	}
}
