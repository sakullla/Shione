package report

import (
	"fmt"
	"image"
	"image/color"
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

// isPureTopology reports whether v contains topology observations without
// regular latency, connectivity, bandwidth, unlock, or auxiliary probe items.
// The built-in topology preset (node_entry + exit_* + network.dns) also counts
// as pure topology when detailed topology items are present.
func isPureTopology(v model.ReportView) bool {
	hasTopo := false
	hasDetailedTopo := false
	hasDNS := false
	for _, node := range v.Nodes {
		for _, m := range node.Metrics {
			if topologyMetric(m.ItemID) {
				hasTopo = true
				if m.ItemID != "topology.exit_ip" {
					hasDetailedTopo = true
				}
				continue
			}
			if m.ItemID == "node.kernel" || m.ItemID == "topology.entry_ip" {
				continue
			}
			if m.ItemID == "network.dns" {
				hasDNS = true
				continue
			}
			return false
		}
	}
	if !hasTopo {
		return false
	}
	if hasDNS && !hasDetailedTopo {
		return false
	}
	return true
}

// shouldRenderTopology decides whether a report renders as the standalone
// topology sheet rather than the regular matrix or single-node detail sheet.
// Regular tasks containing topology.exit_ip never concatenate a topology sheet
// below the matrix; they show exit region as a compact matrix column unless
// opts.ViewMode explicitly requests "topology".
func shouldRenderTopology(v model.ReportView, opts Options) bool {
	switch opts.effectiveViewMode() {
	case model.ReportViewTopology:
		return true
	case model.ReportViewMatrix:
		return false
	default:
		return isPureTopology(v)
	}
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
	nodeIndex   int
	nodeName    string
	backendName string
	metricLabel string
	reason      string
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

	var backendIDs []string
	for _, n := range v.Nodes {
		for _, m := range n.Metrics {
			if topologyMetric(m.ItemID) && !slices.Contains(backendIDs, m.BackendID) {
				backendIDs = append(backendIDs, m.BackendID)
			}
		}
	}

	for index, n := range v.Nodes {
		ordinal := v.Page.Index*v.Page.Size + index + 1
		name := fmt.Sprintf("%d. %s", ordinal, printableName(n.Name))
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
		// When explicitly viewing a task in topology mode without exit metrics,
		// still group any resolved node entries so the topology view is useful.
		if len(backends) == 0 && len(n.Entries) > 0 {
			backends = []string{""}
		}
		for _, backend := range backends {
			bName := ""
			if len(backendIDs) > 1 {
				bName = reportBackendName(v, backend, backendIDs, lang)
			}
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
				if m.Status != model.StatusSuccess && !awaiting(m.Status) {
					reason := reportReasonLang(m, lang)
					if reason == "" {
						reason = StatusLabelLang(m.Status, lang)
					}
					diags = append(diags, topoDiagnostic{
						nodeIndex: ordinal, nodeName: name,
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
				rowName := name
				if bName != "" {
					rowName += " · " + bName
				}
				exits = append(exits, outbound{entry: valueOrDash(strings.Join(refs, ",")), backend: backend, name: rowName, node: n.NodeID, network: r, stack: stack})
			}
		}
	}
	sort.SliceStable(exits, func(i, j int) bool {
		a, b := exits[i], exits[j]
		if cmp := compareEntryRef(a.entry, b.entry); cmp != 0 {
			return cmp < 0
		}
		aUnknown := strings.TrimSpace(a.network.Country) == ""
		bUnknown := strings.TrimSpace(b.network.Country) == ""
		if aUnknown != bUnknown {
			return !aUnknown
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

type topoIssueGroup struct {
	topoDiagnostic
	nodes    []string
	lastNode int
	count    int
}

// Join only identical observations. Ordinals distinguish nodes with the same
// display name and keep the affected-node count independent of the item count.
func groupedTopoIssues(diags []topoDiagnostic) ([]topoIssueGroup, int) {
	type key struct{ backend, metric, reason string }
	var groups []topoIssueGroup
	indices := map[key]int{}
	affected := map[int]bool{}
	for _, d := range diags {
		affected[d.nodeIndex] = true
		k := key{d.backendName, d.metricLabel, d.reason}
		i, ok := indices[k]
		if !ok {
			i = len(groups)
			indices[k] = i
			groups = append(groups, topoIssueGroup{topoDiagnostic: d})
		}
		g := &groups[i]
		g.count++
		if len(g.nodes) == 0 || g.lastNode != d.nodeIndex {
			g.lastNode = d.nodeIndex
			name := d.nodeName
			if len(g.nodes) >= 3 {
				name = fmt.Sprintf("#%d", d.nodeIndex)
			}
			g.nodes = append(g.nodes, name)
		}
	}
	return groups, len(affected)
}

const topoMaxWidth = 1280

type entryRowData struct {
	vals  []string
	lines [][]string
	h     int
}

type topoExitRow struct {
	vals      []string
	lines     [][]string
	nodeLines [][]string
	h         int
	offset    int
}

type topoExitSection struct {
	entryTag  string
	summary   string
	countTag  string
	exitCount int
	headerH   int
	offset    int
	rows      []topoExitRow
	totalH    int
}

type topoDiagRow struct {
	nodeLabel   string
	metricLabel string
	reason      string
	singleLine  bool
	headerLines []string
	reasonLines []string
	isFailure   bool
	failLines   []string
	h           int
}

type preparedTopology struct {
	width           int
	showCIDR        bool
	hideEntry       bool
	hideExit        bool
	groups          []entryGroup
	uniqueExits     int
	inHeaders       []string
	inWidths        []int
	inColCIDR       int
	inRows          []entryRowData
	inBodyH         int
	outHeaders      []string
	outWidths       []int
	outColCIDR      int
	outColNode      int
	exitSections    []topoExitSection
	totalOutRows    int
	outBodyH        int
	tableBodyH      int
	diagnostics     []topoDiagnostic
	affected        int
	entryNote       string
	diagLines       [][]string
	diagRows        []topoDiagRow
	diagOmitted     int
	diagOmittedText string
	backends        []string
	footer          footerLayout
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
		w := int(math.Ceil(face.measureW(h, 12, weightSemiBold))) + 20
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
				need = int(math.Ceil(face.measureW(val, 11, weightBold))) + 24
			} else {
				need = int(math.Ceil(face.measureW(val, 12, weightMedium))) + 22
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

func prepareTopology(face *fontFace, v model.ReportView, opts Options) preparedTopology {
	const margin = matrixMargin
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

	type rawExitGroup struct {
		vals  []string
		nodes []string
	}
	type rawSection struct {
		entryKey string
		entryTag string
		summary  string
		countTag string
		rows     []rawExitGroup
		nodeSet  map[string]bool
		exitSet  map[string]bool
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
				if strings.TrimSpace(n.Detail) != "" {
					segs = append(segs, strings.TrimSpace(n.Detail))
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
		secKey := r.entry
		entryTag := r.entry
		if hideEntry {
			secKey = ""
			entryTag = ""
		} else if entryTag != "—" {
			entryTag = "#" + entryTag
		}
		si, ok := secIndex[secKey]
		if !ok {
			si = len(rawSections)
			secIndex[secKey] = si
			rawSections = append(rawSections, rawSection{
				entryKey: secKey,
				entryTag: entryTag,
				summary:  formatEntrySectionSummary(secKey),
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
	entryColMinW := max(64, min(132, maxEntryBadgeW+24))

	var inMins, inMaxs []int
	switch {
	case showCIDR && hasDetail:
		inMins = []int{entryColMinW, 112, 78, 132, 70, 140, 100, 62, 62}
		inMaxs = []int{132, 190, 110, 230, 96, 200, 170, 90, 90}
	case showCIDR:
		inMins = []int{entryColMinW, 116, 80, 140, 72, 146, 66, 68}
		inMaxs = []int{132, 200, 114, 260, 100, 220, 96, 96}
	case hasDetail:
		inMins = []int{entryColMinW, 116, 80, 140, 72, 110, 66, 66}
		inMaxs = []int{132, 200, 114, 260, 100, 200, 96, 96}
	default:
		inMins = []int{entryColMinW, 120, 82, 150, 74, 70, 70}
		inMaxs = []int{132, 220, 118, 290, 104, 108, 108}
	}

	var outMins, outMaxs []int
	if showCIDR {
		outMins = []int{112, 76, 150, 84, 136, 190}
		outMaxs = []int{176, 104, 270, 132, 196, 380}
	} else {
		outMins = []int{116, 78, 168, 84, 220}
		outMaxs = []int{184, 108, 300, 132, 440}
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
	if hideExit && !hideEntry {
		natCardW = sumSlice(inNat)
	} else if !hideExit {
		natCardW = sumSlice(outNat)
	}

	floorW := 780
	capW := topoMaxWidth
	if len(v.Nodes) <= 1 {
		floorW = singleNarrowWidth
		capW = 1080
	}
	width := max(floorW, min(capW, natCardW+2*margin))
	cardW := width - 2*margin

	inWidths := scaleColsProtected(inNat, cardW, entryColMinW)
	outWidths := scaleCols(outNat, cardW)

	inRows := make([]entryRowData, len(groups))
	inBodyH := 0
	for i, vals := range inRawRows {
		lines := make([][]string, len(vals))
		rh := 32
		for k, s := range vals {
			lines[k] = wrapTextW(face, s, 12, inColWeight(k, inColCIDR), inWidths[k]-16)
			rh = max(rh, len(lines[k])*17+14)
		}
		inRows[i] = entryRowData{vals: vals, lines: lines, h: rh}
		inBodyH += rh
	}
	if len(groups) == 0 {
		inBodyH = 42
	}

	const exitSectionHeaderH = 36
	exitSections := make([]topoExitSection, 0, len(rawSections))
	curOff := 0
	for _, rs := range rawSections {
		secHeaderH := exitSectionHeaderH
		if hideEntry {
			secHeaderH = 0
		}
		sec := topoExitSection{
			entryTag:  rs.entryTag,
			summary:   rs.summary,
			countTag:  rs.countTag,
			exitCount: len(rs.exitSet),
			headerH:   secHeaderH,
			offset:    curOff,
			rows:      make([]topoExitRow, 0, len(rs.rows)),
		}
		curOff += secHeaderH
		for _, rg := range rs.rows {
			lines := make([][]string, outColNode)
			rh := 32
			for k := 0; k < outColNode; k++ {
				wt := exitColWeight(k, outColCIDR, outColNode)
				lines[k] = wrapTextW(face, rg.vals[k], 12, wt, outWidths[k]-16)
				rh = max(rh, len(lines[k])*17+14)
			}
			nodeWrapW := max(60, outWidths[outColNode]-24)
			nodeLines := make([][]string, len(rg.nodes))
			totalNodeLines := 0
			for j, nd := range rg.nodes {
				wl := wrapTextW(face, nd, 12, weightSemiBold, nodeWrapW)
				nodeLines[j] = wl
				totalNodeLines += len(wl)
			}
			nodeGap := max(0, len(rg.nodes)-1) * 4
			padY := 14
			if len(rg.nodes) > 1 {
				padY = 16
			}
			rh = max(rh, totalNodeLines*17+nodeGap+padY)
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
		outBodyH = 42
	}

	var diagLines [][]string
	var diagRows []topoDiagRow
	const maxDiagItems = 12
	diagTextMaxW := max(120, cardW-38)
	const diagSep = " · "
	diagSepW := int(math.Ceil(face.measureW(diagSep, 12, weightRegular)))
	diagOmitted := 0
	diagOmittedText := ""
	grouped, affected := groupedTopoIssues(diags)
	shown := 0
	for i, d := range grouped {
		if i >= maxDiagItems {
			diagOmitted = len(diags) - shown
			diagOmittedText = loc.moreDiag(diagOmitted)
			diagLines = append(diagLines, wrapTextW(face, diagOmittedText, 11, weightRegular, diagTextMaxW))
			break
		}
		shown += d.count
		label := strings.Join(d.nodes, loc.listSep)
		if d.count > 1 {
			label = fmt.Sprintf("×%d  %s", d.count, label)
		}
		if d.backendName != "" {
			label += " [" + d.backendName + "]"
		}
		line := fmt.Sprintf("%s · %s · %s", label, d.metricLabel, d.reason)
		diagLines = append(diagLines, wrapTextW(face, line, 12, weightMedium, diagTextMaxW))

		nodeW := int(math.Ceil(face.measureW(label, 12, weightMedium)))
		metricW := int(math.Ceil(face.measureW(d.metricLabel, 12, weightRegular)))
		reasonW := int(math.Ceil(face.measureW(d.reason, 12, weightRegular)))
		if nodeW+diagSepW+metricW+diagSepW+reasonW <= diagTextMaxW {
			diagRows = append(diagRows, topoDiagRow{
				nodeLabel:   label,
				metricLabel: d.metricLabel,
				reason:      d.reason,
				singleLine:  true,
				h:           22,
			})
		} else {
			rLines := wrapTextW(face, d.reason, 12, weightRegular, diagTextMaxW)
			if nodeW+diagSepW+metricW <= diagTextMaxW {
				diagRows = append(diagRows, topoDiagRow{
					nodeLabel:   label,
					metricLabel: d.metricLabel,
					reason:      d.reason,
					reasonLines: rLines,
					h:           (1+len(rLines))*18 + 5,
				})
			} else {
				hLines := wrapTextW(face, label+diagSep+d.metricLabel, 12, weightMedium, diagTextMaxW)
				diagRows = append(diagRows, topoDiagRow{
					nodeLabel:   label,
					metricLabel: d.metricLabel,
					reason:      d.reason,
					headerLines: hLines,
					reasonLines: rLines,
					h:           (len(hLines)+len(rLines))*18 + 5,
				})
			}
		}
	}
	taskReason := failureTextLang(v.Failure, lang)
	duplicate := slices.ContainsFunc(diagRows, func(row topoDiagRow) bool { return row.reason == taskReason })
	if taskReason != "" && !duplicate {
		fLines := wrapTextW(face, taskReason, 12, weightSemiBold, diagTextMaxW)
		diagLines = append(diagLines, fLines)
		diagRows = append(diagRows, topoDiagRow{
			isFailure: true,
			failLines: fLines,
			h:         len(fLines)*18 + 5,
		})
	}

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

	tableBodyH := outBodyH
	if hideExit && !hideEntry {
		tableBodyH = inBodyH
	}

	var backendIDs []string
	for _, n := range v.Nodes {
		for _, m := range n.Metrics {
			if m.BackendID != "" && !slices.Contains(backendIDs, m.BackendID) {
				backendIDs = append(backendIDs, m.BackendID)
			}
		}
	}
	fm := buildFooterMeta(v, opts, backendIDs, "", "")
	fl := measureStructuredFooter(face, width, fm)

	return preparedTopology{
		entryNote:    entryNote,
		width:        width,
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
		tableBodyH:   tableBodyH,
		diagnostics:  diags, affected: affected,
		diagLines:       diagLines,
		diagRows:        diagRows,
		diagOmitted:     diagOmitted,
		diagOmittedText: diagOmittedText,
		backends:        backendIDs,
		footer:          fl,
	}
}

func (pt preparedTopology) draw(img *image.RGBA, face *fontFace, v model.ReportView, pal reportPalette, scale int, opts Options) int {
	c := sheetCanvas{img: img, face: face, pal: pal, scale: scale}
	s := c.s()
	lang := opts.effectiveLang()
	loc := localeFor(lang)
	const margin = matrixMargin
	width := pt.width
	cardW := width - 2*margin
	var bandMinY, bandMaxY int
	if img != nil {
		bandMinY, bandMaxY = img.Bounds().Min.Y, img.Bounds().Max.Y
	}

	title := loc.topologyTitle
	if opts.hasCustomTitle() {
		title = strings.TrimSpace(opts.Title)
	} else if !loc.isDefaultTitle(v.Title) {
		title = strings.TrimSpace(v.Title)
	}

	var backendNames []string
	for _, id := range pt.backends {
		backendNames = append(backendNames, reportBackendName(v, id, pt.backends, lang))
	}

	kpis := []summaryItem{
		{label: loc.kpiNodes, val: strconv.Itoa(len(v.Nodes)), col: pal.ink},
		{label: loc.kpiEntries, val: strconv.Itoa(len(pt.groups)), col: pal.badgeEntry.fg},
		{label: loc.kpiExits, val: strconv.Itoa(pt.uniqueExits), col: pal.ink},
	}
	if len(pt.diagnostics) > 0 {
		kpis = append(kpis,
			summaryItem{label: loc.kpiIssues, val: strconv.Itoa(pt.affected), col: pal.badgeFailure.fg},
			summaryItem{label: loc.kpiIssueItems, val: strconv.Itoa(len(pt.diagnostics)), col: pal.badgeFailure.fg})
	}
	pageTag := ""
	if v.Page.TotalPages > 1 {
		pageTag = loc.pageOf(v.Page.Index+1, v.Page.TotalPages)
	}

	// 1. Unified Top Bar (first page vs continuation pages)
	headerH := drawReportTopBar(c, width, topBarInfo{
		title:     title,
		state:     v.State,
		timestamp: v.GeneratedAt.Format(reportTimestampFormat),
		kpis:      kpis,
		backends:  backendNames,
		pageTag:   pageTag,
		page:      v.Page,
		lang:      lang,
	})
	topGap := 12
	if isContinuationPage(v.Page) {
		topGap = 8
	}
	y := headerH + topGap

	const colHeadH = 30
	cardR := cardRadius(pal.style)
	cardBorder := cardBorderColor(pal)
	hdrR := max(0, cardR-1)
	rowDividerCol := pal.rule
	if pal.style == model.ReportStyleClassic {
		rowDividerCol = pal.gridH
	}

	drawColsGrid := func(startX, topY, h int, widths []int) {
		if pal.style != model.ReportStyleClassic || h <= 0 || len(widths) <= 1 {
			return
		}
		gx := startX
		for i := 0; i < len(widths)-1; i++ {
			gx += widths[i]
			c.rect(gx, topY, 1, h, pal.gridV)
		}
	}

	// 2. Single Cohesive Entry Gateway -> Exit Routing Table (or Entry-only when exit is hidden)
	if !pt.hideExit {
		noteH := 0
		if !pt.hideEntry && len(pt.groups) == 0 && len(v.Nodes) > 0 {
			noteH = 30
		}
		outCardH := noteH + colHeadH + pt.outBodyH
		c.cardBordered(margin, y, cardW, outCardH, cardR, cardBorder)

		curY := y
		if noteH > 0 {
			if img == nil || ((curY+noteH)*s > bandMinY && curY*s < bandMaxY) {
				c.roundRect(margin+1, curY+1, cardW-2, noteH-1, hdrR, pal.headerBg)
				if hdrR > 0 {
					c.rect(margin+1, curY+noteH-hdrR-1, cardW-2, hdrR+1, pal.headerBg)
				}
				c.rect(margin+1, curY+noteH-1, cardW-2, 1, rowDividerCol)
				c.textMidW(margin+12, curY, noteH, 12, weightMedium, fitW(face, pt.entryNote, 12, weightMedium, cardW-24), pal.muted)
			}
			curY += noteH
		}

		if img == nil || ((curY+colHeadH)*s > bandMinY && curY*s < bandMaxY) {
			if noteH == 0 {
				c.roundRect(margin+1, curY+1, cardW-2, colHeadH-1, hdrR, pal.headerBg)
				if hdrR > 0 {
					c.rect(margin+1, curY+colHeadH-hdrR-1, cardW-2, hdrR+1, pal.headerBg)
				}
			} else {
				c.rect(margin+1, curY, cardW-2, colHeadH, pal.headerBg)
			}
			drawColsGrid(margin, curY+1, colHeadH-2, pt.outWidths)
			colHeadBot := cardBorder
			if pal.style == model.ReportStyleMinimal {
				colHeadBot = pal.rule
			}
			c.rect(margin+1, curY+colHeadH-1, cardW-2, 1, colHeadBot)
			cx := margin
			for i, colTitle := range pt.outHeaders {
				if i == 3 {
					c.textCenterMidW(cx, pt.outWidths[i], curY, colHeadH, 12, weightSemiBold, fitW(face, colTitle, 12, weightSemiBold, pt.outWidths[i]-8), pal.ink)
				} else if i == pt.outColNode {
					c.textMidW(cx+14, curY, colHeadH, 12, weightSemiBold, fitW(face, colTitle, 12, weightSemiBold, pt.outWidths[i]-20), pal.ink)
				} else {
					c.textMidW(cx+10, curY, colHeadH, 12, weightSemiBold, fitW(face, colTitle, 12, weightSemiBold, pt.outWidths[i]-16), pal.ink)
				}
				cx += pt.outWidths[i]
			}
		}

		ry := curY + colHeadH
		if len(pt.exitSections) == 0 {
			c.textMidW(margin+12, ry, 42, 12, weightMedium, loc.noExitData, pal.muted)
		} else if img != nil && (ry+pt.outBodyH)*s > bandMinY && ry*s < bandMaxY {
			drawGroupedExitSections(c, face, margin, ry, cardW, hdrR, pt.outWidths, pt.exitSections, pt.outColCIDR, pt.outColNode, loc)
		}
		y += outCardH + 12
	} else if !pt.hideEntry {
		inCardH := colHeadH + pt.inBodyH
		c.cardBordered(margin, y, cardW, inCardH, cardR, cardBorder)

		if img == nil || ((y+colHeadH)*s > bandMinY && y*s < bandMaxY) {
			c.roundRect(margin+1, y+1, cardW-2, colHeadH-1, hdrR, pal.headerBg)
			if hdrR > 0 {
				c.rect(margin+1, y+colHeadH-hdrR-1, cardW-2, hdrR+1, pal.headerBg)
			}
			drawColsGrid(margin, y+1, colHeadH-2, pt.inWidths)
			colHeadBot := cardBorder
			if pal.style == model.ReportStyleMinimal {
				colHeadBot = pal.rule
			}
			c.rect(margin+1, y+colHeadH-1, cardW-2, 1, colHeadBot)
			cx := margin
			for i, colTitle := range pt.inHeaders {
				if i == 0 || i >= len(pt.inHeaders)-2 {
					c.textCenterMidW(cx, pt.inWidths[i], y, colHeadH, 12, weightSemiBold, fitW(face, colTitle, 12, weightSemiBold, pt.inWidths[i]-8), pal.ink)
				} else {
					c.textMidW(cx+10, y, colHeadH, 12, weightSemiBold, fitW(face, colTitle, 12, weightSemiBold, pt.inWidths[i]-16), pal.ink)
				}
				cx += pt.inWidths[i]
			}
		}

		ry := y + colHeadH
		if len(pt.groups) == 0 {
			c.textMidW(margin+12, ry, 42, 12, weightMedium, fitW(face, pt.entryNote, 12, weightMedium, cardW-24), pal.muted)
		} else {
			for idx, er := range pt.inRows {
				if img == nil || (ry+er.h)*s <= bandMinY || ry*s >= bandMaxY {
					ry += er.h
					continue
				}
				if idx%2 == 1 && pal.style != model.ReportStyleMinimal {
					if idx == len(pt.inRows)-1 {
						c.roundRect(margin+1, ry, cardW-2, er.h-1, hdrR, pal.rowStripe)
						if hdrR > 0 {
							c.rect(margin+1, ry, cardW-2, min(hdrR, er.h-1), pal.rowStripe)
						}
					} else {
						c.rect(margin+1, ry, cardW-2, er.h-1, pal.rowStripe)
					}
				}
				cx := margin
				for k, cw := range pt.inWidths {
					switch {
					case k == 0:
						drawEntryBadge(c, face, cx, cw, ry, er.h, er.vals[k])
					case k >= len(pt.inWidths)-2:
						c.textCenterMidW(cx, cw, ry, er.h, 12, weightSemiBold, er.vals[k], pal.ink)
					default:
						wt := inColWeight(k, pt.inColCIDR)
						col := pal.inkSecondary
						if wt == weightMedium {
							col = pal.ink
						}
						if isUnresolvedTopoCell(er.vals[k], loc) {
							wt = weightRegular
							if k == 1 {
								col = pal.muted
							} else {
								col = pal.subtle
							}
						}
						if len(er.lines[k]) == 1 {
							c.textMidW(cx+10, ry, er.h, 12, wt, er.lines[k][0], col)
						} else {
							startY := ry + (er.h-len(er.lines[k])*17)/2
							for j, line := range er.lines[k] {
								c.textW(cx+10, startY+j*17, 12, wt, line, col)
							}
						}
					}
					cx += cw
				}
				drawColsGrid(margin, ry, er.h-1, pt.inWidths)
				if idx < len(pt.inRows)-1 {
					c.rect(margin+1, ry+er.h-1, cardW-2, 1, rowDividerCol)
				}
				ry += er.h
			}
		}
		y += inCardH + 12
	}

	// 3. Calm Structured Probe Anomaly Card
	if len(pt.diagRows) > 0 {
		const diagHeadH = 32
		const diagTopPad = 8
		const diagBotPad = 6
		const diagOmitH = 26
		dh := diagHeadH + diagTopPad
		for _, dr := range pt.diagRows {
			dh += dr.h
		}
		if pt.diagOmitted > 0 {
			dh += diagOmitH + 2
		} else {
			dh += diagBotPad
		}

		diagCanvas := c
		diagCanvas.pal.surface = pal.calloutErrorBg
		diagCanvas.cardBordered(margin, y, cardW, dh, cardR, pal.calloutErrorBorder)

		if img != nil && (y+dh)*s > bandMinY && y*s < bandMaxY {
			drawLeftCardAccentBar(c, margin, y, cardW, dh, cardR, 3, pal.failure)

			// Structured 32pt header strip
			hdrDiv := blendRGBA(pal.calloutErrorBg, pal.calloutErrorBorder, 0.72)
			c.rect(margin+4, y+diagHeadH-1, cardW-5, 1, hdrDiv)
			c.circle(float64(margin+17), float64(y)+float64(diagHeadH)/2.0, 3.0, pal.failure)
			c.textMidW(margin+27, y, diagHeadH, 12, weightSemiBold, loc.topoDiagTitle, pal.calloutErrorTitle)

			// A task summary explains the run and is never an extra failed observation.
			countBadge := fmt.Sprintf("%s %d", loc.kpiIssueItems, len(pt.diagnostics))
			if len(pt.diagnostics) == 0 {
				countBadge = TaskStateLabelLang(v.State, lang)
			}
			cbw := int(math.Ceil(face.measureW(countBadge, 11, weightSemiBold))) + 14
			cbh := 19
			cbx := margin + cardW - 12 - cbw
			cby := y + (diagHeadH-cbh)/2
			if pal.style == model.ReportStyleClassic {
				c.roundRectBorder(cbx, cby, cbw, cbh, 4, pal.badgeFailure.bg, pal.badgeFailure.border)
			} else {
				c.roundRect(cbx, cby, cbw, cbh, 5, pal.badgeFailure.bg)
			}
			c.textCenterMidW(cbx, cbw, cby, cbh, 11, weightSemiBold, countBadge, pal.badgeFailure.fg)

			// De-emphasized 3-part row typography
			const diagSep = " · "
			sepW := int(math.Ceil(face.measureW(diagSep, 12, weightRegular)))
			dotCol := blendRGBA(pal.calloutErrorBg, pal.failure, 0.52)
			dy := y + diagHeadH + diagTopPad
			textX := margin + 24
			for _, dr := range pt.diagRows {
				if (dy+dr.h)*s <= bandMinY || dy*s >= bandMaxY {
					dy += dr.h
					continue
				}
				if dr.isFailure {
					c.circle(float64(margin+15), float64(dy)+9.0, 2.2, pal.failure)
					for j, line := range dr.failLines {
						c.textMidW(textX, dy+j*18, 18, 12, weightSemiBold, line, pal.calloutErrorTitle)
					}
					dy += dr.h
					continue
				}
				c.circle(float64(margin+15), float64(dy)+9.0, 1.8, dotCol)
				if dr.singleLine {
					cx := textX
					c.textMidW(cx, dy, 18, 12, weightMedium, dr.nodeLabel, pal.ink)
					cx += int(math.Ceil(face.measureW(dr.nodeLabel, 12, weightMedium)))
					c.textMidW(cx, dy, 18, 12, weightRegular, diagSep, pal.subtle)
					cx += sepW
					c.textMidW(cx, dy, 18, 12, weightRegular, dr.metricLabel, pal.inkSecondary)
					cx += int(math.Ceil(face.measureW(dr.metricLabel, 12, weightRegular)))
					c.textMidW(cx, dy, 18, 12, weightRegular, diagSep, pal.subtle)
					cx += sepW
					c.textMidW(cx, dy, 18, 12, weightRegular, dr.reason, pal.calloutErrorInk)
				} else {
					lineIdx := 0
					if len(dr.headerLines) > 0 {
						for _, hl := range dr.headerLines {
							c.textMidW(textX, dy+lineIdx*18, 18, 12, weightMedium, hl, pal.ink)
							lineIdx++
						}
					} else {
						cx := textX
						c.textMidW(cx, dy, 18, 12, weightMedium, dr.nodeLabel, pal.ink)
						cx += int(math.Ceil(face.measureW(dr.nodeLabel, 12, weightMedium)))
						c.textMidW(cx, dy, 18, 12, weightRegular, diagSep, pal.subtle)
						cx += sepW
						c.textMidW(cx, dy, 18, 12, weightRegular, dr.metricLabel, pal.inkSecondary)
						lineIdx = 1
					}
					for _, rl := range dr.reasonLines {
						c.textMidW(textX, dy+lineIdx*18, 18, 12, weightRegular, rl, pal.calloutErrorInk)
						lineIdx++
					}
				}
				dy += dr.h
			}

			if pt.diagOmitted > 0 && (dy+diagOmitH)*s > bandMinY && dy*s < bandMaxY {
				omitRule := blendRGBA(pal.calloutErrorBg, pal.calloutErrorBorder, 0.55)
				c.rect(margin+14, dy+2, cardW-26, 1, omitRule)
				c.textMidW(textX, dy+4, diagOmitH-2, 11, weightRegular, pt.diagOmittedText, pal.muted)
			}
		}
		y += dh + 12
	}

	// 4. Unified 2-Line Structured Metadata Footer (single-page or last page only)
	if !showBottomFooter(v.Page) {
		return y
	}
	return y + drawStructuredFooter(c, width, y, pt.footer)
}

func scaleCols(base []int, total int) []int {
	sum := 0
	for _, w := range base {
		sum += w
	}
	if sum <= 0 {
		return make([]int, len(base))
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

func isUnresolvedTopoCell(val string, loc reportLocale) bool {
	s := strings.TrimSpace(val)
	return s == "" || s == "—" || s == loc.unknownShort
}

// drawLeftCardAccentBar paints a band-safe vertical accent bar clipped neatly
// inside the 1pt inner rounded boundary of a card.
func drawLeftCardAccentBar(c sheetCanvas, x, y, w, h, r, barW int, col color.RGBA) {
	if c.img == nil || w <= 2 || h <= 2 || barW <= 0 {
		return
	}
	s := c.s()
	ix, iy, iw, ih := (x+1)*s, (y+1)*s, (w-2)*s, (h-2)*s
	ir := min(max(0, (r-1)*s), iw/2, ih/2)
	bw := min(barW*s, iw)
	b := c.img.Bounds()
	y0, y1 := max(iy, b.Min.Y), min(iy+ih, b.Max.Y)
	x0, x1 := max(ix, b.Min.X), min(ix+bw, b.Max.X)
	if y0 >= y1 || x0 >= x1 {
		return
	}
	colA := float64(col.A) / 255.0
	for py := y0; py < y1; py++ {
		for px := x0; px < x1; px++ {
			cover := 1.0
			if d, inCorner := cornerDist(px, py, ix, iy, iw, ih, ir); inCorner {
				cover = math.Max(0, math.Min(1, float64(ir)-d+0.5))
			}
			if cover > 0 {
				blendPixel(c.img, px, py, col, cover*colA)
			}
		}
	}
}

func drawGroupedExitSections(c sheetCanvas, face *fontFace, startX, baseY, cardW, hdrR int, widths []int, sections []topoExitSection, colCIDR, colNode int, loc reportLocale) {
	if c.img == nil {
		return
	}
	pal := c.pal
	s := c.s()
	b := c.img.Bounds()
	rowDividerCol := pal.rule
	if pal.style == model.ReportStyleClassic {
		rowDividerCol = pal.gridH
	}

	for sIdx, sec := range sections {
		secTop := baseY + sec.offset
		if (secTop+sec.totalH)*s <= b.Min.Y || secTop*s >= b.Max.Y {
			continue
		}

		// 1. Calm Inbound Group Header Bar with inset accent pill & quiet count chip
		if sec.headerH > 0 && (secTop+sec.headerH)*s > b.Min.Y && secTop*s < b.Max.Y {
			isUnknownEntry := sec.entryTag == "—"
			hdrBg := pal.entryAlt0
			accentCol := pal.accent
			if isUnknownEntry {
				hdrBg = pal.entryAlt1
				accentCol = pal.borderStrong
			}
			if pal.style == model.ReportStyleMinimal {
				hdrBg = pal.surfaceSubtle
			}
			c.rect(startX+1, secTop, cardW-2, sec.headerH, hdrBg)
			if sIdx > 0 {
				c.rect(startX+1, secTop, cardW-2, 1, pal.borderStrong)
			}
			secBotCol := pal.border
			if pal.style == model.ReportStyleMinimal {
				secBotCol = pal.rule
			}
			c.rect(startX+1, secTop+sec.headerH-1, cardW-2, 1, secBotCol)

			// Inset 3x18pt vertical accent pill (modern) or 2x18pt hairline (classic/minimal)
			accentH := 18
			accentY := secTop + (sec.headerH-accentH)/2
			if pal.style == model.ReportStyleModern {
				c.roundRectAlphaF(float64(startX+8), float64(accentY), 3, float64(accentH), 1.5, accentCol, 1.0)
			} else {
				c.roundRect(startX+8, accentY, 2, accentH, 1, accentCol)
			}

			// Soft #1 entry chip
			badgeMaxW := min(160, cardW/3)
			badgeText, bw := entryBadgeLayout(face, badgeMaxW, sec.entryTag)
			bh := 20
			bx := startX + 17
			by := secTop + (sec.headerH-bh)/2
			if isUnknownEntry {
				if pal.style == model.ReportStyleClassic {
					c.roundRectBorder(bx, by, bw, bh, 4, pal.badgeNeutral.bg, pal.badgeNeutral.border)
				} else if pal.style == model.ReportStyleMinimal {
					c.roundRect(bx, by, bw, bh, 5, pal.badgeNeutral.bg)
				} else {
					c.roundRectBorder(bx, by, bw, bh, 6, pal.badgeNeutral.bg, blendRGBA(pal.badgeNeutral.bg, pal.border, 0.78))
				}
				c.textCenterMidW(bx, bw, by, bh, 11, weightSemiBold, badgeText, pal.badgeNeutral.fg)
			} else {
				if pal.style == model.ReportStyleClassic {
					c.roundRectBorder(bx, by, bw, bh, 4, pal.badgeEntry.bg, pal.badgeEntry.border)
				} else if pal.style == model.ReportStyleMinimal {
					c.roundRect(bx, by, bw, bh, 5, pal.badgeEntry.bg)
				} else {
					c.roundRectBorder(bx, by, bw, bh, 6, pal.badgeEntry.bg, blendRGBA(pal.badgeEntry.bg, pal.badgeEntry.border, 0.68))
				}
				c.textCenterMidW(bx, bw, by, bh, 11, weightBold, badgeText, pal.badgeEntry.fg)
			}

			// Quiet right count chip (recessed pal.muted when 0 exits)
			countInk := pal.inkSecondary
			if sec.exitCount == 0 {
				countInk = pal.muted
			}
			countTextW := int(math.Ceil(face.measureW(sec.countTag, 11, weightMedium)))
			pillW := countTextW + 14
			pillH := 20
			pillX := startX + cardW - 12 - pillW
			pillY := secTop + (sec.headerH-pillH)/2
			switch pal.style {
			case model.ReportStyleClassic:
				c.roundRectBorder(pillX, pillY, pillW, pillH, 4, pal.surface, pal.border)
				c.textCenterMidW(pillX, pillW, pillY, pillH, 11, weightMedium, sec.countTag, countInk)
			case model.ReportStyleMinimal:
				c.textRightMidW(startX+cardW-12, secTop, sec.headerH, 11, weightMedium, sec.countTag, countInk)
			default:
				if sec.exitCount == 0 {
					c.roundRect(pillX, pillY, pillW, pillH, 6, pal.surface)
				} else {
					c.roundRectBorder(pillX, pillY, pillW, pillH, 6, pal.surface, blendRGBA(pal.surface, pal.border, 0.78))
				}
				c.textCenterMidW(pillX, pillW, pillY, pillH, 11, weightMedium, sec.countTag, countInk)
			}

			sumX := bx + bw + 8
			sumMaxW := max(40, pillX-sumX-10)
			sumInk := pal.ink
			if isUnknownEntry {
				sumInk = pal.inkSecondary
			}
			c.textMidW(sumX, secTop, sec.headerH, 13, weightSemiBold, fitW(face, sec.summary, 13, weightSemiBold, sumMaxW), sumInk)
		}

		// 2. Deduplicated Exit Rows for this Entry Gateway
		isLastSection := sIdx == len(sections)-1
		for rIdx, row := range sec.rows {
			top := baseY + row.offset
			h := row.h
			if (top+h)*s <= b.Min.Y || top*s >= b.Max.Y {
				continue
			}
			isLastRowOverall := isLastSection && rIdx == len(sec.rows)-1
			if rIdx%2 == 1 && pal.style != model.ReportStyleMinimal {
				if isLastRowOverall {
					c.roundRect(startX+1, top, cardW-2, h-1, hdrR, pal.rowStripe)
					if hdrR > 0 {
						c.rect(startX+1, top, cardW-2, min(hdrR, h-1), pal.rowStripe)
					}
				} else {
					c.rect(startX+1, top, cardW-2, h-1, pal.rowStripe)
				}
			}

			multiNode := len(row.nodeLines) > 1
			cx := startX
			for col := 0; col < colNode; col++ {
				cw := widths[col]
				wt := exitColWeight(col, colCIDR, colNode)
				colInk := pal.inkSecondary
				if col == 0 || col == colCIDR {
					colInk = pal.ink
				}
				lines := row.lines[col]
				if col == 3 {
					// Compact centered IPv4 / IPv6 neutral chip or recessed missing-stack text.
					val := strings.TrimSpace(row.vals[col])
					if len(lines) == 1 && (val == "IPv4" || val == "IPv6") {
						pw := min(cw-12, int(math.Ceil(face.measureW(val, 11, weightMedium)))+14)
						ph := 19
						px := cx + (cw-pw)/2
						py := top + (h-ph)/2
						if multiNode {
							py = top + 7
						}
						switch pal.style {
						case model.ReportStyleClassic:
							c.roundRectBorder(px, py, pw, ph, 4, pal.badgeNeutral.bg, pal.badgeNeutral.border)
							c.textCenterMidW(px, pw, py, ph, 11, weightMedium, val, pal.badgeNeutral.fg)
						case model.ReportStyleMinimal:
							c.textCenterMidW(cx, cw, py, ph, 11, weightMedium, val, pal.inkSecondary)
						default:
							c.roundRectBorder(px, py, pw, ph, 6, pal.badgeNeutral.bg, blendRGBA(pal.badgeNeutral.bg, pal.badgeNeutral.border, 0.55))
							c.textCenterMidW(px, pw, py, ph, 11, weightMedium, val, pal.badgeNeutral.fg)
						}
					} else {
						stackInk := pal.subtle
						if strings.Contains(val, "IPv4") || strings.Contains(val, "IPv6") {
							stackInk = pal.muted
						}
						if len(lines) == 1 {
							if multiNode {
								c.textCenterMidW(cx, cw, top+8, 18, 11, weightRegular, lines[0], stackInk)
							} else {
								c.textCenterMidW(cx, cw, top, h, 11, weightRegular, lines[0], stackInk)
							}
						} else {
							startY := top + 8
							if !multiNode {
								startY = top + (h-len(lines)*17)/2
							}
							for j, line := range lines {
								c.textCenterMidW(cx, cw, startY+j*17, 17, 11, weightRegular, line, stackInk)
							}
						}
					}
					cx += cw
					continue
				}
				if isUnresolvedTopoCell(row.vals[col], loc) {
					wt = weightRegular
					if col == 0 {
						colInk = pal.muted
					} else {
						colInk = pal.subtle
					}
				}
				if len(lines) == 1 {
					if multiNode {
						c.textMidW(cx+10, top+8, 18, 12, wt, lines[0], colInk)
					} else {
						c.textMidW(cx+10, top, h, 12, wt, lines[0], colInk)
					}
				} else {
					startY := top + 8
					if !multiNode {
						startY = top + (h-len(lines)*17)/2
					}
					for j, line := range lines {
						c.textW(cx+10, startY+j*17, 12, wt, line, colInk)
					}
				}
				cx += cw
			}

			totalLines := 0
			for _, nl := range row.nodeLines {
				totalLines += len(nl)
			}
			nodeGap := max(0, len(row.nodeLines)-1) * 4
			blockH := totalLines*17 + nodeGap
			ny := top + (h-blockH)/2
			if multiNode {
				ny = top + 8
				// Soft vertical guide rail marks grouped nodes while keeping all flags flush-aligned.
				railH := max(12, blockH-2)
				c.roundRect(cx+6, ny+1, 2, railH, 1, blendRGBA(pal.surface, pal.accent, 0.44))
			}
			for _, nl := range row.nodeLines {
				for _, line := range nl {
					c.textMidW(cx+14, ny, 17, 12, weightSemiBold, line, pal.ink)
					ny += 17
				}
				if multiNode {
					ny += 4
				}
			}

			if !isLastRowOverall && rIdx < len(sec.rows)-1 {
				c.rect(startX+1, top+h-1, cardW-2, 1, rowDividerCol)
			}
			if pal.style == model.ReportStyleClassic {
				gx := startX
				for col := 0; col < len(widths)-1; col++ {
					gx += widths[col]
					c.rect(gx, top, 1, h-1, pal.gridV)
				}
			}
		}
	}
}

func entryBadgeLayout(face *fontFace, cw int, val string) (text string, bw int) {
	maxBW := max(12, cw-12)
	maxTextW := max(8, maxBW-14)
	text = fitW(face, val, 11, weightBold, maxTextW)
	tw := int(math.Ceil(face.measureW(text, 11, weightBold)))
	bw = max(min(34, maxBW), min(maxBW, tw+14))
	return text, bw
}

func drawEntryBadge(c sheetCanvas, face *fontFace, x, cw, top, h int, val string) {
	text, bw := entryBadgeLayout(face, cw, val)
	bh := 20
	bx := x + (cw-bw)/2
	by := top + (h-bh)/2
	c.roundRect(bx, by, bw, bh, 4, c.pal.badgeEntry.bg)
	c.textCenterMidW(bx, bw, by, bh, 11, weightBold, text, c.pal.badgeEntry.fg)
}
