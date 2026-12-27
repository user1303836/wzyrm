import type { Item, ItemsPage } from './types';
import type { PageCursor } from './api';

type Anchor = 'bottom' | HTMLElement | (() => HTMLElement | null) | null;

export interface FeedAnchor {
  id: string;
  rowKey?: string;
  offset: number;
}

export type HistoryDirection = 'older' | 'newer';
type RevealRow = (id: string, rowKey?: string) => void | (() => void);
interface ScrollController {
  syncTop: (syncedTop: number) => void;
  realignBottom: () => void;
}
const windows = new WeakMap<HTMLElement, RevealRow>();
const scrollControllers = new WeakMap<HTMLElement, ScrollController>();

export function hasFeedWindow(viewport: HTMLElement) {
  return windows.has(viewport);
}

export function registerFeedWindow(viewport: HTMLElement, reveal: RevealRow) {
  windows.set(viewport, reveal);
  return () => { windows.delete(viewport); };
}

// Programmatic scroll compensation must advance feedScroll's lastTop synchronously so the async
// scroll event cannot be mistaken for a user downward scroll near the bottom.
export function adjustFeedScroll(viewport: HTMLElement, delta: number) {
  if (!delta) return viewport.scrollTop;
  viewport.scrollTop = Math.max(0, viewport.scrollTop + delta);
  scrollControllers.get(viewport)?.syncTop(viewport.scrollTop);
  return viewport.scrollTop;
}

export function setFeedScrollTop(viewport: HTMLElement, top: number) {
  viewport.scrollTop = Math.max(0, top);
  scrollControllers.get(viewport)?.syncTop(viewport.scrollTop);
  return viewport.scrollTop;
}

export function realignPinnedBottom(viewport: HTMLElement) {
  scrollControllers.get(viewport)?.realignBottom();
}

function rowKey({ dataset }: HTMLElement) {
  return dataset.sheetCell ?? dataset.fileRow ?? dataset.audioRow ?? dataset.attachmentId;
}

export function captureFeedAnchor(viewport: HTMLElement, focused?: string | null): FeedAnchor | undefined {
  const bounds = viewport.getBoundingClientRect();
  const active = focused !== undefined && document.activeElement?.closest<HTMLElement>('[data-item-id]');
  const preferred = active && viewport.contains(active) ? active
    : focused && viewport.querySelector<HTMLElement>(`[data-item-id="${CSS.escape(focused)}"]`);
  function measure(row: HTMLElement): FeedAnchor {
    return { id: row.dataset.itemId!, rowKey: rowKey(row), offset: row.getBoundingClientRect().top - bounds.top };
  }
  if (preferred) {
    const rect = preferred.getBoundingClientRect();
    if (preferred === active || (rect.bottom > bounds.top && rect.top < bounds.bottom)) return measure(preferred);
  }
  for (const row of viewport.querySelectorAll<HTMLElement>('[data-item-id]')) {
    const rect = row.getBoundingClientRect();
    if (rect.bottom > bounds.top && rect.top < bounds.bottom) return measure(row);
  }
}

export function restoreFeedAnchor(viewport: HTMLElement, anchor: FeedAnchor, switching = false) {
  const sync = windows.get(viewport)?.(anchor.id, anchor.rowKey);
  const selector = `[data-item-id="${CSS.escape(anchor.id)}"]`;
  const row = (anchor.rowKey && Array.from(viewport.querySelectorAll<HTMLElement>(selector)).find(el => rowKey(el) === anchor.rowKey))
    || viewport.querySelector<HTMLElement>(selector);
  if (!row) return;
  const rect = row.getBoundingClientRect();
  const top = rect.top - viewport.getBoundingClientRect().top;
  const offset = switching
    ? Math.max(0, Math.min(anchor.offset, viewport.clientHeight - rect.height))
    : anchor.offset <= -rect.height ? 0 : anchor.offset;
  if (!switching || top < 0 || top + rect.height > viewport.clientHeight) {
    viewport.scrollTop += top - offset;
    scrollControllers.get(viewport)?.syncTop(viewport.scrollTop);
  }
  sync?.();
  return row;
}

export function nearBottom(viewport: Pick<HTMLElement, 'scrollHeight' | 'scrollTop' | 'clientHeight'>) {
  return viewport.scrollHeight - viewport.clientHeight - viewport.scrollTop <= 24;
}

export function quietPosition(viewport: HTMLElement, scroll: ReturnType<typeof createFeedScroll>, following: boolean) {
  const top = viewport.scrollTop;
  const first = top > 0 && !following ? captureFeedAnchor(viewport) : undefined;
  return {
    viewport, scroll,
    enter() {
      if (following) scroll.pin();
      else if (first) restoreFeedAnchor(viewport, first);
    },
    restore() {
      if (following) scroll.pin();
      else {
        scroll.release();
        viewport.scrollTop = top;
      }
    }
  };
}

export function createFeedScroll(jumpId?: string) {
  let saved: { top: number; pinned: boolean } | undefined;
  let anchor: Anchor = null;
  let setAnchor: ((anchor: Anchor) => void) | undefined;
  let loadedEdge: HistoryDirection | undefined;

  function attach(viewport: HTMLElement, content?: HTMLElement, canFollow = () => true) {
    loadedEdge = undefined;
    const restore = saved;
    saved = undefined;
    if (!content) {
      viewport.scrollTop = restore?.top ?? 0;
      return;
    }

    const nativeAnchor = viewport.style.overflowAnchor;
    let lastTop = viewport.scrollTop;
    function align(explicit = false) {
      // A live post can mount the stream before the requested page arrives.
      if (typeof anchor === 'function') {
        const target = anchor();
        if (!target) return;
        anchor = target;
      }
      // If the user already scrolled upward before the async scroll event arrived, release the
      // bottom pin instead of yanking them back down on a concurrent ResizeObserver callback.
      if (!explicit && anchor === 'bottom' && viewport.scrollTop < lastTop &&
          viewport.scrollHeight - viewport.clientHeight - viewport.scrollTop > 2) {
        lastTop = viewport.scrollTop;
        return setAnchor?.(null);
      }
      if (anchor === 'bottom') viewport.scrollTop = viewport.scrollHeight;
      else if (anchor?.isConnected) anchor.scrollIntoView({ behavior: 'instant', block: 'center' });
      else return setAnchor?.(null);
      lastTop = viewport.scrollTop;
    }
    const controller: ScrollController = {
      syncTop: (syncedTop) => { lastTop = syncedTop; },
      realignBottom: () => { if (anchor === 'bottom') align(false); }
    };
    scrollControllers.set(viewport, controller);

    const observer = new ResizeObserver(() => align(false));
    setAnchor = (next) => {
      if (next && !anchor) {
        // Native anchoring can otherwise issue a scroll event before our resize callback.
        viewport.style.overflowAnchor = 'none';
        observer.observe(content);
        observer.observe(viewport);
      } else if (!next && anchor) {
        observer.disconnect();
        viewport.style.overflowAnchor = nativeAnchor;
      }
      anchor = next;
      if (anchor) align(true);
    };

    function onScroll() {
      // A scroll event from our own write can arrive after the next layout change.
      if (viewport.scrollTop === lastTop) return;
      const down = viewport.scrollTop > lastTop;
      lastTop = viewport.scrollTop;
      const distance = viewport.scrollHeight - viewport.clientHeight - viewport.scrollTop;
      // Release the bottom pin immediately when scrolling upward away from the edge, while
      // tolerating rubber-band bounce-back at <= 2px from the bottom.
      const next = canFollow() && (down ? nearBottom(viewport) : anchor === 'bottom' && distance <= 2) ? 'bottom' : null;
      if (next !== anchor) setAnchor?.(next);
    }

    if (restore) {
      viewport.scrollTop = restore.top;
      lastTop = viewport.scrollTop;
      if (restore.pinned && Math.abs(viewport.scrollHeight - viewport.clientHeight - restore.top) <= 1) {
        setAnchor('bottom');
      }
    } else if (jumpId) {
      const selector = `[data-item-id="${CSS.escape(jumpId)}"]`;
      setAnchor(() => content.querySelector<HTMLElement>(selector));
      jumpId = undefined;
    } else {
      setAnchor('bottom');
    }
    viewport.addEventListener('scroll', onScroll, { passive: true });
    return () => {
      viewport.removeEventListener('scroll', onScroll);
      if (scrollControllers.get(viewport) === controller) scrollControllers.delete(viewport);
      setAnchor?.(null);
      setAnchor = undefined;
    };
  }

  return {
    attach,
    edges(viewport: HTMLElement, headAtTop: boolean, loaded?: HistoryDirection) {
      const edges = feedEdges(viewport, headAtTop);
      // A resize or a delayed scroll event can report the same edge again after the merge.
      if (loaded) loadedEdge = loaded;
      if (loadedEdge && !edges[loadedEdge]) loadedEdge = undefined;
      if (loadedEdge && viewport.scrollHeight > viewport.clientHeight) edges[loadedEdge] = false;
      return edges;
    },
    get reading() { return !!setAnchor && !anchor; },
    save: (top: number) => { saved = { top, pinned: anchor === 'bottom' }; },
    pin: () => setAnchor?.('bottom'),
    center: (target: HTMLElement) => setAnchor?.(target),
    realign: () => setAnchor?.(anchor),
    release: () => setAnchor?.(null)
  };
}

export function feedEdges(el: Pick<HTMLElement, 'scrollHeight' | 'scrollTop' | 'clientHeight'>, headAtTop: boolean) {
  const top = Math.max(0, el.scrollTop);
  const bottom = Math.max(0, el.scrollHeight - el.clientHeight - top);
  const live = headAtTop ? top : bottom;
  const history = headAtTop ? bottom : top;
  const threshold = Math.max(220, Math.min(640, el.clientHeight * 0.75));
  return { older: history <= threshold, newer: live <= threshold, away: live > 96 };
}

export interface HistoryAnchorOptions {
  viewMode: string;
  headAtTop: boolean;
  hasNewer: boolean;
  awayFromLatest: boolean;
  itemCount: number;
}

export interface HistoryAnchorSet {
  anchor?: FeedAnchor;
  anchorFallback?: FeedAnchor;
}

export function visibleAnchorPair(viewport: HTMLElement, keepHeader = false): HistoryAnchorSet {
  const { top, bottom } = viewport.getBoundingClientRect();
  const rows = viewport.querySelectorAll<HTMLElement>('[data-item-id]:not([data-item-id^="queued-"])');
  let skippedFirst: FeedAnchor | undefined;
  let anchor: FeedAnchor | undefined;
  let anchorFallback: FeedAnchor | undefined;
  for (const row of rows) {
    const rect = row.getBoundingClientRect();
    if (rect.bottom <= top || rect.top >= bottom || !rect.height) continue;
    const candidate: FeedAnchor = { id: row.dataset.itemId!, offset: rect.top - top };
    if (!anchor) {
      // A clipped first post can lose its timestamp when the preceding capture group joins it.
      if (keepHeader || row !== rows[0] || rect.top >= top) anchor = candidate;
      else skippedFirst = candidate;
      continue;
    }
    if (candidate.id !== anchor.id) {
      anchorFallback = candidate;
      break;
    }
  }
  if (!anchor) return skippedFirst ? { anchor: skippedFirst } : {};
  if (!anchorFallback && skippedFirst && skippedFirst.id !== anchor.id) anchorFallback = skippedFirst;
  return anchorFallback ? { anchor, anchorFallback } : { anchor };
}

export function visibleAnchor(viewport: HTMLElement, keepHeader = false) {
  return visibleAnchorPair(viewport, keepHeader).anchor;
}

export function captureHistoryAnchors(viewport: HTMLElement, opts: HistoryAnchorOptions): HistoryAnchorSet {
  if (opts.hasNewer) return visibleAnchorPair(viewport);
  if (opts.viewMode === 'stream' && !opts.headAtTop) {
    return nearBottom(viewport) ? {} : visibleAnchorPair(viewport);
  }
  // A windowed stream's estimated height can change even on the first page.
  const estimated = opts.viewMode === 'stream' && hasFeedWindow(viewport);
  if ((opts.itemCount > 100 || estimated) && opts.awayFromLatest) return visibleAnchorPair(viewport);
  return {};
}

export async function fetchAnchoredPage<T>(
  request: (around?: string) => Promise<T>,
  anchors: readonly (FeedAnchor | undefined)[],
  isNotFound: (err: unknown) => boolean
): Promise<{ page: T; anchor?: FeedAnchor }> {
  const seen = new Set<string>();
  for (const anchor of anchors) {
    if (!anchor || seen.has(anchor.id)) continue;
    seen.add(anchor.id);
    try {
      return { page: await request(anchor.id), anchor };
    } catch (err) {
      if (!isNotFound(err)) throw err;
    }
  }
  return { page: await request(undefined) };
}

export function restoreAnchor(viewport: HTMLElement, anchor?: FeedAnchor) {
  return !!anchor && !!restoreFeedAnchor(viewport, anchor);
}

export function historyPosition(viewport: HTMLElement, prepend: boolean) {
  const anchor = visibleAnchor(viewport, prepend);
  const { scrollTop, scrollHeight } = viewport;
  return {
    anchor,
    restore() {
      if (!restoreAnchor(viewport, anchor) && prepend) {
        viewport.scrollTop = scrollTop + viewport.scrollHeight - scrollHeight;
      }
    }
  };
}

export function historyCursor(items: Item[], direction: HistoryDirection, search: boolean): PageCursor | undefined {
  const rows = items.filter(row => !row._queued);
  if (!rows.length) return;
  if (search) return { offset: rows.length };
  return direction === 'older' ? { before: rows.at(-1)!.id } : { after: rows[0].id };
}

export function mergeHistory(current: Item[], page: Item[], direction: HistoryDirection) {
  const ids = new Set(current.map(item => item.id));
  const next = page.filter(item => {
    if (ids.has(item.id)) return false;
    ids.add(item.id);
    return true;
  });
  return direction === 'older' ? [...current, ...next] : [...next, ...current];
}

export function drawerCursors(page: ItemsPage, cursor: PageCursor = {}, previous: PageCursor = {}): PageCursor {
  const oldest = page.items.at(-1)?.id;
  const newest = page.items[0]?.id;
  return {
    before: cursor.after ? previous.before : page.has_older && oldest !== cursor.before ? oldest : undefined,
    after: cursor.before ? previous.after : page.has_newer && newest !== cursor.after ? newest : undefined
  };
}
