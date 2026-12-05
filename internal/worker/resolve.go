package worker

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/nodes"
)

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

// pinNodeServer resolves the node server with the subscription's hosts/dns
// settings and returns the node with its server replaced by the chosen
// address (TLS/HTTP identity keeps the original domain), plus every resolved
// address for the entry item. A node whose server is already an IP, or whose
// TLS name cannot be preserved (socks5 over verified TLS), is returned as is.
func pinNodeServer(ctx context.Context, servers *engine.ServerResolver, node model.ProxyNode, timeout time.Duration) (model.ProxyNode, []string, error) {
	host := strings.TrimSpace(fmt.Sprint(nonNilValue(node.Config["server"])))
	if host == "" {
		host = strings.TrimSpace(node.Server)
	}
	if host == "" {
		return node, nil, nil
	}
	if _, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		return node, nil, nil
	}
	if nodes.PinLosesTLSName(node.Config) {
		return node, nil, nil
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := servers.Resolve(rctx, host)
	if err != nil {
		return node, nil, err
	}
	if len(res.IPs) == 0 {
		// Only a hosts domain mapping applied and the subscription has no
		// nameserver: the kernel resolves the mapped name as Mihomo would.
		if !strings.EqualFold(res.Host, host) && res.Host != "" {
			node.Config = nodes.PinServer(node.Config, res.Host, host)
		}
		return node, nil, nil
	}
	ip := chooseServerIP(res.IPs, fmt.Sprint(nonNilValue(node.Config["ip-version"])))
	node.Config = nodes.PinServer(node.Config, ip.String(), host)
	ips := make([]string, 0, len(res.IPs))
	for _, addr := range res.IPs {
		ips = append(ips, addr.String())
	}
	return node, ips, nil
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
