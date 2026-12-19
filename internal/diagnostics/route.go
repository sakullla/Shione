package diagnostics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tideecho/tideecho/internal/netinfo"
)

const maxReport = 1 << 20

// Run never passes a hostname to the program. Validate and use the same
// literal address, so DNS changes cannot change a diagnostic's destination.
func Run(ctx context.Context, p Policy, mode, server string, candidates []string) *Observation {
	out := &Observation{Mode: mode}
	if strings.HasPrefix(mode, "trace_") {
		p.Rounds = 1
	}
	ip, candidate, authorized := authorize(ctx, p, server, candidates)
	if WantsEntry(mode) {
		seg := base(p, "entry", "backend", "node")

		seg.Candidate = candidate
		if authorized {
			seg.Address = ip.String()
			seg.Condition = fingerprint(p.Revision, ip.String())
			seg.Target = fmt.Sprintf("entry_%d", slices.Index(p.Entries, ip.String())+1)
		}
		if !authorized {
			seg.State = "unauthorized_entry"
		} else {
			seg = measure(ctx, p, ip, seg)
		}
		out.Segments = append(out.Segments, seg)
	}
	if WantsExit(mode) {
		seg := base(p, "exit", "probe", p.Target)
		if !authorized {
			seg.State = "unauthorized_entry"
		} else if ctx.Err() == nil {
			seg = remote(ctx, p, seg)
		} else {
			seg.State = "canceled"
		}
		out.Segments = append(out.Segments, seg)
	}
	return out
}

func base(p Policy, side, origin, target string) Segment {
	return Segment{Side: side, Origin: origin, Target: target, Family: p.Family, Protocol: p.Protocol, Port: p.Port, Requested: p.Rounds, State: "unavailable", Started: time.Now().Unix()}
}

func ResolveEntry(ctx context.Context, p Policy, server string, candidates []string) (string, bool) {
	ip, _, ok := authorize(ctx, p, server, candidates)
	return ip.String(), ok
}

func authorize(ctx context.Context, p Policy, server string, ips []string) (netip.Addr, bool, bool) {
	if p.Validate() != nil || ctx.Err() != nil {
		return netip.Addr{}, false, false
	}
	host := strings.Trim(server, "[]")
	if ip, e := netip.ParseAddr(host); e == nil {
		return ip, false, slices.Contains(p.Entries, ip.String())
	}
	if len(ips) == 0 {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		addrs, e := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if e != nil {
			return netip.Addr{}, true, false
		}
		for _, a := range addrs {
			ips = append(ips, a.Unmap().String())
		}
	}
	for _, s := range ips {
		if slices.Contains(p.Entries, s) {
			ip, err := netip.ParseAddr(s)
			return ip, true, err == nil
		}
	}
	return netip.Addr{}, true, false
}

func measure(ctx context.Context, p Policy, ip netip.Addr, s Segment) Segment {
	if p.Validate() != nil || !allowed(ip, p.Family) {
		s.State = "unauthorized_target"
		return s
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.Timeout)*time.Second)
	defer cancel()
	args := []string{"--json", "--no-dns", "--report-cycles", strconv.Itoa(p.Rounds), "--max-ttl", strconv.Itoa(p.Hops), "-" + strconv.Itoa(p.Family), "--order", "LSRNBAWV"}
	if p.Protocol != "icmp" {
		args = append(args, "--"+p.Protocol, "--port", strconv.Itoa(p.Port))
	}
	args = append(args, ip.String())
	cmd := exec.CommandContext(ctx, "mtr", args...)
	// MTR handles interrupt by flushing the report built so far.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = time.Second
	cmd.Env = toolEnv()
	var messages boundedLog
	cmd.Stderr = &messages
	var data boundedReport
	cmd.Stdout = &data
	if cmd.Start() != nil {
		s.State = "mtr_unavailable"
		return s
	}
	wait := cmd.Wait()
	observed := s
	valid := len(data) <= maxReport && decodeReport(data, ip, &observed, p.Hops, p.Geo) == nil
	if valid && (ctx.Err() != nil || wait == nil) {
		s = observed
	}
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		s.State = "timeout"
	case ctx.Err() != nil:
		s.State = "canceled"
	case wait != nil:
		s.State = "mtr_failed"
		detail := strings.ToLower(string(messages))
		if strings.Contains(detail, "permission") || strings.Contains(detail, "permitted") || strings.Contains(detail, "raw socket") {
			s.State = "permission_denied"
		} else if strings.Contains(detail, "json") {
			s.State = "json_unavailable"
		}
	default:
		if !valid {
			s.State = "invalid_report"
			s.Hops = nil
			s.Destination = nil
		}
	}
	return s
}

// Keep a bounded diagnostic hint for classification only. Never forward tool output.
type boundedReport []byte

func (b *boundedReport) Write(data []byte) (int, error) {
	n := min(len(data), maxReport+1-len(*b))
	*b = append(*b, data[:n]...)
	return len(data), nil
}

type boundedLog []byte

func (b *boundedLog) Write(data []byte) (int, error) {
	n := min(len(data), 4096-len(*b))
	*b = append(*b, data[:n]...)
	return len(data), nil
}

type hub struct {
	Number   int      `json:"count"`
	Host     string   `json:"host"`
	Sent     int      `json:"Snt"`
	Received *int     `json:"Rcv"`
	Loss     *float64 `json:"Loss%"`
	Last     *float64 `json:"Last"`
	Avg      *float64 `json:"Avg"`
	Best     *float64 `json:"Best"`
	Worst    *float64 `json:"Wrst"`
	StdDev   *float64 `json:"StDev"`
}

// Independent workers and probes only read files on first use. Never start
// the updater or pass an intermediate address to a remote lookup service.
var localGeo = sync.OnceValue(func() *netinfo.Manager {
	return netinfo.NewManager(netinfo.ConfigFromEnv(os.Getenv("SHIONE_DATA_DIR")))
})

var sharedIPv4 = netip.MustParsePrefix("100.64.0.0/10")

func (h *Hop) attribute(db netinfo.Databases, ip netip.Addr) {
	ip = ip.Unmap()
	h.Private = ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || sharedIPv4.Contains(ip)
	if h.Private || !ip.IsGlobalUnicast() || specialUse(ip) || ip.Zone() != "" {
		return
	}
	n := db.Describe(ip, "")
	h.Country, h.ASN = netinfo.CanonicalCountry(n.Country), n.ASN
	h.Organization, h.Detail = geoLabel(n.Organization), geoLabel(n.Detail)
}

func geoLabel(s string) string {
	if len(s) > 192 || strings.ContainsAny(s, "\r\n\t") || netinfo.Mask(s) != s {
		return ""
	}
	return strings.TrimSpace(s)
}

func decodeReport(data []byte, target netip.Addr, s *Segment, limit int, geo *netinfo.Manager) error {
	var wire struct {
		Report struct {
			Hubs []hub `json:"hubs"`
		} `json:"report"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if len(wire.Report.Hubs) == 0 || len(wire.Report.Hubs) > limit*8 {
		return errors.New("invalid hop count")
	}
	if geo == nil {
		geo = localGeo()
	}
	db := geo.Databases()
	aliases := map[netip.Addr]string{}
	s.State = "no_destination_reply"
	for _, h := range wire.Report.Hubs {
		if h.Number < 1 || h.Number > limit || h.Sent <= 0 || h.Sent > s.Requested || h.Loss != nil && (*h.Loss < 0 || *h.Loss > 100) {
			return errors.New("invalid hop")
		}
		hop := Hop{Number: h.Number, Sent: h.Sent, Received: h.Received, Loss: h.Loss}

		if hop.Received == nil && hop.Loss != nil {
			n := int(math.Round(float64(hop.Sent) * (1 - *hop.Loss/100)))
			hop.Received = &n
		}
		if hop.Received != nil {
			if *hop.Received < 0 || *hop.Received > hop.Sent {
				return errors.New("invalid received count")
			}
			pct := 100 * float64(hop.Sent-*hop.Received) / float64(hop.Sent)
			if hop.Loss != nil && math.Abs(*hop.Loss-pct) > 0.11 {
				return errors.New("inconsistent loss")
			}
			hop.Loss = &pct
		}
		if ip, e := netip.ParseAddr(h.Host); e == nil && hop.Sent > 0 && (hop.Received == nil || *hop.Received > 0) {
			if aliases[ip] == "" {
				aliases[ip] = fmt.Sprintf("H%d", len(aliases)+1)
			}
			hop.attribute(db, ip)
			hop.Responders = []string{aliases[ip]}
			hop.Last, hop.Avg, hop.Best, hop.Worst, hop.StdDev = h.Last, h.Avg, h.Best, h.Worst, h.StdDev
			if ip == target {
				s.State = "reached"
				s.Destination = &hop
			}
		}
		if !validHop(hop, limit, s.Requested) || len(s.Hops) > 0 && s.Hops[len(s.Hops)-1].Number > hop.Number {
			return errors.New("invalid observation")
		}
		s.Rounds = max(s.Rounds, hop.Sent)
		s.Hops = append(s.Hops, hop)
	}
	return nil
}

func validHop(h Hop, limit, rounds int) bool {
	if h.Number < 1 || h.Number > limit || h.Sent <= 0 || h.Sent > rounds || h.Received == nil || *h.Received < 0 || *h.Received > h.Sent || h.Loss == nil {
		return false
	}
	if math.Abs(*h.Loss-100*float64(h.Sent-*h.Received)/float64(h.Sent)) > 0.11 || (*h.Received > 0) != (len(h.Responders) > 0) {
		return false
	}
	for _, v := range []*float64{h.Last, h.Best, h.Worst, h.Avg, h.StdDev} {
		if v != nil && (*v < 0 || *h.Received == 0) {
			return false
		}
	}
	return true
}
