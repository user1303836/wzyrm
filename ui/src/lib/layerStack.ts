import { isCompositionKey } from './hotkeys.ts';

type Layer = (() => void) | false | null | undefined;

const overlays = 'dialog[open], [role="dialog"], [role="alertdialog"], [data-wzyrm-context-menu], [data-date-filter-popover], [data-wzyrm-part="channel-picker"]';
const modals = 'dialog[open], [role="dialog"][aria-modal="true"], [role="alertdialog"][aria-modal="true"], [data-global-pairing-approval="true"]';

export function blocksWorkspaceInput(scope: 'history' | 'shelf') {
  for (const layer of document.querySelectorAll(overlays)) {
    if (scope === 'shelf' || !layer.hasAttribute('data-history-overlay')) return true;
  }
  return false;
}

export function hasOpenModal(root: ParentNode | null = typeof document === 'undefined' ? null : document): boolean {
  return Boolean(root?.querySelector(modals));
}

export function observeOpenModal(
  onChange: (open: boolean) => void,
  root: ParentNode | null = typeof document === 'undefined' ? null : document.body
): () => void {
  if (!root || typeof MutationObserver === 'undefined') return () => {};
  let current = hasOpenModal(root);
  const check = () => {
    const next = hasOpenModal(root);
    if (next !== current) {
      current = next;
      onChange(next);
    }
  };
  const observer = new MutationObserver(check);
  observer.observe(root, {
    childList: true,
    subtree: true,
    attributes: true,
    attributeFilter: ['open', 'aria-modal', 'role']
  });
  return () => observer.disconnect();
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
