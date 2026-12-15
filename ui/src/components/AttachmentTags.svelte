<script lang="ts">
  import { fileTags } from '../lib/tags';
  import type { Attachment, Item } from '../lib/types';
  import Icon from './Icon.svelte';
  import TagLabel from './TagLabel.svelte';

  let { item, file, overlay = false, activeTag, onInspectAttachment, onClickTag, onRemoveAttachmentTag }: {
    item: Item;
    file: Attachment;
    overlay?: boolean | 'video';
    activeTag?: string;
    onInspectAttachment?: (file: Attachment, item: Item) => void;
    onClickTag: (tag: string) => void;
    onRemoveAttachmentTag: (item: Item, file: Attachment, tag: string) => void;
  } = $props();

  const tags = $derived(fileTags(item, file));
  const visible = $derived(tags.length > 2 && onInspectAttachment
    ? [tags.find(tag => tag.name.toLowerCase() === activeTag?.toLowerCase()) ?? tags[0]]
    : tags);
</script>

{#if tags.length}
  <div class="file-tags" class:overlay class:below-duration={overlay === 'video'} data-file-tags={file.id}
    role="group" aria-label={`Tags for ${file.filename}`}>
    {#each visible as tag (tag.id)}
      <span class="pill">
        <button type="button" class="name" title={`Tag ${tag.name}`}
          onpointerdown={(e) => e.stopPropagation()}
          onclick={(e) => { e.stopPropagation(); onClickTag(tag.name); }}><TagLabel name={tag.name} /></button>
        {#if !item._queued}
          <button type="button" class="tag-remove" aria-label={`Remove tag ${tag.name} from ${file.filename}`}
            onpointerdown={(e) => e.stopPropagation()}
            onclick={(e) => { e.stopPropagation(); onRemoveAttachmentTag(item, file, tag.name); }}>
            <Icon name="x" size={12} />
          </button>
        {/if}
      </span>
    {/each}
    {#if visible.length < tags.length}
      <button type="button" class="pill more" title="Show all file tags in Inspector"
        aria-label={`Show all ${tags.length} tags for ${file.filename}`}
        onpointerdown={(e) => e.stopPropagation()}
        onclick={(e) => { e.stopPropagation(); onInspectAttachment?.(file, item); }}>
        <Icon name="plus" size={12} />{tags.length - visible.length}
      </button>
    {/if}
  </div>
{/if}

<style>
  .file-tags {
    display: flex;
    gap: 4px;
    margin-top: 4px;
    max-width: 100%;
  }
  .overlay {
    position: absolute;
    top: 6px;
    right: 6px;
    max-width: calc(100% - 38px);
    justify-content: flex-end;
    margin: 0;
  }
  .below-duration { top: 32px; }
  .pill {
    display: inline-flex;
    align-items: center;
    min-width: 0;
    border-radius: 4px;
    font: 500 11.5px/20px var(--font-sans);
    background: var(--bg-selected);
    color: var(--ink-secondary);
  }
  .overlay .pill {
    background: color-mix(in srgb, var(--bg-canvas) 94%, transparent);
    color: var(--ink-primary);
  }
  .overlay span.pill { flex-direction: row-reverse; }
  .more { flex: none; padding: 0 4px; font-variant-numeric: tabular-nums; }
  .more:hover { text-decoration: underline; }
  button { cursor: pointer; }
  button:focus-visible { outline: 2px solid var(--accent); outline-offset: -2px; }
  .name { border-radius: inherit; padding: 0 6px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .name:hover { text-decoration: underline; }
  .tag-remove { display: grid; place-items: center; height: 20px; width: 18px; flex: none; }
  .overlay .tag-remove {
    border-start-start-radius: 4px;
    border-end-start-radius: 4px;
    border-start-end-radius: 0;
    border-end-end-radius: 0;
  }
  .overlay .tag-remove::before { inset-inline: auto 0; }
  @media (hover: hover) {
    .pill:not(:hover, :focus-within) .tag-remove { width: 0; overflow: hidden; }
  }
</style>
