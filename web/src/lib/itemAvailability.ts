// Pure helpers for the workbench item picker and the "no usable backend"
// empty state. They import nothing from the app so `node --test` can run them
// directly (see itemAvailability.test.ts). Callers pass the i18n `t`; the
// default only fills {n} placeholders and keeps the Chinese source text.

export type Translate = (key: string, ...args: (string | number)[]) => string;

export const sourceText: Translate = (key, ...args) =>
  key.replace(/\{(\d+)\}/g, (_, idx) => {
    const val = args[Number(idx)];
    return val === undefined ? "" : String(val);
  });

export interface AvailabilityItem {
  id: string;
  enabled: boolean;
  reason?: string;
}

export interface ItemAvailability {
  available: boolean;
  reason?: string;
}

/** Per-backend item status from CatalogView.backend_items. */
export type BackendItemMatrix =
  | Record<string, Record<string, string> | undefined>
  | null
  | undefined;

/**
 * itemAvailability decides whether a test item may be picked for the
 * selected backends.
 *
 * backend_items holds a status string per backend and item: "available",
 * "unknown" (the backend decides remotely) or "unavailable". Without a
 * selected backend or without any matrix row for the selection the catalog
 * flag item.enabled decides. Otherwise the item is available when any
 * selected backend with a matrix row does not mark it "unavailable" (a
 * missing item entry counts as unknown); only when every such backend marks
 * it "unavailable" is it unavailable. A selected backend without a row (no
 * longer visible) does not count. This matches the Telegram capability card.
 */
export function itemAvailability(
  item: AvailabilityItem,
  selectedBackends: readonly string[] | null | undefined,
  backendItems: BackendItemMatrix,
  t: Translate = sourceText
): ItemAvailability {
  const selected = selectedBackends || [];
  const rows = selected.filter((bid) => Boolean(backendItems?.[bid]));
  if (selected.length === 0 || rows.length === 0) {
    if (item.enabled) return { available: true };
    return {
      available: false,
      reason: item.reason?.trim() || t("此检测项当前不可用"),
    };
  }
  const supported = rows.some(
    (bid) => backendItems?.[bid]?.[item.id] !== "unavailable"
  );
  if (supported) return { available: true };
  const base = t("所选执行节点不支持此检测项");
  const extra = item.reason?.trim();
  return {
    available: false,
    reason: extra ? `${base}（${extra}）` : base,
  };
}

/** Backend state values of CatalogView.backend_state. */
export type CatalogBackendState =
  | "ok"
  | "unallocated"
  | "not_enabled"
  | "offline"
  | string;

/** Next step offered by the empty state. */
export type BackendNoticeAction =
  | "manage_group"
  | "personal_space"
  | "admin_backends"
  | "";

export interface BackendNotice {
  title: string;
  message: string;
  action: BackendNoticeAction;
}

export interface BackendNoticeContext {
  /** Current space is a group space. */
  inGroup: boolean;
  /** Actor may open the group space management page. */
  canManageGroup: boolean;
  /** Actor is an instance administrator. */
  instanceAdmin: boolean;
}

/**
 * backendNotice maps CatalogView.backend_state to the empty-state copy shown
 * when the space has no visible online backend. It returns null when the
 * space has one ("ok"). An unknown or missing state falls back to the
 * offline wording so an older server still gets a reason.
 *
 * Only not_enabled (group policy enables none of the granted backends) says
 * "not enabled by the group admin" and offers the group management entry,
 * and only to those who may manage the group. offline also covers backends
 * hidden from this member, so its wording is "offline or unavailable" and
 * names no backend. Every other group case points to the personal space.
 */
export function backendNotice(
  state: CatalogBackendState | null | undefined,
  hasOnlineBackend: boolean,
  ctx: BackendNoticeContext,
  t: Translate = sourceText
): BackendNotice | null {
  if (state === "ok" || (!state && hasOnlineBackend)) return null;
  if (ctx.inGroup) {
    switch (state) {
      case "unallocated":
        return {
          title: t("本群尚未分配执行节点"),
          message: t("实例管理员还没有给本群分配执行节点，请联系实例管理员分配后再测试。"),
          action: "personal_space",
        };
      case "not_enabled":
        return {
          title: t("本群未启用执行节点"),
          message: ctx.canManageGroup
            ? t("已分配给本群的执行节点都未在群内启用，请在群空间管理中勾选「群内可用执行节点」。")
            : t("已分配给本群的执行节点都未在群内启用，请联系群管理员启用。"),
          action: ctx.canManageGroup ? "manage_group" : "personal_space",
        };
      default:
        return {
          title: t("本群执行节点离线或不可用"),
          message: t("本群执行节点当前离线或不可用，请稍后再试或联系管理员检查节点状态。"),
          action: "personal_space",
        };
    }
  }
  return {
    title: t("暂无可用执行节点"),
    message: t("执行节点当前离线或不可用，请稍后再试或联系管理员检查节点状态。"),
    action: ctx.instanceAdmin ? "admin_backends" : "",
  };
}
