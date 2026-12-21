<script lang="ts">
  import { isCompositionKey } from '../lib/hotkeys';
  import { platformGroups } from '../lib/mediaPlatforms';
  import type { SupportedPlatformStatus } from '../lib/types';
  import Icon from './Icon.svelte';

  let { supported, platforms, onChange }: {
    supported?: SupportedPlatformStatus[] | string[];
    platforms: Record<string, boolean>;
    onChange: (ids: string[], enabled: boolean) => void;
  } = $props();

  let query = $state('');
  let expanded = $state('');
  const filtering = $derived(!!query.trim());
  const groups = $derived(platformGroups(supported, platforms, query));
  const visible = $derived(groups.flatMap(group => group.sources));
  const enabled = $derived(visible.filter(p => p.enabled).length);
  const all = $derived(enabled === visible.length);
</script>

<div class="media-sources">
  <div class="tools">
    <label class="filter">
      <Icon name="search" size={14} />
      <input type="search" aria-label="Filter platforms" placeholder="Filter platforms"
        bind:value={query} onkeydown={e => {
          if (!isCompositionKey(e) && e.key === 'Escape' && query) { e.stopPropagation(); query = ''; }
        }} />
    </label>
    <span class="count font-mono-meta" aria-live="polite">{enabled} of {visible.length} on</span>
    {#if visible.length}
      <button type="button" class="bulk" onclick={() => onChange(visible.map(p => p.id), !all)}>
        {all ? 'Disable' : 'Enable'} {filtering ? 'matches' : 'all'}
      </button>
    {/if}
  </div>
  {#each groups as group (group.title)}
    {@const open = filtering || expanded === group.title}
    {@const count = group.sources.filter(p => p.enabled).length}
    {@const checked = count === group.sources.length}
    <div class="group-row">
      <button type="button" class="disclosure" aria-expanded={open}
        disabled={filtering} onclick={() => expanded = open ? '' : group.title}>
        <Icon name={group.icon} size={15} />
        <span>{group.title}</span>
        {#if !filtering}<Icon name={open ? 'chevron-down' : 'chevron-right'} size={13} />{/if}
        <span class="count font-mono-meta">{count}/{group.sources.length}</span>
      </button>
      <button type="button" role="checkbox" class="group-check"
        aria-label={group.title + (filtering ? ' matches' : '')}
        aria-checked={checked || count === 0 ? checked : 'mixed'}
        title={(checked ? 'Disable ' : 'Enable ') + group.title.toLowerCase() + (filtering ? ' matches' : '')}
        onclick={() => onChange(group.sources.map(p => p.id), !checked)}>
        <span class="mark">
          {#if count}<Icon name={checked ? 'check' : 'minus'} size={13} />{/if}
        </span>
      </button>
    </div>
    {#if open}
      <div class="choices">
        {#each group.sources as platform (platform.id)}
          <button type="button" role="checkbox" aria-checked={platform.enabled}
            onclick={() => onChange([platform.id], !platform.enabled)}>
            <span class="mark">{#if platform.enabled}<Icon name="check" size={13} />{/if}</span>
            {platform.label}
          </button>
        {/each}
      </div>
    {/if}
  {:else}
    <div class="empty">No matching platforms</div>
  {/each}
</div>

<style>
  .media-sources { color: var(--ink-primary); font-size: 12px; }
  .tools, .filter, .group-row, button { display: flex; align-items: center; }
  .tools { gap: 10px; flex-wrap: wrap; margin-bottom: 7px; }
  .filter {
    flex: 1 1 140px;
    gap: 6px;
    min-width: 0;
    max-width: 100%;
    height: 28px;
    padding: 0 8px;
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    border-radius: var(--radius-control);
  }
  .filter:focus-within { outline: 1.5px solid var(--accent); }
  input { min-width: 0; width: 100%; color: var(--ink-primary); outline: none; }
  .filter input:focus-visible { outline: none !important; }
  input::placeholder { color: var(--ink-secondary); }
  .count { margin-left: auto; font-size: 11px; color: var(--ink-secondary); white-space: nowrap; }
  .bulk { font-size: 11.5px; font-weight: 500; padding: 4px 6px; }
  button { gap: 7px; border-radius: var(--radius-control); text-align: left; min-height: 28px; }
  button:enabled { cursor: pointer; }
  button:enabled:hover { background: var(--bg-hover); }
  .group-row { min-height: 34px; gap: 3px; border-top: 1px solid var(--border-hairline); }
  .disclosure { gap: 8px; flex: 1; padding: 0 6px; font-weight: 500; }
  .disclosure :global(svg) { color: var(--ink-secondary); flex-shrink: 0; }
  .group-check { justify-content: center; width: 30px; }
  .mark {
    display: grid;
    place-content: center;
    flex-shrink: 0;
    width: 15px;
    height: 15px;
    border-radius: 4px;
    border: 1px solid var(--ink-muted);
  }
  [aria-checked="true"] .mark, [aria-checked="mixed"] .mark {
    color: var(--accent-fg);
    background: var(--accent);
    border-color: var(--accent);
  }
  .choices {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(min(175px, 100%), 1fr));
    padding: 0 0 7px 22px;
  }
  .choices button { padding: 3px 7px; overflow-wrap: anywhere; }
  .empty { padding: 8px 0; text-align: center; color: var(--ink-secondary); }
</style>
