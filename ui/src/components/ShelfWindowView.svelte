<script lang="ts">
  import { onMount } from 'svelte';
  import { fetchBootstrap, postItem, setAuthToken, setHubBaseUrl, watchChannelUpdates } from '../lib/api';
  import { channelLabel, channelIndex, mergeChannel } from '../lib/channels';
  import {
    checkNativeOutboundDragActive, closeShelfWindow, getHubConfig, isTauri, shelfEvents,
    shouldIgnoreFileDrop, subscribeNativeOutboundDragEvents
  } from '../lib/native';
  import { getStoredLibraryId } from '../lib/offline';
  import { shelfEntry, ShelfStore } from '../lib/shelf';
  import { applyTheme, loadSavedTheme } from '../lib/theme';
  import type { Channel, StatusResponse } from '../lib/types';
  import DragPreview from './DragPreview.svelte';
  import WorkspaceExport from './WorkspaceExport.svelte';
  import Icon from './Icon.svelte';
  import ShelfBar from './ShelfBar.svelte';

  let libraryId = $state<string | null>(null);
  let channels = $state.raw<Channel[]>([]);
  let status = $state.raw<StatusResponse | null>(null);
  let dragOver = $state(false);
  let pending = $state(0);
  let notice = $state('');
  let action = $state<{ label: string; run: () => void } | null>(null);
  let timer: ReturnType<typeof setTimeout>;
  const shelf = $derived(new ShelfStore(libraryId, shelfEvents));
  const destination = $derived(channels.find((ch) => ch.slug === $shelf.channel)
    ?? channels.find((ch) => ch.slug === 'general') ?? channels[0]);
  const channel = $derived(destination?.slug ?? 'general');

  function notify(message: string, opts?: { actionLabel?: string; onAction?: () => void; durationMs?: number }) {
    clearTimeout(timer);
    notice = message;
    action = opts?.actionLabel && opts.onAction ? { label: opts.actionLabel, run: opts.onAction } : null;
    timer = setTimeout(() => { notice = ''; action = null; }, opts?.durationMs ?? 4000);
  }

  function close() {
    if (pending) return notify('Files are still saving.');
    if (isTauri()) void closeShelfWindow().catch((err) => notify(String(err)));
    else window.close();
  }

  onMount(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const subscription = subscribeNativeOutboundDragEvents();
    let disconnect: (() => void) | undefined;
    async function connect() {
      const cfg = await getHubConfig();
      if (signal.aborted) return;
      if (cfg?.url) {
        setHubBaseUrl(cfg.url);
        setAuthToken(cfg.token);
      }
      applyTheme(loadSavedTheme());
      const boot = await fetchBootstrap(signal).catch(() => null);
      if (signal.aborted) return;
      channels = boot?.channels ?? [];
      status = boot?.status ?? null;
      libraryId = boot?.server_info?.library_id || status?.hub?.library_id || cfg?.library_id || getStoredLibraryId();
      if (!boot) return notify('Hub unavailable. Reconnect to save files.');
      if (libraryId) void shelf.syncChannels(channelIndex(channels)).catch(() => {});
      disconnect = watchChannelUpdates(boot.latest_seq, (update) => {
        const next = mergeChannel(channels, update);
        const index = channelIndex(next, channels);
        channels = next;
        if (index.renamed.size && libraryId) void shelf.syncChannels(index).catch(() => notify('Could not update shelf'));
      });
    }
    function storage(e: StorageEvent) {
      if (e.key === 'wzyrm_library_id' && libraryId && getStoredLibraryId() !== libraryId) close();
      if (e.key === 'wzyrm_theme') applyTheme(loadSavedTheme());
    }
    window.addEventListener('storage', storage);
    void connect();
    return () => {
      controller.abort();
      disconnect?.();
      clearTimeout(timer);
      window.removeEventListener('storage', storage);
      void subscription.then((remove) => remove());
    };
  });

  function drag(e: DragEvent) {
    e.preventDefault();
    dragOver = !shouldIgnoreFileDrop(e) && Boolean(e.dataTransfer?.types.includes('Files'));
    if (e.dataTransfer && dragOver) e.dataTransfer.dropEffect = 'copy';
  }

  async function drop(e: DragEvent) {
    e.preventDefault();
    dragOver = false;
    if (!e.dataTransfer?.files.length || shouldIgnoreFileDrop(e)) return;
    const files = Array.from(e.dataTransfer.files).map((file) => ({ file, name: file.name, type: file.type }));
    if (!libraryId || !channels.length) return notify('Connect to your library before dropping files.');
    if (getStoredLibraryId() && getStoredLibraryId() !== libraryId) return close();
    const channelId = destination.id;
    const store = shelf;
    if (await checkNativeOutboundDragActive()) return;
    pending++;
    try {
      const saved = await postItem(channelId, { files });
      const item = channelIndex(channels).item(saved);
      await store.add((item.attachments ?? []).map((att) => shelfEntry(item, att)));
      notify(`Saved to ${channelLabel(item.channel_slug)}`);
    } catch (err) { notify(err instanceof Error ? err.message : 'Could not save files'); }
    finally { pending--; }
  }
</script>

<svelte:window ondragenter={drag} ondragover={drag} ondrop={drop}
  ondragleave={(e) => { if (!e.relatedTarget) dragOver = false; }}
  onkeydown={(e) => { if (e.key === 'Escape' && !document.querySelector('dialog[open]')) close(); }} />

<div class="window" class:dragOver data-wzyrm-part="shelf-window">
  <header data-tauri-drag-region>
    <Icon name="layers" size={15} />
    <span data-tauri-drag-region>Shelf</span>
    {#if $shelf.entries.length}<WorkspaceExport entries={$shelf.entries} onNotify={notify} />{/if}
    <button aria-label="Close shelf window" title="Close shelf window" onclick={close}><Icon name="x" size={15} /></button>
  </header>
  {#if $shelf.entries.length}
    <ShelfBar {shelf} {channels} {status} connected={!!channels.length} detached onNotify={notify} />
  {:else}
    <div class="empty" data-wzyrm-part="shelf">
      <Icon name="upload" size={18} />
      <span>Drop files here</span>
      {#if $shelf.lastClearedShelf.length && !action}
        <button onclick={() => shelf.restore().catch((err) => notify(err.message))}>Restore shelf</button>
      {/if}
    </div>
  {/if}
  <footer role="status">
    <span>{pending ? 'Saving files…' : notice || channelLabel(channel)}</span>
    {#if action}<button onclick={() => { action?.run(); action = null; notice = ''; }}>{action.label}</button>{/if}
  </footer>
  {#if dragOver}<div class="drop">Save in {channelLabel(channel)}</div>{/if}
</div>
<DragPreview />

<style>
  .window { height: 100dvh; display: flex; flex-direction: column; padding: 0 10px; overflow: hidden; background: var(--bg-elevated); color: var(--ink-primary); font-size: 12px; border: 1px solid var(--border-subtle); user-select: none; }
  header, footer, .empty, button { display: flex; align-items: center; gap: 7px; }
  header { height: 34px; flex: none; font-weight: 500; cursor: move; border-bottom: 1px solid var(--border-hairline); margin-bottom: 5px; }
  header span { flex: 1; }
  header :global(svg) { pointer-events: none; }
  button { border-radius: var(--radius-control); padding: 5px; cursor: pointer; }
  button:hover { background: var(--bg-hover); }
  .empty { flex: 1; flex-direction: column; justify-content: center; color: var(--ink-secondary); }
  footer { color: var(--ink-muted); min-height: 28px; flex: none; font-size: 11px; border-top: 1px solid var(--border-hairline); }
  footer span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  footer button, .empty button { color: var(--accent); font-size: 12px; white-space: nowrap; }
  .drop { position: fixed; inset: 5px; display: grid; place-items: center; border-radius: var(--radius-overlay); background: var(--bg-canvas); border: 1px dashed var(--accent); pointer-events: none; font-size: 13px; }
</style>
