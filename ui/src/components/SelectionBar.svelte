<script lang="ts">
  import type { Attachment } from '../lib/types';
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
    actionsHeight = $bindable(0),
    onDownloadAll,
    onCopySelected,
    onTagSelected,
    onKeepOnShelf,
    onFloatImages,
    onShareSelected,
    onClear,
    onDragError
  }: {
    selected: Attachment[];
    actionsHeight?: number;
    onDownloadAll: () => void;
    onCopySelected: () => void;
    onTagSelected: (tags: string[]) => void;
    onKeepOnShelf: () => void;
    onFloatImages?: (images: Attachment[]) => void;
    onShareSelected?: () => void;
    onClear: () => void;
    onDragError?: (msg: string) => void;
  } = $props();

  let preparing = $state(false);
  let tagging = $state(false);
  const inTauri = isTauri();
  const selectedImages = $derived(selected.filter((a) => a.kind === 'image' && !a.source_offline));

  $effect(() => {
    if (!selected.length) {
      tagging = false;
      actionsHeight = 0;
    }
    if (inTauri && selected.length > 0) {
      prewarmDragAttachments(selected);
    }
  });

  function handlePointerDown(e: PointerEvent) {
    if (!inTauri) return;
    beginNativePointerDrag(e, () => selected, {
      onPreparingChange: (p) => (preparing = p),
      onError: (msg) => onDragError?.(msg)
    });
  }

  function handleBrowserDragStart(e: DragEvent) {
    if (inTauri || selected.length === 0) return;
    setBrowserAttachmentDragData(e, selected);
  }
</script>

{#if selected.length > 0}
  <div
    class="absolute bottom-3 left-1/2 -translate-x-1/2 z-30 w-max max-w-[calc(100%-24px)] overflow-x-auto rounded-xl bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] px-2.5 py-1.5 flex flex-wrap items-center justify-center gap-1 text-xs select-none animate-item-in"
    style="box-shadow: var(--shadow-popover);"
    bind:clientHeight={actionsHeight}
    role="region"
    aria-label="Selected files actions"
  >
    {#if inTauri}
      <div
        role="button"
        tabindex="0"
        onpointerdown={handlePointerDown}
        class="inline-flex items-center gap-1.5 px-2 py-1 rounded-lg hover:bg-white/10 font-medium cursor-grab active:cursor-grabbing transition whitespace-nowrap"
        title="Grab and drag directly into Figma, Ableton Live, REAPER, or Finder"
      >
        <Icon name="grip" size={13} />
        <span class="tabular-nums">
          {selected.length} {selected.length === 1 ? 'file' : 'files'} selected
        </span>
        <span class="hidden @[840px]/feed:inline opacity-65 font-normal">
          · {preparing ? 'Preparing...' : 'Drag anywhere to export'}
        </span>
      </div>
    {:else if selected.length === 1}
      <div
        role="button"
        tabindex="0"
        draggable="true"
        ondragstart={handleBrowserDragStart}
        class="inline-flex items-center gap-1.5 px-2 py-1 rounded-lg hover:bg-white/10 font-medium cursor-grab active:cursor-grabbing transition whitespace-nowrap"
        title="Drag file to desktop or another app"
      >
        <Icon name="grip" size={13} />
        <span class="tabular-nums">1 file selected</span>
        <span class="hidden @[840px]/feed:inline opacity-65 font-normal">· Drag to export</span>
      </div>
    {:else}
      <div class="inline-flex items-center gap-1.5 px-2 py-1 font-medium whitespace-nowrap">
        <span class="tabular-nums">{selected.length} files selected</span>
        <span class="hidden @[840px]/feed:inline opacity-65 font-normal">· Desktop app for multi-drag</span>
      </div>
    {/if}

    <span class="w-px h-3.5 bg-current opacity-20 shrink-0"></span>

    <button
      type="button" onclick={onKeepOnShelf} title="Keep on Shelf" aria-label="Keep on Shelf"
      class="inline-flex items-center gap-1.5 px-2 py-1 rounded-md hover:bg-current/10 cursor-pointer whitespace-nowrap"
    >
      <Icon name="layers" size={14} /> <span class="hidden @[680px]/feed:inline">Keep on Shelf</span>
    </button>
    {#if inTauri && selectedImages.length > 0 && onFloatImages}
      <button
        type="button"
        onclick={() => onFloatImages(selectedImages)}
        class="inline-flex items-center gap-1.5 px-2 py-1 rounded-lg hover:bg-white/10 transition cursor-pointer whitespace-nowrap"
        title="Float selected images in an always-on-top reference window"
        aria-label="Float selected images"
      >
        <Icon name="pip" size={13} />
        <span class="hidden @[480px]/feed:inline">Float</span>
      </button>
    {/if}

    {#if tagging}
      <TagInput variant="selection" onAdd={onTagSelected} onClose={() => tagging = false} />
    {:else}
      <button type="button" onclick={() => tagging = true} title="Tag selected items" aria-label="Tag selected items"
        class="inline-flex items-center gap-1.5 px-2 py-1 rounded-md hover:bg-current/10 cursor-pointer whitespace-nowrap">
        <Icon name="tag" size={14} /><span class="hidden sm:inline">Tag</span>
      </button>
    {/if}
    <button type="button" onclick={onCopySelected} aria-label="Copy selected files" title="Copy selected files"
      class="inline-flex items-center gap-1.5 px-2 py-1 rounded-md hover:bg-current/10 cursor-pointer whitespace-nowrap">
      <Icon name="copy" size={14} /><span class="hidden @[680px]/feed:inline">Copy</span>
    </button>
    {#if onShareSelected}
      <button
        type="button"
        onclick={onShareSelected}
        class="inline-flex items-center gap-1.5 px-2 py-1 rounded-lg hover:bg-white/10 transition cursor-pointer whitespace-nowrap"
        title="Create 24h read-only share link for selected files" aria-label="Share selected files"
      >
        <Icon name="share" size={13} />
        <span class="hidden @[680px]/feed:inline">Share</span>
      </button>
    {/if}

    <button
      type="button"
      onclick={onDownloadAll}
      class="inline-flex items-center gap-1.5 px-2 py-1 rounded-lg hover:bg-white/10 transition cursor-pointer whitespace-nowrap"
      title={selected.length === 1 ? 'Download file' : `Download ${selected.length} files`}
      aria-label="Download selected files"
    >
      <Icon name="download" size={13} />
      <span class="hidden @[480px]/feed:inline">Download</span>
    </button>

    <button
      type="button"
      onclick={onClear}
      class="inline-flex items-center gap-1 px-2 py-1 rounded-lg opacity-80 hover:opacity-100 hover:bg-white/10 transition cursor-pointer whitespace-nowrap"
      title="Clear selection (Esc)" aria-label="Clear selection"
    >
      <Icon name="x" size={13} />
      <span class="hidden @[680px]/feed:inline">Clear</span>
    </button>
  </div>
{/if}
