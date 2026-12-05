package compat

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

type reverseJob struct {
	ctx  context.Context
	req  Request
	done chan reverseReply
}
type reverseReply struct {
	result *TaskResult
	err    error
}

func (c *SlaveClient) reverseExchange(ctx context.Context, r Request) (*TaskResult, error) {
	j := reverseJob{ctx, r, make(chan reverseReply, 1)}
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	select {
	case c.reverseJobs <- j:
	case <-c.clientCtx.Done():
		return nil, rejected("slave client closed")
	case <-wait.Done():
		return nil, rejected("no connected reverse slave session")
	}
	select {
	case v := <-j.done:
		return v.result, v.err
	case <-c.clientCtx.Done():
		return nil, rejected("slave client closed")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// ReverseHandler accepts authenticated msr-v1 sessions. One session serves
// one task; miaospeed replenishes its connection pool after disconnection.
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
		conn, err := websocket.Accept(w, r, nil)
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
		var hello struct {
			Type, Protocol, Nonce, Sign, Role string
			Timestamp                         int64
		}
		if wsjson.Read(auth, conn, &hello) != nil {
			return
		}
		now := time.Now().Unix()
		if hello.Type != "hello" || hello.Protocol != "msr-v1" || hello.Nonce == "" || hello.Role != "" || hello.Timestamp < now-90 || hello.Timestamp > now+90 {
			return
		}
		expected := signRequest(c.config.Token, c.config.BuildToken, fmt.Sprintf("reverse-hello|%s|%d", hello.Nonce, hello.Timestamp))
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
			c.nonces[hello.Nonce] = hello.Timestamp + 91
		}
		c.nonceMu.Unlock()
		if replayed {
			return
		}
		ack := map[string]any{"Type": "ack", "Protocol": "msr-v1", "Sign": signRequest(c.config.Token, c.config.BuildToken, hello.Sign), "Version": "1", "Name": "Shione", "Timestamp": now, "SessionID": newTaskID(), "Pool": 1}
		if wsjson.Write(auth, conn, ack) != nil {
			return
		}
		end()
		if c.reverseActive.Add(1) == 1 {
			c.notifyReverseState(true)
		}
		defer func() {
			if c.reverseActive.Add(-1) == 0 {
				c.notifyReverseState(false)
			}
		}()
		conn.SetReadLimit(maxMessageBytes)
		frames := make(chan Response)
		go func() {
			defer close(frames)
			for {
				var f Response
				if wsjson.Read(ctx, conn, &f) != nil {
					return
				}
				select {
				case frames <- f:
				case <-ctx.Done():
					return
				}
			}
		}()
		var j reverseJob
		select {
		case <-ctx.Done():
			return
		case <-frames:
			return
		case j = <-c.reverseJobs:
		}
		reply := reverseReply{err: errors.New("reverse slave disconnected before final result")}
		defer func() { j.done <- reply }()
		if wsjson.Write(j.ctx, conn, j.req) != nil {
			return
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-j.ctx.Done():
				return
			case f, ok := <-frames:
				if !ok {
					return
				}
				if f.Error != "" {
					reply.err = slaveError(f.Error)
					return
				}
				if f.Result != nil {
					reply = reverseReply{result: f.Result}
					return
				}
			}
		}
	})
}
