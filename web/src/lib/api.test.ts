import { describe, it, afterEach } from "node:test";
import assert from "node:assert/strict";
import { setLang } from "../i18n/index.ts";
import {
  extractUnavailableItems,
  formatItemLabel,
  formatUnavailableItemsMessage,
  friendlyMessage,
} from "./api.ts";

afterEach(() => {
  setLang("zh");
});

describe("item_not_available localization", () => {
  it("extracts deduplicated unavailable IDs from both array and DirectLaunchDiagnostics details", () => {
    assert.deepEqual(
      extractUnavailableItems({
        code: "item_not_available",
        details: ["topology.exit_ip", "topology.node_entry", "topology.exit_ip"],
      }),
      ["topology.exit_ip", "topology.node_entry"]
    );
    assert.deepEqual(
      extractUnavailableItems({
        code: "item_not_available",
        details: {
          unavailable: ["bandwidth.upload", "network.udp"],
          recognized: 3,
        },
      }),
      ["bandwidth.upload", "network.udp"]
    );
    assert.deepEqual(extractUnavailableItems({ code: "item_not_available" }), []);
  });

  it("localizes item_not_available in Chinese without leaking raw item IDs", () => {
    setLang("zh");
    const msg = friendlyMessage("selected test item is not available", {
      code: "item_not_available",
      details: { unavailable: ["topology.exit_ip", "topology.node_entry"] },
    });
    assert.match(msg, /出口 IP 与地区/);
    assert.match(msg, /节点入口解析/);
    assert.ok(!msg.includes("topology.exit_ip"), `raw ID leaked: ${msg}`);
    assert.ok(!msg.includes("topology.node_entry"), `raw ID leaked: ${msg}`);
  });

  it("localizes item_not_available in English without leaking raw item IDs", () => {
    setLang("en");
    const msg = friendlyMessage("selected test item is not available", {
      code: "item_not_available",
      details: ["bandwidth.upload", "network.udp", "topology.exit_ip"],
    });
    assert.match(msg, /Upload speed/);
    assert.match(msg, /UDP type/);
    assert.match(msg, /Exit IP & region/);
    assert.ok(!msg.includes("bandwidth.upload"), `raw ID leaked: ${msg}`);
    assert.ok(!msg.includes("network.udp"), `raw ID leaked: ${msg}`);
    assert.ok(!msg.includes("topology.exit_ip"), `raw ID leaked: ${msg}`);
  });

  it("prefers catalog labels for custom probes and scripts and falls back gracefully", () => {
    setLang("zh");
    const catalogMap = new Map<string, string>([
      ["custom.hk_tvb", "TVB 香港解锁"],
      ["script.ip_pure", "IPPure 风险脚本"],
    ]);
    assert.equal(formatItemLabel("custom.hk_tvb", catalogMap), "TVB 香港解锁");
    assert.equal(
      formatItemLabel("script.ip_pure", catalogMap),
      "IPPure 风险脚本"
    );
    const msg = formatUnavailableItemsMessage(
      ["custom.hk_tvb", "script.other_check"],
      catalogMap
    );
    assert.match(msg, /TVB 香港解锁/);
    assert.match(msg, /扩展脚本「other_check」/);
    assert.ok(!msg.includes("custom.hk_tvb"));
    assert.ok(!msg.includes("script.other_check"));
  });

  it("returns localized generic message when details are empty", () => {
    setLang("zh");
    const zhMsg = friendlyMessage("selected test item is not available", {
      code: "item_not_available",
    });
    assert.match(zhMsg, /所选检测项在当前测速后端上均不可用/);

    setLang("en");
    const enMsg = friendlyMessage("selected test item is not available", {
      code: "item_not_available",
    });
    assert.match(enMsg, /Selected test items are unavailable/);
  });
});

describe("koipy and compat validation error translations", () => {
  it("translates koipy proxy, mTLS, speed_files, and compat reverse errors", () => {
    setLang("zh");
    for (const raw of [
      "invalid slave proxy URL",
      "slave proxy URL must use http or https scheme",
      "slave proxy URL must include a host",
    ]) {
      assert.match(
        friendlyMessage(raw),
        /代理地址格式无效，需使用 http:\/\/ 或 https:\/\/ 协议并包含主机名。/,
        `expected zh proxy translation for ${raw}`
      );
    }
    assert.match(
      friendlyMessage("mTLS requires forward TLS and both client certificate and key PEM"),
      /mTLS/
    );
    assert.match(
      friendlyMessage("invalid speed_files URL (must be http:// or https://)"),
      /测速文件池/
    );
    assert.match(
      friendlyMessage("pool_size must be between 0 and 16"),
      /反向连接池大小/
    );
    assert.match(
      friendlyMessage('compat reverse target "r1" requires a token when enabled'),
      /反向回连目标/
    );
    assert.match(
      friendlyMessage('compat reverse target "r1" has invalid CA certificate PEM'),
      /CA 证书 PEM/
    );

    setLang("en");
    for (const raw of [
      "invalid slave proxy URL",
      "slave proxy URL must use http or https scheme",
      "slave proxy URL must include a host",
    ]) {
      assert.match(
        friendlyMessage(raw),
        /Invalid proxy URL\. Use an http:\/\/ or https:\/\/ URL with a host\./,
        `expected en proxy translation for ${raw}`
      );
    }
    assert.match(
      friendlyMessage('compat reverse target "r1" requires a token when enabled'),
      /connection token is required/i
    );
  });

  it("translates report preference enum validation errors", () => {
    setLang("zh");
    assert.match(friendlyMessage("speed_unit: must be MB/s or Mbps"), /MB\/s.*Mbps/);
    assert.match(friendlyMessage("style: must be modern, classic, or minimal"), /现代热力/);
    assert.match(friendlyMessage("single_node_view: must be card or table"), /详单卡片/);

    setLang("en");
    assert.match(friendlyMessage("speed_unit: must be MB/s or Mbps"), /Speed unit must be MB\/s or Mbps/);
    assert.match(friendlyMessage("style: must be modern, classic, or minimal"), /Report style must be modern, classic, or minimal/);
    assert.match(friendlyMessage("single_node_view: must be card or table"), /Single-node view must be card or table/);
  });

  it("translates diagnostic authorization and validation errors clearly in zh and en", () => {
    setLang("zh");
    assert.match(
      friendlyMessage("no authorized entry", { code: "forbidden" }),
      /尚未配置授权入口 IP 白名单/
    );
    assert.match(
      friendlyMessage("entry not authorized for diagnostics", { code: "forbidden" }),
      /授权入口 IP 白名单/
    );
    assert.match(
      friendlyMessage("entry could not be confirmed", { code: "forbidden" }),
      /无法确认所选节点的入口 IP/
    );
    assert.match(
      friendlyMessage("diagnostic unavailable or node limit exceeded", { code: "invalid_request" }),
      /诊断上限/
    );
    assert.match(
      friendlyMessage("entry MTR unavailable", { code: "invalid_request" }),
      /入口段 MTR 不可用/
    );
    assert.match(
      friendlyMessage("exit probe unavailable", { code: "invalid_request" }),
      /出口探针/
    );

    setLang("en");
    assert.match(
      friendlyMessage("no authorized entry", { code: "forbidden" }),
      /authorized entry IPs/i
    );
    assert.match(
      friendlyMessage("entry not authorized for diagnostics", { code: "forbidden" }),
      /authorized entry IP allowlist/i
    );
    assert.match(
      friendlyMessage("entry could not be confirmed", { code: "forbidden" }),
      /Could not confirm the selected node's entry IP/i
    );
    assert.match(
      friendlyMessage("diagnostic settings changed; refresh and confirm again", { code: "conflict" }),
      /Backend diagnostic settings changed/i
    );
  });
});
