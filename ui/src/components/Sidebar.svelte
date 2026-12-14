<script lang="ts">
  import { onMount, tick } from 'svelte';
  import type { Category, Channel, GlobalLens, NavTarget, SavedView, Tag } from '../lib/types';
  import { formatTTL } from '../lib/format';
  import { formatComboDisplay } from '../lib/hotkeys';
  import { subscribeChannelMoveDrag, type ChannelMoveDragState } from '../lib/dragPreview';
  import Icon, { type IconName } from './Icon.svelte';

  let {
    categories,
    channels,
    tags,
    savedViews = [],
    activeNav,
    collapsed = false,
    mobileOpen = false,
    tauriMac = false,
    quickFindCombo = 'Mod+K',
    settingsCombo = 'Mod+,',
    onSelect,
    onOpenSearch,
    onOpenAddDevice,
    onOpenSettings,
    onCreateChannel,
    onCreateCategory,
    onToggleCategory,
    onDeleteView,
    onDropItemOnChannel,
    onDropItemsOnChannel,
    onRenameChannel,
    onChannelContextMenu,
    onCloseMobile
  }: {
    categories: Category[];
    channels: Channel[];
    tags: Tag[];
    savedViews?: SavedView[];
    activeNav: NavTarget;
    collapsed?: boolean;
    mobileOpen?: boolean;
    tauriMac?: boolean;
    quickFindCombo?: string;
    settingsCombo?: string;
    onSelect: (nav: NavTarget) => void;
    onOpenSearch: () => void;
    onOpenAddDevice?: () => void;
    onOpenSettings: () => void;
    onCreateChannel: (name: string, icon: string, categoryId: string | null) => Promise<void>;
    onCreateCategory: (name: string) => Promise<void>;
    onToggleCategory: (cat: Category) => Promise<void>;
    onDeleteView?: (view: SavedView) => Promise<void>;
    onDropItemOnChannel: (itemId: string, channelSlug: string) => Promise<void>;
    onDropItemsOnChannel?: (itemIds: string[], channelSlug: string) => Promise<void>;
    onRenameChannel?: (channel: Channel, newName: string) => Promise<void>;
    onChannelContextMenu?: (e: MouseEvent, channel: Channel, startRename: () => void) => void;
    onCloseMobile: () => void;
  } = $props();

  let dragOverSlug = $state<string | null>(null);
  let pointerDrag = $state<ChannelMoveDragState>({
    active: false,
    sourceChannelSlug: null,
    hoveredSlug: null,
    hoveredValid: false
  });
  let showNewChannel = $state(false);
  let newChanName = $state('');
  let newChanCategory = $state<string>('');
  let showNewCategory = $state(false);
  let newCatName = $state('');
  let tagsExpanded = $state(false);
  let renamingChannelId = $state<string | null>(null);
  let renameDraft = $state('');
  let renameInputEl: HTMLInputElement | undefined = $state();

  async function startInlineRename(ch: Channel) {
    renamingChannelId = ch.id;
    renameDraft = ch.name;
    await tick();
    renameInputEl?.focus();
    renameInputEl?.select();
  }

  async function commitInlineRename(ch: Channel) {
    const next = renameDraft.trim();
    renamingChannelId = null;
    if (!next || next === ch.name || !onRenameChannel) return;
    await onRenameChannel(ch, next);
  }

  const lenses: { id: GlobalLens; label: string; icon: IconName }[] = [
    { id: 'everything', label: 'Everything', icon: 'layers' },
    { id: 'recent', label: 'Recent', icon: 'smartphone' },
    { id: 'media', label: 'Media', icon: 'image' },
    { id: 'audio', label: 'Audio', icon: 'music' },
    { id: 'link', label: 'Links', icon: 'link' },
    { id: 'file', label: 'Files', icon: 'file' },
    { id: 'pinned', label: 'Pinned', icon: 'pin' }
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

  function isViewActive(viewId: string): boolean {
    return activeNav.kind === 'view' && activeNav.view.id === viewId;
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
    await onCreateChannel(name, '', newChanCategory || null);
    newChanName = '';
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

  onMount(() => {
    return subscribeChannelMoveDrag((next) => {
      pointerDrag = next;
    });
  });

  function isValidDropHighlight(slug: string): boolean {
    if (dragOverSlug === slug) return true;
    return pointerDrag.active && pointerDrag.hoveredSlug === slug && pointerDrag.hoveredValid;
  }

  function isSameChannelHover(slug: string): boolean {
    return pointerDrag.active && pointerDrag.hoveredSlug === slug && !pointerDrag.hoveredValid;
  }

  function handleChannelDragOver(e: DragEvent, slug: string) {
    if (
      e.dataTransfer?.types.includes('application/x-wzyrm-item') ||
      e.dataTransfer?.types.includes('application/x-wzyrm-items')
    ) {
      e.preventDefault();
      dragOverSlug = slug;
    }
  }

  async function handleChannelDrop(e: DragEvent, slug: string) {
    dragOverSlug = null;
    const rawMulti = e.dataTransfer?.getData('application/x-wzyrm-items');
    if (rawMulti) {
      e.preventDefault();
      try {
        const ids = JSON.parse(rawMulti) as string[];
        if (Array.isArray(ids) && ids.length > 0) {
          if (onDropItemsOnChannel) {
            await onDropItemsOnChannel(ids, slug);
          } else {
            for (const id of ids) await onDropItemOnChannel(id, slug);
          }
          return;
        }
      } catch {}
    }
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
    class="fixed inset-0 bg-[var(--bg-overlay)] z-30 md:hidden"
  ></button>
{/if}

<aside
  data-wzyrm-part="rail"
  class={`fixed md:static inset-y-0 left-0 z-40 shrink-0 bg-[var(--bg-sidebar)] border-r border-[var(--border-hairline)] flex flex-col transition-transform duration-150 select-none ${
    mobileOpen ? 'translate-x-0 w-[240px]' : '-translate-x-full md:translate-x-0'
  } ${collapsed ? 'md:hidden' : 'md:w-[240px]'}`}
>
  <!-- macOS Tauri Overlay Titlebar safe strip -->
  {#if tauriMac}
    <div data-tauri-drag-region class="h-[var(--titlebar-height)] shrink-0 w-full"></div>
  {/if}

  <!-- Top brand row -->
  <div
    data-tauri-drag-region={tauriMac ? '' : undefined}
    class="h-11 px-3 flex items-center justify-between shrink-0"
  >
    <div class="flex items-center gap-2">
      <div class="w-6 h-6 rounded-[6px] bg-[var(--bg-canvas)] border border-[var(--border-subtle)] flex items-center justify-center shrink-0">
        <svg class="w-5 h-5 text-[var(--ink-primary)]" viewBox="0 0 128 128" aria-hidden="true">
          <path d="M91 30 C76 18, 55 15, 31 22 C51 24, 67 27, 79 34 Z" fill="currentColor" />
          <path d="M72 36 C56 29, 40 29, 23 37 C40 36, 53 38, 63 44 Z" fill="currentColor" />
          <path d="M112 38 C105 30, 94 28, 83 31 C68 35, 50 40, 35 48 C21 56, 19 68, 33 75 C46 82, 70 79, 82 85 C89 89, 86 96, 73 99 C57 103, 38 99, 20 87 C31 104, 54 112, 77 106 C97 101, 103 85, 88 74 C74 65, 49 67, 42 61 C36 57, 42 51, 56 47 C70 43, 85 44, 98 46 C105 45, 109 42, 112 38 Z M92.5 34.8 L100.5 37.6 L92.5 40.2 L89 37.4 Z" fill="currentColor" fill-rule="evenodd" />
          <path d="M96 49 C85 54, 72 56, 57 55 C71 60, 86 58, 98 51 Z" fill="currentColor" />
          <circle cx="57" cy="90" r="5" fill="var(--accent)" />
        </svg>
      </div>
      <span class="font-semibold tracking-[-0.015em] text-[14px] text-[var(--ink-primary)]">wzyrm</span>
    </div>

    <button
      type="button"
      onclick={onOpenSearch}
      class="p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
      title={`Quick Find (${formatComboDisplay(quickFindCombo)})`}
      aria-label="Quick Find"
    >
      <Icon name="search" size={16} />
    </button>
  </div>

  <!-- Quick Find Bar -->
  <div class="px-2 pb-2">
    <button
      type="button"
      onclick={onOpenSearch}
      class="w-full px-[7px] h-9 rounded-lg bg-[var(--bg-subtle)] hover:bg-[var(--bg-hover)] border border-[var(--border-hairline)] text-[12.5px] text-[var(--ink-muted)] flex items-center justify-between transition cursor-pointer"
    >
      <span class="flex items-center gap-3 truncate">
        <Icon name="search" size={16} />
        <span class="truncate">Quick Find...</span>
      </span>
      <kbd class="font-mono-meta text-[10.5px] font-medium px-1.5 py-0.5 rounded-sm bg-[var(--bg-canvas)] border border-[var(--border-hairline)] text-[var(--ink-muted)]">
        {formatComboDisplay(quickFindCombo)}
      </kbd>
    </button>
  </div>

  <!-- Scrollable navigation -->
  <div class="flex-1 overflow-y-auto px-2 pb-3 space-y-4">
    <!-- Global Lenses (Single-column calm vertical list) -->
    <nav aria-label="Views" class="space-y-0.5">
      {#each lenses as l}
        <button
          type="button"
          onclick={() => {
            onSelect({ kind: 'lens', lens: l.id });
            onCloseMobile();
          }}
          class={`w-full h-[30px] px-2 rounded-md text-[13px] flex items-center gap-3 transition cursor-pointer ${
            isLensActive(l.id)
              ? 'bg-[var(--bg-selected)] text-[var(--ink-primary)] font-medium'
              : 'text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)]'
          }`}
        >
          <Icon
            name={l.icon}
            size={16}
            class={isLensActive(l.id) ? 'text-[var(--ink-primary)]' : 'text-[var(--ink-muted)]'}
          />
          <span class="truncate">{l.label}</span>
        </button>
      {/each}
    </nav>

    {#if savedViews.length > 0}
      <div>
        <div class="px-2 mb-1 flex items-center justify-between">
          <span class="text-[11px] font-medium tracking-[0.01em] text-[var(--ink-muted)]">Views</span>
        </div>
        <div class="space-y-0.5">
          {#each savedViews as vw (vw.id)}
            <div
              class={`group/vw w-full h-[30px] pl-2 pr-1.5 rounded-md text-[13px] flex items-center justify-between gap-1 transition ${
                isViewActive(vw.id)
                  ? 'bg-[var(--bg-selected)] text-[var(--ink-primary)] font-medium'
                  : 'text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)]'
              }`}
            >
              <button
                type="button"
                onclick={() => {
                  onSelect({ kind: 'view', view: vw });
                  onCloseMobile();
                }}
                class="flex-1 min-w-0 flex items-center gap-2 text-left cursor-pointer"
                title={vw.query}
              >
                <Icon
                  name="bookmark"
                  size={16}
                  class={isViewActive(vw.id) ? 'text-[var(--ink-primary)]' : 'text-[var(--ink-muted)]'}
                />
                <span class="ml-1 truncate">{vw.name}</span>
              </button>
              {#if onDeleteView}
                <button
                  type="button"
                  onclick={() => onDeleteView(vw)}
                  class="opacity-0 group-hover/vw:opacity-100 focus:opacity-100 p-1 rounded-sm text-[var(--ink-muted)] hover:text-[var(--status-danger)] hover:bg-[var(--bg-canvas)] transition cursor-pointer shrink-0"
                  title="Remove saved view"
                  aria-label={`Remove view ${vw.name}`}
                >
                  <Icon name="x" size={11} />
                </button>
              {/if}
            </div>
          {/each}
        </div>
      </div>
    {/if}

    <!-- Scratchpad #_ -->
    {#if scratchpad}
      <div class="pt-1 border-t border-[var(--border-hairline)]">
        <button
          type="button"
          data-channel-drop-slug={scratchpad.slug}
          data-channel-drop-active={isValidDropHighlight(scratchpad.slug) ? 'true' : undefined}
          data-channel-drop-same={isSameChannelHover(scratchpad.slug) ? 'true' : undefined}
          title={scratchpad.default_ttl_sec
            ? `Scratchpad — temporary drops auto-expire after ${formatTTL(scratchpad.default_ttl_sec)}`
            : 'Scratchpad — temporary drops auto-expire after 14d'}
          oncontextmenu={(e) => onChannelContextMenu?.(e, scratchpad, () => startInlineRename(scratchpad))}
          onclick={() => {
            onSelect({ kind: 'channel', slug: scratchpad.slug });
            onCloseMobile();
          }}
          ondragover={(e) => handleChannelDragOver(e, scratchpad.slug)}
          ondragleave={() => (dragOverSlug = null)}
          ondrop={(e) => handleChannelDrop(e, scratchpad.slug)}
          class={`w-full h-[30px] px-2 rounded-md text-[13px] flex items-center justify-between gap-2 transition cursor-pointer ${
            isValidDropHighlight(scratchpad.slug)
              ? 'bg-[var(--accent-soft)] ring-1 ring-[var(--accent)] text-[var(--ink-primary)] font-medium'
              : isChannelActive(scratchpad.slug)
                ? 'bg-[var(--bg-selected)] text-[var(--ink-primary)] font-medium'
                : 'text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)]'
          }`}
        >
          <span class="flex items-center gap-3 truncate">
            <Icon name="inbox" size={16} class="text-[var(--ink-muted)]" />
            <span class="truncate">{scratchpad.name}</span>
          </span>
          <span class="flex items-center gap-1.5 shrink-0 font-mono-meta text-[11px] text-[var(--ink-muted)]">
            <span
              class="px-1 py-0.2 rounded-sm bg-[var(--bg-subtle)] text-[10px]"
              title={`Items in Scratchpad auto-expire after ${formatTTL(scratchpad.default_ttl_sec) || '14d'}`}
            >
              {formatTTL(scratchpad.default_ttl_sec) || '14d'}
            </span>
            <span>{scratchpad.item_count}</span>
          </span>
        </button>
      </div>
    {/if}

    <!-- Channels & Categories -->
    <div>
      <div class="px-2 mb-1 flex items-center justify-between">
        <span class="text-[11px] font-medium tracking-[0.01em] text-[var(--ink-muted)]">Channels</span>
        <div class="flex items-center gap-0.5">
          <button
            type="button"
            onclick={() => {
              showNewCategory = !showNewCategory;
              if (showNewCategory) showNewChannel = false;
            }}
            class="p-1 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
            title="New category"
            aria-label="New category"
          >
            <Icon name="folder-plus" size={13} />
          </button>
          <button
            type="button"
            onclick={() => {
              showNewChannel = !showNewChannel;
              if (showNewChannel) showNewCategory = false;
            }}
            class="p-1 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
            title="New channel"
            aria-label="New channel"
          >
            <Icon name="plus" size={13} />
          </button>
        </div>
      </div>

      {#if showNewChannel}
        <form onsubmit={submitChannel} class="mb-2 mx-1 p-2 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] space-y-1.5">
          <input
            bind:value={newChanName}
            placeholder="channel-name"
            required
            class="w-full px-2 py-1 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-xs text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] outline-none focus:border-[var(--accent-border)]"
          />
          {#if categories.length > 0}
            <select
              bind:value={newChanCategory}
              class="w-full px-2 py-1 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[11px] text-[var(--ink-secondary)] outline-none"
            >
              <option value="">No category</option>
              {#each categories as cat}
                <option value={cat.id}>{cat.name}</option>
              {/each}
            </select>
          {/if}
          <div class="flex justify-end gap-1.5">
            <button
              type="button"
              onclick={() => (showNewChannel = false)}
              class="text-[11px] px-2 py-0.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
            >
              Cancel
            </button>
            <button
              type="submit"
              class="text-[11px] px-2.5 py-0.5 rounded-md bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] font-medium cursor-pointer"
            >
              Add
            </button>
          </div>
        </form>
      {/if}

      {#if showNewCategory}
        <form onsubmit={submitCategory} class="mb-2 mx-1 p-2 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] space-y-1.5">
          <input
            bind:value={newCatName}
            placeholder="Category name (e.g. projects)"
            required
            class="w-full px-2 py-1 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-xs text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] outline-none focus:border-[var(--accent-border)]"
          />
          <div class="flex justify-end gap-1.5">
            <button
              type="button"
              onclick={() => (showNewCategory = false)}
              class="text-[11px] px-2 py-0.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
            >
              Cancel
            </button>
            <button
              type="submit"
              class="text-[11px] px-2.5 py-0.5 rounded-md bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] font-medium cursor-pointer"
            >
              Create
            </button>
          </div>
        </form>
      {/if}

      <div class="space-y-0.5">
        {#each uncategorized as ch (ch.id)}
          <div>
            {#if renamingChannelId === ch.id}
              <form
                onsubmit={(e) => {
                  e.preventDefault();
                  commitInlineRename(ch);
                }}
                class="px-1.5 py-0.5"
              >
                <input
                  bind:this={renameInputEl}
                  bind:value={renameDraft}
                  onblur={() => commitInlineRename(ch)}
                  onkeydown={(e) => {
                    if (e.key === 'Escape') {
                      e.preventDefault();
                      renamingChannelId = null;
                    }
                  }}
                  aria-label={`Rename #${ch.slug}`}
                  class="w-full h-[28px] px-2 rounded-md bg-[var(--bg-canvas)] border border-[var(--accent-border)] text-[13px] text-[var(--ink-primary)] outline-none"
                />
              </form>
            {:else}
            <button
              type="button"
              data-channel-drop-slug={ch.slug}
              data-channel-drop-active={isValidDropHighlight(ch.slug) ? 'true' : undefined}
              data-channel-drop-same={isSameChannelHover(ch.slug) ? 'true' : undefined}
              oncontextmenu={(e) => onChannelContextMenu?.(e, ch, () => startInlineRename(ch))}
              onclick={() => {
                onSelect({ kind: 'channel', slug: ch.slug });
                onCloseMobile();
              }}
              ondragover={(e) => handleChannelDragOver(e, ch.slug)}
              ondragleave={() => (dragOverSlug = null)}
              ondrop={(e) => handleChannelDrop(e, ch.slug)}
              class={`w-full h-[30px] px-2 rounded-md text-[13px] flex items-center justify-between gap-2 transition cursor-pointer ${
                isValidDropHighlight(ch.slug)
                  ? 'bg-[var(--accent-soft)] ring-1 ring-[var(--accent)] text-[var(--ink-primary)] font-medium'
                  : isChannelActive(ch.slug)
                    ? 'bg-[var(--bg-selected)] text-[var(--ink-primary)] font-medium'
                    : 'text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)]'
              }`}
            >
              <span class="flex items-center gap-3 truncate">
                <Icon name="hash" size={16} class="text-[var(--ink-muted)]" />
                <span class="truncate">{ch.name}</span>
              </span>
              {#if ch.item_count > 0}
                <span class="font-mono-meta text-[11px] text-[var(--ink-muted)]">{ch.item_count}</span>
              {/if}
            </button>
            {/if}

            {#if ch.threads && ch.threads.length > 0}
              <div class="ml-4 pl-2 border-l border-[var(--border-hairline)] mt-0.5 space-y-0.5">
                {#each ch.threads as th (th.id)}
                  <button
                    type="button"
                    onclick={() => {
                      onSelect({ kind: 'channel', slug: ch.slug, threadId: th.id });
                      onCloseMobile();
                    }}
                    class={`w-full h-[26px] px-2 rounded-md text-[12px] flex items-center justify-between gap-2 transition cursor-pointer ${
                      isChannelActive(ch.slug, th.id)
                        ? 'bg-[var(--bg-selected)] text-[var(--ink-primary)] font-medium'
                        : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)]'
                    }`}
                  >
                    <span class="truncate">{th.title}</span>
                    {#if th.item_count > 0}
                      <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)]">{th.item_count}</span>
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
            class="w-full px-2 py-1 flex items-center gap-1 text-[11px] font-medium text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
          >
            <Icon name={group.cat.collapsed ? 'chevron-right' : 'chevron-down'} size={12} />
            <span class="truncate">{group.cat.name}</span>
          </button>
          {#if !group.cat.collapsed}
            <div class="space-y-0.5 mt-0.5">
              {#each group.channels as ch (ch.id)}
                {#if renamingChannelId === ch.id}
                  <form
                    onsubmit={(e) => {
                      e.preventDefault();
                      commitInlineRename(ch);
                    }}
                    class="px-1.5 py-0.5"
                  >
                    <input
                      bind:this={renameInputEl}
                      bind:value={renameDraft}
                      onblur={() => commitInlineRename(ch)}
                      onkeydown={(e) => {
                        if (e.key === 'Escape') {
                          e.preventDefault();
                          renamingChannelId = null;
                        }
                      }}
                      aria-label={`Rename #${ch.slug}`}
                      class="w-full h-[28px] px-2 rounded-md bg-[var(--bg-canvas)] border border-[var(--accent-border)] text-[13px] text-[var(--ink-primary)] outline-none"
                    />
                  </form>
                {:else}
                <button
                  type="button"
                  data-channel-drop-slug={ch.slug}
                  data-channel-drop-active={isValidDropHighlight(ch.slug) ? 'true' : undefined}
                  data-channel-drop-same={isSameChannelHover(ch.slug) ? 'true' : undefined}
                  oncontextmenu={(e) => onChannelContextMenu?.(e, ch, () => startInlineRename(ch))}
                  onclick={() => {
                    onSelect({ kind: 'channel', slug: ch.slug });
                    onCloseMobile();
                  }}
                  ondragover={(e) => handleChannelDragOver(e, ch.slug)}
                  ondragleave={() => (dragOverSlug = null)}
                  ondrop={(e) => handleChannelDrop(e, ch.slug)}
                  class={`w-full h-[30px] px-2 rounded-md text-[13px] flex items-center justify-between gap-2 transition cursor-pointer ${
                    isValidDropHighlight(ch.slug)
                      ? 'bg-[var(--accent-soft)] ring-1 ring-[var(--accent)] text-[var(--ink-primary)] font-medium'
                      : isChannelActive(ch.slug)
                        ? 'bg-[var(--bg-selected)] text-[var(--ink-primary)] font-medium'
                        : 'text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)]'
                  }`}
                >
                  <span class="flex items-center gap-3 truncate">
                    <Icon name="hash" size={16} class="text-[var(--ink-muted)]" />
                    <span class="truncate">{ch.name}</span>
                  </span>
                  {#if ch.item_count > 0}
                    <span class="font-mono-meta text-[11px] text-[var(--ink-muted)]">{ch.item_count}</span>
                  {/if}
                </button>
                {/if}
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
          class="w-full px-2 mb-1.5 flex items-center justify-between text-[11px] font-medium text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
        >
          <span>Tags ({tags.length})</span>
          <Icon name={tagsExpanded ? 'chevron-down' : 'chevron-right'} size={12} />
        </button>
        {#if tagsExpanded || tags.length <= 12}
          <div class="flex flex-wrap gap-1 px-2">
            {#each tags.slice(0, tagsExpanded ? 60 : 12) as tg (tg.id)}
              <button
                type="button"
                onclick={() => {
                  onSelect({ kind: 'tag', tag: tg.name });
                  onCloseMobile();
                }}
                class={`font-mono-meta text-[11px] px-1.5 py-0.5 rounded-sm transition cursor-pointer ${
                  activeNav.kind === 'tag' && activeNav.tag === tg.name
                    ? 'bg-[var(--accent-soft)] text-[var(--accent)] border border-[var(--accent-border)]'
                    : 'bg-[var(--bg-subtle)] text-[var(--ink-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--ink-primary)]'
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

  <!-- Hermes-style bottom utility anchor -->
  <div class="p-2 border-t border-[var(--border-hairline)] shrink-0 space-y-0.5">
    {#if onOpenAddDevice}
      <button
        type="button"
        data-sidebar-add-device="true"
        onclick={() => {
          onOpenAddDevice();
          onCloseMobile();
        }}
        class="w-full h-[30px] px-2 rounded-md text-[13px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] flex items-center justify-between transition cursor-pointer"
      >
        <span class="flex items-center gap-3">
          <Icon name="qr-code" size={16} class="text-[var(--ink-muted)]" />
          <span>Add a device</span>
        </span>
      </button>
    {/if}
    <button
      type="button"
      onclick={() => {
        onOpenSettings();
        onCloseMobile();
      }}
      class="w-full h-[30px] px-2 rounded-md text-[13px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] flex items-center justify-between transition cursor-pointer"
    >
      <span class="flex items-center gap-3">
        <Icon name="settings" size={16} class="text-[var(--ink-muted)]" />
        <span>Settings</span>
      </span>
      <kbd class="font-mono-meta text-[10px] text-[var(--ink-muted)]">
        {formatComboDisplay(settingsCombo)}
      </kbd>
    </button>
  </div>
</aside>
