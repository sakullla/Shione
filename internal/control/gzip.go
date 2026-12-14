package control

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

const gzipMinBytes = 1024

var gzipWriterPool = sync.Pool{
	New: func() any {
		w, err := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
		if err != nil {
			panic(err)
		}
		return w
	},
}

// GzipMiddleware transparently compresses compressible responses (>= 1024 B)
// when the client sends Accept-Encoding: gzip. Streaming SSE responses,
// WebSocket upgrades, binary/image payloads and already-encoded responses are
// passed through untouched.
func GzipMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead ||
			!acceptsGzip(r.Header.Get("Accept-Encoding")) ||
			r.Header.Get("Upgrade") != "" ||
			strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/event-stream") ||
			strings.HasSuffix(r.URL.Path, "/events") {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzipResponseWriter{ResponseWriter: w}
		defer gw.finish()
		next.ServeHTTP(gw, r)
	})
}

func acceptsGzip(header string) bool {
	if header == "" {
		return false
	}
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		enc, params, hasParams := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(enc), "gzip") {
			continue
		}
		if !hasParams {
			return true
		}
		q := 1.0
		for _, param := range strings.Split(params, ";") {
			k, v, ok := strings.Cut(param, "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(k), "q") {
				continue
			}
			parsed, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			if err != nil {
				q = 0
			} else {
				q = parsed
			}
			break
		}
		return q > 0
	}
	return false
}

func isCompressibleContentType(ct string) bool {
	ct = strings.ToLower(strings.TrimSpace(ct))
	if idx := strings.IndexByte(ct, ';'); idx >= 0 {
		ct = strings.TrimSpace(ct[:idx])
	}
	if ct == "" {
		return true
	}
	if ct == "text/event-stream" {
		return false
	}
	if strings.HasPrefix(ct, "image/") {
		return ct == "image/svg+xml"
	}
	if strings.HasPrefix(ct, "video/") || strings.HasPrefix(ct, "audio/") || strings.HasPrefix(ct, "font/") {
		return false
	}
	switch ct {
	case "application/gzip", "application/x-gzip", "application/zip",
		"application/octet-stream", "application/wasm", "application/pdf":
		return false
	}
	return strings.HasPrefix(ct, "text/") ||
		strings.HasPrefix(ct, "application/json") ||
		strings.HasPrefix(ct, "application/javascript") ||
		strings.HasPrefix(ct, "application/xml") ||
		strings.HasSuffix(ct, "+json") ||
		strings.HasSuffix(ct, "+xml")
}

func appendVary(h http.Header, value string) {
	for _, existing := range h.Values("Vary") {
		for _, part := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(part), value) {
				return
			}
		}
	}
	h.Add("Vary", value)
}

type gzipResponseWriter struct {
	http.ResponseWriter
	status  int
	decided bool
	useGzip bool
	gz      *gzip.Writer
	buf     bytes.Buffer
}

func (g *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return g.ResponseWriter
}

func (g *gzipResponseWriter) WriteHeader(code int) {
	if g.decided {
		return
	}
	g.status = code
	if code == http.StatusNoContent || code == http.StatusNotModified || (code >= 100 && code < 200) {
		g.decided = true
		g.ResponseWriter.WriteHeader(code)
		return
	}
	if g.Header().Get("Content-Encoding") != "" || !isCompressibleContentType(g.Header().Get("Content-Type")) {
		g.decided = true
		g.ResponseWriter.WriteHeader(code)
	}
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	if g.status == 0 {
		g.status = http.StatusOK
	}
	if !g.decided {
		if g.Header().Get("Content-Encoding") != "" {
			g.flushRaw()
			return g.ResponseWriter.Write(p)
		}
		ct := g.Header().Get("Content-Type")
		if ct == "" && g.buf.Len()+len(p) > 0 {
			// Wait until buffer is available or detect on combined bytes.
		}
		if ct != "" && !isCompressibleContentType(ct) {
			g.flushRaw()
			return g.ResponseWriter.Write(p)
		}
		if g.buf.Len()+len(p) < gzipMinBytes {
			return g.buf.Write(p)
		}
		if ct == "" {
			sample := p
			if g.buf.Len() > 0 {
				var combined bytes.Buffer
				combined.Write(g.buf.Bytes())
				if len(p) > 512 {
					combined.Write(p[:512])
				} else {
					combined.Write(p)
				}
				sample = combined.Bytes()
			}
			ct = http.DetectContentType(sample)
			g.Header().Set("Content-Type", ct)
		}
		if !isCompressibleContentType(ct) {
			g.flushRaw()
			return g.ResponseWriter.Write(p)
		}
		g.startGzip()
	}
	if g.useGzip {
		return g.gz.Write(p)
	}
	return g.ResponseWriter.Write(p)
}

func (g *gzipResponseWriter) Flush() {
	if !g.decided {
		g.flushRaw()
	} else if g.useGzip && g.gz != nil {
		_ = g.gz.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (g *gzipResponseWriter) startGzip() {
	g.decided = true
	g.useGzip = true
	g.Header().Del("Content-Length")
	g.Header().Set("Content-Encoding", "gzip")
	appendVary(g.Header(), "Accept-Encoding")
	if g.status == 0 {
		g.status = http.StatusOK
	}
	g.ResponseWriter.WriteHeader(g.status)
	zw := gzipWriterPool.Get().(*gzip.Writer)
	zw.Reset(g.ResponseWriter)
	g.gz = zw
	if g.buf.Len() > 0 {
		_, _ = g.gz.Write(g.buf.Bytes())
		g.buf.Reset()
	}
}

func (g *gzipResponseWriter) flushRaw() {
	if g.decided {
		return
	}
	g.decided = true
	g.useGzip = false
	if g.status == 0 {
		g.status = http.StatusOK
	}
	g.ResponseWriter.WriteHeader(g.status)
	if g.buf.Len() > 0 {
		_, _ = g.ResponseWriter.Write(g.buf.Bytes())
		g.buf.Reset()
	}
}

func (g *gzipResponseWriter) finish() {
	if !g.decided {
		if g.buf.Len() == 0 && g.status == 0 {
			return
		}
		g.flushRaw()
		return
	}
	if g.useGzip && g.gz != nil {
		_ = g.gz.Close()
		g.gz.Reset(io.Discard)
		gzipWriterPool.Put(g.gz)
		g.gz = nil
	}
}
