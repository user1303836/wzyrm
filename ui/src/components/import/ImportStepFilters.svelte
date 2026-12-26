<script lang="ts">
  import { onDestroy } from 'svelte';
  import { buildPresetDateFilter, resolveDateFilterParams, type DateFilterPreset } from '../../lib/dateFilter';
  import {
    authorDisplayName,
    buildActiveFilterPills,
    CONTENT_FILTER_OPTIONS,
    countActiveFilters,
    normalizeDomainInput,
    removeFilterPill,
    type ContentFilterType,
    type DiscordAuthor
  } from '../../lib/discordImport';
  import type { DiscordImportState } from '../../lib/discordImportState.svelte';
  import DateFilterPopover from '../DateFilterPopover.svelte';
  import Icon from '../Icon.svelte';

  let {
    state: imp,
    onBack,
    onPreview,
    onSkipAndImport
  }: {
    state: DiscordImportState;
    onBack: () => void;
    onPreview: () => void;
    onSkipAndImport: () => void;
  } = $props();

  let datePopoverOpen = $state(false);
  let dateTrigger = $state<HTMLButtonElement>();
  let fromQuery = $state('');
  let fromMenuOpen = $state(false);
  let fromActiveIdx = $state(0);
  let fromBoxRef = $state<HTMLDivElement>();
  let fromInputRef = $state<HTMLInputElement>();
  let mentionQuery = $state('');
  let mentionMenuOpen = $state(false);
  let mentionActiveIdx = $state(0);
  let mentionBoxRef = $state<HTMLDivElement>();
  let mentionInputRef = $state<HTMLInputElement>();
  let domainDraft = $state('');
  let fromBlurTimer: ReturnType<typeof setTimeout> | null = null;
  let mentionBlurTimer: ReturnType<typeof setTimeout> | null = null;

  onDestroy(() => {
    if (fromBlurTimer) clearTimeout(fromBlurTimer);
    if (mentionBlurTimer) clearTimeout(mentionBlurTimer);
  });

  function clearBlurTimer(kind: 'from' | 'mention') {
    if (kind === 'from' && fromBlurTimer) {
      clearTimeout(fromBlurTimer);
      fromBlurTimer = null;
    } else if (kind === 'mention' && mentionBlurTimer) {
      clearTimeout(mentionBlurTimer);
      mentionBlurTimer = null;
    }
  }

  function scheduleBlurClose(kind: 'from' | 'mention') {
    clearBlurTimer(kind);
    if (kind === 'from') {
      fromBlurTimer = setTimeout(() => {
        fromBlurTimer = null;
        fromMenuOpen = false;
      }, 150);
    } else {
      mentionBlurTimer = setTimeout(() => {
        mentionBlurTimer = null;
        mentionMenuOpen = false;
      }, 150);
    }
  }

  const resolvedDate = $derived(resolveDateFilterParams(imp.dateFilter));
  const activePills = $derived(
    buildActiveFilterPills(imp.filters, resolvedDate?.label, imp.authorsById)
  );
  const filterCount = $derived(countActiveFilters(imp.filters));

  const quickPresets: Array<{ id: DateFilterPreset; label: string }> = [
    { id: 'today', label: 'Today' },
    { id: '7d', label: 'Last 7d' },
    { id: '30d', label: 'Last 30d' },
    { id: 'month', label: 'This month' }
  ];

  function filterAuthors(searchText: string, selectedIds: readonly string[]): DiscordAuthor[] {
    const q = searchText.trim().toLowerCase();
    const sel = new Set(selectedIds);
    return imp.allAuthors
      .filter((a) => !sel.has(a.id))
      .filter((a) => {
        if (!q) return true;
        return (
          a.username.toLowerCase().includes(q) ||
          (a.global_name ?? '').toLowerCase().includes(q) ||
          (a.display_name ?? '').toLowerCase().includes(q) ||
          a.id.includes(q)
        );
      })
      .slice(0, 12);
  }

  const fromSuggestions = $derived(filterAuthors(fromQuery, imp.filters.author_ids ?? []));
  const mentionSuggestions = $derived(filterAuthors(mentionQuery, imp.filters.mention_ids ?? []));

  $effect(() => {
    void fromQuery;
    if (fromActiveIdx >= fromSuggestions.length) fromActiveIdx = 0;
  });

  $effect(() => {
    void mentionQuery;
    if (mentionActiveIdx >= mentionSuggestions.length) mentionActiveIdx = 0;
  });

  function handleComboboxFocusOut(kind: 'from' | 'mention', e: FocusEvent) {
    const box = kind === 'from' ? fromBoxRef : mentionBoxRef;
    const next = e.relatedTarget as Node | null;
    if (next && box?.contains(next)) return;
    scheduleBlurClose(kind);
  }

  function toggleContentType(id: ContentFilterType) {
    if (id === 'pinned') {
      imp.updateFilters({ ...imp.filters, pinned: imp.filters.pinned ? null : true });
      return;
    }
    const cur = new Set(imp.filters.has ?? []);
    if (cur.has(id)) cur.delete(id);
    else cur.add(id);
    imp.updateFilters({ ...imp.filters, has: [...cur] });
  }

  function isContentTypeActive(id: ContentFilterType): boolean {
    if (id === 'pinned') return Boolean(imp.filters.pinned);
    return (imp.filters.has ?? []).includes(id);
  }

  function addAuthorFilter(kind: 'author_ids' | 'mention_ids', rawId: string) {
    const id = rawId.trim();
    if (!id) return;
    const cur = new Set(imp.filters[kind] ?? []);
    cur.add(id);
    imp.updateFilters({ ...imp.filters, [kind]: [...cur] });
    if (kind === 'author_ids') {
      clearBlurTimer('from');
      fromQuery = '';
      fromMenuOpen = false;
    } else {
      clearBlurTimer('mention');
      mentionQuery = '';
      mentionMenuOpen = false;
    }
  }

  function addDomain() {
    const norm = normalizeDomainInput(domainDraft);
    if (!norm) return;
    const cur = new Set(imp.filters.domains ?? []);
    cur.add(norm);
    imp.updateFilters({ ...imp.filters, domains: [...cur] });
    domainDraft = '';
  }

  function applyPreset(preset: DateFilterPreset) {
    if (imp.dateFilter?.preset === preset) {
      imp.setDateFilter(null);
    } else {
      imp.setDateFilter(buildPresetDateFilter(preset));
    }
  }

  function handleRemovePill(pill: (typeof activePills)[number]) {
    if (pill.kind === 'date') {
      imp.setDateFilter(null);
      return;
    }
    imp.updateFilters(removeFilterPill(imp.filters, pill));
  }
</script>

<div class="flex flex-col h-full min-h-0">
  <div class="flex-1 overflow-y-auto px-6 py-5 space-y-5">
    <!-- Active filter summary bar -->
    <div class="flex flex-wrap items-center justify-between gap-2 pb-3 border-b border-[var(--border-hairline)]">
      <div class="flex flex-wrap items-center gap-1.5 min-w-0">
        <span class="inline-flex items-center gap-1 px-2 py-0.5 rounded-sm bg-[var(--bg-subtle)] text-[11px] font-mono-meta text-[var(--ink-secondary)]">
          <Icon name="hash" size={11} />
          <span>{imp.selectedContainerCount} selected {imp.selectedContainerCount === 1 ? 'source' : 'sources'}</span>
        </span>
        {#if activePills.length === 0}
          <span class="text-[11.5px] text-[var(--ink-muted)]">No filters — all matching messages will be included.</span>
        {:else}
          {#each activePills as pill (pill.id)}
            <span class="inline-flex items-center gap-1 pl-2 pr-1 py-0.5 rounded-sm bg-[var(--accent-soft)] text-[var(--accent)] text-[11px] font-medium">
              <span>{pill.label}</span>
              <button
                type="button"
                aria-label={`Remove ${pill.label}`}
                onclick={() => handleRemovePill(pill)}
                class="p-0.5 rounded-xs hover:bg-[var(--accent-soft-hover)] cursor-pointer"
              >
                <Icon name="x" size={11} />
              </button>
            </span>
          {/each}
        {/if}
      </div>

      {#if filterCount > 0}
        <button
          type="button"
          onclick={() => imp.resetFilters()}
          class="text-[11.5px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer shrink-0"
        >
          Reset all
        </button>
      {/if}
    </div>

    <!-- Date Range -->
    <div class="space-y-2">
      <div class="text-[12px] font-medium text-[var(--ink-primary)]">Date range</div>
      <div class="flex flex-wrap items-center gap-1.5">
        {#each quickPresets as preset (preset.id)}
          <button
            type="button"
            aria-pressed={imp.dateFilter?.preset === preset.id}
            onclick={() => applyPreset(preset.id)}
            class={`h-7 px-2.5 rounded-md border text-[11.5px] font-medium transition-colors duration-100 cursor-pointer ${
              imp.dateFilter?.preset === preset.id
                ? 'border-[var(--accent)] bg-[var(--accent-soft)] text-[var(--accent)]'
                : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)]'
            }`}
          >
            {preset.label}
          </button>
        {/each}

        <button
          bind:this={dateTrigger}
          type="button"
          onclick={() => (datePopoverOpen = !datePopoverOpen)}
          class={`h-7 px-2.5 rounded-md border text-[11.5px] font-medium inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer ${
            imp.dateFilter && !imp.dateFilter.preset
              ? 'border-[var(--accent)] bg-[var(--accent-soft)] text-[var(--accent)]'
              : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)]'
          }`}
        >
          <Icon name="calendar" size={13} />
          <span>{resolvedDate && !imp.dateFilter?.preset ? resolvedDate.label : 'Custom date…'}</span>
        </button>

        {#if imp.dateFilter}
          <button
            type="button"
            onclick={() => imp.setDateFilter(null)}
            class="h-7 px-2 rounded-md text-[11px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
          >
            Clear
          </button>
        {/if}
      </div>
    </div>

    <!-- Content Types -->
    <div class="space-y-2">
      <div class="flex items-center justify-between gap-2">
        <span class="text-[12px] font-medium text-[var(--ink-primary)]">Content types</span>
        <div class="inline-flex items-center gap-0.5 p-0.5 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)]" role="radiogroup" aria-label="Content type match mode">
          {#each [
            { id: 'any', label: 'Match Any' },
            { id: 'all', label: 'Match All' }
          ] as opt (opt.id)}
            <button
              type="button"
              role="radio"
              aria-checked={(imp.filters.has_match ?? 'any') === opt.id}
              onclick={() => imp.updateFilters({ ...imp.filters, has_match: opt.id as 'any' | 'all' })}
              class={`h-6 px-2 rounded-sm text-[11px] font-medium transition-colors duration-100 cursor-pointer ${
                (imp.filters.has_match ?? 'any') === opt.id
                  ? 'bg-[var(--bg-canvas)] text-[var(--ink-primary)] border border-[var(--border-subtle)]'
                  : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
              }`}
            >
              {opt.label}
            </button>
          {/each}
        </div>
      </div>

      <div class="flex flex-wrap gap-1.5">
        {#each CONTENT_FILTER_OPTIONS as opt (opt.id)}
          {@const active = isContentTypeActive(opt.id)}
          <button
            type="button"
            aria-pressed={active}
            onclick={() => toggleContentType(opt.id)}
            class={`h-7 px-2.5 rounded-md border text-[11.5px] font-medium transition-colors duration-100 cursor-pointer ${
              active
                ? 'border-[var(--accent)] bg-[var(--accent-soft)] text-[var(--accent)]'
                : 'border-[var(--border-subtle)] bg-[var(--bg-canvas)] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)]'
            }`}
          >
            {opt.label}
          </button>
        {/each}
      </div>
    </div>

    <!-- People: From, Mentions, Exclude bots -->
    <div class="grid grid-cols-1 sm:grid-cols-2 gap-4">
      <!-- From Author Combobox -->
      <div
        bind:this={fromBoxRef}
        onfocusout={(e) => handleComboboxFocusOut('from', e)}
        class="space-y-1.5 relative"
      >
        <label for="imp-filter-from" class="block text-[12px] font-medium text-[var(--ink-primary)]">
          From author
        </label>
        <div class="relative">
          <input
            bind:this={fromInputRef}
            id="imp-filter-from"
            type="text"
            role="combobox"
            aria-controls="imp-filter-from-listbox"
            aria-expanded={fromMenuOpen && (fromSuggestions.length > 0 || /^\d{15,22}$/.test(fromQuery.trim()))}
            aria-autocomplete="list"
            autocomplete="off"
            bind:value={fromQuery}
            onfocus={() => { clearBlurTimer('from'); fromMenuOpen = true; }}
            onkeydown={(e) => {
              if (e.key === 'Escape' && fromMenuOpen) {
                e.preventDefault();
                e.stopPropagation();
                fromMenuOpen = false;
                return;
              }
              if (e.key === 'ArrowDown') {
                e.preventDefault();
                fromMenuOpen = true;
                if (fromSuggestions.length > 0) {
                  fromActiveIdx = (fromActiveIdx + 1) % fromSuggestions.length;
                }
                return;
              }
              if (e.key === 'ArrowUp') {
                e.preventDefault();
                fromMenuOpen = true;
                if (fromSuggestions.length > 0) {
                  fromActiveIdx = (fromActiveIdx - 1 + fromSuggestions.length) % fromSuggestions.length;
                }
                return;
              }
              if (e.key === 'Enter') {
                e.preventDefault();
                if (fromSuggestions.length > 0) {
                  const pick = fromSuggestions[fromActiveIdx] ?? fromSuggestions[0];
                  addAuthorFilter('author_ids', pick.id);
                } else if (/^\d{15,22}$/.test(fromQuery.trim())) {
                  addAuthorFilter('author_ids', fromQuery.trim());
                }
              }
            }}
            placeholder="Search username or paste user ID…"
            class="w-full h-8 px-2.5 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent)] text-xs text-[var(--ink-primary)] outline-none"
          />
          {#if fromMenuOpen && (fromSuggestions.length > 0 || /^\d{15,22}$/.test(fromQuery.trim()))}
            <div id="imp-filter-from-listbox" role="listbox" class="absolute left-0 right-0 top-9 z-20 rounded-lg bg-[var(--bg-elevated)] border border-[var(--border-subtle)] py-1 max-h-[180px] overflow-y-auto" style="box-shadow: var(--shadow-popover);">
              {#each fromSuggestions as author, idx (author.id)}
                <button
                  type="button"
                  role="option"
                  aria-selected={idx === fromActiveIdx}
                  onmouseenter={() => (fromActiveIdx = idx)}
                  onmousedown={(e) => {
                    e.preventDefault();
                    addAuthorFilter('author_ids', author.id);
                  }}
                  onclick={() => addAuthorFilter('author_ids', author.id)}
                  onkeydown={(e) => {
                    if (e.key === 'Escape') {
                      e.preventDefault();
                      e.stopPropagation();
                      fromMenuOpen = false;
                      fromInputRef?.focus();
                    }
                  }}
                  class={`w-full px-2.5 py-1.5 text-left text-xs hover:bg-[var(--bg-hover)] flex items-center justify-between gap-2 cursor-pointer ${idx === fromActiveIdx ? 'bg-[var(--bg-hover)]' : ''}`}
                >
                  <span class="truncate text-[var(--ink-primary)]">
                    {authorDisplayName(author)}
                    <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] ml-1">@{author.username}</span>
                  </span>
                  {#if author.is_bot || author.bot}
                    <span class="px-1 py-px rounded-sm bg-[var(--bg-subtle)] font-mono-meta text-[9.5px] uppercase text-[var(--ink-muted)]">bot</span>
                  {/if}
                </button>
              {/each}
              {#if fromSuggestions.length === 0 && /^\d{15,22}$/.test(fromQuery.trim())}
                <button
                  type="button"
                  role="option"
                  aria-selected="true"
                  onmousedown={(e) => {
                    e.preventDefault();
                    addAuthorFilter('author_ids', fromQuery.trim());
                  }}
                  onclick={() => addAuthorFilter('author_ids', fromQuery.trim())}
                  onkeydown={(e) => {
                    if (e.key === 'Escape') {
                      e.preventDefault();
                      e.stopPropagation();
                      fromMenuOpen = false;
                      fromInputRef?.focus();
                    }
                  }}
                  class="w-full px-2.5 py-1.5 text-left text-xs hover:bg-[var(--bg-hover)] text-[var(--accent)] font-mono-meta cursor-pointer"
                >
                  Filter by user ID {fromQuery.trim()}
                </button>
              {/if}
            </div>
          {/if}
        </div>
      </div>

      <!-- Mentions Combobox -->
      <div
        bind:this={mentionBoxRef}
        onfocusout={(e) => handleComboboxFocusOut('mention', e)}
        class="space-y-1.5 relative"
      >
        <label for="imp-filter-mentions" class="block text-[12px] font-medium text-[var(--ink-primary)]">
          Mentions
        </label>
        <div class="relative">
          <input
            bind:this={mentionInputRef}
            id="imp-filter-mentions"
            type="text"
            role="combobox"
            aria-controls="imp-filter-mentions-listbox"
            aria-expanded={mentionMenuOpen && (mentionSuggestions.length > 0 || /^\d{15,22}$/.test(mentionQuery.trim()))}
            aria-autocomplete="list"
            autocomplete="off"
            bind:value={mentionQuery}
            onfocus={() => { clearBlurTimer('mention'); mentionMenuOpen = true; }}
            onkeydown={(e) => {
              if (e.key === 'Escape' && mentionMenuOpen) {
                e.preventDefault();
                e.stopPropagation();
                mentionMenuOpen = false;
                return;
              }
              if (e.key === 'ArrowDown') {
                e.preventDefault();
                mentionMenuOpen = true;
                if (mentionSuggestions.length > 0) {
                  mentionActiveIdx = (mentionActiveIdx + 1) % mentionSuggestions.length;
                }
                return;
              }
              if (e.key === 'ArrowUp') {
                e.preventDefault();
                mentionMenuOpen = true;
                if (mentionSuggestions.length > 0) {
                  mentionActiveIdx = (mentionActiveIdx - 1 + mentionSuggestions.length) % mentionSuggestions.length;
                }
                return;
              }
              if (e.key === 'Enter') {
                e.preventDefault();
                if (mentionSuggestions.length > 0) {
                  const pick = mentionSuggestions[mentionActiveIdx] ?? mentionSuggestions[0];
                  addAuthorFilter('mention_ids', pick.id);
                } else if (/^\d{15,22}$/.test(mentionQuery.trim())) {
                  addAuthorFilter('mention_ids', mentionQuery.trim());
                }
              }
            }}
            placeholder="Filter messages mentioning someone…"
            class="w-full h-8 px-2.5 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent)] text-xs text-[var(--ink-primary)] outline-none"
          />
          {#if mentionMenuOpen && (mentionSuggestions.length > 0 || /^\d{15,22}$/.test(mentionQuery.trim()))}
            <div id="imp-filter-mentions-listbox" role="listbox" class="absolute left-0 right-0 top-9 z-20 rounded-lg bg-[var(--bg-elevated)] border border-[var(--border-subtle)] py-1 max-h-[180px] overflow-y-auto" style="box-shadow: var(--shadow-popover);">
              {#each mentionSuggestions as author, idx (author.id)}
                <button
                  type="button"
                  role="option"
                  aria-selected={idx === mentionActiveIdx}
                  onmouseenter={() => (mentionActiveIdx = idx)}
                  onmousedown={(e) => {
                    e.preventDefault();
                    addAuthorFilter('mention_ids', author.id);
                  }}
                  onclick={() => addAuthorFilter('mention_ids', author.id)}
                  onkeydown={(e) => {
                    if (e.key === 'Escape') {
                      e.preventDefault();
                      e.stopPropagation();
                      mentionMenuOpen = false;
                      mentionInputRef?.focus();
                    }
                  }}
                  class={`w-full px-2.5 py-1.5 text-left text-xs hover:bg-[var(--bg-hover)] flex items-center justify-between gap-2 cursor-pointer ${idx === mentionActiveIdx ? 'bg-[var(--bg-hover)]' : ''}`}
                >
                  <span class="truncate text-[var(--ink-primary)]">
                    {authorDisplayName(author)}
                    <span class="font-mono-meta text-[10.5px] text-[var(--ink-muted)] ml-1">@{author.username}</span>
                  </span>
                </button>
              {/each}
              {#if mentionSuggestions.length === 0 && /^\d{15,22}$/.test(mentionQuery.trim())}
                <button
                  type="button"
                  role="option"
                  aria-selected="true"
                  onmousedown={(e) => {
                    e.preventDefault();
                    addAuthorFilter('mention_ids', mentionQuery.trim());
                  }}
                  onclick={() => addAuthorFilter('mention_ids', mentionQuery.trim())}
                  onkeydown={(e) => {
                    if (e.key === 'Escape') {
                      e.preventDefault();
                      e.stopPropagation();
                      mentionMenuOpen = false;
                      mentionInputRef?.focus();
                    }
                  }}
                  class="w-full px-2.5 py-1.5 text-left text-xs hover:bg-[var(--bg-hover)] text-[var(--accent)] font-mono-meta cursor-pointer"
                >
                  Mentions user ID {mentionQuery.trim()}
                </button>
              {/if}
            </div>
          {/if}
        </div>
      </div>
    </div>

    <label class="inline-flex items-center gap-2 text-[12px] text-[var(--ink-primary)] cursor-pointer">
      <input
        type="checkbox"
        checked={Boolean(imp.filters.exclude_bots)}
        onchange={() => imp.updateFilters({ ...imp.filters, exclude_bots: !imp.filters.exclude_bots })}
        class="accent-[var(--accent)] cursor-pointer"
      />
      <span>Exclude bots and webhooks</span>
    </label>

    <!-- Keyword & Domain -->
    <div class="grid grid-cols-1 sm:grid-cols-2 gap-4">
      <label class="block space-y-1.5">
        <span class="text-[12px] font-medium text-[var(--ink-primary)]">Keyword</span>
        <input
          type="text"
          value={imp.filters.keyword ?? ''}
          oninput={(e) => imp.updateFilters({ ...imp.filters, keyword: (e.currentTarget as HTMLInputElement).value })}
          placeholder="Contains text or phrase…"
          class="w-full h-8 px-2.5 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent)] text-xs text-[var(--ink-primary)] outline-none"
        />
      </label>

      <div class="space-y-1.5">
        <label for="imp-filter-domain" class="block text-[12px] font-medium text-[var(--ink-primary)]">
          Link domain
        </label>
        <div class="flex items-center gap-1.5">
          <input
            id="imp-filter-domain"
            type="text"
            bind:value={domainDraft}
            onkeydown={(e) => {
              if (e.key === 'Enter') {
                e.preventDefault();
                addDomain();
              }
            }}
            placeholder="e.g. shadertoy.com, github.com"
            class="flex-1 h-8 px-2.5 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent)] font-mono-meta text-xs text-[var(--ink-primary)] outline-none"
          />
          <button
            type="button"
            disabled={!normalizeDomainInput(domainDraft)}
            onclick={addDomain}
            class="h-8 px-2.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium text-[var(--ink-primary)] transition-colors duration-100 cursor-pointer disabled:opacity-45 shrink-0"
          >
            Add
          </button>
        </div>
      </div>
    </div>

    {#if imp.runError || imp.batchError}
      <div role="alert" class="rounded-lg bg-[var(--status-danger-soft)] p-3 text-[11.5px] text-[var(--status-danger-ink)] flex items-start gap-2">
        <Icon name="alert-circle" size={14} class="shrink-0 mt-0.5" />
        <span>{imp.runError || imp.batchError}</span>
      </div>
    {/if}
  </div>

  {#if datePopoverOpen && dateTrigger}
    <DateFilterPopover
      value={imp.dateFilter}
      trigger={dateTrigger}
      onClose={() => (datePopoverOpen = false)}
      onChange={(next) => imp.setDateFilter(next)}
    />
  {/if}

  <!-- Footer -->
  <div class="px-6 py-3 border-t border-[var(--border-hairline)] flex flex-wrap items-center justify-between gap-2 shrink-0 bg-[var(--bg-elevated)]">
    <button
      type="button"
      onclick={onBack}
      class="min-h-8 px-3 py-1.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium leading-tight text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer"
    >
      <Icon name="arrow-left" size={13} />
      <span>Channels</span>
    </button>

    <div class="flex flex-wrap items-center justify-end gap-2">
      <button
        type="button"
        disabled={imp.batchSyncing || imp.runBusy}
        onclick={onSkipAndImport}
        class="min-h-8 px-3 py-1.5 rounded-md border border-[var(--border-subtle)] hover:border-[var(--border-strong)] bg-[var(--bg-canvas)] text-xs font-medium leading-tight text-center text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] transition-colors duration-100 cursor-pointer disabled:opacity-45"
      >
        {imp.runBusy ? 'Starting…' : 'Skip preview & import all matching'}
      </button>
      <button
        type="button"
        disabled={imp.batchSyncing || imp.runBusy}
        onclick={onPreview}
        class="min-h-8 px-3.5 py-1.5 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-xs font-medium leading-tight inline-flex items-center gap-1.5 transition-colors duration-100 cursor-pointer disabled:opacity-45"
      >
        <span>{imp.batchSyncing ? 'Preparing…' : 'Preview & Curate'}</span>
        <Icon name="arrow-right" size={13} />
      </button>
    </div>
  </div>
</div>
