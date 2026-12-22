import React, { useMemo, useState } from "react";
import {
  ArrowLeft,
  ArrowRight,
  Check,
  CheckCircle2,
  Eye,
  EyeOff,
  Loader2,
  Moon,
  Shield,
  Sparkles,
  Sun,
} from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { apiPost } from "@/lib/api";
import { retentionLabel } from "@/lib/format";
import { AlertBanner, Badge } from "@/components/ui";
import type { SetupStatus } from "@/types/api";

const RETENTION_PRESETS = [
  { days: 7, label: "7 天（推荐）", desc: "自动清理过期测试记录" },
  { days: 30, label: "30 天", desc: "保留近一个月的检测报告" },
  { days: 0, label: "零存留", desc: "仅内存临时查看，不落盘" },
  { days: -1, label: "永久保留", desc: "不自动清理历史记录" },
];

type WizardStepId = "account" | "presets" | "retention" | "confirm";

export function SetupPage({ info }: { info: SetupStatus }) {
  const { enterWorkspace, theme, toggleTheme, lang, toggleLang } = useApp();

  // Step 1: Admin account
  const [username, setUsername] = useState("admin");
  const [name, setName] = useState("");
  const [password, setPassword] = useState("");
  const [confirmPwd, setConfirmPwd] = useState("");
  const [showPwd, setShowPwd] = useState(false);
  const [accountTouched, setAccountTouched] = useState(false);

  // Step 2: Targets & probe packs
  const [selectedPresets, setSelectedPresets] = useState<string[]>(() =>
    (info.target_presets || [])
      .filter((p) => p.id !== "quality_nat")
      .map((p) => p.id)
  );
  const [expandedPresetUrls, setExpandedPresetUrls] = useState<
    Record<string, boolean>
  >({});
  const recommendedProbePackIds = useMemo(
    () =>
      (info.probe_preset_packs || [])
        .filter((p) => p.recommended || p.id === "featured_unlock")
        .map((p) => p.id),
    [info.probe_preset_packs]
  );
  const [selectedProbePacks, setSelectedProbePacks] = useState<string[]>(() =>
    (info.probe_preset_packs || [])
      .filter((p) => p.recommended || p.id === "featured_unlock")
      .map((p) => p.id)
  );

  // Step 3: Retention
  const [retentionDays, setRetentionDays] = useState<number>(
    info.retention_days ?? 7
  );

  // Step 4: Optional integrations
  const [tgToken, setTgToken] = useState("");
  const [substoreUrl, setSubstoreUrl] = useState("");

  // Wizard state
  const [stepIdx, setStepIdx] = useState(0);
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState("");

  const hasTargets = (info.target_presets || []).length > 0;
  const hasProbes = (info.probe_preset_packs || []).length > 0;

  const trimmedUsername = username.trim();
  const usernameInvalid = trimmedUsername.length === 0;
  const passwordTooShort = password.length > 0 && password.length < 8;
  const passwordMissing = password.length === 0;
  const passwordMismatch = confirmPwd.length > 0 && password !== confirmPwd;
  const confirmMissing = confirmPwd.length === 0;
  const accountReady =
    !usernameInvalid && password.length >= 8 && password === confirmPwd;

  const steps = useMemo(() => {
    const list: { id: WizardStepId; label: string; done: boolean }[] = [
      { id: "account", label: t("管理员账号"), done: accountReady },
    ];
    if (hasTargets || hasProbes) {
      list.push({
        id: "presets",
        label: t("检测预设"),
        done: selectedPresets.length > 0 || selectedProbePacks.length > 0,
      });
    }
    list.push({
      id: "retention",
      label: t("留存策略"),
      done: true,
    });
    list.push({
      id: "confirm",
      label: t("集成与确认"),
      done: Boolean(tgToken.trim() || substoreUrl.trim()),
    });
    return list;
  }, [
    lang,
    accountReady,
    hasTargets,
    hasProbes,
    selectedPresets.length,
    selectedProbePacks.length,
    tgToken,
    substoreUrl,
  ]);

  const currentStep = steps[Math.min(stepIdx, steps.length - 1)];
  const isFirstStep = stepIdx === 0;
  const isLastStep = stepIdx === steps.length - 1;

  function validateAccountStep(): string {
    if (usernameInvalid) return t("请输入管理员登录用户名。");
    if (password.length < 8) return t("密码长度需至少 8 位。");
    if (password !== confirmPwd) return t("两次输入的密码不一致。");
    return "";
  }

  function goToStep(nextIdx: number) {
    setError("");
    if (nextIdx > 0 && !accountReady) {
      setAccountTouched(true);
      setError(validateAccountStep());
      setStepIdx(0);
      return;
    }
    setStepIdx(Math.max(0, Math.min(steps.length - 1, nextIdx)));
  }

  function handleNext() {
    setError("");
    if (currentStep.id === "account") {
      setAccountTouched(true);
      const msg = validateAccountStep();
      if (msg) {
        setError(msg);
        return;
      }
    }
    if (!isLastStep) {
      setStepIdx((prev) => Math.min(steps.length - 1, prev + 1));
    }
  }

  function handlePrev() {
    setError("");
    if (!isFirstStep) {
      setStepIdx((prev) => Math.max(0, prev - 1));
    }
  }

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

  async function completeSetup(skipIntegrations = false) {
    if (submitting) return;
    setError("");
    setAccountTouched(true);
    const accountErr = validateAccountStep();
    if (accountErr) {
      setError(accountErr);
      setStepIdx(0);
      return;
    }

    setSubmitting(true);
    try {
      const payload: Record<string, unknown> = {
        username: trimmedUsername,
        name: name.trim(),
        password,
        preset_ids: selectedPresets,
        probe_preset_ids: selectedProbePacks,
        retention_days: retentionDays,
      };
      if (!skipIntegrations) {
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
      }
      await apiPost("/v1/setup/complete", payload);
      await enterWorkspace();
    } catch (err) {
      setError(
        err instanceof Error ? err.message : t("初始化失败，请检查配置。")
      );
    } finally {
      setSubmitting(false);
    }
  }

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    if (!isLastStep) {
      handleNext();
      return;
    }
    await completeSetup(false);
  }

  const selectedPresetNames = (info.target_presets || [])
    .filter((p) => selectedPresets.includes(p.id))
    .map((p) => p.name);
  const selectedPackNames = (info.probe_preset_packs || [])
    .filter((p) => selectedProbePacks.includes(p.id))
    .map((p) => p.name);

  return (
    <div className="relative min-h-[100dvh] overflow-hidden bg-[var(--bg)] px-4 py-8 sm:py-12">
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-x-0 top-0 h-56 opacity-35"
        style={{
          background:
            "radial-gradient(60% 100% at 50% 0%, var(--brand-soft), transparent 72%)",
        }}
      />
      <div className="relative z-10 mx-auto max-w-[760px]">
        {/* Top brand & utility header */}
        <div className="mb-6 flex items-center justify-between gap-3">
          <div className="flex items-center gap-3">
            <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-xl border border-[var(--line-strong)] bg-[var(--surface)] shadow-[var(--shadow-xs)]">
              <img
                src="/assets/mark.svg"
                alt=""
                width={26}
                height={26}
                className="h-6.5 w-6.5 rounded-md"
              />
            </div>
            <div>
              <h1 className="text-lg font-semibold tracking-tight text-[var(--ink)] sm:text-xl">
                {t("初始化汐音实例")}
              </h1>
              <p className="mt-0.5 text-xs text-[var(--muted)]">
                {t("创建首位管理员账号并选择推荐检测预设，完成即可开测。")}
              </p>
            </div>
          </div>
          <div className="flex shrink-0 items-center gap-1">
            <button
              type="button"
              onClick={toggleLang}
              className="btn-ghost inline-flex h-8 items-center rounded-lg px-2.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
            >
              {lang === "en" ? "中文" : "EN"}
            </button>
            <button
              type="button"
              onClick={toggleTheme}
              aria-label={theme === "dark" ? t("切换到浅色") : t("切换到深色")}
              className="btn-ghost inline-flex h-8 w-8 items-center justify-center rounded-lg text-[var(--muted)] hover:text-[var(--ink)]"
            >
              {theme === "dark" ? (
                <Sun className="h-4 w-4" />
              ) : (
                <Moon className="h-4 w-4" />
              )}
            </button>
          </div>
        </div>

        {/* Modern Stepper Indicator */}
        <nav
          aria-label={t("初始化步骤")}
          className="card-surface mb-5 rounded-xl p-1.5"
        >
          <ol className="grid grid-cols-2 gap-1 sm:flex sm:items-center">
            {steps.map((st, idx) => {
              const active = idx === stepIdx;
              const passed = idx < stepIdx && st.done;
              const blocked = idx > 0 && !accountReady;
              return (
                <li key={st.id} className="flex min-w-0 flex-1 items-center">
                  <button
                    type="button"
                    aria-current={active ? "step" : undefined}
                    onClick={() => goToStep(idx)}
                    className={`inline-flex w-full items-center justify-center gap-2 rounded-lg px-3 py-2 text-xs font-medium transition-colors ${
                      active
                        ? "bg-[var(--surface-2)] font-semibold text-[var(--ink)]"
                        : blocked
                          ? "text-[var(--muted)] opacity-55 hover:opacity-80"
                          : "text-[var(--muted)] hover:bg-[var(--surface-2)]/60 hover:text-[var(--ink)]"
                    }`}
                  >
                    <span
                      className={`flex h-5 w-5 shrink-0 items-center justify-center rounded-full text-[11px] font-semibold tabular-nums ${
                        passed
                          ? "bg-[var(--ok)] text-white"
                          : active
                            ? "bg-[var(--brand)] text-[var(--brand-on)]"
                            : "bg-[var(--surface-3)] text-[var(--muted)]"
                      }`}
                    >
                      {passed ? <Check className="h-3 w-3" /> : idx + 1}
                    </span>
                    <span className="truncate">{st.label}</span>
                  </button>
                </li>
              );
            })}
          </ol>
          <div className="mt-1.5 h-1 w-full overflow-hidden rounded-full bg-[var(--surface-2)]">
            <div
              className="tide-progress-bar h-full rounded-full"
              style={{
                width: `${Math.round(((stepIdx + 1) / steps.length) * 100)}%`,
              }}
            />
          </div>
        </nav>

        <form onSubmit={onSubmit} noValidate className="space-y-4">
          {/* Step 1: Admin Account with Inline Real-time Validation */}
          {currentStep.id === "account" && (
            <section className="card-surface rounded-xl p-5">
              <div className="flex items-start justify-between gap-2">
                <div>
                  <h2 className="text-base font-semibold tracking-tight text-[var(--ink)]">
                    {t("创建管理员账号")}
                  </h2>
                  <p className="mt-1 text-xs text-[var(--muted)]">
                    {t("用于登录管理后台、配置测速后端与分配成员配额。")}
                  </p>
                </div>
                <Badge tone={accountReady ? "ok" : "neutral"}>
                  {t("步骤 {0}/{1}", stepIdx + 1, steps.length)}
                </Badge>
              </div>

              <div className="mt-5 grid grid-cols-1 gap-4 sm:grid-cols-2">
                <div className="space-y-1">
                  <label
                    htmlFor="setup-username"
                    className="block text-xs font-medium text-[var(--ink-2)]"
                  >
                    {t("登录用户名")}
                  </label>
                  <input
                    id="setup-username"
                    type="text"
                    required
                    autoComplete="username"
                    autoCapitalize="off"
                    spellCheck={false}
                    aria-invalid={accountTouched && usernameInvalid}
                    value={username}
                    onChange={(e) => {
                      setUsername(e.target.value);
                      if (error) setError("");
                    }}
                    className="field-input"
                  />
                  {accountTouched && usernameInvalid && (
                    <p className="text-[11px] text-[var(--bad)]">
                      {t("请输入管理员登录用户名。")}
                    </p>
                  )}
                </div>

                <div className="space-y-1">
                  <label
                    htmlFor="setup-name"
                    className="block text-xs font-medium text-[var(--ink-2)]"
                  >
                    {t("显示名称（可选）")}
                  </label>
                  <input
                    id="setup-name"
                    type="text"
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                    placeholder={t("默认与用户名相同")}
                    className="field-input"
                  />
                </div>

                <div className="space-y-1.5">
                  <label
                    htmlFor="setup-password"
                    className="block text-xs font-medium text-[var(--ink-2)]"
                  >
                    {t("密码（至少 8 位）")}
                  </label>
                  <div className="relative">
                    <input
                      id="setup-password"
                      type={showPwd ? "text" : "password"}
                      autoComplete="new-password"
                      required
                      minLength={8}
                      aria-invalid={
                        passwordTooShort || (accountTouched && passwordMissing)
                      }
                      value={password}
                      onChange={(e) => {
                        setPassword(e.target.value);
                        if (error) setError("");
                      }}
                      className="field-input pr-16"
                    />
                    <button
                      type="button"
                      aria-pressed={showPwd}
                      aria-label={showPwd ? t("隐藏") : t("显示")}
                      onClick={() => setShowPwd((v) => !v)}
                      className="absolute right-1.5 top-1/2 inline-flex -translate-y-1/2 items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                    >
                      {showPwd ? (
                        <>
                          <EyeOff className="h-3.5 w-3.5" />
                          <span>{t("隐藏")}</span>
                        </>
                      ) : (
                        <>
                          <Eye className="h-3.5 w-3.5" />
                          <span>{t("显示")}</span>
                        </>
                      )}
                    </button>
                  </div>
                  {passwordTooShort || (accountTouched && passwordMissing) ? (
                    <p className="text-xs text-[var(--bad)]">
                      {t("密码长度需至少 8 位。")}
                    </p>
                  ) : password.length >= 8 ? (
                    <p className="inline-flex items-center gap-1 text-xs text-[var(--ok)]">
                      <CheckCircle2 className="h-3.5 w-3.5" />
                      {t("密码长度符合要求")}
                    </p>
                  ) : null}
                </div>

                <div className="space-y-1.5">
                  <label
                    htmlFor="setup-confirm"
                    className="block text-xs font-medium text-[var(--ink-2)]"
                  >
                    {t("确认密码")}
                  </label>
                  <div className="relative">
                    <input
                      id="setup-confirm"
                      type={showPwd ? "text" : "password"}
                      autoComplete="new-password"
                      required
                      minLength={8}
                      aria-invalid={
                        passwordMismatch || (accountTouched && confirmMissing)
                      }
                      value={confirmPwd}
                      onChange={(e) => {
                        setConfirmPwd(e.target.value);
                        if (error) setError("");
                      }}
                      className="field-input pr-16"
                    />
                    <button
                      type="button"
                      aria-pressed={showPwd}
                      aria-label={showPwd ? t("隐藏") : t("显示")}
                      onClick={() => setShowPwd((v) => !v)}
                      className="absolute right-1.5 top-1/2 inline-flex -translate-y-1/2 items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--ink)]"
                    >
                      {showPwd ? (
                        <>
                          <EyeOff className="h-3.5 w-3.5" />
                          <span>{t("隐藏")}</span>
                        </>
                      ) : (
                        <>
                          <Eye className="h-3.5 w-3.5" />
                          <span>{t("显示")}</span>
                        </>
                      )}
                    </button>
                  </div>
                  {passwordMismatch ? (
                    <p className="text-xs text-[var(--bad)]">
                      {t("两次输入的密码不一致。")}
                    </p>
                  ) : confirmPwd.length >= 8 && password === confirmPwd ? (
                    <p className="inline-flex items-center gap-1 text-xs text-[var(--ok)]">
                      <CheckCircle2 className="h-3.5 w-3.5" />
                      {t("密码输入一致")}
                    </p>
                  ) : null}
                </div>
              </div>
            </section>
          )}

          {/* Step 2: Recommended Targets & Regional Probe Packs */}
          {currentStep.id === "presets" && (
            <section className="card-surface space-y-5 rounded-xl p-5">
              <div className="flex items-start justify-between gap-2">
                <div>
                  <h2 className="inline-flex items-center gap-1.5 text-base font-semibold tracking-tight text-[var(--ink)]">
                    <Sparkles className="h-4 w-4 text-[var(--brand)]" />
                    {t("检测目标与区域预设")}
                  </h2>
                  <p className="mt-1 text-xs text-[var(--muted)]">
                    {t(
                      "下方透明列示每组预设包含的具体外部探测地址，仅在您明确勾选后才会启用。"
                    )}
                  </p>
                </div>
                <Badge tone="neutral">
                  {t("步骤 {0}/{1}", stepIdx + 1, steps.length)}
                </Badge>
              </div>

              {hasTargets && (
                <div className="space-y-2.5">
                  <div className="text-xs font-semibold text-[var(--ink-2)]">
                    {t("推荐检测目标")}
                  </div>
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    {(info.target_presets || []).map((preset) => {
                      const active = selectedPresets.includes(preset.id);
                      const expanded = Boolean(expandedPresetUrls[preset.id]);
                      const visibleTargets = expanded
                        ? preset.targets
                        : preset.targets.slice(0, 3);
                      const hasMore = preset.targets.length > 3;
                      return (
                        <div
                          key={preset.id}
                          className={`flex flex-col justify-between rounded-xl border p-3.5 transition-all ${
                            active
                              ? "border-[var(--brand)] bg-[var(--brand-soft)]/60"
                              : "border-[var(--line)] bg-[var(--surface)] hover:border-[var(--line-strong)]"
                          }`}
                        >
                          <button
                            type="button"
                            aria-pressed={active}
                            onClick={() => togglePreset(preset.id)}
                            className="flex w-full flex-col items-start text-left"
                          >
                            <div className="flex w-full items-center justify-between gap-2">
                              <span className="flex flex-wrap items-center gap-1.5 text-sm font-medium text-[var(--ink)]">
                                <span>{preset.name}</span>
                                {preset.id === "quality_nat" && (
                                  <span className="rounded bg-[var(--surface-2)] px-1.5 py-0.5 text-[10px] font-medium text-[var(--muted)]">
                                    {t("可选")}
                                  </span>
                                )}
                              </span>
                              <span
                                className={`flex h-5 w-5 shrink-0 items-center justify-center rounded-md border ${
                                  active
                                    ? "border-[var(--brand)] bg-[var(--brand)] text-[var(--brand-on)]"
                                    : "border-[var(--line-strong)] bg-[var(--surface)]"
                                }`}
                              >
                                {active && <Check className="h-3.5 w-3.5" />}
                              </span>
                            </div>
                            <p className="mt-1 text-xs leading-relaxed text-[var(--muted)]">
                              {preset.description}
                            </p>
                          </button>

                          {preset.targets && preset.targets.length > 0 && (
                            <div className="mt-2.5 border-t border-[var(--line)]/70 pt-2">
                              <ul className="space-y-0.5 font-mono text-[10px] text-[var(--ink-2)]">
                                {visibleTargets.map((tg, i) => (
                                  <li
                                    key={i}
                                    className="truncate"
                                    title={tg.url}
                                  >
                                    <span className="text-[var(--muted)]">
                                      [{tg.service || tg.purpose}]
                                    </span>{" "}
                                    {tg.url}
                                  </li>
                                ))}
                              </ul>
                              {hasMore && (
                                <button
                                  type="button"
                                  onClick={() =>
                                    setExpandedPresetUrls((prev) => ({
                                      ...prev,
                                      [preset.id]: !prev[preset.id],
                                    }))
                                  }
                                  className="mt-1 text-[11px] font-medium text-[var(--brand-ink)] hover:underline"
                                >
                                  {expanded
                                    ? t("收起地址列表")
                                    : t(
                                        "查看全部 {0} 个探测地址",
                                        preset.targets.length
                                      )}
                                </button>
                              )}
                            </div>
                          )}
                        </div>
                      );
                    })}
                  </div>
                </div>
              )}

              {hasProbes && (
                <div className="space-y-3 border-t border-[var(--line)] pt-4">
                  <div className="flex flex-wrap items-start justify-between gap-2">
                    <div>
                      <div className="text-xs font-semibold text-[var(--ink-2)]">
                        {t("流媒体与 AI 预设探测包")}
                      </div>
                      <p className="mt-0.5 text-[11px] text-[var(--muted)]">
                        {t(
                          "已默认预选精选高频解锁包，可一键取消或按需增选其他区域包；初始化后随时可在后台「检测能力」调整。"
                        )}
                      </p>
                    </div>
                    <div className="flex shrink-0 items-center gap-1.5">
                      {selectedProbePacks.length > 0 ? (
                        <button
                          type="button"
                          onClick={() => setSelectedProbePacks([])}
                          className="btn-ghost rounded-lg px-2.5 py-1 text-[11px] font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                        >
                          {t("一键取消预设包")}
                        </button>
                      ) : (
                        recommendedProbePackIds.length > 0 && (
                          <button
                            type="button"
                            onClick={() =>
                              setSelectedProbePacks([...recommendedProbePackIds])
                            }
                            className="btn-ghost rounded-lg px-2.5 py-1 text-[11px] font-medium text-[var(--brand-ink)]"
                          >
                            {t("恢复推荐预选")}
                          </button>
                        )
                      )}
                    </div>
                  </div>

                  {/* Highlighted Recommended Pack(s) */}
                  {(info.probe_preset_packs || [])
                    .filter(
                      (pack) => pack.recommended || pack.id === "featured_unlock"
                    )
                    .map((pack) => {
                      const active = selectedProbePacks.includes(pack.id);
                      return (
                        <div
                          key={pack.id}
                          className={`rounded-xl border p-3.5 transition-all ${
                            active
                              ? "border-[var(--brand)] bg-[var(--brand-soft)]/70"
                              : "border-[var(--line-strong)] bg-[var(--surface)] hover:border-[var(--brand-line)]"
                          }`}
                        >
                          <button
                            type="button"
                            aria-pressed={active}
                            onClick={() => toggleProbePack(pack.id)}
                            className="flex w-full items-start justify-between gap-3 text-left"
                          >
                            <div className="min-w-0 flex-1">
                              <div className="flex flex-wrap items-center gap-1.5">
                                <span className="text-sm font-semibold text-[var(--ink)]">
                                  {pack.name}
                                </span>
                                <Badge tone="brand">{t("默认推荐")}</Badge>
                                <Badge tone="neutral" className="tabular-nums">
                                  {t("{0} 项探测", pack.probes.length)}
                                </Badge>
                              </div>
                              {pack.description && (
                                <p className="mt-1 text-xs leading-relaxed text-[var(--muted)]">
                                  {pack.description}
                                </p>
                              )}
                              <div className="mt-2 flex flex-wrap gap-1">
                                {pack.probes.map((probe) => (
                                  <span
                                    key={probe.id}
                                    className="rounded-md border border-[var(--line)] bg-[var(--surface)]/90 px-2 py-0.5 text-[11px] font-medium text-[var(--ink-2)]"
                                  >
                                    {probe.name}
                                  </span>
                                ))}
                              </div>
                            </div>
                            <span
                              className={`mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-md border ${
                                active
                                  ? "border-[var(--brand)] bg-[var(--brand)] text-[var(--brand-on)]"
                                  : "border-[var(--line-strong)] bg-[var(--surface)]"
                              }`}
                            >
                              {active && <Check className="h-3.5 w-3.5" />}
                            </span>
                          </button>
                        </div>
                      );
                    })}

                  {/* Additional Regional / Category Packs */}
                  <div className="flex flex-wrap gap-2">
                    {(info.probe_preset_packs || [])
                      .filter(
                        (pack) =>
                          !pack.recommended && pack.id !== "featured_unlock"
                      )
                      .map((pack) => {
                        const active = selectedProbePacks.includes(pack.id);
                        return (
                          <button
                            key={pack.id}
                            type="button"
                            aria-pressed={active}
                            onClick={() => toggleProbePack(pack.id)}
                            className={`inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors ${
                              active
                                ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:bg-[var(--surface-2)]"
                            }`}
                          >
                            {active && <Check className="h-3 w-3" />}
                            <span>
                              {pack.name} ({pack.probes.length})
                            </span>
                          </button>
                        );
                      })}
                  </div>
                </div>
              )}
            </section>
          )}

          {/* Step 3: Retention Policy */}
          {currentStep.id === "retention" && (
            <section className="card-surface space-y-4 rounded-xl p-5">
              <div className="flex items-start justify-between gap-2">
                <div>
                  <h2 className="inline-flex items-center gap-1.5 text-base font-semibold tracking-tight text-[var(--ink)]">
                    <Shield className="h-4 w-4 text-[var(--brand)]" />
                    {t("测试记录留存策略")}
                  </h2>
                  <p className="mt-1 text-xs text-[var(--muted)]">
                    {t("控制检测报告在数据库中的保留周期，初始化后可随时调整。")}
                  </p>
                </div>
                <Badge tone="neutral">
                  {t("步骤 {0}/{1}", stepIdx + 1, steps.length)}
                </Badge>
              </div>

              <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-2">
                {RETENTION_PRESETS.map((item) => {
                  const active = retentionDays === item.days;
                  return (
                    <button
                      key={item.days}
                      type="button"
                      aria-pressed={active}
                      onClick={() => setRetentionDays(item.days)}
                      className={`flex items-start justify-between gap-3 rounded-xl border p-3.5 text-left transition-all ${
                        active
                          ? "border-[var(--brand)] bg-[var(--brand-soft)]/70"
                          : "border-[var(--line)] bg-[var(--surface)] hover:border-[var(--line-strong)]"
                      }`}
                    >
                      <div>
                        <div className="text-sm font-medium text-[var(--ink)]">
                          {t(item.label)}
                        </div>
                        <div className="mt-0.5 text-xs text-[var(--muted)]">
                          {t(item.desc)}
                        </div>
                      </div>
                      <span
                        className={`mt-0.5 flex h-5 w-5 shrink-0 items-center justify-center rounded-full border ${
                          active
                            ? "border-[var(--brand)] bg-[var(--brand)] text-[var(--brand-on)]"
                            : "border-[var(--line-strong)] bg-[var(--surface)]"
                        }`}
                      >
                        {active && <Check className="h-3 w-3" />}
                      </span>
                    </button>
                  );
                })}
              </div>

              {retentionDays === 0 && (
                <AlertBanner tone="warn">
                  {t(
                    "零存留模式下，任务报告仅保留在内存中供临时查看与导出，不写入数据库历史记录，也不会持久化订阅趋势数据。"
                  )}
                </AlertBanner>
              )}
            </section>
          )}

          {/* Step 4: Optional Integrations & Final Review */}
          {currentStep.id === "confirm" && (
            <section className="card-surface space-y-5 rounded-xl p-5">
              <div className="flex items-start justify-between gap-2">
                <div>
                  <h2 className="text-base font-semibold tracking-tight text-[var(--ink)]">
                    {t("可选集成与完成确认")}
                  </h2>
                  <p className="mt-1 text-xs text-[var(--muted)]">
                    {t("可先跳过集成配置，初始化完成后随时在管理控制台补充。")}
                  </p>
                </div>
                <Badge tone="brand">
                  {t("步骤 {0}/{1}", stepIdx + 1, steps.length)}
                </Badge>
              </div>

              <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>Telegram Bot Token</span>
                  <input
                    type="password"
                    value={tgToken}
                    onChange={(e) => setTgToken(e.target.value)}
                    placeholder="123456:ABC..."
                    className="field-input font-mono text-xs"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>Sub-Store URL</span>
                  <input
                    type="url"
                    value={substoreUrl}
                    onChange={(e) => setSubstoreUrl(e.target.value)}
                    placeholder="http://127.0.0.1:3001"
                    className="field-input font-mono text-xs"
                  />
                </label>
              </div>

              {/* Clean Setup Summary Review Card */}
              <div className="space-y-2.5 rounded-lg bg-[var(--surface-2)]/55 p-4 text-xs">
                <div className="font-semibold text-[var(--ink)]">
                  {t("初始化配置确认")}
                </div>
                <dl className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                  <div>
                    <dt className="text-[11px] text-[var(--muted)]">
                      {t("管理员账号")}
                    </dt>
                    <dd className="mt-0.5 font-medium text-[var(--ink)]">
                      {trimmedUsername}
                      {name.trim() ? ` (${name.trim()})` : ""}
                    </dd>
                  </div>
                  <div>
                    <dt className="text-[11px] text-[var(--muted)]">
                      {t("留存策略")}
                    </dt>
                    <dd className="mt-0.5 font-medium text-[var(--ink)]">
                      {retentionLabel(retentionDays)}
                    </dd>
                  </div>
                  {(hasTargets || hasProbes) && (
                    <div className="sm:col-span-2">
                      <dt className="text-[11px] text-[var(--muted)]">
                        {t("已选检测预设")}
                      </dt>
                      <dd className="mt-1 flex flex-wrap gap-1.5">
                        {selectedPresetNames.length === 0 &&
                        selectedPackNames.length === 0 ? (
                          <span className="text-[var(--muted)]">
                            {t("未勾选预设（稍后在后台手动配置）")}
                          </span>
                        ) : (
                          <>
                            {selectedPresetNames.map((n) => (
                              <Badge key={n} tone="brand">
                                {n}
                              </Badge>
                            ))}
                            {selectedPackNames.map((n) => (
                              <Badge key={n} tone="neutral">
                                {n}
                              </Badge>
                            ))}
                          </>
                        )}
                      </dd>
                    </div>
                  )}
                  <div className="sm:col-span-2">
                    <dt className="text-[11px] text-[var(--muted)]">
                      {t("可选集成")}
                    </dt>
                    <dd className="mt-0.5 text-[var(--ink-2)]">
                      {tgToken.trim() || substoreUrl.trim()
                        ? [
                            tgToken.trim() ? "Telegram Bot" : "",
                            substoreUrl.trim() ? "Sub-Store" : "",
                          ]
                            .filter(Boolean)
                            .join(" · ")
                        : t("暂不配置（稍后可在管理控制台开启）")}
                    </dd>
                  </div>
                </dl>
              </div>
            </section>
          )}

          {error && (
            <div
              role="alert"
              className="rounded-xl border border-[var(--bad-line)] bg-[var(--bad-soft)] px-4 py-3 text-xs font-medium text-[var(--bad)]"
            >
              {error}
            </div>
          )}

          {/* Wizard Navigation Footer */}
          <div className="flex flex-wrap items-center justify-between gap-3 pt-2">
            <button
              type="button"
              onClick={handlePrev}
              disabled={isFirstStep || submitting}
              className={`btn-secondary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-medium ${
                isFirstStep ? "invisible" : ""
              }`}
            >
              <ArrowLeft className="h-3.5 w-3.5" />
              {t("上一步")}
            </button>

            {isLastStep ? (
              <div className="flex flex-wrap items-center justify-end gap-2">
                <button
                  type="button"
                  disabled={submitting}
                  onClick={() => void completeSetup(true)}
                  className="btn-secondary inline-flex items-center justify-center gap-1.5 rounded-lg px-4 py-2 text-xs font-medium"
                >
                  {t("跳过可选集成并完成")}
                </button>
                <button
                  type="submit"
                  disabled={submitting}
                  className="btn-primary inline-flex items-center justify-center gap-2 rounded-lg px-5 py-2 text-sm font-semibold"
                >
                  {submitting && <Loader2 className="h-4 w-4 animate-spin" />}
                  {t("完成初始化并进入工作台")}
                </button>
              </div>
            ) : (
              <button
                type="submit"
                className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-5 py-2 text-sm font-semibold"
              >
                {t("下一步")}
                <ArrowRight className="h-4 w-4" />
              </button>
            )}
          </div>
        </form>
      </div>
    </div>
  );
}
