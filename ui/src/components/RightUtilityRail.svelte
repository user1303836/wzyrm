<script lang="ts">
  import type { UtilityAction, UtilityId } from '../lib/workspace';
  import Icon from './Icon.svelte';

  let { actions, onAction }: {
    actions: UtilityAction[];
    onAction: (id: UtilityId, button: HTMLButtonElement) => void;
  } = $props();
</script>

<nav data-wzyrm-part="utility-rail" aria-label="Workspace tools" class="hidden md:flex flex-col">
  {#each actions as action (action.id)}
    <button
      type="button"
      data-utility={action.id}
      data-date-filter-trigger={action.id === 'date' ? '' : undefined}
      class:active={action.active}
      aria-label={action.label}
      aria-pressed={action.popup ? undefined : action.active}
      aria-haspopup={action.popup}
      aria-expanded={action.popup ? action.expanded ?? action.active : undefined}
      data-tip={action.label}
      data-shortcut={action.shortcut}
      onclick={(e) => onAction(action.id, e.currentTarget)}
    >
      <Icon name={action.icon} size={16} />
      {#if action.indicator}<span class="indicator" aria-hidden="true"></span>{/if}
    </button>
  {/each}
</nav>

<style>
  nav {
    width: var(--utility-width);
    flex: none;
    align-items: center;
    gap: 5px;
    padding: max(0px, (var(--titlebar-height) - 32px) / 2) 1px 6px 0;
    background: var(--bg-sidebar);
    border-left: 1px solid var(--border-hairline);
    overflow-y: auto;
    scrollbar-width: none;
  }
  button {
    position: relative;
    display: grid;
    place-items: center;
    width: 32px;
    height: 32px;
    flex: none;
    border-radius: var(--radius-control);
    color: var(--ink-secondary);
    cursor: pointer;
    transition: background-color 90ms;
  }
  button:hover { color: var(--ink-primary); background: var(--bg-hover); }
  button:focus-visible { outline: 2px solid var(--accent); }
  button.active { color: var(--accent); background: var(--accent-soft); }
  .indicator {
    position: absolute;
    top: 5px;
    right: 5px;
    width: 4px;
    height: 4px;
    border-radius: 50%;
    background: currentColor;
  }
</style>
