import { it } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import {
  hopNetwork, hopRTT, diagnosticReviewLink, diagnosticBlock, diagnosticItems, changedHops, groupHops, diagnosticExport, diagnosticBackends, diagnosticVersions, diagnosticBudget,
  sameConditions, routeSummary, type Offer, type Segment,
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
  const styles = new Map<string,string>();
  const root = {dataset:{mini:"true"}, classList:{toggle(){}}, style:{
    setProperty:(k:string,v:string)=>styles.set(k,v), removeProperty:(k:string)=>styles.delete(k),
  }};
  const tg = { colorScheme:"light",themeParams:{bg_color:"#fff",text_color:"#111",hint_color:"#eee",button_color:"#fefefe"} };
  const win = {Telegram:{WebApp:tg}} as {Telegram:unknown; __applyTelegramTheme?:(b:boolean)=>unknown};
  const src = readFileSync(new URL("../../public/assets/theme-boot.js",import.meta.url),"utf8");
  runInNewContext(src,{window:win,document:{documentElement:root,querySelector:()=>null},navigator:{language:"zh"}});
  assert.equal(styles.get("--muted"),"#111");
  assert.equal(styles.get("--brand"),"#03639b");
  tg.themeParams.text_color="#fff";
  assert.equal(win.__applyTelegramTheme!(true), null);
  assert.equal(styles.size,0);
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
