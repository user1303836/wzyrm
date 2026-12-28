import { largeImage } from './imagePreview.ts';
import type { Attachment } from './types.ts';

export const LIGHTBOX_SWIPE_GAP = 16;
export const LIGHTBOX_SWIPE_SLOP = 7;
export const LIGHTBOX_VELOCITY_WINDOW_MS = 100;
export const LIGHTBOX_VELOCITY_STALE_MS = 90;
export const LIGHTBOX_LIFT_JITTER_WINDOW_MS = 28;
export const LIGHTBOX_LIFT_STALE_MS = 65;
export const LIGHTBOX_FLICK_VELOCITY = 0.4;
export const LIGHTBOX_REVERSE_CANCEL_VELOCITY = 0.35;
export const LIGHTBOX_MIN_COMMIT_DX = 24;
export const LIGHTBOX_MAX_COMMIT_THRESHOLD = 110;
export const LIGHTBOX_RUBBER_BAND_MAX = 38;
export const LIGHTBOX_RUBBER_BAND_FACTOR = 0.25;
export const LIGHTBOX_SWIPE_EASING = 'cubic-bezier(0.22, 1, 0.36, 1)';

export const LIGHTBOX_SCROLLABLE_SELECTOR =
  '.recognized, .filmstrip, input, textarea, select, [contenteditable], [role="slider"], audio, video[controls], .timeline, [data-document-scroll]';

export const LIGHTBOX_SWIPE_EXCLUDED_SELECTOR =
  'button:not([data-lightbox-slide]), a, input, textarea, select, [contenteditable], [role="slider"], audio, video[controls], .recognized, .filmstrip, .timeline, [data-document-scroll]';

export type VelocitySample = { x: number; time: number };
export type GestureAxis = 'undecided' | 'horizontal' | 'vertical';
export type SwipeDirection = -1 | 1;

export type SwipeResolution =
  | { action: 'commit'; direction: SwipeDirection; targetOffset: number; durationMs: number }
  | { action: 'cancel'; direction: 0; targetOffset: 0; durationMs: number };

export type PendingCarouselCommit = {
  direction: SwipeDirection;
  targetId: string;
  targetOffset: number;
};

export type CarouselPhase = 'idle' | 'dragging' | 'committing' | 'canceling';

export type CarouselState = {
  generation: number;
  phase: CarouselPhase;
  pendingCommit: PendingCarouselCommit | null;
};

export type TouchStartTransition = {
  state: CarouselState;
  finalizeCommit: PendingCarouselCommit | null;
  catchBounce: boolean;
};

export type NeighborPreviewPlan = {
  kind: 'image' | 'video' | 'document' | 'offline';
  path: string;
  cors: boolean;
};

export function createCarouselState(): CarouselState {
  return { generation: 0, phase: 'idle', pendingCommit: null };
}

export function beginTouchTransition(state: CarouselState): TouchStartTransition {
  const generation = state.generation + 1;
  const finalizeCommit = state.phase === 'committing' ? state.pendingCommit : null;
  const catchBounce = state.phase === 'canceling';
  return {
    state: { generation, phase: 'dragging', pendingCommit: null },
    finalizeCommit,
    catchBounce
  };
}

export function beginCommitTransition(state: CarouselState, commit: PendingCarouselCommit): CarouselState {
  return {
    generation: state.generation + 1,
    phase: 'committing',
    pendingCommit: commit
  };
}

export function beginCancelTransition(state: CarouselState): CarouselState {
  return {
    generation: state.generation + 1,
    phase: 'canceling',
    pendingCommit: null
  };
}

export function completeTransition(
  state: CarouselState,
  token: number
): { applied: boolean; state: CarouselState; commit: PendingCarouselCommit | null } {
  if (token !== state.generation) {
    return { applied: false, state, commit: null };
  }
  const commit = state.phase === 'committing' ? state.pendingCommit : null;
  return {
    applied: true,
    state: { generation: state.generation, phase: 'idle', pendingCommit: null },
    commit
  };
}

export function resetCarouselState(state: CarouselState): {
  state: CarouselState;
  abortedCommit: PendingCarouselCommit | null;
} {
  const abortedCommit = state.phase === 'committing' ? state.pendingCommit : null;
  return {
    state: { generation: state.generation + 1, phase: 'idle', pendingCommit: null },
    abortedCommit
  };
}

export function appendVelocitySample(
  samples: VelocitySample[],
  x: number,
  time: number,
  windowMs = LIGHTBOX_VELOCITY_WINDOW_MS
): VelocitySample[] {
  if (!Number.isFinite(x) || !Number.isFinite(time)) return samples;
  while (samples.length > 0 && time - samples[0].time > windowMs) samples.shift();
  const prev = samples[samples.length - 1];
  if (prev && time <= prev.time) {
    prev.x = x;
    prev.time = time;
  } else {
    samples.push({ x, time });
  }
  return samples;
}

export function computeSwipeVelocity(samples: readonly VelocitySample[], endTime: number): number {
  if (samples.length < 2 || !Number.isFinite(endTime)) return 0;
  const latest = samples[samples.length - 1];
  if (endTime - latest.time > LIGHTBOX_VELOCITY_STALE_MS) return 0;

  // Keep only samples inside the active recency window relative to endTime.
  let startIdx = 0;
  while (startIdx < samples.length - 1 && endTime - samples[startIdx].time > LIGHTBOX_VELOCITY_WINDOW_MS) {
    startIdx++;
  }
  let endIdx = samples.length - 1;
  if (endIdx <= startIdx) return 0;

  // Detect a motionless hold where the digitizer kept emitting near-zero touchmove jitter,
  // and strip brief (<=28ms) capacitive lift stalls / <=3px opposite-sign rollbacks.
  const priorDelta = samples[endIdx].x - samples[startIdx].x;
  const priorDir = Math.sign(priorDelta);
  let lastMotionIdx = endIdx;
  while (lastMotionIdx > startIdx) {
    const stepDx = samples[lastMotionIdx].x - samples[lastMotionIdx - 1].x;
    const totalDrift = Math.abs(samples[endIdx].x - samples[lastMotionIdx - 1].x);
    if (Math.abs(stepDx) <= 2 && totalDrift <= 3) {
      lastMotionIdx--;
      continue;
    }
    break;
  }
  if (lastMotionIdx < endIdx && endTime - samples[lastMotionIdx].time > LIGHTBOX_LIFT_STALE_MS) {
    return 0;
  }

  while (endIdx > startIdx + 1) {
    const tail = samples[endIdx];
    const prev = samples[endIdx - 1];
    const stepDx = tail.x - prev.x;
    const withinLiftWindow = endTime - prev.time <= LIGHTBOX_LIFT_JITTER_WINDOW_MS;
    const isTinyStall = Math.abs(stepDx) <= 2 && withinLiftWindow;
    const isTinyRollback =
      withinLiftWindow &&
      Math.abs(priorDelta) >= 8 &&
      priorDir !== 0 &&
      Math.sign(stepDx) === -priorDir &&
      Math.abs(stepDx) <= 3;
    if (!isTinyStall && !isTinyRollback) break;
    endIdx--;
  }

  // Respect deliberate reversal: if the user reversed direction substantially (> 12px) inside the window,
  // measure velocity from the reversal turning point so flick-back-to-cancel feels immediate.
  let runStart = startIdx;
  const tailDir = Math.sign(samples[endIdx].x - samples[endIdx - 1].x);
  if (tailDir !== 0) {
    let turning = endIdx - 1;
    while (turning > startIdx) {
      const segDx = samples[turning].x - samples[turning - 1].x;
      if (segDx !== 0 && Math.sign(segDx) !== tailDir) break;
      turning--;
    }
    if (turning > startIdx) {
      const reversedDist = Math.abs(samples[endIdx].x - samples[turning].x);
      if (reversedDist > 12) {
        runStart = turning;
      }
    }
  }

  const head = samples[runStart];
  const tail = samples[endIdx];
  const elapsed = tail.time - head.time;
  if (!(elapsed > 0)) return 0;
  return (tail.x - head.x) / elapsed;
}

export function classifyLightboxAxis(dx: number, dy: number, current: GestureAxis): GestureAxis {
  if (current !== 'undecided') return current;
  const absX = Math.abs(dx);
  const absY = Math.abs(dy);
  if (Math.hypot(absX, absY) < LIGHTBOX_SWIPE_SLOP) return 'undecided';
  // Lightbox unzoomed stage has no vertical scroll, so accept natural ~57-degree one-handed thumb arcs.
  if (absX >= LIGHTBOX_SWIPE_SLOP && absX >= absY * 0.65) return 'horizontal';
  // Lock vertical only once unmistakably vertical so an initial steep start of a curved arc isn't killed.
  if (absY >= 40 && absY > absX * 2.2) return 'vertical';
  return 'undecided';
}

export function rubberBandOffset(
  dx: number,
  maxOffset = LIGHTBOX_RUBBER_BAND_MAX,
  factor = LIGHTBOX_RUBBER_BAND_FACTOR
): number {
  if (!dx || !Number.isFinite(dx)) return 0;
  const mag = Math.abs(dx) * factor;
  return Math.sign(dx) * ((maxOffset * mag) / (maxOffset + mag));
}

export function trackOffsetForDrag(
  dx: number,
  hasPrev: boolean,
  hasNext: boolean,
  stageWidth: number,
  gap = LIGHTBOX_SWIPE_GAP
): number {
  if (!dx || !Number.isFinite(dx)) return 0;
  const stride = Math.max(1, stageWidth) + gap;
  if (dx < 0) {
    return hasNext ? Math.max(-stride, dx) : rubberBandOffset(dx);
  }
  return hasPrev ? Math.min(stride, dx) : rubberBandOffset(dx);
}

export function commitThresholdForWidth(stageWidth: number): number {
  return Math.min(Math.max(1, stageWidth) * 0.22, LIGHTBOX_MAX_COMMIT_THRESHOLD);
}

export function settleDurationMs(
  remainingPx: number,
  velocityPxPerMs: number,
  kind: 'commit' | 'cancel'
): number {
  const dist = Math.abs(remainingPx);
  if (dist < 1) return 0;
  if (kind === 'cancel') {
    return Math.round(Math.min(220, Math.max(180, 178 + dist * 0.12)));
  }
  const speed = Math.abs(velocityPxPerMs);
  if (speed >= 0.25) {
    return Math.round(Math.min(260, Math.max(160, (dist / speed) * 1.45)));
  }
  return Math.round(Math.min(260, Math.max(180, 172 + dist * 0.22)));
}

export function resolveLightboxSwipe(input: {
  offset: number;
  velocity: number;
  stageWidth: number;
  hasPrev: boolean;
  hasNext: boolean;
  gap?: number;
  reducedMotion?: boolean;
}): SwipeResolution {
  const { offset, velocity, stageWidth, hasPrev, hasNext, gap = LIGHTBOX_SWIPE_GAP, reducedMotion = false } = input;
  const stride = Math.max(1, stageWidth) + gap;
  const direction: -1 | 0 | 1 = offset < 0 ? 1 : offset > 0 ? -1 : 0;
  const hasTarget = direction === 1 ? hasNext : direction === -1 ? hasPrev : false;

  const reversedFlick =
    direction !== 0 &&
    Math.abs(velocity) >= LIGHTBOX_REVERSE_CANCEL_VELOCITY &&
    Math.sign(velocity) !== Math.sign(offset);

  const commits =
    hasTarget &&
    direction !== 0 &&
    !reversedFlick &&
    Math.abs(offset) >= LIGHTBOX_MIN_COMMIT_DX &&
    ((Math.abs(velocity) >= LIGHTBOX_FLICK_VELOCITY && Math.sign(velocity) === Math.sign(offset)) ||
      Math.abs(offset) >= commitThresholdForWidth(stageWidth));

  if (commits) {
    const dir: SwipeDirection = direction as SwipeDirection;
    const targetOffset = -dir * stride;
    const durationMs = reducedMotion ? 0 : settleDurationMs(targetOffset - offset, velocity, 'commit');
    return { action: 'commit', direction: dir, targetOffset, durationMs };
  }

  const durationMs = reducedMotion ? 0 : settleDurationMs(-offset, velocity, 'cancel');
  return { action: 'cancel', direction: 0, targetOffset: 0, durationMs };
}

export function neighborPreviewPlan(
  file: Pick<Attachment, 'kind' | 'content_url' | 'preview_url' | 'thumb_url' | 'size_bytes' | 'width' | 'height' | 'source_offline'>
): NeighborPreviewPlan {
  if (file.source_offline) return { kind: 'offline', path: '', cors: false };
  if (file.kind === 'image') {
    if (file.preview_url && file.preview_url !== file.content_url) {
      return { kind: 'image', path: file.preview_url, cors: true };
    }
    if (!largeImage(file as Attachment)) {
      return { kind: 'image', path: file.content_url, cors: true };
    }
    if (file.thumb_url) {
      return { kind: 'image', path: file.thumb_url, cors: false };
    }
    return { kind: 'image', path: '', cors: false };
  }
  if (file.kind === 'video') {
    return { kind: 'video', path: file.thumb_url || '', cors: false };
  }
  return { kind: 'document', path: '', cors: false };
}

export function shouldGuardPullToRefresh(target: Element | null, root: HTMLElement | null): boolean {
  if (!target || !root || !root.contains(target)) return false;
  return !target.closest(LIGHTBOX_SCROLLABLE_SELECTOR);
}

export function findTouchById(list: TouchList, id: number): Touch | undefined {
  for (let i = 0; i < list.length; i++) {
    const item = list.item(i);
    if (item && item.identifier === id) return item;
  }
  return undefined;
}
