<script lang="ts">
  import type { Channel, Item } from '../lib/types';
  import { searchItems } from '../lib/api';
  import { formatTimeShort } from '../lib/format';

  let {
    open,
    channels,
    onClose,
    onSelectChannel,
    onSelectItem
  }: {
    open: boolean;
    channels: Channel[];
    onClose: () => void;
    onSelectChannel: (slug: string) => void;
    onSelectItem: (item: Item) => void;
  } = $props();

  let query = $state('');
  let results = $state<Item[]>([]);
  let loading = $state(false);
  let selectedIdx = $state(0);
  let inputEl: HTMLInputElement | undefined = $state();
  let debounceTimer: ReturnType<typeof setTimeout> | null = null;

  const quickChips = ['type:image', 'type:video', 'type:audio', 'type:link', 'pinned:true'];

  const matchingChannels = $derived(
    query.trim() && !query.includes(':')
      ? channels.filter(
          (c) =>
            c.slug.toLowerCase().includes(query.trim().toLowerCase()) ||
            c.name.toLowerCase().includes(query.trim().toLowerCase())
        ).slice(0, 4)
      : []
  );

  $effect(() => {
    if (open) {
      setTimeout(() => inputEl?.focus(), 10);
    } else {
      query = '';
      results = [];
      selectedIdx = 0;
    }
  });

  $effect(() => {
    const q = query.trim();
    if (debounceTimer) clearTimeout(debounceTimer);
    if (!q) {
      results = [];
      loading = false;
      return;
    }
    loading = true;
    debounceTimer = setTimeout(async () => {
      try {
        results = await searchItems(q, 40);
        selectedIdx = 0;
      } catch {
        results = [];
      } finally {
        loading = false;
      }
    }, 140);
  });

  function appendChip(chip: string) {
    query = query.trim() ? `${query.trim()} ${chip} ` : `${chip} `;
    inputEl?.focus();
  }

  function handleKeydown(e: KeyboardEvent) {
    const total = matchingChannels.length + results.length;
    if (e.key === 'Escape') {
      e.preventDefault();
      onClose();
    } else if (e.key === 'ArrowDown' && total > 0) {
      e.preventDefault();
      selectedIdx = (selectedIdx + 1) % total;
    } else if (e.key === 'ArrowUp' && total > 0) {
      e.preventDefault();
      selectedIdx = (selectedIdx - 1 + total) % total;
    } else if (e.key === 'Enter' && total > 0) {
      e.preventDefault();
      if (selectedIdx < matchingChannels.length) {
        onSelectChannel(matchingChannels[selectedIdx].slug);
        onClose();
      } else {
        const it = results[selectedIdx - matchingChannels.length];
        if (it) {
          onSelectItem(it);
          onClose();
        }
      }
    }
  }
</script>

{#if open}
  <div
    class="fixed inset-0 z-50 bg-black/70 backdrop-blur-xs flex items-start justify-center pt-[10vh] px-4"
    role="dialog"
    aria-modal="true"
  >
    <button type="button" aria-label="Close" onclick={onClose} class="fixed inset-0 cursor-default"></button>

    <div class="relative z-10 w-full max-w-2xl rounded-2xl bg-[#12151e] border border-white/[0.12] shadow-2xl overflow-hidden flex flex-col max-h-[75vh]">
      <div class="p-3 border-b border-white/[0.07]">
        <div class="flex items-center gap-2.5">
          <svg class="w-4 h-4 text-[#7c8aff] shrink-0" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
            <circle cx="11" cy="11" r="7" />
            <path d="M20 20l-3.5-3.5" />
          </svg>
          <input
            bind:this={inputEl}
            bind:value={query}
            onkeydown={handleKeydown}
            placeholder="Search notes, filenames, links... (e.g. tacos type:image in:#inspo)"
            class="flex-1 bg-transparent outline-none text-sm text-[#f0f2f7] placeholder:text-[#61687b]"
          />
          <kbd class="font-mono-meta text-[10px] px-1.5 py-0.5 rounded bg-white/[0.06] text-[#8a92a6]">ESC</kbd>
        </div>

        <div class="mt-2 flex items-center flex-wrap gap-1.5">
          {#each quickChips as chip}
            <button
              type="button"
              onclick={() => appendChip(chip)}
              class="font-mono-meta text-[10px] px-1.5 py-0.5 rounded bg-white/[0.05] hover:bg-[#7c8aff]/20 text-[#9aa2b6] hover:text-[#d0d6ff] transition cursor-pointer"
            >
              +{chip}
            </button>
          {/each}
        </div>
      </div>

      <div class="overflow-y-auto flex-1 p-2 space-y-1">
        {#if matchingChannels.length > 0}
          <div class="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-[#62697d]">
            Channels
          </div>
          {#each matchingChannels as ch, idx}
            <button
              type="button"
              onclick={() => {
                onSelectChannel(ch.slug);
                onClose();
              }}
              class={`w-full px-3 py-2 rounded-lg text-left text-xs flex items-center justify-between cursor-pointer ${
                selectedIdx === idx ? 'bg-[#7c8aff]/20 text-white' : 'text-[#c4cad8] hover:bg-white/[0.05]'
              }`}
            >
              <span>#{ch.slug} {ch.icon}</span>
              <span class="font-mono-meta text-[10px] text-[#788095]">Jump to channel ↵</span>
            </button>
          {/each}
        {/if}

        {#if loading}
          <div class="py-8 text-center text-xs text-[#727a8f]">Searching...</div>
        {:else if query.trim() && results.length === 0 && matchingChannels.length === 0}
          <div class="py-8 text-center text-xs text-[#727a8f]">No matches for "{query}"</div>
        {:else if results.length > 0}
          <div class="px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-[#62697d]">
            Items ({results.length})
          </div>
          {#each results as it, rIdx (it.id)}
            {@const flatIdx = matchingChannels.length + rIdx}
            {@const previewImg = it.attachments?.find((a) => a.kind === 'image' || a.thumb_url) || null}
            <button
              type="button"
              onclick={() => {
                onSelectItem(it);
                onClose();
              }}
              class={`w-full px-3 py-2 rounded-lg text-left flex items-center gap-3 transition cursor-pointer ${
                selectedIdx === flatIdx ? 'bg-[#7c8aff]/20 text-white' : 'hover:bg-white/[0.05]'
              }`}
            >
              {#if previewImg}
                <img
                  src={previewImg.thumb_url || previewImg.content_url}
                  alt=""
                  class="w-10 h-10 rounded-md object-cover shrink-0 bg-black/40"
                />
              {/if}
              <div class="min-w-0 flex-1">
                <div class="text-xs text-[#e5e8f0] truncate">
                  {it.body || it.links?.[0]?.title || it.attachments?.[0]?.filename || '(item)'}
                </div>
                <div class="font-mono-meta text-[10px] text-[#7a8296] flex items-center gap-2 mt-0.5">
                  <span class="text-[#919dff]">#{it.channel_slug}</span>
                  <span>{formatTimeShort(it.created_at)}</span>
                  {#if it.attachments && it.attachments.length > 0}
                    <span>{it.attachments.map((a) => a.filename).join(', ')}</span>
                  {/if}
                </div>
              </div>
            </button>
          {/each}
        {:else}
          <div class="py-8 text-center text-xs text-[#697185]">
            Type to search across all channels, links, filenames, OCR text, and #tags.
          </div>
        {/if}
      </div>
    </div>
  </div>
{/if}
