import React, { useRef, useState } from "react";
import {
  AlertTriangle,
  ClipboardPaste,
  FileUp,
  Gauge,
  Link2,
  Loader2,
  Trash2,
  UploadCloud,
} from "lucide-react";
import { t } from "@/i18n";
import { formatBytes, type InputSummary } from "@/lib/format";
import { Badge, Select } from "@/components/ui";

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
}: InputCanvasProps) {
  const [dragActive, setDragActive] = useState(false);
  const fileInputRef = useRef<HTMLInputElement>(null);

  return (
    <div className="border-b border-[var(--line)] p-4 sm:p-6">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <span className="step-pill shrink-0">01</span>
          <h2 className="inline-flex items-center gap-1.5 text-[15px] font-bold tracking-tight text-[var(--ink)]">
            <Link2 className="h-4 w-4 text-[var(--brand)]" aria-hidden="true" />
            <span>{t("代理节点来源")}</span>
          </h2>
          {inputSummary.kindLabel && (
            <Badge
              tone={
                inputSummary.unsupportedCount > 0 &&
                inputSummary.supportedCount === 0
                  ? "warn"
                  : "brand"
              }
              dot
              className="tabular-nums"
            >
              {inputSummary.kindLabel}
              {inputSummary.approxCount > 0 && ` · ~${inputSummary.approxCount}`}
            </Badge>
          )}
          {fileName && (
            <Badge tone="info">
              <span className="max-w-[180px] truncate">{fileName}</span>
            </Badge>
          )}
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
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
          {onPasteClipboard && (
            <button
              type="button"
              onClick={onPasteClipboard}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-3 py-1.5 text-xs font-semibold"
            >
              <ClipboardPaste className="h-3.5 w-3.5 text-[var(--brand)]" />
              {t("粘贴")}
            </button>
          )}
          <button
            type="button"
            onClick={() => fileInputRef.current?.click()}
            className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-3 py-1.5 text-xs font-medium"
          >
            <FileUp className="h-3.5 w-3.5" />
            {t("上传文件")}
          </button>
          {inputText && (
            <button
              type="button"
              onClick={onClear}
              className="btn-ghost inline-flex items-center gap-1 rounded-xl px-2.5 py-1.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--bad)]"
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
          if (f) onFileSelected(f);
        }}
        className={`relative overflow-hidden rounded-2xl border transition-all duration-150 ${
          dragActive
            ? "border-[var(--brand)] bg-[var(--brand-soft)] ring-2 ring-[var(--ring)]"
            : inputTooLarge
              ? "border-[var(--bad)] bg-[var(--bad-soft)]/35"
              : "border-[var(--line-strong)] bg-[var(--surface-2)]/42 focus-within:border-[var(--brand)] focus-within:bg-[var(--surface)] focus-within:ring-3 focus-within:ring-[var(--ring)]"
        }`}
      >
        {dragActive && (
          <div className="pointer-events-none absolute inset-0 z-10 flex flex-col items-center justify-center gap-1.5 bg-[var(--surface)]/85 text-xs font-semibold text-[var(--brand-ink)] backdrop-blur-xs">
            <UploadCloud className="h-6 w-6 text-[var(--brand)]" />
            <span>{t("释放文件以载入节点配置")}</span>
          </div>
        )}

        <textarea
          aria-label={t("订阅或代理节点配置")}
          rows={3}
          value={inputText}
          onChange={(e) => onInputTextChange(e.target.value)}
          onKeyDown={(e) => {
            if ((e.metaKey || e.ctrlKey) && e.key === "Enter" && onQuickLaunch) {
              e.preventDefault();
              onQuickLaunch();
            }
          }}
          placeholder={t(
            "粘贴订阅链接、节点分享链接（ss / ssr / vmess / vless / trojan / hy2 / socks5）、Base64 或 Clash YAML，或直接拖入配置文件…"
          )}
          className="w-full min-h-[92px] resize-y bg-transparent px-3.5 py-3 font-mono text-[13px] leading-relaxed text-[var(--ink)] placeholder:font-sans placeholder:text-[var(--muted)] focus:outline-none sm:min-h-[120px] sm:px-4 sm:py-3.5"
        />

        {(inputText.trim() || inputSummary.isHTTPURL) && (
          <div className="flex flex-wrap items-center justify-between gap-2.5 border-t border-[var(--line)] bg-[var(--surface)]/85 px-3.5 py-2 text-xs text-[var(--muted)] sm:px-4 sm:py-2.5">
            <div className="flex flex-wrap items-center gap-2 tabular-nums">
              <span>{`${formatBytes(inputByteSize)} / 16 MiB`}</span>
            </div>

            {inputSummary.isHTTPURL && (
              <div className="flex flex-wrap items-center gap-2">
                {httpKind === "auto" && onFetchSubInfo && (
                  <button
                    type="button"
                    disabled={subInfoLoading}
                    onClick={onFetchSubInfo}
                    className="btn-secondary inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-medium"
                  >
                    {subInfoLoading ? (
                      <Loader2 className="h-3 w-3 animate-spin" />
                    ) : (
                      <Gauge className="h-3 w-3 text-[var(--brand)]" />
                    )}
                    {t("查流量")}
                  </button>
                )}
                <label
                  htmlFor="http-kind-select"
                  className="font-medium text-[var(--ink-2)]"
                >
                  {t("HTTP(S) 地址用途")}
                </label>
                <Select
                  id="http-kind-select"
                  value={httpKind}
                  onChange={onHttpKindChange}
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
        )}
      </div>

      {inputSummary.unsupportedCount > 0 && (
        <div className="mt-2.5 flex items-start gap-2 rounded-xl border border-[var(--warn-line)] bg-[var(--warn-soft)]/65 px-3.5 py-2.5 text-xs text-[var(--ink)]">
          <AlertTriangle className="mt-0.5 h-4 w-4 shrink-0 text-[var(--warn)]" />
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
    </div>
  );
}
