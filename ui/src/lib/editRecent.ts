import { compareCaptures } from './aroundTime.ts';
import { restoreFeedAnchor } from './feedScroll.ts';
import { isPlainKey } from './hotkeys.ts';
import type { Item } from './types.ts';

export function isEditRecentKey(event: KeyboardEvent, body: string, hasFiles: boolean) {
  return event.key === 'ArrowUp' && !event.repeat && isPlainKey(event) && body === '' && !hasFiles;
}

export function editRecent(viewport: HTMLElement | undefined, items: readonly Item[]) {
  if (!viewport) return false;
  let latest: Item | undefined;
  for (const item of items) {
    if (!canEditMessage(item)) continue;
    if (!latest || compareCaptures(item, latest) > 0) latest = item;
  }
  if (!latest) return false;

  const { id } = latest;
  const card = viewport.querySelector<HTMLElement>(`article[data-item-id="${CSS.escape(id)}"]`)
    ?? restoreFeedAnchor(viewport, { id, offset: 0 });
  return editCard(card);
}

export function canEditMessage(item: Item) {
  return !item._queued && !item.deleted_at && item.metadata?.kind !== 'tab_dump';
}

export function editCard(card?: Element | null) {
  const input = card?.querySelector<HTMLTextAreaElement>('[data-message-editor="inline"] textarea');
  if (input) {
    input.focus();
    return true;
  }
  const trigger = card?.querySelector<HTMLButtonElement>('button[data-edit-message]:enabled');
  trigger?.click();
  return !!trigger;
}
