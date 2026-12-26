import { isEditableTarget } from './hotkeys.ts';
import type { IconName } from '../components/Icon.svelte';

export interface ContextMenuAction {
  kind: 'action';
  id: string;
  label: string;
  icon?: IconName;
  shortcut?: string;
  hint?: string;
  load?: () => Promise<ContextMenuAction[]>;
  checked?: boolean;
  danger?: boolean;
  disabled?: boolean;
  onSelect: (event: MouseEvent | KeyboardEvent) => void | Promise<void>;
  alt?: Pick<ContextMenuAction, 'label' | 'icon' | 'onSelect' | 'danger'>;
}

export interface ContextMenuDivider {
  kind: 'divider';
  id?: string;
}

export interface ContextMenuSubmenu {
  kind: 'submenu';
  id: string;
  label: string;
  icon?: IconName;
  disabled?: boolean;
  items: (ContextMenuAction | ContextMenuDivider)[];
}

export type ContextMenuEntry = ContextMenuAction | ContextMenuDivider | ContextMenuSubmenu;

export function resolveAction(action: ContextMenuAction, alternate: boolean): ContextMenuAction {
  if (!alternate || !action.alt) return action;
  const { label, icon = action.icon, onSelect, danger } = action.alt;
  return { ...action, label, icon, onSelect, danger, shortcut: undefined };
}

export function loadingAction(id: string, label: string, load: () => Promise<ContextMenuAction[]>): ContextMenuAction {
  return { kind: 'action', id, label, load, disabled: true, onSelect: () => {} };
}

export function moreLikeThisAction(onSelect: ContextMenuAction['onSelect']): ContextMenuAction {
  return { kind: 'action', id: 'more-like-this', icon: 'image', label: 'More like this', onSelect };
}

export function renameFileAction(event: MouseEvent, open: () => void): ContextMenuAction {
  const anchor = event.currentTarget;
  const focusable = 'button:enabled, a[href], [tabindex]';
  const trigger = (event.target instanceof Element && event.target.closest<HTMLElement>(focusable))
    || (anchor instanceof HTMLElement && anchor.querySelector<HTMLElement>(focusable));
  return {
    kind: 'action', id: 'rename-file', label: 'Rename file…', icon: 'pencil',
    onSelect: () => {
      if (trigger && trigger.isConnected) trigger.focus({ preventScroll: true });
      open();
    }
  };
}

export interface ContextMenuState {
  open: boolean;
  anchor?: Element;
  placement?: 'below' | 'left';
  label?: string;
  x: number;
  y: number;
  entries: ContextMenuEntry[];
}

type Listener = (state: ContextMenuState) => void;

const listeners = new Set<Listener>();
let state: ContextMenuState = {
  open: false,
  x: 0,
  y: 0,
  entries: []
};

function emit() {
  for (const fn of listeners) fn(state);
}

export function shouldAllowNativeContextMenu(e: MouseEvent): boolean {
  return e.shiftKey || isEditableTarget(e.target);
}

function cleanEntries(raw: ContextMenuEntry[]): ContextMenuEntry[] {
  const out: ContextMenuEntry[] = [];
  for (const entry of raw) {
    if (entry.kind === 'divider') {
      if (out.length === 0 || out[out.length - 1].kind === 'divider') continue;
      out.push(entry);
    } else if (entry.kind === 'submenu') {
      const cleanedSubs = entry.items.filter((sub, idx, arr) => {
        if (sub.kind !== 'divider') return true;
        return idx > 0 && idx < arr.length - 1 && arr[idx - 1].kind !== 'divider';
      });
      if (cleanedSubs.some((s) => s.kind === 'action')) {
        out.push({ ...entry, items: cleanedSubs });
      }
    } else {
      out.push(entry);
    }
  }
  while (out.length > 0 && out[out.length - 1].kind === 'divider') {
    out.pop();
  }
  return out;
}

export function subscribeContextMenu(fn: Listener): () => void {
  listeners.add(fn);
  fn(state);
  return () => {
    listeners.delete(fn);
  };
}

export function openContextMenu(e: MouseEvent, rawEntries: ContextMenuEntry[]): boolean {
  if (shouldAllowNativeContextMenu(e)) return false;
  if (e.type === 'click' && e.currentTarget instanceof HTMLButtonElement) {
    e.stopPropagation();
    return openButtonMenu(e.currentTarget, rawEntries);
  }
  const entries = cleanEntries(rawEntries);
  if (!entries.some((en) => en.kind !== 'divider')) return false;
  e.preventDefault();
  e.stopPropagation();
  state = {
    open: true,
    anchor: e.currentTarget instanceof Element ? e.currentTarget : undefined,
    x: e.clientX,
    y: e.clientY,
    entries
  };
  emit();
  return true;
}

export function openButtonMenu(
  anchor: HTMLButtonElement, rawEntries: ContextMenuEntry[], placement: 'below' | 'left' = 'below'
): boolean {
  if (state.open && state.anchor === anchor && state.placement) {
    closeContextMenu();
    return false;
  }
  const entries = cleanEntries(rawEntries);
  if (!entries.length) return false;
  const rect = anchor.getBoundingClientRect();
  const header = anchor.closest('[data-wzyrm-part="header"]');
  state = {
    open: true, anchor, entries, placement,
    label: anchor.getAttribute('aria-label') || undefined,
    x: placement === 'left' ? rect.left - 10 : rect.right,
    y: placement === 'left' ? rect.top : (header?.getBoundingClientRect().bottom ?? rect.bottom) + 4
  };
  emit();
  return true;
}

export function closeContextMenu(): void {
  if (!state.open) return;
  state = { open: false, x: 0, y: 0, entries: [] };
  emit();
}

const pressTargets = [
  '[data-wzyrm-part="card"]', '[data-sheet-cell]', '[data-block-id]', '[data-file-row]',
  '[data-wzyrm-part="pinned-drawer"] article', '[data-wzyrm-part="rail"] .destination', '[data-wzyrm-part="rail"] .category-btn'
].join(', ');

export function installLongPress() {
  let press: { id: number; x: number; y: number; target: Element } | undefined;
  let timer: ReturnType<typeof setTimeout>;
  let handled = false;
  const controller = new AbortController();
  const options = { capture: true, signal: controller.signal };
  function cancel() {
    clearTimeout(timer);
    press = undefined;
  }
  window.addEventListener('pointerdown', e => {
    cancel();
    handled = false;
    if (!e.isPrimary || e.button !== 0 || e.pointerType === 'mouse' || !(e.target instanceof Element)) return;
    if (!e.target.closest(pressTargets) || isEditableTarget(e.target) || e.target.closest('.card-actions, [role="slider"]')) return;
    press = { id: e.pointerId, x: e.clientX, y: e.clientY, target: e.target };
    timer = setTimeout(() => {
      if (!press?.target.isConnected) return;
      const { target, x, y } = press;
      press = undefined;
      const menu = new MouseEvent('contextmenu', { bubbles: true, cancelable: true, button: 2, clientX: x, clientY: y });
      handled = !target.dispatchEvent(menu);
    }, 450);
  }, options);
  window.addEventListener('pointermove', e => {
    if (press?.id === e.pointerId && Math.hypot(e.clientX - press.x, e.clientY - press.y) > 8) cancel();
  }, options);
  for (const event of ['pointerup', 'pointercancel', 'dragstart', 'scroll', 'pagehide']) {
    window.addEventListener(event, cancel, options);
  }
  // A row taking focus on pointerdown also blurs the previously focused control.
  window.addEventListener('blur', cancel, { signal: controller.signal });
  function suppress(event: MouseEvent) {
    if (event.type === 'contextmenu') cancel();
    // Touch release can retarget its click to a menu action under the finger.
    if (handled && (event.type === 'contextmenu' || event.detail > 0)) {
      event.preventDefault();
      event.stopImmediatePropagation();
    }
  }
  window.addEventListener('click', suppress, options);
  window.addEventListener('contextmenu', suppress, options);
  return () => { controller.abort(); cancel(); };
}
