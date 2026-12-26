<script lang="ts">
  import { openButtonMenu } from '../lib/contextMenu';
  import type { ViewMode } from '../lib/workspace';
  import Icon from './Icon.svelte';

  let { modes, current, mobile, expanded, shortcut, onChange }: {
    modes: ViewMode[];
    current: ViewMode;
    mobile: boolean;
    expanded: boolean;
    shortcut: string;
    onChange: (mode: ViewMode) => void;
  } = $props();

  const views = {
    stream: { label: 'Stream', icon: 'list' },
    grid: { label: 'Grid', icon: 'grid' },
    semantic: { label: 'Semantic', icon: 'semantic-grid' },
    list: { label: 'List', icon: 'table' }
  } as const;

  function open(trigger: HTMLButtonElement) {
    openButtonMenu(trigger, modes.map(mode => ({
      kind: 'action', id: mode, ...views[mode], checked: current === mode, onSelect: () => onChange(mode)
    })));
  }
</script>

{#if mobile}
  <button type="button" class="header-button" data-view-switch aria-haspopup="menu" aria-expanded={expanded}
    aria-label={`View mode, ${views[current].label}`} onclick={e => open(e.currentTarget)}>
    <Icon name={views[current].icon} />
  </button>
{:else}
  <div class="view-switch" role="group" aria-label="View mode">
    {#each modes as mode}
      <button type="button" class="header-button" aria-pressed={current === mode} aria-label={views[mode].label}
        data-view-mode={mode} data-shortcut={shortcut} onclick={() => onChange(mode)}>
        <Icon name={views[mode].icon} size={14} />
        <span class="hidden @[520px]/toolbar:inline">{views[mode].label}</span>
      </button>
    {/each}
  </div>
{/if}
