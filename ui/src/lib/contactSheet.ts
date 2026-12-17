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

export interface SheetTile {
  key: string;
  att?: Attachment;
  kind?: 'arena' | 'tab_dump' | 'attachment' | 'link' | 'note';
  item?: { body?: string };
  title?: string;
  imageUrl?: string;
}

interface CompactTextSpec {
  text: string;
  maxLines: number;
}

export function compactTextSpec(tile: SheetTile): CompactTextSpec | undefined {
  if (tile.kind === 'note') return { text: tile.item?.body?.trim() ?? '', maxLines: 6 };
  if (tile.kind === 'link' && !tile.imageUrl) return { text: tile.title?.trim() ?? '', maxLines: 3 };
  return undefined;
}

export function tileDimensions(tile: SheetTile): Dimensions {
  if (tile.att) return tile.att;
  const spec = compactTextSpec(tile);
  if (spec) return { width: spec.text.length > 100 ? 1.5 : 1.15, height: 1 };
  return undefined;
}

export function estimateCompactCardHeight(text: string, maxLines: number, cardWidth: number): number {
  const innerWidth = Math.max(72, cardWidth - 24);
  const charsPerLine = Math.max(10, Math.floor(innerWidth / 6.7));
  let lines = 0;
  for (const paragraph of text.split(/\r?\n/)) {
    const trimmed = paragraph.trim();
    lines += trimmed.length ? Math.ceil(trimmed.length / charsPerLine) : 1;
    if (lines >= maxLines) {
      lines = maxLines;
      break;
    }
  }
  lines = Math.max(1, Math.min(maxLines, lines));
  return Math.max(76, Math.round(48 + lines * 17));
}

function compactCardMaxWidth(spec: CompactTextSpec, availableWidth: number, prefs: SheetPreferences): number {
  const len = spec.text.length;
  const target = spec.maxLines > 3 && len > 180
    ? Math.max(280, Math.round(prefs.size * 2.1))
    : spec.maxLines > 3 && len > 80
      ? Math.max(220, Math.round(prefs.size * 1.6))
      : Math.max(160, Math.round(prefs.size * 1.25));
  return Math.min(availableWidth, target);
}

export function packTileRun<T extends SheetTile>(
  run: T[],
  boxes: Rect[],
  availableWidth: number,
  inset: number,
  startY: number,
  prefs: SheetPreferences
): { cells: (Rect & { tile: T; file?: Attachment })[]; bottom: number } {
  const cells: (Rect & { tile: T; file?: Attachment })[] = [];
  if (!run.length || !boxes.length) return { cells, bottom: startY };
  const gap = prefs.spacing === 'tight' ? 4 : 12;
  let rowTop = startY;

  for (let start = 0; start < boxes.length;) {
    let end = start + 1;
    // A stack's square fallback starts its own y coordinates at zero. Every row starts at x = 0.
    while (end < boxes.length && boxes[end].x > 0) end++;
    if (start > 0) rowTop += gap;

    const specs: CompactTextSpec[] = [];
    for (let i = start; i < end; i++) {
      const spec = compactTextSpec(run[i]);
      if (!spec) break;
      specs.push(spec);
    }

    let rowHeight = boxes[start].height;
    let scale = 1;
    let widths: number[] | undefined;
    if (specs.length === end - start) {
      if (prefs.layout === 'justified') {
        const caps = specs.map(spec => compactCardMaxWidth(spec, availableWidth, prefs));
        if (caps.some((cap, j) => boxes[start + j].width > cap + 1)) {
          widths = caps.map((cap, j) => Math.min(boxes[start + j].width, cap));
        }
        rowHeight = Math.min(rowHeight, prefs.size * 1.5);
      }
      let estimated = 0;
      for (let j = 0; j < specs.length; j++) {
        const width = widths?.[j] ?? boxes[start + j].width;
        estimated = Math.max(estimated, estimateCompactCardHeight(specs[j].text, specs[j].maxLines, width));
      }
      rowHeight = Math.min(rowHeight, estimated);
    } else if (prefs.layout === 'justified') {
      scale = Math.min(1, (prefs.size * 1.5) / rowHeight);
      rowHeight *= scale;
    }

    let cursor = inset;
    for (let i = start; i < end; i++) {
      const tile = run[i];
      const width = widths?.[i - start] ?? boxes[i].width * scale;
      const x = widths || scale < 1 ? cursor : inset + boxes[i].x;
      cells.push({ tile, file: tile.att, x, y: rowTop, width, height: rowHeight });
      cursor += width + gap;
    }

    rowTop += rowHeight;
    start = end;
  }

  return { cells, bottom: rowTop };
}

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
    let sum = 0;
    for (let i = start; i < end; i++) sum += ratios[i];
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

export function layoutDays<T extends SheetTile>(
  days: { key: string; label: string; tiles: T[]; count?: number }[], collapsed: Set<string>, width: number, prefs: SheetPreferences
) {
  let top = 0;
  const groups = days.map(day => {
    const start = top;
    if (prefs.groupByDate) top += dayHeaderHeight;
    const boxes = prefs.groupByDate && collapsed.has(day.key)
      ? []
      : packSheet(day.tiles.map(tileDimensions), width, prefs);
    const { cells, bottom } = packTileRun(day.tiles, boxes, width, 0, top, prefs);
    if (cells.length) top = bottom + 8;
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

export type MarqueeMode = 'replace' | 'add' | 'toggle';

export function marqueeMode(keys: Pick<MouseEvent, 'shiftKey' | 'metaKey' | 'ctrlKey'>): MarqueeMode {
  return keys.metaKey || keys.ctrlKey ? 'toggle' : keys.shiftKey ? 'add' : 'replace';
}

export function marqueeSelection<T extends { id: string }>(
  cells: (Rect & { file?: T })[], rect: Rect, base: T[], mode: MarqueeMode = 'add'
): T[] {
  const selected = new Map(mode === 'replace' ? [] : base.map(file => [file.id, file]));
  const toggled = mode === 'toggle' ? new Set<string>() : null;
  for (const cell of cells) {
    const file = cell.file;
    if (!file || !intersects(cell, rect) || toggled?.has(file.id)) continue;
    toggled?.add(file.id);
    if (!toggled || !selected.delete(file.id)) selected.set(file.id, file);
  }
  return [...selected.values()];
}

export function marqueeInCanvas(
  start: { startX: number; startY: number }, clientX: number, clientY: number, canvas: Rect, scrollTop: number
): Rect {
  return marqueeRect(start.startX, start.startY,
    Math.max(0, Math.min(canvas.width, clientX - canvas.x)),
    Math.max(0, Math.min(canvas.height, clientY - canvas.y + scrollTop)));
}

export function timelineIndex(tops: number[], fraction: number) {
  const y = fraction * (tops.at(-1) ?? 0);
  return tops.reduce((best, top, i) => Math.abs(top - y) < Math.abs(tops[best] - y) ? i : best, 0);
}
