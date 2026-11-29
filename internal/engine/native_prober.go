package engine

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// serviceProbe is the native Prober. It obtains its client only from
// path.HTTPClient, whose transport dials through the node path, so no code
// path from a probe reaches a direct connection.
type serviceProbe struct{}

func (p *serviceProbe) Fetch(ctx context.Context, path NodePath, req FetchRequest) (FetchResult, error) {
	if path == nil {
		return FetchResult{}, errors.New("no node path")
	}
	var reader io.Reader
	if req.BodyBytes > 0 || req.Method == http.MethodPost || req.Method == http.MethodPut {
		reader = &bodyGenerator{remaining: req.BodyBytes, seed: uploadPattern}
	}
	httpReq, err := http.NewRequestWithContext(ctx, req.Method, req.URL, reader)
	if err != nil {
		return FetchResult{}, err
	}
	for name, value := range req.Header {
		httpReq.Header.Set(name, value)
	}
	if httpReq.Header.Get("User-Agent") == "" {
		httpReq.Header.Set("User-Agent", defaultUserAgent)
	}
	client := path.HTTPClient(req.Timeout)
	defer client.CloseIdleConnections()
	result := FetchResult{Proto: "http/1.1"}
	resp, err := client.Do(httpReq)
	if err != nil {
		if isTransportDialError(err) {
			result.NodeErr = fmtNodeError(err)
		}
		result.Err = err
		return result, err
	}
	defer resp.Body.Close()
	limit := req.MaxBytes
	if limit <= 0 {
		limit = 1 << 20
	}
	buf, readErr := io.ReadAll(io.LimitReader(resp.Body, limit))
	result.StatusCode = resp.StatusCode
	result.Proto = resp.Proto
	result.Length = len(buf)
	result.Hash = hashBytes(buf)
	result.Body = string(buf)
	result.Header = map[string]string{}
	for name := range resp.Header {
		if name == "X-Cache" || name == "Set-Cookie" {
			result.Header[name] = strings.Join(resp.Header.Values(name), "\n")
		}
	}
	if readErr != nil {
		result.Err = readErr
	}
	return result, nil
}

// isTransportDialError distinguishes "could not connect through the node"
// (attributed to the node) from HTTP-level errors after the connection
// existed (attributed to the check/target).
func isTransportDialError(err error) bool {
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		return opErr.Op == "dial" || opErr.Op == "proxyconnect"
	}
	return false
}

func fmtNodeError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

// bodyGenerator streams deterministic upload bytes without allocating the
// whole payload.
type bodyGenerator struct {
	remaining int64
	seed      int
}

func (b *bodyGenerator) Read(p []byte) (int, error) {
	if b.remaining <= 0 {
		return 0, io.EOF
	}
	n := int64(len(p))
	if n > b.remaining {
		n = b.remaining
	}
	for i := int64(0); i < n; i++ {
		p[i] = byte((int64(b.seed) + b.remaining - i) % 251)
	}
	b.remaining -= n
	return int(n), nil
}

// uploadPattern seeds the deterministic upload stream.
const uploadPattern = 17

// defaultUserAgent is sent when a service does not override it.
const defaultUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
