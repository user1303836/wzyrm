import { isCompositionKey } from './hotkeys.ts';

type Layer = (() => void) | false | null | undefined;

const overlays = 'dialog[open], [role="dialog"], [role="alertdialog"], [data-wzyrm-context-menu], [data-date-filter-popover], [data-wzyrm-part="channel-picker"]';

export function blocksWorkspaceInput(scope: 'history' | 'shelf') {
  for (const layer of document.querySelectorAll(overlays)) {
    if (scope === 'shelf' || !layer.hasAttribute('data-history-overlay')) return true;
  }
  return false;
}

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
