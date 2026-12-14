import { describe, it } from "node:test";
import assert from "node:assert/strict";
import { detectInputSummary, SUPPORTED_SHARE_SCHEME_RE } from "./format.ts";

describe("detectInputSummary", () => {
  it("recognizes single HTTP(S) subscription URL", () => {
    const res = detectInputSummary("https://example.com/sub?token=abc");
    assert.equal(res.isHTTPURL, true);
    assert.equal(res.unsupportedCount, 0);
    assert.deepEqual(res.unsupportedSchemes, []);
  });

  it("recognizes all backend-supported share link schemes including socks5, socks, and ssr", () => {
    const lines = [
      "ss://YWVzLTEyOC1nY206cGFzcw==@1.2.3.4:8388#SS",
      "ssr://MS4yLjMuNDo4Mzg4Om9yaWdpbjphZXMtMjU2LWNmYjpwbGFpbjpZWE5r",
      "vmess://eyJhZGQiOiIxLjIuMy40In0=",
      "vless://uuid@1.2.3.4:443#VLESS",
      "trojan://pass@1.2.3.4:443#Trojan",
      "hysteria://1.2.3.4:443#HY",
      "hysteria2://pass@1.2.3.4:443#HY2",
      "hy2://pass@1.2.3.4:443#HY2Short",
      "tuic://uuid:pass@1.2.3.4:443#TUIC",
      "socks5://user:pass@1.2.3.4:1080#S5",
      "socks://user:pass@1.2.3.4:1080#Socks",
      "anytls://pass@1.2.3.4:443#AnyTLS",
      "http://user:pass@1.2.3.4:8080#HTTP",
      "https://user:pass@1.2.3.4:8443#HTTPS",
    ];
    for (const line of lines) {
      assert.equal(SUPPORTED_SHARE_SCHEME_RE.test(line), true, `expected supported: ${line}`);
    }
    const res = detectInputSummary(lines.join("\n"));
    assert.equal(res.isHTTPURL, false);
    assert.equal(res.supportedCount, lines.length);
    assert.equal(res.approxCount, lines.length);
    assert.equal(res.unsupportedCount, 0);
    assert.deepEqual(res.unsupportedSchemes, []);
  });

  it("flags unsupported share link schemes like wireguard, wg, mieru, snell, juicity, and naive", () => {
    const res = detectInputSummary(
      [
        "wireguard://privkey@1.2.3.4:51820#WG1",
        "wg://privkey@1.2.3.4:51820#WG2",
        "mieru://user:pass@1.2.3.4:443#Mieru",
        "snell://psk@1.2.3.4:443#Snell",
        "juicity://uuid:pass@1.2.3.4:443#Juicity",
        "naive+https://user:pass@1.2.3.4:443#Naive",
      ].join("\n")
    );
    assert.equal(res.supportedCount, 0);
    assert.equal(res.approxCount, 0);
    assert.equal(res.unsupportedCount, 6);
    assert.deepEqual(res.unsupportedSchemes, [
      "wireguard",
      "wg",
      "mieru",
      "snell",
      "juicity",
      "naive+https",
    ]);
  });

  it("reports both supported and unsupported counts in mixed share links", () => {
    const res = detectInputSummary(
      [
        "socks5://u:p@1.1.1.1:1080#OK1",
        "ssr://abc123#OK2",
        "wireguard://k@1.1.1.1:51820#Bad1",
        "wireguard://k2@2.2.2.2:51820#Bad2",
      ].join("\n")
    );
    assert.equal(res.supportedCount, 2);
    assert.equal(res.approxCount, 2);
    assert.equal(res.unsupportedCount, 2);
    assert.deepEqual(res.unsupportedSchemes, ["wireguard"]);
  });

  it("recognizes Clash/Mihomo YAML and Base64 without false unsupported warnings", () => {
    const yaml = detectInputSummary("proxies:\n  - name: WG\n    type: wireguard\n    server: 1.2.3.4");
    assert.equal(yaml.approxCount, 1);
    assert.equal(yaml.unsupportedCount, 0);

    const b64 = detectInputSummary("c3M6Ly9ZV1Z6TFRFeU9DMW5ZMjA2Y0dGemN3PT1AMS4yLjMuNDo4Mzg4I1NT");
    assert.equal(b64.isHTTPURL, false);
    assert.equal(b64.unsupportedCount, 0);
  });
});
