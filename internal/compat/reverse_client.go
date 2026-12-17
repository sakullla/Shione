package compat

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// ReverseClientConfig configures one outbound msr-v1 reverse client that
// connects Shione (standalone, backend, or shione-agent) to an upstream koipy
// or Shione reverse listener.
type ReverseClientConfig struct {
	ID                 string
	URL                string
	Token              string
	BuildToken         string
	SkipCertVerify     bool
	CAFile             string
	CAPEM              string
	UploadEnabled      bool
	MaxConcurrentNodes int
	Version            string
	BackendID          string
	PoolSize           int
	Executor           Executor
	IDGenerator        func() string
	Now                func() time.Time

	// Optional overrides primarily used by tests; zero values use defaults.
	HeartbeatInterval time.Duration
	MinBackoff        time.Duration
	MaxBackoff        time.Duration
	HTTPClient        *http.Client
}

// ReverseClientStatus is the sanitized live connection status of one outbound
// ReverseClient. Credentials, tokens, and URL query/userinfo are never exposed.
type ReverseClientStatus struct {
	ID               string     `json:"id"`
	URL              string     `json:"url"`
	Connected        bool       `json:"connected"`
	ControlConnected bool       `json:"control_connected"`
	ActiveSessions   int        `json:"active_sessions"`
	PoolTarget       int        `json:"pool_target"`
	LastError        string     `json:"last_error,omitempty"`
	LastConnectedAt  *time.Time `json:"last_connected_at,omitempty"`
}

// ReverseClient implements the outbound msr-v1 client protocol (control channel
// + scalable session pool) using the same task runner as compat.Server.
type ReverseClient struct {
	cfg          ReverseClientConfig
	redactedURL  string
	httpClient   *http.Client
	startOnce    sync.Once
	closeOnce    sync.Once
	ctx          context.Context
	cancel       context.CancelFunc
	wg           sync.WaitGroup

	poolMu      sync.Mutex
	poolTarget  int
	poolChanged chan struct{}

	statusMu         sync.RWMutex
	controlConnected bool
	activeSessions   atomic.Int32
	lastError        string
	lastConnectedAt  *time.Time
}

// ValidateReverseURL validates a ws:// or wss:// reverse target URL without
// leaking credentials in errors.
func ValidateReverseURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("reverse target URL is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, errors.New("invalid reverse target URL")
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "ws" && scheme != "wss" {
		return nil, errors.New("reverse target URL must use ws or wss scheme")
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return nil, errors.New("reverse target URL must include a host")
	}
	return u, nil
}

// RedactReverseURL removes credentials, query strings, and fragments from a
// reverse WebSocket URL before displaying it in status or logs.
func RedactReverseURL(raw string) string {
	u, err := ValidateReverseURL(raw)
	if err != nil || u == nil {
		return ""
	}
	path := u.Path
	if path == "" {
		path = "/"
	}
	clean := url.URL{
		Scheme: strings.ToLower(u.Scheme),
		Host:   u.Host,
		Path:   path,
	}
	return clean.String()
}

// NewReverseClient validates cfg and returns an outbound msr-v1 ReverseClient.
func NewReverseClient(cfg ReverseClientConfig) (*ReverseClient, error) {
	u, err := ValidateReverseURL(cfg.URL)
	if err != nil {
		return nil, fmt.Errorf("compat reverse: %w", err)
	}
	if strings.TrimSpace(cfg.Token) == "" {
		return nil, errors.New("compat reverse: shared token is required")
	}
	if cfg.Executor == nil {
		return nil, errors.New("compat reverse: executor is required")
	}
	if strings.TrimSpace(cfg.BuildToken) == "" {
		cfg.BuildToken = DefaultBuildToken
	}
	if strings.TrimSpace(cfg.Version) == "" {
		cfg.Version = ReferenceMiaoSpeedVersion + "-tideecho.compat"
	}
	if cfg.IDGenerator == nil {
		cfg.IDGenerator = newTaskID
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.MaxConcurrentNodes <= 0 {
		cfg.MaxConcurrentNodes = 1
	}
	cfg.PoolSize = clampPoolSize(cfg.PoolSize)
	if cfg.MinBackoff <= 0 {
		cfg.MinBackoff = time.Second
	}
	if cfg.MaxBackoff <= 0 {
		cfg.MaxBackoff = 60 * time.Second
	}
	if cfg.MaxBackoff < cfg.MinBackoff {
		cfg.MaxBackoff = cfg.MinBackoff
	}
	if cfg.ID == "" {
		cfg.ID = u.Host
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tlsCfg := &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: cfg.SkipCertVerify,
		}
		var caBytes []byte
		switch {
		case strings.TrimSpace(cfg.CAPEM) != "":
			caBytes = []byte(cfg.CAPEM)
		case strings.TrimSpace(cfg.CAFile) != "":
			caBytes, err = os.ReadFile(cfg.CAFile)
			if err != nil {
				return nil, fmt.Errorf("compat reverse: read CA file: %w", err)
			}
		}
		if len(caBytes) > 0 {
			pool, perr := x509.SystemCertPool()
			if perr != nil || pool == nil {
				pool = x509.NewCertPool()
			}
			if !pool.AppendCertsFromPEM(caBytes) {
				return nil, errors.New("compat reverse: invalid CA certificate")
			}
			tlsCfg.RootCAs = pool
		}
		tr.TLSClientConfig = tlsCfg
		httpClient = &http.Client{
			Transport: tr,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}

	return &ReverseClient{
		cfg:         cfg,
		redactedURL: RedactReverseURL(cfg.URL),
		httpClient:  httpClient,
		poolTarget:  cfg.PoolSize,
		poolChanged: make(chan struct{}, 1),
	}, nil
}

// Start launches the background msr-v1 control and session pool loops. It is
// idempotent; canceling parent or calling Close stops all goroutines cleanly.
func (c *ReverseClient) Start(parent context.Context) {
	if c == nil {
		return
	}
	if parent == nil {
		parent = context.Background()
	}
	c.startOnce.Do(func() {
		c.ctx, c.cancel = context.WithCancel(parent)
		c.wg.Add(2)
		go func() {
			defer c.wg.Done()
			c.runControlLoop(c.ctx)
		}()
		go func() {
			defer c.wg.Done()
			c.runPoolManager(c.ctx)
		}()
	})
}

// Close shuts down all outbound reverse connections and waits for all worker
// goroutines to exit. It is safe to call multiple times.
func (c *ReverseClient) Close() error {
	if c == nil {
		return nil
	}
	c.closeOnce.Do(func() {
		if c.cancel != nil {
			c.cancel()
		}
		c.wg.Wait()
		if c.httpClient != nil {
			c.httpClient.CloseIdleConnections()
		}
	})
	return nil
}

// Status returns a sanitized thread-safe snapshot of the client's state.
func (c *ReverseClient) Status() ReverseClientStatus {
	if c == nil {
		return ReverseClientStatus{}
	}
	c.poolMu.Lock()
	target := c.poolTarget
	c.poolMu.Unlock()

	c.statusMu.RLock()
	ctrl := c.controlConnected
	lastErr := c.lastError
	var lastConn *time.Time
	if c.lastConnectedAt != nil {
		ts := *c.lastConnectedAt
		lastConn = &ts
	}
	c.statusMu.RUnlock()

	active := int(c.activeSessions.Load())
	return ReverseClientStatus{
		ID:               c.cfg.ID,
		URL:              c.redactedURL,
		Connected:        ctrl || active > 0,
		ControlConnected: ctrl,
		ActiveSessions:   active,
		PoolTarget:       target,
		LastError:        lastErr,
		LastConnectedAt:  lastConn,
	}
}

func (c *ReverseClient) setPoolTarget(n int) int {
	target := clampPoolSize(n)
	c.poolMu.Lock()
	changed := c.poolTarget != target
	c.poolTarget = target
	c.poolMu.Unlock()
	if changed {
		select {
		case c.poolChanged <- struct{}{}:
		default:
		}
	}
	return target
}

func (c *ReverseClient) currentPoolTarget() int {
	c.poolMu.Lock()
	n := c.poolTarget
	c.poolMu.Unlock()
	return n
}

func (c *ReverseClient) markConnected(isControl bool) {
	now := c.cfg.Now()
	c.statusMu.Lock()
	if isControl {
		c.controlConnected = true
	}
	c.lastConnectedAt = &now
	c.lastError = ""
	c.statusMu.Unlock()
}

func (c *ReverseClient) setControlDisconnected() {
	c.statusMu.Lock()
	c.controlConnected = false
	c.statusMu.Unlock()
}

func (c *ReverseClient) recordError(msg string) {
	msg = sanitizeReverseError(msg, c.cfg.Token, c.cfg.BuildToken, c.cfg.URL, c.redactedURL)
	c.statusMu.Lock()
	c.lastError = msg
	c.statusMu.Unlock()
}

var (
	reURLUserinfo = regexp.MustCompile(`(?i)\b((?:ws|wss|http|https)://)[^/\s@]+@`)
	reURLQuery    = regexp.MustCompile(`(?i)\b((?:ws|wss|http|https)://[^\s?"']+)\?[^\s"']+`)
)

func sanitizeReverseError(msg, token, buildToken, rawURL, redactedURL string) string {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return ""
	}
	if rawURL != "" && redactedURL != "" {
		if rawURL != redactedURL {
			msg = strings.ReplaceAll(msg, rawURL, redactedURL)
		}
		if u, err := url.Parse(rawURL); err == nil {
			// coder/websocket rewrites ws:// -> http:// and wss:// -> https://
			// before calling http.Client.Do, so scrub those variants too.
			httpCopy := *u
			switch strings.ToLower(httpCopy.Scheme) {
			case "ws":
				httpCopy.Scheme = "http"
			case "wss":
				httpCopy.Scheme = "https"
			}
			if alt := httpCopy.String(); alt != "" && alt != redactedURL {
				msg = strings.ReplaceAll(msg, alt, redactedURL)
			}
			if u.User != nil {
				if userInfo := u.User.String(); userInfo != "" {
					msg = strings.ReplaceAll(msg, userInfo+"@", "")
				}
				if pw, ok := u.User.Password(); ok && pw != "" {
					msg = strings.ReplaceAll(msg, pw, "[redacted]")
				}
			}
			if u.RawQuery != "" {
				msg = strings.ReplaceAll(msg, "?"+u.RawQuery, "")
				msg = strings.ReplaceAll(msg, u.RawQuery, "[redacted]")
			}
		}
	}
	msg = reURLUserinfo.ReplaceAllString(msg, "$1")
	msg = reURLQuery.ReplaceAllString(msg, "$1")
	if token != "" {
		msg = strings.ReplaceAll(msg, token, "[redacted]")
	}
	if buildToken != "" && buildToken != DefaultBuildToken {
		msg = strings.ReplaceAll(msg, buildToken, "[redacted]")
	}
	if len(msg) > 240 {
		msg = msg[:240]
	}
	return msg
}

func (c *ReverseClient) runnerConfig() taskRunnerConfig {
	return taskRunnerConfig{
		UploadEnabled:      c.cfg.UploadEnabled,
		MaxConcurrentNodes: c.cfg.MaxConcurrentNodes,
		Version:            c.cfg.Version,
		BackendID:          c.cfg.BackendID,
		Executor:           c.cfg.Executor,
		Now:                c.cfg.Now,
	}
}

func (c *ReverseClient) dialAndHandshake(ctx context.Context, role string) (*websocket.Conn, ReverseAck, error) {
	dialCtx, cancelDial := context.WithTimeout(ctx, 10*time.Second)
	conn, _, err := websocket.Dial(dialCtx, c.cfg.URL, &websocket.DialOptions{
		HTTPClient: c.httpClient,
	})
	cancelDial()
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) && urlErr.Err != nil {
			err = urlErr.Err
		}
		return nil, ReverseAck{}, fmt.Errorf("connect failed: %v", err)
	}
	conn.SetReadLimit(maxMessageBytes)

	nonce := newTaskID()
	ts := c.cfg.Now().Unix()
	sign := signRequest(c.cfg.Token, c.cfg.BuildToken, fmt.Sprintf("reverse-hello|%s|%d", nonce, ts))
	hello := ReverseHello{
		Type:      "hello",
		Protocol:  ReverseProtocolV1,
		Nonce:     nonce,
		Timestamp: ReverseTimestamp(ts),
		Sign:      sign,
		Role:      role,
		Version:   c.cfg.Version,
		Name:      c.cfg.ID,
	}

	hsCtx, cancelHS := context.WithTimeout(ctx, 10*time.Second)
	defer cancelHS()
	if err := wsjson.Write(hsCtx, conn, hello); err != nil {
		conn.CloseNow()
		return nil, ReverseAck{}, errors.New("failed to send reverse hello")
	}

	var ack ReverseAck
	if err := wsjson.Read(hsCtx, conn, &ack); err != nil {
		conn.CloseNow()
		return nil, ReverseAck{}, errors.New("reverse peer rejected handshake or disconnected")
	}
	expectedAckSign := signRequest(c.cfg.Token, c.cfg.BuildToken, sign)
	if ack.Type != "ack" || ack.Protocol != ReverseProtocolV1 ||
		subtle.ConstantTimeCompare([]byte(ack.Sign), []byte(expectedAckSign)) != 1 {
		conn.CloseNow()
		return nil, ReverseAck{}, errors.New("reverse handshake authentication failed")
	}
	return conn, ack, nil
}

func (c *ReverseClient) effectiveHeartbeat(ackSec int) time.Duration {
	if c.cfg.HeartbeatInterval > 0 {
		return c.cfg.HeartbeatInterval
	}
	if ackSec > 0 {
		return time.Duration(ackSec) * time.Second
	}
	return 30 * time.Second
}

func (c *ReverseClient) runControlLoop(ctx context.Context) {
	backoff := c.cfg.MinBackoff
	for {
		if ctx.Err() != nil {
			return
		}
		conn, ack, err := c.dialAndHandshake(ctx, "control")
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			c.recordError(err.Error())
			if !sleepWithJitter(ctx, backoff) {
				return
			}
			backoff = nextBackoff(backoff, c.cfg.MaxBackoff)
			continue
		}

		backoff = c.cfg.MinBackoff
		c.markConnected(true)
		if ack.Pool > 0 {
			c.setPoolTarget(ack.Pool)
		}
		hb := c.effectiveHeartbeat(ack.Heartbeat)
		c.serveControlConn(ctx, conn, hb)
		c.setControlDisconnected()
		conn.CloseNow()

		if ctx.Err() != nil {
			return
		}
		if !sleepWithJitter(ctx, backoff) {
			return
		}
	}
}

func (c *ReverseClient) serveControlConn(ctx context.Context, conn *websocket.Conn, hb time.Duration) {
	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var writeMu sync.Mutex
	writeJSON := func(v any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, wcancel := context.WithTimeout(connCtx, 10*time.Second)
		defer wcancel()
		return wsjson.Write(wctx, conn, v)
	}

	pingDone := make(chan struct{})
	go func() {
		defer close(pingDone)
		ticker := time.NewTicker(hb)
		defer ticker.Stop()
		for {
			select {
			case <-connCtx.Done():
				return
			case <-ticker.C:
				pctx, pcancel := context.WithTimeout(connCtx, 10*time.Second)
				err := conn.Ping(pctx)
				pcancel()
				if err != nil {
					c.recordError("control heartbeat timeout")
					cancel()
					return
				}
			}
		}
	}()

	for {
		var msg ReverseControlMsg
		if err := wsjson.Read(connCtx, conn, &msg); err != nil {
			if ctx.Err() == nil && connCtx.Err() == nil {
				c.recordError("control channel disconnected")
			}
			cancel()
			<-pingDone
			return
		}
		switch strings.ToLower(strings.TrimSpace(msg.Type)) {
		case "scale":
			target := c.setPoolTarget(msg.Pool)
			ack := ReverseScaleAck{
				Type: "scale",
				Seq:  msg.Seq,
				Pool: target,
			}
			if err := writeJSON(ack); err != nil {
				c.recordError("failed to acknowledge scale command")
				cancel()
				<-pingDone
				return
			}
		case "ping", "heartbeat":
			if err := writeJSON(ReverseControlMsg{Type: "pong", Timestamp: c.cfg.Now().Unix()}); err != nil {
				cancel()
				<-pingDone
				return
			}
		case "error":
			if msg.Error != "" {
				c.recordError(msg.Error)
			}
			cancel()
			<-pingDone
			return
		}
	}
}

func (c *ReverseClient) runPoolManager(ctx context.Context) {
	type workerHandle struct {
		cancel context.CancelFunc
	}
	var (
		workers []workerHandle
		poolWG  sync.WaitGroup
	)
	reconcile := func() {
		target := c.currentPoolTarget()
		for len(workers) < target {
			wCtx, wCancel := context.WithCancel(ctx)
			workers = append(workers, workerHandle{cancel: wCancel})
			poolWG.Add(1)
			go func() {
				defer poolWG.Done()
				c.runSessionWorker(wCtx)
			}()
		}
		for len(workers) > target {
			last := workers[len(workers)-1]
			workers = workers[:len(workers)-1]
			last.cancel()
		}
	}

	reconcile()
	for {
		select {
		case <-ctx.Done():
			for _, w := range workers {
				w.cancel()
			}
			poolWG.Wait()
			return
		case <-c.poolChanged:
			reconcile()
		}
	}
}

func (c *ReverseClient) runSessionWorker(ctx context.Context) {
	backoff := c.cfg.MinBackoff
	for {
		if ctx.Err() != nil {
			return
		}
		conn, ack, err := c.dialAndHandshake(ctx, "session")
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			c.recordError(err.Error())
			if !sleepWithJitter(ctx, backoff) {
				return
			}
			backoff = nextBackoff(backoff, c.cfg.MaxBackoff)
			continue
		}

		backoff = c.cfg.MinBackoff
		c.activeSessions.Add(1)
		c.markConnected(false)
		hb := c.effectiveHeartbeat(ack.Heartbeat)
		servedTask := c.serveSingleSession(ctx, conn, hb)
		c.activeSessions.Add(-1)
		conn.CloseNow()

		if ctx.Err() != nil {
			return
		}
		// Immediately replenish the pool after completing a task; apply a short
		// backoff only when the idle session dropped unexpectedly.
		if !servedTask {
			if !sleepWithJitter(ctx, backoff) {
				return
			}
			backoff = nextBackoff(backoff, c.cfg.MaxBackoff)
		}
	}
}

func (c *ReverseClient) serveSingleSession(ctx context.Context, conn *websocket.Conn, hb time.Duration) bool {
	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	sess := &session{conn: conn, now: c.cfg.Now}

	// Keep a dedicated conn.Read pump running for the entire session lifetime
	// (including while runCompatTask executes) so coder/websocket consumes
	// Pong/Close frames for concurrent conn.Ping heartbeats and cancels
	// connCtx immediately if the peer disconnects or cancels the task.
	frames := make(chan []byte, 4)
	var dispatched atomic.Bool
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer close(frames)
		defer cancel()
		for {
			messageType, data, err := conn.Read(connCtx)
			if err != nil {
				return
			}
			if messageType != websocket.MessageText {
				continue
			}
			if kind := inspectReverseKeepalive(data); kind != "" {
				if kind == "ping" || kind == "heartbeat" {
					_ = sess.write(ReverseControlMsg{Type: "pong", Timestamp: c.cfg.Now().Unix()})
				}
				continue
			}
			if dispatched.Load() {
				// Ignore unexpected extra text frames while a task is already
				// running on this single-task session; keep pumping Pong/Close.
				continue
			}
			select {
			case frames <- data:
			case <-connCtx.Done():
				return
			}
		}
	}()

	// Periodic WebSocket ping keepalive while idle or executing.
	pingDone := make(chan struct{})
	go func() {
		defer close(pingDone)
		ticker := time.NewTicker(hb)
		defer ticker.Stop()
		for {
			select {
			case <-connCtx.Done():
				return
			case <-ticker.C:
				pctx, pcancel := context.WithTimeout(connCtx, 10*time.Second)
				err := conn.Ping(pctx)
				pcancel()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()
	defer func() {
		cancel()
		<-pingDone
		<-readDone
	}()

	var data []byte
	select {
	case <-connCtx.Done():
		return false
	case frame, ok := <-frames:
		if !ok {
			return false
		}
		data = frame
	}
	dispatched.Store(true)

	var req Request
	if err := json.Unmarshal(data, &req); err != nil {
		sess.writeError("", "invalid request")
		_ = conn.Close(websocket.StatusPolicyViolation, "invalid request")
		return false
	}
	if !verifyChallenge(req, c.cfg.Token, c.cfg.BuildToken) {
		sess.writeError("", errInvalidToken)
		_ = conn.Close(websocket.StatusPolicyViolation, "unauthorized")
		return false
	}
	req.Challenge = ""
	if uploadRequested(req.Options.Matrices) && !c.cfg.UploadEnabled {
		sess.writeError("", errUploadDisabled)
		_ = conn.Close(websocket.StatusPolicyViolation, "upload disabled")
		return true
	}
	taskID := c.cfg.IDGenerator()
	runCompatTask(connCtx, c.runnerConfig(), sess, taskID, req)
	_ = conn.Close(websocket.StatusNormalClosure, "task completed")
	return true
}

func nextBackoff(cur, maxBackoff time.Duration) time.Duration {
	next := cur * 2
	if next > maxBackoff {
		next = maxBackoff
	}
	return next
}

func sleepWithJitter(ctx context.Context, base time.Duration) bool {
	if base <= 0 {
		return ctx.Err() == nil
	}
	// Apply ±20% jitter using crypto/rand so concurrent sessions do not stampede.
	var raw [8]byte
	jitter := base
	if _, err := rand.Read(raw[:]); err == nil {
		frac := float64(binary.LittleEndian.Uint64(raw[:])%1000) / 1000.0 // [0, 1)
		factor := 0.8 + 0.4*frac                                         // [0.8, 1.2)
		jitter = time.Duration(float64(base) * factor)
	}
	timer := time.NewTimer(jitter)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
