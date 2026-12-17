import type { IconName } from '../components/Icon.svelte';
import { dismissLayer } from './layerStack.ts';

export interface DragPreviewThumb {
  url?: string | null;
  icon?: IconName;
  isVideo?: boolean;
}

export interface DragPreviewPayload {
  kind: 'item' | 'file' | 'tab' | 'group';
  title: string;
  subtitle?: string;
  subtitleTone?: 'default' | 'accent' | 'muted';
  thumbUrl?: string | null;
  thumbs?: DragPreviewThumb[];
  icon?: IconName;
  count?: number;
}

export interface DragPreviewState extends DragPreviewPayload {
  active: boolean;
  x: number;
  y: number;
}

export function advanceDragPreview(
  pose: { x: number; y: number; rotation: number },
  target: { x: number; y: number },
  elapsedMs: number
) {
  const frames = Math.max(0, elapsedMs) / (1000 / 60);
  const travel = 1 - 0.72 ** frames;
  const tilt = 1 - 0.74 ** frames;
  const dx = target.x - pose.x;
  const targetRotation = Math.max(-4, Math.min(4, dx * 0.16));
  return {
    x: pose.x + dx * travel,
    y: pose.y + (target.y - pose.y) * travel,
    rotation: pose.rotation + (targetRotation - pose.rotation) * tilt
  };
}

export interface ChannelMoveDragState {
  active: boolean;
  sourceChannelSlug: string | null;
  hoveredSlug: string | null;
  hoveredValid: boolean;
}

type PreviewListener = (state: DragPreviewState) => void;
type ChannelMoveListener = (state: ChannelMoveDragState) => void;

export function withinDragGrace(endedAt: number): boolean {
  const elapsed = Date.now() - endedAt;
  return endedAt > 0 && elapsed >= 0 && elapsed < 750;
}

const previewListeners = new Set<PreviewListener>();
const channelMoveListeners = new Set<ChannelMoveListener>();

let state: DragPreviewState = {
  active: false,
  kind: 'item',
  title: '',
  x: 0,
  y: 0
};

let channelMoveState: ChannelMoveDragState = {
  active: false,
  sourceChannelSlug: null,
  hoveredSlug: null,
  hoveredValid: false
};
let channelMoveEndedAt = 0;

let transparentImg: HTMLCanvasElement | null = null;
let previewEvents: AbortController | undefined;

function emitPreview() {
  for (const fn of previewListeners) fn(state);
}

function emitChannelMove() {
  for (const fn of channelMoveListeners) fn(channelMoveState);
}

// WebKit can lose the final pointer or drag event when a window changes Spaces.
export function watchDragReset(reset: () => void, controller = new AbortController(), resetOnShow = false) {
  const { signal } = controller;
  window.addEventListener('pointerdown', e => {
    if (e.button === 0 && e.isPrimary !== false) reset();
  }, { capture: true, signal });
  window.addEventListener('blur', reset, { signal });
  window.addEventListener('pagehide', reset, { signal });
  window.addEventListener('visibilitychange', () => {
    if (resetOnShow || typeof document === 'undefined' || document.hidden) reset();
  }, { signal });
  return () => controller.abort();
}

export function subscribeDragPreview(fn: PreviewListener): () => void {
  previewListeners.add(fn);
  fn(state);
  return () => {
    previewListeners.delete(fn);
  };
}

export function subscribeChannelMoveDrag(fn: ChannelMoveListener): () => void {
  channelMoveListeners.add(fn);
  fn(channelMoveState);
  return () => {
    channelMoveListeners.delete(fn);
  };
}

export function isInternalMoveDragActive(): boolean {
  return channelMoveState.active || withinDragGrace(channelMoveEndedAt);
}

export function startDragPreview(payload: DragPreviewPayload, x: number, y: number): void {
  previewEvents?.abort();
  previewEvents = new AbortController();
  const { signal } = previewEvents;
  const options = { capture: true, signal };
  watchDragReset(stopDragPreview, previewEvents);
  window.addEventListener('dragover', e => {
    if (e.clientX || e.clientY) moveDragPreview(e.clientX, e.clientY);
  }, options);
  window.addEventListener('pointermove', e => {
    if (!channelMoveState.active) moveDragPreview(e.clientX, e.clientY);
  }, options);
  window.addEventListener('dragend', stopDragPreview, options);
  window.addEventListener('drop', stopDragPreview, options);
  window.addEventListener('keydown', e => dismissLayer(e, [stopDragPreview]), options);
  state = {
    ...payload,
    active: true,
    x,
    y
  };
  emitPreview();
}

export function updateDragPreview(patch: Partial<DragPreviewPayload>): void {
  if (!state.active) return;
  state = { ...state, ...patch };
  emitPreview();
}

export function moveDragPreview(x: number, y: number): void {
  if (!state.active) return;
  if (state.x === x && state.y === y) return;
  state = { ...state, x, y };
  emitPreview();
}

export function stopDragPreview(): void {
  if (!state.active) return;
  previewEvents?.abort();
  previewEvents = undefined;
  state = { ...state, active: false };
  emitPreview();
}

export function setTransparentDragImage(e: DragEvent): void {
  if (!e.dataTransfer || typeof document === 'undefined') return;
  if (!transparentImg) {
    transparentImg = document.createElement('canvas');
    transparentImg.width = 1;
    transparentImg.height = 1;
  }
  try {
    e.dataTransfer.setDragImage(transparentImg, 0, 0);
  } catch {}
}

function hitTestChannelDropSlug(x: number, y: number): string | null {
  if (typeof document === 'undefined' || !document.elementsFromPoint) return null;
  const els = document.elementsFromPoint(x, y);
  for (const el of els) {
    const target = el instanceof HTMLElement ? el.closest<HTMLElement>('[data-channel-drop-slug]') : null;
    if (target) {
      const slug = target.getAttribute('data-channel-drop-slug');
      if (slug) return slug;
    }
  }
  return null;
}

export function beginChannelMovePointerDrag(
  e: PointerEvent,
  opts: {
    itemIds: string[];
    sourceChannelSlug?: string | null;
    preview: DragPreviewPayload;
    onDropChannel: (itemIds: string[], targetSlug: string) => void | Promise<void>;
    onDragStart?: () => void;
    onDragEnd?: () => void;
  }
): void {
  if (typeof window === 'undefined' || e.button !== 0 || opts.itemIds.length === 0) return;
  e.stopPropagation();

  const startX = e.clientX;
  const startY = e.clientY;
  const sourceSlug = opts.sourceChannelSlug ?? null;
  const defaultSubtitle = opts.preview.subtitle;

  let started = false;
  let prevUserSelect = '';
  let currentHoveredSlug: string | null = null;
  let currentHoveredValid = false;

  const updateHitTarget = (x: number, y: number) => {
    const slug = hitTestChannelDropSlug(x, y);
    const sameChannel = Boolean(slug && sourceSlug && slug === sourceSlug);
    const valid = Boolean(slug && !sameChannel);

    if (slug !== currentHoveredSlug || valid !== currentHoveredValid) {
      currentHoveredSlug = slug;
      currentHoveredValid = valid;
      channelMoveState = {
        active: true,
        sourceChannelSlug: sourceSlug,
        hoveredSlug: slug,
        hoveredValid: valid
      };
      emitChannelMove();

      if (slug && valid) {
        updateDragPreview({ subtitle: `Move to #${slug}`, subtitleTone: 'accent' });
      } else if (slug && sameChannel) {
        updateDragPreview({ subtitle: `Already in #${slug}`, subtitleTone: 'muted' });
      } else {
        updateDragPreview({ subtitle: defaultSubtitle, subtitleTone: 'default' });
      }
    }
  };

  const events = new AbortController();
  const cleanup = () => {
    if (events.signal.aborted) return;
    events.abort();

    if (started) {
      document.body.style.userSelect = prevUserSelect;
      channelMoveState = {
        active: false,
        sourceChannelSlug: null,
        hoveredSlug: null,
        hoveredValid: false
      };
      channelMoveEndedAt = Date.now();
      emitChannelMove();
      stopDragPreview();
      opts.onDragEnd?.();
    }
  };

  const onPointerMove = (me: PointerEvent) => {
    if (me.pointerId !== e.pointerId) return;
    if (!(me.buttons & 1)) return cleanup();
    if (!started) {
      if (Math.hypot(me.clientX - startX, me.clientY - startY) <= 4) return;
      started = true;
      prevUserSelect = document.body.style.userSelect;
      document.body.style.userSelect = 'none';
      channelMoveState = {
        active: true,
        sourceChannelSlug: sourceSlug,
        hoveredSlug: null,
        hoveredValid: false
      };
      emitChannelMove();
      startDragPreview(opts.preview, me.clientX, me.clientY);
      opts.onDragStart?.();
    }

    me.preventDefault();
    moveDragPreview(me.clientX, me.clientY);
    updateHitTarget(me.clientX, me.clientY);
  };

  const onPointerUp = (ue: PointerEvent) => {
    if (ue.pointerId !== e.pointerId) return;
    if (started) {
      ue.preventDefault();
      updateHitTarget(ue.clientX, ue.clientY);
    }
    const dropSlug = started && currentHoveredValid ? currentHoveredSlug : null;
    cleanup();
    if (dropSlug) {
      void opts.onDropChannel(opts.itemIds, dropSlug);
    }
  };

  const onKeyDown = (ke: KeyboardEvent) => {
    if (ke.key === 'Escape') {
      if (started) dismissLayer(ke, [cleanup]);
      else cleanup();
    }
  };

  const options = { capture: true, signal: events.signal };
  watchDragReset(cleanup, events);
  window.addEventListener('pointermove', onPointerMove, options);
  window.addEventListener('pointerup', onPointerUp, options);
  window.addEventListener('pointercancel', event => {
    if (event.pointerId === e.pointerId) cleanup();
  }, options);
  window.addEventListener('keydown', onKeyDown, options);
}
