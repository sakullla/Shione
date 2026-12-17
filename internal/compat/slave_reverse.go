package compat

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

var errReverseBusy = errors.New("all reverse slave sessions are currently busy")

type reverseJob struct {
	ctx        context.Context
	req        Request
	onProgress func(Response)
	done       chan reverseReply
}

type reverseReply struct {
	result  *TaskResult
	version string
	err     error
}

// ScaleReversePool updates the desired msr-v1 session pool size (clamped 1..16)
// and pushes a ReverseScale command to any connected reverse control channel.
func (c *SlaveClient) ScaleReversePool(pool int) error {
	if c == nil {
		return nil
	}
	target := clampPoolSize(pool)
	c.desiredPool.Store(int32(target))

	c.controlMu.Lock()
	defer c.controlMu.Unlock()
	for _, ch := range c.controlPeers {
		select {
		case ch <- target:
		default:
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- target:
			default:
			}
		}
	}
	return nil
}

func (c *SlaveClient) reverseHeartbeat() time.Duration {
	if c.reverseHeartbeatOverride > 0 {
		return c.reverseHeartbeatOverride
	}
	return 30 * time.Second
}

func (c *SlaveClient) reverseExchangeStream(ctx context.Context, r Request, onProgress func(Response)) (*TaskResult, string, error) {
	return c.reverseExchangeStreamWithWait(ctx, r, onProgress, 10*time.Second)
}

func (c *SlaveClient) reverseExchangeStreamWithWait(
	ctx context.Context,
	r Request,
	onProgress func(Response),
	waitTimeout time.Duration,
) (*TaskResult, string, error) {
	if c.clientCtx.Err() != nil {
		return nil, "", rejected("slave client closed")
	}
	if waitTimeout <= 0 {
		waitTimeout = 10 * time.Second
	}
	j := reverseJob{
		ctx:        ctx,
		req:        r,
		onProgress: onProgress,
		done:       make(chan reverseReply, 1),
	}
	wait, cancel := context.WithTimeout(ctx, waitTimeout)
	defer cancel()
	select {
	case c.reverseJobs <- j:
	case <-c.clientCtx.Done():
		return nil, "", rejected("slave client closed")
	case <-wait.Done():
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		if c.ReverseConnected() {
			return nil, "", errReverseBusy
		}
		return nil, "", rejected("no connected reverse slave session")
	}
	select {
	case v := <-j.done:
		return v.result, v.version, v.err
	case <-c.clientCtx.Done():
		return nil, "", rejected("slave client closed")
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}
}

// ReverseHandler accepts authenticated msr-v1 control and session WebSocket
// connections. Control connections handle heartbeats and pool scale commands;
// session connections serve one task each and replenish via the reverse peer.
func (c *SlaveClient) ReverseHandler(lifetime context.Context) http.Handler {
	if lifetime == nil {
		lifetime = context.Background()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c.clientCtx.Err() != nil {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path != c.config.Path {
			http.NotFound(w, r)
			return
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
			InsecureSkipVerify: true,
		})
		if err != nil {
			return
		}
		defer conn.CloseNow()

		ctx, cancel := context.WithCancel(lifetime)
		defer cancel()
		cleanup := context.AfterFunc(r.Context(), cancel)
		defer cleanup()
		stopOnClose := context.AfterFunc(c.clientCtx, cancel)
		defer stopOnClose()

		conn.SetReadLimit(8192)
		auth, end := context.WithTimeout(ctx, 5*time.Second)
		defer end()

		var hello ReverseHello
		if wsjson.Read(auth, conn, &hello) != nil {
			return
		}
		role := strings.ToLower(strings.TrimSpace(hello.Role))
		now := time.Now().Unix()
		ts := int64(hello.Timestamp)
		if hello.Type != "hello" ||
			hello.Protocol != ReverseProtocolV1 ||
			strings.TrimSpace(hello.Nonce) == "" ||
			(role != "" && role != "session" && role != "control") ||
			ts < now-90 || ts > now+90 {
			return
		}
		expected := signRequest(c.config.Token, c.config.BuildToken, fmt.Sprintf("reverse-hello|%s|%d", hello.Nonce, ts))
		if subtle.ConstantTimeCompare([]byte(expected), []byte(hello.Sign)) != 1 {
			return
		}

		c.nonceMu.Lock()
		for k, expires := range c.nonces {
			if expires < now {
				delete(c.nonces, k)
			}
		}
		_, replayed := c.nonces[hello.Nonce]
		if !replayed {
			c.nonces[hello.Nonce] = ts + 91
		}
		c.nonceMu.Unlock()
		if replayed {
			return
		}

		if v := strings.TrimSpace(hello.Version); v != "" && c.Version() == "" {
			c.recordVersion(v)
		}

		desired := clampPoolSize(int(c.desiredPool.Load()))
		hbDur := c.reverseHeartbeat()
		hbSec := max(int(hbDur/time.Second), 1)
		ack := ReverseAck{
			Type:      "ack",
			Protocol:  ReverseProtocolV1,
			Sign:      signRequest(c.config.Token, c.config.BuildToken, hello.Sign),
			Version:   "1",
			Name:      "Shione",
			Timestamp: now,
			SessionID: newTaskID(),
			Heartbeat: hbSec,
			Pool:      desired,
			Control:   true,
		}
		if wsjson.Write(auth, conn, ack) != nil {
			return
		}
		end()

		if role == "control" {
			c.serveReverseControl(ctx, conn, hbDur)
			return
		}
		c.serveReverseSession(ctx, conn, hbDur)
	})
}

func (c *SlaveClient) serveReverseControl(ctx context.Context, conn *websocket.Conn, hbDur time.Duration) {
	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	peerID := c.controlSeq.Add(1)
	scaleCh := make(chan int, 1)
	c.controlMu.Lock()
	c.controlPeers[peerID] = scaleCh
	c.controlMu.Unlock()
	c.controlActive.Add(1)
	c.updateReverseState()
	defer func() {
		c.controlActive.Add(-1)
		c.updateReverseState()
		c.controlMu.Lock()
		delete(c.controlPeers, peerID)
		c.controlMu.Unlock()
	}()

	var writeMu sync.Mutex
	writeJSON := func(v any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, wcancel := context.WithTimeout(connCtx, 10*time.Second)
		defer wcancel()
		return wsjson.Write(wctx, conn, v)
	}

	conn.SetReadLimit(64 << 10)
	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer cancel()
		for {
			var msg ReverseControlMsg
			if err := wsjson.Read(connCtx, conn, &msg); err != nil {
				return
			}
			switch strings.ToLower(strings.TrimSpace(msg.Type)) {
			case "ping", "heartbeat":
				if err := writeJSON(ReverseControlMsg{Type: "pong", Timestamp: time.Now().Unix()}); err != nil {
					return
				}
			case "pong", "scale", "scale_ack":
				// Acknowledged control frame.
			case "error":
				return
			}
		}
	}()

	ticker := time.NewTicker(hbDur)
	defer ticker.Stop()

	for {
		select {
		case <-connCtx.Done():
			<-readDone
			return
		case <-readDone:
			return
		case pool := <-scaleCh:
			cmd := ReverseScale{
				Type: "scale",
				Pool: clampPoolSize(pool),
				Seq:  c.controlSeq.Add(1),
			}
			if err := writeJSON(cmd); err != nil {
				cancel()
				<-readDone
				return
			}
		case <-ticker.C:
			pctx, pcancel := context.WithTimeout(connCtx, 10*time.Second)
			err := conn.Ping(pctx)
			pcancel()
			if err != nil {
				cancel()
				<-readDone
				return
			}
		}
	}
}

func (c *SlaveClient) serveReverseSession(ctx context.Context, conn *websocket.Conn, hbDur time.Duration) {
	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	c.reverseActive.Add(1)
	c.updateReverseState()
	defer func() {
		c.reverseActive.Add(-1)
		c.updateReverseState()
	}()

	conn.SetReadLimit(maxMessageBytes)
	var writeMu sync.Mutex
	writeJSON := func(wctx context.Context, v any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return wsjson.Write(wctx, conn, v)
	}

	rawFrames := make(chan json.RawMessage)
	go func() {
		defer close(rawFrames)
		for {
			msgType, data, err := conn.Read(connCtx)
			if err != nil {
				return
			}
			if msgType != websocket.MessageText {
				continue
			}
			select {
			case rawFrames <- json.RawMessage(data):
			case <-connCtx.Done():
				return
			}
		}
	}()

	ticker := time.NewTicker(hbDur)
	defer ticker.Stop()

	// Wait for one dispatched job while handling WebSocket pings and JSON
	// keepalive frames cleanly instead of dropping the idle session.
	var j reverseJob
	for {
		select {
		case <-connCtx.Done():
			return
		case raw, ok := <-rawFrames:
			if !ok {
				return
			}
			if keepaliveKind := inspectReverseKeepalive(raw); keepaliveKind != "" {
				if keepaliveKind == "ping" || keepaliveKind == "heartbeat" {
					wctx, wcancel := context.WithTimeout(connCtx, 5*time.Second)
					_ = writeJSON(wctx, ReverseControlMsg{Type: "pong", Timestamp: time.Now().Unix()})
					wcancel()
				}
				continue
			}
			// Unexpected non-keepalive message before any task was dispatched.
			return
		case <-ticker.C:
			pctx, pcancel := context.WithTimeout(connCtx, 10*time.Second)
			err := conn.Ping(pctx)
			pcancel()
			if err != nil {
				return
			}
		case j = <-c.reverseJobs:
			goto dispatch
		}
	}

dispatch:
	reply := reverseReply{err: errors.New("reverse slave disconnected before final result")}
	defer func() { j.done <- reply }()

	if err := writeJSON(j.ctx, j.req); err != nil {
		if j.ctx.Err() != nil {
			reply.err = j.ctx.Err()
		}
		return
	}

	stall := c.stallTimeoutFor(j.req)
	stallTimer := time.NewTimer(stall)
	defer stallTimer.Stop()
	resetStall := func() {
		if !stallTimer.Stop() {
			select {
			case <-stallTimer.C:
			default:
			}
		}
		stallTimer.Reset(stall)
	}

	var observedVersion string
	for {
		select {
		case <-connCtx.Done():
			return
		case <-j.ctx.Done():
			reply.err = j.ctx.Err()
			return
		case <-stallTimer.C:
			reply.err = errSlaveStalled
			return
		case raw, ok := <-rawFrames:
			if !ok {
				reply.version = observedVersion
				return
			}
			if keepaliveKind := inspectReverseKeepalive(raw); keepaliveKind != "" {
				if keepaliveKind == "ping" || keepaliveKind == "heartbeat" {
					wctx, wcancel := context.WithTimeout(connCtx, 5*time.Second)
					_ = writeJSON(wctx, ReverseControlMsg{Type: "pong", Timestamp: time.Now().Unix()})
					wcancel()
				}
				continue
			}
			var f Response
			if json.Unmarshal(raw, &f) != nil {
				continue
			}
			resetStall()
			if v := strings.TrimSpace(f.MiaoSpeedVersion); v != "" {
				observedVersion = v
				c.recordVersion(v)
			}
			if f.Error != "" {
				reply = reverseReply{version: observedVersion, err: slaveError(f.Error)}
				return
			}
			if f.Progress != nil && j.onProgress != nil {
				j.onProgress(f)
			}
			if f.Result != nil {
				reply = reverseReply{result: f.Result, version: observedVersion}
				return
			}
		}
	}
}

func inspectReverseKeepalive(raw json.RawMessage) string {
	var probe struct {
		Type string `json:"Type"`
	}
	if json.Unmarshal(raw, &probe) != nil {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(probe.Type)) {
	case "ping", "pong", "heartbeat":
		return strings.ToLower(strings.TrimSpace(probe.Type))
	default:
		return ""
	}
}
