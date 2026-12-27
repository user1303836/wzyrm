<script lang="ts">
  import { onMount } from 'svelte';
  import { connectEventSocket, fetchBootstrap, fetchItem, HttpError, renameAttachment, setAuthToken, setHubBaseUrl } from '../lib/api';
  import { applyChannelMerge, channelIndex, channelLabel, clearSlugRedirect, mergeChannel, mergeChannelRedirects, permanentDestination } from '../lib/channels';
  import { isCompositionKey, isEditing } from '../lib/hotkeys';
  import { closeShelfWindow, getHubConfig, isTauri, shelfEvents, subscribeNativeOutboundDragEvents } from '../lib/native';
  import { getStoredLibraryId } from '../lib/offline';
  import { provideMediaTools } from '../lib/mediaTools.svelte';
  import { hasShelfSource, shelfSources, ShelfStore } from '../lib/shelf';
  import { isUndoShortcut } from '../lib/undo';
  import type { Channel, ChannelMergedEvent, ChannelRedirects, StatusResponse } from '../lib/types';
  import DragPreview from './DragPreview.svelte';
  import ContextMenu from './ContextMenu.svelte';
  import Icon from './Icon.svelte';
  import ShelfBar from './ShelfBar.svelte';

  let libraryId = $state<string | null>(null);
  let channels = $state.raw<Channel[]>([]);
  let channelRedirects = $state.raw<ChannelRedirects | undefined>(undefined);
  let status = $state.raw<StatusResponse | null>(null);
  provideMediaTools(() => status, next => status = next);
  let bar = $state<ReturnType<typeof ShelfBar>>();
  let pending = $state(0);
  let invalidated = $state(false);
  let connected = $state(false);
  let notice = $state('');
  let action = $state<{ label: string; run: () => void } | null>(null);
  let timer: ReturnType<typeof setTimeout>;
  const shelf = $derived(new ShelfStore(libraryId, shelfEvents));
  const destination = $derived(channelIndex(channels, [], channelRedirects).resolve($shelf.channelId, $shelf.channel)
    ?? (!$shelf.channelId ? permanentDestination(channels) : undefined));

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

  $effect(() => {
    if (invalidated && !pending) close();
  });

  async function saveFilename(id: string, name: string) {
    const store = shelf;
    const updated = await renameAttachment(id, name);
    if (store === shelf) await store.reconcile(updated.id, updated).catch(() => notify('Could not update shelf'));
  }

  function keydown(e: KeyboardEvent) {
    if (e.defaultPrevented || isCompositionKey(e) || document.querySelector('dialog[open], [data-wzyrm-context-menu]')) return;
    if (e.key === 'Escape') return close();
    const latest = $shelf.history.at(-1);
    if (latest && isUndoShortcut(e, isEditing(e))) {
      e.preventDefault();
      void shelf.restore(latest.id).then(() => notify('Restored to shelf')).catch(err => notify(err.message));
    }
  }

  onMount(() => {
    const controller = new AbortController();
    const { signal } = controller;
    const subscription = subscribeNativeOutboundDragEvents();
    let disconnect: (() => void) | undefined;
    let reload: ReturnType<typeof setTimeout>;
    let version = 0;

    function changedHub() {
      controller.abort();
      disconnect?.();
      clearTimeout(reload);
      libraryId = null;
      channels = [];
      channelRedirects = undefined;
      invalidated = true;
    }

    async function updateChannels() {
      const attempt = ++version;
      const boot = await fetchBootstrap(signal).catch(() => null);
      if (signal.aborted || !boot || attempt !== version) return;
      if ((boot.server_info?.library_id || boot.status?.hub?.library_id) !== libraryId) return changedHub();
      const nextRedirects = boot.channel_redirects ?? channelRedirects;
      const index = channelIndex(boot.channels, channels, nextRedirects);
      channelRedirects = nextRedirects;
      channels = boot.channels;
      status = boot.status ?? null;
      await shelf.syncChannels(index).catch(() => notify('Could not update shelf'));
    }

    async function refresh(id: string, deleted: boolean) {
      if (!hasShelfSource($shelf, id)) return;
      const store = shelf;
      try {
        const item = deleted ? undefined : await fetchItem(id, signal);
        if (signal.aborted) return;
        if (item) store.queueSource(item, () => notify('Could not update shelf'));
        else await store.reconcile(id);
      } catch (err) {
        if (err instanceof HttpError && err.status === 404) await store.reconcile(id);
      }
    }

    async function connect() {
      const cfg = await getHubConfig();
      if (signal.aborted) return;
      if (cfg?.url) {
        setHubBaseUrl(cfg.url);
        setAuthToken(cfg.token);
      }
      const boot = await fetchBootstrap(signal).catch(() => null);
      if (signal.aborted) return;
      channels = boot?.channels ?? [];
      channelRedirects = boot?.channel_redirects;
      status = boot?.status ?? null;
      libraryId = boot?.server_info?.library_id || status?.hub?.library_id || cfg?.library_id || getStoredLibraryId();
      if (!boot) return notify('Hub unavailable. Reconnect to save files.');
      if (libraryId) void shelf.syncChannels(channelIndex(channels, [], channelRedirects)).catch(() => notify('Could not update shelf'));
      let since = boot.latest_seq;
      disconnect = connectEventSocket({
        getSinceSeq: () => since,
        onStatusChange: value => connected = value,
        onEvent: ev => {
          if (signal.aborted) return;
          since = Math.max(since, ev.seq || 0);
          if (ev.type === 'status.updated' && ev.payload?.hub) status = ev.payload;
          if (ev.type === 'channel.merged' && ev.payload?.target_channel?.id) {
            const merged = ev.payload as ChannelMergedEvent;
            const nextRedirects = mergeChannelRedirects(channelRedirects, merged);
            const nextChannels = applyChannelMerge(channels, merged);
            const index = channelIndex(nextChannels, channels, nextRedirects);
            channelRedirects = nextRedirects;
            channels = nextChannels;
            void shelf.syncChannels(index).catch(() => notify('Could not update shelf'));
          } else if (ev.type === 'channel.updated' && ev.payload?.id && ev.payload?.slug) {
            channelRedirects = clearSlugRedirect(channelRedirects, ev.payload.slug);
            const nextChannels = mergeChannel(channels, ev.payload);
            const index = channelIndex(nextChannels, channels, channelRedirects);
            channels = nextChannels;
            void shelf.syncChannels(index).catch(() => notify('Could not update shelf'));
          } else if (ev.type === 'channel.created' && ev.payload?.slug) {
            channelRedirects = clearSlugRedirect(channelRedirects, ev.payload.slug);
          } else if ((ev.type === 'channel.deleted' && ev.channel_id) || (ev.type === 'thread.deleted' && ev.thread_id)) {
            if (ev.type === 'channel.deleted' && ev.channel_id) {
              channels = channels.filter((ch) => ch.id !== ev.channel_id);
            }
            const removed = shelfSources($shelf).filter(({ item }) => ev.type === 'channel.deleted'
              ? item.channel_id === ev.channel_id : item.thread_id === ev.thread_id);
            if (removed.length) void shelf.reconcileMany(new Map(removed.map(({ item }) => [item.id, undefined])))
              .catch(() => notify('Could not update shelf'));
          }
          if (/^(channels?|thread)\./.test(ev.type)) {
            clearTimeout(reload);
            reload = setTimeout(updateChannels, 80);
          }
          if (ev.item_id && /^(item|attachment)\./.test(ev.type) && ev.type !== 'item.created') {
            void refresh(ev.item_id, ev.type === 'item.deleted').catch(() => notify('Could not update shelf'));
          }
        }
      });
    }

    window.addEventListener('storage', e => {
      if (e.key === 'wzyrm_library_id' && libraryId && getStoredLibraryId() !== libraryId) changedHub();
    }, { signal });
    void connect().catch(err => notify(err.message));
    return () => {
      controller.abort();
      disconnect?.();
      clearTimeout(timer);
      clearTimeout(reload);
      void subscription.then(remove => remove());
    };
  });
</script>

<svelte:window onkeydown={keydown} />

<div class="window" data-wzyrm-part="shelf-window">
  {#if !$shelf.entries.length}
    <header data-tauri-drag-region>
      <Icon name="layers" size={15} />
      <span data-tauri-drag-region>Shelf</span>
      <button aria-label="Close shelf window" title="Close shelf window" onclick={close}><Icon name="x" size={15} /></button>
    </header>
  {/if}
  {#key libraryId}
    <ShelfBar bind:this={bar} {shelf} {channels} {channelRedirects} {status} {connected} detached onNotify={notify}
      onRenameAttachment={saveFilename} onClose={close} bind:pending />
  {/key}
  <footer role="status" data-tauri-drag-region>
    <span data-tauri-drag-region>{pending ? 'Saving files…' : notice ||
      (destination ? `Drop files to save in ${channelLabel(destination)}` : 'Choose a channel in the main window.')}</span>
    {#if action}
      <button onclick={() => { action?.run(); action = null; notice = ''; }}>{action.label}</button>
    {:else if $shelf.entries.length}
      <button aria-label="Clear shelf" onclick={() => bar?.remove()}>Clear</button>
    {/if}
  </footer>
</div>
<DragPreview />
<ContextMenu />

<style>
  .window { height: 100dvh; display: flex; flex-direction: column; overflow: hidden; background: var(--bg-elevated); color: var(--ink-primary); font-size: 12px; border: 1px solid var(--border-subtle); user-select: none; }
  header, footer, button { display: flex; align-items: center; gap: 7px; }
  header { height: 38px; flex: none; font-weight: 500; cursor: move; padding: 0 7px 0 12px; }
  header span, footer span { flex: 1; }
  header :global(svg) { pointer-events: none; }
  button { border-radius: var(--radius-control); padding: 4px 6px; cursor: pointer; }
  button:hover { background: var(--bg-hover); }
  footer { color: var(--ink-muted); height: 28px; padding: 0 6px 0 12px; flex: none; font-size: 11px; border-top: 1px solid var(--border-hairline); cursor: move; }
  footer span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  footer button { color: var(--ink-secondary); font-weight: 500; white-space: nowrap; }
</style>
