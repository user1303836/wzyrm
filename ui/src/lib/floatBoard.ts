export interface FloatDimensions {
  width: number;
  height: number;
}

export const FLOAT_BOTTOM_PIN_THRESHOLD_PX = 4;

export interface FloatTileRect {
  id: string;
  top: number;
  bottom: number;
}

export interface FloatScrollMetrics {
  scrollTop: number;
  scrollHeight: number;
  clientHeight: number;
  clientWidth: number;
}

export interface FloatScrollAnchor {
  id: string;
  offset: number;
}

export interface FloatScrollSnapshot extends FloatScrollMetrics {
  pinnedBottom: boolean;
  anchor: FloatScrollAnchor | null;
}

export interface FloatScrollAdjustment {
  mode: 'none' | 'bottom' | 'offset';
  scrollTop: number;
  nextSnapshot: FloatScrollSnapshot;
}

export interface FloatScrollAnchorHandle {
  reconcile: () => void;
  reset: () => void;
  destroy: () => void;
}

export function floatImageDimensions(
  file?: { width?: number | null; height?: number | null } | null
): FloatDimensions | null {
  const w = file?.width;
  const h = file?.height;
  if (typeof w !== 'number' || typeof h !== 'number') return null;
  if (!Number.isFinite(w) || !Number.isFinite(h) || w <= 0 || h <= 0) return null;
  const width = Math.round(w);
  const height = Math.round(h);
  if (width <= 0 || height <= 0) return null;
  return { width, height };
}

export function floatAspectRatioStyle(
  file?: { width?: number | null; height?: number | null } | null
): string | undefined {
  const dims = floatImageDimensions(file);
  return dims ? `${dims.width} / ${dims.height}` : undefined;
}

export function pickFloatAnchor(
  tiles: readonly FloatTileRect[],
  clientHeight: number
): FloatScrollAnchor | null {
  if (!Number.isFinite(clientHeight) || clientHeight <= 0) return null;
  let best: FloatScrollAnchor | null = null;
  let bestOverlap = 0;
  for (const tile of tiles) {
    if (tile.bottom <= tile.top) continue;
    const overlap = Math.min(tile.bottom, clientHeight) - Math.max(tile.top, 0);
    if (overlap <= 1) continue;
    if (overlap > bestOverlap + 0.5) {
      bestOverlap = overlap;
      best = { id: tile.id, offset: tile.top };
    }
  }
  return best;
}

export function captureFloatScrollSnapshot(
  metrics: FloatScrollMetrics,
  tiles: readonly FloatTileRect[],
  prev?: FloatScrollSnapshot | null
): FloatScrollSnapshot {
  const maxScroll = Math.max(0, metrics.scrollHeight - metrics.clientHeight);
  const remaining = Math.max(0, maxScroll - metrics.scrollTop);
  let pinnedBottom = false;
  if (maxScroll > 0 && metrics.scrollTop > 0.5) {
    if (prev && metrics.scrollTop < prev.scrollTop - 0.5) {
      pinnedBottom = remaining <= 2;
    } else {
      pinnedBottom = remaining <= FLOAT_BOTTOM_PIN_THRESHOLD_PX;
    }
  }
  const anchor = !pinnedBottom && metrics.scrollTop <= 0.5
    ? null
    : pickFloatAnchor(tiles, metrics.clientHeight);
  return { ...metrics, pinnedBottom, anchor };
}

export function computeFloatScrollAdjustment(
  prev: FloatScrollSnapshot,
  current: FloatScrollMetrics,
  tiles: readonly FloatTileRect[]
): FloatScrollAdjustment {
  const prevMaxScroll = Math.max(0, prev.scrollHeight - prev.clientHeight);
  const currMaxScroll = Math.max(0, current.scrollHeight - current.clientHeight);
  const viewportResized =
    Math.abs(current.clientWidth - prev.clientWidth) > 0.5 ||
    Math.abs(current.clientHeight - prev.clientHeight) > 0.5;

  if (viewportResized) {
    if (prev.pinnedBottom && currMaxScroll > 0) {
      const needsScroll = currMaxScroll - current.scrollTop > 0.5;
      return {
        mode: needsScroll ? 'bottom' : 'none',
        scrollTop: needsScroll ? currMaxScroll : current.scrollTop,
        nextSnapshot: {
          ...current,
          scrollTop: needsScroll ? currMaxScroll : current.scrollTop,
          pinnedBottom: true,
          anchor: prev.anchor
        }
      };
    }
    return {
      mode: 'none',
      scrollTop: current.scrollTop,
      nextSnapshot: captureFloatScrollSnapshot(current, tiles, null)
    };
  }

  const scrollMoved = Math.abs(current.scrollTop - prev.scrollTop) > 0.5;
  if (scrollMoved) {
    // Content shrinking clamps scrollTop downward automatically; keep bottom pin if still at the edge.
    const clampedToBottom =
      prev.pinnedBottom &&
      current.scrollTop < prev.scrollTop &&
      currMaxScroll - current.scrollTop <= FLOAT_BOTTOM_PIN_THRESHOLD_PX;

    if (!clampedToBottom) {
      const scrolledToPrevBottom =
        !prev.pinnedBottom &&
        current.scrollTop > prev.scrollTop + 0.5 &&
        prevMaxScroll > 0 &&
        prevMaxScroll - current.scrollTop <= FLOAT_BOTTOM_PIN_THRESHOLD_PX;

      if (scrolledToPrevBottom) {
        const needsScroll = currMaxScroll - current.scrollTop > 0.5;
        return {
          mode: needsScroll ? 'bottom' : 'none',
          scrollTop: needsScroll ? currMaxScroll : current.scrollTop,
          nextSnapshot: {
            ...current,
            scrollTop: needsScroll ? currMaxScroll : current.scrollTop,
            pinnedBottom: currMaxScroll > 0,
            anchor: pickFloatAnchor(tiles, current.clientHeight)
          }
        };
      }

      // User scrolled before the async scroll event arrived; adopt their new position without fighting it.
      return {
        mode: 'none',
        scrollTop: current.scrollTop,
        nextSnapshot: captureFloatScrollSnapshot(current, tiles, prev)
      };
    }
  }

  if (prev.pinnedBottom) {
    if (currMaxScroll <= 0) {
      return {
        mode: 'none',
        scrollTop: 0,
        nextSnapshot: { ...current, scrollTop: 0, pinnedBottom: false, anchor: null }
      };
    }
    if (currMaxScroll - current.scrollTop > 0.5) {
      return {
        mode: 'bottom',
        scrollTop: currMaxScroll,
        nextSnapshot: { ...current, scrollTop: currMaxScroll, pinnedBottom: true, anchor: prev.anchor }
      };
    }
    return {
      mode: 'none',
      scrollTop: current.scrollTop,
      nextSnapshot: {
        ...current,
        pinnedBottom: true,
        anchor: pickFloatAnchor(tiles, current.clientHeight)
      }
    };
  }

  if (prev.anchor) {
    const targetTile = tiles.find((tile) => tile.id === prev.anchor!.id);
    if (targetTile) {
      const delta = targetTile.top - prev.anchor.offset;
      if (Math.abs(delta) > 0.5) {
        const nextTop = Math.max(0, Math.min(currMaxScroll, current.scrollTop + delta));
        if (Math.abs(nextTop - current.scrollTop) > 0.5) {
          return {
            mode: 'offset',
            scrollTop: nextTop,
            nextSnapshot: {
              ...current,
              scrollTop: nextTop,
              pinnedBottom: false,
              anchor: { id: prev.anchor.id, offset: prev.anchor.offset }
            }
          };
        }
      }
      // Keep the original anchor offset untouched while sub-pixel noise is below threshold to prevent drift.
      return {
        mode: 'none',
        scrollTop: current.scrollTop,
        nextSnapshot: {
          ...current,
          pinnedBottom: false,
          anchor: prev.anchor
        }
      };
    }
  }

  return {
    mode: 'none',
    scrollTop: current.scrollTop,
    nextSnapshot: captureFloatScrollSnapshot(current, tiles, null)
  };
}

export function createFloatScrollAnchor(
  scroller: HTMLElement,
  grid: HTMLElement
): FloatScrollAnchorHandle {
  const previousOverflowAnchor = scroller.style.overflowAnchor;
  // Disable engine-specific native anchoring so Chromium, Firefox and WebKit use one deterministic path.
  scroller.style.overflowAnchor = 'none';

  const readMetrics = (): FloatScrollMetrics => ({
    scrollTop: scroller.scrollTop,
    scrollHeight: scroller.scrollHeight,
    clientHeight: scroller.clientHeight,
    clientWidth: scroller.clientWidth
  });

  const readTiles = (): FloatTileRect[] => {
    const scrollerTop = scroller.getBoundingClientRect().top;
    const rects: FloatTileRect[] = [];
    for (const el of grid.querySelectorAll<HTMLElement>('[data-float-tile-id]')) {
      const id = el.dataset.floatTileId;
      if (!id) continue;
      const rect = el.getBoundingClientRect();
      rects.push({
        id,
        top: rect.top - scrollerTop,
        bottom: rect.bottom - scrollerTop
      });
    }
    return rects;
  };

  let snapshot = captureFloatScrollSnapshot(readMetrics(), readTiles(), null);
  let destroyed = false;

  const observeAll = () => {
    observer?.disconnect();
    if (!observer || destroyed) return;
    observer.observe(scroller);
    observer.observe(grid);
    for (const el of grid.querySelectorAll<HTMLElement>('[data-float-tile-id]')) {
      observer.observe(el);
    }
  };

  const reconcile = () => {
    if (destroyed) return;
    const metrics = readMetrics();
    const tiles = readTiles();
    const adjustment = computeFloatScrollAdjustment(snapshot, metrics, tiles);

    if (adjustment.mode === 'bottom') {
      scroller.scrollTop = scroller.scrollHeight;
      const applied = readMetrics();
      const appliedTiles = readTiles();
      const maxScroll = Math.max(0, applied.scrollHeight - applied.clientHeight);
      snapshot = {
        ...applied,
        pinnedBottom: maxScroll > 0 && maxScroll - applied.scrollTop <= FLOAT_BOTTOM_PIN_THRESHOLD_PX,
        anchor: pickFloatAnchor(appliedTiles, applied.clientHeight)
      };
      return;
    }

    if (adjustment.mode === 'offset') {
      scroller.scrollTop = adjustment.scrollTop;
      const applied = readMetrics();
      const appliedTiles = readTiles();
      const locked = adjustment.nextSnapshot.anchor
        ? appliedTiles.find((tile) => tile.id === adjustment.nextSnapshot.anchor!.id)
        : undefined;
      const anchor =
        applied.scrollTop <= 0.5
          ? null
          : locked && locked.bottom > 1 && locked.top < applied.clientHeight - 1
            ? { id: locked.id, offset: locked.top }
            : pickFloatAnchor(appliedTiles, applied.clientHeight);
      snapshot = {
        ...applied,
        pinnedBottom: false,
        anchor
      };
      return;
    }

    snapshot = adjustment.nextSnapshot;
  };

  const onScroll = () => {
    if (destroyed) return;
    const metrics = readMetrics();
    // Ignore async scroll events echoed from our own programmatic adjustment, even if another tile resized since.
    if (Math.abs(metrics.scrollTop - snapshot.scrollTop) <= 0.5) return;
    snapshot = captureFloatScrollSnapshot(metrics, readTiles(), snapshot);
  };

  const reset = () => {
    if (destroyed) return;
    observeAll();
    snapshot = captureFloatScrollSnapshot(readMetrics(), readTiles(), null);
  };

  const observer = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(reconcile) : null;
  observeAll();
  scroller.addEventListener('scroll', onScroll, { passive: true });

  return {
    reconcile,
    reset,
    destroy() {
      if (destroyed) return;
      destroyed = true;
      observer?.disconnect();
      scroller.removeEventListener('scroll', onScroll);
      scroller.style.overflowAnchor = previousOverflowAnchor;
    }
  };
}
