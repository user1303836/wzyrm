<script lang="ts">
  import { flushSync, untrack, type Snippet } from 'svelte';
  import { adjustFeedScroll, realignPinnedBottom, registerFeedWindow, setFeedScrollTop, type FeedAnchor } from '../lib/feedScroll';
  import {
    computeResizeScrollDelta,
    computeWindowBounds,
    estimateStreamRowHeight,
    rowHeightSignature,
    shouldVirtualizeStream,
    type MeasuredResizeRow
  } from '../lib/streamWindow';
  import type { Item } from '../lib/types';

  let { items, viewport, headAtTop, focused, jump, anchor, reading, children }: {
    items: Item[];
    viewport?: HTMLElement;
    headAtTop: boolean;
    focused: string | null;
    jump: string | null;
    anchor?: FeedAnchor;
    reading: () => boolean;
    children: Snippet<[Item, number]>;
  } = $props();

  const heights = new Map<string, { height: number; sig: string }>();
  const mounted = new Map<string, HTMLElement>();
  let top = $state<number>();
  let viewHeight = $state(900);
  let contentWidth = $state(768);
  let topInset = $state(16);
  let revision = $state(0);
  let syncing = false;

  const virtual = $derived(shouldVirtualizeStream(items));
  const widthBucket = $derived(Math.round(contentWidth / 4) * 4);

  const entries = $derived(
    items.map((item, index) => {
      const prev = items[index - 1];
      return {
        item,
        index,
        estimate: virtual ? estimateStreamRowHeight(item, prev, contentWidth) : 0,
        sig: virtual ? rowHeightSignature(item, prev, widthBucket) : ''
      };
    })
  );
  const indexById = $derived(new Map(entries.map(row => [row.item.id, row.index])));
  const positions = $derived.by(() => {
    void revision;
    const offsets = [0];
    for (const row of entries) {
      const cached = heights.get(row.item.id);
      const height = cached && cached.sig === row.sig ? cached.height : row.estimate;
      offsets.push(offsets[offsets.length - 1] + height);
    }
    return offsets;
  });
  const totalHeight = $derived(Math.floor(positions[items.length] ?? 0));

  const focusedIndex = $derived(focused ? indexById.get(focused) ?? -1 : -1);
  const jumpIndex = $derived(jump ? indexById.get(jump) ?? -1 : -1);
  const windowTop = $derived.by(() => {
    // Keep the reader's row mounted in the first render of the expanded page.
    if (anchor) {
      const i = indexById.get(anchor.id);
      if (i !== undefined) return Math.max(0, Math.min(positions[i] - anchor.offset, positions[i + 1] - 1));
    }
    return top ?? (jumpIndex >= 0 ? positions[jumpIndex] - viewHeight / 2 :
      headAtTop ? 0 : Math.max(0, positions[items.length] - viewHeight));
  });

  const range = $derived.by(() => {
    if (!virtual) {
      return {
        rows: entries.map(row => ({ entry: row, gap: 0 })),
        tail: 0,
        first: 0,
        last: entries.length - 1
      };
    }
    const { first, last } = computeWindowBounds(positions, items.length, windowTop, viewHeight);
    const indices = new Set<number>();
    if (items.length > 0) indices.add(headAtTop ? 0 : items.length - 1);
    for (let i = first; i <= last; i++) indices.add(i);
    if (anchor) {
      const i = indexById.get(anchor.id);
      if (i !== undefined) indices.add(i);
    }
    if (focusedIndex >= 0) {
      for (let i = Math.max(0, focusedIndex - 1); i <= Math.min(items.length - 1, focusedIndex + 1); i++) indices.add(i);
    }
    // Center a search hit with both neighbours already in flow, even before the scroll event.
    if (jumpIndex >= 0) {
      for (let i = Math.max(0, jumpIndex - 12); i <= Math.min(items.length - 1, jumpIndex + 12); i++) indices.add(i);
    }
    // Editors, expanded previews, playback and user selections must survive scrolling away.
    for (const [id, node] of mounted) {
      const i = indexById.get(id);
      if (i === undefined || indices.has(i)) continue;
      const selection = window.getSelection();
      if (node.contains(document.activeElement) || node.querySelector('[data-keep-mounted], .revealed') ||
          (selection && !selection.isCollapsed && selection.containsNode(node, true)) ||
          Array.from(node.querySelectorAll<HTMLMediaElement>('video, audio')).some(el => !el.paused || el.currentTime > 0)) {
        indices.add(i);
      }
    }
    let prev = 0;
    const rows = [...indices].sort((a, b) => a - b).map(index => {
      const gap = positions[index] - positions[prev];
      prev = index + 1;
      return { entry: entries[index], gap };
    });
    return { rows, tail: positions[items.length] - positions[prev], first, last };
  });

  function readContentTop(el: HTMLElement) {
    return Math.max(0, el.scrollTop - topInset);
  }

  function readLayoutMetrics(el: HTMLElement) {
    const style = getComputedStyle(el);
    const padTop = parseFloat(style.paddingTop) || 0;
    const padX = (parseFloat(style.paddingLeft) || 0) + (parseFloat(style.paddingRight) || 0);
    const inner = el.firstElementChild instanceof HTMLElement && el.firstElementChild.clientWidth > 0
      ? el.firstElementChild.clientWidth
      : Math.max(240, el.clientWidth - padX);
    return { height: el.clientHeight || 900, width: Math.min(768, inner), inset: padTop };
  }

  function findVisibleAnchor(el: HTMLElement): { id: string; visualTop: number } | null {
    const vpRect = el.getBoundingClientRect();
    let fallback: { id: string; visualTop: number } | null = null;
    for (const node of el.querySelectorAll<HTMLElement>('[data-stream-index]')) {
      const rect = node.getBoundingClientRect();
      if (rect.height <= 0 || rect.bottom <= vpRect.top + 1 || rect.top >= vpRect.bottom - 1) continue;
      const index = Number(node.dataset.streamIndex);
      const item = items[index];
      if (!item) continue;
      const candidate = { id: item.id, visualTop: rect.top - vpRect.top };
      if (!fallback) fallback = candidate;
      if (rect.top >= vpRect.top - 1) return candidate;
    }
    return fallback;
  }

  function measureMounted(): boolean {
    let changed = false;
    for (const [id, node] of mounted) {
      if (!node.isConnected) continue;
      const index = Number(node.dataset.streamIndex);
      const row = entries[index];
      if (!row || row.item.id !== id) continue;
      const height = node.getBoundingClientRect().height;
      if (height <= 0) continue;
      const prev = heights.get(id);
      if (!prev || Math.abs(prev.height - height) >= 0.5 || prev.sig !== row.sig) {
        heights.set(id, { height, sig: row.sig });
        changed = true;
      }
    }
    return changed;
  }

  function lockAnchor(el: HTMLElement, saved: { id: string; visualTop: number } | null, force = false): boolean {
    if (!saved || (!force && (!reading() || anchor))) return false;
    const node = mounted.get(saved.id);
    if (!node?.isConnected) return false;
    const drift = (node.getBoundingClientRect().top - el.getBoundingClientRect().top) - saved.visualTop;
    if (Math.abs(drift) < 0.5) return false;
    adjustFeedScroll(el, drift);
    return true;
  }

  // Mount new rows, measure them, and lock the visible anchor BEFORE the browser paints.
  function syncWindow(el: HTMLElement) {
    if (syncing || !virtual || !el.isConnected || anchor) return;
    syncing = true;
    try {
      const wasAtHeadTopEnd = headAtTop && el.scrollTop + el.clientHeight >= el.scrollHeight - 2;
      const saved = reading() ? findVisibleAnchor(el) : null;
      const nextTop = readContentTop(el);

      flushSync(() => {
        top = nextTop;
      });

      const measured = measureMounted();
      let shifted = false;
      if (wasAtHeadTopEnd && reading() && el.scrollTop + el.clientHeight < el.scrollHeight - 1) {
        setFeedScrollTop(el, el.scrollHeight);
        shifted = true;
      } else {
        shifted = lockAnchor(el, saved);
      }

      if (measured || shifted) {
        flushSync(() => {
          if (measured) revision++;
          top = readContentTop(el);
        });
        // Bounded second pass in case committing new heights mounted additional rows.
        if (measureMounted()) {
          if (wasAtHeadTopEnd && reading() && el.scrollTop + el.clientHeight < el.scrollHeight - 1) {
            setFeedScrollTop(el, el.scrollHeight);
          } else {
            lockAnchor(el, saved);
          }
          flushSync(() => {
            revision++;
            top = readContentTop(el);
          });
        }
      }
      if (!reading()) {
        realignPinnedBottom(el);
        const alignedTop = readContentTop(el);
        if (Math.abs(alignedTop - (top ?? 0)) >= 0.5) {
          flushSync(() => { top = alignedTop; });
        }
      }
    } finally {
      syncing = false;
    }
  }

  // Handles late height changes on already-mounted rows (embeds expanding, tags, slow media, etc.).
  const observer = new ResizeObserver(resizeEntries => {
    if (!virtual || !viewport || syncing || anchor) return;
    const vpRect = viewport.getBoundingClientRect();
    const changed: (MeasuredResizeRow & { id: string; height: number; sig: string })[] = [];
    for (const entry of resizeEntries) {
      const node = entry.target as HTMLElement;
      if (!node.isConnected) continue;
      const index = Number(node.dataset.streamIndex);
      const row = entries[index];
      if (!row) continue;
      const rect = node.getBoundingClientRect();
      if (rect.height <= 0) continue;
      const prev = heights.get(row.item.id);
      const wasMeasured = Boolean(prev && prev.sig === row.sig);
      const oldHeight = wasMeasured ? prev!.height : (positions[index + 1] - positions[index]);
      if (wasMeasured && Math.abs(prev!.height - rect.height) < 0.5) continue;
      changed.push({
        index,
        id: row.item.id,
        height: rect.height,
        sig: row.sig,
        diff: rect.height - oldHeight,
        top: rect.top - vpRect.top,
        bottom: rect.bottom - vpRect.top,
        wasMeasured
      });
    }
    if (!changed.length) return;

    const totalGrowth = changed.reduce((sum, row) => sum + Math.max(0, row.diff), 0);
    const atHeadTopEnd = headAtTop && viewport.scrollTop + viewport.clientHeight >= viewport.scrollHeight - totalGrowth - 2;
    const delta = computeResizeScrollDelta(changed);
    for (const row of changed) {
      heights.set(row.id, { height: row.height, sig: row.sig });
    }

    syncing = true;
    try {
      if (reading()) {
        if (atHeadTopEnd) {
          setFeedScrollTop(viewport, viewport.scrollHeight);
        } else if (Math.abs(delta) >= 0.5) {
          adjustFeedScroll(viewport, delta);
        }
      }
      const saved = reading() && !atHeadTopEnd ? findVisibleAnchor(viewport) : null;
      flushSync(() => {
        revision++;
        if (top !== undefined) top = readContentTop(viewport);
      });
      if (measureMounted()) {
        if (atHeadTopEnd && reading()) setFeedScrollTop(viewport, viewport.scrollHeight);
        else lockAnchor(viewport, saved);
        flushSync(() => {
          revision++;
          if (top !== undefined) top = readContentTop(viewport);
        });
      }
      if (!reading()) {
        realignPinnedBottom(viewport);
        if (top !== undefined) {
          const alignedTop = readContentTop(viewport);
          if (Math.abs(alignedTop - top) >= 0.5) {
            flushSync(() => { top = alignedTop; });
          }
        }
      }
    } finally {
      syncing = false;
    }
  });

  function measure(node: HTMLElement, id: string) {
    mounted.set(id, node);
    observer.observe(node);
    return { destroy() { mounted.delete(id); observer.unobserve(node); } };
  }

  // A programmatic anchor already uses the next layout. Don't compensate for these heights twice.
  function measureAnchor() {
    if (!viewport) return;
    if (measureMounted()) revision++;
  }

  $effect(() => {
    if (heights.size > items.length + 250) {
      const keep = indexById;
      for (const id of heights.keys()) {
        if (!keep.has(id)) heights.delete(id);
      }
    }
  });

  $effect(() => {
    if (virtual && jumpIndex >= 0) untrack(measureAnchor);
  });

  $effect(() => {
    if (!virtual || !viewport) {
      top = undefined;
      return;
    }
    const el = viewport;
    el.dataset.streamVirtual = 'true';
    const initial = readLayoutMetrics(el);
    viewHeight = initial.height;
    contentWidth = initial.width;
    topInset = initial.inset;

    let frame = 0;
    const update = () => {
      frame = 0;
      syncWindow(el);
    };
    const scroll = () => {
      if (syncing || anchor) return;
      const contentTop = readContentTop(el);
      const nearTopEdge = range.first > 0 && contentTop < positions[range.first] + viewHeight;
      const nearBottomEdge = range.last < items.length - 1 &&
        contentTop + viewHeight > positions[range.last + 1] - viewHeight;
      if (nearTopEdge || nearBottomEdge) {
        if (frame) {
          cancelAnimationFrame(frame);
          frame = 0;
        }
        syncWindow(el);
      } else if (!frame) {
        frame = requestAnimationFrame(update);
      }
    };
    const resize = new ResizeObserver(() => {
      if (syncing || !el.isConnected) return;
      const next = readLayoutMetrics(el);
      const widthChanged = Math.abs(next.width - contentWidth) >= 4;
      const heightChanged = Math.abs(next.height - viewHeight) >= 1;
      const insetChanged = Math.abs(next.inset - topInset) >= 1;
      if (!widthChanged && !heightChanged && !insetChanged) return;
      if (!widthChanged) {
        viewHeight = next.height;
        topInset = next.inset;
        return;
      }
      syncing = true;
      try {
        const saved = reading() && !anchor ? findVisibleAnchor(el) : null;
        flushSync(() => {
          viewHeight = next.height;
          contentWidth = next.width;
          topInset = next.inset;
        });
        const measured = measureMounted();
        const shifted = lockAnchor(el, saved);
        if (measured || shifted) {
          flushSync(() => {
            if (measured) revision++;
            if (top !== undefined) top = readContentTop(el);
          });
        }
      } finally {
        syncing = false;
      }
    });
    resize.observe(el);
    el.addEventListener('scroll', scroll, { passive: true });
    frame = requestAnimationFrame(update);

    const unregister = registerFeedWindow(el, id => {
      const i = indexById.get(id);
      if (i === undefined) return;
      syncing = true;
      try {
        if (anchor?.id !== id || !mounted.has(id)) {
          flushSync(() => { top = Math.max(0, positions[i] - viewHeight / 2); });
        }
        if (measureMounted()) {
          flushSync(() => { revision++; });
        }
      } finally {
        syncing = false;
      }
      return () => {
        syncing = true;
        try {
          const saved = mounted.get(id);
          const visualTop = saved?.isConnected
            ? saved.getBoundingClientRect().top - el.getBoundingClientRect().top
            : null;
          flushSync(() => { top = readContentTop(el); });
          const measured = measureMounted();
          let shifted = false;
          if (visualTop !== null) {
            shifted = lockAnchor(el, { id, visualTop }, true);
          }
          if (measured || shifted) {
            flushSync(() => {
              if (measured) revision++;
              top = readContentTop(el);
            });
          }
        } finally {
          syncing = false;
        }
      };
    });

    return () => {
      cancelAnimationFrame(frame);
      el.removeEventListener('scroll', scroll);
      unregister();
      resize.disconnect();
      delete el.dataset.streamVirtual;
    };
  });
</script>

<!-- Hold the container height floor while keyed rows unmount so Chromium never clamps scrollTop mid-update. -->
<div style:min-height={virtual && totalHeight > 0 ? `${totalHeight}px` : undefined}
  style:overflow-anchor={virtual ? 'none' : undefined}>
  {#each range.rows as { entry: row, gap } (row.item.id)}
    {#if gap}<div style:height={gap + 'px'} style:overflow-anchor="none"></div>{/if}
    <div class={['space-y-0.5', row.index < items.length - 1 && 'pb-0.5']} data-stream-index={row.index} use:measure={row.item.id}
      style:overflow-anchor={virtual ? 'none' : undefined}>
      {@render children(row.item, row.index)}
    </div>
  {/each}
  {#if range.tail}<div style:height={range.tail + 'px'} style:overflow-anchor="none"></div>{/if}
</div>

<style>
  :global([data-wzyrm-part="feed"][data-stream-virtual="true"]) {
    overflow-anchor: none;
  }
</style>
