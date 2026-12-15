// Zero-dependency ISO/IEC 18004 QR Code generator (Byte mode, ECC Level M, Versions 1-10).

interface VersionSpec {
  version: number;
  size: number;
  ecPerBlock: number;
  blocks: [number, number][]; // [blockCount, dataCodewordsPerBlock]
  alignment: number[];
}

const VERSIONS_M: VersionSpec[] = [
  { version: 1, size: 21, ecPerBlock: 10, blocks: [[1, 16]], alignment: [] },
  { version: 2, size: 25, ecPerBlock: 16, blocks: [[1, 28]], alignment: [6, 18] },
  { version: 3, size: 29, ecPerBlock: 26, blocks: [[1, 44]], alignment: [6, 22] },
  { version: 4, size: 33, ecPerBlock: 18, blocks: [[2, 32]], alignment: [6, 26] },
  { version: 5, size: 37, ecPerBlock: 24, blocks: [[2, 43]], alignment: [6, 30] },
  { version: 6, size: 41, ecPerBlock: 16, blocks: [[4, 27]], alignment: [6, 34] },
  { version: 7, size: 45, ecPerBlock: 18, blocks: [[4, 31]], alignment: [6, 22, 38] },
  { version: 8, size: 49, ecPerBlock: 22, blocks: [[2, 38], [2, 39]], alignment: [6, 24, 42] },
  { version: 9, size: 53, ecPerBlock: 22, blocks: [[3, 36], [2, 37]], alignment: [6, 26, 46] },
  { version: 10, size: 57, ecPerBlock: 26, blocks: [[4, 43], [1, 44]], alignment: [6, 28, 50] }
];

const GF_EXP = new Uint8Array(512);
const GF_LOG = new Uint8Array(256);
{
  let x = 1;
  for (let i = 0; i < 255; i++) {
    GF_EXP[i] = x;
    GF_LOG[x] = i;
    x <<= 1;
    if (x & 0x100) x ^= 0x11d;
  }
  for (let i = 255; i < 512; i++) {
    GF_EXP[i] = GF_EXP[i - 255];
  }
}

function gfMul(a: number, b: number): number {
  if (a === 0 || b === 0) return 0;
  return GF_EXP[GF_LOG[a] + GF_LOG[b]];
}

const rsGenCache = new Map<number, Uint8Array>();

function rsGeneratorPoly(degree: number): Uint8Array {
  const cached = rsGenCache.get(degree);
  if (cached) return cached;
  let poly = new Uint8Array([1]);
  for (let i = 0; i < degree; i++) {
    const next = new Uint8Array(poly.length + 1);
    const root = GF_EXP[i];
    for (let j = 0; j < poly.length; j++) {
      next[j] ^= poly[j];
      next[j + 1] ^= gfMul(poly[j], root);
    }
    poly = next;
  }
  rsGenCache.set(degree, poly);
  return poly;
}

function rsComputeEcc(data: Uint8Array, ecLen: number): Uint8Array {
  const gen = rsGeneratorPoly(ecLen);
  const rem = new Uint8Array(ecLen);
  for (let i = 0; i < data.length; i++) {
    const factor = data[i] ^ rem[0];
    rem.copyWithin(0, 1);
    rem[ecLen - 1] = 0;
    if (factor !== 0) {
      for (let j = 0; j < ecLen; j++) {
        rem[j] ^= gfMul(gen[j + 1], factor);
      }
    }
  }
  return rem;
}

function dataCapacityBytes(spec: VersionSpec): number {
  let total = 0;
  for (const [count, words] of spec.blocks) total += count * words;
  return total;
}

function selectVersion(byteLen: number): VersionSpec {
  for (const spec of VERSIONS_M) {
    const countBits = spec.version >= 10 ? 16 : 8;
    const totalBits = dataCapacityBytes(spec) * 8;
    if (4 + countBits + byteLen * 8 <= totalBits) {
      return spec;
    }
  }
  throw new Error(`QR payload too long (${byteLen} bytes; max 213 bytes for ECC M v10)`);
}

function encodeDataCodewords(bytes: Uint8Array, spec: VersionSpec): Uint8Array {
  const totalBytes = dataCapacityBytes(spec);
  const bits: number[] = [];
  const pushBits = (val: number, len: number) => {
    for (let i = len - 1; i >= 0; i--) {
      bits.push((val >>> i) & 1);
    }
  };

  pushBits(0b0100, 4); // Byte mode
  pushBits(bytes.length, spec.version >= 10 ? 16 : 8);
  for (let i = 0; i < bytes.length; i++) {
    pushBits(bytes[i], 8);
  }

  const maxBits = totalBytes * 8;
  const termLen = Math.min(4, maxBits - bits.length);
  for (let i = 0; i < termLen; i++) bits.push(0);
  while (bits.length % 8 !== 0) bits.push(0);

  const out = new Uint8Array(totalBytes);
  let byteIdx = 0;
  for (let i = 0; i < bits.length; i += 8) {
    let b = 0;
    for (let j = 0; j < 8; j++) b = (b << 1) | bits[i + j];
    out[byteIdx++] = b;
  }

  let padToggle = 0;
  while (byteIdx < totalBytes) {
    out[byteIdx++] = padToggle === 0 ? 0xec : 0x11;
    padToggle ^= 1;
  }
  return out;
}

function buildFinalCodewords(data: Uint8Array, spec: VersionSpec): Uint8Array {
  const dataBlocks: Uint8Array[] = [];
  const ecBlocks: Uint8Array[] = [];
  let offset = 0;
  let maxDataLen = 0;

  for (const [count, words] of spec.blocks) {
    maxDataLen = Math.max(maxDataLen, words);
    for (let i = 0; i < count; i++) {
      const slice = data.subarray(offset, offset + words);
      offset += words;
      dataBlocks.push(slice);
      ecBlocks.push(rsComputeEcc(slice, spec.ecPerBlock));
    }
  }

  const totalLen = data.length + dataBlocks.length * spec.ecPerBlock;
  const out = new Uint8Array(totalLen);
  let pos = 0;
  for (let i = 0; i < maxDataLen; i++) {
    for (const blk of dataBlocks) {
      if (i < blk.length) out[pos++] = blk[i];
    }
  }
  for (let i = 0; i < spec.ecPerBlock; i++) {
    for (const blk of ecBlocks) {
      out[pos++] = blk[i];
    }
  }
  return out;
}

function computeFormatBitsM(mask: number): number {
  // ECC Level M indicator = 00
  const data = mask & 0x7;
  let rem = data << 10;
  for (let i = 14; i >= 10; i--) {
    if ((rem >>> i) & 1) rem ^= 0x537 << (i - 10);
  }
  return ((data << 10) | rem) ^ 0x5412;
}

function computeVersionBits(version: number): number {
  let rem = version << 12;
  for (let i = 17; i >= 12; i--) {
    if ((rem >>> i) & 1) rem ^= 0x1f25 << (i - 12);
  }
  return (version << 12) | rem;
}

function maskMatches(mask: number, r: number, c: number): boolean {
  switch (mask) {
    case 0: return (r + c) % 2 === 0;
    case 1: return r % 2 === 0;
    case 2: return c % 3 === 0;
    case 3: return (r + c) % 3 === 0;
    case 4: return (Math.floor(r / 2) + Math.floor(c / 3)) % 2 === 0;
    case 5: return ((r * c) % 2) + ((r * c) % 3) === 0;
    case 6: return (((r * c) % 2) + ((r * c) % 3)) % 2 === 0;
    case 7: return (((r + c) % 2) + ((r * c) % 3)) % 2 === 0;
    default: return false;
  }
}

function writeFormat(grid: Uint8Array, size: number, mask: number): void {
  const bits = computeFormatBitsM(mask);
  const bit = (i: number) => (bits >>> i) & 1;

  // Top-left around finder (bits 14..0)
  for (let i = 0; i <= 5; i++) grid[8 * size + i] = bit(14 - i);
  grid[8 * size + 7] = bit(8);
  grid[8 * size + 8] = bit(7);
  grid[7 * size + 8] = bit(6);
  for (let i = 0; i <= 5; i++) grid[(5 - i) * size + 8] = bit(5 - i);

  // Bottom-left (bits 14..8) & Top-right (bits 7..0)
  for (let i = 0; i < 7; i++) grid[(size - 1 - i) * size + 8] = bit(14 - i);
  for (let i = 0; i < 8; i++) grid[8 * size + (size - 8 + i)] = bit(7 - i);

  // Fixed dark module
  grid[(size - 8) * size + 8] = 1;
}

function penaltyScore(grid: Uint8Array, size: number): number {
  let score = 0;

  // Rule 1: 5+ same-color consecutive modules in rows and columns
  for (let r = 0; r < size; r++) {
    let runVal = grid[r * size];
    let runLen = 1;
    for (let c = 1; c < size; c++) {
      const v = grid[r * size + c];
      if (v === runVal) {
        runLen++;
      } else {
        if (runLen >= 5) score += 3 + (runLen - 5);
        runVal = v;
        runLen = 1;
      }
    }
    if (runLen >= 5) score += 3 + (runLen - 5);
  }
  for (let c = 0; c < size; c++) {
    let runVal = grid[c];
    let runLen = 1;
    for (let r = 1; r < size; r++) {
      const v = grid[r * size + c];
      if (v === runVal) {
        runLen++;
      } else {
        if (runLen >= 5) score += 3 + (runLen - 5);
        runVal = v;
        runLen = 1;
      }
    }
    if (runLen >= 5) score += 3 + (runLen - 5);
  }

  // Rule 2: 2x2 same-color blocks
  for (let r = 0; r < size - 1; r++) {
    const row = r * size;
    const nextRow = (r + 1) * size;
    for (let c = 0; c < size - 1; c++) {
      const v = grid[row + c];
      if (v === grid[row + c + 1] && v === grid[nextRow + c] && v === grid[nextRow + c + 1]) {
        score += 3;
      }
    }
  }

  // Rule 3: Finder-like 1:1:3:1:1 patterns with 4-module quiet zone
  const matchFinderPattern = (get: (idx: number) => number, start: number) => {
    const a =
      get(start) === 1 &&
      get(start + 1) === 0 &&
      get(start + 2) === 1 &&
      get(start + 3) === 1 &&
      get(start + 4) === 1 &&
      get(start + 5) === 0 &&
      get(start + 6) === 1 &&
      get(start + 7) === 0 &&
      get(start + 8) === 0 &&
      get(start + 9) === 0 &&
      get(start + 10) === 0;
    const b =
      get(start) === 0 &&
      get(start + 1) === 0 &&
      get(start + 2) === 0 &&
      get(start + 3) === 0 &&
      get(start + 4) === 1 &&
      get(start + 5) === 0 &&
      get(start + 6) === 1 &&
      get(start + 7) === 1 &&
      get(start + 8) === 1 &&
      get(start + 9) === 0 &&
      get(start + 10) === 1;
    return a || b;
  };
  for (let r = 0; r < size; r++) {
    const base = r * size;
    for (let c = 0; c <= size - 11; c++) {
      if (matchFinderPattern((i) => grid[base + i], c)) score += 40;
    }
  }
  for (let c = 0; c < size; c++) {
    for (let r = 0; r <= size - 11; r++) {
      if (matchFinderPattern((i) => grid[i * size + c], r)) score += 40;
    }
  }

  // Rule 4: Dark/light balance
  let dark = 0;
  for (let i = 0; i < grid.length; i++) dark += grid[i];
  const pct = (dark * 100) / grid.length;
  score += Math.floor(Math.abs(pct - 50) / 5) * 10;
  return score;
}

export interface QrSvgData {
  version: number;
  size: number;
  quietZone: number;
  viewBoxSize: number;
  path: string;
  modules: Uint8Array;
}

export function generateQrCode(text: string, quietZone = 4): QrSvgData {
  const bytes = new TextEncoder().encode(text);
  const spec = selectVersion(bytes.length);
  const size = spec.size;
  const grid = new Uint8Array(size * size);
  const reserved = new Uint8Array(size * size);

  const setFn = (r: number, c: number, dark: boolean) => {
    if (r < 0 || c < 0 || r >= size || c >= size) return;
    grid[r * size + c] = dark ? 1 : 0;
    reserved[r * size + c] = 1;
  };

  // Finder patterns + separators
  const drawFinder = (top: number, left: number) => {
    for (let dr = -1; dr <= 7; dr++) {
      for (let dc = -1; dc <= 7; dc++) {
        const r = top + dr;
        const c = left + dc;
        if (r < 0 || c < 0 || r >= size || c >= size) continue;
        const inBorder = dr === 0 || dr === 6 || dc === 0 || dc === 6;
        const inCore = dr >= 2 && dr <= 4 && dc >= 2 && dc <= 4;
        const inSep = dr === -1 || dr === 7 || dc === -1 || dc === 7;
        setFn(r, c, !inSep && (inBorder || inCore));
      }
    }
  };
  drawFinder(0, 0);
  drawFinder(0, size - 7);
  drawFinder(size - 7, 0);

  // From version 7, alignment patterns also occupy the timing lines.
  const centers = spec.alignment;
  for (const cr of centers) {
    for (const cc of centers) {
      if (reserved[cr * size + cc]) continue;
      for (let dr = -2; dr <= 2; dr++) {
        for (let dc = -2; dc <= 2; dc++) {
          const dist = Math.max(Math.abs(dr), Math.abs(dc));
          setFn(cr + dr, cc + dc, dist === 2 || dist === 0);
        }
      }
    }
  }

  for (let i = 8; i < size - 8; i++) {
    const dark = i % 2 === 0;
    if (!reserved[6 * size + i]) setFn(6, i, dark);
    if (!reserved[i * size + 6]) setFn(i, 6, dark);
  }

  // Reserve format info strips + fixed dark module
  for (let i = 0; i < 9; i++) {
    if (!reserved[8 * size + i]) setFn(8, i, false);
    if (!reserved[i * size + 8]) setFn(i, 8, false);
  }
  for (let i = 0; i < 8; i++) {
    setFn(8, size - 8 + i, false);
    setFn(size - 8 + i, 8, false);
  }
  setFn(size - 8, 8, true);

  // Version info blocks (versions 7..10)
  if (spec.version >= 7) {
    const vBits = computeVersionBits(spec.version);
    for (let i = 0; i < 18; i++) {
      const dark = Boolean((vBits >>> i) & 1);
      const a = Math.floor(i / 3);
      const b = size - 11 + (i % 3);
      setFn(a, b, dark);
      setFn(b, a, dark);
    }
  }

  // Zigzag placement of interleaved data + EC bits
  const dataCodewords = encodeDataCodewords(bytes, spec);
  const codewords = buildFinalCodewords(dataCodewords, spec);
  let bitIdx = 0;
  const totalDataBits = codewords.length * 8;
  let upward = true;

  for (let rightCol = size - 1; rightCol >= 1; rightCol -= 2) {
    if (rightCol === 6) rightCol = 5;
    for (let step = 0; step < size; step++) {
      const r = upward ? size - 1 - step : step;
      for (let dc = 0; dc < 2; dc++) {
        const c = rightCol - dc;
        if (reserved[r * size + c]) continue;
        let dark = 0;
        if (bitIdx < totalDataBits) {
          dark = (codewords[bitIdx >>> 3] >>> (7 - (bitIdx & 7))) & 1;
          bitIdx++;
        }
        grid[r * size + c] = dark;
      }
    }
    upward = !upward;
  }

  // Choose optimal mask 0..7
  let bestMask = 0;
  let bestScore = Infinity;
  let bestGrid = grid;

  for (let mask = 0; mask < 8; mask++) {
    const candidate = grid.slice();
    for (let r = 0; r < size; r++) {
      for (let c = 0; c < size; c++) {
        const idx = r * size + c;
        if (!reserved[idx] && maskMatches(mask, r, c)) {
          candidate[idx] ^= 1;
        }
      }
    }
    writeFormat(candidate, size, mask);
    const sc = penaltyScore(candidate, size);
    if (sc < bestScore) {
      bestScore = sc;
      bestMask = mask;
      bestGrid = candidate;
    }
  }

  // Runtime guard verifying expected square matrix & finder sanity
  if (bestGrid.length !== size * size || bestGrid[0] !== 1 || bestGrid[(size - 8) * size + 8] !== 1) {
    throw new Error(`QR matrix invariant failed (v${spec.version}, mask ${bestMask})`);
  }

  const cmds: string[] = [];
  for (let r = 0; r < size; r++) {
    let c = 0;
    while (c < size) {
      if (bestGrid[r * size + c] === 1) {
        const start = c;
        while (c < size && bestGrid[r * size + c] === 1) c++;
        cmds.push(`M${start + quietZone} ${r + quietZone}h${c - start}v1h-${c - start}z`);
      } else {
        c++;
      }
    }
  }

  return {
    version: spec.version,
    size,
    quietZone,
    viewBoxSize: size + quietZone * 2,
    path: cmds.join(''),
    modules: bestGrid
  };
}
