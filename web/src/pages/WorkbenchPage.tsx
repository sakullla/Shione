import { DiagnosticPicker } from "@/components/DiagnosticPicker";
import {
  diagnosticVersions,
  diagnosticBackends,
  diagnosticBlock,
  diagnosticItems,
  diagnosticLabels,
  type DiagnosticMode,
} from "@/lib/diagnostics";
import {
  describeDiagnosticOfferDiff,
  reconcileSelectedNodeIds,
  resolvePreviewSubsetSelection,
} from "@/lib/inviteSync";
import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  AlertTriangle,
  BookmarkPlus,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Eye,
  Gauge,
  Globe,
  Layers,
  Loader2,
  Pin,
  Play,
  Radio,
  Save,
  Server,
  Shield,
  SlidersHorizontal,
  Sparkles,
  X,
  Zap,
} from "lucide-react";
import { getLang, t } from "@/i18n";
import { notifyActiveTasksChanged, useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import {
  api,
  apiDel,
  apiPost,
  apiPut,
  ApiError,
  extractUnavailableItems,
  formatItemLabel,
  formatUnavailableItemsMessage,
} from "@/lib/api";
import { detectInputSummary, formatBytes, MiB } from "@/lib/format";
import { navigateTo, parseLocation } from "@/lib/router";
import {
  backendNotice,
  itemAvailability,
  resolveInitialWorkbenchSelection,
} from "@/lib/itemAvailability";
import { combineEffectiveSpeed } from "@/lib/speedEffective";
import {
  AlertBanner,
  Badge,
  Card,
  EmptyState,
  Modal,
  SearchInput,
  SegmentedControl,
  Skeleton,
  Toggle,
} from "@/components/ui";
import { InputCanvas } from "@/components/workbench/InputCanvas";
import { SubscriptionInfoCard } from "@/components/workbench/SubscriptionInfoCard";
import { BackendSelectorBar } from "@/components/workbench/BackendSelectorBar";
import { TestItemsBar } from "@/components/workbench/TestItemsBar";
import { AdvancedDrawer } from "@/components/workbench/AdvancedDrawer";
import { RecentTasksBar } from "@/components/workbench/RecentTasksBar";
import { FlagText } from "@/components/FlagText";
import type {
  BackendDispatchMode,
  CatalogView,
  GroupManageView,
  GroupPolicy,
  NodeFilter,
  NodeInfo,
  PreviewResponse,
  Rule,
  SubInfoResponse,
  Subscription,
  SubscriptionInput,
  SubscriptionListResponse,
  SubscriptionSourceKind,
  SubscriptionUserInfo,
  TaskParams,
  TaskStatus,
  TestItem,
  UserPreferences,
} from "@/types/api";

const MAX_INPUT_BYTES = 16 * MiB;

function detectMacPlatform(): boolean {
  if (typeof navigator === "undefined") return false;
  const plat =
    (navigator as Navigator & { userAgentData?: { platform?: string } })
      .userAgentData?.platform ||
    navigator.platform ||
    navigator.userAgent ||
    "";
  return /mac|iphone|ipad|ipod/i.test(plat);
}

function parseCommaList(raw: string): string[] {
  return raw
    .split(/[,，\n]/)
    .map((s) => s.trim())
    .filter(Boolean);
}

function validateRegex(pattern: string): string {
  const clean = pattern.trim();
  if (!clean) return "";
  // Normalize Go RE2 inline flags (e.g. (?i), (?-i), (?imsU-imsU:...)) before JS RegExp check.
  const normalized = clean
    .replace(/\(\?(?:[imsU]+(?:-[imsU]+)?|-[imsU]+)\)/g, "")
    .replace(/\(\?(?:[imsU]*(?:-[imsU]+)?):/g, "(?:");
  try {
    new RegExp(normalized);
    return "";
  } catch (e) {
    return e instanceof Error ? e.message : t("正则表达式语法无效");
  }
}

function scenarioPresetIcon(id: string): React.ReactNode {
  switch (id) {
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
      return <Sparkles className="h-3.5 w-3.5" />;
  }
}

function guessSubscriptionName(raw: string, fileName: string): string {
  if (fileName.trim()) {
    return fileName.replace(/\.[^.]+$/, "").slice(0, 60);
  }
  const trimmed = raw.trim();
  if (/^https?:\/\/\S+$/i.test(trimmed)) {
    try {
      const host = new URL(trimmed).hostname;
      if (host) return host.slice(0, 60);
    } catch {
      // ignore
    }
  }
  return "";
}

function guessSubscriptionKind(
  raw: string,
  httpKind: "auto" | "share_links" = "auto"
): SubscriptionSourceKind {
  const trimmed = raw.trim();
  if (/^https?:\/\/\S+$/i.test(trimmed) && !trimmed.includes("\n")) {
    return httpKind === "share_links" ? "share_links" : "url";
  }
  if (/^\s*proxies\s*:/m.test(trimmed)) {
    return "native_yaml";
  }
  return "share_links";
}

export function WorkbenchPage({
  draftKey,
  ruleKey,
  subscriptionId,
}: {
  draftKey?: string;
  ruleKey?: string;
  subscriptionId?: string;
}) {
  const {
    account,
    groups,
    activeGroup,
    canManageGroup,
    continuationId,
    clearContinuation,
    setActiveGroup,
  } = useApp();
  const { toast, confirm } = useToast();

  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [catalog, setCatalog] = useState<CatalogView | null>(null);
  const [recentTasks, setRecentTasks] = useState<TaskStatus[]>([]);
  const [retestingTaskId, setRetestingTaskId] = useState<string | null>(null);

  // Draft bookmark view (legacy #draft/:id or ?draft=N)
  const [loadedDraft, setLoadedDraft] = useState<PreviewResponse | null>(null);
  const [draftSubmitting, setDraftSubmitting] = useState(false);

  // Source input & Subscription library state
  const [inputText, setInputText] = useState("");
  const [fileName, setFileName] = useState("");
  const [httpKind, setHttpKind] = useState<"auto" | "share_links">("auto");
  const [subscriptions, setSubscriptions] = useState<Subscription[]>([]);
  const [canManageSubs, setCanManageSubs] = useState(true);
  const [linkedSubscription, setLinkedSubscription] =
    useState<Subscription | null>(null);
  const [linkedSourceText, setLinkedSourceText] = useState("");
  const [protectedSubscription, setProtectedSubscription] = useState(false);
  const [loadingSubId, setLoadingSubId] = useState<string | null>(null);

  // Quick Save to Subscription Library modal
  const [saveSubModalOpen, setSaveSubModalOpen] = useState(false);
  const [saveSubName, setSaveSubName] = useState("");
  const [saveSubTags, setSaveSubTags] = useState("");
  const [saveSubNote, setSaveSubNote] = useState("");
  const [saveSubError, setSaveSubError] = useState("");
  const [savingSub, setSavingSub] = useState(false);

  // Selection state (presets, saved rules, items, backends)
  const [activePresetId, setActivePresetId] = useState<string>("");
  const [editingRuleId, setEditingRuleId] = useState<string>("");
  const [ruleModified, setRuleModified] = useState(false);
  const [defaultItemsSource, setDefaultItemsSource] = useState<string>("preset");
  const [selectionMode, setSelectionMode] = useState<string>("manual_required");
  const [pinnedOfflineNames, setPinnedOfflineNames] = useState<string[]>([]);
  const [selectedItems, setSelectedItems] = useState<string[]>([]);
  const [selectedBackends, setSelectedBackends] = useState<string[]>([]);

  // Collapsible advanced drawer (filter + execution params) with persistent tab
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [advancedTab, setAdvancedTab] = useState<"filter" | "params">("filter");
  const isMac = useMemo(detectMacPlatform, []);

  // Filter state
  const [includeText, setIncludeText] = useState("");
  const [excludeText, setExcludeText] = useState("");
  const [includeRegex, setIncludeRegex] = useState("");
  const [excludeRegex, setExcludeRegex] = useState("");
  const [selectedProtocols, setSelectedProtocols] = useState<string[]>([]);

  // Execution params
  const [downloadSec, setDownloadSec] = useState<string>("");
  const [uploadSec, setUploadSec] = useState<string>("");
  const [downloadThreads, setDownloadThreads] = useState<string>("");
  const [uploadThreads, setUploadThreads] = useState<string>("");
  const [perNodeDlMiB, setPerNodeDlMiB] = useState<string>("");
  const [perNodeUlMiB, setPerNodeUlMiB] = useState<string>("");
  const [concurrency, setConcurrency] = useState<string>("");
  const [singleTimeout, setSingleTimeout] = useState<string>("");
  const [scriptTimeout, setScriptTimeout] = useState<string>("");
  const [sortBy, setSortBy] = useState<string>("");
  const [backendMode, setBackendMode] = useState<BackendDispatchMode>("parallel");
  const [ephemeral, setEphemeral] = useState(false);

  // Subscription traffic/expiry overview
  const [subInfo, setSubInfo] = useState<SubscriptionUserInfo | null>(null);
  const [subInfoSource, setSubInfoSource] = useState("");
  const [subInfoLoading, setSubInfoLoading] = useState(false);

  // Optional non-blocking preview & advanced diagnostic state
  const [diagnostic, setDiagnostic] = useState<DiagnosticMode>("");
  const [diagnosticOpen, setDiagnosticOpen] = useState(false);
  const [diagnosticConflictNotice, setDiagnosticConflictNotice] = useState("");
  const diagnosticHosts = diagnosticBackends(selectedBackends, catalog?.backends, catalog?.items, catalog?.backend_items);
  const diagnosticKey = diagnostic ? JSON.stringify(diagnosticVersions(diagnosticHosts)) : "";
  const [preview, setPreview] = useState<PreviewResponse | null>(null);
  const [previewConfigKey, setPreviewConfigKey] = useState<string>("");
  const [previewing, setPreviewing] = useState(false);
  const [candidateNodes, setCandidateNodes] = useState<NodeInfo[]>([]);
  const [candidateSourceKey, setCandidateSourceKey] = useState<string>("");
  const [selectedNodeIds, setSelectedNodeIds] = useState<string[]>([]);
  const [candidateNotice, setCandidateNotice] = useState<string>("");
  const [previewSearch, setPreviewSearch] = useState("");
  const [previewProtoFilter, setPreviewProtoFilter] = useState<string>("");
  const [previewExpanded, setPreviewExpanded] = useState(false);

  // Launch state & inline diagnostics
  const [submitting, setSubmitting] = useState(false);
  const [launchError, setLaunchError] = useState("");
  const [diagnostics, setDiagnostics] = useState<Record<string, unknown> | null>(
    null
  );

  // Save as Preset (Rule) modal — supports both in-place update and save-as-new
  const [saveModalOpen, setSaveModalOpen] = useState(false);
  const [saveMode, setSaveMode] = useState<"update" | "create">("create");
  const [ruleName, setRuleName] = useState("");
  const [ruleDesc, setRuleDesc] = useState("");
  const [ruleDefault, setRuleDefault] = useState(false);
  const [savingRule, setSavingRule] = useState(false);

  // Save Space Default modal (default_items + optional default_backends)
  const [spaceDefaultModalOpen, setSpaceDefaultModalOpen] = useState(false);
  const [pinDefaultBackends, setPinDefaultBackends] = useState(false);
  const [savingSpaceDefault, setSavingSpaceDefault] = useState(false);

  const canSaveRule = !activeGroup || canManageGroup;

  const applyRuleToState = useCallback((rule: Rule, cat?: CatalogView | null) => {
    setEditingRuleId(rule.id);
    setRuleModified(false);
    setActivePresetId("");
    if (rule.items?.length) setSelectedItems(rule.items);
    if (rule.backends?.length) {
      const validOnline = cat
        ? rule.backends.filter((id) =>
            (cat.backends ?? []).some(
              (b) => b.id === id && b.state !== "offline"
            )
          )
        : rule.backends;
      if (validOnline.length) setSelectedBackends(validOnline);
    }
    setIncludeText((rule.filter?.include || []).join(", "));
    setExcludeText((rule.filter?.exclude || []).join(", "));
    setIncludeRegex(rule.filter?.include_regex || "");
    setExcludeRegex(rule.filter?.exclude_regex || "");
    setSelectedProtocols(rule.filter?.protocols || []);
    setDownloadSec(
      rule.params?.download_seconds ? String(rule.params.download_seconds) : ""
    );
    setUploadSec(
      rule.params?.upload_seconds ? String(rule.params.upload_seconds) : ""
    );
    setDownloadThreads(
      rule.params?.download_threads ? String(rule.params.download_threads) : ""
    );
    setUploadThreads(
      rule.params?.upload_threads ? String(rule.params.upload_threads) : ""
    );
    setConcurrency(
      rule.params?.concurrency ? String(rule.params.concurrency) : ""
    );
    setSingleTimeout(
      rule.params?.single_timeout_seconds
        ? String(rule.params.single_timeout_seconds)
        : ""
    );
    setScriptTimeout(
      rule.params?.script_timeout_seconds
        ? String(rule.params.script_timeout_seconds)
        : ""
    );
    setSortBy(rule.sort_by || rule.params?.sort_by || "");
    setBackendMode(
      rule.params?.backend_mode === "serial" ||
        rule.params?.backend_mode === "pipeline"
        ? rule.params.backend_mode
        : "parallel"
    );
    setPerNodeDlMiB(
      rule.per_node_limit?.download_bytes
        ? String(Math.round(rule.per_node_limit.download_bytes / MiB))
        : ""
    );
    setPerNodeUlMiB(
      rule.per_node_limit?.upload_bytes
        ? String(Math.round(rule.per_node_limit.upload_bytes / MiB))
        : ""
    );
  }, []);

  const resetFilterAndParamOverrides = useCallback(() => {
    setIncludeText("");
    setExcludeText("");
    setIncludeRegex("");
    setExcludeRegex("");
    setSelectedProtocols([]);
    setDownloadSec("");
    setUploadSec("");
    setDownloadThreads("");
    setUploadThreads("");
    setPerNodeDlMiB("");
    setPerNodeUlMiB("");
    setConcurrency("");
    setSingleTimeout("");
    setScriptTimeout("");
    setBackendMode("parallel");
    setEphemeral(false);
  }, []);

  const workspaceRequest = useRef(0);
  const subLoadRequest = useRef(0);
  const previewRequest = useRef(0);
  const previewLock = useRef(false);
  const launchLock = useRef(false);
  const [unconfirmed, setUnconfirmed] = useState(false);

  const applySubscriptionDefaults = useCallback(
    (sub: Subscription, cat: CatalogView | null) => {
      if (!cat) return;
      const onlineIds = new Set(
        (cat.backends || [])
          .filter((b) => b.state !== "offline")
          .map((b) => b.id)
      );
      if (sub.default_rule_id) {
        const matchedRule = (cat.rules || []).find(
          (r) => r.id === sub.default_rule_id
        );
        if (matchedRule) {
          applyRuleToState(matchedRule, cat);
          return;
        }
      }
      if (sub.default_backends && sub.default_backends.length > 0) {
        const valid = sub.default_backends.filter((id) => onlineIds.has(id));
        if (valid.length > 0) setSelectedBackends(valid);
      }
      if (sub.default_items && sub.default_items.length > 0) {
        setSelectedItems(sub.default_items);
        setActivePresetId("");
        setEditingRuleId("");
        setRuleModified(false);
      } else if (sub.default_preset_id) {
        const p = (cat.quick_presets || []).find(
          (x) => x.id === sub.default_preset_id
        );
        if (p) {
          setActivePresetId(p.id);
          setEditingRuleId("");
          setRuleModified(false);
          setSelectedItems(p.items || []);
          if (p.sort_by !== undefined) setSortBy(p.sort_by || "");
        }
      }
    },
    [applyRuleToState]
  );

  const loadSubscriptionIntoWorkbench = useCallback(
    async (sub: Subscription, catOverride?: CatalogView | null) => {
      const wsReq = workspaceRequest.current;
      const subReq = ++subLoadRequest.current;
      const cat = catOverride ?? catalog;
      setLaunchError("");
      setDiagnostics(null);
      previewRequest.current++;
      previewLock.current = false;
      setPreviewing(false);
      setPreview(null);
      setPreviewConfigKey("");
      setCandidateNodes([]);
      setCandidateSourceKey("");
      setSelectedNodeIds([]);
      setCandidateNotice("");

      if (!sub.can_edit) {
        setLoadingSubId(null);
        setLinkedSubscription(sub);
        setLinkedSourceText("");
        setProtectedSubscription(true);
        setInputText("");
        setFileName("");
        setHttpKind("auto");
        setDiagnostic("");
        setDiagnosticOpen(false);
        setSubInfo(sub.sub_info || null);
        setSubInfoSource(sub.source_preview || "");
        applySubscriptionDefaults(sub, cat);
        toast(t("已载入群受保护订阅「{0}」。", sub.name), "ok");
        return;
      }

      setLoadingSubId(sub.id);
      try {
        const full = await api<Subscription>(
          `/v1/subscriptions/${encodeURIComponent(sub.id)}?include_source=1`
        );
        if (
          wsReq !== workspaceRequest.current ||
          subReq !== subLoadRequest.current
        ) {
          return;
        }
        const src = full.source || "";
        setLinkedSubscription(full);
        setLinkedSourceText(src);
        setProtectedSubscription(false);
        setInputText(src);
        setFileName("");
        setHttpKind(full.source_kind === "share_links" ? "share_links" : "auto");
        setSubInfo(full.sub_info || null);
        setSubInfoSource(full.source_preview || "");
        applySubscriptionDefaults(full, cat);
        toast(t("已载入订阅「{0}」。", full.name), "ok");
      } catch (err) {
        if (
          wsReq !== workspaceRequest.current ||
          subReq !== subLoadRequest.current
        ) {
          return;
        }
        toast(
          err instanceof Error ? err.message : t("无法载入该订阅源内容。"),
          "error"
        );
      } finally {
        if (
          wsReq === workspaceRequest.current &&
          subReq === subLoadRequest.current
        ) {
          setLoadingSubId(null);
        }
      }
    },
    [applySubscriptionDefaults, catalog, toast]
  );

  const loadData = useCallback(async () => {
    const request = ++workspaceRequest.current;
    subLoadRequest.current++;
    setLoadingSubId(null);
    setHttpKind("auto");
    previewRequest.current++;
    previewLock.current = false;
    setPreviewing(false);
    setUnconfirmed(false);
    setLoading(true);
    setLoadError("");
    setLoadedDraft(null);
    // Clear previous space's preview, errors, and diagnostics so switching
    // activeGroup can never reuse another space's draft_id or stale state.
    setDiagnostic("");
    setDiagnosticOpen(false);
    setDiagnosticConflictNotice("");
    setPreview(null);
    setPreviewConfigKey("");
    setCandidateNodes([]);
    setCandidateSourceKey("");
    setSelectedNodeIds([]);
    setCandidateNotice("");
    setPreviewSearch("");
    setPreviewProtoFilter("");
    setPreviewExpanded(false);
    setSubInfo(null);
    setSubInfoSource("");
    setLinkedSubscription(null);
    setLinkedSourceText("");
    setProtectedSubscription(false);
    setSaveSubModalOpen(false);
    setLaunchError("");
    setDiagnostics(null);
    try {
      const qs = activeGroup
        ? `?group_id=${encodeURIComponent(activeGroup)}`
        : "";
      const [cat, tasksRes, subRes] = await Promise.all([
        api<CatalogView>(`/v1/catalog${qs}`),
        api<{ tasks: TaskStatus[] }>(`/v1/tasks${qs}`).catch(() => ({
          tasks: [],
        })),
        api<SubscriptionListResponse>(`/v1/subscriptions${qs}`).catch(() => ({
          subscriptions: [],
          can_manage: !activeGroup || canManageGroup,
          zero_retention: false,
          retention_days: 7,
        })),
      ]);
      if (request !== workspaceRequest.current) return;
      setCatalog(cat);
      setRecentTasks((tasksRes.tasks || []).slice(0, 5));
      const subList = Array.isArray(subRes.subscriptions)
        ? subRes.subscriptions
        : [];
      setSubscriptions(subList);
      setCanManageSubs(Boolean(subRes.can_manage));

      const initial = resolveInitialWorkbenchSelection(cat);
      setSelectedBackends(initial.backends);
      setSelectionMode(initial.selectionMode);
      setPinnedOfflineNames(initial.pinnedOfflineNames);
      setDefaultItemsSource(initial.itemsSource);

      if (draftKey) {
        resetFilterAndParamOverrides();
        const resolved = await api<{ resource: PreviewResponse }>(
          `/v1/workspace/draft/${encodeURIComponent(draftKey)}`
        );
        if (request !== workspaceRequest.current) return;
        setLoadedDraft(resolved.resource);
      } else if (ruleKey) {
        resetFilterAndParamOverrides();
        const resolved = await api<{ resource: Rule }>(
          `/v1/workspace/rule/${encodeURIComponent(ruleKey)}`
        );
        if (request !== workspaceRequest.current) return;
        applyRuleToState(resolved.resource, cat);
      } else if (initial.activeRuleId) {
        const matchedRule = (cat.rules || []).find(
          (r) => r.id === initial.activeRuleId
        );
        if (matchedRule) {
          applyRuleToState(matchedRule, cat);
          // Respect R1 multi-backend explicit selection policy even if a legacy rule had backends
          setSelectedBackends(initial.backends);
        } else {
          resetFilterAndParamOverrides();
          setSelectedItems(initial.items);
          setActivePresetId(initial.activePresetId);
          setEditingRuleId("");
          setRuleModified(false);
          setSortBy(initial.sortBy);
        }
      } else {
        resetFilterAndParamOverrides();
        setSelectedItems(initial.items);
        setActivePresetId(initial.activePresetId);
        setEditingRuleId("");
        setRuleModified(false);
        setSortBy(initial.sortBy);
      }

      const requestedSubId = (
        subscriptionId ||
        parseLocation().subscriptionId ||
        ""
      ).trim();
      if (requestedSubId && !draftKey) {
        const foundSub = subList.find((s) => s.id === requestedSubId);
        if (foundSub) {
          if (!foundSub.can_edit) {
            setLinkedSubscription(foundSub);
            setLinkedSourceText("");
            setProtectedSubscription(true);
            setInputText("");
            setSubInfo(foundSub.sub_info || null);
            setSubInfoSource(foundSub.source_preview || "");
            applySubscriptionDefaults(foundSub, cat);
          } else {
            try {
              const full = await api<Subscription>(
                `/v1/subscriptions/${encodeURIComponent(foundSub.id)}?include_source=1`
              );
              if (request !== workspaceRequest.current) return;
              const src = full.source || "";
              setLinkedSubscription(full);
              setLinkedSourceText(src);
              setProtectedSubscription(false);
              setInputText(src);
              setFileName("");
              setHttpKind(
                full.source_kind === "share_links" ? "share_links" : "auto"
              );
              setSubInfo(full.sub_info || null);
              setSubInfoSource(full.source_preview || "");
              applySubscriptionDefaults(full, cat);
            } catch {
              // ignore fetch failure and leave workbench editable
            }
          }
        }
      }
    } catch (err) {
      if (request !== workspaceRequest.current) return;
      setLoadError(
        err instanceof Error ? err.message : t("无法加载测速工作台数据。")
      );
    } finally {
      if (request === workspaceRequest.current) setLoading(false);
    }
  }, [
    activeGroup,
    applyRuleToState,
    applySubscriptionDefaults,
    canManageGroup,
    draftKey,
    resetFilterAndParamOverrides,
    ruleKey,
    subscriptionId,
  ]);

  useEffect(() => {
    loadData();
    return () => {
      workspaceRequest.current++;
      subLoadRequest.current++;
      previewRequest.current++;
    };
  }, [loadData]);

  // Derived states
  const inputSummary = useMemo(() => detectInputSummary(inputText), [inputText]);
  const inputByteSize = useMemo(
    () => new Blob([inputText]).size,
    [inputText]
  );
  const inputTooLarge = inputByteSize > MAX_INPUT_BYTES;

  const includeRegexErr = useMemo(
    () => validateRegex(includeRegex),
    [includeRegex]
  );
  const excludeRegexErr = useMemo(
    () => validateRegex(excludeRegex),
    [excludeRegex]
  );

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
  const showBandwidthParams = hasDownloadItem || hasUploadItem;

  const currentFilter = useMemo<NodeFilter>(() => {
    const f: NodeFilter = {};
    const inc = parseCommaList(includeText);
    const exc = parseCommaList(excludeText);
    if (inc.length) f.include = inc;
    if (exc.length) f.exclude = exc;
    if (includeRegex.trim()) f.include_regex = includeRegex.trim();
    if (excludeRegex.trim()) f.exclude_regex = excludeRegex.trim();
    if (selectedProtocols.length) f.protocols = selectedProtocols;
    return f;
  }, [includeText, excludeText, includeRegex, excludeRegex, selectedProtocols]);

  const hasActiveFilters = Boolean(
    includeText.trim() ||
      excludeText.trim() ||
      includeRegex.trim() ||
      excludeRegex.trim() ||
      selectedProtocols.length > 0
  );

  const effectiveSpeed = useMemo(
    () =>
      combineEffectiveSpeed(
        selectedBackends,
        catalog?.speed?.backends || catalog?.backend_speed,
        catalog?.speed?.combined
      ),
    [selectedBackends, catalog]
  );

  const currentParams = useMemo<TaskParams>(() => {
    const p: TaskParams = {};
    if (hasDownloadItem && Number(downloadSec) > 0) {
      p.download_seconds = Math.floor(Number(downloadSec));
    }
    if (hasUploadItem && Number(uploadSec) > 0) {
      p.upload_seconds = Math.floor(Number(uploadSec));
    }
    if (hasDownloadItem && Number(downloadThreads) > 0) {
      p.download_threads = Math.floor(Number(downloadThreads));
    }
    if (hasUploadItem && Number(uploadThreads) > 0) {
      p.upload_threads = Math.floor(Number(uploadThreads));
    }
    if (Number(concurrency) > 0) {
      p.concurrency = Math.floor(Number(concurrency));
    }
    if (Number(singleTimeout) > 0) {
      p.single_timeout_seconds = Math.floor(Number(singleTimeout));
    }
    if (Number(scriptTimeout) > 0) {
      p.script_timeout_seconds = Math.floor(Number(scriptTimeout));
    }
    if (sortBy) {
      p.sort_by = sortBy;
    }
    if (
      selectedBackends.length >= 2 &&
      (backendMode === "serial" || backendMode === "pipeline")
    ) {
      p.backend_mode = backendMode;
    }
    return p;
  }, [
    hasDownloadItem,
    downloadSec,
    downloadThreads,
    hasUploadItem,
    uploadSec,
    uploadThreads,
    concurrency,
    singleTimeout,
    scriptTimeout,
    sortBy,
    selectedBackends.length,
    backendMode,
  ]);

  const currentPerNodeLimit = useMemo(() => {
    if (!showBandwidthParams) return undefined;
    const dl =
      hasDownloadItem && Number(perNodeDlMiB) > 0
        ? Math.round(Number(perNodeDlMiB) * MiB)
        : 0;
    const ul =
      hasUploadItem && Number(perNodeUlMiB) > 0
        ? Math.round(Number(perNodeUlMiB) * MiB)
        : 0;
    if (dl <= 0 && ul <= 0) return undefined;
    return { download_bytes: dl, upload_bytes: ul };
  }, [
    showBandwidthParams,
    hasDownloadItem,
    perNodeDlMiB,
    hasUploadItem,
    perNodeUlMiB,
  ]);

  const currentConfigKey = useMemo(
    () =>
      JSON.stringify({
        activeGroup: activeGroup || "",
        inputText,
        fileName,
        httpKind,
        diagnostic, diagnosticKey,
        selectedItems: [...selectedItems].sort(),
        selectedBackends: [...selectedBackends].sort(),
        currentFilter,
        currentParams,
        currentPerNodeLimit,
        ephemeral,
      }),
    [
      activeGroup,
      inputText,
      fileName,
      httpKind,
      diagnostic, diagnosticKey,
      selectedItems,
      selectedBackends,
      currentFilter,
      currentParams,
      currentPerNodeLimit,
      ephemeral,
    ]
  );

  useEffect(() => {
    if (!launchError) return;
    document.getElementById("workbench-feedback")?.scrollIntoView({ block: "nearest" });
  }, [launchError]);

  const candidatePoolKey = useMemo(
    () =>
      JSON.stringify({
        activeGroup: activeGroup || "",
        inputText,
        fileName,
        httpKind,
        currentFilter,
      }),
    [activeGroup, inputText, fileName, httpKind, currentFilter]
  );

  useEffect(() => {
    if (candidateSourceKey && candidateSourceKey !== candidatePoolKey) {
      setCandidateNodes([]);
      setCandidateSourceKey("");
      setSelectedNodeIds([]);
      setCandidateNotice("");
    }
  }, [candidatePoolKey, candidateSourceKey]);

  const activeCandidateNodes = useMemo(
    () => (candidateSourceKey === candidatePoolKey ? candidateNodes : []),
    [candidateNodes, candidateSourceKey, candidatePoolKey]
  );

  const effectiveSelectedIds = useMemo(
    () => reconcileSelectedNodeIds(activeCandidateNodes, selectedNodeIds),
    [activeCandidateNodes, selectedNodeIds]
  );

  const isSubsetSelected =
    activeCandidateNodes.length > 0 &&
    effectiveSelectedIds.length > 0 &&
    effectiveSelectedIds.length < activeCandidateNodes.length;

  const diagnosticMaxNodes = useMemo(() => {
    const limits = diagnosticHosts
      .filter((b) => b.diagnostics && !b.diagnostics.unavailable && b.state !== "offline")
      .map((b) => b.diagnostics!.max_nodes)
      .filter((n) => typeof n === "number" && n > 0);
    return limits.length > 0 ? Math.min(...limits) : undefined;
  }, [diagnosticHosts]);

  const latestConfigKey = useRef(currentConfigKey);
  latestConfigKey.current = currentConfigKey;
  const previewStale = Boolean(preview && previewConfigKey !== currentConfigKey);

  const previewMatchesSelectedNodes = useMemo(() => {
    if (!preview || previewStale || (preview.group_id || "") !== (activeGroup || "")) {
      return false;
    }
    if (activeCandidateNodes.length === 0) return true;
    const previewNodes = preview.nodes || [];
    if (previewNodes.length !== effectiveSelectedIds.length) return false;
    return previewNodes.every((n, i) => n.instance_id === effectiveSelectedIds[i]);
  }, [preview, previewStale, activeGroup, activeCandidateNodes.length, effectiveSelectedIds]);

  const effectiveNodeCount = useMemo(() => {
    if (activeCandidateNodes.length > 0) return effectiveSelectedIds.length;
    if (!previewStale && preview) return preview.filtered;
    return undefined;
  }, [activeCandidateNodes.length, effectiveSelectedIds.length, previewStale, preview]);

  const workbenchDiagnosticBlocked = diagnostic
    ? diagnosticBlock(diagnostic, diagnosticHosts, selectedItems, effectiveNodeCount)
    : "";

  const previewNodesSource = useMemo(
    () => (activeCandidateNodes.length > 0 ? activeCandidateNodes : preview?.nodes || []),
    [activeCandidateNodes, preview]
  );

  const previewProtocols = useMemo(() => {
    if (!previewNodesSource.length) return [];
    const counts = new Map<string, number>();
    for (const n of previewNodesSource) {
      const proto = (n.protocol || "unknown").toLowerCase();
      counts.set(proto, (counts.get(proto) || 0) + 1);
    }
    return Array.from(counts.entries()).sort((a, b) => b[1] - a[1]);
  }, [previewNodesSource]);

  const advancedOverrideCount = useMemo(() => {
    let count = 0;
    const activePreset = catalog?.quick_presets?.find(
      (p) => p.id === activePresetId
    );
    const activeRule = catalog?.rules?.find((r) => r.id === editingRuleId);
    const baselineSort = activePreset
      ? activePreset.sort_by || ""
      : activeRule
        ? activeRule.sort_by || activeRule.params?.sort_by || ""
        : "";
    if (hasActiveFilters) count++;
    if (
      (hasDownloadItem && (downloadSec || downloadThreads)) ||
      (hasUploadItem && (uploadSec || uploadThreads)) ||
      (showBandwidthParams && (perNodeDlMiB || perNodeUlMiB)) ||
      concurrency ||
      singleTimeout ||
      scriptTimeout ||
      sortBy !== baselineSort ||
      (selectedBackends.length >= 2 && backendMode !== "parallel")
    ) {
      count++;
    }
    if (ephemeral) count++;
    return count;
  }, [
    catalog,
    hasActiveFilters,
    hasDownloadItem,
    downloadSec,
    downloadThreads,
    hasUploadItem,
    uploadSec,
    uploadThreads,
    showBandwidthParams,
    perNodeDlMiB,
    perNodeUlMiB,
    concurrency,
    singleTimeout,
    scriptTimeout,
    sortBy,
    selectedBackends.length,
    backendMode,
    ephemeral,
    activePresetId,
    editingRuleId,
  ]);

  const onlineBackends = useMemo(
    () => (catalog?.backends || []).filter((b) => b.state !== "offline"),
    [catalog]
  );

  const itemsById = useMemo(
    () => new Map((catalog?.items ?? []).map((i) => [i.id, i])),
    [catalog]
  );

  const itemLabelsById = useMemo(
    () => new Map((catalog?.items ?? []).map((i) => [i.id, i.label])),
    [catalog]
  );

  function availabilityOf(item: TestItem) {
    return itemAvailability(item, selectedBackends, catalog?.backend_items, t);
  }

  const unavailableSelected = useMemo(() => {
    return selectedItems.filter((id) => {
      const item = itemsById.get(id);
      return item
        ? !itemAvailability(item, selectedBackends, catalog?.backend_items, t)
            .available
        : false;
    });
  }, [itemsById, selectedItems, selectedBackends, catalog?.backend_items]);

  const noBackendNotice = useMemo(
    () =>
      catalog
        ? backendNotice(
            catalog.backend_state,
            onlineBackends.length > 0,
            {
              inGroup: Boolean(activeGroup),
              canManageGroup,
              instanceAdmin: account?.role === "admin",
            },
            t
          )
        : null,
    [catalog, onlineBackends.length, activeGroup, canManageGroup, account?.role]
  );

  function onItemClick(item: TestItem, checked: boolean) {
    const avail = availabilityOf(item);
    if (!avail.available && !checked) {
      toast(avail.reason || t("所选测速后端不支持此检测项"), "warn");
      return;
    }
    setActivePresetId("");
    if (editingRuleId) setRuleModified(true);
    setSelectedItems((prev) =>
      prev.includes(item.id)
        ? prev.filter((x) => x !== item.id)
        : [...prev, item.id]
    );
  }

  function handleSelectCategoryAll(list: TestItem[]) {
    const addIds = list.map((it) => it.id);
    if (addIds.length === 0) return;
    setActivePresetId("");
    if (editingRuleId) setRuleModified(true);
    setSelectedItems((prev) => Array.from(new Set([...prev, ...addIds])));
  }

  function handleClearCategory(list: TestItem[]) {
    const removeSet = new Set(list.map((it) => it.id));
    setActivePresetId("");
    if (editingRuleId) setRuleModified(true);
    setSelectedItems((prev) => prev.filter((id) => !removeSet.has(id)));
  }

  function handleFile(file: File) {
    if (file.size > MAX_INPUT_BYTES) {
      toast(t("文件体积超过 16 MiB 上限，请精简后再试。"), "error");
      return;
    }
    const reader = new FileReader();
    reader.onload = () => {
      setInputText(String(reader.result || ""));
      setFileName(file.name);
      setLaunchError("");
      setDiagnostics(null);
    };
    reader.readAsText(file);
  }

  async function pasteFromClipboard() {
    if (!navigator.clipboard?.readText) {
      toast(t("当前浏览器不支持一键读取剪贴板，请直接在输入框按 Ctrl+V 粘贴。"), "info");
      return;
    }
    try {
      const clip = await navigator.clipboard.readText();
      if (!clip.trim()) {
        toast(t("剪贴板为空。"), "info");
        return;
      }
      setInputText(clip);
      if (fileName) setFileName("");
      setLaunchError("");
      setDiagnostics(null);
      toast(t("已从剪贴板粘贴节点来源。"), "ok");
    } catch {
      toast(t("无法读取剪贴板权限，请直接在输入框按 Ctrl+V 粘贴。"), "info");
    }
  }

  function filterPresetItemsForBackends(
    presetItems: string[],
    backends: string[]
  ): string[] {
    if (backends.length === 0 || !catalog?.backend_items) return presetItems;
    const supported = presetItems.filter((id) => {
      const item = itemsById.get(id);
      return item
        ? itemAvailability(item, backends, catalog.backend_items, t).available
        : true;
    });
    return supported.length > 0 ? supported : presetItems;
  }

  function selectPreset(presetId: string) {
    const p = catalog?.quick_presets?.find((x) => x.id === presetId);
    if (!p) return;
    setActivePresetId(p.id);
    setEditingRuleId("");
    setRuleModified(false);
    setSelectedItems(
      filterPresetItemsForBackends(p.items ?? [], selectedBackends)
    );
    if (p.sort_by !== undefined) setSortBy(p.sort_by || "");
  }

  function toggleBackend(id: string) {
    const target = (catalog?.backends || []).find((b) => b.id === id);
    if (!target || target.state === "offline") return;
    const maxB = Math.max(1, catalog?.max_backends || 1);
    setLaunchError("");
    if (editingRuleId) setRuleModified(true);
    let nextBackends = selectedBackends;
    if (selectedBackends.includes(id)) {
      if (onlineBackends.length === 1) return;
      nextBackends = selectedBackends.filter((x) => x !== id);
    } else if (maxB === 1) {
      nextBackends = [id];
    } else if (selectedBackends.length >= maxB) {
      toast(t("单次测试最多同时选择 {0} 个测速后端。", maxB), "warn");
      return;
    } else {
      nextBackends = [...selectedBackends, id];
    }
    setSelectedBackends(nextBackends);
    if (activePresetId && !editingRuleId) {
      const p = catalog?.quick_presets?.find((x) => x.id === activePresetId);
      if (p) {
        setSelectedItems(
          filterPresetItemsForBackends(p.items ?? [], nextBackends)
        );
      }
    }
  }

  function handleChangeSelectedBackends(next: string[]) {
    const maxB = Math.max(1, catalog?.max_backends || 1);
    const onlineSet = new Set(onlineBackends.map((b) => b.id));
    let filtered = next.filter((id) => onlineSet.has(id));
    if (onlineBackends.length === 1 && filtered.length === 0) {
      filtered = [onlineBackends[0].id];
    }
    if (filtered.length > maxB) {
      toast(t("单次测试最多同时选择 {0} 个测速后端。", maxB), "warn");
      filtered = filtered.slice(0, maxB);
    }
    setLaunchError("");
    if (editingRuleId) setRuleModified(true);
    setSelectedBackends(filtered);
    if (activePresetId && !editingRuleId) {
      const p = catalog?.quick_presets?.find((x) => x.id === activePresetId);
      if (p) {
        setSelectedItems(filterPresetItemsForBackends(p.items ?? [], filtered));
      }
    }
  }

  function resetAllFilters() {
    setIncludeText("");
    setExcludeText("");
    setIncludeRegex("");
    setExcludeRegex("");
    setSelectedProtocols([]);
    setLaunchError("");
    if (editingRuleId) setRuleModified(true);
  }

  function removeUnavailableItems() {
    if (unavailableSelected.length === 0) return;
    const drop = new Set(unavailableSelected);
    const removedCount = unavailableSelected.length;
    setActivePresetId("");
    if (editingRuleId) setRuleModified(true);
    setSelectedItems((prev) => prev.filter((id) => !drop.has(id)));
    toast(t("已移除 {0} 个不可用检测项。", removedCount), "ok");
  }

  function clearPreview() {
    previewRequest.current++;
    previewLock.current = false;
    setPreviewing(false);
    setPreview(null);
    setPreviewConfigKey("");
    setCandidateNodes([]);
    setCandidateSourceKey("");
    setSelectedNodeIds([]);
    setCandidateNotice("");
    setPreviewSearch("");
    setPreviewProtoFilter("");
    setPreviewExpanded(false);
    setSubInfo(null);
    setSubInfoSource("");
    setLaunchError("");
  }

  async function refreshDiagnosticCatalog() {
    const request = workspaceRequest.current;
    const prevHosts = diagnosticHosts.map((b) => ({
      ...b,
      diagnostics: b.diagnostics ? { ...b.diagnostics } : undefined,
    }));
    previewRequest.current++;
    previewLock.current = false;
    setPreviewing(false);
    setPreview(null);
    setPreviewConfigKey("");
    setLaunchError(t("诊断配置已变化，请核对最新设置后重新确认。"));
    const query = activeGroup ? "?group_id=" + encodeURIComponent(activeGroup) : "";
    const fresh = await api<CatalogView>("/v1/catalog" + query).catch(() => null);
    if (fresh && request === workspaceRequest.current) {
      setCatalog(fresh);
      const nextHosts = diagnosticBackends(
        selectedBackends,
        fresh.backends,
        fresh.items,
        fresh.backend_items
      );
      const diff = describeDiagnosticOfferDiff(prevHosts, nextHosts);
      setDiagnosticConflictNotice(
        diff || t("后端诊断策略或探针绑定已变更，请核对最新链路与预算后再确认。")
      );
      setDiagnosticOpen(true);
    }
  }

  function validateBeforeRequest(): string {
    if (!protectedSubscription && !inputText.trim()) {
      return t("请先粘贴订阅链接、节点文本、拖入配置文件或从订阅库选择来源。");
    }
    if (!protectedSubscription && inputTooLarge) {
      return t("输入内容超过 16 MiB 上限，请精简后再试。");
    }
    if (onlineBackends.length === 0)
      return t("当前没有在线的测速后端，请先在后台接入或检查后端状态。");
    if (selectedBackends.length === 0)
      return t("请先选择至少 1 个在线测速后端。");
    const blocked = diagnosticBlock(diagnostic, diagnosticHosts, selectedItems);
    if (blocked) return blocked;
    if (!diagnostic && selectedItems.length === 0) return t("请至少选择 1 个检测项。");
    if (includeRegexErr) return t("包含正则语法错误：{0}", includeRegexErr);
    if (excludeRegexErr) return t("排除正则语法错误：{0}", excludeRegexErr);
    return "";
  }

  function buildInputPayload() {
    const kind = inputSummary.isHTTPURL
      ? httpKind === "share_links"
        ? "share_links"
        : "subscription_url"
      : "auto";
    return {
      kind,
      value: inputText.trim(),
      file_name: fileName || undefined,
    };
  }

  async function fetchSubInfo() {
    const raw = inputText.trim();
    if (!raw || !inputSummary.isHTTPURL) return;
    const request = workspaceRequest.current;
    setSubInfoLoading(true);
    try {
      const res = await apiPost<SubInfoResponse>("/v1/subinfo", {
        url: raw,
        group_id: activeGroup || undefined,
      });
      if (request !== workspaceRequest.current || latestConfigKey.current !== currentConfigKey) return;
      if (res.available && res.subscription_info) {
        setSubInfo(res.subscription_info);
        setSubInfoSource(res.source || "");
        toast(t("已获取订阅流量与到期信息。"), "ok");
      } else {
        setSubInfo(null);
        setSubInfoSource("");
        toast(
          res.message || t("该订阅未返回 Subscription-Userinfo 流量信息头。"),
          "info"
        );
      }
    } catch (e) {
      toast(e instanceof Error ? e.message : t("查询订阅流量失败。"), "error");
    } finally {
      setSubInfoLoading(false);
    }
  }

  async function runPreview() {
    if (previewLock.current || launchLock.current) return;
    if (protectedSubscription) {
      toast(
        t("群受保护订阅源不会暴露节点原文，请直接点击「开始测试」由服务端解密执行。"),
        "info"
      );
      return;
    }
    const request = ++previewRequest.current;
    const err = validateBeforeRequest();
    if (err) {
      setLaunchError(err);
      return;
    }
    const subsetPlan = resolvePreviewSubsetSelection(
      activeCandidateNodes.length,
      effectiveSelectedIds
    );
    if (subsetPlan.emptySelection) {
      setLaunchError(
        diagnostic
          ? t("请至少勾选 1 个节点后再预览诊断。")
          : t("请至少勾选 1 个节点后再预览节点。")
      );
      return;
    }
    if (subsetPlan.useCandidateSubset && diagnostic) {
      const countErr = diagnosticBlock(
        diagnostic,
        diagnosticHosts,
        selectedItems,
        effectiveSelectedIds.length
      );
      if (countErr) {
        setLaunchError(countErr);
        return;
      }
    }
    setLaunchError("");
    setDiagnosticConflictNotice("");
    setDiagnostics(null);
    previewLock.current = true;
    setPreviewing(true);
    const poolKeyAtStart = candidatePoolKey;
    try {
      const res = await apiPost<PreviewResponse>("/v1/preview", {
        group_id: activeGroup || undefined,
        continuation_id: continuationId || undefined,
        input: buildInputPayload(),
        filter: currentFilter,
        selected_node_ids: subsetPlan.selectedNodeIds,
        diagnostic_versions: diagnostic ? diagnosticVersions(diagnosticHosts) : undefined,
        items: diagnosticItems(diagnostic, selectedItems),
        backends: selectedBackends,
        params: diagnostic ? { ...currentParams, diagnostic } : currentParams,
        per_node_limit: diagnostic && diagnostic !== "loaded" ? undefined : currentPerNodeLimit,
      });
      if (request !== previewRequest.current || latestConfigKey.current !== currentConfigKey) return;
      setPreview(res);
      setPreviewConfigKey(currentConfigKey);
      setCandidateNotice("");
      if (subsetPlan.shouldReplaceCandidates) {
        const nextNodes = res.nodes || [];
        setCandidateNodes(nextNodes);
        setCandidateSourceKey(poolKeyAtStart);
        setSelectedNodeIds(nextNodes.map((n) => n.instance_id));
      }
      if (res.subscription_info) {
        setSubInfo(res.subscription_info);
        setSubInfoSource("");
      }
      if (!subsetPlan.useCandidateSubset) {
        setPreviewSearch("");
        setPreviewProtoFilter("");
        setPreviewExpanded(false);
      }
      if ((res.restrictions || []).length > 0) {
        toast(t("预览受限：{0}", res.restrictions![0]), "warn");
      } else if (res.filtered <= 0) {
        toast(
          res.valid > 0
            ? t("筛选后匹配 0 个节点（共解析 {0} 个有效节点）。", res.valid)
            : t("未解析出有效节点，请检查输入内容。"),
          "warn"
        );
      } else if ((res.failures || []).length > 0) {
        toast(
          t("预览完成：匹配 {0} 个节点，存在解析异常。", res.filtered),
          "warn"
        );
      } else {
        toast(t("预览完成：匹配 {0} 个节点。", res.filtered), "ok");
      }
      window.setTimeout(() => {
        document
          .getElementById("workbench-preview-panel")
          ?.scrollIntoView({ behavior: "smooth", block: "nearest" });
      }, 60);
    } catch (e) {
      if (request !== previewRequest.current || latestConfigKey.current !== currentConfigKey) return;
      if (diagnostic && e instanceof ApiError && e.status === 409) {
        await refreshDiagnosticCatalog();
        return;
      }
      // If initial diagnostic preview failed due to node limit or unauthorized entry
      // (400 / 403), automatically load the candidate node list so the user can
      // filter and check specific nodes without hitting a dead end.
      if (
        diagnostic &&
        !subsetPlan.useCandidateSubset &&
        e instanceof ApiError &&
        (e.status === 400 || e.status === 403)
      ) {
        try {
          const fallbackItems =
            selectedItems.length > 0 ? selectedItems : ["latency.tcp"];
          const fallback = await apiPost<PreviewResponse>("/v1/preview", {
            group_id: activeGroup || undefined,
            continuation_id: continuationId || undefined,
            input: buildInputPayload(),
            filter: currentFilter,
            items: fallbackItems,
            backends: selectedBackends,
            params: currentParams,
          });
          if (
            request === previewRequest.current &&
            latestConfigKey.current === currentConfigKey &&
            (fallback.nodes || []).length > 0
          ) {
            const parsedNodes = fallback.nodes || [];
            setCandidateNodes(parsedNodes);
            setCandidateSourceKey(poolKeyAtStart);
            setSelectedNodeIds([]);
            setPreview(null);
            setPreviewConfigKey("");
            if (fallback.subscription_info) {
              setSubInfo(fallback.subscription_info);
              setSubInfoSource("");
            }
            const notice =
              diagnosticMaxNodes && parsedNodes.length > diagnosticMaxNodes
                ? t(
                    "共解析 {0} 个节点，超出当前诊断 {1} 个节点上限。请在下方筛选并勾选不超过 {1} 个节点后开始诊断。",
                    parsedNodes.length,
                    diagnosticMaxNodes
                  )
                : t(
                    "共解析 {0} 个节点，部分节点暂不满足当前诊断授权条件。请在下方勾选目标节点后再开始诊断。",
                    parsedNodes.length
                  );
            setCandidateNotice(notice);
            setPreviewExpanded(parsedNodes.length <= 24);
            toast(t("已加载 {0} 个候选节点，请勾选要诊断的节点。", parsedNodes.length), "info");
            return;
          }
        } catch {
          // Fall through to display the original error message.
        }
      }
      if (e instanceof ApiError && e.code === "item_not_available") {
        const unavailIds = extractUnavailableItems(e.data);
        setLaunchError(formatUnavailableItemsMessage(unavailIds, itemLabelsById));
        if (unavailIds.length > 0) {
          setDiagnostics({ unavailable: unavailIds });
        }
      } else {
        setLaunchError(
          e instanceof Error ? e.message : t("预览失败，请检查输入。")
        );
      }
    } finally {
      if (request === previewRequest.current) {
        previewLock.current = false;
        setPreviewing(false);
      }
    }
  }

  async function startTest() {
    if (launchLock.current) return;
    if (
      diagnostic &&
      activeCandidateNodes.length === 0 &&
      (!preview || previewStale || preview.params?.diagnostic !== diagnostic)
    ) {
      await runPreview();
      return;
    }
    launchLock.current = true;
    try {
      if (unconfirmed && !await confirm({
        title: t("上次提交结果未知"),
        message: t("请先检查任务历史。重复提交会创建新任务并再次消耗额度。"),
        confirmText: t("重新提交"),
      })) return;
      await submitTest();
    } finally {
      launchLock.current = false;
    }
  }

  async function submitTest() {
    const request = workspaceRequest.current;
    const err = validateBeforeRequest();
    if (err) {
      setLaunchError(err);
      return;
    }

    if (activeCandidateNodes.length > 0 && effectiveSelectedIds.length === 0) {
      setLaunchError(
        diagnostic
          ? t("请至少勾选 1 个节点后再开始诊断。")
          : t("请至少勾选 1 个节点后再开始测试。")
      );
      return;
    }

    // Only reuse an active, matching preview draft from the SAME space whose
    // node list matches the user's exact selection; otherwise submit direct
    // with selected_node_ids so the backend filters to the exact checked subset.
    const canReuseDiagnosticDraft = Boolean(
      diagnostic &&
        previewMatchesSelectedNodes &&
        preview?.draft_id &&
        preview.params?.diagnostic === diagnostic
    );
    const canReuseOrdinaryDraft = Boolean(
      !diagnostic &&
        previewMatchesSelectedNodes &&
        preview?.draft_id &&
        !preview.params?.diagnostic
    );
    const useMatchingPreview = canReuseDiagnosticDraft || canReuseOrdinaryDraft;

    if (diagnostic) {
      const countToCheck =
        activeCandidateNodes.length > 0
          ? effectiveSelectedIds.length
          : preview?.filtered;
      const blocked = diagnosticBlock(
        diagnostic,
        diagnosticHosts,
        selectedItems,
        countToCheck
      );
      if (blocked) {
        setLaunchError(blocked);
        return;
      }
      if (!useMatchingPreview && activeCandidateNodes.length === 0) {
        setLaunchError(t("诊断配置已变化，请重新预览。"));
        return;
      }
    }
    if (useMatchingPreview && preview) {
      const restrictions = preview.restrictions || [];
      const failures = preview.failures || [];
      if (restrictions.length > 0) {
        setLaunchError(
          restrictions[0] || t("当前预览存在额度或策略限制，无法发起测试。")
        );
        setDiagnostics({
          restrictions,
          ...(failures.length > 0 ? { failures } : {}),
        });
        return;
      }
      if (preview.filtered <= 0) {
        setLaunchError(
          preview.valid > 0
            ? t("当前筛选后匹配 0 个节点，请清空或调整筛选条件后再开始测试。")
            : t("当前输入未解析出有效节点，请检查节点来源后再开始测试。")
        );
        if (failures.length > 0) {
          setDiagnostics({ failures });
        }
        return;
      }
    }

    if (!diagnostic && unavailableSelected.length > 0) {
      const ok = await confirm({
        title: t("部分检测项不可用"),
        message: t(
          "{0} 个已选检测项在所选测速后端上不可用。仍要开始测试吗？",
          unavailableSelected.length
        ),
        confirmText: t("仍要开始"),
      });
      if (!ok) return;
    }

    setLaunchError("");
    setDiagnosticConflictNotice("");
    setDiagnostics(null);
    if (latestConfigKey.current !== currentConfigKey) return;
    previewRequest.current++;
    previewLock.current = false;
    setPreviewing(false);
    setSubmitting(true);
    try {
      let created: { task_id: string; report_number?: number };
      if (protectedSubscription && linkedSubscription) {
        created = await apiPost<{ task_id: string; report_number?: number }>(
          `/v1/subscriptions/${encodeURIComponent(linkedSubscription.id)}/run`,
          {
            backends: selectedBackends,
            items: selectedItems,
            rule_id: editingRuleId && !ruleModified ? editingRuleId : undefined,
            filter: currentFilter,
            params: currentParams,
            per_node_limit: currentPerNodeLimit,
            ephemeral,
            direct: true,
          }
        );
      } else {
        const payload: Record<string, unknown> = {
          group_id: activeGroup || undefined,
          continuation_id: continuationId || undefined,
          input: buildInputPayload(),
          filter: currentFilter,
          diagnostic_versions: diagnostic
            ? diagnosticVersions(diagnosticHosts)
            : undefined,
          items: diagnosticItems(diagnostic, selectedItems),
          backends: selectedBackends,
          params: diagnostic ? { ...currentParams, diagnostic } : currentParams,
          per_node_limit:
            diagnostic && diagnostic !== "loaded"
              ? undefined
              : currentPerNodeLimit,
          ephemeral,
          direct: !useMatchingPreview,
        };
        if (linkedSubscription && inputText === linkedSourceText) {
          payload.subscription_id = linkedSubscription.id;
        }
        if (useMatchingPreview && preview) {
          payload.draft_id = preview.draft_id;
          payload.revision = preview.revision;
        } else if (
          activeCandidateNodes.length > 0 &&
          effectiveSelectedIds.length > 0
        ) {
          payload.selected_node_ids = effectiveSelectedIds;
        }
        if (!diagnostic && editingRuleId && !ruleModified && !isSubsetSelected) {
          payload.rule_id = editingRuleId;
        }
        created = await apiPost<{ task_id: string; report_number?: number }>(
          "/v1/tasks",
          payload
        );
      }
      if (request !== workspaceRequest.current) return;
      clearContinuation();
      notifyActiveTasksChanged();
      toast(t("测试任务已启动。"), "ok");
      navigateTo(`task/${encodeURIComponent(created.task_id)}`);
    } catch (e) {
      if (request !== workspaceRequest.current) return;
      if (e instanceof ApiError) {
        if (diagnostic && e.status === 409) {
          await refreshDiagnosticCatalog();
          return;
        }
        if (e.status === 0 || e.status === 504) {
          setUnconfirmed(true);
          setLaunchError(t("上次提交结果未知"));
          const query = activeGroup ? "?group_id=" + encodeURIComponent(activeGroup) : "";
          const latest = await api<{ tasks: TaskStatus[] }>("/v1/tasks" + query).catch(() => null);
          if (latest && request === workspaceRequest.current) setRecentTasks((latest.tasks || []).slice(0, 5));
          return;
        }
        if (e.code === "item_not_available") {
          const unavailIds = extractUnavailableItems(e.data);
          setLaunchError(
            formatUnavailableItemsMessage(unavailIds, itemLabelsById)
          );
          if (
            e.data?.details &&
            typeof e.data.details === "object" &&
            !Array.isArray(e.data.details)
          ) {
            setDiagnostics(e.data.details as Record<string, unknown>);
          } else if (unavailIds.length > 0) {
            setDiagnostics({ unavailable: unavailIds });
          }
        } else {
          setLaunchError(e.message);
          if (
            e.data?.details &&
            typeof e.data.details === "object" &&
            !Array.isArray(e.data.details)
          ) {
            setDiagnostics(e.data.details as Record<string, unknown>);
          }
        }
      } else {
        setLaunchError(
          e instanceof Error ? e.message : t("无法开始测试，请检查配置。")
        );
      }
    } finally {
      setSubmitting(false);
    }
  }

  async function retestRecent(taskId: string) {
    setRetestingTaskId(taskId);
    try {
      const created = await apiPost<{ task_id: string }>(
        `/v1/tasks/${encodeURIComponent(taskId)}/retest`,
        { failed_only: false }
      );
      notifyActiveTasksChanged();
      toast(t("已重新发起测试。"), "ok");
      navigateTo(`task/${encodeURIComponent(created.task_id)}`);
    } catch (e) {
      toast(e instanceof Error ? e.message : t("复测失败"), "error");
    } finally {
      setRetestingTaskId(null);
    }
  }

  async function confirmLoadedDraft() {
    if (!loadedDraft) return;
    setDraftSubmitting(true);
    try {
      const created = await apiPost<{ task_id: string }>("/v1/tasks", {
        diagnostic_versions: loadedDraft.params?.diagnostic
          ? diagnosticVersions(diagnosticBackends(loadedDraft.selected_backends, loadedDraft.backends)) : undefined,
        draft_id: loadedDraft.draft_id,
        revision: loadedDraft.revision,
        group_id: loadedDraft.group_id || undefined,
        continuation_id: continuationId || undefined,
      });
      clearContinuation();
      notifyActiveTasksChanged();
      toast(t("测试任务已启动。"), "ok");
      navigateTo(`task/${encodeURIComponent(created.task_id)}`);
    } catch (e) {
      if (e instanceof ApiError && e.code === "item_not_available") {
        const draftLabels = new Map(itemLabelsById);
        for (const it of loadedDraft.selection?.offered || []) {
          if (it.id && it.label) draftLabels.set(it.id, it.label);
        }
        toast(
          formatUnavailableItemsMessage(
            extractUnavailableItems(e.data),
            draftLabels
          ),
          "error"
        );
      } else {
        toast(e instanceof Error ? e.message : t("提交失败"), "error");
      }
    } finally {
      setDraftSubmitting(false);
    }
  }

  async function discardLoadedDraft() {
    if (!loadedDraft) return;
    const ok = await confirm({
      title: t("取消草稿"),
      message: t("确定放弃此预览草稿？取消后将无法再打开。"),
      confirmText: t("取消草稿"),
      danger: true,
    });
    if (!ok) return;
    try {
      await apiDel(`/v1/drafts/${encodeURIComponent(loadedDraft.draft_id)}`);
      clearContinuation();
      toast(t("草稿已取消。"), "ok");
      navigateTo("home");
    } catch (e) {
      toast(e instanceof Error ? e.message : t("取消草稿失败"), "error");
    }
  }

  async function saveAsRule(e: React.FormEvent) {
    e.preventDefault();
    if (!ruleName.trim()) {
      toast(t("请填写预设名称。"), "warn");
      return;
    }
    setSavingRule(true);
    try {
      const ruleParams: TaskParams = { ...currentParams };
      if (Number(downloadSec) > 0) {
        ruleParams.download_seconds = Math.floor(Number(downloadSec));
      }
      if (Number(uploadSec) > 0) {
        ruleParams.upload_seconds = Math.floor(Number(uploadSec));
      }
      if (Number(downloadThreads) > 0) {
        ruleParams.download_threads = Math.floor(Number(downloadThreads));
      }
      if (Number(uploadThreads) > 0) {
        ruleParams.upload_threads = Math.floor(Number(uploadThreads));
      }
      const dlCap =
        Number(perNodeDlMiB) > 0 ? Math.round(Number(perNodeDlMiB) * MiB) : 0;
      const ulCap =
        Number(perNodeUlMiB) > 0 ? Math.round(Number(perNodeUlMiB) * MiB) : 0;
      const rulePerNodeLimit =
        dlCap > 0 || ulCap > 0
          ? { download_bytes: dlCap, upload_bytes: ulCap }
          : undefined;
      const body = {
        group_id: activeGroup || undefined,
        name: ruleName.trim(),
        description: ruleDesc.trim(),
        is_default: ruleDefault,
        sort_by: sortBy,
        filter: currentFilter,
        items: selectedItems,
        backends: selectedBackends,
        params: ruleParams,
        per_node_limit: rulePerNodeLimit,
      };
      const isUpdating = saveMode === "update" && Boolean(editingRuleId);
      const saved = isUpdating
        ? await apiPut<Rule>(
            `/v1/rules/${encodeURIComponent(editingRuleId)}`,
            body
          )
        : await apiPost<Rule>("/v1/rules", body);
      setEditingRuleId(saved.id);
      setRuleModified(false);
      setSaveModalOpen(false);
      // Update catalog.rules in place without calling loadData() so the user's
      // current input, selected items, backends, filters, and params remain intact.
      setCatalog((prev) => {
        if (!prev) return prev;
        const existingRules = prev.rules || [];
        const normalized = existingRules.map((r) => {
          if (r.id === saved.id) return saved;
          if (saved.is_default && (r.group_id || "") === (saved.group_id || "")) {
            return { ...r, is_default: false };
          }
          return r;
        });
        const nextRules = existingRules.some((r) => r.id === saved.id)
          ? normalized
          : [saved, ...normalized];
        return { ...prev, rules: nextRules };
      });
      toast(
        isUpdating
          ? t("已更新常用预设「{0}」。", saved.name)
          : t("已保存常用预设「{0}」。", saved.name),
        "ok"
      );
    } catch (err) {
      toast(err instanceof Error ? err.message : t("保存预设失败"), "error");
    } finally {
      setSavingRule(false);
    }
  }

  async function handleQuickSaveSubscription(e: React.FormEvent) {
    e.preventDefault();
    const cleanName = saveSubName.trim();
    if (!cleanName) {
      setSaveSubError(t("请填写订阅名称。"));
      return;
    }
    const raw = inputText.trim();
    if (!raw) {
      setSaveSubError(t("当前没有可保存的节点来源。"));
      return;
    }
    setSaveSubError("");
    setSavingSub(true);
    try {
      const payload: SubscriptionInput = {
        group_id: activeGroup || undefined,
        name: cleanName,
        note: saveSubNote.trim(),
        tags: parseCommaList(saveSubTags),
        source_kind: guessSubscriptionKind(raw, httpKind),
        source: raw,
        default_rule_id: editingRuleId || undefined,
        default_preset_id: !editingRuleId && activePresetId ? activePresetId : undefined,
        default_backends: selectedBackends,
      };
      const saved = await apiPost<Subscription>("/v1/subscriptions", payload);
      setSubscriptions((prev) => [saved, ...prev]);
      setLinkedSubscription(saved);
      setLinkedSourceText(inputText);
      setSaveSubModalOpen(false);
      toast(t("已保存到订阅库「{0}」。", saved.name), "ok");
    } catch (err) {
      setSaveSubError(
        err instanceof Error ? err.message : t("保存到订阅库失败。")
      );
    } finally {
      setSavingSub(false);
    }
  }

  async function saveSpaceDefault() {
    if (selectedItems.length === 0) {
      toast(t("请至少选择 1 个检测项。"), "warn");
      return;
    }
    setSavingSpaceDefault(true);
    try {
      const nextDefaultBackends = pinDefaultBackends ? selectedBackends : [];
      if (activeGroup) {
        const current = await api<GroupManageView>(
          `/v1/groups/${encodeURIComponent(activeGroup)}/policy`
        );
        const policy: GroupPolicy = {
          ...current.policy,
          backends: current.policy.backends || [],
          default_items: selectedItems,
          default_backends: nextDefaultBackends,
        };
        await apiPut(
          `/v1/groups/${encodeURIComponent(activeGroup)}/policy`,
          policy
        );
        toast(t("已更新本群默认配置。"), "ok");
      } else {
        const currentPrefs =
          catalog?.preferences ||
          (await api<UserPreferences>("/v1/preferences").catch(
            () => ({}) as UserPreferences
          ));
        await apiPut<UserPreferences>("/v1/preferences", {
          ...currentPrefs,
          default_items: selectedItems,
          default_backends: nextDefaultBackends,
        });
        toast(t("已更新个人默认配置。"), "ok");
      }
      setSpaceDefaultModalOpen(false);
      await loadData();
    } catch (err) {
      toast(
        err instanceof Error ? err.message : t("保存默认配置失败"),
        "error"
      );
    } finally {
      setSavingSpaceDefault(false);
    }
  }

  if (loading) return <Skeleton kind="report" />;
  if (loadError) {
    return (
      <AlertBanner
        tone="bad"
        title={t("加载工作台失败")}
        actions={
          <button
            type="button"
            onClick={loadData}
            className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-medium"
          >
            {t("重试")}
          </button>
        }
      >
        {loadError}
      </AlertBanner>
    );
  }

  // Legacy Draft confirmation view (#draft/:id or ?draft=N)
  if (loadedDraft) {
    return (
      <div className="mx-auto max-w-3xl space-y-4">
        <Card
          title={t("提交前确认")}
          subtitle={t(
            "草稿 #{0} · 匹配 {1} / {2} 个代理节点",
            loadedDraft.draft_number || loadedDraft.draft_id,
            loadedDraft.filtered,
            loadedDraft.valid
          )}
          actions={
            <button
              type="button"
              onClick={discardLoadedDraft}
              className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-medium text-[var(--bad)]"
            >
              {t("取消草稿")}
            </button>
          }
        >
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
            <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/50 p-3">
              <div className="text-xs text-[var(--muted)]">{t("匹配节点")}</div>
              <div className="mt-1 text-lg font-semibold tabular-nums">
                {loadedDraft.filtered}
              </div>
            </div>
            <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/50 p-3">
              <div className="text-xs text-[var(--muted)]">{t("检测项")}</div>
              <div className="mt-1 text-lg font-semibold tabular-nums">
                {loadedDraft.selection?.selected?.length || 0}
              </div>
            </div>
            <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/50 p-3">
              <div className="text-xs text-[var(--muted)]">{t("预估下载")}</div>
              <div className="mt-1 text-lg font-semibold tabular-nums">
                {formatBytes(loadedDraft.estimate?.download_bytes || 0)}
              </div>
            </div>
            <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/50 p-3">
              <div className="text-xs text-[var(--muted)]">{t("测速后端")}</div>
              <div className="mt-1 text-lg font-semibold tabular-nums">
                {loadedDraft.selected_backends?.length || 0}
              </div>
            </div>
          </div>

          {loadedDraft.params?.diagnostic && (
            <div className="mt-4">
              <DiagnosticPicker
                readOnly
                mode={loadedDraft.params.diagnostic}
                onChange={() => {}}
                disabled
                items={loadedDraft.selection.selected}
                params={loadedDraft.params}
                count={loadedDraft.filtered}
                backends={diagnosticBackends(
                  loadedDraft.selected_backends,
                  loadedDraft.backends
                )}
              />
            </div>
          )}
          {(loadedDraft.warnings || []).length > 0 && (
            <AlertBanner tone="warn" className="mt-4">
              {loadedDraft.warnings!.join(" · ")}
            </AlertBanner>
          )}

          <div className="mt-5 flex flex-wrap justify-end gap-2">
            <a
              href="#home"
              className="btn-secondary rounded-lg px-4 py-2 text-sm font-medium"
            >
              {t("返回工作台")}
            </a>
            <button
              type="button"
              data-main="true"
              disabled={draftSubmitting}
              onClick={confirmLoadedDraft}
              className="btn-primary inline-flex items-center gap-2 rounded-lg px-5 py-2 text-sm font-semibold"
            >
              {draftSubmitting ? (
                <Loader2 className="h-4 w-4 animate-spin" />
              ) : (
                <Play className="h-4 w-4" />
              )}
              {t("确认并开始测试")}
            </button>
          </div>
        </Card>
      </div>
    );
  }

  const editingRule = editingRuleId
    ? catalog?.rules?.find((r) => r.id === editingRuleId) || null
    : null;
  const activePreset = activePresetId
    ? catalog?.quick_presets?.find((p) => p.id === activePresetId) || null
    : null;
  const needsBackendPick =
    onlineBackends.length > 0 && selectedBackends.length === 0;
  const selectedBackendNames = selectedBackends
    .map((id) => (catalog?.backends || []).find((b) => b.id === id)?.name || id)
    .filter(Boolean);
  const hasDiagnosticCapability = Boolean(
    diagnostic ||
      diagnosticHosts.some((b) => b.diagnostics) ||
      (catalog?.backends || []).some((b) => b.diagnostics)
  );
  const activeSpaceName = activeGroup
    ? groups.find((g) => g.id === activeGroup)?.name || t("群共享空间")
    : t("个人空间");
  const showDiagnosticPane = Boolean(
    hasDiagnosticCapability && (diagnosticOpen || diagnostic)
  );
  const loadedDownloadItem = itemsById.get("bandwidth.download");
  const loadedUploadItem = itemsById.get("bandwidth.upload");
  const loadedDownloadAvail = loadedDownloadItem
    ? availabilityOf(loadedDownloadItem)
    : { available: false, reason: "" };
  const loadedUploadAvail = loadedUploadItem
    ? availabilityOf(loadedUploadItem)
    : { available: false, reason: "" };
  const loadedDirectionControls =
    loadedDownloadItem || loadedUploadItem
      ? {
          download: loadedDownloadItem
            ? {
                label: loadedDownloadItem.label || t("下载测速"),
                checked: selectedItems.includes("bandwidth.download"),
                disabled:
                  !loadedDownloadAvail.available &&
                  !selectedItems.includes("bandwidth.download"),
                title: loadedDownloadAvail.available
                  ? loadedDownloadItem.description || ""
                  : loadedDownloadAvail.reason || "",
                onToggle: () =>
                  onItemClick(
                    loadedDownloadItem,
                    selectedItems.includes("bandwidth.download")
                  ),
              }
            : undefined,
          upload: loadedUploadItem
            ? {
                label: loadedUploadItem.label || t("上传测速"),
                checked: selectedItems.includes("bandwidth.upload"),
                disabled:
                  !loadedUploadAvail.available &&
                  !selectedItems.includes("bandwidth.upload"),
                title: loadedUploadAvail.available
                  ? loadedUploadItem.description || ""
                  : loadedUploadAvail.reason || "",
                onToggle: () =>
                  onItemClick(
                    loadedUploadItem,
                    selectedItems.includes("bandwidth.upload")
                  ),
              }
            : undefined,
        }
      : undefined;

  const summaryPlanLabel = diagnostic
    ? t(diagnosticLabels[diagnostic])
    : editingRule
      ? editingRule.name
      : activePreset
        ? activePreset.name
        : t("已选 {0} 项", selectedItems.length);

  const summaryNodeLabel = protectedSubscription && linkedSubscription
    ? linkedSubscription.name
    : isSubsetSelected
      ? t(
          "已选 {0} / {1} 节点",
          effectiveSelectedIds.length,
          activeCandidateNodes.length
        )
      : effectiveNodeCount !== undefined
        ? t("{0} 节点", effectiveNodeCount)
        : linkedSubscription
          ? linkedSubscription.name
          : inputSummary.approxCount > 0
            ? `~${inputSummary.approxCount} ${t("节点")}`
            : inputSummary.kindLabel || "";

  function togglePreviewNode(id: string) {
    setLaunchError("");
    setSelectedNodeIds((prev) => {
      const normalized = reconcileSelectedNodeIds(activeCandidateNodes, prev);
      if (normalized.includes(id)) {
        return normalized.filter((x) => x !== id);
      }
      return reconcileSelectedNodeIds(activeCandidateNodes, [...normalized, id]);
    });
  }

  return (
    <div className="space-y-4 sm:space-y-5">
      {/* No usable backend empty state */}
      {noBackendNotice ? (
        <div className="mx-auto max-w-2xl" data-testid="no-backend-state">
          <EmptyState
            icon={<Server className="h-5 w-5" />}
            title={noBackendNotice.title}
            description={noBackendNotice.message}
            action={
              noBackendNotice.action === "manage_group" ? (
                <button
                  type="button"
                  onClick={() => navigateTo("admin")}
                  className="btn-primary rounded-lg px-4 py-2 text-xs font-semibold"
                >
                  {t("前往群空间管理")}
                </button>
              ) : noBackendNotice.action === "personal_space" ? (
                <button
                  type="button"
                  onClick={() => {
                    void setActiveGroup("");
                  }}
                  className="btn-secondary rounded-lg px-4 py-2 text-xs font-medium"
                >
                  {t("切换到个人空间")}
                </button>
              ) : noBackendNotice.action === "admin_backends" ? (
                <a
                  href="#admin/backends"
                  className="btn-secondary inline-block rounded-lg px-4 py-2 text-xs font-medium"
                >
                  {t("前往接入测速后端")}
                </a>
              ) : undefined
            }
          />
        </div>
      ) : (
        <div className="space-y-4">
          {/* Top Scenario Quick-Select Strip (R4) */}
          {((catalog?.quick_presets || []).length > 0 || hasDiagnosticCapability) && (
            <div className="card-surface flex flex-wrap items-center gap-2 rounded-xl px-3.5 py-2.5 sm:px-4">
              <span className="mr-0.5 inline-flex shrink-0 items-center gap-1.5 text-xs font-semibold text-[var(--muted)]">
                <Sparkles className="h-3.5 w-3.5 text-[var(--brand)]" />
                {t("场景快选")}
              </span>
              <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
                {(catalog?.quick_presets || []).map((preset) => {
                  const active =
                    !showDiagnosticPane &&
                    !editingRuleId &&
                    (activePresetId === preset.id ||
                      (!activePresetId &&
                        selectedItems.length === (preset.items || []).length &&
                        (preset.items || []).every((id) =>
                          selectedItems.includes(id)
                        )));
                  return (
                    <button
                      key={preset.id}
                      type="button"
                      aria-pressed={active}
                      title={preset.description}
                      onClick={() => {
                        setDiagnostic("");
                        setDiagnosticOpen(false);
                        setDiagnosticConflictNotice("");
                        selectPreset(preset.id);
                      }}
                      className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-colors ${
                        active
                          ? "border-[var(--brand)] bg-[var(--brand-soft)] font-semibold text-[var(--brand-ink)]"
                          : "border-[var(--line)] bg-[var(--surface-2)]/50 text-[var(--ink-2)] hover:border-[var(--brand-line)] hover:bg-[var(--surface)] hover:text-[var(--ink)]"
                      }`}
                    >
                      <span
                        className={
                          active ? "text-[var(--brand)]" : "text-[var(--muted)]"
                        }
                      >
                        {scenarioPresetIcon(preset.id)}
                      </span>
                      <span>{preset.name}</span>
                    </button>
                  );
                })}
                {hasDiagnosticCapability && !protectedSubscription && (
                  <button
                    type="button"
                    aria-pressed={showDiagnosticPane}
                    onClick={() => {
                      setDiagnosticOpen(true);
                      setLaunchError("");
                      window.setTimeout(() => {
                        document
                          .getElementById("wb-step-items")
                          ?.scrollIntoView({ behavior: "smooth", block: "nearest" });
                      }, 50);
                    }}
                    className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-colors ${
                      showDiagnosticPane
                        ? "border-[var(--brand)] bg-[var(--brand-soft)] font-semibold text-[var(--brand-ink)]"
                        : "border-[var(--line)] bg-[var(--surface-2)]/50 text-[var(--ink-2)] hover:border-[var(--brand-line)] hover:bg-[var(--surface)] hover:text-[var(--ink)]"
                    }`}
                  >
                    <Radio
                      className={`h-3.5 w-3.5 ${
                        showDiagnosticPane
                          ? "text-[var(--brand)]"
                          : "text-[var(--muted)]"
                      }`}
                    />
                    <span>{t("高级网络诊断")}</span>
                  </button>
                )}
              </div>
              <a
                href="#subscriptions"
                className="btn-ghost ml-auto hidden shrink-0 items-center gap-1 rounded-lg px-2 py-1 text-xs font-medium text-[var(--muted)] hover:text-[var(--brand-ink)] sm:inline-flex"
              >
                <Layers className="h-3.5 w-3.5" />
                <span>{t("订阅库")}</span>
              </a>
            </div>
          )}

          {/* Desktop Two-Column Sticky Layout / Mobile Natural Single-Column Flow */}
          <div className="grid grid-cols-1 gap-4 lg:grid-cols-[minmax(0,1fr)_356px] lg:items-start lg:gap-5 xl:grid-cols-[minmax(0,1fr)_376px]">
            {/* Left Primary Configuration Flow */}
            <div className="min-w-0 space-y-4">
              {/* Card 1: Proxy Node Source Input + Direct Subscription Picker + Inline Subscription Overview */}
              <section
                id="wb-step-source"
                className="card-surface overflow-hidden rounded-xl"
              >
                <InputCanvas
                  inputText={inputText}
                  onInputTextChange={(val) => {
                    subLoadRequest.current++;
                    setLoadingSubId(null);
                    setInputText(val);
                    if (fileName) setFileName("");
                    if (linkedSubscription && val !== linkedSourceText) {
                      setLinkedSubscription(null);
                      setLinkedSourceText("");
                      setProtectedSubscription(false);
                    }
                    if (subInfo) {
                      setSubInfo(null);
                      setSubInfoSource("");
                    }
                    setLaunchError("");
                  }}
                  fileName={fileName}
                  onFileSelected={(file) => {
                    subLoadRequest.current++;
                    setLoadingSubId(null);
                    setLinkedSubscription(null);
                    setLinkedSourceText("");
                    setProtectedSubscription(false);
                    handleFile(file);
                  }}
                  onPasteClipboard={() => {
                    subLoadRequest.current++;
                    setLoadingSubId(null);
                    setLinkedSubscription(null);
                    setLinkedSourceText("");
                    setProtectedSubscription(false);
                    void pasteFromClipboard();
                  }}
                  onQuickLaunch={() => {
                    if (!submitting && !inputTooLarge && !needsBackendPick) {
                      void startTest();
                    }
                  }}
                  onFetchSubInfo={() => {
                    void fetchSubInfo();
                  }}
                  subInfoLoading={subInfoLoading}
                  onClear={() => {
                    subLoadRequest.current++;
                    setLoadingSubId(null);
                    setInputText("");
                    setFileName("");
                    setHttpKind("auto");
                    setLinkedSubscription(null);
                    setLinkedSourceText("");
                    setProtectedSubscription(false);
                    setSubInfo(null);
                    setSubInfoSource("");
                    clearPreview();
                    setDiagnostics(null);
                  }}
                  httpKind={httpKind}
                  onHttpKindChange={setHttpKind}
                  inputSummary={inputSummary}
                  inputByteSize={inputByteSize}
                  inputTooLarge={inputTooLarge}
                  subscriptions={subscriptions}
                  selectedSubscription={linkedSubscription}
                  protectedSubscription={protectedSubscription}
                  loadingSubscriptionId={loadingSubId}
                  onSelectSubscription={(sub) => {
                    void loadSubscriptionIntoWorkbench(sub);
                  }}
                  onClearSubscription={() => {
                    subLoadRequest.current++;
                    setLoadingSubId(null);
                    setLinkedSubscription(null);
                    setLinkedSourceText("");
                    if (protectedSubscription) {
                      setProtectedSubscription(false);
                      setSubInfo(null);
                      setSubInfoSource("");
                    }
                  }}
                  canSaveToLibrary={canManageSubs}
                  onSaveToLibrary={() => {
                    setSaveSubName(guessSubscriptionName(inputText, fileName));
                    setSaveSubTags("");
                    setSaveSubNote("");
                    setSaveSubError("");
                    setSaveSubModalOpen(true);
                  }}
                />

                {subInfo && (
                  <div className="border-t border-[var(--line)] px-4 py-3 sm:px-5">
                    <SubscriptionInfoCard
                      info={subInfo}
                      source={subInfoSource}
                      onDismiss={() => {
                        setSubInfo(null);
                        setSubInfoSource("");
                      }}
                    />
                  </div>
                )}
              </section>

              {/* Dedicated Spacious Node Preview & Subset Selector (R4: Moved out of narrow sidebar) */}
              {(preview || activeCandidateNodes.length > 0) &&
                (() => {
                  const previewRestrictions = preview?.restrictions || [];
                  const previewFailures = preview?.failures || [];
                  const totalParsedValid =
                    preview?.valid ?? activeCandidateNodes.length;
                  const totalFiltered =
                    activeCandidateNodes.length > 0
                      ? activeCandidateNodes.length
                      : preview?.filtered ?? 0;
                  const previewZeroNodes = totalFiltered <= 0;
                  const overDiagLimit = Boolean(
                    diagnostic &&
                      diagnosticMaxNodes &&
                      effectiveSelectedIds.length > diagnosticMaxNodes
                  );
                  const previewIsError =
                    Boolean(
                      !previewStale &&
                        preview &&
                        (previewRestrictions.length > 0 ||
                          (previewZeroNodes && totalParsedValid <= 0) ||
                          (previewFailures.length > 0 && previewZeroNodes))
                    ) || overDiagLimit;
                  const previewIsWarn =
                    !previewIsError &&
                    (Boolean(candidateNotice) ||
                      (activeCandidateNodes.length > 0 &&
                        effectiveSelectedIds.length === 0) ||
                      Boolean(
                        !previewStale &&
                          preview &&
                          (previewZeroNodes ||
                            previewFailures.length > 0 ||
                            (preview.warnings || []).length > 0)
                      ));
                  const selectedSet = new Set(effectiveSelectedIds);
                  const q = previewSearch.trim().toLowerCase();
                  const matchedNodes = previewNodesSource.filter((n) => {
                    if (
                      previewProtoFilter &&
                      (n.protocol || "unknown").toLowerCase() !==
                        previewProtoFilter
                    ) {
                      return false;
                    }
                    if (!q) return true;
                    return (
                      n.name.toLowerCase().includes(q) ||
                      n.protocol.toLowerCase().includes(q)
                    );
                  });
                  const collapsedLimit = diagnostic ? 24 : 18;
                  const visibleNodes = previewExpanded
                    ? matchedNodes
                    : matchedNodes.slice(0, collapsedLimit);
                  const hiddenCount = matchedNodes.length - visibleNodes.length;
                  const matchedIds = matchedNodes.map((n) => n.instance_id);
                  const canSelectAllMatched =
                    matchedNodes.length > 0 &&
                    (!diagnostic ||
                      !diagnosticMaxNodes ||
                      matchedNodes.length <= diagnosticMaxNodes);

                  return (
                    <section
                      id="workbench-preview-panel"
                      className={`card-surface scroll-mt-20 overflow-hidden rounded-xl ${
                        previewIsError
                          ? "border-[var(--bad-line)]"
                          : previewIsWarn
                            ? "border-[var(--warn-line)]"
                            : ""
                      }`}
                    >
                      <div className="p-4 sm:p-5">
                        <div className="flex flex-wrap items-start justify-between gap-2.5">
                          <div className="min-w-0 flex-1 space-y-1.5">
                            <div className="flex flex-wrap items-center gap-2">
                              {previewIsError ? (
                                <AlertTriangle className="h-4 w-4 shrink-0 text-[var(--bad)]" />
                              ) : previewIsWarn ? (
                                <AlertTriangle className="h-4 w-4 shrink-0 text-[var(--warn)]" />
                              ) : (
                                <CheckCircle2 className="h-4 w-4 shrink-0 text-[var(--ok)]" />
                              )}
                              <h2 className="text-sm font-semibold tracking-tight text-[var(--ink)] sm:text-[15px] tabular-nums">
                                {t("节点预检与子集勾选")}：{totalFiltered} /{" "}
                                {totalParsedValid}
                              </h2>
                            </div>

                            <div className="flex flex-wrap items-center gap-1.5">
                              {activeCandidateNodes.length > 0 && (
                                <Badge
                                  tone={
                                    overDiagLimit ||
                                    effectiveSelectedIds.length === 0
                                      ? "bad"
                                      : isSubsetSelected
                                        ? "brand"
                                        : "ok"
                                  }
                                  className="tabular-nums"
                                >
                                  {diagnostic && diagnosticMaxNodes
                                    ? t(
                                        "已勾选 {0} / 上限 {1}",
                                        effectiveSelectedIds.length,
                                        diagnosticMaxNodes
                                      )
                                    : t(
                                        "已勾选 {0} / {1}",
                                        effectiveSelectedIds.length,
                                        activeCandidateNodes.length
                                      )}
                                </Badge>
                              )}
                              {previewStale && preview && (
                                <Badge tone="info">
                                  {t("配置已变更 · 开测将按最新配置执行")}
                                </Badge>
                              )}
                              {totalParsedValid > totalFiltered && (
                                <Badge tone="neutral" className="tabular-nums">
                                  {t("已排除 {0}", totalParsedValid - totalFiltered)}
                                </Badge>
                              )}
                              {preview &&
                                preview.estimate?.download_bytes > 0 && (
                                  <Badge tone="info" className="tabular-nums">
                                    {t("预估下载")}{" "}
                                    {formatBytes(
                                      preview.estimate.download_bytes
                                    )}
                                  </Badge>
                                )}
                              {preview &&
                                preview.estimate?.upload_bytes > 0 && (
                                  <Badge tone="neutral" className="tabular-nums">
                                    {t("预估上传")}{" "}
                                    {formatBytes(preview.estimate.upload_bytes)}
                                  </Badge>
                                )}
                            </div>
                          </div>

                          <div className="flex shrink-0 flex-wrap items-center gap-1.5">
                            {(previewStale ||
                              (Boolean(preview) &&
                                !previewMatchesSelectedNodes)) && (
                              <button
                                type="button"
                                onClick={runPreview}
                                className="btn-secondary rounded-lg px-2.5 py-1.5 text-xs font-medium"
                              >
                                {t("刷新预览")}
                              </button>
                            )}
                            {previewZeroNodes &&
                              totalParsedValid > 0 &&
                              hasActiveFilters && (
                                <button
                                  type="button"
                                  onClick={resetAllFilters}
                                  className="btn-secondary rounded-lg px-2.5 py-1.5 text-xs font-medium"
                                >
                                  {t("清空筛选")}
                                </button>
                              )}
                            <button
                              type="button"
                              onClick={clearPreview}
                              aria-label={t("清除预览")}
                              title={t("清除预览")}
                              className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                            >
                              <X className="h-3.5 w-3.5" />
                              <span>{t("清除预览")}</span>
                            </button>
                          </div>
                        </div>

                        {candidateNotice && (
                          <div className="mt-3 rounded-lg border border-[var(--warn-line)] bg-[var(--warn-soft)]/55 px-3 py-2 text-xs text-[var(--ink)]">
                            {candidateNotice}
                          </div>
                        )}

                        {overDiagLimit && diagnosticMaxNodes && (
                          <div
                            role="alert"
                            className="mt-3 text-xs font-medium text-[var(--bad)]"
                          >
                            {t(
                              "当前勾选了 {0} 个节点，超出该诊断模式 {1} 个节点上限，请取消部分节点后再启动。",
                              effectiveSelectedIds.length,
                              diagnosticMaxNodes
                            )}
                          </div>
                        )}

                        {preview &&
                          previewRestrictions.length > 0 &&
                          !previewStale && (
                            <div className="mt-3 space-y-1 text-xs font-medium text-[var(--bad)]">
                              {previewRestrictions.map((r, i) => (
                                <div key={i}>• {r}</div>
                              ))}
                            </div>
                          )}

                        {preview &&
                          previewFailures.length > 0 &&
                          !previewStale && (
                            <div className="mt-3 space-y-1 text-xs text-[var(--bad)]">
                              {previewFailures.map((f, i) => (
                                <div key={i}>
                                  •{" "}
                                  {f.message ||
                                    f.detail ||
                                    f.code ||
                                    t("节点解析失败")}
                                </div>
                              ))}
                            </div>
                          )}

                        {preview &&
                          previewZeroNodes &&
                          previewRestrictions.length === 0 &&
                          !previewStale && (
                            <div className="mt-3 text-xs text-[var(--ink-2)]">
                              {preview.valid > 0
                                ? t(
                                    "当前筛选条件排除了全部 {0} 个节点，请清空筛选或放宽匹配条件。",
                                    preview.valid
                                  )
                                : t(
                                    "未从当前输入中解析出有效代理节点，请检查订阅链接或节点格式。"
                                  )}
                            </div>
                          )}

                        {preview && (preview.warnings || []).length > 0 && (
                          <div className="mt-3 text-xs text-[var(--warn)]">
                            {preview.warnings!.join(" · ")}
                          </div>
                        )}

                        {previewNodesSource.length > 0 && (
                          <div className="mt-3.5 space-y-3 border-t border-[var(--line)] pt-3.5">
                            {/* Search + Protocol Filter Row */}
                            <div className="flex flex-wrap items-center justify-between gap-2.5">
                              {previewNodesSource.length > 4 && (
                                <SearchInput
                                  size="sm"
                                  value={previewSearch}
                                  onChange={setPreviewSearch}
                                  placeholder={t("搜索预览节点、地区或协议…")}
                                  aria-label={t("搜索预览节点或协议…")}
                                  containerClassName="w-full sm:w-72"
                                />
                              )}

                              {previewProtocols.length > 1 && (
                                <div className="flex flex-wrap items-center gap-1">
                                  <button
                                    type="button"
                                    onClick={() => setPreviewProtoFilter("")}
                                    className={`rounded-md border px-2 py-0.5 text-[11px] font-medium transition-colors ${
                                      !previewProtoFilter
                                        ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                        : "border-[var(--line)] bg-[var(--surface-2)]/60 text-[var(--muted)] hover:text-[var(--ink)]"
                                    }`}
                                  >
                                    {t("全部")} ({previewNodesSource.length})
                                  </button>
                                  {previewProtocols.map(([proto, count]) => (
                                    <button
                                      key={proto}
                                      type="button"
                                      onClick={() =>
                                        setPreviewProtoFilter((prev) =>
                                          prev === proto ? "" : proto
                                        )
                                      }
                                      className={`rounded-md border px-2 py-0.5 font-mono text-[11px] font-medium uppercase transition-colors tabular-nums ${
                                        previewProtoFilter === proto
                                          ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                          : "border-[var(--line)] bg-[var(--surface-2)]/60 text-[var(--muted)] hover:text-[var(--ink)]"
                                      }`}
                                    >
                                      {proto} {count}
                                    </button>
                                  ))}
                                </div>
                              )}
                            </div>

                            {/* Interactive Node Subset Selection Toolbar */}
                            {activeCandidateNodes.length > 0 && (
                              <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/40 px-3 py-2 text-xs">
                                <span className="text-[var(--muted)]">
                                  {t("点击节点勾选或取消，仅对已勾选节点提交")}
                                </span>
                                <div className="flex flex-wrap items-center gap-3">
                                  {canSelectAllMatched ? (
                                    <button
                                      type="button"
                                      onClick={() => {
                                        setLaunchError("");
                                        setSelectedNodeIds(
                                          reconcileSelectedNodeIds(
                                            activeCandidateNodes,
                                            [
                                              ...effectiveSelectedIds,
                                              ...matchedIds,
                                            ]
                                          )
                                        );
                                      }}
                                      className="font-semibold text-[var(--brand-ink)] hover:underline"
                                    >
                                      {t("全选当前")}
                                    </button>
                                  ) : (
                                    diagnostic &&
                                    diagnosticMaxNodes &&
                                    matchedNodes.length > 0 && (
                                      <button
                                        type="button"
                                        onClick={() => {
                                          setLaunchError("");
                                          setSelectedNodeIds(
                                            matchedIds.slice(
                                              0,
                                              diagnosticMaxNodes
                                            )
                                          );
                                        }}
                                        className="font-semibold text-[var(--brand-ink)] hover:underline"
                                      >
                                        {t("选前 {0} 个", diagnosticMaxNodes)}
                                      </button>
                                    )
                                  )}
                                  {matchedIds.length > 0 && (
                                    <button
                                      type="button"
                                      onClick={() => {
                                        setLaunchError("");
                                        const matchedSet = new Set(matchedIds);
                                        const toggled = activeCandidateNodes
                                          .map((n) => n.instance_id)
                                          .filter((id) =>
                                            matchedSet.has(id)
                                              ? !selectedSet.has(id)
                                              : selectedSet.has(id)
                                          );
                                        setSelectedNodeIds(toggled);
                                      }}
                                      className="font-medium text-[var(--ink-2)] hover:text-[var(--brand-ink)]"
                                    >
                                      {t("反选当前")}
                                    </button>
                                  )}
                                  {effectiveSelectedIds.length > 0 && (
                                    <button
                                      type="button"
                                      onClick={() => {
                                        setLaunchError("");
                                        setSelectedNodeIds([]);
                                      }}
                                      className="font-medium text-[var(--muted)] hover:text-[var(--bad)]"
                                    >
                                      {t("清空勾选")}
                                    </button>
                                  )}
                                </div>
                              </div>
                            )}

                            {/* Spacious Multi-Column Node Grid */}
                            {matchedNodes.length === 0 ? (
                              <div className="py-3 text-center text-xs text-[var(--muted)]">
                                {t("没有匹配的预览节点")}
                              </div>
                            ) : (
                              <>
                                <div
                                  role="group"
                                  aria-label={t("勾选要测试的节点")}
                                  className={`grid grid-cols-1 gap-1.5 sm:grid-cols-2 xl:grid-cols-3 ${
                                    previewExpanded
                                      ? "max-h-80 overflow-y-auto pr-1"
                                      : ""
                                  }`}
                                >
                                  {visibleNodes.map((n) => {
                                    const checked = selectedSet.has(
                                      n.instance_id
                                    );
                                    return (
                                      <button
                                        key={n.instance_id}
                                        type="button"
                                        role="checkbox"
                                        aria-checked={checked}
                                        data-preview-node-id={n.instance_id}
                                        title={n.name}
                                        onClick={() =>
                                          togglePreviewNode(n.instance_id)
                                        }
                                        className={`flex min-w-0 items-center gap-2 rounded-lg border px-2.5 py-2 text-left text-xs transition-colors ${
                                          checked
                                            ? "border-[var(--brand)] bg-[var(--brand-soft)]/65 text-[var(--ink)]"
                                            : "border-[var(--line)] bg-[var(--surface-2)]/40 text-[var(--muted)] hover:border-[var(--line-strong)] hover:bg-[var(--surface)] hover:text-[var(--ink)]"
                                        }`}
                                      >
                                        <span
                                          aria-hidden="true"
                                          className={`inline-flex h-3.5 w-3.5 shrink-0 items-center justify-center rounded border ${
                                            checked
                                              ? "border-[var(--brand)] bg-[var(--brand)] text-[var(--brand-on)]"
                                              : "border-[var(--line-strong)] bg-[var(--surface)]"
                                          }`}
                                        >
                                          {checked && (
                                            <Check className="h-2.5 w-2.5" />
                                          )}
                                        </span>
                                        <span className="min-w-0 flex-1 truncate font-medium">
                                          <FlagText text={n.name} size="xs" />
                                        </span>
                                        <span className="shrink-0 rounded bg-[var(--surface)]/80 px-1.5 py-0.5 font-mono text-[10px] uppercase text-[var(--muted)]">
                                          {n.protocol}
                                        </span>
                                      </button>
                                    );
                                  })}
                                </div>

                                {(hiddenCount > 0 ||
                                  (previewExpanded &&
                                    matchedNodes.length > collapsedLimit)) && (
                                  <div className="flex justify-center pt-1">
                                    {hiddenCount > 0 ? (
                                      <button
                                        type="button"
                                        onClick={() => setPreviewExpanded(true)}
                                        className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-medium text-[var(--brand-ink)]"
                                      >
                                        +{hiddenCount} {t("展开全部节点")}
                                      </button>
                                    ) : (
                                      <button
                                        type="button"
                                        onClick={() => setPreviewExpanded(false)}
                                        className="btn-ghost rounded-lg px-3 py-1.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                                      >
                                        {t("收起节点列表")}
                                      </button>
                                    )}
                                  </div>
                                )}
                              </>
                            )}
                          </div>
                        )}
                      </div>
                    </section>
                  );
                })()}

            {/* Card 2: Test Backend Selector */}
            <section
              id="wb-step-backend"
              className="card-surface overflow-hidden rounded-xl"
            >
              <BackendSelectorBar
                backends={catalog?.backends || []}
                selectedBackends={selectedBackends}
                pinnedBackends={catalog?.default_backends_pinned || []}
                pinnedOfflineNames={pinnedOfflineNames}
                maxBackends={Math.max(1, catalog?.max_backends || 1)}
                selectionMode={selectionMode}
                onToggleBackend={toggleBackend}
                onChangeSelectedBackends={handleChangeSelectedBackends}
              />
            </section>

            {/* Card 3: Test Mode / Items / Diagnostic Picker + In-Place Advanced Drawer */}
            <section className="card-surface overflow-hidden rounded-xl">
              {hasDiagnosticCapability && !protectedSubscription && (
                <div className="flex flex-wrap items-center justify-between gap-2 border-b border-[var(--line)] bg-[var(--surface-2)]/25 px-4 py-2.5 sm:px-5">
                  <SegmentedControl<"standard" | "diagnostic">
                    size="sm"
                    ariaLabel={t("测试类型")}
                    value={showDiagnosticPane ? "diagnostic" : "standard"}
                    onChange={(nextTab) => {
                      setDiagnosticConflictNotice("");
                      setCandidateNotice("");
                      setLaunchError("");
                      if (nextTab === "standard") {
                        setDiagnostic("");
                        setDiagnosticOpen(false);
                        if (preview?.params?.diagnostic) {
                          setPreview(null);
                          setPreviewConfigKey("");
                        }
                      } else {
                        setDiagnosticOpen(true);
                      }
                    }}
                    options={[
                      { value: "standard", label: t("常规测速") },
                      {
                        value: "diagnostic",
                        label: t("高级诊断"),
                        icon: <Radio className="h-3.5 w-3.5" />,
                      },
                    ]}
                  />

                  {diagnostic && (
                    <Badge tone="brand">{t(diagnosticLabels[diagnostic])}</Badge>
                  )}
                </div>
              )}

              <div id="wb-step-items">
                {showDiagnosticPane ? (
                  <div className="p-4 sm:p-5">
                    <DiagnosticPicker
                      hideResetButton
                      loadedDirectionControls={loadedDirectionControls}
                      backends={diagnosticHosts}
                      items={selectedItems}
                      mode={diagnostic}
                      disabled={submitting}
                      configChangedNotice={diagnosticConflictNotice}
                      params={(!previewStale && preview?.params) || currentParams}
                      count={effectiveNodeCount}
                      onChange={(nextMode) => {
                        setDiagnostic(nextMode);
                        setDiagnosticConflictNotice("");
                        setCandidateNotice("");
                        setLaunchError("");
                        if (nextMode) {
                          setDiagnosticOpen(true);
                        }
                        if (preview && preview.params?.diagnostic !== nextMode) {
                          setPreview(null);
                          setPreviewConfigKey("");
                        }
                      }}
                    />
                  </div>
                ) : (
                  <TestItemsBar
                    groupId={activeGroup}
                    quickPresets={catalog?.quick_presets || []}
                    rules={catalog?.rules || []}
                    items={catalog?.items || []}
                    itemsById={itemsById}
                    selectedItems={selectedItems}
                    activePresetId={activePresetId}
                    editingRuleId={editingRuleId}
                    ruleModified={ruleModified}
                    defaultItemsSource={defaultItemsSource}
                    unavailableSelected={unavailableSelected}
                    availabilityOf={availabilityOf}
                    onSelectPreset={selectPreset}
                    onSelectRule={(rule) => applyRuleToState(rule, catalog)}
                    onToggleItem={onItemClick}
                    onSelectCategoryAll={handleSelectCategoryAll}
                    onClearCategory={handleClearCategory}
                    onRemoveUnavailable={removeUnavailableItems}
                    canSaveSpaceDefault={canSaveRule}
                    savingSpaceDefault={savingSpaceDefault}
                    onOpenSaveSpaceDefault={() => {
                      const hasPinned =
                        (catalog?.default_backends_pinned || []).length > 0;
                      setPinDefaultBackends(
                        hasPinned && selectedBackends.length > 0
                      );
                      setSpaceDefaultModalOpen(true);
                    }}
                  />
                )}
              </div>

              {/* In-Place Progressive Disclosure Bar & Immediate AdvancedDrawer */}
              <div
                id="workbench-advanced"
                className="border-t border-[var(--line)] bg-[var(--surface-2)]/20 px-4 py-3 sm:px-5"
              >
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <button
                    type="button"
                    aria-expanded={advancedOpen}
                    onClick={() => setAdvancedOpen((v) => !v)}
                    className={`inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium transition-colors ${
                      advancedOpen || advancedOverrideCount > 0
                        ? "border border-[var(--brand-line)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                        : "btn-ghost text-[var(--ink-2)] hover:text-[var(--ink)]"
                    }`}
                  >
                    <SlidersHorizontal className="h-3.5 w-3.5" />
                    <span>{t("筛选与高级参数")}</span>
                    {advancedOverrideCount > 0 && (
                      <span className="rounded-md bg-[var(--brand)] px-1.5 py-px text-[11px] font-semibold text-[var(--brand-on)] tabular-nums">
                        {advancedOverrideCount}
                      </span>
                    )}
                    {advancedOpen ? (
                      <ChevronUp className="h-3.5 w-3.5" />
                    ) : (
                      <ChevronDown className="h-3.5 w-3.5 opacity-70" />
                    )}
                  </button>

                  {!hasDiagnosticCapability &&
                    account?.role === "admin" &&
                    !activeGroup && (
                      <a
                        href="#admin/backends"
                        className="btn-ghost inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--brand-ink)]"
                      >
                        <Radio className="h-3.5 w-3.5" />
                        <span>
                          {t("高级网络诊断")} · {t("前往测速后端开启")}
                        </span>
                      </a>
                    )}
                </div>

                {!showDiagnosticPane && workbenchDiagnosticBlocked && (
                  <AlertBanner
                    tone="bad"
                    className="mt-3"
                    title={workbenchDiagnosticBlocked}
                    actions={
                      <button
                        type="button"
                        onClick={() => setDiagnosticOpen(true)}
                        className="btn-secondary rounded-lg px-2.5 py-1 text-xs font-medium"
                      >
                        {t("展开高级诊断")}
                      </button>
                    }
                  />
                )}

                {!showDiagnosticPane &&
                  !workbenchDiagnosticBlocked &&
                  diagnosticConflictNotice && (
                    <AlertBanner
                      tone="warn"
                      className="mt-3"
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

                {advancedOpen && (
                  <div className="mt-3">
                    <AdvancedDrawer
                      activeTab={advancedTab}
                      onTabChange={setAdvancedTab}
                      onClose={() => setAdvancedOpen(false)}
                      hasActiveFilters={hasActiveFilters}
                      includeText={includeText}
                      onChangeIncludeText={(v) => {
                        setIncludeText(v);
                        if (editingRuleId) setRuleModified(true);
                      }}
                      excludeText={excludeText}
                      onChangeExcludeText={(v) => {
                        setExcludeText(v);
                        if (editingRuleId) setRuleModified(true);
                      }}
                      includeRegex={includeRegex}
                      onChangeIncludeRegex={(v) => {
                        setIncludeRegex(v);
                        if (editingRuleId) setRuleModified(true);
                      }}
                      includeRegexErr={includeRegexErr}
                      excludeRegex={excludeRegex}
                      onChangeExcludeRegex={(v) => {
                        setExcludeRegex(v);
                        if (editingRuleId) setRuleModified(true);
                      }}
                      excludeRegexErr={excludeRegexErr}
                      selectedProtocols={selectedProtocols}
                      onToggleProtocol={(proto) => {
                        if (editingRuleId) setRuleModified(true);
                        setSelectedProtocols((prev) =>
                          prev.includes(proto)
                            ? prev.filter((x) => x !== proto)
                            : [...prev, proto]
                        );
                      }}
                      onResetFilters={resetAllFilters}
                      selectedBackendsCount={selectedBackends.length}
                      hasDownloadItem={hasDownloadItem}
                      hasUploadItem={hasUploadItem}
                      effectiveSpeed={effectiveSpeed}
                      downloadSec={downloadSec}
                      onChangeDownloadSec={(v) => {
                        setDownloadSec(v);
                        if (editingRuleId) setRuleModified(true);
                      }}
                      uploadSec={uploadSec}
                      onChangeUploadSec={(v) => {
                        setUploadSec(v);
                        if (editingRuleId) setRuleModified(true);
                      }}
                      downloadThreads={downloadThreads}
                      onChangeDownloadThreads={(v) => {
                        setDownloadThreads(v);
                        if (editingRuleId) setRuleModified(true);
                      }}
                      uploadThreads={uploadThreads}
                      onChangeUploadThreads={(v) => {
                        setUploadThreads(v);
                        if (editingRuleId) setRuleModified(true);
                      }}
                      perNodeDlMiB={perNodeDlMiB}
                      onChangePerNodeDlMiB={(v) => {
                        setPerNodeDlMiB(v);
                        if (editingRuleId) setRuleModified(true);
                      }}
                      perNodeUlMiB={perNodeUlMiB}
                      onChangePerNodeUlMiB={(v) => {
                        setPerNodeUlMiB(v);
                        if (editingRuleId) setRuleModified(true);
                      }}
                      concurrency={concurrency}
                      onChangeConcurrency={(v) => {
                        setConcurrency(v);
                        if (editingRuleId) setRuleModified(true);
                      }}
                      singleTimeout={singleTimeout}
                      onChangeSingleTimeout={(v) => {
                        setSingleTimeout(v);
                        if (editingRuleId) setRuleModified(true);
                      }}
                      defaultSingleTimeout={
                        catalog?.default_params?.single_timeout_seconds || 10
                      }
                      scriptTimeout={scriptTimeout}
                      onChangeScriptTimeout={(v) => {
                        setScriptTimeout(v);
                        if (editingRuleId) setRuleModified(true);
                      }}
                      defaultScriptTimeout={
                        catalog?.default_params?.script_timeout_seconds || 20
                      }
                      sortBy={sortBy}
                      onChangeSortBy={(v) => {
                        setSortBy(v);
                        if (editingRuleId) setRuleModified(true);
                      }}
                      backendMode={backendMode}
                      onChangeBackendMode={(v) => {
                        setBackendMode(v);
                        if (editingRuleId) setRuleModified(true);
                      }}
                      ephemeral={ephemeral}
                      onChangeEphemeral={setEphemeral}
                    />
                  </div>
                )}
              </div>
            </section>
          </div>

          {/* Right Sticky Execution Summary, Feedback, Interactive Preview & Recent Tasks */}
          <aside className="min-w-0 space-y-4 lg:sticky lg:top-[68px]">
            {/* Execution Summary & Primary Launch Card */}
            <section
              className={
                canSaveRule || unconfirmed
                  ? "card-surface rounded-xl"
                  : "md:rounded-xl md:border md:border-[var(--line)] md:bg-[var(--surface)] md:shadow-[var(--shadow-xs)]"
              }
            >
              {/* Desktop / Tablet Structured Config Summary */}
              <div className="hidden p-4 md:block sm:p-5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="truncate text-sm font-semibold tracking-tight text-[var(--ink)]">
                    {activeSpaceName}
                  </span>
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Badge tone={diagnostic ? "brand" : "neutral"}>
                      {diagnostic ? t("高级诊断") : t("常规测速")}
                    </Badge>
                    {ephemeral && (
                      <Badge tone="warn">
                        <Shield className="h-3 w-3" />
                        {t("零存留")}
                      </Badge>
                    )}
                  </div>
                </div>

                <dl className="mt-3.5 space-y-2 border-t border-[var(--line)] pt-3.5 text-xs">
                  <div className="flex items-start justify-between gap-3">
                    <dt className="shrink-0 text-[var(--muted)]">
                      {t("测速后端")}
                    </dt>
                    <dd
                      className={`min-w-0 truncate text-right font-medium ${
                        selectedBackendNames.length > 0
                          ? "text-[var(--ink)]"
                          : "text-[var(--warn)]"
                      }`}
                      title={selectedBackendNames.join(" + ")}
                    >
                      {selectedBackendNames.length > 0
                        ? selectedBackendNames.join(" + ")
                        : t("未选择")}
                    </dd>
                  </div>

                  <div className="flex items-start justify-between gap-3">
                    <dt className="shrink-0 text-[var(--muted)]">
                      {t("测试方案")}
                    </dt>
                    <dd className="min-w-0 truncate text-right font-medium text-[var(--ink)] tabular-nums">
                      {summaryPlanLabel}
                    </dd>
                  </div>

                  {summaryNodeLabel && (
                    <div className="flex items-start justify-between gap-3">
                      <dt className="shrink-0 text-[var(--muted)]">
                        {t("节点来源")}
                      </dt>
                      <dd className="min-w-0 truncate text-right font-medium text-[var(--ink)] tabular-nums">
                        {summaryNodeLabel}
                      </dd>
                    </div>
                  )}

                  {preview &&
                    !previewStale &&
                    (preview.estimate?.download_bytes > 0 ||
                      preview.estimate?.upload_bytes > 0) && (
                      <div className="flex items-start justify-between gap-3">
                        <dt className="shrink-0 text-[var(--muted)]">
                          {t("预估消耗")}
                        </dt>
                        <dd className="min-w-0 truncate text-right font-medium text-[var(--brand-ink)] tabular-nums">
                          {preview.estimate.download_bytes > 0 &&
                            `↓ ${formatBytes(preview.estimate.download_bytes)}`}
                          {preview.estimate.download_bytes > 0 &&
                            preview.estimate.upload_bytes > 0 &&
                            " · "}
                          {preview.estimate.upload_bytes > 0 &&
                            `↑ ${formatBytes(preview.estimate.upload_bytes)}`}
                        </dd>
                      </div>
                    )}

                  {catalog?.usage && catalog.usage.limits.tasks > 0 && (
                    <div className="flex items-start justify-between gap-3">
                      <dt className="shrink-0 text-[var(--muted)]">
                        {t("本月剩余次数")}
                      </dt>
                      <dd className="min-w-0 truncate text-right font-medium text-[var(--ink-2)] tabular-nums">
                        {catalog.usage.remaining.tasks} /{" "}
                        {catalog.usage.limits.tasks}
                      </dd>
                    </div>
                  )}

                  {advancedOverrideCount > 0 && (
                    <div className="flex items-center justify-between gap-3">
                      <dt className="shrink-0 text-[var(--muted)]">
                        {t("筛选与高级参数")}
                      </dt>
                      <dd>
                        <button
                          type="button"
                          onClick={() => {
                            setAdvancedOpen(true);
                            document
                              .getElementById("workbench-advanced")
                              ?.scrollIntoView({
                                behavior: "smooth",
                                block: "nearest",
                              });
                          }}
                          className="font-medium text-[var(--brand-ink)] tabular-nums hover:underline"
                        >
                          {t("已启用 {0} 项", advancedOverrideCount)}
                        </button>
                      </dd>
                    </div>
                  )}
                </dl>
              </div>

              {unconfirmed && (
                <div
                  role="alert"
                  className="mx-4 my-3 space-y-1 rounded-xl border border-[var(--warn-line)] bg-[var(--warn-soft)] p-3 text-xs text-[var(--warn)] md:mt-0 sm:mx-5"
                >
                  <p>
                    {t(
                      "请先检查任务历史。重复提交会创建新任务并再次消耗额度。"
                    )}
                  </p>
                  <a
                    className="font-semibold underline underline-offset-2"
                    href="#history"
                  >
                    {t("任务历史")}
                  </a>
                </div>
              )}

              {/* Unified Launch Controls (mobile fixed via .launch-actions, desktop inside sticky card) */}
              <div className="launch-actions md:flex md:items-center md:justify-end md:gap-2 md:border-t md:border-[var(--line)] md:px-4 md:py-3.5 lg:flex-col lg:items-stretch sm:md:px-5">
                <div className="min-w-0 text-xs md:hidden">
                  <div className="truncate font-semibold text-[var(--ink)]">
                    {activeSpaceName}
                    {selectedBackendNames.length > 0 && (
                      <span className="font-normal text-[var(--muted)]">
                        {" "}
                        · {selectedBackendNames.join(" + ")}
                      </span>
                    )}
                  </div>
                  <div className="truncate text-[11px] text-[var(--muted)] tabular-nums">
                    {selectedBackendNames.length === 0 ? (
                      <span className="font-medium text-[var(--warn)]">
                        {t("未选择")}
                      </span>
                    ) : isSubsetSelected ? (
                      t(
                        "已选 {0} / {1} 节点",
                        effectiveSelectedIds.length,
                        activeCandidateNodes.length
                      )
                    ) : (
                      summaryPlanLabel
                    )}
                  </div>
                </div>

                <button
                  type="button"
                  disabled={
                    previewing ||
                    submitting ||
                    needsBackendPick ||
                    protectedSubscription
                  }
                  onClick={runPreview}
                  className="btn-secondary inline-flex shrink-0 items-center justify-center gap-1.5 rounded-lg px-3 py-2 text-xs font-medium md:px-3.5 lg:order-2 lg:w-full"
                >
                  {previewing ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <Eye className="h-3.5 w-3.5" />
                  )}
                  <span className="md:hidden">{t("预览")}</span>
                  <span className="hidden md:inline">{t("预览节点")}</span>
                </button>

                <button
                  type="button"
                  data-main="true"
                  disabled={
                    submitting ||
                    inputTooLarge ||
                    needsBackendPick ||
                    Boolean(diagnostic && previewing)
                  }
                  onClick={startTest}
                  className="btn-primary inline-flex shrink-0 items-center justify-center gap-2 rounded-lg px-4 py-2.5 text-sm font-semibold md:px-5 lg:order-1 lg:w-full"
                >
                  {submitting ? (
                    <Loader2 className="h-4 w-4 animate-spin" />
                  ) : (
                    <Play className="h-4 w-4 fill-current" />
                  )}
                  <span>
                    {submitting
                      ? t("正在提交…")
                      : needsBackendPick
                        ? t("请先选择测速后端")
                        : diagnostic
                          ? activeCandidateNodes.length > 0
                            ? effectiveSelectedIds.length > 0
                              ? t("开始诊断（{0}）", effectiveSelectedIds.length)
                              : t("请勾选诊断节点")
                            : preview && !previewStale
                              ? t("开始诊断")
                              : t("预览诊断")
                          : unconfirmed
                            ? t("重新提交")
                            : t("开始测试")}
                  </span>
                  {!needsBackendPick && !submitting && (
                    <kbd
                      aria-hidden="true"
                      className="hidden rounded-md bg-black/15 px-1.5 py-0.5 font-mono text-[11px] font-semibold text-[var(--brand-on)]/90 sm:inline-block"
                    >
                      {isMac ? "⌘↵" : "Ctrl↵"}
                    </kbd>
                  )}
                </button>
              </div>

              {canSaveRule && (
                <div className="flex items-center justify-between gap-2 px-4 py-2.5 md:border-t md:border-[var(--line)] sm:px-5">
                  <button
                    type="button"
                    onClick={() => {
                      if (editingRule) {
                        setSaveMode("update");
                        setRuleName(editingRule.name);
                        setRuleDesc(editingRule.description || "");
                        setRuleDefault(Boolean(editingRule.is_default));
                      } else {
                        setSaveMode("create");
                        setRuleName("");
                        setRuleDesc("");
                        setRuleDefault(false);
                      }
                      setSaveModalOpen(true);
                    }}
                    className="btn-ghost inline-flex w-full items-center justify-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--brand-ink)]"
                  >
                    <Save className="h-3.5 w-3.5" />
                    <span>
                      {editingRule
                        ? t("保存 / 更新预设")
                        : t("保存为常用预设")}
                    </span>
                  </button>
                </div>
              )}
            </section>

            {/* Inline Launch Error Diagnostics */}
            {launchError && (
              <div id="workbench-feedback" className="scroll-mt-24 space-y-3">
                {(() => {
                    const diagUnavailable = Array.isArray(
                      diagnostics?.unavailable
                    )
                      ? (diagnostics!.unavailable as unknown[])
                          .map((id) => String(id || "").trim())
                          .filter(Boolean)
                      : [];
                    const removableUnavailable = diagUnavailable.filter((id) =>
                      selectedItems.includes(id)
                    );
                    const showResetFilter =
                      hasActiveFilters &&
                      preview &&
                      preview.filtered <= 0 &&
                      preview.valid > 0;
                    return (
                      <AlertBanner
                        tone="bad"
                        title={launchError}
                        actions={
                          removableUnavailable.length > 0 || showResetFilter ? (
                            <div className="flex flex-wrap items-center gap-1.5">
                              {removableUnavailable.length > 0 && (
                                <button
                                  type="button"
                                  onClick={() => {
                                    const drop = new Set(removableUnavailable);
                                    setActivePresetId("");
                                    if (editingRuleId) setRuleModified(true);
                                    setSelectedItems((prev) =>
                                      prev.filter((id) => !drop.has(id))
                                    );
                                    setLaunchError("");
                                    setDiagnostics(null);
                                    toast(
                                      t(
                                        "已移除 {0} 个不可用检测项。",
                                        removableUnavailable.length
                                      ),
                                      "ok"
                                    );
                                  }}
                                  className="btn-secondary rounded-lg px-2.5 py-1 text-xs font-medium"
                                >
                                  {t("移除不可用项")}
                                </button>
                              )}
                              {showResetFilter && (
                                <button
                                  type="button"
                                  onClick={resetAllFilters}
                                  className="btn-secondary rounded-lg px-2.5 py-1 text-xs font-medium"
                                >
                                  {t("清空筛选")}
                                </button>
                              )}
                            </div>
                          ) : undefined
                        }
                      >
                        {diagnostics && (
                          <div className="mt-1.5 space-y-1 text-xs">
                            {diagUnavailable.length > 0 && (
                              <div>
                                • {t("不可用检测项")}：
                                {diagUnavailable
                                  .map((id) =>
                                    formatItemLabel(id, itemLabelsById)
                                  )
                                  .join(getLang() === "en" ? ", " : "、")}
                              </div>
                            )}
                            {Array.isArray(diagnostics.failures) &&
                              diagnostics.failures.map((f, i) => (
                                <div key={i}>
                                  •{" "}
                                  {String(
                                    (f as { message?: string }).message || ""
                                  )}
                                </div>
                              ))}
                            {Array.isArray(diagnostics.restrictions) &&
                              diagnostics.restrictions.map((r, i) => (
                                <div key={i}>• {String(r)}</div>
                              ))}
                            {Array.isArray(diagnostics.offline_backends) &&
                              diagnostics.offline_backends.length > 0 && (
                                <div>
                                  • {t("离线后端")}：
                                  {diagnostics.offline_backends.join(", ")}
                                </div>
                              )}
                          </div>
                        )}
                      </AlertBanner>
                    );
                  })()}
              </div>
            )}

            {/* Live Engine Status & Collapsed-by-Default Recent Tasks */}
            <RecentTasksBar
              tasks={recentTasks}
              onlineBackendsCount={onlineBackends.length}
              totalBackendsCount={(catalog?.backends || []).length}
              actorId={account?.id}
              onRetest={retestRecent}
              retestingTaskId={retestingTaskId}
            />
          </aside>
        </div>
        </div>
      )}

      {/* Quick Save to Subscription Library Modal (R3/R4) */}
      <Modal
        open={saveSubModalOpen}
        onClose={() => !savingSub && setSaveSubModalOpen(false)}
        title={t("保存到订阅库")}
        subtitle={t(
          "将当前节点来源静态加密收藏到「{0}」，后续可一键开测、追踪趋势或配置定时巡检。",
          activeSpaceName
        )}
        size="md"
        footer={
          <>
            <button
              type="button"
              disabled={savingSub}
              onClick={() => setSaveSubModalOpen(false)}
              className="btn-secondary rounded-lg px-3.5 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="quick-save-sub-form"
              disabled={savingSub}
              className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
            >
              {savingSub ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <BookmarkPlus className="h-3.5 w-3.5" />
              )}
              <span>{t("存入订阅库")}</span>
            </button>
          </>
        }
      >
        <form
          id="quick-save-sub-form"
          onSubmit={(e) => void handleQuickSaveSubscription(e)}
          className="space-y-3.5"
        >
          {saveSubError && <AlertBanner tone="bad" title={saveSubError} />}

          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("订阅名称")} *</span>
            <input
              type="text"
              required
              autoFocus
              maxLength={100}
              value={saveSubName}
              onChange={(e) => setSaveSubName(e.target.value)}
              placeholder={t("例如：主力机场 / 香港专线")}
              className="field-input"
            />
          </label>

          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("分组标签（逗号分隔，可选）")}</span>
            <input
              type="text"
              value={saveSubTags}
              onChange={(e) => setSaveSubTags(e.target.value)}
              placeholder={t("例如：主力, 亚太, 流媒体")}
              className="field-input"
            />
          </label>

          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("备注（可选）")}</span>
            <input
              type="text"
              maxLength={500}
              value={saveSubNote}
              onChange={(e) => setSaveSubNote(e.target.value)}
              placeholder={t("简短备注订阅套餐或特点")}
              className="field-input"
            />
          </label>
        </form>
      </Modal>

      {/* Save / Update Saved Preset Modal */}
      <Modal
        open={saveModalOpen}
        onClose={() => setSaveModalOpen(false)}
        title={
          saveMode === "update" && editingRule
            ? t("更新常用预设")
            : t("保存为常用预设")
        }
        subtitle={t(
          "保存当前选中的检测项、筛选条件与执行参数，方便下次一键调用。"
        )}
        size="md"
        footer={
          <>
            <button
              type="button"
              onClick={() => setSaveModalOpen(false)}
              className="btn-secondary rounded-lg px-3.5 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="save-rule-form"
              disabled={savingRule}
              className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
            >
              {savingRule && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {saveMode === "update" && editingRule ? t("更新预设") : t("保存预设")}
            </button>
          </>
        }
      >
        <form id="save-rule-form" onSubmit={saveAsRule} className="space-y-3.5">
          {editingRule && (
            <div className="flex flex-wrap gap-2 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/50 p-2 text-xs">
              <button
                type="button"
                onClick={() => {
                  setSaveMode("update");
                  setRuleName(editingRule.name);
                  setRuleDesc(editingRule.description || "");
                  setRuleDefault(Boolean(editingRule.is_default));
                }}
                className={`flex-1 rounded-lg px-3 py-1.5 font-medium transition-colors ${
                  saveMode === "update"
                    ? "bg-[var(--brand)] text-[var(--brand-on)]"
                    : "text-[var(--ink-2)] hover:bg-[var(--surface)]"
                }`}
              >
                {t("原地更新「{0}」", editingRule.name)}
              </button>
              <button
                type="button"
                onClick={() => {
                  setSaveMode("create");
                  setRuleName(`${editingRule.name} (${t("副本")})`);
                  setRuleDefault(false);
                }}
                className={`flex-1 rounded-lg px-3 py-1.5 font-medium transition-colors ${
                  saveMode === "create"
                    ? "bg-[var(--brand)] text-[var(--brand-on)]"
                    : "text-[var(--ink-2)] hover:bg-[var(--surface)]"
                }`}
              >
                {t("另存为新预设")}
              </button>
            </div>
          )}

          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("预设名称")}</span>
            <input
              type="text"
              required
              autoFocus
              value={ruleName}
              onChange={(e) => setRuleName(e.target.value)}
              placeholder={t("例如：香港解锁速测")}
              className="field-input"
            />
          </label>
          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("说明（可选）")}</span>
            <input
              type="text"
              value={ruleDesc}
              onChange={(e) => setRuleDesc(e.target.value)}
              placeholder={t("简短备注该预设的用途")}
              className="field-input"
            />
          </label>
          <Toggle
            checked={ruleDefault}
            onChange={setRuleDefault}
            label={t("设为默认备选方案")}
            description={t("空间默认配置优先；未设置空间自定义默认项时将使用此预设。")}
          />
        </form>
      </Modal>

      {/* Save Space Default Modal */}
      <Modal
        open={spaceDefaultModalOpen}
        onClose={() => setSpaceDefaultModalOpen(false)}
        title={activeGroup ? t("设为本群默认配置") : t("设为个人默认配置")}
        subtitle={
          activeGroup
            ? t(
                "保存后，本群在 Web 工作台、群 /invite 与 /test@bot 中均会默认使用此配置，且不会被个人偏好覆盖。"
              )
            : t(
                "保存后，个人空间在 Web 工作台与 Telegram 私聊中均会默认使用此配置。"
              )
        }
        size="sm"
        footer={
          <>
            <button
              type="button"
              onClick={() => setSpaceDefaultModalOpen(false)}
              className="btn-secondary rounded-lg px-3.5 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="button"
              disabled={savingSpaceDefault}
              onClick={saveSpaceDefault}
              className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
            >
              {savingSpaceDefault ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Pin className="h-3.5 w-3.5" />
              )}
              {t("确认保存")}
            </button>
          </>
        }
      >
        <div className="space-y-4 text-xs">
          <div>
            <div className="mb-1.5 font-medium text-[var(--ink-2)]">
              {t("将保存为默认测试项目（{0} 项）", selectedItems.length)}
            </div>
            <div className="flex flex-wrap gap-1.5 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/40 p-2.5">
              {selectedItems.map((id) => (
                <Badge key={id} tone="neutral">
                  {itemsById.get(id)?.label || id}
                </Badge>
              ))}
            </div>
          </div>

          <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/30 p-3">
            <Toggle
              checked={pinDefaultBackends}
              onChange={setPinDefaultBackends}
              disabled={selectedBackends.length === 0}
              label={
                selectedBackends.length > 0
                  ? t(
                      "同时固定当前测速后端为默认（{0}）",
                      selectedBackends
                        .map(
                          (id) =>
                            catalog?.backends?.find((b) => b.id === id)?.name ||
                            id
                        )
                        .join(", ")
                    )
                  : t("固定默认测速后端（当前未选择后端）")
              }
              description={t(
                "关闭时保持「每次手动选择」：存在多个在线测速后端时由使用者显式点选。"
              )}
            />
          </div>
        </div>
      </Modal>
    </div>
  );
}
