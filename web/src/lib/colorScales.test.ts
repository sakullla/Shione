import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  DEFAULT_LATENCY_THRESHOLDS_7,
  DEFAULT_SPEED_THRESHOLDS_7,
  REPORT_COLOR_PRESETS,
  REPORT_LATENCY_COLORS,
  REPORT_SCALE_TIERS,
  REPORT_SPEED_COLORS,
  REPORT_STYLES,
  REPORT_THEMES,
  defaultLatencyThresholds,
  defaultSpeedThresholds,
  getLatencyCell,
  getLossCell,
  getRateTone,
  getSpeedCell,
  hexToRGBA,
  latencyBucket,
  lossBucket,
  mergeReportPreferences,
  rateBucket,
  resolveColorScales,
  resolveWebColorConfig,
  rgbaToOKLCH,
  speedBucket,
  wcagContrastRatio,
  type ColorScaleSpec,
  type HeatCell,
} from "./colorScales.ts";

interface ReferenceVector {
  name: string;
  spec: ColorScaleSpec;
  sampleLatencyMs: number;
  wantLatencyBucket: number;
  wantLatencyCell: HeatCell;
  sampleSpeedMbps: number;
  wantSpeedBucket: number;
  wantSpeedCell: HeatCell;
  sampleLossPct: number;
  wantLossBucket: number;
  wantLossCell: HeatCell;
  sampleRatePct: number;
  wantRateBucket: number;
  wantRateTone: string;
}

// Frozen golden reference vectors identical to Go internal/report/color_scales_test.go
// ColorScaleReferenceVectors() — guarantees 1:1 RGB parity between Go and Web.
const GO_REFERENCE_VECTORS: readonly ReferenceVector[] = [
  {
    name: "light_modern_default_7",
    spec: {
      theme: "light",
      style: "modern",
      preset: "default",
      scaleTiers: 7,
    },
    sampleLatencyMs: 25,
    wantLatencyBucket: 0,
    wantLatencyCell: {
      bg: "#EFFDF6",
      fg: "#005034",
      bar: "#009F6C",
      barTop: "#007952",
    },
    sampleSpeedMbps: 250,
    wantSpeedBucket: 4,
    wantSpeedCell: {
      bg: "#EAF5FF",
      fg: "#00476E",
      bar: "#0088CD",
      barTop: "#00669C",
    },
    sampleLossPct: 8.0,
    wantLossBucket: 3,
    wantLossCell: {
      bg: "#FFECEC",
      fg: "#800021",
      bar: "#CF2845",
      barTop: "#A1002C",
    },
    sampleRatePct: 92,
    wantRateBucket: 0,
    wantRateTone: "#005034",
  },
  {
    name: "paper_modern_default_7",
    spec: {
      theme: "paper",
      style: "modern",
      preset: "default",
      scaleTiers: 7,
    },
    sampleLatencyMs: 150,
    wantLatencyBucket: 3,
    wantLatencyCell: {
      bg: "#FEF4E2",
      fg: "#573D00",
      bar: "#D29A00",
      barTop: "#A57700",
    },
    sampleSpeedMbps: 60,
    wantSpeedBucket: 2,
    wantSpeedCell: {
      bg: "#EBFBF5",
      fg: "#004E46",
      bar: "#00A294",
      barTop: "#007D72",
    },
    sampleLossPct: 0.5,
    wantLossBucket: 1,
    wantLossCell: {
      bg: "#F5F9E7",
      fg: "#384A00",
      bar: "#8EB133",
      barTop: "#6E8E00",
    },
    sampleRatePct: 78,
    wantRateBucket: 1,
    wantRateTone: "#354B00",
  },
  {
    name: "dark_modern_vivid_9",
    spec: {
      theme: "dark",
      style: "modern",
      preset: "vivid",
      scaleTiers: 9,
    },
    sampleLatencyMs: 380,
    wantLatencyBucket: 7,
    wantLatencyCell: {
      bg: "#3C0E11",
      fg: "#FFB4B2",
      bar: "#DF3647",
      barTop: "#FF8283",
    },
    sampleSpeedMbps: 1200,
    wantSpeedBucket: 7,
    wantSpeedCell: {
      bg: "#35102B",
      fg: "#FFABE3",
      bar: "#C742A4",
      barTop: "#F47BD0",
    },
    sampleLossPct: 3.0,
    wantLossBucket: 2,
    wantLossCell: {
      bg: "#311604",
      fg: "#FFB88E",
      bar: "#F3822E",
      barTop: "#FFC6A5",
    },
    sampleRatePct: 62,
    wantRateBucket: 2,
    wantRateTone: "#FFB169",
  },
  {
    name: "ocean_classic_ocean_grad_7",
    spec: {
      theme: "ocean",
      style: "classic",
      preset: "ocean_grad",
      scaleTiers: 7,
    },
    sampleLatencyMs: 200,
    wantLatencyBucket: 4,
    wantLatencyCell: {
      bg: "#533B1B",
      fg: "#F3F4F6",
      bar: "#E58D24",
      barTop: "#FFC895",
    },
    sampleSpeedMbps: 500,
    wantSpeedBucket: 5,
    wantSpeedCell: {
      bg: "#053B62",
      fg: "#F3F4F6",
      bar: "#0077CC",
      barTop: "#53A6F8",
    },
    sampleLossPct: 0.0,
    wantLossBucket: 0,
    wantLossCell: {
      bg: "#0C3E36",
      fg: "#F3F4F6",
      bar: "#1EAC78",
      barTop: "#6EDAA8",
    },
    sampleRatePct: 40,
    wantRateBucket: 3,
    wantRateTone: "#FFA9AB",
  },
  {
    name: "light_minimal_high_contrast_9",
    spec: {
      theme: "light",
      style: "minimal",
      preset: "high_contrast",
      scaleTiers: 9,
    },
    sampleLatencyMs: 45,
    wantLatencyBucket: 2,
    wantLatencyCell: {
      bg: "#FFFFFF",
      fg: "#204200",
      bar: "#6EAE40",
      barTop: "#4B8D03",
    },
    sampleSpeedMbps: 1800,
    wantSpeedBucket: 8,
    wantSpeedCell: {
      bg: "#FFFFFF",
      fg: "#4C0082",
      bar: "#8547CA",
      barTop: "#671BAA",
    },
    sampleLossPct: 6.0,
    wantLossBucket: 3,
    wantLossCell: {
      bg: "#FFFFFF",
      fg: "#6D001B",
      bar: "#CF2845",
      barTop: "#A1002C",
    },
    sampleRatePct: 95,
    wantRateBucket: 0,
    wantRateTone: "#005034",
  },
  {
    name: "dark_classic_mono_emerald_rose_9",
    spec: {
      theme: "dark",
      style: "classic",
      preset: "default",
      latencyColor: "emerald",
      speedColor: "rose",
      scaleTiers: 9,
    },
    sampleLatencyMs: 15,
    wantLatencyBucket: 0,
    wantLatencyCell: {
      bg: "#1C7154",
      fg: "#F3F4F6",
      bar: "#40C596",
      barTop: "#79EBBE",
    },
    sampleSpeedMbps: 900,
    wantSpeedBucket: 7,
    wantSpeedCell: {
      bg: "#8B363A",
      fg: "#F3F4F6",
      bar: "#FD666E",
      barTop: "#FFABAA",
    },
    sampleLossPct: 1.0,
    wantLossBucket: 1,
    wantLossCell: {
      bg: "#3B491D",
      fg: "#F3F4F6",
      bar: "#9BBD4A",
      barTop: "#CCED89",
    },
    sampleRatePct: 85,
    wantRateBucket: 1,
    wantRateTone: "#B1D27A",
  },
  {
    name: "paper_modern_mono_rose_sky_7",
    spec: {
      theme: "paper",
      style: "modern",
      preset: "default",
      latencyColor: "rose",
      speedColor: "sky",
      scaleTiers: 7,
    },
    sampleLatencyMs: 420,
    wantLatencyBucket: 5,
    wantLatencyCell: {
      bg: "#FEE0DE",
      fg: "#660016",
      bar: "#C43544",
      barTop: "#A20028",
    },
    sampleSpeedMbps: 15,
    wantSpeedBucket: 1,
    wantSpeedCell: {
      bg: "#EEF5FA",
      fg: "#24516E",
      bar: "#8CB4D1",
      barTop: "#6C95B2",
    },
    sampleLossPct: 4.0,
    wantLossBucket: 2,
    wantLossCell: {
      bg: "#FEF2E9",
      fg: "#693000",
      bar: "#E97200",
      barTop: "#B85900",
    },
    sampleRatePct: 55,
    wantRateBucket: 2,
    wantRateTone: "#623600",
  },
  {
    name: "ocean_minimal_mono_amber_violet_custom4",
    spec: {
      theme: "ocean",
      style: "minimal",
      preset: "default",
      latencyColor: "amber",
      speedColor: "violet",
      latencyThresholds: [50, 150, 300, 500],
      speedThresholds: [20, 100, 300, 800],
    },
    sampleLatencyMs: 180,
    wantLatencyBucket: 2,
    wantLatencyCell: {
      bg: "#0E1D25",
      fg: "#F9B580",
      bar: "#A86E3E",
      barTop: "#CC9468",
    },
    sampleSpeedMbps: 450,
    wantSpeedBucket: 3,
    wantSpeedCell: {
      bg: "#0E1D2A",
      fg: "#DDC5FF",
      bar: "#AE6FF2",
      barTop: "#CBA3FF",
    },
    sampleLossPct: 0.2,
    wantLossBucket: 1,
    wantLossCell: {
      bg: "#0C1E24",
      fg: "#B4D277",
      bar: "#9BBD4A",
      barTop: "#CCED89",
    },
    sampleRatePct: 30,
    wantRateBucket: 3,
    wantRateTone: "#FFA9AB",
  },
];

describe("Cross-language Go <-> TS 1:1 golden reference vectors", () => {
  for (const vec of GO_REFERENCE_VECTORS) {
    it(`matches Go golden vector: ${vec.name}`, () => {
      const res = resolveColorScales(vec.spec);
      const lb = latencyBucket(vec.sampleLatencyMs, res.latencyThresholds);
      assert.equal(lb, vec.wantLatencyBucket);
      assert.deepEqual(res.latencyCells[lb], vec.wantLatencyCell);
      assert.deepEqual(getLatencyCell(res, vec.sampleLatencyMs), vec.wantLatencyCell);

      const sb = speedBucket(vec.sampleSpeedMbps, res.speedThresholds);
      assert.equal(sb, vec.wantSpeedBucket);
      assert.deepEqual(res.speedCells[sb], vec.wantSpeedCell);
      assert.deepEqual(getSpeedCell(res, vec.sampleSpeedMbps), vec.wantSpeedCell);

      const lob = lossBucket(vec.sampleLossPct);
      assert.equal(lob, vec.wantLossBucket);
      assert.deepEqual(res.lossCells[lob], vec.wantLossCell);
      assert.deepEqual(getLossCell(res, vec.sampleLossPct), vec.wantLossCell);

      const rb = rateBucket(vec.sampleRatePct);
      assert.equal(rb, vec.wantRateBucket);
      assert.equal(res.rateTones[rb], vec.wantRateTone);
      assert.equal(getRateTone(res, vec.sampleRatePct), vec.wantRateTone);
    });
  }
});

describe("Default 7/9-tier dual-unit integer thresholds", () => {
  it("provides whole integers in both MB/s and Mbps without aliasing globals", () => {
    const lat7 = defaultLatencyThresholds(7);
    assert.deepEqual(lat7, [30, 60, 100, 180, 300, 500]);
    lat7[0] = 999;
    assert.equal(defaultLatencyThresholds(7)[0], 30);

    assert.deepEqual(defaultLatencyThresholds(9), [20, 40, 70, 110, 160, 240, 350, 500]);

    const spd7 = defaultSpeedThresholds(7);
    assert.deepEqual(spd7, [8, 40, 80, 200, 400, 800]);
    for (const v of spd7) {
      assert.equal(Number.isInteger(v / 8), true);
    }

    const spd9 = defaultSpeedThresholds(9);
    assert.deepEqual(spd9, [8, 16, 40, 80, 200, 400, 800, 1600]);
    for (const v of spd9) {
      assert.equal(Number.isInteger(v / 8), true);
    }
  });
});

describe("Exhaustive WCAG 2.1 contrast matrix", () => {
  it("passes WCAG AA (>=4.5:1) and AAA (>=7:1 for high_contrast) for all themes x styles x presets x mono chips x 7/9 tiers", () => {
    for (const theme of REPORT_THEMES) {
      for (const style of REPORT_STYLES) {
        for (const preset of REPORT_COLOR_PRESETS) {
          const minCR = preset === "high_contrast" ? 7.0 : 4.5;
          for (const scaleTiers of REPORT_SCALE_TIERS) {
            const res = resolveColorScales({ theme, style, preset, scaleTiers });
            assert.equal(res.latencyCells.length, scaleTiers);
            assert.equal(res.speedCells.length, scaleTiers);
            assert.equal(res.lossCells.length, 4);
            assert.equal(res.rateTones.length, 4);

            for (let i = 0; i < res.latencyCells.length; i++) {
              const c = res.latencyCells[i];
              const cr = wcagContrastRatio(c.fg, c.bg);
              assert.ok(
                cr >= minCR,
                `preset=${preset} theme=${theme} style=${style} tiers=${scaleTiers} lat[${i}] CR=${cr.toFixed(2)} < ${minCR}`
              );
            }
            for (let i = 0; i < res.speedCells.length; i++) {
              const c = res.speedCells[i];
              const cr = wcagContrastRatio(c.fg, c.bg);
              assert.ok(
                cr >= minCR,
                `preset=${preset} theme=${theme} style=${style} tiers=${scaleTiers} spd[${i}] CR=${cr.toFixed(2)} < ${minCR}`
              );
            }
            for (let i = 0; i < res.lossCells.length; i++) {
              const c = res.lossCells[i];
              const cr = wcagContrastRatio(c.fg, c.bg);
              assert.ok(
                cr >= minCR,
                `preset=${preset} theme=${theme} style=${style} loss[${i}] CR=${cr.toFixed(2)} < ${minCR}`
              );
            }
            for (let i = 0; i < res.rateTones.length; i++) {
              const fg = res.rateTones[i];
              assert.ok(
                wcagContrastRatio(fg, res.chrome.surface) >= minCR,
                `preset=${preset} theme=${theme} style=${style} rate[${i}] surface CR < ${minCR}`
              );
              assert.ok(
                wcagContrastRatio(fg, res.chrome.headerBg) >= minCR,
                `preset=${preset} theme=${theme} style=${style} rate[${i}] headerBg CR < ${minCR}`
              );
            }

            for (const chip of REPORT_LATENCY_COLORS) {
              if (chip === "follow") continue;
              const mono = resolveColorScales({
                theme,
                style,
                preset,
                latencyColor: chip,
                scaleTiers,
              });
              for (let i = 0; i < mono.latencyCells.length; i++) {
                const c = mono.latencyCells[i];
                const cr = wcagContrastRatio(c.fg, c.bg);
                assert.ok(
                  cr >= minCR,
                  `mono-lat=${chip} theme=${theme} style=${style} preset=${preset} tiers=${scaleTiers} [${i}] CR=${cr.toFixed(2)} < ${minCR}`
                );
              }
            }
            for (const chip of REPORT_SPEED_COLORS) {
              if (chip === "follow") continue;
              const mono = resolveColorScales({
                theme,
                style,
                preset,
                speedColor: chip,
                scaleTiers,
              });
              for (let i = 0; i < mono.speedCells.length; i++) {
                const c = mono.speedCells[i];
                const cr = wcagContrastRatio(c.fg, c.bg);
                assert.ok(
                  cr >= minCR,
                  `mono-spd=${chip} theme=${theme} style=${style} preset=${preset} tiers=${scaleTiers} [${i}] CR=${cr.toFixed(2)} < ${minCR}`
                );
              }
            }
          }
        }
      }
    }
  });
});

describe("Monotonicity, monochrome auto direction, extreme values, and fallback", () => {
  it("enforces monotonic default latency health hue & cool jewel speed hue", () => {
    for (const tiers of REPORT_SCALE_TIERS) {
      const res = resolveColorScales({ theme: "light", style: "modern", preset: "default", scaleTiers: tiers });
      let prevLatH = 360;
      for (let i = 0; i < res.latencyCells.length; i++) {
        const h = rgbaToOKLCH(hexToRGBA(res.latencyCells[i].bar)).H;
        assert.ok(h <= 175 && h >= 5, `latency[${i}] hue ${h} outside health spectrum`);
        if (i > 0) assert.ok(h < prevLatH, `latency hue backtracked at ${i}`);
        prevLatH = h;
      }
      let prevSpdH = 0;
      for (let i = 1; i < res.speedCells.length; i++) {
        const h = rgbaToOKLCH(hexToRGBA(res.speedCells[i].bar)).H;
        assert.ok(h >= 155 && h <= 315, `speed[${i}] hue ${h} outside cool jewel spectrum`);
        if (i > 1) assert.ok(h > prevSpdH, `speed hue not monotonic at ${i}`);
        prevSpdH = h;
      }
    }
  });

  it("applies intuitive automatic direction to positive/warning latency chips and speed chips", () => {
    for (const chip of ["emerald", "teal", "sky"] as const) {
      const res = resolveColorScales({ theme: "light", style: "modern", latencyColor: chip, scaleTiers: 9 });
      const first = rgbaToOKLCH(hexToRGBA(res.latencyCells[0].bg));
      const last = rgbaToOKLCH(hexToRGBA(res.latencyCells[8].bg));
      assert.ok(first.C > last.C, `positive latency chip ${chip} should be richer at tier 0`);
    }
    for (const chip of ["amber", "orange", "rose"] as const) {
      const res = resolveColorScales({ theme: "light", style: "modern", latencyColor: chip, scaleTiers: 9 });
      const first = rgbaToOKLCH(hexToRGBA(res.latencyCells[0].bg));
      const last = rgbaToOKLCH(hexToRGBA(res.latencyCells[8].bg));
      assert.ok(first.C < last.C, `warning latency chip ${chip} should be richer at last tier`);
    }
    for (const chip of ["emerald", "teal", "sky", "violet", "orange", "rose"] as const) {
      const res = resolveColorScales({ theme: "light", style: "modern", speedColor: chip, scaleTiers: 9 });
      const first = rgbaToOKLCH(hexToRGBA(res.speedCells[0].bg));
      const last = rgbaToOKLCH(hexToRGBA(res.speedCells[8].bg));
      assert.ok(first.C < last.C, `speed chip ${chip} should be richer at last tier`);
    }
  });

  it("clamps extreme values, grades 4-tier loss & rate, and safely degrades corrupt preferences", () => {
    for (const low of [0, -1, -999, Number.NaN, Number.NEGATIVE_INFINITY]) {
      assert.equal(latencyBucket(low, DEFAULT_LATENCY_THRESHOLDS_7), 0);
      assert.equal(speedBucket(low, DEFAULT_SPEED_THRESHOLDS_7), 0);
    }
    for (const high of [9999, 100000, Number.POSITIVE_INFINITY]) {
      assert.equal(latencyBucket(high, DEFAULT_LATENCY_THRESHOLDS_7), 6);
      assert.equal(speedBucket(high, DEFAULT_SPEED_THRESHOLDS_7), 6);
    }

    assert.equal(lossBucket(0), 0);
    assert.equal(lossBucket(0.5), 1);
    assert.equal(lossBucket(1.0), 1);
    assert.equal(lossBucket(1.5), 2);
    assert.equal(lossBucket(5.0), 2);
    assert.equal(lossBucket(5.1), 3);
    assert.equal(lossBucket(8.0), 3);

    assert.equal(rateBucket(100), 0);
    assert.equal(rateBucket(90), 0);
    assert.equal(rateBucket(89.9), 1);
    assert.equal(rateBucket(70), 1);
    assert.equal(rateBucket(69.9), 2);
    assert.equal(rateBucket(50), 2);
    assert.equal(rateBucket(49.9), 3);
    assert.equal(rateBucket(Number.NaN), 3);

    const fallback = resolveColorScales({
      theme: "broken",
      style: "broken",
      preset: "legacy_unknown",
      latencyColor: "violet",
      speedColor: "amber",
      scaleTiers: 42,
      latencyThresholds: [300, 100],
      speedThresholds: [10],
    });
    assert.equal(fallback.theme, "light");
    assert.equal(fallback.style, "modern");
    assert.equal(fallback.preset, "default");
    assert.equal(fallback.latencyColor, "follow");
    assert.equal(fallback.speedColor, "follow");
    assert.equal(fallback.scaleTiers, 7);
    assert.equal(fallback.latencyCells.length, 7);
    assert.equal(fallback.speedCells.length, 7);
  });

  it("resolveWebColorConfig adapts preferences to active light/dark web theme", () => {
    const light = resolveWebColorConfig(
      {
        theme: "ocean",
        style: "classic",
        color_preset: "vivid",
        latency_color: "emerald",
        speed_color: "rose",
        scale_tiers: 9,
      },
      "light"
    );
    assert.equal(light.theme, "light");
    assert.equal(light.style, "classic");
    assert.equal(light.preset, "vivid");
    assert.equal(light.latencyColor, "emerald");
    assert.equal(light.speedColor, "rose");
    assert.equal(light.scaleTiers, 9);

    const dark = resolveWebColorConfig({ color_preset: "default" }, "dark");
    assert.equal(dark.theme, "dark");
    assert.equal(dark.speedCells.length, 7);
  });
});

describe("mergeReportPreferences (Go ReportPreferences.Merge parity)", () => {
  it("clears inherited base custom thresholds when overlay sets explicit scale_tiers (7 or 9)", () => {
    const base = {
      theme: "light",
      style: "modern",
      color_preset: "default",
      scale_tiers: 7,
      latency_thresholds: [50, 150, 300],
      speed_thresholds: [10, 50, 200],
    };

    const merged9 = mergeReportPreferences(base, { scale_tiers: 9 });
    assert.equal(merged9.scale_tiers, 9);
    assert.equal(merged9.latency_thresholds, undefined);
    assert.equal(merged9.speed_thresholds, undefined);
    assert.equal("latency_thresholds" in merged9, false);
    assert.equal("speed_thresholds" in merged9, false);
    const scales9 = resolveWebColorConfig(merged9, "light");
    assert.equal(scales9.scaleTiers, 9);
    assert.deepEqual(scales9.latencyThresholds, defaultLatencyThresholds(9));
    assert.deepEqual(scales9.speedThresholds, defaultSpeedThresholds(9));
    assert.equal(scales9.latencyCells.length, 9);
    assert.equal(scales9.speedCells.length, 9);

    const merged7 = mergeReportPreferences(base, { scale_tiers: 7 });
    assert.equal(merged7.scale_tiers, 7);
    assert.equal(merged7.latency_thresholds, undefined);
    assert.equal(merged7.speed_thresholds, undefined);
    const scales7 = resolveWebColorConfig(merged7, "light");
    assert.equal(scales7.scaleTiers, 7);
    assert.deepEqual(scales7.latencyThresholds, defaultLatencyThresholds(7));
    assert.deepEqual(scales7.speedThresholds, defaultSpeedThresholds(7));
    assert.equal(scales7.latencyCells.length, 7);
    assert.equal(scales7.speedCells.length, 7);
  });

  it("handles partial and full custom threshold overrides alongside explicit scale_tiers", () => {
    const base = {
      latency_thresholds: [50, 150, 300],
      speed_thresholds: [10, 50, 200],
    };

    const latOnly = mergeReportPreferences(base, {
      scale_tiers: 9,
      latency_thresholds: [25, 75, 200, 400],
    });
    assert.equal(latOnly.scale_tiers, 9);
    assert.deepEqual(latOnly.latency_thresholds, [25, 75, 200, 400]);
    assert.equal(latOnly.speed_thresholds, undefined);
    const latOnlyScales = resolveWebColorConfig(latOnly, "light");
    assert.deepEqual(latOnlyScales.latencyThresholds, [25, 75, 200, 400]);
    assert.deepEqual(latOnlyScales.speedThresholds, defaultSpeedThresholds(9));

    const spdOnly = mergeReportPreferences(base, {
      scale_tiers: 9,
      speed_thresholds: [16, 80, 400],
    });
    assert.equal(spdOnly.scale_tiers, 9);
    assert.equal(spdOnly.latency_thresholds, undefined);
    assert.deepEqual(spdOnly.speed_thresholds, [16, 80, 400]);
    const spdOnlyScales = resolveWebColorConfig(spdOnly, "light");
    assert.deepEqual(spdOnlyScales.latencyThresholds, defaultLatencyThresholds(9));
    assert.deepEqual(spdOnlyScales.speedThresholds, [16, 80, 400]);

    const both = mergeReportPreferences(base, {
      scale_tiers: 9,
      latency_thresholds: [25, 75, 200],
      speed_thresholds: [16, 80, 400],
    });
    assert.equal(both.scale_tiers, 9);
    assert.deepEqual(both.latency_thresholds, [25, 75, 200]);
    assert.deepEqual(both.speed_thresholds, [16, 80, 400]);
  });

  it("preserves base custom thresholds when overlay omits or passes zero/invalid scale_tiers", () => {
    const base = {
      theme: "light",
      color_preset: "default",
      scale_tiers: 7,
      latency_thresholds: [50, 150, 300],
      speed_thresholds: [10, 50, 200],
      hide_columns: ["protocol"],
    };

    const colorOnly = mergeReportPreferences(base, {
      color_preset: "vivid",
      latency_color: "emerald",
    });
    assert.equal(colorOnly.color_preset, "vivid");
    assert.equal(colorOnly.latency_color, "emerald");
    assert.equal(colorOnly.scale_tiers, 7);
    assert.deepEqual(colorOnly.latency_thresholds, [50, 150, 300]);
    assert.deepEqual(colorOnly.speed_thresholds, [10, 50, 200]);

    const zeroAndInvalid = mergeReportPreferences(base, {
      scale_tiers: 0,
      theme: "",
    });
    assert.equal(zeroAndInvalid.theme, "light");
    assert.equal(zeroAndInvalid.scale_tiers, 7);
    assert.deepEqual(zeroAndInvalid.latency_thresholds, [50, 150, 300]);
    assert.deepEqual(zeroAndInvalid.speed_thresholds, [10, 50, 200]);

    const badTiers = mergeReportPreferences(base, {
      scale_tiers: 5,
      hide_columns: [],
    });
    assert.equal(badTiers.scale_tiers, 7);
    assert.deepEqual(badTiers.latency_thresholds, [50, 150, 300]);
    assert.deepEqual(badTiers.speed_thresholds, [10, 50, 200]);
    assert.deepEqual(badTiers.hide_columns, []);

    // Returned threshold arrays must not alias base inputs
    (colorOnly.latency_thresholds as number[])[0] = 999;
    assert.equal(base.latency_thresholds[0], 50);
  });
});

describe("ThemeChrome semantic unlock & accent tokens (Go theme.go parity)", () => {
  it("provides WCAG AA (>=4.5:1) distinct unlock badges (native ok, DNS?, partial, restricted, bad) and brand accents across all 4 themes", () => {
    for (const theme of REPORT_THEMES) {
      const { chrome } = resolveColorScales({ theme, style: "modern" });
      assert.match(chrome.accent, /^#[0-9A-F]{6}$/);
      assert.match(chrome.accent2, /^#[0-9A-F]{6}$/);
      assert.match(chrome.rule, /^#[0-9A-F]{6}$/);
      assert.match(chrome.plotBg, /^#[0-9A-F]{6}$/);

      const badges = [
        { name: "ok", bg: chrome.okBg, fg: chrome.okFg, border: chrome.okBorder },
        { name: "dns", bg: chrome.dnsBg, fg: chrome.dnsFg, border: chrome.dnsBorder },
        { name: "warn", bg: chrome.warnBg, fg: chrome.warnFg, border: chrome.warnBorder },
        { name: "restricted", bg: chrome.restrictedBg, fg: chrome.restrictedFg, border: chrome.restrictedBorder },
        { name: "bad", bg: chrome.badBg, fg: chrome.badFg, border: chrome.badBorder },
      ];
      const bgSet = new Set<string>();
      for (const b of badges) {
        assert.match(b.border, /^#[0-9A-F]{6}$/);
        const crBg = wcagContrastRatio(b.fg, b.bg);
        assert.ok(crBg >= 4.5, `${theme} ${b.name} fg/bg CR=${crBg.toFixed(2)} < 4.5`);
        const crSurface = wcagContrastRatio(b.fg, chrome.surface);
        assert.ok(crSurface >= 4.5, `${theme} ${b.name} fg/surface CR=${crSurface.toFixed(2)} < 4.5`);
        bgSet.add(b.bg);
      }
      assert.equal(bgSet.size, badges.length, `${theme} unlock badge backgrounds must all be distinct`);
    }
  });

  it("matches Go theme.go chrome surface, ink, border, and accent tokens 1:1 across all 4 themes", () => {
    const expected = {
      light: {
        paper: "#F7F8FA",
        surface: "#FFFFFF",
        surfaceSubtle: "#F2F4F7",
        rowStripe: "#FAFBFD",
        plotBg: "#F8F9FB",
        rule: "#EAEDF2",
        border: "#E1E5EC",
        borderStrong: "#CBD2DC",
        ink: "#111318",
        inkSecondary: "#38404E",
        muted: "#566070",
        accent: "#0F628B",
        accent2: "#1D6FA5",
      },
      dark: {
        paper: "#0B0C0E",
        surface: "#111317",
        surfaceSubtle: "#171A21",
        rowStripe: "#14171D",
        plotBg: "#0E1014",
        rule: "#222731",
        border: "#2A303D",
        borderStrong: "#3A4252",
        ink: "#F3F4F6",
        inkSecondary: "#C9CFD9",
        muted: "#9AA3B2",
        accent: "#38BDF8",
        accent2: "#2DD4BF",
      },
      ocean: {
        paper: "#06131A",
        surface: "#0B1D27",
        surfaceSubtle: "#102633",
        rowStripe: "#0D212D",
        plotBg: "#081720",
        rule: "#132F3E",
        border: "#1C4053",
        borderStrong: "#2B5A72",
        ink: "#F0FDFE",
        inkSecondary: "#C2EAFB",
        muted: "#97C6D9",
        accent: "#2DD4BF",
        accent2: "#22D3EE",
      },
      paper: {
        paper: "#F4F0E8",
        surface: "#FFFDF9",
        surfaceSubtle: "#F6F2EA",
        rowStripe: "#FAF7F1",
        plotBg: "#F9F6F0",
        rule: "#ECE6DC",
        border: "#E2DACD",
        borderStrong: "#CBC1B0",
        ink: "#1C1916",
        inkSecondary: "#423C34",
        muted: "#544C42",
        accent: "#0F6B6B",
        accent2: "#1D6B85",
      },
    } as const;

    for (const theme of REPORT_THEMES) {
      const { chrome } = resolveColorScales({ theme, style: "modern" });
      for (const [key, want] of Object.entries(expected[theme])) {
        assert.equal(
          chrome[key as keyof typeof chrome],
          want,
          `theme=${theme} chrome.${key} drifted from Go theme.go`
        );
      }
    }
  });
});
