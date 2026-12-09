import React, { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  AlertTriangle,
  Bookmark,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Eye,
  FileUp,
  Filter,
  Gauge,
  Globe,
  Loader2,
  Play,
  Save,
  Server,
  Shield,
  SlidersHorizontal,
  Sparkles,
  Trash2,
  X,
  Zap,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api, apiDel, apiPost, apiPut, ApiError } from "@/lib/api";
import { detectInputSummary, formatBytes, MiB } from "@/lib/format";
import { navigateTo } from "@/lib/router";
import { backendNotice, itemAvailability } from "@/lib/itemAvailability";
import {
  allowedThreadPresets,
  combineEffectiveSpeed,
  ENGINE_MAX_THREADS,
} from "@/lib/speedEffective";
import { PagedList } from "@/components/PagedList";
import {
  AlertBanner,
  Badge,
  Card,
  EmptyState,
  Modal,
  SearchInput,
  SegmentedControl,
  Select,
  Skeleton,
  Toggle,
} from "@/components/ui";
import { FilterPresetsBar } from "@/components/workbench/FilterPresetsBar";
import { RecentTasksBar } from "@/components/workbench/RecentTasksBar";
import type {
  CatalogView,
  NodeFilter,
  PreviewResponse,
  Rule,
  TaskParams,
  TaskStatus,
  TestItem,
} from "@/types/api";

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

const SORT_OPTIONS = [
  { value: "", label: "默认顺序（保持原序）" },
  { value: "latency_asc", label: "延迟从低到高" },
  { value: "download_desc", label: "下载速度从高到低" },
  { value: "upload_desc", label: "上传速度从高到低" },
  { value: "unlocks_desc", label: "解锁数量从多到少" },
  { value: "name", label: "节点名称排序" },
];

const CATEGORY_LABELS: Record<string, string> = {
  connectivity: "基础连通与延迟",
  latency: "基础连通与延迟",
  bandwidth: "带宽测速",
  topology: "入口与出口拓扑",
  service: "流媒体与 AI 解锁",
  script: "扩展脚本",
};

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

export function WorkbenchPage({
  draftKey,
  ruleKey,
}: {
  draftKey?: string;
  ruleKey?: string;
}) {
  const {
    account,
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

  // Source input state
  const [inputText, setInputText] = useState("");
  const [fileName, setFileName] = useState("");
  const [httpKind, setHttpKind] = useState<"auto" | "share_links">("auto");
  const [dragActive, setDragActive] = useState(false);
  const fileInputRef = useRef<HTMLInputElement>(null);

  // Scenario / Rule selection
  const [activePresetId, setActivePresetId] = useState<string>("");
  const [activeRuleId, setActiveRuleId] = useState<string>("");

  // Advanced layered panel state
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [advancedTab, setAdvancedTab] = useState<"items" | "filter" | "params">(
    "items"
  );
  const [selectedItems, setSelectedItems] = useState<string[]>([]);
  const [selectedBackends, setSelectedBackends] = useState<string[]>([]);
  const [itemSearch, setItemSearch] = useState("");

  // Filter state
  const [includeText, setIncludeText] = useState("");
  const [excludeText, setExcludeText] = useState("");
  const [includeRegex, setIncludeRegex] = useState("");
  const [excludeRegex, setExcludeRegex] = useState("");
  const [selectedProtocols, setSelectedProtocols] = useState<string[]>([]);

  // Execution params (bandwidth values preserved even when hidden)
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
  const [ephemeral, setEphemeral] = useState(false);

  // Preview state + invalidation key + interactive protocol filter
  const [preview, setPreview] = useState<PreviewResponse | null>(null);
  const [previewConfigKey, setPreviewConfigKey] = useState<string>("");
  const [previewing, setPreviewing] = useState(false);
  const [previewSearch, setPreviewSearch] = useState("");
  const [previewProtoFilter, setPreviewProtoFilter] = useState<string>("");
  const [previewExpanded, setPreviewExpanded] = useState(false);

  // Launch state & inline diagnostics
  const [submitting, setSubmitting] = useState(false);
  const [launchError, setLaunchError] = useState("");
  const [diagnostics, setDiagnostics] = useState<Record<string, unknown> | null>(
    null
  );

  // Save preset modal
  const [saveModalOpen, setSaveModalOpen] = useState(false);
  const [ruleName, setRuleName] = useState("");
  const [ruleDesc, setRuleDesc] = useState("");
  const [ruleDefault, setRuleDefault] = useState(false);
  const [savingRule, setSavingRule] = useState(false);

  const canSaveRule = !activeGroup || canManageGroup;

  const applyRuleToState = useCallback((rule: Rule, cat?: CatalogView | null) => {
    setActiveRuleId(rule.id);
    setActivePresetId("");
    if (rule.items?.length) setSelectedItems(rule.items);
    if (rule.backends?.length) {
      const validIds = cat
        ? rule.backends.filter((id) => (cat.backends ?? []).some((b) => b.id === id))
        : rule.backends;
      if (validIds.length) setSelectedBackends(validIds);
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

  const loadData = useCallback(async () => {
    setLoading(true);
    setLoadError("");
    setLoadedDraft(null);
    try {
      const qs = activeGroup
        ? `?group_id=${encodeURIComponent(activeGroup)}`
        : "";
      const [cat, tasksRes] = await Promise.all([
        api<CatalogView>(`/v1/catalog${qs}`),
        api<{ tasks: TaskStatus[] }>(`/v1/tasks${qs}`).catch(() => ({
          tasks: [],
        })),
      ]);
      setCatalog(cat);
      setRecentTasks((tasksRes.tasks || []).slice(0, 5));

      const initBackends = cat.default_backends?.length
        ? cat.default_backends
        : (cat.backends ?? [])
            .filter((b) => b.state === "online")
            .slice(0, Math.max(1, cat.max_backends || 1))
            .map((b) => b.id);
      setSelectedBackends(initBackends);

      const defaultPreset = cat.quick_presets?.[0];
      const prefRule = cat.preferences?.default_rule_id
        ? cat.rules?.find((r) => r.id === cat.preferences.default_rule_id)
        : cat.rules?.find((r) => r.is_default);

      if (draftKey) {
        const resolved = await api<{ resource: PreviewResponse }>(
          `/v1/workspace/draft/${encodeURIComponent(draftKey)}`
        );
        setLoadedDraft(resolved.resource);
      } else if (ruleKey) {
        const resolved = await api<{ resource: Rule }>(
          `/v1/workspace/rule/${encodeURIComponent(ruleKey)}`
        );
        applyRuleToState(resolved.resource, cat);
      } else if (prefRule) {
        applyRuleToState(prefRule, cat);
      } else if (cat.preferences?.last_items?.length) {
        setSelectedItems(cat.preferences.last_items);
        setActivePresetId("");
      } else if (defaultPreset) {
        setActivePresetId(defaultPreset.id);
        setSelectedItems(defaultPreset.items ?? []);
        setSortBy(defaultPreset.sort_by || "");
      } else {
        const enabled = (cat.items ?? []).filter((i) => i.enabled).map((i) => i.id);
        setSelectedItems(enabled.slice(0, 4));
      }
    } catch (err) {
      setLoadError(
        err instanceof Error ? err.message : t("无法加载测速工作台数据。")
      );
    } finally {
      setLoading(false);
    }
  }, [activeGroup, applyRuleToState, draftKey, ruleKey]);

  useEffect(() => {
    loadData();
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
  }, [showBandwidthParams, hasDownloadItem, perNodeDlMiB, hasUploadItem, perNodeUlMiB]);

  const currentConfigKey = useMemo(
    () =>
      JSON.stringify({
        inputText,
        fileName,
        httpKind,
        selectedItems: [...selectedItems].sort(),
        selectedBackends: [...selectedBackends].sort(),
        currentFilter,
        currentParams,
        currentPerNodeLimit,
        ephemeral,
      }),
    [
      inputText,
      fileName,
      httpKind,
      selectedItems,
      selectedBackends,
      currentFilter,
      currentParams,
      currentPerNodeLimit,
      ephemeral,
    ]
  );

  const previewStale = Boolean(preview && previewConfigKey !== currentConfigKey);

  // Protocol breakdown inside preview result for quick interactive filtering
  const previewProtocols = useMemo(() => {
    if (!preview?.nodes?.length) return [];
    const counts = new Map<string, number>();
    for (const n of preview.nodes) {
      const proto = (n.protocol || "unknown").toLowerCase();
      counts.set(proto, (counts.get(proto) || 0) + 1);
    }
    return Array.from(counts.entries()).sort((a, b) => b[1] - a[1]);
  }, [preview]);

  const advancedOverrideCount = useMemo(() => {
    let count = 0;
    const activePreset = catalog?.quick_presets?.find(
      (p) => p.id === activePresetId
    );
    const activeRule = catalog?.rules?.find((r) => r.id === activeRuleId);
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
      sortBy !== baselineSort
    ) {
      count++;
    }
    if (ephemeral) count++;
    if (!activePresetId && !activeRuleId) count++;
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
    ephemeral,
    activePresetId,
    activeRuleId,
  ]);

  const onlineBackends = useMemo(
    () => (catalog?.backends || []).filter((b) => b.state === "online"),
    [catalog]
  );

  const itemsById = useMemo(
    () => new Map((catalog?.items ?? []).map((i) => [i.id, i])),
    [catalog]
  );

  const groupedItems = useMemo(() => {
    const q = itemSearch.trim().toLowerCase();
    const groups = new Map<string, TestItem[]>();
    for (const item of catalog?.items || []) {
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
  }, [catalog, itemSearch]);

  function availabilityOf(item: TestItem) {
    return itemAvailability(item, selectedBackends, catalog?.backend_items, t);
  }

  const unavailableSelected = useMemo(() => {
    return selectedItems.filter((id) => {
      const item = itemsById.get(id);
      return item
        ? !itemAvailability(item, selectedBackends, catalog?.backend_items, t).available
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
      toast(avail.reason || t("所选执行节点不支持此检测项"), "warn");
      return;
    }
    toggleItem(item.id);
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

  function selectPreset(presetId: string) {
    const p = catalog?.quick_presets?.find((x) => x.id === presetId);
    if (!p) return;
    setActivePresetId(p.id);
    setActiveRuleId("");
    setSelectedItems(p.items ?? []);
    if (p.sort_by !== undefined) setSortBy(p.sort_by || "");
  }

  function toggleBackend(id: string) {
    const maxB = Math.max(1, catalog?.max_backends || 1);
    setSelectedBackends((prev) => {
      if (maxB === 1) return [id];
      if (prev.includes(id)) {
        return prev.length > 1 ? prev.filter((x) => x !== id) : prev;
      }
      if (prev.length >= maxB) {
        toast(t("单次测试最多同时选择 {0} 个执行节点。", maxB), "warn");
        return prev;
      }
      return [...prev, id];
    });
  }

  function toggleItem(id: string) {
    setActivePresetId("");
    setActiveRuleId("");
    setSelectedItems((prev) =>
      prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]
    );
  }

  function resetAllFilters() {
    setIncludeText("");
    setExcludeText("");
    setIncludeRegex("");
    setExcludeRegex("");
    setSelectedProtocols([]);
    setLaunchError("");
  }

  function removeUnavailableItems() {
    if (unavailableSelected.length === 0) return;
    const drop = new Set(unavailableSelected);
    const removedCount = unavailableSelected.length;
    setActivePresetId("");
    setActiveRuleId("");
    setSelectedItems((prev) => prev.filter((id) => !drop.has(id)));
    toast(t("已移除 {0} 个不可用检测项。", removedCount), "ok");
  }

  function clearPreview() {
    setPreview(null);
    setPreviewConfigKey("");
    setPreviewSearch("");
    setPreviewProtoFilter("");
    setPreviewExpanded(false);
    setLaunchError("");
  }

  function validateBeforeRequest(): string {
    if (!inputText.trim()) return t("请先粘贴订阅链接、节点文本或拖入配置文件。");
    if (inputTooLarge) return t("输入内容超过 16 MiB 上限，请精简后再试。");
    if (selectedItems.length === 0) return t("请至少选择 1 个检测项。");
    if (onlineBackends.length === 0)
      return t("当前没有在线的执行节点，请先在后台接入或检查节点状态。");
    if (selectedBackends.length === 0) return t("请至少选择 1 个执行节点。");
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

  async function runPreview() {
    const err = validateBeforeRequest();
    if (err) {
      setLaunchError(err);
      return;
    }
    setLaunchError("");
    setDiagnostics(null);
    setPreviewing(true);
    try {
      const res = await apiPost<PreviewResponse>("/v1/preview", {
        group_id: activeGroup || undefined,
        continuation_id: continuationId || undefined,
        input: buildInputPayload(),
        filter: currentFilter,
        items: selectedItems,
        backends: selectedBackends,
        params: currentParams,
        per_node_limit: currentPerNodeLimit,
      });
      setPreview(res);
      setPreviewConfigKey(currentConfigKey);
      setPreviewSearch("");
      setPreviewProtoFilter("");
      setPreviewExpanded(false);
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
    } catch (e) {
      setLaunchError(e instanceof Error ? e.message : t("预览失败，请检查输入。"));
    } finally {
      setPreviewing(false);
    }
  }

  async function startTest() {
    const err = validateBeforeRequest();
    if (err) {
      setLaunchError(err);
      return;
    }
    if (previewStale) {
      setLaunchError(
        t("配置或输入已修改，旧预览已失效。请重新预览或清除预览后再开始测试。")
      );
      return;
    }
    if (preview && !previewStale) {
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
    if (unavailableSelected.length > 0) {
      const ok = await confirm({
        title: t("部分检测项不可用"),
        message: t(
          "{0} 个已选检测项在所选执行节点上不可用。仍要开始测试吗？",
          unavailableSelected.length
        ),
        confirmText: t("仍要开始"),
      });
      if (!ok) return;
    }
    setLaunchError("");
    setDiagnostics(null);
    setSubmitting(true);
    try {
      const payload: Record<string, unknown> = {
        group_id: activeGroup || undefined,
        continuation_id: continuationId || undefined,
        input: buildInputPayload(),
        filter: currentFilter,
        items: selectedItems,
        backends: selectedBackends,
        params: currentParams,
        per_node_limit: currentPerNodeLimit,
        ephemeral,
        direct: !preview,
      };
      if (preview && !previewStale) {
        payload.draft_id = preview.draft_id;
        payload.revision = preview.revision;
      }
      if (activeRuleId) {
        payload.rule_id = activeRuleId;
      }
      const created = await apiPost<{ task_id: string; report_number?: number }>(
        "/v1/tasks",
        payload
      );
      clearContinuation();
      toast(t("测试任务已启动。"), "ok");
      navigateTo(`task/${encodeURIComponent(created.task_id)}`);
    } catch (e) {
      if (e instanceof ApiError) {
        setLaunchError(e.message);
        if (e.data?.details && typeof e.data.details === "object") {
          setDiagnostics(e.data.details as Record<string, unknown>);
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
        draft_id: loadedDraft.draft_id,
        revision: loadedDraft.revision,
        group_id: loadedDraft.group_id || undefined,
        continuation_id: continuationId || undefined,
      });
      clearContinuation();
      toast(t("测试任务已启动。"), "ok");
      navigateTo(`task/${encodeURIComponent(created.task_id)}`);
    } catch (e) {
      toast(e instanceof Error ? e.message : t("提交失败"), "error");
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
      toast(t("请填写方案名称。"), "warn");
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
      const saved = activeRuleId
        ? await apiPut<Rule>(`/v1/rules/${encodeURIComponent(activeRuleId)}`, body)
        : await apiPost<Rule>("/v1/rules", body);
      setActiveRuleId(saved.id);
      setSaveModalOpen(false);
      toast(t("已保存常用方案「{0}」。", saved.name), "ok");
      loadData();
    } catch (err) {
      toast(err instanceof Error ? err.message : t("保存方案失败"), "error");
    } finally {
      setSavingRule(false);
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
            "草稿 #{0} · 匹配 {1} / {2} 个节点",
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
              <div className="text-xs text-[var(--muted)]">{t("执行节点")}</div>
              <div className="mt-1 text-lg font-semibold tabular-nums">
                {loadedDraft.selected_backends?.length || 0}
              </div>
            </div>
          </div>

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

  return (
    <div className="space-y-4">
      {/* Compact Studio Status & Collapsible Recent Tasks Strip */}
      {!noBackendNotice && (
        <RecentTasksBar
          tasks={recentTasks}
          onlineBackendsCount={onlineBackends.length}
          totalBackendsCount={(catalog?.backends || []).length}
          onRetest={retestRecent}
          retestingTaskId={retestingTaskId}
        />
      )}

      {/* No usable backend empty state */}
      {noBackendNotice ? (
        <div data-testid="no-backend-state">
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
                  {t("前往接入节点")}
                </a>
              ) : undefined
            }
          />
        </div>
      ) : (
        /* Unified Studio Card */
        <div className="card-surface overflow-hidden rounded-xl">
          {/* Canvas 1: High-focus Node Source Input */}
          <div className="border-b border-[var(--line)] p-4 sm:p-5">
            <div className="mb-2.5 flex flex-wrap items-center justify-between gap-2">
              <div className="flex min-w-0 flex-wrap items-center gap-2">
                <h2 className="text-[14px] font-semibold tracking-tight text-[var(--ink)]">
                  {t("节点来源")}
                </h2>
                {inputSummary.kindLabel && (
                  <Badge tone="brand" className="tabular-nums">
                    {inputSummary.kindLabel}
                    {inputSummary.approxCount > 0 && ` · ~${inputSummary.approxCount}`}
                  </Badge>
                )}
                {fileName && (
                  <Badge tone="info">
                    <span className="max-w-[160px] truncate">{fileName}</span>
                  </Badge>
                )}
              </div>

              <div className="flex items-center gap-1.5">
                <input
                  ref={fileInputRef}
                  type="file"
                  className="hidden"
                  accept=".yaml,.yml,.txt,.conf,.json,text/*"
                  onChange={(e) => {
                    const f = e.target.files?.[0];
                    if (f) handleFile(f);
                    e.target.value = "";
                  }}
                />
                <button
                  type="button"
                  onClick={() => fileInputRef.current?.click()}
                  className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium"
                >
                  <FileUp className="h-3.5 w-3.5" />
                  {t("上传文件")}
                </button>
                {inputText && (
                  <button
                    type="button"
                    onClick={() => {
                      setInputText("");
                      setFileName("");
                      clearPreview();
                      setDiagnostics(null);
                    }}
                    className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2 py-1.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--bad)]"
                  >
                    <Trash2 className="h-3.5 w-3.5" />
                    {fileName ? t("清除文件") : t("清空输入")}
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
              className={`relative overflow-hidden rounded-xl border transition-colors ${
                dragActive
                  ? "border-[var(--brand)] bg-[var(--brand-soft)] ring-2 ring-[var(--ring)]"
                  : inputTooLarge
                    ? "border-[var(--bad)] bg-[var(--bad-soft)]/40"
                    : "border-[var(--line-strong)] bg-[var(--bg)]/55 focus-within:border-[var(--brand)] focus-within:ring-2 focus-within:ring-[var(--ring)]"
              }`}
            >
              <textarea
                aria-label={t("订阅或节点配置")}
                rows={4}
                value={inputText}
                onChange={(e) => {
                  setInputText(e.target.value);
                  if (fileName) setFileName("");
                  setLaunchError("");
                }}
                placeholder={t(
                  "粘贴订阅链接、节点分享链接（ss / vmess / vless / trojan / hy2）、Base64 或 Clash YAML，或直接拖入配置文件…"
                )}
                className="w-full resize-y bg-transparent px-3.5 py-3 font-mono text-xs leading-relaxed text-[var(--ink)] placeholder:font-sans placeholder:text-[var(--muted)] focus:outline-none sm:text-[13px]"
              />

              {/* Integrated dropzone footer telemetry */}
              <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--line)] bg-[var(--surface)]/75 px-3.5 py-2 text-[11px] text-[var(--muted)]">
                <span className="tabular-nums">
                  {inputText.trim()
                    ? `${formatBytes(inputByteSize)} / 16 MiB`
                    : t("支持订阅链接、Base64、节点分享链接或拖入 Clash / Mihomo YAML")}
                </span>

                {inputSummary.isHTTPURL && (
                  <div className="flex flex-wrap items-center gap-2">
                    <label
                      htmlFor="http-kind-select"
                      className="font-medium text-[var(--ink-2)]"
                    >
                      {t("HTTP(S) 地址用途")}
                    </label>
                    <Select
                      id="http-kind-select"
                      value={httpKind}
                      onChange={setHttpKind}
                      minMenuWidth={220}
                      className="w-full py-1 text-xs sm:w-auto sm:min-w-[196px]"
                      options={[
                        { value: "auto", label: t("自动识别（订阅链接）") },
                        {
                          value: "share_links",
                          label: t("作为单个 HTTP(S) 代理节点"),
                        },
                      ]}
                    />
                  </div>
                )}
              </div>
            </div>

            {inputTooLarge && (
              <p className="mt-2 text-xs font-medium text-[var(--bad)]">
                {t(
                  "输入内容已超过 16 MiB 上限（当前 {0}），请精简后再试。",
                  formatBytes(inputByteSize)
                )}
              </p>
            )}
          </div>

          {/* Canvas 2: Visual Scenario Cards + Saved Rules Strip */}
          <div className="border-b border-[var(--line)] p-4 sm:p-5">
            <div className="mb-2.5 flex flex-wrap items-center justify-between gap-2">
              <h2 className="text-[14px] font-semibold tracking-tight text-[var(--ink)]">
                {t("选测什么")}
              </h2>
              <span className="text-xs text-[var(--muted)] tabular-nums">
                {t(
                  "已选 {0} 项检测 · {1} 个执行节点",
                  selectedItems.length,
                  selectedBackends.length
                )}
                {unavailableSelected.length > 0 && (
                  <span className="ml-1.5 inline-flex flex-wrap items-center gap-1.5 font-medium text-[var(--warn)]">
                    <AlertTriangle className="h-3.5 w-3.5" />
                    <span>
                      {t(
                        "{0} 个已选检测项在所选执行节点上不可用",
                        unavailableSelected.length
                      )}
                    </span>
                    <button
                      type="button"
                      onClick={removeUnavailableItems}
                      className="rounded-md border border-[var(--warn-line)] bg-[var(--warn-soft)] px-2 py-0.5 text-[11px] font-medium text-[var(--warn)] transition-colors hover:bg-[var(--warn)] hover:text-white"
                    >
                      {t("移除不可用项")}
                    </button>
                  </span>
                )}
              </span>
            </div>

            <div className="grid grid-cols-2 gap-2.5 lg:grid-cols-4">
              {(catalog?.quick_presets || []).map((preset, idx) => {
                const active = activePresetId === preset.id;
                const icons = [
                  <Zap key="z" className="h-3.5 w-3.5" />,
                  <Globe key="g" className="h-3.5 w-3.5" />,
                  <Gauge key="ga" className="h-3.5 w-3.5" />,
                  <Sparkles key="s" className="h-3.5 w-3.5" />,
                ];
                const unavailableInPreset = (preset.items ?? []).filter((id) => {
                  const item = itemsById.get(id);
                  return item
                    ? !itemAvailability(
                        item,
                        selectedBackends,
                        catalog?.backend_items,
                        t
                      ).available
                    : false;
                }).length;

                return (
                  <button
                    key={preset.id}
                    type="button"
                    aria-pressed={active}
                    onClick={() => selectPreset(preset.id)}
                    className={`group flex flex-col items-start rounded-xl border p-3 text-left transition-all ${
                      active
                        ? "border-[var(--brand)] bg-[var(--brand-soft)] ring-1 ring-inset ring-[var(--brand-line)]"
                        : "border-[var(--line)] bg-[var(--surface)] hover:border-[var(--line-strong)] hover:bg-[var(--surface-2)]/45"
                    }`}
                  >
                    <div className="flex w-full items-center justify-between gap-2">
                      <span
                        className={`inline-flex h-6 w-6 items-center justify-center rounded-md transition-colors ${
                          active
                            ? "bg-[var(--brand)] text-[var(--brand-on)]"
                            : "border border-[var(--line)] bg-[var(--surface-2)] text-[var(--ink-2)] group-hover:text-[var(--brand-ink)]"
                        }`}
                      >
                        {icons[idx % icons.length]}
                      </span>
                      <span className="inline-flex items-center gap-1 text-[11px] font-medium text-[var(--muted)] tabular-nums">
                        {(preset.items ?? []).length} {t("项")}
                        {unavailableInPreset > 0 && (
                          <span
                            title={t(
                              "{0} 个已选检测项在所选执行节点上不可用",
                              unavailableInPreset
                            )}
                            className="text-[var(--warn)]"
                          >
                            <AlertTriangle className="h-3 w-3" />
                          </span>
                        )}
                      </span>
                    </div>
                    <div className="mt-2 text-xs font-semibold text-[var(--ink)] sm:text-[13px]">
                      {preset.name}
                    </div>
                    <p className="mt-0.5 line-clamp-2 text-[11px] leading-relaxed text-[var(--muted)]">
                      {preset.description}
                    </p>
                  </button>
                );
              })}
            </div>

            {/* Saved Rules quick strip */}
            {(catalog?.rules || []).length > 0 && (
              <div className="mt-3.5 flex flex-wrap items-center gap-1.5 border-t border-[var(--line)] pt-3">
                <span className="inline-flex items-center gap-1 text-xs font-medium text-[var(--muted)]">
                  <Bookmark className="h-3.5 w-3.5" />
                  {t("常用方案")}：
                </span>
                <PagedList
                  key={catalog?.group_id}
                  items={catalog?.rules || []}
                  pageSize={20}
                  nameOf={(rule) => rule.name}
                  searchClassName="w-full pt-1"
                  pagerClassName="w-full rounded-xl border border-[var(--line)]"
                >
                  {(page) =>
                    page.map((rule) => {
                      const active = activeRuleId === rule.id;
                      return (
                        <button
                          key={rule.id}
                          type="button"
                          aria-pressed={active}
                          onClick={() => applyRuleToState(rule, catalog)}
                          className={`rounded-full border px-2.5 py-1 text-xs font-medium transition-colors ${
                            active
                              ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                              : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:bg-[var(--surface-2)]"
                          }`}
                        >
                          {rule.name}
                        </button>
                      );
                    })
                  }
                </PagedList>
              </div>
            )}
          </div>

          {/* Interactive Preview Result & Layered Advanced Configuration (above unified execution bar) */}
          {(previewStale || launchError || preview || advancedOpen) && (
            <div className="space-y-3.5 border-b border-[var(--line)] bg-[var(--surface-2)]/25 p-4 sm:p-5">
              {/* Stale preview warning */}
              {previewStale && (
                <AlertBanner
                  tone="warn"
                  title={t("预览结果已过期")}
                  actions={
                    <div className="flex gap-2">
                      <button
                        type="button"
                        onClick={runPreview}
                        className="btn-secondary rounded-lg px-2.5 py-1 text-xs font-medium"
                      >
                        {t("重新预览")}
                      </button>
                      <button
                        type="button"
                        onClick={clearPreview}
                        className="btn-ghost rounded-lg px-2.5 py-1 text-xs"
                      >
                        {t("清除预览")}
                      </button>
                    </div>
                  }
                >
                  {t(
                    "你修改了节点输入或检测参数，请重新预览确认或清除旧预览后直接开始。"
                  )}
                </AlertBanner>
              )}

              {/* Inline Launch Error & Structured Diagnostics */}
              {launchError && (
                <AlertBanner
                  tone="bad"
                  title={launchError}
                  actions={
                    hasActiveFilters &&
                    preview &&
                    preview.filtered <= 0 &&
                    preview.valid > 0 ? (
                      <button
                        type="button"
                        onClick={resetAllFilters}
                        className="btn-secondary rounded-lg px-2.5 py-1 text-xs font-medium"
                      >
                        {t("清空筛选")}
                      </button>
                    ) : undefined
                  }
                >
                  {diagnostics && (
                    <div className="mt-1.5 space-y-1 text-xs">
                      {Array.isArray(diagnostics.failures) &&
                        diagnostics.failures.map((f, i) => (
                          <div key={i}>
                            • {String((f as { message?: string }).message || "")}
                          </div>
                        ))}
                      {Array.isArray(diagnostics.restrictions) &&
                        diagnostics.restrictions.map((r, i) => (
                          <div key={i}>• {String(r)}</div>
                        ))}
                      {Array.isArray(diagnostics.offline_backends) &&
                        diagnostics.offline_backends.length > 0 && (
                          <div>
                            • {t("离线节点")}：
                            {diagnostics.offline_backends.join(", ")}
                          </div>
                        )}
                    </div>
                  )}
                </AlertBanner>
              )}

              {/* Interactive Preview Result Panel */}
              {preview &&
                (() => {
                  const previewRestrictions = preview.restrictions || [];
                  const previewFailures = preview.failures || [];
                  const previewZeroNodes = preview.filtered <= 0;
                  const previewIsError =
                    previewRestrictions.length > 0 ||
                    (previewZeroNodes && preview.valid <= 0) ||
                    (previewFailures.length > 0 && previewZeroNodes);
                  const previewIsWarn =
                    !previewIsError &&
                    (previewZeroNodes ||
                      previewFailures.length > 0 ||
                      (preview.warnings || []).length > 0);
                  return (
                    <div
                      className={`rounded-xl border p-3.5 transition-opacity ${
                        previewStale
                          ? "border-[var(--warn-line)] bg-[var(--warn-soft)]/35 opacity-80"
                          : previewIsError
                            ? "border-[var(--bad-line)] bg-[var(--bad-soft)]/25"
                            : previewIsWarn
                              ? "border-[var(--warn-line)] bg-[var(--warn-soft)]/25"
                              : "border-[var(--line)] bg-[var(--surface)]"
                      }`}
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex flex-wrap items-center gap-2 text-xs font-semibold sm:text-[13px]">
                          {previewIsError ? (
                            <AlertTriangle className="h-4 w-4 text-[var(--bad)]" />
                          ) : previewIsWarn ? (
                            <AlertTriangle className="h-4 w-4 text-[var(--warn)]" />
                          ) : (
                            <CheckCircle2 className="h-4 w-4 text-[var(--ok)]" />
                          )}
                          <span className="tabular-nums">
                            {t("节点与额度预览")}：{preview.filtered} /{" "}
                            {preview.valid} {t("个节点")}
                          </span>
                          {preview.valid > preview.filtered && (
                            <Badge tone="neutral" className="tabular-nums">
                              {t("已排除 {0}", preview.valid - preview.filtered)}
                            </Badge>
                          )}
                          {preview.estimate?.download_bytes > 0 && (
                            <Badge tone="info" className="tabular-nums">
                              {t("预估下载")}{" "}
                              {formatBytes(preview.estimate.download_bytes)}
                            </Badge>
                          )}
                        </div>
                        <div className="flex items-center gap-1.5">
                          {previewZeroNodes &&
                            preview.valid > 0 &&
                            hasActiveFilters && (
                              <button
                                type="button"
                                onClick={resetAllFilters}
                                className="btn-secondary rounded-lg px-2.5 py-1 text-xs font-medium"
                              >
                                {t("清空筛选")}
                              </button>
                            )}
                          <button
                            type="button"
                            onClick={clearPreview}
                            aria-label={t("关闭预览")}
                            className="btn-ghost rounded-lg p-1 text-xs text-[var(--muted)] hover:text-[var(--ink)]"
                          >
                            <X className="h-4 w-4" />
                          </button>
                        </div>
                      </div>

                      {previewRestrictions.length > 0 && (
                        <div className="mt-2 space-y-1 text-xs font-medium text-[var(--bad)]">
                          {previewRestrictions.map((r, i) => (
                            <div key={i}>• {r}</div>
                          ))}
                        </div>
                      )}

                      {previewFailures.length > 0 && (
                        <div className="mt-2 space-y-1 text-xs text-[var(--bad)]">
                          {previewFailures.map((f, i) => (
                            <div key={i}>
                              • {f.message || f.detail || f.code || t("节点解析失败")}
                            </div>
                          ))}
                        </div>
                      )}

                      {previewZeroNodes && previewRestrictions.length === 0 && (
                        <div className="mt-2 text-xs text-[var(--ink-2)]">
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

                      {(preview.warnings || []).length > 0 && (
                        <div className="mt-2 text-xs text-[var(--warn)]">
                          {preview.warnings!.join(" · ")}
                        </div>
                      )}

                      {(preview.nodes || []).length > 0 &&
                        (() => {
                          const q = previewSearch.trim().toLowerCase();
                          const matchedNodes = preview.nodes.filter((n) => {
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
                          const visibleNodes = previewExpanded
                            ? matchedNodes
                            : matchedNodes.slice(0, 12);
                          const hiddenCount =
                            matchedNodes.length - visibleNodes.length;
                          return (
                            <div className="mt-3 space-y-2.5">
                              {/* Protocol quick filter strip + search */}
                              <div className="flex flex-wrap items-center justify-between gap-2">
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
                                      {t("全部")} ({preview.nodes.length})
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
                                        className={`rounded-md border px-2 py-0.5 font-mono text-[10px] font-medium uppercase transition-colors tabular-nums ${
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

                                {preview.nodes.length > 6 && (
                                  <SearchInput
                                    size="sm"
                                    value={previewSearch}
                                    onChange={setPreviewSearch}
                                    placeholder={t("搜索预览节点或协议…")}
                                    aria-label={t("搜索预览节点或协议…")}
                                    containerClassName="w-full sm:w-56"
                                  />
                                )}
                              </div>

                              {matchedNodes.length === 0 ? (
                                <div className="py-2 text-xs text-[var(--muted)]">
                                  {t("没有匹配的预览节点")}
                                </div>
                              ) : (
                                <div
                                  className={`flex flex-wrap gap-1.5 ${
                                    previewExpanded
                                      ? "max-h-60 overflow-y-auto pr-1"
                                      : ""
                                  }`}
                                >
                                  {visibleNodes.map((n) => (
                                    <span
                                      key={n.instance_id}
                                      className="inline-flex items-center gap-1 rounded-md border border-[var(--line)] bg-[var(--surface-2)]/70 px-2 py-0.5 text-xs"
                                    >
                                      <span className="max-w-[180px] truncate text-[var(--ink)]">
                                        {n.name}
                                      </span>
                                      <span className="font-mono text-[10px] uppercase text-[var(--muted)]">
                                        {n.protocol}
                                      </span>
                                    </span>
                                  ))}
                                  {hiddenCount > 0 && (
                                    <button
                                      type="button"
                                      onClick={() => setPreviewExpanded(true)}
                                      className="rounded-md border border-dashed border-[var(--line-strong)] px-2 py-0.5 text-xs font-medium text-[var(--brand-ink)] hover:bg-[var(--brand-soft)]"
                                    >
                                      +{hiddenCount} {t("展开全部")}
                                    </button>
                                  )}
                                  {previewExpanded &&
                                    matchedNodes.length > 12 && (
                                      <button
                                        type="button"
                                        onClick={() =>
                                          setPreviewExpanded(false)
                                        }
                                        className="rounded-md border border-[var(--line)] px-2 py-0.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                                      >
                                        {t("收起节点列表")}
                                      </button>
                                    )}
                                </div>
                              )}
                            </div>
                          );
                        })()}
                    </div>
                  );
                })()}

              {/* Layered Collapsible Advanced Configuration Panel (single unified execution bar stays at bottom) */}
              {advancedOpen && (
                <div className="rounded-xl border border-[var(--line)] bg-[var(--surface)] p-4">
                  <div className="mb-4 flex flex-wrap items-center justify-between gap-2 border-b border-[var(--line)] pb-3">
                    <SegmentedControl<"items" | "filter" | "params">
                      size="sm"
                      ariaLabel={t("高级设置分组")}
                      value={advancedTab}
                      onChange={setAdvancedTab}
                      options={[
                        {
                          value: "items",
                          label: t("检测项与执行节点"),
                          icon: <Server className="h-3.5 w-3.5" />,
                        },
                        {
                          value: "filter",
                          label: t("节点筛选"),
                          icon: <Filter className="h-3.5 w-3.5" />,
                          badge: hasActiveFilters ? "●" : undefined,
                        },
                        {
                          value: "params",
                          label: t("执行参数与隐私"),
                          icon: <SlidersHorizontal className="h-3.5 w-3.5" />,
                        },
                      ]}
                    />

                    <button
                      type="button"
                      onClick={() => setAdvancedOpen(false)}
                      className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                    >
                      <ChevronUp className="h-3.5 w-3.5" />
                      {t("收起高级设置")}
                    </button>
                  </div>

                  {/* Tab 1: Items & Backends */}
                  {advancedTab === "items" && (
                    <div className="space-y-5">
                      <div>
                        <div className="mb-2 flex items-center justify-between">
                          <span className="text-xs font-semibold text-[var(--ink)]">
                            {t("执行节点")}
                          </span>
                          <span className="text-[11px] text-[var(--muted)]">
                            {(catalog?.max_backends || 1) > 1
                              ? t(
                                  "最多可选 {0} 个节点",
                                  catalog?.max_backends || 1
                                )
                              : t("单选模式")}
                          </span>
                        </div>
                        <div className="flex flex-wrap gap-2">
                          {(catalog?.backends || []).map((b) => {
                            const checked = selectedBackends.includes(b.id);
                            return (
                              <button
                                key={b.id}
                                type="button"
                                onClick={() => toggleBackend(b.id)}
                                className={`inline-flex items-center gap-2 rounded-lg border px-3 py-1.5 text-xs font-medium transition-all ${
                                  checked
                                    ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                    : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:bg-[var(--surface-2)]"
                                }`}
                              >
                                <span
                                  className={`h-2 w-2 rounded-full ${
                                    b.state === "online"
                                      ? "bg-[var(--ok)]"
                                      : "bg-[var(--bad)]"
                                  }`}
                                />
                                <span>{b.name}</span>
                                {b.hidden && (
                                  <Badge tone="neutral">{t("隐藏")}</Badge>
                                )}
                              </button>
                            );
                          })}
                        </div>
                      </div>

                      <div>
                        <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
                          <span className="text-xs font-semibold text-[var(--ink)]">
                            {t("检测项")}
                          </span>
                          <SearchInput
                            size="sm"
                            value={itemSearch}
                            onChange={setItemSearch}
                            placeholder={t("搜索检测项…")}
                            aria-label={t("搜索检测项…")}
                            containerClassName="w-full sm:w-56"
                          />
                        </div>

                        <div className="space-y-3.5">
                          {groupedItems.map(([cat, list]) => (
                            <div key={cat}>
                              <div className="mb-1.5 text-[11px] font-semibold uppercase tracking-wider text-[var(--muted)]">
                                {t(CATEGORY_LABELS[cat] || cat)}
                              </div>
                              <div className="flex flex-wrap gap-1.5">
                                {list.map((item) => {
                                  const checked = selectedItems.includes(
                                    item.id
                                  );
                                  const avail = availabilityOf(item);
                                  return (
                                    <button
                                      key={item.id}
                                      type="button"
                                      aria-pressed={checked}
                                      data-item-id={item.id}
                                      aria-disabled={
                                        !avail.available && !checked
                                          ? true
                                          : undefined
                                      }
                                      data-unavailable={
                                        !avail.available ? "true" : undefined
                                      }
                                      onClick={() => onItemClick(item, checked)}
                                      title={
                                        avail.available
                                          ? item.description || ""
                                          : avail.reason || ""
                                      }
                                      className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-colors ${
                                        checked && !avail.available
                                          ? "border-[var(--warn)] bg-[var(--warn-soft)] text-[var(--warn)]"
                                          : checked
                                            ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                            : avail.available
                                              ? "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)]"
                                              : "cursor-not-allowed border-[var(--line)] bg-[var(--surface-2)] text-[var(--muted)] opacity-55"
                                      }`}
                                    >
                                      {checked && !avail.available ? (
                                        <AlertTriangle className="h-3 w-3" />
                                      ) : (
                                        checked && <Check className="h-3 w-3" />
                                      )}
                                      <span>{item.label}</span>
                                    </button>
                                  );
                                })}
                              </div>
                            </div>
                          ))}
                        </div>
                      </div>
                    </div>
                  )}

                  {/* Tab 2: Visual Filter Presets + Keywords / Regex / Protocols */}
                  {advancedTab === "filter" && (
                    <div className="space-y-4">
                      <FilterPresetsBar
                        includeText={includeText}
                        excludeText={excludeText}
                        onChangeInclude={setIncludeText}
                        onChangeExclude={setExcludeText}
                        onResetFilters={resetAllFilters}
                        hasActiveFilters={hasActiveFilters}
                      />

                      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                        <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                          <span>{t("仅保留名称包含（逗号分隔）")}</span>
                          <input
                            type="text"
                            value={includeText}
                            onChange={(e) => setIncludeText(e.target.value)}
                            placeholder={t("例如：香港, 日本, IPLC")}
                            className="field-input"
                          />
                        </label>
                        <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                          <span>{t("排除名称包含（逗号分隔）")}</span>
                          <input
                            type="text"
                            value={excludeText}
                            onChange={(e) => setExcludeText(e.target.value)}
                            placeholder={t("例如：过期, 官网, 剩余流量")}
                            className="field-input"
                          />
                        </label>
                        <div className="space-y-1">
                          <label className="block text-xs font-medium text-[var(--ink-2)]">
                            {t("包含正则 (include_regex)")}
                          </label>
                          <input
                            type="text"
                            value={includeRegex}
                            aria-invalid={Boolean(includeRegexErr)}
                            onChange={(e) => setIncludeRegex(e.target.value)}
                            placeholder="(?i)HK|JP|SG"
                            className="field-input font-mono text-xs"
                          />
                          {includeRegexErr && (
                            <p className="text-[11px] text-[var(--bad)]">
                              {includeRegexErr}
                            </p>
                          )}
                        </div>
                        <div className="space-y-1">
                          <label className="block text-xs font-medium text-[var(--ink-2)]">
                            {t("排除正则 (exclude_regex)")}
                          </label>
                          <input
                            type="text"
                            value={excludeRegex}
                            aria-invalid={Boolean(excludeRegexErr)}
                            onChange={(e) => setExcludeRegex(e.target.value)}
                            placeholder="(?i)expire|traffic"
                            className="field-input font-mono text-xs"
                          />
                          {excludeRegexErr && (
                            <p className="text-[11px] text-[var(--bad)]">
                              {excludeRegexErr}
                            </p>
                          )}
                        </div>
                      </div>

                      <div>
                        <span className="mb-2 block text-xs font-medium text-[var(--ink-2)]">
                          {t("限定代理协议（留空不限）")}
                        </span>
                        <div className="flex flex-wrap gap-1.5">
                          {PROTOCOL_OPTIONS.map((proto) => {
                            const active = selectedProtocols.includes(proto);
                            return (
                              <button
                                key={proto}
                                type="button"
                                aria-pressed={active}
                                onClick={() =>
                                  setSelectedProtocols((prev) =>
                                    prev.includes(proto)
                                      ? prev.filter((x) => x !== proto)
                                      : [...prev, proto]
                                  )
                                }
                                className={`rounded-full border px-2.5 py-1 font-mono text-[11px] font-medium uppercase transition-colors ${
                                  active
                                    ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                    : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--muted)] hover:text-[var(--ink)]"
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

                  {/* Tab 3: Execution Parameters */}
                  {advancedTab === "params" && (
                    <div className="space-y-4">
                      {showBandwidthParams && (
                        <div className="space-y-3 rounded-xl border border-[var(--brand-line)] bg-[var(--brand-soft)]/35 p-3.5">
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <div className="flex items-center gap-1.5 text-xs font-semibold text-[var(--brand-ink)]">
                              <Gauge className="h-3.5 w-3.5" />
                              {t("带宽测速参数")}
                            </div>
                            <span className="text-[11px] text-[var(--muted)] tabular-nums">
                              {selectedBackends.length > 1
                                ? t("多节点取各后端最小生效默认与上限")
                                : t("留空按所选后端生效默认执行")}
                            </span>
                          </div>
                          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                            {hasDownloadItem && (
                              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                                <span className="flex items-center justify-between gap-1">
                                  <span>{t("下载测速时长（秒）")}</span>
                                  {effectiveSpeed.max_download_seconds > 0 && (
                                    <span className="text-[10px] font-normal text-[var(--muted)] tabular-nums">
                                      {t(
                                        "上限 {0}s",
                                        effectiveSpeed.max_download_seconds
                                      )}
                                    </span>
                                  )}
                                </span>
                                <input
                                  type="number"
                                  min={1}
                                  max={
                                    effectiveSpeed.max_download_seconds || 120
                                  }
                                  value={downloadSec}
                                  onChange={(e) =>
                                    setDownloadSec(e.target.value)
                                  }
                                  placeholder={t(
                                    "默认 {0} 秒",
                                    effectiveSpeed.default_download_seconds
                                  )}
                                  className="field-input tabular-nums"
                                />
                              </label>
                            )}
                            {hasUploadItem && (
                              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                                <span className="flex items-center justify-between gap-1">
                                  <span>{t("上传测速时长（秒）")}</span>
                                  {effectiveSpeed.max_upload_seconds > 0 && (
                                    <span className="text-[10px] font-normal text-[var(--muted)] tabular-nums">
                                      {t(
                                        "上限 {0}s",
                                        effectiveSpeed.max_upload_seconds
                                      )}
                                    </span>
                                  )}
                                </span>
                                <input
                                  type="number"
                                  min={1}
                                  max={effectiveSpeed.max_upload_seconds || 120}
                                  value={uploadSec}
                                  onChange={(e) => setUploadSec(e.target.value)}
                                  placeholder={t(
                                    "默认 {0} 秒",
                                    effectiveSpeed.default_upload_seconds
                                  )}
                                  className="field-input tabular-nums"
                                />
                              </label>
                            )}
                            {hasDownloadItem && (
                              <div className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                                <div className="flex items-center justify-between gap-1">
                                  <span>{t("下载线程数")}</span>
                                  {effectiveSpeed.max_download_threads > 0 && (
                                    <span className="text-[10px] font-normal text-[var(--muted)] tabular-nums">
                                      {t(
                                        "上限 {0} 线程",
                                        effectiveSpeed.max_download_threads
                                      )}
                                    </span>
                                  )}
                                </div>
                                <input
                                  type="number"
                                  min={1}
                                  max={
                                    effectiveSpeed.max_download_threads ||
                                    ENGINE_MAX_THREADS
                                  }
                                  value={downloadThreads}
                                  onChange={(e) =>
                                    setDownloadThreads(e.target.value)
                                  }
                                  placeholder={t(
                                    "默认 {0} 线程",
                                    effectiveSpeed.default_download_threads
                                  )}
                                  className="field-input tabular-nums"
                                />
                                <div className="flex flex-wrap gap-1 pt-0.5">
                                  <button
                                    type="button"
                                    onClick={() => setDownloadThreads("")}
                                    className={`rounded-md border px-2 py-0.5 text-[10px] font-medium tabular-nums ${
                                      !downloadThreads
                                        ? "border-[var(--brand)] bg-[var(--brand)] text-[var(--brand-on)]"
                                        : "border-[var(--line)] bg-[var(--surface)] text-[var(--muted)]"
                                    }`}
                                  >
                                    {t("默认")}
                                  </button>
                                  {allowedThreadPresets(
                                    effectiveSpeed.max_download_threads
                                  ).map((n) => (
                                    <button
                                      key={n}
                                      type="button"
                                      onClick={() =>
                                        setDownloadThreads(String(n))
                                      }
                                      className={`rounded-md border px-2 py-0.5 text-[10px] font-medium tabular-nums ${
                                        downloadThreads === String(n)
                                          ? "border-[var(--brand)] bg-[var(--brand)] text-[var(--brand-on)]"
                                          : "border-[var(--line)] bg-[var(--surface)] text-[var(--muted)]"
                                      }`}
                                    >
                                      {n}T
                                    </button>
                                  ))}
                                </div>
                              </div>
                            )}
                            {hasUploadItem && (
                              <div className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                                <div className="flex items-center justify-between gap-1">
                                  <span>{t("上传线程数")}</span>
                                  {effectiveSpeed.max_upload_threads > 0 && (
                                    <span className="text-[10px] font-normal text-[var(--muted)] tabular-nums">
                                      {t(
                                        "上限 {0} 线程",
                                        effectiveSpeed.max_upload_threads
                                      )}
                                    </span>
                                  )}
                                </div>
                                <input
                                  type="number"
                                  min={1}
                                  max={
                                    effectiveSpeed.max_upload_threads ||
                                    ENGINE_MAX_THREADS
                                  }
                                  value={uploadThreads}
                                  onChange={(e) =>
                                    setUploadThreads(e.target.value)
                                  }
                                  placeholder={t(
                                    "默认 {0} 线程",
                                    effectiveSpeed.default_upload_threads
                                  )}
                                  className="field-input tabular-nums"
                                />
                                <div className="flex flex-wrap gap-1 pt-0.5">
                                  <button
                                    type="button"
                                    onClick={() => setUploadThreads("")}
                                    className={`rounded-md border px-2 py-0.5 text-[10px] font-medium tabular-nums ${
                                      !uploadThreads
                                        ? "border-[var(--brand)] bg-[var(--brand)] text-[var(--brand-on)]"
                                        : "border-[var(--line)] bg-[var(--surface)] text-[var(--muted)]"
                                    }`}
                                  >
                                    {t("默认")}
                                  </button>
                                  {allowedThreadPresets(
                                    effectiveSpeed.max_upload_threads
                                  ).map((n) => (
                                    <button
                                      key={n}
                                      type="button"
                                      onClick={() =>
                                        setUploadThreads(String(n))
                                      }
                                      className={`rounded-md border px-2 py-0.5 text-[10px] font-medium tabular-nums ${
                                        uploadThreads === String(n)
                                          ? "border-[var(--brand)] bg-[var(--brand)] text-[var(--brand-on)]"
                                          : "border-[var(--line)] bg-[var(--surface)] text-[var(--muted)]"
                                      }`}
                                    >
                                      {n}T
                                    </button>
                                  ))}
                                </div>
                              </div>
                            )}
                            {hasDownloadItem && (
                              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                                <span>{t("单节点下载限额 (MiB)")}</span>
                                <input
                                  type="number"
                                  min={1}
                                  value={perNodeDlMiB}
                                  onChange={(e) =>
                                    setPerNodeDlMiB(e.target.value)
                                  }
                                  placeholder={t("不限")}
                                  className="field-input tabular-nums"
                                />
                              </label>
                            )}
                            {hasUploadItem && (
                              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                                <span>{t("单节点上传限额 (MiB)")}</span>
                                <input
                                  type="number"
                                  min={1}
                                  value={perNodeUlMiB}
                                  onChange={(e) =>
                                    setPerNodeUlMiB(e.target.value)
                                  }
                                  placeholder={t("不限")}
                                  className="field-input tabular-nums"
                                />
                              </label>
                            )}
                          </div>
                        </div>
                      )}

                      <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                        <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                          <span>{t("节点并发数")}</span>
                          <input
                            type="number"
                            min={1}
                            max={64}
                            value={concurrency}
                            onChange={(e) => setConcurrency(e.target.value)}
                            placeholder={t("默认自动")}
                            className="field-input tabular-nums"
                          />
                        </label>
                        <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                          <span>{t("单次请求超时（秒）")}</span>
                          <input
                            type="number"
                            min={1}
                            max={120}
                            value={singleTimeout}
                            onChange={(e) => setSingleTimeout(e.target.value)}
                            placeholder={String(
                              catalog?.default_params?.single_timeout_seconds ||
                                10
                            )}
                            className="field-input tabular-nums"
                          />
                        </label>
                        <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                          <span>{t("脚本超时（秒）")}</span>
                          <input
                            type="number"
                            min={1}
                            max={180}
                            value={scriptTimeout}
                            onChange={(e) => setScriptTimeout(e.target.value)}
                            placeholder={String(
                              catalog?.default_params?.script_timeout_seconds ||
                                20
                            )}
                            className="field-input tabular-nums"
                          />
                        </label>
                        <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                          <span>{t("报告节点排序")}</span>
                          <Select
                            ariaLabel={t("报告节点排序")}
                            value={sortBy}
                            onChange={setSortBy}
                            options={SORT_OPTIONS.map((opt) => ({
                              value: opt.value,
                              label: t(opt.label),
                            }))}
                          />
                        </label>
                      </div>

                      <div className="border-t border-[var(--line)] pt-3">
                        <Toggle
                          checked={ephemeral}
                          onChange={setEphemeral}
                          label={t("本次任务使用零存留模式")}
                          description={t(
                            "测试结果仅保留在内存中供临时查看与导出（15 分钟后自动销毁），不写入数据库历史记录。"
                          )}
                        />
                      </div>
                    </div>
                  )}
                </div>
              )}
            </div>
          )}

          {/* Single Unified Studio Execution Bar */}
          <div className="flex flex-col gap-3 bg-[var(--surface-2)]/40 px-4 py-3.5 sm:flex-row sm:items-center sm:justify-between sm:px-5">
            <div className="flex flex-wrap items-center gap-2">
              <button
                type="button"
                aria-expanded={advancedOpen}
                onClick={() => setAdvancedOpen((v) => !v)}
                className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-2 text-xs font-medium"
              >
                <SlidersHorizontal className="h-3.5 w-3.5" />
                <span>{t("自定义 / 高级设置")}</span>
                {advancedOverrideCount > 0 && (
                  <span className="rounded-full bg-[var(--brand)] px-1.5 py-px text-[10px] font-bold text-[var(--brand-on)] tabular-nums">
                    {advancedOverrideCount}
                  </span>
                )}
                {advancedOpen ? (
                  <ChevronUp className="h-3.5 w-3.5 text-[var(--muted)]" />
                ) : (
                  <ChevronDown className="h-3.5 w-3.5 text-[var(--muted)]" />
                )}
              </button>

              {canSaveRule && (
                <button
                  type="button"
                  onClick={() => {
                    const existing = catalog?.rules?.find(
                      (r) => r.id === activeRuleId
                    );
                    setRuleName(existing?.name || "");
                    setRuleDesc(existing?.description || "");
                    setRuleDefault(Boolean(existing?.is_default));
                    setSaveModalOpen(true);
                  }}
                  className="btn-ghost inline-flex items-center gap-1.5 rounded-lg px-2.5 py-2 text-xs font-medium"
                >
                  <Save className="h-3.5 w-3.5" />
                  {t("保存为常用方案")}
                </button>
              )}

              {ephemeral && (
                <Badge tone="warn">
                  <Shield className="h-3 w-3" />
                  {t("零存留")}
                </Badge>
              )}
            </div>

            <div className="flex flex-wrap items-center gap-2">
              <button
                type="button"
                disabled={previewing || submitting}
                onClick={runPreview}
                className="btn-secondary inline-flex flex-1 items-center justify-center gap-1.5 rounded-lg px-3.5 py-2 text-xs font-medium sm:flex-none sm:text-[13px]"
              >
                {previewing ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <Eye className="h-3.5 w-3.5" />
                )}
                {t("预览节点")}
              </button>

              <button
                type="button"
                data-main="true"
                disabled={submitting || inputTooLarge}
                onClick={startTest}
                className="btn-primary inline-flex flex-1 items-center justify-center gap-1.5 rounded-lg px-5 py-2 text-xs font-semibold sm:flex-none sm:text-[13px]"
              >
                {submitting ? (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                ) : (
                  <Play className="h-3.5 w-3.5 fill-current" />
                )}
                {t("开始测试")}
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Save Preset Modal */}
      <Modal
        open={saveModalOpen}
        onClose={() => setSaveModalOpen(false)}
        title={activeRuleId ? t("更新常用方案") : t("保存为常用方案")}
        subtitle={t(
          "保存当前选中的检测项、筛选条件与执行参数，方便下次一键调用。"
        )}
        size="md"
        footer={
          <>
            <button
              type="button"
              onClick={() => setSaveModalOpen(false)}
              className="btn-secondary rounded-lg px-3.5 py-2 text-xs font-medium sm:text-sm"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="save-rule-form"
              disabled={savingRule}
              className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-medium sm:text-sm"
            >
              {savingRule && <Loader2 className="h-4 w-4 animate-spin" />}
              {t("保存方案")}
            </button>
          </>
        }
      >
        <form id="save-rule-form" onSubmit={saveAsRule} className="space-y-4">
          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("方案名称")}</span>
            <input
              type="text"
              required
              value={ruleName}
              onChange={(e) => setRuleName(e.target.value)}
              placeholder={t("例如：日常解锁体检")}
              className="field-input"
            />
          </label>
          <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("备注说明（可选）")}</span>
            <input
              type="text"
              value={ruleDesc}
              onChange={(e) => setRuleDesc(e.target.value)}
              placeholder={t("简短描述该方案用途")}
              className="field-input"
            />
          </label>
          <Toggle
            checked={ruleDefault}
            onChange={setRuleDefault}
            label={t("设为默认方案")}
            description={t(
              "打开测速工作台或通过 Telegram 直发订阅时自动选用此方案。"
            )}
          />
        </form>
      </Modal>
    </div>
  );
}
