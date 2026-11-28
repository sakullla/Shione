// Package model contains the shared data transfer objects used by the
// TideEcho control service, test backends, report renderer and protocol
// compatibility layer.
//
// The package intentionally has no dependency on Mihomo or any other
// transport implementation so that every layer can import it safely.
package model

import (
	"strconv"
	"strings"
)

// SourceKind identifies where a proxy node came from.
type SourceKind string

const (
	SourceSubscription SourceKind = "subscription"
	SourceShareLink    SourceKind = "share_link"
	SourceNativeYAML   SourceKind = "native_yaml"
	SourceClashMeta    SourceKind = "clash_meta"
	SourceBase64File   SourceKind = "base64_file"
	SourceUnknown      SourceKind = "unknown"
)

// NodeSource records the exact import position of a node. Instance identifiers
// are derived from this position, so identically named nodes stay independent.
type NodeSource struct {
	Kind SourceKind `json:"kind"`
	// Reference is a redacted reference such as a subscription host, a file
	// name or "inline". Credentials must never be stored here.
	Reference string `json:"reference,omitempty"`
	// Index is the zero based position of the node in the parsed input.
	Index int `json:"index"`
	// Line is the one based line number for line oriented inputs, or 0.
	Line int `json:"line,omitempty"`
}

// ProxyNode is one importable proxy in Mihomo raw configuration form.
//
// Config keeps every nested field (ws/grpc/h2/http/smux options, TLS, reality,
// plugin and extension fields) exactly as imported. Downstream layers must not
// flatten it into a narrower structure.
type ProxyNode struct {
	InstanceID string         `json:"instance_id"`
	Name       string         `json:"name"`
	Protocol   string         `json:"protocol"`
	Server     string         `json:"server,omitempty"`
	Port       int            `json:"port,omitempty"`
	Source     NodeSource     `json:"source"`
	Config     map[string]any `json:"config"`
}

// Address returns the server:port pair when both are known.
func (n ProxyNode) Address() string {
	if n.Server == "" || n.Port == 0 {
		return ""
	}
	return n.Server + ":" + strconv.Itoa(n.Port)
}

// SupportsUDP reports whether the raw configuration explicitly enables UDP.
// It is only a hint; the kernel is authoritative.
func (n ProxyNode) SupportsUDP() bool {
	if raw, ok := n.Config["udp"]; ok {
		if b, ok := raw.(bool); ok {
			return b
		}
	}
	return false
}

// KernelVersion describes the compiled-in proxy kernel.
type KernelVersion struct {
	Name          string `json:"name"`
	CoreVersion   string `json:"core_version"`
	ModuleVersion string `json:"module_version,omitempty"`
	BuildTime     string `json:"build_time,omitempty"`
	GoVersion     string `json:"go_version,omitempty"`
	// Source records the upstream module and its pinned version.
	Source string `json:"source"`
}

// String returns a compact human readable identifier.
func (v KernelVersion) String() string {
	var b strings.Builder
	b.WriteString(v.Name)
	if v.CoreVersion != "" {
		b.WriteString(" core=")
		b.WriteString(v.CoreVersion)
	}
	if v.ModuleVersion != "" {
		b.WriteString(" module=")
		b.WriteString(v.ModuleVersion)
	}
	return b.String()
}
