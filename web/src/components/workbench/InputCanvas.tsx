import React, { useRef, useState } from "react";
import { ClipboardPaste, FileUp, Link2, Trash2, UploadCloud } from "lucide-react";
import { t } from "@/i18n";
import { formatBytes } from "@/lib/format";
import { Badge, Select } from "@/components/ui";

export interface InputCanvasProps {
  inputText: string;
  onInputTextChange: (val: string) => void;
  fileName: string;
  onFileSelected: (file: File) => void;
  onClear: () => void;
  onPasteClipboard?: () => void;
  onQuickLaunch?: () => void;
  httpKind: "auto" | "share_links";
  onHttpKindChange: (val: "auto" | "share_links") => void;
  inputSummary: {
    kindLabel: string;
    approxCount: number;
    isHTTPURL: boolean;
  };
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
  httpKind,
  onHttpKindChange,
  inputSummary,
  inputByteSize,
  inputTooLarge,
}: InputCanvasProps) {
  const [dragActive, setDragActive] = useState(false);
  const fileInputRef = useRef<HTMLInputElement>(null);

  return (
    <div className="border-b border-[var(--line)] p-5 sm:p-6">
      <div className="mb-3.5 flex flex-wrap items-center justify-between gap-2.5">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <span className="step-pill shrink-0">01</span>
          <h2 className="inline-flex items-center gap-1.5 text-[15px] font-bold tracking-tight text-[var(--ink)]">
            <Link2 className="h-4 w-4 text-[var(--brand)]" aria-hidden="true" />
            <span>{t("代理节点来源")}</span>
          </h2>
          {inputSummary.kindLabel && (
            <Badge tone="brand" dot className="tabular-nums">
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
          rows={4}
          value={inputText}
          onChange={(e) => onInputTextChange(e.target.value)}
          onKeyDown={(e) => {
            if ((e.metaKey || e.ctrlKey) && e.key === "Enter" && onQuickLaunch) {
              e.preventDefault();
              onQuickLaunch();
            }
          }}
          placeholder={t(
            "粘贴订阅链接、节点分享链接（ss / vmess / vless / trojan / hy2）、Base64 或 Clash YAML，或直接拖入配置文件…"
          )}
          className="w-full min-h-[124px] resize-y bg-transparent px-4 py-3.5 font-mono text-[13px] leading-relaxed text-[var(--ink)] placeholder:font-sans placeholder:text-[var(--muted)] focus:outline-none"
        />

        <div className="flex flex-wrap items-center justify-between gap-2.5 border-t border-[var(--line)] bg-[var(--surface)]/85 px-4 py-2.5 text-xs text-[var(--muted)]">
          <div className="flex flex-wrap items-center gap-2 tabular-nums">
            <span>
              {inputText.trim()
                ? `${formatBytes(inputByteSize)} / 16 MiB`
                : t("支持订阅链接、Base64、节点分享链接或拖入 Clash / Mihomo YAML")}
            </span>
          </div>

          {inputSummary.isHTTPURL && (
            <div className="flex flex-wrap items-center gap-2">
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
      </div>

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
