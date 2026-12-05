package web

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

// screenSocks5 is a minimal SOCKS5 CONNECT relay so screenshot fixtures can
// show successful measurements next to failed nodes.
func screenSocks5(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				head := make([]byte, 2)
				if _, err := io.ReadFull(conn, head); err != nil || head[0] != 5 {
					return
				}
				if _, err := io.ReadFull(conn, make([]byte, int(head[1]))); err != nil {
					return
				}
				_, _ = conn.Write([]byte{5, 0})
				req := make([]byte, 4)
				if _, err := io.ReadFull(conn, req); err != nil || req[1] != 1 {
					return
				}
				var host string
				switch req[3] {
				case 1:
					b := make([]byte, 4)
					if _, err := io.ReadFull(conn, b); err != nil {
						return
					}
					host = net.IP(b).String()
				case 3:
					n := make([]byte, 1)
					if _, err := io.ReadFull(conn, n); err != nil {
						return
					}
					b := make([]byte, int(n[0]))
					if _, err := io.ReadFull(conn, b); err != nil {
						return
					}
					host = string(b)
				default:
					return
				}
				p := make([]byte, 2)
				if _, err := io.ReadFull(conn, p); err != nil {
					return
				}
				dst, err := net.Dial("tcp", net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(p)))))
				if err != nil {
					_, _ = conn.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
					return
				}
				defer dst.Close()
				_, _ = conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
				go io.Copy(dst, conn)
				_, _ = io.Copy(conn, dst)
			}(conn)
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

// TestWorkspaceScreens captures the workspace pages used by the UI review. It
// is opt-in because it needs a local Playwright/Chromium installation.
func TestWorkspaceScreens(t *testing.T) {
	core, dir := os.Getenv("TIDEECHO_PLAYWRIGHT_CORE"), os.Getenv("TIDEECHO_SCREENSHOT_DIR")
	if core == "" || dir == "" {
		t.Skip("set TIDEECHO_PLAYWRIGHT_CORE and TIDEECHO_SCREENSHOT_DIR")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/file":
			w.Header().Set("Content-Type", "application/octet-stream")
			chunk := []byte(strings.Repeat("tideecho", 8192))
			for i := 0; i < 400; i++ {
				if _, err := w.Write(chunk); err != nil {
					return
				}
				w.(http.Flusher).Flush()
				time.Sleep(time.Duration(6+i%5*3) * time.Millisecond)
			}
		case "/upload":
			_, _ = io.Copy(io.Discard, r.Body)
		default:
			_, _ = w.Write([]byte("ok"))
		}
	}))
	defer target.Close()
	dirState := t.TempDir()
	ctrl, err := control.New(control.Config{Path: filepath.Join(dirState, "control.db"), AutoDispatch: true, DisableGeoAutoUpdate: true, ExecutorFor: func(b control.Backend) (worker.Executor, error) {
		return worker.NewLocalExecutor(worker.LocalOptions{BackendID: b.ID, Targets: b.Targets, StateDir: filepath.Join(dirState, "worker")}), nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer ctrl.Close()
	admin, err := ctrl.BootstrapAccount(context.Background(), "test-admin", "workspace-fixture")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err = ctrl.RegisterBackend(ctx, admin.ID, control.BackendInput{ID: "local-fixture", Name: "上海 · 本机执行点", Kind: model.BackendLocal, State: model.BackendOnline, Targets: []engine.Target{
		{Purpose: engine.PurposeLatency, URL: target.URL + "/ping"},
		{Purpose: engine.PurposeDownload, URL: target.URL + "/file", SizeBytes: 64 << 20},
		{Purpose: engine.PurposeUpload, URL: target.URL + "/upload", SizeBytes: 64 << 20},
	}}); err != nil {
		t.Fatal(err)
	}
	// The offline remote is hidden so the executor list shows the badge.
	hidden := true
	if _, err = ctrl.RegisterBackend(ctx, admin.ID, control.BackendInput{ID: "z-remote-fixture", Name: "东京 · 远端执行点", Kind: model.BackendRemote, State: model.BackendOffline, Address: "http://127.0.0.1:1", Hidden: &hidden}); err != nil {
		t.Fatal(err)
	}
	if _, err = ctrl.AllocateGroup(ctx, admin.ID, control.GroupAllocation{ID: "-100321", Name: "受控测试群", Enabled: true, Backends: []string{"local-fixture"}, Limits: control.GroupLimits{Tasks: 20, DownloadBytes: 8 << 30, UploadBytes: 4 << 30}}); err != nil {
		t.Fatal(err)
	}
	port := screenSocks5(t)
	subscription := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("set") == "single" {
			fmt.Fprintf(w, "proxies:\n  - {name: \"🇭🇰 香港 01 · IPLC\", type: socks5, server: 127.0.0.1, port: %d}\n", port)
			return
		}
		fmt.Fprintf(w, "proxies:\n  - {name: \"🇭🇰 香港 01 · IPLC\", type: socks5, server: 127.0.0.1, port: %d}\n  - {name: \"🇯🇵 东京 02\", type: socks5, server: 127.0.0.1, port: %d}\n  - {name: \"🇸🇬 新加坡 03\", type: socks5, server: 127.0.0.1, port: %d}\n  - {name: \"🇺🇸 洛杉矶 04（失效）\", type: socks5, server: 127.0.0.1, port: 1}\n", port, port, port)
	}))
	defer subscription.Close()
	s := httptest.NewServer(NewHandler(ctrl, "screens-token", control.NewServer(ctrl, nil).Handler()))
	defer s.Close()
	run, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(run, "node", "testdata/screens.cjs", s.URL, core, dir)
	cmd.Env = append(os.Environ(), "TIDEECHO_FIXTURE_SUB="+subscription.URL)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("screens: %v\n%s", err, out)
	}
	t.Log(string(out))
}
