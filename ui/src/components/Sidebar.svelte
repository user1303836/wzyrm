<script lang="ts">
  import type { Category, Channel, GlobalLens, NavTarget, Tag } from '../lib/types';
  import { formatTTL } from '../lib/format';

  let {
    categories,
    channels,
    tags,
    activeNav,
    wsConnected,
    offlineCount,
    mobileOpen = false,
    onSelect,
    onOpenSearch,
    onOpenSettings,
    onCreateChannel,
    onCreateCategory,
    onToggleCategory,
    onDropItemOnChannel,
    onCloseMobile
  }: {
    categories: Category[];
    channels: Channel[];
    tags: Tag[];
    activeNav: NavTarget;
    wsConnected: boolean;
    offlineCount: number;
    mobileOpen?: boolean;
    onSelect: (nav: NavTarget) => void;
    onOpenSearch: () => void;
    onOpenSettings: () => void;
    onCreateChannel: (name: string, icon: string, categoryId: string | null) => Promise<void>;
    onCreateCategory: (name: string) => Promise<void>;
    onToggleCategory: (cat: Category) => Promise<void>;
    onDropItemOnChannel: (itemId: string, channelSlug: string) => Promise<void>;
    onCloseMobile: () => void;
  } = $props();

  let dragOverSlug = $state<string | null>(null);
  let showNewChannel = $state(false);
  let newChanName = $state('');
  let newChanIcon = $state('');
  let newChanCategory = $state<string>('');
  let showNewCategory = $state(false);
  let newCatName = $state('');
  let tagsExpanded = $state(false);

  const lenses: { id: GlobalLens; label: string; icon: string }[] = [
    { id: 'everything', label: 'Everything', icon: '◈' },
    { id: 'media', label: 'Media', icon: '▦' },
    { id: 'audio', label: 'Audio', icon: '♫' },
    { id: 'link', label: 'Links', icon: '↗' },
    { id: 'file', label: 'Files', icon: '◫' },
    { id: 'pinned', label: 'Pinned', icon: '★' }
  ];

  const scratchpad = $derived(channels.find((c) => c.kind === 'scratchpad'));
  const uncategorized = $derived(
    channels.filter((c) => c.kind !== 'scratchpad' && !c.category_id)
  );
  const channelsByCategory = $derived(
    categories.map((cat) => ({
      cat,
      channels: channels.filter((c) => c.category_id === cat.id && c.kind !== 'scratchpad')
    }))
  );

  function isLensActive(l: GlobalLens): boolean {
    return activeNav.kind === 'lens' && activeNav.lens === l;
  }

  function isChannelActive(slug: string, threadId?: string | null): boolean {
    if (activeNav.kind !== 'channel') return false;
    if (activeNav.slug !== slug) return false;
    return (activeNav.threadId ?? null) === (threadId ?? null);
  }

  async function submitChannel(e: SubmitEvent) {
    e.preventDefault();
    const name = newChanName.trim();
    if (!name) return;
    await onCreateChannel(name, newChanIcon.trim(), newChanCategory || null);
    newChanName = '';
    newChanIcon = '';
    newChanCategory = '';
    showNewChannel = false;
  }

  async function submitCategory(e: SubmitEvent) {
    e.preventDefault();
    const name = newCatName.trim();
    if (!name) return;
    await onCreateCategory(name);
    newCatName = '';
    showNewCategory = false;
  }

  function handleChannelDragOver(e: DragEvent, slug: string) {
    if (e.dataTransfer?.types.includes('application/x-wzyrm-item')) {
      e.preventDefault();
      dragOverSlug = slug;
    }
  }

  async function handleChannelDrop(e: DragEvent, slug: string) {
    dragOverSlug = null;
    const itemId = e.dataTransfer?.getData('application/x-wzyrm-item');
    if (itemId) {
      e.preventDefault();
      await onDropItemOnChannel(itemId, slug);
    }
  }
</script>

{#if mobileOpen}
  <button
    type="button"
    aria-label="Close sidebar"
    onclick={onCloseMobile}
    class="fixed inset-0 bg-black/60 backdrop-blur-xs z-30 md:hidden"
  ></button>
{/if}

<aside
  class={`fixed md:static inset-y-0 left-0 z-40 w-[252px] shrink-0 bg-[#0b0c0f] border-r border-white/[0.065] flex flex-col transition-transform duration-150 ${
    mobileOpen ? 'translate-x-0' : '-translate-x-full md:translate-x-0'
  }`}
>
  <!-- Top brand + connection status -->
  <div class="h-12 px-3.5 flex items-center justify-between border-b border-white/[0.06] shrink-0">
    <div class="flex items-center gap-2">
      <div class="w-5 h-5 rounded-md bg-[#7c8aff]/20 border border-[#7c8aff]/35 flex items-center justify-center text-[11px] font-bold text-[#a6b1ff]">
        w
      </div>
      <span class="font-semibold tracking-tight text-sm text-[#f0f2f7]">wzyrm</span>
      <span
        class={`w-1.5 h-1.5 rounded-full ${wsConnected ? 'bg-emerald-400' : 'bg-amber-400 animate-pulse'}`}
        title={wsConnected ? 'Connected live' : 'Offline / reconnecting'}
      ></span>
    </div>

    <div class="flex items-center gap-1">
      {#if offlineCount > 0}
        <span
          class="font-mono-meta text-[10px] px-1.5 py-0.5 rounded bg-amber-500/15 text-amber-300 border border-amber-500/25"
          title="Queued offline drops"
        >
          {offlineCount} queued
        </span>
      {/if}
      <button
        type="button"
        onclick={onOpenSettings}
        class="p-1.5 rounded-md text-[#788095] hover:text-[#eceef4] hover:bg-white/[0.06] transition cursor-pointer"
        title="Settings & API Tokens"
      >
        <svg class="w-4 h-4" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8">
          <circle cx="12" cy="12" r="3" />
          <path d="M19.4 15a1.65 1.65 0 00.33 1.82l.06.06a2 2 0 11-2.83 2.83l-.06-.06a1.65 1.65 0 00-1.82-.33 1.65 1.65 0 00-1 1.51V21a2 2 0 11-4 0v-.09a1.65 1.65 0 00-1-1.51 1.65 1.65 0 00-1.82.33l-.06.06a2 2 0 11-2.83-2.83l.06-.06a1.65 1.65 0 00.33-1.82 1.65 1.65 0 00-1.51-1H3a2 2 0 110-4h.09a1.65 1.65 0 001.51-1 1.65 1.65 0 00-.33-1.82l-.06-.06a2 2 0 112.83-2.83l.06.06a1.65 1.65 0 001.82.33H9a1.65 1.65 0 001-1.51V3a2 2 0 114 0v.09a1.65 1.65 0 001 1.51 1.65 1.65 0 001.82-.33l.06-.06a2 2 0 112.83 2.83l-.06.06a1.65 1.65 0 00-.33 1.82V9c.26.6.85 1 1.51 1H21a2 2 0 110 4h-.09c-.66 0-1.25.4-1.51 1z" />
        </svg>
      </button>
    </div>
  </div>

  <!-- Cmd+K Search Trigger -->
  <div class="p-2.5">
    <button
      type="button"
      onclick={onOpenSearch}
      class="w-full px-2.5 py-1.5 rounded-lg bg-[#141720] hover:bg-[#191d28] border border-white/[0.07] text-xs text-[#7c8499] flex items-center justify-between transition cursor-pointer"
    >
      <span class="flex items-center gap-2">
        <svg class="w-3.5 h-3.5" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2">
          <circle cx="11" cy="11" r="7" />
          <path d="M20 20l-3.5-3.5" />
        </svg>
        Search everything...
      </span>
      <kbd class="font-mono-meta text-[10px] px-1.5 py-0.5 rounded bg-white/[0.06] text-[#9aa2b5]">⌘K</kbd>
    </button>
  </div>

  <!-- Scrollable navigation -->
  <div class="flex-1 overflow-y-auto px-2 pb-4 space-y-4">
    <!-- Global Lenses -->
    <div class="grid grid-cols-2 gap-1">
      {#each lenses as l}
        <button
          type="button"
          onclick={() => {
            onSelect({ kind: 'lens', lens: l.id });
            onCloseMobile();
          }}
          class={`px-2.5 py-1.5 rounded-md text-xs font-medium flex items-center gap-1.5 transition cursor-pointer ${
            isLensActive(l.id)
              ? 'bg-[#7c8aff]/18 text-[#c7ceff] border border-[#7c8aff]/30'
              : 'text-[#8c93a6] hover:text-[#e4e7f0] hover:bg-white/[0.04] border border-transparent'
          }`}
        >
          <span class="text-[11px] opacity-80">{l.icon}</span>
          <span>{l.label}</span>
        </button>
      {/each}
    </div>

    <!-- Scratchpad #_ -->
    {#if scratchpad}
      <div>
        <button
          type="button"
          onclick={() => {
            onSelect({ kind: 'channel', slug: scratchpad.slug });
            onCloseMobile();
          }}
          ondragover={(e) => handleChannelDragOver(e, scratchpad.slug)}
          ondragleave={() => (dragOverSlug = null)}
          ondrop={(e) => handleChannelDrop(e, scratchpad.slug)}
          class={`w-full px-2.5 py-1.5 rounded-md text-xs flex items-center justify-between transition cursor-pointer ${
            dragOverSlug === scratchpad.slug
              ? 'bg-[#7c8aff]/30 ring-1 ring-[#7c8aff]'
              : isChannelActive(scratchpad.slug)
                ? 'bg-white/[0.09] text-[#f2f4fa] font-medium'
                : 'text-[#9ea5b8] hover:text-[#eceef4] hover:bg-white/[0.04]'
          }`}
        >
          <span class="flex items-center gap-2 truncate">
            <span class="text-[#7c8aff] font-mono-meta">#</span>
            <span>{scratchpad.icon ? `${scratchpad.icon} ` : ''}{scratchpad.name}</span>
          </span>
          <span class="flex items-center gap-1.5 font-mono-meta text-[10px] text-[#6c7387]">
            {#if scratchpad.default_ttl_sec}
              <span class="px-1 rounded bg-white/[0.05]">{formatTTL(scratchpad.default_ttl_sec)}</span>
            {/if}
            <span>{scratchpad.item_count}</span>
          </span>
        </button>
      </div>
    {/if}

    <!-- Channels header -->
    <div>
      <div class="px-2 mb-1 flex items-center justify-between">
        <span class="text-[10px] font-semibold uppercase tracking-wider text-[#5f6678]">Channels</span>
        <div class="flex items-center gap-1">
          <button
            type="button"
            onclick={() => (showNewCategory = !showNewCategory)}
            class="text-[11px] px-1 rounded text-[#6f778c] hover:text-[#e4e7f0] hover:bg-white/[0.06] cursor-pointer"
            title="New category"
          >
            📁+
          </button>
          <button
            type="button"
            onclick={() => (showNewChannel = !showNewChannel)}
            class="text-sm leading-none px-1.5 py-0.5 rounded text-[#6f778c] hover:text-[#e4e7f0] hover:bg-white/[0.06] cursor-pointer"
            title="New channel"
          >
            +
          </button>
        </div>
      </div>

      {#if showNewChannel}
        <form onsubmit={submitChannel} class="mb-2 p-2 rounded-lg bg-[#141720] border border-white/[0.08] space-y-1.5">
          <div class="flex gap-1.5">
            <input
              bind:value={newChanIcon}
              placeholder="🔖"
              class="w-10 px-1.5 py-1 rounded bg-[#0c0e13] border border-white/[0.08] text-xs text-center outline-none focus:border-[#7c8aff]"
            />
            <input
              bind:value={newChanName}
              placeholder="channel-name"
              required
              class="flex-1 min-w-0 px-2 py-1 rounded bg-[#0c0e13] border border-white/[0.08] text-xs text-[#eceef4] outline-none focus:border-[#7c8aff]"
            />
          </div>
          {#if categories.length > 0}
            <select
              bind:value={newChanCategory}
              class="w-full px-2 py-1 rounded bg-[#0c0e13] border border-white/[0.08] text-[11px] text-[#b4bac9] outline-none"
            >
              <option value="">No category</option>
              {#each categories as cat}
                <option value={cat.id}>{cat.name}</option>
              {/each}
            </select>
          {/if}
          <div class="flex justify-end gap-1.5">
            <button type="button" onclick={() => (showNewChannel = false)} class="text-[11px] px-2 py-0.5 text-[#7f879b] hover:text-white cursor-pointer">
              Cancel
            </button>
            <button type="submit" class="text-[11px] px-2.5 py-0.5 rounded bg-[#7c8aff] text-[#0b0c0f] font-medium cursor-pointer">
              Add
            </button>
          </div>
        </form>
      {/if}

      {#if showNewCategory}
        <form onsubmit={submitCategory} class="mb-2 p-2 rounded-lg bg-[#141720] border border-white/[0.08] space-y-1.5">
          <input
            bind:value={newCatName}
            placeholder="Category name (e.g. projects)"
            required
            class="w-full px-2 py-1 rounded bg-[#0c0e13] border border-white/[0.08] text-xs text-[#eceef4] outline-none focus:border-[#7c8aff]"
          />
          <div class="flex justify-end gap-1.5">
            <button type="button" onclick={() => (showNewCategory = false)} class="text-[11px] px-2 py-0.5 text-[#7f879b] cursor-pointer">
              Cancel
            </button>
            <button type="submit" class="text-[11px] px-2.5 py-0.5 rounded bg-[#7c8aff] text-[#0b0c0f] font-medium cursor-pointer">
              Create
            </button>
          </div>
        </form>
      {/if}

      <div class="space-y-0.5">
        {#each uncategorized as ch (ch.id)}
          <div>
            <button
              type="button"
              onclick={() => {
                onSelect({ kind: 'channel', slug: ch.slug });
                onCloseMobile();
              }}
              ondragover={(e) => handleChannelDragOver(e, ch.slug)}
              ondragleave={() => (dragOverSlug = null)}
              ondrop={(e) => handleChannelDrop(e, ch.slug)}
              class={`w-full px-2.5 py-1.5 rounded-md text-[13px] flex items-center justify-between transition cursor-pointer ${
                dragOverSlug === ch.slug
                  ? 'bg-[#7c8aff]/30 ring-1 ring-[#7c8aff]'
                  : isChannelActive(ch.slug)
                    ? 'bg-white/[0.09] text-[#f2f4fa] font-medium'
                    : 'text-[#9aa1b4] hover:text-[#eceef4] hover:bg-white/[0.04]'
              }`}
            >
              <span class="flex items-center gap-1.5 truncate">
                <span class="text-[#5d6478] font-mono-meta text-xs">#</span>
                {#if ch.icon}<span class="text-xs">{ch.icon}</span>{/if}
                <span class="truncate">{ch.name}</span>
              </span>
              {#if ch.item_count > 0}
                <span class="font-mono-meta text-[10px] text-[#5e6578]">{ch.item_count}</span>
              {/if}
            </button>

            {#if ch.threads && ch.threads.length > 0}
              <div class="ml-4 pl-2 border-l border-white/[0.07] mt-0.5 space-y-0.5">
                {#each ch.threads as th (th.id)}
                  <button
                    type="button"
                    onclick={() => {
                      onSelect({ kind: 'channel', slug: ch.slug, threadId: th.id });
                      onCloseMobile();
                    }}
                    class={`w-full px-2 py-1 rounded text-xs flex items-center justify-between transition cursor-pointer ${
                      isChannelActive(ch.slug, th.id)
                        ? 'bg-[#7c8aff]/18 text-[#d0d6ff] font-medium'
                        : 'text-[#838b9f] hover:text-[#e4e7f0] hover:bg-white/[0.04]'
                    }`}
                  >
                    <span class="truncate">{th.icon ? `${th.icon} ` : ''}{th.title}</span>
                    {#if th.item_count > 0}
                      <span class="font-mono-meta text-[10px] text-[#5e6578]">{th.item_count}</span>
                    {/if}
                  </button>
                {/each}
              </div>
            {/if}
          </div>
        {/each}
      </div>

      <!-- Categorized channels -->
      {#each channelsByCategory as group (group.cat.id)}
        <div class="mt-3">
          <button
            type="button"
            onclick={() => onToggleCategory(group.cat)}
            class="w-full px-2 py-1 flex items-center gap-1.5 text-[10px] font-semibold uppercase tracking-wider text-[#666e82] hover:text-[#b4bac9] cursor-pointer"
          >
            <span class="text-[9px]">{group.cat.collapsed ? '▸' : '▾'}</span>
            <span>{group.cat.name}</span>
          </button>
          {#if !group.cat.collapsed}
            <div class="space-y-0.5 mt-0.5">
              {#each group.channels as ch (ch.id)}
                <button
                  type="button"
                  onclick={() => {
                    onSelect({ kind: 'channel', slug: ch.slug });
                    onCloseMobile();
                  }}
                  ondragover={(e) => handleChannelDragOver(e, ch.slug)}
                  ondragleave={() => (dragOverSlug = null)}
                  ondrop={(e) => handleChannelDrop(e, ch.slug)}
                  class={`w-full px-2.5 py-1.5 rounded-md text-[13px] flex items-center justify-between transition cursor-pointer ${
                    dragOverSlug === ch.slug
                      ? 'bg-[#7c8aff]/30 ring-1 ring-[#7c8aff]'
                      : isChannelActive(ch.slug)
                        ? 'bg-white/[0.09] text-[#f2f4fa] font-medium'
                        : 'text-[#9aa1b4] hover:text-[#eceef4] hover:bg-white/[0.04]'
                  }`}
                >
                  <span class="flex items-center gap-1.5 truncate">
                    <span class="text-[#5d6478] font-mono-meta text-xs">#</span>
                    {#if ch.icon}<span class="text-xs">{ch.icon}</span>{/if}
                    <span class="truncate">{ch.name}</span>
                  </span>
                  {#if ch.item_count > 0}
                    <span class="font-mono-meta text-[10px] text-[#5e6578]">{ch.item_count}</span>
                  {/if}
                </button>
              {/each}
            </div>
          {/if}
        </div>
      {/each}
    </div>

    <!-- Tags -->
    {#if tags.length > 0}
      <div>
        <button
          type="button"
          onclick={() => (tagsExpanded = !tagsExpanded)}
          class="w-full px-2 mb-1.5 flex items-center justify-between text-[10px] font-semibold uppercase tracking-wider text-[#5f6678] hover:text-[#9ea5b8] cursor-pointer"
        >
          <span>Tags ({tags.length})</span>
          <span>{tagsExpanded ? '▾' : '▸'}</span>
        </button>
        {#if tagsExpanded || tags.length <= 12}
          <div class="flex flex-wrap gap-1 px-1.5">
            {#each tags.slice(0, tagsExpanded ? 60 : 12) as tg (tg.id)}
              <button
                type="button"
                onclick={() => {
                  onSelect({ kind: 'tag', tag: tg.name });
                  onCloseMobile();
                }}
                class={`font-mono-meta text-[11px] px-1.5 py-0.5 rounded transition cursor-pointer ${
                  activeNav.kind === 'tag' && activeNav.tag === tg.name
                    ? 'bg-[#7c8aff]/25 text-[#d1d7ff] border border-[#7c8aff]/40'
                    : 'bg-white/[0.04] text-[#8d95a8] hover:bg-white/[0.08] hover:text-[#eceef4]'
                }`}
              >
                #{tg.name}
              </button>
            {/each}
          </div>
        {/if}
      </div>
    {/if}
  </div>
</aside>
