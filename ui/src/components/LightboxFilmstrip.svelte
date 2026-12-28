<script lang="ts">
  import type { Attachment, Item } from '../lib/types';
  import { attachmentDragProps } from '../lib/native';
  import AssetThumbnail from './AssetThumbnail.svelte';
  import Icon from './Icon.svelte';

  type Entry = { att: Attachment; item: Item };
  let { items, activeId, compareId, selectedIds, selectedAttachments, onDragError, onChoose, onToggle }: {
    items: Entry[];
    activeId: string;
    compareId?: string;
    selectedIds: Set<string>;
    selectedAttachments: Attachment[];
    onDragError: (message: string) => void;
    onChoose: (entry: Entry, compare: boolean) => void;
    onToggle: (att: Attachment) => void;
  } = $props();

  let strip: HTMLDivElement;
  let track: HTMLDivElement;
  let width = $state(0);
  let trackWidth = $state(0);
  let centered = false;

  function scroll(e: WheelEvent) {
    if (trackWidth <= width || e.ctrlKey || e.metaKey || e.deltaX || !e.deltaY) return;
    e.preventDefault();
    strip.scrollLeft += e.deltaY * (e.deltaMode === 1 ? 18 : e.deltaMode === 2 ? width : 1);
  }

  $effect(() => {
    const id = compareId ?? activeId;
    const index = items.findIndex(entry => entry.att.id === id);
    if (!width || !trackWidth || index < 0) return;
    const tile = track.children[index] as HTMLElement;
    const left = tile.offsetLeft + tile.offsetWidth / 2 - width / 2;
    strip.scrollTo({ left, behavior: centered && !matchMedia('(prefers-reduced-motion: reduce)').matches ? 'smooth' : 'instant' });
    centered = true;
  });
</script>

<div bind:this={strip} bind:clientWidth={width} class="filmstrip" class:scrollable={trackWidth > width}
  role="group" aria-label="Filmstrip" onwheel={scroll}>
  <div class="track" bind:this={track} bind:clientWidth={trackWidth}>
    {#each items as entry (entry.att.id)}
      {@const file = entry.att}
      {@const selected = selectedIds.has(file.id)}
      {@const label = file.id === compareId ? 'B' : compareId && file.id === activeId ? 'A' : ''}
      {@const current = file.id === (compareId ?? activeId)}
      <div class="tile" class:current class:reference={label === 'A'}>
        <button type="button" class="thumbnail" aria-current={current ? 'true' : undefined}
          {...attachmentDragProps(file, onDragError, selectedAttachments)}
          title={compareId && file.kind === 'image' && !label ? `Use as B: ${file.filename}` : file.filename}
          aria-label={`Preview ${file.filename}`} onclick={(e) => onChoose(entry, e.shiftKey)}>
          <AssetThumbnail item={entry.item} attachment={file} size={44} fill />
          {#if label}
            <span class="mark">{label}</span>
          {:else if file.kind === 'video'}
            <span class="mark"><Icon name="play" size={10} /></span>
          {/if}
        </button>
        <button type="button" class="check" class:selected aria-pressed={selected} data-attachment-select={selectedIds.size > 0}
          aria-label={`${selected ? 'Deselect' : 'Select'} ${file.filename}`} onclick={() => onToggle(file)}>
          {#if selected}<Icon name="check" size={12} strokeWidth={2} />{/if}
        </button>
      </div>
    {/each}
  </div>
</div>

<style>
  .filmstrip {
    display: flex; position: relative; min-width: 0; overflow-x: auto;
    scrollbar-width: none; overscroll-behavior: contain; touch-action: pan-x;
  }
  .filmstrip::-webkit-scrollbar { display: none; }
  .tile { position: relative; width: 46px; height: 46px; flex: none; }
  .track { flex: none; display: flex; gap: 8px; padding: 5px; margin-inline: auto; }
  .scrollable::before, .scrollable::after { content: ''; flex: 0 0 calc(50% - 28px); }
  button { cursor: pointer; }
  .thumbnail {
    display: block; width: 100%; height: 100%; border-radius: var(--radius-card);
    outline: 1px solid var(--border-subtle); outline-offset: -1px;
  }
  .thumbnail:hover { outline-color: var(--border-strong); }
  .current .thumbnail:not(:focus-visible), .reference .thumbnail:not(:focus-visible) { outline: 2px solid var(--accent); outline-offset: 1px; }
  .reference .thumbnail:not(:focus-visible) { outline-color: var(--ink-secondary); }
  .check, .mark {
    display: grid; place-items: center; position: absolute; width: 16px; height: 16px;
    background: var(--media-control-bg); border-radius: 4px; color: var(--media-control-border);
  }
  .check {
    top: 3px; left: 3px; border: 1px solid var(--media-control-border);
    opacity: 0; transition: opacity 100ms;
  }
  .tile:hover .check, .tile:focus-within .check, .current .check, .selected { opacity: 1; }
  .selected { background: var(--accent); color: var(--accent-fg); }
  @media (hover: none), (pointer: coarse) {
    .tile:has([data-attachment-select="true"]) { display: flex; width: 90px; }
    .thumbnail { position: relative; width: 46px; flex: none; }
    .check { position: static; flex: none; }
  }
  .mark { bottom: 3px; right: 3px; font: 11px var(--font-mono); color: var(--action-primary-ink); background: var(--action-primary-bg); }
</style>
