package report

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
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

const topoWidth = 1440

func drawTopology(img *image.RGBA, face *fontFace, v model.ReportView) int {
	c := sheetCanvas{img, face}
	groups, out := topologyRows(v)
	y := 14
	c.text(22, y, 28, "汐音 · 节点拓扑分析", sheetInk)
	if img != nil {
		draw.Draw(img, image.Rect(topoWidth-140, 12, topoWidth-92, 60), reportMark(), image.Point{}, draw.Over)
	}
	c.text(topoWidth-88, 22, 21, "Shione", sheetInk)
	y += 48
	c.text(22, y, 16, fmt.Sprintf("本页 %d 个节点   ·   %d 个入口网段   ·   第 %d/%d 页", len(v.Nodes), len(groups), v.Page.Index+1, v.Page.TotalPages), mutedColor)
	y += 30
	c.gradRect(18, y, topoWidth-36, 3, accentStops)
	y += 14
	accent := accentStops[0]
	section := func(title string) {
		c.roundRect(18, y, topoWidth-36, 36, 8, pale)
		c.roundRect(18, y, 6, 36, 3, accent)
		c.text(34, y+3, 19, title, sheetInk)
		y += 40
		accent = accentStops[2]
	}
	row := func(cols []int, values []string, head bool, idx int) {
		x := 18
		h := 32
		lines := make([][]string, len(values))
		for i, t := range values {
			lines[i] = wrapText(face, t, 16, cols[i]-18)
			h = max(h, 22*len(lines[i])+7)
		}
		bg := canvasColor
		if head {
			bg = canvasColor
		} else if idx%2 == 1 {
			bg = color.RGBA{250, 251, 254, 255}
		}
		c.rect(18, y, topoWidth-36, h, bg)
		ink := sheetInk
		if head {
			ink = mutedColor
		}
		for i := range values {
			for j, line := range lines[i] {
				c.text(x+8, y+2+22*j, 16, line, ink)
			}
			x += cols[i]
		}
		c.rect(18, y+h-1, topoWidth-36, 1, color.RGBA{218, 227, 231, 255})
		y += h
	}
	section("入口汇总")
	inWidths := []int{65, 140, 110, 280, 90, 242, 186, 118, 113}
	row(inWidths, []string{"入口", "地区", "ASN", "组织", "地址族", "入口网段 CIDR", "详细地区", "本页节点", "出口网段数"}, true, 0)
	for i, g := range groups {
		n := g.network
		row(inWidths, []string{strconv.Itoa(i + 1), location(n), asLabel(n), valueOrDash(n.Organization), n.Family, n.CIDR, valueOrDash(n.Detail), strconv.Itoa(len(g.nodes)), strconv.Itoa(len(g.exits))}, false, i)
	}
	if len(groups) == 0 {
		c.text(28, y+3, 16, "未取得入口网段", mutedColor)
		y += 32
	}
	y += 12
	section("出口分析")
	widths := []int{75, 150, 118, 280, 184, 225, 372}
	row(widths, []string{"入口", "出口地区", "ASN", "组织", "地址族", "出口网段 CIDR", "节点名称"}, true, 0)
	backends := map[string]bool{}
	for _, r := range out {
		backends[r.backend] = true
	}
	// Merge adjacent cells within the same parent group, preserving one line per node.
	var rows [][]string
	for _, r := range out {
		n := r.network
		name := r.name
		if len(backends) > 1 {
			name += " · " + v.BackendNames[r.backend]
		}
		rows = append(rows, []string{r.entry, location(n), asLabel(n), valueOrDash(n.Organization), valueOrDash(r.stack), valueOrDash(n.CIDR), name})
	}
	y = drawExitGroups(c, face, y, widths, rows)

	y += 10
	c.text(23, y, 15, "入口按候选网段归组。出口网段按 CIDR 去重，同一节点的不同出口分别列出。", mutedColor)
	y += 26
	c.text(23, y, 14, "生成于 "+v.GeneratedAt.Format("2006-01-02 15:04 MST"), mutedColor)
	return y + 32
}

func drawExitGroups(c sheetCanvas, face *fontFace, y int, widths []int, rows [][]string) int {
	offsets := []int{y}
	for _, row := range rows {
		h := 32
		for k, v := range row {
			h = max(h, 22*len(wrapText(face, v, 16, widths[k]-18))+7)
		}
		offsets = append(offsets, offsets[len(offsets)-1]+h)
	}
	x := 18
	for col, w := range widths {
		for start := 0; start < len(rows); {
			end := start + 1
			if col < len(widths)-1 {
				for end < len(rows) && slices.Equal(rows[start][:col+1], rows[end][:col+1]) {
					end++
				}
			}
			top, h := offsets[start], offsets[end]-offsets[start]
			lines := wrapText(face, rows[start][col], 16, w-18)
			bg := canvasColor
			if col == 0 {
				bg = color.RGBA{238, 238, 254, 255}
			}
			c.rect(x, top, w, h, bg)
			for j, line := range lines {
				c.text(x+8, top+(h-len(lines)*22)/2+j*22, 16, line, sheetInk)
			}
			c.rect(x, top+h-1, w, 1, ruleColor)
			c.rect(x+w-1, top, 1, h, sheetPaper)
			start = end
		}
		x += w
	}
	return offsets[len(offsets)-1]
}
