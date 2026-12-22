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
	nodeSheetHeaderH    = 60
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
				name = loc.backendFallback(m.BackendID, idx)
			}
			groups = append(groups, nodeBackendGroup{id: m.BackendID, name: name})
		}
		groups[idx].metrics = append(groups[idx].metrics, m)
	}
	if len(groups) > 1 {
		for i := range groups {
			if groups[i].name == "" {
				groups[i].name = loc.backendFallback(groups[i].id, i)
			}
			groups[i].name = fmt.Sprintf("%d · %s", i+1, groups[i].name)
		}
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
	maskIP := opts.maskIPEnabled()

	groups := groupNodeMetricsByBackend(v, n, loc)
	multiBackend := len(groups) > 1

	cardR := cardRadius(pal.style)
	cardBorder := cardBorderColor(pal)

	// 1. Unified 60pt Top Bar matching chrome.go across modern / classic / minimal
	hdrBg := pal.surface
	hdrBorder := pal.border
	switch pal.style {
	case model.ReportStyleClassic:
		hdrBg = pal.headerBg
		hdrBorder = pal.borderStrong
	case model.ReportStyleMinimal:
		hdrBg = pal.surface
		hdrBorder = pal.rule
	}
	c.rect(0, 0, width, nodeSheetHeaderH, hdrBg)
	if pal.style == model.ReportStyleClassic {
		c.rect(0, 0, width, 2, pal.borderStrong)
	}
	c.rect(0, nodeSheetHeaderH-1, width, 1, hdrBorder)

	row1Y := 8
	row1H := 24
	if pal.style == model.ReportStyleClassic {
		row1Y++
	}
	tsText := v.GeneratedAt.Format(reportTimestampFormat)
	tsW := int(math.Ceil(face.measureW(tsText, 11, weightRegular)))
	c.textRightMidW(width-margin, row1Y, row1H, 11, weightRegular, tsText, pal.subtle)

	titleX := margin
	if pal.style == model.ReportStyleModern {
		drawHeaderBrandPill(c, margin, row1Y, row1H, pal.accent)
		titleX = margin + brandPillW + brandPillGap
	}
	nodeTitle := fitW(face, printableName(n.Name), 17, weightBold, max(80, width-margin-tsW-14-titleX))
	c.textMidW(titleX, row1Y, row1H, 17, weightBold, nodeTitle, pal.ink)

	var siteIDs []string
	var siteNames []string
	for _, g := range groups {
		if g.id != "" {
			siteIDs = append(siteIDs, g.id)
		}
		if g.name != "" {
			siteNames = append(siteNames, g.name)
		}
	}

	const row2Y = 36
	const row2PillH = 20
	pillR := 6
	if pal.style == model.ReportStyleClassic {
		pillR = 4
	}
	rightEdge := width - margin
	if len(siteNames) > 0 {
		bStr := loc.backendLabel(siteNames)
		maxBW := max(80, w/3)
		fittedB := fitW(face, bStr, 11, weightMedium, maxBW-14)
		bw := int(math.Ceil(face.measureW(fittedB, 11, weightMedium))) + 16
		if rightEdge-bw > margin+100 {
			bx := rightEdge - bw
			if pal.style == model.ReportStyleMinimal {
				c.roundRect(bx, row2Y, bw, row2PillH, pillR, pal.badgeNeutral.bg)
			} else if pal.style == model.ReportStyleClassic {
				c.roundRectBorder(bx, row2Y, bw, row2PillH, pillR, pal.badgeNeutral.bg, pal.badgeNeutral.border)
			} else {
				c.roundRectBorder(bx, row2Y, bw, row2PillH, pillR, pal.badgeNeutral.bg, blendRGBA(pal.badgeNeutral.bg, pal.border, 0.80))
			}
			c.textCenterMidW(bx, bw, row2Y, row2PillH, 11, weightMedium, fittedB, pal.badgeNeutral.fg)
			rightEdge = bx - 8
		}
	}

	pc := pal.statePill(v.State)
	stateText := TaskStateLabelLang(v.State, lang)
	stateW := drawStatusCapsule(c, margin, row2Y, stateText, pc)

	metaX := margin + stateW + 6
	if n.Protocol != "" {
		protoStr := strings.ToUpper(strings.TrimSpace(n.Protocol))
		pw := int(math.Ceil(face.measureW(protoStr, 11, weightSemiBold))) + 12
		if metaX+pw <= rightEdge {
			if pal.style == model.ReportStyleMinimal {
				c.roundRect(metaX, row2Y, pw, 19, pillR, pal.badgeNeutral.bg)
			} else if pal.style == model.ReportStyleClassic {
				c.roundRectBorder(metaX, row2Y, pw, 19, pillR, pal.badgeNeutral.bg, pal.badgeNeutral.border)
			} else {
				c.roundRectBorder(metaX, row2Y, pw, 19, pillR, pal.badgeNeutral.bg, blendRGBA(pal.badgeNeutral.bg, pal.border, 0.80))
			}
			c.textCenterMidW(metaX, pw, row2Y, 19, 11, weightSemiBold, protoStr, pal.badgeNeutral.fg)
			metaX += pw + 8
		}
	}
	var extraParts []string
	if opts.hasCustomTitle() && strings.TrimSpace(opts.Title) != printableName(n.Name) {
		extraParts = append(extraParts, strings.TrimSpace(opts.Title))
	}
	if n.Entrance != "" && !hasEntryMetric(n) && isPassiveEntranceNote(n.Entrance) {
		extraParts = append(extraParts, n.Entrance)
	}
	if len(extraParts) > 0 && metaX < rightEdge-24 {
		metaLine := strings.Join(extraParts, " · ")
		c.textMidW(metaX, row2Y, row2PillH, 11, weightMedium, fitW(face, metaLine, 11, weightMedium, rightEdge-metaX), pal.muted)
	}

	y := nodeSheetHeaderH + reportTopGap

	// 2. Compact Resolved Entry Route Strip (only when actual entry data is present)
	if n.Entrance != "" && !hasEntryMetric(n) && !isPassiveEntranceNote(n.Entrance) {
		tagW := int(math.Ceil(face.measureW(loc.entryTag, 11, weightSemiBold))) + 14
		entryX := margin + 10 + tagW + 10
		entryLines := wrapTextW(face, n.Entrance, 12, weightMedium, margin+w-12-entryX)
		stripH := max(34, len(entryLines)*17+16)
		c.cardBordered(margin, y, w, stripH, cardR, cardBorder)
		c.roundRect(margin+10, y+(stripH-20)/2, tagW, 20, 5, pal.badgeEntry.bg)
		c.textCenterMidW(margin+10, tagW, y+(stripH-20)/2, 20, 11, weightSemiBold, loc.entryTag, pal.badgeEntry.fg)
		if len(entryLines) == 1 {
			c.textMidW(entryX, y, stripH, 12, weightMedium, entryLines[0], pal.inkSecondary)
		} else {
			startY := y + (stripH-len(entryLines)*17)/2
			for i, line := range entryLines {
				c.textMidW(entryX, startY+i*17, 17, 12, weightMedium, line, pal.inkSecondary)
			}
		}
		y += stripH + reportTopGap
	}

	var kernelText string
	var issues nodeIssues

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
			c.roundRectBorder(margin, y, w, barH, 6, pal.headerBg, cardBorder)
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

		// 4. Upgraded Speed Test Hero Panels (combined heatmap bars + trend spline + SpeedUnit sync)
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
					c.speedPanel(panelX, y, pw, ph, m, opts)
				}
				y += ph + reportTopGap
			}
		}

		// 5. Unified Structured Observation Table (36pt rows, semantic dots only on status/graded metrics)
		type metricRow struct {
			label      string
			lines      []string
			metric     model.MetricView
			tone       color.RGBA
			cellBg     color.RGBA
			cellBorder color.RGBA
			hasFill    bool
			isBadge    bool
			h          int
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
			if m.Status == model.StatusSuccess && m.Unit == model.UnitMillisecond && m.HasValue {
				val = "—"
				if validMeasurementValue(m.Value) {
					val = formatLatencyCompact(m.Value)
				}
			}
			if m.Status == model.StatusFailed || m.Status == model.StatusTimeout {
				val = StatusLabelLang(m.Status, lang)
			} else if strings.HasPrefix(m.ItemID, "service.") {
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
			if m.ItemID == "topology.exit_ip" && m.Status == model.StatusSuccess && m.HasText {
				val = maskExitIPDisplayLang(m.Text, m.Network, maskIP, lang)
			}
			if m.ItemID == "connectivity.http" && m.Status == model.StatusSuccess && m.HasValue && m.Text != "" {
				val += " · " + m.Text
			}

			tone := pal.ink
			var cellBg, cellBorder color.RGBA
			hasFill := false
			if hasSTUNNATType(m) {
				tone = pal.natTone(m.NATType)
			} else if m.ItemID == "network.ip_risk" && m.Status == model.StatusSuccess && m.IPQuality != nil {
				tone = pal.ipQualityTone(m.IPQuality)
			} else if m.Status != model.StatusSuccess {
				tone = pal.metricTone(m.Status)
			} else if m.Unit == model.UnitMillisecond && m.HasValue && validMeasurementValue(m.Value) {
				hc := pal.latencyHeatCell(m.Value)
				tone = hc.fg
				if hc.bg != pal.surface && (pal.grading.tintCells || pal.style == model.ReportStyleMinimal) {
					cellBg = hc.bg
					cellBorder = blendRGBA(hc.bg, hc.bar, 0.18)
					hasFill = true
				}
			} else if m.ItemID == "latency.loss" && m.HasValue {
				hc := pal.lossHeatCell(m.Value)
				tone = hc.fg
				if hc.bg != pal.surface && (pal.grading.tintCells || pal.style == model.ReportStyleMinimal) {
					cellBg = hc.bg
					cellBorder = blendRGBA(hc.bg, hc.bar, 0.18)
					hasFill = true
				}
			}
			isBadge := m.Status != model.StatusSuccess ||
				m.ItemID == "network.ip_risk" ||
				hasSTUNNATType(m) ||
				strings.HasPrefix(m.ItemID, "service.")

			wrapW := valMaxW
			fontSize := 13
			if isBadge || hasFill {
				wrapW = max(180, valMaxW-18)
				fontSize = 12
			}
			lines := wrapTextW(face, val, fontSize, weightSemiBold, wrapW)
			rh := max(36, len(lines)*18+16)
			if (isBadge || hasFill) && len(lines) > 1 {
				rh = max(rh, len(lines)*18+20)
			}
			rows = append(rows, metricRow{
				label:      label,
				lines:      lines,
				metric:     m,
				tone:       tone,
				cellBg:     cellBg,
				cellBorder: cellBorder,
				hasFill:    hasFill,
				isBadge:    isBadge,
				h:          rh,
			})
		}

		if len(rows) > 0 {
			bodyH := 0
			for _, r := range rows {
				bodyH += r.h
			}
			const headH = 30
			cardH := headH + bodyH
			c.cardBordered(margin, y, w, cardH, cardR, cardBorder)
			hdrR := max(0, cardR-1)
			c.roundRect(margin+1, y+1, w-2, headH-1, hdrR, pal.headerBg)
			if hdrR > 0 {
				c.rect(margin+1, y+headH-hdrR-1, w-2, hdrR+1, pal.headerBg)
			}
			c.rect(margin+1, y+headH-1, w-2, 1, cardBorder)
			c.textMidW(margin+14, y, headH, 12, weightSemiBold, loc.colMetric, pal.inkSecondary)
			c.textRightMidW(margin+w-14, y, headH, 12, weightSemiBold, loc.colResult, pal.inkSecondary)

			rowDividerCol := pal.rule
			if pal.style == model.ReportStyleClassic {
				rowDividerCol = pal.gridH
			}

			ry := y + headH
			for i, r := range rows {
				if i%2 == 1 {
					if i == len(rows)-1 {
						c.roundRect(margin+1, ry, w-2, r.h-1, hdrR, pal.rowStripe)
						if hdrR > 0 {
							c.rect(margin+1, ry, w-2, min(hdrR, r.h-1), pal.rowStripe)
						}
					} else {
						c.rect(margin+1, ry, w-2, r.h-1, pal.rowStripe)
					}
				}
				// Show colored semantic dot ONLY on status/graded metrics; use quiet
				// neutral pal.borderStrong on informational geo/ASN rows.
				dot := pal.borderStrong
				switch {
				case r.metric.Status != model.StatusSuccess:
					dot = pal.metricDotColor(r.metric)
				case r.metric.Unit == model.UnitMillisecond && r.metric.HasValue:
					dot = pal.latencyHeatCell(r.metric.Value).bar
				case r.metric.ItemID == "latency.loss" && r.metric.HasValue:
					dot = pal.lossHeatCell(r.metric.Value).bar
				case strings.HasPrefix(r.metric.ItemID, "service."):
					dot = pal.metricDotColor(r.metric)
				case hasSTUNNATType(r.metric):
					dot = pal.natTone(r.metric.NATType)
				case r.metric.ItemID == "network.ip_risk":
					dot = pal.ipQualityTone(r.metric.IPQuality)
				}
				c.circle(float64(margin+16), float64(ry)+float64(r.h)/2.0, 2.5, dot)
				c.textMidW(margin+26, ry, r.h, 13, weightMedium, fitW(face, r.label, 13, weightMedium, labelColW), pal.inkSecondary)

				if r.isBadge || r.hasFill {
					bg, border, fg := r.cellBg, r.cellBorder, r.tone
					if r.isBadge {
						bg, border, fg = pal.metricBadge(r.metric)
					}
					if pal.style == model.ReportStyleMinimal {
						border = pal.rule
					} else if pal.style != model.ReportStyleClassic {
						borderAlpha := 0.60
						if pal.dark {
							borderAlpha = 0.66
						}
						border = blendRGBA(bg, border, borderAlpha)
					}
					badgeR := 6
					if pal.style == model.ReportStyleClassic {
						badgeR = 4
					}
					if len(r.lines) == 1 {
						tw := int(math.Ceil(face.measureW(r.lines[0], 12, weightSemiBold)))
						bw := min(valMaxW, tw+18)
						bh := 23
						bx := margin + w - 14 - bw
						by := ry + (r.h-bh)/2
						c.roundRectBorder(bx, by, bw, bh, badgeR, bg, border)
						c.textCenterMidW(bx, bw, by, bh, 12, weightSemiBold, r.lines[0], fg)
					} else {
						maxTW := 0
						for _, line := range r.lines {
							maxTW = max(maxTW, int(math.Ceil(face.measureW(line, 12, weightSemiBold))))
						}
						bw := min(valMaxW, maxTW+18)
						bh := len(r.lines)*18 + 10
						bx := margin + w - 14 - bw
						by := ry + (r.h-bh)/2
						c.roundRectBorder(bx, by, bw, bh, badgeR, bg, border)
						startY := by + 5
						for j, line := range r.lines {
							c.textMidW(bx+9, startY+j*18, 18, 12, weightSemiBold, line, fg)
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
					c.rect(margin+14, ry+r.h-1, w-28, 1, rowDividerCol)
				}
				ry += r.h
			}
			y += cardH + reportTopGap
		}

		for _, m := range grp.metrics {
			prefix := ""
			if multiBackend {
				prefix = "[" + grp.name + "] "
			}
			issues.add(m, prefix, lang, maskIP)
		}
	}

	y = issues.draw(c, v, width, y, lang)

	// 7. Structured footer
	fm := buildFooterMeta(v, opts, siteIDs, "", kernelText)
	fl := measureStructuredFooter(face, width, fm)
	return y + drawStructuredFooter(c, width, y, fl)
}

func (issues nodeIssues) draw(c sheetCanvas, v model.ReportView, width, y int, lang string) int {
	face, pal, loc := c.face, c.pal, localeFor(lang)
	const margin = matrixMargin
	w := width - 2*margin
	cardR := cardRadius(pal.style)
	var diagLines [][]string
	shown := 0
	for i, reason := range issues.reasons {
		if len(v.Nodes) == 1 && reason == publicReason("原因未知", lang) {
			continue
		}
		if i >= 8 && len(v.Nodes) > 1 {
			diagLines = append(diagLines, []string{loc.moreDiag(issues.count - shown)})
			break
		}
		labels := issues.labels[reason]
		shown += len(labels)
		text := strings.Join(labels[:min(len(labels), 4)], " / ")
		if len(labels) > 4 {
			text += fmt.Sprintf(" +%d", len(labels)-4)
		}
		text += " · " + reason
		diagLines = append(diagLines, wrapTextW(face, text, 12, weightMedium, w-32))
	}
	taskReason := failureTextLang(v.Failure, lang)
	showTaskReason := taskReason != "" && len(issues.labels[taskReason]) == 0
	if showTaskReason {
		diagLines = append(diagLines, wrapTextW(face, taskReason, 12, weightSemiBold, w-32))
	}
	if len(diagLines) > 0 {
		dh := 12
		if issues.retry {
			dh += 22
		}
		for _, lines := range diagLines {
			dh += len(lines)*18 + 4
		}
		dh += 6
		c.roundRectBorder(margin, y, w, dh, cardR, pal.calloutErrorBg, pal.calloutErrorBorder)
		dy := y + 8
		for idx, lines := range diagLines {
			isTaskFail := showTaskReason && idx == len(diagLines)-1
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
		if issues.retry {
			hint := "检查节点连接和执行位置，确认可用后重测失败项"
			if loc.en {
				hint = "Check the node and backend connection, then retry the failed tests."
			}
			c.textMidW(margin+22, dy, 18, 12, weightMedium, hint, pal.calloutErrorTitle)
		}
		y += dh + reportTopGap
	}

	return y
}

// Keep every failed test identifiable while stating each shared cause once.
type nodeIssues struct {
	reasons []string
	labels  map[string][]string
	retry   bool
	count   int
}

func (d *nodeIssues) add(m model.MetricView, prefix, lang string, maskIP bool) {
	if m.Status == model.StatusSuccess || awaiting(m.Status) || (strings.HasPrefix(m.ItemID, "service.") && m.Status == model.StatusPartial) {
		return
	}
	reason := reportReasonLang(m, lang)
	if reason == "" {
		if m.Status != model.StatusFailed && m.Status != model.StatusTimeout {
			return
		}
		reason = localeFor(lang).unknownShort
		if m.Status == model.StatusTimeout {
			reason = StatusLabelLang(m.Status, lang)
		}
	}
	if m.Status == model.StatusTimeout || (m.Status == model.StatusFailed && (m.FailureOwner == model.OwnerNode || m.FailureOwner == model.OwnerBackend)) {
		d.retry = true
	}
	if d.labels == nil {
		d.labels = map[string][]string{}
	}
	if len(d.labels[reason]) == 0 {
		d.reasons = append(d.reasons, reason)
	}
	label := localizeItemLabel(m.ItemID, m.Label, lang, maskIP)
	label = prefix + label
	d.labels[reason] = append(d.labels[reason], label)
	d.count++
}

func speedPanelHeight(m model.MetricView) int {
	if m.Status != model.StatusSuccess || !m.HasValue || !validMeasurementValue(m.Value) {
		return 94
	}
	if validSamples(m.Samples) == 0 {
		return 112
	}
	return 278
}

func formatAxisSpeed(v float64) string {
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
	r := 7
	if c.pal.style == model.ReportStyleClassic {
		r = 4
	}
	if c.pal.style == model.ReportStyleMinimal {
		c.roundRect(x, y, sz, sz, r, bg)
	} else {
		borderAlpha := 0.24
		if c.pal.dark {
			borderAlpha = 0.30
		}
		c.roundRectBorder(x, y, sz, sz, r, bg, blendRGBA(bg, col, borderAlpha))
	}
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

func (c sheetCanvas) speedPanel(x, y, w, h int, m model.MetricView, opts Options) {
	pal := c.pal
	lang := opts.effectiveLang()
	loc := localeFor(lang)
	speedUnit := opts.effectiveSpeedUnit()
	style := opts.effectiveStyle()

	isUpload := m.ItemID == "bandwidth.upload"
	accentCol := pal.speedDown
	tintBadge := pal.badgeInfo
	if isUpload {
		accentCol = pal.speedUp
		tintBadge = pal.badgeIndigo
	}
	speedHC := heatCell{bg: tintBadge.bg, fg: tintBadge.fg, bar: accentCol, barTop: accentCol}
	if m.Status == model.StatusSuccess && m.HasValue && pal.speedGraded() {
		speedHC = pal.speedHeatCell(m.Value)
		accentCol = speedHC.barTop
		if style == model.ReportStyleClassic {
			accentCol = speedHC.bar
		}
	}

	cardR := cardRadius(style)
	cardBorder := cardBorderColor(pal)
	c.cardBordered(x, y, w, h, cardR, cardBorder)

	// Calm header row: soft tinted 24x24 arrow badge + 14pt SemiBold title + optional thread chip + subtle sampling meta
	arrowBg := blendRGBA(pal.surface, speedHC.bar, 0.12)
	drawDirectionBadge(c, x+14, y+12, isUpload, speedHC.fg, arrowBg)
	title := localizeItemLabel(m.ItemID, m.Label, lang, true)
	if isBandwidthMetric(m) {
		title = speedSubColLabel(colKindSpeedAvg, isUpload, loc)
	}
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
			chipBg := blendRGBA(pal.surface, speedHC.bar, 0.10)
			c.roundRect(chipX, y+14, chipW, 20, 5, chipBg)
			c.textCenterMidW(chipX, chipW, y+14, 20, 11, weightSemiBold, chip, speedHC.fg)
		}
	}

	if m.Status != model.StatusSuccess || !m.HasValue || !validMeasurementValue(m.Value) {
		drawThreadChip(x + w - 14)
		stText := StatusLabelLang(m.Status, lang)
		if m.Status == model.StatusSuccess {
			stText = "—"
		}
		c.textW(x+14, y+48, 22, weightBold, stText, pal.metricTone(m.Status))
		return
	}

	numStr, unitStr := formatSpeedParts(m.Value, speedUnit)

	if validSamples(m.Samples) == 0 {
		tw := int(math.Ceil(c.face.measureW(loc.noSamples, 11, weightMedium))) + 8
		tagX := x + w - 14 - tw
		drawThreadChip(tagX - 6)
		c.textRightMidW(x+w-14, y+14, 20, 11, weightMedium, loc.noSamples, pal.subtle)
		numY := y + 42
		numX := x + 25
		baseline := float64(numY) + c.face.ascentPixels(32)
		c.roundRectAlphaF(float64(x+14), baseline-22.5, 3, 22, 1.5, speedHC.bar, 1.0)
		c.textW(numX, numY, 32, weightBold, numStr, pal.ink)
		numW := c.face.measureW(numStr, 32, weightBold)
		c.textBaselineW(float64(numX)+numW+6, baseline, 13, weightMedium, unitStr, pal.muted)
		if peak, ok := extractPeakSpeedMbps(m); ok {
			c.textMidW(numX, y+h-25, 18, 12, weightMedium, loc.peakLabel+" "+formatSpeed(peak, speedUnit), pal.inkSecondary)
		}
		return
	}

	end := m.Samples[len(m.Samples)-1].Offset
	rawVals := sanitizeSpeedSamples(m.Samples)
	peak := 0.0
	peakIdx := 0
	minPos := math.MaxFloat64
	for i, val := range rawVals {
		if val > peak {
			peak = val
			peakIdx = i
		}
		if validMeasurementValue(m.Samples[i].Value) && val < minPos {
			minPos = val
		}
	}
	if pk, ok := extractPeakSpeedMbps(m); ok && pk > peak {
		peak = pk
	}
	if minPos == math.MaxFloat64 {
		minPos = 0
	}

	sampleCount := validSamples(m.Samples)
	metaRight := loc.samplesCount(sampleCount)
	if end > 0 {
		metaRight = loc.samplesDuration(end.Seconds(), sampleCount)
	}
	metaW := int(math.Ceil(c.face.measureW(metaRight, 11, weightRegular))) + 8
	metaX := x + w - 14 - metaW
	drawThreadChip(metaX - 6)
	c.textRightMidW(x+w-14, y+14, 20, 11, weightRegular, metaRight, pal.subtle)

	// Hero KPI row: slim 3x22pt vertical tier-color pill + 32pt Bold average + 13pt Medium unit + sleek hairline peak chip
	numY := y + 40
	numX := x + 25
	baseline := float64(numY) + c.face.ascentPixels(32)
	c.roundRectAlphaF(float64(x+14), baseline-22.5, 3, 22, 1.5, speedHC.bar, 1.0)
	c.textW(numX, numY, 32, weightBold, numStr, pal.ink)
	numW := c.face.measureW(numStr, 32, weightBold)
	unitX := float64(numX) + numW + 6
	c.textBaselineW(unitX, baseline, 13, weightMedium, unitStr, pal.muted)

	peakChipText := loc.peakLabel + " " + formatSpeed(peak, speedUnit)
	peakHC := pal.speedHeatCell(peak)
	chipTW := int(math.Ceil(c.face.measureW(peakChipText, 12, weightSemiBold)))
	chipW := chipTW + 18
	chipH := 24
	chipX := x + w - 14 - chipW
	chipY := y + 47
	if float64(chipX) > unitX+c.face.measureW(unitStr, 13, weightMedium)+6 {
		peakBg := peakHC.bg
		peakBorder := blendRGBA(pal.surface, peakHC.bar, 0.24)
		chipR := 6
		if style == model.ReportStyleClassic {
			chipR = 4
		}
		c.roundRectBorder(chipX, chipY, chipW, chipH, chipR, peakBg, peakBorder)
		c.textCenterMidW(chipX, chipW, chipY, chipH, 12, weightSemiBold, peakChipText, peakHC.fg)
	}

	// Combined Per-Second Heatmap Bars + Smooth Trend Spline Plot Container (plotH=132)
	plotX, plotY, plotW, plotH := x+14, y+84, w-28, 132
	plotR := min(8, cardR)
	plotBorder := pal.rule
	if style == model.ReportStyleClassic {
		plotBorder = pal.border
	}
	c.roundRectBorder(plotX, plotY, plotW, plotH, plotR, pal.plotBg, plotBorder)

	// Compute ceiling in display unit so Y-axis ticks are crisp round numbers in MB/s or Mbps!
	peakDisp := speedDisplayValue(math.Max(peak, m.Value), speedUnit)
	yCeilDisp := niceAxisCeil(peakDisp)
	yCeilMbps := yCeilDisp
	if model.NormalizeSpeedUnit(speedUnit) == model.SpeedUnitMBs {
		yCeilMbps = yCeilDisp * 8.0
	}

	yTopLabel := formatAxisSpeed(yCeilDisp) + " " + unitStr
	yMidLabel := formatAxisSpeed(yCeilDisp / 2.0)
	yBotLabel := "0"
	yAxisW := max(58, min(102, int(math.Ceil(c.face.measureW(yTopLabel, speedAxisFontSize, weightMedium)))+16))

	innerX := plotX + yAxisW
	innerY := plotY + 12
	innerW := max(48, plotW-yAxisW-14)
	innerH := 84
	baseLineY := float64(innerY + innerH)

	majorGridA, minorGridA := 0.26, 0.12
	if pal.dark {
		majorGridA, minorGridA = 0.34, 0.16
	}
	drawDashedHLine(c, innerX, innerY, innerW, pal.borderStrong, majorGridA, 2, 4)
	drawDashedHLine(c, innerX, innerY+innerH/4, innerW, pal.borderStrong, minorGridA, 2, 5)
	drawDashedHLine(c, innerX, innerY+innerH/2, innerW, pal.borderStrong, majorGridA, 2, 4)
	drawDashedHLine(c, innerX, innerY+innerH*3/4, innerW, pal.borderStrong, minorGridA, 2, 5)
	c.rect(innerX, innerY+innerH, innerW, 1, pal.borderStrong)

	// Y-axis tick marks & >= 11pt labels
	c.rect(innerX-3, innerY, 3, 1, pal.borderStrong)
	c.rect(innerX-3, innerY+innerH/2, 3, 1, pal.borderStrong)
	c.rect(innerX-3, innerY+innerH, 3, 1, pal.borderStrong)
	yLabelRight := innerX - 7
	c.textRightMidW(yLabelRight, innerY-7, 14, speedAxisFontSize, weightMedium, fitW(c.face, yTopLabel, speedAxisFontSize, weightMedium, yAxisW-10), pal.muted)
	c.textRightMidW(yLabelRight, innerY+innerH/2-7, 14, speedAxisFontSize, weightMedium, yMidLabel, pal.subtle)
	c.textRightMidW(yLabelRight, innerY+innerH-7, 14, speedAxisFontSize, weightMedium, yBotLabel, pal.subtle)

	// X-axis time ticks & >= 11pt labels
	xTickY := innerY + innerH + 1
	xLabelY := innerY + innerH + 5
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

	// Layer 1: Per-second soft faded rounded-top heatmap bars
	sparse := sparseTrace(m.Samples)
	if !sparse {
		drawSingleNodeHeatmapBars(c, innerX, innerY, innerW, innerH, rawVals, m.Samples, yCeilMbps, style)
	}

	// Layer 2: Smooth trend spline + average dashed line + peak halo dot
	nSamples := len(rawVals)
	valToY := func(v float64) float64 {
		clamped := math.Max(0, math.Min(yCeilMbps, v))
		return baseLineY - (float64(innerH-2) * clamped / yCeilMbps)
	}
	xs := make([]float64, nSamples)
	ys := make([]float64, nSamples)
	for i, val := range rawVals {
		var frac float64
		if end > 0 {
			frac = float64(m.Samples[i].Offset) / float64(end)
		} else {
			frac = (float64(i) + 0.5) / float64(nSamples)
		}
		xs[i] = float64(innerX+3) + frac*float64(innerW-6)
		ys[i] = valToY(val)
	}

	curveCol := accentCol
	if style == model.ReportStyleClassic {
		curveCol = pal.ink
	}

	if sparse {
		drawSparseTrace(c, m.Samples, innerX, innerW, valToY)
	} else {
		hasAvgLine := m.Value > 0 && m.Value <= yCeilMbps
		avgY := 0
		if hasAvgLine {
			avgY = int(math.Round(valToY(m.Value)))
			drawDashedHLine(c, innerX, avgY, innerW, pal.inkSecondary, 0.48, 3, 4)
		}

		steps := max(72, min(200, innerW/2))
		sx, sy := monotoneSpline(xs, ys, steps, float64(innerY), baseLineY)
		for i := 1; i < len(sx); i++ {
			c.lineSegment(sx[i-1], sy[i-1], sx[i], sy[i], singleNodeSplineWidth, curveCol, 0.95)
		}

		if peak > 0 && rawVals[peakIdx] == peak {
			drawSingleNodeSpeedPeakDot(c, xs[peakIdx], ys[peakIdx], peakHC.barTop)
		}

		if hasAvgLine {
			// Place the Avg pill at the left edge above the dashed avg line
			// (clamped safely within plot bounds and away from curve start) so
			// it never overlaps bars at the right edge.
			avgLabel := loc.avgLabel
			aw := int(math.Ceil(c.face.measureW(avgLabel, speedAvgTagFontSize, weightMedium))) + 10
			ah := 16
			ax := innerX + 4
			ay := avgY - ah - 3
			if ay < innerY+2 {
				ay = avgY + 4
			}
			// If bar 0 rises above avgY and crosses the pill band while space
			// exists above bar 0, lift cleanly above the curve start; otherwise
			// stay safely clamped inside the plot frame.
			if len(ys) > 0 {
				curveStartY := int(math.Round(ys[0]))
				if curveStartY >= ay && curveStartY <= ay+ah+2 {
					if aboveStart := curveStartY - ah - 4; aboveStart >= innerY+2 {
						ay = aboveStart
					} else if belowAvg := avgY + 4; belowAvg+ah <= innerY+innerH-2 && curveStartY < belowAvg {
						ay = belowAvg
					}
				}
			}
			ay = max(innerY+2, min(innerY+innerH-ah-2, ay))
			c.roundRectBorder(ax, ay, aw, ah, 4, pal.surface, pal.border)
			c.textCenterMidW(ax, aw, ay, ah, speedAvgTagFontSize, weightMedium, avgLabel, pal.muted)
		}
	}

	// Bottom 3-column telemetry footer strip inside the card (11pt muted labels + 13pt SemiBold values)
	footY := y + 224
	c.rect(x+14, footY, w-28, 1, pal.rule)

	type kvCell struct {
		k, v string
	}
	cells := make([]kvCell, 0, 3)
	minVal := minPos
	if m.Stats != nil && m.Stats.Min > 0 && m.Stats.Min < minPos {
		minVal = m.Stats.Min
	}
	cells = append(cells, kvCell{loc.minLabel, formatSpeed(minVal, speedUnit)})
	if m.Stats != nil && validMeasurementValue(m.Stats.StdDev) && (m.Stats.StdDev > 0 || m.Stats.Count > 1) {
		cells = append(cells, kvCell{loc.jitterLabel, formatSpeedDelta(m.Stats.StdDev, speedUnit)})
	} else if sampleCount > 1 {
		cells = append(cells, kvCell{loc.jitterLabel, "—"})
	}
	if m.Stats != nil && m.Stats.Total > 0 {
		cells = append(cells, kvCell{loc.dataLabel, formatBytesShort(m.Stats.Total)})
	}

	colW := (w - 28) / len(cells)
	for i, cell := range cells {
		cx := x + 14 + i*colW
		if i > 0 {
			c.rect(cx, footY+10, 1, 30, pal.rule)
		}
		padL := 0
		if i > 0 {
			padL = 12
		}
		c.textMidW(cx+padL, footY+7, 16, 11, weightMedium, cell.k, pal.muted)
		c.textMidW(cx+padL, footY+25, 19, 13, weightSemiBold, fitW(c.face, cell.v, 13, weightSemiBold, colW-padL-6), pal.ink)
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
