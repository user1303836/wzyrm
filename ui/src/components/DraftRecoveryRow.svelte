<script lang="ts">
  import type { DraftRecovery, UnsentDraft } from '../lib/composerDrafts';
  import type { Channel } from '../lib/types';
  import { channelLabel } from '../lib/channels';
  import { autofocus, escape } from '../lib/focus';
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';

  let { row, recovery, active, channel, reply = false, attempted, onFocus }: {
    row: UnsentDraft;
    recovery: DraftRecovery;
    active: boolean;
    channel?: Channel;
    reply?: boolean;
    attempted: boolean;
    onFocus: (choose?: boolean) => void;
  } = $props();

  const draft = $derived(row.draft);
  const home = $derived(recovery.home);
  const restored = $derived(row.restoredParent);
  const preview = $derived($draft.body.trim().slice(0, 120));
  const label = $derived(row.from ? `Draft from ${row.from}` : row.thread ? 'Unsent reply' : 'Unsent draft');
  let confirming = $state(false);
  let discardButton = $state<HTMLButtonElement>();

  function cancel() {
    confirming = false;
    void tick().then(() => discardButton?.focus({ preventScroll: true }));
  }
</script>

<div class="row" role="group" aria-label={label}>
  <div class="summary">
    <Icon name={row.thread ? 'reply' : 'file-text'} size={15} />
    {#if active && !channel && !reply}
      <span role="status">
        {#if attempted}Choose an available channel
        {:else if restored}That thread is available again.
        {:else if row.thread}That thread is unavailable. Choose a channel to save your draft.
        {:else}That channel is unavailable. Choose a channel to save your draft.{/if}
      </span>
    {:else if active && (channel || reply) && recovery.separate}
      <span class="truncate" role="status">{channel ? `Your ${channelLabel(channel)} draft is separate.` : 'Your reply draft is separate.'}</span>
    {:else}
      <span class="label truncate" title={label}>{label}</span>
      {#if !active}
        {#if preview}<span class="preview truncate">{preview}</span>{/if}
        {#if $draft.files.length}
          <span class="files truncate">{$draft.files.length === 1 ? $draft.files[0].name : `${$draft.files.length} files`}</span>
        {/if}
      {/if}
    {/if}
  </div>
  {#if confirming}
    <div class="actions" use:escape={cancel}>
      <span>Discard draft?</span>
      <button type="button" use:autofocus onclick={cancel}>Cancel</button>
      <button type="button" class="discard" onclick={() => {
        confirming = false;
        recovery.discard(draft);
        onFocus();
      }}>Discard</button>
    </div>
  {:else}
    <div class="actions">
      {#if restored && !reply && recovery.resumeInThread}
        <button type="button" class="primary" onclick={() => recovery.resumeInThread?.(draft, restored)}>
          Resume in thread
        </button>
      {/if}
      {#if active || reply || !restored || !recovery.resumeInThread}
        <button type="button" class:primary={!active && reply} onclick={() => {
          recovery.resume(active ? undefined : draft);
          onFocus();
        }}>{active ? 'Set aside' : 'Resume'}</button>
      {/if}
      {#if home && (!active || !channel)}
        <button type="button" class="move" onclick={() => {
          if (home) recovery.move(draft, home);
          onFocus();
        }}><span class="truncate">Move to {channelLabel(home)}</span></button>
      {/if}
      {#if !active && !reply}
        <button type="button" class="choose" data-tip aria-label="Choose channel" aria-haspopup="listbox"
          onclick={() => { recovery.resume(draft); onFocus(true); }}>
          <Icon name="chevron-down" size={14} />
        </button>
      {/if}
      <button type="button" class="discard" data-tip aria-label="Discard draft"
        bind:this={discardButton} onclick={() => confirming = true}>
        <Icon name="trash" size={14} />
      </button>
    </div>
  {/if}
</div>

<style>
  .row, .summary, .actions, button { display: flex; align-items: center; }
  .row {
    gap: 8px;
    padding: 2px 4px;
    color: var(--ink-secondary);
    font-size: 12px;
    line-height: 1.4;
  }
  .row:not(:first-child) { border-top: 1px solid var(--border-hairline); }
  .summary { flex: 1; min-width: 0; gap: 8px; }
  .summary :global(svg) { flex: none; }
  .label { font-weight: 500; }
  .preview { color: var(--ink-primary); }
  .files { font-family: var(--font-mono); font-size: 11px; }
  .actions { max-width: 100%; gap: 2px; }
  .actions > span { margin-right: 4px; }
  button {
    flex: none;
    justify-content: center;
    height: 28px;
    min-width: 28px;
    padding: 0 7px;
    font-weight: 500;
    border-radius: var(--radius-control);
    cursor: pointer;
  }
  .primary { color: var(--ink-primary); }
  .move { flex-shrink: 1; max-width: 180px; color: var(--ink-primary); }
  .move:has(+ .choose) { padding-right: 0; }
  .choose { padding: 0; }
  button:hover { background: var(--bg-hover); }
  button:focus-visible { outline: 2px solid var(--accent); outline-offset: -2px; }
  .discard:hover { background: var(--status-danger-soft); color: var(--status-danger-ink); }
  @container (width < 560px) {
    .row { flex-direction: column; align-items: stretch; gap: 2px; }
    .actions { justify-content: end; }
  }
  @media (pointer: coarse), (width < 768px) {
    button { min-width: 44px; height: 44px; }
  }
</style>
