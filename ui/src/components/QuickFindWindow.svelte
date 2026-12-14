<script lang="ts">
  import { onMount } from 'svelte';
  import { fetchBootstrap, setAuthToken, setHubBaseUrl } from '../lib/api';
  import { shelfEvents, getHubConfig, hideQuickFind, listenTauriEvent, openQuickFindResult, subscribeNativeOutboundDragEvents } from '../lib/native';
  import { ShelfStore } from '../lib/shelf';
  import { getStoredLibraryId } from '../lib/offline';
  import { applyTheme, loadSavedTheme } from '../lib/theme';
  import type { Channel, StatusResponse } from '../lib/types';
  import DragPreview from './DragPreview.svelte';
  import QuickFind from './QuickFind.svelte';

  let visible = $state(false);
  let channels = $state.raw<Channel[]>([]);
  let libraryId = $state<string | null>(null);
  let status = $state.raw<StatusResponse | null>(null);

  const shelf = $derived(new ShelfStore(libraryId, shelfEvents));

  onMount(() => {
    let request: AbortController | undefined;
    function hide() {
      request?.abort();
      visible = false;
    }
    async function show() {
      request?.abort();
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
      status = null;
      visible = true;
      const boot = await fetchBootstrap(signal).catch(() => null);
      if (!boot || signal.aborted) return;
      channels = boot.channels;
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
    floating {libraryId} {shelf} {channels} {status}
    onClose={hideQuickFind}
    onSelectChannel={(slug) => openQuickFindResult({ kind: 'channel', slug })}
    onSelectItem={(item) => openQuickFindResult({ kind: 'item', id: item.id })}
  />
{/if}
<DragPreview />
