<script lang="ts">
  import { onMount } from 'svelte';
  import { connectEventSocket, fetchBootstrap, setAuthToken, setHubBaseUrl } from '../lib/api';
  import { displayChannels, mergeChannel } from '../lib/channels';
  import { shelfEvents, getHubConfig, hideQuickFind, listenTauriEvent, openQuickFindResult, subscribeNativeOutboundDragEvents } from '../lib/native';
  import { ShelfStore } from '../lib/shelf';
  import { getStoredLibraryId } from '../lib/offline';
  import { applyTheme, loadSavedTheme } from '../lib/theme';
  import type { Channel, StatusResponse, Tag } from '../lib/types';
  import DragPreview from './DragPreview.svelte';
  import QuickFind from './QuickFind.svelte';

  let visible = $state(false);
  let recentRevision = $state(0);
  let channels = $state.raw<Channel[]>([]);
  let tags = $state.raw<Tag[]>([]);
  let libraryId = $state<string | null>(null);
  let status = $state.raw<StatusResponse | null>(null);

  const shelf = $derived(new ShelfStore(libraryId, shelfEvents));

  onMount(() => {
    let request: AbortController | undefined;
    let disconnect: (() => void) | undefined;
    function hide() {
      request?.abort();
      disconnect?.();
      visible = false;
    }
    async function show() {
      hide();
      request = new AbortController();
      const { signal } = request;
      const cfg = await getHubConfig();
      if (signal.aborted) return;
      if (cfg?.url) {
        setHubBaseUrl(cfg.url);
        setAuthToken(cfg.token);
      }
      applyTheme(loadSavedTheme());
      libraryId = cfg?.library_id || getStoredLibraryId();
      channels = [];
      tags = [];
      status = null;
      visible = true;
      const boot = await fetchBootstrap(signal).catch(() => null);
      if (!boot || signal.aborted) return;
      let seq = boot.latest_seq;
      disconnect = connectEventSocket({
        getSinceSeq: () => seq,
        onEvent: (ev) => {
          seq = Math.max(seq, ev.seq || 0);
          if (ev.type === 'channel.updated' && ev.payload?.id) channels = mergeChannel(channels, ev.payload);
          if (ev.type === 'channel.deleted') channels = channels.filter(ch => ch.id !== ev.channel_id);
          if (ev.type === 'channel.deleted' || ev.type === 'thread.deleted' ||
            (ev.item_id && (ev.type.startsWith('item.') || ev.type.startsWith('attachment.')))) recentRevision++;
        },
        onStatusChange: (connected) => { if (connected) recentRevision++; }
      });
      channels = boot.channels;
      tags = boot.tags;
      status = boot.status ?? null;
      libraryId = boot.server_info?.library_id ?? boot.status?.hub?.library_id ?? libraryId;
    }
    const listeners = [
      listenTauriEvent('wzyrm://quick-find-shown', show),
      listenTauriEvent('wzyrm://quick-find-hidden', hide),
      subscribeNativeOutboundDragEvents()
    ];
    void show();
    return () => {
      hide();
      for (const listener of listeners) void listener.then((remove) => remove());
    };
  });
</script>

{#if visible}
  <QuickFind
    floating {recentRevision} {libraryId} {shelf} channels={displayChannels(channels)} {tags} {status}
    onClose={hideQuickFind}
    onSelectChannel={(slug) => openQuickFindResult({ kind: 'channel', slug })}
    onSelectItem={(item) => openQuickFindResult({ kind: 'item', id: item.id }, item.match_context)}
  />
{/if}
<DragPreview />
