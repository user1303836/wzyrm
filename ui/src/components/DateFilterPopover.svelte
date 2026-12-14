<script lang="ts">
  import { autofocus, escape, focusPanel } from '../lib/focus';
  import {
    buildPresetDateFilter,
    resolveDateFilterParams,
    toLocalYMD,
    type DateFilterMode,
    type DateFilterPreset,
    type DateFilterValue
  } from '../lib/dateFilter';
  import Icon from './Icon.svelte';

  let {
    value = null,
    compact = false,
    onChange
  }: {
    value: DateFilterValue | null;
    compact?: boolean;
    onChange: (next: DateFilterValue | null) => void;
  } = $props();

  let open = $state(false);
  let firstDate = $state<HTMLInputElement>();
  let draftMode = $state<DateFilterMode>('range');
  let draftFrom = $state('');
  let draftTo = $state('');

  const resolved = $derived(resolveDateFilterParams(value));

  const presets: { id: DateFilterPreset; label: string }[] = [
    { id: 'today', label: 'Today' },
    { id: '7d', label: 'Last 7d' },
    { id: '30d', label: 'Last 30d' },
    { id: 'month', label: 'This month' }
  ];

  const modes: { id: DateFilterMode; label: string }[] = [
    { id: 'range', label: 'Range' },
    { id: 'exact', label: 'Exact' },
    { id: 'after', label: 'After' },
    { id: 'before', label: 'Before' }
  ];

  function openPopover() {
    if (open) {
      open = false;
      return;
    }
    const today = toLocalYMD(new Date());
    if (value) {
      draftMode = value.mode;
      draftFrom = value.from ?? '';
      draftTo = value.to ?? '';
    } else {
      draftMode = 'range';
      draftFrom = today;
      draftTo = today;
    }
    open = true;
  }

  function applyPreset(preset: DateFilterPreset) {
    const next = buildPresetDateFilter(preset);
    onChange(next);
    open = false;
  }

  function applyDraft(e: SubmitEvent) {
    e.preventDefault();
    if (draftMode === 'exact') {
      if (!draftFrom) return;
      onChange({ mode: 'exact', from: draftFrom });
    } else if (draftMode === 'after') {
      if (!draftFrom) return;
      onChange({ mode: 'after', from: draftFrom });
    } else if (draftMode === 'before') {
      if (!draftTo) return;
      onChange({ mode: 'before', to: draftTo });
    } else {
      if (!draftFrom && !draftTo) return;
      onChange({ mode: 'range', from: draftFrom || undefined, to: draftTo || undefined });
    }
    open = false;
  }

  function clearFilter(e?: MouseEvent) {
    e?.stopPropagation();
    onChange(null);
    open = false;
  }

  const canApply = $derived(
    draftMode === 'exact' || draftMode === 'after'
      ? Boolean(draftFrom)
      : draftMode === 'before'
        ? Boolean(draftTo)
        : Boolean(draftFrom || draftTo)
  );
</script>

<div class="relative shrink-0">
  <div
    class={`h-7 rounded-md border inline-flex items-center transition ${
      resolved
        ? 'bg-[var(--accent-soft)] border-[var(--accent-border)] text-[var(--accent)]'
        : 'bg-[var(--bg-subtle)] border-[var(--border-hairline)] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:border-[var(--border-subtle)]'
    }`}
  >
    <button
      type="button"
      data-date-filter-trigger
      onclick={openPopover}
      aria-expanded={open}
      aria-haspopup="dialog"
      title="Filter by date"
      class="h-full px-2 inline-flex items-center gap-1.5 text-[11.5px] font-medium cursor-pointer"
    >
      <Icon name="calendar" size={12} />
      {#if resolved}
        <span class="font-mono-meta text-[11px] whitespace-nowrap max-w-[130px] truncate">{resolved.label}</span>
      {:else}
        <span class={compact ? 'hidden 2xl:inline' : 'hidden sm:inline'}>Date</span>
      {/if}
    </button>

    {#if resolved}
      <button
        type="button"
        data-date-filter-clear
        onclick={clearFilter}
        class="h-full pr-1.5 pl-0.5 inline-flex items-center text-[var(--accent)] hover:opacity-75 cursor-pointer"
        title="Clear date filter"
        aria-label="Clear date filter"
      >
        <Icon name="x" size={11} />
      </button>
    {/if}
  </div>

  {#if open}
    <button
      type="button"
      aria-label="Close date filter"
      onclick={() => (open = false)}
      class="fixed inset-0 z-30 cursor-default"
    ></button>

    <div
      data-date-filter-popover
      tabindex="-1"
      use:focusPanel
      use:escape={() => open = false}
      role="dialog"
      aria-label="Date filter"
      class="absolute right-0 top-[calc(100%+6px)] z-40 w-[276px] max-w-[calc(100vw-24px)] rounded-xl bg-[var(--bg-elevated)] border border-[var(--border-subtle)] p-3 space-y-3 text-xs animate-item-in"
      style="box-shadow: var(--shadow-popover);"
    >
      <div class="space-y-1.5">
        <div class="text-[11px] font-medium text-[var(--ink-muted)]">Quick presets</div>
        <div class="grid grid-cols-2 gap-1.5">
          {#each presets as p (p.id)}
            <button
              type="button"
              onclick={() => applyPreset(p.id)}
              class={`h-7 px-2 rounded-md border text-[11.5px] font-medium transition cursor-pointer ${
                value?.preset === p.id
                  ? 'border-[var(--accent)] bg-[var(--accent-soft)] text-[var(--accent)]'
                  : 'border-[var(--border-hairline)] bg-[var(--bg-canvas)] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:border-[var(--border-strong)]'
              }`}
            >
              {p.label}
            </button>
          {/each}
        </div>
      </div>

      <div class="pt-2.5 border-t border-[var(--border-hairline)] space-y-2.5">
        <div class="grid grid-cols-4 bg-[var(--bg-subtle)] p-0.5 rounded-md border border-[var(--border-hairline)]">
          {#each modes as m (m.id)}
            <button
              type="button"
              onclick={() => {
                if (draftMode === m.id) firstDate?.focus();
                else draftMode = m.id;
              }}
              class={`h-6 rounded-sm text-[11px] transition cursor-pointer ${
                draftMode === m.id
                  ? 'bg-[var(--bg-canvas)] text-[var(--ink-primary)] font-medium'
                  : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)]'
              }`}
            >
              {m.label}
            </button>
          {/each}
        </div>

        <form onsubmit={applyDraft} class="space-y-2.5">
          {#if draftMode === 'range'}
            <div class="grid grid-cols-2 gap-2">
              <label class="flex flex-col gap-1">
                <span class="text-[10.5px] text-[var(--ink-muted)]">From</span>
                <input
                  type="date"
                  bind:this={firstDate} use:autofocus
                  bind:value={draftFrom}
                  class="h-7 px-2 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent-border)] font-mono-meta text-[11px] text-[var(--ink-primary)] outline-none"
                />
              </label>
              <label class="flex flex-col gap-1">
                <span class="text-[10.5px] text-[var(--ink-muted)]">To</span>
                <input
                  type="date"
                  bind:value={draftTo}
                  class="h-7 px-2 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent-border)] font-mono-meta text-[11px] text-[var(--ink-primary)] outline-none"
                />
              </label>
            </div>
          {:else if draftMode === 'exact'}
            <label class="flex flex-col gap-1">
              <span class="text-[10.5px] text-[var(--ink-muted)]">On date</span>
              <input
                type="date"
                bind:this={firstDate} use:autofocus
                bind:value={draftFrom}
                class="h-7 px-2 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent-border)] font-mono-meta text-[11.5px] text-[var(--ink-primary)] outline-none"
              />
            </label>
          {:else if draftMode === 'after'}
            <label class="flex flex-col gap-1">
              <span class="text-[10.5px] text-[var(--ink-muted)]">On or after</span>
              <input
                type="date"
                bind:this={firstDate} use:autofocus
                bind:value={draftFrom}
                class="h-7 px-2 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent-border)] font-mono-meta text-[11.5px] text-[var(--ink-primary)] outline-none"
              />
            </label>
          {:else}
            <label class="flex flex-col gap-1">
              <span class="text-[10.5px] text-[var(--ink-muted)]">On or before</span>
              <input
                type="date"
                bind:this={firstDate} use:autofocus
                bind:value={draftTo}
                class="h-7 px-2 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent-border)] font-mono-meta text-[11.5px] text-[var(--ink-primary)] outline-none"
              />
            </label>
          {/if}

          <div class="flex items-center justify-between gap-2 pt-0.5">
            {#if resolved}
              <button
                type="button"
                onclick={clearFilter}
                class="h-7 px-2 rounded-md text-[11.5px] text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
              >
                Clear
              </button>
            {:else}
              <span></span>
            {/if}

            <button
              type="submit"
              disabled={!canApply}
              class="h-7 px-3 rounded-md bg-[var(--action-primary-bg)] hover:bg-[var(--action-primary-hover)] text-[var(--action-primary-ink)] text-[11.5px] font-medium transition cursor-pointer disabled:opacity-40"
            >
              Apply
            </button>
          </div>
        </form>
      </div>
    </div>
  {/if}
</div>
