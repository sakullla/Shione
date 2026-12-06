package engine

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/tideecho/tideecho/internal/nodes"
)

// ErrNodeUnavailable is the internal marker wrapped around every node
// failure. It never surfaces as a direct fallback; it only marks the owner.
var ErrNodeUnavailable = errors.New("node unavailable")

// nodeUnavailableError marks a dial failure through the node. It matches
// ErrNodeUnavailable through errors.Is while keeping the adapter cause
// reachable through errors.Unwrap/errors.As, so attribution never depends on
// the concrete error shape the adapter returns.
type nodeUnavailableError struct {
	cause error
}

func (e *nodeUnavailableError) Error() string {
	return ErrNodeUnavailable.Error() + ": " + e.cause.Error()
}

func (e *nodeUnavailableError) Unwrap() error { return e.cause }

func (e *nodeUnavailableError) Is(target error) bool { return target == ErrNodeUnavailable }

func nodeUnavailable(cause error) error { return &nodeUnavailableError{cause: cause} }

// NodePath is the only way detection traffic leaves this package:
//
//	DialContext   TCP connection to address through the node (HTTP, SSH, SMTP)
//	DialPacket    connected UDP session through the node
//	HTTPClient    an HTTP client whose transport dials every connection
//	              through DialContext (no proxy env, no direct fallback)
//
// A NodePath never retries through another path on failure.
type NodePath interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
	DialPacket(ctx context.Context, network, address string) (net.Conn, error)
	HTTPClient(timeout time.Duration) *http.Client
	// TLSClient returns an HTTP client with the same node dialing but a
	// caller-provided TLS configuration (used only to verify the download
	// target's certificate chain; traffic still goes through the node).
	TLSClient(timeout time.Duration, cfg *tls.Config) *http.Client
	// Describe returns a short backend-visible identity (protocol, server),
	// never credentials.
	Describe() string
	// SupportsUDP reports the adapter capability hint.
	SupportsUDP() bool
}

// PacketListener is an optional extension of NodePath that opens an unconnected
// net.PacketConn through the node, allowing multi-peer UDP protocols such as
// STUN (RFC 5780) to exchange datagrams with primary and alternate server
// addresses over one NAT mapping.
type PacketListener interface {
	ListenPacket(ctx context.Context, network, initialAddr string) (net.PacketConn, error)
}

// nodePath is the production NodePath backed by one core nodes.Node.
type nodePath struct {
	node *nodes.Node
}

// NewNodePath returns the production path for a built core node. All calls are
// forwarded to nodes.Node.DialTCP / DialUDP; there is no other dialer here.
func NewNodePath(node *nodes.Node) NodePath { return &nodePath{node: node} }

var (
	_ NodePath       = (*nodePath)(nil)
	_ PacketListener = (*nodePath)(nil)
)

func (p *nodePath) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	switch network {
	case "tcp", "tcp4", "tcp6":
		conn, err := p.node.DialTCP(ctx, address)
		if err != nil {
			// Wrap (not flatten) the adapter error: errors.Is still matches
			// ErrNodeUnavailable while the underlying cause stays inspectable.
			return nil, nodeUnavailable(err)
		}
		return conn, nil
	default:
		return nil, nodeUnavailable(fmt.Errorf("unsupported network %q", network))
	}
}

func (p *nodePath) DialPacket(ctx context.Context, network, address string) (net.Conn, error) {
	switch network {
	case "udp", "udp4", "udp6":
		conn, err := p.node.DialUDP(ctx, address)
		if err != nil {
			if errors.Is(err, nodes.ErrUDPUnsupported) {
				return nil, err
			}
			return nil, nodeUnavailable(err)
		}
		return conn, nil
	default:
		return nil, nodeUnavailable(fmt.Errorf("unsupported network %q", network))
	}
}

func (p *nodePath) ListenPacket(ctx context.Context, network, initialAddr string) (net.PacketConn, error) {
	switch network {
	case "udp", "udp4", "udp6":
		pc, err := p.node.ListenPacket(ctx, initialAddr)
		if err != nil {
			if errors.Is(err, nodes.ErrUDPUnsupported) {
				return nil, err
			}
			return nil, nodeUnavailable(err)
		}
		return pc, nil
	default:
		return nil, nodeUnavailable(fmt.Errorf("unsupported network %q", network))
	}
}

func (p *nodePath) HTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			// Every connection, including redirects, is dialed through the node.
			DialContext: p.DialContext,
			Proxy:       nil,
			// Independent dials per request keep latency samples honest.
			DisableKeepAlives: true,
		},
		Timeout: timeout,
	}
}

func (p *nodePath) TLSClient(timeout time.Duration, cfg *tls.Config) *http.Client {
	transport := &http.Transport{
		DialContext:       p.DialContext,
		TLSClientConfig:   cfg,
		Proxy:             nil,
		DisableKeepAlives: true,
	}
	return &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

func (p *nodePath) Describe() string {
	return p.node.Protocol() + "://" + p.node.Info.Server
}

func (p *nodePath) SupportsUDP() bool { return p.node.SupportsUDP() }
