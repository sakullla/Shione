package report

import (
	"fmt"
	"image/color"
	"math"
	"time"

	"github.com/tideecho/tideecho/internal/model"
)

// speedDisplayValue converts an internal Mbps measurement value into the
// requested display unit ("MB/s" or "Mbps") using the canonical 1 MB/s = 8 Mbps
// conversion. Invalid or negative values clamp safely to 0.
func speedDisplayValue(mbps float64, unit string) float64 {
	if math.IsNaN(mbps) || math.IsInf(mbps, 0) || mbps <= 0 {
		return 0
	}
	if model.NormalizeSpeedUnit(unit) == model.SpeedUnitMBs {
		return mbps / 8.0
	}
	return mbps
}

// formatSpeedParts returns the formatted numeric value and canonical unit label
// for a bandwidth measurement stored in Mbps.
func formatSpeedParts(mbps float64, unit string) (numStr, unitLabel string) {
	u := model.NormalizeSpeedUnit(unit)
	v := speedDisplayValue(mbps, u)
	if u == model.SpeedUnitMBs {
		if v >= 1000 {
			return fmt.Sprintf("%.0f", v), u
		}
		return fmt.Sprintf("%.2f", v), u
	}
	if v >= 100 {
		return fmt.Sprintf("%.1f", v), u
	}
	return fmt.Sprintf("%.2f", v), u
}

// formatSpeed formats a bandwidth value stored in Mbps into the requested
// display unit (e.g. "129.06 MB/s" or "486.2 Mbps").
func formatSpeed(mbps float64, unit string) string {
	num, u := formatSpeedParts(mbps, unit)
	return num + " " + u
}

// formatSpeedDelta formats a speed jitter/stddev value stored in Mbps into the
// requested display unit with a leading ± sign.
func formatSpeedDelta(mbps float64, unit string) string {
	u := model.NormalizeSpeedUnit(unit)
	v := speedDisplayValue(mbps, u)
	if u == model.SpeedUnitMBs {
		if v >= 100 {
			return fmt.Sprintf("±%.1f %s", v, u)
		}
		return fmt.Sprintf("±%.2f %s", v, u)
	}
	return fmt.Sprintf("±%.1f %s", v, u)
}

// formatLatencyCompact formats a millisecond latency cleanly without noisy
// trailing ".00" zeros (e.g. "32 ms", "32.4 ms").
func formatLatencyCompact(ms float64) string {
	if math.IsNaN(ms) || math.IsInf(ms, 0) || ms < 0 {
		return "0 ms"
	}
	r := math.Round(ms*10.0) / 10.0
	if math.Abs(r-math.Round(r)) < 0.05 {
		return fmt.Sprintf("%.0f ms", math.Round(r))
	}
	return fmt.Sprintf("%.1f ms", r)
}

// extractPeakSpeedMbps extracts the peak bandwidth speed (in Mbps) for a
// successful bandwidth measurement following priority:
// Stats.Peak (>0) -> Stats.Max (>0) -> maximum valid sample (including zero).
// An aggregate mean alone is not evidence of a sampled peak.
func extractPeakSpeedMbps(m model.MetricView) (float64, bool) {
	if m.Status != model.StatusSuccess {
		return 0, false
	}
	if m.Stats != nil {
		if !math.IsNaN(m.Stats.Peak) && !math.IsInf(m.Stats.Peak, 0) && m.Stats.Peak > 0 {
			return m.Stats.Peak, true
		}
		if !math.IsNaN(m.Stats.Max) && !math.IsInf(m.Stats.Max, 0) && m.Stats.Max > 0 {
			return m.Stats.Max, true
		}
	}
	var peak float64
	// A recorded all-zero sample set can outlive its raw observations.
	sampled := m.Stats != nil && m.Stats.Count > 0 && m.Stats.Peak == 0 && m.Stats.Max == 0
	for _, s := range m.Samples {
		if validMeasurementValue(s.Value) {
			sampled = true
			peak = max(peak, s.Value)
		}
	}
	return peak, sampled
}

func validMeasurementValue(v float64) bool {
	return v >= 0 && !math.IsNaN(v) && !math.IsInf(v, 0)
}

func validSamples(samples []model.Sample) int {
	n := 0
	for _, s := range samples {
		if validMeasurementValue(s.Value) {
			n++
		}
	}
	return n
}

// maxSampleGap is the longest distance between two adjacent one-second speed
// samples that still counts as continuous. The final window is stamped when the
// transfer actually stops, usually a little past the full second, while one
// missing sample leaves a gap of at least two seconds.
const maxSampleGap = 1500 * time.Millisecond

// Native speed samples end at one-second intervals (the final interval may be
// slightly shorter or longer). Older workers sometimes omit offsets entirely.
func sparseTrace(samples []model.Sample) bool {
	if len(samples) < 2 {
		return true
	}
	for i, s := range samples {
		if !validMeasurementValue(s.Value) {
			return true
		}
		if i > 0 {
			delta := s.Offset - samples[i-1].Offset
			if delta > maxSampleGap || delta < 0 {
				return true
			}
		}
	}
	return false
}

// Sparse or invalid series keep their time gaps. No bars are stretched into
// the gap, nor are extra values allocated based on an untrusted offset.
func drawSparseTrace(c sheetCanvas, samples []model.Sample, x, width int, yAt func(float64) float64) {
	if len(samples) == 0 {
		return
	}
	var lastX, lastY float64
	var connected bool
	end := samples[len(samples)-1].Offset
	for i, s := range samples {
		if !validMeasurementValue(s.Value) {
			connected = false
			continue
		}
		f := (float64(i) + 0.5) / float64(len(samples))
		if end > 0 {
			f = min(1, max(0, float64(s.Offset)/float64(end)))
		}
		px := float64(x+3) + f*float64(max(0, width-6))
		py := yAt(s.Value)
		col := c.pal.speedHeatCell(s.Value).barTop
		if connected && s.Offset-samples[i-1].Offset <= maxSampleGap && px > lastX {
			c.lineSegment(lastX, lastY, px, py, 1.6, col, 0.95)
		}
		c.circle(px, py, 2.4, col)
		lastX, lastY, connected = px, py, true
	}
}

// sanitizeSpeedSamples extracts finite, non-negative Mbps values from Samples.
func sanitizeSpeedSamples(samples []model.Sample) []float64 {
	if len(samples) == 0 {
		return nil
	}
	out := make([]float64, len(samples))
	for i, s := range samples {
		if !math.IsNaN(s.Value) && !math.IsInf(s.Value, 0) && s.Value > 0 {
			out[i] = s.Value
		}
	}
	return out
}

// downsampleSpeedBars aggregates very long series into at most maxBars buckets
// using bucket averages while preserving zero-only drop intervals.
func downsampleSpeedBars(vals []float64, maxBars int) []float64 {
	if len(vals) <= maxBars || maxBars <= 0 {
		return vals
	}
	out := make([]float64, maxBars)
	n := len(vals)
	for i := 0; i < maxBars; i++ {
		start := i * n / maxBars
		end := (i + 1) * n / maxBars
		if end <= start {
			end = start + 1
		}
		if end > n {
			end = n
		}
		sum := 0.0
		for j := start; j < end; j++ {
			sum += vals[j]
		}
		out[i] = sum / float64(end-start)
	}
	return out
}

// speedSeriesHeightFrac maps a positive speed sample against refMax onto a
// compressed perceptual height fraction in [0.14, 0.90] so slow vs fast nodes
// are immediately distinguishable across rows while intra-node fluctuations
// remain crisp and readable.
func speedSeriesHeightFrac(val, refMax float64) float64 {
	if val <= 0 || refMax <= 0 {
		return 0
	}
	ratio := val / refMax
	if ratio > 1 {
		ratio = 1
	}
	return 0.14 + 0.76*math.Pow(ratio, 0.48)
}

const (
	// singleNodeSplineWidth is the canonical anti-aliased trend spline thickness
	// for the single-node speed panel.
	singleNodeSplineWidth = 2.2
)

// drawSingleNodeSpeedPeakDot renders the 3-layer soft peak halo marker
// (r=5.2 @ 0.18 + surface ring r=3.6 + crisp core r=2.4) clipped cleanly to
// the active render band.
func drawSingleNodeSpeedPeakDot(c sheetCanvas, px, py float64, col color.RGBA) {
	c.circleAlpha(px, py, 5.2, col, 0.18)
	c.circle(px, py, 3.6, c.pal.surface)
	c.circle(px, py, 2.4, col)
}

// drawSpeedSeriesCell renders the per-second speed sparkline waveform inside
// matrix cell bounds (x, y, w, h) in logical points. In modern and minimal
// styles the waveform sits inside a softly recessed inset rounded plot frame
// (padX=5, padY=4, r=5) with a quiet dotted mid-height guide, subtle vertical
// gradient fill, crisp 1.75pt anti-aliased top ridge, and peak dot; classic
// keeps a full-bleed high-density fill.
// colScaleMax is the column-wide peak speed (Mbps) so heights are comparable
// across rows; when <= 0 it falls back to the node's own peak.
// All drawing primitives clip cleanly to the active render band.
func drawSpeedSeriesCell(c sheetCanvas, x, y, w, h int, m model.MetricView, colScaleMax float64, opts Options) {
	if w <= 0 || h <= 0 {
		return
	}
	pal := c.pal
	lang := opts.effectiveLang()
	style := opts.effectiveStyle()

	// Non-success states render unified semantic styling so Avg / Max / Series
	// tri-columns remain visually cohesive without fake curves.
	if m.Status != model.StatusSuccess {
		bg, border, fg := pal.metricBadge(m)
		lbl := StatusLabelLang(m.Status, lang)
		switch style {
		case model.ReportStyleClassic:
			c.rect(x, y, w, h, bg)
			c.textCenterMidW(x, w, y, h, 12, weightSemiBold, fitW(c.face, lbl, 12, weightSemiBold, w-8), fg)
		case model.ReportStyleMinimal:
			c.textCenterMidW(x, w, y, h, 11, weightMedium, fitW(c.face, lbl, 11, weightMedium, w-8), fg)
		default: // modern: inset soft rounded pill
			if w > 16 && h > 16 {
				px, py, pw, ph := x+4, y+4, w-8, h-8
				c.roundRectBorder(px, py, pw, ph, 5, bg, border)
				c.textCenterMidW(px, pw, py, ph, 11, weightSemiBold, fitW(c.face, lbl, 11, weightSemiBold, pw-8), fg)
			} else {
				c.rect(x, y, w, h, bg)
				c.textCenterMidW(x, w, y, h, 11, weightSemiBold, fitW(c.face, lbl, 11, weightSemiBold, w-8), fg)
			}
		}
		return
	}

	if validSamples(m.Samples) == 0 {
		label := "无采样"
		if isEnglish(lang) {
			label = "No samples"
		}
		c.textCenterMidW(x, w, y, h, 11, weightMedium, fitW(c.face, label, 11, weightMedium, w-8), pal.subtle)
		return
	}
	s := c.s()
	vals := sanitizeSpeedSamples(m.Samples)
	samplePeak := 0.0
	for _, v := range vals {
		if v > samplePeak {
			samplePeak = v
		}
	}
	avgVal := 0.0
	if m.HasValue && !math.IsNaN(m.Value) && !math.IsInf(m.Value, 0) && m.Value > 0 {
		avgVal = m.Value
	}

	useInsetFrame := style != model.ReportStyleClassic && w >= 24 && h >= 16

	// Edge Case 1: All-zero speed (0 avg and all 0 samples) -> quiet zero baseline.
	if !sparseTrace(m.Samples) && avgVal <= 0 && samplePeak <= 0 {
		if useInsetFrame {
			const padX, padY, frameR = 5, 4, 5
			fx, fy, fw, fh := x+padX, y+padY, w-2*padX, h-2*padY
			c.roundRectBorder(fx, fy, fw, fh, frameR, pal.plotBg, pal.rule)
			baseH := max(1, s)
			c.rectPhys((fx+4)*s, (fy+fh-2)*s-baseH, max(1, (fw-8)*s), baseH, pal.borderStrong)
			c.textCenterMidW(fx, fw, fy, fh-2, 11, weightMedium, "0", pal.subtle)
		} else {
			c.rect(x, y, w, h, pal.surface)
			baseH := max(1, 2*s)
			c.rectPhys(x*s, (y+h)*s-baseH, w*s, baseH, pal.borderStrong)
			c.textCenterMidW(x, w, y, h-2, 11, weightMedium, "0", pal.subtle)
		}
		return
	}

	// Column-relative scale with sensible floor (40 Mbps = 5 MB/s) so slow-only
	// sheets still look proportional while fast-vs-slow rows clearly separate.
	refMax := math.Max(samplePeak, avgVal)
	if colScaleMax > refMax {
		refMax = colScaleMax
	}
	if colScaleMax > 0 && refMax < 40.0 {
		refMax = 40.0
	}
	if refMax < 1e-6 {
		refMax = 1e-6
	}

	if sparseTrace(m.Samples) {
		drawSparseTrace(c, m.Samples, x+4, w-8, func(v float64) float64 {
			return float64(y+h-6) - speedSeriesHeightFrac(v, refMax)*float64(h-12)
		})
		return
	}
	effAvg := avgVal
	if effAvg <= 0 {
		effAvg = samplePeak
	}
	avgHC := pal.speedHeatCell(effAvg)

	var innerPhysX, innerPhysY, innerPhysW, innerPhysH, innerPhysR int
	var physTop, physBot int

	if useInsetFrame {
		const padX, padY, frameR = 5, 4, 5
		fx, fy, fw, fh := x+padX, y+padY, w-2*padX, h-2*padY
		frameBg := pal.plotBg
		frameBorder := pal.rule
		if style == model.ReportStyleModern {
			if pal.grading.tintCells {
				frameBg = blendRGBA(pal.surface, avgHC.bg, 0.16)
			}
			frameBorder = blendRGBA(frameBg, pal.border, 0.65)
		}
		c.roundRectBorder(fx, fy, fw, fh, frameR, frameBg, frameBorder)
		innerPhysX = (fx + 1) * s
		innerPhysY = (fy + 1) * s
		innerPhysW = (fw - 2) * s
		innerPhysH = (fh - 2) * s
		innerPhysR = max(0, (frameR-1)*s)
		physTop = innerPhysY + max(1, 2*s)
		physBot = innerPhysY + innerPhysH
	} else {
		cellBg := pal.surface
		if pal.grading.tintCells {
			cellBg = blendRGBA(pal.surface, avgHC.bg, 0.50)
		}
		c.rect(x, y, w, h, cellBg)
		innerPhysX = x * s
		innerPhysY = y * s
		innerPhysW = w * s
		innerPhysH = h * s
		innerPhysR = 0
		physTop = (y + 3) * s
		physBot = (y + h) * s
	}

	if c.img == nil || innerPhysW <= 0 || physBot <= physTop {
		return
	}
	b := c.img.Bounds()
	if physBot <= b.Min.Y || innerPhysY >= b.Max.Y {
		return
	}

	// Subtle dotted mid-height guide inside inset plot frames (modern & minimal).
	if useInsetFrame {
		midY := innerPhysY + innerPhysH/2
		if midY >= b.Min.Y && midY < b.Max.Y {
			dashOn := max(1, 2*s)
			dashPeriod := max(2, 5*s)
			gx0 := max(innerPhysX+max(s, innerPhysR/2), b.Min.X)
			gx1 := min(innerPhysX+innerPhysW-max(s, innerPhysR/2), b.Max.X)
			for gx := gx0; gx < gx1; gx++ {
				if (gx-innerPhysX)%dashPeriod < dashOn {
					blendPixel(c.img, gx, midY, pal.border, 0.30)
				}
			}
		}
	}

	physH := physBot - physTop

	topAlpha, botAlpha := 0.32, 0.03
	switch style {
	case model.ReportStyleClassic:
		topAlpha, botAlpha = 0.62, 0.28
	case model.ReportStyleMinimal:
		topAlpha, botAlpha = 0.24, 0.02
	}
	if pal.dark {
		topAlpha = math.Min(0.75, topAlpha+0.08)
		botAlpha = math.Min(0.36, botAlpha+0.04)
	}

	strokeW := 1.75 * float64(s)
	zeroH := max(1, 2*s)

	curve := downsampleSpeedBars(vals, max(16, w/2))
	n := len(curve)
	denom := float64(max(1, innerPhysW-1))

	x0 := max(innerPhysX, b.Min.X)
	x1 := min(innerPhysX+innerPhysW, b.Max.X)
	yMin := max(innerPhysY, b.Min.Y)
	yMax := min(physBot, b.Max.Y)
	if x1 <= x0 || yMax <= yMin {
		return
	}

	sampleAt := func(gx int) (val, yTopF float64) {
		u := float64(gx-innerPhysX) / denom
		if u < 0 {
			u = 0
		} else if u > 1 {
			u = 1
		}
		f := u * float64(n-1)
		i0 := int(math.Floor(f))
		if i0 < 0 {
			i0 = 0
		}
		if i0 >= n-1 {
			i0 = n - 2
		}
		i1 := i0 + 1
		frac := f - float64(i0)
		v0, v1 := curve[i0], curve[i1]
		if v0 <= 0 || v1 <= 0 {
			val = v0*(1-frac) + v1*frac
		} else {
			t := frac * frac * (3.0 - 2.0*frac)
			val = v0*(1-t) + v1*t
		}
		if val <= 1e-6 {
			return 0, float64(physBot)
		}
		hFrac := speedSeriesHeightFrac(val, refMax)
		yTopF = float64(physBot) - float64(physH)*hFrac
		if yTopF < float64(physTop) {
			yTopF = float64(physTop)
		}
		return val, yTopF
	}

	frameCoverAt := func(px, py int) float64 {
		if innerPhysR <= 0 {
			return 1.0
		}
		if d, inCorner := cornerDist(px, py, innerPhysX, innerPhysY, innerPhysW, innerPhysH, innerPhysR); inCorner {
			return math.Max(0, math.Min(1, float64(innerPhysR)-d+0.5))
		}
		return 1.0
	}

	for gx := x0; gx < x1; gx++ {
		val, yTopF := sampleAt(gx)

		if val <= 1e-6 {
			// Clean muted baseline tick marking a zero-speed drop/stall.
			zy0 := max(physBot-zeroH, yMin)
			for gy := zy0; gy < yMax; gy++ {
				fc := frameCoverAt(gx, gy)
				if fc > 0 {
					blendPixel(c.img, gx, gy, pal.borderStrong, fc)
				}
			}
			continue
		}

		// Compensate vertical stroke thickness by local curve slope so steep
		// drops and sharp spikes maintain uniform anti-aliased line weight.
		_, yPrev := sampleAt(max(innerPhysX, gx-1))
		_, yNext := sampleAt(min(innerPhysX+innerPhysW-1, gx+1))
		slope := math.Abs(yNext-yPrev) * 0.5
		localStrokeW := strokeW * math.Min(4.5, math.Hypot(1.0, slope))

		hc := pal.speedHeatCell(val)
		ridgeCol := hc.barTop

		// Start slightly above yTopF for crisp anti-aliased top ridge coverage.
		startY := max(yMin, int(math.Floor(yTopF))-1)
		span := math.Max(1.0, float64(physBot)-yTopF)
		for gy := startY; gy < yMax; gy++ {
			fc := frameCoverAt(gx, gy)
			if fc <= 0 {
				continue
			}
			py := float64(gy) + 0.5
			dist := py - yTopF
			if dist <= -0.75 {
				continue
			}

			// Translucent vertical gradient fill below the ridge top edge.
			if dist >= 0.5 {
				depth := math.Max(0, math.Min(1, dist/span))
				fillAlpha := topAlpha*(1-depth) + botAlpha*depth
				if fillAlpha > 0 {
					blendPixel(c.img, gx, gy, hc.bar, fillAlpha*fc)
				}
			}

			// Crisp 1.75pt anti-aliased top ridge stroke along the upper contour.
			if dist < localStrokeW+0.75 {
				covTop := math.Max(0, math.Min(1, dist+0.5))
				covBot := math.Max(0, math.Min(1, (localStrokeW+0.5)-dist))
				ridgeCov := math.Min(covTop, covBot)
				if ridgeCov > 0 {
					blendPixel(c.img, gx, gy, ridgeCol, ridgeCov*fc)
				}
			}
		}
	}

	// Subtle peak dot (r=1.8) computed over full curve range for band invariance.
	if len(vals) >= 2 && samplePeak > 0 {
		peakVal := 0.0
		peakGX := innerPhysX
		peakY := float64(physBot)
		for gx := innerPhysX; gx < innerPhysX+innerPhysW; gx++ {
			v, yt := sampleAt(gx)
			if v > peakVal {
				peakVal = v
				peakGX = gx
				peakY = yt
			}
		}
		if peakVal > 0 {
			pHC := pal.speedHeatCell(peakVal)
			pxLog := (float64(peakGX) + 0.5) / float64(s)
			pyLog := (peakY + 0.5*strokeW) / float64(s)
			minXLog := float64(innerPhysX)/float64(s) + 2.2
			maxXLog := float64(innerPhysX+innerPhysW)/float64(s) - 2.2
			minYLog := float64(innerPhysY)/float64(s) + 2.2
			maxYLog := float64(physBot)/float64(s) - 2.2
			if minXLog <= maxXLog {
				pxLog = math.Max(minXLog, math.Min(maxXLog, pxLog))
			}
			if minYLog <= maxYLog {
				pyLog = math.Max(minYLog, math.Min(maxYLog, pyLog))
			}
			c.circle(pxLog, pyLog, 1.8, pHC.barTop)
		}
	}
}

// drawSingleNodeHeatmapBars renders rounded-top (r=2), softly faded per-second
// heatmap bars inside the single-node speed panel plot area so the trend spline
// overlays them cleanly. All drawing clips cleanly to the active render band.
func drawSingleNodeHeatmapBars(c sheetCanvas, innerX, innerY, innerW, innerH int, vals []float64, samples []model.Sample, yCeil float64, style string) {
	if c.img == nil || len(vals) == 0 || innerW <= 0 || innerH <= 0 || yCeil <= 0 {
		return
	}
	pal := c.pal
	s := c.s()
	bars := downsampleSpeedBars(vals, max(24, innerW/3))
	n := len(bars)

	physX := innerX * s
	physW := innerW * s
	physBot := (innerY + innerH) * s
	physH := (innerH - 2) * s
	b := c.img.Bounds()
	if physBot <= b.Min.Y || innerY*s >= b.Max.Y {
		return
	}

	topA, botA := 0.26, 0.06
	switch style {
	case model.ReportStyleClassic:
		topA, botA = 0.52, 0.24
	case model.ReportStyleMinimal:
		topA, botA = 0.15, 0.03
	}
	if pal.dark {
		topA = math.Min(0.66, topA+0.08)
		botA = math.Min(0.32, botA+0.04)
	}
	capA := math.Min(0.92, topA+0.36)

	gapPx := 0
	if n <= 24 && physW/n >= 5*s {
		gapPx = 2 * s
	} else if n <= 40 && physW/n >= 3*s {
		gapPx = s
	}
	capH := max(1, int(math.Round(1.5*float64(s))))
	zeroH := max(1, 2*s)

	// Each offset denotes the end of its own measurement window. Keep
	// downsampled groups aligned with the last observation in each group.
	edge := func(i int) int {
		if i == 0 {
			return physX
		}
		if len(samples) == len(vals) && samples[len(samples)-1].Offset > 0 {
			j := i*len(samples)/n - 1
			frac := float64(samples[j].Offset) / float64(samples[len(samples)-1].Offset)
			return physX + int(math.Round(float64(physW)*min(1, max(0, frac))))
		}
		return physX + i*physW/n
	}
	for i, val := range bars {
		bx0, bx1 := edge(i), edge(i+1)
		if bx1 <= bx0 {
			continue
		}
		if gapPx > 0 && bx1-bx0 > gapPx+2 {
			half := gapPx / 2
			bx0 += half
			bx1 -= gapPx - half
		}
		bw := max(1, bx1-bx0)
		if val <= 0 {
			c.rectPhys(bx0, physBot-zeroH, bw, zeroH, blendRGBA(pal.plotBg, pal.borderStrong, 0.7))
			continue
		}
		clamped := math.Max(0, math.Min(yCeil, val))
		bh := max(2*s, int(math.Round(float64(physH)*clamped/yCeil)))
		if bh > physH {
			bh = physH
		}
		by := physBot - bh
		hc := pal.speedHeatCell(val)
		rr := min(2*s, bw/2, bh/2)

		y0 := max(by, b.Min.Y)
		y1 := min(physBot, b.Max.Y)
		x0 := max(bx0, b.Min.X)
		x1 := min(bx0+bw, b.Max.X)
		if x0 >= x1 || y0 >= y1 {
			continue
		}

		span := float64(max(1, bh-1))
		for py := y0; py < y1; py++ {
			frac := math.Max(0, math.Min(1, float64(py-by)/span))
			inCap := (py - by) < capH
			var col color.RGBA
			var a float64
			if inCap {
				col = hc.barTop
				a = capA
			} else {
				col = hc.bar
				a = topA*(1-frac) + botA*frac
			}
			for px := x0; px < x1; px++ {
				cover := 1.0
				if rr > 0 && py < by+rr {
					var cx, cy float64
					inCorner := false
					if px < bx0+rr {
						cx, cy, inCorner = float64(bx0+rr), float64(by+rr), true
					} else if px >= bx0+bw-rr {
						cx, cy, inCorner = float64(bx0+bw-rr), float64(by+rr), true
					}
					if inCorner {
						dx, dy := float64(px)+0.5-cx, float64(py)+0.5-cy
						cover = math.Max(0, math.Min(1, float64(rr)-math.Hypot(dx, dy)+0.5))
					}
				}
				if cover > 0 {
					blendPixel(c.img, px, py, col, a*cover)
				}
			}
		}
	}
}

// formatTrafficBytes formats total task traffic bytes for the 2-line metadata footer.
func formatTrafficBytes(bytes int64) string {
	if bytes <= 0 {
		return ""
	}
	b := float64(bytes)
	switch {
	case b >= 1e9:
		return fmt.Sprintf("%.2f GB", b/1e9)
	case b >= 100e6:
		return fmt.Sprintf("%.1f MB", b/1e6)
	case b >= 1e6:
		return fmt.Sprintf("%.1f MB", b/1e6)
	case b >= 1e3:
		return fmt.Sprintf("%.1f KB", b/1e3)
	default:
		return fmt.Sprintf("%d B", bytes)
	}
}

// formatElapsedShort formats elapsed task duration in seconds for the footer.
func formatElapsedShort(sec float64) string {
	if math.IsNaN(sec) || math.IsInf(sec, 0) || sec < 0 {
		sec = 0
	}
	if sec < 60 {
		r := math.Round(sec*10.0) / 10.0
		if math.Abs(r-math.Round(r)) < 0.05 {
			return fmt.Sprintf("%.0fs", math.Round(r))
		}
		return fmt.Sprintf("%.1fs", r)
	}
	total := int(math.Round(sec))
	mins := total / 60
	rem := total % 60
	if mins >= 60 {
		hrs := mins / 60
		mins = mins % 60
		return fmt.Sprintf("%dh%dm%ds", hrs, mins, rem)
	}
	if rem == 0 {
		return fmt.Sprintf("%dm", mins)
	}
	return fmt.Sprintf("%dm%ds", mins, rem)
}

// hGradColor interpolates horizontally across accent -> accent2 -> accent3.
func hGradColor(pal reportPalette, frac float64) color.RGBA {
	if frac <= 0 {
		return pal.accent
	}
	if frac >= 1 {
		return pal.accent3
	}
	if frac < 0.5 {
		return blendRGBA(pal.accent, pal.accent2, frac*2.0)
	}
	return blendRGBA(pal.accent2, pal.accent3, (frac-0.5)*2.0)
}
