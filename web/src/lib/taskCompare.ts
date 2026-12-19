import { changedHops, routeSides, sameConditions, type Observation } from "./diagnostics.ts";
// Pure dual-task historical comparison engine (Task A baseline vs Task B target).
import { nodeHealth, isServiceItem } from "./reportMetrics.ts";
import { extractPeakSpeedMbps } from "./speedUnit.ts";

export interface CompareMeasurementLike {
  node_id: string;
  backend_id: string;
  item_id: string;
  kind: string;
  unit: string;
  status: string;
  has_value: boolean;
  value: number;
  service_region?: string;
  diagnostic?: Observation;
  samples?: { offset: number; value: number }[];
  stats?: {
    peak?: number;
    max?: number;
    loss_percent?: number;
  } | null;
}

export interface CompareResultLike<
  M extends CompareMeasurementLike = CompareMeasurementLike,
> {
  task_id?: string;
  node_order?: string[];
  node_names?: Record<string, string>;
  node_keys?: Record<string, string>;
  node_protocols?: Record<string, string>;
  backends?: string[];
  backend_names?: Record<string, string>;
  selected_items?: string[];
  selection?: {
    offered?: { id: string; label?: string }[];
    selected?: string[];
  };
  measurements?: M[];
}

export type TaskCompareDiffKind = "changed" | "added" | "removed" | "unchanged" | "incomparable";

export type TaskCompareSortKey =
  | "original"
  | "name"
  | "delayDelta"
  | "downDelta"
  | "upDelta"
  | "lossDelta"
  | "unlockDelta"
  | "diffKind";

export interface NodeSnapshotMetrics {
  nodeId: string;
  route?: Observation;
  name: string;
  protocol: string;
  healthy: boolean;
  latencyMs: number | null;
  downloadMbps: number | null;
  downloadPeakMbps: number | null;
  uploadMbps: number | null;
  uploadPeakMbps: number | null;
  lossPercent: number | null;
  unlocks: string[];
  unlockRegions: Record<string, string>;
}

export interface TaskCompareRow {
  matchKey: string;
  ambiguous?: boolean;
  orderIdx: number;
  name: string;
  protocol: string;
  diffKind: TaskCompareDiffKind;
  a: NodeSnapshotMetrics | null;
  b: NodeSnapshotMetrics | null;
  delayDeltaMs: number | null;
  downDeltaMbps: number | null;
  downPeakDeltaMbps: number | null;
  upPeakDeltaMbps: number | null;
  upDeltaMbps: number | null;
  lossDelta: number | null;
  gainedUnlocks: string[];
  lostUnlocks: string[];
  unlockDelta: number;
}

export interface TaskCompareSummary {
  totalA: number;
  totalB: number;
  matchedCount: number;
  addedCount: number;
  removedCount: number;
  changedCount: number;
  unchangedCount: number;
  incomparableCount: number;
  healthyA: number;
  healthyB: number;
  healthyDelta: number;
  avgLatencyA: number | null;
  avgLatencyB: number | null;
  avgLatencyDelta: number | null;
  avgDownA: number | null;
  avgDownB: number | null;
  avgDownDelta: number | null;
  peakDownA: number | null;
  peakDownB: number | null;
  peakDownDelta: number | null;
  avgUpA: number | null;
  avgUpB: number | null;
  avgUpDelta: number | null;
  peakUpA: number | null;
  peakUpB: number | null;
  peakUpDelta: number | null;
  unlockPassA: number;
  unlockPassB: number;
  unlockPassDelta: number;
}

export interface TaskCompareReport {
  backendA: string;
  backendB: string;
  itemLabels: Record<string, string>;
  summary: TaskCompareSummary;
  rows: TaskCompareRow[];
}

function normalizeNodeName(name: string): string {
  return String(name || "")
    .trim()
    .replace(/\s+/g, " ")
    .toLowerCase();
}

function toMbps(value: number, unit: string): number {
  if (unit === "B/s") return (value * 8) / 1_000_000;
  return value;
}

function extractNodeMetrics<M extends CompareMeasurementLike>(
  res: CompareResultLike<M>,
  backendId: string
): {
  ordered: { baseKey: string; uniqueKey: string; metrics: NodeSnapshotMetrics }[];
  hasNodeKeys: boolean;
} {
  const byNode = new Map<string, M[]>();
  for (const m of res.measurements || []) {
    if (backendId && m.backend_id !== backendId) continue;
    let arr = byNode.get(m.node_id);
    if (!arr) {
      arr = [];
      byNode.set(m.node_id, arr);
    }
    arr.push(m);
  }

  const order = res.node_order || [];
  const hasNodeKeys = Boolean(
    res.node_keys && Object.keys(res.node_keys).length > 0
  );
  const seenCounts = new Map<string, number>();
  const ordered: {
    baseKey: string;
    uniqueKey: string;
    metrics: NodeSnapshotMetrics;
  }[] = [];

  for (const nodeId of order) {
    const name = res.node_names?.[nodeId] || nodeId;
    const protocol = res.node_protocols?.[nodeId] || "";
    const rawKey = (res.node_keys?.[nodeId] || "").trim();
    const baseKey = rawKey
      ? `k:${rawKey}`
      : `n:${normalizeNodeName(name) || nodeId}`;
    const count = (seenCounts.get(baseKey) || 0) + 1;
    seenCounts.set(baseKey, count);
    const uniqueKey = count === 1 ? baseKey : `${baseKey}#${count}`;

    const list = byNode.get(nodeId) || [];
    let latencyMs: number | null = null;
    let latencyPriority = 99;
    let lossPriority = 99;
    let downloadMbps: number | null = null;
    let downloadPeakMbps: number | null = null;
    let uploadMbps: number | null = null;
    let uploadPeakMbps: number | null = null;
    let lossPercent: number | null = null;
    const unlocks: string[] = [];
    const unlockRegions: Record<string, string> = {};

    const { healthy } = nodeHealth(list);
    for (const m of list) {
      const ok = m.status === "success" || m.status === "partial";

      // Extract packet loss even when status is failed/timeout (e.g. 100% loss).
      if (
        m.stats &&
        typeof m.stats.loss_percent === "number" &&
        Number.isFinite(m.stats.loss_percent) &&
        (m.unit === "ms" || m.kind === "latency")
      ) {
        const prio =
          m.item_id === "latency.http"
            ? 1
            : m.item_id === "latency.tcp"
              ? 2
              : 3;
        if (prio < lossPriority) {
          lossPercent = m.stats.loss_percent;
          lossPriority = prio;
        }
      } else if (m.unit === "%" && m.has_value && Number.isFinite(m.value)) {
        lossPercent = m.value;
        lossPriority = 0;
      }

      if (m.has_value && Number.isFinite(m.value) && ok) {
        if (m.unit === "ms") {
          const prio =
            m.item_id === "latency.http"
              ? 1
              : m.item_id === "latency.tcp"
                ? 2
                : 3;
          if (prio < latencyPriority) {
            latencyMs = m.value;
            latencyPriority = prio;
          }
        } else if (
          m.item_id === "bandwidth.download" ||
          (m.kind === "bandwidth" && m.item_id.includes("download"))
        ) {
          downloadMbps = toMbps(m.value, m.unit);
          downloadPeakMbps = extractPeakSpeedMbps(m);
        } else if (
          m.item_id === "bandwidth.upload" ||
          (m.kind === "bandwidth" && m.item_id.includes("upload"))
        ) {
          uploadMbps = toMbps(m.value, m.unit);
          uploadPeakMbps = extractPeakSpeedMbps(m);
        }
      }

      if (isServiceItem(m) && ok) {
        if (!unlocks.includes(m.item_id)) {
          unlocks.push(m.item_id);
        }
        if (m.service_region) {
          unlockRegions[m.item_id] = m.service_region;
        }
      }
    }

    ordered.push({
      baseKey,
      uniqueKey,
      metrics: {
        nodeId,
        route: list.find(m => m.item_id === "diagnostics.route")?.diagnostic,
        name,
        protocol,
        healthy,
        latencyMs,
        downloadMbps,
        downloadPeakMbps,
        uploadMbps,
        uploadPeakMbps,
        lossPercent,
        unlocks,
        unlockRegions,
      },
    });
  }

  return { ordered, hasNodeKeys };
}

function avg(nums: number[]): number | null {
  if (nums.length === 0) return null;
  return nums.reduce((acc, v) => acc + v, 0) / nums.length;
}

function peak(nums: number[]): number | null {
  if (nums.length === 0) return null;
  return Math.max(...nums);
}

function deltaOrNull(a: number | null, b: number | null): number | null {
  if (a === null || b === null) return null;
  return b - a;
}

function roundNum(v: number | null, digits = 2): number | null {
  if (v === null || !Number.isFinite(v)) return null;
  const f = 10 ** digits;
  return Math.round(v * f) / f;
}

export function buildTaskComparison<M extends CompareMeasurementLike>(
  resultA: CompareResultLike<M>,
  resultB: CompareResultLike<M>,
  opts: {
    backendA?: string;
    backendB?: string;
  } = {}
): TaskCompareReport {
  const backendA =
    opts.backendA && (resultA.backends || []).includes(opts.backendA)
      ? opts.backendA
      : resultA.backends?.[0] || "";
  const backendB =
    opts.backendB && (resultB.backends || []).includes(opts.backendB)
      ? opts.backendB
      : resultB.backends?.[0] || "";

  const itemLabels: Record<string, string> = {};
  for (const it of resultA.selection?.offered || []) {
    itemLabels[it.id] = it.label || it.id;
  }
  for (const it of resultB.selection?.offered || []) {
    if (!itemLabels[it.id]) itemLabels[it.id] = it.label || it.id;
  }

  const snapA = extractNodeMetrics(resultA, backendA);
  const snapB = extractNodeMetrics(resultB, backendB);

  // If only one task has node_keys (e.g. legacy task without keys vs newer task),
  // match by normalized name so nodes still align cleanly.
  const useNodeKeys = snapA.hasNodeKeys && snapB.hasNodeKeys;
  const rekey = (list: typeof snapA.ordered) => {
    if (useNodeKeys) return list;
    const counts = new Map<string, number>();
    return list.map((entry) => {
      const baseKey = `n:${normalizeNodeName(entry.metrics.name) || entry.metrics.nodeId}`;
      const c = (counts.get(baseKey) || 0) + 1;
      counts.set(baseKey, c);
      return {
        ...entry,
        baseKey,
        uniqueKey: c === 1 ? baseKey : `${baseKey}#${c}`,
      };
    });
  };

  const listA = rekey(snapA.ordered);
  const listB = rekey(snapB.ordered);

  // Name-only duplicates cannot be matched by occurrence order after a reorder.
  const ambiguousKeys = new Set<string>();
  for (const list of [listA, listB]) {
    const seen = new Set<string>();
    for (const { baseKey } of list) {
      if (seen.has(baseKey)) ambiguousKeys.add(baseKey);
      seen.add(baseKey);
    }
  }
  const mapB = new Map<string, NodeSnapshotMetrics>();
  for (const entry of listB) {
    mapB.set(entry.uniqueKey, entry.metrics);
  }

  const rows: TaskCompareRow[] = [];
  const consumedB = new Set<string>();
  let orderIdx = 0;

  const buildRow = (
    matchKey: string,
    a: NodeSnapshotMetrics | null,
    b: NodeSnapshotMetrics | null
  ): TaskCompareRow => {
    const delayDeltaMs = roundNum(
      deltaOrNull(a?.latencyMs ?? null, b?.latencyMs ?? null),
      1
    );
    const downDeltaMbps = roundNum(
      deltaOrNull(a?.downloadMbps ?? null, b?.downloadMbps ?? null),
      2
    );
    const upDeltaMbps = roundNum(
      deltaOrNull(a?.uploadMbps ?? null, b?.uploadMbps ?? null),
      2
    );
    const downPeakDeltaMbps = roundNum(
      deltaOrNull(a?.downloadPeakMbps ?? null, b?.downloadPeakMbps ?? null), 2
    );
    const upPeakDeltaMbps = roundNum(
      deltaOrNull(a?.uploadPeakMbps ?? null, b?.uploadPeakMbps ?? null), 2
    );
    const lossDelta = roundNum(
      deltaOrNull(a?.lossPercent ?? null, b?.lossPercent ?? null),
      1
    );

    const setA = new Set(a?.unlocks || []);
    const setB = new Set(b?.unlocks || []);
    const gainedUnlocks = Array.from(setB).filter((id) => !setA.has(id));
    const lostUnlocks = Array.from(setA).filter((id) => !setB.has(id));
    const unlockDelta = setB.size - setA.size;

    let diffKind: TaskCompareDiffKind;
    if (!a && b) {
      diffKind = "added";
    } else if (a && !b) {
      diffKind = "removed";
    } else if (a && b) {
      const metricPresenceChanged =
        (a.latencyMs === null) !== (b.latencyMs === null) ||
        (a.downloadMbps === null) !== (b.downloadMbps === null) ||
        (a.uploadMbps === null) !== (b.uploadMbps === null) ||
        (a.downloadPeakMbps === null) !== (b.downloadPeakMbps === null) ||
        (a.uploadPeakMbps === null) !== (b.uploadPeakMbps === null) ||
        (a.lossPercent === null) !== (b.lossPercent === null);
      const sides = new Set([...routeSides(a.route?.mode ?? ""), ...routeSides(b.route?.mode ?? "")]);
      let routeChanged = false;
      let incomplete = false;
      for (const side of sides) {
        const left = a.route?.segments?.find(s => s.side === side);
        const right = b.route?.segments?.find(s => s.side === side);
        if (!left || !right || !sameConditions(left, right, backendA, backendB)) {
          incomplete = true;
          continue;
        }
        if (left.state !== right.state || left.destination?.avg_ms !== right.destination?.avg_ms ||
          left.destination?.loss_pct !== right.destination?.loss_pct || changedHops(left, right).length > 0) {
          routeChanged = true;
        }
      }
      const changed =
        a.healthy !== b.healthy ||
        metricPresenceChanged ||
        (delayDeltaMs !== null && Math.abs(delayDeltaMs) >= 10) ||
        (downDeltaMbps !== null && Math.abs(downDeltaMbps) >= 1) ||
        (upDeltaMbps !== null && Math.abs(upDeltaMbps) >= 1) ||
        (downPeakDeltaMbps !== null && downPeakDeltaMbps !== 0) ||
        (upPeakDeltaMbps !== null && upPeakDeltaMbps !== 0) ||
        (lossDelta !== null && Math.abs(lossDelta) >= 1) ||
        gainedUnlocks.length > 0 ||
        lostUnlocks.length > 0;
      diffKind = sides.size
        ? routeChanged ? "changed" : incomplete ? "incomparable" : "unchanged"
        : changed ? "changed" : "unchanged";
    } else {
      diffKind = "unchanged";
    }

    return {
      matchKey,
      orderIdx: orderIdx++,
      name: b?.name || a?.name || matchKey,
      protocol: b?.protocol || a?.protocol || "",
      diffKind,
      a,
      b,
      delayDeltaMs,
      downDeltaMbps,
      downPeakDeltaMbps,
      upPeakDeltaMbps,
      upDeltaMbps,
      lossDelta,
      gainedUnlocks,
      lostUnlocks,
      unlockDelta,
    };
  };

  for (const entryA of listA) {
    if (ambiguousKeys.has(entryA.baseKey)) {
      rows.push({ ...buildRow("a:" + entryA.uniqueKey, entryA.metrics, null), ambiguous: true });
      continue;
    }
    const matchB = mapB.get(entryA.uniqueKey) || null;
    if (matchB) consumedB.add(entryA.uniqueKey);
    rows.push(buildRow(entryA.uniqueKey, entryA.metrics, matchB));
  }

  for (const entryB of listB) {
    if (ambiguousKeys.has(entryB.baseKey)) {
      rows.push({ ...buildRow("b:" + entryB.uniqueKey, null, entryB.metrics), ambiguous: true });
      continue;
    }
    if (consumedB.has(entryB.uniqueKey)) continue;
    rows.push(buildRow(entryB.uniqueKey, null, entryB.metrics));
  }

  // Summary aggregates
  const latA: number[] = [];
  const latB: number[] = [];
  const downA: number[] = [];
  const downB: number[] = [];
  const upA: number[] = [];
  const upB: number[] = [];
  let healthyA = 0;
  let healthyB = 0;
  let unlockPassA = 0;
  let unlockPassB = 0;

  for (const entry of listA) {
    const m = entry.metrics;
    if (m.healthy) healthyA++;
    if (m.latencyMs !== null) latA.push(m.latencyMs);
    if (m.downloadMbps !== null) downA.push(m.downloadMbps);
    if (m.uploadMbps !== null) upA.push(m.uploadMbps);
    unlockPassA += m.unlocks.length;
  }
  for (const entry of listB) {
    const m = entry.metrics;
    if (m.healthy) healthyB++;
    if (m.latencyMs !== null) latB.push(m.latencyMs);
    if (m.downloadMbps !== null) downB.push(m.downloadMbps);
    if (m.uploadMbps !== null) upB.push(m.uploadMbps);
    unlockPassB += m.unlocks.length;
  }

  let matchedCount = 0;
  let addedCount = 0;
  let removedCount = 0;
  let changedCount = 0;
  let unchangedCount = 0;
  let incomparableCount = 0;
  for (const r of rows) {
    if (r.ambiguous) continue;
    if (r.a && r.b) matchedCount++;
    if (r.diffKind === "added") addedCount++;
    else if (r.diffKind === "removed") removedCount++;
    else if (r.diffKind === "changed") changedCount++;
    else if (r.diffKind === "incomparable") incomparableCount++;
    else unchangedCount++;
  }

  const avgLatencyA = roundNum(avg(latA), 1);
  const avgLatencyB = roundNum(avg(latB), 1);
  const avgDownA = roundNum(avg(downA), 2);
  const avgDownB = roundNum(avg(downB), 2);
  const peakDownA = roundNum(peak(listA.flatMap(({ metrics }) => metrics.downloadPeakMbps ?? [])), 2);
  const peakDownB = roundNum(peak(listB.flatMap(({ metrics }) => metrics.downloadPeakMbps ?? [])), 2);
  const avgUpA = roundNum(avg(upA), 2);
  const avgUpB = roundNum(avg(upB), 2);
  const peakUpA = roundNum(peak(listA.flatMap(({ metrics }) => metrics.uploadPeakMbps ?? [])), 2);
  const peakUpB = roundNum(peak(listB.flatMap(({ metrics }) => metrics.uploadPeakMbps ?? [])), 2);

  return {
    backendA,
    backendB,
    itemLabels,
    summary: {
      totalA: listA.length,
      totalB: listB.length,
      matchedCount,
      addedCount,
      removedCount,
      changedCount,
      unchangedCount,
      incomparableCount,
      healthyA,
      healthyB,
      healthyDelta: healthyB - healthyA,
      avgLatencyA,
      avgLatencyB,
      avgLatencyDelta: roundNum(deltaOrNull(avgLatencyA, avgLatencyB), 1),
      avgDownA,
      avgDownB,
      avgDownDelta: roundNum(deltaOrNull(avgDownA, avgDownB), 2),
      peakDownA,
      peakDownB,
      peakDownDelta: roundNum(deltaOrNull(peakDownA, peakDownB), 2),
      avgUpA,
      avgUpB,
      avgUpDelta: roundNum(deltaOrNull(avgUpA, avgUpB), 2),
      peakUpA,
      peakUpB,
      peakUpDelta: roundNum(deltaOrNull(peakUpA, peakUpB), 2),
      unlockPassA,
      unlockPassB,
      unlockPassDelta: unlockPassB - unlockPassA,
    },
    rows,
  };
}

const DIFF_KIND_WEIGHT: Record<TaskCompareDiffKind, number> = {
  changed: 0,
  added: 1,
  removed: 2,
  unchanged: 3,
  incomparable: 4,
};

export function filterAndSortTaskCompareRows(
  rows: readonly TaskCompareRow[],
  opts: {
    onlyDiff?: boolean;
    search?: string;
    sortBy?: TaskCompareSortKey;
    sortDir?: "asc" | "desc";
  } = {}
): TaskCompareRow[] {
  const q = String(opts.search || "")
    .trim()
    .toLowerCase();
  const filtered = rows.filter((r) => {
    if (opts.onlyDiff && (r.diffKind === "unchanged" || r.diffKind === "incomparable")) return false;
    if (q) {
      const hay = `${r.name} ${r.protocol}`.toLowerCase();
      if (!hay.includes(q)) return false;
    }
    return true;
  });

  const sortBy = opts.sortBy || "original";
  const dir = opts.sortDir === "desc" ? -1 : 1;

  const cmpNullable = (a: number | null, b: number | null): number => {
    if (a === null && b === null) return 0;
    if (a === null) return 1;
    if (b === null) return -1;
    return (a - b) * dir;
  };

  return filtered.slice().sort((x, y) => {
    let diff = 0;
    switch (sortBy) {
      case "name":
        diff = x.name.localeCompare(y.name) * dir;
        break;
      case "delayDelta":
        diff = cmpNullable(x.delayDeltaMs, y.delayDeltaMs);
        break;
      case "downDelta":
        diff = cmpNullable(x.downDeltaMbps, y.downDeltaMbps);
        break;
      case "upDelta":
        diff = cmpNullable(x.upDeltaMbps, y.upDeltaMbps);
        break;
      case "lossDelta":
        diff = cmpNullable(x.lossDelta, y.lossDelta);
        break;
      case "unlockDelta":
        diff = (x.unlockDelta - y.unlockDelta) * dir;
        break;
      case "diffKind":
        diff = (DIFF_KIND_WEIGHT[x.diffKind] - DIFF_KIND_WEIGHT[y.diffKind]) * dir;
        break;
      case "original":
      default:
        diff = (x.orderIdx - y.orderIdx) * dir;
        break;
    }
    return diff !== 0 ? diff : x.orderIdx - y.orderIdx;
  });
}
