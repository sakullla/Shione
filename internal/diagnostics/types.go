// Package diagnostics defines optional, bounded observations. Credentials and
// destination addresses stay local to the operator's probe configuration.
package diagnostics

import (
	"errors"
	"net/netip"
	"regexp"
	"slices"

	"github.com/tideecho/tideecho/internal/netinfo"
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
	// In-process only. Remote workers use their own local databases.
	Geo *netinfo.Manager `json:"-"`
	// Frozen is filled only by the controller at admission. It never comes from the administrator.
	Frozen      *Snapshot `json:"frozen,omitempty"`
	Revision    string    `json:"revision,omitempty"`
	Enabled     bool      `json:"enabled"`
	Entries     []string  `json:"entries,omitempty"`
	Probe       string    `json:"probe,omitempty"`
	Target      string    `json:"target,omitempty"`
	ExitAddress string    `json:"exit_address,omitempty"`
	Family      int       `json:"family"`
	Protocol    string    `json:"protocol"`
	Port        int       `json:"port,omitempty"`
	Rounds      int       `json:"rounds"`
	Hops        int       `json:"hops"`
	Timeout     int       `json:"timeout_seconds"`
	MaxNodes    int       `json:"max_nodes"`
	Parallel    int       `json:"parallel"`
}

var (
	alias          = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_-]{0,47}$`)
	probeBackendID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
)

func (p Policy) ExitTargetLabel() string {
	if p.Target != "" {
		return p.Target
	}
	return "exit_target"
}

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
	if p.Probe != "" || p.ExitAddress != "" || p.Target != "" {
		if !probeBackendID.MatchString(p.Probe) {
			return errors.New("select an exit probe backend for the exit destination")
		}
		ip, e := netip.ParseAddr(p.ExitAddress)
		if e != nil || !allowed(ip, p.Family) || ip.String() != p.ExitAddress {
			return errors.New("exit destination must be a canonical public address of the selected family")
		}
		if p.Target != "" && !alias.MatchString(p.Target) {
			return errors.New("invalid probe or target alias")
		}
	}
	return nil
}

type Snapshot struct {
	Entries      map[string]string `json:"entries,omitempty"`
	ProbeBackend string            `json:"probe_backend,omitempty"`
	ExitAddress  string            `json:"exit_address,omitempty"`
}

// ProbeRequest is sent from the control plane to a bound Shione backend/agent
// over its authenticated worker tunnel to measure the exit route segment.
type ProbeRequest struct {
	Address  string `json:"address"`
	Target   string `json:"target"`
	Revision string `json:"revision,omitempty"`
	Family   int    `json:"family"`
	Protocol string `json:"protocol"`
	Port     int    `json:"port,omitempty"`
	Rounds   int    `json:"rounds"`
	Hops     int    `json:"hops"`
	Timeout  int    `json:"timeout_seconds"`
}

type Capability struct {
	Reason    string   `json:"reason,omitempty"`
	Features  []string `json:"features,omitempty"`
	Available bool     `json:"available"`
	MTR       bool     `json:"mtr"`
}

// ApplicationBudget is limited to user-visible sampling and duration settings.
type ApplicationBudget struct {
	LatencySamples       int `json:"latency_samples"`
	TimeoutSeconds       int `json:"timeout_seconds"`
	SingleTimeoutSeconds int `json:"single_timeout_seconds"`
	DownloadSeconds      int `json:"download_seconds,omitempty"`
	UploadSeconds        int `json:"upload_seconds,omitempty"`
}

type Offer struct {
	Defaults         *ApplicationBudget `json:"defaults,omitempty"`
	UnavailableItems []string           `json:"unavailable_items,omitempty"`
	Version          string             `json:"version,omitempty"`
	Unavailable      string             `json:"unavailable,omitempty"`
	Entry            bool               `json:"entry"`
	Exit             bool               `json:"exit"`
	Target           string             `json:"target,omitempty"`
	Family           int                `json:"family"`
	Protocol         string             `json:"protocol"`
	Port             int                `json:"port,omitempty"`
	Rounds           int                `json:"rounds"`
	Hops             int                `json:"hops"`
	Timeout          int                `json:"timeout_seconds"`
	MaxNodes         int                `json:"max_nodes"`
	EntryReason      string             `json:"entry_reason,omitempty"`
	ExitReason       string             `json:"exit_reason,omitempty"`
}

func (p Policy) Offer(c Capability) Offer {
	return p.OfferWithExit(c, nil, false)
}

func (p Policy) OfferWithExit(c Capability, exitCap *Capability, exitOnline bool) Offer {
	targetLabel := ""
	if p.Probe != "" && p.ExitAddress != "" {
		targetLabel = p.ExitTargetLabel()
	}
	o := Offer{Target: targetLabel, Family: p.Family, Protocol: p.Protocol, Port: p.Port, Rounds: p.Rounds, Hops: p.Hops, Timeout: p.Timeout, MaxNodes: p.MaxNodes}
	if !c.Available {
		o.Unavailable = "worker_unsupported"
		if c.Reason == "worker_unreachable" {
			o.Unavailable = c.Reason
		}
		o.EntryReason = o.Unavailable
	} else {
		switch {
		case len(p.Entries) == 0:
			o.EntryReason = "no_authorized_entry"
		case !c.MTR:
			o.EntryReason = c.Reason
			if o.EntryReason == "" {
				o.EntryReason = "mtr_unavailable"
			}
		case !c.supports(p.Family, p.Protocol):
			o.EntryReason = "mode_unsupported"
		default:
			o.Entry = true
		}
	}
	switch {
	case p.Probe == "":
		o.ExitReason = "no_probe"
	case p.ExitAddress == "":
		o.ExitReason = "unauthorized_target"
	case !exitOnline || exitCap == nil || !exitCap.Available:
		o.ExitReason = "probe_unavailable"
	case !exitCap.MTR:
		o.ExitReason = exitCap.Reason
		if o.ExitReason == "" {
			o.ExitReason = "mtr_unavailable"
		}
	case !exitCap.supports(p.Family, p.Protocol):
		o.ExitReason = "mode_unsupported"
	default:
		o.Exit = true
	}
	return o
}

type Hop struct {
	Country      string   `json:"country,omitempty"`
	ASN          uint32   `json:"asn,omitempty"`
	Private      bool     `json:"local_network,omitempty"`
	Detail       string   `json:"detail,omitempty"`
	Organization string   `json:"organization,omitempty"`
	Number       int      `json:"hop"`
	Responders   []string `json:"responders,omitempty"`
	Sent         int      `json:"sent"`
	Received     *int     `json:"received,omitempty"`
	Loss         *float64 `json:"loss_pct,omitempty"`
	Last         *float64 `json:"last_ms,omitempty"`
	Avg          *float64 `json:"avg_ms,omitempty"`
	Best         *float64 `json:"best_ms,omitempty"`
	Worst        *float64 `json:"worst_ms,omitempty"`
	StdDev       *float64 `json:"stddev_ms,omitempty"`
}

type Segment struct {
	Requested   int    `json:"requested_rounds,omitempty"`
	Condition   string `json:"condition,omitempty"`
	Address     string `json:"address,omitempty"`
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
	Timeouts  int      `json:"timeouts"`
	Count     int      `json:"count"`
	Failed    int      `json:"failed"`
	Median    *float64 `json:"median_ms,omitempty"`
	P95       *float64 `json:"p95_ms,omitempty"`
	Variation *float64 `json:"variation_ms,omitempty"`
}

type Observation struct {
	HTTPState  string             `json:"http_state,omitempty"`
	HTTPStatus int                `json:"http_status,omitempty"`
	Mode       string             `json:"mode"`
	Segments   []Segment          `json:"segments,omitempty"`
	Idle       *Distribution      `json:"idle,omitempty"`
	Load       *Distribution      `json:"load,omitempty"`
	Delta      *float64           `json:"delta_ms,omitempty"`
	Phases     map[string]float64 `json:"phases_ms,omitempty"`
	Reused     bool               `json:"reused,omitempty"`
}

func (h Hop) public() Hop {
	h.Detail, h.Organization = "", ""
	h.Country = netinfo.CanonicalCountry(h.Country)
	if h.Received == nil || *h.Received <= 0 || len(h.Responders) != 1 {
		h.Country, h.ASN, h.Private = "", 0, false
	} else if h.Private {
		h.Country, h.ASN = "", 0
	}
	return h
}

// RTT returns the last observation only when it is the sole sample.
func (h Hop) RTT() *float64 {
	if h.Received == nil || *h.Received <= 0 {
		return nil
	}
	if h.Avg == nil && *h.Received == 1 {
		return h.Last
	}
	return h.Avg
}

// Public strips operator selected aliases as well as any unexpected free
// form strings before an observation crosses a shared report boundary.
func (o Observation) Public() *Observation {
	if !Valid(o.Mode) || !slices.Contains([]string{"", "failed", "complete", "unobservable", "restricted", "redirect"}, o.HTTPState) {
		return nil
	}
	o.Segments = slices.Clone(o.Segments)
	for i, s := range o.Segments {
		if !s.Safe() {
			return nil
		}
		s.Hops = slices.Clone(s.Hops)
		for j, h := range s.Hops {
			s.Hops[j] = h.public()
		}
		if s.Destination != nil {
			dest := s.Destination.public()
			s.Destination = &dest
		}
		s.Address, s.Condition = "", ""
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
