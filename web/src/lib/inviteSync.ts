import type { InviteContext, PreviewResponse } from "../types/api.ts";
import {
  diagnosticBlock,
  diagnosticLabels,
  diagnosticBackends,
  type DiagnosticBackend,
  type DiagnosticMode,
  type Offer,
} from "./diagnostics.ts";
import { t } from "../i18n/index.ts";

// Pure helpers for reconciling InvitePage selection/thread state against fresh
// server InviteContext payloads and handling mid-flight sponsor lock / backend
// drift without deadlocking (R10).

export function inviteQuotaLabel(scope: InviteContext["quota_scope"]) {
  return scope === "personal" ? t("个人额度赞助") : t("本群额度");
}

export interface InviteSyncItemLike {
  id: string;
  enabled: boolean;
}

export interface InviteSyncPresetLike {
  kind: string;
  id: string;
  items?: string[];
}

export interface InviteSyncSpeedLike {
  default_download_threads?: number;
  default_upload_threads?: number;
  max_download_threads?: number;
  max_upload_threads?: number;
}

export interface InviteSyncContextLike {
  allow_pick: boolean;
  preset: InviteSyncPresetLike;
  available_presets?: InviteSyncPresetLike[];
  backends?: ReadonlyArray<{ id: string; state: string }>;
  available_backends?: ReadonlyArray<{ id: string; state: string }>;
  backend_selection_mode?: string;
  items?: string[];
  offered_items?: InviteSyncItemLike[];
  speed?: InviteSyncSpeedLike | null;
}

/**
 * canSelectInviteBackends reports whether the invitee is allowed to choose
 * test backends on this invite.
 *
 * Locked invites (`!allow_pick`) do NOT allow overriding valid sponsor-selected
 * backends unless the server requires manual selection (`manual_required`) or
 * no sponsor backends are pre-bound (`backends` is empty).
 */
export function canSelectInviteBackends(
  invite: InviteSyncContextLike | null | undefined
): boolean {
  if (!invite?.available_backends || invite.available_backends.length === 0) {
    return false;
  }
  if (invite.allow_pick) return true;
  if (invite.backend_selection_mode === "manual_required") return true;
  return (invite.backends || []).length === 0;
}

export interface InviteSelectionState {
  selectedPresetKey: string;
  selectedItems: string[];
  downloadThreads: number;
  uploadThreads: number;
}

export interface ReconciledInviteSelection extends InviteSelectionState {
  removedItems: string[];
  threadsAdjusted: boolean;
}

const MAX_THREADS = 32;
const THREAD_PRESETS = [1, 4, 8];

function clampThreadOverride(value: number, maxThreads?: number): number {
  if (!Number.isFinite(value) || value <= 0) return 0;
  const normalized = Math.floor(value);
  const cap =
    maxThreads && maxThreads > 0
      ? Math.min(MAX_THREADS, Math.floor(maxThreads))
      : MAX_THREADS;
  if (normalized <= cap) return normalized;
  // Snap to the highest visible quick-pick preset <= cap, or reset to 0 (default)
  // when cap <= 1 or does not match a quick-pick value so UI stays synchronized.
  const presets = THREAD_PRESETS.filter((n) => n <= cap);
  if (presets.includes(cap) && cap > 1) return cap;
  return 0;
}

function defaultItemsForContext(fresh: InviteSyncContextLike): string[] {
  const offered = fresh.offered_items || [];
  const rawInitial =
    fresh.items && fresh.items.length > 0
      ? fresh.items
      : fresh.preset?.items && fresh.preset.items.length > 0
        ? fresh.preset.items
        : offered
            .filter((it) => it.enabled)
            .slice(0, 4)
            .map((it) => it.id);

  if (!fresh.allow_pick) {
    return Array.from(new Set(rawInitial));
  }

  if (offered.length > 0) {
    const enabledSet = new Set(
      offered.filter((it) => it.enabled).map((it) => it.id)
    );
    const filtered = rawInitial.filter((id) => enabledSet.has(id));
    if (filtered.length > 0) return Array.from(new Set(filtered));
    const fallbackEnabled = offered
      .filter((it) => it.enabled)
      .slice(0, 4)
      .map((it) => it.id);
    if (fallbackEnabled.length > 0) return Array.from(new Set(fallbackEnabled));
  }

  return Array.from(new Set(rawInitial));
}

/**
 * reconcileInviteSelection synchronizes local invite preset/item/thread state
 * with a fresh GET /v1/telegram/invites/{id} response.
 *
 * - When allow_pick flips false (mid-flight sponsor lock), all local overrides
 *   snap back to the server's locked preset/items and 0 (default) threads.
 * - When allow_pick stays true and preserveUserChoice is true, user selections
 *   are preserved EXCEPT items that became disabled after a backend change are
 *   pruned (falling back to enabled defaults if none remain) and thread
 *   overrides above the new backend max are clamped/reset.
 */
export function reconcileInviteSelection(
  prev: InviteSelectionState,
  fresh: InviteSyncContextLike,
  opts?: { preserveUserChoice?: boolean }
): ReconciledInviteSelection {
  const defaultPresetKey = fresh.preset?.id
    ? `${fresh.preset.kind}:${fresh.preset.id}`
    : "";
  const defaultItems = defaultItemsForContext(fresh);

  if (!fresh.allow_pick) {
    return {
      selectedPresetKey: defaultPresetKey,
      selectedItems: defaultItems,
      downloadThreads: 0,
      uploadThreads: 0,
      removedItems: [],
      threadsAdjusted: prev.downloadThreads !== 0 || prev.uploadThreads !== 0,
    };
  }

  const preserve = Boolean(opts?.preserveUserChoice);
  const offered = fresh.offered_items || [];
  const enabledSet =
    offered.length > 0
      ? new Set(offered.filter((it) => it.enabled).map((it) => it.id))
      : null;

  let nextPresetKey = defaultPresetKey;
  if (preserve) {
    if (prev.selectedPresetKey === "") {
      nextPresetKey = "";
    } else if (
      fresh.available_presets?.some(
        (p) => `${p.kind}:${p.id}` === prev.selectedPresetKey
      )
    ) {
      nextPresetKey = prev.selectedPresetKey;
    }
  }

  let nextItems = defaultItems;
  let removedItems: string[] = [];
  if (preserve && prev.selectedItems.length > 0) {
    if (enabledSet) {
      const kept: string[] = [];
      for (const id of prev.selectedItems) {
        if (enabledSet.has(id)) {
          kept.push(id);
        } else {
          removedItems.push(id);
        }
      }
      if (kept.length > 0) {
        nextItems = Array.from(new Set(kept));
      } else {
        nextItems = defaultItems;
      }
    } else {
      nextItems = Array.from(new Set(prev.selectedItems));
    }
  }

  const nextDlThreads = preserve
    ? clampThreadOverride(prev.downloadThreads, fresh.speed?.max_download_threads)
    : 0;
  const nextUlThreads = preserve
    ? clampThreadOverride(prev.uploadThreads, fresh.speed?.max_upload_threads)
    : 0;

  return {
    selectedPresetKey: nextPresetKey,
    selectedItems: nextItems,
    downloadThreads: nextDlThreads,
    uploadThreads: nextUlThreads,
    removedItems,
    threadsAdjusted:
      nextDlThreads !== prev.downloadThreads ||
      nextUlThreads !== prev.uploadThreads,
  };
}

export interface BuildInvitePayloadArgs {
  input: { kind: string; value: string; file_name?: string };
  filter?: unknown;
  invite: InviteSyncContextLike;
  selectedPresetKey: string;
  selectedPreset: InviteSyncPresetLike | null;
  selectedItems: readonly string[];
  diagnostic?: string;
  diagnosticVersions?: Record<string, string>;
  selectedBackends?: readonly string[];
  hasDownloadItem: boolean;
  downloadThreads: number;
  hasUploadItem: boolean;
  uploadThreads: number;
}

/**
 * buildInvitePreviewBody builds the POST /v1/telegram/invites/{id}/preview
 * request body. When allow_pick is false, no preset/item/thread overrides are
 * sent. When allow_pick is true and the user kept the sponsor's unchanged
 * default preset, preset_kind/preset_id are omitted so a mid-flight sponsor
 * lock does not spuriously fail an unmodified default preview.
 */
export function buildInvitePreviewBody(
  args: BuildInvitePayloadArgs
): Record<string, unknown> {
  const body: Record<string, unknown> = {
    input: args.input,
    filter: args.filter,
  };
  if (
    canSelectInviteBackends(args.invite) &&
    args.selectedBackends &&
    args.selectedBackends.length > 0
  ) {
    body.backends = [...args.selectedBackends];
  }
  if (!args.invite.allow_pick) {
    return body;
  }

  if (args.diagnostic) {
    body.diagnostic = args.diagnostic;
    if (args.diagnosticVersions) body.diagnostic_versions = args.diagnosticVersions;
  }
  const defaultPresetKey = args.invite.preset?.id
    ? `${args.invite.preset.kind}:${args.invite.preset.id}`
    : "";

  if (args.selectedPresetKey && args.selectedPreset) {
    if (args.selectedPresetKey !== defaultPresetKey) {
      body.preset_kind = args.selectedPreset.kind;
      body.preset_id = args.selectedPreset.id;
    }
  } else if (args.selectedItems.length > 0) {
    body.items = [...args.selectedItems];
  }

  if (args.hasDownloadItem && args.downloadThreads > 0) {
    body.download_threads = args.downloadThreads;
  }
  if (args.hasUploadItem && args.uploadThreads > 0) {
    body.upload_threads = args.uploadThreads;
  }
  return body;
}

/**
 * buildInviteSubmitBody builds the POST /v1/telegram/invites/{id}/submit
 * request body.
 *
 * - If the user already has a matching, non-stale preview draft (draft_id +
 *   revision), it reuses the draft directly without re-fetching subscription
 *   sources (also passing selected backends when backend picking is permitted
 *   so the server can verify backend consistency).
 * - Otherwise, it sends the one-step atomic payload (input + optional filter,
 *   backends, preset/items, threads) so the server previews, validates, and
 *   starts the task (or enters pending_confirm) in a single HTTP round trip.
 */
export function buildInviteSubmitBody(
  args: BuildInvitePayloadArgs & {
    matchedDraft?: { draft_id: string; revision: number } | null;
  }
): Record<string, unknown> {
  if (args.diagnostic && args.invite.allow_pick &&
      (!args.matchedDraft?.draft_id || !(args.matchedDraft.revision > 0))) {
    throw new Error("Diagnostics require an explicit preview draft and revision");
  }
  if (args.matchedDraft && args.matchedDraft.draft_id) {
    const body: Record<string, unknown> = {
      draft_id: args.matchedDraft.draft_id,
      revision: args.matchedDraft.revision,
      ...(args.invite.allow_pick && args.diagnostic ? { diagnostic: args.diagnostic } : {}),
    };
    if (
      canSelectInviteBackends(args.invite) &&
      args.selectedBackends &&
      args.selectedBackends.length > 0
    ) {
      body.backends = [...args.selectedBackends];
    }
    return body;
  }
  return buildInvitePreviewBody(args);
}

/**
 * extractPreviewFromSubmitError extracts an embedded diagnostic preview
 * returned by the one-step POST /v1/telegram/invites/{id}/submit endpoint
 * when node parsing/filtering yields 0 runnable nodes (HTTP 400).
 */
export function extractPreviewFromSubmitError<T = Record<string, unknown>>(
  data?: Record<string, unknown> | null
): T | null {
  if (!data || typeof data !== "object") return null;
  const raw = data.preview;
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return null;
  const rec = raw as Record<string, unknown>;
  if (
    typeof rec.recognized !== "number" &&
    typeof rec.valid !== "number" &&
    typeof rec.filtered !== "number"
  ) {
    return null;
  }
  return raw as T;
}

/**
 * shouldResyncInviteOnError reports whether a non-fatal preview/submit API
 * error may indicate mid-flight invite config drift (sponsor lock, backend
 * change, lowered thread limit, or cleared continuation draft), requiring
 * InvitePage to clear stale preview state and re-fetch GET /invites/{id}.
 */
export function shouldResyncInviteOnError(
  status: number,
  code?: string
): boolean {
  const c = String(code || "").toLowerCase();
  if (
    c === "invalid_request" ||
    c === "conflict" ||
    c === "item_not_available" ||
    c === "backend_offline" ||
    c === "invite_locked" ||
    c === "invite_config_changed"
  ) {
    return true;
  }
  return status === 400 || status === 409;
}

const FATAL_INVITE_ACTION_ERROR_CODES = new Set([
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
]);

/**
 * isFatalInviteActionError reports whether an error returned by
 * POST /v1/telegram/invites/{id}/preview or /submit means the invitation itself
 * is no longer usable and InvitePage must switch to the full-screen error view.
 *
 * "forbidden" is intentionally excluded here: on preview/submit, HTTP 403
 * code="forbidden" is emitted by controller-level policy checks (such as
 * diagnostic entry IP allowlist checks) while the invite itself remains valid.
 */
export function isFatalInviteActionError(code?: string): boolean {
  return FATAL_INVITE_ACTION_ERROR_CODES.has(String(code || ""));
}

const DIAGNOSTIC_ENTRY_FORBIDDEN_MESSAGES = new Set([
  "no authorized entry",
  "entry not authorized for diagnostics",
  "entry could not be confirmed",
]);

/**
 * isDiagnosticEntryForbiddenError identifies HTTP 403 controller rejections
 * caused by route-diagnostic entry IP allowlist checks so InvitePage can keep
 * the current invite form intact and surface the actionable inline error.
 */
export function isDiagnosticEntryForbiddenError(
  data?: Record<string, unknown> | null
): boolean {
  if (!data || typeof data !== "object") return false;
  const raw = typeof data.error === "string" ? data.error.trim().toLowerCase() : "";
  return DIAGNOSTIC_ENTRY_FORBIDDEN_MESSAGES.has(raw);
}

// A restored preview is a server-owned snapshot. Do not reconstruct the
// source or resubmit current form defaults when continuing on another device.
export function restoredInviteDraft(invite: InviteContext | null, id: string): PreviewResponse | null {
  const draft = invite?.draft_preview;
  // A sponsor can be the verified claimant of their own invitation.
  if (!invite?.can_submit || invite.id !== id || !["open", "claimed"].includes(invite.state) ||
      !draft?.draft_id || draft.draft_id !== invite.draft_id ||
      !Number.isInteger(draft.revision) || draft.revision < 1 || draft.revision !== invite.draft_revision ||
      !(draft.filtered > 0) || (invite.draft_nodes != null && invite.draft_nodes !== draft.filtered) ||
      !draft.selected_backends?.length || !draft.selection?.selected?.length) return null;
  const mode = draft.params?.diagnostic || "";
  if ((invite.diagnostic || "") !== mode || (mode && (!invite.allow_pick || !Object.hasOwn(diagnosticLabels, mode)))) {
    return null;
  }
  return draft;
}

export function restoredDraftBlock(invite: InviteContext, draft: PreviewResponse, now: number) {
  if (Date.parse(invite.expires_at) <= now ||
      (invite.claim_expires_at && Date.parse(invite.claim_expires_at) <= now)) {
    return t("邀请或领取时间已过，请刷新邀请。");
  }
  if (draft.restrictions?.length) return draft.restrictions[0];
  const current = [...(invite.available_backends || []), ...(invite.backends || [])];
  const mode = draft.params?.diagnostic || "";
  const saved = diagnosticBackends(draft.selected_backends, draft.backends);
  for (const host of saved) {
    const live = current.find(b => b.id === host.id);
    if (!live || live.state === "offline") return t("原测速后端不可用，请刷新邀请或更换输入。");
    if (mode && (!host.diagnostics?.version || host.diagnostics.version !== live.diagnostics?.version)) {
      return t("诊断配置已变化，请重新预览。");
    }
  }
  return diagnosticBlock(mode, saved, draft.selection.selected, draft.filtered);
}

export function restoredDraftBody(draft: PreviewResponse) {
  const mode = draft.params?.diagnostic;
  return {
    draft_id: draft.draft_id,
    revision: draft.revision,
    backends: [...draft.selected_backends],
    ...(mode ? { diagnostic: mode } : {}),
  };
}

// Clear an uncertain submission only after a fresh GET confirms that exact
// draft is still available. A successful check never submits a task.
export function restoredDraftKey(draft: PreviewResponse) {
  return JSON.stringify([draft.draft_id, draft.revision]);
}

export function canRetryRestoredDraft(fresh: InviteContext | null, id: string, key: string, now: number) {
  const draft = restoredInviteDraft(fresh, id);
  return Boolean(fresh && draft && restoredDraftKey(draft) === key && !restoredDraftBlock(fresh, draft, now));
}

function formatOfferProto(o: Offer): string {
  const proto = o.protocol ? o.protocol.toUpperCase() : "—";
  return `IPv${o.family} ${proto}${o.port ? "/" + o.port : ""}`;
}

/**
 * describeDiagnosticOfferDiff summarizes concrete diagnostic policy/probe changes
 * detected after an HTTP 409 version conflict refresh so the user can review
 * what changed before explicitly re-confirming.
 */
export function describeDiagnosticOfferDiff(
  prev: readonly DiagnosticBackend[],
  next: readonly DiagnosticBackend[]
): string {
  const nextById = new Map(next.map((b) => [b.id, b]));
  const lines: string[] = [];

  for (const oldHost of prev) {
    const freshHost = nextById.get(oldHost.id);
    const label = freshHost?.name || oldHost.name || oldHost.id;
    const oldOffer = oldHost.diagnostics;
    const freshOffer = freshHost?.diagnostics;
    const changes: string[] = [];

    if (!freshHost || freshHost.state === "offline") {
      if (oldHost.state !== "offline") {
        changes.push(t("后端已离线或不可用"));
      }
    } else if (oldOffer && (!freshOffer || freshOffer.unavailable)) {
      changes.push(t("高级诊断已停用或不可用"));
    } else if (!oldOffer && freshOffer && !freshOffer.unavailable) {
      changes.push(t("高级诊断已启用"));
    } else if (oldOffer && freshOffer) {
      if (
        oldOffer.family !== freshOffer.family ||
        oldOffer.protocol !== freshOffer.protocol ||
        (oldOffer.port || 0) !== (freshOffer.port || 0)
      ) {
        changes.push(
          t("探测协议：{0} → {1}", formatOfferProto(oldOffer), formatOfferProto(freshOffer))
        );
      }
      if (
        oldOffer.rounds !== freshOffer.rounds ||
        oldOffer.hops !== freshOffer.hops ||
        oldOffer.timeout_seconds !== freshOffer.timeout_seconds
      ) {
        changes.push(
          t(
            "探测规格：{0} 轮 × {1} 跳（{2} 秒）→ {3} 轮 × {4} 跳（{5} 秒）",
            oldOffer.rounds,
            oldOffer.hops,
            oldOffer.timeout_seconds,
            freshOffer.rounds,
            freshOffer.hops,
            freshOffer.timeout_seconds
          )
        );
      }
      if (oldOffer.max_nodes !== freshOffer.max_nodes) {
        changes.push(
          t("节点上限：{0} → {1}", oldOffer.max_nodes, freshOffer.max_nodes)
        );
      }
      if ((oldOffer.target || "") !== (freshOffer.target || "")) {
        changes.push(
          t(
            "出口目标：{0} → {1}",
            oldOffer.target || t("未设置"),
            freshOffer.target || t("未设置")
          )
        );
      }
      if (oldOffer.entry !== freshOffer.entry) {
        changes.push(freshOffer.entry ? t("入口段已恢复可用") : t("入口段已不可用"));
      }
      if (oldOffer.exit !== freshOffer.exit) {
        changes.push(freshOffer.exit ? t("出口段已恢复可用") : t("出口段已不可用"));
      }
    }

    if (changes.length > 0) {
      lines.push(`${label}：${changes.join("；")}`);
    }
  }

  return lines.join(" | ");
}

/**
 * reconcileSelectedNodeIds filters and deduplicates previously checked node IDs
 * against the latest candidate list while preserving candidate order.
 */
export function reconcileSelectedNodeIds(
  candidates: readonly { instance_id: string }[],
  prevSelected: readonly string[]
): string[] {
  if (!candidates.length || !prevSelected.length) return [];
  const wanted = new Set(prevSelected);
  const seen = new Set<string>();
  const out: string[] = [];
  for (const node of candidates) {
    if (wanted.has(node.instance_id) && !seen.has(node.instance_id)) {
      seen.add(node.instance_id);
      out.push(node.instance_id);
    }
  }
  return out;
}

export interface PreviewSubsetSelection {
  useCandidateSubset: boolean;
  isSubsetSelected: boolean;
  emptySelection: boolean;
  selectedNodeIds?: string[];
  shouldReplaceCandidates: boolean;
}

/**
 * resolvePreviewSubsetSelection determines how a workbench preview refresh
 * should handle the active candidate node checklist for both ordinary and
 * diagnostic runs.
 */
export function resolvePreviewSubsetSelection(
  candidateCount: number,
  selectedIds: readonly string[]
): PreviewSubsetSelection {
  const useCandidateSubset = candidateCount > 0;
  const emptySelection = useCandidateSubset && selectedIds.length === 0;
  const isSubsetSelected =
    useCandidateSubset &&
    selectedIds.length > 0 &&
    selectedIds.length < candidateCount;
  return {
    useCandidateSubset,
    isSubsetSelected,
    emptySelection,
    selectedNodeIds:
      useCandidateSubset && isSubsetSelected ? [...selectedIds] : undefined,
    shouldReplaceCandidates: !useCandidateSubset || !isSubsetSelected,
  };
}

/**
 * matchInvitePresetKey resolves the active preset key (`kind:id`) for the
 * invite composer. When no preset was explicitly clicked (e.g. initial default
 * items), it matches any preset whose item set is identical to `selectedItems`
 * so the active preset tile is visually highlighted immediately.
 */
export function matchInvitePresetKey(
  availablePresets: readonly InviteSyncPresetLike[] | undefined,
  selectedPresetKey: string,
  selectedItems: readonly string[]
): string {
  if (!availablePresets?.length) return "";
  if (selectedPresetKey) {
    if (availablePresets.some((p) => `${p.kind}:${p.id}` === selectedPresetKey)) {
      return selectedPresetKey;
    }
  }
  if (selectedItems.length === 0) return "";
  const selSet = new Set(selectedItems);
  for (const preset of availablePresets) {
    const pItems = preset.items ?? [];
    if (pItems.length === selSet.size && pItems.every((id) => selSet.has(id))) {
      return `${preset.kind}:${preset.id}`;
    }
  }
  return "";
}

/**
 * inviteShowsStandardPresets reports whether standard speedtest presets and
 * general custom item pickers should be shown. In diagnostic mode (MTR, trace,
 * stability, loaded latency, HTTP timing) standard presets do not apply.
 */
export function inviteShowsStandardPresets(diagnostic: DiagnosticMode): boolean {
  return !diagnostic;
}

/**
 * inviteShowsBandwidthThreads reports whether download/upload thread controls
 * are relevant for the current mode. Only standard speedtests and loaded
 * latency diagnostics execute bandwidth transfers.
 */
export function inviteShowsBandwidthThreads(
  diagnostic: DiagnosticMode,
  hasDownloadItem: boolean,
  hasUploadItem: boolean
): boolean {
  if (!hasDownloadItem && !hasUploadItem) return false;
  return !diagnostic || diagnostic === "loaded";
}

/**
 * exitOnlyFallbackMode returns the matching exit-only route diagnostic mode
 * (`mtr_exit` or `trace_exit`) when an entry-bearing route diagnostic hits an
 * authorized entry IP allowlist error and exit-only probing is available on
 * the selected backend(s).
 */
export function exitOnlyFallbackMode(
  diagnostic: DiagnosticMode,
  hosts: readonly DiagnosticBackend[],
  items: readonly string[]
): DiagnosticMode {
  let candidate: DiagnosticMode = "";
  if (diagnostic === "mtr_entry" || diagnostic === "mtr_both") {
    candidate = "mtr_exit";
  } else if (diagnostic === "trace_entry" || diagnostic === "trace_both") {
    candidate = "trace_exit";
  } else {
    return "";
  }
  return diagnosticBlock(candidate, [...hosts], [...items]) ? "" : candidate;
}
