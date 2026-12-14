<script lang="ts">
  import type { Attachment, Item } from '../lib/types';
  import { formatBytes } from '../lib/format';
  import { getDownloadUrl, resolveAssetUrl } from '../lib/api';
  import {
    beginNativePointerDrag,
    isTauri,
    isTauriMacOS,
    prewarmDragAttachments,
    setBrowserAttachmentDragData
  } from '../lib/native';
  import Icon from './Icon.svelte';

  let {
    entry,
    hasPrev = false,
    hasNext = false,
    tauriMac = isTauriMacOS(),
    onClose,
    onPrev,
    onNext,
    onJumpChannel,
    onDownload,
    onInspect,
    onDragError
  }: {
    entry: { att: Attachment; item: Item } | null;
    hasPrev?: boolean;
    hasNext?: boolean;
    tauriMac?: boolean;
    onClose: () => void;
    onPrev: () => void;
    onNext: () => void;
    onJumpChannel: (slug: string) => void;
    onDownload?: (att: Attachment) => void;
    onInspect?: (att: Attachment, item: Item) => void;
    onDragError?: (msg: string) => void;
  } = $props();

  const inTauri = isTauri();
  let pointerStartedInsideMedia = false;

  $effect(() => {
    pointerStartedInsideMedia = false;
    if (inTauri && entry?.att) {
      prewarmDragAttachments([entry.att]);
    }
  });

  function handleKeydown(e: KeyboardEvent) {
    if (!entry) return;
    if (e.key === 'Escape') onClose();
    else if (e.key === 'ArrowLeft' && hasPrev) onPrev();
    else if (e.key === 'ArrowRight' && hasNext) onNext();
  }

  function handleStagePointerDown(e: PointerEvent) {
    pointerStartedInsideMedia = e.target !== e.currentTarget;
  }

  function handleStageClick(e: MouseEvent) {
    const startedInside = pointerStartedInsideMedia;
    pointerStartedInsideMedia = false;
    if (!startedInside && e.target === e.currentTarget) {
      onClose();
    }
  }
</script>

<svelte:window onkeydown={handleKeydown} />

{#if entry}
  <div class="fixed inset-0 z-50 bg-black/88 flex flex-col" role="dialog" aria-modal="true" aria-label={entry.att.filename}>
    <div
      data-tauri-drag-region={tauriMac ? '' : undefined}
      class={`h-[44px] pr-4 flex items-center justify-between gap-3 border-b border-white/10 shrink-0 text-white select-none ${
        tauriMac ? 'pl-[84px]' : 'pl-4'
      }`}
    >
      <div class="flex items-center gap-3 min-w-0">
        <span class="text-xs font-medium text-white truncate">{entry.att.filename}</span>
        <span class="font-mono-meta text-[11px] text-white/65 shrink-0">
          {#if entry.att.width && entry.att.height}{entry.att.width}×{entry.att.height} · {/if}
          {formatBytes(entry.att.size_bytes)}
        </span>
        {#if entry.item.channel_slug}
          <button
            type="button"
            onclick={() => {
              onJumpChannel(entry.item.channel_slug!);
              onClose();
            }}
            class="font-mono-meta text-[11px] px-2 py-0.5 rounded-md bg-white/10 hover:bg-white/20 text-white/90 transition cursor-pointer shrink-0"
          >
            #{entry.item.channel_slug}
          </button>
        {/if}
      </div>

      <div class="flex items-center gap-1.5 shrink-0">
        {#if !entry.att.source_offline}
          <div
            role="button"
            tabindex="0"
            draggable={!inTauri}
            onpointerdown={(e) => {
              if (!inTauri || !entry) return;
              beginNativePointerDrag(e, () => [entry.att], {
                onError: (msg) => onDragError?.(msg)
              });
            }}
            ondragstart={(e) => !inTauri && entry && setBrowserAttachmentDragData(e, entry.att)}
            class="inline-flex items-center gap-1.5 text-xs px-2.5 py-1 rounded-md bg-white/10 hover:bg-white/20 text-white cursor-grab active:cursor-grabbing transition"
            title="Drag directly into Figma or Finder"
          >
            <Icon name="grip" size={13} />
            <span>Drag</span>
          </div>
        {/if}

        {#if onInspect}
          <button
            type="button"
            onclick={() => {
              if (!entry) return;
              const target = entry;
              onClose();
              onInspect(target.att, target.item);
            }}
            class="inline-flex items-center gap-1.5 text-xs px-2.5 py-1 rounded-md bg-white/10 hover:bg-white/20 text-white transition cursor-pointer"
            title="Inspect metadata (I)"
          >
            <Icon name="info" size={13} />
            <span>Info</span>
          </button>
        {/if}

        {#if onDownload}
          <button
            type="button"
            onclick={() => entry && onDownload(entry.att)}
            class="inline-flex items-center gap-1.5 text-xs px-2.5 py-1 rounded-md bg-white/10 hover:bg-white/20 text-white transition cursor-pointer"
          >
            <Icon name="download" size={13} />
            <span>Download</span>
          </button>
        {:else}
          <a
            href={getDownloadUrl(entry.att.content_url)}
            download={entry.att.filename}
            class="inline-flex items-center gap-1.5 text-xs px-2.5 py-1 rounded-md bg-white/10 hover:bg-white/20 text-white transition"
          >
            <Icon name="download" size={13} />
            <span>Download</span>
          </a>
        {/if}

        <button
          type="button"
          onclick={onClose}
          class="p-1.5 rounded-md text-white/75 hover:text-white hover:bg-white/10 transition cursor-pointer"
          aria-label="Close lightbox"
        >
          <Icon name="x" size={16} />
        </button>
      </div>
    </div>

    <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
    <div
      data-lightbox-backdrop
      onpointerdown={handleStagePointerDown}
      onclick={handleStageClick}
      class="flex-1 relative flex items-center justify-center p-4 min-h-0"
    >
      {#if hasPrev}
        <button
          type="button"
          onclick={(e) => {
            e.stopPropagation();
            onPrev();
          }}
          class="absolute left-4 z-10 w-9 h-9 rounded-full bg-black/55 hover:bg-black/80 border border-white/15 text-white flex items-center justify-center transition cursor-pointer"
          aria-label="Previous"
        >
          <Icon name="chevron-left" size={18} />
        </button>
      {/if}

      {#if entry.att.kind === 'video'}
        <!-- svelte-ignore a11y_media_has_caption -->
        <video
          src={resolveAssetUrl(entry.att.content_url)}
          poster={entry.att.thumb_url ? resolveAssetUrl(entry.att.thumb_url) : undefined}
          controls
          autoplay
          class="max-w-full max-h-full rounded-lg"
        ></video>
      {:else}
        <img
          src={resolveAssetUrl(entry.att.content_url)}
          alt={entry.att.filename}
          draggable="false"
          class="max-w-full max-h-full object-contain rounded-lg select-none"
        />
      {/if}

      {#if hasNext}
        <button
          type="button"
          onclick={(e) => {
            e.stopPropagation();
            onNext();
          }}
          class="absolute right-4 z-10 w-9 h-9 rounded-full bg-black/55 hover:bg-black/80 border border-white/15 text-white flex items-center justify-center transition cursor-pointer"
          aria-label="Next"
        >
          <Icon name="chevron-right" size={18} />
        </button>
      {/if}
    </div>
  </div>
{/if}
