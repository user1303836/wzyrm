import type { IconName } from '../components/Icon.svelte';

export interface DragPreviewPayload {
  kind: 'item' | 'file' | 'tab' | 'group';
  title: string;
  subtitle?: string;
  thumbUrl?: string | null;
  icon?: IconName;
  count?: number;
}

export interface DragPreviewState extends DragPreviewPayload {
  active: boolean;
  x: number;
  y: number;
}

type Listener = (state: DragPreviewState) => void;

const listeners = new Set<Listener>();
let state: DragPreviewState = {
  active: false,
  kind: 'item',
  title: '',
  x: 0,
  y: 0
};

let transparentImg: HTMLCanvasElement | null = null;
let globalBound = false;

function emit() {
  for (const fn of listeners) fn(state);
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
    if (!state.active) return;
    moveDragPreview(e.clientX, e.clientY);
  };
  const onStop = () => {
    if (state.active) stopDragPreview();
  };
  const onKeyDown = (e: KeyboardEvent) => {
    if (state.active && e.key === 'Escape') stopDragPreview();
  };

  window.addEventListener('dragover', onDragOver, true);
  window.addEventListener('pointermove', onPointerMove, true);
  window.addEventListener('dragend', onStop, true);
  window.addEventListener('drop', onStop, true);
  window.addEventListener('pointerup', onStop, true);
  window.addEventListener('pointercancel', onStop, true);
  window.addEventListener('blur', onStop);
  window.addEventListener('keydown', onKeyDown, true);
}

export function subscribeDragPreview(fn: Listener): () => void {
  ensureGlobalListeners();
  listeners.add(fn);
  fn(state);
  return () => {
    listeners.delete(fn);
  };
}

export function startDragPreview(payload: DragPreviewPayload, x: number, y: number): void {
  ensureGlobalListeners();
  state = {
    ...payload,
    active: true,
    x,
    y
  };
  emit();
}

export function moveDragPreview(x: number, y: number): void {
  if (!state.active) return;
  if (state.x === x && state.y === y) return;
  state = { ...state, x, y };
  emit();
}

export function stopDragPreview(): void {
  if (!state.active) return;
  state = { ...state, active: false };
  emit();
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
