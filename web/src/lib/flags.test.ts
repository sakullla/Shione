import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  flagAtlasPosition,
  hasRegionalFlags,
  parseFlagCode,
  splitTextWithFlags,
} from "./flags.ts";

describe("flags sprite helpers", () => {
  it("canonicalizes ISO-2 codes and regional indicator flag pairs (including UK -> GB)", () => {
    assert.equal(parseFlagCode("hk"), "HK");
    assert.equal(parseFlagCode("HK"), "HK");
    assert.equal(parseFlagCode("🇭🇰"), "HK");
    assert.equal(parseFlagCode("🇺🇸"), "US");
    assert.equal(parseFlagCode("uk"), "GB");
    assert.equal(parseFlagCode("🇺🇰"), "GB");
    assert.equal(parseFlagCode("🇭\uFE0F🇰"), "HK");
    assert.equal(parseFlagCode(""), null);
    assert.equal(parseFlagCode("USA"), null);
    assert.equal(parseFlagCode("香港"), null);
  });

  it("maps codes to exact 26x26 atlas coordinates matching internal/regionflags/atlas.go", () => {
    const aa = flagAtlasPosition("AA");
    assert.deepEqual(aa, {
      code: "AA",
      row: 0,
      col: 0,
      bgPosX: "0.0000%",
      bgPosY: "0.0000%",
    });

    const hk = flagAtlasPosition("🇭🇰");
    assert.ok(hk);
    assert.equal(hk.code, "HK");
    assert.equal(hk.row, 7); // H - A
    assert.equal(hk.col, 10); // K - A
    assert.equal(hk.bgPosX, "40.0000%");
    assert.equal(hk.bgPosY, "28.0000%");

    const zz = flagAtlasPosition("ZZ");
    assert.ok(zz);
    assert.equal(zz.bgPosX, "100.0000%");
    assert.equal(zz.bgPosY, "100.0000%");
  });

  it("splits text containing multiple flags while preserving surrounding text", () => {
    assert.equal(hasRegionalFlags("Plain Node 01"), false);
    assert.equal(hasRegionalFlags("🇭🇰 香港实验性 IEPL 专线 1"), true);

    const segs = splitTextWithFlags("[ikuuu] 🇭🇰 香港 -> 🇺🇸 US");
    assert.deepEqual(segs, [
      { type: "text", value: "[ikuuu] " },
      { type: "flag", code: "HK", raw: "🇭🇰" },
      { type: "text", value: " 香港 -> " },
      { type: "flag", code: "US", raw: "🇺🇸" },
      { type: "text", value: " US" },
    ]);
  });
});
