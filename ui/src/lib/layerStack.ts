import { isCompositionKey } from './hotkeys.ts';

type Layer = (() => void) | false | null | undefined;

let pendingDrag: (() => void) | undefined;

// Quick Find and Lightbox install their capture listeners before a press can start.
export function dismissDragFirst(cancel: () => void, signal: AbortSignal) {
  pendingDrag = cancel;
  signal.addEventListener('abort', () => {
    if (pendingDrag === cancel) pendingDrag = undefined;
  }, { once: true });
}

// Each scope lists its children first. Consume the event before teardown can move focus.
export function dismissLayer(event: KeyboardEvent, layers: Layer[], configured = false): boolean {
  if (event.defaultPrevented || isCompositionKey(event) || (!configured && event.key !== 'Escape')) return false;
  const close = (event.key === 'Escape' && pendingDrag) || layers.find((layer) => !!layer);
  if (!close) return false;
  event.preventDefault();
  event.stopImmediatePropagation();
  if (!event.repeat) close();
  return true;
}
