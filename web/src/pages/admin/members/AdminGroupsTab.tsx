import React, { useCallback, useEffect, useMemo, useState } from "react";
import { ArrowUpRight, Plus, SlidersHorizontal, Users } from "lucide-react";
import { t } from "@/i18n";
import { useApp } from "@/context/AppContext";
import { useToast } from "@/context/ToastContext";
import { api, apiPut } from "@/lib/api";
import { formatBytes } from "@/lib/format";
import { navigateTo } from "@/lib/router";
import {
  Badge,
  Card,
  EmptyState,
  LimitsEditor,
  Modal,
  SearchInput,
  Select,
  Toggle,
} from "@/components/ui";
import { BackendPicker, type BackendPickerItem } from "@/components/BackendPicker";
import type {
  AdminBackendDetail,
  Group,
  GroupAllocation,
} from "@/types/api";

export function AdminGroupsTab({
  backends,
}: {
  backends: AdminBackendDetail[];
}) {
  const { setActiveGroup, refreshGroups } = useApp();
  const { toast } = useToast();

  const [groups, setGroups] = useState<Group[]>([]);
  const [loading, setLoading] = useState(false);
  const [search, setSearch] = useState("");
  const [statusFilter, setStatusFilter] = useState("all");
  const [modalOpen, setModalOpen] = useState(false);
  const [isEdit, setIsEdit] = useState(false);
  const [modalSaving, setModalSaving] = useState(false);
  const [modalError, setModalError] = useState("");
  const [groupForm, setGroupForm] = useState<GroupAllocation>({
    id: "",
    name: "",
    enabled: true,
    backends: [],
    limits: { tasks: -1, download_bytes: -1, upload_bytes: -1 },
    max_concurrency: 0,
  });

  const loadGroups = useCallback(async () => {
    setLoading(true);
    try {
      const list = (await api<Group[]>("/v1/groups")) || [];
      setGroups(list);
    } catch {
      setGroups([]);
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    loadGroups();
  }, [loadGroups]);

  const filteredGroups = useMemo(() => {
    const q = search.trim().toLowerCase();
    return groups.filter((g) => {
      if (statusFilter === "enabled" && !g.enabled) return false;
      if (statusFilter === "disabled" && g.enabled) return false;
      if (q) {
        const hay = `${g.name} ${g.id}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }, [groups, search, statusFilter]);

  const editingGroup = useMemo(
    () => (isEdit ? groups.find((g) => g.id === groupForm.id) : undefined),
    [isEdit, groups, groupForm.id]
  );

  const backendPickerItems = useMemo<BackendPickerItem[]>(() => {
    const activeSet = new Set(groupForm.backends);
    const allocatedSet = new Set(editingGroup?.backends ?? []);
    const policySet = new Set(editingGroup?.policy?.backends ?? []);
    return backends.map((b) => {
      const notEnabled =
        activeSet.has(b.id) &&
        Boolean(editingGroup) &&
        allocatedSet.has(b.id) &&
        !policySet.has(b.id);
      return {
        id: b.id,
        name: b.name || b.id,
        state: b.state,
        online: b.state !== "offline",
        hidden: b.hidden,
        badge: notEnabled ? t("群内未启用") : undefined,
        badgeTone: notEnabled ? "warn" : undefined,
        searchText: [b.kind, b.address].filter(Boolean).join(" "),
      };
    });
  }, [backends, groupForm.backends, editingGroup]);

  const groupIdInvalid =
    !isEdit &&
    groupForm.id.trim().length > 0 &&
    !/^-[1-9]\d{0,18}$/.test(groupForm.id.trim());

  async function saveGroupAllocation(e: React.FormEvent) {
    e.preventDefault();
    setModalError("");
    const idTrimmed = groupForm.id.trim();
    if (!isEdit && !/^-[1-9]\d{0,18}$/.test(idTrimmed)) {
      const msg = t("Telegram 群 ID 必须为负整数（例如 -1001234567890）。");
      setModalError(msg);
      toast(msg, "error");
      return;
    }

    const payload: GroupAllocation = {
      id: idTrimmed,
      name: groupForm.name.trim(),
      enabled: Boolean(groupForm.enabled),
      backends: [...groupForm.backends],
      limits: {
        tasks: groupForm.limits.tasks,
        download_bytes: groupForm.limits.download_bytes,
        upload_bytes: groupForm.limits.upload_bytes,
      },
      ...(groupForm.max_concurrency && groupForm.max_concurrency > 0
        ? { max_concurrency: groupForm.max_concurrency }
        : {}),
    };

    setModalSaving(true);
    try {
      await apiPut(`/v1/admin/groups/${encodeURIComponent(idTrimmed)}`, payload);
      setModalOpen(false);
      toast(t("群资源分配已保存。"), "ok");
      await Promise.all([loadGroups(), refreshGroups()]);
    } catch (err) {
      const msg = err instanceof Error ? err.message : t("保存群分配失败");
      setModalError(msg);
      toast(msg, "error");
    } finally {
      setModalSaving(false);
    }
  }

  async function openGroupSpaceManage(groupId: string) {
    await setActiveGroup(groupId);
    navigateTo("admin");
  }

  return (
    <>
      <Card
        title={t("群组管理与空间分配")}
        subtitle={t(
          "为指定 Telegram 群分配可用测速后端与月度额度，并可一键进入群空间配置群默认测试项与默认后端。"
        )}
        actions={
          <button
            type="button"
            onClick={() => {
              setIsEdit(false);
              setModalError("");
              setGroupForm({
                id: "",
                name: "",
                enabled: true,
                backends: backends.map((b) => b.id),
                limits: { tasks: 100, download_bytes: -1, upload_bytes: -1 },
                max_concurrency: 0,
              });
              setModalOpen(true);
            }}
            className="btn-primary inline-flex items-center gap-1 rounded-lg px-3.5 py-1.5 text-xs font-semibold"
          >
            <Plus className="h-3.5 w-3.5" />
            {t("分配群空间")}
          </button>
        }
        noPadding
      >
        {groups.length > 0 && (
          <div className="flex flex-col gap-2.5 border-b border-[var(--line)] bg-[var(--surface-2)]/30 px-5 py-3.5 sm:flex-row sm:items-center sm:px-6">
            <SearchInput
              value={search}
              onChange={setSearch}
              size="sm"
              placeholder={t("搜索群名称或群 ID…")}
              containerClassName="min-w-0 flex-1"
            />
            <Select
              ariaLabel={t("按状态筛选")}
              value={statusFilter}
              onChange={setStatusFilter}
              minMenuWidth={128}
              className="w-full py-1.5 text-xs sm:w-32"
              options={[
                { value: "all", label: t("全部状态") },
                { value: "enabled", label: t("仅已启用") },
                { value: "disabled", label: t("仅已停用") },
              ]}
            />
          </div>
        )}

        {loading ? (
          <div className="p-5 text-xs text-[var(--muted)]">{t("加载中…")}</div>
        ) : groups.length === 0 ? (
          <div className="p-6">
            <EmptyState
              icon={<Users className="h-5 w-5" />}
              title={t("暂未分配群空间")}
            />
          </div>
        ) : filteredGroups.length === 0 ? (
          <div className="p-6 text-center text-xs text-[var(--muted)]">
            {t("没有符合筛选条件的群空间。")}
          </div>
        ) : (
          <div className="divide-y divide-[var(--line)]">
            {filteredGroups.map((g) => {
              const defItemsCount = g.policy?.default_items?.length || 0;
              const defBackendsCount = g.policy?.default_backends?.length || 0;
              return (
                <div
                  key={g.id}
                  className="flex flex-col gap-3 px-5 py-4 text-xs transition-colors hover:bg-[var(--surface-2)]/30 sm:flex-row sm:items-center sm:justify-between sm:px-6"
                >
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-x-2 gap-y-1.5">
                      <span className="break-words text-sm font-semibold text-[var(--ink)]">
                        {g.name}
                      </span>
                      <span className="break-all font-mono text-[var(--muted)]">
                        {g.id}
                      </span>
                      <Badge dot tone={g.enabled ? "ok" : "neutral"}>
                        {g.enabled ? t("已启用") : t("已停用")}
                      </Badge>
                      {g.enabled && g.policy && !g.policy.enabled && (
                        <Badge tone="warn">{t("群内已暂停")}</Badge>
                      )}
                      {g.policy?.schedules_enabled === false && (
                        <Badge tone="neutral">{t("巡检已停用")}</Badge>
                      )}
                      {defItemsCount > 0 && (
                        <Badge tone="brand">
                          {t("群默认项 {0} 个", defItemsCount)}
                        </Badge>
                      )}
                      {defBackendsCount > 0 && (
                        <Badge tone="info">
                          {t("固定后端 {0} 个", defBackendsCount)}
                        </Badge>
                      )}
                    </div>
                    <div className="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 tabular-nums text-[var(--muted)]">
                      <span>
                        {t("测速后端")}：{g.backends.length}
                      </span>
                      <span>·</span>
                      <span>
                        {t("月任务")}：
                        {g.limits.tasks < 0 ? t("不限") : g.limits.tasks}
                      </span>
                      <span>·</span>
                      <span>
                        {t("下载")}：{formatBytes(g.limits.download_bytes)}
                      </span>
                      <span>·</span>
                      <span>
                        {t("上传")}：{formatBytes(g.limits.upload_bytes)}
                      </span>
                      {g.max_concurrency && g.max_concurrency > 0 ? (
                        <>
                          <span>·</span>
                          <span>{t("并发 {0}", g.max_concurrency)}</span>
                        </>
                      ) : null}
                    </div>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5 border-t border-[var(--line)] pt-2.5 sm:shrink-0 sm:border-t-0 sm:pt-0">
                    <button
                      type="button"
                      onClick={() => openGroupSpaceManage(g.id)}
                      className="btn-secondary inline-flex items-center gap-1 whitespace-nowrap rounded-lg px-3 py-1.5 text-xs font-medium text-[var(--brand-ink)]"
                    >
                      <SlidersHorizontal className="h-3.5 w-3.5" />
                      {t("群空间管理")}
                      <ArrowUpRight className="h-3 w-3" />
                    </button>
                    <button
                      type="button"
                      onClick={() => {
                        setIsEdit(true);
                        setModalError("");
                        setGroupForm({
                          id: g.id,
                          name: g.name,
                          enabled: g.enabled,
                          backends: [...g.backends],
                          limits: { ...g.limits },
                          max_concurrency: g.max_concurrency || 0,
                        });
                        setModalOpen(true);
                      }}
                      className="btn-secondary whitespace-nowrap rounded-lg px-3 py-1.5 text-xs font-medium"
                    >
                      {t("编辑分配")}
                    </button>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </Card>

      <Modal
        open={modalOpen}
        onClose={() => setModalOpen(false)}
        title={isEdit ? t("编辑群资源分配") : t("分配群空间")}
        size="md"
        footer={
          <>
            <button
              type="button"
              onClick={() => setModalOpen(false)}
              className="btn-secondary rounded-lg px-4 py-2 text-xs font-medium"
            >
              {t("取消")}
            </button>
            <button
              type="submit"
              form="group-alloc-form"
              disabled={modalSaving || groupIdInvalid}
              className="btn-primary rounded-lg px-4 py-2 text-xs font-semibold"
            >
              {t("保存分配")}
            </button>
          </>
        }
      >
        <form
          id="group-alloc-form"
          onSubmit={saveGroupAllocation}
          className="space-y-4"
        >
          {modalError && (
            <p
              role="alert"
              className="rounded-lg border border-[var(--bad-line)] bg-[var(--bad-soft)] px-3 py-2 text-xs font-medium text-[var(--bad)]"
            >
              {modalError}
            </p>
          )}
          <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("Telegram 群 ID（负数）")}</span>
              <input
                type="text"
                required
                disabled={isEdit}
                aria-invalid={groupIdInvalid}
                value={groupForm.id}
                onChange={(e) => {
                  setGroupForm((p) => ({ ...p, id: e.target.value }));
                  if (modalError) setModalError("");
                }}
                placeholder="-1001234567890"
                className="field-input font-mono"
              />
              {groupIdInvalid && (
                <span className="block text-[11px] font-normal text-[var(--bad)]">
                  {t("Telegram 群 ID 必须为负整数（例如 -1001234567890）。")}
                </span>
              )}
            </label>
            <label className="space-y-1 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("群名称")}</span>
              <input
                type="text"
                required
                value={groupForm.name}
                onChange={(e) =>
                  setGroupForm((p) => ({ ...p, name: e.target.value }))
                }
                className="field-input"
              />
            </label>
          </div>

          <div className="flex flex-wrap items-center justify-between gap-3">
            <Toggle
              checked={groupForm.enabled}
              onChange={(v) => setGroupForm((p) => ({ ...p, enabled: v }))}
              label={t("启用此群空间")}
            />
            <label className="inline-flex items-center gap-2 text-xs font-medium text-[var(--ink-2)]">
              <span>{t("最大节点并发（0 = 不限）")}</span>
              <input
                type="number"
                min={0}
                max={128}
                value={groupForm.max_concurrency || 0}
                onChange={(e) =>
                  setGroupForm((p) => ({
                    ...p,
                    max_concurrency: Math.max(0, Number(e.target.value) || 0),
                  }))
                }
                className="field-input w-20 py-1 text-xs tabular-nums"
              />
            </label>
          </div>

          <div>
            <span className="mb-1.5 block text-xs font-medium text-[var(--ink-2)]">
              {t("允许使用的测速后端")}
            </span>
            <p className="mb-2 text-[11px] text-[var(--muted)]">
              {t(
                "新分配的测速后端默认在群内启用；标有「群内未启用」的后端已由群管理员关闭。"
              )}
            </p>
            <BackendPicker
              items={backendPickerItems}
              selectedIds={groupForm.backends}
              alwaysShowToolbar
              columns={2}
              maxHeightClass="max-h-60"
              onToggle={(id) =>
                setGroupForm((p) => ({
                  ...p,
                  backends: p.backends.includes(id)
                    ? p.backends.filter((x) => x !== id)
                    : [...p.backends, id],
                }))
              }
              onChangeSelected={(next) =>
                setGroupForm((p) => ({ ...p, backends: next }))
              }
            />
          </div>
          <LimitsEditor
            value={groupForm.limits}
            onChange={(limits) => setGroupForm((p) => ({ ...p, limits }))}
          />
        </form>
      </Modal>
    </>
  );
}
