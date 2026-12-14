import { isEditableTarget } from './hotkeys';
import type { IconName } from '../components/Icon.svelte';

export interface ContextMenuAction {
  kind: 'action';
  id: string;
  label: string;
  icon?: IconName;
  shortcut?: string;
  checked?: boolean;
  danger?: boolean;
  disabled?: boolean;
  onSelect: () => void | Promise<void>;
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

export function moreLikeThisAction(onSelect: ContextMenuAction['onSelect']): ContextMenuAction {
  return { kind: 'action', id: 'more-like-this', icon: 'image', label: 'More like this', onSelect };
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
