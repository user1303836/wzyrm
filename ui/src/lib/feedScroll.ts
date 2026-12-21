import type { Item, ItemsPage } from './types';
import type { PageCursor } from './api';

type Anchor = 'bottom' | HTMLElement | (() => HTMLElement | null) | null;

export interface FeedAnchor {
  id: string;
  rowKey?: string;
  offset: number;
}

type RevealRow = (id: string, rowKey?: string) => void;
const windows = new WeakMap<HTMLElement, RevealRow>();

export function hasFeedWindow(viewport: HTMLElement) {
  return windows.has(viewport);
}

export function registerFeedWindow(viewport: HTMLElement, reveal: RevealRow) {
  windows.set(viewport, reveal);
  return () => { windows.delete(viewport); };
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
  windows.get(viewport)?.(anchor.id, anchor.rowKey);
  const selector = `[data-item-id="${CSS.escape(anchor.id)}"]`;
  const row = (anchor.rowKey && Array.from(viewport.querySelectorAll<HTMLElement>(selector)).find(el => rowKey(el) === anchor.rowKey))
    || viewport.querySelector<HTMLElement>(selector);
  if (!row) return;
  const rect = row.getBoundingClientRect();
  const top = rect.top - viewport.getBoundingClientRect().top;
  if (switching && top >= 0 && top + rect.height <= viewport.clientHeight) return row;
  const offset = switching
    ? Math.max(0, Math.min(anchor.offset, viewport.clientHeight - rect.height))
    : anchor.offset <= -rect.height ? 0 : anchor.offset;
  viewport.scrollTop += top - offset;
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

  function attach(viewport: HTMLElement, content?: HTMLElement, canFollow = () => true) {
    const restore = saved;
    saved = undefined;
    if (!content) {
      viewport.scrollTop = restore?.top ?? 0;
      return;
    }

    const nativeAnchor = viewport.style.overflowAnchor;
    let lastTop = viewport.scrollTop;
    function align() {
      // A live post can mount the stream before the requested page arrives.
      if (typeof anchor === 'function') {
        const target = anchor();
        if (!target) return;
        anchor = target;
      }
      if (anchor === 'bottom') viewport.scrollTop = viewport.scrollHeight;
      else if (anchor?.isConnected) anchor.scrollIntoView({ behavior: 'instant', block: 'center' });
      else return setAnchor?.(null);
      lastTop = viewport.scrollTop;
    }

    const observer = new ResizeObserver(align);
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
      if (anchor) align();
    };

    function onScroll() {
      // A scroll event from our own write can arrive after the next layout change.
      if (viewport.scrollTop === lastTop) return;
      const down = viewport.scrollTop > lastTop;
      lastTop = viewport.scrollTop;
      const next = canFollow() && (down || anchor === 'bottom') && nearBottom(viewport) ? 'bottom' : null;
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
      setAnchor?.(null);
      setAnchor = undefined;
    };
  }

  return {
    attach,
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

export function visibleAnchor(viewport: HTMLElement) {
  const top = viewport.getBoundingClientRect().top;
  const rows = viewport.querySelectorAll<HTMLElement>('[data-item-id]:not([data-item-id^="queued-"])');
  let first;
  for (const row of rows) {
    const rect = row.getBoundingClientRect();
    if (rect.bottom <= top || !rect.height) continue;
    const anchor = { id: row.dataset.itemId!, offset: rect.top - top };
    // The first post can lose its timestamp when an older page joins the same capture group.
    if (row !== rows[0]) return anchor;
    first = anchor;
  }
  return first;
}

export function restoreAnchor(viewport: HTMLElement, anchor?: { id: string; offset: number }) {
  if (!anchor) return false;
  windows.get(viewport)?.(anchor.id);
  const row = viewport.querySelector<HTMLElement>(`[data-item-id="${CSS.escape(anchor.id)}"]`);
  if (!row) return false;
  viewport.scrollTop += row.getBoundingClientRect().top - viewport.getBoundingClientRect().top - anchor.offset;
  return true;
}

export function mergeHistory(current: Item[], page: Item[], direction: 'older' | 'newer') {
  const ids = new Set(current.map(item => item.id));
  const next = page.filter(item => !ids.has(item.id));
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
