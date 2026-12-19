package diagnostics

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tideecho/tideecho/internal/netinfo"
)

// Only the execution host knows the credential. The control plane refers to
// this connection by name. No node credentials cross this boundary.
type binding struct {
	URL    string `json:"url"`
	CAFile string `json:"ca_file,omitempty"`
	Token  string `json:"token"`
}

func bindings() map[string]binding {
	var v map[string]binding
	if json.Unmarshal([]byte(os.Getenv("SHIONE_DIAGNOSTIC_PROBES")), &v) != nil {
		return nil
	}
	return v
}

func toolEnv() []string { return []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C"} }

func fingerprint(values ...any) string {
	data, _ := json.Marshal(values)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func (c Capability) supports(family int, protocol string) bool {
	return c.MTR && slices.Contains(c.Features, fmt.Sprintf("ip-%d", family)) && slices.Contains(c.Features, protocol)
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

// Older workers strictly decode probe JSON, so additions must be opt-in.
const hopGeoHeader = "Shione-Hop-Geo"

type remoteRequest struct {
	ID       string `json:"id,omitempty"`
	Cancel   bool   `json:"cancel,omitempty"`
	Version  string `json:"version"`
	Target   string `json:"target"`
	Rounds   int    `json:"rounds"`
	Hops     int    `json:"hops"`
	Timeout  int    `json:"timeout_seconds"`
	Protocol string `json:"protocol"`
	Family   int    `json:"family"`
	Port     int    `json:"port"`
}

func query(ctx context.Context, b binding, in *remoteRequest, out any) error {
	u, err := url.Parse(b.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(b.Token) < 24 {
		return errors.New("invalid probe binding")
	}
	method := http.MethodGet
	var buf bytes.Buffer
	if in != nil {
		method = http.MethodPost
		if err := json.NewEncoder(&buf).Encode(in); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, b.URL, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+b.Token)
	req.Header.Set(hopGeoHeader, "1")
	transport := &http.Transport{DisableKeepAlives: true}
	if b.CAFile != "" {
		data, err := os.ReadFile(b.CAFile)
		if err != nil {
			return err
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(data) {
			return errors.New("invalid probe CA")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, e := client.Do(req)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("probe unavailable")
	}
	dec := json.NewDecoder(io.LimitReader(res.Body, maxReport))
	dec.DisallowUnknownFields()
	return dec.Decode(out)
}

func Capabilities(ctx context.Context) Capability {

	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	cap := localCapabilities(ctx)
	cap.Services = map[string]map[string]Service{}
	cap.Versions = map[string]string{}
	for name, b := range bindings() {
		var targets map[string]Service
		if query(ctx, b, nil, &targets) == nil {
			if cap.Probes == nil {
				cap.Probes = map[string][]string{}
			}
			cap.Services[name] = targets
			cap.Versions[name] = fingerprint(name, b.URL, b.CAFile)
			for k := range targets {
				cap.Probes[name] = append(cap.Probes[name], k)
			}
			slices.Sort(cap.Probes[name])
		}
	}
	return cap
}

func remote(ctx context.Context, p Policy, s Segment) Segment {
	// Leave time for TLS setup and for the interrupted tool to flush its report.
	transport, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Duration(p.Timeout+3)*time.Second)
	defer cancel()
	b := bindings()[p.Probe]
	if p.Frozen == nil || p.Frozen.ProbeVersion != fingerprint(p.Probe, b.URL, b.CAFile) || p.Frozen.TargetVersion == "" {
		s.State = "probe_unavailable"
		return s
	}
	in := remoteRequest{ID: rand.Text(), Version: p.Frozen.TargetVersion, Target: p.Target, Rounds: p.Rounds, Hops: p.Hops, Timeout: p.Timeout, Protocol: p.Protocol, Family: p.Family, Port: p.Port}
	var result Segment
	if ctx.Err() != nil {
		s.State = "canceled"
		return s
	}
	done := make(chan error, 1)
	go func() { done <- query(transport, b, &in, &result) }()
	var err error
	var stopped string
	select {
	case err = <-done:
	case <-ctx.Done():
		// Cancel over the authenticated control channel while the result stream
		// remains open. Closing the stream is the fallback if no ack arrives.
		stopped = "canceled"
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			stopped = "timeout"
		}
		ack, stop := context.WithTimeout(transport, 500*time.Millisecond)
		var ok bool
		if query(ack, b, &remoteRequest{ID: in.ID, Cancel: true}, &ok) != nil || !ok {
			cancel()
		}
		stop()
		timer := time.AfterFunc(1500*time.Millisecond, cancel)
		err = <-done
		timer.Stop()
		s.State = stopped
	}
	if err != nil {
		if stopped == "" {
			s.State = "probe_unavailable"
			if transport.Err() != nil {
				s.State = "timeout"
			}
		}
		return s
	}
	if result.Side != "exit" || result.Family != p.Family || result.Protocol != p.Protocol || result.Target != p.Target || result.Port != p.Port || result.Requested != p.Rounds || !result.consistent(p.Hops) || len(result.Hops) > p.Hops*8 {
		return s
	}
	if stopped != "" {
		result.State = stopped
	}
	result.Address = ""
	result.Condition = fingerprint(p.Frozen.ProbeVersion, p.Frozen.TargetVersion, p.Revision)
	result.Origin = "probe"
	for _, h := range result.Hops {
		if netinfo.CanonicalCountry(h.Country) != h.Country || geoLabel(h.Organization) != h.Organization || geoLabel(h.Detail) != h.Detail {
			return s
		}
	}
	if !result.Safe() {
		return s
	}
	return result
}

// A probe can only measure a deployment-defined literal and service. Even
// authenticated callers cannot supply a URL, an address or an arbitrary port.
type Endpoint struct {
	Address  string `json:"address"`
	Protocol string `json:"protocol"`
	Port     int    `json:"port"`
}

func Handler(token string, targets map[string]Endpoint) (http.Handler, error) {
	if len(token) < 24 || len(targets) == 0 {
		return nil, errors.New("missing token or targets")
	}
	for k, t := range targets {
		ip, e := netip.ParseAddr(t.Address)
		policy := Policy{Enabled: true, Family: familyOf(ip), Protocol: t.Protocol, Port: t.Port, MaxNodes: 1, Parallel: 1, Timeout: 1, Rounds: 1, Hops: 1}
		if e != nil || !alias.MatchString(k) || !allowed(ip, familyOf(ip)) || policy.Validate() != nil {
			return nil, errors.New("invalid probe target")
		}
	}
	slots := make(chan struct{}, 2)
	var running sync.Map
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			w.WriteHeader(403)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodGet {
			names := map[string]Service{}
			ctx, cancel := context.WithTimeout(r.Context(), time.Second)
			defer cancel()
			c := localCapabilities(ctx)
			for k, t := range targets {
				family := familyOf(netip.MustParseAddr(t.Address))
				reason := c.Reason
				if c.MTR && !c.supports(family, t.Protocol) {
					reason = "mode_unsupported"
				}
				names[k] = Service{family, t.Protocol, t.Port, fingerprint(k, t), reason}
			}
			json.NewEncoder(w).Encode(names)
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(405)
			return
		}
		var q remoteRequest
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		d.DisallowUnknownFields()
		if d.Decode(&q) != nil {
			w.WriteHeader(400)
			return
		}
		if q.Cancel {
			stop, found := running.Load(q.ID)
			if found {
				stop.(context.CancelFunc)()
			}
			json.NewEncoder(w).Encode(found)
			return
		}
		p := Policy{Enabled: true, MaxNodes: 1, Parallel: 1, Family: q.Family, Protocol: q.Protocol, Port: q.Port, Timeout: q.Timeout, Rounds: q.Rounds, Hops: q.Hops}
		t, ok := targets[q.Target]
		ip, err := netip.ParseAddr(t.Address)
		if !ok || q.Version != fingerprint(q.Target, t) || err != nil || p.Validate() != nil || t.Protocol != q.Protocol || t.Port != q.Port || !allowed(ip, p.Family) {
			w.WriteHeader(403)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.WriteHeader(429)
			return
		}
		job, stop := context.WithCancel(r.Context())
		defer stop()
		if q.ID != "" {
			if _, loaded := running.LoadOrStore(q.ID, stop); loaded {
				w.WriteHeader(409)
				return
			}
			defer running.Delete(q.ID)
		}
		result := measure(job, p, ip, base(p, "exit", "probe", q.Target))
		if r.Header.Get(hopGeoHeader) != "1" {
			omit := func(h *Hop) { h.Country, h.ASN, h.Private, h.Detail, h.Organization = "", 0, false, "", "" }
			for i := range result.Hops {
				omit(&result.Hops[i])
			}
			if result.Destination != nil {
				omit(result.Destination)
			}
		}
		json.NewEncoder(w).Encode(result)
	}), nil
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
		if s.Destination != nil && reflect.DeepEqual(h, *s.Destination) && *h.Received > 0 {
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

func familyOf(ip netip.Addr) int {
	if ip.Is4() {
		return 4
	}
	return 6
}
