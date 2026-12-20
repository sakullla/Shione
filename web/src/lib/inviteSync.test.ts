import { getLang, setLang } from "../i18n/index.ts";
import type { InviteContext } from "../types/api.ts";
import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  inviteQuotaLabel,
  buildInvitePreviewBody,
  buildInviteSubmitBody,
  canSelectInviteBackends,
  describeDiagnosticOfferDiff,
  exitOnlyFallbackMode,
  extractPreviewFromSubmitError,
  inviteShowsBandwidthThreads,
  inviteShowsStandardPresets,
  isDiagnosticEntryForbiddenError,
  isFatalInviteActionError,
  matchInvitePresetKey,
  reconcileInviteSelection,
  reconcileSelectedNodeIds,
  resolvePreviewSubsetSelection,
  restoredInviteDraft, restoredDraftBody, restoredDraftBlock, canRetryRestoredDraft, restoredDraftKey,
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

describe("resume a saved invite without re-importing the source", () => {
  const backend = {id:"a", name:"Local", state:"online", diagnostics:{
    version:"shown", entry:true, exit:true, target:"service", family:4,protocol:"icmp",
    rounds:10,hops:8,timeout_seconds:5,max_nodes:5,
  }};
  const invite = {
    ...baseInvite, id:"i", state:"claimed", role:"invitee", can_submit:true,
    draft_id:"d", draft_revision:2, draft_nodes:1, diagnostic:"mtr_both",
    expires_at:"2031-01-01T00:00:00Z", backends:[backend],
    draft_preview:{
      draft_id:"d",revision:2,filtered:1,valid:2,
      input:{kind:"auto",value:"never-post-this"},
      params:{diagnostic:"mtr_both"},selected_backends:["a"],backends:[backend],
      selection:{selected:["diagnostics.route"]},
    },
  } as InviteContext;
  const d = invite.draft_preview!;
  it("confirms only the stored revision, mode and backend", () => {
    const recovered = restoredInviteDraft(invite,"i");
    assert.equal(recovered, d);
    assert.equal(restoredDraftBlock(invite,d,0),"");
    assert.deepEqual(restoredDraftBody(d), {draft_id:"d",revision:2,diagnostic:"mtr_both",backends:["a"]});
  });
  it("resumes ordinary previews even for locked presets", () => {
    const ordinary = { ...d, params:{}, selection:{offered:[],selected:["latency.tcp"]} };
    const recovered = restoredInviteDraft({...invite,allow_pick:false,diagnostic:undefined,draft_preview:ordinary},"i");
    assert.equal(recovered,ordinary);
    assert.deepEqual(restoredDraftBody(ordinary),{draft_id:"d",revision:2,backends:["a"]});
  });
  it("rejects stale, unauthorized, incomplete or already submitted drafts", () => {
    assert.equal(restoredInviteDraft(invite, "other"),null);
    for (const overrides of [{role:"sponsor",can_submit:false},{state:"pending_confirm"},{state:"submitted"},{can_submit:false},{allow_pick:false},
      {draft_revision:3},{draft_id:"wrong"},{draft_nodes:2},{diagnostic:"mtr_exit" as const},
      {draft_preview:undefined},{draft_preview:{...d,filtered:0}},{draft_preview:{...d,selected_backends:[]}}]) {
      assert.equal(restoredInviteDraft({...invite,...overrides},"i"),null);
    }
  });
  it("accepts the sponsor only with a live self-claimed preview", () => {
    const self = {...invite,role:"sponsor"};
    assert.equal(restoredInviteDraft(self,"i"),d);
    assert.equal(restoredInviteDraft({...self,can_submit:false},"i"),null);
    assert.equal(restoredInviteDraft({...self,draft_preview:undefined},"i"),null);
    const ordinary = {...d, params:{},selection:{offered:[],selected:["latency.tcp"]}};
    assert.equal(restoredInviteDraft({...self,diagnostic:undefined,draft_preview:ordinary},"i"),ordinary);
  });
  it("allows manual retry only after rechecking an unchanged, live submission", () => {
    const key = restoredDraftKey(d);
    assert.equal(canRetryRestoredDraft(invite,"i",key,1000),true);
    assert.equal(canRetryRestoredDraft(null,"i",key,1000),false);
    assert.equal(canRetryRestoredDraft(invite,"other",key,1000),false);
    assert.equal(canRetryRestoredDraft(invite,"i",key,Date.parse(invite.expires_at)),false);
    for (const overrides of [{state:"submitted"},{state:"pending_confirm"},{can_submit:false},
      {draft_revision:4,draft_preview:{...d,revision:4}}, {draft_preview:{...d,restrictions:["quota"]}}]) {
      assert.equal(canRetryRestoredDraft({...invite,...overrides},"i",key,1000),false);
    }
  });
  it("blocks expired claims, revoked backends, changed targets and restricted previews", () => {
    assert.ok(restoredDraftBlock({...invite,claim_expires_at:"1970-01-01T00:00:01Z"},d,2000));
    assert.ok(restoredDraftBlock({...invite,backends:[]},d,0));
    assert.ok(restoredDraftBlock({...invite,backends:[{...backend,diagnostics:{...backend.diagnostics,version:"changed"}}]},d,0));
    assert.equal(restoredDraftBlock(invite,{...d,restrictions:["quota"]},0),"quota");
  });
});

it("localizes both invitation quota scopes with the active language", () => {
  const previous = getLang();
  try {
    setLang("zh");
    assert.equal(inviteQuotaLabel("group"), "本群额度");
    assert.equal(inviteQuotaLabel("personal"), "个人额度赞助");
    setLang("en");
    assert.equal(inviteQuotaLabel("group"), "Group quota");
    assert.equal(inviteQuotaLabel("personal"), "Personal quota sponsor");
  } finally {
    setLang(previous);
  }
});

describe("describeDiagnosticOfferDiff", () => {
  const baseHost = {
    id: "hk",
    name: "HK-Edge",
    state: "online",
    diagnostics: {
      version: "v1",
      entry: true,
      exit: true,
      target: "cf-dns",
      family: 4,
      protocol: "icmp",
      rounds: 10,
      hops: 20,
      timeout_seconds: 30,
      max_nodes: 5,
    },
  };

  it("returns empty string when only opaque version changed with identical visible fields", () => {
    const refreshed = {
      ...baseHost,
      diagnostics: { ...baseHost.diagnostics, version: "v2" },
    };
    assert.equal(describeDiagnosticOfferDiff([baseHost], [refreshed]), "");
  });

  it("summarizes protocol, budget, max_nodes, target, and probe availability changes", () => {
    const previous = getLang();
    try {
      setLang("zh");
      const refreshed = {
        ...baseHost,
        diagnostics: {
          ...baseHost.diagnostics,
          version: "v2",
          protocol: "tcp",
          port: 443,
          rounds: 5,
          hops: 16,
          timeout_seconds: 20,
          max_nodes: 3,
          target: "ali-dns",
          exit: false,
        },
      };
      const diff = describeDiagnosticOfferDiff([baseHost], [refreshed]);
      assert.match(diff, /HK-Edge/);
      assert.match(diff, /IPv4 ICMP → IPv4 TCP\/443/);
      assert.match(diff, /10 轮 × 20 跳（30 秒）→ 5 轮 × 16 跳（20 秒）/);
      assert.match(diff, /5 → 3/);
      assert.match(diff, /cf-dns → ali-dns/);
      assert.match(diff, /出口段已不可用/);
    } finally {
      setLang(previous);
    }
  });

  it("reports offline or disabled diagnostic backends clearly", () => {
    const previous = getLang();
    try {
      setLang("zh");
      const offlineDiff = describeDiagnosticOfferDiff(
        [baseHost],
        [{ ...baseHost, state: "offline" }]
      );
      assert.match(offlineDiff, /后端已离线或不可用/);

      const disabledDiff = describeDiagnosticOfferDiff(
        [baseHost],
        [{ id: "hk", name: "HK-Edge", state: "online", diagnostics: undefined }]
      );
      assert.match(disabledDiff, /高级诊断已停用或不可用/);
    } finally {
      setLang(previous);
    }
  });
});

describe("reconcileSelectedNodeIds", () => {
  it("preserves candidate order, deduplicates, and drops stale IDs", () => {
    const candidates = [
      { instance_id: "n-1" },
      { instance_id: "n-2" },
      { instance_id: "n-3" },
    ];
    assert.deepEqual(
      reconcileSelectedNodeIds(candidates, ["n-3", "missing", "n-1", "n-3"]),
      ["n-1", "n-3"]
    );
    assert.deepEqual(reconcileSelectedNodeIds([], ["n-1"]), []);
    assert.deepEqual(reconcileSelectedNodeIds(candidates, []), []);
  });
});

describe("resolvePreviewSubsetSelection", () => {
  it("fetches full candidates on initial preview when no candidate pool exists", () => {
    assert.deepEqual(resolvePreviewSubsetSelection(0, []), {
      useCandidateSubset: false,
      isSubsetSelected: false,
      emptySelection: false,
      selectedNodeIds: undefined,
      shouldReplaceCandidates: true,
    });
  });

  it("preserves checked subset on preview refresh in both ordinary and diagnostic modes", () => {
    assert.deepEqual(resolvePreviewSubsetSelection(10, ["n-1", "n-4", "n-7"]), {
      useCandidateSubset: true,
      isSubsetSelected: true,
      emptySelection: false,
      selectedNodeIds: ["n-1", "n-4", "n-7"],
      shouldReplaceCandidates: false,
    });
  });

  it("refreshes full candidate list when all candidates remain checked", () => {
    assert.deepEqual(resolvePreviewSubsetSelection(3, ["n-1", "n-2", "n-3"]), {
      useCandidateSubset: true,
      isSubsetSelected: false,
      emptySelection: false,
      selectedNodeIds: undefined,
      shouldReplaceCandidates: true,
    });
  });

  it("flags empty selection when candidate pool exists and user unchecked every node", () => {
    assert.deepEqual(resolvePreviewSubsetSelection(5, []), {
      useCandidateSubset: true,
      isSubsetSelected: false,
      emptySelection: true,
      selectedNodeIds: undefined,
      shouldReplaceCandidates: true,
    });
  });
});

describe("invite action error classification", () => {
  it("does not treat controller-level forbidden errors on preview/submit as fatal invite denials", () => {
    assert.equal(isFatalInviteActionError("forbidden"), false);
    assert.equal(isFatalInviteActionError("invalid_request"), false);
    assert.equal(isFatalInviteActionError("conflict"), false);
    for (const code of [
      "expired",
      "canceled",
      "used",
      "claimed_by_other",
      "not_group_member",
      "group_disabled",
      "wrong_recipient",
      "sponsor_changed",
      "not_found",
      "telegram_unlinked",
    ]) {
      assert.equal(isFatalInviteActionError(code), true, `expected ${code} to be fatal`);
    }
  });

  it("identifies diagnostic entry allowlist forbidden payloads", () => {
    assert.equal(
      isDiagnosticEntryForbiddenError({
        code: "forbidden",
        error: "entry not authorized for diagnostics",
      }),
      true
    );
    assert.equal(
      isDiagnosticEntryForbiddenError({
        code: "forbidden",
        error: "no authorized entry",
      }),
      true
    );
    assert.equal(
      isDiagnosticEntryForbiddenError({
        code: "forbidden",
        error: "entry could not be confirmed",
      }),
      true
    );
    assert.equal(
      isDiagnosticEntryForbiddenError({
        code: "forbidden",
        error: "backend is outside group allocation",
      }),
      false
    );
    assert.equal(isDiagnosticEntryForbiddenError(null), false);
  });

  it("infers active invite preset key when selectedItems matches a preset", () => {
    const presets = baseInvite.available_presets;
    assert.equal(
      matchInvitePresetKey(presets, "", ["latency.http", "latency.tcp"]),
      "quick:fast"
    );
    assert.equal(
      matchInvitePresetKey(presets, "quick:speed", ["latency.tcp", "bandwidth.download"]),
      "quick:speed"
    );
    assert.equal(
      matchInvitePresetKey(presets, "", ["latency.tcp", "network.udp"]),
      ""
    );
    assert.equal(matchInvitePresetKey(presets, "", []), "");
  });

  it("hides standard presets and irrelevant bandwidth thread settings in diagnostic modes", () => {
    assert.equal(inviteShowsStandardPresets(""), true);
    assert.equal(inviteShowsStandardPresets("mtr_both"), false);
    assert.equal(inviteShowsStandardPresets("trace_entry"), false);
    assert.equal(inviteShowsStandardPresets("loaded"), false);

    assert.equal(inviteShowsBandwidthThreads("", true, false), true);
    assert.equal(inviteShowsBandwidthThreads("", false, false), false);
    assert.equal(inviteShowsBandwidthThreads("loaded", true, false), true);
    assert.equal(inviteShowsBandwidthThreads("loaded", false, true), true);
    assert.equal(inviteShowsBandwidthThreads("mtr_both", true, true), false);
    assert.equal(inviteShowsBandwidthThreads("trace_both", true, false), false);
    assert.equal(inviteShowsBandwidthThreads("stability", true, false), false);
    assert.equal(inviteShowsBandwidthThreads("http_timing", true, false), false);
  });

  it("suggests exit-only route fallback only when exit probing is available", () => {
    const hosts = [
      {
        id: "b1",
        name: "B1",
        state: "online",
        diagnostics: {
          version: "v1",
          available: true,
          entry: true,
          exit: true,
          target: "cf_dns",
          family: 4,
          protocol: "icmp",
          rounds: 4,
          hops: 16,
          max_nodes: 4,
          parallel: 1,
          timeout: 6,
          loaded: true,
          stability: true,
          http: true,
          items: { "diagnostic.route": "available" },
        },
      },
    ];
    assert.equal(exitOnlyFallbackMode("mtr_both", hosts, []), "mtr_exit");
    assert.equal(exitOnlyFallbackMode("mtr_entry", hosts, []), "mtr_exit");
    assert.equal(exitOnlyFallbackMode("trace_both", hosts, []), "trace_exit");
    assert.equal(exitOnlyFallbackMode("trace_entry", hosts, []), "trace_exit");
    assert.equal(exitOnlyFallbackMode("mtr_exit", hosts, []), "");
    assert.equal(exitOnlyFallbackMode("stability", hosts, []), "");

    const noExitHosts = [
      {
        ...hosts[0],
        diagnostics: { ...hosts[0].diagnostics, exit: false, exit_reason: "probe_unavailable" },
      },
    ];
    assert.equal(exitOnlyFallbackMode("mtr_both", noExitHosts, []), "");
  });
});
