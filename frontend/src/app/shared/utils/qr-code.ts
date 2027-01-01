// Zero-dependency ISO/IEC 18004 Byte-mode QR code encoder (Versions 1–14, ECC Level M).

export interface QrSvgData {
  size: number;
  viewBox: string;
  pathD: string;
}

interface VersionSpec {
  version: number;
  ecPerBlock: number;
  g1Blocks: number;
  g1Data: number;
  g2Blocks: number;
  g2Data: number;
  alignment: readonly number[];
}

// ISO/IEC 18004 Table 9 (ECC Level M) & Table E.1 (alignment centers) for Versions 1–14.
const VERSION_SPECS: readonly VersionSpec[] = [
  { version: 1, ecPerBlock: 10, g1Blocks: 1, g1Data: 16, g2Blocks: 0, g2Data: 0, alignment: [] },
  { version: 2, ecPerBlock: 16, g1Blocks: 1, g1Data: 28, g2Blocks: 0, g2Data: 0, alignment: [6, 18] },
  { version: 3, ecPerBlock: 26, g1Blocks: 1, g1Data: 44, g2Blocks: 0, g2Data: 0, alignment: [6, 22] },
  { version: 4, ecPerBlock: 18, g1Blocks: 2, g1Data: 32, g2Blocks: 0, g2Data: 0, alignment: [6, 26] },
  { version: 5, ecPerBlock: 24, g1Blocks: 2, g1Data: 43, g2Blocks: 0, g2Data: 0, alignment: [6, 30] },
  { version: 6, ecPerBlock: 16, g1Blocks: 4, g1Data: 27, g2Blocks: 0, g2Data: 0, alignment: [6, 34] },
  {
    version: 7,
    ecPerBlock: 18,
    g1Blocks: 4,
    g1Data: 31,
    g2Blocks: 0,
    g2Data: 0,
    alignment: [6, 22, 38],
  },
  {
    version: 8,
    ecPerBlock: 22,
    g1Blocks: 2,
    g1Data: 38,
    g2Blocks: 2,
    g2Data: 39,
    alignment: [6, 24, 42],
  },
  {
    version: 9,
    ecPerBlock: 22,
    g1Blocks: 3,
    g1Data: 36,
    g2Blocks: 2,
    g2Data: 37,
    alignment: [6, 26, 46],
  },
  {
    version: 10,
    ecPerBlock: 26,
    g1Blocks: 4,
    g1Data: 43,
    g2Blocks: 1,
    g2Data: 44,
    alignment: [6, 28, 50],
  },
  {
    version: 11,
    ecPerBlock: 30,
    g1Blocks: 1,
    g1Data: 50,
    g2Blocks: 4,
    g2Data: 51,
    alignment: [6, 30, 54],
  },
  {
    version: 12,
    ecPerBlock: 22,
    g1Blocks: 6,
    g1Data: 36,
    g2Blocks: 2,
    g2Data: 37,
    alignment: [6, 32, 58],
  },
  {
    version: 13,
    ecPerBlock: 22,
    g1Blocks: 8,
    g1Data: 37,
    g2Blocks: 1,
    g2Data: 38,
    alignment: [6, 34, 62],
  },
  {
    version: 14,
    ecPerBlock: 24,
    g1Blocks: 4,
    g1Data: 40,
    g2Blocks: 5,
    g2Data: 41,
    alignment: [6, 26, 46, 66],
  },
];

// GF(256) log/exp tables with primitive polynomial 0x11d.
const GF_EXP = new Uint8Array(512);
const GF_LOG = new Uint8Array(256);
(() => {
  let x = 1;
  for (let i = 0; i < 255; i++) {
    GF_EXP[i] = x;
    GF_LOG[x] = i;
    x <<= 1;
    if (x & 0x100) {
      x ^= 0x11d;
    }
  }
  for (let i = 255; i < 512; i++) {
    GF_EXP[i] = GF_EXP[i - 255];
  }
})();

function gfMul(a: number, b: number): number {
  if (a === 0 || b === 0) return 0;
  return GF_EXP[GF_LOG[a] + GF_LOG[b]];
}

function rsGeneratorPoly(degree: number): Uint8Array {
  let poly = new Uint8Array([1]);
  for (let i = 0; i < degree; i++) {
    const next = new Uint8Array(poly.length + 1);
    const factor = GF_EXP[i];
    for (let j = 0; j < poly.length; j++) {
      next[j] ^= poly[j];
      next[j + 1] ^= gfMul(poly[j], factor);
    }
    poly = next;
  }
  return poly;
}

function rsComputeEcc(data: Uint8Array, ecCount: number): Uint8Array {
  const gen = rsGeneratorPoly(ecCount);
  const rem = new Uint8Array(ecCount);
  for (let i = 0; i < data.length; i++) {
    const factor = data[i] ^ rem[0];
    rem.copyWithin(0, 1);
    rem[ecCount - 1] = 0;
    if (factor !== 0) {
      for (let j = 0; j < ecCount; j++) {
        rem[j] ^= gfMul(gen[j + 1], factor);
      }
    }
  }
  return rem;
}

function getTotalDataCodewords(spec: VersionSpec): number {
  return spec.g1Blocks * spec.g1Data + spec.g2Blocks * spec.g2Data;
}

function getCharCountBits(version: number): number {
  return version <= 9 ? 8 : 16;
}

function getByteCapacity(spec: VersionSpec): number {
  const countBits = getCharCountBits(spec.version);
  return Math.floor((getTotalDataCodewords(spec) * 8 - 4 - countBits) / 8);
}

function selectVersion(byteLength: number): VersionSpec {
  for (const spec of VERSION_SPECS) {
    if (byteLength <= getByteCapacity(spec)) {
      return spec;
    }
  }
  const maxCapacity = getByteCapacity(VERSION_SPECS[VERSION_SPECS.length - 1]);
  throw new Error(
    `Input length (${byteLength} bytes) exceeds maximum supported QR code capacity (${maxCapacity} bytes).`,
  );
}

function encodeDataCodewords(bytes: Uint8Array, spec: VersionSpec): Uint8Array {
  const totalData = getTotalDataCodewords(spec);
  const data = new Uint8Array(totalData);
  let bitPos = 0;

  const pushBits = (value: number, length: number): void => {
    for (let i = length - 1; i >= 0; i--) {
      if ((value >>> i) & 1) {
        data[bitPos >>> 3] |= 1 << (7 - (bitPos & 7));
      }
      bitPos++;
    }
  };

  // Byte mode indicator (0100) + character count indicator + UTF-8 payload.
  pushBits(0b0100, 4);
  pushBits(bytes.length, getCharCountBits(spec.version));
  for (let i = 0; i < bytes.length; i++) {
    pushBits(bytes[i], 8);
  }

  const maxBits = totalData * 8;
  const terminator = Math.min(4, maxBits - bitPos);
  bitPos += terminator;

  const byteCount = Math.ceil(bitPos / 8);
  // Pad bytes alternating 0xEC, 0x11.
  let padToggle = false;
  for (let i = byteCount; i < totalData; i++) {
    data[i] = padToggle ? 0x11 : 0xec;
    padToggle = !padToggle;
  }

  return data;
}

function interleaveBlocks(data: Uint8Array, spec: VersionSpec): Uint8Array {
  const dataBlocks: Uint8Array[] = [];
  const ecBlocks: Uint8Array[] = [];
  let offset = 0;

  const pushGroup = (count: number, blockSize: number): void => {
    for (let i = 0; i < count; i++) {
      const block = data.slice(offset, offset + blockSize);
      offset += blockSize;
      dataBlocks.push(block);
      ecBlocks.push(rsComputeEcc(block, spec.ecPerBlock));
    }
  };
  pushGroup(spec.g1Blocks, spec.g1Data);
  pushGroup(spec.g2Blocks, spec.g2Data);

  const maxDataLen = spec.g2Blocks > 0 ? spec.g2Data : spec.g1Data;
  const totalLen = data.length + (spec.g1Blocks + spec.g2Blocks) * spec.ecPerBlock;
  const out = new Uint8Array(totalLen);
  let pos = 0;

  for (let col = 0; col < maxDataLen; col++) {
    for (const block of dataBlocks) {
      if (col < block.length) {
        out[pos++] = block[col];
      }
    }
  }
  for (let col = 0; col < spec.ecPerBlock; col++) {
    for (const ec of ecBlocks) {
      out[pos++] = ec[col];
    }
  }
  return out;
}

function bchRemainder(value: number, poly: number, degree: number): number {
  let rem = value << degree;
  for (let i = degree + 6; i >= degree; i--) {
    if ((rem >>> i) & 1) {
      rem ^= poly << (i - degree);
    }
  }
  return rem;
}

function computeFormatBits(maskId: number): number {
  // ECC Level M = 00 (2 bits), followed by 3-bit mask pattern ID.
  const data = maskId & 0x7;
  const ec = bchRemainder(data, 0x537, 10);
  return ((data << 10) | ec) ^ 0x5412;
}

function computeVersionBits(version: number): number {
  const ec = bchRemainder(version, 0x1f25, 12);
  return (version << 12) | ec;
}

function maskPredicate(maskId: number, r: number, c: number): boolean {
  switch (maskId) {
    case 0:
      return (r + c) % 2 === 0;
    case 1:
      return r % 2 === 0;
    case 2:
      return c % 3 === 0;
    case 3:
      return (r + c) % 3 === 0;
    case 4:
      return (Math.floor(r / 2) + Math.floor(c / 3)) % 2 === 0;
    case 5:
      return ((r * c) % 2) + ((r * c) % 3) === 0;
    case 6:
      return (((r * c) % 2) + ((r * c) % 3)) % 2 === 0;
    default:
      return (((r + c) % 2) + ((r * c) % 3)) % 2 === 0;
  }
}

function createBaseMatrix(spec: VersionSpec): { modules: boolean[][]; isFunction: boolean[][] } {
  const size = 17 + spec.version * 4;
  const modules = Array.from({ length: size }, () => Array<boolean>(size).fill(false));
  const isFunction = Array.from({ length: size }, () => Array<boolean>(size).fill(false));

  const setFn = (r: number, c: number, dark: boolean): void => {
    if (r < 0 || c < 0 || r >= size || c >= size) return;
    modules[r][c] = dark;
    isFunction[r][c] = true;
  };

  // Finder patterns + separators.
  const placeFinder = (topR: number, leftC: number): void => {
    for (let dr = -1; dr <= 7; dr++) {
      for (let dc = -1; dc <= 7; dc++) {
        const r = topR + dr;
        const c = leftC + dc;
        if (r < 0 || c < 0 || r >= size || c >= size) continue;
        const inOuter = dr >= 0 && dr <= 6 && dc >= 0 && dc <= 6;
        const isBorder = dr === 0 || dr === 6 || dc === 0 || dc === 6;
        const isCenter = dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4;
        setFn(r, c, inOuter && (isBorder || isCenter));
      }
    }
  };
  placeFinder(0, 0);
  placeFinder(0, size - 7);
  placeFinder(size - 7, 0);

  // Timing patterns.
  for (let i = 8; i < size - 8; i++) {
    setFn(6, i, i % 2 === 0);
    setFn(i, 6, i % 2 === 0);
  }

  // Alignment patterns (skipping overlaps with finder corners).
  const coords = spec.alignment;
  for (let i = 0; i < coords.length; i++) {
    for (let j = 0; j < coords.length; j++) {
      const isCorner =
        (i === 0 && j === 0) ||
        (i === 0 && j === coords.length - 1) ||
        (i === coords.length - 1 && j === 0);
      if (isCorner) continue;
      const cr = coords[i];
      const cc = coords[j];
      for (let dr = -2; dr <= 2; dr++) {
        for (let dc = -2; dc <= 2; dc++) {
          const dist = Math.max(Math.abs(dr), Math.abs(dc));
          setFn(cr + dr, cc + dc, dist !== 1);
        }
      }
    }
  }

  // Reserve format info cells & dark module.
  for (let i = 0; i <= 8; i++) {
    if (i !== 6) {
      if (!isFunction[8][i]) setFn(8, i, false);
      if (!isFunction[i][8]) setFn(i, 8, false);
    }
  }
  for (let i = 0; i < 8; i++) {
    setFn(8, size - 1 - i, false);
    if (i < 7) {
      setFn(size - 1 - i, 8, false);
    }
  }
  setFn(size - 8, 8, true);

  // Version info blocks for V7+.
  if (spec.version >= 7) {
    const versionBits = computeVersionBits(spec.version);
    for (let i = 0; i < 18; i++) {
      const dark = ((versionBits >>> i) & 1) === 1;
      const a = size - 11 + (i % 3);
      const b = Math.floor(i / 3);
      setFn(a, b, dark);
      setFn(b, a, dark);
    }
  }

  return { modules, isFunction };
}

function writeFormatInfo(modules: boolean[][], maskId: number): void {
  const size = modules.length;
  const bits = computeFormatBits(maskId);
  const bit = (i: number): boolean => ((bits >>> i) & 1) === 1;

  // Primary copy around top-left finder: bits 14 down to 0.
  for (let i = 0; i <= 5; i++) modules[8][i] = bit(14 - i);
  modules[8][7] = bit(8);
  modules[8][8] = bit(7);
  modules[7][8] = bit(6);
  for (let i = 0; i <= 5; i++) modules[5 - i][8] = bit(5 - i);

  // Secondary split copy: bits 14..8 bottom-left, bits 7..0 top-right.
  for (let i = 0; i < 7; i++) modules[size - 1 - i][8] = bit(14 - i);
  for (let i = 0; i < 8; i++) modules[8][size - 8 + i] = bit(7 - i);
}

function placeDataModules(
  modules: boolean[][],
  isFunction: boolean[][],
  codewords: Uint8Array,
): void {
  const size = modules.length;
  let bitIdx = 0;
  const totalBits = codewords.length * 8;
  let upward = true;

  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) {
      right = 5;
    }
    for (let step = 0; step < size; step++) {
      const r = upward ? size - 1 - step : step;
      for (let dc = 0; dc < 2; dc++) {
        const c = right - dc;
        if (isFunction[r][c]) continue;
        let dark = false;
        if (bitIdx < totalBits) {
          dark = ((codewords[bitIdx >>> 3] >>> (7 - (bitIdx & 7))) & 1) === 1;
          bitIdx++;
        }
        modules[r][c] = dark;
      }
    }
    upward = !upward;
  }
}

function evaluatePenalty(modules: boolean[][]): number {
  const size = modules.length;
  let penalty = 0;

  // Rule 1: runs of 5+ identical modules in rows and columns.
  const lineRunPenalty = (isRow: boolean, idx: number): number => {
    let score = 0;
    let runColor = isRow ? modules[idx][0] : modules[0][idx];
    let runLen = 1;
    for (let pos = 1; pos < size; pos++) {
      const val = isRow ? modules[idx][pos] : modules[pos][idx];
      if (val === runColor) {
        runLen++;
      } else {
        if (runLen >= 5) score += 3 + (runLen - 5);
        runColor = val;
        runLen = 1;
      }
    }
    if (runLen >= 5) score += 3 + (runLen - 5);
    return score;
  };
  for (let i = 0; i < size; i++) {
    penalty += lineRunPenalty(true, i) + lineRunPenalty(false, i);
  }

  // Rule 2: 2x2 blocks of identical modules.
  for (let r = 0; r < size - 1; r++) {
    for (let c = 0; c < size - 1; c++) {
      const v = modules[r][c];
      if (v === modules[r][c + 1] && v === modules[r + 1][c] && v === modules[r + 1][c + 1]) {
        penalty += 3;
      }
    }
  }

  // Rule 3: finder-like patterns (1:1:3:1:1 with 4 light modules on either side).
  const checkFinderLike = (isRow: boolean, idx: number): number => {
    let count = 0;
    for (let start = 0; start <= size - 11; start++) {
      const get = (off: number): boolean =>
        isRow ? modules[idx][start + off] : modules[start + off][idx];
      const core =
        get(0) && !get(1) && get(2) && get(3) && get(4) && !get(5) && get(6);
      if (core) {
        const leftLight = !get(7) && !get(8) && !get(9) && !get(10);
        if (leftLight) count += 40;
      }
      const tailCore =
        !get(0) && !get(1) && !get(2) && !get(3) && get(4) && !get(5) && get(6) && get(7) && get(8) && !get(9) && get(10);
      if (tailCore) count += 40;
    }
    return count;
  };
  for (let i = 0; i < size; i++) {
    penalty += checkFinderLike(true, i) + checkFinderLike(false, i);
  }

  // Rule 4: balance of dark vs light modules.
  let darkCount = 0;
  for (let r = 0; r < size; r++) {
    for (let c = 0; c < size; c++) {
      if (modules[r][c]) darkCount++;
    }
  }
  const total = size * size;
  const pct = (darkCount * 100) / total;
  penalty += Math.floor(Math.abs(pct - 50) / 5) * 10;

  return penalty;
}

/**
 * Generates an ISO/IEC 18004 Byte-mode QR code matrix (boolean[][], true = dark module)
 * using Error Correction Level M across Versions 1–14.
 */
export function generateQrMatrix(text: string): boolean[][] {
  const bytes = new TextEncoder().encode(text);
  const spec = selectVersion(bytes.length);
  const dataCodewords = encodeDataCodewords(bytes, spec);
  const allCodewords = interleaveBlocks(dataCodewords, spec);

  const { modules: base, isFunction } = createBaseMatrix(spec);
  placeDataModules(base, isFunction, allCodewords);

  let bestPenalty = Number.POSITIVE_INFINITY;
  let bestMatrix: boolean[][] = base;

  for (let maskId = 0; maskId < 8; maskId++) {
    const candidate = base.map((row, r) =>
      row.map((val, c) => (!isFunction[r][c] && maskPredicate(maskId, r, c) ? !val : val)),
    );
    writeFormatInfo(candidate, maskId);
    const penalty = evaluatePenalty(candidate);
    if (penalty < bestPenalty) {
      bestPenalty = penalty;
      bestMatrix = candidate;
    }
  }

  return bestMatrix;
}

/**
 * Generates compact SVG path data (with a standard 4-module quiet zone) for rendering
 * a QR code as a single crisp inline `<svg><path .../></svg>`.
 */
export function generateQrSvgData(text: string, quietZone = 4): QrSvgData {
  const matrix = generateQrMatrix(text);
  const n = matrix.length;
  const total = n + quietZone * 2;
  const segments: string[] = [];

  for (let r = 0; r < n; r++) {
    const row = matrix[r];
    let c = 0;
    while (c < n) {
      if (!row[c]) {
        c++;
        continue;
      }
      const start = c;
      while (c < n && row[c]) {
        c++;
      }
      const len = c - start;
      segments.push(`M${start + quietZone} ${r + quietZone}h${len}v1h-${len}z`);
    }
  }

  return {
    size: total,
    viewBox: `0 0 ${total} ${total}`,
    pathD: segments.join(''),
  };
}
