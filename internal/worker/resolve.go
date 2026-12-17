package worker

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/nodes"
)

// systemLookupNetIP resolves a host via the backend's system resolver for
// Fake-IP protection checks when no subscription nameserver is active.
// Overridable in tests.
var systemLookupNetIP = func(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// minResolveTimeout leaves room for a DoH/DoT bootstrap plus the query even
// when the per-check timeout is short.
const minResolveTimeout = 5 * time.Second

func resolveTimeout(p Params) time.Duration {
	d := time.Duration(p.Normalized().SingleTimeoutSeconds) * time.Second
	if d < minResolveTimeout {
		d = minResolveTimeout
	}
	return d
}

// PinNodeServer resolves the node server with the subscription's hosts/dns
// settings (when servers != nil) and always enforces active Fake-IP protection
// against 198.18.0.0/15, fc00::/18 and subscription-declared fakeIPRanges.
//
// When servers != nil, the node's server is replaced by the chosen address
// (preserving the original domain for TLS/HTTP identity), and ServerEntry
// carries the resolved addresses or hosts-mapped domain. When servers == nil
// (or only hosts domain mapping applied), the system resolver is checked for
// Fake-IP pollution: if every returned IP is a Fake-IP, dialing is rejected
// with model.ResolveCauseFakeIP; if mixed, Fake-IPs are stripped and a real IP
// is pinned (unless TLS name preservation forbids pinning); if no Fake-IP is
// seen or system lookup fails, the node configuration stays unchanged.
func PinNodeServer(ctx context.Context, servers *engine.ServerResolver, fakeIPRanges []string, node model.ProxyNode, timeout time.Duration) (pinned model.ProxyNode, entry ServerEntry, err error) {
	if timeout <= 0 {
		timeout = minResolveTimeout
	}
	host := strings.TrimSpace(fmt.Sprint(nonNilValue(node.Config["server"])))
	if host == "" {
		host = strings.TrimSpace(node.Server)
	}
	if host == "" {
		return node, ServerEntry{}, nil
	}
	extraFakeIPs := engine.ParseFakeIPPrefixes(fakeIPRanges)
	if ip, ipErr := netip.ParseAddr(strings.Trim(host, "[]")); ipErr == nil {
		if engine.IsFakeIP(ip.Unmap(), extraFakeIPs) {
			return node, ServerEntry{}, &engine.ResolveError{
				Cause: model.ResolveCauseFakeIP,
				Err:   errors.New("node server is a fake-ip address"),
			}
		}
		return node, ServerEntry{}, nil
	}
	canPin := !nodes.PinLosesTLSName(node.Config)
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	targetHost := host
	if servers != nil {
		res, err := servers.Resolve(rctx, host)
		if err != nil {
			return node, ServerEntry{}, err
		}
		if len(res.IPs) > 0 {
			ips := make([]string, 0, len(res.IPs))
			for _, addr := range res.IPs {
				ips = append(ips, addr.String())
			}
			if !canPin {
				return node, ServerEntry{IPs: ips}, nil
			}
			ip := chooseServerIP(res.IPs, fmt.Sprint(nonNilValue(node.Config["ip-version"])))
			node.Config = nodes.PinServer(node.Config, ip.String(), host)
			return node, ServerEntry{IPs: ips}, nil
		}
		if res.Host != "" && !strings.EqualFold(res.Host, host) {
			targetHost = res.Host
		}
	}

	// No subscription nameserver resolved targetHost to IPs: guard against
	// host TUN/Fake-IP pollution via the system resolver.
	realIPs, filtered, err := guardSystemFakeIP(rctx, targetHost, extraFakeIPs)
	if err != nil {
		return node, ServerEntry{}, err
	}
	if filtered > 0 && len(realIPs) > 0 {
		ips := make([]string, 0, len(realIPs))
		for _, addr := range realIPs {
			ips = append(ips, addr.String())
		}
		if canPin {
			ip := chooseServerIP(realIPs, fmt.Sprint(nonNilValue(node.Config["ip-version"])))
			node.Config = nodes.PinServer(node.Config, ip.String(), host)
		} else if !strings.EqualFold(targetHost, host) {
			return node, ServerEntry{Host: targetHost, IPs: ips}, nil
		}
		return node, ServerEntry{IPs: ips}, nil
	}
	if servers != nil && !strings.EqualFold(targetHost, host) && canPin {
		node.Config = nodes.PinServer(node.Config, targetHost, host)
		return node, ServerEntry{Host: targetHost}, nil
	}
	return node, ServerEntry{}, nil
}

func guardSystemFakeIP(ctx context.Context, host string, extra []netip.Prefix) ([]netip.Addr, int, error) {
	addrs, err := systemLookupNetIP(ctx, host)
	if err != nil || len(addrs) == 0 {
		return nil, 0, nil
	}
	real, filtered := engine.FilterFakeIPs(addrs, extra)
	if len(real) == 0 && filtered > 0 {
		return nil, filtered, &engine.ResolveError{
			Cause: model.ResolveCauseFakeIP,
			Err:   errors.New("system resolver returned only fake-ip addresses"),
		}
	}
	return real, filtered, nil
}

// ServerEntry is what the node entry item should report after pinning: the
// resolved addresses, or the host the kernel dials when only a hosts domain
// mapping applied. The zero value keeps the node's own server.
type ServerEntry struct {
	Host string
	IPs  []string
}

// BatchServer returns the server and addresses for engine.Batch.
func (e ServerEntry) BatchServer(original string) (string, []string) {
	if e.Host != "" {
		return e.Host, e.IPs
	}
	return original, e.IPs
}

// chooseServerIP follows the node's ip-version preference (Mihomo default:
// IPv4 first).
func chooseServerIP(ips []netip.Addr, ipVersion string) netip.Addr {
	preferV6 := false
	switch strings.ToLower(strings.TrimSpace(ipVersion)) {
	case "ipv6", "ipv6-prefer":
		preferV6 = true
	}
	for _, ip := range ips {
		if ip.Is6() == preferV6 {
			return ip
		}
	}
	return ips[0]
}

// resolveFailedMeasurements records every selected item of a node whose
// server could not be resolved with the subscription DNS settings. The
// message carries only the address-free cause; the system resolver is not
// tried as a fallback.
func resolveFailedMeasurements(req ExecRequest, node model.ProxyNode, cause error) []model.Measurement {
	message := model.SubscriptionDNSFailure(model.ResolveCauseUnreachable)
	var re *engine.ResolveError
	if errors.As(cause, &re) {
		message = re.Error()
	}
	out := make([]model.Measurement, 0, len(req.Selection.Selected))
	seen := map[string]bool{}
	for _, id := range req.Selection.Selected {
		if seen[id] {
			continue
		}
		seen[id] = true
		item, _ := req.Selection.Item(id)
		out = append(out, model.Measurement{
			TaskID: req.TaskID, NodeID: node.InstanceID, BackendID: req.BackendID,
			ItemID: item.ID, Kind: item.Kind, Unit: item.Unit, Direction: item.Direction,
			Status: model.StatusFailed, FailureOwner: model.OwnerInput,
			Message: message, TestedAt: time.Now(), Attempt: req.Attempt,
		})
	}
	return out
}

func nonNilValue(v any) any {
	if v == nil {
		return ""
	}
	return v
}
