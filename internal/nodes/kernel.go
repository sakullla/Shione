// Package nodes builds executable proxy outbounds from raw Mihomo proxy
// configuration using the pinned upstream MetaCubeX Mihomo kernel.
//
// A Node owns exactly one kernel outbound adapter. Nodes never share mutable
// state, so several nodes can dial concurrently from the same process.
package nodes

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/metacubex/mihomo/adapter"
	"github.com/metacubex/mihomo/constant"
	"github.com/tideecho/tideecho/internal/model"
)

// Upstream module and version pinned in go.mod. Keep these constants in sync
// with the requirement when the dependency is upgraded.
const (
	UpstreamModule  = "github.com/metacubex/mihomo"
	UpstreamVersion = "v1.19.34"
	UpstreamSource  = "https://github.com/metacubex/mihomo"
)

// ErrorKind classifies construction and dial errors so callers can report a
// stable reason.
type ErrorKind string

const (
	ErrorInvalidConfig       ErrorKind = "invalid_config"
	ErrorKernelRejected      ErrorKind = "kernel_rejected"
	ErrorUnsupportedProtocol ErrorKind = "protocol_unsupported"
	ErrorUDPUnsupported      ErrorKind = "udp_unsupported"
	ErrorInvalidAddress      ErrorKind = "invalid_address"
	ErrorDial                ErrorKind = "dial_failed"
	ErrorClosed              ErrorKind = "node_closed"
)

var (
	// ErrUnsupportedProtocol means the kernel has no adapter for the protocol.
	ErrUnsupportedProtocol = errors.New("proxy protocol is not supported by the kernel")
	// ErrUDPUnsupported means the node or kernel cannot carry UDP.
	ErrUDPUnsupported = errors.New("udp is not supported by this node")
	// ErrInvalidAddress means the dial target could not be parsed.
	ErrInvalidAddress = errors.New("invalid target address")
)

// Error is the structured error returned by this package.
type Error struct {
	Kind    ErrorKind
	NodeID  string
	Message string
	Err     error
}

func (e *Error) Error() string {
	if e.NodeID == "" {
		return e.Message
	}
	return e.NodeID + ": " + e.Message
}

func (e *Error) Unwrap() error { return e.Err }

// Kernel builds outbounds and reports the compiled-in kernel version.
type Kernel struct{}

// NewKernel returns a stateless kernel facade.
func NewKernel() *Kernel { return &Kernel{} }

// Version returns the actual version identifiers compiled into this binary.
// CoreVersion comes from the upstream constant package; ModuleVersion is read
// from Go build information so a replace directive or upgrade cannot silently
// drift from the recorded constant.
func Version() model.KernelVersion {
	v := model.KernelVersion{
		Name:          constant.Name,
		CoreVersion:   constant.Version,
		BuildTime:     constant.BuildTime,
		ModuleVersion: UpstreamVersion,
		Source:        UpstreamSource,
		GoVersion:     "",
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		v.GoVersion = info.GoVersion
		for _, dep := range info.Deps {
			if dep.Path == UpstreamModule {
				if dep.Replace != nil {
					v.ModuleVersion = dep.Replace.Version
				} else {
					v.ModuleVersion = dep.Version
				}
				break
			}
		}
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				v.Source = UpstreamSource
			}
		}
	}
	return v
}

// Node is one executable outbound. It is safe for concurrent use by multiple
// goroutines; the underlying kernel adapters are designed for that.
type Node struct {
	Info model.ProxyNode

	proxy     constant.Proxy
	closeOnce sync.Once
	closeErr  error
	closed    atomic.Bool
}

// Build constructs a node from a raw Mihomo proxy map. The map is deep copied
// with all nested transport options so the caller's data cannot be mutated by
// the kernel.
func (k *Kernel) Build(raw map[string]any) (*Node, error) {
	if len(raw) == 0 {
		return nil, &Error{Kind: ErrorInvalidConfig, Message: "empty proxy configuration"}
	}
	cfg := CloneConfig(raw)
	proto := stringValue(cfg["type"])
	if IsNonTunnelType(proto) {
		return nil, &Error{
			Kind: ErrorUnsupportedProtocol,
			Message: fmt.Sprintf("non-tunnel outbound type %q cannot be used as a test node: "+
				"test traffic must traverse the proxy instead of reaching the target directly", proto),
			Err: ErrUnsupportedProtocol,
		}
	}
	// adapter.ParseProxy is the upstream entry point that decodes the raw
	// proxy map and dispatches to the real adapter/outbound constructors. It
	// handles the nested transport/TLS/reality/plugin options for each
	// protocol instead of a local lossy struct conversion.
	proxy, err := adapter.ParseProxy(cfg)
	if err != nil {
		return nil, classifyBuildError(err)
	}
	info := model.ProxyNode{
		Name:     stringValue(cfg["name"]),
		Protocol: stringValue(cfg["type"]),
		Server:   stringValue(cfg["server"]),
		Port:     intValue(cfg["port"]),
		Config:   cfg,
	}
	if info.Name == "" {
		info.Name = info.Protocol
	}
	return &Node{Info: info, proxy: proxy}, nil
}

// BuildNode constructs a node from an already imported model node, preserving
// its instance identity and source position.
func (k *Kernel) BuildNode(node model.ProxyNode) (*Node, error) {
	n, err := k.Build(node.Config)
	if err != nil {
		if e, ok := err.(*Error); ok {
			e.NodeID = node.InstanceID
		}
		return nil, err
	}
	n.Info.InstanceID = node.InstanceID
	n.Info.Source = node.Source
	n.Info.Name = node.Name
	if n.Info.Protocol == "" {
		n.Info.Protocol = node.Protocol
	}
	return n, nil
}

// IsNonTunnelType reports whether a Mihomo outbound type does not establish a
// tunnel to a proxy server. Such adapters (direct, reject, dns, rematch and
// their aliases) must never be treated as test nodes: measuring them would
// send test traffic directly to the target and allow a malicious subscription
// to bypass the proxy.
func IsNonTunnelType(proxyType string) bool {
	switch strings.ToLower(strings.TrimSpace(proxyType)) {
	case "direct", "compatible", "pass", "pass-rule", "reject", "reject-drop", "dns", "rematch":
		return true
	default:
		return false
	}
}

// Validate checks that the kernel accepts a raw configuration without keeping
// the adapter alive.
func (k *Kernel) Validate(raw map[string]any) error {
	n, err := k.Build(raw)
	if err != nil {
		return err
	}
	return n.Close()
}

func classifyBuildError(err error) error {
	msg := err.Error()
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "unsupported proxy type"),
		strings.Contains(lower, "unsupport proxy type"),
		strings.Contains(lower, "unsupported type"),
		strings.Contains(lower, "not support"):
		return &Error{Kind: ErrorUnsupportedProtocol, Message: "kernel rejected proxy protocol: " + msg, Err: ErrUnsupportedProtocol}
	default:
		return &Error{Kind: ErrorKernelRejected, Message: "kernel rejected proxy configuration: " + msg, Err: err}
	}
}

// InstanceID returns the import position identity of this node.
func (n *Node) InstanceID() string { return n.Info.InstanceID }

// Name returns the display name.
func (n *Node) Name() string { return n.Info.Name }

// Protocol returns the Mihomo proxy type.
func (n *Node) Protocol() string { return n.Info.Protocol }

// Config returns a deep copy of the raw configuration, including nested
// transport fields.
func (n *Node) Config() map[string]any { return CloneConfig(n.Info.Config) }

// SupportsUDP reports the adapter capability. A true value does not guarantee
// that the remote server accepts UDP; it only means the local adapter can
// attempt it.
func (n *Node) SupportsUDP() bool { return n.proxy != nil && n.proxy.SupportUDP() }

// SupportsUOT reports UDP over TCP support.
func (n *Node) SupportsUOT() bool { return n.proxy != nil && n.proxy.SupportUOT() }

// Close releases adapter resources. It is safe to call more than once.
func (n *Node) Close() error {
	n.closeOnce.Do(func() {
		n.closed.Store(true)
		if n.proxy != nil {
			n.closeErr = n.proxy.Close()
		}
	})
	return n.closeErr
}

// DialTCP opens a TCP connection through this node to address.
func (n *Node) DialTCP(ctx context.Context, address string) (net.Conn, error) {
	if n.proxy == nil || n.closed.Load() {
		return nil, &Error{Kind: ErrorClosed, NodeID: n.Info.InstanceID, Message: "node is not initialized or already closed"}
	}
	metadata, err := metadataFor(constant.TCP, address)
	if err != nil {
		return nil, err
	}
	conn, err := n.proxy.DialContext(ctx, metadata)
	if err != nil {
		return nil, &Error{Kind: ErrorDial, NodeID: n.Info.InstanceID, Message: "tcp dial through node failed: " + err.Error(), Err: err}
	}
	return conn, nil
}

// DialUDP opens a connected UDP session through this node. When the adapter or
// kernel does not support UDP, ErrUDPUnsupported is returned and no direct
// connection is attempted.
func (n *Node) DialUDP(ctx context.Context, address string) (net.Conn, error) {
	if n.proxy == nil || n.closed.Load() {
		return nil, &Error{Kind: ErrorClosed, NodeID: n.Info.InstanceID, Message: "node is not initialized or already closed"}
	}
	if !n.proxy.SupportUDP() {
		return nil, &Error{Kind: ErrorUDPUnsupported, NodeID: n.Info.InstanceID, Message: "udp not supported by adapter " + n.Info.Protocol, Err: ErrUDPUnsupported}
	}
	metadata, err := metadataFor(constant.UDP, address)
	if err != nil {
		return nil, err
	}
	pc, err := n.proxy.ListenPacketContext(ctx, metadata)
	if err != nil {
		if errors.Is(err, constant.ErrNotSupport) {
			return nil, &Error{Kind: ErrorUDPUnsupported, NodeID: n.Info.InstanceID, Message: "udp not supported by kernel adapter: " + err.Error(), Err: ErrUDPUnsupported}
		}
		return nil, &Error{Kind: ErrorDial, NodeID: n.Info.InstanceID, Message: "udp session through node failed: " + err.Error(), Err: err}
	}
	if err := pc.ResolveUDP(ctx, metadata); err != nil {
		_ = pc.Close()
		return nil, &Error{Kind: ErrorDial, NodeID: n.Info.InstanceID, Message: "udp destination resolve failed: " + err.Error(), Err: err}
	}
	dst, err := net.ResolveUDPAddr("udp", address)
	if err != nil {
		_ = pc.Close()
		return nil, &Error{Kind: ErrorInvalidAddress, NodeID: n.Info.InstanceID, Message: "invalid udp target: " + err.Error(), Err: ErrInvalidAddress}
	}
	return &connectedPacketConn{pc: pc, dst: dst}, nil
}

// ListenPacket opens an unconnected UDP packet socket through this node over
// Mihomo's ListenPacketContext. Unlike DialUDP, the returned net.PacketConn is
// not bound to a single remote address, allowing protocols such as STUN
// (RFC 5780/3489) to exchange packets with multiple server addresses/ports over
// a single NAT mapping. initialAddr supplies the initial destination metadata
// required by Mihomo adapters. When UDP is unsupported, ErrUDPUnsupported is
// returned and no direct socket is opened.
func (n *Node) ListenPacket(ctx context.Context, initialAddr string) (net.PacketConn, error) {
	if n.proxy == nil || n.closed.Load() {
		return nil, &Error{Kind: ErrorClosed, NodeID: n.Info.InstanceID, Message: "node is not initialized or already closed"}
	}
	if !n.proxy.SupportUDP() {
		return nil, &Error{Kind: ErrorUDPUnsupported, NodeID: n.Info.InstanceID, Message: "udp not supported by adapter " + n.Info.Protocol, Err: ErrUDPUnsupported}
	}
	metadata, err := metadataFor(constant.UDP, initialAddr)
	if err != nil {
		return nil, err
	}
	pc, err := n.proxy.ListenPacketContext(ctx, metadata)
	if err != nil {
		if errors.Is(err, constant.ErrNotSupport) {
			return nil, &Error{Kind: ErrorUDPUnsupported, NodeID: n.Info.InstanceID, Message: "udp not supported by kernel adapter: " + err.Error(), Err: ErrUDPUnsupported}
		}
		return nil, &Error{Kind: ErrorDial, NodeID: n.Info.InstanceID, Message: "udp packet session through node failed: " + err.Error(), Err: err}
	}
	if err := pc.ResolveUDP(ctx, metadata); err != nil {
		_ = pc.Close()
		return nil, &Error{Kind: ErrorDial, NodeID: n.Info.InstanceID, Message: "udp destination resolve failed: " + err.Error(), Err: err}
	}
	return pc, nil
}

// DialResult is the outcome of one node in a concurrent dial.
type DialResult struct {
	Node *Node
	Conn net.Conn
	Err  error
}

// DialTCPAll dials every node concurrently and returns results in input order.
// A failure on one node never prevents or replaces another node's dial.
func DialTCPAll(ctx context.Context, list []*Node, address string) []DialResult {
	results := make([]DialResult, len(list))
	var wg sync.WaitGroup
	for i, node := range list {
		wg.Add(1)
		go func(i int, node *Node) {
			defer wg.Done()
			conn, err := node.DialTCP(ctx, address)
			results[i] = DialResult{Node: node, Conn: conn, Err: err}
		}(i, node)
	}
	wg.Wait()
	return results
}

// ForEachNode runs fn against every node concurrently and preserves input
// order in the returned errors.
func ForEachNode(ctx context.Context, list []*Node, fn func(context.Context, *Node) error) []error {
	errs := make([]error, len(list))
	var wg sync.WaitGroup
	for i, node := range list {
		wg.Add(1)
		go func(i int, node *Node) {
			defer wg.Done()
			errs[i] = fn(ctx, node)
		}(i, node)
	}
	wg.Wait()
	return errs
}

func metadataFor(network constant.NetWork, address string) (*constant.Metadata, error) {
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return nil, &Error{Kind: ErrorInvalidAddress, Message: "invalid target address " + strconv.Quote(address) + ": " + err.Error(), Err: ErrInvalidAddress}
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return nil, &Error{Kind: ErrorInvalidAddress, Message: "invalid target port in " + strconv.Quote(address), Err: ErrInvalidAddress}
	}
	md := &constant.Metadata{
		NetWork: network,
		Type:    constant.SOCKS5,
		Host:    host,
		DstPort: uint16(port),
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		md.DstIP = addr
	}
	return md, nil
}

type connectedPacketConn struct {
	pc  constant.PacketConn
	dst net.Addr
}

func (c *connectedPacketConn) Read(b []byte) (int, error) {
	n, _, err := c.pc.ReadFrom(b)
	return n, err
}

func (c *connectedPacketConn) Write(b []byte) (int, error) { return c.pc.WriteTo(b, c.dst) }

func (c *connectedPacketConn) Close() error                       { return c.pc.Close() }
func (c *connectedPacketConn) LocalAddr() net.Addr                { return c.pc.LocalAddr() }
func (c *connectedPacketConn) RemoteAddr() net.Addr               { return c.dst }
func (c *connectedPacketConn) SetDeadline(t time.Time) error      { return c.pc.SetDeadline(t) }
func (c *connectedPacketConn) SetReadDeadline(t time.Time) error  { return c.pc.SetReadDeadline(t) }
func (c *connectedPacketConn) SetWriteDeadline(t time.Time) error { return c.pc.SetWriteDeadline(t) }

// CloneConfig deep copies a raw proxy configuration, including nested maps and
// slices, so no caller or kernel can alias another node's data.
func CloneConfig(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = cloneValue(v)
	}
	return out
}

func cloneValue(v any) any {
	switch value := v.(type) {
	case map[string]any:
		return CloneConfig(value)
	case map[any]any:
		out := make(map[string]any, len(value))
		for k, item := range value {
			out[fmt.Sprint(k)] = cloneValue(item)
		}
		return out
	case []any:
		out := make([]any, len(value))
		for i, item := range value {
			out[i] = cloneValue(item)
		}
		return out
	case []map[string]any:
		out := make([]map[string]any, len(value))
		for i, item := range value {
			out[i] = CloneConfig(item)
		}
		return out
	default:
		return v
	}
}

func stringValue(v any) string {
	switch value := v.(type) {
	case string:
		return value
	case fmt.Stringer:
		return value.String()
	case nil:
		return ""
	default:
		return fmt.Sprint(value)
	}
}

func intValue(v any) int {
	switch value := v.(type) {
	case int:
		return value
	case int64:
		return int(value)
	case uint64:
		return int(value)
	case float64:
		return int(value)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(value))
		return n
	default:
		return 0
	}
}
