// Pure multi-backend side-by-side comparison logic for TaskDetailPage (R5).

import { nodeHealth } from "./reportMetrics.ts";
import { extractPeakSpeedMbps } from "./speedUnit.ts";

export type CompareMetric =
  | "overview"
  | "latency"
  | "download"
  | "upload"
  | "unlocks";

export interface CompareMeasurementLike {
  node_id: string;
  backend_id: string;
  item_id: string;
  kind: string;
  unit: string;
  direction?: string;
  status: string;
  has_value: boolean;
  value: number;
  threads?: number;
  samples?: { offset: number; value: number }[] | null;
  stats?: {
    peak?: number;
    max?: number;
  } | null;
}

export interface CompareBackendStateLike {
  state?: string;
  reason?: string;
  reason_en?: string;
}

export interface CompareCell {
  backendId: string;
  backendState: string;
  status: "ok" | "partial" | "failed" | "offline" | "pending" | "empty";
  minLatency: number | null;
  maxDownload: number | null;
  peakDownload: number | null;
  maxUpload: number | null;
  peakUpload: number | null;
  downloadThreads: number;
  uploadThreads: number;
  unlockCount: number;
  serviceTotal: number;
  isBest: boolean;
}

export interface CompareNodeRow {
  nodeId: string;
  name: string;
  protocol: string;
  cells: Record<string, CompareCell>;
  bestBackends: string[];
  anyHealthy: boolean;
  hasIssue: boolean;
  allPending: boolean;
  bestLatency: number;
  bestDownload: number;
  bestPeakDownload: number | null;
  bestUpload: number;
  bestPeakUpload: number | null;
  bestUnlocks: number;
}

export interface CompareResultLike {
  node_order?: string[];
  node_names?: Record<string, string>;
  node_protocols?: Record<string, string>;
  backends?: string[];
  selected_items?: string[];
  measurements?: CompareMeasurementLike[];
  backend_states?: Record<string, CompareBackendStateLike>;
  backend_runs?: { backend_id: string; state: string }[];
}

function resolveBackendState(
  result: CompareResultLike,
  bid: string,
  taskActive: boolean
): string {
  const fromStates = result.backend_states?.[bid]?.state;
  if (fromStates) return fromStates;
  const run = result.backend_runs?.find((r) => r.backend_id === bid);
  if (run?.state) return run.state;
  return taskActive ? "running" : "completed";
}

function summarizeCell(
  bid: string,
  list: CompareMeasurementLike[],
  selectedItems: readonly string[],
  backendState: string,
  taskActive: boolean
): CompareCell {
  const serviceTotal = selectedItems.filter((id) =>
    id.startsWith("service.")
  ).length;
  const base: CompareCell = {
    backendId: bid,
    backendState,
    status: "empty",
    minLatency: null,
    maxDownload: null,
    peakDownload: null,
    maxUpload: null,
    peakUpload: null,
    downloadThreads: 1,
    uploadThreads: 1,
    unlockCount: 0,
    serviceTotal,
    isBest: false,
  };

  if (backendState === "offline") {
    return { ...base, status: "offline" };
  }
  if (list.length === 0) {
    if (
      taskActive ||
      backendState === "pending" ||
      backendState === "running"
    ) {
      return { ...base, status: "pending" };
    }
    if (backendState === "failed") {
      return { ...base, status: "failed" };
    }
    return base;
  }

  const health = nodeHealth(list);
  const hasSuccess = health.observed;
  const hasFailure = health.hasFailure || health.hasCoreMissing;
  let minLatency = Infinity;
  let maxDownload = -1;
  let peakDownload = -1;
  let maxUpload = -1;
  let peakUpload = -1;
  let downloadThreads = 1;
  let uploadThreads = 1;
  let unlockCount = 0;

  for (const m of list) {
    if (m.status === "success" && m.has_value && Number.isFinite(m.value)) {
      if (m.unit === "ms") {
        minLatency = Math.min(minLatency, m.value);
      }
      if (
        m.kind === "download" ||
        m.direction === "download" ||
        m.item_id.includes("download")
      ) {
        const mbps = m.unit === "B/s" ? (m.value * 8) / 1_000_000 : m.value;
        if (mbps > maxDownload) {
          maxDownload = mbps;
          downloadThreads = m.threads && m.threads > 0 ? m.threads : 1;
        }
        const pk = extractPeakSpeedMbps(m);
        if (pk !== null && pk > peakDownload) {
          peakDownload = pk;
        }
      }
      if (
        m.kind === "upload" ||
        m.direction === "upload" ||
        m.item_id.includes("upload")
      ) {
        const mbps = m.unit === "B/s" ? (m.value * 8) / 1_000_000 : m.value;
        if (mbps > maxUpload) {
          maxUpload = mbps;
          uploadThreads = m.threads && m.threads > 0 ? m.threads : 1;
        }
        const pk = extractPeakSpeedMbps(m);
        if (pk !== null && pk > peakUpload) {
          peakUpload = pk;
        }
      }
    }

    if (
      (m.kind === "service" || m.item_id.startsWith("service.")) &&
      (m.status === "success" || m.status === "partial")
    ) {
      unlockCount++;
    }
  }

  const stillRunning =
    (taskActive || backendState === "pending" || backendState === "running") &&
    selectedItems.length > 0 &&
    list.length < selectedItems.length;

  let status: CompareCell["status"];
  if (hasSuccess && !hasFailure) {
    status = stillRunning ? "pending" : "ok";
  } else if (hasSuccess && hasFailure) {
    status = "partial";
  } else if (hasFailure) {
    status = "failed";
  } else if (stillRunning) {
    status = "pending";
  } else {
    status = "empty";
  }

  return {
    backendId: bid,
    backendState,
    status,
    minLatency: Number.isFinite(minLatency) ? minLatency : null,
    maxDownload: maxDownload >= 0 ? maxDownload : null,
    peakDownload: peakDownload >= 0 ? peakDownload : null,
    maxUpload: maxUpload >= 0 ? maxUpload : null,
    peakUpload: peakUpload >= 0 ? peakUpload : null,
    downloadThreads,
    uploadThreads,
    unlockCount,
    serviceTotal,
    isBest: false,
  };
}

function findBestBackends(
  cells: readonly CompareCell[],
  metric: CompareMetric
): string[] {
  const usable = cells.filter(
    (c) => c.status !== "offline" && c.status !== "failed" && c.status !== "empty"
  );
  if (usable.length === 0) return [];

  if (metric === "latency") {
    const withVal = usable.filter((c) => c.minLatency !== null);
    if (withVal.length === 0) return [];
    const best = Math.min(...withVal.map((c) => c.minLatency!));
    return withVal
      .filter((c) => Math.abs(c.minLatency! - best) < 0.001)
      .map((c) => c.backendId);
  }

  if (metric === "download") {
    const withVal = usable.filter(
      (c) => c.maxDownload !== null && c.maxDownload > 0
    );
    if (withVal.length === 0) return [];
    const best = Math.max(...withVal.map((c) => c.maxDownload!));
    return withVal
      .filter((c) => Math.abs(c.maxDownload! - best) < 0.01)
      .map((c) => c.backendId);
  }

  if (metric === "upload") {
    const withVal = usable.filter(
      (c) => c.maxUpload !== null && c.maxUpload > 0
    );
    if (withVal.length === 0) return [];
    const best = Math.max(...withVal.map((c) => c.maxUpload!));
    return withVal
      .filter((c) => Math.abs(c.maxUpload! - best) < 0.01)
      .map((c) => c.backendId);
  }

  if (metric === "unlocks") {
    const withVal = usable.filter((c) => c.unlockCount > 0);
    if (withVal.length === 0) return [];
    const best = Math.max(...withVal.map((c) => c.unlockCount));
    return withVal
      .filter((c) => c.unlockCount === best)
      .map((c) => c.backendId);
  }

  // Overview: prefer healthy ("ok"), then fastest download if any, else lowest latency, else most unlocks.
  const okOnly = usable.filter((c) => c.status === "ok");
  const pool = okOnly.length > 0 ? okOnly : usable;

  const dlBest = findBestBackends(pool, "download");
  if (dlBest.length > 0) return dlBest;

  const latBest = findBestBackends(pool, "latency");
  if (latBest.length > 0) return latBest;

  const ulkBest = findBestBackends(pool, "unlocks");
  if (ulkBest.length > 0) return ulkBest;

  return okOnly.map((c) => c.backendId);
}

/**
 * buildMultiBackendComparison constructs side-by-side per-node backend cells
 * and marks the best-performing backend(s) per node for the chosen metric.
 */
export function buildMultiBackendComparison(
  result: CompareResultLike,
  nodeIds: readonly string[],
  metric: CompareMetric,
  taskActive = false
): CompareNodeRow[] {
  const backends = result.backends || [];
  const selectedItems = result.selected_items || [];
  const grouped = new Map<string, CompareMeasurementLike[]>();

  for (const m of result.measurements || []) {
    const key = `${m.node_id}|${m.backend_id}`;
    let arr = grouped.get(key);
    if (!arr) {
      arr = [];
      grouped.set(key, arr);
    }
    arr.push(m);
  }

  return nodeIds.map((nodeId) => {
    const cellList: CompareCell[] = backends.map((bid) => {
      const list = grouped.get(`${nodeId}|${bid}`) || [];
      const bState = resolveBackendState(result, bid, taskActive);
      return summarizeCell(bid, list, selectedItems, bState, taskActive);
    });
    const bestBackends = findBestBackends(cellList, metric);
    const bestSet = new Set(bestBackends);
    const cells: Record<string, CompareCell> = {};
    let anyHealthy = false;
    let hasFailureOrPartial = false;
    let allPending = cellList.length > 0;
    let bestLatency = Infinity;
    let bestDownload = 0;
    let bestPeakDownload: number | null = null;
    let bestUpload = 0;
    let bestPeakUpload: number | null = null;
    let bestUnlocks = 0;

    for (const c of cellList) {
      cells[c.backendId] = { ...c, isBest: bestSet.has(c.backendId) };
      if (c.status === "ok") anyHealthy = true;
      if (c.status === "failed" || c.status === "partial") {
        hasFailureOrPartial = true;
      }
      if (c.status !== "pending") {
        allPending = false;
      }
      if (c.status !== "offline" && c.status !== "failed" && c.status !== "empty") {
        if (c.minLatency !== null && c.minLatency < bestLatency) {
          bestLatency = c.minLatency;
        }
        if (c.maxDownload !== null && c.maxDownload > bestDownload) {
          bestDownload = c.maxDownload;
        }
        const dlPeak = c.peakDownload;
        if (dlPeak !== null && dlPeak > (bestPeakDownload ?? -1)) {
          bestPeakDownload = dlPeak;
        }
        if (c.maxUpload !== null && c.maxUpload > bestUpload) {
          bestUpload = c.maxUpload;
        }
        const ulPeak = c.peakUpload;
        if (ulPeak !== null && ulPeak > (bestPeakUpload ?? -1)) {
          bestPeakUpload = ulPeak;
        }
        if (c.unlockCount > bestUnlocks) {
          bestUnlocks = c.unlockCount;
        }
      }
    }

    const hasIssue = !allPending && (hasFailureOrPartial || !anyHealthy);

    return {
      nodeId,
      name: result.node_names?.[nodeId] || nodeId,
      protocol: result.node_protocols?.[nodeId] || "",
      cells,
      bestBackends,
      anyHealthy,
      hasIssue,
      allPending,
      bestLatency,
      bestDownload,
      bestPeakDownload,
      bestUpload,
      bestPeakUpload,
      bestUnlocks,
    };
  });
}

/**
 * filterAndSortCompareRows filters and sorts comparison rows using cross-backend
 * aggregated health and metrics rather than any single selected backend tab.
 */
export function filterAndSortCompareRows(
  rows: readonly CompareNodeRow[],
  opts: {
    search?: string;
    rowFilter?: "all" | "healthy" | "issues";
    sortCol?: string;
    sortDir?: "asc" | "desc";
  }
): CompareNodeRow[] {
  const q = (opts.search || "").trim().toLowerCase();
  const rowFilter = opts.rowFilter || "all";
  const sortCol = opts.sortCol || "original";
  const defaultDir: "asc" | "desc" =
    sortCol === "download" ||
    sortCol === "download_peak" ||
    sortCol === "upload" ||
    sortCol === "upload_peak" ||
    sortCol === "unlocks"
      ? "desc"
      : "asc";
  const dir = opts.sortDir || defaultDir;
  const mult = dir === "asc" ? 1 : -1;
  const sortPeak = (a: number | null, b: number | null) =>
    a === null || b === null ? Number(a === null) - Number(b === null) : (a - b) * mult;

  const list = rows.filter((r) => {
    if (rowFilter === "healthy" && !r.anyHealthy) return false;
    if (rowFilter === "issues" && !r.hasIssue) return false;
    if (!q) return true;
    return (
      r.name.toLowerCase().includes(q) ||
      r.protocol.toLowerCase().includes(q)
    );
  });

  if (sortCol === "latency") {
    list.sort((a, b) => {
      const aFin = Number.isFinite(a.bestLatency);
      const bFin = Number.isFinite(b.bestLatency);
      if (aFin !== bFin) return aFin ? -1 : 1;
      if (!aFin && !bFin) return 0;
      return (a.bestLatency - b.bestLatency) * mult;
    });
  } else if (sortCol === "download") {
    list.sort((a, b) => (a.bestDownload - b.bestDownload) * mult);
  } else if (sortCol === "download_peak") {
    list.sort((a, b) => sortPeak(a.bestPeakDownload, b.bestPeakDownload));
  } else if (sortCol === "upload") {
    list.sort((a, b) => (a.bestUpload - b.bestUpload) * mult);
  } else if (sortCol === "upload_peak") {
    list.sort((a, b) => sortPeak(a.bestPeakUpload, b.bestPeakUpload));
  } else if (sortCol === "unlocks") {
    list.sort((a, b) => (a.bestUnlocks - b.bestUnlocks) * mult);
  } else if (sortCol === "name") {
    list.sort((a, b) => a.name.localeCompare(b.name) * mult);
  }
  return list;
}
