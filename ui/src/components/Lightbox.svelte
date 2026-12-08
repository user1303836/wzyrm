<script lang="ts">
  import type { Attachment, Item } from '../lib/types';
  import { formatBytes } from '../lib/format';

  let {
    entry,
    hasPrev = false,
    hasNext = false,
    onClose,
    onPrev,
    onNext,
    onJumpChannel
  }: {
    entry: { att: Attachment; item: Item } | null;
    hasPrev?: boolean;
    hasNext?: boolean;
    onClose: () => void;
    onPrev: () => void;
    onNext: () => void;
    onJumpChannel: (slug: string) => void;
  } = $props();

  function handleKeydown(e: KeyboardEvent) {
    if (!entry) return;
    if (e.key === 'Escape') onClose();
    else if (e.key === 'ArrowLeft' && hasPrev) onPrev();
    else if (e.key === 'ArrowRight' && hasNext) onNext();
  }
</script>

<svelte:window onkeydown={handleKeydown} />

{#if entry}
  <div class="fixed inset-0 z-50 bg-black/90 backdrop-blur-md flex flex-col">
    <div class="h-12 px-4 flex items-center justify-between border-b border-white/[0.08] shrink-0">
      <div class="flex items-center gap-3 min-w-0">
        <span class="text-xs font-medium text-[#eceef4] truncate">{entry.att.filename}</span>
        <span class="font-mono-meta text-[11px] text-[#848c9f] shrink-0">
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
            class="font-mono-meta text-[11px] px-2 py-0.5 rounded bg-white/[0.08] hover:bg-[#7c8aff]/30 text-[#c5ccff] cursor-pointer"
          >
            Jump to #{entry.item.channel_slug}
          </button>
        {/if}
      </div>

      <div class="flex items-center gap-2 shrink-0">
        <a
          href={`${entry.att.content_url}?download=1`}
          download={entry.att.filename}
          class="text-xs px-2.5 py-1 rounded-md bg-white/[0.08] hover:bg-white/[0.15] text-white transition"
        >
          Download raw
        </a>
        <button
          type="button"
          onclick={onClose}
          class="p-1.5 rounded-md text-[#9aa2b5] hover:text-white hover:bg-white/[0.08] cursor-pointer"
          aria-label="Close lightbox"
        >
          ✕
        </button>
      </div>
    </div>

    <div class="flex-1 relative flex items-center justify-center p-4 min-h-0">
      {#if hasPrev}
        <button
          type="button"
          onclick={onPrev}
          class="absolute left-3 z-10 w-10 h-10 rounded-full bg-black/60 hover:bg-black/85 border border-white/10 text-white flex items-center justify-center cursor-pointer"
          aria-label="Previous"
        >
          ‹
        </button>
      {/if}

      {#if entry.att.kind === 'video'}
        <!-- svelte-ignore a11y_media_has_caption -->
        <video
          src={entry.att.content_url}
          poster={entry.att.thumb_url}
          controls
          autoplay
          class="max-w-full max-h-full rounded-lg shadow-2xl"
        ></video>
      {:else}
        <img
          src={entry.att.content_url}
          alt={entry.att.filename}
          class="max-w-full max-h-full object-contain rounded-lg shadow-2xl"
        />
      {/if}

      {#if hasNext}
        <button
          type="button"
          onclick={onNext}
          class="absolute right-3 z-10 w-10 h-10 rounded-full bg-black/60 hover:bg-black/85 border border-white/10 text-white flex items-center justify-center cursor-pointer"
          aria-label="Next"
        >
          ›
        </button>
      {/if}
    </div>
  </div>
{/if}
