import React, { useMemo, useState } from "react";
import {
  AlertCircle,
  Check,
  ChevronDown,
  ChevronUp,
  Loader2,
} from "lucide-react";
import { t } from "@/i18n";
import { useToast } from "@/context/ToastContext";
import { apiPost, apiPut } from "@/lib/api";
import { MiB } from "@/lib/format";
import {
  Modal,
  SearchInput,
  SegmentedControl,
  Select,
  Toggle,
} from "@/components/ui";
import { BackendPicker, type BackendPickerItem } from "@/components/BackendPicker";
import {
  CATEGORY_LABELS,
  PROTOCOL_OPTIONS,
  SORT_OPTIONS,
  parseCommaList,
  validateRegex,
  type PresetFormState,
} from "./accountHelpers";
import type {
  BackendDispatchMode,
  CatalogView,
  NodeFilter,
  Rule,
  TaskParams,
  TestItem,
} from "@/types/api";

export function AccountPresetModal({
  open,
  onClose,
  activeGroup,
  catalog,
  presetForm,
  setPresetForm,
  initialAdvOpen,
  onSaved,
}: {
  open: boolean;
  onClose: () => void;
  activeGroup: string;
  catalog: CatalogView | null;
  presetForm: PresetFormState;
  setPresetForm: React.Dispatch<React.SetStateAction<PresetFormState>>;
  initialAdvOpen: boolean;
  onSaved: () => Promise<void>;
}) {
  const { toast } = useToast();
  const [presetItemSearch, setPresetItemSearch] = useState("");
  const [presetAdvOpen, setPresetAdvOpen] = useState(initialAdvOpen);
  const [savingPreset, setSavingPreset] = useState(false);
  const [saveError, setSaveError] = useState("");

  // Sync advanced section state when modal opens for a different rule
  React.useEffect(() => {
    if (open) {
      setPresetItemSearch("");
      setPresetAdvOpen(initialAdvOpen);
      setSaveError("");
    }
  }, [open, initialAdvOpen, presetForm.id]);

  const backendsById = useMemo(() => {
    const map = new Map<string, CatalogView["backends"][number]>();
    for (const b of catalog?.backends || []) {
      map.set(b.id, b);
    }
    return map;
  }, [catalog?.backends]);

  const backendPickerItems = useMemo<BackendPickerItem[]>(() => {
    const checkedSet = new Set(presetForm.backends);
    return (catalog?.backends || []).map((b) => {
      const offline = b.state === "offline";
      return {
        id: b.id,
        name: b.name || b.id,
        state: b.state,
        online: !offline,
        hidden: b.hidden,
        disabled: offline && !checkedSet.has(b.id),
        searchText: b.kind,
        title: offline ? t("该测速后端当前离线，不可选择。") : b.name || b.id,
      };
    });
  }, [catalog?.backends, presetForm.backends]);

  const maxBackends = Math.max(1, catalog?.max_backends || 1);

  const groupedPresetItems = useMemo(() => {
    const q = presetItemSearch.trim().toLowerCase();
    const groups = new Map<string, TestItem[]>();
    for (const item of catalog?.items || []) {
      if (
        q &&
        !item.label.toLowerCase().includes(q) &&
        !item.id.toLowerCase().includes(q) &&
        !(item.description || "").toLowerCase().includes(q)
      ) {
        continue;
      }
      const cat = item.category || "connectivity";
      if (!groups.has(cat)) groups.set(cat, []);
      groups.get(cat)!.push(item);
    }
    return Array.from(groups.entries());
  }, [catalog?.items, presetItemSearch]);

  const presetIncludeRegexErr = useMemo(
    () => validateRegex(presetForm.includeRegex),
    [presetForm.includeRegex]
  );
  const presetExcludeRegexErr = useMemo(
    () => validateRegex(presetForm.excludeRegex),
    [presetForm.excludeRegex]
  );

  function togglePresetBackend(id: string) {
    const target = backendsById.get(id);
    const exists = presetForm.backends.includes(id);
    if (exists) {
      setPresetForm((p) => ({
        ...p,
        backends: p.backends.filter((x) => x !== id),
      }));
      return;
    }
    if (target?.state === "offline") {
      toast(t("该测速后端当前离线，不可选择。"), "warn");
      return;
    }
    if (maxBackends <= 1) {
      setPresetForm((p) => ({ ...p, backends: [id] }));
      return;
    }
    if (presetForm.backends.length >= maxBackends) {
      toast(t("单次测试最多同时选择 {0} 个测速后端。", maxBackends), "warn");
      return;
    }
    setPresetForm((p) => ({ ...p, backends: [...p.backends, id] }));
  }

  function togglePresetItem(item: TestItem) {
    const checked = presetForm.items.includes(item.id);
    if (checked) {
      setPresetForm((p) => ({
        ...p,
        items: p.items.filter((x) => x !== item.id),
      }));
      return;
    }
    if (!item.enabled) {
      toast(item.reason || t("该检测项当前不可用。"), "warn");
      return;
    }
    setPresetForm((p) => ({ ...p, items: [...p.items, item.id] }));
  }

  async function savePreset(e: React.FormEvent) {
    e.preventDefault();
    const cleanName = presetForm.name.trim();
    if (!cleanName) {
      const msg = t("请填写预设名称。");
      setSaveError(msg);
      toast(msg, "warn");
      return;
    }
    if (presetForm.items.length === 0) {
      const msg = t("请至少选择 1 个检测项。");
      setSaveError(msg);
      toast(msg, "warn");
      return;
    }
    if (presetForm.backends.length === 0) {
      const msg = t("请先选择至少 1 个在线测速后端。");
      setSaveError(msg);
      toast(msg, "warn");
      return;
    }
    if (presetIncludeRegexErr || presetExcludeRegexErr) {
      const msg = presetIncludeRegexErr || presetExcludeRegexErr;
      setSaveError(msg);
      toast(msg, "error");
      return;
    }

    const filter: NodeFilter = {
      include: parseCommaList(presetForm.includeText),
      exclude: parseCommaList(presetForm.excludeText),
      include_regex: presetForm.includeRegex.trim() || undefined,
      exclude_regex: presetForm.excludeRegex.trim() || undefined,
      protocols: presetForm.protocols,
    };

    const params: TaskParams = {};
    if (Number(presetForm.downloadSec) > 0) {
      params.download_seconds = Math.floor(Number(presetForm.downloadSec));
    }
    if (Number(presetForm.uploadSec) > 0) {
      params.upload_seconds = Math.floor(Number(presetForm.uploadSec));
    }
    if (Number(presetForm.downloadThreads) > 0) {
      params.download_threads = Math.floor(Number(presetForm.downloadThreads));
    }
    if (Number(presetForm.uploadThreads) > 0) {
      params.upload_threads = Math.floor(Number(presetForm.uploadThreads));
    }
    if (Number(presetForm.concurrency) > 0) {
      params.concurrency = Math.floor(Number(presetForm.concurrency));
    }
    if (Number(presetForm.singleTimeout) > 0) {
      params.single_timeout_seconds = Math.floor(
        Number(presetForm.singleTimeout)
      );
    }
    if (Number(presetForm.scriptTimeout) > 0) {
      params.script_timeout_seconds = Math.floor(
        Number(presetForm.scriptTimeout)
      );
    }
    if (presetForm.sort_by) {
      params.sort_by = presetForm.sort_by;
    }
    if (
      presetForm.backends.length >= 2 &&
      (presetForm.backendMode === "serial" ||
        presetForm.backendMode === "pipeline")
    ) {
      params.backend_mode = presetForm.backendMode;
    }

    const dlCap =
      Number(presetForm.perNodeDlMiB) > 0
        ? Math.round(Number(presetForm.perNodeDlMiB) * MiB)
        : 0;
    const ulCap =
      Number(presetForm.perNodeUlMiB) > 0
        ? Math.round(Number(presetForm.perNodeUlMiB) * MiB)
        : 0;

    const body = {
      group_id: activeGroup || undefined,
      name: cleanName,
      description: presetForm.description.trim(),
      is_default: presetForm.is_default,
      sort_by: presetForm.sort_by,
      filter,
      items: presetForm.items,
      backends: presetForm.backends,
      params,
      per_node_limit:
        dlCap > 0 || ulCap > 0
          ? { download_bytes: dlCap, upload_bytes: ulCap }
          : undefined,
    };

    setSaveError("");
    setSavingPreset(true);
    try {
      const isEdit = Boolean(presetForm.id);
      if (isEdit) {
        await apiPut<Rule>(
          `/v1/rules/${encodeURIComponent(presetForm.id)}`,
          body
        );
        toast(t("已更新常用预设「{0}」。", cleanName), "ok");
      } else {
        await apiPost<Rule>("/v1/rules", body);
        toast(t("已保存常用预设「{0}」。", cleanName), "ok");
      }
      onClose();
      await onSaved();
    } catch (err) {
      const msg = err instanceof Error ? err.message : t("保存预设失败");
      setSaveError(msg);
      toast(msg, "error");
    } finally {
      setSavingPreset(false);
    }
  }

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={presetForm.id ? t("编辑常用预设") : t("新建常用预设")}
      subtitle={t("配置预设名称、检测项、测速后端及高级筛选参数。")}
      size="xl"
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
            form="preset-editor-form"
            disabled={
              savingPreset ||
              !presetForm.name.trim() ||
              presetForm.items.length === 0 ||
              presetForm.backends.length === 0 ||
              Boolean(presetIncludeRegexErr) ||
              Boolean(presetExcludeRegexErr)
            }
            className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
          >
            {savingPreset && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
            {presetForm.id ? t("保存修改") : t("创建预设")}
          </button>
        </>
      }
    >
      <form
        id="preset-editor-form"
        onSubmit={savePreset}
        className="space-y-5"
      >
        {saveError && (
          <div
            role="alert"
            className="rounded-lg border border-[var(--bad-line)] bg-[var(--bad-soft)] px-3.5 py-2.5 text-xs font-medium text-[var(--bad)]"
          >
            {saveError}
          </div>
        )}
        <div className="grid grid-cols-1 gap-3.5 sm:grid-cols-3">
          <label className="space-y-1.5 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("预设名称")}</span>
            <input
              type="text"
              required
              aria-invalid={Boolean(saveError) && !presetForm.name.trim()}
              value={presetForm.name}
              onChange={(e) => {
                setPresetForm((p) => ({ ...p, name: e.target.value }));
                if (saveError) setSaveError("");
              }}
              placeholder={t("例如：香港解锁速测")}
              className="field-input"
            />
          </label>
          <label className="space-y-1.5 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("说明（可选）")}</span>
            <input
              type="text"
              value={presetForm.description}
              onChange={(e) =>
                setPresetForm((p) => ({ ...p, description: e.target.value }))
              }
              placeholder={t("简短用途备注")}
              className="field-input"
            />
          </label>
          <label className="space-y-1.5 text-xs font-medium text-[var(--ink-2)]">
            <span>{t("默认排序")}</span>
            <Select
              ariaLabel={t("默认排序")}
              value={presetForm.sort_by}
              onChange={(v) => setPresetForm((p) => ({ ...p, sort_by: v }))}
              options={SORT_OPTIONS.map((o) => ({
                value: o.value,
                label: t(o.label),
              }))}
            />
          </label>
        </div>

        {/* Preset Test Items */}
        <div className="space-y-2.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-xs font-semibold text-[var(--ink)]">
              {t("测试项目")} ({presetForm.items.length})
            </span>
            {catalog && catalog.quick_presets.length > 0 && (
              <div className="flex flex-wrap items-center gap-1.5">
                {catalog.quick_presets.map((qp) => (
                  <button
                    key={qp.id}
                    type="button"
                    onClick={() =>
                      setPresetForm((p) => ({
                        ...p,
                        items: [...(qp.items || [])],
                      }))
                    }
                    className="rounded-full border border-[var(--line)] bg-[var(--surface-2)]/70 px-2.5 py-0.5 text-[11px] font-medium text-[var(--ink-2)] transition-colors hover:border-[var(--brand-line)] hover:text-[var(--brand-ink)]"
                  >
                    {qp.name}
                  </button>
                ))}
              </div>
            )}
          </div>

          {catalog ? (
            <div className="rounded-xl border border-[var(--line)] bg-[var(--surface-2)]/35 p-3.5">
              <div className="mb-3">
                <SearchInput
                  size="sm"
                  value={presetItemSearch}
                  onChange={setPresetItemSearch}
                  placeholder={t("搜索检测项名称或 ID…")}
                />
              </div>
              <div className="max-h-56 space-y-3 overflow-y-auto pr-1">
                {groupedPresetItems.map(([cat, list]) => (
                  <div key={cat}>
                    <div className="mb-1.5 text-[11px] font-semibold uppercase tracking-wider text-[var(--muted)]">
                      {t(CATEGORY_LABELS[cat] || cat)}
                    </div>
                    <div className="flex flex-wrap gap-1.5">
                      {list.map((item) => {
                        const checked = presetForm.items.includes(item.id);
                        return (
                          <button
                            key={item.id}
                            type="button"
                            aria-pressed={checked}
                            disabled={!item.enabled && !checked}
                            onClick={() => togglePresetItem(item)}
                            className={`inline-flex items-center gap-1 rounded-lg border px-2.5 py-1 text-xs font-medium transition-colors ${
                              checked
                                ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                : item.enabled
                                  ? "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)]"
                                  : "cursor-not-allowed border-[var(--line)] bg-[var(--surface-2)] text-[var(--muted)] opacity-55"
                            }`}
                          >
                            {checked && <Check className="h-3 w-3" />}
                            <span>{item.label}</span>
                          </button>
                        );
                      })}
                    </div>
                  </div>
                ))}
              </div>
            </div>
          ) : (
            <p className="text-xs text-[var(--muted)]">
              {t("已选 {0} 项检测", presetForm.items.length)}
            </p>
          )}
        </div>

        {/* Preset Required Backends */}
        {catalog && catalog.backends.length > 0 && (
          <div className="space-y-2">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-semibold text-[var(--ink)]">
                {t("测速后端")} *
              </span>
              <span className="text-[11px] tabular-nums text-[var(--muted)]">
                {maxBackends > 1
                  ? t(
                      "已选 {0} / 最多 {1} 个",
                      presetForm.backends.length,
                      maxBackends
                    )
                  : presetForm.backends.length > 0
                    ? t("已选 1 个（单选）")
                    : t("请至少选择 1 个在线测速后端")}
              </span>
            </div>
            {presetForm.backends.length === 0 && (
              <div className="flex items-center gap-1.5 rounded-xl border border-[var(--warn-line)] bg-[var(--warn-soft)]/60 px-3 py-2 text-xs text-[var(--ink)]">
                <AlertCircle className="h-3.5 w-3.5 shrink-0 text-[var(--warn)]" />
                <span>{t("请先选择至少 1 个在线测速后端。")}</span>
              </div>
            )}
            <BackendPicker
              items={backendPickerItems}
              selectedIds={presetForm.backends}
              onToggle={togglePresetBackend}
              alwaysShowToolbar
              columns={3}
              maxHeightClass="max-h-56"
            />
          </div>
        )}

        {/* Collapsible Filter & Params */}
        <div className="overflow-hidden rounded-xl border border-[var(--line)]">
          <button
            type="button"
            onClick={() => setPresetAdvOpen((v) => !v)}
            className="flex w-full items-center justify-between px-4 py-3 text-left text-xs font-semibold text-[var(--ink)] transition-colors hover:bg-[var(--surface-2)]/45"
          >
            <span>{t("节点筛选与执行参数（可选）")}</span>
            {presetAdvOpen ? (
              <ChevronUp className="h-4 w-4 text-[var(--muted)]" />
            ) : (
              <ChevronDown className="h-4 w-4 text-[var(--muted)]" />
            )}
          </button>

          {presetAdvOpen && (
            <div className="space-y-4 border-t border-[var(--line)] bg-[var(--surface-2)]/20 p-4">
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("仅保留名称包含（逗号分隔）")}</span>
                  <input
                    type="text"
                    value={presetForm.includeText}
                    onChange={(e) =>
                      setPresetForm((p) => ({
                        ...p,
                        includeText: e.target.value,
                      }))
                    }
                    placeholder={t("例如：香港, 新加坡, IPLC")}
                    className="field-input"
                  />
                </label>
                <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
                  <span>{t("排除名称包含（逗号分隔）")}</span>
                  <input
                    type="text"
                    value={presetForm.excludeText}
                    onChange={(e) =>
                      setPresetForm((p) => ({
                        ...p,
                        excludeText: e.target.value,
                      }))
                    }
                    placeholder={t("例如：过期, 剩余流量, 官网")}
                    className="field-input"
                  />
                </label>
                <div className="space-y-1">
                  <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("包含正则（可选）")}</span>
                    <input
                      type="text"
                      value={presetForm.includeRegex}
                      onChange={(e) =>
                        setPresetForm((p) => ({
                          ...p,
                          includeRegex: e.target.value,
                        }))
                      }
                      className="field-input font-mono text-xs"
                    />
                  </label>
                  {presetIncludeRegexErr && (
                    <p className="text-[11px] text-[var(--bad)]">
                      {presetIncludeRegexErr}
                    </p>
                  )}
                </div>
                <div className="space-y-1">
                  <label className="block space-y-1 text-xs font-medium text-[var(--ink-2)]">
                    <span>{t("排除正则（可选）")}</span>
                    <input
                      type="text"
                      value={presetForm.excludeRegex}
                      onChange={(e) =>
                        setPresetForm((p) => ({
                          ...p,
                          excludeRegex: e.target.value,
                        }))
                      }
                      className="field-input font-mono text-xs"
                    />
                  </label>
                  {presetExcludeRegexErr && (
                    <p className="text-[11px] text-[var(--bad)]">
                      {presetExcludeRegexErr}
                    </p>
                  )}
                </div>
              </div>

              <div className="space-y-1.5">
                <span className="text-xs font-medium text-[var(--ink-2)]">
                  {t("限定代理协议（留空表示不限）")}
                </span>
                <div className="flex flex-wrap gap-1.5">
                  {PROTOCOL_OPTIONS.map((proto) => {
                    const active = presetForm.protocols.includes(proto);
                    return (
                      <button
                        key={proto}
                        type="button"
                        aria-pressed={active}
                        onClick={() =>
                          setPresetForm((p) => ({
                            ...p,
                            protocols: active
                              ? p.protocols.filter((x) => x !== proto)
                              : [...p.protocols, proto],
                          }))
                        }
                        className={`rounded-lg border px-2.5 py-0.5 font-mono text-[11px] font-medium transition-colors ${
                          active
                            ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                            : "border-[var(--line)] bg-[var(--surface)] text-[var(--muted)] hover:text-[var(--ink)]"
                        }`}
                      >
                        {proto}
                      </button>
                    );
                  })}
                </div>
              </div>

              <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
                <label className="space-y-1 text-[11px] font-medium text-[var(--ink-2)]">
                  <span>{t("下载时长（秒）")}</span>
                  <input
                    type="number"
                    min={0}
                    max={600}
                    value={presetForm.downloadSec}
                    onChange={(e) =>
                      setPresetForm((p) => ({
                        ...p,
                        downloadSec: e.target.value,
                      }))
                    }
                    placeholder={t("默认")}
                    className="field-input py-1.5 text-xs tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-[11px] font-medium text-[var(--ink-2)]">
                  <span>{t("上传时长（秒）")}</span>
                  <input
                    type="number"
                    min={0}
                    max={600}
                    value={presetForm.uploadSec}
                    onChange={(e) =>
                      setPresetForm((p) => ({
                        ...p,
                        uploadSec: e.target.value,
                      }))
                    }
                    placeholder={t("默认")}
                    className="field-input py-1.5 text-xs tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-[11px] font-medium text-[var(--ink-2)]">
                  <span>{t("下载线程")}</span>
                  <input
                    type="number"
                    min={0}
                    max={32}
                    value={presetForm.downloadThreads}
                    onChange={(e) =>
                      setPresetForm((p) => ({
                        ...p,
                        downloadThreads: e.target.value,
                      }))
                    }
                    placeholder={t("默认")}
                    className="field-input py-1.5 text-xs tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-[11px] font-medium text-[var(--ink-2)]">
                  <span>{t("上传线程")}</span>
                  <input
                    type="number"
                    min={0}
                    max={32}
                    value={presetForm.uploadThreads}
                    onChange={(e) =>
                      setPresetForm((p) => ({
                        ...p,
                        uploadThreads: e.target.value,
                      }))
                    }
                    placeholder={t("默认")}
                    className="field-input py-1.5 text-xs tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-[11px] font-medium text-[var(--ink-2)]">
                  <span>{t("节点并发数")}</span>
                  <input
                    type="number"
                    min={0}
                    max={128}
                    value={presetForm.concurrency}
                    onChange={(e) =>
                      setPresetForm((p) => ({
                        ...p,
                        concurrency: e.target.value,
                      }))
                    }
                    placeholder={t("默认")}
                    className="field-input py-1.5 text-xs tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-[11px] font-medium text-[var(--ink-2)]">
                  <span>{t("单项超时（秒）")}</span>
                  <input
                    type="number"
                    min={0}
                    max={300}
                    value={presetForm.singleTimeout}
                    onChange={(e) =>
                      setPresetForm((p) => ({
                        ...p,
                        singleTimeout: e.target.value,
                      }))
                    }
                    placeholder={t("默认")}
                    className="field-input py-1.5 text-xs tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-[11px] font-medium text-[var(--ink-2)]">
                  <span>{t("脚本超时（秒）")}</span>
                  <input
                    type="number"
                    min={0}
                    max={300}
                    value={presetForm.scriptTimeout}
                    onChange={(e) =>
                      setPresetForm((p) => ({
                        ...p,
                        scriptTimeout: e.target.value,
                      }))
                    }
                    placeholder={t("默认")}
                    className="field-input py-1.5 text-xs tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-[11px] font-medium text-[var(--ink-2)]">
                  <span>{t("单节点下载上限 (MiB)")}</span>
                  <input
                    type="number"
                    min={0}
                    value={presetForm.perNodeDlMiB}
                    onChange={(e) =>
                      setPresetForm((p) => ({
                        ...p,
                        perNodeDlMiB: e.target.value,
                      }))
                    }
                    placeholder={t("不限")}
                    className="field-input py-1.5 text-xs tabular-nums"
                  />
                </label>
                <label className="space-y-1 text-[11px] font-medium text-[var(--ink-2)]">
                  <span>{t("单节点上传上限 (MiB)")}</span>
                  <input
                    type="number"
                    min={0}
                    value={presetForm.perNodeUlMiB}
                    onChange={(e) =>
                      setPresetForm((p) => ({
                        ...p,
                        perNodeUlMiB: e.target.value,
                      }))
                    }
                    placeholder={t("不限")}
                    className="field-input py-1.5 text-xs tabular-nums"
                  />
                </label>
              </div>

              {presetForm.backends.length >= 2 && (
                <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-[var(--line)] bg-[var(--surface)] px-3.5 py-2.5">
                  <div className="space-y-0.5">
                    <div className="text-xs font-semibold text-[var(--ink)]">
                      {t("多后端调度模式")}
                    </div>
                    <p className="text-[11px] text-[var(--muted)]">
                      {presetForm.backendMode === "serial"
                        ? t("按所选顺序逐一执行各测速后端，避免节点同时被多端压测互相干扰。")
                        : presetForm.backendMode === "pipeline"
                          ? t("前一个测速后端产出首个节点进度后即启动下一个后端，兼顾总耗时与出口带宽错峰。")
                          : t("所有已选测速后端同时并行执行，总耗时更短（默认）。")}
                    </p>
                  </div>
                  <SegmentedControl<BackendDispatchMode>
                    size="sm"
                    ariaLabel={t("多后端调度模式")}
                    value={presetForm.backendMode}
                    onChange={(v) =>
                      setPresetForm((p) => ({ ...p, backendMode: v }))
                    }
                    options={[
                      { value: "parallel", label: t("并发联测") },
                      { value: "pipeline", label: t("流水线") },
                      { value: "serial", label: t("串行依次") },
                    ]}
                  />
                </div>
              )}
            </div>
          )}
        </div>

        <Toggle
          checked={presetForm.is_default}
          onChange={(v) => setPresetForm((p) => ({ ...p, is_default: v }))}
          label={t("标记为默认预设")}
          description={t("空间未自定义默认测试项时作为默认回落使用。")}
        />
      </form>
    </Modal>
  );
}
