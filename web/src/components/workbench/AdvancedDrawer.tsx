import React, { useState } from "react";
import { ChevronUp, Filter, Gauge, SlidersHorizontal } from "lucide-react";
import { t } from "@/i18n";
import {
  allowedThreadPresets,
  ENGINE_MAX_THREADS,
  type ResolvedSpeed,
} from "@/lib/speedEffective";
import { FilterPresetsBar } from "@/components/workbench/FilterPresetsBar";
import { SegmentedControl, Select, Toggle } from "@/components/ui";
import type { BackendDispatchMode } from "@/types/api";

const PROTOCOL_OPTIONS = [
  "ss",
  "ssr",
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

export interface AdvancedDrawerProps {
  onClose: () => void;
  activeTab?: "filter" | "params";
  onTabChange?: (tab: "filter" | "params") => void;
  hasActiveFilters: boolean;
  includeText: string;
  onChangeIncludeText: (v: string) => void;
  excludeText: string;
  onChangeExcludeText: (v: string) => void;
  includeRegex: string;
  onChangeIncludeRegex: (v: string) => void;
  includeRegexErr: string;
  excludeRegex: string;
  onChangeExcludeRegex: (v: string) => void;
  excludeRegexErr: string;
  selectedProtocols: string[];
  onToggleProtocol: (proto: string) => void;
  onResetFilters: () => void;

  selectedBackendsCount: number;
  hasDownloadItem: boolean;
  hasUploadItem: boolean;
  effectiveSpeed: ResolvedSpeed;
  downloadSec: string;
  onChangeDownloadSec: (v: string) => void;
  uploadSec: string;
  onChangeUploadSec: (v: string) => void;
  downloadThreads: string;
  onChangeDownloadThreads: (v: string) => void;
  uploadThreads: string;
  onChangeUploadThreads: (v: string) => void;
  perNodeDlMiB: string;
  onChangePerNodeDlMiB: (v: string) => void;
  perNodeUlMiB: string;
  onChangePerNodeUlMiB: (v: string) => void;
  concurrency: string;
  onChangeConcurrency: (v: string) => void;
  singleTimeout: string;
  onChangeSingleTimeout: (v: string) => void;
  defaultSingleTimeout: number;
  scriptTimeout: string;
  onChangeScriptTimeout: (v: string) => void;
  defaultScriptTimeout: number;
  sortBy: string;
  onChangeSortBy: (v: string) => void;
  backendMode?: BackendDispatchMode;
  onChangeBackendMode?: (v: BackendDispatchMode) => void;
  ephemeral: boolean;
  onChangeEphemeral: (v: boolean) => void;
}

export function AdvancedDrawer({
  onClose,
  activeTab,
  onTabChange,
  hasActiveFilters,
  includeText,
  onChangeIncludeText,
  excludeText,
  onChangeExcludeText,
  includeRegex,
  onChangeIncludeRegex,
  includeRegexErr,
  excludeRegex,
  onChangeExcludeRegex,
  excludeRegexErr,
  selectedProtocols,
  onToggleProtocol,
  onResetFilters,
  selectedBackendsCount,
  hasDownloadItem,
  hasUploadItem,
  effectiveSpeed,
  downloadSec,
  onChangeDownloadSec,
  uploadSec,
  onChangeUploadSec,
  downloadThreads,
  onChangeDownloadThreads,
  uploadThreads,
  onChangeUploadThreads,
  perNodeDlMiB,
  onChangePerNodeDlMiB,
  perNodeUlMiB,
  onChangePerNodeUlMiB,
  concurrency,
  onChangeConcurrency,
  singleTimeout,
  onChangeSingleTimeout,
  defaultSingleTimeout,
  scriptTimeout,
  onChangeScriptTimeout,
  defaultScriptTimeout,
  sortBy,
  onChangeSortBy,
  backendMode = "parallel",
  onChangeBackendMode,
  ephemeral,
  onChangeEphemeral,
}: AdvancedDrawerProps) {
  const [internalTab, setInternalTab] = useState<"filter" | "params">("filter");
  const tab = activeTab ?? internalTab;
  const setTab = (next: "filter" | "params") => {
    setInternalTab(next);
    onTabChange?.(next);
  };
  const showBandwidthParams = hasDownloadItem || hasUploadItem;

  return (
    <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/35 p-4">
      <div className="mb-4 flex flex-wrap items-center justify-between gap-2 border-b border-[var(--line)] pb-3">
        <SegmentedControl<"filter" | "params">
          size="sm"
          ariaLabel={t("高级设置分组")}
          value={tab}
          onChange={setTab}
          options={[
            {
              value: "filter",
              label: t("代理节点筛选"),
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
          onClick={onClose}
          className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2 py-1 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
        >
          <ChevronUp className="h-3.5 w-3.5" />
          {t("收起高级设置")}
        </button>
      </div>

      {tab === "filter" && (
        <div className="space-y-4">
          <FilterPresetsBar
            includeText={includeText}
            excludeText={excludeText}
            onChangeInclude={onChangeIncludeText}
            onChangeExclude={onChangeExcludeText}
            onResetFilters={onResetFilters}
            hasActiveFilters={hasActiveFilters}
          />

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("仅保留名称包含（逗号分隔）")}</span>
              <input
                type="text"
                value={includeText}
                onChange={(e) => onChangeIncludeText(e.target.value)}
                placeholder={t("例如：香港, 日本, IPLC")}
                className="field-input"
              />
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("排除名称包含（逗号分隔）")}</span>
              <input
                type="text"
                value={excludeText}
                onChange={(e) => onChangeExcludeText(e.target.value)}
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
                onChange={(e) => onChangeIncludeRegex(e.target.value)}
                placeholder="(?i)HK|JP|SG"
                className="field-input font-mono text-xs"
              />
              {includeRegexErr && (
                <p className="text-xs text-[var(--bad)]">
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
                onChange={(e) => onChangeExcludeRegex(e.target.value)}
                placeholder="(?i)expire|traffic"
                className="field-input font-mono text-xs"
              />
              {excludeRegexErr && (
                <p className="text-xs text-[var(--bad)]">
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
                    onClick={() => onToggleProtocol(proto)}
                    className={`rounded-lg border px-2.5 py-1 font-mono text-xs font-medium uppercase transition-colors ${
                      active
                        ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                        : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--muted)] hover:border-[var(--brand-line)] hover:text-[var(--ink)]"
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

      {tab === "params" && (
        <div className="space-y-4">
          {showBandwidthParams && (
            <div className="space-y-3 rounded-xl border border-[var(--brand-line)] bg-[var(--brand-soft)]/30 p-3.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-1.5 text-xs font-semibold text-[var(--brand-ink)]">
                  <Gauge className="h-3.5 w-3.5" />
                  {t("带宽测速参数")}
                </div>
                <span className="text-xs text-[var(--muted)] tabular-nums">
                  {selectedBackendsCount > 1
                    ? t("多后端取各测速后端最小生效默认与上限")
                    : t("留空按所选测速后端生效默认执行")}
                </span>
              </div>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                {hasDownloadItem && (
                  <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span className="flex items-center justify-between gap-1">
                      <span>{t("下载测速时长（秒）")}</span>
                      {effectiveSpeed.max_download_seconds > 0 && (
                        <span className="text-[11px] font-normal text-[var(--muted)] tabular-nums">
                          {t("上限 {0}s", effectiveSpeed.max_download_seconds)}
                        </span>
                      )}
                    </span>
                    <input
                      type="number"
                      min={1}
                      max={effectiveSpeed.max_download_seconds || 120}
                      value={downloadSec}
                      onChange={(e) => onChangeDownloadSec(e.target.value)}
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
                        <span className="text-[11px] font-normal text-[var(--muted)] tabular-nums">
                          {t("上限 {0}s", effectiveSpeed.max_upload_seconds)}
                        </span>
                      )}
                    </span>
                    <input
                      type="number"
                      min={1}
                      max={effectiveSpeed.max_upload_seconds || 120}
                      value={uploadSec}
                      onChange={(e) => onChangeUploadSec(e.target.value)}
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
                        <span className="text-[11px] font-normal text-[var(--muted)] tabular-nums">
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
                      onChange={(e) => onChangeDownloadThreads(e.target.value)}
                      placeholder={t(
                        "默认 {0} 线程",
                        effectiveSpeed.default_download_threads
                      )}
                      className="field-input tabular-nums"
                    />
                    <div className="flex flex-wrap gap-1 pt-0.5">
                      <button
                        type="button"
                        onClick={() => onChangeDownloadThreads("")}
                        className={`rounded-md border px-2 py-0.5 text-[11px] font-medium tabular-nums transition-colors ${
                          !downloadThreads
                            ? "border-[var(--brand)] bg-[var(--brand)] text-[var(--brand-on)]"
                            : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--muted)] hover:text-[var(--ink)]"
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
                          onClick={() => onChangeDownloadThreads(String(n))}
                          className={`rounded-md border px-2 py-0.5 text-[11px] font-medium tabular-nums transition-colors ${
                            downloadThreads === String(n)
                              ? "border-[var(--brand)] bg-[var(--brand)] text-[var(--brand-on)]"
                              : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--muted)] hover:text-[var(--ink)]"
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
                        <span className="text-[11px] font-normal text-[var(--muted)] tabular-nums">
                          {t("上限 {0} 线程", effectiveSpeed.max_upload_threads)}
                        </span>
                      )}
                    </div>
                    <input
                      type="number"
                      min={1}
                      max={
                        effectiveSpeed.max_upload_threads || ENGINE_MAX_THREADS
                      }
                      value={uploadThreads}
                      onChange={(e) => onChangeUploadThreads(e.target.value)}
                      placeholder={t(
                        "默认 {0} 线程",
                        effectiveSpeed.default_upload_threads
                      )}
                      className="field-input tabular-nums"
                    />
                    <div className="flex flex-wrap gap-1 pt-0.5">
                      <button
                        type="button"
                        onClick={() => onChangeUploadThreads("")}
                        className={`rounded-md border px-2 py-0.5 text-[11px] font-medium tabular-nums transition-colors ${
                          !uploadThreads
                            ? "border-[var(--brand)] bg-[var(--brand)] text-[var(--brand-on)]"
                            : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--muted)] hover:text-[var(--ink)]"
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
                          onClick={() => onChangeUploadThreads(String(n))}
                          className={`rounded-md border px-2 py-0.5 text-[11px] font-medium tabular-nums transition-colors ${
                            uploadThreads === String(n)
                              ? "border-[var(--brand)] bg-[var(--brand)] text-[var(--brand-on)]"
                              : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--muted)] hover:text-[var(--ink)]"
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
                      onChange={(e) => onChangePerNodeDlMiB(e.target.value)}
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
                      onChange={(e) => onChangePerNodeUlMiB(e.target.value)}
                      placeholder={t("不限")}
                      className="field-input tabular-nums"
                    />
                  </label>
                )}
              </div>
            </div>
          )}

          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("节点并发数")}</span>
              <input
                type="number"
                min={1}
                max={64}
                value={concurrency}
                onChange={(e) => onChangeConcurrency(e.target.value)}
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
                onChange={(e) => onChangeSingleTimeout(e.target.value)}
                placeholder={String(defaultSingleTimeout)}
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
                onChange={(e) => onChangeScriptTimeout(e.target.value)}
                placeholder={String(defaultScriptTimeout)}
                className="field-input tabular-nums"
              />
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("报告节点排序")}</span>
              <Select
                ariaLabel={t("报告节点排序")}
                value={sortBy}
                onChange={onChangeSortBy}
                options={SORT_OPTIONS.map((opt) => ({
                  value: opt.value,
                  label: t(opt.label),
                }))}
              />
            </label>
          </div>

          {selectedBackendsCount >= 2 && onChangeBackendMode && (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[var(--line)] bg-[var(--surface)] px-3.5 py-3">
              <div className="space-y-0.5">
                <div className="text-xs font-semibold text-[var(--ink)]">
                  {t("多后端调度模式")}
                </div>
                <p className="text-xs text-[var(--muted)]">
                  {backendMode === "serial"
                    ? t("按所选顺序逐一执行各测速后端，避免节点同时被多端压测互相干扰。")
                    : backendMode === "pipeline"
                      ? t("前一个测速后端产出首个节点进度后即启动下一个后端，兼顾总耗时与出口带宽错峰。")
                      : t("所有已选测速后端同时并行执行，总耗时更短（默认）。")}
                </p>
              </div>
              <SegmentedControl<BackendDispatchMode>
                size="sm"
                ariaLabel={t("多后端调度模式")}
                value={backendMode}
                onChange={onChangeBackendMode}
                options={[
                  { value: "parallel", label: t("并发联测") },
                  { value: "pipeline", label: t("流水线") },
                  { value: "serial", label: t("串行依次") },
                ]}
              />
            </div>
          )}

          <div className="border-t border-[var(--line)] pt-3">
            <Toggle
              checked={ephemeral}
              onChange={onChangeEphemeral}
              label={t("本次任务使用零存留模式")}
              description={t(
                "测试结果仅保留在内存中供临时查看与导出（15 分钟后自动销毁），不写入数据库历史记录。"
              )}
            />
          </div>
        </div>
      )}
    </div>
  );
}
