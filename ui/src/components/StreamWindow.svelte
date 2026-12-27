<script lang="ts">
  import { flushSync, untrack, type Snippet } from 'svelte';
  import { registerFeedWindow, type FeedAnchor } from '../lib/feedScroll';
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

  const overscan = 1050;
  const heights = new WeakMap<Item, number>();
  const mounted = new Map<string, HTMLElement>();
  let top = $state<number>();
  let viewHeight = $state(900);
  let revision = $state(0);
  // Small text pages are cheap and keep native text selection across the whole page.
  const virtual = $derived(items.length > 200 || (items.length > 40 &&
    items.reduce((cost, item) => cost + (item.attachments?.length ?? 0) + Number(item.body.length > 250), 0) >= 40));

  function estimate(item: Item) {
    const photos = item.attachments?.filter(file => file.kind === 'image').length ?? 0;
    return 44 + Math.min(400, Math.ceil(item.body.length / 85) * 22) + (item.links?.length ? 120 : 0) +
      (photos || item.attachments?.some(file => file.kind === 'video') ? 420 : item.attachments?.length ? 110 : 0);
  }

  const entries = $derived(items.map((item, index) => ({ item, index, estimate: virtual ? estimate(item) : 0 })));
  const indexById = $derived(new Map(entries.map(row => [row.item.id, row.index])));
  const positions = $derived.by(() => {
    void revision;
    const offsets = [0];
    for (const row of entries) offsets.push(offsets[offsets.length - 1] + (heights.get(row.item) ?? row.estimate));
    return offsets;
  });

  function indexAt(y: number) {
    let start = 0, end = items.length;
    while (start < end) {
      const mid = (start + end) >>> 1;
      if (positions[mid + 1] <= y) start = mid + 1;
      else end = mid;
    }
    return Math.min(start, items.length - 1);
  }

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
    if (!virtual) return { rows: entries.map(row => ({ entry: row, gap: 0 })), tail: 0 };
    const first = indexAt(windowTop - overscan);
    const last = indexAt(windowTop + viewHeight + overscan);
    const indices = new Set([headAtTop ? 0 : items.length - 1]);
    for (let i = first; i <= last; i++) indices.add(i);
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
    return { rows, tail: positions[items.length] - positions[prev] };
  });

  const observer = new ResizeObserver(entries => {
    if (!virtual || !viewport) return;
    const first = indexAt(windowTop);
    // A fling can reach the estimated end before the last cards have been measured.
    const atEnd = headAtTop && windowTop + viewHeight >= positions[items.length] - 1;
    let delta = 0, changed = false;
    for (const entry of entries) {
      const node = entry.target as HTMLElement;
      const i = Number(node.dataset.streamIndex);
      const height = entry.borderBoxSize[0].blockSize;
      if (!height || !items[i] || heights.get(items[i]) === height) continue;
      if (i < first) delta += height - (positions[i + 1] - positions[i]);
      heights.set(items[i], height);
      changed = true;
    }
    if (changed) revision++;
    if (changed && (delta || atEnd) && reading() && viewport.scrollTop === top) {
      viewport.scrollTop = atEnd ? viewport.scrollHeight : viewport.scrollTop + delta;
      top = viewport.scrollTop;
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
    for (const node of viewport.querySelectorAll<HTMLElement>('[data-stream-index]')) {
      const i = Number(node.dataset.streamIndex);
      if (items[i]) heights.set(items[i], node.getBoundingClientRect().height);
    }
    revision++;
  }

  $effect(() => {
    if (virtual && jumpIndex >= 0) untrack(measureAnchor);
  });

  $effect(() => {
    if (!virtual || !viewport) return;
    const el = viewport;
    let frame = 0;
    const update = () => {
      frame = 0;
      top = el.scrollTop;
    };
    const scroll = () => {
      if (Math.abs(el.scrollTop - windowTop) > overscan) top = el.scrollTop;
      else if (!frame) frame = requestAnimationFrame(update);
    };
    const resize = new ResizeObserver(([entry]) => { viewHeight = entry.contentRect.height; });
    resize.observe(el);
    el.addEventListener('scroll', scroll, { passive: true });
    frame = requestAnimationFrame(update);
    const unregister = registerFeedWindow(el, id => {
      const i = indexById.get(id);
      if (i !== undefined) {
        if (anchor?.id !== id) flushSync(() => top = Math.max(0, positions[i] - viewHeight / 2));
        measureAnchor();
        return () => { top = el.scrollTop; };
      }
    });
    return () => {
      cancelAnimationFrame(frame);
      el.removeEventListener('scroll', scroll);
      unregister();
      resize.disconnect();
    };
  });
</script>

{#each range.rows as { entry: row, gap } (row.item.id)}
  {#if gap}<div style:height={gap + 'px'} style:overflow-anchor="none"></div>{/if}
  <div class={['space-y-0.5', row.index < items.length - 1 && 'pb-0.5']} data-stream-index={row.index} use:measure={row.item.id}
    style:overflow-anchor={virtual ? 'none' : undefined}>
    {@render children(row.item, row.index)}
  </div>
{/each}
{#if range.tail}<div style:height={range.tail + 'px'} style:overflow-anchor="none"></div>{/if}
