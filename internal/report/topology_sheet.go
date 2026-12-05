package report

import (
	"fmt"
	"image"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

func topologyMetric(id string) bool {
	switch id {
	case "topology.node_entry", "topology.exit_ip", "topology.exit_v4", "topology.exit_v6":
		return true
	}
	return false
}

type entryGroup struct {
	network      netinfo.Network
	nodes, exits map[string]bool
}

type outbound struct {
	entry, backend, name, node string
	network                    netinfo.Network
	stack                      string
}

type topoDiagnostic struct {
	nodeName    string
	backendName string
	metricLabel string
	reason      string
}

// Split by actual requested measurements so a plain unlock report stays compact.
func reportSections(v model.ReportView) (regular model.ReportView, topo bool) {
	regular = v
	regular.Nodes = nil
	for _, node := range v.Nodes {
		n := node
		n.Metrics = nil
		for _, m := range node.Metrics {
			if topologyMetric(m.ItemID) {
				topo = true
			} else {
				n.Metrics = append(n.Metrics, m)
			}
		}
		if len(n.Metrics) > 0 {
			regular.Nodes = append(regular.Nodes, n)
		}
	}
	return
}

func networkGroupKey(n netinfo.Network) string {
	if n.CIDR != "" {
		return n.CIDR
	}
	if n.Country == "" && n.ASN == 0 && n.Organization == "" && n.Family == "" && n.Detail == "" {
		return ""
	}
	return fmt.Sprintf("%s|%s|%d|%s|%s", n.Family, n.Country, n.ASN, n.Organization, n.Detail)
}

func locationLang(n netinfo.Network, loc reportLocale) string {
	if n.Country == "" {
		return loc.unknownShort
	}
	return loc.region(n.Country)
}

func asLabel(n netinfo.Network) string {
	if n.ASN == 0 {
		return "—"
	}
	return fmt.Sprintf("AS%d", n.ASN)
}

func valueOrDash(s string) string {
	if s == "" {
		return "—"
	}
	return s
}

// compareEntryRef compares entry group reference tags numerically so #2 sorts
// before #10, multi-entry refs (#1,2) compare element-by-element, and missing
// entries ("—") always sort last.
func compareEntryRef(a, b string) int {
	aDash := a == "" || a == "—"
	bDash := b == "" || b == "—"
	if aDash != bDash {
		if aDash {
			return 1
		}
		return -1
	}
	if aDash && bDash {
		return 0
	}
	ap := strings.Split(strings.TrimPrefix(a, "#"), ",")
	bp := strings.Split(strings.TrimPrefix(b, "#"), ",")
	limit := min(len(ap), len(bp))
	for i := 0; i < limit; i++ {
		an, aErr := strconv.Atoi(strings.TrimSpace(ap[i]))
		bn, bErr := strconv.Atoi(strings.TrimSpace(bp[i]))
		if aErr == nil && bErr == nil {
			if an != bn {
				if an < bn {
					return -1
				}
				return 1
			}
		} else if ap[i] != bp[i] {
			if ap[i] < bp[i] {
				return -1
			}
			return 1
		}
	}
	if len(ap) != len(bp) {
		if len(ap) < len(bp) {
			return -1
		}
		return 1
	}
	return 0
}

func topologyRows(v model.ReportView) ([]entryGroup, []outbound) {
	groups, exits, _ := topologyRowsLang(v, model.ReportLangZH, true)
	return groups, exits
}

func topologyRowsLang(v model.ReportView, lang string, maskIP bool) ([]entryGroup, []outbound, []topoDiagnostic) {
	loc := localeFor(lang)
	var groups []entryGroup
	var exits []outbound
	var diags []topoDiagnostic
	indices := map[string]int{}

	seenBackends := map[string]bool{}
	for _, n := range v.Nodes {
		for _, m := range n.Metrics {
			if topologyMetric(m.ItemID) && m.BackendID != "" {
				seenBackends[m.BackendID] = true
			}
		}
	}
	multiBackend := len(seenBackends) > 1

	for _, n := range v.Nodes {
		byBackend := map[string][]model.MetricView{}
		var backends []string
		for _, m := range n.Metrics {
			if !topologyMetric(m.ItemID) {
				continue
			}
			if _, ok := byBackend[m.BackendID]; !ok {
				backends = append(backends, m.BackendID)
			}
			byBackend[m.BackendID] = append(byBackend[m.BackendID], m)
		}
		for _, backend := range backends {
			ms := byBackend[backend]
			entries := n.Entries
			for _, m := range ms {
				if m.ItemID == "topology.node_entry" && len(m.Entries) > 0 {
					entries = m.Entries
				}
			}
			unique := map[string]bool{}
			var results []netinfo.Network
			var missing []string
			for _, m := range ms {
				// Cells still waiting for their backend are not probe issues.
				if m.Status != model.StatusSuccess && !awaiting(m.Status) {
					reason := reportReasonLang(m, lang)
					if reason == "" {
						reason = StatusLabelLang(m.Status, lang)
					}
					bName := ""
					if multiBackend {
						bName = loc.localizeBackendName(v.BackendNames[backend])
					}
					diags = append(diags, topoDiagnostic{
						nodeName:    printableName(n.Name),
						backendName: bName,
						metricLabel: localizeItemLabel(m.ItemID, m.Label, lang, maskIP),
						reason:      reason,
					})
				}
				if m.Network != nil {
					if key := networkGroupKey(*m.Network); key != "" {
						if !unique[key] {
							unique[key] = true
							results = append(results, *m.Network)
						}
						continue
					}
				}
				if m.ItemID == "topology.exit_v6" || m.ItemID == "topology.exit_v4" {
					missing = append(missing, loc.missingStack(strings.TrimPrefix(m.ItemID, "topology.exit_")))
				}
			}
			var refs []string
			seen := map[string]bool{}
			for _, e := range entries {
				key := networkGroupKey(e)
				if key == "" || seen[key] {
					continue
				}
				seen[key] = true
				idx, ok := indices[key]
				if !ok {
					idx = len(groups)
					indices[key] = idx
					groups = append(groups, entryGroup{e, map[string]bool{}, map[string]bool{}})
				}
				g := &groups[idx]
				g.nodes[n.NodeID] = true
				for _, r := range results {
					if rk := networkGroupKey(r); rk != "" {
						g.exits[rk] = true
					}
				}
				refs = append(refs, strconv.Itoa(idx+1))
			}
			if len(results) == 0 {
				results = append(results, netinfo.Network{})
			}
			for _, r := range results {
				stack := r.Family
				if len(missing) > 0 {
					if stack != "" {
						stack += " / "
					}
					stack += strings.Join(missing, " / ")
				}
				exits = append(exits, outbound{entry: valueOrDash(strings.Join(refs, ",")), backend: backend, name: n.Name, node: n.NodeID, network: r, stack: stack})
			}
		}
	}
	sort.SliceStable(exits, func(i, j int) bool {
		a, b := exits[i], exits[j]
		if cmp := compareEntryRef(a.entry, b.entry); cmp != 0 {
			return cmp < 0
		}
		if a.network.Country != b.network.Country {
			return a.network.Country < b.network.Country
		}
		if a.network.ASN != b.network.ASN {
			return a.network.ASN < b.network.ASN
		}
		return a.network.CIDR < b.network.CIDR
	})
	return groups, exits, diags
}

const topoMaxWidth = 1360

type entryRowData struct {
	vals  []string
	lines [][]string
	h     int
}

type topoExitRow struct {
	vals      []string
	lines     [][]string // wrapped lines for columns 0..outColNode-1
	nodeLines [][]string // per-node wrapped lines for the Nodes column
	h         int
	offset    int
}

type topoExitSection struct {
	entryTag  string
	summary   string
	countTag  string
	headerH   int
	offset    int
	rows      []topoExitRow
	totalH    int
}

type preparedTopology struct {
	width        int
	standalone   bool
	showCIDR     bool
	hideEntry    bool
	hideExit     bool
	groups       []entryGroup
	uniqueExits  int
	inHeaders    []string
	inWidths     []int
	inColCIDR    int
	inRows       []entryRowData
	inBodyH      int
	outHeaders   []string
	outWidths    []int
	outColCIDR   int
	outColNode   int
	exitSections []topoExitSection
	totalOutRows int
	outBodyH     int
	summaryRows  [][]summaryKPI
	summaryH     int
	diagnostics  []topoDiagnostic
	entryNote    string
	diagLines    [][]string
}

func inColWeight(col, colCIDR int) int {
	if col == 1 || col == colCIDR {
		return weightMedium
	}
	return weightRegular
}

func exitColWeight(col, colCIDR, colNode int) int {
	switch col {
	case colNode:
		return weightSemiBold
	case 0, colCIDR:
		return weightMedium
	default:
		return weightRegular
	}
}

func measureAdaptiveCols(face *fontFace, headers []string, rows [][]string, mins, maxs []int, entryMinW int) []int {
	cols := make([]int, len(headers))
	for i, h := range headers {
		w := int(math.Ceil(face.measureW(h, 12, weightSemiBold))) + 24
		if i < len(mins) {
			w = max(w, mins[i])
		}
		if i == 0 && entryMinW > 0 {
			w = max(w, entryMinW)
		}
		cols[i] = w
	}
	for _, row := range rows {
		for i, val := range row {
			if i >= len(cols) {
				break
			}
			var need int
			if i == 0 {
				need = int(math.Ceil(face.measureW(val, 11, weightBold))) + 28
			} else {
				need = int(math.Ceil(face.measureW(val, 13, weightMedium))) + 26
			}
			if i < len(maxs) && maxs[i] > 0 {
				need = min(need, maxs[i])
			}
			cols[i] = max(cols[i], need)
		}
	}
	for i := range cols {
		if i < len(maxs) && maxs[i] > 0 {
			cols[i] = min(cols[i], maxs[i])
		}
		if i == 0 && entryMinW > 0 {
			cols[i] = max(cols[i], entryMinW)
		}
	}
	return cols
}

func prepareTopology(face *fontFace, v model.ReportView, minWidth int, standalone bool, opts Options) preparedTopology {
	const margin = 24
	lang := opts.effectiveLang()
	loc := localeFor(lang)
	maskIP := opts.maskIPEnabled()
	showCIDR := !maskIP
	hideEntry := opts.hidesColumn("entry")
	hideExit := opts.hidesColumn("exit")
	groups, out, diags := topologyRowsLang(v, lang, maskIP)

	uniqueExits := map[string]bool{}
	for _, r := range out {
		if key := networkGroupKey(r.network); key != "" {
			uniqueExits[key] = true
		}
	}

	hasDetail := false
	for _, g := range groups {
		if strings.TrimSpace(g.network.Detail) != "" {
			hasDetail = true
			break
		}
	}

	inHeaders := loc.entryHeaders(showCIDR, hasDetail)
	inColCIDR := -1
	if showCIDR {
		inColCIDR = 5
	}
	inRawRows := make([][]string, len(groups))
	for i, g := range groups {
		n := g.network
		tag := "#" + strconv.Itoa(i+1)
		switch {
		case showCIDR && hasDetail:
			inRawRows[i] = []string{tag, locationLang(n, loc), asLabel(n), valueOrDash(n.Organization), valueOrDash(n.Family), valueOrDash(n.CIDR), valueOrDash(n.Detail), strconv.Itoa(len(g.nodes)), strconv.Itoa(len(g.exits))}
		case showCIDR:
			inRawRows[i] = []string{tag, locationLang(n, loc), asLabel(n), valueOrDash(n.Organization), valueOrDash(n.Family), valueOrDash(n.CIDR), strconv.Itoa(len(g.nodes)), strconv.Itoa(len(g.exits))}
		case hasDetail:
			inRawRows[i] = []string{tag, locationLang(n, loc), asLabel(n), valueOrDash(n.Organization), valueOrDash(n.Family), valueOrDash(n.Detail), strconv.Itoa(len(g.nodes)), strconv.Itoa(len(g.exits))}
		default:
			inRawRows[i] = []string{tag, locationLang(n, loc), asLabel(n), valueOrDash(n.Organization), valueOrDash(n.Family), strconv.Itoa(len(g.nodes)), strconv.Itoa(len(g.exits))}
		}
	}

	outHeaders := loc.exitHeaders(showCIDR)
	outColCIDR := -1
	outColNode := 4
	if showCIDR {
		outColCIDR = 4
		outColNode = 5
	}

	backends := map[string]bool{}
	for _, r := range out {
		backends[r.backend] = true
	}

	type rawExitGroup struct {
		vals  []string
		nodes []string
	}
	type rawSection struct {
		entryKey  string
		entryTag  string
		summary   string
		countTag  string
		rows      []rawExitGroup
		nodeSet   map[string]bool
		exitSet   map[string]bool
	}

	formatEntrySectionSummary := func(entryKey string) string {
		if entryKey == "" || entryKey == "—" {
			return loc.unassignedEntry
		}
		parts := strings.Split(entryKey, ",")
		if len(parts) == 1 {
			if idx, err := strconv.Atoi(strings.TrimSpace(parts[0])); err == nil && idx >= 1 && idx <= len(groups) {
				n := groups[idx-1].network
				var segs []string
				segs = append(segs, locationLang(n, loc))
				if n.ASN > 0 {
					asnSeg := fmt.Sprintf("AS%d", n.ASN)
					if n.Organization != "" {
						asnSeg += " " + n.Organization
					}
					segs = append(segs, asnSeg)
				} else if n.Organization != "" {
					segs = append(segs, n.Organization)
				}
				if n.Family != "" {
					segs = append(segs, n.Family)
				}
				if showCIDR && n.CIDR != "" {
					segs = append(segs, n.CIDR)
				}
				return strings.Join(segs, " · ")
			}
		}
		var regions []string
		for _, p := range parts {
			if idx, err := strconv.Atoi(strings.TrimSpace(p)); err == nil && idx >= 1 && idx <= len(groups) {
				reg := locationLang(groups[idx-1].network, loc)
				if !slices.Contains(regions, reg) {
					regions = append(regions, reg)
				}
			}
		}
		if len(regions) > 3 {
			regions = append(regions[:3], "…")
		}
		if len(regions) > 0 {
			return loc.multiEntryLabel + " · " + strings.Join(regions, " / ")
		}
		return loc.multiEntryLabel
	}

	var rawSections []rawSection
	secIndex := map[string]int{}
	var flatMeasureRows [][]string

	for _, r := range out {
		n := r.network
		name := r.name
		if len(backends) > 1 {
			name += " · " + loc.localizeBackendName(v.BackendNames[r.backend])
		}
		entryTag := r.entry
		if entryTag != "—" {
			entryTag = "#" + entryTag
		}
		si, ok := secIndex[r.entry]
		if !ok {
			si = len(rawSections)
			secIndex[r.entry] = si
			rawSections = append(rawSections, rawSection{
				entryKey: r.entry,
				entryTag: entryTag,
				summary:  formatEntrySectionSummary(r.entry),
				nodeSet:  map[string]bool{},
				exitSet:  map[string]bool{},
			})
		}
		sec := &rawSections[si]
		sec.nodeSet[r.node] = true
		if rk := networkGroupKey(r.network); rk != "" {
			sec.exitSet[rk] = true
		}

		var vals []string
		if showCIDR {
			vals = []string{locationLang(n, loc), asLabel(n), valueOrDash(n.Organization), valueOrDash(r.stack), valueOrDash(n.CIDR), name}
		} else {
			vals = []string{locationLang(n, loc), asLabel(n), valueOrDash(n.Organization), valueOrDash(r.stack), name}
		}
		flatMeasureRows = append(flatMeasureRows, vals)

		// Merge consecutive/matching identical exit rows within the same entry section.
		exitMeta := vals[:outColNode]
		merged := false
		for j := range sec.rows {
			if slices.Equal(sec.rows[j].vals[:outColNode], exitMeta) {
				sec.rows[j].nodes = append(sec.rows[j].nodes, name)
				merged = true
				break
			}
		}
		if !merged {
			sec.rows = append(sec.rows, rawExitGroup{
				vals:  vals,
				nodes: []string{name},
			})
		}
	}
	for i := range rawSections {
		sec := &rawSections[i]
		sec.countTag = loc.sectionSummaryCount(len(sec.nodeSet), len(sec.exitSet))
	}

	maxEntryBadgeW := 0
	for i := range groups {
		tw := int(math.Ceil(face.measureW("#"+strconv.Itoa(i+1), 11, weightBold)))
		if tw > maxEntryBadgeW {
			maxEntryBadgeW = tw
		}
	}
	entryColMinW := max(72, min(140, maxEntryBadgeW+28))

	var inMins, inMaxs []int
	switch {
	case showCIDR && hasDetail:
		inMins = []int{entryColMinW, 120, 82, 140, 74, 150, 110, 68, 68}
		inMaxs = []int{140, 210, 118, 250, 100, 220, 180, 96, 96}
	case showCIDR:
		inMins = []int{entryColMinW, 124, 84, 150, 76, 156, 72, 76}
		inMaxs = []int{140, 220, 120, 280, 104, 240, 108, 108}
	case hasDetail:
		inMins = []int{entryColMinW, 124, 84, 150, 76, 120, 72, 72}
		inMaxs = []int{140, 220, 120, 280, 104, 220, 108, 108}
	default:
		inMins = []int{entryColMinW, 128, 86, 160, 78, 76, 76}
		inMaxs = []int{140, 240, 124, 320, 110, 120, 120}
	}

	var outMins, outMaxs []int
	if showCIDR {
		outMins = []int{124, 84, 140, 82, 150, 180}
		outMaxs = []int{210, 118, 260, 156, 230, 380}
	} else {
		outMins = []int{128, 86, 150, 86, 200}
		outMaxs = []int{220, 124, 290, 166, 420}
	}

	inNat := measureAdaptiveCols(face, inHeaders, inRawRows, inMins, inMaxs, entryColMinW)
	outNat := measureAdaptiveCols(face, outHeaders, flatMeasureRows, outMins, outMaxs, 0)

	sumSlice := func(xs []int) int {
		t := 0
		for _, x := range xs {
			t += x
		}
		return t
	}
	natCardW := 0
	if !hideEntry {
		natCardW = max(natCardW, sumSlice(inNat))
	}
	if !hideExit {
		natCardW = max(natCardW, sumSlice(outNat))
	}

	// Adaptive canvas width: compact for single-node topology, bounded for multi-node.
	floorW := 780
	capW := topoMaxWidth
	if standalone && len(v.Nodes) <= 1 {
		floorW = singleNarrowWidth
		capW = 1180
	}
	if minWidth > floorW {
		floorW = minWidth
	}
	if minWidth > capW {
		capW = minWidth
	}
	width := max(floorW, min(capW, natCardW+2*margin))
	cardW := width - 2*margin

	inWidths := scaleColsProtected(inNat, cardW, entryColMinW)
	outWidths := scaleCols(outNat, cardW)

	inRows := make([]entryRowData, len(groups))
	inBodyH := 0
	for i, vals := range inRawRows {
		lines := make([][]string, len(vals))
		rh := 38
		for k, s := range vals {
			lines[k] = wrapTextW(face, s, 13, inColWeight(k, inColCIDR), inWidths[k]-20)
			rh = max(rh, len(lines[k])*19+18)
		}
		inRows[i] = entryRowData{vals: vals, lines: lines, h: rh}
		inBodyH += rh
	}
	if len(groups) == 0 {
		inBodyH = 48
	}

	const exitSectionHeaderH = 38
	exitSections := make([]topoExitSection, 0, len(rawSections))
	curOff := 0
	for _, rs := range rawSections {
		sec := topoExitSection{
			entryTag: rs.entryTag,
			summary:  rs.summary,
			countTag: rs.countTag,
			headerH:  exitSectionHeaderH,
			offset:   curOff,
			rows:     make([]topoExitRow, 0, len(rs.rows)),
		}
		curOff += exitSectionHeaderH
		for _, rg := range rs.rows {
			lines := make([][]string, outColNode)
			rh := 40
			for k := 0; k < outColNode; k++ {
				wt := exitColWeight(k, outColCIDR, outColNode)
				lines[k] = wrapTextW(face, rg.vals[k], 13, wt, outWidths[k]-20)
				rh = max(rh, len(lines[k])*19+18)
			}
			nodeWrapW := outWidths[outColNode] - 20
			if len(rg.nodes) > 1 {
				nodeWrapW = max(60, outWidths[outColNode]-32)
			}
			nodeLines := make([][]string, len(rg.nodes))
			totalNodeLines := 0
			for j, nd := range rg.nodes {
				wl := wrapTextW(face, nd, 13, weightSemiBold, nodeWrapW)
				nodeLines[j] = wl
				totalNodeLines += len(wl)
			}
			nodeGap := max(0, len(rg.nodes)-1) * 4
			rh = max(rh, totalNodeLines*19+nodeGap+18)
			sec.rows = append(sec.rows, topoExitRow{
				vals:      rg.vals,
				lines:     lines,
				nodeLines: nodeLines,
				h:         rh,
				offset:    curOff,
			})
			curOff += rh
		}
		sec.totalH = curOff - sec.offset
		exitSections = append(exitSections, sec)
	}
	outBodyH := curOff
	if len(exitSections) == 0 {
		outBodyH = 48
	}

	// Build wrapped failure diagnostics lines
	var diagLines [][]string
	const maxDiagItems = 20
	for i, d := range diags {
		if i >= maxDiagItems {
			diagLines = append(diagLines, wrapTextW(face, loc.moreDiag(len(diags)-maxDiagItems), 13, weightMedium, cardW-40))
			break
		}
		label := d.nodeName
		if d.backendName != "" {
			label += " [" + d.backendName + "]"
		}
		line := fmt.Sprintf("%s · %s · %s", label, d.metricLabel, d.reason)
		diagLines = append(diagLines, wrapTextW(face, line, 13, weightMedium, cardW-40))
	}
	if standalone && v.Failure != nil {
		diagLines = append(diagLines, wrapTextW(face, failureTextLang(v.Failure, lang), 13, weightSemiBold, cardW-40))
	}

	// Explain why no entry could be grouped (domain entries without entry
	// resolution, failed resolution or no geo database).
	entryNote := loc.noEntryData
	var notes []string
	for _, n := range v.Nodes {
		if n.EntranceNote != "" && !slices.Contains(notes, n.EntranceNote) {
			notes = append(notes, n.EntranceNote)
		}
	}
	if len(notes) > 0 {
		if len(notes) > 2 {
			notes = notes[:2]
		}
		sep := "："
		if loc.en {
			sep = ": "
		}
		entryNote += sep + strings.Join(notes, loc.listSep)
	}

	pt := preparedTopology{
		entryNote:    entryNote,
		width:        width,
		standalone:   standalone,
		showCIDR:     showCIDR,
		hideEntry:    hideEntry,
		hideExit:     hideExit,
		groups:       groups,
		uniqueExits:  len(uniqueExits),
		inHeaders:    inHeaders,
		inWidths:     inWidths,
		inColCIDR:    inColCIDR,
		inRows:       inRows,
		inBodyH:      inBodyH,
		outHeaders:   outHeaders,
		outWidths:    outWidths,
		outColCIDR:   outColCIDR,
		outColNode:   outColNode,
		exitSections: exitSections,
		totalOutRows: len(out),
		outBodyH:     outBodyH,
		diagnostics:  diags,
		diagLines:    diagLines,
	}
	if standalone {
		pt.layoutTopoSummary(face, v, opts)
	}
	return pt
}

func (pt *preparedTopology) layoutTopoSummary(face *fontFace, v model.ReportView, opts Options) {
	lang := opts.effectiveLang()
	loc := localeFor(lang)
	pal := paletteFor(opts.effectiveTheme())
	cardW := pt.width - 48

	items := []summaryKPI{
		{dot: pal.accent, label: loc.kpiNodes, val: strconv.Itoa(len(v.Nodes)), col: pal.ink},
		{dot: pal.speedDown, label: loc.kpiEntries, val: strconv.Itoa(len(pt.groups)), col: pal.ink},
		{dot: pal.success, label: loc.kpiExits, val: strconv.Itoa(pt.uniqueExits), col: pal.ink},
	}
	if len(pt.diagnostics) > 0 {
		items = append(items, summaryKPI{dot: pal.failure, label: loc.kpiIssues, val: strconv.Itoa(len(pt.diagnostics)), col: pal.failure})
	}
	pt.summaryRows, pt.summaryH = layoutKPICardRows(face, items, cardW)
}

func (pt preparedTopology) draw(img *image.RGBA, face *fontFace, v model.ReportView, pal reportPalette, scale int, opts Options) int {
	c := sheetCanvas{img: img, face: face, pal: pal, scale: scale}
	s := c.s()
	lang := opts.effectiveLang()
	loc := localeFor(lang)
	const margin = 24
	width := pt.width
	cardW := width - 2*margin
	brand := opts.effectiveBrand()
	customFooter := opts.effectiveFooter()
	var bandMinY, bandMaxY int
	if img != nil {
		bandMinY, bandMaxY = img.Bounds().Min.Y, img.Bounds().Max.Y
	}

	y := 0
	if pt.standalone {
		c.sheetHeader(width, matrixHeaderH)
		title := loc.topologyTitle
		if opts.hasCustomTitle() {
			title = strings.TrimSpace(opts.Title)
		} else if !loc.isDefaultTitle(v.Title) {
			title = strings.TrimSpace(v.Title)
		}
		c.textW(margin, 15, 22, weightBold, fitW(face, title, 22, weightBold, width-margin*2-170), pal.ink)
		c.brandWordmark(width-margin, 15, 26, brand)
		pc := pal.statePill(v.State)
		metaY := 48
		pw := c.pill(margin, metaY, 22, 11, TaskStateLabelLang(v.State, lang), pc.bg, pc.border, pc.fg, pc.dot)
		meta := loc.topoMeta(len(v.Nodes), len(pt.groups), pt.uniqueExits, pt.showCIDR)
		if v.Page.TotalPages > 1 {
			meta += " · " + loc.pageOf(v.Page.Index+1, v.Page.TotalPages)
		}
		tsText := v.GeneratedAt.Format(reportTimestampFormat)
		tsW := int(math.Ceil(face.measureW(tsText, 11, weightRegular)))
		c.textRightMidW(width-margin, metaY, 22, 11, weightRegular, tsText, pal.subtle)
		c.textMidW(margin+pw+10, metaY, 22, 12, weightMedium, fitW(face, meta, 12, weightMedium, max(80, width-margin*2-pw-tsW-24)), pal.muted)
		y = matrixHeaderH + 14

		// Standalone Topology Hero KPI Stat Cards
		if len(pt.summaryRows) > 0 {
			summaryH := max(kpiCardH, pt.summaryH)
			if img != nil && (y+summaryH)*s > bandMinY && y*s < bandMaxY {
				drawKPICardGrid(c, margin, y, cardW, pt.summaryRows)
			}
			y += summaryH + 14
		}
	} else {
		y = 4
		c.rect(margin, y, cardW, 1, pal.border)
		y += 14
		c.circle(float64(margin+5), float64(y+13), 4.0, pal.accent)
		c.textMidW(margin+16, y, 26, 17, weightBold, loc.topologySubTitle, pal.ink)
		sub := loc.topoSubMeta(len(pt.groups), pt.uniqueExits, pt.showCIDR)
		c.textRightMidW(width-margin, y, 26, 12, weightMedium, sub, pal.muted)
		y += 34
	}

	const secHeadH = 40
	const colHeadH = 32

	// --- Section 1: Entry Summary Card ---
	if !pt.hideEntry {
		inCardH := secHeadH + colHeadH + pt.inBodyH
		c.card(margin, y, cardW, inCardH, 12)

		if img != nil && (y+secHeadH+colHeadH)*s > bandMinY && y*s < bandMaxY {
			c.roundRect(margin+1, y+1, cardW-2, secHeadH, 11, pal.surface)
			c.rect(margin+1, y+secHeadH-10, cardW-2, 10, pal.surface)
			c.rect(margin+1, y+secHeadH, cardW-2, 1, pal.border)
			titleW := int(math.Ceil(face.measureW(loc.entrySummaryTitle, 15, weightBold)))
			c.textMidW(margin+16, y, secHeadH, 15, weightBold, loc.entrySummaryTitle, pal.ink)
			c.tag(margin+16+titleW+10, y+(secHeadH-22)/2, 22, 11, loc.groupCountTag(len(pt.groups)), pal.surfaceSubtle, pal.border, pal.inkSecondary)

			ry := y + secHeadH
			c.rect(margin+1, ry, cardW-2, colHeadH, pal.surfaceSubtle)
			c.rect(margin+1, ry+colHeadH-1, cardW-2, 1, pal.border)
			cx := margin
			for i, title := range pt.inHeaders {
				if i == 0 || i >= len(pt.inHeaders)-2 {
					c.textCenterMidW(cx, pt.inWidths[i], ry, colHeadH, 12, weightSemiBold, fitW(face, title, 12, weightSemiBold, pt.inWidths[i]-8), pal.muted)
				} else {
					c.textMidW(cx+10, ry, colHeadH, 12, weightSemiBold, fitW(face, title, 12, weightSemiBold, pt.inWidths[i]-16), pal.muted)
				}
				cx += pt.inWidths[i]
			}
		}

		ry := y + secHeadH + colHeadH
		if len(pt.groups) == 0 {
			c.textMidW(margin+16, ry, 48, 13, weightMedium, fitW(face, pt.entryNote, 13, weightMedium, cardW-32), pal.muted)
		} else {
			for idx, er := range pt.inRows {
				if img == nil || (ry+er.h)*s <= bandMinY || ry*s >= bandMaxY {
					ry += er.h
					continue
				}
				if idx%2 == 1 {
					if idx == len(pt.inRows)-1 {
						c.roundRect(margin+1, ry, cardW-2, er.h-1, 11, pal.rowStripe)
						c.rect(margin+1, ry, cardW-2, min(11, er.h-1), pal.rowStripe)
					} else {
						c.rect(margin+1, ry, cardW-2, er.h-1, pal.rowStripe)
					}
				}
				cx := margin
				for k, cw := range pt.inWidths {
					switch {
					case k == 0:
						drawEntryBadge(c, face, cx, cw, ry, er.h, er.vals[k])
					case k == 2 && er.vals[k] != "—":
						c.tag(cx+10, ry+(er.h-22)/2, 22, 11, er.vals[k], pal.surfaceSubtle, pal.rule, pal.inkSecondary)
					case k == 4 && er.vals[k] != "—":
						c.tag(cx+10, ry+(er.h-22)/2, 22, 11, er.vals[k], pal.badgeInfo.bg, pal.badgeInfo.border, pal.badgeInfo.fg)
					case k >= len(pt.inWidths)-2:
						c.textCenterMidW(cx, cw, ry, er.h, 13, weightSemiBold, er.vals[k], pal.ink)
					default:
						wt := inColWeight(k, pt.inColCIDR)
						col := pal.inkSecondary
						if wt == weightMedium {
							col = pal.ink
						}
						if len(er.lines[k]) == 1 {
							c.textMidW(cx+10, ry, er.h, 13, wt, er.lines[k][0], col)
						} else {
							startY := ry + (er.h-len(er.lines[k])*19)/2
							for j, line := range er.lines[k] {
								c.textW(cx+10, startY+j*19, 13, wt, line, col)
							}
						}
					}
					cx += cw
				}
				if idx < len(pt.inRows)-1 {
					c.rect(margin+1, ry+er.h-1, cardW-2, 1, pal.rule)
				}
				ry += er.h
			}
		}
		y += inCardH + 16
	}

	// --- Section 2: Per-Entry Grouped Exit Analysis Card ---
	if !pt.hideExit {
		outCardH := secHeadH + colHeadH + pt.outBodyH
		c.card(margin, y, cardW, outCardH, 12)

		if img != nil && (y+secHeadH+colHeadH)*s > bandMinY && y*s < bandMaxY {
			c.roundRect(margin+1, y+1, cardW-2, secHeadH, 11, pal.surface)
			c.rect(margin+1, y+secHeadH-10, cardW-2, 10, pal.surface)
			c.rect(margin+1, y+secHeadH, cardW-2, 1, pal.border)
			titleW := int(math.Ceil(face.measureW(loc.exitSummaryTitle, 15, weightBold)))
			c.textMidW(margin+16, y, secHeadH, 15, weightBold, loc.exitSummaryTitle, pal.ink)
			c.tag(margin+16+titleW+10, y+(secHeadH-22)/2, 22, 11, loc.rowCountTag(pt.totalOutRows), pal.surfaceSubtle, pal.border, pal.inkSecondary)

			ry := y + secHeadH
			c.rect(margin+1, ry, cardW-2, colHeadH, pal.surfaceSubtle)
			c.rect(margin+1, ry+colHeadH-1, cardW-2, 1, pal.border)
			cx := margin
			for i, title := range pt.outHeaders {
				c.textMidW(cx+10, ry, colHeadH, 12, weightSemiBold, fitW(face, title, 12, weightSemiBold, pt.outWidths[i]-16), pal.muted)
				cx += pt.outWidths[i]
			}
		}

		ry := y + secHeadH + colHeadH
		if len(pt.exitSections) == 0 {
			c.textMidW(margin+16, ry, 48, 13, weightMedium, loc.noExitData, pal.muted)
		} else if img != nil && (ry+pt.outBodyH)*s > bandMinY && ry*s < bandMaxY {
			drawGroupedExitSections(c, face, margin, ry, cardW, pt.outWidths, pt.exitSections, pt.outColCIDR, pt.outColNode)
		}

		y += outCardH + 12
	}

	// --- Section 3: Topology Probe Failure Diagnostics ---
	if len(pt.diagLines) > 0 {
		dh := 32
		for _, lines := range pt.diagLines {
			dh += len(lines)*20 + 4
		}
		dh += 8
		if img == nil || ((y+dh)*s > bandMinY && y*s < bandMaxY) {
			c.roundRectBorder(margin, y, cardW, dh, 10, pal.calloutErrorBg, pal.calloutErrorBorder)
			c.textMidW(margin+16, y+6, 22, 12, weightBold, loc.topoDiagTitle, pal.calloutErrorTitle)
			dy := y + 30
			for idx, lines := range pt.diagLines {
				isTaskFail := pt.standalone && v.Failure != nil && idx == len(pt.diagLines)-1
				col := pal.calloutErrorInk
				wt := weightMedium
				if isTaskFail {
					col = pal.calloutErrorTitle
					wt = weightSemiBold
				}
				c.circle(float64(margin+16), float64(dy)+10.0, 2.6, pal.failure)
				for j, line := range lines {
					c.textMidW(margin+26, dy+j*20, 20, 13, wt, line, col)
				}
				dy += len(lines)*20 + 4
			}
		}
		y += dh + 12
	}

	footNote := customFooter
	if footNote == "" {
		if pt.showCIDR {
			footNote = loc.topoFooterCIDR
		} else {
			footNote = loc.topoFooterMasked
		}
	}
	drawReportFooter(c, margin, y, cardW, brand, footNote, v.GeneratedAt.Format(reportTimestampFormat))
	return y + 30
}

func scaleCols(base []int, total int) []int {
	sum := 0
	for _, w := range base {
		sum += w
	}
	out := make([]int, len(base))
	used := 0
	for i, w := range base {
		if i == len(base)-1 {
			out[i] = total - used
		} else {
			out[i] = w * total / sum
			used += out[i]
		}
	}
	return out
}

// scaleColsProtected scales column widths to total while keeping column 0 at
// least minCol0 so multi-entry badges never get squeezed when adapting width.
func scaleColsProtected(base []int, total, minCol0 int) []int {
	if len(base) == 0 {
		return nil
	}
	if len(base) == 1 {
		return []int{total}
	}
	col0 := max(base[0], minCol0)
	if col0 > total/3 {
		col0 = max(minCol0, total/3)
	}
	rest := scaleCols(base[1:], max(len(base)-1, total-col0))
	out := make([]int, len(base))
	out[0] = col0
	copy(out[1:], rest)
	return out
}

func drawGroupedExitSections(c sheetCanvas, face *fontFace, startX, baseY, cardW int, widths []int, sections []topoExitSection, colCIDR, colNode int) {
	if c.img == nil {
		return
	}
	pal := c.pal
	s := c.s()
	b := c.img.Bounds()

	for sIdx, sec := range sections {
		secTop := baseY + sec.offset
		if (secTop+sec.totalH)*s <= b.Min.Y || secTop*s >= b.Max.Y {
			continue
		}

		// 1. Per-Entry Tinted Section Header Bar
		if (secTop+sec.headerH)*s > b.Min.Y && secTop*s < b.Max.Y {
			hdrBg := pal.entryAlt0
			if sec.entryTag == "—" {
				hdrBg = pal.entryAlt1
			}
			c.rect(startX+1, secTop, cardW-2, sec.headerH, hdrBg)
			// Accent stripe along the left inner edge of the section header
			stripeCol := pal.accent
			if sec.entryTag == "—" {
				stripeCol = pal.subtle
			}
			c.rect(startX+1, secTop, 3, sec.headerH, stripeCol)
			if sIdx > 0 {
				c.rect(startX+1, secTop, cardW-2, 1, pal.border)
			}
			c.rect(startX+1, secTop+sec.headerH-1, cardW-2, 1, pal.border)

			// Entry badge pill on left of header bar (generous width so multi-entry badges like #1,2,3,4 never clip)
			badgeMaxW := min(180, cardW/3)
			badgeText, bw := entryBadgeLayout(face, badgeMaxW, sec.entryTag)
			bh := 22
			bx := startX + 12
			by := secTop + (sec.headerH-bh)/2
			if sec.entryTag == "—" {
				c.roundRectBorder(bx, by, bw, bh, 6, pal.badgeNeutral.bg, pal.badgeNeutral.border)
				c.textCenterMidW(bx, bw, by, bh, 11, weightBold, badgeText, pal.badgeNeutral.fg)
			} else {
				c.roundRectBorder(bx, by, bw, bh, 6, pal.badgeEntry.bg, pal.badgeEntry.border)
				c.textCenterMidW(bx, bw, by, bh, 11, weightBold, badgeText, pal.badgeEntry.fg)
			}

			// Right-aligned node/exit count pill
			countW := int(math.Ceil(face.measureW(sec.countTag, 11, weightMedium))) + 14
			countX := startX + cardW - 12 - countW
			c.tag(countX, secTop+(sec.headerH-22)/2, 22, 11, sec.countTag, pal.surface, pal.border, pal.muted)

			// Entry summary text between badge and count pill
			sumX := bx + bw + 10
			sumMaxW := max(40, countX-sumX-12)
			c.textMidW(sumX, secTop, sec.headerH, 12, weightSemiBold, fitW(face, sec.summary, 12, weightSemiBold, sumMaxW), pal.ink)
		}

		// 2. Per-Exit Rows belonging to this Entry
		isLastSection := sIdx == len(sections)-1
		for rIdx, row := range sec.rows {
			top := baseY + row.offset
			h := row.h
			if (top+h)*s <= b.Min.Y || top*s >= b.Max.Y {
				continue
			}
			isLastRowOverall := isLastSection && rIdx == len(sec.rows)-1
			if rIdx%2 == 1 {
				if isLastRowOverall {
					c.roundRect(startX+1, top, cardW-2, h-1, 11, pal.rowStripe)
					c.rect(startX+1, top, cardW-2, min(11, h-1), pal.rowStripe)
				} else {
					c.rect(startX+1, top, cardW-2, h-1, pal.rowStripe)
				}
			}

			cx := startX
			for col := 0; col < colNode; col++ {
				cw := widths[col]
				val := row.vals[col]
				switch {
				case col == 1 && val != "—":
					c.tag(cx+10, top+(h-22)/2, 22, 11, val, pal.surfaceSubtle, pal.rule, pal.inkSecondary)
				case col == 3 && val != "—" && !strings.Contains(val, "/"):
					c.tag(cx+10, top+(h-22)/2, 22, 11, val, pal.badgeInfo.bg, pal.badgeInfo.border, pal.badgeInfo.fg)
				default:
					wt := exitColWeight(col, colCIDR, colNode)
					colInk := pal.inkSecondary
					if col == 0 || col == colCIDR {
						colInk = pal.ink
					}
					lines := row.lines[col]
					if len(lines) == 1 {
						c.textMidW(cx+10, top, h, 13, wt, lines[0], colInk)
					} else {
						startY := top + (h-len(lines)*19)/2
						for j, line := range lines {
							c.textW(cx+10, startY+j*19, 13, wt, line, colInk)
						}
					}
				}
				cx += cw
			}

			// Nodes column: crisp stacked list of nodes routed through this entry -> exit pair
			totalLines := 0
			for _, nl := range row.nodeLines {
				totalLines += len(nl)
			}
			multiNode := len(row.nodeLines) > 1
			nodeGap := max(0, len(row.nodeLines)-1) * 4
			blockH := totalLines*19 + nodeGap
			ny := top + (h-blockH)/2
			for _, nl := range row.nodeLines {
				if multiNode {
					c.circle(float64(cx+14), float64(ny)+9.5, 2.2, pal.accent)
					for _, line := range nl {
						c.textMidW(cx+22, ny, 19, 13, weightSemiBold, line, pal.ink)
						ny += 19
					}
					ny += 4
				} else {
					for _, line := range nl {
						c.textMidW(cx+10, ny, 19, 13, weightSemiBold, line, pal.ink)
						ny += 19
					}
				}
			}

			if !isLastRowOverall && rIdx < len(sec.rows)-1 {
				c.rect(startX+1, top+h-1, cardW-2, 1, pal.rule)
			}
		}
	}
}

func entryBadgeLayout(face *fontFace, cw int, val string) (text string, bw int) {
	maxBW := max(12, cw-12)
	maxTextW := max(8, maxBW-14)
	text = fitW(face, val, 11, weightBold, maxTextW)
	tw := int(math.Ceil(face.measureW(text, 11, weightBold)))
	bw = max(min(36, maxBW), min(maxBW, tw+14))
	return text, bw
}

func drawEntryBadge(c sheetCanvas, face *fontFace, x, cw, top, h int, val string) {
	text, bw := entryBadgeLayout(face, cw, val)
	bh := 22
	bx := x + (cw-bw)/2
	by := top + (h-bh)/2
	c.roundRectBorder(bx, by, bw, bh, 6, c.pal.badgeEntry.bg, c.pal.badgeEntry.border)
	c.textCenterMidW(bx, bw, by, bh, 11, weightBold, text, c.pal.badgeEntry.fg)
}
