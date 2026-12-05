package report

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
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

func drawNodeSheet(img *image.RGBA, face *fontFace, v model.ReportView, width int, pal reportPalette, scale int, opts Options) int {
	c := sheetCanvas{img: img, face: face, pal: pal, scale: scale}
	lang := opts.effectiveLang()
	loc := localeFor(lang)
	const margin = 24
	w := width - 2*margin
	n := v.Nodes[0]
	brand := opts.effectiveBrand()
	customFooter := opts.effectiveFooter()
	maskIP := opts.maskIPEnabled()

	groups := groupNodeMetricsByBackend(v, n, loc)
	multiBackend := len(groups) > 1

	// 1. Crisp Themed Document Header
	const headerH = 104
	c.sheetHeader(width, headerH)
	c.textMidW(margin, 12, 18, 12, weightMedium, fitW(face, v.Title, 12, weightMedium, w-140), pal.muted)
	c.brandWordmark(width-margin, 12, 18, brand)
	c.textW(margin, 33, 24, weightBold, fitW(face, printableName(n.Name), 24, weightBold, w), pal.ink)

	var siteNames []string
	for _, g := range groups {
		if g.name != "" {
			siteNames = append(siteNames, g.name)
		}
	}
	site := strings.Join(siteNames, loc.listSep)

	pc := pal.statePill(v.State)
	metaY := 68
	pw := c.pill(margin, metaY, 24, 12, TaskStateLabelLang(v.State, lang), pc.bg, pc.border, pc.fg, pc.dot)
	curX := margin + pw + 8
	if n.Protocol != "" {
		protoW := c.tag(curX, metaY+1, 22, 11, strings.ToUpper(n.Protocol), pal.surfaceSubtle, pal.border, pal.inkSecondary)
		curX += protoW + 10
	}
	if site != "" {
		c.textMidW(curX, metaY, 24, 13, weightMedium, fitW(face, site, 13, weightMedium, width-margin-curX), pal.inkSecondary)
	}

	y := headerH + 16

	// 2. Optional Entry Route Strip
	if n.Entrance != "" && !hasEntryMetric(n) {
		tagW := int(math.Ceil(face.measureW(loc.entryTag, 11, weightMedium))) + 14
		entryX := margin + 12 + tagW + 10
		entryLines := wrapTextW(face, n.Entrance, 13, weightMedium, margin+w-14-entryX)
		stripH := max(38, len(entryLines)*20+16)
		c.card(margin, y, w, stripH, 10)
		c.tag(margin+12, y+(stripH-22)/2, 22, 11, loc.entryTag, pal.surfaceSubtle, pal.border, pal.inkSecondary)
		if len(entryLines) == 1 {
			c.textMidW(entryX, y, stripH, 13, weightMedium, entryLines[0], pal.inkSecondary)
		} else {
			startY := y + (stripH-len(entryLines)*20)/2
			for i, line := range entryLines {
				c.textMidW(entryX, startY+i*20, 20, 13, weightMedium, line, pal.inkSecondary)
			}
		}
		y += stripH + 14
	}

	var kernelText string
	var diagLines [][]string

	for _, grp := range groups {
		if multiBackend {
			// Backend section bar for single-node multi-backend runs
			const barH = 30
			okCnt, totalCnt, pendCnt, cancCnt := 0, 0, 0, 0
			for _, m := range grp.metrics {
				if m.ItemID == "node.kernel" {
					continue
				}
				// Pending and canceled cells have no result yet: they are
				// not failures and stay out of the denominator.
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
			c.roundRectBorder(margin, y, w, barH, 8, pal.surfaceSubtle, pal.border)
			c.circle(float64(margin+14), float64(y)+float64(barH)/2.0, 3.5, pal.accent)
			bLabel := grp.name
			if bLabel == "" {
				bLabel = grp.id
			}
			c.textMidW(margin+24, y, barH, 13, weightSemiBold, fitW(face, bLabel, 13, weightSemiBold, w-120), pal.ink)
			if statText, bc, ok := backendBarBadge(pal, loc, okCnt, totalCnt, pendCnt, cancCnt); ok {
				tw := int(math.Ceil(face.measureW(statText, 11, weightMedium))) + 14
				c.tag(margin+w-10-tw, y+(barH-20)/2, 20, 11, statText, bc.bg, bc.border, bc.fg)
			}
			y += barH + 10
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
				lines := wrapTextW(face, reason, 14, weightSemiBold, w-44)
				bh := max(44, len(lines)*22+18)
				c.roundRectBorder(margin, y, w, bh, 10, pal.calloutErrorBg, pal.calloutErrorBorder)
				c.roundRect(margin+10, y+10, 3, bh-20, 2, pal.failure)
				if len(lines) == 1 {
					c.textMidW(margin+24, y, bh, 14, weightSemiBold, lines[0], pal.calloutErrorTitle)
				} else {
					startY := y + (bh-len(lines)*22)/2
					for i, line := range lines {
						c.textMidW(margin+24, startY+i*22, 22, 14, weightSemiBold, line, pal.calloutErrorTitle)
					}
				}
				y += bh + 14
				banneredTCP = true
				break
			}
		}

		// 4. Speed Test Panels (with Y-axis Mbps & X-axis time ticks when sampled)
		if len(speed) > 0 {
			panels := min(2, len(speed))
			const gap = 14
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
				y += ph + 14
			}
		}

		// 5. Structured Metric Details Card
		type metricRow struct {
			label   string
			lines   []string
			status  model.MeasurementStatus
			metric  model.MetricView
			tone    color.RGBA
			isBadge bool
			h       int
		}
		var rows []metricRow
		bodyH := 0
		labelColW := 180
		valMaxW := max(220, w-labelColW-60)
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
				val = localizeServiceSummary(m, lang)
			}
			if m.ItemID == "topology.exit_ip" && m.HasText {
				val = maskExitIPDisplayLang(m.Text, m.Network, maskIP, lang)
			}
			if m.ItemID == "connectivity.http" && m.HasValue && m.Text != "" {
				val += " · " + m.Text
			}
			tone := pal.ink
			if m.Status != model.StatusSuccess {
				tone = pal.metricTone(m.Status)
			} else if m.Unit == model.UnitMillisecond && m.HasValue {
				tone = pal.latencyTone(m.Value)
			} else if m.ItemID == "latency.loss" && m.HasValue {
				tone = pal.lossTone(m.Value)
			}
			isBadge := m.Status != model.StatusSuccess ||
				m.Unit == model.UnitMillisecond ||
				m.ItemID == "latency.loss" ||
				m.ItemID == "network.ip_risk" ||
				strings.HasPrefix(m.ItemID, "service.")
			wrapW := valMaxW
			fontSize := 14
			if isBadge {
				wrapW = max(180, valMaxW-20)
				fontSize = 13
			}
			lines := wrapTextW(face, val, fontSize, weightSemiBold, wrapW)
			rh := max(40, len(lines)*20+18)
			if isBadge && len(lines) > 1 {
				rh = max(rh, len(lines)*19+24)
			}
			rows = append(rows, metricRow{label, lines, m.Status, m, tone, isBadge, rh})
			bodyH += rh
		}
		if len(rows) > 0 {
			const headH = 34
			cardH := headH + bodyH
			c.card(margin, y, w, cardH, 10)
			c.roundRect(margin+1, y+1, w-2, headH, 9, pal.surfaceSubtle)
			c.rect(margin+1, y+headH-8, w-2, 8, pal.surfaceSubtle)
			c.rect(margin+1, y+headH, w-2, 1, pal.border)
			c.textMidW(margin+16, y, headH, 12, weightSemiBold, loc.colMetric, pal.muted)
			c.textRightMidW(margin+w-16, y, headH, 12, weightSemiBold, loc.colResult, pal.muted)

			ry := y + headH
			for i, r := range rows {
				if i%2 == 1 {
					if i == len(rows)-1 {
						c.roundRect(margin+1, ry, w-2, r.h-1, 9, pal.rowStripe)
						c.rect(margin+1, ry, w-2, min(9, r.h-1), pal.rowStripe)
					} else {
						c.rect(margin+1, ry, w-2, r.h-1, pal.rowStripe)
					}
				}
				dot := r.tone
				if dot == pal.ink {
					dot = pal.success
				}
				c.circle(float64(margin+20), float64(ry)+float64(r.h)/2.0, 3.2, dot)
				c.textMidW(margin+32, ry, r.h, 14, weightMedium, fitW(face, r.label, 14, weightMedium, labelColW), pal.inkSecondary)

				if r.isBadge {
					bg, brd, fg := pal.metricBadge(r.metric)
					if len(r.lines) == 1 {
						tw := int(math.Ceil(face.measureW(r.lines[0], 13, weightSemiBold)))
						bw := min(valMaxW, tw+18)
						bh := 24
						bx := margin + w - 16 - bw
						by := ry + (r.h-bh)/2
						c.roundRectBorder(bx, by, bw, bh, 6, bg, brd)
						c.textMidW(bx+9, by, bh, 13, weightSemiBold, r.lines[0], fg)
					} else {
						maxTW := 0
						for _, line := range r.lines {
							maxTW = max(maxTW, int(math.Ceil(face.measureW(line, 13, weightSemiBold))))
						}
						bw := min(valMaxW, maxTW+18)
						bh := len(r.lines)*19 + 10
						bx := margin + w - 16 - bw
						by := ry + (r.h-bh)/2
						c.roundRectBorder(bx, by, bw, bh, 6, bg, brd)
						startY := by + 5
						for j, line := range r.lines {
							c.textMidW(bx+9, startY+j*19, 19, 13, weightSemiBold, line, fg)
						}
					}
				} else if len(r.lines) == 1 {
					c.textRightMidW(margin+w-16, ry, r.h, 14, weightSemiBold, r.lines[0], r.tone)
				} else {
					startY := ry + (r.h-len(r.lines)*20)/2
					for j, line := range r.lines {
						c.textRightMidW(margin+w-16, startY+j*20, 20, 14, weightSemiBold, line, r.tone)
					}
				}
				if i < len(rows)-1 {
					c.rect(margin+16, ry+r.h-1, w-32, 1, pal.rule)
				}
				ry += r.h
			}
			y += cardH + 14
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
			diagLines = append(diagLines, wrapTextW(face, prefix+" · "+reportReasonLang(m, lang), 13, weightMedium, w-40))
		}
	}

	// 6. Consolidated Failure Diagnostics Box
	if v.Failure != nil {
		diagLines = append(diagLines, wrapTextW(face, failureTextLang(v.Failure, lang), 13, weightSemiBold, w-40))
	}
	if len(diagLines) > 0 {
		dh := 12
		for _, lines := range diagLines {
			dh += len(lines)*20 + 4
		}
		dh += 8
		c.roundRectBorder(margin, y, w, dh, 10, pal.calloutErrorBg, pal.calloutErrorBorder)
		dy := y + 10
		for idx, lines := range diagLines {
			isTaskFail := v.Failure != nil && idx == len(diagLines)-1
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
		y += dh + 14
	}

	// 7. Minimal Text-Only Footer (unified 2006-01-02 15:04 MST timestamp format)
	c.rect(margin, y, w, 1, pal.border)
	footerY := y + 8
	leftFoot := brand
	if kernelText != "" {
		leftFoot = kernelText + " · " + brand
	}
	drawReportFooter(c, margin, footerY, w, leftFoot, customFooter, v.GeneratedAt.Format(reportTimestampFormat))
	return footerY + 30
}

func speedPanelHeight(m model.MetricView) int {
	if m.Status != model.StatusSuccess || !m.HasValue {
		return 92
	}
	if len(m.Samples) == 0 {
		return 102
	}
	return 204
}

func formatAxisMbps(v float64) string {
	switch {
	case v <= 0:
		return "0"
	case v >= 100:
		return fmt.Sprintf("%.0f", v)
	case v >= 10:
		return fmt.Sprintf("%.1f", v)
	default:
		return fmt.Sprintf("%.2f", v)
	}
}

func formatAxisSec(sec float64) string {
	if sec <= 0 {
		return "0s"
	}
	if sec == math.Trunc(sec) {
		return fmt.Sprintf("%.0fs", sec)
	}
	return fmt.Sprintf("%.1fs", sec)
}

func (c sheetCanvas) speedPanel(x, y, w, h int, m model.MetricView, lang string) {
	pal := c.pal
	loc := localeFor(lang)
	isUpload := m.ItemID == "bandwidth.upload"
	barCol := pal.speedDown
	if isUpload {
		barCol = pal.speedUp
	}

	c.card(x, y, w, h, 10)

	// Header row: indicator dot + direction label on left, duration/samples on right
	c.circle(float64(x+20), float64(y+23), 3.5, barCol)
	c.textMidW(x+30, y+13, 20, 13, weightSemiBold, localizeItemLabel(m.ItemID, m.Label, lang, true), pal.inkSecondary)

	if m.Status != model.StatusSuccess || !m.HasValue {
		c.textW(x+16, y+44, 24, weightBold, StatusLabelLang(m.Status, lang), pal.metricTone(m.Status))
		return
	}

	if len(m.Samples) == 0 {
		c.textRightMidW(x+w-16, y+13, 20, 11, weightMedium, loc.noSamples, pal.subtle)
		number := fmt.Sprintf("%.2f", m.Value)
		numY := y + 42
		c.textW(x+16, numY, 32, weightBold, number, pal.ink)
		baseline := float64(numY) + c.face.ascentPixels(32)
		numW := c.face.measureW(number, 32, weightBold)
		c.textBaselineW(float64(x+16)+numW+6, baseline, 13, weightSemiBold, string(m.Unit), pal.muted)
		return
	}

	end := m.Samples[len(m.Samples)-1].Offset
	peak := 0.0
	for _, s := range m.Samples {
		peak = math.Max(peak, s.Value)
	}
	metaRight := loc.samplesCount(len(m.Samples))
	if end > 0 {
		metaRight = loc.samplesDuration(end.Seconds(), len(m.Samples))
	}
	c.textRightMidW(x+w-16, y+13, 20, 12, weightMedium, metaRight, pal.muted)

	// Core readout row: big average speed + unit on left, peak value on right
	number := fmt.Sprintf("%.2f", m.Value)
	numY := y + 40
	c.textW(x+16, numY, 32, weightBold, number, pal.ink)
	baseline := float64(numY) + c.face.ascentPixels(32)
	numW := c.face.measureW(number, 32, weightBold)
	c.textBaselineW(float64(x+16)+numW+6, baseline, 13, weightSemiBold, string(m.Unit), pal.muted)

	peakVal := fmt.Sprintf("%.2f %s", peak, string(m.Unit))
	peakValW := c.face.measureW(peakVal, 14, weightSemiBold)
	c.textRightBaselineW(float64(x+w-16), baseline, 14, weightSemiBold, peakVal, barCol)
	c.textRightBaselineW(float64(x+w-16)-peakValW-5, baseline, 12, weightMedium, loc.peakLabel, pal.muted)

	// Sample plot container with Y-axis Mbps ticks and X-axis time ticks
	plotX, plotY, plotW, plotH := x+16, y+90, w-32, 98
	c.roundRectBorder(plotX, plotY, plotW, plotH, 8, pal.plotBg, pal.border)

	unitStr := string(m.Unit)
	if unitStr == "" {
		unitStr = "Mbps"
	}
	yTopLabel := formatAxisMbps(peak) + " " + unitStr
	yMidLabel := formatAxisMbps(peak / 2.0)
	yBotLabel := "0"
	yAxisW := max(52, min(88, int(math.Ceil(c.face.measureW(yTopLabel, 9, weightMedium)))+14))

	innerX := plotX + yAxisW
	innerY := plotY + 10
	innerW := max(40, plotW-yAxisW-12)
	innerH := 60

	// Subtle dashed horizontal gridlines at 0% (top=peak), 50% and solid baseline at 0 Mbps
	for _, frac := range []float64{0.0, 0.50} {
		gy := innerY + int(math.Round(float64(innerH)*frac))
		for dx := 0; dx < innerW; dx += 8 {
			c.rect(innerX+dx, gy, min(4, innerW-dx), 1, pal.rule)
		}
	}
	c.rect(innerX, innerY+innerH, innerW, 1, pal.borderStrong)

	// Y-axis Mbps tick labels (right-aligned to the left of the plot area)
	yLabelRight := innerX - 6
	c.textRightMidW(yLabelRight, innerY-5, 12, 9, weightMedium, fitW(c.face, yTopLabel, 9, weightMedium, yAxisW-10), pal.subtle)
	c.textRightMidW(yLabelRight, innerY+innerH/2-6, 12, 9, weightMedium, yMidLabel, pal.subtle)
	c.textRightMidW(yLabelRight, innerY+innerH-7, 12, 9, weightMedium, yBotLabel, pal.subtle)

	// X-axis time ticks along the bottom baseline
	xTickY := innerY + innerH + 1
	xLabelY := innerY + innerH + 5
	c.rect(innerX, xTickY, 1, 3, pal.borderStrong)
	c.rect(innerX+innerW-1, xTickY, 1, 3, pal.borderStrong)
	if end > 0 {
		c.textMidW(innerX, xLabelY, 14, 9, weightMedium, "0s", pal.subtle)
		if innerW >= 150 {
			midX := innerX + innerW/2
			c.rect(midX, xTickY, 1, 3, pal.borderStrong)
			midLabel := formatAxisSec(end.Seconds() / 2.0)
			c.textCenterMidW(midX-26, 52, xLabelY, 14, 9, weightMedium, midLabel, pal.subtle)
		}
		c.textRightMidW(innerX+innerW, xLabelY, 14, 9, weightMedium, formatAxisSec(end.Seconds()), pal.subtle)
	} else {
		c.textMidW(innerX, xLabelY, 14, 9, weightMedium, "#1", pal.subtle)
		if len(m.Samples) > 1 {
			c.textRightMidW(innerX+innerW, xLabelY, 14, 9, weightMedium, fmt.Sprintf("#%d", len(m.Samples)), pal.subtle)
		}
	}

	// Compute sample positions first so area fill renders cleanly behind bars and trend line
	nSamples := len(m.Samples)
	slotW := float64(innerW) / float64(nSamples)
	gap := 6
	if slotW <= 12 {
		gap = 2
	}
	if slotW <= 5 {
		gap = 1
	}
	barW := min(32, max(2, int(math.Floor(slotW))-gap))
	if slotW < 3 {
		barW = max(1, int(math.Floor(slotW)))
	}

	type barSpec struct {
		bx, by, bw, bh int
		px, py         float64
	}
	bars := make([]barSpec, 0, nSamples)
	for i, s := range m.Samples {
		if s.Value <= 0 || peak <= 0 {
			continue
		}
		cx := float64(innerX) + (float64(i)+0.5)*slotW
		bx := int(math.Round(cx - float64(barW)/2.0))
		bx = max(innerX, min(innerX+innerW-barW, bx))
		bh := max(4, int(math.Round(float64(innerH-4)*s.Value/peak)))
		by := innerY + innerH - bh
		bars = append(bars, barSpec{
			bx: bx, by: by, bw: barW, bh: bh,
			px: float64(bx) + float64(barW)/2.0,
			py: float64(by),
		})
	}

	// Translucent vertical-gradient area fill under the sample curve
	baseLineY := float64(innerY + innerH)
	topAlpha, botAlpha := 0.16, 0.02
	if pal.dark {
		topAlpha, botAlpha = 0.24, 0.03
	}
	for i := 1; i < len(bars); i++ {
		c.fillAreaSegment(bars[i-1].px, bars[i-1].py, bars[i].px, bars[i].py, baseLineY, barCol, topAlpha, botAlpha)
	}

	// Bounded-width solid bars evenly distributed across the plot
	for _, b := range bars {
		c.roundRect(b.bx, b.by, b.bw, b.bh, min(3, b.bw/2), barCol)
	}

	// Crisp connecting trend line across sample tops
	for i := 1; i < len(bars); i++ {
		c.lineSegment(bars[i-1].px, bars[i-1].py, bars[i].px, bars[i].py, 1.6, barCol, 0.55)
	}
	if len(bars) >= 2 && slotW > 36 {
		for _, b := range bars {
			c.circle(b.px, b.py, 3.2, pal.surface)
			c.circle(b.px, b.py, 2.2, barCol)
		}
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
