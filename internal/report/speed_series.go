package report

import (
	"fmt"
	"image/color"
	"math"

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
// Stats.Peak (>0) -> Stats.Max (>0) -> max(Samples) (>0) -> Value.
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
	samplePeak := 0.0
	for _, s := range m.Samples {
		if !math.IsNaN(s.Value) && !math.IsInf(s.Value, 0) && s.Value > samplePeak {
			samplePeak = s.Value
		}
	}
	if samplePeak > 0 {
		return samplePeak, true
	}
	if m.HasValue && !math.IsNaN(m.Value) && !math.IsInf(m.Value, 0) {
		if m.Value < 0 {
			return 0, true
		}
		return m.Value, true
	}
	if len(m.Samples) > 0 {
		return 0, true
	}
	return 0, false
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

// drawSpeedSeriesCell renders the seamless full-bleed per-second speed area
// waveform inside matrix cell bounds (x, y, w, h) in logical points.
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

	// Non-success states render unified semantic cell fill + status label so
	// Avg / Max / Series tri-columns remain visually cohesive without fake curves.
	if m.Status != model.StatusSuccess {
		bg, _, fg := pal.metricBadge(m)
		if style == model.ReportStyleMinimal {
			bg = blendRGBA(pal.surface, bg, 0.45)
		}
		c.rect(x, y, w, h, bg)
		lbl := StatusLabelLang(m.Status, lang)
		c.textCenterMidW(x, w, y, h, 12, weightSemiBold, fitW(c.face, lbl, 12, weightSemiBold, w-8), fg)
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

	// Edge Case 1: All-zero speed (0 avg and all 0 samples) -> quiet zero baseline.
	if avgVal <= 0 && samplePeak <= 0 {
		baseBg := pal.surface
		if style == model.ReportStyleModern {
			baseBg = pal.plotBg
		}
		c.rect(x, y, w, h, baseBg)
		baseH := max(1, 2*s)
		c.rectPhys(x*s, (y+h)*s-baseH, w*s, baseH, pal.borderStrong)
		c.textCenterMidW(x, w, y, h-2, 11, weightMedium, "0", pal.subtle)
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

	// Softly harmonize cell backdrop with the row's average speed tier so the
	// waveform flows seamlessly beside Avg/Max heatmap cells without stark boxes.
	effAvg := avgVal
	if effAvg <= 0 {
		effAvg = samplePeak
	}
	avgHC := pal.speedHeatCell(effAvg)
	cellBg := pal.surface
	switch style {
	case model.ReportStyleModern:
		if pal.grading.tintCells {
			cellBg = blendRGBA(pal.surface, avgHC.bg, 0.42)
		} else {
			cellBg = pal.plotBg
		}
	case model.ReportStyleClassic:
		if pal.grading.tintCells {
			cellBg = blendRGBA(pal.surface, avgHC.bg, 0.50)
		}
	}
	c.rect(x, y, w, h, cellBg)

	if c.img == nil {
		return
	}
	b := c.img.Bounds()
	physX := x * s
	physW := w * s
	physTop := (y + 3) * s
	physBot := (y + h) * s
	if physBot <= b.Min.Y || y*s >= b.Max.Y || physW <= 0 || physBot <= physTop {
		return
	}
	physH := physBot - physTop

	topAlpha, botAlpha := 0.56, 0.20
	switch style {
	case model.ReportStyleClassic:
		topAlpha, botAlpha = 0.72, 0.42
	case model.ReportStyleMinimal:
		topAlpha, botAlpha = 0.36, 0.10
	}
	if pal.dark {
		topAlpha = math.Min(0.82, topAlpha+0.10)
		botAlpha = math.Min(0.50, botAlpha+0.08)
	}

	strokeW := 1.6 * float64(s)
	zeroH := max(1, 2*s)

	// Build curve samples: 0/1-sample degrades to a constant proportional horizon.
	var curve []float64
	if len(vals) <= 1 {
		eff := effAvg
		if len(vals) == 1 && vals[0] > 0 {
			eff = vals[0]
		}
		curve = []float64{eff, eff}
	} else {
		curve = downsampleSpeedBars(vals, max(16, w/2))
	}
	n := len(curve)
	denom := float64(max(1, physW-1))

	x0 := max(physX, b.Min.X)
	x1 := min(physX+physW, b.Max.X)
	yMin := max(y*s, b.Min.Y)
	yMax := min(physBot, b.Max.Y)
	if x1 <= x0 || yMax <= yMin {
		return
	}

	sampleAt := func(gx int) (val, yTopF float64) {
		u := float64(gx-physX) / denom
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

	for gx := x0; gx < x1; gx++ {
		val, yTopF := sampleAt(gx)

		if val <= 1e-6 {
			// Clean muted baseline tick marking a zero-speed drop/stall.
			zy0 := max(physBot-zeroH, yMin)
			for gy := zy0; gy < yMax; gy++ {
				o := c.img.PixOffset(gx, gy)
				c.img.Pix[o] = pal.borderStrong.R
				c.img.Pix[o+1] = pal.borderStrong.G
				c.img.Pix[o+2] = pal.borderStrong.B
				c.img.Pix[o+3] = 255
			}
			continue
		}

		// Compensate vertical stroke thickness by local curve slope so steep
		// drops and sharp spikes maintain uniform anti-aliased line weight.
		_, yPrev := sampleAt(max(physX, gx-1))
		_, yNext := sampleAt(min(physX+physW-1, gx+1))
		slope := math.Abs(yNext-yPrev) * 0.5
		localStrokeW := strokeW * math.Min(4.5, math.Hypot(1.0, slope))

		hc := pal.speedHeatCell(val)
		ridgeCol := hc.barTop
		if pal.dark {
			ridgeCol = blendRGBA(hc.bar, hc.barTop, 0.72)
		}

		// Start slightly above yTopF for crisp anti-aliased top ridge coverage.
		startY := max(yMin, int(math.Floor(yTopF))-1)
		span := math.Max(1.0, float64(physBot)-yTopF)
		for gy := startY; gy < yMax; gy++ {
			py := float64(gy) + 0.5
			// Signed distance below the top edge (>0 inside fill).
			dist := py - yTopF
			if dist <= -0.75 {
				continue
			}

			// Compute vertical gradient fill color inside the wave.
			depth := math.Max(0, math.Min(1, dist/span))
			fillAlpha := topAlpha*(1-depth) + botAlpha*depth
			col := blendRGBA(cellBg, hc.bar, fillAlpha)

			// Overlay crisp anti-aliased ridge stroke along the top edge.
			if dist < localStrokeW+0.75 {
				covTop := math.Max(0, math.Min(1, dist+0.5))
				covBot := math.Max(0, math.Min(1, (localStrokeW+0.5)-dist))
				ridgeCov := math.Min(covTop, covBot)
				if dist < 0.5 {
					// Above fill area: blend ridge directly over cellBg.
					col = blendRGBA(cellBg, ridgeCol, ridgeCov)
				} else if ridgeCov > 0 {
					col = blendRGBA(col, ridgeCol, ridgeCov)
				}
			}

			o := c.img.PixOffset(gx, gy)
			c.img.Pix[o] = col.R
			c.img.Pix[o+1] = col.G
			c.img.Pix[o+2] = col.B
			c.img.Pix[o+3] = 255
		}
	}
}

// drawSingleNodeHeatmapBars renders translucent per-second heatmap bars inside
// the single-node speed panel plot area so the trend spline overlays them cleanly.
func drawSingleNodeHeatmapBars(c sheetCanvas, innerX, innerY, innerW, innerH int, vals []float64, yCeil float64, style string) {
	if len(vals) == 0 || innerW <= 0 || innerH <= 0 || yCeil <= 0 {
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

	barAlpha := 0.44
	switch style {
	case model.ReportStyleClassic:
		barAlpha = 0.68
	case model.ReportStyleMinimal:
		barAlpha = 0.28
	}
	if pal.dark {
		barAlpha = math.Min(0.76, barAlpha+0.08)
	}

	gapPx := 0
	if n <= 24 && physW/n >= 5*s {
		gapPx = 2 * s
	} else if n <= 40 && physW/n >= 3*s {
		gapPx = s
	}
	capH := max(1, int(math.Round(1.5*float64(s))))
	zeroH := max(1, 2*s)

	for i, val := range bars {
		bx0 := physX + i*physW/n
		bx1 := physX + (i+1)*physW/n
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
		fillCol := blendRGBA(pal.plotBg, hc.bar, barAlpha)
		topCol := blendRGBA(pal.plotBg, hc.barTop, math.Min(1.0, barAlpha+0.28))
		c.rectPhys(bx0, by, bw, bh, fillCol)
		c.rectPhys(bx0, by, bw, min(bh, capH), topCol)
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
