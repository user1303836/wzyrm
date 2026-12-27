<script lang="ts">
  import { formatTTL } from '../lib/format';
  import { formatComboDisplay } from '../lib/hotkeys';
  import { normalizeRowTint } from '../lib/symbols';
  import type { Channel, NavTarget } from '../lib/types';
  import type { ViewMode } from '../lib/workspace';
  import ChannelSymbol from './ChannelSymbol.svelte';
  import Icon from './Icon.svelte';
  import ViewSwitcher from './ViewSwitcher.svelte';

  let {
    activeNav,
    activeChannel,
    headerTitle,
    countText = null,
    countTitle = '',
    mobile = false,
    inert = false,
    tauriMac = false,
    sidebarCollapsed = false,
    mobileSidebarOpen = false,
    canBack = false,
    canForward = false,
    hasFilters = false,
    filterExpanded = false,
    viewSwitchExpanded = false,
    moreExpanded = false,
    audioLens = false,
    viewModes,
    viewMode,
    toggleSidebarCombo,
    historyBackCombo,
    historyForwardCombo,
    quickFindCombo,
    toggleViewCombo,
    onToggleSidebar,
    onBack,
    onForward,
    onOpenQuickFind,
    onOpenFilters,
    onChangeViewMode,
    onOpenMore
  }: {
    activeNav: NavTarget;
    activeChannel: Channel | null;
    headerTitle: string;
    countText?: string | null;
    countTitle?: string;
    mobile?: boolean;
    inert?: boolean;
    tauriMac?: boolean;
    sidebarCollapsed?: boolean;
    mobileSidebarOpen?: boolean;
    canBack?: boolean;
    canForward?: boolean;
    hasFilters?: boolean;
    filterExpanded?: boolean;
    viewSwitchExpanded?: boolean;
    moreExpanded?: boolean;
    audioLens?: boolean;
    viewModes: ViewMode[];
    viewMode: ViewMode;
    toggleSidebarCombo: string;
    historyBackCombo: string;
    historyForwardCombo: string;
    quickFindCombo: string;
    toggleViewCombo: string;
    onToggleSidebar: () => void;
    onBack: () => void;
    onForward: () => void;
    onOpenQuickFind: () => void;
    onOpenFilters: (trigger: HTMLButtonElement) => void;
    onChangeViewMode: (mode: ViewMode) => void;
    onOpenMore: (trigger: HTMLButtonElement) => void;
  } = $props();

  const dragRegion = $derived(tauriMac ? '' : undefined);
</script>

<header
  data-wzyrm-part="header"
  class="workspace-header main-header"
  class:mobile
  inert={inert || undefined}
  data-tauri-drag-region={dragRegion}
>
  <div class="flex items-center min-w-0 gap-0.5 @sm/toolbar:gap-1" data-tauri-drag-region={dragRegion}>
    <button
      type="button"
      class="header-button"
      onclick={onToggleSidebar}
      aria-label={mobile ? 'Open channels' : 'Toggle sidebar'}
      aria-expanded={mobile ? mobileSidebarOpen : !sidebarCollapsed}
      data-shortcut={formatComboDisplay(toggleSidebarCombo)}
    >
      <Icon name={mobile ? 'menu' : 'sidebar'} />
    </button>
    <div class="history-controls flex shrink-0">
      <button
        type="button"
        class="history-button"
        aria-label="Back"
        disabled={!canBack}
        data-shortcut={formatComboDisplay(historyBackCombo)}
        onclick={onBack}
      >
        <Icon name="chevron-left" size={16} />
      </button>
      <button
        type="button"
        class="history-button"
        aria-label="Forward"
        disabled={!canForward}
        data-shortcut={formatComboDisplay(historyForwardCombo)}
        onclick={onForward}
      >
        <Icon name="chevron-right" size={16} />
      </button>
    </div>
    {#if sidebarCollapsed || mobile}
      <button
        type="button"
        class="header-button find"
        aria-label="Quick Find"
        onclick={onOpenQuickFind}
        data-shortcut={formatComboDisplay(quickFindCombo)}
      >
        <Icon name="search" />
      </button>
    {/if}
    <div data-tauri-drag-region={dragRegion} class="min-w-0 flex items-center gap-1.5 ml-1">
      {#if activeNav.kind === 'channel'}
        {@const activeTint = normalizeRowTint(activeChannel?.tint)}
        <span class="header-channel-symbol hidden @[300px]/toolbar:inline-grid" data-row-tint={activeTint ?? undefined}>
          <ChannelSymbol channel={activeChannel ?? { slug: activeNav.slug }} size={15} />
        </span>
      {:else if activeNav.kind === 'view'}
        <Icon name="bookmark" size={15} class="hidden @[300px]/toolbar:block text-[var(--ink-muted)]" />
      {/if}
      <h1 data-tauri-drag-region={dragRegion} title={headerTitle} class="text-[14.5px] font-semibold tracking-[-0.015em] truncate">
        {headerTitle}
      </h1>
      {#if activeChannel?.kind === 'scratchpad' && activeChannel.default_ttl_sec}
        <span class="font-mono-meta text-[11px] text-[var(--ink-muted)] shrink-0" title="Unpinned saves expire after this time">
          {formatTTL(activeChannel.default_ttl_sec)}
        </span>
      {/if}
      {#if countText !== null}
        <span
          data-tauri-drag-region={dragRegion}
          data-feed-count
          class="font-mono-meta text-[11px] text-[var(--ink-muted)] hidden @[340px]/toolbar:inline shrink-0 ml-0.5"
          title={countTitle}
        >
          {countText}
        </span>
      {/if}
    </div>
  </div>
  <div class="header-actions flex items-center gap-1 @[440px]/toolbar:gap-2 shrink-0">
    <button
      type="button"
      class="header-button"
      class:active={hasFilters}
      aria-label="Filter"
      data-filter-trigger
      aria-haspopup="menu"
      aria-expanded={filterExpanded}
      onclick={(e) => onOpenFilters(e.currentTarget)}
      data-tip
    >
      <Icon name="filter" /><span class="hidden @[390px]/toolbar:inline">Filter</span>
    </button>
    {#if !audioLens}
      <ViewSwitcher
        modes={viewModes}
        current={viewMode}
        {mobile}
        expanded={viewSwitchExpanded}
        shortcut={formatComboDisplay(toggleViewCombo)}
        onChange={onChangeViewMode}
      />
    {/if}
    {#if mobile}
      <button
        type="button"
        class="header-button"
        data-tip
        aria-label="More"
        aria-haspopup="menu"
        data-utility-overflow
        aria-expanded={moreExpanded}
        onclick={(e) => onOpenMore(e.currentTarget)}
      >
        <Icon name="more" /><span class="hidden @[490px]/toolbar:inline">More</span>
      </button>
    {/if}
  </div>
</header>

<style>
  .history-button {
    display: grid;
    place-items: center;
    width: 24px;
    height: 28px;
    border-radius: var(--radius-control);
    color: var(--ink-secondary);
    cursor: pointer;
  }
  .history-button:hover:enabled { background: var(--bg-hover); color: var(--ink-primary); }
  .history-button:disabled { color: var(--ink-faint); cursor: default; }
  .header-channel-symbol {
    place-items: center;
    flex: none;
    color: var(--ink-muted);
  }
  .header-channel-symbol[data-row-tint] {
    width: 22px;
    height: 22px;
    border-radius: var(--radius-control);
    background: var(--r-bg);
    color: var(--r-ink);
  }
</style>
