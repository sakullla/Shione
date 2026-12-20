// Pure report normalization, KPI computation, filtering/sorting, and
// Entry -> Exit topology aggregation shared by TaskDetailPage and InvitePage.
// Zero app imports so `node --test src/lib/*.test.ts` runs it directly.

import { routeSides, type Observation } from "./diagnostics.ts";
import { extractAvgSpeedMbps, extractPeakSpeedMbps } from "./speedUnit.ts";

export interface ReportNetworkLike {
  ip?: string;
  family?: string;
  country?: string;
  region?: string;
  region_en?: string;
  flag?: string;
  asn?: number;
  organization?: string;
  label?: string;
}

export interface ReportMeasurementLike {
  node_id: string;
  diagnostic?: Observation;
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
    count?: number;
    min?: number;
    max?: number;
    mean?: number;
    total?: number;
    stddev?: number;
    peak?: number;
    loss_percent?: number;
  } | null;
  network?: ReportNetworkLike | null;
}

export interface ReportResultLike<
  M extends ReportMeasurementLike = ReportMeasurementLike,
  N extends ReportNetworkLike = ReportNetworkLike,
> {
  node_order?: string[];
  node_names?: Record<string, string>;
  node_protocols?: Record<string, string>;
  node_entrances?: Record<string, N[]>;
  backends?: string[];
  backend_names?: Record<string, string>;
  backend_states?: Record<string, { state?: string }>;
  backend_runs?: { backend_id: string; state: string }[];
  selected_items?: string[];
  measurements?: M[];
}

export interface NormalizedReportRow<
  M extends ReportMeasurementLike = ReportMeasurementLike,
  N extends ReportNetworkLike = ReportNetworkLike,
> {
  idx: number;
  nodeId: string;
  name: string;
  protocol: string;
  entrances: N[];
  exitNetwork: N | null;
  measurements: Map<string, M>;
  queued: boolean;
  inProgress: boolean;
  healthy: boolean;
  hasFailure: boolean;
  minLatency: number;
  maxDownload: number;
  maxUpload: number;
  peakDownload: number;
  peakUpload: number;
  unlockCount: number;
  serviceTotal: number;
}

export interface ReportKpis {
  total: number;
  evaluated: number;
  healthy: number;
  issues: number;
  rate: number | null;
  fastestMs: number | null;
  hasDownload: boolean;
  hasUpload: boolean;
  hasDownloadPeak: boolean;
  hasUploadPeak: boolean;
  peakMbps: number;
  peakUploadMbps: number;
  peakDownloadBurstMbps: number;
  peakUploadBurstMbps: number;
  totalUnlocks: number;
  unlockedNodes: number;
  hasServiceItems: boolean;
}

export type ReportRowFilter = "all" | "healthy" | "issues";
export type ReportSortDir = "asc" | "desc";
export type ReportSortColumn =
  | "original"
  | "latency"
  | "download"
  | "download_peak"
  | "upload"
  | "upload_peak"
  | "unlocks"
  | "name"
  | "protocol"
  | `item:${string}`
  | `item_peak:${string}`;

export interface TopologyNodeRef {
  nodeId: string;
  name: string;
  protocol: string;
  healthy: boolean;
  queued: boolean;
  inProgress: boolean;
  hasFailure: boolean;
  minLatency: number;
  maxDownload: number;
}

export interface TopologyExitGroup {
  key: string;
  label: string;
  flag: string;
  region: string;
  asn: number | null;
  organization: string;
  ip: string;
  nodes: TopologyNodeRef[];
  healthyCount: number;
  share: number;
}

export interface TopologyEntryGroup {
  key: string;
  label: string;
  flag: string;
  region: string;
  asn: number | null;
  organization: string;
  ip: string;
  isDirectFallback: boolean;
  totalNodes: number;
  healthyCount: number;
  exits: TopologyExitGroup[];
}

export interface TopologyFlowSummary {
  entries: TopologyEntryGroup[];
  entryCount: number;
  exitCount: number;
  nodeCount: number;
}

export function formatCompactMbps(v: number): string {
  if (!Number.isFinite(v)) return "0.0";
  return v >= 100 ? v.toFixed(0) : v.toFixed(1);
}

export function measurementToMbps(
  m?: Pick<ReportMeasurementLike, "has_value" | "status" | "unit" | "value"> | null
): number | null {
  if (!m || !m.has_value || m.status !== "success" || !Number.isFinite(m.value)) {
    return null;
  }
  if (m.unit === "B/s") return (m.value * 8) / 1_000_000;
  if (m.unit === "Mbps") return m.value;
  return null;
}

export function isDownloadItem(
  m?: Pick<ReportMeasurementLike, "kind" | "direction" | "item_id"> | null
): boolean {
  if (!m) return false;
  return (
    m.kind === "download" ||
    m.direction === "download" ||
    m.item_id === "bandwidth.download" ||
    m.item_id.includes("download")
  );
}

export function isUploadItem(
  m?: Pick<ReportMeasurementLike, "kind" | "direction" | "item_id"> | null
): boolean {
  if (!m) return false;
  return (
    m.kind === "upload" ||
    m.direction === "upload" ||
    m.item_id === "bandwidth.upload" ||
    m.item_id.includes("upload")
  );
}

export function isServiceItem(
  m?: Pick<ReportMeasurementLike, "kind" | "item_id"> | null
): boolean {
  if (!m) return false;
  return m.kind === "service" || m.item_id.startsWith("service.");
}

/**
 * isCoreHealthItem mirrors internal/report/view.go:isCoreHealthItem (R10):
 * items measuring core connectivity, bandwidth, or primary exit reachability
 * (as opposed to auxiliary/streaming probes whose unknown/unsupported outcomes
 * do not imply an unhealthy node).
 */
export function isCoreHealthItem(itemId: string): boolean {
  return (
    itemId === "latency.tcp" ||
    itemId === "connectivity.http" ||
    itemId === "latency.loss" ||
    itemId === "bandwidth.download" ||
    itemId === "bandwidth.upload" ||
    itemId === "topology.exit_ip"
  );
}

export function resolveActiveBackendRunning(
  result: ReportResultLike | null | undefined,
  activeBackend: string,
  isTaskActive: boolean
): boolean {
  if (!isTaskActive) return false;
  const st = result?.backend_states?.[activeBackend]?.state;
  if (st) return st === "pending" || st === "running";
  const run = result?.backend_runs?.find((r) => r.backend_id === activeBackend);
  if (run) return run.state === "pending" || run.state === "running";
  return true;
}

/** Service restrictions establish connectivity. Partial core probes do not. */
export function nodeHealth(
  list: readonly Pick<ReportMeasurementLike, "kind" | "item_id" | "status" | "diagnostic">[]
) {
  let observed = false;
  let hasFailure = false;
  let hasCoreMissing = false;
  for (const m of list) {
    switch (m.status) {
      case "success":
        if (m.item_id === "diagnostics.route") {
          const sides = routeSides(m.diagnostic?.mode ?? "");
          // An incomplete observation is not an application outage. Conversely,
          // no destination reply is a valid outcome after all requested rounds.
          if (!sides.length || !sides.every(side => {
            const segment = m.diagnostic?.segments?.find(s => s.side === side);
            return segment && ["reached", "no_destination_reply"].includes(segment.state) &&
              segment.rounds > 0 && segment.rounds === segment.requested_rounds;
          })) hasFailure = true;
        }
        observed = true;
        break;
      case "partial":
      case "restricted":
        if (isServiceItem(m)) observed = true;
        else hasFailure = true;
        break;
      case "failed":
      case "timeout":
        hasFailure = true;
        break;
      default:
        if (isCoreHealthItem(m.item_id)) hasCoreMissing = true;
    }
  }
  return { observed, hasFailure, hasCoreMissing, healthy: observed && !hasFailure && !hasCoreMissing };
}

/**
 * normalizeReportRows converts raw TaskResult measurements for a backend into
 * uniform per-node rows with consistent queued / inProgress / healthy / metrics
 * semantics across TaskDetailPage and InvitePage.
 */
export function normalizeReportRows<
  M extends ReportMeasurementLike,
  N extends ReportNetworkLike,
>(
  result: ReportResultLike<M, N> | null | undefined,
  activeBackend: string,
  isActiveBackendRunning: boolean
): NormalizedReportRow<M, N>[] {
  if (!result) return [];
  const selectedItems = result.selected_items || [];
  const expectedCount = selectedItems.length;
  const serviceTotal = selectedItems.filter((id) =>
    id.startsWith("service.")
  ).length;

  const byNode = new Map<string, Map<string, M>>();
  for (const m of result.measurements || []) {
    if (activeBackend && m.backend_id !== activeBackend) continue;
    let map = byNode.get(m.node_id);
    if (!map) {
      map = new Map<string, M>();
      byNode.set(m.node_id, map);
    }
    map.set(m.item_id, m);
  }

  return (result.node_order || []).map((nid, idx) => {
    const mMap = byNode.get(nid) || new Map<string, M>();
    const list = Array.from(mMap.values());
    const queued = isActiveBackendRunning && list.length === 0;
    const inProgress =
      isActiveBackendRunning &&
      list.length > 0 &&
      expectedCount > 0 &&
      list.length < expectedCount;
    const { healthy, hasFailure } = nodeHealth(list);
    let minLatency = Infinity;
    let maxDownload = 0;
    let maxUpload = 0;
    let peakDownload = 0;
    let peakUpload = 0;
    let unlockCount = 0;
    let exitNetwork: N | null = null;

    for (const m of list) {
      const serviceItem = isServiceItem(m);
      if (
        m.has_value &&
        m.unit === "ms" &&
        m.status === "success" &&
        Number.isFinite(m.value)
      ) {
        minLatency = Math.min(minLatency, m.value);
      }
      if (isDownloadItem(m)) {
        const mbps = extractAvgSpeedMbps(m);
        if (mbps !== null) maxDownload = Math.max(maxDownload, mbps);
        const peak = extractPeakSpeedMbps(m);
        if (peak !== null) peakDownload = Math.max(peakDownload, peak);
      } else if (isUploadItem(m)) {
        const mbps = extractAvgSpeedMbps(m);
        if (mbps !== null) maxUpload = Math.max(maxUpload, mbps);
        const peak = extractPeakSpeedMbps(m);
        if (peak !== null) peakUpload = Math.max(peakUpload, peak);
      }
      if (
        serviceItem &&
        (m.status === "success" || m.status === "partial")
      ) {
        unlockCount++;
      }
      if (
        !exitNetwork &&
        m.network &&
        (m.item_id.includes("exit") || m.kind === "topology")
      ) {
        exitNetwork = m.network as N;
      }
    }

    return {
      idx,
      nodeId: nid,
      name: result.node_names?.[nid] || nid,
      protocol: result.node_protocols?.[nid] || "",
      entrances: result.node_entrances?.[nid] || [],
      exitNetwork,
      measurements: mMap,
      queued,
      inProgress,
      healthy: !queued && !inProgress && healthy,
      hasFailure,
      minLatency,
      maxDownload,
      maxUpload,
      peakDownload,
      peakUpload,
      unlockCount,
      serviceTotal,
    };
  });
}

export function computeReportKpis<
  M extends ReportMeasurementLike,
  N extends ReportNetworkLike,
>(rows: readonly NormalizedReportRow<M, N>[], isActive: boolean): ReportKpis {
  const total = rows.length;
  let evaluated = 0;
  let healthy = 0;
  let issues = 0;
  let lowestLatency = Infinity;
  let hasDownload = false;
  let hasUpload = false;
  let hasDownloadPeak = false;
  let hasUploadPeak = false;
  let peakMbps = 0;
  let peakUploadMbps = 0;
  let peakDownloadBurstMbps = 0;
  let peakUploadBurstMbps = 0;
  let totalUnlocks = 0;
  let unlockedNodes = 0;
  let hasServiceItems = false;

  for (const row of rows) {
    lowestLatency = Math.min(lowestLatency, row.minLatency);
    for (const m of row.measurements.values()) {
      if (isDownloadItem(m)) {
        hasDownload ||= extractAvgSpeedMbps(m) !== null;
        hasDownloadPeak ||= extractPeakSpeedMbps(m) !== null;
      } else if (isUploadItem(m)) {
        hasUpload ||= extractAvgSpeedMbps(m) !== null;
        hasUploadPeak ||= extractPeakSpeedMbps(m) !== null;
      }
    }
    peakMbps = Math.max(peakMbps, row.maxDownload);
    peakUploadMbps = Math.max(peakUploadMbps, row.maxUpload);
    peakDownloadBurstMbps = Math.max(
      peakDownloadBurstMbps,
      row.peakDownload
    );
    peakUploadBurstMbps = Math.max(
      peakUploadBurstMbps,
      row.peakUpload
    );
    if (row.serviceTotal > 0) hasServiceItems = true;
    if (row.unlockCount > 0) {
      totalUnlocks += row.unlockCount;
      unlockedNodes++;
      hasServiceItems = true;
    }

    if (isActive) {
      if (row.queued) continue;
      if (row.inProgress && !row.hasFailure) continue;
      evaluated++;
      if (row.healthy) healthy++;
      else issues++;
    } else {
      evaluated++;
      if (row.healthy) healthy++;
      else issues++;
    }
  }

  const fastestMs = Number.isFinite(lowestLatency)
    ? Math.round(lowestLatency)
    : null;
  const rate = evaluated > 0 ? Math.round((healthy / evaluated) * 100) : null;

  return {
    total,
    evaluated,
    healthy,
    issues,
    rate,
    fastestMs,
    hasDownload,
    hasUpload,
    hasDownloadPeak,
    hasUploadPeak,
    peakMbps,
    peakUploadMbps,
    peakDownloadBurstMbps,
    peakUploadBurstMbps,
    totalUnlocks,
    unlockedNodes,
    hasServiceItems,
  };
}

function itemSortRank(m: ReportMeasurementLike | undefined): {
  missing: boolean;
  num: number;
  text: string;
} {
  if (!m) return { missing: true, num: 0, text: "" };
  const mbps = measurementToMbps(m);
  if (mbps !== null) {
    return { missing: false, num: mbps, text: "" };
  }
  if (m.has_value && m.status === "success" && Number.isFinite(m.value)) {
    return { missing: false, num: m.value, text: "" };
  }
  if (isServiceItem(m)) {
    const score =
      m.status === "success"
        ? 3
        : m.status === "partial"
          ? 2
          : m.status === "restricted"
            ? 1
            : 0;
    return { missing: false, num: score, text: m.status };
  }
  if (m.network) {
    const label = m.network.region || m.network.country || m.network.ip || "";
    return { missing: !label, num: 0, text: label };
  }
  const statusScore =
    m.status === "success"
      ? 3
      : m.status === "partial"
        ? 2
        : m.status === "restricted"
          ? 1
          : -1;
  return { missing: statusScore < 0, num: statusScore, text: m.status };
}

export function defaultSortDirForColumn(sortCol: string): ReportSortDir {
  if (
    sortCol === "download" ||
    sortCol === "download_peak" ||
    sortCol === "upload" ||
    sortCol === "upload_peak" ||
    sortCol === "unlocks" ||
    sortCol.startsWith("item_peak:")
  ) {
    return "desc";
  }
  if (sortCol.startsWith("item:")) {
    const id = sortCol.slice(5);
    if (
      id.includes("download") ||
      id.includes("upload") ||
      id.startsWith("service.")
    ) {
      return "desc";
    }
    return "asc";
  }
  return "asc";
}

export function filterAndSortReportRows<
  M extends ReportMeasurementLike,
  N extends ReportNetworkLike,
>(
  rows: readonly NormalizedReportRow<M, N>[],
  opts: {
    search?: string;
    rowFilter?: ReportRowFilter;
    sortCol?: string;
    sortDir?: ReportSortDir;
  }
): NormalizedReportRow<M, N>[] {
  const q = (opts.search || "").trim().toLowerCase();
  const rowFilter = opts.rowFilter || "all";
  const sortCol = opts.sortCol || "original";
  const dir = opts.sortDir || defaultSortDirForColumn(sortCol);
  const mult = dir === "asc" ? 1 : -1;

  const list = rows.filter((r) => {
    if (rowFilter === "healthy" && !r.healthy) return false;
    if (rowFilter === "issues") {
      if (r.queued || (r.inProgress && !r.hasFailure) || r.healthy) return false;
    }
    if (!q) return true;
    return (
      r.name.toLowerCase().includes(q) ||
      r.protocol.toLowerCase().includes(q)
    );
  });

  if (sortCol === "latency") {
    list.sort((a, b) => {
      const aFin = Number.isFinite(a.minLatency);
      const bFin = Number.isFinite(b.minLatency);
      if (aFin !== bFin) return aFin ? -1 : 1;
      if (!aFin && !bFin) return a.idx - b.idx;
      return (a.minLatency - b.minLatency) * mult;
    });
  } else if (sortCol === "download") {
    list.sort((a, b) => (a.maxDownload - b.maxDownload) * mult);
  } else if (sortCol === "download_peak") {
    list.sort((a, b) => {
      const diff = (a.peakDownload - b.peakDownload) * mult;
      return diff !== 0 ? diff : a.idx - b.idx;
    });
  } else if (sortCol === "upload") {
    list.sort((a, b) => (a.maxUpload - b.maxUpload) * mult);
  } else if (sortCol === "upload_peak") {
    list.sort((a, b) => {
      const diff = (a.peakUpload - b.peakUpload) * mult;
      return diff !== 0 ? diff : a.idx - b.idx;
    });
  } else if (sortCol === "unlocks") {
    list.sort((a, b) => (a.unlockCount - b.unlockCount) * mult);
  } else if (sortCol === "name") {
    list.sort((a, b) => a.name.localeCompare(b.name) * mult);
  } else if (sortCol === "protocol") {
    list.sort((a, b) => a.protocol.localeCompare(b.protocol) * mult);
  } else if (sortCol.startsWith("item_peak:")) {
    const itemId = sortCol.slice(10);
    list.sort((a, b) => {
      const pa = extractPeakSpeedMbps(a.measurements.get(itemId));
      const pb = extractPeakSpeedMbps(b.measurements.get(itemId));
      const aMissing = pa === null;
      const bMissing = pb === null;
      if (aMissing !== bMissing) return aMissing ? 1 : -1;
      if (!aMissing && !bMissing && pa !== pb) return (pa - pb) * mult;
      return a.idx - b.idx;
    });
  } else if (sortCol.startsWith("item:")) {
    const itemId = sortCol.slice(5);
    list.sort((a, b) => {
      const ra = itemSortRank(a.measurements.get(itemId));
      const rb = itemSortRank(b.measurements.get(itemId));
      if (ra.missing !== rb.missing) return ra.missing ? 1 : -1;
      if (ra.num !== rb.num) return (ra.num - rb.num) * mult;
      if (ra.text !== rb.text) return ra.text.localeCompare(rb.text) * mult;
      return a.idx - b.idx;
    });
  }
  return list;
}

let regionDisplayZh: Intl.DisplayNames | null | undefined;
let regionDisplayEn: Intl.DisplayNames | null | undefined;

function localizeIsoRegion(code: string, lang: string): string {
  const trimmed = code.trim().toUpperCase();
  if (!/^[A-Z]{2}$/.test(trimmed)) return code;
  const iso = trimmed === "UK" ? "GB" : trimmed;
  try {
    if (lang === "en") {
      if (regionDisplayEn === undefined) {
        regionDisplayEn =
          typeof Intl !== "undefined" && typeof Intl.DisplayNames === "function"
            ? new Intl.DisplayNames(["en"], { type: "region" })
            : null;
      }
      return regionDisplayEn?.of(iso) || trimmed;
    }
    if (regionDisplayZh === undefined) {
      regionDisplayZh =
        typeof Intl !== "undefined" && typeof Intl.DisplayNames === "function"
          ? new Intl.DisplayNames(["zh-Hans"], { type: "region" })
          : null;
    }
    return regionDisplayZh?.of(iso) || trimmed;
  } catch {
    return trimmed;
  }
}

export function formatNetworkSummary(
  net: ReportNetworkLike | null | undefined,
  lang: "zh" | "en" | string = "zh",
  fallback = "—"
): {
  label: string;
  flag: string;
  region: string;
  asn: number | null;
  organization: string;
  ip: string;
} {
  if (!net) {
    return {
      label: fallback,
      flag: "",
      region: "",
      asn: null,
      organization: "",
      ip: "",
    };
  }
  const flag = (net.flag || "").trim();
  const rawRegion = (
    lang === "en"
      ? net.region_en || net.region || net.country || ""
      : net.region || net.country || ""
  ).trim();
  const region = /^[A-Za-z]{2}$/.test(rawRegion)
    ? localizeIsoRegion(rawRegion, lang)
    : rawRegion;
  const asn = typeof net.asn === "number" && net.asn > 0 ? net.asn : null;
  const organization = (net.organization || "").trim();
  const ip = (net.ip || "").trim();
  const parts = [flag, region, asn ? `AS${asn}` : "", organization].filter(Boolean);
  const label = parts.join(" ").trim() || net.label || ip || fallback;
  return { label, flag, region, asn, organization, ip };
}

/**
 * buildTopologyFlow aggregates normalized rows into Entry -> Exit flow groups,
 * merging identical exit networks under the same entry while preserving clickable
 * node references and healthy ratio statistics.
 */
export function buildTopologyFlow<
  M extends ReportMeasurementLike,
  N extends ReportNetworkLike,
>(
  rows: readonly NormalizedReportRow<M, N>[],
  opts: {
    lang?: "zh" | "en" | string;
    directEntryLabel?: string;
    unknownExitLabel?: string;
  } = {}
): TopologyFlowSummary {
  const lang = opts.lang || "zh";
  const directEntryLabel = opts.directEntryLabel || "直连 / 未解析入口";
  const unknownExitLabel = opts.unknownExitLabel || "未解析出口";

  const entryMap = new Map<
    string,
    {
      entry: Omit<TopologyEntryGroup, "exits">;
      exitMap: Map<string, TopologyExitGroup>;
    }
  >();
  const uniqueExitKeys = new Set<string>();
  let totalFlowNodes = 0;

  for (const row of rows) {
    const entryNet = row.entrances[0] || null;
    const exitNet = row.exitNetwork || null;
    if (!entryNet && !exitNet) continue;

    totalFlowNodes++;

    const entryInfo = formatNetworkSummary(entryNet, lang, directEntryLabel);
    const entryKey = entryNet
      ? `${entryInfo.flag}|${entryInfo.region}|${entryInfo.asn ?? ""}|${entryInfo.organization}|${entryInfo.label}`
      : "__direct__";

    let bucket = entryMap.get(entryKey);
    if (!bucket) {
      bucket = {
        entry: {
          key: entryKey,
          label: entryInfo.label,
          flag: entryInfo.flag,
          region: entryInfo.region,
          asn: entryInfo.asn,
          organization: entryInfo.organization,
          ip: entryInfo.ip,
          isDirectFallback: !entryNet,
          totalNodes: 0,
          healthyCount: 0,
        },
        exitMap: new Map<string, TopologyExitGroup>(),
      };
      entryMap.set(entryKey, bucket);
    }

    bucket.entry.totalNodes++;
    if (row.healthy) bucket.entry.healthyCount++;

    const exitInfo = formatNetworkSummary(exitNet, lang, unknownExitLabel);
    const exitKey = exitNet
      ? `${exitInfo.flag}|${exitInfo.region}|${exitInfo.asn ?? ""}|${exitInfo.organization}|${exitInfo.label}`
      : "__unknown_exit__";

    uniqueExitKeys.add(exitKey);

    let exitGroup = bucket.exitMap.get(exitKey);
    if (!exitGroup) {
      exitGroup = {
        key: exitKey,
        label: exitInfo.label,
        flag: exitInfo.flag,
        region: exitInfo.region,
        asn: exitInfo.asn,
        organization: exitInfo.organization,
        ip: exitInfo.ip,
        nodes: [],
        healthyCount: 0,
        share: 0,
      };
      bucket.exitMap.set(exitKey, exitGroup);
    }

    exitGroup.nodes.push({
      nodeId: row.nodeId,
      name: row.name,
      protocol: row.protocol,
      healthy: row.healthy,
      queued: row.queued,
      inProgress: row.inProgress,
      hasFailure: row.hasFailure,
      minLatency: row.minLatency,
      maxDownload: row.maxDownload,
    });
    if (row.healthy) exitGroup.healthyCount++;
  }

  const entries: TopologyEntryGroup[] = Array.from(entryMap.values())
    .map(({ entry, exitMap }) => {
      const exits = Array.from(exitMap.values())
        .map((ex) => ({
          ...ex,
          share:
            entry.totalNodes > 0 ? ex.nodes.length / entry.totalNodes : 0,
        }))
        .sort((a, b) => b.nodes.length - a.nodes.length);
      return { ...entry, exits };
    })
    .sort((a, b) => {
      if (a.isDirectFallback !== b.isDirectFallback) {
        return a.isDirectFallback ? 1 : -1;
      }
      return b.totalNodes - a.totalNodes;
    });

  return {
    entries,
    entryCount: entries.length,
    exitCount: uniqueExitKeys.size,
    nodeCount: totalFlowNodes,
  };
}

export function findNodeBandwidthMeasurements<M extends ReportMeasurementLike>(
  measurements: Map<string, M>
): { download: M | null; upload: M | null } {
  let download: M | null = null;
  let upload: M | null = null;
  for (const m of measurements.values()) {
    if (!download && isDownloadItem(m)) download = m;
    if (!upload && isUploadItem(m)) upload = m;
    if (download && upload) break;
  }
  return { download, upload };
}
