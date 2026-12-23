<script lang="ts">
  import { isCompositionKey } from '../lib/hotkeys';
  import { tick } from 'svelte';
  import type { BuiltinThemeId } from '../lib/theme';
  import type { SemanticGridMode, SemanticGridTopic } from '../lib/types';
  import { formatZoomMultiplier, getTopicColorToken, type ResolvedSemanticGridPalette } from '../lib/semanticGrid';
  import Icon from './Icon.svelte';

  let {
    topics,
    totalCount,
    activeTopicId,
    hoveredTopicId,
    query,
    topicMatchCounts,
    matchCount,
    mode,
    colorCapable,
    themeKey,
    palette,
    zoomMultiplier,
    canZoomOut,
    canZoomIn,
    isResettable,
    onSelectTopic,
    onHoverTopic,
    onQueryChange,
    onModeChange,
    onZoomOut,
    onZoomIn,
    onZoomCycle,
    onZoomReset,
    onClusterAddToShelf,
    onClusterSelect
  }: {
    topics: SemanticGridTopic[];
    totalCount: number;
    activeTopicId: string | null;
    hoveredTopicId: string | null;
    query: string;
    topicMatchCounts: Map<string, number>;
    matchCount: number;
    mode: SemanticGridMode;
    colorCapable: boolean;
    themeKey: BuiltinThemeId;
    palette?: ResolvedSemanticGridPalette;
    zoomMultiplier: number;
    canZoomOut: boolean;
    canZoomIn: boolean;
    isResettable: boolean;
    onSelectTopic: (topicId: string | null) => void;
    onHoverTopic: (topicId: string | null) => void;
    onQueryChange: (next: string) => void;
    onModeChange: (next: SemanticGridMode) => void;
    onZoomOut: () => void;
    onZoomIn: () => void;
    onZoomCycle: () => void;
    onZoomReset: () => void;
    onClusterAddToShelf: () => void;
    onClusterSelect: () => void;
  } = $props();

  let searchInput = $state<HTMLInputElement | null>(null);
  let topicsWrapEl = $state<HTMLDivElement | null>(null);
  let canScrollLeft = $state(false);
  let canScrollRight = $state(false);

  export function focusSearch(): void {
    searchInput?.focus();
    searchInput?.select();
  }

  export function blurSearch(): void {
    searchInput?.blur();
  }

  export function isSearchFocused(): boolean {
    return typeof document !== 'undefined' && document.activeElement === searchInput;
  }

  const hasQuery = $derived(query.trim().length > 0);
  const showClusterActions = $derived((activeTopicId !== null || hasQuery) && matchCount > 0);
  const activeTopic = $derived(activeTopicId ? topics.find((t) => t.id === activeTopicId) ?? null : null);
  const zoomText = $derived(formatZoomMultiplier(zoomMultiplier));
  const preferDominant = $derived(mode === 'color');

  function syncTopicOverflow() {
    const el = topicsWrapEl;
    if (!el) {
      canScrollLeft = false;
      canScrollRight = false;
      return;
    }
    const maxScroll = el.scrollWidth - el.clientWidth;
    canScrollLeft = el.scrollLeft > 2;
    canScrollRight = maxScroll - el.scrollLeft > 2;
  }

  function nudgeTopics(dir: -1 | 1) {
    const el = topicsWrapEl;
    if (!el) return;
    const step = Math.max(140, Math.round(el.clientWidth * 0.6));
    el.scrollBy({ left: dir * step, behavior: 'smooth' });
  }

  // Track overflow across resizes, topic updates, and cluster action toggles.
  $effect(() => {
    const el = topicsWrapEl;
    void topics.length;
    void totalCount;
    void showClusterActions;
    if (!el) return;
    void tick().then(syncTopicOverflow);
    const ro = new ResizeObserver(syncTopicOverflow);
    ro.observe(el);
    return () => ro.disconnect();
  });

  // Translate vertical mouse-wheel deltas into horizontal scroll when the cluster strip overflows.
  $effect(() => {
    const el = topicsWrapEl;
    if (!el) return;
    const onWheel = (e: WheelEvent) => {
      if (el.scrollWidth <= el.clientWidth + 2) return;
      if (Math.abs(e.deltaY) > Math.abs(e.deltaX)) {
        e.preventDefault();
        el.scrollLeft += e.deltaY;
        syncTopicOverflow();
      }
    };
    el.addEventListener('wheel', onWheel, { passive: false });
    return () => el.removeEventListener('wheel', onWheel);
  });

  // Keep the selected topic chip scrolled comfortably into view.
  $effect(() => {
    const tid = activeTopicId;
    const el = topicsWrapEl;
    if (!tid || !el) return;
    void tick().then(() => {
      const chip = el.querySelector<HTMLElement>(`[data-semantic-topic="${CSS.escape(tid)}"]`);
      chip?.scrollIntoView({ inline: 'nearest', block: 'nearest' });
      syncTopicOverflow();
    });
  });
</script>

<div class="sg-toolbar" data-semantic-toolbar data-wzyrm-part="semantic-grid-toolbar">
  <div class="sg-topics-shell">
    <div
      bind:this={topicsWrapEl}
      class="sg-topics-wrap"
      class:fade-left={canScrollLeft && !canScrollRight}
      class:fade-right={!canScrollLeft && canScrollRight}
      class:fade-both={canScrollLeft && canScrollRight}
      role="tablist"
      aria-label="Semantic clusters"
      onscroll={syncTopicOverflow}
    >
      <button
        type="button"
        role="tab"
        aria-selected={activeTopicId === null}
        class="sg-topic-chip"
        class:active={activeTopicId === null}
        data-wzyrm-part="semantic-topic"
        data-semantic-topic="all"
        onclick={() => onSelectTopic(null)}
      >
        <span class="sg-chip-label">All</span>
        <span class="sg-chip-count font-mono-meta">{hasQuery ? matchCount : totalCount}</span>
      </button>

      {#each topics as topic (topic.id)}
        {@const token = getTopicColorToken(topic.color_slot, palette ?? themeKey, topic.dominant_color, preferDominant)}
        {@const isActive = activeTopicId === topic.id}
        {@const isHovered = hoveredTopicId === topic.id}
        {@const displayCount = hasQuery ? (topicMatchCounts.get(topic.id) ?? 0) : topic.count}
        <button
          type="button"
          role="tab"
          aria-selected={isActive}
          class="sg-topic-chip"
          class:active={isActive}
          class:hovered={isHovered}
          class:empty-match={hasQuery && displayCount === 0}
          data-wzyrm-part="semantic-topic"
          data-semantic-topic={topic.id}
          style:--chip-swatch={token.swatch}
          style:--chip-tint={token.surfaceHover}
          style:--chip-border={token.contour}
          style:--chip-ink={token.ink}
          style:--chip-muted={token.inkMuted}
          title={topic.summary ? `${topic.label} — ${topic.summary}` : topic.label}
          onmouseenter={() => onHoverTopic(topic.id)}
          onmouseleave={() => { if (hoveredTopicId === topic.id) onHoverTopic(null); }}
          onfocus={() => onHoverTopic(topic.id)}
          onblur={() => { if (hoveredTopicId === topic.id) onHoverTopic(null); }}
          onclick={() => onSelectTopic(isActive ? null : topic.id)}
        >
          <span class="sg-swatch" aria-hidden="true"></span>
          <span class="sg-chip-label">{topic.label}</span>
          <span class="sg-chip-count font-mono-meta">{displayCount}</span>
        </button>
      {/each}
    </div>

    {#if canScrollLeft}
      <div class="sg-scroll-edge sg-scroll-edge-left">
        <button
          type="button"
          class="sg-scroll-btn"
          data-semantic-topic-scroll="left"
          aria-label="Scroll clusters left"
          title="More clusters"
          onclick={() => nudgeTopics(-1)}
        >
          <Icon name="chevron-left" size={12} />
        </button>
      </div>
    {/if}

    {#if canScrollRight}
      <div class="sg-scroll-edge sg-scroll-edge-right">
        <button
          type="button"
          class="sg-scroll-btn"
          data-semantic-topic-scroll="right"
          aria-label="Scroll clusters right"
          title="More clusters"
          onclick={() => nudgeTopics(1)}
        >
          <Icon name="chevron-right" size={12} />
        </button>
      </div>
    {/if}
  </div>

  {#if showClusterActions}
    <div class="sg-cluster-actions" role="group" aria-label="Cluster actions">
      <button
        type="button"
        class="sg-action-pill"
        data-semantic-cluster-shelf
        title={activeTopic ? `Keep ${matchCount} items in ${activeTopic.label} on Shelf` : `Keep ${matchCount} filtered items on Shelf`}
        onclick={onClusterAddToShelf}
      >
        <Icon name="bookmark" size={13} />
        <span>Shelf</span>
      </button>
      <button
        type="button"
        class="sg-action-pill"
        data-semantic-cluster-select
        title={activeTopic ? `Select ${matchCount} items in ${activeTopic.label}` : `Select ${matchCount} filtered items`}
        onclick={onClusterSelect}
      >
        <Icon name="check-circle" size={13} />
        <span>Select</span>
      </button>
    </div>
  {/if}

  <div class="sg-controls">
    <label class="sg-search-box">
      <Icon name="search" size={13} class="sg-search-icon" />
      <input
        bind:this={searchInput}
        type="search"
        value={query}
        data-semantic-search
        placeholder="Filter map…"
        aria-label="Filter semantic map"
        autocomplete="off"
        spellcheck="false"
        oninput={(e) => onQueryChange(e.currentTarget.value)}
        onkeydown={(e) => {
          if (!isCompositionKey(e) && e.key === 'Escape') {
            e.preventDefault();
            e.stopPropagation();
            if (query) onQueryChange('');
            searchInput?.blur();
          }
        }}
      />
      {#if query}
        <button
          type="button"
          class="sg-search-clear"
          aria-label="Clear map filter"
          onclick={() => { onQueryChange(''); searchInput?.focus(); }}
        >
          <Icon name="x" size={12} />
        </button>
      {/if}
    </label>

    {#if colorCapable || mode === 'color'}
      <div class="sg-segment" role="group" aria-label="Map perspective">
        <button
          type="button"
          aria-pressed={mode === 'semantic'}
          data-semantic-mode="semantic"
          title="Group by meaning, tags, and content"
          onclick={() => onModeChange('semantic')}
        >
          <Icon name="layers" size={13} />
          <span>Meaning</span>
        </button>
        <button
          type="button"
          aria-pressed={mode === 'color'}
          data-semantic-mode="color"
          title="Group by dominant color palette"
          onclick={() => onModeChange('color')}
        >
          <Icon name="pipette" size={13} />
          <span>Color</span>
        </button>
      </div>
    {/if}

    <div class="sg-zoom-group" role="group" aria-label="Zoom controls">
      <button
        type="button"
        class="sg-zoom-btn"
        data-semantic-zoom="out"
        aria-label="Zoom out"
        title="Zoom out (-)"
        disabled={!canZoomOut}
        onclick={onZoomOut}
      >
        <Icon name="minus" size={13} />
      </button>
      <button
        type="button"
        class="sg-zoom-level font-mono-meta"
        data-semantic-zoom-level
        aria-label={`Zoom level ${zoomText}, click to step`}
        title="Step zoom level (1× · 2× · 3× · 3.8×)"
        onclick={onZoomCycle}
      >
        {zoomText}
      </button>
      <button
        type="button"
        class="sg-zoom-btn"
        data-semantic-zoom="in"
        aria-label="Zoom in"
        title="Zoom in (+)"
        disabled={!canZoomIn}
        onclick={onZoomIn}
      >
        <Icon name="plus" size={13} />
      </button>
      <button
        type="button"
        class="sg-zoom-fit"
        data-semantic-zoom="reset"
        aria-label="Fit map to view"
        title="Fit map (0)"
        disabled={!isResettable}
        onclick={onZoomReset}
      >
        Fit
      </button>
    </div>
  </div>
</div>

<style>
  .sg-toolbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    min-height: 42px;
    padding: 5px 14px;
    background: var(--bg-canvas);
    border-bottom: 1px solid var(--border-hairline);
    color: var(--ink-secondary);
    user-select: none;
    flex: none;
    min-width: 0;
    max-width: 100%;
    overflow: hidden;
  }

  .sg-topics-shell {
    position: relative;
    display: flex;
    align-items: center;
    min-width: 0;
    flex: 1 1 auto;
  }

  .sg-topics-wrap {
    display: flex;
    align-items: center;
    gap: 5px;
    min-width: 0;
    flex: 1 1 auto;
    overflow-x: auto;
    overflow-y: hidden;
    scrollbar-width: none;
    padding: 3px 2px;
  }
  .sg-topics-wrap::-webkit-scrollbar {
    display: none;
  }
  .sg-topics-wrap.fade-right {
    mask-image: linear-gradient(to right, black 0, black calc(100% - 34px), transparent 100%);
  }
  .sg-topics-wrap.fade-left {
    mask-image: linear-gradient(to right, transparent 0, black 34px, black 100%);
  }
  .sg-topics-wrap.fade-both {
    mask-image: linear-gradient(to right, transparent 0, black 34px, black calc(100% - 34px), transparent 100%);
  }

  .sg-scroll-edge {
    position: absolute;
    top: 0;
    bottom: 0;
    display: flex;
    align-items: center;
    pointer-events: none;
    z-index: 2;
  }
  .sg-scroll-edge-left {
    left: 0;
    padding-right: 10px;
    background: linear-gradient(to right, var(--bg-canvas) 62%, transparent);
  }
  .sg-scroll-edge-right {
    right: 0;
    padding-left: 10px;
    background: linear-gradient(to left, var(--bg-canvas) 62%, transparent);
  }

  .sg-scroll-btn {
    pointer-events: auto;
    display: grid;
    place-items: center;
    width: 22px;
    height: 22px;
    border-radius: var(--radius-control);
    border: 1px solid var(--border-subtle);
    background: var(--bg-elevated);
    color: var(--ink-secondary);
    cursor: pointer;
    transition: background-color 100ms ease, color 100ms ease, border-color 100ms ease;
  }
  .sg-scroll-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
    border-color: var(--border-strong);
  }

  .sg-topic-chip {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 26px;
    padding: 0 8px;
    border-radius: var(--radius-control);
    border: 1px solid transparent;
    background: transparent;
    color: var(--ink-secondary);
    font-size: 12px;
    font-weight: 500;
    white-space: nowrap;
    flex: none;
    cursor: pointer;
    transition: background-color 110ms ease, border-color 110ms ease, color 110ms ease, opacity 110ms ease;
  }
  .sg-topic-chip:hover:not(.active) {
    background: var(--chip-tint, var(--bg-hover));
    color: var(--chip-ink, var(--ink-primary));
  }
  .sg-topic-chip:hover:not(.active) .sg-chip-count {
    color: var(--chip-muted, var(--ink-secondary));
  }
  .sg-topic-chip.active {
    background: var(--action-primary-bg);
    color: var(--action-primary-ink);
    border-color: transparent;
  }
  .sg-topic-chip.active .sg-chip-count {
    color: color-mix(in srgb, var(--action-primary-ink) 74%, transparent);
  }
  .sg-topic-chip.active .sg-swatch {
    box-shadow: 0 0 0 1px color-mix(in srgb, var(--action-primary-ink) 40%, transparent);
  }
  .sg-topic-chip.empty-match:not(.active) {
    opacity: 0.45;
  }

  .sg-swatch {
    width: 7px;
    height: 7px;
    border-radius: 2px;
    background: var(--chip-swatch, var(--ink-muted));
    flex: none;
  }

  .sg-chip-label {
    max-width: 148px;
    overflow: hidden;
    text-overflow: ellipsis;
  }

  .sg-chip-count {
    font-size: 11px;
    font-variant-numeric: tabular-nums;
    color: var(--ink-muted);
  }

  .sg-cluster-actions {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding-left: 8px;
    border-left: 1px solid var(--border-hairline);
    flex: none;
  }

  .sg-action-pill {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 24px;
    padding: 0 8px;
    border-radius: 999px;
    border: 1px solid var(--border-subtle);
    background: var(--bg-subtle);
    color: var(--ink-primary);
    font-size: 11.5px;
    font-weight: 500;
    white-space: nowrap;
    cursor: pointer;
    transition: background-color 100ms ease, border-color 100ms ease;
  }
  .sg-action-pill:hover {
    background: var(--bg-hover);
    border-color: var(--border-strong);
  }

  .sg-controls {
    display: flex;
    align-items: center;
    gap: 8px;
    flex: none;
    padding-left: 10px;
    border-left: 1px solid var(--border-hairline);
    min-width: 0;
  }

  .sg-search-box {
    display: flex;
    align-items: center;
    gap: 6px;
    height: 26px;
    width: 158px;
    padding: 0 7px;
    border-radius: var(--radius-control);
    border: 1px solid var(--border-subtle);
    background: var(--bg-subtle);
    color: var(--ink-muted);
    transition: border-color 110ms ease, background-color 110ms ease, width 140ms ease;
  }
  .sg-search-box:focus-within {
    border-color: var(--accent-border);
    background: var(--bg-canvas);
    color: var(--ink-primary);
  }
  .sg-search-box input {
    width: 100%;
    min-width: 0;
    border: 0;
    outline: none;
    background: transparent;
    color: var(--ink-primary);
    font-size: 12px;
    line-height: 1;
  }
  .sg-search-box input::-webkit-search-cancel-button {
    -webkit-appearance: none;
    appearance: none;
  }
  .sg-search-clear {
    display: grid;
    place-items: center;
    width: 16px;
    height: 16px;
    border-radius: 999px;
    color: var(--ink-muted);
    cursor: pointer;
    flex: none;
  }
  .sg-search-clear:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .sg-segment {
    display: inline-flex;
    align-items: center;
    gap: 1px;
    padding: 2px;
    border-radius: min(calc(var(--radius-control) + 1px), calc(var(--radius-control) * 2));
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    flex: none;
  }
  .sg-segment button {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 22px;
    padding: 0 7px;
    border-radius: max(0px, calc(var(--radius-control) - 2px));
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    cursor: pointer;
    white-space: nowrap;
    transition: background-color 100ms ease, color 100ms ease;
  }
  .sg-segment button:hover {
    color: var(--ink-primary);
  }
  .sg-segment button[aria-pressed="true"] {
    background: var(--bg-canvas);
    color: var(--ink-primary);
    box-shadow: inset 0 0 0 1px var(--border-subtle);
  }

  .sg-zoom-group {
    display: inline-flex;
    align-items: center;
    height: 26px;
    padding: 2px;
    border-radius: var(--radius-control);
    border: 1px solid var(--border-subtle);
    background: var(--bg-subtle);
    flex: none;
  }
  .sg-zoom-btn,
  .sg-zoom-level,
  .sg-zoom-fit {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    height: 20px;
    border-radius: max(0px, calc(var(--radius-control) - 2px));
    color: var(--ink-secondary);
    cursor: pointer;
    transition: background-color 100ms ease, color 100ms ease, opacity 100ms ease;
  }
  .sg-zoom-btn {
    width: 22px;
  }
  .sg-zoom-level {
    min-width: 40px;
    padding: 0 6px;
    font-size: 11px;
    font-variant-numeric: tabular-nums;
    color: var(--ink-primary);
    font-weight: 500;
  }
  .sg-zoom-fit {
    padding: 0 6px;
    margin-left: 2px;
    border-left: 1px solid var(--border-hairline);
    border-radius: 0 max(0px, calc(var(--radius-control) - 2px)) max(0px, calc(var(--radius-control) - 2px)) 0;
    font-size: 11px;
    font-weight: 500;
  }
  .sg-zoom-btn:hover:enabled,
  .sg-zoom-level:hover,
  .sg-zoom-fit:hover:enabled {
    background: var(--bg-canvas);
    color: var(--ink-primary);
  }
  .sg-zoom-btn:disabled,
  .sg-zoom-fit:disabled {
    opacity: 0.36;
    cursor: default;
  }

  :is(button, input):focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 1px;
  }
  .sg-zoom-group button:focus-visible {
    outline-offset: -1px;
  }

  @container semantic-grid (width < 880px) {
    .sg-toolbar {
      flex-wrap: wrap;
      row-gap: 6px;
      padding: 6px 10px;
    }
    .sg-topics-shell {
      order: 2;
      flex: 1 0 100%;
    }
    .sg-cluster-actions {
      order: 3;
      padding-left: 0;
      border-left: 0;
    }
    .sg-controls {
      order: 1;
      flex: 1 0 100%;
      padding-left: 0;
      border-left: 0;
      justify-content: space-between;
    }
    .sg-search-box {
      flex: 1 1 120px;
      width: auto;
      min-width: 90px;
    }
  }

  @container semantic-grid (width < 520px) {
    .sg-segment button span {
      display: none;
    }
    .sg-zoom-fit {
      display: none;
    }
    .sg-action-pill span {
      display: none;
    }
  }
</style>
