<script lang="ts">
  import type { BackupInspectResponse } from '../lib/types';
  import { count } from '../lib/backups';
  import { formatBytes, formatTimeExact } from '../lib/format';
  import Icon from './Icon.svelte';

  let { info, selected = $bindable(), unlocked, onUnlock, onRestore }: {
    info: BackupInspectResponse;
    selected: string;
    unlocked: boolean;
    onUnlock: () => void;
    onRestore: (confirmed: boolean) => void;
  } = $props();

  let confirmed = $state(false);
  const point = $derived(info.snapshots.find(p => p.filename === selected) ?? info.snapshots[0]);
  const lowSpace = $derived(info.available_bytes !== undefined && info.available_bytes < point.required_bytes);
</script>

<h3>{point.library_name || 'Library'} · {count(info.snapshots.length, 'recovery point')}</h3>
{#if info.warning}<p class="caution">{info.warning}</p>{/if}
{#if !info.encrypted}
  <p class="caution">This older backup is unencrypted. Only restore a copy you trust.</p>
{/if}
<label>
  Recovery point
  <select class="w-full mt-1" bind:value={selected} onchange={() => confirmed = false}>
    {#each info.snapshots as p (p.filename)}
      <option value={p.filename}>{formatTimeExact(p.created_at)}</option>
    {/each}
  </select>
</label>
<dl>
  <dt>Library</dt>
  <dd>{count(point.coverage.items, 'item')} · {count(point.blob_count, 'file')} · {formatBytes(point.size_bytes + point.total_bytes)}</dd>
  <dt>Linked originals</dt>
  <dd>{point.coverage.linked_included.toLocaleString()} included · {point.coverage.linked_excluded.toLocaleString()} excluded</dd>
  <dt>Space on this hub</dt>
  <dd>{formatBytes(point.required_bytes)} needed{#if info.available_bytes !== undefined}{' · '}{formatBytes(info.available_bytes)} free{/if}</dd>
</dl>
{#if point.coverage.linked_excluded}
  <p>Excluded files stay on their original drive. Their contents won’t be available here.</p>
{/if}
{#if lowSpace}
  <p role="alert">Free up more space on this hub before restoring.</p>
{/if}
{#if unlocked}
  <p>wzyrm will verify every file, save a safety copy of the current database, then reopen the restored library. Set up backups and sharing again after restoring.</p>
  {#if info.target.populated}
    <label class="choice caution">
      <input type="checkbox" bind:checked={confirmed} />
      Replace the current library ({count(info.target.item_count, 'item')}) with this backup. Changes made since this recovery point will be lost.
    </label>
  {/if}
  <div class="actions">
    <button type="button" class="primary" disabled={lowSpace || (info.target.populated && !confirmed)} onclick={() => onRestore(confirmed)}>
      <Icon name="shield" size={14} />Verify and restore
    </button>
  </div>
{:else}
  <div class="actions"><button type="button" class="primary" disabled={lowSpace} onclick={onUnlock}>Restore this backup</button></div>
{/if}
