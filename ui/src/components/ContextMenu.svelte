<script lang="ts">
  import { onMount, tick } from 'svelte';
  import {
    closeContextMenu,
    resolveAction,
    subscribeContextMenu,
    type ContextMenuAction,
    type ContextMenuEntry,
    type ContextMenuState,
    type ContextMenuSubmenu
  } from '../lib/contextMenu';
  import { dismissLayer } from '../lib/layerStack';
  import { isCompositionKey, isMacPlatform } from '../lib/hotkeys';
  import Icon from './Icon.svelte';

  let menu = $state<ContextMenuState>({ open: false, x: 0, y: 0, entries: [] });
  let menuEl: HTMLDivElement | undefined = $state();
  let subMenuEl: HTMLDivElement | undefined = $state();
  let posX = $state(0);
  let posY = $state(0);
  let origin = $state('left top');
  let subOrigin = $state('left center');
  let activeIdx = $state(-1);
  let alternate = $state(false);

  let openSubmenuId = $state<string | null>(null);
  let subActiveIdx = $state(-1);
  let subX = $state(0);
  let subY = $state(0);
  let subMaxHeight = $state<number>();

  const openSubmenu = $derived.by((): ContextMenuSubmenu | null => {
    if (!openSubmenuId) return null;
    const found = menu.entries.find((e) => e.kind === 'submenu' && e.id === openSubmenuId);
    return found && found.kind === 'submenu' ? found : null;
  });

  function selectableIndices(entries: ContextMenuEntry[]): number[] {
    const out: number[] = [];
    for (let i = 0; i < entries.length; i++) {
      const e = entries[i];
      if (e.kind !== 'divider' && !e.disabled) out.push(i);
    }
    return out;
  }

  $effect(() => {
    if (!menu.open) return;
    const submenu = openSubmenu && subActiveIdx >= 0;
    const list = submenu ? subMenuEl : menuEl;
    const index = submenu ? subActiveIdx : activeIdx;
    const row = list?.querySelector<HTMLElement>(`[data-cm-idx="${index}"]`);
    row?.focus({ preventScroll: true });
    row?.scrollIntoView({ block: 'nearest' });
  });

  async function clampMainPosition(rawX: number, rawY: number) {
    posX = rawX;
    posY = rawY;
    await tick();
    if (!menuEl) return;
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const rect = menuEl.getBoundingClientRect();
    const pad = 8;
    const x = Math.max(pad, menu.placement || rawX + rect.width > vw - pad ? rawX - rect.width : rawX);
    const above = menu.placement === 'below' && menu.anchor ? menu.anchor.getBoundingClientRect().top - 5 : rawY;
    const y = Math.max(pad, menu.placement !== 'left' && rawY + rect.height > vh - pad ? above - rect.height : rawY);
    posX = Math.min(x, Math.max(pad, vw - rect.width - pad));
    posY = Math.min(y, Math.max(pad, vh - rect.height - pad));
    origin = (rawX > posX + rect.width / 2 ? 'right' : 'left') +
      (rawY > posY + rect.height / 2 ? ' bottom' : ' top');
  }

  async function positionSubmenuForRow(rowEl: HTMLElement | null) {
    await tick();
    if (!menuEl || !subMenuEl) return;
    const parentRect = menuEl.getBoundingClientRect();
    const rowRect = rowEl?.getBoundingClientRect() ?? parentRect;
    const subRect = subMenuEl.getBoundingClientRect();
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const pad = 8;

    const right = parentRect.right - 2;
    const left = parentRect.left - subRect.width + 2;
    const fitsRight = right + subRect.width <= vw - pad;
    if (!fitsRight && left < pad) {
      const above = rowRect.top - pad;
      const below = vh - pad - rowRect.bottom;
      const openAbove = below < subRect.height && above > below;
      subMaxHeight = Math.max(0, (openAbove ? above : below) - 2);
      subX = Math.max(pad, Math.min(parentRect.left, vw - pad - subRect.width));
      subY = openAbove ? Math.max(pad, rowRect.top - subRect.height) : rowRect.bottom;
      subOrigin = openAbove ? 'center bottom' : 'center top';
      return;
    }
    let top = rowRect.top - 4;
    if (top + subRect.height > vh - pad) {
      top = Math.max(pad, vh - subRect.height - pad);
    }
    subX = fitsRight ? right : left;
    subY = Math.max(pad, top);
    const rowCenter = rowRect.top + rowRect.height / 2 - subY;
    subOrigin = (subX < parentRect.left ? 'right ' : 'left ') +
      Math.max(0, Math.min(rowCenter, subRect.height)) + 'px';
  }

  function triggerAction(action: ContextMenuAction, event: MouseEvent | KeyboardEvent) {
    if (action.disabled) return;
    const { onSelect } = resolveAction(action, alternate || event.altKey);
    closeContextMenu();
    void onSelect(event);
  }

  async function showSubmenu(entry: ContextMenuSubmenu, rowEl: HTMLElement | null, focusFirst = false) {
    if (entry.disabled) return;
    if (!focusFirst && menuEl) {
      const rect = menuEl.getBoundingClientRect();
      if (Math.max(rect.left, window.innerWidth - rect.right) < 180 + 8 - 2) {
        openSubmenuId = null;
        subActiveIdx = -1;
        return;
      }
    }
    subMaxHeight = undefined;
    openSubmenuId = entry.id;
    const idxs = selectableIndices(entry.items);
    subActiveIdx = focusFirst && idxs.length > 0 ? idxs[0] : -1;
    await positionSubmenuForRow(rowEl);
  }

  function stepIndex(entries: ContextMenuEntry[], current: number, delta: number): number {
    const valid = selectableIndices(entries);
    if (valid.length === 0) return -1;
    const pos = valid.indexOf(current);
    if (pos < 0) return delta > 0 ? valid[0] : valid[valid.length - 1];
    return valid[(pos + delta + valid.length) % valid.length];
  }

  function handleKeydown(e: KeyboardEvent) {
    if (e.key === 'Alt') {
      alternate = true;
      if (menu.open) e.preventDefault();
      return;
    }
    if (!menu.open || isCompositionKey(e) || e.defaultPrevented) return;
    if (!e.ctrlKey && !e.metaKey && !e.altKey && e.key.length === 1 && e.key !== ' ') {
      const action = menu.entries.find((entry) => entry.kind === 'action' && entry.shortcut?.toLowerCase() === e.key.toLowerCase());
      if (action?.kind === 'action') {
        e.preventDefault();
        e.stopPropagation();
        triggerAction(action, e);
        return;
      }
    }
    if (e.key === 'Tab') {
      e.preventDefault();
      e.stopPropagation();
      closeContextMenu();
      return;
    }

    if (e.key === 'Escape') {
      dismissLayer(e, [
        !!openSubmenuId && (() => { openSubmenuId = null; subActiveIdx = -1; }),
        closeContextMenu
      ]);
      return;
    }

    if (e.key === 'Home' || e.key === 'End') {
      e.preventDefault();
      e.stopPropagation();
      const index = stepIndex(openSubmenu?.items ?? menu.entries, -1, e.key === 'Home' ? 1 : -1);
      if (openSubmenu) subActiveIdx = index;
      else activeIdx = index;
      return;
    }

    if (e.key === 'ArrowDown') {
      e.preventDefault();
      e.stopPropagation();
      if (openSubmenu) {
        subActiveIdx = stepIndex(openSubmenu.items, subActiveIdx, 1);
      } else {
        activeIdx = stepIndex(menu.entries, activeIdx, 1);
      }
      return;
    }

    if (e.key === 'ArrowUp') {
      e.preventDefault();
      e.stopPropagation();
      if (openSubmenu) {
        subActiveIdx = stepIndex(openSubmenu.items, subActiveIdx, -1);
      } else {
        activeIdx = stepIndex(menu.entries, activeIdx, -1);
      }
      return;
    }

    if (e.key === 'ArrowRight' && !openSubmenu && activeIdx >= 0) {
      const cur = menu.entries[activeIdx];
      if (cur && cur.kind === 'submenu' && !cur.disabled) {
        e.preventDefault();
        e.stopPropagation();
        const rowEl = menuEl?.querySelector<HTMLElement>(`[data-cm-idx="${activeIdx}"]`) ?? null;
        showSubmenu(cur, rowEl, true);
      }
      return;
    }

    if (e.key === 'ArrowLeft' && openSubmenu) {
      e.preventDefault();
      e.stopPropagation();
      openSubmenuId = null;
      subActiveIdx = -1;
      return;
    }

    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      e.stopPropagation();
      if (openSubmenu && subActiveIdx >= 0) {
        const sub = openSubmenu.items[subActiveIdx];
        if (sub && sub.kind === 'action') triggerAction(sub, e);
      } else if (activeIdx >= 0) {
        const cur = menu.entries[activeIdx];
        if (cur?.kind === 'action') {
          triggerAction(cur, e);
        } else if (cur?.kind === 'submenu') {
          const rowEl = menuEl?.querySelector<HTMLElement>(`[data-cm-idx="${activeIdx}"]`) ?? null;
          showSubmenu(cur, rowEl, true);
        }
      }
    }
  }

  async function populate(current: ContextMenuState, action: ContextMenuAction, parent?: ContextMenuSubmenu) {
    if (!action.load) return;
    const loaded = await action.load().catch(() => []);
    if (menu !== current || !menu.open) return;
    const entries = parent?.items ?? menu.entries;
    const index = entries.indexOf(action);
    if (index < 0) return;
    entries.splice(index, 1, ...loaded);
    if (!parent) {
      if (index < activeIdx) activeIdx += loaded.length - 1;
      if (activeIdx < 0) activeIdx = stepIndex(entries, -1, 1);
      await clampMainPosition(menu.x, menu.y);
    } else if (openSubmenuId === parent.id) {
      const row = menuEl?.querySelector<HTMLElement>(`[data-cm-idx="${activeIdx}"]`) ?? null;
      if (row?.matches(':focus-visible')) subActiveIdx = stepIndex(entries, -1, 1);
      await positionSubmenuForRow(row);
    }
  }

  onMount(() => {
    let previous: Element | null = null;
    let beforeClick: Element | null = null;
    let anchorRect: DOMRect | undefined;
    const unsub = subscribeContextMenu((next) => {
      if (next.open && !menu.open) {
        const active = document.activeElement;
        previous = beforeClick && active instanceof HTMLElement && active.tabIndex < 0 ? beforeClick : active;
        beforeClick = null;
      }
      if (!next.open && previous instanceof HTMLElement && previous.isConnected &&
          (menuEl?.contains(document.activeElement) || subMenuEl?.contains(document.activeElement))) {
        previous.focus({ preventScroll: true });
      }
      anchorRect = next.anchor?.getBoundingClientRect();
      menu = next;
      openSubmenuId = null;
      subActiveIdx = -1;
      activeIdx = stepIndex(next.entries, -1, 1);
      if (next.open) {
        clampMainPosition(next.x, next.y);
        for (const entry of menu.entries) {
          if (entry.kind === 'action' && entry.load) void populate(menu, entry);
          if (entry.kind === 'submenu') {
            for (const child of entry.items) {
              if (child.kind === 'action' && child.load) void populate(menu, child, entry);
            }
          }
        }
      }
    });

    const onPointerDown = (e: PointerEvent) => {
      const target = e.target;
      if (target instanceof Element && target.closest('[data-wzyrm-context-menu]')) return;
      if (menu.placement && target instanceof Element && menu.anchor?.contains(target)) return;
      if (menu.open) closeContextMenu();
      // Right-clicking a non-focusable row can blur the opener before contextmenu.
      beforeClick = e.button === 2 || e.ctrlKey ? document.activeElement : null;
    };
    const onScroll = (e: Event) => {
      if (!menu.open) return;
      const target = e.target;
      if (target instanceof Element && target.closest('[data-wzyrm-context-menu]')) return;
      const rect = menu.anchor?.getBoundingClientRect();
      if (anchorRect && rect?.x === anchorRect.x && rect.y === anchorRect.y) return;
      closeContextMenu();
    };
    const onBlurOrResize = () => {
      alternate = false;
      if (menu.open) closeContextMenu();
    };
    const onKeyup = (event: KeyboardEvent) => {
      if (event.key === 'Alt') alternate = false;
    };

    window.addEventListener('pointerdown', onPointerDown, true);
    window.addEventListener('keydown', handleKeydown, true);
    window.addEventListener('keyup', onKeyup, true);
    window.addEventListener('scroll', onScroll, true);
    window.addEventListener('blur', onBlurOrResize);
    window.addEventListener('resize', onBlurOrResize);

    return () => {
      unsub();
      window.removeEventListener('pointerdown', onPointerDown, true);
      window.removeEventListener('keydown', handleKeydown, true);
      window.removeEventListener('keyup', onKeyup, true);
      window.removeEventListener('scroll', onScroll, true);
      window.removeEventListener('blur', onBlurOrResize);
      window.removeEventListener('resize', onBlurOrResize);
    };
  });
</script>

{#if menu.open}
  <div
    bind:this={menuEl}
    data-wzyrm-part="context-menu"
    data-wzyrm-context-menu
    role="menu"
    aria-label={menu.label ?? 'Context actions'}
    style:left={posX + 'px'} style:top={posY + 'px'} style:--menu-origin={origin}
    class="menu-surface fixed z-[950] min-w-[212px] max-w-[min(300px,calc(100vw-16px))] text-[13px] select-none"
  >
    <div class="max-h-[calc(100dvh-18px)] overflow-y-auto py-1">
      {#each menu.entries as entry, idx (entry.kind === 'divider' ? `div-${idx}` : entry.id)}
        {#if entry.kind === 'divider'}
          <div role="separator" class="my-1 mx-3 h-px bg-[var(--border-hairline)]"></div>
        {:else if entry.kind === 'submenu'}
          {@const isActive = activeIdx === idx || openSubmenuId === entry.id}
          <button
            type="button"
            role="menuitem"
            aria-haspopup="menu"
            aria-expanded={openSubmenuId === entry.id}
            disabled={entry.disabled}
            data-cm-idx={idx}
            onpointermove={(e) => {
              if (entry.disabled || openSubmenuId === entry.id) return;
              activeIdx = idx;
              showSubmenu(entry, e.currentTarget, false);
            }}
            onclick={(e) => {
              e.stopPropagation();
              activeIdx = idx;
              showSubmenu(entry, e.currentTarget, true);
            }}
            class={`w-[calc(100%-8px)] mx-1 h-[30px] px-2 flex items-center justify-between gap-2.5 text-left transition cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed ${
              isActive
                ? 'bg-[var(--bg-hover)] text-[var(--ink-primary)]'
                : 'text-[var(--ink-primary)] hover:bg-[var(--bg-hover)]'
            }`}
          >
            <span class="flex items-center gap-2 min-w-0">
              {#if entry.icon}
                <Icon name={entry.icon} size={14} class="text-[var(--ink-secondary)]" />
              {/if}
              <span class="truncate">{entry.label}</span>
            </span>
            <Icon name="chevron-right" size={13} class="text-[var(--ink-muted)]" />
          </button>
        {:else}
          {@const isActive = activeIdx === idx}
          {@const action = resolveAction(entry, alternate)}
          <button
            type="button"
            role={entry.checked === undefined ? 'menuitem' : 'menuitemradio'}
            aria-checked={entry.checked}
            disabled={entry.disabled}
            data-cm-idx={idx}
            onpointermove={() => {
              if (entry.disabled) return;
              activeIdx = idx;
              openSubmenuId = null;
              subActiveIdx = -1;
            }}
            onclick={(e) => {
              e.stopPropagation();
              triggerAction(entry, e);
            }}
            class={`w-[calc(100%-8px)] mx-1 h-[30px] px-2 flex items-center justify-between gap-3 text-left transition cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed ${
              action.danger
                ? isActive
                  ? 'bg-[var(--status-danger-soft)] text-[var(--status-danger-ink)]'
                  : 'text-[var(--status-danger-ink)] hover:bg-[var(--status-danger-soft)]'
                : isActive
                  ? 'bg-[var(--bg-hover)] text-[var(--ink-primary)]'
                  : 'text-[var(--ink-primary)] hover:bg-[var(--bg-hover)]'
            }`}
          >
            <span class="flex items-center gap-2 min-w-0">
              {#if action.icon}
                <Icon
                  name={action.icon}
                  size={14}
                  class={action.danger ? 'text-[var(--status-danger-ink)]' : 'text-[var(--ink-secondary)]'}
                />
              {/if}
              {@render actionLabel(entry, action)}
            </span>
            {#if entry.checked}
              <Icon name="check" size={14} class="text-[var(--accent)]" />
            {:else if action.hint}
              <span class="text-[11px] text-[var(--ink-muted)]">{action.hint}</span>
            {:else if action.shortcut}
              <kbd aria-hidden="true" class="shrink-0">
                {action.shortcut}
              </kbd>
            {:else if entry.alt}
              {@render modifier()}
            {/if}
          </button>
        {/if}
      {/each}
    </div>
  </div>

  {#if openSubmenu}
    <div
      bind:this={subMenuEl}
      data-wzyrm-part="context-menu"
      data-wzyrm-context-menu
      data-wzyrm-context-submenu={openSubmenu.id}
      role="menu"
      aria-label={openSubmenu.label}
      style:left={subX + 'px'} style:top={subY + 'px'} style:--menu-origin={subOrigin}
      class="menu-surface fixed z-[951] w-max min-w-[180px] max-w-[min(340px,calc(100vw-16px))] text-[13px] select-none"
    >
      <div style:max-height={subMaxHeight === undefined ? undefined : Math.min(258, subMaxHeight) + 'px'}
        class="max-h-[min(258px,calc(100dvh-18px))] overflow-y-auto py-1">
        {#each openSubmenu.items as sub, sIdx (sub.kind === 'divider' ? `sdiv-${sIdx}` : sub.id)}
          {#if sub.kind === 'divider'}
            <div role="separator" class="my-1 mx-3 h-px bg-[var(--border-hairline)]"></div>
          {:else}
            {@const sActive = subActiveIdx === sIdx}
            {@const action = resolveAction(sub, alternate)}
            <button
              type="button"
              role="menuitem"
              disabled={sub.disabled}
              data-cm-idx={sIdx}
              onpointermove={() => { if (!sub.disabled) subActiveIdx = sIdx; }}
              onclick={(e) => {
                e.stopPropagation();
                triggerAction(sub, e);
              }}
              class={`w-[calc(100%-8px)] mx-1 h-[28px] px-2 flex items-center gap-2 text-left transition cursor-pointer disabled:opacity-40 ${
                sActive
                  ? 'bg-[var(--bg-hover)] text-[var(--ink-primary)]'
                  : 'text-[var(--ink-primary)] hover:bg-[var(--bg-hover)]'
              }`}
            >
              {#if action.icon}
                <Icon name={action.icon} size={13} class="text-[var(--ink-muted)]" />
              {/if}
              <span class={openSubmenu.id === 'open-with' ? 'text-[12.5px] min-w-0' : 'font-mono-meta text-[12px] min-w-0'} class:danger={action.danger}>
                {@render actionLabel(sub, action)}
              </span>
              {#if action.hint}<span class="ml-auto text-[11px] text-[var(--ink-muted)]">{action.hint}</span>{/if}
              {#if sub.alt}{@render modifier()}{/if}
            </button>
          {/if}
        {/each}
      </div>
    </div>
  {/if}
{/if}

{#snippet actionLabel(base: ContextMenuAction, action: ContextMenuAction)}
  <span class="grid min-w-0">
    <span class="col-start-1 row-start-1 truncate" title={action.label}>{action.label}</span>
    {#if base.alt}
      <span aria-hidden="true" class="col-start-1 row-start-1 truncate invisible">{alternate ? base.label : base.alt.label}</span>
    {/if}
  </span>
{/snippet}

{#snippet modifier()}
  <kbd aria-hidden="true" class:invisible={!alternate} class="ml-auto shrink-0">
    {isMacPlatform ? '⌥' : 'Alt'}
  </kbd>
{/snippet}

<style>
  [data-cm-idx] { border-radius: max(0px, calc(var(--radius-card) - 5px)); }
  @media (pointer: coarse) {
    [data-cm-idx], [role="menuitemradio"] { min-height: 44px; }
  }
  .danger { color: var(--status-danger-ink); }
</style>
