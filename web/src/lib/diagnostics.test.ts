import { it } from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";
import {
  diagnosticBlock, diagnosticItems, changedHops, groupHops, diagnosticExport,
  sameConditions, routeSummary, type Offer, type Segment,
} from "./diagnostics.ts";
import { buildTaskComparison, filterAndSortTaskCompareRows } from "./taskCompare.ts";
import { nodeHealth } from "./reportMetrics.ts";
import { buildCSV, buildTextSummary } from "./format.ts";
import type { TaskResult } from "../types/api.ts";

const offer: Offer = { entry: true, exit: false, exit_reason: "no_probe",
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
  assert.equal(styles.get("--brand"),"#086985");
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
