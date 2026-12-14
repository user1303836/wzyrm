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
    storageAvailable = true,
    storageVolumeLabel = '',
    onReconnectStorage,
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
    storageAvailable?: boolean;
    storageVolumeLabel?: string;
    onReconnectStorage?: () => Promise<void> | void;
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
  let mediaFailed = $state(false);
  let retryNonce = $state(0);

  $effect(() => {
    pointerStartedInsideMedia = false;
    void entry?.att.id;
    mediaFailed = false;
    if (inTauri && entry?.att) {
      prewarmDragAttachments([entry.att]);
    }
  });

  $effect(() => {
    if (storageAvailable && mediaFailed) {
      mediaFailed = false;
      retryNonce += 1;
    }
  });

  function mediaUrlWithRetry(url: string): string {
    const resolved = resolveAssetUrl(url);
    if (retryNonce <= 0) return resolved;
    const sep = resolved.includes('?') ? '&' : '?';
    return `${resolved}${sep}retry=${retryNonce}`;
  }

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

      {#if mediaFailed && !storageAvailable}
        <div
          data-lightbox-nas-offline="true"
          class="max-w-md rounded-xl border border-white/15 bg-zinc-900/95 px-6 py-5 text-center text-white space-y-3"
        >
          <div class="w-9 h-9 mx-auto rounded-lg bg-white/10 flex items-center justify-center text-white/80">
            <Icon name="hard-drive" size={18} />
          </div>
          <div class="space-y-1">
            <div class="text-[13.5px] font-medium">
              This file is on {storageVolumeLabel || 'external storage'}, which is currently unavailable.
            </div>
            <div class="text-xs text-white/65">
              Reconnect the storage drive or try loading this file again.
            </div>
          </div>
          <div class="flex items-center justify-center gap-2 pt-1">
            {#if onReconnectStorage}
              <button
                type="button"
                onclick={() => {
                  void onReconnectStorage?.();
                  mediaFailed = false;
                  retryNonce += 1;
                }}
                class="h-8 px-3 rounded-lg bg-white text-zinc-900 hover:bg-white/90 text-xs font-medium transition cursor-pointer"
              >
                Reconnect
              </button>
            {/if}
            <button
              type="button"
              onclick={() => {
                mediaFailed = false;
                retryNonce += 1;
              }}
              class="h-8 px-3 rounded-lg border border-white/20 hover:border-white/40 text-xs font-medium text-white transition cursor-pointer"
            >
              Try again
            </button>
          </div>
        </div>
      {:else if entry.att.kind === 'video'}
        <!-- svelte-ignore a11y_media_has_caption -->
        <video
          src={mediaUrlWithRetry(entry.att.content_url)}
          poster={entry.att.thumb_url ? mediaUrlWithRetry(entry.att.thumb_url) : undefined}
          controls
          autoplay
          onerror={() => {
            if (!storageAvailable && entry && !entry.att.source_offline) {
              mediaFailed = true;
            }
          }}
          class="max-w-full max-h-full rounded-lg"
        ></video>
      {:else}
        <img
          src={mediaUrlWithRetry(entry.att.content_url)}
          alt={entry.att.filename}
          draggable="false"
          onerror={() => {
            if (!storageAvailable && entry && !entry.att.source_offline) {
              mediaFailed = true;
            }
          }}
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
