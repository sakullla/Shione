import React, { useCallback, useEffect, useMemo, useState } from "react";
import {
  AlertCircle,
  BarChart3,
  Bookmark,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Copy,
  Edit3,
  Eye,
  Gauge,
  Globe,
  KeyRound,
  Link2,
  Loader2,
  Pin,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Send,
  Server,
  SlidersHorizontal,
  Sparkles,
  Trash2,
  Unlink,
  User,
  X,
  Zap,
} from "lucide-react";
import { PagedList } from "@/components/PagedList";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api, apiDel, apiPost, apiPut } from "@/lib/api";
import {
  copyText,
  formatBytes,
  formatDateTime,
  MiB,
  type Tone,
} from "@/lib/format";
import { navigateTo } from "@/lib/router";
import {
  AlertBanner,
  Badge,
  Card,
  EmptyState,
  LimitsEditor,
  Modal,
  PageHeader,
  SearchInput,
  SegmentedControl,
  Select,
  Skeleton,
  Toggle,
} from "@/components/ui";
import type {
  BackendQuotaView,
  CatalogView,
  GroupLimits,
  LinkChallenge,
  NodeFilter,
  Rule,
  TaskParams,
  TestItem,
  UsageView,
  UserPreferences,
} from "@/types/api";

type AccountTab = "profile" | "usage" | "rules";

const CATEGORY_LABELS: Record<string, string> = {
  connectivity: "基础连通与延迟",
  latency: "基础连通与延迟",
  bandwidth: "带宽测速",
  topology: "入口与出口拓扑",
  service: "流媒体与 AI 解锁",
  script: "扩展脚本",
};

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

function presetIcon(id: string): React.ReactNode {
  switch (id) {
    case "fast":
      return <Zap className="h-3.5 w-3.5" />;
    case "unlock":
      return <Sparkles className="h-3.5 w-3.5" />;
    case "speed":
      return <Gauge className="h-3.5 w-3.5" />;
    case "topology":
      return <Globe className="h-3.5 w-3.5" />;
    default:
      return <Sparkles className="h-3.5 w-3.5" />;
  }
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

function sameStringList(a: string[], b: string[]): boolean {
  if (a.length !== b.length) return false;
  for (let i = 0; i < a.length; i++) {
    if (a[i] !== b[i]) return false;
  }
  return true;
}

function computeQuotaMeter(used: number, limit: number): {
  unlimited: boolean;
  pct: number;
  tone: Tone;
  barColor: string;
} {
  if (limit < 0) {
    return {
      unlimited: true,
      pct: 0,
      tone: "neutral",
      barColor: "var(--brand)",
    };
  }
  const pct =
    limit === 0 ? 100 : Math.min(100, Math.round((used / limit) * 100));
  if (pct >= 90 || limit === 0) {
    return { unlimited: false, pct, tone: "bad", barColor: "var(--bad)" };
  }
  if (pct >= 75) {
    return { unlimited: false, pct, tone: "warn", barColor: "var(--warn)" };
  }
  return { unlimited: false, pct, tone: "ok", barColor: "var(--ok)" };
}

function QuotaProgressRow({
  label,
  usedText,
  limitText,
  used,
  limit,
}: {
  label: string;
  usedText: string;
  limitText: string;
  used: number;
  limit: number;
}) {
  const m = computeQuotaMeter(used, limit);
  return (
    <div className="space-y-1">
      <div className="flex items-center justify-between gap-2 text-xs tabular-nums">
        <span className="text-[var(--muted)]">{label}</span>
        <div className="flex items-center gap-1.5">
          <span className="font-medium text-[var(--ink)]">{usedText}</span>
          <span className="text-[var(--muted)]">/ {limitText}</span>
          {!m.unlimited && (
            <span
              className={`rounded px-1 py-px text-[10px] font-semibold ${
                m.tone === "bad"
                  ? "bg-[var(--bad-soft)] text-[var(--bad)]"
                  : m.tone === "warn"
                    ? "bg-[var(--warn-soft)] text-[var(--warn)]"
                    : "bg-[var(--surface-2)] text-[var(--muted)]"
              }`}
            >
              {m.pct}%
            </span>
          )}
        </div>
      </div>
      <div className="h-1.5 overflow-hidden rounded-full bg-[var(--surface-2)]">
        {m.unlimited ? (
          <div className="h-full w-full bg-[var(--surface-3)]/50" />
        ) : (
          <div
            className="h-full rounded-full transition-[width] duration-300"
            style={{
              width: `${Math.max(m.pct > 0 ? 3 : 0, m.pct)}%`,
              background: m.barColor,
            }}
          />
        )}
      </div>
    </div>
  );
}

interface PresetFormState {
  id: string;
  name: string;
  description: string;
  is_default: boolean;
  sort_by: string;
  items: string[];
  backends: string[];
  includeText: string;
  excludeText: string;
  includeRegex: string;
  excludeRegex: string;
  protocols: string[];
  downloadSec: string;
  uploadSec: string;
  downloadThreads: string;
  uploadThreads: string;
  concurrency: string;
  singleTimeout: string;
  scriptTimeout: string;
  perNodeDlMiB: string;
  perNodeUlMiB: string;
}

const EMPTY_PRESET_FORM: PresetFormState = {
  id: "",
  name: "",
  description: "",
  is_default: false,
  sort_by: "",
  items: [],
  backends: [],
  includeText: "",
  excludeText: "",
  includeRegex: "",
  excludeRegex: "",
  protocols: [],
  downloadSec: "",
  uploadSec: "",
  downloadThreads: "",
  uploadThreads: "",
  concurrency: "",
  singleTimeout: "",
  scriptTimeout: "",
  perNodeDlMiB: "",
  perNodeUlMiB: "",
};

function ruleToForm(rule: Rule): PresetFormState {
  return {
    id: rule.id,
    name: rule.name || "",
    description: rule.description || "",
    is_default: Boolean(rule.is_default),
    sort_by: rule.sort_by || rule.params?.sort_by || "",
    items: [...(rule.items || [])],
    backends: [...(rule.backends || [])],
    includeText: (rule.filter?.include || []).join(", "),
    excludeText: (rule.filter?.exclude || []).join(", "),
    includeRegex: rule.filter?.include_regex || "",
    excludeRegex: rule.filter?.exclude_regex || "",
    protocols: [...(rule.filter?.protocols || [])],
    downloadSec: rule.params?.download_seconds
      ? String(rule.params.download_seconds)
      : "",
    uploadSec: rule.params?.upload_seconds
      ? String(rule.params.upload_seconds)
      : "",
    downloadThreads: rule.params?.download_threads
      ? String(rule.params.download_threads)
      : "",
    uploadThreads: rule.params?.upload_threads
      ? String(rule.params.upload_threads)
      : "",
    concurrency: rule.params?.concurrency
      ? String(rule.params.concurrency)
      : "",
    singleTimeout: rule.params?.single_timeout_seconds
      ? String(rule.params.single_timeout_seconds)
      : "",
    scriptTimeout: rule.params?.script_timeout_seconds
      ? String(rule.params.script_timeout_seconds)
      : "",
    perNodeDlMiB: rule.per_node_limit?.download_bytes
      ? String(Math.round(rule.per_node_limit.download_bytes / MiB))
      : "",
    perNodeUlMiB: rule.per_node_limit?.upload_bytes
      ? String(Math.round(rule.per_node_limit.upload_bytes / MiB))
      : "",
  };
}

function sortLabel(sortBy?: string): string {
  const found = SORT_OPTIONS.find((o) => o.value === (sortBy || ""));
  return found ? t(found.label) : sortBy || t("原始顺序");
}

function hasRuleFilter(f?: NodeFilter): boolean {
  if (!f) return false;
  return Boolean(
    (f.include && f.include.length > 0) ||
      (f.exclude && f.exclude.length > 0) ||
      f.include_regex ||
      f.exclude_regex ||
      (f.protocols && f.protocols.length > 0)
  );
}

function hasRuleParams(r: Rule): boolean {
  const p = r.params;
  return Boolean(
    p?.download_seconds ||
      p?.upload_seconds ||
      p?.download_threads ||
      p?.upload_threads ||
      p?.concurrency ||
      p?.single_timeout_seconds ||
      p?.script_timeout_seconds ||
      r.per_node_limit?.download_bytes ||
      r.per_node_limit?.upload_bytes
  );
}

export function AccountPage({
  initialTab = "profile",
}: {
  initialTab?: AccountTab;
}) {
  const {
    account,
    authSource,
    activeGroup,
    canManageGroup,
    refreshAccount,
    logout,
  } = useApp();
  const { toast, confirm } = useToast();

  const [tab, setTab] = useState<AccountTab>(initialTab);
  useEffect(() => {
    setTab(initialTab);
  }, [initialTab]);

  function selectTab(next: AccountTab) {
    setTab(next);
    navigateTo(next === "profile" ? "account" : `account/${next}`);
  }

  // Profile & Password
  const [displayName, setDisplayName] = useState(account?.name || "");
  const [savingProfile, setSavingProfile] = useState(false);
  const [currentPwd, setCurrentPwd] = useState("");
  const [newPwd, setNewPwd] = useState("");
  const [confirmPwd, setConfirmPwd] = useState("");
  const [savingPwd, setSavingPwd] = useState(false);

  // Telegram Link (3-step wizard)
  const [tgIdInput, setTgIdInput] = useState("");
  const [challenge, setChallenge] = useState<LinkChallenge | null>(null);
  const [manualCode, setManualCode] = useState("");
  const [tgBusy, setTgBusy] = useState(false);

  // Usage
  const [usage, setUsage] = useState<UsageView | null>(null);
  const [usageLoading, setUsageLoading] = useState(false);
  const [quotaModal, setQuotaModal] = useState<BackendQuotaView | null>(null);
  const [quotaDraft, setQuotaDraft] = useState<GroupLimits>({
    tasks: -1,
    download_bytes: -1,
    upload_bytes: -1,
  });
  const [savingQuota, setSavingQuota] = useState(false);

  // Space Defaults & Saved Presets (Tab 3)
  const [catalog, setCatalog] = useState<CatalogView | null>(null);
  const [rules, setRules] = useState<Rule[]>([]);
  const [rulesLoading, setRulesLoading] = useState(false);
  const [catalogError, setCatalogError] = useState("");

  // Personal Defaults Editor state
  const [defaultItemsDraft, setDefaultItemsDraft] = useState<string[]>([]);
  const [defaultBackendsDraft, setDefaultBackendsDraft] = useState<string[]>(
    []
  );
  const [defaultItemSearch, setDefaultItemSearch] = useState("");
  const [savingDefaults, setSavingDefaults] = useState(false);

  // Saved Presets detail expansion & CRUD modal
  const [expandedRuleId, setExpandedRuleId] = useState<string>("");
  const [presetModalOpen, setPresetModalOpen] = useState(false);
  const [presetForm, setPresetForm] =
    useState<PresetFormState>(EMPTY_PRESET_FORM);
  const [presetItemSearch, setPresetItemSearch] = useState("");
  const [presetAdvOpen, setPresetAdvOpen] = useState(false);
  const [savingPreset, setSavingPreset] = useState(false);

  const canEditRules = !activeGroup || canManageGroup;

  useEffect(() => {
    setDisplayName(account?.name || "");
  }, [account?.name]);

  const loadUsage = useCallback(async () => {
    setUsageLoading(true);
    try {
      const qs = activeGroup
        ? `?group_id=${encodeURIComponent(activeGroup)}`
        : "";
      const res = await api<UsageView>(`/v1/usage${qs}`);
      setUsage(res);
    } catch (e) {
      toast(e instanceof Error ? e.message : t("加载资源用量失败"), "error");
    } finally {
      setUsageLoading(false);
    }
  }, [activeGroup, toast]);

  const loadDefaultsAndRules = useCallback(async () => {
    setRulesLoading(true);
    setCatalogError("");
    try {
      const qs = activeGroup
        ? `?group_id=${encodeURIComponent(activeGroup)}`
        : "";
      const cat = await api<CatalogView>(`/v1/catalog${qs}`);
      setCatalog(cat);
      setRules(cat.rules || []);
      setDefaultItemsDraft([...(cat.preferences?.default_items || [])]);
      setDefaultBackendsDraft([...(cat.preferences?.default_backends || [])]);
    } catch (e) {
      // Fallback to /v1/rules when catalog is unavailable (e.g. unauthorized personal user).
      setCatalog(null);
      setCatalogError(
        e instanceof Error ? e.message : t("无法加载个人默认配置目录")
      );
      try {
        const qs = activeGroup
          ? `?group_id=${encodeURIComponent(activeGroup)}`
          : "";
        const res = await api<{ rules: Rule[] }>(`/v1/rules${qs}`);
        setRules(res.rules || []);
      } catch (rErr) {
        setRules([]);
        toast(
          rErr instanceof Error ? rErr.message : t("加载常用预设失败"),
          "error"
        );
      }
    } finally {
      setRulesLoading(false);
    }
  }, [activeGroup, toast]);

  useEffect(() => {
    if (tab === "usage") loadUsage();
    if (tab === "rules") loadDefaultsAndRules();
  }, [tab, loadUsage, loadDefaultsAndRules]);

  useEffect(() => {
    if (tab !== "profile" || authSource !== "password" || account?.telegram_id)
      return;
    api<LinkChallenge>("/v1/auth/telegram/link")
      .then((c) => {
        if (c?.telegram_id) {
          setChallenge((prev) => ({
            ...c,
            code: c.code || prev?.code,
          }));
        }
      })
      .catch(() => {});
  }, [tab, authSource, account?.telegram_id]);

  // Derived maps for items & backends
  const itemsById = useMemo(() => {
    const map = new Map<string, TestItem>();
    for (const item of catalog?.items || []) {
      map.set(item.id, item);
    }
    return map;
  }, [catalog?.items]);

  const backendsById = useMemo(() => {
    const map = new Map<string, CatalogView["backends"][number]>();
    for (const b of catalog?.backends || []) {
      map.set(b.id, b);
    }
    return map;
  }, [catalog?.backends]);

  const maxBackends = Math.max(1, catalog?.max_backends || 1);

  const groupedDefaultItems = useMemo(() => {
    const q = defaultItemSearch.trim().toLowerCase();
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
  }, [catalog?.items, defaultItemSearch]);

  const groupedPresetItems = useMemo(() => {
    const q = presetItemSearch.trim().toLowerCase();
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
  }, [catalog?.items, presetItemSearch]);

  const savedDefaultItems = catalog?.preferences?.default_items || [];
  const savedDefaultBackends = catalog?.preferences?.default_backends || [];
  const defaultsDirty =
    !sameStringList(defaultItemsDraft, savedDefaultItems) ||
    !sameStringList(defaultBackendsDraft, savedDefaultBackends);

  const offlinePinnedDefaults = useMemo(
    () =>
      defaultBackendsDraft
        .map((id) => backendsById.get(id))
        .filter((b): b is NonNullable<typeof b> =>
          Boolean(b && b.state === "offline")
        ),
    [defaultBackendsDraft, backendsById]
  );

  // Handlers
  async function saveProfile(e: React.FormEvent) {
    e.preventDefault();
    setSavingProfile(true);
    try {
      await apiPut("/v1/auth/profile", { name: displayName.trim() });
      await refreshAccount();
      toast(t("已更新个人资料。"), "ok");
    } catch (err) {
      toast(err instanceof Error ? err.message : t("更新失败"), "error");
    } finally {
      setSavingProfile(false);
    }
  }

  async function savePassword(e: React.FormEvent) {
    e.preventDefault();
    if (newPwd.length < 8) {
      toast(t("密码长度需至少 8 位。"), "warn");
      return;
    }
    if (newPwd !== confirmPwd) {
      toast(t("两次输入的密码不一致。"), "warn");
      return;
    }
    setSavingPwd(true);
    try {
      await apiPost("/v1/auth/password", {
        current_password: currentPwd,
        new_password: newPwd,
      });
      await refreshAccount();
      setCurrentPwd("");
      setNewPwd("");
      setConfirmPwd("");
      toast(t("密码已更新，其他设备会话已失效。"), "ok");
    } catch (err) {
      toast(err instanceof Error ? err.message : t("修改密码失败"), "error");
    } finally {
      setSavingPwd(false);
    }
  }

  const tgIdTrimmed = tgIdInput.trim();
  const tgIdInvalid = tgIdTrimmed.length > 0 && !/^\d+$/.test(tgIdTrimmed);

  async function startLink(e: React.FormEvent) {
    e.preventDefault();
    if (!/^\d+$/.test(tgIdTrimmed)) {
      toast(t("Telegram ID 应为纯数字。"), "warn");
      return;
    }
    setTgBusy(true);
    try {
      const c = await apiPost<LinkChallenge>("/v1/auth/telegram/link", {
        telegram_id: tgIdTrimmed,
      });
      setChallenge(c);
      toast(t("已生成绑定码，请在 Telegram 机器人中发送确认。"), "ok");
    } catch (err) {
      toast(err instanceof Error ? err.message : t("生成绑定码失败"), "error");
    } finally {
      setTgBusy(false);
    }
  }

  async function checkLinkStatus() {
    setTgBusy(true);
    try {
      const c = await api<LinkChallenge>("/v1/auth/telegram/link");
      setChallenge((prev) => ({
        ...c,
        code: c.code || prev?.code,
      }));
      if (c.proved) toast(t("机器人已确认，请点击「完成绑定」。"), "ok");
      else toast(t("尚未收到机器人确认，请先发送绑定码。"), "info");
    } catch (err) {
      toast(err instanceof Error ? err.message : t("查询状态失败"), "error");
    } finally {
      setTgBusy(false);
    }
  }

  async function finishLink() {
    const codeToUse = (challenge?.code || manualCode).trim();
    if (!codeToUse) {
      toast(t("请输入绑定码，或重新生成绑定码。"), "warn");
      return;
    }
    setTgBusy(true);
    try {
      await apiPost("/v1/auth/telegram/confirm", { code: codeToUse });
      toast(t("Telegram 绑定完成，请重新登录。"), "ok");
      await logout();
    } catch (err) {
      toast(err instanceof Error ? err.message : t("确认绑定失败"), "error");
    } finally {
      setTgBusy(false);
    }
  }

  async function unlinkTelegram() {
    const ok = await confirm({
      title: t("解除 Telegram 绑定"),
      message: t("解绑后，Telegram 机器人将不再关联此 Web 账号。"),
      confirmText: t("确认解绑"),
      danger: true,
    });
    if (!ok) return;
    setTgBusy(true);
    try {
      await apiPost("/v1/auth/telegram/unlink", {});
      await refreshAccount();
      setChallenge(null);
      toast(t("已解除 Telegram 绑定。"), "ok");
    } catch (err) {
      toast(err instanceof Error ? err.message : t("解绑失败"), "error");
    } finally {
      setTgBusy(false);
    }
  }

  // Personal Defaults actions
  function toggleDefaultBackend(id: string) {
    const target = backendsById.get(id);
    const exists = defaultBackendsDraft.includes(id);
    if (exists) {
      setDefaultBackendsDraft((prev) => prev.filter((x) => x !== id));
      return;
    }
    if (target?.state === "offline") {
      toast(t("该测速后端当前离线，不可固定为默认后端。"), "warn");
      return;
    }
    if (maxBackends <= 1) {
      setDefaultBackendsDraft([id]);
      return;
    }
    if (defaultBackendsDraft.length >= maxBackends) {
      toast(t("单次测试最多同时选择 {0} 个测速后端。", maxBackends), "warn");
      return;
    }
    setDefaultBackendsDraft((prev) => [...prev, id]);
  }

  function toggleDefaultItem(item: TestItem) {
    const checked = defaultItemsDraft.includes(item.id);
    if (checked) {
      setDefaultItemsDraft((prev) => prev.filter((id) => id !== item.id));
      return;
    }
    if (!item.enabled) {
      toast(item.reason || t("该检测项当前不可用。"), "warn");
      return;
    }
    setDefaultItemsDraft((prev) => [...prev, item.id]);
  }

  async function savePersonalDefaults(e: React.FormEvent) {
    e.preventDefault();
    setSavingDefaults(true);
    try {
      const currentPrefs =
        catalog?.preferences ||
        (await api<UserPreferences>("/v1/preferences").catch(
          () => ({}) as UserPreferences
        ));
      await apiPut<UserPreferences>("/v1/preferences", {
        ...currentPrefs,
        default_items: defaultItemsDraft,
        default_backends: defaultBackendsDraft,
      });
      toast(t("已保存个人默认配置。"), "ok");
      await loadDefaultsAndRules();
    } catch (err) {
      toast(
        err instanceof Error ? err.message : t("保存默认配置失败"),
        "error"
      );
    } finally {
      setSavingDefaults(false);
    }
  }

  // Saved Preset CRUD actions
  function openCreatePreset() {
    const initialItems =
      (catalog?.default_items || []).length > 0
        ? [...(catalog?.default_items || [])]
        : (catalog?.quick_presets?.[0]?.items || []).slice();
    const initialBackends = [...(catalog?.default_backends || [])];
    setPresetForm({
      ...EMPTY_PRESET_FORM,
      items: initialItems,
      backends: initialBackends,
    });
    setPresetItemSearch("");
    setPresetAdvOpen(false);
    setPresetModalOpen(true);
  }

  function openEditPreset(rule: Rule) {
    setPresetForm(ruleToForm(rule));
    setPresetItemSearch("");
    setPresetAdvOpen(hasRuleFilter(rule.filter) || hasRuleParams(rule));
    setPresetModalOpen(true);
  }

  function togglePresetBackend(id: string) {
    const target = backendsById.get(id);
    const exists = presetForm.backends.includes(id);
    if (exists) {
      setPresetForm((p) => ({
        ...p,
        backends: p.backends.filter((x) => x !== id),
      }));
      return;
    }
    if (target?.state === "offline") {
      toast(t("该测速后端当前离线，不可选择。"), "warn");
      return;
    }
    if (maxBackends <= 1) {
      setPresetForm((p) => ({ ...p, backends: [id] }));
      return;
    }
    if (presetForm.backends.length >= maxBackends) {
      toast(t("单次测试最多同时选择 {0} 个测速后端。", maxBackends), "warn");
      return;
    }
    setPresetForm((p) => ({ ...p, backends: [...p.backends, id] }));
  }

  function togglePresetItem(item: TestItem) {
    const checked = presetForm.items.includes(item.id);
    if (checked) {
      setPresetForm((p) => ({
        ...p,
        items: p.items.filter((x) => x !== item.id),
      }));
      return;
    }
    if (!item.enabled) {
      toast(item.reason || t("该检测项当前不可用。"), "warn");
      return;
    }
    setPresetForm((p) => ({ ...p, items: [...p.items, item.id] }));
  }

  const presetIncludeRegexErr = useMemo(
    () => validateRegex(presetForm.includeRegex),
    [presetForm.includeRegex]
  );
  const presetExcludeRegexErr = useMemo(
    () => validateRegex(presetForm.excludeRegex),
    [presetForm.excludeRegex]
  );

  async function savePreset(e: React.FormEvent) {
    e.preventDefault();
    const cleanName = presetForm.name.trim();
    if (!cleanName) {
      toast(t("请填写预设名称。"), "warn");
      return;
    }
    if (presetForm.items.length === 0) {
      toast(t("请至少选择 1 个检测项。"), "warn");
      return;
    }
    if (presetForm.backends.length === 0) {
      toast(t("请先选择至少 1 个在线测速后端。"), "warn");
      return;
    }
    if (presetIncludeRegexErr || presetExcludeRegexErr) {
      toast(presetIncludeRegexErr || presetExcludeRegexErr, "error");
      return;
    }

    const filter: NodeFilter = {
      include: parseCommaList(presetForm.includeText),
      exclude: parseCommaList(presetForm.excludeText),
      include_regex: presetForm.includeRegex.trim() || undefined,
      exclude_regex: presetForm.excludeRegex.trim() || undefined,
      protocols: presetForm.protocols,
    };

    const params: TaskParams = {};
    if (Number(presetForm.downloadSec) > 0) {
      params.download_seconds = Math.floor(Number(presetForm.downloadSec));
    }
    if (Number(presetForm.uploadSec) > 0) {
      params.upload_seconds = Math.floor(Number(presetForm.uploadSec));
    }
    if (Number(presetForm.downloadThreads) > 0) {
      params.download_threads = Math.floor(Number(presetForm.downloadThreads));
    }
    if (Number(presetForm.uploadThreads) > 0) {
      params.upload_threads = Math.floor(Number(presetForm.uploadThreads));
    }
    if (Number(presetForm.concurrency) > 0) {
      params.concurrency = Math.floor(Number(presetForm.concurrency));
    }
    if (Number(presetForm.singleTimeout) > 0) {
      params.single_timeout_seconds = Math.floor(
        Number(presetForm.singleTimeout)
      );
    }
    if (Number(presetForm.scriptTimeout) > 0) {
      params.script_timeout_seconds = Math.floor(
        Number(presetForm.scriptTimeout)
      );
    }
    if (presetForm.sort_by) {
      params.sort_by = presetForm.sort_by;
    }

    const dlCap =
      Number(presetForm.perNodeDlMiB) > 0
        ? Math.round(Number(presetForm.perNodeDlMiB) * MiB)
        : 0;
    const ulCap =
      Number(presetForm.perNodeUlMiB) > 0
        ? Math.round(Number(presetForm.perNodeUlMiB) * MiB)
        : 0;

    const body = {
      group_id: activeGroup || undefined,
      name: cleanName,
      description: presetForm.description.trim(),
      is_default: presetForm.is_default,
      sort_by: presetForm.sort_by,
      filter,
      items: presetForm.items,
      backends: presetForm.backends,
      params,
      per_node_limit:
        dlCap > 0 || ulCap > 0
          ? { download_bytes: dlCap, upload_bytes: ulCap }
          : undefined,
    };

    setSavingPreset(true);
    try {
      const isEdit = Boolean(presetForm.id);
      if (isEdit) {
        await apiPut<Rule>(
          `/v1/rules/${encodeURIComponent(presetForm.id)}`,
          body
        );
        toast(t("已更新常用预设「{0}」。", cleanName), "ok");
      } else {
        await apiPost<Rule>("/v1/rules", body);
        toast(t("已保存常用预设「{0}」。", cleanName), "ok");
      }
      setPresetModalOpen(false);
      await loadDefaultsAndRules();
    } catch (err) {
      toast(err instanceof Error ? err.message : t("保存预设失败"), "error");
    } finally {
      setSavingPreset(false);
    }
  }

  async function deleteRule(rule: Rule) {
    const ok = await confirm({
      title: t("删除预设「{0}」", rule.name),
      message: t("删除后无法恢复，历史任务记录不受影响。"),
      confirmText: t("删除"),
      danger: true,
    });
    if (!ok) return;
    try {
      await apiDel(`/v1/rules/${encodeURIComponent(rule.id)}`);
      setRules((prev) => prev.filter((r) => r.id !== rule.id));
      if (expandedRuleId === rule.id) setExpandedRuleId("");
      toast(t("已删除常用预设。"), "ok");
    } catch (e) {
      toast(e instanceof Error ? e.message : t("删除失败"), "error");
    }
  }

  async function saveBackendQuota(e: React.FormEvent) {
    e.preventDefault();
    if (!quotaModal) return;
    setSavingQuota(true);
    try {
      const scope = activeGroup
        ? `g:${activeGroup}`
        : `u:${account?.id || ""}`;
      await apiPut("/v1/admin/quota", {
        scope,
        backend_id: quotaModal.id,
        limits: quotaDraft,
      });
      setQuotaModal(null);
      toast(t("已保存后端额度。"), "ok");
      await loadUsage();
    } catch (err) {
      toast(err instanceof Error ? err.message : t("保存额度失败"), "error");
    } finally {
      setSavingQuota(false);
    }
  }

  // Telegram 3-step wizard active step: 1 = enter ID, 2 = bot confirmation, 3 = ready to finish
  const tgWizardStep = !challenge ? 1 : challenge.proved ? 3 : 2;
  const pwdMismatch = confirmPwd.length > 0 && newPwd !== confirmPwd;
  const pwdTooShort = newPwd.length > 0 && newPwd.length < 8;

  return (
    <div className="space-y-4 sm:space-y-5">
      <PageHeader
        title={t("账号")}
        subtitle={t(
          "管理个人资料、Telegram 绑定、资源用量、默认配置与常用预设。"
        )}
      />

      {/* Shared SegmentedControl sub-navigation */}
      <div className="max-w-full overflow-x-auto">
        <SegmentedControl<AccountTab>
          ariaLabel={t("账号设置分区")}
          value={tab}
          onChange={selectTab}
          options={[
            {
              value: "profile",
              label: t("资料与绑定"),
              icon: <User className="h-3.5 w-3.5" />,
            },
            {
              value: "usage",
              label: t("资源用量"),
              icon: <BarChart3 className="h-3.5 w-3.5" />,
            },
            {
              value: "rules",
              label: t("默认配置与常用预设"),
              icon: <Bookmark className="h-3.5 w-3.5" />,
              badge:
                tab === "rules" && rules.length > 0 ? rules.length : undefined,
            },
          ]}
        />
      </div>

      {/* Tab 1: Profile, Password, 3-Step Telegram Link Wizard */}
      {tab === "profile" && (
        <div className="grid grid-cols-1 gap-4 lg:grid-cols-2 lg:gap-5">
          <Card
            title={t("基本信息")}
            subtitle={
              account?.username
                ? `${t("登录名")}: ${account.username}`
                : undefined
            }
          >
            <form onSubmit={saveProfile} className="space-y-4">
              <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("显示名称")}</span>
                <input
                  type="text"
                  required
                  value={displayName}
                  onChange={(e) => setDisplayName(e.target.value)}
                  className="field-input"
                />
              </label>
              <div className="flex items-center gap-2 text-xs text-[var(--muted)]">
                <span>{t("角色")}：</span>
                <Badge tone={account?.role === "admin" ? "brand" : "neutral"}>
                  {account?.role === "admin" ? t("实例管理员") : t("成员")}
                </Badge>
              </div>
              <button
                type="submit"
                disabled={savingProfile}
                className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
              >
                {savingProfile && (
                  <Loader2 className="h-3.5 w-3.5 animate-spin" />
                )}
                {t("保存资料")}
              </button>
            </form>
          </Card>

          <Card
            title={
              <span className="inline-flex items-center gap-1.5">
                <Send className="h-4 w-4 text-[var(--brand)]" />
                {t("Telegram 账号绑定")}
              </span>
            }
            subtitle={t(
              "绑定后可在 Web 与 Telegram 机器人之间同步任务历史、额度、默认配置与常用预设。"
            )}
          >
            {account?.telegram_id ? (
              <div className="flex flex-col gap-3 rounded-xl border border-[var(--ok-line)] bg-[var(--ok-soft)] px-4 py-3 sm:flex-row sm:items-center sm:justify-between">
                <div className="flex min-w-0 items-center gap-2.5">
                  <CheckCircle2 className="h-4 w-4 shrink-0 text-[var(--ok)]" />
                  <div className="min-w-0">
                    <div className="text-xs font-semibold text-[var(--ink)]">
                      {t("已绑定 Telegram")}
                    </div>
                    <div className="break-all font-mono text-xs text-[var(--muted)] tabular-nums">
                      ID: {account.telegram_id}
                    </div>
                  </div>
                </div>
                {authSource === "password" && (
                  <button
                    type="button"
                    disabled={tgBusy}
                    onClick={unlinkTelegram}
                    className="btn-secondary inline-flex shrink-0 items-center gap-1 self-start whitespace-nowrap rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--bad)] sm:self-auto"
                  >
                    <Unlink className="h-3.5 w-3.5" />
                    {t("解除绑定")}
                  </button>
                )}
              </div>
            ) : authSource !== "password" ? (
              <AlertBanner tone="info">
                {t("请使用独立账号密码登录后再进行 Telegram 绑定或解绑操作。")}
              </AlertBanner>
            ) : (
              <div className="space-y-4">
                <ol
                  aria-label={t("Telegram 绑定步骤")}
                  className="grid grid-cols-3 gap-1.5 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/60 p-1.5"
                >
                  {[
                    { num: 1, label: t("输入 ID") },
                    { num: 2, label: t("机器人确认") },
                    { num: 3, label: t("完成绑定") },
                  ].map((st) => {
                    const done = tgWizardStep > st.num;
                    const active = tgWizardStep === st.num;
                    return (
                      <li
                        key={st.num}
                        className={`flex items-center justify-center gap-1.5 rounded-lg px-2 py-1.5 text-[11px] font-medium transition-colors ${
                          active
                            ? "border border-[var(--line)] bg-[var(--surface)] text-[var(--ink)] shadow-[var(--shadow-xs)]"
                            : done
                              ? "text-[var(--ok)]"
                              : "text-[var(--muted)]"
                        }`}
                      >
                        <span
                          className={`flex h-4 w-4 shrink-0 items-center justify-center rounded-full text-[10px] font-bold tabular-nums ${
                            done
                              ? "bg-[var(--ok)] text-white"
                              : active
                                ? "bg-[var(--brand)] text-[var(--brand-on)]"
                                : "bg-[var(--surface-3)] text-[var(--muted)]"
                          }`}
                        >
                          {done ? <Check className="h-2.5 w-2.5" /> : st.num}
                        </span>
                        <span className="truncate">{st.label}</span>
                      </li>
                    );
                  })}
                </ol>

                {!challenge ? (
                  <form onSubmit={startLink} className="space-y-3">
                    <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
                      <span>{t("你的数字 Telegram ID")}</span>
                      <input
                        type="text"
                        inputMode="numeric"
                        required
                        aria-invalid={tgIdInvalid || undefined}
                        value={tgIdInput}
                        onChange={(e) => setTgIdInput(e.target.value)}
                        placeholder={t("可在机器人发送 /start 查看")}
                        className="field-input font-mono tabular-nums"
                      />
                    </label>
                    {tgIdInvalid && (
                      <p className="text-[11px] text-[var(--bad)]">
                        {t("Telegram ID 应为纯数字。")}
                      </p>
                    )}
                    <button
                      type="submit"
                      disabled={tgBusy || tgIdInvalid || !tgIdTrimmed}
                      className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
                    >
                      {tgBusy ? (
                        <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      ) : (
                        <Link2 className="h-3.5 w-3.5" />
                      )}
                      {t("获取绑定码")}
                    </button>
                  </form>
                ) : (
                  <div className="space-y-3 text-xs">
                    <div
                      className={`space-y-2.5 rounded-xl border p-3.5 ${
                        challenge.proved
                          ? "border-[var(--ok-line)] bg-[var(--ok-soft)]/50"
                          : "border-[var(--line)] bg-[var(--surface-2)]/55"
                      }`}
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="font-semibold text-[var(--ink)]">
                          {challenge.proved
                            ? t("机器人已确认身份，请完成绑定")
                            : t("在 Telegram 机器人私聊中发送以下指令")}
                        </span>
                        <Badge tone={challenge.proved ? "ok" : "info"}>
                          {challenge.proved ? t("已确认") : t("等待确认")}
                        </Badge>
                      </div>

                      {challenge.code ? (
                        <div className="flex items-center justify-between gap-2 rounded-lg border border-[var(--line)] bg-[var(--surface)] px-3 py-2 font-mono text-xs">
                          <code className="min-w-0 break-all">
                            /link {challenge.code}
                          </code>
                          <button
                            type="button"
                            onClick={async () => {
                              await copyText(`/link ${challenge.code}`);
                              toast(t("已复制绑定指令。"), "ok");
                            }}
                            aria-label={t("复制")}
                            className="btn-ghost shrink-0 rounded-md p-1"
                          >
                            <Copy className="h-3.5 w-3.5" />
                          </button>
                        </div>
                      ) : (
                        <div className="space-y-1.5">
                          <p className="text-[var(--muted)]">
                            {t(
                              "页面刷新后不再回显绑定码。若已在机器人确认，请在下方输入之前获取的绑定码，或点击「重新生成」。"
                            )}
                          </p>
                          <input
                            type="text"
                            value={manualCode}
                            onChange={(e) => setManualCode(e.target.value)}
                            placeholder={t("输入之前获取的绑定码")}
                            className="field-input font-mono text-xs"
                          />
                        </div>
                      )}

                      <p className="text-[11px] text-[var(--muted)]">
                        {t("完成绑定后当前会话将失效，需重新登录。")}
                      </p>
                    </div>

                    <div className="flex flex-wrap items-center gap-2">
                      {!challenge.proved && (
                        <button
                          type="button"
                          disabled={tgBusy}
                          onClick={checkLinkStatus}
                          className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3 py-1.5 text-xs font-medium"
                        >
                          {tgBusy ? (
                            <Loader2 className="h-3.5 w-3.5 animate-spin" />
                          ) : (
                            <RefreshCw className="h-3.5 w-3.5" />
                          )}
                          {t("检查确认状态")}
                        </button>
                      )}
                      <button
                        type="button"
                        disabled={
                          tgBusy ||
                          !challenge.proved ||
                          !(challenge.code || manualCode.trim())
                        }
                        onClick={finishLink}
                        className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-semibold"
                      >
                        {tgBusy && challenge.proved && (
                          <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        )}
                        {t("完成绑定")}
                      </button>
                      <button
                        type="button"
                        disabled={tgBusy}
                        onClick={() => {
                          setTgIdInput(challenge.telegram_id || "");
                          setChallenge(null);
                          setManualCode("");
                        }}
                        className="btn-ghost rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--muted)]"
                      >
                        {t("重新生成")}
                      </button>
                    </div>
                  </div>
                )}
              </div>
            )}
          </Card>

          {authSource === "password" && (
            <Card
              title={
                <span className="inline-flex items-center gap-1.5">
                  <KeyRound className="h-4 w-4 text-[var(--brand)]" />
                  {t("修改密码")}
                </span>
              }
              className="lg:col-span-2"
            >
              <form
                onSubmit={savePassword}
                className="grid grid-cols-1 gap-3.5 sm:grid-cols-3"
              >
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("当前密码")}</span>
                  <input
                    type="password"
                    autoComplete="current-password"
                    required
                    value={currentPwd}
                    onChange={(e) => setCurrentPwd(e.target.value)}
                    className="field-input"
                  />
                </label>
                <div className="space-y-1">
                  <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("新密码（至少 8 位）")}</span>
                    <input
                      type="password"
                      autoComplete="new-password"
                      required
                      minLength={8}
                      aria-invalid={pwdTooShort || undefined}
                      value={newPwd}
                      onChange={(e) => setNewPwd(e.target.value)}
                      className="field-input"
                    />
                  </label>
                  {pwdTooShort && (
                    <p className="text-[11px] text-[var(--warn)]">
                      {t("密码长度需至少 8 位。")}
                    </p>
                  )}
                </div>
                <div className="space-y-1">
                  <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("确认新密码")}</span>
                    <input
                      type="password"
                      autoComplete="new-password"
                      required
                      minLength={8}
                      aria-invalid={pwdMismatch || undefined}
                      value={confirmPwd}
                      onChange={(e) => setConfirmPwd(e.target.value)}
                      className="field-input"
                    />
                  </label>
                  {pwdMismatch && (
                    <p className="text-[11px] text-[var(--bad)]">
                      {t("两次输入的密码不一致。")}
                    </p>
                  )}
                </div>
                <div className="sm:col-span-3">
                  <button
                    type="submit"
                    disabled={savingPwd || pwdTooShort || pwdMismatch}
                    className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
                  >
                    {savingPwd && (
                      <Loader2 className="h-3.5 w-3.5 animate-spin" />
                    )}
                    {t("更新密码")}
                  </button>
                </div>
              </form>
            </Card>
          )}
        </div>
      )}

      {/* Tab 2: Usage & Quotas with Semantic Threshold Bars */}
      {tab === "usage" &&
        (usageLoading ? (
          <Skeleton kind="report" />
        ) : usage ? (
          <div className="space-y-4 sm:space-y-5">
            {usage.pending_reconciliation > 0 && (
              <AlertBanner tone="info">
                {t(
                  "当前有 {0} 笔进行中任务的预扣额度待结算，完成后将自动按实际流量回补。",
                  usage.pending_reconciliation
                )}
              </AlertBanner>
            )}

            <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-3">
              {[
                {
                  label: t("月任务数"),
                  usedNum: usage.used.tasks,
                  limitNum: usage.limits.tasks,
                  reservedText:
                    usage.reserved.tasks > 0
                      ? t("预占 {0}", usage.reserved.tasks)
                      : "",
                  used: String(usage.used.tasks),
                  limit:
                    usage.limits.tasks < 0
                      ? t("不限")
                      : String(usage.limits.tasks),
                },
                {
                  label: t("月下载流量"),
                  usedNum: usage.used.download_bytes,
                  limitNum: usage.limits.download_bytes,
                  reservedText:
                    usage.reserved.download_bytes > 0
                      ? t("预占 {0}", formatBytes(usage.reserved.download_bytes))
                      : "",
                  used: formatBytes(usage.used.download_bytes),
                  limit: formatBytes(usage.limits.download_bytes),
                },
                {
                  label: t("月上传流量"),
                  usedNum: usage.used.upload_bytes,
                  limitNum: usage.limits.upload_bytes,
                  reservedText:
                    usage.reserved.upload_bytes > 0
                      ? t("预占 {0}", formatBytes(usage.reserved.upload_bytes))
                      : "",
                  used: formatBytes(usage.used.upload_bytes),
                  limit: formatBytes(usage.limits.upload_bytes),
                },
              ].map((item, i) => {
                const m = computeQuotaMeter(item.usedNum, item.limitNum);
                return (
                  <Card key={i}>
                    <div className="flex items-center justify-between gap-2 text-xs text-[var(--muted)]">
                      <span className="font-medium">{item.label}</span>
                      <span className="font-mono text-[11px] tabular-nums">
                        {usage.period}
                      </span>
                    </div>

                    <div className="mt-2 flex items-baseline justify-between gap-2 tabular-nums">
                      <div className="flex min-w-0 items-baseline gap-1.5">
                        <span className="truncate text-xl font-semibold tracking-tight text-[var(--ink)]">
                          {item.used}
                        </span>
                        <span className="shrink-0 text-xs text-[var(--muted)]">
                          / {item.limit}
                        </span>
                      </div>
                      {m.unlimited ? (
                        <Badge tone="neutral">{t("不限")}</Badge>
                      ) : (
                        <Badge tone={m.tone}>{m.pct}%</Badge>
                      )}
                    </div>

                    <div className="mt-3 h-1.5 overflow-hidden rounded-full bg-[var(--surface-2)]">
                      {m.unlimited ? (
                        <div className="h-full w-full bg-[var(--surface-3)]/45" />
                      ) : (
                        <div
                          className="h-full rounded-full transition-[width] duration-300"
                          style={{
                            width: `${Math.max(m.pct > 0 ? 3 : 0, m.pct)}%`,
                            background: m.barColor,
                          }}
                        />
                      )}
                    </div>

                    {item.reservedText && (
                      <div className="mt-1.5 text-[11px] tabular-nums text-[var(--muted)]">
                        {item.reservedText}
                      </div>
                    )}
                  </Card>
                );
              })}
            </div>

            {(usage.backends || []).length > 0 && (
              <Card
                title={t("各测速后端用量与配额")}
                subtitle={t("按测速后端分别统计本月任务数与上下行流量消耗。")}
              >
                <div className="grid grid-cols-1 gap-3 md:grid-cols-2">
                  {usage.backends!.map((b) => (
                    <div
                      key={b.id}
                      className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/30 p-4"
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <span className="min-w-0 break-words text-sm font-semibold text-[var(--ink)]">
                          {b.name}
                        </span>
                        {usage.editable && (
                          <button
                            type="button"
                            onClick={() => {
                              setQuotaModal(b);
                              setQuotaDraft({ ...b.scope_limits });
                            }}
                            className="btn-secondary inline-flex shrink-0 items-center gap-1 whitespace-nowrap rounded-lg px-2.5 py-1 text-xs font-medium"
                          >
                            <SlidersHorizontal className="h-3 w-3" />
                            {t("调整额度")}
                          </button>
                        )}
                      </div>

                      <div className="mt-3 space-y-2.5">
                        <QuotaProgressRow
                          label={t("任务")}
                          used={b.scope_used.tasks}
                          limit={b.scope_limits.tasks}
                          usedText={String(b.scope_used.tasks)}
                          limitText={
                            b.scope_limits.tasks < 0
                              ? t("不限")
                              : String(b.scope_limits.tasks)
                          }
                        />
                        <QuotaProgressRow
                          label={t("下载")}
                          used={b.scope_used.download_bytes}
                          limit={b.scope_limits.download_bytes}
                          usedText={formatBytes(b.scope_used.download_bytes)}
                          limitText={formatBytes(b.scope_limits.download_bytes)}
                        />
                        <QuotaProgressRow
                          label={t("上传")}
                          used={b.scope_used.upload_bytes}
                          limit={b.scope_limits.upload_bytes}
                          usedText={formatBytes(b.scope_used.upload_bytes)}
                          limitText={formatBytes(b.scope_limits.upload_bytes)}
                        />
                      </div>
                    </div>
                  ))}
                </div>
              </Card>
            )}
          </div>
        ) : null)}

      {/* Tab 3: Personal Space Defaults Editor + Saved Presets Manager */}
      {tab === "rules" &&
        (rulesLoading ? (
          <Skeleton kind="report" />
        ) : (
          <div className="space-y-5">
            {/* Section A: Personal Space Defaults Visual Editor */}
            {activeGroup ? (
              <AlertBanner
                tone="info"
                title={t("当前处于群共享空间")}
                actions={
                  canManageGroup ? (
                    <button
                      type="button"
                      onClick={() => navigateTo("admin")}
                      className="btn-primary rounded-lg px-3 py-1.5 text-xs font-semibold"
                    >
                      {t("前往群空间管理")}
                    </button>
                  ) : undefined
                }
              >
                {t(
                  "个人默认配置仅作用于个人空间，不会覆盖群空间默认配置。群默认测试项与群默认测速后端需由群管理员在群空间管理中配置。"
                )}
              </AlertBanner>
            ) : catalog ? (
              <Card
                title={
                  <span className="inline-flex items-center gap-2">
                    <Pin className="h-4 w-4 text-[var(--brand)]" />
                    {t("个人默认配置")}
                  </span>
                }
                subtitle={t(
                  "自定义个人默认测试项目与可选默认测速后端，在 Web、Mini App 与 Telegram 私聊中一致生效。"
                )}
                actions={
                  <div className="flex flex-wrap items-center gap-1.5">
                    <Badge
                      tone={defaultItemsDraft.length > 0 ? "brand" : "neutral"}
                    >
                      {defaultItemsDraft.length > 0
                        ? t("默认项 {0} 个", defaultItemsDraft.length)
                        : t("沿用系统默认项")}
                    </Badge>
                    <Badge
                      tone={
                        defaultBackendsDraft.length > 0 ? "brand" : "neutral"
                      }
                    >
                      {defaultBackendsDraft.length > 0
                        ? t("已固定 {0} 个后端", defaultBackendsDraft.length)
                        : t("每次手动选择后端")}
                    </Badge>
                  </div>
                }
              >
                <form onSubmit={savePersonalDefaults} className="space-y-5">
                  {/* Default Test Backends */}
                  <div className="space-y-2.5">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="inline-flex items-center gap-1.5 text-[13px] font-semibold text-[var(--ink)]">
                        <Server className="h-3.5 w-3.5 text-[var(--brand)]" />
                        {t("个人默认测速后端")}
                      </span>
                      <span className="text-xs tabular-nums text-[var(--muted)]">
                        {maxBackends > 1
                          ? t(
                              "已固定 {0} / 最多 {1} 个",
                              defaultBackendsDraft.length,
                              maxBackends
                            )
                          : defaultBackendsDraft.length > 0
                            ? t("已固定 1 个（单选）")
                            : t("未固定（推荐）")}
                      </span>
                    </div>
                    <p className="text-xs leading-relaxed text-[var(--muted)]">
                      {t(
                        "未固定时：仅 1 个在线测速后端自动选中；2 个及以上在线测速后端时每次手动点选，绝不静默代选。"
                      )}
                    </p>

                    <div className="flex flex-wrap gap-2">
                      <button
                        type="button"
                        aria-pressed={defaultBackendsDraft.length === 0}
                        onClick={() => setDefaultBackendsDraft([])}
                        className={`inline-flex items-center gap-1.5 rounded-xl border px-3 py-1.5 text-xs font-medium transition-all ${
                          defaultBackendsDraft.length === 0
                            ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)] ring-1 ring-inset ring-[var(--brand-line)]"
                            : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--brand-line)] hover:text-[var(--ink)]"
                        }`}
                      >
                        {defaultBackendsDraft.length === 0 && (
                          <Check className="h-3.5 w-3.5 text-[var(--brand)]" />
                        )}
                        {t("每次手动选择（不固定）")}
                      </button>

                      {catalog.backends.map((b) => {
                        const checked = defaultBackendsDraft.includes(b.id);
                        const offline = b.state === "offline";
                        const blocked = offline && !checked;
                        return (
                          <button
                            key={b.id}
                            type="button"
                            disabled={blocked}
                            aria-pressed={checked}
                            onClick={() => toggleDefaultBackend(b.id)}
                            title={
                              offline
                                ? t("该测速后端当前离线")
                                : b.name
                            }
                            className={`inline-flex items-center gap-2 rounded-xl border px-3 py-1.5 text-xs font-medium transition-all ${
                              blocked
                                ? "cursor-not-allowed border-[var(--line)] bg-[var(--surface-2)]/70 text-[var(--muted)] opacity-55"
                                : checked
                                  ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)] ring-1 ring-inset ring-[var(--brand-line)]"
                                  : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--brand-line)] hover:text-[var(--ink)]"
                            }`}
                          >
                            <span
                              aria-hidden="true"
                              className={`h-2 w-2 shrink-0 rounded-full ${
                                offline
                                  ? "bg-[var(--muted)]"
                                  : b.state === "degraded"
                                    ? "bg-[var(--warn)]"
                                    : "bg-[var(--ok)]"
                              }`}
                            />
                            <span className="max-w-[180px] truncate">
                              {b.name}
                            </span>
                            {offline && (
                              <span className="rounded bg-[var(--surface-3)] px-1 py-px text-[10px] text-[var(--muted)]">
                                {t("离线")}
                              </span>
                            )}
                            {checked && (
                              <Check className="h-3.5 w-3.5 shrink-0 text-[var(--brand)]" />
                            )}
                          </button>
                        );
                      })}
                    </div>

                    {offlinePinnedDefaults.length > 0 && (
                      <div className="flex items-center gap-2 rounded-lg border border-[var(--warn-line)] bg-[var(--warn-soft)]/70 px-3 py-2 text-xs text-[var(--ink)]">
                        <AlertCircle className="h-4 w-4 shrink-0 text-[var(--warn)]" />
                        <span>
                          {t(
                            "已固定的默认后端（{0}）当前离线；离线期间多后端模式下将退回手动选择。",
                            offlinePinnedDefaults.map((b) => b.name).join(", ")
                          )}
                        </span>
                      </div>
                    )}
                  </div>

                  {/* Default Test Items */}
                  <div className="space-y-3 border-t border-[var(--line)] pt-4">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div>
                        <span className="text-[13px] font-semibold text-[var(--ink)]">
                          {t("个人默认测试项目")}
                        </span>
                        <p className="mt-0.5 text-xs text-[var(--muted)]">
                          {defaultItemsDraft.length > 0
                            ? t("已自定义以下默认测试项目，进入工作台与 Telegram 私聊时自动预选。")
                            : t("当前未自定义默认测试项，将自动沿用系统内置「极速连通」默认项。")}
                        </p>
                      </div>
                      {defaultItemsDraft.length > 0 && (
                        <button
                          type="button"
                          onClick={() => setDefaultItemsDraft([])}
                          className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                        >
                          <RotateCcw className="h-3.5 w-3.5" />
                          {t("恢复系统默认")}
                        </button>
                      )}
                    </div>

                    {/* Quick Preset Fill Bar */}
                    {catalog.quick_presets.length > 0 && (
                      <div className="flex flex-wrap items-center gap-1.5">
                        <span className="text-xs text-[var(--muted)]">
                          {t("快速填入")}：
                        </span>
                        {catalog.quick_presets.map((preset) => (
                          <button
                            key={preset.id}
                            type="button"
                            title={preset.description}
                            onClick={() =>
                              setDefaultItemsDraft([...(preset.items || [])])
                            }
                            className="inline-flex items-center gap-1 rounded-lg border border-[var(--line-strong)] bg-[var(--surface)] px-2.5 py-1 text-xs font-medium text-[var(--ink-2)] transition-colors hover:border-[var(--brand-line)] hover:bg-[var(--brand-soft)]/50 hover:text-[var(--brand-ink)]"
                          >
                            {presetIcon(preset.id)}
                            <span>{preset.name}</span>
                            <span className="text-[10px] opacity-65 tabular-nums">
                              {(preset.items || []).length}
                            </span>
                          </button>
                        ))}
                      </div>
                    )}

                    {/* Selected Items Tags */}
                    {defaultItemsDraft.length > 0 && (
                      <div className="flex flex-wrap items-center gap-1.5">
                        {defaultItemsDraft.map((id) => {
                          const item = itemsById.get(id);
                          return (
                            <span
                              key={id}
                              className="inline-flex items-center gap-1 rounded-md border border-[var(--brand-line)] bg-[var(--brand-soft)]/60 px-2 py-0.5 text-xs font-medium text-[var(--brand-ink)]"
                            >
                              <span>{item?.label || id}</span>
                              <button
                                type="button"
                                aria-label={t("移除 {0}", item?.label || id)}
                                onClick={() =>
                                  setDefaultItemsDraft((prev) =>
                                    prev.filter((x) => x !== id)
                                  )
                                }
                                className="rounded p-0.5 hover:bg-[var(--brand-soft)]"
                              >
                                <X className="h-3 w-3" />
                              </button>
                            </span>
                          );
                        })}
                      </div>
                    )}

                    {/* Categorized Checklist */}
                    <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/30 p-3.5">
                      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
                        <span className="text-xs font-semibold text-[var(--ink)]">
                          {t("勾选默认测试项目")}
                        </span>
                        <SearchInput
                          size="sm"
                          value={defaultItemSearch}
                          onChange={setDefaultItemSearch}
                          placeholder={t("搜索检测项名称或 ID…")}
                          containerClassName="w-full sm:w-60"
                        />
                      </div>

                      <div className="space-y-3.5">
                        {groupedDefaultItems.map(([cat, list]) => {
                          const enabledList = list.filter((it) => it.enabled);
                          const pickedCount = list.filter((it) =>
                            defaultItemsDraft.includes(it.id)
                          ).length;
                          return (
                            <div key={cat}>
                              <div className="mb-1.5 flex flex-wrap items-center justify-between gap-2">
                                <span className="text-[11px] font-semibold uppercase tracking-wider text-[var(--muted)]">
                                  {t(CATEGORY_LABELS[cat] || cat)}{" "}
                                  <span className="font-normal tabular-nums">
                                    ({pickedCount}/{enabledList.length})
                                  </span>
                                </span>
                                <div className="flex items-center gap-2 text-[11px]">
                                  {enabledList.length > 0 &&
                                    pickedCount < enabledList.length && (
                                      <button
                                        type="button"
                                        onClick={() =>
                                          setDefaultItemsDraft((prev) => {
                                            const set = new Set(prev);
                                            for (const it of enabledList) {
                                              set.add(it.id);
                                            }
                                            return Array.from(set);
                                          })
                                        }
                                        className="font-medium text-[var(--brand-ink)] hover:underline"
                                      >
                                        {t("全选")}
                                      </button>
                                    )}
                                  {pickedCount > 0 && (
                                    <button
                                      type="button"
                                      onClick={() => {
                                        const drop = new Set(
                                          list.map((it) => it.id)
                                        );
                                        setDefaultItemsDraft((prev) =>
                                          prev.filter((id) => !drop.has(id))
                                        );
                                      }}
                                      className="font-medium text-[var(--muted)] hover:text-[var(--bad)]"
                                    >
                                      {t("清空")}
                                    </button>
                                  )}
                                </div>
                              </div>
                              <div className="flex flex-wrap gap-1.5">
                                {list.map((item) => {
                                  const checked = defaultItemsDraft.includes(
                                    item.id
                                  );
                                  return (
                                    <button
                                      key={item.id}
                                      type="button"
                                      aria-pressed={checked}
                                      disabled={!item.enabled && !checked}
                                      onClick={() => toggleDefaultItem(item)}
                                      title={
                                        item.enabled
                                          ? item.description || ""
                                          : item.reason || t("当前不可用")
                                      }
                                      className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-colors ${
                                        checked
                                          ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                          : item.enabled
                                            ? "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)]"
                                            : "cursor-not-allowed border-[var(--line)] bg-[var(--surface-2)] text-[var(--muted)] opacity-55"
                                      }`}
                                    >
                                      {checked && <Check className="h-3 w-3" />}
                                      <span>{item.label}</span>
                                    </button>
                                  );
                                })}
                              </div>
                            </div>
                          );
                        })}
                      </div>
                    </div>
                  </div>

                  {/* Save Footer */}
                  <div className="flex flex-wrap items-center justify-between gap-2 border-t border-[var(--line)] pt-4">
                    <span className="text-xs text-[var(--muted)]">
                      {defaultsDirty
                        ? t("有尚未保存的默认配置更改。")
                        : t("默认配置已与服务端同步。")}
                    </span>
                    <div className="flex items-center gap-2">
                      {defaultsDirty && (
                        <button
                          type="button"
                          onClick={() => {
                            setDefaultItemsDraft([...savedDefaultItems]);
                            setDefaultBackendsDraft([...savedDefaultBackends]);
                          }}
                          className="btn-secondary rounded-lg px-3 py-1.5 text-xs font-medium"
                        >
                          {t("放弃更改")}
                        </button>
                      )}
                      <button
                        type="submit"
                        disabled={savingDefaults || !defaultsDirty}
                        className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
                      >
                        {savingDefaults ? (
                          <Loader2 className="h-3.5 w-3.5 animate-spin" />
                        ) : (
                          <Save className="h-3.5 w-3.5" />
                        )}
                        {t("保存个人默认配置")}
                      </button>
                    </div>
                  </div>
                </form>
              </Card>
            ) : catalogError ? (
              <AlertBanner tone="warn">{catalogError}</AlertBanner>
            ) : null}

            {/* Section B: Saved Presets (Full View / Create / Edit / Delete) */}
            <Card
              title={
                <span className="inline-flex items-center gap-2">
                  <Bookmark className="h-4 w-4 text-[var(--brand)]" />
                  {t("常用预设")}
                </span>
              }
              subtitle={
                activeGroup
                  ? t("管理当前群空间的常用测试预设，可在测速工作台一键套用。")
                  : t(
                      "保存常用的检测项、节点筛选与执行参数组合，随时查看、编辑或在工作台一键复用。"
                    )
              }
              actions={
                canEditRules && catalog ? (
                  <button
                    type="button"
                    onClick={openCreatePreset}
                    className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-3.5 py-2 text-xs font-semibold"
                  >
                    <Plus className="h-3.5 w-3.5" />
                    {t("新建预设")}
                  </button>
                ) : undefined
              }
              noPadding
            >
              {rules.length === 0 ? (
                <div className="p-6">
                  <EmptyState
                    icon={<Bookmark className="h-5 w-5" />}
                    title={t("暂无常用预设")}
                    description={t(
                      "点击「新建预设」直接创建，或在测速工作台调整参数后一键保存为常用预设。"
                    )}
                    action={
                      <div className="flex flex-wrap items-center justify-center gap-2">
                        {canEditRules && catalog && (
                          <button
                            type="button"
                            onClick={openCreatePreset}
                            className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
                          >
                            <Plus className="h-3.5 w-3.5" />
                            {t("新建预设")}
                          </button>
                        )}
                        <a
                          href="#home"
                          className="btn-secondary rounded-lg px-4 py-2 text-xs font-medium"
                        >
                          {t("前往测速工作台")}
                        </a>
                      </div>
                    }
                  />
                </div>
              ) : (
                <PagedList
                  items={rules}
                  pageSize={25}
                  nameOf={(rule) => rule.name}
                  searchClassName="border-b border-[var(--line)] bg-[var(--surface-2)]/35 px-4 py-2.5 sm:px-5"
                >
                  {(page) => (
                    <div className="divide-y divide-[var(--line)]">
                      {page.map((r) => {
                        const expanded = expandedRuleId === r.id;
                        const ruleItems = r.items || [];
                        const ruleBackends = r.backends || [];
                        const filterOn = hasRuleFilter(r.filter);
                        const paramsOn = hasRuleParams(r);

                        return (
                          <div
                            key={r.id}
                            className="px-4 py-3.5 transition-colors hover:bg-[var(--surface-2)]/35 sm:px-5"
                          >
                            <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
                              <div className="min-w-0 flex-1 space-y-1.5">
                                <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                                  <span className="break-words text-sm font-semibold text-[var(--ink)]">
                                    {r.name}
                                  </span>
                                  {r.is_default && (
                                    <Badge tone="brand">{t("默认")}</Badge>
                                  )}
                                  <Badge tone="neutral">
                                    {t("{0} 项检测", ruleItems.length)}
                                  </Badge>
                                  {ruleBackends.length > 0 && (
                                    <Badge tone="info">
                                      {ruleBackends
                                        .map(
                                          (id) =>
                                            backendsById.get(id)?.name || id
                                        )
                                        .join(", ")}
                                    </Badge>
                                  )}
                                  {filterOn && (
                                    <Badge tone="neutral">{t("含节点筛选")}</Badge>
                                  )}
                                  {paramsOn && (
                                    <Badge tone="neutral">{t("含参数覆盖")}</Badge>
                                  )}
                                </div>

                                {r.description && (
                                  <p className="break-words text-xs text-[var(--ink-2)]">
                                    {r.description}
                                  </p>
                                )}

                                <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-[var(--muted)]">
                                  {ruleItems.slice(0, 5).map((id) => (
                                    <span
                                      key={id}
                                      className="rounded border border-[var(--line)] bg-[var(--surface-2)]/70 px-1.5 py-0.5 text-[var(--ink-2)]"
                                    >
                                      {itemsById.get(id)?.label || id}
                                    </span>
                                  ))}
                                  {ruleItems.length > 5 && (
                                    <span className="tabular-nums">
                                      +{ruleItems.length - 5}
                                    </span>
                                  )}
                                  <span className="ml-auto tabular-nums">
                                    {formatDateTime(r.updated_at)}
                                  </span>
                                </div>
                              </div>

                              <div className="flex flex-wrap items-center gap-1.5 sm:shrink-0">
                                <button
                                  type="button"
                                  aria-expanded={expanded}
                                  onClick={() =>
                                    setExpandedRuleId(expanded ? "" : r.id)
                                  }
                                  className="btn-ghost inline-flex items-center gap-1 whitespace-nowrap rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                                >
                                  <Eye className="h-3.5 w-3.5" />
                                  {expanded ? t("收起") : t("详情")}
                                </button>
                                <button
                                  type="button"
                                  onClick={() =>
                                    navigateTo(
                                      `rule/${encodeURIComponent(r.id)}`
                                    )
                                  }
                                  className="btn-secondary inline-flex items-center gap-1 whitespace-nowrap rounded-lg px-3 py-1.5 text-xs font-medium"
                                >
                                  <Play className="h-3.5 w-3.5" />
                                  {t("使用预设")}
                                </button>
                                {canEditRules && (
                                  <>
                                    <button
                                      type="button"
                                      onClick={() => openEditPreset(r)}
                                      className="btn-secondary inline-flex items-center gap-1 whitespace-nowrap rounded-lg px-2.5 py-1.5 text-xs font-medium"
                                    >
                                      <Edit3 className="h-3.5 w-3.5" />
                                      {t("编辑")}
                                    </button>
                                    <button
                                      type="button"
                                      onClick={() => deleteRule(r)}
                                      className="btn-ghost rounded-lg p-1.5 text-[var(--muted)] hover:text-[var(--bad)]"
                                      aria-label={t("删除")}
                                    >
                                      <Trash2 className="h-4 w-4" />
                                    </button>
                                  </>
                                )}
                              </div>
                            </div>

                            {expanded && (
                              <div className="mt-3 grid grid-cols-1 gap-3 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/35 p-3.5 text-xs sm:grid-cols-2 lg:grid-cols-3">
                                <div className="space-y-1">
                                  <div className="text-[11px] font-semibold text-[var(--muted)]">
                                    {t("全部检测项")} ({ruleItems.length})
                                  </div>
                                  <div className="flex flex-wrap gap-1">
                                    {ruleItems.length > 0 ? (
                                      ruleItems.map((id) => (
                                        <span
                                          key={id}
                                          className="rounded border border-[var(--line)] bg-[var(--surface)] px-1.5 py-0.5 text-[11px] text-[var(--ink-2)]"
                                        >
                                          {itemsById.get(id)?.label || id}
                                        </span>
                                      ))
                                    ) : (
                                      <span className="text-[var(--muted)]">
                                        —
                                      </span>
                                    )}
                                  </div>
                                </div>

                                <div className="space-y-1">
                                  <div className="text-[11px] font-semibold text-[var(--muted)]">
                                    {t("测速后端与排序")}
                                  </div>
                                  <div className="space-y-0.5 text-[var(--ink-2)]">
                                    <div>
                                      {t("后端")}：
                                      {ruleBackends.length > 0
                                        ? ruleBackends
                                            .map(
                                              (id) =>
                                                backendsById.get(id)?.name || id
                                            )
                                            .join(", ")
                                        : t("跟随空间默认 / 手动选择")}
                                    </div>
                                    <div>
                                      {t("排序")}：
                                      {sortLabel(r.sort_by || r.params?.sort_by)}
                                    </div>
                                  </div>
                                </div>

                                <div className="space-y-1">
                                  <div className="text-[11px] font-semibold text-[var(--muted)]">
                                    {t("筛选与执行参数")}
                                  </div>
                                  <div className="space-y-0.5 text-[var(--ink-2)] tabular-nums">
                                    {filterOn ? (
                                      <>
                                        {r.filter?.include?.length ? (
                                          <div>
                                            {t("包含")}：
                                            {r.filter.include.join(", ")}
                                          </div>
                                        ) : null}
                                        {r.filter?.exclude?.length ? (
                                          <div>
                                            {t("排除")}：
                                            {r.filter.exclude.join(", ")}
                                          </div>
                                        ) : null}
                                        {r.filter?.include_regex ? (
                                          <div className="font-mono">
                                            /{r.filter.include_regex}/
                                          </div>
                                        ) : null}
                                        {r.filter?.exclude_regex ? (
                                          <div className="font-mono">
                                            !/{r.filter.exclude_regex}/
                                          </div>
                                        ) : null}
                                        {r.filter?.protocols?.length ? (
                                          <div>
                                            {t("协议")}：
                                            {r.filter.protocols.join(", ")}
                                          </div>
                                        ) : null}
                                      </>
                                    ) : null}
                                    {paramsOn ? (
                                      <div className="flex flex-wrap gap-x-2 gap-y-0.5">
                                        {r.params?.download_seconds ? (
                                          <span>
                                            {t(
                                              "下载 {0}s",
                                              r.params.download_seconds
                                            )}
                                          </span>
                                        ) : null}
                                        {r.params?.upload_seconds ? (
                                          <span>
                                            {t(
                                              "上传 {0}s",
                                              r.params.upload_seconds
                                            )}
                                          </span>
                                        ) : null}
                                        {r.params?.download_threads ? (
                                          <span>
                                            {t(
                                              "下载 {0} 线程",
                                              r.params.download_threads
                                            )}
                                          </span>
                                        ) : null}
                                        {r.params?.upload_threads ? (
                                          <span>
                                            {t(
                                              "上传 {0} 线程",
                                              r.params.upload_threads
                                            )}
                                          </span>
                                        ) : null}
                                        {r.params?.concurrency ? (
                                          <span>
                                            {t("并发 {0}", r.params.concurrency)}
                                          </span>
                                        ) : null}
                                        {r.per_node_limit?.download_bytes ? (
                                          <span>
                                            {t("单节点下载上限")}{" "}
                                            {formatBytes(
                                              r.per_node_limit.download_bytes
                                            )}
                                          </span>
                                        ) : null}
                                        {r.per_node_limit?.upload_bytes ? (
                                          <span>
                                            {t("单节点上传上限")}{" "}
                                            {formatBytes(
                                              r.per_node_limit.upload_bytes
                                            )}
                                          </span>
                                        ) : null}
                                      </div>
                                    ) : null}
                                    {!filterOn && !paramsOn && (
                                      <span className="text-[var(--muted)]">
                                        {t("无额外筛选或参数覆盖")}
                                      </span>
                                    )}
                                  </div>
                                </div>
                              </div>
                            )}
                          </div>
                        );
                      })}
                    </div>
                  )}
                </PagedList>
              )}
            </Card>
          </div>
        ))}

      {/* Create / Edit Saved Preset Modal */}
      <Modal
        open={presetModalOpen}
        onClose={() => setPresetModalOpen(false)}
        title={presetForm.id ? t("编辑常用预设") : t("新建常用预设")}
        subtitle={t("配置预设名称、检测项、测速后端及高级筛选参数。")}
        size="xl"
        footer={
          <>
            <button
              type="button"
              onClick={() => setPresetModalOpen(false)}
              className="btn-secondary rounded-xl px-4 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="preset-editor-form"
              disabled={
                savingPreset ||
                !presetForm.name.trim() ||
                presetForm.items.length === 0 ||
                presetForm.backends.length === 0 ||
                Boolean(presetIncludeRegexErr) ||
                Boolean(presetExcludeRegexErr)
              }
              className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
            >
              {savingPreset && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {presetForm.id ? t("保存修改") : t("创建预设")}
            </button>
          </>
        }
      >
        <form
          id="preset-editor-form"
          onSubmit={savePreset}
          className="space-y-4"
        >
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("预设名称")}</span>
              <input
                type="text"
                required
                value={presetForm.name}
                onChange={(e) =>
                  setPresetForm((p) => ({ ...p, name: e.target.value }))
                }
                placeholder={t("例如：香港解锁速测")}
                className="field-input"
              />
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("说明（可选）")}</span>
              <input
                type="text"
                value={presetForm.description}
                onChange={(e) =>
                  setPresetForm((p) => ({ ...p, description: e.target.value }))
                }
                placeholder={t("简短用途备注")}
                className="field-input"
              />
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("默认排序")}</span>
              <Select
                ariaLabel={t("默认排序")}
                value={presetForm.sort_by}
                onChange={(v) => setPresetForm((p) => ({ ...p, sort_by: v }))}
                options={SORT_OPTIONS.map((o) => ({
                  value: o.value,
                  label: t(o.label),
                }))}
              />
            </label>
          </div>

          {/* Preset Test Items */}
          <div className="space-y-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-semibold text-[var(--ink)]">
                {t("测试项目")} ({presetForm.items.length})
              </span>
              {catalog && catalog.quick_presets.length > 0 && (
                <div className="flex flex-wrap items-center gap-1">
                  {catalog.quick_presets.map((qp) => (
                    <button
                      key={qp.id}
                      type="button"
                      onClick={() =>
                        setPresetForm((p) => ({
                          ...p,
                          items: [...(qp.items || [])],
                        }))
                      }
                      className="rounded-md border border-[var(--line)] bg-[var(--surface-2)]/60 px-2 py-0.5 text-[11px] font-medium text-[var(--ink-2)] hover:border-[var(--brand-line)] hover:text-[var(--brand-ink)]"
                    >
                      {qp.name}
                    </button>
                  ))}
                </div>
              )}
            </div>

            {catalog ? (
              <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/30 p-3">
                <div className="mb-2.5">
                  <SearchInput
                    size="sm"
                    value={presetItemSearch}
                    onChange={setPresetItemSearch}
                    placeholder={t("搜索检测项名称或 ID…")}
                  />
                </div>
                <div className="max-h-56 space-y-3 overflow-y-auto pr-1">
                  {groupedPresetItems.map(([cat, list]) => (
                    <div key={cat}>
                      <div className="mb-1 text-[11px] font-semibold text-[var(--muted)]">
                        {t(CATEGORY_LABELS[cat] || cat)}
                      </div>
                      <div className="flex flex-wrap gap-1.5">
                        {list.map((item) => {
                          const checked = presetForm.items.includes(item.id);
                          return (
                            <button
                              key={item.id}
                              type="button"
                              aria-pressed={checked}
                              disabled={!item.enabled && !checked}
                              onClick={() => togglePresetItem(item)}
                              className={`inline-flex items-center gap-1 rounded-lg border px-2 py-1 text-xs font-medium transition-colors ${
                                checked
                                  ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                  : item.enabled
                                    ? "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)]"
                                    : "cursor-not-allowed border-[var(--line)] bg-[var(--surface-2)] text-[var(--muted)] opacity-55"
                              }`}
                            >
                              {checked && <Check className="h-3 w-3" />}
                              <span>{item.label}</span>
                            </button>
                          );
                        })}
                      </div>
                    </div>
                  ))}
                </div>
              </div>
            ) : (
              <p className="text-xs text-[var(--muted)]">
                {t("已选 {0} 项检测", presetForm.items.length)}
              </p>
            )}
          </div>

          {/* Preset Required Backends */}
          {catalog && catalog.backends.length > 0 && (
            <div className="space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-xs font-semibold text-[var(--ink)]">
                  {t("测速后端")} *
                </span>
                <span className="text-[11px] tabular-nums text-[var(--muted)]">
                  {maxBackends > 1
                    ? t("已选 {0} / 最多 {1} 个", presetForm.backends.length, maxBackends)
                    : presetForm.backends.length > 0
                      ? t("已选 1 个（单选）")
                      : t("请至少选择 1 个在线测速后端")}
                </span>
              </div>
              {presetForm.backends.length === 0 && (
                <div className="flex items-center gap-1.5 rounded-lg border border-[var(--warn-line)] bg-[var(--warn-soft)]/60 px-2.5 py-1.5 text-xs text-[var(--ink)]">
                  <AlertCircle className="h-3.5 w-3.5 shrink-0 text-[var(--warn)]" />
                  <span>{t("请先选择至少 1 个在线测速后端。")}</span>
                </div>
              )}
              <div className="flex flex-wrap gap-1.5">
                {catalog.backends.map((b) => {
                  const checked = presetForm.backends.includes(b.id);
                  const offline = b.state === "offline";
                  return (
                    <button
                      key={b.id}
                      type="button"
                      disabled={offline && !checked}
                      aria-pressed={checked}
                      onClick={() => togglePresetBackend(b.id)}
                      className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors ${
                        offline && !checked
                          ? "cursor-not-allowed border-[var(--line)] bg-[var(--surface-2)] text-[var(--muted)] opacity-55"
                          : checked
                            ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                            : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--brand-line)]"
                      }`}
                    >
                      <span
                        className={`h-2 w-2 rounded-full ${
                          offline ? "bg-[var(--muted)]" : "bg-[var(--ok)]"
                        }`}
                      />
                      <span>{b.name}</span>
                      {offline && (
                        <span className="text-[10px] text-[var(--muted)]">
                          ({t("离线")})
                        </span>
                      )}
                      {checked && <Check className="h-3 w-3" />}
                    </button>
                  );
                })}
              </div>
            </div>
          )}

          {/* Collapsible Filter & Params */}
          <div className="overflow-hidden rounded-xl border border-[var(--line)]">
            <button
              type="button"
              onClick={() => setPresetAdvOpen((v) => !v)}
              className="flex w-full items-center justify-between px-3.5 py-2.5 text-left text-xs font-semibold text-[var(--ink)] hover:bg-[var(--surface-2)]/40"
            >
              <span>{t("节点筛选与执行参数（可选）")}</span>
              {presetAdvOpen ? (
                <ChevronUp className="h-4 w-4 text-[var(--muted)]" />
              ) : (
                <ChevronDown className="h-4 w-4 text-[var(--muted)]" />
              )}
            </button>

            {presetAdvOpen && (
              <div className="space-y-3.5 border-t border-[var(--line)] p-3.5">
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("仅保留名称包含（逗号分隔）")}</span>
                    <input
                      type="text"
                      value={presetForm.includeText}
                      onChange={(e) =>
                        setPresetForm((p) => ({
                          ...p,
                          includeText: e.target.value,
                        }))
                      }
                      placeholder={t("例如：香港, 新加坡, IPLC")}
                      className="field-input"
                    />
                  </label>
                  <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("排除名称包含（逗号分隔）")}</span>
                    <input
                      type="text"
                      value={presetForm.excludeText}
                      onChange={(e) =>
                        setPresetForm((p) => ({
                          ...p,
                          excludeText: e.target.value,
                        }))
                      }
                      placeholder={t("例如：过期, 剩余流量, 官网")}
                      className="field-input"
                    />
                  </label>
                  <div className="space-y-1">
                    <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
                      <span>{t("包含正则（可选）")}</span>
                      <input
                        type="text"
                        value={presetForm.includeRegex}
                        onChange={(e) =>
                          setPresetForm((p) => ({
                            ...p,
                            includeRegex: e.target.value,
                          }))
                        }
                        className="field-input font-mono text-xs"
                      />
                    </label>
                    {presetIncludeRegexErr && (
                      <p className="text-[11px] text-[var(--bad)]">
                        {presetIncludeRegexErr}
                      </p>
                    )}
                  </div>
                  <div className="space-y-1">
                    <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
                      <span>{t("排除正则（可选）")}</span>
                      <input
                        type="text"
                        value={presetForm.excludeRegex}
                        onChange={(e) =>
                          setPresetForm((p) => ({
                            ...p,
                            excludeRegex: e.target.value,
                          }))
                        }
                        className="field-input font-mono text-xs"
                      />
                    </label>
                    {presetExcludeRegexErr && (
                      <p className="text-[11px] text-[var(--bad)]">
                        {presetExcludeRegexErr}
                      </p>
                    )}
                  </div>
                </div>

                <div className="space-y-1.5">
                  <span className="text-xs font-medium text-[var(--ink-2)]">
                    {t("限定代理协议（留空表示不限）")}
                  </span>
                  <div className="flex flex-wrap gap-1.5">
                    {PROTOCOL_OPTIONS.map((proto) => {
                      const active = presetForm.protocols.includes(proto);
                      return (
                        <button
                          key={proto}
                          type="button"
                          aria-pressed={active}
                          onClick={() =>
                            setPresetForm((p) => ({
                              ...p,
                              protocols: active
                                ? p.protocols.filter((x) => x !== proto)
                                : [...p.protocols, proto],
                            }))
                          }
                          className={`rounded-md border px-2 py-0.5 font-mono text-[11px] font-medium transition-colors ${
                            active
                              ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                              : "border-[var(--line)] bg-[var(--surface)] text-[var(--muted)] hover:text-[var(--ink)]"
                          }`}
                        >
                          {proto}
                        </button>
                      );
                    })}
                  </div>
                </div>

                <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-3 lg:grid-cols-5">
                  <label className="space-y-1 text-[11px] font-medium text-[var(--ink-2)]">
                    <span>{t("下载时长（秒）")}</span>
                    <input
                      type="number"
                      min={0}
                      max={600}
                      value={presetForm.downloadSec}
                      onChange={(e) =>
                        setPresetForm((p) => ({
                          ...p,
                          downloadSec: e.target.value,
                        }))
                      }
                      placeholder={t("默认")}
                      className="field-input py-1.5 text-xs tabular-nums"
                    />
                  </label>
                  <label className="space-y-1 text-[11px] font-medium text-[var(--ink-2)]">
                    <span>{t("上传时长（秒）")}</span>
                    <input
                      type="number"
                      min={0}
                      max={600}
                      value={presetForm.uploadSec}
                      onChange={(e) =>
                        setPresetForm((p) => ({
                          ...p,
                          uploadSec: e.target.value,
                        }))
                      }
                      placeholder={t("默认")}
                      className="field-input py-1.5 text-xs tabular-nums"
                    />
                  </label>
                  <label className="space-y-1 text-[11px] font-medium text-[var(--ink-2)]">
                    <span>{t("下载线程")}</span>
                    <input
                      type="number"
                      min={0}
                      max={32}
                      value={presetForm.downloadThreads}
                      onChange={(e) =>
                        setPresetForm((p) => ({
                          ...p,
                          downloadThreads: e.target.value,
                        }))
                      }
                      placeholder={t("默认")}
                      className="field-input py-1.5 text-xs tabular-nums"
                    />
                  </label>
                  <label className="space-y-1 text-[11px] font-medium text-[var(--ink-2)]">
                    <span>{t("上传线程")}</span>
                    <input
                      type="number"
                      min={0}
                      max={32}
                      value={presetForm.uploadThreads}
                      onChange={(e) =>
                        setPresetForm((p) => ({
                          ...p,
                          uploadThreads: e.target.value,
                        }))
                      }
                      placeholder={t("默认")}
                      className="field-input py-1.5 text-xs tabular-nums"
                    />
                  </label>
                  <label className="space-y-1 text-[11px] font-medium text-[var(--ink-2)]">
                    <span>{t("节点并发数")}</span>
                    <input
                      type="number"
                      min={0}
                      max={128}
                      value={presetForm.concurrency}
                      onChange={(e) =>
                        setPresetForm((p) => ({
                          ...p,
                          concurrency: e.target.value,
                        }))
                      }
                      placeholder={t("默认")}
                      className="field-input py-1.5 text-xs tabular-nums"
                    />
                  </label>
                  <label className="space-y-1 text-[11px] font-medium text-[var(--ink-2)]">
                    <span>{t("单项超时（秒）")}</span>
                    <input
                      type="number"
                      min={0}
                      max={300}
                      value={presetForm.singleTimeout}
                      onChange={(e) =>
                        setPresetForm((p) => ({
                          ...p,
                          singleTimeout: e.target.value,
                        }))
                      }
                      placeholder={t("默认")}
                      className="field-input py-1.5 text-xs tabular-nums"
                    />
                  </label>
                  <label className="space-y-1 text-[11px] font-medium text-[var(--ink-2)]">
                    <span>{t("脚本超时（秒）")}</span>
                    <input
                      type="number"
                      min={0}
                      max={300}
                      value={presetForm.scriptTimeout}
                      onChange={(e) =>
                        setPresetForm((p) => ({
                          ...p,
                          scriptTimeout: e.target.value,
                        }))
                      }
                      placeholder={t("默认")}
                      className="field-input py-1.5 text-xs tabular-nums"
                    />
                  </label>
                  <label className="space-y-1 text-[11px] font-medium text-[var(--ink-2)]">
                    <span>{t("单节点下载上限 (MiB)")}</span>
                    <input
                      type="number"
                      min={0}
                      value={presetForm.perNodeDlMiB}
                      onChange={(e) =>
                        setPresetForm((p) => ({
                          ...p,
                          perNodeDlMiB: e.target.value,
                        }))
                      }
                      placeholder={t("不限")}
                      className="field-input py-1.5 text-xs tabular-nums"
                    />
                  </label>
                  <label className="space-y-1 text-[11px] font-medium text-[var(--ink-2)]">
                    <span>{t("单节点上传上限 (MiB)")}</span>
                    <input
                      type="number"
                      min={0}
                      value={presetForm.perNodeUlMiB}
                      onChange={(e) =>
                        setPresetForm((p) => ({
                          ...p,
                          perNodeUlMiB: e.target.value,
                        }))
                      }
                      placeholder={t("不限")}
                      className="field-input py-1.5 text-xs tabular-nums"
                    />
                  </label>
                </div>
              </div>
            )}
          </div>

          <Toggle
            checked={presetForm.is_default}
            onChange={(v) => setPresetForm((p) => ({ ...p, is_default: v }))}
            label={t("标记为默认预设")}
            description={t("空间未自定义默认测试项时作为默认回落使用。")}
          />
        </form>
      </Modal>

      {/* Edit Backend Quota Modal */}
      <Modal
        open={Boolean(quotaModal)}
        onClose={() => setQuotaModal(null)}
        title={t("保存后端额度")}
        subtitle={quotaModal?.name}
        size="md"
        footer={
          <>
            <button
              type="button"
              onClick={() => setQuotaModal(null)}
              className="btn-secondary rounded-lg px-4 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="quota-edit-form"
              disabled={savingQuota}
              className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
            >
              {savingQuota && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {t("保存后端额度")}
            </button>
          </>
        }
      >
        <form id="quota-edit-form" onSubmit={saveBackendQuota}>
          <LimitsEditor
            value={quotaDraft}
            onChange={setQuotaDraft}
            ceiling={quotaModal?.total_limits}
          />
        </form>
      </Modal>
    </div>
  );
}
