package diagnostics

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/netinfo"
)

func toolEnv() []string { return []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C"} }

func fingerprint(values ...any) string {
	data, _ := json.Marshal(values)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (c Capability) supports(family int, protocol string) bool {
	return c.MTR && slices.Contains(c.Features, fmt.Sprintf("ip-%d", family)) && slices.Contains(c.Features, protocol)
}

// Supports reports whether the capability supports MTR with the given IP family
// and transport protocol.
func (c Capability) Supports(family int, protocol string) bool {
	return c.supports(family, protocol)
}

// Ask the packet helper about features without issuing a send-probe command.
func localCapabilities(ctx context.Context) Capability {
	c := Capability{Available: true, Reason: "mtr_unavailable"}
	if _, err := exec.LookPath("mtr"); err != nil {
		return c
	}
	cmd := exec.CommandContext(ctx, "mtr", "--help")
	cmd.Env = toolEnv()
	var help boundedLog
	cmd.Stdout = &help
	cmd.Stderr = &help
	cmd.WaitDelay = time.Second
	if cmd.Run() != nil || !strings.Contains(string(help), "--json") {
		c.Reason = "json_unavailable"
		return c
	}
	features := []string{"ip-4", "ip-6", "icmp", "tcp", "udp"}
	var request strings.Builder
	for i, k := range features {
		fmt.Fprintf(&request, "%d check-support feature %s\n", i+1, k)
	}
	packet := exec.CommandContext(ctx, "mtr-packet")
	packet.Env = toolEnv()
	packet.WaitDelay = time.Second
	packet.Stdin = strings.NewReader(request.String())
	var response boundedLog
	packet.Stdout = &response
	if packet.Run() != nil {
		c.Reason = "permission_denied"
		return c
	}
	for i, k := range features {
		if strings.Contains(string(response), fmt.Sprintf("%d feature-support support ok", i+1)) {
			c.Features = append(c.Features, k)
		}
	}
	c.MTR = len(c.Features) > 0
	if c.MTR {
		c.Reason = ""
	} else {
		c.Reason = "mode_unsupported"
	}
	return c
}

// Capabilities probes local MTR availability and supported IP families/protocols.
func Capabilities(ctx context.Context) Capability {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	return localCapabilities(ctx)
}

// MeasureExit executes an exit-segment MTR observation on the bound Shione
// worker/agent toward the administrator-configured canonical public IP.
func MeasureExit(ctx context.Context, req ProbeRequest, geo *netinfo.Manager) Segment {
	target := strings.TrimSpace(req.Target)
	if !alias.MatchString(target) {
		target = "exit_target"
	}
	p := Policy{
		Enabled:  true,
		Family:   req.Family,
		Protocol: req.Protocol,
		Port:     req.Port,
		Rounds:   req.Rounds,
		Hops:     req.Hops,
		Timeout:  req.Timeout,
		MaxNodes: 1,
		Parallel: 1,
		Geo:      geo,
	}
	seg := base(p, "exit", "probe", target)
	ip, err := netip.ParseAddr(strings.TrimSpace(req.Address))
	if err != nil || p.Validate() != nil || !allowed(ip, p.Family) || ip.String() != strings.TrimSpace(req.Address) {
		seg.State = "unauthorized_target"
		return seg
	}
	seg = measure(ctx, p, ip, seg)
	seg.Address = ""
	seg.Condition = fingerprint(req.Revision, target, ip.String())
	if !seg.Safe() {
		fallback := base(p, "exit", "probe", target)
		fallback.State = "invalid_report"
		return fallback
	}
	return seg
}

func (s Segment) Safe() bool {
	if !alias.MatchString(s.Target) || !slices.Contains([]string{"reached", "no_destination_reply", "unauthorized_entry", "unauthorized_target", "mtr_failed", "mtr_unavailable", "probe_unavailable", "unavailable", "invalid_report", "timeout", "canceled", "permission_denied", "json_unavailable"}, s.State) || !slices.Contains([]string{"backend", "probe", "entry", "exit"}, s.Origin) || !slices.Contains([]string{"entry", "exit"}, s.Side) || !slices.Contains([]string{"icmp", "tcp", "udp"}, s.Protocol) {
		return false
	}
	check := func(h Hop) bool {
		for _, v := range h.Responders {
			if len(v) < 2 || len(v) > 5 || v[0] != 'H' || strings.Trim(v[1:], "0123456789") != "" {
				return false
			}
		}
		return true
	}
	for _, h := range s.Hops {
		if !check(h) {
			return false
		}
	}
	return s.Destination == nil || check(*s.Destination)
}

func (s Segment) consistent(limit int) bool {
	if s.Rounds < 0 || s.Rounds > s.Requested || s.Started <= 0 {
		return false
	}
	peak, last := 0, 0
	found := false
	for _, h := range s.Hops {
		if !validHop(h, limit, s.Requested) || h.Number < last {
			return false
		}
		last = h.Number
		peak = max(peak, h.Sent)
		if s.Destination != nil && reflectEqualHop(h, *s.Destination) && *h.Received > 0 {
			found = true
		}
	}
	if s.Rounds != peak || found != (s.Destination != nil) {
		return false
	}
	switch s.State {
	case "reached":
		return found
	case "no_destination_reply":
		return !found && peak > 0
	case "timeout", "canceled":
		return true
	default:
		return peak == 0
	}
}

func reflectEqualHop(a, b Hop) bool {
	if a.Number != b.Number || a.Sent != b.Sent || a.Country != b.Country || a.ASN != b.ASN || a.Private != b.Private || a.Detail != b.Detail || a.Organization != b.Organization {
		return false
	}
	if !slices.Equal(a.Responders, b.Responders) {
		return false
	}
	eqInt := func(x, y *int) bool {
		return (x == nil && y == nil) || (x != nil && y != nil && *x == *y)
	}
	eqFloat := func(x, y *float64) bool {
		return (x == nil && y == nil) || (x != nil && y != nil && *x == *y)
	}
	return eqInt(a.Received, b.Received) && eqFloat(a.Loss, b.Loss) && eqFloat(a.Last, b.Last) && eqFloat(a.Avg, b.Avg) && eqFloat(a.Best, b.Best) && eqFloat(a.Worst, b.Worst) && eqFloat(a.StdDev, b.StdDev)
}

func familyOf(ip netip.Addr) int {
	if ip.Is4() {
		return 4
	}
	return 6
}
