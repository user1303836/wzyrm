import { dismissLayer } from './layerStack.ts';
import { isCompositionKey, isEditing, isPlainKey } from './hotkeys.ts';
import { overlayDrag } from './nativeWindow.ts';

export { overlayDrag };

export function focusNearest(row: HTMLElement) {
  const target = row.matches('button, a[href], [tabindex]') ? row
    : row.querySelector<HTMLElement>('button:enabled, a[href]');
  target?.focus({ preventScroll: true });
  row.scrollIntoView({ block: 'nearest', inline: 'nearest' });
}

export function nextFocusAfterRemoval<T>(
  before: readonly T[],
  after: readonly T[],
  removedId: string,
  idOf: (item: T) => string,
  canFocus: (item: T) => boolean = () => true
): string | null {
  if (!after.length) return null;
  const stillThere = after.find(item => idOf(item) === removedId);
  if (stillThere && canFocus(stillThere)) return idOf(stillThere);
  const index = before.findIndex(item => idOf(item) === removedId);
  const afterById = new Map(after.map(item => [idOf(item), item]));
  if (index >= 0) {
    for (let i = index + 1; i < before.length; i++) {
      const candidate = afterById.get(idOf(before[i]));
      if (candidate && canFocus(candidate)) return idOf(candidate);
    }
    for (let i = index - 1; i >= 0; i--) {
      const candidate = afterById.get(idOf(before[i]));
      if (candidate && canFocus(candidate)) return idOf(candidate);
    }
  }
  const clamped = index < 0 ? 0 : Math.min(index, after.length - 1);
  for (let i = clamped; i < after.length; i++) {
    if (canFocus(after[i])) return idOf(after[i]);
  }
  for (let i = Math.min(clamped - 1, after.length - 1); i >= 0; i--) {
    if (canFocus(after[i])) return idOf(after[i]);
  }
  return null;
}

export function navigationKey(event: KeyboardEvent) {
  if (!isPlainKey(event) || isEditing(event) || (event.target instanceof Element &&
      event.target.closest('audio, video, [role="slider"], [role="menu"], [role="listbox"]'))) return;
  return event.key;
}

export function rovingList(node: HTMLElement, config: string | { rows: string; stops: string }) {
  const selector = typeof config === 'string' ? config : config.rows;
  let observer: MutationObserver | undefined;
  function updateStops() {
    if (typeof config === 'string') return;
    const stop = `:is(${config.stops})`;
    const withinStop = `:is(${stop}, ${stop} *)`;
    const focused = document.activeElement?.closest<HTMLElement>(config.stops);
    const current = focused && node.contains(focused) ? focused :
      node.querySelector(`[aria-current]${withinStop}`)?.closest<HTMLElement>(config.stops) ??
      node.querySelector<HTMLElement>(config.stops);
    if (!current) return;
    // Only newly mounted buttons and the previous stop can still be in the tab order.
    const tabbable = `button:not([tabindex="-1"])${withinStop}`;
    for (const button of node.querySelectorAll<HTMLButtonElement>(tabbable)) {
      if (!current.contains(button)) button.tabIndex = -1;
    }
    for (const button of current instanceof HTMLButtonElement ? [current] : current.querySelectorAll('button')) {
      if (button.tabIndex !== 0) button.tabIndex = 0;
    }
  }
  if (typeof config !== 'string') {
    observer = new MutationObserver(updateStops);
    observer.observe(node, { childList: true, subtree: true, attributeFilter: ['aria-current'] });
    node.addEventListener('focusin', updateStops);
    updateStops();
  }
  function keydown(event: KeyboardEvent) {
    const key = navigationKey(event);
    if (!key || !['ArrowUp', 'ArrowDown', 'Home', 'End'].includes(key)) return;
    const rows = Array.from(node.querySelectorAll<HTMLElement>(selector))
      .filter(row => !row.matches(':disabled') && row.getClientRects().length);
    if (!rows.length) return;
    const index = rows.findIndex(row => row.contains(document.activeElement));
    const next = key === 'Home' ? 0 : key === 'End' ? rows.length - 1
      : key === 'ArrowDown' ? Math.min(index + 1, rows.length - 1) : index < 0 ? rows.length - 1 : Math.max(0, index - 1);
    event.preventDefault();
    focusNearest(rows[next]);
  }
  node.addEventListener('keydown', keydown);
  return { destroy() {
    observer?.disconnect();
    node.removeEventListener('focusin', updateStops);
    node.removeEventListener('keydown', keydown);
  } };
}

export function gridNeighbor(rows: HTMLElement[], index: number, direction: number) {
  const current = rows[index]?.getBoundingClientRect();
  if (!current) return;
  let closest: number | undefined;
  let best = Infinity;
  for (let n = index + direction; n >= 0 && n < rows.length; n += direction) {
    const rect = rows[n].getBoundingClientRect();
    if (Math.abs(rect.top - current.top) < 1) continue;
    if (closest !== undefined && Math.abs(rect.top - rows[closest].getBoundingClientRect().top) >= 1) break;
    const distance = Math.abs(rect.left - current.left);
    if (distance < best) { closest = n; best = distance; }
  }
  return closest;
}

export function autofocus(node: HTMLElement, mode: 'select' | 'end' | 'focus' = 'focus') {
  // Let the enclosing action capture the opener and Svelte finish binding the value.
  queueMicrotask(() => {
    if (!node.isConnected) return;
    node.focus({ preventScroll: true });
    if (node instanceof HTMLInputElement || node instanceof HTMLTextAreaElement) {
      if (mode === 'select') node.select();
      if (mode === 'end') node.setSelectionRange(node.value.length, node.value.length);
    }
    node.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  });
}

export function escape(node: HTMLElement, cancel: () => void) {
  function keydown(e: KeyboardEvent) {
    dismissLayer(e, [cancel]);
  }
  node.addEventListener('keydown', keydown);
  return { destroy: () => node.removeEventListener('keydown', keydown) };
}

const REFERENCE_TRIGGER_SELECTOR = 'button[data-reference-trigger]';
const PREVIEW_TRIGGER_SELECTOR = 'button[data-preview-id]';
const CARD_CONTROL_SELECTOR =
  'button, a[href], input, textarea, select, [tabindex="0"], [contenteditable="true"]';

export interface ReturnFocusSnapshot {
  trigger: HTMLElement | null;
  card: HTMLElement | null;
  itemId: string | null;
  kind: 'reference' | 'preview' | null;
  index: number;
  siblings: HTMLElement[];
}

export function captureReturnFocus(
  active: Element | null = typeof document !== 'undefined' ? document.activeElement : null
): ReturnFocusSnapshot {
  if (!(active instanceof HTMLElement) || active === document.body || active === document.documentElement) {
    return { trigger: null, card: null, itemId: null, kind: null, index: -1, siblings: [] };
  }
  const card = active.closest?.<HTMLElement>('[data-wzyrm-part="card"][data-item-id]') ?? null;
  const itemId = card?.dataset?.itemId ?? card?.getAttribute?.('data-item-id') ?? null;
  let kind: ReturnFocusSnapshot['kind'] = null;
  let siblings: HTMLElement[] = [];
  let index = -1;
  if (card) {
    const refTrigger = active.matches?.(REFERENCE_TRIGGER_SELECTOR)
      ? active
      : active.closest?.<HTMLElement>(REFERENCE_TRIGGER_SELECTOR) ?? null;
    if (refTrigger && card.contains(refTrigger)) {
      kind = 'reference';
      siblings = Array.from(card.querySelectorAll<HTMLElement>(REFERENCE_TRIGGER_SELECTOR));
      index = siblings.indexOf(refTrigger);
    } else {
      const previewTrigger = active.matches?.(PREVIEW_TRIGGER_SELECTOR)
        ? active
        : active.closest?.<HTMLElement>(PREVIEW_TRIGGER_SELECTOR) ?? null;
      if (previewTrigger && card.contains(previewTrigger)) {
        kind = 'preview';
        siblings = Array.from(card.querySelectorAll<HTMLElement>(PREVIEW_TRIGGER_SELECTOR));
        index = siblings.indexOf(previewTrigger);
      }
    }
  }
  return { trigger: active, card, itemId, kind, index, siblings };
}

function findCardById(doc: Document, itemId: string): HTMLElement | null {
  if (typeof doc.querySelector !== 'function') return null;
  const escaped = typeof CSS !== 'undefined' && typeof CSS.escape === 'function'
    ? CSS.escape(itemId)
    : itemId.replace(/["\\]/g, '\\$&');
  return doc.querySelector<HTMLElement>(`[data-wzyrm-part="card"][data-item-id="${escaped}"]`);
}

export function resolveReturnFocus(
  snapshot: ReturnFocusSnapshot,
  doc: Document = document
): HTMLElement | null {
  if (isFocusable(snapshot.trigger)) return snapshot.trigger;
  const card = snapshot.card?.isConnected
    ? snapshot.card
    : snapshot.itemId
      ? findCardById(doc, snapshot.itemId)
      : null;
  if (!card || !card.isConnected) return null;

  if (snapshot.kind === 'reference' || snapshot.kind === 'preview') {
    if (snapshot.index >= 0) {
      for (let i = snapshot.index + 1; i < snapshot.siblings.length; i++) {
        if (isFocusable(snapshot.siblings[i], card)) return snapshot.siblings[i];
      }
      for (let i = snapshot.index - 1; i >= 0; i--) {
        if (isFocusable(snapshot.siblings[i], card)) return snapshot.siblings[i];
      }
    }
    const selector = snapshot.kind === 'reference' ? REFERENCE_TRIGGER_SELECTOR : PREVIEW_TRIGGER_SELECTOR;
    const surviving = Array.from(card.querySelectorAll<HTMLElement>(selector)).filter((el) => isFocusable(el, card));
    if (surviving.length) {
      const clamped = snapshot.index < 0 ? 0 : Math.min(snapshot.index, surviving.length - 1);
      return surviving[clamped];
    }
  }

  for (const control of card.querySelectorAll<HTMLElement>(CARD_CONTROL_SELECTOR)) {
    if (isFocusable(control, card)) return control;
  }
  return isFocusable(card) ? card : null;
}

export function restoreFocus(node: HTMLElement, afterClose?: () => Promise<void>) {
  const previous = document.activeElement;
  const snapshot = captureReturnFocus(previous);
  return {
    destroy() {
      const active = document.activeElement;
      if (active && active !== document.body && !node.contains(active)) return;
      if (previous instanceof HTMLElement && isFocusable(previous)) {
        previous.focus({ preventScroll: true });
      } else {
        resolveReturnFocus(snapshot)?.focus({ preventScroll: true });
      }
      if (!snapshot.card && !snapshot.itemId) return;
      // Svelte may flush card updates after the dialog unmounts in the same update cycle.
      const recoverIfLost = () => {
        const current = document.activeElement;
        if (current && current !== document.body) return;
        if (typeof document.querySelector === 'function' && document.querySelector('dialog[open]')) return;
        if (previous instanceof HTMLElement && isFocusable(previous)) return;
        resolveReturnFocus(snapshot)?.focus({ preventScroll: true });
      };
      const settled = afterClose ? afterClose() : Promise.resolve();
      void settled.then(() => {
        recoverIfLost();
        if (
          (!document.activeElement || document.activeElement === document.body) &&
          typeof requestAnimationFrame === 'function'
        ) {
          requestAnimationFrame(() => recoverIfLost());
        }
      });
    }
  };
}

export function isFocusable(el: Element | null | undefined, root?: ParentNode | null): el is HTMLElement {
  if (!(el instanceof HTMLElement) || !el.isConnected) return false;
  if (root && !root.contains(el)) return false;
  if (el.matches?.(':disabled') || el.hasAttribute?.('disabled') || el.getAttribute?.('aria-disabled') === 'true') return false;
  if (el.closest?.('[inert]')) return false;
  if (typeof getComputedStyle === 'function' && getComputedStyle(el)?.visibility === 'hidden') return false;
  return el.getClientRects().length > 0;
}

export function restoreDialogFocus(
  dialog: HTMLDialogElement | null | undefined,
  preferred: Array<HTMLElement | null | undefined> = []
): HTMLElement | null {
  if (!dialog?.isConnected || !dialog.open) return null;
  for (const candidate of preferred) {
    if (isFocusable(candidate, dialog)) {
      candidate.focus({ preventScroll: true });
      return candidate;
    }
  }
  dialog.focus({ preventScroll: true });
  return dialog;
}

const TABBABLE_SELECTOR =
  'button, a[href], input, textarea, select, video[controls], audio[controls], [tabindex], [contenteditable="true"]';

function getTabStops(node: HTMLElement, include?: Element | null) {
  return Array.from(node.querySelectorAll<HTMLElement>(TABBABLE_SELECTOR)).filter(
    (el) => (el === include || el.tabIndex >= 0) && !el.matches(':disabled') && el.getClientRects().length
  );
}

function wrapModalTab(node: HTMLElement, e: KeyboardEvent) {
  if (e.key !== 'Tab' || e.defaultPrevented || isCompositionKey(e)) return;
  const active = document.activeElement;
  const dialog = active?.closest?.('dialog[open]');
  if (dialog && dialog !== node && node.contains(dialog)) return;
  const controls = getTabStops(node);
  const first = controls[0];
  const last = controls.at(-1);
  if (!(active instanceof HTMLElement) || !controls.includes(active) || active === (e.shiftKey ? first : last)) {
    e.preventDefault();
    const group = active && active !== node && !controls.includes(active as HTMLElement)
      ? controls.filter((control) => active.contains(control)) : [];
    const ordered = active && active !== node && !controls.includes(active as HTMLElement) ? getTabStops(node, active) : [];
    const index = ordered.indexOf(active as HTMLElement);
    const adjacent = index < 0 ? undefined : ordered[index + (e.shiftKey ? -1 : 1)];
    (e.shiftKey ? group.at(-1) ?? adjacent ?? last : group[0] ?? adjacent ?? first)?.focus();
  }
}

export type ShowDialogOptions =
  | (() => void)
  | {
      onBackdrop?: () => void;
      afterClose?: () => Promise<void>;
    };

// Svelte can detach a dialog before close() gets a chance to restore its opener.
export function showDialog(node: HTMLDialogElement, options?: ShowDialogOptions) {
  const onBackdrop = typeof options === 'function' ? options : options?.onBackdrop;
  const afterClose = typeof options === 'function' ? undefined : options?.afterClose;
  const restore = restoreFocus(node, afterClose);
  const drag = overlayDrag(node);
  let outside = false;
  function down(e: PointerEvent) {
    outside = e.target === node && e.button === 0;
  }
  function click(e: MouseEvent) {
    if (outside && e.target === node) onBackdrop?.();
    outside = false;
  }
  function keydown(e: KeyboardEvent) {
    if (!node.open) return;
    wrapModalTab(node, e);
  }
  function focusout(e: FocusEvent) {
    const previous = e.target;
    if (e.relatedTarget || !(previous instanceof HTMLElement) || !node.open) return;
    queueMicrotask(() => {
      if (node.isConnected && node.open && document.activeElement === document.body &&
          (!previous.isConnected || previous.matches(':disabled') || !previous.getClientRects().length)) {
        node.focus({ preventScroll: true });
      }
    });
  }
  if (onBackdrop) {
    node.addEventListener('pointerdown', down);
    node.addEventListener('click', click);
  }
  node.addEventListener('keydown', keydown);
  node.addEventListener('focusout', focusout);
  node.showModal();
  node.focus({ preventScroll: true });
  return {
    destroy() {
      drag?.destroy();
      node.removeEventListener('pointerdown', down);
      node.removeEventListener('click', click);
      node.removeEventListener('keydown', keydown);
      node.removeEventListener('focusout', focusout);
      node.close();
      restore.destroy();
    }
  };
}

export function focusPanel(node: HTMLElement, mode: 'modal' | 'drawer' = 'modal', initialFocus?: HTMLElement) {
  const coversWorkspace = () => mode === 'modal' || getComputedStyle(node).position === 'absolute';
  const drag = mode === 'modal' ? overlayDrag(node) : undefined;
  const restore = restoreFocus(node);
  function enter() {
    if (node.contains(document.activeElement)) return;
    const target = initialFocus ?? (node.tagName === 'ASIDE' || node.tagName === 'MAIN' ? getTabStops(node)[0] ?? node : node);
    target.focus({ preventScroll: true });
  }
  let covered = coversWorkspace();
  if (covered) enter();
  const resize = mode === 'drawer' ? new ResizeObserver(() => {
    const next = coversWorkspace();
    if (next && !covered && (document.activeElement === document.body || document.activeElement?.closest('main'))) enter();
    covered = next;
  }) : null;
  resize?.observe(node);
  function keydown(e: KeyboardEvent) {
    if (!coversWorkspace()) return;
    wrapModalTab(node, e);
  }
  function focusout(e: FocusEvent) {
    const previous = e.target;
    if (e.relatedTarget || !(previous instanceof HTMLElement) || !coversWorkspace()) return;
    // A step can remove its focused action before the replacement controls mount.
    queueMicrotask(() => {
      if (node.isConnected && document.activeElement === document.body &&
          (!previous.isConnected || previous.matches(':disabled') || !previous.getClientRects().length)) {
        node.focus({ preventScroll: true });
      }
    });
  }
  node.addEventListener('keydown', keydown);
  node.addEventListener('focusout', focusout);
  return {
    destroy() {
      resize?.disconnect();
      drag?.destroy();
      node.removeEventListener('keydown', keydown);
      node.removeEventListener('focusout', focusout);
      restore.destroy();
    }
  };
}
