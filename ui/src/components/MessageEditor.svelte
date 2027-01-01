<script lang="ts">
  import { onDestroy, onMount, tick } from 'svelte';
  import { escape } from '../lib/focus';
  import { formatComboDisplay, isCompositionKey } from '../lib/hotkeys';
  import { focusMessage, useMessageEdits, type Message } from '../lib/messageEdits.svelte';
  import Icon from './Icon.svelte';
  import RichText from './RichText.svelte';

  let { item, mode = 'inline' }: {
    item: Message;
    mode?: 'inline' | 'expanded' | 'inspector';
  } = $props();

  const edits = useMessageEdits();
  const { editor } = edits;
  const { drafts } = editor;
  const key = $derived(edits.key(item.id));
  const draft = $derived($drafts.get(key));
  const body = $derived(draft?.body ?? item.body ?? '');
  const saving = $derived(draft?.pending !== undefined);
  const conflict = $derived(draft?.conflict);
  const inspector = $derived(mode === 'inspector');
  const expanded = $derived(mode === 'expanded');
  const shortcut = formatComboDisplay('Mod+Enter');
  let input: HTMLTextAreaElement;
  let panel: HTMLDivElement;
  let preview = $state(false);
  let saved = $state(false);
  let timer: ReturnType<typeof setTimeout>;
  let previewScroll = 0;
  const nativeSizing = CSS.supports('field-sizing', 'content');

  function fit() {
    if (nativeSizing || expanded) return;
    const scroll = input.scrollTop;
    input.style.height = 'auto';
    input.style.height = (input.scrollHeight + 2) + 'px';
    input.scrollTop = scroll;
  }

  $effect(() => {
    void body;
    fit();
  });

  onMount(() => {
    const session = edits.inline;
    const origin = expanded ? edits.expanded?.origin : undefined;
    let width = 0;
    let height = 0;
    const observer = new ResizeObserver(([entry]) => {
      if (expanded) {
        if (!input.clientHeight) return;
        if (height > input.clientHeight && input.selectionEnd === input.value.length &&
            input.scrollTop + height >= input.scrollHeight - 1) input.scrollTop = input.scrollHeight;
        height = input.clientHeight;
        return;
      }
      if (entry.contentRect.width !== width) {
        width = entry.contentRect.width;
        fit();
      }
      if (panel.contains(document.activeElement)) panel.scrollIntoView({ block: 'nearest' });
    });
    observer.observe(expanded ? input : panel);
    if (!inspector) void tick().then(() => {
      if (input?.isConnected) focusMessage(input, origin);
    });
    return () => {
      observer.disconnect();
      // Teardown can still see the previous render's session while switching cards.
      if (mode === 'inline') queueMicrotask(() => {
        if (session && edits.inline === session) edits.finish(session.id);
      });
    };
  });

  onDestroy(() => clearTimeout(timer));

  async function togglePreview() {
    if (!preview) previewScroll = input.scrollTop;
    preview = !preview;
    if (!preview) {
      await tick();
      if (!input?.isConnected) return;
      input.focus();
      input.scrollTop = previewScroll;
    }
  }

  function close() {
    if (inspector) {
      input.closest('aside')?.focus({ preventScroll: true });
      return;
    }
    const origin = expanded ? edits.expanded?.origin : input;
    const card = origin?.closest<HTMLElement>('article');
    const restore = panel.contains(document.activeElement) || document.activeElement === document.body;
    edits.finish(item.id);
    if (restore && card) void tick().then(() => card.focus({ preventScroll: true }));
  }

  function discard() {
    edits.discard(key);
    close();
  }

  async function save(replace = false) {
    if (!draft || (saving && draft.pending === body) || (conflict !== undefined && !replace)) return;
    const target = key;
    if (!await edits.save(item.id, replace) || !panel?.isConnected || key !== target) return;
    if (!inspector) {
      if (!expanded && edits.expanded) return;
      close();
    } else {
      saved = true;
      clearTimeout(timer);
      timer = setTimeout(() => saved = false, 1400);
    }
  }

  function keys(node: HTMLElement) {
    function keydown(e: KeyboardEvent) {
      if (isCompositionKey(e) || e.defaultPrevented || e.key !== 'Enter' || e.altKey || !(e.metaKey || e.ctrlKey)) return;
      e.preventDefault();
      e.stopPropagation();
      if (e.repeat) return;
      if (e.shiftKey) {
        if (expanded) void edits.collapse(input);
        else edits.expand(item, input);
      } else void save();
    }
    node.addEventListener('keydown', keydown);
    return { destroy: () => node.removeEventListener('keydown', keydown) };
  }
</script>

<div bind:this={panel} class="editor" class:expanded data-message-editor={mode}
  use:keys use:escape={() => expanded ? edits.collapse(input) : close()}>
  {#if expanded}
    <header data-tauri-drag-region>
      <h2 data-tauri-drag-region>Edit message</h2>
      <button type="button" onclick={togglePreview}>{preview ? 'Write' : 'Preview'}</button>
      <button type="button" aria-label={edits.expanded?.origin ? 'Collapse' : 'Close editor'} data-tip
        onclick={() => edits.collapse(input)}>
        <Icon name={edits.expanded?.origin ? 'exit-fullscreen' : 'x'} size={16} />
      </button>
    </header>
  {:else if inspector}
    <div class="heading">
      <label for="inspector-note-input">Note</label>
      {#if saved && !draft}<span role="status">Saved</span>{/if}
      {@render expand()}
    </div>
  {/if}

  <textarea
    bind:this={input}
    hidden={preview}
    value={body}
    id={inspector ? 'inspector-note-input' : undefined}
    data-inspector-note={inspector ? '1' : undefined}
    aria-label={inspector ? undefined : 'Message'}
    aria-keyshortcuts="Control+Enter Meta+Enter"
    placeholder="Add a note…"
    rows={3}
    dir="auto"
    oninput={e => {
      saved = false;
      editor.edit(e.currentTarget.value, key, item.body ?? '');
    }}
  ></textarea>
  {#if preview}
    <div class="preview">
      {#if body}<RichText {body} />{:else}Empty message{/if}
    </div>
  {/if}
  {#if conflict !== undefined}
    <div class="conflict" role="status">
      <p>Changed elsewhere. Latest version</p>
      <p dir="auto">{conflict || 'Empty note'}</p>
    </div>
  {:else if draft?.failed}
    <p class="warning" role="alert">Couldn't save. Your draft is still here.</p>
  {/if}
  {#if draft?.volatile}
    <p class="warning" role="alert">This edit is only in memory. Save or copy it before closing.</p>
  {/if}
  {#if !inspector || draft}
    <div class="actions">
      {#if !expanded && !inspector}{@render expand()}{/if}
      {#if draft && !saving && conflict === undefined}
        <button type="button" class="discard" onclick={discard}>Discard</button>
      {:else if conflict !== undefined && !inspector}
        <button type="button" onclick={close}>Keep draft</button>
      {/if}
      {#if saving}<span role="status">Saving…</span>{/if}
      <div class="primary">
        {#if conflict !== undefined}
          <button type="button" onclick={() => {
            edits.discard(key);
            if (expanded) void edits.collapse(input);
            else input.focus();
          }}>Use latest</button>
          <button type="button" class="save" onclick={() => save(true)}>Save my version</button>
        {:else}
          {#if !inspector}
            <button type="button" onclick={close}>{draft ? 'Keep draft' : 'Cancel'}</button>
          {/if}
          {#if !saving || draft?.pending !== body}
            <button type="button" class="save" disabled={!draft} onclick={() => save()} title={shortcut}>
              {draft?.failed ? 'Retry save' : 'Save'}
              {#if !draft?.failed && !inspector}<kbd aria-hidden="true">{shortcut}</kbd>{/if}
            </button>
          {/if}
        {/if}
      </div>
    </div>
  {/if}
</div>

{#snippet expand()}
  <button type="button" aria-label="Expand" aria-keyshortcuts="Control+Shift+Enter Meta+Shift+Enter"
    title={`Edit in full view (${formatComboDisplay('Mod+Shift+Enter')})`} onclick={() => edits.expand(item, input)}>
    <Icon name="fullscreen" size={14} /><span>Expand</span>
  </button>
{/snippet}

<style>
  .editor {
    scroll-margin-block: 8px;
    display: flex;
    flex-direction: column;
    min-width: 0;
    gap: 6px;
    font-size: 12px;
    line-height: 1.4;
    color: var(--ink-secondary);
    container-type: inline-size;
  }
  textarea {
    display: block;
    box-sizing: border-box;
    width: 100%;
    field-sizing: content;
    min-height: calc(3lh + 20px);
    max-height: min(50dvh, 440px);
    resize: none;
    padding: 9px 11px;
    overflow-wrap: anywhere;
    font: 400 13.5px/1.55 var(--font-sans);
    color: var(--ink-primary);
    background: var(--bg-subtle);
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-card);
    transition: background-color 100ms, border-color 100ms;
  }
  textarea[hidden] { display: none; }
  textarea:focus {
    --focus-offset: -1px;
    background: var(--bg-canvas);
    border-color: var(--accent-border);
  }
  .actions, .primary, button, header, .heading {
    display: flex;
    align-items: center;
    gap: 4px;
  }
  .actions, .primary { flex-wrap: wrap; }
  .primary { margin-left: auto; justify-content: end; }
  button {
    min-height: 28px;
    padding-inline: 8px;
    font-weight: 500;
    cursor: pointer;
    border-radius: var(--radius-control);
    white-space: nowrap;
  }
  button:hover { color: var(--ink-primary); background: var(--bg-hover); }
  button:focus-visible { outline: 2px solid var(--accent); outline-offset: 1px; }
  .discard:hover { color: var(--status-danger-ink); background: var(--status-danger-soft); }
  .save { background: var(--action-primary-bg); color: var(--action-primary-ink); padding-inline: 12px; gap: 10px; }
  .save:hover { background: var(--action-primary-hover); color: var(--action-primary-ink); }
  .save:disabled { background: var(--bg-subtle); color: var(--ink-secondary); cursor: default; }
  button.save kbd { background: transparent; color: inherit; padding: 0; box-shadow: none; }
  .heading { font-size: 11.5px; font-weight: 500; }
  .heading label, h2 { margin-right: auto; }
  .heading button { margin-right: -6px; }
  .heading span { color: var(--status-ok-ink); }
  .conflict, .warning { padding: 6px 8px; color: var(--status-warn-ink); background: var(--status-warn-soft); border-radius: var(--radius-control); }
  .conflict p + p {
    margin-top: 4px;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    overflow-y: auto;
    max-height: min(120px, 16dvh);
    color: var(--ink-primary);
    user-select: text;
  }
  .expanded { height: min(740px, 84dvh); padding: 12px 18px 16px; gap: 12px; overflow-y: auto; }
  h2 { font-size: 15px; font-weight: 600; letter-spacing: -0.015em; color: var(--ink-primary); }
  .expanded textarea, .preview {
    flex: 1 1 auto;
    max-height: none;
    min-height: 100px;
    font-size: 15px;
    line-height: 1.65;
    padding: 16px;
    overflow: auto;
    background: var(--bg-canvas);
  }
  .expanded textarea { field-sizing: fixed; height: 0; }
  .expanded .actions, .expanded header { flex-shrink: 0; }
  @container (width < 440px) {
    .actions button span, kbd { display: none; }
    button { padding-inline: 6px; }
  }
  @media (pointer: coarse) {
    button { min-height: 44px; min-width: 44px; justify-content: center; }
    .editor textarea { font-size: 16px; }
  }
</style>
