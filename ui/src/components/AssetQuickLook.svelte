<script lang="ts">
  import { preserveSuffix } from '../lib/filename';
  import { showDialog } from '../lib/focus';
  import { onMount, untrack } from 'svelte';
  import { fetchItem } from '../lib/api';
  import { savedRegionFile } from '../lib/pieces';
  import { itemTitle } from '../lib/quickFind';
  import { rememberOpened } from '../lib/exploreMemory';
  import { pauseActiveMedia } from '../lib/mediaPlayback';
  import { getStoredLibraryId } from '../lib/offline';
  import type { Attachment, Item } from '../lib/types';
  import type { ChannelIndex } from '../lib/channels';
  import AssetPreview from './AssetPreview.svelte';
  import Icon from './Icon.svelte';

  let { item, attachment, currentChannels, refresh = false, onClose }: {
    item: Item;
    currentChannels: ChannelIndex;
    attachment?: Attachment;
    refresh?: boolean;
    onClose: () => void;
  } = $props();

  let current = $state.raw<Item | null>(null);
  let selected = $state(untrack(() => attachment?.id || item.attachments?.[0]?.id));
  let error = $state('');
  const source = $derived(currentChannels.item(current ?? item));
  const region = $derived(attachment?.id === 'region-' + item.id);
  const file = $derived.by(() => {
    if (!region) return source.attachments?.find((att) => att.id === selected) ?? attachment;
    const clip = current ? savedRegionFile(current) : attachment;
    if (clip) return { ...clip, duration_ms: Number(source.metadata?.end_ms) - Number(source.metadata?.start_ms) };
  });
  const title = $derived(itemTitle(source, region ? undefined : file));

  onMount(() => {
    if (file?.kind === 'video') pauseActiveMedia();
    rememberOpened(getStoredLibraryId(), item.id, selected);
    const controller = new AbortController();
    if (refresh) {
      void fetchItem(item.id, controller.signal).then((fresh) => {
        if (controller.signal.aborted) return;
        if (attachment && (region ? !savedRegionFile(fresh) : !fresh.attachments?.some((att) => att.id === attachment?.id))) {
          error = 'This file is no longer available.';
        } else current = fresh;
      }).catch(() => {
        if (!controller.signal.aborted) error = 'Showing the saved preview.';
      });
    }
    return () => {
      controller.abort();
    };
  });
</script>

<dialog use:showDialog={onClose} aria-label="Quick preview" oncancel={onClose}>
  <div class="look">
    <header data-tauri-drag-region>
      <span use:preserveSuffix={title === file?.filename ? title : ''}>{title}</span>
      <button type="button" aria-label="Close preview" title="Close preview" onclick={onClose}><Icon name="x" /></button>
    </header>
    {#if error}<div role="status">{error}</div>{/if}
    <AssetPreview item={source} attachment={file} onError={(msg) => error = msg}
      onSelect={attachment ? undefined : (att) => { selected = att.id; rememberOpened(getStoredLibraryId(), source.id, att.id); }} />
  </div>
</dialog>

<style>
  dialog { margin: auto; background: var(--bg-elevated); color: var(--ink-primary); border: 1px solid var(--border-subtle); border-radius: var(--radius-overlay); box-shadow: var(--shadow-popover); max-width: 96vw; max-height: 96vh; }
  dialog::backdrop { background: var(--bg-overlay); }
  .look { display: flex; flex-direction: column; width: min(680px, 94vw); height: min(620px, 90vh); font-size: 13px; }
  header { display: flex; align-items: center; gap: 10px; padding: 6px 10px 6px 16px; border-bottom: 1px solid var(--border-hairline); font-weight: 500; }
  span { flex: 1; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  button { display: grid; place-items: center; width: 26px; height: 26px; border-radius: var(--radius-control); cursor: pointer; }
  button:hover { background: var(--bg-hover); }
  [role="status"] { padding: 6px 16px; color: var(--ink-muted); font-size: 12px; }
  @media (max-height: 300px) {
    .look :global(.stage) { flex-basis: 85px; }
    .look :global(.asset-preview) { padding: 6px; }
  }
</style>
