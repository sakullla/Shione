import React, { useEffect, useMemo, useRef, useState } from "react";
import {
  AlertTriangle,
  BookmarkPlus,
  Check,
  ChevronDown,
  ChevronUp,
  ClipboardPaste,
  Code2,
  FileUp,
  Gauge,
  Layers,
  Loader2,
  Lock,
  Trash2,
  UploadCloud,
  X,
} from "lucide-react";
import { t } from "@/i18n";
import { formatBytes, type InputSummary } from "@/lib/format";
import { Select } from "@/components/ui";
import type { Subscription } from "@/types/api";

const PROTOCOL_NORMALIZE: Record<string, string> = {
  ss: "SS",
  ssr: "SSR",
  vmess: "VMess",
  vless: "VLESS",
  trojan: "Trojan",
  hy2: "HY2",
  hysteria2: "HY2",
  hysteria: "Hysteria",
  tuic: "TUIC",
  socks5: "SOCKS5",
  socks: "SOCKS",
  http: "HTTP",
  https: "HTTPS",
  anytls: "AnyTLS",
  wireguard: "WG",
};

function summarizeInputProtocols(raw: string): Array<[string, number]> {
  const trimmed = raw.trim();
  if (!trimmed) return [];
  const counts = new Map<string, number>();

  if (/^\s*proxies\s*:/m.test(trimmed)) {
    const typeMatches = trimmed.matchAll(/^\s*(?:-\s*)?type\s*:\s*["']?([a-z0-9_-]+)["']?/gim);
    for (const m of typeMatches) {
      const key = m[1].toLowerCase();
      const label = PROTOCOL_NORMALIZE[key] || key.toUpperCase();
      counts.set(label, (counts.get(label) || 0) + 1);
    }
  } else {
    const lines = trimmed.split(/\r?\n/);
    for (const line of lines) {
      const s = line.trim();
      if (!s) continue;
      const m = /^([a-z][a-z0-9+.-]*):\/\//i.exec(s);
      if (!m) continue;
      const key = m[1].toLowerCase();
      if (key === "http" || key === "https") {
        if (lines.length === 1) return [];
      }
      const label = PROTOCOL_NORMALIZE[key];
      if (!label) continue;
      counts.set(label, (counts.get(label) || 0) + 1);
    }
  }

  return Array.from(counts.entries())
    .sort((a, b) => b[1] - a[1])
    .slice(0, 4);
}

export interface InputCanvasProps {
  inputText: string;
  onInputTextChange: (val: string) => void;
  fileName: string;
  onFileSelected: (file: File) => void;
  onClear: () => void;
  onPasteClipboard?: () => void;
  onQuickLaunch?: () => void;
  onFetchSubInfo?: () => void;
  subInfoLoading?: boolean;
  httpKind: "auto" | "share_links";
  onHttpKindChange: (val: "auto" | "share_links") => void;
  inputSummary: InputSummary;
  inputByteSize: number;
  inputTooLarge: boolean;
  /** Optional parsed preview counts to display inline below input */
  previewStats?: {
    valid: number;
    filtered: number;
    selected?: number;
  } | null;
  hasActiveFilters?: boolean;
  /** Optional saved subscriptions for direct workbench loading (R3/R4) */
  subscriptions?: Subscription[];
  selectedSubscription?: Subscription | null;
  protectedSubscription?: boolean;
  loadingSubscriptionId?: string | null;
  onSelectSubscription?: (sub: Subscription) => void;
  onClearSubscription?: () => void;
  canSaveToLibrary?: boolean;
  onSaveToLibrary?: () => void;
}

export function InputCanvas({
  inputText,
  onInputTextChange,
  fileName,
  onFileSelected,
  onClear,
  onPasteClipboard,
  onQuickLaunch,
  onFetchSubInfo,
  subInfoLoading = false,
  httpKind,
  onHttpKindChange,
  inputSummary,
  inputByteSize,
  inputTooLarge,
  previewStats = null,
  hasActiveFilters = false,
  subscriptions = [],
  selectedSubscription = null,
  protectedSubscription = false,
  loadingSubscriptionId = null,
  onSelectSubscription,
  onClearSubscription,
  canSaveToLibrary = false,
  onSaveToLibrary,
}: InputCanvasProps) {
  const [dragActive, setDragActive] = useState(false);
  const [sourceExpanded, setSourceExpanded] = useState(false);
  const fileInputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    setSourceExpanded(false);
  }, [selectedSubscription?.id]);

  const quickSubs = subscriptions.slice(0, 4);
  const hasMoreSubs = subscriptions.length > 4;
  const showSaveToLibrary = Boolean(
    canSaveToLibrary &&
      onSaveToLibrary &&
      inputText.trim() &&
      !selectedSubscription &&
      !inputTooLarge
  );

  const protocolBreakdown = useMemo(
    () => (protectedSubscription ? [] : summarizeInputProtocols(inputText)),
    [inputText, protectedSubscription]
  );

  const preflightParts = useMemo(() => {
    const parts: string[] = [];
    if (previewStats) {
      parts.push(
        t("已匹配 {0} / {1} 节点", previewStats.filtered, previewStats.valid)
      );
      if (
        previewStats.selected !== undefined &&
        previewStats.selected < previewStats.filtered
      ) {
        parts.push(t("已选 {0} 节点", previewStats.selected));
      }
    } else if (inputSummary.kindLabel) {
      if (inputSummary.approxCount > 0) {
        parts.push(
          `${inputSummary.kindLabel} · ~${inputSummary.approxCount} ${t("节点")}`
        );
      } else {
        parts.push(inputSummary.kindLabel);
      }
    }
    if (protocolBreakdown.length > 0) {
      parts.push(
        protocolBreakdown.map(([proto, count]) => `${proto} ${count}`).join(" / ")
      );
    }
    if (hasActiveFilters && !previewStats) {
      parts.push(t("筛选已启用"));
    }
    if (!inputTooLarge && (fileName || inputByteSize >= 1024 * 1024)) {
      parts.push(`${formatBytes(inputByteSize)} / 16 MiB`);
    }
    return parts;
  }, [
    previewStats,
    inputSummary.kindLabel,
    inputSummary.approxCount,
    protocolBreakdown,
    hasActiveFilters,
    inputTooLarge,
    fileName,
    inputByteSize,
  ]);

  const linkedSubRate =
    selectedSubscription?.last_summary &&
    selectedSubscription.last_summary.nodes_total > 0
      ? Math.round(selectedSubscription.last_summary.pass_rate)
      : null;

  const showCollapsedLinkedSub = Boolean(
    selectedSubscription && !protectedSubscription && !sourceExpanded
  );

  return (
    <div
      className="p-5 sm:p-6"
      onDragOver={(e) => {
        if (protectedSubscription) return;
        e.preventDefault();
        setDragActive(true);
      }}
      onDragLeave={(e) => {
        if (e.currentTarget === e.target) setDragActive(false);
      }}
      onDrop={(e) => {
        if (protectedSubscription) return;
        e.preventDefault();
        setDragActive(false);
        const f = e.dataTransfer.files?.[0];
        if (f) onFileSelected(f);
      }}
    >
      {/* Header Row */}
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <h2 className="text-sm font-semibold tracking-tight text-[var(--ink)]">
            {t("代理节点来源")}
          </h2>
          {fileName && (
            <span className="max-w-[200px] truncate rounded-md bg-[var(--surface-2)] px-2 py-0.5 font-mono text-[11px] text-[var(--ink-2)]">
              {fileName}
            </span>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-1">
          <input
            ref={fileInputRef}
            type="file"
            className="hidden"
            accept=".yaml,.yml,.txt,.conf,.json,text/*"
            onChange={(e) => {
              const f = e.target.files?.[0];
              if (f) onFileSelected(f);
              e.target.value = "";
            }}
          />
          {showSaveToLibrary && (
            <button
              type="button"
              onClick={onSaveToLibrary}
              className="btn-ghost inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--brand-ink)] hover:bg-[var(--brand-soft)]"
            >
              <BookmarkPlus className="h-3.5 w-3.5" />
              <span>{t("存入订阅库")}</span>
            </button>
          )}
          {!protectedSubscription && onPasteClipboard && (
            <button
              type="button"
              onClick={onPasteClipboard}
              className="btn-ghost inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--ink-2)] hover:text-[var(--ink)]"
            >
              <ClipboardPaste className="h-3.5 w-3.5 text-[var(--brand)]" />
              {t("粘贴")}
            </button>
          )}
          {!protectedSubscription && (
            <button
              type="button"
              onClick={() => fileInputRef.current?.click()}
              className="btn-ghost inline-flex items-center gap-1.5 rounded-lg px-2.5 py-1.5 text-xs font-medium text-[var(--ink-2)] hover:text-[var(--ink)]"
            >
              <FileUp className="h-3.5 w-3.5" />
              {t("上传文件")}
            </button>
          )}
          {(inputText || protectedSubscription) && (
            <button
              type="button"
              onClick={onClear}
              className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2 py-1.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--bad)]"
            >
              <Trash2 className="h-3.5 w-3.5" />
              {protectedSubscription
                ? t("切换手动输入")
                : fileName
                  ? t("清除文件")
                  : t("清空输入")}
            </button>
          )}
        </div>
      </div>

      {/* Calm Inline Subscription Library Picker (no nested card box) */}
      {subscriptions.length > 0 && onSelectSubscription && (
        <div className="mb-3 flex flex-wrap items-center gap-1.5">
          <span className="mr-0.5 inline-flex shrink-0 items-center gap-1 text-xs text-[var(--muted)]">
            <Layers className="h-3 w-3 text-[var(--muted)]" />
            {t("订阅库")}
          </span>
          {quickSubs.map((sub) => {
            const active = selectedSubscription?.id === sub.id;
            const loadingThis = loadingSubscriptionId === sub.id;
            const rate =
              sub.last_summary && sub.last_summary.nodes_total > 0
                ? Math.round(sub.last_summary.pass_rate)
                : null;
            return (
              <button
                key={sub.id}
                type="button"
                disabled={Boolean(loadingSubscriptionId)}
                aria-pressed={active}
                title={sub.source_preview || sub.name}
                onClick={() => onSelectSubscription(sub)}
                className={`inline-flex max-w-[180px] items-center gap-1.5 rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors ${
                  active
                    ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                    : "border-[var(--line)] bg-[var(--surface-2)]/45 text-[var(--ink-2)] hover:border-[var(--line-strong)] hover:bg-[var(--surface)] hover:text-[var(--ink)]"
                }`}
              >
                {loadingThis ? (
                  <Loader2 className="h-3 w-3 shrink-0 animate-spin" />
                ) : active ? (
                  <Check className="h-3 w-3 shrink-0 text-[var(--brand)]" />
                ) : rate !== null ? (
                  <span
                    aria-hidden="true"
                    className={`h-1.5 w-1.5 shrink-0 rounded-full ${
                      rate >= 80
                        ? "bg-[var(--ok)]"
                        : rate >= 40
                          ? "bg-[var(--warn)]"
                          : "bg-[var(--bad)]"
                    }`}
                  />
                ) : null}
                <span className="truncate">{sub.name}</span>
              </button>
            );
          })}
          {hasMoreSubs && (
            <Select
              ariaLabel={t("选择更多订阅源")}
              value={selectedSubscription?.id || ""}
              onChange={(id) => {
                const target = subscriptions.find((s) => s.id === id);
                if (target) onSelectSubscription(target);
              }}
              minMenuWidth={220}
              className="min-h-7 w-auto min-w-[132px] py-0.5 text-xs"
              options={[
                { value: "", label: t("更多订阅 ({0})", subscriptions.length) },
                ...subscriptions.map((s) => ({
                  value: s.id,
                  label: s.name,
                })),
              ]}
            />
          )}
          <a
            href="#subscriptions"
            className="ml-auto shrink-0 text-xs font-medium text-[var(--muted)] hover:text-[var(--brand-ink)]"
          >
            {t("管理全部")}
          </a>
        </div>
      )}

      {protectedSubscription && selectedSubscription ? (
        <div className="rounded-lg border border-[var(--brand-line)] bg-[var(--brand-soft)]/30 px-4 py-3.5">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div className="min-w-0 space-y-1">
              <div className="flex flex-wrap items-center gap-2">
                <Lock className="h-3.5 w-3.5 shrink-0 text-[var(--brand)]" />
                <span className="text-sm font-semibold text-[var(--ink)]">
                  {selectedSubscription.name}
                </span>
                <span className="text-xs font-medium text-[var(--brand-ink)]">
                  · {t("群受保护订阅源")}
                </span>
              </div>
              {selectedSubscription.source_preview && (
                <p className="font-mono text-xs text-[var(--muted)]">
                  {selectedSubscription.source_preview}
                </p>
              )}
              <p className="text-xs leading-relaxed text-[var(--ink-2)]">
                {t(
                  "为保护群订阅凭据安全，原始链接仅在服务端加密存储并直接用于本次测速，不会向普通群成员展示明文。您仍可在下方自定义测速后端、检测项与筛选条件后直接开测。"
                )}
              </p>
            </div>
            <button
              type="button"
              onClick={onClear}
              className="btn-secondary shrink-0 rounded-lg px-3 py-1.5 text-xs font-medium"
            >
              {t("改用手动输入")}
            </button>
          </div>
        </div>
      ) : (
        <>
          {/* Linked Subscription Summary Bar (collapses raw YAML/links by default) */}
          {selectedSubscription && (
            <div
              className={`flex flex-wrap items-center justify-between gap-2.5 rounded-lg border border-[var(--brand-line)] bg-[var(--brand-soft)]/30 px-3.5 py-2.5 ${
                sourceExpanded ? "mb-2.5" : ""
              }`}
            >
              <div className="flex min-w-0 flex-1 items-center gap-2.5">
                <span
                  aria-hidden="true"
                  className={`h-2 w-2 shrink-0 rounded-full ${
                    linkedSubRate === null
                      ? "bg-[var(--brand)]"
                      : linkedSubRate >= 80
                        ? "bg-[var(--ok)]"
                        : linkedSubRate >= 40
                          ? "bg-[var(--warn)]"
                          : "bg-[var(--bad)]"
                  }`}
                />
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
                    <span className="truncate text-xs font-semibold text-[var(--ink)]">
                      {selectedSubscription.name}
                    </span>
                    {selectedSubscription.source_preview && (
                      <span className="max-w-[240px] truncate font-mono text-[11px] text-[var(--muted)]">
                        {selectedSubscription.source_preview}
                      </span>
                    )}
                  </div>
                  {showCollapsedLinkedSub && preflightParts.length > 0 && (
                    <div className="mt-0.5 truncate text-[11px] tabular-nums text-[var(--muted)]">
                      {preflightParts.join(" · ")}
                    </div>
                  )}
                </div>
              </div>

              <div className="flex shrink-0 items-center gap-1">
                {inputSummary.isHTTPURL &&
                  httpKind === "auto" &&
                  onFetchSubInfo &&
                  showCollapsedLinkedSub && (
                    <button
                      type="button"
                      disabled={subInfoLoading || inputTooLarge}
                      onClick={onFetchSubInfo}
                      className="btn-ghost inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-[var(--brand-ink)]"
                    >
                      {subInfoLoading ? (
                        <Loader2 className="h-3 w-3 animate-spin" />
                      ) : (
                        <Gauge className="h-3 w-3" />
                      )}
                      {t("查流量")}
                    </button>
                  )}
                <button
                  type="button"
                  aria-expanded={sourceExpanded}
                  onClick={() => setSourceExpanded((v) => !v)}
                  className="btn-ghost inline-flex items-center gap-1 rounded-md px-2 py-1 text-xs font-medium text-[var(--ink-2)] hover:text-[var(--ink)]"
                >
                  <Code2 className="h-3.5 w-3.5 text-[var(--muted)]" />
                  <span>{sourceExpanded ? t("收起原文") : t("编辑原文")}</span>
                  {sourceExpanded ? (
                    <ChevronUp className="h-3 w-3 text-[var(--muted)]" />
                  ) : (
                    <ChevronDown className="h-3 w-3 text-[var(--muted)]" />
                  )}
                </button>
                {onClearSubscription && (
                  <button
                    type="button"
                    aria-label={t("取消关联订阅")}
                    title={t("取消关联订阅")}
                    onClick={onClearSubscription}
                    className="btn-ghost rounded-md p-1 text-[var(--muted)] hover:text-[var(--ink)]"
                  >
                    <X className="h-3.5 w-3.5" />
                  </button>
                )}
              </div>
            </div>
          )}

          {/* Direct Source Editor (hidden when a saved subscription is collapsed) */}
          {!showCollapsedLinkedSub && (
            <div className="relative">
              {dragActive && (
                <div className="pointer-events-none absolute inset-0 z-10 flex flex-col items-center justify-center gap-1.5 rounded-lg border border-dashed border-[var(--brand)] bg-[var(--surface)]/92 text-xs font-semibold text-[var(--brand-ink)] backdrop-blur-xs">
                  <UploadCloud className="h-6 w-6 text-[var(--brand)]" />
                  <span>{t("释放文件以载入节点配置")}</span>
                </div>
              )}

              <textarea
                aria-label={t("订阅或代理节点配置")}
                rows={4}
                value={inputText}
                onChange={(e) => onInputTextChange(e.target.value)}
                onKeyDown={(e) => {
                  if (
                    (e.metaKey || e.ctrlKey) &&
                    e.key === "Enter" &&
                    onQuickLaunch
                  ) {
                    e.preventDefault();
                    onQuickLaunch();
                  }
                }}
                placeholder={t(
                  "粘贴订阅链接、节点分享链接（ss / ssr / vmess / vless / trojan / hy2 / socks5）、Base64 或 Clash YAML，或直接拖入配置文件…"
                )}
                aria-invalid={inputTooLarge}
                autoCapitalize="off"
                autoCorrect="off"
                spellCheck={false}
                className="source-editor block min-h-[108px] w-full resize-y rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/35 px-3.5 py-2.5 font-mono text-[13px] leading-relaxed text-[var(--ink)] transition-colors placeholder:font-sans placeholder:text-[var(--muted)] focus:bg-[var(--surface)] sm:min-h-[120px] sm:px-4 sm:py-3"
              />
            </div>
          )}

          {/* Concise Inline Preflight Summary + HTTP URL controls */}
          {((!showCollapsedLinkedSub && preflightParts.length > 0) ||
            (!showCollapsedLinkedSub && inputSummary.isHTTPURL)) && (
            <div className="mt-2 flex flex-wrap items-center justify-between gap-2 text-xs">
              {!showCollapsedLinkedSub && preflightParts.length > 0 ? (
                <div className="min-w-0 truncate tabular-nums text-[var(--muted)]">
                  {preflightParts.join(" · ")}
                </div>
              ) : (
                <span />
              )}

              {!showCollapsedLinkedSub && inputSummary.isHTTPURL && (
                <div className="flex flex-wrap items-center gap-2">
                  <Select
                    id="http-kind-select"
                    ariaLabel={t("HTTP(S) 地址用途")}
                    value={httpKind}
                    onChange={onHttpKindChange}
                    minMenuWidth={220}
                    className="min-h-8 w-auto min-w-[180px] py-0.5 text-xs"
                    options={[
                      { value: "auto", label: t("自动识别（订阅链接）") },
                      {
                        value: "share_links",
                        label: t("作为单个 HTTP(S) 代理节点"),
                      },
                    ]}
                  />
                  {httpKind === "auto" && onFetchSubInfo && (
                    <button
                      type="button"
                      disabled={subInfoLoading || inputTooLarge}
                      onClick={onFetchSubInfo}
                      className="btn-secondary inline-flex min-h-8 shrink-0 items-center gap-1.5 rounded-lg px-2.5 py-1 text-xs font-medium text-[var(--brand-ink)]"
                    >
                      {subInfoLoading ? (
                        <Loader2 className="h-3.5 w-3.5 animate-spin" />
                      ) : (
                        <Gauge className="h-3.5 w-3.5" />
                      )}
                      {t("查流量")}
                    </button>
                  )}
                </div>
              )}
            </div>
          )}

          {inputSummary.unsupportedCount > 0 && (
            <div className="mt-2.5 flex items-start gap-2 rounded-lg bg-[var(--warn-soft)]/70 px-3 py-2 text-xs text-[var(--ink)]">
              <AlertTriangle className="mt-0.5 h-3.5 w-3.5 shrink-0 text-[var(--warn)]" />
              <div className="leading-relaxed">
                {t(
                  "检测到暂不支持直接解析的分享链接协议（{0}，共 {1} 条），建议改用 Clash / Mihomo YAML 配置文件或通过 Sub-Store 转换后导入。",
                  inputSummary.unsupportedSchemes.join(", "),
                  inputSummary.unsupportedCount
                )}
              </div>
            </div>
          )}

          {inputTooLarge && (
            <p className="mt-2 text-xs font-medium text-[var(--bad)]">
              {t(
                "输入内容已超过 16 MiB 上限（当前 {0}），请精简后再试。",
                formatBytes(inputByteSize)
              )}
            </p>
          )}
        </>
      )}
    </div>
  );
}
