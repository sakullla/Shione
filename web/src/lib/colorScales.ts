// Single-source-of-truth OKLCH color scale engine, 7/9-tier dual-unit integer
// thresholds, 4 differentiated presets, 6+6 monochrome chip overrides with
// automatic intuitive direction, 4-tier packet loss & availability rate scales,
// and WCAG 2.1 contrast guardrails.
//
// Strictly mirrors Go internal/report/color_scales.go with zero external
// dependencies so `node --test src/lib/*.test.ts` verifies 1:1 RGB parity.

export type ReportTheme = "light" | "dark" | "ocean" | "paper";
export type ReportStyle = "modern" | "classic" | "minimal";
export type ReportColorPreset =
  | "default"
  | "vivid"
  | "high_contrast"
  | "ocean_grad";
export type ReportLatencyColor =
  | "follow"
  | "emerald"
  | "teal"
  | "sky"
  | "amber"
  | "orange"
  | "rose";
export type ReportSpeedColor =
  | "follow"
  | "emerald"
  | "teal"
  | "sky"
  | "violet"
  | "orange"
  | "rose";
export type ReportScaleTiers = 7 | 9;
export type MonoChipId =
  | "emerald"
  | "teal"
  | "sky"
  | "violet"
  | "amber"
  | "orange"
  | "rose";

export const REPORT_THEMES: readonly ReportTheme[] = [
  "light",
  "dark",
  "ocean",
  "paper",
] as const;

export const REPORT_STYLES: readonly ReportStyle[] = [
  "modern",
  "classic",
  "minimal",
] as const;

export const REPORT_COLOR_PRESETS: readonly ReportColorPreset[] = [
  "default",
  "vivid",
  "high_contrast",
  "ocean_grad",
] as const;

export const REPORT_LATENCY_COLORS: readonly ReportLatencyColor[] = [
  "follow",
  "emerald",
  "teal",
  "sky",
  "amber",
  "orange",
  "rose",
] as const;

export const REPORT_SPEED_COLORS: readonly ReportSpeedColor[] = [
  "follow",
  "emerald",
  "teal",
  "sky",
  "violet",
  "orange",
  "rose",
] as const;

export const REPORT_SCALE_TIERS: readonly ReportScaleTiers[] = [7, 9] as const;

export const MIN_CUSTOM_THRESHOLDS = 2;
export const MAX_CUSTOM_THRESHOLDS = 8;

// Default threshold tables: whole integers in both MB/s and Mbps.
// Speed thresholds are stored internally in Mbps (1 MB/s = 8 Mbps):
//   - 7-tier standard (6 thresholds): 1, 5, 10, 25, 50, 100 MB/s -> 8, 40, 80, 200, 400, 800 Mbps
//   - 9-tier fine (8 thresholds):     1, 2, 5, 10, 25, 50, 100, 200 MB/s -> 8, 16, 40, 80, 200, 400, 800, 1600 Mbps
export const DEFAULT_LATENCY_THRESHOLDS_7: readonly number[] = [
  30, 60, 100, 180, 300, 500,
] as const;
export const DEFAULT_LATENCY_THRESHOLDS_9: readonly number[] = [
  20, 40, 70, 110, 160, 240, 350, 500,
] as const;
export const DEFAULT_SPEED_THRESHOLDS_7: readonly number[] = [
  8, 40, 80, 200, 400, 800,
] as const;
export const DEFAULT_SPEED_THRESHOLDS_9: readonly number[] = [
  8, 16, 40, 80, 200, 400, 800, 1600,
] as const;

export const MONO_CHIP_BASE_HEX: Readonly<Record<MonoChipId, string>> = {
  emerald: "#10B981",
  teal: "#14B8A6",
  sky: "#0284C7",
  violet: "#9333EA",
  amber: "#D97706",
  orange: "#F97316",
  rose: "#E11D48",
};

export interface RGBA {
  r: number;
  g: number;
  b: number;
  a: number;
}

export interface OKLCH {
  L: number;
  C: number;
  H: number;
}

export interface HeatCell {
  bg: string;
  fg: string;
  bar: string;
  barTop: string;
}

export interface ColorScaleSpec {
  theme?: string;
  style?: string;
  preset?: string;
  latencyColor?: string;
  speedColor?: string;
  scaleTiers?: number;
  latencyThresholds?: readonly number[];
  speedThresholds?: readonly number[];
}

export interface ReportColorPrefsLike {
  theme?: string;
  style?: string;
  color_preset?: string;
  latency_color?: string;
  speed_color?: string;
  scale_tiers?: number;
  latency_thresholds?: readonly number[];
  speed_thresholds?: readonly number[];
}

export interface ThemeChrome {
  theme: ReportTheme;
  dark: boolean;
  paper: string;
  surface: string;
  surfaceSubtle: string;
  headerBg: string;
  rowStripe: string;
  plotBg: string;
  rule: string;
  border: string;
  borderStrong: string;
  ink: string;
  inkSecondary: string;
  muted: string;
  accent: string;
  accent2: string;
  success: string;
  partial: string;
  restricted: string;
  failure: string;
  okBg: string;
  okBorder: string;
  okFg: string;
  dnsBg: string;
  dnsBorder: string;
  dnsFg: string;
  warnBg: string;
  warnBorder: string;
  warnFg: string;
  restrictedBg: string;
  restrictedBorder: string;
  restrictedFg: string;
  badBg: string;
  badBorder: string;
  badFg: string;
}

export interface ResolvedColorScales {
  theme: ReportTheme;
  style: ReportStyle;
  preset: ReportColorPreset;
  latencyColor: ReportLatencyColor;
  speedColor: ReportSpeedColor;
  scaleTiers: ReportScaleTiers;
  latencyThresholds: number[];
  speedThresholds: number[];
  latencyCells: HeatCell[];
  speedCells: HeatCell[];
  lossCells: HeatCell[];
  rateTones: string[];
  tintCells: boolean;
  chrome: ThemeChrome;
}

export function normalizeReportTheme(theme?: string | null): ReportTheme {
  switch (String(theme || "").trim().toLowerCase()) {
    case "dark":
      return "dark";
    case "ocean":
      return "ocean";
    case "paper":
      return "paper";
    default:
      return "light";
  }
}

export function normalizeReportStyle(style?: string | null): ReportStyle {
  switch (String(style || "").trim().toLowerCase()) {
    case "classic":
      return "classic";
    case "minimal":
      return "minimal";
    default:
      return "modern";
  }
}

export function normalizeReportColorPreset(
  preset?: string | null
): ReportColorPreset {
  switch (String(preset || "").trim().toLowerCase()) {
    case "vivid":
      return "vivid";
    case "high_contrast":
      return "high_contrast";
    case "ocean_grad":
      return "ocean_grad";
    default:
      return "default";
  }
}

export function normalizeReportLatencyColor(
  c?: string | null
): ReportLatencyColor {
  switch (String(c || "").trim().toLowerCase()) {
    case "emerald":
      return "emerald";
    case "teal":
      return "teal";
    case "sky":
      return "sky";
    case "amber":
      return "amber";
    case "orange":
      return "orange";
    case "rose":
      return "rose";
    default:
      return "follow";
  }
}

export function normalizeReportSpeedColor(c?: string | null): ReportSpeedColor {
  switch (String(c || "").trim().toLowerCase()) {
    case "emerald":
      return "emerald";
    case "teal":
      return "teal";
    case "sky":
      return "sky";
    case "violet":
      return "violet";
    case "orange":
      return "orange";
    case "rose":
      return "rose";
    default:
      return "follow";
  }
}

export function normalizeScaleTiers(tiers?: number | null): ReportScaleTiers {
  return tiers === 9 ? 9 : 7;
}

export function defaultLatencyThresholds(scaleTiers?: number | null): number[] {
  return normalizeScaleTiers(scaleTiers) === 9
    ? [...DEFAULT_LATENCY_THRESHOLDS_9]
    : [...DEFAULT_LATENCY_THRESHOLDS_7];
}

export function defaultSpeedThresholds(scaleTiers?: number | null): number[] {
  return normalizeScaleTiers(scaleTiers) === 9
    ? [...DEFAULT_SPEED_THRESHOLDS_9]
    : [...DEFAULT_SPEED_THRESHOLDS_7];
}

export function isPositiveLatencyChip(chip: string): boolean {
  return chip === "emerald" || chip === "teal" || chip === "sky";
}

interface ThemeSurfaceSpec {
  theme: ReportTheme;
  dark: boolean;
  surface: RGBA;
  headerBg: RGBA;
  tintBase: RGBA;
  tintWeight: number;
}

function rgba(r: number, g: number, b: number, a = 255): RGBA {
  return { r, g, b, a };
}

export function blendRGBA(bg: RGBA, fg: RGBA, alpha: number): RGBA {
  if (alpha <= 0) return bg;
  if (alpha >= 1) return fg;
  return {
    r: Math.min(255, Math.max(0, Math.trunc(fg.r * alpha + bg.r * (1 - alpha) + 0.5))),
    g: Math.min(255, Math.max(0, Math.trunc(fg.g * alpha + bg.g * (1 - alpha) + 0.5))),
    b: Math.min(255, Math.max(0, Math.trunc(fg.b * alpha + bg.b * (1 - alpha) + 0.5))),
    a: 255,
  };
}

function surfaceSpecFor(theme: ReportTheme, style: ReportStyle): ThemeSurfaceSpec {
  switch (theme) {
    case "dark": {
      const surface = rgba(0x14, 0x24, 0x32);
      const subtle = rgba(0x19, 0x2d, 0x3d);
      const borderStrong = rgba(0x35, 0x53, 0x67);
      const headerBg =
        style === "classic" ? blendRGBA(subtle, borderStrong, 0.22) : subtle;
      return {
        theme,
        dark: true,
        surface,
        headerBg,
        tintBase: surface,
        tintWeight: 0,
      };
    }
    case "ocean": {
      const surface = rgba(0x0b, 0x1d, 0x27);
      const subtle = rgba(0x10, 0x26, 0x33);
      const borderStrong = rgba(0x29, 0x58, 0x70);
      const headerBg =
        style === "classic" ? blendRGBA(subtle, borderStrong, 0.22) : subtle;
      return {
        theme,
        dark: true,
        surface,
        headerBg,
        tintBase: rgba(0x08, 0x24, 0x32), // #082432 deep ocean teal
        tintWeight: 0.26,
      };
    }
    case "paper": {
      const surface = rgba(0xff, 0xfd, 0xf9);
      const subtle = rgba(0xf6, 0xf2, 0xea);
      const border = rgba(0xe2, 0xda, 0xcd);
      const headerBg =
        style === "classic" ? blendRGBA(subtle, border, 0.35) : subtle;
      return {
        theme,
        dark: false,
        surface,
        headerBg,
        tintBase: rgba(0xfb, 0xf6, 0xec), // #FBF6EC warm ivory paper
        tintWeight: 0.22,
      };
    }
    default: {
      const surface = rgba(0xff, 0xff, 0xff);
      const subtle = rgba(0xf8, 0xfa, 0xfc);
      const border = rgba(0xe2, 0xe8, 0xf0);
      const headerBg =
        style === "classic" ? blendRGBA(subtle, border, 0.35) : subtle;
      return {
        theme: "light",
        dark: false,
        surface,
        headerBg,
        tintBase: surface,
        tintWeight: 0,
      };
    }
  }
}

export function getThemeChrome(
  themeRaw?: string | null,
  styleRaw?: string | null
): ThemeChrome {
  const theme = normalizeReportTheme(themeRaw);
  const style = normalizeReportStyle(styleRaw);
  const surf = surfaceSpecFor(theme, style);
  switch (theme) {
    case "dark":
      return {
        theme,
        dark: true,
        paper: "#090E17",
        surface: rgbaToHex(surf.surface),
        surfaceSubtle: "#192D3D",
        headerBg: rgbaToHex(surf.headerBg),
        rowStripe: "#121A29",
        plotBg: "#0C121D",
        rule: "#1B2536",
        border: "#243045",
        borderStrong: "#355367",
        ink: "#F3F6FA",
        inkSecondary: "#CFD8E3",
        muted: "#9FB0C6",
        accent: "#38BDF8",
        accent2: "#2DD4BF",
        success: "#34D399",
        partial: "#FBBF24",
        restricted: "#FB923C",
        failure: "#FB7185",
        okBg: "#0B2922",
        okBorder: "#165242",
        okFg: "#6EE7B7",
        dnsBg: "#0D2536",
        dnsBorder: "#1B4D6B",
        dnsFg: "#7DD3FC",
        warnBg: "#2A200C",
        warnBorder: "#594112",
        warnFg: "#FCD34D",
        restrictedBg: "#2C1910",
        restrictedBorder: "#5E3219",
        restrictedFg: "#FDBA74",
        badBg: "#30111B",
        badBorder: "#632033",
        badFg: "#FB7185",
      };
    case "ocean":
      return {
        theme,
        dark: true,
        paper: "#06131A",
        surface: rgbaToHex(surf.surface),
        surfaceSubtle: "#102633",
        headerBg: rgbaToHex(surf.headerBg),
        rowStripe: "#0D212D",
        plotBg: "#081720",
        rule: "#143140",
        border: "#1B3F52",
        borderStrong: "#295870",
        ink: "#F0FDFE",
        inkSecondary: "#C2EAFB",
        muted: "#97C6D9",
        accent: "#2DD4BF",
        accent2: "#22D3EE",
        success: "#34D399",
        partial: "#FCD34D",
        restricted: "#FB923C",
        failure: "#FB7185",
        okBg: "#0A2E2A",
        okBorder: "#155A4E",
        okFg: "#6EE7B7",
        dnsBg: "#0A2C3B",
        dnsBorder: "#175973",
        dnsFg: "#67E8F9",
        warnBg: "#2A220C",
        warnBorder: "#5A4614",
        warnFg: "#FDE047",
        restrictedBg: "#2E1B12",
        restrictedBorder: "#60351B",
        restrictedFg: "#FDBA74",
        badBg: "#31121E",
        badBorder: "#652236",
        badFg: "#FB7185",
      };
    case "paper":
      return {
        theme,
        dark: false,
        paper: "#F4F0E8",
        surface: rgbaToHex(surf.surface),
        surfaceSubtle: "#F6F2EA",
        headerBg: rgbaToHex(surf.headerBg),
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
        success: "#15803D",
        partial: "#B45309",
        restricted: "#C2410C",
        failure: "#BE123C",
        okBg: "#EEF6F0",
        okBorder: "#C2DFCA",
        okFg: "#146131",
        dnsBg: "#EDF4F7",
        dnsBorder: "#C0DAE4",
        dnsFg: "#115A72",
        warnBg: "#FBF4E5",
        warnBorder: "#ECD6A4",
        warnFg: "#8C470A",
        restrictedBg: "#FAF0E6",
        restrictedBorder: "#EFCBB0",
        restrictedFg: "#943914",
        badBg: "#F9EAEE",
        badBorder: "#EBB2BF",
        badFg: "#9B1237",
      };
    default:
      return {
        theme: "light",
        dark: false,
        paper: "#F5F7FA",
        surface: rgbaToHex(surf.surface),
        surfaceSubtle: "#F8FAFC",
        headerBg: rgbaToHex(surf.headerBg),
        rowStripe: "#FAFBFC",
        plotBg: "#F8FAFC",
        rule: "#EEF2F6",
        border: "#E2E8F0",
        borderStrong: "#CBD5E1",
        ink: "#0B1220",
        inkSecondary: "#364152",
        muted: "#475569",
        accent: "#0F6E82",
        accent2: "#1D6FA5",
        success: "#059669",
        partial: "#D97706",
        restricted: "#C2410C",
        failure: "#E11D48",
        okBg: "#EDF8F2",
        okBorder: "#BFE8D2",
        okFg: "#0A664A",
        dnsBg: "#EEF6FA",
        dnsBorder: "#C4E0EC",
        dnsFg: "#0E5B78",
        warnBg: "#FCF7EB",
        warnBorder: "#EFE0B8",
        warnFg: "#8F4E08",
        restrictedBg: "#FAF3EC",
        restrictedBorder: "#EED3BC",
        restrictedFg: "#9A4117",
        badBg: "#FAECF0",
        badBorder: "#EEB8C4",
        badFg: "#9F1239",
      };
  }
}

// Canonical 7-stop anchor curves in OKLCH mirroring internal/report/color_scales.go
const PRESET_DEFAULT_LATENCY_STOPS: readonly OKLCH[] = [
  { L: 0.62, C: 0.145, H: 162 },
  { L: 0.66, C: 0.155, H: 145 },
  { L: 0.71, C: 0.16, H: 124 },
  { L: 0.75, C: 0.16, H: 82 },
  { L: 0.68, C: 0.175, H: 52 },
  { L: 0.6, C: 0.195, H: 24 },
  { L: 0.51, C: 0.195, H: 14 },
];

const PRESET_DEFAULT_SPEED_STOPS: readonly OKLCH[] = [
  { L: 0.62, C: 0.025, H: 250 },
  { L: 0.68, C: 0.115, H: 168 },
  { L: 0.64, C: 0.13, H: 184 },
  { L: 0.63, C: 0.145, H: 210 },
  { L: 0.6, C: 0.155, H: 242 },
  { L: 0.56, C: 0.175, H: 272 },
  { L: 0.54, C: 0.195, H: 302 },
];

const PRESET_VIVID_LATENCY_STOPS: readonly OKLCH[] = [
  { L: 0.6, C: 0.165, H: 160 },
  { L: 0.64, C: 0.175, H: 142 },
  { L: 0.69, C: 0.18, H: 118 },
  { L: 0.73, C: 0.175, H: 80 },
  { L: 0.66, C: 0.195, H: 50 },
  { L: 0.58, C: 0.215, H: 24 },
  { L: 0.49, C: 0.215, H: 12 },
];

const PRESET_VIVID_SPEED_STOPS: readonly OKLCH[] = [
  { L: 0.62, C: 0.025, H: 250 },
  { L: 0.64, C: 0.145, H: 234 },
  { L: 0.62, C: 0.155, H: 160 },
  { L: 0.74, C: 0.17, H: 86 },
  { L: 0.66, C: 0.19, H: 48 },
  { L: 0.57, C: 0.205, H: 345 },
  { L: 0.52, C: 0.22, H: 325 },
];

const PRESET_OCEAN_LATENCY_STOPS: readonly OKLCH[] = [
  { L: 0.64, C: 0.13, H: 192 },
  { L: 0.63, C: 0.135, H: 218 },
  { L: 0.62, C: 0.135, H: 242 },
  { L: 0.74, C: 0.13, H: 90 },
  { L: 0.68, C: 0.16, H: 64 },
  { L: 0.6, C: 0.175, H: 40 },
  { L: 0.52, C: 0.185, H: 22 },
];

const PRESET_OCEAN_SPEED_STOPS: readonly OKLCH[] = [
  { L: 0.64, C: 0.025, H: 215 },
  { L: 0.68, C: 0.095, H: 196 },
  { L: 0.64, C: 0.115, H: 208 },
  { L: 0.6, C: 0.135, H: 222 },
  { L: 0.56, C: 0.155, H: 236 },
  { L: 0.52, C: 0.17, H: 250 },
  { L: 0.48, C: 0.185, H: 264 },
];

const LOSS_TIER_STOPS: readonly OKLCH[] = [
  { L: 0.62, C: 0.145, H: 162 },
  { L: 0.71, C: 0.155, H: 124 },
  { L: 0.68, C: 0.175, H: 52 },
  { L: 0.56, C: 0.2, H: 18 },
];

const RATE_TIER_STOPS: readonly OKLCH[] = [
  { L: 0.62, C: 0.145, H: 162 },
  { L: 0.7, C: 0.15, H: 126 },
  { L: 0.69, C: 0.17, H: 62 },
  { L: 0.56, C: 0.2, H: 18 },
];

function monoChipBaseRGBA(chip: string): RGBA | null {
  switch (chip) {
    case "emerald":
      return rgba(0x10, 0xb9, 0x81);
    case "teal":
      return rgba(0x14, 0xb8, 0xa6);
    case "sky":
      return rgba(0x02, 0x84, 0xc7);
    case "violet":
      return rgba(0x93, 0x33, 0xea);
    case "amber":
      return rgba(0xd9, 0x77, 0x06);
    case "orange":
      return rgba(0xf9, 0x73, 0x16);
    case "rose":
      return rgba(0xe1, 0x1d, 0x48);
    default:
      return null;
  }
}

export function sanitizeCustomLatencyThresholds(
  th?: readonly number[] | null
): number[] | null {
  if (
    !Array.isArray(th) ||
    th.length < MIN_CUSTOM_THRESHOLDS ||
    th.length > MAX_CUSTOM_THRESHOLDS
  ) {
    return null;
  }
  const out: number[] = [];
  for (let i = 0; i < th.length; i++) {
    const v = th[i];
    if (!Number.isInteger(v) || v <= 0 || v > 60000) return null;
    if (i > 0 && v <= th[i - 1]) return null;
    out.push(v);
  }
  return out;
}

export function sanitizeCustomSpeedThresholds(
  th?: readonly number[] | null
): number[] | null {
  if (
    !Array.isArray(th) ||
    th.length < MIN_CUSTOM_THRESHOLDS ||
    th.length > MAX_CUSTOM_THRESHOLDS
  ) {
    return null;
  }
  const out: number[] = [];
  for (let i = 0; i < th.length; i++) {
    const v = th[i];
    if (!Number.isFinite(v) || v <= 0 || v > 100000) return null;
    if (i > 0 && v <= th[i - 1]) return null;
    out.push(v);
  }
  return out;
}

function presetLatencyStops(preset: ReportColorPreset): readonly OKLCH[] {
  switch (preset) {
    case "vivid":
      return PRESET_VIVID_LATENCY_STOPS;
    case "ocean_grad":
      return PRESET_OCEAN_LATENCY_STOPS;
    default:
      return PRESET_DEFAULT_LATENCY_STOPS;
  }
}

function presetSpeedStops(preset: ReportColorPreset): readonly OKLCH[] {
  switch (preset) {
    case "vivid":
      return PRESET_VIVID_SPEED_STOPS;
    case "ocean_grad":
      return PRESET_OCEAN_SPEED_STOPS;
    default:
      return PRESET_DEFAULT_SPEED_STOPS;
  }
}

function toHeatCell(bg: RGBA, fg: RGBA, bar: RGBA, barTop: RGBA): HeatCell {
  return {
    bg: rgbaToHex(bg),
    fg: rgbaToHex(fg),
    bar: rgbaToHex(bar),
    barTop: rgbaToHex(barTop),
  };
}

function synthesizePresetCell(
  stop: OKLCH,
  index: number,
  total: number,
  kind: "latency" | "speed" | "loss",
  preset: ReportColorPreset,
  style: ReportStyle,
  surf: ThemeSurfaceSpec
): HeatCell {
  const frac = total > 1 ? index / (total - 1) : 0;
  const isNeutral = stop.C < 0.04;

  let bar: RGBA;
  let barTop: RGBA;
  if (!surf.dark) {
    const barL = clampRange(stop.L, 0.48, 0.72);
    bar = oklchToRGBA(barL, stop.C, stop.H);
    barTop = oklchToRGBA(
      clampRange(barL - 0.11, 0.34, 0.6),
      stop.C * 1.05,
      stop.H
    );
  } else {
    const barL = clampRange(stop.L + 0.04, 0.54, 0.78);
    bar = oklchToRGBA(barL, stop.C * 0.95, stop.H);
    barTop = oklchToRGBA(
      clampRange(barL + 0.15, 0.68, 0.9),
      stop.C * 0.85,
      stop.H
    );
  }

  if (preset === "high_contrast") {
    const bg = surf.surface;
    let fg: RGBA;
    if (!surf.dark) {
      const fgC = isNeutral ? 0.025 : stop.C * 0.95;
      fg = oklchToRGBA(0.34, fgC, stop.H);
    } else {
      const fgC = isNeutral ? 0.02 : stop.C * 0.82;
      fg = oklchToRGBA(0.84, fgC, stop.H);
    }
    fg = ensureFgContrastMulti(fg, [bg, surf.surface, surf.headerBg], 7.0);
    return toHeatCell(bg, fg, bar, barTop);
  }

  const isVivid = preset === "vivid";
  let bg: RGBA;
  let fg: RGBA;
  if (!surf.dark) {
    let bgL = 0.958;
    let bgC = Math.min(0.048, stop.C * 0.28);
    let fgL = 0.38;
    if (isVivid) {
      bgL = 0.942;
      bgC = Math.min(0.072, stop.C * 0.42);
      fgL = 0.35;
    }
    if (isNeutral) {
      bgL = 0.956;
      bgC = 0.008;
    }
    bg = oklchToRGBA(bgL, bgC, stop.H);
    if (surf.tintWeight > 0) {
      bg = blendRGBA(bg, surf.tintBase, surf.tintWeight);
    }
    const fgC = isNeutral ? 0.025 : Math.min(0.155, stop.C * 0.9);
    fg = oklchToRGBA(fgL, fgC, stop.H);
  } else {
    let bgL = 0.23;
    let bgC = Math.min(0.054, stop.C * 0.32);
    let fgL = 0.82;
    if (isVivid) {
      bgL = 0.25;
      bgC = Math.min(0.076, stop.C * 0.45);
      fgL = 0.84;
    }
    if (isNeutral) {
      bgL = 0.222;
      bgC = 0.01;
    }
    bg = oklchToRGBA(bgL, bgC, stop.H);
    if (surf.tintWeight > 0) {
      bg = blendRGBA(bg, surf.tintBase, surf.tintWeight);
    }
    const fgC = isNeutral ? 0.02 : Math.min(0.14, stop.C * 0.78);
    fg = oklchToRGBA(fgL, fgC, stop.H);
  }

  // Match the renderer’s progressively stronger tint for higher tiers.
  bg = blendRGBA(surf.surface, bg, 0.42 + 0.58 * frac);
  if (style === "classic") {
    if (!surf.dark) {
      fg = rgba(0x0b, 0x12, 0x20); // #0B1220
      const alpha = kind === "speed" ? 0.18 + 0.32 * frac : 0.24 + 0.14 * frac;
      bg = blendRGBA(bg, bar, alpha);
      if (surf.tintWeight > 0) {
        bg = blendRGBA(bg, surf.tintBase, surf.tintWeight * 0.5);
      }
      bg = ensureBgContrast(bg, fg, 4.5);
    } else {
      fg = rgba(0xf8, 0xfa, 0xfc); // #F8FAFC
      const alpha = kind === "speed" ? 0.2 + 0.18 * frac : 0.24 + 0.12 * frac;
      bg = blendRGBA(bg, bar, alpha);
      if (surf.tintWeight > 0) {
        bg = blendRGBA(bg, surf.tintBase, surf.tintWeight * 0.5);
      }
      bg = ensureBgContrast(bg, fg, 4.5);
    }
  } else if (style === "minimal") {
    bg = blendRGBA(surf.surface, bg, 0.18);
    fg = ensureFgContrastMulti(fg, [bg, surf.surface, surf.headerBg], 4.5);
  } else {
    fg = ensureFgContrastMulti(fg, [bg, surf.surface, surf.headerBg], 4.5);
  }

  return toHeatCell(bg, fg, bar, barTop);
}

function buildPresetScale(
  stops: readonly OKLCH[],
  count: number,
  kind: "latency" | "speed" | "loss",
  preset: ReportColorPreset,
  style: ReportStyle,
  surf: ThemeSurfaceSpec
): HeatCell[] {
  const sampled = resampleStops(stops, count);
  return sampled.map((stop, i) =>
    synthesizePresetCell(stop, i, sampled.length, kind, preset, style, surf)
  );
}

function buildMonoScale(
  chip: string,
  count: number,
  kind: "latency" | "speed",
  preset: ReportColorPreset,
  style: ReportStyle,
  surf: ThemeSurfaceSpec
): HeatCell[] {
  const baseRGBA = monoChipBaseRGBA(chip);
  if (!baseRGBA) {
    return kind === "speed"
      ? buildPresetScale(presetSpeedStops(preset), count, kind, preset, style, surf)
      : buildPresetScale(presetLatencyStops(preset), count, kind, preset, style, surf);
  }
  const base = rgbaToOKLCH(baseRGBA);
  const reverse = kind === "latency" && isPositiveLatencyChip(chip);

  const cells: HeatCell[] = [];
  for (let i = 0; i < count; i++) {
    const frac = count > 1 ? i / (count - 1) : 0;
    const t = reverse ? 1.0 - frac : frac;
    const h = (((base.H + (t - 0.5) * 6.0) % 360) + 360) % 360;

    let bar: RGBA;
    let barTop: RGBA;
    if (!surf.dark) {
      const barL = 0.8 - 0.3 * t;
      const barC = base.C * (0.34 + 0.56 * t);
      bar = oklchToRGBA(barL, barC, h);
      barTop = oklchToRGBA(clampRange(barL - 0.1, 0.32, 0.7), barC * 1.05, h);
    } else {
      const barL = 0.44 + 0.3 * t;
      const barC = base.C * (0.34 + 0.56 * t);
      bar = oklchToRGBA(barL, barC, h);
      barTop = oklchToRGBA(clampRange(barL + 0.12, 0.56, 0.9), barC * 0.92, h);
    }

    if (preset === "high_contrast") {
      const bg = surf.surface;
      let fg: RGBA;
      if (!surf.dark) {
        fg = oklchToRGBA(0.42 - 0.17 * t, base.C * (0.25 + 0.75 * t), h);
      } else {
        fg = oklchToRGBA(0.74 + 0.19 * t, base.C * (0.25 + 0.75 * t), h);
      }
      fg = ensureFgContrastMulti(fg, [bg, surf.surface, surf.headerBg], 7.0);
      cells.push(toHeatCell(bg, fg, bar, barTop));
      continue;
    }

    let bg: RGBA;
    let fg: RGBA;
    if (!surf.dark) {
      const bgL = 0.976 - 0.064 * t;
      const bgC = Math.min(0.064, base.C * (0.07 + 0.28 * t));
      bg = oklchToRGBA(bgL, bgC, h);
      if (surf.tintWeight > 0) {
        bg = blendRGBA(bg, surf.tintBase, surf.tintWeight * (1.0 - 0.35 * t));
      }
      fg = oklchToRGBA(0.44 - 0.14 * t, base.C * (0.4 + 0.62 * t), h);
    } else {
      const bgL = 0.19 + 0.09 * t;
      const bgC = Math.min(0.068, base.C * (0.08 + 0.32 * t));
      bg = oklchToRGBA(bgL, bgC, h);
      if (surf.tintWeight > 0) {
        bg = blendRGBA(bg, surf.tintBase, surf.tintWeight * (1.0 - 0.35 * t));
      }
      fg = oklchToRGBA(0.75 + 0.15 * t, base.C * (0.38 + 0.58 * t), h);
    }

    if (style === "classic") {
      if (!surf.dark) {
        fg = rgba(0x0b, 0x12, 0x20);
        bg = blendRGBA(bg, bar, 0.15 + 0.28 * t);
        if (surf.tintWeight > 0) {
          bg = blendRGBA(bg, surf.tintBase, surf.tintWeight * 0.45);
        }
        bg = ensureBgContrast(bg, fg, 4.5);
      } else {
        fg = rgba(0xf8, 0xfa, 0xfc);
        bg = blendRGBA(bg, bar, 0.15 + 0.28 * t);
        if (surf.tintWeight > 0) {
          bg = blendRGBA(bg, surf.tintBase, surf.tintWeight * 0.45);
        }
        bg = ensureBgContrast(bg, fg, 4.5);
      }
    } else if (style === "minimal") {
      bg = blendRGBA(surf.surface, bg, 0.12);
      fg = ensureFgContrastMulti(fg, [bg, surf.surface, surf.headerBg], 4.5);
    } else {
      fg = ensureFgContrastMulti(fg, [bg, surf.surface, surf.headerBg], 4.5);
    }

    cells.push(toHeatCell(bg, fg, bar, barTop));
  }
  return cells;
}

function buildRateTones(
  preset: ReportColorPreset,
  surf: ThemeSurfaceSpec
): string[] {
  const minCR = preset === "high_contrast" ? 7.0 : 4.5;
  const bgs = [surf.surface, surf.headerBg];
  return RATE_TIER_STOPS.map((stop) => {
    const fg = !surf.dark
      ? oklchToRGBA(0.38, Math.min(0.155, stop.C * 0.92), stop.H)
      : oklchToRGBA(0.82, Math.min(0.145, stop.C * 0.8), stop.H);
    return rgbaToHex(ensureFgContrastMulti(fg, bgs, minCR));
  });
}

/**
 * resolveColorScales computes the complete, contrast-guaranteed color scales
 * for the given specification, producing identical sRGB #RRGGBB outputs to Go
 * internal/report/color_scales.go.
 */
export function resolveColorScales(spec: ColorScaleSpec = {}): ResolvedColorScales {
  const theme = normalizeReportTheme(spec.theme);
  const style = normalizeReportStyle(spec.style);
  const preset = normalizeReportColorPreset(spec.preset);
  const latencyColor = normalizeReportLatencyColor(spec.latencyColor);
  const speedColor = normalizeReportSpeedColor(spec.speedColor);
  const scaleTiers = normalizeScaleTiers(spec.scaleTiers);

  const latencyThresholds =
    sanitizeCustomLatencyThresholds(spec.latencyThresholds) ??
    defaultLatencyThresholds(scaleTiers);
  const speedThresholds =
    sanitizeCustomSpeedThresholds(spec.speedThresholds) ??
    defaultSpeedThresholds(scaleTiers);

  const surf = surfaceSpecFor(theme, style);
  const latCount = latencyThresholds.length + 1;
  const spdCount = speedThresholds.length + 1;

  const latencyCells =
    latencyColor !== "follow"
      ? buildMonoScale(latencyColor, latCount, "latency", preset, style, surf)
      : buildPresetScale(
          presetLatencyStops(preset),
          latCount,
          "latency",
          preset,
          style,
          surf
        );

  const speedCells =
    speedColor !== "follow"
      ? buildMonoScale(speedColor, spdCount, "speed", preset, style, surf)
      : buildPresetScale(
          presetSpeedStops(preset),
          spdCount,
          "speed",
          preset,
          style,
          surf
        );

  const lossCells = buildPresetScale(
    LOSS_TIER_STOPS,
    LOSS_TIER_STOPS.length,
    "loss",
    preset,
    style,
    surf
  );
  const rateTones = buildRateTones(preset, surf);

  return {
    theme,
    style,
    preset,
    latencyColor,
    speedColor,
    scaleTiers,
    latencyThresholds,
    speedThresholds,
    latencyCells,
    speedCells,
    lossCells,
    rateTones,
    tintCells: style !== "minimal" && preset !== "high_contrast",
    chrome: getThemeChrome(theme, style),
  };
}

/**
 * mergeReportPreferences overlays non-empty fields from `overlay` onto `base`,
 * strictly mirroring Go `internal/model/render.go` `ReportPreferences.Merge`:
 * - When `overlay` specifies an explicit valid `scale_tiers` (7 or 9), any
 *   inherited `latency_thresholds` / `speed_thresholds` from `base` are cleared
 *   unless `overlay` supplies its own non-empty custom thresholds for that axis.
 * - When `overlay` omits `scale_tiers` (or passes 0 / invalid), inherited
 *   custom thresholds from `base` are preserved unless `overlay` replaces them.
 * - Explicit empty `hide_columns: []` replaces `base.hide_columns`, while empty
 *   threshold arrays are ignored (matching Go `len(ov.*Thresholds) > 0`).
 * - Arrays are shallow-cloned so mutating the returned object never aliases inputs.
 */
export function mergeReportPreferences<T extends ReportColorPrefsLike>(
  base?: T | null,
  overlay?: Partial<T> | null
): T {
  const out: Record<string, unknown> = {};
  if (base) {
    for (const [k, v] of Object.entries(base)) {
      if (v === undefined) continue;
      out[k] = Array.isArray(v) ? [...v] : v;
    }
  }
  if (!overlay) return out as T;

  const hasValidOverlayTiers =
    overlay.scale_tiers === 7 || overlay.scale_tiers === 9;
  const hasOverlayLatencyThresholds =
    Array.isArray(overlay.latency_thresholds) &&
    overlay.latency_thresholds.length > 0;
  const hasOverlaySpeedThresholds =
    Array.isArray(overlay.speed_thresholds) &&
    overlay.speed_thresholds.length > 0;

  for (const [k, v] of Object.entries(overlay)) {
    if (v === undefined || v === null) continue;
    if (typeof v === "string" && v.trim() === "") continue;
    if (typeof v === "number" && v === 0) continue;
    if (k === "scale_tiers" && v !== 7 && v !== 9) continue;
    if (Array.isArray(v) && v.length === 0 && k !== "hide_columns") continue;
    out[k] = Array.isArray(v) ? [...v] : v;
  }

  if (hasValidOverlayTiers) {
    if (!hasOverlayLatencyThresholds) {
      delete out.latency_thresholds;
    }
    if (!hasOverlaySpeedThresholds) {
      delete out.speed_thresholds;
    }
  }

  return out as T;
}

/**
 * resolveWebColorConfig resolves effective ReportPreferences against the active
 * Web UI light/dark chrome so Web/Mini App/SharePage tables and charts follow
 * the task's active color preset, monochrome overrides, style, and thresholds
 * while maintaining guaranteed contrast against the page theme.
 */
export function resolveWebColorConfig(
  prefs?: ReportColorPrefsLike | null,
  webTheme: "light" | "dark" | string = "light"
): ResolvedColorScales {
  const effectiveTheme: ReportTheme =
    String(webTheme || "").toLowerCase() === "dark" ? "dark" : "light";
  return resolveColorScales({
    theme: effectiveTheme,
    style: prefs?.style,
    preset: prefs?.color_preset,
    latencyColor: prefs?.latency_color,
    speedColor: prefs?.speed_color,
    scaleTiers: prefs?.scale_tiers,
    latencyThresholds: prefs?.latency_thresholds,
    speedThresholds: prefs?.speed_thresholds,
  });
}

export const DEFAULT_LIGHT_COLOR_SCALES: ResolvedColorScales =
  resolveColorScales({ theme: "light", style: "modern", preset: "default", scaleTiers: 7 });

export const DEFAULT_DARK_COLOR_SCALES: ResolvedColorScales =
  resolveColorScales({ theme: "dark", style: "modern", preset: "default", scaleTiers: 7 });

export function latencyBucket(
  ms: number,
  thresholds: readonly number[] = DEFAULT_LATENCY_THRESHOLDS_7
): number {
  const th =
    thresholds.length >= MIN_CUSTOM_THRESHOLDS
      ? thresholds
      : DEFAULT_LATENCY_THRESHOLDS_7;
  if (!Number.isFinite(ms)) {
    return ms === Number.POSITIVE_INFINITY ? th.length : 0;
  }
  if (ms <= 0) return 0;
  for (let i = 0; i < th.length; i++) {
    if (ms < th[i]) return i;
  }
  return th.length;
}

export function speedBucket(
  mbps: number,
  thresholds: readonly number[] = DEFAULT_SPEED_THRESHOLDS_7
): number {
  const th =
    thresholds.length >= MIN_CUSTOM_THRESHOLDS
      ? thresholds
      : DEFAULT_SPEED_THRESHOLDS_7;
  if (!Number.isFinite(mbps)) {
    return mbps === Number.POSITIVE_INFINITY ? th.length : 0;
  }
  if (mbps <= 0) return 0;
  for (let i = 0; i < th.length; i++) {
    if (mbps < th[i]) return i;
  }
  return th.length;
}

/**
 * lossBucket maps a packet loss percentage to the 4-tier industry-standard scale:
 *   0: 0% (clean)
 *   1: (0%, 1%] (mild)
 *   2: (1%, 5%] (warning)
 *   3: > 5% (severe)
 */
export function lossBucket(pct: number): number {
  if (!Number.isFinite(pct)) {
    return pct === Number.POSITIVE_INFINITY ? 3 : 0;
  }
  if (pct <= 0) return 0;
  if (pct > 5.0) return 3;
  if (pct > 1.0) return 2;
  return 1;
}

/**
 * rateBucket maps an availability percentage [0..100] to the 4-tier scale:
 *   0: >= 90% (excellent emerald)
 *   1: 70-89% (soft lime)
 *   2: 50-69% (amber orange)
 *   3: < 50% (crimson rose)
 */
export function rateBucket(pct: number): number {
  if (!Number.isFinite(pct)) {
    return pct === Number.POSITIVE_INFINITY ? 0 : 3;
  }
  if (pct < 50.0) return 3;
  if (pct >= 90.0) return 0;
  if (pct >= 70.0) return 1;
  return 2;
}

export function getLatencyCell(
  scales: ResolvedColorScales,
  ms: number
): HeatCell {
  const idx = latencyBucket(ms, scales.latencyThresholds);
  return scales.latencyCells[Math.min(idx, scales.latencyCells.length - 1)];
}

export function getSpeedCell(
  scales: ResolvedColorScales,
  mbps: number
): HeatCell {
  const idx = speedBucket(mbps, scales.speedThresholds);
  return scales.speedCells[Math.min(idx, scales.speedCells.length - 1)];
}

export function getLossCell(scales: ResolvedColorScales, pct: number): HeatCell {
  const idx = lossBucket(pct);
  return scales.lossCells[Math.min(idx, scales.lossCells.length - 1)];
}

export function getRateTone(scales: ResolvedColorScales, pct: number): string {
  const idx = rateBucket(pct);
  return scales.rateTones[Math.min(idx, scales.rateTones.length - 1)];
}

// --- Pure OKLCH / sRGB / WCAG 2.1 math (zero external dependencies) ---

function clamp01(v: number): number {
  if (v <= 0) return 0;
  if (v >= 1) return 1;
  return v;
}

function clampRange(v: number, lo: number, hi: number): number {
  if (v < lo) return lo;
  if (v > hi) return hi;
  return v;
}

function srgbToLinear(c: number): number {
  if (c <= 0.04045) return c / 12.92;
  return Math.pow((c + 0.055) / 1.055, 2.4);
}

function linearToSRGB(c: number): number {
  if (c <= 0) return 0;
  if (c >= 1) return 1;
  if (c <= 0.0031308) return 12.92 * c;
  return 1.055 * Math.pow(c, 1.0 / 2.4) - 0.055;
}

export function rgbaToOKLCH(c: RGBA): OKLCH {
  const r = srgbToLinear(c.r / 255.0);
  const g = srgbToLinear(c.g / 255.0);
  const b = srgbToLinear(c.b / 255.0);

  const l = 0.4122214708 * r + 0.5363325363 * g + 0.0514459929 * b;
  const m = 0.2119034982 * r + 0.6806995451 * g + 0.1073969566 * b;
  const s = 0.0883024619 * r + 0.2817188376 * g + 0.6299787005 * b;

  const l_ = Math.cbrt(l);
  const m_ = Math.cbrt(m);
  const s_ = Math.cbrt(s);

  const L = 0.2104542553 * l_ + 0.793617785 * m_ - 0.0040720468 * s_;
  const a = 1.9779984951 * l_ - 2.428592205 * m_ + 0.4505937099 * s_;
  const bLab = 0.0259040371 * l_ + 0.7827717662 * m_ - 0.808675766 * s_;

  const C = Math.hypot(a, bLab);
  let H = (Math.atan2(bLab, a) * 180.0) / Math.PI;
  if (H < 0) H += 360.0;
  return { L, C, H };
}

function oklchToLinearSRGB(L: number, C: number, H: number): [number, number, number] {
  const hRad = (H * Math.PI) / 180.0;
  const a = C * Math.cos(hRad);
  const bLab = C * Math.sin(hRad);

  const l_ = L + 0.3963377774 * a + 0.2158037573 * bLab;
  const m_ = L - 0.1055613458 * a - 0.0638541728 * bLab;
  const s_ = L - 0.0894841775 * a - 1.291485548 * bLab;

  const l = l_ * l_ * l_;
  const m = m_ * m_ * m_;
  const s = s_ * s_ * s_;

  const r = +4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s;
  const g = -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s;
  const b = -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s;
  return [r, g, b];
}

function linearInGamut(r: number, g: number, b: number): boolean {
  const eps = 1e-6;
  return (
    r >= -eps &&
    r <= 1 + eps &&
    g >= -eps &&
    g <= 1 + eps &&
    b >= -eps &&
    b <= 1 + eps
  );
}

export function oklchToRGBA(L: number, C: number, H: number): RGBA {
  const cl = clamp01(L);
  const cc = C < 0 ? 0 : C;
  let [r, g, b] = oklchToLinearSRGB(cl, cc, H);
  if (!linearInGamut(r, g, b)) {
    let lo = 0.0;
    let hi = cc;
    for (let i = 0; i < 16; i++) {
      const mid = (lo + hi) * 0.5;
      const [mr, mg, mb] = oklchToLinearSRGB(cl, mid, H);
      if (linearInGamut(mr, mg, mb)) {
        lo = mid;
      } else {
        hi = mid;
      }
    }
    [r, g, b] = oklchToLinearSRGB(cl, lo, H);
  }
  return {
    r: Math.round(linearToSRGB(clamp01(r)) * 255.0),
    g: Math.round(linearToSRGB(clamp01(g)) * 255.0),
    b: Math.round(linearToSRGB(clamp01(b)) * 255.0),
    a: 255,
  };
}

function interpolateOKLCH(a: OKLCH, b: OKLCH, t: number): OKLCH {
  if (t <= 0) return a;
  if (t >= 1) return b;
  const dh = ((((b.H - a.H + 540.0) % 360.0) + 360.0) % 360.0) - 180.0;
  if (a.C < 0.04 || b.C < 0.04 || Math.abs(dh) > 110.0) {
    const aRad = (a.H * Math.PI) / 180.0;
    const bRad = (b.H * Math.PI) / 180.0;
    const aa = a.C * Math.cos(aRad);
    const ab = a.C * Math.sin(aRad);
    const ba = b.C * Math.cos(bRad);
    const bb = b.C * Math.sin(bRad);
    const L = a.L + (b.L - a.L) * t;
    const ca = aa + (ba - aa) * t;
    const cb = ab + (bb - ab) * t;
    const C = Math.hypot(ca, cb);
    let H = (Math.atan2(cb, ca) * 180.0) / Math.PI;
    if (H < 0) H += 360.0;
    return { L, C, H };
  }
  const H = (((a.H + dh * t) % 360.0) + 360.0) % 360.0;
  return {
    L: a.L + (b.L - a.L) * t,
    C: a.C + (b.C - a.C) * t,
    H,
  };
}

function resampleStops(stops: readonly OKLCH[], count: number): OKLCH[] {
  if (count <= 0 || stops.length === 0) return [];
  if (count === 1 || stops.length === 1) return [stops[0]];
  const out: OKLCH[] = [];
  const maxIdx = stops.length - 1;
  for (let i = 0; i < count; i++) {
    const pos = (i * maxIdx) / (count - 1);
    const idx = Math.floor(pos);
    if (idx >= stops.length - 1) {
      out.push(stops[stops.length - 1]);
      continue;
    }
    const frac = pos - idx;
    out.push(interpolateOKLCH(stops[idx], stops[idx + 1], frac));
  }
  return out;
}

function relLuminance(c: RGBA): number {
  const r = srgbToLinear(c.r / 255.0);
  const g = srgbToLinear(c.g / 255.0);
  const b = srgbToLinear(c.b / 255.0);
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

export function contrastRatioRGBA(a: RGBA, b: RGBA): number {
  let l1 = relLuminance(a);
  let l2 = relLuminance(b);
  if (l1 < l2) {
    const tmp = l1;
    l1 = l2;
    l2 = tmp;
  }
  return (l1 + 0.05) / (l2 + 0.05);
}

export function hexToRGBA(hex: string): RGBA {
  const clean = hex.replace(/^#/, "").trim();
  if (clean.length === 6) {
    return {
      r: Number.parseInt(clean.slice(0, 2), 16),
      g: Number.parseInt(clean.slice(2, 4), 16),
      b: Number.parseInt(clean.slice(4, 6), 16),
      a: 255,
    };
  }
  return { r: 0, g: 0, b: 0, a: 255 };
}

export function wcagContrastRatio(hexA: string, hexB: string): number {
  return contrastRatioRGBA(hexToRGBA(hexA), hexToRGBA(hexB));
}

function passesAllContrast(fg: RGBA, bgs: readonly RGBA[], minCR: number): boolean {
  for (const bg of bgs) {
    if (contrastRatioRGBA(fg, bg) < minCR) return false;
  }
  return true;
}

function ensureFgContrastMulti(
  fg: RGBA,
  bgs: readonly RGBA[],
  minCR: number
): RGBA {
  if (bgs.length === 0 || passesAllContrast(fg, bgs, minCR)) return fg;
  const isDarkBg = relLuminance(bgs[0]) <= 0.179;
  const orig = rgbaToOKLCH(fg);

  const cand = (t: number): RGBA => {
    if (isDarkBg) {
      const L = orig.L + t * (0.995 - orig.L);
      const C = orig.C * (1.0 - 0.65 * t * t);
      return oklchToRGBA(L, C, orig.H);
    }
    const L = orig.L * (1.0 - t) + 0.01 * t;
    const C = orig.C * (1.0 - 0.55 * t * t);
    return oklchToRGBA(L, C, orig.H);
  };

  if (!passesAllContrast(cand(1.0), bgs, minCR)) {
    return isDarkBg ? rgba(0xff, 0xff, 0xff) : rgba(0x00, 0x00, 0x00);
  }

  let lo = 0.0;
  let hi = 1.0;
  for (let i = 0; i < 20; i++) {
    const mid = (lo + hi) * 0.5;
    if (passesAllContrast(cand(mid), bgs, minCR)) {
      hi = mid;
    } else {
      lo = mid;
    }
  }
  return cand(hi);
}

function ensureBgContrast(bg: RGBA, fg: RGBA, minCR: number): RGBA {
  if (contrastRatioRGBA(fg, bg) >= minCR) return bg;
  const lightInk = relLuminance(fg) > 0.5;
  const orig = rgbaToOKLCH(bg);

  const cand = (t: number): RGBA => {
    if (lightInk) {
      const L = orig.L * (1.0 - t) + 0.12 * t;
      const C = orig.C * (1.0 - 0.35 * t);
      return oklchToRGBA(L, C, orig.H);
    }
    const L = orig.L + t * (0.95 - orig.L);
    const C = orig.C * (1.0 - 0.35 * t);
    return oklchToRGBA(L, C, orig.H);
  };

  if (contrastRatioRGBA(fg, cand(1.0)) < minCR) {
    return lightInk ? rgba(0x0e, 0x16, 0x24) : rgba(0xf8, 0xfa, 0xfc);
  }

  let lo = 0.0;
  let hi = 1.0;
  for (let i = 0; i < 20; i++) {
    const mid = (lo + hi) * 0.5;
    if (contrastRatioRGBA(fg, cand(mid)) >= minCR) {
      hi = mid;
    } else {
      lo = mid;
    }
  }
  return cand(hi);
}

export function rgbaToHex(c: RGBA): string {
  const hex = (v: number) =>
    Math.min(255, Math.max(0, Math.round(v)))
      .toString(16)
      .toUpperCase()
      .padStart(2, "0");
  return `#${hex(c.r)}${hex(c.g)}${hex(c.b)}`;
}
