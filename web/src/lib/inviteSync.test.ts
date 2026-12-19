import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  buildInvitePreviewBody,
  buildInviteSubmitBody,
  canSelectInviteBackends,
  extractPreviewFromSubmitError,
  reconcileInviteSelection,
  shouldResyncInviteOnError,
  type InviteSyncContextLike,
} from "./inviteSync.ts";

const baseInvite: InviteSyncContextLike = {
  allow_pick: true,
  preset: { kind: "quick", id: "fast", items: ["latency.tcp", "latency.http"] },
  available_presets: [
    { kind: "quick", id: "fast", items: ["latency.tcp", "latency.http"] },
    { kind: "quick", id: "speed", items: ["latency.tcp", "bandwidth.download"] },
  ],
  items: ["latency.tcp", "latency.http"],
  offered_items: [
    { id: "latency.tcp", enabled: true },
    { id: "latency.http", enabled: true },
    { id: "bandwidth.download", enabled: true },
    { id: "bandwidth.upload", enabled: true },
    { id: "network.udp", enabled: true },
  ],
  speed: {
    default_download_threads: 1,
    max_download_threads: 8,
    default_upload_threads: 1,
    max_upload_threads: 8,
  },
};

describe("reconcileInviteSelection", () => {
  it("snaps custom items and threads back to locked state when sponsor locks mid-flight", () => {
    const lockedFresh: InviteSyncContextLike = {
      ...baseInvite,
      allow_pick: false,
      preset: { kind: "quick", id: "fast", items: ["latency.tcp"] },
      items: ["latency.tcp"],
      available_presets: [],
    };
    const next = reconcileInviteSelection(
      {
        selectedPresetKey: "",
        selectedItems: ["latency.tcp", "bandwidth.download"],
        downloadThreads: 8,
        uploadThreads: 4,
      },
      lockedFresh,
      { preserveUserChoice: true }
    );
    assert.equal(next.selectedPresetKey, "quick:fast");
    assert.deepEqual(next.selectedItems, ["latency.tcp"]);
    assert.equal(next.downloadThreads, 0);
    assert.equal(next.uploadThreads, 0);
    assert.equal(next.threadsAdjusted, true);
  });

  it("prunes newly disabled items and clamps/resets threads on mid-flight backend change", () => {
    const backendChanged: InviteSyncContextLike = {
      ...baseInvite,
      offered_items: [
        { id: "latency.tcp", enabled: true },
        { id: "latency.http", enabled: true },
        { id: "bandwidth.download", enabled: true },
        { id: "bandwidth.upload", enabled: true },
        { id: "network.udp", enabled: false }, // disabled after backend removal
      ],
      speed: {
        default_download_threads: 1,
        max_download_threads: 4, // dropped from 8 -> 4
        default_upload_threads: 1,
        max_upload_threads: 2, // dropped from 8 -> 2 (not a quick-pick -> resets to 0 default)
      },
    };
    const next = reconcileInviteSelection(
      {
        selectedPresetKey: "",
        selectedItems: ["latency.tcp", "bandwidth.download", "network.udp"],
        downloadThreads: 8,
        uploadThreads: 4,
      },
      backendChanged,
      { preserveUserChoice: true }
    );
    assert.equal(next.selectedPresetKey, "");
    assert.deepEqual(next.selectedItems, ["latency.tcp", "bandwidth.download"]);
    assert.deepEqual(next.removedItems, ["network.udp"]);
    assert.equal(next.downloadThreads, 4);
    assert.equal(next.uploadThreads, 0);
    assert.equal(next.threadsAdjusted, true);
  });

  it("falls back to enabled defaults when all previously selected items become disabled", () => {
    const allRemoved: InviteSyncContextLike = {
      ...baseInvite,
      offered_items: [
        { id: "latency.tcp", enabled: true },
        { id: "network.udp", enabled: false },
      ],
      items: ["latency.tcp"],
    };
    const next = reconcileInviteSelection(
      {
        selectedPresetKey: "",
        selectedItems: ["network.udp"],
        downloadThreads: 0,
        uploadThreads: 0,
      },
      allRemoved,
      { preserveUserChoice: true }
    );
    assert.deepEqual(next.selectedItems, ["latency.tcp"]);
    assert.deepEqual(next.removedItems, ["network.udp"]);
  });
});

describe("buildInvitePreviewBody", () => {
  it("omits preset overrides when unchanged from default preset and allow_pick is true", () => {
    const body = buildInvitePreviewBody({
      input: { kind: "auto", value: "ss://..." },
      invite: baseInvite,
      selectedPresetKey: "quick:fast",
      selectedPreset: baseInvite.preset,
      selectedItems: ["latency.tcp", "latency.http"],
      hasDownloadItem: false,
      downloadThreads: 0,
      hasUploadItem: false,
      uploadThreads: 0,
    });
    assert.equal(body.preset_kind, undefined);
    assert.equal(body.preset_id, undefined);
    assert.equal(body.items, undefined);
    assert.equal(body.download_threads, undefined);
  });

  it("sends preset override when user switches to a non-default preset", () => {
    const speedPreset = baseInvite.available_presets![1];
    const body = buildInvitePreviewBody({
      input: { kind: "auto", value: "ss://..." },
      invite: baseInvite,
      selectedPresetKey: "quick:speed",
      selectedPreset: speedPreset,
      selectedItems: ["latency.tcp", "bandwidth.download"],
      hasDownloadItem: true,
      downloadThreads: 4,
      hasUploadItem: false,
      uploadThreads: 0,
    });
    assert.equal(body.preset_kind, "quick");
    assert.equal(body.preset_id, "speed");
    assert.equal(body.items, undefined);
    assert.equal(body.download_threads, 4);
  });

  it("sends custom items when user customized items (selectedPresetKey empty)", () => {
    const body = buildInvitePreviewBody({
      input: { kind: "auto", value: "ss://..." },
      invite: baseInvite,
      selectedPresetKey: "",
      selectedPreset: null,
      selectedItems: ["latency.tcp", "network.udp"],
      hasDownloadItem: false,
      downloadThreads: 4,
      hasUploadItem: false,
      uploadThreads: 0,
    });
    assert.equal(body.preset_kind, undefined);
    assert.equal(body.preset_id, undefined);
    assert.deepEqual(body.items, ["latency.tcp", "network.udp"]);
    assert.equal(body.download_threads, undefined);
  });

  it("sends zero overrides when invite.allow_pick is false after mid-flight lock resync", () => {
    const lockedInvite: InviteSyncContextLike = {
      ...baseInvite,
      allow_pick: false,
    };
    const body = buildInvitePreviewBody({
      input: { kind: "auto", value: "ss://..." },
      invite: lockedInvite,
      selectedPresetKey: "quick:speed",
      selectedPreset: baseInvite.available_presets![1],
      selectedItems: ["bandwidth.download"],
      hasDownloadItem: true,
      downloadThreads: 8,
      hasUploadItem: true,
      uploadThreads: 4,
    });
    assert.equal(body.preset_kind, undefined);
    assert.equal(body.preset_id, undefined);
    assert.equal(body.items, undefined);
    assert.equal(body.download_threads, undefined);
    assert.equal(body.upload_threads, undefined);
  });

  it("includes selected backends only when invite offers available_backends and picking is permitted", () => {
    const withBackends: InviteSyncContextLike = {
      ...baseInvite,
      allow_pick: true,
      backends: [{ id: "hk", state: "online" }],
      available_backends: [
        { id: "hk", state: "online" },
        { id: "jp", state: "online" },
      ],
    };
    assert.equal(canSelectInviteBackends(withBackends), true);
    const body = buildInvitePreviewBody({
      input: { kind: "auto", value: "ss://..." },
      invite: withBackends,
      selectedPresetKey: "quick:fast",
      selectedPreset: baseInvite.preset,
      selectedItems: ["latency.tcp"],
      selectedBackends: ["jp"],
      hasDownloadItem: false,
      downloadThreads: 0,
      hasUploadItem: false,
      uploadThreads: 0,
    });
    assert.deepEqual(body.backends, ["jp"]);
  });

  it("blocks backend override on locked invites when sponsor already bound backends", () => {
    const lockedWithSponsorBackend: InviteSyncContextLike = {
      ...baseInvite,
      allow_pick: false,
      backend_selection_mode: "pinned",
      backends: [{ id: "hk", state: "online" }],
      available_backends: [
        { id: "hk", state: "online" },
        { id: "jp", state: "online" },
      ],
    };
    assert.equal(canSelectInviteBackends(lockedWithSponsorBackend), false);
    const body = buildInvitePreviewBody({
      input: { kind: "auto", value: "ss://..." },
      invite: lockedWithSponsorBackend,
      selectedPresetKey: "quick:fast",
      selectedPreset: baseInvite.preset,
      selectedItems: ["latency.tcp"],
      selectedBackends: ["jp"],
      hasDownloadItem: false,
      downloadThreads: 0,
      hasUploadItem: false,
      uploadThreads: 0,
    });
    assert.equal(body.backends, undefined);
  });

  it("allows picking and sending backends on locked invites in manual_required or empty-backends mode", () => {
    const lockedManual: InviteSyncContextLike = {
      ...baseInvite,
      allow_pick: false,
      backend_selection_mode: "manual_required",
      backends: [],
      available_backends: [
        { id: "hk", state: "online" },
        { id: "jp", state: "online" },
      ],
    };
    assert.equal(canSelectInviteBackends(lockedManual), true);
    const body = buildInvitePreviewBody({
      input: { kind: "auto", value: "ss://..." },
      invite: lockedManual,
      selectedPresetKey: "quick:fast",
      selectedPreset: baseInvite.preset,
      selectedItems: ["latency.tcp"],
      selectedBackends: ["jp"],
      hasDownloadItem: false,
      downloadThreads: 0,
      hasUploadItem: false,
      uploadThreads: 0,
    });
    assert.deepEqual(body.backends, ["jp"]);
    assert.equal(body.items, undefined);

    const lockedEmptyBackends: InviteSyncContextLike = {
      ...baseInvite,
      allow_pick: false,
      backends: [],
      available_backends: [{ id: "hk", state: "online" }],
    };
    assert.equal(canSelectInviteBackends(lockedEmptyBackends), true);
  });
});

describe("shouldResyncInviteOnError", () => {
  it("triggers resync on 400 invalid_request and 409 conflict", () => {
    assert.equal(shouldResyncInviteOnError(400, "invalid_request"), true);
    assert.equal(shouldResyncInviteOnError(409, "conflict"), true);
    assert.equal(shouldResyncInviteOnError(400, "item_not_available"), true);
    assert.equal(shouldResyncInviteOnError(400, "backend_offline"), true);
    assert.equal(shouldResyncInviteOnError(500, "internal_error"), false);
  });
});

describe("buildInviteSubmitBody", () => {
  it("builds a one-step atomic submit payload with input and overrides when no matched draft exists", () => {
    const withBackends: InviteSyncContextLike = {
      ...baseInvite,
      allow_pick: true,
      backends: [{ id: "hk", state: "online" }],
      available_backends: [
        { id: "hk", state: "online" },
        { id: "jp", state: "online" },
      ],
    };
    const speedPreset = baseInvite.available_presets![1];
    const body = buildInviteSubmitBody({
      input: { kind: "subscription_url", value: "https://example.com/sub" },
      filter: { include: ["HK"] },
      invite: withBackends,
      selectedPresetKey: "quick:speed",
      selectedPreset: speedPreset,
      selectedItems: ["latency.tcp", "bandwidth.download"],
      selectedBackends: ["jp"],
      hasDownloadItem: true,
      downloadThreads: 4,
      hasUploadItem: false,
      uploadThreads: 0,
      matchedDraft: null,
    });
    assert.equal(body.draft_id, undefined);
    assert.equal(body.revision, undefined);
    assert.deepEqual(body.input, {
      kind: "subscription_url",
      value: "https://example.com/sub",
    });
    assert.deepEqual(body.filter, { include: ["HK"] });
    assert.deepEqual(body.backends, ["jp"]);
    assert.equal(body.preset_kind, "quick");
    assert.equal(body.preset_id, "speed");
    assert.equal(body.download_threads, 4);
  });

  it("reuses draft_id and revision when a fresh matched preview draft already exists", () => {
    const withBackends: InviteSyncContextLike = {
      ...baseInvite,
      allow_pick: true,
      backends: [{ id: "hk", state: "online" }],
      available_backends: [
        { id: "hk", state: "online" },
        { id: "jp", state: "online" },
      ],
    };
    const body = buildInviteSubmitBody({
      input: { kind: "auto", value: "ss://demo" },
      invite: withBackends,
      selectedPresetKey: "quick:fast",
      selectedPreset: baseInvite.preset,
      selectedItems: ["latency.tcp"],
      selectedBackends: ["jp"],
      hasDownloadItem: false,
      downloadThreads: 0,
      hasUploadItem: false,
      uploadThreads: 0,
      matchedDraft: { draft_id: "draft_123", revision: 2 },
    });
    assert.equal(body.draft_id, "draft_123");
    assert.equal(body.revision, 2);
    assert.equal(body.input, undefined);
    assert.deepEqual(body.backends, ["jp"]);
  });

  it("omits preset/item overrides in one-step submit when invite is locked", () => {
    const lockedInvite: InviteSyncContextLike = {
      ...baseInvite,
      allow_pick: false,
      backends: [{ id: "hk", state: "online" }],
      available_backends: [{ id: "hk", state: "online" }],
    };
    const body = buildInviteSubmitBody({
      input: { kind: "auto", value: "ss://demo" },
      invite: lockedInvite,
      selectedPresetKey: "quick:speed",
      selectedPreset: baseInvite.available_presets![1],
      selectedItems: ["bandwidth.download"],
      selectedBackends: ["hk"],
      hasDownloadItem: true,
      downloadThreads: 8,
      hasUploadItem: false,
      uploadThreads: 0,
    });
    assert.deepEqual(body.input, { kind: "auto", value: "ss://demo" });
    assert.equal(body.preset_kind, undefined);
    assert.equal(body.preset_id, undefined);
    assert.equal(body.items, undefined);
    assert.equal(body.backends, undefined);
    assert.equal(body.download_threads, undefined);
  });
});

describe("extractPreviewFromSubmitError", () => {
  it("extracts diagnostic preview object from one-step submit 400 payload", () => {
    const preview = extractPreviewFromSubmitError({
      code: "invalid_request",
      error: "没有符合条件的有效节点",
      preview: { recognized: 5, valid: 5, filtered: 0, nodes: [] },
    });
    assert.ok(preview);
    assert.equal(preview.valid, 5);
    assert.equal(preview.filtered, 0);
  });

  it("returns null for payloads without a valid preview object", () => {
    assert.equal(extractPreviewFromSubmitError(undefined), null);
    assert.equal(extractPreviewFromSubmitError({ code: "invalid_request" }), null);
    assert.equal(extractPreviewFromSubmitError({ preview: "bad" }), null);
    assert.equal(extractPreviewFromSubmitError({ preview: {} }), null);
  });
});

it("carries a permitted diagnostic through invite preview and confirmation only", () => {
  for (const allow_pick of [true, false]) {
    const args = {
      invite: { ...baseInvite, allow_pick }, diagnostic: "trace_entry", diagnosticVersions: {local:"v1"},
      selectedPreset: null, selectedPresetKey: "", selectedItems: ["latency.tcp"],
      input: { kind: "auto", value: "example" },
      hasDownloadItem: false, hasUploadItem: false, downloadThreads: 0, uploadThreads: 0,
    };
    const expected = allow_pick ? "trace_entry" : undefined;
    assert.equal(buildInvitePreviewBody(args).diagnostic, expected);
    assert.deepEqual(buildInvitePreviewBody(args).diagnostic_versions, allow_pick ? {local:"v1"} : undefined);
    if (allow_pick) {
      assert.throws(() => buildInviteSubmitBody(args), /preview/);
      assert.throws(() => buildInviteSubmitBody({ ...args, matchedDraft: { draft_id: "d", revision: 0 } }), /revision/);
    }
    const confirmed = buildInviteSubmitBody({ ...args, matchedDraft: { draft_id: "d", revision: 3 } });
    assert.equal(confirmed.diagnostic, expected);
    assert.equal(confirmed.input, undefined);
  }
});
