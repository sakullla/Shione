// Pure TypeScript, zero-dependency offline QR Code encoder (ISO/IEC 18004).
// Supports Versions 1-40 in Byte Mode with Reed-Solomon Error Correction Level M.

export const MAX_QR_BYTES = 2000;
export const DEFAULT_QUIET_ZONE = 4;

export type QrCodeErrorCode = "empty" | "too_large";

export class QrCodeError extends Error {
  code: QrCodeErrorCode;
  byteLength: number;
  maxBytes: number;

  constructor(
    code: QrCodeErrorCode,
    message: string,
    byteLength: number,
    maxBytes: number
  ) {
    super(message);
    this.name = "QrCodeError";
    this.code = code;
    this.byteLength = byteLength;
    this.maxBytes = maxBytes;
  }
}

export interface QrMatrix {
  version: number;
  size: number;
  mask: number;
  byteLength: number;
  modules: boolean[][];
}

export interface QrCapabilityCheck {
  ok: boolean;
  byteLength: number;
  maxBytes: number;
  reason?: QrCodeErrorCode;
}

// ISO/IEC 18004 Table 9 — ECC Level M (index 1..40)
const ECC_CODEWORDS_PER_BLOCK_M: readonly number[] = [
  0,
  10, 16, 26, 18, 24, 16, 18, 22, 22, 26,
  30, 22, 22, 24, 24, 28, 28, 26, 26, 26,
  26, 28, 28, 28, 28, 28, 28, 28, 28, 28,
  28, 28, 28, 28, 28, 28, 28, 28, 28, 28,
];

const NUM_ERROR_CORRECTION_BLOCKS_M: readonly number[] = [
  0,
  1, 1, 1, 2, 2, 4, 4, 4, 5, 5,
  5, 8, 9, 9, 10, 10, 11, 13, 14, 16,
  17, 17, 18, 20, 21, 23, 25, 26, 28, 29,
  31, 33, 35, 37, 38, 40, 43, 45, 47, 49,
];

// ECC Level M format indicator bits = 0b00
const ECC_FORMAT_BITS_M = 0;

const utf8Encoder = new TextEncoder();

export function utf8ByteLength(text: string): number {
  return utf8Encoder.encode(text).length;
}

export function canEncodeQr(
  text: string,
  maxBytes: number = MAX_QR_BYTES
): QrCapabilityCheck {
  const effectiveMax = Math.max(1, Math.min(2331, Math.floor(maxBytes)));
  const bytes = utf8Encoder.encode(text);
  if (bytes.length === 0) {
    return {
      ok: false,
      byteLength: 0,
      maxBytes: effectiveMax,
      reason: "empty",
    };
  }
  if (bytes.length > effectiveMax) {
    return {
      ok: false,
      byteLength: bytes.length,
      maxBytes: effectiveMax,
      reason: "too_large",
    };
  }
  return {
    ok: true,
    byteLength: bytes.length,
    maxBytes: effectiveMax,
  };
}

function getNumRawDataModules(ver: number): number {
  let result = (16 * ver + 128) * ver + 64;
  if (ver >= 2) {
    const numAlign = Math.floor(ver / 7) + 2;
    result -= (25 * numAlign - 10) * numAlign - 55;
    if (ver >= 7) {
      result -= 36;
    }
  }
  return result;
}

function getNumDataCodewordsM(ver: number): number {
  const totalCodewords = Math.floor(getNumRawDataModules(ver) / 8);
  return (
    totalCodewords -
    ECC_CODEWORDS_PER_BLOCK_M[ver] * NUM_ERROR_CORRECTION_BLOCKS_M[ver]
  );
}

function getByteCharCountBits(ver: number): number {
  return ver <= 9 ? 8 : 16;
}

function selectVersionForBytes(byteLen: number): number {
  for (let ver = 1; ver <= 40; ver++) {
    const dataBits = getNumDataCodewordsM(ver) * 8;
    const neededBits = 4 + getByteCharCountBits(ver) + byteLen * 8;
    if (neededBits <= dataBits) return ver;
  }
  return -1;
}

function getAlignmentPatternPositions(ver: number): number[] {
  if (ver === 1) return [];
  const numAlign = Math.floor(ver / 7) + 2;
  const step =
    ver === 32
      ? 26
      : Math.ceil((ver * 4 + 4) / (numAlign * 2 - 2)) * 2;
  const result: number[] = [6];
  for (let pos = ver * 4 + 10; result.length < numAlign; pos -= step) {
    result.splice(1, 0, pos);
  }
  return result;
}

function gfMul(x: number, y: number): number {
  let z = 0;
  for (let i = 7; i >= 0; i--) {
    z = (z << 1) ^ ((z >>> 7) * 0x11d);
    z ^= ((y >>> i) & 1) * x;
  }
  return z;
}

function rsComputeDivisor(degree: number): Uint8Array {
  const result = new Uint8Array(degree);
  result[degree - 1] = 1;
  let root = 1;
  for (let i = 0; i < degree; i++) {
    for (let j = 0; j < degree; j++) {
      result[j] = gfMul(result[j], root);
      if (j + 1 < degree) {
        result[j] ^= result[j + 1];
      }
    }
    root = gfMul(root, 0x02);
  }
  return result;
}

function rsComputeRemainder(data: Uint8Array, divisor: Uint8Array): Uint8Array {
  const result = new Uint8Array(divisor.length);
  for (let i = 0; i < data.length; i++) {
    const factor = data[i] ^ result[0];
    result.copyWithin(0, 1);
    result[result.length - 1] = 0;
    for (let j = 0; j < divisor.length; j++) {
      result[j] ^= gfMul(divisor[j], factor);
    }
  }
  return result;
}

class BitBuffer {
  private bits: number[] = [];

  appendBits(val: number, len: number): void {
    for (let i = len - 1; i >= 0; i--) {
      this.bits.push((val >>> i) & 1);
    }
  }

  get length(): number {
    return this.bits.length;
  }

  toBytes(): Uint8Array {
    const out = new Uint8Array(Math.ceil(this.bits.length / 8));
    for (let i = 0; i < this.bits.length; i++) {
      out[i >>> 3] |= this.bits[i] << (7 - (i & 7));
    }
    return out;
  }
}

function buildDataCodewords(bytes: Uint8Array, ver: number): Uint8Array {
  const dataCapacityBytes = getNumDataCodewordsM(ver);
  const dataCapacityBits = dataCapacityBytes * 8;
  const bb = new BitBuffer();

  // Byte mode indicator (0100)
  bb.appendBits(0b0100, 4);
  // Character count indicator
  bb.appendBits(bytes.length, getByteCharCountBits(ver));
  // Payload bytes
  for (let i = 0; i < bytes.length; i++) {
    bb.appendBits(bytes[i], 8);
  }
  // Terminator (up to 4 zero bits)
  bb.appendBits(0, Math.min(4, dataCapacityBits - bb.length));
  // Pad to byte boundary
  bb.appendBits(0, (8 - (bb.length % 8)) % 8);
  // Alternate pad codewords 0xEC and 0x11
  let padByte = 0xec;
  while (bb.length < dataCapacityBits) {
    bb.appendBits(padByte, 8);
    padByte = padByte === 0xec ? 0x11 : 0xec;
  }
  return bb.toBytes();
}

function addEccAndInterleave(data: Uint8Array, ver: number): Uint8Array {
  const numBlocks = NUM_ERROR_CORRECTION_BLOCKS_M[ver];
  const blockEccLen = ECC_CODEWORDS_PER_BLOCK_M[ver];
  const rawCodewords = Math.floor(getNumRawDataModules(ver) / 8);
  const numShortBlocks = numBlocks - (rawCodewords % numBlocks);
  const shortBlockLen = Math.floor(rawCodewords / numBlocks);

  const rsDiv = rsComputeDivisor(blockEccLen);
  const blocks: Uint8Array[] = [];
  let offset = 0;

  for (let i = 0; i < numBlocks; i++) {
    const dataLen = shortBlockLen - blockEccLen + (i < numShortBlocks ? 0 : 1);
    const dat = data.subarray(offset, offset + dataLen);
    offset += dataLen;
    const ecc = rsComputeRemainder(dat, rsDiv);
    const block = new Uint8Array(shortBlockLen + 1);
    block.set(dat, 0);
    if (i < numShortBlocks) {
      // Reserve slot at shortBlockLen - blockEccLen for uniform interleaving
      block.set(ecc, shortBlockLen - blockEccLen + 1);
    } else {
      block.set(ecc, dataLen);
    }
    blocks.push(block);
  }

  const result = new Uint8Array(rawCodewords);
  let pos = 0;
  const maxDataLen = shortBlockLen - blockEccLen + 1;

  for (let i = 0; i < maxDataLen; i++) {
    for (let j = 0; j < numBlocks; j++) {
      if (i === shortBlockLen - blockEccLen && j < numShortBlocks) {
        continue;
      }
      result[pos++] = blocks[j][i];
    }
  }
  for (let i = maxDataLen; i < shortBlockLen + 1; i++) {
    for (let j = 0; j < numBlocks; j++) {
      result[pos++] = blocks[j][i];
    }
  }

  return result;
}

function createMatrix(size: number): boolean[][] {
  return Array.from({ length: size }, () => new Array<boolean>(size).fill(false));
}

function setFunctionModule(
  modules: boolean[][],
  isFunction: boolean[][],
  row: number,
  col: number,
  isDark: boolean
): void {
  modules[row][col] = isDark;
  isFunction[row][col] = true;
}

function drawFinderPattern(
  modules: boolean[][],
  isFunction: boolean[][],
  centerRow: number,
  centerCol: number
): void {
  const size = modules.length;
  for (let dy = -4; dy <= 4; dy++) {
    for (let dx = -4; dx <= 4; dx++) {
      const r = centerRow + dy;
      const c = centerCol + dx;
      if (r >= 0 && r < size && c >= 0 && c < size) {
        const dist = Math.max(Math.abs(dx), Math.abs(dy));
        const dark = dist !== 2 && dist !== 4;
        setFunctionModule(modules, isFunction, r, c, dark);
      }
    }
  }
}

function drawAlignmentPattern(
  modules: boolean[][],
  isFunction: boolean[][],
  centerRow: number,
  centerCol: number
): void {
  for (let dy = -2; dy <= 2; dy++) {
    for (let dx = -2; dx <= 2; dx++) {
      const dist = Math.max(Math.abs(dx), Math.abs(dy));
      setFunctionModule(
        modules,
        isFunction,
        centerRow + dy,
        centerCol + dx,
        dist !== 1
      );
    }
  }
}

function drawFormatBits(
  modules: boolean[][],
  isFunction: boolean[][],
  mask: number
): void {
  const size = modules.length;
  const data = (ECC_FORMAT_BITS_M << 3) | mask;
  let rem = data;
  for (let i = 0; i < 10; i++) {
    rem = (rem << 1) ^ ((rem >>> 9) * 0x537);
  }
  const bits = ((data << 10) | rem) ^ 0x5412;

  // First copy around top-left finder
  for (let i = 0; i <= 5; i++) {
    setFunctionModule(modules, isFunction, i, 8, ((bits >>> i) & 1) !== 0);
  }
  setFunctionModule(modules, isFunction, 7, 8, ((bits >>> 6) & 1) !== 0);
  setFunctionModule(modules, isFunction, 8, 8, ((bits >>> 7) & 1) !== 0);
  setFunctionModule(modules, isFunction, 8, 7, ((bits >>> 8) & 1) !== 0);
  for (let i = 9; i < 15; i++) {
    setFunctionModule(modules, isFunction, 8, 14 - i, ((bits >>> i) & 1) !== 0);
  }

  // Second copy around top-right and bottom-left finders
  for (let i = 0; i < 8; i++) {
    setFunctionModule(
      modules,
      isFunction,
      8,
      size - 1 - i,
      ((bits >>> i) & 1) !== 0
    );
  }
  for (let i = 8; i < 15; i++) {
    setFunctionModule(
      modules,
      isFunction,
      size - 15 + i,
      8,
      ((bits >>> i) & 1) !== 0
    );
  }
  // Fixed dark module
  setFunctionModule(modules, isFunction, size - 8, 8, true);
}

function drawVersionBits(
  modules: boolean[][],
  isFunction: boolean[][],
  ver: number
): void {
  if (ver < 7) return;
  const size = modules.length;
  let rem = ver;
  for (let i = 0; i < 12; i++) {
    rem = (rem << 1) ^ ((rem >>> 11) * 0x1f25);
  }
  const bits = (ver << 12) | rem;
  for (let i = 0; i < 18; i++) {
    const bit = ((bits >>> i) & 1) !== 0;
    const a = size - 11 + (i % 3);
    const b = Math.floor(i / 3);
    setFunctionModule(modules, isFunction, b, a, bit);
    setFunctionModule(modules, isFunction, a, b, bit);
  }
}

function drawFunctionPatterns(
  modules: boolean[][],
  isFunction: boolean[][],
  ver: number
): void {
  const size = modules.length;

  // Timing patterns
  for (let i = 0; i < size; i++) {
    setFunctionModule(modules, isFunction, 6, i, i % 2 === 0);
    setFunctionModule(modules, isFunction, i, 6, i % 2 === 0);
  }

  // Three finder patterns + separators
  drawFinderPattern(modules, isFunction, 3, 3);
  drawFinderPattern(modules, isFunction, 3, size - 4);
  drawFinderPattern(modules, isFunction, size - 4, 3);

  // Alignment patterns
  const alignPos = getAlignmentPatternPositions(ver);
  const numAlign = alignPos.length;
  for (let i = 0; i < numAlign; i++) {
    for (let j = 0; j < numAlign; j++) {
      if (
        (i === 0 && j === 0) ||
        (i === 0 && j === numAlign - 1) ||
        (i === numAlign - 1 && j === 0)
      ) {
        continue;
      }
      drawAlignmentPattern(modules, isFunction, alignPos[i], alignPos[j]);
    }
  }

  // Reserve format and version info modules
  drawFormatBits(modules, isFunction, 0);
  drawVersionBits(modules, isFunction, ver);
}

function drawCodewords(
  modules: boolean[][],
  isFunction: boolean[][],
  codewords: Uint8Array
): void {
  const size = modules.length;
  let bitIdx = 0;
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) right = 5;
    for (let vert = 0; vert < size; vert++) {
      for (let j = 0; j < 2; j++) {
        const col = right - j;
        const upward = ((right + 1) & 2) === 0;
        const row = upward ? size - 1 - vert : vert;
        if (!isFunction[row][col] && bitIdx < codewords.length * 8) {
          modules[row][col] =
            ((codewords[bitIdx >>> 3] >>> (7 - (bitIdx & 7))) & 1) !== 0;
          bitIdx++;
        }
      }
    }
  }
}

function shouldInvert(mask: number, row: number, col: number): boolean {
  switch (mask) {
    case 0:
      return (row + col) % 2 === 0;
    case 1:
      return row % 2 === 0;
    case 2:
      return col % 3 === 0;
    case 3:
      return (row + col) % 3 === 0;
    case 4:
      return (Math.floor(row / 2) + Math.floor(col / 3)) % 2 === 0;
    case 5:
      return ((row * col) % 2) + ((row * col) % 3) === 0;
    case 6:
      return (((row * col) % 2) + ((row * col) % 3)) % 2 === 0;
    case 7:
      return (((row + col) % 2) + ((row * col) % 3)) % 2 === 0;
    default:
      return false;
  }
}

function applyMask(
  modules: boolean[][],
  isFunction: boolean[][],
  mask: number
): void {
  const size = modules.length;
  for (let r = 0; r < size; r++) {
    for (let c = 0; c < size; c++) {
      if (!isFunction[r][c] && shouldInvert(mask, r, c)) {
        modules[r][c] = !modules[r][c];
      }
    }
  }
}

function finderPenaltyCountPatterns(runHistory: number[]): number {
  const n = runHistory[1];
  if (n === 0) return 0;
  const core =
    runHistory[2] === n &&
    runHistory[3] === n * 3 &&
    runHistory[4] === n &&
    runHistory[5] === n;
  return (
    (core && runHistory[0] >= n * 4 && runHistory[6] >= n ? 1 : 0) +
    (core && runHistory[6] >= n * 4 && runHistory[0] >= n ? 1 : 0)
  );
}

function finderPenaltyAddHistory(
  currentRunLength: number,
  runHistory: number[]
): void {
  runHistory.pop();
  runHistory.unshift(currentRunLength);
}

function finderPenaltyTerminateAndCount(
  currentRunColor: boolean,
  currentRunLength: number,
  runHistory: number[],
  size: number
): number {
  if (currentRunColor) {
    finderPenaltyAddHistory(currentRunLength, runHistory);
    currentRunLength = 0;
  }
  currentRunLength += size;
  finderPenaltyAddHistory(currentRunLength, runHistory);
  return finderPenaltyCountPatterns(runHistory);
}

function getPenaltyScore(modules: boolean[][]): number {
  const size = modules.length;
  let result = 0;

  // Rule 1 & Rule 3 — rows
  for (let r = 0; r < size; r++) {
    let runColor = false;
    let runX = 0;
    const runHistory = [0, 0, 0, 0, 0, 0, 0];
    for (let c = 0; c < size; c++) {
      if (modules[r][c] === runColor) {
        runX++;
        if (runX === 5) result += 3;
        else if (runX > 5) result += 1;
      } else {
        finderPenaltyAddHistory(runX, runHistory);
        if (!runColor) {
          result += finderPenaltyCountPatterns(runHistory) * 40;
        }
        runColor = modules[r][c];
        runX = 1;
      }
    }
    result +=
      finderPenaltyTerminateAndCount(runColor, runX, runHistory, size) * 40;
  }

  // Rule 1 & Rule 3 — columns
  for (let c = 0; c < size; c++) {
    let runColor = false;
    let runY = 0;
    const runHistory = [0, 0, 0, 0, 0, 0, 0];
    for (let r = 0; r < size; r++) {
      if (modules[r][c] === runColor) {
        runY++;
        if (runY === 5) result += 3;
        else if (runY > 5) result += 1;
      } else {
        finderPenaltyAddHistory(runY, runHistory);
        if (!runColor) {
          result += finderPenaltyCountPatterns(runHistory) * 40;
        }
        runColor = modules[r][c];
        runY = 1;
      }
    }
    result +=
      finderPenaltyTerminateAndCount(runColor, runY, runHistory, size) * 40;
  }

  // Rule 2 — 2x2 blocks
  for (let r = 0; r < size - 1; r++) {
    for (let c = 0; c < size - 1; c++) {
      const color = modules[r][c];
      if (
        color === modules[r][c + 1] &&
        color === modules[r + 1][c] &&
        color === modules[r + 1][c + 1]
      ) {
        result += 3;
      }
    }
  }

  // Rule 4 — dark/light balance
  let dark = 0;
  for (let r = 0; r < size; r++) {
    for (let c = 0; c < size; c++) {
      if (modules[r][c]) dark++;
    }
  }
  const total = size * size;
  const k = Math.ceil(Math.abs(dark * 20 - total * 10) / total) - 1;
  result += Math.max(0, k) * 10;

  return result;
}

/**
 * Encodes a UTF-8 string into an ISO/IEC 18004 QR Code matrix (Byte mode, ECC M).
 * Throws QrCodeError when input is empty or exceeds maxBytes (default 2000 B).
 */
export function encodeQrMatrix(
  text: string,
  opts?: { maxBytes?: number }
): QrMatrix {
  const check = canEncodeQr(text, opts?.maxBytes ?? MAX_QR_BYTES);
  if (!check.ok) {
    if (check.reason === "empty") {
      throw new QrCodeError(
        "empty",
        "QR code content is empty",
        check.byteLength,
        check.maxBytes
      );
    }
    throw new QrCodeError(
      "too_large",
      `QR code payload (${check.byteLength} bytes) exceeds safe scan limit (${check.maxBytes} bytes)`,
      check.byteLength,
      check.maxBytes
    );
  }

  const bytes = utf8Encoder.encode(text);
  const version = selectVersionForBytes(bytes.length);
  if (version < 1) {
    throw new QrCodeError(
      "too_large",
      `QR code payload (${bytes.length} bytes) exceeds QR Version 40-M capacity`,
      bytes.length,
      check.maxBytes
    );
  }

  const size = 17 + version * 4;
  const dataCodewords = buildDataCodewords(bytes, version);
  const allCodewords = addEccAndInterleave(dataCodewords, version);

  const modules = createMatrix(size);
  const isFunction = createMatrix(size);
  drawFunctionPatterns(modules, isFunction, version);
  drawCodewords(modules, isFunction, allCodewords);

  let bestMask = 0;
  let minPenalty = Number.POSITIVE_INFINITY;
  for (let mask = 0; mask < 8; mask++) {
    applyMask(modules, isFunction, mask);
    drawFormatBits(modules, isFunction, mask);
    const penalty = getPenaltyScore(modules);
    if (penalty < minPenalty) {
      bestMask = mask;
      minPenalty = penalty;
    }
    applyMask(modules, isFunction, mask);
  }

  applyMask(modules, isFunction, bestMask);
  drawFormatBits(modules, isFunction, bestMask);

  return {
    version,
    size,
    mask: bestMask,
    byteLength: bytes.length,
    modules,
  };
}

/**
 * Converts a QR matrix into a compact single SVG <path> with horizontal run merging.
 */
export function qrMatrixToSvgPath(
  matrix: QrMatrix,
  quietZone: number = DEFAULT_QUIET_ZONE
): { viewBoxSize: number; pathData: string } {
  const qz = Math.max(0, Math.floor(quietZone));
  const viewBoxSize = matrix.size + qz * 2;
  const parts: string[] = [];

  for (let r = 0; r < matrix.size; r++) {
    const row = matrix.modules[r];
    let c = 0;
    while (c < matrix.size) {
      if (!row[c]) {
        c++;
        continue;
      }
      const start = c;
      while (c < matrix.size && row[c]) c++;
      const runLen = c - start;
      parts.push(`M${start + qz} ${r + qz}h${runLen}v1h-${runLen}z`);
    }
  }

  return {
    viewBoxSize,
    pathData: parts.join(""),
  };
}

/**
 * Generates a complete standalone crisp SVG document string for a QR code.
 */
export function encodeQrSvg(
  text: string,
  opts?: {
    quietZone?: number;
    maxBytes?: number;
    fg?: string;
    bg?: string;
  }
): string {
  const matrix = encodeQrMatrix(text, { maxBytes: opts?.maxBytes });
  const { viewBoxSize, pathData } = qrMatrixToSvgPath(
    matrix,
    opts?.quietZone ?? DEFAULT_QUIET_ZONE
  );
  const bg = opts?.bg || "#ffffff";
  const fg = opts?.fg || "#0f172a";

  return (
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${viewBoxSize} ${viewBoxSize}" shape-rendering="crispEdges" role="img" aria-label="QR Code">` +
    `<rect width="${viewBoxSize}" height="${viewBoxSize}" fill="${bg}"/>` +
    `<path d="${pathData}" fill="${fg}"/>` +
    `</svg>`
  );
}
