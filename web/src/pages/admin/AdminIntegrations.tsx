import React, { useEffect, useMemo, useState } from "react";
import {
  AlertTriangle,
  ChevronDown,
  ChevronUp,
  Copy,
  Globe,
  Layers,
  Loader2,
  Play,
  Plus,
  Radio,
  Send,
  Trash2,
  Wifi,
  WifiOff,
} from "lucide-react";
import { t } from "@/i18n";
import { useToast } from "@/context/ToastContext";
import { apiPost, apiPut } from "@/lib/api";
import { copyText, formatDateTime } from "@/lib/format";
import {
  AlertBanner,
  Badge,
  Card,
  SegmentedControl,
  Select,
  Toggle,
} from "@/components/ui";
import type {
  AdminBackendDetail,
  CompatReverseClientStatus,
  CompatReverseTarget,
  CompatSettings,
  SubStoreSettings,
  SystemSettingsView,
  TelegramSettings,
} from "@/types/api";

function cloneReverseTargetsForEdit(
  list?: CompatReverseTarget[]
): CompatReverseTarget[] {
  return (list || []).map((item) => ({
    ...item,
    token: "",
    clear_token: false,
    build_token: "",
    clear_build_token: false,
    ca_pem: "",
    clear_ca: false,
  }));
}

type IntegrationTab = "all" | "telegram" | "substore" | "compat";

export function AdminIntegrations({
  subTab = "",
  settings,
  backends,
  onReload,
  onSubTabChange,
}: {
  subTab?: string;
  settings: SystemSettingsView;
  backends: AdminBackendDetail[];
  onReload: () => Promise<void>;
  onSubTabChange?: (nextSub: string) => void;
}) {
  const { toast } = useToast();

  const activeTab: IntegrationTab =
    subTab === "all"
      ? "all"
      : subTab === "substore"
        ? "substore"
        : subTab === "compat"
          ? "compat"
          : "telegram";

  // Telegram Bot state
  const [tg, setTg] = useState<TelegramSettings>({
    ...settings.telegram,
    token: "",
    clear_token: false,
  });
  const [tgAdv, setTgAdv] = useState(false);
  const [tgSaving, setTgSaving] = useState(false);
  const [tgSaveError, setTgSaveError] = useState("");

  // Sub-Store state
  const [sub, setSub] = useState<SubStoreSettings>({ ...settings.substore });
  const [subAdv, setSubAdv] = useState(false);
  const [subSaving, setSubSaving] = useState(false);
  const [subTesting, setSubTesting] = useState(false);
  const [subSaveError, setSubSaveError] = useState("");

  // Koipy Compat Server + Outbound Reverse msr-v1 state
  const [compat, setCompat] = useState<CompatSettings>({
    ...settings.compat,
    token: "",
    clear_token: false,
    build_token: "",
    clear_build_token: false,
    reverse_targets: cloneReverseTargetsForEdit(settings.compat?.reverse_targets),
  });
  const [compatAdv, setCompatAdv] = useState(false);
  const [expandedReverseId, setExpandedReverseId] = useState<string>("");
  const [compatSaving, setCompatSaving] = useState(false);
  const [compatSaveError, setCompatSaveError] = useState("");

  const reverseStatusById = useMemo(() => {
    const map = new Map<string, CompatReverseClientStatus>();
    for (const st of settings.runtime?.compat_reverse || []) {
      map.set(st.id, st);
    }
    return map;
  }, [settings.runtime?.compat_reverse]);

  const reverseSummary = useMemo(() => {
    const list = settings.runtime?.compat_reverse || [];
    const connected = list.filter((s) => s.connected).length;
    return { total: list.length, connected };
  }, [settings.runtime?.compat_reverse]);

  const tgBase = useMemo<TelegramSettings>(
    () => ({ ...settings.telegram, token: "", clear_token: false }),
    [settings.telegram]
  );
  const subBase = useMemo<SubStoreSettings>(
    () => ({ ...settings.substore }),
    [settings.substore]
  );
  const compatBase = useMemo<CompatSettings>(
    () => ({
      ...settings.compat,
      token: "",
      clear_token: false,
      build_token: "",
      clear_build_token: false,
      reverse_targets: cloneReverseTargetsForEdit(
        settings.compat?.reverse_targets
      ),
    }),
    [settings.compat]
  );

  useEffect(() => {
    setTg(tgBase);
    setTgSaveError("");
    setSub(subBase);
    setSubSaveError("");
    setCompat(compatBase);
    setCompatSaveError("");
  }, [tgBase, subBase, compatBase]);

  const tgDirty = useMemo(
    () => JSON.stringify(tg) !== JSON.stringify(tgBase),
    [tg, tgBase]
  );
  const subDirty = useMemo(
    () => JSON.stringify(sub) !== JSON.stringify(subBase),
    [sub, subBase]
  );
  const compatDirty = useMemo(
    () => JSON.stringify(compat) !== JSON.stringify(compatBase),
    [compat, compatBase]
  );

  const tgFieldErrors = useMemo(() => {
    const errs: Record<string, string> = {};
    if (
      (tg.base_url || "").trim() &&
      !/^https?:\/\//i.test((tg.base_url || "").trim())
    ) {
      errs.base_url = t("URL 需以 http:// 或 https:// 开头。");
    }
    if (
      (tg.file_base_url || "").trim() &&
      !/^https?:\/\//i.test((tg.file_base_url || "").trim())
    ) {
      errs.file_base_url = t("URL 需以 http:// 或 https:// 开头。");
    }
    return errs;
  }, [tg.base_url, tg.file_base_url]);

  const subFieldErrors = useMemo(() => {
    const errs: Record<string, string> = {};
    if (
      (sub.base_url || "").trim() &&
      !/^https?:\/\//i.test((sub.base_url || "").trim())
    ) {
      errs.base_url = t("URL 需以 http:// 或 https:// 开头。");
    }
    const timeout = Number(sub.timeout_seconds ?? 30);
    if (!Number.isFinite(timeout) || timeout < 5 || timeout > 120) {
      errs.timeout_seconds = t("请输入 {0}–{1} 之间的整数", 5, 120);
    }
    return errs;
  }, [sub.base_url, sub.timeout_seconds]);

  const compatReverseErrors = useMemo(() => {
    const errs: Record<number, string> = {};
    (compat.reverse_targets || []).forEach((target, idx) => {
      if (!target.id.trim()) {
        errs[idx] = t("请填写目标 ID。");
      } else if (!target.url.trim()) {
        errs[idx] = t("请填写回连 WebSocket 地址。");
      } else if (!/^wss?:\/\//i.test(target.url.trim())) {
        errs[idx] = t("回连地址需以 ws:// 或 wss:// 开头。");
      } else if (
        target.enabled &&
        !target.has_token &&
        !(target.token || "").trim()
      ) {
        errs[idx] = t("请填写连接 Token。");
      }
    });
    return errs;
  }, [compat.reverse_targets]);

  function addReverseTarget() {
    const existingIds = new Set(
      (compat.reverse_targets || []).map((x) => x.id.trim())
    );
    let idx = (compat.reverse_targets || []).length + 1;
    while (existingIds.has(`reverse-${idx}`)) idx++;
    const newId = `reverse-${idx}`;
    const next: CompatReverseTarget = {
      id: newId,
      url: "",
      token: "",
      clear_token: false,
      build_token: "",
      clear_build_token: false,
      skip_cert_verify: false,
      ca_pem: "",
      clear_ca: false,
      upload_enabled: false,
      max_concurrent_nodes: 0,
      pool_size: 1,
      backend_id: "",
      version: "",
      enabled: true,
    };
    setCompat((p) => ({
      ...p,
      reverse_targets: [...(p.reverse_targets || []), next],
    }));
    setExpandedReverseId(newId);
  }

  function updateReverseTarget(
    index: number,
    patch: Partial<CompatReverseTarget>
  ) {
    setCompat((p) => ({
      ...p,
      reverse_targets: (p.reverse_targets || []).map((item, i) =>
        i === index ? { ...item, ...patch } : item
      ),
    }));
  }

  function removeReverseTarget(index: number) {
    setCompat((p) => ({
      ...p,
      reverse_targets: (p.reverse_targets || []).filter((_, i) => i !== index),
    }));
  }

  async function saveTelegram(e: React.FormEvent) {
    e.preventDefault();
    setTgSaveError("");
    if (Object.keys(tgFieldErrors).length > 0) {
      const msg = Object.values(tgFieldErrors)[0];
      setTgSaveError(msg);
      toast(msg, "error");
      return;
    }
    setTgSaving(true);
    try {
      await apiPut("/v1/admin/settings/telegram", {
        ...tg,
        token: tg.clear_token ? "" : tg.token || "",
        clear_token: Boolean(tg.clear_token),
      });
      toast(t("Telegram 机器人配置已保存并热生效。"), "ok");
      await onReload();
    } catch (err) {
      const msg =
        err instanceof Error ? err.message : t("保存 Telegram 配置失败");
      setTgSaveError(msg);
      toast(msg, "error");
    } finally {
      setTgSaving(false);
    }
  }

  async function saveSubStore(e: React.FormEvent) {
    e.preventDefault();
    setSubSaveError("");
    if (Object.keys(subFieldErrors).length > 0) {
      const msg = Object.values(subFieldErrors)[0];
      setSubSaveError(msg);
      toast(msg, "error");
      return;
    }
    setSubSaving(true);
    try {
      await apiPut("/v1/admin/settings/substore", sub);
      toast(t("Sub-Store 配置已保存。"), "ok");
      await onReload();
    } catch (err) {
      const msg = err instanceof Error ? err.message : t("保存 Sub-Store 失败");
      setSubSaveError(msg);
      toast(msg, "error");
    } finally {
      setSubSaving(false);
    }
  }

  async function testSubStore() {
    setSubTesting(true);
    try {
      const res = await apiPost<{
        ok: boolean;
        status?: number;
        latency_ms?: number;
        error?: string;
      }>("/v1/admin/settings/substore/test", { base_url: sub.base_url });
      if (res.ok) {
        toast(
          t(
            "Sub-Store 连通正常（HTTP {0} · {1} ms）。",
            res.status || 200,
            res.latency_ms || 0
          ),
          "ok"
        );
      } else {
        toast(res.error || t("Sub-Store 无法连通。"), "warn");
      }
    } catch (err) {
      toast(
        err instanceof Error ? err.message : t("测试 Sub-Store 失败"),
        "error"
      );
    } finally {
      setSubTesting(false);
    }
  }

  async function saveCompat(e: React.FormEvent) {
    e.preventDefault();
    setCompatSaveError("");
    if (Object.keys(compatReverseErrors).length > 0) {
      const msg = Object.values(compatReverseErrors)[0];
      setCompatSaveError(msg);
      toast(msg, "error");
      return;
    }
    setCompatSaving(true);
    try {
      const normalizedReverse = (compat.reverse_targets || []).map((item) => ({
        id: (item.id || "").trim(),
        url: (item.url || "").trim(),
        token: item.clear_token ? "" : (item.token || "").trim(),
        clear_token: Boolean(item.clear_token),
        build_token: item.clear_build_token
          ? ""
          : (item.build_token || "").trim(),
        clear_build_token: Boolean(item.clear_build_token),
        skip_cert_verify: Boolean(item.skip_cert_verify),
        ca_pem: item.clear_ca ? "" : (item.ca_pem || "").trim(),
        clear_ca: Boolean(item.clear_ca),
        upload_enabled: Boolean(item.upload_enabled),
        max_concurrent_nodes: Math.max(
          0,
          Number(item.max_concurrent_nodes) || 0
        ),
        pool_size: Math.max(0, Math.min(16, Number(item.pool_size) || 0)),
        backend_id: (item.backend_id || "").trim(),
        version: (item.version || "").trim(),
        enabled: Boolean(item.enabled),
      }));
      await apiPut("/v1/admin/settings/compat", {
        ...compat,
        token: compat.clear_token ? "" : compat.token || "",
        clear_token: Boolean(compat.clear_token),
        build_token: compat.clear_build_token ? "" : compat.build_token || "",
        clear_build_token: Boolean(compat.clear_build_token),
        max_concurrent_nodes: Math.max(
          0,
          Number(compat.max_concurrent_nodes) || 0
        ),
        reverse_targets: normalizedReverse,
      });
      toast(t("Koipy 兼容服务端与反向回连配置已保存并热生效。"), "ok");
      await onReload();
    } catch (err) {
      const msg =
        err instanceof Error ? err.message : t("保存兼容服务端失败");
      setCompatSaveError(msg);
      toast(msg, "error");
    } finally {
      setCompatSaving(false);
    }
  }

  const showTelegram = activeTab === "all" || activeTab === "telegram";
  const showSubStore = activeTab === "all" || activeTab === "substore";
  const showCompat = activeTab === "all" || activeTab === "compat";

  return (
    <div className="space-y-5">
      {/* Quick Sub-route Segmented Switcher */}
      <div className="max-w-full overflow-x-auto pb-0.5">
        <SegmentedControl<IntegrationTab>
          ariaLabel={t("集成模块切换")}
          value={activeTab}
          onChange={(next) => onSubTabChange?.(next === "telegram" ? "" : next)}
          options={[
            {
              value: "telegram",
              label: "Telegram Bot",
              icon: <Send className="h-3.5 w-3.5" />,
            },
            {
              value: "substore",
              label: "Sub-Store",
              icon: <Globe className="h-3.5 w-3.5" />,
            },
            {
              value: "compat",
              label: t("Koipy 兼容入口"),
              icon: <Radio className="h-3.5 w-3.5" />,
            },
            {
              value: "all",
              label: t("全部集成"),
              icon: <Layers className="h-3.5 w-3.5" />,
            },
          ]}
        />
      </div>

      {/* Telegram Bot Card */}
      {showTelegram && (
        <Card
          title={
            <span className="inline-flex flex-wrap items-center gap-2">
              <Send className="h-4 w-4 shrink-0 text-[var(--brand)]" />
              Telegram Bot
              <Badge
                dot
                tone={settings.runtime?.telegram_running ? "ok" : "neutral"}
              >
                {settings.runtime?.telegram_running ? t("运行中") : t("未运行")}
              </Badge>
            </span>
          }
          subtitle={t(
            "配置后自动启动 Bot，支持 5 条精简私聊命令、直发订阅确认卡与单图报告推送。"
          )}
          actions={
            tgDirty ? <Badge tone="warn">{t("未保存变更")}</Badge> : undefined
          }
        >
          {settings.runtime?.telegram_error && (
            <AlertBanner tone="bad" className="mb-4">
              {settings.runtime.telegram_error}
            </AlertBanner>
          )}

          <form onSubmit={saveTelegram} className="space-y-4">
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <div className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <div className="flex items-center justify-between gap-2">
                  <span>
                    Bot Token
                    {settings.telegram?.has_token && (
                      <span className="ml-1 font-normal text-[var(--muted)]">
                        ({settings.telegram.token_hint})
                      </span>
                    )}
                  </span>
                  {settings.telegram?.has_token && (
                    <button
                      type="button"
                      onClick={() =>
                        setTg((p) => ({
                          ...p,
                          clear_token: !p.clear_token,
                          token: !p.clear_token ? "" : p.token,
                        }))
                      }
                      className={`inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium transition-colors ${
                        tg.clear_token
                          ? "bg-[var(--bad-soft)] text-[var(--bad)]"
                          : "text-[var(--muted)] hover:text-[var(--bad)]"
                      }`}
                    >
                      <Trash2 className="h-3 w-3" />
                      {tg.clear_token ? t("保存时清除") : t("清除密钥")}
                    </button>
                  )}
                </div>
                <input
                  type="password"
                  disabled={Boolean(tg.clear_token)}
                  value={tg.token || ""}
                  onChange={(e) =>
                    setTg((p) => ({
                      ...p,
                      token: e.target.value,
                      clear_token: false,
                    }))
                  }
                  placeholder={
                    tg.clear_token
                      ? t("保存后将清空 Bot Token 并停止机器人")
                      : settings.telegram?.has_token
                        ? t("留空保持原 Token")
                        : "123456:ABC..."
                  }
                  className="field-input font-mono"
                />
              </div>

              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("Bot 用户名（不含 @）")}</span>
                <input
                  type="text"
                  value={tg.username || ""}
                  onChange={(e) =>
                    setTg((p) => ({ ...p, username: e.target.value }))
                  }
                  placeholder="ShioneBot"
                  className="field-input"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("Mini App 短名称（可选）")}</span>
                <input
                  type="text"
                  value={tg.mini_app_name || ""}
                  onChange={(e) =>
                    setTg((p) => ({ ...p, mini_app_name: e.target.value }))
                  }
                  placeholder="app"
                  className="field-input"
                />
              </label>
            </div>

            <div className="overflow-hidden rounded-xl border border-[var(--line)]">
              <button
                type="button"
                onClick={() => setTgAdv((v) => !v)}
                className="flex w-full items-center justify-between px-4 py-3 text-xs font-medium text-[var(--ink-2)] transition-colors hover:bg-[var(--surface-2)]/45"
              >
                <span>{t("高级选项（自定义 API 地址 / 分页 / 限速）")}</span>
                {tgAdv ? (
                  <ChevronUp className="h-4 w-4 text-[var(--muted)]" />
                ) : (
                  <ChevronDown className="h-4 w-4 text-[var(--muted)]" />
                )}
              </button>
              {tgAdv && (
                <div className="space-y-3.5 border-t border-[var(--line)] bg-[var(--surface-2)]/20 p-4">
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                      <span>{t("自定义 Bot API URL")}</span>
                      <input
                        type="url"
                        aria-invalid={Boolean(tgFieldErrors.base_url)}
                        value={tg.base_url || ""}
                        onChange={(e) => {
                          setTg((p) => ({ ...p, base_url: e.target.value }));
                          if (tgSaveError) setTgSaveError("");
                        }}
                        placeholder="https://api.telegram.org"
                        className="field-input font-mono text-xs"
                      />
                      {tgFieldErrors.base_url && (
                        <span className="block text-[11px] font-normal text-[var(--bad)]">
                          {tgFieldErrors.base_url}
                        </span>
                      )}
                    </label>
                    <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                      <span>{t("自定义 File API URL")}</span>
                      <input
                        type="url"
                        aria-invalid={Boolean(tgFieldErrors.file_base_url)}
                        value={tg.file_base_url || ""}
                        onChange={(e) => {
                          setTg((p) => ({
                            ...p,
                            file_base_url: e.target.value,
                          }));
                          if (tgSaveError) setTgSaveError("");
                        }}
                        className="field-input font-mono text-xs"
                      />
                      {tgFieldErrors.file_base_url && (
                        <span className="block text-[11px] font-normal text-[var(--bad)]">
                          {tgFieldErrors.file_base_url}
                        </span>
                      )}
                    </label>
                    <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                      <span>{t("默认每页节点数（0 = 自动合并单图）")}</span>
                      <input
                        type="number"
                        min={0}
                        max={500}
                        value={tg.page_size || 0}
                        onChange={(e) =>
                          setTg((p) => ({
                            ...p,
                            page_size: Number(e.target.value) || 0,
                          }))
                        }
                        className="field-input tabular-nums"
                      />
                    </label>
                    <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                      <span>{t("图片上传限速 (KiB/s，0 不限)")}</span>
                      <input
                        type="number"
                        min={0}
                        value={tg.upload_kib_per_second || 0}
                        onChange={(e) =>
                          setTg((p) => ({
                            ...p,
                            upload_kib_per_second: Number(e.target.value) || 0,
                          }))
                        }
                        className="field-input tabular-nums"
                      />
                    </label>
                  </div>
                  <Toggle
                    checked={Boolean(tg.disable_auto_report)}
                    onChange={(v) =>
                      setTg((p) => ({ ...p, disable_auto_report: v }))
                    }
                    label={t("禁用任务完成后自动推送报告图")}
                  />
                </div>
              )}
            </div>

            {tgSaveError && <AlertBanner tone="bad">{tgSaveError}</AlertBanner>}

            <div className="flex flex-wrap items-center justify-between gap-2.5 border-t border-[var(--line)] pt-4">
              <span className="text-xs text-[var(--muted)]">
                {tgDirty ? t("有未保存的修改") : t("配置已同步")}
              </span>
              <div className="flex items-center gap-2">
                {tgDirty && (
                  <button
                    type="button"
                    disabled={tgSaving}
                    onClick={() => {
                      setTg(tgBase);
                      setTgSaveError("");
                    }}
                    className="btn-secondary rounded-lg px-3.5 py-1.5 text-xs font-medium"
                  >
                    {t("放弃更改")}
                  </button>
                )}
                <button
                  type="submit"
                  disabled={
                    tgSaving || !tgDirty || Object.keys(tgFieldErrors).length > 0
                  }
                  className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-1.5 text-xs font-semibold"
                >
                  {tgSaving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                  {t("保存 Telegram 配置")}
                </button>
              </div>
            </div>
          </form>
        </Card>
      )}

      {/* Sub-Store Card */}
      {showSubStore && (
        <Card
          title={
            <span className="inline-flex flex-wrap items-center gap-2">
              <Globe className="h-4 w-4 shrink-0 text-[var(--brand)]" />
              Sub-Store
              <Badge dot tone={settings.substore?.base_url ? "ok" : "neutral"}>
                {settings.substore?.base_url ? t("已配置") : t("未启用")}
              </Badge>
            </span>
          }
          subtitle={t("借助 Sub-Store 自动转换复杂订阅格式为 ClashMeta 配置。")}
          actions={
            subDirty ? <Badge tone="warn">{t("未保存变更")}</Badge> : undefined
          }
        >
          <form onSubmit={saveSubStore} noValidate className="space-y-4">
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("Sub-Store 服务地址")}</span>
                <input
                  type="url"
                  aria-invalid={Boolean(subFieldErrors.base_url)}
                  value={sub.base_url || ""}
                  onChange={(e) => {
                    setSub((p) => ({ ...p, base_url: e.target.value }));
                    if (subSaveError) setSubSaveError("");
                  }}
                  placeholder="http://127.0.0.1:3001"
                  className="field-input font-mono text-xs"
                />
                {subFieldErrors.base_url && (
                  <span className="block text-[11px] font-normal text-[var(--bad)]">
                    {subFieldErrors.base_url}
                  </span>
                )}
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("转换目标格式")}</span>
                <input
                  type="text"
                  value={sub.target || "ClashMeta"}
                  onChange={(e) =>
                    setSub((p) => ({ ...p, target: e.target.value }))
                  }
                  className="field-input"
                />
              </label>
            </div>

            <div className="overflow-hidden rounded-xl border border-[var(--line)]">
              <button
                type="button"
                onClick={() => setSubAdv((v) => !v)}
                className="flex w-full items-center justify-between px-4 py-3 text-xs font-medium text-[var(--ink-2)] transition-colors hover:bg-[var(--surface-2)]/45"
              >
                <span>{t("高级选项（订阅名 / 超时 / 内容转换）")}</span>
                {subAdv ? (
                  <ChevronUp className="h-4 w-4 text-[var(--muted)]" />
                ) : (
                  <ChevronDown className="h-4 w-4 text-[var(--muted)]" />
                )}
              </button>
              {subAdv && (
                <div className="space-y-3.5 border-t border-[var(--line)] bg-[var(--surface-2)]/20 p-4">
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                      <span>{t("默认订阅名称")}</span>
                      <input
                        type="text"
                        value={sub.subscription_name || ""}
                        onChange={(e) =>
                          setSub((p) => ({
                            ...p,
                            subscription_name: e.target.value,
                          }))
                        }
                        className="field-input"
                      />
                    </label>
                    <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                      <span>{t("超时时间（秒）")}</span>
                      <input
                        type="number"
                        min={5}
                        max={120}
                        aria-invalid={Boolean(subFieldErrors.timeout_seconds)}
                        value={sub.timeout_seconds || 30}
                        onChange={(e) => {
                          setSub((p) => ({
                            ...p,
                            timeout_seconds: Number(e.target.value) || 30,
                          }));
                          if (subSaveError) setSubSaveError("");
                        }}
                        className="field-input tabular-nums"
                      />
                      {subFieldErrors.timeout_seconds && (
                        <span className="block text-[11px] font-normal text-[var(--bad)]">
                          {subFieldErrors.timeout_seconds}
                        </span>
                      )}
                    </label>
                  </div>
                  <Toggle
                    checked={Boolean(sub.convert_content)}
                    onChange={(v) =>
                      setSub((p) => ({ ...p, convert_content: v }))
                    }
                    label={t("对直接粘贴的原始文本也调用 Sub-Store 转换")}
                  />
                </div>
              )}
            </div>

            {subSaveError && (
              <AlertBanner tone="bad">{subSaveError}</AlertBanner>
            )}

            <div className="flex flex-wrap items-center justify-between gap-2.5 border-t border-[var(--line)] pt-4">
              <span className="text-xs text-[var(--muted)]">
                {subDirty ? t("有未保存的修改") : t("配置已同步")}
              </span>
              <div className="flex flex-wrap items-center gap-2">
                <button
                  type="button"
                  disabled={subTesting || !sub.base_url.trim()}
                  onClick={testSubStore}
                  className="btn-secondary inline-flex items-center gap-1.5 rounded-lg px-3.5 py-1.5 text-xs font-medium"
                >
                  {subTesting ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <Play className="h-3.5 w-3.5" />
                  )}
                  {t("测试连通性")}
                </button>
                {subDirty && (
                  <button
                    type="button"
                    disabled={subSaving}
                    onClick={() => {
                      setSub(subBase);
                      setSubSaveError("");
                    }}
                    className="btn-secondary rounded-lg px-3.5 py-1.5 text-xs font-medium"
                  >
                    {t("放弃更改")}
                  </button>
                )}
                <button
                  type="submit"
                  disabled={
                    subSaving ||
                    !subDirty ||
                    Object.keys(subFieldErrors).length > 0
                  }
                  className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-1.5 text-xs font-semibold"
                >
                  {subSaving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                  {t("保存 Sub-Store")}
                </button>
              </div>
            </div>
          </form>
        </Card>
      )}

      {/* Koipy Compat Server Card */}
      {showCompat && (
        <Card
          title={
            <span className="inline-flex flex-wrap items-center gap-2">
              <Radio className="h-4 w-4 shrink-0 text-[var(--brand)]" />
              {t("Koipy 兼容服务端入口")}
              <Badge dot tone={settings.runtime?.compat_running ? "ok" : "neutral"}>
                {settings.runtime?.compat_running ? t("监听中") : t("未启用")}
              </Badge>
              {reverseSummary.total > 0 && (
                <Badge
                  dot
                  tone={reverseSummary.connected > 0 ? "ok" : "warn"}
                  className="tabular-nums"
                >
                  {t(
                    "反向回连 {0}/{1}",
                    reverseSummary.connected,
                    reverseSummary.total
                  )}
                </Badge>
              )}
            </span>
          }
          subtitle={t(
            "对外提供 MiaoSpeed 正向 WSS 服务端，并支持通过 msr-v1 主动反向回连至上游 Koipy 控制端。"
          )}
          actions={
            compatDirty ? (
              <Badge tone="warn">{t("未保存变更")}</Badge>
            ) : undefined
          }
        >
          {settings.runtime?.compat_error && (
            <AlertBanner tone="bad" className="mb-4">
              {settings.runtime.compat_error}
            </AlertBanner>
          )}

          {/* Copyable runtime.compat_url */}
          {settings.runtime?.compat_url && (
            <div className="mb-4 flex flex-wrap items-center justify-between gap-2 rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/50 px-3.5 py-2.5 text-xs">
              <div className="flex min-w-0 flex-1 items-center gap-2">
                <span className="shrink-0 font-medium text-[var(--muted)]">
                  {t("当前监听入口")}:
                </span>
                <code className="min-w-0 flex-1 truncate font-mono text-[var(--ink)]">
                  {settings.runtime.compat_url}
                </code>
              </div>
              <button
                type="button"
                onClick={async () => {
                  const ok = await copyText(settings.runtime.compat_url || "");
                  toast(
                    ok ? t("已复制兼容入口地址。") : t("复制失败"),
                    ok ? "ok" : "error"
                  );
                }}
                className="btn-secondary inline-flex shrink-0 items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-medium"
              >
                <Copy className="h-3 w-3" />
                {t("复制地址")}
              </button>
            </div>
          )}

          <form onSubmit={saveCompat} className="space-y-4">
            <Toggle
              checked={Boolean(compat.enabled)}
              onChange={(v) => setCompat((p) => ({ ...p, enabled: v }))}
              label={t("启用 Koipy 兼容服务端")}
            />

            <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("监听地址")}</span>
                <input
                  type="text"
                  value={compat.listen || ""}
                  onChange={(e) =>
                    setCompat((p) => ({ ...p, listen: e.target.value }))
                  }
                  placeholder="0.0.0.0:9443"
                  className="field-input font-mono"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("WebSocket 路径")}</span>
                <input
                  type="text"
                  value={compat.path || "/ws"}
                  onChange={(e) =>
                    setCompat((p) => ({ ...p, path: e.target.value }))
                  }
                  className="field-input font-mono"
                />
              </label>
              <div className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <div className="flex items-center justify-between gap-2">
                  <span>
                    {t("共享 Token")}
                    {settings.compat?.has_token && (
                      <span className="ml-1 font-normal text-[var(--muted)]">
                        ({settings.compat.token_hint})
                      </span>
                    )}
                  </span>
                  {settings.compat?.has_token && (
                    <button
                      type="button"
                      onClick={() =>
                        setCompat((p) => ({
                          ...p,
                          clear_token: !p.clear_token,
                          token: !p.clear_token ? "" : p.token,
                        }))
                      }
                      className={`inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium transition-colors ${
                        compat.clear_token
                          ? "bg-[var(--bad-soft)] text-[var(--bad)]"
                          : "text-[var(--muted)] hover:text-[var(--bad)]"
                      }`}
                    >
                      <Trash2 className="h-3 w-3" />
                      {compat.clear_token ? t("保存时清除") : t("清除密钥")}
                    </button>
                  )}
                </div>
                <input
                  type="password"
                  disabled={Boolean(compat.clear_token)}
                  value={compat.token || ""}
                  onChange={(e) =>
                    setCompat((p) => ({
                      ...p,
                      token: e.target.value,
                      clear_token: false,
                    }))
                  }
                  placeholder={
                    compat.clear_token
                      ? t("保存后将清空共享 Token")
                      : settings.compat?.has_token
                        ? t("留空保持不变")
                        : t("设置访问密钥")
                  }
                  className="field-input font-mono"
                />
              </div>
            </div>

            <div className="overflow-hidden rounded-xl border border-[var(--line)]">
              <button
                type="button"
                onClick={() => setCompatAdv((v) => !v)}
                className="flex w-full items-center justify-between px-4 py-3 text-xs font-medium text-[var(--ink-2)] transition-colors hover:bg-[var(--surface-2)]/45"
              >
                <span>{t("高级选项（Build Token / 绑定后端 / 上传开关）")}</span>
                {compatAdv ? (
                  <ChevronUp className="h-4 w-4 text-[var(--muted)]" />
                ) : (
                  <ChevronDown className="h-4 w-4 text-[var(--muted)]" />
                )}
              </button>
              {compatAdv && (
                <div className="space-y-3.5 border-t border-[var(--line)] bg-[var(--surface-2)]/20 p-4">
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                    <div className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                      <div className="flex items-center justify-between gap-2">
                        <span>
                          Build Token
                          {settings.compat?.has_build_token && (
                            <span className="ml-1 font-normal text-[var(--muted)]">
                              ({settings.compat.build_token_hint})
                            </span>
                          )}
                        </span>
                        {settings.compat?.has_build_token && (
                          <button
                            type="button"
                            onClick={() =>
                              setCompat((p) => ({
                                ...p,
                                clear_build_token: !p.clear_build_token,
                                build_token: !p.clear_build_token
                                  ? ""
                                  : p.build_token,
                              }))
                            }
                            className={`inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium transition-colors ${
                              compat.clear_build_token
                                ? "bg-[var(--bad-soft)] text-[var(--bad)]"
                                : "text-[var(--muted)] hover:text-[var(--bad)]"
                            }`}
                          >
                            <Trash2 className="h-3 w-3" />
                            {compat.clear_build_token
                              ? t("保存时清除")
                              : t("清除密钥")}
                          </button>
                        )}
                      </div>
                      <input
                        type="password"
                        disabled={Boolean(compat.clear_build_token)}
                        value={compat.build_token || ""}
                        onChange={(e) =>
                          setCompat((p) => ({
                            ...p,
                            build_token: e.target.value,
                            clear_build_token: false,
                          }))
                        }
                        placeholder={
                          compat.clear_build_token
                            ? t("保存后将清空已保存的 Build Token")
                            : t("留空保持不变")
                        }
                        className="field-input font-mono"
                      />
                    </div>
                    <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                      <span>{t("绑定的测速后端")}</span>
                      <Select
                        ariaLabel={t("绑定的测速后端")}
                        value={compat.backend_id || ""}
                        onChange={(v) =>
                          setCompat((p) => ({ ...p, backend_id: v }))
                        }
                        options={[
                          { value: "", label: t("默认本机执行器") },
                          ...backends.map((b) => ({
                            value: b.id,
                            label: `${b.name} (${b.id})`,
                          })),
                        ]}
                      />
                    </label>
                    <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                      <span>{t("通告版本")}</span>
                      <input
                        type="text"
                        value={compat.version || ""}
                        onChange={(e) =>
                          setCompat((p) => ({ ...p, version: e.target.value }))
                        }
                        className="field-input"
                      />
                    </label>
                    <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                      <span>{t("最大并发节点数 (0 = 默认)")}</span>
                      <input
                        type="number"
                        min={0}
                        max={128}
                        value={compat.max_concurrent_nodes || ""}
                        onChange={(e) =>
                          setCompat((p) => ({
                            ...p,
                            max_concurrent_nodes: Math.max(
                              0,
                              Number(e.target.value) || 0
                            ),
                          }))
                        }
                        placeholder="4"
                        className="field-input tabular-nums"
                      />
                    </label>
                  </div>
                  <Toggle
                    checked={Boolean(compat.upload_enabled)}
                    onChange={(v) =>
                      setCompat((p) => ({ ...p, upload_enabled: v }))
                    }
                    label={t("允许通过兼容入口执行上传测速")}
                  />
                </div>
              )}
            </div>

            {/* Outbound msr-v1 Reverse Client Targets */}
            <div className="space-y-3 border-t border-[var(--line)] pt-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <div className="text-xs font-semibold text-[var(--ink)]">
                    {t("反向回连目标 (msr-v1)")}
                  </div>
                  <p className="mt-0.5 text-[11px] text-[var(--muted)]">
                    {t(
                      "让 Shione 主动发起 msr-v1 控制链与会话连接池回连上游 Koipy 或 Shione，无需开放入站端口。"
                    )}
                  </p>
                </div>
                <button
                  type="button"
                  onClick={addReverseTarget}
                  className="btn-secondary inline-flex items-center gap-1 rounded-lg px-3 py-1.5 text-xs font-medium"
                >
                  <Plus className="h-3.5 w-3.5" />
                  {t("添加回连目标")}
                </button>
              </div>

              {(compat.reverse_targets || []).length === 0 ? (
                <div className="rounded-xl border border-dashed border-[var(--line-strong)] bg-[var(--surface-2)]/25 px-4 py-4 text-center text-xs text-[var(--muted)]">
                  {t("尚未配置反向回连目标。点击右上角「添加回连目标」可回连上游原版 Koipy。")}
                </div>
              ) : (
                <div className="space-y-3">
                  {(compat.reverse_targets || []).map((target, idx) => {
                    const st = reverseStatusById.get(target.id.trim());
                    const isExpanded =
                      expandedReverseId === target.id || !target.url.trim();
                    return (
                      <div
                        key={idx}
                        className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/25 p-3.5"
                      >
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <div className="flex min-w-0 flex-wrap items-center gap-2">
                            <span className="font-mono text-xs font-semibold text-[var(--ink)]">
                              {target.id.trim() || `#${idx + 1}`}
                            </span>
                            <Badge tone={target.enabled ? "brand" : "neutral"}>
                              {target.enabled ? t("已启用") : t("已停用")}
                            </Badge>
                            {st && (
                              <>
                                <Badge
                                  tone={st.connected ? "ok" : "warn"}
                                  className="tabular-nums"
                                >
                                  {st.connected ? (
                                    <>
                                      <Wifi className="h-3 w-3" />
                                      {t(
                                        "已连接 · {0}/{1} 会话",
                                        st.active_sessions,
                                        st.pool_target
                                      )}
                                    </>
                                  ) : (
                                    <>
                                      <WifiOff className="h-3 w-3" />
                                      {t("未连接")}
                                    </>
                                  )}
                                </Badge>
                                {st.control_connected && (
                                  <Badge tone="info">{t("控制链已连接")}</Badge>
                                )}
                              </>
                            )}
                          </div>
                          <div className="flex items-center gap-2">
                            <Toggle
                              checked={Boolean(target.enabled)}
                              onChange={(v) =>
                                updateReverseTarget(idx, { enabled: v })
                              }
                            />
                            <button
                              type="button"
                              onClick={() =>
                                setExpandedReverseId(
                                  isExpanded ? "" : target.id
                                )
                              }
                              className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs text-[var(--muted)] hover:text-[var(--ink)]"
                            >
                              {isExpanded ? t("收起") : t("展开")}
                              {isExpanded ? (
                                <ChevronUp className="h-3.5 w-3.5" />
                              ) : (
                                <ChevronDown className="h-3.5 w-3.5" />
                              )}
                            </button>
                            <button
                              type="button"
                              onClick={() => removeReverseTarget(idx)}
                              aria-label={t("删除")}
                              className="btn-ghost rounded-lg p-1.5 text-[var(--muted)] hover:text-[var(--bad)]"
                            >
                              <Trash2 className="h-3.5 w-3.5" />
                            </button>
                          </div>
                        </div>

                        {st && (st.last_connected_at || st.last_error) && (
                          <div className="mt-2 space-y-1.5 text-[11px]">
                            {st.last_connected_at && (
                              <div className="tabular-nums text-[var(--muted)]">
                                {t("最近连接")}：{formatDateTime(st.last_connected_at)}
                              </div>
                            )}
                            {st.last_error && (
                              <div className="flex items-start gap-1.5 rounded-xl border border-[var(--bad-line)] bg-[var(--bad-soft)]/50 px-2.5 py-1.5 text-[var(--bad)]">
                                <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0" />
                                <span className="break-words">{st.last_error}</span>
                              </div>
                            )}
                          </div>
                        )}

                        <div className="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-3">
                          <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                            <span>{t("目标 ID")}</span>
                            <input
                              type="text"
                              required
                              value={target.id}
                              onChange={(e) => {
                                const nextId = e.target.value;
                                if (expandedReverseId === target.id) {
                                  setExpandedReverseId(nextId);
                                }
                                updateReverseTarget(idx, { id: nextId });
                              }}
                              placeholder="koipy-upstream-1"
                              className="field-input font-mono text-xs"
                            />
                          </label>
                          <label className="space-y-1 text-xs font-medium text-[var(--ink-2)] sm:col-span-2">
                            <span>{t("回连 WebSocket 地址 (ws:// 或 wss://)")}</span>
                            <input
                              type="text"
                              required
                              value={target.url}
                              onChange={(e) =>
                                updateReverseTarget(idx, {
                                  url: e.target.value,
                                })
                              }
                              placeholder="wss://koipy.example.com/v1/compat/reverse/node1"
                              className="field-input font-mono text-xs"
                            />
                          </label>
                        </div>

                        <div className="mt-3 grid grid-cols-1 gap-3 sm:grid-cols-2">
                          <div className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                            <div className="flex items-center justify-between gap-2">
                              <span>
                                {t("连接 Token")}
                                {target.has_token && (
                                  <span className="ml-1 font-normal text-[var(--muted)]">
                                    ({target.token_hint || t("已配置")})
                                  </span>
                                )}
                              </span>
                              {target.has_token && (
                                <button
                                  type="button"
                                  onClick={() =>
                                    updateReverseTarget(idx, {
                                      clear_token: !target.clear_token,
                                      token: !target.clear_token
                                        ? ""
                                        : target.token,
                                    })
                                  }
                                  className={`inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium transition-colors ${
                                    target.clear_token
                                      ? "bg-[var(--bad-soft)] text-[var(--bad)]"
                                      : "text-[var(--muted)] hover:text-[var(--bad)]"
                                  }`}
                                >
                                  <Trash2 className="h-3 w-3" />
                                  {target.clear_token
                                    ? t("保存时清除")
                                    : t("清除密钥")}
                                </button>
                              )}
                            </div>
                            <input
                              type="password"
                              required={Boolean(target.enabled && !target.has_token)}
                              disabled={Boolean(target.clear_token)}
                              value={target.token || ""}
                              onChange={(e) =>
                                updateReverseTarget(idx, {
                                  token: e.target.value,
                                  clear_token: false,
                                })
                              }
                              placeholder={
                                target.clear_token
                                  ? t("保存后将清空连接 Token")
                                  : target.has_token
                                    ? t("留空保持不变")
                                    : t("输入对端反向连接 Token")
                              }
                              className="field-input font-mono text-xs"
                            />
                          </div>

                          <div className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                            <div className="flex items-center justify-between gap-2">
                              <span>
                                Build Token
                                {target.has_build_token && (
                                  <span className="ml-1 font-normal text-[var(--muted)]">
                                    ({target.build_token_hint || t("已配置")})
                                  </span>
                                )}
                              </span>
                              {target.has_build_token && (
                                <button
                                  type="button"
                                  onClick={() =>
                                    updateReverseTarget(idx, {
                                      clear_build_token:
                                        !target.clear_build_token,
                                      build_token: !target.clear_build_token
                                        ? ""
                                        : target.build_token,
                                    })
                                  }
                                  className={`inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium transition-colors ${
                                    target.clear_build_token
                                      ? "bg-[var(--bad-soft)] text-[var(--bad)]"
                                      : "text-[var(--muted)] hover:text-[var(--bad)]"
                                  }`}
                                >
                                  <Trash2 className="h-3 w-3" />
                                  {target.clear_build_token
                                    ? t("保存时清除")
                                    : t("清除密钥")}
                                </button>
                              )}
                            </div>
                            <input
                              type="password"
                              disabled={Boolean(target.clear_build_token)}
                              value={target.build_token || ""}
                              onChange={(e) =>
                                updateReverseTarget(idx, {
                                  build_token: e.target.value,
                                  clear_build_token: false,
                                })
                              }
                              placeholder={
                                target.clear_build_token
                                  ? t("保存后将清空已保存的 Build Token")
                                  : t("可选，留空保持不变")
                              }
                              className="field-input font-mono text-xs"
                            />
                          </div>
                        </div>

                        {isExpanded && (
                          <div className="mt-3 space-y-3 border-t border-[var(--line)] pt-3">
                            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                                <span>{t("绑定的测速后端")}</span>
                                <Select
                                  ariaLabel={t("绑定的测速后端")}
                                  value={target.backend_id || ""}
                                  onChange={(v) =>
                                    updateReverseTarget(idx, { backend_id: v })
                                  }
                                  options={[
                                    { value: "", label: t("默认本机执行器") },
                                    ...backends.map((b) => ({
                                      value: b.id,
                                      label: `${b.name} (${b.id})`,
                                    })),
                                  ]}
                                />
                              </label>
                              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                                <span>{t("会话池大小 (0–16)")}</span>
                                <input
                                  type="number"
                                  min={0}
                                  max={16}
                                  value={target.pool_size ?? 1}
                                  onChange={(e) =>
                                    updateReverseTarget(idx, {
                                      pool_size: Math.max(
                                        0,
                                        Math.min(16, Number(e.target.value) || 0)
                                      ),
                                    })
                                  }
                                  className="field-input tabular-nums"
                                />
                              </label>
                              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                                <span>{t("最大并发节点数 (0 = 默认)")}</span>
                                <input
                                  type="number"
                                  min={0}
                                  max={128}
                                  value={target.max_concurrent_nodes || ""}
                                  onChange={(e) =>
                                    updateReverseTarget(idx, {
                                      max_concurrent_nodes: Math.max(
                                        0,
                                        Number(e.target.value) || 0
                                      ),
                                    })
                                  }
                                  placeholder="4"
                                  className="field-input tabular-nums"
                                />
                              </label>
                              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                                <span>{t("通告版本")}</span>
                                <input
                                  type="text"
                                  value={target.version || ""}
                                  onChange={(e) =>
                                    updateReverseTarget(idx, {
                                      version: e.target.value,
                                    })
                                  }
                                  placeholder="Shione"
                                  className="field-input text-xs"
                                />
                              </label>
                            </div>

                            <div className="flex flex-wrap gap-5">
                              <Toggle
                                checked={Boolean(target.upload_enabled)}
                                onChange={(v) =>
                                  updateReverseTarget(idx, { upload_enabled: v })
                                }
                                label={t("允许上传测速")}
                              />
                              <Toggle
                                checked={Boolean(target.skip_cert_verify)}
                                onChange={(v) =>
                                  updateReverseTarget(idx, {
                                    skip_cert_verify: v,
                                  })
                                }
                                label={t("跳过 TLS 证书校验")}
                              />
                            </div>

                            <div className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                              <div className="flex items-center justify-between gap-2">
                                <span>
                                  {t("自定义 CA 证书 PEM（可选）")}
                                  {target.has_ca && (
                                    <span className="ml-1 font-normal text-[var(--ok)]">
                                      ({t("已配置")})
                                    </span>
                                  )}
                                </span>
                                {target.has_ca && (
                                  <button
                                    type="button"
                                    onClick={() =>
                                      updateReverseTarget(idx, {
                                        clear_ca: !target.clear_ca,
                                        ca_pem: !target.clear_ca
                                          ? ""
                                          : target.ca_pem,
                                      })
                                    }
                                    className={`inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium transition-colors ${
                                      target.clear_ca
                                        ? "bg-[var(--bad-soft)] text-[var(--bad)]"
                                        : "text-[var(--muted)] hover:text-[var(--bad)]"
                                    }`}
                                  >
                                    <Trash2 className="h-3 w-3" />
                                    {target.clear_ca
                                      ? t("保存时清除")
                                      : t("清除证书")}
                                  </button>
                                )}
                              </div>
                              <textarea
                                rows={3}
                                disabled={Boolean(target.clear_ca)}
                                value={target.ca_pem || ""}
                                onChange={(e) =>
                                  updateReverseTarget(idx, {
                                    ca_pem: e.target.value,
                                    clear_ca: false,
                                  })
                                }
                                placeholder={
                                  target.clear_ca
                                    ? t("保存后将清空自定义 CA 证书")
                                    : target.has_ca
                                      ? t("留空保持现有 CA 证书不变")
                                      : "-----BEGIN CERTIFICATE-----\n...\n-----END CERTIFICATE-----"
                                }
                                className="field-input font-mono text-[11px]"
                              />
                            </div>
                          </div>
                        )}
                        {compatReverseErrors[idx] && (
                          <p
                            role="alert"
                            className="mt-2.5 rounded-lg border border-[var(--bad-line)] bg-[var(--bad-soft)] px-3 py-1.5 text-xs font-medium text-[var(--bad)]"
                          >
                            {compatReverseErrors[idx]}
                          </p>
                        )}
                      </div>
                    );
                  })}
                </div>
              )}
            </div>

            {compatSaveError && (
              <AlertBanner tone="bad">{compatSaveError}</AlertBanner>
            )}

            <div className="flex flex-wrap items-center justify-between gap-2.5 border-t border-[var(--line)] pt-4">
              <span className="text-xs text-[var(--muted)]">
                {compatDirty ? t("有未保存的修改") : t("配置已同步")}
              </span>
              <div className="flex items-center gap-2">
                {compatDirty && (
                  <button
                    type="button"
                    disabled={compatSaving}
                    onClick={() => {
                      setCompat(compatBase);
                      setCompatSaveError("");
                    }}
                    className="btn-secondary rounded-lg px-3.5 py-1.5 text-xs font-medium"
                  >
                    {t("放弃更改")}
                  </button>
                )}
                <button
                  type="submit"
                  disabled={
                    compatSaving ||
                    !compatDirty ||
                    Object.keys(compatReverseErrors).length > 0
                  }
                  className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-1.5 text-xs font-semibold"
                >
                  {compatSaving && (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  )}
                  {t("保存兼容入口")}
                </button>
              </div>
            </div>
          </form>
        </Card>
      )}
    </div>
  );
}
