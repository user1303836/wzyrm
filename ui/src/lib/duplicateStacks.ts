import type { Attachment } from './types';
import { dayHeaderHeight, layoutDays, packSheet, type Rect, type SheetPreferences } from './contactSheet.ts';
import { localYMDFromISO } from './dateFilter.ts';
import { formatDateDivider } from './format.ts';

type Tile = { key: string; att?: Attachment };
type Signature = { hash: bigint; hex: string; sparse: boolean; ratio: number; colors: number[] };
export type ImageSignatures = Map<string, Signature>;

function blob(att?: Attachment) {
  return att?.kind === 'image' ? att.blob_hash?.trim().toLowerCase() : undefined;
}

export function imageKey(file: Attachment) {
  return blob(file) || 'id:' + file.id;
}

function bits(value: bigint, limit = 64) {
  let count = 0;
  while (value && count < limit) {
    value &= value - 1n;
    count++;
  }
  return count;
}

export function imageSignature(file: Attachment): Signature | undefined {
  const raw = file.metadata?.dhash;
  if (typeof raw !== 'string' || !/^[a-f\d]{16}$/i.test(raw)) return;
  const hex = raw.toLowerCase();
  const hash = BigInt('0x' + hex);
  const ones = bits(hash);
  const swatches = file.metadata?.dominant_colors;
  const colors = Array.isArray(swatches) ? swatches.slice(0, 5)
    .filter(s => typeof s === 'string' && /^#[\da-f]{6}$/i.test(s))
    .map(s => parseInt(s.slice(1), 16)) : [];
  const ratio = file.width && file.height && file.width > 0 && file.height > 0 ? file.width / file.height : 0;
  return { hash, hex, sparse: ones < 8 || ones > 56, ratio, colors };
}

export function imageSignatures(tiles: readonly Tile[], cached?: ImageSignatures) {
  const signatures: ImageSignatures = new Map();
  for (const { att } of tiles) {
    if (att?.kind !== 'image') continue;
    const key = imageKey(att);
    const value = imageSignature(att);
    const previous = signatures.get(key);
    if (value && (!previous || (!previous.colors.length && value.colors.length))) signatures.set(key, value);
    else if (!previous && cached?.has(key)) signatures.set(key, cached.get(key)!);
  }
  return signatures;
}

function similarColors(a: number[], b: number[], tolerance: number) {
  for (let i = 0; i < Math.min(2, a.length); i++) {
    const c = a[i];
    if (!b.some(d => {
      const red = (c >> 16) - (d >> 16);
      const green = ((c >> 8) & 255) - ((d >> 8) & 255);
      const blue = (c & 255) - (d & 255);
      return red * red + green * green + blue * blue <= tolerance * tolerance;
    })) return false;
  }
  return true;
}

function near(a: Signature, b: Signature) {
  const distance = bits(a.hash ^ b.hash, 7);
  if (distance > 6) return false;
  const dimensions = a.ratio && b.ratio;
  if (dimensions && Math.max(a.ratio, b.ratio) > Math.min(a.ratio, b.ratio) * 1.1) return false;
  const colors = Math.min(a.colors.length, b.colors.length);
  // Solid colors can have identical dHashes. Small crops need stronger evidence than a re-save.
  const sparse = a.sparse || b.sparse;
  if (sparse && (distance || !dimensions || !colors)) return false;
  if (distance > 4 && (!dimensions || colors < 2)) return false;
  const tolerance = sparse ? 10 : 48;
  return !colors || (similarColors(a.colors, b.colors, tolerance) && similarColors(b.colors, a.colors, tolerance));
}

function betterCover(candidate: Attachment, current: Attachment) {
  if (!!candidate.source_offline !== !!current.source_offline) return !candidate.source_offline;
  const area = (file: Attachment) => (file.width || 0) * (file.height || 0);
  return area(candidate) > area(current) ||
    (area(candidate) === area(current) && Date.parse(candidate.created_at) > Date.parse(current.created_at));
}

export function duplicateStacks<T extends Tile>(tiles: readonly T[], signatures = imageSignatures(tiles)): T[][] {
  type Group = { tiles: T[]; signatures: Signature[] };
  const groups: Group[] = [];
  const exact = new Map<string, Group>();
  const profiles = new Map<string, Group>();
  const index = new Map<string, Group[]>();
  function bucket(key: string) {
    if (!index.has(key)) index.set(key, []);
    return index.get(key)!;
  }
  function lookup(value: Signature) {
    if (value.sparse) return [bucket(value.hex)];
    // Six changed bits leave at least one of seven disjoint bands intact.
    return Array.from({ length: 7 }, (_, j) => bucket(j + ':' + value.hex.slice(2 * j, j === 6 ? 16 : 2 * j + 2)));
  }
  for (const tile of tiles) {
    const att = tile.att;
    const id = blob(att);
    let group = id ? exact.get(id) : undefined;
    if (!group) {
      const known = att?.kind === 'image' ? signatures.get(imageKey(att)) : undefined;
      const value = known?.sparse && (!known.ratio || !known.colors.length) ? undefined : known;
      const profile = value && `${value.hex}/${value.ratio}/${value.colors}`;
      if (profile) group = profiles.get(profile);
      const buckets = value && !group ? lookup(value) : [];
      if (value && !group) {
        // Every pair must match. A late intermediate image cannot join two unrelated stacks.
        const candidates = value.sparse ? buckets[0] : new Set(buckets.flat());
        for (const candidate of candidates) {
          if (candidate.signatures.every(other => near(value, other))) {
            group = candidate;
            group.signatures.push(value);
            break;
          }
        }
      }
      if (!group) {
        group = { tiles: [], signatures: value ? [value] : [] };
        groups.push(group);
        for (const bucket of buckets) bucket.push(group);
      }
      if (profile) profiles.set(profile, group);
      if (id) exact.set(id, group);
    }
    group.tiles.push(tile);
  }

  return groups.map(({ tiles }) => {
    if (tiles.length < 2) return tiles;
    const cover = tiles.reduce((lead, tile, i) => betterCover(tile.att!, tiles[lead].att!) ? i : lead, 0);
    if (cover) tiles.unshift(...tiles.splice(cover, 1));
    return tiles;
  });
}

export type ImageStack = { lead: string; keys: string[]; files: Attachment[]; exact: boolean; compare: Attachment };
export type Stacked<T> = T & { stack?: ImageStack; position?: number; copyOf?: number };
type Day<T> = { key: string; label: string; count: number; tiles: Stacked<T>[] };
type Frame = Rect & { stack: ImageStack };
export const stackHeaderHeight = 38;

function packRun(run: Stacked<Tile>[], width: number, prefs: SheetPreferences) {
  const dimensions = run.map(({ att, stack }) => {
    if (!stack || !att?.width || !att.height) return att;
    // Panoramas and scrolling screenshots still need room for the stack controls.
    const ratio = Math.max(110 / prefs.size, Math.min(3.5, width / 110, att.width / att.height));
    return { width: ratio, height: 1 };
  });
  const boxes = packSheet(dimensions, width, prefs);
  if (prefs.layout === 'justified') {
    for (let start = 0; start < boxes.length;) {
      let end = start + 1;
      while (end < boxes.length && boxes[end].y === boxes[start].y) end++;
      if (boxes.slice(start, end).some((box, i) => run[start + i].stack && (box.width < 86 || box.height < 86))) {
        const row = packSheet(dimensions.slice(start, end), width, { ...prefs, layout: 'square' });
        boxes.splice(start, row.length, ...row);
      }
      start = end;
    }
  }
  return boxes;
}

export function stackDays<T extends Tile & { item: { created_at: string } }>(
  tiles: T[], groupByDate: boolean, stacking: boolean,
  signatures = stacking ? imageSignatures(tiles) : undefined
) {
  const byDay = new Map<string, T[]>();
  for (const tile of tiles) {
    const key = groupByDate ? localYMDFromISO(tile.item.created_at) : 'all';
    if (!byDay.has(key)) byDay.set(key, []);
    byDay.get(key)!.push(tile);
  }
  let stackCount = 0;
  const days: Day<T>[] = [];
  for (const [key, originals] of byDay) {
    const label = groupByDate ? formatDateDivider(originals[0].item.created_at) : '';
    const members: Stacked<T>[] = [];
    if (stacking) {
      for (const cluster of duplicateStacks(originals, signatures)) {
        if (cluster.length === 1) {
          members.push(cluster[0]);
          continue;
        }
        stackCount++;
        const files = cluster.map(tile => tile.att!);
        const hashes = files.map(blob);
        const other = files.find((_, i) => i && (!hashes[0] || hashes[0] !== hashes[i]));
        const stack = {
          lead: cluster[0].key, keys: cluster.map(tile => tile.key), files,
          exact: !other, compare: other ?? files[1]
        };
        const copies = new Map<string, number>();
        cluster.forEach((tile, position) => {
          const hash = hashes[position];
          const copyOf = hash && !stack.exact ? copies.get(hash) : undefined;
          if (hash && !copies.has(hash)) copies.set(hash, position);
          members.push({ ...tile, stack, position, copyOf });
        });
      }
    }
    days.push({ key, label, count: originals.length, tiles: stacking ? members : originals });
  }
  return { days, stackCount };
}

export function layoutStacks<T extends Tile>(
  { days, stackCount }: { days: Day<T>[]; stackCount: number }, collapsed: Set<string>, expanded: Set<string>,
  width: number, prefs: SheetPreferences
) {
  if (!stackCount) {
    const sheet = layoutDays(days, collapsed, width, prefs);
    return { ...sheet, groups: sheet.groups.map(group => ({ ...group, frames: [] as Frame[] })) };
  }

  let top = 0;
  const groups = days.map(day => {
    const start = top;
    if (prefs.groupByDate) top += dayHeaderHeight;
    const frames: Frame[] = [];
    const cells: (Rect & { tile: Stacked<T>; file?: Attachment })[] = [];
    function pack(run: Stacked<T>[], stack?: ImageStack) {
      if (!run.length || width <= 0) return;
      const inset = stack ? 8 : 0;
      const available = width - 2 * inset;
      const gap = prefs.spacing === 'tight' ? 4 : 12;
      const boxes = packRun(run, available, prefs);
      const y = top;
      if (stack) top += stackHeaderHeight;
      let x = inset, rowTop = top;
      for (const [i, box] of boxes.entries()) {
        const tile = run[i];
        if (i && box.x === 0) {
          rowTop = top + gap;
          x = inset;
        }
        // A stack or a short run next to it can otherwise become a screen-high justified tile.
        const scale = prefs.layout === 'justified' ? Math.min(1, prefs.size * 1.5 / box.height) : 1;
        const height = box.height * scale;
        cells.push({ tile, file: tile.att, x, y: rowTop, width: box.width * scale, height });
        x += box.width * scale + gap;
        top = rowTop + height;
      }
      if (stack) {
        top += inset;
        frames.push({ x: 0, y, width, height: top - y, stack });
      }
      top += 8;
    }

    if (!prefs.groupByDate || !collapsed.has(day.key)) {
      let run: Stacked<T>[] = [];
      for (let i = 0; i < day.tiles.length;) {
        const tile = day.tiles[i];
        const stack = tile.stack;
        if (stack && stack.keys.some(key => expanded.has(key))) {
          pack(run);
          run = [];
          pack(day.tiles.slice(i, i + stack.files.length), stack);
        } else run.push(tile);
        i += stack?.files.length ?? 1;
      }
      pack(run);
    }
    return { ...day, top: start, height: top - start, frames, cells };
  });
  return { groups, cells: groups.flatMap(group => group.cells), height: top };
}
