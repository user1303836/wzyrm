<script lang="ts">
  import type { Item } from '../lib/types';
  import { itemTitle } from '../lib/quickFind';
  import TransferThumbnail from './TransferThumbnail.svelte';
  import Icon from './Icon.svelte';

  let { name, firstDrop, onShow, onError }: {
    name: string;
    firstDrop: Item | null;
    onShow: (item: Item) => void;
    onError?: (message: string) => void;
  } = $props();
</script>

<div data-pairing-success="true" aria-live="polite">
  <h3><Icon name="check-circle" size={16} />{name} connected</h3>
  {#if firstDrop}
    {@const item = firstDrop}
    <div class="arrival" data-first-drop={item.id}>
      <TransferThumbnail {item} file={item.attachments?.[0]} size={48} onOpen={() => onShow(item)} {onError} />
      <div class="details">
        <strong>{itemTitle(item, item.attachments?.[0])}</strong>
        <span>Arrived in #{item.channel_slug}</span>
      </div>
      <button onclick={() => onShow(item)}>Show</button>
    </div>
  {:else}
    <p>Paired! Share any photo or link from your phone to watch it appear here ready to drag.</p>
  {/if}
</div>

<style>
  h3, .arrival { display: flex; align-items: center; gap: 8px; }
  h3 { font-size: 14px; font-weight: 550; letter-spacing: -0.015em; color: var(--ink-primary); overflow-wrap: anywhere; }
  p, .arrival { font-size: 13px; margin-top: 8px; line-height: 1.45; color: var(--ink-secondary); }
  .arrival { background: var(--bg-subtle); border-radius: var(--radius-card); padding: 10px; gap: 10px; }
  .details { flex: 1; min-width: 0; }
  strong, span { display: block; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  strong { color: var(--ink-primary); font-weight: 500; }
  button { background: var(--action-primary-bg); color: var(--action-primary-ink); padding: 7px 12px; border-radius: var(--radius-control); cursor: pointer; }
  button:hover { background: var(--action-primary-hover); }
</style>
