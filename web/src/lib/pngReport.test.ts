import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  buildPngReportUrl,
  computeFallbackTotalPages,
  mergeReportPrefsForSave,
  parsePngPaginationHeaders,
  shouldClampPageToFirst,
} from "./pngReport.ts";

describe("buildPngReportUrl", () => {
  it("always includes explicit page_size=0 and page=1 in auto-pagination mode", () => {
    const url = buildPngReportUrl("/v1/tasks/t_1/report.png", {
      theme: "dark",
      scale: 2,
      lang: "zh",
      maskIP: true,
      hideColumns: ["protocol", "entry"],
      page: 2,
      pageSize: 0,
      viewMode: "matrix",
      sortBy: "latency_asc",
      title: "HK Check",
    });
    const parsed = new URL(url, "http://localhost");
    assert.equal(parsed.pathname, "/v1/tasks/t_1/report.png");
    assert.equal(parsed.searchParams.get("page_size"), "0");
    assert.equal(parsed.searchParams.get("page"), "2");
    assert.equal(parsed.searchParams.get("theme"), "dark");
    assert.equal(parsed.searchParams.get("scale"), "2");
    assert.equal(parsed.searchParams.get("lang"), "zh");
    assert.equal(parsed.searchParams.get("mask_ip"), "true");
    assert.equal(parsed.searchParams.get("hide_columns"), "protocol,entry");
    assert.equal(parsed.searchParams.get("sort_by"), "latency_asc");
    assert.equal(parsed.searchParams.get("title"), "HK Check");
    assert.equal(parsed.searchParams.get("view"), null);
  });

  it("forces page_size=0, page=1, and view=topology when topology mode is active even if opts.pageSize > 0", () => {
    const url = buildPngReportUrl("/v1/telegram/invites/inv_1/report.png", {
      theme: "light",
      scale: 1,
      lang: "en",
      maskIP: false,
      hideColumns: [],
      page: 3,
      pageSize: 20,
      viewMode: "topology",
    });
    const parsed = new URL(url, "http://localhost");
    assert.equal(parsed.searchParams.get("view"), "topology");
    assert.equal(parsed.searchParams.get("page"), "1");
    assert.equal(parsed.searchParams.get("page_size"), "0");
  });

  it("forwards style, speed_unit, single_node_view, color_preset, mono colors, scale_tiers, and watermark query params", () => {
    const url = buildPngReportUrl("/v1/tasks/t_2/report.png", {
      theme: "ocean",
      scale: 2,
      lang: "en",
      maskIP: true,
      hideColumns: ["speed_max", "speed_series"],
      page: 1,
      pageSize: 0,
      style: "classic",
      speedUnit: "MB/s",
      singleNodeView: "table",
      colorPreset: "vivid",
      latencyColor: "emerald",
      speedColor: "rose",
      scaleTiers: 9,
      watermarkEnabled: true,
      watermarkText: "Shione Lab",
      watermarkOpacity: 15,
    });
    const parsed = new URL(url, "http://localhost");
    assert.equal(parsed.searchParams.get("style"), "classic");
    assert.equal(parsed.searchParams.get("speed_unit"), "MB/s");
    assert.equal(parsed.searchParams.get("single_node_view"), "table");
    assert.equal(parsed.searchParams.get("color_preset"), "vivid");
    assert.equal(parsed.searchParams.get("latency_color"), "emerald");
    assert.equal(parsed.searchParams.get("speed_color"), "rose");
    assert.equal(parsed.searchParams.get("scale_tiers"), "9");
    assert.equal(parsed.searchParams.get("watermark_enabled"), "true");
    assert.equal(parsed.searchParams.get("watermark_text"), "Shione Lab");
    assert.equal(parsed.searchParams.get("watermark_opacity"), "15");
    assert.equal(parsed.searchParams.get("hide_columns"), "speed_max,speed_series");

    // SharePage omits watermark options so query params stay clean
    const shareUrl = buildPngReportUrl("/v1/shares/tok/report.png", {
      theme: "light",
      scale: 2,
      lang: "zh",
      maskIP: true,
      hideColumns: [],
      page: 1,
      pageSize: 0,
      style: "modern",
      speedUnit: "Mbps",
    });
    const shareParsed = new URL(shareUrl, "http://localhost");
    assert.equal(shareParsed.searchParams.get("watermark_enabled"), null);
    // Untouched optional appearance params stay omitted so server-side
    // User/Group > Instance > Built-in precedence & admin watermarks stay intact
    const inheritedUrl = buildPngReportUrl("/v1/tasks/t_3/report.png", {
      theme: "light",
      scale: 2,
      lang: "zh",
      maskIP: true,
      hideColumns: [],
      page: 1,
      pageSize: 0,
    });
    const inheritedParsed = new URL(inheritedUrl, "http://localhost");
    assert.equal(inheritedParsed.searchParams.get("style"), null);
    assert.equal(inheritedParsed.searchParams.get("speed_unit"), null);
    assert.equal(inheritedParsed.searchParams.get("single_node_view"), null);
    assert.equal(inheritedParsed.searchParams.get("color_preset"), null);
    assert.equal(inheritedParsed.searchParams.get("latency_color"), null);
    assert.equal(inheritedParsed.searchParams.get("speed_color"), null);
    assert.equal(inheritedParsed.searchParams.get("scale_tiers"), null);
    assert.equal(inheritedParsed.searchParams.get("watermark_enabled"), null);
    assert.equal(inheritedParsed.searchParams.get("watermark_text"), null);
    assert.equal(inheritedParsed.searchParams.get("watermark_opacity"), null);
  });

  it("mergeReportPrefsForSave preserves unrelated existing report_prefs fields including mono color and scale_tiers", () => {
    const merged = mergeReportPrefsForSave(
      {
        theme: "light",
        latency_color: "emerald",
        speed_color: "violet",
        scale_tiers: 9,
        latency_thresholds: [80, 180, 320],
        speed_thresholds: [20, 80, 200],
        view_mode: "matrix",
        watermark_enabled: true,
        watermark_text: "KeepMe",
      },
      {
        theme: "dark",
        style: "classic",
        speed_unit: "MB/s",
        single_node_view: "table",
      }
    );
    assert.equal(merged.theme, "dark");
    assert.equal(merged.style, "classic");
    assert.equal(merged.speed_unit, "MB/s");
    assert.equal(merged.single_node_view, "table");
    assert.equal(merged.latency_color, "emerald");
    assert.equal(merged.speed_color, "violet");
    assert.equal(merged.scale_tiers, 9);
    assert.deepEqual(merged.latency_thresholds, [80, 180, 320]);
    assert.deepEqual(merged.speed_thresholds, [20, 80, 200]);
    assert.equal(merged.view_mode, "matrix");
    assert.equal(merged.watermark_enabled, true);
    assert.equal(merged.watermark_text, "KeepMe");
  });

  it("mergeReportPrefsForSave clears legacy custom thresholds when clearCustomThresholds is true", () => {
    const merged = mergeReportPrefsForSave(
      {
        theme: "light",
        latency_color: "emerald",
        latency_thresholds: [80, 180, 320],
        speed_thresholds: [20, 80, 200],
        view_mode: "matrix",
        watermark_text: "KeepMe",
      },
      {
        theme: "dark",
        scale_tiers: 9,
      },
      { clearCustomThresholds: true }
    );
    assert.equal(merged.theme, "dark");
    assert.equal(merged.scale_tiers, 9);
    assert.equal(merged.latency_color, "emerald");
    assert.equal(merged.view_mode, "matrix");
    assert.equal(merged.watermark_text, "KeepMe");
    assert.equal(merged.latency_thresholds, undefined);
    assert.equal(merged.speed_thresholds, undefined);
    assert.equal("latency_thresholds" in merged, false);
    assert.equal("speed_thresholds" in merged, false);
  });

  it("returns empty string when basePath is empty", () => {
    assert.equal(
      buildPngReportUrl("", {
        theme: "light",
        scale: 2,
        lang: "zh",
        maskIP: false,
        hideColumns: [],
        page: 1,
        pageSize: 0,
      }),
      ""
    );
  });
});

describe("parsePngPaginationHeaders & computeFallbackTotalPages", () => {
  it("reads server X-Report-* headers when present (including auto-pagination)", () => {
    const headers = new Headers({
      "X-Report-Total-Pages": "4",
      "X-Report-Page": "2",
      "X-Report-Page-Size": "28",
    });
    const meta = parsePngPaginationHeaders(headers, {
      totalPages: 1,
      page: 2,
      pageSize: 0,
    });
    assert.deepEqual(meta, {
      totalPages: 4,
      page: 2,
      pageSize: 28,
      hasServerMeta: true,
    });
  });

  it("falls back cleanly when headers are absent or invalid", () => {
    const metaMissing = parsePngPaginationHeaders(new Headers(), {
      totalPages: computeFallbackTotalPages(65, 20, "matrix"),
      page: 2,
      pageSize: 20,
    });
    assert.deepEqual(metaMissing, {
      totalPages: 4,
      page: 2,
      pageSize: 20,
      hasServerMeta: false,
    });

    const metaInvalid = parsePngPaginationHeaders(
      new Headers({
        "X-Report-Total-Pages": "0",
        "X-Report-Page": "abc",
      }),
      { totalPages: 3, page: 5, pageSize: 20 }
    );
    assert.deepEqual(metaInvalid, {
      totalPages: 3,
      page: 3,
      pageSize: 20,
      hasServerMeta: false,
    });
  });

  it("computes topology fallback as 1 page", () => {
    assert.equal(computeFallbackTotalPages(120, 20, "topology"), 1);
    assert.equal(computeFallbackTotalPages(120, 0, "matrix"), 1);
    assert.equal(computeFallbackTotalPages(80, 35, "matrix"), 3);
  });
});

describe("shouldClampPageToFirst", () => {
  it("clamps HTTP 400 out-of-range page when requestedPage > 1", () => {
    assert.equal(
      shouldClampPageToFirst(
        400,
        3,
        '{"error":"page out of range","code":"invalid_request"}'
      ),
      true
    );
    assert.equal(shouldClampPageToFirst(400, 2, '{"error":"页码超出范围"}'), true);
    assert.equal(shouldClampPageToFirst(400, 1, '{"error":"page out of range"}'), false);
    assert.equal(shouldClampPageToFirst(500, 2, "internal error"), false);
  });
});
