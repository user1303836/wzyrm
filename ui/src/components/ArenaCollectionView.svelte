<script lang="ts">
  import { channelLabel } from '../lib/channels';
  import { articlePreview, articleSource } from '../lib/article';
  import { onMount, tick, type Snippet } from 'svelte';
  import type { Attachment, Channel, Item, LinkEmbed } from '../lib/types';
  import { arenaFilters, arenaURL, blockMatches, blockTitle, blockURL, type ArenaCollection, type ArenaFilter } from '../lib/arena';
  import { fetchChannelItems } from '../lib/api';
  import { formatBytes, formatDuration } from '../lib/format';
  import { copyAttachments, copyResultToast, copyTextWithFallback } from '../lib/assetActions';
  import { recordTargets } from '../lib/usage';
  import { copyFeedback, type CopySource } from '../lib/copyFeedback';
  import { formatBatchDownloadFeedback } from '../lib/batchDownload';
  import { beginNativePointerDrag, downloadAttachments, isTauri, openExternalUrl, prewarmDragAttachments, setBrowserAttachmentDragData } from '../lib/native';
  import { addedMessage, shelfEntry, shelfFiles, type ShelfStore } from '../lib/shelf';
  import { isEditing } from '../lib/hotkeys';
  import { isBrowseFocus } from '../lib/inspector';
  import AssetThumbnail from './AssetThumbnail.svelte';
  import type { ExportNotice } from '../lib/workspaceExport';
  import WorkspaceExport from './WorkspaceExport.svelte';
  import Icon from './Icon.svelte';

  let {
    parent, collection, initialFocus, channels, shelf, tauriMac, headerInert = false, onHeader, onToggleSidebar,
    onOpenMobileSidebar, onBack, onOpenLightbox, onOpenReader, onInspect, onBrowse, onMove, onToast,
    onItemContextMenu, onAttachmentContextMenu, onRetry
  }: {
    parent: Item;
    collection: ArenaCollection;
    initialFocus?: string;
    channels: Channel[];
    shelf: ShelfStore;
    tauriMac: boolean;
    headerInert?: boolean;
    onHeader?: (header: Snippet | null, prev?: Snippet | null) => void;
    onToggleSidebar: () => void;
    onOpenMobileSidebar: () => void;
    onBack: () => void;
    onOpenLightbox: (att: Attachment, item: Item) => void;
    onOpenReader: (link: LinkEmbed) => void;
    onInspect: (item: Item, attachmentId?: string) => void;
    onBrowse?: (item: Item, attachmentId?: string) => void;
    onMove: (ids: string[], slug: string) => Promise<void>;
    onToast: ExportNotice;
    onItemContextMenu: (e: MouseEvent, item: Item, edit: () => void) => void;
    onAttachmentContextMenu: (e: MouseEvent, file: Attachment, item: Item, edit: () => void) => void;
    onRetry: (item: Item) => void;
  } = $props();

  const native = isTauri();
  const controller = new AbortController();
  let blocks = $state.raw<Item[]>([]);
  let loading = $state(true);
  let error = $state('');
  let mode = $state<'grid' | 'list'>('grid');
  let filter = $state<ArenaFilter>('All');
  let query = $state('');
  let selection = $state.raw(new Set<string>());
  let focused = $state('');
  let extending = false;
  let anchor = '';
  let moving = $state(false);
  let grid: HTMLDivElement;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let reading = false;
  let dirty = false;
  let dragged = false;

  const visible = $derived(blocks.filter((b) => blockMatches(b, filter, query)));
  const selected = $derived(blocks.filter((b) => selection.has(b.id)));
  const entries = $derived(selected.map((b) => shelfEntry(b, b.attachments?.[0])));
  const files = $derived(shelfFiles(entries));
  const allSelected = $derived(visible.length > 0 && visible.every((b) => selection.has(b.id)));
  const pending = $derived(collection.status === 'archiving');

  onMount(() => {
    void load();
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  });

  export function refresh() {
    if (controller.signal.aborted || timer) return;
    timer = setTimeout(() => {
      timer = undefined;
      void load();
    }, 300);
  }

  async function load() {
    if (reading) {
      dirty = true;
      return;
    }
    reading = true;
    const { signal } = controller;
    try {
      const items = await fetchChannelItems(parent.channel_id, {
        threadId: collection.thread_id, arenaSlug: collection.slug, limit: 200, signal
      });
      if (signal.aborted) return;
      blocks = items.filter((b) => b.metadata?.arena_parent_id === parent.id && b.metadata.arena_channel_slug === collection.slug).reverse();
      selection = new Set(blocks.filter((b) => selection.has(b.id)).map((b) => b.id));
      error = '';
      if (loading && initialFocus) {
        focused = initialFocus;
        await tick();
        focusBlock(initialFocus);
      }
    } catch (err) {
      if (!signal.aborted) error = err instanceof Error ? err.message : 'Could not load blocks.';
    } finally {
      loading = reading = false;
      if (dirty) {
        dirty = false;
        refresh();
      }
    }
  }

  $effect(() => {
    if (native && files.length) prewarmDragAttachments(files, { eager: true });
  });

  export function visibleBlocks() {
    return visible;
  }

  export function toggleView() {
    mode = mode === 'grid' ? 'list' : 'grid';
  }

  export function isSelected(id: string) {
    return selection.has(id);
  }

  export function clearSelection() {
    if (!selection.size) return false;
    selection = new Set();
    anchor = '';
    return true;
  }

  export function toggle(id: string, range = false) {
    const next = new Set(selection);
    const start = visible.findIndex((b) => b.id === anchor);
    const end = visible.findIndex((b) => b.id === id);
    if (range && start >= 0 && end >= 0) {
      for (const b of visible.slice(Math.min(start, end), Math.max(start, end) + 1)) next.add(b.id);
    } else {
      if (next.has(id)) next.delete(id);
      else next.add(id);
      anchor = id;
    }
    selection = next;
    focused = id;
  }

  function toggleAll() {
    if (allSelected) clearSelection();
    else selection = new Set(visible.map((b) => b.id));
  }

  function focusBlock(id: string) {
    const button = grid?.querySelector<HTMLButtonElement>(`[data-block-id="${CSS.escape(id)}"] .target`);
    button?.focus({ preventScroll: true });
    button?.scrollIntoView({ block: 'nearest' });
  }

  function open(item: Item) {
    const file = item.attachments?.[0];
    const link = item.links?.[0];
    if (file?.kind === 'image' || file?.kind === 'video') onOpenLightbox(file, item);
    else if (link && articleSource(link)) onOpenReader(link);
    else if (file || !blockURL(item)) onInspect(item, file?.id);
    else void openExternalUrl(blockURL(item));
  }

  export function handleKey(e: KeyboardEvent) {
    if (isEditing(e) || e.altKey || e.repeat && e.key === ' ') return false;
    const current = visible.find((b) => b.id === focused) ?? selected[0] ?? visible[0];
    if (!current) return false;
    const key = e.key.toLowerCase();
    if (e.metaKey || e.ctrlKey) {
      if (key === 'a') toggleAll();
      else if (key === 'c') void copy(selected.length ? selected : [current], e);
      else return false;
    } else if (key === 'i') {
      onInspect(current, current.attachments?.[0]?.id);
    } else if (key === ' ' && (!(e.target instanceof Element) || !e.target.closest('button, a, select') || e.target.closest('[data-block-id]'))) {
      if (current.attachments?.length || articleSource(current.links?.[0])) open(current);
      else onInspect(current);
    } else if (['arrowleft','arrowright','arrowup','arrowdown'].includes(key)) {
      const columns = mode === 'grid' ? getComputedStyle(grid).gridTemplateColumns.split(' ').length : 1;
      const step = key === 'arrowup' ? -columns : key === 'arrowdown' ? columns : key === 'arrowleft' ? -1 : 1;
      const idx = visible.findIndex((b) => b.id === focused);
      const next = visible[idx < 0 ? 0 : idx + step];
      if (next) {
        if (e.shiftKey) toggle(next.id, true);
        extending = e.shiftKey;
        focusBlock(next.id);
        extending = false;
      }
    } else return false;
    return true;
  }

  function dragFiles(item: Item) {
    return isSelected(item.id) ? files : item.attachments ?? [];
  }

  function pointerDown(e: PointerEvent, item: Item) {
    dragged = false;
    if (e.shiftKey || e.ctrlKey || e.metaKey) return;
    beginNativePointerDrag(e, () => dragFiles(item), {
      onDragStart: () => dragged = true, onError: onToast
    });
  }

  async function copy(targets: Item[], source: CopySource) {
    const done = copyFeedback(source);
    try {
      let notice: string | null = null;
      if (targets.every((b) => b.attachments?.length)) {
        notice = copyResultToast(await copyAttachments(targets.flatMap((b) => b.attachments ?? [])));
      } else {
        const text = targets.map((b) => b.links?.[0]?.article_markdown || blockURL(b) || b.body).join('\n\n');
        if (!await copyTextWithFallback(text)) return onToast('Copy failed');
        recordTargets('copy', targets.map(({ id }) => ({ id })));
      }
      done(notice ?? undefined);
      if (notice) onToast(notice);
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Copy failed');
    }
  }

  async function keep() {
    try {
      const current = selection;
      const total = entries.length;
      const { added } = await shelf.add(entries);
      if (selection === current) clearSelection();
      onToast(addedMessage(added, total));
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Could not add to Shelf');
    }
  }

  async function download() {
    try {
      const fb = formatBatchDownloadFeedback(await downloadAttachments(files));
      if (fb) onToast(fb.message);
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Download failed');
    }
  }

  async function move(slug: string) {
    if (!slug || moving) return;
    moving = true;
    try {
      await onMove(selected.map((b) => b.id), slug);
      await load();
    } finally {
      moving = false;
    }
  }
  const dragRegion = $derived(tauriMac ? '' : undefined);

  $effect.pre(() => {
    if (!onHeader) return;
    onHeader(topHeader);
    return () => onHeader(null, topHeader);
  });
</script>

{#snippet topHeader()}
  <header data-wzyrm-part="header" class="workspace-header main-header arena-header" inert={headerInert || undefined} data-tauri-drag-region={dragRegion}>
    <button class="mobile" type="button" onclick={onOpenMobileSidebar} aria-label="Open channels"><Icon name="menu" /></button>
    <button class="desktop" type="button" onclick={onToggleSidebar} aria-label="Toggle sidebar"><Icon name="sidebar" /></button>
    <button type="button" class="back" onclick={onBack} aria-label="Back from collection">
      <Icon name="arrow-left" size={14} /><span class="truncate">{channelLabel(parent.channel_slug)}</span>
    </button>
    <span class="divider" data-tauri-drag-region={dragRegion}></span>
    <Icon name="arena" size={20} />
    <h1 class="truncate" data-tauri-drag-region={dragRegion} oncontextmenu={(e) => onItemContextMenu(e, parent, () => onInspect(parent))}>{collection.title}</h1>
    <span class="owner truncate" data-tauri-drag-region={dragRegion}>@{collection.owner}</span>
    <span class="count font-mono-meta" data-tauri-drag-region={dragRegion} aria-live="polite">
      {#if pending}
        Archiving {collection.archived_blocks} / {collection.total_blocks}
      {:else}
        {visible.length}{visible.length < blocks.length ? ` / ${blocks.length}` : ''} {visible.length === 1 ? 'block' : 'blocks'}
      {/if}
    </span>
    <a class="external" href={arenaURL(collection)} target="_blank" rel="noopener noreferrer" title="Open on Are.na" aria-label="Open on Are.na">
      <Icon name="external-link" size={14} />
    </a>
    <div class="modes" role="group" aria-label="Collection layout">
      {#each ['grid', 'list'] as view}
        <button type="button" aria-pressed={mode === view} aria-label={view === 'grid' ? 'Grid' : 'List'}
          onclick={() => mode = view === 'grid' ? 'grid' : 'list'}>
          <Icon name={view === 'grid' ? 'grid' : 'list'} size={14} />
          <span>{view === 'grid' ? 'Grid' : 'List'}</span>
        </button>
      {/each}
    </div>
  </header>
{/snippet}

<section class="workspace" data-wzyrm-part="arena-collection" aria-label="Are.na collection">
  {#if !onHeader}{@render topHeader()}{/if}

  <div class="toolbar">
    <div class="filters" role="group" aria-label="Filter by type">
      {#each arenaFilters as type}
        <button type="button" aria-pressed={filter === type} onclick={() => { filter = type; clearSelection(); }}>{type}</button>
      {/each}
    </div>
    <label class="search">
      <Icon name="search" size={13} />
      <input type="search" placeholder="Filter blocks" aria-label="Filter blocks" bind:value={query} oninput={clearSelection} />
    </label>
    <WorkspaceExport title={collection.title || collection.slug} onNotify={onToast}
      label={selected.length ? 'Export selection' : visible.length < blocks.length ? 'Export filtered blocks' : 'Export collection'}
      entries={(selected.length ? selected : visible).map(block => shelfEntry(block))} />
    <button type="button" class="all" disabled={!visible.length} onclick={toggleAll}>
      {allSelected ? 'Deselect all' : 'Select all'}
    </button>
  </div>
  {#if error || collection.status === 'partial'}
    <div class="notice">
      <Icon name="info" size={14} />
      <span>{error || collection.message || 'Some blocks were unavailable.'}</span>
      {#if error}
        <button type="button" onclick={load}>Retry</button>
      {:else if collection.retryable ?? !collection.truncated}
        <button type="button" onclick={() => onRetry(parent)}>Retry</button>
      {/if}
    </div>
  {/if}

  <div class="scroll">
    {#if !visible.length}
      <p class="empty">{loading ? 'Loading blocks…' : blocks.length ? 'No blocks match these filters.' :
        pending ? 'Archiving Are.na…' : error ? 'Blocks unavailable.' : 'No blocks in this collection.'}</p>
    {/if}
    <div bind:this={grid} class="blocks" class:list={mode === 'list'} data-arena-layout={mode}>
      {#each visible as block (block.id)}
        {@const att = block.attachments?.[0]}
        {@const link = block.links?.[0]}
        {@const title = blockTitle(block)}
        {@const url = blockURL(block)}
        {@const selectedBlock = selection.has(block.id)}
        {@const visual = att?.kind === 'image' || att?.kind === 'video'}
        {@const description = articlePreview(link)}
        <article class:selected={selectedBlock} class:selecting={!!selection.size} data-block-id={block.id}
          oncontextmenu={(e) => att ? onAttachmentContextMenu(e, att, block, () => onInspect(block, att.id))
            : onItemContextMenu(e, block, () => onInspect(block))}>
          <button type="button" class="target" class:visual title={att?.filename || title}
            aria-label={`${onBrowse ? 'Inspect' : 'Preview'} ${title}`}
            draggable={!native && !!att && !att.source_offline}
            onfocus={e => {
              focused = block.id;
              if (!extending && isBrowseFocus(e)) onBrowse?.(block, att?.id);
            }}
            onpointerenter={() => {
              focused = block.id;
              if (native && att) prewarmDragAttachments([att], { eager: true });
            }}
            onpointerdown={(e) => pointerDown(e, block)}
            ondragstart={(e) => !native && setBrowserAttachmentDragData(e, dragFiles(block))}
            onclick={(e) => {
              if (dragged) { dragged = false; return; }
              if (e.metaKey || e.ctrlKey || e.shiftKey) toggle(block.id, e.shiftKey);
              else if (onBrowse && e.detail === 1) onBrowse(block, att?.id);
              else open(block);
            }}>
            <span class="art">
              {#if mode === 'grid' && !att}
                <span class="excerpt">
                  <Icon name={articleSource(link) ? 'book-open' : block.metadata?.arena_block_type === 'Channel' ? 'arena' : 'link'} />
                  <span>{description || title}</span>
                </span>
              {:else}
                <AssetThumbnail item={block} attachment={att} fill size={mode === 'grid' ? 52 : 32} />
              {/if}
              {#if att?.kind === 'video' || (visual && (block.metadata?.arena_block_type === 'Link' || block.metadata?.arena_block_type === 'Embed'))}
                <span class="kind font-mono-meta">
                  <Icon name={att?.kind === 'video' ? 'play' : 'link'} size={11} />
                  {#if att?.duration_ms}{formatDuration(att.duration_ms)}{/if}
                </span>
              {/if}
            </span>
            <span class="label">
              <span class="name truncate">{title}</span>
              {#if mode === 'list'}
                <span class="sub truncate">{att?.filename !== title && att ? att.filename : description || url}</span>
              {/if}
            </span>
            {#if mode === 'list'}
              <span class="domain truncate">{link?.domain}</span>
              <span class="size font-mono-meta">{att ? formatBytes(att.size_bytes) : block.metadata?.arena_block_type}</span>
            {/if}
          </button>
          <button class="check" type="button" aria-pressed={selectedBlock} data-attachment-select={selection.size > 0}
            aria-label={`${selectedBlock ? 'Deselect' : 'Select'} ${title}`}
            onclick={(e) => toggle(block.id, e.shiftKey)}>
            {#if selectedBlock}<Icon name="check" size={13} />{/if}
          </button>
          {#if url}
            <a class="source" href={url} aria-label={`Open source for ${title}`} target="_blank" rel="noopener noreferrer" title={url}>
              <Icon name="external-link" size={13} />
            </a>
          {/if}
        </article>
      {/each}
    </div>
  </div>

  {#if selected.length}
    <div class="actions" role="region" aria-label="Selected blocks">
      <button class="drag" type="button" draggable={!native} title="Drag selected files" aria-label="Drag selected files"
        onpointerdown={(e) => beginNativePointerDrag(e, () => files, { onError: onToast })}
        ondragstart={(e) => !native && setBrowserAttachmentDragData(e, files)}>
        <Icon name="grip" size={14} /><span class="font-mono-meta">{selected.length} selected</span>
      </button>
      <button type="button" onclick={keep}><Icon name="layers" size={14} />Add to Shelf</button>
      <button type="button" onclick={e => copy(selected, e)}><Icon name="copy" size={14} />Copy</button>
      <button type="button" onclick={download}
        title="Download selection" aria-label="Download selection"><Icon name="download" size={14} /></button>
      <select aria-label="Move selected blocks to channel" disabled={moving}
        onchange={(e) => { const slug = e.currentTarget.value; e.currentTarget.value = ''; void move(slug); }}>
        <option value="">Move to…</option>
        {#each channels as channel (channel.id)}
          <option value={channel.slug}>{channelLabel(channel.slug)}</option>
        {/each}
      </select>
      <button type="button" onclick={clearSelection} aria-label="Clear selection" title="Clear selection (Esc)"><Icon name="x" size={14} /></button>
    </div>
  {/if}
</section>

<style>
  .workspace {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    position: relative;
    container-type: inline-size;
    color: var(--ink-primary);
    font-size: 12px;
  }
  header, .toolbar, .filters, .modes, .search, .notice, .actions, .kind, button, a {
    display: flex;
    align-items: center;
    gap: 6px;
  }
  button, a {
    flex: none;
    height: 28px;
    padding: 0 7px;
    border-radius: var(--radius-control);
    color: var(--ink-secondary);
    cursor: pointer;
    transition: background-color 120ms;
  }
  button:hover, a:hover { color: var(--ink-primary); background: var(--bg-hover); }
  button:disabled { color: var(--ink-muted); cursor: default; background: none; }
  button:focus-visible, a:focus-visible, select:focus-visible { outline: 2px solid var(--accent); outline-offset: 1px; }
  .toolbar, .notice { flex: none; padding: 0 16px; border-bottom: 1px solid var(--border-hairline); }
  header.arena-header { justify-content: flex-start; gap: 6px; white-space: nowrap; font-size: 12px; color: var(--ink-primary); }
  .mobile { display: none; }
  .back { max-width: 18%; }
  .divider { width: 1px; height: 15px; margin: 0 6px; background: var(--border-subtle); }
  h1 { font-size: 14.5px; font-weight: 600; letter-spacing: -0.015em; }
  .owner { max-width: 16%; color: var(--ink-secondary); }
  .count { color: var(--ink-muted); font-size: 11px; margin-left: 4px; }
  .modes { margin-left: auto; padding: 2px; background: var(--bg-subtle); border-radius: var(--radius-control); gap: 2px; }
  .modes button { height: 24px; border-radius: max(0px, calc(var(--radius-control) - 2px)); }
  .modes [aria-pressed='true'] { background: var(--bg-canvas); color: var(--ink-primary); font-weight: 500; }
  .toolbar { padding-block: 8px; flex-wrap: wrap; }
  .filters { gap: 2px; max-width: 100%; overflow-x: auto; }
  .filters [aria-pressed='true'] { background: var(--bg-selected); color: var(--ink-primary); font-weight: 500; }
  .search { margin-left: auto; width: clamp(134px, 19%, 220px); padding: 0 8px; color: var(--ink-muted); background: var(--bg-subtle); border-radius: var(--radius-control); }
  .search:focus-within { outline: 1px solid var(--accent); }
  input { height: 28px; flex: 1; min-width: 0; color: var(--ink-primary); outline: none; }
  input::placeholder { color: var(--ink-muted); }
  .notice { min-height: 34px; color: var(--ink-secondary); font-size: 11.5px; }
  .notice button { color: var(--accent); }
  .scroll { min-height: 0; flex: 1; overflow-y: auto; padding: 18px 20px 84px; }
  .empty { padding: 52px 12px; text-align: center; color: var(--ink-muted); }
  .blocks { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(174px, 100%), 1fr)); gap: 14px 12px; }
  article { position: relative; min-width: 0; }
  .target {
    height: auto;
    width: 100%;
    padding: 0;
    color: var(--ink-primary);
    text-align: left;
    flex-direction: column;
    align-items: stretch;
    border-radius: var(--radius-card);
    user-select: none;
  }
  .target:hover { background: transparent; }
  .visual { cursor: zoom-in; }
  .art {
    aspect-ratio: 1;
    position: relative;
    min-width: 0;
    display: grid;
    grid-template-rows: minmax(0, 1fr);
    grid-template-columns: minmax(0, 1fr);
    background: var(--bg-subtle);
    border-radius: var(--radius-card);
    pointer-events: none;
    overflow: hidden;
  }
  .selected .art { outline: 2px solid var(--accent); }
  .kind, .check {
    position: absolute;
    color: var(--ink-primary);
    background: var(--bg-canvas);
    border-radius: 4px;
    font-size: 10px;
  }
  .kind { bottom: 7px; right: 7px; padding: 4px; gap: 3px; }
  .excerpt { display: flex; flex-direction: column; gap: 10px; align-items: flex-start; padding: 16px; overflow: hidden; color: var(--ink-secondary); }
  .excerpt span { font-size: 13px; line-height: 1.5; overflow-wrap: anywhere; display: -webkit-box; -webkit-box-orient: vertical; line-clamp: 6; -webkit-line-clamp: 6; overflow: hidden; }
  .label { min-width: 0; padding: 0 25px 0 1px; line-height: 20px; }
  .label span { display: block; }
  .check, .source { justify-content: center; padding: 0; opacity: 0; transition: opacity 120ms; }
  .check { width: 19px; height: 19px; top: 8px; left: 8px; border: 1px solid var(--ink-muted); }
  .check:hover { border-color: var(--accent); }
  .selected .check { color: var(--accent-fg); background: var(--accent); border-color: var(--accent); }
  .source { position: absolute; right: 0; bottom: 0; width: 22px; height: 21px; }
  article:hover :is(.check, .source), article:focus-within :is(.check, .source), .selecting .check { opacity: 1; }
  .list { display: block; }
  .list article { border-bottom: 1px solid var(--border-hairline); display: flex; align-items: center; gap: 12px; padding: 6px; }
  .list article:hover { background: var(--bg-subtle); }
  .list .selected { background: var(--accent-soft); }
  .list .target { flex: 1; flex-direction: row; align-items: center; gap: 12px; min-width: 0; }
  .list .check, .list .source { position: static; flex: none; opacity: 1; }
  .list .check { order: -1; width: 16px; height: 16px; }
  .list .art { flex: none; width: 40px; }
  .list .kind { display: none; }
  .list .label { flex: 1; line-height: 17px; padding: 0; }
  .list .name { font-size: 13px; font-weight: 500; }
  .size, .sub, .domain { color: var(--ink-muted); font-size: 11.5px; }
  .size { width: 85px; text-align: right; }
  .domain { width: 20%; }
  .actions {
    position: absolute;
    bottom: 14px;
    left: 50%;
    transform: translateX(-50%);
    background: var(--action-primary-bg);
    color: var(--action-primary-ink);
    box-shadow: var(--shadow-popover);
    padding: 6px 8px;
    gap: 4px;
    border-radius: var(--radius-overlay);
    flex-wrap: wrap;
    justify-content: center;
    width: max-content;
    max-width: calc(100% - 24px);
  }
  .actions button { color: inherit; }
  .actions button:hover { background: var(--action-primary-hover); }
  .actions .drag { cursor: grab; }
  select { color: var(--ink-primary); background: var(--bg-canvas); border-radius: var(--radius-control); padding: 4px; max-width: 130px; cursor: pointer; }
  @media (hover: none) { .source { opacity: 1; } }
  @media (pointer: coarse) {
    .actions :is(button, select) { min-width: 44px; min-height: 44px; justify-content: center; }
  }
  @media (max-width: 767px) { .desktop { display: none; } .mobile { display: flex; } }
  @container toolbar (max-width: 710px) {
    .owner, .modes span { display: none; }
  }
  @container toolbar (max-width: 490px) {
    .back span, .count, .divider { display: none; }
  }
  @container (max-width: 710px) {
    .domain { display: none; }
    .search { flex: 1; margin-left: 0; }
    .filters { width: 100%; }
    .toolbar { padding-inline: 10px; }
    .scroll { padding: 12px 12px 110px; }
    .blocks { grid-template-columns: repeat(auto-fill, minmax(min(140px, 100%), 1fr)); gap: 10px; }
    .excerpt span { line-clamp: 4; -webkit-line-clamp: 4; }
  }
  @container (max-width: 490px) {
    .size { display: none; }
    .list article, .list .target { gap: 8px; }
    .filters button { padding-inline: 5px; }
  }
</style>
