import type { Attachment, GridDensity, SavedViewState } from './types';

export interface SheetPreferences {
  layout: 'square' | 'justified';
  spacing: 'tight' | 'comfortable';
  size: number;
  groupByDate: boolean;
  stackDuplicates: boolean;
}

export const minSize = 110;
export const maxSize = 340;
export const sheetStorageKey = (library: string | null) => `wzyrm_contact_sheet_v1:${library ?? 'local'}`;

export function sheetPreferences(raw: string | null, density: GridDensity = 'standard', view?: SavedViewState): SheetPreferences {
  let local: Partial<SheetPreferences> = {};
  try { local = JSON.parse(raw || '{}') ?? {}; } catch {}
  const fallback = { compact: 130, standard: 200, large: 270 }[density];
  const size = view?.tile_size ?? local.size;
  return {
    layout: (view?.contact_layout ?? local.layout) === 'justified' ? 'justified' : 'square',
    spacing: (view?.contact_spacing ?? local.spacing) === 'comfortable' ? 'comfortable' : 'tight',
    size: typeof size === 'number' && Number.isFinite(size)
      ? Math.min(maxSize, Math.max(minSize, Math.round(size))) : fallback,
    groupByDate: (view?.group_by_date ?? local.groupByDate) !== false,
    stackDuplicates: (view?.stack_duplicates ?? local.stackDuplicates) === true
  };
}

export interface Rect { x: number; y: number; width: number; height: number }
type Dimensions = { width?: number; height?: number } | undefined;

function aspect(dimensions: Dimensions) {
  const { width, height } = dimensions ?? {};
  if (!width || !height || width <= 0 || height <= 0) return 1;
  const ratio = width / height;
  return Number.isFinite(ratio) && ratio > 0 ? ratio : 1;
}

// Size the horizontal strip against the tile, then translate by the frame center within the strip.
export function spriteCover(dims: { w: number; h: number } | undefined, cols: number, index: number, tileRatio: number) {
  const frameRatio = dims ? dims.w / cols / dims.h : 0;
  const ratio = frameRatio / tileRatio;
  if (!Number.isFinite(ratio) || ratio <= 0) return { widthPct: 0, heightPct: 0, centerPct: 0 };
  return {
    widthPct: cols * Math.max(1, ratio) * 100,
    heightPct: Math.max(1, 1 / ratio) * 100,
    centerPct: (index + 0.5) / cols * 100
  };
}

// Choose line breaks for the whole day. An isolated last photo can otherwise grow to several screens.
function rowEnds(ratios: number[], width: number, target: number, gap: number) {
  const cost = new Array<number>(ratios.length + 1).fill(Infinity);
  const ends = new Array<number>(ratios.length);
  cost[ratios.length] = 0;
  for (let start = ratios.length - 1; start >= 0; start--) {
    let sum = 0;
    for (let end = start; end < ratios.length; end++) {
      sum += ratios[end];
      const height = (width - (end - start) * gap) / sum;
      if (height <= 0) break;
      const score = cost[end + 1] + (end - start + 1) * Math.log(height / target) ** 2;
      if (score < cost[start]) {
        cost[start] = score;
        ends[start] = end + 1;
      }
      if (height < target / 2) break;
    }
  }
  return ends;
}

export function packSheet(files: Dimensions[], width: number, prefs: SheetPreferences): Rect[] {
  if (!files.length || !Number.isFinite(width) || width <= 0) return [];
  const gap = prefs.spacing === 'tight' ? 4 : 12;
  if (prefs.layout === 'square') {
    const columns = Math.max(1, Math.round((width + gap) / (prefs.size + gap)));
    const side = (width + gap) / columns - gap;
    return files.map((_, i) => ({
      x: (i % columns) * (side + gap), y: Math.floor(i / columns) * (side + gap),
      width: side, height: side
    }));
  }

  const ratios = files.map(aspect);
  const ends = rowEnds(ratios, width, prefs.size, gap);
  const cells: Rect[] = [];
  let y = 0;
  for (let start = 0; start < ratios.length; start = ends[start]) {
    const end = ends[start];
    const sum = ratios.slice(start, end).reduce((a, b) => a + b);
    const height = (width - (end - start - 1) * gap) / sum;
    let x = 0;
    for (let i = start; i < end; i++) {
      const w = i === end - 1 ? width - x : ratios[i] * height;
      cells.push({ x, y, width: w, height });
      x += w + gap;
    }
    y += height + gap;
  }
  return cells;
}

export const dayHeaderHeight = 40;

export function layoutDays<T extends { key: string; att?: Attachment }>(
  days: { key: string; label: string; tiles: T[]; count?: number }[], collapsed: Set<string>, width: number, prefs: SheetPreferences
) {
  let top = 0;
  const groups = days.map(day => {
    const start = top;
    if (prefs.groupByDate) top += dayHeaderHeight;
    const boxes = prefs.groupByDate && collapsed.has(day.key) ? [] : packSheet(day.tiles.map(tile => tile.att), width, prefs);
    const cells = boxes.map((box, index) => ({
      ...box, y: top + box.y, tile: day.tiles[index], file: day.tiles[index].att
    }));
    const last = cells.at(-1);
    if (last) top = last.y + last.height + 8;
    return { ...day, count: day.count ?? day.tiles.length, top: start, height: top - start, cells };
  });
  return { groups, cells: groups.flatMap(group => group.cells), height: top };
}

export function moveInSheet(cells: Rect[], index: number, key: string) {
  if (!cells.length) return -1;
  if (key === 'Home') return 0;
  if (key === 'End') return cells.length - 1;
  if (!cells[index]) return 0;
  if (key === 'ArrowLeft') return Math.max(0, index - 1);
  if (key === 'ArrowRight') return Math.min(cells.length - 1, index + 1);
  if (key !== 'ArrowUp' && key !== 'ArrowDown') return index;
  const step = key === 'ArrowUp' ? -1 : 1;
  const from = cells[index];
  let i = index + step;
  while (cells[i]?.y === from.y) i += step;
  if (!cells[i]) return index;
  const row = cells[i].y;
  let best = i, bestOverlap = -Infinity, bestDistance = Infinity;
  for (; cells[i]?.y === row; i += step) {
    const to = cells[i];
    const overlap = Math.min(from.x + from.width, to.x + to.width) - Math.max(from.x, to.x);
    const distance = Math.abs(from.x + from.width / 2 - to.x - to.width / 2);
    if (overlap > bestOverlap + 1e-6 || (Math.abs(overlap - bestOverlap) <= 1e-6 && distance < bestDistance)) {
      best = i;
      bestOverlap = overlap;
      bestDistance = distance;
    }
  }
  return best;
}

export function sheetAnchor<T extends Rect>(cells: T[], focused: T | undefined, viewport: Rect) {
  if (focused && intersects(focused, viewport)) return focused;
  if (viewport.y <= 0) return;
  const x = viewport.x + viewport.width / 2;
  const y = viewport.y + viewport.height / 2;
  let best: T | undefined, distance = Infinity;
  for (const cell of cells) {
    if (!intersects(cell, viewport)) continue;
    const dx = Math.max(0, cell.x - x, x - cell.x - cell.width);
    const dy = Math.max(0, cell.y - y, y - cell.y - cell.height);
    const d = dx * dx + dy * dy;
    if (d < distance) {
      best = cell;
      distance = d;
    }
  }
  return best;
}

export function marqueeRect(x1: number, y1: number, x2: number, y2: number): Rect {
  return { x: Math.min(x1, x2), y: Math.min(y1, y2), width: Math.abs(x2 - x1), height: Math.abs(y2 - y1) };
}

export function intersects(a: Rect, b: Rect) {
  return a.x < b.x + b.width && a.x + a.width > b.x && a.y < b.y + b.height && a.y + a.height > b.y;
}

export function marqueeSelection(cells: (Rect & { file?: Attachment })[], rect: Rect, base: Attachment[]) {
  const selected = new Map(base.map(file => [file.id, file]));
  for (const cell of cells) {
    if (cell.file && intersects(cell, rect)) selected.set(cell.file.id, cell.file);
  }
  return [...selected.values()];
}

export function timelineIndex(tops: number[], fraction: number) {
  const y = fraction * (tops.at(-1) ?? 0);
  return tops.reduce((best, top, i) => Math.abs(top - y) < Math.abs(tops[best] - y) ? i : best, 0);
}
