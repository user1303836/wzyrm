<script module lang="ts">
  export type RenameDraft = { initial: string; name: string; pending: boolean; error: string };
</script>

<script lang="ts">
  import { onDestroy, tick, untrack } from 'svelte';
  import { HttpError } from '../lib/api';
  import { filenameEditKey, filenameError, filenameStemRange, preserveSuffix } from '../lib/filename';
  import { showDialog } from '../lib/focus';
  import type { Attachment } from '../lib/types';
  import Icon from './Icon.svelte';

  let { file, inline = false, onSave, onClose, drafts, onBackgroundError }: {
    file: Attachment;
    inline?: boolean;
    drafts?: Map<string, RenameDraft>;
    onBackgroundError?: (message: string) => void;
    onSave: (id: string, name: string, itemId: string) => Promise<void>;
    onClose?: () => void;
  } = $props();

  let editing = $state(!untrack(() => inline));
  const id = untrack(() => file.id);
  const cache = untrack(() => drafts);
  const draft = $state<RenameDraft>(untrack(() => cache?.get(id) ??
    { initial: file.filename, name: file.filename, pending: false, error: '' }));
  let pencil = $state<HTMLButtonElement>();
  let input: HTMLInputElement;
  const errorId = $props.id();

  onDestroy(() => {
    if (!draft.pending && !draft.error && draft.name === draft.initial) cache?.delete(id);
  });

  function start() {
    if (!cache?.has(id)) draft.name = draft.initial = file.filename;
    cache?.set(id, draft);
    editing = true;
  }

  function selectStem(node: HTMLInputElement) {
    queueMicrotask(() => {
      if (!node.isConnected || !editing) return;
      node.focus({ preventScroll: true });
      node.setSelectionRange(...filenameStemRange(node.value));
    });
  }

  function close() {
    if (draft.pending) return;
    if (!inline) return onClose?.();
    cache?.delete(id);
    draft.error = '';
    editing = false;
    void tick().then(() => pencil?.focus({ preventScroll: true }));
  }

  async function save() {
    if (draft.pending) return;
    const name = draft.name.trim();
    if (name === draft.initial || name === file.filename) return close();
    draft.error = filenameError(draft.name);
    if (draft.error) return input.focus();

    draft.pending = true;
    const notify = onBackgroundError;
    try {
      await onSave(file.id, name, file.item_id);
    } catch (err) {
      draft.error = err instanceof HttpError && err.status === 403 ? 'You need permission to edit this channel.'
        : err instanceof HttpError && err.status === 404 ? 'This file is no longer available.'
        : err instanceof HttpError && err.status === 400 ? err.message
        : 'Could not rename the file. Check the connection and try again.';
      if (input?.isConnected) input.focus();
      else notify?.(draft.error);
    } finally {
      draft.pending = false;
    }
    if (!draft.error) close();
  }

  function keydown(e: KeyboardEvent) {
    if (e.key !== 'Tab') e.stopPropagation();
    const action = filenameEditKey(e);
    if (action === 'cancel') {
      e.preventDefault();
      close();
    } else if (e.target === input && action === 'save') {
      e.preventDefault();
      void save();
    } else if (e.repeat && (e.key === 'Enter' || e.key === 'Escape')) {
      e.preventDefault();
    }
  }
</script>

{#snippet editor()}
  <div class="editor" class:inline role="group" aria-label="Rename file">
    <input type="text" aria-label="File name" autocomplete="off" autocapitalize="off" spellcheck={false}
      bind:this={input} bind:value={draft.name} use:selectStem onkeydown={keydown} readonly={draft.pending}
      oninput={() => { editing = true; draft.error = ''; }}
      aria-invalid={draft.error ? 'true' : undefined} aria-describedby={draft.error ? errorId : undefined} />
    {#if draft.error}<p id={errorId} role="alert">{draft.error}</p>{/if}
    <div class="actions">
      <button type="button" disabled={draft.pending} onkeydown={keydown} onclick={close}>Cancel</button>
      <button type="button" class="save" disabled={draft.pending} onkeydown={keydown} onclick={save}>{draft.pending ? 'Saving…' : 'Save'}</button>
    </div>
  </div>
{/snippet}

{#if !inline}
  <dialog use:showDialog={close} aria-label="Rename file" data-wzyrm-part="modal" data-wzyrm-kind="rename"
    oncancel={e => { e.preventDefault(); close(); }}>
    <section>
      <h2 data-tauri-drag-region>Rename file</h2>
      {@render editor()}
    </section>
  </dialog>
{:else if editing || draft.pending || draft.error}
  {@render editor()}
{:else}
  <div class="title">
    <span title={file.filename} use:preserveSuffix={file.filename}>{file.filename}</span>
    <button type="button" bind:this={pencil} title="Rename file" aria-label="Rename file" onclick={start}>
      <Icon name="pencil" size={14} />
    </button>
  </div>
{/if}

<style>
  dialog {
    margin: auto;
    padding: 0;
    width: min(360px, calc(100vw - 24px));
    max-height: calc(100dvh - 16px);
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-overlay);
    color: var(--ink-primary);
    background: var(--bg-elevated);
    box-shadow: var(--shadow-popover);
  }
  dialog::backdrop { background: var(--bg-overlay); }
  section { padding: 16px; }
  h2 { font-size: 15px; font-weight: 600; letter-spacing: -0.015em; margin-bottom: 12px; }
  .title, .actions { display: flex; align-items: center; gap: 6px; }
  .title span { min-width: 0; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; font-size: 12.5px; font-weight: 500; }
  .editor { display: grid; grid-template-columns: minmax(0, 1fr); gap: 10px; }
  input {
    width: 100%;
    height: 32px;
    padding: 0 9px;
    font-size: 13px;
    color: var(--ink-primary);
    background: var(--bg-canvas);
    border: 1px solid var(--border-strong);
    border-radius: var(--radius-card);
  }
  input:focus { border-color: var(--accent); }
  p { color: var(--status-danger-ink); font-size: 12px; line-height: 1.4; }
  .actions { justify-content: flex-end; }
  button { flex: none; cursor: pointer; font-size: 12px; font-weight: 500; border-radius: var(--radius-control); color: var(--ink-secondary); }
  .title button { padding: 4px; }
  .actions button { min-height: 28px; padding: 0 12px; }
  button:enabled:hover { background: var(--bg-hover); color: var(--ink-primary); }
  .save { background: var(--action-primary-bg); color: var(--action-primary-ink); }
  .save:enabled:hover { background: var(--action-primary-hover); color: var(--action-primary-ink); }
  button:disabled { cursor: wait; }
  .inline { gap: 7px; }
  .inline .actions button { min-height: 25px; padding: 0 9px; }
  @media (height < 220px) {
    section { padding: 10px 12px; }
    h2 { margin-bottom: 6px; }
    .editor { gap: 6px; }
  }
</style>
