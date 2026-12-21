<script lang="ts">
  import { isPlainKey } from '../lib/hotkeys';
  import { tick } from 'svelte';
  import { shelfKinds, type ShelfKind, type ShelfLayout, type ShelfSort } from '../lib/shelfView';
  import Icon from './Icon.svelte';

  let { detached, small, narrow, kinds, total, matches, picked, onSelectAll, onClose, onBrowse,
    layout = $bindable(), query = $bindable(), sort = $bindable(), kind = $bindable() }: {
    detached: boolean;
    small: boolean;
    narrow: boolean;
    kinds: ShelfKind[];
    total: number;
    matches: number;
    picked: number;
    onSelectAll: () => void;
    onClose: () => void;
    onBrowse: () => void;
    layout: ShelfLayout;
    query: string;
    sort: ShelfSort;
    kind: ShelfKind;
  } = $props();

  let input: HTMLInputElement;
  let searching = $state(false);
  const options = { added: 'Added order', name: 'Name', type: 'Type', channel: 'Channel' };
  async function search() {
    searching = !searching;
    if (!searching) query = '';
    await tick();
    if (searching) input?.focus();
  }
</script>

<header data-tauri-drag-region={detached ? '' : undefined} class:small>
  {#if !small || !searching}
    <strong data-tauri-drag-region={detached ? '' : undefined}>
      <Icon name="layers" size={16} /> Shelf <span>{total}</span>
    </strong>
  {/if}
  <div class="space" data-tauri-drag-region={detached ? '' : undefined}></div>
  {#if small}
    {#if searching}{@render searchBox()}{/if}
    <button type="button" aria-label={searching ? 'Close shelf search' : 'Search shelf'} title="Search shelf" onclick={search}>
      <Icon name={searching ? 'x' : 'search'} size={15} />
    </button>
  {:else if !narrow}
    {@render searchBox()}
  {/if}
  {#if !(small && searching)}
    <label class="order" title="Sort shelf">
      {#if narrow}<Icon name="sliders" size={15} />
      {:else}{options[sort]}<Icon name="chevron-down" size={13} />{/if}
      <select bind:value={sort} aria-label="Sort shelf">
        {#each Object.entries(options) as [value, label]}
          <option {value}>{label}</option>
        {/each}
      </select>
    </label>
    <div class="switch">
      <button type="button" title="Shelf grid" aria-label="Shelf grid" aria-pressed={layout === 'grid'} onclick={() => layout = 'grid'}>
        <Icon name="grid" size={15} />
      </button>
      <button type="button" title="Shelf list" aria-label="Shelf list" aria-pressed={layout === 'list'} onclick={() => layout = 'list'}>
        <Icon name="list" size={15} />
      </button>
    </div>
  {/if}
  <button type="button" class="close" title={detached ? 'Close shelf window' : 'Close shelf browser'}
    aria-label={detached ? 'Close shelf window' : 'Close shelf browser'} onclick={onClose}>
    <Icon name="x" size={16} />
  </button>
</header>

{#snippet searchBox()}
  <div class="search">
    <Icon name="search" size={14} />
    <input bind:this={input} type="search" placeholder="Search shelf" aria-label="Search shelf" bind:value={query}
      onkeydown={e => {
        if (isPlainKey(e) && (e.key === 'ArrowDown' || e.key === 'Enter')) {
          e.preventDefault();
          e.stopPropagation();
          if (matches) onBrowse();
        }
      }} />
  </div>
{/snippet}

{#if !small}
  <div class="tools">
    {#if narrow}{@render searchBox()}{/if}
    {#if kinds.length > 1}
      <div class="filters" role="group" aria-label="Filter shelf">
        {#each ['all', ...kinds] as value}
          <button type="button" aria-pressed={kind === value} onclick={() => kind = value as ShelfKind}>
            {shelfKinds[value as ShelfKind]}
          </button>
        {/each}
      </div>
    {/if}
    <div class="space"></div>
    {#if query || kind !== 'all'}<span class="matches">{matches} of {total}</span>{/if}
    <button type="button" class="select" disabled={!matches} onclick={onSelectAll}>
      {matches && picked === matches ? 'Deselect all' : 'Select all'}
    </button>
  </div>
{/if}

<style>
  header, strong, .tools, .filters, button, .search, .order, .switch { display: flex; align-items: center; }
  header { min-height: 48px; flex: none; gap: 8px; padding: 10px 12px 7px 16px; }
  header[data-tauri-drag-region] { cursor: move; }
  strong { gap: 7px; font-weight: 600; letter-spacing: -.015em; font-size: 15px; }
  strong :global(svg) { pointer-events: none; }
  strong span, .matches { color: var(--ink-secondary); font: 11px/16px var(--font-mono); font-variant-numeric: tabular-nums; }
  strong span { background: var(--shelf-well); border-radius: 4px; padding: 1px 5px; }
  .space { flex: 1; align-self: stretch; }
  .small { min-height: 36px; padding: 4px 7px 4px 12px; gap: 4px; border-bottom: 1px solid var(--border-hairline); }
  .small strong { font-size: 13px; }
  .search { gap: 6px; min-width: 0; width: clamp(144px, 25%, 228px); padding: 0 8px; height: 28px; background: var(--shelf-well); border-radius: var(--radius-control); color: var(--ink-secondary); }
  .search:focus-within, .order:focus-within { outline: 2px solid var(--accent); outline-offset: 1px; }
  input { color: var(--ink-primary); font-size: 12px; min-width: 0; width: 100%; outline: none; }
  input:focus-visible { outline: none !important; }
  input::placeholder { color: var(--ink-secondary); }
  .switch { padding: 2px; background: var(--shelf-well); border-radius: var(--radius-control); }
  button, .order { justify-content: center; padding: 0 7px; gap: 5px; height: 27px; cursor: pointer; font: 500 12px/16px var(--font-sans); border-radius: var(--radius-control); color: var(--ink-secondary); }
  button:disabled { cursor: default; opacity: .6; }
  .switch button { height: 23px; border-radius: 4px; }
  button:enabled:hover, .order:hover { color: var(--ink-primary); background: var(--bg-hover); }
  .switch button[aria-pressed=true] { background: var(--bg-elevated); color: var(--ink-primary); box-shadow: inset 0 0 0 1px var(--border-subtle); }
  .order { position: relative; }
  .order select { position: absolute; inset: 0; height: 100%; width: 100%; opacity: 0; cursor: pointer; }
  .tools { gap: 6px; padding: 0 10px 7px; flex: none; border-bottom: 1px solid var(--border-hairline); }
  .tools button { height: 24px; white-space: nowrap; }
  .filters { gap: 2px; overflow-x: auto; scrollbar-width: none; }
  .filters button[aria-pressed=true] { background: var(--bg-selected); color: var(--ink-primary); }
  .matches { white-space: nowrap; }
  .tools .search, .small .search { flex: 1 0 45%; }
  .tools:has(.search) { flex-wrap: wrap; }
  .tools:has(.search) .filters { order: 1; width: 100%; }
  .tools:has(.search) .space { flex: none; }
  @container (max-width: 380px) {
    header { gap: 4px; padding: 7px 6px 6px 12px; }
    .matches { display: none; }
  }
</style>
