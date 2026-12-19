package control

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// BGPSummary contains public RIS observations. A missing counter is distinct
// from a measured zero. This is independent of a node's measured route.
type BGPSummary struct {
	ASN        uint32  `json:"asn"`
	Holder     string  `json:"holder,omitempty"`
	Announced  *bool   `json:"announced,omitempty"`
	IPv4       *uint64 `json:"ipv4_prefixes,omitempty"`
	IPv6       *uint64 `json:"ipv6_prefixes,omitempty"`
	Neighbours *uint64 `json:"neighbours,omitempty"`
	ObservedAt string  `json:"observed_at,omitempty"`
	Partial    bool    `json:"partial"`
}

func ParseASN(raw string) (uint32, bool) {
	s := strings.TrimSpace(raw)
	if len(s) >= 2 && strings.EqualFold(s[:2], "AS") {
		s = s[2:]
	}
	if len(s) == 0 || len(s) > 10 {
		return 0, false
	}
	n, err := strconv.ParseUint(s, 10, 32)
	return uint32(n), err == nil && n > 0 && n < 4294967295
}

type bgpEntry struct {
	data    BGPSummary
	expires time.Time
}

type bgpService struct {
	mu     sync.Mutex
	cache  map[uint32]bgpEntry
	client *http.Client
	slots  chan struct{}
	limits rateLimiter
}

func newBGPService() *bgpService {
	return &bgpService{
		cache:  make(map[uint32]bgpEntry),
		client: &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		slots:  make(chan struct{}, 3),
		limits: rateLimiter{window: time.Minute},
	}
}

func (c *Controller) LookupBGP(ctx context.Context, actor, group, raw string) (BGPSummary, error) {
	user, _, err := c.scopeActor(ctx, actor, group, false)
	if err != nil {
		return BGPSummary{}, err
	}
	asn, ok := ParseASN(raw)
	if !ok {
		return BGPSummary{}, requestError(CodeInvalid, "invalid AS number")
	}
	b := c.bgp
	now := c.now()
	b.mu.Lock()
	hit, found := b.cache[asn]
	b.mu.Unlock()
	if found && now.Before(hit.expires) {
		return hit.data, nil
	}
	if i, _ := b.limits.allowAll([]rateLimitSpec{{"user/" + user, 12}, {"all", 60}}, now); i >= 0 {
		return BGPSummary{}, requestError(CodeRateLimited, "too many BGP queries")
	}
	select {
	case b.slots <- struct{}{}:
		defer func() { <-b.slots }()
	default:
		return BGPSummary{}, requestError(CodeRateLimited, "BGP service busy")
	}
	result, err := b.query(ctx, asn)
	if err != nil {
		return BGPSummary{}, err
	}
	ttl := 5 * time.Minute
	if result.Partial {
		ttl = 30 * time.Second
	}
	b.mu.Lock()
	for k, e := range b.cache {
		if !now.Before(e.expires) {
			delete(b.cache, k)
		}
	}
	b.cache[asn] = bgpEntry{result, now.Add(ttl)}
	b.mu.Unlock()
	return result, nil
}

type risData struct {
	Resource   string  `json:"resource"`
	Holder     string  `json:"holder"`
	Announced  *bool   `json:"announced"`
	Time       string  `json:"query_time"`
	Neighbours *uint64 `json:"observed_neighbours"`
	Space      struct {
		V4 struct {
			Prefixes *uint64 `json:"prefixes"`
		} `json:"v4"`
		V6 struct {
			Prefixes *uint64 `json:"prefixes"`
		} `json:"v6"`
	} `json:"announced_space"`
}

func (b *bgpService) fetch(ctx context.Context, endpoint, id string) risData {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://stat.ripe.net/data/"+endpoint+"/data.json?resource=AS"+id, nil)
	if err != nil {
		return risData{}
	}
	req.Header.Set("User-Agent", "Shione/BGP")
	resp, err := b.client.Do(req)
	if err != nil {
		return risData{}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return risData{}
	}
	const limit = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	var body struct {
		Status string  `json:"status"`
		Data   risData `json:"data"`
	}
	if err != nil || len(raw) > limit || json.Unmarshal(raw, &body) != nil || body.Status != "ok" || body.Data.Resource != id {
		return risData{}
	}
	return body.Data
}

func (b *bgpService) query(ctx context.Context, asn uint32) (BGPSummary, error) {
	id := strconv.FormatUint(uint64(asn), 10)
	overview := make(chan risData, 1)
	go func() { overview <- b.fetch(ctx, "as-overview", id) }()
	route := b.fetch(ctx, "routing-status", id)
	info := <-overview
	if ctx.Err() != nil {
		return BGPSummary{}, ctx.Err()
	}
	holder := strings.Join(strings.Fields(info.Holder), " ")
	if len(holder) > 512 {
		holder = ""
	}
	out := BGPSummary{ASN: asn, Holder: holder, Announced: info.Announced, IPv4: route.Space.V4.Prefixes, IPv6: route.Space.V6.Prefixes, Neighbours: route.Neighbours}
	if at, err := time.Parse("2006-01-02T15:04:05", route.Time); err == nil {
		out.ObservedAt = at.Format(time.RFC3339)
	}
	if out.Announced == nil && holder == "" && out.IPv4 == nil && out.IPv6 == nil && out.Neighbours == nil {
		return BGPSummary{}, requestError(CodeBGPUnavailable, "BGP data unavailable")
	}
	out.Partial = out.Announced == nil || out.IPv4 == nil || out.IPv6 == nil
	return out, nil
}

func (s *Server) bgpLookup(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.actorID(r)
	if !ok {
		writeError(w, requestError(CodeUnauthorized, "authentication required"))
		return
	}
	res, err := s.ctrl.LookupBGP(r.Context(), actor, r.URL.Query().Get("group_id"), r.PathValue("asn"))
	identityResponse(w, res, err)
}
