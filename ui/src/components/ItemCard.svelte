<script lang="ts">
  import type { Attachment, Item } from '../lib/types';
  import { formatBytes, formatDuration, formatTimeShort, parseBodySegments } from '../lib/format';
  import AudioPlayer from './AudioPlayer.svelte';

  let {
    item,
    showChannelBadge = false,
    onOpenLightbox,
    onOpenThread,
    onJumpChannel,
    onClickTag,
    onTogglePin,
    onAddTag,
    onRemoveTag,
    onDelete
  }: {
    item: Item;
    showChannelBadge?: boolean;
    onOpenLightbox: (att: Attachment, item: Item) => void;
    onOpenThread: (item: Item) => void;
    onJumpChannel: (slug: string) => void;
    onClickTag: (tag: string) => void;
    onTogglePin: (item: Item) => void;
    onAddTag: (item: Item, tag: string) => void;
    onRemoveTag: (item: Item, tag: string) => void;
    onDelete: (item: Item) => void;
  } = $props();

  let addingTag = $state(false);
  let tagDraft = $state('');
  let copied = $state(false);

  const segments = $derived(parseBodySegments(item.body));
  const images = $derived((item.attachments ?? []).filter((a) => a.kind === 'image'));
  const videos = $derived((item.attachments ?? []).filter((a) => a.kind === 'video'));
  const audios = $derived((item.attachments ?? []).filter((a) => a.kind === 'audio'));
  const files = $derived((item.attachments ?? []).filter((a) => a.kind === 'document' || a.kind === 'file'));

  function handleDragStart(e: DragEvent) {
    if (item._queued) return;
    e.dataTransfer?.setData('application/x-wzyrm-item', item.id);
    if (e.dataTransfer) e.dataTransfer.effectAllowed = 'move';
  }

  function submitTag(e: SubmitEvent) {
    e.preventDefault();
    const cleaned = tagDraft.trim().replace(/^#/, '');
    if (cleaned) {
      onAddTag(item, cleaned);
    }
    tagDraft = '';
    addingTag = false;
  }

  async function copyContent() {
    const text = item.body || item.links?.[0]?.url || item.attachments?.[0]?.filename || '';
    if (!text) return;
    try {
      await navigator.clipboard.writeText(text);
      copied = true;
      setTimeout(() => (copied = false), 1200);
    } catch {}
  }
</script>

<article
  draggable={!item._queued}
  ondragstart={handleDragStart}
  class={`group relative rounded-xl border transition px-3.5 py-2.5 animate-item-in ${
    item._queued
      ? 'bg-amber-500/[0.04] border-amber-500/25'
      : item.pinned
        ? 'bg-[#171a24] border-[#7c8aff]/30 hover:border-[#7c8aff]/45'
        : 'bg-[#141720]/80 hover:bg-[#171b26] border-white/[0.055] hover:border-white/[0.11]'
  }`}
>
  <!-- Compact single-player metadata strip + hover actions -->
  <div class="flex items-center justify-between gap-2 mb-1.5">
    <div class="flex items-center flex-wrap gap-1.5 text-[11px]">
      {#if item.author_kind !== 'user'}
        <span class="px-1.5 py-0.5 rounded bg-[#7c8aff]/18 text-[#b5beff] font-medium font-mono-meta">
          {item.author_kind === 'agent' ? '⚡ ' : ''}{item.author_name || item.author_kind}
        </span>
      {/if}

      {#if showChannelBadge && item.channel_slug}
        <button
          type="button"
          onclick={() => onJumpChannel(item.channel_slug!)}
          class="font-mono-meta px-1.5 py-0.5 rounded bg-white/[0.05] hover:bg-white/[0.1] text-[#9aa2b5] hover:text-white transition cursor-pointer"
        >
          #{item.channel_slug}
        </button>
      {/if}

      <span class="font-mono-meta text-[#62697d]">{formatTimeShort(item.created_at)}</span>

      {#if item.source_device}
        <span class="font-mono-meta text-[10px] px-1.5 py-0.2 rounded bg-white/[0.04] text-[#6d758a] uppercase">
          {item.source_device}
        </span>
      {/if}

      {#if item.pinned}
        <span class="text-[#7c8aff] text-[10px] font-mono-meta">★ pinned</span>
      {/if}

      {#if item._queued}
        <span class="text-amber-300 text-[10px] font-mono-meta bg-amber-500/15 px-1.5 py-0.5 rounded">
          queued offline
        </span>
      {/if}
    </div>

    {#if !item._queued}
      <div class="opacity-0 group-hover:opacity-100 focus-within:opacity-100 flex items-center gap-0.5 transition bg-[#101218]/90 rounded-md p-0.5 border border-white/[0.06]">
        <button
          type="button"
          onclick={() => onTogglePin(item)}
          class={`px-1.5 py-0.5 rounded text-[11px] hover:bg-white/[0.08] cursor-pointer ${
            item.pinned ? 'text-[#7c8aff]' : 'text-[#848c9f]'
          }`}
          title={item.pinned ? 'Unpin' : 'Pin (exempt from TTL)'}
        >
          ★
        </button>
        <button
          type="button"
          onclick={() => (addingTag = !addingTag)}
          class="px-1.5 py-0.5 rounded text-[11px] text-[#848c9f] hover:text-white hover:bg-white/[0.08] cursor-pointer"
          title="Add tag"
        >
          #
        </button>
        <button
          type="button"
          onclick={() => onOpenThread(item)}
          class="px-1.5 py-0.5 rounded text-[11px] text-[#848c9f] hover:text-white hover:bg-white/[0.08] cursor-pointer"
          title="Open reply thread"
        >
          ↳
        </button>
        <button
          type="button"
          onclick={copyContent}
          class="px-1.5 py-0.5 rounded text-[11px] text-[#848c9f] hover:text-white hover:bg-white/[0.08] cursor-pointer"
          title="Copy"
        >
          {copied ? '✓' : '⎘'}
        </button>
        <button
          type="button"
          onclick={() => onDelete(item)}
          class="px-1.5 py-0.5 rounded text-[11px] text-[#848c9f] hover:text-rose-400 hover:bg-rose-500/10 cursor-pointer"
          title="Delete"
        >
          ✕
        </button>
      </div>
    {/if}
  </div>

  <!-- Body text -->
  {#if item.body}
    <div class="text-[13.5px] leading-relaxed text-[#e5e8f0] whitespace-pre-wrap break-words">
      {#each segments as seg}
        {#if seg.kind === 'url'}
          <a
            href={seg.value}
            target="_blank"
            rel="noopener noreferrer"
            class="text-[#8a98ff] hover:text-[#adb8ff] underline decoration-[#7c8aff]/40 underline-offset-2 break-all"
          >
            {seg.value}
          </a>
        {:else if seg.kind === 'tag'}
          <button
            type="button"
            onclick={() => onClickTag(seg.value)}
            class="font-mono-meta text-[12px] text-[#8e9aff] hover:text-[#bfc7ff] bg-[#7c8aff]/12 px-1 py-0.2 rounded cursor-pointer"
          >
            #{seg.value}
          </button>
        {:else if seg.kind === 'code'}
          <code class="font-mono-meta text-[12px] px-1.5 py-0.5 rounded bg-black/40 border border-white/[0.07] text-[#c7d2fe]">
            {seg.value}
          </code>
        {:else}
          {seg.value}
        {/if}
      {/each}
    </div>
  {/if}

  <!-- Locally cached rich OpenGraph link embeds -->
  {#if item.links && item.links.length > 0}
    <div class="mt-2 space-y-2">
      {#each item.links as lk (lk.id)}
        {#if lk.title || lk.description || lk.image_url}
          <a
            href={lk.canonical_url || lk.url}
            target="_blank"
            rel="noopener noreferrer"
            class="flex flex-col sm:flex-row rounded-lg overflow-hidden border border-white/[0.07] bg-[#10131a] hover:border-[#7c8aff]/40 transition max-w-2xl"
          >
            <div class="p-3 flex-1 min-w-0 flex flex-col justify-center gap-1">
              <div class="flex items-center gap-1.5 text-[11px] font-mono-meta text-[#7b8399]">
                {#if lk.favicon_url}
                  <img src={lk.favicon_url} alt="" class="w-3.5 h-3.5 rounded-xs object-contain" />
                {/if}
                <span class="truncate">{lk.domain}</span>
              </div>
              {#if lk.title}
                <div class="text-[13.5px] font-medium text-[#edf0f7] line-clamp-2">{lk.title}</div>
              {/if}
              {#if lk.description}
                <div class="text-xs text-[#8c94a8] line-clamp-2">{lk.description}</div>
              {/if}
            </div>
            {#if lk.image_url}
              <div class="sm:w-44 h-36 sm:h-auto shrink-0 bg-black/30 overflow-hidden">
                <img
                  src={lk.image_url}
                  alt={lk.title || lk.domain}
                  loading="lazy"
                  class="w-full h-full object-cover"
                />
              </div>
            {/if}
          </a>
        {/if}
      {/each}
    </div>
  {/if}

  <!-- Images -->
  {#if images.length > 0}
    <div class={`mt-2.5 grid gap-2 ${images.length === 1 ? 'grid-cols-1 max-w-xl' : 'grid-cols-2 sm:grid-cols-3 max-w-2xl'}`}>
      {#each images as img (img.id)}
        <button
          type="button"
          onclick={() => onOpenLightbox(img, item)}
          class="group/img relative rounded-lg overflow-hidden border border-white/[0.07] bg-black/30 text-left cursor-zoom-in"
        >
          <img
            src={img.thumb_url || img.content_url}
            alt={img.filename}
            loading="lazy"
            class={`w-full object-cover transition duration-150 group-hover/img:scale-[1.01] ${
              images.length === 1 ? 'max-h-[420px]' : 'h-44'
            }`}
          />
          <div class="absolute bottom-1.5 right-1.5 opacity-0 group-hover/img:opacity-100 transition font-mono-meta text-[10px] px-1.5 py-0.5 rounded bg-black/75 text-white/90">
            {#if img.width && img.height}{img.width}×{img.height} · {/if}{formatBytes(img.size_bytes)}
          </div>
        </button>
      {/each}
    </div>
  {/if}

  <!-- Videos (HTTP Range streaming, zero compression) -->
  {#if videos.length > 0}
    <div class="mt-2.5 space-y-2 max-w-2xl">
      {#each videos as vid (vid.id)}
        <div class="rounded-lg overflow-hidden border border-white/[0.07] bg-black/50">
          {#if vid.source_offline}
            <div class="p-4 text-xs text-amber-300 font-mono-meta">
              Linked source offline: {vid.linked_path}
            </div>
          {:else}
            <!-- svelte-ignore a11y_media_has_caption -->
            <video
              src={vid.content_url}
              poster={vid.thumb_url}
              controls
              preload="metadata"
              class="w-full max-h-[440px] bg-black"
            ></video>
          {/if}
          <div class="px-3 py-1.5 bg-[#11141c] flex items-center justify-between text-[11px] font-mono-meta text-[#7d859a]">
            <span class="truncate">{vid.filename}</span>
            <div class="flex items-center gap-2.5 shrink-0">
              {#if vid.duration_ms}<span>{formatDuration(vid.duration_ms)}</span>{/if}
              <span>{formatBytes(vid.size_bytes)}</span>
              <a href={`${vid.content_url}?download=1`} download={vid.filename} class="text-[#8a98ff] hover:underline">
                Download
              </a>
            </div>
          </div>
        </div>
      {/each}
    </div>
  {/if}

  <!-- Audio Waveform Players -->
  {#if audios.length > 0}
    <div class="mt-2.5 space-y-2">
      {#each audios as aud (aud.id)}
        <AudioPlayer attachment={aud} />
      {/each}
    </div>
  {/if}

  <!-- Generic Documents / Files -->
  {#if files.length > 0}
    <div class="mt-2.5 flex flex-wrap gap-2">
      {#each files as f (f.id)}
        <a
          href={f.source_offline ? undefined : `${f.content_url}?download=1`}
          download={f.filename}
          class={`flex items-center gap-2.5 px-3 py-2 rounded-lg border transition max-w-md ${
            f.source_offline
              ? 'border-amber-500/30 bg-amber-500/10 text-amber-200 cursor-not-allowed'
              : 'border-white/[0.08] bg-[#11141c] hover:border-[#7c8aff]/40 text-[#e4e7f0]'
          }`}
        >
          <span class="text-base opacity-80">📄</span>
          <div class="min-w-0">
            <div class="text-xs font-medium truncate">{f.filename}</div>
            <div class="font-mono-meta text-[10px] text-[#788096]">
              {formatBytes(f.size_bytes)}
              {#if f.storage_mode === 'linked'}
                · linked {f.source_offline ? '(offline)' : ''}
              {:else if f.storage_mode === 'cow_clone'}
                · CoW
              {/if}
            </div>
          </div>
        </a>
      {/each}
    </div>
  {/if}

  <!-- Cross-channel Item References (Agent / User Collections!) -->
  {#if item.refs && item.refs.length > 0}
    <div class="mt-2.5 space-y-1.5 border-l-2 border-[#7c8aff]/40 pl-3">
      {#each item.refs as ref (ref.target_item_id)}
        {#if ref.target}
          <div class="rounded-lg border border-white/[0.07] bg-[#10131b] p-2.5 flex items-start gap-3">
            {#if ref.target.attachments?.[0]?.kind === 'image'}
              <button
                type="button"
                onclick={() => onOpenLightbox(ref.target!.attachments![0], ref.target!)}
                class="w-14 h-14 rounded-md overflow-hidden shrink-0 bg-black/40 cursor-zoom-in"
              >
                <img
                  src={ref.target.attachments[0].thumb_url || ref.target.attachments[0].content_url}
                  alt=""
                  class="w-full h-full object-cover"
                />
              </button>
            {/if}
            <div class="min-w-0 flex-1">
              <div class="flex items-center gap-2 text-[10px] font-mono-meta text-[#7b8399] mb-0.5">
                <button
                  type="button"
                  onclick={() => onJumpChannel(ref.target!.channel_slug || '')}
                  class="text-[#919dff] hover:underline cursor-pointer"
                >
                  #{ref.target.channel_slug}
                </button>
                <span>{formatTimeShort(ref.target.created_at)}</span>
              </div>
              {#if ref.target.body}
                <div class="text-xs text-[#d6dae6] line-clamp-2">{ref.target.body}</div>
              {/if}
              {#if ref.target.attachments && ref.target.attachments.length > 0}
                <div class="mt-1 font-mono-meta text-[10px] text-[#7a8296]">
                  {ref.target.attachments.map((a) => a.filename).join(', ')}
                </div>
              {/if}
            </div>
          </div>
        {/if}
      {/each}
    </div>
  {/if}

  <!-- Footer: tags + inline tag input + reply thread count -->
  {#if (item.tags && item.tags.length > 0) || addingTag || (item.reply_count && item.reply_count > 0)}
    <div class="mt-2 flex items-center flex-wrap gap-1.5">
      {#each item.tags ?? [] as tg (tg.id)}
        <span class="inline-flex items-center gap-1 font-mono-meta text-[11px] px-1.5 py-0.5 rounded bg-white/[0.045] text-[#9aa3ba]">
          <button type="button" onclick={() => onClickTag(tg.name)} class="hover:text-white cursor-pointer">
            #{tg.name}
          </button>
          {#if !item._queued}
            <button
              type="button"
              onclick={() => onRemoveTag(item, tg.name)}
              class="text-[#626a7d] hover:text-rose-400 cursor-pointer"
              aria-label={`Remove tag ${tg.name}`}
            >
              ×
            </button>
          {/if}
        </span>
      {/each}

      {#if addingTag}
        <form onsubmit={submitTag} class="inline-flex items-center">
          <input
            bind:value={tagDraft}
            placeholder="add tag..."
            class="font-mono-meta text-[11px] w-24 px-1.5 py-0.5 rounded bg-[#0c0e13] border border-[#7c8aff]/50 text-white outline-none"
          />
        </form>
      {/if}

      {#if item.reply_count && item.reply_count > 0}
        <button
          type="button"
          onclick={() => onOpenThread(item)}
          class="ml-auto font-mono-meta text-[11px] px-2 py-0.5 rounded-md bg-[#7c8aff]/14 hover:bg-[#7c8aff]/24 text-[#aeb7ff] transition cursor-pointer"
        >
          ↳ {item.reply_count} {item.reply_count === 1 ? 'reply' : 'replies'}
        </button>
      {/if}
    </div>
  {/if}
</article>
