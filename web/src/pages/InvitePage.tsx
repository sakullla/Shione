import { DiagnosticPicker } from "@/components/DiagnosticPicker";
import { diagnosticVersions, diagnosticBackends, diagnosticBlock, diagnosticLabels, type DiagnosticMode } from "@/lib/diagnostics";
import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
  AlertCircle,
  AlertTriangle,
  Bookmark,
  Check,
  ChevronDown,
  ChevronUp,
  ClipboardPaste,
  Eye,
  FileUp,
  Filter,
  Gauge,
  Globe,
  Layers,
  Loader2,
  Lock,
  Play,
  Plus,
  Radio,
  RefreshCw,
  Send,
  Server,
  ShieldCheck,
  Sparkles,
  Trash2,
  UploadCloud,
  X,
  Zap,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api, apiPost, ApiError, formatItemLabel } from "@/lib/api";
import {
  detectInputSummary,
  formatBytes,
  isTerminalState,
  MiB,
} from "@/lib/format";
import { allowedThreadPresets } from "@/lib/speedEffective";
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
  matchInvitePresetKey,
  reconcileInviteSelection,
  canRetryRestoredDraft,
  isDiagnosticEntryForbiddenError,
  isFatalInviteActionError,
  restoredDraftKey,
  restoredDraftBlock,
  restoredDraftBody,
  restoredInviteDraft,
  shouldResyncInviteOnError,
} from "@/lib/inviteSync";
import {
  mergeTaskMeasurements,
  subscribeTaskStream,
  type TaskStreamMode,
} from "@/lib/taskStream";
import { getTelegramBridge, haptic, isMiniApp } from "@/lib/telegram";
import {
  AlertBanner,
  Badge,
  Card,
  SearchInput,
  SegmentedControl,
} from "@/components/ui";
import { BackendPicker, type BackendPickerItem } from "@/components/BackendPicker";
import {
  FATAL_INVITE_ERROR_CODES,
  InviteChrome,
  InviteContextHero,
  InviteEmptyState,
  InviteErrorState,
  InviteLoadingState,
  InvitePendingConfirmState,
  InviteReleasedState,
  InviteSponsorClaimedState,
  InviteUnauthenticatedState,
  type InviteErrorInfo,
} from "@/components/invite/InviteStates";
import { InviteReportView } from "@/components/invite/InviteReportView";
import type {
  InviteContext,
  InvitePresetOption,
  InvitePreviewResponse,
  InviteSubmitResponse,
  Measurement,
  NodeFilter,
  TaskResult,
  TaskStatus,
  TestItem,
} from "@/types/api";

const CATEGORY_LABELS: Record<string, string> = {
  connectivity: "基础连通与延迟",
  latency: "基础连通与延迟",
  bandwidth: "带宽测速",
  topology: "入口与出口拓扑",
  service: "流媒体与 AI 解锁",
  script: "扩展脚本",
};

const MAX_INPUT_BYTES = 16 * MiB;

const PROTOCOL_OPTIONS = [
  "ss",
  "ssr",
  "vmess",
  "vless",
  "trojan",
  "hysteria2",
  "tuic",
  "socks5",
  "http",
  "wireguard",
  "anytls",
];

function parseCommaList(raw: string): string[] {
  return raw
    .split(/[,，\n]/)
    .map((s) => s.trim())
    .filter(Boolean);
}

function presetIcon(p: InvitePresetOption): React.ReactNode {
  if (p.kind === "rule") return <Bookmark className="h-3.5 w-3.5" />;
  switch (p.id) {
    case "fast":
      return <Zap className="h-3.5 w-3.5" />;
    case "unlock":
      return <Sparkles className="h-3.5 w-3.5" />;
    case "speed":
    case "uspeed":
      return <Gauge className="h-3.5 w-3.5" />;
    case "topology":
      return <Globe className="h-3.5 w-3.5" />;
    case "full":
      return <Layers className="h-3.5 w-3.5" />;
    default:
      return <Activity className="h-3.5 w-3.5" />;
  }
}

type InviteProps = { inviteId: string; unauthenticated?: boolean; onRequestLogin?: () => void };

export function InvitePage(props: InviteProps) {
  // Switching invitations must also clear local file reads, input and draft state.
  return <InviteSession key={JSON.stringify([props.inviteId, props.unauthenticated])} {...props} />;
}

function InviteSession({
  inviteId,
  unauthenticated = false,
  onRequestLogin,
}: InviteProps) {
  const { account, lang, openLaunchInWorkspace } = useApp();
  const { toast, confirm } = useToast();
  const mini = isMiniApp();
  const cleanId = (inviteId || "").trim();

  // Core invite state
  const [loading, setLoading] = useState(!unauthenticated && Boolean(cleanId));
  const [invite, setInvite] = useState<InviteContext | null>(null);
  const [loadError, setLoadError] = useState<InviteErrorInfo | null>(null);
  const [released, setReleased] = useState(false);
  const [releasing, setReleasing] = useState(false);
  const [openingWorkspace, setOpeningWorkspace] = useState(false);
  const [nowMs, setNowMs] = useState(() => Date.now());
  const serverOffsetRef = useRef(0);
  const expiredReloadedRef = useRef(false);

  // Unified input state (paste + drag/upload in one canvas)
  const [inputText, setInputText] = useState("");
  const [fileName, setFileName] = useState("");
  const [httpKind, setHttpKind] = useState<"auto" | "share_links">("auto");
  const [dragActive, setDragActive] = useState(false);
  const fileInputRef = useRef<HTMLInputElement>(null);

  // Backend, preset & custom item picker state
  const [selectedBackends, setSelectedBackends] = useState<string[]>([]);
  const [selectedPresetKey, setSelectedPresetKey] = useState("");
  const [selectedItems, setSelectedItems] = useState<string[]>([]);
  const [customItemsOpen, setCustomItemsOpen] = useState(false);
  const [lockedItemsOpen, setLockedItemsOpen] = useState(false);
  const [itemSearch, setItemSearch] = useState("");
  const [downloadThreads, setDownloadThreads] = useState<number>(0);
  const [uploadThreads, setUploadThreads] = useState<number>(0);
  const [refreshingInvite, setRefreshingInvite] = useState(false);
  const selectionStateRef = useRef({
    selectedPresetKey: "",
    selectedItems: [] as string[],
    downloadThreads: 0,
    uploadThreads: 0,
  });
  selectionStateRef.current = {
    selectedPresetKey,
    selectedItems,
    downloadThreads,
    uploadThreads,
  };

  // Quick filter state
  const [filterOpen, setFilterOpen] = useState(false);
  const [includeText, setIncludeText] = useState("");
  const [excludeText, setExcludeText] = useState("");
  const [selectedProtocols, setSelectedProtocols] = useState<string[]>([]);
  const includeInputRef = useRef<HTMLInputElement>(null);

  // Preview & submit state
  const [diagnostic, setDiagnostic] = useState<DiagnosticMode>("");
  const [diagnosticOpen, setDiagnosticOpen] = useState(false);
  const [diagnosticConflictNotice, setDiagnosticConflictNotice] = useState("");
  const [restoredNodesOpen, setRestoredNodesOpen] = useState(false);
  const [preview, setPreview] = useState<InvitePreviewResponse | null>(null);
  const [previewConfigKey, setPreviewConfigKey] = useState("");
  const [previewing, setPreviewing] = useState(false);
  const [replaceDraft, setReplaceDraft] = useState(false);
  const [rejectedDraft, setRejectedDraft] = useState<{ key: string; uncertain: boolean } | null>(null);
  const refreshingRef = useRef(false);
  const inviteRequest = useRef(0);
  const [previewError, setPreviewError] = useState("");
  const [previewErrorKind, setPreviewErrorKind] = useState<"general" | "diagnostic_entry">("general");
  const [submitting, setSubmitting] = useState(false);
  const previewSeqRef = useRef(0);
  const previewLock = useRef<string | null>(null);
  const submittingRef = useRef(false);
  const releasingRef = useRef(false);

  // Task progress & streaming/completed result state (submitted state)
  const [taskStatus, setTaskStatus] = useState<TaskStatus | null>(null);
  const [taskLoading, setTaskLoading] = useState(false);
  const [taskError, setTaskError] = useState<InviteErrorInfo | null>(null);
  const [result, setResult] = useState<TaskResult | null>(null);
  const [resultLoading, setResultLoading] = useState(false);
  const [resultError, setResultError] = useState("");
  const [resultReloadTick, setResultReloadTick] = useState(0);
  const [streamMode, setStreamMode] = useState<TaskStreamMode>("sse");
  const taskReqSeqRef = useRef(0);
  const unmountedRef = useRef(false);
  const taskStatusRef = useRef<TaskStatus | null>(null);
  taskStatusRef.current = taskStatus;

  useEffect(() => {
    unmountedRef.current = false;
    return () => {
      unmountedRef.current = true;
      previewSeqRef.current += 1;
      taskReqSeqRef.current += 1;
    };
  }, []);

  useEffect(() => {
    document.title = `${t("群聊受邀测速")} · ${t("汐音")}`;
  }, [lang]);

  useEffect(() => {
    const id = window.setInterval(() => setNowMs(Date.now()), 1000);
    return () => window.clearInterval(id);
  }, []);

  const closeToGroup = useCallback(() => {
    haptic("light");
    const tg = getTelegramBridge();
    if (tg?.close) {
      tg.close();
      return;
    }
    toast(t("请直接切回原 Telegram 群聊查看动态。"), "info");
  }, [toast]);

  const loadInvite = useCallback(
    async (opts?: { silent?: boolean }) => {
      if (unauthenticated || !cleanId) return null;
      const request = ++inviteRequest.current;
      if (!opts?.silent) {
        setLoading(true);
        setLoadError(null);
      }
      try {
        const data = await api<InviteContext>(
          `/v1/telegram/invites/${encodeURIComponent(cleanId)}`
        );
        if (unmountedRef.current || request !== inviteRequest.current) return null;
        if (data.server_now) {
          const parsed = Date.parse(data.server_now);
          if (!Number.isNaN(parsed)) {
            serverOffsetRef.current = parsed - Date.now();
          }
        }
        const now = Date.now() + serverOffsetRef.current;
        setRejectedDraft(previous =>
          previous?.uncertain && canRetryRestoredDraft(data, cleanId, previous.key, now) ? null : previous
        );
        expiredReloadedRef.current = false;
        setInvite(data);
        setLoadError(null);
        setReleased(false);

        // Reconcile selectable backends only when invite permits backend picking
        if (canSelectInviteBackends(data) && data.available_backends) {
          const onlineSet = new Set(
            data.available_backends
              .filter((b) => b.state !== "offline")
              .map((b) => b.id)
          );
          setSelectedBackends((prev) => {
            if (opts?.silent && prev.length > 0) {
              const kept = prev.filter((id) => onlineSet.has(id));
              if (kept.length > 0) return kept;
            }
            if (data.backend_selection_mode === "manual_required") {
              return [];
            }
            const preselected = (data.backends || [])
              .map((b) => b.id)
              .filter((id) => onlineSet.has(id));
            if (preselected.length > 0) return preselected;
            if (onlineSet.size === 1) return Array.from(onlineSet);
            return [];
          });
        } else {
          setSelectedBackends((data.backends || []).map((b) => b.id));
        }

        const reconciled = reconcileInviteSelection(
          selectionStateRef.current,
          data,
          { preserveUserChoice: Boolean(opts?.silent) }
        );
        setSelectedPresetKey(reconciled.selectedPresetKey);
        setSelectedItems(reconciled.selectedItems);
        setDownloadThreads(reconciled.downloadThreads);
        setUploadThreads(reconciled.uploadThreads);
        if (!data.allow_pick) {
          setCustomItemsOpen(false);
        }
        return data;
      } catch (err) {
        if (unmountedRef.current || request !== inviteRequest.current) return null;
        const isFatal =
          err instanceof ApiError &&
          FATAL_INVITE_ERROR_CODES.has(err.code || "");
        if (!opts?.silent || isFatal) {
          if (err instanceof ApiError) {
            const claimExp =
              typeof err.data?.claim_expires_at === "string"
                ? err.data.claim_expires_at
                : undefined;
            setLoadError({
              code: err.code || (err.status === 404 ? "not_found" : "error"),
              message: err.message,
              claimExpiresAt: claimExp,
            });
            setInvite(null);
          } else {
            setLoadError({
              code: "error",
              message:
                err instanceof Error ? err.message : t("无法加载邀请信息。"),
            });
          }
        }
        return null;
      } finally {
        if (request === inviteRequest.current && !opts?.silent) {
          setLoading(false);
        }
      }
    },
    [cleanId, unauthenticated]
  );

  // Reset and load when inviteId or auth changes
  useEffect(() => {
    previewSeqRef.current += 1;
    previewLock.current = null;
    setPreviewing(false);
    taskReqSeqRef.current += 1;
    setDiagnostic("");
    setDiagnosticOpen(false);
    setDiagnosticConflictNotice("");
    setRestoredNodesOpen(false);
    setInvite(null);
    setLoadError(null);
    setReleased(false);
    setPreview(null);
    setPreviewConfigKey("");
    setPreviewError("");
    setPreviewErrorKind("general");
    setTaskStatus(null);
    setTaskLoading(false);
    setTaskError(null);
    setResult(null);
    setResultLoading(false);
    setResultError("");
    setSelectedBackends([]);
    setSelectedItems([]);
    setCustomItemsOpen(false);
    setLockedItemsOpen(false);
    setItemSearch("");
    setDownloadThreads(0);
    setUploadThreads(0);
    if (!unauthenticated && cleanId) {
      loadInvite();
    } else {
      setLoading(false);
    }
  }, [cleanId, unauthenticated, loadInvite]);

  const syncedNowMs = nowMs + serverOffsetRef.current;
  const inviteRemainingMs = useMemo(() => {
    if (!invite?.expires_at) return 0;
    const exp = Date.parse(invite.expires_at);
    return Number.isNaN(exp) ? 0 : Math.max(0, exp - syncedNowMs);
  }, [invite?.expires_at, syncedNowMs]);

  const claimRemainingMs = useMemo(() => {
    const raw =
      preview?.claim_expires_at ||
      invite?.claim_expires_at ||
      loadError?.claimExpiresAt;
    if (!raw) return 0;
    const exp = Date.parse(raw);
    return Number.isNaN(exp) ? 0 : Math.max(0, exp - syncedNowMs);
  }, [
    preview?.claim_expires_at,
    invite?.claim_expires_at,
    loadError?.claimExpiresAt,
    syncedNowMs,
  ]);

  useEffect(() => {
    if (
      !invite ||
      released ||
      (invite.state !== "open" &&
        invite.state !== "claimed" &&
        invite.state !== "pending_confirm")
    ) {
      return;
    }
    if (inviteRemainingMs <= 0 && !expiredReloadedRef.current) {
      expiredReloadedRef.current = true;
      loadInvite();
    }
  }, [invite, inviteRemainingMs, released, loadInvite]);

  const shouldPollInviteState = Boolean(
    invite &&
      !released &&
      (invite.state === "pending_confirm" ||
        (invite.role === "sponsor" &&
          !invite.can_submit &&
          invite.state === "claimed"))
  );

  useEffect(() => {
    if (!shouldPollInviteState) return;
    let timer = 0;
    let stopped = false;
    let inFlight = false;

    const scheduleNext = () => {
      if (stopped || document.hidden) return;
      window.clearTimeout(timer);
      timer = window.setTimeout(() => {
        void poll();
      }, 3000);
    };

    const poll = async () => {
      if (stopped || document.hidden || inFlight) return;
      inFlight = true;
      window.clearTimeout(timer);
      try {
        await loadInvite({ silent: true });
      } finally {
        inFlight = false;
      }
      scheduleNext();
    };

    scheduleNext();
    const onVis = () => {
      if (stopped || document.hidden) {
        window.clearTimeout(timer);
        return;
      }
      if (inFlight) return;
      window.clearTimeout(timer);
      void poll();
    };
    document.addEventListener("visibilitychange", onVis);
    return () => {
      stopped = true;
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", onVis);
    };
  }, [shouldPollInviteState, loadInvite]);

  const isSubmitted = Boolean(invite && invite.state === "submitted");
  const isTaskTerminal = Boolean(
    taskStatus && isTerminalState(taskStatus.state)
  );
  const isTaskActive = Boolean(
    isSubmitted && taskStatus && !isTaskTerminal && !taskError
  );

  const fetchTaskAndLiveResult = useCallback(async (): Promise<TaskStatus | null> => {
    if (!cleanId) return null;
    const seq = ++taskReqSeqRef.current;
    const isStale = () => unmountedRef.current || seq !== taskReqSeqRef.current;
    try {
      const [freshStatus, freshResult] = await Promise.all([
        api<TaskStatus>(
          `/v1/telegram/invites/${encodeURIComponent(cleanId)}/task`
        ),
        api<TaskResult>(
          `/v1/telegram/invites/${encodeURIComponent(cleanId)}/result`
        ).catch(() => null),
      ]);
      if (isStale()) return null;
      const curStatus = taskStatusRef.current;
      if (
        curStatus &&
        curStatus.task_id === freshStatus.task_id &&
        isTerminalState(curStatus.state) &&
        !isTerminalState(freshStatus.state)
      ) {
        return curStatus;
      }
      setTaskStatus((prev) => {
        if (
          prev &&
          prev.task_id === freshStatus.task_id &&
          isTerminalState(prev.state) &&
          !isTerminalState(freshStatus.state)
        ) {
          return prev;
        }
        return freshStatus;
      });
      setTaskError(null);
      if (freshResult && !isStale()) {
        setResult((prev) => {
          if (
            prev &&
            prev.task_id === freshResult.task_id &&
            isTerminalState(prev.state) &&
            !isTerminalState(freshResult.state)
          ) {
            return prev;
          }
          return freshResult;
        });
        setResultError("");
      }
      return freshStatus;
    } catch (err) {
      if (isStale()) return null;
      if (err instanceof ApiError) {
        setTaskError({
          code: err.code || (err.status === 404 ? "not_found" : "error"),
          message: err.message,
        });
      }
      return null;
    } finally {
      if (!isStale()) setTaskLoading(false);
    }
  }, [cleanId]);

  useEffect(() => {
    if (!isSubmitted || !cleanId) return;
    if (taskStatus && taskStatus.task_id === invite?.task_id) return;
    let cancelled = false;
    const seq = ++taskReqSeqRef.current;
    const isStale = () =>
      cancelled || unmountedRef.current || seq !== taskReqSeqRef.current;
    setTaskLoading(true);
    setTaskError(null);
    Promise.all([
      api<TaskStatus>(
        `/v1/telegram/invites/${encodeURIComponent(cleanId)}/task`
      ),
      api<TaskResult>(
        `/v1/telegram/invites/${encodeURIComponent(cleanId)}/result`
      ).catch(() => null),
    ])
      .then(([st, res]) => {
        if (isStale()) return;
        setTaskStatus(st);
        setTaskError(null);
        if (res) {
          setResult(res);
          setResultError("");
        }
      })
      .catch((err) => {
        if (isStale()) return;
        if (err instanceof ApiError) {
          setTaskError({
            code: err.code || (err.status === 404 ? "not_found" : "error"),
            message: err.message,
          });
        } else {
          setTaskError({
            code: "error",
            message:
              err instanceof Error ? err.message : t("无法加载任务进度。"),
          });
        }
      })
      .finally(() => {
        if (!isStale()) setTaskLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [isSubmitted, cleanId, invite?.task_id, taskStatus]);

  useEffect(() => {
    if (!isTaskActive || !cleanId) return;
    let stopped = false;

    // Fetch initial result skeleton once so incremental SSE measurements have
    // node_order / node_names / backends ready immediately on first delta.
    api<TaskResult>(
      `/v1/telegram/invites/${encodeURIComponent(cleanId)}/result`
    )
      .then((res) => {
        if (stopped || !res) return;
        setResult((prev) => {
          if (
            prev &&
            prev.task_id === res.task_id &&
            isTerminalState(prev.state) &&
            !isTerminalState(res.state)
          ) {
            return prev;
          }
          if (prev && prev.task_id === res.task_id && prev.measurements.length > 0) {
            return mergeTaskMeasurements(res, prev.measurements);
          }
          return res;
        });
        setResultError("");
      })
      .catch(() => {});

    const handle = subscribeTaskStream<TaskStatus, Measurement>({
      eventsUrl: `/v1/telegram/invites/${encodeURIComponent(cleanId)}/events`,
      onModeChange: (m) => {
        if (!stopped) setStreamMode(m);
      },
      onStatus: (freshStatus) => {
        if (stopped) return;
        setTaskStatus((prev) => {
          if (
            prev &&
            prev.task_id === freshStatus.task_id &&
            isTerminalState(prev.state) &&
            !isTerminalState(freshStatus.state)
          ) {
            return prev;
          }
          return freshStatus;
        });
        setTaskError(null);
      },
      onMeasurements: (payload) => {
        if (stopped) return;
        setResult((prev) => {
          if (!prev) return prev;
          if (payload.task_id && prev.task_id && payload.task_id !== prev.task_id) {
            return prev;
          }
          return mergeTaskMeasurements(prev, payload.measurements);
        });
      },
      onDone: (finalStatus) => {
        if (stopped) return;
        setTaskStatus(finalStatus);
      },
      pollFn: async () => {
        const freshStatus = await fetchTaskAndLiveResult();
        return {
          terminal: Boolean(freshStatus && isTerminalState(freshStatus.state)),
        };
      },
    });

    return () => {
      stopped = true;
      handle.close();
    };
  }, [isTaskActive, cleanId, fetchTaskAndLiveResult]);

  useEffect(() => {
    if (!isSubmitted || !isTaskTerminal || !cleanId) return;
    let cancelled = false;
    const seq = ++taskReqSeqRef.current;
    const isStale = () =>
      cancelled || unmountedRef.current || seq !== taskReqSeqRef.current;

    const fetchFinalResult = async () => {
      setResultLoading(true);
      setResultError("");
      let lastErr: unknown = null;
      for (let attempt = 0; attempt < 2; attempt++) {
        if (attempt > 0) {
          await new Promise((r) => window.setTimeout(r, 500));
          if (isStale()) return;
        }
        try {
          const res = await api<TaskResult>(
            `/v1/telegram/invites/${encodeURIComponent(cleanId)}/result`
          );
          if (isStale()) return;
          setResult(res);
          setResultError("");
          setResultLoading(false);
          return;
        } catch (err) {
          lastErr = err;
        }
      }
      if (!isStale()) {
        setResultError(
          lastErr instanceof Error ? lastErr.message : t("无法加载节点明细。")
        );
        setResultLoading(false);
      }
    };

    fetchFinalResult();
    return () => {
      cancelled = true;
    };
  }, [isSubmitted, isTaskTerminal, cleanId, resultReloadTick]);

  // Input & selection derived helpers
  const inputBytes = useMemo(
    () => new TextEncoder().encode(inputText).length,
    [inputText]
  );
  const inputTooLarge = inputBytes > MAX_INPUT_BYTES;
  const inputSummary = useMemo(
    () => detectInputSummary(inputText),
    [inputText, lang]
  );

  const canPickBackends = canSelectInviteBackends(invite);
  const onlineAvailableBackends = useMemo(
    () =>
      (invite?.available_backends || []).filter((b) => b.state !== "offline"),
    [invite?.available_backends]
  );
  const needsBackendSelection = Boolean(
    canPickBackends &&
      onlineAvailableBackends.length > 0 &&
      selectedBackends.length === 0
  );

  function toggleInviteBackend(id: string) {
    if (!canPickBackends || !invite?.available_backends) return;
    const target = invite.available_backends.find((b) => b.id === id);
    if (!target || target.state === "offline") return;
    const maxB = Math.max(1, invite.max_backends || 1);
    haptic("light");
    setPreviewError("");
    setSelectedBackends((prev) => {
      if (prev.includes(id)) {
        if (onlineAvailableBackends.length === 1) return prev;
        return prev.filter((x) => x !== id);
      }
      if (maxB === 1) return [id];
      if (prev.length >= maxB) {
        toast(t("单次测试最多同时选择 {0} 个测速后端。", maxB), "warn");
        return prev;
      }
      return [...prev, id];
    });
  }

  const effectiveSelectedPresetKey = useMemo(
    () =>
      matchInvitePresetKey(
        invite?.available_presets,
        selectedPresetKey,
        selectedItems
      ),
    [invite?.available_presets, selectedPresetKey, selectedItems]
  );

  const selectedPreset = useMemo<InvitePresetOption | null>(() => {
    if (!invite) return null;
    if (invite.allow_pick && invite.available_presets?.length) {
      if (!selectedPresetKey) return null;
      const found = invite.available_presets.find(
        (p) => `${p.kind}:${p.id}` === selectedPresetKey
      );
      if (found) return found;
    }
    return invite.preset;
  }, [invite, selectedPresetKey]);

  const offeredItems = useMemo<TestItem[]>(
    () => invite?.offered_items || [],
    [invite?.offered_items]
  );

  const offeredLabelMap = useMemo(() => {
    const map = new Map<string, string>();
    for (const it of offeredItems) {
      map.set(it.id, it.label || it.id);
    }
    return map;
  }, [offeredItems]);

  const groupedOfferedItems = useMemo(() => {
    const q = itemSearch.trim().toLowerCase();
    const groups = new Map<string, TestItem[]>();
    for (const item of offeredItems) {
      if (
        q &&
        !item.label.toLowerCase().includes(q) &&
        !item.id.toLowerCase().includes(q) &&
        !(item.description || "").toLowerCase().includes(q)
      ) {
        continue;
      }
      const cat = item.category || "connectivity";
      if (!groups.has(cat)) groups.set(cat, []);
      groups.get(cat)!.push(item);
    }
    return Array.from(groups.entries());
  }, [offeredItems, itemSearch]);

  const hasDownloadItem = useMemo(
    () =>
      selectedItems.some(
        (id) => id === "bandwidth.download" || id.includes("download")
      ),
    [selectedItems]
  );
  const hasUploadItem = useMemo(
    () =>
      selectedItems.some(
        (id) => id === "bandwidth.upload" || id.includes("upload")
      ),
    [selectedItems]
  );
  const customSelectionEmpty = Boolean(
    !diagnostic && invite?.allow_pick && offeredItems.length > 0 && selectedItems.length === 0
  );

  function selectInvitePreset(p: InvitePresetOption) {
    haptic("light");
    const key = `${p.kind}:${p.id}`;
    setSelectedPresetKey(key);
    setPreviewError("");
    const rawItems = p.items || [];
    if (offeredItems.length > 0) {
      const enabledSet = new Set(
        offeredItems.filter((it) => it.enabled).map((it) => it.id)
      );
      const filtered = rawItems.filter((id) => enabledSet.has(id));
      setSelectedItems(filtered.length > 0 ? filtered : rawItems);
    } else {
      setSelectedItems(rawItems);
    }
  }

  function toggleInviteItem(item: TestItem) {
    const checked = selectedItems.includes(item.id);
    if (!item.enabled && !checked) {
      haptic("warning");
      toast(
        item.reason ||
          item.description ||
          t("当前邀请所选测速后端不支持此检测项"),
        "warn"
      );
      return;
    }
    haptic("light");
    setSelectedPresetKey("");
    setPreviewError("");
    setSelectedItems((prev) =>
      prev.includes(item.id)
        ? prev.filter((x) => x !== item.id)
        : [...prev, item.id]
    );
  }

  function selectAllCategory(list: TestItem[]) {
    haptic("light");
    const addIds = list.filter((it) => it.enabled).map((it) => it.id);
    if (addIds.length === 0) return;
    setSelectedPresetKey("");
    setPreviewError("");
    setSelectedItems((prev) => Array.from(new Set([...prev, ...addIds])));
  }

  function clearCategory(list: TestItem[]) {
    haptic("light");
    const removeSet = new Set(list.map((it) => it.id));
    setSelectedPresetKey("");
    setPreviewError("");
    setSelectedItems((prev) => prev.filter((id) => !removeSet.has(id)));
  }

  async function refreshInviteConfig() {
    if (refreshingRef.current || submittingRef.current || releasingRef.current) return;
    refreshingRef.current = true;
    previewSeqRef.current += 1;
    previewLock.current = null;
    setPreviewing(false);
    setRefreshingInvite(true);
    setPreview(null);
    setPreviewConfigKey("");
    setPreviewError("");
    setPreviewErrorKind("general");
    try {
      const fresh = await loadInvite({ silent: true });
      if (fresh) {
        haptic("light");
        toast(t("已同步最新邀请配置。"), "ok");
      }
    } finally {
      refreshingRef.current = false;
      setRefreshingInvite(false);
    }
  }

  const activeFilterCount = useMemo(() => {
    let n = 0;
    if (includeText.trim()) n++;
    if (excludeText.trim()) n++;
    if (selectedProtocols.length > 0) n++;
    return n;
  }, [includeText, excludeText, selectedProtocols.length]);

  const currentFilter = useMemo<NodeFilter | undefined>(() => {
    if (!invite || invite.filter_locked) return undefined;
    const include = parseCommaList(includeText);
    const exclude = parseCommaList(excludeText);
    const protocols = selectedProtocols;
    if (!include.length && !exclude.length && !protocols.length) {
      return undefined;
    }
    return {
      include: include.length ? include : undefined,
      exclude: exclude.length ? exclude : undefined,
      protocols: protocols.length ? protocols : undefined,
    };
  }, [invite, includeText, excludeText, selectedProtocols]);

  const diagnosticHosts = diagnosticBackends(selectedBackends, [
    ...(invite?.available_backends ?? []), ...(invite?.backends ?? []),
  ], invite?.offered_items);
  const diagnosticKey = diagnostic ? JSON.stringify(diagnosticHosts) : "";
  const currentConfigKey = useMemo(
    () =>
      JSON.stringify({
        diagnostic, diagnosticKey,
        text: inputText.trim(),
        httpKind,
        fileName,
        backends: canPickBackends ? [...selectedBackends].sort() : [],
        preset: selectedPreset
          ? `${selectedPreset.kind}:${selectedPreset.id}`
          : "",
        items: invite?.allow_pick ? [...selectedItems].sort() : [],
        dlT: invite?.allow_pick && hasDownloadItem ? downloadThreads : 0,
        ulT: invite?.allow_pick && hasUploadItem ? uploadThreads : 0,
        filter: currentFilter || null,
      }),
    [
      inputText,
      httpKind,
      fileName,
      diagnostic, diagnosticKey,
      canPickBackends,
      selectedBackends,
      selectedPreset,
      invite?.allow_pick,
      selectedItems,
      hasDownloadItem,
      downloadThreads,
      hasUploadItem,
      uploadThreads,
      currentFilter,
    ]
  );

  const previewStale = Boolean(preview && previewConfigKey !== currentConfigKey);

  useEffect(() => {
    if (previewLock.current !== null && previewLock.current !== currentConfigKey) {
      previewSeqRef.current++;
      previewLock.current = null;
      setPreviewing(false);
    }
  }, [currentConfigKey]);

  useEffect(() => {
    if (diagnostic && invite && !invite.allow_pick) {
      previewSeqRef.current++;
      previewLock.current = null;
      setPreviewing(false);
      setDiagnostic("");
      setDiagnosticOpen(false);
      setDiagnosticConflictNotice("");
      setPreview(null);
      setPreviewConfigKey("");
      setPreviewError(t("邀请不允许更改测试项目"));
    } else if (diagnostic && previewStale) {
      setPreview(null);
      setPreviewConfigKey("");
    }
  }, [diagnostic, previewStale, invite]);

  const runPreview = useCallback(
    async (override?: {
      rawText?: string;
      fileName?: string;
      silentToast?: boolean;
    }) => {
      if (
        !invite ||
        !cleanId ||
        submitting ||
        releasing ||
        submittingRef.current ||
        releasingRef.current
      ) {
        return null;
      }
      const raw = (override?.rawText ?? inputText).trim();
      const fname = override?.fileName ?? fileName;
      if (!raw) {
        setPreviewError(t("请先粘贴订阅链接、节点文本或拖入配置文件。"));
        return null;
      }
      if (new TextEncoder().encode(raw).length > MAX_INPUT_BYTES) {
        setPreviewError(t("输入内容超过 16 MiB 上限，请精简后再试。"));
        return null;
      }
      if (needsBackendSelection) {
        setPreviewError(t("请先选择至少 1 个在线测速后端。"));
        return null;
      }
      if (
        !diagnostic && invite.allow_pick &&
        offeredItems.length > 0 &&
        selectedItems.length === 0
      ) {
        setPreviewError(t("请至少选择 1 个检测项。"));
        return null;
      }

      const blocked = diagnosticBlock(diagnostic, diagnosticHosts, selectedItems);
      if (blocked || (diagnostic && !invite.allow_pick)) {
        setPreviewError(blocked || t("邀请不允许更改测试项目"));
        return null;
      }
      if (previewLock.current === currentConfigKey) return null;
      previewLock.current = currentConfigKey;
      const seq = ++previewSeqRef.current;
      setPreviewing(true);
      setPreviewError("");
      setPreviewErrorKind("general");
      setDiagnosticConflictNotice("");

      const summary = detectInputSummary(raw);
      const kind = summary.isHTTPURL
        ? httpKind === "share_links"
          ? "share_links"
          : "subscription_url"
        : "auto";
      const reqConfigKey = JSON.stringify({
        diagnostic, diagnosticKey,
        text: raw,
        httpKind,
        fileName: fname,
        backends: canPickBackends ? [...selectedBackends].sort() : [],
        preset: selectedPreset
          ? `${selectedPreset.kind}:${selectedPreset.id}`
          : "",
        items: invite.allow_pick ? [...selectedItems].sort() : [],
        dlT: invite.allow_pick && hasDownloadItem ? downloadThreads : 0,
        ulT: invite.allow_pick && hasUploadItem ? uploadThreads : 0,
        filter: currentFilter || null,
      });

      try {
        const body = buildInvitePreviewBody({
          diagnostic,
          diagnosticVersions: diagnostic ? diagnosticVersions(diagnosticHosts) : undefined,
          input: {
            kind,
            value: raw,
            file_name: fname || undefined,
          },
          filter: currentFilter,
          invite,
          selectedPresetKey,
          selectedPreset,
          selectedItems,
          selectedBackends: canPickBackends ? selectedBackends : undefined,
          hasDownloadItem,
          downloadThreads,
          hasUploadItem,
          uploadThreads,
        });
        const res = await apiPost<InvitePreviewResponse>(
          `/v1/telegram/invites/${encodeURIComponent(cleanId)}/preview`,
          body
        );
        if (
          unmountedRef.current ||
          submittingRef.current ||
          releasingRef.current ||
          seq !== previewSeqRef.current
        ) {
          return null;
        }
        setPreview(res);
        setPreviewConfigKey(reqConfigKey);
        setPreviewError("");
        if (res.claim_expires_at) {
          setInvite((prev) =>
            prev ? { ...prev, claim_expires_at: res.claim_expires_at } : prev
          );
        }
        if (!override?.silentToast) {
          haptic(res.filtered > 0 ? "light" : "warning");
        }
        return res;
      } catch (err) {
        if (
          unmountedRef.current ||
          submittingRef.current ||
          releasingRef.current ||
          seq !== previewSeqRef.current
        ) {
          return null;
        }
        haptic("error");
        if (
          err instanceof ApiError &&
          isFatalInviteActionError(err.code)
        ) {
          const claimExp =
            typeof err.data?.claim_expires_at === "string"
              ? err.data.claim_expires_at
              : undefined;
          setLoadError({
            code: err.code || "error",
            message: err.message,
            claimExpiresAt: claimExp,
          });
          setInvite(null);
          return null;
        }
        if (err instanceof ApiError && err.code === "forbidden") {
          setPreview(null);
          setPreviewConfigKey("");
          const isEntryForbidden = isDiagnosticEntryForbiddenError(err.data);
          if (!isEntryForbidden) {
            void loadInvite({ silent: true });
          }
          setPreviewErrorKind(isEntryForbidden ? "diagnostic_entry" : "general");
          setPreviewError(err.message);
          return null;
        }
        if (
          err instanceof ApiError &&
          shouldResyncInviteOnError(err.status, err.code)
        ) {
          const prevHosts = diagnostic
            ? diagnosticHosts.map((b) => ({
                ...b,
                diagnostics: b.diagnostics ? { ...b.diagnostics } : undefined,
              }))
            : [];
          setPreview(null);
          setPreviewConfigKey("");
          if (diagnostic && err.status === 409) {
            const fresh = await loadInvite({ silent: true });
            if (!unmountedRef.current) {
              const freshHosts = fresh
                ? diagnosticBackends(
                    selectedBackends,
                    [...(fresh.available_backends ?? []), ...(fresh.backends ?? [])],
                    fresh.offered_items
                  )
                : [];
              const diff = describeDiagnosticOfferDiff(prevHosts, freshHosts);
              setDiagnosticConflictNotice(
                diff || t("后端诊断策略或探针绑定已变更，请核对最新链路与预算后再确认。")
              );
              setDiagnosticOpen(true);
              setPreviewError(t("诊断配置已变化，请核对最新设置后重新预览。"));
            }
            return null;
          }
          void loadInvite({ silent: true });
        }
        setPreviewError(
          err instanceof Error ? err.message : t("预览失败，请检查输入。")
        );
        return null;
      } finally {
        if (!unmountedRef.current && seq === previewSeqRef.current) {
          previewLock.current = null;
          setPreviewing(false);
        }
      }
    },
    [
      invite,
      cleanId,
      currentConfigKey,
      submitting,
      releasing,
      inputText,
      fileName,
      httpKind,
      diagnostic, diagnosticKey,
      canPickBackends,
      needsBackendSelection,
      selectedBackends,
      selectedPreset,
      selectedPresetKey,
      selectedItems,
      offeredItems.length,
      hasDownloadItem,
      downloadThreads,
      hasUploadItem,
      uploadThreads,
      currentFilter,
      loadInvite,
    ]
  );

  function handleFile(file: File) {
    if (file.size > MAX_INPUT_BYTES) {
      haptic("error");
      toast(t("文件体积超过 16 MiB 上限，请精简后再试。"), "error");
      return;
    }
    const reader = new FileReader();
    reader.onload = () => {
      const content = String(reader.result || "");
      setInputText(content);
      setFileName(file.name);
      setPreviewError("");
      setPreviewErrorKind("general");
      haptic("light");
    };
    reader.readAsText(file);
  }

  async function pasteFromClipboard() {
    try {
      if (!navigator.clipboard?.readText) {
        toast(t("当前环境不支持一键读取剪贴板，请长按输入框手动粘贴。"), "info");
        return;
      }
      const clip = await navigator.clipboard.readText();
      if (!clip.trim()) {
        toast(t("剪贴板为空。"), "info");
        return;
      }
      setInputText(clip);
      setFileName("");
      setPreviewError("");
      setPreviewErrorKind("general");
      haptic("light");
    } catch {
      toast(t("无法读取剪贴板权限，请长按输入框手动粘贴。"), "info");
    }
  }

  function clearInput() {
    previewSeqRef.current += 1;
    previewLock.current = null;
    setPreviewing(false);
    setInputText("");
    setFileName("");
    setPreview(null);
    setPreviewConfigKey("");
    setPreviewError("");
    setPreviewErrorKind("general");
    if (fileInputRef.current) fileInputRef.current.value = "";
  }

  const restored = !replaceDraft && !inputText && !preview
    ? restoredInviteDraft(invite, cleanId) : null;
  const restoredKey = restored ? restoredDraftKey(restored) : "";
  const restoredError = restored && invite
    ? rejectedDraft?.key === restoredKey
      ? rejectedDraft.uncertain
        ? t("提交结果尚未确认，请刷新邀请后再试。")
        : t("这份草稿无法再次提交，请刷新邀请或更换输入。")
      : restoredDraftBlock(invite, restored, syncedNowMs)
    : "";
  const effectiveMode = restored ? restored.params?.diagnostic || "" : diagnostic;

  // One-click atomic direct submit: uses POST /v1/telegram/invites/{id}/submit
  // with input in a single HTTP request (or reuses a fresh optional preview draft).
  async function handleSubmit() {
    if (
      !invite?.can_submit ||
      refreshingInvite ||
      !cleanId ||
      submitting ||
      releasing ||
      previewing ||
      previewLock.current !== null ||
      submittingRef.current ||
      releasingRef.current
    ) {
      return;
    }
    if (restored) {
      if (restoredError) return;
      await sendSubmission(restoredDraftBody(restored), restored.filtered);
      return;
    }
    const raw = inputText.trim();
    if (!raw) {
      setPreviewError(t("请先粘贴订阅链接、节点文本或拖入配置文件。"));
      return;
    }
    if (inputTooLarge) {
      setPreviewError(t("输入内容超过 16 MiB 上限，请精简后再试。"));
      return;
    }
    if (needsBackendSelection) {
      setPreviewError(t("请先选择至少 1 个在线测速后端。"));
      return;
    }
    if (customSelectionEmpty) {
      setPreviewError(t("请至少选择 1 个检测项。"));
      return;
    }

    const activePreview = preview && !previewStale ? preview : null;
    if (diagnostic) {
      const blocked = diagnosticBlock(diagnostic, diagnosticHosts, selectedItems, activePreview?.filtered);
      if (!invite.allow_pick || blocked || activePreview?.restrictions?.length) {
        setPreviewError(blocked || activePreview?.restrictions?.[0] || t("邀请不允许更改测试项目"));
        return;
      }
      if (!activePreview?.draft_id || !(activePreview.revision > 0)) {
        await runPreview();
        return;
      }
    }
    if (activePreview && activePreview.filtered <= 0) {
      haptic("warning");
      setPreviewError(t("未解析出可用节点，请检查输入内容或筛选条件。"));
      return;
    }

    const summary = detectInputSummary(raw);
    const kind = summary.isHTTPURL
      ? httpKind === "share_links"
        ? "share_links"
        : "subscription_url"
      : "auto";
    const submitBody = buildInviteSubmitBody({
      diagnostic,
      input: {
        kind,
        value: raw,
        file_name: fileName || undefined,
      },
      filter: currentFilter,
      invite,
      selectedPresetKey,
      selectedPreset,
      selectedItems,
      selectedBackends: canPickBackends ? selectedBackends : undefined,
      hasDownloadItem,
      downloadThreads,
      hasUploadItem,
      uploadThreads,
      matchedDraft: activePreview
        ? { draft_id: activePreview.draft_id, revision: activePreview.revision }
        : null,
    });

    await sendSubmission(submitBody, activePreview?.filtered);
  }

  async function sendSubmission(submitBody: Record<string, unknown>, draftNodes?: number) {
    if (!invite?.can_submit || submittingRef.current || releasingRef.current || refreshingRef.current) return;
    // Do not let a GET started before this POST restore the old action.
    inviteRequest.current++;
    const reqConfigKey = currentConfigKey;
    // Invalidate any in-flight preview callback before starting atomic submit
    previewSeqRef.current += 1;
    previewLock.current = null;
    setPreviewing(false);
    submittingRef.current = true;
    setSubmitting(true);
    setPreviewError("");
    setPreviewErrorKind("general");
    try {
      const res = await apiPost<InviteSubmitResponse>(
        `/v1/telegram/invites/${encodeURIComponent(cleanId)}/submit`,
        submitBody
      );
      if (unmountedRef.current) return;
      haptic("success");
      setInvite((prev) =>
        prev
          ? {
              ...prev,
              state: res.state,
              can_submit: false,
              task_id: res.task_id || prev.task_id,
              draft_id: res.draft_id || prev.draft_id,
              diagnostic: effectiveMode,
              draft_preview: undefined,
              draft_nodes: res.draft_nodes ?? draftNodes ?? prev.draft_nodes,
            }
          : prev
      );
      setInputText("");
      setFileName("");
      setPreview(null);
      if (res.status) {
        setTaskStatus(res.status);
      }
      if (res.state === "pending_confirm") {
        toast(t("已提交给发起人确认。"), "ok");
      } else {
        toast(t("测试任务已启动。"), "ok");
      }
    } catch (err) {
      if (unmountedRef.current) return;
      haptic("error");
      if (
        err instanceof ApiError &&
        isFatalInviteActionError(err.code)
      ) {
        const claimExp =
          typeof err.data?.claim_expires_at === "string"
            ? err.data.claim_expires_at
            : undefined;
        setLoadError({
          code: err.code || "error",
          message: err.message,
          claimExpiresAt: claimExp,
        });
        setInvite(null);
      } else if (err instanceof ApiError && err.code === "forbidden") {
        setPreview(null);
        setPreviewConfigKey("");
        const isEntryForbidden = isDiagnosticEntryForbiddenError(err.data);
        if (!isEntryForbidden) {
          void loadInvite({ silent: true });
        }
        setPreviewErrorKind(isEntryForbidden ? "diagnostic_entry" : "general");
        setPreviewError(err.message);
      } else if (restored) {
        const uncertain = err instanceof ApiError && (err.status === 0 || err.status >= 500 || err.status === 429);
        setRejectedDraft({ key: restoredKey, uncertain });
        setPreviewError(uncertain ? t("上次提交结果未知，正在核对邀请状态。")
          : err instanceof Error ? err.message : t("提交失败，请重试。"));
        const fresh = await loadInvite({ silent: true });
        if (uncertain && !unmountedRef.current) {
          if (canRetryRestoredDraft(fresh, cleanId, restoredKey, Date.now() + serverOffsetRef.current)) {
            setPreviewError(t("已确认草稿仍可提交，请手动重试。"));
          } else {
            setPreviewError(fresh ? "" : t("提交结果尚未确认，请刷新邀请后再试。"));
          }
        }
      } else if (err instanceof ApiError && (err.status === 0 || err.status === 504)) {
        setPreviewError(t("上次提交结果未知，正在核对邀请状态。"));
        await loadInvite({ silent: true });
      } else if (err instanceof ApiError) {
        const embeddedPreview =
          extractPreviewFromSubmitError<InvitePreviewResponse>(err.data);
        if (embeddedPreview) {
          setPreview({
            ...embeddedPreview,
            preset: embeddedPreview.preset || invite.preset,
          });
          setPreviewConfigKey(reqConfigKey);
          setPreviewError(err.message);
        } else if (shouldResyncInviteOnError(err.status, err.code)) {
          const prevHosts = diagnostic
            ? diagnosticHosts.map((b) => ({
                ...b,
                diagnostics: b.diagnostics ? { ...b.diagnostics } : undefined,
              }))
            : [];
          setPreview(null);
          setPreviewConfigKey("");
          if (diagnostic && err.status === 409) {
            const fresh = await loadInvite({ silent: true });
            if (!unmountedRef.current) {
              const freshHosts = fresh
                ? diagnosticBackends(
                    selectedBackends,
                    [...(fresh.available_backends ?? []), ...(fresh.backends ?? [])],
                    fresh.offered_items
                  )
                : [];
              const diff = describeDiagnosticOfferDiff(prevHosts, freshHosts);
              setDiagnosticConflictNotice(
                diff || t("后端诊断策略或探针绑定已变更，请核对最新链路与预算后再确认。")
              );
              setDiagnosticOpen(true);
              setPreviewError(t("诊断配置已变化，请核对最新设置后重新预览。"));
            }
          } else {
            setPreviewError(err.message);
            void loadInvite({ silent: true });
          }
        } else {
          setPreviewError(err.message);
        }
      } else {
        setPreviewError(
          err instanceof Error ? err.message : t("提交失败，请重试。")
        );
      }
    } finally {
      submittingRef.current = false;
      if (!unmountedRef.current) {
        setSubmitting(false);
      }
    }
  }

  async function handleOpenSponsorWorkspace() {
    if (!cleanId || openingWorkspace) return;
    setOpeningWorkspace(true);
    try {
      await openLaunchInWorkspace(cleanId);
      haptic("light");
    } catch (err) {
      haptic("error");
      toast(
        err instanceof Error
          ? err.message
          : t("无法进入工作台确认，请刷新后重试。"),
        "error"
      );
      loadInvite({ silent: true });
    } finally {
      setOpeningWorkspace(false);
    }
  }

  async function handleRelease() {
    if (
      !invite ||
      !cleanId ||
      releasing ||
      submitting ||
      releasingRef.current ||
      submittingRef.current
    ) {
      return;
    }
    const ok = await confirm({
      title: t("放弃本次邀请"),
      message:
        invite.recipient_id === 0
          ? t("放弃后，此开放邀请名额将立即释放回群聊供其他成员领取。")
          : t("确定退出本次邀请提交？您可以稍后在有效期内重新打开。"),
      confirmText: t("确认放弃"),
      danger: true,
    });
    if (!ok) return;
    if (unmountedRef.current || submittingRef.current || releasingRef.current) {
      return;
    }
    previewSeqRef.current += 1;
    previewLock.current = null;
    setPreviewing(false);
    inviteRequest.current++;
    releasingRef.current = true;
    setReleasing(true);
    try {
      await apiPost(
        `/v1/telegram/invites/${encodeURIComponent(cleanId)}/release`,
        {}
      );
      if (unmountedRef.current) return;
      haptic("light");
      setReleased(true);
      toast(t("已放弃本次邀请。"), "ok");
    } catch (err) {
      if (unmountedRef.current) return;
      haptic("error");
      toast(
        err instanceof Error ? err.message : t("操作失败，请稍后重试。"),
        "error"
      );
    } finally {
      releasingRef.current = false;
      if (!unmountedRef.current) {
        setReleasing(false);
      }
    }
  }

  // States 1–7
  if (!cleanId) {
    return (
      <InviteEmptyState
        mini={mini}
        authorized={Boolean(account?.authorized)}
        onCloseToGroup={closeToGroup}
      />
    );
  }

  if (unauthenticated) {
    return <InviteUnauthenticatedState onRequestLogin={onRequestLogin} />;
  }

  if (loading) {
    return <InviteLoadingState />;
  }

  if (loadError || !invite) {
    return (
      <InviteErrorState
        error={
          loadError || {
            code: "not_found",
            message: t("邀请不存在或已失效"),
          }
        }
        claimRemainingMs={claimRemainingMs}
        mini={mini}
        authorized={Boolean(account?.authorized)}
        onRetry={() => loadInvite()}
        onCloseToGroup={closeToGroup}
      />
    );
  }

  if (released) {
    return (
      <InviteReleasedState
        invite={invite}
        mini={mini}
        onReopen={() => loadInvite()}
        onCloseToGroup={closeToGroup}
      />
    );
  }

  if (
    invite.role === "sponsor" &&
    !invite.can_submit &&
    invite.state === "claimed"
  ) {
    return (
      <InviteSponsorClaimedState
        invite={invite}
        inviteRemainingMs={inviteRemainingMs}
        claimRemainingMs={claimRemainingMs}
        mini={mini}
        onRefresh={() => loadInvite()}
        onCloseToGroup={closeToGroup}
      />
    );
  }

  if (invite.state === "pending_confirm") {
    return (
      <InvitePendingConfirmState
        invite={invite}
        inviteRemainingMs={inviteRemainingMs}
        claimRemainingMs={claimRemainingMs}
        mini={mini}
        openingWorkspace={openingWorkspace}
        onRefresh={() => loadInvite()}
        onOpenSponsorWorkspace={handleOpenSponsorWorkspace}
        onCloseToGroup={closeToGroup}
      />
    );
  }

  // State 8: Submitted -> Adaptive Wide Report View
  if (invite.state === "submitted") {
    return (
      <InviteChrome wide>
        <div className="space-y-4">
          <InviteContextHero
            invite={invite}
            inviteRemainingMs={inviteRemainingMs}
            claimRemainingMs={claimRemainingMs}
            compact
          />
          <InviteReportView
            cleanId={cleanId}
            invite={invite}
            mini={mini}
            taskStatus={taskStatus}
            taskLoading={taskLoading}
            taskError={taskError}
            result={result}
            resultLoading={resultLoading}
            resultError={resultError}
            streamMode={streamMode}
            onRetryTask={fetchTaskAndLiveResult}
            onRetryResult={() => setResultReloadTick((n) => n + 1)}
            onCloseToGroup={closeToGroup}
          />
        </div>
      </InviteChrome>
    );
  }

  // State 9: Active Guest Submission Form — Mobile First-Screen Direct Input
  const matchedPreview = restored ?? (preview && !previewStale ? preview : null);
  const inviteDiagnosticBlocked = !restored && diagnostic
    ? diagnosticBlock(diagnostic, diagnosticHosts, selectedItems, matchedPreview?.filtered)
    : "";
  const primaryDisabled =
    submitting ||
    releasing ||
    previewing ||
    refreshingInvite ||
    !invite.can_submit ||
    (restored ? Boolean(restoredError) :
      !inputText.trim() || inputTooLarge || needsBackendSelection || customSelectionEmpty ||
      Boolean(inviteDiagnosticBlocked) ||
      (Boolean(matchedPreview) && matchedPreview!.filtered <= 0));

  const primaryLabel = submitting
    ? matchedPreview
      ? t("正在提交…")
      : t("正在解析并提交…")
    : restored
      ? invite.require_confirm ? t("提交给发起人确认") : effectiveMode ? t("开始诊断") : t("开始测试")
    : needsBackendSelection
      ? t("请先选择测速后端")
      : matchedPreview && matchedPreview.filtered <= 0
        ? t("暂无可用节点")
        : diagnostic && !matchedPreview ? t("预览诊断")
        : invite.require_confirm
          ? matchedPreview
            ? t("提交给发起人确认（{0}）", matchedPreview.filtered)
            : t("提交给发起人确认")
          : diagnostic ? t("开始诊断") : matchedPreview
            ? t("开始测试（{0} 个节点）", matchedPreview.filtered)
            : t("开始测试");

  const lockedItems =
    invite.items && invite.items.length > 0
      ? invite.items
      : invite.preset?.items || [];

  const hasDiagnosticCapability = Boolean(
    diagnostic || diagnosticHosts.some((b) => b.diagnostics)
  );
  const showDiagnosticPane = Boolean(diagnostic || diagnosticOpen);
  const showStandardPresets =
    inviteShowsStandardPresets(diagnostic) && !diagnosticOpen;
  const showBandwidthThreads =
    inviteShowsBandwidthThreads(diagnostic, hasDownloadItem, hasUploadItem) &&
    (!diagnosticOpen || diagnostic === "loaded");
  const exitFallback = exitOnlyFallbackMode(
    diagnostic,
    diagnosticHosts,
    selectedItems
  );
  const loadedDownloadItem = offeredItems.find(
    (it) => it.id === "bandwidth.download"
  );
  const loadedUploadItem = offeredItems.find(
    (it) => it.id === "bandwidth.upload"
  );

  const selectedBackendLabel = (() => {
    const pool = canPickBackends
      ? invite.available_backends || []
      : invite.backends || [];
    const activeIds = canPickBackends
      ? selectedBackends
      : (invite.backends || []).map((b) => b.id);
    const names = activeIds
      .map((id) => pool.find((b) => b.id === id)?.name || id)
      .filter(Boolean);
    if (names.length === 0) return t("未选后端");
    if (names.length === 1) return names[0];
    return `${names[0]} +${names.length - 1}`;
  })();

  const activePresetMeta =
    effectiveSelectedPresetKey && invite.available_presets
      ? invite.available_presets.find(
          (p) => `${p.kind}:${p.id}` === effectiveSelectedPresetKey
        ) || null
      : null;

  const summaryModeLabel = effectiveMode
    ? t(diagnosticLabels[effectiveMode])
    : !invite.allow_pick
      ? invite.preset?.name || t("{0} 项检测", lockedItems.length)
      : activePresetMeta
        ? `${activePresetMeta.name} (${selectedItems.length})`
        : t("已选 {0} 项", selectedItems.length);

  function switchDiagnosticMode(next: DiagnosticMode) {
    previewSeqRef.current++;
    previewLock.current = null;
    setPreviewing(false);
    setDiagnostic(next);
    setDiagnosticConflictNotice("");
    setDiagnosticOpen(Boolean(next));
    setPreview(null);
    setPreviewConfigKey("");
    setPreviewError("");
    setPreviewErrorKind("general");
  }

  function openFilterForAuthorizedNodes() {
    setFilterOpen(true);
    window.setTimeout(() => {
      includeInputRef.current?.scrollIntoView({
        behavior: "smooth",
        block: "center",
      });
      includeInputRef.current?.focus();
    }, 60);
  }

  const bottomActionBar = (
    <div className="min-w-0">
      <div className="mb-2 flex min-w-0 items-center justify-between gap-2 text-[11.5px] text-[var(--muted)]">
        <span className="truncate">
          <span className="font-medium text-[var(--ink-2)]">
            {selectedBackendLabel}
          </span>
          <span className="mx-1.5" aria-hidden="true">·</span>
          <span>{summaryModeLabel}</span>
          {invite.require_confirm && (
            <>
              <span className="mx-1.5" aria-hidden="true">·</span>
              <span className="text-[var(--warn)]">{t("需发起人确认")}</span>
            </>
          )}
        </span>
        {matchedPreview && (
          <span className="shrink-0 font-medium text-[var(--brand-ink)] tabular-nums">
            {t("{0} 节点", matchedPreview.filtered)}
          </span>
        )}
      </div>
      <div className="flex items-center gap-2">
        <button
          type="button"
          disabled={submitting || releasing}
          onClick={handleRelease}
          className="btn-secondary inline-flex shrink-0 items-center gap-1.5 rounded-xl px-3 py-2.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--bad)] sm:px-3.5"
        >
          {releasing ? (
            <Loader2 className="h-3.5 w-3.5 animate-spin" />
          ) : (
            <X className="h-3.5 w-3.5" />
          )}
          <span>{t("放弃邀请")}</span>
        </button>
        <button
          type="button"
          data-main="true"
          disabled={primaryDisabled}
          onClick={handleSubmit}
          className="btn-primary flex min-w-0 flex-1 items-center justify-center gap-1.5 rounded-xl px-3 py-2.5 text-sm font-semibold sm:px-5"
        >
          {submitting ? (
            <Loader2 className="h-4 w-4 animate-spin" />
          ) : invite.require_confirm ? (
            <Send className="h-4 w-4" />
          ) : (
            <Play className="h-4 w-4 fill-current" />
          )}
          <span className="min-w-0 whitespace-normal text-balance leading-tight">
            {primaryLabel}
          </span>
        </button>
      </div>
    </div>
  );

  return (
    <InviteChrome footer={bottomActionBar}>
      <div className="space-y-3.5">
        {/* Compact Top Context Strip — keeps unified input on mobile first screen */}
        <InviteContextHero
          invite={invite}
          inviteRemainingMs={inviteRemainingMs}
          claimRemainingMs={claimRemainingMs}
          compact
        />

        {restored ? (
          <section className="card-surface overflow-hidden rounded-2xl text-xs leading-relaxed">
            <div className="space-y-3 p-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h1 className="text-sm font-semibold">{t("继续上次的草稿")}</h1>
                <Badge tone="brand">{t("命中 {0} / {1} 个节点", restored.filtered, restored.valid)}</Badge>
              </div>
              <dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1.5 break-words">
                <dt className="text-[var(--muted)]">{t("测速后端")}</dt>
                <dd className="min-w-0">{diagnosticBackends(restored.selected_backends, restored.backends)
                  .map(host => host.name || host.id).join(" / ")}</dd>
                <dt className="text-[var(--muted)]">{t("测试项目")}</dt>
                <dd>{effectiveMode ? t(diagnosticLabels[effectiveMode]) : restored.selection.selected
                  .map(id => formatItemLabel(id, offeredLabelMap)).join(" · ")}</dd>
                {Boolean(restored.estimate?.download_bytes || restored.estimate?.upload_bytes) && <>
                  <dt className="text-[var(--muted)]">{t("预计流量")}</dt>
                  <dd>{t("下载")} {formatBytes(restored.estimate.download_bytes || 0)} · {t("上传")} {formatBytes(restored.estimate.upload_bytes || 0)}</dd>
                </>}
              </dl>
              {restored.nodes?.length > 0 && (
                <div className="space-y-1.5">
                  <button
                    type="button"
                    aria-expanded={restoredNodesOpen}
                    onClick={() => setRestoredNodesOpen((v) => !v)}
                    className="inline-flex items-center gap-1 font-semibold text-[var(--brand-ink)] hover:underline"
                  >
                    <span>{t("查看已选节点")}</span>
                    <span className="tabular-nums text-[var(--muted)]">
                      ({restored.nodes.length})
                    </span>
                    {restoredNodesOpen ? (
                      <ChevronUp className="h-3.5 w-3.5" />
                    ) : (
                      <ChevronDown className="h-3.5 w-3.5" />
                    )}
                  </button>
                  {restoredNodesOpen && (
                    <ol className="max-h-40 list-inside list-decimal space-y-0.5 overflow-auto rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/45 p-2.5 break-all tabular-nums">
                      {restored.nodes.map((node, i) => (
                        <li key={node.instance_id || i}>{node.name}</li>
                      ))}
                    </ol>
                  )}
                </div>
              )}
            </div>
            {effectiveMode && (
              <div className="border-t border-[var(--line)] p-3.5">
                <DiagnosticPicker
                  readOnly
                  compact
                  mode={effectiveMode}
                  onChange={() => {}}
                  params={restored.params}
                  items={restored.selection.selected}
                  count={restored.filtered}
                  backends={diagnosticBackends(
                    restored.selected_backends,
                    restored.backends
                  )}
                />
              </div>
            )}
            <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--line)] px-4 py-3">
              <span className="text-[var(--muted)]">{t("重新预览新输入后，原草稿将被替换。")}</span>
              <button type="button" className="btn-secondary rounded-lg px-3 py-2" disabled={submitting || releasing || refreshingInvite}
                onClick={() => {
                  setReplaceDraft(true);
                  clearInput();
                  setDiagnostic("");
                  setDiagnosticOpen(false);
                  setDiagnosticConflictNotice("");
                }}>{t("更换输入")}</button>
            </div>
          </section>
        ) : <>
        {/* First-Screen Unified Paste + File Upload Input Card */}
        <section className="card-surface overflow-hidden rounded-2xl">
          <div className="p-3.5 sm:p-4">
            <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
              <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                <h1 className="text-[13.5px] font-semibold tracking-tight text-[var(--ink)]">
                  {t("粘贴或上传代理节点")}
                </h1>
                {inputSummary.kindLabel && (
                  <Badge tone="brand" dot className="tabular-nums">
                    {inputSummary.kindLabel}
                    {inputSummary.approxCount > 0 &&
                      ` · ~${inputSummary.approxCount}`}
                  </Badge>
                )}
                {fileName && (
                  <Badge tone="info">
                    <span className="max-w-[140px] truncate">{fileName}</span>
                  </Badge>
                )}
              </div>

              <div className="flex items-center gap-1">
                <input
                  ref={fileInputRef}
                  type="file"
                  accept=".yaml,.yml,.txt,.conf,.sub,text/plain"
                  className="hidden"
                  onChange={(e) => {
                    const f = e.target.files?.[0];
                    if (f) handleFile(f);
                    e.target.value = "";
                  }}
                />
                <button
                  type="button"
                  onClick={() => void pasteFromClipboard()}
                  className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs font-medium text-[var(--ink-2)] hover:text-[var(--ink)]"
                >
                  <ClipboardPaste className="h-3.5 w-3.5 text-[var(--brand)]" />
                  <span>{t("粘贴")}</span>
                </button>
                <button
                  type="button"
                  onClick={() => fileInputRef.current?.click()}
                  className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs font-medium text-[var(--ink-2)] hover:text-[var(--ink)]"
                >
                  <FileUp className="h-3.5 w-3.5" />
                  <span>{t("上传文件")}</span>
                </button>
                {inputText.trim() && (
                  <button
                    type="button"
                    onClick={clearInput}
                    className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs text-[var(--muted)] hover:text-[var(--bad)]"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    <span>{t("清空")}</span>
                  </button>
                )}
              </div>
            </div>

            <div
              onDragOver={(e) => {
                e.preventDefault();
                setDragActive(true);
              }}
              onDragLeave={() => setDragActive(false)}
              onDrop={(e) => {
                e.preventDefault();
                setDragActive(false);
                const f = e.dataTransfer.files?.[0];
                if (f) handleFile(f);
              }}
              className="relative"
            >
              {dragActive && (
                <div className="pointer-events-none absolute inset-0 z-10 flex flex-col items-center justify-center gap-1.5 rounded-xl border border-dashed border-[var(--brand)] bg-[var(--surface)]/90 text-xs font-semibold text-[var(--brand-ink)] backdrop-blur-xs">
                  <UploadCloud className="h-5 w-5 text-[var(--brand)]" />
                  <span>{t("释放文件以载入节点配置")}</span>
                </div>
              )}

              <textarea
                aria-invalid={inputTooLarge}
                aria-label={t("粘贴订阅链接或代理节点配置")}
                rows={3}
                value={inputText}
                onChange={(e) => {
                  setInputText(e.target.value);
                  setFileName("");
                  setPreviewError("");
                  setPreviewErrorKind("general");
                }}
                onKeyDown={(e) => {
                  if ((e.metaKey || e.ctrlKey) && e.key === "Enter" && !primaryDisabled) {
                    e.preventDefault();
                    void handleSubmit();
                  }
                }}
                autoCapitalize="off"
                autoCorrect="off"
                spellCheck={false}
                placeholder={t(
                  "粘贴订阅链接、节点分享链接（ss / vmess / vless / trojan / hy2）、Base64 或 Clash YAML，或直接拖入配置文件…"
                )}
                className="source-editor block min-h-[88px] w-full resize-y rounded-xl border border-[var(--line-strong)] bg-[var(--surface-2)]/40 px-3 py-2.5 font-mono text-[13px] leading-relaxed text-[var(--ink)] transition-colors placeholder:font-sans placeholder:text-[var(--muted)] focus:bg-[var(--surface)] sm:min-h-[104px] sm:px-3.5"
              />

              <div className="mt-2 flex flex-wrap items-center justify-between gap-2 text-[11px] text-[var(--muted)]">
                <span className="inline-flex min-w-0 items-center gap-1.5">
                  <ShieldCheck className="h-3.5 w-3.5 shrink-0 text-[var(--ok)]" />
                  <span className="truncate">
                    {fileName || inputBytes >= 1024 * 1024
                      ? `${formatBytes(inputBytes)} / 16 MiB`
                      : t("原始订阅仅用于本次解析，绝不发往群聊")}
                  </span>
                </span>

                {inputText.trim() && (
                  <button
                    type="button"
                    disabled={
                      previewing ||
                      submitting ||
                      releasing ||
                      inputTooLarge ||
                      needsBackendSelection ||
                      customSelectionEmpty
                    }
                    onClick={() => runPreview()}
                    className="btn-ghost inline-flex shrink-0 items-center gap-1 rounded-full px-2.5 py-0.5 text-xs font-medium text-[var(--brand-ink)] hover:bg-[var(--brand-soft)]"
                  >
                    {previewing ? (
                      <Loader2 className="h-3 w-3 animate-spin" />
                    ) : (
                      <Eye className="h-3 w-3" />
                    )}
                    {diagnostic ? t("预览诊断") : t("预览节点")}
                  </button>
                )}
              </div>
            </div>

            {inputSummary.isHTTPURL && (
              <div className="mt-2.5 flex flex-wrap items-center justify-between gap-2 rounded-xl bg-[var(--surface-2)]/50 px-3 py-2 text-xs">
                <span className="text-[var(--ink-2)]">
                  {t("检测到 HTTP(S) 链接，解析方式：")}
                </span>
                <SegmentedControl<"auto" | "share_links">
                  ariaLabel={t("HTTP(S) 链接解析方式")}
                  size="sm"
                  value={httpKind}
                  onChange={setHttpKind}
                  options={[
                    { value: "auto", label: t("自动识别（订阅链接）") },
                    { value: "share_links", label: t("按 HTTP 代理节点") },
                  ]}
                />
              </div>
            )}

            {inputSummary.unsupportedCount > 0 && (
              <AlertBanner tone="warn" className="mt-2.5">
                {t(
                  "检测到暂不支持直接解析的分享链接协议（{0}，共 {1} 条），建议改用 Clash / Mihomo YAML 或通过 Sub-Store 转换后导入。",
                  inputSummary.unsupportedSchemes.join(", "),
                  inputSummary.unsupportedCount
                )}
              </AlertBanner>
            )}

            {inputTooLarge && (
              <AlertBanner tone="bad" className="mt-2.5">
                {t(
                  "输入内容已超过 16 MiB 上限（当前 {0}），请精简后再试。",
                  formatBytes(inputBytes)
                )}
              </AlertBanner>
            )}
          </div>

          {/* Backend Selection / Display Strip */}
          <div className="border-t border-[var(--line)] bg-[var(--surface-2)]/20 px-3.5 py-3 sm:px-4">
            <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
              <span className="inline-flex items-center gap-1.5 text-xs font-semibold text-[var(--ink)]">
                <Server className="h-3.5 w-3.5 text-[var(--brand)]" />
                {t("测速后端")}
              </span>
              {canPickBackends && (
                <span className="text-[11px] text-[var(--muted)] tabular-nums">
                  {t(
                    "已选 {0} / 最多 {1} 个",
                    selectedBackends.length,
                    Math.max(1, invite.max_backends || 1)
                  )}
                </span>
              )}
            </div>

            {needsBackendSelection && (
              <div
                role="status"
                className="mb-2 flex items-center gap-1.5 rounded-lg border border-[var(--warn-line)] bg-[var(--warn-soft)]/70 px-2.5 py-1.5 text-xs font-medium text-[var(--ink)]"
              >
                <AlertCircle className="h-3.5 w-3.5 shrink-0 text-[var(--warn)]" />
                <span>{t("请先点选本次要使用的测速后端。")}</span>
              </div>
            )}

            {canPickBackends ? (
              <BackendPicker
                items={(invite.available_backends || []).map(
                  (bk): BackendPickerItem => {
                    const offline = bk.state === "offline";
                    return {
                      id: bk.id,
                      name: bk.name || bk.id,
                      state: bk.state,
                      online: !offline,
                      disabled: offline,
                      title: offline ? t("离线") : bk.name || bk.id,
                    };
                  }
                )}
                selectedIds={selectedBackends}
                onToggle={toggleInviteBackend}
                compactThreshold={8}
                columns={3}
                maxHeightClass="max-h-64"
                highlightUnselected={needsBackendSelection}
              />
            ) : (
              <div className="flex max-h-32 flex-wrap gap-1.5 overflow-y-auto">
                {(invite.backends || []).map((bk) => (
                  <Badge key={bk.id} tone="neutral">
                    <span
                      className={`h-1.5 w-1.5 rounded-full ${
                        bk.state === "online"
                          ? "bg-[var(--ok)]"
                          : bk.state === "degraded"
                            ? "bg-[var(--warn)]"
                            : "bg-[var(--bad)]"
                      }`}
                    />
                    {bk.name || bk.id}
                  </Badge>
                ))}
              </div>
            )}
          </div>

          {/* Preset & Test Item / Diagnostic Mode Selection */}
          <div className="border-t border-[var(--line)] px-3.5 py-3 sm:px-4">
            {invite.allow_pick ? (
              <div className="space-y-2.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2">
                    <span className="text-xs font-semibold text-[var(--ink)]">
                      {showDiagnosticPane ? t("诊断模式") : t("测试项目")}
                    </span>
                    {showDiagnosticPane ? (
                      diagnostic ? (
                        <Badge tone="brand">
                          {t(diagnosticLabels[diagnostic])}
                        </Badge>
                      ) : null
                    ) : (
                      <span
                        className={`text-[11.5px] font-medium tabular-nums ${
                          selectedItems.length > 0
                            ? "text-[var(--muted)]"
                            : "text-[var(--warn)]"
                        }`}
                      >
                        {t("已选 {0} 项", selectedItems.length)}
                      </span>
                    )}
                  </div>

                  <div className="flex flex-wrap items-center gap-1.5">
                    {hasDiagnosticCapability && (
                      <SegmentedControl<"standard" | "diagnostic">
                        ariaLabel={t("测试类型")}
                        size="sm"
                        value={showDiagnosticPane ? "diagnostic" : "standard"}
                        onChange={(modeTab) => {
                          haptic("light");
                          if (modeTab === "standard") {
                            switchDiagnosticMode("");
                          } else {
                            setDiagnosticOpen(true);
                            setCustomItemsOpen(false);
                          }
                        }}
                        options={[
                          { value: "standard", label: t("常规测速") },
                          {
                            value: "diagnostic",
                            label: t("高级诊断"),
                            icon: <Radio className="h-3 w-3" />,
                          },
                        ]}
                      />
                    )}

                    {showStandardPresets && offeredItems.length > 0 && (
                      <button
                        type="button"
                        aria-expanded={customItemsOpen}
                        onClick={() => setCustomItemsOpen((v) => !v)}
                        className={`inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs font-medium transition-colors ${
                          customItemsOpen
                            ? "border border-[var(--brand-line)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                            : "btn-secondary"
                        }`}
                      >
                        <Plus className="h-3 w-3" />
                        <span>{t("自选")}</span>
                        {customItemsOpen ? (
                          <ChevronUp className="h-3 w-3 text-[var(--brand)]" />
                        ) : (
                          <ChevronDown className="h-3 w-3 text-[var(--muted)]" />
                        )}
                      </button>
                    )}
                  </div>
                </div>

                {!diagnosticOpen && inviteDiagnosticBlocked && (
                  <AlertBanner
                    tone="bad"
                    title={inviteDiagnosticBlocked}
                    actions={
                      <div className="flex flex-wrap items-center gap-1.5">
                        <button
                          type="button"
                          onClick={() => setDiagnosticOpen(true)}
                          className="btn-secondary rounded-lg px-2.5 py-1 text-xs font-medium"
                        >
                          {t("展开高级诊断")}
                        </button>
                        <button
                          type="button"
                          disabled={submitting || releasing}
                          onClick={() => switchDiagnosticMode("")}
                          className="btn-ghost rounded-lg px-2 py-1 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                        >
                          {t("切回常规测速")}
                        </button>
                      </div>
                    }
                  />
                )}

                {!diagnosticOpen && !inviteDiagnosticBlocked && diagnosticConflictNotice && (
                  <AlertBanner
                    tone="warn"
                    title={t("诊断配置已更新，请核对最新条件后重新确认")}
                    actions={
                      <button
                        type="button"
                        onClick={() => setDiagnosticOpen(true)}
                        className="btn-secondary rounded-lg px-2.5 py-1 text-xs font-medium"
                      >
                        {t("展开高级诊断")}
                      </button>
                    }
                  >
                    <p className="break-words text-xs text-[var(--ink-2)]">
                      {diagnosticConflictNotice}
                    </p>
                  </AlertBanner>
                )}

                {showDiagnosticPane && hasDiagnosticCapability && (
                  <DiagnosticPicker
                    compact
                    backends={diagnosticHosts}
                    items={selectedItems}
                    mode={diagnostic}
                    params={matchedPreview?.params}
                    count={matchedPreview?.filtered}
                    disabled={submitting || releasing}
                    configChangedNotice={diagnosticConflictNotice}
                    onChange={(next) => switchDiagnosticMode(next)}
                  />
                )}

                {diagnostic === "loaded" && (loadedDownloadItem || loadedUploadItem) && (
                  <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/40 px-3 py-2 text-xs">
                    <span className="font-medium text-[var(--ink-2)]">
                      {t("负载方向")}
                    </span>
                    <div className="flex flex-wrap items-center gap-1.5">
                      {loadedDownloadItem && (
                        <button
                          type="button"
                          aria-pressed={hasDownloadItem}
                          disabled={!loadedDownloadItem.enabled && !hasDownloadItem}
                          onClick={() => toggleInviteItem(loadedDownloadItem)}
                          className={`inline-flex items-center gap-1 rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors ${
                            hasDownloadItem
                              ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                              : "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)]"
                          }`}
                        >
                          {hasDownloadItem && <Check className="h-3 w-3" />}
                          <span>{loadedDownloadItem.label || t("下载测速")}</span>
                        </button>
                      )}
                      {loadedUploadItem && (
                        <button
                          type="button"
                          aria-pressed={hasUploadItem}
                          disabled={!loadedUploadItem.enabled && !hasUploadItem}
                          onClick={() => toggleInviteItem(loadedUploadItem)}
                          className={`inline-flex items-center gap-1 rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors ${
                            hasUploadItem
                              ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                              : "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)]"
                          }`}
                        >
                          {hasUploadItem && <Check className="h-3 w-3" />}
                          <span>{loadedUploadItem.label || t("上传测速")}</span>
                        </button>
                      )}
                    </div>
                  </div>
                )}

                {showStandardPresets &&
                  invite.available_presets &&
                  invite.available_presets.length > 0 && (
                    <div
                      className={`grid grid-cols-2 gap-1.5 ${
                        invite.available_presets.length >= 3
                          ? "sm:grid-cols-3"
                          : "sm:grid-cols-2"
                      }`}
                    >
                      {invite.available_presets.map((p) => {
                        const key = `${p.kind}:${p.id}`;
                        const active =
                          Boolean(effectiveSelectedPresetKey) &&
                          effectiveSelectedPresetKey === key;
                        return (
                          <button
                            key={key}
                            type="button"
                            aria-pressed={active}
                            title={p.description || ""}
                            onClick={() => selectInvitePreset(p)}
                            className={`group flex min-w-0 items-center justify-between gap-2 rounded-xl border px-2.5 py-2 text-left transition-colors ${
                              active
                                ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                : "border-[var(--line)] bg-[var(--surface-2)]/40 text-[var(--ink-2)] hover:border-[var(--line-strong)] hover:bg-[var(--surface)] hover:text-[var(--ink)]"
                            }`}
                          >
                            <span className="flex min-w-0 items-center gap-1.5">
                              <span
                                className={`shrink-0 ${
                                  active
                                    ? "text-[var(--brand)]"
                                    : "text-[var(--muted)] group-hover:text-[var(--ink)]"
                                }`}
                              >
                                {presetIcon(p)}
                              </span>
                              <span className="truncate text-xs font-semibold">
                                {p.name}
                              </span>
                            </span>
                            <span className="flex shrink-0 items-center gap-1">
                              {p.items && p.items.length > 0 && (
                                <span className="font-mono text-[10.5px] opacity-65 tabular-nums">
                                  {p.items.length}
                                </span>
                              )}
                              {active && (
                                <Check className="h-3 w-3 text-[var(--brand)]" />
                              )}
                            </span>
                          </button>
                        );
                      })}
                    </div>
                  )}

                {showStandardPresets && customItemsOpen && offeredItems.length > 0 && (
                  <div className="space-y-3 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/30 p-3">
                    <SearchInput
                      size="sm"
                      value={itemSearch}
                      onChange={setItemSearch}
                      placeholder={t("搜索检测项名称或 ID…")}
                    />

                    <div className="space-y-3">
                      {groupedOfferedItems.map(([cat, list]) => {
                        const enabledCount = list.filter(
                          (it) => it.enabled
                        ).length;
                        const pickedCount = list.filter((it) =>
                          selectedItems.includes(it.id)
                        ).length;
                        return (
                          <div key={cat} className="space-y-1.5">
                            <div className="flex flex-wrap items-center justify-between gap-2">
                              <span className="text-[11px] font-semibold text-[var(--muted)]">
                                {t(CATEGORY_LABELS[cat] || cat)}{" "}
                                <span className="font-normal tabular-nums">
                                  ({pickedCount}/{enabledCount})
                                </span>
                              </span>
                              <div className="flex items-center gap-2 text-[11px]">
                                {enabledCount > 0 &&
                                  pickedCount < enabledCount && (
                                    <button
                                      type="button"
                                      onClick={() => selectAllCategory(list)}
                                      className="font-medium text-[var(--brand-ink)] hover:underline"
                                    >
                                      {t("全选")}
                                    </button>
                                  )}
                                {pickedCount > 0 && (
                                  <button
                                    type="button"
                                    onClick={() => clearCategory(list)}
                                    className="font-medium text-[var(--muted)] hover:text-[var(--bad)]"
                                  >
                                    {t("清空")}
                                  </button>
                                )}
                              </div>
                            </div>
                            <div className="flex flex-wrap gap-1.5">
                              {list.map((item) => {
                                const checked = selectedItems.includes(item.id);
                                const disabledReason = !item.enabled
                                  ? item.reason ||
                                    item.description ||
                                    t("当前邀请所选测速后端不支持此检测项")
                                  : item.description || "";
                                return (
                                  <button
                                    key={item.id}
                                    type="button"
                                    aria-pressed={checked}
                                    aria-disabled={
                                      !item.enabled && !checked
                                        ? true
                                        : undefined
                                    }
                                    onClick={() => toggleInviteItem(item)}
                                    title={disabledReason}
                                    className={`inline-flex items-center gap-1 rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors ${
                                      checked && !item.enabled
                                        ? "border-[var(--warn)] bg-[var(--warn-soft)] text-[var(--warn)]"
                                        : checked
                                          ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                          : item.enabled
                                            ? "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)]"
                                            : "cursor-not-allowed border-[var(--line)] bg-[var(--surface-2)] text-[var(--muted)] opacity-55"
                                    }`}
                                  >
                                    {checked && !item.enabled ? (
                                      <AlertTriangle className="h-3 w-3" />
                                    ) : (
                                      checked && <Check className="h-3 w-3" />
                                    )}
                                    <span>{item.label || item.id}</span>
                                  </button>
                                );
                              })}
                            </div>
                          </div>
                        );
                      })}
                    </div>

                    {selectedItems.length === 0 && (
                      <AlertBanner
                        tone="warn"
                        title={t("请至少选择 1 个检测项")}
                      />
                    )}
                  </div>
                )}

                {showBandwidthThreads && (
                  <div className="space-y-2 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/35 px-3 py-2.5 text-xs">
                    <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                      {hasDownloadItem && (
                        <div className="space-y-1.5">
                          <div className="flex items-center justify-between text-[11px] text-[var(--ink-2)]">
                            <span className="inline-flex items-center gap-1 font-medium">
                              <Gauge className="h-3 w-3 text-[var(--brand)]" />
                              {t("下载线程")}
                            </span>
                            {invite.speed?.max_download_threads ? (
                              <span className="text-[var(--muted)] tabular-nums">
                                {t(
                                  "上限 {0}T",
                                  invite.speed.max_download_threads
                                )}
                              </span>
                            ) : null}
                          </div>
                          <div className="flex flex-wrap gap-1">
                            <button
                              type="button"
                              onClick={() => {
                                setDownloadThreads(0);
                                setPreviewError("");
                                setPreviewErrorKind("general");
                              }}
                              className={`rounded-lg border px-2 py-1 text-[11px] font-medium tabular-nums transition-colors ${
                                downloadThreads === 0
                                  ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                  : "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)]"
                              }`}
                            >
                              {t(
                                "默认 ({0}T)",
                                invite.speed?.default_download_threads || 1
                              )}
                            </button>
                            {allowedThreadPresets(
                              invite.speed?.max_download_threads
                            ).map((n) => (
                              <button
                                key={n}
                                type="button"
                                onClick={() => {
                                  setDownloadThreads(n);
                                  setPreviewError("");
                                  setPreviewErrorKind("general");
                                }}
                                className={`rounded-lg border px-2 py-1 text-[11px] font-medium tabular-nums transition-colors ${
                                  downloadThreads === n
                                    ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                    : "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)]"
                                }`}
                              >
                                {n}T
                              </button>
                            ))}
                          </div>
                        </div>
                      )}
                      {hasUploadItem && (
                        <div className="space-y-1.5">
                          <div className="flex items-center justify-between text-[11px] text-[var(--ink-2)]">
                            <span className="inline-flex items-center gap-1 font-medium">
                              <Gauge className="h-3 w-3 text-[var(--brand)]" />
                              {t("上传线程")}
                            </span>
                            {invite.speed?.max_upload_threads ? (
                              <span className="text-[var(--muted)] tabular-nums">
                                {t(
                                  "上限 {0}T",
                                  invite.speed.max_upload_threads
                                )}
                              </span>
                            ) : null}
                          </div>
                          <div className="flex flex-wrap gap-1">
                            <button
                              type="button"
                              onClick={() => {
                                setUploadThreads(0);
                                setPreviewError("");
                                setPreviewErrorKind("general");
                              }}
                              className={`rounded-lg border px-2 py-1 text-[11px] font-medium tabular-nums transition-colors ${
                                uploadThreads === 0
                                  ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                  : "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)]"
                              }`}
                            >
                              {t(
                                "默认 ({0}T)",
                                invite.speed?.default_upload_threads || 1
                              )}
                            </button>
                            {allowedThreadPresets(
                              invite.speed?.max_upload_threads
                            ).map((n) => (
                              <button
                                key={n}
                                type="button"
                                onClick={() => {
                                  setUploadThreads(n);
                                  setPreviewError("");
                                  setPreviewErrorKind("general");
                                }}
                                className={`rounded-lg border px-2 py-1 text-[11px] font-medium tabular-nums transition-colors ${
                                  uploadThreads === n
                                    ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                    : "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)]"
                                }`}
                              >
                                {n}T
                              </button>
                            ))}
                          </div>
                        </div>
                      )}
                    </div>
                  </div>
                )}
              </div>
            ) : (
              <div>
                <button
                  type="button"
                  aria-expanded={lockedItemsOpen}
                  onClick={() => setLockedItemsOpen((v) => !v)}
                  className="flex w-full items-center justify-between gap-2 text-left text-xs"
                >
                  <div className="flex min-w-0 items-center gap-2">
                    <span className="font-semibold text-[var(--ink)]">
                      {invite.preset?.name || t("默认配置")}
                    </span>
                    {lockedItems.length > 0 && (
                      <Badge tone="neutral">
                        {t("{0} 项检测", lockedItems.length)}
                      </Badge>
                    )}
                    <Badge tone="neutral">
                      <Lock className="h-3 w-3" />
                      {t("已锁定")}
                    </Badge>
                  </div>
                  {lockedItems.length > 0 &&
                    (lockedItemsOpen ? (
                      <ChevronUp className="h-4 w-4 text-[var(--muted)]" />
                    ) : (
                      <ChevronDown className="h-4 w-4 text-[var(--muted)]" />
                    ))}
                </button>
                {lockedItemsOpen && lockedItems.length > 0 && (
                  <div className="mt-2.5 flex flex-wrap gap-1.5 border-t border-[var(--line)] pt-2.5">
                    {lockedItems.map((id) => (
                      <Badge key={id} tone="neutral">
                        {offeredLabelMap.get(id) || id}
                      </Badge>
                    ))}
                  </div>
                )}
              </div>
            )}
          </div>

          {/* Integrated Collapsible Quick Filter inside unified composer card */}
          <div className="border-t border-[var(--line)] bg-[var(--surface-2)]/18">
          {invite.filter_locked ? (
            <div className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 text-xs sm:px-4">
              <div className="flex items-center gap-2 font-medium text-[var(--ink-2)]">
                <Filter className="h-3.5 w-3.5 text-[var(--muted)]" />
                <span>{t("发起人已预设节点筛选")}</span>
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                {invite.filter?.include && invite.filter.include.length > 0 && (
                  <Badge tone="info">
                    {t("包含")} {invite.filter.include.join(", ")}
                  </Badge>
                )}
                {invite.filter?.include_regex && (
                  <Badge tone="info">
                    {t("包含")} /{invite.filter.include_regex}/
                  </Badge>
                )}
                {invite.filter?.exclude && invite.filter.exclude.length > 0 && (
                  <Badge tone="warn">
                    {t("排除")} {invite.filter.exclude.join(", ")}
                  </Badge>
                )}
                {invite.filter?.exclude_regex && (
                  <Badge tone="warn">
                    {t("排除")} /{invite.filter.exclude_regex}/
                  </Badge>
                )}
                {invite.filter?.protocols &&
                  invite.filter.protocols.length > 0 && (
                    <Badge tone="brand">
                      {t("协议")}{" "}
                      {invite.filter.protocols
                        .map((p) => p.toUpperCase())
                        .join(", ")}
                    </Badge>
                  )}
                <Badge tone="neutral">
                  <Lock className="h-3 w-3" />
                  {t("已锁定")}
                </Badge>
              </div>
            </div>
          ) : (
            <>
              <button
                type="button"
                onClick={() => setFilterOpen((v) => !v)}
                aria-expanded={filterOpen}
                className="flex w-full items-center justify-between gap-3 px-3.5 py-2.5 text-left transition-colors hover:bg-[var(--surface-2)]/50 sm:px-4"
              >
                <div className="flex items-center gap-2">
                  <Filter className="h-3.5 w-3.5 text-[var(--muted)]" />
                  <span className="text-xs font-medium text-[var(--ink-2)]">
                    {t("代理节点筛选（可选）")}
                  </span>
                  {activeFilterCount > 0 && (
                    <Badge tone="brand">
                      {t("已启用 {0} 项", activeFilterCount)}
                    </Badge>
                  )}
                </div>
                {filterOpen ? (
                  <ChevronUp className="h-4 w-4 text-[var(--muted)]" />
                ) : (
                  <ChevronDown className="h-4 w-4 text-[var(--muted)]" />
                )}
              </button>

              {filterOpen && (
                <div className="space-y-3 border-t border-[var(--line)] bg-[var(--surface)] px-3.5 py-3 sm:px-4">
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    <div className="space-y-1">
                      <label
                        htmlFor="invite-filter-include"
                        className="block text-[11px] font-medium text-[var(--ink-2)]"
                      >
                        {t("包含关键词（逗号分隔）")}
                      </label>
                      <input
                        ref={includeInputRef}
                        id="invite-filter-include"
                        type="text"
                        value={includeText}
                        onChange={(e) => setIncludeText(e.target.value)}
                        placeholder={t("例如：香港, 日本, IPLC")}
                        className="field-input text-xs"
                      />
                    </div>
                    <div className="space-y-1">
                      <label
                        htmlFor="invite-filter-exclude"
                        className="block text-[11px] font-medium text-[var(--ink-2)]"
                      >
                        {t("排除关键词（逗号分隔）")}
                      </label>
                      <input
                        id="invite-filter-exclude"
                        type="text"
                        value={excludeText}
                        onChange={(e) => setExcludeText(e.target.value)}
                        placeholder={t("例如：过期, 官网, 剩余")}
                        className="field-input text-xs"
                      />
                    </div>
                  </div>

                  <div className="space-y-1.5">
                    <div className="flex items-center justify-between">
                      <span className="text-[11px] font-medium text-[var(--ink-2)]">
                        {t("协议类型")}
                      </span>
                      {activeFilterCount > 0 && (
                        <button
                          type="button"
                          onClick={() => {
                            setIncludeText("");
                            setExcludeText("");
                            setSelectedProtocols([]);
                          }}
                          className="text-[11px] font-medium text-[var(--brand-ink)] hover:underline"
                        >
                          {t("清空筛选")}
                        </button>
                      )}
                    </div>
                    <div className="flex flex-wrap gap-1.5">
                      {PROTOCOL_OPTIONS.map((proto) => {
                        const on = selectedProtocols.includes(proto);
                        return (
                          <button
                            key={proto}
                            type="button"
                            onClick={() =>
                              setSelectedProtocols((prev) =>
                                prev.includes(proto)
                                  ? prev.filter((x) => x !== proto)
                                  : [...prev, proto]
                              )
                            }
                            className={`rounded-lg border px-2.5 py-1 font-mono text-[11px] font-medium uppercase transition-colors ${
                              on
                                ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                : "border-[var(--line)] bg-[var(--surface)] text-[var(--muted)] hover:border-[var(--line-strong)] hover:text-[var(--ink)]"
                            }`}
                          >
                            {proto}
                          </button>
                        );
                      })}
                    </div>
                  </div>
                </div>
              )}
            </>
          )}
          </div>
        </section>

        </>}

        {/* Preview Error & Diagnostics */}
        {(previewError || restoredError) && (
          <AlertBanner
            tone="bad"
            title={
              previewErrorKind === "diagnostic_entry" && !restoredError
                ? t("节点入口未命中授权白名单")
                : t("无法完成解析或提交")
            }
            actions={
              <div className="flex flex-wrap items-center gap-1.5">
                {previewErrorKind === "diagnostic_entry" && !restoredError && (
                  <>
                    {!invite.filter_locked && (
                      <button
                        type="button"
                        onClick={openFilterForAuthorizedNodes}
                        className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-medium"
                      >
                        <Filter className="h-3 w-3" />
                        {t("筛选已授权节点")}
                      </button>
                    )}
                    {exitFallback && (
                      <button
                        type="button"
                        disabled={submitting || releasing}
                        onClick={() => switchDiagnosticMode(exitFallback)}
                        className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-medium text-[var(--brand-ink)]"
                      >
                        <Globe className="h-3 w-3" />
                        {t("改用出口线路")}
                      </button>
                    )}
                    <button
                      type="button"
                      disabled={submitting || releasing}
                      onClick={() => switchDiagnosticMode("")}
                      className="btn-ghost rounded-lg px-2 py-1 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                    >
                      {t("切回常规测速")}
                    </button>
                  </>
                )}
                <button
                  type="button"
                  disabled={refreshingInvite || submitting || releasing}
                  onClick={refreshInviteConfig}
                  className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                >
                  {refreshingInvite ? (
                    <Loader2 className="h-3 w-3 animate-spin" />
                  ) : (
                    <RefreshCw className="h-3 w-3" />
                  )}
                  {t("刷新配置")}
                </button>
              </div>
            }
          >
            <p className="text-xs leading-relaxed">{previewError || restoredError}</p>
            {!restored && previewErrorKind !== "diagnostic_entry" && (
              <p className="mt-1 text-[11px] text-[var(--muted)]">
                {t("本次邀请名额尚未消耗，调整配置后可继续提交。")}
              </p>
            )}
          </AlertBanner>
        )}

        {/* Optional Preview Panel */}
        {preview && (
          <Card
            title={t("解析预览与诊断")}
            actions={
              <div className="flex flex-wrap items-center gap-1.5">
                {previewStale && (
                  <Badge tone="info">{t("配置已变更 · 提交时自动更新")}</Badge>
                )}
                <Badge tone={preview.filtered > 0 ? "ok" : "warn"}>
                  {t("命中 {0} / {1} 个节点", preview.filtered, preview.valid)}
                </Badge>
              </div>
            }
          >
            <div className="grid grid-cols-3 gap-2 text-center">
              <div className="rounded-lg bg-[var(--surface-2)]/70 px-2.5 py-2">
                <div className="text-[11px] text-[var(--muted)]">
                  {t("识别条数")}
                </div>
                <div className="mt-0.5 text-sm font-semibold text-[var(--ink)] tabular-nums">
                  {preview.recognized}
                </div>
              </div>
              <div className="rounded-lg bg-[var(--surface-2)]/70 px-2.5 py-2">
                <div className="text-[11px] text-[var(--muted)]">
                  {t("有效节点")}
                </div>
                <div className="mt-0.5 text-sm font-semibold text-[var(--ok)] tabular-nums">
                  {preview.valid}
                </div>
              </div>
              <div className="rounded-lg bg-[var(--surface-2)]/70 px-2.5 py-2">
                <div className="text-[11px] text-[var(--muted)]">
                  {t("待测命中")}
                </div>
                <div className="mt-0.5 text-sm font-semibold text-[var(--brand-ink)] tabular-nums">
                  {preview.filtered}
                </div>
              </div>
            </div>

            {preview.estimate &&
              (preview.estimate.download_bytes > 0 ||
                preview.estimate.upload_bytes > 0) && (
                <div className="mt-3 flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/40 px-3 py-2 text-xs text-[var(--ink-2)]">
                  <span className="inline-flex items-center gap-1.5">
                    <Server className="h-3.5 w-3.5 text-[var(--muted)]" />
                    {t("预估单次流量消耗")}
                  </span>
                  <span className="font-semibold tabular-nums">
                    {formatBytes(
                      (preview.estimate.download_bytes || 0) +
                        (preview.estimate.upload_bytes || 0)
                    )}
                  </span>
                </div>
              )}

            {preview.filtered <= 0 && !previewStale && (
              <AlertBanner
                tone="warn"
                className="mt-3"
                title={t("当前没有符合条件的待测节点")}
              >
                {preview.valid > 0
                  ? t("有效节点已被筛选条件全部排除，请放宽关键词或协议筛选后重试。")
                  : t("请检查订阅链接是否有效、或节点配置格式是否正确后重试。")}
              </AlertBanner>
            )}

            {preview.nodes && preview.nodes.length > 0 && (
              <div className="mt-3">
                <div className="mb-1.5 text-[11px] font-medium text-[var(--muted)]">
                  {t("待测节点预览")}
                </div>
                <div className="flex flex-wrap gap-1.5">
                  {preview.nodes.slice(0, 10).map((n) => (
                    <span
                      key={n.instance_id}
                      className="inline-flex max-w-[200px] items-center gap-1.5 rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/60 px-2 py-1 text-[11px]"
                    >
                      <span className="truncate font-medium text-[var(--ink)]">
                        {n.name}
                      </span>
                      <span className="shrink-0 font-mono text-[10px] uppercase text-[var(--muted)]">
                        {n.protocol}
                      </span>
                    </span>
                  ))}
                  {preview.nodes.length > 10 && (
                    <span className="inline-flex items-center rounded-lg border border-dashed border-[var(--line-strong)] px-2 py-1 text-[11px] text-[var(--muted)] tabular-nums">
                      {t("+{0} 个更多节点", preview.nodes.length - 10)}
                    </span>
                  )}
                </div>
              </div>
            )}

            {((preview.warnings && preview.warnings.length > 0) ||
              (preview.invalid && preview.invalid.length > 0) ||
              (preview.failures && preview.failures.length > 0)) && (
              <div className="mt-3 space-y-2 rounded-xl border border-[var(--warn-line)] bg-[var(--warn-soft)]/60 p-3 text-xs">
                <div className="flex items-center gap-1.5 font-semibold text-[var(--warn)]">
                  <AlertTriangle className="h-3.5 w-3.5" />
                  {t("解析提示与忽略条目")}
                </div>
                <ul className="space-y-1 text-[11px] leading-relaxed text-[var(--ink-2)]">
                  {(preview.warnings || []).slice(0, 3).map((w, i) => (
                    <li key={`w-${i}`}>• {w}</li>
                  ))}
                  {(preview.failures || []).slice(0, 3).map((f, i) => (
                    <li key={`f-${i}`}>• {f.message || f.detail || f.code}</li>
                  ))}
                  {(preview.invalid || []).slice(0, 4).map((inv, i) => (
                    <li key={`inv-${i}`}>
                      • {inv.name ? `${inv.name}: ` : ""}
                      {inv.message}
                    </li>
                  ))}
                  {preview.invalid && preview.invalid.length > 4 && (
                    <li className="text-[var(--muted)]">
                      {t(
                        "另有 {0} 条无效条目已自动跳过。",
                        preview.invalid.length - 4
                      )}
                    </li>
                  )}
                </ul>
              </div>
            )}
          </Card>
        )}
      </div>
    </InviteChrome>
  );
}
