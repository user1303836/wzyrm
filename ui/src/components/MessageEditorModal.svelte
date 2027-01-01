<script lang="ts">
  import { showDialog } from '../lib/focus';
  import { useMessageEdits } from '../lib/messageEdits.svelte';
  import MessageEditor from './MessageEditor.svelte';

  const edits = useMessageEdits();
  let dialog: HTMLDialogElement;
  const collapse = () => edits.collapse(dialog.querySelector('textarea') ?? undefined);
</script>

{#if edits.expanded}
  <dialog bind:this={dialog} use:showDialog={collapse} aria-label="Edit message"
    data-wzyrm-part="modal" data-wzyrm-kind="message-editor"
    oncancel={e => { e.preventDefault(); void collapse(); }}>
    <MessageEditor item={edits.expanded.item} mode="expanded" />
  </dialog>
{/if}

<style>
  dialog {
    width: min(740px, calc(100vw - 24px));
    max-height: calc(100dvh - 16px);
    padding: 0;
    margin: auto;
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-overlay);
    background: var(--bg-elevated);
    color: var(--ink-primary);
    box-shadow: var(--shadow-popover);
  }
  dialog::backdrop { background: var(--bg-overlay); }
</style>
