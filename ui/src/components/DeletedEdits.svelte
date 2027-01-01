<script lang="ts">
  import { copyTextWithFallback } from '../lib/assetActions';
  import { useMessageEdits } from '../lib/messageEdits.svelte';

  const edits = useMessageEdits();
  const { drafts } = edits.editor;
  const deleted = $derived(Array.from($drafts.values()).filter(note => note.deleted));
  let copied = $state('');
  let failed = $state('');

  async function copy(key: string, body: string) {
    copied = failed = '';
    if (await copyTextWithFallback(body)) copied = key;
    else failed = key;
  }
</script>

{#if deleted.length}
  <div class="recovery">
    {#each deleted as note (note.key)}
      <div data-deleted-edit>
        <span role="status">Post deleted. {note.volatile ? 'Copy this edit before closing. It’s only in memory.' : 'Your unsaved edit is here.'}</span>
        <textarea rows={2} readonly aria-label="Unsaved text from deleted post" value={note.body} dir="auto"></textarea>
        <div class="actions">
          {#if failed === note.key}<span>Select and copy the text above.</span>{/if}
          <button type="button" class="header-button" onclick={() => copy(note.key, note.body)}>
            {copied === note.key ? 'Copied' : 'Copy text'}
          </button>
          <button type="button" class="header-button" onclick={() => edits.discard(note.key)}>Discard</button>
        </div>
      </div>
    {/each}
  </div>
{/if}

<style>
  .recovery { max-height: 30dvh; overflow: auto; color: var(--ink-secondary); font-size: 12px; }
  [data-deleted-edit] { padding: 8px 16px; border-top: 1px solid var(--border-hairline); }
  textarea {
    display: block;
    width: 100%;
    padding: 6px 8px;
    background: var(--bg-subtle);
    color: var(--ink-primary);
    margin-block: 6px;
    border-radius: var(--radius-control);
    resize: vertical;
    user-select: text;
  }
  .actions { display: flex; align-items: center; gap: 6px; justify-content: flex-end; }
</style>
