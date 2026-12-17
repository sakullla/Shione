import React, { useMemo, useState } from "react";
import { Bookmark, Edit3, Eye, Play, Plus, Trash2 } from "lucide-react";
import { PagedList } from "@/components/PagedList";
import { t } from "@/i18n";
import { useToast } from "@/context/ToastContext";
import { apiDel } from "@/lib/api";
import { formatBytes, formatDateTime } from "@/lib/format";
import { navigateTo } from "@/lib/router";
import { Badge, Card, EmptyState } from "@/components/ui";
import { AccountPresetModal } from "./AccountPresetModal";
import {
  backendModeLabel,
  EMPTY_PRESET_FORM,
  hasRuleFilter,
  hasRuleParams,
  ruleToForm,
  sortLabel,
  type PresetFormState,
} from "./accountHelpers";
import type { CatalogView, Rule, TestItem } from "@/types/api";

export function AccountPresetsSection({
  activeGroup,
  canEditRules,
  catalog,
  rules,
  setRules,
  onReload,
}: {
  activeGroup: string;
  canEditRules: boolean;
  catalog: CatalogView | null;
  rules: Rule[];
  setRules: React.Dispatch<React.SetStateAction<Rule[]>>;
  onReload: () => Promise<void>;
}) {
  const { toast, confirm } = useToast();

  const [expandedRuleId, setExpandedRuleId] = useState<string>("");
  const [presetModalOpen, setPresetModalOpen] = useState(false);
  const [presetForm, setPresetForm] =
    useState<PresetFormState>(EMPTY_PRESET_FORM);
  const [modalInitialAdvOpen, setModalInitialAdvOpen] = useState(false);

  const itemsById = useMemo(() => {
    const map = new Map<string, TestItem>();
    for (const item of catalog?.items || []) {
      map.set(item.id, item);
    }
    return map;
  }, [catalog?.items]);

  const backendsById = useMemo(() => {
    const map = new Map<string, CatalogView["backends"][number]>();
    for (const b of catalog?.backends || []) {
      map.set(b.id, b);
    }
    return map;
  }, [catalog?.backends]);

  function openCreatePreset() {
    const initialItems =
      (catalog?.default_items || []).length > 0
        ? [...(catalog?.default_items || [])]
        : (catalog?.quick_presets?.[0]?.items || []).slice();
    const initialBackends = [...(catalog?.default_backends || [])];
    setPresetForm({
      ...EMPTY_PRESET_FORM,
      items: initialItems,
      backends: initialBackends,
    });
    setModalInitialAdvOpen(false);
    setPresetModalOpen(true);
  }

  function openEditPreset(rule: Rule) {
    setPresetForm(ruleToForm(rule));
    setModalInitialAdvOpen(
      hasRuleFilter(rule.filter) || hasRuleParams(rule)
    );
    setPresetModalOpen(true);
  }

  async function deleteRule(rule: Rule) {
    const ok = await confirm({
      title: t("删除预设「{0}」", rule.name),
      message: t("删除后无法恢复，历史任务记录不受影响。"),
      confirmText: t("删除"),
      danger: true,
    });
    if (!ok) return;
    try {
      await apiDel(`/v1/rules/${encodeURIComponent(rule.id)}`);
      setRules((prev) => prev.filter((r) => r.id !== rule.id));
      if (expandedRuleId === rule.id) setExpandedRuleId("");
      toast(t("已删除常用预设。"), "ok");
    } catch (e) {
      toast(e instanceof Error ? e.message : t("删除失败"), "error");
    }
  }

  return (
    <>
      <Card
        title={
          <span className="inline-flex items-center gap-2">
            <Bookmark className="h-4 w-4 text-[var(--brand)]" />
            {t("常用预设")}
          </span>
        }
        subtitle={
          activeGroup
            ? t("管理当前群空间的常用测试预设，可在测速工作台一键套用。")
            : t(
                "保存常用的检测项、节点筛选与执行参数组合，随时查看、编辑或在工作台一键复用。"
              )
        }
        actions={
          canEditRules && catalog ? (
            <button
              type="button"
              onClick={openCreatePreset}
              className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-3.5 py-2 text-xs font-semibold"
            >
              <Plus className="h-3.5 w-3.5" />
              {t("新建预设")}
            </button>
          ) : undefined
        }
        noPadding
      >
        {rules.length === 0 ? (
          <div className="p-6">
            <EmptyState
              icon={<Bookmark className="h-5 w-5" />}
              title={t("暂无常用预设")}
              description={t(
                "点击「新建预设」直接创建，或在测速工作台调整参数后一键保存为常用预设。"
              )}
              action={
                <div className="flex flex-wrap items-center justify-center gap-2">
                  {canEditRules && catalog && (
                    <button
                      type="button"
                      onClick={openCreatePreset}
                      className="btn-primary inline-flex items-center gap-1.5 rounded-xl px-4 py-2 text-xs font-semibold"
                    >
                      <Plus className="h-3.5 w-3.5" />
                      {t("新建预设")}
                    </button>
                  )}
                  <a
                    href="#home"
                    className="btn-secondary rounded-xl px-4 py-2 text-xs font-medium"
                  >
                    {t("前往测速工作台")}
                  </a>
                </div>
              }
            />
          </div>
        ) : (
          <PagedList
            items={rules}
            pageSize={25}
            nameOf={(rule) => rule.name}
            searchClassName="border-b border-[var(--line)] bg-[var(--surface-2)]/35 px-4 py-3 sm:px-6"
          >
            {(page) => (
              <div className="divide-y divide-[var(--line)]">
                {page.map((r) => {
                  const expanded = expandedRuleId === r.id;
                  const ruleItems = r.items || [];
                  const ruleBackends = r.backends || [];
                  const filterOn = hasRuleFilter(r.filter);
                  const paramsOn = hasRuleParams(r);

                  return (
                    <div
                      key={r.id}
                      className="px-4 py-4 transition-colors hover:bg-[var(--surface-2)]/30 sm:px-6"
                    >
                      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
                        <div className="min-w-0 flex-1 space-y-2">
                          <div className="flex flex-wrap items-center gap-x-2 gap-y-1.5">
                            <span className="break-words text-sm font-semibold text-[var(--ink)]">
                              {r.name}
                            </span>
                            {r.is_default && (
                              <Badge tone="brand">{t("默认")}</Badge>
                            )}
                            <Badge tone="neutral">
                              {t("{0} 项检测", ruleItems.length)}
                            </Badge>
                            {ruleBackends.length > 0 && (
                              <Badge tone="info">
                                {ruleBackends
                                  .map(
                                    (id) => backendsById.get(id)?.name || id
                                  )
                                  .join(", ")}
                              </Badge>
                            )}
                            {filterOn && (
                              <Badge tone="neutral">{t("含节点筛选")}</Badge>
                            )}
                            {paramsOn && (
                              <Badge tone="neutral">{t("含参数覆盖")}</Badge>
                            )}
                          </div>

                          {r.description && (
                            <p className="break-words text-xs leading-relaxed text-[var(--ink-2)]">
                              {r.description}
                            </p>
                          )}

                          <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-[var(--muted)]">
                            {ruleItems.slice(0, 5).map((id) => (
                              <span
                                key={id}
                                className="rounded-lg border border-[var(--line)] bg-[var(--surface-2)]/70 px-2 py-0.5 text-[var(--ink-2)]"
                              >
                                {itemsById.get(id)?.label || id}
                              </span>
                            ))}
                            {ruleItems.length > 5 && (
                              <span className="tabular-nums">
                                +{ruleItems.length - 5}
                              </span>
                            )}
                            <span className="ml-auto tabular-nums">
                              {formatDateTime(r.updated_at)}
                            </span>
                          </div>
                        </div>

                        <div className="flex flex-wrap items-center gap-1.5 sm:shrink-0">
                          <button
                            type="button"
                            aria-expanded={expanded}
                            onClick={() =>
                              setExpandedRuleId(expanded ? "" : r.id)
                            }
                            className="btn-ghost inline-flex items-center gap-1 whitespace-nowrap rounded-xl px-2.5 py-1.5 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                          >
                            <Eye className="h-3.5 w-3.5" />
                            {expanded ? t("收起") : t("详情")}
                          </button>
                          <button
                            type="button"
                            onClick={() =>
                              navigateTo(`rule/${encodeURIComponent(r.id)}`)
                            }
                            className="btn-secondary inline-flex items-center gap-1 whitespace-nowrap rounded-xl px-3 py-1.5 text-xs font-medium"
                          >
                            <Play className="h-3.5 w-3.5" />
                            {t("使用预设")}
                          </button>
                          {canEditRules && (
                            <>
                              <button
                                type="button"
                                onClick={() => openEditPreset(r)}
                                className="btn-secondary inline-flex items-center gap-1 whitespace-nowrap rounded-xl px-2.5 py-1.5 text-xs font-medium"
                              >
                                <Edit3 className="h-3.5 w-3.5" />
                                {t("编辑")}
                              </button>
                              <button
                                type="button"
                                onClick={() => deleteRule(r)}
                                className="btn-ghost rounded-xl p-1.5 text-[var(--muted)] hover:text-[var(--bad)]"
                                aria-label={t("删除")}
                              >
                                <Trash2 className="h-4 w-4" />
                              </button>
                            </>
                          )}
                        </div>
                      </div>

                      {expanded && (
                        <div className="mt-3.5 grid grid-cols-1 gap-3.5 rounded-2xl border border-[var(--line)] bg-[var(--surface-2)]/35 p-4 text-xs sm:grid-cols-2 lg:grid-cols-3">
                          <div className="space-y-1.5">
                            <div className="text-[11px] font-semibold text-[var(--muted)]">
                              {t("全部检测项")} ({ruleItems.length})
                            </div>
                            <div className="flex flex-wrap gap-1">
                              {ruleItems.length > 0 ? (
                                ruleItems.map((id) => (
                                  <span
                                    key={id}
                                    className="rounded-lg border border-[var(--line)] bg-[var(--surface)] px-2 py-0.5 text-[11px] text-[var(--ink-2)]"
                                  >
                                    {itemsById.get(id)?.label || id}
                                  </span>
                                ))
                              ) : (
                                <span className="text-[var(--muted)]">—</span>
                              )}
                            </div>
                          </div>

                          <div className="space-y-1.5">
                            <div className="text-[11px] font-semibold text-[var(--muted)]">
                              {t("测速后端与排序")}
                            </div>
                            <div className="space-y-1 text-[var(--ink-2)]">
                              <div>
                                {t("后端")}：
                                {ruleBackends.length > 0
                                  ? ruleBackends
                                      .map(
                                        (id) =>
                                          backendsById.get(id)?.name || id
                                      )
                                      .join(", ")
                                  : t("跟随空间默认 / 手动选择")}
                              </div>
                              <div>
                                {t("排序")}：
                                {sortLabel(r.sort_by || r.params?.sort_by)}
                              </div>
                            </div>
                          </div>

                          <div className="space-y-1.5">
                            <div className="text-[11px] font-semibold text-[var(--muted)]">
                              {t("筛选与执行参数")}
                            </div>
                            <div className="space-y-1 text-[var(--ink-2)] tabular-nums">
                              {filterOn ? (
                                <>
                                  {r.filter?.include?.length ? (
                                    <div>
                                      {t("包含")}：
                                      {r.filter.include.join(", ")}
                                    </div>
                                  ) : null}
                                  {r.filter?.exclude?.length ? (
                                    <div>
                                      {t("排除")}：
                                      {r.filter.exclude.join(", ")}
                                    </div>
                                  ) : null}
                                  {r.filter?.include_regex ? (
                                    <div className="font-mono">
                                      /{r.filter.include_regex}/
                                    </div>
                                  ) : null}
                                  {r.filter?.exclude_regex ? (
                                    <div className="font-mono">
                                      !/{r.filter.exclude_regex}/
                                    </div>
                                  ) : null}
                                  {r.filter?.protocols?.length ? (
                                    <div>
                                      {t("协议")}：
                                      {r.filter.protocols.join(", ")}
                                    </div>
                                  ) : null}
                                </>
                              ) : null}
                              {paramsOn ? (
                                <div className="flex flex-wrap gap-x-2 gap-y-0.5">
                                  {r.params?.download_seconds ? (
                                    <span>
                                      {t(
                                        "下载 {0}s",
                                        r.params.download_seconds
                                      )}
                                    </span>
                                  ) : null}
                                  {r.params?.upload_seconds ? (
                                    <span>
                                      {t("上传 {0}s", r.params.upload_seconds)}
                                    </span>
                                  ) : null}
                                  {r.params?.download_threads ? (
                                    <span>
                                      {t(
                                        "下载 {0} 线程",
                                        r.params.download_threads
                                      )}
                                    </span>
                                  ) : null}
                                  {r.params?.upload_threads ? (
                                    <span>
                                      {t(
                                        "上传 {0} 线程",
                                        r.params.upload_threads
                                      )}
                                    </span>
                                  ) : null}
                                  {r.params?.concurrency ? (
                                    <span>
                                      {t("并发 {0}", r.params.concurrency)}
                                    </span>
                                  ) : null}
                                  {(r.params?.backend_mode === "pipeline" ||
                                    r.params?.backend_mode === "serial") && (
                                    <span>
                                      {t("调度模式")}：
                                      {backendModeLabel(r.params.backend_mode)}
                                    </span>
                                  )}
                                  {r.per_node_limit?.download_bytes ? (
                                    <span>
                                      {t("单节点下载上限")}{" "}
                                      {formatBytes(
                                        r.per_node_limit.download_bytes
                                      )}
                                    </span>
                                  ) : null}
                                  {r.per_node_limit?.upload_bytes ? (
                                    <span>
                                      {t("单节点上传上限")}{" "}
                                      {formatBytes(
                                        r.per_node_limit.upload_bytes
                                      )}
                                    </span>
                                  ) : null}
                                </div>
                              ) : null}
                              {!filterOn && !paramsOn && (
                                <span className="text-[var(--muted)]">
                                  {t("无额外筛选或参数覆盖")}
                                </span>
                              )}
                            </div>
                          </div>
                        </div>
                      )}
                    </div>
                  );
                })}
              </div>
            )}
          </PagedList>
        )}
      </Card>

      <AccountPresetModal
        open={presetModalOpen}
        onClose={() => setPresetModalOpen(false)}
        activeGroup={activeGroup}
        catalog={catalog}
        presetForm={presetForm}
        setPresetForm={setPresetForm}
        initialAdvOpen={modalInitialAdvOpen}
        onSaved={onReload}
      />
    </>
  );
}
