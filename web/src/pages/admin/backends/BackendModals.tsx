import React, { useEffect, useMemo, useRef, useState } from "react";
import {
  AlertCircle,
  CheckCircle2,
  ChevronDown,
  ChevronUp,
  Copy,
  Download,
  FileCode2,
  KeyRound,
  Loader2,
  Radio,
  Server,
  Terminal,
  Trash2,
} from "lucide-react";
import { t } from "@/i18n";
import { useToast } from "@/context/ToastContext";
import { copyText, downloadTextFile, formatDateTime } from "@/lib/format";
import {
  AlertBanner,
  Modal,
  SegmentedControl,
  Select,
  Toggle,
} from "@/components/ui";
import {
  EMPTY_SPEED_LIMITS,
  normalizeSpeedLimits,
  SpeedLimitsFields,
} from "./SpeedLimitsFields";
import type {
  AdminBackendDetail,
  AgentCommands,
  AgentEnrollmentIssued,
  KoipyOptionConfigs,
  KoipySlaveSpec,
  SpeedLimits,
  SystemSettingsView,
} from "@/types/api";

type CmdTab = "compose" | "docker" | "shell";

export interface KoipyViewHint {
  hasToken: boolean;
  tokenHint?: string;
  hasBuildToken: boolean;
  buildTokenHint?: string;
  hasProxy?: boolean;
  proxyHint?: string;
  hasCA?: boolean;
  hasClientCert?: boolean;
  hasClientKey?: boolean;
  version?: string;
  connected?: boolean;
  controlConnected?: boolean;
  activeSessions?: number;
}

export const DEFAULT_KOIPY_SPEC: KoipySlaveSpec = {
  id: "",
  name: "",
  mode: "forward",
  address: "",
  path: "/",
  token: "",
  clear_token: false,
  build_token: "",
  clear_build_token: false,
  invoker: "",
  proxy: "",
  clear_proxy: false,
  speed_files: [],
  pool_size: 0,
  tls: false,
  skip_cert_verify: false,
  mtls: false,
  ca_pem: "",
  clear_ca: false,
  cert_pem: "",
  clear_client_cert: false,
  key_pem: "",
  clear_client_key: false,
  api_version: 2,
  option: {},
  hidden: false,
  max_concurrent_nodes: 0,
  ...EMPTY_SPEED_LIMITS,
};

/** Clone and preserve all 13 KoipyOptionConfigs fields without dropping any. */
export function cloneKoipyOption(
  opt?: KoipyOptionConfigs | null
): KoipyOptionConfigs {
  if (!opt) return {};
  return {
    ...(opt.STUNURL !== undefined ? { STUNURL: opt.STUNURL } : {}),
    ...(opt.DownloadURL !== undefined ? { DownloadURL: opt.DownloadURL } : {}),
    ...(opt.DownloadDuration !== undefined
      ? { DownloadDuration: opt.DownloadDuration }
      : {}),
    ...(opt.DownloadThreading !== undefined
      ? { DownloadThreading: opt.DownloadThreading }
      : {}),
    ...(opt.PingAverageOver !== undefined
      ? { PingAverageOver: opt.PingAverageOver }
      : {}),
    ...(opt.PingAddress !== undefined ? { PingAddress: opt.PingAddress } : {}),
    ...(opt.TaskRetry !== undefined ? { TaskRetry: opt.TaskRetry } : {}),
    ...(opt.DNSServers !== undefined
      ? { DNSServers: [...opt.DNSServers] }
      : {}),
    ...(opt.TaskTimeout !== undefined ? { TaskTimeout: opt.TaskTimeout } : {}),
    ...(opt.ApiVersion !== undefined ? { ApiVersion: opt.ApiVersion } : {}),
    ...(opt.UploadURL !== undefined ? { UploadURL: opt.UploadURL } : {}),
    ...(opt.UploadDuration !== undefined
      ? { UploadDuration: opt.UploadDuration }
      : {}),
    ...(opt.UploadThreading !== undefined
      ? { UploadThreading: opt.UploadThreading }
      : {}),
  };
}

export interface StandardBackendFormState {
  id: string;
  name: string;
  kind: "remote" | "local" | "agent";
  address: string;
  base_url: string;
  token: string;
  clear_token: boolean;
  max_concurrent_nodes: number;
  hidden: boolean;
  targetsJson: string;
  speed: SpeedLimits;
}

export function validateTargetsJson(raw: string): {
  valid: boolean;
  count: number;
  error?: string;
} {
  const trimmed = raw.trim();
  if (!trimmed) return { valid: true, count: 0 };
  try {
    const parsed = JSON.parse(trimmed);
    if (!Array.isArray(parsed)) {
      return { valid: false, count: 0, error: t("目标配置必须是 JSON 数组") };
    }
    return { valid: true, count: parsed.length };
  } catch (err) {
    return {
      valid: false,
      count: 0,
      error: err instanceof Error ? err.message : t("检测目标 JSON 格式无效"),
    };
  }
}

export function CommandTabsPanel({
  commands,
  filename = "compose.yaml",
  title,
  onCopyOrDownload,
}: {
  commands: AgentCommands;
  filename?: string;
  title?: string;
  onCopyOrDownload?: () => void;
}) {
  const { toast } = useToast();
  const [tab, setTab] = useState<CmdTab>("compose");

  const activeText =
    tab === "compose"
      ? commands.compose
      : tab === "docker"
        ? commands.docker
        : commands.shell;

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <SegmentedControl<CmdTab>
          size="sm"
          ariaLabel={t("部署方式")}
          value={tab}
          onChange={setTab}
          options={[
            { value: "compose", label: "Docker Compose", badge: t("推荐") },
            { value: "docker", label: "docker run" },
            { value: "shell", label: "Shell" },
          ]}
        />

        <div className="flex items-center gap-1.5">
          {tab === "compose" && (
            <button
              type="button"
              onClick={() => {
                downloadTextFile(filename, commands.compose, "application/yaml");
                onCopyOrDownload?.();
                toast(t("已下载 {0}", filename), "ok");
              }}
              className="btn-secondary inline-flex items-center gap-1 rounded-lg px-3 py-1.5 text-xs font-medium"
            >
              <Download className="h-3.5 w-3.5" />
              {t("下载 compose.yaml")}
            </button>
          )}
          <button
            type="button"
            onClick={async () => {
              const ok = await copyText(activeText);
              if (ok) onCopyOrDownload?.();
              toast(
                ok ? t("已复制到剪贴板。") : t("复制失败"),
                ok ? "ok" : "error"
              );
            }}
            className="btn-primary inline-flex items-center gap-1 rounded-lg px-3 py-1.5 text-xs font-medium"
          >
            <Copy className="h-3.5 w-3.5" />
            {tab === "compose" ? t("复制 YAML") : t("复制命令")}
          </button>
        </div>
      </div>

      {title && (
        <div className="text-xs font-medium text-[var(--ink-2)]">{title}</div>
      )}

      {tab === "compose" && (
        <ol className="list-decimal space-y-0.5 pl-4 text-xs text-[var(--muted)]">
          <li>
            {t("将下方内容保存为目标机器上的 compose.yaml（或点击右上角一键下载）")}
          </li>
          <li>
            {t("在同一目录运行")}{" "}
            <code className="rounded bg-[var(--surface-2)] px-1.5 py-0.5 font-mono text-[var(--ink)]">
              docker compose up -d
            </code>
          </li>
        </ol>
      )}

      <pre className="max-h-72 overflow-x-auto rounded-lg bg-[var(--surface-2)]/60 p-3.5 font-mono text-xs leading-relaxed text-[var(--ink)]">
        {activeText}
      </pre>
    </div>
  );
}

export function AddOrKoipyBackendModal({
  open,
  onClose,
  settings,
  addMode,
  setAddMode,
  agentName,
  setAgentName,
  agentTTL,
  setAgentTTL,
  agentCreating,
  issued,
  setIssued,
  setIssuedSaved,
  onCreateEnrollment,
  koipyEditId,
  koipyViewHint,
  koipyTab,
  setKoipyTab,
  koipyForm,
  setKoipyForm,
  koipyYaml,
  setKoipyYaml,
  koipyParsing,
  koipyParsedList,
  koipySaving,
  koipySavedReverse,
  setKoipySavedReverse,
  onParseKoipyYaml,
  onSaveKoipy,
  stdForm,
  setStdForm,
  stdSaving,
  onSaveStandard,
}: {
  open: boolean;
  onClose: () => void;
  settings: SystemSettingsView;
  addMode: "agent" | "koipy" | "standard";
  setAddMode: (mode: "agent" | "koipy" | "standard") => void;
  agentName: string;
  setAgentName: (v: string) => void;
  agentTTL: number;
  setAgentTTL: (v: number) => void;
  agentCreating: boolean;
  issued: AgentEnrollmentIssued | null;
  setIssued: (v: AgentEnrollmentIssued | null) => void;
  setIssuedSaved: (v: boolean) => void;
  onCreateEnrollment: (e: React.FormEvent) => void;
  koipyEditId: string | null;
  koipyViewHint: KoipyViewHint | null;
  koipyTab: "form" | "yaml";
  setKoipyTab: (t: "form" | "yaml") => void;
  koipyForm: KoipySlaveSpec;
  setKoipyForm: React.Dispatch<React.SetStateAction<KoipySlaveSpec>>;
  koipyYaml: string;
  setKoipyYaml: (v: string) => void;
  koipyParsing: boolean;
  koipyParsedList: KoipySlaveSpec[];
  koipySaving: boolean;
  koipySavedReverse: AdminBackendDetail | null;
  setKoipySavedReverse: (v: AdminBackendDetail | null) => void;
  onParseKoipyYaml: () => void;
  onSaveKoipy: (e: React.FormEvent) => void;
  stdForm: StandardBackendFormState;
  setStdForm: React.Dispatch<React.SetStateAction<StandardBackendFormState>>;
  stdSaving: boolean;
  onSaveStandard: (e: React.FormEvent) => void;
}) {
  const { toast } = useToast();
  const [koipyAdvOpen, setKoipyAdvOpen] = useState(false);

  const normalizedDnsText = (koipyForm.option?.DNSServers || []).join(", ");
  const [dnsDraft, setDnsDraft] = useState(normalizedDnsText);
  const dnsFocusedRef = useRef(false);

  const normalizedSpeedFilesText = (koipyForm.speed_files || []).join("\n");
  const [speedFilesDraft, setSpeedFilesDraft] = useState(
    normalizedSpeedFilesText
  );
  const speedFilesFocusedRef = useRef(false);

  useEffect(() => {
    if (!open) {
      dnsFocusedRef.current = false;
      speedFilesFocusedRef.current = false;
    }
    if (!dnsFocusedRef.current) {
      setDnsDraft(normalizedDnsText);
    }
    if (!speedFilesFocusedRef.current) {
      setSpeedFilesDraft(normalizedSpeedFilesText);
    }
  }, [
    open,
    koipyEditId,
    koipyTab,
    normalizedDnsText,
    normalizedSpeedFilesText,
  ]);

  function updateKoipyOpt(patch: Partial<KoipyOptionConfigs>) {
    setKoipyForm((p) => ({
      ...p,
      option: {
        ...cloneKoipyOption(p.option),
        ...patch,
      },
    }));
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={
        koipyEditId ? t("编辑 Koipy（MiaoSpeed）后端") : t("添加测速后端")
      }
      subtitle={
        koipyEditId
          ? t("修改后立即热生效；Token 留空则保持原密钥不变。")
          : t("按后端类型选择接入向导：轻量反向 Agent、Koipy 热接入或远端/本机执行器。")
      }
      size="lg"
    >
      {/* 3-Mode Card Wizard Switcher (only when adding) */}
      {!koipyEditId && (
        <div className="mb-5 grid grid-cols-1 gap-2 sm:grid-cols-3">
          {(
            [
              [
                "agent",
                t("反向 Agent"),
                t("Docker Compose 首选 · 无需开端口"),
                <Terminal key="a" className="h-3.5 w-3.5" />,
              ],
              [
                "koipy",
                t("Koipy 节点"),
                t("MiaoSpeed 正向 / 反向热接入"),
                <Radio key="k" className="h-3.5 w-3.5" />,
              ],
              [
                "standard",
                t("远端 / 本机"),
                t("HTTP Worker 或本机执行器"),
                <Server key="s" className="h-3.5 w-3.5" />,
              ],
            ] as const
          ).map(([id, title, sub, icon]) => {
            const active = addMode === id;
            return (
              <button
                key={id}
                type="button"
                onClick={() => {
                  setAddMode(id);
                  setKoipySavedReverse(null);
                }}
                className={`rounded-xl border p-3 text-left transition-all ${
                  active
                    ? "border-[var(--brand)] bg-[var(--brand-soft)]/75 shadow-[var(--shadow-xs)]"
                    : "border-[var(--line)] bg-[var(--surface)] hover:border-[var(--line-strong)]"
                }`}
              >
                <div
                  className={`inline-flex items-center gap-1.5 text-xs font-semibold ${
                    active ? "text-[var(--brand-ink)]" : "text-[var(--ink)]"
                  }`}
                >
                  {icon}
                  {title}
                </div>
                <div className="mt-1 text-[11px] leading-snug text-[var(--muted)]">
                  {sub}
                </div>
              </button>
            );
          })}
        </div>
      )}

      {/* Mode 1: Reverse Agent with Docker Compose Default */}
      {addMode === "agent" && (
        <div className="space-y-4">
          {/* Quiet 2-step inline indicator */}
          <div className="flex items-center gap-2 border-b border-[var(--line)] pb-3 text-xs text-[var(--muted)]">
            <span
              className={
                !issued
                  ? "font-semibold text-[var(--brand-ink)]"
                  : "font-medium text-[var(--ok)]"
              }
            >
              1. {t("签发注册码")}
            </span>
            <span aria-hidden="true">→</span>
            <span
              className={
                issued
                  ? "font-semibold text-[var(--brand-ink)]"
                  : "text-[var(--muted)]"
              }
            >
              2. {t("在目标机部署启动")}
            </span>
          </div>

          {!issued ? (
            <form onSubmit={onCreateEnrollment} className="space-y-4">
              <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-2">
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("节点名称")}</span>
                  <input
                    type="text"
                    required
                    value={agentName}
                    onChange={(e) => setAgentName(e.target.value)}
                    placeholder={t("例如：香港家宽 / 东京执行机")}
                    className="field-input"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("注册码有效期")}</span>
                  <Select
                    ariaLabel={t("注册码有效期")}
                    value={agentTTL}
                    onChange={setAgentTTL}
                    options={[
                      { value: 1, label: t("1 小时") },
                      { value: 24, label: t("24 小时（推荐）") },
                      { value: 168, label: t("7 天") },
                    ]}
                  />
                </label>
              </div>
              <AlertBanner tone="info">
                {t(
                  "反向 Agent 无需在执行机开放入站端口，启动后主动加密回连当前控制端；容器重启或升级镜像时自动复用卷内凭证，无需重新生成注册码。"
                )}
              </AlertBanner>
              <div className="flex justify-end gap-2">
                <button
                  type="button"
                  onClick={onClose}
                  className="btn-secondary rounded-lg px-4 py-2 text-xs font-medium"
                >
                  {t("取消")}
                </button>
                <button
                  type="submit"
                  disabled={agentCreating}
                  className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
                >
                  {agentCreating ? (
                    <Loader2 className="h-3.5 w-3.5 animate-spin" />
                  ) : (
                    <KeyRound className="h-3.5 w-3.5" />
                  )}
                  {t("生成接入命令")}
                </button>
              </div>
            </form>
          ) : (
            <div className="space-y-4">
              <AlertBanner
                tone="warn"
                title={t("注册码只显示一次，请及时复制或下载 compose.yaml")}
              >
                {t(
                  "有效期至 {0} · 镜像：{1}",
                  formatDateTime(issued.expires_at),
                  issued.commands.image
                )}
              </AlertBanner>
              <CommandTabsPanel
                commands={issued.commands}
                filename="compose.yaml"
                onCopyOrDownload={() => setIssuedSaved(true)}
              />
              <div className="flex justify-end gap-2">
                <button
                  type="button"
                  onClick={() => {
                    setIssued(null);
                    setIssuedSaved(false);
                  }}
                  className="btn-secondary rounded-lg px-3.5 py-2 text-xs font-medium"
                >
                  {t("再生成一个")}
                </button>
                <button
                  type="button"
                  onClick={onClose}
                  className="btn-primary rounded-lg px-4 py-2 text-xs font-semibold"
                >
                  {t("完成")}
                </button>
              </div>
            </div>
          )}
        </div>
      )}

      {/* Mode 2: Koipy (MiaoSpeed) Forward & Reverse + YAML Import */}
      {addMode === "koipy" && (
        <div className="space-y-4">
          {koipySavedReverse?.koipy?.reverse_url ? (
            <div className="space-y-4">
              <AlertBanner
                tone="ok"
                title={t(
                  "反向 Koipy 节点「{0}」已就绪并热生效",
                  koipySavedReverse.name
                )}
              >
                {t(
                  "已自动复用当前 Shione 主端口挂载反向回连路径，无需在宿主机额外开放新端口。"
                )}
              </AlertBanner>
              <div className="space-y-3 border-t border-[var(--line)] pt-4 text-xs">
                <div>
                  <div className="text-[11px] font-semibold uppercase tracking-wider text-[var(--muted)]">
                    {t("MiaoSpeed 反向回连 WebSocket 地址")}
                  </div>
                  <div className="mt-1.5 flex items-center justify-between gap-2 rounded-lg bg-[var(--surface-2)]/60 px-3 py-2 font-mono">
                    <code className="break-all text-[var(--ink)]">
                      {koipySavedReverse.koipy.reverse_url}
                    </code>
                    <button
                      type="button"
                      onClick={async () => {
                        await copyText(koipySavedReverse.koipy!.reverse_url!);
                        toast(t("已复制反向回连地址。"), "ok");
                      }}
                      className="btn-secondary shrink-0 rounded-md px-2 py-1 text-xs"
                    >
                      {t("复制")}
                    </button>
                  </div>
                </div>
                <div>
                  <div className="text-[11px] font-semibold uppercase tracking-wider text-[var(--muted)]">
                    {t("挂载路径")}
                  </div>
                  <code className="mt-1.5 block rounded-lg bg-[var(--surface-2)]/60 px-3 py-1.5 font-mono text-[var(--ink)]">
                    {koipySavedReverse.koipy.reverse_path}
                  </code>
                </div>
              </div>
              <div className="flex justify-end">
                <button
                  type="button"
                  onClick={() => {
                    setKoipySavedReverse(null);
                    onClose();
                  }}
                  className="btn-primary rounded-xl px-4 py-2 text-xs font-semibold"
                >
                  {t("完成")}
                </button>
              </div>
            </div>
          ) : (
            <>
              {!koipyEditId && (
                <SegmentedControl<"form" | "yaml">
                  size="sm"
                  ariaLabel={t("Koipy 录入方式")}
                  value={koipyTab}
                  onChange={setKoipyTab}
                  options={[
                    {
                      value: "form",
                      label: t("可视化表单"),
                      icon: <Server className="h-3.5 w-3.5" />,
                    },
                    {
                      value: "yaml",
                      label: t("粘贴配置或链接"),
                      icon: <FileCode2 className="h-3.5 w-3.5" />,
                    },
                  ]}
                />
              )}

              {koipyTab === "yaml" ? (
                <div className="space-y-3">
                  <p className="text-xs text-[var(--muted)]">
                    {t(
                      "支持 Koipy YAML 或 miaospeed:// 链接，每行一条。"
                    )}
                  </p>
                  <textarea
                    rows={8}
                    value={koipyYaml}
                    aria-label={t("粘贴配置或链接")}
                    spellCheck={false}
                    autoComplete="off"
                    disabled={koipyParsing}
                    onChange={(e) => setKoipyYaml(e.target.value)}
                    placeholder={`id: hk-ms\ncomment: 香港 MiaoSpeed\naddress: 1.2.3.4:8765\npath: /ws\ntoken: your-secret-token\ntls: true`}
                    className="field-input font-mono text-xs"
                  />
                  <div className="flex justify-end gap-2">
                    <button
                      type="button"
                      disabled={koipyParsing || !koipyYaml.trim()}
                      onClick={onParseKoipyYaml}
                      className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
                    >
                      {koipyParsing && (
                        <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      )}
                      {t("解析并填充表单")}
                    </button>
                  </div>

                  {koipyParsedList.length > 1 && (
                    <div className="space-y-2 border-t border-[var(--line)] pt-3.5">
                      <div className="text-[11px] font-semibold uppercase tracking-wider text-[var(--muted)]">
                        {t("识别到多个节点，点击任意一条填入表单：")}
                      </div>
                      <div className="divide-y divide-[var(--line)]">
                        {koipyParsedList.map((item, idx) => (
                          <div
                            key={idx}
                            className="flex items-center justify-between gap-2 py-2 text-xs"
                          >
                            <div className="min-w-0 truncate">
                              <span className="font-semibold text-[var(--ink)]">
                                {item.name}
                              </span>{" "}
                              <span className="font-mono text-[var(--muted)]">
                                {item.id} · {item.mode}
                              </span>
                            </div>
                            <button
                              type="button"
                              onClick={() => {
                                setKoipyForm({
                                  ...DEFAULT_KOIPY_SPEC,
                                  ...item,
                                  mode:
                                    item.mode === "reverse"
                                      ? "reverse"
                                      : "forward",
                                  speed_files: item.speed_files
                                    ? [...item.speed_files]
                                    : [],
                                  option: cloneKoipyOption(item.option),
                                });
                                setKoipyTab("form");
                              }}
                              className="btn-secondary shrink-0 rounded-lg px-2.5 py-1 text-xs"
                            >
                              {t("填入表单")}
                            </button>
                          </div>
                        ))}
                      </div>
                    </div>
                  )}
                </div>
              ) : (
                <form onSubmit={onSaveKoipy} className="space-y-4">
                  {koipyEditId &&
                    (koipyViewHint?.version || koipyForm.mode === "reverse") && (
                      <div className="flex flex-wrap items-center gap-x-2 gap-y-1 border-b border-[var(--line)] pb-3 text-xs text-[var(--muted)] tabular-nums">
                        {koipyForm.mode === "reverse" && (
                          <span className="inline-flex items-center gap-1.5 font-medium text-[var(--ink)]">
                            <span
                              aria-hidden="true"
                              className={`h-2 w-2 rounded-full ${
                                koipyViewHint?.connected
                                  ? "bg-[var(--ok)]"
                                  : "bg-[var(--warn)]"
                              }`}
                            />
                            {koipyViewHint?.connected
                              ? t(
                                  "已回连 · {0} 会话",
                                  koipyViewHint.activeSessions ?? 0
                                )
                              : t("等待回连")}
                          </span>
                        )}
                        {koipyForm.mode === "reverse" &&
                          koipyViewHint?.controlConnected && (
                            <>
                              <span aria-hidden="true" className="text-[var(--line-strong)]">·</span>
                              <span className="text-[var(--brand-ink)]">
                                {t("控制链已连接")}
                              </span>
                            </>
                          )}
                        {koipyViewHint?.version && (
                          <>
                            {koipyForm.mode === "reverse" && (
                              <span aria-hidden="true" className="text-[var(--line-strong)]">·</span>
                            )}
                            <span className="font-mono">
                              MiaoSpeed {koipyViewHint.version}
                            </span>
                          </>
                        )}
                      </div>
                    )}

                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                      <span>{t("节点 ID")}</span>
                      <input
                        type="text"
                        required
                        disabled={Boolean(koipyEditId)}
                        value={koipyForm.id}
                        onChange={(e) =>
                          setKoipyForm((p) => ({ ...p, id: e.target.value }))
                        }
                        placeholder="hk-miaospeed"
                        className="field-input font-mono"
                      />
                    </label>
                    <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                      <span>{t("显示名称")}</span>
                      <input
                        type="text"
                        value={koipyForm.name}
                        onChange={(e) =>
                          setKoipyForm((p) => ({ ...p, name: e.target.value }))
                        }
                        placeholder={t("例如：香港 MiaoSpeed")}
                        className="field-input"
                      />
                    </label>
                  </div>

                  <div>
                    <span className="mb-1.5 block text-xs font-medium text-[var(--ink-2)]">
                      {t("连接模式")}
                    </span>
                    <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                      {(
                        [
                          [
                            "forward",
                            t("正向直连 (ws / wss)"),
                            t("控制端主动连接 MiaoSpeed"),
                          ],
                          [
                            "reverse",
                            t("反向回连 (msr-v1)"),
                            t("复用 Shione 主端口，无需额外开端口"),
                          ],
                        ] as const
                      ).map(([mode, title, desc]) => (
                        <button
                          key={mode}
                          type="button"
                          onClick={() => setKoipyForm((p) => ({ ...p, mode }))}
                          className={`rounded-xl border p-3 text-left transition-colors ${
                            koipyForm.mode === mode
                              ? "border-[var(--brand)] bg-[var(--brand-soft)]/75"
                              : "border-[var(--line)] hover:border-[var(--line-strong)]"
                          }`}
                        >
                          <div className="text-xs font-semibold text-[var(--ink)]">
                            {title}
                          </div>
                          <div className="mt-0.5 text-[11px] text-[var(--muted)]">
                            {desc}
                          </div>
                        </button>
                      ))}
                    </div>
                  </div>

                  <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                    {koipyForm.mode === "forward" ? (
                      <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                        <span>{t("节点地址 (host:port)")}</span>
                        <input
                          type="text"
                          required
                          value={koipyForm.address || ""}
                          onChange={(e) =>
                            setKoipyForm((p) => ({
                              ...p,
                              address: e.target.value,
                            }))
                          }
                          placeholder="1.2.3.4:8765"
                          className="field-input font-mono"
                        />
                      </label>
                    ) : (
                      <div className="rounded-lg bg-[var(--surface-2)]/50 px-3 py-2.5 text-xs text-[var(--muted)]">
                        <div>{t("反向挂载路径预览")}：</div>
                        <code className="mt-1 block break-all font-mono text-[var(--ink)]">
                          {(() => {
                            const idPart = koipyForm.id.trim() || "<id>";
                            const sub = (koipyForm.path || "")
                              .trim()
                              .replace(/^\/+|\/+$/g, "");
                            const prefix = `v1/compat/reverse/${idPart}`;
                            const cleanSub =
                              sub === prefix
                                ? ""
                                : sub.startsWith(prefix + "/")
                                  ? sub.slice(prefix.length + 1)
                                  : sub;
                            return cleanSub
                              ? `/v1/compat/reverse/${idPart}/${cleanSub}`
                              : `/v1/compat/reverse/${idPart}`;
                          })()}
                        </code>
                      </div>
                    )}

                    <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                      <span>
                        {koipyForm.mode === "forward"
                          ? t("WebSocket 路径")
                          : t("自定义子路径（可选）")}
                      </span>
                      <input
                        type="text"
                        value={koipyForm.path || ""}
                        onChange={(e) =>
                          setKoipyForm((p) => ({ ...p, path: e.target.value }))
                        }
                        placeholder={koipyForm.mode === "forward" ? "/" : "/ws"}
                        className="field-input font-mono"
                      />
                    </label>

                    <label className="space-y-1 text-xs font-medium text-[var(--ink-2)] sm:col-span-2">
                      <span>
                        {t("连接 Token")}
                        {koipyViewHint?.hasToken && (
                          <span className="ml-2 font-normal text-[var(--muted)]">
                            ({t("已配置")} {koipyViewHint.tokenHint} ·{" "}
                            {t("留空保持不变")})
                          </span>
                        )}
                      </span>
                      <input
                        type="password"
                        required={!koipyEditId}
                        value={koipyForm.token || ""}
                        onChange={(e) =>
                          setKoipyForm((p) => ({
                            ...p,
                            token: e.target.value,
                            clear_token: false,
                          }))
                        }
                        placeholder={
                          koipyEditId
                            ? t("留空则保留现有 Token")
                            : t("输入 MiaoSpeed 共享 Token")
                        }
                        className="field-input font-mono"
                      />
                    </label>
                  </div>

                  {koipyForm.mode === "forward" ? (
                    <div className="space-y-3.5 border-t border-[var(--line)] pt-4">
                      <div className="flex flex-wrap gap-5">
                        <Toggle
                          checked={Boolean(koipyForm.tls)}
                          onChange={(v) =>
                            setKoipyForm((p) => ({
                              ...p,
                              tls: v,
                              ...(v ? {} : { mtls: false }),
                            }))
                          }
                          label={t("启用 TLS (wss://)")}
                        />
                        {koipyForm.tls && (
                          <>
                            <Toggle
                              checked={Boolean(koipyForm.skip_cert_verify)}
                              onChange={(v) =>
                                setKoipyForm((p) => ({
                                  ...p,
                                  skip_cert_verify: v,
                                }))
                              }
                              label={t("跳过证书校验")}
                            />
                            <Toggle
                              checked={Boolean(koipyForm.mtls)}
                              onChange={(v) =>
                                setKoipyForm((p) => ({
                                  ...p,
                                  mtls: v,
                                }))
                              }
                              label={t("启用 mTLS 双向认证")}
                            />
                          </>
                        )}
                      </div>

                      <div className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                        <div className="flex items-center justify-between gap-2">
                          <span>
                            {t("正向 HTTP / HTTPS 代理（可选）")}
                            {koipyViewHint?.hasProxy && (
                              <span className="ml-1 font-normal text-[var(--muted)]">
                                ({koipyViewHint.proxyHint || t("已配置")})
                              </span>
                            )}
                          </span>
                          {koipyEditId && koipyViewHint?.hasProxy && (
                            <button
                              type="button"
                              onClick={() =>
                                setKoipyForm((p) => ({
                                  ...p,
                                  clear_proxy: !p.clear_proxy,
                                  proxy: !p.clear_proxy ? "" : p.proxy,
                                }))
                              }
                              className={`inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium transition-colors ${
                                koipyForm.clear_proxy
                                  ? "bg-[var(--bad-soft)] text-[var(--bad)]"
                                  : "text-[var(--muted)] hover:text-[var(--bad)]"
                              }`}
                            >
                              <Trash2 className="h-3 w-3" />
                              {koipyForm.clear_proxy
                                ? t("保存时清除")
                                : t("清除代理")}
                            </button>
                          )}
                        </div>
                        <input
                          type="text"
                          disabled={Boolean(koipyForm.clear_proxy)}
                          value={koipyForm.proxy || ""}
                          onChange={(e) =>
                            setKoipyForm((p) => ({
                              ...p,
                              proxy: e.target.value,
                              clear_proxy: false,
                            }))
                          }
                          placeholder={
                            koipyForm.clear_proxy
                              ? t("保存后将清空代理配置")
                              : koipyViewHint?.hasProxy
                                ? t("留空保持原代理不变")
                                : "http://user:pass@127.0.0.1:7890"
                          }
                          className="field-input font-mono text-xs"
                        />
                      </div>

                      {koipyForm.tls && (
                        <div className="space-y-3 border-t border-[var(--line)] pt-3">
                          <div className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                            <div className="flex items-center justify-between gap-2">
                              <span>
                                {t("自定义 CA 证书 PEM（可选）")}
                                {koipyViewHint?.hasCA && (
                                  <span className="ml-1 font-normal text-[var(--ok)]">
                                    ({t("已配置")})
                                  </span>
                                )}
                              </span>
                              {koipyEditId && koipyViewHint?.hasCA && (
                                <button
                                  type="button"
                                  onClick={() =>
                                    setKoipyForm((p) => ({
                                      ...p,
                                      clear_ca: !p.clear_ca,
                                      ca_pem: !p.clear_ca ? "" : p.ca_pem,
                                    }))
                                  }
                                  className={`inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium transition-colors ${
                                    koipyForm.clear_ca
                                      ? "bg-[var(--bad-soft)] text-[var(--bad)]"
                                      : "text-[var(--muted)] hover:text-[var(--bad)]"
                                  }`}
                                >
                                  <Trash2 className="h-3 w-3" />
                                  {koipyForm.clear_ca
                                    ? t("保存时清除")
                                    : t("清除证书")}
                                </button>
                              )}
                            </div>
                            <textarea
                              rows={3}
                              disabled={Boolean(koipyForm.clear_ca)}
                              value={koipyForm.ca_pem || ""}
                              onChange={(e) =>
                                setKoipyForm((p) => ({
                                  ...p,
                                  ca_pem: e.target.value,
                                  clear_ca: false,
                                }))
                              }
                              placeholder={
                                koipyForm.clear_ca
                                  ? t("保存后将清空自定义 CA 证书")
                                  : koipyViewHint?.hasCA
                                    ? t("留空保持现有 CA 证书不变")
                                    : "-----BEGIN CERTIFICATE-----\n...\n-----END CERTIFICATE-----"
                              }
                              className="field-input font-mono text-[11px]"
                            />
                          </div>

                          {koipyForm.mtls && (
                            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                              <div className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                                <div className="flex items-center justify-between gap-2">
                                  <span>
                                    {t("mTLS 客户端证书 PEM")}
                                    {koipyViewHint?.hasClientCert && (
                                      <span className="ml-1 font-normal text-[var(--ok)]">
                                        ({t("已配置")})
                                      </span>
                                    )}
                                  </span>
                                  {koipyEditId &&
                                    koipyViewHint?.hasClientCert && (
                                      <button
                                        type="button"
                                        onClick={() =>
                                          setKoipyForm((p) => ({
                                            ...p,
                                            clear_client_cert:
                                              !p.clear_client_cert,
                                            cert_pem: !p.clear_client_cert
                                              ? ""
                                              : p.cert_pem,
                                          }))
                                        }
                                        className={`inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium transition-colors ${
                                          koipyForm.clear_client_cert
                                            ? "bg-[var(--bad-soft)] text-[var(--bad)]"
                                            : "text-[var(--muted)] hover:text-[var(--bad)]"
                                        }`}
                                      >
                                        <Trash2 className="h-3 w-3" />
                                        {koipyForm.clear_client_cert
                                          ? t("保存时清除")
                                          : t("清除证书")}
                                      </button>
                                    )}
                                </div>
                                <textarea
                                  rows={3}
                                  disabled={Boolean(koipyForm.clear_client_cert)}
                                  value={koipyForm.cert_pem || ""}
                                  onChange={(e) =>
                                    setKoipyForm((p) => ({
                                      ...p,
                                      cert_pem: e.target.value,
                                      clear_client_cert: false,
                                    }))
                                  }
                                  placeholder={
                                    koipyForm.clear_client_cert
                                      ? t("保存后将清空客户端证书")
                                      : koipyViewHint?.hasClientCert
                                        ? t("留空保持现有证书不变")
                                        : "-----BEGIN CERTIFICATE-----"
                                  }
                                  className="field-input font-mono text-[11px]"
                                />
                              </div>
                              <div className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                                <div className="flex items-center justify-between gap-2">
                                  <span>
                                    {t("mTLS 客户端私钥 PEM")}
                                    {koipyViewHint?.hasClientKey && (
                                      <span className="ml-1 font-normal text-[var(--ok)]">
                                        ({t("已配置")})
                                      </span>
                                    )}
                                  </span>
                                  {koipyEditId &&
                                    koipyViewHint?.hasClientKey && (
                                      <button
                                        type="button"
                                        onClick={() =>
                                          setKoipyForm((p) => ({
                                            ...p,
                                            clear_client_key:
                                              !p.clear_client_key,
                                            key_pem: !p.clear_client_key
                                              ? ""
                                              : p.key_pem,
                                          }))
                                        }
                                        className={`inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium transition-colors ${
                                          koipyForm.clear_client_key
                                            ? "bg-[var(--bad-soft)] text-[var(--bad)]"
                                            : "text-[var(--muted)] hover:text-[var(--bad)]"
                                        }`}
                                      >
                                        <Trash2 className="h-3 w-3" />
                                        {koipyForm.clear_client_key
                                          ? t("保存时清除")
                                          : t("清除私钥")}
                                      </button>
                                    )}
                                </div>
                                <textarea
                                  rows={3}
                                  disabled={Boolean(koipyForm.clear_client_key)}
                                  value={koipyForm.key_pem || ""}
                                  onChange={(e) =>
                                    setKoipyForm((p) => ({
                                      ...p,
                                      key_pem: e.target.value,
                                      clear_client_key: false,
                                    }))
                                  }
                                  placeholder={
                                    koipyForm.clear_client_key
                                      ? t("保存后将清空客户端私钥")
                                      : koipyViewHint?.hasClientKey
                                        ? t("留空保持现有私钥不变")
                                        : "-----BEGIN PRIVATE KEY-----"
                                  }
                                  className="field-input font-mono text-[11px]"
                                />
                              </div>
                            </div>
                          )}
                        </div>
                      )}
                    </div>
                  ) : (
                    <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                      <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                        <span>{t("反向连接池大小 (0–16，0 = 默认)")}</span>
                        <input
                          type="number"
                          min={0}
                          max={16}
                          value={koipyForm.pool_size || ""}
                          onChange={(e) =>
                            setKoipyForm((p) => ({
                              ...p,
                              pool_size: Math.max(
                                0,
                                Math.min(16, Number(e.target.value) || 0)
                              ),
                            }))
                          }
                          placeholder="1"
                          className="field-input tabular-nums"
                        />
                      </label>
                      <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                        <span>{t("调用方标识 (invoker，可选)")}</span>
                        <input
                          type="text"
                          value={koipyForm.invoker || ""}
                          onChange={(e) =>
                            setKoipyForm((p) => ({
                              ...p,
                              invoker: e.target.value,
                            }))
                          }
                          placeholder={t("默认自动沿用 Telegram Bot ID")}
                          className="field-input font-mono text-xs"
                        />
                      </label>
                    </div>
                  )}

                  {/* Collapsible Advanced Koipy Options (exposing and preserving all 13 option fields) */}
                  <div className="border-t border-[var(--line)] pt-3">
                    <button
                      type="button"
                      onClick={() => setKoipyAdvOpen((v) => !v)}
                      className="flex w-full items-center justify-between py-1 text-left text-xs font-semibold text-[var(--ink-2)] transition-colors hover:text-[var(--ink)]"
                    >
                      <span>
                        {t(
                          "高级选项（Invoker / Build Token / 测速池 / 探测与覆写上限）"
                        )}
                      </span>
                      {koipyAdvOpen ? (
                        <ChevronUp className="h-4 w-4 text-[var(--muted)]" />
                      ) : (
                        <ChevronDown className="h-4 w-4 text-[var(--muted)]" />
                      )}
                    </button>
                    {koipyAdvOpen && (
                      <div className="mt-3 space-y-4">
                        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                          <div className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                            <div className="flex items-center justify-between gap-2">
                              <span>
                                Build Token
                                {koipyViewHint?.hasBuildToken && (
                                  <span className="ml-1 font-normal text-[var(--muted)]">
                                    ({koipyViewHint.buildTokenHint})
                                  </span>
                                )}
                              </span>
                              {koipyEditId && koipyViewHint?.hasBuildToken && (
                                <button
                                  type="button"
                                  onClick={() =>
                                    setKoipyForm((p) => ({
                                      ...p,
                                      clear_build_token: !p.clear_build_token,
                                      build_token: !p.clear_build_token
                                        ? ""
                                        : p.build_token,
                                    }))
                                  }
                                  className={`inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium transition-colors ${
                                    koipyForm.clear_build_token
                                      ? "bg-[var(--bad-soft)] text-[var(--bad)]"
                                      : "text-[var(--muted)] hover:text-[var(--bad)]"
                                  }`}
                                >
                                  <Trash2 className="h-3 w-3" />
                                  {koipyForm.clear_build_token
                                    ? t("保存时清除")
                                    : t("清除密钥")}
                                </button>
                              )}
                            </div>
                            <input
                              type="password"
                              disabled={Boolean(koipyForm.clear_build_token)}
                              value={koipyForm.build_token || ""}
                              onChange={(e) =>
                                setKoipyForm((p) => ({
                                  ...p,
                                  build_token: e.target.value,
                                  clear_build_token: false,
                                }))
                              }
                              placeholder={
                                koipyForm.clear_build_token
                                  ? t("保存后将清空已保存的 Build Token")
                                  : t("可选，留空保持不变")
                              }
                              className="field-input font-mono"
                            />
                          </div>

                          <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                            <span>{t("API 版本 (0–3)")}</span>
                            <Select
                              ariaLabel={t("API 版本 (0–3)")}
                              value={koipyForm.api_version}
                              onChange={(v) =>
                                setKoipyForm((p) => ({
                                  ...p,
                                  api_version: v,
                                  option: {
                                    ...cloneKoipyOption(p.option),
                                    ApiVersion: v,
                                  },
                                }))
                              }
                              options={[
                                { value: 0, label: "0" },
                                { value: 1, label: "1" },
                                { value: 2, label: `2 (${t("推荐")})` },
                                { value: 3, label: "3" },
                              ]}
                            />
                          </label>

                          {koipyForm.mode === "forward" && (
                            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                              <span>{t("调用方标识 (invoker，可选)")}</span>
                              <input
                                type="text"
                                value={koipyForm.invoker || ""}
                                onChange={(e) =>
                                  setKoipyForm((p) => ({
                                    ...p,
                                    invoker: e.target.value,
                                  }))
                                }
                                placeholder={t("默认自动沿用 Telegram Bot ID")}
                                className="field-input font-mono text-xs"
                              />
                            </label>
                          )}

                          <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                            <span>{t("最大并发节点数 (0 = 默认)")}</span>
                            <input
                              type="number"
                              min={0}
                              max={128}
                              value={koipyForm.max_concurrent_nodes || ""}
                              onChange={(e) =>
                                setKoipyForm((p) => ({
                                  ...p,
                                  max_concurrent_nodes: Math.max(
                                    0,
                                    Number(e.target.value) || 0
                                  ),
                                }))
                              }
                              placeholder="1"
                              className="field-input tabular-nums"
                            />
                          </label>

                          <div className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                            <div className="flex items-center justify-between gap-2">
                              <span>Download URL</span>
                              <button
                                type="button"
                                onClick={() =>
                                  updateKoipyOpt({
                                    DownloadURL: "DYNAMIC:ALL",
                                  })
                                }
                                className="rounded-md border border-[var(--brand-line)] bg-[var(--brand-soft)] px-1.5 py-0.5 font-mono text-[10px] font-semibold text-[var(--brand-ink)] hover:opacity-90"
                              >
                                DYNAMIC:ALL
                              </button>
                            </div>
                            <input
                              type="text"
                              value={koipyForm.option?.DownloadURL || ""}
                              onChange={(e) =>
                                updateKoipyOpt({ DownloadURL: e.target.value })
                              }
                              placeholder="https://speed.cloudflare.com/__down?bytes=... | DYNAMIC:ALL"
                              className="field-input text-xs"
                            />
                          </div>
                          <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                            <span>Upload URL</span>
                            <input
                              type="text"
                              value={koipyForm.option?.UploadURL || ""}
                              onChange={(e) =>
                                updateKoipyOpt({ UploadURL: e.target.value })
                              }
                              placeholder="https://speed.cloudflare.com/__up"
                              className="field-input text-xs"
                            />
                          </label>

                          <div className="space-y-1 text-xs font-medium text-[var(--ink-2)] sm:col-span-2">
                            <div className="flex items-center justify-between gap-2">
                              <span>
                                {t("动态测速文件池 (speed_files，每行一个 URL)")}
                              </span>
                              {(koipyForm.speed_files || []).length > 0 && (
                                <span className="text-[11px] font-normal tabular-nums text-[var(--muted)]">
                                  {t(
                                    "{0} 个地址",
                                    (koipyForm.speed_files || []).length
                                  )}
                                </span>
                              )}
                            </div>
                            <textarea
                              rows={3}
                              value={speedFilesDraft}
                              onFocus={() => {
                                speedFilesFocusedRef.current = true;
                              }}
                              onChange={(e) => {
                                const raw = e.target.value;
                                setSpeedFilesDraft(raw);
                                const list = raw
                                  .split(/\r?\n/)
                                  .map((s) => s.trim())
                                  .filter(Boolean);
                                setKoipyForm((p) => ({
                                  ...p,
                                  speed_files: list,
                                }));
                              }}
                              onBlur={() => {
                                speedFilesFocusedRef.current = false;
                                const list = speedFilesDraft
                                  .split(/\r?\n/)
                                  .map((s) => s.trim())
                                  .filter(Boolean);
                                setKoipyForm((p) => ({
                                  ...p,
                                  speed_files: list,
                                }));
                                setSpeedFilesDraft(list.join("\n"));
                              }}
                              placeholder={
                                "https://speed.cloudflare.com/__down?bytes=50000000\nhttps://cachefly.cachefly.net/100mb.test"
                              }
                              className="field-input font-mono text-[11px]"
                            />
                            <p className="text-[11px] font-normal text-[var(--muted)]">
                              {t(
                                "将 Download URL 设为 DYNAMIC:ALL 时，每次测速会从上方地址池动态选取测速文件。"
                              )}
                            </p>
                          </div>

                          <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                            <span>{t("下载时长（秒）")}</span>
                            <input
                              type="number"
                              min={0}
                              value={koipyForm.option?.DownloadDuration || ""}
                              onChange={(e) =>
                                updateKoipyOpt({
                                  DownloadDuration: Number(e.target.value) || 0,
                                })
                              }
                              className="field-input tabular-nums"
                            />
                          </label>
                          <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                            <span>{t("下载线程数")}</span>
                            <input
                              type="number"
                              min={0}
                              value={koipyForm.option?.DownloadThreading || ""}
                              onChange={(e) =>
                                updateKoipyOpt({
                                  DownloadThreading:
                                    Number(e.target.value) || 0,
                                })
                              }
                              className="field-input tabular-nums"
                            />
                          </label>

                          <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                            <span>{t("上传时长（秒）")}</span>
                            <input
                              type="number"
                              min={0}
                              value={koipyForm.option?.UploadDuration || ""}
                              onChange={(e) =>
                                updateKoipyOpt({
                                  UploadDuration: Number(e.target.value) || 0,
                                })
                              }
                              className="field-input tabular-nums"
                            />
                          </label>
                          <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                            <span>{t("上传线程数")}</span>
                            <input
                              type="number"
                              min={0}
                              value={koipyForm.option?.UploadThreading || ""}
                              onChange={(e) =>
                                updateKoipyOpt({
                                  UploadThreading: Number(e.target.value) || 0,
                                })
                              }
                              className="field-input tabular-nums"
                            />
                          </label>

                          <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                            <span>Ping Address</span>
                            <input
                              type="text"
                              value={koipyForm.option?.PingAddress || ""}
                              onChange={(e) =>
                                updateKoipyOpt({ PingAddress: e.target.value })
                              }
                              placeholder="https://www.gstatic.com/generate_204"
                              className="field-input text-xs"
                            />
                          </label>
                          <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                            <span>STUN URL</span>
                            <input
                              type="text"
                              value={koipyForm.option?.STUNURL || ""}
                              onChange={(e) =>
                                updateKoipyOpt({ STUNURL: e.target.value })
                              }
                              placeholder="udp://stun.miwifi.com:3478"
                              className="field-input text-xs"
                            />
                          </label>

                          <div className="grid grid-cols-3 gap-2 sm:col-span-2">
                            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                              <span>{t("Ping 次数")}</span>
                              <input
                                type="number"
                                min={0}
                                value={koipyForm.option?.PingAverageOver || ""}
                                onChange={(e) =>
                                  updateKoipyOpt({
                                    PingAverageOver:
                                      Number(e.target.value) || 0,
                                  })
                                }
                                className="field-input tabular-nums"
                              />
                            </label>
                            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                              <span>{t("任务重试")}</span>
                              <input
                                type="number"
                                min={0}
                                value={koipyForm.option?.TaskRetry || ""}
                                onChange={(e) =>
                                  updateKoipyOpt({
                                    TaskRetry: Number(e.target.value) || 0,
                                  })
                                }
                                className="field-input tabular-nums"
                              />
                            </label>
                            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                              <span>{t("任务超时(ms)")}</span>
                              <input
                                type="number"
                                min={0}
                                value={koipyForm.option?.TaskTimeout || ""}
                                onChange={(e) =>
                                  updateKoipyOpt({
                                    TaskTimeout: Number(e.target.value) || 0,
                                  })
                                }
                                className="field-input tabular-nums"
                              />
                            </label>
                          </div>

                          <label className="space-y-1 text-xs font-medium text-[var(--ink-2)] sm:col-span-2">
                            <span>{t("DNS 服务器（逗号分隔）")}</span>
                            <input
                              type="text"
                              value={dnsDraft}
                              onFocus={() => {
                                dnsFocusedRef.current = true;
                              }}
                              onChange={(e) => {
                                const raw = e.target.value;
                                setDnsDraft(raw);
                                const list = raw
                                  .split(/[,，\s]+/)
                                  .map((s) => s.trim())
                                  .filter(Boolean);
                                updateKoipyOpt({
                                  DNSServers: list.length > 0 ? list : undefined,
                                });
                              }}
                              onBlur={() => {
                                dnsFocusedRef.current = false;
                                const list = dnsDraft
                                  .split(/[,，\s]+/)
                                  .map((s) => s.trim())
                                  .filter(Boolean);
                                updateKoipyOpt({
                                  DNSServers: list.length > 0 ? list : undefined,
                                });
                                setDnsDraft(list.join(", "));
                              }}
                              placeholder="1.1.1.1, 8.8.8.8"
                              className="field-input font-mono text-xs"
                            />
                          </label>
                        </div>

                        <div className="border-t border-[var(--line)] pt-3">
                          <SpeedLimitsFields
                            value={normalizeSpeedLimits(koipyForm)}
                            onChange={(speed) =>
                              setKoipyForm((p) => ({ ...p, ...speed }))
                            }
                            title={t(
                              "任务级测速时长与线程覆写限制（0 = 沿用全局设置）"
                            )}
                            subtitle={t(
                              "任务发起时指定的时长与线程会按需覆写发往 MiaoSpeed 的请求参数，并受此上限约束。"
                            )}
                            globalReference={settings.speed}
                          />
                        </div>

                        <Toggle
                          checked={Boolean(koipyForm.hidden)}
                          onChange={(v) =>
                            setKoipyForm((p) => ({ ...p, hidden: v }))
                          }
                          label={t("对普通成员隐藏此节点（仅管理员可见）")}
                        />
                      </div>
                    )}
                  </div>

                  <div className="flex justify-end gap-2">
                    <button
                      type="button"
                      onClick={onClose}
                      className="btn-secondary rounded-lg px-4 py-2 text-xs font-medium"
                    >
                      {t("取消")}
                    </button>
                    <button
                      type="submit"
                      disabled={koipySaving}
                      className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
                    >
                      {koipySaving && (
                        <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      )}
                      {t("保存并热生效")}
                    </button>
                  </div>
                </form>
              )}
            </>
          )}
        </div>
      )}

      {/* Mode 3: Remote Worker / Local */}
      {addMode === "standard" && (
        <form onSubmit={onSaveStandard} className="space-y-4">
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("节点 ID")}</span>
              <input
                type="text"
                required
                value={stdForm.id}
                onChange={(e) =>
                  setStdForm((p) => ({ ...p, id: e.target.value }))
                }
                placeholder="remote-jp-1"
                className="field-input font-mono"
              />
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("显示名称")}</span>
              <input
                type="text"
                value={stdForm.name}
                onChange={(e) =>
                  setStdForm((p) => ({ ...p, name: e.target.value }))
                }
                placeholder={t("东京远端执行点")}
                className="field-input"
              />
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("节点类型")}</span>
              <Select
                ariaLabel={t("节点类型")}
                value={stdForm.kind}
                onChange={(v) =>
                  setStdForm((p) => ({
                    ...p,
                    kind: v as "remote" | "local" | "agent",
                  }))
                }
                options={[
                  { value: "remote", label: t("远端 Worker") },
                  { value: "local", label: t("本机执行器") },
                ]}
              />
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("最大并发节点数")}</span>
              <input
                type="number"
                min={1}
                max={128}
                value={stdForm.max_concurrent_nodes}
                onChange={(e) =>
                  setStdForm((p) => ({
                    ...p,
                    max_concurrent_nodes: Number(e.target.value),
                  }))
                }
                className="field-input tabular-nums"
              />
            </label>
            {stdForm.kind === "remote" && (
              <>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("Worker 地址")}</span>
                  <input
                    type="url"
                    required
                    value={stdForm.address}
                    onChange={(e) =>
                      setStdForm((p) => ({ ...p, address: e.target.value }))
                    }
                    placeholder="https://worker.example.com"
                    className="field-input font-mono"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("认证 Token（可选）")}</span>
                  <input
                    type="password"
                    value={stdForm.token}
                    onChange={(e) =>
                      setStdForm((p) => ({
                        ...p,
                        token: e.target.value,
                        clear_token: false,
                      }))
                    }
                    className="field-input font-mono"
                  />
                </label>
              </>
            )}
          </div>

          <div className="border-t border-[var(--line)] pt-3">
            <SpeedLimitsFields
              value={stdForm.speed}
              onChange={(speed) => setStdForm((p) => ({ ...p, speed }))}
              title={t("单节点测速时长与线程覆盖（0 = 沿用全局设置）")}
              subtitle={t("留 0 则自动继承「检测能力 → 全局测速与任务上限」的设置。")}
              globalReference={settings.speed}
            />
          </div>

          <div className="flex justify-end gap-2">
            <button
              type="button"
              onClick={onClose}
              className="btn-secondary rounded-lg px-4 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              disabled={stdSaving}
              className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
            >
              {stdSaving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
              {t("保存节点")}
            </button>
          </div>
        </form>
      )}
    </Modal>
  );
}

export function StandardBackendEditModal({
  open,
  onClose,
  editing,
  settings,
  form,
  setForm,
  saving,
  onSave,
  onApplyPreset,
}: {
  open: boolean;
  onClose: () => void;
  editing: AdminBackendDetail | null;
  settings: SystemSettingsView;
  form: StandardBackendFormState;
  setForm: React.Dispatch<React.SetStateAction<StandardBackendFormState>>;
  saving: boolean;
  onSave: (e: React.FormEvent) => void;
  onApplyPreset: (presetId: string) => void;
}) {
  const jsonValidation = useMemo(
    () => validateTargetsJson(form.targetsJson),
    [form.targetsJson]
  );

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={t("编辑测速后端")}
      subtitle={editing ? `${editing.name} (${editing.id})` : ""}
      size="lg"
      footer={
        <>
          <button
            type="button"
            onClick={onClose}
            className="btn-secondary rounded-lg px-4 py-2 text-xs font-medium"
          >
            {t("取消")}
          </button>
          <button
            type="submit"
            form="std-edit-form"
            disabled={saving || !jsonValidation.valid}
            className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
          >
            {saving && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
            {t("保存修改")}
          </button>
        </>
      }
    >
      <form id="std-edit-form" onSubmit={onSave} className="space-y-4">
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("显示名称")}</span>
            <input
              type="text"
              required
              value={form.name}
              onChange={(e) =>
                setForm((p) => ({ ...p, name: e.target.value }))
              }
              className="field-input"
            />
          </label>
          <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("最大并发节点数")}</span>
            <input
              type="number"
              min={1}
              max={128}
              value={form.max_concurrent_nodes}
              onChange={(e) =>
                setForm((p) => ({
                  ...p,
                  max_concurrent_nodes: Number(e.target.value),
                }))
              }
              className="field-input tabular-nums"
            />
          </label>
          {form.kind === "remote" && (
            <>
              <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <span>{t("Worker 地址")}</span>
                <input
                  type="url"
                  required
                  value={form.address}
                  onChange={(e) =>
                    setForm((p) => ({ ...p, address: e.target.value }))
                  }
                  className="field-input font-mono"
                />
              </label>
              <div className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                <div className="flex items-center justify-between gap-2">
                  <span>{t("认证 Token（留空保持不变）")}</span>
                  {editing?.has_token && (
                    <button
                      type="button"
                      onClick={() =>
                        setForm((p) => ({
                          ...p,
                          clear_token: !p.clear_token,
                          token: !p.clear_token ? "" : p.token,
                        }))
                      }
                      className={`inline-flex items-center gap-1 rounded-md px-1.5 py-0.5 text-[11px] font-medium transition-colors ${
                        form.clear_token
                          ? "bg-[var(--bad-soft)] text-[var(--bad)]"
                          : "text-[var(--muted)] hover:text-[var(--bad)]"
                      }`}
                    >
                      <Trash2 className="h-3 w-3" />
                      {form.clear_token ? t("保存时清除") : t("清除密钥")}
                    </button>
                  )}
                </div>
                <input
                  type="password"
                  disabled={form.clear_token}
                  value={form.token}
                  onChange={(e) =>
                    setForm((p) => ({
                      ...p,
                      token: e.target.value,
                      clear_token: false,
                    }))
                  }
                  placeholder={
                    form.clear_token
                      ? t("保存后将清空已保存的认证 Token")
                      : editing?.has_token
                        ? editing.token_hint || "••••"
                        : ""
                  }
                  className="field-input font-mono"
                />
              </div>
            </>
          )}
        </div>

        <Toggle
          checked={form.hidden}
          onChange={(v) => setForm((p) => ({ ...p, hidden: v }))}
          label={t("对普通成员隐藏此节点")}
        />

        <div className="border-t border-[var(--line)] pt-4">
          <SpeedLimitsFields
            value={form.speed}
            onChange={(speed) => setForm((p) => ({ ...p, speed }))}
            title={t("单节点测速时长与线程覆盖（0 = 沿用全局设置）")}
            globalReference={settings.speed}
          />
        </div>

        {form.kind !== "remote" && (
          <div className="space-y-2 border-t border-[var(--line)] pt-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex flex-wrap items-center gap-2">
                <span className="text-[11px] font-semibold uppercase tracking-wider text-[var(--muted)]">
                  {t("专属检测目标（JSON，留空沿用全局目标）")}
                </span>
                {form.targetsJson.trim() &&
                  (jsonValidation.valid ? (
                    <span className="inline-flex items-center gap-1 text-[11px] font-medium text-[var(--ok)] tabular-nums">
                      <CheckCircle2 className="h-3 w-3" />
                      {t("JSON 有效（{0} 条）", jsonValidation.count)}
                    </span>
                  ) : (
                    <span className="inline-flex items-center gap-1 text-[11px] font-medium text-[var(--bad)]">
                      <AlertCircle className="h-3 w-3" />
                      {t("JSON 语法错误")}
                    </span>
                  ))}
              </div>
              <div className="flex flex-wrap gap-1.5">
                {(settings.target_presets || []).map((p) => (
                  <button
                    key={p.id}
                    type="button"
                    onClick={() => onApplyPreset(p.id)}
                    className="btn-secondary rounded-lg px-2 py-1 text-[11px]"
                  >
                    + {p.name}
                  </button>
                ))}
              </div>
            </div>
            <textarea
              rows={7}
              value={form.targetsJson}
              onChange={(e) =>
                setForm((p) => ({ ...p, targetsJson: e.target.value }))
              }
              placeholder="[]"
              aria-invalid={!jsonValidation.valid}
              className={`field-input font-mono text-xs ${
                !jsonValidation.valid ? "border-[var(--bad)]" : ""
              }`}
            />
            {!jsonValidation.valid && jsonValidation.error && (
              <p className="text-[11px] text-[var(--bad)]">
                {jsonValidation.error}
              </p>
            )}
          </div>
        )}
      </form>
    </Modal>
  );
}

export function LegacyAgentMigrationModal({
  backend,
  onClose,
}: {
  backend: AdminBackendDetail | null;
  onClose: () => void;
}) {
  return (
    <Modal
      open={Boolean(backend?.migration)}
      onClose={onClose}
      title={t("迁移到轻量 shione-agent")}
      subtitle={
        backend
          ? t(
              "节点「{0}」当前运行主程序 Agent，迁移后可自动复用现有数据卷凭证，无需重新生成注册码。",
              backend.name
            )
          : ""
      }
      size="lg"
    >
      {backend?.migration && (
        <CommandTabsPanel
          commands={backend.migration}
          filename="compose.yaml"
          title={t("推荐使用 Docker Compose 无缝替换升级：")}
        />
      )}
    </Modal>
  );
}
