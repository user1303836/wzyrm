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

// Channel pages use descending ULIDs under any local outbox entries.
export function includeJumpTarget(items: Item[], target: Item): Item[] {
  if (items.some((item) => item.id === target.id)) return items;
  const index = items.findIndex((item) => !item._queued && item.id < target.id);
  if (index < 0) return [...items, target];
  return [...items.slice(0, index), target, ...items.slice(index)];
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
