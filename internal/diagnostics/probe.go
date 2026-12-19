package diagnostics

import (
	"bytes"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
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

func hasTool() bool {
	_, err := exec.LookPath("mtr")
	return err == nil
}

type remoteRequest struct {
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
	cap := Capability{Available: true, MTR: hasTool()}
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	for name, b := range bindings() {
		var targets []string
		if query(ctx, b, nil, &targets) == nil {
			if cap.Probes == nil {
				cap.Probes = map[string][]string{}
			}
			cap.Probes[name] = targets
		}
	}
	return cap
}

func remote(ctx context.Context, p Policy, s Segment) Segment {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.Timeout)*time.Second)
	defer cancel()
	in := remoteRequest{p.Target, p.Rounds, p.Hops, p.Timeout, p.Protocol, p.Family, p.Port}
	var result Segment
	if query(ctx, bindings()[p.Probe], &in, &result) != nil {
		s.State = "probe_unavailable"
		if ctx.Err() != nil {
			s.State = "timeout"
		}
		return s
	}
	if result.Side != "exit" || result.Family != p.Family || result.Protocol != p.Protocol || result.Target != p.Target || result.Port != p.Port || result.Rounds != p.Rounds || len(result.Hops) > p.Hops*8 {
		return s
	}
	result.Origin = "probe"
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
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			w.WriteHeader(403)
			return
		}
		if !hasTool() {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodGet {
			names := []string{}
			for k := range targets {
				names = append(names, k)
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
		p := Policy{Enabled: true, MaxNodes: 1, Parallel: 1, Family: q.Family, Protocol: q.Protocol, Port: q.Port, Timeout: q.Timeout, Rounds: q.Rounds, Hops: q.Hops}
		t, ok := targets[q.Target]
		ip, err := netip.ParseAddr(t.Address)
		if !ok || err != nil || p.Validate() != nil || t.Protocol != q.Protocol || t.Port != q.Port || !allowed(ip, p.Family) {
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
		result := measure(r.Context(), p, ip, base(p, "exit", "probe", q.Target))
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

func familyOf(ip netip.Addr) int {
	if ip.Is4() {
		return 4
	}
	return 6
}
