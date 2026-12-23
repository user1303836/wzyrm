<script lang="ts">
  import { onMount, tick } from 'svelte';
  import {
    closeContextMenu,
    resolveAction,
    subscribeContextMenu,
    type ContextMenuAction,
    type ContextMenuEntry
  } from '../lib/contextMenu';
  import { gridNeighbor } from '../lib/focus';
  import { isCompositionKey, isMacPlatform } from '../lib/hotkeys';
  import {
    DEFAULT_CATEGORY_SYMBOL_ID,
    ROW_TINTS,
    SYMBOL_CATEGORIES,
    defaultChannelSymbolId,
    filterSymbols,
    getSymbol,
    hasCustomSymbol,
    normalizeRowTint,
    normalizeSymbolId,
    resolveCategorySymbolId,
    resolveChannelSymbolId,
    tintLabel,
    type RowTintId,
    type SymbolDef
  } from '../lib/symbols';
  import type { Category, Channel } from '../lib/types';
  import ChannelSymbol from './ChannelSymbol.svelte';
  import Icon from './Icon.svelte';

  export interface SymbolMenuTarget {
    kind: 'channel' | 'category';
    id: string;
    name: string;
    channel?: Channel;
    category?: Category;
    x: number;
    y: number;
    anchor?: Element | null;
    placement?: 'below' | 'cursor';
    actions: ContextMenuEntry[];
  }

  let {
    target,
    recentSymbols,
    onAssignSymbol,
    onAssignTint,
    onClose
  }: {
    target: SymbolMenuTarget | null;
    recentSymbols: readonly string[];
    onAssignSymbol: (kind: 'channel' | 'category', id: string, symbolId: string) => void | Promise<void>;
    onAssignTint: (kind: 'channel' | 'category', id: string, tint: RowTintId | '') => void | Promise<void>;
    onClose: () => void;
  } = $props();

  const ROOT_WIDTH = 236;
  const PICKER_WIDTH = 314;

  let menuEl = $state<HTMLDivElement | undefined>();
  let searchInputEl = $state<HTMLInputElement | undefined>();
  let flipBtnEl = $state<HTMLButtonElement | undefined>();

  let mode = $state<'root' | 'picker'>('root');
  let transitionDir = $state<'right' | 'left'>('right');
  let posX = $state(0);
  let posY = $state(0);
  let origin = $state('left top');
  let search = $state('');
  let hoveredQuickId = $state<string | null>(null);
  let hoveredTintId = $state<RowTintId | 'none' | null>(null);
  let hoveredPickerId = $state<string | null>(null);
  let focusedGridIdx = $state(-1);
  let alternate = $state(false);

  let previousFocus: Element | null = null;
  let anchorRect: DOMRect | undefined;
  let clampRaf = 0;
  let lastTargetKey = '';

  const isOpen = $derived(target !== null);
  const isChannel = $derived(target?.kind === 'channel');
  const rawIcon = $derived(isChannel ? target?.channel?.icon : target?.category?.icon);
  const rawTint = $derived(isChannel ? target?.channel?.tint : target?.category?.tint);
  const currentTint = $derived(normalizeRowTint(rawTint));
  const assignedSymbolId = $derived(normalizeSymbolId(rawIcon));
  const customAssigned = $derived(hasCustomSymbol(rawIcon));
  const defaultSymId = $derived(
    isChannel ? defaultChannelSymbolId(target?.channel) : DEFAULT_CATEGORY_SYMBOL_ID
  );
  const currentSymId = $derived(
    isChannel ? resolveChannelSymbolId(target?.channel) : resolveCategorySymbolId(target?.category)
  );
  const currentSym = $derived(getSymbol(currentSymId, isChannel ? 'channel' : 'category'));

  const quickReadout = $derived.by(() => {
    if (hoveredQuickId === '__default__') return 'No symbol (Default)';
    if (hoveredQuickId) return getSymbol(hoveredQuickId).name;
    return customAssigned ? currentSym.name : 'Default';
  });

  const tintReadout = $derived.by(() => {
    if (hoveredTintId === 'none') return 'Monochrome';
    if (hoveredTintId) return tintLabel(hoveredTintId);
    return tintLabel(currentTint);
  });

  const matchedSymbols = $derived(filterSymbols(search));

  const groupedSymbols = $derived.by(() => {
    const groups: { category: string; items: { sym: SymbolDef; flatIdx: number }[] }[] = [];
    let flatIdx = 0;
    for (const catName of SYMBOL_CATEGORIES) {
      const items: { sym: SymbolDef; flatIdx: number }[] = [];
      for (const sym of matchedSymbols) {
        if (sym.category === catName) {
          items.push({ sym, flatIdx });
          flatIdx++;
        }
      }
      if (items.length) groups.push({ category: catName, items });
    }
    return groups;
  });

  const flatMatched = $derived(groupedSymbols.flatMap((g) => g.items.map((entry) => entry.sym)));

  const previewSym = $derived.by((): SymbolDef | null => {
    if (!flatMatched.length) return null;
    if (hoveredPickerId) {
      const found = flatMatched.find((s) => s.id === hoveredPickerId);
      if (found) return found;
    }
    if (focusedGridIdx >= 0 && flatMatched[focusedGridIdx]) return flatMatched[focusedGridIdx];
    if (assignedSymbolId) {
      const assigned = flatMatched.find((s) => s.id === assignedSymbolId);
      if (assigned) return assigned;
    }
    return flatMatched[0];
  });

  const cleanedActions = $derived.by(() => {
    const raw = target?.actions ?? [];
    const out: ContextMenuEntry[] = [];
    for (const entry of raw) {
      if (entry.kind === 'divider') {
        if (out.length === 0 || out[out.length - 1].kind === 'divider') continue;
        out.push(entry);
      } else if (entry.kind === 'action') {
        out.push(entry);
      }
    }
    while (out.length > 0 && out[out.length - 1].kind === 'divider') out.pop();
    return out;
  });

  function clampToViewport() {
    if (!target || !menuEl) return;
    const pad = 8;
    const vw = window.innerWidth;
    const vh = window.innerHeight;
    const rect = menuEl.getBoundingClientRect();
    const targetW = Math.min(mode === 'picker' ? PICKER_WIDTH : ROOT_WIDTH, Math.max(160, vw - pad * 2));
    const width = Math.max(rect.width, targetW);
    const height = rect.height || 260;

    let x = target.x;
    let y = target.y;

    if (target.placement === 'below' && target.anchor) {
      const aRect = target.anchor.getBoundingClientRect();
      if (x + width > vw - pad) x = Math.max(pad, aRect.right - width);
      if (y + height > vh - pad) {
        const aboveY = aRect.top - 4 - height;
        y = aboveY >= pad ? aboveY : Math.max(pad, vh - height - pad);
      }
    } else {
      if (x + width > vw - pad) x = Math.max(pad, vw - width - pad);
      if (y + height > vh - pad) y = Math.max(pad, vh - height - pad);
    }

    x = Math.min(Math.max(pad, x), Math.max(pad, vw - width - pad));
    y = Math.min(Math.max(pad, y), Math.max(pad, vh - height - pad));

    posX = Math.round(x);
    posY = Math.round(y);
    const originX = target.x > posX + width / 2 ? 'right' : 'left';
    const originY = target.y > posY + height / 2 ? 'bottom' : 'top';
    origin = `${originX} ${originY}`;
  }

  function scheduleClamp(after?: () => void) {
    if (clampRaf) cancelAnimationFrame(clampRaf);
    void tick().then(() => {
      clampToViewport();
      clampRaf = requestAnimationFrame(() => {
        clampRaf = 0;
        clampToViewport();
        after?.();
      });
    });
  }

  function restoreOpenerFocus() {
    if (
      previousFocus instanceof HTMLElement &&
      previousFocus.isConnected &&
      (!document.activeElement || document.activeElement === document.body || menuEl?.contains(document.activeElement))
    ) {
      previousFocus.focus({ preventScroll: true });
    }
    previousFocus = null;
  }

  function dismiss(restore = true) {
    if (!target) return;
    if (clampRaf) {
      cancelAnimationFrame(clampRaf);
      clampRaf = 0;
    }
    if (restore) restoreOpenerFocus();
    else previousFocus = null;
    onClose();
  }

  function flipToPicker() {
    if (!target) return;
    mode = 'picker';
    transitionDir = 'right';
    search = '';
    hoveredPickerId = null;
    focusedGridIdx = -1;
    scheduleClamp(() => {
      searchInputEl?.focus({ preventScroll: true });
    });
  }

  function flipBackToRoot() {
    if (!target) return;
    mode = 'root';
    transitionDir = 'left';
    hoveredQuickId = null;
    hoveredTintId = null;
    scheduleClamp(() => {
      flipBtnEl?.focus({ preventScroll: true });
    });
  }

  function assignSymbol(symbolId: string) {
    if (!target) return;
    const { kind, id } = target;
    dismiss(true);
    void onAssignSymbol(kind, id, symbolId);
  }

  function assignTint(tint: RowTintId | null) {
    if (!target) return;
    const { kind, id } = target;
    void onAssignTint(kind, id, tint ?? '');
    scheduleClamp();
  }

  function triggerAction(action: ContextMenuAction, event: MouseEvent | KeyboardEvent) {
    if (action.disabled) return;
    const { onSelect } = resolveAction(action, alternate || event.altKey);
    dismiss(true);
    void onSelect(event);
  }

  function rootMenuItems(): HTMLElement[] {
    if (!menuEl) return [];
    return Array.from(menuEl.querySelectorAll<HTMLElement>('[role="menuitem"]:not(:disabled), [role="menuitemradio"]:not(:disabled)'));
  }

  function pickerCells(): HTMLElement[] {
    if (!menuEl) return [];
    return Array.from(menuEl.querySelectorAll<HTMLElement>('[data-grid-idx]'));
  }

  function moveGridFocus(key: 'ArrowLeft' | 'ArrowRight' | 'ArrowUp' | 'ArrowDown') {
    const count = flatMatched.length;
    if (!count) return;
    let next = focusedGridIdx;
    if (next < 0) {
      next = key === 'ArrowUp' || key === 'ArrowLeft' ? count - 1 : 0;
    } else if (key === 'ArrowRight') {
      next = (next + 1) % count;
    } else if (key === 'ArrowLeft') {
      next = (next - 1 + count) % count;
    } else {
      const cells = pickerCells();
      const neighbor = gridNeighbor(cells, next, key === 'ArrowDown' ? 1 : -1);
      if (neighbor !== undefined) next = neighbor;
      else next = key === 'ArrowDown' ? Math.min(count - 1, next + 8) : Math.max(0, next - 8);
    }
    focusedGridIdx = next;
    hoveredPickerId = flatMatched[next]?.id ?? null;
    void tick().then(() => {
      const cell = menuEl?.querySelector<HTMLElement>(`[data-grid-idx="${next}"]`);
      cell?.scrollIntoView({ block: 'nearest' });
    });
  }

  function handleKeydown(e: KeyboardEvent) {
    if (e.key === 'Alt') {
      alternate = true;
      if (target) e.preventDefault();
      return;
    }
    if (!target || isCompositionKey(e) || e.defaultPrevented) return;

    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopImmediatePropagation();
      if (e.repeat) return;
      if (mode === 'picker') {
        if (search) {
          search = '';
          focusedGridIdx = -1;
          hoveredPickerId = null;
          scheduleClamp(() => searchInputEl?.focus({ preventScroll: true }));
        } else {
          flipBackToRoot();
        }
      } else {
        dismiss(true);
      }
      return;
    }

    if (mode === 'picker') {
      if (e.key === 'ArrowRight' || e.key === 'ArrowLeft' || e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        const inSearch = searchInputEl && document.activeElement === searchInputEl;
        if ((e.key === 'ArrowLeft' || e.key === 'ArrowRight') && inSearch && search.length > 0 && focusedGridIdx < 0) {
          return;
        }
        if (!flatMatched.length) return;
        e.preventDefault();
        e.stopPropagation();
        moveGridFocus(e.key);
        return;
      }

      if (e.key === 'Enter') {
        if (e.repeat) {
          e.preventDefault();
          e.stopPropagation();
          return;
        }
        const active = document.activeElement;
        const inSearch = active === searchInputEl;
        const onCell = active instanceof HTMLElement && active.hasAttribute('data-grid-idx');
        const inMenuRoot = active === menuEl || active === document.body;
        if (inSearch || onCell || inMenuRoot) {
          e.preventDefault();
          e.stopPropagation();
          const pick = flatMatched[focusedGridIdx >= 0 ? focusedGridIdx : 0];
          if (pick) assignSymbol(pick.id);
        }
        return;
      }

      return;
    }

    // Root panel keyboard navigation
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp' || e.key === 'Home' || e.key === 'End') {
      const items = rootMenuItems();
      if (!items.length) return;
      e.preventDefault();
      e.stopPropagation();
      const idx = items.indexOf(document.activeElement as HTMLElement);
      let nextIdx: number;
      if (e.key === 'Home') nextIdx = 0;
      else if (e.key === 'End') nextIdx = items.length - 1;
      else if (e.key === 'ArrowDown') nextIdx = idx < 0 ? 0 : (idx + 1) % items.length;
      else nextIdx = idx < 0 ? items.length - 1 : (idx - 1 + items.length) % items.length;
      items[nextIdx]?.focus({ preventScroll: true });
      items[nextIdx]?.scrollIntoView({ block: 'nearest' });
      return;
    }

    if (e.key === 'ArrowRight' && document.activeElement === flipBtnEl) {
      e.preventDefault();
      e.stopPropagation();
      flipToPicker();
      return;
    }

    if (e.key === 'Enter' && e.repeat) {
      e.preventDefault();
      e.stopPropagation();
    }
  }

  $effect(() => {
    const key = target ? `${target.kind}:${target.id}:${target.x}:${target.y}` : '';
    if (!target) {
      lastTargetKey = '';
      if (clampRaf) {
        cancelAnimationFrame(clampRaf);
        clampRaf = 0;
      }
      return;
    }
    if (key !== lastTargetKey) {
      const wasClosed = !lastTargetKey;
      lastTargetKey = key;
      if (wasClosed) {
        previousFocus = target.anchor instanceof HTMLElement ? target.anchor : document.activeElement;
      }
      anchorRect = target.anchor?.getBoundingClientRect();
      mode = 'root';
      transitionDir = 'right';
      search = '';
      hoveredQuickId = null;
      hoveredTintId = null;
      hoveredPickerId = null;
      focusedGridIdx = -1;
      posX = target.x;
      posY = target.y;
      closeContextMenu();
      scheduleClamp(() => {
        if (menuEl && !menuEl.contains(document.activeElement)) {
          menuEl.focus({ preventScroll: true });
        }
      });
    }
  });

  onMount(() => {
    const unsubContextMenu = subscribeContextMenu((state) => {
      if (state.open && target) dismiss(false);
    });

    const onPointerDown = (e: PointerEvent) => {
      if (!target) return;
      const el = e.target;
      if (el instanceof Element && el.closest('[data-wzyrm-context-menu]')) return;
      if (target.placement === 'below' && el instanceof Element && target.anchor?.contains(el)) return;
      dismiss(false);
    };

    const onScroll = (e: Event) => {
      if (!target) return;
      const el = e.target;
      if (el instanceof Element && el.closest('[data-wzyrm-context-menu]')) return;
      const rect = target.anchor?.getBoundingClientRect();
      if (anchorRect && rect && Math.abs(rect.x - anchorRect.x) < 1 && Math.abs(rect.y - anchorRect.y) < 1) return;
      dismiss(false);
    };

    const onBlur = () => {
      alternate = false;
      if (target) dismiss(false);
    };

    const onResize = () => {
      if (target) clampToViewport();
    };

    const onKeyup = (e: KeyboardEvent) => {
      if (e.key === 'Alt') alternate = false;
    };

    window.addEventListener('pointerdown', onPointerDown, true);
    window.addEventListener('keydown', handleKeydown, true);
    window.addEventListener('keyup', onKeyup, true);
    window.addEventListener('scroll', onScroll, true);
    window.addEventListener('blur', onBlur);
    window.addEventListener('resize', onResize);

    return () => {
      if (clampRaf) cancelAnimationFrame(clampRaf);
      unsubContextMenu();
      window.removeEventListener('pointerdown', onPointerDown, true);
      window.removeEventListener('keydown', handleKeydown, true);
      window.removeEventListener('keyup', onKeyup, true);
      window.removeEventListener('scroll', onScroll, true);
      window.removeEventListener('blur', onBlur);
      window.removeEventListener('resize', onResize);
    };
  });
</script>

{#snippet tintStrip(wrapClass: string)}
  <div class={wrapClass}>
    <div class="cm-tint-head">
      <span>Row wash tint</span>
      <span class="cm-quick-readout">{tintReadout}</span>
    </div>
    <div class="cm-tint-row" role="group" aria-label="Optional row wash tint">
      {#each ROW_TINTS as tint (tint.id ?? 'none')}
        {@const selected = currentTint === tint.id}
        <button
          type="button"
          class="cm-tint-dot"
          class:selected
          aria-label={`Row tint: ${tint.label}`}
          aria-pressed={selected}
          title={tint.id === null ? `${tint.label} (default)` : `${tint.label} row wash`}
          onpointerenter={() => { hoveredTintId = tint.id ?? 'none'; }}
          onpointerleave={() => { hoveredTintId = null; }}
          onfocus={() => { hoveredTintId = tint.id ?? 'none'; }}
          onblur={() => { hoveredTintId = null; }}
          onclick={(e) => {
            e.stopPropagation();
            assignTint(tint.id);
          }}
        >
          {#if tint.id === null}
            <span class="cm-tint-chip mono-none" aria-hidden="true"></span>
          {:else}
            <span class="cm-tint-chip" style:background={`var(--tint-${tint.id}-swatch)`} aria-hidden="true"></span>
          {/if}
        </button>
      {/each}
    </div>
  </div>
{/snippet}

{#snippet actionLabel(base: ContextMenuAction, action: ContextMenuAction)}
  <span class="grid min-w-0">
    <span class="col-start-1 row-start-1 truncate" title={action.label}>{action.label}</span>
    {#if base.alt}
      <span aria-hidden="true" class="col-start-1 row-start-1 truncate invisible">{alternate ? base.label : base.alt.label}</span>
    {/if}
  </span>
{/snippet}

{#if isOpen && target}
  <div
    bind:this={menuEl}
    tabindex="-1"
    data-wzyrm-part="symbol-picker"
    data-wzyrm-context-menu
    data-symbol-menu-mode={mode}
    role="menu"
    aria-label={isChannel ? `Actions for ${target.name}` : `Category actions for ${target.name}`}
    style:left={`${posX}px`}
    style:top={`${posY}px`}
    style:--menu-origin={origin}
    class="cm-surface menu-surface"
    class:mode-picker={mode === 'picker'}
  >
    <div class="cm-viewport">
      {#if mode === 'root'}
        <div class="cm-panel active" class:from-left={transitionDir === 'left'}>
          <div class="cm-root-inner">
            <div class="cm-target-strip">
              <div class="cm-target-left truncate">
                <span class="cm-target-sym" data-row-tint={currentTint ?? undefined}>
                  <ChannelSymbol id={currentSymId} size={14} />
                </span>
                <span class="truncate">{target.name}</span>
              </div>
              <span class="cm-target-kind">{isChannel ? 'Channel' : 'Category'}</span>
            </div>

            <div class="cm-quick-wrap">
              <div class="cm-quick-head">
                <span>Quick symbol</span>
                <span class="cm-quick-readout">{quickReadout}</span>
              </div>
              <div class="cm-quick-row" role="group" aria-label="Quick pick symbols">
                <button
                  type="button"
                  class="cm-quick-btn"
                  class:assigned={!customAssigned}
                  aria-label="No symbol (use default)"
                  aria-pressed={!customAssigned}
                  title="No symbol (return to default)"
                  onpointerenter={() => { hoveredQuickId = '__default__'; }}
                  onpointerleave={() => { hoveredQuickId = null; }}
                  onfocus={() => { hoveredQuickId = '__default__'; }}
                  onblur={() => { hoveredQuickId = null; }}
                  onclick={(e) => {
                    e.stopPropagation();
                    assignSymbol('');
                  }}
                >
                  <ChannelSymbol id={defaultSymId} size={15} />
                </button>
                {#each recentSymbols.slice(0, 5) as symId (symId)}
                  {@const sym = getSymbol(symId)}
                  {@const assigned = assignedSymbolId === symId}
                  <button
                    type="button"
                    class="cm-quick-btn"
                    class:assigned
                    aria-label={`Assign ${sym.name}`}
                    aria-pressed={assigned}
                    title={sym.name}
                    onpointerenter={() => { hoveredQuickId = symId; }}
                    onpointerleave={() => { hoveredQuickId = null; }}
                    onfocus={() => { hoveredQuickId = symId; }}
                    onblur={() => { hoveredQuickId = null; }}
                    onclick={(e) => {
                      e.stopPropagation();
                      assignSymbol(symId);
                    }}
                  >
                    <ChannelSymbol id={symId} size={15} />
                  </button>
                {/each}
              </div>
            </div>

            {@render tintStrip('cm-root-tint')}

            <button
              bind:this={flipBtnEl}
              type="button"
              class="cm-item"
              role="menuitem"
              data-cm-action="open-symbol-picker"
              onclick={(e) => {
                e.stopPropagation();
                flipToPicker();
              }}
            >
              <span class="cm-item-left">
                <Icon name="grid" size={14} />
                <span class="truncate">Symbol...</span>
              </span>
              <span class="cm-item-right">
                <Icon name="chevron-right" size={13} />
              </span>
            </button>

            {#if cleanedActions.length > 0}
              <div class="cm-divider" role="separator"></div>
              {#each cleanedActions as entry, idx (entry.kind === 'divider' ? `div-${idx}` : entry.id)}
                {#if entry.kind === 'divider'}
                  <div class="cm-divider" role="separator"></div>
                {:else if entry.kind === 'action'}
                  {@const action = resolveAction(entry, alternate)}
                  <button
                    type="button"
                    class="cm-item"
                    class:danger={action.danger}
                    role={entry.checked === undefined ? 'menuitem' : 'menuitemradio'}
                    aria-checked={entry.checked}
                    disabled={entry.disabled}
                    onclick={(e) => {
                      e.stopPropagation();
                      triggerAction(entry, e);
                    }}
                  >
                    <span class="cm-item-left">
                      {#if action.icon}
                        <Icon name={action.icon} size={14} />
                      {/if}
                      {@render actionLabel(entry, action)}
                    </span>
                    {#if entry.checked}
                      <span class="cm-item-right">
                        <Icon name="check" size={14} class="text-[var(--accent)]" />
                      </span>
                    {:else if action.hint}
                      <span class="cm-item-right">{action.hint}</span>
                    {:else if action.shortcut}
                      <kbd aria-hidden="true" class="shrink-0">{action.shortcut}</kbd>
                    {:else if entry.alt}
                      <kbd aria-hidden="true" class:invisible={!alternate} class="shrink-0">
                        {isMacPlatform ? '⌥' : 'Alt'}
                      </kbd>
                    {/if}
                  </button>
                {/if}
              {/each}
            {/if}
          </div>
        </div>
      {:else}
        <div class="cm-panel active" class:from-left={transitionDir === 'left'}>
          <div class="cm-picker-header">
            <button
              type="button"
              class="cm-back-btn"
              title="Return to menu (Esc)"
              onclick={(e) => {
                e.stopPropagation();
                flipBackToRoot();
              }}
            >
              <Icon name="chevron-left" size={14} />
              <span>Back</span>
            </button>
            <span class="cm-picker-title truncate">{target.name}</span>
            <button
              type="button"
              class="cm-default-btn"
              class:is-default={!customAssigned}
              aria-pressed={!customAssigned}
              title="Clear custom symbol and return to the default symbol"
              onclick={(e) => {
                e.stopPropagation();
                assignSymbol('');
              }}
            >
              <ChannelSymbol id={defaultSymId} size={13} />
              <span>No symbol</span>
            </button>
          </div>

          <div class="cm-search-block">
            <div class="cm-search-box">
              <Icon name="search" size={13} />
              <input
                bind:this={searchInputEl}
                type="text"
                class="cm-search-input"
                placeholder="Filter symbols..."
                autocomplete="off"
                aria-label="Filter symbols"
                value={search}
                oninput={(e) => {
                  search = e.currentTarget.value;
                  focusedGridIdx = search.trim() ? 0 : -1;
                  hoveredPickerId = null;
                  scheduleClamp();
                }}
              />
              {#if search}
                <button
                  type="button"
                  class="cm-search-clear"
                  aria-label="Clear search"
                  onclick={(e) => {
                    e.stopPropagation();
                    search = '';
                    focusedGridIdx = -1;
                    hoveredPickerId = null;
                    scheduleClamp(() => searchInputEl?.focus({ preventScroll: true }));
                  }}
                >
                  <Icon name="x" size={12} />
                </button>
              {/if}
            </div>
          </div>

          <div class="cm-grid-scroll">
            {#if !groupedSymbols.length}
              <div class="cm-empty-state">No symbols match "{search}"</div>
            {:else}
              {#each groupedSymbols as group (group.category)}
                <div class="cm-cat-group">
                  <div class="cm-cat-label">
                    <span>{group.category}</span>
                  </div>
                  <div class="cm-glyph-grid">
                    {#each group.items as entry (entry.sym.id)}
                      {@const assigned = assignedSymbolId === entry.sym.id}
                      {@const focused = focusedGridIdx === entry.flatIdx}
                      <button
                        type="button"
                        class="cm-glyph-cell"
                        class:assigned
                        class:focused
                        data-grid-idx={entry.flatIdx}
                        aria-label={entry.sym.name}
                        aria-pressed={assigned}
                        title={entry.sym.name}
                        onpointerenter={() => { hoveredPickerId = entry.sym.id; }}
                        onpointerleave={() => { if (hoveredPickerId === entry.sym.id) hoveredPickerId = null; }}
                        onfocus={() => {
                          focusedGridIdx = entry.flatIdx;
                          hoveredPickerId = entry.sym.id;
                        }}
                        onclick={(e) => {
                          e.stopPropagation();
                          assignSymbol(entry.sym.id);
                        }}
                      >
                        <ChannelSymbol id={entry.sym.id} size={16} />
                      </button>
                    {/each}
                  </div>
                </div>
              {/each}
            {/if}
          </div>

          {@render tintStrip('cm-tint-wrap')}

          <div class="cm-picker-footer">
            {#if previewSym}
              <span class="cm-footer-name truncate">
                <ChannelSymbol id={previewSym.id} size={14} />
                <span class="truncate">{previewSym.name}</span>
              </span>
            {:else}
              <span class="cm-footer-name">No match</span>
            {/if}
            <kbd>Esc</kbd>
          </div>
        </div>
      {/if}
    </div>
  </div>
{/if}

<style>
  .cm-surface {
    position: fixed;
    z-index: 950;
    width: min(236px, calc(100vw - 16px));
    font-size: 13px;
    user-select: none;
    outline: none;
    transition: width 150ms cubic-bezier(0.2, 0.9, 0.25, 1), left 150ms cubic-bezier(0.2, 0.9, 0.25, 1), top 150ms cubic-bezier(0.2, 0.9, 0.25, 1);
  }
  .cm-surface:focus {
    outline: none !important;
  }
  .cm-surface.mode-picker {
    width: min(314px, calc(100vw - 16px));
  }
  .cm-viewport {
    overflow: hidden;
    border-radius: calc(var(--radius-card) - 1px);
  }
  .cm-panel.active {
    animation: cm-panel-enter 140ms cubic-bezier(0.2, 0.9, 0.25, 1);
  }
  .cm-panel.active.from-left {
    animation-name: cm-panel-enter-left;
  }
  @keyframes cm-panel-enter {
    from { opacity: 0; transform: translateX(10px); }
    to { opacity: 1; transform: translateX(0); }
  }
  @keyframes cm-panel-enter-left {
    from { opacity: 0; transform: translateX(-10px); }
    to { opacity: 1; transform: translateX(0); }
  }

  .cm-root-inner {
    padding: 4px 0;
    max-height: calc(100dvh - 18px);
    overflow-y: auto;
  }

  .cm-target-strip {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    padding: 4px 10px 6px;
    border-bottom: 1px solid var(--border-hairline);
    margin-bottom: 4px;
  }
  .cm-target-left {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    font-size: 11.5px;
    font-weight: 600;
    color: var(--ink-primary);
  }
  .cm-target-sym {
    display: inline-grid;
    place-items: center;
    flex: none;
    color: var(--ink-secondary);
  }
  .cm-target-sym[data-row-tint] {
    color: var(--r-ink);
  }
  .cm-target-kind {
    font-family: var(--font-mono);
    font-size: 9.5px;
    padding: 1px 5px;
    border-radius: 3px;
    background: var(--bg-subtle);
    color: var(--ink-muted);
    text-transform: uppercase;
    flex: none;
  }

  .cm-quick-wrap {
    padding: 2px 8px 6px;
  }
  .cm-quick-head,
  .cm-tint-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    margin-bottom: 5px;
    padding: 0 2px;
    font-size: 10.5px;
    color: var(--ink-muted);
  }
  .cm-quick-readout {
    font-family: var(--font-mono);
    font-size: 10px;
    color: var(--ink-secondary);
    max-width: 120px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .cm-quick-row {
    display: grid;
    grid-template-columns: repeat(6, 1fr);
    gap: 4px;
  }
  .cm-quick-btn {
    height: 30px;
    border-radius: 5px;
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    color: var(--ink-secondary);
    display: inline-grid;
    place-items: center;
    cursor: pointer;
    transition: background-color 80ms, border-color 80ms, color 80ms;
  }
  .cm-quick-btn:hover {
    background: var(--bg-hover);
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }
  .cm-quick-btn.assigned {
    background: var(--accent-soft);
    border-color: var(--accent-border);
    color: var(--accent);
  }

  .cm-root-tint {
    padding: 2px 8px 6px;
  }
  .cm-tint-wrap {
    padding: 5px 8px 6px;
    border-top: 1px solid var(--border-hairline);
  }
  .cm-tint-row {
    display: grid;
    grid-template-columns: repeat(8, 1fr);
    gap: 4px;
  }
  .cm-tint-dot {
    height: 24px;
    border-radius: 5px;
    border: 1px solid var(--border-hairline);
    background: var(--bg-subtle);
    display: inline-grid;
    place-items: center;
    cursor: pointer;
    transition: background-color 80ms, border-color 80ms;
  }
  .cm-tint-dot:hover {
    background: var(--bg-hover);
    border-color: var(--border-strong);
  }
  .cm-tint-dot.selected {
    border-color: var(--ink-primary);
    box-shadow: inset 0 0 0 1px var(--ink-primary);
  }
  .cm-tint-chip {
    width: 12px;
    height: 12px;
    border-radius: 999px;
    display: block;
  }
  .cm-tint-chip.mono-none {
    background: transparent;
    border: 1.5px solid var(--ink-muted);
    position: relative;
  }
  .cm-tint-chip.mono-none::after {
    content: "";
    position: absolute;
    left: 50%;
    top: 50%;
    width: 11px;
    height: 1.5px;
    background: var(--ink-muted);
    transform: translate(-50%, -50%) rotate(-45deg);
  }

  .cm-item {
    width: calc(100% - 8px);
    margin: 0 4px;
    height: 30px;
    padding: 0 8px;
    border-radius: max(0px, calc(var(--radius-card) - 5px));
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    text-align: left;
    color: var(--ink-primary);
    cursor: pointer;
    transition: background-color 80ms, color 80ms;
  }
  .cm-item:hover:enabled,
  .cm-item:focus-visible {
    background: var(--bg-hover);
  }
  .cm-item:disabled {
    opacity: 0.4;
    cursor: not-allowed;
  }
  .cm-item.danger {
    color: var(--status-danger-ink);
  }
  .cm-item.danger:hover:enabled,
  .cm-item.danger:focus-visible {
    background: var(--status-danger-soft);
  }
  .cm-item-left {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .cm-item-left :global(svg) {
    color: var(--ink-secondary);
    flex: none;
  }
  .cm-item.danger .cm-item-left :global(svg) {
    color: var(--status-danger-ink);
  }
  .cm-item-right {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    color: var(--ink-muted);
    font-size: 11px;
    flex: none;
  }
  .cm-divider {
    margin: 4px 12px;
    height: 1px;
    background: var(--border-hairline);
  }

  .cm-picker-header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 6px;
    padding: 7px 8px 6px;
    border-bottom: 1px solid var(--border-hairline);
  }
  .cm-back-btn {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    height: 24px;
    padding: 0 6px 0 4px;
    border-radius: 5px;
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-secondary);
    cursor: pointer;
    flex: none;
    transition: background-color 80ms, color 80ms;
  }
  .cm-back-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }
  .cm-picker-title {
    font-size: 12px;
    font-weight: 600;
    color: var(--ink-primary);
    text-align: center;
    flex: 1;
    min-width: 0;
  }
  .cm-default-btn {
    height: 24px;
    padding: 0 8px;
    border-radius: 5px;
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-secondary);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    cursor: pointer;
    display: inline-flex;
    align-items: center;
    gap: 4px;
    flex: none;
    transition: background-color 80ms, color 80ms, border-color 80ms;
  }
  .cm-default-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
    border-color: var(--border-strong);
  }
  .cm-default-btn.is-default {
    background: var(--accent-soft);
    border-color: var(--accent-border);
    color: var(--accent);
  }

  .cm-search-block {
    padding: 7px 8px 6px;
    border-bottom: 1px solid var(--border-hairline);
  }
  .cm-search-box {
    display: flex;
    align-items: center;
    gap: 6px;
    height: 28px;
    padding: 0 8px;
    border-radius: var(--radius-control);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    color: var(--ink-muted);
  }
  .cm-search-box:focus-within {
    border-color: var(--accent-border);
    background: var(--bg-canvas);
  }
  .cm-search-input {
    flex: 1;
    min-width: 0;
    font-size: 12px;
    color: var(--ink-primary);
    background: transparent;
    border: 0;
    outline: none !important;
  }
  .cm-search-clear {
    width: 18px;
    height: 18px;
    border-radius: 4px;
    display: inline-grid;
    place-items: center;
    color: var(--ink-muted);
    cursor: pointer;
    flex: none;
  }
  .cm-search-clear:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .cm-grid-scroll {
    max-height: min(308px, calc(100dvh - 220px));
    overflow-y: auto;
    padding: 6px 8px 8px;
    display: flex;
    flex-direction: column;
    gap: 7px;
  }
  .cm-cat-group {
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .cm-cat-label {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 0 2px;
    font-size: 10.5px;
    font-weight: 500;
    color: var(--ink-muted);
  }
  .cm-glyph-grid {
    display: grid;
    grid-template-columns: repeat(8, 1fr);
    gap: 3px;
  }
  .cm-glyph-cell {
    height: 33px;
    border-radius: 5px;
    border: 1px solid transparent;
    color: var(--ink-secondary);
    display: inline-grid;
    place-items: center;
    cursor: pointer;
    transition: background-color 70ms, border-color 70ms, color 70ms;
  }
  .cm-glyph-cell:hover,
  .cm-glyph-cell.focused {
    background: var(--bg-hover);
    border-color: var(--border-subtle);
    color: var(--ink-primary);
  }
  .cm-glyph-cell.assigned {
    background: var(--accent-soft);
    border-color: var(--accent-border);
    color: var(--accent);
  }
  .cm-empty-state {
    padding: 20px 10px;
    text-align: center;
    color: var(--ink-muted);
    font-size: 12px;
  }

  .cm-picker-footer {
    height: 28px;
    padding: 0 10px;
    border-top: 1px solid var(--border-hairline);
    background: var(--bg-subtle);
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    font-size: 11px;
  }
  .cm-footer-name {
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
    color: var(--ink-primary);
    font-weight: 500;
  }
  .cm-quick-btn:focus-visible,
  .cm-tint-dot:focus-visible,
  .cm-glyph-cell:focus-visible,
  .cm-back-btn:focus-visible,
  .cm-default-btn:focus-visible,
  .cm-search-clear:focus-visible {
    --focus-offset: -1px;
  }
  @media (forced-colors: active) {
    .cm-tint-dot.selected,
    .cm-quick-btn.assigned,
    .cm-glyph-cell.assigned {
      outline: 2px solid Highlight;
      outline-offset: -1px;
    }
  }
</style>
