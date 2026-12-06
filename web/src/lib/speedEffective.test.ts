import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  allowedThreadPresets,
  combineEffectiveSpeed,
  ENGINE_DEFAULT_SECONDS,
  ENGINE_DEFAULT_THREADS,
  ENGINE_MAX_THREADS,
} from "./speedEffective.ts";

describe("combineEffectiveSpeed", () => {
  it("falls back to engine defaults when nothing is configured", () => {
    const got = combineEffectiveSpeed([], null, null);
    assert.equal(got.default_download_seconds, ENGINE_DEFAULT_SECONDS);
    assert.equal(got.default_upload_seconds, ENGINE_DEFAULT_SECONDS);
    assert.equal(got.default_download_threads, ENGINE_DEFAULT_THREADS);
    assert.equal(got.default_upload_threads, ENGINE_DEFAULT_THREADS);
    assert.equal(got.max_download_threads, 0);
    assert.equal(got.max_upload_threads, 0);
  });

  it("uses selected backend overrides and narrows to smallest default & non-zero max", () => {
    const map = {
      b1: {
        default_download_seconds: 15,
        default_upload_seconds: 10,
        max_download_seconds: 30,
        max_upload_seconds: 0,
        default_download_threads: 4,
        default_upload_threads: 2,
        max_download_threads: 16,
        max_upload_threads: 8,
      },
      b2: {
        default_download_seconds: 10,
        default_upload_seconds: 15,
        max_download_seconds: 0,
        max_upload_seconds: 20,
        default_download_threads: 2,
        default_upload_threads: 4,
        max_download_threads: 8,
        max_upload_threads: 0,
      },
    };
    const combined = combineEffectiveSpeed(["b1", "b2"], map, null);
    assert.equal(combined.default_download_seconds, 10);
    assert.equal(combined.default_upload_seconds, 10);
    assert.equal(combined.max_download_seconds, 30);
    assert.equal(combined.max_upload_seconds, 20);
    assert.equal(combined.default_download_threads, 2);
    assert.equal(combined.default_upload_threads, 2);
    assert.equal(combined.max_download_threads, 8);
    assert.equal(combined.max_upload_threads, 8);
  });

  it("clamps defaults above max and respects engine hard thread cap", () => {
    const got = combineEffectiveSpeed(
      ["b1"],
      {
        b1: {
          default_download_threads: 16,
          max_download_threads: 8,
          default_upload_threads: 64,
          max_upload_threads: 64,
        },
      },
      null
    );
    assert.equal(got.default_download_threads, 8);
    assert.equal(got.max_download_threads, 8);
    assert.equal(got.default_upload_threads, ENGINE_MAX_THREADS);
    assert.equal(got.max_upload_threads, ENGINE_MAX_THREADS);
  });

  it("ignores non-configurable backends (missing from map) and uses fallback if none match", () => {
    const fallback = {
      default_download_threads: 4,
      max_download_threads: 8,
    };
    const got = combineEffectiveSpeed(["koipy-1"], { local: { default_download_threads: 1 } }, fallback);
    assert.equal(got.default_download_threads, 4);
    assert.equal(got.max_download_threads, 8);
  });
});

describe("allowedThreadPresets", () => {
  it("filters 1/4/8 by effective max", () => {
    assert.deepEqual(allowedThreadPresets(0), [1, 4, 8]);
    assert.deepEqual(allowedThreadPresets(16), [1, 4, 8]);
    assert.deepEqual(allowedThreadPresets(6), [1, 4]);
    assert.deepEqual(allowedThreadPresets(2), [1]);
  });
});
