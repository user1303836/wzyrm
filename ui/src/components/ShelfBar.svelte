<script lang="ts">
  import { onDestroy, setContext, tick, untrack } from 'svelte';
  import { fetchItem, getEffectiveHubUrl, HttpError, isLoopbackHub, postShelfReference } from '../lib/api';
  import { copyAttachments, copyTextWithFallback } from '../lib/assetActions';
  import { saveCaptures } from '../lib/capture';
  import { channelLabel, channelIndex, permanentDestination } from '../lib/channels';
  import { subscribeContextMenu } from '../lib/contextMenu';
  import { copyFeedback } from '../lib/copyFeedback';
  import { cachedFileIconsOnly } from '../lib/fileIcons';
  import { rovingList } from '../lib/focus';
  import { formatBytes } from '../lib/format';
  import { isCompositionKey, isEditing } from '../lib/hotkeys';
  import { blocksWorkspaceInput, dismissLayer } from '../lib/layerStack';
  import { useMediaTools } from '../lib/mediaTools.svelte';
  import {
    beginNativePointerDrag, isTauri, openShelfWindow, prepareDragFiles, setBrowserAttachmentDragData, showSavedItem
  } from '../lib/native';
  import { watchShelfCarry } from '../lib/shelfCarry';
  import { collectTargets, watchShelfDrops } from '../lib/shelfDrop';
  import { addedMessage, createShelfRemovalGuard, shelfEntry, shelfFiles, shelfSources, shelfTargets, type ShelfEntry, type ShelfStore, type ShelfTarget } from '../lib/shelf';
  import { isUndoShortcut } from '../lib/undo';
  import { canWarmShelf, duplicateFileKeys, firstFile, shelfKind, shelfKinds, shelfView, type ShelfKind, type ShelfLayout, type ShelfSort } from '../lib/shelfView';
  import type { Attachment, Channel, ChannelRedirects, Item, StatusResponse } from '../lib/types';
  import { recordTargets } from '../lib/usage';
  import type { ExportNotice } from '../lib/workspaceExport';
  import AssetQuickLook from './AssetQuickLook.svelte';
  import AssetThumbnail from './AssetThumbnail.svelte';
  import Icon from './Icon.svelte';
  import MediaToolsPrompt from './MediaToolsPrompt.svelte';
  import { shelfDragSource, subscribeChannelMoveDrag } from '../lib/dragPreview';
  import ShareDialog from './ShareDialog.svelte';
  import ShelfInspector from './ShelfInspector.svelte';
  import ShelfPopover from './ShelfPopover.svelte';
  import ShelfSend from './ShelfSend.svelte';
  import ShelfTrack from './ShelfTrack.svelte';
  import RenameAttachment from './RenameAttachment.svelte';
  import WorkspaceExport from './WorkspaceExport.svelte';

  let { shelf, channels, channelRedirects, status, connected = false, detached = false, onNotify, onPosted, onRemoved,
    onReveal, onClose, onRenameAttachment, getItems, pending = $bindable(0), extraHeight = $bindable(0) }: {
    shelf: ShelfStore;
    channels: Channel[];
    channelRedirects?: ChannelRedirects;
    status?: StatusResponse | null;
    connected?: boolean;
    detached?: boolean;
    onNotify: ExportNotice;
    onRemoved?: (message: string, restore: () => Promise<unknown>, id: string) => void;
    onPosted?: (item: Item, libraryId: string | null) => void;
    onReveal?: (item: Item) => void;
    onRenameAttachment: (id: string, name: string, itemId: string) => Promise<void>;
    onClose?: () => void;
    extraHeight?: number;
    pending?: number;
    getItems?: () => Item[];
  } = $props();

  const native = isTauri();
  setContext(cachedFileIconsOnly, !native);
  const tools = useMediaTools();
  let prompt = $state<ReturnType<typeof MediaToolsPrompt>>();
  let root = $state<HTMLElement>();
  let track = $state<ReturnType<typeof ShelfTrack>>();
  let renameTarget = $state.raw<Attachment | null>(null);
  let contextOpen = $state(false);
  $effect(() => subscribeContextMenu(menu => contextOpen = menu.open));
  let more = $state<HTMLButtonElement>();
  let browse = $state<HTMLButtonElement>();
  let send = $state<HTMLButtonElement>();
  let width = $state(0);
  let height = $state(0);
  let room = $state(0);
  let inspector = $state(false);
  let layout = $state<ShelfLayout>('grid');
  let kind = $state<ShelfKind>('all');
  let sort = $state<ShelfSort>('added');
  let query = $state('');
  let selection = $state.raw(new Set<string>());
  let anchor = '';
  let rangeBase: Set<string> | undefined;
  let preview = $state.raw<ShelfEntry>();
  let menu = $state(false);
  let sending = $state(false);
  let sharing = $state.raw<ShelfTarget[]>();
  let preparing = $state(false);
  let exporting = $state(false);
  let suppressClick = false;
  let dropKind = $state<'items' | 'files' | null>(null);
  let over = $state(false);
  const removalGuard = createShelfRemovalGuard();

  const currentChannels = $derived(channelIndex(channels, [], channelRedirects));
  const current = $derived(currentChannels.resolve($shelf.channelId, $shelf.channel));
  const destination = $derived(current ?? (!$shelf.channelId ? permanentDestination(channels) : undefined));
  let wsAcceptsShelf = $state(false);
  let wsOverShelf = $state(false);
  $effect(() => {
    if (detached) return;
    return subscribeChannelMoveDrag(state => {
      wsAcceptsShelf = !!state.acceptsShelf;
      wsOverShelf = !!state.hoveredShelf;
    });
  });
  const effectiveDropKind = $derived(dropKind ?? (wsAcceptsShelf ? 'items' : null));
  const effectiveOver = $derived(over || wsOverShelf);
  const dropTitle = $derived(effectiveDropKind === 'items' ? 'Add to shelf' :
    destination ? `Save in ${channelLabel(destination)} and add to shelf` : 'Choose a channel first');
  const entries = $derived($shelf.entries);
  const latest = $derived($shelf.history.at(-1));
  const collapsed = $derived(!detached && $shelf.collapsed);
  const open = $derived(detached || (inspector && !collapsed));
  const small = $derived(detached && height < 268);
  const direct = $derived(open && width >= 575);
  const kinds = $derived.by(() => {
    const available = new Set(entries.map(shelfKind));
    return (Object.keys(shelfKinds) as ShelfKind[]).filter(value => value !== 'all' && available.has(value));
  });
  const results = $derived(open ? shelfView(entries, kind, query, sort) : entries);
  const picked = $derived(open && selection.size ? results.filter(entry => selection.has(entry.key)) : []);
  const scope = $derived(picked.length ? picked : results);
  const files = $derived(shelfFiles(scope));
  const duplicates = $derived(menu ? duplicateFileKeys(scope) : []);
  const size = $derived(files.reduce((sum, file) => sum + (file.size_bytes || 0), 0));
  const summary = $derived(preparing ? 'Preparing…' : scope.some(row => row.region) || !size
    ? `${scope.length} ${scope.length === 1 ? 'item' : 'items'}` : formatBytes(size));
  const dragLabel = $derived(picked.length ? 'Drag selected' : 'Drag All');
  const manual = $derived(!open || sort === 'added');

  $effect(() => {
    const store = shelf;
    if (!store.libraryId) return;
    const controller = new AbortController();
    const { signal } = controller;
    const stop = watchShelfDrops({
      library: store.libraryId, detached,
      show: (kind, hit) => { dropKind = kind; over = hit; },
      receive: async targets => {
        try {
          const rows = await collectTargets(targets, getItems?.() ?? [], signal);
          const { added } = await store.add(rows);
          if (!signal.aborted) onNotify(addedMessage(added, rows.length));
        } catch (err) { if (!signal.aborted) report(err); }
      },
      save: async files => {
        if (!destination) return onNotify('Choose a channel in the main window.');
        const channel = destination;
        pending++;
        try {
          const [saved] = await saveCaptures({
            libraryId: store.libraryId, channel, threadId: null, isCurrent: () => !signal.aborted && store === shelf
          }, [{ body: '', files }]);
          if (signal.aborted || !saved) return;
          if ('channelSlug' in saved) return onNotify('Files queued. Add them to the shelf once saved.');
          const item = currentChannels.item(saved);
          await store.add((item.attachments ?? []).map(att => shelfEntry(item, att)));
          if (signal.aborted) return;
          onPosted?.(item, store.libraryId);
          onNotify(`Saved in ${channelLabel(channel)} and added to shelf`);
        } catch (err) { if (!signal.aborted) report(err); }
        finally { pending--; }
      }
    });
    return () => { controller.abort(); stop(); };
  });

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

  $effect(() => {
    if (entries.length && !collapsed) return;
    inspector = menu = sending = false;
    preview = sharing = undefined;
    resetFilters();
  });

  $effect(() => {
    if (kind !== 'all' && !kinds.includes(kind)) kind = 'all';
  });

  $effect(() => {
    const key = preview?.key;
    if (!key) return;
    const next = entries.find(entry => entry.key === key);
    if (!next) preview = undefined;
    else if (next !== preview) preview = next;
  });

  $effect(() => {
    query;
    kind;
    untrack(() => {
      clearSelection();
      track?.resetPosition();
    });
  });

  $effect(() => {
    if (!root || !open || detached) return;
    const el = root;
    const update = () => { room = Math.max(0, Math.floor(el.getBoundingClientRect().bottom) - 14); };
    update();
    const observer = new ResizeObserver(update);
    observer.observe(el.parentElement!);
    window.addEventListener('resize', update);
    return () => {
      observer.disconnect();
      window.removeEventListener('resize', update);
    };
  });

  $effect(() => {
    const store = shelf;
    const events = new AbortController();
    window.addEventListener('keydown', e => {
      if (isCompositionKey(e) || e.defaultPrevented || blocksWorkspaceInput('shelf')) return;
      if (!isUndoShortcut(e, isEditing(e))) return;
      if (removalGuard.undoPending(store, () => {
        if (shelf === store) onNotify('Restored to shelf');
      }, err => {
        if (shelf === store) report(err);
      })) {
        e.preventDefault();
        e.stopImmediatePropagation();
      }
    }, { signal: events.signal, capture: true });
    return () => events.abort();
  });

  $effect(() => {
    const el = root;
    if (!el || !open || contextOpen) return;
    const events = new AbortController();
    const options = { signal: events.signal, capture: true };
    window.addEventListener('pointerdown', e => {
      if (detached || el.contains(e.target as Node) || blocksWorkspaceInput('shelf') ||
        (e.target instanceof Element && e.target.closest('[data-wzyrm-part="action-toast"]'))) return;
      close(false);
    }, options);
    window.addEventListener('keydown', e => {
      if (isCompositionKey(e) || e.defaultPrevented || blocksWorkspaceInput('shelf')) return;
      if (dismissLayer(e, [track?.pendingMove(), picked.length > 0 && clearSelection, !!query && (() => query = ''),
        kind !== 'all' && (() => kind = 'all'), !detached && close])) return;
      if (!el.contains(e.target as Node) || isEditing(e) || e.altKey || !(e.metaKey || e.ctrlKey)) return;
      if (e.key.toLowerCase() === 'a') {
        e.preventDefault();
        clearSelection();
        selection = new Set(results.map(entry => entry.key));
      } else if (e.key.toLowerCase() === 'c' && scope.length) {
        e.preventDefault();
        if (!e.repeat) void copy(e);
      }
    }, options);
    return () => events.abort();
  });

  $effect(() => {
    extraHeight = open && !detached && entries.length ? Math.max(0, Math.min(508, room) - 70) : 0;
  });

  function report(err: unknown) {
    onNotify(err instanceof Error ? err.message : String(err));
  }

  function clearSelection() {
    selection = new Set();
    anchor = '';
    rangeBase = undefined;
  }

  function resetFilters() {
    kind = 'all';
    sort = 'added';
    query = '';
    clearSelection();
  }

  function close(restore = true) {
    if (detached) { onClose?.(); return; }
    inspector = false;
    resetFilters();
    if (restore) void tick().then(() => browse?.focus({ preventScroll: true }));
  }

  async function expand(focus = true) {
    cancelWarm();
    inspector = true;
    await tick();
    if (focus) await track?.focusAt(0);
  }

  async function collapse(value: boolean) {
    cancelWarm();
    try {
      await shelf.collapse(value);
      await tick();
      if (value) root?.querySelector<HTMLButtonElement>('.unfold')?.focus({ preventScroll: true });
      else browse?.focus({ preventScroll: true });
    } catch (err) { report(err); }
  }

  function select(entry: ShelfEntry, range: boolean, from?: ShelfEntry) {
    if (!open) void expand(false);
    if (range && from && !anchor) anchor = from.key;
    const start = results.findIndex(row => row.key === anchor);
    if (range && start >= 0) {
      rangeBase ??= selection;
      const next = new Set(rangeBase);
      const end = results.indexOf(entry);
      for (const row of results.slice(Math.min(start, end), Math.max(start, end) + 1)) next.add(row.key);
      selection = next;
    } else {
      rangeBase = undefined;
      const next = new Set(selection);
      if (next.has(entry.key)) next.delete(entry.key);
      else next.add(entry.key);
      anchor = entry.key;
      selection = next;
    }
  }

  function selectAll() {
    const all = picked.length === results.length;
    clearSelection();
    if (!all) selection = new Set(results.map(row => row.key));
  }

  export async function remove(keys?: string[]) {
    menu = false;
    if (keys ? !keys.length : !entries.length) return;
    if (keys && root?.contains(document.activeElement) && !document.activeElement?.closest('.tile')) {
      track?.preserveFocus(keys, 0);
    }
    const store = shelf;
    const startSelection = selection;
    const task = store.remove(keys);
    const guard = removalGuard.begin(store, task);
    try {
      const { removal } = await task;
      const undone = guard.finish();
      if (shelf !== store) return;
      if (selection === startSelection && selection.size) {
        anchor = '';
        rangeBase = undefined;
        selection = new Set(picked.map(row => row.key));
      }
      if (undone) {
        await guard.settled;
        return;
      }
      if (!removal) return;
      const message = removal.cleared ? 'Shelf cleared' : removal.entries.length === 1
        ? 'Removed from shelf' : `Removed ${removal.entries.length} from shelf`;
      const restore = () => store.restore(removal.id);
      if (onRemoved) onRemoved(message, restore, removal.id);
      else onNotify(message, {
        actionLabel: 'Undo', durationMs: 6500, onAction: () => { void restore().catch(report); }
      });
    } catch (err) {
      guard.finish();
      report(err);
    }
  }

  async function restoreLatest() {
    menu = false;
    if (!latest) return;
    const store = shelf;
    try {
      await store.restore(latest.id);
      if (store === shelf) onNotify('Restored to shelf');
    } catch (err) { report(err); }
  }

  async function copy(event: MouseEvent | KeyboardEvent) {
    const done = copyFeedback(event);
    menu = false;
    const text = scope.map(({ item, attachment, region }) => !attachment && !region && !item.attachments?.length
      ? item.body || item.links?.[0]?.url : undefined);
    const rows = scope;
    const library = shelf.libraryId;
    try {
      let message;
      if (text.every(Boolean)) {
        if (!await copyTextWithFallback(text.join('\n\n'))) throw new Error('Could not copy text');
        recordTargets('copy', rows.map(({ item }) => ({ id: item.id })), library);
        message = rows.length === 1 ? 'Copied to clipboard' : `Copied ${rows.length} items`;
      } else if (tools.missing && rows.some(row => row.region)) return prompt?.show();
      else message = await copyAttachments(files);
      done();
      onNotify(message);
    } catch (err) { report(err); }
  }

  function posted(item: Item) {
    sending = false;
    if (!detached) close(false);
    if (onPosted) onPosted(item, shelf.libraryId);
    else onNotify(`Saved to ${channelLabel(currentChannels.resolve(item.channel_id) ?? item.channel_slug)}`, {
      actionLabel: 'Show', onAction: () => void showSavedItem(item).catch(report), durationMs: 7000
    });
  }

  async function reveal(entry: ShelfEntry) {
    const store = shelf;
    try {
      const item = await fetchItem(entry.item.id);
      if (store !== shelf) return;
      if (!detached) close(false);
      if (onReveal) onReveal(item);
      else await showSavedItem(item);
    } catch (err) {
      if (err instanceof HttpError && err.status === 404) {
        await store.reconcile(entry.item.id).catch(report);
        onNotify('This item was deleted.');
      } else report(err);
    }
  }

  let warming = false;
  let warmTimer: ReturnType<typeof setTimeout>;
  function cancelWarm() { clearTimeout(warmTimer); }
  function warm(entry?: ShelfEntry) {
    cancelWarm();
    if (!native || warming || !isLoopbackHub(getEffectiveHubUrl())) return;
    const targets = entry ? shelfFiles([entry]) : files;
    if (canWarmShelf(targets)) {
      warmTimer = setTimeout(async () => {
        if (disposed || !isLoopbackHub(getEffectiveHubUrl()) ||
          (entry ? !entries.includes(entry) : targets !== files)) return;
        warming = true;
        try { await prepareDragFiles(targets, { eager: true }); }
        catch { /* An explicit drag can retry. */ }
        finally { warming = false; }
      }, 220);
    }
  }
  let endCarry: (() => void) | undefined;
  let disposed = false;
  onDestroy(() => {
    disposed = true;
    cancelWarm();
    endCarry?.();
    removalGuard.reset();
  });

  function destinations(transfer: DataTransfer | null, rows: ShelfEntry[], targets: Attachment[]) {
    endCarry?.();
    endCarry = watchShelfCarry(transfer, targets, () => channels, async ({ channel, thread }) => {
      try {
        const saved = await postShelfReference(channel.id, '', shelfTargets(rows), thread?.id);
        if (!disposed) posted(saved);
      } catch (err) { if (!disposed) report(err); }
    });
  }

  function carry(event: PointerEvent | DragEvent, entry?: ShelfEntry,
    shouldStart?: (e: PointerEvent) => boolean, started?: () => void) {
    cancelWarm();
    const rows = entry && !selection.has(entry.key) ? [entry] : scope;
    const targets = rows === scope ? files : shelfFiles(rows);
    if (event.type === 'pointerdown') suppressClick = false;
    if (!targets.length || (tools.missing && rows.some(row => row.region))) {
      if (event.type === 'dragstart') event.preventDefault();
      if (!entry) prompt?.show();
      return;
    }
    const workspace = detached ? undefined : shelfDragSource(rows);
    if (event.type === 'dragstart') {
      if (native || targets.every(file => file.source_offline)) return event.preventDefault();
      const drag = event as DragEvent;
      suppressClick = true;
      setBrowserAttachmentDragData(drag, targets, workspace);
      if (drag.dataTransfer && !workspace) destinations(drag.dataTransfer, rows, targets);
      if (targets.length === 1 && !firstFile(rows[0])) drag.dataTransfer?.setData('text/plain', rows[0].item.body);
    } else if (native) {
      beginNativePointerDrag(event as PointerEvent, () => targets, {
        workspace, shouldStart, prewarm: false, onPreparingChange: value => preparing = value,
        onDragStart: () => {
          suppressClick = true;
          started?.();
          if (!workspace) destinations(null, rows, targets);
          if (targets.some(file => file.source_offline)) onNotify('Offline files skipped');
        },
        onError: report
      });
    }
  }
</script>

{#snippet handle()}
  <button type="button" class="grip" draggable={!native} aria-label={dragLabel}
    title={`Drag ${files.length} ${files.length === 1 ? 'file' : 'files'} to a channel, thread or another app${open ? '' : ' · Click to browse'}`}
    disabled={!scope.length}
    onpointerenter={() => warm()} onpointerleave={cancelWarm} onpointerdown={e => carry(e)} ondragstart={e => carry(e)}
    onclick={e => {
      if (suppressClick && e.detail) return;
      if (!open) void expand();
      else onNotify('Drag to a channel, thread or another app');
    }}>
    <Icon name="grip" size={16} />
    <span class="stack-info">
      <span class="stack-title">{picked.length ? `${picked.length} selected` : open ? `${scope.length} ${scope.length === 1 ? 'item' : 'items'}` : 'Shelf'}
        {#if !open}<span class="count">{entries.length}</span>{/if}
      </span>
      <span class="size">{summary}</span>
    </span>
  </button>
{/snippet}

{#snippet actions(inMenu: boolean)}
  <button type="button" title="Copy" aria-label="Copy shelf" disabled={!scope.length} onclick={copy}>
    <Icon name="copy" size={15} /> Copy
  </button>
  <button type="button" title="Share" aria-label="Share shelf" disabled={!scope.length} onclick={() => {
    menu = false;
    sharing = shelfTargets(scope);
  }}>
    <Icon name="share" size={15} /> Share
  </button>
  <WorkspaceExport entries={scope} {onNotify} menu={inMenu} bind:exporting onDone={() => menu = false}
    onRequireTools={tools.missing ? () => prompt?.show() : undefined} />
{/snippet}

{#if entries.length}
  <section class="shelf" class:detached class:over={effectiveOver} class:collapsed class:open style:--room={room + 'px'} data-shelf-drop data-wzyrm-part="shelf" aria-label="Shelf"
    bind:this={root} bind:clientWidth={width} bind:clientHeight={height}>
    {#if collapsed}
      <div class="pill">
        <button type="button" class="grip" draggable={!native} aria-label="Drag All" title="Drag all files to another app"
          onpointerenter={() => warm()} onpointerleave={cancelWarm} onpointerdown={e => carry(e)} ondragstart={e => carry(e)}
          onclick={e => { if (!suppressClick || !e.detail) void collapse(false); }}>
          <Icon name="grip" size={16} />
        </button>
        <button type="button" class="unfold" aria-label="Expand shelf" title="Expand shelf" draggable={!native}
          onpointerdown={e => carry(e)} ondragstart={e => carry(e)}
          onclick={e => { if (!suppressClick || !e.detail) void collapse(false); }}>
          <span class="deck">
            {#each entries.slice(0, 3).reverse() as entry (entry.key)}
              <span><AssetThumbnail item={entry.item} attachment={firstFile(entry)} size={25} /></span>
            {/each}
          </span>
          Shelf <span class="count">{entries.length}</span>
          <Icon name="chevron-up" size={14} />
        </button>
      </div>
    {:else}
      <div class="dock" class:small>
        {#if open}
          <ShelfInspector {detached} {small} narrow={width < 560} {kinds} total={entries.length} matches={results.length}
            picked={picked.length} onClose={() => close()} onBrowse={() => track?.focusAt(0)}
            onSelectAll={selectAll} bind:layout bind:query bind:sort bind:kind />
        {:else}
          {@render handle()}
        {/if}
        {#if results.length}
          <ShelfTrack bind:this={track} entries={results} layout={open ? layout : 'strip'} selected={selection} {manual} {small}
            onSelect={select} onPreview={entry => preview = entry} onReveal={reveal} onRemove={remove}
            onRename={file => renameTarget = file}
            onMove={async (from, to) => { try { await shelf.move(from, to); } catch (err) { report(err); } }}
            onCarry={carry} onWarm={warm} onCancelWarm={cancelWarm} />
        {:else}
          <div class="empty"><span>No matching items</span><button type="button" onclick={resetFilters}>Clear filters</button></div>
        {/if}
        <div class="toolbar">
          {#if open}
            {@render handle()}
            {#if picked.length}
              <button type="button" class="remove" aria-label="Remove selected" title="Remove selected" onclick={() => remove(picked.map(row => row.key))}>
                <Icon name="minus" size={14} /><span>Remove</span>
              </button>
            {/if}
            <div class="space"></div>
            {#if direct}{@render actions(false)}<i></i>{/if}
          {:else}
            <button type="button" bind:this={browse} class="browse" title="Browse shelf" aria-label="Browse shelf"
              aria-expanded="false" onclick={() => expand()}>
              <Icon name="grid" size={15} /><span>Browse</span>
            </button>
          {/if}
          <button type="button" bind:this={send} class="primary" title="Send to a channel or thread" aria-haspopup="dialog"
            aria-label="Send to… or Save as Reference" disabled={!scope.length} onclick={() => sending = true}>
            Send <Icon name="arrow-right" size={14} />
          </button>
          <button type="button" bind:this={more} aria-label="Shelf actions" aria-expanded={menu} title="Shelf actions" onclick={() => menu = !menu}>
            <Icon name="more" size={16} />
          </button>
          {#if !open}
            <button type="button" title="Collapse shelf" aria-label="Collapse shelf" onclick={() => collapse(true)}>
              <Icon name="chevron-down" size={16} />
            </button>
          {/if}
        </div>
      </div>
    {/if}
    <MediaToolsPrompt bind:this={prompt} />
    {#if effectiveOver}<div class="drop-label"><Icon name="layers" size={16} />{dropTitle}</div>{/if}
  </section>
{:else if detached}
  <div class="vacant" class:over={effectiveOver} data-wzyrm-part="shelf" data-shelf-drop>
    <Icon name={effectiveDropKind === 'items' ? 'layers' : 'upload'} size={18} />
    <span>{effectiveOver ? dropTitle : 'Drop files here'}</span>
    {#if $shelf.lastClearedShelf.length && !effectiveOver}
      <button type="button" onclick={() => shelf.restore().catch(report)}>Restore shelf</button>
    {/if}
  </div>
{:else if effectiveDropKind}
  <div class="drop-host">
    <div class="drop-label" class:over={effectiveOver} data-empty-shelf-drop data-shelf-drop><Icon name="layers" size={16} />{dropTitle}</div>
  </div>
{/if}

{#if menu && more}
  <ShelfPopover anchor={more} menu label="Shelf actions" onClose={() => menu = false}>
    <div class="menu" use:rovingList={'button:enabled'}>
      {#if !direct}
        {@render actions(true)}
        <hr />
      {/if}
      {#if native && !detached}
        <button type="button" onclick={() => { menu = false; void openShelfWindow().catch(report); }}>
          <Icon name="pip" size={15} /> Detach shelf
        </button>
      {/if}
      {#if !detached && open}
        <button type="button" onclick={() => { menu = false; void collapse(true); }}>
          <Icon name="chevron-down" size={15} /> Collapse shelf
        </button>
      {/if}
      {#if picked.length}
        <button type="button" onclick={() => { menu = false; clearSelection(); }}><Icon name="x" size={15} /> Deselect all</button>
      {/if}
      {#if duplicates.length}
        <button type="button" title="Keep the first copy of each identical file" onclick={() => remove(duplicates)}>
          <Icon name="layers" size={15} /> Remove {duplicates.length} duplicate {duplicates.length === 1 ? 'file' : 'files'}
        </button>
      {/if}
      {#if latest}
        <button type="button" onclick={restoreLatest}>
          <Icon name="reply" size={15} /> {latest.cleared ? 'Restore cleared items' : 'Undo removal'}
        </button>
      {/if}
      <button type="button" aria-label="Clear shelf" onclick={() => remove()}>
        <Icon name="trash" size={15} /> Clear shelf
      </button>
    </div>
  </ShelfPopover>
{/if}
{#if sending && send}
  <ShelfSend anchor={send} {channels} {channelRedirects} {current} entries={scope} libraryId={shelf.libraryId} onPosted={posted} onClose={() => sending = false} />
{/if}
{#if preview}
  <AssetQuickLook item={preview.item} {currentChannels} attachment={preview.attachment ?? preview.region} refresh onClose={() => preview = undefined} />
{/if}
{#if renameTarget}
  <RenameAttachment file={renameTarget} onSave={onRenameAttachment} onClose={() => renameTarget = null} />
{/if}
{#if sharing}
  <ShareDialog targets={sharing} {status} onClose={() => sharing = undefined}
    onSent={() => onNotify('Sent to your devices')} onCopied={() => onNotify('24h link copied')} />
{/if}

<style>
  .drop-host { height: 0; position: relative; z-index: 31; }
  .vacant, .drop-label {
    display: flex;
    justify-content: center;
    align-items: center;
    gap: 7px;
    color: var(--ink-secondary);
    border: 1px dashed var(--border-subtle);
    border-radius: var(--radius-card);
  }
  .vacant { flex: 1; flex-direction: column; margin: 0 8px 6px; }
  .vacant button { color: var(--accent); }
  .drop-label {
    position: absolute;
    inset: 0;
    z-index: 1;
    background: var(--bg-elevated);
    pointer-events: none;
    font-weight: 500;
    font-size: 13px;
    border-radius: var(--radius-overlay);
  }
  .drop-host .drop-label {
    inset: auto 20px 5px;
    height: 60px;
    pointer-events: auto;
    box-shadow: var(--shadow-toolbar);
  }
  .over:is(.vacant, .drop-label), .over .drop-label {
    color: var(--accent);
    border: 2px solid var(--accent);
  }
  .open .drop-label { inset: auto 0 0; height: min(508px, var(--room)); }
  .detached .drop-label { inset: 2px 6px; height: auto; }
  .collapsed .drop-label { min-width: min(310px, 100%); margin-right: auto; max-width: fit-content; padding: 0 12px; }
  .shelf {
    --shelf-well: color-mix(in srgb, var(--ink-primary) 6%, var(--bg-elevated));
    --thumb-ground: var(--shelf-well);
    container-type: inline-size;
    flex: none;
    position: relative;
    z-index: 31;
    margin: 10px 20px 4px;
    min-width: 0;
    height: 70px;
    color: var(--ink-primary);
    font-size: 12px;
    user-select: none;
  }
  .dock, .pill {
    display: flex;
    align-items: center;
    background: var(--bg-elevated);
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-overlay);
    box-shadow: var(--shadow-toolbar);
  }
  .dock { height: 100%; padding: 0 8px 0 10px; gap: 10px; }
  .open:not(.detached) .dock {
    position: absolute;
    bottom: 0;
    inset-inline: 0;
    height: min(508px, var(--room));
    box-shadow: var(--shadow-popover);
    animation: open-shelf 130ms ease-out;
  }
  @keyframes open-shelf { from { opacity: 0; transform: translateY(6px); } }
  .open .dock { flex-direction: column; align-items: stretch; gap: 0; padding: 0; }
  .open .dock > :global(.viewport) { margin: 3px 6px; }
  .open .toolbar {
    border-top: 1px solid var(--border-hairline);
    padding: 6px 10px;
    min-height: 50px;
  }
  .shelf.detached { display: flex; flex: 1; min-height: 0; height: auto; margin: 0; }
  .detached .dock { flex: 1; min-width: 0; border: none; box-shadow: none; height: auto; }
  .small .toolbar { padding: 4px 8px; min-height: 38px; }
  .small .size { display: none; }
  .small .grip { padding: 4px 8px 4px 3px; gap: 4px; }
  .space { flex: 1; }
  .toolbar, button { display: flex; align-items: center; }
  .toolbar { gap: 2px; }
  button {
    cursor: pointer;
    color: var(--ink-secondary);
    border-radius: var(--radius-control);
    padding: 7px;
    white-space: nowrap;
    font-size: 12px;
    line-height: 16px;
    font-weight: 500;
    gap: 6px;
    justify-content: center;
    transition: background-color 90ms;
  }
  button:disabled { opacity: .6; cursor: default; }
  button:enabled:is(:hover, :focus-visible) { color: var(--ink-primary); background: var(--bg-hover); }
  .grip, .unfold { color: var(--ink-primary); cursor: grab; touch-action: none; }
  .grip { padding: 6px 10px 6px 5px; gap: 5px; background: var(--shelf-well); border-radius: var(--radius-card); }
  .grip:active, .unfold:active { cursor: grabbing; }
  .grip :global(svg) { color: var(--ink-secondary); }
  .stack-info { display: grid; gap: 2px; text-align: left; }
  .stack-title { display: flex; gap: 6px; align-items: center; font-size: 12.5px; letter-spacing: -.01em; }
  .count, .size { font: 11px/15px var(--font-mono); font-variant-numeric: tabular-nums; }
  .count { padding: 1px 4px; font-weight: 500; border-radius: 4px; background: var(--bg-selected); }
  .size { color: var(--ink-secondary); }
  i { height: 16px; width: 1px; background: var(--border-subtle); margin: 0 5px; }
  .browse { padding-inline: 8px; }
  .primary {
    padding: 7px 10px;
    margin-inline: 4px;
    background: var(--action-primary-bg);
    color: var(--action-primary-ink);
    gap: 7px;
  }
  .primary:enabled:is(:hover, :focus-visible) { background: var(--action-primary-hover); color: var(--action-primary-ink); }
  .empty { display: flex; flex: 1; align-items: center; justify-content: center; gap: 5px; color: var(--ink-secondary); }
  .empty button { color: var(--accent); }
  .collapsed { height: 40px; display: flex; align-items: center; }
  .pill { border-radius: 24px; padding: 2px 4px; }
  .pill button { border-radius: 20px; background: transparent; }
  .pill .grip { padding: 8px 3px 8px 6px; }
  .unfold { padding: 3px 7px 3px 4px; gap: 7px; }
  .deck { display: flex; align-items: center; padding: 0 2px; }
  .deck > span { border: 2px solid var(--bg-elevated); border-radius: 8px; overflow: hidden; }
  .deck > span + span { margin-left: -17px; }
  .deck > span:first-child:not(:last-child) { transform: rotate(-9deg); }
  .deck > span:last-child:not(:first-child) { transform: rotate(7deg); }
  .menu { padding: 5px; min-width: 184px; }
  .menu :global(button) { width: 100%; display: flex; justify-content: start; gap: 9px; padding: 0 10px; font-weight: 400; font-size: 13px; height: 31px; color: var(--ink-primary); }
  hr { border-top: 1px solid var(--border-hairline); margin: 5px 4px; }
  @container (max-width: 719px) {
    .browse span { display: none; }
    .dock { gap: 6px; }
    .toolbar { gap: 0; }
  }
  @container (max-width: 480px) {
    .dock { padding-inline: 5px; gap: 4px; }
    .toolbar button { padding-inline: 6px; }
    .primary { margin-inline: 2px; }
    .primary :global(svg), .remove span { display: none; }
    .grip { padding-inline: 3px 6px; gap: 2px; }
    .stack-title { gap: 4px; }
    .open .toolbar { padding-inline: 5px; }
  }
  @container (max-width: 370px) {
    .shelf:not(.open) .grip .stack-title { flex-direction: column; gap: 1px; font-size: 11px; }
    .shelf:not(.open) .size { display: none; }
    .toolbar button { padding-inline: 5px; }
  }
  @media (width < 640px) { .shelf { margin-inline: 12px; } }
</style>
