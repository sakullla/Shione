package control

import (
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

// Attribution notes shown when an entry or exit has no region or ASN. Each
// note is stored as a zh/en pair, like Measurement.Reason/ReasonEN, so that
// English reports never fall back to the Chinese text.
var (
	noteNoGeoDB        = attrNote{"未配置地区库", "No geo database configured", true}
	noteGeoNoHit       = attrNote{"地区库未收录该地址", "Address not found in the geo database", true}
	noteNoASNDB        = attrNote{"未配置 ASN 库", "No ASN database configured", true}
	noteASNNoHit       = attrNote{"ASN 库未收录该地址", "Address not found in the ASN database", true}
	noteEntryDomain    = attrNote{"入口为域名，未选择入口解析", "Entry is a domain name; entry resolution was not selected", false}
	noteEntryNoAddress = attrNote{"入口解析无结果", "Entry resolution returned no address", false}
)

// noteEntryFailed prefixes the reason of a failed entry resolution.
const (
	noteEntryFailedZH = "入口解析失败："
	noteEntryFailedEN = "Entry resolution failed: "
)

// attrNote is a localized attribution note. geo marks notes that only say
// the geo databases could not attribute an address, so a later attributed
// observation may clear them.
type attrNote struct {
	zh, en string
	geo    bool
}

func (n attrNote) empty() bool { return n.zh == "" }

// joinNotes joins the non-empty notes into one pair.
func joinNotes(notes ...attrNote) attrNote {
	var out attrNote
	out.geo = true
	for _, n := range notes {
		if n.empty() {
			continue
		}
		if out.zh != "" {
			out.zh += "；"
			out.en += "; "
		}
		out.zh += n.zh
		out.en += n.en
		out.geo = out.geo && n.geo
	}
	if out.zh == "" {
		return attrNote{}
	}
	return out
}

func publicItems(s model.ItemSelection) model.ItemSelection {
	for i := range s.Offered {
		item := &s.Offered[i]
		item.Description = netinfo.Mask(item.Description)
		item.Label = netinfo.Mask(item.Label)
		if item.ID == "service.openai" {
			item.Label = "OpenAI API"
		}
	}
	return s
}
func publicPreview(p Preview) Preview {
	p.Selection = publicItems(p.Selection)
	for i := range p.Nodes {
		p.Nodes[i].Name = netinfo.Mask(p.Nodes[i].Name)
		p.Nodes[i].Source.Reference = netinfo.Mask(p.Nodes[i].Source.Reference)
	}
	for i := range p.Candidates {
		p.Candidates[i].Name = netinfo.Mask(p.Candidates[i].Name)
		p.Candidates[i].Source.Reference = netinfo.Mask(p.Candidates[i].Source.Reference)
	}
	for i := range p.Invalid {
		p.Invalid[i].Name = netinfo.Mask(p.Invalid[i].Name)
		p.Invalid[i].Message = netinfo.Mask(p.Invalid[i].Message)
	}
	for i := range p.Failures {
		p.Failures[i].Message = netinfo.Mask(p.Failures[i].Message)
	}
	for i := range p.Warnings {
		p.Warnings[i] = netinfo.Mask(p.Warnings[i])
	}
	for i := range p.Duplicates {
		p.Duplicates[i] = netinfo.Mask(p.Duplicates[i])
	}
	p.Input.Value = netinfo.Mask(p.Input.Value)
	p.Input.FileName = netinfo.Mask(p.Input.FileName)
	return p
}

// regionNote explains why a described network has no region.
func (c *Controller) regionNote(n netinfo.Network) attrNote {
	if n.Country != "" {
		return attrNote{}
	}
	if !c.geo.Databases().HasCountry() {
		return noteNoGeoDB
	}
	return noteGeoNoHit
}

// asnNote explains why a described network has no ASN (and therefore no
// organization): the ASN database is missing, or it has no entry for the
// address.
func (c *Controller) asnNote(n netinfo.Network) attrNote {
	if n.ASN != 0 {
		return attrNote{}
	}
	if !c.geo.Databases().HasASN() {
		return noteNoASNDB
	}
	return noteASNNoHit
}

// geoNote explains why a described network lacks its region or ASN.
func (c *Controller) geoNote(n netinfo.Network) attrNote {
	return joinNotes(c.regionNote(n), c.asnNote(n))
}

// echoAttribution parses the "asn=AS1; org=Name; isp=Name" attribution the
// engine writes into an echo measurement's Message (engine.EchoNetwork). The
// fields are located by their keys in the fixed write order, so an
// organization name containing "; " is kept whole.
func echoAttribution(msg string) engine.EchoNetwork {
	var n engine.EchoNetwork
	msg = strings.TrimSpace(msg)
	if !strings.HasPrefix(msg, "asn=") && !strings.HasPrefix(msg, "org=") && !strings.HasPrefix(msg, "isp=") {
		return n
	}
	keys := []string{"asn=", "org=", "isp="}
	for i, key := range keys {
		start := -1
		if strings.HasPrefix(msg, key) {
			start = 0
		} else if idx := strings.Index(msg, "; "+key); idx >= 0 {
			start = idx + 2
		}
		if start < 0 {
			continue
		}
		value := msg[start+len(key):]
		for _, next := range keys[i+1:] {
			if idx := strings.Index(value, "; "+next); idx >= 0 {
				value = value[:idx]
				break
			}
		}
		value = strings.TrimSpace(value)
		switch key {
		case "asn=":
			n.ASN = value
		case "org=":
			n.Organization = value
		case "isp=":
			n.ISP = value
		}
	}
	return n
}

// applyEchoAttribution fills ASN and organization reported by the echo
// service where the geo database has none.
func applyEchoAttribution(n *netinfo.Network, echo engine.EchoNetwork) {
	if n.ASN == 0 && echo.ASN != "" {
		if v, err := strconv.ParseUint(strings.TrimPrefix(strings.ToUpper(echo.ASN), "AS"), 10, 32); err == nil {
			n.ASN = uint32(v)
		}
	}
	if n.Organization == "" {
		n.Organization = firstNonEmpty(echo.Organization, echo.ISP)
	}
	n.Organization = netinfo.Mask(n.Organization)
}

func (c *Controller) publicResult(r *TaskResult, nodes []model.ProxyNode) {
	r.Selection = publicItems(r.Selection)

	r.NodeEntrances = make(map[string][]netinfo.Network)
	r.NodeEntranceNotes, r.NodeEntranceNotesEN = nil, nil
	entryNotes := map[string]attrNote{}
	entrySelected := slices.Contains(r.SelectedItems, engine.ItemNodeEntry)
	entryResults := map[string]model.Measurement{}
	for _, m := range r.Measurements {
		if m.ItemID == engine.ItemNodeEntry {
			if prev, ok := entryResults[m.NodeID]; !ok || prev.Status != model.StatusSuccess {
				entryResults[m.NodeID] = m
			}
		}
	}
	for _, n := range nodes {
		r.NodeNames[n.InstanceID] = netinfo.Mask(n.Name)
		server := strings.Trim(strings.TrimSpace(n.Server), "[]")
		if ip, err := netip.ParseAddr(server); err == nil {
			info := c.geo.Describe(ip, "")
			r.NodeEntrances[n.InstanceID] = []netinfo.Network{info}
			if note := c.geoNote(info); !note.empty() {
				entryNotes[n.InstanceID] = note
			}
			continue
		}
		if server == "" {
			continue
		}
		// The entry is a domain name: only entry resolution can attribute it.
		if !entrySelected {
			entryNotes[n.InstanceID] = noteEntryDomain
			continue
		}
		m, ok := entryResults[n.InstanceID]
		switch {
		case !ok:
			// Still pending, or the backend ended without it; the cell says so.
		case m.Status == model.StatusSuccess:
			if !m.HasText || strings.TrimSpace(m.Text) == "" {
				entryNotes[n.InstanceID] = noteEntryNoAddress
			}
		default:
			reason, reasonEN, known := model.FriendlyReason(m.Message)
			if !known {
				reason = netinfo.Mask(firstNonEmpty(m.Message, string(m.Status)))
				reasonEN = reason
			}
			entryNotes[n.InstanceID] = attrNote{zh: noteEntryFailedZH + reason, en: noteEntryFailedEN + reasonEN}
		}
	}
	for i := range r.Measurements {
		m := &r.Measurements[i]
		m.Network = nil
		m.Entries = nil
		m.NetworkNote, m.NetworkNoteEN = "", ""
		m.UnlockRelation, m.ExitRegion = "", ""
		safeNetworkText := ""
		if m.ItemID == engine.ItemNodeEntry && m.HasText {
			var display []string
			var found []netinfo.Network
			for _, s := range strings.Fields(m.Text) {
				if ip, err := netip.ParseAddr(s); err == nil {
					n := c.geo.Describe(ip, "")
					found = append(found, n)
					display = append(display, n.String())
				}
			}
			if len(found) > 0 {
				m.Entries = found
				if len(r.NodeEntrances[m.NodeID]) == 0 {
					r.NodeEntrances[m.NodeID] = found
				}
				safeNetworkText = strings.Join(display, " / ")
				if note := c.geoNote(found[0]); !note.empty() {
					m.NetworkNote, m.NetworkNoteEN = note.zh, note.en
					entryNotes[m.NodeID] = note
				} else if entryNotes[m.NodeID].geo {
					delete(entryNotes, m.NodeID)
				}
			} else if m.Status == model.StatusSuccess {
				m.NetworkNote, m.NetworkNoteEN = noteEntryNoAddress.zh, noteEntryNoAddress.en
			}
		}
		for _, prefix := range []string{"ExitIP: ", "EntryIP: "} {
			if strings.HasPrefix(m.Text, prefix) {
				raw, loc, _ := strings.Cut(strings.TrimPrefix(m.Text, prefix), " Location: ")
				if addr, err := netip.ParseAddr(raw); err == nil {
					info := c.geo.Describe(addr, netinfo.Mask(loc))
					if echo := echoAttribution(m.Message); !echo.Empty() {
						applyEchoAttribution(&info, echo)
						// The attribution is structured now; the message
						// carried nothing else.
						m.Message = ""
					}
					m.Network = &info
					note := c.geoNote(info)
					m.NetworkNote, m.NetworkNoteEN = note.zh, note.en
					safeNetworkText = info.String()
				}
			}
		}
		if m.ItemID == engine.ItemDNSRegion && m.Status == model.StatusUnknown {
			c.attributeDNSResolver(m)
		}
		if safeNetworkText != "" {
			m.Text = safeNetworkText
		} else {
			m.Text = netinfo.Mask(m.Text)
		}
		m.Message = netinfo.Mask(m.Message)
		model.ReviewServiceEvidence(m)
		m.DescribeServiceRegion()
		if m.ItemID == "network.dns" && m.HasText {
			if netinfo.Flag(m.Text) != "" {
				m.Text = netinfo.Region(m.Text)
			} else if strings.HasPrefix(m.Text, "🇺🇰") {
				m.Text = "🇬🇧" + strings.TrimPrefix(m.Text, "🇺🇰")
			}
		}
		m.Reason, m.ReasonEN = "", ""
		if m.Status != model.StatusSuccess || m.Message != "" {
			if zh, en, ok := model.FriendlyReason(m.Message); ok {
				m.Reason, m.ReasonEN = zh, en
			}
		}
	}
	correlateUnlockRegions(r.Measurements)
	if len(entryNotes) > 0 {
		r.NodeEntranceNotes = make(map[string]string, len(entryNotes))
		r.NodeEntranceNotesEN = make(map[string]string, len(entryNotes))
		for id, note := range entryNotes {
			r.NodeEntranceNotes[id], r.NodeEntranceNotesEN[id] = note.zh, note.en
		}
	}
	for i := range r.ScriptRuns {
		r.ScriptRuns[i].Message = netinfo.Mask(r.ScriptRuns[i].Message)
	}
	if r.Failure != nil {
		r.Failure = publicFailure(r.Failure)
	}
	for i := range r.BackendRuns {
		if f := r.BackendRuns[i].Failure; f != nil {
			f.Message = netinfo.Mask(f.Message)
		}
	}
	r.BackendStates = backendOutcomes(r.BackendRuns, r.State)
	// Reports show times in the instance time zone (TZ), whatever offset the
	// stored timestamp was written with.
	if !r.GeneratedAt.IsZero() {
		r.GeneratedAt = r.GeneratedAt.Local()
	}
}

// dnsResolverRe finds the resolver address the DNS echo reported.
var dnsResolverRe = regexp.MustCompile(`(?:^|; )resolver=([0-9A-Fa-f:.]+)`)

// attributeDNSResolver completes a DNS region observation whose echo named
// the resolver but not its region: the geo database decides the region of
// the resolver address. Without a database, or without a hit, the cell stays
// unknown and says why.
func (c *Controller) attributeDNSResolver(m *model.Measurement) {
	match := dnsResolverRe.FindStringSubmatch(m.Message)
	if match == nil {
		return
	}
	ip, err := netip.ParseAddr(match[1])
	if err != nil {
		return
	}
	info := c.geo.Describe(ip, "")
	if info.Country == "" {
		// Only the region matters for the DNS resolver.
		note := c.regionNote(info)
		m.NetworkNote, m.NetworkNoteEN = note.zh, note.en
		return
	}
	m.Status = model.StatusSuccess
	m.HasText, m.Text = true, info.Country
	if i := strings.Index(m.Message, "DNSRegion"); i >= 0 {
		m.Message = m.Message[i:]
	}
	m.Message += "; region=geo database"
}

// backendOutcomes summarizes the backend runs of a task for report views:
// whether a backend may still deliver results, ended normally, was canceled
// with the task, or ended without results and why.
func backendOutcomes(runs []BackendRun, task model.TaskState) map[string]model.BackendOutcome {
	if len(runs) == 0 {
		return nil
	}
	canceled := task == model.TaskCanceled || task == model.TaskCanceling
	out := make(map[string]model.BackendOutcome, len(runs))
	for _, run := range runs {
		o := model.BackendOutcome{}
		switch run.State {
		case RunPending:
			o.State = model.BackendRunPending
		case RunRunning, RunReconciling:
			o.State = model.BackendRunRunning
		case RunCompleted:
			o.State = model.BackendRunCompleted
		default:
			o.State = model.BackendRunFailed
		}
		if f := run.Failure; f != nil {
			o.Code = f.Code
			o.Detail = netinfo.Mask(f.Message)
			if zh, en, ok := model.FriendlyReason(f.Message); ok {
				o.Reason, o.ReasonEN = zh, en
			} else {
				o.Reason, o.ReasonEN = "后端未完成："+o.Detail, "Backend did not finish: "+o.Detail
			}
			if strings.Contains(f.Code, "canceled") {
				o.State = model.BackendRunCanceled
			}
		}
		if canceled && o.State != model.BackendRunCompleted {
			o.State = model.BackendRunCanceled
		}
		o.Notice, o.NoticeEN = backendNoticeText(run.Notices)
		out[run.BackendID] = o
	}
	return out
}

func publicFailure(f *model.Failure) *model.Failure {
	if f == nil {
		return nil
	}
	v := *f
	v.Message = netinfo.Mask(v.Message)
	if v.Message == "no test item completed successfully" {
		v.Message = "本次检测没有成功项，可在节点观测中查看原因。"
	}
	return &v
}

// correlateUnlockRegions compares each (NodeID, BackendID)'s exit IP country
// against verified service unlock regions to populate UnlockRelation
// ("native" / "cross_region") and ExitRegion (2-letter ISO code only).
// It never alters Status, Evidence, ServiceRegion, or UnlockLevel.
func correlateUnlockRegions(measurements []model.Measurement) {
	type key struct {
		nodeID    string
		backendID string
	}
	type exitEntry struct {
		country  string
		priority int
	}
	exits := make(map[key]exitEntry)
	for i := range measurements {
		m := &measurements[i]
		if m.Status != model.StatusSuccess || m.Network == nil {
			continue
		}
		prio := 0
		switch m.ItemID {
		case engine.ItemExitIP:
			prio = 3
		case engine.ItemExitV4:
			prio = 2
		case engine.ItemExitV6:
			prio = 1
		default:
			continue
		}
		country := netinfo.CanonicalCountry(m.Network.Country)
		if country == "" {
			continue
		}
		k := key{nodeID: m.NodeID, backendID: m.BackendID}
		if cur, ok := exits[k]; !ok || prio > cur.priority {
			exits[k] = exitEntry{country: country, priority: prio}
		}
	}
	if len(exits) == 0 {
		return
	}
	for i := range measurements {
		m := &measurements[i]
		if !strings.HasPrefix(m.ItemID, "service.") {
			continue
		}
		level := m.UnlockLevel()
		if level != model.UnlockFull && level != model.UnlockPartial {
			continue
		}
		svcCountry := netinfo.CanonicalCountry(m.ServiceRegion)
		if svcCountry == "" {
			continue
		}
		exit, ok := exits[key{nodeID: m.NodeID, backendID: m.BackendID}]
		if !ok || exit.country == "" {
			continue
		}
		m.ExitRegion = exit.country
		if exit.country == svcCountry {
			m.UnlockRelation = model.UnlockRelationNative
		} else {
			m.UnlockRelation = model.UnlockRelationCrossRegion
		}
	}
}
