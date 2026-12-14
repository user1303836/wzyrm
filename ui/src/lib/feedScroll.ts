type Anchor = 'bottom' | HTMLElement | (() => HTMLElement | null) | null;

export interface FeedAnchor {
  id: string;
  attachment?: string;
  offset: number;
}

export function captureFeedAnchor(viewport: HTMLElement, focused?: string | null): FeedAnchor | undefined {
  const bounds = viewport.getBoundingClientRect();
  const active = focused !== undefined && document.activeElement?.closest<HTMLElement>('[data-item-id]');
  const preferred = active && viewport.contains(active) ? active
    : focused && viewport.querySelector<HTMLElement>(`[data-item-id="${CSS.escape(focused)}"]`);
  function measure(row: HTMLElement): FeedAnchor {
    return { id: row.dataset.itemId!, attachment: row.dataset.attachmentId, offset: row.getBoundingClientRect().top - bounds.top };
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
  const selector = `[data-item-id="${CSS.escape(anchor.id)}"]`;
  const row = (anchor.attachment && viewport.querySelector<HTMLElement>(`${selector}[data-attachment-id="${CSS.escape(anchor.attachment)}"]`))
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

export function createFeedScroll(jumpId?: string) {
  let saved: { top: number; pinned: boolean } | undefined;
  let anchor: Anchor = null;
  let setAnchor: ((anchor: Anchor) => void) | undefined;

  function attach(viewport: HTMLElement, content?: HTMLElement) {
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
      const next = (down || anchor === 'bottom') && nearBottom(viewport) ? 'bottom' : null;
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
