import type { Region } from './pieces';

export type TrimHandle = 'start' | 'end' | 'move';

export const FRAME_MS = Math.round(1000 / 30);
const MIN_CLIP_MS = 100;

function clamp(ms: number, min: number, max: number) {
  return Math.max(min, Math.min(max, Math.round(ms)));
}

export function videoDurationMs(seconds: number, attachmentMs?: number) {
  if (!Number.isFinite(seconds) || seconds <= 0) return 0;
  // The slice endpoint rejects even a one-millisecond overshoot of ffprobe's duration.
  const ms = Math.round(seconds * 1000);
  return attachmentMs && attachmentMs > 0 ? Math.min(ms, attachmentMs) : ms;
}

export function timelineMs(clientX: number, bounds: Pick<DOMRect, 'left' | 'width'>, duration: number) {
  if (bounds.width <= 0 || duration <= 0) return 0;
  return clamp((clientX - bounds.left) / bounds.width * duration, 0, duration);
}

export function timelinePercent(ms: number, duration: number) {
  return duration > 0 ? Math.max(0, Math.min(100, ms / duration * 100)) : 0;
}

export function clipRange(duration: number, saved?: Region | null): Region {
  if (saved) {
    const start_ms = clamp(saved.start_ms, 0, duration);
    const end_ms = clamp(saved.end_ms, 0, duration);
    if (end_ms > start_ms) return { start_ms, end_ms };
  }
  return { start_ms: 0, end_ms: duration };
}

export function handleBounds(range: Region, handle: TrimHandle, duration: number): Region {
  const length = range.end_ms - range.start_ms;
  // Short sources and clips saved before the visual trimmer must still open exactly.
  const minimum = Math.min(MIN_CLIP_MS, length);
  if (handle === 'start') return { start_ms: 0, end_ms: range.end_ms - minimum };
  if (handle === 'end') return { start_ms: range.start_ms + minimum, end_ms: duration };
  return { start_ms: 0, end_ms: duration - length };
}

export function adjustTrim(range: Region, handle: TrimHandle, ms: number, duration: number): Region {
  const limits = handleBounds(range, handle, duration);
  const at = clamp(ms, limits.start_ms, limits.end_ms);
  if (handle === 'move') return { start_ms: at, end_ms: at + (range.end_ms - range.start_ms) };
  return handle === 'start' ? { ...range, start_ms: at } : { ...range, end_ms: at };
}

export function markClip(range: Region, key: 'i' | 'o', playheadMs: number, duration: number) {
  return adjustTrim(range, key === 'i' ? 'start' : 'end', playheadMs, duration);
}

export function sliderKeyMs(key: string, shift: boolean, at: number, bounds: Region): number | null {
  const step = shift ? 1000 : FRAME_MS;
  switch (key) {
    case 'Home': return bounds.start_ms;
    case 'End': return bounds.end_ms;
    case 'ArrowLeft':
    case 'ArrowDown': return clamp(at - step, bounds.start_ms, bounds.end_ms);
    case 'ArrowRight':
    case 'ArrowUp': return clamp(at + step, bounds.start_ms, bounds.end_ms);
    default: return null;
  }
}

export function playbackMs(ms: number, bounds: Region, looping: boolean) {
  if (looping && ms >= bounds.end_ms) return bounds.start_ms;
  return clamp(ms, bounds.start_ms, bounds.end_ms);
}
