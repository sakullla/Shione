package engine

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
)

// tlsVerifyItem checks the certificate chain of the speedtest (download)
// target when accessed through the node. When the download target is an
// http:// endpoint no TLS is used and the item is trivially available.
func tlsVerifyItem(ctx context.Context, r *run, item model.TestItem) model.Measurement {
	base := r.base(item)
	target := r.engine.target(PurposeSpeedtest)
	if target == nil {
		target = r.engine.target(PurposeDownload)
	}
	if target == nil {
		return fail(base, model.OwnerBackend, "no speedtest target configured")
	}
	if strings.HasPrefix(target.URL, "http://") {
		m := okText(base, "available (target is http, no TLS)")
		m.HasValue = true
		return m
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, target.URL, nil)
	if err != nil {
		return fail(base, model.OwnerInput, err.Error())
	}
	client := r.path.TLSClient(r.engine.Config.SingleTimeout, &tls.Config{MinVersion: tls.VersionTLS12})
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		if isNodeError(err) {
			return fail(base, model.OwnerNode, "tls handshake through node failed to connect: "+err.Error())
		}
		if isDeadline(err) {
			m := fail(base, model.OwnerTarget, "tls handshake timed out: "+err.Error())
			m.Status = model.StatusTimeout
			return m
		}
		return restricted(base, "tls verification failed: "+tlsReason(err), "")
	}
	_ = resp.Body.Close()
	m := okText(base, fmt.Sprintf("available (TLS %s, HTTP %d)", tlsVersionName(resp.TLS), resp.StatusCode))
	m.HasValue = true
	return m
}

func tlsReason(err error) string {
	text := err.Error()
	switch {
	case strings.Contains(text, "certificate"):
		return "certificate chain or hostname rejected"
	case strings.Contains(text, "handshake"):
		return "tls handshake rejected"
	default:
		return "tls error"
	}
}

func tlsVersionName(state *tls.ConnectionState) string {
	if state == nil {
		return "unknown"
	}
	switch state.Version {
	case tls.VersionTLS13:
		return "1.3"
	case tls.VersionTLS12:
		return "1.2"
	case tls.VersionTLS11:
		return "1.1"
	case tls.VersionTLS10:
		return "1.0"
	default:
		return "unknown"
	}
}
