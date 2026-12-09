import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  buildPngReportUrl,
  computeFallbackTotalPages,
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
