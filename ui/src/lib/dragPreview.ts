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

const INTERNAL_DRAG_GRACE_MS = 750;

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
let globalBound = false;

function emitPreview() {
  for (const fn of previewListeners) fn(state);
}

function emitChannelMove() {
  for (const fn of channelMoveListeners) fn(channelMoveState);
}

function ensureGlobalListeners() {
  if (globalBound || typeof window === 'undefined') return;
  globalBound = true;

  const onDragOver = (e: DragEvent) => {
    if (!state.active) return;
    if (e.clientX !== 0 || e.clientY !== 0) {
      moveDragPreview(e.clientX, e.clientY);
    }
  };
  const onPointerMove = (e: PointerEvent) => {
    if (!state.active || channelMoveState.active) return;
    moveDragPreview(e.clientX, e.clientY);
  };
  const onPointerStop = () => {
    if (channelMoveState.active) return;
    if (state.active) stopDragPreview();
  };
  const onStop = () => {
    if (state.active) stopDragPreview();
  };
  const onKeyDown = (e: KeyboardEvent) => {
    if (state.active && !channelMoveState.active) dismissLayer(e, [stopDragPreview]);
  };

  window.addEventListener('dragover', onDragOver, true);
  window.addEventListener('pointermove', onPointerMove, true);
  window.addEventListener('dragend', onStop, true);
  window.addEventListener('drop', onStop, true);
  window.addEventListener('pointerup', onPointerStop, true);
  window.addEventListener('pointercancel', onPointerStop, true);
  window.addEventListener('blur', onStop);
  window.addEventListener('keydown', onKeyDown, true);
}

export function subscribeDragPreview(fn: PreviewListener): () => void {
  ensureGlobalListeners();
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
  return channelMoveState.active || Date.now() - channelMoveEndedAt < INTERNAL_DRAG_GRACE_MS;
}

export function startDragPreview(payload: DragPreviewPayload, x: number, y: number): void {
  ensureGlobalListeners();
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

  const cleanup = () => {
    window.removeEventListener('pointermove', onPointerMove, true);
    window.removeEventListener('pointerup', onPointerUp, true);
    window.removeEventListener('pointercancel', onCancel, true);
    window.removeEventListener('blur', onCancel);
    window.removeEventListener('keydown', onKeyDown, true);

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

  const onCancel = () => {
    cleanup();
  };

  const onKeyDown = (ke: KeyboardEvent) => {
    if (ke.key === 'Escape') {
      if (started) dismissLayer(ke, [cleanup]);
      else cleanup();
    }
  };

  window.addEventListener('pointermove', onPointerMove, true);
  window.addEventListener('pointerup', onPointerUp, true);
  window.addEventListener('pointercancel', onCancel, true);
  window.addEventListener('blur', onCancel);
  window.addEventListener('keydown', onKeyDown, true);
}
