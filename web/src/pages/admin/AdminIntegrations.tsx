import React, { useEffect, useState } from "react";
import {
  ChevronDown,
  ChevronUp,
  Globe,
  Loader2,
  Play,
  Radio,
  Send,
} from "lucide-react";
import { t } from "@/i18n";
import { useToast } from "@/context/ToastContext";
import { apiPost, apiPut } from "@/lib/api";
import { AlertBanner, Badge, Card, Select, Toggle } from "@/components/ui";
import type {
  AdminBackendDetail,
  CompatSettings,
  SubStoreSettings,
  SystemSettingsView,
  TelegramSettings,
} from "@/types/api";

export function AdminIntegrations({
  settings,
  backends,
  onReload,
}: {
  settings: SystemSettingsView;
  backends: AdminBackendDetail[];
  onReload: () => Promise<void>;
}) {
  const { toast } = useToast();

  // Telegram Bot state
  const [tg, setTg] = useState<TelegramSettings>(settings.telegram);
  const [tgAdv, setTgAdv] = useState(false);
  const [tgSaving, setTgSaving] = useState(false);

  // Sub-Store state
  const [sub, setSub] = useState<SubStoreSettings>(settings.substore);
  const [subAdv, setSubAdv] = useState(false);
  const [subSaving, setSubSaving] = useState(false);
  const [subTesting, setSubTesting] = useState(false);

  // Koipy Compat Server state
  const [compat, setCompat] = useState<CompatSettings>(settings.compat);
  const [compatAdv, setCompatAdv] = useState(false);
  const [compatSaving, setCompatSaving] = useState(false);

  useEffect(() => {
    setTg({ ...settings.telegram, token: "" });
    setSub({ ...settings.substore });
    setCompat({ ...settings.compat, token: "", build_token: "" });
  }, [settings]);

  async function saveTelegram(e: React.FormEvent) {
    e.preventDefault();
    setTgSaving(true);
    try {
      await apiPut("/v1/admin/settings/telegram", tg);
      toast(t("Telegram 机器人配置已保存并热生效。"), "ok");
      await onReload();
    } catch (err) {
      toast(err instanceof Error ? err.message : t("保存 Telegram 配置失败"), "error");
    } finally {
      setTgSaving(false);
    }
  }

  async function saveSubStore(e: React.FormEvent) {
    e.preventDefault();
    setSubSaving(true);
    try {
      await apiPut("/v1/admin/settings/substore", sub);
      toast(t("Sub-Store 配置已保存。"), "ok");
      await onReload();
    } catch (err) {
      toast(err instanceof Error ? err.message : t("保存 Sub-Store 失败"), "error");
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
          t("Sub-Store 连通正常（HTTP {0} · {1} ms）。", res.status || 200, res.latency_ms || 0),
          "ok"
        );
      } else {
        toast(res.error || t("Sub-Store 无法连通。"), "warn");
      }
    } catch (err) {
      toast(err instanceof Error ? err.message : t("测试 Sub-Store 失败"), "error");
    } finally {
      setSubTesting(false);
    }
  }

  async function saveCompat(e: React.FormEvent) {
    e.preventDefault();
    setCompatSaving(true);
    try {
      await apiPut("/v1/admin/settings/compat", compat);
      toast(t("Koipy 兼容服务端已保存并热生效。"), "ok");
      await onReload();
    } catch (err) {
      toast(err instanceof Error ? err.message : t("保存兼容服务端失败"), "error");
    } finally {
      setCompatSaving(false);
    }
  }

  return (
    <div className="space-y-5">
      {/* Telegram Bot Card */}
      <Card
        title={
          <span className="inline-flex flex-wrap items-center gap-2">
            <Send className="h-4 w-4 shrink-0 text-[var(--brand)]" />
            Telegram Bot
            <Badge tone={settings.runtime?.telegram_running ? "ok" : "neutral"}>
              {settings.runtime?.telegram_running ? t("运行中") : t("未运行")}
            </Badge>
          </span>
        }
        subtitle={t("配置后自动启动 Bot，支持 5 条精简私聊命令、直发订阅确认卡与单图报告推送。")}
      >
        {settings.runtime?.telegram_error && (
          <AlertBanner tone="bad" className="mb-4">
            {settings.runtime.telegram_error}
          </AlertBanner>
        )}

        <form onSubmit={saveTelegram} className="space-y-4">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>
                Bot Token
                {settings.telegram?.has_token && (
                  <span className="ml-1 font-normal text-[var(--muted)]">
                    ({settings.telegram.token_hint})
                  </span>
                )}
              </span>
              <input
                type="password"
                value={tg.token || ""}
                onChange={(e) => setTg((p) => ({ ...p, token: e.target.value }))}
                placeholder={
                  settings.telegram?.has_token
                    ? t("留空保持原 Token")
                    : "123456:ABC..."
                }
                className="field-input font-mono"
              />
            </label>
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

          <div className="rounded-xl border border-[var(--line)]">
            <button
              type="button"
              onClick={() => setTgAdv((v) => !v)}
              className="flex w-full items-center justify-between px-3.5 py-2.5 text-xs font-medium text-[var(--ink-2)]"
            >
              <span>{t("高级选项（自定义 API 地址 / 分页 / 限速）")}</span>
              {tgAdv ? (
                <ChevronUp className="h-4 w-4" />
              ) : (
                <ChevronDown className="h-4 w-4" />
              )}
            </button>
            {tgAdv && (
              <div className="space-y-3 border-t border-[var(--line)] p-3.5">
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                  <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("自定义 Bot API URL")}</span>
                    <input
                      type="url"
                      value={tg.base_url || ""}
                      onChange={(e) =>
                        setTg((p) => ({ ...p, base_url: e.target.value }))
                      }
                      placeholder="https://api.telegram.org"
                      className="field-input font-mono text-xs"
                    />
                  </label>
                  <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("自定义 File API URL")}</span>
                    <input
                      type="url"
                      value={tg.file_base_url || ""}
                      onChange={(e) =>
                        setTg((p) => ({ ...p, file_base_url: e.target.value }))
                      }
                      className="field-input font-mono text-xs"
                    />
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

          <button
            type="submit"
            disabled={tgSaving}
            className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
          >
            {tgSaving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
            {t("保存 Telegram 配置")}
          </button>
        </form>
      </Card>

      {/* Sub-Store Card */}
      <Card
        title={
          <span className="inline-flex flex-wrap items-center gap-2">
            <Globe className="h-4 w-4 shrink-0 text-[var(--brand)]" />
            Sub-Store
            <Badge tone={settings.substore?.base_url ? "ok" : "neutral"}>
              {settings.substore?.base_url ? t("已配置") : t("未启用")}
            </Badge>
          </span>
        }
        subtitle={t("借助 Sub-Store 自动转换复杂订阅格式为 ClashMeta 配置。")}
      >
        <form onSubmit={saveSubStore} className="space-y-4">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("Sub-Store 服务地址")}</span>
              <input
                type="url"
                value={sub.base_url || ""}
                onChange={(e) =>
                  setSub((p) => ({ ...p, base_url: e.target.value }))
                }
                placeholder="http://127.0.0.1:3001"
                className="field-input font-mono text-xs"
              />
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

          <div className="rounded-xl border border-[var(--line)]">
            <button
              type="button"
              onClick={() => setSubAdv((v) => !v)}
              className="flex w-full items-center justify-between px-3.5 py-2.5 text-xs font-medium text-[var(--ink-2)]"
            >
              <span>{t("高级选项（订阅名 / 超时 / 内容转换）")}</span>
              {subAdv ? (
                <ChevronUp className="h-4 w-4" />
              ) : (
                <ChevronDown className="h-4 w-4" />
              )}
            </button>
            {subAdv && (
              <div className="space-y-3 border-t border-[var(--line)] p-3.5">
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
                      value={sub.timeout_seconds || 30}
                      onChange={(e) =>
                        setSub((p) => ({
                          ...p,
                          timeout_seconds: Number(e.target.value) || 30,
                        }))
                      }
                      className="field-input tabular-nums"
                    />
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

          <div className="flex flex-wrap gap-2">
            <button
              type="submit"
              disabled={subSaving}
              className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
            >
              {subSaving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {t("保存 Sub-Store")}
            </button>
            <button
              type="button"
              disabled={subTesting || !sub.base_url.trim()}
              onClick={testSubStore}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-3.5 py-2 text-xs font-medium"
            >
              {subTesting ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Play className="h-3.5 w-3.5" />
              )}
              {t("测试连通性")}
            </button>
          </div>
        </form>
      </Card>

      {/* Koipy Compat Server Card */}
      <Card
        title={
          <span className="inline-flex flex-wrap items-center gap-2">
            <Radio className="h-4 w-4 shrink-0 text-[var(--brand)]" />
            {t("Koipy 兼容服务端入口")}
            <Badge tone={settings.runtime?.compat_running ? "ok" : "neutral"}>
              {settings.runtime?.compat_running ? t("监听中") : t("未启用")}
            </Badge>
          </span>
        }
        subtitle={t("对外暴露 MiaoSpeed 兼容 WebSocket 服务端，供 Koipy / Miaospeed 客户端接入。")}
      >
        {settings.runtime?.compat_error && (
          <AlertBanner tone="bad" className="mb-4">
            {settings.runtime.compat_error}
          </AlertBanner>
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
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>
                {t("共享 Token")}
                {settings.compat?.has_token && (
                  <span className="ml-1 font-normal text-[var(--muted)]">
                    ({settings.compat.token_hint})
                  </span>
                )}
              </span>
              <input
                type="password"
                value={compat.token || ""}
                onChange={(e) =>
                  setCompat((p) => ({ ...p, token: e.target.value }))
                }
                placeholder={
                  settings.compat?.has_token
                    ? t("留空保持不变")
                    : t("设置访问密钥")
                }
                className="field-input font-mono"
              />
            </label>
          </div>

          <div className="rounded-xl border border-[var(--line)]">
            <button
              type="button"
              onClick={() => setCompatAdv((v) => !v)}
              className="flex w-full items-center justify-between px-3.5 py-2.5 text-xs font-medium text-[var(--ink-2)]"
            >
              <span>{t("高级选项（Build Token / 绑定后端 / 上传开关）")}</span>
              {compatAdv ? (
                <ChevronUp className="h-4 w-4" />
              ) : (
                <ChevronDown className="h-4 w-4" />
              )}
            </button>
            {compatAdv && (
              <div className="space-y-3 border-t border-[var(--line)] p-3.5">
                <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
                  <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span>
                      Build Token
                      {settings.compat?.has_build_token && (
                        <span className="ml-1 font-normal text-[var(--muted)]">
                          ({settings.compat.build_token_hint})
                        </span>
                      )}
                    </span>
                    <input
                      type="password"
                      value={compat.build_token || ""}
                      onChange={(e) =>
                        setCompat((p) => ({ ...p, build_token: e.target.value }))
                      }
                      placeholder={t("留空保持不变")}
                      className="field-input font-mono"
                    />
                  </label>
                  <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("绑定的执行节点")}</span>
                    <Select
                      ariaLabel={t("绑定的执行节点")}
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

          <button
            type="submit"
            disabled={compatSaving}
            className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
          >
            {compatSaving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
            {t("保存兼容入口")}
          </button>
        </form>
      </Card>
    </div>
  );
}
