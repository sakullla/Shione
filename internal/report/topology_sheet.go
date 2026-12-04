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

func location(n netinfo.Network) string {
	if n.Country == "" {
		return "未知"
	}
	return netinfo.Region(n.Country)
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

func topologyRows(v model.ReportView) ([]entryGroup, []outbound) {
	var groups []entryGroup
	var exits []outbound
	indices := map[string]int{}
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
					missing = append(missing, strings.TrimPrefix(m.ItemID, "topology.exit_")+" 未取得")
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
		if a.entry != b.entry {
			return a.entry < b.entry
		}
		if a.network.Country != b.network.Country {
			return a.network.Country < b.network.Country
		}
		if a.network.ASN != b.network.ASN {
			return a.network.ASN < b.network.ASN
		}
		return a.network.CIDR < b.network.CIDR
	})
	return groups, exits
}

const topoWidth = 1360

type entryRowData struct {
	vals  []string
	lines [][]string
	h     int
}

type preparedTopology struct {
	width       int
	standalone  bool
	showCIDR    bool
	hideEntry   bool
	hideExit    bool
	groups      []entryGroup
	uniqueExits int
	inHeaders   []string
	inWidths    []int
	inColCIDR   int
	inRows      []entryRowData
	inBodyH     int
	outHeaders  []string
	outWidths   []int
	outColCIDR  int
	outColNode  int
	rows        [][]string
	offsets     []int
	outBodyH    int
}

func prepareTopology(face *fontFace, v model.ReportView, width int, standalone bool, opts Options) preparedTopology {
	const margin = 24
	if width < topoWidth {
		width = topoWidth
	}
	cardW := width - 2*margin
	showCIDR := !opts.maskIPEnabled()
	hideEntry := opts.hidesColumn("entry")
	hideExit := opts.hidesColumn("exit")
	groups, out := topologyRows(v)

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

	var inHeaders []string
	var inWidths []int
	inColCIDR := -1
	switch {
	case showCIDR && hasDetail:
		inHeaders = []string{"入口", "地区", "ASN", "组织", "地址族", "入口网段 CIDR", "详细地区", "节点数", "出口数"}
		inWidths = scaleCols([]int{68, 210, 106, 250, 86, 216, 178, 95, 95}, cardW)
		inColCIDR = 5
	case showCIDR:
		inHeaders = []string{"入口", "地区", "ASN", "组织", "地址族", "入口网段 CIDR", "节点数", "出口网段数"}
		inWidths = scaleCols([]int{76, 240, 118, 300, 96, 254, 110, 110}, cardW)
		inColCIDR = 5
	case hasDetail:
		inHeaders = []string{"入口", "地区", "ASN", "组织", "地址族", "详细地区", "节点数", "出口数"}
		inWidths = scaleCols([]int{72, 236, 114, 300, 96, 244, 118, 118}, cardW)
	default:
		inHeaders = []string{"入口", "地区", "ASN", "组织", "地址族", "节点数", "出口数"}
		inWidths = scaleCols([]int{80, 280, 128, 386, 108, 150, 150}, cardW)
	}

	inRows := make([]entryRowData, len(groups))
	inBodyH := 0
	for i, g := range groups {
		n := g.network
		var vals []string
		switch {
		case showCIDR && hasDetail:
			vals = []string{"#" + strconv.Itoa(i+1), location(n), asLabel(n), valueOrDash(n.Organization), valueOrDash(n.Family), valueOrDash(n.CIDR), valueOrDash(n.Detail), strconv.Itoa(len(g.nodes)), strconv.Itoa(len(g.exits))}
		case showCIDR:
			vals = []string{"#" + strconv.Itoa(i+1), location(n), asLabel(n), valueOrDash(n.Organization), valueOrDash(n.Family), valueOrDash(n.CIDR), strconv.Itoa(len(g.nodes)), strconv.Itoa(len(g.exits))}
		case hasDetail:
			vals = []string{"#" + strconv.Itoa(i+1), location(n), asLabel(n), valueOrDash(n.Organization), valueOrDash(n.Family), valueOrDash(n.Detail), strconv.Itoa(len(g.nodes)), strconv.Itoa(len(g.exits))}
		default:
			vals = []string{"#" + strconv.Itoa(i+1), location(n), asLabel(n), valueOrDash(n.Organization), valueOrDash(n.Family), strconv.Itoa(len(g.nodes)), strconv.Itoa(len(g.exits))}
		}
		lines := make([][]string, len(vals))
		rh := 38
		for k, s := range vals {
			lines[k] = wrapTextW(face, s, 13, weightRegular, inWidths[k]-20)
			rh = max(rh, len(lines[k])*19+18)
		}
		inRows[i] = entryRowData{vals: vals, lines: lines, h: rh}
		inBodyH += rh
	}
	if len(groups) == 0 {
		inBodyH = 48
	}

	var outHeaders []string
	var outWidths []int
	outColCIDR := -1
	outColNode := 5
	if showCIDR {
		outHeaders = []string{"入口", "出口地区", "ASN", "组织", "地址族", "出口网段 CIDR", "节点名称"}
		outWidths = scaleCols([]int{76, 172, 112, 250, 142, 222, 330}, cardW)
		outColCIDR = 5
		outColNode = 6
	} else {
		outHeaders = []string{"入口", "出口地区", "ASN", "组织", "地址族", "节点名称"}
		outWidths = scaleCols([]int{80, 210, 124, 310, 166, 414}, cardW)
		outColNode = 5
	}

	backends := map[string]bool{}
	for _, r := range out {
		backends[r.backend] = true
	}
	rows := make([][]string, 0, len(out))
	for _, r := range out {
		n := r.network
		name := r.name
		if len(backends) > 1 {
			name += " · " + v.BackendNames[r.backend]
		}
		entryTag := r.entry
		if entryTag != "—" {
			entryTag = "#" + entryTag
		}
		if showCIDR {
			rows = append(rows, []string{entryTag, location(n), asLabel(n), valueOrDash(n.Organization), valueOrDash(r.stack), valueOrDash(n.CIDR), name})
		} else {
			rows = append(rows, []string{entryTag, location(n), asLabel(n), valueOrDash(n.Organization), valueOrDash(r.stack), name})
		}
	}

	offsets := make([]int, 0, len(rows)+1)
	offsets = append(offsets, 0)
	for _, row := range rows {
		rh := 38
		for k, val := range row {
			wt := weightRegular
			if k == 1 || k == outColNode {
				wt = weightMedium
			}
			rh = max(rh, 19*len(wrapTextW(face, val, 13, wt, outWidths[k]-20))+18)
		}
		offsets = append(offsets, offsets[len(offsets)-1]+rh)
	}
	outBodyH := offsets[len(offsets)-1]
	if len(rows) == 0 {
		outBodyH = 48
	}

	return preparedTopology{
		width:       width,
		standalone:  standalone,
		showCIDR:    showCIDR,
		hideEntry:   hideEntry,
		hideExit:    hideExit,
		groups:      groups,
		uniqueExits: len(uniqueExits),
		inHeaders:   inHeaders,
		inWidths:    inWidths,
		inColCIDR:   inColCIDR,
		inRows:      inRows,
		inBodyH:     inBodyH,
		outHeaders:  outHeaders,
		outWidths:   outWidths,
		outColCIDR:  outColCIDR,
		outColNode:  outColNode,
		rows:        rows,
		offsets:     offsets,
		outBodyH:    outBodyH,
	}
}

func (pt preparedTopology) draw(img *image.RGBA, face *fontFace, v model.ReportView, pal reportPalette, scale int, opts Options) int {
	c := sheetCanvas{img: img, face: face, pal: pal, scale: scale}
	s := c.s()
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
		const headerH = 78
		c.sheetHeader(width, headerH)
		title := "汐音 · 节点拓扑分析"
		if opts.hasCustomTitle() {
			title = strings.TrimSpace(opts.Title)
		} else if t := strings.TrimSpace(v.Title); t != "" && t != defaultReportTitle {
			title = t
		}
		c.textW(margin, 13, 22, weightBold, fitW(face, title, 22, weightBold, width-margin*2-140), pal.ink)
		c.brandWordmark(width-margin, 14, 24, brand)
		pc := pal.statePill(v.State)
		metaY := 44
		pw := c.pill(margin, metaY, 22, 11, TaskStateLabel(v.State), pc.bg, pc.border, pc.fg, pc.dot)
		var meta string
		if pt.showCIDR {
			meta = fmt.Sprintf("%d 个节点 · %d 个入口网段 · %d 个出口网段",
				len(v.Nodes), len(pt.groups), pt.uniqueExits)
		} else {
			meta = fmt.Sprintf("%d 个节点 · %d 个入口分组 · %d 个出口分组",
				len(v.Nodes), len(pt.groups), pt.uniqueExits)
		}
		if v.Page.TotalPages > 1 {
			meta += fmt.Sprintf(" · 第 %d/%d 页", v.Page.Index+1, v.Page.TotalPages)
		}
		c.textMidW(margin+pw+10, metaY, 22, 12, weightMedium, fitW(face, meta, 12, weightMedium, width-margin*2-pw-12), pal.muted)
		y = headerH + 16
	} else {
		y = 4
		c.rect(margin, y, cardW, 1, pal.border)
		y += 14
		c.textMidW(margin, y, 26, 17, weightBold, "节点拓扑分析", pal.ink)
		sub := fmt.Sprintf("%d 个入口分组 · %d 个出口分组", len(pt.groups), pt.uniqueExits)
		if pt.showCIDR {
			sub = fmt.Sprintf("%d 个入口网段 · %d 个出口网段", len(pt.groups), pt.uniqueExits)
		}
		c.textRightMidW(width-margin, y, 26, 12, weightMedium, sub, pal.muted)
		y += 34
	}

	const secHeadH = 38
	const colHeadH = 32

	// --- Section 1: Entry Summary Card ---
	if !pt.hideEntry {
		inCardH := secHeadH + colHeadH + pt.inBodyH
		c.card(margin, y, cardW, inCardH, 10)

		if img != nil && (y+secHeadH+colHeadH)*s > bandMinY && y*s < bandMaxY {
			c.roundRect(margin+1, y+1, cardW-2, secHeadH, 9, pal.surface)
			c.rect(margin+1, y+secHeadH-8, cardW-2, 8, pal.surface)
			c.rect(margin+1, y+secHeadH, cardW-2, 1, pal.border)
			c.textMidW(margin+16, y, secHeadH, 15, weightBold, "入口汇总", pal.ink)
			c.tag(margin+86, y+(secHeadH-22)/2, 22, 11, fmt.Sprintf("%d 组", len(pt.groups)), pal.surfaceSubtle, pal.border, pal.inkSecondary)

			ry := y + secHeadH
			c.rect(margin+1, ry, cardW-2, colHeadH, pal.surfaceSubtle)
			c.rect(margin+1, ry+colHeadH-1, cardW-2, 1, pal.border)
			cx := margin
			for i, title := range pt.inHeaders {
				if i == 0 || i >= len(pt.inHeaders)-2 {
					c.textCenterMidW(cx, pt.inWidths[i], ry, colHeadH, 12, weightSemiBold, title, pal.muted)
				} else {
					c.textMidW(cx+10, ry, colHeadH, 12, weightSemiBold, title, pal.muted)
				}
				cx += pt.inWidths[i]
			}
		}

		ry := y + secHeadH + colHeadH
		if len(pt.groups) == 0 {
			c.textMidW(margin+16, ry, 48, 13, weightMedium, "未取得入口数据", pal.muted)
		} else {
			for idx, er := range pt.inRows {
				if img == nil || (ry+er.h)*s <= bandMinY || ry*s >= bandMaxY {
					ry += er.h
					continue
				}
				if idx%2 == 1 {
					if idx == len(pt.inRows)-1 {
						c.roundRect(margin+1, ry, cardW-2, er.h-1, 9, pal.rowStripe)
						c.rect(margin+1, ry, cardW-2, min(9, er.h-1), pal.rowStripe)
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
						c.tag(cx+10, ry+(er.h-22)/2, 22, 11, er.vals[k], pal.surfaceSubtle, pal.border, pal.inkSecondary)
					case k == 4 && er.vals[k] != "—":
						c.tag(cx+10, ry+(er.h-22)/2, 22, 11, er.vals[k], pal.badgeInfo.bg, pal.badgeInfo.border, pal.badgeInfo.fg)
					case k >= len(pt.inWidths)-2:
						c.textCenterMidW(cx, cw, ry, er.h, 13, weightSemiBold, er.vals[k], pal.ink)
					default:
						wt := weightRegular
						col := pal.inkSecondary
						if k == 1 || k == pt.inColCIDR {
							wt = weightMedium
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

	// --- Section 2: Exit Analysis Card ---
	if !pt.hideExit {
		outCardH := secHeadH + colHeadH + pt.outBodyH
		c.card(margin, y, cardW, outCardH, 10)

		if img != nil && (y+secHeadH+colHeadH)*s > bandMinY && y*s < bandMaxY {
			c.roundRect(margin+1, y+1, cardW-2, secHeadH, 9, pal.surface)
			c.rect(margin+1, y+secHeadH-8, cardW-2, 8, pal.surface)
			c.rect(margin+1, y+secHeadH, cardW-2, 1, pal.border)
			c.textMidW(margin+16, y, secHeadH, 15, weightBold, "出口分析", pal.ink)
			c.tag(margin+86, y+(secHeadH-22)/2, 22, 11, fmt.Sprintf("%d 条记录", len(pt.rows)), pal.surfaceSubtle, pal.border, pal.inkSecondary)

			ry := y + secHeadH
			c.rect(margin+1, ry, cardW-2, colHeadH, pal.surfaceSubtle)
			c.rect(margin+1, ry+colHeadH-1, cardW-2, 1, pal.border)
			cx := margin
			for i, title := range pt.outHeaders {
				if i == 0 {
					c.textCenterMidW(cx, pt.outWidths[i], ry, colHeadH, 12, weightSemiBold, title, pal.muted)
				} else {
					c.textMidW(cx+10, ry, colHeadH, 12, weightSemiBold, title, pal.muted)
				}
				cx += pt.outWidths[i]
			}
		}

		ry := y + secHeadH + colHeadH
		if len(pt.rows) == 0 {
			c.textMidW(margin+16, ry, 48, 13, weightMedium, "未取得出口分析数据", pal.muted)
		} else if img != nil && (ry+pt.outBodyH)*s > bandMinY && ry*s < bandMaxY {
			drawExitGroups(c, face, margin, ry, pt.outWidths, pt.rows, pt.offsets, pt.outColCIDR, pt.outColNode)
		}

		y += outCardH + 12
	}

	footNote := customFooter
	if footNote == "" {
		if pt.showCIDR {
			footNote = "入口按候选网段归组 · 出口网段按 CIDR 去重"
		} else {
			footNote = "入口按地区与 ASN 归组 · 已隐藏 IP 与网段"
		}
	}
	drawReportFooter(c, margin, y, cardW, brand, footNote, v.GeneratedAt.Format("2006-01-02 15:04 MST"))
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

func drawExitGroups(c sheetCanvas, face *fontFace, startX, baseY int, widths []int, rows [][]string, offsets []int, colCIDR, colNode int) {
	if c.img == nil {
		return
	}
	pal := c.pal
	s := c.s()
	b := c.img.Bounds()
	x := startX
	for col, cw := range widths {
		groupIdx := 0
		for start := 0; start < len(rows); {
			end := start + 1
			if col < len(widths)-1 {
				for end < len(rows) && slices.Equal(rows[start][:col+1], rows[end][:col+1]) {
					end++
				}
			}
			top := baseY + offsets[start]
			h := offsets[end] - offsets[start]
			if (top+h)*s <= b.Min.Y || top*s >= b.Max.Y {
				start = end
				groupIdx++
				continue
			}
			val := rows[start][col]

			bg := pal.surface
			if col == 0 {
				if groupIdx%2 == 0 {
					bg = pal.entryAlt0
				} else {
					bg = pal.entryAlt1
				}
			} else if col == len(widths)-1 && start%2 == 1 {
				bg = pal.rowStripe
			}
			rx, rw := x, cw
			if col == 0 {
				rx += 1
				rw -= 1
			}
			if col == len(widths)-1 {
				rw -= 1
			}
			if bg != pal.surface {
				if end == len(rows) && (col == 0 || col == len(widths)-1) {
					c.roundRect(rx, top, rw, h-1, 9, bg)
					c.rect(rx, top, rw, min(9, h-1), bg)
					if col == 0 && rw > 9 {
						c.rect(rx+rw-9, top+h-1-min(9, h-1), 9, min(9, h-1), bg)
					}
					if col == len(widths)-1 && rw > 9 {
						c.rect(rx, top+h-1-min(9, h-1), 9, min(9, h-1), bg)
					}
				} else {
					c.rect(rx, top, rw, h-1, bg)
				}
			}

			switch {
			case col == 0 && val != "—":
				drawEntryBadge(c, face, x, cw, top, h, val)
			case col == 2 && val != "—":
				c.tag(x+10, top+(h-22)/2, 22, 11, val, pal.surfaceSubtle, pal.border, pal.inkSecondary)
			case col == 4 && val != "—" && !strings.Contains(val, "/"):
				c.tag(x+10, top+(h-22)/2, 22, 11, val, pal.badgeInfo.bg, pal.badgeInfo.border, pal.badgeInfo.fg)
			default:
				wt := weightRegular
				colInk := pal.inkSecondary
				if col == 1 || col == colCIDR {
					wt = weightMedium
					colInk = pal.ink
				} else if col == colNode {
					wt = weightSemiBold
					colInk = pal.ink
				}
				lines := wrapTextW(face, val, 13, wt, cw-20)
				if len(lines) == 1 {
					c.textMidW(x+10, top, h, 13, wt, lines[0], colInk)
				} else {
					startY := top + (h-len(lines)*19)/2
					for j, line := range lines {
						c.textW(x+10, startY+j*19, 13, wt, line, colInk)
					}
				}
			}

			if end < len(rows) {
				c.rect(rx, top+h-1, rw, 1, pal.rule)
			}
			if col < len(widths)-1 {
				c.rect(x+cw-1, top, 1, h, pal.rule)
			}
			start = end
			groupIdx++
		}
		x += cw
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
