<script lang="ts">
  import { preserveSuffix } from '../lib/filename';
  import { copyFeedback } from '../lib/copyFeedback';
  import { onDestroy, untrack } from 'svelte';
  import { autofocus, showDialog } from '../lib/focus';
  import { fetchItem, HttpError, postShelfReference } from '../lib/api';
  import { channelLabel, channelIndex, isPermanentChannel, permanentDestination } from '../lib/channels';
  import { copyAttachments, copyTextWithFallback } from '../lib/assetActions';
  import {
    beginNativePointerDrag, downloadAttachments, isTauri, openShelfWindow, prewarmDragAttachments,
    setBrowserAttachmentDragData, showSavedItem
  } from '../lib/native';
  import { itemTitle } from '../lib/quickFind';
  import { recordTargets } from '../lib/usage';
  import { shelfFiles, shelfSources, shelfTargets, type ShelfEntry, type ShelfStore, type ShelfTarget } from '../lib/shelf';
  import { canWarmShelf } from '../lib/shelfView';
  import type { Attachment, Channel, Item, StatusResponse } from '../lib/types';
  import ShareDialog from './ShareDialog.svelte';
  import AssetQuickLook from './AssetQuickLook.svelte';
  import AssetThumbnail from './AssetThumbnail.svelte';
  import WorkspaceExport from './WorkspaceExport.svelte';
  import Icon from './Icon.svelte';
  import MediaToolsPrompt from './MediaToolsPrompt.svelte';
  import { useMediaTools } from '../lib/mediaTools.svelte';
  import { watchDragReset } from '../lib/dragPreview';

  let { shelf, channels, status, connected = false, detached = false, onNotify, onPosted, onRemoved }: {
    shelf: ShelfStore;
    channels: Channel[];
    status?: StatusResponse | null;
    connected?: boolean;
    detached?: boolean;
    onNotify: (message: string, opts?: { actionLabel?: string; onAction?: () => void; durationMs?: number }) => void;
    onRemoved?: (message: string, restore: () => Promise<unknown>) => void;
    onPosted?: (item: Item, libraryId: string | null) => void;
  } = $props();

  const native = isTauri();
  const tools = useMediaTools();
  let prompt = $state<ReturnType<typeof MediaToolsPrompt>>();
  const currentChannels = $derived(channelIndex(channels));
  const entries = $derived($shelf.entries);
  const files = $derived(shelfFiles(entries));
  const needsTools = $derived(tools.missing && entries.some(entry => entry.region));
  const destinations = $derived(channels.filter(isPermanentChannel));
  const reorderType = 'application/x-wzyrm-shelf-entry';
  let preview = $state.raw<ShelfEntry | null>(null);
  let form = $state(false);
  let sharing = $state.raw<ShelfTarget[] | null>(null);
  let destinationId = $state('');
  const destination = $derived(destinations.find((channel) => channel.id === destinationId));
  let note = $state('');
  let busy = $state(false);
  let preparing = $state(false);
  let error = $state('');
  let track = $state<HTMLDivElement>();
  let moving = $state('');
  let over = $state('');
  let suppressClick = false;
  let origin: { key: string; x: number; y: number; pointer: number } | null = null;

  $effect(() => {
    const store = shelf;
    if (!connected || !store.libraryId) return;
    const ids = untrack(() => new Set(shelfSources($shelf).map(entry => entry.item.id)));
    const controller = new AbortController();
    const { signal } = controller;
    async function refresh() {
      const queue = [...ids];
      for (let i = 0; i < queue.length && !signal.aborted; i += 20) {
        const sources = new Map<string, Item | undefined>();
        const batch = queue.slice(i, i + 20).values();
        async function worker() {
          for (const id of batch) {
            if (signal.aborted) return;
            try { sources.set(id, await fetchItem(id, signal)); }
            catch (err) {
              if (err instanceof HttpError && err.status === 404) sources.set(id, undefined);
            }
          }
        }
        await Promise.all(Array.from({ length: 4 }, worker));
        if (!signal.aborted && sources.size) await store.reconcileMany(sources);
      }
    }
    void refresh().catch(report);
    return () => controller.abort();
  });

  function report(err: unknown) {
    const message = err instanceof Error ? err.message : String(err);
    if (form) error = message;
    else onNotify(message);
  }

  async function remove(key?: string) {
    try {
      const store = shelf;
      const { removal } = await store.remove(key);
      if (!removal || shelf !== store) return;
      const message = removal.cleared ? 'Shelf cleared' : 'Removed from shelf';
      const restore = () => store.restore(removal.id);
      if (onRemoved) onRemoved(message, restore);
      else onNotify(message, {
        actionLabel: 'Undo', durationMs: 6500, onAction: () => { void restore().catch(report); }
      });
    } catch (err) { report(err); }
  }

  async function copy(event: MouseEvent) {
    const done = copyFeedback(event);
    const text = entries.map(({ item, attachment }) => !attachment && !item.attachments?.length
      ? item.body || item.links?.[0]?.url : undefined);
    try {
      if (text.every(Boolean)) {
        if (!await copyTextWithFallback(text.join('\n\n'))) throw new Error('Could not copy text');
        recordTargets('copy', entries.map(({ item }) => ({ id: item.id })), shelf.libraryId);
      } else if (needsTools) return prompt?.show();
      else await copyAttachments(files);
      done();
    } catch (err) { report(err); }
  }

  function openForm() {
    error = '';
    note = '';
    const saved = currentChannels.resolve($shelf.channelId, $shelf.channel);
    destinationId = saved && isPermanentChannel(saved) ? saved.id : permanentDestination(channels)?.id ?? '';
    form = true;
  }

  async function submit(e: SubmitEvent) {
    e.preventDefault();
    if (busy || !entries.length || !destination) return;
    busy = true;
    error = '';
    const library = shelf.libraryId;
    try {
      const item = await postShelfReference(destination.id, note.trim(), shelfTargets(entries));
      if (onPosted) onPosted(item, library);
      else onNotify(`Saved to ${channelLabel(currentChannels.resolve(item.channel_id) ?? item.channel_slug)}`, {
        actionLabel: 'Show', onAction: () => void showSavedItem(item).catch(report), durationMs: 7000
      });
      form = false;
    } catch (err) { report(err); }
    finally { busy = false; }
  }

  function resetDrag() {
    moving = '';
    over = '';
    origin = null;
  }

  $effect(() => watchDragReset(resetDrag));

  function insideTrack(e: PointerEvent) {
    if (!track) return false;
    const box = track.getBoundingClientRect();
    return e.clientX >= box.left && e.clientX <= box.right && e.clientY >= box.top && e.clientY <= box.bottom;
  }

  let warmTimer: ReturnType<typeof setTimeout>;
  function cancelWarm() { clearTimeout(warmTimer); }
  function warm(targets: Attachment[]) {
    cancelWarm();
    if (native && canWarmShelf(targets)) {
      warmTimer = setTimeout(() => prewarmDragAttachments(targets, { eager: true }), 220);
    }
  }
  onDestroy(cancelWarm);

  function pointerDown(e: PointerEvent, entry?: ShelfEntry) {
    suppressClick = false;
    if (!native || e.button !== 0) return;
    const targets = entry ? shelfFiles([entry]) : files;
    if (entry) {
      origin = { key: entry.key, x: e.clientX, y: e.clientY, pointer: e.pointerId };
    }
    if (entry ? tools.missing && entry.region : needsTools) {
      if (!entry) prompt?.show();
      return;
    }
    cancelWarm();
    beginNativePointerDrag(e, () => targets, {
      prewarm: canWarmShelf(targets),
      shouldStart: (event) => !entry || !insideTrack(event),
      onPreparingChange: (value) => preparing = value,
      onDragStart: () => {
        suppressClick = true;
        resetDrag();
        if (targets.some((file) => file.source_offline)) onNotify('Offline files skipped');
      },
      onError: report
    });
  }

  function pointerMove(e: PointerEvent) {
    if (!origin || origin.pointer !== e.pointerId || Math.hypot(e.clientX - origin.x, e.clientY - origin.y) < 6) return;
    suppressClick = true;
    moving = origin.key;
    if (!track || !insideTrack(e)) {
      if (tools.missing && entries.some(entry => entry.key === moving && entry.region)) prompt?.show();
      return;
    }
    const bounds = track.getBoundingClientRect();
    if (e.clientX < bounds.left + 22) track.scrollLeft -= 10;
    if (e.clientX > bounds.right - 22) track.scrollLeft += 10;
    const closest = Array.from(track.children).map((tile) => {
      const rect = tile.getBoundingClientRect();
      return { key: (tile as HTMLElement).dataset.key, distance: Math.abs(rect.left + rect.width / 2 - e.clientX) };
    }).sort((a, b) => a.distance - b.distance)[0];
    over = closest?.key ?? '';
  }

  function pointerUp(e: PointerEvent) {
    if (origin?.pointer !== e.pointerId) return;
    if (moving && over && insideTrack(e)) void shelf.move(moving, over).catch(report);
    resetDrag();
  }

  function browserDrag(e: DragEvent, targets: Attachment[], entry?: ShelfEntry) {
    if (native || !e.dataTransfer || !targets.length) return;
    suppressClick = true;
    if (entry ? tools.missing && entry.region : needsTools) {
      prompt?.show();
      if (!entry) return e.preventDefault();
    } else setBrowserAttachmentDragData(e, targets);
    if (targets.length === 1 && entry && !entry.region && !entry.attachment && !entry.item.attachments?.length) {
      e.dataTransfer.setData('text/plain', entry.item.body);
    }
    if (entry) {
      moving = entry.key;
      e.dataTransfer.setData(reorderType, moving);
      e.dataTransfer.effectAllowed = 'copyMove';
    }
  }

  function reorder(e: DragEvent, key: string) {
    if (!moving || !e.dataTransfer?.types.includes(reorderType)) return;
    e.preventDefault();
    e.stopPropagation();
    over = key;
    e.dataTransfer.dropEffect = 'move';
    if (e.type === 'drop') {
      void shelf.move(moving, key).catch(report);
      resetDrag();
    }
  }

  function tileKey(e: KeyboardEvent, index: number) {
    suppressClick = false;
    if (!['ArrowRight', 'ArrowLeft'].includes(e.key)) return;
    e.preventDefault();
    e.stopPropagation();
    const next = index + (e.key === 'ArrowRight' ? 1 : -1);
    if (!entries[next]) return;
    if (e.altKey) void shelf.move(entries[index].key, entries[next].key).catch(report);
    else track?.querySelectorAll<HTMLButtonElement>('.tile')[next]?.focus();
  }
</script>

<svelte:window onpointermove={pointerMove} onpointerup={pointerUp}
  onpointercancel={(e) => { if (origin?.pointer === e.pointerId) resetDrag(); }} />

{#if entries.length}
  <div class="shelf mt-1 mx-3 sm:mx-5" class:detached data-wzyrm-part="shelf" role="region" aria-label="Shelf">
    {#if $shelf.collapsed && !detached}
      <button type="button" class="pill" aria-label="Expand shelf" onclick={() => shelf.collapse(false).catch(report)}>
        <Icon name="layers" size={14} /> Shelf <span class="count">{entries.length}</span><Icon name="chevron-up" size={14} />
      </button>
    {:else}
      <div class="strip">
        <div class="toolbar">
          <button type="button" class="grip" draggable={!native} title={native ? 'Drag all files' : 'Download all'}
            aria-label="Drag All" onpointerenter={() => warm(files)} onpointerleave={cancelWarm}
            onpointerdown={(e) => pointerDown(e)} ondragstart={(e) => browserDrag(e, files)}
            onclick={(e) => {
              if (suppressClick && e.detail) return;
              if (needsTools) return prompt?.show();
              if (native) onNotify('Drag the handle to export all files');
              else void downloadAttachments(files).catch(report);
            }}>
            <Icon name="grip" size={16} /> <span class="count">{entries.length}</span> on shelf
            {#if preparing}<span class="label" role="status">Preparing…</span>{/if}
          </button>
          <div class="spacer"></div>
          {#if native && !detached}
            <button title="Detach shelf" aria-label="Detach shelf" onclick={() => openShelfWindow().catch(report)}><Icon name="pip" size={15} /></button>
          {/if}
          <button title="Copy" aria-label="Copy shelf" onclick={copy}><Icon name="copy" size={14} /></button>
          <button title="Share" aria-label="Share shelf" onclick={() => sharing = shelfTargets(entries)}><Icon name="share" size={14} /></button>
          {#if !detached}<WorkspaceExport {entries} {onNotify} />{/if}
          <button title="Save as Reference" aria-label="Save as Reference" onclick={openForm}>
            <Icon name="bookmark" size={14} /><span class="label">Save as Reference</span>
          </button>
          {#if !detached}
            <button title="Collapse shelf" aria-label="Collapse shelf" onclick={() => shelf.collapse(true).catch(report)}><Icon name="chevron-down" size={15} /></button>
          {/if}
          <button title="Clear shelf" aria-label="Clear shelf" onclick={() => remove()}><Icon name="x" size={15} /></button>
        </div>
        <div class="track" bind:this={track}>
          {#each entries as entry, index (entry.key)}
            {@const file = entry.attachment || entry.item.attachments?.[0]}
            {@const title = itemTitle(entry.item, file)}
            <div class="slot" data-key={entry.key} class:moving={moving === entry.key} class:over={over === entry.key && moving !== over}>
              <button type="button" class="tile" aria-label={`Preview ${title}`} title={`${title} · ${channelLabel(entry.item.channel_slug)}`}
                draggable={!native}
                onpointerenter={() => native && warm(shelfFiles([entry]))} onpointerleave={cancelWarm}
                onpointerdown={(e) => pointerDown(e, entry)}
                onkeydown={(e) => tileKey(e, index)}
                ondragstart={(e) => browserDrag(e, shelfFiles([entry]), entry)}
                ondragend={resetDrag}
                ondragover={(e) => reorder(e, entry.key)} ondrop={(e) => reorder(e, entry.key)}
                onclick={(e) => { if (!suppressClick || e.detail === 0) preview = entry; }}>
                <AssetThumbnail item={entry.item} attachment={file} size={detached ? 60 : 44} />
                {#if detached}<span class="filename" use:preserveSuffix={title === file?.filename ? title : ''}>{title}</span>{/if}
                {#if !entry.attachment && entry.sourceCount > 1}<span class="total">{entry.sourceCount}</span>{/if}
              </button>
              <button type="button" class="remove" title="Remove from shelf" aria-label={`Remove ${title}`} onclick={() => remove(entry.key)}>
                <Icon name="x" size={12} />
              </button>
            </div>
          {/each}
        </div>
      </div>
      <MediaToolsPrompt bind:this={prompt} />
    {/if}
  </div>
{/if}

{#if preview}
  <AssetQuickLook item={preview.item} {currentChannels} attachment={preview.attachment} refresh onClose={() => preview = null} />
{/if}

{#if sharing}
  <ShareDialog targets={sharing} {status} onClose={() => sharing = null} onSent={() => onNotify('Sent to your devices')} onCopied={() => onNotify('24h link copied')} />
{/if}

{#if form}
  <dialog use:showDialog={() => { if (!busy) form = false; }} aria-label="Save as Reference"
    oncancel={(e) => { if (busy) e.preventDefault(); else form = false; }}>
    <form onsubmit={submit}>
      <header data-tauri-drag-region>Save as Reference
        <select bind:value={destinationId} aria-label="Destination channel">
          {#if !destination}<option disabled value={destinationId}>Choose a channel</option>{/if}
          {#each destinations as channel (channel.id)}
            <option value={channel.id}>{channelLabel(channel)}</option>
          {/each}
        </select>
      </header>
      <input use:autofocus aria-label="Optional note" placeholder="Optional note" bind:value={note} />
      {#if !destination}<p>Choose a channel without automatic expiry.</p>{/if}
      {#if error}<p role="alert">{error}</p>{/if}
      <div class="controls">
        <button type="button" disabled={busy} onclick={() => { form = false; }}>Cancel</button>
        <button type="submit" class="primary" disabled={busy || !entries.length || !destination}>
          {busy ? 'Working…' : 'Save'}
        </button>
      </div>
    </form>
  </dialog>
{/if}

<style>
  .shelf { container-type: inline-size; flex: none; user-select: none; }
  .strip, .pill { background: var(--bg-elevated); border: 1px solid var(--border-subtle); border-radius: var(--radius-overlay); box-shadow: var(--shadow-toolbar); }
  .strip { display: flex; flex-direction: column; padding: 5px 7px 2px; }
  .toolbar, .controls, header, button { display: flex; align-items: center; gap: 5px; }
  .toolbar { gap: 2px; }
  .spacer { flex: 1; }
  button { cursor: pointer; color: var(--ink-secondary); border-radius: var(--radius-control); padding: 6px 7px; white-space: nowrap; font-size: 12px; line-height: 16px; }
  button:hover, button:focus-visible { color: var(--ink-primary); background: var(--bg-hover); }
  button:focus-visible, select:focus-visible, input:focus-visible { outline: 2px solid var(--accent); outline-offset: 1px; }
  .grip, .pill { font-weight: 500; padding: 5px 7px; color: var(--ink-primary); }
  .pill { border-radius: 100px; padding: 5px 10px; }
  .grip, .tile { cursor: grab; touch-action: none; }
  .grip:active, .tile:active { cursor: grabbing; }
  .grip .label { margin-left: 4px; color: var(--ink-muted); font-weight: 400; }
  .count, .total { font-family: var(--font-mono); font-variant-numeric: tabular-nums; }
  .track { display: flex; align-items: center; gap: 9px; overflow-x: auto; padding: 7px 6px 6px; min-height: 0; }
  .slot { flex: none; position: relative; }
  .moving :global(.asset-thumbnail > img) { opacity: .64; }
  .moving :global(.asset-thumbnail:not(:has(> img))) {
    --thumb-ground: var(--bg-selected);
    outline: 1px dashed var(--ink-muted);
    outline-offset: -1px;
  }
  .moving :global([data-file-type-icon]) { background: transparent; border-color: transparent; }
  .over .tile { outline: 2px solid var(--accent); outline-offset: 2px; }
  .tile { padding: 0; }
  .total, .remove { position: absolute; right: -5px; background: var(--bg-elevated); color: var(--ink-primary); border: 1px solid var(--border-strong); }
  .total { bottom: -2px; font-size: 10px; border-radius: 4px; padding: 0 3px; }
  .remove { top: -6px; border-radius: 50%; padding: 2px; opacity: 0; }
  .slot:hover .remove, .slot:focus-within .remove { opacity: 1; }
  .detached { margin: 0; display: flex; flex: 1; min-height: 0; }
  .detached .strip { border: none; box-shadow: none; padding: 0; width: 100%; }
  .detached .track { flex: 1; }
  .detached .tile { flex-direction: column; gap: 4px; }
  .detached .total { bottom: 19px; }
  .filename { width: 80px; overflow: hidden; text-overflow: ellipsis; font-size: 11px; line-height: 15px; }
  dialog { margin: auto; max-width: 96vw; max-height: 96vh; border: 1px solid var(--border-subtle); border-radius: var(--radius-overlay); background: var(--bg-elevated); color: var(--ink-primary); box-shadow: var(--shadow-popover); }
  dialog::backdrop { background: var(--bg-overlay); }
  form { display: grid; gap: 12px; width: min(350px, 94vw); padding: 16px; font-size: 13px; }
  header { gap: 12px; font-weight: 500; }
  select, input { flex: 1; min-width: 0; padding: 6px 8px; font-weight: 400; border-radius: var(--radius-control); border: 1px solid var(--border-subtle); background: var(--bg-canvas); }
  p { color: var(--ink-secondary); font-size: 12px; }
  .controls { justify-content: flex-end; }
  .controls button { padding: 6px 12px; }
  .primary { background: var(--action-primary-bg); color: var(--action-primary-ink); }
  .primary:hover, .primary:focus-visible { background: var(--action-primary-hover); color: var(--action-primary-ink); }
  @container (min-width: 644px) {
    .shelf:not(.detached) .strip { flex-direction: row; align-items: center; padding: 3px 7px; }
    .shelf:not(.detached) .toolbar { display: contents; }
    .shelf:not(.detached) .grip { order: -2; }
    .shelf:not(.detached) .track { flex: 1; order: -1; margin: 0 6px; }
    .shelf:not(.detached) .spacer { display: none; }
  }
  @container (max-width: 530px) { .shelf:not(.detached) .label { display: none; } }
  @container (max-width: 422px) { .label { display: none; } }
  @media (max-height: 198px) { .filename { display: none; } .detached .total { bottom: -2px; } }
  @container (max-width: 320px) { .toolbar button { padding: 5px; } }
  @media (hover: none) { .remove { opacity: 1; } }
  @media (max-height: 240px) { form { padding: 10px; gap: 7px; } }
</style>
