<script lang="ts">
  import type { UtilityAction, UtilityId } from '../lib/workspace';
  import Icon from './Icon.svelte';

  let { actions, onAction }: {
    actions: UtilityAction[];
    onAction: (id: UtilityId, button: HTMLButtonElement) => void;
  } = $props();

  let tooltip = $state<{ id: UtilityId; top: number } | null>(null);

  function reveal(id: UtilityId, button: HTMLButtonElement) {
    const rect = button.getBoundingClientRect();
    tooltip = { id, top: rect.top + rect.height / 2 };
  }
</script>

<nav data-wzyrm-part="utility-rail" aria-label="Workspace tools" class="hidden md:flex flex-col"
  onscroll={() => tooltip = null}>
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
      onpointerenter={(e) => { if (e.pointerType !== 'touch') reveal(action.id, e.currentTarget); }}
      onpointerleave={() => tooltip = null}
      onfocus={(e) => { if (e.currentTarget.matches(':focus-visible')) reveal(action.id, e.currentTarget); }}
      onblur={() => tooltip = null}
      onkeydown={(e) => {
        if (tooltip && e.key === 'Escape') {
          e.preventDefault();
          tooltip = null;
        }
      }}
      onclick={(e) => { tooltip = null; onAction(action.id, e.currentTarget); }}
    >
      <Icon name={action.icon} size={16} />
      {#if action.indicator}<span class="indicator" aria-hidden="true"></span>{/if}
      {#if tooltip?.id === action.id}
        <span role="tooltip" style:top={`clamp(18px, ${tooltip.top}px, 100dvh - 18px)`}>
          {action.label}
          {#if action.shortcut}<kbd>{action.shortcut}</kbd>{/if}
        </span>
      {/if}
    </button>
  {/each}
</nav>

<style>
  nav {
    width: var(--utility-width);
    flex: none;
    align-items: center;
    gap: 5px;
    padding: max(0px, (var(--titlebar-height) - 32px) / 2) 0 6px;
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
  [role="tooltip"] {
    position: fixed;
    right: calc(var(--utility-width) + 4px);
    transform: translateY(-50%);
    z-index: 60;
    pointer-events: none;
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 28px;
    padding: 4px 8px;
    font-size: 12px;
    font-weight: 500;
    line-height: 16px;
    white-space: nowrap;
    border-radius: var(--radius-control);
    background: var(--bg-elevated);
    color: var(--ink-primary);
    border: 1px solid var(--border-subtle);
    box-shadow: var(--shadow-toolbar);
  }
  kbd {
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    padding-inline: 4px;
    border-radius: 4px;
    font: 11px/17px var(--font-mono);
  }
</style>
