import { it } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import {
  hopNetwork, hopRTT, diagnosticReviewLink, diagnosticBlock, diagnosticItems, changedHops, groupHops, diagnosticExport, diagnosticBackends, diagnosticVersions, diagnosticBudget,
  sameConditions, routeSummary, resolveDiagnosticMode, filterDiagnosticHops, buildRouteDiff, parseDiagnosticEntries, formatDiagnosticSummaryCopy, MAX_DIAGNOSTIC_ENTRIES,
  type Offer, type Segment,
} from "./diagnostics.ts";
import { buildTaskComparison, filterAndSortTaskCompareRows } from "./taskCompare.ts";
import { nodeHealth } from "./reportMetrics.ts";
import { buildCSV, buildTextSummary } from "./format.ts";
import type { TaskResult } from "../types/api.ts";

const offer: Offer = { version: "v1", entry: true, exit: false, exit_reason: "no_probe",
  max_nodes: 2, family: 4, protocol: "icmp", rounds: 10, timeout_seconds: 20, hops: 24 };
const backend = { id: "a", state: "online", diagnostics: offer };

it("requires every selected backend and an explicit transfer direction", () => {
  assert.equal(diagnosticBlock("", [], []), "");
  assert.equal(diagnosticBlock("mtr_entry", [backend], [], 2), "");
  assert.match(diagnosticBlock("mtr_both", [backend], []), /未绑定/);
  assert.match(diagnosticBlock("trace_exit", [backend], []), /未绑定/);
  assert.match(diagnosticBlock("trace_entry", [backend], [], 3), /上限/);
  assert.ok(diagnosticBlock("stability", [backend, {id:"legacy"}], []));
  assert.ok(diagnosticBlock("loaded", [backend], ["latency.tcp"]));
  assert.deepEqual(diagnosticItems("loaded", ["bandwidth.download"]), ["latency.tcp", "bandwidth.download"]);
  assert.deepEqual(diagnosticItems("stability", ["bandwidth.download"]), ["latency.tcp"]);
  assert.deepEqual(diagnosticItems("mtr_entry", ["bandwidth.download"]), ["diagnostics.route"]);
  assert.deepEqual(diagnosticItems("http_timing", []), ["connectivity.http"]);
});

it("links retained diagnostic tasks to their owner's report for confirmation", () => {
  const task = { task_id: "q/1", actor_id: "alice", diagnostic_mode: "stability" as const };
  assert.equal(diagnosticReviewLink(task, "alice"), "#task/q%2F1?review=diagnostic");
  assert.equal(diagnosticReviewLink({ ...task, diagnostic_mode: "mtr_both" }, "alice"), "#task/q%2F1?review=diagnostic");
  assert.equal(diagnosticReviewLink(task, "bob"), "");
  assert.equal(diagnosticReviewLink({ ...task, ephemeral: true }, "alice"), "");
  assert.equal(diagnosticReviewLink({ ...task, diagnostic_mode: undefined }, "alice"), "");
});

const route: Segment = {
  side: "entry", family: 4, protocol: "icmp", origin: "backend", target: "internalTarget",
  address: "192.0.2.1", condition: "revisionHash", rounds: 10, requested_rounds: 10,
  started_unix: 100, state: "reached", hops: [
    {hop: 1, sent: 10, received: 0, loss_pct: 100},
    {hop: 2, sent: 10, received: 8, loss_pct: 20, responders:["H1"]},
    {hop: 2, sent: 10, received: 8, loss_pct: 20, responders:["H2"]},
  ],
};
function result(segment: Segment): TaskResult {
  return {
    task_id: "q", state: "completed", actor_id: "u", created_at: "",
    node_order: ["n"], node_names: {n:"Demo"}, backends: ["a"],
    selected_items: ["diagnostics.route"], measurements: [{
      item_id:"diagnostics.route", node_id:"n", backend_id:"a", kind:"topology",
      value:0, has_value:false, unit:"text", status:"success",
      diagnostic: { mode:"mtr_both", segments:[segment] },
    }],
  } as TaskResult;
}
it("preserves parallel replies and rejects unverified conditions", () => {
  assert.equal(groupHops(route).get(2)?.length, 2);
  assert.ok(sameConditions(route, route, "a", "a"));
  for (const difference of [{condition:""}, {target:"other"}, {origin:"probe"}, {port:443}, {family:6}, {protocol:"tcp"}]) {
    assert.equal(sameConditions(route, {...route, ...difference}, "a", "a"), false);
  }
  assert.equal(sameConditions(route, route, "a", "b"), false);
  const changed = {...route, hops: route.hops!.slice(0,2)};
  assert.deepEqual(changedHops(route,changed), [2]);
  const report = buildTaskComparison(result(route), result(changed));
  assert.equal(filterAndSortTaskCompareRows(report.rows,{onlyDiff:true}).length,1);
  assert.equal(report.rows[0].lossDelta, null);
  const mismatch = buildTaskComparison(result(route), result({...changed, condition:"other"}));
  assert.equal(mismatch.summary.incomparableCount, 1);
  assert.equal(mismatch.summary.changedCount, 0);
  assert.deepEqual(filterAndSortTaskCompareRows(mismatch.rows, {onlyDiff:true}), []);
});
it("marks missing segments and never exports addresses or conditions", () => {
  const r = result(route);
  assert.match(routeSummary(r.measurements[0].diagnostic!), /未收到该段结果/);
  const shared = buildTextSummary(r) + buildCSV(r);
  assert.doesNotMatch(shared, /192\.0|internalTarget|revisionHash|H1/);
  assert.match(shared, /终点已响应/);
  assert.match(shared, /IPv4 ICMP/);
  const destination = route.hops![1];
  const segments = [{ ...route, destination }];
  assert.match(diagnosticExport({ mode:"mtr_entry", segments }), /20%/);
  assert.doesNotMatch(diagnosticExport({ mode:"trace_entry", segments }), /20%/);
  const idle = {count:3, median_ms:30, failed:0, variation_ms:7.5};
  assert.match(diagnosticExport({ mode:"stability", idle }), /7[.]5 ms/);
  assert.match(diagnosticExport({ mode:"loaded", idle, load:{...idle, median_ms:90}, delta_ms:60 }), /[+]60 ms/);
  assert.match(diagnosticExport({ mode:"loaded", idle, delta_ms:60 }), /窗口不足/);
  assert.match(diagnosticExport({ mode:"http_timing", phases_ms:{ttfb:171} }), /171 ms/);
});

it("drops unreadable Telegram overrides at startup and on a later host change", () => {
  const styles = new Map<string, string>();
  const root = {
    dataset: { mini: "true" } as Record<string, string | undefined>,
    classList: { toggle() {} },
    style: {
      setProperty: (k: string, v: string) => styles.set(k, v),
      removeProperty: (k: string) => styles.delete(k),
    },
  };
  const meta = { content: "" };
  const tg = {
    colorScheme: "light",
    themeParams: {
      bg_color: "#fff",
      text_color: "#111",
      hint_color: "#eee",
      button_color: "#fefefe",
    },
  };
  const win = { Telegram: { WebApp: tg } } as {
    Telegram: unknown;
    __applyTelegramTheme?: (b: boolean) => unknown;
  };
  const src = readFileSync(
    new URL("../../public/assets/theme-boot.js", import.meta.url),
    "utf8"
  );
  runInNewContext(src, {
    window: win,
    document: { documentElement: root, querySelector: () => meta },
    navigator: { language: "zh" },
  });
  assert.equal(root.dataset.tgTheme, "1");
  // An unreadable hint is darkened until it passes, but stays apart from ink.
  const luminance = (hex: string) => {
    const [r, g, b] = [1, 3, 5].map((i) => {
      const v = parseInt(hex.slice(i, i + 2), 16) / 255;
      return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  };
  const mutedLum = luminance(styles.get("--muted")!);
  assert.ok((luminance(styles.get("--surface-3")!) + 0.05) / (mutedLum + 0.05) >= 4.5);
  assert.ok((mutedLum + 0.05) / (luminance("#111111") + 0.05) >= 2);
  assert.equal(styles.get("--brand"), "#2563eb");
  assert.equal(styles.get("--brand-ink"), "#1d4ed8");
  assert.equal(styles.get("--brand-on"), "#ffffff");
  for (const derivedKey of [
    "--surface-2",
    "--surface-3",
    "--line",
    "--line-strong",
    "--brand-soft",
    "--brand-line",
    "--ring",
    "--ink-2",
  ]) {
    assert.ok(styles.get(derivedKey), `expected derived token ${derivedKey}`);
  }
  assert.notEqual(styles.get("--ink-2"), styles.get("--ink"));
  assert.notEqual(styles.get("--surface-2"), styles.get("--surface"));
  assert.notEqual(styles.get("--surface-3"), styles.get("--surface-2"));
  assert.equal(meta.content, "#fff");

  // Dark host theme derives dark neutral surfaces and falls back brand safely
  root.dataset.theme = "dark";
  tg.colorScheme = "dark";
  tg.themeParams = {
    bg_color: "#111827",
    text_color: "#f1f5f9",
    hint_color: "#94a3b8",
    button_color: "#4f46e5",
  };
  assert.ok(win.__applyTelegramTheme!(true));
  assert.equal(root.dataset.tgTheme, "1");
  assert.equal(styles.get("--brand"), "#38bdf8");
  assert.equal(styles.get("--brand-on"), "#06131f");
  assert.ok(styles.get("--surface-2"));
  assert.ok(styles.get("--ring"));

  // Low-contrast host update cleanly rolls back all Telegram CSS overrides
  root.dataset.theme = "light";
  tg.colorScheme = "light";
  tg.themeParams = {
    bg_color: "#fff",
    text_color: "#fff",
    hint_color: "#eee",
    button_color: "#fefefe",
  };
  assert.equal(win.__applyTelegramTheme!(true), null);
  assert.equal(root.dataset.tgTheme, undefined);
  assert.equal(styles.size, 0);
});

it("separates partial route observations from destination non-response and app availability", () => {
  const m = result(route).measurements[0];
  assert.equal(nodeHealth([m]).healthy, false);
  const observation = { ...m, diagnostic: { mode:"mtr_entry" as const, segments:[route] } };
  assert.equal(nodeHealth([observation]).healthy, true);
  assert.equal(nodeHealth([{...observation, status:"partial"}]).healthy, false);
  for (const [overrides, expected] of [[{state:"probe_unavailable"},false],[{rounds:3},false],[{state:"no_destination_reply"},true]] as const) {
    assert.equal(nodeHealth([{...observation, diagnostic:{mode:"mtr_entry", segments:[{...route,...overrides}]}}]).healthy, expected);
  }
});

it("binds each displayed backend and checks required application probes before preview", () => {
  const hosts = diagnosticBackends(["a"], [backend], [{id:"latency.tcp",enabled:true},{id:"connectivity.http",enabled:false}]);
  assert.deepEqual(diagnosticVersions(hosts), {a:"v1"});
  assert.ok(diagnosticBlock("http_timing", hosts, []));
  assert.ok(diagnosticBlock("loaded", hosts, ["bandwidth.download"]));
  assert.equal(diagnosticBlock("stability", hosts, []), "");
  assert.ok(diagnosticBlock("stability", diagnosticBackends(["a"], [backend], undefined,
    {a:{"latency.tcp":"unavailable"}}), []));
  assert.ok(diagnosticBlock("mtr_entry", [{...backend, diagnostics:{...offer, version:undefined}}], []));
  assert.deepEqual(diagnosticBudget({...offer, defaults:{latency_samples:10, timeout_seconds:90, single_timeout_seconds:5,
    download_seconds:6, upload_seconds:10}}, {latency_samples:3, single_timeout_seconds:2,download_seconds:14}),
    {samples:3, single:2, timeout:90, download:14, upload:10});
});

it("shows distribution changes even with identical average and response counts", () => {
  const base = {hop:1,sent:10,received:10,avg_ms:30,best_ms:30,worst_ms:30,last_ms:30,stddev_ms:0,loss_pct:0};
  const before = {...route,hops:[base]};
  for (const change of [{best_ms:20},{worst_ms:40},{last_ms:40},{stddev_ms:10},{loss_pct:3}]) {
    const after = {...route,hops:[{...base,...change}]};
    assert.deepEqual(changedHops(before,after),[1]);
    const comparison = buildTaskComparison(result(before),result(after));
    assert.equal(filterAndSortTaskCompareRows(comparison.rows,{onlyDiff:true}).length,1);
  }
});

it("exports idle data even after a cancelled transfer, and the HTTP reuse reason", () => {
  const r = result(route);
  const idle = {count:3,median_ms:30,p95_ms:42,failed:0,timeouts:0};
  const m = r.measurements[0];
  r.selected_items = ["latency.tcp","bandwidth.download","connectivity.http"];
  r.measurements = [
    {...m,item_id:"latency.tcp",diagnostic:{mode:"loaded",idle}},
    {...m,item_id:"bandwidth.download",status:"failed",diagnostic:undefined},
    {...m,item_id:"connectivity.http",diagnostic:{mode:"http_timing",reused:true}},
  ];
  const csv = buildCSV(r);
  assert.match(csv,/30 ms/);
  assert.match(csv,/窗口不足/);
  assert.match(csv,/已复用连接/);
});

it("uses only public geography in exports and preserves the meaning of a single reply", () => {
  const hop = {hop: 3, sent: 1, received: 1, last_ms: 35, country: "JP", asn: 2497,
    detail: "hidden city", organization: "private org", responders: ["H1"]};
  assert.equal(hopRTT(hop), 35);
  assert.equal(hopRTT({...hop, received: 2}), undefined);
  assert.equal(hopRTT({...hop, received: 0, avg_ms: 0}), undefined);
  assert.equal(hopNetwork({...hop, local_network: true}).name, "私有网络");
  assert.equal(hopNetwork({...hop, received: 0}).name, "未响应");
  assert.equal(hopNetwork({...hop, country: "private.example"}).country, undefined);
  assert.equal(hopNetwork({...hop, responders: ["H1", "H2"]}).asn, undefined);
  const segment = {...route, hops: [hop], destination: hop};
  const summary = diagnosticExport({mode: "trace_entry", segments: [segment]});
  assert.match(summary, /日本.*AS2497.*35 ms/);
  assert.doesNotMatch(summary, /hidden|private|H1|平均|%/);
  assert.deepEqual(changedHops(segment, {...route, hops: [{...hop, asn: 2914}]}), [3]);
  assert.deepEqual(changedHops(segment, {...route, hops: [{...hop, responders: ["H2"]}]}), []);
});

it("resolves diagnostic mode from status first and falls back to measurements", () => {
  assert.equal(resolveDiagnosticMode({ diagnostic_mode: "mtr_both" }, null), "mtr_both");
  assert.equal(resolveDiagnosticMode({ diagnostic_mode: "" }, result(route)), "mtr_both");
  assert.equal(resolveDiagnosticMode(undefined, result(route)), "mtr_both");
  assert.equal(resolveDiagnosticMode({ diagnostic_mode: "unknown_mode" }, result(route)), "mtr_both");
  assert.equal(resolveDiagnosticMode({ diagnostic_mode: "unknown_mode" }, { measurements: [] }), "");
  assert.equal(resolveDiagnosticMode(null, null), "");
});

it("filters diagnostic hops by anomaly, no-reply, exact hop and privacy-safe search", () => {
  const seg: Segment = {
    ...route,
    destination: { hop: 4, sent: 10, received: 10, loss_pct: 0, avg_ms: 42, best_ms: 40, worst_ms: 45, stddev_ms: 1.5, country: "JP", asn: 2497, responders: ["H4"] },
    hops: [
      { hop: 20, sent: 10, received: 10, loss_pct: 0, avg_ms: 88, stddev_ms: 35, country: "US", asn: 13335, responders: ["H20"] },
      { hop: 1, sent: 10, received: 0, loss_pct: 100, avg_ms: 0 },
      { hop: 2, sent: 10, received: 8, loss_pct: 20, avg_ms: 18, country: "SG", asn: 174, detail: "secret-city", organization: "SecretISP", responders: ["H1"] },
      { hop: 2, sent: 10, received: 10, loss_pct: 0, avg_ms: 19, local_network: true, detail: "lan-detail", organization: "LAN", responders: ["H2"] },
      { hop: 4, sent: 10, received: 10, loss_pct: 0, avg_ms: 42, best_ms: 40, worst_ms: 45, stddev_ms: 1.5, country: "JP", asn: 2497, detail: "Tokyo", organization: "IIJ", responders: ["H4"] },
    ],
  };

  const all = filterDiagnosticHops(seg);
  assert.deepEqual(all.map(e => e.hopNumber), [1, 2, 2, 4, 20]);
  assert.equal(all[0].noReply, true);
  assert.equal(all[0].rttMs, undefined);
  assert.equal(all[1].siblingCount, 2);
  assert.equal(all[3].isDestination, true);
  assert.equal(all[3].anomalous, false);
  assert.equal(all[4].anomalous, true); // high jitter stddev >= 30

  assert.deepEqual(filterDiagnosticHops(seg, { mode: "no_reply" }).map(e => e.hopNumber), [1]);
  assert.deepEqual(filterDiagnosticHops(seg, { mode: "anomalous" }).map(e => e.hopNumber), [1, 2, 20]);

  // Exact hop search with # must not match hop 20
  assert.deepEqual(filterDiagnosticHops(seg, { query: "#2" }).map(e => e.hopNumber), [2, 2]);
  assert.deepEqual(filterDiagnosticHops(seg, { query: "AS2497" }).map(e => e.hopNumber), [4]);
  assert.deepEqual(filterDiagnosticHops(seg, { query: "jp" }).map(e => e.hopNumber), [4]);

  // Privacy guard: private detail/organization must not match when privateView is false
  assert.deepEqual(filterDiagnosticHops(seg, { query: "SecretISP" }), []);
  assert.deepEqual(filterDiagnosticHops(seg, { query: "secret-city" }), []);
  assert.deepEqual(filterDiagnosticHops(seg, { query: "SecretISP", privateView: true }).map(e => e.hopNumber), [2]);
  // Local network hops never expose or match private detail/organization
  assert.deepEqual(filterDiagnosticHops(seg, { query: "lan-detail", privateView: true }), []);
});

it("builds full-width route diff and refuses mismatched or missing segments", () => {
  const missing = buildRouteDiff(route, undefined, "a", "a");
  assert.equal(missing.comparable, false);
  assert.equal(missing.reason, "missing_segment");
  assert.deepEqual(missing.rows, []);

  const mismatch = buildRouteDiff(
    route,
    { ...route, protocol: "tcp", port: 443, family: 6 },
    "a",
    "b"
  );
  assert.equal(mismatch.comparable, false);
  assert.equal(mismatch.reason, "condition_mismatch");
  assert.ok(mismatch.mismatchReasons.includes("backend"));
  assert.ok(mismatch.mismatchReasons.includes("protocol"));
  assert.ok(mismatch.mismatchReasons.includes("port"));
  assert.ok(mismatch.mismatchReasons.includes("family"));
  assert.deepEqual(mismatch.rows, []);

  const leftSeg: Segment = {
    ...route,
    destination: { hop: 3, sent: 10, received: 10, loss_pct: 0, avg_ms: 30, country: "JP", asn: 2497, responders: ["H3"] },
    hops: [
      { hop: 1, sent: 10, received: 0, loss_pct: 100 },
      { hop: 2, sent: 10, received: 10, loss_pct: 0, avg_ms: 15, best_ms: 14, worst_ms: 16, country: "SG", asn: 174, responders: ["H2"] },
      { hop: 3, sent: 10, received: 10, loss_pct: 0, avg_ms: 30, best_ms: 28, worst_ms: 34, country: "JP", asn: 2497, responders: ["H3"] },
    ],
  };
  const rightSeg: Segment = {
    ...route,
    state: "no_destination_reply",
    destination: { hop: 4, sent: 10, received: 0, loss_pct: 100 },
    hops: [
      { hop: 1, sent: 10, received: 0, loss_pct: 100 },
      { hop: 2, sent: 10, received: 8, loss_pct: 20, avg_ms: 22.5, best_ms: 20, worst_ms: 30, country: "HK", asn: 2914, responders: ["H2"] },
      { hop: 4, sent: 10, received: 0, loss_pct: 100 },
    ],
  };

  const diff = buildRouteDiff(leftSeg, rightSeg, "a", "a");
  assert.equal(diff.comparable, true);
  assert.equal(diff.totalHops, 4);
  assert.equal(diff.unchangedCount, 1);
  assert.equal(diff.modifiedCount, 1);
  assert.equal(diff.removedCount, 1);
  assert.equal(diff.addedCount, 1);
  assert.equal(diff.changedCount, 3);
  assert.equal(diff.peakRttMs, 34);

  const [hop1, hop2, hop3, hop4] = diff.rows;
  assert.equal(hop1.status, "unchanged");
  assert.equal(hop1.leftRttMs, undefined);
  assert.equal(hop1.rttDeltaMs, undefined);

  assert.equal(hop2.status, "changed");
  assert.equal(hop2.rttDeltaMs, 7.5);
  assert.equal(hop2.lossDeltaPct, 20);
  assert.equal(hop2.asnChanged, true);
  assert.equal(hop2.regionChanged, true);
  assert.equal(hop2.rttChanged, true);
  assert.equal(hop2.lossChanged, true);

  assert.equal(hop3.status, "removed");
  assert.equal(hop3.changed, true);
  assert.equal(hop4.status, "added");
  assert.equal(hop4.changed, true);

  assert.equal(diff.destination?.stateChanged, true);
  assert.equal(diff.destination?.leftRttMs, 30);
  assert.equal(diff.destination?.rightRttMs, undefined);
  assert.equal(diff.destination?.rttDeltaMs, undefined);

  // Distribution-only RTT changes with identical avg_ms (rttDeltaMs === 0) must set rttChanged
  const baseHop = {
    hop: 1, sent: 10, received: 10, loss_pct: 0,
    avg_ms: 30, best_ms: 30, worst_ms: 30, last_ms: 30, stddev_ms: 0,
    country: "JP", asn: 2497, responders: ["H1"],
  };
  for (const rttChange of [{ best_ms: 20 }, { worst_ms: 45 }, { last_ms: 38 }, { stddev_ms: 12 }]) {
    const d = buildRouteDiff(
      { ...route, hops: [baseHop] },
      { ...route, hops: [{ ...baseHop, ...rttChange }] },
      "a",
      "a"
    );
    assert.equal(d.rows[0].status, "changed");
    assert.equal(d.rows[0].changed, true);
    assert.equal(d.rows[0].rttDeltaMs, 0);
    assert.equal(d.rows[0].rttChanged, true);
    assert.equal(d.rows[0].lossChanged, false);
    assert.equal(d.rows[0].asnChanged, false);
    assert.equal(d.rows[0].regionChanged, false);
    assert.equal(d.rows[0].responderCountChanged, false);
  }

  // Sent/received count changes with identical loss_pct (lossDeltaPct === 0) must set lossChanged
  const countDiff = buildRouteDiff(
    { ...route, hops: [{ ...baseHop, sent: 10, received: 8, loss_pct: 20 }] },
    { ...route, hops: [{ ...baseHop, sent: 5, received: 4, loss_pct: 20 }] },
    "a",
    "a"
  );
  assert.equal(countDiff.rows[0].status, "changed");
  assert.equal(countDiff.rows[0].changed, true);
  assert.equal(countDiff.rows[0].lossDeltaPct, 0);
  assert.equal(countDiff.rows[0].lossChanged, true);
  assert.equal(countDiff.rows[0].rttChanged, false);
  assert.equal(countDiff.rows[0].asnChanged, false);
  assert.equal(countDiff.rows[0].regionChanged, false);
  assert.equal(countDiff.rows[0].responderCountChanged, false);

  // Single-hop responders length change without region/ASN change must set responderCountChanged
  const noGeoHop = {
    hop: 1, sent: 10, received: 10, loss_pct: 0,
    avg_ms: 30, best_ms: 30, worst_ms: 30, last_ms: 30, stddev_ms: 0,
    responders: ["H1"],
  };
  const respLenDiff = buildRouteDiff(
    { ...route, hops: [noGeoHop] },
    { ...route, hops: [{ ...noGeoHop, responders: ["H1", "H2"] }] },
    "a",
    "a"
  );
  assert.equal(respLenDiff.rows[0].status, "changed");
  assert.equal(respLenDiff.rows[0].changed, true);
  assert.equal(respLenDiff.rows[0].responderCountChanged, true);
  assert.equal(respLenDiff.rows[0].rttChanged, false);
  assert.equal(respLenDiff.rows[0].lossChanged, false);
  assert.equal(respLenDiff.rows[0].asnChanged, false);
  assert.equal(respLenDiff.rows[0].regionChanged, false);

  // Alias-only rename with same responder count remains unchanged
  const aliasOnly = buildRouteDiff(
    { ...route, hops: [noGeoHop] },
    { ...route, hops: [{ ...noGeoHop, responders: ["H9"] }] },
    "a",
    "a"
  );
  assert.equal(aliasOnly.rows[0].status, "unchanged");
  assert.equal(aliasOnly.rows[0].changed, false);
  assert.equal(aliasOnly.rows[0].responderCountChanged, false);

  // Parallel hop row count change (2 rows -> 1 row) sets responderCountChanged
  const parallelDiff = buildRouteDiff(
    route,
    { ...route, hops: route.hops!.slice(0, 2) },
    "a",
    "a"
  );
  const hop2Parallel = parallelDiff.rows.find(r => r.hop === 2)!;
  assert.equal(hop2Parallel.status, "changed");
  assert.equal(hop2Parallel.responderCountChanged, true);
});

it("parses, canonicalizes, deduplicates and validates diagnostic entry IPs with 256 cap", () => {
  const v4 = parseDiagnosticEntries(
    [
      "1.1.1.1, 8.8.8.8，1.1.1.1",
      "1.1.1.0/24",
      "2606:4700:4700::1111",
      "10.0.0.1",
      "127.0.0.1",
      "172.16.0.1",
      "192.168.1.1",
      "100.64.0.1",
      "169.254.1.1",
      "198.18.0.1",
      "224.0.0.1",
      "240.0.0.1",
      "0.0.0.0",
      "01.1.1.1",
      "1.1.1.1:443",
      "not-an-ip",
    ].join("\n"),
    4
  );
  assert.deepEqual(v4.valid, ["1.1.1.1", "8.8.8.8"]);
  assert.deepEqual(v4.duplicates, ["1.1.1.1"]);
  assert.equal(v4.duplicateCount, 1);
  assert.equal(v4.overLimit, false);
  assert.equal(v4.invalid.find(i => i.raw === "1.1.1.0/24")?.reason, "cidr");
  assert.equal(v4.invalid.find(i => i.raw === "2606:4700:4700::1111")?.reason, "wrong_family");
  for (const priv of ["10.0.0.1", "127.0.0.1", "172.16.0.1", "192.168.1.1", "100.64.0.1", "169.254.1.1", "198.18.0.1", "224.0.0.1", "240.0.0.1", "0.0.0.0"]) {
    assert.equal(v4.invalid.find(i => i.raw === priv)?.reason, "non_public", `expected ${priv} non_public`);
  }
  for (const bad of ["01.1.1.1", "1.1.1.1:443", "not-an-ip"]) {
    assert.equal(v4.invalid.find(i => i.raw === bad)?.reason, "invalid", `expected ${bad} invalid`);
  }

  const v6 = parseDiagnosticEntries(
    [
      "2606:4700:4700:0000:0000:0000:0000:1111",
      "2606:4700:4700::1111",
      "2001:4860:4860::8888",
      "2606:4700::/32",
      "1.1.1.1",
      "::ffff:1.1.1.1",
      "::1",
      "::",
      "fc00::1",
      "fe80::1",
      "ff02::1",
      "64:ff9b::1",
      "2002::1",
      "fe80::1%eth0",
      "[2606:4700::1111]",
      "1::2::3",
    ].join(" "),
    6
  );
  assert.deepEqual(v6.valid, ["2606:4700:4700::1111", "2001:4860:4860::8888"]);
  assert.deepEqual(v6.duplicates, ["2606:4700:4700::1111"]);
  assert.equal(v6.duplicateCount, 1);
  assert.equal(v6.invalid.find(i => i.raw === "2606:4700::/32")?.reason, "cidr");
  assert.equal(v6.invalid.find(i => i.raw === "1.1.1.1")?.reason, "wrong_family");
  assert.equal(v6.invalid.find(i => i.raw === "::ffff:1.1.1.1")?.reason, "wrong_family");
  for (const priv6 of ["::1", "::", "fc00::1", "fe80::1", "ff02::1", "64:ff9b::1", "2002::1"]) {
    assert.equal(v6.invalid.find(i => i.raw === priv6)?.reason, "non_public", `expected ${priv6} non_public`);
  }
  for (const bad6 of ["fe80::1%eth0", "[2606:4700::1111]", "1::2::3"]) {
    assert.equal(v6.invalid.find(i => i.raw === bad6)?.reason, "invalid", `expected ${bad6} invalid`);
  }

  // 256 cap boundary
  const exactly256 = Array.from({ length: MAX_DIAGNOSTIC_ENTRIES }, (_, i) => `1.1.${Math.floor(i / 250) + 1}.${(i % 250) + 1}`).join("\n");
  const ok256 = parseDiagnosticEntries(exactly256, 4);
  assert.equal(ok256.valid.length, 256);
  assert.equal(ok256.overLimit, false);
  assert.equal(ok256.overflowCount, 0);

  const over257 = parseDiagnosticEntries(`${exactly256}\n8.8.4.4`, 4);
  assert.equal(over257.valid.length, 257);
  assert.equal(over257.overLimit, true);
  assert.equal(over257.overflowCount, 1);
});

it("formats sanitized diagnostic summary copy without leaking addresses, aliases or private geo", () => {
  const seg: Segment = {
    ...route,
    address: "198.51.100.77",
    condition: "secretCondHash",
    origin: "probe-internal-id",
    target: "secret-target-alias",
    destination: {
      hop: 2, sent: 10, received: 10, loss_pct: 0, avg_ms: 28.4,
      country: "JP", asn: 2497, detail: "Tokyo Private", organization: "Secret Org", responders: ["H9"],
    },
    hops: [
      { hop: 1, sent: 10, received: 0, loss_pct: 100, avg_ms: 0 },
      {
        hop: 2, sent: 10, received: 10, loss_pct: 0, avg_ms: 28.4,
        country: "JP", asn: 2497, detail: "Tokyo Private", organization: "Secret Org", responders: ["H9"],
      },
    ],
  };

  const text = formatDiagnosticSummaryCopy(
    { mode: "mtr_entry", segments: [seg] },
    { nodeName: "Tokyo-01", backendName: "HK-Edge", includeHops: true }
  );
  assert.match(text, /Tokyo-01 · HK-Edge/);
  assert.match(text, /MTR · 入口线路/);
  assert.match(text, /AS2497/);
  assert.match(text, /28\.4 ms/);
  assert.match(text, /#1 · 未响应 · 0\/10 · 100%/);
  // Must NEVER draw 0 ms for unresponsive hop or leak private/internal fields
  assert.doesNotMatch(text, /0 ms|198\.51\.100\.77|secretCondHash|probe-internal-id|secret-target-alias|Tokyo Private|Secret Org|H9/);

  const appText = formatDiagnosticSummaryCopy([
    { mode: "http_timing", http_state: "complete", http_status: 200, phases_ms: { ttfb: 120, tls: 40 } },
  ]);
  assert.match(appText, /HTTP 分段耗时/);
  assert.match(appText, /120 ms/);

  assert.equal(formatDiagnosticSummaryCopy({ mode: "" }), "");
  assert.equal(formatDiagnosticSummaryCopy([]), "");
});
