<script lang="ts">
  import { isCompositionKey } from '../lib/hotkeys';
  import { onDestroy, tick, untrack } from 'svelte';
  import { channelLabel } from '../lib/channels';
  import { openContextMenu, renameFileAction, type ContextMenuEntry } from '../lib/contextMenu';
  import { watchDragReset } from '../lib/dragPreview';
  import { edgeVelocity } from '../lib/edgeScroll';
  import { filenameSuffix } from '../lib/filename';
  import { isTauri } from '../lib/native';
  import { shelfDetails, shelfRange, waveformPath, type ShelfLayout } from '../lib/shelfView';
  import type { ShelfEntry } from '../lib/shelf';
  import type { Attachment } from '../lib/types';
  import AssetThumbnail from './AssetThumbnail.svelte';
  import Icon from './Icon.svelte';

  let {
    entries, layout, selected, small = false, manual, onSelect, onPreview, onReveal, onRemove,
    onMove, onCarry, onWarm, onCancelWarm, onRename
  }: {
    entries: ShelfEntry[];
    layout: ShelfLayout;
    selected: Set<string>;
    small?: boolean;
    manual: boolean;
    onSelect: (entry: ShelfEntry, range: boolean, from?: ShelfEntry) => void;
    onPreview: (entry: ShelfEntry) => void;
    onRename: (file: Attachment) => void;
    onReveal: (entry: ShelfEntry) => void;
    onRemove: (keys: string[]) => Promise<void>;
    onMove: (from: string, to: string) => Promise<void>;
    onCarry: (event: PointerEvent | DragEvent, entry: ShelfEntry, start: (event: PointerEvent) => boolean, started: () => void) => void;
    onWarm: (entry: ShelfEntry) => void;
    onCancelWarm: () => void;
  } = $props();

  const native = isTauri();
  const reorderType = 'application/x-wzyrm-shelf-entry';
  const strip = $derived(layout === 'strip');
  const list = $derived(layout === 'list');
  let track: HTMLDivElement;
  let width = $state(0);
  let height = $state(0);
  let offset = $state(0);
  const columns = $derived(layout === 'grid' ? Math.max(1, Math.floor(width / (small ? 96 : 164))) : 1);
  const step = $derived.by(() => {
    if (strip) return 56;
    if (!height) return list ? 52 : small ? 94 : 176;
    if (list && small) return Math.max(36, Math.floor(height / Math.max(2, Math.round(height / 46))));
    if (list) return 52;
    const desired = small ? 96 : 176;
    const fitted = Math.floor(height / Math.max(1, Math.round(height / desired)));
    return Math.min(desired + 12, Math.max(desired - 20, fitted));
  });
  const length = $derived(Math.ceil(entries.length / columns) * step);
  const rowOffset = $derived(Math.floor(offset / step) * step);
  let moving = $state('');
  const range = $derived(shelfRange(entries.length, rowOffset, strip ? width : height, step, columns));
  const start = $derived(range.start);
  const end = $derived(range.end);
  const movingIndex = $derived(moving ? entries.findIndex(row => row.key === moving) : -1);
  const windowed = $derived.by(() => {
    const result = entries.slice(start, end);
    // Keep the HTML drag source mounted while auto-scrolling across virtual rows.
    if (movingIndex >= 0 && (movingIndex < start || movingIndex >= end)) result.push(entries[movingIndex]);
    return result;
  });
  let tabKey = $state('');
  const stop = $derived(windowed.find(row => row.key === tabKey)?.key ??
    entries[Math.floor(rowOffset / step) * columns]?.key ?? entries[0]?.key);
  let peek = $state.raw<{ key: string; left: number }>();
  const peekEntry = $derived(peek && windowed.find(entry => entry.key === peek?.key));
  let peekTimer: ReturnType<typeof setTimeout>;
  let over = $state('');
  let sliding = $state(false);
  let slideTimer: ReturnType<typeof setTimeout>;
  let suppressClick = false;
  let origin: { key: string; x: number; y: number; pointer: number } | undefined;
  let bounds: DOMRect | undefined;
  let frame = 0;
  let lastFrame = 0;
  let pointer: { x: number; y: number } | undefined;

  function leave() {
    onCancelWarm();
    clearTimeout(peekTimer);
    peek = undefined;
  }

  function enter(e: PointerEvent, entry: ShelfEntry) {
    leave();
    if (moving || e.buttons || e.pointerType !== 'mouse') return;
    if (native) onWarm(entry);
    if (!strip) return;
    const tile = e.currentTarget as HTMLElement;
    peekTimer = setTimeout(() => {
      if (!tile.isConnected || !tile.matches(':hover')) return;
      const rect = tile.getBoundingClientRect();
      peek = { key: entry.key, left: Math.max(8, Math.min(innerWidth - 272, rect.left + rect.width / 2 - 132)) - track.getBoundingClientRect().left };
    }, 300);
  }

  function scroll() {
    const next = strip ? track.scrollLeft : track.scrollTop;
    if (offset !== next) {
      offset = next;
      leave();
    }
  }

  function wheel(e: WheelEvent) {
    if (!strip || e.ctrlKey || e.shiftKey || Math.abs(e.deltaX) >= Math.abs(e.deltaY) || length <= width) return;
    e.preventDefault();
    const delta = e.deltaY * (e.deltaMode === 1 ? 20 : e.deltaMode === 2 ? width : 1);
    track.scrollBy({ left: delta, behavior: e.deltaMode && !matchMedia('(prefers-reduced-motion: reduce)').matches ? 'smooth' : 'instant' });
  }

  export function resetPosition() {
    tabKey = '';
    if (offset) {
      track.scrollTo(0, 0);
      offset = 0;
    }
  }

  export async function focusAt(index: number) {
    if (!entries.length) return;
    index = Math.max(0, Math.min(index, entries.length - 1));
    tabKey = entries[index].key;
    const position = Math.floor(index / columns) * step;
    const viewport = strip ? width : height;
    const target = Math.max(0, Math.min(position, Math.max(offset, position + step - viewport)));
    if (target !== offset) {
      if (strip) track.scrollLeft = target;
      else track.scrollTop = target;
      scroll();
    }
    await tick();
    track?.querySelector<HTMLButtonElement>(`[data-key="${CSS.escape(tabKey)}"] .tile`)?.focus({ preventScroll: true });
  }

  async function move(key: string, to: string, focus: boolean) {
    if (!manual || !key || !to || key === to) return;
    sliding = true;
    clearTimeout(slideTimer);
    slideTimer = setTimeout(() => sliding = false, 150);
    await onMove(key, to);
    if (focus && track?.isConnected) await focusAt(entries.findIndex(entry => entry.key === key));
  }

  export function preserveFocus(keys: string[], index = 0) {
    if (!track?.isConnected) return;
    const removed = new Set(keys);
    const remaining = entries.filter(row => !removed.has(row.key));
    if (!remaining.length) return;
    const next = remaining[Math.max(0, Math.min(index, remaining.length - 1))];
    tabKey = next.key;
    const target = track.querySelector<HTMLButtonElement>(`[data-key="${CSS.escape(next.key)}"] .tile`) ?? track;
    target.focus({ preventScroll: true });
  }

  async function remove(entry: ShelfEntry, index: number, selection = false) {
    leave();
    const keys = selection && selected.has(entry.key) ? entries.filter(row => selected.has(row.key)).map(row => row.key) : [entry.key];
    preserveFocus(keys, index);
    await onRemove(keys);
    if (track?.isConnected) await focusAt(index);
  }

  function menu(e: MouseEvent, entry: ShelfEntry, index: number) {
    leave();
    const files = entry.attachment ? [entry.attachment] : entry.item.attachments ?? [];
    const actions: ContextMenuEntry[] = [
      { kind: 'action', id: 'preview', label: 'Open preview', shortcut: 'Space', onSelect: () => onPreview(entry) }
    ];
    const rename = (file: Attachment) => renameFileAction(e, () => onRename(file));
    if (files.length === 1) actions.push(rename(files[0]));
    if (files.length > 1) actions.push({
      kind: 'submenu', id: 'rename-file', label: 'Rename file…', icon: 'pencil',
      items: files.map(file => ({ ...rename(file), id: file.id, label: file.filename }))
    });
    actions.push(
      { kind: 'divider' },
      { kind: 'action', id: 'remove', label: 'Remove from shelf', icon: 'x', onSelect: () => remove(entry, index) }
    );
    openContextMenu(e, actions);
  }

  function keydown(e: KeyboardEvent, entry: ShelfEntry, index: number) {
    if (isCompositionKey(e) || e.metaKey || e.ctrlKey) return;
    const arrows: Record<string, number> = { ArrowRight: 1, ArrowLeft: -1, ArrowDown: columns, ArrowUp: -columns };
    const delta = arrows[e.key];
    if (!delta && !['Home', 'End', ' ', 'Backspace', 'Delete', 'x', 'Enter'].includes(e.key)) return;
    e.preventDefault();
    e.stopPropagation();
    leave();
    if (delta) {
      const next = Math.min(entries.length - 1, Math.max(0, index + delta));
      if (e.altKey) void move(entry.key, entries[next].key, true);
      else {
        if (e.shiftKey && !strip) onSelect(entries[next], true, entry);
        void focusAt(next);
      }
    } else if (e.key === 'Home' || e.key === 'End') void focusAt(e.key === 'Home' ? 0 : entries.length - 1);
    else if (!e.repeat) {
      if (e.key === 'Backspace' || e.key === 'Delete') void remove(entry, index, true);
      else if (e.altKey && e.key === 'Enter') onReveal(entry);
      else if (e.key === 'x' || (e.shiftKey && e.key === ' ')) onSelect(entry, false);
      else onPreview(entry);
    }
  }

  export function pendingMove() {
    return moving || origin ? resetDrag : undefined;
  }

  function resetDrag() {
    moving = over = '';
    origin = bounds = pointer = undefined;
    cancelAnimationFrame(frame);
    frame = 0;
  }

  $effect(() => watchDragReset(resetDrag));
  onDestroy(() => {
    resetDrag();
    leave();
    clearTimeout(slideTimer);
  });

  function inside(e: PointerEvent) {
    bounds ??= track.getBoundingClientRect();
    const padY = strip ? 10 : 0;
    return e.clientX >= bounds.left && e.clientX <= bounds.right &&
      e.clientY >= bounds.top + padY && e.clientY <= bounds.bottom - padY;
  }

  function hit() {
    if (!bounds || !pointer) return;
    const x = pointer.x - bounds.left;
    const y = pointer.y - bounds.top;
    const row = Math.floor(((strip ? x : y) + (strip ? track.scrollLeft : track.scrollTop)) / step);
    const column = Math.min(columns - 1, Math.max(0, Math.floor(x * columns / width)));
    over = entries[Math.min(entries.length - 1, Math.max(0, row * columns + column))]?.key ?? '';
    return strip ? edgeVelocity(pointer.x, bounds.left, bounds.right, 28) : edgeVelocity(pointer.y, bounds.top, bounds.bottom, 40);
  }

  function autoScroll(now: number) {
    frame = 0;
    const speed = hit();
    if (!speed) return;
    const delta = speed * Math.max(0, Math.min(40, now - lastFrame)) / 1000;
    lastFrame = now;
    if (strip) track.scrollLeft += delta;
    else track.scrollTop += delta;
    frame = requestAnimationFrame(autoScroll);
  }

  function aim(x: number, y: number) {
    bounds ??= track.getBoundingClientRect();
    pointer = { x, y };
    if (hit() && !frame) {
      lastFrame = performance.now();
      frame = requestAnimationFrame(autoScroll);
    }
  }

  function pointerDown(e: PointerEvent, entry: ShelfEntry) {
    leave();
    suppressClick = false;
    if (!native || e.button || e.isPrimary === false) return;
    if (manual) origin = { key: entry.key, x: e.clientX, y: e.clientY, pointer: e.pointerId };
    onCarry(e, entry, event => !manual || !inside(event), () => {
      suppressClick = true;
      resetDrag();
    });
  }

  function pointerMove(e: PointerEvent) {
    if (!origin || e.pointerId !== origin.pointer || Math.hypot(e.clientX - origin.x, e.clientY - origin.y) < 6) return;
    suppressClick = true;
    moving = origin.key;
    if (inside(e)) aim(e.clientX, e.clientY);
    else { over = ''; pointer = undefined; }
  }

  function pointerUp(e: PointerEvent) {
    if (origin?.pointer !== e.pointerId) return;
    if (moving && inside(e)) void move(moving, over, false);
    resetDrag();
  }

  function dragStart(e: DragEvent, entry: ShelfEntry) {
    leave();
    suppressClick = true;
    onCarry(e, entry, () => true, resetDrag);
    if (native || e.defaultPrevented || !manual || !e.dataTransfer) return;
    moving = entry.key;
    e.dataTransfer.setData(reorderType, moving);
    e.dataTransfer.effectAllowed = 'copyMove';
  }

  function reorder(e: DragEvent) {
    if (!moving || !e.dataTransfer?.types.includes(reorderType)) return;
    e.preventDefault();
    e.stopPropagation();
    e.dataTransfer.dropEffect = 'move';
    aim(e.clientX, e.clientY);
    if (e.type === 'drop') {
      void move(moving, over, false);
      resetDrag();
    }
  }

  $effect(() => {
    layout;
    untrack(resetPosition);
  });
</script>

<svelte:window onpointermove={pointerMove} onpointerup={pointerUp}
  onpointercancel={e => { if (origin?.pointer === e.pointerId) resetDrag(); }}
  onkeydown={e => { if (e.key === 'Escape' && (origin || moving)) resetDrag(); }}
  ondragend={resetDrag} ondrop={resetDrag} />

<div class="viewport" class:strip class:list class:small class:sliding class:dragging={!!moving} style:--step={step + 'px'}>
  <div bind:this={track} bind:clientWidth={width} bind:clientHeight={height}
    class="track" class:before={strip && offset > 1} class:after={strip && offset + width < length - 1}
    role="group" tabindex="-1" aria-label="Shelf items" onwheel={wheel} onscroll={scroll}
    ondragover={reorder} ondrop={reorder} ondragleave={e => {
      if (!track.contains(e.relatedTarget as Node | null)) { pointer = undefined; over = ''; }
    }}>
    <div class="runway" style:width={strip ? length + 'px' : '100%'} style:height={strip ? '100%' : length + 'px'}>
      {#each windowed as entry, local (entry.key)}
        {@const index = entry.key === moving ? movingIndex : start + local}
        {@const details = shelfDetails(entry)}
        {@const file = details.file}
        {@const title = details.title}
        {@const suffix = !strip && file?.filename === title ? filenameSuffix(title) : ''}
        {@const channel = channelLabel(entry.item.channel_slug)}
        {@const chosen = selected.has(entry.key)}
        <div class="slot" class:chosen data-key={entry.key}
          class:later={over === entry.key && movingIndex < index}
          class:moving={moving === entry.key} class:over={over === entry.key && moving !== over}
          style:transform={`translate3d(${strip ? index * step + 'px' : (index % columns) * 100 + '%'}, ${strip ? 0 : Math.floor(index / columns) * step}px, 0)`}
          style:width={strip ? step + 'px' : 100 / columns + '%'}
          style:height={strip ? '100%' : step + 'px'}>
          <button type="button" class="tile" aria-label={`Preview ${title}`} tabindex={entry.key === stop ? 0 : -1}
            title={strip ? undefined : `${title} · ${details.detail} · ${channel}`}
            draggable={!native} onpointerenter={e => enter(e, entry)} onpointerleave={leave}
            onpointerdown={e => pointerDown(e, entry)} ondragstart={e => dragStart(e, entry)}
            onfocus={() => tabKey = entry.key} onkeydown={e => keydown(e, entry, index)}
            oncontextmenu={e => menu(e, entry, index)}
            onclick={e => {
              if (suppressClick && e.detail) return;
              leave();
              if (e.metaKey || e.ctrlKey || e.shiftKey) onSelect(entry, e.shiftKey);
              else onPreview(entry);
            }}>
            <span class="art">
              {#if !strip && !list && !small && details.kind === 'note'}
                <span class="paper" dir="auto">{entry.item.body.slice(0, 240).replace(/^[^\n]+\n+/, '')}</span>
              {:else if entry.peaks?.length && !list}
                <span class="wave">
                  <svg aria-hidden="true" viewBox={`0 0 ${entry.peaks.length * 3} 36`} preserveAspectRatio="none">
                    <path fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" d={waveformPath(entry.peaks)} />
                  </svg>
                </span>
              {:else}
                <AssetThumbnail item={entry.item} attachment={file} fill eager size={strip ? 48 : list ? 40 : small ? 72 : 148} />
              {/if}
              {#if file?.source_offline}
                <span class="mark"><Icon name="wifi-off" size={12} /></span>
              {:else if details.count > 1}
                <span class="mark"><Icon name="layers" size={11} />{details.count}</span>
              {:else if details.duration && !list}
                <span class="mark">{details.duration}</span>
              {/if}
            </span>
            {#if !strip}
              <span class="caption">
                <span class="name"><bdi>{suffix ? title.slice(0, -suffix.length) : title}</bdi>{suffix}</span>
                {#if list}<span class="detail">{details.detail}</span>{/if}
              </span>
            {/if}
          </button>
          {#if !strip}
            <button type="button" class="select" class:visible={selected.size > 0}
              role="checkbox" aria-checked={chosen} aria-label={`Select ${title}`} tabindex={entry.key === stop ? 0 : -1}
              onclick={e => onSelect(entry, e.shiftKey)}>
              {#if chosen}<Icon name="check" size={13} strokeWidth={2} />{/if}
            </button>
            {#if list || !small}
              <div class="meta">
                {#if !list}<span class="detail">{details.caption}</span>{/if}
                {#if channel}
                  <button type="button" class="source" title={`Reveal in ${channel}`} aria-label={`Reveal ${title} in ${channel}`}
                    tabindex={entry.key === stop ? 0 : -1} onclick={() => onReveal(entry)}>{channel}</button>
                {/if}
              </div>
            {/if}
          {/if}
          <button type="button" class="remove" tabindex={entry.key === stop ? 0 : -1} title="Remove from shelf"
            aria-label={`Remove ${title}`} onclick={() => remove(entry, index)}>
            <Icon name="x" size={12} />
          </button>
        </div>
      {/each}
    </div>
  </div>
  {#if peek && peekEntry && strip}
    {@const details = shelfDetails(peekEntry)}
    <div class="peek" role="tooltip" style:left={peek.left + 'px'}>
      <AssetThumbnail item={peekEntry.item} attachment={details.file} size={68} />
      <div>
        <bdi>{details.title}</bdi>
        <span>{details.detail}</span>
        <span>{channelLabel(peekEntry.item.channel_slug)}</span>
      </div>
    </div>
  {/if}
</div>

<style>
  .viewport { position: relative; flex: 1; min-width: 0; min-height: 0; }
  .track { position: absolute; inset: 0; overflow: hidden auto; overscroll-behavior: contain; overflow-anchor: none; }
  .track:focus { outline: none; }
  .strip { height: 68px; }
  .strip .track { overflow: auto hidden; scrollbar-width: none; }
  .strip .track::-webkit-scrollbar { display: none; }
  .strip .track:is(.before, .after) {
    mask-image: linear-gradient(to right, transparent, var(--ink-primary) var(--left, 0px),
      var(--ink-primary) calc(100% - var(--right, 0px)), transparent);
  }
  .before { --left: 22px; }
  .after { --right: 26px; }
  .runway { position: relative; }
  .slot { position: absolute; inset: 0 auto auto 0; padding: 7px; }
  .strip .slot { padding: 10px 4px; }
  .list .slot { padding: 1px 0; }
  .sliding .slot { transition: transform 135ms ease-out; }
  button { cursor: pointer; }
  .tile {
    display: flex;
    flex-direction: column;
    width: 100%;
    height: 100%;
    text-align: left;
    color: var(--ink-primary);
    cursor: grab;
    border-radius: var(--radius-card);
    outline-offset: 1px;
  }
  .tile:active { cursor: grabbing; }
  .art { position: relative; display: block; flex: 1; width: 100%; min-height: 0; border-radius: inherit; pointer-events: none; }
  .art :global(.asset-thumbnail) { aspect-ratio: auto; }
  .slot:hover .art { outline: 1px solid var(--border-strong); outline-offset: -1px; }
  .list .tile { align-items: center; gap: 10px; flex-direction: row; padding: 6px 32% 6px 34px; }
  .list .art { flex: none; width: 40px; height: 40px; }
  .small.list .tile { padding-block: 2px; gap: 7px; }
  .small.list .art { width: min(36px, var(--step) - 9px); height: min(36px, var(--step) - 9px); }
  .small.list .caption { gap: 0; }
  .small.list .detail { font-size: 10.5px; }
  .list .slot:hover .tile { background: var(--bg-subtle); }
  .slot.chosen .art { outline: 2px solid var(--accent); outline-offset: 1px; }
  .list .slot.chosen .tile { background: var(--accent-soft); }
  .moving .art { opacity: .55; }
  .over::before {
    content: '';
    position: absolute;
    left: -1px;
    inset-block: 10px;
    width: 2px;
    border-radius: 1px;
    background: var(--accent);
  }
  .over.later::before { left: auto; right: 0; }
  .list .over::before { left: 0; top: 0; height: 2px; width: 100%; }
  .list .over.later::before { top: auto; bottom: 0; }
  .paper {
    display: -webkit-box;
    line-clamp: 4;
    -webkit-line-clamp: 4;
    -webkit-box-orient: vertical;
    height: 100%;
    overflow: hidden;
    overflow-wrap: anywhere;
    white-space: pre-wrap;
    padding: 32px 12px 8px;
    border-radius: inherit;
    font-size: 12px;
    line-height: 17px;
    background: var(--shelf-well);
    color: var(--ink-secondary);
  }
  .wave { display: grid; place-items: center; height: 100%; border-radius: inherit; color: var(--ink-secondary); background: var(--shelf-well); }
  .wave svg { width: 85%; height: 46%; }
  .strip .wave svg { width: 90%; height: 60%; }
  .mark, .remove, .select {
    position: absolute;
    display: flex;
    align-items: center;
    justify-content: center;
    background: var(--bg-elevated);
    color: var(--ink-primary);
    border: 1px solid var(--border-strong);
  }
  .mark {
    bottom: 4px;
    right: 4px;
    padding: 1px 4px;
    gap: 3px;
    border: 0;
    font: 11px/14px var(--font-mono);
    background: var(--action-primary-bg);
    color: var(--action-primary-ink);
    border-radius: 4px;
  }
  .strip .mark { bottom: 2px; right: 2px; font-size: 10px; padding: 0 3px; }
  .remove, .select {
    width: 19px;
    height: 19px;
    opacity: 0;
    pointer-events: none;
    transition: opacity 100ms;
  }
  .remove { top: 1px; right: 1px; border-radius: 50%; }
  .strip .remove { right: -2px; top: 3px; }
  .select { top: 13px; left: 13px; border-radius: 5px; border-color: var(--ink-secondary); }
  .chosen .select { background: var(--accent); border-color: var(--accent); color: var(--accent-fg); }
  .list .select { left: 6px; top: calc(50% - 9px); }
  .list .remove { top: calc(50% - 9px); right: 6px; border: none; background: transparent; }
  .slot:is(:hover, :has(:focus-visible)) :is(.select, .remove), .select.visible, .list .select {
    opacity: 1;
    pointer-events: auto;
  }
  .slot:is(:hover, :focus-within) { z-index: 1; }
  .dragging .slot :is(.remove, .select) { opacity: 0; pointer-events: none; }
  .remove:hover { color: var(--status-danger-ink); background: var(--bg-hover); }
  .caption { display: flex; flex-direction: column; min-width: 0; width: 100%; gap: 3px; padding-top: 6px; }
  .name { display: flex; font-size: 12px; font-weight: 500; line-height: 16px; white-space: nowrap; }
  bdi, .detail, .source, .peek span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .detail { font: 11px/15px var(--font-mono); color: var(--ink-secondary); }
  .meta { position: absolute; bottom: 7px; inset-inline: 7px; display: flex; gap: 5px; align-items: center; pointer-events: none; }
  .source {
    margin-left: auto;
    pointer-events: auto;
    max-width: 46%;
    min-width: 0;
    font-size: 11px;
    line-height: 15px;
    color: var(--ink-secondary);
    border-radius: 4px;
    padding: 0 4px;
    background: var(--bg-subtle);
  }
  .source:hover { color: var(--accent); background: var(--accent-soft); }
  .viewport:not(.list):not(.small) .caption { padding-bottom: 18px; }
  .meta .detail { flex-shrink: 0; max-width: 68%; }
  .list .meta { left: 72%; right: 30px; top: calc(50% - 9px); bottom: auto; }
  .list .caption { padding: 0; }
  .list .source { max-width: 100%; line-height: 18px; }
  .small:not(.list) .slot { padding: 6px; }
  .small .name { font-size: 11.5px; }
  .peek {
    position: absolute;
    bottom: calc(100% + 5px);
    display: flex;
    align-items: center;
    gap: 10px;
    width: min(264px, 94vw);
    padding: 8px;
    font-size: 12px;
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-overlay);
    background: var(--bg-elevated);
    box-shadow: var(--shadow-popover);
    color: var(--ink-primary);
    pointer-events: none;
  }
  .peek div { display: grid; min-width: 0; gap: 4px; }
  .peek bdi { font-weight: 500; }
  .peek span { font-size: 11px; color: var(--ink-secondary); }
  @media (hover: none) {
    .viewport:not(.strip) :is(.select, .remove) { opacity: 1; pointer-events: auto; width: 22px; height: 22px; }
    .strip .slot:focus-within .remove { pointer-events: auto; }
  }
</style>
