<script lang="ts">
  import { untrack } from 'svelte';
  import { autofocus } from '../lib/focus';
  import type { Channel, Tag } from '../lib/types';
  import TagLabel from './TagLabel.svelte';
  import {
    capitalize, colorNames, dateLabel, datePresets, durationParts, formats, orientations, typeLabels, usageLabels,
    type FilterPanel, type SearchFilter
  } from '../lib/searchFilters';

  let {
    panel, edit, usageSearch, channels, tags, devices, apply, active, left, top
  }: {
    panel: FilterPanel;
    edit?: SearchFilter;
    usageSearch: boolean;
    channels: Channel[];
    tags: Tag[];
    devices: string[];
    apply: (token: string) => void;
    active: (kind: string, value: string) => boolean;
    left: number;
    top: number;
  } = $props();

  const initial = untrack(() => edit);
  const duration = durationParts(initial?.kind === 'duration' ? initial.value : '');
  let operator = $state(duration?.operator ?? '>=');
  let amount = $state<number | undefined>(duration ? Number(duration.number) : 10);
  let unit = $state<string>(duration?.unit ?? 'm');
  let value = $state(initial && ['ext', 'device', 'from', 'in', 'tag', 'domain', 'url', 'color'].includes(initial.kind) ? initial.value : '');
  let location = $state(initial?.kind === 'tag' ? 'tag' : 'in');
  let when = $state(initial?.kind === 'before' || initial?.kind === 'after' ? initial.kind : 'date');
  let day = $state(initial?.value.match(/^\d{4}-\d\d-\d\d/)?.[0] ?? '');
  const deviceKey = $derived(edit?.kind === 'from' ? 'from' : 'device');
  const clean = $derived(value.trim().replace(/["\n]/g, ''));
  const types = $derived(Object.keys(typeLabels).slice(panel === 'More' ? 5 : 0));
  const places = $derived(location === 'in' ? channels.map(c => c.slug) : tags.map(t => t.name));
  const suggestions = $derived(places.filter(p => !clean || clean === edit?.value || p.toLowerCase().includes(clean.toLowerCase().replace(/^#/, ''))));

  function custom(kind: string, value: string) {
    if (!value) return;
    if (kind === 'color' && /^(?:[\da-f]{3}|[\da-f]{6})$/i.test(value)) value = '#' + value;
    apply(kind + ':' + (/\s/.test(value) ? '"' + value + '"' : value));
  }
</script>

{#snippet option(kind: string, val: string, label: string)}
  <button type="button" aria-pressed={active(kind, val)} onclick={() => custom(kind, val)}>
    {#if kind === 'tag'}<TagLabel name={val} />{:else}{label}{/if}
  </button>
{/snippet}

{#snippet field(kind: string, label: string)}
  <form onsubmit={(e) => { e.preventDefault(); custom(kind, clean); }}>
    <input aria-label={label} placeholder={label} bind:value autocomplete="off" spellcheck="false" />
    <button disabled={!clean}>Apply</button>
  </form>
{/snippet}

<div class="filter-menu" role="group" aria-label={panel + ' filters'} tabindex="-1" use:autofocus
  style:left={left + 'px'} style:top={top + 'px'} style:max-height={`calc(100% - ${top + 8}px)`} data-filter-menu>
  {#if panel === 'Type' || panel === 'More'}
    <div class="options">
      {#each types as type}
        {@render option('type', type, typeLabels[type])}
      {/each}
      {#if panel === 'More'}
        {@render option('used', 'true', 'Recently used')}
        {@render option('pinned', 'true', 'Pinned')}
        {@render option('pinned', 'false', 'Unpinned')}
      {/if}
    </div>
    {#if panel === 'More'}
      {#if usageSearch}
        <h4>Usage</h4>
        <div class="options">
          {@render option('used', '7d', 'Last 7 days')}
          {@render option('used', '30d', 'Last 30 days')}
          {#each Object.entries(usageLabels) as [value, label]}
            {@render option('action', value, label)}
          {/each}
        </div>
      {/if}
      <h4>Website</h4>
      {#if edit?.kind === 'url'}
        {@render field('url', 'Page URL')}
      {:else}
        {@render field('domain', 'Domain')}
      {/if}
    {/if}
  {:else if panel === 'When'}
    <div class="choices">
      {#each datePresets as date}
        {@render option('date', date, dateLabel(date))}
      {/each}
    </div>
    <form onsubmit={(e) => { e.preventDefault(); custom(when, day); }}>
      <select aria-label="Date range" bind:value={when}>
        <option value="date">On</option><option value="after">After</option><option value="before">Before</option>
      </select>
      <input type="date" aria-label="Date" bind:value={day} />
      <button disabled={!day}>Apply</button>
    </form>
  {:else if panel === 'Where'}
    <div class="options">
      <button aria-pressed={location === 'in'} onclick={() => { location = 'in'; value = ''; }}>Channel</button>
      <button aria-pressed={location === 'tag'} onclick={() => { location = 'tag'; value = ''; }}>Tag</button>
    </div>
    {@render field(location, location === 'in' ? 'Channel name' : 'Tag name')}
    <div class="places">
      {#each suggestions as place}
        {@render option(location, place, location === 'in' ? '#' + place : place)}
      {/each}
    </div>
  {:else if panel === 'Device'}
    <div class="options">
      {#each devices as device}
        {@render option(deviceKey, device, device === 'phone' ? 'Phone' : device)}
      {/each}
    </div>
    {@render field(deviceKey, deviceKey === 'device' ? 'Device name' : 'Device or author')}
  {:else if panel === 'Color'}
    <div class="choices colors">
      {#each colorNames as color}
        <button aria-pressed={active('color', color)} onclick={() => custom('color', color)}>
          <span style:background-color={color}></span>{capitalize(color)}
        </button>
      {/each}
    </div>
    {@render field('color', 'Hex color')}
  {:else if panel === 'Format'}
    <div class="choices">
      {#each orientations as orient}
        {@render option('orient', orient, capitalize(orient))}
      {/each}
      {@render option('is', 'screenshot', 'Screenshot')}
    </div>
    <h4>File format</h4>
    <div class="options">
      {#each formats as ext}
        {@render option('ext', ext, '.' + ext)}
      {/each}
    </div>
    {@render field('ext', 'File extension')}
  {/if}
  {#if panel === 'More' || panel === 'Format'}
    <h4>Duration</h4>
    <form class="duration" onsubmit={(e) => { e.preventDefault(); custom('duration', operator + amount + unit); }}>
      <select aria-label="Duration comparison" bind:value={operator}>
        <option value=">=">At least</option><option value="<">Under</option>
        <option value=">">Over</option><option value="<=">At most</option><option value="=">Exactly</option>
      </select>
      <input type="number" min="0" step="any" aria-label="Duration" bind:value={amount} />
      <select aria-label="Duration unit" bind:value={unit}>
        <option value="m">min</option><option value="s">sec</option><option value="h">hr</option><option value="ms">ms</option>
      </select>
      <button disabled={amount == null}>Apply</button>
    </form>
  {/if}
</div>

<style>
  .filter-menu {
    position: absolute;
    z-index: 2;
    overflow: auto;
    width: min(302px, calc(100% - 16px));
    padding: 8px;
    background: var(--bg-elevated);
    color: var(--ink-secondary);
    box-shadow: var(--shadow-popover);
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-card);
    font-size: 12px;
  }
  .filter-menu:focus { outline: none; }
  .options, form { display: flex; gap: 4px; flex-wrap: wrap; }
  .choices { display: grid; grid-template-columns: 1fr 1fr; gap: 2px; }
  .places { display: grid; margin-top: 6px; max-height: 190px; overflow-y: auto; }
  h4 { font-size: 11px; margin: 8px 0 4px; padding: 8px 6px 0; border-top: 1px solid var(--border-hairline); color: var(--ink-muted); }
  button, input, select { min-width: 0; border-radius: var(--radius-control); padding: 6px 8px; }
  button { cursor: pointer; text-align: left; word-break: break-word; }
  button:hover { color: var(--ink-primary); background: var(--bg-hover); }
  button[aria-pressed="true"] { background: var(--accent-soft); color: var(--accent); }
  button:focus-visible, input:focus-visible, select:focus-visible { outline: 2px solid var(--accent); outline-offset: -2px; }
  .colors button { display: flex; align-items: center; gap: 8px; }
  .colors span { width: 13px; height: 13px; border: 1px solid var(--sample-edge); background-clip: border-box; border-radius: 50%; }
  form { margin-top: 7px; flex-wrap: nowrap; }
  input, select { background: var(--bg-canvas); border: 1px solid var(--border-subtle); color: var(--ink-primary); }
  input { flex: 1; font-variant-numeric: tabular-nums; }
  input::placeholder { color: var(--ink-muted); }
  select { padding: 4px; }
  form button:enabled { background: var(--action-primary-bg); color: var(--action-primary-ink); }
  form button:disabled { cursor: default; background: var(--bg-subtle); color: var(--ink-muted); }
</style>
