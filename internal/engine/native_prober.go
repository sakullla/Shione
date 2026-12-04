package engine

import (
	"context"
	"errors"
	"io"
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
	client := path.HTTPClient(req.Timeout)
	defer client.CloseIdleConnections()
	return doFetchWithClient(ctx, client, req)
}

func doFetchWithClient(ctx context.Context, client *http.Client, req FetchRequest) (FetchResult, error) {
	method := req.Method
	if method == "" {
		method = http.MethodGet
	}
	var reader io.Reader
	if req.Body != "" {
		reader = strings.NewReader(req.Body)
	} else if req.BodyBytes > 0 {
		reader = &bodyGenerator{remaining: req.BodyBytes, seed: uploadPattern}
	}
	httpReq, err := http.NewRequestWithContext(ctx, method, req.URL, reader)
	if err != nil {
		return FetchResult{}, err
	}
	for name, value := range req.Header {
		httpReq.Header.Set(name, value)
	}
	if httpReq.Header.Get("User-Agent") == "" {
		httpReq.Header.Set("User-Agent", defaultUserAgent)
	}
	if httpReq.Header.Get("Accept-Language") == "" {
		httpReq.Header.Set("Accept-Language", defaultAcceptLanguage)
	}
	copyClient := *client
	if !req.shouldFollowRedirects() {
		copyClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	} else {
		maxRedir := req.MaxRedirects
		if maxRedir <= 0 {
			maxRedir = DefaultMaxRedirects
		}
		copyClient.CheckRedirect = func(_ *http.Request, via []*http.Request) error {
			if len(via) > maxRedir {
				return http.ErrUseLastResponse
			}
			return nil
		}
	}
	result := FetchResult{Proto: "http/1.1", FinalURL: req.URL}
	resp, err := copyClient.Do(httpReq)
	if err != nil {
		// The node path wraps every dial failure with ErrNodeUnavailable, and
		// net/http wraps that in *url.Error. errors.Is traverses both, so the
		// attribution does not depend on the concrete *net.OpError shape.
		if isNodeError(err) {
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
	if resp.Request != nil && resp.Request.URL != nil {
		result.FinalURL = resp.Request.URL.String()
		result.Host = resp.Request.URL.Hostname()
	}
	result.Length = len(buf)
	result.Hash = hashBytes(buf)
	result.Body = string(buf)
	result.Header = make(map[string]string, len(resp.Header))
	for name, values := range resp.Header {
		result.Header[http.CanonicalHeaderKey(name)] = strings.Join(values, "\n")
	}
	if readErr != nil {
		result.Err = readErr
	}
	return result, nil
}

// fmtNodeError strips the *url.Error wrapper (and the node-path marker) so the
// message shows the underlying adapter failure.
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

// defaultAcceptLanguage is sent when a request does not specify Accept-Language.
const defaultAcceptLanguage = "en-US,en;q=0.9"
