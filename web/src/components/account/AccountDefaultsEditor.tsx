import React, { useEffect, useMemo, useState } from "react";
import {
  AlertCircle,
  Check,
  ChevronDown,
  ChevronUp,
  Loader2,
  Pin,
  Plus,
  RotateCcw,
  Save,
  Server,
  X,
} from "lucide-react";
import { t } from "@/i18n";
import { useToast } from "@/context/ToastContext";
import { api, apiPut } from "@/lib/api";
import { navigateTo } from "@/lib/router";
import { AlertBanner, Badge, Card, SearchInput } from "@/components/ui";
import { BackendPicker, type BackendPickerItem } from "@/components/BackendPicker";
import {
  CATEGORY_LABELS,
  presetIcon,
  sameStringList,
} from "./accountHelpers";
import type { CatalogView, TestItem, UserPreferences } from "@/types/api";

export function AccountDefaultsEditor({
  activeGroup,
  canManageGroup,
  catalog,
  catalogError,
  onReload,
}: {
  activeGroup: string;
  canManageGroup: boolean;
  catalog: CatalogView | null;
  catalogError: string;
  onReload: () => Promise<void>;
}) {
  const { toast } = useToast();

  const [defaultItemsDraft, setDefaultItemsDraft] = useState<string[]>(() => [
    ...(catalog?.preferences?.default_items || []),
  ]);
  const [defaultBackendsDraft, setDefaultBackendsDraft] = useState<string[]>(
    () => [...(catalog?.preferences?.default_backends || [])]
  );
  const [defaultItemSearch, setDefaultItemSearch] = useState("");
  const [itemsPickerOpen, setItemsPickerOpen] = useState(false);
  const [savingDefaults, setSavingDefaults] = useState(false);
  const [saveError, setSaveError] = useState("");

  useEffect(() => {
    setDefaultItemsDraft([...(catalog?.preferences?.default_items || [])]);
    setDefaultBackendsDraft([
      ...(catalog?.preferences?.default_backends || []),
    ]);
  }, [
    catalog?.preferences?.default_items,
    catalog?.preferences?.default_backends,
  ]);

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

  const backendPickerItems = useMemo<BackendPickerItem[]>(() => {
    const checkedSet = new Set(defaultBackendsDraft);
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
        title: offline ? t("该测速后端当前离线") : b.name || b.id,
      };
    });
  }, [catalog?.backends, defaultBackendsDraft]);

  const maxBackends = Math.max(1, catalog?.max_backends || 1);

  const groupedDefaultItems = useMemo(() => {
    const q = defaultItemSearch.trim().toLowerCase();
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
  }, [catalog?.items, defaultItemSearch]);

  const savedDefaultItems = catalog?.preferences?.default_items || [];
  const savedDefaultBackends = catalog?.preferences?.default_backends || [];
  const defaultsDirty =
    !sameStringList(defaultItemsDraft, savedDefaultItems) ||
    !sameStringList(defaultBackendsDraft, savedDefaultBackends);

  const offlinePinnedDefaults = useMemo(
    () =>
      defaultBackendsDraft
        .map((id) => backendsById.get(id))
        .filter((b): b is NonNullable<typeof b> =>
          Boolean(b && b.state === "offline")
        ),
    [defaultBackendsDraft, backendsById]
  );

  function toggleDefaultBackend(id: string) {
    const target = backendsById.get(id);
    const exists = defaultBackendsDraft.includes(id);
    if (exists) {
      setDefaultBackendsDraft((prev) => prev.filter((x) => x !== id));
      return;
    }
    if (target?.state === "offline") {
      toast(t("该测速后端当前离线，不可固定为默认后端。"), "warn");
      return;
    }
    if (maxBackends <= 1) {
      setDefaultBackendsDraft([id]);
      return;
    }
    if (defaultBackendsDraft.length >= maxBackends) {
      toast(t("单次测试最多同时选择 {0} 个测速后端。", maxBackends), "warn");
      return;
    }
    setDefaultBackendsDraft((prev) => [...prev, id]);
  }

  function toggleDefaultItem(item: TestItem) {
    const checked = defaultItemsDraft.includes(item.id);
    if (checked) {
      setDefaultItemsDraft((prev) => prev.filter((id) => id !== item.id));
      return;
    }
    if (!item.enabled) {
      toast(item.reason || t("该检测项当前不可用。"), "warn");
      return;
    }
    setDefaultItemsDraft((prev) => [...prev, item.id]);
  }

  async function savePersonalDefaults(e: React.FormEvent) {
    e.preventDefault();
    setSaveError("");
    setSavingDefaults(true);
    try {
      const currentPrefs =
        catalog?.preferences ||
        (await api<UserPreferences>("/v1/preferences").catch(
          () => ({}) as UserPreferences
        ));
      await apiPut<UserPreferences>("/v1/preferences", {
        ...currentPrefs,
        default_items: defaultItemsDraft,
        default_backends: defaultBackendsDraft,
      });
      toast(t("已保存个人默认配置。"), "ok");
      await onReload();
    } catch (err) {
      const msg =
        err instanceof Error ? err.message : t("保存默认配置失败");
      setSaveError(msg);
      toast(msg, "error");
    } finally {
      setSavingDefaults(false);
    }
  }

  if (activeGroup) {
    return (
      <AlertBanner
        tone="info"
        title={t("当前处于群共享空间")}
        actions={
          canManageGroup ? (
            <button
              type="button"
              onClick={() => navigateTo("admin")}
              className="btn-primary rounded-lg px-3.5 py-1.5 text-xs font-semibold"
            >
              {t("前往群空间管理")}
            </button>
          ) : undefined
        }
      >
        {t(
          "个人默认配置仅作用于个人空间，不会覆盖群空间默认配置。群默认测试项与群默认测速后端需由群管理员在群空间管理中配置。"
        )}
      </AlertBanner>
    );
  }

  if (!catalog) {
    return catalogError ? (
      <AlertBanner tone="warn">{catalogError}</AlertBanner>
    ) : null;
  }

  return (
    <Card
      title={
        <span className="inline-flex items-center gap-2">
          <Pin className="h-4 w-4 text-[var(--brand)]" />
          {t("个人默认配置")}
        </span>
      }
      subtitle={t(
        "自定义个人默认测试项目与可选默认测速后端，在 Web、Mini App 与 Telegram 私聊中一致生效。"
      )}
      actions={
        <div className="flex flex-wrap items-center gap-1.5">
          {defaultsDirty && <Badge tone="warn">{t("未保存变更")}</Badge>}
          <Badge tone={defaultItemsDraft.length > 0 ? "brand" : "neutral"}>
            {defaultItemsDraft.length > 0
              ? t("默认项 {0} 个", defaultItemsDraft.length)
              : t("沿用系统默认项")}
          </Badge>
          <Badge tone={defaultBackendsDraft.length > 0 ? "brand" : "neutral"}>
            {defaultBackendsDraft.length > 0
              ? t("已固定 {0} 个后端", defaultBackendsDraft.length)
              : t("每次手动选择后端")}
          </Badge>
        </div>
      }
    >
      <form onSubmit={savePersonalDefaults} className="space-y-6">
        {/* Default Test Backends */}
        <div className="space-y-2.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="inline-flex items-center gap-1.5 text-[13px] font-semibold text-[var(--ink)]">
              <Server className="h-3.5 w-3.5 text-[var(--brand)]" />
              {t("个人默认测速后端")}
            </span>
            <span className="text-xs tabular-nums text-[var(--muted)]">
              {maxBackends > 1
                ? t(
                    "已固定 {0} / 最多 {1} 个",
                    defaultBackendsDraft.length,
                    maxBackends
                  )
                : defaultBackendsDraft.length > 0
                  ? t("已固定 1 个（单选）")
                  : t("未固定（推荐）")}
            </span>
          </div>
          <p className="text-xs leading-relaxed text-[var(--muted)]">
            {t(
              "未固定时：仅 1 个在线测速后端自动选中；2 个及以上在线测速后端时每次手动点选，绝不静默代选。"
            )}
          </p>

          <BackendPicker
            items={backendPickerItems}
            selectedIds={defaultBackendsDraft}
            onToggle={toggleDefaultBackend}
            compactThreshold={8}
            columns={3}
            maxHeightClass="max-h-60"
            leadingSlot={
              <button
                type="button"
                aria-pressed={defaultBackendsDraft.length === 0}
                onClick={() => setDefaultBackendsDraft([])}
                className={`inline-flex items-center gap-1.5 rounded-lg border px-3 py-1.5 text-xs font-medium transition-colors ${
                  defaultBackendsDraft.length === 0
                    ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                    : "border-[var(--line-strong)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--brand-line)] hover:text-[var(--ink)]"
                }`}
              >
                {defaultBackendsDraft.length === 0 && (
                  <Check className="h-3.5 w-3.5 text-[var(--brand)]" />
                )}
                {t("每次手动选择（不固定）")}
              </button>
            }
          />

          {offlinePinnedDefaults.length > 0 && (
            <div className="flex items-center gap-2 rounded-xl border border-[var(--warn-line)] bg-[var(--warn-soft)]/70 px-3.5 py-2.5 text-xs text-[var(--ink)]">
              <AlertCircle className="h-4 w-4 shrink-0 text-[var(--warn)]" />
              <span>
                {t(
                  "已固定的默认后端（{0}）当前离线；离线期间多后端模式下将退回手动选择。",
                  offlinePinnedDefaults.map((b) => b.name).join(", ")
                )}
              </span>
            </div>
          )}
        </div>

        {/* Default Test Items */}
        <div className="space-y-3.5 border-t border-[var(--line)] pt-5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <span className="text-[13px] font-semibold text-[var(--ink)]">
                {t("个人默认测试项目")}
              </span>
              <p className="mt-0.5 text-xs text-[var(--muted)]">
                {defaultItemsDraft.length > 0
                  ? t(
                      "已自定义以下默认测试项目，进入工作台与 Telegram 私聊时自动预选。"
                    )
                  : t(
                      "当前未自定义默认测试项，将自动沿用系统内置「极速连通」默认项。"
                    )}
              </p>
            </div>
            <div className="flex flex-wrap items-center gap-1.5">
              {defaultItemsDraft.length > 0 && (
                <button
                  type="button"
                  onClick={() => setDefaultItemsDraft([])}
                  className="btn-ghost inline-flex items-center gap-1 rounded-lg px-2.5 py-1 text-xs font-medium text-[var(--muted)] hover:text-[var(--ink)]"
                >
                  <RotateCcw className="h-3.5 w-3.5" />
                  {t("恢复系统默认")}
                </button>
              )}
              <button
                type="button"
                aria-expanded={itemsPickerOpen}
                onClick={() => setItemsPickerOpen((v) => !v)}
                className={`inline-flex items-center gap-1 rounded-lg px-3 py-1.5 text-xs font-medium transition-colors ${
                  itemsPickerOpen
                    ? "border border-[var(--brand-line)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                    : "btn-secondary"
                }`}
              >
                <Plus className="h-3.5 w-3.5" />
                <span>{t("自选检测项")}</span>
                {itemsPickerOpen ? (
                  <ChevronUp className="h-3.5 w-3.5 text-[var(--brand)]" />
                ) : (
                  <ChevronDown className="h-3.5 w-3.5 text-[var(--muted)]" />
                )}
              </button>
            </div>
          </div>

          {/* Quick Preset Fill Bar */}
          {catalog.quick_presets.length > 0 && (
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-xs text-[var(--muted)]">
                {t("快速填入")}：
              </span>
              {catalog.quick_presets.map((preset) => (
                <button
                  key={preset.id}
                  type="button"
                  title={preset.description}
                  onClick={() =>
                    setDefaultItemsDraft([...(preset.items || [])])
                  }
                  className="inline-flex items-center gap-1.5 rounded-lg border border-[var(--line)] bg-[var(--surface)] px-2.5 py-1 text-xs font-medium text-[var(--ink-2)] transition-colors hover:border-[var(--brand-line)] hover:bg-[var(--brand-soft)]/55 hover:text-[var(--brand-ink)]"
                >
                  <span className="text-[var(--brand)]">
                    {presetIcon(preset.id)}
                  </span>
                  <span>{preset.name}</span>
                  <span className="text-[10px] opacity-65 tabular-nums">
                    {(preset.items || []).length}
                  </span>
                </button>
              ))}
            </div>
          )}

          {/* Selected Items Pills */}
          {defaultItemsDraft.length > 0 && (
            <div className="flex flex-wrap items-center gap-1.5">
              {defaultItemsDraft.map((id) => {
                const item = itemsById.get(id);
                return (
                  <span
                    key={id}
                    className="inline-flex items-center gap-1 rounded-md bg-[var(--brand-soft)]/70 px-2.5 py-0.5 text-xs font-medium text-[var(--brand-ink)]"
                  >
                    <span>{item?.label || id}</span>
                    <button
                      type="button"
                      aria-label={t("移除 {0}", item?.label || id)}
                      onClick={() =>
                        setDefaultItemsDraft((prev) =>
                          prev.filter((x) => x !== id)
                        )
                      }
                      className="rounded-full p-0.5 hover:bg-[var(--brand-soft)]"
                    >
                      <X className="h-3 w-3" />
                    </button>
                  </span>
                );
              })}
            </div>
          )}

          {/* Expandable Categorized Checklist */}
          {itemsPickerOpen && (
            <div className="rounded-xl bg-[var(--surface-2)]/40 p-4">
              <div className="mb-3.5 flex flex-wrap items-center justify-between gap-2">
                <span className="text-xs font-semibold text-[var(--ink)]">
                  {t("勾选默认测试项目")}
                </span>
                <SearchInput
                  size="sm"
                  value={defaultItemSearch}
                  onChange={setDefaultItemSearch}
                  placeholder={t("搜索检测项名称或 ID…")}
                  containerClassName="w-full sm:w-64"
                />
              </div>

              <div className="space-y-4">
                {groupedDefaultItems.map(([cat, list]) => {
                  const enabledList = list.filter((it) => it.enabled);
                  const pickedCount = list.filter((it) =>
                    defaultItemsDraft.includes(it.id)
                  ).length;
                  return (
                    <div key={cat}>
                      <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
                        <span className="text-[11px] font-semibold uppercase tracking-wider text-[var(--muted)]">
                          {t(CATEGORY_LABELS[cat] || cat)}{" "}
                          <span className="font-normal tabular-nums">
                            ({pickedCount}/{enabledList.length})
                          </span>
                        </span>
                        <div className="flex items-center gap-2.5 text-[11px]">
                          {enabledList.length > 0 &&
                            pickedCount < enabledList.length && (
                              <button
                                type="button"
                                onClick={() =>
                                  setDefaultItemsDraft((prev) => {
                                    const set = new Set(prev);
                                    for (const it of enabledList) {
                                      set.add(it.id);
                                    }
                                    return Array.from(set);
                                  })
                                }
                                className="font-medium text-[var(--brand-ink)] hover:underline"
                              >
                                {t("全选")}
                              </button>
                            )}
                          {pickedCount > 0 && (
                            <button
                              type="button"
                              onClick={() => {
                                const drop = new Set(list.map((it) => it.id));
                                setDefaultItemsDraft((prev) =>
                                  prev.filter((id) => !drop.has(id))
                                );
                              }}
                              className="font-medium text-[var(--muted)] hover:text-[var(--bad)]"
                            >
                              {t("清空")}
                            </button>
                          )}
                        </div>
                      </div>
                      <div className="flex flex-wrap gap-1.5">
                        {list.map((item) => {
                          const checked = defaultItemsDraft.includes(item.id);
                          return (
                            <button
                              key={item.id}
                              type="button"
                              aria-pressed={checked}
                              disabled={!item.enabled && !checked}
                              onClick={() => toggleDefaultItem(item)}
                              title={
                                item.enabled
                                  ? item.description || ""
                                  : item.reason || t("当前不可用")
                              }
                              className={`inline-flex items-center gap-1.5 rounded-lg border px-2.5 py-1.5 text-xs font-medium transition-colors ${
                                checked
                                  ? "border-[var(--brand)] bg-[var(--brand-soft)] text-[var(--brand-ink)]"
                                  : item.enabled
                                    ? "border-[var(--line)] bg-[var(--surface)] text-[var(--ink-2)] hover:border-[var(--line-strong)] hover:text-[var(--ink)]"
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
                  );
                })}
              </div>
            </div>
          )}
        </div>

        {saveError && (
          <AlertBanner tone="bad">{saveError}</AlertBanner>
        )}

        {/* Save Footer */}
        <div className="flex flex-wrap items-center justify-between gap-2.5 border-t border-[var(--line)] pt-4">
          <span className="text-xs text-[var(--muted)]">
            {defaultsDirty
              ? t("有尚未保存的默认配置更改。")
              : t("默认配置已与服务端同步。")}
          </span>
          <div className="flex items-center gap-2">
            {defaultsDirty && (
              <button
                type="button"
                onClick={() => {
                  setDefaultItemsDraft([...savedDefaultItems]);
                  setDefaultBackendsDraft([...savedDefaultBackends]);
                  setSaveError("");
                }}
                className="btn-secondary rounded-lg px-3.5 py-2 text-xs font-medium"
              >
                {t("放弃更改")}
              </button>
            )}
            <button
              type="submit"
              disabled={savingDefaults || !defaultsDirty}
              className="btn-primary inline-flex items-center gap-1.5 rounded-lg px-4 py-2 text-xs font-semibold"
            >
              {savingDefaults ? (
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
              ) : (
                <Save className="h-3.5 w-3.5" />
              )}
              {t("保存个人默认配置")}
            </button>
          </div>
        </div>
      </form>
    </Card>
  );
}
