package report

import (
	"fmt"
	"image"
	"image/color"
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
				if m.Network != nil && m.Network.CIDR != "" {
					if !unique[m.Network.CIDR] {
						unique[m.Network.CIDR] = true
						results = append(results, *m.Network)
					}
				} else if m.ItemID == "topology.exit_v6" || m.ItemID == "topology.exit_v4" {
					missing = append(missing, strings.TrimPrefix(m.ItemID, "topology.exit_")+" 未取得")
				}
			}
			var refs []string
			seen := map[string]bool{}
			for _, e := range entries {
				if seen[e.CIDR] || e.CIDR == "" {
					continue
				}
				seen[e.CIDR] = true
				idx, ok := indices[e.CIDR]
				if !ok {
					idx = len(groups)
					indices[e.CIDR] = idx
					groups = append(groups, entryGroup{e, map[string]bool{}, map[string]bool{}})
				}
				g := &groups[idx]
				g.nodes[n.NodeID] = true
				for _, r := range results {
					g.exits[r.CIDR] = true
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
	groups      []entryGroup
	uniqueExits int
	inHeaders   []string
	inWidths    []int
	inRows      []entryRowData
	inBodyH     int
	outHeaders  []string
	outWidths   []int
	rows        [][]string
	offsets     []int
	outBodyH    int
}

func prepareTopology(face *fontFace, v model.ReportView, width int, standalone bool) preparedTopology {
	const margin = 24
	if width < topoWidth {
		width = topoWidth
	}
	cardW := width - 2*margin
	groups, out := topologyRows(v)

	uniqueExits := map[string]bool{}
	for _, r := range out {
		if r.network.CIDR != "" {
			uniqueExits[r.network.CIDR] = true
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
	if hasDetail {
		inHeaders = []string{"入口", "地区", "ASN", "组织", "地址族", "入口网段 CIDR", "详细地区", "节点数", "出口数"}
		inWidths = scaleCols([]int{68, 210, 106, 250, 86, 216, 178, 95, 95}, cardW)
	} else {
		inHeaders = []string{"入口", "地区", "ASN", "组织", "地址族", "入口网段 CIDR", "节点数", "出口网段数"}
		inWidths = scaleCols([]int{76, 240, 118, 300, 96, 254, 110, 110}, cardW)
	}

	inRows := make([]entryRowData, len(groups))
	inBodyH := 0
	for i, g := range groups {
		n := g.network
		var vals []string
		if hasDetail {
			vals = []string{"#" + strconv.Itoa(i+1), location(n), asLabel(n), valueOrDash(n.Organization), valueOrDash(n.Family), valueOrDash(n.CIDR), valueOrDash(n.Detail), strconv.Itoa(len(g.nodes)), strconv.Itoa(len(g.exits))}
		} else {
			vals = []string{"#" + strconv.Itoa(i+1), location(n), asLabel(n), valueOrDash(n.Organization), valueOrDash(n.Family), valueOrDash(n.CIDR), strconv.Itoa(len(g.nodes)), strconv.Itoa(len(g.exits))}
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

	outWidths := scaleCols([]int{76, 172, 112, 250, 142, 222, 330}, cardW)
	outHeaders := []string{"入口", "出口地区", "ASN", "组织", "地址族", "出口网段 CIDR", "节点名称"}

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
		rows = append(rows, []string{entryTag, location(n), asLabel(n), valueOrDash(n.Organization), valueOrDash(r.stack), valueOrDash(n.CIDR), name})
	}

	offsets := make([]int, 0, len(rows)+1)
	offsets = append(offsets, 0)
	for _, row := range rows {
		rh := 38
		for k, val := range row {
			wt := weightRegular
			if k == 1 || k == 6 {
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
		groups:      groups,
		uniqueExits: len(uniqueExits),
		inHeaders:   inHeaders,
		inWidths:    inWidths,
		inRows:      inRows,
		inBodyH:     inBodyH,
		outHeaders:  outHeaders,
		outWidths:   outWidths,
		rows:        rows,
		offsets:     offsets,
		outBodyH:    outBodyH,
	}
}

func (pt preparedTopology) draw(img *image.RGBA, face *fontFace, v model.ReportView) int {
	c := sheetCanvas{img, face}
	const margin = 24
	width := pt.width
	cardW := width - 2*margin
	var bandMinY, bandMaxY int
	if img != nil {
		bandMinY, bandMaxY = img.Bounds().Min.Y, img.Bounds().Max.Y
	}

	entryTagBg := color.RGBA{0xef, 0xf6, 0xff, 0xff}
	entryTagBrd := color.RGBA{0xbf, 0xdb, 0xfe, 0xff}
	entryTagFg := color.RGBA{0x1d, 0x4e, 0xd8, 0xff}
	familyTagBg := color.RGBA{0xf0, 0xf9, 0xff, 0xff}
	familyTagBrd := color.RGBA{0xba, 0xe6, 0xfd, 0xff}
	familyTagFg := color.RGBA{0x03, 0x69, 0xa1, 0xff}

	y := 0
	if pt.standalone {
		const headerH = 78
		c.sheetHeader(width, headerH)
		c.textW(margin, 13, 22, weightBold, "汐音 · 节点拓扑分析", sheetInk)
		c.brandWordmark(width-margin, 14, 24)
		pc := lightStatePillColors(v.State)
		metaY := 44
		pw := c.pill(margin, metaY, 22, 11, TaskStateLabel(v.State), pc.bg, pc.border, pc.fg, pc.dot)
		meta := fmt.Sprintf("%d 个节点 · %d 个入口网段 · %d 个出口网段",
			len(v.Nodes), len(pt.groups), pt.uniqueExits)
		if v.Page.TotalPages > 1 {
			meta += fmt.Sprintf(" · 第 %d/%d 页", v.Page.Index+1, v.Page.TotalPages)
		}
		c.textMidW(margin+pw+10, metaY, 22, 12, weightMedium, fitW(face, meta, 12, weightMedium, width-margin*2-pw-12), mutedColor)
		y = headerH + 16
	} else {
		y = 4
		c.rect(margin, y, cardW, 1, cardBorder)
		y += 14
		c.textMidW(margin, y, 26, 17, weightBold, "节点拓扑分析", sheetInk)
		sub := fmt.Sprintf("%d 个入口网段 · %d 个出口网段", len(pt.groups), pt.uniqueExits)
		c.textRightMidW(width-margin, y, 26, 12, weightMedium, sub, mutedColor)
		y += 34
	}

	// --- Section 1: Entry Summary Card ---
	const secHeadH = 38
	const colHeadH = 32
	inCardH := secHeadH + colHeadH + pt.inBodyH
	c.card(margin, y, cardW, inCardH, 10)

	if img != nil && y+secHeadH+colHeadH > bandMinY && y < bandMaxY {
		c.roundRect(margin+1, y+1, cardW-2, secHeadH, 9, canvasColor)
		c.rect(margin+1, y+secHeadH-8, cardW-2, 8, canvasColor)
		c.rect(margin+1, y+secHeadH, cardW-2, 1, cardBorder)
		c.textMidW(margin+16, y, secHeadH, 15, weightBold, "入口汇总", sheetInk)
		c.tag(margin+86, y+(secHeadH-22)/2, 22, 11, fmt.Sprintf("%d 组", len(pt.groups)), tableHeadBg, cardBorder, inkSecondary)

		ry := y + secHeadH
		c.rect(margin+1, ry, cardW-2, colHeadH, tableHeadBg)
		c.rect(margin+1, ry+colHeadH-1, cardW-2, 1, cardBorder)
		cx := margin
		for i, title := range pt.inHeaders {
			if i == 0 || i >= len(pt.inHeaders)-2 {
				c.textCenterMidW(cx, pt.inWidths[i], ry, colHeadH, 12, weightSemiBold, title, mutedColor)
			} else {
				c.textMidW(cx+10, ry, colHeadH, 12, weightSemiBold, title, mutedColor)
			}
			cx += pt.inWidths[i]
		}
	}

	ry := y + secHeadH + colHeadH
	if len(pt.groups) == 0 {
		c.textMidW(margin+16, ry, 48, 13, weightMedium, "未取得入口网段", mutedColor)
	} else {
		for idx, er := range pt.inRows {
			if img == nil || ry+er.h <= bandMinY || ry >= bandMaxY {
				ry += er.h
				continue
			}
			if idx%2 == 1 {
				if idx == len(pt.inRows)-1 {
					c.roundRect(margin+1, ry, cardW-2, er.h-1, 9, rowStripeBg)
					c.rect(margin+1, ry, cardW-2, min(9, er.h-1), rowStripeBg)
				} else {
					c.rect(margin+1, ry, cardW-2, er.h-1, rowStripeBg)
				}
			}
			cx := margin
			for k, cw := range pt.inWidths {
				switch {
				case k == 0:
					bw := 36
					bh := 22
					bx := cx + (cw-bw)/2
					by := ry + (er.h-bh)/2
					c.roundRectBorder(bx, by, bw, bh, 6, entryTagBg, entryTagBrd)
					c.textCenterMidW(bx, bw, by, bh, 11, weightBold, er.vals[k], entryTagFg)
				case k == 2 && er.vals[k] != "—":
					c.tag(cx+10, ry+(er.h-22)/2, 22, 11, er.vals[k], tableHeadBg, cardBorder, inkSecondary)
				case k == 4 && er.vals[k] != "—":
					c.tag(cx+10, ry+(er.h-22)/2, 22, 11, er.vals[k], familyTagBg, familyTagBrd, familyTagFg)
				case k >= len(pt.inWidths)-2:
					c.textCenterMidW(cx, cw, ry, er.h, 13, weightSemiBold, er.vals[k], sheetInk)
				default:
					wt := weightRegular
					col := inkSecondary
					if k == 1 || k == 5 {
						wt = weightMedium
						col = sheetInk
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
				c.rect(margin+1, ry+er.h-1, cardW-2, 1, ruleColor)
			}
			ry += er.h
		}
	}
	y += inCardH + 16

	// --- Section 2: Exit Analysis Card ---
	outCardH := secHeadH + colHeadH + pt.outBodyH
	c.card(margin, y, cardW, outCardH, 10)

	if img != nil && y+secHeadH+colHeadH > bandMinY && y < bandMaxY {
		c.roundRect(margin+1, y+1, cardW-2, secHeadH, 9, canvasColor)
		c.rect(margin+1, y+secHeadH-8, cardW-2, 8, canvasColor)
		c.rect(margin+1, y+secHeadH, cardW-2, 1, cardBorder)
		c.textMidW(margin+16, y, secHeadH, 15, weightBold, "出口分析", sheetInk)
		c.tag(margin+86, y+(secHeadH-22)/2, 22, 11, fmt.Sprintf("%d 条记录", len(pt.rows)), tableHeadBg, cardBorder, inkSecondary)

		ry = y + secHeadH
		c.rect(margin+1, ry, cardW-2, colHeadH, tableHeadBg)
		c.rect(margin+1, ry+colHeadH-1, cardW-2, 1, cardBorder)
		cx := margin
		for i, title := range pt.outHeaders {
			if i == 0 {
				c.textCenterMidW(cx, pt.outWidths[i], ry, colHeadH, 12, weightSemiBold, title, mutedColor)
			} else {
				c.textMidW(cx+10, ry, colHeadH, 12, weightSemiBold, title, mutedColor)
			}
			cx += pt.outWidths[i]
		}
	}

	ry = y + secHeadH + colHeadH
	if len(pt.rows) == 0 {
		c.textMidW(margin+16, ry, 48, 13, weightMedium, "未取得出口分析数据", mutedColor)
	} else if img != nil && ry+pt.outBodyH > bandMinY && ry < bandMaxY {
		drawExitGroups(c, face, margin, ry, pt.outWidths, pt.rows, pt.offsets)
	}

	y += outCardH + 12

	c.textMidW(margin, y, 22, 12, weightMedium, "Shione · 入口按候选网段归组 · 出口网段按 CIDR 去重", subtleMuted)
	c.textRightMidW(width-margin, y, 22, 12, weightRegular, v.GeneratedAt.Format("2006-01-02 15:04 MST"), subtleMuted)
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

func drawExitGroups(c sheetCanvas, face *fontFace, startX, baseY int, widths []int, rows [][]string, offsets []int) {
	if c.img == nil {
		return
	}
	entryTagBg := color.RGBA{0xef, 0xf6, 0xff, 0xff}
	entryTagBrd := color.RGBA{0xbf, 0xdb, 0xfe, 0xff}
	entryTagFg := color.RGBA{0x1d, 0x4e, 0xd8, 0xff}
	familyTagBg := color.RGBA{0xf0, 0xf9, 0xff, 0xff}
	familyTagBrd := color.RGBA{0xba, 0xe6, 0xfd, 0xff}
	familyTagFg := color.RGBA{0x03, 0x69, 0xa1, 0xff}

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
			if top+h <= b.Min.Y || top >= b.Max.Y {
				start = end
				groupIdx++
				continue
			}
			val := rows[start][col]

			bg := canvasColor
			if col == 0 {
				if groupIdx%2 == 0 {
					bg = sheetPaper
				} else {
					bg = tableHeadBg
				}
			} else if col == len(widths)-1 && start%2 == 1 {
				bg = rowStripeBg
			}
			rx, rw := x, cw
			if col == 0 {
				rx += 1
				rw -= 1
			}
			if col == len(widths)-1 {
				rw -= 1
			}
			if bg != canvasColor {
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
				bw := min(cw-18, 42)
				bh := 22
				bx := x + (cw-bw)/2
				by := top + (h-bh)/2
				c.roundRectBorder(bx, by, bw, bh, 6, entryTagBg, entryTagBrd)
				c.textCenterMidW(bx, bw, by, bh, 11, weightBold, val, entryTagFg)
			case col == 2 && val != "—":
				c.tag(x+10, top+(h-22)/2, 22, 11, val, tableHeadBg, cardBorder, inkSecondary)
			case col == 4 && val != "—" && !strings.Contains(val, "/"):
				c.tag(x+10, top+(h-22)/2, 22, 11, val, familyTagBg, familyTagBrd, familyTagFg)
			default:
				wt := weightRegular
				colInk := inkSecondary
				if col == 1 || col == 5 {
					wt = weightMedium
					colInk = sheetInk
				} else if col == 6 {
					wt = weightSemiBold
					colInk = sheetInk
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
				c.rect(rx, top+h-1, rw, 1, ruleColor)
			}
			if col < len(widths)-1 {
				c.rect(x+cw-1, top, 1, h, ruleColor)
			}
			start = end
			groupIdx++
		}
		x += cw
	}
}
