<script lang="ts">
  import { selectionCopyLabel } from '../lib/assetActions';
  import type { WorkspaceSource } from '../lib/dragTargets';
  import type { SelectionTagEditor } from '../lib/tags';
  import type { Attachment } from '../lib/types';
  import { formatComboDisplay, isMacPlatform } from '../lib/hotkeys';
  import {
    beginNativePointerDrag,
    isTauri,
    prewarmDragAttachments,
    setBrowserAttachmentDragData
  } from '../lib/native';
  import Icon from './Icon.svelte';
  import TagInput from './TagInput.svelte';

  let {
    selected,
    source,
    shelfCombo,
    actionsHeight = $bindable(0),
    availableHeight,
    tagEditor = $bindable(null),
    onDownloadAll,
    onCopySelected,
    onTagSelected,
    onKeepOnShelf,
    onAddToThread,
    onFloatImages,
    onShareSelected,
    onClear,
    onDragError
  }: {
    selected: Attachment[];
    source: WorkspaceSource;
    shelfCombo: string;
    actionsHeight?: number;
    availableHeight: number;
    tagEditor: SelectionTagEditor | null;
    onDownloadAll: () => void;
    onCopySelected: (event: MouseEvent) => void;
    onTagSelected: (tags: string[], editor?: SelectionTagEditor | null) => void;
    onKeepOnShelf: () => void;
    onAddToThread?: (button: HTMLButtonElement) => void;
    onFloatImages?: (images: Attachment[]) => void;
    onShareSelected?: () => void;
    onClear: () => void;
    onDragError?: (msg: string) => void;
  } = $props();

  let preparing = $state(false);
  const count = $derived(source.entries.length);
  const includesPosts = $derived(source.entries.some(entry => !entry.attachment_id));
  const inTauri = isTauri();
  const selectedImages = $derived(selected.filter((a) => a.kind === 'image' && !a.source_offline));
  const copyAction = $derived(selectionCopyLabel(selected, inTauri));

  $effect(() => {
    if (!selected.length) actionsHeight = 0;
    if (inTauri && selected.length > 0) {
      prewarmDragAttachments(selected);
    }
  });

  function handlePointerDown(e: PointerEvent) {
    if (!inTauri) return;
    beginNativePointerDrag(e, () => selected, {
      workspace: source,
      onPreparingChange: (p) => (preparing = p),
      onError: (msg) => onDragError?.(msg)
    });
  }

  function handleBrowserDragStart(e: DragEvent) {
    if (inTauri || selected.length === 0) return;
    setBrowserAttachmentDragData(e, selected, source);
  }
</script>

{#if selected.length > 0}
  <div
    data-wzyrm-part="selection-bar"
    class:tagging={tagEditor !== null}
    class="selection absolute bottom-3 left-1/2 -translate-x-1/2 z-30 w-max max-w-[calc(100%-24px)] overflow-x-auto rounded-[var(--radius-overlay)] bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] px-2.5 py-1.5 flex flex-wrap items-center justify-center gap-1 text-xs select-none animate-item-in"
    style="box-shadow: var(--shadow-popover);"
    style:bottom={tagEditor ? `min(0.75rem, ${availableHeight - actionsHeight - 4}px)` : undefined}
    bind:clientHeight={actionsHeight}
    role="region"
    aria-label="Selected files actions"
  >
    <div
      role="button"
      tabindex="0"
      draggable={!inTauri}
      onpointerdown={handlePointerDown}
      ondragstart={handleBrowserDragStart}
      class="inline-flex items-center gap-1.5 px-2 py-1 font-medium cursor-grab active:cursor-grabbing whitespace-nowrap"
      title="Drag selected files"
    >
      <Icon name="grip" size={13} />
      <span class="tabular-nums">
        {count} {includesPosts ? (count === 1 ? 'item' : 'items') : (count === 1 ? 'file' : 'files')} selected
      </span>
      {#if preparing}<span role="status">Preparing…</span>{/if}
    </div>

    <span class="divider w-px h-3.5 bg-current opacity-20 shrink-0"></span>

    <button
      type="button" onclick={onKeepOnShelf} title={shelfCombo ? `Keep on Shelf (${formatComboDisplay(shelfCombo)})` : 'Keep on Shelf'} aria-label="Keep on Shelf"
      aria-keyshortcuts={shelfCombo.replace('Mod+', isMacPlatform ? 'Meta+' : 'Control+') || undefined}
      class="inline-flex items-center gap-1.5 px-2 py-1 cursor-pointer whitespace-nowrap"
    >
      <Icon name="layers" size={14} /> <span class="hidden @[680px]/feed:inline">Keep on Shelf</span>
    </button>
    {#if onAddToThread}
      <button type="button" onclick={(e) => onAddToThread?.(e.currentTarget)}
        title="Add to Thread" aria-label="Add to Thread" aria-haspopup="menu"
        class="inline-flex items-center gap-1.5 px-2 py-1 cursor-pointer whitespace-nowrap">
        <Icon name="reply" size={14} /><span class="hidden @[680px]/feed:inline">Add to Thread</span>
      </button>
    {/if}
    {#if inTauri && selectedImages.length > 0 && onFloatImages}
      <button
        type="button"
        onclick={() => onFloatImages(selectedImages)}
        class="inline-flex items-center gap-1.5 px-2 py-1 cursor-pointer whitespace-nowrap"
        title="Float selected images"
        aria-label="Float selected images"
      >
        <Icon name="pip" size={13} />
        <span class="hidden @[480px]/feed:inline">Float</span>
      </button>
    {/if}

    {#if tagEditor}
      <TagInput variant="selection" bind:draft={tagEditor.draft} saving={tagEditor.saving}
        onAdd={onTagSelected} onApply={tags => onTagSelected(tags, tagEditor)} onClose={() => tagEditor = null} />
      <button type="button" onclick={() => tagEditor = null} disabled={tagEditor.saving}
        class="px-1 py-1 cursor-pointer">Cancel</button>
    {:else}
      <button type="button" onclick={() => tagEditor = { draft: '', saving: false }} title="Tag selected files" aria-label="Tag selected files"
        class="inline-flex items-center gap-1.5 px-2 py-1 cursor-pointer whitespace-nowrap">
        <Icon name="tag" size={14} /><span class="hidden @[480px]/feed:inline">Tag</span>
      </button>
    {/if}
    <button type="button" onclick={onCopySelected} aria-label={copyAction.label} data-tip
      class="inline-flex items-center gap-1.5 px-2 py-1 cursor-pointer whitespace-nowrap">
      <Icon name="copy" size={14} /><span class="hidden @[680px]/feed:inline">{copyAction.buttonText}</span>
    </button>
    {#if onShareSelected}
      <button
        type="button"
        onclick={onShareSelected}
        class="inline-flex items-center gap-1.5 px-2 py-1 cursor-pointer whitespace-nowrap"
        title="Share a read-only link for 24 hours" aria-label="Share selected files"
      >
        <Icon name="share" size={13} />
        <span class="hidden @[680px]/feed:inline">Share</span>
      </button>
    {/if}

    <button
      type="button"
      onclick={onDownloadAll}
      class="inline-flex items-center gap-1.5 px-2 py-1 cursor-pointer whitespace-nowrap"
      title={selected.length === 1 ? 'Download file' : `Download ${selected.length} files`}
      aria-label="Download selected files"
    >
      <Icon name="download" size={13} />
      <span class="hidden @[480px]/feed:inline">Download</span>
    </button>

    <button
      type="button"
      onclick={onClear}
      class="inline-flex items-center gap-1 px-2 py-1 cursor-pointer whitespace-nowrap"
      data-shortcut="Esc" aria-label="Clear selection"
    >
      <Icon name="x" size={13} />
      <span class="hidden @[680px]/feed:inline">Clear</span>
    </button>
  </div>
{/if}

<style>
  .selection > :is(button, [role="button"]) {
    border-radius: var(--radius-control);
    color: var(--action-primary-ink);
    transition: background-color 90ms;
  }
  .selection > :is(button, [role="button"]):hover { background: var(--action-primary-hover); }
  @container feed (width < 410px) {
    .selection > div:first-child { width: 100%; justify-content: center; }
    .divider { display: none; }
    .selection > button { min-height: 28px; }
  }
  @media (pointer: coarse) {
    .selection { padding: 4px 6px; gap: 0 2px; }
    .selection > :is(button, [role="button"]), .selection :global(form button) {
      flex: none;
      min-width: 44px;
      min-height: 44px;
      justify-content: center;
    }
    .selection :global(form input) { min-height: 44px; width: 8em; }
    .selection > button :global(svg) { width: 16px; height: 16px; }
    @container (width < 560px) {
      .selection > div:first-child { width: 100%; }
      .divider, .selection > button span { display: none; }
      .selection.tagging > div:first-child { order: -2; width: 40%; padding: 0; font-size: 12px; }
      .selection.tagging > :global(form) { order: -1; flex: 1 1 58%; padding: 4px; min-width: 0; }
      .selection.tagging :global(form input) { flex: 1; min-width: 0; }
    }
  }
  @media (pointer: coarse) and (height <= 420px) {
    .selection:not(.tagging) {
      position: static;
      translate: none;
      transform: none;
      align-self: center;
      flex: none;
      margin: 4px 0;
    }
    @container feed (width < 680px) {
      .selection:not(.tagging) { flex-wrap: nowrap; justify-content: flex-start; }
      .selection:not(.tagging) > div:first-child { width: auto; }
      .selection:not(.tagging) > button span { display: none; }
    }
  }
</style>
