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
  const base = t("所选测速后端不支持此检测项");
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
          title: t("本群尚未分配测速后端"),
          message: t("实例管理员还没有给本群分配测速后端，请联系实例管理员分配后再测试。"),
          action: "personal_space",
        };
      case "not_enabled":
        return {
          title: t("本群未启用测速后端"),
          message: ctx.canManageGroup
            ? t("已分配给本群的测速后端都未在群内启用，请在群空间管理中勾选「群内可用测速后端」。")
            : t("已分配给本群的测速后端都未在群内启用，请联系群管理员启用。"),
          action: ctx.canManageGroup ? "manage_group" : "personal_space",
        };
      default:
        return {
          title: t("本群测速后端离线或不可用"),
          message: t("本群测速后端当前离线或不可用，请稍后再试或联系管理员检查后端状态。"),
          action: "personal_space",
        };
    }
  }
  return {
    title: t("暂无可用测速后端"),
    message: t("测速后端当前离线或不可用，请稍后再试或联系管理员检查后端状态。"),
    action: ctx.instanceAdmin ? "admin_backends" : "",
  };
}

export interface WorkbenchCatalogLike {
  group_id?: string;
  backends?: ReadonlyArray<{ id: string; name?: string; state: string }>;
  default_backends?: readonly string[];
  default_backends_pinned?: readonly string[];
  backend_selection_mode?: string;
  default_items?: readonly string[];
  default_items_source?: string;
  items?: ReadonlyArray<{ id: string; enabled: boolean }>;
  quick_presets?: ReadonlyArray<{
    id: string;
    items?: readonly string[];
    sort_by?: string;
  }>;
  rules?: ReadonlyArray<{
    id: string;
    is_default?: boolean;
    items?: readonly string[];
    sort_by?: string;
  }>;
  preferences?: {
    default_rule_id?: string;
    default_items?: readonly string[];
    last_items?: readonly string[];
  };
}

export interface InitialWorkbenchSelection {
  backends: string[];
  selectionMode: "auto_single" | "pinned" | "manual_required" | "none";
  pinnedOfflineNames: string[];
  items: string[];
  itemsSource: "custom" | "rule" | "preset";
  activePresetId: string;
  activeRuleId: string;
  sortBy: string;
}

/**
 * resolveInitialWorkbenchSelection applies the R1 multi-backend explicit
 * selection policy and space-default items resolution when entering the
 * workbench.
 *
 * - Never auto-selects an arbitrary backend when >= 2 online backends exist
 *   and no usable default backend is pinned.
 * - Prefers server-computed CatalogView.default_items / default_backends and
 *   falls back cleanly for older server payloads.
 */
export function resolveInitialWorkbenchSelection(
  cat: WorkbenchCatalogLike
): InitialWorkbenchSelection {
  const backends = cat.backends || [];
  const onlineBackends = backends.filter((b) => b.state !== "offline");
  const onlineSet = new Set(onlineBackends.map((b) => b.id));
  const byId = new Map(backends.map((b) => [b.id, b]));

  let selectionMode: InitialWorkbenchSelection["selectionMode"];
  let selectedBackends: string[] = [];

  if (
    cat.backend_selection_mode === "none" ||
    cat.backend_selection_mode === "auto_single" ||
    cat.backend_selection_mode === "pinned" ||
    cat.backend_selection_mode === "manual_required"
  ) {
    selectionMode = cat.backend_selection_mode;
    if (selectionMode === "auto_single" || selectionMode === "pinned") {
      selectedBackends = (cat.default_backends || []).filter((id) =>
        onlineSet.has(id)
      );
      if (selectedBackends.length === 0 && onlineBackends.length === 1) {
        selectedBackends = [onlineBackends[0].id];
        selectionMode = "auto_single";
      } else if (selectedBackends.length === 0 && onlineBackends.length >= 2) {
        selectionMode = "manual_required";
      }
    }
  } else {
    // Legacy server fallback: never auto-pick when >=2 online without default_backends
    if (onlineBackends.length === 0) {
      selectionMode = "none";
    } else if (onlineBackends.length === 1) {
      selectionMode = "auto_single";
      selectedBackends = [onlineBackends[0].id];
    } else {
      const serverDefaults = (cat.default_backends || []).filter((id) =>
        onlineSet.has(id)
      );
      if (serverDefaults.length > 0) {
        selectionMode = "pinned";
        selectedBackends = serverDefaults;
      } else {
        selectionMode = "manual_required";
      }
    }
  }

  const pinnedOfflineNames = (cat.default_backends_pinned || [])
    .filter((id) => !onlineSet.has(id))
    .map((id) => byId.get(id)?.name || id);

  // Resolve default items with strict personal/group space isolation:
  // Group spaces never read personal preferences (default_rule_id, default_items, last_items).
  const isGroup = Boolean(cat.group_id);
  const defaultPreset = cat.quick_presets?.[0];
  const prefRule = isGroup
    ? cat.rules?.find((r) => r.is_default)
    : (cat.preferences?.default_rule_id
        ? cat.rules?.find((r) => r.id === cat.preferences?.default_rule_id)
        : undefined) || cat.rules?.find((r) => r.is_default);

  let items: string[] = [];
  let itemsSource: InitialWorkbenchSelection["itemsSource"] = "preset";
  let activePresetId = "";
  let activeRuleId = "";
  let sortBy = "";

  if (cat.default_items && cat.default_items.length > 0) {
    items = [...cat.default_items];
    const src = cat.default_items_source;
    itemsSource =
      src === "custom" || src === "rule" || src === "preset" ? src : "custom";
    if (itemsSource === "preset") {
      const matched = (cat.quick_presets || []).find((p) => {
        const pItems = p.items || [];
        return (
          pItems.length === items.length &&
          pItems.every((id, idx) => id === items[idx])
        );
      });
      if (matched) {
        activePresetId = matched.id;
        sortBy = matched.sort_by || "";
      }
    } else if (itemsSource === "rule" && prefRule) {
      activeRuleId = prefRule.id;
      sortBy = prefRule.sort_by || "";
    }
  } else if (!isGroup && cat.preferences?.default_items?.length) {
    items = [...cat.preferences.default_items];
    itemsSource = "custom";
  } else if (prefRule && prefRule.items?.length) {
    items = [...prefRule.items];
    itemsSource = "rule";
    activeRuleId = prefRule.id;
    sortBy = prefRule.sort_by || "";
  } else if (!isGroup && cat.preferences?.last_items?.length) {
    items = [...cat.preferences.last_items];
    itemsSource = "custom";
  } else if (defaultPreset) {
    items = [...(defaultPreset.items || [])];
    itemsSource = "preset";
    activePresetId = defaultPreset.id;
    sortBy = defaultPreset.sort_by || "";
  } else {
    items = (cat.items || [])
      .filter((i) => i.enabled)
      .slice(0, 4)
      .map((i) => i.id);
    itemsSource = "preset";
  }

  return {
    backends: selectedBackends,
    selectionMode,
    pinnedOfflineNames,
    items,
    itemsSource,
    activePresetId,
    activeRuleId,
    sortBy,
  };
}
