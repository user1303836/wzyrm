<script lang="ts">
  import { resolveAssetUrl } from '../lib/api';
  import { arenaCounts, arenaURL, type ArenaCollection, type OpenArena } from '../lib/arena';
  import type { Item } from '../lib/types';
  import Icon from './Icon.svelte';

  let { item, collection, tile = false, onOpen, onRetry }: {
    item: Item;
    collection: ArenaCollection;
    tile?: boolean;
    onOpen: OpenArena;
    onRetry?: (item: Item) => void;
  } = $props();

  const previews = $derived(collection.preview_attachment_ids.slice(0, 4));
  const archiving = $derived(collection.status === 'archiving');
  const partial = $derived(collection.status === 'partial');
  let failed = $state<Set<string>>(new Set());

  function previewURL(id: string, video: boolean) {
    const path = `/api/v1/attachments/${encodeURIComponent(id)}`;
    if (collection.preview_thumb_ids?.includes(id) || !collection.preview_thumb_ids) {
      if (!failed.has(path + '/thumb')) return path + '/thumb';
    }
    return video || failed.has(path + '/content') ? '' : path + '/content';
  }
</script>

<div class="collection" class:tile data-arena-collection={collection.slug} data-status={collection.status}>
  <button type="button" class="open" onclick={() => onOpen(item, collection)}
    aria-label={`Open Are.na collection ${collection.title}`}>
    <span class="heading">
      <Icon name="arena" size={tile ? 17 : 21} />
      <span class="details">
        <span class="identity">
          <strong>{collection.title}</strong>
          {#if collection.owner && !tile}<span class="owner">@{collection.owner}</span>{/if}
        </span>
        <span class="counts font-mono-meta" class:archiving aria-live="polite" title={tile ? arenaCounts(collection) : undefined}>
          {#if archiving}
            Archiving {collection.archived_blocks} / {collection.total_blocks}
          {:else}
            {arenaCounts(collection, !tile)}
          {/if}
        </span>
      </span>
      {#if !tile}
        <span class="open-label">Open <Icon name="arrow-right" size={13} /></span>
      {/if}
    </span>
    {#if previews.length}
      <span class="mosaic" style:--count={previews.length} class:three={previews.length === 3}>
        {#each previews as id (id)}
          {@const video = collection.preview_video_ids?.includes(id) ?? false}
          {@const src = previewURL(id, video)}
          <span class="preview">
            {#if src}
              <img src={resolveAssetUrl(src)} loading="lazy" alt="" draggable="false"
                onerror={() => failed = new Set([...failed, src])} />
            {:else}
              <Icon name={video ? 'video' : 'image'} size={16} />
            {/if}
            {#if video && src}<span class="video"><Icon name="play" size={11} /></span>{/if}
          </span>
        {/each}
      </span>
    {:else if tile}
      <span class="placeholder"><Icon name="layers" size={18} />Are.na</span>
    {/if}
  </button>
  <a class="external" href={arenaURL(collection)} target="_blank" rel="noopener noreferrer"
    title="Open on Are.na" aria-label={`Open ${collection.title} on Are.na`}>
    <Icon name="external-link" size={14} />
  </a>
  {#if !tile && partial}
    <div class="notice">
      <span>{collection.message || 'Some blocks were unavailable.'}</span>
      {#if onRetry && (collection.retryable ?? !collection.truncated)}
        <button type="button" onclick={() => onRetry?.(item)}>Retry</button>
      {/if}
    </div>
  {/if}
</div>

<style>
  .collection {
    position: relative;
    width: 100%;
    max-width: 620px;
    overflow: hidden;
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-card);
    color: var(--ink-primary);
    background: var(--bg-canvas);
    transition: border-color 120ms;
  }
  .collection:hover { border-color: var(--border-strong); }
  .open { display: flex; flex-direction: column; width: 100%; height: 100%; text-align: left; cursor: pointer; }
  .open:focus-visible { outline: 2px solid var(--accent); outline-offset: -2px; }
  .heading, .identity, .open-label, .notice { display: flex; align-items: center; }
  .heading { width: 100%; padding: 11px 46px 11px 14px; gap: 10px; }
  .details { min-width: 0; flex: 1; }
  .identity { gap: 8px; }
  strong, .owner, .counts { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  strong { font-size: 14px; font-weight: 600; letter-spacing: -0.015em; }
  .owner { font-size: 12px; color: var(--ink-secondary); max-width: 40%; }
  .counts { display: block; color: var(--ink-muted); font-size: 11px; line-height: 16px; }
  .archiving { background: var(--bg-subtle); color: var(--ink-secondary); width: fit-content; max-width: 100%; padding: 1px 5px; margin-top: 2px; border-radius: 4px; }
  .open-label, .external {
    height: 28px;
    border-radius: var(--radius-control);
    color: var(--ink-secondary);
    transition: background-color 120ms;
  }
  .open-label { gap: 5px; padding: 0 9px; font-size: 12px; font-weight: 500; background: var(--bg-subtle); }
  .open:hover .open-label, .external:hover { background: var(--bg-hover); color: var(--ink-primary); }
  .external { position: absolute; right: 10px; top: 15px; display: grid; width: 28px; place-items: center; }
  .mosaic { width: 100%; display: grid; grid-template-columns: repeat(var(--count), minmax(0, 1fr)); gap: 3px; height: clamp(82px, 16vw, 132px); }
  .preview, .placeholder, .video { display: grid; place-items: center; color: var(--ink-muted); background: var(--bg-subtle); }
  .preview { position: relative; min-height: 0; overflow: hidden; }
  .preview img { width: 100%; height: 100%; min-height: 0; object-fit: cover; }
  .video { position: absolute; bottom: 6px; right: 6px; border-radius: 4px; padding: 4px; background: var(--bg-canvas); color: var(--ink-primary); }
  .notice { padding: 7px 12px; gap: 8px; color: var(--ink-muted); font-size: 11.5px; }
  .notice button { cursor: pointer; color: var(--accent); }
  .tile { aspect-ratio: 1; }
  .tile .open { flex-direction: column-reverse; }
  .tile .heading { padding: 8px 9px; gap: 7px; }
  .tile strong { font-size: 12.5px; font-weight: 500; }
  .tile .counts { font-size: 10.5px; }
  .tile .mosaic, .placeholder { flex: 1; min-height: 0; width: 100%; }
  .tile .mosaic { grid-template-columns: repeat(min(var(--count), 2), minmax(0, 1fr)); grid-auto-rows: minmax(0, 1fr); gap: 2px; }
  .tile .three .preview:first-child { grid-row: span 2; }
  .placeholder { align-content: center; gap: 6px; font-size: 12px; }
  .tile .external { right: 6px; top: 6px; background: var(--bg-canvas); opacity: 0; transition: opacity 120ms; }
  .tile:hover .external, .tile:focus-within .external { opacity: 1; }
  @media (max-width: 500px) {
    .owner { display: none; }
    .heading { padding-left: 9px; gap: 6px; }
    .open-label { padding: 0 6px; }
  }
</style>
