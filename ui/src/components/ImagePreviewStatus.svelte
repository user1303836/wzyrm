<script lang="ts">
  import type { PreviewMedia } from '../lib/previewMedia.svelte';
  import type { PreviewSource } from '../lib/imagePreview';
  import Icon from './Icon.svelte';

  let { media, storageAvailable = true, storageVolumeLabel, onReconnectStorage }: {
    media: PreviewMedia<PreviewSource>;
    storageAvailable?: boolean;
    storageVolumeLabel?: string;
    onReconnectStorage?: () => Promise<void> | void;
  } = $props();

  const linked = $derived(media.issue === 'source_offline' || media.file.source_offline);
  const offline = $derived(!storageAvailable || media.issue === 'storage_offline');
</script>

{#if media.loading || media.issue}
  <div class="status" class:overlay={!!media.image} class:loading={!!media.loading}
    role="status" data-lightbox-nas-offline={media.issue && offline || undefined}>
    {#if media.loading}
      {#if !media.image}<Icon name="image" size={18} />{/if}
      {media.loading === 'original' && media.file.preview_url ? 'Loading original…' : 'Loading preview…'}
    {:else}
      {#if linked}
        The linked file is offline.
      {:else if offline}
        {storageVolumeLabel || 'External storage'} is offline.
        {#if onReconnectStorage}
          <button type="button" onclick={() => void onReconnectStorage?.()}>Reconnect</button>
        {/if}
      {:else if media.issue === 'timeout'}
        The hub took too long to respond.
      {:else if media.issue === 'network'}
        Couldn’t reach the hub.
      {:else}
        This preview is unavailable.
      {/if}
      <button type="button" onclick={() => media.reload()}>Try again</button>
      {#if !linked && !offline && media.canUpgrade}
        <button type="button" onclick={() => media.upgrade()}>Load original</button>
      {/if}
    {/if}
  </div>
{/if}

<style>
  .status {
    position: absolute; max-width: calc(100% - 24px); z-index: 1;
    display: flex; flex-wrap: wrap; gap: 8px; align-items: center; justify-content: center;
    color: var(--ink-primary); background: var(--bg-elevated); border-radius: var(--radius-card);
    font-size: 12px; padding: 8px 12px;
  }
  .overlay { bottom: 12px; }
  .loading { pointer-events: none; color: var(--ink-secondary); }
  button {
    font-weight: 500; color: var(--accent); cursor: pointer;
    padding: 3px 5px; border-radius: var(--radius-control);
  }
  button:hover { background: var(--bg-hover); }
</style>
