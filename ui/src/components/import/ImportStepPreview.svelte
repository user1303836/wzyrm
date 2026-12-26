<script lang="ts">
  import { onDestroy } from 'svelte';
  import { resolveDateFilterParams } from '../../lib/dateFilter';
  import {
    authorDisplayName,
    buildActiveFilterPills,
    removeFilterPill,
    summarizeSelection,
    type FilterPill
  } from '../../lib/discordImport';
  import type { DiscordImportState } from '../../lib/discordImportState.svelte';
  import { isCompositionKey, isEditing, isInteractiveControl } from '../../lib/hotkeys';
  import Icon from '../Icon.svelte';
  import ImportMessageInspector from './ImportMessageInspector.svelte';
  import ImportPreviewList from './ImportPreviewList.svelte';

  let {
    state: imp,
    onEditFilters,
    onStartImport,
    onSkipAndImport
  }: {
    state: DiscordImportState;
    onEditFilters: () => void;
    onStartImport: () => void;
    onSkipAndImport: () => void;
  } = $props();

  let listRef = $state<ReturnType<typeof ImportPreviewList>>();
  let filterInputRef = $state<HTMLInputElement>();
  let inspectorOpen = $state(typeof window !== 'undefined' ? window.innerWidth >= 768 : true);
  let quickFilter = $state('');
  let nowMs = $state(Date.now());
  let tickTimer: ReturnType<typeof setInterval> | null = null;

  const hasCountdown = $derived(Boolean(imp.indexingRetryUntil || imp.rateLimitRetryUntil));

  $effect(() => {
    if (!hasCountdown) {
      if (tickTimer) {
        clearInterval(tickTimer);
        tickTimer = null;
      }
      return;
    }
    nowMs = Date.now();
    tickTimer = setInterval(() => {
      nowMs = Date.now();
    }, 500);
    return () => {
      if (tickTimer) {
        clearInterval(tickTimer);
        tickTimer = null;
      }
    };
  });

  onDestroy(() => {
    if (tickTimer) {
      clearInterval(tickTimer);
      tickTimer = null;
    }
  });

  const indexingRemainingSec = $derived(
    imp.indexingRetryUntil ? Math.max(0, Math.ceil((imp.indexingRetryUntil - nowMs) / 1000)) : 0
  );
  const rateLimitRemainingSec = $derived(
    imp.rateLimitRetryUntil ? Math.max(0, Math.ceil((imp.rateLimitRetryUntil - nowMs) / 1000)) : 0
  );
  const waitingReason = $derived(
    indexingRemainingSec > 0
      ? 'Waiting for Discord search index…'
      : rateLimitRemainingSec > 0
        ? 'Waiting for Discord rate limit…'
        : ''
  );
  const canRefreshCdn = $derived(imp.mode !== 'archive_json' || Boolean(imp.refreshSession));
  const activeError = $derived(imp.previewError || imp.batchError || imp.runError);

  function retryPreviewError() {
    if (imp.runError && !imp.previewError && !imp.batchError) {
      imp.runError = null;
      onStartImport();
      return;
    }
    imp.batchError = null;
    imp.previewError = null;
    void imp.openPreview(imp.previewItems.length === 0);
  }

  const visibleItems = $derived.by(() => {
    const q = quickFilter.trim().toLowerCase();
    if (!q) return imp.previewItems;
    return imp.previewItems.filter(
      (m) =>
        m.content.toLowerCase().includes(q) ||
        m.author_name.toLowerCase().includes(q) ||
        (m.channel_name ?? '').toLowerCase().includes(q)
    );
  });

  // Clamp focus & reset range anchor whenever quickFilter changes the visible list length.
  $effect(() => {
    const len = visibleItems.length;
    if (len === 0) {
      imp.focusedIndex = 0;
      imp.lastToggleAnchor = null;
    } else if (imp.focusedIndex >= len) {
      imp.focusedIndex = len - 1;
    }
  });

  $effect(() => {
    void quickFilter;
    imp.lastToggleAnchor = null;
  });

  const inspectedMessage = $derived.by(() => {
    if (visibleItems.length === 0) return null;
    if (!imp.inspectedId) return visibleItems[imp.focusedIndex] ?? visibleItems[0] ?? null;
    return visibleItems.find((m) => m.id === imp.inspectedId) ?? visibleItems[0] ?? null;
  });

  const resolvedDate = $derived(resolveDateFilterParams(imp.dateFilter));
  const filterPills = $derived(buildActiveFilterPills(imp.filters, resolvedDate?.label, imp.authorsById));

  const summary = $derived(
    summarizeSelection(imp.selection, imp.previewItems, {
      totalResults: imp.previewTotal,
      totalIsApproximate: imp.previewTotalApproximate,
      scannedCount: imp.previewScanned,
      matchedCount: imp.previewMatched,
      partialScan: imp.previewPartialScan,
      queryEngine: imp.previewQueryEngine
    })
  );

  const totalLabel = $derived(
    imp.previewTotal != null && imp.previewTotal >= 0
      ? `${imp.previewTotalApproximate ? '~' : ''}${imp.previewTotal.toLocaleString()}`
      : ''
  );

  const destinationSummary = $derived.by(() => {
    if (imp.mapping.mode === 'single' && imp.mapping.target_channel_slug) {
      return `#${imp.mapping.target_channel_slug}`;
    }
    if (imp.mapping.mode === 'mirror') return 'Mirrored channels';
    return 'Custom mapping';
  });

  function selectVisibleRow(visIdx: number) {
    const clamped = Math.max(0, Math.min(visibleItems.length - 1, visIdx));
    const msg = visibleItems[clamped];
    if (!msg) return;
    imp.focusedIndex = clamped;
    imp.inspectedId = msg.id;
    listRef?.scrollToIndex(clamped);
  }

  function toggleVisibleRow(visIdx: number, shiftKey: boolean) {
    if (visIdx < 0 || visIdx >= visibleItems.length) return;
    imp.toggleRow(visIdx, shiftKey, visibleItems);
  }

  function handleRemoveFilter(pill: FilterPill) {
    if (pill.kind === 'date') {
      imp.setDateFilter(null);
    } else {
      imp.updateFilters(removeFilterPill(imp.filters, pill));
    }
    void imp.openPreview(true);
  }

  function handleResetFilters() {
    imp.resetFilters();
    void imp.openPreview(true);
  }

  function authorLabel(authorId: string): string {
    const a = imp.authorsById.get(authorId);
    return a ? authorDisplayName(a) : authorId;
  }

  export function handleKeydown(e: KeyboardEvent): boolean {
    if (isCompositionKey(e) || e.metaKey || e.ctrlKey || e.altKey) return false;
    if (e.key === 'Escape') {
      if (quickFilter) {
        e.preventDefault();
        quickFilter = '';
        filterInputRef?.blur();
        return true;
      }
      if (document.activeElement === filterInputRef) {
        e.preventDefault();
        filterInputRef?.blur();
        return true;
      }
      return false;
    }

    if (isEditing(e)) return false;

    const target = e.target as HTMLElement | null;
    const isRowOption = Boolean(target?.closest?.('[data-preview-row]') && target?.getAttribute('role') === 'option');
    const onControl =
      !isRowOption &&
      (isInteractiveControl(e.target) ||
        isInteractiveControl(e.composedPath?.()[0]) ||
        (typeof document !== 'undefined' && isInteractiveControl(document.activeElement)));

    if (e.key === '/') {
      if (onControl && (target?.tagName === 'INPUT' || target?.tagName === 'TEXTAREA')) return false;
      e.preventDefault();
      filterInputRef?.focus();
      return true;
    }

    if (visibleItems.length === 0 || onControl) return false;

    if (e.key === 'j' || e.key === 'ArrowDown') {
      e.preventDefault();
      selectVisibleRow(imp.focusedIndex + 1);
      return true;
    }
    if (e.key === 'k' || e.key === 'ArrowUp') {
      e.preventDefault();
      selectVisibleRow(imp.focusedIndex - 1);
      return true;
    }
    if (e.key === ' ' || e.key.toLowerCase() === 'x') {
      e.preventDefault();
      toggleVisibleRow(imp.focusedIndex, e.shiftKey);
      return true;
    }
    if (e.key === 'Enter' || e.key.toLowerCase() === 'i') {
      e.preventDefault();
      inspectorOpen = !inspectorOpen;
      return true;
    }
    return false;
  }
</script>

<div class="flex flex-col h-full min-h-0">
  <!-- Active Filters Strip -->
  <div class="px-4 py-2 border-b border-[var(--border-hairline)] bg-[var(--bg-subtle)]/35 flex flex-wrap items-center justify-between gap-2 shrink-0">
    <div class="flex flex-wrap items-center gap-1.5 min-w-0">
      <span class="inline-flex items-center gap-1 px-2 py-0.5 rounded-sm bg-[var(--bg-canvas)] border border-[var(--border-hairline)] font-mono-meta text-[10.5px] text-[var(--ink-secondary)]">
        <Icon name="hash" size={11} />
        <span>{imp.selectedContainerCount} {imp.selectedContainerCount === 1 ? 'source' : 'sources'}</span>
      </span>
      {#each filterPills as pill (pill.id)}
        <span class="inline-flex items-center gap-1 pl-2 pr-1 py-0.5 rounded-sm bg-[var(--accent-soft)] text-[var(--accent)] text-[11px] font-medium">
          <span>{pill.label}</span>
          <button
            type="button"
            aria-label={`Remove filter ${pill.label}`}
            onclick={() => handleRemoveFilter(pill)}
            class="p-0.5 rounded-xs hover:bg-[var(--accent-soft-hover)] cursor-pointer"
          >
            <Icon name="x" size={10} />
          </button>
        </span>
      {/each}
    </div>

    <div class="flex items-center gap-2 shrink-0">
      <div class="relative w-[170px]">
        <Icon name="search" size={12} class="absolute left-2 top-1/2 -translate-y-1/2 text-[var(--ink-muted)] pointer-events-none" />
        <input
          bind:this={filterInputRef}
          type="text"
          bind:value={quickFilter}
          placeholder="Filter loaded (/)"
          class="w-full h-6 pl-6 pr-2 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent)] text-[11px] text-[var(--ink-primary)] outline-none"
        />
      </div>
      <button
        type="button"
        onclick={onEditFilters}
        class="h-6 px-2 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-[11px] font-medium text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] inline-flex items-center gap-1 transition-colors duration-100 cursor-pointer"
      >
        <Icon name="filter" size={11} />
        <span>Edit filters</span>
      </button>
      {#if filterPills.length > 0}
        <button
          type="button"
          onclick={handleResetFilters}
          class="h-6 px-1.5 text-[11px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
        >
          Reset
        </button>
      {/if}
    </div>
  </div>

  <!-- Selection & Mode Bar -->
  <div class="px-4 py-2 border-b border-[var(--border-hairline)] flex flex-wrap items-center justify-between gap-2 shrink-0 bg-[var(--bg-canvas)]">
    <div class="flex flex-wrap items-center gap-2">
      <div class="inline-flex items-center gap-0.5 p-0.5 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)]" role="radiogroup" aria-label="Selection mode">
        <button
          type="button"
          role="radio"
          aria-checked={imp.selection.mode === 'exclude'}
          onclick={() => imp.setSelectionMode('exclude')}
          class={`min-h-6 px-2.5 py-0.5 rounded-sm text-[11px] font-medium leading-tight transition-colors duration-100 cursor-pointer ${
            imp.selection.mode === 'exclude'
              ? 'bg-[var(--bg-canvas)] text-[var(--ink-primary)] border border-[var(--border-subtle)]'
              : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
          }`}
        >
          Include all (uncheck to skip)
        </button>
        <button
          type="button"
          role="radio"
          aria-checked={imp.selection.mode === 'include'}
          onclick={() => imp.setSelectionMode('include')}
          class={`min-h-6 px-2.5 py-0.5 rounded-sm text-[11px] font-medium leading-tight transition-colors duration-100 cursor-pointer ${
            imp.selection.mode === 'include'
              ? 'bg-[var(--bg-canvas)] text-[var(--ink-primary)] border border-[var(--border-subtle)]'
              : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
          }`}
        >
          Select specific
        </button>
      </div>

      <span class="font-mono-meta text-[11px] text-[var(--ink-secondary)] tabular-nums">
        {summary.matchSummary}
      </span>
    </div>

    <div class="flex items-center gap-2">
      {#if imp.selectionSaving}
        <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)]">Saving…</span>
      {/if}
      <button
        type="button"
        aria-pressed={inspectorOpen}
        onclick={() => (inspectorOpen = !inspectorOpen)}
        class={`h-6 px-2 rounded-md border text-[11px] font-medium inline-flex items-center gap-1 transition-colors duration-100 cursor-pointer ${
          inspectorOpen
            ? 'border-[var(--accent-border)] bg-[var(--accent-soft)] text-[var(--accent)]'
            : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)]'
        }`}
      >
        <Icon name="info" size={12} />
        <span>Inspector</span>
      </button>
    </div>
  </div>

  <!-- Bulk Rules / Excluded Summary Bar -->
  {#if imp.selection.excluded_author_ids.length > 0 || imp.selection.excluded_domains.length > 0 || (imp.selection.mode === 'exclude' && imp.selection.ids.length > 0) || imp.selectionResetNotice}
    <div class="px-4 py-1.5 border-b border-[var(--border-hairline)] bg-[var(--bg-subtle)]/25 flex flex-wrap items-center gap-1.5 text-[11px] shrink-0">
      {#if imp.selectionResetNotice}
        <span class="px-2 py-0.5 rounded-sm bg-[var(--status-warn-soft)] text-[var(--status-warn-ink)]">
          Selection was reset after changing filters.
        </span>
      {/if}
      {#if imp.selection.excluded_author_ids.length > 0 || imp.selection.excluded_domains.length > 0}
        <span class="text-[var(--ink-muted)] font-medium">Rules:</span>
        {#each imp.selection.excluded_author_ids as aid (aid)}
          <span class="inline-flex items-center gap-1 pl-2 pr-1 py-0.5 rounded-sm bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[var(--ink-secondary)]">
            <span>Skip @{authorLabel(aid)}</span>
            <button
              type="button"
              aria-label={`Restore ${authorLabel(aid)}`}
              onclick={() => imp.restoreAuthor(aid)}
              class="p-0.5 hover:text-[var(--ink-primary)] cursor-pointer"
            >
              <Icon name="x" size={10} />
            </button>
          </span>
        {/each}
        {#each imp.selection.excluded_domains as dom (dom)}
          <span class="inline-flex items-center gap-1 pl-2 pr-1 py-0.5 rounded-sm bg-[var(--bg-subtle)] border border-[var(--border-hairline)] font-mono-meta text-[10.5px] text-[var(--ink-secondary)]">
            <span>Skip {dom}</span>
            <button
              type="button"
              aria-label={`Restore ${dom}`}
              onclick={() => imp.restoreDomain(dom)}
              class="p-0.5 hover:text-[var(--ink-primary)] cursor-pointer"
            >
              <Icon name="x" size={10} />
            </button>
          </span>
        {/each}
      {/if}
      {#if imp.selection.mode === 'exclude' && summary.excludedCount > 0}
        <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] tabular-nums ml-auto">
          {summary.excludedCount.toLocaleString()} excluded
        </span>
        <button
          type="button"
          onclick={() => imp.restoreAllSelections()}
          class="text-[var(--accent)] hover:underline cursor-pointer"
        >
          Restore all
        </button>
      {/if}
    </div>
  {/if}

  <!-- 202 Indexing / Rate Limit / Error Banners -->
  {#if indexingRemainingSec > 0}
    <div class="px-4 py-2 border-b border-[var(--border-hairline)] bg-[var(--status-warn-soft)] text-[11.5px] text-[var(--status-warn-ink)] flex items-center justify-between gap-2 shrink-0">
      <div class="flex items-center gap-2">
        <Icon name="clock" size={13} class="shrink-0" />
        <span>Discord is indexing this server&apos;s search history. Retrying automatically in <strong class="font-mono-meta tabular-nums">{indexingRemainingSec}s</strong>…</span>
      </div>
      <button
        type="button"
        onclick={() => void imp.loadPreviewPage(imp.previewItems.length === 0)}
        class="underline cursor-pointer shrink-0"
      >
        Retry now
      </button>
    </div>
  {:else if rateLimitRemainingSec > 0}
    <div class="px-4 py-2 border-b border-[var(--border-hairline)] bg-[var(--status-warn-soft)] text-[11.5px] text-[var(--status-warn-ink)] flex items-center gap-2 shrink-0">
      <Icon name="clock" size={13} class="shrink-0" />
      <span>Discord rate limit — waiting <strong class="font-mono-meta tabular-nums">{rateLimitRemainingSec}s</strong> before loading more pages.</span>
    </div>
  {:else if activeError}
    <div role="alert" class="px-4 py-2 border-b border-[var(--border-hairline)] bg-[var(--status-danger-soft)] text-[11.5px] text-[var(--status-danger-ink)] flex items-center justify-between gap-2 shrink-0">
      <div class="flex items-center gap-2 min-w-0">
        <Icon name="alert-circle" size={13} class="shrink-0" />
        <span class="truncate">{activeError}</span>
      </div>
      <button
        type="button"
        onclick={retryPreviewError}
        class="underline cursor-pointer shrink-0"
      >
        Try again
      </button>
    </div>
  {/if}

  <!-- Split Pane: Virtualized Preview List + 320px Inspector (full-pane sheet on mobile) -->
  <div class="flex-1 min-h-0 flex flex-col md:flex-row overflow-hidden">
    <div class={`flex-1 min-w-0 min-h-0 ${inspectorOpen && imp.batch ? 'hidden md:block' : ''}`}>
      <ImportPreviewList
        bind:this={listRef}
        items={visibleItems}
        selection={imp.selection}
        focusedIndex={imp.focusedIndex}
        inspectedId={imp.inspectedId}
        hasMore={imp.previewHasMore}
        loading={imp.previewLoading}
        partialScan={imp.previewPartialScan}
        autoLoadMore={imp.autoLoadMore}
        loadDisabled={rateLimitRemainingSec > 0 || indexingRemainingSec > 0}
        hasError={Boolean(imp.previewError || imp.batchError)}
        quickFilterActive={Boolean(quickFilter.trim())}
        hasActiveFilters={filterPills.length > 0}
        {waitingReason}
        {totalLabel}
        onSelectRow={selectVisibleRow}
        onToggleRow={toggleVisibleRow}
        onLoadMore={() => void imp.loadPreviewPage(false)}
        onToggleAutoLoad={(next) => (imp.autoLoadMore = next)}
        onClearQuickFilter={() => (quickFilter = '')}
        onResetFilters={handleResetFilters}
      />
    </div>

    {#if inspectorOpen && imp.batch}
      <ImportMessageInspector
        batchId={imp.batch.id}
        message={inspectedMessage}
        selection={imp.selection}
        {canRefreshCdn}
        onClose={() => (inspectorOpen = false)}
        onToggleMessage={() => {
          if (!inspectedMessage) return;
          const rawIdx = imp.previewItems.findIndex((m) => m.id === inspectedMessage.id);
          if (rawIdx >= 0) imp.toggleRow(rawIdx, false);
        }}
        onExcludeAuthor={(id) => imp.excludeAuthor(id)}
        onRestoreAuthor={(id) => imp.restoreAuthor(id)}
        onExcludeDomain={(d) => imp.excludeDomain(d)}
        onRestoreDomain={(d) => imp.restoreDomain(d)}
      />
    {/if}
  </div>

  <!-- Footer -->
  <div class="px-5 py-3 border-t border-[var(--border-hairline)] flex flex-wrap items-center justify-between gap-2 shrink-0 bg-[var(--bg-elevated)]">
    <div class="flex flex-wrap items-center gap-2">
      <button
        type="button"
        onclick={onEditFilters}
        class="min-h-8 px-3 py-1.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium leading-tight text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer"
      >
        <Icon name="arrow-left" size={13} />
        <span>Filters</span>
      </button>
      <button
        type="button"
        disabled={imp.runBusy}
        onclick={onSkipAndImport}
        class="min-h-8 px-2.5 py-1.5 rounded-md text-[11.5px] leading-tight text-center text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition-colors duration-100 cursor-pointer disabled:opacity-45"
      >
        Skip preview &amp; import all
      </button>
    </div>

    <div class="flex flex-wrap items-center gap-3">
      <span class="hidden sm:inline-flex items-center gap-1 font-mono-meta text-[11px] text-[var(--ink-muted)]">
        <Icon name="arrow-right" size={11} />
        <span>{destinationSummary}</span>
      </span>
      <button
        type="button"
        disabled={!summary.canImport || imp.runBusy || imp.batchSyncing}
        onclick={onStartImport}
        class="min-h-8 px-4 py-1.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium leading-tight inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer disabled:opacity-45 font-mono-meta tabular-nums"
      >
        <span>{imp.runBusy ? 'Starting…' : summary.buttonLabel}</span>
      </button>
    </div>
  </div>
</div>
