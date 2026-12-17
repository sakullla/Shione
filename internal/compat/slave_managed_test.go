package compat

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

func TestSlaveClientManagedStreamingAndCancel(t *testing.T) {
	node0Sent := make(chan struct{})
	releaseNode1 := make(chan struct{})
	serverCanceled := make(chan struct{}, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		var req Request
		if err := wsjson.Read(r.Context(), conn, &req); err != nil {
			return
		}
		if len(req.Options.Matrices) == 0 {
			slots := make([]EntrySlot, 0, len(req.Nodes))
			for _, n := range req.Nodes {
				slots = append(slots, EntrySlot{ProxyInfo: ProxyInfo{Name: n.Name, Type: "socks5"}})
			}
			_ = wsjson.Write(r.Context(), conn, Response{
				ID:               req.Basics.ID,
				MiaoSpeedVersion: "4.8.1-stream",
				Result:           &TaskResult{Request: req, Results: slots},
			})
			return
		}
		// Handshake progress (empty record) -> should not count as a completed node.
		_ = wsjson.Write(r.Context(), conn, Response{
			ID:               req.Basics.ID,
			MiaoSpeedVersion: "4.8.1-stream",
			Progress:         &Progress{Index: 0, Queuing: 2},
		})
		// Send node 0 progress TWICE to verify duplicate frames do not duplicate measurements.
		slot0 := EntrySlot{
			ProxyInfo: ProxyInfo{Name: "n0", Type: "ss"},
			Matrices:  []MatrixResponse{{Type: MatrixRTTPing, Payload: mustJSON(valueUint16{Value: 25})}},
		}
		for range 2 {
			_ = wsjson.Write(r.Context(), conn, Response{
				ID:               req.Basics.ID,
				MiaoSpeedVersion: "4.8.1-stream",
				Progress:         &Progress{Index: 0, Record: slot0, Queuing: 1},
			})
		}
		close(node0Sent)

		// Block on node 1 until canceled or released.
		readDone := make(chan struct{})
		go func() {
			defer close(readDone)
			_, _, _ = conn.Read(r.Context())
		}()
		select {
		case <-readDone:
			select {
			case serverCanceled <- struct{}{}:
			default:
			}
		case <-r.Context().Done():
			select {
			case serverCanceled <- struct{}{}:
			default:
			}
		case <-releaseNode1:
		}
	}))
	defer srv.Close()
	defer close(releaseNode1)

	client, err := NewSlaveClient(Slave{
		ID:      "stream-ms",
		Address: strings.TrimPrefix(srv.URL, "http://"),
		Path:    "/ws",
		Token:   fixtureToken,
		Option:  Configs{ApiVersion: 3, PingAddress: "https://www.gstatic.com/generate_204"},
	}, "123")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	caps, err := client.Capabilities(context.Background())
	if err != nil {
		t.Fatalf("Capabilities: %v", err)
	}
	if !caps.Cancellation || caps.Metered || caps.Durable || !caps.SubscriptionDNS || !caps.MultiThreadSpeed {
		t.Fatalf("unexpected Capabilities: %+v", caps)
	}

	req := worker.ExecRequest{
		TaskID:    "task-stream",
		BackendID: "koipy-stream",
		Attempt:   1,
		Nodes: []model.ProxyNode{
			{InstanceID: "n0", Config: map[string]any{"name": "n0", "type": "ss", "server": "1.1.1.1", "port": 443}},
			{InstanceID: "n1", Config: map[string]any{"name": "n1", "type": "ss", "server": "1.1.1.2", "port": 443}},
		},
		Selection: selectionForIDs(engine.ItemTCPPing),
	}

	st, err := client.Start(context.Background(), req)
	if err != nil || st.State != worker.ExecRunning {
		t.Fatalf("Start = %+v, err = %v", st, err)
	}

	<-node0Sent
	// Poll Status until node 0 incremental measurement is visible.
	deadline := time.Now().Add(2 * time.Second)
	var observed worker.ExecStatus
	for time.Now().Before(deadline) {
		observed, err = client.Status(context.Background(), "task-stream", "koipy-stream", 1)
		if err != nil {
			t.Fatalf("Status: %v", err)
		}
		if observed.Result != nil && len(observed.Result.Measurements) > 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if observed.State != worker.ExecRunning {
		t.Fatalf("expected ExecRunning during streaming, got %+v", observed)
	}
	if observed.Result == nil || len(observed.Result.Measurements) != 1 {
		t.Fatalf("expected exactly 1 deduplicated measurement during streaming, got %+v", observed.Result)
	}
	if m := observed.Result.Measurements[0]; m.NodeID != "n0" || m.Value != 25 || m.Status != model.StatusSuccess {
		t.Fatalf("unexpected incremental measurement: %+v", m)
	}
	if client.Version() != "4.8.1-stream" {
		t.Fatalf("version = %q, want 4.8.1-stream", client.Version())
	}

	// Cancel must immediately transition to ExecCanceled and drop the remote WS.
	canceled, err := client.Cancel(context.Background(), "task-stream", "koipy-stream", 1)
	if err != nil || canceled.State != worker.ExecCanceled {
		t.Fatalf("Cancel = %+v, err = %v", canceled, err)
	}
	select {
	case <-serverCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("Cancel did not close the remote WebSocket connection promptly")
	}
}

func TestSlaveClientProgressRecoveryOnPrematureDisconnect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		var req Request
		if err := wsjson.Read(r.Context(), conn, &req); err != nil {
			return
		}
		for i, n := range req.Nodes {
			slot := EntrySlot{
				ProxyInfo: ProxyInfo{Name: n.Name, Type: "ss"},
				Matrices:  []MatrixResponse{{Type: MatrixRTTPing, Payload: mustJSON(valueUint16{Value: uint16(30 + i*10)})}},
			}
			_ = wsjson.Write(r.Context(), conn, Response{
				ID:               req.Basics.ID,
				MiaoSpeedVersion: "4.8.0-recover",
				Progress:         &Progress{Index: i, Record: slot, Queuing: len(req.Nodes) - i - 1},
			})
		}
		// Deliberately disconnect WITHOUT sending terminal Result frame!
		_ = conn.Close(websocket.StatusGoingAway, "premature disconnect")
	}))
	defer srv.Close()

	client, err := NewSlaveClient(Slave{
		ID:      "recover-ms",
		Address: strings.TrimPrefix(srv.URL, "http://"),
		Path:    "/ws",
		Token:   fixtureToken,
		Option:  Configs{ApiVersion: 3, PingAddress: "https://www.gstatic.com/generate_204"},
	}, "123")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	req := worker.ExecRequest{
		TaskID:    "task-recover",
		BackendID: "koipy-recover",
		Attempt:   1,
		Nodes: []model.ProxyNode{
			{InstanceID: "n0", Config: map[string]any{"name": "n0", "type": "ss", "server": "1.1.1.1", "port": 443}},
			{InstanceID: "n1", Config: map[string]any{"name": "n1", "type": "ss", "server": "1.1.1.2", "port": 443}},
		},
		Selection: selectionForIDs(engine.ItemTCPPing),
	}

	// Synchronous Run() recovers full progress.
	res, err := client.Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run failed to recover full progress: %v", err)
	}
	if len(res.Measurements) != 2 || res.Measurements[0].Value != 30 || res.Measurements[1].Value != 40 {
		t.Fatalf("Run recovered unexpected measurements: %+v", res.Measurements)
	}

	// Managed Start()/Status() also recovers full progress cleanly.
	req.Attempt = 2
	if _, err := client.Start(context.Background(), req); err != nil {
		t.Fatalf("Start: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	var st worker.ExecStatus
	for time.Now().Before(deadline) {
		st, _ = client.Status(context.Background(), "task-recover", "koipy-recover", 2)
		if st.State != worker.ExecRunning {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if st.State != worker.ExecCompleted || st.Result == nil || len(st.Result.Measurements) != 2 {
		t.Fatalf("Managed recovery state = %+v", st)
	}
}

func TestSlaveClientStallWatchdog(t *testing.T) {
	block := make(chan struct{})
	defer close(block)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		var req Request
		if err := wsjson.Read(r.Context(), conn, &req); err != nil {
			return
		}
		select {
		case <-r.Context().Done():
		case <-block:
		}
	}))
	defer srv.Close()

	client, err := NewSlaveClient(Slave{
		ID:      "stall-ms",
		Address: strings.TrimPrefix(srv.URL, "http://"),
		Path:    "/ws",
		Token:   fixtureToken,
		Option:  Configs{ApiVersion: 3, PingAddress: "https://www.gstatic.com/generate_204"},
	}, "123")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	client.stallTimeoutOverride = 120 * time.Millisecond

	req := worker.ExecRequest{
		TaskID:    "task-stall",
		BackendID: "koipy-stall",
		Attempt:   1,
		Nodes:     []model.ProxyNode{{InstanceID: "n0", Config: map[string]any{"name": "n0", "type": "ss", "server": "1.1.1.1", "port": 443}}},
		Selection: selectionForIDs(engine.ItemTCPPing),
	}

	_, err = client.Run(context.Background(), req)
	if !errors.Is(err, errSlaveStalled) {
		t.Fatalf("Run stall error = %v, want errSlaveStalled", err)
	}

	req.Attempt = 2
	if _, err := client.Start(context.Background(), req); err != nil {
		t.Fatalf("Start: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	var st worker.ExecStatus
	for time.Now().Before(deadline) {
		st, _ = client.Status(context.Background(), "task-stall", "koipy-stall", 2)
		if st.State != worker.ExecRunning {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if st.State != worker.ExecFailed || st.Failure == nil || st.Failure.Code != "slave_timeout" {
		t.Fatalf("managed stall status = %+v, want ExecFailed/slave_timeout", st)
	}
}

func TestSlaveClientRuntimeOverridesDynamicAllMihomoDNSInvokerAndProbeVersion(t *testing.T) {
	var (
		mu      sync.Mutex
		gotReqs []Request
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		var req Request
		if err := wsjson.Read(r.Context(), conn, &req); err != nil {
			return
		}
		mu.Lock()
		gotReqs = append(gotReqs, req)
		mu.Unlock()
		slots := make([]EntrySlot, 0, len(req.Nodes))
		for _, n := range req.Nodes {
			slots = append(slots, EntrySlot{
				ProxyInfo: ProxyInfo{Name: n.Name, Type: "ss"},
				Matrices:  []MatrixResponse{{Type: MatrixPerSecondSpeed, Payload: mustJSON(perSecondSpeed{Average: 12_500_000, Max: 12_500_000, Speeds: []uint64{12_500_000}})}},
			})
		}
		_ = wsjson.Write(r.Context(), conn, Response{
			ID:               req.Basics.ID,
			MiaoSpeedVersion: "4.9.0-probed",
			Result:           &TaskResult{Request: req, Results: slots},
		})
	}))
	defer srv.Close()

	// Explicit per-slave invoker takes precedence over constructor fallback "fallback-invoker".
	client, err := NewSlaveClient(Slave{
		ID:         "override-ms",
		Address:    strings.TrimPrefix(srv.URL, "http://"),
		Path:       "/ws",
		Token:      fixtureToken,
		Invoker:    "explicit-bot-42",
		SpeedFiles: []string{"https://cdn1.example.test/10mb", "https://cdn2.example.test/10mb"},
		Option: Configs{
			ApiVersion:        3,
			DownloadURL:       engine.DynamicSpeedURL,
			DownloadDuration:  10,
			DownloadThreading: 1,
			UploadURL:         "https://example.test/up",
			UploadDuration:    10,
			UploadThreading:   1,
			PingAddress:       "https://www.gstatic.com/generate_204",
			PingAverageOver:   3,
			DNSServers:        []string{"1.1.1.1"},
		},
	}, "fallback-invoker")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	// ProbeVersion returns real MiaoSpeedVersion.
	ver, err := client.ProbeVersion(context.Background())
	if err != nil || ver != "4.9.0-probed" {
		t.Fatalf("ProbeVersion = (%q, %v), want 4.9.0-probed", ver, err)
	}

	req := worker.ExecRequest{
		TaskID:    "task-ovr-1",
		BackendID: "koipy-ovr",
		Attempt:   1,
		Nodes:     []model.ProxyNode{{InstanceID: "n0", Config: map[string]any{"name": "n0", "type": "ss", "server": "edge.test", "port": 443}}},
		Selection: selectionForIDs(engine.ItemDownload),
		Params: worker.Params{
			DownloadSeconds: 5,
			DownloadThreads: 4,
			UploadSeconds:   6,
			UploadThreads:   3,
			LatencySamples:  7,
		},
		Resolver: &model.ResolverProfile{
			Nameserver: []string{"https://dns.example.test/dns-query"},
			Hosts:      map[string][]string{"edge.test": {"203.0.113.55"}},
		},
	}
	if _, err := client.Run(context.Background(), req); err != nil {
		t.Fatalf("Run 1 failed: %v", err)
	}
	req.TaskID = "task-ovr-2"
	if _, err := client.Run(context.Background(), req); err != nil {
		t.Fatalf("Run 2 failed: %v", err)
	}

	mu.Lock()
	snapshotReqs := append([]Request(nil), gotReqs...)
	mu.Unlock()
	if len(snapshotReqs) != 3 {
		t.Fatalf("received %d requests, want 3 (1 probe + 2 runs)", len(snapshotReqs))
	}
	r1, r2 := snapshotReqs[1], snapshotReqs[2]
	if r1.Basics.Invoker != "explicit-bot-42" {
		t.Errorf("Invoker = %q, want explicit-bot-42", r1.Basics.Invoker)
	}
	if r1.Configs.DownloadDuration != 5 || r1.Configs.DownloadThreading != 4 ||
		r1.Configs.UploadDuration != 6 || r1.Configs.UploadThreading != 3 ||
		r1.Configs.PingAverageOver != 7 {
		t.Errorf("runtime overrides not applied: %+v", r1.Configs)
	}
	if r1.Configs.DownloadURL != "https://cdn1.example.test/10mb" || r2.Configs.DownloadURL != "https://cdn2.example.test/10mb" {
		t.Errorf("DYNAMIC:ALL did not rotate across SpeedFiles: r1=%q r2=%q", r1.Configs.DownloadURL, r2.Configs.DownloadURL)
	}
	if len(r1.Configs.DNSServers) < 2 || !engine.IsMihomoDNSToken(r1.Configs.DNSServers[0]) || r1.Configs.DNSServers[1] != "1.1.1.1" {
		t.Errorf("mihomo:// DNS token not prepended to DNSServers: %+v", r1.Configs.DNSServers)
	}
	parsedProf, err := engine.ParseMihomoDNSToken(r1.Configs.DNSServers[0])
	if err != nil || parsedProf == nil || len(parsedProf.Hosts["edge.test"]) != 1 || parsedProf.Hosts["edge.test"][0] != "203.0.113.55" {
		t.Errorf("decoded mihomo:// token mismatch: %+v err=%v", parsedProf, err)
	}

	// Empty DYNAMIC:ALL pool must reject cleanly.
	emptyClient, err := NewSlaveClient(Slave{
		ID:      "empty-pool",
		Address: strings.TrimPrefix(srv.URL, "http://"),
		Path:    "/ws",
		Token:   fixtureToken,
		Option:  Configs{ApiVersion: 3, DownloadURL: engine.DynamicSpeedURL},
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer emptyClient.Close()
	out, err := emptyClient.Run(context.Background(), req)
	if err != nil || out.Failure == nil || !strings.Contains(out.Failure.Message, "DYNAMIC:ALL") {
		t.Fatalf("empty DYNAMIC:ALL pool = (%+v, %v), want slave_rejected failure", out, err)
	}
	// Setting fallback URLs resolves DYNAMIC:ALL!
	emptyClient.SetFallbackSpeedURLs([]string{"https://fallback.example.test/10mb"})
	out, err = emptyClient.Run(context.Background(), req)
	if err != nil || out.Failure != nil {
		t.Fatalf("fallback DYNAMIC:ALL failed: out=%+v err=%v", out, err)
	}
}

func TestSlaveClientProxyValidationAndPEMmTLS(t *testing.T) {
	// Proxy validation & masking.
	if _, err := ValidateProxyURL("socks5://127.0.0.1:1080"); err == nil {
		t.Fatal("expected non-http proxy scheme to be rejected")
	}
	if _, err := ValidateProxyURL("http://user:supersecret@"); err == nil {
		t.Fatal("expected empty proxy host to be rejected")
	} else if strings.Contains(err.Error(), "supersecret") {
		t.Fatalf("proxy error leaked credentials: %v", err)
	}
	if got := MaskProxyURL("http://alice:secretpass@proxy.example.com:8080"); got != "http://***@proxy.example.com:8080" {
		t.Fatalf("MaskProxyURL = %q", got)
	}

	// Generate in-memory CA, server cert, and client cert for mTLS.
	caCertPEM, caKey, caCert := generateTestCA(t)
	srvCertPEM, srvKeyPEM := generateSignedCert(t, caCert, caKey, false, []net.IP{net.ParseIP("127.0.0.1")})
	cliCertPEM, cliKeyPEM := generateSignedCert(t, caCert, caKey, true, nil)

	srvCert, err := tls.X509KeyPair(srvCertPEM, srvKeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	caPool := x509.NewCertPool()
	caPool.AppendCertsFromPEM(caCertPEM)

	var gotPeerCert bool
	miaoSrv := httptest.NewUnstartedServer(testServer(t, Config{Executor: &fakeExecutor{}}))
	miaoSrv.TLS = &tls.Config{
		Certificates: []tls.Certificate{srvCert},
		ClientCAs:    caPool,
		ClientAuth:   tls.RequireAndVerifyClientCert,
	}
	miaoSrv.StartTLS()
	defer miaoSrv.Close()

	// Local HTTP CONNECT proxy to verify Slave.Proxy actually routes WSS dial.
	var proxyHit bool
	proxySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "connect only", http.StatusMethodNotAllowed)
			return
		}
		proxyHit = true
		dst, err := net.DialTimeout("tcp", r.Host, 3*time.Second)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		hj, ok := w.(http.Hijacker)
		if !ok {
			dst.Close()
			return
		}
		src, _, err := hj.Hijack()
		if err != nil {
			dst.Close()
			return
		}
		_, _ = src.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
		go func() { defer dst.Close(); defer src.Close(); _, _ = io.Copy(dst, src) }()
		go func() { defer dst.Close(); defer src.Close(); _, _ = io.Copy(src, dst) }()
	}))
	defer proxySrv.Close()

	// Reject incomplete mTLS PEM.
	if _, err := NewSlaveClient(Slave{
		ID: "bad-mtls", Address: "127.0.0.1:443", Token: fixtureToken, TLS: true, MTLS: true, CertPEM: string(cliCertPEM),
	}, ""); err == nil {
		t.Fatal("expected incomplete mTLS PEM to fail")
	}

	client, err := NewSlaveClient(Slave{
		ID:      "mtls-proxy",
		Address: strings.TrimPrefix(miaoSrv.URL, "https://"),
		Path:    "/miaospeed",
		Token:   fixtureToken,
		Proxy:   proxySrv.URL,
		TLS:     true,
		MTLS:    true,
		CAPEM:   string(caCertPEM),
		CertPEM: string(cliCertPEM),
		KeyPEM:  string(cliKeyPEM),
		Option:  Configs{ApiVersion: 3},
	}, "")
	if err != nil {
		t.Fatalf("NewSlaveClient mTLS+proxy failed: %v", err)
	}
	defer client.Close()

	ver, err := client.ProbeVersion(context.Background())
	if err != nil {
		t.Fatalf("mTLS+proxy ProbeVersion failed: %v", err)
	}
	gotPeerCert = ver != ""
	if !gotPeerCert || !proxyHit {
		t.Fatalf("expected mTLS version (%q) and proxyHit=%v", ver, proxyHit)
	}
}

func generateTestCA(t *testing.T) ([]byte, *ecdsa.PrivateKey, *x509.Certificate) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Shione Test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return certPEM, key, cert
}

func generateSignedCert(t *testing.T, ca *x509.Certificate, caKey *ecdsa.PrivateKey, isClient bool, ips []net.IP) ([]byte, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ext := []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	if isClient {
		ext = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: "shione-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  ext,
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
}

func TestSlaveClientStallTimeoutReflectsRequestOverridesAndCombinedSpeed(t *testing.T) {
	c, err := NewSlaveClient(Slave{
		ID:      "stall-calc",
		Address: "127.0.0.1:1",
		Token:   fixtureToken,
		Option: Configs{
			ApiVersion:       3,
			TaskTimeout:      2500,
			DownloadDuration: 10,
			UploadDuration:   10,
		},
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	// Ping-only with 2500ms TaskTimeout -> 30s (clamped min).
	pingReq := Request{
		Options: Options{Matrices: []MatrixEntry{{Type: MatrixRTTPing}}},
		Configs: Configs{TaskTimeout: 2500},
	}
	if got := c.stallTimeoutFor(pingReq); got != 30*time.Second {
		t.Errorf("ping stall timeout = %v, want 30s", got)
	}

	// Task-level DownloadSeconds=40 override -> 40+25 = 65s!
	dlReq := Request{
		Options: Options{Matrices: []MatrixEntry{{Type: MatrixPerSecondSpeed, Params: "0"}}},
		Configs: Configs{TaskTimeout: 2500, DownloadDuration: 40},
	}
	if got := c.stallTimeoutFor(dlReq); got != 65*time.Second {
		t.Errorf("download override stall timeout = %v, want 65s", got)
	}

	// Combined download (30s) + upload (30s) -> 30+30+25 = 85s!
	bothReq := Request{
		Options: Options{Matrices: []MatrixEntry{
			{Type: MatrixPerSecondSpeed, Params: "0"},
			{Type: MatrixPerSecondUpload, Params: "0"},
		}},
		Configs: Configs{TaskTimeout: 2500, DownloadDuration: 30, UploadDuration: 30},
	}
	if got := c.stallTimeoutFor(bothReq); got != 85*time.Second {
		t.Errorf("combined download+upload stall timeout = %v, want 85s", got)
	}

	// Upper bound clamp at 180s.
	hugeReq := Request{
		Options: Options{Matrices: []MatrixEntry{
			{Type: MatrixPerSecondSpeed, Params: "0"},
			{Type: MatrixPerSecondUpload, Params: "0"},
		}},
		Configs: Configs{TaskTimeout: 2500, DownloadDuration: 120, UploadDuration: 120},
	}
	if got := c.stallTimeoutFor(hugeReq); got != 180*time.Second {
		t.Errorf("huge stall timeout = %v, want 180s", got)
	}
}

func TestSlaveClientManagedRejectionSetsExecFailedWithoutFabricatedMeasurements(t *testing.T) {
	srv := httptest.NewServer(testServer(t, Config{Executor: &fakeExecutor{}}))
	defer srv.Close()

	// Wrong token triggers remote rejection during managed Start().
	client, err := NewSlaveClient(Slave{
		ID:      "rej-ms",
		Address: strings.TrimPrefix(srv.URL, "http://"),
		Path:    "/miaospeed",
		Token:   "wrong-token",
		Option:  Configs{ApiVersion: 3, PingAddress: "https://www.gstatic.com/generate_204"},
	}, "123")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	req := worker.ExecRequest{
		TaskID:    "task-rej",
		BackendID: "koipy-rej",
		Attempt:   1,
		Nodes: []model.ProxyNode{
			{InstanceID: "n0", Config: map[string]any{"name": "n0", "type": "ss", "server": "1.1.1.1", "port": 443}},
			{InstanceID: "n1", Config: map[string]any{"name": "n1", "type": "ss", "server": "1.1.1.2", "port": 443}},
		},
		Selection: selectionForIDs(engine.ItemTCPPing),
	}

	st, err := client.Start(context.Background(), req)
	if err != nil || st.State != worker.ExecRunning {
		t.Fatalf("Start = (%+v, %v)", st, err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st, err = client.Status(context.Background(), req.TaskID, req.BackendID, req.Attempt)
		if err != nil {
			t.Fatal(err)
		}
		if st.State != worker.ExecRunning {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if st.State != worker.ExecFailed {
		t.Fatalf("rejected run State = %q, want ExecFailed", st.State)
	}
	if st.Failure == nil || st.Failure.Code != "slave_rejected" {
		t.Fatalf("rejected run Failure = %+v, want slave_rejected", st.Failure)
	}
	if st.Result != nil && len(st.Result.Measurements) != 0 {
		t.Fatalf("rejected run fabricated %d measurements: %+v", len(st.Result.Measurements), st.Result.Measurements)
	}

	// Unsupported-only selection also returns ExecFailed with zero fabricated measurements.
	req.TaskID = "task-unsup"
	req.Selection = selectionForIDs(engine.ItemKernel)
	st2, err := client.Start(context.Background(), req)
	if err != nil {
		t.Fatalf("unsupported Start err: %v", err)
	}
	if st2.State != worker.ExecFailed || st2.Failure == nil || st2.Failure.Code != "unsupported" {
		t.Fatalf("unsupported Start = %+v, want ExecFailed/unsupported", st2)
	}
	if st2.Result != nil && len(st2.Result.Measurements) != 0 {
		t.Fatalf("unsupported run fabricated measurements: %+v", st2.Result.Measurements)
	}
}
