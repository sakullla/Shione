package integration

import (
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tideecho/tideecho/internal/compat"
	"github.com/tideecho/tideecho/internal/model"
)

// ---------------------------------------------------------------------------
// controlled SOCKS5 node

// testSocks5 is a minimal SOCKS5 CONNECT server. It records every target so a
// test can prove that detection traffic traversed the node instead of dialing
// directly.
type testSocks5 struct {
	ln net.Listener

	mu sync.Mutex
	to map[string]int
}

func newTestSocks5(t *testing.T) *testSocks5 {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen socks5: %v", err)
	}
	s := &testSocks5{ln: ln, to: map[string]int{}}
	go s.serve()
	t.Cleanup(func() { _ = ln.Close() })
	return s
}

func (s *testSocks5) Port() int { return s.ln.Addr().(*net.TCPAddr).Port }

func (s *testSocks5) hits(target string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.to[target]
}

func (s *testSocks5) serve() {
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *testSocks5) handle(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	head := make([]byte, 2)
	if _, err := io.ReadFull(conn, head); err != nil || head[0] != 5 {
		return
	}
	methods := make([]byte, int(head[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}
	if _, err := conn.Write([]byte{5, 0}); err != nil {
		return
	}
	request := make([]byte, 4)
	if _, err := io.ReadFull(conn, request); err != nil || request[0] != 5 || request[1] != 1 {
		return
	}
	host, port, err := socksAddr(conn, request[3])
	if err != nil {
		return
	}
	target := net.JoinHostPort(host, strconv.Itoa(port))
	destination, err := net.Dial("tcp", target)
	if err != nil {
		_, _ = conn.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer destination.Close()
	s.mu.Lock()
	s.to[target]++
	s.mu.Unlock()
	if _, err := conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})
	go io.Copy(destination, conn)
	_, _ = io.Copy(conn, destination)
}

func socksAddr(r io.Reader, atyp byte) (string, int, error) {
	switch atyp {
	case 1:
		buf := make([]byte, 6)
		if _, err := io.ReadFull(r, buf); err != nil {
			return "", 0, err
		}
		return net.IP(buf[:4]).String(), int(binary.BigEndian.Uint16(buf[4:])), nil
	case 3:
		one := make([]byte, 1)
		if _, err := io.ReadFull(r, one); err != nil {
			return "", 0, err
		}
		host := make([]byte, int(one[0]))
		if _, err := io.ReadFull(r, host); err != nil {
			return "", 0, err
		}
		port := make([]byte, 2)
		if _, err := io.ReadFull(r, port); err != nil {
			return "", 0, err
		}
		return string(host), int(binary.BigEndian.Uint16(port)), nil
	default:
		return "", 0, fmt.Errorf("unsupported atyp %d", atyp)
	}
}

// ---------------------------------------------------------------------------
// controlled detection target

// testTarget serves the latency, download and Netflix probe endpoints through
// the same httptest server, so one controlled origin covers every item used by
// the integration scenarios.
type testTarget struct {
	*httptest.Server
}

func newTestTarget(t *testing.T) *testTarget {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/file", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte(strings.Repeat("tideecho", 4096)))
	})
	mux.HandleFunc("/title/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"promotion_enabled":true,"country":"US"}`))
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = w.Write([]byte("ok"))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return &testTarget{Server: server}
}

// ---------------------------------------------------------------------------
// import inputs

func nativeYAML(proxyPort int) string {
	return fmt.Sprintf(`proxies:
  - name: "Working"
    type: socks5
    server: 127.0.0.1
    port: %d
  - name: "Dead"
    type: socks5
    server: 127.0.0.1
    port: 1
`, proxyPort)
}

func workingOnlyYAML(proxyPort int) string {
	return fmt.Sprintf(`proxies:
  - name: "Working"
    type: socks5
    server: 127.0.0.1
    port: %d
`, proxyPort)
}

func compatNodePayload(proxyPort int) string {
	return fmt.Sprintf("name: Working\ntype: socks5\nserver: 127.0.0.1\nport: %d\n", proxyPort)
}

func latencyTargets(target *testTarget) []Target {
	return []Target{
		{Purpose: "latency", URL: target.URL},
		{Purpose: "download", URL: target.URL + "/file", SizeBytes: 1 << 20},
		{Purpose: "service", Service: "netflix", URL: target.URL},
	}
}

// ---------------------------------------------------------------------------
// fake Telegram Bot API

type sentMessage struct {
	ChatID int64
	Text   string
}

type sentPhoto struct {
	ChatID   int64
	Filename string
	Caption  string
	Data     []byte
}

type fakeTelegram struct {
	server *httptest.Server
	token  string

	mu       sync.Mutex
	messages []sentMessage
	photos   []sentPhoto
	nextID   int64
}

func newFakeTelegram(t *testing.T, token string) *fakeTelegram {
	t.Helper()
	f := &fakeTelegram{token: token}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeTelegram) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	next := f.nextID + 1
	f.nextID = next
	f.mu.Unlock()
	rest := strings.TrimPrefix(r.URL.Path, "/bot")
	parts := strings.SplitN(rest, "/", 2)
	if len(parts) != 2 || parts[0] != f.token {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"ok":false,"error_code":401,"description":"Unauthorized"}`))
		return
	}
	switch parts[1] {
	case "getUpdates":
		// Keep the long poll from spinning without a real update source.
		time.Sleep(30 * time.Millisecond)
		writeFakeTelegram(w, map[string]any{"ok": true, "result": []any{}})
	case "sendMessage":
		var payload struct {
			ChatID int64  `json:"chat_id"`
			Text   string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&payload)
		f.mu.Lock()
		f.messages = append(f.messages, sentMessage{ChatID: payload.ChatID, Text: payload.Text})
		f.mu.Unlock()
		writeFakeTelegram(w, map[string]any{"ok": true, "result": map[string]any{
			"message_id": next, "chat": map[string]any{"id": payload.ChatID}, "text": payload.Text,
		}})
	case "sendPhoto", "sendDocument":
		photo, chatID := f.readPhoto(r)
		f.mu.Lock()
		f.photos = append(f.photos, sentPhoto{ChatID: chatID, Filename: photo.filename, Caption: photo.caption, Data: photo.data})
		f.mu.Unlock()
		writeFakeTelegram(w, map[string]any{"ok": true, "result": map[string]any{
			"message_id": next, "chat": map[string]any{"id": chatID},
		}})
	default:
		writeFakeTelegram(w, map[string]any{"ok": true, "result": map[string]any{}})
	}
}

type receivedPhoto struct {
	filename string
	caption  string
	data     []byte
}

func (f *fakeTelegram) readPhoto(r *http.Request) (receivedPhoto, int64) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return receivedPhoto{}, 0
	}
	var out receivedPhoto
	chatID, _ := strconv.ParseInt(r.FormValue("chat_id"), 10, 64)
	out.caption = r.FormValue("caption")
	for _, field := range []string{"document", "photo"} {
		if file, header, err := r.FormFile(field); err == nil {
			defer file.Close()
			out.filename = header.Filename
			out.data, _ = io.ReadAll(file)
			break
		}
	}
	return out, chatID
}

func writeFakeTelegram(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(value)
}

func (f *fakeTelegram) messageTexts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.messages))
	for i, message := range f.messages {
		out[i] = message.Text
	}
	return out
}

func (f *fakeTelegram) photosSnapshot() []sentPhoto {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]sentPhoto, len(f.photos))
	copy(out, f.photos)
	return out
}

// ---------------------------------------------------------------------------
// compat request signing (mirrors the reference construction)

func signCompat(token, buildToken, body string) string {
	if strings.TrimSpace(buildToken) == "" {
		buildToken = compat.DefaultBuildToken
	}
	segments := append([]string{token}, strings.Split(strings.TrimSpace(buildToken), "|")...)
	hasher := sha512.New()
	_, _ = hasher.Write([]byte(body))
	for _, segment := range segments {
		if segment == "" {
			segment = "SOME_TOKEN"
		}
		_, _ = hasher.Write(hasher.Sum([]byte(segment)))
	}
	return base64.URLEncoding.EncodeToString(hasher.Sum(nil))
}

// signCompatRequest fills Challenge with a signature over the V3 canonical
// body. compat.Request marshals to exactly the reference V3 field order, so a
// caller that leaves Challenge empty and supplies non-nil Nodes and Scripts
// produces the signed body verbatim.
func signCompatRequest(t *testing.T, req *compat.Request, token string) {
	t.Helper()
	req.Challenge = ""
	if req.Nodes == nil {
		req.Nodes = []compat.Node{}
	}
	if req.Configs.Scripts == nil {
		req.Configs.Scripts = []compat.Script{}
	}
	body, err := json.Marshal(*req)
	if err != nil {
		t.Fatalf("marshal compat request: %v", err)
	}
	req.Challenge = signCompat(token, "", string(body))
}

// ---------------------------------------------------------------------------
// HTTP helpers

func waitFor(t *testing.T, timeout time.Duration, what string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		if check() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func getJSON(t *testing.T, client *http.Client, url, token string, out any) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	if out != nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatalf("decode %s: %v", url, err)
		}
	}
	return resp.StatusCode
}

func postJSON(t *testing.T, client *http.Client, url, token string, in, out any) int {
	t.Helper()
	body, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(string(body)))
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	if out != nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			t.Fatalf("decode %s: %v", url, err)
		}
	}
	return resp.StatusCode
}

func nodeIDByName(result model.ResultSet, name string) string {
	for id, actual := range result.NodeNames {
		if actual == name {
			return id
		}
	}
	return ""
}

func boolPtr(value bool) *bool { return &value }
