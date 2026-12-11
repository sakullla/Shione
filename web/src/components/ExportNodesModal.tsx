import React, { useEffect, useMemo, useRef, useState } from "react";
import {
  AlertTriangle,
  Copy,
  Download,
  FileCode2,
  Link2,
  Loader2,
  Sparkles,
} from "lucide-react";
import { getLang, t } from "@/i18n";
import { useToast } from "@/context/ToastContext";
import { apiPost } from "@/lib/api";
import { copyText, downloadTextFile } from "@/lib/format";
import { AlertBanner, Badge, Modal, Select, Toggle } from "@/components/ui";
import type {
  ExportNodesRequest,
  ExportNodesResponse,
  TaskResult,
} from "@/types/api";

export function ExportNodesModal({
  open,
  onClose,
  taskId,
  result,
  initialSearch,
  initialStatus,
  initialBackendId,
  itemLabels,
}: {
  open: boolean;
  onClose: () => void;
  taskId: string;
  result: TaskResult;
  initialSearch: string;
  initialStatus: "all" | "healthy" | "issues";
  initialBackendId: string;
  itemLabels: Map<string, string>;
}) {
  const { toast } = useToast();
  const lang = getLang();

  const [format, setFormat] = useState<"mihomo_yaml" | "share_links" | "base64">(
    "mihomo_yaml"
  );
  const [naming, setNaming] = useState<"original" | "with_metrics">("original");
  const [search, setSearch] = useState(initialSearch);
  const [status, setStatus] = useState<"all" | "healthy" | "issues">(
    initialStatus
  );
  const [maxLatency, setMaxLatency] = useState("");
  const [minDownload, setMinDownload] = useState("");
  const [requireUnlocks, setRequireUnlocks] = useState<string[]>([]);
  const [requireFullUnlock, setRequireFullUnlock] = useState(false);
  const [protocols, setProtocols] = useState<string[]>([]);
  const [backendScope, setBackendScope] = useState<string>(
    result.backends.length > 1
      ? initialBackendId || result.backends[0] || "any"
      : result.backends[0] || ""
  );

  const [preview, setPreview] = useState<ExportNodesResponse | null>(null);
  const [previewLoading, setPreviewLoading] = useState(false);
  const [previewError, setPreviewError] = useState("");
  const [exporting, setExporting] = useState<"copy" | "download" | null>(null);
  const seqRef = useRef(0);

  // Sync inherited filters whenever modal opens
  useEffect(() => {
    if (!open) return;
    setSearch(initialSearch);
    setStatus(initialStatus);
    setBackendScope(
      result.backends.length > 1
        ? initialBackendId || result.backends[0] || "any"
        : result.backends[0] || ""
    );
    setPreviewError("");
  }, [open, initialSearch, initialStatus, initialBackendId, result.backends]);

  const serviceItems = useMemo(
    () => (result.selected_items || []).filter((id) => id.startsWith("service.")),
    [result.selected_items]
  );

  const availableProtocols = useMemo(() => {
    const set = new Set<string>();
    for (const proto of Object.values(result.node_protocols || {})) {
      const clean = String(proto || "").trim().toLowerCase();
      if (clean) set.add(clean);
    }
    return Array.from(set).sort();
  }, [result.node_protocols]);

  const requestPayload = useMemo<ExportNodesRequest>(() => {
    const req: ExportNodesRequest = {
      format,
      naming,
      status,
      search: search.trim() || undefined,
      protocols: protocols.length > 0 ? protocols : undefined,
      require_unlocks: requireUnlocks.length > 0 ? requireUnlocks : undefined,
      require_full_unlock: requireFullUnlock || undefined,
    };
    const latNum = Number(maxLatency);
    if (Number.isFinite(latNum) && latNum > 0) {
      req.max_latency_ms = latNum;
    }
    const dlNum = Number(minDownload);
    if (Number.isFinite(dlNum) && dlNum > 0) {
      req.min_download_mbps = dlNum;
    }
    if (result.backends.length > 1) {
      if (backendScope === "any" || backendScope === "all") {
        req.backend_mode = backendScope;
      } else if (backendScope) {
        req.backend_mode = "single";
        req.backend_id = backendScope;
      }
    } else if (result.backends[0]) {
      req.backend_mode = "single";
      req.backend_id = result.backends[0];
    }
    return req;
  }, [
    format,
    naming,
    status,
    search,
    protocols,
    requireUnlocks,
    requireFullUnlock,
    maxLatency,
    minDownload,
    backendScope,
    result.backends,
  ]);

  // Live debounced preview count + skipped diagnostics
  useEffect(() => {
    if (!open || !taskId) return;
    const seq = ++seqRef.current;
    const timer = window.setTimeout(async () => {
      setPreviewLoading(true);
      setPreviewError("");
      try {
        const res = await apiPost<ExportNodesResponse>(
          `/v1/tasks/${encodeURIComponent(taskId)}/export-nodes`,
          { ...requestPayload, preview_only: true }
        );
        if (seq !== seqRef.current) return;
        setPreview(res);
      } catch (err) {
        if (seq !== seqRef.current) return;
        setPreview(null);
        setPreviewError(
          err instanceof Error ? err.message : t("无法预览导出节点。")
        );
      } finally {
        if (seq === seqRef.current) setPreviewLoading(false);
      }
    }, 220);
    return () => window.clearTimeout(timer);
  }, [open, taskId, requestPayload]);

  async function runExport(action: "copy" | "download") {
    if (!taskId || exporting) return;
    setExporting(action);
    try {
      const res = await apiPost<ExportNodesResponse>(
        `/v1/tasks/${encodeURIComponent(taskId)}/export-nodes`,
        { ...requestPayload, preview_only: false }
      );
      setPreview(res);
      const content = res.content || "";
      if (!content) {
        toast(t("没有可导出的节点配置，请尝试切换为 Mihomo YAML。"), "warn");
        return;
      }
      if (action === "copy") {
        const ok = await copyText(content);
        toast(
          ok
            ? t("已复制 {0} 个节点配置到剪贴板。", res.exported_count)
            : t("复制失败"),
          ok ? "ok" : "error"
        );
      } else {
        downloadTextFile(
          res.filename || "shione-nodes.yaml",
          content,
          res.content_type || "text/plain;charset=utf-8"
        );
        toast(t("已下载 {0}（{1} 个节点）。", res.filename, res.exported_count), "ok");
      }
    } catch (err) {
      toast(err instanceof Error ? err.message : t("导出失败"), "error");
    } finally {
      setExporting(null);
    }
  }

  const matched = preview?.matched_count ?? 0;
  const exported = preview?.exported_count ?? 0;
  const skipped = preview?.skipped_count ?? 0;
  const canExportAction =
    !previewLoading && !previewError && matched > 0 && exported > 0 && !exporting;

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={t("导出可用节点")}
      subtitle={t("仅任务发起人本人可基于原始节点快照筛选导出，不消耗月度额度。")}
      size="lg"
      footer={
        <div className="flex w-full flex-wrap items-center justify-between gap-3">
          <div className="text-xs text-[var(--muted)] tabular-nums">
            {previewLoading ? (
              <span className="inline-flex items-center gap-1.5">
                <Loader2 className="h-3.5 w-3.5 animate-spin text-[var(--brand)]" />
                {t("正在统计匹配节点…")}
              </span>
            ) : preview ? (
              <span>
                {t("匹配 {0} / {1} 个节点", preview.matched_count, preview.total_nodes)}
                {format !== "mihomo_yaml" && preview.skipped_count > 0
                  ? ` · ${t("可导出 {0} 个，跳过 {1} 个", preview.exported_count, preview.skipped_count)}`
                  : ""}
              </span>
            ) : null}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onClick={onClose}
              className="btn-secondary rounded-xl px-3.5 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="button"
              disabled={!canExportAction}
              onClick={() => runExport("copy")}
              className="btn-secondary inline-flex items-center gap-1.5 rounded-xl px-3.5 py-2 text-xs font-semibold"
            >
              {exporting === "copy" ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Copy className="h-3.5 w-3.5" />
              )}
              {t("复制配置")}
            </button>
            <button
              type="button"
              disabled={!canExportAction}
              onClick={() => runExport("download")}
              className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
            >
              {exporting === "download" ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Download className="h-3.5 w-3.5" />
              )}
              {t("下载文件")}
            </button>
          </div>
        </div>
      }
    >
      <div className="space-y-5 text-xs">
        {/* Format Selection */}
        <div className="space-y-2">
          <div className="font-semibold text-[var(--ink)]">{t("导出格式")}</div>
          <div className="grid grid-cols-1 gap-2.5 sm:grid-cols-3">
            {(
              [
                [
                  "mihomo_yaml",
                  "Mihomo / Clash YAML",
                  t("无损保留全部传输与嵌套字段"),
                  <FileCode2 key="y" className="h-4 w-4" />,
                  true,
                ],
                [
                  "share_links",
                  t("通用分享链接"),
                  t("每行一条标准代理 URI"),
                  <Link2 key="l" className="h-4 w-4" />,
                  false,
                ],
                [
                  "base64",
                  t("Base64 订阅"),
                  t("分享链接 Base64 编码文本"),
                  <Sparkles key="b" className="h-4 w-4" />,
                  false,
                ],
              ] as const
            ).map(([id, label, desc, icon, rec]) => {
              const active = format === id;
              return (
                <button
                  key={id}
                  type="button"
                  onClick={() => setFormat(id)}
                  className={`flex items-start gap-2.5 rounded-2xl border p-3.5 text-left transition-all ${
                    active
                      ? "border-[var(--brand)] bg-[var(--brand-soft)] shadow-[var(--shadow-xs)] ring-1 ring-inset ring-[var(--brand-line)]"
                      : "border-[var(--line)] bg-[var(--surface)] hover:border-[var(--line-strong)] hover:bg-[var(--surface-2)]/50"
                  }`}
                >
                  <span
                    className={`mt-0.5 flex h-8 w-8 shrink-0 items-center justify-center rounded-xl transition-colors ${
                      active
                        ? "bg-[var(--brand)] text-[var(--brand-on)] shadow-[var(--shadow-xs)]"
                        : "bg-[var(--surface-2)] text-[var(--muted)]"
                    }`}
                  >
                    {icon}
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-1.5 font-semibold text-[var(--ink)]">
                      <span className="truncate">{label}</span>
                      {rec && <Badge tone="brand">{t("推荐")}</Badge>}
                    </div>
                    <div className="mt-0.5 text-[11px] leading-snug text-[var(--muted)]">
                      {desc}
                    </div>
                  </div>
                </button>
              );
            })}
          </div>
        </div>

        {/* Filter Controls */}
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <label className="space-y-1 font-medium text-[var(--ink-2)]">
            <span>{t("节点关键词")}</span>
            <input
              type="text"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
              placeholder={t("继承当前搜索词，可留空")}
              className="field-input py-1.5 text-xs"
            />
          </label>
          <label className="space-y-1 font-medium text-[var(--ink-2)]">
            <span>{t("节点状态")}</span>
            <Select
              ariaLabel={t("节点状态")}
              value={status}
              onChange={(v) => setStatus(v as "all" | "healthy" | "issues")}
              className="py-1.5 text-xs"
              options={[
                { value: "all", label: t("全部节点") },
                { value: "healthy", label: t("仅正常节点") },
                { value: "issues", label: t("仅异常节点") },
              ]}
            />
          </label>

          <div className="space-y-1">
            <label className="block font-medium text-[var(--ink-2)]">
              {t("最大延迟上限 (ms)")}
            </label>
            <input
              type="number"
              min={0}
              value={maxLatency}
              onChange={(e) => setMaxLatency(e.target.value)}
              placeholder={t("不限")}
              className="field-input py-1.5 text-xs tabular-nums"
            />
            <div className="flex flex-wrap gap-1 pt-0.5">
              {[
                { label: t("不限"), val: "" },
                { label: "100ms", val: "100" },
                { label: "200ms", val: "200" },
                { label: "350ms", val: "350" },
              ].map((chip) => (
                <button
                  key={chip.label}
                  type="button"
                  onClick={() => setMaxLatency(chip.val)}
                  className={`rounded-full border px-2.5 py-0.5 text-[10.5px] font-medium tabular-nums transition-colors ${
                    maxLatency === chip.val
                      ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                      : "border-[var(--line)] bg-[var(--surface)] text-[var(--muted)] hover:border-[var(--line-strong)] hover:text-[var(--ink)]"
                  }`}
                >
                  {chip.label}
                </button>
              ))}
            </div>
          </div>

          <div className="space-y-1">
            <label className="block font-medium text-[var(--ink-2)]">
              {t("最低下载速度 (Mbps)")}
            </label>
            <input
              type="number"
              min={0}
              step="any"
              value={minDownload}
              onChange={(e) => setMinDownload(e.target.value)}
              placeholder={t("不限")}
              className="field-input py-1.5 text-xs tabular-nums"
            />
            <div className="flex flex-wrap gap-1 pt-0.5">
              {[
                { label: t("不限"), val: "" },
                { label: "10 Mbps", val: "10" },
                { label: "50 Mbps", val: "50" },
                { label: "100 Mbps", val: "100" },
              ].map((chip) => (
                <button
                  key={chip.label}
                  type="button"
                  onClick={() => setMinDownload(chip.val)}
                  className={`rounded-full border px-2.5 py-0.5 text-[10.5px] font-medium tabular-nums transition-colors ${
                    minDownload === chip.val
                      ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                      : "border-[var(--line)] bg-[var(--surface)] text-[var(--muted)] hover:border-[var(--line-strong)] hover:text-[var(--ink)]"
                  }`}
                >
                  {chip.label}
                </button>
              ))}
            </div>
          </div>
        </div>

        {/* Multi-backend scope selector */}
        {result.backends.length > 1 && (
          <label className="block space-y-1 font-medium text-[var(--ink-2)]">
            <span>{t("多后端达标口径")}</span>
            <Select
              ariaLabel={t("多后端达标口径")}
              value={backendScope}
              onChange={setBackendScope}
              className="py-1.5 text-xs"
              options={[
                ...result.backends.map((bid) => ({
                  value: bid,
                  label: t("按测速后端：{0}", result.backend_names?.[bid] || bid),
                })),
                { value: "any", label: t("任一测速后端达标") },
                { value: "all", label: t("全部测速后端均达标") },
              ]}
            />
          </label>
        )}

        {/* Required unlocks */}
        {serviceItems.length > 0 && (
          <div className="space-y-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="font-medium text-[var(--ink-2)]">
                {t("必须解锁服务（可选）")}
              </span>
              {requireUnlocks.length > 0 && (
                <Toggle
                  checked={requireFullUnlock}
                  onChange={setRequireFullUnlock}
                  label={t("仅完整解锁（排除仅自制/部分解锁）")}
                />
              )}
            </div>
            <div className="flex flex-wrap gap-1.5">
              {serviceItems.map((id) => {
                const active = requireUnlocks.includes(id);
                return (
                  <button
                    key={id}
                    type="button"
                    onClick={() =>
                      setRequireUnlocks((prev) =>
                        prev.includes(id)
                          ? prev.filter((x) => x !== id)
                          : [...prev, id]
                      )
                    }
                    className={`rounded-full border px-3 py-1 text-xs font-medium transition-colors ${
                      active
                        ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                        : "border-[var(--line)] bg-[var(--surface)] text-[var(--muted)] hover:border-[var(--line-strong)] hover:text-[var(--ink)]"
                    }`}
                  >
                    {itemLabels.get(id) || id}
                  </button>
                );
              })}
            </div>
          </div>
        )}

        {/* Protocols */}
        {availableProtocols.length > 1 && (
          <div className="space-y-1.5">
            <span className="block font-medium text-[var(--ink-2)]">
              {t("限定代理协议（留空不限）")}
            </span>
            <div className="flex flex-wrap gap-1.5">
              {availableProtocols.map((proto) => {
                const active = protocols.includes(proto);
                return (
                  <button
                    key={proto}
                    type="button"
                    onClick={() =>
                      setProtocols((prev) =>
                        prev.includes(proto)
                          ? prev.filter((x) => x !== proto)
                          : [...prev, proto]
                      )
                    }
                    className={`rounded-full border px-2.5 py-0.5 font-mono text-[11px] font-medium uppercase transition-colors ${
                      active
                        ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                        : "border-[var(--line)] text-[var(--muted)] hover:text-[var(--ink)]"
                    }`}
                  >
                    {proto}
                  </button>
                );
              })}
            </div>
          </div>
        )}

        {/* Naming mode */}
        <div className="space-y-1.5 border-t border-[var(--line)] pt-3">
          <div className="font-medium text-[var(--ink-2)]">{t("节点命名方式")}</div>
          <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
            {(
              [
                ["original", t("保留原节点名称"), t("保持原始订阅中的节点名不变")],
                [
                  "with_metrics",
                  t("附加实测标签"),
                  t("追加出口地区、延迟与下载速率，如 [JP · 42ms · 120Mbps]"),
                ],
              ] as const
            ).map(([mode, lbl, desc]) => (
              <button
                key={mode}
                type="button"
                onClick={() => setNaming(mode)}
                className={`rounded-2xl border px-3.5 py-2.5 text-left transition-all ${
                  naming === mode
                    ? "border-[var(--brand)] bg-[var(--brand-soft)] ring-1 ring-inset ring-[var(--brand-line)]"
                    : "border-[var(--line)] bg-[var(--surface)] hover:border-[var(--line-strong)] hover:bg-[var(--surface-2)]/50"
                }`}
              >
                <div className="font-semibold text-[var(--ink)]">{lbl}</div>
                <div className="mt-0.5 text-[11px] text-[var(--muted)]">{desc}</div>
              </button>
            ))}
          </div>
        </div>

        {/* Diagnostics: error, zero matches, or skipped URI nodes */}
        {previewError && (
          <AlertBanner tone="bad" title={previewError} />
        )}

        {!previewLoading && !previewError && preview && matched === 0 && (
          <AlertBanner
            tone="warn"
            title={t("当前筛选条件下没有匹配节点")}
          >
            {t("请放宽延迟上限、下载速度、解锁服务或协议筛选条件后重试。")}
          </AlertBanner>
        )}

        {!previewLoading &&
          !previewError &&
          preview &&
          skipped > 0 &&
          format !== "mihomo_yaml" && (
            <AlertBanner
              tone="warn"
              title={t("{0} 个节点含复杂传输字段，无法无损转为标准分享链接", skipped)}
              actions={
                <button
                  type="button"
                  onClick={() => setFormat("mihomo_yaml")}
                  className="btn-secondary rounded-lg px-2.5 py-1 text-xs font-medium"
                >
                  {t("改用 Mihomo YAML 无损导出")}
                </button>
              }
            >
              <div className="mt-1.5 space-y-1 text-[11px]">
                <p>
                  {t(
                    "为避免静默丢弃嵌套参数导致客户端连接失败，以下节点已从分享链接中跳过，建议改用 Mihomo YAML 完整导出："
                  )}
                </p>
                <ul className="max-h-28 space-y-0.5 overflow-y-auto pt-1">
                  {(preview.skipped || []).slice(0, 8).map((s, i) => (
                    <li key={`${s.name}-${i}`} className="flex items-start gap-1.5">
                      <AlertTriangle className="mt-0.5 h-3 w-3 shrink-0 text-[var(--warn)]" />
                      <span>
                        <strong>{s.name}</strong> ({s.protocol}):{" "}
                        {lang === "en" ? s.reason_en || s.reason : s.reason}
                      </span>
                    </li>
                  ))}
                  {(preview.skipped || []).length > 8 && (
                    <li className="text-[var(--muted)]">
                      {t("另有 {0} 个已跳过节点未展开。", (preview.skipped || []).length - 8)}
                    </li>
                  )}
                </ul>
              </div>
            </AlertBanner>
          )}
      </div>
    </Modal>
  );
}
