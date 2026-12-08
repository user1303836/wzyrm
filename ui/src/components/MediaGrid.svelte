<script lang="ts">
  import type { Attachment, Item } from '../lib/types';
  import { formatBytes, formatDuration } from '../lib/format';

  let {
    items,
    onOpenLightbox,
    onJumpChannel
  }: {
    items: Item[];
    onOpenLightbox: (att: Attachment, item: Item) => void;
    onJumpChannel: (slug: string) => void;
  } = $props();

  type GridTile =
    | { kind: 'attachment'; key: string; att: Attachment; item: Item }
    | { kind: 'link'; key: string; item: Item; title: string; domain: string; url: string; imageUrl?: string }
    | { kind: 'note'; key: string; item: Item };

  const tiles = $derived.by(() => {
    const out: GridTile[] = [];
    for (const item of items) {
      if (item.attachments && item.attachments.length > 0) {
        for (const att of item.attachments) {
          out.push({ kind: 'attachment', key: `${item.id}-${att.id}`, att, item });
        }
      } else if (item.links && item.links.length > 0) {
        const lk = item.links[0];
        out.push({
          kind: 'link',
          key: `${item.id}-${lk.id}`,
          item,
          title: lk.title || lk.domain || lk.url,
          domain: lk.domain,
          url: lk.canonical_url || lk.url,
          imageUrl: lk.image_url
        });
      } else if (item.body) {
        out.push({ kind: 'note', key: item.id, item });
      }
    }
    return out;
  });
</script>

<div class="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5 gap-3">
  {#each tiles as tile (tile.key)}
    {#if tile.kind === 'attachment'}
      {#if tile.att.kind === 'image' || tile.att.kind === 'video'}
        <div class="group relative aspect-square rounded-xl overflow-hidden border border-white/[0.07] bg-[#141720]">
          <button
            type="button"
            onclick={() => onOpenLightbox(tile.att, tile.item)}
            class="w-full h-full block cursor-zoom-in"
          >
            {#if tile.att.kind === 'image'}
              <img
                src={tile.att.thumb_url || tile.att.content_url}
                alt={tile.att.filename}
                loading="lazy"
                class="w-full h-full object-cover transition duration-200 group-hover:scale-[1.03]"
              />
            {:else if tile.att.thumb_url}
              <img
                src={tile.att.thumb_url}
                alt={tile.att.filename}
                loading="lazy"
                class="w-full h-full object-cover transition duration-200 group-hover:scale-[1.03]"
              />
            {:else}
              <div class="w-full h-full flex flex-col items-center justify-center bg-[#12151f] text-[#7c8499] p-3">
                <span class="text-2xl mb-1">▶</span>
                <span class="text-[11px] truncate max-w-full">{tile.att.filename}</span>
              </div>
            {/if}
          </button>

          {#if tile.att.kind === 'video'}
            <div class="pointer-events-none absolute top-2 right-2 font-mono-meta text-[10px] px-1.5 py-0.5 rounded bg-black/75 text-white flex items-center gap-1">
              <span>▶</span>
              {#if tile.att.duration_ms}<span>{formatDuration(tile.att.duration_ms)}</span>{/if}
            </div>
          {/if}

          <div class="absolute inset-x-0 bottom-0 p-2 bg-gradient-to-t from-black/85 via-black/45 to-transparent opacity-0 group-hover:opacity-100 transition flex items-center justify-between gap-1">
            {#if tile.item.channel_slug}
              <button
                type="button"
                onclick={() => onJumpChannel(tile.item.channel_slug!)}
                class="font-mono-meta text-[10px] px-1.5 py-0.5 rounded bg-black/60 text-[#c4cbff] hover:text-white cursor-pointer"
              >
                #{tile.item.channel_slug}
              </button>
            {/if}
            <span class="font-mono-meta text-[10px] text-white/75">{formatBytes(tile.att.size_bytes)}</span>
          </div>
        </div>
      {:else}
        <a
          href={`${tile.att.content_url}?download=1`}
          download={tile.att.filename}
          class="aspect-square rounded-xl border border-white/[0.07] bg-[#141720] hover:border-[#7c8aff]/40 p-3 flex flex-col justify-between transition"
        >
          <div class="flex items-center justify-between text-[10px] font-mono-meta text-[#7b8399]">
            <span class="uppercase">{tile.att.kind}</span>
            {#if tile.item.channel_slug}<span>#{tile.item.channel_slug}</span>{/if}
          </div>
          <div class="my-auto text-center">
            <div class="text-2xl mb-1.5">{tile.att.kind === 'audio' ? '♫' : '📄'}</div>
            <div class="text-xs font-medium text-[#e4e7f0] line-clamp-2 break-all">{tile.att.filename}</div>
          </div>
          <div class="font-mono-meta text-[10px] text-[#6d7589] flex justify-between">
            <span>{formatBytes(tile.att.size_bytes)}</span>
            {#if tile.att.duration_ms}<span>{formatDuration(tile.att.duration_ms)}</span>{/if}
          </div>
        </a>
      {/if}
    {:else if tile.kind === 'link'}
      <a
        href={tile.url}
        target="_blank"
        rel="noopener noreferrer"
        class="aspect-square rounded-xl overflow-hidden border border-white/[0.07] bg-[#141720] hover:border-[#7c8aff]/40 flex flex-col transition"
      >
        {#if tile.imageUrl}
          <div class="h-1/2 bg-black/30 overflow-hidden">
            <img src={tile.imageUrl} alt={tile.title} loading="lazy" class="w-full h-full object-cover" />
          </div>
        {/if}
        <div class="p-3 flex-1 flex flex-col justify-between min-h-0">
          <div class="text-xs font-medium text-[#eceef4] line-clamp-3">{tile.title}</div>
          <div class="font-mono-meta text-[10px] text-[#7a8296] flex items-center justify-between gap-1">
            <span class="truncate">{tile.domain}</span>
            {#if tile.item.channel_slug}<span>#{tile.item.channel_slug}</span>{/if}
          </div>
        </div>
      </a>
    {:else}
      <button
        type="button"
        onclick={() => tile.item.channel_slug && onJumpChannel(tile.item.channel_slug)}
        class="aspect-square rounded-xl border border-white/[0.07] bg-[#141720] hover:border-[#7c8aff]/40 p-3 text-left flex flex-col justify-between transition cursor-pointer"
      >
        <div class="text-xs text-[#dce0ec] line-clamp-6 whitespace-pre-wrap break-words">{tile.item.body}</div>
        <div class="font-mono-meta text-[10px] text-[#757d92]">#{tile.item.channel_slug}</div>
      </button>
    {/if}
  {/each}
</div>
