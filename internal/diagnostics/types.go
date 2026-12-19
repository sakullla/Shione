// Package diagnostics defines optional, bounded observations. Credentials and
// destination addresses stay local to the operator's probe configuration.
package diagnostics

import (
	"errors"
	"net/netip"
	"regexp"
	"slices"
)

const (
	Entry     = "mtr_entry"
	Exit      = "mtr_exit"
	Both      = "mtr_both"
	Stability = "stability"
	HTTP      = "http_timing"
	Loaded    = "loaded"
)

func WantsEntry(mode string) bool {
	return mode == Entry || mode == Both || mode == "trace_entry" || mode == "trace_both"
}

func WantsExit(mode string) bool {
	return mode == Exit || mode == Both || mode == "trace_exit" || mode == "trace_both"
}

func Route(mode string) bool { return WantsEntry(mode) || WantsExit(mode) }

func Valid(mode string) bool {
	return mode == "" || Route(mode) || mode == Stability || mode == Loaded || mode == HTTP
}

type Policy struct {
	Enabled  bool     `json:"enabled"`
	Entries  []string `json:"entries,omitempty"`
	Probe    string   `json:"probe,omitempty"`
	Target   string   `json:"target,omitempty"`
	Family   int      `json:"family"`
	Protocol string   `json:"protocol"`
	Port     int      `json:"port,omitempty"`
	Rounds   int      `json:"rounds"`
	Hops     int      `json:"hops"`
	Timeout  int      `json:"timeout_seconds"`
	MaxNodes int      `json:"max_nodes"`
	Parallel int      `json:"parallel"`
}

var alias = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,47}$`)

func allowed(ip netip.Addr, family int) bool {
	return ip.IsValid() && ip.Zone() == "" && ip.Is4() == (family == 4) && !ip.Is4In6() && ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !specialUse(ip)
}

var exclude = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("::/96"),
}

func specialUse(ip netip.Addr) bool {
	for _, n := range exclude {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func (p Policy) Validate() error {
	if !p.Enabled {
		return errors.New("diagnostics disabled")
	}
	if p.Family != 4 && p.Family != 6 || !slices.Contains([]string{"icmp", "tcp", "udp"}, p.Protocol) || p.Port < 0 || p.Port > 65535 || p.Protocol != "icmp" && p.Port == 0 {
		return errors.New("invalid diagnostic address family, protocol or port")
	}
	if p.Rounds < 1 || p.Rounds > 30 || p.Hops < 1 || p.Hops > 64 || p.Timeout < 1 || p.Timeout > 90 || p.MaxNodes < 1 || p.MaxNodes > 100 || p.Parallel < 1 || p.Parallel > 8 {
		return errors.New("diagnostic limits out of range")
	}
	if len(p.Entries) > 256 {
		return errors.New("too many diagnostic entries")
	}
	for _, a := range p.Entries {
		ip, e := netip.ParseAddr(a)
		if e != nil || !allowed(ip, p.Family) || ip.String() != a {
			return errors.New("diagnostic entry must be a canonical authorized public address of the selected family")
		}
	}
	if (p.Probe != "" || p.Target != "") && (!alias.MatchString(p.Probe) || !alias.MatchString(p.Target)) {
		return errors.New("invalid probe or target alias")
	}
	return nil
}

type Capability struct {
	Available bool                `json:"available"`
	MTR       bool                `json:"mtr"`
	Probes    map[string][]string `json:"probes,omitempty"`
}

type Offer struct {
	Entry       bool   `json:"entry"`
	Exit        bool   `json:"exit"`
	Target      string `json:"target,omitempty"`
	Family      int    `json:"family"`
	Protocol    string `json:"protocol"`
	Port        int    `json:"port,omitempty"`
	Rounds      int    `json:"rounds"`
	Hops        int    `json:"hops"`
	Timeout     int    `json:"timeout_seconds"`
	MaxNodes    int    `json:"max_nodes"`
	EntryReason string `json:"entry_reason,omitempty"`
	ExitReason  string `json:"exit_reason,omitempty"`
}

func (p Policy) Offer(c Capability) Offer {
	o := Offer{Target: p.Target, Family: p.Family, Protocol: p.Protocol, Port: p.Port, Rounds: p.Rounds, Hops: p.Hops, Timeout: p.Timeout, MaxNodes: p.MaxNodes}
	switch {
	case len(p.Entries) == 0:
		o.EntryReason = "no_authorized_entry"
	case !c.MTR:
		o.EntryReason = "mtr_unavailable"
	default:
		o.Entry = true
	}
	switch {
	case len(p.Entries) == 0:
		o.ExitReason = "no_authorized_entry"
	case p.Probe == "":
		o.ExitReason = "no_probe"
	case !slices.Contains(c.Probes[p.Probe], p.Target):
		o.ExitReason = "probe_unavailable"
	default:
		o.Exit = true
	}
	return o
}

type Hop struct {
	Number     int      `json:"hop"`
	Responders []string `json:"responders,omitempty"`
	Sent       int      `json:"sent"`
	Received   *int     `json:"received,omitempty"`
	Loss       *float64 `json:"loss_pct,omitempty"`
	Last       *float64 `json:"last_ms,omitempty"`
	Avg        *float64 `json:"avg_ms,omitempty"`
	Best       *float64 `json:"best_ms,omitempty"`
	Worst      *float64 `json:"worst_ms,omitempty"`
	StdDev     *float64 `json:"stddev_ms,omitempty"`
}

type Segment struct {
	Side        string `json:"side"`
	Origin      string `json:"origin"`
	Target      string `json:"target"`
	Family      int    `json:"family"`
	Protocol    string `json:"protocol"`
	Port        int    `json:"port,omitempty"`
	Rounds      int    `json:"rounds"`
	Started     int64  `json:"started_unix"`
	State       string `json:"state"`
	Hops        []Hop  `json:"hops,omitempty"`
	Destination *Hop   `json:"destination,omitempty"`
	Candidate   bool   `json:"candidate,omitempty"`
}

type Distribution struct {
	Count     int      `json:"count"`
	Failed    int      `json:"failed"`
	Median    *float64 `json:"median_ms,omitempty"`
	P95       *float64 `json:"p95_ms,omitempty"`
	Variation *float64 `json:"variation_ms,omitempty"`
}

type Observation struct {
	Mode     string             `json:"mode"`
	Segments []Segment          `json:"segments,omitempty"`
	Idle     *Distribution      `json:"idle,omitempty"`
	Load     *Distribution      `json:"load,omitempty"`
	Delta    *float64           `json:"delta_ms,omitempty"`
	Phases   map[string]float64 `json:"phases_ms,omitempty"`
	Reused   bool               `json:"reused,omitempty"`
}

// Public strips operator selected aliases as well as any unexpected free
// form strings before an observation crosses a shared report boundary.
func (o Observation) Public() *Observation {
	if !Valid(o.Mode) {
		return nil
	}
	o.Segments = slices.Clone(o.Segments)
	for i, s := range o.Segments {
		if !s.Safe() {
			return nil
		}
		s.Origin = s.Side
		s.Target = "destination"
		o.Segments[i] = s
	}
	phases := map[string]float64{}
	for k, v := range o.Phases {
		switch k {
		case "dns", "tls", "wait", "connection", "ttfb":
			phases[k] = v
		}
	}
	o.Phases = phases
	return &o
}
