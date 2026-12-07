import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import { PagedList } from "@/components/PagedList";
import { SpeedChart } from "@/components/SpeedChart";
import { ReportThemePicker } from "@/components/ReportThemePicker";
import { PngLightbox } from "@/components/PngLightbox";
import {
  computeColumnPeaks,
  isDownloadMeasurement,
  isUploadMeasurement,
  MetricCellView,
} from "@/components/NodeMetricBadges";
import {
  Activity,
  AlertCircle,
  AlertTriangle,
  Bookmark,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  ChevronUp,
  Clock,
  Copy,
  Download,
  ExternalLink,
  Eye,
  FileSpreadsheet,
  FileText,
  FileUp,
  Filter,
  Gauge,
  Globe,
  Hourglass,
  Image as ImageIcon,
  Layers,
  Link2Off,
  Loader2,
  Lock,
  LogIn,
  Maximize2,
  Moon,
  Play,
  RefreshCw,
  Search,
  SearchX,
  Send,
  Server,
  ShieldAlert,
  ShieldCheck,
  ShieldOff,
  Sparkles,
  Sun,
  Table as TableIcon,
  Trash2,
  UserCheck,
  Users,
  UserX,
  X,
  XCircle,
  Zap,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api, apiPost, ApiError } from "@/lib/api";
import {
  buildCSV,
  buildTextSummary,
  copyText,
  detectInputSummary,
  downloadTextFile,
  failureOwnerLabel,
  formatBytes,
  formatDateTime,
  formatElapsed,
  formatIPType,
  formatMetricCell,
  isTerminalState,
  MiB,
  readableReason,
  statusLabel,
  statusTone,
  type Tone,
} from "@/lib/format";
import { allowedThreadPresets } from "@/lib/speedEffective";
import {
  buildInvitePreviewBody,
  reconcileInviteSelection,
  shouldResyncInviteOnError,
} from "@/lib/inviteSync";
import { navigateTo } from "@/lib/router";
import { getTelegramBridge, haptic, isMiniApp } from "@/lib/telegram";
import {
  AlertBanner,
  Badge,
  Card,
  EmptyState,
  Select,
  Skeleton,
} from "@/components/ui";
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
const DEFAULT_REPORT_PAGE_SIZE = 25;

const FATAL_INVITE_ERROR_CODES = new Set([
  "expired",
  "canceled",
  "used",
  "claimed_by_other",
  "not_group_member",
  "group_disabled",
  "wrong_recipient",
  "sponsor_changed",
  "not_found",
  "forbidden",
  "telegram_unlinked",
]);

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

const PNG_SORT_OPTIONS = [
  { value: "", label: "默认顺序（保持原序）" },
  { value: "latency_asc", label: "延迟从低到高" },
  { value: "download_desc", label: "下载速度从高到低" },
  { value: "upload_desc", label: "上传速度从高到低" },
  { value: "unlocks_desc", label: "解锁数量从多到少" },
  { value: "name", label: "节点名称排序" },
];

function parseCommaList(raw: string): string[] {
  return raw
    .split(/[,，\n]/)
    .map((s) => s.trim())
    .filter(Boolean);
}

function formatCountdown(ms: number): string {
  const clamped = Math.max(0, Math.ceil(ms / 1000));
  const min = Math.floor(clamped / 60);
  const sec = clamped % 60;
  return `${String(min).padStart(2, "0")}:${String(sec).padStart(2, "0")}`;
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

interface InviteErrorInfo {
  code: string;
  message: string;
  claimExpiresAt?: string;
}

function describeInviteError(err: InviteErrorInfo): {
  icon: React.ReactNode;
  tone: Tone;
  title: string;
  description: string;
  retryable: boolean;
} {
  switch (err.code) {
    case "expired":
      return {
        icon: <Clock className="h-6 w-6" />,
        tone: "warn",
        title: t("测试邀请已过期"),
        description:
          err.message ||
          t("群聊邀请默认有效 15 分钟，请联系发起人在群内重新发起。"),
        retryable: false,
      };
    case "canceled":
      return {
        icon: <XCircle className="h-6 w-6" />,
        tone: "neutral",
        title: t("测试邀请已取消"),
        description:
          err.message || t("发起人已取消此次邀请，如需测试请在群内重新发起。"),
        retryable: false,
      };
    case "used":
      return {
        icon: <CheckCircle2 className="h-6 w-6" />,
        tone: "info",
        title: t("测试邀请已使用"),
        description:
          err.message || t("单次邀请名额已完成提交，无法重复使用。"),
        retryable: false,
      };
    case "claimed_by_other":
      return {
        icon: <Users className="h-6 w-6" />,
        tone: "warn",
        title: t("开放邀请 · 他人填写中"),
        description:
          err.message ||
          t("当前开放邀请名额已被其他群成员临时锁定，若对方放弃或租约到期将自动释放。"),
        retryable: true,
      };
    case "wrong_recipient":
      return {
        icon: <Lock className="h-6 w-6" />,
        tone: "bad",
        title: t("此邀请已定向发给其他群成员"),
        description:
          err.message ||
          t("该邀请已绑定给其他群成员，当前 Telegram 身份无法使用。"),
        retryable: false,
      };
    case "not_group_member":
      return {
        icon: <ShieldAlert className="h-6 w-6" />,
        tone: "bad",
        title: t("仅当前群成员可参与此邀请"),
        description:
          err.message ||
          t("系统未能核实您当前处于该 Telegram 群组中，无法继续访问。"),
        retryable: true,
      };
    case "group_disabled":
      return {
        icon: <ShieldOff className="h-6 w-6" />,
        tone: "bad",
        title: t("本群暂未开通测试"),
        description:
          err.message ||
          t("该群策略已停用或发起人权限已变更，请联系管理员检查群配置。"),
        retryable: true,
      };
    case "sponsor_changed":
      return {
        icon: <UserX className="h-6 w-6" />,
        tone: "bad",
        title: t("发起人身份已变更"),
        description:
          err.message || t("发起人的账号绑定已变更，本次邀请已失效。"),
        retryable: false,
      };
    case "telegram_unlinked":
      return {
        icon: <Link2Off className="h-6 w-6" />,
        tone: "warn",
        title: t("当前账号尚未绑定 Telegram"),
        description:
          err.message ||
          t("请先在个人设置中绑定 Telegram 账号，或直接在 Telegram 群聊卡片中打开 Mini App。"),
        retryable: false,
      };
    case "not_found":
      return {
        icon: <SearchX className="h-6 w-6" />,
        tone: "neutral",
        title: t("邀请不存在或已失效"),
        description:
          err.message ||
          t("请确认邀请链接完整，或返回 Telegram 群聊重新打开最新邀请卡片。"),
        retryable: false,
      };
    case "forbidden":
      return {
        icon: <ShieldAlert className="h-6 w-6" />,
        tone: "bad",
        title: t("无权访问此邀请"),
        description:
          err.message || t("仅本次邀请的发起人与受邀人可查看或操作此页面。"),
        retryable: false,
      };
    default:
      return {
        icon: <AlertCircle className="h-6 w-6" />,
        tone: "bad",
        title: t("无法加载邀请信息"),
        description:
          err.message || t("请检查网络连接后重试，或从 Telegram 群聊重新打开。"),
        retryable: true,
      };
  }
}

function InviteChrome({
  children,
  footer,
}: {
  children: React.ReactNode;
  footer?: React.ReactNode;
}) {
  const { theme, toggleTheme, lang, toggleLang } = useApp();
  const mini = isMiniApp();

  function closeMini() {
    haptic("light");
    getTelegramBridge()?.close?.();
  }

  return (
    <div className="relative flex min-h-screen flex-col bg-[var(--bg)] text-[var(--ink)]">
      {/* Subtle light-precision tidal backdrop */}
      <div
        aria-hidden="true"
        className="pointer-events-none fixed inset-x-0 top-0 h-64 opacity-70"
        style={{
          background:
            "radial-gradient(ellipse 75% 55% at 50% -10%, var(--brand-soft), transparent 72%)",
        }}
      />

      <header className="sticky top-0 z-30 border-b border-[var(--line)] bg-[var(--surface)]/85 backdrop-blur-md">
        <div className="mx-auto flex h-13 max-w-2xl items-center justify-between gap-3 px-4">
          <div className="flex min-w-0 items-center gap-2.5">
            <img
              src="/assets/mark.svg"
              alt=""
              width={28}
              height={28}
              className="h-7 w-7 shrink-0 rounded-lg"
            />
            <div className="min-w-0">
              <div className="truncate text-sm font-bold tracking-tight text-[var(--ink)]">
                Shione
              </div>
              <div className="truncate text-[11px] leading-tight text-[var(--muted)]">
                {t("群聊受邀测速")}
              </div>
            </div>
          </div>

          <div className="flex shrink-0 items-center gap-1">
            <button
              type="button"
              onClick={toggleLang}
              className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2 py-1.5 text-xs font-medium"
            >
              <Globe className="h-3.5 w-3.5" />
              {lang === "en" ? "中文" : "EN"}
            </button>
            <button
              type="button"
              onClick={toggleTheme}
              aria-label={theme === "dark" ? t("切换到浅色") : t("切换到深色")}
              className="btn-ghost rounded-lg p-1.5"
            >
              {theme === "dark" ? (
                <Sun className="h-4 w-4" />
              ) : (
                <Moon className="h-4 w-4" />
              )}
            </button>
            {mini && (
              <button
                type="button"
                onClick={closeMini}
                aria-label={t("返回群聊")}
                className="btn-ghost rounded-lg p-1.5"
              >
                <X className="h-4 w-4" />
              </button>
            )}
          </div>
        </div>
      </header>

      <main
        className={`relative z-10 mx-auto w-full max-w-2xl flex-1 px-4 pt-4 ${
          footer
            ? "pb-[calc(5.75rem+env(safe-area-inset-bottom))]"
            : "pb-[calc(2rem+env(safe-area-inset-bottom))]"
        }`}
      >
        {children}
      </main>

      {footer && (
        <div className="fixed inset-x-0 bottom-0 z-30 border-t border-[var(--line)] bg-[var(--surface)]/92 backdrop-blur-md pb-[env(safe-area-inset-bottom)]">
          <div className="mx-auto max-w-2xl px-4 py-3">{footer}</div>
        </div>
      )}
    </div>
  );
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
  const { account, theme, lang, openLaunchInWorkspace } = useApp();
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

  // Task progress & completed result state (submitted state)
  const [taskStatus, setTaskStatus] = useState<TaskStatus | null>(null);
  const [taskLoading, setTaskLoading] = useState(false);
  const [taskError, setTaskError] = useState<InviteErrorInfo | null>(null);
  const [result, setResult] = useState<TaskResult | null>(null);
  const [resultLoading, setResultLoading] = useState(false);
  const [resultError, setResultError] = useState("");
  const [resultReloadTick, setResultReloadTick] = useState(0);

  // Result presentation state
  const [resultTab, setResultTab] = useState<"png" | "table">("png");
  const [pngTheme, setPngTheme] = useState<string>(theme);
  const [pngSortBy, setPngSortBy] = useState<string>("");
  const [pngPage, setPngPage] = useState<number>(1);
  const [pngImgLoading, setPngImgLoading] = useState<boolean>(true);
  const [pngImgError, setPngImgError] = useState<boolean>(false);
  const [copyingPng, setCopyingPng] = useState(false);
  const [lightboxOpen, setLightboxOpen] = useState(false);
  const [tableSearch, setTableSearch] = useState("");
  const [tableRowFilter, setTableRowFilter] = useState<
    "all" | "healthy" | "issues"
  >("all");
  const [activeBackendTab, setActiveBackendTab] = useState("");
  const [drawerNodeId, setDrawerNodeId] = useState<string | null>(null);

  // Single-node drawer Escape key & scroll lock
  useEffect(() => {
    if (!drawerNodeId) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented) return;
      if (e.key === "Escape") {
        e.preventDefault();
        setDrawerNodeId(null);
      }
    };
    const prevOverflow = document.body.style.overflow;
    window.addEventListener("keydown", onKey);
    document.body.style.overflow = "hidden";
    return () => {
      window.removeEventListener("keydown", onKey);
      document.body.style.overflow = prevOverflow;
    };
  }, [drawerNodeId]);

  useEffect(() => {
    document.title = `${t("群聊受邀测速")} · ${t("汐音")}`;
  }, [lang]);

  useEffect(() => {
    setPngTheme(theme);
  }, [theme]);

  // 1s clock ticker for countdowns and elapsed display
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
      if (unauthenticated || !cleanId) return;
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
    setInvite(null);
    setLoadError(null);
    setReleased(false);
    setPreview(null);
    setPreviewConfigKey("");
    setPreviewError("");
    setTaskStatus(null);
    setTaskError(null);
    setResult(null);
    setResultError("");
    setPngPage(1);
    setActiveBackendTab("");
    setDrawerNodeId(null);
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

    const poll = async () => {
      if (stopped || document.hidden) return;
      await loadInvite({ silent: true });
      if (!stopped) {
        timer = window.setTimeout(poll, 3000);
      }
    };

    timer = window.setTimeout(poll, 3000);
    const onVis = () => {
      if (!document.hidden && !stopped) {
        window.clearTimeout(timer);
        poll();
      }
    };
    document.addEventListener("visibilitychange", onVis);
    return () => {
      stopped = true;
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", onVis);
    };
  }, [shouldPollInviteState, loadInvite]);

  // Submitted task status loading & decoupled polling
  const isSubmitted = Boolean(invite && invite.state === "submitted");
  const isTaskTerminal = Boolean(
    taskStatus && isTerminalState(taskStatus.state)
  );
  const isTaskActive = Boolean(isSubmitted && !isTaskTerminal && !taskError);

  const fetchTaskStatus = useCallback(async () => {
    if (!cleanId) return;
    try {
      const fresh = await api<TaskStatus>(
        `/v1/telegram/invites/${encodeURIComponent(cleanId)}/task`
      );
      setTaskStatus(fresh);
      setTaskError(null);
    } catch (err) {
      if (err instanceof ApiError) {
        setTaskError({
          code: err.code || (err.status === 404 ? "not_found" : "error"),
          message: err.message,
        });
      }
    }
  }, [cleanId]);

  useEffect(() => {
    if (!isSubmitted || !cleanId) return;
    if (taskStatus && taskStatus.task_id === invite?.task_id) return;
    let cancelled = false;
    setTaskLoading(true);
    setTaskError(null);
    api<TaskStatus>(`/v1/telegram/invites/${encodeURIComponent(cleanId)}/task`)
      .then((st) => {
        if (cancelled) return;
        setTaskStatus(st);
        setTaskError(null);
      })
      .catch((err) => {
        if (cancelled) return;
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
        if (!cancelled) setTaskLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [isSubmitted, cleanId, invite?.task_id, taskStatus]);

  useEffect(() => {
    if (!isTaskActive || !cleanId) return;
    let timer = 0;
    let stopped = false;

    const poll = async () => {
      if (stopped || document.hidden) return;
      await fetchTaskStatus();
      if (!stopped) {
        timer = window.setTimeout(poll, 1500);
      }
    };

    timer = window.setTimeout(poll, 1500);
    const onVis = () => {
      if (!document.hidden && !stopped) {
        window.clearTimeout(timer);
        poll();
      }
    };
    document.addEventListener("visibilitychange", onVis);
    return () => {
      stopped = true;
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", onVis);
    };
  }, [isTaskActive, cleanId, fetchTaskStatus]);

  // Decoupled terminal result fetch (zero polling-completion race!)
  useEffect(() => {
    if (!isSubmitted || !isTaskTerminal || !cleanId) return;
    let cancelled = false;

    const fetchResult = async () => {
      setResultLoading(true);
      setResultError("");
      let lastErr: unknown = null;
      for (let attempt = 0; attempt < 2; attempt++) {
        if (attempt > 0) {
          await new Promise((r) => window.setTimeout(r, 500));
          if (cancelled) return;
        }
        try {
          const res = await api<TaskResult>(
            `/v1/telegram/invites/${encodeURIComponent(cleanId)}/result`
          );
          if (cancelled) return;
          setResult(res);
          if (res.backends?.length) setActiveBackendTab(res.backends[0]);
          setResultError("");
          setResultLoading(false);
          return;
        } catch (err) {
          lastErr = err;
        }
      }
      if (!cancelled) {
        setResultError(
          lastErr instanceof Error ? lastErr.message : t("无法加载节点明细。")
        );
        setResultLoading(false);
      }
    };

    fetchResult();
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
    [inputText]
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
      if (invite.allow_pick && offeredItems.length > 0 && selectedItems.length === 0) {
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

  // Computed KPI & table data for completed task result
  const resultMetrics = useMemo(() => {
    if (!result) return null;
    const total = result.node_order?.length || 0;
    const byNode = new Map<string, Measurement[]>();
    let minLatency: number | null = null;
    let peakDownloadMbps: number | null = null;

    for (const m of result.measurements || []) {
      if (!byNode.has(m.node_id)) byNode.set(m.node_id, []);
      byNode.get(m.node_id)!.push(m);
      if (m.status === "success" && m.has_value) {
        if (m.unit === "ms" && m.value > 0) {
          minLatency =
            minLatency === null ? m.value : Math.min(minLatency, m.value);
        }
        if (m.direction === "download" || m.item_id.includes("download")) {
          const mbps =
            m.unit === "B/s"
              ? (m.value * 8) / 1_000_000
              : m.unit === "Mbps"
                ? m.value
                : null;
          if (mbps !== null && mbps > 0) {
            peakDownloadMbps =
              peakDownloadMbps === null
                ? mbps
                : Math.max(peakDownloadMbps, mbps);
          }
        }
      }
    }

    let healthy = 0;
    for (const nid of result.node_order || []) {
      const list = byNode.get(nid) || [];
      if (
        list.length > 0 &&
        list.every((m) => m.status === "success" || m.status === "partial")
      ) {
        healthy++;
      }
    }
    const issues = Math.max(0, total - healthy);
    const rate = total > 0 ? Math.round((healthy / total) * 100) : 0;
    return { total, healthy, issues, rate, minLatency, peakDownloadMbps };
  }, [result]);

  const itemLabels = useMemo(() => {
    const map = new Map<string, string>();
    for (const it of result?.selection?.offered || []) {
      map.set(it.id, it.label || it.id);
    }
    return map;
  }, [result]);

  const activeResultBackend = useMemo(
    () => activeBackendTab || result?.backends?.[0] || "",
    [activeBackendTab, result?.backends]
  );

  const columnPeaks = useMemo(
    () => computeColumnPeaks(result?.measurements, activeResultBackend),
    [result?.measurements, activeResultBackend]
  );

  const tableRows = useMemo(() => {
    if (!result) return [];
    const bid = activeResultBackend;
    const byNode = new Map<string, Map<string, Measurement>>();
    for (const m of result.measurements || []) {
      if (bid && m.backend_id !== bid) continue;
      if (!byNode.has(m.node_id)) byNode.set(m.node_id, new Map());
      byNode.get(m.node_id)!.set(m.item_id, m);
    }

    const q = tableSearch.trim().toLowerCase();
    return (result.node_order || [])
      .map((nodeId) => {
        const name = result.node_names?.[nodeId] || nodeId;
        const protocol = result.node_protocols?.[nodeId] || "";
        const entrances = result.node_entrances?.[nodeId] || [];
        const mMap = byNode.get(nodeId) || new Map<string, Measurement>();
        const vals = Array.from(mMap.values());
        const healthy =
          vals.length > 0 &&
          vals.every((m) =>
            ["success", "partial", "skipped", "unsupported"].includes(m.status)
          );
        return { nodeId, name, protocol, entrances, mMap, healthy };
      })
      .filter((row) => {
        if (tableRowFilter === "healthy" && !row.healthy) return false;
        if (tableRowFilter === "issues" && row.healthy) return false;
        if (
          q &&
          !row.name.toLowerCase().includes(q) &&
          !row.protocol.toLowerCase().includes(q)
        ) {
          return false;
        }
        return true;
      });
  }, [result, activeResultBackend, tableSearch, tableRowFilter]);

  const drawerRow = useMemo(() => {
    if (!drawerNodeId || !result) return null;
    const found = tableRows.find((r) => r.nodeId === drawerNodeId);
    if (found) return found;
    const bid = activeResultBackend;
    const mMap = new Map<string, Measurement>();
    for (const m of result.measurements || []) {
      if (m.node_id !== drawerNodeId) continue;
      if (bid && m.backend_id !== bid) continue;
      mMap.set(m.item_id, m);
    }
    const vals = Array.from(mMap.values());
    return {
      nodeId: drawerNodeId,
      name: result.node_names?.[drawerNodeId] || drawerNodeId,
      protocol: result.node_protocols?.[drawerNodeId] || "",
      entrances: result.node_entrances?.[drawerNodeId] || [],
      mMap,
      healthy:
        vals.length > 0 &&
        vals.every((m) =>
          ["success", "partial", "skipped", "unsupported"].includes(m.status)
        ),
    };
  }, [drawerNodeId, result, tableRows, activeResultBackend]);

  const drawerDownloadMeas = useMemo(() => {
    if (!drawerRow) return null;
    return (
      Array.from(drawerRow.mMap.values()).find((m) =>
        isDownloadMeasurement(m)
      ) || null
    );
  }, [drawerRow]);

  const drawerUploadMeas = useMemo(() => {
    if (!drawerRow) return null;
    return (
      Array.from(drawerRow.mMap.values()).find((m) => isUploadMeasurement(m)) ||
      null
    );
  }, [drawerRow]);

  const totalPngPages = useMemo(() => {
    const count =
      result?.node_order?.length || taskStatus?.progress?.nodes_total || 0;
    if (count <= DEFAULT_REPORT_PAGE_SIZE) return 1;
    return Math.max(1, Math.ceil(count / DEFAULT_REPORT_PAGE_SIZE));
  }, [result?.node_order?.length, taskStatus?.progress?.nodes_total]);

  const effectivePngPage = Math.max(1, Math.min(pngPage, totalPngPages));

  useEffect(() => {
    setPngPage((p) => (p > totalPngPages ? totalPngPages : p < 1 ? 1 : p));
  }, [totalPngPages]);

  const pngUrl = useMemo(() => {
    if (!cleanId || !isSubmitted || !isTaskTerminal) return "";
    const params = new URLSearchParams();
    params.set("theme", pngTheme);
    params.set("scale", "2");
    params.set("lang", lang);
    params.set("page", String(effectivePngPage));
    params.set("page_size", String(DEFAULT_REPORT_PAGE_SIZE));
    if (pngSortBy) params.set("sort_by", pngSortBy);
    return `/v1/telegram/invites/${encodeURIComponent(cleanId)}/report.png?${params.toString()}`;
  }, [
    cleanId,
    isSubmitted,
    isTaskTerminal,
    pngTheme,
    lang,
    effectivePngPage,
    pngSortBy,
  ]);

  useEffect(() => {
    if (pngUrl) {
      setPngImgLoading(true);
      setPngImgError(false);
    }
  }, [pngUrl]);

  async function copyPngImage() {
    if (!pngUrl || copyingPng) return;
    if (
      !navigator.clipboard?.write ||
      typeof ClipboardItem === "undefined"
    ) {
      toast(t("当前浏览器不支持直接复制图片，请点击「下载 PNG」。"), "warn");
      return;
    }
    setCopyingPng(true);
    try {
      const resp = await fetch(pngUrl, {
        credentials: "same-origin",
        cache: "no-store",
      });
      if (!resp.ok) throw new Error(t("获取报告图片失败。"));
      const blob = await resp.blob();
      await navigator.clipboard.write([
        new ClipboardItem({ "image/png": blob }),
      ]);
      haptic("success");
      toast(t("已复制 PNG 报告图到剪贴板。"), "ok");
    } catch {
      toast(t("当前浏览器不支持直接复制图片，请点击「下载 PNG」。"), "warn");
    } finally {
      setCopyingPng(false);
    }
  }

  // ---------------------------------------------------------------------------
  // State 1: Empty / invalid invite ID
  // ---------------------------------------------------------------------------
  if (!cleanId) {
    return (
      <InviteChrome>
        <div className="pt-8">
          <EmptyState
            icon={<SearchX className="h-5 w-5" />}
            title={t("邀请链接不完整")}
            description={t(
              "未检测到有效的邀请标识，请返回 Telegram 群聊点击邀请卡片重新进入。"
            )}
            action={
              mini ? (
                <button
                  type="button"
                  onClick={closeToGroup}
                  className="btn-primary rounded-xl px-4 py-2 text-xs font-semibold"
                >
                  {t("返回群聊")}
                </button>
              ) : account?.authorized ? (
                <button
                  type="button"
                  onClick={() => navigateTo("home")}
                  className="btn-secondary rounded-xl px-4 py-2 text-xs font-medium"
                >
                  {t("前往工作台")}
                </button>
              ) : undefined
            }
          />
        </div>
      </InviteChrome>
    );
  }

  // ---------------------------------------------------------------------------
  // State 2: Unauthenticated browser visitor guidance
  // ---------------------------------------------------------------------------
  if (unauthenticated) {
    return (
      <InviteChrome>
        <div className="pt-4 space-y-4">
          <div className="card-surface overflow-hidden rounded-2xl">
            <div className="border-b border-[var(--line)] bg-gradient-to-br from-[var(--brand-soft)] via-transparent to-transparent px-5 py-6 text-center">
              <div className="mx-auto mb-3 flex h-12 w-12 items-center justify-center rounded-2xl bg-[var(--brand-soft)] text-[var(--brand-ink)] ring-1 ring-[var(--brand-line)]">
                <Send className="h-6 w-6" />
              </div>
              <h1 className="text-lg font-semibold tracking-tight text-[var(--ink)]">
                {t("通过 Telegram 验证受邀身份")}
              </h1>
              <p className="mx-auto mt-1.5 max-w-md text-xs leading-relaxed text-[var(--muted)]">
                {t(
                  "此页面为群聊受邀测速专属入口。为保护群组配额与您的订阅隐私，系统需核验您的 Telegram 身份与群成员资格，无需注册账号。"
                )}
              </p>
            </div>

            <div className="space-y-3 p-5">
              <div className="rounded-xl border border-[var(--brand-line)] bg-[var(--brand-soft)]/50 p-4">
                <div className="flex items-start gap-3">
                  <div className="mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-xl bg-[var(--surface)] text-[var(--brand-ink)] shadow-xs">
                    <Sparkles className="h-4 w-4" />
                  </div>
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-sm font-semibold text-[var(--ink)]">
                        {t("推荐：在 Telegram 内免登录打开")}
                      </span>
                      <Badge tone="brand">{t("零注册")}</Badge>
                    </div>
                    <p className="mt-1 text-xs leading-relaxed text-[var(--ink-2)]">
                      {t(
                        "请返回原 Telegram 群聊，点击邀请卡片上的「网页提交」或「私聊提交」按钮，系统将自动完成免登录验身。"
                      )}
                    </p>
                  </div>
                </div>
              </div>

              {onRequestLogin && (
                <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/50 p-4">
                  <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                    <div className="min-w-0 flex-1">
                      <div className="text-sm font-semibold text-[var(--ink)]">
                        {t("已有已绑定 Telegram 的网页账号？")}
                      </div>
                      <p className="mt-0.5 text-xs leading-relaxed text-[var(--muted)]">
                        {t("登录该账号后，系统将自动返回此受邀测试页面。")}
                      </p>
                    </div>
                    <button
                      type="button"
                      onClick={onRequestLogin}
                      className="btn-secondary inline-flex shrink-0 items-center gap-1.5 self-start whitespace-nowrap rounded-xl px-3.5 py-2 text-xs font-semibold sm:self-auto"
                    >
                      <LogIn className="h-3.5 w-3.5" />
                      {t("登录已有账号")}
                    </button>
                  </div>
                </div>
              )}

              <div className="flex items-start gap-2 rounded-xl border border-[var(--ok-line)] bg-[var(--ok-soft)] px-3.5 py-2.5 text-xs text-[var(--ink-2)]">
                <ShieldCheck className="mt-0.5 h-4 w-4 shrink-0 text-[var(--ok)]" />
                <span>
                  {t(
                    "原始订阅仅用于本次受邀解析，绝不发往群聊，也不会为您开通或暴露任何无关的工作台数据。"
                  )}
                </span>
              </div>
            </div>
          </div>
        </div>
      </InviteChrome>
    );
  }

  // ---------------------------------------------------------------------------
  // State 3: Loading skeleton
  // ---------------------------------------------------------------------------
  if (loading) {
    return (
      <InviteChrome>
        <div className="space-y-4">
          <div className="flex items-center gap-2 text-xs text-[var(--muted)]">
            <Loader2 className="h-3.5 w-3.5 animate-spin text-[var(--brand)]" />
            <span>{t("正在核验邀请状态与群成员资格…")}</span>
          </div>
          <Skeleton kind="form" />
        </div>
      </InviteChrome>
    );
  }

  // ---------------------------------------------------------------------------
  // State 4: Dedicated Error / Invalid / Expired / Claimed-by-other State
  // ---------------------------------------------------------------------------
  if (loadError || !invite) {
    const errInfo = loadError || {
      code: "not_found",
      message: t("邀请不存在或已失效"),
    };
    const desc = describeInviteError(errInfo);
    const toneBox: Record<Tone, string> = {
      ok: "bg-[var(--ok-soft)] text-[var(--ok)] ring-[var(--ok-line)]",
      warn: "bg-[var(--warn-soft)] text-[var(--warn)] ring-[var(--warn-line)]",
      bad: "bg-[var(--bad-soft)] text-[var(--bad)] ring-[var(--bad-line)]",
      info: "bg-[var(--info-soft)] text-[var(--info)] ring-[var(--info-line)]",
      neutral:
        "bg-[var(--surface-2)] text-[var(--muted)] ring-[var(--line-strong)]",
    };

    return (
      <InviteChrome>
        <div className="pt-6">
          <div className="card-surface mx-auto max-w-lg rounded-2xl p-6 text-center">
            <div
              className={`mx-auto mb-3.5 flex h-13 w-13 items-center justify-center rounded-2xl ring-1 ${toneBox[desc.tone]}`}
            >
              {desc.icon}
            </div>
            <h1 className="text-lg font-semibold tracking-tight text-[var(--ink)]">
              {desc.title}
            </h1>
            <p className="mx-auto mt-2 max-w-sm text-xs leading-relaxed text-[var(--muted)]">
              {desc.description}
            </p>

            {errInfo.code === "claimed_by_other" && claimRemainingMs > 0 && (
              <div className="mt-4 inline-flex items-center gap-1.5 rounded-full border border-[var(--warn-line)] bg-[var(--warn-soft)] px-3 py-1 text-xs font-medium text-[var(--warn)] tabular-nums">
                <Clock className="h-3.5 w-3.5" />
                {t("预计最迟释放倒计时：{0}", formatCountdown(claimRemainingMs))}
              </div>
            )}

            <div className="mt-5 flex flex-wrap items-center justify-center gap-2.5">
              {desc.retryable && (
                <button
                  type="button"
                  onClick={() => loadInvite()}
                  className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
                >
                  <RefreshCw className="h-3.5 w-3.5" />
                  {t("重新检查")}
                </button>
              )}
              {errInfo.code === "telegram_unlinked" && !mini && (
                <button
                  type="button"
                  onClick={() => navigateTo("account")}
                  className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
                >
                  <ExternalLink className="h-3.5 w-3.5" />
                  {t("前往绑定 Telegram")}
                </button>
              )}
              {mini && (
                <button
                  type="button"
                  onClick={closeToGroup}
                  className={
                    desc.retryable
                      ? "btn-secondary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-medium"
                      : "btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
                  }
                >
                  {t("返回群聊")}
                </button>
              )}
              {!mini && account?.authorized && errInfo.code !== "telegram_unlinked" && (
                <button
                  type="button"
                  onClick={() => navigateTo("home")}
                  className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-medium"
                >
                  {t("前往工作台")}
                </button>
              )}
            </div>
          </div>
        </div>
      </InviteChrome>
    );
  }

  // ---------------------------------------------------------------------------
  // State 5: Released confirmation
  // ---------------------------------------------------------------------------
  if (released) {
    return (
      <InviteChrome>
        <div className="pt-6">
          <div className="card-surface mx-auto max-w-lg rounded-2xl p-6 text-center">
            <div className="mx-auto mb-3.5 flex h-12 w-12 items-center justify-center rounded-2xl bg-[var(--surface-2)] text-[var(--muted)]">
              <CheckCircle2 className="h-6 w-6" />
            </div>
            <h1 className="text-lg font-semibold text-[var(--ink)]">
              {t("已放弃本次邀请")}
            </h1>
            <p className="mx-auto mt-2 max-w-sm text-xs leading-relaxed text-[var(--muted)]">
              {invite.recipient_id === 0
                ? t("名额已释放回群聊，其他群成员现在可以领取此开放邀请。")
                : t("您已退出此次受邀提交，原群聊邀请在有效期内仍可重新打开。")}
            </p>
            <div className="mt-5 flex flex-wrap items-center justify-center gap-2.5">
              {mini && (
                <button
                  type="button"
                  onClick={closeToGroup}
                  className="btn-primary rounded-xl px-4 py-2 text-xs font-semibold"
                >
                  {t("返回群聊")}
                </button>
              )}
              <button
                type="button"
                onClick={() => loadInvite()}
                className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-medium"
              >
                <RefreshCw className="h-3.5 w-3.5" />
                {t("重新打开邀请")}
              </button>
            </div>
          </div>
        </div>
      </InviteChrome>
    );
  }

  // ---------------------------------------------------------------------------
  // Shared Context Hero Card (for Form, Pending Confirm, Read-Only Sponsor, and Submitted)
  // ---------------------------------------------------------------------------
  const showExpiryCountdown =
    invite.state === "open" ||
    invite.state === "claimed" ||
    invite.state === "pending_confirm";
  const expiryWarn = inviteRemainingMs > 0 && inviteRemainingMs < 2 * 60 * 1000;

  const contextHero = (
    <section className="card-surface overflow-hidden rounded-2xl">
      <div
        className="h-1 w-full"
        style={{
          background:
            "linear-gradient(90deg, var(--brand), var(--brand-2), #14b8a6)",
        }}
      />
      <div className="px-4 py-3.5 sm:px-5">
        <div className="flex flex-col gap-2 sm:flex-row sm:items-start sm:justify-between">
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="inline-flex max-w-full items-center gap-1.5 text-sm font-semibold text-[var(--ink)] sm:text-base">
                <Users className="h-4 w-4 shrink-0 text-[var(--brand)]" />
                <span className="truncate">
                  {invite.group_title || invite.group_id}
                </span>
              </span>
              {invite.recipient_id === 0 ? (
                <Badge tone="brand">{t("群内开放名额")}</Badge>
              ) : (
                <Badge tone="info">
                  <UserCheck className="h-3 w-3 shrink-0" />
                  <span className="max-w-[160px] truncate">
                    {invite.recipient_name
                      ? t("定向 · {0}", invite.recipient_name)
                      : t("定向邀请")}
                  </span>
                </Badge>
              )}
            </div>
            <p className="mt-0.5 text-xs text-[var(--muted)]">
              {t("由 {0} 发起邀请", invite.sponsor_name || t("群成员"))}
            </p>
          </div>

          {showExpiryCountdown && (
            <div className="flex flex-wrap items-center gap-2 sm:shrink-0 sm:flex-col sm:items-end sm:gap-0.5">
              <span
                className={`inline-flex items-center gap-1 whitespace-nowrap rounded-full border px-2.5 py-0.5 text-xs font-semibold tabular-nums ${
                  expiryWarn
                    ? "border-[var(--warn-line)] bg-[var(--warn-soft)] text-[var(--warn)]"
                    : "border-[var(--line)] bg-[var(--surface-2)]/70 text-[var(--ink)]"
                }`}
              >
                <Clock className="h-3 w-3" />
                {t("剩余 {0}", formatCountdown(inviteRemainingMs))}
              </span>
              {invite.recipient_id === 0 &&
                invite.can_submit &&
                claimRemainingMs > 0 && (
                  <span className="text-[11px] text-[var(--muted)] tabular-nums">
                    {t("名额锁定 {0}", formatCountdown(claimRemainingMs))}
                  </span>
                )}
            </div>
          )}
        </div>

        <div className="mt-2.5 flex flex-wrap items-center gap-1.5">
          <Badge tone={invite.quota_scope === "personal" ? "info" : "neutral"}>
            {invite.quota_scope === "personal"
              ? t("个人额度赞助")
              : t("本群额度")}
          </Badge>
          <Badge tone={invite.require_confirm ? "warn" : "ok"}>
            {invite.require_confirm ? t("需发起人确认") : t("预览后直接开测")}
          </Badge>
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
      </div>

      <div className="flex items-center gap-2 border-t border-[var(--line)] bg-[var(--ok-soft)]/55 px-4 py-2 text-[11px] text-[var(--ink-2)] sm:px-5">
        <ShieldCheck className="h-3.5 w-3.5 shrink-0 text-[var(--ok)]" />
        <span>
          {t("原始订阅仅用于本次解析，绝不发往群聊或泄露给无关成员。")}
        </span>
      </div>
    </section>
  );

  // ---------------------------------------------------------------------------
  // State 6: Sponsor watching an open invite currently claimed by another member
  // ---------------------------------------------------------------------------
  if (
    invite.role === "sponsor" &&
    !invite.can_submit &&
    invite.state === "claimed"
  ) {
    return (
      <InviteChrome>
        <div className="space-y-4">
          {contextHero}
          <Card>
            <div className="flex flex-col items-center py-5 text-center">
              <div className="mb-3 flex h-12 w-12 items-center justify-center rounded-2xl bg-[var(--info-soft)] text-[var(--info)]">
                <Users className="h-6 w-6 animate-pulse" />
              </div>
              <h2 className="text-base font-semibold text-[var(--ink)]">
                {t("已有群成员正在填写此开放邀请")}
              </h2>
              <p className="mt-1.5 max-w-sm text-xs leading-relaxed text-[var(--muted)]">
                {t(
                  "为避免冲突，当前页面以只读模式展示。对方提交后将自动同步进度，若放弃或租约到期名额会自动释放。"
                )}
              </p>
              {claimRemainingMs > 0 && (
                <div className="mt-3 inline-flex items-center gap-1.5 rounded-full border border-[var(--line)] bg-[var(--surface-2)] px-3 py-1 text-xs font-medium text-[var(--ink-2)] tabular-nums">
                  <Clock className="h-3.5 w-3.5" />
                  {t("当前租约剩余 {0}", formatCountdown(claimRemainingMs))}
                </div>
              )}
              <div className="mt-5 flex flex-wrap items-center justify-center gap-2.5">
                <button
                  type="button"
                  onClick={() => loadInvite()}
                  className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-medium"
                >
                  <RefreshCw className="h-3.5 w-3.5" />
                  {t("刷新状态")}
                </button>
                {mini && (
                  <button
                    type="button"
                    onClick={closeToGroup}
                    className="btn-primary rounded-xl px-4 py-2 text-xs font-semibold"
                  >
                    {t("返回群聊")}
                  </button>
                )}
              </div>
            </div>
          </Card>
        </div>
      </InviteChrome>
    );
  }

  // ---------------------------------------------------------------------------
  // State 7: Pending Sponsor Confirmation
  // ---------------------------------------------------------------------------
  if (invite.state === "pending_confirm") {
    return (
      <InviteChrome>
        <div className="space-y-4">
          {contextHero}
          <Card>
            <div className="flex flex-col items-center py-5 text-center">
              <div className="mb-3.5 flex h-12 w-12 items-center justify-center rounded-2xl bg-[var(--warn-soft)] text-[var(--warn)] ring-1 ring-[var(--warn-line)]">
                <Hourglass className="h-6 w-6 animate-pulse" />
              </div>
              <Badge tone="warn">{t("等待发起人确认")}</Badge>
              <h2 className="mt-2.5 text-base font-semibold text-[var(--ink)]">
                {t("已接收 {0} 个节点，等待确认开测", invite.draft_nodes || 0)}
              </h2>
              <p className="mt-1.5 max-w-sm text-xs leading-relaxed text-[var(--muted)]">
                {t(
                  "发起人 {0} 确认后测试将立即启动，此页面会自动同步实时进度，您也可以直接返回群聊等待结果。",
                  invite.sponsor_name || t("群成员")
                )}
              </p>

              <div className="mt-4 grid w-full max-w-sm grid-cols-2 gap-2 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/60 p-3 text-left text-xs">
                <div>
                  <div className="text-[11px] text-[var(--muted)]">
                    {t("测试方案")}
                  </div>
                  <div className="mt-0.5 truncate font-medium text-[var(--ink)]">
                    {invite.preset?.name || t("默认方案")}
                  </div>
                </div>
                <div>
                  <div className="text-[11px] text-[var(--muted)]">
                    {t("已暂存节点")}
                  </div>
                  <div className="mt-0.5 font-medium text-[var(--ink)] tabular-nums">
                    {t("{0} 个", invite.draft_nodes || 0)}
                  </div>
                </div>
              </div>

              <div className="mt-5 flex flex-wrap items-center justify-center gap-2.5">
                <button
                  type="button"
                  onClick={() => loadInvite()}
                  className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-medium"
                >
                  <RefreshCw className="h-3.5 w-3.5" />
                  {t("刷新状态")}
                </button>
                {invite.role === "sponsor" && invite.draft_id && (
                  <button
                    type="button"
                    disabled={openingWorkspace}
                    onClick={handleOpenSponsorWorkspace}
                    className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
                  >
                    {openingWorkspace ? (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    ) : (
                      <CheckCircle2 className="h-3.5 w-3.5" />
                    )}
                    {t("前往工作台确认")}
                  </button>
                )}
                {mini && (
                  <button
                    type="button"
                    onClick={closeToGroup}
                    className={
                      invite.role === "sponsor" && invite.draft_id
                        ? "btn-secondary rounded-xl px-4 py-2 text-xs font-medium"
                        : "btn-primary rounded-xl px-4 py-2 text-xs font-semibold"
                    }
                  >
                    {t("返回群聊")}
                  </button>
                )}
              </div>
            </div>
          </Card>
        </div>
      </InviteChrome>
    );
  }

  // ---------------------------------------------------------------------------
  // State 8: Submitted -> Live Progress & Completed Result View
  // ---------------------------------------------------------------------------
  if (invite.state === "submitted") {
    const taskErrDesc = taskError ? describeInviteError(taskError) : null;

    const total = taskStatus?.progress?.total || 0;
    const completed =
      (taskStatus?.progress?.done || 0) +
      (taskStatus?.progress?.failed || 0) +
      (taskStatus?.progress?.skipped || 0);
    const pct =
      total > 0 ? Math.min(100, Math.round((completed / total) * 100)) : 0;

    return (
      <InviteChrome>
        <div className="space-y-4">
          {contextHero}

          {taskErrDesc ? (
            <AlertBanner
              tone="bad"
              title={taskErrDesc.title}
              actions={
                taskErrDesc.retryable ? (
                  <button
                    type="button"
                    onClick={fetchTaskStatus}
                    className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-medium"
                  >
                    {t("重新加载")}
                  </button>
                ) : undefined
              }
            >
              {taskErrDesc.description}
            </AlertBanner>
          ) : taskLoading || !taskStatus ? (
            <Skeleton kind="report" />
          ) : !isTaskTerminal ? (
            /* Live Progress View */
            <Card>
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="flex items-center gap-3">
                  <div className="flex h-11 w-11 items-center justify-center rounded-2xl bg-[var(--brand-soft)] text-[var(--brand-ink)]">
                    <Activity className="h-5 w-5 animate-pulse" />
                  </div>
                  <div>
                    <div className="flex items-center gap-2">
                      <span className="text-2xl font-bold tabular-nums">
                        {pct}%
                      </span>
                      <Badge tone={statusTone(taskStatus.state)}>
                        {statusLabel(taskStatus.state)}
                      </Badge>
                    </div>
                    <div className="mt-0.5 text-xs text-[var(--muted)] tabular-nums">
                      {t("节点完成")} {taskStatus.progress?.nodes_done || 0} /{" "}
                      {taskStatus.progress?.nodes_total || 0} · {t("检测项")}{" "}
                      {completed} / {total} · {t("已耗时")}{" "}
                      {formatElapsed(
                        taskStatus.progress?.started_at || taskStatus.created_at
                      )}
                    </div>
                  </div>
                </div>
                {mini && (
                  <button
                    type="button"
                    onClick={closeToGroup}
                    className="btn-secondary rounded-xl px-3.5 py-1.5 text-xs font-medium"
                  >
                    {t("返回群聊")}
                  </button>
                )}
              </div>

              <div className="mt-4 h-2.5 w-full overflow-hidden rounded-full bg-[var(--surface-2)]">
                <div
                  className="h-full rounded-full bg-gradient-to-r from-[var(--brand)] to-[var(--brand-2)] transition-all duration-300"
                  style={{ width: `${Math.max(4, pct)}%` }}
                />
              </div>

              {taskStatus.backend_progress &&
                Object.keys(taskStatus.backend_progress).length > 0 && (
                  <div className="mt-4 space-y-2 border-t border-[var(--line)] pt-3.5">
                    <div className="text-xs font-semibold text-[var(--ink-2)]">
                      {t("执行节点进度")}
                    </div>
                    {Object.entries(taskStatus.backend_progress).map(
                      ([bid, bp]) => {
                        const bDone = bp.done + bp.failed + bp.skipped;
                        const bPct =
                          bp.total > 0
                            ? Math.min(100, Math.round((bDone / bp.total) * 100))
                            : 0;
                        return (
                          <div
                            key={bid}
                            className="rounded-xl bg-[var(--surface-2)]/70 p-3"
                          >
                            <div className="flex items-center justify-between text-xs">
                              <span className="font-medium text-[var(--ink)]">
                                {taskStatus.backend_names?.[bid] || bid}
                              </span>
                              <span className="text-[var(--muted)] tabular-nums">
                                {bp.nodes_done}/{bp.nodes_total} {t("节点")} ·{" "}
                                {bPct}%
                              </span>
                            </div>
                            <div className="mt-2 h-1.5 overflow-hidden rounded-full bg-[var(--surface-3)]">
                              <div
                                className="h-full rounded-full bg-[var(--brand)] transition-all"
                                style={{ width: `${bPct}%` }}
                              />
                            </div>
                          </div>
                        );
                      }
                    )}
                  </div>
                )}

              <p className="mt-4 text-xs text-[var(--muted)]">
                {t(
                  "测试完成后将自动展示完整报告图与节点明细，群聊卡片也会同步更新。"
                )}
              </p>
            </Card>
          ) : (
            /* Completed Task Result View */
            <div className="space-y-4">
              {/* Completion header + KPI strip */}
              <Card>
                <div className="flex flex-wrap items-center justify-between gap-2.5">
                  <div className="flex items-center gap-2">
                    <Badge tone={statusTone(taskStatus.state)}>
                      {statusLabel(taskStatus.state)}
                    </Badge>
                    <span className="text-xs text-[var(--muted)]">
                      {formatDateTime(taskStatus.updated_at || taskStatus.created_at)}
                    </span>
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    {result && (
                      <>
                        <button
                          type="button"
                          onClick={async () => {
                            const ok = await copyText(buildTextSummary(result));
                            toast(
                              ok ? t("已复制结果摘要。") : t("复制失败。"),
                              ok ? "ok" : "error"
                            );
                          }}
                          className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium"
                        >
                          <Copy className="h-3.5 w-3.5" />
                          {t("复制摘要")}
                        </button>
                        <button
                          type="button"
                          onClick={() => {
                            downloadTextFile(
                              `shione-invite-${cleanId.slice(0, 8)}.csv`,
                              buildCSV(result),
                              "text/csv;charset=utf-8"
                            );
                          }}
                          className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium"
                        >
                          <FileSpreadsheet className="h-3.5 w-3.5" />
                          {t("导出 CSV")}
                        </button>
                      </>
                    )}
                    {mini && (
                      <button
                        type="button"
                        onClick={closeToGroup}
                        className="btn-primary inline-flex items-center gap-1 rounded-lg px-3 py-1.5 text-xs font-semibold"
                      >
                        {t("返回群聊")}
                      </button>
                    )}
                  </div>
                </div>

                <div className="mt-4 grid grid-cols-2 gap-2.5 sm:grid-cols-4">
                  <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/60 p-3">
                    <div className="text-[11px] text-[var(--muted)]">
                      {t("可用率")}
                    </div>
                    <div className="mt-1 text-lg font-bold text-[var(--ink)] tabular-nums">
                      {resultMetrics ? `${resultMetrics.rate}%` : "—"}
                    </div>
                  </div>
                  <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/60 p-3">
                    <div className="text-[11px] text-[var(--muted)]">
                      {t("正常 / 异常节点")}
                    </div>
                    <div className="mt-1 text-lg font-bold tabular-nums">
                      {resultMetrics ? (
                        <>
                          <span className="text-[var(--ok)]">
                            {resultMetrics.healthy}
                          </span>
                          <span className="mx-1 text-xs text-[var(--muted)]">
                            /
                          </span>
                          <span
                            className={
                              resultMetrics.issues > 0
                                ? "text-[var(--bad)]"
                                : "text-[var(--muted)]"
                            }
                          >
                            {resultMetrics.issues}
                          </span>
                        </>
                      ) : (
                        "—"
                      )}
                    </div>
                  </div>
                  <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/60 p-3">
                    <div className="text-[11px] text-[var(--muted)]">
                      {t("最低延迟")}
                    </div>
                    <div className="mt-1 text-lg font-bold text-[var(--ink)] tabular-nums">
                      {resultMetrics?.minLatency != null
                        ? `${Math.round(resultMetrics.minLatency)} ms`
                        : "—"}
                    </div>
                  </div>
                  <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/60 p-3">
                    <div className="text-[11px] text-[var(--muted)]">
                      {resultMetrics?.peakDownloadMbps != null
                        ? t("峰值下载")
                        : t("节点总数")}
                    </div>
                    <div className="mt-1 text-lg font-bold text-[var(--ink)] tabular-nums">
                      {resultMetrics?.peakDownloadMbps != null
                        ? `${resultMetrics.peakDownloadMbps.toFixed(1)} Mbps`
                        : resultMetrics
                          ? resultMetrics.total
                          : "—"}
                    </div>
                  </div>
                </div>
              </Card>

              {/* View mode segmented switcher */}
              <div className="flex items-center gap-1 rounded-xl border border-[var(--line)] bg-[var(--surface)] p-1">
                <button
                  type="button"
                  onClick={() => setResultTab("png")}
                  className={`flex flex-1 items-center justify-center gap-1.5 rounded-lg px-3 py-2 text-xs font-semibold transition-colors ${
                    resultTab === "png"
                      ? "bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                      : "text-[var(--muted)] hover:text-[var(--ink)]"
                  }`}
                >
                  <ImageIcon className="h-3.5 w-3.5" />
                  {t("报告图片")}
                </button>
                <button
                  type="button"
                  onClick={() => setResultTab("table")}
                  className={`flex flex-1 items-center justify-center gap-1.5 rounded-lg px-3 py-2 text-xs font-semibold transition-colors ${
                    resultTab === "table"
                      ? "bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                      : "text-[var(--muted)] hover:text-[var(--ink)]"
                  }`}
                >
                  <TableIcon className="h-3.5 w-3.5" />
                  {t("节点明细")}
                </button>
              </div>

              {resultTab === "png" ? (
                <Card>
                  <div className="mb-3.5 space-y-3">
                    <ReportThemePicker
                      ariaLabel={t("报告主题")}
                      value={pngTheme}
                      onChange={(v) => {
                        setPngTheme(v);
                        setPngPage(1);
                      }}
                      compact
                    />

                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <Select
                        ariaLabel={t("节点排序")}
                        value={pngSortBy}
                        onChange={(v) => {
                          setPngSortBy(v);
                          setPngPage(1);
                        }}
                        options={PNG_SORT_OPTIONS.map((o) => ({
                          value: o.value,
                          label: t(o.label),
                        }))}
                        className="w-44 py-1.5 text-xs"
                      />
                      <div className="flex flex-wrap items-center gap-1.5">
                        <button
                          type="button"
                          onClick={copyPngImage}
                          disabled={copyingPng || pngImgError}
                          className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium"
                        >
                          {copyingPng ? (
                            <Loader2 className="h-3.5 w-3.5 animate-spin" />
                          ) : (
                            <Copy className="h-3.5 w-3.5" />
                          )}
                          {t("复制图片")}
                        </button>
                        <a
                          href={pngUrl}
                          download={`shione-invite-${cleanId.slice(0, 8)}-p${effectivePngPage}.png`}
                          className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium"
                        >
                          <Download className="h-3.5 w-3.5" />
                          {t("下载 PNG")}
                        </a>
                        <button
                          type="button"
                          onClick={() => setLightboxOpen(true)}
                          disabled={pngImgError}
                          className="btn-ghost rounded-lg p-1.5"
                          aria-label={t("放大查看")}
                        >
                          <Maximize2 className="h-4 w-4" />
                        </button>
                      </div>
                    </div>
                  </div>

                  <div className="relative overflow-hidden rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/50">
                    {pngImgLoading && !pngImgError && (
                      <div className="flex min-h-[200px] items-center justify-center gap-2 text-xs text-[var(--muted)]">
                        <Loader2 className="h-4 w-4 animate-spin text-[var(--brand)]" />
                        <span>{t("正在渲染报告图…")}</span>
                      </div>
                    )}
                    {pngImgError ? (
                      <div className="flex min-h-[180px] flex-col items-center justify-center gap-2 p-6 text-center">
                        <AlertCircle className="h-5 w-5 text-[var(--bad)]" />
                        <p className="text-xs text-[var(--muted)]">
                          {t("报告图片加载失败，请重试。")}
                        </p>
                        <button
                          type="button"
                          onClick={() => {
                            setPngImgError(false);
                            setPngImgLoading(true);
                          }}
                          className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-medium"
                        >
                          {t("重新加载")}
                        </button>
                      </div>
                    ) : (
                      <img
                        src={pngUrl}
                        alt={t("检测报告")}
                        onLoad={() => setPngImgLoading(false)}
                        onError={() => {
                          setPngImgLoading(false);
                          setPngImgError(true);
                        }}
                        className={`block w-full h-auto cursor-zoom-in ${
                          pngImgLoading ? "hidden" : ""
                        }`}
                        onClick={() => setLightboxOpen(true)}
                      />
                    )}
                  </div>

                  {totalPngPages > 1 && (
                    <div className="mt-3 flex items-center justify-between gap-2 text-xs">
                      <button
                        type="button"
                        disabled={effectivePngPage <= 1}
                        onClick={() =>
                          setPngPage((p) => Math.max(1, Math.min(p, totalPngPages) - 1))
                        }
                        className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 font-medium disabled:opacity-40"
                      >
                        <ChevronLeft className="h-3.5 w-3.5" />
                        {t("上一页")}
                      </button>
                      <span className="text-[var(--muted)] tabular-nums">
                        {t("第 {0} / {1} 页", effectivePngPage, totalPngPages)}
                      </span>
                      <button
                        type="button"
                        disabled={effectivePngPage >= totalPngPages}
                        onClick={() =>
                          setPngPage((p) =>
                            Math.min(totalPngPages, Math.max(1, p) + 1)
                          )
                        }
                        className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 font-medium disabled:opacity-40"
                      >
                        {t("下一页")}
                        <ChevronRight className="h-3.5 w-3.5" />
                      </button>
                    </div>
                  )}
                </Card>
              ) : (
                /* Node Details Table */
                <Card noPadding>
                  {resultLoading && !result ? (
                    <div className="p-5">
                      <Skeleton kind="list" />
                    </div>
                  ) : resultError && !result ? (
                    <div className="p-5">
                      <AlertBanner
                        tone="bad"
                        title={resultError}
                        actions={
                          <button
                            type="button"
                            onClick={() => setResultReloadTick((n) => n + 1)}
                            className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-medium"
                          >
                            {t("重新加载")}
                          </button>
                        }
                      />
                    </div>
                  ) : !result || (result.node_order?.length || 0) === 0 ? (
                    <div className="p-5">
                      <EmptyState
                        title={t("暂无节点明细")}
                        description={t("本次任务未产生可展示的节点测试结果。")}
                      />
                    </div>
                  ) : (
                    <>
                      <div className="flex flex-col gap-2.5 border-b border-[var(--line)] px-4 py-3 sm:flex-row sm:items-center sm:justify-between">
                        <div className="relative w-full min-w-0 sm:min-w-[160px] sm:flex-1">
                          <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-[var(--muted)]" />
                          <input
                            type="text"
                            value={tableSearch}
                            onChange={(e) => setTableSearch(e.target.value)}
                            placeholder={t("搜索节点名称或协议…")}
                            className="field-input pl-8 py-1.5 text-xs"
                          />
                        </div>
                        <div className="flex items-center gap-1 rounded-lg bg-[var(--surface-2)] p-0.5 text-xs">
                          {(
                            [
                              ["all", t("全部")],
                              ["healthy", t("正常")],
                              ["issues", t("异常")],
                            ] as const
                          ).map(([val, lbl]) => (
                            <button
                              key={val}
                              type="button"
                              onClick={() => setTableRowFilter(val)}
                              className={`rounded-md px-2.5 py-1 font-medium transition-colors ${
                                tableRowFilter === val
                                  ? "bg-[var(--surface)] text-[var(--ink)] shadow-xs"
                                  : "text-[var(--muted)] hover:text-[var(--ink)]"
                              }`}
                            >
                              {lbl}
                            </button>
                          ))}
                        </div>
                      </div>

                      {result.backends && result.backends.length > 1 && (
                        <div className="flex flex-wrap items-center gap-1.5 border-b border-[var(--line)] bg-[var(--surface-2)]/40 px-4 py-2">
                          {result.backends.map((bid) => (
                            <button
                              key={bid}
                              type="button"
                              onClick={() => setActiveBackendTab(bid)}
                              className={`rounded-lg px-2.5 py-1 text-xs font-medium transition-colors ${
                                (activeBackendTab || result.backends[0]) === bid
                                  ? "bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                  : "text-[var(--muted)] hover:text-[var(--ink)]"
                              }`}
                            >
                              {result.backend_names?.[bid] || bid}
                            </button>
                          ))}
                        </div>
                      )}

                      <PagedList
                        key={JSON.stringify([
                          cleanId,
                          activeResultBackend,
                          tableSearch,
                          tableRowFilter,
                        ])}
                        items={tableRows}
                        pageSize={50}
                      >
                        {(page) => (
                          <>
                            {/* Mobile dedicated node cards (tap any node for SpeedChart & full diagnostics) */}
                            <div className="divide-y divide-[var(--line)] md:hidden">
                              {page.map((row) => (
                                <button
                                  key={row.nodeId}
                                  type="button"
                                  onClick={() => setDrawerNodeId(row.nodeId)}
                                  className="flex w-full flex-col gap-2 px-4 py-3 text-left transition-colors hover:bg-[var(--surface-2)]/50 active:bg-[var(--surface-2)]"
                                >
                                  <div className="flex items-center justify-between gap-2">
                                    <div className="flex min-w-0 items-center gap-2">
                                      <span
                                        className={`h-2 w-2 shrink-0 rounded-full ${
                                          row.healthy
                                            ? "bg-[var(--ok)]"
                                            : "bg-[var(--bad)]"
                                        }`}
                                      />
                                      <span className="truncate text-sm font-semibold text-[var(--ink)]">
                                        {row.name}
                                      </span>
                                    </div>
                                    <div className="flex shrink-0 items-center gap-1.5">
                                      {row.protocol && (
                                        <span className="rounded bg-[var(--surface-2)] px-1.5 py-0.5 font-mono text-[10px] uppercase text-[var(--muted)]">
                                          {row.protocol}
                                        </span>
                                      )}
                                      <ChevronRight className="h-4 w-4 text-[var(--muted)]" />
                                    </div>
                                  </div>

                                  <div className="flex flex-wrap items-center gap-x-3 gap-y-2 text-xs">
                                    {(result.selected_items || [])
                                      .slice(0, 6)
                                      .map((itemId) => (
                                        <div
                                          key={itemId}
                                          className="flex flex-col gap-0.5"
                                        >
                                          <span className="text-[10px] text-[var(--muted)]">
                                            {itemLabels.get(itemId) || itemId}
                                          </span>
                                          <MetricCellView
                                            measurement={row.mMap.get(itemId)}
                                            peaks={columnPeaks}
                                            compact
                                          />
                                        </div>
                                      ))}
                                    {(result.selected_items || []).length > 6 && (
                                      <span className="self-end text-[11px] font-medium text-[var(--brand-ink)]">
                                        +{result.selected_items.length - 6}{" "}
                                        {t("项详情")}
                                      </span>
                                    )}
                                  </div>
                                </button>
                              ))}
                            </div>

                            {/* Desktop table with inline visualizations & tap-to-inspect drawer */}
                            <div className="hidden overflow-x-auto md:block">
                              <table className="w-full border-collapse text-left text-xs">
                                <thead>
                                  <tr className="border-b border-[var(--line)] bg-[var(--surface-2)]/50 text-[11px] font-semibold text-[var(--muted)]">
                                    <th className="sticky left-0 z-10 bg-[var(--surface)] px-3.5 py-2.5">
                                      {t("节点")}
                                    </th>
                                    <th className="px-2.5 py-2.5">{t("协议")}</th>
                                    {(result.selected_items || []).map((itemId) => (
                                      <th
                                        key={itemId}
                                        className="whitespace-nowrap px-2.5 py-2.5"
                                      >
                                        {itemLabels.get(itemId) || itemId}
                                      </th>
                                    ))}
                                  </tr>
                                </thead>
                                <tbody className="divide-y divide-[var(--line)]">
                                  {page.map((row) => (
                                    <tr
                                      key={row.nodeId}
                                      onClick={() => setDrawerNodeId(row.nodeId)}
                                      className="group cursor-pointer transition-colors hover:bg-[var(--surface-2)]"
                                    >
                                      <td className="sticky left-0 z-10 max-w-[190px] truncate bg-[var(--surface)] px-3.5 py-2.5 font-medium text-[var(--ink)] transition-colors group-hover:bg-[var(--surface-2)]">
                                        <span className="inline-flex items-center gap-1.5">
                                          <span
                                            className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                                              row.healthy
                                                ? "bg-[var(--ok)]"
                                                : "bg-[var(--bad)]"
                                            }`}
                                          />
                                          <span className="truncate">{row.name}</span>
                                        </span>
                                      </td>
                                      <td className="whitespace-nowrap px-2.5 py-2.5">
                                        <span className="rounded bg-[var(--surface-2)] px-1.5 py-0.5 font-mono text-[10px] uppercase text-[var(--muted)]">
                                          {row.protocol || "—"}
                                        </span>
                                      </td>
                                      {(result.selected_items || []).map((itemId) => (
                                        <td
                                          key={itemId}
                                          className="whitespace-nowrap px-2.5 py-2.5 tabular-nums"
                                        >
                                          <MetricCellView
                                            measurement={row.mMap.get(itemId)}
                                            peaks={columnPeaks}
                                          />
                                        </td>
                                      ))}
                                    </tr>
                                  ))}
                                </tbody>
                              </table>
                            </div>
                          </>
                        )}
                      </PagedList>
                    </>
                  )}
                </Card>
              )}
            </div>
          )}
        </div>

        {/* Single-Node Diagnostic Drawer with SpeedChart */}
        {drawerRow &&
          typeof document !== "undefined" &&
          createPortal(
            <div
              className="fixed inset-0 z-[75] flex justify-end bg-black/50 backdrop-blur-[2px]"
              onClick={() => setDrawerNodeId(null)}
            >
              <div
                role="dialog"
                aria-modal="true"
                aria-label={drawerRow.name}
                className="flex h-full w-full max-w-md flex-col border-l border-[var(--line)] bg-[var(--surface)] shadow-[var(--shadow-lg)]"
                onClick={(e) => e.stopPropagation()}
              >
                <div className="flex items-start justify-between gap-3 border-b border-[var(--line)] px-5 py-4">
                  <div className="min-w-0">
                    <h3 className="truncate text-base font-semibold text-[var(--ink)]">
                      {drawerRow.name}
                    </h3>
                    <div className="mt-1 flex flex-wrap items-center gap-2 text-xs text-[var(--muted)]">
                      {drawerRow.protocol && (
                        <Badge tone="neutral">
                          {drawerRow.protocol.toUpperCase()}
                        </Badge>
                      )}
                      <Badge tone={drawerRow.healthy ? "ok" : "bad"}>
                        {drawerRow.healthy ? t("正常") : t("存在异常")}
                      </Badge>
                      {activeResultBackend && (result?.backends?.length || 0) > 1 && (
                        <Badge tone="brand">
                          {result?.backend_names?.[activeResultBackend] ||
                            activeResultBackend}
                        </Badge>
                      )}
                    </div>
                  </div>
                  <button
                    type="button"
                    aria-label={t("关闭窗口")}
                    onClick={() => setDrawerNodeId(null)}
                    className="rounded-lg p-1.5 text-[var(--muted)] hover:bg-[var(--surface-2)]"
                  >
                    <X className="h-4 w-4" />
                  </button>
                </div>

                <div className="flex-1 space-y-3 overflow-y-auto p-5">
                  {drawerRow.entrances.length > 0 && (
                    <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/50 p-3">
                      <div className="text-[11px] font-semibold uppercase tracking-wide text-[var(--muted)]">
                        {t("入口归属")}
                      </div>
                      {drawerRow.entrances.map((ent, idx) => (
                        <div key={idx} className="mt-1 text-xs text-[var(--ink)]">
                          {ent.flag} {ent.region || ent.country} {ent.ip}{" "}
                          {ent.asn ? `· AS${ent.asn}` : ""} {ent.organization}
                        </div>
                      ))}
                    </div>
                  )}

                  <SpeedChart
                    download={drawerDownloadMeas}
                    upload={drawerUploadMeas}
                  />

                  {(result?.selected_items || []).map((itemId) => {
                    const m = drawerRow.mMap.get(itemId);
                    const cell = formatMetricCell(m);
                    const reason = readableReason(m);
                    const owner = failureOwnerLabel(m?.failure_owner);
                    const iq = m?.ip_quality;
                    return (
                      <div
                        key={itemId}
                        className="rounded-xl border border-[var(--line)] p-3.5"
                      >
                        <div className="flex items-center justify-between gap-2">
                          <span className="text-xs font-semibold text-[var(--ink)]">
                            {itemLabels.get(itemId) || itemId}
                          </span>
                          <div className="flex items-center gap-1.5">
                            {cell.badge && (
                              <Badge tone={cell.badgeTone || "neutral"}>
                                {cell.badge}
                              </Badge>
                            )}
                            <Badge tone={cell.tone}>{cell.text}</Badge>
                          </div>
                        </div>

                        {cell.hint && (
                          <div
                            className={`mt-1.5 text-[11px] font-medium ${
                              m?.unlock_relation === "cross_region"
                                ? "text-[var(--warn)]"
                                : "text-[var(--ok)]"
                            }`}
                          >
                            {cell.hint}
                          </div>
                        )}

                        {iq && (
                          <div className="mt-2 flex flex-wrap gap-1.5 text-[11px]">
                            {typeof iq.score === "number" && (
                              <Badge tone={cell.tone}>
                                {t("风险分")} {Math.round(iq.score)}/100
                              </Badge>
                            )}
                            {iq.ip_type && (
                              <Badge tone="neutral">
                                {formatIPType(iq.ip_type)}
                              </Badge>
                            )}
                            {iq.native === true && (
                              <Badge tone="ok">{t("原生 IP")}</Badge>
                            )}
                            {iq.native === false && (
                              <Badge tone="warn">{t("广播 IP")}</Badge>
                            )}
                            {iq.proxy && <Badge tone="warn">Proxy</Badge>}
                            {iq.vpn && <Badge tone="warn">VPN</Badge>}
                            {iq.tor && <Badge tone="bad">Tor</Badge>}
                            {(iq.tags || []).slice(0, 4).map((tag) => (
                              <Badge key={tag} tone="neutral">
                                {tag}
                              </Badge>
                            ))}
                          </div>
                        )}

                        {owner && (
                          <div className="mt-1.5 inline-flex items-center gap-1 text-[11px] font-medium text-[var(--warn)]">
                            <AlertTriangle className="h-3 w-3" />
                            {owner}
                          </div>
                        )}
                        {reason && (
                          <p className="mt-1 text-xs leading-relaxed text-[var(--ink-2)]">
                            {reason}
                          </p>
                        )}
                        {m?.network && (
                          <div className="mt-1.5 text-xs text-[var(--muted)]">
                            {m.network.flag} {m.network.region || m.network.country}{" "}
                            {m.network.ip}{" "}
                            {m.network.asn ? `· AS${m.network.asn}` : ""}{" "}
                            {m.network.organization}
                          </div>
                        )}
                      </div>
                    );
                  })}
                </div>
              </div>
            </div>,
            document.body
          )}

        {/* Shared Fullscreen PNG Lightbox */}
        <PngLightbox
          open={lightboxOpen && Boolean(pngUrl)}
          src={pngUrl}
          alt={t("检测报告")}
          title={invite.group_title || t("检测报告")}
          downloadName={`shione-invite-${cleanId.slice(0, 8)}-p${effectivePngPage}.png`}
          onClose={() => setLightboxOpen(false)}
          onCopy={copyPngImage}
          copying={copyingPng}
        />
      </InviteChrome>
    );
  }

  // ---------------------------------------------------------------------------
  // State 9: Active Guest Submission Form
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
    <div className="flex items-center gap-2.5">
      <button
        type="button"
        disabled={submitting || releasing}
        onClick={handleRelease}
        className="btn-secondary inline-flex shrink-0 items-center gap-1.5 rounded-xl px-3.5 py-2.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--bad)]"
      >
        {releasing ? (
          <Loader2 className="h-3.5 w-3.5 animate-spin" />
        ) : (
          <X className="h-3.5 w-3.5" />
        )}
        {t("放弃邀请")}
      </button>
      <button
        type="button"
        disabled={primaryDisabled}
        onClick={handleSubmit}
        className="btn-primary flex min-w-0 flex-1 items-center justify-center gap-2 rounded-xl px-4 py-2.5 text-sm font-semibold"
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
        {contextHero}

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
              <div className="grid grid-cols-2 gap-2">
                {invite.available_presets.map((p) => {
                  const key = `${p.kind}:${p.id}`;
                  const active = Boolean(selectedPresetKey) && selectedPresetKey === key;
                  return (
                    <button
                      key={key}
                      type="button"
                      onClick={() => selectInvitePreset(p)}
                      className={`flex items-start gap-3 rounded-xl border p-3 text-left transition-all ${
                        active
                          ? "border-[var(--brand)] bg-[var(--brand-soft)] shadow-xs"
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
                      {t("已选 {0} / {1}", selectedItems.length, offeredItems.filter((it) => it.enabled).length)}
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
                    <div className="relative">
                      <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-[var(--muted)]" />
                      <input
                        type="text"
                        value={itemSearch}
                        onChange={(e) => setItemSearch(e.target.value)}
                        placeholder={t("搜索检测项名称或 ID…")}
                        className="field-input py-1.5 pl-8 text-xs"
                      />
                    </div>

                    <div className="space-y-3">
                      {groupedOfferedItems.map(([cat, list]) => {
                        const enabledCount = list.filter((it) => it.enabled).length;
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
                                {enabledCount > 0 && pickedCount < enabledCount && (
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
                                const disabledReason =
                                  !item.enabled
                                    ? item.reason || item.description || t("当前邀请所选执行节点不支持此检测项")
                                    : item.description || "";
                                return (
                                  <button
                                    key={item.id}
                                    type="button"
                                    aria-pressed={checked}
                                    aria-disabled={!item.enabled && !checked ? true : undefined}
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
                      <AlertBanner tone="warn" title={t("请至少选择 1 个检测项")} />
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
                          {t("默认 ({0}T)", invite.speed?.default_download_threads || 1)}
                        </button>
                        {allowedThreadPresets(invite.speed?.max_download_threads).map((n) => (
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
                          {t("默认 ({0}T)", invite.speed?.default_upload_threads || 1)}
                        </button>
                        {allowedThreadPresets(invite.speed?.max_upload_threads).map((n) => (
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
          <div className="card-surface space-y-3 rounded-2xl px-4 py-3.5 sm:px-5">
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
          {/* Segmented mode switcher */}
          <div className="mb-3 flex items-center gap-1 rounded-xl bg-[var(--surface-2)] p-1">
            <button
              type="button"
              onClick={() => setInputMode("paste")}
              className={`flex flex-1 items-center justify-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-semibold transition-colors ${
                inputMode === "paste"
                  ? "bg-[var(--surface)] text-[var(--ink)] shadow-xs"
                  : "text-[var(--muted)] hover:text-[var(--ink)]"
              }`}
            >
              <FileText className="h-3.5 w-3.5" />
              {t("粘贴内容")}
            </button>
            <button
              type="button"
              onClick={() => setInputMode("file")}
              className={`flex flex-1 items-center justify-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-semibold transition-colors ${
                inputMode === "file"
                  ? "bg-[var(--surface)] text-[var(--ink)] shadow-xs"
                  : "text-[var(--muted)] hover:text-[var(--ink)]"
              }`}
            >
              <FileUp className="h-3.5 w-3.5" />
              {t("上传文件")}
            </button>
          </div>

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
                className="field-input min-h-[128px] resize-y font-mono text-xs leading-relaxed"
              />

              {inputSummary.isHTTPURL && (
                <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/60 px-3 py-2 text-xs">
                  <span className="text-[var(--ink-2)]">
                    {t("检测到 HTTP(S) 链接，解析方式：")}
                  </span>
                  <div className="flex items-center gap-1 rounded-lg bg-[var(--surface)] p-0.5">
                    <button
                      type="button"
                      onClick={() => setHttpKind("auto")}
                      className={`rounded-md px-2 py-1 text-[11px] font-medium ${
                        httpKind === "auto"
                          ? "bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                          : "text-[var(--muted)]"
                      }`}
                    >
                      {t("自动识别（订阅链接）")}
                    </button>
                    <button
                      type="button"
                      onClick={() => setHttpKind("share_links")}
                      className={`rounded-md px-2 py-1 text-[11px] font-medium ${
                        httpKind === "share_links"
                          ? "bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                          : "text-[var(--muted)]"
                      }`}
                    >
                      {t("按 HTTP 代理节点")}
                    </button>
                  </div>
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
              className={`rounded-xl border-2 border-dashed p-6 text-center transition-colors ${
                dragActive
                  ? "border-[var(--brand)] bg-[var(--brand-soft)]"
                  : "border-[var(--line-strong)] bg-[var(--surface-2)]/40 hover:border-[var(--brand-line)]"
              }`}
            >
              <div className="mx-auto mb-2.5 flex h-10 w-10 items-center justify-center rounded-xl bg-[var(--surface)] text-[var(--brand-ink)] shadow-xs">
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
                    className="btn-secondary mt-1 inline-flex items-center gap-1.5 rounded-xl px-3.5 py-1.5 text-xs font-medium"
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
        <section className="card-surface overflow-hidden rounded-2xl">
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
                className="flex w-full items-center justify-between gap-3 px-4 py-3.5 text-left transition-colors hover:bg-[var(--surface-2)]/50 sm:px-5"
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
                <div className="space-y-3 border-t border-[var(--line)] px-4 py-4 sm:px-5">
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
              {t("本次邀请名额尚未消耗，若发起人调整了锁定状态或执行节点，已自动同步最新配置，确认后即可重新预览。")}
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
              <div className="rounded-xl bg-[var(--surface-2)]/70 px-2.5 py-2">
                <div className="text-[11px] text-[var(--muted)]">
                  {t("识别条数")}
                </div>
                <div className="mt-0.5 text-sm font-bold text-[var(--ink)] tabular-nums">
                  {preview.recognized}
                </div>
              </div>
              <div className="rounded-xl bg-[var(--surface-2)]/70 px-2.5 py-2">
                <div className="text-[11px] text-[var(--muted)]">
                  {t("有效节点")}
                </div>
                <div className="mt-0.5 text-sm font-bold text-[var(--ok)] tabular-nums">
                  {preview.valid}
                </div>
              </div>
              <div className="rounded-xl bg-[var(--surface-2)]/70 px-2.5 py-2">
                <div className="text-[11px] text-[var(--muted)]">
                  {t("待测命中")}
                </div>
                <div className="mt-0.5 text-sm font-bold text-[var(--brand-ink)] tabular-nums">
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
                      {t("另有 {0} 条无效条目已自动跳过。", preview.invalid.length - 4)}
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
