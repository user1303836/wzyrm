<script lang="ts">
  import { channelLabel } from '../lib/channels';
  import { escape, focusPanel, overlayDrag } from '../lib/focus';
  import { formatBytes, formatRelativeDate, formatTimeExact } from '../lib/format';
  import type { Channel, QueuedDrop } from '../lib/types';
  import Icon from './Icon.svelte';

  let { drops, channels, busy, onClose, onSetup, onRetryAll, onRetry, onDiscard, onRestore, onDestination }: {
    drops: QueuedDrop[];
    channels: Channel[];
    busy: boolean;
    onClose: () => void;
    onSetup: () => void;
    onRetryAll: () => void;
    onRetry: (id: string) => void;
    onDiscard: (id: string) => void;
    onRestore: (id: string) => void;
    onDestination: (id: string, channelId: string) => void;
  } = $props();
</script>

<button type="button" use:overlayDrag class="fixed inset-0 z-30 cursor-default" aria-label="Close transfers" onclick={onClose}></button>
<div data-outbox-popover="true" role="dialog" aria-label="Transfers" tabindex="-1" use:focusPanel use:escape={onClose}
  class="panel fixed bottom-[34px] left-3 z-40 rounded-xl border border-[var(--border-subtle)] bg-[var(--bg-elevated)] overflow-hidden text-xs">
  <header data-tauri-drag-region class="flex items-center gap-2 px-3 py-2 border-b border-[var(--border-hairline)]">
    <h2 class="font-medium text-[13px] tracking-tight flex-1">Transfers</h2>
    {#if drops.some(d => d.state === 'auth_required')}
      <button type="button" onclick={() => { onClose(); onSetup(); }}>Hub setup</button>
    {/if}
    {#if drops.length > 1}
      <button type="button" disabled={busy} data-outbox-retry-all="true" onclick={onRetryAll}>{busy ? 'Retrying…' : 'Retry all'}</button>
    {/if}
    <button type="button" class="close" onclick={onClose} aria-label="Close transfers"><Icon name="x" size={14} /></button>
  </header>
  <div class="overflow-y-auto divide-y divide-[var(--border-hairline)]">
    {#each drops as drop (drop.id)}
      {@const fileNames = drop.files.map(f => f.name).join(', ')}
      <section data-outbox-item={drop.id} class="px-3 py-3 space-y-2">
        <div class="flex items-center gap-2 justify-between">
          <select aria-label="Change destination" title="Change destination" disabled={busy || !!drop.sentItemId}
            value={drop.channelId} onchange={e => onDestination(drop.id, e.currentTarget.value)}>
            {#if !channels.some(c => c.id === drop.channelId)}
              <option value={drop.channelId} disabled>{channelLabel(drop.channelSlug)} (unavailable)</option>
            {/if}
            {#each channels as channel (channel.id)}
              <option value={channel.id}>{channelLabel(channel.slug)}</option>
            {/each}
          </select>
          <time class="font-mono-meta text-[10.5px] text-[var(--ink-muted)]" datetime={drop.createdAt} title={formatTimeExact(drop.createdAt)}>{formatRelativeDate(drop.createdAt)}</time>
        </div>
        {#if drop.body}<p class="line-clamp-2 break-words leading-relaxed">{drop.body}</p>{/if}
        {#if fileNames}
          <p class="flex items-center gap-1.5 text-[var(--ink-secondary)]">
            <Icon name="file-text" size={14} /><span class="truncate" title={fileNames}>{fileNames}</span>
            <span class="ms-auto text-end shrink-0 font-mono-meta text-[10.5px]">{formatBytes(drop.files.reduce((sum, f) => sum + f.size, 0))}</span>
          </p>
        {/if}
        <p class="reason" class:failed={drop.state !== 'queued'}>{drop.lastError || 'Waiting for a connection.'}</p>
        {#if drop.memoryOnly}<p class="reason">{drop.memoryOnly} Keep this window open until saved.</p>{/if}
        <div class="flex items-center flex-wrap gap-1 pt-0.5">
          <button type="button" class="discard" data-outbox-discard={drop.id} disabled={busy} onclick={() => onDiscard(drop.id)}>Discard</button>
          <span class="flex-1"></span>
          {#if !drop.sentItemId}
            <button type="button" data-outbox-restore={drop.id} disabled={busy} onclick={() => onRestore(drop.id)}>Restore to composer</button>
          {/if}
          <button type="button" class="retry" data-outbox-retry={drop.id} disabled={busy} onclick={() => onRetry(drop.id)}>{busy ? 'Retrying…' : 'Retry'}</button>
        </div>
      </section>
    {/each}
  </div>
</div>

<style>
  .panel {
    width: min(372px, calc(100vw - 24px));
    max-height: min(460px, calc(100dvh - 58px));
    border-top-color: var(--wzyrm-popover-top-edge, var(--popover-top-edge));
    box-shadow: var(--shadow-popover);
    color: var(--ink-primary);
    display: flex;
    flex-direction: column;
  }
  .panel button, select {
    border-radius: 6px;
    padding: 5px 8px;
    font-size: 11.5px;
    font-weight: 500;
    cursor: pointer;
  }
  select {
    min-width: 0;
    max-width: 68%;
    border: 1px solid var(--border-subtle);
    background-color: var(--bg-canvas);
    text-overflow: ellipsis;
    padding: 3px 5px;
  }
  time { flex: none; text-align: end; }
  .panel button:hover { background: var(--bg-hover); }
  .panel button:disabled, select:disabled { opacity: 0.6; cursor: default; }
  .panel .close { padding: 5px; }
  .panel .discard { color: var(--ink-muted); margin-left: -6px; }
  .panel .discard:hover { color: var(--status-danger-ink); }
  .panel .retry { background: var(--action-primary-bg); color: var(--action-primary-ink); padding-inline: 12px; }
  .panel .retry:hover { background: var(--action-primary-hover); }
  .reason { color: var(--status-warn-ink); font-size: 11.5px; overflow-wrap: anywhere; }
  .reason.failed { color: var(--status-danger-ink); }
</style>
