import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  canEncodeQr,
  encodeQrMatrix,
  encodeQrSvg,
  MAX_QR_BYTES,
  QrCodeError,
  qrMatrixToSvgPath,
  type QrMatrix,
} from "./qrcode.ts";

// Independent ISO/IEC 18004 decoder + Reed-Solomon syndrome verifier used in
// tests to prove generated QR matrices decode back to exact UTF-8 payloads.
const ECC_PER_BLOCK_M = [
  0,
  10, 16, 26, 18, 24, 16, 18, 22, 22, 26,
  30, 22, 22, 24, 24, 28, 28, 26, 26, 26,
  26, 28, 28, 28, 28, 28, 28, 28, 28, 28,
  28, 28, 28, 28, 28, 28, 28, 28, 28, 28,
];
const NUM_BLOCKS_M = [
  0,
  1, 1, 1, 2, 2, 4, 4, 4, 5, 5,
  5, 8, 9, 9, 10, 10, 11, 13, 14, 16,
  17, 17, 18, 20, 21, 23, 25, 26, 28, 29,
  31, 33, 35, 37, 38, 40, 43, 45, 47, 49,
];

function gfMul(x: number, y: number): number {
  let z = 0;
  for (let i = 7; i >= 0; i--) {
    z = (z << 1) ^ ((z >>> 7) * 0x11d);
    z ^= ((y >>> i) & 1) * x;
  }
  return z;
}

function verifyRsSyndromes(block: Uint8Array, eccLen: number): void {
  let alpha = 1;
  for (let i = 0; i < eccLen; i++) {
    let val = 0;
    for (let j = 0; j < block.length; j++) {
      val = gfMul(val, alpha) ^ block[j];
    }
    assert.equal(val, 0, `RS syndrome[${i}] non-zero (${val})`);
    alpha = gfMul(alpha, 0x02);
  }
}

function alignmentPositions(ver: number): number[] {
  if (ver === 1) return [];
  const numAlign = Math.floor(ver / 7) + 2;
  const step =
    ver === 32 ? 26 : Math.ceil((ver * 4 + 4) / (numAlign * 2 - 2)) * 2;
  const out = [6];
  for (let p = ver * 4 + 10; out.length < numAlign; p -= step) {
    out.splice(1, 0, p);
  }
  return out;
}

function maskBit(mask: number, r: number, c: number): boolean {
  switch (mask) {
    case 0: return (r + c) % 2 === 0;
    case 1: return r % 2 === 0;
    case 2: return c % 3 === 0;
    case 3: return (r + c) % 3 === 0;
    case 4: return (Math.floor(r / 2) + Math.floor(c / 3)) % 2 === 0;
    case 5: return ((r * c) % 2) + ((r * c) % 3) === 0;
    case 6: return (((r * c) % 2) + ((r * c) % 3)) % 2 === 0;
    case 7: return (((r + c) % 2) + ((r * c) % 3)) % 2 === 0;
    default: throw new Error(`bad mask ${mask}`);
  }
}

function decodeAndVerifyQr(qr: QrMatrix): string {
  const { size, version, modules } = qr;
  assert.equal(size, 17 + version * 4);
  assert.equal(modules.length, size);
  for (const row of modules) assert.equal(row.length, size);

  // 1. Read both copies of format info and verify BCH + identical match
  let fmt1 = 0;
  for (let i = 0; i <= 5; i++) fmt1 |= (modules[i][8] ? 1 : 0) << i;
  fmt1 |= (modules[7][8] ? 1 : 0) << 6;
  fmt1 |= (modules[8][8] ? 1 : 0) << 7;
  fmt1 |= (modules[8][7] ? 1 : 0) << 8;
  for (let i = 9; i < 15; i++) fmt1 |= (modules[8][14 - i] ? 1 : 0) << i;

  let fmt2 = 0;
  for (let i = 0; i < 8; i++) fmt2 |= (modules[8][size - 1 - i] ? 1 : 0) << i;
  for (let i = 8; i < 15; i++) fmt2 |= (modules[size - 15 + i][8] ? 1 : 0) << i;

  assert.equal(fmt1, fmt2, "format info copies mismatch");
  assert.equal(modules[size - 8][8], true, "fixed dark module must be dark");

  const unmaskedFmt = fmt1 ^ 0x5412;
  const ecBits = (unmaskedFmt >>> 13) & 0b11;
  const mask = (unmaskedFmt >>> 10) & 0b111;
  assert.equal(ecBits, 0, "expected ECC Level M (00)");
  assert.equal(mask, qr.mask);

  // Verify version info for V >= 7
  if (version >= 7) {
    let v1 = 0;
    let v2 = 0;
    for (let i = 0; i < 18; i++) {
      const a = size - 11 + (i % 3);
      const b = Math.floor(i / 3);
      if (modules[b][a]) v1 |= 1 << i;
      if (modules[a][b]) v2 |= 1 << i;
    }
    assert.equal(v1, v2, "version info copies mismatch");
    assert.equal(v1 >>> 12, version, "decoded version mismatch");
  }

  // 2. Build function module map
  const fn = Array.from({ length: size }, () => new Array<boolean>(size).fill(false));
  const markRect = (r0: number, c0: number, r1: number, c1: number) => {
    for (let r = Math.max(0, r0); r <= Math.min(size - 1, r1); r++) {
      for (let c = Math.max(0, c0); c <= Math.min(size - 1, c1); c++) {
        fn[r][c] = true;
      }
    }
  };
  markRect(0, 0, 8, 8); // top-left finder + format
  markRect(0, size - 8, 8, size - 1); // top-right finder + format
  markRect(size - 8, 0, size - 1, 8); // bottom-left finder + format
  for (let i = 0; i < size; i++) {
    fn[6][i] = true;
    fn[i][6] = true;
  }
  const ap = alignmentPositions(version);
  for (let i = 0; i < ap.length; i++) {
    for (let j = 0; j < ap.length; j++) {
      if (
        (i === 0 && j === 0) ||
        (i === 0 && j === ap.length - 1) ||
        (i === ap.length - 1 && j === 0)
      ) {
        continue;
      }
      markRect(ap[i] - 2, ap[j] - 2, ap[i] + 2, ap[j] + 2);
    }
  }
  if (version >= 7) {
    markRect(0, size - 11, 5, size - 9);
    markRect(size - 11, 0, size - 9, 5);
  }

  // 3. Extract unmasked data bits in zigzag order
  const bits: number[] = [];
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5;
    for (let vert = 0; vert < size; vert++) {
      for (let j = 0; j < 2; j++) {
        const col = right - j;
        const upward = ((right + 1) & 2) === 0;
        const row = upward ? size - 1 - vert : vert;
        if (!fn[row][col]) {
          const bit = modules[row][col] !== maskBit(mask, row, col);
          bits.push(bit ? 1 : 0);
        }
      }
    }
  }

  const rawCodewords = Math.floor(bits.length / 8);
  const codewords = new Uint8Array(rawCodewords);
  for (let i = 0; i < rawCodewords; i++) {
    let b = 0;
    for (let k = 0; k < 8; k++) b = (b << 1) | bits[i * 8 + k];
    codewords[i] = b;
  }

  // 4. De-interleave blocks & verify RS syndromes === 0 for every block
  const numBlocks = NUM_BLOCKS_M[version];
  const eccLen = ECC_PER_BLOCK_M[version];
  const numShort = numBlocks - (rawCodewords % numBlocks);
  const shortLen = Math.floor(rawCodewords / numBlocks);
  const shortDataLen = shortLen - eccLen;

  const dataBlocks: number[][] = Array.from({ length: numBlocks }, () => []);
  const eccBlocks: number[][] = Array.from({ length: numBlocks }, () => []);
  let idx = 0;
  for (let i = 0; i < shortDataLen; i++) {
    for (let b = 0; b < numBlocks; b++) dataBlocks[b].push(codewords[idx++]);
  }
  for (let b = numShort; b < numBlocks; b++) dataBlocks[b].push(codewords[idx++]);
  for (let i = 0; i < eccLen; i++) {
    for (let b = 0; b < numBlocks; b++) eccBlocks[b].push(codewords[idx++]);
  }
  assert.equal(idx, rawCodewords);

  const flatData: number[] = [];
  for (let b = 0; b < numBlocks; b++) {
    const full = new Uint8Array([...dataBlocks[b], ...eccBlocks[b]]);
    verifyRsSyndromes(full, eccLen);
    flatData.push(...dataBlocks[b]);
  }

  // 5. Parse Byte Mode bit stream
  const dataBits: number[] = [];
  for (const byte of flatData) {
    for (let k = 7; k >= 0; k--) dataBits.push((byte >>> k) & 1);
  }
  let bp = 0;
  const readBits = (n: number): number => {
    let v = 0;
    for (let i = 0; i < n; i++) v = (v << 1) | dataBits[bp++];
    return v;
  };
  const mode = readBits(4);
  assert.equal(mode, 0b0100, "expected Byte Mode (0100)");
  const lenBits = version <= 9 ? 8 : 16;
  const charCount = readBits(lenBits);
  const outBytes = new Uint8Array(charCount);
  for (let i = 0; i < charCount; i++) outBytes[i] = readBits(8);

  return new TextDecoder().decode(outBytes);
}

describe("offline QR Code encoder", () => {
  it("encodes and round-trip verifies short, medium, UTF-8, and multi-block proxy URIs", () => {
    const cases = [
      "https://shione.example",
      "ss://YWVzLTI1Ni1nY206cGFzc3dvcmQ=@1.2.3.4:8388#%E9%A6%99%E6%B8%AF-01",
      "vless://11111111-2222-3333-4444-555555555555@edge.example.com:443?encryption=none&security=reality&sni=www.apple.com&fp=chrome&pbk=AbCdEfGhIjKlMnOpQrStUvWxYz0123456789ABCDEFG&sid=a1b2c3d4&type=tcp#Tokyo%20%F0%9F%87%AF%F0%9F%87%B5%20Reality",
      "hy2://secret-token@jp.example.net:443/?insecure=0&sni=jp.example.net&alpn=h3#日本高速节点-01",
      "中文 UTF-8 节点名与特殊字符 ✅🚀",
      "A".repeat(180), // V9/V10 boundary (16-bit char count)
      "B".repeat(600), // Multi-block V17+ with version info bits
      "C".repeat(1999), // Near MAX_QR_BYTES cap
    ];

    for (const payload of cases) {
      const matrix = encodeQrMatrix(payload);
      const decoded = decodeAndVerifyQr(matrix);
      assert.equal(decoded, payload);
    }
  });

  it("enforces empty and capacity overflow guards cleanly", () => {
    const emptyCheck = canEncodeQr("");
    assert.equal(emptyCheck.ok, false);
    assert.equal(emptyCheck.reason, "empty");
    assert.throws(
      () => encodeQrMatrix(""),
      (err: unknown) => err instanceof QrCodeError && err.code === "empty"
    );

    const exactCap = "x".repeat(MAX_QR_BYTES);
    assert.equal(canEncodeQr(exactCap).ok, true);
    const exactMatrix = encodeQrMatrix(exactCap);
    assert.equal(decodeAndVerifyQr(exactMatrix), exactCap);

    const overCap = "x".repeat(MAX_QR_BYTES + 1);
    const overCheck = canEncodeQr(overCap);
    assert.equal(overCheck.ok, false);
    assert.equal(overCheck.reason, "too_large");
    assert.equal(overCheck.byteLength, MAX_QR_BYTES + 1);
    assert.throws(
      () => encodeQrMatrix(overCap),
      (err: unknown) =>
        err instanceof QrCodeError &&
        err.code === "too_large" &&
        err.byteLength === MAX_QR_BYTES + 1
    );
  });

  it("renders crisp self-contained SVG with quiet zone and zero external references", () => {
    const uri = "trojan://pass123@hk.example.com:443?sni=hk.example.com#HK-01";
    const matrix = encodeQrMatrix(uri);
    const { viewBoxSize, pathData } = qrMatrixToSvgPath(matrix, 4);
    assert.equal(viewBoxSize, matrix.size + 8);
    assert.ok(pathData.startsWith("M4 4h7v1h-7z"), "top-left finder top bar should start at quiet zone offset");

    const svg = encodeQrSvg(uri);
    assert.ok(svg.startsWith("<svg "));
    assert.ok(svg.includes(`viewBox="0 0 ${viewBoxSize} ${viewBoxSize}"`));
    assert.ok(svg.includes('shape-rendering="crispEdges"'));
    assert.doesNotMatch(svg, /https?:\/\/(?!www\.w3\.org\/2000\/svg)/);
  });
});
