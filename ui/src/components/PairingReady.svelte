<script lang="ts">
  import { channelLabel } from '../lib/channels';
  import type { Item, PairedDevice } from '../lib/types';
  import { itemTitle } from '../lib/quickFind';
  import TransferThumbnail from './TransferThumbnail.svelte';
  import Icon from './Icon.svelte';

  let { device, firstDrop, onShow, onError }: {
    device: PairedDevice;
    firstDrop: Item | null;
    onShow: (item: Item) => void;
    onError?: (message: string) => void;
  } = $props();

  const computer = $derived(device.kind === 'desktop');
  const file = $derived(firstDrop?.attachments?.find(a => a.kind === 'image') ?? firstDrop?.attachments?.[0]);
</script>

<div data-pairing-success="true" aria-live="polite">
  <h3>
    <Icon name="check-circle" size={18} />
    {computer ? 'Your computer is connected.' : device.kind === 'web' ? 'Your device is connected.' : 'Your phone is connected.'}
  </h3>
  {#if firstDrop}
    {@const item = firstDrop}
    <div class="arrival" data-first-drop={item.id}>
      <TransferThumbnail {item} {file} size={file?.kind === 'image' ? 100 : 48} onOpen={() => onShow(item)} {onError} />
      <div class="details">
        <strong>{itemTitle(item, file)}</strong>
        <span>Saved to {channelLabel(item.channel_slug)}</span>
        <span>{file ? 'Drag this file into another app.' : 'Drag this note into another app.'}</span>
      </div>
      <button type="button" onclick={() => onShow(item)}>Show</button>
    </div>
  {:else}
    <p>{computer ? 'Try saving a file from your other computer.' : 'Try sharing a photo to wzyrm.'}</p>
    <div class="waiting">
      <Icon name={computer ? 'file' : 'image'} size={16} />
      {computer ? 'Waiting for your first file…' : 'Waiting for your first photo…'}
    </div>
  {/if}
</div>

<style>
  h3, .arrival, .waiting { display: flex; align-items: center; gap: 8px; }
  h3 { font-size: 15px; font-weight: 600; letter-spacing: -0.015em; color: var(--ink-primary); }
  p { margin-top: 6px; color: var(--ink-secondary); font-size: 13px; }
  .arrival, .waiting {
    --thumb-ground: var(--bg-canvas);
    background: var(--bg-subtle);
    border-radius: var(--radius-card);
    padding: 12px;
    margin-top: 14px;
    color: var(--ink-secondary);
    font-size: 12px;
    line-height: 1.5;
  }
  .waiting { min-height: 68px; justify-content: center; }
  .details { flex: 1; min-width: 0; }
  strong, span { display: block; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  strong { color: var(--ink-primary); font-weight: 500; font-size: 13px; }
  span:last-child { white-space: normal; margin-top: 4px; }
  button { background: var(--action-primary-bg); color: var(--action-primary-ink); padding: 7px 12px; border-radius: var(--radius-control); cursor: pointer; }
  button:hover { background: var(--action-primary-hover); }
  @media (max-width: 420px) {
    .arrival { display: grid; grid-template-columns: auto minmax(0, 1fr); }
    .arrival > :global(button:first-child) { grid-row: span 2; }
    .arrival button { justify-self: start; }
  }
</style>
