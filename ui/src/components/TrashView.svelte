<script lang="ts">
  import { tick } from 'svelte';
  import { autofocus, nextFocusAfterRemoval, showDialog } from '../lib/focus';
  import { preventRepeatedEnter } from '../lib/hotkeys';
  import { channelLabel } from '../lib/channels';
  import { preserveSuffix } from '../lib/filename';
  import { formatTimeExact } from '../lib/format';
  import type { TrashEntry } from '../lib/types';
  import Icon from './Icon.svelte';

  let { entries, version, error, onRestore, onPurge, onRefresh, onClose }: {
    entries: TrashEntry[] | null;
    version: string;
    error: string;
    onRestore: (entry: TrashEntry) => Promise<void>;
    onPurge: (version: string, entry?: TrashEntry) => Promise<void>;
    onRefresh: () => void;
    onClose: () => void;
  } = $props();

  let confirm = $state.raw<{ version: string; entry?: TrashEntry; trigger: HTMLButtonElement } | null>(null);
  let busy = $state(false);
  let notice = $state('');
  const date = new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric', year: 'numeric', hour: 'numeric', minute: '2-digit' });

  function label(entry: TrashEntry) {
    if (entry.file_count === 1 && entry.filename) return entry.filename;
    return entry.body?.trim() || entry.filename || 'Untitled post';
  }

  let dialogEl: HTMLDialogElement;
  let closeButton: HTMLButtonElement;
  let emptyButton = $state<HTMLButtonElement>();
  let previousEntries: TrashEntry[] = [];
  let focusedEntryId: string | null = null;

  function focusTrashTarget(before: readonly TrashEntry[], after: readonly TrashEntry[], removedId?: string | null) {
    if (!dialogEl?.isConnected || busy || confirm) return;
    const targetId = removedId
      ? nextFocusAfterRemoval(before, after, removedId, item => item.id, item => !item.parent_deleted)
      : null;
    const target = (targetId
      ? Array.from(dialogEl.querySelectorAll<HTMLButtonElement>('button.restore:not(:disabled)'))
          .find(button => button.dataset.trashId === targetId)
      : !removedId && after.length && emptyButton?.isConnected && !emptyButton.disabled
        ? emptyButton
        : undefined) ?? closeButton;
    if (target?.isConnected && !target.disabled) {
      target.focus({ preventScroll: true });
      target.scrollIntoView({ block: 'nearest', inline: 'nearest' });
    }
  }

  function cancelConfirmation() {
    if (!confirm || busy) return;
    const { trigger, entry } = confirm;
    confirm = null;
    void tick().then(() => {
      if (confirm || busy) return;
      const target = entry ? trigger : emptyButton;
      (target?.isConnected ? target : closeButton)?.focus({ preventScroll: true });
    });
  }

  function ask(trigger: HTMLButtonElement, entry?: TrashEntry) {
    if (!version) {
      notice = 'Update your hub to delete items permanently.';
      return;
    }
    notice = '';
    confirm = { trigger, version: entry?.deleted_at ?? version, entry };
  }

  $effect(() => {
    if (!confirm || busy) return;
    const target = confirm.entry;
    if (!target ? confirm.version !== version || !entries?.length : !entries?.some(entry =>
      entry.kind === target.kind && entry.id === target.id && entry.deleted_at === target.deleted_at
    )) {
      cancelConfirmation();
      notice = 'Trash changed. Review it before deleting again.';
    }
  });

  $effect(() => {
    const current = entries ?? [];
    const before = previousEntries;
    previousEntries = current;
    if (busy || confirm || !focusedEntryId) return;
    if (before.some(item => item.id === focusedEntryId) && !current.some(item => item.id === focusedEntryId)) {
      const removed = focusedEntryId;
      void tick().then(() => {
        if (document.activeElement === document.body) focusTrashTarget(before, entries ?? [], removed);
      });
    }
  });

  async function act(operation: () => Promise<void>, entry?: TrashEntry) {
    if (busy) return;
    const before = entries ?? [];
    busy = true;
    notice = '';
    try {
      await operation();
    } catch (err) {
      notice = err instanceof Error ? err.message : 'Could not update Recently Deleted.';
    } finally {
      busy = false;
      confirm = null;
    }
    await tick();
    focusTrashTarget(before, entries ?? [], entry?.id ?? null);
  }
</script>

<dialog bind:this={dialogEl} use:showDialog={() => { if (!busy && !confirm) onClose(); }} data-wzyrm-part="trash" aria-label="Recently Deleted"
  oncancel={(event) => {
    if (busy || confirm) { event.preventDefault(); cancelConfirmation(); }
    else onClose();
  }}>
  <div class="contents">
    <header data-tauri-drag-region onfocusin={() => { focusedEntryId = null; }}>
      <Icon name="trash" size={16} />
      <h2>Recently Deleted</h2>
      {#if entries?.length}<span class="font-mono-meta">{entries.length}</span>{/if}
      <button bind:this={closeButton} class="close" aria-label="Close Recently Deleted" disabled={busy} onclick={onClose}><Icon name="x" size={15} /></button>
    </header>
    {#if error || notice}
      <p role="alert">{error || notice} <button disabled={busy} onclick={() => { notice = ''; onRefresh(); }}>Refresh</button></p>
    {/if}
    {#if !entries}
      {#if !error}<p>Loading…</p>{/if}
    {:else if !entries.length}
      <p class="empty">Trash is empty</p>
    {:else}
      <ul>
        {#each entries as entry (entry.id)}
          {@const title = label(entry)}
          <li onfocusin={() => { focusedEntryId = entry.id; }}>
            <Icon name={entry.kind === 'attachment' ? 'file' : 'file-text'} size={16} />
            <div class="detail">
              <strong title={title} use:preserveSuffix={title === entry.filename ? title : ''}>{title}</strong>
              {#if entry.body?.trim() && title !== entry.body.trim()}
                <span class="caption" title={entry.body}>{entry.body}</span>
              {/if}
              <div class="meta">
                <span>{channelLabel(entry.channel_slug)}</span>
                <span>{entry.kind === 'attachment' ? 'File' : entry.file_count ? `Post with ${entry.file_count} ${entry.file_count === 1 ? 'file' : 'files'}` : 'Post'}</span>
                <time datetime={entry.deleted_at} title={formatTimeExact(entry.deleted_at)}>{date.format(new Date(entry.deleted_at))}</time>
              </div>
            </div>
            <button class="restore" data-trash-id={entry.id} disabled={busy || !!confirm || entry.parent_deleted}
              onclick={() => act(() => onRestore(entry), entry)}>{entry.parent_deleted ? 'Restore post first' : 'Restore'}</button>
            <button class="danger" disabled={busy || !!confirm} title="Delete permanently"
              aria-label="Delete permanently" onclick={e => ask(e.currentTarget, entry)}><Icon name="trash" size={14} /></button>
          </li>
        {/each}
      </ul>
      <footer onfocusin={() => { focusedEntryId = null; }}>
        {#if confirm}
          {@const choice = confirm}
          <span>{choice.entry ? `Permanently delete “${label(choice.entry)}”?` : 'Permanently delete everything in Trash?'}</span>
          <button use:autofocus disabled={busy} onclick={cancelConfirmation}>Cancel</button>
          <button class="danger" disabled={busy} onkeydown={preventRepeatedEnter}
            onclick={() => act(() => onPurge(choice.version, choice.entry), choice.entry)}>Delete permanently</button>
        {:else}
          <button bind:this={emptyButton} class="danger" disabled={busy} onclick={e => ask(e.currentTarget)}>Empty Trash</button>
        {/if}
      </footer>
    {/if}
  </div>
</dialog>

<style>
  dialog { margin: auto; background: var(--bg-elevated); color: var(--ink-primary); border: 1px solid var(--border-subtle); border-radius: var(--radius-overlay); box-shadow: var(--shadow-popover); }
  dialog::backdrop { background: var(--bg-overlay); }
  .contents { display: flex; flex-direction: column; width: min(660px, 92vw); max-width: 100%; max-height: 78dvh; font-size: 13px; }
  header, footer, li, .meta { display: flex; align-items: center; gap: 10px; }
  header, footer { padding: 11px 16px; }
  header { border-bottom: 1px solid var(--border-hairline); }
  h2 { font-size: 15px; letter-spacing: -.015em; font-weight: 600; }
  header > span, .meta, li, p { color: var(--ink-muted); }
  .close { margin-left: auto; }
  ul { overflow-y: auto; }
  li { padding: 13px 16px; }
  li + li { border-top: 1px solid var(--border-hairline); }
  .detail { min-width: 0; flex: 1; }
  strong, .caption { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  strong { color: var(--ink-primary); font-weight: 500; }
  .meta { margin-top: 3px; gap: 3px 12px; flex-wrap: wrap; align-items: baseline; font-size: 11.5px; }
  .meta span { overflow-wrap: anywhere; }
  time { font: 11px/1.5 var(--font-mono); font-variant-numeric: tabular-nums; }
  p { padding: 20px; }
  .empty { padding: 48px; text-align: center; }
  button { display: inline-flex; align-items: center; justify-content: center; flex-shrink: 0; color: var(--ink-secondary); cursor: pointer; padding: 6px 8px; font-size: 12px; border-radius: var(--radius-control); }
  button:hover { background: var(--bg-hover); color: var(--ink-primary); }
  .restore { background: var(--bg-subtle); color: var(--ink-primary); }
  button:disabled { cursor: default; color: var(--ink-muted); }
  .danger:hover, footer .danger { color: var(--status-danger-ink); }
  footer { justify-content: flex-end; border-top: 1px solid var(--border-subtle); gap: 6px; }
  footer span { margin-right: auto; min-width: 0; overflow-wrap: anywhere; max-height: 25dvh; overflow-y: auto; }
  @media (max-width: 560px) {
    li { flex-wrap: wrap; gap: 6px; }
    .detail { flex-basis: calc(100% - 24px); }
    .restore { margin-left: 22px; }
    footer { flex-wrap: wrap; }
    footer span { flex-basis: 100%; }
  }
</style>
