<script lang="ts">
  import type { Snippet } from 'svelte';
  import { canEditMessage } from '../lib/editRecent';
  import { useMessageEdits, type EditSurface } from '../lib/messageEdits.svelte';
  import type { Item } from '../lib/types';
  import Icon from './Icon.svelte';
  import MessageEditor from './MessageEditor.svelte';

  let { item, surface, children }: { item: Item; surface: EditSurface; children: Snippet } = $props();
  const edits = useMessageEdits();
  const { drafts } = edits.editor;
  const key = $derived(edits.key(item.id));
  const draft = $derived($drafts.get(key));
</script>

{#if edits.editing(item.id, surface)}
  <MessageEditor {item} />
{:else}
  {@render children()}
  {#if draft && !draft.deleted && canEditMessage(item)}
    <div class="unsaved">
      <Icon name="pencil" size={13} />
      <span>Unsaved edit</span>
      {#if draft.pending !== undefined}
        <span>Saving…</span>
      {:else if draft.volatile}
        <span>In memory only</span>
      {:else if draft.conflict !== undefined}
        <span>Changed elsewhere</span>
      {:else if draft.failed}
        <span>Couldn't save</span>
      {/if}
      <button type="button" onclick={() => edits.start(item.id, surface)}>Resume</button>
      {#if draft.pending === undefined}
        <button type="button" onclick={() => edits.discard(key)}>Discard</button>
      {/if}
    </div>
  {/if}
{/if}

<style>
  .unsaved {
    display: flex;
    flex-wrap: wrap;
    gap: 2px 4px;
    align-items: center;
    width: fit-content;
    margin-top: 4px;
    color: var(--ink-secondary);
    font-size: 11.5px;
    line-height: 1.4;
  }
  span { margin-right: 4px; }
  button {
    padding: 4px 7px;
    color: var(--ink-primary);
    font-weight: 500;
    border-radius: var(--radius-control);
    cursor: pointer;
  }
  button:first-of-type { background: var(--bg-subtle); }
  button:hover { background: var(--bg-hover); }
  @media (pointer: coarse) { button { min-height: 40px; } }
</style>
