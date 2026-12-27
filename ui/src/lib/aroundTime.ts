import type { Item } from './types';

export const timeWindows = [
  { seconds: 900, label: '±15m' },
  { seconds: 3600, label: '±1h' },
  { seconds: 86400, label: '±1d' },
  { seconds: 604800, label: '±1w' }
];

const clock = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit', second: '2-digit', hourCycle: 'h23' });
const calendar = new Intl.DateTimeFormat(undefined, { weekday: 'short', month: 'short', day: 'numeric', year: 'numeric' });

export function localTime(iso: string) {
  return clock.format(new Date(iso));
}

export function localDate(iso: string) {
  return calendar.format(new Date(iso));
}

export function timelineRows(items: Item[]) {
  let previous = '';
  return items.map((item) => {
    const date = localDate(item.created_at);
    const divider = date === previous ? '' : date;
    previous = date;
    return { item, divider, time: localTime(item.created_at) };
  });
}

// Hub times are UTC. Keep sub-millisecond precision and compare whole seconds before fractions.
function timeKey(iso?: string | null) {
  return iso ? iso.slice(0, 19) + (iso[19] === '.' ? iso.slice(20, -1) : '').padEnd(9, '0') : '';
}

export function compareCaptures(a: Item, b: Item, pinned = false) {
  const left = timeKey(pinned ? a.pinned_at : a.created_at);
  const right = timeKey(pinned ? b.pinned_at : b.created_at);
  if (left !== right) return left < right ? -1 : 1;
  return a.id === b.id ? 0 : a.id < b.id ? -1 : 1;
}

function insertCapture(items: Item[], target: Item, pinned = false): Item[] {
  const index = items.findIndex((item) => !item._queued && compareCaptures(item, target, pinned) < 0);
  if (index < 0) return [...items, target];
  return [...items.slice(0, index), target, ...items.slice(index)];
}

export function includeJumpTarget(items: Item[], target: Item) {
  return items.some(item => item.id === target.id) ? items : insertCapture(items, target);
}

export function applyTimelineChange(
  rows: Item[], id: string, item: Item | null,
  { hasOlder, hasNewer, pinned }: { hasOlder: boolean; hasNewer: boolean; pinned: boolean }
) {
  const index = rows.findIndex(row => row.id === id);
  if (index >= 0) {
    const next = rows.slice();
    if (item) next[index] = item;
    else next.splice(index, 1);
    return next;
  }
  if (!item) return rows;
  const first = rows.find(row => !row._queued);
  const last = rows.at(-1);
  if (hasNewer && first && compareCaptures(item, first, pinned) > 0) return rows;
  if (hasOlder && last && !last._queued && compareCaptures(item, last, pinned) < 0) return rows;
  return insertCapture(rows, item, pinned);
}

export function waveformPeaks(samples?: number[]): number[] {
  if (!samples?.length) return [];
  const bars = Array<number>(Math.min(12, samples.length)).fill(0);
  samples.forEach((value, i) => {
    const slot = Math.floor(i * bars.length / samples.length);
    bars[slot] = Math.max(bars[slot], Math.abs(value));
  });
  const max = Math.max(...bars) || 1;
  return bars.map((peak) => Math.max(2, Math.round(22 * peak / max)));
}
