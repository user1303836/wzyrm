import type { IconName } from '../components/Icon.svelte';
import { shelfTargets, type ShelfEntry } from './shelf.ts';
import { trackDragSurface } from './dragSurface.ts';
import { dropAction, dropLabel, type Destination, type WorkspaceSource } from './dragTargets.ts';
import { dismissDragFirst, dismissLayer } from './layerStack.ts';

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

export function dragPreviewTransform(x: number, y: number, width: number, height: number, vw: number, vh: number) {
  const left = x + 14 + width <= vw ? x + 14 : Math.max(4, x - width - 14);
  const top = y + 14 + height <= vh ? y + 14 : Math.max(4, y - height - 14);
  return 'translate3d(' + left + 'px, ' + top + 'px, 0)';
}

export interface ChannelMoveDragState {
  active: boolean;
  sourceChannelSlug: string | null;
  hoveredSlug: string | null;
  hoveredValid: boolean;
  revealed?: Set<string>;
  acceptsShelf?: boolean;
  hoveredShelf?: boolean;
}

type PreviewListener = (state: DragPreviewState) => void;
type ChannelMoveListener = (state: ChannelMoveDragState) => void;

export function withinDragGrace(endedAt: number): boolean {
  const elapsed = Date.now() - endedAt;
  return endedAt > 0 && elapsed >= 0 && elapsed < 750;
}

const motionListeners = new Set<(x: number, y: number) => void>();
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

export function subscribeDragMotion(fn: (x: number, y: number) => void): () => void {
  motionListeners.add(fn);
  fn(state.x, state.y);
  return () => { motionListeners.delete(fn); };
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

export function isWorkspaceDragActive(): boolean {
  return channelMoveState.active;
}

export function isInternalMoveDragActive(): boolean {
  return isWorkspaceDragActive() || withinDragGrace(channelMoveEndedAt);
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
  state.x = x;
  state.y = y;
  for (const fn of motionListeners) fn(x, y);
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

export function shelfDragSource(entries: ShelfEntry[], entry?: ShelfEntry): WorkspaceSource {
  return { kind: 'shelf', entries: shelfTargets(entry ? [entry] : entries) };
}

type DropHandler = (source: WorkspaceSource, destination: Destination) => void | Promise<void>;
let dropHandler: DropHandler | undefined;
export interface WorkspaceDrag {
  readonly active: boolean;
  move(x: number, y: number): boolean;
  drop(x: number, y: number): boolean;
  cancel(): void;
}
let activeWorkspace: WorkspaceDrag | undefined;

export function registerWorkspaceDrops(handler: DropHandler) {
  dropHandler = handler;
  return () => {
    if (dropHandler !== handler) return;
    activeWorkspace?.cancel();
    dropHandler = undefined;
  };
}

export function startWorkspaceDrag(source: WorkspaceSource, preview: DragPreviewPayload, x: number, y: number): WorkspaceDrag {
  activeWorkspace?.cancel();
  const handler = dropHandler;
  const initial = document.body.style.userSelect;
  document.body.style.userSelect = 'none';
  channelMoveState = {
    active: true, sourceChannelSlug: source.channelSlug ?? null, hoveredSlug: null,
    hoveredValid: false, acceptsShelf: source.kind !== 'shelf'
  };
  emitChannelMove();
  previewEvents?.abort();
  state = { ...preview, active: true, x, y };
  emitPreview();
  let destination: Destination | undefined;
  let highlighted: HTMLElement | undefined;
  const surface = trackDragSurface((target, node) => {
    highlighted?.removeAttribute('data-workspace-drop-active');
    const action = target && dropAction(source, target);
    destination = action ? target : undefined;
    highlighted = action ? node : undefined;
    if (action) highlighted?.setAttribute('data-workspace-drop-active', action);
    const slug = target?.kind === 'channel' ? target.slug : null;
    const hoveredShelf = target?.kind === 'shelf' && !!action;
    if (slug !== channelMoveState.hoveredSlug || hoveredShelf !== !!channelMoveState.hoveredShelf) {
      channelMoveState = { ...channelMoveState, hoveredSlug: slug, hoveredValid: !!slug && !!action, hoveredShelf };
      emitChannelMove();
    }
    updateDragPreview({
      subtitle: target ? dropLabel(source, target) : preview.subtitle,
      subtitleTone: target ? (action ? 'accent' : 'muted') : 'default'
    });
  }, id => {
    const revealed = new Set(channelMoveState.revealed).add(id);
    channelMoveState = { ...channelMoveState, revealed };
    emitChannelMove();
  });

  function move(x: number, y: number) {
    if (activeWorkspace !== session) return false;
    moveDragPreview(x, y);
    surface.move(x, y);
    return !!destination;
  }

  function cancel() {
    if (activeWorkspace !== session) return;
    activeWorkspace = undefined;
    surface.destroy();
    highlighted?.removeAttribute('data-workspace-drop-active');
    document.body.style.userSelect = initial;
    channelMoveState = { active: false, sourceChannelSlug: null, hoveredSlug: null, hoveredValid: false };
    channelMoveEndedAt = Date.now();
    emitChannelMove();
    stopDragPreview();
  }

  function drop(x: number, y: number) {
    if (activeWorkspace !== session) return false;
    surface.move(x, y, true);
    const target = destination;
    cancel();
    if (!target || handler !== dropHandler) return false;
    if (target.kind === 'channel' && source.onMove && source.kind === 'posts') {
      void source.onMove(source.entries.map(entry => entry.item_id), target.slug);
    } else if (handler) void handler(source, target);
    return true;
  }

  const session: WorkspaceDrag = { get active() { return activeWorkspace === session; }, move, drop, cancel };
  activeWorkspace = session;
  move(x, y);
  return session;
}

export function startBrowserWorkspaceDrag(source: WorkspaceSource, preview: DragPreviewPayload, e: DragEvent) {
  const session = startWorkspaceDrag(source, preview, e.clientX, e.clientY);
  const events = new AbortController();
  const options = { capture: true, signal: events.signal };
  const finish = () => {
    events.abort();
    session.cancel();
  };
  const ownDrag = (event: DragEvent) => session.active && event.dataTransfer?.types.includes('application/x-wzyrm-attachment');
  const over = (event: DragEvent) => {
    if (!ownDrag(event)) return finish();
    if (!session.move(event.clientX, event.clientY)) return;
    event.preventDefault();
    event.stopImmediatePropagation();
    if (event.dataTransfer) event.dataTransfer.dropEffect = 'copy';
  };
  watchDragReset(finish, events);
  dismissDragFirst(finish, events.signal);
  window.addEventListener('dragenter', over, options);
  window.addEventListener('dragover', over, options);
  window.addEventListener('drop', event => {
    if (ownDrag(event) && session.drop(event.clientX, event.clientY)) {
      event.preventDefault();
      event.stopImmediatePropagation();
    }
    finish();
  }, options);
  window.addEventListener('dragend', finish, options);
  window.addEventListener('pointermove', event => { if (!event.buttons) finish(); }, options);
  window.addEventListener('keydown', event => dismissLayer(event, [finish]), options);
}

export function beginChannelMovePointerDrag(
  e: PointerEvent,
  opts: {
    itemIds: string[];
    sourceChannelSlug?: string | null;
    threadId?: string | null;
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
  let session: WorkspaceDrag | undefined;
  const events = new AbortController();
  const cleanup = () => {
    if (events.signal.aborted) return;
    events.abort();
    if (session) {
      session.cancel();
      opts.onDragEnd?.();
    }
  };

  const onPointerMove = (me: PointerEvent) => {
    if (me.pointerId !== e.pointerId) return;
    if (!(me.buttons & 1)) return cleanup();
    if (!session) {
      if (Math.hypot(me.clientX - startX, me.clientY - startY) <= 4) return;
      session = startWorkspaceDrag({
        kind: 'posts', entries: opts.itemIds.map(item_id => ({ item_id })),
        channelSlug: opts.sourceChannelSlug, threadId: opts.threadId, onMove: opts.onDropChannel
      }, opts.preview, me.clientX, me.clientY);
      dismissDragFirst(cleanup, events.signal);
      opts.onDragStart?.();
    } else session.move(me.clientX, me.clientY);
    me.preventDefault();
  };

  const onPointerUp = (ue: PointerEvent) => {
    if (ue.pointerId !== e.pointerId) return;
    if (session) {
      ue.preventDefault();
      session.drop(ue.clientX, ue.clientY);
    }
    cleanup();
  };

  const onKeyDown = (ke: KeyboardEvent) => {
    if (ke.key === 'Escape') {
      if (session) dismissLayer(ke, [cleanup]);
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
