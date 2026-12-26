import type { Item } from './types';
import { olderItem } from './itemWrites';

export type Inspection = {
  item: Item;
  attachmentId?: string | null;
  edit?: { field: 'tag' | 'note' };
};

// A moved post can outlive its row. Older search, map and pin snapshots must never replace it.
export function inspectedPost(target: Inspection, ...sources: Item[][]): Item {
  let latest = target.item;
  for (const source of sources) {
    const row = source.find(item => item.id === latest.id);
    if (row && olderItem(latest, row)) latest = row;
  }
  return latest;
}

export function refreshInspection(target: Inspection, item: Item): Inspection {
  if (olderItem(item, target.item)) return target;
  if (target.attachmentId && !item.attachments?.some(file => file.id === target.attachmentId)) return { item };
  return { ...target, item };
}

export function isPostClick(event: MouseEvent) {
  return !event.defaultPrevented && !event.shiftKey && !event.metaKey && !event.ctrlKey && !event.altKey &&
    window.getSelection()?.isCollapsed !== false && event.target instanceof Element &&
    !event.target.closest('a, button, input, select, textarea, [contenteditable], [role="button"], [role="slider"], pre, audio, video, canvas');
}

// Shift can make a pointer-focused row match :focus-visible before its range click arrives.
export function isBrowseFocus(event: FocusEvent) {
  return event.target === event.currentTarget && event.target instanceof Element &&
    event.target.matches(':focus-visible:not(:active)');
}
