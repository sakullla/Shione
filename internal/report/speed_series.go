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

// drawSpeedSeriesCell renders the compact cell-embedded per-second heatmap bar
// timeseries inside matrix cell bounds (x, y, w, h) in logical points.
// All drawing primitives clip cleanly to the active render band.
func drawSpeedSeriesCell(c sheetCanvas, x, y, w, h int, m model.MetricView, opts Options) {
	if w <= 0 || h <= 0 {
		return
	}
	pal := c.pal
	lang := opts.effectiveLang()
	style := opts.effectiveStyle()

	// Non-success states render unified semantic cell fill + status label so
	// Avg / Max / Series tri-columns remain visually cohesive without fake bars.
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

	// Determine inner plot padding based on visual style.
	padX, padY := 3, 3
	switch style {
	case model.ReportStyleClassic:
		padX, padY = 1, 1
	case model.ReportStyleMinimal:
		padX, padY = 4, 4
	}
	if w <= padX*2+4 {
		padX = 1
	}
	if h <= padY*2+4 {
		padY = 1
	}
	px, py, pw, ph := x+padX, y+padY, w-2*padX, h-2*padY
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
		baseBg := pal.plotBg
		if style == model.ReportStyleClassic {
			baseBg = pal.surface
		}
		c.rect(x, y, w, h, baseBg)
		baseH := max(1, 2*s)
		c.rectPhys(px*s, (py+ph)*s-baseH, pw*s, baseH, pal.borderStrong)
		c.textCenterMidW(x, w, y, h-3, 11, weightMedium, "0", pal.subtle)
		return
	}

	// Edge Case 2: 0 or 1 sample with valid positive speed -> full-width smooth
	// color ribbon so legacy records or ultra-short tests never render empty cells.
	if len(vals) <= 1 {
		eff := avgVal
		if len(vals) == 1 && vals[0] > 0 {
			eff = vals[0]
		}
		hc := pal.speedHeatCell(eff)
		if style == model.ReportStyleClassic {
			c.rect(x, y, w, h, pal.surface)
			c.rectPhys(px*s, py*s, pw*s, ph*s, hc.bar)
			capH := max(1, int(math.Round(1.5*float64(s))))
			c.rectPhys(px*s, py*s, pw*s, min(ph*s, capH), hc.barTop)
		} else {
			backdrop := blendRGBA(pal.plotBg, hc.bg, 0.35)
			c.rect(x, y, w, h, backdrop)
			ribbonH := max(3*s, int(math.Round(float64(ph*s)*0.58)))
			ribbonY := (py+ph)*s - ribbonH
			c.rectPhys(px*s, ribbonY, pw*s, ribbonH, hc.bar)
			capH := max(1, int(math.Round(1.5*float64(s))))
			c.rectPhys(px*s, ribbonY, pw*s, min(ribbonH, capH), hc.barTop)
		}
		return
	}

	// Multi-sample heatmap bar chart (N >= 2).
	plotBg := pal.plotBg
	if style == model.ReportStyleClassic || style == model.ReportStyleMinimal {
		plotBg = pal.surface
	}
	c.rect(x, y, w, h, plotBg)

	bars := downsampleSpeedBars(vals, max(16, pw/2))
	n := len(bars)
	scaleMax := math.Max(samplePeak, avgVal)
	if scaleMax < 1e-6 {
		scaleMax = 1e-6
	}

	physX := px * s
	physW := pw * s
	physBot := (py + ph) * s
	physH := ph * s

	gapPx := 0
	if n <= 16 && physW/n >= 4*s {
		gapPx = s
	}
	capH := max(1, int(math.Round(1.5*float64(s))))
	zeroH := max(1, 2*s)

	for i, val := range bars {
		bx0 := physX + i*physW/n
		bx1 := physX + (i+1)*physW/n
		if gapPx > 0 && i < n-1 && bx1-bx0 > gapPx+1 {
			bx1 -= gapPx
		}
		bw := max(1, bx1-bx0)

		if val <= 0 {
			// Clear low-level baseline bar marking a zero-speed drop/stall.
			c.rectPhys(bx0, physBot-zeroH, bw, zeroH, pal.borderStrong)
			continue
		}

		ratio := val / scaleMax
		if ratio < 0 {
			ratio = 0
		} else if ratio > 1 {
			ratio = 1
		}
		// Guarantee any positive sample stays clearly visible (>= 14% height).
		hFrac := 0.14 + 0.86*ratio
		bh := max(2*s, int(math.Round(float64(physH)*hFrac)))
		if bh > physH {
			bh = physH
		}
		by := physBot - bh
		hc := pal.speedHeatCell(val)
		barCol := hc.bar
		topCol := hc.barTop
		if style == model.ReportStyleMinimal {
			barCol = blendRGBA(pal.surface, hc.bar, 0.78)
		}
		c.rectPhys(bx0, by, bw, bh, barCol)
		c.rectPhys(bx0, by, bw, min(bh, capH), topCol)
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
