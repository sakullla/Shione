package report

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
)

const (
	nodeSheetHeaderH    = 52
	speedAxisFontSize   = 11
	speedAvgTagFontSize = 11
)

// singleSite reports whether the view describes a single-node task (including
// single-node multi-backend runs) so it renders on the rich detail sheet
// instead of degrading into a 1-row matrix. Pages from larger jobs retain the
// comparison layout even on a 1-node final page.
func singleSite(v model.ReportView) bool {
	return len(v.Nodes) == 1 && v.Page.Total == 1
}

type nodeBackendGroup struct {
	id      string
	name    string
	metrics []model.MetricView
}

func groupNodeMetricsByBackend(v model.ReportView, n model.NodeView, loc reportLocale) []nodeBackendGroup {
	if len(n.Metrics) == 0 {
		return nil
	}
	indexByID := map[string]int{}
	var groups []nodeBackendGroup
	for _, m := range n.Metrics {
		idx, ok := indexByID[m.BackendID]
		if !ok {
			idx = len(groups)
			indexByID[m.BackendID] = idx
			name := loc.localizeBackendName(v.BackendNames[m.BackendID])
			if name == "" && m.BackendID != "" {
				name = m.BackendID
			}
			groups = append(groups, nodeBackendGroup{id: m.BackendID, name: name})
		}
		groups[idx].metrics = append(groups[idx].metrics, m)
	}
	return groups
}

// nodeSheetWidth selects a compact single-node canvas width based on whether
// any backend has download and upload speed panels sitting side-by-side.
func nodeSheetWidth(v model.ReportView) int {
	if len(v.Nodes) == 0 {
		return singleNarrowWidth
	}
	byBackend := map[string]int{}
	for _, m := range v.Nodes[0].Metrics {
		if m.ItemID == "bandwidth.download" || m.ItemID == "bandwidth.upload" {
			byBackend[m.BackendID]++
			if byBackend[m.BackendID] >= 2 {
				return singleWideWidth
			}
		}
	}
	return singleNarrowWidth
}

// isPassiveEntranceNote reports whether Entrance is only an informational
// fallback explaining why entry resolution was skipped (rather than an actual
// resolved entry network/ASN), so we avoid dedicating a bulky top card to it.
func isPassiveEntranceNote(s string) bool {
	t := strings.TrimSpace(s)
	return t == "入口为域名，未选择入口解析" ||
		t == "Entry is a domain name; entry resolution was not selected"
}

func drawNodeSheet(img *image.RGBA, face *fontFace, v model.ReportView, width int, pal reportPalette, scale int, opts Options) int {
	c := sheetCanvas{img: img, face: face, pal: pal, scale: scale}
	lang := opts.effectiveLang()
	loc := localeFor(lang)
	const margin = matrixMargin
	w := width - 2*margin
	n := v.Nodes[0]
	brand := opts.effectiveBrand()
	customFooter := opts.effectiveFooter()
	maskIP := opts.maskIPEnabled()

	groups := groupNodeMetricsByBackend(v, n, loc)
	multiBackend := len(groups) > 1

	// 1. Compact Minimalist Top Bar (52pt, flat surface, 1px bottom border)
	c.rect(0, 0, width, nodeSheetHeaderH, pal.surface)
	c.rect(0, nodeSheetHeaderH-1, width, 1, pal.border)

	tsText := v.GeneratedAt.Format(reportTimestampFormat)
	tsW := int(math.Ceil(face.measureW(tsText, 11, weightRegular)))
	c.textRightMidW(width-margin, 5, 22, 11, weightRegular, tsText, pal.subtle)

	nodeTitle := fitW(face, printableName(n.Name), 17, weightBold, max(80, w-tsW-14))
	c.textMidW(margin, 5, 22, 17, weightBold, nodeTitle, pal.ink)

	var siteNames []string
	for _, g := range groups {
		if g.name != "" {
			siteNames = append(siteNames, g.name)
		}
	}
	var metaParts []string
	if n.Protocol != "" {
		metaParts = append(metaParts, strings.ToUpper(n.Protocol))
	}
	if len(siteNames) > 0 {
		metaParts = append(metaParts, loc.backendLabel(siteNames))
	}
	if opts.hasCustomTitle() && strings.TrimSpace(opts.Title) != printableName(n.Name) {
		metaParts = append(metaParts, strings.TrimSpace(opts.Title))
	}
	if n.Entrance != "" && !hasEntryMetric(n) && isPassiveEntranceNote(n.Entrance) {
		metaParts = append(metaParts, n.Entrance)
	}

	pc := pal.statePill(v.State)
	stateText := TaskStateLabelLang(v.State, lang)
	stateW := int(math.Ceil(face.measureW(stateText, 11, weightSemiBold))) + 14
	c.roundRect(margin, 29, stateW, 18, 4, pc.bg)
	c.textCenterMidW(margin, stateW, 29, 18, 11, weightSemiBold, stateText, pc.fg)

	metaX := margin + stateW + 8
	if len(metaParts) > 0 {
		metaLine := strings.Join(metaParts, " · ")
		c.textMidW(metaX, 29, 18, 12, weightMedium, fitW(face, metaLine, 12, weightMedium, max(60, width-margin-metaX)), pal.muted)
	}

	y := nodeSheetHeaderH + 10

	// 2. Compact Resolved Entry Route Strip (only when actual entry data is present)
	if n.Entrance != "" && !hasEntryMetric(n) && !isPassiveEntranceNote(n.Entrance) {
		tagW := int(math.Ceil(face.measureW(loc.entryTag, 11, weightSemiBold))) + 14
		entryX := margin + 10 + tagW + 10
		entryLines := wrapTextW(face, n.Entrance, 12, weightMedium, margin+w-12-entryX)
		stripH := max(34, len(entryLines)*17+16)
		c.card(margin, y, w, stripH, 8)
		c.roundRect(margin+10, y+(stripH-20)/2, tagW, 20, 4, pal.badgeEntry.bg)
		c.textCenterMidW(margin+10, tagW, y+(stripH-20)/2, 20, 11, weightSemiBold, loc.entryTag, pal.badgeEntry.fg)
		if len(entryLines) == 1 {
			c.textMidW(entryX, y, stripH, 12, weightMedium, entryLines[0], pal.inkSecondary)
		} else {
			startY := y + (stripH-len(entryLines)*17)/2
			for i, line := range entryLines {
				c.textMidW(entryX, startY+i*17, 17, 12, weightMedium, line, pal.inkSecondary)
			}
		}
		y += stripH + 10
	}

	var kernelText string
	var diagLines [][]string

	for _, grp := range groups {
		if multiBackend {
			const barH = 28
			okCnt, totalCnt, pendCnt, cancCnt := 0, 0, 0, 0
			for _, m := range grp.metrics {
				if m.ItemID == "node.kernel" {
					continue
				}
				if m.Status == StatusPending {
					pendCnt++
					continue
				}
				if m.Status == StatusCanceled {
					cancCnt++
					continue
				}
				totalCnt++
				if m.Status == model.StatusSuccess || (strings.HasPrefix(m.ItemID, "service.") && m.Status == model.StatusPartial) {
					okCnt++
				}
			}
			c.roundRectBorder(margin, y, w, barH, 6, pal.surfaceSubtle, pal.border)
			c.circle(float64(margin+12), float64(y)+float64(barH)/2.0, 3.0, pal.accent)
			bLabel := grp.name
			if bLabel == "" {
				bLabel = grp.id
			}
			c.textMidW(margin+22, y, barH, 12, weightSemiBold, fitW(face, bLabel, 12, weightSemiBold, w-120), pal.ink)
			if statText, bc, ok := backendBarBadge(pal, loc, okCnt, totalCnt, pendCnt, cancCnt); ok {
				tw := int(math.Ceil(face.measureW(statText, 11, weightSemiBold))) + 14
				c.roundRect(margin+w-8-tw, y+(barH-18)/2, tw, 18, 4, bc.bg)
				c.textCenterMidW(margin+w-8-tw, tw, y+(barH-18)/2, 18, 11, weightSemiBold, statText, bc.fg)
			}
			y += barH + 8
		}

		var speed, other []model.MetricView
		for _, m := range grp.metrics {
			switch m.ItemID {
			case "bandwidth.download", "bandwidth.upload":
				speed = append(speed, m)
			default:
				other = append(other, m)
			}
		}

		// 3. Node-level TCP Failure Callout Banner
		var banneredTCP bool
		for _, m := range other {
			if m.ItemID == "latency.tcp" && m.FailureOwner == model.OwnerNode && m.Status == model.StatusFailed {
				reason := reportReasonLang(m, lang)
				lines := wrapTextW(face, reason, 13, weightSemiBold, w-36)
				bh := max(38, len(lines)*19+16)
				c.roundRectBorder(margin, y, w, bh, 6, pal.calloutErrorBg, pal.calloutErrorBorder)
				c.roundRect(margin+8, y+8, 3, bh-16, 1, pal.failure)
				if len(lines) == 1 {
					c.textMidW(margin+20, y, bh, 13, weightSemiBold, lines[0], pal.calloutErrorTitle)
				} else {
					startY := y + (bh-len(lines)*19)/2
					for i, line := range lines {
						c.textMidW(margin+20, startY+i*19, 19, 13, weightSemiBold, line, pal.calloutErrorTitle)
					}
				}
				y += bh + 10
				banneredTCP = true
				break
			}
		}

		// 4. Clean Speed Test Panels (smooth spline curve, >= 11pt axis labels, no shadows)
		if len(speed) > 0 {
			panels := min(2, len(speed))
			const gap = 12
			pw := (w - (panels-1)*gap) / panels
			for rowStart := 0; rowStart < len(speed); rowStart += panels {
				rowEnd := min(len(speed), rowStart+panels)
				ph := 0
				for _, m := range speed[rowStart:rowEnd] {
					ph = max(ph, speedPanelHeight(m))
				}
				for j, m := range speed[rowStart:rowEnd] {
					panelX := margin + j*(pw+gap)
					c.speedPanel(panelX, y, pw, ph, m, lang)
				}
				y += ph + 10
			}
		}

		// 5. Single Unified Structured Metrics Table (no fragmented Bento tile + wide table split)
		type metricRow struct {
			label   string
			lines   []string
			metric  model.MetricView
			tone    color.RGBA
			isBadge bool
			h       int
		}
		var rows []metricRow
		labelColW := 180
		valMaxW := max(220, w-labelColW-56)

		for _, m := range other {
			label := localizeItemLabel(m.ItemID, m.Label, lang, maskIP)
			if m.ItemID == "node.kernel" {
				if kernelText == "" {
					kernelText = label + " " + m.DisplayValue
				}
				continue
			}
			val := m.DisplayValue
			if m.Status != model.StatusSuccess || val == "" {
				val = StatusLabelLang(m.Status, lang)
			} else if isEnglish(lang) {
				if val == "是" {
					val = "Yes"
				} else if val == "否" {
					val = "No"
				}
			}
			if strings.HasPrefix(m.ItemID, "service.") {
				val = formatServiceSummaryLang(m, lang, false)
			} else if hasSTUNNATType(m) {
				if lbl := formatNATTypeLabelLang(m.NATType, lang, false); lbl != "" {
					val = lbl
				}
			} else if m.ItemID == "network.ip_risk" && m.Status == model.StatusSuccess && m.IPQuality != nil {
				if formatted := formatIPQualityLang(m.IPQuality, lang, false); formatted != "" {
					val = formatted
				}
			}
			if m.ItemID == "topology.exit_ip" && m.HasText {
				val = maskExitIPDisplayLang(m.Text, m.Network, maskIP, lang)
			}
			if m.ItemID == "connectivity.http" && m.HasValue && m.Text != "" {
				val += " · " + m.Text
			}
			tone := pal.ink
			if hasSTUNNATType(m) {
				tone = pal.natTone(m.NATType)
			} else if m.ItemID == "network.ip_risk" && m.Status == model.StatusSuccess && m.IPQuality != nil {
				tone = pal.ipQualityTone(m.IPQuality)
			} else if m.Status != model.StatusSuccess {
				tone = pal.metricTone(m.Status)
			} else if m.Unit == model.UnitMillisecond && m.HasValue {
				tone = pal.latencyTone(m.Value)
			} else if m.ItemID == "latency.loss" && m.HasValue {
				tone = pal.lossTone(m.Value)
			}
			isBadge := m.Status != model.StatusSuccess ||
				m.ItemID == "network.ip_risk" ||
				hasSTUNNATType(m) ||
				strings.HasPrefix(m.ItemID, "service.")

			wrapW := valMaxW
			fontSize := 13
			if isBadge {
				wrapW = max(180, valMaxW-18)
				fontSize = 12
			}
			lines := wrapTextW(face, val, fontSize, weightSemiBold, wrapW)
			rh := max(34, len(lines)*18+16)
			if isBadge && len(lines) > 1 {
				rh = max(rh, len(lines)*18+20)
			}
			rows = append(rows, metricRow{
				label:   label,
				lines:   lines,
				metric:  m,
				tone:    tone,
				isBadge: isBadge,
				h:       rh,
			})
		}

		if len(rows) > 0 {
			bodyH := 0
			for _, r := range rows {
				bodyH += r.h
			}
			const headH = 30
			cardH := headH + bodyH
			c.card(margin, y, w, cardH, 8)
			c.roundRect(margin+1, y+1, w-2, headH-1, 7, pal.surfaceSubtle)
			c.rect(margin+1, y+headH-8, w-2, 8, pal.surfaceSubtle)
			c.rect(margin+1, y+headH-1, w-2, 1, pal.border)
			c.textMidW(margin+14, y, headH, 12, weightSemiBold, loc.colMetric, pal.inkSecondary)
			c.textRightMidW(margin+w-14, y, headH, 12, weightSemiBold, loc.colResult, pal.inkSecondary)

			ry := y + headH
			for i, r := range rows {
				if i%2 == 1 {
					if i == len(rows)-1 {
						c.roundRect(margin+1, ry, w-2, r.h-1, 7, pal.rowStripe)
						c.rect(margin+1, ry, w-2, min(7, r.h-1), pal.rowStripe)
					} else {
						c.rect(margin+1, ry, w-2, r.h-1, pal.rowStripe)
					}
				}
				dot := r.tone
				if dot == pal.ink {
					dot = pal.success
				}
				c.circle(float64(margin+16), float64(ry)+float64(r.h)/2.0, 2.5, dot)
				c.textMidW(margin+26, ry, r.h, 13, weightMedium, fitW(face, r.label, 13, weightMedium, labelColW), pal.inkSecondary)

				if r.isBadge {
					bg, _, fg := pal.metricBadge(r.metric)
					if len(r.lines) == 1 {
						tw := int(math.Ceil(face.measureW(r.lines[0], 12, weightSemiBold)))
						bw := min(valMaxW, tw+16)
						bh := 22
						bx := margin + w - 14 - bw
						by := ry + (r.h-bh)/2
						c.roundRect(bx, by, bw, bh, 5, bg)
						c.textCenterMidW(bx, bw, by, bh, 12, weightSemiBold, r.lines[0], fg)
					} else {
						maxTW := 0
						for _, line := range r.lines {
							maxTW = max(maxTW, int(math.Ceil(face.measureW(line, 12, weightSemiBold))))
						}
						bw := min(valMaxW, maxTW+16)
						bh := len(r.lines)*18 + 10
						bx := margin + w - 14 - bw
						by := ry + (r.h-bh)/2
						c.roundRect(bx, by, bw, bh, 5, bg)
						startY := by + 5
						for j, line := range r.lines {
							c.textMidW(bx+8, startY+j*18, 18, 12, weightSemiBold, line, fg)
						}
					}
				} else if len(r.lines) == 1 {
					c.textRightMidW(margin+w-14, ry, r.h, 13, weightSemiBold, r.lines[0], r.tone)
				} else {
					startY := ry + (r.h-len(r.lines)*18)/2
					for j, line := range r.lines {
						c.textRightMidW(margin+w-14, startY+j*18, 18, 13, weightSemiBold, line, r.tone)
					}
				}
				if i < len(rows)-1 {
					c.rect(margin+14, ry+r.h-1, w-28, 1, pal.rule)
				}
				ry += r.h
			}
			y += cardH + 10
		}

		// Collect diagnostics for this backend group
		for _, m := range grp.metrics {
			if m.Status == model.StatusSuccess || m.Reason == "" || awaiting(m.Status) {
				continue
			}
			if strings.HasPrefix(m.ItemID, "service.") && m.Status == model.StatusPartial {
				continue
			}
			if banneredTCP && m.ItemID == "latency.tcp" && m.FailureOwner == model.OwnerNode && m.Status == model.StatusFailed {
				continue
			}
			prefix := localizeItemLabel(m.ItemID, m.Label, lang, maskIP)
			if multiBackend && grp.name != "" {
				prefix = "[" + grp.name + "] " + prefix
			}
			diagLines = append(diagLines, wrapTextW(face, prefix+" · "+reportReasonLang(m, lang), 12, weightMedium, w-32))
		}
	}

	// 6. Consolidated Failure Diagnostics Box
	if v.Failure != nil {
		diagLines = append(diagLines, wrapTextW(face, failureTextLang(v.Failure, lang), 12, weightSemiBold, w-32))
	}
	if len(diagLines) > 0 {
		dh := 12
		for _, lines := range diagLines {
			dh += len(lines)*18 + 4
		}
		dh += 6
		c.roundRectBorder(margin, y, w, dh, 6, pal.calloutErrorBg, pal.calloutErrorBorder)
		dy := y + 8
		for idx, lines := range diagLines {
			isTaskFail := v.Failure != nil && idx == len(diagLines)-1
			col := pal.calloutErrorInk
			wt := weightMedium
			if isTaskFail {
				col = pal.calloutErrorTitle
				wt = weightSemiBold
			}
			c.circle(float64(margin+14), float64(dy)+9.0, 2.2, pal.failure)
			for j, line := range lines {
				c.textMidW(margin+22, dy+j*18, 18, 12, wt, line, col)
			}
			dy += len(lines)*18 + 4
		}
		y += dh + 10
	}

	// 7. Minimal Single-Line Footer (24pt, no duplicate timestamp)
	leftFoot := brand
	if kernelText != "" {
		leftFoot = kernelText + " · " + brand
	}
	drawReportFooter(c, margin, y, w, leftFoot, customFooter, loc.totalNodesFooter(1))
	return y + reportFooterH + 6
}

func speedPanelHeight(m model.MetricView) int {
	if m.Status != model.StatusSuccess || !m.HasValue {
		return 94
	}
	if len(m.Samples) == 0 {
		return 104
	}
	return 264
}

func formatAxisMbps(v float64) string {
	switch {
	case v <= 0:
		return "0"
	case v >= 100:
		return fmt.Sprintf("%.0f", v)
	case v >= 10:
		if math.Abs(v-math.Round(v)) < 0.05 {
			return fmt.Sprintf("%.0f", v)
		}
		return fmt.Sprintf("%.1f", v)
	default:
		return fmt.Sprintf("%.1f", v)
	}
}

func formatAxisSec(sec float64) string {
	if sec <= 0 {
		return "0s"
	}
	if math.Abs(sec-math.Round(sec)) < 0.05 {
		return fmt.Sprintf("%.0fs", math.Round(sec))
	}
	return fmt.Sprintf("%.1fs", sec)
}

func formatBytesShort(bytes float64) string {
	switch {
	case bytes >= 1<<30:
		return fmt.Sprintf("%.2f GiB", bytes/(1<<30))
	case bytes >= 100<<20:
		return fmt.Sprintf("%.0f MiB", bytes/(1<<20))
	case bytes >= 1<<20:
		return fmt.Sprintf("%.1f MiB", bytes/(1<<20))
	case bytes >= 1<<10:
		return fmt.Sprintf("%.0f KiB", bytes/(1<<10))
	default:
		return fmt.Sprintf("%.0f B", bytes)
	}
}

// niceAxisCeil rounds a positive peak speed up to a clean, human-friendly chart
// ceiling with slight headroom so peak markers never clip the top border.
func niceAxisCeil(peak float64) float64 {
	if peak <= 0 {
		return 10
	}
	target := peak * 1.12
	exp := math.Floor(math.Log10(target))
	base := math.Pow(10, exp)
	norm := target / base
	steps := []float64{1.0, 1.2, 1.5, 2.0, 2.5, 3.0, 4.0, 5.0, 6.0, 8.0, 10.0}
	for _, s := range steps {
		if norm <= s+1e-9 {
			return s * base
		}
	}
	return 10 * base
}

// drawDirectionBadge renders a clean soft-tinted 24x24 rounded icon box with a
// crisp anti-aliased vector download (↓) or upload (↑) arrow.
func drawDirectionBadge(c sheetCanvas, x, y int, isUpload bool, col color.RGBA, bg color.RGBA) {
	const sz = 24
	c.roundRect(x, y, sz, sz, 6, bg)
	cx := float64(x) + float64(sz)/2.0
	cy := float64(y) + float64(sz)/2.0
	c.lineSegment(cx, cy-4.8, cx, cy+4.8, 1.8, col, 1.0)
	if isUpload {
		c.lineSegment(cx, cy-4.8, cx-3.6, cy-1.2, 1.8, col, 1.0)
		c.lineSegment(cx, cy-4.8, cx+3.6, cy-1.2, 1.8, col, 1.0)
	} else {
		c.lineSegment(cx, cy+4.8, cx-3.6, cy+1.2, 1.8, col, 1.0)
		c.lineSegment(cx, cy+4.8, cx+3.6, cy+1.2, 1.8, col, 1.0)
	}
}

// drawDashedHLine paints a crisp horizontal dashed line clipped to the band.
func drawDashedHLine(c sheetCanvas, x, y, w int, col color.RGBA, alpha float64, dash, gap int) {
	if c.img == nil || w <= 0 || dash <= 0 {
		return
	}
	step := dash + gap
	for dx := 0; dx < w; dx += step {
		seg := min(dash, w-dx)
		c.lineSegment(float64(x+dx), float64(y)+0.5, float64(x+dx+seg), float64(y)+0.5, 1.0, col, alpha)
	}
}

// monotoneSpline evaluates a Fritsch-Carlson monotone piecewise cubic Hermite
// spline through strictly increasing (xs, ys) clamped to [minY, maxY].
func monotoneSpline(xs, ys []float64, steps int, minY, maxY float64) ([]float64, []float64) {
	n := len(xs)
	if n < 2 {
		return xs, ys
	}
	if n == 2 {
		outX := make([]float64, 0, steps+1)
		outY := make([]float64, 0, steps+1)
		for k := 0; k <= steps; k++ {
			t := float64(k) / float64(steps)
			outX = append(outX, xs[0]+t*(xs[1]-xs[0]))
			outY = append(outY, ys[0]+t*(ys[1]-ys[0]))
		}
		return outX, outY
	}
	h := make([]float64, n-1)
	d := make([]float64, n-1)
	for i := 0; i < n-1; i++ {
		h[i] = xs[i+1] - xs[i]
		if h[i] <= 0 {
			h[i] = 1e-6
		}
		d[i] = (ys[i+1] - ys[i]) / h[i]
	}
	m := make([]float64, n)
	m[0] = d[0]
	m[n-1] = d[n-2]
	for i := 1; i < n-1; i++ {
		if d[i-1]*d[i] <= 0 {
			m[i] = 0
		} else {
			w1 := 2*h[i] + h[i-1]
			w2 := h[i] + 2*h[i-1]
			m[i] = (w1 + w2) / (w1/d[i-1] + w2/d[i])
		}
	}
	if m[0]*d[0] <= 0 {
		m[0] = 0
	} else if math.Abs(m[0]) > 3*math.Abs(d[0]) {
		m[0] = 3 * d[0]
	}
	if m[n-1]*d[n-2] <= 0 {
		m[n-1] = 0
	} else if math.Abs(m[n-1]) > 3*math.Abs(d[n-2]) {
		m[n-1] = 3 * d[n-2]
	}

	totalSpan := xs[n-1] - xs[0]
	if totalSpan <= 0 {
		return xs, ys
	}
	outX := make([]float64, 0, steps+1)
	outY := make([]float64, 0, steps+1)
	seg := 0
	for k := 0; k <= steps; k++ {
		x := xs[0] + totalSpan*float64(k)/float64(steps)
		for seg < n-2 && x > xs[seg+1] {
			seg++
		}
		t := (x - xs[seg]) / h[seg]
		if t < 0 {
			t = 0
		} else if t > 1 {
			t = 1
		}
		t2 := t * t
		t3 := t2 * t
		h00 := 2*t3 - 3*t2 + 1
		h10 := t3 - 2*t2 + t
		h01 := -2*t3 + 3*t2
		h11 := t3 - t2
		y := h00*ys[seg] + h10*h[seg]*m[seg] + h01*ys[seg+1] + h11*h[seg]*m[seg+1]
		if y < minY {
			y = minY
		} else if y > maxY {
			y = maxY
		}
		outX = append(outX, x)
		outY = append(outY, y)
	}
	return outX, outY
}

func (c sheetCanvas) speedPanel(x, y, w, h int, m model.MetricView, lang string) {
	pal := c.pal
	loc := localeFor(lang)
	isUpload := m.ItemID == "bandwidth.upload"
	accentCol := pal.speedDown
	tintBadge := pal.badgeInfo
	if isUpload {
		accentCol = pal.speedUp
		tintBadge = pal.badgeIndigo
	}
	if m.Status == model.StatusSuccess && m.HasValue && pal.speedGraded() {
		accentCol = pal.speedTone(m.Value, isUpload)
		tintBadge = pal.tintedBadgeFor(accentCol)
	}

	c.card(x, y, w, h, 8)

	// Header row: directional icon badge + title (+ optional multi-thread chip) on left, duration/sample meta on right
	drawDirectionBadge(c, x+14, y+12, isUpload, accentCol, tintBadge.bg)
	title := localizeItemLabel(m.ItemID, m.Label, lang, true)
	c.textMidW(x+46, y+12, 24, 14, weightSemiBold, title, pal.ink)

	drawThreadChip := func(rightLimit int) {
		chip := formatThreadChip(m.Threads)
		if chip == "" {
			return
		}
		titleW := int(math.Ceil(c.face.measureW(title, 14, weightSemiBold)))
		chipX := x + 46 + titleW + 8
		chipW := int(math.Ceil(c.face.measureW(chip, 11, weightSemiBold))) + 12
		if chipX+chipW <= rightLimit {
			c.roundRect(chipX, y+14, chipW, 20, 4, tintBadge.bg)
			c.textCenterMidW(chipX, chipW, y+14, 20, 11, weightSemiBold, chip, tintBadge.fg)
		}
	}

	if m.Status != model.StatusSuccess || !m.HasValue {
		drawThreadChip(x + w - 14)
		stText := StatusLabelLang(m.Status, lang)
		c.textW(x+14, y+48, 22, weightBold, stText, pal.metricTone(m.Status))
		return
	}

	unitStr := string(m.Unit)
	if unitStr == "" {
		unitStr = "Mbps"
	}

	if len(m.Samples) == 0 {
		tw := int(math.Ceil(c.face.measureW(loc.noSamples, 11, weightMedium))) + 8
		tagX := x + w - 14 - tw
		drawThreadChip(tagX - 6)
		c.textRightMidW(x+w-14, y+14, 20, 11, weightMedium, loc.noSamples, pal.subtle)
		number := fmt.Sprintf("%.2f", m.Value)
		numY := y + 46
		c.textW(x+14, numY, 30, weightBold, number, pal.ink)
		baseline := float64(numY) + c.face.ascentPixels(30)
		numW := c.face.measureW(number, 30, weightBold)
		c.textBaselineW(float64(x+14)+numW+6, baseline, 13, weightSemiBold, unitStr, pal.muted)
		return
	}

	end := m.Samples[len(m.Samples)-1].Offset
	peak := 0.0
	peakIdx := 0
	minPos := math.MaxFloat64
	for i, s := range m.Samples {
		if s.Value > peak {
			peak = s.Value
			peakIdx = i
		}
		if s.Value > 0 && s.Value < minPos {
			minPos = s.Value
		}
	}
	if m.Stats != nil && m.Stats.Peak > peak {
		peak = m.Stats.Peak
	}
	if minPos == math.MaxFloat64 {
		minPos = 0
	}

	metaRight := loc.samplesCount(len(m.Samples))
	if end > 0 {
		metaRight = loc.samplesDuration(end.Seconds(), len(m.Samples))
	}
	metaW := int(math.Ceil(c.face.measureW(metaRight, 11, weightMedium))) + 8
	metaX := x + w - 14 - metaW
	drawThreadChip(metaX - 6)
	c.textRightMidW(x+w-14, y+14, 20, 11, weightMedium, metaRight, pal.muted)

	// Hero readout row: bold average Mbps on left + tinted Peak chip on right
	number := fmt.Sprintf("%.2f", m.Value)
	numY := y + 42
	c.textW(x+14, numY, 30, weightBold, number, pal.ink)
	baseline := float64(numY) + c.face.ascentPixels(30)
	numW := c.face.measureW(number, 30, weightBold)
	unitX := float64(x+14) + numW + 6
	c.textBaselineW(unitX, baseline, 13, weightSemiBold, unitStr, pal.muted)

	peakChipText := fmt.Sprintf("%s %.2f %s", loc.peakLabel, peak, unitStr)
	chipTW := int(math.Ceil(c.face.measureW(peakChipText, 12, weightSemiBold)))
	chipW := chipTW + 18
	chipH := 24
	chipX := x + w - 14 - chipW
	chipY := y + 47
	if float64(chipX) > unitX+28 {
		c.roundRect(chipX, chipY, chipW, chipH, 5, tintBadge.bg)
		c.textCenterMidW(chipX, chipW, chipY, chipH, 12, weightSemiBold, peakChipText, tintBadge.fg)
	}

	// Smooth Area-Spline Plot Container with >= 11pt crisp axis labels
	plotX, plotY, plotW, plotH := x+14, y+88, w-28, 122
	c.roundRectBorder(plotX, plotY, plotW, plotH, 6, pal.plotBg, pal.rule)

	yCeil := niceAxisCeil(math.Max(peak, m.Value))
	yTopLabel := formatAxisMbps(yCeil) + " " + unitStr
	yMidLabel := formatAxisMbps(yCeil / 2.0)
	yBotLabel := "0"
	yAxisW := max(58, min(98, int(math.Ceil(c.face.measureW(yTopLabel, speedAxisFontSize, weightMedium)))+16))

	innerX := plotX + yAxisW
	innerY := plotY + 14
	innerW := max(48, plotW-yAxisW-14)
	innerH := 78
	baseLineY := float64(innerY + innerH)

	majorGridA, minorGridA := 0.34, 0.16
	if pal.dark {
		majorGridA, minorGridA = 0.40, 0.20
	}
	drawDashedHLine(c, innerX, innerY, innerW, pal.borderStrong, majorGridA, 2, 4)
	drawDashedHLine(c, innerX, innerY+innerH/4, innerW, pal.borderStrong, minorGridA, 2, 5)
	drawDashedHLine(c, innerX, innerY+innerH/2, innerW, pal.borderStrong, majorGridA, 2, 4)
	drawDashedHLine(c, innerX, innerY+innerH*3/4, innerW, pal.borderStrong, minorGridA, 2, 5)
	c.rect(innerX, innerY+innerH, innerW, 1, pal.borderStrong)

	// Y-axis Mbps tick marks & >= 11pt labels
	c.rect(innerX-3, innerY, 3, 1, pal.borderStrong)
	c.rect(innerX-3, innerY+innerH/2, 3, 1, pal.borderStrong)
	c.rect(innerX-3, innerY+innerH, 3, 1, pal.borderStrong)
	yLabelRight := innerX - 7
	c.textRightMidW(yLabelRight, innerY-7, 14, speedAxisFontSize, weightMedium, fitW(c.face, yTopLabel, speedAxisFontSize, weightMedium, yAxisW-10), pal.muted)
	c.textRightMidW(yLabelRight, innerY+innerH/2-7, 14, speedAxisFontSize, weightMedium, yMidLabel, pal.subtle)
	c.textRightMidW(yLabelRight, innerY+innerH-7, 14, speedAxisFontSize, weightMedium, yBotLabel, pal.subtle)

	// X-axis time ticks & >= 11pt labels
	xTickY := innerY + innerH + 1
	xLabelY := innerY + innerH + 6
	c.rect(innerX, xTickY, 1, 3, pal.borderStrong)
	c.rect(innerX+innerW-1, xTickY, 1, 3, pal.borderStrong)
	if end > 0 {
		c.textMidW(innerX, xLabelY, 16, speedAxisFontSize, weightMedium, "0s", pal.subtle)
		if innerW >= 260 && end.Seconds() >= 9 {
			for _, frac := range []float64{1.0 / 3.0, 2.0 / 3.0} {
				tx := innerX + int(math.Round(float64(innerW)*frac))
				c.rect(tx, xTickY, 1, 3, pal.borderStrong)
				c.textCenterMidW(tx-24, 48, xLabelY, 16, speedAxisFontSize, weightMedium, formatAxisSec(end.Seconds()*frac), pal.subtle)
			}
		} else if innerW >= 150 {
			midX := innerX + innerW/2
			c.rect(midX, xTickY, 1, 3, pal.borderStrong)
			c.textCenterMidW(midX-28, 56, xLabelY, 16, speedAxisFontSize, weightMedium, formatAxisSec(end.Seconds()/2.0), pal.subtle)
		}
		c.textRightMidW(innerX+innerW, xLabelY, 16, speedAxisFontSize, weightMedium, formatAxisSec(end.Seconds()), pal.subtle)
	} else {
		c.textMidW(innerX, xLabelY, 16, speedAxisFontSize, weightMedium, "#1", pal.subtle)
		if len(m.Samples) > 1 {
			c.textRightMidW(innerX+innerW, xLabelY, 16, speedAxisFontSize, weightMedium, fmt.Sprintf("#%d", len(m.Samples)), pal.subtle)
		}
	}

	// Build time-proportional sample coordinates
	nSamples := len(m.Samples)
	valToY := func(v float64) float64 {
		clamped := math.Max(0, math.Min(yCeil, v))
		return baseLineY - (float64(innerH-2) * clamped / yCeil)
	}
	xs := make([]float64, nSamples)
	ys := make([]float64, nSamples)
	useOffset := end > 0 && nSamples > 1 && m.Samples[0].Offset < end
	for i, s := range m.Samples {
		var frac float64
		if nSamples == 1 {
			frac = 0.5
		} else if useOffset {
			startOff := m.Samples[0].Offset.Seconds()
			span := end.Seconds() - startOff
			if span > 0 {
				frac = (s.Offset.Seconds() - startOff) / span
			} else {
				frac = float64(i) / float64(nSamples-1)
			}
		} else {
			frac = float64(i) / float64(nSamples-1)
		}
		xs[i] = float64(innerX) + frac*float64(innerW)
		ys[i] = valToY(s.Value)
	}

	// Smooth spline gradient fill & crisp curve
	topAlpha, botAlpha := 0.16, 0.01
	if pal.dark {
		topAlpha, botAlpha = 0.22, 0.02
	}
	if nSamples == 1 {
		sy := ys[0]
		c.fillAreaSegment(float64(innerX), sy, float64(innerX+innerW), sy, baseLineY, accentCol, topAlpha*0.75, botAlpha)
		c.lineSegment(float64(innerX), sy, float64(innerX+innerW), sy, 2.0, accentCol, 1.0)
		c.circle(xs[0], sy, 3.4, pal.surface)
		c.circle(xs[0], sy, 2.2, accentCol)
	} else {
		steps := max(72, min(200, innerW/2))
		sx, sy := monotoneSpline(xs, ys, steps, float64(innerY), baseLineY)
		for i := 1; i < len(sx); i++ {
			c.fillAreaSegment(sx[i-1], sy[i-1], sx[i], sy[i], baseLineY, accentCol, topAlpha, botAlpha)
		}

		hasAvgLine := m.Value > 0 && m.Value <= yCeil
		avgY := 0
		if hasAvgLine {
			avgY = int(math.Round(valToY(m.Value)))
			drawDashedHLine(c, innerX, avgY, innerW, accentCol, 0.45, 3, 4)
		}

		for i := 1; i < len(sx); i++ {
			c.lineSegment(sx[i-1], sy[i-1], sx[i], sy[i], 2.0, accentCol, 1.0)
		}

		if peak > 0 && peakIdx >= 0 && peakIdx < len(xs) {
			px, py := xs[peakIdx], ys[peakIdx]
			c.circle(px, py, 3.6, pal.surface)
			c.circle(px, py, 2.4, accentCol)
		}

		// Crisp >= 11pt AVG label tag
		if hasAvgLine {
			avgLabel := loc.avgLabel
			aw := int(math.Ceil(c.face.measureW(avgLabel, speedAvgTagFontSize, weightSemiBold))) + 10
			ah := 16
			ax := innerX + innerW - aw - 3
			ay := max(innerY+1, min(innerY+innerH-ah-1, avgY-ah/2))
			c.roundRectBorder(ax, ay, aw, ah, 4, pal.surface, tintBadge.border)
			c.textCenterMidW(ax, aw, ay, ah, speedAvgTagFontSize, weightSemiBold, avgLabel, tintBadge.fg)
		}
	}

	// Bottom 3-column telemetry footer strip inside the card (>= 11pt labels)
	footY := y + 216
	c.rect(x+14, footY-1, w-28, 1, pal.rule)

	type kvCell struct {
		k, v string
	}
	cells := make([]kvCell, 0, 3)
	minVal := minPos
	if m.Stats != nil && m.Stats.Min > 0 {
		minVal = m.Stats.Min
	}
	cells = append(cells, kvCell{loc.minLabel, fmt.Sprintf("%.2f %s", minVal, unitStr)})
	if m.Stats != nil && m.Stats.StdDev > 0 {
		cells = append(cells, kvCell{loc.jitterLabel, fmt.Sprintf("±%.1f %s", m.Stats.StdDev, unitStr)})
	} else {
		cells = append(cells, kvCell{loc.peakLabel, fmt.Sprintf("%.2f %s", peak, unitStr)})
	}
	if m.Stats != nil && m.Stats.Total > 0 {
		cells = append(cells, kvCell{loc.dataLabel, formatBytesShort(m.Stats.Total)})
	} else {
		cells = append(cells, kvCell{loc.avgLabel, fmt.Sprintf("%.2f %s", m.Value, unitStr)})
	}

	colW := (w - 28) / len(cells)
	for i, cell := range cells {
		cx := x + 14 + i*colW
		if i > 0 {
			c.rect(cx, footY+8, 1, 28, pal.rule)
		}
		padL := 0
		if i > 0 {
			padL = 10
		}
		c.textMidW(cx+padL, footY+5, 16, 11, weightMedium, cell.k, pal.muted)
		c.textMidW(cx+padL, footY+23, 18, 12, weightSemiBold, fitW(c.face, cell.v, 12, weightSemiBold, colW-padL-6), pal.ink)
	}
}

func reportReason(m model.MetricView) string {
	return reportReasonLang(m, model.ReportLangZH)
}

// backendBarBadge returns the text and colors of a backend section badge in
// the single-node multi-backend sheet. ok and total count only cells with a
// result; pending and canceled cells are never shown as failures and stay
// out of the denominator. A backend without any result gets a neutral badge.
func backendBarBadge(pal reportPalette, loc reportLocale, ok, total, pending, canceled int) (string, badgeColors, bool) {
	var waits []string
	if pending > 0 {
		waits = append(waits, fmt.Sprintf("%s %d", loc.kpiPending, pending))
	}
	if canceled > 0 {
		waits = append(waits, fmt.Sprintf("%s %d", loc.kpiCanceled, canceled))
	}
	if total == 0 {
		if len(waits) == 0 {
			return "", badgeColors{}, false
		}
		return strings.Join(waits, " · "), pal.badgeNeutral, true
	}
	text := fmt.Sprintf("%d/%d", ok, total)
	bc := pal.badgeSuccess
	if ok == 0 {
		bc = pal.badgeFailure
	} else if ok < total {
		bc = pal.badgePartial
	}
	for _, w := range waits {
		text += " · " + w
	}
	return text, bc, true
}
