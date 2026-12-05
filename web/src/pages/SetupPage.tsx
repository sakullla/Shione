import React, { useState } from "react";
import { Check, Globe, Loader2, Moon, Shield, Sparkles, Sun } from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { apiPost } from "@/lib/api";
import type { SetupStatus } from "@/types/api";

const RETENTION_PRESETS = [
  { days: 7, label: "7 天（推荐）", desc: "自动清理过期测试记录" },
  { days: 30, label: "30 天", desc: "保留近一个月的检测报告" },
  { days: 0, label: "零存留", desc: "仅内存临时查看，不落盘" },
  { days: -1, label: "永久保留", desc: "不自动清理历史记录" },
];

export function SetupPage({ info }: { info: SetupStatus }) {
  const { enterWorkspace, theme, toggleTheme, lang, toggleLang } = useApp();
  const [username, setUsername] = useState("admin");
  const [name, setName] = useState("");
  const [password, setPassword] = useState("");
  const [confirmPwd, setConfirmPwd] = useState("");
  const [selectedPresets, setSelectedPresets] = useState<string[]>(() =>
    (info.target_presets || []).map((p) => p.id)
  );
  const [selectedProbePacks, setSelectedProbePacks] = useState<string[]>([]);
  const [retentionDays, setRetentionDays] = useState<number>(
    info.retention_days ?? 7
  );
  const [tgToken, setTgToken] = useState("");
  const [substoreUrl, setSubstoreUrl] = useState("");
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");

  function togglePreset(id: string) {
    setSelectedPresets((prev) =>
      prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]
    );
  }

  function toggleProbePack(id: string) {
    setSelectedProbePacks((prev) =>
      prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]
    );
  }

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError("");
    if (password.length < 8) {
      setError(t("密码长度需至少 8 位。"));
      return;
    }
    if (password !== confirmPwd) {
      setError(t("两次输入的密码不一致。"));
      return;
    }
    setSubmitting(true);
    try {
      const payload: Record<string, unknown> = {
        username: username.trim(),
        name: name.trim(),
        password,
        preset_ids: selectedPresets,
        probe_preset_ids: selectedProbePacks,
        retention_days: retentionDays,
      };
      if (tgToken.trim()) {
        payload.telegram = { token: tgToken.trim() };
      }
      if (substoreUrl.trim()) {
        payload.substore = {
          base_url: substoreUrl.trim(),
          target: "ClashMeta",
          timeout_seconds: 30,
        };
      }
      await apiPost("/v1/setup/complete", payload);
      await enterWorkspace();
    } catch (err) {
      setError(err instanceof Error ? err.message : t("初始化失败，请检查配置。"));
    } finally {
      setSubmitting(false);
    }
  }

  return (
    <div className="min-h-screen bg-[var(--bg)] px-4 py-8 sm:py-12">
      <div className="mx-auto max-w-2xl">
        <div className="mb-6 flex items-center justify-between">
          <div className="flex items-center gap-3">
            <img
              src="/assets/mark.svg"
              alt=""
              width={36}
              height={36}
              className="h-9 w-9 rounded-xl"
            />
            <div>
              <h1 className="text-lg font-bold tracking-tight text-[var(--ink)]">
                {t("初始化汐音实例")}
              </h1>
              <p className="text-xs text-[var(--muted)]">
                {t("创建首位管理员账号并选择推荐检测预设，完成即可开测。")}
              </p>
            </div>
          </div>
          <div className="flex items-center gap-1.5">
            <button
              type="button"
              onClick={toggleLang}
              className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium"
            >
              <Globe className="h-3.5 w-3.5" />
              {lang === "en" ? "中文" : "EN"}
            </button>
            <button
              type="button"
              onClick={toggleTheme}
              aria-label={theme === "dark" ? t("切换到浅色") : t("切换到深色")}
              className="btn-ghost rounded-lg p-2"
            >
              {theme === "dark" ? (
                <Sun className="h-4 w-4" />
              ) : (
                <Moon className="h-4 w-4" />
              )}
            </button>
          </div>
        </div>

        <form onSubmit={onSubmit} className="space-y-5">
          {/* Step 1: Admin account */}
          <section className="card-surface rounded-2xl p-5">
            <h2 className="text-sm font-semibold text-[var(--ink)]">
              1. {t("管理员账号")}
            </h2>
            <div className="mt-4 grid grid-cols-1 gap-3.5 sm:grid-cols-2">
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("登录用户名")}</span>
                <input
                  type="text"
                  required
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                  className="field-input"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("显示名称（可选）")}</span>
                <input
                  type="text"
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                  placeholder={t("默认与用户名相同")}
                  className="field-input"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("密码（至少 8 位）")}</span>
                <input
                  type="password"
                  required
                  minLength={8}
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  className="field-input"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("确认密码")}</span>
                <input
                  type="password"
                  required
                  minLength={8}
                  value={confirmPwd}
                  onChange={(e) => setConfirmPwd(e.target.value)}
                  className="field-input"
                />
              </label>
            </div>
          </section>

          {/* Step 2: Target presets */}
          {(info.target_presets || []).length > 0 && (
            <section className="card-surface rounded-2xl p-5">
              <div className="flex items-center gap-2">
                <Sparkles className="h-4 w-4 text-[var(--brand)]" />
                <h2 className="text-sm font-semibold text-[var(--ink)]">
                  2. {t("推荐检测目标")}
                </h2>
              </div>
              <div className="mt-3 grid grid-cols-1 gap-2.5 sm:grid-cols-3">
                {(info.target_presets || []).map((preset) => {
                  const active = selectedPresets.includes(preset.id);
                  return (
                    <button
                      key={preset.id}
                      type="button"
                      aria-pressed={active}
                      onClick={() => togglePreset(preset.id)}
                      className={`flex flex-col items-start rounded-xl border p-3.5 text-left transition-all ${
                        active
                          ? "border-[var(--brand)] bg-[var(--brand-soft)]"
                          : "border-[var(--line)] bg-[var(--surface)] hover:border-[var(--line-strong)]"
                      }`}
                    >
                      <div className="flex w-full items-center justify-between gap-2">
                        <span className="text-sm font-medium text-[var(--ink)]">
                          {preset.name}
                        </span>
                        {active && (
                          <Check className="h-4 w-4 shrink-0 text-[var(--brand-ink)]" />
                        )}
                      </div>
                      <p className="mt-1 text-xs leading-relaxed text-[var(--muted)]">
                        {preset.description}
                      </p>
                    </button>
                  );
                })}
              </div>
            </section>
          )}

          {/* Optional probe packs */}
          {(info.probe_preset_packs || []).length > 0 && (
            <section className="card-surface rounded-2xl p-5">
              <h2 className="text-sm font-semibold text-[var(--ink)]">
                3. {t("可选区域流媒体 / AI 预设包")}
              </h2>
              <p className="mt-1 text-xs text-[var(--muted)]">
                {t("按需勾选，初始化后也可随时在后台「检测能力」调整。")}
              </p>
              <div className="mt-3 flex flex-wrap gap-2">
                {(info.probe_preset_packs || []).map((pack) => {
                  const active = selectedProbePacks.includes(pack.id);
                  return (
                    <button
                      key={pack.id}
                      type="button"
                      aria-pressed={active}
                      onClick={() => toggleProbePack(pack.id)}
                      className={`rounded-full border px-3 py-1.5 text-xs font-medium transition-colors ${
                        active
                          ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                          : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:bg-[var(--surface-2)]"
                      }`}
                    >
                      {pack.name} ({pack.probes.length})
                    </button>
                  );
                })}
              </div>
            </section>
          )}

          {/* Retention */}
          <section className="card-surface rounded-2xl p-5">
            <div className="flex items-center gap-2">
              <Shield className="h-4 w-4 text-[var(--brand)]" />
              <h2 className="text-sm font-semibold text-[var(--ink)]">
                4. {t("测试记录留存策略")}
              </h2>
            </div>
            <div className="mt-3 grid grid-cols-2 gap-2.5 sm:grid-cols-4">
              {RETENTION_PRESETS.map((item) => {
                const active = retentionDays === item.days;
                return (
                  <button
                    key={item.days}
                    type="button"
                    aria-pressed={active}
                    onClick={() => setRetentionDays(item.days)}
                    className={`rounded-xl border p-3 text-left transition-all ${
                      active
                        ? "border-[var(--brand)] bg-[var(--brand-soft)]"
                        : "border-[var(--line)] hover:border-[var(--line-strong)]"
                    }`}
                  >
                    <div className="text-sm font-medium text-[var(--ink)]">
                      {t(item.label)}
                    </div>
                    <div className="mt-0.5 text-[11px] text-[var(--muted)]">
                      {t(item.desc)}
                    </div>
                  </button>
                );
              })}
            </div>
          </section>

          {/* Optional Integrations */}
          <section className="card-surface rounded-2xl p-5">
            <h2 className="text-sm font-semibold text-[var(--ink)]">
              5. {t("可选集成（可跳过）")}
            </h2>
            <div className="mt-3 grid grid-cols-1 gap-3.5 sm:grid-cols-2">
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>Telegram Bot Token</span>
                <input
                  type="password"
                  value={tgToken}
                  onChange={(e) => setTgToken(e.target.value)}
                  placeholder="123456:ABC..."
                  className="field-input"
                />
              </label>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>Sub-Store URL</span>
                <input
                  type="url"
                  value={substoreUrl}
                  onChange={(e) => setSubstoreUrl(e.target.value)}
                  placeholder="http://127.0.0.1:3001"
                  className="field-input"
                />
              </label>
            </div>
          </section>

          {error && (
            <div
              role="alert"
              className="rounded-xl border border-[var(--bad-line)] bg-[var(--bad-soft)] px-4 py-3 text-sm text-[var(--bad)]"
            >
              {error}
            </div>
          )}

          <button
            type="submit"
            disabled={submitting}
            className="btn-primary flex w-full items-center justify-center gap-2 rounded-xl px-5 py-3 text-sm font-semibold"
          >
            {submitting && <Loader2 className="h-4 w-4 animate-spin" />}
            {t("完成初始化并进入工作台")}
          </button>
        </form>
      </div>
    </div>
  );
}
