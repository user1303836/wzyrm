import type { PageCursor } from './api.ts';
import { mergeHistory } from './feedScroll.ts';
import { isFocusable, nextFocusAfterRemoval } from './focus.ts';
import type { Item, ItemsPage } from './types.ts';

export type PinnedRowControl = 'unpin' | 'jump' | 'card' | 'other';

export interface PinnedFocusSnapshot {
  rowId: string;
  control: PinnedRowControl;
}

export interface PinnedFocusPlan {
  targetId: string | null;
  control: PinnedRowControl;
  rowRemoved: boolean;
}

export type PinnedLoadMoreFocusTarget =
  | { kind: 'row'; id: string }
  | { kind: 'load-more' }
  | { kind: 'close' };

export interface PinnedDrawerState {
  items: Item[];
  page: PageCursor;
  total: number | null;
}

export interface PinnedMutationResult {
  state: PinnedDrawerState;
  changed: boolean;
  needsReload: boolean;
}

function pinnedTimeKey(item: Pick<Item, 'pinned_at' | 'updated_at' | 'created_at'>): string {
  const iso = item.pinned_at || item.updated_at || item.created_at;
  if (!iso) return '';
  return iso.slice(0, 19) + (iso[19] === '.' ? iso.slice(20, -1) : '').padEnd(9, '0');
}

export function comparePinnedDesc(
  a: Pick<Item, 'id' | 'pinned_at' | 'updated_at' | 'created_at'>,
  b: Pick<Item, 'id' | 'pinned_at' | 'updated_at' | 'created_at'>
): number {
  const left = pinnedTimeKey(a);
  const right = pinnedTimeKey(b);
  if (left !== right) return left > right ? -1 : 1;
  return a.id === b.id ? 0 : a.id > b.id ? -1 : 1;
}

export function sortPinnedItems(items: readonly Item[]): Item[] {
  return [...items].sort(comparePinnedDesc);
}

export function emptyPinnedDrawerState(): PinnedDrawerState {
  return { items: [], page: {}, total: null };
}

export function recordPendingPinnedChange(
  changes: Map<string, Item | null> | undefined,
  id: string,
  source: Item | undefined,
  activeChannelId: string | undefined
) {
  if (!changes) return;
  const kept = source && activeChannelId && source.pinned && source.channel_id === activeChannelId ? source : null;
  changes.set(id, kept);
}

export function mergePinnedPage(
  state: PinnedDrawerState,
  fresh: ItemsPage,
  cursor: PageCursor,
  changes: ReadonlyMap<string, Item | null>,
  mapItem: (item: Item) => Item = (item) => item
): PinnedDrawerState {
  const freshIds = new Set<string>();
  const incoming: Item[] = [];
  let totalDelta = 0;

  for (const row of fresh.items) {
    freshIds.add(row.id);
    if (changes.has(row.id)) {
      const live = changes.get(row.id);
      if (live) incoming.push(live);
      else totalDelta -= 1;
    } else {
      incoming.push(mapItem(row));
    }
  }

  let merged: Item[];
  if (cursor.before || cursor.after) {
    // Preserve every already-loaded page while appending older rows without duplicates.
    merged = sortPinnedItems(mergeHistory(state.items, incoming, cursor.before ? 'older' : 'newer'));
  } else {
    const addedDuringLoad: Item[] = [];
    for (const [id, live] of changes) {
      if (live && !freshIds.has(id)) {
        addedDuringLoad.push(live);
        totalDelta += 1;
      }
    }
    merged = sortPinnedItems(mergeHistory(addedDuringLoad, incoming, 'older'));
  }

  const nextBefore = fresh.has_older && fresh.items.length > 0 && merged.length > 0
    ? merged.at(-1)!.id
    : undefined;
  const rawTotal = typeof fresh.total_count === 'number' ? fresh.total_count + totalDelta : null;
  const total = rawTotal !== null ? Math.max(merged.length, rawTotal) : null;

  return {
    items: merged,
    page: nextBefore ? { before: nextBefore } : {},
    total
  };
}

export function removePinnedItem(state: PinnedDrawerState, itemId: string): PinnedMutationResult {
  const idx = state.items.findIndex((row) => row.id === itemId);
  if (idx < 0) {
    if (state.page.before !== itemId) return { state, changed: false, needsReload: false };
    const nextBefore = state.items.at(-1)?.id;
    return {
      state: {
        items: state.items,
        page: nextBefore ? { ...state.page, before: nextBefore } : {},
        total: state.total
      },
      changed: true,
      needsReload: !nextBefore
    };
  }

  const nextItems = state.items.filter((row) => row.id !== itemId);
  const nextTotal = state.total !== null ? Math.max(nextItems.length, state.total - 1) : null;
  if (!state.page.before) {
    return {
      state: { items: nextItems, page: {}, total: nextTotal },
      changed: true,
      needsReload: false
    };
  }
  if (nextItems.length > 0) {
    return {
      state: {
        items: nextItems,
        page: { ...state.page, before: nextItems.at(-1)!.id },
        total: nextTotal
      },
      changed: true,
      needsReload: false
    };
  }
  // All loaded rows vanished while older pinned pages still exist on the hub.
  return {
    state: { items: [], page: {}, total: nextTotal },
    changed: true,
    needsReload: true
  };
}

export function applyPinnedItemChange(
  state: PinnedDrawerState,
  item: Item,
  activeChannelId: string
): PinnedMutationResult {
  if (!item.pinned || item.channel_id !== activeChannelId) {
    return removePinnedItem(state, item.id);
  }
  const existingIdx = state.items.findIndex((row) => row.id === item.id);
  if (existingIdx >= 0) {
    const updated = state.items.slice();
    updated[existingIdx] = item;
    const nextItems = sortPinnedItems(updated);
    const nextPage = state.page.before && nextItems.length > 0
      ? { ...state.page, before: nextItems.at(-1)!.id }
      : state.page;
    return {
      state: { items: nextItems, page: nextPage, total: state.total },
      changed: true,
      needsReload: false
    };
  }
  // When older pages remain unloaded, only insert items belonging within the loaded prefix.
  const oldest = state.items.at(-1);
  if (state.page.before && oldest && comparePinnedDesc(item, oldest) > 0) {
    return { state, changed: false, needsReload: false };
  }
  const nextItems = sortPinnedItems([item, ...state.items]);
  const nextPage = state.page.before && nextItems.length > 0
    ? { ...state.page, before: nextItems.at(-1)!.id }
    : state.page;
  const nextTotal = state.total !== null ? Math.max(nextItems.length, state.total + 1) : null;
  return {
    state: { items: nextItems, page: nextPage, total: nextTotal },
    changed: true,
    needsReload: false
  };
}

export function capturePinnedFocus(
  active: Element | null,
  drawer: HTMLElement | null | undefined
): PinnedFocusSnapshot | null {
  if (!drawer || !(active instanceof HTMLElement) || !drawer.contains(active)) return null;
  const article = active.closest<HTMLElement>('article[data-pinned-id]');
  if (!article || !drawer.contains(article)) return null;
  const rowId = article.dataset.pinnedId;
  if (!rowId) return null;
  if (active === article) return { rowId, control: 'card' };
  const unpin = active.closest<HTMLElement>('[data-pinned-action="unpin"]');
  if (unpin && article.contains(unpin)) return { rowId, control: 'unpin' };
  const jump = active.closest<HTMLElement>('[data-pinned-action="jump"]');
  if (jump && article.contains(jump)) return { rowId, control: 'jump' };
  return { rowId, control: 'other' };
}

export function planPinnedFocusRecovery(
  beforeIds: readonly string[],
  afterIds: readonly string[],
  snapshot: PinnedFocusSnapshot | null
): PinnedFocusPlan | null {
  if (!snapshot) return null;
  if (afterIds.includes(snapshot.rowId)) {
    return { targetId: snapshot.rowId, control: snapshot.control, rowRemoved: false };
  }
  const targetId = nextFocusAfterRemoval(beforeIds, afterIds, snapshot.rowId, (id) => id);
  return { targetId, control: snapshot.control, rowRemoved: true };
}

function findPinnedRow(drawer: HTMLElement, id: string): HTMLElement | null {
  for (const article of drawer.querySelectorAll<HTMLElement>('article[data-pinned-id]')) {
    if (article.dataset.pinnedId === id) return article;
  }
  return null;
}

function isLostFocus(active: Element | null): boolean {
  return !active || active === document.body || active === document.documentElement || !active.isConnected;
}

export function restorePinnedFocus(
  plan: PinnedFocusPlan,
  drawer: HTMLElement | null | undefined,
  closeButton: HTMLElement | null | undefined,
  activeElement?: Element | null
): HTMLElement | null {
  if (!drawer?.isConnected) return null;
  const active = activeElement === undefined ? document.activeElement : activeElement;
  const lost = isLostFocus(active);
  if (!plan.rowRemoved) {
    if (!lost) return null;
  } else if (!lost && active !== drawer) {
    return null;
  }

  const candidates: Array<HTMLElement | null | undefined> = [];
  if (plan.targetId) {
    const row = findPinnedRow(drawer, plan.targetId);
    if (row) {
      const unpinBtn = row.querySelector<HTMLElement>('button[data-pinned-action="unpin"]');
      const jumpBtn = row.querySelector<HTMLElement>('button[data-pinned-action="jump"]');
      if (plan.control === 'unpin') {
        candidates.push(unpinBtn, row, jumpBtn);
      } else if (plan.control === 'jump') {
        candidates.push(jumpBtn, row, unpinBtn);
      } else {
        candidates.push(row, jumpBtn, unpinBtn);
      }
    }
  }
  candidates.push(closeButton, drawer);

  for (const candidate of candidates) {
    if (!isFocusable(candidate, drawer)) continue;
    candidate.focus({ preventScroll: true });
    if (candidate !== closeButton && candidate !== drawer) {
      candidate.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    }
    return candidate;
  }
  return null;
}

export function planLoadMoreFocusTarget(
  previousIds: ReadonlySet<string>,
  anchorId: string | null,
  afterIds: readonly string[],
  hasLoadMore: boolean
): PinnedLoadMoreFocusTarget {
  if (afterIds.length > 0) {
    let startIndex = 0;
    if (anchorId) {
      const anchorIdx = afterIds.indexOf(anchorId);
      if (anchorIdx >= 0) {
        startIndex = anchorIdx + 1;
      } else {
        for (let i = afterIds.length - 1; i >= 0; i--) {
          if (previousIds.has(afterIds[i])) {
            startIndex = i + 1;
            break;
          }
        }
      }
    }
    for (let i = startIndex; i < afterIds.length; i++) {
      if (!previousIds.has(afterIds[i])) {
        return { kind: 'row', id: afterIds[i] };
      }
    }
  }
  if (hasLoadMore) return { kind: 'load-more' };
  if (afterIds.length > 0) return { kind: 'row', id: afterIds[afterIds.length - 1] };
  return { kind: 'close' };
}

export function restoreLoadMoreFocus(
  target: PinnedLoadMoreFocusTarget,
  drawer: HTMLElement | null | undefined,
  loadMoreButton: HTMLElement | null | undefined,
  closeButton: HTMLElement | null | undefined,
  activeElement?: Element | null
): HTMLElement | null {
  if (!drawer?.isConnected) return null;
  const active = activeElement === undefined ? document.activeElement : activeElement;
  if (!isLostFocus(active) && active !== drawer && active !== loadMoreButton) {
    return null;
  }

  const candidates: Array<HTMLElement | null | undefined> = [];
  if (target.kind === 'row') {
    candidates.push(findPinnedRow(drawer, target.id), loadMoreButton, closeButton, drawer);
  } else if (target.kind === 'load-more') {
    candidates.push(loadMoreButton, closeButton, drawer);
  } else {
    candidates.push(closeButton, drawer);
  }

  for (const candidate of candidates) {
    if (!isFocusable(candidate, drawer)) continue;
    candidate.focus({ preventScroll: true });
    if (candidate !== closeButton && candidate !== drawer) {
      candidate.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    }
    return candidate;
  }
  return null;
}
