import React, { useEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
  AlertTriangle,
  CheckCircle2,
  Cpu,
  Gauge,
  Loader2,
  Network,
  Plus,
  Radar,
  RefreshCw,
  ShieldAlert,
  Sparkles,
  Trash2,
  X,
} from "lucide-react";
import { t } from "@/i18n";
import { api, apiPut } from "@/lib/api";
import {
  diagnosticReason,
  MAX_DIAGNOSTIC_ENTRIES,
  parseDiagnosticEntries,
  type DiagnosticEntryInvalidReason,
  type Limits,
} from "@/lib/diagnostics";
import {
  AlertBanner,
  Badge,
  Drawer,
  SegmentedControl,
  Select,
  Skeleton,
  Toggle,
} from "@/components/ui";
import { useToast } from "@/context/ToastContext";

interface Policy extends Limits {
  enabled: boolean;
  entries?: string[];
  probe?: string;
  target?: string;
  exit_address?: string;
  parallel: number;
}

interface ProbeBackendOption {
  id: string;
  name: string;
  kind: string;
  state: string;
  available: boolean;
  mtr: boolean;
  features?: string[];
  reason?: string;
}

interface Settings {
  policy: Policy;
  capabilities: {
    available: boolean;
    reason?: string;
    mtr: boolean;
    features?: string[];
  };
  probe_backends?: ProbeBackendOption[];
}

const EXIT_PRESETS_V4 = [
  { label: "Cloudflare", alias: "cloudflare_dns", ip: "1.1.1.1" },
  { label: "Google", alias: "google_dns", ip: "8.8.8.8" },
  { label: "AliDNS", alias: "alidns", ip: "223.5.5.5" },
] as const;

const EXIT_PRESETS_V6 = [
  { label: "Cloudflare v6", alias: "cloudflare_v6", ip: "2606:4700:4700::1111" },
  { label: "Google v6", alias: "google_v6", ip: "2001:4860:4860::8888" },
] as const;

const TARGET_ALIAS_RE = /^[a-zA-Z][a-zA-Z0-9_-]{0,47}$/;

const defaults: Policy = {
  enabled: false,
  family: 4,
  protocol: "icmp",
  port: 0,
  rounds: 5,
  hops: 24,
  timeout_seconds: 20,
  max_nodes: 5,
  parallel: 1,
};

const bounds = [
  ["rounds", "轮次", 1, 30],
  ["hops", "最大跳数", 1, 64],
  ["timeout_seconds", "每段超时（秒）", 1, 90],
  ["max_nodes", "节点上限", 1, 100],
  ["parallel", "任务内并发", 1, 8],
] as const;

type BoundKey = (typeof bounds)[number][0];

function invalidReasonLabel(reason: DiagnosticEntryInvalidReason): string {
  switch (reason) {
    case "cidr":
      return t("不支持网段 (CIDR)");
    case "wrong_family":
      return t("地址族不符");
    case "non_public":
      return t("非公网 IP");
    default:
      return t("格式无效");
  }
}

function splitTokens(raw: string): string[] {
  return String(raw ?? "")
    .split(/[\s,，;；、]+/)
    .map((s) => s.trim())
    .filter(Boolean);
}

function formatSpec(family: number, protocol: string, port?: number): string {
  const proto = (protocol || "icmp").toUpperCase();
  return `IPv${family} ${proto}${proto !== "ICMP" && port ? `:${port}` : ""}`;
}

export function DiagnosticSettings({
  backend,
  close,
  onSaved,
}: {
  backend: { id: string; name: string };
  close: () => void;
  onSaved?: () => void | Promise<void>;
}) {
  const { confirm, toast } = useToast();
  const [settings, setSettings] = useState<Settings>();
  const [policy, setPolicy] = useState<Policy>(defaults);
  const [entryTokens, setEntryTokens] = useState<string[]>([]);
  const [entryInput, setEntryInput] = useState("");
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const [retry, setRetry] = useState(0);

  const entriesSectionRef = useRef<HTMLElement | null>(null);
  const limitsSectionRef = useRef<HTMLElement | null>(null);
  const probeSectionRef = useRef<HTMLElement | null>(null);

  const path =
    "/v1/admin/settings/diagnostics/" + encodeURIComponent(backend.id);

  useEffect(() => {
    let stopped = false;
    setError("");
    api<Settings>(path)
      .then((data) => {
        if (stopped) return;
        setSettings(data);
        setPolicy(data.policy.enabled ? { ...defaults, ...data.policy } : defaults);
        setEntryTokens(data.policy.entries ?? []);
        setEntryInput("");
      })
      .catch((e) => {
        if (!stopped) setError(e instanceof Error ? e.message : t("加载失败"));
      });
    return () => {
      stopped = true;
    };
  }, [path, retry]);

  const cap = settings?.capabilities;
  const probeBackends = useMemo(
    () => settings?.probe_backends ?? [],
    [settings?.probe_backends]
  );

  const selectedProbe = useMemo(
    () => probeBackends.find((item) => item.id === (policy.probe || "")),
    [probeBackends, policy.probe]
  );

  const probeSupportsPolicy = useMemo(() => {
    if (!selectedProbe || selectedProbe.state === "offline" || !selectedProbe.available || !selectedProbe.mtr) {
      return false;
    }
    const feats = selectedProbe.features ?? [];
    return feats.includes(`ip-${policy.family}`) && feats.includes(policy.protocol);
  }, [selectedProbe, policy.family, policy.protocol]);

  const exitAddressParsed = useMemo(() => {
    const raw = (policy.exit_address || "").trim();
    if (!raw) return null;
    return parseDiagnosticEntries(raw, policy.family);
  }, [policy.exit_address, policy.family]);

  const exitPresets = policy.family === 6 ? EXIT_PRESETS_V6 : EXIT_PRESETS_V4;

  const combinedRawEntries = useMemo(
    () => [...entryTokens, entryInput].filter(Boolean).join("\n"),
    [entryTokens, entryInput]
  );

  const parsedEntries = useMemo(
    () => parseDiagnosticEntries(combinedRawEntries, policy.family),
    [combinedRawEntries, policy.family]
  );

  const committedParsed = useMemo(
    () => parseDiagnosticEntries(entryTokens.join("\n"), policy.family),
    [entryTokens, policy.family]
  );

  const isDirty = useMemo(() => {
    if (!settings) return false;
    const init = settings.policy.enabled
      ? { ...defaults, ...settings.policy }
      : defaults;
    if (policy.enabled !== init.enabled) return true;
    if (!policy.enabled) return false;
    if (
      policy.family !== init.family ||
      policy.protocol !== init.protocol ||
      (policy.protocol === "icmp" ? 0 : policy.port || 0) !==
        (init.protocol === "icmp" ? 0 : init.port || 0) ||
      policy.rounds !== init.rounds ||
      policy.hops !== init.hops ||
      policy.timeout_seconds !== init.timeout_seconds ||
      policy.max_nodes !== init.max_nodes ||
      policy.parallel !== init.parallel ||
      (policy.probe || "") !== (init.probe || "") ||
      (policy.target || "") !== (init.target || "") ||
      (policy.exit_address || "").trim() !== (init.exit_address || "").trim()
    ) {
      return true;
    }
    const initEntries = settings.policy.entries ?? [];
    if (entryInput.trim()) return true;
    if (entryTokens.length !== initEntries.length) return true;
    return entryTokens.some((v, idx) => v !== initEntries[idx]);
  }, [settings, policy, entryTokens, entryInput]);

  const fieldErrors = useMemo(() => {
    const errs: Partial<Record<BoundKey | "port" | "target" | "exit_address", string>> = {};
    if (!policy.enabled) return errs;
    if (policy.protocol !== "icmp") {
      const p = Number(policy.port);
      if (!Number.isInteger(p) || p < 1 || p > 65535) {
        errs.port = t("请输入 1–65535 之间的端口");
      }
    }
    for (const [key, , min, max] of bounds) {
      const v = Number(policy[key]);
      if (!Number.isInteger(v) || v < min || v > max) {
        errs[key] = t("请输入 {0}–{1} 之间的整数", min, max);
      }
    }
    if (policy.probe) {
      const rawExit = (policy.exit_address || "").trim();
      if (!rawExit) {
        errs.exit_address = t("请填写出口探测目标公网 IP");
      } else if (!exitAddressParsed || exitAddressParsed.valid.length !== 1 || exitAddressParsed.invalid.length > 0) {
        const reason = exitAddressParsed?.invalid[0]?.reason;
        errs.exit_address = reason
          ? t("目标 IP 无效：{0}", invalidReasonLabel(reason))
          : t("请输入单个与当前地址族一致的公网 IP");
      }
      const rawAlias = (policy.target || "").trim();
      if (rawAlias && !TARGET_ALIAS_RE.test(rawAlias)) {
        errs.target = t("目标别名需以字母开头，仅含字母、数字、下划线或连字符");
      }
    }
    return errs;
  }, [policy, exitAddressParsed]);

  const update = (next: Partial<Policy>) =>
    setPolicy((prev) => ({ ...prev, ...next }));

  function commitEntryInput(rawOverride?: string) {
    const source = rawOverride ?? entryInput;
    const incoming = splitTokens(source);
    if (!incoming.length) return;
    const mergedRaw = [...entryTokens, ...incoming].join("\n");
    const parsed = parseDiagnosticEntries(mergedRaw, policy.family);
    const nextTokens = [
      ...parsed.valid,
      ...Array.from(new Set(parsed.invalid.map((item) => item.raw))),
    ];
    setEntryTokens(nextTokens);
    setEntryInput("");
    if (parsed.duplicateCount > 0) {
      toast(t("已自动去重 {0} 项重复入口", parsed.duplicateCount), "info");
    }
  }

  function removeEntryToken(target: string) {
    setEntryTokens((prev) =>
      prev.filter(
        (item) =>
          item !== target &&
          parseDiagnosticEntries(item, policy.family).valid[0] !== target
      )
    );
  }

  function clearInvalidEntries() {
    setEntryTokens(committedParsed.valid);
    if (entryInput.trim()) {
      const pending = parseDiagnosticEntries(entryInput, policy.family);
      setEntryInput(pending.valid.join("\n"));
    }
  }

  async function handleSave(event?: React.FormEvent) {
    event?.preventDefault();
    if (saving || !settings) return;

    if (policy.enabled) {
      if (parsedEntries.invalid.length > 0) {
        if (entryInput.trim()) commitEntryInput();
        setError(
          t("存在 {0} 个无效入口 IP（不支持网段、私网或与当前地址族不符），请修正或清理后再保存。", parsedEntries.invalid.length)
        );
        entriesSectionRef.current?.scrollIntoView({ behavior: "smooth", block: "center" });
        return;
      }
      if (parsedEntries.overLimit) {
        if (entryInput.trim()) commitEntryInput();
        setError(t("最多填写 256 个授权入口"));
        entriesSectionRef.current?.scrollIntoView({ behavior: "smooth", block: "center" });
        return;
      }
      if (
        fieldErrors.port ||
        fieldErrors.rounds ||
        fieldErrors.hops ||
        fieldErrors.timeout_seconds ||
        fieldErrors.max_nodes ||
        fieldErrors.parallel
      ) {
        setError(t("请检查探测协议、端口及资源护栏参数范围。"));
        limitsSectionRef.current?.scrollIntoView({ behavior: "smooth", block: "center" });
        return;
      }
      if (fieldErrors.exit_address || fieldErrors.target) {
        setError(fieldErrors.exit_address || fieldErrors.target || t("请完善出口探测目标配置。"));
        probeSectionRef.current?.scrollIntoView({ behavior: "smooth", block: "center" });
        return;
      }
    }

    if (
      settings.policy.enabled &&
      !policy.enabled &&
      !(await confirm({
        title: t("关闭高级测试"),
        message: t(
          "保存后会清除此后端的诊断策略和探针绑定，普通测速不受影响。"
        ),
        confirmText: t("确认关闭"),
        danger: true,
      }))
    ) {
      return;
    }

    setSaving(true);
    setError("");
    try {
      const canonicalExitIP =
        policy.probe && exitAddressParsed?.valid.length === 1
          ? exitAddressParsed.valid[0]
          : "";
      const payload = policy.enabled
        ? {
            ...policy,
            port: policy.protocol === "icmp" ? 0 : policy.port || 0,
            entries: parsedEntries.valid,
            probe: policy.probe || "",
            exit_address: canonicalExitIP,
            target: policy.probe ? (policy.target || "").trim() : "",
          }
        : { enabled: false };
      await apiPut(path, payload);
      toast(t("诊断策略已保存"), "ok");
      await onSaved?.();
      close();
    } catch (e) {
      setError(e instanceof Error ? e.message : t("保存失败"));
    } finally {
      setSaving(false);
    }
  }

  const maxHopObsPerSegment =
    Math.max(0, Number(policy.rounds) || 0) *
    Math.max(0, Number(policy.hops) || 0);
  const worstCaseBatches = Math.ceil(
    Math.max(1, Number(policy.max_nodes) || 1) /
      Math.max(1, Number(policy.parallel) || 1)
  );

  return (
    <Drawer
      open
      size="xl"
      onClose={() => !saving && close()}
      title={
        <span className="inline-flex flex-wrap items-center gap-2">
          <span className="flex h-7 w-7 items-center justify-center rounded-lg bg-[var(--brand-soft)] text-[var(--brand)]">
            <Radar className="h-4 w-4" />
          </span>
          <span>{t("高级测试")}</span>
          {isDirty && <Badge tone="warn">{t("未保存变更")}</Badge>}
        </span>
      }
      subtitle={backend.name}
      footer={
        settings ? (
          <div className="flex w-full flex-wrap items-center justify-between gap-2">
            <div className="text-xs text-[var(--muted)]">
              {saving
                ? t("正在保存并同步诊断策略…")
                : isDirty
                  ? t("有未保存的修改")
                  : t("配置已同步")}
            </div>
            <div className="flex items-center gap-2">
              <button
                type="button"
                disabled={saving}
                className="btn-secondary rounded-lg px-4 py-2 text-xs font-medium"
                onClick={close}
              >
                {t("取消")}
              </button>
              <button
                type="button"
                disabled={saving}
                onClick={() => void handleSave()}
                className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
              >
                {saving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {saving ? t("保存中…") : t("保存")}
              </button>
            </div>
          </div>
        ) : undefined
      }
    >
      {!settings && !error && (
        <div role="status" className="space-y-4">
          <div className="flex items-center gap-2 text-xs text-[var(--muted)]">
            <Loader2 className="h-3.5 w-3.5 animate-spin text-[var(--brand)]" />
            <span>{t("加载中…")}</span>
          </div>
          <Skeleton kind="form" />
        </div>
      )}

      {error && (
        <div className="mb-4">
          <AlertBanner
            tone="bad"
            actions={
              !settings ? (
                <button
                  type="button"
                  className="btn-secondary inline-flex items-center gap-1 rounded-lg px-3 py-1.5 text-xs font-medium"
                  onClick={() => setRetry((n) => n + 1)}
                >
                  <RefreshCw className="h-3.5 w-3.5" />
                  {t("重试")}
                </button>
              ) : undefined
            }
          >
            {error}
          </AlertBanner>
        </div>
      )}

      {settings && (
        <form onSubmit={handleSave} className="space-y-5 text-xs leading-relaxed">
          <fieldset className="min-w-0 space-y-5" disabled={saving}>
            {/* Master Enable Switch */}
            <div className="diag-canvas rounded-xl p-4">
              <Toggle
                label={t("启用此后端的高级测试")}
                checked={policy.enabled}
                onChange={(enabled) => update({ enabled })}
                description={t(
                  "仅影响此后端。入口、探针和目标均留空时仅提供应用诊断。"
                )}
              />
              {settings.policy.enabled && !policy.enabled && (
                <div className="mt-3">
                  <AlertBanner tone="warn">
                    {t(
                      "保存后会清除此后端的诊断策略和探针绑定，普通测速不受影响。"
                    )}
                  </AlertBanner>
                </div>
              )}
            </div>

            {/* Section 01: Backend Capability Health Check */}
            <section className="diag-card space-y-3 rounded-xl p-4 sm:p-5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                  <span className="step-pill">01</span>
                  <h3 className="text-[13.5px] font-semibold text-[var(--ink)]">
                    {t("后端能力体检")}
                  </h3>
                </div>
                <Badge tone={cap?.available ? "ok" : "bad"} dot>
                  {cap?.available ? t("支持高级诊断") : t("能力不可用")}
                </Badge>
              </div>

              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <div className="diag-card-subtle rounded-xl p-3.5">
                  <div className="flex items-center justify-between gap-2">
                    <span className="inline-flex items-center gap-1.5 font-semibold text-[var(--ink)]">
                      <Activity className="h-3.5 w-3.5 text-[var(--brand)]" />
                      {t("应用测试")}
                    </span>
                    <Badge tone={cap?.available ? "ok" : "bad"}>
                      {cap?.available ? t("可用") : t("不可用")}
                    </Badge>
                  </div>
                  <p className="mt-1.5 text-[11.5px] text-[var(--muted)]">
                    {cap?.available
                      ? t("支持延迟稳定性、负载延迟与 HTTP 分段耗时观测。")
                      : diagnosticReason(cap?.reason || "worker_unsupported")}
                  </p>
                  {!cap?.available && (
                    <p className="mt-1 text-[11px] text-[var(--warn)]">
                      {t("请确认该后端在线且已升级至支持高级诊断的 Agent 版本。")}
                    </p>
                  )}
                </div>

                <div className="diag-card-subtle rounded-xl p-3.5">
                  <div className="flex items-center justify-between gap-2">
                    <span className="inline-flex items-center gap-1.5 font-semibold text-[var(--ink)]">
                      <Cpu className="h-3.5 w-3.5 text-[var(--brand)]" />
                      {t("MTR 路由探测")}
                    </span>
                    <Badge tone={cap?.available && cap.mtr ? "ok" : "warn"}>
                      {cap?.available && cap.mtr ? t("可用") : t("不可用")}
                    </Badge>
                  </div>
                  {cap?.available && cap.mtr ? (
                    <div className="mt-2 flex flex-wrap gap-1.5">
                      {(cap.features ?? []).length > 0 ? (
                        (cap.features ?? []).map((feat) => (
                          <span
                            key={feat}
                            className="rounded-md border border-[var(--diag-border)] bg-[var(--diag-surface)] px-2 py-0.5 font-mono text-[10.5px] font-semibold uppercase text-[var(--ink-2)]"
                          >
                            {feat}
                          </span>
                        ))
                      ) : (
                        <span className="text-[11.5px] text-[var(--muted)]">
                          {t("MTR 工具已就绪")}
                        </span>
                      )}
                    </div>
                  ) : (
                    <>
                      <p className="mt-1.5 text-[11.5px] text-[var(--muted)]">
                        {diagnosticReason(
                          cap?.available
                            ? cap.reason || "mtr_unavailable"
                            : cap?.reason || "worker_unsupported"
                        )}
                      </p>
                      <p className="mt-1 text-[11px] text-[var(--warn)]">
                        {t("请在执行端安装 mtr 并确认具备相应网络探测权限。")}
                      </p>
                    </>
                  )}
                </div>
              </div>
            </section>

            {policy.enabled && (
              <>
                {/* Section 02: Authorized Node Entry IPs */}
                <section
                  ref={entriesSectionRef}
                  className="diag-card space-y-3.5 rounded-xl p-4 sm:p-5"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      <span className="step-pill">02</span>
                      <h3 className="text-[13.5px] font-semibold text-[var(--ink)]">
                        {t("授权节点入口管理")}
                      </h3>
                    </div>
                    <div className="flex flex-wrap items-center gap-1.5 tabular-nums">
                      <Badge
                        tone={
                          parsedEntries.overLimit
                            ? "bad"
                            : parsedEntries.invalid.length > 0
                              ? "warn"
                              : parsedEntries.valid.length > 0
                                ? "ok"
                                : "neutral"
                        }
                      >
                        {t("已填 {0} / {1}", parsedEntries.valid.length, MAX_DIAGNOSTIC_ENTRIES)}
                      </Badge>
                      <Badge tone="neutral">IPv{policy.family}</Badge>
                    </div>
                  </div>

                  <p className="text-[11.5px] text-[var(--muted)]">
                    {t(
                      "填写代理节点配置中 server（中转或落地入口机）对应的公网单 IP（与下方地址族一致，不支持网段）。仅入口段 MTR 需要校验；若仅使用出口段 MTR 或应用诊断可留空。"
                    )}
                  </p>

                  {/* Batch Paste / Add Input */}
                  <div className="space-y-2">
                    <label className="block space-y-1">
                      <span className="sr-only">
                        {t("授权节点入口 IP（每行一个，不支持网段）")}
                      </span>
                      <textarea
                        rows={3}
                        value={entryInput}
                        onChange={(e) => setEntryInput(e.target.value)}
                        onKeyDown={(e) => {
                          if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
                            e.preventDefault();
                            commitEntryInput();
                          }
                        }}
                        placeholder={t(
                          "粘贴或输入公网 IP，支持换行、空格或逗号分隔…"
                        )}
                        className="field-input font-mono text-xs"
                      />
                    </label>
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex flex-wrap items-center gap-2">
                        <button
                          type="button"
                          disabled={!entryInput.trim()}
                          onClick={() => commitEntryInput()}
                          className="btn-secondary inline-flex items-center gap-1 rounded-lg px-3 py-1.5 text-xs font-medium"
                        >
                          <Plus className="h-3.5 w-3.5" />
                          {t("解析并添加")}
                        </button>
                        {parsedEntries.invalid.length > 0 && (
                          <button
                            type="button"
                            onClick={clearInvalidEntries}
                            className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--bad)]"
                          >
                            <X className="h-3.5 w-3.5" />
                            {t("清理无效项 ({0})", parsedEntries.invalid.length)}
                          </button>
                        )}
                      </div>
                      {entryTokens.length > 0 && (
                        <button
                          type="button"
                          onClick={() => setEntryTokens([])}
                          className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--bad)]"
                        >
                          <Trash2 className="h-3.5 w-3.5" />
                          {t("清空已添加")}
                        </button>
                      )}
                    </div>
                  </div>

                  {/* Validation Alerts */}
                  {parsedEntries.overLimit && (
                    <AlertBanner tone="bad">
                      {t("最多填写 256 个授权入口")} ·{" "}
                      {t("当前超出 {0} 个，请删减后再保存。", parsedEntries.overflowCount)}
                    </AlertBanner>
                  )}

                  {parsedEntries.invalid.length > 0 && (
                    <AlertBanner tone="bad">
                      <div className="space-y-1">
                        <div className="font-semibold">
                          {t(
                            "检测到 {0} 个无效入口，已拦截提交：",
                            parsedEntries.invalid.length
                          )}
                        </div>
                        <div className="flex flex-wrap gap-1.5 pt-0.5">
                          {parsedEntries.invalid.slice(0, 12).map((issue, idx) => (
                            <span
                              key={`${issue.raw}-${idx}`}
                              className="inline-flex items-center gap-1 rounded-md border border-[var(--bad-line)] bg-[var(--surface)]/80 px-2 py-0.5 font-mono text-[11px] text-[var(--bad)]"
                            >
                              <span className="max-w-[140px] truncate">{issue.raw}</span>
                              <span className="opacity-75">
                                · {invalidReasonLabel(issue.reason)}
                              </span>
                            </span>
                          ))}
                          {parsedEntries.invalid.length > 12 && (
                            <span className="text-[11px] text-[var(--muted)]">
                              {t("另有 {0} 项…", parsedEntries.invalid.length - 12)}
                            </span>
                          )}
                        </div>
                      </div>
                    </AlertBanner>
                  )}

                  {parsedEntries.duplicateCount > 0 && (
                    <div className="flex items-center gap-1.5 text-[11.5px] text-[var(--info)]">
                      <Sparkles className="h-3.5 w-3.5 shrink-0" />
                      <span>
                        {t(
                          "保存时将自动去重 {0} 项重复地址。",
                          parsedEntries.duplicateCount
                        )}
                      </span>
                    </div>
                  )}

                  {/* Committed Entry Chips */}
                  {entryTokens.length > 0 && (
                    <div className="diag-card-subtle max-h-44 overflow-y-auto rounded-xl p-2.5">
                      <div className="flex flex-wrap gap-1.5">
                        {committedParsed.valid.map((ip) => (
                          <span key={ip} className="diag-chip">
                            <span className="truncate">{ip}</span>
                            <button
                              type="button"
                              aria-label={t("移除 {0}", ip)}
                              onClick={() => removeEntryToken(ip)}
                              className="rounded p-0.5 text-[var(--muted)] transition-colors hover:bg-[var(--surface-2)] hover:text-[var(--bad)]"
                            >
                              <X className="h-3 w-3" />
                            </button>
                          </span>
                        ))}
                        {committedParsed.invalid.map((issue, idx) => (
                          <span
                            key={`inv-${issue.raw}-${idx}`}
                            className="diag-chip diag-chip-invalid"
                            title={invalidReasonLabel(issue.reason)}
                          >
                            <span className="max-w-[160px] truncate">
                              {issue.raw}
                            </span>
                            <span className="text-[10px] opacity-80">
                              {invalidReasonLabel(issue.reason)}
                            </span>
                            <button
                              type="button"
                              aria-label={t("移除 {0}", issue.raw)}
                              onClick={() => removeEntryToken(issue.raw)}
                              className="rounded p-0.5 transition-colors hover:bg-[var(--surface)]/60"
                            >
                              <X className="h-3 w-3" />
                            </button>
                          </span>
                        ))}
                      </div>
                    </div>
                  )}
                </section>

                {/* Section 03: Protocol & Resource Guardrails */}
                <section
                  ref={limitsSectionRef}
                  className="diag-card space-y-4 rounded-xl p-4 sm:p-5"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      <span className="step-pill">03</span>
                      <h3 className="text-[13.5px] font-semibold text-[var(--ink)]">
                        {t("探测协议与资源护栏")}
                      </h3>
                    </div>
                    <Badge tone="brand" className="font-mono">
                      {formatSpec(policy.family, policy.protocol, policy.port)}
                    </Badge>
                  </div>

                  {/* Family & Protocol Segmented Controls */}
                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    <div className="space-y-1.5">
                      <div className="text-xs font-medium text-[var(--ink-2)]">
                        {t("地址族")}
                      </div>
                      <SegmentedControl<"4" | "6">
                        ariaLabel={t("地址族")}
                        size="sm"
                        fullWidth
                        value={policy.family === 6 ? "6" : "4"}
                        onChange={(v) => update({ family: Number(v) })}
                        options={[
                          { value: "4", label: "IPv4" },
                          { value: "6", label: "IPv6" },
                        ]}
                      />
                    </div>

                    <div className="space-y-1.5">
                      <div className="text-xs font-medium text-[var(--ink-2)]">
                        {t("协议")}
                      </div>
                      <SegmentedControl<"icmp" | "tcp" | "udp">
                        ariaLabel={t("协议")}
                        size="sm"
                        fullWidth
                        value={
                          policy.protocol === "tcp"
                            ? "tcp"
                            : policy.protocol === "udp"
                              ? "udp"
                              : "icmp"
                        }
                        onChange={(v) =>
                          update({
                            protocol: v,
                            port: v === "icmp" ? 0 : policy.port || 0,
                          })
                        }
                        options={[
                          { value: "icmp", label: "ICMP" },
                          { value: "tcp", label: "TCP" },
                          { value: "udp", label: "UDP" },
                        ]}
                      />
                    </div>
                  </div>

                  {/* Service Port (TCP/UDP only) */}
                  {policy.protocol !== "icmp" && (
                    <div
                      className={`rounded-xl border p-3.5 ${
                        fieldErrors.port
                          ? "border-[var(--bad-line)] bg-[var(--bad-soft)]/50"
                          : "border-[var(--brand-line)] bg-[var(--brand-soft)]/35"
                      }`}
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <label
                          htmlFor="diag-service-port"
                          className="text-xs font-semibold text-[var(--ink)]"
                        >
                          {t("服务端口")} ({policy.protocol.toUpperCase()} · 1–65535)
                        </label>
                        <div className="flex items-center gap-1">
                          {[443, 80, 53].map((preset) => (
                            <button
                              key={preset}
                              type="button"
                              onClick={() => update({ port: preset })}
                              className={`rounded-md border px-2 py-0.5 font-mono text-[10.5px] font-medium transition-colors ${
                                policy.port === preset
                                  ? "border-[var(--brand)] bg-[var(--surface)] text-[var(--brand-ink)]"
                                  : "border-[var(--line)] bg-[var(--surface)]/70 text-[var(--muted)] hover:text-[var(--ink)]"
                              }`}
                            >
                              :{preset}
                            </button>
                          ))}
                        </div>
                      </div>
                      <input
                        id="diag-service-port"
                        type="number"
                        min={1}
                        max={65535}
                        required
                        aria-invalid={Boolean(fieldErrors.port)}
                        value={policy.port || ""}
                        onChange={(e) =>
                          update({ port: Number(e.target.value) })
                        }
                        placeholder={t("请输入目标端口（如 443）")}
                        className="field-input mt-2 font-mono tabular-nums"
                      />
                      {fieldErrors.port && (
                        <p className="mt-1 text-[11px] font-medium text-[var(--bad)]">
                          {fieldErrors.port}
                        </p>
                      )}
                    </div>
                  )}

                  {/* Numeric Resource Guardrails */}
                  <div className="grid grid-cols-2 gap-3 sm:grid-cols-3">
                    {bounds.map(([key, label, min, max]) => (
                      <label key={key} className="space-y-1">
                        <span className="flex items-center justify-between text-[11.5px] font-medium text-[var(--ink-2)]">
                          <span>{t(label)}</span>
                          <span className="font-mono text-[10.5px] text-[var(--muted)]">
                            {min}–{max}
                          </span>
                        </span>
                        <input
                          type="number"
                          min={min}
                          max={max}
                          required
                          aria-invalid={Boolean(fieldErrors[key])}
                          value={policy[key] || ""}
                          onChange={(e) =>
                            update({ [key]: Number(e.target.value) })
                          }
                          className="field-input font-mono tabular-nums"
                        />
                        {fieldErrors[key] && (
                          <span className="block text-[10.5px] text-[var(--bad)]">
                            {fieldErrors[key]}
                          </span>
                        )}
                      </label>
                    ))}
                  </div>

                  {/* Live Probe Overhead Preview */}
                  <div className="diag-card-subtle rounded-xl p-3.5 tabular-nums">
                    <div className="flex flex-wrap items-center gap-2 text-[11.5px] font-semibold text-[var(--ink)]">
                      <Gauge className="h-3.5 w-3.5 text-[var(--brand)]" />
                      <span>{t("单节点单段探测开销预览")}</span>
                    </div>
                    <div className="mt-2 grid grid-cols-1 gap-2 text-[11.5px] text-[var(--ink-2)] sm:grid-cols-3">
                      <div className="rounded-lg border border-[var(--line)] bg-[var(--diag-surface)] px-3 py-2">
                        <div className="text-[10.5px] text-[var(--muted)]">
                          {t("单段最大逐跳探测")}
                        </div>
                        <div className="mt-0.5 font-mono text-xs font-bold text-[var(--ink)]">
                          {policy.rounds || 0} × {policy.hops || 0} ={" "}
                          {maxHopObsPerSegment}
                        </div>
                      </div>
                      <div className="rounded-lg border border-[var(--line)] bg-[var(--diag-surface)] px-3 py-2">
                        <div className="text-[10.5px] text-[var(--muted)]">
                          {t("每段超时护栏")}
                        </div>
                        <div className="mt-0.5 font-mono text-xs font-bold text-[var(--ink)]">
                          {policy.timeout_seconds || 0} s
                        </div>
                      </div>
                      <div className="rounded-lg border border-[var(--line)] bg-[var(--diag-surface)] px-3 py-2">
                        <div className="text-[10.5px] text-[var(--muted)]">
                          {t("满载调度波次参考")}
                        </div>
                        <div className="mt-0.5 font-mono text-xs font-bold text-[var(--ink)]">
                          {t(
                            "≤ {0} 节点 / {1} 并发 ({2} 批)",
                            policy.max_nodes || 0,
                            policy.parallel || 1,
                            worstCaseBatches
                          )}
                        </div>
                      </div>
                    </div>
                  </div>
                </section>

                {/* Section 04: Exit Probe Agent & Destination Binding */}
                <section
                  ref={probeSectionRef}
                  className="diag-card space-y-3.5 rounded-xl p-4 sm:p-5"
                >
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div className="flex items-center gap-2">
                      <span className="step-pill">04</span>
                      <h3 className="text-[13.5px] font-semibold text-[var(--ink)]">
                        {t("出口探测后端与目标配置")}
                      </h3>
                    </div>
                    <Badge
                      tone={
                        !policy.probe
                          ? "neutral"
                          : probeSupportsPolicy
                            ? "ok"
                            : "warn"
                      }
                    >
                      <Network className="h-3 w-3" />
                      {!policy.probe
                        ? t("未绑定")
                        : probeSupportsPolicy
                          ? t("已就绪")
                          : t("需检查后端")}
                    </Badge>
                  </div>

                  <p className="text-[11.5px] text-[var(--muted)]">
                    {t(
                      "直接选择已接入且支持 MTR 的 Shione 测速后端 / Agent 执行出口段探测，无需单独部署探针或配置环境变量。"
                    )}
                  </p>

                  <div className="space-y-3">
                    <div className="space-y-1.5">
                      <div className="text-xs font-medium text-[var(--ink-2)]">
                        {t("出口探测后端（Agent）")}
                      </div>
                      <Select
                        ariaLabel={t("出口探测后端（Agent）")}
                        value={policy.probe || ""}
                        onChange={(v) => {
                          if (!v) {
                            update({ probe: "", exit_address: "", target: "" });
                            return;
                          }
                          const defaultPreset = exitPresets[0];
                          update({
                            probe: v,
                            exit_address:
                              (policy.exit_address || "").trim() ||
                              defaultPreset.ip,
                            target:
                              (policy.target || "").trim() ||
                              defaultPreset.alias,
                          });
                        }}
                        options={[
                          { value: "", label: t("不绑定") },
                          ...probeBackends.map((b) => {
                            const statusSuffix =
                              b.state === "offline"
                                ? t("离线")
                                : !b.available || !b.mtr
                                  ? diagnosticReason(b.reason || "mtr_unavailable")
                                  : t("在线 · 支持 MTR");
                            return {
                              value: b.id,
                              label: `${b.name} (${b.id}) · ${statusSuffix}`,
                            };
                          }),
                          ...(policy.probe &&
                          !probeBackends.some((b) => b.id === policy.probe)
                            ? [
                                {
                                  value: policy.probe,
                                  label: `${policy.probe} · ${t("已移除或不可用")}`,
                                },
                              ]
                            : []),
                        ]}
                      />
                    </div>

                    {policy.probe && (
                      <>
                        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                          <label className="space-y-1.5">
                            <span className="text-xs font-medium text-[var(--ink-2)]">
                              {t("出口探测目标 IP（IPv{0}）", policy.family)}
                            </span>
                            <input
                              type="text"
                              aria-invalid={Boolean(fieldErrors.exit_address)}
                              value={policy.exit_address || ""}
                              onChange={(e) =>
                                update({ exit_address: e.target.value })
                              }
                              placeholder={
                                policy.family === 6
                                  ? "2606:4700:4700::1111"
                                  : "1.1.1.1"
                              }
                              className="field-input font-mono text-xs"
                            />
                            {fieldErrors.exit_address && (
                              <p className="text-[11px] font-medium text-[var(--bad)]">
                                {fieldErrors.exit_address}
                              </p>
                            )}
                          </label>

                          <label className="space-y-1.5">
                            <span className="text-xs font-medium text-[var(--ink-2)]">
                              {t("目标显示别名（可选）")}
                            </span>
                            <input
                              type="text"
                              aria-invalid={Boolean(fieldErrors.target)}
                              value={policy.target || ""}
                              onChange={(e) =>
                                update({ target: e.target.value })
                              }
                              placeholder="cloudflare_dns"
                              className="field-input font-mono text-xs"
                            />
                            {fieldErrors.target && (
                              <p className="text-[11px] font-medium text-[var(--bad)]">
                                {fieldErrors.target}
                              </p>
                            )}
                          </label>
                        </div>

                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="text-[11px] text-[var(--muted)]">
                            {t("快捷填充：")}
                          </span>
                          {exitPresets.map((preset) => (
                            <button
                              key={preset.ip}
                              type="button"
                              onClick={() =>
                                update({
                                  exit_address: preset.ip,
                                  target: preset.alias,
                                })
                              }
                              className="btn-secondary rounded-lg px-2 py-1 font-mono text-[11px]"
                            >
                              {preset.label} ({preset.ip})
                            </button>
                          ))}
                        </div>

                        {/* Live Probe Backend Compatibility Check */}
                        <div role="status" className="space-y-2">
                          {selectedProbe ? (
                            probeSupportsPolicy ? (
                              <div className="diag-card-subtle flex flex-wrap items-center justify-between gap-2 rounded-xl px-3.5 py-2.5">
                                <span className="text-[11.5px] text-[var(--ink-2)]">
                                  {t(
                                    "由「{0}」执行出口段 {1} 探测（支持：{2}）",
                                    selectedProbe.name,
                                    formatSpec(
                                      policy.family,
                                      policy.protocol,
                                      policy.port
                                    ),
                                    (selectedProbe.features ?? []).join(", ")
                                  )}
                                </span>
                                <Badge tone="ok">
                                  <CheckCircle2 className="h-3 w-3" />
                                  {t("与探测策略一致")}
                                </Badge>
                              </div>
                            ) : selectedProbe.state === "offline" ? (
                              <AlertBanner tone="warn">
                                {t(
                                  "所选出口探测后端「{0}」当前离线，恢复在线后即可执行出口段诊断。",
                                  selectedProbe.name
                                )}
                              </AlertBanner>
                            ) : !selectedProbe.available || !selectedProbe.mtr ? (
                              <AlertBanner tone="bad">
                                {t(
                                  "所选出口探测后端「{0}」暂不支持 MTR：{1}",
                                  selectedProbe.name,
                                  diagnosticReason(
                                    selectedProbe.reason || "mtr_unavailable"
                                  )
                                )}
                              </AlertBanner>
                            ) : (
                              <AlertBanner tone="warn">
                                {t(
                                  "所选出口探测后端「{0}」不支持当前探测策略 {1}（当前仅支持：{2}）。",
                                  selectedProbe.name,
                                  formatSpec(
                                    policy.family,
                                    policy.protocol,
                                    policy.port
                                  ),
                                  (selectedProbe.features ?? []).join(", ") || "—"
                                )}
                              </AlertBanner>
                            )
                          ) : (
                            <AlertBanner tone="bad">
                              <span className="inline-flex items-center gap-1.5">
                                <ShieldAlert className="h-3.5 w-3.5 shrink-0" />
                                <span>{diagnosticReason("probe_unavailable")}</span>
                              </span>
                            </AlertBanner>
                          )}
                        </div>
                      </>
                    )}
                  </div>
                </section>
              </>
            )}
          </fieldset>
        </form>
      )}
    </Drawer>
  );
}
