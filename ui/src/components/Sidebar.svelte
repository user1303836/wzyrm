<script lang="ts">
  import { onMount, tick, untrack } from 'svelte';
  import { prefersReducedMotion } from 'svelte/motion';
  import { SvelteMap } from 'svelte/reactivity';
  import { autofocus, escape, focusNearest, focusPanel, navigationKey, overlayDrag, restoreFocus, rovingList, showDialog } from '../lib/focus';
  import {
    closeContextMenu,
    openContextMenu,
    shouldAllowNativeContextMenu,
    type ContextMenuAction,
    type ContextMenuEntry
  } from '../lib/contextMenu';
  import { nameForm, submitName, unchangedForm } from '../lib/nameForm';
  import { dismissLayer } from '../lib/layerStack';
  import { navHash } from '../lib/navHistory';
  import { channelLabel } from '../lib/channels';
  import { isMergeableChannel, pruneChannelSelection, updateChannelSelection } from '../lib/channelMerge';
  import { dropChannel, stepChannel, type ChannelGroup, type ChannelMove } from '../lib/channelOrder';
  import {
    clampSidebarWidth, inlineRename, isUnusedStarter, lenses, lensRows, lensTile, moveLens, pruneThreadFolds,
    sidebarPrefs, sidebarStorageKey, sidebarWidth, toggleEntry, trackSidebarResize, trackThreadNavigation,
    type SidebarPrefs, type SidebarSize
  } from '../lib/sidebar';
  import {
    loadRecentSymbols,
    normalizeRowTint,
    parseRecentSymbols,
    recentSymbolsStorageKey,
    recordRecentSymbol,
    type RowTintId
  } from '../lib/symbols';
  import type { Category, Channel, GlobalLens, NavTarget, SavedView, Tag } from '../lib/types';
  import { formatTTL } from '../lib/format';
  import { formatComboDisplay } from '../lib/hotkeys';
  import { shouldIgnoreFileDrop } from '../lib/native';
  import { subscribeChannelMoveDrag, watchDragReset, type ChannelMoveDragState } from '../lib/dragPreview';
  import ChannelSymbol from './ChannelSymbol.svelte';
  import Icon from './Icon.svelte';
  import SymbolContextMenu, { type SymbolMenuTarget } from './SymbolContextMenu.svelte';
  import TagLabel from './TagLabel.svelte';

  let {
    categories,
    channels,
    channelsReady,
    draggingFiles,
    libraryId,
    libraryCount,
    freshDevices,
    tags,
    savedViews = [],
    activeNav,
    collapsed = false,
    mobile = false,
    openedBy = null,
    tauriMac = false,
    quickFindCombo = 'Mod+K',
    settingsCombo = 'Mod+,',
    onSelect,
    onOpenSearch,
    onOpenAddDevice,
    onOpenSettings,
    trashCount,
    onOpenTrash,
    onCreateChannel,
    onCreateCategory,
    onToggleCategory,
    onRenameCategory,
    onDeleteCategory,
    onUpdateChannelStyle,
    onUpdateCategoryStyle,
    onEditView,
    onDeleteView,
    onDropItemOnChannel,
    onDropItemsOnChannel,
    onDropFilesOnChannel,
    onRenameChannel,
    onReorder,
    onMergeChannels,
    channelActions,
    onCloseMobile
  }: {
    categories: Category[];
    channels: Channel[];
    channelsReady: boolean;
    draggingFiles: boolean;
    libraryId: string | null;
    libraryCount: number;
    freshDevices: boolean;
    tags: Tag[];
    savedViews?: SavedView[];
    activeNav: NavTarget;
    collapsed?: boolean;
    mobile?: boolean;
    openedBy?: 'action' | 'swipe' | null;
    tauriMac?: boolean;
    quickFindCombo?: string;
    settingsCombo?: string;
    onSelect: (nav: NavTarget) => void;
    onOpenSearch: () => void;
    onOpenAddDevice?: () => void;
    onOpenSettings: () => void;
    trashCount: number;
    onOpenTrash: () => void;
    onCreateChannel: (name: string, icon: string, categoryId: string | null) => Promise<string>;
    onCreateCategory: (name: string) => Promise<void>;
    onToggleCategory: (cat: Category) => Promise<void>;
    onRenameCategory: (cat: Category, name: string) => Promise<void>;
    onDeleteCategory?: (cat: Category) => Promise<void>;
    onUpdateChannelStyle?: (channel: Channel, patch: { icon?: string; tint?: string }) => Promise<void>;
    onUpdateCategoryStyle?: (cat: Category, patch: { icon?: string; tint?: string }) => Promise<void>;
    onEditView: (view: SavedView, name: string, query: string) => Promise<boolean>;
    onDeleteView?: (view: SavedView) => Promise<void>;
    onDropItemOnChannel: (itemId: string, channelSlug: string) => Promise<void>;
    onDropItemsOnChannel?: (itemIds: string[], channelSlug: string) => Promise<void>;
    onDropFilesOnChannel: (files: File[], channelId: string, threadId?: string) => void;
    onRenameChannel?: (channel: Channel, newName: string) => Promise<void>;
    onReorder: (move: ChannelMove) => void;
    onMergeChannels?: (channels: Channel[]) => void;
    channelActions: (channel: Channel, startRename: () => void) => ContextMenuEntry[];
    onCloseMobile: () => void;
  } = $props();

  let dragOverSlug = $state<string | null>(null);
  let pointerDrag = $state<ChannelMoveDragState>({
    active: false,
    sourceChannelSlug: null,
    hoveredSlug: null,
    hoveredValid: false
  });
  const mobileOpen = $derived(openedBy !== null);
  let rail: HTMLElement;
  let slide = $state(false);
  $effect(() => {
    if (!mobile) return;
    // Crossing the breakpoint places the closed drawer offscreen immediately.
    let frame = requestAnimationFrame(() => {
      frame = requestAnimationFrame(() => slide = true);
    });
    return () => { cancelAnimationFrame(frame); slide = false; };
  });
  $effect(() => {
    if (!mobileOpen) return;
    if (!mobile) return onCloseMobile();
    return focusPanel(rail, 'modal', openedBy === 'swipe' ? rail : undefined).destroy;
  });

  let channelForm = $state<ReturnType<typeof nameForm>>();
  let newChanCategory = $state<string>('');
  let categoryForm = $state<ReturnType<typeof nameForm>>();
  let tagsExpanded = $state(false);
  let renaming = $state<Channel | Category | null>(null);
  let renameDraft = $state('');
  let editingView = $state<SavedView | null>(null);
  let viewName = $state('');
  let viewQuery = $state('');
  let savingView = $state(false);
  let selectedChannelIds = $state.raw(new Set<string>());
  let selectionAnchorId = $state<string | null>(null);
  let symbolMenu = $state<{
    kind: 'channel' | 'category';
    id: string;
    x: number;
    y: number;
    anchor?: Element | null;
    placement: 'below' | 'cursor';
  } | null>(null);
  let recentSymbols = $state<string[]>(loadRecentSymbols(null));
  let justUpdatedKey = $state<string | null>(null);
  let flashTimer: ReturnType<typeof setTimeout> | undefined;

  export function hasChannelSelection(): boolean {
    return selectedChannelIds.size > 0;
  }

  export function clearChannelSelection(): boolean {
    if (!selectedChannelIds.size) return false;
    selectedChannelIds = new Set();
    return true;
  }

  export function closeSymbolMenu(): void {
    symbolMenu = null;
  }

  function readPrefs(key: string) {
    try { return sidebarPrefs(localStorage.getItem(key)); }
    catch { return sidebarPrefs(null); }
  }

  export function reloadPrefs() {
    prefs = readPrefs(storageKey);
  }

  async function restoreRenameFocus(target: Channel | Category) {
    await tick();
    if (renaming) return;
    const active = document.activeElement;
    if (active && active !== document.body && !rail?.contains(active)) return;
    if ('slug' in target) focusChannelById(target.id);
    else focusCategoryById(target.id);
  }

  function startInlineRename(target: Channel | Category) {
    selectedChannelIds = new Set();
    renaming = target;
    renameDraft = target.name;
  }

  function cancelInlineRename() {
    const target = renaming;
    renaming = null;
    if (!target) return;
    void restoreRenameFocus(target);
  }

  function commitInlineRename(restore = false) {
    const target = renaming;
    renaming = null;
    if (!target) return;
    if (restore) void restoreRenameFocus(target);
    const next = inlineRename(target, renameDraft);
    if (!next) return;
    if ('slug' in target) void onRenameChannel?.(target, next);
    else void onRenameCategory(target, next);
  }

  function editView(view: SavedView) {
    editingView = { ...view };
    viewName = view.name;
    viewQuery = view.query;
  }

  async function submitView(e: SubmitEvent) {
    e.preventDefault();
    const view = editingView;
    if (!view || !viewName.trim() || !viewQuery.trim() || savingView) return;
    const unchanged = unchangedForm(e, () => [viewName, viewQuery]);
    const name = viewName.trim(), query = viewQuery.trim();
    savingView = true;
    try {
      const saved = await onEditView(view, name, query);
      if (saved && view === editingView) editingView = unchanged() ? null : { ...view, name, query };
    } finally {
      savingView = false;
    }
  }

  function cancelChannel() {
    channelForm = undefined;
    newChanCategory = '';
  }

  function cancelCategory() {
    categoryForm = undefined;
  }

  const editor = $derived(renaming ? ('slug' in renaming ? 'Rename channel' : 'Rename category')
    : editingView ? 'Edit saved view' : channelForm ? 'New channel' : categoryForm ? 'New category' : null);

  function cancelEditor() {
    if (renaming) cancelInlineRename();
    else if (editingView) editingView = null;
    else if (channelForm) cancelChannel();
    else cancelCategory();
  }

  const storageKey = $derived(sidebarStorageKey(libraryId));
  let prefs = $derived(readPrefs(storageKey));
  const { order, hidden, favorites: favoriteKeys, showAll, collapsedChannels } = $derived(prefs);
  const foldedChannels = $derived(new Set(collapsedChannels));
  const hasFolds = $derived(collapsedChannels.length > 0);
  const hasThreads = $derived(channels.some(ch => ch.threads?.length));
  const threadMotions = new SvelteMap<string, Animation>();
  let revealedCategory = $state<string | null>(null);
  let configuring = $state(false);
  let configureButton = $state<HTMLButtonElement>();
  let resizing = $state<SidebarSize & {
    id: number; handle: HTMLElement; key: string; offset: number; move: ReturnType<typeof trackSidebarResize>;
  } | null>(null);
  const width = $derived(resizing?.width ?? prefs.width);
  const compact = $derived(!mobile && (resizing?.compact ?? prefs.compact));
  const recentKey = $derived(recentSymbolsStorageKey(libraryId));

  $effect(() => {
    const key = storageKey;
    const rKey = recentKey;
    recentSymbols = loadRecentSymbols(libraryId);
    function sync(event: StorageEvent) {
      if (event.key === key) {
        finishResize();
        prefs = sidebarPrefs(event.newValue);
        if (compact) configuring = false;
        const id = document.activeElement?.closest<HTMLElement>('[data-sidebar-thread]')?.dataset.channelDropId;
        if (id && foldedChannels.has(id)) {
          void tick().then(() => {
            const disclosure = rail?.querySelector<HTMLButtonElement>(`[aria-controls="threads-${CSS.escape(id)}"]`);
            const channel = channelById.get(id);
            if (disclosure) focusNearest(disclosure);
            else if (channel) focusChannel(channel.slug);
          });
        }
      }
      if (event.key === rKey) recentSymbols = parseRecentSymbols(event.newValue);
    }
    window.addEventListener('storage', sync);
    return () => window.removeEventListener('storage', sync);
  });

  function flashTarget(kind: 'channel' | 'category', id: string) {
    justUpdatedKey = `${kind}:${id}`;
    clearTimeout(flashTimer);
    flashTimer = setTimeout(() => {
      if (justUpdatedKey === `${kind}:${id}`) justUpdatedKey = null;
    }, 360);
  }

  onMount(() => () => {
    clearTimeout(flashTimer);
    for (const motion of threadMotions.values()) motion.cancel();
  });

  function save(patch: Partial<SidebarPrefs>) {
    prefs = { ...prefs, ...patch };
    try { localStorage.setItem(storageKey, JSON.stringify(prefs)); } catch {}
  }

  function toggleThreads(id: string) {
    const expanding = foldedChannels.has(id);
    save({ collapsedChannels: toggleEntry(collapsedChannels, id) });

    const running = threadMotions.get(id);
    if (document.hidden || prefersReducedMotion.current) return running?.cancel();
    if (running) return running.reverse();
    const list = document.getElementById(`threads-${id}`);
    if (!list) return;
    const hidden = { opacity: 0, transform: 'translateY(-3px)' };
    const shown = { opacity: 1, transform: 'translateY(0)' };
    const motion = list.animate(expanding ? [hidden, shown] : [shown, hidden], {
      duration: 100, easing: 'ease-out', fill: 'both'
    });
    threadMotions.set(id, motion);
    motion.onfinish = motion.oncancel = () => {
      motion.onfinish = motion.oncancel = null;
      motion.cancel();
      threadMotions.delete(id);
    };
  }

  function threadAction(ch: Channel): ContextMenuAction {
    const folded = foldedChannels.has(ch.id);
    return {
      kind: 'action', id: 'toggle-threads', label: folded ? 'Expand threads' : 'Collapse threads',
      icon: folded ? 'chevron-right' : 'chevron-down', onSelect: () => toggleThreads(ch.id)
    };
  }

  function categoryFolded(cat: Category) {
    return cat.collapsed && cat.id !== revealedCategory;
  }

  function toggleCategory(cat: Category) {
    if (cat.collapsed && cat.id === revealedCategory) revealedCategory = null;
    else void onToggleCategory(cat);
  }

  function positionSettings(dialog: HTMLDialogElement) {
    if (!configureButton) return;
    const rect = configureButton.getBoundingClientRect();
    dialog.style.top = `${Math.min(rect.bottom + 6, Math.max(8, window.innerHeight - dialog.offsetHeight - 8))}px`;
  }

  function startResize(e: PointerEvent & { currentTarget: HTMLElement }) {
    // Leaving pointer focus here would turn on :focus-visible at the next keypress.
    e.preventDefault();
    e.currentTarget.blur();
    if (e.button !== 0 || !e.isPrimary) return finishResize();
    e.currentTarget.setPointerCapture(e.pointerId);
    resizing = {
      id: e.pointerId, handle: e.currentTarget, key: storageKey, width, compact,
      offset: compact ? 0 : width - e.clientX, move: trackSidebarResize({ width, compact })
    };
  }

  function resize(e: PointerEvent) {
    if (resizing?.id !== e.pointerId) return;
    if (e.buttons !== 1) {
      // A second mouse button dispatches pointermove instead of pointerdown.
      e.preventDefault();
      return finishResize();
    }
    Object.assign(resizing, resizing.move(e.clientX + resizing.offset));
  }

  function finishResize(e?: PointerEvent) {
    const drag = resizing;
    if (!drag || (e && drag.id !== e.pointerId)) return;
    if (e?.type === 'pointerup' && e.button === 0) {
      const size = drag.move(e.clientX + drag.offset);
      if (size.width !== prefs.width || size.compact !== prefs.compact) save(size);
    }
    resizing = null;
    if (drag.handle.hasPointerCapture(drag.id)) drag.handle.releasePointerCapture(drag.id);
  }

  $effect(() => {
    if (!resizing) return;
    if (mobile || collapsed || storageKey !== resizing.key) return finishResize();
    const events = new AbortController();
    const options = { capture: true, signal: events.signal };
    window.addEventListener('keydown', e => dismissLayer(e, [finishResize]), options);
    window.addEventListener('contextmenu', e => { e.preventDefault(); finishResize(); }, options);
    return () => events.abort();
  });

  function setCompact(value: boolean, event?: MouseEvent) {
    configuring = false;
    save({ compact: value });
    if (event?.detail === 0) void tick().then(() => configureButton?.focus({ preventScroll: true }));
  }

  function railTip(label: string, count?: number) {
    if (compact) return count ? `${label} (${count.toLocaleString()})` : label;
  }

  function resizeKey(e: KeyboardEvent & { currentTarget: HTMLElement }) {
    if (dismissLayer(e, [() => e.currentTarget.blur()])) return;
    let width = prefs.width;
    if (e.key === 'ArrowLeft' && (compact || width === sidebarWidth.min)) {
      e.preventDefault();
      if (!compact) setCompact(true);
      return;
    }
    if (e.key === 'ArrowLeft') width -= 8;
    else if (e.key === 'ArrowRight') width += compact ? 0 : 8;
    else if (e.key === 'Home') width = sidebarWidth.min;
    else if (e.key === 'End') width = sidebarWidth.max;
    else if (e.key === 'Enter') width = sidebarWidth.default;
    else return;
    e.preventDefault();
    save({ compact: false, width: clampSidebarWidth(width) });
  }

  function favoriteAction(key: string): ContextMenuAction {
    return {
      kind: 'action', id: 'favorite', icon: 'star',
      label: prefs.favorites.includes(key) ? 'Remove from Favorites' : 'Add to Favorites',
      onSelect: () => save({ favorites: toggleEntry(prefs.favorites, key) })
    };
  }

  function openTargetSymbolMenu(event: MouseEvent, kind: 'channel' | 'category', id: string) {
    if (event.type === 'contextmenu' && shouldAllowNativeContextMenu(event)) return;
    if (event.type === 'click' && event.currentTarget instanceof HTMLButtonElement) {
      event.stopPropagation();
      if (symbolMenu?.kind === kind && symbolMenu.id === id && symbolMenu.placement === 'below') {
        symbolMenu = null;
        return;
      }
      closeContextMenu();
      const rect = event.currentTarget.getBoundingClientRect();
      symbolMenu = {
        kind,
        id,
        x: rect.right + 4,
        y: rect.top,
        anchor: event.currentTarget,
        placement: 'below'
      };
      return;
    }
    event.preventDefault();
    event.stopPropagation();
    closeContextMenu();
    const anchor = event.currentTarget instanceof Element ? event.currentTarget : null;
    const keyboardOrigin = event.clientX === 0 && event.clientY === 0 && anchor;
    const rect = keyboardOrigin ? anchor.getBoundingClientRect() : null;
    symbolMenu = {
      kind,
      id,
      x: rect ? rect.left + Math.min(rect.width, 160) : event.clientX,
      y: rect ? rect.bottom : event.clientY,
      anchor,
      placement: 'cursor'
    };
  }

  function channelMenu(event: MouseEvent, channel: Channel) {
    if (onMergeChannels && selectedChannelIds.size >= 2 && selectedChannelIds.has(channel.id)) {
      const targets = selectedChannels;
      if (targets.length >= 2) {
        symbolMenu = null;
        openContextMenu(event, [
          {
            kind: 'action',
            id: 'merge-channels',
            label: `Merge ${targets.length} channels…`,
            icon: 'merge',
            onSelect: () => onMergeChannels?.(targets)
          },
          { kind: 'divider' },
          {
            kind: 'action',
            id: 'clear-channel-selection',
            label: 'Clear selection',
            icon: 'x',
            onSelect: () => { clearChannelSelection(); }
          }
        ]);
        return;
      }
    }
    openTargetSymbolMenu(event, 'channel', channel.id);
  }

  function categoryMenu(event: MouseEvent, cat: Category) {
    openTargetSymbolMenu(event, 'category', cat.id);
  }

  async function handleAssignSymbol(kind: 'channel' | 'category', id: string, symbolId: string) {
    if (symbolId) {
      recentSymbols = recordRecentSymbol(libraryId, symbolId);
    }
    flashTarget(kind, id);
    if (kind === 'channel') {
      const ch = channelById.get(id);
      if (ch) await onUpdateChannelStyle?.(ch, { icon: symbolId });
    } else {
      const cat = categories.find((c) => c.id === id);
      if (cat) await onUpdateCategoryStyle?.(cat, { icon: symbolId });
    }
  }

  async function handleAssignTint(kind: 'channel' | 'category', id: string, tint: RowTintId | '') {
    if (kind === 'channel') {
      const ch = channelById.get(id);
      if (ch) await onUpdateChannelStyle?.(ch, { tint });
    } else {
      const cat = categories.find((c) => c.id === id);
      if (cat) await onUpdateCategoryStyle?.(cat, { tint });
    }
  }

  function viewMenu(event: MouseEvent, view: SavedView) {
    const entries: ContextMenuEntry[] = [
      favoriteAction(`view:${view.id}`),
      { kind: 'action', id: 'edit', label: 'Edit saved view', icon: 'bookmark', onSelect: () => editView(view) }
    ];
    if (onDeleteView) entries.push({ kind: 'divider' }, {
      kind: 'action', id: 'delete', label: 'Delete saved view', icon: 'trash', danger: true,
      onSelect: () => onDeleteView?.(view)
    });
    openContextMenu(event, entries);
  }

  const favorites = $derived.by(() => {
    const available = new Map<string, Channel | SavedView>();
    for (const ch of channels) if (ch.kind !== 'scratchpad') available.set(`channel:${ch.id}`, ch);
    for (const view of savedViews) available.set(`view:${view.id}`, view);
    return favoriteKeys.map((key) => available.get(key)).filter((entry) => entry !== undefined);
  });
  const visibleLenses = $derived(order.filter((id) => !hidden.includes(id)));
  const rows = $derived(compact ? visibleLenses.map(id => [id]) : lensRows(visibleLenses));
  const views = $derived(savedViews.filter((view) => !favoriteKeys.includes(`view:${view.id}`)));
  const regular = $derived(channels.filter((ch) => ch.kind !== 'scratchpad' && !favoriteKeys.includes(`channel:${ch.id}`)));
  const scratchpad = $derived(channels.find((ch) => ch.kind === 'scratchpad'));
  const general = $derived(channels.find((ch) => ch.slug === 'general'));
  const uncategorized = $derived(regular.filter((ch) => !ch.category_id));
  const starters = $derived(uncategorized.filter((ch) => isUnusedStarter(ch, general) && !isChannelActive(ch.slug)));
  const dragging = $derived(draggingFiles || pointerDrag.active);
  const topGroup = $derived({
    id: null, channels: showAll ? uncategorized : uncategorized.filter(ch => !starters.includes(ch))
  });
  const channelsByCategory = $derived(categories.map((cat) => ({
    id: cat.id, cat, channels: regular.filter(ch => ch.category_id === cat.id)
  })));
  const visibleGroups = $derived([topGroup, ...channelsByCategory.filter(group => !categoryFolded(group.cat))]);
  const channelById = $derived(new Map(channels.map((ch) => [ch.id, ch])));
  const activeSymbolMenuTarget = $derived.by((): SymbolMenuTarget | null => {
    if (!symbolMenu) return null;
    if (symbolMenu.kind === 'channel') {
      const ch = channelById.get(symbolMenu.id);
      if (!ch) return null;
      return {
        kind: 'channel',
        id: ch.id,
        name: ch.kind === 'scratchpad' ? channelLabel(ch.slug) : ch.name,
        channel: ch,
        x: symbolMenu.x,
        y: symbolMenu.y,
        anchor: symbolMenu.anchor,
        placement: symbolMenu.placement,
        actions: [
          ...(ch.kind === 'scratchpad' ? [] : [favoriteAction(`channel:${ch.id}`)]),
          ...(ch.threads?.length ? [threadAction(ch)] : []),
          ...channelActions(ch, () => startInlineRename(ch))
        ]
      };
    }
    const cat = categories.find((c) => c.id === symbolMenu?.id);
    if (!cat) return null;
    const actions: ContextMenuEntry[] = [
      {
        kind: 'action',
        id: 'new-in-category',
        label: 'New Channel Here',
        icon: 'plus',
        onSelect: () => {
          cancelCategory();
          channelForm = nameForm();
          newChanCategory = cat.id;
        }
      },
      {
        kind: 'action',
        id: 'rename-category',
        label: 'Rename Category',
        icon: 'file-text',
        onSelect: () => startInlineRename(cat)
      },
      {
        kind: 'action',
        id: 'toggle-category',
        label: categoryFolded(cat) ? 'Expand Category' : 'Collapse Category',
        icon: categoryFolded(cat) ? 'chevron-down' : 'chevron-right',
        onSelect: () => toggleCategory(cat)
      }
    ];
    if (onDeleteCategory) {
      actions.push(
        { kind: 'divider' },
        {
          kind: 'action',
          id: 'delete-category',
          label: 'Delete Category',
          icon: 'trash',
          danger: true,
          onSelect: () => void onDeleteCategory?.(cat)
        }
      );
    }
    return {
      kind: 'category',
      id: cat.id,
      name: cat.name,
      category: cat,
      x: symbolMenu.x,
      y: symbolMenu.y,
      anchor: symbolMenu.anchor,
      placement: symbolMenu.placement,
      actions
    };
  });

  $effect(() => {
    if (symbolMenu && !activeSymbolMenuTarget) {
      symbolMenu = null;
    }
  });
  const activeChannel = $derived(
    activeNav.kind === 'channel' ? channels.find(c => c.slug === activeNav.slug) : undefined
  );
  const threadParent = $derived(activeNav.kind === 'channel' && activeNav.threadId ? activeChannel?.id : undefined);
  const enteredThread = trackThreadNavigation();
  $effect.pre(() => {
    const threadId = activeNav.kind === 'channel' ? activeNav.threadId : null;
    const channel = threadId || revealedCategory ? activeChannel : undefined;
    const category = channel?.category_id ? categories.find(cat => cat.id === channel.category_id) : undefined;
    if (revealedCategory && (!category?.collapsed || category.id !== revealedCategory)) revealedCategory = null;
    if (threadId && channel?.category_id && !category && !channelsReady) return;
    if (!enteredThread(libraryId, channel, threadId) || !channel) return;
    if (foldedChannels.has(channel.id)) toggleThreads(channel.id);
    // Reveal the path locally without changing a synced category preference.
    if (category?.collapsed && !favoriteKeys.includes(`channel:${channel.id}`)) {
      revealedCategory = category.id;
    }
    void tick().then(() => rail?.querySelector('[data-sidebar-thread][aria-current]')?.scrollIntoView({ block: 'nearest' }));
  });

  $effect(() => {
    // The startup snapshot can contain only a subset of the library.
    if (!channelsReady || !hasFolds) return;
    const byId = channelById;
    untrack(() => {
      const next = pruneThreadFolds(collapsedChannels, byId);
      if (next !== collapsedChannels) save({ collapsedChannels: next });
    });
  });
  const visibleMergeableChannelIds = $derived.by(() => {
    const ids: string[] = [];
    for (const entry of favorites) {
      if ('slug' in entry && isMergeableChannel(entry)) ids.push(entry.id);
    }
    for (const group of visibleGroups) {
      for (const ch of group.channels) {
        if (isMergeableChannel(ch)) ids.push(ch.id);
      }
    }
    return ids;
  });
  const selectedChannels = $derived(
    visibleMergeableChannelIds
      .filter((id) => selectedChannelIds.has(id))
      .map((id) => channelById.get(id))
      .filter((ch): ch is Channel => !!ch)
  );

  $effect(() => {
    const pruned = pruneChannelSelection(selectedChannelIds, visibleMergeableChannelIds);
    if (pruned !== selectedChannelIds) selectedChannelIds = pruned;
    if (selectionAnchorId && !visibleMergeableChannelIds.includes(selectionAnchorId)) {
      selectionAnchorId = null;
    }
  });

  function handleChannelClick(e: MouseEvent, ch: Channel) {
    if (e.metaKey || e.ctrlKey || e.shiftKey) {
      e.preventDefault();
      if (!isMergeableChannel(ch)) return;
      const next = updateChannelSelection(
        selectedChannelIds,
        selectionAnchorId,
        ch.id,
        visibleMergeableChannelIds,
        { metaOrCtrl: e.metaKey || e.ctrlKey, shift: e.shiftKey, activeChannelId: activeChannel?.id ?? null }
      );
      selectedChannelIds = next.selected;
      selectionAnchorId = next.anchorId;
      return;
    }
    if (selectedChannelIds.size) selectedChannelIds = new Set();
    selectionAnchorId = isMergeableChannel(ch) ? ch.id : null;
    onSelect({ kind: 'channel', slug: ch.slug });
    onCloseMobile();
  }

  const channelMime = 'application/x-wzyrm-channel-id';
  let moving = $state<string>();
  let insertion = $state<{ id: string | null; after: boolean }>();
  let announcement = $state('');

  function startReorder(e: DragEvent, id: string) {
    if (!e.dataTransfer) return;
    e.dataTransfer.effectAllowed = 'move';
    e.dataTransfer.setData(channelMime, id);
    moving = id;
  }

  function endReorder() {
    moving = undefined;
    insertion = undefined;
    dragOverSlug = null;
  }

  onMount(() => watchDragReset(() => {
    endReorder();
    finishResize();
  }));

  function reorderTarget(e: DragEvent, group: ChannelGroup, row?: Channel) {
    if (!moving || !e.dataTransfer?.types.includes(channelMime)) return;
    e.preventDefault();
    e.stopPropagation();
    const rect = (e.currentTarget as HTMLElement).getBoundingClientRect();
    const after = !row || e.clientY >= rect.top + rect.height / 2;
    const slot = row ? group.channels.indexOf(row) + Number(after) : 0;
    const move = dropChannel(moving, group, slot);
    insertion = move ? { id: row?.id ?? group.id, after } : undefined;
    e.dataTransfer.dropEffect = move ? 'move' : 'none';
    if (e.type === 'drop') {
      if (move && e.dataTransfer.getData(channelMime) === moving) commitMove(move);
      endReorder();
    }
  }

  function commitMove(move: ChannelMove) {
    const ch = regular.find(ch => ch.id === move.channel_id);
    if (!ch) return;
    if (!move.category_id && isUnusedStarter({ ...ch, category_id: null }, general) && !prefs.showAll) {
      save({ showAll: true });
    }
    onReorder(move);
  }

  function focusChannel(slug: string) {
    const row = rail?.querySelector<HTMLElement>(`[data-channel-drop-slug="${CSS.escape(slug)}"]`);
    if (row) focusNearest(row);
  }

  function focusChannelById(id: string) {
    const row = rail?.querySelector<HTMLElement>(`button.destination[data-channel-drop-id="${CSS.escape(id)}"]`);
    if (row) focusNearest(row);
  }

  function focusCategoryById(id: string) {
    const row = rail?.querySelector<HTMLElement>(`button[data-category-id="${CSS.escape(id)}"]`);
    if (row) focusNearest(row);
  }

  // Moving between groups or renaming recreates/updates the button, including on rollback or remote updates.
  $effect.pre(() => {
    void channels;
    void categories;
    const active = document.activeElement;
    if (!(active instanceof HTMLElement) || !rail?.contains(active)) return;
    const channelId = active.dataset.channelDropSlug ? active.dataset.channelDropId : undefined;
    const categoryId = active.dataset.categoryId;
    if (channelId) void tick().then(() => {
      if (document.activeElement === document.body) focusChannelById(channelId);
    });
    else if (categoryId) void tick().then(() => {
      if (document.activeElement === document.body) focusCategoryById(categoryId);
    });
  });

  async function reorderKey(e: KeyboardEvent, ch: Channel) {
    if (!e.altKey || e.ctrlKey || e.metaKey || e.shiftKey || !['ArrowUp', 'ArrowDown'].includes(e.key)) return;
    e.preventDefault();
    e.stopPropagation();
    const move = stepChannel(ch.id, visibleGroups, e.key === 'ArrowUp' ? -1 : 1);
    if (!move) return;
    commitMove(move);
    await tick();
    focusChannel(ch.slug);
    const group = visibleGroups.find(group => group.id === move.category_id);
    if (group) {
      const name = categories.find(cat => cat.id === group.id)?.name ?? 'Channels';
      announcement = `${ch.name}, ${name}, ${group.channels.findIndex(c => c.id === ch.id) + 1} of ${group.channels.length}`;
    }
  }

  function channelKey(e: KeyboardEvent, ch: Channel, group?: ChannelGroup) {
    const key = navigationKey(e);
    if (ch.threads?.length && (key === 'ArrowLeft' || key === 'ArrowRight')) {
      e.preventDefault();
      if ((key === 'ArrowLeft') !== foldedChannels.has(ch.id)) toggleThreads(ch.id);
    } else if (group) void reorderKey(e, ch);
  }

  function isLensActive(l: GlobalLens): boolean {
    return activeNav.kind === 'lens' && activeNav.lens === l;
  }

  let pressedButton: HTMLButtonElement | null = null;
  function rememberPress(e: PointerEvent) {
    pressedButton = e.pointerType === 'mouse' && e.button === 0 && e.target instanceof Element
      ? e.target.closest('button') : null;
  }

  function leaveRail(e: PointerEvent) {
    // Free Space for preview only on the clicked button. A resize can fire pointerleave after focus moves.
    const button = pressedButton;
    pressedButton = null;
    if (e.pointerType === 'mouse' && e.relatedTarget instanceof Element && button && button === document.activeElement &&
        !button.matches(':focus-visible') && (compact || button.matches('[data-lens], .thread-toggle'))) button.blur();
  }

  function lensKey(e: KeyboardEvent, row: number, column: number) {
    const key = navigationKey(e);
    if (key === 'ArrowLeft' || key === 'ArrowRight') {
      column += key === 'ArrowLeft' ? -1 : 1;
    } else if (key === 'ArrowUp' || key === 'ArrowDown') {
      row += key === 'ArrowUp' ? -1 : 1;
      if (!rows[row]) return;
      column = Math.min(column, rows[row].length - 1);
    } else return;
    const id = rows[row][column];
    const target = id && rail.querySelector<HTMLElement>(`[data-lens="${id}"]`);
    if (target) {
      e.preventDefault();
      focusNearest(target);
    }
  }

  function isViewActive(viewId: string): boolean {
    return activeNav.kind === 'view' && activeNav.view.id === viewId;
  }

  function isChannelActive(slug: string, threadId?: string | null): boolean {
    if (activeNav.kind !== 'channel') return false;
    if (activeNav.slug !== slug) return false;
    return (activeNav.threadId ?? null) === (threadId ?? null);
  }

  async function submitChannel(e: SubmitEvent) {
    e.preventDefault();
    const form = channelForm;
    if (!form) return;
    const library = libraryId;
    const element = e.currentTarget as HTMLFormElement;
    const origin = navHash(activeNav);
    const created = await submitName(form, name => onCreateChannel(name, '', newChanCategory || null));
    if (!created || form !== channelForm || library !== libraryId) return;
    const focused = element.contains(document.activeElement) || document.activeElement === document.body || document.activeElement === rail;
    cancelChannel();
    if (focused && origin === navHash(activeNav) && (!mobile || mobileOpen)) {
      onSelect({ kind: 'channel', slug: created.result });
      onCloseMobile();
    }
  }

  async function submitCategory(e: SubmitEvent) {
    e.preventDefault();
    const form = categoryForm;
    if (form && await submitName(form, onCreateCategory) && form === categoryForm) cancelCategory();
  }

  onMount(() => {
    return subscribeChannelMoveDrag((next) => {
      pointerDrag = next;
    });
  });

  function isValidDropHighlight(slug: string): boolean {
    if (dragOverSlug === slug) return true;
    return pointerDrag.active && pointerDrag.hoveredSlug === slug && pointerDrag.hoveredValid;
  }

  function isSameChannelHover(slug: string): boolean {
    return pointerDrag.active && pointerDrag.hoveredSlug === slug && !pointerDrag.hoveredValid;
  }

  function handleChannelDragOver(e: DragEvent, ch: Channel, group?: ChannelGroup) {
    if (group && e.dataTransfer?.types.includes(channelMime)) return reorderTarget(e, group, ch);
    if (
      e.dataTransfer?.types.includes('application/x-wzyrm-item') ||
      e.dataTransfer?.types.includes('application/x-wzyrm-items') ||
      (e.dataTransfer?.types.includes('Files') && !shouldIgnoreFileDrop(e))
    ) {
      e.preventDefault();
      dragOverSlug = ch.slug;
    }
  }

  function leaveChannel(e: DragEvent) {
    if (e.relatedTarget instanceof Node && (e.currentTarget as HTMLElement).contains(e.relatedTarget)) return;
    insertion = undefined;
    if (!(e.relatedTarget instanceof Element && e.relatedTarget.closest('.channel-row'))) {
      dragOverSlug = null;
    }
  }

  function dropFiles(e: DragEvent, channel: Channel, threadId?: string) {
    if (!e.dataTransfer?.files.length || shouldIgnoreFileDrop(e)) return false;
    e.preventDefault();
    onDropFilesOnChannel(Array.from(e.dataTransfer.files), channel.id, threadId);
    return true;
  }

  async function handleChannelDrop(e: DragEvent, channel: Channel, group?: ChannelGroup) {
    dragOverSlug = null;
    if (group && e.dataTransfer?.types.includes(channelMime)) return reorderTarget(e, group, channel);
    if (dropFiles(e, channel)) return;
    const { slug } = channel;
    const rawMulti = e.dataTransfer?.getData('application/x-wzyrm-items');
    if (rawMulti) {
      e.preventDefault();
      try {
        const ids = JSON.parse(rawMulti) as string[];
        if (Array.isArray(ids) && ids.length > 0) {
          if (onDropItemsOnChannel) {
            await onDropItemsOnChannel(ids, slug);
          } else {
            for (const id of ids) await onDropItemOnChannel(id, slug);
          }
          return;
        }
      } catch {}
    }
    const itemId = e.dataTransfer?.getData('application/x-wzyrm-item');
    if (itemId) {
      e.preventDefault();
      await onDropItemOnChannel(itemId, slug);
    }
  }
</script>

<svelte:window ondragend={endReorder} ondrop={endReorder} />

{#snippet renameField(label: string)}
  <form class="px-1.5 py-0.5" use:escape={cancelInlineRename}
    onsubmit={(e) => { e.preventDefault(); commitInlineRename(true); }}>
    <input use:autofocus={'select'} bind:value={renameDraft} onblur={compact ? undefined : () => commitInlineRename(false)} aria-label={label}
      class="w-full h-[28px] px-2 rounded-md bg-[var(--bg-canvas)] border border-[var(--accent-border)] text-[13px] text-[var(--ink-primary)] outline-none" />
    {#if compact}
      <div class="flex justify-end gap-2 mt-3 text-xs">
        <button type="button" onclick={cancelEditor} class="cursor-pointer text-[var(--ink-secondary)] px-2">Cancel</button>
        <button type="submit" disabled={!renameDraft.trim()}
          class="px-3 h-7 rounded-md bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] cursor-pointer">Rename</button>
      </div>
    {/if}
  </form>
{/snippet}

{#snippet viewField()}
  <form class="px-1.5 py-1.5 space-y-1.5" onsubmit={submitView} use:escape={() => editingView = null}>
    <input use:autofocus={'select'} bind:value={viewName} aria-label="View name" required
      class="w-full h-7 px-2 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent-border)] text-xs outline-none" />
    <input bind:value={viewQuery} aria-label="View query" required
      class="w-full h-7 px-2 rounded-md bg-[var(--bg-canvas)] border border-[var(--border-subtle)] focus:border-[var(--accent-border)] text-xs outline-none" />
    <div class="flex justify-end gap-1.5 text-[11px]">
      <button type="button" onclick={() => editingView = null}
        class="px-2 py-0.5 text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer">Cancel</button>
      <button type="submit" disabled={savingView || !viewName.trim() || !viewQuery.trim()}
        class="px-2.5 py-0.5 rounded-md bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] cursor-pointer">Save</button>
    </div>
  </form>
{/snippet}

{#snippet creationFields()}
  {#if channelForm}
    <form use:restoreFocus use:escape={cancelChannel} onsubmit={submitChannel} class="mb-2 mx-1 p-2 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] space-y-1.5">
      <input
        use:autofocus
        bind:value={channelForm.name}
        readonly={channelForm.busy}
        aria-label="Channel name"
        placeholder="channel-name"
        required
        class="w-full px-2 py-1 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-xs text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] outline-none focus:border-[var(--accent-border)]"
      />
      {#if categories.length > 0}
        <select
          bind:value={newChanCategory}
          disabled={channelForm.busy}
          class="w-full px-2 py-1 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-[11px] text-[var(--ink-secondary)] outline-none"
        >
          <option value="">No category</option>
          {#each categories as cat}
            <option value={cat.id}>{cat.name}</option>
          {/each}
        </select>
      {/if}
      {#if channelForm.error}<p role="alert" class="text-xs text-[var(--status-danger-ink)]">{channelForm.error}</p>{/if}
      <div class="flex justify-end gap-1.5">
        <button
          type="button"
          onclick={cancelChannel}
          class="text-[11px] px-2 py-0.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
        >
          Cancel
        </button>
        <button
          type="submit"
          disabled={!channelForm.name.trim()}
          aria-disabled={channelForm.busy}
          class="text-[11px] px-2.5 py-0.5 rounded-md bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] font-medium cursor-pointer"
        >
          Add
        </button>
      </div>
    </form>
  {/if}

  {#if categoryForm}
    <form use:restoreFocus use:escape={cancelCategory} onsubmit={submitCategory} class="mb-2 mx-1 p-2 rounded-lg bg-[var(--bg-canvas)] border border-[var(--border-subtle)] space-y-1.5">
      <input
        use:autofocus
        bind:value={categoryForm.name}
        readonly={categoryForm.busy}
        aria-label="Category name"
        placeholder="Category name"
        required
        class="w-full px-2 py-1 rounded-md bg-[var(--bg-subtle)] border border-[var(--border-hairline)] text-xs text-[var(--ink-primary)] placeholder:text-[var(--ink-muted)] outline-none focus:border-[var(--accent-border)]"
      />
      {#if categoryForm.error}<p role="alert" class="text-xs text-[var(--status-danger-ink)]">{categoryForm.error}</p>{/if}
      <div class="flex justify-end gap-1.5">
        <button
          type="button"
          onclick={cancelCategory}
          class="text-[11px] px-2 py-0.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer"
        >
          Cancel
        </button>
        <button
          type="submit"
          disabled={categoryForm.busy || !categoryForm.name.trim()}
          class="text-[11px] px-2.5 py-0.5 rounded-md bg-[var(--action-primary-bg)] text-[var(--action-primary-ink)] font-medium cursor-pointer"
        >
          Create
        </button>
      </div>
    </form>
  {/if}
{/snippet}

{#snippet channelRow(ch: Channel, group?: ChannelGroup)}
  {@const scratch = ch.kind === 'scratchpad'}
  {@const name = scratch ? channelLabel(ch.slug) : ch.name}
  {@const ttl = formatTTL(ch.default_ttl_sec)}
  {@const folded = !!ch.threads?.length && foldedChannels.has(ch.id)}
  {@const current = isChannelActive(ch.slug) ? 'page' : folded && threadParent === ch.id ? 'location' : undefined}
  {@const thread = threadParent === ch.id && compact ? ch.threads?.find(th => isChannelActive(ch.slug, th.id)) : null}
  {@const multiSelected = selectedChannelIds.has(ch.id)}
  {@const rowTint = normalizeRowTint(ch.tint)}
  {@const isMenuTarget = symbolMenu?.kind === 'channel' && symbolMenu.id === ch.id}
  {@const isUpdated = justUpdatedKey === `channel:${ch.id}`}
  {#if !compact && renaming?.id === ch.id}
    {@render renameField(`Rename #${ch.slug}`)}
  {:else}
    <div
      role="group"
      data-wzyrm-part="channel-row"
      class="nav-row channel-row"
      class:active={!!current}
      class:thread-parent={threadParent === ch.id}
      class:multi-selected={multiSelected}
      class:drop={isValidDropHighlight(ch.slug)}
      class:menu-target={isMenuTarget}
      class:just-updated={isUpdated}
      data-row-tint={rowTint ?? undefined}
      ondragenter={(e) => handleChannelDragOver(e, ch, group)}
      ondragover={(e) => handleChannelDragOver(e, ch, group)}
      ondragleave={leaveChannel}
      ondrop={(e) => handleChannelDrop(e, ch, group)}
    >
      <button type="button" class="destination" data-channel-drop-slug={ch.slug}
        data-channel-drop-id={ch.id} data-drop-label={channelLabel(ch)}
        data-channel-drop-active={isValidDropHighlight(ch.slug) ? 'true' : undefined}
        data-channel-drop-same={isSameChannelHover(ch.slug) ? 'true' : undefined}
        data-channel-selected={multiSelected ? 'true' : undefined}
        aria-label={compact ? name : undefined}
        data-tip={railTip(thread ? `${name} · ${thread.title}` : scratch && ttl ? `${name} · expires after ${ttl}` : name, ch.item_count)}
        aria-current={current}
        aria-pressed={selectedChannelIds.size > 0 && !scratch ? multiSelected : undefined}
        title={compact ? undefined : scratch && ttl ? `Scratchpad · expires after ${ttl}` : group ? 'Drag or press Alt + Up or Down to reorder · Cmd/Ctrl or Shift + click to select multiple' : undefined}
        draggable={!!group}
        aria-keyshortcuts={group ? 'Alt+ArrowUp Alt+ArrowDown' : undefined}
        data-insert={insertion?.id === ch.id ? (insertion.after ? 'after' : 'before') : undefined}
        ondragstart={(e) => group && startReorder(e, ch.id)}
        onkeydown={(e) => channelKey(e, ch, group)}
        oncontextmenu={(event) => channelMenu(event, ch)}
        onclick={(e) => handleChannelClick(e, ch)}>
        <span class="row-symbol">
          <ChannelSymbol channel={ch} size={16} />
        </span>
        {#if !compact}
          <span class="truncate">{name}</span>
          <span class="nav-count font-mono-meta">
            {#if scratch && ttl}<span>{ttl}</span>{/if}
            {#if ch.item_count > 0}<span>{ch.item_count}</span>{/if}
          </span>
        {/if}
      </button>
      {#if ch.threads?.length && !compact}
        <button type="button" class="thread-toggle"
          aria-expanded={!folded} aria-controls={`threads-${ch.id}`}
          aria-label={`${folded ? 'Expand' : 'Collapse'} threads in ${name}`}
          oncontextmenu={(event) => channelMenu(event, ch)}
          onkeydown={(e) => channelKey(e, ch)}
          onclick={() => toggleThreads(ch.id)}>
          <Icon name="chevron-right" size={12} />
        </button>
      {/if}
      {#if !compact}
        <button type="button" class="row-menu" data-tip aria-label={`Actions for ${name}`} aria-haspopup="menu"
          onclick={(event) => channelMenu(event, ch)}>
          <Icon name="more" size={14} />
        </button>
      {/if}
    </div>
  {/if}
  {#if ch.threads?.length}
    <div class={compact ? 'thread-list rail-group' : 'thread-list border-l border-[var(--border-hairline)] space-y-0.5'}
      id={`threads-${ch.id}`} inert={folded} class:related={pointerDrag.hoveredSlug === ch.slug}>
      {#if !folded || threadMotions.has(ch.id)}
        {#each ch.threads as th (th.id)}
          <button type="button" data-wzyrm-part="thread-row" data-sidebar-thread={th.id} data-thread-drop-id={th.id}
            class:file-target={draggingFiles}
            aria-label={compact ? th.title : undefined} data-tip={railTip(`${name} · ${th.title}`, th.item_count)}
            ondrop={(event) => dropFiles(event, ch, th.id)}
            data-channel-drop-id={ch.id} data-drop-label={th.title} aria-current={isChannelActive(ch.slug, th.id) ? 'page' : undefined}
            onclick={() => { clearChannelSelection(); onSelect({ kind: 'channel', slug: ch.slug, threadId: th.id }); onCloseMobile(); }}
            class={`w-full h-[26px] px-2 rounded-md text-[12px] flex items-center justify-between gap-2 cursor-pointer ${
              isChannelActive(ch.slug, th.id)
                ? 'bg-[var(--bg-selected)] text-[var(--ink-primary)] font-medium'
                : 'text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)]'
            }`}>
            {#if compact}
              <Icon name="reply" />
            {:else}
              <span class="truncate">{th.title}</span>
              <span class="thread-add"><Icon name="plus" size={14} /></span>
              {#if th.item_count > 0}<span class="font-mono-meta text-[10.5px]">{th.item_count}</span>{/if}
            {/if}
          </button>
        {/each}
      {/if}
    </div>
  {/if}
{/snippet}

{#snippet viewRow(view: SavedView)}
  {#if !compact && editingView?.id === view.id}
    {@render viewField()}
  {:else}
    <div class="nav-row" class:active={isViewActive(view.id)}>
      <button type="button" class="destination" title={compact ? undefined : view.query}
        aria-label={compact ? view.name : undefined} data-tip={railTip(view.name)}
        aria-current={isViewActive(view.id) ? 'page' : undefined}
        onclick={() => { clearChannelSelection(); onSelect({ kind: 'view', view }); onCloseMobile(); }}
        oncontextmenu={(event) => viewMenu(event, view)}>
        <Icon name="bookmark" class="text-[var(--ink-muted)]" />
        {#if !compact}<span class="truncate">{view.name}</span>{/if}
      </button>
      {#if !compact}
        <button type="button" class="row-menu" data-tip aria-label={`Actions for ${view.name}`} aria-haspopup="menu"
          onclick={(event) => viewMenu(event, view)}>
          <Icon name="more" size={14} />
        </button>
      {/if}
    </div>
  {/if}
{/snippet}

{#if mobile}
  <button
    type="button"
    use:overlayDrag
    data-sidebar-backdrop
    inert={!mobileOpen}
    aria-label="Close sidebar"
    onclick={onCloseMobile}
    class="fixed inset-0 bg-[var(--bg-overlay)] z-30"
  ></button>
{/if}

<aside
  bind:this={rail}
  onpointerdowncapture={rememberPress}
  onfocusout={(e) => { if (e.target === pressedButton) pressedButton = null; }}
  onpointerleave={leaveRail}
  inert={mobile && !mobileOpen}
  tabindex="-1"
  role={mobile && mobileOpen ? 'dialog' : undefined}
  aria-modal={mobile && mobileOpen ? true : undefined}
  aria-label="Channels"
  data-wzyrm-part="rail"
  data-compact={compact || undefined}
  class:mobile
  class:slide
  class:compact
  class:dragging={dragging || !!moving}
  class:threaded={hasThreads && !compact}
  style:width={compact ? 'var(--utility-width)' : mobile ? `calc(${sidebarWidth.default}px + var(--safe-left))` : `${width}px`}
  class={`inset-y-0 left-0 z-40 shrink-0 bg-[var(--bg-sidebar)] border-r border-[var(--border-hairline)] flex-col select-none ${
    mobile ? 'fixed flex' : collapsed ? 'hidden' : 'relative flex'
  }`}
>
  {#if !mobile}
    <div class="resize" class:resizing={!!resizing} role="slider" aria-label="Sidebar width" tabindex="0"
      aria-orientation="horizontal" aria-valuemin={compact ? 0 : sidebarWidth.min} aria-valuemax={sidebarWidth.max}
      aria-valuenow={compact ? 0 : width} aria-valuetext={compact ? 'Compact icon rail' : `${width} pixels`}
      onpointerdown={startResize} onpointermove={resize} onpointerup={finishResize}
      onpointercancel={finishResize} onlostpointercapture={finishResize}
      oncontextmenu={(e) => e.preventDefault()}
      title={compact ? 'Drag right or double-click to expand.' : 'Drag to resize or show icons only. Double-click to reset.'}
      ondblclick={() => compact ? setCompact(false) : save({ width: sidebarWidth.default })} onkeydown={resizeKey}></div>
  {/if}
  <!-- macOS Tauri Overlay Titlebar safe strip -->
  {#if tauriMac}
    <div data-tauri-drag-region class="titlebar h-[var(--titlebar-height)] shrink-0 w-full"></div>
  {/if}

  {#if compact}
    <div class="rail-tools">
      <button type="button" data-tip aria-label="Expand sidebar" bind:this={configureButton} onclick={(e) => setCompact(false, e)}>
        <Icon name="chevron-right" />
      </button>
      <button type="button" data-tip aria-label="Quick Find" data-shortcut={formatComboDisplay(quickFindCombo)}
        onclick={onOpenSearch}>
        <Icon name="search" />
      </button>
    </div>
  {:else}
    <div data-tauri-drag-region={tauriMac ? '' : undefined} class="h-11 px-3 flex items-center justify-between shrink-0">
      <div class="flex items-center gap-2">
        <span class="brand-mark size-6" aria-hidden="true"></span>
        <span class="font-semibold tracking-[-0.015em] text-[14px] text-[var(--ink-primary)]">wzyrm</span>
      </div>

      <button type="button" bind:this={configureButton}
        onclick={() => configuring = true} aria-haspopup="dialog" aria-expanded={configuring}
        data-tip={mobile ? undefined : ''} aria-label="Configure lenses"
        class="configure p-1.5 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] cursor-pointer">
        <Icon name="sliders" size={14} />
      </button>
    </div>
  {/if}

  {#if configuring && !compact}
    <dialog class="lens-settings" use:showDialog={() => configuring = false} use:positionSettings aria-label="Configure lenses"
      oncancel={() => configuring = false}>
      <div class="p-2">
        <div data-tauri-drag-region class="flex items-center justify-between px-1.5 mb-1">
          <h2 class="font-medium">Lenses</h2>
          <button aria-label="Close lens settings" onclick={() => configuring = false}><Icon name="x" size={14} /></button>
        </div>
        {#each prefs.order as id, i (id)}
          {@const visible = !prefs.hidden.includes(id)}
          {@const name = lenses[id].label}
          <div class="flex items-center gap-1 h-8 pl-1.5">
            <label class="flex flex-1 items-center gap-2 h-full cursor-pointer">
              <input type="checkbox" checked={visible} disabled={visible && visibleLenses.length === 1}
                onchange={() => save({ hidden: toggleEntry(prefs.hidden, id) })} />
              {name}
            </label>
            <button aria-label={`Move ${name} up`} disabled={i === 0}
              onclick={() => save({ order: moveLens(prefs.order, id, -1) })}>
              <Icon name="chevron-up" size={14} />
            </button>
            <button aria-label={`Move ${name} down`} disabled={i === prefs.order.length - 1}
              onclick={() => save({ order: moveLens(prefs.order, id, 1) })}>
              <Icon name="chevron-down" size={14} />
            </button>
          </div>
        {/each}
        <button class="mt-1 px-1.5 text-xs" onclick={() => save({ order: sidebarPrefs(null).order, hidden: [] })}>
          Reset lenses
        </button>
        {#if !mobile}
          <div class="mt-1 pt-1 border-t border-[var(--border-hairline)]">
            <button type="button" class="compact-toggle" onclick={(e) => setCompact(true, e)}>
              <Icon name="sidebar" />
              Compact icon rail
            </button>
          </div>
        {/if}
      </div>
    </dialog>
  {/if}

  {#if !compact}
    <div class="px-2 pb-1">
      <button
        type="button"
        aria-label="Quick Find" data-shortcut={formatComboDisplay(quickFindCombo)}
        onclick={() => { onOpenSearch(); onCloseMobile(); }}
        class="find w-full px-[7px] h-9 rounded-lg bg-[var(--bg-subtle)] hover:bg-[var(--bg-hover)] border border-[var(--border-hairline)] text-[12.5px] text-[var(--ink-muted)] flex items-center justify-between transition cursor-pointer"
      >
        <span class="flex items-center gap-3 truncate">
          <Icon name="search" size={16} />
          <span class="truncate">Quick Find</span>
        </span>
        {#if quickFindCombo && !mobile}<kbd>{formatComboDisplay(quickFindCombo)}</kbd>{/if}
      </button>
    </div>
  {/if}

  <!-- Scrollable navigation -->
  <div data-workspace-rail class={compact ? 'rail-list' : [
    'flex-1 overflow-y-auto px-2 pt-1', mobile ? 'pb-1 space-y-1' : 'pb-3 space-y-4'
  ]}
    use:rovingList={{
      rows: '.lens-row, .nav-row, .thread-list:not([inert]) > [data-sidebar-thread], button[aria-expanded]:not(.thread-toggle), [data-sidebar-tag]',
      stops: '.channel-row, .thread-list:not([inert]) > [data-sidebar-thread]'
    }}>
    <nav aria-label="Views" data-wzyrm-part="lenses">
      {#each rows as row, i}
        {@const wide = row.length === 1}
        <div class="lens-row" class:pair={row.length === 2}>
          {#each row as id, j (id)}
            {@const tile = lensTile(id, wide, libraryCount, freshDevices)}
            <button type="button" class="lens" class:wide={wide && !compact} data-lens={id}
              aria-label={tile.label}
              aria-current={isLensActive(id) ? 'page' : undefined}
              data-tip={railTip(tile.fresh ? `${tile.label} · ${tile.description}` : tile.label, id === 'everything' ? libraryCount : 0)}
              title={compact ? undefined : tile.description ?? (tile.caption !== tile.label ? tile.label : undefined)}
              onkeydowncapture={(e) => lensKey(e, i, j)}
              onclick={() => { clearChannelSelection(); onSelect({ kind: 'lens', lens: id }); onCloseMobile(); }}>
              <Icon name={tile.icon} size={compact ? 16 : wide ? 17 : 19} />
              {#if !compact}
                <span>{tile.caption}</span>
                {#if tile.count}<span class="lens-count font-mono-meta">{tile.count}</span>{/if}
              {/if}
              {#if tile.fresh}<span class="arrival" class:indicator={compact} aria-hidden="true"></span>{/if}
            </button>
          {/each}
        </div>
      {/each}
    </nav>

    {#if views.length}
      <section aria-label="Saved views">
        {#if !compact}<h2 class="section-title">Views</h2>{/if}
        <div class={compact ? 'rail-group' : 'space-y-0.5'}>
          {#each views as view (view.id)}{@render viewRow(view)}{/each}
        </div>
      </section>
    {/if}

    {#if favorites.length}
      <section aria-label="Favorites">
        {#if !compact}<h2 class="section-title">Favorites</h2>{/if}
        <div class={compact ? 'rail-group' : 'space-y-0.5'}>
          {#each favorites as entry (entry.id)}
            {#if 'slug' in entry}
              {@render channelRow(entry)}
            {:else}
              {@render viewRow(entry)}
            {/if}
          {/each}
        </div>
      </section>
    {/if}

    <!-- Channels & Categories -->
    <div>
      <span class="sr-only" role="status">{announcement}</span>
      <div class={compact ? 'rail-divider' : 'px-2 mb-1 flex items-center justify-between'} role="group" aria-label="Channels"
        data-insert={insertion?.id === null ? 'after' : undefined}
        ondragover={(e) => reorderTarget(e, topGroup)} ondragleave={leaveChannel}
        ondrop={(e) => reorderTarget(e, topGroup)}>
        {#if !compact}
          <span class="text-[11px] font-medium tracking-[0.01em] text-[var(--ink-muted)]">Channels</span>
          <div class="channel-actions flex items-center gap-0.5">
            <button
              type="button"
              onclick={() => {
                cancelChannel();
                if (categoryForm) cancelCategory();
                else categoryForm = nameForm();
              }}
              class="p-1 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
              data-tip
              aria-label="New category"
            >
              <Icon name="folder-plus" size={13} />
            </button>
            <button
              type="button"
              onclick={() => {
                cancelCategory();
                if (channelForm) cancelChannel();
                else channelForm = nameForm();
              }}
              class="p-1 rounded-md text-[var(--ink-muted)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] transition cursor-pointer"
              data-tip
              aria-label="New channel"
            >
              <Icon name="plus" size={13} />
            </button>
          </div>
        {/if}
      </div>

      {#if !compact && selectedChannels.length >= 2 && onMergeChannels}
        <div class="merge-bar" role="region" aria-label="Selected channels" data-sidebar-merge-bar="true">
          <span class="merge-count">{selectedChannels.length} selected</span>
          <div class="merge-bar-actions">
            <button
              type="button"
              class="merge-trigger"
              onclick={() => onMergeChannels?.(selectedChannels)}
            >
              <Icon name="merge" size={12} />
              <span>Merge…</span>
            </button>
            <button
              type="button"
              class="merge-clear"
              aria-label="Clear channel selection"
              title="Clear selection (Esc)"
              onclick={() => { clearChannelSelection(); }}
            >
              <Icon name="x" size={12} />
            </button>
          </div>
        </div>
      {/if}

      {#if !compact}{@render creationFields()}{/if}

      <div class={compact ? 'rail-group' : 'space-y-0.5'}>
        {#each topGroup.channels as ch (ch.id)}
          {@render channelRow(ch, topGroup)}
        {/each}
        {#if starters.length}
          {@const label = prefs.showAll ? 'Show fewer' : 'More channels'}
          <button type="button" class="more-channels" class:invisible={dragging && !prefs.showAll} aria-expanded={prefs.showAll}
            aria-label={label} data-tip={railTip(label)}
            onclick={() => save({ showAll: !prefs.showAll })}>
            <Icon name={prefs.showAll ? 'chevron-up' : 'chevron-down'} size={compact ? 16 : 14} />
            {#if !compact}{label}{/if}
          </button>
        {/if}
      </div>

      <!-- Categorized channels -->
      {#each channelsByCategory as group (group.cat.id)}
        {@const folded = categoryFolded(group.cat) && !pointerDrag.revealed?.has(group.cat.id)}
        {@const catTint = normalizeRowTint(group.cat.tint)}
        {@const catMenuTarget = symbolMenu?.kind === 'category' && symbolMenu.id === group.cat.id}
        {@const catUpdated = justUpdatedKey === `category:${group.cat.id}`}
        <div class="category-block mt-3">
          {#if !compact && renaming?.id === group.cat.id}
            {@render renameField('Rename category')}
          {:else}
            <button
              type="button"
              data-wzyrm-part="category-row"
              data-category-id={group.cat.id}
              class="category-btn"
              class:menu-target={catMenuTarget}
              class:just-updated={catUpdated}
              data-row-tint={catTint ?? undefined}
              aria-expanded={!folded}
              aria-label={group.cat.name}
              data-tip={railTip(`${group.cat.name} · ${folded ? 'Expand' : 'Collapse'} category`)}
              data-drop-category={folded ? group.cat.id : undefined}
              data-insert={insertion?.id === group.id ? 'after' : undefined}
              ondragover={(e) => reorderTarget(e, group)} ondragleave={leaveChannel}
              ondrop={(e) => reorderTarget(e, group)}
              onclick={() => toggleCategory(group.cat)}
              oncontextmenu={(e) => categoryMenu(e, group.cat)}
            >
              <span class="cat-chev"><Icon name="chevron-right" size={compact ? 10 : 12} /></span>
              <span class="cat-symbol"><ChannelSymbol category={group.cat} size={compact ? 16 : 14} /></span>
              {#if !compact}<span class="truncate">{group.cat.name}</span>{/if}
            </button>
            {#if !compact}
              <button
                type="button"
                class="cat-menu-btn"
                data-tip
                aria-label={`Actions for ${group.cat.name}`}
                aria-haspopup="menu"
                onclick={(e) => categoryMenu(e, group.cat)}
              >
                <Icon name="more" size={13} />
              </button>
            {/if}
          {/if}
          {#if !folded}
            <div class={compact ? 'rail-group' : 'space-y-0.5 mt-0.5'}>
              {#each group.channels as ch (ch.id)}{@render channelRow(ch, group)}{/each}
            </div>
          {/if}
        </div>
      {/each}
    </div>

    {#if scratchpad}
      <div class={compact ? 'rail-scratch' : 'pt-2 border-t border-[var(--border-hairline)]'}>
        {@render channelRow(scratchpad)}
      </div>
    {/if}

    {#if dragging && !prefs.showAll && starters.length}
      <!-- Keep visible drop targets stationary when revealing folded channels. -->
      <div class={compact ? 'rail-group' : 'space-y-0.5'}>
        {#each starters as ch (ch.id)}{@render channelRow(ch)}{/each}
      </div>
    {/if}

    <!-- Tags -->
    {#if !compact && tags.length > 0}
      <div>
        <button
          type="button"
          aria-expanded={tagsExpanded}
          onclick={() => (tagsExpanded = !tagsExpanded)}
          class={['w-full px-2 flex items-center justify-between text-[11px] font-medium text-[var(--ink-muted)] hover:text-[var(--ink-primary)] cursor-pointer',
            mobile ? 'min-h-[44px]' : 'mb-1.5']}
        >
          <span>Tags ({tags.length})</span>
          <Icon name={tagsExpanded ? 'chevron-down' : 'chevron-right'} size={12} />
        </button>
        {#if tagsExpanded}
          <div class="flex flex-wrap gap-1 px-2">
            {#each tags.slice(0, 60) as tg (tg.id)}
              <button
                data-sidebar-tag
                type="button"
                onclick={() => {
                  clearChannelSelection();
                  onSelect({ kind: 'tag', tag: tg.name });
                  onCloseMobile();
                }}
                class={`max-w-full font-mono-meta text-[11px] px-1.5 py-0.5 rounded-sm transition cursor-pointer ${
                  activeNav.kind === 'tag' && activeNav.tag === tg.name
                    ? 'bg-[var(--accent-soft)] text-[var(--ink-primary)] border border-[var(--accent-border)]'
                    : 'bg-[var(--bg-subtle)] text-[var(--ink-secondary)] hover:bg-[var(--bg-hover)] hover:text-[var(--ink-primary)]'
                }`}
              >
                <TagLabel name={tg.name} />
              </button>
            {/each}
          </div>
        {/if}
      </div>
    {/if}
  </div>

  <div class={compact ? 'rail-tools rail-footer' : 'sidebar-footer p-2 border-t border-[var(--border-hairline)] shrink-0 space-y-0.5'}
    hidden={!compact && draggingFiles}>
    {#if compact && selectedChannels.length >= 2 && onMergeChannels}
      <button type="button" data-tip aria-label={`Merge ${selectedChannels.length} channels`}
        onclick={() => onMergeChannels?.(selectedChannels)}>
        <Icon name="merge" />
      </button>
    {/if}
    <button type="button" aria-label={compact ? 'Recently Deleted' : undefined} data-tip={railTip('Recently Deleted', trashCount)}
      class="w-full h-[30px] px-2 rounded-md text-[13px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] flex items-center gap-3 cursor-pointer"
      onclick={() => { onOpenTrash(); onCloseMobile(); }}>
      <Icon name="trash" size={16} class="text-[var(--ink-muted)]" />
      {#if !compact}
        <span>Recently Deleted</span>
        {#if trashCount > 0}<span class="ml-auto text-[11px] font-mono-meta text-[var(--ink-muted)]">{trashCount}</span>{/if}
      {/if}
    </button>
    {#if onOpenAddDevice}
      <button
        type="button"
        data-sidebar-add-device="true"
        aria-label="Add a device" data-tip={railTip('Add a device')}
        onclick={() => {
          onOpenAddDevice();
          onCloseMobile();
        }}
        class="w-full h-[30px] px-2 rounded-md text-[13px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] flex items-center justify-between transition cursor-pointer"
      >
        <span class="flex items-center gap-3">
          <Icon name="qr-code" size={16} class="text-[var(--ink-muted)]" />
          {#if !compact}<span>Add a device</span>{/if}
        </span>
      </button>
    {/if}
    <button
      type="button"
      aria-label="Settings" data-tip={railTip('Settings')} data-shortcut={formatComboDisplay(settingsCombo)}
      onclick={() => {
        onOpenSettings();
        onCloseMobile();
      }}
      class="w-full h-[30px] px-2 rounded-md text-[13px] text-[var(--ink-secondary)] hover:text-[var(--ink-primary)] hover:bg-[var(--bg-hover)] flex items-center justify-between transition cursor-pointer"
    >
      <span class="flex items-center gap-3">
        <Icon name="settings" size={16} class="text-[var(--ink-muted)]" />
        {#if !compact}<span>Settings</span>{/if}
      </span>
      {#if settingsCombo && !compact && !mobile}<kbd>{formatComboDisplay(settingsCombo)}</kbd>{/if}
    </button>
  </div>
</aside>

{#if compact && editor && !resizing && !collapsed}
  <dialog class="rail-editor" aria-label={editor} use:showDialog={cancelEditor} oncancel={cancelEditor}>
    <h2 data-tauri-drag-region class="text-sm font-medium mb-3">{editor}</h2>
    {#if renaming}
      {@render renameField('slug' in renaming ? `Rename #${renaming.slug}` : 'Rename category')}
    {:else if editingView}
      {@render viewField()}
    {:else}
      {@render creationFields()}
    {/if}
  </dialog>
{/if}

<SymbolContextMenu
  target={activeSymbolMenuTarget}
  {recentSymbols}
  onAssignSymbol={handleAssignSymbol}
  onAssignTint={handleAssignTint}
  onClose={() => { symbolMenu = null; }}
/>

<style>
  aside.mobile {
    padding: var(--safe-top) 0 var(--safe-bottom) var(--safe-left);
    transform: translate3d(0, 0, 0);
  }
  @media (height < 32rem) {
    aside.mobile { overflow-y: auto; }
    aside.mobile [data-workspace-rail] { flex: none; overflow: visible; }
    aside.mobile .lens { height: 48px; gap: 3px; }
  }
  aside.mobile[inert] { transform: translate3d(-100%, 0, 0); }
  [data-sidebar-backdrop][inert] { opacity: 0; }
  :is(aside.mobile, [data-sidebar-backdrop])[inert]:not([data-swiping]) {
    visibility: hidden;
    pointer-events: none;
  }
  @media (prefers-reduced-motion: no-preference) {
    aside.mobile.slide:not([data-swiping]) {
      transition: transform 145ms cubic-bezier(.2,.8,.2,1);
    }
    [data-sidebar-backdrop]:not([data-swiping]) {
      transition: opacity 145ms cubic-bezier(.2,.8,.2,1);
    }
    /* Allow immediate keyboard focus on open, defer hiding until the close finishes. */
    aside.mobile.slide[inert]:not([data-swiping]) { transition-property: transform, visibility; }
    [data-sidebar-backdrop][inert]:not([data-swiping]) { transition-property: opacity, visibility; }
  }

  .resize {
    position: absolute;
    inset: 0 -2px 0 auto;
    width: 4px;
    cursor: col-resize;
    touch-action: none;
    z-index: 1;
  }
  .resize:is(:hover, .resizing, :focus-visible)::before {
    content: '';
    position: absolute;
    inset: 0 auto 0 50%;
    border-left: 1px solid var(--border-strong);
  }
  .resize:focus-visible { outline: none !important; color: var(--accent); }
  .resize:focus-visible::before { border-color: currentColor; }
  .compact:has(> .titlebar) .resize { top: var(--titlebar-height); }
  nav, .lens-row {
    display: grid;
    gap: 5px;
  }
  .lens-row {
    grid-template-columns: repeat(3, minmax(0, 1fr));
    scroll-margin-block: 4px;
  }
  .lens-row.pair { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .lens {
    position: relative;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 6px;
    min-width: 0;
    height: 65px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-card);
    background: var(--bg-subtle);
    color: var(--ink-secondary);
    font-size: 11.5px;
    font-weight: 500;
    line-height: 1.3;
    letter-spacing: -0.005em;
    cursor: pointer;
    transition: background-color 90ms, border-color 90ms;
  }
  .lens.wide {
    grid-column: 1 / -1;
    flex-direction: row;
    justify-content: start;
    height: 35px;
    padding-inline: 10px;
    gap: 10px;
    font-size: 13px;
    font-weight: 400;
  }
  .lens-count {
    margin-left: auto;
    font-size: 11px;
    font-weight: 400;
    letter-spacing: 0;
  }
  aside:not(.compact) .lens:not(:hover, [aria-current]) :is(:global(svg), .lens-count) { color: var(--ink-muted); }
  .lens:hover {
    background: var(--bg-hover);
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }
  .lens[aria-current] {
    background: var(--accent-soft);
    border-color: var(--lens-active-border);
    color: var(--accent-hover-ink);
    font-weight: 550;
  }
  .lens[aria-current]:hover { background: var(--accent-soft-hover); }
  .arrival {
    position: absolute;
    inset: 6px 6px auto auto;
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: var(--accent);
  }
  .wide .arrival { position: static; margin-left: auto; }
  @media (pointer: coarse), (width < 48rem) {
    .lens.wide { height: 44px; }
  }
  @media (forced-colors: active) {
    .lens[aria-current] { border: 2px solid Highlight; }
    .arrival { border: 3px solid ButtonText; }
  }
  .section-title {
    padding-inline: 8px;
    margin-bottom: 4px;
    font-size: 11px;
    font-weight: 500;
    letter-spacing: 0.01em;
    color: var(--ink-muted);
  }
  .nav-row {
    position: relative;
    color: var(--ink-secondary);
    border-radius: var(--radius-control);
    font-size: 13px;
    transition: background-color 90ms, color 90ms;
  }
  .nav-row:hover { background: var(--bg-hover); color: var(--ink-primary); }
  .nav-row.active, .nav-row.drop {
    background: var(--bg-selected);
    color: var(--ink-primary);
    font-weight: 500;
  }
  .nav-row.thread-parent { font-weight: 500; transition: none; }
  .nav-row.thread-parent .row-symbol { transition-property: transform; }
  .nav-row[data-row-tint]:not(.multi-selected, .drop, .menu-target) {
    background: var(--r-bg);
    color: var(--ink-primary);
  }
  .nav-row[data-row-tint]:not(.multi-selected, .drop, .menu-target):hover {
    background: var(--r-bg-hover);
    color: var(--ink-primary);
  }
  .nav-row[data-row-tint].active:not(.multi-selected, .drop, .menu-target) {
    background: var(--r-bg-active);
    color: var(--ink-primary);
    font-weight: 500;
  }
  .nav-row.menu-target:not(.multi-selected, .drop) {
    background: var(--accent-soft);
    box-shadow: inset 0 0 0 1px var(--accent-border);
    color: var(--ink-primary);
  }
  .nav-row.multi-selected {
    background: var(--accent-soft);
    color: var(--ink-primary);
    font-weight: 500;
    box-shadow: inset 0 0 0 1px var(--accent-border);
  }
  .nav-row.multi-selected:hover {
    background: var(--accent-soft-hover);
  }
  .row-symbol {
    width: 16px;
    height: 16px;
    flex: none;
    display: inline-grid;
    place-items: center;
    color: var(--ink-muted);
    transition: color 90ms, transform 140ms ease;
  }
  .nav-row:hover .row-symbol,
  .nav-row.active .row-symbol {
    color: var(--ink-primary);
  }
  .nav-row[data-row-tint]:not(.multi-selected) .row-symbol {
    color: var(--r-ink);
  }
  .nav-row.multi-selected .row-symbol {
    color: var(--accent);
  }
  .nav-row.just-updated .row-symbol {
    color: var(--accent);
    transform: scale(1.12);
  }
  .category-block {
    position: relative;
  }
  .category-btn {
    width: 100%;
    height: 26px;
    padding: 0 6px;
    border-radius: var(--radius-control);
    display: flex;
    align-items: center;
    gap: 5px;
    font-size: 11px;
    font-weight: 500;
    letter-spacing: 0.01em;
    color: var(--ink-muted);
    cursor: pointer;
    text-align: left;
    transition: background-color 90ms, color 90ms;
  }
  .category-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }
  .category-btn.menu-target {
    background: var(--accent-soft);
    box-shadow: inset 0 0 0 1px var(--accent-border);
    color: var(--ink-primary);
  }
  .category-btn[data-row-tint]:not(.menu-target) {
    background: var(--r-bg);
    color: var(--ink-primary);
  }
  .category-btn[data-row-tint]:not(.menu-target):hover {
    background: var(--r-bg-hover);
    color: var(--ink-primary);
  }
  .threaded {
    --disclosure-width: 24px;
  }
  .threaded .destination {
    padding-left: var(--disclosure-width);
    gap: 6px;
  }
  .threaded .category-btn {
    padding-left: 0;
    gap: 0;
  }
  .threaded .cat-symbol {
    width: 16px;
    margin-right: 6px;
  }
  .thread-toggle {
    position: absolute;
    inset: 0 auto 0 0;
    cursor: pointer;
    border-radius: var(--radius-control);
  }
  .cat-chev, .thread-toggle {
    width: 12px;
    height: 12px;
    flex: none;
    display: inline-grid;
    place-items: center;
    color: var(--ink-muted);
  }
  .threaded .cat-chev, .thread-toggle {
    width: var(--disclosure-width);
    height: 100%;
  }
  .thread-toggle:is(:hover, :focus-visible),
  .category-btn:is(:hover, :focus-visible) .cat-chev {
    color: var(--ink-primary);
  }
  .thread-toggle[aria-expanded="true"] :global(svg),
  .category-btn[aria-expanded="true"] .cat-chev :global(svg) {
    transform: rotate(90deg);
  }
  @media (prefers-reduced-motion: no-preference) {
    /* Keep the transform at rest so starting and finishing motion need no extra layout. */
    .thread-list { transform: translateY(0); }
    .thread-toggle :global(svg), .cat-chev :global(svg) {
      transform: rotate(0deg);
      transition: transform 120ms ease-out;
    }
  }
  @media (pointer: coarse), (width < 48rem) {
    .threaded { --disclosure-width: 40px; }
    .threaded .destination, .threaded .category-btn, .thread-list button { height: 40px; }
    .threaded .row-menu, .threaded .cat-menu-btn { top: 8px; }
  }
  .cat-symbol {
    width: 14px;
    height: 14px;
    flex: none;
    display: inline-grid;
    place-items: center;
    color: var(--ink-muted);
    transition: color 90ms, transform 140ms ease;
  }
  .category-btn:hover .cat-symbol {
    color: var(--ink-primary);
  }
  .category-btn[data-row-tint] .cat-symbol {
    color: var(--r-ink);
  }
  .category-btn.just-updated .cat-symbol {
    color: var(--accent);
    transform: scale(1.14);
  }
  .cat-menu-btn {
    position: absolute;
    right: 2px;
    top: 2px;
    width: 22px;
    height: 22px;
    border-radius: 5px;
    display: inline-grid;
    place-items: center;
    color: var(--ink-secondary);
    cursor: pointer;
    opacity: 0;
    pointer-events: none;
    transition: opacity 80ms, background-color 80ms, color 80ms;
  }
  .cat-menu-btn:hover {
    background: var(--bg-canvas);
    color: var(--ink-primary);
  }
  aside:not(.dragging) :is(.category-btn:hover, .category-btn:focus-visible, .category-btn.menu-target) + .cat-menu-btn,
  aside:not(.dragging) .cat-menu-btn:is(:hover, :focus-visible) {
    opacity: 1;
    pointer-events: auto;
  }
  aside:not(.dragging) .category-block:has(> .cat-menu-btn:is(:hover, :focus-visible)) > .category-btn,
  aside:not(.dragging, .compact) .category-btn:is(:hover, :focus-visible, .menu-target) {
    padding-right: 26px;
    color: var(--ink-primary);
  }
  aside:not(.dragging) .category-block:has(> .cat-menu-btn:is(:hover, :focus-visible)) > .category-btn:not([data-row-tint]):not(.menu-target) {
    background: var(--bg-hover);
  }
  aside:not(.dragging) .category-block:has(> .cat-menu-btn:is(:hover, :focus-visible)) > .category-btn[data-row-tint]:not(.menu-target) {
    background: var(--r-bg-hover);
  }
  .category-btn:focus-visible, .cat-menu-btn:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -1px;
  }
  @media (forced-colors: active) {
    .nav-row.multi-selected { outline: 2px solid Highlight; outline-offset: -1px; }
  }
  .merge-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 6px;
    margin: 2px 2px 6px;
    padding: 3px 4px 3px 8px;
    border-radius: var(--radius-control);
    background: var(--bg-subtle);
    border: 1px solid var(--border-subtle);
  }
  .merge-count {
    font-size: 11.5px;
    font-weight: 500;
    font-variant-numeric: tabular-nums;
    color: var(--ink-secondary);
    white-space: nowrap;
  }
  .merge-bar-actions {
    display: flex;
    align-items: center;
    gap: 2px;
  }
  .merge-trigger {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 22px;
    padding-inline: 7px;
    border-radius: 4px;
    font-size: 11.5px;
    font-weight: 500;
    color: var(--action-primary-ink);
    background: var(--action-primary-bg);
    cursor: pointer;
    transition: background-color 90ms;
  }
  .merge-trigger:hover { background: var(--action-primary-hover); }
  .merge-clear {
    display: inline-grid;
    place-items: center;
    width: 22px;
    height: 22px;
    border-radius: 4px;
    color: var(--ink-muted);
    cursor: pointer;
    transition: background-color 90ms, color 90ms;
  }
  .merge-clear:hover { background: var(--bg-hover); color: var(--ink-primary); }
  .merge-trigger:focus-visible, .merge-clear:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 1px;
  }
  .thread-list:empty { display: none; }
  .thread-list {
    margin-left: calc(var(--disclosure-width) + 8px);
    padding-left: 5px;
  }
  .thread-list.related { border-color: var(--accent); }
  .thread-list.related button { color: var(--ink-primary); background: var(--accent-soft); }
  .thread-add { display: none; }
  .nav-row.drop, .file-target:hover, [data-sidebar-thread]:global([data-workspace-drop-active]), button:global([data-shelf-destination]) {
    background: var(--accent-soft);
    color: var(--ink-primary);
    outline: 1px solid var(--accent);
    outline-offset: -1px;
  }
  :global([data-workspace-drop-active]) .thread-add { display: inline-flex; color: var(--accent); margin-left: auto; }
  :global([data-workspace-drop-active]) .thread-add + span { display: none; }
  [data-insert] { position: relative; }
  [data-insert]::after {
    content: '';
    position: absolute;
    inset-inline: 4px;
    height: 2px;
    border-radius: 1px;
    background: var(--accent);
    pointer-events: none;
  }
  [data-insert="before"]::after { top: -1px; }
  [data-insert="after"]::after { bottom: -1px; }
  .destination[draggable="true"] :global(svg) { cursor: grab; }
  .destination, .more-channels {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    height: 30px;
    padding-inline: 8px;
    cursor: pointer;
    border-radius: inherit;
  }
  .nav-count {
    margin-left: auto;
    display: inline-flex;
    gap: 7px;
    color: var(--ink-secondary);
    font-size: 11px;
    font-weight: 400;
  }
  .more-channels {
    padding-inline: 9px;
    gap: 13px;
    color: var(--ink-muted);
    font-size: 12px;
    border-radius: var(--radius-control);
  }
  .more-channels:hover { color: var(--ink-primary); background: var(--bg-hover); }
  .row-menu, .lens-settings button {
    display: inline-grid;
    place-items: center;
    min-width: 24px;
    height: 24px;
    color: var(--ink-secondary);
    cursor: pointer;
    border-radius: var(--radius-control);
  }
  .row-menu {
    position: absolute;
    right: 3px;
    top: 3px;
    opacity: 0;
    pointer-events: none;
  }
  aside:not(.dragging) .nav-row:is(:hover, :focus-within, .menu-target) .row-menu { opacity: 1; pointer-events: auto; }
  aside:not(.dragging, .compact) .nav-row:is(:hover, :focus-within, .menu-target) .destination { padding-right: 28px; }
  aside:not(.dragging) .nav-row:is(:hover, :focus-within, .menu-target) .nav-count { display: none; }
  .row-menu:hover { background: var(--bg-canvas); color: var(--ink-primary); }
  @media (hover: none), (width < 48rem) {
    .row-menu, .cat-menu-btn { opacity: 1; pointer-events: auto; }
    aside.mobile .row-menu { height: 44px; min-width: 44px; inset: 0 0 auto auto; }
    aside.mobile .channel-actions button, aside.mobile .configure {
      display: grid;
      place-items: center;
      width: 44px;
      height: 44px;
    }
    aside.mobile .sidebar-footer button, aside.mobile .find { height: 44px; }
    aside.mobile .destination, aside.mobile .more-channels { height: 44px; }
    aside.mobile:not(.compact) .nav-row .destination { padding-right: 44px; }
    aside:not(.mobile) .destination { padding-right: 28px; }
    .category-btn { padding-right: 26px; }
  }
  .lens-settings {
    position: fixed;
    inset: 8px auto auto 8px;
    margin: 0;
    max-height: calc(100dvh - 16px);
    width: min(224px, 100vw - 16px);
    border-radius: var(--radius-card);
    color: var(--ink-primary);
    background: var(--bg-elevated);
    border: 1px solid var(--border-subtle);
    box-shadow: var(--shadow-popover);
    font-size: 13px;
  }
  .lens-settings::backdrop { background: transparent; }
  .rail-editor {
    width: min(320px, 100vw - 24px);
    margin: auto;
    padding: 16px;
    border-radius: var(--radius-overlay);
    background: var(--bg-elevated);
    border: 1px solid var(--border-subtle);
    box-shadow: var(--shadow-popover);
    color: var(--ink-primary);
  }
  .rail-editor::backdrop { background: var(--bg-overlay); }
  .rail-editor form { margin: 0; padding: 0; border: 0; background: none; }
  .lens-settings input { accent-color: var(--accent); }
  .lens-settings .compact-toggle {
    display: flex;
    align-items: center;
    gap: 8px;
    width: 100%;
    height: 32px;
    padding-inline: 6px;
  }
  .lens-settings button:hover:enabled { background: var(--bg-hover); color: var(--ink-primary); }
  .lens-settings button:disabled { cursor: default; opacity: 0.45; }
  .lens-settings button:focus-visible, .nav-row button:focus-visible, .more-channels:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -1px;
  }

  .rail-tools, .rail-group {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 5px;
  }
  .rail-tools {
    flex: none;
    padding: max(4px, (var(--titlebar-height) - 32px) / 2) 0 1px 1px;
  }
  .rail-footer {
    padding-block: 6px;
    border-top: 1px solid var(--border-hairline);
  }
  .rail-list {
    flex: 1;
    min-height: 0;
    padding: 4px 0 4px 1px;
    overflow: hidden auto;
    overscroll-behavior: contain;
    scrollbar-width: none;
  }
  .rail-list::-webkit-scrollbar { display: none; }
  .rail-list .lens-row { grid-template-columns: 32px; justify-content: center; }
  .rail-tools button, .rail-list :is(.lens, .destination, .category-btn, .more-channels, [data-sidebar-thread]) {
    display: grid;
    place-items: center;
    place-content: center;
    width: 32px;
    height: 32px;
    margin-inline: auto;
    padding: 0;
    border-radius: var(--radius-control);
    cursor: pointer;
  }
  .rail-tools button, .rail-list .lens {
    position: relative;
    color: var(--ink-secondary);
    border: 0;
    background: transparent;
    transition: background-color 90ms;
  }
  .rail-tools button :global(svg), .rail-list .destination > :global(svg) { color: inherit; }
  .rail-tools button:hover, .rail-list .lens:hover { color: var(--ink-primary); background: var(--bg-hover); }
  .rail-list .lens[aria-current] { color: var(--accent); background: var(--accent-soft); }
  .rail-list .indicator { inset: 5px 5px auto auto; width: 4px; height: 4px; }
  .rail-divider, .rail-list > section::before, .rail-scratch::before, .rail-list .category-block::before {
    content: '';
    display: block;
    margin: 9px auto;
    width: 20px;
    height: 1px;
    background: var(--border-subtle);
  }
  .rail-list .category-block { margin-top: 0; }
  .rail-list .category-btn { position: relative; }
  .rail-list .cat-symbol { width: 16px; height: 16px; }
  .rail-list .cat-chev { position: absolute; right: 0; bottom: 0; width: 10px; height: 10px; }
  .rail-list .category-btn + .rail-group { margin-top: 5px; }
  .rail-list .nav-row { width: 32px; margin-inline: auto; scroll-margin-block: 4px; }
  .rail-list .nav-row:is(.active, .thread-parent)::before {
    content: '';
    position: absolute;
    inset: 8px auto 8px -5px;
    width: 2px;
    border-radius: 0 2px 2px 0;
    background: var(--r-ink, var(--accent));
  }
  .rail-list .nav-row.thread-parent::before {
    inset: 14px auto 14px -4px;
    width: 4px;
    border-radius: 50%;
  }
  .rail-list .thread-list {
    position: relative;
    margin: 0;
    padding: 0;
    color: var(--ink-muted);
  }
  .rail-list .thread-list::before {
    content: '';
    position: absolute;
    inset: 0 auto 0 -3px;
    border-left: 1px solid var(--border-subtle);
  }
  .rail-list [data-sidebar-thread][aria-current] { background: var(--accent-soft); color: var(--accent); }
</style>
