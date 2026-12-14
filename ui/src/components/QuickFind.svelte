<script lang="ts">
  import { autofocus, focusPanel } from '../lib/focus';
  import { onMount, tick, untrack } from 'svelte';
  import type { Attachment, Channel, GridDensity, Item, SavedViewState, SearchSort, StatusResponse } from '../lib/types';
  import type { QuickFindState, WorkspaceState } from '../lib/navHistory';
  import {
    clearRecentSearches, recallItems, recentSearches, rememberOpened, rememberSearch, selectedResult, withoutChannelScope,
    type FindSelection, type RecallHit as Hit
  } from '../lib/exploreMemory';
  import { resolveDateFilterParams } from '../lib/dateFilter';
  import { channelIndex } from '../lib/channels';
  import { fetchChannelItems, fetchGlobalItems, fetchItem, searchItems, sendToClipboard } from '../lib/api';
  import { copyAttachments, copyTextWithFallback, revealAttachment } from '../lib/assetActions';
  import { detectDefaultDevice, formatBytes, formatRelativeDate } from '../lib/format';
  import { isMacPlatform } from '../lib/hotkeys';
  import { itemTitle, matchingAttachments, rememberUse, searchTerms, splitByDevice } from '../lib/quickFind';
  import {
    beginNativePointerDrag, fileManagerRevealLabel, isTauri, openExternalUrl,
    openFloatWindow, prewarmDragAttachments, saveAttachmentToDownloads, setBrowserAttachmentDragData
  } from '../lib/native';
  import { itemDragFiles, shelfEntry, type ShelfStore, type ShelfTarget } from '../lib/shelf';
  import { savedRegionFile } from '../lib/pieces';
  import ShareDialog from './ShareDialog.svelte';
  import AroundTimeDrawer from './AroundTimeDrawer.svelte';
  import AssetPreview from './AssetPreview.svelte';
  import AssetThumbnail from './AssetThumbnail.svelte';
  import Icon, { type IconName } from './Icon.svelte';

  let {
    floating = false, scopeChannelSlug = null, initialQuery = '', initialState, workspace, channels, recentItems = [],
    recentRevision = 0, deviceName = detectDefaultDevice(), libraryId, shelf, status, onClose, onSelectChannel, onSelectItem, onPinView
  }: {
    floating?: boolean;
    scopeChannelSlug?: string | null;
    initialQuery?: string;
    initialState?: QuickFindState;
    workspace?: WorkspaceState & { query: string; title: string };
    channels: Channel[];
    recentItems?: Item[];
    recentRevision?: number;
    deviceName?: string;
    libraryId: string | null;
    shelf: ShelfStore;
    status?: StatusResponse | null;
    onClose: () => void;
    onSelectChannel: (slug: string) => void | Promise<void>;
    onSelectItem: (item: Item) => void | Promise<void>;
    onPinView?: (name: string, query: string, state: SavedViewState) => Promise<void>;
  } = $props();

  type Action = { label: string; icon: IconName; shortcut?: string; run: () => void | Promise<void> };

  const native = isTauri();
  const mod = isMacPlatform ? '⌘' : 'Ctrl+';
  let remote = $state.raw<Item[] | null>(null);
  const chips = ['type:image', 'type:audio', 'type:video', 'type:link', 'type:file', 'type:tab_dump', 'date:today', 'after:7d', 'pinned:true'];
  let query = $state(untrack(() => initialQuery));
  let scopeCleared = $state(false);
  const scope = $derived(scopeCleared ? null : scopeChannelSlug);
  const scopeId = $derived(scope && (channels.find((c) => c.slug === scope)?.id ?? scope));
  const currentChannels = $derived(channelIndex(channels));
  let previousChannels = untrack(() => channels);
  let recents = $state.raw<Item[] | null>(null);
  let recall = $state.raw<{ used: Hit[]; opened: Hit[] }>({ used: [], opened: [] });
  let searches = $state.raw<string[]>([]);
  let memoryRevision = $state(0);
  let results = $state.raw<Item[]>([]);
  let loading = $state(false);
  let recentError = $state(false);
  let searchError = $state(false);
  let grid = $state(untrack(() => initialState?.grid ?? false));
  let filters = $state(false);
  let pinning = $state(false);
  let pinName = $state('');
  let pinMode = $state<'stream' | 'grid'>('stream');
  let pinSort = $state<SearchSort>('newest');
  let pinDensity = $state<GridDensity>('standard');
  let includeFilters = $state(false);
  let menu = $state(false);
  let sharing = $state.raw<ShelfTarget[] | null>(null);
  let aroundAnchor = $state.raw<Item | null>(null);
  let actionIndex = $state(0);
  let busy = $state(false);
  let notice = $state('');
  let selected = $state.raw<FindSelection | null>(
    untrack(() => initialState?.highlightedId ? { id: initialState.highlightedId, attachmentId: initialState.attachmentId } : null)
  );
  let overrides = $state<Record<string, string>>({});
  let dialog: HTMLDivElement;
  let input: HTMLInputElement;
  let list: HTMLDivElement;
  let noticeTimer: ReturnType<typeof setTimeout> | undefined;
  let disposed = false;
  let dragging = false;
  let firstSearch = true;
  let immediate = false;

  const term = $derived(query.trim());
  const unscoped = $derived(withoutChannelScope(term));
  const search = $derived(scope && term && unscoped === null ? `in:#${scope} ${term}` : term);
  const pinQuery = $derived(search || workspace?.query);
  const workspaceFilters = $derived([
    workspace && workspace.typeFilter !== 'all' ? workspace.typeFilter : '',
    resolveDateFilterParams(workspace?.dateFilter ?? null)?.label
  ].filter(Boolean).join(' · '));
  const highlight = $derived.by(() => {
    const terms = searchTerms(term).filter((word) => word.length >= 2).map((word) => word.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'));
    return terms.length ? new RegExp(`(${terms.join('|')})`, 'gi') : null;
  });

  $effect(() => {
    const changes = channelIndex(channels, previousChannels);
    previousChannels = channels;
    if (changes.renamed.size) query = changes.query(untrack(() => query));
  });

  $effect(() => {
    void scopeId;
    void libraryId;
    recents = remote = null;
    recall = { used: [], opened: [] };
  });

  $effect(() => {
    const slug = scopeId;
    void libraryId;
    void recentRevision;
    const controller = new AbortController();
    const signal = controller.signal;
    recentError = false;
    const request = slug ? fetchChannelItems(slug, { limit: 40, signal }) : fetchGlobalItems('everything', undefined, 40, { signal });
    const other = slug ? null : fetchGlobalItems('recent', undefined, 4, { signal }).catch(() => null);
    void Promise.all([request, other]).then(([items, arrivals]) => {
      if (signal.aborted) return;
      recents = items;
      remote = arrivals;
    }).catch(() => {
      if (!signal.aborted) recentError = true;
    });
    return () => controller.abort();
  });

  $effect(() => {
    if (term) return;
    void memoryRevision;
    searches = recentSearches(libraryId, scope);
    const controller = new AbortController();
    const { signal } = controller;
    const cached = recents ?? recentItems;
    void recallItems(libraryId, cached, (id) => fetchItem(id, signal)).then((history) => {
      if (!signal.aborted) recall = history;
    });
    return () => controller.abort();
  });

  $effect(() => {
    void search;
    results = [];
    if (!firstSearch) selected = null;
    firstSearch = false;
    overrides = {};
    menu = false;
    if (list) list.scrollTop = 0;
  });

  $effect(() => {
    const q = search;
    void recentRevision;
    searchError = false;
    loading = Boolean(q);
    const delay = immediate ? 0 : 90;
    immediate = false;
    if (!q) return;
    const controller = new AbortController();
    const { signal } = controller;
    const timer = setTimeout(async () => {
      try {
        const hits = await searchItems(q, 40, signal);
        if (!signal.aborted) results = hits;
      } catch {
        if (!signal.aborted) searchError = true;
      } finally {
        if (!signal.aborted) loading = false;
      }
    }, delay);
    return () => { clearTimeout(timer); controller.abort(); };
  });

  const channelHits = $derived.by(() => {
    if (!term || term.includes(':') || scope) return [];
    const value = term.toLowerCase().replace(/^#/, '');
    return channels.filter((c) => c.slug.includes(value) || c.name.toLowerCase().includes(value)).slice(0, 4);
  });

  const groups = $derived.by(() => {
    const cached = recentItems.filter((item) => !item._queued && (!scope || item.channel_slug === scope));
    const local = recents ?? cached;
    const groups: { label: string; strip: boolean; hits: Hit[]; start: number }[] = [];
    let offset = channelHits.length;
    function add(label: string, items: Item[], strip?: Hit[]) {
      const hits = strip ?? items.flatMap((item) => {
        const files = matchingAttachments(item, term);
        const shown = grid && files.length ? files : [files[0]];
        return shown.map((attachment) => ({ key: `${item.id}:${attachment?.id ?? ''}`, item, attachment }));
      });
      if (hits.length) groups.push({
        label, strip: Boolean(strip), start: offset,
        hits: hits.map((hit) => ({ ...hit, item: currentChannels.item(hit.item) }))
      });
      offset += hits.length;
    }
    if (term) {
      const q = term.toLowerCase();
      const instant = q.includes(':') ? [] : [...local, ...cached].filter((it) =>
        it.body?.toLowerCase().includes(q) || itemTitle(it).toLowerCase().includes(q) ||
        it.attachments?.some((a) => a.filename.toLowerCase().includes(q)) ||
        it.links?.some((l) => l.title?.toLowerCase().includes(q) || l.domain?.includes(q)) ||
        it.tags?.some((t) => t.name.toLowerCase().includes(q.replace(/^#/, '')))
      ).slice(0, 12);
      const unique = new Map<string, Item>();
      for (const it of [...results, ...instant]) if (!unique.has(it.id)) unique.set(it.id, it);
      add('Matches', [...unique.values()]);
    } else {
      const scoped = (rows: Hit[]) => scope ? rows.filter((hit) => hit.item.channel_slug === scope) : rows;
      const used = scoped(recall.used), opened = scoped(recall.opened);
      const shown = new Set([...used, ...opened].map((hit) => hit.item.id));
      add('Recently copied or dragged', [], used);
      add('Recently opened', [], opened);
      const other = scope ? [] : remote ?? splitByDevice(local, deviceName).other;
      add('From other devices', other.filter((item) => !shown.has(item.id)));
      for (const item of other) shown.add(item.id);
      add(scope ? `Recent in #${scope}` : 'Recent items', local.filter((item) => !shown.has(item.id)));
    }
    return groups;
  });

  const hits = $derived(groups.flatMap((group) => group.hits));
  const keys = $derived([...channelHits.map((c) => `channel:${c.id}`), ...hits.map((hit) => hit.key)]);
  const index = $derived(selectedResult(keys, hits, selected));
  const active = $derived(hits[index - channelHits.length] as Hit | undefined);
  function fileFor(hit: Hit) {
    const restored = active?.key === hit.key && selected?.id === hit.item.id ? selected.attachmentId : undefined;
    const id = overrides[hit.key] ?? restored;
    return id ? hit.item.attachments?.find((file) => file.id === id) ?? hit.attachment : hit.attachment;
  }
  const target = $derived(active && fileFor(active));
  const exportFile = $derived(target ?? (active && savedRegionFile(active.item)));
  const currentChannel = $derived(channelHits[index]);
  const waiting = $derived(term ? loading : recents === null && !recentError);
  const canWiden = $derived(Boolean(term && (scope || unscoped !== null) && !loading && !searchError && !keys.length));

  export function snapshot(): QuickFindState {
    const id = currentChannel ? `channel:${currentChannel.id}` : active?.item.id;
    const pending = waiting && selected?.id !== id ? selected : null;
    return {
      open: true, query, scope, grid,
      highlightedId: pending?.id ?? id ?? null,
      attachmentId: pending ? pending.attachmentId : target?.id
    };
  }

  function searchEverywhere() {
    immediate = true;
    scopeCleared = true;
    query = unscoped ?? term;
    input.focus();
  }

  function togglePin() {
    filters = false;
    pinning = !pinning;
    if (!pinning) return input.focus();
    pinName = term.slice(0, 28) || workspace?.title || '';
    pinMode = search ? (grid ? 'grid' : 'stream') : workspace?.viewMode ?? 'stream';
    pinSort = search ? 'relevance' : workspace?.sort ?? 'newest';
    pinDensity = workspace?.gridDensity ?? 'standard';
    includeFilters = !search;
  }

  async function submitView(event: SubmitEvent) {
    event.preventDefault();
    if (busy || !pinQuery || !onPinView) return;
    const name = pinName.trim() || pinQuery.slice(0, 32);
    const executed = search;
    busy = true;
    try {
      await onPinView(name, pinQuery, {
        view_mode: pinMode, sort: pinSort, grid_density: pinDensity,
        type_filter: includeFilters ? workspace?.typeFilter : 'all',
        date_filter: includeFilters ? workspace?.dateFilter : null
      });
      rememberSearch(libraryId, executed);
      if (disposed) return;
      pinning = false;
      notify(`Saved view "${name}"`);
      input.focus();
    } catch {
      notify('Could not save the view. Try again.');
    } finally {
      busy = false;
    }
  }

  function notify(message: string) {
    if (disposed) return;
    notice = message;
    clearTimeout(noticeTimer);
    noticeTimer = setTimeout(() => notice = '', 3000);
  }

  async function perform(run: Action['run']) {
    if (busy) return;
    busy = true;
    menu = false;
    input.focus();
    try {
      await run();
    } catch (err) {
      notify(err instanceof Error ? err.message : String(err));
    } finally {
      busy = false;
    }
  }

  function remember(hit: Hit, file?: Attachment) {
    rememberOpened(libraryId, hit.item.id, file?.id);
    rememberSearch(libraryId, search);
    memoryRevision++;
  }

  async function jump(hit?: Hit, channel?: Channel) {
    if (dragging) return;
    rememberSearch(libraryId, search);
    if (hit) {
      selected = { key: hit.key, id: hit.item.id, attachmentId: fileFor(hit)?.id };
      rememberOpened(libraryId, hit.item.id, selected.attachmentId);
      await onSelectItem(hit.item);
    } else if (channel) {
      selected = { id: `channel:${channel.id}` };
      await onSelectChannel(channel.slug);
    }
  }

  async function copied(hit: Hit, text?: string, file?: Attachment) {
    const message = file ? await copyAttachments([file])
      : text && await copyTextWithFallback(text) ? 'Copied to clipboard' : '';
    if (!message) throw new Error('Copy failed');
    rememberUse(libraryId, hit.item.id, file && hit.item.attachments?.some((att) => att.id === file.id) ? file.id : undefined);
    rememberSearch(libraryId, search);
    memoryRevision++;
    if (disposed) return;
    if (floating) onClose();
    else notify(message);
  }

  async function save(file: Attachment) {
    if (file.source_offline) throw new Error('Linked source is offline');
    const path = await saveAttachmentToDownloads(file);
    rememberSearch(libraryId, search);
    notify(`${path ? 'Saved' : 'Downloading'} ${file.filename}`);
  }

  async function addToShelf(hit: Hit, file?: Attachment) {
    await shelf.add([shelfEntry(hit.item, file)]);
    rememberSearch(libraryId, search);
    if (!disposed) {
      notify('Added to shelf');
      input.focus();
    }
  }

  const actions = $derived.by(() => {
    const hit = active;
    const options: Action[] = [];
    if (!hit) return options;
    const { item } = hit;
    const selectedFile = target;
    const file = exportFile;
    const link = item.links?.[0];
    const url = link?.canonical_url || link?.url;
    const text = item.body?.trim() || link?.article_text || link?.description;
    if (file && !file.source_offline) {
      options.push({
        label: file.kind === 'image' ? 'Copy Image' : native ? 'Copy File' : 'Copy File Link',
        icon: 'copy', run: () => copied(hit, undefined, file)
      });
    }
    if (!file && url) options.push({ label: 'Copy Link', icon: 'link', run: () => copied(hit, url) });
    if (!file && text && text !== url) options.push({ label: 'Copy Text', icon: 'file-text', run: () => copied(hit, text) });
    if (options.length) options[0].shortcut = `${mod}C`;
    if (file && !file.source_offline) {
      options.push({ label: 'Save to Downloads', icon: 'download', shortcut: `${mod}D`, run: () => save(file) });
      if (native && file.kind === 'image') {
        options.push({ label: 'Float Reference', icon: 'pip', run: async () => {
          await openFloatWindow([file]);
          remember(hit, file);
        } });
      }
      if (native && selectedFile) options.push({ label: fileManagerRevealLabel(), icon: 'folder-open', run: async () => {
        await revealAttachment(file);
        remember(hit, file);
      } });
    }
    if (url) options.push({ label: 'Open Link in Browser', icon: 'external-link', run: async () => {
      if (await openExternalUrl(url)) remember(hit);
    } });
    options.push({ label: 'Add to Shelf', icon: 'layers', run: () => addToShelf(hit, selectedFile) });
    if (!item._queued && (selectedFile || (!file && (item.body || url)))) {
      options.push({ label: "Send to other devices' clipboard", icon: 'monitor', run: async () => {
        await sendToClipboard(item.id, selectedFile?.id);
        remember(hit, selectedFile);
        notify('Sent to your devices');
      } });
    }
    options.push({ label: 'Saved around this time', icon: 'clock', run: () => { aroundAnchor = item; } });
    options.push({ label: floating ? 'Open in Main Window' : 'Jump to Item', icon: 'app-window', shortcut: 'Enter', run: () => jump(hit) });
    options.push({ label: selectedFile ? 'Share 24h Link to File' : 'Share 24h Link to Item', icon: 'share', run: () => {
      sharing = [{ item_id: item.id, attachment_id: selectedFile?.id }];
    } });
    return options;
  });
  const primaryCopy = $derived(actions.find((action) => action.shortcut === `${mod}C`));
  const actionTarget = $derived([active?.item.id, exportFile?.id, ...actions.map(action => action.label)].join(':'));
  let openedFor = '';
  $effect(() => {
    if (menu && openedFor !== actionTarget) menu = false;
  });

  function showResult(next: number) {
    list.querySelector<HTMLElement>(`[data-qf-idx="${next}"]`)?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
  }

  $effect(() => {
    const next = index;
    if (selected && (selected.id === active?.item.id || selected.id === keys[next])) showResult(next);
  });

  function pick(index: number, scroll = false) {
    if (!keys.length || menu) return;
    const next = (index + keys.length) % keys.length;
    const hit = hits[next - channelHits.length];
    selected = { key: keys[next], id: hit?.item.id ?? keys[next], attachmentId: hit && fileFor(hit)?.id };
    if (scroll) showResult(next);
  }

  function stepVertical(direction: number) {
    const rows = Array.from(list.querySelectorAll<HTMLElement>('[data-qf-idx]'));
    const current = rows[index]?.getBoundingClientRect();
    if (!current || !grid) return pick(index + direction, true);
    let closest: number | undefined;
    let best = Infinity;
    for (let n = index + direction; n >= 0 && n < rows.length; n += direction) {
      const rect = rows[n].getBoundingClientRect();
      if (rect.top === current.top) continue;
      if (closest !== undefined && rect.top !== rows[closest].getBoundingClientRect().top) break;
      const distance = Math.abs(rect.left - current.left);
      if (distance < best) { closest = n; best = distance; }
    }
    pick(closest ?? (direction > 0 ? 0 : keys.length - 1), true);
  }

  function startDrag(e: PointerEvent, hit: Hit, file?: Attachment) {
    dragging = false;
    selected = { key: hit.key, id: hit.item.id, attachmentId: file?.id };
    if (native && !file?.source_offline) {
      beginNativePointerDrag(e, () => itemDragFiles(hit.item, file), {
        onDragStart: () => {
          dragging = true;
          rememberSearch(libraryId, search);
        },
        onError: notify
      });
    }
  }

  function browserDrag(e: DragEvent, item: Item, file?: Attachment) {
    if (native || item._queued) return;
    dragging = true;
    setBrowserAttachmentDragData(e, itemDragFiles(item, file));
    rememberSearch(libraryId, search);
    if (!file && e.dataTransfer) {
      if (item.body) e.dataTransfer.setData('text/plain', item.body);
      const url = item.links?.[0]?.url;
      if (url) e.dataTransfer.setData('text/uri-list', url);
    }
  }

  function selectAttachment(file: Attachment) {
    if (!active) return;
    if (grid) {
      const tile = hits.find((hit) => hit.item.id === active?.item.id && hit.attachment?.id === file.id);
      if (tile) {
        pick(keys.indexOf(tile.key), true);
        input.focus();
        return;
      }
    }
    overrides[active.key] = file.id;
    input.focus();
  }

  function toggleGrid() {
    const id = active?.item.id;
    const file = target;
    grid = !grid;
    overrides = {};
    const next = hits.find((hit) => hit.item.id === id && hit.attachment?.id === file?.id)
      ?? hits.find((hit) => hit.item.id === id);
    if (next && file) overrides[next.key] = file.id;
    selected = next ? { key: next.key, id: next.item.id } : null;
    input.focus();
    void tick().then(() => { if (!disposed) pick(index, true); });
  }

  function toggleActions() {
    if (!menu && active) {
      selected = { key: active.key, id: active.item.id, attachmentId: target?.id };
      openedFor = actionTarget;
    }
    menu = !menu && Boolean(active);
    actionIndex = 0;
    input.focus();
  }

  function moveAction(next: number) {
    actionIndex = (next + actions.length) % actions.length;
    dialog.querySelector<HTMLElement>(`[data-action="${actionIndex}"]`)?.scrollIntoView({ block: 'nearest' });
  }

  function keydown(e: KeyboardEvent) {
    if (sharing || aroundAnchor || e.isComposing || e.defaultPrevented) return;
    dragging = false;
    const command = e.metaKey || e.ctrlKey;
    const key = e.key.toLowerCase();
    const handled = () => { e.preventDefault(); e.stopPropagation(); };
    if (e.key === 'Escape') {
      handled();
      if (menu) toggleActions();
      else if (pinning) { pinning = false; input.focus(); }
      else if (filters) { filters = false; input.focus(); }
      else onClose();
      return;
    }
    if ((pinning && !menu) || e.target instanceof HTMLVideoElement) return;
    if (command && key === 'c' && ((e.target === input && input.selectionStart !== input.selectionEnd) || window.getSelection()?.toString())) return;
    if (command && key === 'j') { handled(); toggleActions(); return; }
    if (menu && active) {
      const editing = e.key === 'Backspace' || e.key === 'Delete'
        || (command ? ['a', 'v', 'x', 'y', 'z'].includes(key) : e.key.length === 1 && e.key !== ' ');
      if (e.target === input && editing) {
        toggleActions();
        return;
      }
      handled();
      if (e.key === 'ArrowDown' || (e.key === 'Tab' && !e.shiftKey)) moveAction(actionIndex + 1);
      else if (e.key === 'ArrowUp' || (e.key === 'Tab' && e.shiftKey)) moveAction(actionIndex - 1);
      else if (e.key === 'Home') moveAction(0);
      else if (e.key === 'End') moveAction(actions.length - 1);
      else if (e.key === 'Enter' || e.key === ' ') void perform(actions[actionIndex].run);
      else if (command && key === 'c' && primaryCopy) void perform(primaryCopy.run);
      else if (command && key === 'd' && exportFile) void perform(() => save(exportFile!));
      return;
    }
    if (command && key === 'c') {
      if (primaryCopy) { handled(); void perform(primaryCopy.run); }
    } else if (command && key === 'd' && exportFile) {
      handled();
      void perform(() => save(exportFile!));
    } else if (command && e.shiftKey && key === 'g') {
      handled();
      toggleGrid();
    } else if (e.key === 'Backspace' && !query && scope && e.target === input) {
      handled();
      scopeCleared = true;
    } else if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && !command && !e.altKey && !e.shiftKey) {
      handled();
      stepVertical(e.key === 'ArrowDown' ? 1 : -1);
    } else if ((e.key === 'ArrowLeft' || e.key === 'ArrowRight') && !command && !e.shiftKey) {
      const dir = e.key === 'ArrowRight' ? 1 : -1;
      const files = active?.item.attachments;
      if (e.altKey && target && files?.length) {
        handled();
        const idx = files.findIndex((file) => file.id === target?.id);
        selectAttachment(files[(idx + dir + files.length) % files.length]);
      } else if (!e.altKey && (e.target !== input || !query) && (grid || active?.key.startsWith('used:'))) {
        handled();
        pick(index + dir, true);
      }
    } else if (e.key === 'Enter' && (e.target === input || e.target === document.body)) {
      handled();
      if (canWiden) searchEverywhere();
      else void perform(() => jump(active, currentChannel));
    }
  }

  onMount(() => {
    autofocus(input, 'end');
    const refreshMemory = () => memoryRevision++;
    window.addEventListener('keydown', keydown, true);
    window.addEventListener('storage', refreshMemory);
    window.addEventListener('dragend', refreshMemory);
    return () => {
      disposed = true;
      clearTimeout(noticeTimer);
      window.removeEventListener('keydown', keydown, true);
      window.removeEventListener('storage', refreshMemory);
      window.removeEventListener('dragend', refreshMemory);
    };
  });
</script>

<div class="overlay" class:floating role="dialog" aria-label="Quick Find" aria-modal="true">
  {#if !floating}<button class="backdrop" aria-label="Dismiss Quick Find" onclick={onClose}></button>{/if}
  <div data-wzyrm-part="quick-find" bind:this={dialog} class="quick-find" tabindex="-1" use:focusPanel>
    <div class="searchbar" data-tauri-drag-region>
      <Icon name="search" size={17}/>
      {#if scope}
        <button class="scope" aria-label="Remove channel scope" onclick={() => { scopeCleared = true; input.focus(); }}>
          in:#{scope} <Icon name="x" size={12} />
        </button>
      {/if}
      <input
        bind:this={input} bind:value={query}
        role="combobox" aria-label="Quick Find" aria-expanded="true" aria-controls="qf-results"
        aria-activedescendant={menu ? `qf-action-${actionIndex}` : keys.length ? `qf-result-${index}` : undefined}
        autocomplete="off" spellcheck="false"
        placeholder={scope ? `Find in #${scope}` : 'Find notes, files, links or #tags'}
      />
      {#if query}
        <button class="tool" aria-label="Clear query" onclick={() => { query = ''; input.focus(); }}><Icon name="x" size={14} /></button>
      {/if}
      {#if onPinView && pinQuery}
        <button class="tool" title={search ? 'Pin view' : 'Pin current workspace'} aria-label="Pin view" aria-pressed={pinning}
          onclick={togglePin}>
          <Icon name="bookmark" />
        </button>
      {/if}
      <button class="tool" aria-label="Search filters" title="Search filters" aria-pressed={filters} onclick={() => {
        pinning = false;
        filters = !filters;
        input.focus();
      }}><Icon name="filter" /></button>
      <button class="tool" aria-label={grid ? 'List view' : 'Grid view'} title={grid ? 'List view' : 'Grid view'} onclick={toggleGrid}>
        <Icon name={grid ? 'list' : 'grid'} />
      </button>
      <button class="tool" aria-label="Close Quick Find" title="Close (Esc)" onclick={onClose}><kbd>Esc</kbd></button>
    </div>
    {#if filters}
      <div class="filters">
        {#each chips as chip}
          <button onclick={() => { query = `${term} ${chip} `.trimStart(); filters = false; input.focus(); }}>{chip}</button>
        {/each}
      </div>
    {/if}
    {#if pinning && onPinView && pinQuery}
      <form class="filters pin" onsubmit={submitView}>
        <input use:autofocus={'select'} bind:value={pinName} aria-label="View name" placeholder="View name" />
        <select aria-label="View layout" bind:value={pinMode}>
          <option value="stream">Stream</option>
          <option value="grid">Grid</option>
        </select>
        <select aria-label="Sort view" bind:value={pinSort}>
          <option value="newest">Newest</option>
          <option value="oldest">Oldest</option>
          <option value="relevance">Relevance</option>
        </select>
        {#if pinMode === 'grid'}
          <select aria-label="Grid density" bind:value={pinDensity}>
            <option value="compact">Compact</option>
            <option value="standard">Standard</option>
            <option value="large">Large</option>
          </select>
        {/if}
        {#if workspaceFilters}
          <label><input type="checkbox" bind:checked={includeFilters} /> {workspaceFilters}</label>
        {/if}
        <button type="submit" disabled={busy}>Pin View</button>
        <button type="button" onclick={() => { pinning = false; input.focus(); }}>Cancel</button>
      </form>
    {:else if !term && searches.length}
      <div class="history" role="group" aria-label="Recent searches">
        <span>Recent searches</span>
        <div class="queries">
          {#each searches as previous (previous)}
            <button title={previous} onclick={() => { query = previous; input.focus(); }}>{previous}</button>
          {/each}
        </div>
        <button class="clear" aria-label="Clear recent searches" onclick={() => {
          clearRecentSearches(libraryId);
          searches = [];
          input.focus();
        }}>Clear</button>
      </div>
    {/if}
    <div class="workspace">
      <div id="qf-results" bind:this={list} role="listbox" aria-label="Quick Find results" class="results" aria-busy={waiting}>
        {#if channelHits.length}
          <h3>Channels</h3>
          {#each channelHits as ch, n (ch.id)}
            <button role="option" id={`qf-result-${n}`} aria-selected={index === n} tabindex="-1" data-qf-idx={n}
              class="result channel" onpointermove={() => pick(n)} onclick={() => perform(() => jump(undefined, ch))}>
              <Icon name="hash" size={15} /> {ch.name}
            </button>
          {/each}
        {/if}
        {#each groups as group (group.label)}
          <h3>{group.label}</h3>
          <div class:tiles={grid && !group.strip} class:strip={group.strip}>
            {#each group.hits as hit, n (hit.key)}
              {@const item = hit.item}
              {@const file = fileFor(hit)}
              {@const title = itemTitle(item, file)}
              {@const i = group.start + n}
              {@const parts = highlight ? title.split(highlight) : [title]}
              <button
                id={`qf-result-${i}`} data-qf-idx={i} data-item-id={item.id} data-attachment-id={file?.id}
                role="option" aria-selected={i === index} aria-label={title} tabindex="-1"
                class="result" class:can-drag={!item._queued && !file?.source_offline}
                title={group.strip || grid ? title : undefined}
                draggable={!native && !item._queued && !file?.source_offline}
                onpointermove={() => pick(i)}
                onpointerenter={() => { if (native && file) prewarmDragAttachments([file], { eager: true }); }}
                onpointerdown={(e) => startDrag(e, hit, file)}
                ondragstart={(e) => browserDrag(e, item, file)}
                ondragend={() => dragging = false}
                onclick={() => perform(() => jump(hit))}
              >
                <span class="thumb"><AssetThumbnail {item} attachment={file} size={group.strip || grid ? 44 : 36} fill={grid || group.strip} /></span>
                {#if !group.strip}
                  <span class="result-text">
                    <span class="result-title">{#each parts as part, p}{#if p % 2}<mark class="qf-mark">{part}</mark>{:else}{part}{/if}{/each}</span>
                    <span class="details">
                      {#if item.channel_slug}<span>#{item.channel_slug}</span>{/if}
                      {#if group.label === 'From other devices'}<span>{item.source_device}</span>{/if}
                      <span>{formatRelativeDate(item.created_at)}</span>
                      {#if file}<span>{formatBytes(file.size_bytes)}</span>
                      {:else if item.metadata?.kind === 'tab_dump'}<span>Tab dump</span>
                      {:else if item.links?.[0]}<span>{item.links[0].domain}</span>{/if}
                    </span>
                  </span>
                  {#if !grid && file}
                    {#if (item.attachments?.length ?? 0) > 1}<span class="count">{item.attachments?.length} files</span>{/if}
                    <Icon name={file.source_offline ? 'wifi-off' : 'grip'} size={14} />
                  {/if}
                {/if}
              </button>
            {/each}
          </div>
        {/each}
        {#if searchError || (!term && recentError)}
          <p class="empty" role="status">Couldn’t reach the hub. Showing available items.</p>
        {:else if canWiden}
          <div class="empty">
            <p role="status">No matches in this channel.</p>
            <button class="widen" aria-label="Search everywhere" onclick={searchEverywhere}>
              <Icon name="search" size={14} /> Search everywhere <kbd>Enter</kbd>
            </button>
          </div>
        {:else if !keys.length}
          <p class="empty" role="status">{waiting ? 'Searching…' : term ? 'No matches. Try a filename or a #tag.' : 'No recent items.'}</p>
        {/if}
      </div>
      <div class="preview">
        {#if active && !aroundAnchor}
          {#key active.key}
            <AssetPreview item={active.item} attachment={target} onSelect={selectAttachment} onError={notify}
              onDownload={(file) => perform(() => save(file))} />
          {/key}
        {:else if currentChannel}
          <div class="channel-detail"><Icon name="hash" size={18} /> {currentChannel.name}</div>
        {:else}
          <div class="channel-detail"><Icon name="search" size={18} /></div>
        {/if}
      </div>
    </div>
    <div class="footer" data-tauri-drag-region>
      <span class="message" role="status">{notice || (busy ? 'Working…' : '')}</span>
      {#if !notice && !busy && keys.length}
        <button class="jump" onclick={() => perform(() => jump(active, currentChannel))}><kbd>Enter</kbd> Jump</button>
        {#if primaryCopy}
          <button onclick={() => primaryCopy && perform(primaryCopy.run)} title={primaryCopy.label}><kbd>{mod}C</kbd> {primaryCopy.label}</button>
        {/if}
        {#if exportFile && !exportFile.source_offline}
          <button class="save" onclick={() => perform(() => save(exportFile!))}><kbd>{mod}D</kbd> Save</button>
        {/if}
      {/if}
      {#if active}
        <button title="Add to Shelf" aria-label="Add to Shelf" onclick={() => active && perform(() => addToShelf(active!, target))}>
          <Icon name="layers" size={14} /> <span class="hidden sm:inline">Shelf</span>
        </button>
        <button class="actions" aria-haspopup="menu" aria-expanded={menu} onclick={toggleActions}><Icon name="menu" size={14} /> Actions <kbd>{mod}J</kbd></button>
      {/if}
    </div>
    {#if menu && active}
      <button class="backdrop" aria-label="Close actions" onclick={toggleActions}></button>
      <div class="menu" role="menu" aria-label="Item actions">
        {#each actions as action, n (action.label)}
          <button role="menuitem" tabindex="-1" id={`qf-action-${n}`} data-action={n}
            class:current={actionIndex === n}
            onpointermove={() => actionIndex = n}
            onclick={() => perform(action.run)}>
            <Icon name={action.icon} size={14} /> {action.label}
            {#if action.shortcut}<kbd>{action.shortcut}</kbd>{/if}
          </button>
        {/each}
      </div>
    {/if}
  </div>
</div>

{#if aroundAnchor}
  <AroundTimeDrawer anchor={aroundAnchor} {shelf} {floating} {currentChannels} {recentRevision}
    onClose={() => {
      aroundAnchor = null;
      void tick().then(() => { if (!disposed) input.focus(); });
    }}
    onJump={async (item) => {
      rememberSearch(libraryId, search);
      rememberOpened(libraryId, item.id);
      await onSelectItem(item);
    }}
  />
{/if}

{#if sharing}
  <ShareDialog targets={sharing} {status} onClose={() => { sharing = null; input.focus(); }}
    onSent={() => notify('Sent to your devices')} onCopied={() => floating ? onClose() : notify('24h link copied')} />
{/if}

<style>
  .overlay {
    position: fixed;
    inset: 0;
    z-index: 70;
    display: grid;
    place-items: center;
    background: var(--bg-overlay);
    padding: 16px;
    color: var(--ink-primary);
  }
  .backdrop { position: absolute; inset: 0; cursor: default; }
  .quick-find {
    position: relative;
    display: flex;
    flex-direction: column;
    width: min(920px, 100%);
    height: min(600px, 84vh);
    overflow: hidden;
    border-radius: var(--radius-overlay);
    border: 1px solid var(--border-subtle);
    background: var(--bg-elevated);
    box-shadow: var(--shadow-popover);
  }
  .floating { padding: 0; background: var(--bg-canvas); }
  .floating .quick-find { width: 100vw; height: 100vh; border-radius: 0; box-shadow: none; }
  .quick-find button:not(.backdrop) {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    border-radius: var(--radius-control);
    cursor: pointer;
  }
  button:focus-visible { outline: 2px solid var(--accent); outline-offset: -2px; }
  kbd, .count { font: 11px var(--font-mono); font-variant-numeric: tabular-nums; }
  .searchbar, .filters, .footer {
    display: flex;
    align-items: center;
    flex-shrink: 0;
    gap: 4px;
    color: var(--ink-secondary);
    border-bottom: 1px solid var(--border-hairline);
    padding: 10px 12px;
  }
  input { font-size: 14px; color: var(--ink-primary); flex: 1; min-width: 0; padding: 4px 6px; outline: none; }
  input::placeholder { color: var(--ink-muted); }
  .tool { height: 30px; padding: 0 7px; }
  .tool[aria-pressed="true"], .scope { color: var(--accent); background: var(--accent-soft); }
  .scope { padding: 4px 6px; font-size: 11px; }
  .filters { flex-wrap: wrap; padding: 6px 10px; }
  .filters button { padding: 4px 6px; font: 11px var(--font-mono); background: var(--bg-subtle); }
  .pin input:not([type="checkbox"]) { min-width: 120px; font-size: 13px; }
  .pin label, .history, .queries { display: flex; align-items: center; gap: 6px; font-size: 12px; }
  .pin label { padding-inline: 4px; }
  .pin select, .pin button, .history button {
    padding: 5px 7px;
    border-radius: var(--radius-control);
    font: 12px var(--font-sans);
    background: var(--bg-subtle);
  }
  .history { padding: 6px 12px; color: var(--ink-secondary); border-bottom: 1px solid var(--border-hairline); }
  .history span { white-space: nowrap; font-size: 11.5px; }
  .queries { overflow-x: auto; scrollbar-width: none; }
  .quick-find .queries button {
    display: block;
    max-width: 180px;
    flex: none;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .history .clear { background: transparent; margin-left: auto; }
  .history button:hover, .pin button[type="button"]:hover { background: var(--bg-hover); }
  .pin button[type="submit"], .widen { background: var(--action-primary-bg); color: var(--action-primary-ink); }
  .widen { margin-top: 12px; padding: 7px 10px; font-size: 12.5px; }
  .widen:hover, .pin button[type="submit"]:hover { background: var(--action-primary-hover); }
  .workspace { display: grid; grid-template-columns: minmax(0, 1.08fr) minmax(0, 1fr); grid-template-rows: minmax(0, 1fr); flex: 1; min-height: 0; }
  .results { padding: 0 6px 8px; overflow: auto; min-width: 0; }
  .results h3 { color: var(--ink-muted); font-weight: 500; font-size: 11.5px; padding: 10px 9px 5px; }
  .quick-find button.result {
    display: flex;
    padding: 7px 9px;
    gap: 10px;
    width: 100%;
    min-width: 0;
    text-align: left;
    font-size: 13px;
    color: var(--ink-secondary);
    user-select: none;
    line-height: 1.35;
  }
  .quick-find button.can-drag { cursor: grab; }
  .quick-find button.can-drag:active { cursor: grabbing; }
  .quick-find button.result[aria-selected="true"], .current { background: var(--bg-selected); color: var(--ink-primary); }
  .result-title, .details, .details span, .message {
    display: block;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .thumb { display: block; flex: none; }
  .result-text { flex: 1; min-width: 0; }
  .result-title { color: var(--ink-primary); }
  .details { display: flex; gap: 9px; margin-top: 3px; font-size: 11px; font-variant-numeric: tabular-nums; }
  .tiles { display: grid; grid-template-columns: repeat(auto-fill, minmax(min(116px, 100%), 1fr)); gap: 4px; }
  .tiles button.result { flex-direction: column; padding: 4px; gap: 4px; }
  .tiles .thumb { width: 100%; aspect-ratio: 1.25; min-height: 0; overflow: hidden; border-radius: var(--radius-card); }
  .tiles .result-text { width: 100%; font-size: 11.5px; padding: 0 3px; }
  .tiles .details { display: none; }
  .tiles .result[aria-selected="true"], .strip .result[aria-selected="true"] { outline: 2px solid var(--accent); outline-offset: -2px; }
  .strip { display: flex; gap: 4px; overflow-x: auto; padding: 0 4px 3px; }
  .strip button.result { width: auto; padding: 4px; }
  .strip .thumb { width: 44px; height: 44px; }
  .preview { min-height: 0; min-width: 0; border-left: 1px solid var(--border-hairline); }
  .empty, .channel-detail { padding: 40px 12px; color: var(--ink-muted); font-size: 12px; text-align: center; }
  .channel-detail { display: flex; align-items: center; justify-content: center; gap: 6px; height: 100%; }
  .footer {
    border-top: 1px solid var(--border-hairline);
    border-bottom: 0;
    padding: 5px 8px;
    background: var(--bg-frame);
    font-size: 11.5px;
    min-height: 40px;
  }
  .message:empty { display: none; }
  .message { padding: 0 6px; }
  .footer button { padding: 5px 7px; white-space: nowrap; }
  .footer .actions { margin-left: auto; font-weight: 500; color: var(--ink-primary); }
  .tool:hover, .filters button:hover, .footer button:hover { color: var(--ink-primary); background: var(--bg-hover); }
  .menu {
    position: absolute;
    bottom: 40px;
    right: 8px;
    padding: 4px;
    width: min(270px, calc(100% - 16px));
    max-height: calc(100% - 56px);
    overflow-y: auto;
    background: var(--bg-elevated);
    border: 1px solid var(--border-subtle);
    border-radius: var(--radius-card);
    box-shadow: var(--shadow-popover);
  }
  .menu button { width: 100%; text-align: left; padding: 7px 9px; font-size: 12.5px; }
  .menu kbd { color: var(--ink-secondary); margin-left: auto; }
  @media (max-width: 700px) {
    .overlay { padding: 6px; }
    .quick-find { height: 92dvh; }
    .workspace { grid-template-columns: minmax(0, 1fr); grid-template-rows: minmax(0, 1fr) minmax(0, 40%); }
    .preview { border-left: 0; border-top: 1px solid var(--border-hairline); }
    .searchbar { padding: 7px; gap: 0; }
    .scope { max-width: 100px; overflow: hidden; }
    .footer button { padding: 5px; }
    .quick-find .footer button.save { display: none; }
  }
  @media (max-width: 490px) {
    .quick-find .footer button.jump { display: none; }
    .footer kbd { display: none; }
    .tiles { grid-template-columns: repeat(3, minmax(0, 1fr)); }
  }
</style>
