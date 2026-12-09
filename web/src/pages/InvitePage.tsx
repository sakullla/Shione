import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
  AlertTriangle,
  Bookmark,
  Check,
  ChevronDown,
  ChevronUp,
  Eye,
  FileText,
  FileUp,
  Filter,
  Gauge,
  Globe,
  Layers,
  Loader2,
  Lock,
  Play,
  RefreshCw,
  Send,
  Server,
  Sparkles,
  Trash2,
  X,
  Zap,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api, apiPost, ApiError } from "@/lib/api";
import {
  detectInputSummary,
  formatBytes,
  isTerminalState,
  MiB,
} from "@/lib/format";
import { allowedThreadPresets } from "@/lib/speedEffective";
import {
  buildInvitePreviewBody,
  reconcileInviteSelection,
  shouldResyncInviteOnError,
} from "@/lib/inviteSync";
import { getTelegramBridge, haptic, isMiniApp } from "@/lib/telegram";
import {
  AlertBanner,
  Badge,
  Card,
  SearchInput,
  SegmentedControl,
} from "@/components/ui";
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
  if (p.kind === "rule") return <Bookmark className="h-4 w-4" />;
  switch (p.id) {
    case "fast":
      return <Zap className="h-4 w-4" />;
    case "unlock":
      return <Sparkles className="h-4 w-4" />;
    case "speed":
      return <Gauge className="h-4 w-4" />;
    case "topology":
      return <Globe className="h-4 w-4" />;
    case "full":
      return <Layers className="h-4 w-4" />;
    default:
      return <Activity className="h-4 w-4" />;
  }
}

export function InvitePage({
  inviteId,
  unauthenticated = false,
  onRequestLogin,
}: {
  inviteId: string;
  unauthenticated?: boolean;
  onRequestLogin?: () => void;
}) {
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

  // Submission form state
  const [inputMode, setInputMode] = useState<"paste" | "file">("paste");
  const [inputText, setInputText] = useState("");
  const [fileName, setFileName] = useState("");
  const [httpKind, setHttpKind] = useState<"auto" | "share_links">("auto");
  const [dragActive, setDragActive] = useState(false);
  const fileInputRef = useRef<HTMLInputElement>(null);

  // Preset & custom item picker state
  const [selectedPresetKey, setSelectedPresetKey] = useState("");
  const [selectedItems, setSelectedItems] = useState<string[]>([]);
  const [customItemsOpen, setCustomItemsOpen] = useState(false);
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

  // Preview & submit state
  const [preview, setPreview] = useState<InvitePreviewResponse | null>(null);
  const [previewConfigKey, setPreviewConfigKey] = useState("");
  const [previewing, setPreviewing] = useState(false);
  const [previewError, setPreviewError] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const previewSeqRef = useRef(0);

  // Task progress & streaming/completed result state (submitted state)
  const [taskStatus, setTaskStatus] = useState<TaskStatus | null>(null);
  const [taskLoading, setTaskLoading] = useState(false);
  const [taskError, setTaskError] = useState<InviteErrorInfo | null>(null);
  const [result, setResult] = useState<TaskResult | null>(null);
  const [resultLoading, setResultLoading] = useState(false);
  const [resultError, setResultError] = useState("");
  const [resultReloadTick, setResultReloadTick] = useState(0);
  const taskReqSeqRef = useRef(0);
  const unmountedRef = useRef(false);
  const taskStatusRef = useRef<TaskStatus | null>(null);
  taskStatusRef.current = taskStatus;

  useEffect(() => {
    unmountedRef.current = false;
    return () => {
      unmountedRef.current = true;
      taskReqSeqRef.current += 1;
    };
  }, []);

  useEffect(() => {
    document.title = `${t("群聊受邀测速")} · ${t("汐音")}`;
  }, [lang]);

  // 1s clock ticker for countdowns and live elapsed display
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
      if (!opts?.silent) {
        setLoading(true);
        setLoadError(null);
      }
      try {
        const data = await api<InviteContext>(
          `/v1/telegram/invites/${encodeURIComponent(cleanId)}`
        );
        if (data.server_now) {
          const parsed = Date.parse(data.server_now);
          if (!Number.isNaN(parsed)) {
            serverOffsetRef.current = parsed - Date.now();
          }
        }
        expiredReloadedRef.current = false;
        setInvite(data);
        setLoadError(null);
        setReleased(false);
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
        if (!opts?.silent) {
          setLoading(false);
        }
      }
    },
    [cleanId, unauthenticated]
  );

  // Reset and load when inviteId or auth changes
  useEffect(() => {
    taskReqSeqRef.current += 1;
    setInvite(null);
    setLoadError(null);
    setReleased(false);
    setPreview(null);
    setPreviewConfigKey("");
    setPreviewError("");
    setTaskStatus(null);
    setTaskLoading(false);
    setTaskError(null);
    setResult(null);
    setResultLoading(false);
    setResultError("");
    setSelectedItems([]);
    setCustomItemsOpen(false);
    setItemSearch("");
    setDownloadThreads(0);
    setUploadThreads(0);
    if (!unauthenticated && cleanId) {
      loadInvite();
    } else {
      setLoading(false);
    }
  }, [cleanId, unauthenticated, loadInvite]);

  // Countdown calculations synced against server clock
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

  // Auto-refresh once when an active unsubmitted invite expires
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

  // Auto-poll invite context while waiting for sponsor confirmation OR sponsor watching open claim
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

  // Submitted task status + live streaming result polling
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
    let timer = 0;
    let stopped = false;
    let inFlight = false;

    const scheduleNext = () => {
      if (stopped || document.hidden) return;
      window.clearTimeout(timer);
      timer = window.setTimeout(() => {
        void poll();
      }, 1500);
    };

    const poll = async () => {
      if (stopped || document.hidden || inFlight) return;
      inFlight = true;
      window.clearTimeout(timer);
      try {
        const freshStatus = await fetchTaskAndLiveResult();
        if (stopped) return;
        if (freshStatus && isTerminalState(freshStatus.state)) {
          return;
        }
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
  }, [isTaskActive, cleanId, fetchTaskAndLiveResult]);

  // Final reconciliation TaskResult fetch when terminal (zero polling-completion race)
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

  // Input & filter derived helpers
  const inputBytes = useMemo(
    () => new TextEncoder().encode(inputText).length,
    [inputText]
  );
  const inputTooLarge = inputBytes > MAX_INPUT_BYTES;
  const inputSummary = useMemo(
    () => detectInputSummary(inputText),
    [inputText, lang]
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
    invite?.allow_pick && offeredItems.length > 0 && selectedItems.length === 0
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
          t("当前邀请所选执行节点不支持此检测项"),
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
    if (refreshingInvite) return;
    setRefreshingInvite(true);
    setPreview(null);
    setPreviewConfigKey("");
    setPreviewError("");
    try {
      const fresh = await loadInvite({ silent: true });
      if (fresh) {
        haptic("light");
        toast(t("已同步最新邀请配置。"), "ok");
      }
    } finally {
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

  const currentConfigKey = useMemo(
    () =>
      JSON.stringify({
        text: inputText.trim(),
        httpKind,
        fileName,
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

  const runPreview = useCallback(
    async (override?: {
      rawText?: string;
      fileName?: string;
      silentToast?: boolean;
    }) => {
      if (!invite || !cleanId) return null;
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
      if (
        invite.allow_pick &&
        offeredItems.length > 0 &&
        selectedItems.length === 0
      ) {
        setPreviewError(t("请至少选择 1 个检测项。"));
        return null;
      }

      const seq = ++previewSeqRef.current;
      setPreviewing(true);
      setPreviewError("");

      const summary = detectInputSummary(raw);
      const kind = summary.isHTTPURL
        ? httpKind === "share_links"
          ? "share_links"
          : "subscription_url"
        : "auto";
      const reqConfigKey = JSON.stringify({
        text: raw,
        httpKind,
        fileName: fname,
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
          hasDownloadItem,
          downloadThreads,
          hasUploadItem,
          uploadThreads,
        });
        const res = await apiPost<InvitePreviewResponse>(
          `/v1/telegram/invites/${encodeURIComponent(cleanId)}/preview`,
          body
        );
        if (seq !== previewSeqRef.current) return null;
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
        if (seq !== previewSeqRef.current) return null;
        haptic("error");
        if (
          err instanceof ApiError &&
          FATAL_INVITE_ERROR_CODES.has(err.code || "")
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
        if (
          err instanceof ApiError &&
          shouldResyncInviteOnError(err.status, err.code)
        ) {
          setPreview(null);
          setPreviewConfigKey("");
          void loadInvite({ silent: true });
        }
        setPreviewError(
          err instanceof Error ? err.message : t("预览失败，请检查输入。")
        );
        return null;
      } finally {
        if (seq === previewSeqRef.current) {
          setPreviewing(false);
        }
      }
    },
    [
      invite,
      cleanId,
      inputText,
      fileName,
      httpKind,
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

  // Auto-debounced preview for pasted non-URL configs & filter/preset changes
  const canSubmitForm = Boolean(
    invite &&
      !released &&
      invite.can_submit &&
      (invite.state === "open" || invite.state === "claimed")
  );

  useEffect(() => {
    if (!canSubmitForm) return;
    if (previewError) return;
    const trimmed = inputText.trim();
    if (!trimmed || inputTooLarge) return;
    if (preview && previewConfigKey === currentConfigKey) return;
    // Avoid firing premature fetches while typing an incomplete HTTP URL
    if (inputSummary.isHTTPURL && !preview) return;
    if (trimmed.length < 12) return;

    const timer = window.setTimeout(() => {
      runPreview({ silentToast: true });
    }, 850);
    return () => window.clearTimeout(timer);
  }, [
    canSubmitForm,
    previewError,
    inputText,
    inputTooLarge,
    inputSummary.isHTTPURL,
    preview,
    previewConfigKey,
    currentConfigKey,
    runPreview,
  ]);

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
      haptic("light");
      if (content.trim()) {
        runPreview({
          rawText: content,
          fileName: file.name,
          silentToast: true,
        });
      }
    };
    reader.readAsText(file);
  }

  function clearInput() {
    setInputText("");
    setFileName("");
    setPreview(null);
    setPreviewConfigKey("");
    setPreviewError("");
    if (fileInputRef.current) fileInputRef.current.value = "";
  }

  async function handleSubmit() {
    if (!invite || !cleanId || submitting) return;
    if (!inputText.trim()) {
      setPreviewError(t("请先粘贴订阅链接、节点文本或拖入配置文件。"));
      return;
    }
    if (inputTooLarge) {
      setPreviewError(t("输入内容超过 16 MiB 上限，请精简后再试。"));
      return;
    }
    if (!preview || previewStale) {
      await runPreview();
      return;
    }
    if (preview.filtered <= 0) {
      haptic("warning");
      setPreviewError(t("未解析出可用节点，请检查输入内容或筛选条件。"));
      return;
    }

    setSubmitting(true);
    setPreviewError("");
    try {
      const res = await apiPost<InviteSubmitResponse>(
        `/v1/telegram/invites/${encodeURIComponent(cleanId)}/submit`,
        {
          draft_id: preview.draft_id,
          revision: preview.revision,
        }
      );
      haptic("success");
      setInvite((prev) =>
        prev
          ? {
              ...prev,
              state: res.state,
              can_submit: false,
              task_id: res.task_id || prev.task_id,
              draft_id: res.draft_id || prev.draft_id,
              draft_nodes: res.draft_nodes ?? prev.draft_nodes,
            }
          : prev
      );
      if (res.status) {
        setTaskStatus(res.status);
      }
      if (res.state === "pending_confirm") {
        toast(t("已提交给发起人确认。"), "ok");
      } else {
        toast(t("测试任务已启动。"), "ok");
      }
    } catch (err) {
      haptic("error");
      if (
        err instanceof ApiError &&
        FATAL_INVITE_ERROR_CODES.has(err.code || "")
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
      } else if (
        err instanceof ApiError &&
        shouldResyncInviteOnError(err.status, err.code)
      ) {
        setPreviewError(err.message);
        setPreview(null);
        setPreviewConfigKey("");
        void loadInvite({ silent: true });
      } else {
        setPreviewError(
          err instanceof Error ? err.message : t("提交失败，请重试。")
        );
      }
    } finally {
      setSubmitting(false);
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
    if (!invite || !cleanId || releasing) return;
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
    setReleasing(true);
    try {
      await apiPost(
        `/v1/telegram/invites/${encodeURIComponent(cleanId)}/release`,
        {}
      );
      haptic("light");
      setReleased(true);
      toast(t("已放弃本次邀请。"), "ok");
    } catch (err) {
      haptic("error");
      toast(
        err instanceof Error ? err.message : t("操作失败，请稍后重试。"),
        "error"
      );
    } finally {
      setReleasing(false);
    }
  }

  // ---------------------------------------------------------------------------
  // States 1–7: Delegated to InviteStates
  // ---------------------------------------------------------------------------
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

  // ---------------------------------------------------------------------------
  // State 8: Submitted -> Adaptive Wide Report View (max-w-5xl)
  // ---------------------------------------------------------------------------
  if (invite.state === "submitted") {
    return (
      <InviteChrome wide>
        <div className="space-y-4">
          <InviteContextHero
            invite={invite}
            inviteRemainingMs={inviteRemainingMs}
            claimRemainingMs={claimRemainingMs}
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
            onRetryTask={fetchTaskAndLiveResult}
            onRetryResult={() => setResultReloadTick((n) => n + 1)}
            onCloseToGroup={closeToGroup}
          />
        </div>
      </InviteChrome>
    );
  }

  // ---------------------------------------------------------------------------
  // State 9: Active Guest Submission Form (max-w-2xl)
  // ---------------------------------------------------------------------------
  const primaryDisabled =
    submitting ||
    releasing ||
    previewing ||
    !inputText.trim() ||
    inputTooLarge ||
    customSelectionEmpty ||
    (Boolean(preview) && !previewStale && preview!.filtered <= 0);

  const primaryLabel = submitting
    ? t("正在提交…")
    : previewing
      ? t("正在解析预览…")
      : !preview || previewStale
        ? t("解析并预览节点")
        : preview.filtered <= 0
          ? t("暂无可用节点")
          : invite.require_confirm
            ? t("提交给发起人确认（{0}）", preview.filtered)
            : t("开始测试（{0} 个节点）", preview.filtered);

  const bottomActionBar = (
    <div className="flex items-center gap-2">
      <button
        type="button"
        disabled={submitting || releasing}
        onClick={handleRelease}
        className="btn-secondary inline-flex shrink-0 items-center gap-1.5 rounded-lg px-3 py-2 text-xs font-medium text-[var(--muted)] hover:text-[var(--bad)]"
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
        disabled={primaryDisabled}
        onClick={handleSubmit}
        className="btn-primary flex min-w-0 flex-1 items-center justify-center gap-2 rounded-lg px-4 py-2 text-sm font-semibold"
      >
        {submitting || previewing ? (
          <Loader2 className="h-4 w-4 animate-spin" />
        ) : !preview || previewStale ? (
          <Eye className="h-4 w-4" />
        ) : invite.require_confirm ? (
          <Send className="h-4 w-4" />
        ) : (
          <Play className="h-4 w-4" />
        )}
        <span className="truncate">{primaryLabel}</span>
      </button>
    </div>
  );

  return (
    <InviteChrome footer={bottomActionBar}>
      <div className="space-y-4">
        <InviteContextHero
          invite={invite}
          inviteRemainingMs={inviteRemainingMs}
          claimRemainingMs={claimRemainingMs}
        />

        {/* Preset Picker + Categorized Custom Item Selection (allow_pick=true) vs Locked Item Badges */}
        {invite.allow_pick ? (
          <Card
            title={t("选择测试方案与检测项")}
            subtitle={t(
              "发起人已开放自选，可一键套用快捷方案，或在下方自由勾选单项检测项与测速线程。"
            )}
            actions={
              <div className="flex flex-wrap items-center gap-1.5">
                {selectedItems.length > 0 && (
                  <Badge tone="neutral">
                    {t("已选 {0} 项", selectedItems.length)}
                  </Badge>
                )}
                <Badge tone="brand">
                  {selectedPresetKey ? t("允许自选") : t("自定义检测项")}
                </Badge>
              </div>
            }
          >
            {invite.available_presets && invite.available_presets.length > 0 && (
              <div className="grid grid-cols-1 gap-2 min-[380px]:grid-cols-2">
                {invite.available_presets.map((p) => {
                  const key = `${p.kind}:${p.id}`;
                  const active =
                    Boolean(selectedPresetKey) && selectedPresetKey === key;
                  return (
                    <button
                      key={key}
                      type="button"
                      onClick={() => selectInvitePreset(p)}
                      className={`flex items-start gap-2.5 rounded-xl border p-3 text-left transition-all ${
                        active
                          ? "border-[var(--brand)] bg-[var(--brand-soft)] shadow-[var(--shadow-xs)]"
                          : "border-[var(--line)] bg-[var(--surface)] hover:border-[var(--line-strong)] hover:bg-[var(--surface-2)]/40"
                      }`}
                    >
                      <div
                        className={`mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-lg ${
                          active
                            ? "bg-[var(--brand)] text-[var(--brand-on)]"
                            : "bg-[var(--surface-2)] text-[var(--muted)]"
                        }`}
                      >
                        {presetIcon(p)}
                      </div>
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center justify-between gap-2">
                          <span className="truncate text-xs font-semibold text-[var(--ink)]">
                            {p.name}
                          </span>
                          {active && (
                            <Check className="h-3.5 w-3.5 shrink-0 text-[var(--brand-ink)]" />
                          )}
                        </div>
                        {p.description ? (
                          <p className="mt-0.5 line-clamp-2 text-[11px] leading-relaxed text-[var(--muted)]">
                            {p.description}
                          </p>
                        ) : (
                          <div className="mt-1 flex items-center gap-1.5 text-[11px] text-[var(--muted)]">
                            {p.kind === "rule" && (
                              <Badge tone="neutral">{t("空间规则")}</Badge>
                            )}
                            {p.items && p.items.length > 0 && (
                              <span>{t("{0} 项检测", p.items.length)}</span>
                            )}
                          </div>
                        )}
                      </div>
                    </button>
                  );
                })}
              </div>
            )}

            {/* Categorized Custom Item Picker */}
            {offeredItems.length > 0 && (
              <div className="mt-3.5 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/35">
                <button
                  type="button"
                  aria-expanded={customItemsOpen}
                  onClick={() => setCustomItemsOpen((v) => !v)}
                  className="flex w-full items-center justify-between gap-2 px-3.5 py-2.5 text-left text-xs font-semibold text-[var(--ink)] hover:bg-[var(--surface-2)]/60"
                >
                  <span className="inline-flex items-center gap-2">
                    <Sparkles className="h-3.5 w-3.5 text-[var(--brand-ink)]" />
                    <span>{t("自定义检测项")}</span>
                    <Badge tone={selectedItems.length > 0 ? "info" : "warn"}>
                      {t(
                        "已选 {0} / {1}",
                        selectedItems.length,
                        offeredItems.filter((it) => it.enabled).length
                      )}
                    </Badge>
                  </span>
                  {customItemsOpen ? (
                    <ChevronUp className="h-4 w-4 text-[var(--muted)]" />
                  ) : (
                    <ChevronDown className="h-4 w-4 text-[var(--muted)]" />
                  )}
                </button>

                {customItemsOpen && (
                  <div className="space-y-3.5 border-t border-[var(--line)] p-3.5">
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
                                <span className="tabular-nums font-normal">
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
                                    t("当前邀请所选执行节点不支持此检测项")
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
              </div>
            )}

            {/* Thread quick-picks when download or upload bandwidth item is selected */}
            {(hasDownloadItem || hasUploadItem) && (
              <div className="mt-3.5 rounded-xl border border-[var(--brand-line)] bg-[var(--brand-soft)]/35 p-3 space-y-2.5 text-xs">
                <div className="flex items-center gap-1.5 font-semibold text-[var(--brand-ink)]">
                  <Gauge className="h-3.5 w-3.5" />
                  <span>{t("带宽测速线程设置")}</span>
                </div>
                <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                  {hasDownloadItem && (
                    <div className="space-y-1.5">
                      <div className="flex items-center justify-between text-[11px] text-[var(--ink-2)]">
                        <span>{t("下载线程数")}</span>
                        {invite.speed?.max_download_threads ? (
                          <span className="text-[var(--muted)] tabular-nums">
                            {t("上限 {0} 线程", invite.speed.max_download_threads)}
                          </span>
                        ) : null}
                      </div>
                      <div className="flex flex-wrap gap-1.5">
                        <button
                          type="button"
                          onClick={() => {
                            setDownloadThreads(0);
                            setPreviewError("");
                          }}
                          className={`rounded-lg border px-2.5 py-1 text-[11px] font-medium tabular-nums ${
                            downloadThreads === 0
                              ? "border-[var(--brand)] bg-[var(--brand)] text-[var(--brand-on)]"
                              : "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)]"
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
                            }}
                            className={`rounded-lg border px-2.5 py-1 text-[11px] font-medium tabular-nums ${
                              downloadThreads === n
                                ? "border-[var(--brand)] bg-[var(--brand)] text-[var(--brand-on)]"
                                : "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)]"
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
                        <span>{t("上传线程数")}</span>
                        {invite.speed?.max_upload_threads ? (
                          <span className="text-[var(--muted)] tabular-nums">
                            {t("上限 {0} 线程", invite.speed.max_upload_threads)}
                          </span>
                        ) : null}
                      </div>
                      <div className="flex flex-wrap gap-1.5">
                        <button
                          type="button"
                          onClick={() => {
                            setUploadThreads(0);
                            setPreviewError("");
                          }}
                          className={`rounded-lg border px-2.5 py-1 text-[11px] font-medium tabular-nums ${
                            uploadThreads === 0
                              ? "border-[var(--brand)] bg-[var(--brand)] text-[var(--brand-on)]"
                              : "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)]"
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
                            }}
                            className={`rounded-lg border px-2.5 py-1 text-[11px] font-medium tabular-nums ${
                              uploadThreads === n
                                ? "border-[var(--brand)] bg-[var(--brand)] text-[var(--brand-on)]"
                                : "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)]"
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
          </Card>
        ) : (
          <div className="card-surface space-y-3 rounded-xl px-4 py-3.5 sm:px-5">
            <div className="flex flex-wrap items-center justify-between gap-2.5">
              <div className="flex min-w-0 items-center gap-2.5">
                <div className="flex h-8 w-8 shrink-0 items-center justify-center rounded-lg bg-[var(--brand-soft)] text-[var(--brand-ink)]">
                  {presetIcon(invite.preset)}
                </div>
                <div className="min-w-0">
                  <div className="text-[11px] text-[var(--muted)]">
                    {t("测试方案")}
                  </div>
                  <div className="truncate text-sm font-semibold text-[var(--ink)]">
                    {invite.preset?.name || t("默认方案")}
                  </div>
                </div>
              </div>
              <div className="flex flex-wrap items-center gap-1.5">
                {((invite.items && invite.items.length > 0) ||
                  (invite.preset?.items && invite.preset.items.length > 0)) && (
                  <Badge tone="neutral">
                    {t(
                      "{0} 项检测",
                      (invite.items && invite.items.length > 0
                        ? invite.items
                        : invite.preset?.items || []
                      ).length
                    )}
                  </Badge>
                )}
                <Badge tone="neutral">
                  <Lock className="h-3 w-3" />
                  {t("发起人已锁定检测项")}
                </Badge>
              </div>
            </div>
            {(() => {
              const lockedItems =
                invite.items && invite.items.length > 0
                  ? invite.items
                  : invite.preset?.items || [];
              if (lockedItems.length === 0) return null;
              return (
                <div className="flex flex-wrap gap-1.5 border-t border-[var(--line)] pt-2.5">
                  {lockedItems.map((id) => (
                    <Badge key={id} tone="neutral">
                      {offeredLabelMap.get(id) || id}
                    </Badge>
                  ))}
                </div>
              );
            })()}
          </div>
        )}

        {/* Segmented Paste / File Upload Card */}
        <Card
          title={t("提交待测节点")}
          subtitle={t(
            "支持订阅链接、节点分享链接、Base64 或 Clash / Mihomo YAML 配置文件。"
          )}
          actions={
            inputText.trim() ? (
              <button
                type="button"
                onClick={clearInput}
                className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs text-[var(--muted)] hover:text-[var(--bad)]"
              >
                <Trash2 className="h-3.5 w-3.5" />
                {t("清空")}
              </button>
            ) : undefined
          }
        >
          <SegmentedControl<"paste" | "file">
            ariaLabel={t("节点输入方式")}
            fullWidth
            size="sm"
            className="mb-3"
            value={inputMode}
            onChange={setInputMode}
            options={[
              {
                value: "paste",
                label: t("粘贴内容"),
                icon: <FileText className="h-3.5 w-3.5" />,
              },
              {
                value: "file",
                label: t("上传文件"),
                icon: <FileUp className="h-3.5 w-3.5" />,
              },
            ]}
          />

          <input
            ref={fileInputRef}
            type="file"
            accept=".yaml,.yml,.txt,.conf,.sub,text/plain"
            className="hidden"
            onChange={(e) => {
              const f = e.target.files?.[0];
              if (f) handleFile(f);
            }}
          />

          {inputMode === "paste" ? (
            <div className="space-y-2.5">
              <textarea
                rows={5}
                value={inputText}
                onChange={(e) => {
                  setInputText(e.target.value);
                  setFileName("");
                  setPreviewError("");
                }}
                spellCheck={false}
                placeholder={t(
                  "粘贴订阅链接、节点分享链接（ss / vmess / vless / trojan / hy2）、Base64 或 Clash YAML…"
                )}
                className="field-input min-h-[120px] resize-y font-mono text-xs leading-relaxed"
              />

              {inputSummary.isHTTPURL && (
                <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/55 px-3 py-2 text-xs">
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
            </div>
          ) : (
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
              className={`rounded-xl border border-dashed p-6 text-center transition-colors ${
                dragActive
                  ? "border-[var(--brand)] bg-[var(--brand-soft)]"
                  : "border-[var(--line-strong)] bg-[var(--surface-2)]/40 hover:border-[var(--brand-line)]"
              }`}
            >
              <div className="mx-auto mb-2.5 flex h-10 w-10 items-center justify-center rounded-xl border border-[var(--line)] bg-[var(--surface)] text-[var(--brand-ink)]">
                <FileUp className="h-5 w-5" />
              </div>
              {fileName ? (
                <div className="space-y-1.5">
                  <div className="text-xs font-semibold text-[var(--ink)]">
                    {fileName}
                  </div>
                  <div className="text-[11px] text-[var(--muted)] tabular-nums">
                    {formatBytes(inputBytes)}
                    {inputSummary.kindLabel
                      ? ` · ${inputSummary.kindLabel}`
                      : ""}
                  </div>
                  <div className="pt-1">
                    <button
                      type="button"
                      onClick={() => fileInputRef.current?.click()}
                      className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-medium"
                    >
                      {t("更换文件")}
                    </button>
                  </div>
                </div>
              ) : (
                <div className="space-y-2">
                  <div className="text-xs font-medium text-[var(--ink)]">
                    {t("拖放配置文件到此处，或点击选择本地文件")}
                  </div>
                  <p className="text-[11px] text-[var(--muted)]">
                    {t("支持 .yaml / .yml / .txt / .conf，最大 16 MiB")}
                  </p>
                  <button
                    type="button"
                    onClick={() => fileInputRef.current?.click()}
                    className="btn-secondary mt-1 inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-medium"
                  >
                    <FileUp className="h-3.5 w-3.5" />
                    {t("选择文件")}
                  </button>
                </div>
              )}
            </div>
          )}

          {/* Live format detection & size feedback */}
          {inputText.trim() && (
            <div className="mt-2.5 flex flex-wrap items-center justify-between gap-2 text-xs">
              <div className="flex flex-wrap items-center gap-1.5">
                {inputSummary.kindLabel && (
                  <Badge tone="brand">{inputSummary.kindLabel}</Badge>
                )}
                {inputSummary.approxCount > 0 && (
                  <Badge tone="neutral">
                    {t("约 {0} 条", inputSummary.approxCount)}
                  </Badge>
                )}
                <span className="text-[11px] text-[var(--muted)] tabular-nums">
                  {formatBytes(inputBytes)}
                </span>
              </div>
              <button
                type="button"
                disabled={previewing || inputTooLarge}
                onClick={() => runPreview()}
                className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-medium"
              >
                {previewing ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <Eye className="h-3.5 w-3.5" />
                )}
                {t("解析预览")}
              </button>
            </div>
          )}

          {inputTooLarge && (
            <AlertBanner tone="bad" className="mt-3">
              {t(
                "输入内容已超过 16 MiB 上限（当前 {0}），请精简后再试。",
                formatBytes(inputBytes)
              )}
            </AlertBanner>
          )}
        </Card>

        {/* Collapsible Quick Filter */}
        <section className="card-surface overflow-hidden rounded-xl">
          {invite.filter_locked ? (
            <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3 text-xs sm:px-5">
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
                className="flex w-full items-center justify-between gap-3 px-4 py-3 text-left transition-colors hover:bg-[var(--surface-2)]/50 sm:px-5"
              >
                <div className="flex items-center gap-2">
                  <Filter className="h-4 w-4 text-[var(--brand-ink)]" />
                  <span className="text-xs font-semibold text-[var(--ink)]">
                    {t("节点筛选（可选）")}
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
                <div className="space-y-3 border-t border-[var(--line)] px-4 py-3.5 sm:px-5">
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    <div className="space-y-1">
                      <label
                        htmlFor="invite-filter-include"
                        className="block text-[11px] font-medium text-[var(--ink-2)]"
                      >
                        {t("包含关键词（逗号分隔）")}
                      </label>
                      <input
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
                            className={`rounded-full border px-2.5 py-1 font-mono text-[11px] font-medium uppercase transition-colors ${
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
        </section>

        {/* Preview Error & Diagnostics Card */}
        {previewError && (
          <AlertBanner
            tone="bad"
            title={t("无法完成解析或提交")}
            actions={
              <button
                type="button"
                disabled={refreshingInvite}
                onClick={refreshInviteConfig}
                className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium"
              >
                {refreshingInvite ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <RefreshCw className="h-3.5 w-3.5" />
                )}
                {t("刷新邀请配置")}
              </button>
            }
          >
            <p>{previewError}</p>
            <p className="mt-1 text-[11px] text-[var(--muted)]">
              {t(
                "本次邀请名额尚未消耗，若发起人调整了锁定状态或执行节点，已自动同步最新配置，确认后即可重新预览。"
              )}
            </p>
          </AlertBanner>
        )}

        {preview && (
          <Card
            title={t("解析预览与诊断")}
            actions={
              <div className="flex flex-wrap items-center gap-1.5">
                {previewStale && (
                  <Badge tone="warn">{t("内容已变动，需重新预览")}</Badge>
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

            {preview.filtered <= 0 && (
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
