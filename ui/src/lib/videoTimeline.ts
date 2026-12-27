import type { Region } from './pieces';

export type TrimHandle = 'start' | 'end' | 'move';

export const DEFAULT_FPS = 30;
export const FRAME_MS = Math.round(1000 / DEFAULT_FPS);
const MIN_CLIP_MS = 100;
const STANDARD_FPS = [5, 10, 12, 15, 24000 / 1001, 24, 25, 30000 / 1001, 30, 48, 50, 60000 / 1001, 60, 120];

export function parseFrameRate(raw?: string | number | null): number | null {
  if (typeof raw === 'number') {
    return Number.isFinite(raw) && raw > 0 && raw <= 1000 ? raw : null;
  }
  if (typeof raw !== 'string') return null;
  const trimmed = raw.trim();
  if (!trimmed || trimmed === '0/0' || trimmed === '0') return null;
  const slash = trimmed.indexOf('/');
  if (slash >= 0) {
    const num = Number(trimmed.slice(0, slash));
    const den = Number(trimmed.slice(slash + 1));
    if (!Number.isFinite(num) || !Number.isFinite(den) || num <= 0 || den <= 0) return null;
    const fps = num / den;
    return Number.isFinite(fps) && fps > 0 && fps <= 1000 ? fps : null;
  }
  const fps = Number(trimmed);
  return Number.isFinite(fps) && fps > 0 && fps <= 1000 ? fps : null;
}

export function resolveVideoFps(
  meta?: { frame_rate?: string; fps?: number } | null,
  measuredFps?: number | null
): number | null {
  return parseFrameRate(meta?.frame_rate) ?? parseFrameRate(meta?.fps) ?? parseFrameRate(measuredFps);
}

export function estimateFpsFromDelta(deltaSec: number): number | null {
  if (!Number.isFinite(deltaSec) || deltaSec <= 0.001 || deltaSec > 1) return null;
  const raw = 1 / deltaSec;
  if (raw < 1 || raw > 1000) return null;
  let best: number | null = null;
  let bestRel = 0.015;
  for (const candidate of STANDARD_FPS) {
    const rel = Math.abs(raw - candidate) / candidate;
    if (rel < bestRel) {
      bestRel = rel;
      best = candidate;
    }
  }
  return best ?? Math.round(raw * 100) / 100;
}

export function frameStepMs(fps?: number | null): number {
  const rate = parseFrameRate(fps) ?? DEFAULT_FPS;
  return Math.max(1, Math.round(1000 / rate));
}

export interface FrameStepBounds {
  minSec: number;
  maxSec: number;
  durationSec: number;
}

export function stepVideoFrameSeconds(
  currentSec: number,
  direction: -1 | 1,
  fps: number,
  bounds: FrameStepBounds
): number {
  const rate = parseFrameRate(fps) ?? DEFAULT_FPS;
  const minSec = Math.max(0, Number.isFinite(bounds.minSec) ? bounds.minSec : 0);
  const durationSec = Math.max(minSec, Number.isFinite(bounds.durationSec) ? bounds.durationSec : 0);
  const maxSec = Math.max(minSec, Math.min(durationSec, Number.isFinite(bounds.maxSec) ? bounds.maxSec : durationSec));
  if (maxSec <= minSec) return minSec;

  const frameDur = 1 / rate;
  const tol = Math.min(frameDur * 0.05, 0.0005);
  // Land safely past the frame boundary so H.264 PTS rounding and saved ms timestamps never snap back.
  const eps = Math.min(frameDur * 0.25, 0.002);

  const minFrame = Math.max(0, Math.floor((minSec + tol) * rate));
  const atEnd = maxSec >= durationSec - tol;
  const maxFrame = atEnd
    ? Math.max(minFrame, Math.ceil((maxSec - tol) * rate) - 1)
    : Math.max(minFrame, Math.floor((maxSec + tol) * rate));

  const clampedCurrent = Math.max(minSec, Math.min(maxSec, Number.isFinite(currentSec) ? currentSec : minSec));
  const currentFrame = Math.min(maxFrame, Math.max(minFrame, Math.floor((clampedCurrent + tol) * rate)));
  const nextFrame = Math.min(maxFrame, Math.max(minFrame, currentFrame + direction));

  const target = nextFrame === 0 ? 0 : nextFrame / rate + eps;
  return Math.max(minSec, Math.min(maxSec, target));
}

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

export function sliderKeyMs(key: string, shift: boolean, at: number, bounds: Region, stepMs = FRAME_MS): number | null {
  const step = shift ? 1000 : stepMs;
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
